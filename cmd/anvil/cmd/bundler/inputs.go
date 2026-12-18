package bundler

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Input-keyed build cache for WebFunction (contributing/design/web-function/design.md, D4f).
//
// The cache records every file the last build read (esbuild's metafile
// inputs), the lockfile, the files copied by `files` globs, and the build
// settings. A build is reused when none of them changed. Each file is
// checked by size and mtime first, and hashed only when those differ, so an
// unchanged project costs a stat per input.

// CachedInput is one file the build depends on.
type CachedInput struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"modTime"` // UnixNano
	SHA256  string `json:"sha256"`
}

// InputCache is what's stored between builds.
type InputCache struct {
	// Settings fingerprints the build settings and the `files` globs.
	Settings string        `json:"settings"`
	Inputs   []CachedInput `json:"inputs"`
	// BootChecked is true when the boot check passed for this build (D8).
	BootChecked bool `json:"bootChecked"`
}

// InputCachePath is where a function's input cache lives.
func InputCachePath(functionName string) string {
	return filepath.Join(buildDir, functionName+".inputs.json")
}

// ReadInputCache returns the stored cache, or nil.
func ReadInputCache(functionName string) *InputCache {
	data, err := os.ReadFile(InputCachePath(functionName))
	if err != nil {
		return nil
	}
	var c InputCache
	if json.Unmarshal(data, &c) != nil {
		return nil
	}
	return &c
}

// WriteInputCache stores c.
func WriteInputCache(functionName string, c *InputCache) error {
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(InputCachePath(functionName), data, 0o644)
}

// SettingsFingerprint hashes the values that change the build output.
func SettingsFingerprint(values ...interface{}) string {
	data, _ := json.Marshal(values)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Fresh reports whether the cached build is still valid for settings and the
// current file set (the `files` glob matches, which can grow or shrink).
// Unchanged files are confirmed by size and mtime; changed ones by content.
func (c *InputCache) Fresh(settings string, files []string) bool {
	if c == nil || c.Settings != settings {
		return false
	}

	// A file added to or removed from the globs changes the zip.
	cachedFiles := map[string]bool{}
	for _, in := range c.Inputs {
		cachedFiles[in.Path] = true
	}
	for _, f := range files {
		if !cachedFiles[f] {
			return false
		}
	}

	for _, in := range c.Inputs {
		info, err := os.Stat(in.Path)
		if err != nil || info.IsDir() {
			return false
		}
		if info.Size() == in.Size && info.ModTime().UnixNano() == in.ModTime {
			continue
		}
		sum, err := hashFile(in.Path)
		if err != nil || sum != in.SHA256 {
			return false
		}
	}
	return true
}

// RecordInputs builds the cache entries for paths (deduplicated, sorted).
func RecordInputs(paths []string) ([]CachedInput, error) {
	seen := map[string]bool{}
	var out []CachedInput
	for _, p := range paths {
		if seen[p] {
			continue
		}
		seen[p] = true
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		sum, err := hashFile(p)
		if err != nil {
			return nil, err
		}
		out = append(out, CachedInput{Path: p, Size: info.Size(), ModTime: info.ModTime().UnixNano(), SHA256: sum})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func hashFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// lockfiles are checked in this order when looking for the project's lockfile.
var lockfiles = []string{"package-lock.json", "pnpm-lock.yaml", "yarn.lock", "bun.lock", "bun.lockb"}

// FindLockfile returns the nearest lockfile at or above dir, stopping at
// root (inclusive). Empty when there is none.
func FindLockfile(dir, root string) string {
	dir, _ = filepath.Abs(dir)
	root, _ = filepath.Abs(root)
	for {
		for _, name := range lockfiles {
			p := filepath.Join(dir, name)
			if info, err := os.Stat(p); err == nil && !info.IsDir() {
				if rel, err := filepath.Rel(root, p); err == nil {
					return rel
				}
				return p
			}
		}
		if dir == root || !strings.HasPrefix(dir, root) {
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// ExpandGlobs returns the files under root matching patterns (relative,
// "/"-separated, "**" matching any number of directories), sorted and
// relative to root. A pattern matching nothing is an error, so a typo
// doesn't silently ship without the file.
func ExpandGlobs(root string, patterns []string) ([]string, error) {
	found := map[string]bool{}
	for _, pattern := range patterns {
		pattern = path.Clean(filepath.ToSlash(pattern))
		if strings.HasPrefix(pattern, "../") || pattern == ".." || path.IsAbs(pattern) {
			return nil, fmt.Errorf("files: %q must stay inside the project root", pattern)
		}
		segments := strings.Split(pattern, "/")

		// Walk only from the pattern's literal prefix.
		base := []string{}
		for _, s := range segments {
			if strings.ContainsAny(s, "*?[") {
				break
			}
			base = append(base, s)
		}
		start := filepath.Join(root, filepath.FromSlash(strings.Join(base, "/")))

		matched := 0
		err := filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			if d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if matchSegments(segments, strings.Split(rel, "/")) {
				found[rel] = true
				matched++
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("files: %q: %w", pattern, err)
		}
		if matched == 0 {
			return nil, fmt.Errorf("files: %q matches no files", pattern)
		}
	}

	out := make([]string, 0, len(found))
	for f := range found {
		out = append(out, f)
	}
	sort.Strings(out)
	return out, nil
}

// matchSegments matches a path against a pattern segment by segment; "**"
// matches zero or more segments.
func matchSegments(pattern, name []string) bool {
	if len(pattern) == 0 {
		return len(name) == 0
	}
	if pattern[0] == "**" {
		for i := 0; i <= len(name); i++ {
			if matchSegments(pattern[1:], name[i:]) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 {
		return false
	}
	ok, err := path.Match(pattern[0], name[0])
	if err != nil || !ok {
		return false
	}
	return matchSegments(pattern[1:], name[1:])
}
