package aws_test

import (
	"encoding/json"
	"reflect"
	"sort"
	"sync"
	"testing"

	"github.com/anvil-cloud/anvil/provider/aws/ec2Instance"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

type policyMocks struct {
	mu       sync.Mutex
	policies map[string]string // resource name → policy JSON
}

func (m *policyMocks) NewResource(args pulumi.MockResourceArgs) (string, resource.PropertyMap, error) {
	if args.TypeToken == "aws:iam/rolePolicy:RolePolicy" {
		m.mu.Lock()
		m.policies[args.Name] = args.Inputs["policy"].StringValue()
		m.mu.Unlock()
	}
	return args.Name + "_id", args.Inputs, nil
}

func (m *policyMocks) Call(args pulumi.MockCallArgs) (resource.PropertyMap, error) {
	return resource.PropertyMap{}, nil
}

type fakeTarget struct{}

func (fakeTarget) Name() string { return "worker" }
func (fakeTarget) RoleARN() pulumi.StringOutput {
	return pulumi.String("arn:aws:iam::123456789012:role/worker").ToStringOutput()
}

const (
	instanceArn = "arn:aws:ec2:us-east-1:123456789012:instance/i-0abc"
)

// Grants that need an action AWS only accepts on "*" put just that action in
// a separate "-unscoped" policy; everything else is scoped to the one ARN.
func TestGrantsScopeEverythingButUnscopableActions(t *testing.T) {
	type statement struct {
		Action   []string
		Resource []string
	}
	tests := []struct {
		name  string
		grant func(ctx *pulumi.Context) error
		want  map[string]statement
	}{
		{
			"instance start/stop",
			func(ctx *pulumi.Context) error {
				i := &ec2instance.Ec2Instance{}
				if err := ctx.RegisterComponentResource("anvil:aws:Ec2Instance", "app", i); err != nil {
					return err
				}
				// Set after registering: registration resets output fields.
				i.Arn = pulumi.String(instanceArn).ToStringOutput()
				return i.GrantStartStop(ctx, fakeTarget{})
			},
			// Start and stop only: no ec2:DescribeInstances, which AWS only
			// grants on "*" (every instance in the account).
			map[string]statement{
				"-worker-startstop": {[]string{"ec2:StartInstances", "ec2:StopInstances"}, []string{instanceArn}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &policyMocks{policies: map[string]string{}}
			if err := pulumi.RunErr(tt.grant, pulumi.WithMocks("project", "stack", m)); err != nil {
				t.Fatal(err)
			}
			if len(m.policies) != len(tt.want) {
				t.Fatalf("got %d policies %v, want %d", len(m.policies), m.policies, len(tt.want))
			}
			for suffix, want := range tt.want {
				var doc struct{ Statement []statement }
				// The component's name is empty here, so names start at the suffix.
				if err := json.Unmarshal([]byte(m.policies[suffix]), &doc); err != nil {
					t.Fatalf("policy %q: %v (have %v)", suffix, err, m.policies)
				}
				if len(doc.Statement) != 1 {
					t.Fatalf("policy %q has %d statements, want 1", suffix, len(doc.Statement))
				}
				got := doc.Statement[0]
				sort.Strings(got.Action)
				if !reflect.DeepEqual(got, want) {
					t.Errorf("policy %q = %+v, want %+v", suffix, got, want)
				}
			}
		})
	}
}
