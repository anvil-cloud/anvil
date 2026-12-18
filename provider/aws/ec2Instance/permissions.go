package ec2instance

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Ec2InstancePermission is an inline IAM statement on the instance role, for
// access grants don't cover.
//
//	permissions: [
//	    { actions: ["ec2:DescribeTags"], resource: "*", justification: "reads its own tags at boot" },
//	    { actions: ["s3:DeleteObject"], resource: bucket.arn, path: "/*", effect: "Deny" },
//	]
type Ec2InstancePermission struct {
	// Actions are the IAM actions.
	Actions []string `pulumi:"actions"`

	// Resource is the ARN the actions apply to. Accepts outputs (bucket.arn).
	Resource pulumi.StringInput `pulumi:"resource"`

	// Path is appended to the resource ARN, e.g. "/uploads/*".
	Path string `pulumi:"path,optional"`

	// Effect is "Allow" or "Deny". Default: "Allow".
	Effect string `pulumi:"effect,optional"`

	// Justification says why a wildcard Allow is needed (resource "*" or an
	// action with "*"). Required for those; shown in preview.
	Justification string `pulumi:"justification,optional"`
}

func validatePermissions(name string, perms []Ec2InstancePermission) error {
	for i, perm := range perms {
		where := fmt.Sprintf("ec2 instance %q: permissions[%d]", name, i)
		if len(perm.Actions) == 0 {
			return fmt.Errorf("%s: actions is empty", where)
		}
		if perm.Resource == nil {
			return fmt.Errorf("%s: resource is required", where)
		}
		switch perm.Effect {
		case "", "Allow", "Deny":
		default:
			return fmt.Errorf("%s: effect must be \"Allow\" or \"Deny\", got %q", where, perm.Effect)
		}
		if isAllow(perm) && wildcardActions(perm) && perm.Justification == "" {
			return fmt.Errorf("%s: %s is a wildcard action; say why in justification", where, strings.Join(perm.Actions, ", "))
		}
	}
	return nil
}

func isAllow(perm Ec2InstancePermission) bool { return perm.Effect != "Deny" }

func wildcardActions(perm Ec2InstancePermission) bool {
	for _, a := range perm.Actions {
		if strings.Contains(a, "*") {
			return true
		}
	}
	return false
}

// createPermissions puts every entry in one inline policy, so adding or
// reordering entries never renames policies.
func createPermissions(ctx *pulumi.Context, name string, perms []Ec2InstancePermission, role *iam.Role, parent pulumi.Resource) (pulumi.Resource, error) {
	if len(perms) == 0 {
		return nil, nil
	}
	resources := make([]interface{}, len(perms))
	for i, perm := range perms {
		resources[i] = perm.Resource
	}
	policy := pulumi.All(resources...).ApplyT(func(arns []interface{}) (string, error) {
		statements := make([]map[string]interface{}, len(perms))
		for i, perm := range perms {
			arn, _ := arns[i].(string)
			if arn == "*" && isAllow(perm) {
				if perm.Justification == "" {
					return "", fmt.Errorf("ec2 instance %q: permissions[%d] allows on resource \"*\"; say why in justification", name, i)
				}
				warn(ctx, parent, fmt.Sprintf("%s: permissions[%d] allows %s on \"*\" (justification: %s).",
					name, i, strings.Join(perm.Actions, ", "), perm.Justification))
			}
			effect := perm.Effect
			if effect == "" {
				effect = "Allow"
			}
			statements[i] = map[string]interface{}{
				"Sid":      fmt.Sprintf("Permission%d", i),
				"Effect":   effect,
				"Action":   perm.Actions,
				"Resource": arn + perm.Path,
			}
		}
		return marshalPolicy(statements)
	}).(pulumi.StringOutput)

	res, err := iam.NewRolePolicy(ctx, name+"-permissions", &iam.RolePolicyArgs{
		Role:   role.Name,
		Policy: policy,
	}, pulumi.Parent(parent))
	if err != nil {
		return nil, fmt.Errorf("failed to create permissions policy for %q: %w", name, err)
	}
	return res, nil
}

func marshalPolicy(statements []map[string]interface{}) (string, error) {
	b, err := json.Marshal(map[string]interface{}{"Version": "2012-10-17", "Statement": statements})
	if err != nil {
		return "", fmt.Errorf("failed to marshal policy: %w", err)
	}
	return string(b), nil
}
