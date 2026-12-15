package role

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"strings"
	"unicode"

	"github.com/anvil-cloud/anvil/provider/internal/hatch"
	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	p "github.com/pulumi/pulumi-go-provider"
	"github.com/pulumi/pulumi-go-provider/infer"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	c "github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
)

// Compile-time check: Role must implement provider.GrantTarget
var _ provider.GrantTarget = (*Role)(nil)

const (
	defaultMaxSessionSeconds = 3600  // 1 hour, the AWS minimum
	maxMaxSessionSeconds     = 43200 // 12 hours, the AWS maximum
)

// RoleCondition is one IAM condition: Test (the operator, e.g.
// "StringEquals" or "StringLike"), the context key and the values.
type RoleCondition struct {
	// Test is the condition operator, e.g. "StringEquals" or "StringLike".
	Test string `pulumi:"test"`

	// Variable is the context key, e.g. "token.actions.githubusercontent.com:sub".
	Variable string `pulumi:"variable"`

	// Values are the values to match. Several values match any of them.
	Values []string `pulumi:"values"`
}

// RoleFederatedTrustArgs lets identities from an OIDC provider assume the
// role with sts:AssumeRoleWithWebIdentity.
type RoleFederatedTrustArgs struct {
	// ProviderArn is the ARN of the IAM OIDC identity provider, e.g.
	// "arn:aws:iam::123456789012:oidc-provider/token.actions.githubusercontent.com".
	ProviderArn pulumi.StringInput `pulumi:"providerArn"`

	// Conditions limit which identities may assume the role. At least one is
	// required: without one, every identity the provider issues tokens for
	// (e.g. every GitHub repository) could assume it.
	Conditions []RoleCondition `pulumi:"conditions"`
}

// RoleTrustArgs says who may assume the role. At least one of Services,
// Principals or Federated is required: a role nobody can assume is a
// mistake, and a role anybody can assume is never created.
type RoleTrustArgs struct {
	// Services are AWS service principals, e.g. "lambda.amazonaws.com".
	Services []string `pulumi:"services,optional"`

	// Principals are AWS account IDs or IAM role/user ARNs, e.g.
	// "123456789012" or "arn:aws:iam::123456789012:role/ci".
	// "*" is rejected.
	Principals []string `pulumi:"principals,optional"`

	// ExternalId requires callers to pass this sts:ExternalId when assuming
	// the role. Use it when a third party assumes the role from its account.
	ExternalId string `pulumi:"externalId,optional"`

	// Federated trusts an OIDC identity provider, e.g. GitHub Actions.
	Federated *RoleFederatedTrustArgs `pulumi:"federated,optional"`
}

// RoleStatement is one inline policy statement.
type RoleStatement struct {
	// Actions are the IAM actions, e.g. ["s3:GetObject"]. Wildcards
	// ("*", "s3:*", "s3:Get*") are rejected unless Justification is set.
	Actions []string `pulumi:"actions"`

	// Resources are the ARNs the actions apply to. Accepts outputs. "*" and
	// ARNs with a wildcard service, region, account or resource are rejected
	// unless Justification is set. Paths like "arn:aws:s3:::bucket/*" are fine.
	Resources pulumi.StringArrayInput `pulumi:"resources"`

	// Justification allows wildcards in this statement and records why. It is
	// logged at preview and kept in the statement's Sid, so it shows next to
	// the wildcard in the IAM console.
	Justification string `pulumi:"justification,optional"`
}

// RoleManagedPolicy attaches an existing managed policy. Anvil can't check
// a managed policy for wildcards, so every attachment needs a justification.
type RoleManagedPolicy struct {
	// Arn is the managed policy ARN. Accepts outputs.
	Arn pulumi.StringInput `pulumi:"arn"`

	// Justification records why the role needs this policy. Logged at
	// preview. It also names the attachment, so it must be unique per role.
	Justification string `pulumi:"justification"`
}

