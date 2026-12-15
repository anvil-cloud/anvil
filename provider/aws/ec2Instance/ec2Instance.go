package ec2instance

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/anvil-cloud/anvil/provider/internal/hatch"
	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/anvil-cloud/anvil/provider/internal/vpcsg"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ec2"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ssm"
	p "github.com/pulumi/pulumi-go-provider"
	"github.com/pulumi/pulumi-go-provider/infer"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	c "github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
)

// Compile-time check: Instance must implement provider.GrantTarget
var _ provider.GrantTarget = (*Ec2Instance)(nil)

const (
	defaultInstanceType = "t4g.nano"
	ssmManagedCoreArn   = "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore"
)

// defaultAmiParameters are the public SSM parameters for the latest Amazon
// Linux 2023 AMI, which ships with the SSM agent, per architecture.
var defaultAmiParameters = map[string]string{
	"arm64":  "/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-arm64",
	"x86_64": "/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-x86_64",
}

// Ec2InstanceVpcCidrArgs defines a CIDR-scoped egress rule.
type Ec2InstanceVpcCidrArgs struct {
	// Range is the IPv4 CIDR block to allow outbound traffic to.
	Range string `pulumi:"range"`

	// Ports is the list of TCP ports to allow to this CIDR.
	Ports []int `pulumi:"ports"`
}

// Ec2InstanceVpcArgs places the instance in a VPC and declares its outbound
// access. Nothing can reach the instance: its security group has no
// inbound rules.
type Ec2InstanceVpcArgs struct {
	// VpcId is the ID of the VPC. Pass vpc.vpcId.
	VpcId pulumi.StringInput `pulumi:"vpcId"`

	// PrivateSubnetIds places the instance in the first of these subnets
	// only; an instance lives in one subnet. Pass vpc.privateSubnetIds.
	// Ignored when SubnetId is set.
	PrivateSubnetIds pulumi.StringArrayInput `pulumi:"privateSubnetIds,optional"`

	// SubnetId places the instance in this subnet.
	SubnetId pulumi.StringInput `pulumi:"subnetId,optional"`

	// HasNat says the subnet routes outbound traffic through NAT. Adds
	// outbound 443 to 0.0.0.0/0, enough for SSM, ECR and package mirrors.
	HasNat bool `pulumi:"hasNat,optional"`

	// AllowAllOutbound adds the rule AWS puts on a new security group (all
	// traffic to 0.0.0.0/0). Off by default.
	AllowAllOutbound bool `pulumi:"allowAllOutbound,optional"`

	// CIDRs defines CIDR-scoped egress rules.
	CIDRs []Ec2InstanceVpcCidrArgs `pulumi:"cidrs,optional"`
}

// Ec2InstanceArgs defines the inputs for an Anvil-managed EC2 instance.
type Ec2InstanceArgs struct {
	// Vpc places the instance. Required.
	Vpc Ec2InstanceVpcArgs `pulumi:"vpc"`

	// InstanceType is the EC2 instance type. Default: "t4g.nano".
	InstanceType string `pulumi:"instanceType,optional"`

	// Ami is the AMI ID. Default: the latest Amazon Linux 2023 for the
	// instance type's architecture (Graviton types get arm64), read when the
	// instance is created; later AMI releases don't replace it. Set Ami to
	// pin an image or move to a new one.
	Ami pulumi.StringInput `pulumi:"ami,optional"`

	// UserData is a script run on first boot.
	UserData pulumi.StringInput `pulumi:"userData,optional"`

	// RootVolumeSize is the root volume size in GiB. Default: the AMI's size.
	RootVolumeSize int `pulumi:"rootVolumeSize,optional"`

	// PublicIp gives the instance a public IPv4 address. Needs a public
	// subnet. AWS charges for public IPv4 addresses while the instance runs.
	// Adds outbound 443 to 0.0.0.0/0. Default: false.
	PublicIp bool `pulumi:"publicIp,optional"`

	// Ssm attaches AmazonSSMManagedInstanceCore so you can connect with SSM
	// Session Manager. Default: false.
	Ssm bool `pulumi:"ssm,optional"`

	// DetailedMonitoring sends CloudWatch metrics every minute instead of
	// every five. Costs about $2.10 per instance per month. Default: false.
	DetailedMonitoring bool `pulumi:"detailedMonitoring,optional"`

	// TerminationProtection blocks terminating the instance through the API
	// or console. Default: false; the component is already protected from
	// pulumi destroy. When on, replacing or destroying the instance needs it
	// turned off first.
	TerminationProtection bool `pulumi:"terminationProtection,optional"`

	Hatch map[string]map[string]interface{} `pulumi:"hatch,optional"`
}

