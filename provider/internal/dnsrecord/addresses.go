package dnsrecord

import (
	"context"
	"slices"
)

// AddressRecords returns which of A, AAAA and CNAME a name has. Sites use it to
// find a record that's in the way before they change anything.
func AddressRecords(ctx context.Context, provider, zoneID, roleArn, name string) ([]string, error) {
	z, err := openZone(ctx, ValidationRecordArgs{Provider: provider, ZoneID: zoneID, RoleArn: roleArn})
	if err != nil {
		return nil, err
	}
	types, err := z.types(ctx, clean(name))
	return slices.DeleteFunc(types, func(t string) bool { return t != "A" && t != "AAAA" && t != "CNAME" }), err
}
