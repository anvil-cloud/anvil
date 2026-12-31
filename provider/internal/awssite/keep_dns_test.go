package awssite

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/anvil-cloud/anvil/provider/sites"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func TestKeepDNS(t *testing.T) {
	yes := true
	own := &sites.SiteCertificateArgs{Prod: pulumi.StringArray{pulumi.String("arn")}}
	addOnly := &sites.SiteDnsArgs{Route53: &sites.SiteDnsRoute53Args{AddOnly: true}}
	cases := []struct {
		name string
		cert *sites.SiteCertificateArgs
		dns  *sites.SiteDnsArgs
		env  string
		want string
	}{
		{"plain site", nil, nil, "prod", ""},
		{"own certificate", own, nil, "prod", KeepAllDNS},
		{"own certificate, manual", own, &sites.SiteDnsArgs{Manual: &yes}, "prod", KeepAllDNS},
		{"own certificate, other environment", own, nil, "nonprod", ""},
		{"own certificate, Anvil keeps the records", own, &sites.SiteDnsArgs{Route53: &sites.SiteDnsRoute53Args{}}, "prod", KeepValidationDNS},
		{"add only", nil, addOnly, "prod", KeepValidationDNS},
		{"switched to manual without a certificate", nil, &sites.SiteDnsArgs{Manual: &yes}, "prod", ""},
	}
	for _, c := range cases {
		if got := keepDNS(c.cert, c.dns, c.env); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestRecordKeepDNS(t *testing.T) {
	t.Chdir(t.TempDir())
	own := &sites.SiteCertificateArgs{Prod: pulumi.StringArray{pulumi.String("arn")}}
	if err := RecordKeepDNS("t", "web", "example.com", own, nil, "prod"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(KeepDNSManifestPath); err == nil {
		t.Error("written outside build mode")
	}
	t.Setenv("ANVIL_UNSEEN_SITES", "t::docs,t::web")
	if err := RecordKeepDNS("t", "web", "example.com", own, nil, "prod"); err == nil {
		t.Error("deploys although its records would be deleted")
	}
	if err := RecordKeepDNS("t", "web", "example.com", nil, nil, "prod"); err != nil {
		t.Errorf("a site Anvil manages fully is blocked: %v", err)
	}
	t.Setenv("ANVIL_BUILD_MODE", "true")
	for _, name := range []string{"web", "docs"} {
		if err := RecordKeepDNS("t", name, "example.com", own, nil, "prod"); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(KeepDNSManifestPath)
	var entries []KeepDNSEntry
	if err := json.Unmarshal(data, &entries); err != nil || len(entries) != 2 || entries[1].Name != "docs" {
		t.Errorf("entries = %+v, %v", entries, err)
	}
}
