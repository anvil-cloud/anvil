package ec2instance

import (
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func TestValidatePermissions(t *testing.T) {
	arn := pulumi.String("arn:aws:s3:::b")
	tests := []struct {
		name string
		perm Ec2InstancePermission
		want string
	}{
		{"scoped allow", Ec2InstancePermission{Actions: []string{"s3:GetObject"}, Resource: arn, Path: "/*"}, ""},
		{"no actions", Ec2InstancePermission{Resource: arn}, "actions is empty"},
		{"no resource", Ec2InstancePermission{Actions: []string{"s3:GetObject"}}, "resource is required"},
		{"bad effect", Ec2InstancePermission{Actions: []string{"s3:GetObject"}, Resource: arn, Effect: "allow"}, "effect must be"},
		{"wildcard action needs justification", Ec2InstancePermission{Actions: []string{"s3:*"}, Resource: arn}, "wildcard action"},
		{"wildcard action justified", Ec2InstancePermission{Actions: []string{"s3:*"}, Resource: arn, Justification: "migration"}, ""},
		{"wildcard deny is fine", Ec2InstancePermission{Actions: []string{"s3:Delete*"}, Resource: arn, Effect: "Deny"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantErr(t, validatePermissions("app", []Ec2InstancePermission{tt.perm}), tt.want)
		})
	}
}
