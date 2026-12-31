package dnsrecord

import (
	"context"
	"fmt"
	"strings"
)

// zone is the part of a DNS provider's API this resource uses.
type zone interface {
	// find returns the CNAME's value, or "" when there isn't one.
	find(ctx context.Context, name string) (string, error)
	add(ctx context.Context, name, value string) error
	// types lists the types of the records name has.
	types(ctx context.Context, name string) ([]string, error)
}

// openZone connects to the record's DNS provider. Tests replace it.
var openZone = func(ctx context.Context, in ValidationRecordArgs) (zone, error) {
	if in.Provider == "cloudflare" {
		return openCloudflare(in)
	}
	return openRoute53(ctx, in)
}

// ensure adds the record, or reuses it when it already has the right value.
func ensure(ctx context.Context, z zone, in ValidationRecordArgs) error {
	name, value := clean(in.Name), clean(in.Value)
	check := func() (exists bool, err error) {
		current, err := z.find(ctx, name)
		if err != nil {
			return false, fmt.Errorf("couldn't read the validation record %s: %w", name, err)
		}
		if current != "" && clean(current) != value {
			return true, fmt.Errorf("%s already exists with a different value (%s, not %s); Anvil never overwrites a record, so delete it if nothing needs it",
				name, clean(current), value)
		}
		return current != "", nil
	}
	if exists, err := check(); exists || err != nil {
		return err
	}
	addErr := z.add(ctx, name, value)
	if addErr == nil {
		return nil
	}
	// Another stack may have added the same record in the meantime.
	if exists, err := check(); exists && err == nil {
		return nil
	}
	return fmt.Errorf("couldn't add the validation record %s: %w", name, addErr)
}

// clean drops the trailing dot and lowercases, so names and values compare.
func clean(s string) string { return strings.ToLower(strings.TrimSuffix(s, ".")) }
