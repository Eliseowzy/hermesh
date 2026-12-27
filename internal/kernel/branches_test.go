package kernel

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/vcs"
)

// A new session's branch: in the project's own folder on another local branch, switched
// to first (not under a running session, not over uncommitted changes); in a worktree from
// another branch, or from origin's latest.
func TestLaunchOnBranches(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	owner := OwnerPrincipal("dev_owner", "Owner")

	repo := initGitProject(t)
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(repo, "branch", "feat/x")
	// origin, a commit ahead of the local main.
	origin := filepath.Join(t.TempDir(), "origin.git")
	git(repo, "init", "--bare", "-b", "main", origin)
	git(repo, "remote", "add", "origin", origin)
	git(repo, "push", "-q", "origin", "main")
	other := filepath.Join(t.TempDir(), "other")
	git(repo, "clone", "-q", origin, other)
	git(other, "-c", "user.name=T", "-c", "user.email=t@h.local", "commit", "-q", "--allow-empty", "-m", "on origin only")
	git(other, "push", "-q", "origin", "main")

	if err := eng.SyncWorkspace("proj", repo, "HEAD", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil); err != nil {
		t.Fatal(err)
	}
	launch := func(ws *sessionv1.WorkspaceStrategy, prompt string) (*sessionv1.Session, error) {
		res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{ProjectId: "proj", Workspace: ws, InitialPrompt: prompt})
		if err != nil {
			return nil, err
		}
		return res.Session, nil
	}
	// The first turn sets the folder up; its WORKSPACE item says how, once it is done.
	setUp := func(sess *sessionv1.Session) (*sessionv1.WorkspaceStep, *sessionv1.TurnItem, *sessionv1.Session) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for {
			proj, err := eng.GetSession(ctx, owner, sess.SessionId)
			if err != nil {
				t.Fatal(err)
			}
			for _, it := range proj.Items {
				if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_WORKSPACE && it.Status != "running" {
					return it.Workspace, it, proj.Session
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("no settled workspace step in %v", proj.Items)
			}
			time.Sleep(15 * time.Millisecond)
		}
	}
	inPlace := func(branch string) *sessionv1.WorkspaceStrategy {
		return &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE, Branch: branch}
	}

	// In place on feat/x: the answer comes before the folder is switched, which the first turn
	// does and says.
	sess, err := launch(inPlace("feat/x"), "sleep 2s")
	if err != nil {
		t.Fatal(err)
	}
	if sess.GetWorkspaceStrategy().GetBranch() != "feat/x" || sess.GetBranch() != "feat/x" {
		t.Fatalf("session on %q", sess.GetWorkspaceStrategy().GetBranch())
	}
	step, item, _ := setUp(sess)
	if item.Status != "completed" || step.Action != sessionv1.WorkspaceAction_WORKSPACE_ACTION_SWITCH || step.Branch != "feat/x" || step.PreviousBranch != "main" || step.Path != repo {
		t.Fatalf("switch step %v (%s)", step, item.Status)
	}
	if got := vcs.CurrentBranch(ctx, repo); got != "feat/x" {
		t.Fatalf("folder on %q", got)
	}

	// Not while a session works in the folder: refused at once, as before.
	if _, err := launch(inPlace("main"), "say hi"); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "is working in") {
		t.Fatalf("switch under a running session: %v", err)
	}
	waitForSessionStatus(t, eng, owner, sess.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	// Not over uncommitted changes: the turn fails at its first step, which says why, and the
	// folder stays where it was.
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main // edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sess, err = launch(inPlace("main"), "say hi")
	if err != nil {
		t.Fatal(err)
	}
	step, item, after := setUp(sess)
	if item.Status != "failed" || step.Action != sessionv1.WorkspaceAction_WORKSPACE_ACTION_SWITCH || !strings.Contains(item.Text, "uncommitted changes") || item.GetFailure().GetMessage() != item.Text {
		t.Fatalf("switch over changes: %v (%s: %q)", step, item.Status, item.Text)
	}
	if proj := waitForSessionStatus(t, eng, owner, sess.SessionId, sessionv1.SessionStatus_SESSION_STATUS_CRASHED); proj.Runs[0].ErrorCode != "workspace_error" {
		t.Fatalf("run ended %q, session %v", proj.Runs[0].ErrorCode, after.Status)
	}
	if got := vcs.CurrentBranch(ctx, repo); got != "feat/x" {
		t.Fatalf("folder moved to %q", got)
	}
	// The branch it is on already needs no switch, changes or not: the folder is kept.
	sess, err = launch(inPlace("feat/x"), "say hi")
	if err != nil {
		t.Fatalf("on the branch checked out: %v", err)
	}
	if step, item, _ := setUp(sess); item.Status != "completed" || step.Action != sessionv1.WorkspaceAction_WORKSPACE_ACTION_KEEP || step.Branch != "feat/x" {
		t.Fatalf("keep step %v (%s)", step, item.Status)
	}
	waitForSessionStatus(t, eng, owner, sess.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	git(repo, "checkout", "--", "main.go")

	// A worktree from another local branch: its branch is named in the answer, made in the turn.
	git(repo, "commit", "-q", "--allow-empty", "-m", "on feat/x")
	sess, err = launch(&sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE, BaseRef: "feat/x"}, "say hi")
	if err != nil {
		t.Fatal(err)
	}
	if sess.GetWorkspaceStrategy().GetBranch() != "hermesh/"+sess.SessionId || sess.GetWorkspaceStrategy().GetWorktreePath() != "" {
		t.Fatalf("answered with %v", sess.GetWorkspaceStrategy())
	}
	step, item, after = setUp(sess)
	if item.Status != "completed" || step.Action != sessionv1.WorkspaceAction_WORKSPACE_ACTION_CREATE || step.Branch != "hermesh/"+sess.SessionId || step.BaseRef != "feat/x" || step.Path != after.GetWorkspaceStrategy().GetWorktreePath() {
		t.Fatalf("worktree step %v (%s), session %v", step, item.Status, after.GetWorkspaceStrategy())
	}
	if got := git(step.Path, "log", "-1", "--format=%s"); got != "on feat/x" {
		t.Fatalf("worktree from feat/x starts at %q", got)
	}

	// A worktree from origin's main: fetched first, so it has the commit the local main lacks.
	sess, err = launch(&sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE, BaseRef: "main", FromRemote: true}, "say hi")
	if err != nil {
		t.Fatal(err)
	}
	step, item, after = setUp(sess)
	if item.Status != "completed" || step.BaseRef != "origin/main" || after.GetWorkspaceStrategy().GetBaseRef() != "origin/main" {
		t.Fatalf("worktree from origin: %v (%s), session %v", step, item.Status, after.GetWorkspaceStrategy())
	}
	if got := git(step.Path, "log", "-1", "--format=%s"); got != "on origin only" {
		t.Fatalf("worktree from origin starts at %q", got)
	}
	// A branch origin doesn't have: the fetch fails, said in the step, and no worktree.
	sess, err = launch(&sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE, BaseRef: "nowhere", FromRemote: true}, "say hi")
	if err != nil {
		t.Fatal(err)
	}
	step, item, _ = setUp(sess)
	if item.Status != "failed" || step.Action != sessionv1.WorkspaceAction_WORKSPACE_ACTION_FETCH || !strings.Contains(item.Text, "fetch nowhere from origin") {
		t.Fatalf("missing remote branch: %v (%s: %q)", step, item.Status, item.Text)
	}
	if proj := waitForSessionStatus(t, eng, owner, sess.SessionId, sessionv1.SessionStatus_SESSION_STATUS_CRASHED); proj.Session.GetWorkspaceStrategy().GetWorktreePath() != "" {
		t.Fatalf("a worktree after a failed fetch: %v", proj.Session.GetWorkspaceStrategy())
	}
}

