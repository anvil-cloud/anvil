package awssite

import (
	"fmt"
	"strings"

	"github.com/anvil-cloud/anvil/provider/internal/dnsrecord"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/acm"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// ValidationRecord is the DNS record proving a certificate's domain to ACM.
type ValidationRecord struct {
	Name, Value, Type pulumi.StringOutput
}

// Line describes the record for the dnsRecords output.
func (r ValidationRecord) Line() pulumi.StringOutput {
	return pulumi.Sprintf("  %s  Name: %s  Value: %s", r.Type, r.Name, r.Value)
}

// ValidationRecordFor picks the certificate's validation record for one domain.
// ACM doesn't keep the options in request order, so match by domain name.
func ValidationRecordFor(cert *acm.Certificate, domain string) ValidationRecord {
	pick := func(field func(acm.CertificateDomainValidationOption) *string) pulumi.StringOutput {
		return cert.DomainValidationOptions.ApplyT(func(opts []acm.CertificateDomainValidationOption) string {
			for _, o := range opts {
				if o.DomainName != nil && *o.DomainName == domain {
					if v := field(o); v != nil {
						return *v
					}
				}
			}
			return ""
		}).(pulumi.StringOutput)
	}
	return ValidationRecord{
		Name:  pick(func(o acm.CertificateDomainValidationOption) *string { return o.ResourceRecordName }),
		Value: pick(func(o acm.CertificateDomainValidationOption) *string { return o.ResourceRecordValue }),
		Type:  pick(func(o acm.CertificateDomainValidationOption) *string { return o.ResourceRecordType }),
	}
}

// validationRecordResource is the internal add-only record (internal/dnsrecord).
type validationRecordResource struct {
	pulumi.CustomResourceState
	Fqdn pulumi.StringOutput `pulumi:"fqdn"`
}

// AddValidationRecord adds a certificate's validation record, or reuses the
// one that's there, and never changes or deletes it. It returns the record's
// name once it exists.
func (d *DNSZone) AddValidationRecord(resourceName string, rec ValidationRecord) (pulumi.Resource, pulumi.StringOutput, error) {
	args := pulumi.Map{
		"provider": pulumi.String(d.Provider),
		"zoneId":   pulumi.String(d.zoneID),
		"name":     trimDot(rec.Name),
		"value":    trimDot(rec.Value),
	}
	if d.roleArn != "" {
		args["roleArn"] = pulumi.String(d.roleArn)
	}
	if d.Provider == DNSCloudflare {
		args["comment"] = pulumi.String(d.comment("ACM certificate validation"))
	}
	r := &validationRecordResource{}
	err := d.ctx.RegisterResource(dnsrecord.Token, resourceName, args, r, pulumi.Parent(d.parent))
	return r, r.Fqdn, err
}

// ValidationInstructions joins the certificate's validation records and, in
// manual mode, warns until the certificate is issued.
func (d *DNSZone) ValidationInstructions(cert *acm.Certificate, host, region string, lines []pulumi.StringOutput) pulumi.StringOutput {
	ctx, manual := d.ctx, d.Provider == DNSManual
	inputs := []interface{}{cert.Status, cert.Arn}
	for _, l := range lines {
		inputs = append(inputs, l)
	}
	return pulumi.All(inputs...).ApplyT(func(args []interface{}) string {
		status, arn := args[0].(string), args[1].(string)
		var out []string
		for _, a := range args[2:] {
			if s := a.(string); !strings.Contains(s, "Name:  ") {
				out = append(out, s)
			}
		}
		if len(out) == 0 {
			return ""
		}
		// cert.Status is only recorded at creation time (always
		// PENDING_VALIDATION), so confirm against ACM before nagging.
		if manual && status != "ISSUED" && !certIssued(ctx, host, arn, region) {
			ctx.Log.Warn(fmt.Sprintf("\n⚠ ⏳ Add these DNS records to validate your certificate for %s:\n%s\n"+
				"   Deploy will continue automatically once the records are detected.\n", host, strings.Join(out, "\n")), nil)
		}
		return strings.Join(out, "\n")
	}).(pulumi.StringOutput)
}

// certIssued reports whether ACM currently has the certificate with the given
// ARN in the ISSUED state. Any lookup failure is treated as not issued.
func certIssued(ctx *pulumi.Context, domain, arn, region string) bool {
	if arn == "" {
		return false
	}
	found, err := acm.LookupCertificate(ctx, &acm.LookupCertificateArgs{
		Domain:     pulumi.StringRef(domain),
		Statuses:   []string{"ISSUED"},
		MostRecent: pulumi.BoolRef(true),
		Region:     pulumi.StringRef(region),
	})
	return err == nil && found != nil && found.Arn == arn
}

// trimDot drops the trailing dot ACM puts on names and values.
func trimDot(s pulumi.StringOutput) pulumi.StringOutput {
	return s.ApplyT(func(v string) string { return strings.TrimSuffix(v, ".") }).(pulumi.StringOutput)
}
