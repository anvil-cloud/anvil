package awssite

import (
	"fmt"
	"strings"

	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/anvil-cloud/anvil/provider/sites"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/cloudfront"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/lambda"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
)

// OACName is the name for a site's CloudFront origin access control. OAC
// names are unique per AWS account, so they carry the stage and stage ID:
// several stages of one app can share an account.
func OACName(ctx *pulumi.Context, site, kind string) string {
	cfg := config.New(ctx, "anvil")
	return provider.PhysicalName(cfg.Require("stage"), site, kind, cfg.Require("stageId"))
}

// HostingInputs are the shared hosting inputs every site component exposes
// (see sites.HostingInputNames).
type HostingInputs struct {
	Protection       string
	Waf              *sites.SiteWafArgs
	OriginProtection bool
	SecurityHeaders  *sites.SiteSecurityHeadersArgs

	// Hatch is the component's hatch map; Hosting reads its
	// "responseHeadersPolicy" entry.
	Hatch map[string]map[string]interface{}

	// WebFunction selects the Web Function server origin instead of a Lambda
	// Function URL: protection is "none" | "oac" (default "oac"), and the
	// Function URL OAC and edge signer are not created. The origin creates its
	// own OAC (see WebFunctionOrigin).
	WebFunction bool
}

// Hosting is the shared hosting layer for every site component: server
// protection (none / oac / edge-oac), WAF attachment, origin protection and
// security headers. A framework component creates it once, then:
//
//	h, _ := awssite.NewHosting(ctx, site, name, inputs)   // before the server Lambda
//	url, _ := h.CreateFunctionURL(fn)                      // after the Lambda
//	h.ApplyTo(&cfArgs)                                     // before the distribution
//	h.GrantAccess(fn, distribution.Arn)                    // after the distribution
//
// so every framework gets identical protection without re-implementing it.
type Hosting struct {
	ctx    *pulumi.Context
	parent pulumi.Resource
	name   string

	// Mode is the resolved protection mode.
	Mode string

	// OriginSecret is the origin-protection secret (empty when off).
	OriginSecret pulumi.StringOutput

	lambdaOAC       *cloudfront.OriginAccessControl
	webACLArn       pulumi.StringOutput
	originGuard     *OriginProtectionResult
	viewerFnArn     pulumi.StringOutput
	edgeSignerArn   pulumi.StringOutput
	headersPolicyID pulumi.StringOutput
}

// NewHosting resolves the hosting inputs, reports any defaults applied, and
// creates the resources that don't depend on the server Lambda.
func NewHosting(ctx *pulumi.Context, parent pulumi.Resource, name string, in HostingInputs) (*Hosting, error) {
	h := &Hosting{ctx: ctx, parent: parent, name: name, OriginSecret: pulumi.String("").ToStringOutput()}
	logArgs := &pulumi.LogArgs{Resource: parent}

	// ── Protection mode ──
	resolve := ResolveProtection
	if in.WebFunction {
		resolve = ResolveWebFunctionProtection
	}
	resolved, err := resolve(in.Protection, in.Waf != nil, in.OriginProtection)
	if err != nil {
		return nil, err
	}
	h.Mode = resolved.Mode
	if resolved.Notice != "" {
		ctx.Log.Info(resolved.Notice, logArgs)
	}
	if resolved.Warning != "" {
		ctx.Log.Warn(resolved.Warning, logArgs)
	}

	// ── Security headers ──
	headers, err := ResolveSecurityHeaders(in.SecurityHeaders)
	if err != nil {
		return nil, err
	}
	if headers.Enabled {
		h.headersPolicyID, err = CreateSecurityHeadersPolicy(ctx, parent, name, headers, in.Hatch["responseHeadersPolicy"])
		if err != nil {
			return nil, err
		}
	}

	// ── Lambda OAC: CloudFront signs requests to the AWS_IAM Function URL ──
	if IsIAMProtected(h.Mode) && !in.WebFunction {
		h.lambdaOAC = &cloudfront.OriginAccessControl{}
		err = ctx.RegisterResource("aws:cloudfront/originAccessControl:OriginAccessControl", name+"-lambda-oac", pulumi.Map{
			"name":                          pulumi.String(OACName(ctx, name, "lambda-oac")),
			"originAccessControlOriginType": pulumi.String("lambda"),
			"signingBehavior":               pulumi.String("always"),
			"signingProtocol":               pulumi.String("sigv4"),
		}, h.lambdaOAC, pulumi.Parent(parent))
		if err != nil {
			return nil, err
		}
	}

	// ── WAF: CloudFront only accepts CLOUDFRONT-scope WebACLs (".../global/webacl/...") ──
	if in.Waf != nil {
		h.webACLArn = in.Waf.Arn.ToStringOutput().ApplyT(func(arn string) (string, error) {
			if !strings.Contains(arn, ":global/webacl/") {
				return "", fmt.Errorf("site %q: waf.arn %q is not a CloudFront-scope WebACL — "+
					"create the Waf with scope \"cloudfront\" (the default)", name, arn)
			}
			return arn, nil
		}).(pulumi.StringOutput)
	}

	// ── Edge signer (edge-oac) ──
	if UsesEdgeSigner(h.Mode) && !in.WebFunction {
		h.edgeSignerArn, err = SetupEdgeSigner(ctx, parent, name)
		if err != nil {
			return nil, err
		}
	}

	// ── Origin protection ──
	if in.OriginProtection {
		pr, err := SetupOriginProtection(ctx, parent, name)
		if err != nil {
			return nil, fmt.Errorf("origin protection setup failed: %w", err)
		}
		h.originGuard = pr
		h.OriginSecret = pr.OriginSecret
	}

	return h, nil
}

// CreateFunctionURL creates the server Lambda's Function URL with the auth type
// for the resolved protection mode.
func (h *Hosting) CreateFunctionURL(fn *lambda.Function) (*lambda.FunctionUrl, error) {
	return CreateSiteFunctionURL(h.ctx, h.parent, h.name, fn, h.Mode)
}

// OriginProtection reports whether origin protection is on.
func (h *Hosting) OriginProtection() bool { return h.originGuard != nil }

// WafAttached reports whether a WAF is attached.
func (h *Hosting) WafAttached() bool { return h.webACLArn != (pulumi.StringOutput{}) }

// CreateViewerRequestFunction creates the viewer-request function: the origin
// guard when origin protection is on, plus redirect when it isn't nil. Call
// it once, before ApplyTo.
func (h *Hosting) CreateViewerRequestFunction(redirect *SiteRedirect) error {
	arn, err := CreateViewerRequestFunction(h.ctx, h.parent, h.name, h.originGuard, redirect)
	h.viewerFnArn = arn
	return err
}

// ApplyTo sets the hosting fields on the distribution's CloudFront args.
func (h *Hosting) ApplyTo(cf *CloudFrontArgs) {
	cf.LambdaOAC = h.lambdaOAC
	cf.WebACLArn = h.webACLArn
	cf.ViewerRequestFunctionArn = h.viewerFnArn
	cf.EdgeSignerArn = h.edgeSignerArn
	cf.ResponseHeadersPolicyID = h.headersPolicyID
}

// GrantAccess adds the Lambda permissions for the Function URL once the
// distribution exists.
func (h *Hosting) GrantAccess(fn *lambda.Function, distributionArn pulumi.StringOutput) error {
	return GrantSiteFunctionURLAccess(h.ctx, h.parent, h.name, fn, h.Mode, distributionArn)
}
