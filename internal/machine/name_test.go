package machine

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestValidateName(t *testing.T) {
	valid := map[string]string{
		"MacBook Pro":           "MacBook Pro",
		"My-PC":                 "My-PC",
		"工作室 Mac":               "工作室 Mac",
		"我的电脑":                  "我的电脑",
		"🏠 Home Mini":           "🏠 Home Mini",
		"  My   Mac \t\n ":      "My Mac",
		"GPU #1 (Prod)":         "GPU #1 (Prod)",
		strings.Repeat("a", 64): strings.Repeat("a", 64),
		strings.Repeat("机", 21): strings.Repeat("机", 21), // 63 bytes
	}
	for in, want := range valid {
		got, err := ValidateName(in)
		if err != nil || got != want {
			t.Errorf("ValidateName(%q) = %q, %v; want %q, nil", in, got, err, want)
		}
	}

	invalid := []string{
		"",
		"   ",
		"\t\n",
		"Home/Work",
		"/",
		"a/b/c",
		strings.Repeat("a", 65),
		strings.Repeat("机", 22), // 66 bytes > 64
	}
	for _, in := range invalid {
		if got, err := ValidateName(in); err == nil {
			t.Errorf("ValidateName(%q) = %q, nil; want error", in, got)
		}
	}
}

func TestCleanAndSanitizeName(t *testing.T) {
	for in, want := range map[string]string{
		"MacBook Pro":     "MacBook Pro",
		"我的电脑":            "我的电脑",
		"  Home / Work  ": "Home - Work",
		"Home/Work":       "Home-Work",
		"/leading/":       "leading",
		"///":             "",
		"   \t\n  ":       "",
	} {
		if got := CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q; want %q", in, got, want)
		}
	}
	if got := SanitizeName("///"); got != "machine" {
		t.Errorf("SanitizeName(%q) = %q; want %q", "///", got, "machine")
	}
	if got := SanitizeName("   "); got != "machine" {
		t.Errorf("SanitizeName(%q) = %q; want %q", "   ", got, "machine")
	}
	longUTF8 := CleanName(strings.Repeat("机", 30))
	if len(longUTF8) > MaxNameBytes || !utf8.ValidString(longUTF8) || longUTF8 == "" {
		t.Errorf("CleanName(long UTF-8) = %q (len=%d, valid=%v)", longUTF8, len(longUTF8), utf8.ValidString(longUTF8))
	}
}
