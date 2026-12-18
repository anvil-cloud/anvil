package awssite

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/anvil-cloud/anvil/provider/internal/hatch"
	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/cloudfront"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/cloudwatch"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/lambdaweb"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/s3"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Web Function origin: the server half of a WebFunction (and, later, of
// framework sites on Web Functions). Design and spike results:
// contributing/design/web-function/design.md (§3.2, §9a).

const (
	// WebFunctionRuntime is the only runtime Web Functions offer (arm64).
	WebFunctionRuntime = "nodejs24.x"

	// webFunctionEndpointName is the endpoint CloudFront talks to.
	webFunctionEndpointName = "main"

	// webFunctionCodeKey is the zip's key in the code bucket. Every deploy
	// uploads a new version of it; the version ID pins the revision.
	webFunctionCodeKey = "server.zip"

	// Endpoint auth types.
	webFunctionAuthIAM    = "IamAuth"
	webFunctionAuthPublic = "ApplicationManaged"

	// maxCloudFrontOriginReadTimeout is CloudFront's origin response timeout
	// limit without a quota increase.
	maxCloudFrontOriginReadTimeout = 60
)

// WebFunctionOriginInputs configures NewWebFunctionOrigin.
type WebFunctionOriginInputs struct {
	// Mode is the resolved protection mode ("oac" or "none").
	Mode string

	// ZipPath is the zip the CLI built. Empty means none was built: a preview
	// gets a placeholder, a deploy fails.
	ZipPath string

	// Environment is the app's runtime environment.
	Environment map[string]pulumi.StringInput

	// SourceMaps adds --enable-source-maps to NODE_OPTIONS.
	SourceMaps bool

	// Timeout is the per-request timeout in seconds (3–900).
	Timeout int

	// MaxConcurrency is requests per environment (1–128). Zero means Lambda's default.
	MaxConcurrency int

	// MaxEnvironments caps scaling. Zero means no cap.
	MaxEnvironments int

	// RateLimit throttles the endpoint in requests per second. Zero means none.
	RateLimit int

	// LogRetentionDays is the retention of both log groups.
	LogRetentionDays int

	// Hatch is the component's hatch map. Reads "codeBucket", "function",
	// "revision", "endpoint", "role" and "logGroup".
	Hatch map[string]map[string]interface{}
}

// WebFunctionOrigin is a Web Function with one HomeRegion endpoint, its code
// bucket, execution role and log groups, plus the CloudFront OAC under "oac".
type WebFunctionOrigin struct {
	ctx    *pulumi.Context
	parent pulumi.Resource
	name   string
	mode   string

	Function *lambdaweb.Function
	Revision *lambdaweb.FunctionRevision
	Endpoint *lambdaweb.FunctionEndpoint
	Role     *iam.Role

	// OAC is the CloudFront origin access control. Nil under "none".
	OAC *cloudfront.OriginAccessControl

	// FunctionName is the physical Web Function name.
	FunctionName string

	// EndpointURL is the endpoint's https:// URL.
	EndpointURL pulumi.StringOutput

	// OriginReadTimeout is the CloudFront origin read timeout matching Timeout.
	OriginReadTimeout int
}

// NewWebFunctionOrigin creates the Web Function and everything it needs
// before CloudFront exists. Call GrantCloudFrontAccess once the distribution
// does.
func NewWebFunctionOrigin(ctx *pulumi.Context, parent pulumi.Resource, name string, in WebFunctionOriginInputs) (*WebFunctionOrigin, error) {
	anvilCtx := provider.NewContext(ctx)
	stageID := stageIDFromConfig(ctx)
	fnName := provider.PhysicalName(anvilCtx.Stage, name, "web", stageID)

	o := &WebFunctionOrigin{ctx: ctx, parent: parent, name: name, mode: in.Mode, FunctionName: fnName}
	opt := pulumi.Parent(parent)
	tags := pulumi.StringMap{"ManagedBy": pulumi.String("anvil"), "Component": pulumi.String("WebFunction")}

	code, err := webFunctionCode(ctx, name, in.ZipPath)
	if err != nil {
		return nil, err
	}

	// ── Code bucket: private, versioned, old versions expire ──
	// A revision copies its code when it's created (§9a), so noncurrent
	// versions are only kept for a day.
	bucket := &s3.Bucket{}
	err = ctx.RegisterResource("aws:s3/bucket:Bucket", name+"-code", hatch.Merge(in.Hatch["codeBucket"], pulumi.Map{
		"forceDestroy": pulumi.Bool(true),
		"tags":         tags,
	}), bucket, opt)
	if err != nil {
		return nil, err
	}
	pab := &s3.BucketPublicAccessBlock{}
	err = ctx.RegisterResource("aws:s3/bucketPublicAccessBlock:BucketPublicAccessBlock", name+"-code-pab", pulumi.Map{
		"bucket":                bucket.ID(),
		"blockPublicAcls":       pulumi.Bool(true),
		"blockPublicPolicy":     pulumi.Bool(true),
		"ignorePublicAcls":      pulumi.Bool(true),
		"restrictPublicBuckets": pulumi.Bool(true),
	}, pab, opt)
	if err != nil {
		return nil, err
	}
	versioning := &s3.BucketVersioning{}
	err = ctx.RegisterResource("aws:s3/bucketVersioning:BucketVersioning", name+"-code-versioning", pulumi.Map{
		"bucket":                  bucket.ID(),
		"versioningConfiguration": pulumi.Map{"status": pulumi.String("Enabled")},
	}, versioning, opt)
	if err != nil {
		return nil, err
	}
	err = ctx.RegisterResource("aws:s3/bucketServerSideEncryptionConfiguration:BucketServerSideEncryptionConfiguration", name+"-code-sse", pulumi.Map{
		"bucket": bucket.ID(),
		"rules": pulumi.Array{pulumi.Map{
			"applyServerSideEncryptionByDefault": pulumi.Map{"sseAlgorithm": pulumi.String("AES256")},
		}},
	}, &s3.BucketServerSideEncryptionConfiguration{}, opt)
	if err != nil {
		return nil, err
	}
	err = ctx.RegisterResource("aws:s3/bucketLifecycleConfiguration:BucketLifecycleConfiguration", name+"-code-lifecycle", pulumi.Map{
		"bucket": bucket.ID(),
		"rules": pulumi.Array{pulumi.Map{
			"id":                          pulumi.String("expire-old-code"),
			"status":                      pulumi.String("Enabled"),
			"filter":                      pulumi.Map{},
			"noncurrentVersionExpiration": pulumi.Map{"noncurrentDays": pulumi.Int(1)},
			"abortIncompleteMultipartUpload": pulumi.Map{
				"daysAfterInitiation": pulumi.Int(1),
			},
		}},
	}, &s3.BucketLifecycleConfiguration{}, opt, pulumi.DependsOn([]pulumi.Resource{versioning}))
	if err != nil {
		return nil, err
	}

	zip := &s3.BucketObjectv2{}
	err = ctx.RegisterResource("aws:s3/bucketObjectv2:BucketObjectv2", name+"-code-zip", pulumi.Map{
		"bucket": bucket.ID(),
		"key":    pulumi.String(webFunctionCodeKey),
		"source": code,
		"tags":   tags,
	}, zip, opt, pulumi.DependsOn([]pulumi.Resource{versioning}))
	if err != nil {
		return nil, err
	}

	// ── Function ──
	o.Function = &lambdaweb.Function{}
	err = ctx.RegisterResource("aws:lambdaweb/function:Function", name, hatch.Merge(in.Hatch["function"], pulumi.Map{
		"functionName": pulumi.String(fnName),
		"tags":         tags,
	}), o.Function, opt)
	if err != nil {
		return nil, err
	}

	// Lambda reads the zip as the lambda.amazonaws.com service principal on
	// behalf of the revision (whose ARN is under the function's), so the
	// bucket policy allows exactly that. Without it the revision create fails.
	codePolicy := &s3.BucketPolicy{}
	err = ctx.RegisterResource("aws:s3/bucketPolicy:BucketPolicy", name+"-code-policy", pulumi.Map{
		"bucket": bucket.ID(),
		"policy": pulumi.All(bucket.Arn, o.Function.Arn).ApplyT(func(v []interface{}) (string, error) {
			return CodeBucketPolicy(v[0].(string), v[1].(string))
		}).(pulumi.StringOutput),
	}, codePolicy, opt, pulumi.DependsOn([]pulumi.Resource{pab}))
	if err != nil {
		return nil, err
	}

	// ── Log groups: Lambda's default names, created first with retention ──
	// Lambda would otherwise create them with no retention, and leave them
	// behind on destroy (§9a).
	logGroupName := "/aws/lambda/web/" + fnName
	var logGroups []pulumi.Resource
	for i, lg := range []string{logGroupName, logGroupName + ".local"} {
		suffix := "-logs"
		if i == 1 {
			suffix = "-logs-local"
		}
		group := &cloudwatch.LogGroup{}
		err = ctx.RegisterResource("aws:cloudwatch/logGroup:LogGroup", name+suffix, hatch.Merge(in.Hatch["logGroup"], pulumi.Map{
			"name":            pulumi.String(lg),
			"retentionInDays": pulumi.Int(in.LogRetentionDays),
			"tags":            tags,
		}), group, opt)
		if err != nil {
			return nil, err
		}
		logGroups = append(logGroups, group)
	}

	// ── Execution role: logs to its own groups only; grants attach here ──
	o.Role = &iam.Role{}
	err = ctx.RegisterResource("aws:iam/role:Role", name+"-role", hatch.Merge(in.Hatch["role"], pulumi.Map{
		"name":             pulumi.String(provider.IAMRoleName(anvilCtx.Stage, name, stageID)),
		"assumeRolePolicy": pulumi.String(lambdaAssumeRolePolicy),
		"tags":             tags,
	}), o.Role, opt)
	if err != nil {
		return nil, err
	}
	rolePolicy := &iam.RolePolicy{}
	err = ctx.RegisterResource("aws:iam/rolePolicy:RolePolicy", name+"-role-logs", pulumi.Map{
		"role": o.Role.Name,
		"policy": logGroups[0].(*cloudwatch.LogGroup).Arn.ApplyT(func(arn string) (string, error) {
			return LogsPolicy(arn)
		}).(pulumi.StringOutput),
	}, rolePolicy, opt)
	if err != nil {
		return nil, err
	}

	// ── Revision ──
	// RetainOnDelete: a deploy never deletes the previous revision. Lambda
	// removes revisions past 50, and deleting the function removes the rest.
	serviceConfig := pulumi.Map{
		"executionRoleArn":     o.Role.Arn,
		"timeoutSeconds":       pulumi.Int(in.Timeout),
		"environmentVariables": WebFunctionEnvironment(in.Environment, in.SourceMaps),
	}
	if in.MaxConcurrency > 0 {
		serviceConfig["maxConcurrencyPerEnvironment"] = pulumi.Int(in.MaxConcurrency)
	}
	o.Revision = &lambdaweb.FunctionRevision{}
	revisionDeps := append([]pulumi.Resource{codePolicy, rolePolicy}, logGroups...)
	err = ctx.RegisterResource("aws:lambdaweb/functionRevision:FunctionRevision", name+"-revision", hatch.Merge(in.Hatch["revision"], pulumi.Map{
		"functionName": o.Function.FunctionName,
		"buildConfig": pulumi.Map{
			"runtimeConfig": pulumi.Map{"runtime": pulumi.String(WebFunctionRuntime)},
			"codeConfig": pulumi.Map{
				"s3Object": pulumi.Map{
					"bucket":    bucket.ID(),
					"key":       zip.Key,
					"versionId": zip.VersionId,
				},
			},
		},
		"serviceConfig": serviceConfig,
	}), o.Revision, opt, pulumi.RetainOnDelete(true), pulumi.DependsOn(revisionDeps))
	if err != nil {
		return nil, err
	}

	// ── Endpoint: HomeRegion, follows the latest revision (D7) ──
	endpointProps := pulumi.Map{
		"functionName":       o.Function.FunctionName,
		"endpointName":       pulumi.String(webFunctionEndpointName),
		"endpointType":       pulumi.String("HomeRegion"),
		"authType":           pulumi.String(EndpointAuthType(in.Mode)),
		"autoDeploymentMode": pulumi.String("LatestRevision"),
	}
	if in.MaxEnvironments > 0 {
		endpointProps["scalingConfig"] = pulumi.Map{"maxEnvironments": pulumi.Int(in.MaxEnvironments)}
	}
	if in.RateLimit > 0 {
		endpointProps["throttleConfig"] = pulumi.Map{"rateLimit": pulumi.Int(in.RateLimit)}
	}
	o.Endpoint = &lambdaweb.FunctionEndpoint{}
	err = ctx.RegisterResource("aws:lambdaweb/functionEndpoint:FunctionEndpoint", name+"-endpoint",
		hatch.Merge(in.Hatch["endpoint"], endpointProps), o.Endpoint, opt, pulumi.DependsOn([]pulumi.Resource{o.Revision}))
	if err != nil {
		return nil, err
	}
	o.EndpointURL = o.Endpoint.DomainName.ApplyT(func(d string) string { return "https://" + d }).(pulumi.StringOutput)

	// ── OAC (oac only) ──
	if in.Mode == ProtectionOAC {
		o.OAC = &cloudfront.OriginAccessControl{}
		err = ctx.RegisterResource("aws:cloudfront/originAccessControl:OriginAccessControl", name+"-web-oac", pulumi.Map{
			"name":                          pulumi.String(OACName(ctx, name, "web-oac")),
			"originAccessControlOriginType": pulumi.String("lambda"),
			"signingBehavior":               pulumi.String("always-amz-auth"),
			"signingProtocol":               pulumi.String("sigv4"),
		}, o.OAC, opt)
		if err != nil {
			return nil, err
		}
	}

	o.OriginReadTimeout = in.Timeout
	if o.OriginReadTimeout > maxCloudFrontOriginReadTimeout {
		o.OriginReadTimeout = maxCloudFrontOriginReadTimeout
		ctx.Log.Warn(fmt.Sprintf("timeout is %d s, but CloudFront waits at most %d s for a response unless the "+
			"origin response timeout quota is raised; longer requests through CloudFront get a 504.",
			in.Timeout, maxCloudFrontOriginReadTimeout), &pulumi.LogArgs{Resource: parent})
	}

	return o, nil
}

// OriginDomain is the endpoint's hostname, for the CloudFront origin.
func (o *WebFunctionOrigin) OriginDomain() pulumi.StringOutput {
	return o.Endpoint.DomainName
}

// ApplyTo points the CloudFront args at this origin.
func (o *WebFunctionOrigin) ApplyTo(cf *CloudFrontArgs) {
	cf.LambdaOriginDomain = o.OriginDomain()
	cf.LambdaOAC = o.OAC
	cf.OriginReadTimeout = o.OriginReadTimeout
}

// GrantCloudFrontAccess writes the function's resource policy under "oac":
// CloudFront may invoke the endpoint for this distribution, and every other
// caller is denied, including IAM principals in the account (D2). Under
// "none" the endpoint is public and Lambda doesn't evaluate a resource
// policy, so none is written.
func (o *WebFunctionOrigin) GrantCloudFrontAccess(distributionArn pulumi.StringOutput) error {
	if o.mode != ProtectionOAC {
		return nil
	}
	policy := pulumi.All(o.Endpoint.Arn, distributionArn).ApplyT(func(v []interface{}) (string, error) {
		return WebFunctionResourcePolicy(v[0].(string), v[1].(string))
	}).(pulumi.StringOutput)
	return o.ctx.RegisterResource("aws:lambdaweb/resourcePolicy:ResourcePolicy", o.name+"-access", pulumi.Map{
		"resourceArn": o.Function.Arn,
		"policy":      policy,
	}, &lambdaweb.ResourcePolicy{}, pulumi.Parent(o.parent))
}

// EndpointAuthType maps a protection mode to the endpoint's auth type.
func EndpointAuthType(mode string) string {
	if mode == ProtectionOAC {
		return webFunctionAuthIAM
	}
	return webFunctionAuthPublic
}

// WebFunctionEnvironment is the revision's environment: NODE_ENV=production
// unless the app sets it, and --enable-source-maps added to NODE_OPTIONS
// when source maps are on (kept alongside any NODE_OPTIONS the app sets).
func WebFunctionEnvironment(env map[string]pulumi.StringInput, sourceMaps bool) pulumi.StringMap {
	out := pulumi.StringMap{"NODE_ENV": pulumi.String("production")}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out[k] = env[k]
	}
	if sourceMaps {
		if user, ok := env["NODE_OPTIONS"]; ok {
			out["NODE_OPTIONS"] = user.ToStringOutput().ApplyT(func(v string) string {
				if strings.Contains(v, "--enable-source-maps") {
					return v
				}
				return strings.TrimSpace(v + " --enable-source-maps")
			}).(pulumi.StringOutput)
		} else {
			out["NODE_OPTIONS"] = pulumi.String("--enable-source-maps")
		}
	}
	return out
}