// RoleArgs defines the inputs for an Anvil-managed IAM role.
type RoleArgs struct {
	// Trust says who may assume the role. Required.
	Trust RoleTrustArgs `pulumi:"trust"`

	// Statements are inline policy statements. Grants from other Anvil
	// resources (e.g. queue.grantSendMessage(role)) add more.
	Statements []RoleStatement `pulumi:"statements,optional"`

	// ManagedPolicies attaches existing managed policies, each with a
	// justification. Prefer statements or grants.
	ManagedPolicies []RoleManagedPolicy `pulumi:"managedPolicies,optional"`

	// PermissionsBoundary is the ARN of a managed policy that caps what the
	// role can do, whatever its other policies allow.
	PermissionsBoundary pulumi.StringInput `pulumi:"permissionsBoundary,optional"`

	// MaxSessionDuration is the longest session, in seconds, a caller can
	// request. 3600 to 43200. Default: 3600 (1 hour).
	MaxSessionDuration int `pulumi:"maxSessionDuration,optional"`

	// Description is shown in the IAM console.
	Description string `pulumi:"description,optional"`

	Hatch map[string]map[string]interface{} `pulumi:"hatch,optional"`
}

// Role is the Anvil-managed IAM role component resource.
type Role struct {
	pulumi.ResourceState

	// Arn is the ARN of the role.
	Arn pulumi.StringOutput `pulumi:"arn"`

	// RoleName is the physical name of the role.
	RoleName pulumi.StringOutput `pulumi:"roleName"`

	name string
}

func (r *Role) Name() string {
	return r.name
}

func (r *Role) RoleARN() pulumi.StringOutput {
	return r.Arn
}

func (r *Role) Annotate(a infer.Annotator) {
	a.SetToken("aws", "Role")
	a.Describe(&r, "An Anvil-managed IAM role. The trust policy is explicit, inline statements are checked for wildcards, managed policies need a justification, and sessions last at most 1 hour by default. Other Anvil resources can grant to it like they grant to a Lambda.")
}

// policyStatement is a statement in an IAM policy document.
type policyStatement struct {
	Sid       string                         `json:"Sid,omitempty"`
	Effect    string                         `json:"Effect"`
	Principal map[string][]string            `json:"Principal,omitempty"`
	Action    []string                       `json:"Action"`
	Resource  []string                       `json:"Resource,omitempty"`
	Condition map[string]map[string][]string `json:"Condition,omitempty"`
}

type policyDocument struct {
	Version   string            `json:"Version"`
	Statement []policyStatement `json:"Statement"`
}

func marshalPolicy(statements []policyStatement) (string, error) {
	b, err := json.Marshal(policyDocument{Version: "2012-10-17", Statement: statements})
	if err != nil {
		return "", fmt.Errorf("failed to marshal IAM policy: %w", err)
	}
	return string(b), nil
}

// trustPolicy builds the assume-role policy from the trust args. The
// federated provider ARN may be an output, so it is passed in resolved.
func trustPolicy(name string, trust RoleTrustArgs, providerArn string) (string, error) {
	if err := validateTrust(name, trust); err != nil {
		return "", err
	}
	var statements []policyStatement

	principal := map[string][]string{}
	if len(trust.Services) > 0 {
		principal["Service"] = trust.Services
	}
	if len(trust.Principals) > 0 {
		principal["AWS"] = trust.Principals
	}
	if len(principal) > 0 {
		var conditions map[string]map[string][]string
		if trust.ExternalId != "" {
			conditions = map[string]map[string][]string{
				"StringEquals": {"sts:ExternalId": {trust.ExternalId}},
			}
		}
		statements = append(statements, policyStatement{
			Effect:    "Allow",
			Principal: principal,
			Action:    []string{"sts:AssumeRole"},
			Condition: conditions,
		})
	}

	if trust.Federated != nil {
		conditions := map[string]map[string][]string{}
		for _, c := range trust.Federated.Conditions {
			if conditions[c.Test] == nil {
				conditions[c.Test] = map[string][]string{}
			}
			conditions[c.Test][c.Variable] = append(conditions[c.Test][c.Variable], c.Values...)
		}
		statements = append(statements, policyStatement{
			Effect:    "Allow",
			Principal: map[string][]string{"Federated": {providerArn}},
			Action:    []string{"sts:AssumeRoleWithWebIdentity"},
			Condition: conditions,
		})
	}

	return marshalPolicy(statements)
}

