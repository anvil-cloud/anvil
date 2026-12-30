package cognitouserpool

import (
	"github.com/anvil-cloud/anvil/provider/internal/cert"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// checkCertificate fails early on a certificate the hosted UI's custom domain
// can't use. Cognito serves it through CloudFront.
func checkCertificate(ctx *pulumi.Context, parent pulumi.Resource, ui *HostedUiArgs) error {
	return cert.CheckNow(ctx, parent, ui.AcmCertificateArn, cert.Need{
		Field:     "hostedUi.acmCertificateArn",
		Region:    cert.CloudFrontRegion,
		RegionWhy: "Cognito serves custom domains through CloudFront, which only uses certificates from " + cert.CloudFrontRegion,
		Hosts:     []string{ui.Domain},
	})
}
