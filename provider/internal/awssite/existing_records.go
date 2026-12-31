package awssite

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/anvil-cloud/anvil/provider/internal/dnsrecord"
)

// findRecords reads the address records a name has. Tests replace it.
var findRecords = dnsrecord.AddressRecords

// checkExistingRecords fails when a hostname already has records this stage
// doesn't manage. The DNS provider refuses them too, but only at the end of the
// deploy, after CloudFront has changed.
//
// The CLI lists what the stage manages in ANVIL_MANAGED_DNS
// (cmd/anvil/cmd/keep_dns.go). Without it, or when DNS can't be read, the check
// is skipped: nothing is overwritten either way.
func (d *SiteDomain) checkExistingRecords() error {
	list, ok := os.LookupEnv("ANVIL_MANAGED_DNS")
	if !ok || (d.Provider != DNSRoute53 && d.Provider != DNSCloudflare) {
		return nil
	}
	managed := strings.Split(list, ",")
	ctx, cancel := context.WithTimeout(d.ctx.Context(), 20*time.Second)
	defer cancel()

	for _, host := range d.names() {
		types, err := findRecords(ctx, d.Provider, d.zoneID, d.roleArn, host)
		if err != nil {
			_ = d.ctx.Log.Debug(fmt.Sprintf("couldn't check for existing records on %s: %v", host, err), nil)
			continue
		}
		types = slices.DeleteFunc(types, func(t string) bool {
			return slices.Contains(managed, d.Provider+"|"+strings.ToLower(host)+"|"+t)
		})
		if len(types) == 0 {
			continue
		}
		where := "Route53"
		if d.Provider == DNSCloudflare {
			where = "Cloudflare"
		}
		return fmt.Errorf("%s already has DNS records in %s that this stage doesn't manage (%s), and Anvil never overwrites them. "+
			"Delete them, then deploy. If they serve a live site, it's offline until the deploy finishes",
			host, where, strings.Join(types, ", "))
	}
	return nil
}
