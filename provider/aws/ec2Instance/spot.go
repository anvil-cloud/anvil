package ec2instance

import (
	"fmt"
	"strconv"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Ec2InstanceSpotArgs runs the instance on Spot capacity: often 60–90%
// cheaper, but AWS can take it back with two minutes' notice.
type Ec2InstanceSpotArgs struct {
	// Enabled must be true.
	Enabled bool `pulumi:"enabled"`

	// OnInterruption is what happens when AWS takes the capacity back:
	// "stop" (disks kept, memory lost; it starts again when capacity
	// returns) or "hibernate" (memory saved to the root volume first, so
	// processes resume). Single instances only: a group replaces interrupted
	// boxes. Default: "stop".
	OnInterruption string `pulumi:"onInterruption,optional"`

	// MaxPrice caps the hourly price in USD. AWS recommends leaving it unset:
	// a low cap means more interruptions. Default: the on-demand price.
	MaxPrice float64 `pulumi:"maxPrice,optional"`
}

func spotEnabled(args Ec2InstanceArgs) bool {
	return args.Spot != nil && args.Spot.Enabled
}

func hibernates(args Ec2InstanceArgs) bool {
	return spotEnabled(args) && args.Spot.OnInterruption == "hibernate"
}

func validateSpot(name string, args Ec2InstanceArgs) error {
	s := args.Spot
	if s == nil {
		return nil
	}
	if !s.Enabled {
		return fmt.Errorf("ec2 instance %q: spot.enabled must be true; remove spot for on-demand", name)
	}
	switch s.OnInterruption {
	case "", "stop", "hibernate":
	default:
		return fmt.Errorf("ec2 instance %q: spot.onInterruption must be \"stop\" or \"hibernate\", got %q", name, s.OnInterruption)
	}
	if s.OnInterruption != "" && args.Scaling != nil {
		return fmt.Errorf("ec2 instance %q: spot.onInterruption doesn't apply with scaling: AWS terminates interrupted boxes and the group replaces them", name)
	}
	if s.MaxPrice < 0 {
		return fmt.Errorf("ec2 instance %q: spot.maxPrice must be positive", name)
	}
	return nil
}

// checkHibernation needs the root volume to hold the instance's memory plus
// the image. AWS gives no multiplier; this is the floor.
func checkHibernation(name string, args Ec2InstanceArgs, typeInfo *instanceTypeInfo, img *imageInfo) error {
	if !hibernates(args) || typeInfo == nil {
		return nil
	}
	if !typeInfo.hibernationSupported {
		return fmt.Errorf("ec2 instance %q: %s doesn't support hibernation; use spot.onInterruption: \"stop\" or another type", name, args.InstanceType)
	}
	memGiB := (typeInfo.memoryMiB + 1023) / 1024
	if memGiB >= 150 {
		return fmt.Errorf("ec2 instance %q: hibernation needs less than 150 GiB of memory; %s has %d GiB", name, args.InstanceType, memGiB)
	}
	imageGiB := 8
	if img != nil && img.rootSize > 0 {
		imageGiB = img.rootSize
	}
	need := memGiB + imageGiB
	root := 0
	if args.Storage != nil && args.Storage.Root != nil {
		root = args.Storage.Root.Size
	}
	if root < need {
		return fmt.Errorf("ec2 instance %q: storage.root.size %d GiB can't hold hibernation for %s (%d GiB memory + %d GiB image). Use at least %d",
			name, root, args.InstanceType, memGiB, imageGiB, need)
	}
	return nil
}

// spotMarketOptions are the instance's Spot settings. Always a persistent
// request: it's what lets an interrupted instance stop (or hibernate) and
// start again, instead of being terminated with its root volume.
func spotMarketOptions(s *Ec2InstanceSpotArgs) pulumi.Map {
	behavior := "stop"
	if s.OnInterruption == "hibernate" {
		behavior = "hibernate"
	}
	options := pulumi.Map{
		"spotInstanceType":             pulumi.String("persistent"),
		"instanceInterruptionBehavior": pulumi.String(behavior),
	}
	if s.MaxPrice > 0 {
		options["maxPrice"] = pulumi.String(strconv.FormatFloat(s.MaxPrice, 'f', -1, 64))
	}
	return pulumi.Map{
		"marketType":  pulumi.String("spot"),
		"spotOptions": options,
	}
}
