package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/pulumi/pulumi/sdk/v3/go/auto"
	"github.com/pulumi/pulumi/sdk/v3/go/common/apitype"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
)

// When a live site moves to its own certificate with no DNS provider, Anvil
// stops managing its DNS records. Pulumi would delete them, taking the site
// offline, and would need DNS access to do it. So before `up`, the CLI marks
// them "retain on delete" in state: Pulumi then drops them without calling the
// DNS provider. Reasons: contributing/design/byo-certificate/design.md.

const keepDNSManifestPath = ".anvil/keep-dns.json" // must match provider/internal/awssite/keep_dns.go

// keepDNSSite is a site whose records must survive, from the discovery run.
type keepDNSSite struct {
	Type string `json:"type"`
	Name string `json:"name"`
	Keep string `json:"keep"` // "all" or "validation"
}

func readKeepDNSManifest() ([]keepDNSSite, error) {
	data, err := os.ReadFile(keepDNSManifestPath)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", keepDNSManifestPath, err)
	}
	var sites []keepDNSSite
	if err := json.Unmarshal(data, &sites); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", keepDNSManifestPath, err)
	}
	return sites, nil
}

const (
	typeRoute53Record     = "aws:route53/record:Record"
	typeCloudflareRecord  = "cloudflare:index/dnsRecord:DnsRecord"
	typeCloudflareRule    = "anvil:cloudflare:OriginSecretRule"
	typeValidationRecord  = "anvil:dns:ValidationRecord"
	typeCertificate       = "aws:acm/certificate:Certificate"
	validationRecordInfix = "-cert-validation-record"
)

// markKept sets retain-on-delete on the records the sites keep, and returns
// their URNs. Records still in the program lose the mark again during `up`.
func markKept(deployment *apitype.DeploymentV3, sites []keepDNSSite) map[string]bool {
	keep := map[string]string{}
	for _, s := range sites {
		keep[s.Type+"::"+s.Name] = s.Keep
	}
	marked := map[string]bool{}
	for i := range deployment.Resources {
		r := &deployment.Resources[i]
		_, parentName := parseURN(string(r.Parent))
		mode := keep[parentKey(r.Parent)]
		if mode == "" || r.RetainOnDelete {
			continue
		}
		_, name := parseURN(string(r.URN))
		validation := strings.HasPrefix(name, parentName+validationRecordInfix)
		switch string(r.Type) {
		case typeRoute53Record, typeCloudflareRecord:
			if mode != "all" && !validation {
				continue
			}
		case typeCloudflareRule:
			// Without its header rule, a protected site answers 403.
			if mode != "all" {
				continue
			}
		default:
			continue
		}
		r.RetainOnDelete = true
		marked[string(r.URN)] = true
	}
	return marked
}

// recordsToRelease lists the resources a deploy would stop managing. Nothing
// is changed.
func recordsToRelease(ctx context.Context, s auto.Stack) (map[string]bool, error) {
	_, marked, err := planRelease(ctx, s)
	return marked, err
}

// releaseDNSRecords runs before `up`.
func releaseDNSRecords(ctx context.Context, s auto.Stack) error {
	deployment, marked, err := planRelease(ctx, s)
	if err != nil || len(marked) == 0 {
		return err
	}
	raw, err := json.Marshal(deployment)
	if err != nil {
		return fmt.Errorf("encoding stack state: %w", err)
	}
	if err := s.Import(ctx, apitype.UntypedDeployment{Version: 3, Deployment: raw}); err != nil {
		return fmt.Errorf("updating stack state: %w", err)
	}
	return nil
}

func planRelease(ctx context.Context, s auto.Stack) (*apitype.DeploymentV3, map[string]bool, error) {
	sites, err := readKeepDNSManifest()
	if err != nil || (len(sites) == 0 && !discoveryFailed) {
		return nil, nil, err // most apps: state isn't read at all
	}
	deployment, err := exportDeployment(ctx, s)
	if err != nil {
		return nil, nil, err
	}
	marked := markKept(deployment, sites)
	s.Workspace().SetEnvVar(managedDNSEnv, strings.Join(managedDNS(deployment), ","))
	if discoveryFailed {
		s.Workspace().SetEnvVar(unseenSitesEnv, strings.Join(unseenSites(deployment, sites), ","))
	}
	return deployment, marked, nil
}

// managedDNSEnv lists the site records this stage manages, as
// "<provider>|<name>|<type>". A site fails before changing anything when DNS has
// a record for its name that isn't listed: Anvil never overwrites one, and would
// otherwise only find out at the end of the deploy. Must match
// provider/internal/awssite/existing_records.go.
const managedDNSEnv = "ANVIL_MANAGED_DNS"

func managedDNS(deployment *apitype.DeploymentV3) []string {
	var out []string
	for _, r := range deployment.Resources {
		provider := ""
		switch string(r.Type) {
		case typeRoute53Record:
			provider = "route53"
		case typeCloudflareRecord:
			provider = "cloudflare"
		default:
			continue
		}
		if name, _ := r.Inputs["name"].(string); name != "" && !r.Delete {
			kind, _ := r.Inputs["type"].(string)
			out = append(out, provider+"|"+strings.ToLower(strings.TrimSuffix(name, "."))+"|"+kind)
		}
	}
	return out
}

