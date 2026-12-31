package awssite

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

type noMocks struct{}

func (noMocks) NewResource(a pulumi.MockResourceArgs) (string, resource.PropertyMap, error) {
	return a.Name, a.Inputs, nil
}
func (noMocks) Call(pulumi.MockCallArgs) (resource.PropertyMap, error) { return nil, nil }

func TestCheckExistingRecords(t *testing.T) {
	const mine = "route53|app.example.com|A,route53|app.example.com|AAAA"
	unset := "unset"
	cases := []struct {
		name, provider, managed string
		found                   []string
		readErr                 error
		want                    string
	}{
		{"new name", DNSRoute53, "", nil, nil, ""},
		{"the stage's own records", DNSRoute53, mine, []string{"A", "AAAA"}, nil, ""},
		{"records kept from an earlier deploy", DNSRoute53, "", []string{"A", "AAAA"}, nil, "app.example.com already has DNS records in Route53 that this stage doesn't manage (A, AAAA)"},
		{"someone's CNAME next to nothing managed", DNSRoute53, "route53|other.example.com|A", []string{"CNAME"}, nil, "(CNAME)"},
		{"same name, managed in another provider", DNSCloudflare, mine, []string{"A"}, nil, "in Cloudflare"},
		{"DNS can't be read", DNSRoute53, "", []string{"A"}, errors.New("AccessDenied"), ""},
		{"run without the CLI", DNSRoute53, unset, []string{"A"}, nil, ""},
		{"manual DNS", DNSManual, "", []string{"A"}, nil, ""},
	}
	old := findRecords
	defer func() { findRecords = old }()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("ANVIL_MANAGED_DNS", c.managed)
			if c.managed == unset {
				os.Unsetenv("ANVIL_MANAGED_DNS")
			}
			findRecords = func(context.Context, string, string, string, string) ([]string, error) { return c.found, c.readErr }
			err := pulumi.RunErr(func(ctx *pulumi.Context) error {
				d := &SiteDomain{Hostname: "app.example.com", DNSZone: &DNSZone{Provider: c.provider, ctx: ctx}}
				got := d.checkExistingRecords()
				if (got == nil) != (c.want == "") || (got != nil && !strings.Contains(got.Error(), c.want)) {
					t.Errorf("got %v, want %q", got, c.want)
				}
				return nil
			}, pulumi.WithMocks("p", "s", noMocks{}))
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
