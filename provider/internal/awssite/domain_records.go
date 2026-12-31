package awssite

import (
	"fmt"
	"strings"

	"github.com/anvil-cloud/anvil/provider/internal/cfrule"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/cloudfront"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/route53"
	"github.com/pulumi/pulumi-cloudflare/sdk/v6/go/cloudflare"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// cloudFrontZoneID is the fixed Route53 hosted zone ID for every CloudFront
// distribution, used as the alias target zone.
const cloudFrontZoneID = "Z2FDTNDATAQYW2"

// PointAt creates the records sending the hostnames to the distribution (and,
// for Cloudflare with origin protection, the header rule first), and returns
// the dnsRecords output: the records Anvil manages, or, for manual, the
// records to add.
func (d *SiteDomain) PointAt(distribution *cloudfront.Distribution, originSecret pulumi.StringOutput) (pulumi.StringOutput, error) {
	var err error
	switch d.Provider {
	case DNSRoute53:
		err = d.pointRoute53(distribution)
	case DNSCloudflare:
		err = d.pointCloudflare(distribution, originSecret)
	}
	if err != nil {
		return pulumi.StringOutput{}, err
	}
	return d.dnsRecordsText(distribution), nil
}

// pointRoute53 adds an A and an AAAA alias per hostname.
func (d *SiteDomain) pointRoute53(distribution *cloudfront.Distribution) error {
	ctx, name, recordOpts := d.ctx, d.name, d.siteRecordOpts()
	for i, host := range d.names() {
		prefix := name + "-domain"
		if i > 0 {
			prefix = name + "-redirect"
		}
		for _, recordType := range []string{"A", "AAAA"} {
			// No allowOverwrite: an existing record for the name fails the
			// deploy instead of being taken over.
			err := ctx.RegisterResource("aws:route53/record:Record", fmt.Sprintf("%s-%s", prefix, strings.ToLower(recordType)), pulumi.Map{
				"zoneId": pulumi.String(d.zoneID),
				"name":   pulumi.String(host),
				"type":   pulumi.String(recordType),
				"aliases": pulumi.Array{pulumi.Map{
					"name":                 distribution.DomainName,
					"zoneId":               pulumi.String(cloudFrontZoneID),
					"evaluateTargetHealth": pulumi.Bool(false),
				}},
			}, &route53.Record{}, recordOpts...)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// siteRecordOpts are the options for the records pointing at the site. With
// addOnly, a change is a replacement whose create Route53 refuses because the
// record exists, so nothing is overwritten; and deletes are skipped.
func (d *DNSZone) siteRecordOpts() []pulumi.ResourceOption {
	if d.Provider != DNSRoute53 {
		return []pulumi.ResourceOption{pulumi.Parent(d.parent)}
	}
	opts := d.route53Opts()
	if d.addOnly {
		opts = append(opts, pulumi.RetainOnDelete(true),
			pulumi.ReplaceOnChanges([]string{"zoneId", "name", "type", "aliases"}))
	}
	return opts
}

// cloudflareOriginRule is the internal Anvil resource keeping the site's
// Cloudflare Transform Rule (see internal/cfrule).
type cloudflareOriginRule struct {
	pulumi.CustomResourceState
}

// pointCloudflare adds a CNAME per hostname, and the origin protection rule.
func (d *SiteDomain) pointCloudflare(distribution *cloudfront.Distribution, originSecret pulumi.StringOutput) error {
	ctx, parent, name := d.ctx, d.parent, d.name
	names, recordOpts := d.names(), d.siteRecordOpts()
	if d.proxied && d.originProtection {
		// The header rule goes in before the records, so the site never
		// answers 403 to visitors coming through Cloudflare.
		rule := &cloudflareOriginRule{}
		err := ctx.RegisterResource(cfrule.Token, name+"-origin-rule", pulumi.Map{
			"zoneId":      pulumi.String(d.zoneID),
			"zoneName":    pulumi.String(d.zone),
			"hostnames":   pulumi.ToStringArray(names),
			"header":      pulumi.String(OriginSecretHeader),
			"secret":      originSecret,
			"description": pulumi.String(d.comment("origin protection")),
		}, rule, pulumi.Parent(parent))
		if err != nil {
			return err
		}
		recordOpts = append(recordOpts, pulumi.DependsOn([]pulumi.Resource{rule}))
	}
	ttl := 300.0
	if d.proxied {
		ttl = 1 // "automatic": required for proxied records
	}
	for i, host := range names {
		resName := name + "-domain-cname"
		if i > 0 {
			resName = name + "-redirect-cname"
		}
		// Cloudflare rejects a CNAME where any record for the name already
		// exists, so an existing record fails the deploy, never overwritten.
		_, err := cloudflare.NewDnsRecord(ctx, resName, &cloudflare.DnsRecordArgs{
			ZoneId:  pulumi.String(d.zoneID),
			Name:    pulumi.String(host),
			Type:    pulumi.String("CNAME"),
			Content: distribution.DomainName,
			Ttl:     pulumi.Float64(ttl),
			Proxied: pulumi.Bool(d.proxied),
			Comment: pulumi.String(d.comment("site")),
		}, recordOpts...)
		if err != nil {
			return err
		}
	}
	return nil
}

// dnsRecordsText is the dnsRecords output.
func (d *SiteDomain) dnsRecordsText(distribution *cloudfront.Distribution) pulumi.StringOutput {
	names := d.names()
	provider := d.Provider
	return pulumi.All(d.certInfo, distribution.DomainName).ApplyT(func(args []interface{}) string {
		certLines, cfDomain := args[0].(string), args[1].(string)
		lines := []string{}
		if certLines != "" {
			lines = append(lines, certLines)
		}
		for _, host := range names {
			lines = append(lines, fmt.Sprintf("  CNAME  Name: %s  Value: %s", host, cfDomain))
		}
		header := fmt.Sprintf("DNS records managed by Anvil in %s for %s:", provider, names[0])
		if provider == DNSManual {
			header = fmt.Sprintf("DNS records to add for %s:", names[0])
		}
		return header + "\n" + strings.Join(lines, "\n")
	}).(pulumi.StringOutput)
}
