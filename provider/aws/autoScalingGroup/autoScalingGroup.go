// Package autoscalinggroup is the AutoScalingGroup component: identical,
// replaceable EC2 boxes across a VPC's private subnets.
//
// # How it relates to Ec2Instance
//
// An AutoScalingGroup is an Ec2Instance with scaling set, under its own name.
// Machine, network and access settings (vpc, instanceType, ami, userData,
// ports, storage, encryption, pinCredentials, permissions, ssm, patching,
// spot) use Ec2Instance's types and names, so one shared object spreads into
// both. The size settings (min, max, cpuTarget, fallbackTypes, drain,
// maxLifetime, schedules) sit at the top level because the component is the
// group. It has the same guarantees as Ec2Instance: no inbound access until
// grantNetworkAccess, an empty role, credentials pinned to the VPC.
//
// # Inputs are values
//
// It takes IDs and ARNs (vpc.vpcId, subnets, kmsKeyArn), never other
// components, like every other Anvil component. There's no import: an
// existing group is moved by creating this one beside it and switching
// traffic (contributing/design/ec2-instance/design.md).
//
// # How it's built
//
//  1. Validate maps the inputs onto Ec2InstanceArgs (instanceArgs), runs
//     ec2instance.Validate, and rewords its errors for a group. vpc.subnetId
//     is an error: subnets picks the group's subnets.
//  2. NewAutoScalingGroup checks that each of subnets is in vpc.vpcId and
//     warns when they're all in one Availability Zone.
//  3. ec2instance.Build creates everything: key, role, security group,
//     launch template, group, scaling policy, schedules, drain hook and
//     instance refresh.
//
// No hatch: a component's hatch is tied to one upstream resource, and this
// one builds several.
//
// User docs: anvil-fe, components.ts (auto-scaling-group) and the Asg* feature
// tabs.
package autoscalinggroup

import (
	"errors"
	"fmt"
	"strings"

	ec2instance "github.com/anvil-cloud/anvil/provider/aws/ec2Instance"
	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ec2"
	p "github.com/pulumi/pulumi-go-provider"
	"github.com/pulumi/pulumi-go-provider/infer"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	c "github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
)

// Compile-time check: AutoScalingGroup must implement provider.GrantTarget
var _ provider.GrantTarget = (*AutoScalingGroup)(nil)

// AutoScalingGroupArgs defines the inputs for an Anvil-managed Auto Scaling
// group.
type AutoScalingGroupArgs struct {
	// ── machine (as on Ec2Instance) ─────────────────────
	Vpc                ec2instance.Ec2InstanceVpcArgs         `pulumi:"vpc"`
	InstanceType       string                                 `pulumi:"instanceType"`
	Ami                pulumi.StringInput                     `pulumi:"ami,optional"`
	UserData           pulumi.StringInput                     `pulumi:"userData,optional"`
	Ports              []int                                  `pulumi:"ports,optional"`
	Storage            *ec2instance.Ec2InstanceStorageArgs    `pulumi:"storage,optional"`
	Encryption         *ec2instance.Ec2InstanceEncryptionArgs `pulumi:"encryption,optional"`
	PinCredentials     *bool                                  `pulumi:"pinCredentials,optional"`
	Permissions        []ec2instance.Ec2InstancePermission    `pulumi:"permissions,optional"`
	Ssm                *ec2instance.Ec2InstanceSsmArgs        `pulumi:"ssm,optional"`
	Patching           *ec2instance.Ec2InstancePatchingArgs   `pulumi:"patching,optional"`
	Spot               *ec2instance.Ec2InstanceSpotArgs       `pulumi:"spot,optional"`
	DetailedMonitoring bool                                   `pulumi:"detailedMonitoring,optional"`

	// ── size (Ec2Instance's scaling, flattened) ─────────
	Min           int                                          `pulumi:"min"`
	Max           int                                          `pulumi:"max"`
	CpuTarget     float64                                      `pulumi:"cpuTarget,optional"`
	Schedules     *ec2instance.Ec2InstanceScalingSchedulesArgs `pulumi:"schedules,optional"`
	FallbackTypes []string                                     `pulumi:"fallbackTypes,optional"`
	Drain         *ec2instance.Ec2InstanceDrainArgs            `pulumi:"drain,optional"`
	MaxLifetime   int                                          `pulumi:"maxLifetime,optional"`

	// ── rollout ─────────────────────────────────────────
	Deployment *ec2instance.Ec2InstanceDeploymentArgs `pulumi:"deployment,optional"`

	// ── group only ──────────────────────────────────────
	// Subnets replaces vpc.privateSubnetIds for this group. Must be in the
	// same VPC; preview warns when they're all in one zone.
	Subnets pulumi.StringArrayInput `pulumi:"subnets,optional"`
}

