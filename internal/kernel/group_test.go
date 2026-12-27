package kernel

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/vcs"
)

// groupRepo makes a Git repository at dir/name with one commit; extra branches given.
func groupRepo(t *testing.T, dir, name string, branches ...string) string {
	t.Helper()
	repo := filepath.Join(dir, name)
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@hermesh.local")
	_ = os.WriteFile(filepath.Join(repo, "README.md"), []byte(name+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte("rules of "+name+"\n"), 0o644)
	git("add", ".")
	git("commit", "-q", "-m", "init")
	for _, b := range branches {
		git("branch", b)
	}
	return repo
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestGroupSessionWorkspace(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	code := t.TempDir()
	// Two folders named api: the second goes in under its project's name.
	api := groupRepo(t, filepath.Join(code, "a"), "api", "feature")
	api2 := groupRepo(t, filepath.Join(code, "b"), "api")
	web := groupRepo(t, code, "web")
	for id, path := range map[string]string{"api": api, "api-v2": api2, "web": web} {
		if err := eng.SyncWorkspace(id, path, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := eng.SyncGroup("shop", "", "", []string{"api", "api-v2", "web"}, nil); err != nil {
		t.Fatal(err)
	}
	owner := OwnerPrincipal("dev_owner", "Owner")

	if _, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId: "shop",
		Workspace: &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE},
	}); err == nil || !strings.Contains(err.Error(), "project group") {
		t.Fatalf("in place on a group: %v", err)
	}

	res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "shop",
		RuntimeMode:   identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		Workspace:     &sessionv1.WorkspaceStrategy{BaseRef: "feature"},
		InitialPrompt: "write web/page.txt|hello\ninspect system",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := res.Session.SessionId
	p := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	strat := p.Session.GetWorkspaceStrategy()
	root := strat.GetWorktreePath()
	if root == "" || strat.GetBranch() != "hermesh/"+sid {
		t.Fatalf("strategy: %v", strat)
	}
	want := map[string]struct {
		mount, base string
		fell        bool
	}{
		"api":    {"api", "feature", false},
		"api-v2": {"api-v2", "main", true},
		"web":    {"web", "main", true},
	}
	if len(strat.GetMembers()) != 3 {
		t.Fatalf("members: %v", strat.GetMembers())
	}
	for _, m := range strat.GetMembers() {
		w := want[m.ProjectId]
		if m.Mount != w.mount || m.BaseRef != w.base || m.BaseFellBack != w.fell {
			t.Errorf("member %s: %v, want %+v", m.ProjectId, m, w)
		}
		dir := filepath.Join(root, m.Mount)
		if got := gitOut(t, dir, "branch", "--show-current"); got != "hermesh/"+sid {
			t.Errorf("%s is on %q", dir, got)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		t.Error("the workspace itself is a repository")
	}
	if b, err := os.ReadFile(filepath.Join(root, "web", "page.txt")); err != nil || string(b) != "hello" {
		t.Errorf("the agent's file: %q %v", b, err)
	}
	for _, s := range []string{"project group \"shop\"", "api/AGENTS.md", "api-v2/ is the project api-v2", "not a repository"} {
		if !strings.Contains(p.Session.Result, s) {
			t.Errorf("layout note lacks %q:\n%s", s, p.Session.Result)
		}
	}

	// Released, then found again at the next turn, with the agent's file.
	sess, _ := eng.st.Session(sid)
	eng.sup.Detach(sess.ActiveProviderSessionId, false)
	if err := eng.RemoveGroupWorkspace(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("workspace left after release: %v", err)
	}
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{SessionId: sid, Text: "say again"}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	for _, m := range []string{"api", "api-v2", "web"} {
		if got := gitOut(t, filepath.Join(root, m), "branch", "--show-current"); got != "hermesh/"+sid {
			t.Errorf("restored %s is on %q", m, got)
		}
	}
	// A fork copies the conversation only: it works in the source's workspace, its members and branch
	// (docs/session-fork.md), and what it writes is there.
	fk, err := eng.ForkSession(ctx, owner, &sessionv1.ForkSessionRequest{SourceSessionId: sid})
	if err != nil {
		t.Fatal(err)
	}
	fs := fk.Session.GetWorkspaceStrategy()
	if len(fs.GetMembers()) != 3 || fs.GetWorktreePath() != root || fs.GetBranch() != "hermesh/"+sid {
		t.Fatalf("fork's strategy: %v", fs)
	}
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{SessionId: fk.Session.SessionId, Text: "write api/f.txt|fork"}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, fk.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if b, err := os.ReadFile(filepath.Join(root, "api", "f.txt")); err != nil || string(b) != "fork" {
		t.Errorf("the fork's file in the shared workspace: %q %v", b, err)
	}
	if got := gitOut(t, filepath.Join(root, "api"), "branch", "--show-current"); got != "hermesh/"+sid {
		t.Errorf("api is on %q after the fork's turn", got)
	}
	// Archiving the source keeps the workspace while the fork works in it.
	src, _ := eng.st.Session(sid)
	if kept := eng.execArchiveSideEffects(ctx, src, src, nil, ""); !kept.Kept {
		t.Error("archiving the source did not keep the fork's workspace")
	}
	if _, err := os.Stat(filepath.Join(root, "api")); err != nil {
		t.Errorf("the workspace after archiving the source: %v", err)
	}
	if _, err := eng.PrepareMigrationSnapshot(ctx, owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "m1", SessionId: sid, DryRun: true}); err == nil || !strings.Contains(err.Error(), "project group") {
		t.Errorf("move: %v", err)
	}
}

// A member whose worktree cannot be made fails the turn, naming it, and takes back the
// worktrees and branches made before it.
func TestGroupSessionRollsBack(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	code := t.TempDir()
	api := groupRepo(t, code, "api")
	web := groupRepo(t, code, "web")
	for id, path := range map[string]string{"api": api, "web": web} {
		if err := eng.SyncWorkspace(id, path, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := eng.SyncGroup("shop", "", "", []string{"api", "web"}, nil); err != nil {
		t.Fatal(err)
	}
	// web's branch is checked out elsewhere already: its worktree cannot be made.
	gitOut(t, web, "worktree", "add", "-q", "-b", "feat/x", filepath.Join(code, "elsewhere"))
	owner := OwnerPrincipal("dev_owner", "Owner")
	res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "shop",
		RuntimeMode:   identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		Workspace:     &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE, Branch: "feat/x"},
		InitialPrompt: "say hi",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := res.Session.SessionId
	p := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_CRASHED)
	last := p.Runs[len(p.Runs)-1]
	if last.Status != sessionv1.RunStatus_RUN_STATUS_FAILED || !strings.Contains(last.GetFailure().GetMessage(), "web") {
		t.Fatalf("run: %v %v", last.Status, last.GetFailure())
	}
	if out := gitOut(t, api, "branch", "--list", "feat/x"); out != "" {
		t.Errorf("api kept the branch %q", out)
	}
	if root := p.Session.GetWorkspaceStrategy().GetWorktreePath(); root != "" {
		if _, err := os.Stat(filepath.Join(root, "api")); !os.IsNotExist(err) {
			t.Errorf("api's worktree left: %v", err)
		}
	}
}

// Each turn checkpoints every member; changes, patches and Git status are each member's and
// together; a rollback puts each member back (docs/project-groups.md §4.5, §4.6).
func TestGroupSessionCheckpoints(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	code := t.TempDir()
	for _, id := range []string{"api", "web"} {
		if err := eng.SyncWorkspace(id, groupRepo(t, code, id), "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := eng.SyncGroup("shop", "", "", []string{"api", "web"}, nil); err != nil {
		t.Fatal(err)
	}
	owner := OwnerPrincipal("dev_owner", "Owner")
	res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "shop",
		RuntimeMode:   identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		InitialPrompt: "write api/a.txt|one\nwrite web/b.txt|two",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := res.Session.SessionId
	p := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	root := p.Session.GetWorkspaceStrategy().GetWorktreePath()

	ckpts, _ := eng.st.Checkpoints(sid)
	if len(ckpts) != 2 || len(ckpts[0].Members) != 2 || len(ckpts[1].Members) != 2 {
		t.Fatalf("checkpoints: %v", ckpts)
	}
	got := map[string]string{}
	for _, f := range ckpts[1].Files {
		got[f.Path] = f.ProjectId
	}
	if got["api/a.txt"] != "api" || got["web/b.txt"] != "web" || len(got) != 2 {
		t.Fatalf("turn 1 files: %v", got)
	}
	for _, m := range []string{"api", "web"} {
		if out := gitOut(t, filepath.Join(code, m), "for-each-ref", "refs/hermesh/checkpoints/"+sid); strings.Count(out, "\n")+1 != 2 {
			t.Errorf("%s pins: %q", m, out)
		}
	}

	gs := p.Session.GetGitStatus()
	if gs.GetState() != sessionv1.GitState_GIT_STATE_DIRTY || len(gs.GetMembers()) != 2 || gs.GetDirtyFiles() != 2 || gs.GetBranch() != "hermesh/"+sid {
		t.Fatalf("git status: %v", gs)
	}
	if st := p.Session.GetProgress().GetDiffStat(); st.GetFilesChanged() != 2 {
		t.Fatalf("diff stat: %v", st)
	}

	d, err := eng.GetDiff(ctx, owner, &sessionv1.GetDiffRequest{SessionId: sid})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"diff --git a/api/a.txt b/api/a.txt", "+++ b/web/b.txt", "+one", "+two"} {
		if !strings.Contains(d.Diff, s) {
			t.Errorf("diff lacks %q:\n%s", s, d.Diff)
		}
	}
	d, err = eng.GetDiff(ctx, owner, &sessionv1.GetDiffRequest{SessionId: sid, ProjectId: "web"})
	if err != nil || len(d.Files) != 1 || d.Files[0].Path != "web/b.txt" || strings.Contains(d.Diff, "api/") {
		t.Fatalf("web's diff: %v %v", d, err)
	}
	d, err = eng.GetDiff(ctx, owner, &sessionv1.GetDiffRequest{SessionId: sid, Path: "api/a.txt", Turn: 1})
	if err != nil || len(d.Files) != 1 || d.Files[0].ProjectId != "api" {
		t.Fatalf("turn 1 of api/a.txt: %v %v", d, err)
	}

	// With its worktrees gone, the changes come from the checkpoints and nothing is made again.
	whole, err := eng.GetDiff(ctx, owner, &sessionv1.GetDiffRequest{SessionId: sid})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.RemoveGroupWorkspace(ctx, p.Session); err != nil {
		t.Fatal(err)
	}
	for turn, want := range []string{whole.Diff, whole.Diff} {
		d, err = eng.GetDiff(ctx, owner, &sessionv1.GetDiffRequest{SessionId: sid, Turn: uint32(turn)})
		if err != nil || d.Diff != want {
			t.Fatalf("turn %d without the worktrees: %v\n%s\nwant:\n%s", turn, err, d.GetDiff(), want)
		}
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("the diff made the group's workspace again: %v", err)
	}

	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid, RuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS, Text: "write web/c.txt|three",
	}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if _, err := os.Stat(filepath.Join(root, "web", "c.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.RollbackCheckpoint(ctx, owner, &sessionv1.RollbackCheckpointRequest{
		SessionId: sid, BeforeRunOrdinal: 2, Mode: sessionv1.RewindMode_REWIND_MODE_CODE_ONLY,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "web", "c.txt")); !os.IsNotExist(err) {
		t.Errorf("web/c.txt after the rollback: %v", err)
	}
	for _, f := range []string{"api/a.txt", "web/b.txt"} {
		if _, err := os.Stat(filepath.Join(root, f)); err != nil {
			t.Errorf("%s after the rollback: %v", f, err)
		}
	}
	if _, err := eng.RollbackCheckpoint(ctx, owner, &sessionv1.RollbackCheckpointRequest{
		SessionId: sid, BeforeRunOrdinal: 1, Mode: sessionv1.RewindMode_REWIND_MODE_CODE_ONLY,
	}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"api/a.txt", "web/b.txt"} {
		if _, err := os.Stat(filepath.Join(root, f)); !os.IsNotExist(err) {
			t.Errorf("%s after rolling back to the start: %v", f, err)
		}
	}
	s, _ := eng.st.Session(sid)
	if st := s.GetGitStatus().GetState(); st != sessionv1.GitState_GIT_STATE_CLEAN {
		t.Errorf("git status after rolling back to the start: %v", s.GetGitStatus())
	}
}

