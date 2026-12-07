package webfunction

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/anvil-cloud/anvil/provider/sites"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func TestHostingInputs(t *testing.T) {
	if missing := sites.MissingHostingInputs(WebFunctionArgs{}); len(missing) > 0 {
		t.Fatalf("WebFunctionArgs is missing hosting inputs: %v", missing)
	}
}

func TestValidateArgs(t *testing.T) {
	ok := WebFunctionArgs{Entry: "services/api/server"}
	if err := validateArgs("api", ok); err != nil {
		t.Fatalf("valid args rejected: %v", err)
	}

	bad := map[string]WebFunctionArgs{
		"no entry":        {},
		"extension":       {Entry: "services/api/server.ts"},
		"outside root":    {Entry: "../other/server"},
		"absolute":        {Entry: "/srv/server"},
		"timeout low":     {Entry: "s", Timeout: 2},
		"timeout high":    {Entry: "s", Timeout: 901},
		"concurrency":     {Entry: "s", Performance: &WebFunctionPerformanceArgs{MaxConcurrency: 129}},
		"one environment": {Entry: "s", Performance: &WebFunctionPerformanceArgs{MaxEnvironments: 1}},
		"rate limit step": {Entry: "s", Performance: &WebFunctionPerformanceArgs{RateLimit: 150}},
		"rate limit gap":  {Entry: "s", Performance: &WebFunctionPerformanceArgs{RateLimit: 1500}},
		"format":          {Entry: "s", Format: "umd"},
		"retention":       {Entry: "s", LogRetention: "2w"},
		"reserved env":    {Entry: "s", Environment: map[string]pulumi.StringInput{"AWS_REGION": pulumi.String("x")}},
		"files outside":   {Entry: "s", Files: []string{"../secrets/*"}},
	}
	for name, args := range bad {
		if err := validateArgs("api", args); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}

	for _, r := range []int{100, 1000, 2000, 10000} {
		if !validRateLimit(r) {
			t.Errorf("rateLimit %d should be valid", r)
		}
	}
}

func TestManifestEntryDefaults(t *testing.T) {
	off := false
	e := manifestEntryFor("api", WebFunctionArgs{Entry: "services/api/server", BootCheck: &off, Files: []string{"t/*.html"}})
	if e.Type != "anvil:aws:WebFunction" || e.Entry != "services/api/server" {
		t.Errorf("entry = %+v", e)
	}
	b := e.WebFunction
	if b.Format != "esm" || !b.PortPrelude || !b.SourceMaps || b.BootCheck || len(b.Files) != 1 {
		t.Errorf("build = %+v", b)
	}
}

type recorder struct {
	mu    sync.Mutex
	types map[string]string
	ins   map[string]resource.PropertyMap
}

func (r *recorder) NewResource(args pulumi.MockResourceArgs) (string, resource.PropertyMap, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.types[args.Name] = args.TypeToken
	r.ins[args.Name] = args.Inputs
	outs := args.Inputs.Copy()
	switch args.TypeToken {
	case "aws:lambdaweb/function:Function":
		outs["arn"] = resource.NewStringProperty("arn:aws:lambda:ap-northeast-1:123:web-function/fn")
	case "aws:lambdaweb/functionEndpoint:FunctionEndpoint":
		outs["arn"] = resource.NewStringProperty("arn:aws:lambda:ap-northeast-1:123:web-function/fn/endpoint/main")
		outs["domainName"] = resource.NewStringProperty("abc.lambda-web.on.aws")
	case "aws:cloudfront/distribution:Distribution":
		outs["arn"] = resource.NewStringProperty("arn:aws:cloudfront::123:distribution/D1")
		outs["domainName"] = resource.NewStringProperty("d1.cloudfront.net")
	case "aws:cloudwatch/logGroup:LogGroup":
		outs["arn"] = resource.NewStringProperty("arn:aws:logs:r:1:log-group:" + args.Inputs["name"].StringValue() + ":*")
	}
	return args.Name + "_id", outs, nil
}

func (r *recorder) Call(args pulumi.MockCallArgs) (resource.PropertyMap, error) {
	return resource.PropertyMap{}, nil
}

