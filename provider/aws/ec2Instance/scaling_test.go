package ec2instance

import "testing"

func TestValidateScaling(t *testing.T) {
	scaled := func(mutate func(*Ec2InstanceArgs)) Ec2InstanceArgs {
		a := baseArgs()
		a.Scaling = &Ec2InstanceScalingArgs{Min: 1, Max: 3}
		mutate(&a)
		return a
	}
	tests := []struct {
		name string
		args Ec2InstanceArgs
		want string
	}{
		{"valid", scaled(func(a *Ec2InstanceArgs) {}), ""},
		{"min over max", scaled(func(a *Ec2InstanceArgs) { a.Scaling.Min = 4 }), "is more than"},
		{"max zero", scaled(func(a *Ec2InstanceArgs) { a.Scaling.Max = 0 }), "max ≥ 1"},
		{"cpu target", scaled(func(a *Ec2InstanceArgs) { a.Scaling.CpuTarget = 150 }), "cpuTarget"},
		{"fallback other arch", scaled(func(a *Ec2InstanceArgs) { a.Scaling.FallbackTypes = []string{"t3.small"} }), "one image can't run on both"},
		{"fallback same arch", scaled(func(a *Ec2InstanceArgs) { a.Scaling.FallbackTypes = []string{"t4g.medium", "m7g.medium"} }), ""},
		{"fallback duplicate", scaled(func(a *Ec2InstanceArgs) { a.Scaling.FallbackTypes = []string{"t4g.small"} }), "listed twice"},
		{"drain too long", scaled(func(a *Ec2InstanceArgs) { a.Scaling.Drain = &Ec2InstanceDrainArgs{Timeout: 9000} }), "drain.timeout"},
		{"max lifetime", scaled(func(a *Ec2InstanceArgs) { a.Scaling.MaxLifetime = 400 }), "maxLifetime"},
		{"data volume", scaled(func(a *Ec2InstanceArgs) {
			a.Storage = &Ec2InstanceStorageArgs{Data: &Ec2InstanceDataVolumeArgs{Size: 10}}
		}), "storage.data can't be used with scaling"},
		{"termination protection", scaled(func(a *Ec2InstanceArgs) { a.TerminationProtection = true }), "terminationProtection"},
		{"instance hatch", scaled(func(a *Ec2InstanceArgs) {
			a.Hatch = map[string]map[string]interface{}{"ec2Instance": {"ebsOptimized": true}}
		}), "hatch.ec2Instance doesn't apply"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantErr(t, validateScaling("app", tt.args), tt.want)
		})
	}
}

func TestDeployment(t *testing.T) {
	d := resolveDeployment(nil)
	if d.MinHealthy != 100 || d.MaxHealthy != 200 || d.Warmup != 300 || !d.Rollback {
		t.Errorf("defaults = %+v, want no-downtime 100/200, 300 s warmup, rollback", d)
	}
	withCheckpoints := resolveDeployment(&Ec2InstanceDeploymentArgs{Checkpoints: []int{20, 100}})
	if withCheckpoints.CheckpointWait != 3600 {
		t.Errorf("checkpointWait default = %d, want 3600", withCheckpoints.CheckpointWait)
	}

	ip := func(n int) *int { return &n }
	tests := []struct {
		name string
		d    Ec2InstanceDeploymentArgs
		want string
	}{
		{"defaults", Ec2InstanceDeploymentArgs{}, ""},
		{"rolling with a dip", Ec2InstanceDeploymentArgs{MinHealthy: ip(50), MaxHealthy: ip(100)}, ""},
		{"no room to replace", Ec2InstanceDeploymentArgs{MaxHealthy: ip(100)}, "no box can be replaced"},
		{"max over 200", Ec2InstanceDeploymentArgs{MaxHealthy: ip(250)}, "maxHealthy must be 100–200"},
		{"gap over 100", Ec2InstanceDeploymentArgs{MinHealthy: ip(50), MaxHealthy: ip(200)}, "at most 100"},
		{"checkpoints not ascending", Ec2InstanceDeploymentArgs{Checkpoints: []int{50, 20}}, "must go up"},
		{"wait without checkpoints", Ec2InstanceDeploymentArgs{CheckpointWait: 60}, "needs checkpoints"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := baseArgs()
			a.Scaling = &Ec2InstanceScalingArgs{Min: 1, Max: 2}
			d := tt.d
			a.Deployment = &d
			wantErr(t, validateDeployment("app", a), tt.want)
		})
	}

	if got := peakBoxes(&Ec2InstanceScalingArgs{Max: 3}, resolveDeployment(nil)); got != 6 {
		t.Errorf("peakBoxes = %d, want 6", got)
	}
}
