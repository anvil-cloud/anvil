package awssite

import (
	"fmt"
	"regexp"
	"strings"
)

var invalidLabelChars = regexp.MustCompile(`[^a-z0-9-]+`)

// StageLabel turns a stage name into a DNS label: lowercase letters, digits
// and single hyphens, at most 63 characters.
func StageLabel(stage string) (string, error) {
	label := invalidLabelChars.ReplaceAllString(strings.ToLower(stage), "-")
	for strings.Contains(label, "--") {
		label = strings.ReplaceAll(label, "--", "-")
	}
	label = strings.Trim(label, "-")
	if len(label) > 63 {
		label = strings.Trim(label[:63], "-")
	}
	if label == "" {
		return "", fmt.Errorf("stage %q can't be used in a hostname; use letters, digits and hyphens", stage)
	}
	return label, nil
}

// ResolveHostname returns the hostname a stage serves and its zone. Prod
// stages use domain as-is. Other stages insert the stage label just above the
// zone: www.example.com → www.<stage>.example.com, example.com →
// <stage>.example.com.
func ResolveHostname(domain, zone, stage, environment string) (hostname, resolvedZone string, err error) {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	zone = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(zone)), ".")
	if zone == "" {
		zone = strings.TrimSuffix(ExtractZoneName(domain), ".")
	}
	if domain != zone && !strings.HasSuffix(domain, "."+zone) {
		return "", "", fmt.Errorf("domain %q is not in zone %q", domain, zone)
	}
	if environment == "prod" {
		return domain, zone, nil
	}
	label, err := StageLabel(stage)
	if err != nil {
		return "", "", err
	}
	return strings.TrimSuffix(domain, zone) + label + "." + zone, zone, nil
}

// LevelsBelowZone counts how many labels a hostname has below its zone: 0
// for the zone itself, 1 for www.example.com, 2 for www.dev.example.com.
// Cloudflare's free certificate covers up to 1.
func LevelsBelowZone(hostname, zone string) int {
	if hostname == zone || !strings.HasSuffix(hostname, "."+zone) {
		return 0
	}
	return strings.Count(strings.TrimSuffix(hostname, "."+zone), ".") + 1
}

// PairedName returns the other half of the apex/www pair for a prod
// hostname: www.<zone> for the apex, the apex for www.<zone>. Empty for
// non-prod stages, other subdomains, or when the pairing is turned off.
func PairedName(hostname, zone, environment string, enabled bool) string {
	if environment != "prod" || !enabled {
		return ""
	}
	switch hostname {
	case zone:
		return "www." + zone
	case "www." + zone:
		return zone
	}
	return ""
}
