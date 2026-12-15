package ecrrepository

import (
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func TestResolveConfig(t *testing.T) {
	off := false
	tests := []struct {
		name    string
		args    EcrRepositoryArgs
		want    repositoryConfig
		wantErr string
	}{
		{"defaults", EcrRepositoryArgs{}, repositoryConfig{false, true, 0, false}, ""},
		{"opt outs", EcrRepositoryArgs{MutableTags: true, ScanOnPush: &off, KeepImages: 3, ForceDelete: true}, repositoryConfig{true, false, 3, true}, ""},
		{"negative keep", EcrRepositoryArgs{KeepImages: -1}, repositoryConfig{}, "keepImages must be at least 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveConfig("app", tt.args)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("config = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// Immutable tags, scan on push, AES256 unless a KMS key is given, no force delete.
func TestRepositoryPropsSecureDefaults(t *testing.T) {
	cfg, _ := resolveConfig("app", EcrRepositoryArgs{})
	props := repositoryProps("dev-app-repository-abc", cfg, nil)

	if props["imageTagMutability"] != pulumi.String("IMMUTABLE") {
		t.Errorf("imageTagMutability = %v, want IMMUTABLE", props["imageTagMutability"])
	}
	if scan := props["imageScanningConfiguration"].(pulumi.Map)["scanOnPush"]; scan != pulumi.Bool(true) {
		t.Errorf("scanOnPush = %v, want true", scan)
	}
	if props["forceDelete"] != pulumi.Bool(false) {
		t.Errorf("forceDelete = %v, want false", props["forceDelete"])
	}
	enc := props["encryptionConfigurations"].(pulumi.Array)[0].(pulumi.Map)
	if enc["encryptionType"] != pulumi.String("AES256") {
		t.Errorf("encryptionType = %v, want AES256", enc["encryptionType"])
	}

	key := pulumi.String("arn:aws:kms:us-east-1:123456789012:key/abc")
	kms := repositoryProps("n", cfg, key)["encryptionConfigurations"].(pulumi.Array)[0].(pulumi.Map)
	if kms["encryptionType"] != pulumi.String("KMS") || kms["kmsKey"] != key {
		t.Errorf("encryption = %v, want KMS with the given key", kms)
	}
}

// By default only untagged images expire, so a tagged image that is still
// deployed is never deleted. keepImages adds count-based expiry of tagged images.
func TestLifecyclePolicy(t *testing.T) {
	tests := []struct {
		name       string
		keepImages int
		want       string
	}{
		{"default expires untagged only", 0, `{"rules":[{"rulePriority":1,"description":"Expire untagged images after 14 days","selection":{"countNumber":14,"countType":"sinceImagePushed","countUnit":"days","tagStatus":"untagged"},"action":{"type":"expire"}}]}`},
		{"keepImages expires old tagged images", 5, `{"rules":[{"rulePriority":1,"description":"Expire untagged images after 14 days","selection":{"countNumber":14,"countType":"sinceImagePushed","countUnit":"days","tagStatus":"untagged"},"action":{"type":"expire"}},{"rulePriority":2,"description":"Keep the last 5 tagged images","selection":{"countNumber":5,"countType":"imageCountMoreThan","tagPatternList":["*"],"tagStatus":"tagged"},"action":{"type":"expire"}}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := lifecyclePolicy(tt.keepImages)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("policy = %s\nwant     %s", got, tt.want)
			}
		})
	}
}

func TestPhysicalNameIsLowercase(t *testing.T) {
	if got := physicalName("Dev", "MyApp", "abc"); got != "dev-myapp-repository-abc" {
		t.Errorf("name = %q", got)
	}
}
