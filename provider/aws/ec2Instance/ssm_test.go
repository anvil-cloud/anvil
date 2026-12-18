package ec2instance

import (
	"strings"
	"testing"
)

func TestValidateSsm(t *testing.T) {
	a := baseArgs()
	a.Ssm = &Ec2InstanceSsmArgs{}
	wantErr(t, validateSsm("app", a), "ssm.enabled must be true")
	a.Ssm = &Ec2InstanceSsmArgs{Enabled: true, SessionLogging: &Ec2InstanceSessionLoggingArgs{}}
	wantErr(t, validateSsm("app", a), "needs logGroupArn")
}

// The session policy must stay minimal: no ssm:GetParameter, no ec2messages.
func TestSessionPolicy(t *testing.T) {
	for _, bad := range []string{"GetParameter", "ec2messages", "s3:"} {
		if strings.Contains(sessionPolicy, bad) {
			t.Errorf("session policy contains %q", bad)
		}
	}
	doc, _ := sessionLoggingPolicy("arn:aws:logs:r:1:log-group:sessions", "", "arn:aws:kms:r:1:key/k")
	if !strings.Contains(doc, "log-group:sessions:log-stream:*") || !strings.Contains(doc, "kms:GenerateDataKey") || strings.Contains(doc, "s3:PutObject") {
		t.Errorf("logging policy = %s", doc)
	}
}
