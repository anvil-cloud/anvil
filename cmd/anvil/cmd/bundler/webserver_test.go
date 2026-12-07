package bundler

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// inDir runs the test with dir as the working directory (esbuild, globs and
// the cache all work relative to the project root).
func inDir(t *testing.T, dir string) {
	t.Helper()
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(old) })
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const testServer = `import { createServer } from "node:http";
import { greeting } from "../lib/greet";
createServer((req, res) => res.end(greeting())).listen(Number(process.env.PORT));
`

func TestBundleWebServerESM(t *testing.T) {
	dir := t.TempDir()
	inDir(t, dir)
	write(t, "services/api/server.ts", testServer)
	write(t, "services/lib/greet.ts", `export const greeting = (): string => "hi";`)

	b, err := BundleWebServer(WebBundleOptions{EntryPoint: "services/api/server.ts", Format: FormatESM, PortPrelude: true, SourceMaps: true})
	if err != nil {
		t.Fatal(err)
	}
	js := string(b.JS)
	if !strings.HasPrefix(js, esmRequireShim) {
		t.Error("ESM bundle doesn't start with the require shim")
	}
	if !strings.Contains(js, portPrelude) {
		t.Error("bundle lacks the PORT prelude")
	}
	if b.SourceMap == nil || bytes.Contains(b.SourceMap, []byte(`"sourcesContent"`)) {
		t.Errorf("want an external map without sourcesContent, got %d bytes", len(b.SourceMap))
	}
	if !strings.Contains(js, "sourceMappingURL=index.js.map") {
		t.Error("bundle doesn't reference index.js.map")
	}
	want := []string{"services/api/server.ts", "services/lib/greet.ts"}
	if !reflect.DeepEqual(b.Inputs, want) {
		t.Errorf("inputs = %v, want %v (an import outside the entry folder must be tracked)", b.Inputs, want)
	}
}

func TestBundleWebServerCJSWithoutPreludeOrMaps(t *testing.T) {
	dir := t.TempDir()
	inDir(t, dir)
	write(t, "server.js", `require("node:http").createServer(() => {}).listen(3000);`)

	b, err := BundleWebServer(WebBundleOptions{EntryPoint: "server.js", Format: FormatCJS})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b.JS), "createRequire") || strings.Contains(string(b.JS), "AWS_LAMBDA_HTTP_ENDPOINT") {
		t.Error("CJS bundle without prelude has a shim or prelude")
	}
	if b.SourceMap != nil {
		t.Error("source map written with sourceMaps off")
	}
	if string(WebPackageJSON(FormatCJS)) != "{\"type\":\"commonjs\"}\n" || string(WebPackageJSON(FormatESM)) != "{\"type\":\"module\"}\n" {
		t.Error("package.json type mismatch")
	}
}

func TestBundleWebServerNativeModule(t *testing.T) {
	dir := t.TempDir()
	inDir(t, dir)
	write(t, "server.js", `import addon from "./build/addon.node"; console.log(addon);`)
	write(t, "build/addon.node", "binary")

	_, err := BundleWebServer(WebBundleOptions{EntryPoint: "server.js"})
	if err == nil || !strings.Contains(err.Error(), "native module") {
		t.Fatalf("error = %v, want a native module message", err)
	}
}

