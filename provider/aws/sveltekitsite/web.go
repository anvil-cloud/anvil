package aws

import (
	"archive/zip"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/anvil-cloud/anvil/provider/internal/awssite"
)

// Server compute for a SvelteKitSite (contributing/design/web-function/design.md, §7).
const (
	// ComputeEvent runs adapter-node behind a Lambda Function URL with the
	// Lambda Web Adapter layer. The default.
	ComputeEvent = "event"
	// ComputeWeb runs adapter-node as a Lambda Web Function.
	ComputeWeb = "web"
)

// webServerTimeout is the Web Function request timeout, the same as the
// event Lambda's.
const webServerTimeout = 30

// webServerLogRetentionDays is the Web Function log retention.
const webServerLogRetentionDays = 30

// adapterEntryName is what adapter-node's build/index.js is renamed to in the
// zip, so Anvil's index.js (which Lambda runs) can set PORT first and then
// import it.
const adapterEntryName = "sveltekit.js"

// webIndexJS is the zip's index.js. Lambda gives the server its address in
// AWS_LAMBDA_HTTP_ENDPOINT (host:port) and sets no PORT; adapter-node reads
// PORT and binds 0.0.0.0, which is what Lambda expects. The import is dynamic
// so it runs after PORT is set (static imports would run first).
const webIndexJS = `if(process.env.AWS_LAMBDA_HTTP_ENDPOINT&&!process.env.PORT){process.env.PORT=process.env.AWS_LAMBDA_HTTP_ENDPOINT.split(":").pop();}
await import("./` + adapterEntryName + `");
`

// webPackageJSON makes Node load the zip's .js files as ES modules, which is
// what adapter-node emits.
const webPackageJSON = "{\"type\":\"module\"}\n"

// zipEpoch is the fixed modification time of every zip entry, so the same
// build gives the same zip and an unchanged site makes no new revision.
var zipEpoch = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

// resolveCompute validates compute and the protection it's combined with.
func resolveCompute(compute, protection string) (string, error) {
	switch compute {
	case "", ComputeEvent:
		return ComputeEvent, nil
	case ComputeWeb:
		if protection == awssite.ProtectionEdgeOAC {
			return "", fmt.Errorf("protection %q only applies to compute %q. With compute %q, use %q "+
				"(the default): CloudFront signs requests to the Web Function itself, so no Lambda@Edge "+
				"function is needed and request bodies aren't limited to 1 MB",
				awssite.ProtectionEdgeOAC, ComputeEvent, ComputeWeb, awssite.ProtectionOAC)
		}
		return ComputeWeb, nil
	default:
		return "", fmt.Errorf("invalid compute %q: must be %q or %q", compute, ComputeEvent, ComputeWeb)
	}
}

// packageWebServer zips adapter-node's output for a Web Function: build/
// without client/ (static files go to S3), adapter-node's index.js renamed to
// sveltekit.js, plus Anvil's index.js and package.json. The zip is written to
// .anvil/build/<name>-server.zip under the project root.
//
// Like the event package, node_modules isn't included: adapter-node bundles
// devDependencies into build/, and packages under dependencies stay runtime
// imports (contributing/adding-a-site-framework.md).
func packageWebServer(projectRoot, name, serverDir string) (string, error) {
	buildDir := filepath.Dir(serverDir)

	files := map[string]string{} // zip name → source path
	err := filepath.WalkDir(buildDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(buildDir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "client" {
				return filepath.SkipDir
			}
			return nil
		}
		switch rel {
		case "index.js":
			files[adapterEntryName] = path
		case "package.json", adapterEntryName:
			return fmt.Errorf("build/%s would be overwritten by Anvil's Web Function wrapper; rename it", rel)
		default:
			files[rel] = path
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", buildDir, err)
	}
	if _, ok := files[adapterEntryName]; !ok {
		return "", fmt.Errorf("adapter-node's build/index.js not found in %s", buildDir)
	}

	names := make([]string, 0, len(files)+2)
	for n := range files {
		names = append(names, n)
	}
	names = append(names, "index.js", "package.json")
	sort.Strings(names)

	outDir := filepath.Join(projectRoot, ".anvil", "build")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	out := filepath.Join(outDir, name+"-server.zip")
	tmp := out + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	zw := zip.NewWriter(f)
	for _, n := range names {
		var data []byte
		switch n {
		case "index.js":
			data = []byte(webIndexJS)
		case "package.json":
			data = []byte(webPackageJSON)
		default:
			if data, err = os.ReadFile(files[n]); err != nil {
				f.Close()
				return "", err
			}
		}
		h := &zip.FileHeader{Name: n, Method: zip.Deflate, Modified: zipEpoch}
		h.SetMode(0o644)
		w, err := zw.CreateHeader(h)
		if err != nil {
			f.Close()
			return "", err
		}
		if _, err := w.Write(data); err != nil {
			f.Close()
			return "", err
		}
	}
	if err := zw.Close(); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return out, os.Rename(tmp, out)
}
