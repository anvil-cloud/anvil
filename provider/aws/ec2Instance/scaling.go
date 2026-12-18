package ec2instance

import (
	"encoding/base64"
	"fmt"
	"strconv"

	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/autoscaling"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ec2"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Ec2InstanceScalingSchedulesArgs starts and stops the whole group on a
// schedule. Stopping sets the group to zero boxes (they're terminated, not
// stopped); starting brings it back to min.
type Ec2InstanceScalingSchedulesArgs struct {
	Start Ec2InstanceScheduleArgs `pulumi:"start"`
	Stop  Ec2InstanceScheduleArgs `pulumi:"stop"`
}

// Ec2InstanceDrainArgs gives boxes time to finish work before they're
// terminated (scale in, instance refresh, Spot rebalancing).
type Ec2InstanceDrainArgs struct {
	// Timeout is how long, in seconds, a terminating box waits (30–7,200).
	// The box can finish sooner with autoscaling:CompleteLifecycleAction,
	// which its role is allowed on its own group.
	Timeout int `pulumi:"timeout"`
}

// Ec2InstanceScalingArgs runs the instance as an Auto Scaling group of
// identical, replaceable boxes across every private subnet.
type Ec2InstanceScalingArgs struct {
	// Min is the fewest boxes running.
	Min int `pulumi:"min"`

	// Max is the most boxes running.
	Max int `pulumi:"max"`

	// CpuTarget keeps average CPU near this percentage by adding and removing
	// boxes. Omit to keep the group at min.
	CpuTarget float64 `pulumi:"cpuTarget,optional"`

	// Schedules start and stop the group on a schedule.
	Schedules *Ec2InstanceScalingSchedulesArgs `pulumi:"schedules,optional"`

	// FallbackTypes are used, in order, when instanceType has no capacity.
	// Same architecture as instanceType.
	FallbackTypes []string `pulumi:"fallbackTypes,optional"`

	// Drain gives terminating boxes time to finish work.
	Drain *Ec2InstanceDrainArgs `pulumi:"drain,optional"`

	// MaxLifetime replaces every box at least this often, in days (1–365),
	// so long-running boxes pick up new images.
	MaxLifetime int `pulumi:"maxLifetime,optional"`
}

const (
	maxDrainSeconds   = 7200
	minDrainSeconds   = 30
	maxLifetimeDays   = 365
	defaultRootDevice = "/dev/xvda"
	drainHookName     = "anvil-drain"
	maxFallbackTypes  = 19 // the group allows 20 types in all
)

func validateScaling(name string, args Ec2InstanceArgs) error {
	s := args.Scaling
	if s == nil {
		return nil
	}
	if s.Min < 0 || s.Max < 1 {
		return fmt.Errorf("ec2 instance %q: scaling needs min ≥ 0 and max ≥ 1, got min %d, max %d", name, s.Min, s.Max)
	}
	if s.Min > s.Max {
		return fmt.Errorf("ec2 instance %q: scaling.min (%d) is more than scaling.max (%d)", name, s.Min, s.Max)
	}
	if s.CpuTarget != 0 && (s.CpuTarget < 1 || s.CpuTarget > 100) {
		return fmt.Errorf("ec2 instance %q: scaling.cpuTarget must be 1–100, got %v", name, s.CpuTarget)
	}
	if sch := s.Schedules; sch != nil {
		if err := validateSchedule(name, "scaling.schedules.start", sch.Start); err != nil {
			return err
		}
		if err := validateSchedule(name, "scaling.schedules.stop", sch.Stop); err != nil {
			return err
		}
	}
	if len(s.FallbackTypes) > maxFallbackTypes {
		return fmt.Errorf("ec2 instance %q: scaling.fallbackTypes can list at most %d types", name, maxFallbackTypes)
	}
	seen := map[string]bool{args.InstanceType: true}
	for _, t := range s.FallbackTypes {
		if seen[t] {
			return fmt.Errorf("ec2 instance %q: scaling.fallbackTypes: %s is listed twice (or is instanceType)", name, t)
		}
		seen[t] = true
		if architecture(t) != architecture(args.InstanceType) {
			return fmt.Errorf("ec2 instance %q: scaling.fallbackTypes: %s is %s, but instanceType %s is %s; one image can't run on both",
				name, t, architecture(t), args.InstanceType, architecture(args.InstanceType))
		}
	}
	if d := s.Drain; d != nil && (d.Timeout < minDrainSeconds || d.Timeout > maxDrainSeconds) {
		return fmt.Errorf("ec2 instance %q: scaling.drain.timeout must be %d–%d seconds, got %d", name, minDrainSeconds, maxDrainSeconds, d.Timeout)
	}
	if s.MaxLifetime != 0 && (s.MaxLifetime < 1 || s.MaxLifetime > maxLifetimeDays) {
		return fmt.Errorf("ec2 instance %q: scaling.maxLifetime must be 1–%d days, got %d", name, maxLifetimeDays, s.MaxLifetime)
	}

	// Settings that only make sense for one long-lived box.
	if args.Storage != nil && args.Storage.Data != nil {
		return fmt.Errorf("ec2 instance %q: storage.data can't be used with scaling: a volume attaches to one box. Keep state in a database or S3", name)
	}
	if args.Storage != nil && args.Storage.Backup != nil {
		return fmt.Errorf("ec2 instance %q: storage.backup can't be used with scaling: the boxes are replaceable, so there's nothing to restore", name)
	}
	if args.TerminationProtection {
		return fmt.Errorf("ec2 instance %q: terminationProtection can't be used with scaling: the group terminates boxes to scale in and roll out", name)
	}
	if len(args.Hatch["ec2Instance"]) > 0 {
		return fmt.Errorf("ec2 instance %q: hatch.ec2Instance doesn't apply with scaling: boxes are launched from a launch template", name)
	}
	if args.ImdsV1 != nil {
		return fmt.Errorf("ec2 instance %q: imdsV1 doesn't apply with scaling", name)
	}
	return nil
}

// groupSettings is everything a launch template and group need.
type groupSettings struct {
	physical      string
	instanceType  string
	ami           pulumi.StringInput
	defaultImage  bool
	followLatest  bool
	rootDevice    string
	kmsKeyArn     pulumi.StringInput
	profileArn    pulumi.StringInput
	role          *iam.Role
	sgId          pulumi.StringInput
	subnetIds     pulumi.StringArrayInput
	instanceTypes []string // instanceType first, then fallbacks
}

// Group is the launch template and Auto Scaling group behind a scaled
// instance (or an AutoScalingGroup component).
type Group struct {
	LaunchTemplate *ec2.LaunchTemplate
	Group          *autoscaling.Group
}

// createGroup builds the launch template (mirroring every instance default)
// and the group, its scaling policy, schedules and drain hook.
func createGroup(ctx *pulumi.Context, name string, args Ec2InstanceArgs, g groupSettings, deps []pulumi.Resource, parent pulumi.Resource) (*Group, error) {
	s := args.Scaling
	dep := resolveDeployment(args.Deployment)
	tags := pulumi.StringMap{"Name": pulumi.String(g.physical), "ManagedBy": pulumi.String("anvil")}

	ltOpts := []pulumi.ResourceOption{pulumi.Parent(parent), pulumi.DependsOn(deps)}
	if g.defaultImage && !g.followLatest {
		// Like a single instance: a new AL2023 release doesn't roll the group
		// (patching: replace or maxLifetime does).
		ltOpts = append(ltOpts, pulumi.IgnoreChanges([]string{"imageId"}))
	}
	lt, err := ec2.NewLaunchTemplate(ctx, name+"-template", launchTemplateArgs(args, g, tags), ltOpts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create launch template for %q: %w", name, err)
	}

	groupArgs := &autoscaling.GroupArgs{
		Name:                   pulumi.String(g.physical),
		MinSize:                pulumi.Int(s.Min),
		MaxSize:                pulumi.Int(s.Max),
		VpcZoneIdentifiers:     g.subnetIds,
		HealthCheckType:        pulumi.String("EC2"),
		HealthCheckGracePeriod: pulumi.Int(dep.Warmup),
		DefaultInstanceWarmup:  pulumi.Int(dep.Warmup),
		CapacityRebalance:      pulumi.Bool(spotEnabled(args)),
		InstanceRefresh:        instanceRefresh(dep),
		InstanceMaintenancePolicy: &autoscaling.GroupInstanceMaintenancePolicyArgs{
			MinHealthyPercentage: pulumi.Int(dep.MinHealthy),
			MaxHealthyPercentage: pulumi.Int(dep.MaxHealthy),
		},
		Tags: autoscaling.GroupTagArray{
			&autoscaling.GroupTagArgs{Key: pulumi.String("ManagedBy"), Value: pulumi.String("anvil"), PropagateAtLaunch: pulumi.Bool(false)},
		},
	}
	if s.MaxLifetime > 0 {
		groupArgs.MaxInstanceLifetime = pulumi.Int(s.MaxLifetime * 86400)
	}
	if d := s.Drain; d != nil {
		groupArgs.InitialLifecycleHooks = autoscaling.GroupInitialLifecycleHookArray{&autoscaling.GroupInitialLifecycleHookArgs{
			Name:                pulumi.String(drainHookName),
			LifecycleTransition: pulumi.String("autoscaling:EC2_INSTANCE_TERMINATING"),
			HeartbeatTimeout:    pulumi.Int(d.Timeout),
			DefaultResult:       pulumi.String("CONTINUE"),
		}}
	}
	version := lt.LatestVersion.ApplyT(func(v int) string { return strconv.Itoa(v) }).(pulumi.StringOutput)
	if len(g.instanceTypes) > 1 || spotEnabled(args) {
		groupArgs.MixedInstancesPolicy = mixedInstancesPolicy(args, g, lt, version)
	} else {
		groupArgs.LaunchTemplate = &autoscaling.GroupLaunchTemplateArgs{Id: lt.ID(), Version: version}
	}

	// Sizes are set by deploys only when the group isn't on a schedule. With
	// schedules, the start action carries min and max, so a deploy never
	// starts a stopped group; new sizes apply at the next start.
	ignore := []string{"desiredCapacity"}
	if s.Schedules != nil {
		ignore = append(ignore, "minSize", "maxSize")
	}
	groupOpts := []pulumi.ResourceOption{pulumi.Parent(parent), pulumi.IgnoreChanges(ignore)}
	group, err := autoscaling.NewGroup(ctx, name+"-group", groupArgs, groupOpts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create auto scaling group for %q: %w", name, err)
	}

	if s.CpuTarget > 0 {
		if _, err := autoscaling.NewPolicy(ctx, name+"-cpu", &autoscaling.PolicyArgs{
			AutoscalingGroupName: group.Name,
			PolicyType:           pulumi.String("TargetTrackingScaling"),
			TargetTrackingConfiguration: &autoscaling.PolicyTargetTrackingConfigurationArgs{
				TargetValue: pulumi.Float64(s.CpuTarget),
				PredefinedMetricSpecification: &autoscaling.PolicyTargetTrackingConfigurationPredefinedMetricSpecificationArgs{
					PredefinedMetricType: pulumi.String("ASGAverageCPUUtilization"),
				},
			},
		}, pulumi.Parent(parent)); err != nil {
			return nil, fmt.Errorf("failed to create scaling policy for %q: %w", name, err)
		}
	}

	if sch := s.Schedules; sch != nil {
		for _, action := range []struct {
			suffix   string
			schedule Ec2InstanceScheduleArgs
			min, max int
		}{
			{"start", sch.Start, s.Min, s.Max},
			{"stop", sch.Stop, 0, 0},
		} {
			if _, err := autoscaling.NewSchedule(ctx, name+"-"+action.suffix, &autoscaling.ScheduleArgs{
				AutoscalingGroupName: group.Name,
				ScheduledActionName:  pulumi.String(action.suffix),
				Recurrence:           pulumi.String(unixCron(action.schedule)),
				TimeZone:             pulumi.String(timezoneOrUTC(action.schedule)),
				MinSize:              pulumi.Int(action.min),
				MaxSize:              pulumi.Int(action.max),
				DesiredCapacity:      pulumi.Int(action.min),
			}, pulumi.Parent(parent)); err != nil {
				return nil, fmt.Errorf("failed to create %s schedule for %q: %w", action.suffix, name, err)
			}
		}
	}

	if s.Drain != nil {
		// Let boxes end their own wait early once they've drained.
		policy := group.Arn.ApplyT(func(arn string) (string, error) {
			return marshalPolicy([]map[string]interface{}{{
				"Sid":      "CompleteOwnDrain",
				"Effect":   "Allow",
				"Action":   "autoscaling:CompleteLifecycleAction",
				"Resource": arn,
			}})
		}).(pulumi.StringOutput)
		if _, err := iam.NewRolePolicy(ctx, name+"-drain", &iam.RolePolicyArgs{
			Role:   g.role.Name,
			Policy: policy,
		}, pulumi.Parent(parent)); err != nil {
			return nil, fmt.Errorf("failed to create drain policy for %q: %w", name, err)
		}
	}

	return &Group{LaunchTemplate: lt, Group: group}, nil
}

// launchTemplateArgs mirrors the single instance's defaults: IMDSv2 only,
// encrypted gp3 root, standard CPU credits, no public IP, the instance's own
// role and security group.
func launchTemplateArgs(args Ec2InstanceArgs, g groupSettings, tags pulumi.StringMap) *ec2.LaunchTemplateArgs {
	ebs := &ec2.LaunchTemplateBlockDeviceMappingEbsArgs{
		Encrypted:           pulumi.String("true"),
		VolumeType:          pulumi.String("gp3"),
		DeleteOnTermination: pulumi.String("true"),
	}
	if args.Storage != nil && args.Storage.Root != nil && args.Storage.Root.Size > 0 {
		ebs.VolumeSize = pulumi.Int(args.Storage.Root.Size)
	}
	if g.kmsKeyArn != nil {
		ebs.KmsKeyId = g.kmsKeyArn
	}

	lt := &ec2.LaunchTemplateArgs{
		Name:                 pulumi.String(g.physical),
		ImageId:              g.ami,
		InstanceType:         pulumi.String(g.instanceTypes[0]),
		UpdateDefaultVersion: pulumi.Bool(true),
		IamInstanceProfile: &ec2.LaunchTemplateIamInstanceProfileArgs{
			Arn: g.profileArn,
		},
		VpcSecurityGroupIds: pulumi.StringArray{g.sgId},
		MetadataOptions: &ec2.LaunchTemplateMetadataOptionsArgs{
			HttpEndpoint:            pulumi.String("enabled"),
			HttpTokens:              pulumi.String("required"),
			HttpPutResponseHopLimit: pulumi.Int(1),
			InstanceMetadataTags:    pulumi.String("disabled"),
		},
		BlockDeviceMappings: ec2.LaunchTemplateBlockDeviceMappingArray{&ec2.LaunchTemplateBlockDeviceMappingArgs{
			DeviceName: pulumi.String(g.rootDevice),
			Ebs:        ebs,
		}},
		Monitoring: &ec2.LaunchTemplateMonitoringArgs{Enabled: pulumi.Bool(args.DetailedMonitoring)},
		TagSpecifications: ec2.LaunchTemplateTagSpecificationArray{
			&ec2.LaunchTemplateTagSpecificationArgs{ResourceType: pulumi.String("instance"), Tags: tags},
			&ec2.LaunchTemplateTagSpecificationArgs{ResourceType: pulumi.String("volume"), Tags: tags},
		},
		Tags: pulumi.StringMap{"ManagedBy": pulumi.String("anvil")},
	}
	if burstable(g.instanceTypes[0]) {
		lt.CreditSpecification = &ec2.LaunchTemplateCreditSpecificationArgs{CpuCredits: pulumi.String("standard")}
	}
	if args.UserData != nil {
		// Launch templates take user data base64-encoded.
		lt.UserData = args.UserData.ToStringOutput().ApplyT(func(s string) string {
			return base64.StdEncoding.EncodeToString([]byte(s))
		}).(pulumi.StringOutput)
	}
	return lt
}

// mixedInstancesPolicy lists instanceType then fallbackTypes. On-demand uses
// them in that order; Spot picks the cheapest pools least likely to be
// interrupted (price-capacity-optimized), as AWS recommends.
func mixedInstancesPolicy(args Ec2InstanceArgs, g groupSettings, lt *ec2.LaunchTemplate, version pulumi.StringOutput) *autoscaling.GroupMixedInstancesPolicyArgs {
	overrides := autoscaling.GroupMixedInstancesPolicyLaunchTemplateOverrideArray{}
	for _, t := range g.instanceTypes {
		overrides = append(overrides, &autoscaling.GroupMixedInstancesPolicyLaunchTemplateOverrideArgs{InstanceType: pulumi.String(t)})
	}
	dist := &autoscaling.GroupMixedInstancesPolicyInstancesDistributionArgs{
		OnDemandAllocationStrategy: pulumi.String("prioritized"),
	}
	if spotEnabled(args) {
		dist.OnDemandBaseCapacity = pulumi.Int(0)
		dist.OnDemandPercentageAboveBaseCapacity = pulumi.Int(0)
		dist.SpotAllocationStrategy = pulumi.String("price-capacity-optimized")
		if args.Spot.MaxPrice > 0 {
			dist.SpotMaxPrice = pulumi.String(strconv.FormatFloat(args.Spot.MaxPrice, 'f', -1, 64))
		}
	} else {
		dist.OnDemandPercentageAboveBaseCapacity = pulumi.Int(100)
	}
	return &autoscaling.GroupMixedInstancesPolicyArgs{
		InstancesDistribution: dist,
		LaunchTemplate: &autoscaling.GroupMixedInstancesPolicyLaunchTemplateArgs{
			LaunchTemplateSpecification: &autoscaling.GroupMixedInstancesPolicyLaunchTemplateLaunchTemplateSpecificationArgs{
				LaunchTemplateId: lt.ID(),
				Version:          version,
			},
			Overrides: overrides,
		},
	}
}

// warnBiggerFallbacks notes fallback types that cost more than instanceType.
func warnBiggerFallbacks(ctx *pulumi.Context, name string, args Ec2InstanceArgs, primary *instanceTypeInfo, parent pulumi.Resource) {
	if args.Scaling == nil || primary == nil {
		return
	}
	for _, t := range args.Scaling.FallbackTypes {
		info := lookupInstanceType(ctx, t, parent)
		if info == nil {
			continue
		}
		if info.vcpus > primary.vcpus || info.memoryMiB > primary.memoryMiB {
			warn(ctx, parent, fmt.Sprintf("%s: fallback type %s is bigger than %s (%d vCPU, %d MiB vs %d vCPU, %d MiB) and costs more while it runs.",
				name, t, args.InstanceType, info.vcpus, info.memoryMiB, primary.vcpus, primary.memoryMiB))
		}
	}
}

func groupPhysicalName(stage, name, stageId string) string {
	return provider.PhysicalName(stage, name, "asg", stageId)
}