func run(t *testing.T, args WebFunctionArgs) *recorder {
	t.Helper()
	zip, _ := filepath.Abs("testdata/server.zip")
	t.Setenv("PULUMI_CONFIG", `{"anvil:stage":"dev","anvil:stageId":"abc123","anvil:environment":"nonprod","anvil:fn-api":"`+zip+`"}`)
	r := &recorder{types: map[string]string{}, ins: map[string]resource.PropertyMap{}}
	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		_, err := NewWebFunction(ctx, "api", args)
		return err
	}, pulumi.WithMocks("project", "stack", r))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestWebFunctionDefaultIsLockedToCloudFront(t *testing.T) {
	r := run(t, WebFunctionArgs{Entry: "services/api/server"})

	dist := r.ins["api-cdn"]
	origins := dist["origins"].ArrayValue()
	if len(origins) != 1 {
		t.Fatalf("origins = %d, want only the Web Function", len(origins))
	}
	o := origins[0].ObjectValue()
	if o["domainName"].StringValue() != "abc.lambda-web.on.aws" {
		t.Errorf("origin domain = %v", o["domainName"])
	}
	if !o["originAccessControlId"].IsString() {
		t.Error("origin isn't signed with the OAC")
	}
	if got := o["customOriginConfig"].ObjectValue()["originReadTimeout"].NumberValue(); got != 30 {
		t.Errorf("originReadTimeout = %v, want the 30 s timeout", got)
	}
	def := dist["defaultCacheBehavior"].ObjectValue()
	if def["cachePolicyId"].StringValue() != "4135ea2d-6df8-44a3-9df3-4b5a84be39ad" {
		t.Error("default behavior isn't CachingDisabled")
	}
	if _, ok := def["lambdaFunctionAssociations"]; ok {
		t.Error("Lambda@Edge is rejected on Web Function origins")
	}

	if r.types["api-access"] != "aws:lambdaweb/resourcePolicy:ResourcePolicy" {
		t.Error("no resource policy under the default protection")
	}
	if _, ok := r.types["api-lambda-oac"]; ok {
		t.Error("the Function URL OAC was created for a WebFunction")
	}
	if got := r.ins["api-logs"]["retentionInDays"].NumberValue(); got != 30 {
		t.Errorf("log retention = %v, want 30 days by default", got)
	}
}

func TestWebFunctionNone(t *testing.T) {
	r := run(t, WebFunctionArgs{Entry: "s", Protection: "none"})
	if _, ok := r.types["api-access"]; ok {
		t.Error("resource policy written under none")
	}
	o := r.ins["api-cdn"]["origins"].ArrayValue()[0].ObjectValue()
	if _, ok := o["originAccessControlId"]; ok {
		t.Error("origin signed under none")
	}
	if r.ins["api-endpoint"]["authType"].StringValue() != "ApplicationManaged" {
		t.Error("endpoint not public under none")
	}
}

func TestBuildModeWritesManifest(t *testing.T) {
	dir := t.TempDir()
	old, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(old)
	t.Setenv("ANVIL_BUILD_MODE", "true")
	t.Setenv("PULUMI_CONFIG", `{"anvil:stage":"dev","anvil:stageId":"abc123","anvil:environment":"nonprod"}`)

	r := &recorder{types: map[string]string{}, ins: map[string]resource.PropertyMap{}}
	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		_, err := NewWebFunction(ctx, "api", WebFunctionArgs{Entry: "services/api/server", Format: "cjs"})
		return err
	}, pulumi.WithMocks("project", "stack", r))
	if err != nil {
		t.Fatal(err)
	}
	delete(r.types, "api") // the component itself
	if len(r.types) != 0 {
		t.Errorf("build mode created resources: %v", r.types)
	}
	data, err := os.ReadFile(".anvil/build-manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Functions []manifestEntry `json:"functions"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Functions) != 1 || m.Functions[0].WebFunction.Format != "cjs" {
		t.Errorf("manifest = %s", data)
	}
	if !strings.Contains(string(data), `"bootCheck": true`) {
		t.Errorf("boot check not on by default: %s", data)
	}
}
