package apigateway

import (
	"fmt"

	"github.com/anvil-cloud/anvil/provider/internal/cert"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// checkCertificate fails early on a certificate API Gateway would refuse.
func checkCertificate(ctx *pulumi.Context, domain *DomainConfig, parent pulumi.Resource) error {
	region, err := aws.GetRegion(ctx, &aws.GetRegionArgs{}, pulumi.Parent(parent))
	if err != nil {
		return fmt.Errorf("couldn't read which AWS region this API deploys to: %w", err)
	}
	return cert.CheckNow(ctx, parent, domain.CertificateArn, cert.Need{
		Field:     "domain.certificateArn",
		Region:    region.Region,
		RegionWhy: "the API is in " + region.Region + " and needs a certificate from there",
		Hosts:     []string{domain.Name},
	})
}
