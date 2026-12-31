package cert

import (
	"strings"
	"testing"
)

// Test ARNs: two in one account, one in another.
const (
	dev     = "arn:aws:acm:us-east-1:111111111111:certificate/aaa"
	staging = "arn:aws:acm:us-east-1:222222222222:certificate/bbb"
	dev2    = "arn:aws:acm:us-east-1:111111111111:certificate/ccc"
)

func TestPick(t *testing.T) {
	cases := []struct {
		name    string
		arns    []string
		account string
		want    string
		err     string
	}{
		{"matches the account", []string{dev, staging}, "222222222222", staging, ""},
		{"order doesn't matter", []string{staging, dev}, "222222222222", staging, ""},
		{"same ARN twice is one", []string{dev, dev}, "111111111111", dev, ""},
		{"none for the account", []string{dev, staging}, "444444444444", "", "no certificate for account 444444444444"},
		{"empty list", nil, "111111111111", "", "no certificate for account"},
		{"two for the account", []string{dev, dev2}, "111111111111", "", "two certificates for account"},
		{"not a certificate", []string{"arn:aws:s3:::bucket"}, "111111111111", "", "isn't an ACM certificate ARN"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Pick("certificateArn.nonprod", c.arns, c.account)
			if got != c.want || (err == nil) != (c.err == "") {
				t.Fatalf("got %q, %v", got, err)
			}
			if err != nil && !strings.Contains(err.Error(), c.err) {
				t.Errorf("error %q doesn't say %q", err, c.err)
			}
		})
	}
}
