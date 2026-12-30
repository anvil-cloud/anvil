package webfunction

import (
	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/anvil-cloud/anvil/provider/sites"
	"github.com/pulumi/pulumi-go-provider/infer"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// WebFunction runs a plain Node HTTP server (Express, Hono, Fastify,
// node:http) on a Lambda Web Function behind CloudFront. Design:
// contributing/design/web-function/design.md.

// Compile-time check: WebFunction is a grant target.
var _ provider.GrantTarget = (*WebFunction)(nil)

// WebFunctionPerformanceArgs groups scaling and throttling.
type WebFunctionPerformanceArgs struct {
	// MaxConcurrency is how many requests one environment (2 vCPU, 2 GB)
	// handles at once, 1–128. Default: 64.
	MaxConcurrency int `pulumi:"maxConcurrency,optional"`

	// MaxEnvironments caps how many environments Lambda runs, a cost guard.
	// At least 2. Default: no cap.
	MaxEnvironments int `pulumi:"maxEnvironments,optional"`

	// RateLimit throttles the endpoint, in requests per second: 100–1000 in
	// steps of 100, or 2000–10000 in steps of 1000. Default: no limit.
	RateLimit int `pulumi:"rateLimit,optional"`
}

type WebFunctionArgs struct {
	// Entry is the server's source file without an extension, relative to
	// the project root, e.g. "services/api/server" for
	// services/api/server.ts. The server must listen on PORT (set for you;
	// see portPrelude) within 10 seconds.
	Entry string `pulumi:"entry" schema:"required"`

	// Environment variables for the server at runtime. Values accept plain
	// strings and Outputs (e.g. table.name). 32 KB in total; names starting
	// with AWS_ are reserved. Put secrets in Secrets Manager or SSM.
	Environment map[string]pulumi.StringInput `pulumi:"environment,optional"`

	// Timeout is the most a request may take, in seconds, 3–900. It also
	// bounds a whole streamed response. CloudFront waits at most 60 s unless
	// its origin response timeout quota is raised. Default: 30.
	Timeout int `pulumi:"timeout,optional"`

	// Performance sets scaling and throttling.
	Performance *WebFunctionPerformanceArgs `pulumi:"performance,optional"`

	// Domain is the hostname on prod stages, e.g. "api.example.com". Other
	// stages insert the stage name just above the zone:
	// "api.<stage>.example.com". Anvil issues an ACM certificate and creates
	// the DNS records in Route53 or Cloudflare (see dns).
	Domain string `pulumi:"domain,optional"`

	// CertificateArn uses certificates you already have instead of issuing one:
	// a list of ACM certificate ARNs for prod stages and one for the rest.
	// Anvil picks the one in the account being deployed to. Without a provider
	// in dns, Anvil then doesn't touch your DNS: point the domain at the
	// cloudFrontDomain output yourself.
	CertificateArn *sites.SiteCertificateArgs `pulumi:"certificateArn,optional"`

	// Dns controls where the domain's DNS records are created: set one of
	// route53, cloudflare or manual. Default: Route53 when a matching hosted
	// zone is found, otherwise manual.
	Dns *sites.SiteDnsArgs `pulumi:"dns,optional"`

	// Protection controls who can call the Web Function endpoint. "oac"
	// (default): only this CloudFront distribution; every other caller,
	// including IAM principals in the account, is denied. "none": the
	// endpoint is public, so anyone who learns it can go around CloudFront
	// and any WAF.
	Protection string `pulumi:"protection,optional"`

	// Waf attaches a WAF WebACL to the CloudFront distribution.
	Waf *sites.SiteWafArgs `pulumi:"waf,optional"`

	// OriginProtection locks CloudFront to a CDN/proxy in front of it
	// (Cloudflare, Fastly, Akamai, nginx, ...). Requests without the
	// x-origin-secret header are rejected at the edge; configure the proxy to
	// send it with the originSecret output as the value.
	OriginProtection bool `pulumi:"originProtection,optional"`

	// SecurityHeaders configures the security headers CloudFront adds to
	// every response. On by default; headers the app sets itself win.
	SecurityHeaders *sites.SiteSecurityHeadersArgs `pulumi:"securityHeaders,optional"`

	// Files are globs, relative to the project root, of runtime files to
	// ship next to the bundle at the same relative paths, e.g.
	// ["templates/**/*.html"]. Read them relative to process.cwd(). A glob
	// matching nothing fails the build.
	Files []string `pulumi:"files,optional"`

	// Format is the bundle's module format: "esm" (default) or "cjs".
	Format string `pulumi:"format,optional"`

	// PortPrelude sets PORT from AWS_LAMBDA_HTTP_ENDPOINT before the server
	// starts, so a server that listens on PORT works unchanged. Default: true.
	PortPrelude *bool `pulumi:"portPrelude,optional"`

	// SourceMaps ships index.js.map and turns on --enable-source-maps, so
	// stack traces point at your source. Default: true.
	SourceMaps *bool `pulumi:"sourceMaps,optional"`

	// BootCheck starts the built server locally before upload, and fails the
	// deploy if it doesn't listen within 10 s; Lambda would otherwise route
	// all traffic to a server that crashes on startup. Your shell's
	// environment is used, not environment. Turn it off for servers that
	// can't start outside AWS. Default: true.
	BootCheck *bool `pulumi:"bootCheck,optional"`

	// LogRetention is how long logs are kept: "7d" | "30d" | "90d" | "1y" |
	// "3y" | "6y" | "7y". Default: "30d".
	LogRetention string `pulumi:"logRetention,optional"`

	// Hatch overrides the underlying resources' properties. Keys: function,
	// revision, endpoint, role, logGroup, codeBucket, distribution,
	// responseHeadersPolicy.
	Hatch map[string]map[string]interface{} `pulumi:"hatch,optional"`
}

// WebFunction is a Node HTTP server on a Lambda Web Function behind CloudFront.
type WebFunction struct {
	pulumi.ResourceState

	// URL is the public URL: the custom domain, or the CloudFront domain.
	URL pulumi.StringOutput `pulumi:"url" schema:"required"`
	// EndpointURL is the Web Function endpoint itself. Under "oac" it only
	// answers CloudFront.
	EndpointURL pulumi.StringOutput `pulumi:"endpointUrl" schema:"required"`
	// FunctionName is the Web Function's name.
	FunctionName pulumi.StringOutput `pulumi:"functionName" schema:"required"`
	// FunctionArn is the Web Function's ARN.
	FunctionArn pulumi.StringOutput `pulumi:"functionArn" schema:"required"`
	// RoleArn is the execution role; grants attach to it.
	RoleArn pulumi.StringOutput `pulumi:"roleArn" schema:"required"`
	// CloudFrontDistributionID is the distribution's ID.
	CloudFrontDistributionID pulumi.StringOutput `pulumi:"cloudFrontDistributionId" schema:"required"`
	// CloudFrontDomain is the distribution's own domain, e.g.
	// "d111111abcdef8.cloudfront.net". Point your domain's DNS at it when Anvil
	// doesn't manage the records.
	CloudFrontDomain pulumi.StringOutput `pulumi:"cloudFrontDomain" schema:"required"`
	// DNSRecords lists the DNS records for the domain (to add yourself under
	// manual DNS).
	DNSRecords pulumi.StringOutput `pulumi:"dnsRecords" schema:"required"`
	// OriginSecret is the x-origin-secret header value to configure in the
	// CDN/proxy. Secret. Only set when originProtection is on.
	OriginSecret pulumi.StringOutput `pulumi:"originSecret" schema:"required"`

	name string
}

func (a *WebFunctionArgs) Annotate(an infer.Annotator) {
	an.SetToken("aws", "WebFunction")
}

func (w *WebFunction) Annotate(an infer.Annotator) {
	an.SetToken("aws", "WebFunction")
	an.Describe(&w, "A Node HTTP server (Express, Hono, Fastify, node:http) on a Lambda Web Function behind CloudFront. Locked to its CloudFront distribution by default.")
}

// Name is the logical name, for grants.
func (w *WebFunction) Name() string { return w.name }

// RoleARN is the execution role, for grants.
func (w *WebFunction) RoleARN() pulumi.StringOutput { return w.RoleArn }