func TestInPlaceBranchTrackingAndRecovery(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	owner := OwnerPrincipal("dev_owner", "Owner")

	// The number in the path must not read as an HTTP status when a failure names the folder.
	repo := filepath.Join(t.TempDir(), "app_503_x")
	if err := os.Rename(initGitProject(t), repo); err != nil {
		t.Fatal(err)
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := eng.SyncWorkspace("proj", repo, "HEAD", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil); err != nil {
		t.Fatal(err)
	}
	inPlace := func(branch string) *sessionv1.WorkspaceStrategy {
		return &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE, Branch: branch}
	}
	waitWorkspaceStep := func(sessionID string, minCount int) *sessionv1.TurnItem {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for {
			proj, err := eng.GetSession(ctx, owner, sessionID)
			if err != nil {
				t.Fatal(err)
			}
			var wsItems []*sessionv1.TurnItem
			for _, it := range proj.Items {
				if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_WORKSPACE && it.Status != "running" {
					wsItems = append(wsItems, it)
				}
			}
			if len(wsItems) >= minCount {
				return wsItems[len(wsItems)-1]
			}
			if time.Now().After(deadline) {
				t.Fatalf("expected at least %d settled workspace steps, got %d", minCount, len(wsItems))
			}
			time.Sleep(15 * time.Millisecond)
		}
	}

	// Case 1: Agent creates a new branch during turn 1 and leaves uncommitted changes.
	// Post-turn sync updates session branch to feat/new; turn 2 proceeds smoothly without switching back.
	startRes, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "proj",
		Workspace:     inPlace("main"),
		InitialPrompt: "sleep 400ms\nsay created branch",
	})
	if err != nil {
		t.Fatal(err)
	}
	sess := startRes.Session
	waitWorkspaceStep(sess.SessionId, 1)
	git(repo, "checkout", "-b", "feat/new")
	dirtyFile := filepath.Join(repo, "main.go")
	if err := os.WriteFile(dirtyFile, []byte("package main // feat/new uncommitted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	proj := waitForSessionStatus(t, eng, owner, sess.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if proj.Session.GetBranch() != "feat/new" || proj.Session.GetWorkspaceStrategy().GetBranch() != "feat/new" {
		t.Fatalf("after turn 1 branch sync: branch=%q strategy=%q", proj.Session.GetBranch(), proj.Session.GetWorkspaceStrategy().GetBranch())
	}
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd-case1-turn2",
		SessionId: sess.SessionId,
		Text:      "say continue on feat/new",
	}); err != nil {
		t.Fatal(err)
	}
	proj = waitForSessionStatus(t, eng, owner, sess.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if proj.Session.GetBranch() != "feat/new" || vcs.CurrentBranch(ctx, repo) != "feat/new" {
		t.Fatalf("turn 2 should stay on feat/new: sess=%q repo=%q", proj.Session.GetBranch(), vcs.CurrentBranch(ctx, repo))
	}
	if data, err := os.ReadFile(dirtyFile); err != nil || !strings.Contains(string(data), "feat/new uncommitted") {
		t.Fatalf("uncommitted changes lost: %q (%v)", string(data), err)
	}

	// Commit changes on feat/new so working tree is clean for Case 2.
	git(repo, "add", "main.go")
	git(repo, "-c", "user.name=T", "-c", "user.email=t@h.local", "commit", "-q", "-m", "feat/new work")

	// Case 2: Externally switched to main with clean working tree -> turn 3 auto-switches back to feat/new.
	git(repo, "switch", "main")
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd-case2-turn3",
		SessionId: sess.SessionId,
		Text:      "say auto switch back",
	}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, sess.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if got := vcs.CurrentBranch(ctx, repo); got != "feat/new" {
		t.Fatalf("expected auto-switch back to feat/new, repo on %q", got)
	}
	swItem := waitWorkspaceStep(sess.SessionId, 2)
	if swItem.Status != "completed" || swItem.GetWorkspace().GetAction() != sessionv1.WorkspaceAction_WORKSPACE_ACTION_SWITCH || swItem.GetWorkspace().GetBranch() != "feat/new" || swItem.GetWorkspace().GetPreviousBranch() != "main" {
		t.Fatalf("unexpected auto-switch item: %+v", swItem)
	}

	// Case 3: Externally switched to main with uncommitted changes -> blocked safely without overwriting branch;
	// UpdateSession(WorkspaceBranch: "main") + DispatchMessage continues via KEEP on main.
	git(repo, "switch", "main")
	if err := os.WriteFile(dirtyFile, []byte("package main // main dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd-case3-blocked",
		SessionId: sess.SessionId,
		Text:      "say should block",
	}); err != nil {
		t.Fatal(err)
	}
	proj = waitForSessionStatus(t, eng, owner, sess.SessionId, sessionv1.SessionStatus_SESSION_STATUS_CRASHED)
	lastRun := proj.Runs[len(proj.Runs)-1]
	if lastRun.ErrorCode != workspaceErrorCode {
		t.Fatalf("expected workspace_error, got %q", lastRun.ErrorCode)
	}
	if lastRun.GetFailure().GetKind() != sessionv1.FailureKind_FAILURE_KIND_WORKSPACE {
		t.Fatalf("expected FAILURE_KIND_WORKSPACE on dirty switch, got %v", lastRun.GetFailure().GetKind())
	}
	failItem := waitWorkspaceStep(sess.SessionId, 3)
	if failItem.Status != "failed" || failItem.GetWorkspace().GetAction() != sessionv1.WorkspaceAction_WORKSPACE_ACTION_SWITCH || failItem.GetWorkspace().GetPreviousBranch() != "main" || failItem.GetWorkspace().GetBranch() != "feat/new" {
		t.Fatalf("unexpected failed switch item: %+v", failItem)
	}
	// Failed workspace switch must NOT silently adopt main.
	if proj.Session.GetBranch() != "feat/new" {
		t.Fatalf("failed switch should preserve tracked branch feat/new, got %q", proj.Session.GetBranch())
	}
	if vcs.CurrentBranch(ctx, repo) != "main" {
		t.Fatalf("repo should stay on main, got %q", vcs.CurrentBranch(ctx, repo))
	}

	updRes, err := eng.UpdateSession(ctx, owner, &sessionv1.UpdateSessionRequest{
		CommandId:       "cmd-case3-adopt-main",
		SessionId:       sess.SessionId,
		WorkspaceBranch: "main",
	})
	if err != nil {
		t.Fatalf("UpdateSession workspace_branch failed: %v", err)
	}
	if updRes.Session.GetBranch() != "main" || updRes.Session.GetWorkspaceStrategy().GetBranch() != "main" {
		t.Fatalf("expected adopted branch main, got %q / %q", updRes.Session.GetBranch(), updRes.Session.GetWorkspaceStrategy().GetBranch())
	}
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd-case3-continue-main",
		SessionId: sess.SessionId,
		Text:      "say continue on main",
	}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, sess.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	keepItem := waitWorkspaceStep(sess.SessionId, 4)
	if keepItem.Status != "completed" || keepItem.GetWorkspace().GetAction() != sessionv1.WorkspaceAction_WORKSPACE_ACTION_KEEP || keepItem.GetWorkspace().GetBranch() != "main" {
		t.Fatalf("expected KEEP on main after adopting branch, got %+v", keepItem)
	}
	if data, err := os.ReadFile(dirtyFile); err != nil || !strings.Contains(string(data), "main dirty") {
		t.Fatalf("main uncommitted changes lost: %q (%v)", string(data), err)
	}
	git(repo, "checkout", "--", "main.go")

	// Case 4: Tracked branch deleted externally -> adopts current HEAD (main) and proceeds.
	git(repo, "checkout", "-b", "feat/temp")
	startTemp, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "proj",
		Workspace:     inPlace("feat/temp"),
		InitialPrompt: "say on temp",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, startTemp.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	git(repo, "switch", "main")
	git(repo, "branch", "-D", "feat/temp")
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd-case4-deleted-branch",
		SessionId: startTemp.Session.SessionId,
		Text:      "say after branch deleted",
	}); err != nil {
		t.Fatal(err)
	}
	proj = waitForSessionStatus(t, eng, owner, startTemp.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if proj.Session.GetBranch() != "main" || proj.Session.GetWorkspaceStrategy().GetBranch() != "main" {
		t.Fatalf("expected deleted branch fallback to main, got %q / %q", proj.Session.GetBranch(), proj.Session.GetWorkspaceStrategy().GetBranch())
	}

	// Case 5: Updating workspace_branch on a worktree session is rejected.
	wtStart, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "proj",
		Workspace:     &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE, BaseRef: "main"},
		InitialPrompt: "say in worktree",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, wtStart.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if _, err := eng.UpdateSession(ctx, owner, &sessionv1.UpdateSessionRequest{
		CommandId:       "cmd-case5-wt-reject",
		SessionId:       wtStart.Session.SessionId,
		WorkspaceBranch: "main",
	}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected CodeInvalidArgument for worktree workspace_branch update, got %v", err)
	}
}

