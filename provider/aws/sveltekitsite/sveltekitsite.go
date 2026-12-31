package aws

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/anvil-cloud/anvil/provider/internal/awssite"
	"github.com/anvil-cloud/anvil/provider/internal/hatch"
	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/anvil-cloud/anvil/provider/sites"
	"github.com/anvil-cloud/anvil/provider/sites/sveltekit"
	p "github.com/pulumi/pulumi-go-provider"
	"github.com/pulumi/pulumi-go-provider/infer"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/cloudfront"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/s3"
)

type SvelteKitSiteArgs struct {
	Path string `pulumi:"path"`

	// Environment vars available at BOTH build time and runtime.
	// Values must be string literals since they're needed before the build runs.
	Environment map[string]string `pulumi:"environment,optional"`

	// Runtime-only environment vars set on the Lambda function.
	// Supports Pulumi Output values (e.g. bucket.name, fn.arn).
	// Only available at request time, NOT during build/prerendering.
	RuntimeEnvironment map[string]pulumi.StringInput `pulumi:"runtimeEnvironment,optional"`

	// Domain is the site's hostname on prod stages, e.g. "youlosei.win" or
	// "www.youlosei.win". Other stages insert the stage name just above the
	// zone: "<stage>.youlosei.win" or "www.<stage>.youlosei.win". Anvil issues
	// an ACM certificate and creates the DNS records in Route53 or Cloudflare (see dns).
	Domain string `pulumi:"domain,optional"`

	// CertificateArn uses certificates you already have instead of issuing one:
	// a list of ACM certificate ARNs for prod stages and one for the rest.
	// Anvil picks the one in the account being deployed to. Without a provider
	// in dns, Anvil then doesn't touch your DNS: point the domain at the
	// cloudFrontDomain output yourself.
	CertificateArn *sites.SiteCertificateArgs `pulumi:"certificateArn,optional"`

	// WwwRedirect pairs the zone's apex and www names on prod stages: the name
	// in domain is served and the other one 301-redirects to it ("youlosei.win"
	// also answers on "www.youlosei.win", and the other way round). Only for
	// apex or www domains; other stages have no pair. Default: true.
	WwwRedirect *bool `pulumi:"wwwRedirect,optional"`

	// Dns controls where the domain's DNS records are created: set one of
	// route53, cloudflare or manual. Default: Route53 when a matching hosted
	// zone is found, otherwise manual.
	Dns *sites.SiteDnsArgs `pulumi:"dns,optional"`

	Hatch map[string]map[string]interface{} `pulumi:"hatch,optional"`

	// OriginProtection locks CloudFront to a CDN/proxy in front of it
	// (Cloudflare, Fastly, Akamai, nginx, ...). Requests without the
	// x-origin-secret header are rejected at the edge; configure the proxy to
	// send it on every request with the originSecret output as the value.
	// Protection defaults to "edge-oac" while it's enabled, so the server
	// Function URL can't be reached around the proxy.
	OriginProtection bool `pulumi:"originProtection,optional"`

	// Waf attaches a WAF WebACL to the site's CloudFront distribution.
	// Protection defaults to "edge-oac" while it's attached.
	Waf *sites.SiteWafArgs `pulumi:"waf,optional"`

	// Protection controls who can invoke the server Lambda's Function URL.
	// Default: "none", or "edge-oac" while a WAF is attached or origin
	// protection is enabled. An explicit value always wins.
	// "none": public Function URL; anyone who learns it can call the server
	// directly, bypassing CloudFront. "oac": locked to CloudFront via IAM;
	// requests with a body are rejected unless they already carry an
	// x-amz-content-sha256 header. "edge-oac": "oac" plus a Lambda@Edge
	// function that adds the header, following AWS's guidance — nothing is
	// needed in the app; request bodies over 1 MB are rejected. In "oac" and
	// "edge-oac", a viewer Authorization header is replaced by CloudFront's
	// signature.
	Protection string `pulumi:"protection,optional"`

	// SecurityHeaders configures the security headers CloudFront adds to every
	// response. On by default: Strict-Transport-Security (1 year),
	// X-Content-Type-Options: nosniff, X-Frame-Options: SAMEORIGIN,
	// Referrer-Policy: strict-origin-when-cross-origin, a Permissions-Policy
	// that turns off camera, microphone, geolocation, USB and Topics, and
	// Cross-Origin-Opener-Policy: same-origin-allow-popups. Headers your app
	// sets itself take priority. Content-Security-Policy is left to SvelteKit's
	// kit.csp.
	SecurityHeaders *sites.SiteSecurityHeadersArgs `pulumi:"securityHeaders,optional"`

	// Compute is where the server runs. "event" (default): a Lambda function
	// behind a Function URL, through the Lambda Web Adapter. "web": a Lambda
	// Web Function, which runs adapter-node's server as is. With "web",
	// protection is "oac" (default) or "none"; "edge-oac" isn't needed,
	// because CloudFront signs requests to a Web Function itself, so request
	// bodies aren't limited to 1 MB and Authorization reaches the app. Web
	// Functions are only in some regions (not ap-southeast-2 yet). Switching
	// keeps the distribution, domain and DNS records; only the server is
	// replaced.
	Compute string `pulumi:"compute,optional"`
}

