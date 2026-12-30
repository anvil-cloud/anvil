// Package cert picks and checks an ACM certificate the user brings, for every
// component that takes one: SvelteKitSite, WebFunction, HttpApi and
// CognitoUserPool. It never creates, changes or deletes a certificate.
//
// # What it guarantees
//
//   - A certificate that can't work fails before anything uses it: wrong
//     region, wrong account, not issued, or an address it doesn't cover.
//   - A list with no certificate for the deploy account fails. It never falls
//     back to another account's certificate or to issuing one.
//   - A certificate Anvil isn't allowed to read is a warning, not an error, so
//     a pipeline with little access still deploys.
//
// # How Resolve runs
//
//  1. Account: read which AWS account the stage deploys to.
//  2. Pick: take the one ARN in the list that belongs to it.
//  3. Place: compare the ARN's region and account with what's needed.
//  4. Read: get the certificate from ACM.
//  5. Contents: issued, covers every host, and renews by itself.
//
// Steps 2 to 5 run in preview when the ARNs are known, otherwise during the
// deploy. CheckNow is the same without step 2, for a single plain ARN.
//
// # Files
//
// This file is what components call. Each other file is one step, with its own
// _test.go where there are rules to test.
//
//	arn.go        read the region and account from an ARN
//	pick.go       the deploy account, and its ARN in the list
//	checks.go     every rule, in order: errors and warnings
//	coverage.go   which hosts a certificate is valid for, wildcards included
//	describe.go   read a certificate from ACM
//
// Decisions and their reasons: contributing/design/byo-certificate/design.md.
package cert

import (
	"context"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// CloudFrontRegion is the only region CloudFront reads certificates from.
const CloudFrontRegion = "us-east-1"

// Need is what a certificate has to satisfy.
type Need struct {
	// Field is the input the ARN came from, for messages.
	Field string
	// Region the certificate must be in, and why ("CloudFront only reads
	// certificates from us-east-1").
	Region, RegionWhy string
	// Account that must own it. Empty skips the check.
	Account string
	// Hosts it must cover.
	Hosts []string
	// UncoveredHint is added when a host isn't covered. Optional.
	UncoveredHint string
}

// Resolve picks the ARN for the deploy account and checks it. The result
// resolves only once the checks pass, so whatever uses it waits for them; with
// ARNs known at preview, mistakes fail the preview.
func Resolve(ctx *pulumi.Context, parent pulumi.Resource, arns pulumi.StringArrayInput, need Need) (pulumi.StringOutput, error) {
	account, err := Account(ctx, parent)
	if err != nil {
		return pulumi.StringOutput{}, err
	}
	need.Account = account
	field := need.Field
	return arns.ToStringArrayOutput().ApplyTWithContext(ctx.Context(), func(c context.Context, list []string) (string, error) {
		arn, err := Pick(field, list, account)
		if err != nil {
			return "", err
		}
		return arn, report(ctx, c, parent, arn, need)
	}).(pulumi.StringOutput), nil
}

// CheckNow checks a plain ARN straight away.
func CheckNow(ctx *pulumi.Context, parent pulumi.Resource, arn string, need Need) error {
	account, err := Account(ctx, parent)
	if err != nil {
		return err
	}
	need.Account = account
	return report(ctx, ctx.Context(), parent, arn, need)
}

// report runs the checks and shows their warnings on parent.
func report(ctx *pulumi.Context, c context.Context, parent pulumi.Resource, arn string, need Need) error {
	warnings, err := Check(c, arn, need)
	for _, w := range warnings {
		ctx.Log.Warn(w, &pulumi.LogArgs{Resource: parent})
	}
	return err
}
