package ec2instance

import (
	"fmt"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Ec2InstanceSessionLoggingArgs is where this account's Session Manager
// preferences send session logs. Set it only when the account logs
// sessions: the instance writes the logs itself, so its role needs access.
type Ec2InstanceSessionLoggingArgs struct {
	// LogGroupArn is the CloudWatch Logs group sessions are logged to.
	LogGroupArn pulumi.StringInput `pulumi:"logGroupArn,optional"`

	// BucketArn is the S3 bucket sessions are logged to.
	BucketArn pulumi.StringInput `pulumi:"bucketArn,optional"`

	// KmsKeyArn is the key sessions (or their logs) are encrypted with.
	KmsKeyArn pulumi.StringInput `pulumi:"kmsKeyArn,optional"`
}

// Ec2InstanceSsmArgs turns on SSM Session Manager.
type Ec2InstanceSsmArgs struct {
	// Enabled must be true. Attaches the minimal session-only policy (not
	// AmazonSSMManagedInstanceCore, which can read every SSM parameter).
	// Who may connect is set on the caller's own role: ssm:StartSession on
	// this instance. ssm:SendCommand is also shell access.
	Enabled bool `pulumi:"enabled"`

	// SessionLogging lets the instance write session logs where the
	// account's Session Manager preferences send them. Opt-in.
	SessionLogging *Ec2InstanceSessionLoggingArgs `pulumi:"sessionLogging,optional"`
}

func ssmEnabled(args Ec2InstanceArgs) bool {
	return args.Ssm != nil && args.Ssm.Enabled
}

func validateSsm(name string, args Ec2InstanceArgs) error {
	if args.Ssm == nil {
		return nil
	}
	if !args.Ssm.Enabled {
		return fmt.Errorf("ec2 instance %q: ssm.enabled must be true; remove ssm to turn it off", name)
	}
	if l := args.Ssm.SessionLogging; l != nil && l.LogGroupArn == nil && l.BucketArn == nil && l.KmsKeyArn == nil {
		return fmt.Errorf("ec2 instance %q: ssm.sessionLogging needs logGroupArn, bucketArn or kmsKeyArn", name)
	}
	return nil
}

// sessionPolicy is what the SSM agent needs for Session Manager and Run
// Command: register the instance and open its message channels. AWS only
// accepts Resource "*" for these actions.
const sessionPolicy = `{
	"Version": "2012-10-17",
	"Statement": [{
		"Sid": "SessionManager",
		"Effect": "Allow",
		"Action": [
			"ssm:UpdateInstanceInformation",
			"ssmmessages:CreateControlChannel",
			"ssmmessages:CreateDataChannel",
			"ssmmessages:OpenControlChannel",
			"ssmmessages:OpenDataChannel"
		],
		"Resource": "*"
	}]
}`

// attachSsm adds the session policy, and session logging access when set.
// Returns the policies so the instance can wait for them.
func attachSsm(ctx *pulumi.Context, name string, args Ec2InstanceArgs, role *iam.Role, parent pulumi.Resource) ([]pulumi.Resource, error) {
	if !ssmEnabled(args) {
		return nil, nil
	}
	if !hasEgress(args.Vpc) {
		warn(ctx, parent, fmt.Sprintf("%s: ssm is on but the instance has no outbound access, so the SSM agent can't connect. "+
			"Set vpc.nat, or create ssm and ssmmessages VPC endpoints and grant them with grantEndpointAccess.", name))
	}

	session, err := iam.NewRolePolicy(ctx, name+"-ssm", &iam.RolePolicyArgs{
		Role:   role.Name,
		Policy: pulumi.String(sessionPolicy),
	}, pulumi.Parent(parent))
	if err != nil {
		return nil, fmt.Errorf("failed to create SSM policy for %q: %w", name, err)
	}
	deps := []pulumi.Resource{session}

	logging := args.Ssm.SessionLogging
	if logging == nil {
		if dest := sessionLoggingDestination(ctx, parent); dest != "" {
			warn(ctx, parent, fmt.Sprintf("%s: this account logs sessions to %s, but %s can't write there. "+
				"Sessions will fail until ssm.sessionLogging is set.", name, dest, name))
		}
		return deps, nil
	}

	logPolicy := pulumi.All(logging.LogGroupArn, logging.BucketArn, logging.KmsKeyArn).ApplyT(func(v []interface{}) (string, error) {
		group, _ := v[0].(string)
		bucket, _ := v[1].(string)
		key, _ := v[2].(string)
		return sessionLoggingPolicy(group, bucket, key)
	}).(pulumi.StringOutput)
	logs, err := iam.NewRolePolicy(ctx, name+"-ssm-logging", &iam.RolePolicyArgs{
		Role:   role.Name,
		Policy: logPolicy,
	}, pulumi.Parent(parent))
	if err != nil {
		return nil, fmt.Errorf("failed to create session logging policy for %q: %w", name, err)
	}
	return append(deps, logs), nil
}

// sessionLoggingPolicy grants write access to exactly the declared
// destinations. logs:DescribeLogGroups has no resource-level permissions;
// the agent calls it to find the group.
func sessionLoggingPolicy(logGroupArn, bucketArn, kmsKeyArn string) (string, error) {
	var statements []map[string]interface{}
	if logGroupArn != "" {
		statements = append(statements,
			map[string]interface{}{
				"Sid":      "SessionLogsWrite",
				"Effect":   "Allow",
				"Action":   []string{"logs:CreateLogStream", "logs:PutLogEvents", "logs:DescribeLogStreams"},
				"Resource": []string{logGroupArn, logGroupArn + ":log-stream:*"},
			},
			map[string]interface{}{
				"Sid":      "SessionLogsFind",
				"Effect":   "Allow",
				"Action":   "logs:DescribeLogGroups",
				"Resource": "*",
			})
	}
	if bucketArn != "" {
		statements = append(statements,
			map[string]interface{}{
				"Sid":      "SessionLogsBucket",
				"Effect":   "Allow",
				"Action":   "s3:PutObject",
				"Resource": bucketArn + "/*",
			},
			map[string]interface{}{
				"Sid":      "SessionLogsBucketEncryption",
				"Effect":   "Allow",
				"Action":   "s3:GetEncryptionConfiguration",
				"Resource": bucketArn,
			})
	}
	if kmsKeyArn != "" {
		statements = append(statements, map[string]interface{}{
			"Sid":      "SessionEncryption",
			"Effect":   "Allow",
			"Action":   []string{"kms:Decrypt", "kms:GenerateDataKey"},
			"Resource": kmsKeyArn,
		})
	}
	return marshalPolicy(statements)
}
