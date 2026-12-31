package dnsrecord

import (
	"context"
	"slices"
	"testing"
)

func TestAddressRecordsIgnoresOtherTypes(t *testing.T) {
	old := openZone
	openZone = func(context.Context, ValidationRecordArgs) (zone, error) { return &fakeZone{}, nil }
	defer func() { openZone = old }()
	got, err := AddressRecords(context.Background(), "route53", "Z", "", "Example.com.")
	if err != nil || !slices.Equal(got, []string{"A", "AAAA"}) {
		t.Errorf("got %v, %v", got, err)
	}
}
