package aws

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fakeSite is a SvelteKit project whose build is already done: `npm run build`
// is a no-op, and build/ looks like adapter-node's output.
func fakeSite(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("npm not on PATH")
	}
	root := t.TempDir()
	site := filepath.Join(root, "web")
	writeFile(t, filepath.Join(site, "package.json"), `{"scripts":{"build":"node -e 0"},"devDependencies":{"@sveltejs/adapter-node":"*"}}`)
	writeFile(t, filepath.Join(site, "svelte.config.js"), `import adapter from "@sveltejs/adapter-node";`)
	os.MkdirAll(filepath.Join(site, "node_modules"), 0o755)
	writeFile(t, filepath.Join(site, "build/index.js"), `import { handler } from "./handler.js"; console.log(handler);`)
	writeFile(t, filepath.Join(site, "build/handler.js"), `export const handler = 1;`)
	writeFile(t, filepath.Join(site, "build/server/chunks/app.js"), `export default 1;`)
	writeFile(t, filepath.Join(site, "build/client/_app/immutable/app.js"), `client`)
	writeFile(t, filepath.Join(site, "build/client/favicon.png"), `png`)
	return root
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
	case "aws:lambda/functionUrl:FunctionUrl":
		outs["functionUrl"] = resource.NewStringProperty("https://xyz.lambda-url.ap-northeast-1.on.aws/")
	case "aws:cloudfront/distribution:Distribution":
		outs["arn"] = resource.NewStringProperty("arn:aws:cloudfront::123:distribution/D1")
		outs["domainName"] = resource.NewStringProperty("d1.cloudfront.net")
	case "aws:cloudwatch/logGroup:LogGroup":
		outs["arn"] = resource.NewStringProperty("arn:aws:logs:r:1:log-group:" + args.Inputs["name"].StringValue() + ":*")
	case "aws:iam/role:Role":
		outs["arn"] = resource.NewStringProperty("arn:aws:iam::123:role/" + args.Name)
	}
	return args.Name + "_id", outs, nil
}

func (r *recorder) Call(args pulumi.MockCallArgs) (resource.PropertyMap, error) {
	return resource.PropertyMap{}, nil
}

func runSite(t *testing.T, args SvelteKitSiteArgs) (*recorder, *SvelteKitSite) {
	t.Helper()
	root := fakeSite(t)
	old, _ := os.Getwd()
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(old) })
	t.Setenv("PULUMI_CONFIG", `{"anvil:stage":"dev","anvil:stageId":"abc123","anvil:environment":"nonprod","aws:region":"ap-northeast-1"}`)

	args.Path = "web"
	r := &recorder{types: map[string]string{}, ins: map[string]resource.PropertyMap{}}
	var site *SvelteKitSite
	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		var err error
		site, err = NewSvelteKitSite(ctx, "web", args)
		return err
	}, pulumi.WithMocks("project", "stack", r))
	if err != nil {
		t.Fatal(err)
	}
	return r, site
}

func originDomains(r *recorder) []string {
	var out []string
	for _, o := range r.ins["web-cdn"]["origins"].ArrayValue() {
		out = append(out, o.ObjectValue()["domainName"].StringValue())
	}
	sort.Strings(out)
	return out
}

// The event server is what existed before compute: same resources, same names.
func TestEventComputeUnchanged(t *testing.T) {
	r, _ := runSite(t, SvelteKitSiteArgs{})
	for name, typ := range map[string]string{
		"web-server":             "aws:lambda/function:Function",
		"web-site-fn-url":        "aws:lambda/functionUrl:FunctionUrl",
		"web-site-lambda-role":   "aws:iam/role:Role",
		"web-site-fn-url-public": "aws:lambda/permission:Permission",
		"web-assets":             "aws:s3/bucketV2:BucketV2",
		"web-cdn":                "aws:cloudfront/distribution:Distribution",
	} {
		if r.types[name] != typ {
			t.Errorf("%s = %q, want %s", name, r.types[name], typ)
		}
	}
	for name, typ := range r.types {
		if strings.HasPrefix(typ, "aws:lambdaweb/") {
			t.Errorf("event compute created a Web Function resource: %s (%s)", name, typ)
		}
	}
	if r.ins["web-server"]["handler"].StringValue() != "run.sh" {
		t.Error("event Lambda changed")
	}
	if got := originDomains(r); !contains(got, "xyz.lambda-url.ap-northeast-1.on.aws") {
		t.Errorf("origins = %v, want the Function URL", got)
	}
}

