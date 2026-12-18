package ec2instance

import (
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// The default AMI must match the instance type's architecture, and only the
// families that earn CPU credits get "standard" credits.
func TestInstanceFamilies(t *testing.T) {
	tests := []struct {
		instanceType string
		arch         string
		burstable    bool
	}{
		{"t4g.nano", "arm64", true},
		{"t3.micro", "x86_64", true},
		{"t3a.small", "x86_64", true},
		{"t2.micro", "x86_64", true},
		{"m7g.large", "arm64", false},
		{"c7gn.xlarge", "arm64", false},
		{"r8gd.large", "arm64", false},
		{"im4gn.large", "arm64", false},
		{"a1.medium", "arm64", false},
		{"m7i.large", "x86_64", false},
		{"g4dn.xlarge", "x86_64", false},
		{"g5g.xlarge", "arm64", false},
		{"trn1.2xlarge", "x86_64", false},
		{"trn2.48xlarge", "x86_64", false},
	}
	for _, tt := range tests {
		t.Run(tt.instanceType, func(t *testing.T) {
			if got := architecture(tt.instanceType); got != tt.arch {
				t.Errorf("architecture = %s, want %s", got, tt.arch)
			}
			if got := burstable(tt.instanceType); got != tt.burstable {
				t.Errorf("burstable = %v, want %v", got, tt.burstable)
			}
		})
	}
}

func TestCheckArchitectureChange(t *testing.T) {
	def := image{ami: nil, latest: "ami-new"}
	existing := &existingInstance{instanceType: "t4g.small", ami: "ami-old"}
	if err := checkArchitectureChange("app", existing, "t3.small", def); err == nil {
		t.Error("arm64 → x86_64 with the default image must fail")
	}
	if err := checkArchitectureChange("app", existing, "m7g.large", def); err != nil {
		t.Errorf("same architecture must pass: %v", err)
	}
	if err := checkArchitectureChange("app", existing, "t3.small", image{}); err != nil {
		t.Errorf("a pinned ami is the user's choice: %v", err)
	}
	if err := checkArchitectureChange("app", nil, "t3.small", def); err != nil {
		t.Errorf("first deploy must pass: %v", err)
	}
}

func TestPinnedImageChange(t *testing.T) {
	box := &existingInstance{ami: "ami-old"}
	cases := []struct {
		name     string
		existing *existingInstance
		img      image
		changes  bool
	}{
		{"first deploy", nil, image{ami: pulumi.String("ami-new")}, false},
		{"same pinned image", box, image{ami: pulumi.String("ami-old")}, false},
		{"pinned image moves", box, image{ami: pulumi.String("ami-new")}, true},
		{"default image is ignored after creation", box, image{ami: pulumi.String("ami-new"), latest: "ami-new"}, false},
		{"ami only known at deploy", box, image{ami: pulumi.String("ami-new").ToStringOutput()}, false},
	}
	for _, c := range cases {
		if _, got := pinnedImageChange(c.existing, c.img); got != c.changes {
			t.Errorf("%s: changes = %v, want %v", c.name, got, c.changes)
		}
	}
}
