package awssite

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// SanitiseResourceName converts a file path or arbitrary string into a valid
// Pulumi resource name segment (lowercase, hyphens only, no consecutive hyphens).
func SanitiseResourceName(s string) string {
	result := strings.NewReplacer("/", "-", ".", "-", " ", "-", "_", "-").Replace(s)
	for strings.Contains(result, "--") {
		result = strings.ReplaceAll(result, "--", "-")
	}
	return strings.Trim(result, "-")
}

// CopyDir recursively copies src into dst, preserving file modes.
func CopyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		relPath, _ := filepath.Rel(src, path)
		destPath := filepath.Join(dst, relPath)
		if info.IsDir() {
			return os.MkdirAll(destPath, info.Mode())
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(destPath, data, info.Mode())
	})
}

// ExtractZoneName returns the apex domain with a trailing dot, suitable for
// Route53 hosted zone lookups (e.g. "sub.example.com" → "example.com.").
func ExtractZoneName(domain string) string {
	parts := strings.Split(domain, ".")
	if len(parts) >= 2 {
		return strings.Join(parts[len(parts)-2:], ".") + "."
	}
	return domain + "."
}

// CoerceToStringOutput converts an interface{} into a pulumi.Input suitable
// for use in a Lambda environment variable map.
// Handles: string, pulumi.StringOutput, pulumi.StringInput, pulumi.Output.
func CoerceToStringOutput(v interface{}) pulumi.Input {
	switch val := v.(type) {
	case string:
		return pulumi.String(val)
	case pulumi.StringOutput:
		return val
	case pulumi.StringInput:
		return val
	case pulumi.Output:
		return val.ApplyT(func(raw interface{}) string {
			return fmt.Sprintf("%v", raw)
		}).(pulumi.StringOutput)
	default:
		return pulumi.Sprintf("%v", val)
	}
}

// usEast1 is the region CloudFront requires for ACM certificates and
// Lambda@Edge. Resources set it per resource (pulumi-aws v7 "region") rather
// than through a separate provider, so they keep the app provider's default
// tags and credentials.
const usEast1 = "us-east-1"
