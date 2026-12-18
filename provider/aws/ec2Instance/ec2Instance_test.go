package ec2instance

import (
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func baseArgs() Ec2InstanceArgs {
	return Ec2InstanceArgs{
		InstanceType: "t4g.small",
		Vpc: Ec2InstanceVpcArgs{
			VpcId:            pulumi.String("vpc-1"),
			PrivateSubnetIds: pulumi.StringArray{pulumi.String("subnet-a"), pulumi.String("subnet-b")},
			HasNat:           true,
		},
	}
}

func wantErr(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want it to contain %q", err, want)
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Ec2InstanceArgs)
		want   string
	}{
		{"minimum is valid", func(a *Ec2InstanceArgs) {}, ""},
		{"instanceType required", func(a *Ec2InstanceArgs) { a.InstanceType = "" }, "instanceType is required"},
		{"not an instance type", func(a *Ec2InstanceArgs) { a.InstanceType = "large" }, "is not an EC2 instance type"},
		{"bad port", func(a *Ec2InstanceArgs) { a.Ports = []int{0} }, "is not a TCP port"},
		{"patching needs ssm", func(a *Ec2InstanceArgs) {
			a.Patching = &Ec2InstancePatchingArgs{Method: "scan", Schedule: &Ec2InstanceScheduleArgs{Cron: "0 3 ? * SUN *"}}
		}, "set ssm: { enabled: true }"},
		{"deployment needs scaling", func(a *Ec2InstanceArgs) { a.Deployment = &Ec2InstanceDeploymentArgs{} }, "deployment only applies with scaling"},
		{"imds hatch needs justification", func(a *Ec2InstanceArgs) {
			a.Hatch = map[string]map[string]interface{}{"ec2Instance": {"metadataOptions": map[string]interface{}{"httpTokens": "optional"}}}
		}, "imdsV1: { justification"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := baseArgs()
			tt.mutate(&args)
			wantErr(t, Validate("app", args), tt.want)
		})
	}
}

// The secure defaults: IMDSv2 only with hop limit 1, encrypted gp3 root, no
// public IP, no detailed monitoring, no termination protection (it blocks
// replacements), and standard CPU credits on burstable types.
func TestInstancePropsSecureDefaults(t *testing.T) {
	args := baseArgs()
	s := pulumi.String("x")
	props := instanceProps("dev-app-instance-abc", args, s, s, s, s, nil)

	meta := props["metadataOptions"].(pulumi.Map)
	if meta["httpTokens"] != pulumi.String("required") || meta["httpPutResponseHopLimit"] != pulumi.Int(1) {
		t.Errorf("metadataOptions = %v, want IMDSv2 required with hop limit 1", meta)
	}
	root := props["rootBlockDevice"].(pulumi.Map)
	if root["encrypted"] != pulumi.Bool(true) || root["volumeType"] != pulumi.String("gp3") {
		t.Errorf("rootBlockDevice = %v, want encrypted gp3", root)
	}
	if _, ok := root["volumeSize"]; ok {
		t.Error("volumeSize must be unset so the AMI's size is used")
	}
	if _, ok := root["kmsKeyId"]; ok {
		t.Error("kmsKeyId must be unset without encryption, so aws/ebs is used")
	}
	for key, want := range map[string]pulumi.Input{
		"associatePublicIpAddress": pulumi.Bool(false),
		"monitoring":               pulumi.Bool(false),
		"disableApiTermination":    pulumi.Bool(false),
	} {
		if props[key] != want {
			t.Errorf("%s = %v, want %v", key, props[key], want)
		}
	}
	if credits := props["creditSpecification"].(pulumi.Map)["cpuCredits"]; credits != pulumi.String("standard") {
		t.Errorf("cpuCredits = %v, want standard", credits)
	}
	if _, ok := props["instanceMarketOptions"]; ok {
		t.Error("on-demand by default")
	}

	args.InstanceType = "m7g.large"
	if _, ok := instanceProps("n", args, s, s, s, s, nil)["creditSpecification"]; ok {
		t.Error("creditSpecification must only be set on burstable types")
	}
}

func TestInstancePropsOptions(t *testing.T) {
	args := baseArgs()
	args.Storage = &Ec2InstanceStorageArgs{Root: &Ec2InstanceRootVolumeArgs{Size: 40}}
	args.Spot = &Ec2InstanceSpotArgs{Enabled: true, OnInterruption: "hibernate"}
	args.ImdsV1 = &Ec2InstanceImdsV1Args{Justification: "vendor agent"}
	s := pulumi.String("x")
	props := instanceProps("n", args, s, s, s, s, pulumi.String("arn:key"))

	root := props["rootBlockDevice"].(pulumi.Map)
	if root["volumeSize"] != pulumi.Int(40) || root["kmsKeyId"] != pulumi.String("arn:key") {
		t.Errorf("rootBlockDevice = %v, want 40 GiB with the key", root)
	}
	if props["hibernation"] != pulumi.Bool(true) {
		t.Error("hibernate needs hibernation on")
	}
	spot := props["instanceMarketOptions"].(pulumi.Map)["spotOptions"].(pulumi.Map)
	if spot["spotInstanceType"] != pulumi.String("persistent") || spot["instanceInterruptionBehavior"] != pulumi.String("hibernate") {
		t.Errorf("spotOptions = %v", spot)
	}
	if props["tags"].(pulumi.StringMap)[imdsV1Tag] != pulumi.String("vendor agent") {
		t.Error("the imdsV1 justification must be tagged")
	}
}