// Ec2Instance is the Anvil-managed EC2 instance component resource.
type Ec2Instance struct {
	pulumi.ResourceState

	InstanceId      pulumi.StringOutput `pulumi:"instanceId"`
	Arn             pulumi.StringOutput `pulumi:"arn"`
	PrivateIp       pulumi.StringOutput `pulumi:"privateIp"`
	PublicIp        pulumi.StringOutput `pulumi:"publicIp"`
	RoleArn         pulumi.StringOutput `pulumi:"roleArn"`
	RoleName        pulumi.StringOutput `pulumi:"roleName"`
	SecurityGroupID pulumi.StringOutput `pulumi:"securityGroupId"`

	name string
}

func (i *Ec2Instance) Name() string {
	return i.name
}

func (i *Ec2Instance) RoleARN() pulumi.StringOutput {
	return i.RoleArn
}

func (i *Ec2Instance) Annotate(a infer.Annotator) {
	a.SetToken("aws", "Ec2Instance")
	a.Describe(&i, "An Anvil-managed EC2 instance. IMDSv2 only, an encrypted gp3 root volume, no public IP, a security group with no inbound rules, and its own instance role with no permissions until granted.")
}

// instanceConfig is the resolved, validated configuration.
type instanceConfig struct {
	instanceType string
	amiParameter string // empty when Ami is set
	egress       bool   // any outbound rule at all
	egress443    bool   // outbound 443 to the internet
}

func resolveConfig(name string, args Ec2InstanceArgs) (instanceConfig, error) {
	cfg := instanceConfig{
		instanceType: args.InstanceType,
		egress443:    args.PublicIp || args.Vpc.HasNat,
	}
	cfg.egress = cfg.egress443 || args.Vpc.AllowAllOutbound || len(args.Vpc.CIDRs) > 0
	if cfg.instanceType == "" {
		cfg.instanceType = defaultInstanceType
	}
	if !strings.Contains(cfg.instanceType, ".") {
		return cfg, fmt.Errorf("ec2 instance %q: instanceType %q is not an EC2 instance type, e.g. \"t4g.small\"", name, cfg.instanceType)
	}
	if args.Vpc.VpcId == nil {
		return cfg, fmt.Errorf("ec2 instance %q: vpc.vpcId is required", name)
	}
	if args.Vpc.SubnetId == nil && args.Vpc.PrivateSubnetIds == nil {
		return cfg, fmt.Errorf("ec2 instance %q: set vpc.subnetId or vpc.privateSubnetIds", name)
	}
	if args.RootVolumeSize < 0 {
		return cfg, fmt.Errorf("ec2 instance %q: rootVolumeSize must be positive, got %d", name, args.RootVolumeSize)
	}
	for _, rule := range args.Vpc.CIDRs {
		if len(rule.Ports) == 0 {
			return cfg, fmt.Errorf("ec2 instance %q: vpc.cidrs range %q needs at least one port", name, rule.Range)
		}
	}
	if args.Ami == nil {
		cfg.amiParameter = defaultAmiParameters[architecture(cfg.instanceType)]
	}
	return cfg, nil
}

// graviton matches Graviton (arm64) instance families: a1, and a "g" right
// after the generation number (t4g, m7g, c7gn, r8gd, x2gd, im4gn, is4gen).
// g4dn and g5 are x86 GPU families: their "g" is the family letter.
var graviton = regexp.MustCompile(`^(a1|[a-z]+[0-9]+g[a-z0-9-]*)\.`)

// architecture picks the default AMI's architecture from the instance type,
// so an x86 type never gets an arm64 AMI or the other way round.
func architecture(instanceType string) string {
	if graviton.MatchString(instanceType) {
		return "arm64"
	}
	return "x86_64"
}

// burstableFamily matches the instance families that earn CPU credits.
var burstableFamily = regexp.MustCompile(`^t[234][a-z]*\.`)

