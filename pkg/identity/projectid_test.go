package identity

import (
	"strings"
	"testing"
)

func TestValidProjectID(t *testing.T) {
	for _, id := range []string{"app", "data_v2.1-x", "个人简历", "笔记-2026", "メモ", "がくせい", "이력서", "café", "резюме", "हिन्दी", strings.Repeat("字", 64)} {
		if !ValidProjectID(id) {
			t.Errorf("%q refused", id)
		}
	}
	for _, id := range []string{"", "App", "Резюме", "my app", "a/b", "个人/简历", "-app", ".app", "简历!", "🚀", "app️", "a​b", "a‮b", "́a",
		"café", "한", "a\xff", "a\n", strings.Repeat("字", 65)} {
		if ValidProjectID(id) {
			t.Errorf("%q accepted", id)
		}
	}
}

func TestProjectIDFromFolder(t *testing.T) {
	for _, c := range []struct{ folder, any, ascii string }{
		{"My App", "my-app", "my-app"},
		{".dotfiles", "dotfiles", "dotfiles"},
		{"个人简历", "个人简历", "project"},
		{"简历 2026", "简历-2026", "2026"},
		{"Café", "café", "caf-"}, // as macOS may give it
		{"❤️ App", "app", "app"},
		{"🚀", "project", "project"},
		{strings.Repeat("字", 70), strings.Repeat("字", 60), "project"},
	} {
		if got := ProjectIDFromFolder(c.folder, true, 60); got != c.any || !ValidProjectID(got) {
			t.Errorf("%q: %q, want %q", c.folder, got, c.any)
		}
		if got := ProjectIDFromFolder(c.folder, false, 60); got != c.ascii {
			t.Errorf("%q on an older machine: %q, want %q", c.folder, got, c.ascii)
		}
	}
}
