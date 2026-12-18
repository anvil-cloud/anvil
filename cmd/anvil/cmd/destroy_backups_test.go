package cmd

import (
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/apitype"
	"github.com/pulumi/pulumi/sdk/v3/go/common/tokens"
)

func TestFindBackupVaults(t *testing.T) {
	d := &apitype.DeploymentV3{Resources: []apitype.ResourceV3{
		{Type: tokens.Type(vaultType), Outputs: map[string]interface{}{"name": "dev-worker-backup-vault-abc", "region": "us-east-1"}},
		{Type: tokens.Type(vaultType), Outputs: map[string]interface{}{"name": "dev-db-backup-vault-abc"}},
		{Type: tokens.Type(vaultType), Outputs: map[string]interface{}{"name": "pending-delete"}, Delete: true},
		{Type: "aws:backup/plan:Plan", Outputs: map[string]interface{}{"name": "not-a-vault"}},
		{Type: tokens.Type(vaultType), Outputs: map[string]interface{}{}},
	}}
	got := findBackupVaults(d, "ap-southeast-2")
	if len(got) != 2 {
		t.Fatalf("got %d vaults, want 2: %+v", len(got), got)
	}
	if got[0].region != "us-east-1" || got[1].region != "ap-southeast-2" {
		t.Errorf("regions = %s, %s; want the vault's own, else the stage's", got[0].region, got[1].region)
	}
}

// Deleting backups is opt-in: only an explicit yes counts.
func TestAnsweredYes(t *testing.T) {
	for in, want := range map[string]bool{"y\n": true, "Yes\n": true, " YES ": true, "\n": false, "n\n": false, "no": false, "yep": false, "": false} {
		if got := answeredYes(in); got != want {
			t.Errorf("answeredYes(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestKeptVaultMessageSaysWhere(t *testing.T) {
	msg := keptVaultMessage(backupVault{name: "v1", region: "ap-southeast-2", points: 3})
	for _, want := range []string{"v1", "3 backup", "ap-southeast-2", "retention"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q should mention %q", msg, want)
		}
	}
	if totalBackups([]backupVault{{points: 2}, {points: 0}, {points: 1}}) != 3 {
		t.Error("totalBackups")
	}
}
