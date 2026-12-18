package ec2instance

import (
	"fmt"
	"hash/fnv"
	"net"
	"strings"

	"github.com/anvil-cloud/anvil/provider/internal/vpcsg"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Ec2InstanceVpcCidrArgs is an outbound rule to one CIDR range on the listed
// TCP ports.
type Ec2InstanceVpcCidrArgs struct {
	// Range is the IPv4 CIDR block to allow outbound traffic to.
	Range string `pulumi:"range"`

	// Ports is the list of TCP ports to allow to this CIDR.
	Ports []int `pulumi:"ports"`
}

// Ec2InstanceNatArgs opens outbound traffic to the internet through the
// VPC's NAT.
type Ec2InstanceNatArgs struct {
	// Enabled must be true. Required so that nat: {} can't be written.
	Enabled bool `pulumi:"enabled"`

	// Ports are the TCP ports allowed out to 0.0.0.0/0. Replaces the default.
	// Default: [443].
	Ports []int `pulumi:"ports,optional"`
}

// Ec2InstanceVpcArgs places the instance in a VPC and declares its outbound
// access. Nothing can reach the instance except through grantNetworkAccess.
type Ec2InstanceVpcArgs struct {
	// VpcId is the ID of the VPC. Pass vpc.vpcId (or spread vpc.network).
	VpcId pulumi.StringInput `pulumi:"vpcId"`

	// PrivateSubnetIds are the subnets the instance may go in. A single
	// instance goes in one of them, picked by a hash of its name and kept
	// after creation; a group uses all of them. Ignored when SubnetId is set.
	PrivateSubnetIds pulumi.StringArrayInput `pulumi:"privateSubnetIds,optional"`

	// SubnetId places the instance in this subnet explicitly. Changing it
	// moves the instance, which replaces it.
	SubnetId pulumi.StringInput `pulumi:"subnetId,optional"`

	// HasNat says the VPC routes private subnets through NAT. Comes from the
	// Vpc (vpc.network); nat.enabled needs it.
	HasNat bool `pulumi:"hasNat,optional"`

	// NatPublicIps are the public IPs NAT traffic leaves from. Comes from the
	// Vpc (vpc.network). Credential pinning allows these addresses.
	NatPublicIps pulumi.StringArrayInput `pulumi:"natPublicIps,optional"`

	// Nat opens outbound traffic to the internet through NAT.
	Nat *Ec2InstanceNatArgs `pulumi:"nat,optional"`

	// CIDRs are scoped outbound destinations. A public range needs NAT.
	CIDRs []Ec2InstanceVpcCidrArgs `pulumi:"cidrs,optional"`

	// AllowAllOutbound adds the rule AWS puts on a new security group (all
	// traffic to 0.0.0.0/0). Off by default.
	AllowAllOutbound bool `pulumi:"allowAllOutbound,optional"`
}

const defaultNatPort = 443

// natPorts returns the ports opened to the internet, or nil without nat.
func natPorts(vpc Ec2InstanceVpcArgs) []int {
	if vpc.Nat == nil || !vpc.Nat.Enabled {
		return nil
	}
	if len(vpc.Nat.Ports) > 0 {
		return vpc.Nat.Ports
	}
	return []int{defaultNatPort}
}

// hasEgress reports whether the instance can send any traffic out through
// rules created here (VPC endpoint grants add more later).
func hasEgress(vpc Ec2InstanceVpcArgs) bool {
	return len(natPorts(vpc)) > 0 || len(vpc.CIDRs) > 0 || vpc.AllowAllOutbound
}

func validatePorts(name, field string, ports []int) error {
	seen := map[int]bool{}
	for _, port := range ports {
		if port < 1 || port > 65535 {
			return fmt.Errorf("ec2 instance %q: %s: %d is not a TCP port (1-65535)", name, field, port)
		}
		if seen[port] {
			return fmt.Errorf("ec2 instance %q: %s: port %d is listed twice", name, field, port)
		}
		seen[port] = true
	}
	return nil
}

// privateRanges are the address ranges that never route over the internet:
// RFC 1918 and the shared address space used by carrier-grade NAT.
var privateRanges = mustCIDRs("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10")

func mustCIDRs(cidrs ...string) []*net.IPNet {
	out := make([]*net.IPNet, len(cidrs))
	for i, c := range cidrs {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			panic(err)
		}
		out[i] = n
	}
	return out
}

// isPrivateCIDR reports whether the whole range sits inside a private range.
func isPrivateCIDR(cidr *net.IPNet) bool {
	ones, _ := cidr.Mask.Size()
	for _, r := range privateRanges {
		rOnes, _ := r.Mask.Size()
		if r.Contains(cidr.IP) && ones >= rOnes {
			return true
		}
	}
	return false
}