// WebFunctionResourcePolicy allows CloudFront to invoke the endpoint for one
// distribution, and denies everyone else (D2; verified in the spike).
func WebFunctionResourcePolicy(endpointArn, distributionArn string) (string, error) {
	return policyJSON([]map[string]interface{}{
		{
			"Sid":       "AllowCloudFrontOACAccess",
			"Effect":    "Allow",
			"Principal": map[string]string{"Service": "cloudfront.amazonaws.com"},
			"Action":    "lambda:InvokeWebFunctionEndpoint",
			"Resource":  endpointArn,
			"Condition": map[string]interface{}{"StringEquals": map[string]string{"aws:SourceArn": distributionArn}},
		},
		{
			"Sid":       "DenyAllButThisDistribution",
			"Effect":    "Deny",
			"Principal": "*",
			"Action":    "lambda:InvokeWebFunctionEndpoint",
			"Resource":  endpointArn,
			"Condition": map[string]interface{}{"StringNotEquals": map[string]string{"aws:SourceArn": distributionArn}},
		},
	})
}

// CodeBucketPolicy lets Lambda read the code zip for this function's
// revisions, and nothing else. The caller is the revision ARN, a sub-path of
// the function ARN, so the condition is ArnLike with a wildcard.
func CodeBucketPolicy(bucketArn, functionArn string) (string, error) {
	return policyJSON([]map[string]interface{}{
		{
			"Sid":       "LambdaReadsCode",
			"Effect":    "Allow",
			"Principal": map[string]string{"Service": "lambda.amazonaws.com"},
			"Action":    []string{"s3:GetObject", "s3:GetObjectVersion"},
			"Resource":  bucketArn + "/*",
			"Condition": map[string]interface{}{"ArnLike": map[string]string{"aws:SourceArn": functionArn + "*"}},
		},
		{
			"Sid":       "DenyInsecureTransport",
			"Effect":    "Deny",
			"Principal": "*",
			"Action":    "s3:*",
			"Resource":  []string{bucketArn, bucketArn + "/*"},
			"Condition": map[string]interface{}{"Bool": map[string]string{"aws:SecureTransport": "false"}},
		},
	})
}

