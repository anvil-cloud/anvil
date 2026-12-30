package certificate

import (
	"slices"
	"strings"
	"testing"

	"github.com/anvil-cloud/anvil/provider/sites"
)

func TestApexAndWildcardShareOneRecord(t *testing.T) {
	m := run(t, CertificateArgs{
		Domains: []string{"example.com", "*.example.com", "app.dev.example.com"},
		Dns:     &sites.SiteDnsArgs{Route53: &sites.SiteDnsRoute53Args{RoleArn: "arn:aws:iam::999999999999:role/dns"}},
	})
	var records []string
	for name, typ := range m.types {
		if strings.Contains(typ, "route53/record") {
			t.Errorf("%s can be changed or deleted; want the add-only record", name)
		}
		if typ == "anvil:dns:ValidationRecord" {
			records = append(records, name)
			if got := m.ins[name]["roleArn"].StringValue(); got != "arn:aws:iam::999999999999:role/dns" {
				t.Errorf("%s role = %s", name, got)
			}
		}
	}
	slices.Sort(records)
	if want := []string{"app-validation-app.dev.example.com", "app-validation-example.com"}; !slices.Equal(records, want) {
		t.Errorf("records = %v, want %v", records, want)
	}
}

func TestManualAddsNoRecords(t *testing.T) {
	yes := true
	m := run(t, CertificateArgs{Domains: []string{"app.example.com"}, Dns: &sites.SiteDnsArgs{Manual: &yes}})
	for name, typ := range m.types {
		if strings.Contains(typ, "Record") {
			t.Errorf("created %s", name)
		}
	}
}
