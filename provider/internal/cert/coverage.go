package cert

import (
	"errors"
	"fmt"
	"strings"
)

// Covers reports whether a certificate for names is valid for host. A wildcard
// covers exactly one level: *.example.com covers a.example.com, but not
// example.com or a.b.example.com.
func Covers(names []string, host string) bool {
	host = strings.ToLower(host)
	for _, n := range names {
		n = strings.ToLower(n)
		if n == host {
			return true
		}
		if base, ok := strings.CutPrefix(n, "*."); ok {
			if _, parent, found := strings.Cut(host, "."); found && parent == base {
				return true
			}
		}
	}
	return false
}

// checkCoverage fails when a host the component serves isn't covered.
func checkCoverage(d *Details, need Need) error {
	var missing []string
	for _, h := range need.Hosts {
		if !Covers(d.Names, h) {
			missing = append(missing, h)
		}
	}
	if len(missing) > 0 {
		msg := fmt.Sprintf("%s doesn't cover %s; it covers %s. Use a certificate that includes it. A wildcard covers one level only",
			need.Field, strings.Join(missing, " or "), strings.Join(unique(d.Names), ", "))
		if need.UncoveredHint != "" {
			msg += ". " + need.UncoveredHint
		}
		return errors.New(msg)
	}
	return nil
}

// unique drops repeats: ACM lists the main domain among the other names too.
func unique(names []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}
