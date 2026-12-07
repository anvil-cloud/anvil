package awssite

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// recorder keeps every registered resource's type and inputs.
type recorder struct {
	mu        sync.Mutex
	resources map[string]resource.PropertyMap // logical name → inputs
	types     map[string]string               // logical name → type token
}

func (r *recorder) NewResource(args pulumi.MockResourceArgs) (string, resource.PropertyMap, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resources[args.Name] = args.Inputs
	r.types[args.Name] = args.TypeToken
	outs := args.Inputs.Copy()
	switch args.TypeToken {
	case "aws:lambdaweb/function:Function":
		outs["arn"] = resource.NewStringProperty("arn:aws:lambda:ap-northeast-1:123:web-function/" + args.Inputs["functionName"].StringValue())
	case "aws:lambdaweb/functionEndpoint:FunctionEndpoint":
		outs["arn"] = resource.NewStringProperty("arn:aws:lambda:ap-northeast-1:123:web-function/fn/endpoint/main")
		outs["domainName"] = resource.NewStringProperty("abc.lambda-web.ap-northeast-1.on.aws")
	case "aws:s3/bucketObjectv2:BucketObjectv2":
		outs["versionId"] = resource.NewStringProperty("v1")
	case "aws:cloudwatch/logGroup:LogGroup":
		outs["arn"] = resource.NewStringProperty("arn:aws:logs:ap-northeast-1:123:log-group:" + args.Inputs["name"].StringValue() + ":*")
	}
	return args.Name + "_id", outs, nil
}

func (r *recorder) Call(args pulumi.MockCallArgs) (resource.PropertyMap, error) {
	return resource.PropertyMap{}, nil
}

func runOrigin(t *testing.T, in WebFunctionOriginInputs) *recorder {
	t.Helper()
	t.Setenv("PULUMI_CONFIG", `{"anvil:stage":"dev","anvil:stageId":"abc123","anvil:environment":"nonprod"}`)
	r := &recorder{resources: map[string]resource.PropertyMap{}, types: map[string]string{}}
	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		o, err := NewWebFunctionOrigin(ctx, nil, "api", in)
		if err != nil {
			return err
		}
		return o.GrantCloudFrontAccess(pulumi.String("arn:aws:cloudfront::123:distribution/D1").ToStringOutput())
	}, pulumi.WithMocks("project", "stack", r))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func baseInputs(mode string) WebFunctionOriginInputs {
	return WebFunctionOriginInputs{
		Mode:             mode,
		ZipPath:          "testdata/server.zip",
		Timeout:          30,
		LogRetentionDays: 30,
		SourceMaps:       true,
	}
}

func TestWebFunctionOriginOAC(t *testing.T) {
	r := runOrigin(t, baseInputs(ProtectionOAC))

	ep := r.resources["api-endpoint"]
	if got := ep["authType"].StringValue(); got != "IamAuth" {
		t.Errorf("authType = %q, want IamAuth", got)
	}
	if got := ep["autoDeploymentMode"].StringValue(); got != "LatestRevision" {
		t.Errorf("autoDeploymentMode = %q", got)
	}
	if got := ep["endpointType"].StringValue(); got != "HomeRegion" {
		t.Errorf("endpointType = %q", got)
	}

	oac, ok := r.resources["api-web-oac"]
	if !ok {
		t.Fatal("no OAC under oac")
	}
	if oac["signingBehavior"].StringValue() != "always-amz-auth" || oac["originAccessControlOriginType"].StringValue() != "lambda" {
		t.Errorf("OAC = %v", oac)
	}
	if got := oac["name"].StringValue(); got != "dev-api-web-oac-abc123" {
		t.Errorf("OAC name = %q", got)
	}

	if _, ok := r.resources["api-access"]; !ok {
		t.Fatal("no resource policy under oac")
	}

	if got := r.resources["api"]["functionName"].StringValue(); got != "dev-api-web-abc123" {
		t.Errorf("function name = %q", got)
	}

	rev := r.resources["api-revision"]
	runtime := rev["buildConfig"].ObjectValue()["runtimeConfig"].ObjectValue()["runtime"].StringValue()
	if runtime != WebFunctionRuntime {
		t.Errorf("runtime = %q", runtime)
	}
	env := rev["serviceConfig"].ObjectValue()["environmentVariables"].ObjectValue()
	if env["NODE_OPTIONS"].StringValue() != "--enable-source-maps" || env["NODE_ENV"].StringValue() != "production" {
		t.Errorf("env = %v", env)
	}

	for _, lg := range []string{"api-logs", "api-logs-local"} {
		in := r.resources[lg]
		if in["retentionInDays"].NumberValue() != 30 {
			t.Errorf("%s retention = %v", lg, in["retentionInDays"])
		}
	}
	if got := r.resources["api-logs-local"]["name"].StringValue(); got != "/aws/lambda/web/dev-api-web-abc123.local" {
		t.Errorf("local log group = %q", got)
	}
}

func TestWebFunctionOriginNone(t *testing.T) {
	r := runOrigin(t, baseInputs(ProtectionNone))
	if got := r.resources["api-endpoint"]["authType"].StringValue(); got != "ApplicationManaged" {
		t.Errorf("authType = %q, want ApplicationManaged", got)
	}
	if _, ok := r.resources["api-web-oac"]; ok {
		t.Error("OAC created under none")
	}
	if _, ok := r.resources["api-access"]; ok {
		t.Error("resource policy written under none; Lambda doesn't evaluate it for public endpoints")
	}
}