// Compile-time check: SvelteKitSite is a grant target.
var _ provider.GrantTarget = (*SvelteKitSite)(nil)

type SvelteKitSite struct {
	pulumi.ResourceState
	name string

	URL                      pulumi.StringOutput `pulumi:"url"`
	CloudFrontDistributionID pulumi.StringOutput `pulumi:"cloudFrontDistributionId"`
	// CloudFrontDomain is the distribution's own domain, e.g.
	// "d111111abcdef8.cloudfront.net". Point your domain's DNS at it when Anvil
	// doesn't manage the records.
	CloudFrontDomain pulumi.StringOutput `pulumi:"cloudFrontDomain" schema:"required"`
	BucketName       pulumi.StringOutput `pulumi:"bucketName"`
	FunctionName     pulumi.StringOutput `pulumi:"functionName"`
	DNSRecords       pulumi.StringOutput `pulumi:"dnsRecords"`
	// OriginSecret is the x-origin-secret header value to configure in the
	// CDN/proxy. Secret. Stable across deploys. Only populated when
	// originProtection is enabled.
	OriginSecret pulumi.StringOutput `pulumi:"originSecret"`
	// RoleArn is the server's execution role. Grants attach to it.
	RoleArn pulumi.StringOutput `pulumi:"roleArn" schema:"required"`
}

// Name is the logical name, for grants.
func (s *SvelteKitSite) Name() string { return s.name }

// RoleARN is the server's execution role, for grants.
func (s *SvelteKitSite) RoleARN() pulumi.StringOutput { return s.RoleArn }

func (s *SvelteKitSiteArgs) Annotate(a infer.Annotator) {
	a.SetToken("aws", "SvelteKitSite")
}

func (s *SvelteKitSite) Annotate(a infer.Annotator) {
	a.SetToken("aws", "SvelteKitSite")
	a.Describe(&s, "An Anvil-managed SvelteKit site deployed on AWS. Static assets are served from S3 via CloudFront. Server-side rendering runs on Lambda, as a Function URL (compute \"event\") or a Web Function (compute \"web\").")
}

