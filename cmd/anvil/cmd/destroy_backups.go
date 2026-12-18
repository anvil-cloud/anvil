package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/backup"
	backuptypes "github.com/aws/aws-sdk-go-v2/service/backup/types"
	"github.com/pulumi/pulumi/sdk/v3/go/auto"
	"github.com/pulumi/pulumi/sdk/v3/go/common/apitype"
)

// Backup vaults are kept when their resource is deleted: AWS won't delete a
// vault holding recovery points. Destroy asks whether to delete the backups
// too, then removes the vaults itself.

const vaultType = "aws:backup/vault:Vault"

// backupVault is a vault in the stack and how many backups it holds.
type backupVault struct {
	name   string
	region string
	points int
}

// findBackupVaults lists the stack's backup vaults.
func findBackupVaults(deployment *apitype.DeploymentV3, defaultRegion string) []backupVault {
	var vaults []backupVault
	for _, r := range deployment.Resources {
		if string(r.Type) != vaultType || r.Delete {
			continue
		}
		name := outputString(r.Outputs, "name")
		if name == "" {
			continue
		}
		region := outputString(r.Outputs, "region")
		if region == "" {
			region = defaultRegion
		}
		vaults = append(vaults, backupVault{name: name, region: region})
	}
	return vaults
}

func exportDeployment(ctx context.Context, s auto.Stack) (*apitype.DeploymentV3, error) {
	exported, err := s.Export(ctx)
	if err != nil {
		return nil, fmt.Errorf("exporting stack state: %w", err)
	}
	var deployment apitype.DeploymentV3
	if err := json.Unmarshal(exported.Deployment, &deployment); err != nil {
		return nil, fmt.Errorf("reading stack state: %w", err)
	}
	return &deployment, nil
}

// listRecoveryPoints returns the ARNs of a vault's backups. A vault that's
// already gone has none.
func listRecoveryPoints(ctx context.Context, client *backup.Client, vault string) ([]string, error) {
	var arns []string
	p := backup.NewListRecoveryPointsByBackupVaultPaginator(client, &backup.ListRecoveryPointsByBackupVaultInput{
		BackupVaultName: aws.String(vault),
	})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			if isNotFound(err) {
				return nil, nil
			}
			return nil, err
		}
		for _, rp := range page.RecoveryPoints {
			arns = append(arns, aws.ToString(rp.RecoveryPointArn))
		}
	}
	return arns, nil
}

func isNotFound(err error) bool {
	var nf *backuptypes.ResourceNotFoundException
	return errors.As(err, &nf)
}

// countBackups fills in each vault's number of backups.
func countBackups(ctx context.Context, vaults []backupVault) error {
	for i := range vaults {
		cfg, err := awsConfigFor(ctx, vaults[i].region)
		if err != nil {
			return err
		}
		arns, err := listRecoveryPoints(ctx, backup.NewFromConfig(cfg), vaults[i].name)
		if err != nil {
			return fmt.Errorf("listing backups in %s: %w", vaults[i].name, err)
		}
		vaults[i].points = len(arns)
	}
	return nil
}

func totalBackups(vaults []backupVault) int {
	n := 0
	for _, v := range vaults {
		n += v.points
	}
	return n
}

// deleteBackups deletes every recovery point in a vault and waits until the
// vault is empty (EBS snapshots are deleted in the background).
func deleteBackups(ctx context.Context, v backupVault) error {
	cfg, err := awsConfigFor(ctx, v.region)
	if err != nil {
		return err
	}
	client := backup.NewFromConfig(cfg)
	arns, err := listRecoveryPoints(ctx, client, v.name)
	if err != nil {
		return err
	}
	for _, arn := range arns {
		if _, err := client.DeleteRecoveryPoint(ctx, &backup.DeleteRecoveryPointInput{
			BackupVaultName:  aws.String(v.name),
			RecoveryPointArn: aws.String(arn),
		}); err != nil && !isNotFound(err) {
			return fmt.Errorf("deleting backup %s: %w", arn, err)
		}
	}
	deadline := time.Now().Add(15 * time.Minute)
	for {
		left, err := listRecoveryPoints(ctx, client, v.name)
		if err != nil {
			return err
		}
		if len(left) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%d backups in %s are still being deleted; run destroy again later", len(left), v.name)
		}
		time.Sleep(10 * time.Second)
	}
}

