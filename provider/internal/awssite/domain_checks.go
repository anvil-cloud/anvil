package awssite

import (
	"fmt"
	"strings"

	"github.com/anvil-cloud/anvil/provider/sites"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// checkOptions rejects contradictory settings and logs the warnings that
// explain what a setting does or doesn't protect.
func (d *SiteDomain) checkOptions(in DomainInputs, dns *sites.SiteDnsArgs) error {
	ctx, log := d.ctx, &pulumi.LogArgs{Resource: d.parent}

	if in.WwwRedirect != nil && *in.WwwRedirect && in.Environment == "prod" && d.RedirectFrom == "" {
		ctx.Log.Warn(fmt.Sprintf("wwwRedirect only pairs a zone's apex with its www name; %s is neither, so there's nothing to redirect.", d.Hostname), log)
	}
	if d.Provider != DNSCloudflare {
		if in.OriginProtection {
			ctx.Log.Info("Origin protection enabled: CloudFront only accepts requests carrying the "+
				OriginSecretHeader+" header. Configure your CDN/proxy to send it on every request, "+
				"with the originSecret output as the value — until then the site returns 403.", log)
		}
		return nil
	}

	// Cloudflare from here on.
	if !d.proxied {
		if in.OriginProtection {
			return fmt.Errorf("originProtection needs Cloudflare's proxy to add the %s header, but dns.cloudflare.proxied is false: "+
				"visitors would reach CloudFront without it and get 403. Remove one of the two settings", OriginSecretHeader)
		}
		return nil
	}

	ctx.Log.Info(fmt.Sprintf("%s is proxied through Cloudflare. The zone's SSL/TLS mode must be \"Full (strict)\"; "+
		"\"Flexible\" makes CloudFront redirect Cloudflare back to HTTPS forever.", d.Hostname), log)

	for _, host := range d.names() {
		if LevelsBelowZone(host, d.zone) > 1 {
			ctx.Log.Warn(fmt.Sprintf("%s is more than one level below %s. Cloudflare's free certificate doesn't cover it while proxied, "+
				"so browsers get a certificate error unless the zone has Advanced Certificate Manager with Total TLS. "+
				"Set dns.cloudflare.proxied to false to serve it straight from CloudFront.", host, d.zone), log)
		}
	}
	if in.OriginProtection {
		ctx.Log.Info(fmt.Sprintf("Origin protection enabled: Anvil adds a Cloudflare Transform Rule sending the %s header for %s. "+
			"It uses one of the zone's Transform Rules (Free 10, Pro 25, Business 50, Enterprise 300), "+
			"and the API token needs Zone > Transform Rules > Edit.", OriginSecretHeader, strings.Join(d.names(), " and ")), log)
	} else {
		ctx.Log.Warn(fmt.Sprintf("%s is proxied through Cloudflare, but CloudFront still accepts requests sent to it directly, "+
			"bypassing Cloudflare's WAF, bot protection and rate limits. Set originProtection to true to accept only traffic from Cloudflare.", d.Hostname), log)
	}
	if in.WafAttached {
		ctx.Log.Warn("An AWS WAF is attached and the site is proxied through Cloudflare, so the WAF sees Cloudflare's IP addresses "+
			"instead of visitors'. Rate-based, IP and geo rules then apply to Cloudflare as a whole and can block real users. "+
			"Set clientIpHeader: 'CF-Connecting-IP' on the Waf, together with originProtection so the header can't be forged.", log)
	}
	return nil
}
