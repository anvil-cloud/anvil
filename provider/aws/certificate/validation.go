package certificate

import (
	"github.com/anvil-cloud/anvil/provider/internal/awssite"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/acm"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// validate adds the validation records and waits until ACM issues the
// certificate.
func validate(ctx *pulumi.Context, parent pulumi.Resource, name, region string, domains []string, zone *awssite.DNSZone,
	certificate *acm.Certificate) (arn, records pulumi.StringOutput, err error) {
	var fqdns pulumi.StringArray
	var lines []pulumi.StringOutput
	added := map[string]bool{}
	for _, d := range domains {
		// example.com and *.example.com share one record.
		base := baseName(d)
		if added[base] {
			continue
		}
		added[base] = true
		rec := awssite.ValidationRecordFor(certificate, d)
		lines = append(lines, rec.Line())
		if zone.Provider == awssite.DNSManual {
			continue
		}
		_, fqdn, err := zone.AddValidationRecord(name+"-validation-"+base, rec)
		if err != nil {
			return arn, records, err
		}
		fqdns = append(fqdns, fqdn)
	}

	props := pulumi.Map{"certificateArn": certificate.Arn, "region": pulumi.String(region)}
	if len(fqdns) > 0 {
		props["validationRecordFqdns"] = fqdns
	}
	validation := &acm.CertificateValidation{}
	if err := ctx.RegisterResource("aws:acm/certificateValidation:CertificateValidation", name+"-cert-validation",
		props, validation, pulumi.Parent(parent)); err != nil {
		return arn, records, err
	}

	return validation.CertificateArn, zone.ValidationInstructions(certificate, domains[0], region, lines), nil
}
