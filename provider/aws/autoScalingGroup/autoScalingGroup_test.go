package autoscalinggroup

import (
	"strings"
	"testing"

	ec2instance "github.com/anvil-cloud/anvil/provider/aws/ec2Instance"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func baseArgs() AutoScalingGroupArgs {
	return AutoScalingGroupArgs{
		InstanceType: "t4g.small",
		Vpc: ec2instance.Ec2InstanceVpcArgs{
			VpcId:            pulumi.String("vpc-1"),
			PrivateSubnetIds: pulumi.StringArray{pulumi.String("subnet-a"), pulumi.String("subnet-b")},
			HasNat:           true,
		},
		Min: 2,
		Max: 4,
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*AutoScalingGroupArgs)
		want   string
	}{
		{"minimum is valid", func(a *AutoScalingGroupArgs) {}, ""},
		{"subnets instead of the vpc's list", func(a *AutoScalingGroupArgs) {
			a.Vpc.PrivateSubnetIds = nil
			a.Subnets = pulumi.StringArray{pulumi.String("subnet-a")}
		}, ""},
		{"no subnets at all", func(a *AutoScalingGroupArgs) { a.Vpc.PrivateSubnetIds = nil }, "privateSubnetIds"},
		{"subnetId is for one box", func(a *AutoScalingGroupArgs) { a.Vpc.SubnetId = pulumi.String("subnet-a") }, "use subnets"},
		{"min over max, in flat terms", func(a *AutoScalingGroupArgs) { a.Min = 5 }, `auto scaling group "web": min (5) is more than max (4)`},
		{"data volume", func(a *AutoScalingGroupArgs) {
			a.Storage = &ec2instance.Ec2InstanceStorageArgs{Data: &ec2instance.Ec2InstanceDataVolumeArgs{Size: 10}}
		}, "storage.data can't be used on a group"},
		{"spot interruption", func(a *AutoScalingGroupArgs) {
			a.Spot = &ec2instance.Ec2InstanceSpotArgs{Enabled: true, OnInterruption: "stop"}
		}, "onInterruption doesn't apply on a group"},
		{"fallback other arch", func(a *AutoScalingGroupArgs) { a.FallbackTypes = []string{"t3.small"} }, "fallbackTypes: t3.small"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := baseArgs()
			tt.mutate(&args)
			err := Validate("web", args)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "scaling.") || strings.Contains(err.Error(), "ec2 instance") {
				t.Errorf("error %q uses Ec2Instance terms", err)
			}
		})
	}
}

// Every size field lands in Ec2Instance's scaling block.
func TestInstanceArgs(t *testing.T) {
	a := baseArgs()
	a.CpuTarget = 60
	a.MaxLifetime = 14
	a.FallbackTypes = []string{"m7g.medium"}
	got := instanceArgs(a).Scaling
	if got.Min != 2 || got.Max != 4 || got.CpuTarget != 60 || got.MaxLifetime != 14 || len(got.FallbackTypes) != 1 {
		t.Errorf("scaling = %+v", got)
	}
}
