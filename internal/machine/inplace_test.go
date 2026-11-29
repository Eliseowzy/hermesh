package machine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

func (h *harness) inPlaceProject(id, dir string) {
	h.t.Helper()
	if err := h.n.st.PutProject(Project{ID: id, Path: dir, Workspace: identityv1.Workspace_WORKSPACE_IN_PLACE}); err != nil {
		h.t.Fatal(err)
	}
	if err := h.e.SyncWorkspace(id, dir, "", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) startIn(project, prompt string) string {
	h.t.Helper()
	res, err := h.e.StartSession(context.Background(), h.kp(), &sessionv1.StartSessionRequest{
		ProjectId:      project,
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "fake"},
		InitialPrompt:  prompt,
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return res.Session.SessionId
}

// An in-place session works in the directory itself, like the agent run
// there by hand: no worktree, no snapshot, no diff of its own when not a git repo.
func TestInPlaceSessionWorksInTheDirectory(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, DefaultLimits())
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "readme.md"), []byte("mine\n"), 0o644)
	h.inPlaceProject("notes", dir)

	if _, err := h.e.StartSession(ctx, h.kp(), &sessionv1.StartSessionRequest{
		ProjectId:      "notes",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "fake"},
		InitialPrompt:  "say x",
		Workspace:      &sessionv1.WorkspaceStrategy{BaseRef: "HEAD"},
	}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("a base ref for an in-place project: %v", err)
	}
	id := h.startIn("notes", "write todo.txt buy milk\nsay done")
	sess := h.wait(id, idle)
	if b, _ := os.ReadFile(filepath.Join(dir, "todo.txt")); string(b) != "buy milk\n" {
		t.Fatalf("todo.txt in the directory: %q", b)
	}
	if sess.Workspace != identityv1.Workspace_WORKSPACE_IN_PLACE || sess.Branch != "" || h.worktreeExists(id) {
		t.Fatalf("session: %v (worktree exists: %v)", sess, h.worktreeExists(id))
	}
	if h.rec.spec(-1).WorkDir != dir {
		t.Fatalf("agent ran in %s", h.rec.spec(-1).WorkDir)
	}
	if ckpts, _ := h.e.ListCheckpoints(ctx, h.kp(), id); len(ckpts) != 0 || sess.GetProgress().GetDiffStat() != nil {
		t.Fatalf("an in-place plain-directory turn has no snapshot: ckpts=%v stat=%v", ckpts, sess.GetProgress().GetDiffStat())
	}
	if _, err := h.e.GetDiff(ctx, h.kp(), &sessionv1.GetDiffRequest{SessionId: id}); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "works in place") {
		t.Fatalf("diff: %v", err)
	}

	// Archiving frees a worktree but never touches an in-place directory
	// (a worktree session archived alongside shows the cleanup ran).
	wt := h.start("say w")
	h.wait(wt, idle)
	for _, s := range []string{id, wt} {
		if _, err := h.e.UpdateSession(ctx, h.kp(), &sessionv1.UpdateSessionRequest{SessionId: s, HasArchived: true, Archived: true}); err != nil {
			t.Fatal(err)
		}
	}
	if h.worktreeExists(wt) {
		t.Fatal("the worktree session was not cleaned up")
	}
	for _, f := range []string{"readme.md", "todo.txt"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("archiving removed %s: %v", f, err)
		}
	}
	// Unarchived, it works in the same directory again.
	if _, err := h.e.UpdateSession(ctx, h.kp(), &sessionv1.UpdateSessionRequest{SessionId: id, HasArchived: true, Archived: false}); err != nil {
		t.Fatal(err)
	}
	h.send(id, "write later.txt after\nsay done")
	h.wait(id, idle)
	if b, _ := os.ReadFile(filepath.Join(dir, "later.txt")); string(b) != "after\n" {
		t.Fatalf("after unarchive: %q", b)
	}
}

// In a git repository worked in place Hermesh makes no branch and no
// branch commit: the changes are left in the owner's working tree.
func TestInPlaceGitRepoGetsNoHermeshCommits(t *testing.T) {
	h := newHarness(t, DefaultLimits())
	repo := testRepo(t)
	before := gitOut(t, repo, "rev-parse", "HEAD")
	h.inPlaceProject("app", repo)
	id := h.startIn("app", "write feature.txt new\nsay done")
	h.wait(id, idle)
	if after := gitOut(t, repo, "rev-parse", "HEAD"); after != before {
		t.Fatalf("HEAD moved: %s -> %s", before, after)
	}
	if b := gitOut(t, repo, "branch", "--list", "hermesh/*"); strings.TrimSpace(b) != "" {
		t.Fatalf("branches: %q", b)
	}
	if st := gitOut(t, repo, "status", "--porcelain"); !strings.Contains(st, "?? feature.txt") {
		t.Fatalf("status: %q", st)
	}
}