// validateTrust checks the trust args' plain values.
func validateTrust(name string, trust RoleTrustArgs) error {
	if len(trust.Services) == 0 && len(trust.Principals) == 0 && trust.Federated == nil {
		return fmt.Errorf("role %q: trust needs at least one service, principal or federated provider", name)
	}
	for _, pr := range trust.Principals {
		if strings.Contains(pr, "*") {
			return fmt.Errorf("role %q: trust principal %q has a wildcard; name the account or role that may assume it", name, pr)
		}
	}
	if trust.ExternalId != "" && len(trust.Principals) == 0 {
		return fmt.Errorf("role %q: trust.externalId only applies to principals", name)
	}
	if f := trust.Federated; f != nil {
		if f.ProviderArn == nil {
			return fmt.Errorf("role %q: trust.federated.providerArn is required", name)
		}
		if len(f.Conditions) == 0 {
			return fmt.Errorf("role %q: trust.federated needs at least one condition; without one, any identity the provider issues tokens for could assume the role", name)
		}
		for i, c := range f.Conditions {
			if c.Test == "" || c.Variable == "" || len(c.Values) == 0 {
				return fmt.Errorf("role %q: trust.federated.conditions[%d] needs test, variable and values", name, i)
			}
		}
	}
	return nil
}

// wildcardAction reports whether an action matches more than one action.
func wildcardAction(action string) bool {
	return strings.Contains(action, "*")
}

// wildcardResource reports whether a resource can match more than one named
// resource: "*", an ARN with a wildcard partition, service, region or
// account, or a wildcard anywhere in the resource name ("table/*",
// "table/ord*", "arn:aws:s3:::uploads*"). Paths under a named resource
// ("arn:aws:s3:::uploads/*", "table/orders/index/*") are not wildcards.
func wildcardResource(resource string) bool {
	if resource == "*" {
		return true
	}
	parts := strings.SplitN(resource, ":", 6)
	if len(parts) < 6 {
		return strings.Contains(resource, "*")
	}
	for _, part := range parts[1:5] {
		if strings.Contains(part, "*") {
			return true
		}
	}
	res := parts[5]
	// S3 ARNs have no resource type: "bucket" or "bucket/key". Everywhere
	// else the name follows a type: "table/orders", "function:name".
	if parts[2] != "s3" {
		if i := strings.IndexAny(res, "/:"); i >= 0 {
			res = res[i+1:]
		}
	}
	if i := strings.IndexAny(res, "/:"); i >= 0 {
		res = res[:i]
	}
	return strings.Contains(res, "*")
}

// validateStatement checks a statement's actions, which are plain values.
func validateStatement(name string, i int, st RoleStatement) error {
	if len(st.Actions) == 0 {
		return fmt.Errorf("role %q: statements[%d] needs at least one action", name, i)
	}
	if st.Justification != "" {
		return nil
	}
	for _, a := range st.Actions {
		if wildcardAction(a) {
			return fmt.Errorf("role %q: statements[%d] action %q is a wildcard; list the actions, or set justification to allow it", name, i, a)
		}
	}
	return nil
}

