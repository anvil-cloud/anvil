package cert

import (
	"strings"
	"testing"
)

func TestCovers(t *testing.T) {
	cases := []struct {
		names string
		host  string
		want  bool
	}{
		{"app.example.com", "app.example.com", true},
		{"APP.example.com", "app.Example.com", true},
		{"*.example.com", "app.example.com", true},
		{"*.example.com", "app.dev.example.com", false},
		{"*.example.com", "example.com", false},
		{"*.dev.example.com", "app.dev.example.com", true},
		{"example.com", "app.example.com", false},
		{"*.example.com", "app.notexample.com", false},
		{"example.com,*.example.com", "example.com", true},
	}
	for _, c := range cases {
		if got := Covers(strings.Split(c.names, ","), c.host); got != c.want {
			t.Errorf("Covers(%s, %s) = %v", c.names, c.host, got)
		}
	}
}