func NewSvelteKitSite(ctx *pulumi.Context, name string, args SvelteKitSiteArgs, opts ...pulumi.ResourceOption) (*SvelteKitSite, error) {
	compute, err := resolveCompute(args.Compute, args.Protection)
	if err != nil {
		return nil, fmt.Errorf("SvelteKitSite %q: %w", name, err)
	}

	site := &SvelteKitSite{name: name}
	token := p.GetTypeToken(ctx)
	if token == "" {
		token = "anvil:aws:SvelteKitSite" // outside the provider (unit tests)
	}
	err = ctx.RegisterComponentResource(token, name, site, opts...)
	if err != nil {
		return nil, err
	}

	if err := awssite.RecordKeepDNS("anvil:aws:SvelteKitSite", name, args.Domain, args.CertificateArn, args.Dns, provider.NewContext(ctx).Environment); err != nil {
		return nil, fmt.Errorf("SvelteKitSite %q: %w", name, err)
	}

	// ── Shared hosting layer: protection, WAF, origin protection, security headers ──
	hosting, err := awssite.NewHosting(ctx, site, name, awssite.HostingInputs{
		Protection:       args.Protection,
		Waf:              args.Waf,
		OriginProtection: args.OriginProtection,
		SecurityHeaders:  args.SecurityHeaders,
		Hatch:            args.Hatch,
		WebFunction:      compute == ComputeWeb,
	})
	if err != nil {
		return nil, err
	}

	projectRoot, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("cannot determine project root: %w", err)
	}

	// ── Build ────────────────────────────────────────────────────
	buildResult, err := sveltekit.BuildSvelteKit(sveltekit.BuildOptions{
		Path:        args.Path,
		ProjectRoot: projectRoot,
		Environment: args.Environment,
	})
	if err != nil {
		return nil, fmt.Errorf("SvelteKit build failed: %w", err)
	}

	// ── Custom domain + ACM cert ─────────────────────────────────
	// Before the server and files, so a wrong certificate or a name that already
	// has DNS records fails without changing a running site.
	var certARN pulumi.StringOutput
	dnsRecordsOutput := pulumi.String("").ToStringOutput()
	var cfDependencies []pulumi.Resource
	var domain *awssite.SiteDomain
	hostname := ""

	if args.Domain != "" {
		anvilCtx := provider.NewContext(ctx)
		domain, err = awssite.NewSiteDomain(ctx, site, name, awssite.DomainInputs{
			Domain:           args.Domain,
			Dns:              args.Dns,
			WwwRedirect:      args.WwwRedirect,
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
		cfDependencies = append(cfDependencies, domain.Dependencies...)
	} else if args.Dns != nil || args.WwwRedirect != nil || args.CertificateArn != nil {
		ctx.Log.Warn("certificateArn, dns and wwwRedirect only apply with a domain; they have no effect here.", &pulumi.LogArgs{Resource: site})
	}

	// ── S3 Bucket ────────────────────────────────────────────────
	bucketProps := hatch.Merge(args.Hatch["bucket"], pulumi.Map{
		"forceDestroy": pulumi.Bool(true),
		"tags": pulumi.StringMap{
			"ManagedBy": pulumi.String("anvil"),
			"Component": pulumi.String("SvelteKitSite"),
		},
	})
	bucket := &s3.Bucket{}
	err = ctx.RegisterResource("aws:s3/bucketV2:BucketV2", name+"-assets", bucketProps, bucket, pulumi.Parent(site))
	if err != nil {
		return nil, err
	}

	// ── OAC ──────────────────────────────────────────────────────
	oac := &cloudfront.OriginAccessControl{}
	err = ctx.RegisterResource("aws:cloudfront/originAccessControl:OriginAccessControl", name+"-oac", pulumi.Map{
		"name":                          pulumi.String(awssite.OACName(ctx, name, "oac")),
		"originAccessControlOriginType": pulumi.String("s3"),
		"signingBehavior":               pulumi.String("always"),
		"signingProtocol":               pulumi.String("sigv4"),
	}, oac, pulumi.Parent(site))
	if err != nil {
		return nil, err
	}

	// ── Server ───────────────────────────────────────────────────
	server, err := newSiteServer(ctx, site, name, compute, args, hosting, buildResult.ServerDir, projectRoot)
	if err != nil {
		return nil, err
	}

	// ── Upload static assets ─────────────────────────────────────
	err = awssite.UploadSiteAssets(ctx, site, name, bucket, buildResult.StaticDir, []string{
		"_app/immutable/",
	})
	if err != nil {
		return nil, fmt.Errorf("failed to upload static assets: %w", err)
	}

	// ── CloudFront ───────────────────────────────────────────────
	s3OriginID := name + "-s3"

	sveltekitCacheBehaviors := pulumi.Array{
		awssite.S3CacheBehavior("/_app/immutable/*", s3OriginID),
		awssite.S3CacheBehavior("/_app/*", s3OriginID),
	}

	// Files from the app's static/ folder (robots.txt, favicon.png, ...) are
	// uploaded alongside _app/, so route them to S3 too.
	staticBehaviors, skippedStatic, err := awssite.StaticRootBehaviors(buildResult.StaticDir, []string{"_app"}, s3OriginID)
	if err != nil {
		return nil, fmt.Errorf("failed to read static assets: %w", err)
	}
	sveltekitCacheBehaviors = append(sveltekitCacheBehaviors, staticBehaviors...)
	if len(skippedStatic) > 0 {
		ctx.Log.Warn(fmt.Sprintf("SvelteKitSite %q: these static/ entries are served by the server instead of S3 "+
			"(too many top-level entries, or names CloudFront can't match): %s. Move them into a folder under static/.",
			name, strings.Join(skippedStatic, ", ")), &pulumi.LogArgs{Resource: site})
	}

	cfOpts := []pulumi.ResourceOption{pulumi.Parent(site)}
	for _, dep := range cfDependencies {
		cfOpts = append(cfOpts, pulumi.DependsOn([]pulumi.Resource{dep}))
	}

	var redirect *awssite.SiteRedirect
	redirectDomain := ""
	if domain != nil && domain.RedirectFrom != "" {
		redirect = &awssite.SiteRedirect{From: domain.RedirectFrom, To: domain.Hostname}
		redirectDomain = domain.RedirectFrom
	}
	if err := hosting.CreateViewerRequestFunction(redirect); err != nil {
		return nil, err
	}

	cfArgs := awssite.CloudFrontArgs{
		Name:                  name,
		Bucket:                bucket,
		OAC:                   oac,
		Domain:                hostname,
		RedirectDomain:        redirectDomain,
		CertARN:               certARN,
		OrderedCacheBehaviors: sveltekitCacheBehaviors,
	}
	hosting.ApplyTo(&cfArgs)
	server.applyTo(&cfArgs)

	distribution := &cloudfront.Distribution{}
	err = ctx.RegisterResource("aws:cloudfront/distribution:Distribution", name+"-cdn",
		awssite.BuildCloudFrontArgs(cfArgs), distribution, cfOpts...)
	if err != nil {
		return nil, err
	}

	// ── Server access: only this distribution ────────────────────
	err = server.grantAccess(distribution.Arn)
	if err != nil {
		return nil, err
	}

	// ── S3 bucket policy ─────────────────────────────────────────
	finalBucketPolicy := pulumi.All(bucket.Arn, distribution.Arn).ApplyT(func(vals []interface{}) string {
		bucketArn := vals[0].(string)
		distArn := vals[1].(string)
		return fmt.Sprintf(`{"Version":"2012-10-17","Statement":[{"Sid":"AllowCloudFrontOAC","Effect":"Allow","Principal":{"Service":"cloudfront.amazonaws.com"},"Action":"s3:GetObject","Resource":"%s/*","Condition":{"StringEquals":{"AWS:SourceArn":"%s"}}}]}`, bucketArn, distArn)
	}).(pulumi.StringOutput)

	err = ctx.RegisterResource("aws:s3/bucketPolicy:BucketPolicy", name+"-bucket-policy", pulumi.Map{
		"bucket": bucket.Bucket,
		"policy": finalBucketPolicy,
	}, &s3.BucketPolicy{}, pulumi.Parent(site))
	if err != nil {
		return nil, err
	}

	// ── DNS records ──────────────────────────────────────────────
	if domain != nil {
		dnsRecordsOutput, err = domain.PointAt(distribution, hosting.OriginSecret)
		if err != nil {
			return nil, err
		}
	}

	// ── Outputs ──────────────────────────────────────────────────
	siteURL := distribution.DomainName.ApplyT(func(d string) string { return "https://" + d }).(pulumi.StringOutput)
	if hostname != "" {
		siteURL = pulumi.Sprintf("https://%s", hostname)
	}

	site.URL = siteURL
	site.CloudFrontDistributionID = distribution.ID().ToStringOutput()
	site.CloudFrontDomain = distribution.DomainName
	site.BucketName = bucket.Bucket
	site.FunctionName = server.functionName
	site.RoleArn = server.roleArn
	site.DNSRecords = dnsRecordsOutput
	site.OriginSecret = hosting.OriginSecret

	ctx.RegisterResourceOutputs(site, pulumi.Map{
		"url":                      siteURL,
		"cloudFrontDistributionId": distribution.ID(),
		"cloudFrontDomain":         distribution.DomainName,
		"bucketName":               bucket.Bucket,
		"functionName":             server.functionName,
		"roleArn":                  server.roleArn,
		"dnsRecords":               dnsRecordsOutput,
		"originSecret":             hosting.OriginSecret,
	})

	return site, nil
}

// createSvelteKitServerArchive packages the adapter-node build output into a
// temp directory ready for Lambda deployment.
//
// Only build/ is copied (no node_modules). That works because adapter-node bundles
// devDependencies into build/; packages a user lists under dependencies stay runtime
// imports and are missing in Lambda. See contributing/adding-a-site-framework.md.
func createSvelteKitServerArchive(serverDir string) (string, error) {
	tmpDir, err := os.MkdirTemp("", "anvil-sveltekit-lambda-*")
	if err != nil {
		return "", fmt.Errorf("cannot create temp dir: %w", err)
	}

	if err := os.WriteFile(filepath.Join(tmpDir, "run.sh"), []byte("#!/bin/bash\nexec node /var/task/index.js\n"), 0755); err != nil {
		return "", fmt.Errorf("cannot write run.sh: %w", err)
	}

	buildDir := filepath.Dir(serverDir)
	entries, err := os.ReadDir(buildDir)
	if err != nil {
		return "", fmt.Errorf("cannot read build dir: %w", err)
	}

	for _, entry := range entries {
		if entry.Name() == "client" {
			continue
		}
		src := filepath.Join(buildDir, entry.Name())
		dst := filepath.Join(tmpDir, entry.Name())
		if entry.IsDir() {
			if err := awssite.CopyDir(src, dst); err != nil {
				return "", err
			}
		} else {
			data, _ := os.ReadFile(src)
			os.WriteFile(dst, data, 0644)
		}
	}

	return tmpDir, nil
}
