package lambda

import (
	"time"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// IAM changes take a few seconds to reach Lambda. A VPC Lambda needs its
// role's network-interface permissions the moment it's created: AWS accepts
// the function, sets up its network interface in the background, and if the
// permissions haven't arrived the function is left in the Failed state
// (InsufficientRolePermissions) for good. Lambda won't update a Failed
// function, so only deleting it recovers.
//
// DependsOn only orders the API calls, so the function's role ARN is passed
// through settledRoleArn: on the deploy that creates the role, it waits for
// IAM before the function is created. Every later deploy finds an old role
// and doesn't wait.
const (
	// newRoleWindow: a role created this recently was created by this deploy.
	newRoleWindow = 2 * time.Minute
	// roleSettleTime: how long to give IAM after the policy is attached.
	roleSettleTime = 15 * time.Second
)

// iamWait is how long to wait before Lambda can use a role AWS created at
// createDate (RFC 3339). Zero for a role that wasn't just created, or a date
// that can't be read.
func iamWait(createDate string, now time.Time) time.Duration {
	created, err := time.Parse(time.RFC3339, createDate)
	if err != nil {
		return 0
	}
	if now.Sub(created) >= newRoleWindow {
		return 0
	}
	return roleSettleTime
}

// settledRoleArn is the role's ARN once its policy attachment exists and, for
// a new role on a VPC Lambda, IAM has had time to reach Lambda. Only VPC
// Lambdas need the role's permissions at creation, so others never wait;
// nothing waits in preview.
func settledRoleArn(ctx *pulumi.Context, role *iam.Role, attachment *iam.RolePolicyAttachment, inVpc bool) pulumi.StringOutput {
	return pulumi.All(role.Arn, role.CreateDate, attachment.ID()).ApplyT(func(v []interface{}) string {
		if inVpc && !ctx.DryRun() {
			if d := iamWait(v[1].(string), time.Now()); d > 0 {
				time.Sleep(d)
			}
		}
		return v[0].(string)
	}).(pulumi.StringOutput)
}
