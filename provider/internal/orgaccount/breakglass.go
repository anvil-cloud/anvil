package orgaccount

// Break glass: OrganizationAccountAccessRole in every member account,
// trusting only the emergency account's break-glass-* users signed in with
// MFA. Org creates it; people never use it day to day.
// Design: contributing/design/org/02-break-glass.md.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/smithy-go"
)

// BreakGlassUserPrefix names the hand-made users in the emergency account.
const BreakGlassUserPrefix = "break-glass-"

// AccessRoleTrust lets only emergencyID's break-glass-* users, signed in
// with MFA, assume the role. Nothing in management matches.
func AccessRoleTrust(emergencyID string) (string, error) {
	doc := map[string]any{
		"Version": "2012-10-17",
		"Statement": []map[string]any{{
			"Sid":       "BreakGlassOnly",
			"Effect":    "Allow",
			"Principal": map[string]any{"AWS": fmt.Sprintf("arn:aws:iam::%s:root", emergencyID)},
			"Action":    "sts:AssumeRole",
			"Condition": map[string]any{
				"ArnLike": map[string]any{"aws:PrincipalArn": fmt.Sprintf("arn:aws:iam::%s:user/%s*", emergencyID, BreakGlassUserPrefix)},
				"Bool":    map[string]any{"aws:MultiFactorAuthPresent": "true"},
			},
		}},
	}
	data, err := json.Marshal(doc)
	return string(data), err
}

// EnsureAccessRole creates OrganizationAccountAccessRole in the account
// (member is config inside it), or resets its trust to break glass only, and
// makes sure it's admin.
func EnsureAccessRole(ctx context.Context, member aws.Config, id, emergencyID string) error {
	trust, err := AccessRoleTrust(emergencyID)
	if err != nil {
		return err
	}
	client := iam.NewFromConfig(member)
	_, err = client.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(AccessRole)})
	var missing *iamtypes.NoSuchEntityException
	switch {
	case errors.As(err, &missing):
		if _, err := client.CreateRole(ctx, &iam.CreateRoleInput{
			RoleName:                 aws.String(AccessRole),
			AssumeRolePolicyDocument: aws.String(trust),
			Description:              aws.String("Break glass. Managed by anvil org; only the emergency account's break-glass-* users with MFA can assume it."),
			Tags:                     []iamtypes.Tag{{Key: aws.String(TagManaged), Value: aws.String("true")}},
		}); err != nil {
			return fmt.Errorf("account %s: creating %s: %w", id, AccessRole, err)
		}
	case err != nil:
		return fmt.Errorf("account %s: reading %s: %w", id, AccessRole, err)
	default:
		if _, err := client.UpdateAssumeRolePolicy(ctx, &iam.UpdateAssumeRolePolicyInput{
			RoleName:       aws.String(AccessRole),
			PolicyDocument: aws.String(trust),
		}); err != nil {
			return fmt.Errorf("account %s: setting %s trust to break glass: %w", id, AccessRole, err)
		}
	}
	if _, err := client.AttachRolePolicy(ctx, &iam.AttachRolePolicyInput{
		RoleName:  aws.String(AccessRole),
		PolicyArn: aws.String(adminPolicy),
	}); err != nil {
		return fmt.Errorf("account %s: attaching AdministratorAccess to %s: %w", id, AccessRole, err)
	}
	return nil
}

// DeleteDefaultVPCs removes the default VPC (and its subnets and internet
// gateway) in every region enabled for the account, so the emergency account
// holds nothing. Regions an SCP denies are skipped and reported: nothing can
// use a VPC there anyway. Returns one note per region it couldn't clean.
func DeleteDefaultVPCs(ctx context.Context, member aws.Config) ([]string, error) {
	regions, err := ec2.NewFromConfig(member).DescribeRegions(ctx, &ec2.DescribeRegionsInput{})
	if err != nil {
		return nil, fmt.Errorf("listing regions: %w", err)
	}
	var notes []string
	for _, r := range regions.Regions {
		region := aws.ToString(r.RegionName)
		cfg := member.Copy()
		cfg.Region = region
		if err := deleteDefaultVPC(ctx, ec2.NewFromConfig(cfg)); err != nil {
			if denied(err) {
				notes = append(notes, fmt.Sprintf("%s: denied by an SCP (no VPC can be used there either)", region))
				continue
			}
			return notes, fmt.Errorf("%s: %w", region, err)
		}
	}
	return notes, nil
}

func deleteDefaultVPC(ctx context.Context, client *ec2.Client) error {
	vpcs, err := client.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{
		Filters: []ec2types.Filter{{Name: aws.String("isDefault"), Values: []string{"true"}}},
	})
	if err != nil {
		return err
	}
	for _, v := range vpcs.Vpcs {
		id := v.VpcId
		igws, err := client.DescribeInternetGateways(ctx, &ec2.DescribeInternetGatewaysInput{
			Filters: []ec2types.Filter{{Name: aws.String("attachment.vpc-id"), Values: []string{aws.ToString(id)}}},
		})
		if err != nil {
			return err
		}
		for _, g := range igws.InternetGateways {
			if _, err := client.DetachInternetGateway(ctx, &ec2.DetachInternetGatewayInput{InternetGatewayId: g.InternetGatewayId, VpcId: id}); err != nil {
				return err
			}
			if _, err := client.DeleteInternetGateway(ctx, &ec2.DeleteInternetGatewayInput{InternetGatewayId: g.InternetGatewayId}); err != nil {
				return err
			}
		}
		subnets, err := client.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{
			Filters: []ec2types.Filter{{Name: aws.String("vpc-id"), Values: []string{aws.ToString(id)}}},
		})
		if err != nil {
			return err
		}
		for _, s := range subnets.Subnets {
			if _, err := client.DeleteSubnet(ctx, &ec2.DeleteSubnetInput{SubnetId: s.SubnetId}); err != nil {
				return err
			}
		}
		// The default security group, route table and network ACL go with the VPC.
		if _, err := client.DeleteVpc(ctx, &ec2.DeleteVpcInput{VpcId: id}); err != nil {
			return err
		}
	}
	return nil
}

// denied reports an authorization failure (an SCP, or a region not enabled).
func denied(err error) bool {
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	code := apiErr.ErrorCode()
	return code == "UnauthorizedOperation" || code == "AccessDenied" || code == "AccessDeniedException" ||
		code == "AuthFailure" || strings.HasPrefix(code, "OptInRequired")
}
