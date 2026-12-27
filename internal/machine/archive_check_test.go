package machine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// put writes files, by path relative to dir, and commits them when commit is not "".
func put(t *testing.T, dir, commit string, files map[string]string) {
	t.Helper()
	for rel, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if commit != "" {
		gitOut(t, dir, "add", "-A")
		gitOut(t, dir, "-c", "user.name=test", "-c", "user.email=t@t", "commit", "-m", commit)
	}
}

func (h *harness) checkArchive(id string) *sessionv1.ArchiveCheck {
	h.t.Helper()
	res, err := h.e.CheckArchive(context.Background(), h.kp(), &sessionv1.CheckArchiveRequest{SessionIds: []string{id}})
	if err != nil || len(res.Checks) != 1 {
		h.t.Fatalf("check archive: %v %v", res, err)
	}
	return res.Checks[0]
}

func (h *harness) setArchived(id string, archived bool, grace uint32, remove ...string) *sessionv1.WorkspaceStrategy {
	h.t.Helper()
	res, err := h.e.UpdateSession(context.Background(), h.kp(), &sessionv1.UpdateSessionRequest{
		SessionId: id, HasArchived: true, Archived: archived, ArchiveGraceSeconds: grace, ArchiveDeleteFiles: remove,
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return res.Session.WorkspaceStrategy
}

func TestArchiveCheckFiles(t *testing.T) {
	h := newHarness(t, DefaultLimits())
	proj, _ := h.n.st.Project("demo")
	put(t, proj.Path, "app", map[string]string{
		".gitignore":                        "/web/dist/\n/app/build/\n/ios/build/\nout/\n.env*\n*.local\ndata/\nnode_modules/\n/lib/dist/\n/tool/build/*\n",
		"web/package.json":                  "{}",
		"web/public/intro.mp4":              "the site's own video",
		"app/build.gradle.kts":              "",
		"ios/App.xcodeproj/project.pbxproj": "",
		"video/render.sh":                   "",
		"lib/readme.md":                     "",
		"tool/Cargo.toml":                   "",
	})
	put(t, proj.Path, "", map[string]string{".env": "KEY=1", ".env.web": "KEY=2", "data/seed/a.bin": "seed"})

	for name, c := range map[string]struct {
		files map[string]string
		want  []string
	}{
		"nothing": {},
		"build output": {files: map[string]string{
			"web/dist/app.js": "x", "app/build/outputs/apk/debug/app-debug.apk": "x", "app/build/cache.db": "x", "ios/build/HermeshCore.xcframework/Info.plist": "x",
			"tool/build/a.o": "x", "tool/build/deep/b.o": "x", "node_modules/a/b.pdf": "x",
		}},
		"an app's own files in it":       {files: map[string]string{"ios/build/Build/Products/Demo.app/intro.mp4": "x", "ios/build/Build/Products/Demo.app/embedded.mobileprovision": "x"}},
		"a copy of a tracked video":      {files: map[string]string{"web/dist/assets/intro.mp4": "the site's own video"}},
		"a video of its own":             {files: map[string]string{"web/dist/app.js": "x", "web/dist/demo.mp4": "a recording"}, want: []string{"web/dist/demo.mp4"}},
		"an installer":                   {files: map[string]string{"app/build/outputs/apk/release/app-release.apk": "x"}, want: []string{"app/build/outputs/apk/release/app-release.apk"}},
		"one file of an ignored pattern": {files: map[string]string{"tool/build/a.o": "x", "tool/build/spec.pdf": "x"}, want: []string{"tool/build/spec.pdf"}},
		"no build beside it":             {files: map[string]string{"video/out/final.mp4": "x", "lib/dist/a.js": "x"}, want: []string{"video/out/", "lib/dist/"}},
		"the project's copies":           {files: map[string]string{".env": "KEY=1", "data/seed/a.bin": "seed"}},
		"changed copies":                 {files: map[string]string{".env": "KEY=other", "data/seed/a.bin": "seed", "data/seed/b.bin": "more"}, want: []string{".env", "data/"}},
		"the important first": {files: map[string]string{
			"notes.local": "x", "data/report.pdf": "x", "video/out/final.mp4": "x", ".env.prod": "x",
		}, want: []string{".env.prod", "video/out/", "data/", "notes.local"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := *h
			h.t = t
			id := h.start("say ready")
			h.wait(id, idle)
			dir := h.worktreePath(id)
			put(t, dir, "", c.files)
			got := h.checkArchive(id)
			if !slices.Equal(got.LocalFiles, c.want) || got.UncommittedFiles != 0 {
				t.Fatalf("asks about %q (and %d uncommitted), want %q", got.LocalFiles, got.UncommittedFiles, c.want)
			}
			// Storage's own release goes by the same rules.
			if w := h.listed(id); (w.BlockPath == "") != (len(c.want) == 0) {
				t.Fatalf("storage: %v", w)
			}
			if ws := h.setArchived(id, true, 0); ws.WorktreeKept != (len(c.want) > 0) || h.worktreeExists(id) != ws.WorktreeKept {
				t.Fatalf("archived: %v", ws)
			}
			for rel, text := range c.files {
				if b, err := os.ReadFile(filepath.Join(dir, rel)); len(c.want) > 0 && (err != nil || string(b) != text) {
					t.Fatalf("%s lost: %v", rel, err)
				}
			}
		})
	}
}

func TestArchiveDeletesOnlyWhatWasConfirmed(t *testing.T) {
	h := newHarness(t, DefaultLimits())
	h.exclude("*.mov\n.env\n")
	id := h.start("write kept.txt from the agent")
	h.wait(id, idle)
	dir := h.worktreePath(id)
	put(t, dir, "", map[string]string{"demo.mov": "x", ".env": "x", "a.txt": "edited by hand", "new/one.txt": "1", "new/two.txt": "2"})

	check := h.checkArchive(id)
	// kept.txt, a.txt and the two in new/: files are counted, not folders.
	if check.UncommittedFiles != 4 || !slices.Equal(check.LocalFiles, []string{".env", "demo.mov"}) {
		t.Fatal(check)
	}
	// One more file by the time it is archived: not what was agreed to.
	put(t, dir, "", map[string]string{"later.mov": "x"})
	if ws := h.setArchived(id, true, 0, check.LocalFiles...); !ws.WorktreeKept || ws.ArchivedUncommittedFiles != 4 || len(ws.ArchiveDeleteFiles) != 0 {
		t.Fatal(ws)
	}
	if ws := h.setArchived(id, false, 0); ws.WorktreeKept || ws.ArchivedUncommittedFiles != 0 {
		t.Fatal(ws)
	}
	if err := os.Remove(filepath.Join(dir, "later.mov")); err != nil {
		t.Fatal(err)
	}

	before, _ := h.e.Store().Checkpoints(id)
	if ws := h.setArchived(id, true, 0, check.LocalFiles...); ws.WorktreeKept || ws.ArchivedUncommittedFiles != 4 || h.worktreeExists(id) {
		t.Fatal(ws)
	}
	// Unarchived, everything not committed is back; what was agreed to is gone.
	h.setArchived(id, false, 0)
	for rel, want := range map[string]string{"a.txt": "edited by hand", "new/one.txt": "1", "new/two.txt": "2"} {
		if b, err := os.ReadFile(filepath.Join(dir, rel)); err != nil || string(b) != want {
			t.Fatalf("%s: %q %v", rel, b, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "kept.txt")); !strings.Contains(string(b), "from the agent") {
		t.Fatalf("kept.txt: %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "demo.mov")); !os.IsNotExist(err) {
		t.Fatalf("demo.mov: %v", err)
	}
	// The hand edits are not the turn's: its checkpoint stays, still pinned.
	after, _ := h.e.Store().Checkpoints(id)
	if len(after) != len(before)+1 {
		t.Fatalf("%d checkpoints, then %d", len(before), len(after))
	}
	turn, saved := after[len(after)-2], after[len(after)-1]
	if turn.RunId == "" || saved.RunId != "" || saved.RunOrdinal != turn.RunOrdinal || saved.GitTreeOid == turn.GitTreeOid {
		t.Fatalf("turn's: %v\nsaved: %v", turn, saved)
	}
	refs := gitOut(t, dir, "log", "--format=%T", "refs/hermesh/checkpoints/"+id+"/1")
	if !strings.Contains(refs, turn.GitTreeOid) || !strings.Contains(refs, saved.GitTreeOid) {
		t.Fatalf("pinned trees: %s", refs)
	}
	// It goes on, and archived again with nothing new takes no other checkpoint.
	h.send(id, "say more")
	h.wait(id, idle)
	n, _ := h.e.Store().Checkpoints(id)
	h.setArchived(id, true, 0)
	if again, _ := h.e.Store().Checkpoints(id); len(again) != len(n) || h.worktreeExists(id) {
		t.Fatalf("%d checkpoints, then %d", len(n), len(again))
	}
}

// What was confirmed outlives the undo window, and undoing forgets it.
func TestArchiveConfirmedAfterGrace(t *testing.T) {
	h := newHarness(t, DefaultLimits())
	h.exclude("*.mov\n")
	id := h.start("say ready")
	h.wait(id, idle)
	dir := h.worktreePath(id)
	put(t, dir, "", map[string]string{"demo.mov": "x"})
	if ws := h.setArchived(id, true, 1, "demo.mov"); !ws.ArchiveCleanupPending || !slices.Equal(ws.ArchiveDeleteFiles, []string{"demo.mov"}) {
		t.Fatal(ws)
	}
	if ws := h.setArchived(id, false, 0); len(ws.ArchiveDeleteFiles) != 0 {
		t.Fatal(ws)
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "demo.mov")); err != nil {
		t.Fatalf("deleted though undone: %v", err)
	}
	for _, confirmed := range []bool{false, true} {
		var files []string
		if confirmed {
			h.setArchived(id, false, 0)
			files = []string{"demo.mov"}
		}
		h.setArchived(id, true, 1, files...)
		var ws *sessionv1.WorkspaceStrategy
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			p, err := h.e.GetSession(context.Background(), h.kp(), id)
			if err != nil {
				t.Fatal(err)
			}
			if ws = p.Session.WorkspaceStrategy; !ws.ArchiveCleanupPending {
				break
			}
		}
		if ws.ArchiveCleanupPending || ws.WorktreeKept == confirmed || h.worktreeExists(id) == confirmed || len(ws.ArchiveDeleteFiles) != 0 {
			t.Fatalf("confirmed %t: %v", confirmed, ws)
		}
	}
}

// What a checkpoint cannot hold keeps the worktree, or is asked about.
func TestArchiveKeepsWhatCannotBeSaved(t *testing.T) {
	h := newHarness(t, DefaultLimits())
	for name, c := range map[string]struct {
		prepare func(t *testing.T, dir string)
		ask     []string
		kept    bool
	}{
		"staged, then edited": {kept: true, prepare: func(t *testing.T, dir string) {
			put(t, dir, "", map[string]string{"a.txt": "staged"})
			gitOut(t, dir, "add", "a.txt")
			put(t, dir, "", map[string]string{"a.txt": "edited after"})
		}},
		"detached": {kept: true, prepare: func(t *testing.T, dir string) { gitOut(t, dir, "checkout", "--detach") }},
		"a repository in it": {kept: true, ask: []string{"clone/"}, prepare: func(t *testing.T, dir string) {
			clone := filepath.Join(dir, "clone")
			put(t, clone, "", map[string]string{"x.txt": "x"})
			gitOut(t, clone, "init", "-q")
			put(t, clone, "first", nil)
		}},
		"an unfinished merge": {kept: true, prepare: func(t *testing.T, dir string) {
			gitOut(t, dir, "checkout", "-q", "-b", "side")
			put(t, dir, "side", map[string]string{"side.txt": "x"})
			gitOut(t, dir, "checkout", "-q", "-")
			gitOut(t, dir, "-c", "user.name=test", "-c", "user.email=t@t", "merge", "--no-ff", "--no-commit", "side")
		}},
		"renamed and deleted": {prepare: func(t *testing.T, dir string) { gitOut(t, dir, "mv", "a.txt", "b.txt") }},
	} {
		t.Run(name, func(t *testing.T) {
			h := *h
			h.t = t
			id := h.start("say ready")
			h.wait(id, idle)
			c.prepare(t, h.worktreePath(id))
			if got := h.checkArchive(id); !slices.Equal(got.LocalFiles, c.ask) {
				t.Fatalf("asks about %q, want %q", got.LocalFiles, c.ask)
			}
			if ws := h.setArchived(id, true, 0); ws.WorktreeKept != c.kept || h.worktreeExists(id) != c.kept {
				t.Fatalf("kept %t: %v", ws.WorktreeKept, ws)
			}
		})
	}
}

func TestArchiveCheckWithoutAWorktree(t *testing.T) {
	h := newHarness(t, DefaultLimits())
	dir := t.TempDir()
	h.inPlaceProject("notes", dir)
	inPlace := h.startIn("notes", "write mine.txt original")
	h.wait(inPlace, idle)
	released := h.start("say ready")
	h.wait(released, idle)
	if err := h.release(released); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{inPlace, released} {
		if c := h.checkArchive(id); c.UncommittedFiles != 0 || len(c.LocalFiles) != 0 {
			t.Fatalf("asks about %v", c)
		}
	}
	res, err := h.e.CheckArchive(context.Background(), h.kp(), &sessionv1.CheckArchiveRequest{SessionIds: []string{"s_unknown"}})
	if err != nil || len(res.Checks) != 0 {
		t.Fatalf("unknown session: %v %v", res, err)
	}
}