// AutoScalingGroup is the Anvil-managed Auto Scaling group component.
type AutoScalingGroup struct {
	pulumi.ResourceState

	AutoScalingGroupName pulumi.StringOutput `pulumi:"autoScalingGroupName"`
	AutoScalingGroupArn  pulumi.StringOutput `pulumi:"autoScalingGroupArn"`
	LaunchTemplateId     pulumi.StringOutput `pulumi:"launchTemplateId"`
	KmsKeyArn            pulumi.StringOutput `pulumi:"kmsKeyArn"`
	RoleArn              pulumi.StringOutput `pulumi:"roleArn"`
	RoleName             pulumi.StringOutput `pulumi:"roleName"`
	SecurityGroupID      pulumi.StringOutput `pulumi:"securityGroupId"`

	name string
}

func (g *AutoScalingGroup) Name() string { return g.name }

func (g *AutoScalingGroup) RoleARN() pulumi.StringOutput { return g.RoleArn }

func (g *AutoScalingGroup) Annotate(a infer.Annotator) {
	a.SetToken("aws", "AutoScalingGroup")
	a.Describe(&g, "An Anvil-managed Auto Scaling group of identical, replaceable EC2 boxes across every private subnet. Same secure defaults as Ec2Instance, and no-downtime rollouts.")
}

// instanceArgs maps the flat group inputs onto Ec2Instance's, with scaling set.
func instanceArgs(args AutoScalingGroupArgs) ec2instance.Ec2InstanceArgs {
	return ec2instance.Ec2InstanceArgs{
		Vpc:                args.Vpc,
		InstanceType:       args.InstanceType,
		Ami:                args.Ami,
		UserData:           args.UserData,
		Ports:              args.Ports,
		Storage:            args.Storage,
		Encryption:         args.Encryption,
		PinCredentials:     args.PinCredentials,
		Permissions:        args.Permissions,
		Ssm:                args.Ssm,
		Patching:           args.Patching,
		Spot:               args.Spot,
		DetailedMonitoring: args.DetailedMonitoring,
		Deployment:         args.Deployment,
		Scaling: &ec2instance.Ec2InstanceScalingArgs{
			Min:           args.Min,
			Max:           args.Max,
			CpuTarget:     args.CpuTarget,
			Schedules:     args.Schedules,
			FallbackTypes: args.FallbackTypes,
			Drain:         args.Drain,
			MaxLifetime:   args.MaxLifetime,
		},
	}
}

// Validate checks the group's inputs, reporting Ec2Instance's checks in this
// component's terms (top-level min, not scaling.min).
func Validate(name string, args AutoScalingGroupArgs) error {
	if args.Vpc.SubnetId != nil {
		return fmt.Errorf("auto scaling group %q: vpc.subnetId places one box; use subnets to choose the group's subnets", name)
	}
	if args.Vpc.PrivateSubnetIds == nil && args.Subnets != nil {
		// Build reads the VPC's list; subnets replaces it, so either works.
		args.Vpc.PrivateSubnetIds = args.Subnets
	}
	if err := ec2instance.Validate(name, instanceArgs(args)); err != nil {
		return reword(err)
	}
	return nil
}

