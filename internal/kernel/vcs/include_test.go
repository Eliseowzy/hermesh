package vcs

import (
	"strings"
	"testing"
)

func TestIncludePathspecs(t *testing.T) {
	for in, want := range map[string]string{
		"apps/a/Signing.local.xcconfig\n":     ":(literal)apps/a/Signing.local.xcconfig",
		"/config/\n# note\n!config/x\n":       ":(literal)config",
		"apps/*/local.json\nsecrets/**/key\n": ":(literal)apps :(literal)secrets",
		".env\napps/a/x\n":                    "",
		"config/\n":                           "",
		"**/local.json\n":                     "",
		"\n":                                  "",
	} {
		if got := strings.Join(includePathspecs(in), " "); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