// Each member's pull request is its own, looked up in its own remote; the roll-up carries one only
// when exactly one member has one (docs/project-groups.md §4.6).
func TestGroupSessionPullRequests(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	code := t.TempDir()
	for _, id := range []string{"api", "web"} {
		repo := groupRepo(t, code, id)
		gitOut(t, repo, "remote", "add", "origin", "https://github.com/acme/"+id+".git")
		if err := eng.SyncWorkspace(id, repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := eng.SyncGroup("shop", "", "", []string{"api", "web"}, nil); err != nil {
		t.Fatal(err)
	}
	owner := OwnerPrincipal("dev_owner", "Owner")
	res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{ProjectId: "shop", InitialPrompt: "say hi"})
	if err != nil {
		t.Fatal(err)
	}
	sid := res.Session.SessionId
	sess := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE).Session
	branch := "hermesh/" + sid
	pushed := func(pid string) *sessionv1.MemberGitStatus {
		return &sessionv1.MemberGitStatus{ProjectId: pid, Status: &sessionv1.GitStatus{
			State: sessionv1.GitState_GIT_STATE_PUSHED, Branch: branch, TargetRef: "main", RepoUrl: "https://github.com/acme/" + pid}}
	}
	sess.GitStatus = &sessionv1.GitStatus{Members: []*sessionv1.MemberGitStatus{pushed("api"), pushed("web")}}
	rollUpGroup(sess.GitStatus)

	lookups := eng.memberPRLookups(ctx, sess, nil)
	if len(lookups) != 2 {
		t.Fatalf("lookups: %+v", lookups)
	}
	for _, l := range lookups {
		pid := strings.TrimPrefix(l.Key, sid+memberPRKeySep)
		if l.Repo.Owner != "acme" || l.Repo.Name != pid || l.Branch != branch {
			t.Errorf("lookup %+v", l)
		}
	}

	open := func(pid string, n uint32) vcs.PRInfo {
		return vcs.PRInfo{URL: fmt.Sprintf("https://github.com/acme/%s/pull/%d", pid, n), Number: n, Title: pid + " change",
			State: sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN, BaseRefName: "main", HeadRefName: branch}
	}
	one := applyMemberPRs(sess.GitStatus, map[string]vcs.PRInfo{"api": open("api", 7)})
	if one.PrUrl != "https://github.com/acme/api/pull/7" || one.PrTitle != "api change" || one.Members[0].Status.PrNumber != 7 || one.Members[1].Status.PrUrl != "" {
		t.Fatalf("one PR: %v", one)
	}
	both := applyMemberPRs(one, map[string]vcs.PRInfo{"web": open("web", 3)})
	if both.PrUrl != "" || both.Members[0].Status.PrNumber != 7 || both.Members[1].Status.PrNumber != 3 {
		t.Fatalf("two PRs: %v", both)
	}
	merged := open("api", 7)
	merged.State = sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED
	after := applyMemberPRs(both, map[string]vcs.PRInfo{"api": merged})
	if after.Members[0].Status.State != sessionv1.GitState_GIT_STATE_MERGED || after.State != sessionv1.GitState_GIT_STATE_PUSHED {
		t.Fatalf("api merged: %v", after)
	}

	// A refresh keeps each member's PR; one the agent opened goes to the member it is in.
	fresh := &sessionv1.GitStatus{Members: []*sessionv1.MemberGitStatus{pushed("api"), pushed("web")}}
	carryMemberPRs(fresh, one)
	attachMemberPR(fresh, "https://github.com/acme/web/pull/9", 9)
	rollUpGroup(fresh)
	if fresh.Members[0].Status.PrNumber != 7 || fresh.Members[0].Status.PrTitle != "api change" || fresh.Members[1].Status.PrNumber != 9 || fresh.PrUrl != "" {
		t.Fatalf("refresh: %v", fresh)
	}
}

// A member whose folder is gone refuses a new session, naming it (§4.11).
func TestGroupSessionMissingMember(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	code := t.TempDir()
	for _, id := range []string{"api", "web"} {
		if err := eng.SyncWorkspace(id, groupRepo(t, code, id), "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := eng.SyncGroup("shop", "", "", []string{"api", "web"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(code, "web"), filepath.Join(code, "web-moved")); err != nil {
		t.Fatal(err)
	}
	owner := OwnerPrincipal("dev_owner", "Owner")
	_, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{ProjectId: "shop", InitialPrompt: "say hi"})
	if err == nil || !strings.Contains(err.Error(), `"web"`) {
		t.Fatalf("start with web gone: %v", err)
	}
	if out := gitOut(t, filepath.Join(code, "api"), "branch", "--list", "hermesh/*"); out != "" {
		t.Errorf("api got %q", out)
	}
}