// vaultExists reports whether the account still has the vault. AWS Backup
// answers AccessDenied, not NotFound, for a vault that doesn't exist, so the
// vault list is the reliable check.
func vaultExists(ctx context.Context, client *backup.Client, name string) (bool, error) {
	p := backup.NewListBackupVaultsPaginator(client, &backup.ListBackupVaultsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return false, err
		}
		for _, v := range page.BackupVaultList {
			if aws.ToString(v.BackupVaultName) == name {
				return true, nil
			}
		}
	}
	return false, nil
}

// removeEmptyVault deletes a vault that holds no backups. One that still has
// backups is left alone; one that's already gone counts as removed.
func removeEmptyVault(ctx context.Context, v backupVault) (bool, error) {
	cfg, err := awsConfigFor(ctx, v.region)
	if err != nil {
		return false, err
	}
	client := backup.NewFromConfig(cfg)
	exists, err := vaultExists(ctx, client, v.name)
	if err != nil {
		return false, fmt.Errorf("listing vaults: %w", err)
	}
	if !exists {
		return true, nil
	}
	left, err := listRecoveryPoints(ctx, client, v.name)
	if err != nil {
		return false, err
	}
	if len(left) > 0 {
		return false, nil
	}
	_, err = client.DeleteBackupVault(ctx, &backup.DeleteBackupVaultInput{BackupVaultName: aws.String(v.name)})
	if err != nil && !isNotFound(err) {
		return false, fmt.Errorf("deleting vault %s: %w", v.name, err)
	}
	return true, nil
}

// keptVaultMessage says where kept backups are and how to remove them later.
func keptVaultMessage(v backupVault) string {
	return fmt.Sprintf("Kept %s: %d backup(s) in %s. They expire at the end of their retention;\n"+
		"    to delete them now, delete its recovery points, then the vault (AWS Backup console, or\n"+
		"    aws backup list-recovery-points-by-backup-vault --backup-vault-name %s --region %s).",
		v.name, v.points, v.region, v.name, v.region)
}

// checkBackups finds the stack's vaults and, if any hold backups, asks
// whether to delete them (yes with --delete-backups; no when it can't ask).
// Backups the user wants gone are deleted before the destroy.
func checkBackups(ctx context.Context, s auto.Stack, defaultRegion string) ([]backupVault, error) {
	deployment, err := exportDeployment(ctx, s)
	if err != nil {
		return nil, err
	}
	vaults := findBackupVaults(deployment, defaultRegion)
	if len(vaults) == 0 {
		return nil, nil
	}
	if err := countBackups(ctx, vaults); err != nil {
		return nil, err
	}
	total := totalBackups(vaults)
	if total == 0 {
		return vaults, nil
	}

	fmt.Printf("  This stage has %d backup(s):\n\n", total)
	for _, v := range vaults {
		if v.points > 0 {
			fmt.Printf("    • %s  (%d)\n", v.name, v.points)
		}
	}
	fmt.Println()

	del := destroyDeleteBackups
	if !del && isTTY() {
		fmt.Printf("  Delete backups as well? They can't be recovered. [y/N]: ")
		input, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		del = answeredYes(input)
		fmt.Println()
	}
	if !del {
		fmt.Printf("  Keeping backups. Pass --delete-backups to delete them.\n\n")
		return vaults, nil
	}

	for i, v := range vaults {
		if v.points == 0 {
			continue
		}
		if err := deleteBackups(ctx, v); err != nil {
			return nil, fmt.Errorf("deleting backups, nothing was destroyed: %w", err)
		}
		vaults[i].points = 0
		printCheck(fmt.Sprintf("Deleted %d backup(s) in %s", v.points, v.name))
	}
	fmt.Println()
	return vaults, nil
}

func answeredYes(input string) bool {
	a := strings.ToLower(strings.TrimSpace(input))
	return a == "y" || a == "yes"
}

// removeVaults deletes the vaults left empty after destroy, and says where
// kept backups are.
func removeVaults(ctx context.Context, vaults []backupVault) {
	for _, v := range vaults {
		removed, err := removeEmptyVault(ctx, v)
		switch {
		case err != nil:
			fmt.Printf("  %s Could not delete vault %s: %s\n", yellow("⚠"), v.name, err)
		case removed:
			printCheck(fmt.Sprintf("Backup vault %s deleted", v.name))
		default:
			fmt.Printf("  %s %s\n", yellow("⚠"), keptVaultMessage(v))
		}
	}
}