func TestWebCompute(t *testing.T) {
	r, _ := runSite(t, SvelteKitSiteArgs{
		Compute:            "web",
		Environment:        map[string]string{"PUBLIC_NAME": "x"},
		RuntimeEnvironment: map[string]pulumi.StringInput{"TABLE": pulumi.String("notes")},
	})

	// No event server left over.
	for _, n := range []string{"web-server", "web-site-fn-url", "web-site-lambda-role", "web-lambda-oac"} {
		if _, ok := r.types[n]; ok {
			t.Errorf("%s created under compute web", n)
		}
	}

	// Same static side and distribution as event.
	if r.types["web-assets"] != "aws:s3/bucketV2:BucketV2" || r.types["web-cdn"] != "aws:cloudfront/distribution:Distribution" {
		t.Error("static bucket or distribution changed name or type")
	}
	if got := originDomains(r); !contains(got, "abc.lambda-web.on.aws") || len(got) != 2 {
		t.Errorf("origins = %v, want the S3 bucket and the Web Function endpoint", got)
	}

	// Locked to CloudFront by default.
	if r.ins["web-endpoint"]["authType"].StringValue() != "IamAuth" {
		t.Error("endpoint isn't IamAuth by default")
	}
	if r.types["web-access"] != "aws:lambdaweb/resourcePolicy:ResourcePolicy" {
		t.Error("no resource policy")
	}

	// Both kinds of environment reach the revision.
	env := r.ins["web-revision"]["serviceConfig"].ObjectValue()["environmentVariables"].ObjectValue()
	for _, k := range []string{"PUBLIC_NAME", "TABLE", "NODE_ENV"} {
		if _, ok := env[resource.PropertyKey(k)]; !ok {
			t.Errorf("revision env lacks %s: %v", k, env)
		}
	}
	if _, ok := env["AWS_LWA_PORT"]; ok {
		t.Error("Lambda Web Adapter env set on a Web Function")
	}
}

func TestWebComputeNone(t *testing.T) {
	r, _ := runSite(t, SvelteKitSiteArgs{Compute: "web", Protection: "none"})
	if _, ok := r.types["web-access"]; ok {
		t.Error("resource policy under none")
	}
	if r.ins["web-endpoint"]["authType"].StringValue() != "ApplicationManaged" {
		t.Error("endpoint not public under none")
	}
}

func TestResolveCompute(t *testing.T) {
	for in, want := range map[string]string{"": "event", "event": "event", "web": "web"} {
		if got, err := resolveCompute(in, ""); err != nil || got != want {
			t.Errorf("resolveCompute(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := resolveCompute("lambda", ""); err == nil {
		t.Error("unknown compute accepted")
	}
	if _, err := resolveCompute("web", "edge-oac"); err == nil || !strings.Contains(err.Error(), `"oac"`) {
		t.Errorf("edge-oac with web: %v, want an error pointing at oac", err)
	}
	if _, err := resolveCompute("event", "edge-oac"); err != nil {
		t.Errorf("edge-oac with event rejected: %v", err)
	}
}

func readZip(t *testing.T, path string) map[string]string {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	out := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		out[f.Name] = string(b)
	}
	return out
}

func TestPackageWebServer(t *testing.T) {
	root := fakeSite(t)
	serverDir := filepath.Join(root, "web/build/server")

	zipPath, err := packageWebServer(root, "web", serverDir)
	if err != nil {
		t.Fatal(err)
	}
	files := readZip(t, zipPath)
	var names []string
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	want := []string{"handler.js", "index.js", "package.json", "server/chunks/app.js", "sveltekit.js"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("zip = %v, want %v (client/ goes to S3)", names, want)
	}
	if !strings.Contains(files["sveltekit.js"], `from "./handler.js"`) {
		t.Error("adapter-node's index.js wasn't kept as sveltekit.js")
	}
	if !strings.Contains(files["index.js"], "AWS_LAMBDA_HTTP_ENDPOINT") || !strings.Contains(files["index.js"], `import("./sveltekit.js")`) {
		t.Errorf("index.js = %q", files["index.js"])
	}
	if files["package.json"] != "{\"type\":\"module\"}\n" {
		t.Errorf("package.json = %q", files["package.json"])
	}

	// Same build, same bytes: no new revision for an unchanged site.
	first, _ := os.ReadFile(zipPath)
	if _, err := packageWebServer(root, "web", serverDir); err != nil {
		t.Fatal(err)
	}
	again, _ := os.ReadFile(zipPath)
	if !bytes.Equal(first, again) {
		t.Error("the same build gave a different zip")
	}

	// A package.json in build/ would be replaced: refuse rather than guess.
	writeFile(t, filepath.Join(root, "web/build/package.json"), "{}")
	if _, err := packageWebServer(root, "web", serverDir); err == nil {
		t.Error("build/package.json silently overwritten")
	}
}

// The wrapper really starts adapter-node's server on Lambda's port.
func TestWebIndexStartsServer(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "index.js"), webIndexJS)
	writeFile(t, filepath.Join(dir, "package.json"), webPackageJSON)
	writeFile(t, filepath.Join(dir, adapterEntryName), `console.log("PORT=" + process.env.PORT);`)
	cmd := exec.Command("node", "index.js")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "AWS_LAMBDA_HTTP_ENDPOINT=0.0.0.0:3456")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !strings.Contains(string(out), "PORT=3456") {
		t.Errorf("output = %q, want PORT=3456", out)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
