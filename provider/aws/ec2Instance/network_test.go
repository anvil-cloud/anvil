package ec2instance

import (
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func TestValidateNetwork(t *testing.T) {
	ok := func() Ec2InstanceVpcArgs { return baseArgs().Vpc }
	tests := []struct {
		name   string
		mutate func(*Ec2InstanceVpcArgs)
		want   string
	}{
		{"valid", func(v *Ec2InstanceVpcArgs) {}, ""},
		{"no vpc id", func(v *Ec2InstanceVpcArgs) { v.VpcId = nil }, "vpc.vpcId is required"},
		{"no subnet", func(v *Ec2InstanceVpcArgs) { v.PrivateSubnetIds = nil }, "set vpc.subnetId or vpc.privateSubnetIds"},
		{"nat not enabled", func(v *Ec2InstanceVpcArgs) { v.Nat = &Ec2InstanceNatArgs{} }, "nat.enabled must be true"},
		{"nat without vpc nat", func(v *Ec2InstanceVpcArgs) { v.HasNat = false; v.Nat = &Ec2InstanceNatArgs{Enabled: true} }, "the VPC has no NAT"},
		{"nat duplicate port", func(v *Ec2InstanceVpcArgs) { v.Nat = &Ec2InstanceNatArgs{Enabled: true, Ports: []int{443, 443}} }, "listed twice"},
		{"cidr not ipv4", func(v *Ec2InstanceVpcArgs) { v.CIDRs = []Ec2InstanceVpcCidrArgs{{Range: "::/0", Ports: []int{443}}} }, "not an IPv4 CIDR"},
		{"cidr without ports", func(v *Ec2InstanceVpcArgs) { v.CIDRs = []Ec2InstanceVpcCidrArgs{{Range: "10.0.0.0/8"}} }, "needs at least one port"},
		{"public cidr without nat", func(v *Ec2InstanceVpcArgs) {
			v.HasNat = false
			v.CIDRs = []Ec2InstanceVpcCidrArgs{{Range: "52.95.0.0/16", Ports: []int{443}}}
		}, "public range"},
		{"private cidr without nat", func(v *Ec2InstanceVpcArgs) {
			v.HasNat = false
			v.CIDRs = []Ec2InstanceVpcCidrArgs{{Range: "10.20.0.0/16", Ports: []int{5432}}}
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := ok()
			tt.mutate(&v)
			wantErr(t, validateNetwork("app", v), tt.want)
		})
	}
}

func TestNatPorts(t *testing.T) {
	if got := natPorts(Ec2InstanceVpcArgs{}); got != nil {
		t.Errorf("no nat → %v, want none", got)
	}
	if got := natPorts(Ec2InstanceVpcArgs{Nat: &Ec2InstanceNatArgs{Enabled: true}}); len(got) != 1 || got[0] != 443 {
		t.Errorf("default → %v, want [443]", got)
	}
	if got := natPorts(Ec2InstanceVpcArgs{Nat: &Ec2InstanceNatArgs{Enabled: true, Ports: []int{80, 443}}}); len(got) != 2 {
		t.Errorf("explicit ports → %v, want them as given", got)
	}
}

func TestIsPrivateCIDR(t *testing.T) {
	for cidr, want := range map[string]bool{
		"10.0.0.0/8": true, "10.1.2.0/24": true, "172.16.0.0/12": true, "172.31.0.0/16": true,
		"192.168.1.0/24": true, "100.64.0.0/10": true,
		"0.0.0.0/0": false, "8.8.8.8/32": false, "172.32.0.0/16": false, "10.0.0.0/7": false,
	} {
		_, n := mustParse(t, cidr)
		if got := isPrivateCIDR(n); got != want {
			t.Errorf("isPrivateCIDR(%s) = %v, want %v", cidr, got, want)
		}
	}
}

// The hash must be stable (same name, same subnet) and spread names out.
func TestSubnetIndex(t *testing.T) {
	if subnetIndex("api", 3) != subnetIndex("api", 3) {
		t.Fatal("subnetIndex must be deterministic")
	}
	seen := map[int]bool{}
	for _, n := range []string{"api", "worker", "bastion", "cron", "db", "cache", "queue", "web"} {
		i := subnetIndex(n, 3)
		if i < 0 || i >= 3 {
			t.Fatalf("subnetIndex(%q, 3) = %d", n, i)
		}
		seen[i] = true
	}
	if len(seen) < 2 {
		t.Error("eight names all hashed to one subnet")
	}
	if subnetIndex("api", 0) != 0 {
		t.Error("no subnets → 0")
	}
}

func TestPickSubnet(t *testing.T) {
	if _, hashed := pickSubnet("api", Ec2InstanceVpcArgs{SubnetId: pulumi.String("subnet-x")}); hashed {
		t.Error("an explicit subnetId is not hashed")
	}
	if _, hashed := pickSubnet("api", baseArgs().Vpc); !hashed {
		t.Error("a subnet from privateSubnetIds is hashed")
	}
}

func TestDescribeEgress(t *testing.T) {
	if got := describeEgress(Ec2InstanceVpcArgs{}); got != "none" {
		t.Errorf("got %q", got)
	}
	v := Ec2InstanceVpcArgs{
		Nat:   &Ec2InstanceNatArgs{Enabled: true},
		CIDRs: []Ec2InstanceVpcCidrArgs{{Range: "10.0.0.0/16", Ports: []int{5432, 6379}}},
	}
	want := "internet via NAT on tcp 443; 10.0.0.0/16 on tcp 5432, 6379"
	if got := describeEgress(v); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
