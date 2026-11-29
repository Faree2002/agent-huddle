package main

import "testing"

// S6: without arguments, the guided installer only runs for a person at a console. A hook entry
// that lost its arguments (stdin is a pipe from Claude Code) must exit silently instead.
func TestNoArgsAction(t *testing.T) {
	cases := []struct {
		goos        string
		interactive bool
		want        noArgs
	}{
		{"windows", true, noArgsSetup},
		{"windows", false, noArgsSilent},
		{"linux", true, noArgsUsage},
		{"linux", false, noArgsSilent},
		{"darwin", false, noArgsSilent},
	}
	for _, c := range cases {
		if got := noArgsAction(c.goos, c.interactive); got != c.want {
			t.Errorf("noArgsAction(%s, %v) = %v, want %v", c.goos, c.interactive, got, c.want)
		}
	}
}
