package kernel

import (
	"context"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

type shownWorld struct {
	t       *testing.T
	eng     *Engine
	owner   *Principal
	visitor *Principal
	dir     string
	sid     string
}

// newShownWorld is a session in place in dir, whose agent did what prompt says, and a person it is shared with.
func newShownWorld(t *testing.T, dir, prompt string) *shownWorld {
	t.Helper()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	t.Cleanup(func() { eng.Close() })
	if err := eng.SyncWorkspace("repo", dir, "", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil); err != nil {
		t.Fatal(err)
	}
	w := &shownWorld{t: t, eng: eng, owner: OwnerPrincipal("dev_owner", "Owner"), dir: dir}
	started, err := eng.StartSession(context.Background(), w.owner, &sessionv1.StartSessionRequest{ProjectId: "repo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: "scripted-fast"}, InitialPrompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	w.sid = started.Session.SessionId
	waitForSessionStatus(t, eng, w.owner, w.sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	w.visitor = VisitorPrincipal("person_b", "Zhou", map[string]identityv1.ShareRole{w.sid: identityv1.ShareRole_SHARE_ROLE_OBSERVER})
	return w
}

func (w *shownWorld) run() string {
	w.t.Helper()
	runs, err := w.eng.st.Runs(w.sid)
	if err != nil || len(runs) == 0 {
		w.t.Fatalf("runs = %v, %v", runs, err)
	}
	return runs[len(runs)-1].RunId
}

// reads checks that the visitor reads path, at the last turn and as it is now.
func (w *shownWorld) reads(path, want string) {
	w.t.Helper()
	for _, run := range []string{w.run(), ""} {
		got, err := w.eng.ReadFileBytes(context.Background(), w.visitor, &sessionv1.ReadFileBytesRequest{SessionId: w.sid, RunId: run, Path: path})
		if err != nil || string(got.Data) != want {
			w.t.Errorf("ReadFileBytes(%s, run %q) = %q, %v; want %q", path, run, got.GetData(), err, want)
		}
	}
}

// refused checks that no call gives the visitor path, or says whether it is there.
func (w *shownWorld) refused(path string) {
	w.t.Helper()
	ctx := context.Background()
	for _, run := range []string{w.run(), "", "no-such-run"} {
		if got, err := w.eng.ReadFileBytes(ctx, w.visitor, &sessionv1.ReadFileBytesRequest{SessionId: w.sid, RunId: run, Path: path}); connect.CodeOf(err) != connect.CodePermissionDenied {
			w.t.Errorf("ReadFileBytes(%s, run %q) = %q, %v; want refused", path, run, got.GetData(), err)
		}
		if got, err := w.eng.ReadFile(ctx, w.visitor, &sessionv1.ReadFileRequest{SessionId: w.sid, RunId: run, Path: path}); connect.CodeOf(err) != connect.CodePermissionDenied {
			w.t.Errorf("ReadFile(%s, run %q) = %v, %v; want refused", path, run, got, err)
		}
		res, err := w.eng.ResolveFiles(ctx, w.visitor, &sessionv1.ResolveFilesRequest{SessionId: w.sid, RunId: run, Paths: []string{path}})
		if err != nil || res.Files[0].Kind != sessionv1.FileRefKind_FILE_REF_KIND_OUTSIDE || res.Files[0].Path != path || res.Files[0].Size != 0 {
			w.t.Errorf("ResolveFiles(%s, run %q) = %v, %v; want outside", path, run, res, err)
		}
	}
}

func writeAll(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func commitAll(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{{"add", "."}, {"commit", "-m", "more"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// A person a session is shared with opens what its conversation shows, and nothing else of
// the folder or the machine (docs/collaboration.md §4.4.6).
func TestPersonReadsOnlyFilesTheConversationShows(t *testing.T) {
	ctx := context.Background()
	repo, outside := initGitProject(t), t.TempDir()
	shot := makeTestPNG(t, 8, 8, color.NRGBA{R: 200, A: 255})
	writeAll(t, repo, map[string]string{
		".gitignore":        "*.secret\nbuild/\n",
		"docs/guide.md":     "![a](img/a.png) [other](other.md) <img src='img/b.png'>",
		"docs/img/a.png":    "A",
		"docs/img/b.png":    "B",
		"docs/img/c.png":    "C",
		"docs/other.md":     "linked from the guide, not shown",
		"site/index.html":   `<link rel="stylesheet" href="app.css?v=1"><script src="./app.js"></script><img src="../../../etc/x.png"><img src=".hidden.png"><a href="notes.html">n</a>`,
		"site/app.css":      `@import "base.css"; body{background:url('bg%20one.png')}`,
		"site/base.css":     "b",
		"site/app.js":       "j",
		"site/bg one.png":   "G",
		"site/.hidden.png":  "H",
		"site/notes.html":   "N",
		"private/plan.txt":  "not mentioned",
		"prod.secret":       "TOKEN=1",
		"build/shot.png":    string(shot),
		"build/other.png":   string(shot),
		"fenced/inside.txt": "in a block of code",
	})
	writeAll(t, outside, map[string]string{"shot.png": string(shot), "unseen.png": string(shot), "id_rsa": "KEY"})
	if err := os.Symlink("prod.secret", filepath.Join(repo, "link.txt")); err != nil {
		t.Skip(err)
	}
	commitAll(t, repo)
	out := func(name string) string { return filepath.ToSlash(filepath.Join(outside, name)) }
	w := newShownWorld(t, repo, "write made/new.txt|made here\nsay See [the guide](docs/guide.md#L3), `site/index.html:2` and `prod.secret`, `link.txt`, `private/`, "+
		"`.git/config`, `.GIT/config`, ![s]("+out("shot.png")+") [k]("+out("id_rsa")+") ![b](build/shot.png)")

	w.reads("docs/guide.md", "![a](img/a.png) [other](other.md) <img src='img/b.png'>")
	w.reads("./docs/../docs/guide.md", "![a](img/a.png) [other](other.md) <img src='img/b.png'>")
	w.reads(filepath.Join(repo, "docs/guide.md"), "![a](img/a.png) [other](other.md) <img src='img/b.png'>")
	w.reads("made/new.txt", "made here") // changed, not mentioned
	// What the document and the page embed.
	w.reads("docs/img/a.png", "A")
	w.reads("docs/img/b.png", "B")
	w.reads("site/app.css", `@import "base.css"; body{background:url('bg%20one.png')}`)
	w.reads("site/app.js", "j")
	w.reads("site/base.css", "b")
	w.reads("site/bg one.png", "G")
	// Pictures kept at the turn's end: outside the folder, and one Git ignores.
	w.reads(out("shot.png"), string(shot))
	w.reads("build/shot.png", string(shot))

	for _, p := range []string{"docs/img/c.png", "docs/other.md", "site/notes.html", "site/.hidden.png", "private/plan.txt", "main.go",
		"prod.secret", ".git/config", ".GIT/config", "build/other.png", "nothing/here.txt", "skills", "",
		out("unseen.png"), out("id_rsa"), "../" + filepath.Base(outside) + "/id_rsa", "~/.ssh/id_rsa"} {
		w.refused(p)
	}
	// A link as the turn left it is the link's own words, never what it points to; now, what
	// it points to is ignored.
	if got, err := w.eng.ReadFileBytes(ctx, w.visitor, &sessionv1.ReadFileBytesRequest{SessionId: w.sid, RunId: w.run(), Path: "link.txt"}); err != nil || string(got.Data) != "prod.secret" {
		t.Errorf("link.txt at its turn = %q, %v", got.GetData(), err)
	}
	if got, err := w.eng.ReadFileBytes(ctx, w.visitor, &sessionv1.ReadFileBytesRequest{SessionId: w.sid, Path: "link.txt"}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("link.txt now = %q, %v", got.GetData(), err)
	}
	// A folder named is not one to browse.
	if res, err := w.eng.ResolveFiles(ctx, w.visitor, &sessionv1.ResolveFilesRequest{SessionId: w.sid, Paths: []string{"private/"}}); err != nil || res.Files[0].Kind != sessionv1.FileRefKind_FILE_REF_KIND_OUTSIDE {
		t.Errorf("ResolveFiles(private/) = %v, %v", res, err)
	}
	if _, err := w.eng.ListFiles(ctx, w.visitor, &sessionv1.ListFilesRequest{SessionId: w.sid}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("ListFiles = %v", err)
	}

	// Answered as the owner's are, but for the folder's place on the machine.
	res, err := w.eng.ResolveFiles(ctx, w.visitor, &sessionv1.ResolveFilesRequest{SessionId: w.sid, RunId: w.run(), Paths: []string{"main.go", "docs/guide.md", out("shot.png")}})
	if err != nil || res.Folder != "" || len(res.Files) != 3 {
		t.Fatalf("ResolveFiles = %v, %v", res, err)
	}
	kinds := []sessionv1.FileRefKind{res.Files[0].Kind, res.Files[1].Kind, res.Files[2].Kind}
	file := sessionv1.FileRefKind_FILE_REF_KIND_FILE
	if !slices.Equal(kinds, []sessionv1.FileRefKind{sessionv1.FileRefKind_FILE_REF_KIND_OUTSIDE, file, file}) || res.Files[1].Path != "docs/guide.md" || res.Files[2].Turn != 1 {
		t.Fatalf("ResolveFiles = %v", res.Files)
	}
	pic, err := w.eng.ReadFile(ctx, w.visitor, &sessionv1.ReadFileRequest{SessionId: w.sid, RunId: w.run(), Path: out("shot.png")})
	if err != nil || pic.Kind != sessionv1.FileContentKind_FILE_CONTENT_KIND_IMAGE || pic.Folder != "" || pic.Path != out("shot.png") {
		t.Fatalf("ReadFile(shot) = %v, %v", pic, err)
	}

	// The share's end ends it, and another session of the folder shows nothing of this one.
	w.visitor.AllowedSessions = nil
	if _, err := w.eng.ReadFile(ctx, w.visitor, &sessionv1.ReadFileRequest{SessionId: w.sid, Path: "docs/guide.md"}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("after the share ended: %v", err)
	}
}

// A message a person sends points at nothing: they cannot name a file to themselves.
func TestPersonCannotShowThemselvesAFile(t *testing.T) {
	repo := initGitProject(t)
	w := newShownWorld(t, repo, "say hello")
	w.visitor.SessionRoles = map[string]identityv1.ShareRole{w.sid: identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT}
	if _, err := w.eng.DispatchMessage(context.Background(), w.visitor, &sessionv1.DispatchMessageRequest{SessionId: w.sid, Text: "say ok\nlook at `main.go` and [x](skills/deploy/SKILL.md)"}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, w.eng, w.owner, w.sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	proj, _ := w.eng.GetSession(context.Background(), w.owner, w.sid)
	for _, it := range proj.Items {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE && strings.Contains(it.Text, "main.go") {
			t.Fatalf("the agent repeated the message: %q", it.Text)
		}
	}
	w.refused("main.go")
	w.refused("skills/deploy/SKILL.md")
}

// A project in a folder of its repository: what its turns changed is named from the
// repository's root, and nothing beside the project's folder is read.
func TestPersonReadsAProjectWithinARepository(t *testing.T) {
	repo := initGitProject(t)
	writeAll(t, repo, map[string]string{"app/a.txt": "a", "beside.txt": "beside"})
	commitAll(t, repo)
	w := newShownWorld(t, filepath.Join(repo, "app"), "write made.txt|made\nsay `a.txt` `../beside.txt`")
	w.reads("made.txt", "made")
	w.reads("a.txt", "a")
	w.refused("../beside.txt")
	w.refused("app/made.txt")
}

// In a folder with no Git to say what is private, hidden files are.
func TestPersonReadsNoHiddenFileWithoutGit(t *testing.T) {
	dir := t.TempDir()
	writeAll(t, dir, map[string]string{".env": "TOKEN=1", "conf/.keys/a.txt": "K", "readme.txt": "hi"})
	if err := os.Symlink(".env", filepath.Join(dir, "env.txt")); err != nil {
		t.Skip(err)
	}
	w := newShownWorld(t, dir, "say `.env` `env.txt` `conf/.keys/a.txt` `readme.txt`")
	w.reads("readme.txt", "hi")
	w.refused(".env")
	w.refused("env.txt")
	w.refused("conf/.keys/a.txt")
}

func TestReplyPaths(t *testing.T) {
	text := "[a](docs/a.md:12) ![p](<my shots/p 1.png>) [b](b%20c.pdf \"t\") `src/x.ts:4:2` `go test ./...` [w](https://x.y/z.md) [m](#top) [h](h.md#usage) `i.go:4-9` [f](file:///tmp/f.png)\n\n" +
		"```md\n[no](fenced.md)\n```\n~~~\n`also/no.md`\n~~~\n[r][1]\n\n[1]: ref/d.md#L3-L9\n"
	want := []string{"docs/a.md", "my shots/p 1.png", "b c.pdf", "src/x.ts", "go test ./...", "h.md", "i.go", filepath.FromSlash("/tmp/f.png"), "ref/d.md"}
	if got := replyPaths(text); !slices.Equal(got, want) {
		t.Errorf("replyPaths = %q\nwant %q", got, want)
	}
}

// A group's session: each member's files by its folder in the session's.
func TestPersonReadsAGroupSessionsFiles(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	shopRoot(t, eng)
	owner := OwnerPrincipal("dev_owner", "Owner")
	res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{ProjectId: "shop", RuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		InitialPrompt: "write services/web/page.txt|hello\nsay `api/README.md` `AGENTS.md`"})
	if err != nil {
		t.Fatal(err)
	}
	sid := res.Session.SessionId
	p := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	w := &shownWorld{t: t, eng: eng, owner: owner, sid: sid,
		visitor: VisitorPrincipal("person_b", "Zhou", map[string]identityv1.ShareRole{sid: identityv1.ShareRole_SHARE_ROLE_OBSERVER})}
	w.reads("services/web/page.txt", "hello")
	w.refused("services/web/README.md")
	w.refused("scripts/dev.sh")
	for _, run := range []string{p.Runs[0].RunId, ""} {
		got, err := eng.ReadFile(ctx, w.visitor, &sessionv1.ReadFileRequest{SessionId: sid, RunId: run, Path: "api/README.md"})
		if err != nil || strings.TrimSpace(got.Text) != "api" || got.Path != "api/README.md" || got.Folder != "" {
			t.Errorf("api/README.md, run %q: %v, %v", run, got, err)
		}
	}
	if got, err := eng.ReadFile(ctx, w.visitor, &sessionv1.ReadFileRequest{SessionId: sid, Path: "AGENTS.md"}); err != nil {
		t.Errorf("a copy of the root's file: %v, %v", got, err)
	}
}
