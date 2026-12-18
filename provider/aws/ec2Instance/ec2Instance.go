// Package ec2instance is the Ec2Instance component: one private EC2 instance,
// or, with scaling, an Auto Scaling group of identical boxes.
// AutoScalingGroup (../autoScalingGroup) is the same build with the size
// settings at the top level.
//
// # What it guarantees
//
//   - Nothing can reach it. The security group has no inbound rules; only
//     grantNetworkAccess adds one, per caller and per port from ports.
//   - It can reach only what it declares: vpc.nat, vpc.cidrs, a grant's VPC
//     endpoint, or vpc.allowAllOutbound (which preview warns about).
//   - Its role starts empty. Access comes from grants, or from permissions
//     (a wildcard Allow needs a justification).
//   - Its credentials only work from its own VPC or the VPC's NAT addresses
//     (pinCredentials, on by default).
//   - IMDSv2 only with a hop limit of 1, encrypted gp3 volumes, a private
//     subnet, no public IP and no SSH key. Turning any of these off through
//     the hatch needs imdsV1.justification or logs a warning.
//   - Account-wide settings (EBS default encryption, serial console, vCPU
//     quota, Session Manager logging) are never changed, only warned about.
//
// # How Build runs
//
//  1. Image and preview checks: resolve the AMI, look up the instance type
//     and any existing instance, and fail preview on changes that would lose
//     data or can't work (architecture, shrinking volumes, hibernation, IMDS).
//  2. Encryption key: aws/ebs, a key from kmsKeyArn, or a new one (createKey).
//  3. Role: instance role and profile, credential pinning, SSM, permissions.
//  4. Security group: no inbound rules; outbound rules as declared.
//  5. Either buildInstance (the instance, data volume, backup, patching) or
//     buildGroup (launch template, Auto Scaling group, CPU policy, schedules,
//     drain hook, instance refresh, patching).
//
// Validate checks the inputs before any of this, so every input error shows
// in preview.
//
// # Files
//
// The component is split by feature; this file wires them together. Each
// feature has its own _test.go.
//
//	network.go      vpc placement, subnet pick, outbound rules
//	image.go        AMI, architecture, CPU credits
//	metadata.go     IMDS, imdsV1 justification
//	encryption.go   KMS key for volumes
//	keychange.go    preview warning when the key changes
//	role.go         instance role, profile, credential pinning
//	ssm.go          Session Manager, session logging
//	permissions.go  inline permissions
//	storage.go      root and data volumes
//	backup.go       AWS Backup
//	spot.go         Spot
//	patching.go     scan / inPlace / replace
//	schedule.go     { cron, timezone }
//	scaling.go      launch template, Auto Scaling group
//	deployment.go   instance refresh
//	checks.go       preview lookups and warnings
//	grants.go       grantStartStop
//
// User docs: anvil-fe, components.ts (ec2-instance) and the Ec2* feature tabs.
package ec2instance

import (
	"fmt"
	"strings"

	"github.com/anvil-cloud/anvil/provider/internal/hatch"
	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/anvil-cloud/anvil/provider/internal/vpcsg"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ec2"
	p "github.com/pulumi/pulumi-go-provider"
	"github.com/pulumi/pulumi-go-provider/infer"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	c "github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
)

// Compile-time check: Instance must implement provider.GrantTarget
var _ provider.GrantTarget = (*Ec2Instance)(nil)

