package awssite

import (
	"fmt"
	"os"
	"strings"

	"github.com/anvil-cloud/anvil/provider/sites"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/route53"
	"github.com/pulumi/pulumi-cloudflare/sdk/v6/go/cloudflare"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// DNS providers a site's records can be created in.
const (
	DNSRoute53    = "route53"
	DNSCloudflare = "cloudflare"
	DNSManual     = "manual"
)

// DNSZone is where a component's DNS records go.
type DNSZone struct {
	// Provider is the resolved DNS provider: route53, cloudflare or manual.
	Provider string

	ctx             *pulumi.Context
	parent          pulumi.Resource
	name            string
	zone            string
	zoneID          string
	addOnly         bool // dns.route53.addOnly
	roleArn         string
	route53Provider pulumi.ProviderResource // set when dns.route53.roleArn is used
}

// SelectDNSProvider returns the provider the dns block asks for: "route53",
// "cloudflare" or "manual", or "" when none is set (auto-detect). Setting more
// than one is an error.
func SelectDNSProvider(dns *sites.SiteDnsArgs) (string, error) {
	if dns == nil {
		return "", nil
	}
	var set []string
	if dns.Route53 != nil {
		set = append(set, DNSRoute53)
	}
	if dns.Cloudflare != nil {
		set = append(set, DNSCloudflare)
	}
	if dns.Manual != nil && *dns.Manual {
		set = append(set, DNSManual)
	}
	switch len(set) {
	case 0:
		return "", nil
	case 1:
		return set[0], nil
	}
	return "", fmt.Errorf("dns sets %s; set only one of route53, cloudflare or manual", strings.Join(set, " and "))
}

// openSiteZone is OpenDNSZone, except that a site with its own certificate and
// no provider set is left alone: no zone lookup, no records.
func openSiteZone(ctx *pulumi.Context, parent pulumi.Resource, name, zone string, dns *sites.SiteDnsArgs, ownCert bool) (*DNSZone, error) {
	if ownCert {
		requested, err := SelectDNSProvider(dns)
		if err != nil {
			return nil, err
		}
		if requested == "" {
			return &DNSZone{Provider: DNSManual, ctx: ctx, parent: parent, name: name, zone: zone}, nil
		}
	}
	return OpenDNSZone(ctx, parent, name, zone, dns)
}

// OpenDNSZone picks the DNS provider and looks up its zone. An explicit
// provider must work or the deploy fails; with none set, Anvil uses Route53
// when it finds a matching zone and falls back to manual otherwise.
func OpenDNSZone(ctx *pulumi.Context, parent pulumi.Resource, name, zone string, dns *sites.SiteDnsArgs) (*DNSZone, error) {
	d := &DNSZone{ctx: ctx, parent: parent, name: name, zone: zone}
	requested, err := SelectDNSProvider(dns)
	if err != nil {
		return nil, err
	}
	if dns != nil && dns.Route53 != nil {
		d.roleArn, d.addOnly = dns.Route53.RoleArn, dns.Route53.AddOnly
	}
	if d.roleArn != "" {
		p, err := aws.NewProvider(ctx, name+"-dns", &aws.ProviderArgs{
			Region: pulumi.String(usEast1),
			AssumeRoles: aws.ProviderAssumeRoleArray{aws.ProviderAssumeRoleArgs{
				RoleArn:     pulumi.String(d.roleArn),
				SessionName: pulumi.String("anvil-dns"),
			}},
		}, pulumi.Parent(parent))
		if err != nil {
			return nil, err
		}
		d.route53Provider = p
	}

	switch requested {
	case "":
		if id, ok := d.lookupRoute53Zone(); ok {
			d.Provider, d.zoneID = DNSRoute53, id
			return d, nil
		}
		ctx.Log.Warn(fmt.Sprintf("No Route53 hosted zone for %s in this account, so Anvil isn't creating DNS records. "+
			"Add the records in the dnsRecords output yourself, or set dns.route53, dns.cloudflare or dns.manual.", zone),
			&pulumi.LogArgs{Resource: parent})
		d.Provider = DNSManual
	case DNSRoute53:
		id, ok := d.lookupRoute53Zone()
		if !ok {
			if d.roleArn != "" {
				return nil, fmt.Errorf("dns.route53 is set but no public hosted zone for %s was found through roleArn %s; "+
					"check the role can be assumed and allows route53:ListHostedZonesByName", zone, d.roleArn)
			}
			return nil, fmt.Errorf("dns.route53 is set but this account has no public hosted zone for %s; "+
				"create one, set dns.route53.roleArn to a role in the account that has it, set dns.zone, or use dns.manual", zone)
		}
		d.Provider, d.zoneID = DNSRoute53, id
	case DNSCloudflare:
		if os.Getenv("CLOUDFLARE_API_TOKEN") == "" {
			return nil, fmt.Errorf("dns.cloudflare is set but CLOUDFLARE_API_TOKEN isn't; set it to a token with " +
				"Zone > Zone > Read and Zone > DNS > Edit on the zone, or use dns.manual")
		}
		found, err := cloudflare.LookupZone(ctx, &cloudflare.LookupZoneArgs{
			Filter: &cloudflare.GetZoneFilter{Name: pulumi.StringRef(zone), Match: "all"},
		})
		if err != nil || found == nil || found.Id == "" {
			return nil, fmt.Errorf("couldn't find Cloudflare zone %s with this API token (it needs Zone > Zone > Read; "+
				"set dns.zone if the zone is named differently): %v", zone, err)
		}
		d.Provider, d.zoneID = DNSCloudflare, found.Id
	default: // DNSManual
		d.Provider = DNSManual
	}
	return d, nil
}

func (d *DNSZone) lookupRoute53Zone() (string, bool) {
	var opts []pulumi.InvokeOption
	if d.route53Provider != nil {
		opts = append(opts, pulumi.Provider(d.route53Provider))
	}
	zone, err := route53.LookupZone(d.ctx, &route53.LookupZoneArgs{
		Name:        pulumi.StringRef(d.zone + "."),
		PrivateZone: pulumi.BoolRef(false),
	}, opts...)
	if err != nil || zone == nil {
		return "", false
	}
	return zone.ZoneId, true
}

func (d *DNSZone) route53Opts() []pulumi.ResourceOption {
	opts := []pulumi.ResourceOption{pulumi.Parent(d.parent)}
	if d.route53Provider != nil {
		opts = append(opts, pulumi.Provider(d.route53Provider))
	}
	return opts
}

// comment marks a Cloudflare record or rule as Anvil's.
func (d *DNSZone) comment(what string) string {
	return fmt.Sprintf("Managed by Anvil (%s %s, %s)", d.ctx.Project(), d.name, what)
}
