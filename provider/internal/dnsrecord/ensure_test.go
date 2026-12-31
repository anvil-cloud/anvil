package dnsrecord

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/pulumi/pulumi-go-provider/infer"
)

type fakeZone struct {
	records map[string]string
	adds    int
	addErr  error
	// raced is the value another stack adds while ours fails.
	raced string
}

func (z *fakeZone) find(_ context.Context, name string) (string, error) { return z.records[name], nil }
func (z *fakeZone) types(context.Context, string) ([]string, error) {
	return []string{"A", "MX", "TXT", "AAAA"}, nil
}
func (z *fakeZone) add(_ context.Context, name, value string) error {
	z.adds++
	if z.raced != "" {
		z.records[name] = z.raced
	}
	if z.addErr != nil {
		return z.addErr
	}
	z.records[name] = value
	return nil
}

func create(t *testing.T, z *fakeZone, dryRun bool) error {
	t.Helper()
	old := openZone
	openZone = func(context.Context, ValidationRecordArgs) (zone, error) { return z, nil }
	defer func() { openZone = old }()
	resp, err := (&ValidationRecord{}).Create(context.Background(), infer.CreateRequest[ValidationRecordArgs]{
		Inputs: ValidationRecordArgs{Provider: "route53", ZoneID: "Z", Name: "_x.app.example.com.", Value: "_y.acm-validations.aws."},
		DryRun: dryRun,
	})
	if err == nil && resp.Output.Fqdn != "_x.app.example.com" {
		t.Errorf("fqdn = %q", resp.Output.Fqdn)
	}
	return err
}

func TestCreate(t *testing.T) {
	const name, value = "_x.app.example.com", "_y.acm-validations.aws"
	cases := []struct {
		name string
		zone fakeZone
		adds int
		err  string
	}{
		{"adds a missing record", fakeZone{}, 1, ""},
		{"reuses the same record", fakeZone{records: map[string]string{name: value + "."}}, 0, ""},
		{"never overwrites another value", fakeZone{records: map[string]string{name: "other"}}, 0, "never overwrites"},
		{"same record added by another stack meanwhile", fakeZone{addErr: errors.New("already exists"), raced: value}, 1, ""},
		{"refused", fakeZone{addErr: errors.New("AccessDenied")}, 1, "AccessDenied"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.zone.records == nil {
				c.zone.records = map[string]string{}
			}
			err := create(t, &c.zone, false)
			if (err == nil) != (c.err == "") || (err != nil && !strings.Contains(err.Error(), c.err)) {
				t.Errorf("error = %v, want %q", err, c.err)
			}
			if c.zone.adds != c.adds {
				t.Errorf("adds = %d, want %d", c.zone.adds, c.adds)
			}
		})
	}
}

func TestPreviewAddsNothing(t *testing.T) {
	z := &fakeZone{records: map[string]string{}}
	if err := create(t, z, true); err != nil || z.adds != 0 {
		t.Errorf("err = %v, adds = %d", err, z.adds)
	}
}
