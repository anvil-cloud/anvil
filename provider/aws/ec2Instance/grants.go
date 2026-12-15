package ec2instance

import (
	"fmt"

	aws "github.com/anvil-cloud/anvil/provider/aws"
	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// GrantStartStop grants the target permission to start and stop this
// instance, and to read instance state. Use it for whatever starts and stops
// the instance on a schedule or on demand, e.g. stopping dev or standby
// instances outside working hours.
//
// Usage:
//
//	instance.GrantStartStop(ctx, workerRole)
func (i *Ec2Instance) GrantStartStop(ctx *pulumi.Context, target provider.GrantTarget, opts ...provider.GrantOptions) error {
	o := provider.MergeGrantOptions(opts)
	name := fmt.Sprintf("%s-%s-startstop", i.name, target.Name())
	if err := aws.CreateGrant(ctx, i, name, target, []string{
		"ec2:StartInstances",
		"ec2:StopInstances",
	}, []pulumi.StringInput{i.Arn}, o); err != nil {
		return err
	}
	// ec2:DescribeInstances does not support resource-level permissions: AWS
	// only accepts "*" for it. It is read-only, and the caller needs it to see
	// whether the instance is running and what its IP is.
	return aws.CreateGrant(ctx, i, name+"-unscoped", target, []string{
		"ec2:DescribeInstances",
	}, []pulumi.StringInput{pulumi.String("*")}, o)
}
