package ec2instance

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ebs"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ec2"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/servicequotas"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ssm"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Preview-only lookups. Every function here only reads, and a failed lookup
// never blocks a deploy: it is skipped (or becomes a warning) so missing
// read permissions or a first deploy behave like "nothing to compare with".

// existingInstance is what the instance looked like before this deploy.
type existingInstance struct {
	id               string
	instanceType     string
	ami              string
	availabilityZone string
	rootSize         int
	rootKmsKeyArn    string
}

// lookupExistingInstance finds the instance this component created on an
// earlier deploy, by its Name tag. Nil on a first deploy.
func lookupExistingInstance(ctx *pulumi.Context, physical string, parent pulumi.Resource) *existingInstance {
	res, err := ec2.LookupInstance(ctx, &ec2.LookupInstanceArgs{
		Filters: []ec2.GetInstanceFilter{
			{Name: "tag:Name", Values: []string{physical}},
			{Name: "instance-state-name", Values: []string{"pending", "running", "stopping", "stopped"}},
		},
	}, pulumi.Parent(parent))
	if err != nil || res == nil {
		return nil
	}
	e := &existingInstance{
		id:               res.Id,
		instanceType:     res.InstanceType,
		ami:              res.Ami,
		availabilityZone: res.AvailabilityZone,
	}
	if len(res.RootBlockDevices) > 0 {
		e.rootSize = res.RootBlockDevices[0].VolumeSize
		e.rootKmsKeyArn = res.RootBlockDevices[0].KmsKeyId
	}
	return e
}

// existingVolume is the data volume from an earlier deploy.
type existingVolume struct {
	size             int
	availabilityZone string
}

func lookupExistingVolume(ctx *pulumi.Context, physical string, parent pulumi.Resource) *existingVolume {
	res, err := ebs.LookupVolume(ctx, &ebs.LookupVolumeArgs{
		Filters: []ebs.GetVolumeFilter{{Name: "tag:Name", Values: []string{physical}}},
	}, pulumi.Parent(parent))
	if err != nil || res == nil {
		return nil
	}
	return &existingVolume{size: res.Size, availabilityZone: res.AvailabilityZone}
}

// imageInfo is what Anvil needs from an AMI: its root device and size.
type imageInfo struct {
	rootDeviceName string
	rootSize       int
}

// lookupImage reads an AMI's root device. Nil when it can't be read.
func lookupImage(ctx *pulumi.Context, amiID string, parent pulumi.Resource) *imageInfo {
	if amiID == "" {
		return nil
	}
	res, err := ec2.LookupAmi(ctx, &ec2.LookupAmiArgs{
		Filters: []ec2.GetAmiFilter{{Name: "image-id", Values: []string{amiID}}},
	}, pulumi.Parent(parent))
	if err != nil || res == nil {
		return nil
	}
	info := &imageInfo{rootDeviceName: res.RootDeviceName}
	for _, m := range res.BlockDeviceMappings {
		if m.DeviceName == res.RootDeviceName {
			info.rootSize, _ = strconv.Atoi(m.Ebs["volume_size"])
		}
	}
	return info
}

// instanceTypeInfo is the capacity of an instance type.
type instanceTypeInfo struct {
	vcpus                int
	memoryMiB            int
	hibernationSupported bool
}

func lookupInstanceType(ctx *pulumi.Context, instanceType string, parent pulumi.Resource) *instanceTypeInfo {
	res, err := ec2.GetInstanceType(ctx, &ec2.GetInstanceTypeArgs{InstanceType: instanceType}, pulumi.Parent(parent))
	if err != nil || res == nil {
		return nil
	}
	return &instanceTypeInfo{
		vcpus:                res.DefaultVcpus,
		memoryMiB:            res.MemorySize,
		hibernationSupported: res.HibernationSupported,
	}
}

// warnBehindLatest is the default for patching (item 2): with no patching
// set, preview says when the instance runs an older AL2023 than the latest.
func warnBehindLatest(ctx *pulumi.Context, name string, existing *existingInstance, img image, args Ec2InstanceArgs, parent pulumi.Resource) {
	if existing == nil || !img.isDefault() || args.Patching != nil || existing.ami == img.latest {
		return
	}
	warn(ctx, parent, fmt.Sprintf("%s: runs an older Amazon Linux 2023 image (%s; latest is %s). "+
		"Patching is yours: set patching, update it over SSM, or set ami to move to the new image.", name, existing.ami, img.latest))
}

