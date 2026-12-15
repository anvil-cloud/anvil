package ec2instance

import (
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func TestResolveConfig(t *testing.T) {
	vpc := Ec2InstanceVpcArgs{VpcId: pulumi.String("vpc-1"), SubnetId: pulumi.String("subnet-1")}
	arm := defaultAmiParameters["arm64"]
	tests := []struct {
		name    string
		args    Ec2InstanceArgs
		want    instanceConfig
		wantErr string
	}{
		{"defaults", Ec2InstanceArgs{Vpc: vpc}, instanceConfig{"t4g.nano", arm, false, false}, ""},
		{"explicit ami skips the parameter", Ec2InstanceArgs{Vpc: vpc, Ami: pulumi.String("ami-1")}, instanceConfig{"t4g.nano", "", false, false}, ""},
		{"public ip opens 443 out", Ec2InstanceArgs{Vpc: vpc, PublicIp: true}, instanceConfig{"t4g.nano", arm, true, true}, ""},
		{"nat opens 443 out", Ec2InstanceArgs{Vpc: Ec2InstanceVpcArgs{VpcId: vpc.VpcId, SubnetId: vpc.SubnetId, HasNat: true}}, instanceConfig{"t4g.nano", arm, true, true}, ""},
		{"cidr rule is egress", Ec2InstanceArgs{Vpc: Ec2InstanceVpcArgs{VpcId: vpc.VpcId, SubnetId: vpc.SubnetId, CIDRs: []Ec2InstanceVpcCidrArgs{{Range: "10.0.0.0/8", Ports: []int{5432}}}}}, instanceConfig{"t4g.nano", arm, true, false}, ""},
		{"subnet from the vpc's list", Ec2InstanceArgs{Vpc: Ec2InstanceVpcArgs{VpcId: vpc.VpcId, PrivateSubnetIds: pulumi.StringArray{pulumi.String("subnet-a")}}}, instanceConfig{"t4g.nano", arm, false, false}, ""},
		{"not an instance type", Ec2InstanceArgs{Vpc: vpc, InstanceType: "large"}, instanceConfig{}, "is not an EC2 instance type"},
		{"no vpc id", Ec2InstanceArgs{Vpc: Ec2InstanceVpcArgs{SubnetId: vpc.SubnetId}}, instanceConfig{}, "vpc.vpcId is required"},
		{"no subnet", Ec2InstanceArgs{Vpc: Ec2InstanceVpcArgs{VpcId: vpc.VpcId}}, instanceConfig{}, "set vpc.subnetId or vpc.privateSubnetIds"},
		{"negative volume", Ec2InstanceArgs{Vpc: vpc, RootVolumeSize: -1}, instanceConfig{}, "rootVolumeSize must be positive"},
		{"cidr without ports", Ec2InstanceArgs{Vpc: Ec2InstanceVpcArgs{VpcId: vpc.VpcId, SubnetId: vpc.SubnetId, CIDRs: []Ec2InstanceVpcCidrArgs{{Range: "10.0.0.0/8"}}}}, instanceConfig{}, "needs at least one port"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveConfig("app", tt.args)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("config = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// The default AMI must match the instance type's architecture, and only the
// families that earn CPU credits get "standard" credits.
func TestInstanceFamilies(t *testing.T) {
	tests := []struct {
		instanceType string
		arch         string
		burstable    bool
	}{
		{"t4g.nano", "arm64", true},
		{"t3.micro", "x86_64", true},
		{"t3a.small", "x86_64", true},
		{"t2.micro", "x86_64", true},
		{"m7g.large", "arm64", false},
		{"c7gn.xlarge", "arm64", false},
		{"r8gd.large", "arm64", false},
		{"im4gn.large", "arm64", false},
		{"a1.medium", "arm64", false},
		{"m7i.large", "x86_64", false},
		{"g4dn.xlarge", "x86_64", false},
		{"g5g.xlarge", "arm64", false},
		{"trn1.2xlarge", "x86_64", false},
		{"trn2.48xlarge", "x86_64", false},
	}
	for _, tt := range tests {
		t.Run(tt.instanceType, func(t *testing.T) {
			if got := architecture(tt.instanceType); got != tt.arch {
				t.Errorf("architecture = %s, want %s", got, tt.arch)
			}
			if got := burstable(tt.instanceType); got != tt.burstable {
				t.Errorf("burstable = %v, want %v", got, tt.burstable)
			}
		})
	}
}

// The secure defaults: IMDSv2 only with hop limit 1, encrypted gp3 root, no
// public IP, no detailed monitoring, no termination protection (it blocks
// replacements), and standard CPU credits on burstable types.
func TestInstancePropsSecureDefaults(t *testing.T) {
	args := Ec2InstanceArgs{}
	cfg := instanceConfig{instanceType: "t4g.nano"}
	s := pulumi.String("x")
	props := instanceProps("dev-app-instance-abc", cfg, args, s, s, s, s)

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

	nonBurstable := instanceProps("n", instanceConfig{instanceType: "m7g.large"}, args, s, s, s, s)
	if _, ok := nonBurstable["creditSpecification"]; ok {
		t.Error("creditSpecification must only be set on burstable types")
	}
}
