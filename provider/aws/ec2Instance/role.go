package ec2instance

import (
	"encoding/json"
	"fmt"

	"github.com/anvil-cloud/anvil/provider/internal/hatch"
	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

const ec2AssumeRolePolicy = `{
	"Version": "2012-10-17",
	"Statement": [{
		"Effect": "Allow",
		"Principal": { "Service": "ec2.amazonaws.com" },
		"Action": "sts:AssumeRole"
	}]
}`

// instanceRole is the role the instance runs as, and its profile.
type instanceRole struct {
	role    *iam.Role
	profile *iam.InstanceProfile
}

// createRole makes the instance role with no permissions (grants,
// permissions, ssm and patching add them) and the instance profile. Unless
// pinCredentials is false, the role also gets a Deny that stops its
// credentials working anywhere but from this VPC or its NAT addresses.
func createRole(ctx *pulumi.Context, name, stage, stageId string, args Ec2InstanceArgs, parent pulumi.Resource) (*instanceRole, error) {
	role := &iam.Role{}
	if err := ctx.RegisterResource("aws:iam/role:Role", name+"-role", hatch.Merge(args.Hatch["role"], pulumi.Map{
		"name":             pulumi.String(provider.PhysicalName(stage, name, "role", stageId)),
		"assumeRolePolicy": pulumi.String(ec2AssumeRolePolicy),
		"tags":             pulumi.StringMap{"ManagedBy": pulumi.String("anvil")},
	}), role, pulumi.Parent(parent)); err != nil {
		return nil, fmt.Errorf("failed to create role for ec2 instance %q: %w", name, err)
	}

	var deps []pulumi.Resource
	if pinCredentials(args) {
		pin, err := iam.NewRolePolicy(ctx, name+"-pin-credentials", &iam.RolePolicyArgs{
			Role:   role.Name,
			Policy: pinPolicy(args.Vpc.NatPublicIps),
		}, pulumi.Parent(parent))
		if err != nil {
			return nil, fmt.Errorf("failed to create credential pinning policy for %q: %w", name, err)
		}
		deps = append(deps, pin)
	} else {
		warn(ctx, parent, fmt.Sprintf("%s: pinCredentials is false. The instance's credentials work from anywhere if stolen "+
			"(e.g. through SSRF or a compromised dependency).", name))
	}

	profile, err := iam.NewInstanceProfile(ctx, name+"-profile", &iam.InstanceProfileArgs{
		Name: pulumi.String(provider.PhysicalName(stage, name, "profile", stageId)),
		Role: role.Name,
		Tags: pulumi.StringMap{"ManagedBy": pulumi.String("anvil")},
	}, pulumi.Parent(parent), pulumi.DependsOn(deps))
	if err != nil {
		return nil, fmt.Errorf("failed to create instance profile for %q: %w", name, err)
	}
	return &instanceRole{role: role, profile: profile}, nil
}

func pinCredentials(args Ec2InstanceArgs) bool {
	return args.PinCredentials == nil || *args.PinCredentials
}

// pinPolicy denies every action made with the instance's credentials unless
// the request comes from the instance's own VPC (through a VPC endpoint) or
// from one of the VPC's NAT addresses (public endpoints through NAT).
//
//   - aws:SourceVpc is only present on requests through a VPC endpoint;
//     StringNotEquals matches when it's missing, so NAT traffic is decided by
//     the IP condition alone.
//   - Both conditions sit in one block, so the Deny applies only when neither
//     matches: a stolen credential used anywhere else.
//   - ec2:SourceInstanceARN is only on instance credentials, so the Deny
//     never touches other sessions of this role.
//   - aws:ViaAWSService exempts calls an AWS service makes on the instance's
//     behalf (e.g. EBS using KMS).
func pinPolicy(natPublicIps pulumi.StringArrayInput) pulumi.StringOutput {
	var ips pulumi.StringArrayOutput
	if natPublicIps != nil {
		ips = natPublicIps.ToStringArrayOutput()
	} else {
		ips = pulumi.StringArray{}.ToStringArrayOutput()
	}
	return ips.ApplyT(func(ips []string) (string, error) {
		return pinPolicyDocument(ips)
	}).(pulumi.StringOutput)
}

func pinPolicyDocument(natPublicIps []string) (string, error) {
	condition := map[string]interface{}{
		"StringNotEquals": map[string]string{"aws:SourceVpc": "${aws:EC2InstanceSourceVPC}"},
		"Null":            map[string]string{"ec2:SourceInstanceARN": "false"},
		"BoolIfExists":    map[string]string{"aws:ViaAWSService": "false"},
	}
	if len(natPublicIps) > 0 {
		cidrs := make([]string, len(natPublicIps))
		for i, ip := range natPublicIps {
			cidrs[i] = ip + "/32"
		}
		condition["NotIpAddress"] = map[string][]string{"aws:SourceIp": cidrs}
	}
	b, err := json.Marshal(map[string]interface{}{
		"Version": "2012-10-17",
		"Statement": []map[string]interface{}{{
			"Sid":       "PinInstanceCredentials",
			"Effect":    "Deny",
			"Action":    "*",
			"Resource":  "*",
			"Condition": condition,
		}},
	})
	if err != nil {
		return "", fmt.Errorf("failed to marshal credential pinning policy: %w", err)
	}
	return string(b), nil
}
