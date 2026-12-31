package awssite

import (
	"testing"

	"github.com/anvil-cloud/anvil/provider/sites"
)

func TestSelectDNSProvider(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name    string
		dns     *sites.SiteDnsArgs
		want    string
		wantErr bool
	}{
		{"nil", nil, "", false},
		{"empty", &sites.SiteDnsArgs{}, "", false},
		{"zone only", &sites.SiteDnsArgs{Zone: "example.co.uk"}, "", false},
		{"route53", &sites.SiteDnsArgs{Route53: &sites.SiteDnsRoute53Args{}}, "route53", false},
		{"cloudflare", &sites.SiteDnsArgs{Cloudflare: &sites.SiteDnsCloudflareArgs{}}, "cloudflare", false},
		{"manual", &sites.SiteDnsArgs{Manual: &yes}, "manual", false},
		{"manual false is auto", &sites.SiteDnsArgs{Manual: &no}, "", false},
		{"two set", &sites.SiteDnsArgs{Route53: &sites.SiteDnsRoute53Args{}, Cloudflare: &sites.SiteDnsCloudflareArgs{}}, "", true},
		{"cloudflare and manual", &sites.SiteDnsArgs{Cloudflare: &sites.SiteDnsCloudflareArgs{}, Manual: &yes}, "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := SelectDNSProvider(c.dns)
			if (err != nil) != c.wantErr || got != c.want {
				t.Fatalf("got (%q, %v), want (%q, err=%v)", got, err, c.want, c.wantErr)
			}
		})
	}
}