func reword(err error) error {
	msg := strings.Replace(err.Error(), "ec2 instance ", "auto scaling group ", 1)
	msg = strings.ReplaceAll(msg, "scaling.", "")
	msg = strings.ReplaceAll(msg, " with scaling", " on a group")
	msg = strings.ReplaceAll(msg, "deployment only applies on a group", "deployment needs a group")
	return errors.New(msg)
}

func NewAutoScalingGroup(ctx *pulumi.Context, name string, args AutoScalingGroupArgs, opts ...pulumi.ResourceOption) (*AutoScalingGroup, error) {
	if err := Validate(name, args); err != nil {
		return nil, err
	}
	if args.Vpc.PrivateSubnetIds == nil {
		args.Vpc.PrivateSubnetIds = args.Subnets
	}

	g := &AutoScalingGroup{name: name}

	provider.NewContext(ctx)

	conf := c.New(ctx, "anvil")
	stage := conf.Require("stage")
	stageId := conf.Require("stageId")

	opts = provider.WithDefault(opts, true)

	if err := ctx.RegisterComponentResource(p.GetTypeToken(ctx), name, g, opts...); err != nil {
		return nil, err
	}

	// Check the subnets the group will use: subnets when set, otherwise every
	// private subnet of the VPC (so a one-zone VPC warns too).
	subnets := args.Subnets
	if subnets == nil {
		subnets = args.Vpc.PrivateSubnetIds
	}
	subnets = checkSubnets(ctx, name, args.Vpc.VpcId, subnets, g)

	out, err := ec2instance.Build(ctx, g, name, stage, stageId, instanceArgs(args), ec2instance.GroupOptions{
		Subnets: subnets,
	})
	if err != nil {
		return nil, reword(err)
	}

	g.AutoScalingGroupName = out.AutoScalingGroupName
	g.AutoScalingGroupArn = out.AutoScalingGroupArn
	g.LaunchTemplateId = out.LaunchTemplateId
	g.KmsKeyArn = out.KmsKeyArn
	g.RoleArn = out.RoleArn
	g.RoleName = out.RoleName
	g.SecurityGroupID = out.SecurityGroupId

	ctx.RegisterResourceOutputs(g, pulumi.Map{
		"autoScalingGroupName": g.AutoScalingGroupName,
		"autoScalingGroupArn":  g.AutoScalingGroupArn,
		"launchTemplateId":     g.LaunchTemplateId,
		"kmsKeyArn":            g.KmsKeyArn,
		"roleArn":              g.RoleArn,
		"roleName":             g.RoleName,
		"securityGroupId":      g.SecurityGroupID,
	})

	return g, nil
}

// checkSubnets fails the deploy when a subnet is outside vpc.vpcId (the
// group's security group lives in that VPC), and warns when every subnet is
// in one zone.
func checkSubnets(ctx *pulumi.Context, name string, vpcId pulumi.StringInput, subnets pulumi.StringArrayInput, parent pulumi.Resource) pulumi.StringArrayOutput {
	return pulumi.All(vpcId, subnets).ApplyT(func(v []interface{}) ([]string, error) {
		vpc, _ := v[0].(string)
		ids, _ := v[1].([]string)
		if len(ids) == 0 {
			return nil, fmt.Errorf("auto scaling group %q: subnets is empty", name)
		}
		zones := map[string]bool{}
		for _, id := range ids {
			subnet, err := ec2.LookupSubnet(ctx, &ec2.LookupSubnetArgs{Id: &id}, pulumi.Parent(parent))
			if err != nil {
				return nil, fmt.Errorf("auto scaling group %q: can't read subnet %s: %w", name, id, err)
			}
			if subnet.VpcId != vpc {
				return nil, fmt.Errorf("auto scaling group %q: subnet %s is in %s, not vpc.vpcId %s", name, id, subnet.VpcId, vpc)
			}
			zones[subnet.AvailabilityZone] = true
		}
		if len(zones) == 1 {
			_ = ctx.Log.Warn(fmt.Sprintf("⚠ %s: every subnet is in one zone; if that zone fails, the whole group does.", name),
				&pulumi.LogArgs{Resource: parent})
		}
		return ids, nil
	}).(pulumi.StringArrayOutput)
}
