package aws

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"

	"github.com/anvil-cloud/anvil/cmd/anvil/cmd/bundler"
)

// WebFunctionOptions are a WebFunction's build settings, from the manifest.
type WebFunctionOptions struct {
	// Format is "esm" (default) or "cjs".
	Format string
	// PortPrelude sets PORT from AWS_LAMBDA_HTTP_ENDPOINT.
	PortPrelude bool
	// SourceMaps writes index.js.map.
	SourceMaps bool
	// BootCheck starts the server locally before upload (D8).
	BootCheck bool
	// Files are globs, relative to the project root, copied into the zip.
	Files []string
}

// cacheVersion changes whenever the build output format changes, so old
// caches never match.
const webFunctionCacheVersion = "webfunction/1"

// BuildWebFunction bundles a WebFunction's server into
// .anvil/build/{name}.zip: index.js (+ index.js.map), a package.json that
// sets the module type, and the `files` globs at their project-relative
// paths. A build whose inputs haven't changed is reused, boot check
// included.
func BuildWebFunction(name, entryFile string, opts WebFunctionOptions, forceCache bool) (*BuildResult, error) {
	zipPath := bundler.ZipFilePath(name)
	if opts.Format == "" {
		opts.Format = bundler.FormatESM
	}

	if forceCache {
		if _, err := os.Stat(zipPath); err == nil {
			fmt.Printf("  ⚡ %s — --force-cache skipping rebuild\n", name)
			return &BuildResult{FunctionName: name, ZipPath: zipPath, Skipped: true}, nil
		}
	}

	files, err := bundler.ExpandGlobs(".", opts.Files)
	if err != nil {
		return nil, err
	}
	settings := bundler.SettingsFingerprint(webFunctionCacheVersion, esbuildVersion(), entryFile,
		opts.Format, opts.PortPrelude, opts.SourceMaps, opts.Files)

	// ── Cache: every input unchanged, and the boot check passed if it's on ──
	if cache := bundler.ReadInputCache(name); cache.Fresh(settings, files) && (cache.BootChecked || !opts.BootCheck) {
		if _, err := os.Stat(zipPath); err == nil {
			fmt.Printf("%s — no changes detected, using cached build\n", name)
			return &BuildResult{FunctionName: name, ZipPath: zipPath, Skipped: true}, nil
		}
	}

	fmt.Printf("  🔨 Building %s (%s)...\n", name, filepath.Base(entryFile))
	bundle, err := bundler.BundleWebServer(bundler.WebBundleOptions{
		EntryPoint:  entryFile,
		Format:      opts.Format,
		PortPrelude: opts.PortPrelude,
		SourceMaps:  opts.SourceMaps,
	})
	if err != nil {
		return nil, err
	}

	// ── Stage the package: exactly what gets zipped, and what the boot check runs ──
	entries := []bundler.ZipEntry{
		{Name: "index.js", Data: bundle.JS},
		{Name: "package.json", Data: bundler.WebPackageJSON(opts.Format)},
	}
	if bundle.SourceMap != nil {
		entries = append(entries, bundler.ZipEntry{Name: "index.js.map", Data: bundle.SourceMap})
	}
	for _, f := range files {
		if f == "index.js" || f == "index.js.map" || f == "package.json" {
			return nil, fmt.Errorf("files: %q would overwrite the bundle's own %s; move it into a folder", f, f)
		}
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, fmt.Errorf("files: %w", err)
		}
		info, _ := os.Stat(f)
		entries = append(entries, bundler.ZipEntry{Name: f, Data: data, Mode: info.Mode().Perm()})
	}

	stageDir := filepath.Join(filepath.Dir(zipPath), name+"-server")
	if err := writeStage(stageDir, entries); err != nil {
		return nil, err
	}

	// ── Zip and boot check, side by side ──
	var wg sync.WaitGroup
	var zipErr, bootErr error
	var boot *bundler.BootCheckResult
	wg.Add(1)
	go func() {
		defer wg.Done()
		zipErr = bundler.ZipEntries(zipPath, entries)
	}()
	if opts.BootCheck {
		wg.Add(1)
		go func() {
			defer wg.Done()
			boot, bootErr = bundler.BootCheck(stageDir, bundler.BootTimeout)
		}()
	}
	wg.Wait()

	if bootErr != nil {
		os.Remove(zipPath) // never leave a zip that failed the check for --force-cache to pick up
		return nil, fmt.Errorf("boot check failed: %w\n\n  Nothing was uploaded; the current version keeps serving. "+
			"If this app can't start outside AWS, set bootCheck: false", bootErr)
	}
	if zipErr != nil {
		return nil, fmt.Errorf("failed to zip %s: %w", name, zipErr)
	}
	bootChecked := false
	if boot != nil {
		if boot.Warning != "" {
			fmt.Printf("  ⚠️  %s: %s\n", name, boot.Warning)
		}
		if boot.Skipped != "" {
			fmt.Printf("  ⚠️  %s: boot check skipped: %s\n", name, boot.Skipped)
		} else {
			bootChecked = true
		}
	}

	// ── Cache: what this build read ──
	inputs := append([]string{}, bundle.Inputs...)
	inputs = append(inputs, files...)
	if lock := bundler.FindLockfile(filepath.Dir(entryFile), "."); lock != "" {
		inputs = append(inputs, lock)
	}
	if recorded, err := bundler.RecordInputs(inputs); err != nil {
		fmt.Printf("  ⚠️  Failed to write cache for %s: %v\n", name, err)
	} else if err := bundler.WriteInputCache(name, &bundler.InputCache{
		Settings: settings, Inputs: recorded, BootChecked: bootChecked,
	}); err != nil {
		fmt.Printf("  ⚠️  Failed to write cache for %s: %v\n", name, err)
	}

	fmt.Printf("  ✅ %s built successfully\n", name)
	return &BuildResult{FunctionName: name, ZipPath: zipPath}, nil
}

// writeStage replaces dir with the package's files.
func writeStage(dir string, entries []bundler.ZipEntry) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	for _, e := range entries {
		p := filepath.Join(dir, filepath.FromSlash(e.Name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		mode := e.Mode
		if mode == 0 {
			mode = 0o644
		}
		if err := os.WriteFile(p, e.Data, mode); err != nil {
			return err
		}
	}
	return nil
}

// esbuildVersion is the linked esbuild module's version: a new esbuild can
// change output, so it's part of the cache key.
func esbuildVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			if dep.Path == "github.com/evanw/esbuild" {
				return dep.Version
			}
		}
	}
	return "unknown"
}
