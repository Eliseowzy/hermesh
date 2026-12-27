package vcs

import (
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// What a tree was asked once is answered with no git (a folder that is not there would fail it), the
// same whatever it was asked with.
func TestTreeLookupKeepsAnswers(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docs", "a.md"), []byte(dir), 0o644); err != nil {
		t.Fatal(err)
	}
	// Its content is this run's own, so no run before it has asked.
	git("add", "-A")
	tree := git("write-tree")
	ctx, nowhere := context.Background(), filepath.Join(dir, "nowhere")

	if _, err := TreeLookup(ctx, nowhere, tree, []string{"docs"}); err == nil {
		t.Fatal("a failed lookup must not answer")
	}
	// Together git names docs/a.md alone, not docs.
	for _, from := range []string{dir, nowhere} {
		got, err := TreeLookup(ctx, from, tree, []string{"docs", "docs/a.md", "gone.md"})
		if err != nil || len(got) != 2 || got["docs"].Type != "tree" || got["docs/a.md"].Type != "blob" || got["docs/a.md"].Size != int64(len(dir)) {
			t.Fatalf("from %s: %+v %v", from, got, err)
		}
	}
	for _, from := range []string{dir, nowhere} {
		named, err := FindNamed(ctx, from, tree, "", []string{"a.md", "gone.md"})
		if err != nil || !maps.Equal(named, map[string]string{"a.md": "docs/a.md"}) {
			t.Fatalf("named from %s: %v %v", from, named, err)
		}
	}
	got, err := TreeLookup(ctx, nowhere, tree, []string{"docs"})
	if err != nil || got["docs"].Type != "tree" {
		t.Fatalf("docs alone: %+v %v", got, err)
	}
}

func TestEndingWith(t *testing.T) {
	names := strings.Join([]string{"a/ui/Cards.kt", "b/ui/Walls.kt", "c/Walls.kt", "d/Walls.kt", "sub/x/one.go", "x/one.go", "MyCards.kt", "dup.md", "dup.md"}, "\x00") + "\x00"
	for _, c := range []struct {
		prefix string
		want   map[string]string
	}{
		// One alone; by its last folders too; never one of several, or a longer name's end. An unmerged file is listed twice.
		{"", map[string]string{"Cards.kt": "a/ui/Cards.kt", "ui/Walls.kt": "b/ui/Walls.kt", "dup.md": "dup.md"}},
		{"sub/", map[string]string{"one.go": "sub/x/one.go"}},
	} {
		if got := endingWith(names, c.prefix, []string{"Cards.kt", "Walls.kt", "ui/Walls.kt", "one.go", "dup.md", "gone.md"}); !maps.Equal(got, c.want) {
			t.Errorf("under %q: %v, want %v", c.prefix, got, c.want)
		}
	}
}
