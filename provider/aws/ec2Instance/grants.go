package ec2instance

import (
	"fmt"

	aws "github.com/anvil-cloud/anvil/provider/aws"
	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// GrantStartStop grants the target permission to start and stop this
// instance, and nothing else: no ec2:DescribeInstances, which AWS only
// grants on "*" (every instance in the account). Use it for whatever stops
// and starts the instance, e.g. a dev box outside working hours. A scaled
// instance is started and stopped with scaling.schedules instead.
//
// Usage:
//
//	instance.GrantStartStop(ctx, workerRole)
func (i *Ec2Instance) GrantStartStop(ctx *pulumi.Context, target provider.GrantTarget, opts ...provider.GrantOptions) error {
	if i.scaled {
		return fmt.Errorf("ec2 instance %q: grantStartStop doesn't apply with scaling: stopping a box makes the group replace it. Use scaling.schedules", i.name)
	}
	o := provider.MergeGrantOptions(opts)
	name := fmt.Sprintf("%s-%s-startstop", i.name, target.Name())
	return aws.CreateGrant(ctx, i, name, target, []string{
		"ec2:StartInstances",
		"ec2:StopInstances",
	}, []pulumi.StringInput{i.Arn}, o)
}
