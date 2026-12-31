package cmd

import (
	"slices"
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/apitype"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/tokens"
)

const siteURN = "urn:pulumi:dev::app::anvil:aws:SvelteKitSite::web"

func siteState() *apitype.DeploymentV3 {
	child := func(typ, name, parent string) apitype.ResourceV3 {
		return apitype.ResourceV3{
			URN:    resource.URN("urn:pulumi:dev::app::anvil:aws:SvelteKitSite$" + typ + "::" + name),
			Type:   tokens.Type(typ),
			Parent: resource.URN(parent),
		}
	}
	return &apitype.DeploymentV3{Resources: []apitype.ResourceV3{
		child(typeRoute53Record, "web-domain-a", siteURN),
		child(typeRoute53Record, "web-cert-validation-record", siteURN),
		child(typeCloudflareRule, "web-origin-rule", siteURN),
		child(typeCertificate, "web-cert", siteURN),
		child(typeRoute53Record, "docs-domain-a", strings.Replace(siteURN, "::web", "::docs", 1)),
		child(typeRoute53Record, "block-domain-a", "urn:pulumi:dev::app::my:index:Block$anvil:aws:SvelteKitSite::block"),
	}}
}

func TestMarkKept(t *testing.T) {
	site := func(name, keep string) []keepDNSSite {
		return []keepDNSSite{{Type: "anvil:aws:SvelteKitSite", Name: name, Keep: keep}}
	}
	cases := []struct {
		name  string
		sites []keepDNSSite
		want  []string
	}{
		{"nothing to keep", nil, nil},
		{"everything but the certificate", site("web", "all"), []string{"web-cert-validation-record", "web-domain-a", "web-origin-rule"}},
		{"validation record only", site("web", "validation"), []string{"web-cert-validation-record"}},
		{"site inside a Block", site("block", "all"), []string{"block-domain-a"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := siteState()
			urns := markKept(d, c.sites)
			var got []string
			for _, r := range d.Resources {
				if r.RetainOnDelete != urns[string(r.URN)] {
					t.Errorf("%s: state and result disagree", r.URN)
				}
				if r.RetainOnDelete {
					_, name := parseURN(string(r.URN))
					got = append(got, name)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, c.want) {
				t.Errorf("kept %v, want %v", got, c.want)
			}
		})
	}
}

func TestUnseenSites(t *testing.T) {
	seen := []keepDNSSite{{Type: "anvil:aws:SvelteKitSite", Name: "web", Keep: "all"}}
	got := unseenSites(siteState(), seen)
	if want := []string{"anvil:aws:SvelteKitSite::docs", "anvil:aws:SvelteKitSite::block"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func step(op, typ, name string, retained bool, outputs map[string]any) apitype.StepEventMetadata {
	return apitype.StepEventMetadata{
		Op: apitype.OpType(op), URN: "urn:pulumi:dev::app::" + typ + "::" + name, Type: typ,
		Old: &apitype.StepEventStateMetadata{Type: typ, RetainOnDelete: retained, Outputs: outputs},
	}
}

func TestKeptMessages(t *testing.T) {
	record := map[string]any{"type": "A", "name": "app.example.com"}
	oldCert := map[string]any{"arn": "arn:old"}

	var k keptResources
	k.record(step("delete", typeRoute53Record, "web-domain-a", false, record), nil)
	if len(k.lines(false)) != 0 {
		t.Error("a record that's really deleted was listed as kept")
	}

	k.record(step("delete", typeRoute53Record, "web-domain-a", true, record), nil)
	if got := strings.Join(k.lines(false), "\n"); !strings.Contains(got, "A     app.example.com (Route53)") {
		t.Errorf("records: %q", got)
	}

	k = keptResources{}
	s := step("delete", typeRoute53Record, "web-domain-a", false, record)
	k.record(s, map[string]bool{s.URN: true})
	if got := strings.Join(k.lines(true), "\n"); !strings.Contains(got, "Deploy will keep") {
		t.Errorf("preview: %q", got)
	}

	k = keptResources{}
	k.record(step("delete", typeCertificate, "app-cert", true, oldCert), nil)
	if got := strings.Join(k.lines(false), "\n"); !strings.Contains(got, "Kept certificate app (arn:old). Delete it in ACM") {
		t.Errorf("destroy: %q", got)
	}

	k = keptResources{}
	created := step("create-replacement", typeCertificate, "app-cert", true, nil)
	created.New = &apitype.StepEventStateMetadata{Outputs: map[string]any{"arn": "arn:new"}}
	k.record(created, nil)
	k.record(step("delete-replaced", typeCertificate, "app-cert", true, oldCert), nil)
	if got := strings.Join(k.lines(false), "\n"); !strings.Contains(got, "new certificate: arn:new") || !strings.Contains(got, "old one: arn:old") {
		t.Errorf("new certificate: %q", got)
	}
}

func TestRoute53ErrorHints(t *testing.T) {
	denied := mapError("operation error Route 53: ChangeResourceRecordSets, https response error StatusCode: 403, api error AccessDenied: not authorized")
	if !strings.Contains(denied, "dns.route53.addOnly") {
		t.Errorf("denied: %s", denied)
	}
	exists := mapError("InvalidChangeBatch: [Tried to create resource record set [name='app.example.com.', type='A'] but it already exists]")
	if !strings.Contains(exists, "app.example.com") || !strings.Contains(exists, "doesn't overwrite") {
		t.Errorf("exists: %s", exists)
	}
	if other := mapError("AccessDenied: s3:PutObject"); strings.Contains(other, "addOnly") {
		t.Errorf("unrelated error got the DNS hint: %s", other)
	}
}

func TestInputNoiseIsStripped(t *testing.T) {
	got := mapError(`resource 'api' has a problem: marshaling properties: awaiting input property "url": marshaling properties: awaiting input property "viewerCertificate": certificateArn.prod has no certificate`)
	if want := "resource 'api' has a problem: certificateArn.prod has no certificate"; got != want {
		t.Errorf("got %q", got)
	}
}

func TestInternalResourcesArentComponents(t *testing.T) {
	for typ, want := range map[string]bool{
		"anvil:aws:Certificate":                         true,
		"anvil:aws:Certificate$" + typeValidationRecord: false,
		"anvil:aws:SvelteKitSite$" + typeCloudflareRule: false,
	} {
		if got := isAnvilComponent(typ); got != want {
			t.Errorf("isAnvilComponent(%s) = %v", typ, got)
		}
	}
}

func TestKeptIsntShownAsDeleted(t *testing.T) {
	var k keptResources
	cert := step("delete", typeCertificate, "app-cert", true, nil)
	component := step("delete", "anvil:aws:Certificate", "app", false, nil)
	cert.Old.Parent = component.URN
	if !k.record(cert, nil) || !k.record(component, nil) {
		t.Error("a kept certificate, or its component, counts as deleted")
	}
	if k.record(step("delete", "anvil:aws:SvelteKitSite", "web", false, nil), nil) ||
		k.record(step("delete", typeRoute53Record, "web-domain-a", false, nil), nil) {
		t.Error("something really deleted counts as kept")
	}

	kept, gone := &trackedResource{op: "delete", kept: true}, &trackedResource{op: "delete"}
	for got, want := range map[string]string{
		kept.verb(false): "kept", kept.verb(true): "will keep", gone.verb(false): "deleted", gone.verb(true): "will delete",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestManagedDNS(t *testing.T) {
	r := func(typ, name, kind string, pendingDelete bool) apitype.ResourceV3 {
		return apitype.ResourceV3{Type: tokens.Type(typ), Delete: pendingDelete, Inputs: map[string]any{"name": name, "type": kind}}
	}
	got := managedDNS(&apitype.DeploymentV3{Resources: []apitype.ResourceV3{
		r(typeRoute53Record, "App.example.com.", "A", false),
		r(typeCloudflareRecord, "app.example.net", "CNAME", false),
		r(typeRoute53Record, "old.example.com", "A", true),
		r("aws:s3/bucket:Bucket", "app", "", false),
	}})
	if want := []string{"route53|app.example.com|A", "cloudflare|app.example.net|CNAME"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
