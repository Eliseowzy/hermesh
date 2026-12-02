package owner

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/hermeshai/hermesh/internal/machine"
)

func TestFreeName(t *testing.T) {
	taken := map[string]bool{"macbook-pro": true, "MacBook-Pro-2": true}
	if got := freeName("MacBook-Pro", taken); got != "MacBook-Pro-3" {
		t.Fatalf("freeName = %q", got)
	}
	long := strings.Repeat("a", machine.MaxNameBytes)
	if got := freeName(long, map[string]bool{long: true}); len(got) > machine.MaxNameBytes || !strings.HasSuffix(got, "-2") {
		t.Fatalf("freeName of a max-byte ASCII name = %q", got)
	}
	longCJK := strings.Repeat("机", 21) // 63 bytes
	gotCJK := freeName(longCJK, map[string]bool{longCJK: true})
	if len(gotCJK) > machine.MaxNameBytes || !utf8.ValidString(gotCJK) || !strings.HasSuffix(gotCJK, "-2") {
		t.Fatalf("freeName of a 63-byte CJK name = %q (len=%d, valid=%v)", gotCJK, len(gotCJK), utf8.ValidString(gotCJK))
	}
}

func TestRenameTo(t *testing.T) {
	for in, want := range map[string]string{
		"MacBook Pro":  "MacBook Pro",
		"My PC":        "My PC",
		"办公室 Win":      "办公室 Win",
		"我的电脑":         "我的电脑",
		"  工作室   2 \t": "工作室 2",
		"🏠 Home Mini":  "🏠 Home Mini",
		"studio-mac":   "studio-mac",
		"machine":      "machine",
	} {
		if got, err := renameTo(in); err != nil || got != want {
			t.Errorf("renameTo(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "   ", "Home/Work", "/", strings.Repeat("a", 65), strings.Repeat("机", 22)} {
		if got, err := renameTo(in); err == nil {
			t.Errorf("renameTo(%q) = %q, want an error", in, got)
		}
	}
}

func TestCompareMachineNames(t *testing.T) {
	names := []string{"beta", "Alpha", "gamma", "Delta"}
	slices.SortFunc(names, compareMachineNames)
	want := []string{"Alpha", "beta", "Delta", "gamma"}
	if !slices.Equal(names, want) {
		t.Fatalf("sorted = %v, want %v", names, want)
	}
}