// validateResources checks a statement's resources once they resolve.
func validateResources(name string, i int, st RoleStatement, resources []string) error {
	if len(resources) == 0 {
		return fmt.Errorf("role %q: statements[%d] needs at least one resource", name, i)
	}
	if st.Justification != "" {
		return nil
	}
	for _, r := range resources {
		if wildcardResource(r) {
			return fmt.Errorf("role %q: statements[%d] resource %q is a wildcard; name the resources, or set justification to allow it", name, i, r)
		}
	}
	return nil
}

func statementJSON(st RoleStatement, resources []string) policyStatement {
	return policyStatement{Sid: sid(st.Justification), Effect: "Allow", Action: st.Actions, Resource: resources}
}

// sid turns a justification into a statement ID. IAM only allows letters
// and digits, so words are joined in CamelCase: "describe has no resource
// type" becomes "DescribeHasNoResourceType".
func sid(justification string) string {
	var b strings.Builder
	for _, word := range strings.FieldsFunc(justification, func(r rune) bool {
		return !(r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)))
	}) {
		b.WriteString(strings.ToUpper(word[:1]) + word[1:])
	}
	out := b.String()
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}

// managedPolicyKey names a managed policy attachment from its justification:
// stable when the list is reordered, unlike an index.
func managedPolicyKey(justification string) string {
	h := fnv.New32a()
	h.Write([]byte(justification))
	return fmt.Sprintf("%08x", h.Sum32())
}

// validateManagedPolicies checks every attachment has a justification and
// that no two share one (the justification names the attachment).
func validateManagedPolicies(name string, policies []RoleManagedPolicy) error {
	seen := map[string]bool{}
	for i, mp := range policies {
		if mp.Arn == nil {
			return fmt.Errorf("role %q: managedPolicies[%d] needs an arn", name, i)
		}
		if strings.TrimSpace(mp.Justification) == "" {
			return fmt.Errorf("role %q: managedPolicies[%d] needs a justification; Anvil can't check a managed policy for wildcards", name, i)
		}
		if seen[mp.Justification] {
			return fmt.Errorf("role %q: managedPolicies[%d] repeats the justification %q; each attachment needs its own", name, i, mp.Justification)
		}
		seen[mp.Justification] = true
	}
	return nil
}

// resolveMaxSession applies the default and checks the AWS range.
func resolveMaxSession(name string, seconds int) (int, error) {
	if seconds == 0 {
		return defaultMaxSessionSeconds, nil
	}
	if seconds < defaultMaxSessionSeconds || seconds > maxMaxSessionSeconds {
		return 0, fmt.Errorf("role %q: maxSessionDuration must be between %d and %d seconds, got %d", name, defaultMaxSessionSeconds, maxMaxSessionSeconds, seconds)
	}
	return seconds, nil
}

