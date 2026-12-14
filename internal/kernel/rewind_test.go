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
	"github.com/hermeshai/hermesh/internal/kernel/store"
)

func TestRewindFromMessageHotColdCodeOnlyAndFork(t *testing.T) {
	ctx := context.Background()
	eng, drv, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	repo := initGitProject(t)
	if err := eng.SyncWorkspace("demo", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}
	owner := OwnerPrincipal("dev_owner", "Owner")

	// Turn 1: create step1.txt
	startRes, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "demo",
		RuntimeMode:   identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		Workspace:     &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE},
		InitialPrompt: "write step1.txt|v1\nsay step1_done",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := startRes.Session.SessionId
	p1 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	wtPath := p1.Session.GetWorkspaceStrategy().GetWorktreePath()
	origNativeRef := p1.Session.GetProviderSessionRef()
	if origNativeRef == "" {
		t.Fatalf("expected non-empty native provider session ref after turn 1")
	}

	// Turn 2: create step2.txt
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId:   sid,
		RuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		Text:        "write step2.txt|v2\nsay step2_done",
	}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if _, err := os.Stat(filepath.Join(wtPath, "step2.txt")); err != nil {
		t.Fatalf("expected step2.txt before rewind: %v", err)
	}

	// 1. Hot in-process rewind before Turn #2 (CONVERSATION_AND_CODE):
	if _, err := eng.RollbackCheckpoint(ctx, owner, &sessionv1.RollbackCheckpointRequest{
		SessionId:        sid,
		BeforeRunOrdinal: 2,
		Mode:             sessionv1.RewindMode_REWIND_MODE_CONVERSATION_AND_CODE,
	}); err != nil {
		t.Fatalf("hot RollbackCheckpoint: %v", err)
	}
	if drv.RewindCount() != 1 {
		t.Fatalf("expected 1 hot in-process RewindConversation call, got %d", drv.RewindCount())
	}
	if _, err := os.Stat(filepath.Join(wtPath, "step2.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected step2.txt removed after code+conversation rewind")
	}
	if _, err := os.Stat(filepath.Join(wtPath, "step1.txt")); err != nil {
		t.Fatalf("expected step1.txt preserved after rewind to turn 1: %v", err)
	}

	// Send replacement Turn #2 (`history` + `write step2b.txt|v2b`): must reuse hot native session without <context_handoff>!
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId:   sid,
		RuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		Text:        "write step2b.txt|v2b\nhistory",
	}); err != nil {
		t.Fatal(err)
	}
	p2 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	var replacementRun *sessionv1.Run
	for _, r := range p2.Runs {
		if r.Ordinal == 2 && r.Status == sessionv1.RunStatus_RUN_STATUS_COMPLETED {
			replacementRun = r
		}
	}
	if replacementRun == nil {
		t.Fatalf("expected completed replacement run #2")
	}
	if replacementRun.HandoffSummary != "" {
		t.Fatalf("expected native rewind without text handoff, got handoff len=%d", len(replacementRun.HandoffSummary))
	}
	if !strings.Contains(p2.Session.Result, "write step1.txt|v1") || strings.Contains(p2.Session.Result, "step2.txt") {
		t.Fatalf("unexpected native history after hot rewind: %q", p2.Session.Result)
	}

	// 2. Cold truncating fork-on-resume when warm lease is gone (CONVERSATION_ONLY keeps step2b.txt!):
	eng.sup.Detach(p2.Session.ActiveProviderSessionId, false)
	if _, err := eng.RollbackCheckpoint(ctx, owner, &sessionv1.RollbackCheckpointRequest{
		SessionId:        sid,
		BeforeRunOrdinal: 2,
		Mode:             sessionv1.RewindMode_REWIND_MODE_CONVERSATION_ONLY,
	}); err != nil {
		t.Fatalf("cold RollbackCheckpoint: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wtPath, "step2b.txt")); err != nil {
		t.Fatalf("CONVERSATION_ONLY rewind must keep step2b.txt on disk: %v", err)
	}
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId:   sid,
		RuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		Text:        "history",
	}); err != nil {
		t.Fatal(err)
	}
	p3 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if p3.Session.GetProviderSessionRef() == origNativeRef {
		t.Fatalf("cold truncating rewind should fork a new native session id, still got %q", origNativeRef)
	}
	if !strings.Contains(p3.Session.Result, "write step1.txt|v1") || strings.Contains(p3.Session.Result, "step2b.txt") {
		t.Fatalf("unexpected native history after cold truncating rewind: %q", p3.Session.Result)
	}

	// 3. CODE_ONLY rewind restores files before Turn #2 while keeping Turn #2 in conversation + injecting notice next turn:
	_ = os.WriteFile(filepath.Join(wtPath, "extra_turn2.txt"), []byte("dirty"), 0o644)
	if _, err := eng.RollbackCheckpoint(ctx, owner, &sessionv1.RollbackCheckpointRequest{
		SessionId:        sid,
		BeforeRunOrdinal: 2,
		Mode:             sessionv1.RewindMode_REWIND_MODE_CODE_ONLY,
	}); err != nil {
		t.Fatalf("CODE_ONLY RollbackCheckpoint: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wtPath, "extra_turn2.txt")); !os.IsNotExist(err) {
		t.Fatalf("CODE_ONLY rewind must remove extra_turn2.txt")
	}
	afterCodeOnly, err := eng.GetSession(ctx, owner, sid)
	if err != nil {
		t.Fatal(err)
	}
	if afterCodeOnly.Session.GetProgress().GetTurnCount() != 2 {
		t.Fatalf("CODE_ONLY rewind must preserve turn count 2, got %d", afterCodeOnly.Session.GetProgress().GetTurnCount())
	}
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid,
		Text:      "history",
	}); err != nil {
		t.Fatal(err)
	}
	p4 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if !strings.Contains(p4.Session.Result, "[Hermesh] Note: the user restored workspace files") {
		t.Fatalf("expected post-rewind notice in turn 3 prompt history, got %q", p4.Session.Result)
	}

	// 4. ForkSession with BeforeRunOrdinal=1 (baseline 0-turn fork) and BeforeRunOrdinal=2 (native 1-turn fork):
	forkBase, err := eng.ForkSession(ctx, owner, &sessionv1.ForkSessionRequest{
		SourceSessionId:  sid,
		BeforeRunOrdinal: 1,
	})
	if err != nil {
		t.Fatalf("ForkSession(before=1): %v", err)
	}
	if forkBase.Session.GetProgress().GetTurnCount() != 0 {
		t.Fatalf("expected 0 turns on BeforeRunOrdinal=1 fork, got %d", forkBase.Session.GetProgress().GetTurnCount())
	}
	// A fork copies the conversation only: it works in the source's worktree, its files as they are now.
	if baseWt := forkBase.Session.GetWorkspaceStrategy().GetWorktreePath(); baseWt != wtPath {
		t.Fatalf("BeforeRunOrdinal=1 fork works in %q, want the source's %q", baseWt, wtPath)
	}
	if _, err := os.Stat(filepath.Join(wtPath, "step1.txt")); err != nil {
		t.Fatalf("forking must leave Turn 1's step1.txt in the worktree: %v", err)
	}

	forkTurn1, err := eng.ForkSession(ctx, owner, &sessionv1.ForkSessionRequest{
		SourceSessionId:  sid,
		BeforeRunOrdinal: 2,
	})
	if err != nil {
		t.Fatalf("ForkSession(before=2): %v", err)
	}
	if forkTurn1.Session.GetProgress().GetTurnCount() != 1 {
		t.Fatalf("expected 1 turn on BeforeRunOrdinal=2 fork, got %d", forkTurn1.Session.GetProgress().GetTurnCount())
	}
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: forkTurn1.Session.SessionId,
		Text:      "history",
	}); err != nil {
		t.Fatal(err)
	}
	pFork := waitForSessionStatus(t, eng, owner, forkTurn1.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if !strings.Contains(pFork.Session.Result, "write step1.txt|v1") {
		t.Fatalf("expected native forked history to include Turn 1, got %q", pFork.Session.Result)
	}
	for _, r := range pFork.Runs {
		if r.Ordinal == 2 && r.HandoffSummary != "" {
			t.Fatalf("expected native fork without text handoff summary")
		}
	}
}

