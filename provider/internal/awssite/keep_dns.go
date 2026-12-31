package awssite

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/anvil-cloud/anvil/provider/sites"
)

// KeepDNSManifestPath is where build mode records every site with a domain, and
// which of its DNS records must survive a settings change, so `anvil deploy` can stop managing them
// without deleting them. Must match cmd/anvil/cmd/keep_dns.go.
const KeepDNSManifestPath = ".anvil/keep-dns.json"

// What to keep if an earlier deploy created it.
const (
	// KeepAllDNS: the site brings its certificate and Anvil no longer manages
	// its DNS. Deleting the records would take a live site offline.
	KeepAllDNS = "all"
	// KeepValidationDNS: only the certificate's validation record, which
	// another certificate for the same name may need to renew.
	KeepValidationDNS = "validation"
)

// KeepDNSEntry is one site in the manifest.
type KeepDNSEntry struct {
	Type string `json:"type"`
	Name string `json:"name"`
	Keep string `json:"keep"` // empty: nothing
}

var keepDNSMu sync.Mutex

// keepDNS decides what a site keeps. Empty for a site Anvil manages fully.
func keepDNS(certificate *sites.SiteCertificateArgs, dns *sites.SiteDnsArgs, environment string) string {
	arns, _ := certificate.ForEnvironment(environment)
	requested, err := SelectDNSProvider(dns)
	switch {
	case err != nil:
		return ""
	case arns != nil && (requested == "" || requested == DNSManual):
		return KeepAllDNS
	case arns != nil, dns != nil && dns.Route53 != nil && dns.Route53.AddOnly:
		return KeepValidationDNS
	}
	return ""
}

// checkSeen stops a deploy that would delete a live site's DNS records because
// the discovery run failed before reaching the site. The CLI lists such sites
// in ANVIL_UNSEEN_SITES (cmd/anvil/cmd/keep_dns.go).
func checkSeen(typeToken, name string) error {
	if !slices.Contains(strings.Split(os.Getenv("ANVIL_UNSEEN_SITES"), ","), typeToken+"::"+name) {
		return nil
	}
	return errors.New("can't tell which DNS records to keep, so nothing was changed: Anvil's first pass over your program " +
		"failed before it reached this site. In that pass, outputs are empty strings; make sure code that runs before the site copes with that")
}

// RecordKeepDNS writes the site to the manifest in build mode. Call it first
// thing in the component, so a later failure can't lose the entry.
func RecordKeepDNS(typeToken, name, domain string, certificate *sites.SiteCertificateArgs, dns *sites.SiteDnsArgs, environment string) error {
	keep := keepDNS(certificate, dns, environment)
	if domain == "" {
		return nil
	}
	if os.Getenv("ANVIL_BUILD_MODE") != "true" {
		if keep == "" {
			return nil
		}
		return checkSeen(typeToken, name)
	}
	keepDNSMu.Lock()
	defer keepDNSMu.Unlock()

	var entries []KeepDNSEntry
	if data, err := os.ReadFile(KeepDNSManifestPath); err == nil {
		_ = json.Unmarshal(data, &entries)
	}
	data, err := json.MarshalIndent(append(entries, KeepDNSEntry{Type: typeToken, Name: name, Keep: keep}), "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(".anvil", 0755); err != nil {
		return err
	}
	return os.WriteFile(KeepDNSManifestPath, data, 0644)
}