// burstable reports whether the instance type earns CPU credits (t2, t3,
// t3a, t4g). AWS launches t3 and t4g as "unlimited", which bills for
// sustained CPU above baseline; Anvil sets "standard" so cost stays flat.
func burstable(instanceType string) bool {
	return burstableFamily.MatchString(instanceType)
}

// instanceProps are the inputs for the aws:ec2/instance:Instance.
func instanceProps(physical string, cfg instanceConfig, args Ec2InstanceArgs, ami, subnetId, sgId, profile pulumi.StringInput) pulumi.Map {
	rootVolume := pulumi.Map{
		"encrypted":           pulumi.Bool(true),
		"volumeType":          pulumi.String("gp3"),
		"deleteOnTermination": pulumi.Bool(true),
	}
	if args.RootVolumeSize > 0 {
		rootVolume["volumeSize"] = pulumi.Int(args.RootVolumeSize)
	}

	props := pulumi.Map{
		"ami":                      ami,
		"instanceType":             pulumi.String(cfg.instanceType),
		"subnetId":                 subnetId,
		"vpcSecurityGroupIds":      pulumi.StringArray{sgId},
		"iamInstanceProfile":       profile,
		"associatePublicIpAddress": pulumi.Bool(args.PublicIp),
		"monitoring":               pulumi.Bool(args.DetailedMonitoring),
		"disableApiTermination":    pulumi.Bool(args.TerminationProtection),
		"metadataOptions": pulumi.Map{
			"httpEndpoint":            pulumi.String("enabled"),
			"httpTokens":              pulumi.String("required"), // IMDSv2 only
			"httpPutResponseHopLimit": pulumi.Int(1),
			"instanceMetadataTags":    pulumi.String("disabled"),
		},
		"rootBlockDevice": rootVolume,
		"tags": pulumi.StringMap{
			"Name":      pulumi.String(physical),
			"ManagedBy": pulumi.String("anvil"),
		},
	}
	if burstable(cfg.instanceType) {
		props["creditSpecification"] = pulumi.Map{"cpuCredits": pulumi.String("standard")}
	}
	if args.UserData != nil {
		props["userData"] = args.UserData
	}
	return props
}

const ec2AssumeRolePolicy = `{
	"Version": "2012-10-17",
	"Statement": [{
		"Effect": "Allow",
		"Principal": { "Service": "ec2.amazonaws.com" },
		"Action": "sts:AssumeRole"
	}]
}`

