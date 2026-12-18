package ec2instance

import (
	"fmt"
	"strings"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/kms"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// EBS can't re-key a volume in place: a new encryption key replaces the root
// volume, and with it the instance. Preview says so, because the root disk's
// contents are lost.

// wantedKey is the key this deploy will encrypt the volumes with.
type wantedKey struct {
	arn   string // "" with known means a key that doesn't exist yet
	known bool   // false when it can't be worked out at preview
}

// lookupWantedKey works out the key from encryption: aws/ebs when omitted, the
// created key by its alias, or kmsKeyArn when it's a plain value.
func lookupWantedKey(ctx *pulumi.Context, name, stage, stageId string, enc *Ec2InstanceEncryptionArgs, parent pulumi.Resource) wantedKey {
	switch {
	case enc == nil:
		return aliasTarget(ctx, "alias/aws/ebs", false, parent)
	case enc.CreateKey:
		return aliasTarget(ctx, createdKeyAlias(stage, name, stageId), true, parent)
	default:
		if v, ok := enc.KmsKeyArn.(pulumi.String); ok {
			return wantedKey{arn: string(v), known: true}
		}
		return wantedKey{} // an output: not known until deploy
	}
}

// aliasTarget reads the key an alias points at. With missingIsNew, an alias
// that doesn't exist yet means Anvil is about to create the key.
func aliasTarget(ctx *pulumi.Context, alias string, missingIsNew bool, parent pulumi.Resource) wantedKey {
	res, err := kms.LookupAlias(ctx, &kms.LookupAliasArgs{Name: alias}, pulumi.Parent(parent))
	if err != nil {
		if missingIsNew && aliasMissing(err) {
			return wantedKey{known: true}
		}
		return wantedKey{}
	}
	return wantedKey{arn: res.TargetKeyArn, known: true}
}

// aliasMissing says whether a LookupAlias error means the alias doesn't exist
// (the AWS provider says "empty result"), not that it couldn't be read.
func aliasMissing(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "empty result") || strings.Contains(msg, "not found")
}

// keyChanges says whether the instance's root volume would get a new key.
func keyChanges(existing *existingInstance, want wantedKey) bool {
	if existing == nil || existing.rootKmsKeyArn == "" || !want.known {
		return false
	}
	return !sameKey(existing.rootKmsKeyArn, want.arn)
}

// sameKey compares key ARNs, or a key ARN with a bare key ID.
func sameKey(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return a == b || strings.HasSuffix(a, "/"+b) || strings.HasSuffix(b, "/"+a)
}

func warnKeyChange(ctx *pulumi.Context, name string, existing *existingInstance, existingData *existingVolume, want wantedKey, parent pulumi.Resource) {
	if !keyChanges(existing, want) {
		return
	}
	msg := fmt.Sprintf("%s: the disk encryption key changes, so the instance is REPLACED (EBS can't re-key a volume in place). "+
		"Root volume contents are lost.", name)
	if existingData != nil {
		msg += " The data volume is re-created with the new key too: its contents are lost."
	}
	warn(ctx, parent, msg)
}