// LogsPolicy lets the function write to its two log groups (the group and
// its ".local" companion), whose ARNs share the group's prefix.
func LogsPolicy(logGroupArn string) (string, error) {
	prefix := strings.TrimSuffix(logGroupArn, ":*")
	return policyJSON([]map[string]interface{}{
		{
			"Effect":   "Allow",
			"Action":   []string{"logs:CreateLogStream", "logs:PutLogEvents"},
			"Resource": []string{prefix + ":*", prefix + ".local:*"},
		},
	})
}

func policyJSON(statements []map[string]interface{}) (string, error) {
	b, err := json.Marshal(map[string]interface{}{"Version": "2012-10-17", "Statement": statements})
	return string(b), err
}

// webFunctionCode returns the zip to upload: the CLI's build, or a
// placeholder for a preview without one.
func webFunctionCode(ctx *pulumi.Context, name, zipPath string) (pulumi.Asset, error) {
	if zipPath != "" {
		return pulumi.NewFileAsset(zipPath), nil
	}
	if ctx.DryRun() {
		return pulumi.NewStringAsset("placeholder: anvil deploy builds the server"), nil
	}
	return nil, fmt.Errorf("WebFunction %q: no build artifact — deploy with anvil deploy, which builds the server first", name)
}

func stageIDFromConfig(ctx *pulumi.Context) string {
	v, _ := ctx.GetConfig("anvil:stageId")
	return v
}