// Ec2InstanceArgs defines the inputs for an Anvil-managed EC2 instance.
type Ec2InstanceArgs struct {
	// Vpc places the instance and declares its outbound access. Required.
	Vpc Ec2InstanceVpcArgs `pulumi:"vpc"`

	// InstanceType is the EC2 instance type, e.g. "t4g.small". Required.
	InstanceType string `pulumi:"instanceType"`

	// Ami pins an image. Default: the latest Amazon Linux 2023 for the
	// instance type's architecture, read when the instance is created and
	// kept (patching: replace follows each new release).
	Ami pulumi.StringInput `pulumi:"ami,optional"`

	// UserData is a script run on first boot only. Later changes to it don't
	// re-run on an existing box: change a running box over SSM.
	UserData pulumi.StringInput `pulumi:"userData,optional"`

	// Ports are the TCP ports the instance listens on. Creates nothing by
	// itself: grantNetworkAccess opens some of them to a caller.
	Ports []int `pulumi:"ports,optional"`

	Storage    *Ec2InstanceStorageArgs    `pulumi:"storage,optional"`
	Encryption *Ec2InstanceEncryptionArgs `pulumi:"encryption,optional"`

	// PinCredentials denies the instance's credentials anywhere but this VPC
	// and its NAT addresses. Default: true.
	PinCredentials *bool `pulumi:"pinCredentials,optional"`

	Permissions []Ec2InstancePermission    `pulumi:"permissions,optional"`
	Ssm         *Ec2InstanceSsmArgs        `pulumi:"ssm,optional"`
	Patching    *Ec2InstancePatchingArgs   `pulumi:"patching,optional"`
	Spot        *Ec2InstanceSpotArgs       `pulumi:"spot,optional"`
	Scaling     *Ec2InstanceScalingArgs    `pulumi:"scaling,optional"`
	Deployment  *Ec2InstanceDeploymentArgs `pulumi:"deployment,optional"`

	// DetailedMonitoring sends CloudWatch metrics every minute instead of
	// every five. About $2.10 per instance per month. Default: false.
	DetailedMonitoring bool `pulumi:"detailedMonitoring,optional"`

	// TerminationProtection blocks terminating the instance through the API
	// or console. Default: false.
	TerminationProtection bool `pulumi:"terminationProtection,optional"`

	// ImdsV1 justifies re-enabling IMDSv1 through the hatch.
	ImdsV1 *Ec2InstanceImdsV1Args `pulumi:"imdsV1,optional"`

	Hatch map[string]map[string]interface{} `pulumi:"hatch,optional"`
}

// Ec2Instance is the Anvil-managed EC2 instance component resource.
type Ec2Instance struct {
	pulumi.ResourceState

	InstanceId           pulumi.StringOutput `pulumi:"instanceId"`
	Arn                  pulumi.StringOutput `pulumi:"arn"`
	PrivateIp            pulumi.StringOutput `pulumi:"privateIp"`
	PublicIp             pulumi.StringOutput `pulumi:"publicIp"`
	SubnetId             pulumi.StringOutput `pulumi:"subnetId"`
	AvailabilityZone     pulumi.StringOutput `pulumi:"availabilityZone"`
	DataVolumeId         pulumi.StringOutput `pulumi:"dataVolumeId"`
	KmsKeyArn            pulumi.StringOutput `pulumi:"kmsKeyArn"`
	AutoScalingGroupName pulumi.StringOutput `pulumi:"autoScalingGroupName"`
	LaunchTemplateId     pulumi.StringOutput `pulumi:"launchTemplateId"`
	RoleArn              pulumi.StringOutput `pulumi:"roleArn"`
	RoleName             pulumi.StringOutput `pulumi:"roleName"`
	SecurityGroupID      pulumi.StringOutput `pulumi:"securityGroupId"`

	name   string
	scaled bool
}

func (i *Ec2Instance) Name() string {
	return i.name
}

func (i *Ec2Instance) RoleARN() pulumi.StringOutput {
	return i.RoleArn
}

func (i *Ec2Instance) Annotate(a infer.Annotator) {
	a.SetToken("aws", "Ec2Instance")
	a.Describe(&i, "An Anvil-managed EC2 instance, or an Auto Scaling group of them. IMDSv2 only, encrypted gp3 volumes, no public IP, a security group with no inbound rules, and its own role with no permissions until granted, whose credentials only work from its VPC.")
}

