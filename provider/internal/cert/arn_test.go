package cert

import "testing"

func TestParseARN(t *testing.T) {
	region, account, err := ParseARN(dev)
	if err != nil || region != "us-east-1" || account != "111111111111" {
		t.Errorf("got %q, %q, %v", region, account, err)
	}
	for _, bad := range []string{
		"", "certificate/aaa", "arn:aws:s3:::bucket",
		"arn:aws:acm:us-east-1::certificate/aaa",
		"arn:aws:acm:us-east-1:111111111111:other/aaa",
	} {
		if _, _, err := ParseARN(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
