package awssite

import (
	"fmt"

	"github.com/anvil-cloud/anvil/provider/sites"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// A site's custom domain. NewSiteDomain runs before CloudFront exists:
//
//  1. Hostname: the stage's name, and the www pair on prod (hostname.go).
//  2. DNS: the provider and its zone; none for a site that brings its
//     certificate and sets no provider (dnszone.go).
//  3. Settings: refuse contradictions, warn about risks (domain_checks.go).
//  4. Existing records: refuse to take over a name (existing_records.go).
//  5. Certificate: check the user's, or issue one (certificate.go).
//
// PointAt runs after, and creates the site's records (domain_records.go).

// DomainInputs describes a site's custom domain.
type DomainInputs struct {
	// Domain is the production hostname the user configured.
	Domain string
	// Dns is the optional dns block from the component's args.
	Dns *sites.SiteDnsArgs
	// WwwRedirect is the component's wwwRedirect input (nil = default on).
	WwwRedirect *bool
	// CertificateArn lists the user's own certificates. When it has a list for
	// this environment, Anvil issues none and only writes DNS records if dns
	// names a provider.
	CertificateArn *sites.SiteCertificateArgs
	// Stage and Environment come from the anvil config ("prod" | "nonprod").
	Stage       string
	Environment string
	// OriginProtection and WafAttached come from the hosting layer; they
	// decide the proxy warnings and whether Anvil adds the Cloudflare rule.
	OriginProtection bool
	WafAttached      bool
}

// SiteDomain is a site's resolved custom domain: the hostnames for this
// stage, the ACM certificate, and where the DNS records live.
type SiteDomain struct {
	// Hostname is the canonical name CloudFront serves for this stage.
	Hostname string
	// RedirectFrom is the other half of the apex/www pair, redirected to
	// Hostname. Empty when there's no pairing.
	RedirectFrom string

	// CertARN is the ACM certificate ARN, ready for CloudFront: issued, or
	// checked when the user brought it.
	CertARN pulumi.StringOutput
	// Dependencies must finish before CloudFront uses the certificate. Empty
	// for a certificate the user brought.
	Dependencies []pulumi.Resource

	*DNSZone
	proxied          bool
	originProtection bool
	certInfo         pulumi.StringOutput
}

// NewSiteDomain resolves the stage's hostnames, certificate and DNS provider.
// With a certificate from the user it only checks it. Otherwise it issues one
// in us-east-1 and, unless the provider is manual, adds its validation records.
// Call PointAt once the CloudFront distribution exists.
func NewSiteDomain(ctx *pulumi.Context, parent pulumi.Resource, name string, in DomainInputs) (*SiteDomain, error) {
	dns := in.Dns
	if dns == nil {
		dns = &sites.SiteDnsArgs{}
	}

	hostname, zone, err := ResolveHostname(in.Domain, dns.Zone, in.Stage, in.Environment)
	if err != nil {
		return nil, err
	}
	wwwRedirect := in.WwwRedirect == nil || *in.WwwRedirect
	arns, certField := in.CertificateArn.ForEnvironment(in.Environment)

	d := &SiteDomain{
		Hostname:         hostname,
		RedirectFrom:     PairedName(hostname, zone, in.Environment, wwwRedirect),
		proxied:          dns.Cloudflare == nil || dns.Cloudflare.Proxied == nil || *dns.Cloudflare.Proxied,
		originProtection: in.OriginProtection,
	}

	if d.DNSZone, err = openSiteZone(ctx, parent, name, zone, dns, arns != nil); err != nil {
		return nil, err
	}
	if err := d.checkOptions(in, dns); err != nil {
		return nil, err
	}
	if err := d.checkExistingRecords(); err != nil {
		return nil, err
	}

	if arns != nil {
		return d, d.useCertificate(arns, certField)
	}
	if in.CertificateArn != nil {
		ctx.Log.Warn(fmt.Sprintf("%s isn't set, so Anvil issues a certificate for %s.", certField, hostname), &pulumi.LogArgs{Resource: parent})
	}
	return d, d.issueCertificate()
}

// names is the canonical hostname followed by the redirect name, if any.
func (d *SiteDomain) names() []string {
	if d.RedirectFrom == "" {
		return []string{d.Hostname}
	}
	return []string{d.Hostname, d.RedirectFrom}
}
