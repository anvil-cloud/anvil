package ecrrepository

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anvil-cloud/anvil/provider/internal/hatch"
	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ecr"
	p "github.com/pulumi/pulumi-go-provider"
	"github.com/pulumi/pulumi-go-provider/infer"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	c "github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
)

// untaggedExpiryDays is how long an untagged image is kept. Untagged images
// are left behind when a mutable tag moves or a multi-arch build replaces
// its parts; nothing can be deployed from them by tag.
const untaggedExpiryDays = 14

// EcrRepositoryArgs defines the inputs for an Anvil-managed ECR repository.
type EcrRepositoryArgs struct {
	// MutableTags lets a tag be pushed again to point at a different image.
	// Default: false (IMMUTABLE), so a deployed tag always means the same image.
	MutableTags bool `pulumi:"mutableTags,optional"`

	// ScanOnPush runs ECR basic vulnerability scanning on every push.
	// Default: true. Basic scanning has no charge.
	ScanOnPush *bool `pulumi:"scanOnPush,optional"`

	// KmsKeyArn encrypts images with this customer managed KMS key instead of
	// the default AES256 (S3-managed keys). Incurs KMS key and API cost.
	// Changing it replaces the repository.
	KmsKeyArn pulumi.StringInput `pulumi:"kmsKeyArn,optional"`

	// KeepImages expires tagged images beyond the most recent N pushed.
	// Default: unset, so tagged images are never expired: an image that is
	// still deployed can't disappear. Untagged images always expire after
	// 14 days.
	KeepImages int `pulumi:"keepImages,optional"`

	// ForceDelete deletes the repository even if it still holds images.
	// Default: false, so a destroy fails rather than silently deleting images.
	ForceDelete bool `pulumi:"forceDelete,optional"`

	Hatch map[string]map[string]interface{} `pulumi:"hatch,optional"`
}

// EcrRepository is the Anvil-managed ECR repository component resource.
type EcrRepository struct {
	pulumi.ResourceState

	// Arn is the ARN of the repository.
	Arn pulumi.StringOutput `pulumi:"arn"`

	// RepositoryName is the physical name of the repository.
	RepositoryName pulumi.StringOutput `pulumi:"repositoryName"`

	// RepositoryUrl is the URL to tag and push images to,
	// e.g. 123456789012.dkr.ecr.us-east-1.amazonaws.com/name.
	RepositoryUrl pulumi.StringOutput `pulumi:"repositoryUrl"`

	// RegistryId is the account ID of the registry holding the repository.
	RegistryId pulumi.StringOutput `pulumi:"registryId"`

	name string
}

func (r *EcrRepository) Name() string {
	return r.name
}

func (r *EcrRepository) Annotate(a infer.Annotator) {
	a.SetToken("aws", "EcrRepository")
	a.Describe(&r, "An Anvil-managed ECR repository. Immutable tags, scan on push, encryption at rest and expiry of untagged images after 14 days are on by default at no extra cost.")
}

// repositoryConfig is the resolved, validated configuration.
type repositoryConfig struct {
	mutableTags bool
	scanOnPush  bool
	keepImages  int
	forceDelete bool
}

func resolveConfig(name string, args EcrRepositoryArgs) (repositoryConfig, error) {
	cfg := repositoryConfig{
		mutableTags: args.MutableTags,
		scanOnPush:  args.ScanOnPush == nil || *args.ScanOnPush,
		keepImages:  args.KeepImages,
		forceDelete: args.ForceDelete,
	}
	if args.KeepImages < 0 {
		return cfg, fmt.Errorf("ecr repository %q: keepImages must be at least 1, got %d", name, args.KeepImages)
	}
	return cfg, nil
}

// physicalName builds the repository name. ECR names must be lowercase.
func physicalName(stage, name, stageId string) string {
	return strings.ToLower(provider.PhysicalName(stage, name, "repository", stageId))
}

