package bundler

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// Web server bundling for WebFunction (contributing/design/web-function/design.md, D4).
// Lambda's Bundle is left as it is; this is the long-running server variant.

// Web server output formats.
const (
	FormatESM = "esm"
	FormatCJS = "cjs"
)

// portPrelude sets PORT from the address Lambda gives the server, so apps
// that read PORT (most Node servers) listen in the right place. It only sets
// PORT when it's unset, and never touches the host: Lambda hands out
// 0.0.0.0, which is what servers bind by default.
const portPrelude = `if(process.env.AWS_LAMBDA_HTTP_ENDPOINT&&!process.env.PORT){process.env.PORT=process.env.AWS_LAMBDA_HTTP_ENDPOINT.split(":").pop();}`

// esmRequireShim gives an ESM bundle a require(), for CommonJS dependencies
// that call require() on Node built-ins.
const esmRequireShim = `import { createRequire as __anvilCreateRequire } from "node:module";const require = __anvilCreateRequire(import.meta.url);`

// WebBundleOptions controls BundleWebServer.
type WebBundleOptions struct {
	// EntryPoint is the server's source file, e.g. "services/api/server.ts".
	EntryPoint string
	// Format is FormatESM (default) or FormatCJS.
	Format string
	// PortPrelude adds the PORT prelude.
	PortPrelude bool
	// SourceMaps writes an external index.js.map without sources content.
	SourceMaps bool
}

// WebBundle is the output of BundleWebServer.
type WebBundle struct {
	// JS is index.js.
	JS []byte
	// SourceMap is index.js.map, or nil.
	SourceMap []byte
	// Inputs are the source files esbuild read, relative to the working
	// directory, sorted. They key the build cache.
	Inputs []string
}

// BundleWebServer bundles a Node server into one index.js. Everything is
// inlined; a native (.node) module fails the build with a clear message,
// since it can't be bundled (D4d).
func BundleWebServer(opts WebBundleOptions) (*WebBundle, error) {
	format := opts.Format
	if format == "" {
		format = FormatESM
	}

	var banner []string
	esFormat := api.FormatESModule
	mainFields := []string{"module", "main"}
	switch format {
	case FormatESM:
		banner = append(banner, esmRequireShim)
	case FormatCJS:
		esFormat = api.FormatCommonJS
		mainFields = []string{"main", "module"}
	default:
		return nil, fmt.Errorf("format %q: must be %q or %q", format, FormatESM, FormatCJS)
	}
	if opts.PortPrelude {
		banner = append(banner, portPrelude)
	}

	sourcemap := api.SourceMapNone
	if opts.SourceMaps {
		sourcemap = api.SourceMapLinked
	}

	result := api.Build(api.BuildOptions{
		EntryPoints:    []string{opts.EntryPoint},
		Outfile:        "index.js",
		Bundle:         true,
		Platform:       api.PlatformNode,
		Format:         esFormat,
		Engines:        []api.Engine{{Name: api.EngineNode, Version: "24"}},
		MainFields:     mainFields,
		Sourcemap:      sourcemap,
		SourcesContent: api.SourcesContentExclude,
		Banner:         map[string]string{"js": strings.Join(banner, "\n")},
		Metafile:       true,
		Write:          false,
		TreeShaking:    api.TreeShakingTrue,
		// Whitespace only: names stay readable in stack traces.
		MinifyWhitespace: true,
		Loader: map[string]api.Loader{
			".ts":   api.LoaderTS,
			".tsx":  api.LoaderTSX,
			".mts":  api.LoaderTS,
			".cts":  api.LoaderTS,
			".js":   api.LoaderJS,
			".jsx":  api.LoaderJSX,
			".mjs":  api.LoaderJS,
			".cjs":  api.LoaderJS,
			".json": api.LoaderJSON,
		},
		LogLevel: api.LogLevelSilent,
	})

	if len(result.Errors) > 0 {
		if mod := nativeModule(result.Errors); mod != "" {
			return nil, fmt.Errorf("%s imports the native module %s, which can't be bundled. "+
				"WebFunction bundles everything into one file; native (.node) modules aren't supported yet. "+
				"Use a pure-JS alternative (e.g. bcryptjs instead of bcrypt)", filepath.Base(opts.EntryPoint), mod)
		}
		return nil, formatBuildErrors(opts.EntryPoint, result.Errors)
	}

	b := &WebBundle{}
	for _, f := range result.OutputFiles {
		switch filepath.Base(f.Path) {
		case "index.js":
			b.JS = f.Contents
		case "index.js.map":
			b.SourceMap = f.Contents
		}
	}
	if b.JS == nil {
		return nil, fmt.Errorf("esbuild produced no output for %s", opts.EntryPoint)
	}

	var meta struct {
		Inputs map[string]json.RawMessage `json:"inputs"`
	}
	if err := json.Unmarshal([]byte(result.Metafile), &meta); err != nil {
		return nil, fmt.Errorf("reading esbuild metafile: %w", err)
	}
	for in := range meta.Inputs {
		// Skip virtual modules (e.g. "<stdin>", "ns:path").
		if strings.Contains(in, ":") || strings.HasPrefix(in, "<") {
			continue
		}
		b.Inputs = append(b.Inputs, in)
	}
	sort.Strings(b.Inputs)
	return b, nil
}

// nativeModule returns the .node file (or the package that pulls one in) a
// failed build tripped on, or "".
func nativeModule(errs []api.Message) string {
	for _, e := range errs {
		if !strings.Contains(e.Text, ".node") {
			continue
		}
		if e.Location != nil && e.Location.LineText != "" {
			return strings.TrimSpace(e.Location.LineText)
		}
		return e.Text
	}
	return ""
}

// WebPackageJSON is the package.json written next to index.js, so Node loads
// index.js in the bundle's format.
func WebPackageJSON(format string) []byte {
	typ := "module"
	if format == FormatCJS {
		typ = "commonjs"
	}
	return []byte(fmt.Sprintf("{\"type\":%q}\n", typ))
}
