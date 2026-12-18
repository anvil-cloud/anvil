package ec2instance

import (
	"encoding/json"
	"fmt"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/kms"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Ec2InstanceEncryptionArgs picks the KMS key for the instance's volumes.
// Exactly one of kmsKeyArn or createKey. Omit encryption to use the AWS
// managed key (aws/ebs).
type Ec2InstanceEncryptionArgs struct {
	// KmsKeyArn is a key you manage. Anvil never edits its policy: with
	// scaling, preview says what to add for Auto Scaling.
	KmsKeyArn pulumi.StringInput `pulumi:"kmsKeyArn,optional"`

	// CreateKey creates a customer managed key for this instance: rotation
	// on, alias alias/anvil/<stage>/<name>-<stageId>, usable only by this account, 30
	// day deletion window. About $1/month.
	CreateKey bool `pulumi:"createKey,optional"`
}

func validateEncryption(name string, enc *Ec2InstanceEncryptionArgs) error {
	if enc == nil {
		return nil
	}
	if (enc.KmsKeyArn != nil) == enc.CreateKey {
		return fmt.Errorf("ec2 instance %q: encryption needs exactly one of kmsKeyArn or createKey; omit encryption to use aws/ebs", name)
	}
	return nil
}

// autoScalingRoleName is the service-linked role Auto Scaling launches
// instances with. It needs the key to launch with encrypted volumes.
const autoScalingRoleName = "AWSServiceRoleForAutoScaling"

// resolveKey returns the key for the volumes, creating it when asked. Empty
// (nil) means aws/ebs. scaling says whether Auto Scaling launches the boxes.
func resolveKey(ctx *pulumi.Context, name, stage, stageId string, enc *Ec2InstanceEncryptionArgs, scaling bool, parent pulumi.Resource) (pulumi.StringInput, error) {
	if enc == nil {
		return nil, nil
	}
	if enc.KmsKeyArn != nil {
		if scaling {
			warn(ctx, parent, fmt.Sprintf("%s: Auto Scaling launches these boxes with role %s, which needs access to encryption.kmsKeyArn. "+
				"Anvil doesn't edit keys it didn't create: add it to the key policy (kms:Encrypt, Decrypt, ReEncrypt*, GenerateDataKey*, DescribeKey, "+
				"and kms:CreateGrant with kms:GrantIsForAWSResource), or launches will fail.", name, autoScalingRoleName))
		}
		return enc.KmsKeyArn, nil
	}

	caller, err := aws.GetCallerIdentity(ctx, &aws.GetCallerIdentityArgs{}, pulumi.Parent(parent))
	if err != nil {
		return nil, fmt.Errorf("ec2 instance %q: failed to read the account ID for the key policy: %w", name, err)
	}
	partition, err := aws.GetPartition(ctx, &aws.GetPartitionArgs{}, pulumi.Parent(parent))
	if err != nil {
		return nil, fmt.Errorf("ec2 instance %q: failed to read the partition for the key policy: %w", name, err)
	}

	var deps []pulumi.Resource
	var asgRoleArn string
	if scaling {
		asgRoleArn = fmt.Sprintf("arn:%s:iam::%s:role/aws-service-role/autoscaling.amazonaws.com/%s", partition.Partition, caller.AccountId, autoScalingRoleName)
		// A key policy can only name a role that exists. AWS creates this role
		// the first time any Auto Scaling group is made; create it if this
		// account has none. It is AWS-owned and identical everywhere, so it is
		// kept if the app is removed.
		if _, err := iam.LookupRole(ctx, &iam.LookupRoleArgs{Name: autoScalingRoleName}, pulumi.Parent(parent)); err != nil {
			slr, err := iam.NewServiceLinkedRole(ctx, name+"-autoscaling-slr", &iam.ServiceLinkedRoleArgs{
				AwsServiceName: pulumi.String("autoscaling.amazonaws.com"),
			}, pulumi.Parent(parent), pulumi.RetainOnDelete(true))
			if err != nil {
				return nil, fmt.Errorf("ec2 instance %q: failed to create the Auto Scaling service-linked role: %w", name, err)
			}
			deps = append(deps, slr)
		}
	}

	policy, err := keyPolicy(partition.Partition, caller.AccountId, asgRoleArn)
	if err != nil {
		return nil, err
	}
	key, err := kms.NewKey(ctx, name+"-key", &kms.KeyArgs{
		Description:          pulumi.String(fmt.Sprintf("Anvil: volumes of ec2 instance %s (%s)", name, stage)),
		EnableKeyRotation:    pulumi.Bool(true),
		DeletionWindowInDays: pulumi.Int(30),
		Policy:               pulumi.String(policy),
		Tags:                 pulumi.StringMap{"ManagedBy": pulumi.String("anvil")},
	}, pulumi.Parent(parent), pulumi.DependsOn(deps))
	if err != nil {
		return nil, fmt.Errorf("ec2 instance %q: failed to create KMS key: %w", name, err)
	}
	if _, err := kms.NewAlias(ctx, name+"-key-alias", &kms.AliasArgs{
		// stageId keeps aliases unique when several projects share an account.
		Name:        pulumi.String(createdKeyAlias(stage, name, stageId)),
		TargetKeyId: key.KeyId,
	}, pulumi.Parent(parent)); err != nil {
		return nil, fmt.Errorf("ec2 instance %q: failed to create KMS alias: %w", name, err)
	}
	return key.Arn, nil
}

// keyPolicy lets this account manage and use the key through IAM, and, when
// the instance scales, lets Auto Scaling's role use it to launch boxes.
func keyPolicy(partition, account, asgRoleArn string) (string, error) {
	statements := []map[string]interface{}{{
		"Sid":       "AccountAdmin",
		"Effect":    "Allow",
		"Principal": map[string]string{"AWS": fmt.Sprintf("arn:%s:iam::%s:root", partition, account)},
		"Action":    "kms:*",
		"Resource":  "*",
	}}
	if asgRoleArn != "" {
		statements = append(statements,
			map[string]interface{}{
				"Sid":       "AutoScalingUse",
				"Effect":    "Allow",
				"Principal": map[string]string{"AWS": asgRoleArn},
				"Action":    []string{"kms:Encrypt", "kms:Decrypt", "kms:ReEncrypt*", "kms:GenerateDataKey*", "kms:DescribeKey"},
				"Resource":  "*",
			},
			map[string]interface{}{
				"Sid":       "AutoScalingGrants",
				"Effect":    "Allow",
				"Principal": map[string]string{"AWS": asgRoleArn},
				"Action":    "kms:CreateGrant",
				"Resource":  "*",
				"Condition": map[string]interface{}{"Bool": map[string]bool{"kms:GrantIsForAWSResource": true}},
			})
	}
	b, err := json.Marshal(map[string]interface{}{"Version": "2012-10-17", "Statement": statements})
	if err != nil {
		return "", fmt.Errorf("failed to marshal key policy: %w", err)
	}
	return string(b), nil
}

// createdKeyAlias names the key createKey makes. stageId keeps it unique when
// several projects share an account.
func createdKeyAlias(stage, name, stageId string) string {
	return fmt.Sprintf("alias/anvil/%s/%s-%s", stage, name, stageId)
}
