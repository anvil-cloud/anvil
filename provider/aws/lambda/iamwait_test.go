package lambda

import (
	"testing"
	"time"
)

func TestIamWaitOnlyForANewRole(t *testing.T) {
	now := time.Date(2026, 12, 18, 4, 0, 0, 0, time.UTC)
	cases := []struct {
		name       string
		createDate string
		want       time.Duration
	}{
		{"role created this deploy", now.Add(-3 * time.Second).Format(time.RFC3339), roleSettleTime},
		{"slow attachment, still this deploy", now.Add(-90 * time.Second).Format(time.RFC3339), roleSettleTime},
		{"role from an earlier deploy", now.Add(-10 * time.Minute).Format(time.RFC3339), 0},
		{"just past the window", now.Add(-newRoleWindow).Format(time.RFC3339), 0},
		{"clock a little behind AWS", now.Add(5 * time.Second).Format(time.RFC3339), roleSettleTime},
		{"unreadable date", "not-a-date", 0},
		{"empty date", "", 0},
	}
	for _, c := range cases {
		if got := iamWait(c.createDate, now); got != c.want {
			t.Errorf("%s: iamWait(%q) = %v, want %v", c.name, c.createDate, got, c.want)
		}
	}
}