func validateNetwork(name string, vpc Ec2InstanceVpcArgs) error {
	if vpc.VpcId == nil {
		return fmt.Errorf("ec2 instance %q: vpc.vpcId is required", name)
	}
	if vpc.SubnetId == nil && vpc.PrivateSubnetIds == nil {
		return fmt.Errorf("ec2 instance %q: set vpc.subnetId or vpc.privateSubnetIds (spread vpc.network)", name)
	}
	if vpc.Nat != nil {
		if !vpc.Nat.Enabled {
			return fmt.Errorf("ec2 instance %q: vpc.nat.enabled must be true; remove nat to keep the instance off the internet", name)
		}
		if !vpc.HasNat {
			return fmt.Errorf("ec2 instance %q: vpc.nat is set but the VPC has no NAT. Add nat to the Vpc, or remove vpc.nat (spread vpc.network to pass hasNat)", name)
		}
		if err := validatePorts(name, "vpc.nat.ports", vpc.Nat.Ports); err != nil {
			return err
		}
	}
	for _, rule := range vpc.CIDRs {
		_, cidr, err := net.ParseCIDR(rule.Range)
		if err != nil || cidr.IP.To4() == nil {
			return fmt.Errorf("ec2 instance %q: vpc.cidrs: %q is not an IPv4 CIDR range", name, rule.Range)
		}
		if len(rule.Ports) == 0 {
			return fmt.Errorf("ec2 instance %q: vpc.cidrs range %q needs at least one port", name, rule.Range)
		}
		if err := validatePorts(name, fmt.Sprintf("vpc.cidrs %q", rule.Range), rule.Ports); err != nil {
			return err
		}
		if !isPrivateCIDR(cidr) && !vpc.HasNat {
			return fmt.Errorf("ec2 instance %q: vpc.cidrs: %s is a public range, and the VPC has no NAT to reach it", name, rule.Range)
		}
	}
	return nil
}

// subnetIndex picks a subnet from the list by a hash of the instance's name,
// so different instances tend to land in different zones.
func subnetIndex(name string, count int) int {
	if count <= 0 {
		return 0
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return int(h.Sum32() % uint32(count))
}

// pickSubnet resolves the subnet for a single instance. hashed is true when
// Anvil chose it; the instance then keeps it after creation.
func pickSubnet(name string, vpc Ec2InstanceVpcArgs) (subnet pulumi.StringInput, hashed bool) {
	if vpc.SubnetId != nil {
		return vpc.SubnetId, false
	}
	picked := vpc.PrivateSubnetIds.ToStringArrayOutput().ApplyT(func(ids []string) (string, error) {
		if len(ids) == 0 {
			return "", fmt.Errorf("ec2 instance %q: vpc.privateSubnetIds is empty", name)
		}
		return ids[subnetIndex(name, len(ids))], nil
	}).(pulumi.StringOutput)
	return picked, true
}

// createEgressRules adds the outbound rules declared in vpc to the instance's
// security group. Nothing inbound is ever created here.
func createEgressRules(ctx *pulumi.Context, name string, vpc Ec2InstanceVpcArgs, sgId pulumi.StringInput, parent pulumi.Resource) error {
	if vpc.AllowAllOutbound {
		if err := vpcsg.AllowAllOutbound(ctx, name, sgId, parent); err != nil {
			return err
		}
	}
	for _, port := range natPorts(vpc) {
		ruleName := fmt.Sprintf("%s-nat-%d", name, port)
		if port == defaultNatPort && (vpc.Nat == nil || len(vpc.Nat.Ports) == 0) {
			ruleName = name + "-https" // same logical name as before nat existed
		}
		if err := vpcsg.AddInternetEgressRule(ctx, ruleName, sgId, port, port, parent); err != nil {
			return err
		}
	}
	for _, rule := range vpc.CIDRs {
		for _, port := range rule.Ports {
			ruleName := fmt.Sprintf("%s-cidr-%s-%d", name, sanitizeCIDR(rule.Range), port)
			if err := vpcsg.AddCIDREgressRule(ctx, ruleName, sgId, rule.Range, port, port, parent); err != nil {
				return err
			}
		}
	}
	return nil
}

// describeEgress is the preview line listing the effective outbound rules.
func describeEgress(vpc Ec2InstanceVpcArgs) string {
	var parts []string
	if ports := natPorts(vpc); len(ports) > 0 {
		parts = append(parts, fmt.Sprintf("internet via NAT on tcp %s", joinPorts(ports)))
	}
	for _, rule := range vpc.CIDRs {
		parts = append(parts, fmt.Sprintf("%s on tcp %s", rule.Range, joinPorts(rule.Ports)))
	}
	if vpc.AllowAllOutbound {
		parts = append(parts, "everything (allowAllOutbound)")
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, "; ")
}

func joinPorts(ports []int) string {
	s := make([]string, len(ports))
	for i, p := range ports {
		s[i] = fmt.Sprint(p)
	}
	return strings.Join(s, ", ")
}

func sanitizeCIDR(cidr string) string {
	return strings.NewReplacer(".", "-", "/", "-", ":", "-").Replace(cidr)
}