func TestExpandGlobs(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "templates/a.html"), "a")
	write(t, filepath.Join(dir, "templates/emails/b.html"), "b")
	write(t, filepath.Join(dir, "templates/emails/c.txt"), "c")
	write(t, filepath.Join(dir, "config.json"), "{}")

	got, err := ExpandGlobs(dir, []string{"templates/**/*.html", "config.json"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"config.json", "templates/a.html", "templates/emails/b.html"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	if _, err := ExpandGlobs(dir, []string{"missing/*.html"}); err == nil {
		t.Error("a glob matching nothing should fail")
	}
	if _, err := ExpandGlobs(dir, []string{"../secrets"}); err == nil {
		t.Error("a glob outside the project should fail")
	}
}

func TestInputCacheFresh(t *testing.T) {
	dir := t.TempDir()
	inDir(t, dir)
	write(t, "a.ts", "one")
	write(t, "b.ts", "two")

	inputs, err := RecordInputs([]string{"a.ts", "b.ts", "a.ts"})
	if err != nil {
		t.Fatal(err)
	}
	c := &InputCache{Settings: "s1", Inputs: inputs}

	if !c.Fresh("s1", nil) {
		t.Fatal("unchanged inputs should be fresh")
	}
	if c.Fresh("s2", nil) {
		t.Error("changed settings should rebuild")
	}
	if c.Fresh("s1", []string{"new.txt"}) {
		t.Error("a new file from a glob should rebuild")
	}

	// Touch without changing content: mtime differs, hash matches → fresh.
	future := time.Now().Add(time.Hour)
	os.Chtimes("a.ts", future, future)
	if !c.Fresh("s1", nil) {
		t.Error("a touched but unchanged file should stay fresh")
	}

	write(t, "b.ts", "TWO")
	if c.Fresh("s1", nil) {
		t.Error("changed content should rebuild")
	}

	os.Remove("a.ts")
	if c.Fresh("s1", nil) {
		t.Error("a deleted input should rebuild")
	}

	var nilCache *InputCache
	if nilCache.Fresh("s1", nil) {
		t.Error("no cache should rebuild")
	}
}

func TestFindLockfile(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "package-lock.json"), "{}")
	write(t, filepath.Join(dir, "services/api/server.ts"), "")
	if got := FindLockfile(filepath.Join(dir, "services/api"), dir); got != "package-lock.json" {
		t.Errorf("got %q", got)
	}
	if got := FindLockfile(filepath.Join(dir, "services"), filepath.Join(dir, "services")); got != "" {
		t.Errorf("searched above root: %q", got)
	}
}

func TestZipEntriesDeterministic(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.zip")
	b := filepath.Join(dir, "b.zip")
	entries := []ZipEntry{{Name: "index.js", Data: []byte("x")}, {Name: "package.json", Data: []byte("{}")}}
	reversed := []ZipEntry{entries[1], entries[0]}
	if err := ZipEntries(a, entries); err != nil {
		t.Fatal(err)
	}
	if err := ZipEntries(b, reversed); err != nil {
		t.Fatal(err)
	}
	da, _ := os.ReadFile(a)
	db, _ := os.ReadFile(b)
	if !bytes.Equal(da, db) {
		t.Error("same entries in a different order gave different zips")
	}
}

func requireNode(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
}

func TestBootCheckPasses(t *testing.T) {
	requireNode(t)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "package.json"), `{"type":"module"}`)
	write(t, filepath.Join(dir, "index.js"), portPrelude+`
import { createServer } from "node:http";
createServer((q, s) => s.end("ok")).listen(Number(process.env.PORT));`)
	t.Setenv("PORT", "1") // must be ignored: Lambda doesn't set PORT

	res, err := BootCheck(dir, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped != "" {
		t.Fatalf("skipped: %s", res.Skipped)
	}
}

func TestBootCheckCrash(t *testing.T) {
	requireNode(t)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "index.js"), `console.error("missing config DATABASE_URL"); process.exit(1);`)

	_, err := BootCheck(dir, 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "exited before it listened") || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("error = %v, want an early-exit failure with the output", err)
	}
}

func TestBootCheckNeverListens(t *testing.T) {
	requireNode(t)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "index.js"), `setInterval(() => {}, 1000);`)

	start := time.Now()
	_, err := BootCheck(dir, 1*time.Second)
	if err == nil || !strings.Contains(err.Error(), "didn't listen") {
		t.Fatalf("error = %v, want a timeout failure", err)
	}
	if time.Since(start) > 4*time.Second {
		t.Errorf("took %s; the server wasn't stopped promptly", time.Since(start))
	}
}
