package webfunction

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

var sourceExtensions = []string{".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs"}

var retentionPresets = map[string]int{
	"7d": 7, "30d": 30, "90d": 90, "1y": 365, "3y": 1095, "6y": 2190, "7y": 2555,
}

// validateArgs rejects inputs that can't deploy. It runs in build mode too,
// so mistakes surface during discovery, before any build.
func validateArgs(name string, a WebFunctionArgs) error {
	fail := func(format string, v ...interface{}) error {
		return fmt.Errorf("WebFunction %q: "+format, append([]interface{}{name}, v...)...)
	}

	entry := a.Entry
	switch {
	case entry == "":
		return fail("entry is required, e.g. entry: \"services/%s/server\"", name)
	case filepath.IsAbs(entry) || strings.HasPrefix(path.Clean(filepath.ToSlash(entry)), ".."):
		return fail("entry %q must be relative to the project root, and inside it", entry)
	}
	for _, ext := range sourceExtensions {
		if strings.HasSuffix(entry, ext) {
			return fail("entry %q has a file extension; write it without one: %q", entry, strings.TrimSuffix(entry, ext))
		}
	}

	if a.Timeout != 0 && (a.Timeout < 3 || a.Timeout > 900) {
		return fail("timeout %d is out of range: 3–900 seconds", a.Timeout)
	}
	if perf := a.Performance; perf != nil {
		if perf.MaxConcurrency != 0 && (perf.MaxConcurrency < 1 || perf.MaxConcurrency > 128) {
			return fail("performance.maxConcurrency %d is out of range: 1–128", perf.MaxConcurrency)
		}
		if perf.MaxEnvironments != 0 && perf.MaxEnvironments < 2 {
			return fail("performance.maxEnvironments must be at least 2, got %d", perf.MaxEnvironments)
		}
		if r := perf.RateLimit; r != 0 && !validRateLimit(r) {
			return fail("performance.rateLimit %d isn't allowed: use 100–1000 in steps of 100, or 2000–10000 in steps of 1000", r)
		}
	}
	switch a.Format {
	case "", "esm", "cjs":
	default:
		return fail("format %q: must be \"esm\" or \"cjs\"", a.Format)
	}
	if a.LogRetention != "" {
		if _, ok := retentionPresets[a.LogRetention]; !ok {
			return fail("logRetention %q: use one of 7d, 30d, 90d, 1y, 3y, 6y, 7y", a.LogRetention)
		}
	}
	for k := range a.Environment {
		if strings.HasPrefix(k, "AWS_") {
			return fail("environment variable %q: names starting with AWS_ are reserved by Lambda", k)
		}
	}
	for _, f := range a.Files {
		clean := path.Clean(filepath.ToSlash(f))
		if filepath.IsAbs(f) || clean == ".." || strings.HasPrefix(clean, "../") {
			return fail("files: %q must be relative to the project root, and inside it", f)
		}
	}
	return nil
}

func validRateLimit(r int) bool {
	switch {
	case r >= 100 && r <= 1000:
		return r%100 == 0
	case r >= 2000 && r <= 10000:
		return r%1000 == 0
	}
	return false
}

func timeoutOf(a WebFunctionArgs) int {
	if a.Timeout == 0 {
		return defaultTimeout
	}
	return a.Timeout
}

func retentionDays(preset string) int {
	if preset == "" {
		preset = defaultLogRetention
	}
	return retentionPresets[preset]
}

func boolOr(b *bool, def bool) bool {
	if b == nil {
		return def
	}
	return *b
}