// unseenSitesEnv lists deployed sites that discovery may have stopped short of.
// If one of them turns out to give up its DNS records, it fails instead of
// letting Pulumi delete them. Must match provider/internal/awssite/keep_dns.go.
const unseenSitesEnv = "ANVIL_UNSEEN_SITES"

func unseenSites(deployment *apitype.DeploymentV3, seen []keepDNSSite) []string {
	skip := map[string]bool{}
	for _, s := range seen {
		skip[s.Type+"::"+s.Name] = true
	}
	var out []string
	for _, r := range deployment.Resources {
		if t := string(r.Type); t != typeRoute53Record && t != typeCloudflareRecord {
			continue
		}
		if site := parentKey(r.Parent); !r.RetainOnDelete && !skip[site] {
			skip[site] = true
			out = append(out, site)
		}
	}
	return out
}

// parentKey is "<component type>::<name>" for a parent URN, whatever the
// component itself is nested in.
func parentKey(urn resource.URN) string {
	parentType, name := parseURN(string(urn))
	return parentType[strings.LastIndex(parentType, "$")+1:] + "::" + name
}

// keptResources are DNS records and certificates that left Pulumi's state but
// stay in the cloud. Someone has to delete them by hand one day, so every run
// that leaves one behind lists it.
type keptResources struct {
	dns []string
	// certs maps a kept certificate's URN to its ARN and name.
	certs map[string]keptCert
	// newCerts maps a replaced certificate's URN to the new ARN.
	newCerts map[string]string
	// parents are the Certificate components whose certificate was kept.
	parents map[string]bool
}

type keptCert struct{ name, arn string }

// record looks at one finished step, and reports whether it left something
// behind that Pulumi calls deleted.
func (k *keptResources) record(meta apitype.StepEventMetadata, keeping map[string]bool) bool {
	op := string(meta.Op)
	if meta.Type == typeCertificate && op == "create-replacement" && meta.New != nil {
		if k.newCerts == nil {
			k.newCerts = map[string]string{}
		}
		k.newCerts[meta.URN] = outputString(meta.New.Outputs, "arn")
	}

	old := meta.Old
	if (op != "delete" && op != "delete-replaced") || old == nil {
		return false
	}
	if k.parents[meta.URN] {
		return true // the Certificate component itself; children come first
	}
	if !old.RetainOnDelete && !keeping[meta.URN] && meta.Type != typeValidationRecord {
		return false
	}
	get := func(key string) string {
		if v := outputString(old.Outputs, key); v != "" {
			return v
		}
		return outputString(old.Inputs, key)
	}
	switch meta.Type {
	case typeRoute53Record:
		k.dns = append(k.dns, fmt.Sprintf("%-5s %s (Route53)", get("type"), get("name")))
	case typeCloudflareRecord:
		k.dns = append(k.dns, fmt.Sprintf("%-5s %s (Cloudflare)", get("type"), get("name")))
	case typeValidationRecord:
		where := "Route53"
		if get("provider") == "cloudflare" {
			where = "Cloudflare"
		}
		k.dns = append(k.dns, fmt.Sprintf("%-5s %s (%s, certificate validation)", "CNAME", get("name"), where))
	case typeCloudflareRule:
		k.dns = append(k.dns, fmt.Sprintf("Transform Rule for %s (Cloudflare, origin protection)", get("zoneName")))
	case typeCertificate:
		if k.certs == nil {
			k.certs = map[string]keptCert{}
		}
		_, name := parseURN(meta.URN)
		k.certs[meta.URN] = keptCert{name: strings.TrimSuffix(name, "-cert"), arn: get("arn")}
		if k.parents == nil {
			k.parents = map[string]bool{}
		}
		k.parents[old.Parent] = true
	default:
		return false
	}
	return true
}

// lines are the warnings to show, one per block.
func (k *keptResources) lines(preview bool) []string {
	var out []string
	if len(k.dns) > 0 {
		title := "Kept these DNS records. Anvil no longer manages them; delete them by hand if nothing needs them:"
		if preview {
			title = "Deploy will keep these DNS records but stop managing them:"
		}
		out = append(out, title+"\n      "+strings.Join(k.dns, "\n      ")+
			"\n    To have Anvil manage the same names again, delete the site's records first: it never overwrites them.")
	}
	for urn, c := range k.certs {
		newArn, replaced := k.newCerts[urn]
		switch {
		case !replaced && preview:
			out = append(out, fmt.Sprintf("Deploy will keep certificate %s (%s) in ACM.", c.name, c.arn))
		case !replaced:
			out = append(out, fmt.Sprintf("Kept certificate %s (%s). Delete it in ACM if you no longer need it.", c.name, c.arn))
		case preview:
			out = append(out, fmt.Sprintf("%s's domains changed, so deploy creates a new certificate and prints its ARN. "+
				"Sites keep using the old one (%s) until you change their certificateArn.", c.name, c.arn))
		default:
			out = append(out, fmt.Sprintf("%s has a new certificate: %s\n    Sites still use the old one: %s\n"+
				"    Put the new ARN in each site's certificateArn and deploy it, then delete the old certificate in ACM.", c.name, newArn, c.arn))
		}
	}
	return out
}

func (k *keptResources) print(preview bool) {
	for _, l := range k.lines(preview) {
		fmt.Printf("  %s %s\n\n", yellow("⚠"), l)
	}
}
