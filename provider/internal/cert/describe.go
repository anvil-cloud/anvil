package cert

import (
	"context"
	"errors"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	acmtypes "github.com/aws/aws-sdk-go-v2/service/acm/types"
)

// Pulumi's own certificate lookup only searches by domain, so reading a given
// ARN calls ACM directly.

// Details is what Anvil checks about a certificate.
type Details struct {
	Status   string
	Imported bool
	Names    []string
	Expires  time.Time
}

// ErrNotFound means ACM has no certificate with the ARN.
var ErrNotFound = errors.New("certificate not found")

// Describe reads a certificate from ACM. Tests replace it.
var Describe = describe

func describe(ctx context.Context, arn string) (*Details, error) {
	region, _, err := ParseARN(arn)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return nil, err
	}
	out, err := acm.NewFromConfig(cfg).DescribeCertificate(ctx, &acm.DescribeCertificateInput{CertificateArn: aws.String(arn)})
	if err != nil {
		var missing *acmtypes.ResourceNotFoundException
		if errors.As(err, &missing) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	c := out.Certificate
	return &Details{
		Status:   string(c.Status),
		Imported: c.Type == acmtypes.CertificateTypeImported,
		Names:    append([]string{aws.ToString(c.DomainName)}, c.SubjectAlternativeNames...),
		Expires:  aws.ToTime(c.NotAfter),
	}, nil
}