// A project's workspace mode is a default, not a lock: an in_place Git
// repository can run parallel sessions in isolated worktrees (with independent
// diffs and an untouched main working tree), a worktree project can run a
// session in_place when asked, and a plain non-Git directory rejects
// workspace=worktree at StartSession.
func TestSessionWorkspaceOverridesAndParallelWorktrees(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, DefaultLimits())

	repo := testRepo(t)
	h.inPlaceProject("homebook", repo)
	plain := t.TempDir()
	os.WriteFile(filepath.Join(plain, "notes.md"), []byte("hello\n"), 0o644)
	h.inPlaceProject("notes", plain)
	wtRepo := testRepo(t)
	if err := h.n.st.PutProject(Project{ID: "wtapp", Path: wtRepo, DefaultBaseRef: "HEAD", Workspace: identityv1.Workspace_WORKSPACE_WORKTREE}); err != nil {
		t.Fatal(err)
	}
	if err := h.e.SyncWorkspace("wtapp", wtRepo, "HEAD", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}

	// ListProjects and Her's local topology mark Git repositories with Repo=true
	// even when their default workspace mode is in_place.
	listed, err := (&machineService{n: h.n}).ListProjects(context.WithValue(ctx, principalKey{}, h.p), nil)
	if err != nil {
		t.Fatal(err)
	}
	repoByID := map[string]bool{}
	for _, p := range listed.GetProjects() {
		repoByID[p.ProjectId] = p.Repo
	}
	if !repoByID["homebook"] || !repoByID["wtapp"] || repoByID["notes"] {
		t.Fatalf("ListProjects repo flags: %+v", repoByID)
	}

	// Non-Git folders reject workspace=worktree synchronously without creating a broken session.
	if _, err := h.e.StartSession(ctx, h.kp(), &sessionv1.StartSessionRequest{
		ProjectId:      "notes",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "fake"},
		InitialPrompt:  "say hi",
		Workspace:      &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE},
	}); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "not a git repository") {
		t.Fatalf("expected non-Git worktree rejection, got: %v", err)
	}

	// Parallel multi-harness sessions on an in_place Git repo using workspace=worktree:
	// both start immediately, run concurrently in separate worktrees/branches, leave
	// the owner's in_place directory clean, and expose isolated diffs.
	startWT := func(prompt string) string {
		res, sErr := h.e.StartSession(ctx, h.kp(), &sessionv1.StartSessionRequest{
			ProjectId:      "homebook",
			ModelSelection: &sessionv1.ModelSelection{InstanceId: "fake"},
			InitialPrompt:  prompt,
			Workspace:      &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE},
		})
		if sErr != nil {
			t.Fatal(sErr)
		}
		return res.Session.SessionId
	}
	s1 := startWT("sleep 150ms\nwrite audit_codex.txt finding-1\nsay codex done")
	s2 := startWT("sleep 150ms\nwrite audit_agy.txt finding-2\nsay agy done")
	sess1 := h.wait(s1, idle)
	sess2 := h.wait(s2, idle)
	if sess1.Workspace != identityv1.Workspace_WORKSPACE_WORKTREE || sess1.Branch != "hermesh/"+s1 || !h.worktreeExists(s1) {
		t.Fatalf("s1 strategy: %v", sess1)
	}
	if sess2.Workspace != identityv1.Workspace_WORKSPACE_WORKTREE || sess2.Branch != "hermesh/"+s2 || !h.worktreeExists(s2) {
		t.Fatalf("s2 strategy: %v", sess2)
	}
	if st := gitOut(t, repo, "status", "--porcelain"); strings.TrimSpace(st) != "" {
		t.Fatalf("in_place main working tree was touched: %q", st)
	}
	d1, err := h.e.GetDiff(ctx, h.kp(), &sessionv1.GetDiffRequest{SessionId: s1})
	if err != nil || !strings.Contains(d1.GetDiff(), "audit_codex.txt") || strings.Contains(d1.GetDiff(), "audit_agy.txt") {
		t.Fatalf("s1 diff: err=%v diff=%q", err, d1.GetDiff())
	}
	d2, err := h.e.GetDiff(ctx, h.kp(), &sessionv1.GetDiffRequest{SessionId: s2})
	if err != nil || !strings.Contains(d2.GetDiff(), "audit_agy.txt") || strings.Contains(d2.GetDiff(), "audit_codex.txt") {
		t.Fatalf("s2 diff: err=%v diff=%q", err, d2.GetDiff())
	}

	// Chained branch handoff on an in_place Git repo: passing base_ref alone
	// (without explicitly setting Mode=WORKTREE) automatically infers WORKTREE
	// and checks out from that session's branch, while explicit Mode=IN_PLACE +
	// base_ref is still rejected.
	if _, err := h.e.StartSession(ctx, h.kp(), &sessionv1.StartSessionRequest{
		ProjectId:      "homebook",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "fake"},
		InitialPrompt:  "say bad",
		Workspace:      &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE, BaseRef: sess1.Branch},
	}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected explicit in_place + base_ref rejection, got: %v", err)
	}
	gitInS1 := filepath.Join(h.n.cfg.DataDir, "worktrees", s1)
	gitOut(t, gitInS1, "add", "audit_codex.txt")
	gitOut(t, gitInS1, "-c", "user.name=T", "-c", "user.email=t@t", "commit", "-q", "-m", "codex finding")
	chainRes, err := h.e.StartSession(ctx, h.kp(), &sessionv1.StartSessionRequest{
		ProjectId:      "homebook",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "fake"},
		InitialPrompt:  "write review.txt lgtm\nsay reviewed",
		Workspace:      &sessionv1.WorkspaceStrategy{BaseRef: sess1.Branch},
	})
	if err != nil {
		t.Fatal(err)
	}
	sChain := chainRes.Session.SessionId
	sessChain := h.wait(sChain, idle)
	if sessChain.Workspace != identityv1.Workspace_WORKSPACE_WORKTREE || !h.worktreeExists(sChain) {
		t.Fatalf("chained base_ref did not infer worktree: %v", sessChain)
	}
	if b, rErr := os.ReadFile(filepath.Join(h.n.cfg.DataDir, "worktrees", sChain, "audit_codex.txt")); rErr != nil || strings.ReplaceAll(string(b), "\r\n", "\n") != "finding-1\n" {
		t.Fatalf("chained worktree did not inherit %s commit: %q (%v)", sess1.Branch, b, rErr)
	}

	// Reverse override: a worktree project can run a session in_place when requested.
	inPlaceRes, err := h.e.StartSession(ctx, h.kp(), &sessionv1.StartSessionRequest{
		ProjectId:      "wtapp",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "fake"},
		InitialPrompt:  "write local_hotfix.txt direct\nsay done",
		Workspace:      &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE},
	})
	if err != nil {
		t.Fatal(err)
	}
	s3 := inPlaceRes.Session.SessionId
	sess3 := h.wait(s3, idle)
	if sess3.Workspace != identityv1.Workspace_WORKSPACE_IN_PLACE || h.worktreeExists(s3) {
		t.Fatalf("s3 expected in_place without worktree: %v", sess3)
	}
	if b, rErr := os.ReadFile(filepath.Join(wtRepo, "local_hotfix.txt")); rErr != nil || string(b) != "direct\n" {
		t.Fatalf("expected direct edit in wtRepo, got %q (%v)", b, rErr)
	}
}

