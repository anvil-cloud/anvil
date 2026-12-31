package awssite

import (
	"fmt"

	"github.com/anvil-cloud/anvil/provider/internal/cert"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/acm"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/route53"
	"github.com/pulumi/pulumi-cloudflare/sdk/v6/go/cloudflare"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// useCertificate picks and checks the user's certificate for this account.
func (d *SiteDomain) useCertificate(arns pulumi.StringArrayInput, field string) error {
	need := cert.Need{
		Field:     field,
		Region:    cert.CloudFrontRegion,
		RegionWhy: "CloudFront only uses certificates from " + cert.CloudFrontRegion,
		Hosts:     d.names(),
	}
	if d.RedirectFrom != "" {
		need.UncoveredHint = fmt.Sprintf("Or set wwwRedirect to false if the site doesn't need %s", d.RedirectFrom)
	}
	arn, err := cert.Resolve(d.ctx, d.parent, arns, need)
	d.CertARN = arn
	d.certInfo = pulumi.String("").ToStringOutput()
	return err
}

// issueCertificate requests a certificate for the site and waits until ACM
// issues it.
func (d *SiteDomain) issueCertificate() error {
	ctx, parent, name := d.ctx, d.parent, d.name
	certArgs := pulumi.Map{
		"domainName":       pulumi.String(d.Hostname),
		"validationMethod": pulumi.String("DNS"),
		"region":           pulumi.String(usEast1),
		"tags":             pulumi.StringMap{"ManagedBy": pulumi.String("anvil")},
	}
	if d.RedirectFrom != "" {
		certArgs["subjectAlternativeNames"] = pulumi.StringArray{pulumi.String(d.RedirectFrom)}
	}
	issued := &acm.Certificate{}
	if err := ctx.RegisterResource("aws:acm/certificate:Certificate", name+"-cert", certArgs, issued, pulumi.Parent(parent)); err != nil {
		return err
	}

	validationArgs := pulumi.Map{
		"certificateArn": issued.Arn,
		"region":         pulumi.String(usEast1),
	}
	validationOpts := []pulumi.ResourceOption{pulumi.Parent(parent)}
	var fqdns pulumi.StringArray
	var lines []pulumi.StringOutput

	for i, host := range d.names() {
		resourceName := name + "-cert-validation-record"
		if i > 0 {
			resourceName += "-redirect"
		}
		rec := ValidationRecordFor(issued, host)
		lines = append(lines, rec.Line())

		switch {
		case d.Provider == DNSRoute53 && d.addOnly:
			_, fqdn, err := d.AddValidationRecord(resourceName, rec)
			if err != nil {
				return err
			}
			fqdns = append(fqdns, fqdn)
		case d.Provider == DNSRoute53:
			r := &route53.Record{}
			err := ctx.RegisterResource("aws:route53/record:Record", resourceName, pulumi.Map{
				"zoneId":  pulumi.String(d.zoneID),
				"name":    rec.Name,
				"type":    rec.Type,
				"records": pulumi.StringArray{rec.Value},
				"ttl":     pulumi.Int(60),
				// ACM gives the same record for every certificate with this name
				// in the account, so an existing one has the same value.
				"allowOverwrite": pulumi.Bool(true),
			}, r, d.route53Opts()...)
			if err != nil {
				return err
			}
			fqdns = append(fqdns, r.Fqdn)
		case d.Provider == DNSCloudflare:
			r, err := cloudflare.NewDnsRecord(ctx, resourceName, &cloudflare.DnsRecordArgs{
				ZoneId:  pulumi.String(d.zoneID),
				Name:    trimDot(rec.Name),
				Type:    pulumi.String("CNAME"),
				Content: trimDot(rec.Value),
				Ttl:     pulumi.Float64(60),
				Proxied: pulumi.Bool(false), // ACM must see the record itself
				Comment: pulumi.String(d.comment("ACM certificate validation")),
			}, pulumi.Parent(parent))
			if err != nil {
				return err
			}
			validationOpts = append(validationOpts, pulumi.DependsOn([]pulumi.Resource{r}))
		}
	}
	if len(fqdns) > 0 {
		validationArgs["validationRecordFqdns"] = fqdns
	}

	validation := &acm.CertificateValidation{}
	err := ctx.RegisterResource("aws:acm/certificateValidation:CertificateValidation", name+"-cert-validation",
		validationArgs, validation, validationOpts...)
	if err != nil {
		return err
	}

	d.CertARN = validation.CertificateArn
	d.Dependencies = []pulumi.Resource{validation}
	d.certInfo = d.ValidationInstructions(issued, d.Hostname, usEast1, lines)
	return nil
}