// Validate checks every input before anything is created.
func Validate(name string, args Ec2InstanceArgs) error {
	if args.InstanceType == "" {
		return fmt.Errorf("ec2 instance %q: instanceType is required, e.g. \"t4g.small\"", name)
	}
	if !strings.Contains(args.InstanceType, ".") {
		return fmt.Errorf("ec2 instance %q: instanceType %q is not an EC2 instance type, e.g. \"t4g.small\"", name, args.InstanceType)
	}
	if err := validatePorts(name, "ports", args.Ports); err != nil {
		return err
	}
	for _, check := range []func(string, Ec2InstanceArgs) error{
		func(n string, a Ec2InstanceArgs) error { return validateNetwork(n, a.Vpc) },
		func(n string, a Ec2InstanceArgs) error { return validateStorage(n, a.Storage) },
		func(n string, a Ec2InstanceArgs) error { return validateEncryption(n, a.Encryption) },
		func(n string, a Ec2InstanceArgs) error { return validatePermissions(n, a.Permissions) },
		validateSsm,
		validatePatching,
		validateSpot,
		validateScaling,
		validateDeployment,
	} {
		if err := check(name, args); err != nil {
			return err
		}
	}
	// IMDS is checked here too (without logging) so a bad hatch fails
	// before anything is created.
	return checkImds(nil, name, args, nil)
}

func NewEc2Instance(ctx *pulumi.Context, name string, args Ec2InstanceArgs, opts ...pulumi.ResourceOption) (*Ec2Instance, error) {
	if err := Validate(name, args); err != nil {
		return nil, err
	}

	inst := &Ec2Instance{name: name, scaled: args.Scaling != nil}

	provider.NewContext(ctx)

	conf := c.New(ctx, "anvil")
	stage := conf.Require("stage")
	stageId := conf.Require("stageId")

	opts = provider.WithDefault(opts, true)

	if err := ctx.RegisterComponentResource(p.GetTypeToken(ctx), name, inst, opts...); err != nil {
		return nil, err
	}

	out, err := Build(ctx, inst, name, stage, stageId, args, GroupOptions{})
	if err != nil {
		return nil, err
	}
	inst.InstanceId = out.InstanceId
	inst.Arn = out.Arn
	inst.PrivateIp = out.PrivateIp
	inst.PublicIp = out.PublicIp
	inst.SubnetId = out.SubnetId
	inst.AvailabilityZone = out.AvailabilityZone
	inst.DataVolumeId = out.DataVolumeId
	inst.KmsKeyArn = out.KmsKeyArn
	inst.AutoScalingGroupName = out.AutoScalingGroupName
	inst.LaunchTemplateId = out.LaunchTemplateId
	inst.RoleArn = out.RoleArn
	inst.RoleName = out.RoleName
	inst.SecurityGroupID = out.SecurityGroupId

	ctx.RegisterResourceOutputs(inst, pulumi.Map{
		"instanceId":           inst.InstanceId,
		"arn":                  inst.Arn,
		"privateIp":            inst.PrivateIp,
		"publicIp":             inst.PublicIp,
		"subnetId":             inst.SubnetId,
		"availabilityZone":     inst.AvailabilityZone,
		"dataVolumeId":         inst.DataVolumeId,
		"kmsKeyArn":            inst.KmsKeyArn,
		"autoScalingGroupName": inst.AutoScalingGroupName,
		"launchTemplateId":     inst.LaunchTemplateId,
		"roleArn":              inst.RoleArn,
		"roleName":             inst.RoleName,
		"securityGroupId":      inst.SecurityGroupID,
	})

	return inst, nil
}

// GroupOptions are settings only the AutoScalingGroup component has.
type GroupOptions struct {
	// Subnets replaces the VPC's private subnets for the group.
	Subnets pulumi.StringArrayInput
}

// Outputs are everything Build creates that a component exposes. Fields a
// form doesn't have (instanceId on a group, launchTemplateId on an
// instance) are empty strings.
type Outputs struct {
	InstanceId, Arn, PrivateIp, PublicIp, SubnetId, AvailabilityZone pulumi.StringOutput
	DataVolumeId, KmsKeyArn                                          pulumi.StringOutput
	AutoScalingGroupName, AutoScalingGroupArn, LaunchTemplateId      pulumi.StringOutput
	RoleArn, RoleName, SecurityGroupId                               pulumi.StringOutput
}

