package ec2instance

import (
	"errors"
	"testing"
)

func TestKeyChanges(t *testing.T) {
	awsEbs := "arn:aws:kms:ap-southeast-2:111122223333:key/aaaa"
	mine := "arn:aws:kms:ap-southeast-2:111122223333:key/bbbb"
	box := &existingInstance{rootKmsKeyArn: awsEbs}
	cases := []struct {
		name     string
		existing *existingInstance
		want     wantedKey
		changes  bool
	}{
		{"first deploy", nil, wantedKey{arn: mine, known: true}, false},
		{"same key", box, wantedKey{arn: awsEbs, known: true}, false},
		{"same key by bare ID", box, wantedKey{arn: "aaaa", known: true}, false},
		{"aws/ebs to createKey, key not made yet", box, wantedKey{known: true}, true},
		{"aws/ebs to your own key", box, wantedKey{arn: mine, known: true}, true},
		{"createKey back to aws/ebs", &existingInstance{rootKmsKeyArn: mine}, wantedKey{arn: awsEbs, known: true}, true},
		{"key only known at deploy", box, wantedKey{}, false},
		{"root key unreadable", &existingInstance{}, wantedKey{arn: mine, known: true}, false},
	}
	for _, c := range cases {
		if got := keyChanges(c.existing, c.want); got != c.changes {
			t.Errorf("%s: keyChanges = %v, want %v", c.name, got, c.changes)
		}
	}
}

func TestAliasMissing(t *testing.T) {
	missing := errors.New("invoking aws:kms/getAlias:getAlias: 1 error occurred:\n\t* reading KMS Alias (alias/anvil/dev/worker-abc): empty result")
	denied := errors.New("reading KMS Alias (alias/anvil/dev/worker-abc): operation error KMS: ListAliases, AccessDeniedException")
	if !aliasMissing(missing) {
		t.Error("an alias that doesn't exist should count as missing")
	}
	if aliasMissing(denied) {
		t.Error("access denied must not count as missing")
	}
}
