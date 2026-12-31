package webfunction

import (
	"fmt"
	"os"

	"github.com/anvil-cloud/anvil/provider/internal/awssite"
	"github.com/anvil-cloud/anvil/provider/internal/hatch"
	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/cloudfront"
	p "github.com/pulumi/pulumi-go-provider"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

const (
	defaultTimeout      = 30
	defaultLogRetention = "30d"
	typeToken           = "anvil:aws:WebFunction"
)

func NewWebFunction(ctx *pulumi.Context, name string, args WebFunctionArgs, opts ...pulumi.ResourceOption) (*WebFunction, error) {
	if err := validateArgs(name, args); err != nil {
		return nil, err
	}

	w := &WebFunction{name: name}
	token := p.GetTypeToken(ctx)
	if token == "" {
		token = typeToken // outside the provider (unit tests)
	}
	if err := ctx.RegisterComponentResource(token, name, w, opts...); err != nil {
		return nil, err
	}

	if err := awssite.RecordKeepDNS(typeToken, name, args.Domain, args.CertificateArn, args.Dns, provider.NewContext(ctx).Environment); err != nil {
		return nil, fmt.Errorf("WebFunction %q: %w", name, err)
	}

	// ── Build mode: record what the CLI builds, register empty outputs ──
	if os.Getenv("ANVIL_BUILD_MODE") == "true" {
		if err := provider.AppendManifestFunction(manifestEntryFor(name, args)); err != nil {
			return nil, fmt.Errorf("build manifest write failed for %s: %w", name, err)
		}
		empty := pulumi.String("").ToStringOutput()
		w.URL, w.EndpointURL, w.FunctionName, w.FunctionArn = empty, empty, empty, empty
		w.RoleArn, w.CloudFrontDistributionID, w.DNSRecords, w.OriginSecret = empty, empty, empty, empty
		w.CloudFrontDomain = empty
		return w, ctx.RegisterResourceOutputs(w, w.outputs())
	}

	// ── Hosting: protection, WAF, origin protection, security headers ──
	hosting, err := awssite.NewHosting(ctx, w, name, awssite.HostingInputs{
		Protection:       args.Protection,
		Waf:              args.Waf,
		OriginProtection: args.OriginProtection,
		SecurityHeaders:  args.SecurityHeaders,
		Hatch:            args.Hatch,
		WebFunction:      true,
	})
	if err != nil {
		return nil, err
	}

	// ── Custom domain + certificate ──
	// Before the server, so a wrong certificate or a name that already
	// has DNS records fails without changing a running site.
	var certARN pulumi.StringOutput
	var domain *awssite.SiteDomain
	var cfDeps []pulumi.Resource
	hostname := ""
	dnsRecords := pulumi.String("").ToStringOutput()
	if args.Domain != "" {
		anvilCtx := provider.NewContext(ctx)
		noPair := false // an API has no apex/www pair
		domain, err = awssite.NewSiteDomain(ctx, w, name, awssite.DomainInputs{
			Domain:           args.Domain,
			Dns:              args.Dns,
			WwwRedirect:      &noPair,
			CertificateArn:   args.CertificateArn,
			Stage:            anvilCtx.Stage,
			Environment:      anvilCtx.Environment,
			OriginProtection: hosting.OriginProtection(),
			WafAttached:      hosting.WafAttached(),
		})
		if err != nil {
			return nil, fmt.Errorf("custom domain setup failed: %w", err)
		}
		hostname = domain.Hostname
		certARN = domain.CertARN
		cfDeps = append(cfDeps, domain.Dependencies...)
	} else if args.Dns != nil || args.CertificateArn != nil {
		ctx.Log.Warn("certificateArn and dns only apply with a domain; they have no effect here.", &pulumi.LogArgs{Resource: w})
	}

	// ── Web Function origin ──
	zipPath, _ := ctx.GetConfig("anvil:fn-" + name)
	perf := WebFunctionPerformanceArgs{}
	if args.Performance != nil {
		perf = *args.Performance
	}
	origin, err := awssite.NewWebFunctionOrigin(ctx, w, name, awssite.WebFunctionOriginInputs{
		Mode:             hosting.Mode,
		ZipPath:          zipPath,
		Environment:      args.Environment,
		SourceMaps:       boolOr(args.SourceMaps, true),
		Timeout:          timeoutOf(args),
		MaxConcurrency:   perf.MaxConcurrency,
		MaxEnvironments:  perf.MaxEnvironments,
		RateLimit:        perf.RateLimit,
		LogRetentionDays: retentionDays(args.LogRetention),
		Hatch:            args.Hatch,
	})
	if err != nil {
		return nil, err
	}

	// ── CloudFront: every request to the Web Function, nothing cached ──
	if err := hosting.CreateViewerRequestFunction(nil); err != nil {
		return nil, err
	}
	cfArgs := awssite.CloudFrontArgs{
		Name:    name,
		Domain:  hostname,
		CertARN: certARN,
		// No Bucket: there's no static origin, every path goes to the server.
	}
	hosting.ApplyTo(&cfArgs)
	origin.ApplyTo(&cfArgs)

	distribution := &cloudfront.Distribution{}
	cfOpts := []pulumi.ResourceOption{pulumi.Parent(w)}
	if len(cfDeps) > 0 {
		cfOpts = append(cfOpts, pulumi.DependsOn(cfDeps))
	}
	err = ctx.RegisterResource("aws:cloudfront/distribution:Distribution", name+"-cdn",
		hatch.Merge(args.Hatch["distribution"], awssite.BuildCloudFrontArgs(cfArgs)), distribution, cfOpts...)
	if err != nil {
		return nil, err
	}

	// ── Lock the endpoint to this distribution (oac) ──
	if err := origin.GrantCloudFrontAccess(distribution.Arn); err != nil {
		return nil, err
	}

	if domain != nil {
		if dnsRecords, err = domain.PointAt(distribution, hosting.OriginSecret); err != nil {
			return nil, err
		}
	}

	url := distribution.DomainName.ApplyT(func(d string) string { return "https://" + d }).(pulumi.StringOutput)
	if hostname != "" {
		url = pulumi.Sprintf("https://%s", hostname)
	}

	w.URL = url
	w.EndpointURL = origin.EndpointURL
	w.FunctionName = origin.Function.FunctionName
	w.FunctionArn = origin.Function.Arn
	w.RoleArn = origin.Role.Arn
	w.CloudFrontDistributionID = distribution.ID().ToStringOutput()
	w.CloudFrontDomain = distribution.DomainName
	w.DNSRecords = dnsRecords
	w.OriginSecret = hosting.OriginSecret
	return w, ctx.RegisterResourceOutputs(w, w.outputs())
}

func (w *WebFunction) outputs() pulumi.Map {
	return pulumi.Map{
		"url":                      w.URL,
		"endpointUrl":              w.EndpointURL,
		"functionName":             w.FunctionName,
		"functionArn":              w.FunctionArn,
		"roleArn":                  w.RoleArn,
		"cloudFrontDistributionId": w.CloudFrontDistributionID,
		"cloudFrontDomain":         w.CloudFrontDomain,
		"dnsRecords":               w.DNSRecords,
		"originSecret":             w.OriginSecret,
	}
}
