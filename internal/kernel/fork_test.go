package kernel

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// A fork copies the conversation only (docs/session-fork.md): it works in its source's worktree,
// on its branch; neither archiving nor deleting one takes the worktree from the other, and it
// goes once neither uses it.
func TestForkSharesTheWorktree(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	repo := initGitProject(t)
	if err := eng.SyncWorkspace("demo", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}
	owner := OwnerPrincipal("dev_owner", "Owner")
	start, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "demo",
		RuntimeMode:   identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		Workspace:     &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE},
		InitialPrompt: "write a.txt|source",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := start.Session.SessionId
	src := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE).Session
	wt, branch := src.GetWorkspaceStrategy().GetWorktreePath(), src.GetWorkspaceStrategy().GetBranch()
	if wt == "" || branch == "" {
		t.Fatalf("source's workspace: %v", src.GetWorkspaceStrategy())
	}

	// Forked from before its only turn: the conversation is empty, the files are as they are now.
	fk, err := eng.ForkSession(ctx, owner, &sessionv1.ForkSessionRequest{SourceSessionId: sid, BeforeRunOrdinal: 1})
	if err != nil {
		t.Fatal(err)
	}
	fid := fk.Session.SessionId
	if fs := fk.Session.GetWorkspaceStrategy(); fs.GetWorktreePath() != wt || fs.GetBranch() != branch {
		t.Fatalf("fork's workspace: %v, want %s on %s", fs, wt, branch)
	}
	if _, err := os.Stat(filepath.Join(wt, "a.txt")); err != nil {
		t.Fatalf("forking changed the files: %v", err)
	}
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{SessionId: fid, Text: "write b.txt|fork", RuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, fid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if b, err := os.ReadFile(filepath.Join(wt, "b.txt")); err != nil || string(b) != "fork" {
		t.Fatalf("the fork's file in the shared worktree: %q %v", b, err)
	}
	if got := gitOut(t, wt, "branch", "--show-current"); got != branch {
		t.Errorf("the worktree is on %q after the fork's turn", got)
	}
	if _, err := os.Stat(eng.vcs.WorktreePathForRepo(repo, fid)); !os.IsNotExist(err) {
		t.Errorf("a worktree of the fork's own: %v", err)
	}

	// Archiving the source keeps the worktree while the fork works in it; archiving the fork keeps it too.
	if !eng.execArchiveSideEffects(ctx, src, src, nil, "").Kept {
		t.Error("archiving the source did not keep its fork's worktree")
	}
	if fork, _ := eng.st.Session(fid); eng.execArchiveSideEffects(ctx, fork, fork, nil, "").Kept {
		t.Error("archiving the fork reported its source's worktree as its own")
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("the worktree after archiving: %v", err)
	}

	// Deleting the fork leaves it; deleting the source, with no fork left, removes it.
	if err := eng.DeleteSession(ctx, owner, fid); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("deleting the fork removed the source's worktree: %v", err)
	}
	if err := eng.DeleteSession(ctx, owner, sid); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(wt); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the worktree is left once neither session uses it")
		}
	}
}
