// Package certificate is the Certificate component: a standalone ACM
// certificate, for a platform pipeline that has DNS access to create on behalf
// of app pipelines that don't.
//
// # What it guarantees
//
//   - It never deletes a certificate. Destroying it, or changing its domains,
//     leaves the old one in ACM: sites in other stacks may use it.
//   - It only adds DNS records, and reuses one that's already right.
//   - The arn output is only ready once ACM has issued the certificate.
//   - It's created in us-east-1 unless region says otherwise, whatever region
//     the stage deploys to.
//
// # How NewCertificate runs
//
//  1. Check the domains, and find the DNS zone they share.
//  2. Open the zone: Route53, Cloudflare or manual.
//  3. Request the certificate, kept on delete.
//  4. Add the validation records and wait until ACM issues it.
//
// # Files
//
// This file is the inputs, outputs and constructor.
//
//	domains.go      check the domains and find their zone
//	validation.go   validation records, and waiting for ACM
//
// The DNS zone and record code is shared with sites (internal/awssite).
// Decisions and their reasons: contributing/design/byo-certificate/design.md.
package certificate

import (
	"fmt"

	"github.com/anvil-cloud/anvil/provider/internal/awssite"
	"github.com/anvil-cloud/anvil/provider/internal/cert"
	"github.com/anvil-cloud/anvil/provider/sites"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/acm"
	p "github.com/pulumi/pulumi-go-provider"
	"github.com/pulumi/pulumi-go-provider/infer"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

const typeToken = "anvil:aws:Certificate"

type CertificateArgs struct {
	// Domains are the exact addresses the certificate covers, e.g.
	// ["app.example.com", "*.dev.example.com"]. A wildcard covers one level.
	// They must share one DNS zone. Changing the list creates a new
	// certificate; the old one stays in AWS until you delete it.
	Domains []string `pulumi:"domains" schema:"required"`

	// Dns controls where the validation record is added: set one of route53,
	// cloudflare or manual. Default: Route53 when a matching hosted zone is
	// found, otherwise manual. Anvil only ever adds the record, or reuses the
	// one that's there; it never changes or deletes it.
	Dns *sites.SiteDnsArgs `pulumi:"dns,optional"`

	// Region the certificate is created in, whatever region you deploy to.
	// SvelteKitSite and WebFunction need us-east-1; an HttpApi needs its own
	// region. Default: "us-east-1".
	Region string `pulumi:"region,optional"`
}

// Certificate is an ACM certificate, validated through DNS.
type Certificate struct {
	pulumi.ResourceState

	// Arn is the certificate's ARN, once ACM has issued it. Pass it to
	// certificateArn.
	Arn pulumi.StringOutput `pulumi:"arn" schema:"required"`
	// DNSRecords lists the validation records (to add yourself under manual
	// DNS).
	DNSRecords pulumi.StringOutput `pulumi:"dnsRecords" schema:"required"`
}

func (a *CertificateArgs) Annotate(an infer.Annotator) {
	an.SetToken("aws", "Certificate")
}

func (c *Certificate) Annotate(an infer.Annotator) {
	an.SetToken("aws", "Certificate")
	an.Describe(&c, "An ACM certificate validated through DNS, for pipelines that have DNS access to create for apps that don't. Anvil never deletes it: destroying it, or changing its domains, leaves the certificate in AWS.")
}

func NewCertificate(ctx *pulumi.Context, name string, args CertificateArgs, opts ...pulumi.ResourceOption) (*Certificate, error) {
	domains, zoneName, err := validateArgs(args)
	if err != nil {
		return nil, fmt.Errorf("Certificate %q: %w", name, err)
	}
	region := args.Region
	if region == "" {
		region = cert.CloudFrontRegion
	}

	c := &Certificate{}
	token := p.GetTypeToken(ctx)
	if token == "" {
		token = typeToken // outside the provider (unit tests)
	}
	if err := ctx.RegisterComponentResource(token, name, c, opts...); err != nil {
		return nil, err
	}

	zone, err := awssite.OpenDNSZone(ctx, c, name, zoneName, args.Dns)
	if err != nil {
		return nil, fmt.Errorf("Certificate %q: %w", name, err)
	}

	props := pulumi.Map{
		"domainName":       pulumi.String(domains[0]),
		"validationMethod": pulumi.String("DNS"),
		"region":           pulumi.String(region),
		"tags": pulumi.StringMap{
			"ManagedBy": pulumi.String("anvil"),
			"Component": pulumi.String("Certificate"),
			"Name":      pulumi.String(name),
		},
	}
	if len(domains) > 1 {
		props["subjectAlternativeNames"] = pulumi.ToStringArray(domains[1:])
	}
	// Kept on destroy and when the domains change: sites in other stacks may
	// use it, and this stack can't see them.
	certificate := &acm.Certificate{}
	if err := ctx.RegisterResource("aws:acm/certificate:Certificate", name+"-cert", props, certificate,
		pulumi.Parent(c), pulumi.RetainOnDelete(true)); err != nil {
		return nil, err
	}

	if c.Arn, c.DNSRecords, err = validate(ctx, c, name, region, domains, zone, certificate); err != nil {
		return nil, err
	}
	return c, ctx.RegisterResourceOutputs(c, pulumi.Map{"arn": c.Arn, "dnsRecords": c.DNSRecords})
}
