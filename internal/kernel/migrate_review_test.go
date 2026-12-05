package kernel

// Regression tests for the defects found in the review of PR #128; the original
// probe's name is kept.

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

type rvWorld struct {
	a, b           *Engine
	repoA, repoB   string
	owner          *Principal
	hugeFree       func(string) (uint64, bool)
	nextMigrationN int
}

func rvNewWorld(t *testing.T, mode identityv1.Workspace) *rvWorld {
	t.Helper()
	repoA, repoB := setupTwoGitRepos(t)
	free := func(string) (uint64, bool) { return 10 << 30, true }
	a, _ := openMigrationEngine(t, "m_aaaa1111", free)
	b, _ := openMigrationEngine(t, "m_bbbb2222", free)
	for _, x := range []struct {
		e *Engine
		p string
	}{{a, repoA}, {b, repoB}} {
		if err := x.e.SyncWorkspace("hermesh", x.p, "main", mode, "p", nil); err != nil {
			t.Fatal(err)
		}
	}
	return &rvWorld{a: a, b: b, repoA: repoA, repoB: repoB, owner: OwnerPrincipal("owner_1", "Owner")}
}

func (w *rvWorld) start(t *testing.T, e *Engine, prompt string) string {
	t.Helper()
	res, err := e.StartSession(context.Background(), w.owner, &sessionv1.StartSessionRequest{
		CommandId: "start_" + prompt, ProjectId: "hermesh", Title: "T", InitialPrompt: prompt,
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: "scripted-1"},
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	return res.Session.SessionId
}

// migrate drives one migration the way Owner.MigrateSession does: dry scan, target
// prep (which base commits it has), real snapshot + bundle, transfer, records, finalize.
func (w *rvWorld) migrate(t *testing.T, src, dst *Engine, dstMachine, sessID string) (*sessionv1.Session, error) {
	t.Helper()
	ctx := context.Background()
	w.nextMigrationN++
	migID := "mig_rv_" + string(rune('a'+w.nextMigrationN))
	dry, err := src.PrepareMigrationSnapshot(ctx, w.owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: migID, SessionId: sessID, DryRun: true})
	if err != nil {
		return nil, err
	}
	tgt, err := dst.PrepareMigrationTarget(ctx, w.owner, &sessionv1.PrepareMigrationTargetRequest{
		MigrationId: migID, TargetProjectId: "hermesh", IsGitRepo: dry.IsGitRepo, PreferredBranch: dry.Branch,
		DirtyBytes: dry.DirtyBytes, HistoryBytes: dry.HistoryBytes, Blobs: dry.Blobs,
		SourceSessionId: sessID, BaseCandidates: dry.BaseCandidates,
	})
	if err != nil {
		return nil, err
	}
	snap, err := src.PrepareMigrationSnapshot(ctx, w.owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: migID, SessionId: sessID, HaveOids: tgt.HaveOids})
	if err != nil {
		return nil, err
	}
	if snap.IsGitRepo {
		if _, err := pipeGitBundle(ctx, src, dst, w.owner, migID, sessID); err != nil {
			return nil, err
		}
	}
	var recs []*sessionv1.SessionRecordChunk
	if err := src.ExportSessionRecords(ctx, w.owner, &sessionv1.ExportSessionRecordsRequest{MigrationId: migID, SessionId: sessID, BlobSha256S: tgt.MissingBlobSha256S, IncludeScratchTar: !snap.IsGitRepo},
		func(c *sessionv1.SessionRecordChunk) error { recs = append(recs, c); return nil }); err != nil {
		return nil, err
	}
	env := recs[0].GetEnvelope()
	env.TargetProjectId, env.NewSessionId, env.FromMachineName, env.ToMachineName = "hermesh", tgt.NewSessionId, "Mac", "VPS"
	i := 0
	res, err := dst.CommitSessionMigration(ctx, w.owner, func() (*sessionv1.SessionRecordChunk, error) {
		if i >= len(recs) {
			return nil, io.EOF
		}
		i++
		return recs[i-1], nil
	})
	if err != nil {
		return nil, err
	}
	if _, err := src.FinalizeSessionMigration(ctx, w.owner, &sessionv1.FinalizeSessionMigrationRequest{MigrationId: migID, SessionId: sessID, MigratedToSessionId: res.Session.SessionId, MigratedToMachineId: dstMachine}); err != nil {
		return nil, err
	}
	return res.Session, nil
}

