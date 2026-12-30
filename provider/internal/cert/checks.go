package cert

import (
	"context"
	"errors"
	"fmt"
	"strings"

	acmtypes "github.com/aws/aws-sdk-go-v2/service/acm/types"
)

// Check returns an error when the certificate can't work, and warnings for what
// is worth knowing or couldn't be checked. A certificate Anvil isn't allowed to
// read is a warning: AWS refuses a wrong one during the deploy.
func Check(ctx context.Context, arn string, need Need) (warnings []string, err error) {
	if err := checkPlace(arn, need); err != nil {
		return nil, err
	}

	d, err := Describe(ctx, arn)
	if errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("%s: ACM has no certificate %s", need.Field, arn)
	}
	if err != nil {
		return []string{unreadableWarning(arn, need, err)}, nil
	}

	if err := checkIssued(d, arn, need); err != nil {
		return nil, err
	}
	if err := checkCoverage(d, need); err != nil {
		return nil, err
	}
	if w := renewalWarning(d, need); w != "" {
		warnings = append(warnings, w)
	}
	return warnings, nil
}

// checkPlace compares the ARN's region and account with what's needed. It needs
// no AWS permission.
func checkPlace(arn string, need Need) error {
	region, account, err := ParseARN(arn)
	if err != nil {
		return fmt.Errorf("%s: %w", need.Field, err)
	}
	if region != need.Region {
		return fmt.Errorf("%s is in %s, but %s; certificates can't be moved, so request it again in %s (%s)",
			need.Field, region, need.RegionWhy, need.Region, arn)
	}
	if need.Account != "" && account != need.Account {
		return fmt.Errorf("%s belongs to account %s, but this stage deploys to %s; "+
			"use a certificate in that account (%s)", need.Field, account, need.Account, arn)
	}
	return nil
}

// unreadableWarning says what wasn't checked, and the permission that fixes it.
func unreadableWarning(arn string, need Need, err error) string {
	return fmt.Sprintf("Couldn't read the certificate in %s, so Anvil didn't check that it's issued and covers %s. "+
		"To check it, allow acm:DescribeCertificate on %s. The deploy continues; AWS refuses the certificate if it's wrong. (%v)",
		need.Field, strings.Join(need.Hosts, " and "), arn, err)
}

// checkIssued fails unless ACM has issued the certificate.
func checkIssued(d *Details, arn string, need Need) error {
	if d.Status == string(acmtypes.CertificateStatusIssued) {
		return nil
	}
	msg := fmt.Sprintf("%s isn't ready: its status is %s, not ISSUED (%s)", need.Field, d.Status, arn)
	if d.Status == string(acmtypes.CertificateStatusPendingValidation) {
		msg += "; add its validation record and wait for ACM to issue it"
	}
	return errors.New(msg)
}

// renewalWarning is set for an imported certificate, which ACM doesn't renew.
func renewalWarning(d *Details, need Need) string {
	if !d.Imported {
		return ""
	}
	w := fmt.Sprintf("The certificate in %s was imported into ACM, so ACM won't renew it.", need.Field)
	if !d.Expires.IsZero() {
		w += fmt.Sprintf(" It expires on %s;", d.Expires.Format("2 January 2006"))
	}
	return w + " import a new version before it expires."
}
