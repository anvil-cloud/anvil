package ec2instance

import (
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func TestValidatePatching(t *testing.T) {
	sched := &Ec2InstanceScheduleArgs{Cron: "0 3 ? * SUN *", Timezone: "Australia/Sydney"}
	withSsm := func(p *Ec2InstancePatchingArgs) Ec2InstanceArgs {
		a := baseArgs()
		a.Ssm = &Ec2InstanceSsmArgs{Enabled: true}
		a.Patching = p
		return a
	}
	tests := []struct {
		name string
		args Ec2InstanceArgs
		want string
	}{
		{"scan", withSsm(&Ec2InstancePatchingArgs{Method: "scan", Schedule: sched}), ""},
		{"inPlace never", withSsm(&Ec2InstancePatchingArgs{Method: "inPlace", Schedule: sched, Reboot: "never"}), ""},
		{"scan no schedule", withSsm(&Ec2InstancePatchingArgs{Method: "scan"}), "needs a schedule"},
		{"replace", withSsm(&Ec2InstancePatchingArgs{Method: "replace"}), ""},
		{"replace with schedule", withSsm(&Ec2InstancePatchingArgs{Method: "replace", Schedule: sched}), "remove patching.schedule"},
		{"reboot on scan", withSsm(&Ec2InstancePatchingArgs{Method: "scan", Schedule: sched, Reboot: "never"}), "only applies to method"},
		{"bad method", withSsm(&Ec2InstancePatchingArgs{Method: "auto"}), "patching.method must be"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantErr(t, validatePatching("app", tt.args), tt.want)
		})
	}
	pinned := withSsm(&Ec2InstancePatchingArgs{Method: "replace"})
	pinned.Ami = pulumi.String("ami-1")
	wantErr(t, validatePatching("app", pinned), "remove ami")
}

func TestPatchDocument(t *testing.T) {
	scan, err := patchDocument(&Ec2InstancePatchingArgs{Method: "scan"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(scan, "dnf upgrade") {
		t.Error("scan must not install anything")
	}
	for _, want := range []string{"AWS-RunPatchBaseline", `"Operation":"Scan"`, "Custom:AL2023Release"} {
		if !strings.Contains(scan, want) {
			t.Errorf("scan document lacks %q", want)
		}
	}

	inPlace, _ := patchDocument(&Ec2InstancePatchingArgs{Method: "inPlace"})
	for _, want := range []string{"dnf upgrade --releasever=latest -y", "reboot-hint-marker", "exit 194", "Custom:AL2023Release"} {
		if !strings.Contains(inPlace, want) {
			t.Errorf("inPlace document lacks %q", want)
		}
	}
	never, _ := patchDocument(&Ec2InstancePatchingArgs{Method: "inPlace", Reboot: "never"})
	if strings.Contains(never, "exit 194") {
		t.Error("reboot: never must not reboot")
	}
}
