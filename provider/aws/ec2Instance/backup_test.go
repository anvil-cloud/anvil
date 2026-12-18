package ec2instance

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	testVol = "arn:aws:ec2:ap-southeast-2:111122223333:volume/vol-0abc"
	testKey = "arn:aws:kms:ap-southeast-2:111122223333:key/1234"
)

func parseBackupPolicy(t *testing.T, keyArn string) []policyStatement {
	t.Helper()
	doc, err := backupRolePolicy("aws", "ap-southeast-2", "111122223333", []string{testVol}, keyArn)
	if err != nil {
		t.Fatal(err)
	}
	var p struct{ Statement []policyStatement }
	if err := json.Unmarshal([]byte(doc), &p); err != nil {
		t.Fatal(err)
	}
	return p.Statement
}

// The backup role replaces two AWS managed policies (294 actions over 20
// services). It must not launch instances, pass roles, or touch anything but
// EBS, the key and its own recovery points.
func TestBackupRoleOnlyEbs(t *testing.T) {
	for _, s := range parseBackupPolicy(t, testKey) {
		for _, a := range s.Action {
			service := strings.SplitN(a, ":", 2)[0]
			if service != "ec2" && service != "kms" && service != "backup" {
				t.Errorf("%s: unexpected service in %s", s.Sid, a)
			}
			for _, banned := range []string{"ec2:RunInstances", "iam:PassRole", "ec2:DeleteVolume", "ec2:AttachVolume", "ec2:ModifySnapshotAttribute", "kms:Encrypt"} {
				if a == banned {
					t.Errorf("%s: %s must not be allowed", s.Sid, a)
				}
			}
			if strings.HasSuffix(a, "*") {
				t.Errorf("%s: wildcard action %s", s.Sid, a)
			}
		}
	}
}

// Snapshots are taken only of this instance's volumes, and only snapshots
// AWS Backup made can be deleted or restored from.
func TestBackupRoleScope(t *testing.T) {
	for _, s := range parseBackupPolicy(t, testKey) {
		for _, a := range s.Action {
			switch a {
			case "ec2:CreateSnapshot":
				for _, r := range s.Resource {
					if strings.Contains(r, ":volume/") && r != testVol {
						t.Errorf("CreateSnapshot on another volume: %s", r)
					}
				}
			case "ec2:DeleteSnapshot":
				if s.Condition["Null"]["aws:ResourceTag/aws:backup:source-resource"] != "false" {
					t.Errorf("DeleteSnapshot isn't limited to Backup's snapshots")
				}
			}
			if strings.HasPrefix(a, "kms:") {
				for _, r := range s.Resource {
					if r != testKey {
						t.Errorf("%s on %s, want only the volumes' key", a, r)
					}
				}
			}
		}
		for _, r := range s.Resource {
			if r == "*" && s.Sid != "Describe" {
				t.Errorf("%s: Resource * outside the Describe statement", s.Sid)
			}
		}
	}
}

// With aws/ebs the key's ARN isn't known: any key in the account, but only
// through EC2.
func TestBackupRoleAwsManagedKey(t *testing.T) {
	for _, s := range parseBackupPolicy(t, "") {
		if s.Sid != "UseKeyThroughEbs" && s.Sid != "GrantKeyToEbs" {
			continue
		}
		if s.Resource[0] != "arn:aws:kms:ap-southeast-2:111122223333:key/*" {
			t.Errorf("%s: resource %v", s.Sid, s.Resource)
		}
		if s.Condition["StringEquals"]["kms:ViaService"] != "ec2.ap-southeast-2.amazonaws.com" {
			t.Errorf("%s: not limited to EC2", s.Sid)
		}
	}
}

func TestBackupTrustPinsAccount(t *testing.T) {
	if !strings.Contains(backupAssumeRolePolicy("111122223333"), `"aws:SourceAccount": "111122223333"`) {
		t.Error("trust policy should pin aws:SourceAccount")
	}
}
