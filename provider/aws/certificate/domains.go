package certificate

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/anvil-cloud/anvil/provider/internal/awssite"
)

// hostname is a domain name, with an optional leading wildcard.
var hostname = regexp.MustCompile(`^(\*\.)?([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z0-9-]+$`)

// validateArgs returns the cleaned domains and the DNS zone they share.
func validateArgs(args CertificateArgs) (domains []string, zone string, err error) {
	if len(args.Domains) == 0 {
		return nil, "", errors.New("domains is empty; list the addresses the certificate covers")
	}
	explicitZone := ""
	if args.Dns != nil {
		explicitZone = clean(args.Dns.Zone)
	}
	seen := map[string]bool{}
	for _, raw := range args.Domains {
		d := clean(raw)
		if !hostname.MatchString(d) {
			return nil, "", fmt.Errorf("%q isn't a domain name; use e.g. app.example.com or *.example.com", raw)
		}
		if seen[d] {
			return nil, "", fmt.Errorf("domains lists %s twice", d)
		}
		seen[d] = true

		base := baseName(d)
		z := explicitZone
		if z == "" {
			z = clean(awssite.ExtractZoneName(base))
		}
		if base != z && !strings.HasSuffix(base, "."+z) {
			return nil, "", fmt.Errorf("%s is not in zone %s", d, z)
		}
		if zone != "" && z != zone {
			return nil, "", fmt.Errorf("domains are in two DNS zones (%s and %s); use one Certificate per zone, "+
				"or set dns.zone if they share a zone", zone, z)
		}
		zone = z
		domains = append(domains, d)
	}
	slices.Sort(domains) // reordering the list isn't a new certificate
	return domains, zone, nil
}

// baseName drops the wildcard: *.example.com is validated as example.com.
func baseName(domain string) string { return strings.TrimPrefix(domain, "*.") }

// clean normalises a name so two spellings of it compare equal.
func clean(s string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".") }
