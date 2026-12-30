package apigateway

import (
	"context"
	"strings"
	"testing"

	"github.com/anvil-cloud/anvil/provider/internal/cert"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

type sydney struct{}

func (sydney) NewResource(args pulumi.MockResourceArgs) (string, resource.PropertyMap, error) {
	return args.Name + "_id", args.Inputs, nil
}

func (sydney) Call(args pulumi.MockCallArgs) (resource.PropertyMap, error) {
	return resource.PropertyMap{
		"accountId": resource.NewStringProperty("111111111111"),
		"region":    resource.NewStringProperty("ap-southeast-2"),
	}, nil
}

func TestOwnCertificateIsChecked(t *testing.T) {
	old := cert.Describe
	cert.Describe = func(context.Context, string) (*cert.Details, error) {
		return &cert.Details{Status: "ISSUED", Names: []string{"api.example.com"}}, nil
	}
	defer func() { cert.Describe = old }()

	noDNS := false
	cases := map[string]struct{ arn, domain, want string }{
		"good":          {"arn:aws:acm:ap-southeast-2:111111111111:certificate/a", "api.example.com", ""},
		"site's region": {"arn:aws:acm:us-east-1:111111111111:certificate/a", "api.example.com", "the API is in ap-southeast-2"},
		"other account": {"arn:aws:acm:ap-southeast-2:222222222222:certificate/a", "api.example.com", "belongs to account 222222222222"},
		"not covered":   {"arn:aws:acm:ap-southeast-2:111111111111:certificate/a", "app.example.com", "doesn't cover app.example.com"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := pulumi.RunErr(func(ctx *pulumi.Context) error {
				_, err := SetupBase(ctx, "api", "dev", "x", &DomainConfig{Name: c.domain, CertificateArn: c.arn, Dns: &noDNS}, 30, nil)
				return err
			}, pulumi.WithMocks("p", "s", sydney{}))
			if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
				t.Errorf("error = %v, want %q", err, c.want)
			}
		})
	}
}
