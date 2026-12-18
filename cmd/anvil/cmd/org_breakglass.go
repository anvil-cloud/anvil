package cmd

// Break-glass readiness for anvil org preview/deploy. Org creates
// OrganizationAccountAccessRole everywhere, but the break-glass-* users in the
// emergency account are made by hand (Org never holds their credentials), so
// until one exists with MFA, break glass can't be used. Design:
// contributing/design/org/02-break-glass.md (One-time setup).

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

const breakGlassUserPrefix = "break-glass-"

// breakGlassUser is a break-glass-* user and whether it has MFA.
type breakGlassUser struct {
	Name string
	MFA  bool
}

// checkBreakGlass warns, with the setup steps, until the emergency account
// has a break-glass-* user with MFA. Read-only; never fails the run.
func checkBreakGlass(ctx context.Context, cfg aws.Config, plan *orgPlan, st orgState) {
	var emergency *orgPlanAccount
	for i := range plan.Accounts {
		if plan.Accounts[i].Core == "emergency" {
			emergency = &plan.Accounts[i]
		}
	}
	if emergency == nil {
		return
	}
	id, ok := st.Accounts[emergency.Name]
	if !ok || id == "" {
		fmt.Printf("  ℹ Break glass is set up when %s is created; preview then shows how to add the break-glass users.\n\n", emergency.Name)
		return
	}
	users, err := listBreakGlassUsers(ctx, cfg, id)
	if err != nil {
		printWarn(fmt.Sprintf("Couldn't check the break-glass users in %s (%s): %v", emergency.Name, id, err))
		fmt.Println()
		return
	}
	if msg := breakGlassAdvice(emergency.Name, id, emergency.Email, users); msg != "" {
		printWarn(msg)
		fmt.Println()
	}
}

// breakGlassAdvice is the warning for the users found, or "" when break glass
// is ready.
func breakGlassAdvice(name, id, email string, users []breakGlassUser) string {
	var ready, noMFA []string
	for _, u := range users {
		if u.MFA {
			ready = append(ready, u.Name)
		} else {
			noMFA = append(noMFA, u.Name)
		}
	}
	if len(ready) > 0 {
		if len(noMFA) > 0 {
			return fmt.Sprintf("%s: %s %s no MFA device, so %s can't use break glass. Add a hardware MFA device to each.",
				name, strings.Join(noMFA, ", "), pick(len(noMFA) == 1, "has", "have"), pick(len(noMFA) == 1, "it", "they"))
		}
		return ""
	}
	if len(noMFA) > 0 {
		return fmt.Sprintf("%s (%s): %s %s no MFA device, so break glass can't be used yet.\n"+
			"    Sign in as root and add a hardware MFA device to each. Break glass requires MFA.",
			name, id, strings.Join(noMFA, ", "), pick(len(noMFA) == 1, "has", "have"))
	}
	recovery := "the account's root email"
	if email != "" {
		recovery = email
	}
	return fmt.Sprintf("%s (%s): no break-glass user yet, so break glass can't be used.\n"+
		"    1. Recover the root user from %s (Forgot password on the root sign-in page) and add\n"+
		"       2+ hardware MFA devices. Keep the password and devices offline.\n"+
		"    2. As root, create IAM user break-glass-1 (and break-glass-2), each with a console\n"+
		"       password and its own hardware MFA device.\n"+
		"    3. Give each an inline policy allowing sts:AssumeRole on\n"+
		"       arn:aws:iam::*:role/OrganizationAccountAccessRole.\n"+
		"    4. Run anvil org preview again to check.",
		name, id, recovery)
}

// listBreakGlassUsers reads the emergency account's break-glass-* users
// through anvil-org-automation (which Org's deployers can assume).
func listBreakGlassUsers(ctx context.Context, cfg aws.Config, id string) ([]breakGlassUser, error) {
	arn := fmt.Sprintf("arn:aws:iam::%s:role/anvil-org-automation", id)
	provider := stscreds.NewAssumeRoleProvider(sts.NewFromConfig(cfg), arn, func(o *stscreds.AssumeRoleOptions) {
		o.RoleSessionName = "anvil-org-preview"
	})
	member := cfg.Copy()
	member.Credentials = aws.NewCredentialsCache(provider)
	client := iam.NewFromConfig(member)

	var users []breakGlassUser
	pages := iam.NewListUsersPaginator(client, &iam.ListUsersInput{})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, u := range page.Users {
			name := aws.ToString(u.UserName)
			if !strings.HasPrefix(name, breakGlassUserPrefix) {
				continue
			}
			mfa, err := client.ListMFADevices(ctx, &iam.ListMFADevicesInput{UserName: u.UserName})
			if err != nil {
				return nil, err
			}
			users = append(users, breakGlassUser{Name: name, MFA: len(mfa.MFADevices) > 0})
		}
	}
	return users, nil
}