func TestWebFunctionOriginPerformance(t *testing.T) {
	in := baseInputs(ProtectionOAC)
	in.MaxConcurrency = 16
	in.MaxEnvironments = 4
	in.RateLimit = 200
	r := runOrigin(t, in)

	sc := r.resources["api-revision"]["serviceConfig"].ObjectValue()
	if sc["maxConcurrencyPerEnvironment"].NumberValue() != 16 {
		t.Errorf("maxConcurrencyPerEnvironment = %v", sc["maxConcurrencyPerEnvironment"])
	}
	ep := r.resources["api-endpoint"]
	if ep["scalingConfig"].ObjectValue()["maxEnvironments"].NumberValue() != 4 {
		t.Errorf("scalingConfig = %v", ep["scalingConfig"])
	}
	if ep["throttleConfig"].ObjectValue()["rateLimit"].NumberValue() != 200 {
		t.Errorf("throttleConfig = %v", ep["throttleConfig"])
	}

	// Unset performance leaves Lambda's defaults.
	r = runOrigin(t, baseInputs(ProtectionOAC))
	if _, ok := r.resources["api-endpoint"]["scalingConfig"]; ok {
		t.Error("scalingConfig set without maxEnvironments")
	}
}

func TestWebFunctionResourcePolicyDeniesOthers(t *testing.T) {
	doc, err := WebFunctionResourcePolicy("arn:ep", "arn:dist")
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Statement []struct {
			Effect    string
			Principal interface{}
			Action    string
			Resource  string
			Condition map[string]map[string]string
		}
	}
	if err := json.Unmarshal([]byte(doc), &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Statement) != 2 {
		t.Fatalf("statements = %d", len(p.Statement))
	}
	allow, deny := p.Statement[0], p.Statement[1]
	if allow.Effect != "Allow" || allow.Condition["StringEquals"]["aws:SourceArn"] != "arn:dist" {
		t.Errorf("allow = %+v", allow)
	}
	if deny.Effect != "Deny" || deny.Principal != "*" || deny.Condition["StringNotEquals"]["aws:SourceArn"] != "arn:dist" {
		t.Errorf("deny = %+v", deny)
	}
	for _, s := range p.Statement {
		if s.Action != "lambda:InvokeWebFunctionEndpoint" || s.Resource != "arn:ep" {
			t.Errorf("statement = %+v", s)
		}
	}
}

func TestCodeBucketPolicyScopesToFunction(t *testing.T) {
	doc, err := CodeBucketPolicy("arn:aws:s3:::code", "arn:aws:lambda:r:1:web-function/fn")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc, `"ArnLike":{"aws:SourceArn":"arn:aws:lambda:r:1:web-function/fn*"}`) {
		t.Errorf("policy lacks the revision ArnLike condition: %s", doc)
	}
	if !strings.Contains(doc, `"Service":"lambda.amazonaws.com"`) {
		t.Errorf("policy lacks the Lambda service principal: %s", doc)
	}
}

func TestLogsPolicyCoversLocalGroup(t *testing.T) {
	doc, err := LogsPolicy("arn:aws:logs:r:1:log-group:/aws/lambda/web/fn:*")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"log-group:/aws/lambda/web/fn:*", "log-group:/aws/lambda/web/fn.local:*"} {
		if !strings.Contains(doc, want) {
			t.Errorf("policy lacks %s: %s", want, doc)
		}
	}
}

func TestResolveWebFunctionProtection(t *testing.T) {
	tests := []struct {
		mode        string
		waf, origin bool
		want        string
		warning     bool
		err         bool
	}{
		{mode: "", want: ProtectionOAC},
		{mode: "oac", want: ProtectionOAC},
		{mode: "oac", waf: true, want: ProtectionOAC},
		{mode: "none", want: ProtectionNone},
		{mode: "none", waf: true, want: ProtectionNone, warning: true},
		{mode: "none", origin: true, want: ProtectionNone, warning: true},
		{mode: "edge-oac", err: true},
		{mode: "bogus", err: true},
	}
	for _, tt := range tests {
		got, err := ResolveWebFunctionProtection(tt.mode, tt.waf, tt.origin)
		if tt.err {
			if err == nil {
				t.Errorf("%q: want error", tt.mode)
			}
			continue
		}
		if err != nil || got.Mode != tt.want || (got.Warning != "") != tt.warning {
			t.Errorf("%q waf=%v origin=%v: got %+v, %v", tt.mode, tt.waf, tt.origin, got, err)
		}
	}
}

func TestBuildCloudFrontArgsWithoutBucket(t *testing.T) {
	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		cf := BuildCloudFrontArgs(CloudFrontArgs{
			Name:               "api",
			LambdaOriginDomain: pulumi.String("abc.on.aws").ToStringOutput(),
			OriginReadTimeout:  45,
		})
		origins := cf["origins"].(pulumi.Array)
		if len(origins) != 1 {
			t.Errorf("origins = %d, want only the server origin", len(origins))
		}
		got := origins[0].(pulumi.Map)["customOriginConfig"].(pulumi.Map)["originReadTimeout"]
		if got != pulumi.Int(45) {
			t.Errorf("originReadTimeout = %v", got)
		}
		return nil
	}, pulumi.WithMocks("project", "stack", &recorder{resources: map[string]resource.PropertyMap{}, types: map[string]string{}}))
	if err != nil {
		t.Fatal(err)
	}
}
