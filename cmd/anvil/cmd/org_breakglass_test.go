package cmd

import (
	"strings"
	"testing"
)

func TestBreakGlassAdvice(t *testing.T) {
	cases := []struct {
		name  string
		users []breakGlassUser
		want  string // "" means ready
	}{
		{"none", nil, "no break-glass user yet"},
		{"no MFA", []breakGlassUser{{Name: "break-glass-1"}}, "break-glass-1 has no MFA device, so break glass can't be used yet"},
		{"ready", []breakGlassUser{{Name: "break-glass-1", MFA: true}}, ""},
		{"one ready, one without", []breakGlassUser{{Name: "break-glass-1", MFA: true}, {Name: "break-glass-2"}}, "break-glass-2 has no MFA device"},
	}
	for _, c := range cases {
		got := breakGlassAdvice("emergency", "885879439479", "damien+emergency@anvilcloud.dev", c.users)
		if c.want == "" && got != "" {
			t.Errorf("%s: want ready, got %q", c.name, got)
		}
		if c.want != "" && !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	if got := breakGlassAdvice("emergency", "1", "damien+emergency@anvilcloud.dev", nil); !strings.Contains(got, "Recover the root user from damien+emergency@anvilcloud.dev") {
		t.Errorf("setup steps should name the recovery email: %q", got)
	}
}