// Adding a project picks its mode: a worktree for a git repository root,
// in place for any other directory; a worktree needs git.
func TestProjectWorkspaceMode(t *testing.T) {
	ctx := context.Background()
	repo := testRepo(t)
	sub := filepath.Join(repo, "docs")
	os.Mkdir(sub, 0o755)
	plain := t.TempDir()
	for _, c := range []struct {
		mode identityv1.Workspace
		path string
		want identityv1.Workspace
		err  string
	}{
		{identityv1.Workspace_WORKSPACE_UNSPECIFIED, repo, identityv1.Workspace_WORKSPACE_WORKTREE, ""},
		{identityv1.Workspace_WORKSPACE_UNSPECIFIED, plain, identityv1.Workspace_WORKSPACE_IN_PLACE, ""},
		{identityv1.Workspace_WORKSPACE_UNSPECIFIED, sub, identityv1.Workspace_WORKSPACE_IN_PLACE, ""},
		{identityv1.Workspace_WORKSPACE_IN_PLACE, repo, identityv1.Workspace_WORKSPACE_IN_PLACE, ""},
		{identityv1.Workspace_WORKSPACE_WORKTREE, plain, 0, "not a git repository"},
		{identityv1.Workspace_WORKSPACE_UNSPECIFIED, filepath.Join(plain, "missing"), 0, "does not exist"},
	} {
		got, _, err := projectWorkspace(ctx, c.mode, c.path)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Fatalf("%v %s: got %v, want error %q", c.mode, c.path, err, c.err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Fatalf("%v %s: got %v %v, want %v", c.mode, c.path, got, err, c.want)
		}
	}
}