func rvSay(t *testing.T, e *Engine, p *Principal, sessID, text string) *sessionv1.SessionProjection {
	t.Helper()
	if _, err := e.DispatchMessage(context.Background(), p, &sessionv1.DispatchMessageRequest{CommandId: "say_" + sessID + text, SessionId: sessID, Text: text}); err != nil {
		t.Fatalf("DispatchMessage(%q): %v", text, err)
	}
	return waitForSessionStatus(t, e, p, sessID, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
}

func rvUserPrompts(p *sessionv1.SessionProjection) (out []string) {
	for _, r := range p.Runs {
		out = append(out, r.Prompt)
	}
	return out
}

// K1: the design's own scenario A3: Mac -> cloud -> back to the Mac.
func TestReviewKernel_RoundTripLosesTurns(t *testing.T) {
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	s1 := w.start(t, w.a, "say first turn on A")
	waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	s2, err := w.migrate(t, w.a, w.b, "m_bbbb2222", s1)
	if err != nil {
		t.Fatalf("A->B: %v", err)
	}
	onB := rvSay(t, w.b, w.owner, s2.SessionId, "say second turn on B")
	t.Logf("on B after its turn: runs=%d prompts=%q", len(onB.Runs), rvUserPrompts(onB))

	s3, err := w.migrate(t, w.b, w.a, "m_aaaa1111", s2.SessionId)
	if err != nil {
		t.Fatalf("B->A: %v", err)
	}
	back, err := w.a.GetSession(context.Background(), w.owner, s3.SessionId)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("back on A: runs=%d prompts=%q items=%d", len(back.Runs), rvUserPrompts(back), len(back.Items))
	if len(back.Runs) != len(onB.Runs) {
		t.Errorf("the session had %d turns on B and has %d after coming back to A (runs.run_id is the primary key; the old row keeps its session_id)", len(onB.Runs), len(back.Runs))
	}
	after := rvSay(t, w.a, w.owner, s3.SessionId, "say third turn on A")
	t.Logf("after one more turn on A: runs=%d prompts=%q", len(after.Runs), rvUserPrompts(after))
}

// K2: between the snapshot and the finalize the source must refuse new turns.
func TestReviewKernel_SourceAcceptsTurnAfterSnapshot(t *testing.T) {
	ctx := context.Background()
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	s1 := w.start(t, w.a, "say hello")
	waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	snap, err := w.a.PrepareMigrationSnapshot(ctx, w.owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "mig_k2", SessionId: s1})
	if err != nil {
		t.Fatal(err)
	}
	// Another device, Her, or an agent with a grant writes to the session while its pack is in flight.
	_, dErr := w.a.DispatchMessage(ctx, w.owner, &sessionv1.DispatchMessageRequest{CommandId: "late", SessionId: s1, Text: "write late.txt written-after-snapshot"})
	if dErr != nil {
		t.Logf("source refused the late message: %v", dErr)
		if _, err := w.a.UpdateSession(ctx, w.owner, &sessionv1.UpdateSessionRequest{CommandId: "late_upd", SessionId: s1, Title: "renamed"}); err == nil {
			t.Errorf("UpdateSession was accepted on a frozen session")
		}
		if _, err := w.a.RollbackCheckpoint(ctx, w.owner, &sessionv1.RollbackCheckpointRequest{CommandId: "late_rb", SessionId: s1, BeforeRunOrdinal: 1}); err == nil {
			t.Errorf("RollbackCheckpoint was accepted on a frozen session")
		}
		return
	}
	p := waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	wt := p.Session.GetWorkspaceStrategy().GetWorktreePath()
	_, statErr := os.Stat(filepath.Join(wt, "late.txt"))
	inSnap, _ := exec.Command("git", "-C", w.repoA, "ls-tree", "-r", "--name-only", snap.SnapshotRef).Output()
	t.Logf("turn ran on source after snapshot: runs=%d, late.txt on source disk=%v, in snapshot=%v", len(p.Runs), statErr == nil, strings.Contains(string(inSnap), "late.txt"))
	if _, err := w.a.FinalizeSessionMigration(ctx, w.owner, &sessionv1.FinalizeSessionMigrationRequest{MigrationId: "mig_k2", SessionId: s1, MigratedToSessionId: "s_x", MigratedToMachineId: "m_bbbb2222"}); err != nil {
		t.Fatal(err)
	}
	t.Errorf("the source ran a whole turn after its snapshot was taken (%d runs); that turn and its files are in neither the snapshot nor the export, and the source is now MIGRATED and hidden", len(p.Runs))
}

