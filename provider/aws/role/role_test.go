package role

import (
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func TestTrustPolicy(t *testing.T) {
	const oidc = "arn:aws:iam::123456789012:oidc-provider/token.actions.githubusercontent.com"
	github := &RoleFederatedTrustArgs{
		ProviderArn: pulumi.String(oidc),
		Conditions: []RoleCondition{
			{Test: "StringEquals", Variable: "token.actions.githubusercontent.com:aud", Values: []string{"sts.amazonaws.com"}},
			{Test: "StringLike", Variable: "token.actions.githubusercontent.com:sub", Values: []string{"repo:acme/app:ref:refs/heads/main"}},
		},
	}
	tests := []struct {
		name    string
		trust   RoleTrustArgs
		want    string
		wantErr string
	}{
		{"service", RoleTrustArgs{Services: []string{"lambda.amazonaws.com"}},
			`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":["lambda.amazonaws.com"]},"Action":["sts:AssumeRole"]}]}`, ""},
		{"account with external id", RoleTrustArgs{Principals: []string{"123456789012"}, ExternalId: "abc"},
			`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"AWS":["123456789012"]},"Action":["sts:AssumeRole"],"Condition":{"StringEquals":{"sts:ExternalId":["abc"]}}}]}`, ""},
		{"github oidc", RoleTrustArgs{Federated: github},
			`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Federated":["` + oidc + `"]},"Action":["sts:AssumeRoleWithWebIdentity"],"Condition":{"StringEquals":{"token.actions.githubusercontent.com:aud":["sts.amazonaws.com"]},"StringLike":{"token.actions.githubusercontent.com:sub":["repo:acme/app:ref:refs/heads/main"]}}}]}`, ""},
		{"nobody", RoleTrustArgs{}, "", "trust needs at least one service, principal or federated provider"},
		{"anybody", RoleTrustArgs{Principals: []string{"*"}}, "", "has a wildcard"},
		{"any role in an account", RoleTrustArgs{Principals: []string{"arn:aws:iam::123456789012:role/*"}}, "", "has a wildcard"},
		{"external id without principals", RoleTrustArgs{Services: []string{"ec2.amazonaws.com"}, ExternalId: "abc"}, "", "externalId only applies to principals"},
		{"federated without conditions", RoleTrustArgs{Federated: &RoleFederatedTrustArgs{ProviderArn: pulumi.String(oidc)}}, "", "needs at least one condition"},
		{"federated condition without values", RoleTrustArgs{Federated: &RoleFederatedTrustArgs{ProviderArn: pulumi.String(oidc), Conditions: []RoleCondition{{Test: "StringEquals", Variable: "k"}}}}, "", "needs test, variable and values"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := trustPolicy("ci", tt.trust, oidc)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("policy = %s\nwant      %s", got, tt.want)
			}
		})
	}
}

// Wildcard actions and resources are rejected unless the statement carries a
// justification; paths under a named resource are not wildcards.
func TestStatementWildcards(t *testing.T) {
	tests := []struct {
		name          string
		actions       []string
		resources     []string
		justification string
		wantErr       string
	}{
		{"scoped", []string{"s3:GetObject"}, []string{"arn:aws:s3:::uploads/*"}, "", ""},
		{"named table and its indexes", []string{"dynamodb:Query"}, []string{"arn:aws:dynamodb:us-east-1:123456789012:table/orders/index/*"}, "", ""},
		{"every action", []string{"*"}, []string{"arn:aws:s3:::uploads"}, "", `action "*" is a wildcard`},
		{"every action of a service", []string{"s3:*"}, []string{"arn:aws:s3:::uploads"}, "", `action "s3:*" is a wildcard`},
		{"action prefix", []string{"s3:Get*"}, []string{"arn:aws:s3:::uploads"}, "", `action "s3:Get*" is a wildcard`},
		{"every resource", []string{"s3:GetObject"}, []string{"*"}, "", `resource "*" is a wildcard`},
		{"every bucket", []string{"s3:GetObject"}, []string{"arn:aws:s3:::*"}, "", "is a wildcard"},
		{"every table", []string{"dynamodb:Query"}, []string{"arn:aws:dynamodb:us-east-1:123456789012:table/*"}, "", "is a wildcard"},
		{"any account", []string{"sqs:SendMessage"}, []string{"arn:aws:sqs:us-east-1:*:orders"}, "", "is a wildcard"},
		{"bucket name prefix", []string{"s3:GetObject"}, []string{"arn:aws:s3:::uploads*"}, "", "is a wildcard"},
		{"table name prefix", []string{"dynamodb:Query"}, []string{"arn:aws:dynamodb:us-east-1:123456789012:table/ord*"}, "", "is a wildcard"},
		{"function versions", []string{"lambda:InvokeFunction"}, []string{"arn:aws:lambda:us-east-1:123456789012:function:api:*"}, "", ""},
		{"justified", []string{"ec2:DescribeInstances"}, []string{"*"}, "describe has no resource type", ""},
		{"no actions", nil, []string{"arn:aws:s3:::uploads"}, "", "needs at least one action"},
		{"no resources", []string{"s3:GetObject"}, nil, "", "needs at least one resource"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := RoleStatement{Actions: tt.actions, Justification: tt.justification}
			err := validateStatement("ci", 0, st)
			if err == nil {
				err = validateResources("ci", 0, st, tt.resources)
			}
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestResolveMaxSession(t *testing.T) {
	tests := []struct {
		in      int
		want    int
		wantErr bool
	}{{0, 3600, false}, {7200, 7200, false}, {43200, 43200, false}, {900, 0, true}, {50000, 0, true}}
	for _, tt := range tests {
		got, err := resolveMaxSession("ci", tt.in)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("resolveMaxSession(%d) = %d, %v; want %d, err %v", tt.in, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestSidKeepsJustificationReadable(t *testing.T) {
	if got := sid("describe has no resource type (AWS)"); got != "DescribeHasNoResourceTypeAWS" {
		t.Errorf("sid = %q", got)
	}
}

func TestValidateManagedPolicies(t *testing.T) {
	arn := pulumi.String("arn:aws:iam::aws:policy/ReadOnlyAccess")
	tests := []struct {
		name     string
		policies []RoleManagedPolicy
		wantErr  string
	}{
		{"justified", []RoleManagedPolicy{{Arn: arn, Justification: "audit tooling"}}, ""},
		{"no justification", []RoleManagedPolicy{{Arn: arn}}, "needs a justification"},
		{"repeated justification", []RoleManagedPolicy{{Arn: arn, Justification: "x"}, {Arn: arn, Justification: "x"}}, "repeats the justification"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateManagedPolicies("ci", tt.policies)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}