// warnAccountSettings notes account-wide settings that weaken EC2 defaults.
// An App never changes them (several projects can share an account); an
// Anvil Org enforces them with guardrails.
func warnAccountSettings(ctx *pulumi.Context, name string, parent pulumi.Resource) {
	if res, err := ebs.LookupEncryptionByDefault(ctx, &ebs.LookupEncryptionByDefaultArgs{}, pulumi.Parent(parent)); err == nil && res != nil && !res.Enabled {
		warn(ctx, parent, fmt.Sprintf("%s: EBS encryption by default is off in this account (Security Hub EC2.7). "+
			"Anvil encrypts its own volumes; volumes made outside Anvil may not be.", name))
	}
	if res, err := ec2.LookupSerialConsoleAccess(ctx, &ec2.LookupSerialConsoleAccessArgs{}, pulumi.Parent(parent)); err == nil && res != nil && res.Enabled {
		warn(ctx, parent, fmt.Sprintf("%s: EC2 serial console access is on in this account; it bypasses SSM session controls.", name))
	}
}

// standardQuotaCode is "Running On-Demand Standard (A, C, D, H, I, M, R, T, Z)
// instances", counted in vCPUs per Region.
const standardQuotaCode = "L-1216C47A"

// warnVcpuQuota warns when a group's peak during a rollout won't fit the
// account's on-demand vCPU quota (5 in a new account). Other running
// instances also count, so this is a lower bound.
func warnVcpuQuota(ctx *pulumi.Context, name string, peakBoxes int, info *instanceTypeInfo, parent pulumi.Resource) {
	if info == nil || info.vcpus == 0 || peakBoxes == 0 {
		return
	}
	res, err := servicequotas.LookupServiceQuota(ctx, &servicequotas.LookupServiceQuotaArgs{
		ServiceCode: "ec2",
		QuotaCode:   strPtr(standardQuotaCode),
	}, pulumi.Parent(parent))
	if err != nil || res == nil {
		return
	}
	peak := peakBoxes * info.vcpus
	if float64(peak) > res.Value {
		warn(ctx, parent, fmt.Sprintf("%s: a rollout can run %d boxes (%d vCPUs), more than this account's on-demand vCPU quota (%d). "+
			"The rollout would fail partway and roll back. Request a quota increase (%s) or lower deployment.maxHealthy.",
			name, peakBoxes, peak, int(math.Floor(res.Value)), standardQuotaCode))
	}
}

// sessionLoggingDestination reads where the account's Session Manager
// preferences send session logs. Empty when logging is off or unreadable.
func sessionLoggingDestination(ctx *pulumi.Context, parent pulumi.Resource) string {
	doc, err := ssm.LookupDocument(ctx, &ssm.LookupDocumentArgs{
		Name:           "SSM-SessionManagerRunShell",
		DocumentFormat: strPtr("JSON"),
	}, pulumi.Parent(parent))
	if err != nil || doc == nil {
		return ""
	}
	var content struct {
		Inputs struct {
			S3BucketName           string `json:"s3BucketName"`
			CloudWatchLogGroupName string `json:"cloudWatchLogGroupName"`
		} `json:"inputs"`
	}
	if json.Unmarshal([]byte(doc.Content), &content) != nil {
		return ""
	}
	switch {
	case content.Inputs.CloudWatchLogGroupName != "":
		return "log group " + content.Inputs.CloudWatchLogGroupName
	case content.Inputs.S3BucketName != "":
		return "bucket " + content.Inputs.S3BucketName
	}
	return ""
}

func warn(ctx *pulumi.Context, parent pulumi.Resource, msg string) {
	_ = ctx.Log.Warn("⚠ "+msg, &pulumi.LogArgs{Resource: parent})
}

func info(ctx *pulumi.Context, parent pulumi.Resource, msg string) {
	_ = ctx.Log.Info(msg, &pulumi.LogArgs{Resource: parent})
}

func strPtr(s string) *string { return &s }