func TestInPlaceConcurrentBranchSwitchAndRetryPromptReplay(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	owner := OwnerPrincipal("dev_owner", "Owner")

	// The number in the path must not read as an HTTP status when a failure names the folder.
	repo := filepath.Join(t.TempDir(), "app_503_x")
	if err := os.Rename(initGitProject(t), repo); err != nil {
		t.Fatal(err)
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(repo, "branch", "feat/icon-layout")
	git(repo, "branch", "feat/perm-memory")
	git(repo, "branch", "feat/extra")
	if err := eng.SyncWorkspace("proj", repo, "HEAD", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil); err != nil {
		t.Fatal(err)
	}
	inPlace := func(branch string) *sessionv1.WorkspaceStrategy {
		return &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE, Branch: branch}
	}

	// Set up three in_place sessions on distinct branches.
	resA, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "proj",
		Title:         "机器人图标布局优化",
		Workspace:     inPlace("feat/icon-layout"),
		InitialPrompt: "say A1 ready",
	})
	if err != nil {
		t.Fatal(err)
	}
	sessA := resA.Session.SessionId
	waitForSessionStatus(t, eng, owner, sessA, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	resC, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "proj",
		Title:         "额外任务",
		Workspace:     inPlace("feat/extra"),
		InitialPrompt: "say C1 ready",
	})
	if err != nil {
		t.Fatal(err)
	}
	sessC := resC.Session.SessionId
	waitForSessionStatus(t, eng, owner, sessC, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	resB, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "proj",
		Title:         "手机权限授权逻辑",
		Workspace:     inPlace("feat/perm-memory"),
		InitialPrompt: "say B1 ready",
	})
	if err != nil {
		t.Fatal(err)
	}
	sessB := resB.Session.SessionId
	waitForSessionStatus(t, eng, owner, sessB, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if got := vcs.CurrentBranch(ctx, repo); got != "feat/perm-memory" {
		t.Fatalf("expected repo on feat/perm-memory, got %q", got)
	}

	// 1. Session B runs a 300ms turn on feat/perm-memory while Session A and Session C
	//    both dispatch turns requiring branch switches: both wait cleanly in FIFO order
	//    and complete without crashing.
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd-b2-running",
		SessionId: sessB,
		Text:      "sleep 300ms\nsay B2 done",
	}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, sessB, sessionv1.SessionStatus_SESSION_STATUS_RUNNING)

	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd-a2-wait-switch",
		SessionId: sessA,
		Text:      "sleep 80ms\nsay A2 fixed CI",
	}); err != nil {
		t.Fatal(err)
	}
	// Wait until Session A has entered the in_place switch queue so FIFO ordering with Session C is deterministic.
	ticketDeadline := time.Now().Add(4 * time.Second)
	for {
		eng.inPlaceMu.Lock()
		queuedA := eng.inPlaceSwitchTickets[sessA] > 0
		eng.inPlaceMu.Unlock()
		if queuedA {
			break
		}
		if time.Now().After(ticketDeadline) {
			t.Fatal("session A did not enter in_place switch wait queue")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd-c2-wait-switch",
		SessionId: sessC,
		Text:      "say C2 done",
	}); err != nil {
		t.Fatal(err)
	}

	projB := waitForSessionStatus(t, eng, owner, sessB, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	projA := waitForSessionStatus(t, eng, owner, sessA, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	projC := waitForSessionStatus(t, eng, owner, sessC, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if projB.Session.Result != "B2 done" || projA.Session.Result != "A2 fixed CI" || projC.Session.Result != "C2 done" {
		t.Fatalf("unexpected concurrent results: B=%q A=%q C=%q", projB.Session.Result, projA.Session.Result, projC.Session.Result)
	}
	if got := vcs.CurrentBranch(ctx, repo); got != "feat/extra" {
		t.Fatalf("expected FIFO final branch feat/extra, got %q", got)
	}

	// 2. When Session C pauses in WAITING_INPUT (human question), Session A fails immediately
	//    with FAILURE_KIND_WORKSPACE naming Session C rather than hanging forever; once Session C
	//    finishes, clicking Retry ("Continue the interrupted task.") on Session A replays the
	//    original unexecuted prompt ("say A3 CI fixed after retry") on the existing ProviderSession.
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd-c3-question",
		SessionId: sessC,
		Text:      "ask q1|Deploy?|Yes,No\nsay C3 answered",
	}); err != nil {
		t.Fatal(err)
	}
	waitC := waitForSessionStatus(t, eng, owner, sessC, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)

	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd-a3-blocked-by-waiting",
		SessionId: sessA,
		Text:      "say A3 CI fixed after retry",
	}); err != nil {
		t.Fatal(err)
	}
	crashedA := waitForSessionStatus(t, eng, owner, sessA, sessionv1.SessionStatus_SESSION_STATUS_CRASHED)
	failedRun := crashedA.Runs[len(crashedA.Runs)-1]
	if failedRun.GetFailure().GetKind() != sessionv1.FailureKind_FAILURE_KIND_WORKSPACE {
		t.Fatalf("expected FAILURE_KIND_WORKSPACE, got %v", failedRun.GetFailure())
	}
	if !strings.Contains(failedRun.GetFailure().GetMessage(), "额外任务") || !strings.Contains(failedRun.GetFailure().GetMessage(), "is waiting for input in") {
		t.Fatalf("expected waiting session title in message, got %q", failedRun.GetFailure().GetMessage())
	}
	if failedRun.ProviderSessionId != "" {
		t.Fatalf("workspace-blocked run should have empty ProviderSessionId, got %q", failedRun.ProviderSessionId)
	}

	// Click Retry once while still blocked ("Continue the interrupted task.") to verify multiple
	// failed retries still preserve the original unexecuted Turn 3 prompt without duplicating retry text.
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd-a4-early-retry",
		SessionId: sessA,
		Text:      "Continue the interrupted task.",
	}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, sessA, sessionv1.SessionStatus_SESSION_STATUS_CRASHED)

	// Unblock Session C by answering its question.
	if _, err := eng.RespondRuntimeRequest(ctx, owner, &sessionv1.RespondRuntimeRequestRequest{
		SessionId: sessC,
		RequestId: waitC.Session.PendingRequestId,
		Answers:   map[string]*sessionv1.QuestionAnswer{"q1": {SelectedOptions: []string{"Yes"}}},
	}); err != nil {
		t.Fatalf("RespondRuntimeRequest: %v", err)
	}
	waitForSessionStatus(t, eng, owner, sessC, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	// Retry Session A now that Session C is idle -> switches to feat/icon-layout AND replays Turn 3's prompt!
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd-a5-final-retry",
		SessionId: sessA,
		Text:      "Continue the interrupted task.",
	}); err != nil {
		t.Fatal(err)
	}
	recoveredA := waitForSessionStatus(t, eng, owner, sessA, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if got := vcs.CurrentBranch(ctx, repo); got != "feat/icon-layout" {
		t.Fatalf("expected repo switched to feat/icon-layout, got %q", got)
	}
	if !strings.Contains(recoveredA.Session.Result, "A3 CI fixed after retry") {
		t.Fatalf("expected replayed Turn 3 prompt output in Result, got %q", recoveredA.Session.Result)
	}
}
