package ecrrepository

import (
	"fmt"

	aws "github.com/anvil-cloud/anvil/provider/aws"
	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// pullActions read images from this repository.
var pullActions = []string{
	"ecr:BatchCheckLayerAvailability",
	"ecr:BatchGetImage",
	"ecr:GetDownloadUrlForLayer",
}

// pushActions upload images to this repository. BatchGetImage is included
// because docker and buildx read the manifest back during a push.
var pushActions = []string{
	"ecr:BatchCheckLayerAvailability",
	"ecr:BatchGetImage",
	"ecr:CompleteLayerUpload",
	"ecr:InitiateLayerUpload",
	"ecr:PutImage",
	"ecr:UploadLayerPart",
}

// GrantPull grants the target permission to pull images from this repository.
//
// Usage:
//
//	repo.GrantPull(ctx, instance)
func (r *EcrRepository) GrantPull(ctx *pulumi.Context, target provider.GrantTarget, opts ...provider.GrantOptions) error {
	return r.grant(ctx, target, "pull", pullActions, provider.MergeGrantOptions(opts))
}

// GrantPush grants the target permission to push images to this repository.
//
// Usage:
//
//	repo.GrantPush(ctx, ciRole)
func (r *EcrRepository) GrantPush(ctx *pulumi.Context, target provider.GrantTarget, opts ...provider.GrantOptions) error {
	return r.grant(ctx, target, "push", pushActions, provider.MergeGrantOptions(opts))
}

func (r *EcrRepository) grant(ctx *pulumi.Context, target provider.GrantTarget, suffix string, actions []string, o provider.GrantOptions) error {
	name := fmt.Sprintf("%s-%s-%s", r.name, target.Name(), suffix)
	if err := aws.CreateGrant(ctx, r, name, target, actions, []pulumi.StringInput{r.Arn}, o); err != nil {
		return err
	}
	// ecr:GetAuthorizationToken has no resource type: AWS only accepts "*"
	// for it. The token it returns is useless on its own; what the caller can
	// pull or push is still limited to the repository ARN above.
	return aws.CreateGrant(ctx, r, name+"-unscoped", target, []string{
		"ecr:GetAuthorizationToken",
	}, []pulumi.StringInput{pulumi.String("*")}, o)
}
