package ec2instance

import (
	"fmt"
	"math"
	"strconv"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/autoscaling"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Ec2InstanceDeploymentArgs is how a scaled instance rolls out a change
// (new image, instance type, userData): an instance refresh. The defaults
// never drop below full capacity: new boxes start before old ones stop.
type Ec2InstanceDeploymentArgs struct {
	// MinHealthy is the share of capacity (%) kept in service during a
	// rollout. Default: 100.
	MinHealthy *int `pulumi:"minHealthy,optional"`

	// MaxHealthy is how far capacity (%) may go above the desired size while
	// new boxes start, 100–200. Default: 200. Above 100, the group may briefly
	// run more than scaling.max boxes.
	MaxHealthy *int `pulumi:"maxHealthy,optional"`

	// Warmup is how many seconds a new box gets before it counts as healthy
	// and its metrics count toward scaling. Default: 300.
	Warmup *int `pulumi:"warmup,optional"`

	// Checkpoints pause the rollout after these percentages are replaced,
	// e.g. [20, 50, 100].
	Checkpoints []int `pulumi:"checkpoints,optional"`

	// CheckpointWait is how many seconds to pause at each checkpoint.
	// Default: 3600 when checkpoints are set.
	CheckpointWait int `pulumi:"checkpointWait,optional"`

	// Rollback returns to the previous launch template if the rollout fails.
	// Default: true.
	Rollback *bool `pulumi:"rollback,optional"`
}

type deployment struct {
	MinHealthy, MaxHealthy, Warmup int
	Checkpoints                    []int
	CheckpointWait                 int
	Rollback                       bool
}

func resolveDeployment(d *Ec2InstanceDeploymentArgs) deployment {
	out := deployment{MinHealthy: 100, MaxHealthy: 200, Warmup: 300, Rollback: true}
	if d == nil {
		return out
	}
	if d.MinHealthy != nil {
		out.MinHealthy = *d.MinHealthy
	}
	if d.MaxHealthy != nil {
		out.MaxHealthy = *d.MaxHealthy
	}
	if d.Warmup != nil {
		out.Warmup = *d.Warmup
	}
	if d.Rollback != nil {
		out.Rollback = *d.Rollback
	}
	out.Checkpoints = d.Checkpoints
	out.CheckpointWait = d.CheckpointWait
	if len(out.Checkpoints) > 0 && out.CheckpointWait == 0 {
		out.CheckpointWait = 3600
	}
	return out
}

func validateDeployment(name string, args Ec2InstanceArgs) error {
	if args.Deployment == nil {
		return nil
	}
	if args.Scaling == nil {
		return fmt.Errorf("ec2 instance %q: deployment only applies with scaling; a single instance is replaced in place", name)
	}
	d := resolveDeployment(args.Deployment)
	if d.MinHealthy < 0 || d.MinHealthy > 100 {
		return fmt.Errorf("ec2 instance %q: deployment.minHealthy must be 0–100, got %d", name, d.MinHealthy)
	}
	if d.MaxHealthy < 100 || d.MaxHealthy > 200 {
		return fmt.Errorf("ec2 instance %q: deployment.maxHealthy must be 100–200, got %d", name, d.MaxHealthy)
	}
	if d.MaxHealthy-d.MinHealthy > 100 {
		return fmt.Errorf("ec2 instance %q: deployment.maxHealthy − minHealthy can be at most 100, got %d − %d", name, d.MaxHealthy, d.MinHealthy)
	}
	if d.MinHealthy == 100 && d.MaxHealthy == 100 {
		return fmt.Errorf("ec2 instance %q: deployment.minHealthy and maxHealthy are both 100, so no box can be replaced. Raise maxHealthy or lower minHealthy", name)
	}
	if d.Warmup < 0 {
		return fmt.Errorf("ec2 instance %q: deployment.warmup must be positive, got %d", name, d.Warmup)
	}
	prev := 0
	for _, c := range d.Checkpoints {
		if c <= prev || c > 100 {
			return fmt.Errorf("ec2 instance %q: deployment.checkpoints must go up, each 1–100, got %v", name, d.Checkpoints)
		}
		prev = c
	}
	if d.CheckpointWait < 0 {
		return fmt.Errorf("ec2 instance %q: deployment.checkpointWait must be positive", name)
	}
	if d.CheckpointWait > 0 && len(d.Checkpoints) == 0 {
		return fmt.Errorf("ec2 instance %q: deployment.checkpointWait needs checkpoints", name)
	}
	return nil
}

// instanceRefresh rolls boxes when the launch template changes. Matching
// boxes are skipped, so a rollout only replaces what changed.
func instanceRefresh(d deployment) *autoscaling.GroupInstanceRefreshArgs {
	prefs := &autoscaling.GroupInstanceRefreshPreferencesArgs{
		MinHealthyPercentage: pulumi.Int(d.MinHealthy),
		MaxHealthyPercentage: pulumi.Int(d.MaxHealthy),
		InstanceWarmup:       pulumi.String(strconv.Itoa(d.Warmup)),
		SkipMatching:         pulumi.Bool(true),
		AutoRollback:         pulumi.Bool(d.Rollback),
	}
	if len(d.Checkpoints) > 0 {
		prefs.CheckpointPercentages = pulumi.ToIntArray(d.Checkpoints)
		prefs.CheckpointDelay = pulumi.String(strconv.Itoa(d.CheckpointWait))
	}
	return &autoscaling.GroupInstanceRefreshArgs{
		Strategy:    pulumi.String("Rolling"),
		Preferences: prefs,
	}
}

// peakBoxes is the most boxes a rollout can run at once.
func peakBoxes(s *Ec2InstanceScalingArgs, d deployment) int {
	if s == nil {
		return 0
	}
	return int(math.Ceil(float64(s.Max) * float64(d.MaxHealthy) / 100))
}

// warnDeployment notes what the rollout defaults mean for this group.
func warnDeployment(ctx *pulumi.Context, name string, args Ec2InstanceArgs, typeInfo *instanceTypeInfo, parent pulumi.Resource) {
	if args.Scaling == nil {
		return
	}
	d := resolveDeployment(args.Deployment)
	warnVcpuQuota(ctx, name, peakBoxes(args.Scaling, d), typeInfo, parent)
	info(ctx, parent, fmt.Sprintf("%s: no load balancer, so health is the box's EC2 status only: a box whose app has crashed still counts as healthy.", name))
}
