package ec2instance

import (
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func TestValidateEncryption(t *testing.T) {
	wantErr(t, validateEncryption("app", nil), "")
	wantErr(t, validateEncryption("app", &Ec2InstanceEncryptionArgs{CreateKey: true}), "")
	wantErr(t, validateEncryption("app", &Ec2InstanceEncryptionArgs{KmsKeyArn: pulumi.String("arn")}), "")
	wantErr(t, validateEncryption("app", &Ec2InstanceEncryptionArgs{}), "exactly one")
	wantErr(t, validateEncryption("app", &Ec2InstanceEncryptionArgs{CreateKey: true, KmsKeyArn: pulumi.String("arn")}), "exactly one")
}

func TestKeyPolicy(t *testing.T) {
	plain, _ := keyPolicy("aws", "111122223333", "")
	if !strings.Contains(plain, "arn:aws:iam::111122223333:root") || strings.Contains(plain, "AutoScaling") {
		t.Errorf("without scaling, only the account: %s", plain)
	}
	scaled, _ := keyPolicy("aws", "111122223333", "arn:aws:iam::111122223333:role/aws-service-role/autoscaling.amazonaws.com/AWSServiceRoleForAutoScaling")
	for _, want := range []string{"AutoScalingUse", "AutoScalingGrants", "kms:GrantIsForAWSResource"} {
		if !strings.Contains(scaled, want) {
			t.Errorf("scaled key policy lacks %q", want)
		}
	}
}
