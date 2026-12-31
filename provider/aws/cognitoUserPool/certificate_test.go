package cognitouserpool

import (
	"context"
	"strings"
	"testing"

	"github.com/anvil-cloud/anvil/provider/internal/cert"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

type account struct{}

func (account) NewResource(args pulumi.MockResourceArgs) (string, resource.PropertyMap, error) {
	return args.Name + "_id", args.Inputs, nil
}

func (account) Call(pulumi.MockCallArgs) (resource.PropertyMap, error) {
	return resource.PropertyMap{"accountId": resource.NewStringProperty("111111111111")}, nil
}

func TestHostedUiCertificate(t *testing.T) {
	old := cert.Describe
	cert.Describe = func(context.Context, string) (*cert.Details, error) {
		return &cert.Details{Status: "ISSUED", Names: []string{"*.example.com"}}, nil
	}
	defer func() { cert.Describe = old }()

	cases := map[string]struct{ region, domain, want string }{
		"good":         {"us-east-1", "auth.example.com", ""},
		"wrong region": {"ap-southeast-2", "auth.example.com", "is in ap-southeast-2"},
		"not covered":  {"us-east-1", "auth.dev.example.com", "doesn't cover auth.dev.example.com"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := pulumi.RunErr(func(ctx *pulumi.Context) error {
				return checkCertificate(ctx, nil, &HostedUiArgs{
					Domain: c.domain, AcmCertificateArn: "arn:aws:acm:" + c.region + ":111111111111:certificate/a",
				})
			}, pulumi.WithMocks("p", "s", account{}))
			if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
				t.Errorf("error = %v, want %q", err, c.want)
			}
		})
	}
}
