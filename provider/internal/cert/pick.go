package cert

import (
	"fmt"

	pulumiaws "github.com/pulumi/pulumi-aws/sdk/v7/go/aws"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Each AWS account needs its own certificate, so an input lists one per account
// and the ARN's account number decides which is used.

// Account is the AWS account being deployed to.
func Account(ctx *pulumi.Context, parent pulumi.Resource) (string, error) {
	id, err := pulumiaws.GetCallerIdentity(ctx, &pulumiaws.GetCallerIdentityArgs{}, pulumi.Parent(parent))
	if err != nil {
		return "", fmt.Errorf("couldn't read which AWS account this stage deploys to: %w", err)
	}
	return id.AccountId, nil
}

// Pick returns the one ARN that belongs to account.
func Pick(field string, arns []string, account string) (string, error) {
	match := ""
	for _, arn := range arns {
		_, owner, err := ParseARN(arn)
		if err != nil {
			return "", fmt.Errorf("%s: %w", field, err)
		}
		if owner != account || arn == match {
			continue
		}
		if match != "" {
			return "", fmt.Errorf("%s has two certificates for account %s (%s and %s); "+
				"keep one, and make sure it covers every stage in the account", field, account, match, arn)
		}
		match = arn
	}
	if match == "" {
		return "", fmt.Errorf("%s has no certificate for account %s, which this stage deploys to; "+
			"add the ARN of a certificate in that account", field, account)
	}
	return match, nil
}
