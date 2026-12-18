package ec2instance

import (
	"fmt"
	"regexp"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ssm"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// defaultAmiParameters are the public SSM parameters for the latest Amazon
// Linux 2023 AMI, which ships with the SSM agent, per architecture.
var defaultAmiParameters = map[string]string{
	"arm64":  "/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-arm64",
	"x86_64": "/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-x86_64",
}

// graviton matches Graviton (arm64) instance families: a1, and a "g" right
// after the generation number (t4g, m7g, c7gn, r8gd, x2gd, im4gn, is4gen).
// g4dn and g5 are x86 GPU families: their "g" is the family letter.
var graviton = regexp.MustCompile(`^(a1|[a-z]+[0-9]+g[a-z0-9-]*)\.`)

// architecture picks the default AMI's architecture from the instance type,
// so an x86 type never gets an arm64 AMI or the other way round.
func architecture(instanceType string) string {
	if graviton.MatchString(instanceType) {
		return "arm64"
	}
	return "x86_64"
}

// burstableFamily matches the instance families that earn CPU credits.
var burstableFamily = regexp.MustCompile(`^t[234][a-z]*\.`)

// burstable reports whether the instance type earns CPU credits (t2, t3,
// t3a, t4g). AWS launches t3 and t4g as "unlimited", which bills for
// sustained CPU above baseline; Anvil sets "standard" so cost stays flat.
// "unlimited" is a hatch override.
func burstable(instanceType string) bool {
	return burstableFamily.MatchString(instanceType)
}

// image is the resolved AMI for the instance.
type image struct {
	ami pulumi.StringInput
	// latest is the current AL2023 AMI ID when the default image is used.
	latest string
	// followLatest is true when the instance moves to each new AL2023
	// release (patching: replace). Otherwise the default image is read at
	// creation and kept.
	followLatest bool
}

func (img image) isDefault() bool { return img.latest != "" }

// resolveImage reads the default AL2023 AMI unless ami is pinned.
func resolveImage(ctx *pulumi.Context, name, instanceType string, args Ec2InstanceArgs, parent pulumi.Resource) (image, error) {
	if args.Ami != nil {
		return image{ami: args.Ami}, nil
	}
	paramName := defaultAmiParameters[architecture(instanceType)]
	param, err := ssm.LookupParameter(ctx, &ssm.LookupParameterArgs{Name: paramName}, pulumi.Parent(parent))
	if err != nil {
		return image{}, fmt.Errorf("ec2 instance %q: failed to read AMI parameter %s: %w", name, paramName, err)
	}
	return image{
		ami:          pulumi.String(param.Value),
		latest:       param.Value,
		followLatest: args.Patching != nil && args.Patching.Method == patchReplace,
	}, nil
}

// checkArchitectureChange fails preview when the instance type moves to the
// other architecture while the default image is used: the existing AMI can't
// boot on it, and replacing the instance must be the user's explicit choice.
func checkArchitectureChange(name string, existing *existingInstance, instanceType string, img image) error {
	if existing == nil || !img.isDefault() {
		return nil
	}
	from, to := architecture(existing.instanceType), architecture(instanceType)
	if from == to {
		return nil
	}
	return fmt.Errorf("ec2 instance %q: instanceType %s → %s changes the architecture (%s → %s), and the current AMI only runs on %s. "+
		"To move, set ami to an %s image (e.g. the latest AL2023 for %s), which replaces the instance", name,
		existing.instanceType, instanceType, from, to, from, to, to)
}

// pinnedImageChange says whether a pinned ami differs from the one the
// instance runs, which replaces it. False when either can't be read at
// preview (a first deploy, or ami given as an output).
func pinnedImageChange(existing *existingInstance, img image) (string, bool) {
	if existing == nil || existing.ami == "" || img.isDefault() {
		return "", false
	}
	pinned, ok := img.ami.(pulumi.String)
	if !ok || string(pinned) == existing.ami {
		return "", false
	}
	return string(pinned), true
}

// warnPinnedImageChange says plainly that moving ami replaces the instance.
func warnPinnedImageChange(ctx *pulumi.Context, name string, args Ec2InstanceArgs, existing *existingInstance, img image, parent pulumi.Resource) {
	to, changes := pinnedImageChange(existing, img)
	if !changes {
		return
	}
	msg := fmt.Sprintf("%s: ami %s → %s, so the instance is REPLACED.", name, existing.ami, to)
	if args.Storage == nil || args.Storage.Data == nil {
		msg += " Root volume contents are lost (no storage.data)."
	} else {
		msg += " Root volume contents are lost; the data volume is detached and reattached to the new instance."
	}
	warn(ctx, parent, msg)
}