func TestRewindScratchInterruptActiveWorktreeHeadAndHerGuard(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	owner := OwnerPrincipal("dev_owner", "Owner")

	// 1. Scratch (non-Git) conversation rewind + InterruptActive + queued cancellation + Turn 1 rewind:
	s1, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     ScratchProjectID,
		InitialPrompt: "say scratch_one",
	})
	if err != nil {
		t.Fatal(err)
	}
	scratchID := s1.Session.SessionId
	waitForSessionStatus(t, eng, owner, scratchID, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	// Start slow Turn 2 and queue Turn 3 behind it, then rewind before Turn 2 with InterruptActive=true!
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: scratchID,
		Text:      "sleep 10s\nsay slow_two",
	}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, scratchID, sessionv1.SessionStatus_SESSION_STATUS_RUNNING)
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: scratchID,
		Text:      "say queued_three",
		Intent:    sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE,
	}); err != nil {
		t.Fatal(err)
	}
	rbScratch, err := eng.RollbackCheckpoint(ctx, owner, &sessionv1.RollbackCheckpointRequest{
		SessionId:        scratchID,
		BeforeRunOrdinal: 2,
		Mode:             sessionv1.RewindMode_REWIND_MODE_CONVERSATION_ONLY,
		InterruptActive:  true,
	})
	if err != nil {
		t.Fatalf("scratch RollbackCheckpoint(before=2, interrupt=true): %v", err)
	}
	if rbScratch.Session.GetProgress().GetTurnCount() != 1 || rbScratch.Session.QueuedRunCount != 0 {
		t.Fatalf("expected turnCount=1 queued=0, got turns=%d queued=%d", rbScratch.Session.GetProgress().GetTurnCount(), rbScratch.Session.QueuedRunCount)
	}

	// Rewind Turn 1 -> resets session to Turn 0 with fresh provider state:
	rbZero, err := eng.RollbackCheckpoint(ctx, owner, &sessionv1.RollbackCheckpointRequest{
		SessionId:        scratchID,
		BeforeRunOrdinal: 1,
		Mode:             sessionv1.RewindMode_REWIND_MODE_CONVERSATION_ONLY,
	})
	if err != nil {
		t.Fatalf("scratch RollbackCheckpoint(before=1): %v", err)
	}
	if rbZero.Session.GetProgress().GetTurnCount() != 0 || rbZero.Session.ActiveProviderSessionId != "" {
		t.Fatalf("expected clean 0-turn session after rewinding Turn 1, got %+v", rbZero.Session)
	}

	// 2. Dedicated worktree resets unpushed git commits on HEAD, but leaves pushed commits on HEAD intact:
	repo := initGitProject(t)
	bareOrigin := filepath.Join(t.TempDir(), "origin.git")
	runCmd := func(dir string, args ...string) string {
		c := exec.Command("git", args...)
		c.Dir = dir
		out, cErr := c.CombinedOutput()
		if cErr != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, dir, cErr, out)
		}
		return strings.TrimSpace(string(out))
	}
	runCmd(repo, "init", "--bare", bareOrigin)
	runCmd(repo, "remote", "add", "origin", bareOrigin)
	if err := eng.SyncWorkspace("wtproj", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}
	wtLaunch, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "wtproj",
		RuntimeMode:   identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		Workspace:     &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE},
		InitialPrompt: "write base.txt|b1\nsay base_ok",
	})
	if err != nil {
		t.Fatal(err)
	}
	wtSid := wtLaunch.Session.SessionId
	wtP1 := waitForSessionStatus(t, eng, owner, wtSid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	wtDir := wtP1.Session.GetWorkspaceStrategy().GetWorktreePath()
	wtBranch := wtP1.Session.GetWorkspaceStrategy().GetBranch()
	headAtTurn1 := runCmd(wtDir, "rev-parse", "HEAD")

	// Simulate an unpushed commit made during Turn 2:
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId:   wtSid,
		RuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		Text:        "write committed.txt|c2\nsay turn2_ok",
	}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, wtSid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	runCmd(wtDir, "add", "committed.txt")
	runCmd(wtDir, "commit", "-m", "unpushed turn 2 commit")
	if got := runCmd(wtDir, "rev-parse", "HEAD"); got == headAtTurn1 {
		t.Fatalf("expected HEAD to advance on unpushed commit")
	}
	if _, err := eng.RollbackCheckpoint(ctx, owner, &sessionv1.RollbackCheckpointRequest{
		SessionId:        wtSid,
		BeforeRunOrdinal: 2,
		Mode:             sessionv1.RewindMode_REWIND_MODE_CONVERSATION_AND_CODE,
	}); err != nil {
		t.Fatalf("worktree unpushed RollbackCheckpoint: %v", err)
	}
	if got := runCmd(wtDir, "rev-parse", "HEAD"); got != headAtTurn1 {
		t.Fatalf("expected unpushed worktree HEAD to reset to %s, got %s", headAtTurn1, got)
	}
	if _, err := os.Stat(filepath.Join(wtDir, "committed.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected committed.txt removed from worktree after reset+restore")
	}

	// Now create a commit and push it to origin/<wtBranch>; rewind must NOT reset pushed HEAD!
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId:   wtSid,
		RuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		Text:        "write pushed.txt|p2\nsay pushed_turn",
	}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, wtSid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	runCmd(wtDir, "add", "pushed.txt")
	runCmd(wtDir, "commit", "-m", "pushed turn 2 commit")
	runCmd(wtDir, "push", "origin", wtBranch)
	pushedHead := runCmd(wtDir, "rev-parse", "HEAD")

	if _, err := eng.RollbackCheckpoint(ctx, owner, &sessionv1.RollbackCheckpointRequest{
		SessionId:        wtSid,
		BeforeRunOrdinal: 2,
		Mode:             sessionv1.RewindMode_REWIND_MODE_CONVERSATION_AND_CODE,
	}); err != nil {
		t.Fatalf("worktree pushed RollbackCheckpoint: %v", err)
	}
	if got := runCmd(wtDir, "rev-parse", "HEAD"); got != pushedHead {
		t.Fatalf("pushed worktree HEAD must not be reset, got %s want %s", got, pushedHead)
	}
	if _, err := os.Stat(filepath.Join(wtDir, "pushed.txt")); !os.IsNotExist(err) {
		t.Fatalf("working tree should still restore to Turn 1 files even when HEAD is pushed")
	}

	// 3. Her conversations are rejected by both RollbackCheckpoint and ForkSession:
	herSid := "s_her_guard_test"
	_, err = eng.Store().Mutate(func(tx *store.Tx) error {
		return tx.PutSession(&sessionv1.Session{
			SessionId:      herSid,
			ProjectId:      ScratchProjectID,
			Agent:          "her",
			Status:         sessionv1.SessionStatus_SESSION_STATUS_IDLE,
			CreatedBy:      "owner",
			ModelSelection: &sessionv1.ModelSelection{InstanceId: "her"},
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.RollbackCheckpoint(ctx, owner, &sessionv1.RollbackCheckpointRequest{
		SessionId:        herSid,
		BeforeRunOrdinal: 1,
	}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("expected FailedPrecondition rewinding Her session, got %v", err)
	}
	if _, err := eng.ForkSession(ctx, owner, &sessionv1.ForkSessionRequest{
		SourceSessionId: herSid,
	}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("expected FailedPrecondition forking Her session, got %v", err)
	}
}