// K3: a worktree session whose worktree was released (archived, or freed by Storage).
func TestReviewKernel_ReleasedWorktreeSnapshotsMainCheckout(t *testing.T) {
	ctx := context.Background()
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	s1 := w.start(t, w.a, "write session.txt the-session-wrote-this")
	p := waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	wt := p.Session.GetWorkspaceStrategy().GetWorktreePath()
	if _, err := os.Stat(filepath.Join(wt, "session.txt")); err != nil {
		t.Skipf("scripted write did not produce the file: %v", err)
	}
	// The owner's own unrelated, uncommitted work in the project's main checkout.
	if err := os.WriteFile(filepath.Join(w.repoA, "owner-private-draft.txt"), []byte("not part of the session\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := w.a.UpdateSession(ctx, w.owner, &sessionv1.UpdateSessionRequest{CommandId: "arch", SessionId: s1, HasArchived: true, Archived: true}); err != nil {
		t.Fatalf("archive: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(wt); os.IsNotExist(err) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := os.Stat(wt); err == nil {
		t.Skip("worktree still present after archive in this harness")
	}
	snap, err := w.a.PrepareMigrationSnapshot(ctx, w.owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "mig_k3", SessionId: s1})
	if err != nil {
		t.Logf("refused: %v", err)
		return
	}
	files, _ := exec.Command("git", "-C", w.repoA, "ls-tree", "-r", "--name-only", snap.SnapshotRef).Output()
	t.Logf("snapshot taken of %q (session worktree was %q), branch=%q\nsnapshot files: %s", snap.SrcWorkdir, wt, snap.Branch, strings.ReplaceAll(strings.TrimSpace(string(files)), "\n", ", "))
	if strings.Contains(string(files), "owner-private-draft.txt") || !strings.Contains(string(files), "session.txt") {
		t.Errorf("the snapshot is the project's main checkout, not the session: has the owner's draft=%v, has the session's file=%v", strings.Contains(string(files), "owner-private-draft.txt"), strings.Contains(string(files), "session.txt"))
	}
}

// K4: "interrupt now and migrate" with a message waiting in the queue (owner/migrate.go:490 holds the queue).
func TestReviewKernel_QueuedMessageDropsHandoff(t *testing.T) {
	ctx := context.Background()
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	s1 := w.start(t, w.a, "say the plan is to rename Foo to Bar")
	waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if _, err := w.a.DispatchMessage(ctx, w.owner, &sessionv1.DispatchMessageRequest{CommandId: "long", SessionId: s1, Text: "sleep 30000"}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_RUNNING)
	if _, err := w.a.DispatchMessage(ctx, w.owner, &sessionv1.DispatchMessageRequest{CommandId: "queued", SessionId: s1, Text: "echo-prompt then run the tests", Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE}); err != nil {
		t.Fatalf("queue: %v", err)
	}
	if _, err := w.a.InterruptSession(ctx, w.owner, &sessionv1.InterruptSessionRequest{CommandId: "int", SessionId: s1, Reason: "migrating", HoldQueue: true}); err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	src := waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE, sessionv1.SessionStatus_SESSION_STATUS_CRASHED, sessionv1.SessionStatus_SESSION_STATUS_QUEUED)
	t.Logf("source status after interrupt-and-hold: %s", src.Session.Status)
	for _, r := range src.Runs {
		t.Logf("source run #%d status=%s provider_session=%q prompt=%q", r.Ordinal, r.Status, r.ProviderSessionId, r.Prompt)
	}
	s2, err := w.migrate(t, w.a, w.b, "m_bbbb2222", s1)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// The queued message is still queued on the target (not INTERRUPTED), held; the owner,
	// which held it for the migration, resumes the queue there.
	if s2.QueuedRunCount != 1 || !s2.QueueHeld {
		t.Fatalf("target after commit: queued=%d held=%v, want the queued message kept and held", s2.QueuedRunCount, s2.QueueHeld)
	}
	if _, err := w.b.ManageQueue(ctx, w.owner, &sessionv1.ManageQueueRequest{CommandId: "resume", SessionId: s2.SessionId, Operation: sessionv1.QueueOperation_QUEUE_OPERATION_RESUME_QUEUE}); err != nil {
		t.Fatalf("resume queue on target: %v", err)
	}
	dst := waitForSessionStatus(t, w.b, w.owner, s2.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	var last string
	for _, it := range dst.Items {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE {
			last = it.Text
		}
	}
	t.Logf("what the agent on the target was given for its first turn:\n%s", last)
	if !strings.Contains(last, "<environment_handoff>") || !strings.Contains(last, "rename Foo to Bar") {
		t.Errorf("the first turn on the target carries no handoff: environment note=%v, earlier conversation=%v", strings.Contains(last, "<environment_handoff>"), strings.Contains(last, "rename Foo to Bar"))
	}
}

// K5: the source worktree is to be released later (design D4, 24 h in the code).
func TestReviewKernel_MigratedSourceWorktreeIsNeverReleased(t *testing.T) {
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	s1 := w.start(t, w.a, "say hi")
	p := waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	wt := p.Session.GetWorkspaceStrategy().GetWorktreePath()
	if _, err := w.migrate(t, w.a, w.b, "m_bbbb2222", s1); err != nil {
		t.Fatal(err)
	}
	w.a.runArchiveCleanup(s1) // what the 24 h timer calls (engine.go: scheduleArchiveCleanup)
	_, statErr := os.Stat(wt)
	sess, _ := w.a.Store().Session(s1)
	listed, _ := w.a.ListSessions(context.Background(), w.owner, &sessionv1.ListSessionsRequest{IncludeArchived: true})
	t.Logf("after the cleanup the timer runs: worktree still on disk=%v, cleanup_pending=%v, status=%s, sessions the owner can list=%d", statErr == nil, sess.GetWorkspaceStrategy().GetArchiveCleanupPending(), sess.Status, len(listed.Sessions))
	if statErr == nil {
		t.Errorf("the cleanup returns at once for a MIGRATED session (it wants ARCHIVED): the worktree stays for good, under a session no list shows")
	}
}

// K6: a project folder that is not a git repository.
func TestReviewKernel_NonGitProjectMovesNoFiles(t *testing.T) {
	free := func(string) (uint64, bool) { return 10 << 30, true }
	a, _ := openMigrationEngine(t, "m_aaaa1111", free)
	b, _ := openMigrationEngine(t, "m_bbbb2222", free)
	dirA, dirB := t.TempDir(), t.TempDir()
	if err := a.SyncWorkspace("hermesh", dirA, "", identityv1.Workspace_WORKSPACE_IN_PLACE, "p", nil); err != nil {
		t.Fatal(err)
	}
	if err := b.SyncWorkspace("hermesh", dirB, "", identityv1.Workspace_WORKSPACE_IN_PLACE, "p", nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirB, "target-own.txt"), []byte("the target's own file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := &rvWorld{a: a, b: b, owner: OwnerPrincipal("owner_1", "Owner")}
	s1 := w.start(t, a, "write report.md the-session-wrote-this")
	waitForSessionStatus(t, a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if _, err := os.Stat(filepath.Join(dirA, "report.md")); err != nil {
		t.Skipf("scripted write did not produce the file: %v", err)
	}
	s2, err := w.migrate(t, a, b, "m_bbbb2222", s1)
	if err != nil {
		t.Logf("refused: %v", err)
		return
	}
	_, statErr := os.Stat(filepath.Join(s2.GetWorkspaceStrategy().GetWorktreePath(), "report.md"))
	t.Logf("migration succeeded; target workdir=%q (target project folder=%q); session's report.md there=%v", s2.GetWorkspaceStrategy().GetWorktreePath(), dirB, statErr == nil)
	if statErr != nil {
		t.Errorf("reported as migrated, but the session's files did not move; the session now runs in the target's own folder")
	}
}
