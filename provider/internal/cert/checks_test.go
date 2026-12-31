package cert

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCheck(t *testing.T) {
	need := Need{Field: "certificateArn.nonprod", Region: "us-east-1", RegionWhy: "CloudFront needs us-east-1",
		Account: "111111111111", Hosts: []string{"app.dev.example.com"}}
	good := Details{Status: "ISSUED", Names: []string{"app.dev.example.com"}}
	cases := []struct {
		name    string
		arn     string
		details *Details
		readErr error
		err     string
		warning string
	}{
		{"good", dev, &good, nil, "", ""},
		{"wrong region", strings.Replace(dev, "us-east-1", "eu-west-1", 1), &good, nil, "is in eu-west-1", ""},
		{"wrong account", staging, &good, nil, "belongs to account 222222222222", ""},
		{"pending", dev, &Details{Status: "PENDING_VALIDATION", Names: good.Names}, nil, "add its validation record", ""},
		{"expired", dev, &Details{Status: "EXPIRED", Names: good.Names}, nil, "status is EXPIRED", ""},
		{"not covered", dev, &Details{Status: "ISSUED", Names: []string{"*.example.com"}}, nil, "doesn't cover app.dev.example.com", ""},
		{"missing", dev, nil, ErrNotFound, "ACM has no certificate", ""},
		{"not allowed to read", dev, nil, errors.New("AccessDenied"), "", "allow acm:DescribeCertificate on " + dev},
		{"imported", dev, &Details{Status: "ISSUED", Imported: true, Names: good.Names, Expires: time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)}, nil, "", "expires on 1 March 2027"},
	}
	old := Describe
	defer func() { Describe = old }()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			Describe = func(context.Context, string) (*Details, error) { return c.details, c.readErr }
			warnings, err := Check(context.Background(), c.arn, need)
			if (err == nil) != (c.err == "") || (err != nil && !strings.Contains(err.Error(), c.err)) {
				t.Errorf("error = %v, want %q", err, c.err)
			}
			if got := strings.Join(warnings, "\n"); (got == "") != (c.warning == "") || !strings.Contains(got, c.warning) {
				t.Errorf("warnings = %q, want %q", got, c.warning)
			}
		})
	}
}