// repositoryProps are the inputs for the aws:ecr/repository:Repository.
func repositoryProps(physical string, cfg repositoryConfig, kmsKeyArn pulumi.StringInput) pulumi.Map {
	mutability := "IMMUTABLE"
	if cfg.mutableTags {
		mutability = "MUTABLE"
	}

	encryption := pulumi.Map{"encryptionType": pulumi.String("AES256")}
	if kmsKeyArn != nil {
		encryption = pulumi.Map{
			"encryptionType": pulumi.String("KMS"),
			"kmsKey":         kmsKeyArn,
		}
	}

	return pulumi.Map{
		"name":               pulumi.String(physical),
		"imageTagMutability": pulumi.String(mutability),
		"imageScanningConfiguration": pulumi.Map{
			"scanOnPush": pulumi.Bool(cfg.scanOnPush),
		},
		"encryptionConfigurations": pulumi.Array{encryption},
		"forceDelete":              pulumi.Bool(cfg.forceDelete),
		"tags": pulumi.StringMap{
			"ManagedBy": pulumi.String("anvil"),
		},
	}
}

// lifecycleRule is one rule of an ECR lifecycle policy.
type lifecycleRule struct {
	RulePriority int                    `json:"rulePriority"`
	Description  string                 `json:"description"`
	Selection    map[string]interface{} `json:"selection"`
	Action       map[string]string      `json:"action"`
}

// lifecyclePolicy expires untagged images after untaggedExpiryDays and, when
// keepImages is set, tagged images beyond the most recent keepImages.
func lifecyclePolicy(keepImages int) (string, error) {
	rules := []lifecycleRule{{
		RulePriority: 1,
		Description:  fmt.Sprintf("Expire untagged images after %d days", untaggedExpiryDays),
		Selection: map[string]interface{}{
			"tagStatus":   "untagged",
			"countType":   "sinceImagePushed",
			"countUnit":   "days",
			"countNumber": untaggedExpiryDays,
		},
		Action: map[string]string{"type": "expire"},
	}}
	if keepImages > 0 {
		rules = append(rules, lifecycleRule{
			RulePriority: 2,
			Description:  fmt.Sprintf("Keep the last %d tagged images", keepImages),
			Selection: map[string]interface{}{
				"tagStatus":      "tagged",
				"tagPatternList": []string{"*"},
				"countType":      "imageCountMoreThan",
				"countNumber":    keepImages,
			},
			Action: map[string]string{"type": "expire"},
		})
	}
	b, err := json.Marshal(map[string]interface{}{"rules": rules})
	if err != nil {
		return "", fmt.Errorf("failed to marshal lifecycle policy: %w", err)
	}
	return string(b), nil
}

func NewEcrRepository(ctx *pulumi.Context, name string, args EcrRepositoryArgs, opts ...pulumi.ResourceOption) (*EcrRepository, error) {
	cfg, err := resolveConfig(name, args)
	if err != nil {
		return nil, err
	}

	r := &EcrRepository{name: name}

	provider.NewContext(ctx)

	conf := c.New(ctx, "anvil")
	stage := conf.Require("stage")
	stageId := conf.Require("stageId")

	opts = provider.WithDefault(opts, true)

	if err := ctx.RegisterComponentResource(p.GetTypeToken(ctx), name, r, opts...); err != nil {
		return nil, err
	}

	// ── 1. Repository ──────────────────────────────────
	props := hatch.Merge(args.Hatch["ecrRepository"], repositoryProps(physicalName(stage, name, stageId), cfg, args.KmsKeyArn))
	repo := &ecr.Repository{}
	if err := ctx.RegisterResource("aws:ecr/repository:Repository", name, props, repo, pulumi.Parent(r)); err != nil {
		return nil, fmt.Errorf("failed to create ecr repository %q: %w", name, err)
	}

	// ── 2. Lifecycle policy ────────────────────────────
	policy, err := lifecyclePolicy(cfg.keepImages)
	if err != nil {
		return nil, err
	}
	if _, err := ecr.NewLifecyclePolicy(ctx, name+"-lifecycle", &ecr.LifecyclePolicyArgs{
		Repository: repo.Name,
		Policy:     pulumi.String(policy),
	}, pulumi.Parent(r)); err != nil {
		return nil, fmt.Errorf("failed to create lifecycle policy for ecr repository %q: %w", name, err)
	}

	// ── 3. Wire outputs ────────────────────────────────
	r.Arn = repo.Arn
	r.RepositoryName = repo.Name
	r.RepositoryUrl = repo.RepositoryUrl
	r.RegistryId = repo.RegistryId

	ctx.RegisterResourceOutputs(r, pulumi.Map{
		"arn":            repo.Arn,
		"repositoryName": repo.Name,
		"repositoryUrl":  repo.RepositoryUrl,
		"registryId":     repo.RegistryId,
	})

	return r, nil
}