// Build creates the instance (or, with args.Scaling, the group) and
// everything around it, as children of parent. Ec2Instance and
// AutoScalingGroup both call it; args must already be validated.
func Build(ctx *pulumi.Context, parent pulumi.Resource, name, stage, stageId string, args Ec2InstanceArgs, group GroupOptions) (*Outputs, error) {
	inst := parent
	scaled := args.Scaling != nil
	empty := pulumi.String("").ToStringOutput()
	out := &Outputs{
		InstanceId: empty, Arn: empty, PrivateIp: empty, PublicIp: empty, SubnetId: empty, AvailabilityZone: empty,
		DataVolumeId: empty, AutoScalingGroupName: empty, AutoScalingGroupArn: empty, LaunchTemplateId: empty,
	}

	// ── 1. Image and preview checks ────────────────────
	img, err := resolveImage(ctx, name, args.InstanceType, args, inst)
	if err != nil {
		return nil, err
	}
	typeInfo := lookupInstanceType(ctx, args.InstanceType, inst)
	var imgInfo *imageInfo
	if img.isDefault() {
		imgInfo = lookupImage(ctx, img.latest, inst)
	}

	physical := provider.PhysicalName(stage, name, "instance", stageId)
	var existing *existingInstance
	var existingData *existingVolume
	if !scaled {
		existing = lookupExistingInstance(ctx, physical, inst)
		if args.Storage != nil && args.Storage.Data != nil {
			existingData = lookupExistingVolume(ctx, dataVolumePhysicalName(stage, name, stageId), inst)
		}
	}
	if err := checkArchitectureChange(name, existing, args.InstanceType, img); err != nil {
		return nil, err
	}
	if err := checkStorageChanges(name, args.Storage, existing, existingData, imgInfo); err != nil {
		return nil, err
	}
	if err := checkHibernation(name, args, typeInfo, imgInfo); err != nil {
		return nil, err
	}
	if err := checkImds(ctx, name, args, inst); err != nil {
		return nil, err
	}
	if v, ok := args.Hatch["ec2Instance"]["associatePublicIpAddress"].(bool); ok && v {
		warn(ctx, inst, fmt.Sprintf("%s: hatch gives the instance a public IP. It only works in a public subnet, costs about $3.60/month, "+
			"and its security group still allows nothing inbound.", name))
	}
	warnBehindLatest(ctx, name, existing, img, args, inst)
	warnReplaceLosesRoot(ctx, name, args, existing, img, inst)
	warnPinnedImageChange(ctx, name, args, existing, img, inst)
	if existing != nil {
		warnKeyChange(ctx, name, existing, existingData, lookupWantedKey(ctx, name, stage, stageId, args.Encryption, inst), inst)
	}
	warnAccountSettings(ctx, name, inst)
	warnBiggerFallbacks(ctx, name, args, typeInfo, inst)
	warnDeployment(ctx, name, args, typeInfo, inst)
	info(ctx, inst, fmt.Sprintf("%s: outbound: %s", name, describeEgress(args.Vpc)))

	// ── 2. Encryption key ──────────────────────────────
	kmsKeyArn, err := resolveKey(ctx, name, stage, stageId, args.Encryption, scaled, inst)
	if err != nil {
		return nil, err
	}

	// ── 3. Role, SSM, permissions ──────────────────────
	r, err := createRole(ctx, name, stage, stageId, args, inst)
	if err != nil {
		return nil, err
	}
	deps, err := attachSsm(ctx, name, args, r.role, inst)
	if err != nil {
		return nil, err
	}
	if perms, err := createPermissions(ctx, name, args.Permissions, r.role, inst); err != nil {
		return nil, err
	} else if perms != nil {
		deps = append(deps, perms)
	}

	// ── 4. Security group ──────────────────────────────
	// No inbound rules, ever. Outbound only as declared.
	sg, err := vpcsg.CreateSecurityGroup(ctx, name, stage, stageId, args.Vpc.VpcId, inst)
	if err != nil {
		return nil, err
	}
	sgId := sg.ID().ToStringOutput()
	if err := createEgressRules(ctx, name, args.Vpc, sgId, inst); err != nil {
		return nil, err
	}

	out.RoleArn = r.role.Arn
	out.RoleName = r.role.Name
	out.SecurityGroupId = sgId
	out.KmsKeyArn = optionalString(kmsKeyArn)

	// ── 5. One instance, or a group ────────────────────
	if scaled {
		err = buildGroup(ctx, out, inst, name, stage, stageId, args, group, img, imgInfo, kmsKeyArn, r, sgId, deps)
	} else {
		err = buildInstance(ctx, out, inst, name, stage, stageId, physical, args, img, kmsKeyArn, r, sgId, deps)
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// buildInstance creates the single instance and what hangs off it.
func buildInstance(ctx *pulumi.Context, out *Outputs, inst pulumi.Resource, name, stage, stageId, physical string, args Ec2InstanceArgs,
	img image, kmsKeyArn pulumi.StringInput, r *instanceRole, sgId pulumi.StringOutput, deps []pulumi.Resource) error {

	subnetId, hashed := pickSubnet(name, args.Vpc)

	var ignore []string
	if img.isDefault() && !img.followLatest {
		// The default image moves to each new AL2023 release; don't replace
		// the instance for it (patching: replace does).
		ignore = append(ignore, "ami")
	}
	if hashed {
		// A subnet Anvil picked stays picked, even if the list changes.
		ignore = append(ignore, "subnetId")
	}

	props := hatch.Merge(args.Hatch["ec2Instance"], instanceProps(physical, args, img.ami, subnetId, sgId, r.profile.Name, kmsKeyArn))
	if len(args.Hatch["ec2Instance"]) > 0 {
		if err := checkHatchKeepsDefaults(name, props); err != nil {
			return err
		}
	}
	res := &ec2.Instance{}
	instanceOpts := []pulumi.ResourceOption{pulumi.Parent(inst), pulumi.DependsOn(deps)}
	if len(ignore) > 0 {
		instanceOpts = append(instanceOpts, pulumi.IgnoreChanges(ignore))
	}
	if err := ctx.RegisterResource("aws:ec2/instance:Instance", name, props, res, instanceOpts...); err != nil {
		return fmt.Errorf("failed to create ec2 instance %q: %w", name, err)
	}

	volumeArns := pulumi.StringArray{}
	if d := storageData(args); d != nil {
		vol, err := createDataVolume(ctx, name, dataVolumePhysicalName(stage, name, stageId), d, kmsKeyArn, res, inst)
		if err != nil {
			return err
		}
		out.DataVolumeId = vol.ID().ToStringOutput()
		volumeArns = append(volumeArns, vol.Arn)
	}
	if args.Storage != nil && args.Storage.Backup != nil {
		if len(volumeArns) == 0 {
			// No data volume: back up the root volume (its ARN, from the instance).
			volumeArns = append(volumeArns, rootVolumeArn(res))
		}
		if err := createBackup(ctx, name, stage, stageId, args.Storage.Backup, volumeArns, kmsKeyArn, inst); err != nil {
			return err
		}
	}
	if _, err := createPatching(ctx, name, stage, stageId, args.Patching, instanceTarget(res.ID().ToStringOutput()), r.role, inst); err != nil {
		return err
	}

	out.InstanceId = res.ID().ToStringOutput()
	out.Arn = res.Arn
	out.PrivateIp = res.PrivateIp
	out.PublicIp = res.PublicIp
	out.SubnetId = res.SubnetId
	out.AvailabilityZone = res.AvailabilityZone
	return nil
}

// buildGroup creates the launch template and Auto Scaling group.
func buildGroup(ctx *pulumi.Context, out *Outputs, inst pulumi.Resource, name, stage, stageId string, args Ec2InstanceArgs, group GroupOptions,
	img image, imgInfo *imageInfo, kmsKeyArn pulumi.StringInput, r *instanceRole, sgId pulumi.StringOutput, deps []pulumi.Resource) error {

	subnetIds := args.Vpc.PrivateSubnetIds
	if group.Subnets != nil {
		subnetIds = group.Subnets
	} else if args.Vpc.SubnetId != nil {
		subnetIds = pulumi.StringArray{args.Vpc.SubnetId}
		warn(ctx, inst, fmt.Sprintf("%s: vpc.subnetId puts every box in one zone; if that zone fails, the whole group does. "+
			"Pass privateSubnetIds to spread across zones.", name))
	}
	rootDevice := defaultRootDevice
	if imgInfo != nil && imgInfo.rootDeviceName != "" {
		rootDevice = imgInfo.rootDeviceName
	}
	physical := groupPhysicalName(stage, name, stageId)
	g, err := createGroup(ctx, name, args, groupSettings{
		physical:      physical,
		instanceType:  args.InstanceType,
		ami:           img.ami,
		defaultImage:  img.isDefault(),
		followLatest:  img.followLatest,
		rootDevice:    rootDevice,
		kmsKeyArn:     kmsKeyArn,
		profileArn:    r.profile.Arn,
		role:          r.role,
		sgId:          sgId,
		subnetIds:     subnetIds,
		instanceTypes: append([]string{args.InstanceType}, args.Scaling.FallbackTypes...),
	}, deps, inst)
	if err != nil {
		return err
	}
	if _, err := createPatching(ctx, name, stage, stageId, args.Patching, groupTarget(g.Group.Name), r.role, inst); err != nil {
		return err
	}

	out.AutoScalingGroupName = g.Group.Name
	out.AutoScalingGroupArn = g.Group.Arn
	out.LaunchTemplateId = g.LaunchTemplate.ID().ToStringOutput()
	return nil
}

// instanceProps are the inputs for the aws:ec2/instance:Instance.
func instanceProps(physical string, args Ec2InstanceArgs, ami, subnetId, sgId, profile, kmsKeyArn pulumi.StringInput) pulumi.Map {
	tags := pulumi.StringMap{
		"Name":      pulumi.String(physical),
		"ManagedBy": pulumi.String("anvil"),
	}
	if args.ImdsV1 != nil {
		tags[imdsV1Tag] = pulumi.String(tagValue(args.ImdsV1.Justification))
	}
	props := pulumi.Map{
		"ami":                      ami,
		"instanceType":             pulumi.String(args.InstanceType),
		"subnetId":                 subnetId,
		"vpcSecurityGroupIds":      pulumi.StringArray{sgId},
		"iamInstanceProfile":       profile,
		"associatePublicIpAddress": pulumi.Bool(false),
		"monitoring":               pulumi.Bool(args.DetailedMonitoring),
		"disableApiTermination":    pulumi.Bool(args.TerminationProtection),
		"metadataOptions":          metadataOptions(),
		"rootBlockDevice":          rootBlockDevice(args.Storage, kmsKeyArn),
		"tags":                     tags,
	}
	if burstable(args.InstanceType) {
		props["creditSpecification"] = pulumi.Map{"cpuCredits": pulumi.String("standard")}
	}
	if args.UserData != nil {
		props["userData"] = args.UserData
	}
	if spotEnabled(args) {
		props["instanceMarketOptions"] = spotMarketOptions(args.Spot)
		if hibernates(args) {
			props["hibernation"] = pulumi.Bool(true)
		}
	}
	return props
}

// checkHatchKeepsDefaults stops a hatch from silently undoing encryption.
func checkHatchKeepsDefaults(name string, props pulumi.Map) error {
	if root, ok := props["rootBlockDevice"].(pulumi.Map); ok {
		if enc, ok := root["encrypted"].(pulumi.Bool); ok && !bool(enc) {
			return fmt.Errorf("ec2 instance %q: hatch.ec2Instance.rootBlockDevice.encrypted can't be false", name)
		}
	}
	return nil
}

func storageData(args Ec2InstanceArgs) *Ec2InstanceDataVolumeArgs {
	if args.Storage == nil {
		return nil
	}
	return args.Storage.Data
}

// rootVolumeArn is the ARN of the instance's root volume.
func rootVolumeArn(res *ec2.Instance) pulumi.StringOutput {
	return pulumi.All(res.Arn, res.RootBlockDevice.VolumeId()).ApplyT(func(v []interface{}) string {
		arn, _ := v[0].(string)
		volumeId, _ := v[1].(string)
		// arn:<partition>:ec2:<region>:<account>:instance/i-… → …:volume/vol-…
		if i := strings.LastIndex(arn, ":instance/"); i >= 0 {
			return arn[:i] + ":volume/" + volumeId
		}
		return ""
	}).(pulumi.StringOutput)
}

func optionalString(s pulumi.StringInput) pulumi.StringOutput {
	if s == nil {
		return pulumi.String("").ToStringOutput()
	}
	return s.ToStringOutput()
}