func NewRole(ctx *pulumi.Context, name string, args RoleArgs, opts ...pulumi.ResourceOption) (*Role, error) {
	if err := validateTrust(name, args.Trust); err != nil {
		return nil, err
	}
	if err := validateManagedPolicies(name, args.ManagedPolicies); err != nil {
		return nil, err
	}
	maxSession, err := resolveMaxSession(name, args.MaxSessionDuration)
	if err != nil {
		return nil, err
	}
	// Resources may be outputs, so they are checked once they resolve.
	for i, st := range args.Statements {
		if err := validateStatement(name, i, st); err != nil {
			return nil, err
		}
	}

	r := &Role{name: name}

	provider.NewContext(ctx)

	conf := c.New(ctx, "anvil")
	stage := conf.Require("stage")
	stageId := conf.Require("stageId")

	opts = provider.WithDefault(opts, true)

	if err := ctx.RegisterComponentResource(p.GetTypeToken(ctx), name, r, opts...); err != nil {
		return nil, err
	}

	// ── 1. Role ────────────────────────────────────────
	providerArn := pulumi.String("").ToStringOutput()
	if args.Trust.Federated != nil {
		providerArn = args.Trust.Federated.ProviderArn.ToStringOutput()
	}
	assumeRolePolicy := providerArn.ApplyT(func(arn string) (string, error) {
		return trustPolicy(name, args.Trust, arn)
	}).(pulumi.StringOutput)

	roleMap := pulumi.Map{
		"name":               pulumi.String(provider.PhysicalName(stage, name, "role", stageId)),
		"assumeRolePolicy":   assumeRolePolicy,
		"maxSessionDuration": pulumi.Int(maxSession),
		"tags": pulumi.StringMap{
			"ManagedBy": pulumi.String("anvil"),
		},
	}
	if args.Description != "" {
		roleMap["description"] = pulumi.String(args.Description)
	}
	if args.PermissionsBoundary != nil {
		roleMap["permissionsBoundary"] = args.PermissionsBoundary
	}
	role := &iam.Role{}
	if err := ctx.RegisterResource("aws:iam/role:Role", name+"-role", hatch.Merge(args.Hatch["role"], roleMap), role, pulumi.Parent(r)); err != nil {
		return nil, fmt.Errorf("failed to create role %q: %w", name, err)
	}

	// ── 2. Inline statements ───────────────────────────
	// One policy for all statements. A justified statement carries its
	// justification as its Sid, so the reason shows next to the wildcard.
	for i, st := range args.Statements {
		if st.Justification != "" {
			ctx.Log.Warn(fmt.Sprintf("⚠ %s: statements[%d] may use wildcards. Justification: %q", name, i, st.Justification), &pulumi.LogArgs{Resource: r})
		}
	}
	if len(args.Statements) > 0 {
		if err := r.inlinePolicy(ctx, name+"-policy", role, args.Statements); err != nil {
			return nil, err
		}
	}

	// ── 3. Managed policies ────────────────────────────
	for _, mp := range args.ManagedPolicies {
		ctx.Log.Warn(fmt.Sprintf("⚠ %s: managed policy attached, not checked for wildcards. Justification: %q", name, mp.Justification), &pulumi.LogArgs{Resource: r})
		if _, err := iam.NewRolePolicyAttachment(ctx, fmt.Sprintf("%s-managed-%s", name, managedPolicyKey(mp.Justification)), &iam.RolePolicyAttachmentArgs{
			Role:      role.Name,
			PolicyArn: mp.Arn,
		}, pulumi.Parent(r)); err != nil {
			return nil, fmt.Errorf("failed to attach a managed policy to role %q: %w", name, err)
		}
	}

	// ── 4. Wire outputs ────────────────────────────────
	r.Arn = role.Arn
	r.RoleName = role.Name

	ctx.RegisterResourceOutputs(r, pulumi.Map{
		"arn":      role.Arn,
		"roleName": role.Name,
	})

	return r, nil
}

// inlinePolicy creates one RolePolicy holding the statements, validating
// their resources once they resolve.
func (r *Role) inlinePolicy(ctx *pulumi.Context, resourceName string, role *iam.Role, statements []RoleStatement) error {
	resources := make([]interface{}, len(statements))
	for i, st := range statements {
		if st.Resources == nil {
			return fmt.Errorf("role %q: statements[%d] needs at least one resource", r.name, i)
		}
		resources[i] = st.Resources.ToStringArrayOutput()
	}
	policy := pulumi.All(resources...).ApplyT(func(resolved []interface{}) (string, error) {
		out := make([]policyStatement, len(statements))
		for i, st := range statements {
			res := resolved[i].([]string)
			if err := validateResources(r.name, i, st, res); err != nil {
				return "", err
			}
			out[i] = statementJSON(st, res)
		}
		return marshalPolicy(out)
	}).(pulumi.StringOutput)

	if _, err := iam.NewRolePolicy(ctx, resourceName, &iam.RolePolicyArgs{
		Role:   role.Name,
		Policy: policy,
	}, pulumi.Parent(r)); err != nil {
		return fmt.Errorf("failed to create inline policy for role %q: %w", r.name, err)
	}
	return nil
}
