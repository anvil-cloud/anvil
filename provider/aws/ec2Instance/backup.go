package ec2instance

import (
	"encoding/json"
	"fmt"

	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/backup"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// backupAssumeRolePolicy lets only AWS Backup, acting for this account, use
// the role.
func backupAssumeRolePolicy(account string) string {
	return fmt.Sprintf(`{
	"Version": "2012-10-17",
	"Statement": [{
		"Effect": "Allow",
		"Principal": { "Service": "backup.amazonaws.com" },
		"Action": "sts:AssumeRole",
		"Condition": { "StringEquals": { "aws:SourceAccount": %q } }
	}]
}`, account)
}

type policyStatement struct {
	Sid       string                       `json:"Sid"`
	Effect    string                       `json:"Effect"`
	Action    []string                     `json:"Action"`
	Resource  []string                     `json:"Resource"`
	Condition map[string]map[string]string `json:"Condition,omitempty"`
}

// backupRolePolicy is what AWS Backup needs to snapshot these volumes, expire
// their snapshots, and restore a snapshot to a new volume: the EBS parts of
// AWSBackupServiceRolePolicyForBackup and ...ForRestores, scoped to this
// instance. keyArn is the volumes' key; empty means aws/ebs, whose ARN isn't
// known before its first use, so any key in the account is allowed but only
// through EC2 (kms:ViaService).
func backupRolePolicy(partition, region, account string, volumeArns []string, keyArn string) (string, error) {
	snapshots := fmt.Sprintf("arn:%s:ec2:%s::snapshot/*", partition, region)
	newVolumes := fmt.Sprintf("arn:%s:ec2:%s:%s:volume/*", partition, region, account)
	madeByBackup := map[string]map[string]string{"Null": {"aws:ResourceTag/aws:backup:source-resource": "false"}}
	keys := []string{keyArn}
	if keyArn == "" {
		keys = []string{fmt.Sprintf("arn:%s:kms:%s:%s:key/*", partition, region, account)}
	}
	viaEc2 := map[string]string{"kms:ViaService": fmt.Sprintf("ec2.%s.amazonaws.com", region)}

	statements := []policyStatement{
		{Sid: "SnapshotTheseVolumes", Action: []string{"ec2:CreateSnapshot"},
			Resource: append(append([]string{}, volumeArns...), snapshots)},
		// Backup tags the snapshot after creating it, so CreateAction can't
		// narrow this. Tagging is the only change it can make to others.
		{Sid: "TagSnapshots", Action: []string{"ec2:CreateTags"}, Resource: []string{snapshots}},
		{Sid: "ExpireAndRestoreBackupSnapshots", Action: []string{"ec2:DeleteSnapshot", "ec2:CreateVolume"},
			Resource: []string{snapshots}, Condition: madeByBackup},
		{Sid: "RestoreToNewVolume", Action: []string{"ec2:CreateVolume"}, Resource: []string{newVolumes}},
		{Sid: "TagRestoredVolume", Action: []string{"ec2:CreateTags"}, Resource: []string{newVolumes},
			Condition: map[string]map[string]string{"StringEquals": {"ec2:CreateAction": "CreateVolume"}}},
		// No resource-level permissions for these: AWS only accepts "*".
		{Sid: "Describe", Action: []string{"ec2:DescribeVolumes", "ec2:DescribeSnapshots", "ec2:DescribeTags", "ec2:DescribeSnapshotTierStatus"},
			Resource: []string{"*"}},
		{Sid: "TagRecoveryPoints", Action: []string{"backup:TagResource"},
			Resource: []string{fmt.Sprintf("arn:%s:backup:%s:%s:recovery-point:*", partition, region, account)}},
		{Sid: "ReadKey", Action: []string{"kms:DescribeKey"}, Resource: keys},
		{Sid: "UseKeyThroughEbs", Action: []string{"kms:Decrypt", "kms:GenerateDataKeyWithoutPlaintext", "kms:ReEncryptFrom", "kms:ReEncryptTo"},
			Resource: keys, Condition: map[string]map[string]string{"StringEquals": viaEc2}},
		{Sid: "GrantKeyToEbs", Action: []string{"kms:CreateGrant"}, Resource: keys,
			Condition: map[string]map[string]string{"StringEquals": viaEc2, "Bool": {"kms:GrantIsForAWSResource": "true"}}},
	}
	for i := range statements {
		statements[i].Effect = "Allow"
	}
	doc, err := json.Marshal(map[string]interface{}{"Version": "2012-10-17", "Statement": statements})
	return string(doc), err
}

// createBackup backs the given volumes up with AWS Backup: a vault (encrypted
// with aws/backup), a plan with one rule on the schedule, a selection of
// exactly these volumes, and the role AWS Backup runs as (scoped to these
// volumes, their snapshots and their key; see backupRolePolicy). AWS Backup (not
// DLM) so the volumes pass Security Hub EC2.28 and the recovery points fall
// under the Org's protectBackups guardrail.
//
// A company plan that already selects these volumes (e.g. by tag) also runs:
// don't set storage.backup too, or recovery points are stored twice.
func createBackup(ctx *pulumi.Context, name, stage, stageId string, b *Ec2InstanceBackupArgs, volumeArns pulumi.StringArrayInput, kmsKeyArn pulumi.StringInput, parent pulumi.Resource) error {
	tags := pulumi.StringMap{"ManagedBy": pulumi.String("anvil")}

	vault, err := backup.NewVault(ctx, name+"-backup-vault", &backup.VaultArgs{
		Name: pulumi.String(provider.PhysicalName(stage, name, "backup-vault", stageId)),
		Tags: tags,
		// Kept on delete: AWS won't delete a vault holding recovery points, so
		// a delete would block destroy. anvil destroy asks whether to delete
		// the backups, then removes the vault (see cmd/anvil destroy_backups.go).
	}, pulumi.Parent(parent), pulumi.RetainOnDelete(true))
	if err != nil {
		return fmt.Errorf("failed to create backup vault for %q: %w", name, err)
	}

	plan, err := backup.NewPlan(ctx, name+"-backup-plan", &backup.PlanArgs{
		Name: pulumi.String(provider.PhysicalName(stage, name, "backup-plan", stageId)),
		Rules: backup.PlanRuleArray{&backup.PlanRuleArgs{
			RuleName:                   pulumi.String("scheduled"),
			TargetVaultName:            vault.Name,
			Schedule:                   pulumi.String(awsCron(b.Schedule)),
			ScheduleExpressionTimezone: pulumi.String(timezoneOrUTC(b.Schedule)),
			Lifecycle: &backup.PlanRuleLifecycleArgs{
				DeleteAfter: pulumi.Int(b.Retention),
			},
			RecoveryPointTags: tags,
		}},
		Tags: tags,
	}, pulumi.Parent(parent))
	if err != nil {
		return fmt.Errorf("failed to create backup plan for %q: %w", name, err)
	}

	caller, err := aws.GetCallerIdentity(ctx, &aws.GetCallerIdentityArgs{}, pulumi.Parent(parent))
	if err != nil {
		return fmt.Errorf("ec2 instance %q: failed to read the account ID for the backup role: %w", name, err)
	}
	partition, err := aws.GetPartition(ctx, &aws.GetPartitionArgs{}, pulumi.Parent(parent))
	if err != nil {
		return fmt.Errorf("ec2 instance %q: failed to read the partition for the backup role: %w", name, err)
	}
	region, err := aws.GetRegion(ctx, &aws.GetRegionArgs{}, pulumi.Parent(parent))
	if err != nil {
		return fmt.Errorf("ec2 instance %q: failed to read the region for the backup role: %w", name, err)
	}

	role, err := iam.NewRole(ctx, name+"-backup-role", &iam.RoleArgs{
		Name:             pulumi.String(provider.PhysicalName(stage, name+"-backup", "role", stageId)),
		AssumeRolePolicy: pulumi.String(backupAssumeRolePolicy(caller.AccountId)),
		Tags:             tags,
	}, pulumi.Parent(parent))
	if err != nil {
		return fmt.Errorf("failed to create backup role for %q: %w", name, err)
	}
	var key pulumi.StringInput = pulumi.String("")
	if kmsKeyArn != nil {
		key = kmsKeyArn
	}
	policyDoc := pulumi.All(volumeArns, key).ApplyT(func(v []interface{}) (string, error) {
		return backupRolePolicy(partition.Partition, region.Region, caller.AccountId, v[0].([]string), v[1].(string))
	}).(pulumi.StringOutput)
	policy, err := iam.NewRolePolicy(ctx, name+"-backup-role-policy", &iam.RolePolicyArgs{
		Role:   role.Name,
		Policy: policyDoc,
	}, pulumi.Parent(parent))
	if err != nil {
		return fmt.Errorf("failed to create backup role policy for %q: %w", name, err)
	}
	attachments := []pulumi.Resource{policy}

	if _, err := backup.NewSelection(ctx, name+"-backup-selection", &backup.SelectionArgs{
		Name:       pulumi.String(provider.PhysicalName(stage, name, "backup-selection", stageId)),
		PlanId:     plan.ID(),
		IamRoleArn: role.Arn,
		Resources:  volumeArns,
	}, pulumi.Parent(parent), pulumi.DependsOn(attachments)); err != nil {
		return fmt.Errorf("failed to create backup selection for %q: %w", name, err)
	}
	return nil
}
