package aws

import (
	"archive/zip"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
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

func chdir(t *testing.T, dir string) {
	t.Helper()
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(old) })
}

func zipNames(t *testing.T, path string) []string {
	t.Helper()
	r, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var names []string
	for _, f := range r.File {
		names = append(names, f.Name)
	}
	sort.Strings(names)
	return names
}

func TestBuildWebFunction(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
	chdir(t, t.TempDir())
	writeFile(t, "services/api/server.ts", `import { createServer } from "node:http";
import { msg } from "../shared/msg";
createServer((q, s) => s.end(msg)).listen(Number(process.env.PORT));`)
	writeFile(t, "services/shared/msg.ts", `export const msg = "v1";`)
	writeFile(t, "templates/welcome.html", "<p>hi</p>")
	writeFile(t, "package-lock.json", "{}")

	opts := WebFunctionOptions{Format: "esm", PortPrelude: true, SourceMaps: true, BootCheck: true, Files: []string{"templates/*.html"}}

	res, err := BuildWebFunction("api", "services/api/server.ts", opts, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped {
		t.Fatal("first build was skipped")
	}
	want := []string{"index.js", "index.js.map", "package.json", "templates/welcome.html"}
	if got := zipNames(t, res.ZipPath); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("zip = %v, want %v", got, want)
	}
	first, _ := os.ReadFile(res.ZipPath)

	// Nothing changed: cached, boot check included.
	res, err = BuildWebFunction("api", "services/api/server.ts", opts, false)
	if err != nil || !res.Skipped {
		t.Fatalf("second build: skipped=%v err=%v, want a cache hit", res != nil && res.Skipped, err)
	}

	// An import outside the entry folder changed: rebuild.
	writeFile(t, "services/shared/msg.ts", `export const msg = "v2";`)
	res, err = BuildWebFunction("api", "services/api/server.ts", opts, false)
	if err != nil || res.Skipped {
		t.Fatalf("after editing an import: skipped=%v err=%v, want a rebuild", res != nil && res.Skipped, err)
	}

	// Back to the original content: byte-identical zip.
	writeFile(t, "services/shared/msg.ts", `export const msg = "v1";`)
	res, err = BuildWebFunction("api", "services/api/server.ts", opts, false)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := os.ReadFile(res.ZipPath)
	if !bytes.Equal(first, again) {
		t.Error("identical inputs gave a different zip")
	}

	// Lockfile change: rebuild.
	writeFile(t, "package-lock.json", `{"lockfileVersion":3}`)
	if res, err = BuildWebFunction("api", "services/api/server.ts", opts, false); err != nil || res.Skipped {
		t.Fatalf("after a lockfile change: skipped=%v err=%v", res != nil && res.Skipped, err)
	}
}

func TestBuildWebFunctionBootCheckBlocksUpload(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
	chdir(t, t.TempDir())
	writeFile(t, "server.ts", `throw new Error("boom at startup");`)

	_, err := BuildWebFunction("api", "server.ts", WebFunctionOptions{PortPrelude: true, BootCheck: true}, false)
	if err == nil || !strings.Contains(err.Error(), "boot check failed") || !strings.Contains(err.Error(), "boom at startup") {
		t.Fatalf("error = %v, want a boot check failure with the server's output", err)
	}
	if _, err := os.Stat(".anvil/build/api.zip"); !os.IsNotExist(err) {
		t.Error("a zip that failed the boot check was left behind")
	}

	// bootCheck: false ships it anyway.
	if _, err := BuildWebFunction("api", "server.ts", WebFunctionOptions{PortPrelude: true}, false); err != nil {
		t.Fatalf("with bootCheck off: %v", err)
	}
}
