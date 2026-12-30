package certificate

import (
	"strings"
	"testing"

	"github.com/anvil-cloud/anvil/provider/sites"
)

func TestValidateArgs(t *testing.T) {
	cases := []struct {
		name    string
		domains []string
		zone    string
		want    string
	}{
		{"one", []string{"App.Example.com."}, "", ""},
		{"country domain with its zone", []string{"example.co.uk", "*.example.co.uk"}, "example.co.uk", ""},
		{"empty", nil, "", "domains is empty"},
		{"URL", []string{"https://app.example.com"}, "", "isn't a domain name"},
		{"wildcard in the middle", []string{"app.*.example.com"}, "", "isn't a domain name"},
		{"twice", []string{"app.example.com", "APP.example.com"}, "", "twice"},
		{"two zones", []string{"app.example.com", "app.example.org"}, "", "two DNS zones"},
		{"outside dns.zone", []string{"app.example.com"}, "example.org", "not in zone"},
	}
	for _, c := range cases {
		_, _, err := validateArgs(CertificateArgs{Domains: c.domains, Dns: &sites.SiteDnsArgs{Zone: c.zone}})
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}
