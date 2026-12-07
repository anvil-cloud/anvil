package aws

import (
	"fmt"

	"github.com/anvil-cloud/anvil/provider/internal/awssite"
	"github.com/anvil-cloud/anvil/provider/internal/hatch"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/lambda"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// siteServer is the site's server origin: an event Lambda behind a Function
// URL, or a Web Function. The distribution, static bucket, domain and DNS
// are the same either way, so switching compute only replaces the server.
type siteServer struct {
	functionName pulumi.StringOutput
	roleArn      pulumi.StringOutput

	// Set by the compute that created the server.
	applyTo     func(cf *awssite.CloudFrontArgs)
	grantAccess func(distributionArn pulumi.StringOutput) error
}

func newSiteServer(ctx *pulumi.Context, site pulumi.Resource, name, compute string, args SvelteKitSiteArgs,
	hosting *awssite.Hosting, serverDir, projectRoot string) (*siteServer, error) {
	if compute == ComputeWeb {
		return newWebServer(ctx, site, name, args, hosting, serverDir, projectRoot)
	}
	return newEventServer(ctx, site, name, args, hosting, serverDir)
}

// newEventServer is the Function URL + Lambda Web Adapter server. Its
// resources and names are unchanged from before compute existed.
func newEventServer(ctx *pulumi.Context, site pulumi.Resource, name string, args SvelteKitSiteArgs,
	hosting *awssite.Hosting, serverDir string) (*siteServer, error) {
	// ── Lambda IAM role ──────────────────────────────────────────
	roleResult, err := awssite.CreateSiteLambdaRole(ctx, site, name)
	if err != nil {
		return nil, err
	}

	// ── Server archive ───────────────────────────────────────────
	serverArchive, err := createSvelteKitServerArchive(serverDir)
	if err != nil {
		return nil, fmt.Errorf("failed to package server code: %w", err)
	}

	// ── Lambda env vars ──────────────────────────────────────────
	lambdaEnv := pulumi.Map{
		"NODE_ENV":                pulumi.String("production"),
		"AWS_LWA_PORT":            pulumi.String("3000"),
		"AWS_LAMBDA_EXEC_WRAPPER": pulumi.String("/opt/bootstrap"),
	}
	for k, v := range args.Environment {
		lambdaEnv[k] = pulumi.String(v)
	}
	for k, v := range args.RuntimeEnvironment {
		lambdaEnv[k] = v
	}

	region, _ := ctx.GetConfig("aws:region")

	lambdaProps := hatch.Merge(args.Hatch["function"], pulumi.Map{
		"runtime":       pulumi.String("nodejs22.x"),
		"handler":       pulumi.String("run.sh"),
		"role":          roleResult.Role.Arn,
		"code":          pulumi.NewFileArchive(serverArchive),
		"timeout":       pulumi.Int(30),
		"memorySize":    pulumi.Int(1024),
		"architectures": pulumi.StringArray{pulumi.String("arm64")},
		"layers":        pulumi.StringArray{awssite.SiteLWALayerARN(region)},
		"environment":   pulumi.Map{"variables": lambdaEnv},
		"tags":          pulumi.StringMap{"ManagedBy": pulumi.String("anvil")},
	})

	lambdaFn := &lambda.Function{}
	err = ctx.RegisterResource("aws:lambda/function:Function", name+"-server", lambdaProps, lambdaFn, pulumi.Parent(site))
	if err != nil {
		return nil, err
	}

	// ── Function URL ─────────────────────────────────────────────
	fnURL, err := hosting.CreateFunctionURL(lambdaFn)
	if err != nil {
		return nil, err
	}

	return &siteServer{
		functionName: lambdaFn.Name,
		roleArn:      roleResult.Role.Arn,
		applyTo: func(cf *awssite.CloudFrontArgs) {
			cf.LambdaOriginDomain = awssite.LambdaOriginDomainFromURL(fnURL.FunctionUrl)
		},
		grantAccess: func(distributionArn pulumi.StringOutput) error {
			return hosting.GrantAccess(lambdaFn, distributionArn)
		},
	}, nil
}

// newWebServer runs adapter-node's server as a Lambda Web Function, through
// the same origin WebFunction uses (code bucket, role, log groups, revision,
// endpoint, OAC and resource policy).
func newWebServer(ctx *pulumi.Context, site pulumi.Resource, name string, args SvelteKitSiteArgs,
	hosting *awssite.Hosting, serverDir, projectRoot string) (*siteServer, error) {
	zipPath, err := packageWebServer(projectRoot, name, serverDir)
	if err != nil {
		return nil, fmt.Errorf("failed to package server code: %w", err)
	}

	env := map[string]pulumi.StringInput{}
	for k, v := range args.Environment {
		env[k] = pulumi.String(v)
	}
	for k, v := range args.RuntimeEnvironment {
		env[k] = v
	}

	origin, err := awssite.NewWebFunctionOrigin(ctx, site, name, awssite.WebFunctionOriginInputs{
		Mode:             hosting.Mode,
		ZipPath:          zipPath,
		Environment:      env,
		Timeout:          webServerTimeout,
		LogRetentionDays: webServerLogRetentionDays,
		Hatch:            args.Hatch,
	})
	if err != nil {
		return nil, err
	}

	return &siteServer{
		functionName: origin.Function.FunctionName,
		roleArn:      origin.Role.Arn,
		applyTo:      origin.ApplyTo,
		grantAccess:  origin.GrantCloudFrontAccess,
	}, nil
}
