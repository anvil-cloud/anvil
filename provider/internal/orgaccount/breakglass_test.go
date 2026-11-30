package orgaccount

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAccessRoleTrust_BreakGlassUsersWithMFAOnly(t *testing.T) {
	got, err := AccessRoleTrust("885879439479")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Statement []struct {
			Effect    string
			Action    string
			Principal struct{ AWS string }
			Condition map[string]map[string]string
		}
	}
	if err := json.Unmarshal([]byte(got), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Statement) != 1 {
		t.Fatalf("want one statement, got %s", got)
	}
	st := doc.Statement[0]
	if st.Effect != "Allow" || st.Action != "sts:AssumeRole" || st.Principal.AWS != "arn:aws:iam::885879439479:root" {
		t.Errorf("unexpected statement %+v", st)
	}
	if st.Condition["ArnLike"]["aws:PrincipalArn"] != "arn:aws:iam::885879439479:user/break-glass-*" {
		t.Errorf("must be limited to break-glass-* users: %s", got)
	}
	if st.Condition["Bool"]["aws:MultiFactorAuthPresent"] != "true" {
		t.Errorf("must require MFA: %s", got)
	}
	if strings.Contains(got, "role/") {
		t.Errorf("no role may be trusted: %s", got)
	}
}