func NewEc2Instance(ctx *pulumi.Context, name string, args Ec2InstanceArgs, opts ...pulumi.ResourceOption) (*Ec2Instance, error) {
	cfg, err := resolveConfig(name, args)
	if err != nil {
		return nil, err
	}

	inst := &Ec2Instance{name: name}

	provider.NewContext(ctx)

	conf := c.New(ctx, "anvil")
	stage := conf.Require("stage")
	stageId := conf.Require("stageId")

	opts = provider.WithDefault(opts, true)

	if err := ctx.RegisterComponentResource(p.GetTypeToken(ctx), name, inst, opts...); err != nil {
		return nil, err
	}

	if args.Ssm && !cfg.egress {
		ctx.Log.Warn(fmt.Sprintf(
			"⚠ %s: ssm is on but the instance has no outbound access, so the SSM agent can't connect. "+
				"Set publicIp or vpc.hasNat, or grant it the ssm, ssmmessages and ec2messages VPC endpoints with grantEndpointAccess.", name,
		), &pulumi.LogArgs{Resource: inst})
	}

	// ── 1. Instance role and profile ───────────────────
	// No policies: the role only gets what grants add (and SSM when ssm: true).
	role := &iam.Role{}
	if err := ctx.RegisterResource("aws:iam/role:Role", name+"-role", hatch.Merge(args.Hatch["role"], pulumi.Map{
		"name":             pulumi.String(provider.PhysicalName(stage, name, "role", stageId)),
		"assumeRolePolicy": pulumi.String(ec2AssumeRolePolicy),
		"tags": pulumi.StringMap{
			"ManagedBy": pulumi.String("anvil"),
		},
	}), role, pulumi.Parent(inst)); err != nil {
		return nil, fmt.Errorf("failed to create role for ec2 instance %q: %w", name, err)
	}

	var profileDeps []pulumi.Resource
	if args.Ssm {
		ssmAttach, err := iam.NewRolePolicyAttachment(ctx, name+"-ssm", &iam.RolePolicyAttachmentArgs{
			Role:      role.Name,
			PolicyArn: pulumi.String(ssmManagedCoreArn),
		}, pulumi.Parent(inst))
		if err != nil {
			return nil, fmt.Errorf("failed to attach SSM policy to ec2 instance %q: %w", name, err)
		}
		profileDeps = append(profileDeps, ssmAttach)
	}

	profile, err := iam.NewInstanceProfile(ctx, name+"-profile", &iam.InstanceProfileArgs{
		Name: pulumi.String(provider.PhysicalName(stage, name, "profile", stageId)),
		Role: role.Name,
		Tags: pulumi.StringMap{
			"ManagedBy": pulumi.String("anvil"),
		},
	}, pulumi.Parent(inst), pulumi.DependsOn(profileDeps))
	if err != nil {
		return nil, fmt.Errorf("failed to create instance profile for %q: %w", name, err)
	}

	// ── 2. Security group ──────────────────────────────
	// No inbound rules, ever. Outbound only as declared.
	sg, err := vpcsg.CreateSecurityGroup(ctx, name, stage, stageId, args.Vpc.VpcId, inst)
	if err != nil {
		return nil, err
	}
	sgId := sg.ID().ToStringOutput()

	if args.Vpc.AllowAllOutbound {
		if err := vpcsg.AllowAllOutbound(ctx, name, sgId, inst); err != nil {
			return nil, err
		}
	}
	if cfg.egress443 {
		if err := vpcsg.AddInternetEgressRule(ctx, name+"-https", sgId, 443, 443, inst); err != nil {
			return nil, err
		}
	}
	for _, rule := range args.Vpc.CIDRs {
		for _, port := range rule.Ports {
			ruleName := fmt.Sprintf("%s-cidr-%s-%d", name, sanitizeCIDR(rule.Range), port)
			if err := vpcsg.AddCIDREgressRule(ctx, ruleName, sgId, rule.Range, port, port, inst); err != nil {
				return nil, err
			}
		}
	}

	// ── 3. AMI ─────────────────────────────────────────
	ami := args.Ami
	var instanceOpts []pulumi.ResourceOption
	if ami == nil {
		param, err := ssm.LookupParameter(ctx, &ssm.LookupParameterArgs{Name: cfg.amiParameter}, pulumi.Parent(inst))
		if err != nil {
			return nil, fmt.Errorf("ec2 instance %q: failed to read AMI parameter %s: %w", name, cfg.amiParameter, err)
		}
		ami = pulumi.String(param.Value)
		// The parameter moves to a new AMI every few weeks; don't replace an
		// instance because of it.
		instanceOpts = append(instanceOpts, pulumi.IgnoreChanges([]string{"ami"}))
	}

	// ── 4. Instance ────────────────────────────────────
	subnetId := args.Vpc.SubnetId
	if subnetId == nil {
		subnetId = args.Vpc.PrivateSubnetIds.ToStringArrayOutput().Index(pulumi.Int(0))
	}

	physical := provider.PhysicalName(stage, name, "instance", stageId)
	props := hatch.Merge(args.Hatch["ec2Instance"], instanceProps(physical, cfg, args, ami, subnetId, sgId, profile.Name))
	res := &ec2.Instance{}
	instanceOpts = append(instanceOpts, pulumi.Parent(inst))
	if err := ctx.RegisterResource("aws:ec2/instance:Instance", name, props, res, instanceOpts...); err != nil {
		return nil, fmt.Errorf("failed to create ec2 instance %q: %w", name, err)
	}

	// ── 5. Wire outputs ────────────────────────────────
	inst.InstanceId = res.ID().ToStringOutput()
	inst.Arn = res.Arn
	inst.PrivateIp = res.PrivateIp
	inst.PublicIp = res.PublicIp
	inst.RoleArn = role.Arn
	inst.RoleName = role.Name
	inst.SecurityGroupID = sgId

	ctx.RegisterResourceOutputs(inst, pulumi.Map{
		"instanceId":      inst.InstanceId,
		"arn":             res.Arn,
		"privateIp":       res.PrivateIp,
		"publicIp":        res.PublicIp,
		"roleArn":         role.Arn,
		"roleName":        role.Name,
		"securityGroupId": sgId,
	})

	return inst, nil
}

func sanitizeCIDR(cidr string) string {
	return strings.NewReplacer(".", "-", "/", "-", ":", "-").Replace(cidr)
}
