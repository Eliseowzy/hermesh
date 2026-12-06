package kernel

// Regression tests for the defects found in the review of PR #128; the original
// probe's name is kept.

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/kernel/vcs"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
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

type rv2Opts struct {
	project    string
	noFinalize bool
	midReceive func()
}

func rv2Migrate(t *testing.T, owner *Principal, src, dst *Engine, dstMachine, sessID, migID string, o rv2Opts) (*sessionv1.Session, error) {
	t.Helper()
	ctx := context.Background()
	if o.project == "" {
		o.project = "hermesh"
	}
	dry, err := src.PrepareMigrationSnapshot(ctx, owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: migID, SessionId: sessID, DryRun: true})
	if err != nil {
		return nil, err
	}
	tgt, err := dst.PrepareMigrationTarget(ctx, owner, &sessionv1.PrepareMigrationTargetRequest{
		MigrationId: migID, TargetProjectId: o.project, IsGitRepo: dry.IsGitRepo, PreferredBranch: dry.Branch,
		DirtyBytes: dry.DirtyBytes, HistoryBytes: dry.HistoryBytes, Blobs: dry.Blobs,
		SourceSessionId: sessID, BaseCandidates: dry.BaseCandidates,
	})
	if err != nil {
		return nil, err
	}
	snap, err := src.PrepareMigrationSnapshot(ctx, owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: migID, SessionId: sessID, HaveOids: tgt.HaveOids})
	if err != nil {
		return nil, err
	}
	if snap.IsGitRepo {
		var chunks []*sessionv1.GitWireChunk
		if err := src.GitSendPack(ctx, owner, &sessionv1.GitSendPackRequest{MigrationId: migID, SessionId: sessID}, func(c *sessionv1.GitWireChunk) error {
			chunks = append(chunks, c)
			return nil
		}); err != nil {
			return nil, err
		}
		i := 0
		if _, err := dst.GitReceivePack(ctx, owner, func() (*sessionv1.GitWireChunk, error) {
			if i >= len(chunks) {
				return nil, io.EOF
			}
			if i == 1 && o.midReceive != nil {
				o.midReceive()
			}
			i++
			return chunks[i-1], nil
		}); err != nil {
			return nil, err
		}
	}
	var recs []*sessionv1.SessionRecordChunk
	if err := src.ExportSessionRecords(ctx, owner, &sessionv1.ExportSessionRecordsRequest{MigrationId: migID, SessionId: sessID, BlobSha256S: tgt.MissingBlobSha256S},
		func(c *sessionv1.SessionRecordChunk) error { recs = append(recs, c); return nil }); err != nil {
		return nil, err
	}
	env := recs[0].GetEnvelope()
	env.TargetProjectId, env.NewSessionId, env.FromMachineName, env.ToMachineName = o.project, tgt.NewSessionId, "Mac", "VPS"
	i := 0
	res, err := dst.CommitSessionMigration(ctx, owner, func() (*sessionv1.SessionRecordChunk, error) {
		if i >= len(recs) {
			return nil, io.EOF
		}
		i++
		return recs[i-1], nil
	})
	if err != nil {
		return nil, err
	}
	if !o.noFinalize {
		if _, err := src.FinalizeSessionMigration(ctx, owner, &sessionv1.FinalizeSessionMigrationRequest{MigrationId: migID, SessionId: sessID, MigratedToSessionId: res.Session.SessionId, MigratedToMachineId: dstMachine}); err != nil {
			return nil, err
		}
	}
	return res.Session, nil
}

func rv2Ls(dir string) []string {
	var out []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, rel)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func rv2Has(list []string, name string) bool {
	for _, f := range list {
		if f == name {
			return true
		}
	}
	return false
}

// N1: an in-place project session moved to B must continue inside its restored worktree.
func TestReview2_InPlaceSessionContinuesOutsideItsMovedFiles(t *testing.T) {
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_IN_PLACE)
	s1 := w.start(t, w.a, "write draft.txt uncommitted-work-from-A")
	waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if _, err := os.Stat(filepath.Join(w.repoA, "draft.txt")); err != nil {
		t.Skipf("scripted write did not produce the file in the project folder: %v", err)
	}

	s2, err := rv2Migrate(t, w.owner, w.a, w.b, "m_bbbb2222", s1, "mig_rv2_inplace", rv2Opts{})
	if err != nil {
		t.Fatalf("migrate in-place session: %v", err)
	}
	wt := s2.GetWorkspaceStrategy().GetWorktreePath()
	if s2.GetWorkspaceStrategy().GetMode() != identityv1.Workspace_WORKSPACE_WORKTREE || s2.Workspace != identityv1.Workspace_WORKSPACE_WORKTREE {
		t.Fatalf("expected target session to be WORKSPACE_WORKTREE, got mode=%s workspace=%s", s2.GetWorkspaceStrategy().GetMode(), s2.Workspace)
	}
	if !rv2Has(rv2Ls(wt), "draft.txt") {
		t.Fatalf("draft.txt missing from restored worktree %q", wt)
	}

	p := rvSay(t, w.b, w.owner, s2.SessionId, "write after.txt written-on-B")
	last := p.Runs[len(p.Runs)-1]
	inWt, inMain := rv2Has(rv2Ls(wt), "after.txt"), rv2Has(rv2Ls(w.repoB), "after.txt")
	if !inWt || inMain {
		t.Errorf("first turn on B did not run in restored worktree (inWt=%v, inMain=%v, status=%s, err=%q)", inWt, inMain, last.Status, last.ErrorMessage)
	}
}

// N2: no-project ("scratch") sessions share one folder per machine and are explicitly refused.
func TestReview2_NoProjectSession(t *testing.T) {
	free := func(string) (uint64, bool) { return 10 << 30, true }
	a, _ := openMigrationEngine(t, "m_aaaa1111", free)
	b, _ := openMigrationEngine(t, "m_bbbb2222", free)
	owner := OwnerPrincipal("owner_1", "Owner")
	start := func(prompt string) string {
		res, err := a.StartSession(context.Background(), owner, &sessionv1.StartSessionRequest{
			CommandId: "start_" + prompt, ProjectId: ScratchProjectID, Title: "T", InitialPrompt: prompt,
			ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: "scripted-1"},
		})
		if err != nil {
			t.Fatalf("StartSession: %v", err)
		}
		waitForSessionStatus(t, a, owner, res.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
		return res.Session.SessionId
	}
	s1 := start("write mine.txt the-moved-session-wrote-this")
	_ = start("write other-session-secret.txt another-session-wrote-this")

	if _, err := rv2Migrate(t, owner, a, b, "m_bbbb2222", s1, "mig_rv2_scratch", rv2Opts{project: ScratchProjectID}); err == nil {
		t.Fatalf("expected no-project session migration to be refused")
	}
}

// N3: target committed, finalize lost, 30 minutes pass — source must stay frozen.
func TestReview2_SourceUnfreezesByItselfAfterTargetCommitted(t *testing.T) {
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	s1 := w.start(t, w.a, "say first turn on A")
	waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	s2, err := rv2Migrate(t, w.owner, w.a, w.b, "m_bbbb2222", s1, "mig_rv2_expire", rv2Opts{noFinalize: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.a.DispatchMessage(context.Background(), w.owner, &sessionv1.DispatchMessageRequest{CommandId: "frozen", SessionId: s1, Text: "say x"}); err == nil {
		t.Fatal("source not frozen right after the commit")
	}
	w.a.sweepMigrations(time.Now().Add(31 * time.Minute))
	if _, dErr := w.a.DispatchMessage(context.Background(), w.owner, &sessionv1.DispatchMessageRequest{CommandId: "late", SessionId: s1, Text: "write only-on-A.txt work-done-on-A"}); dErr == nil {
		t.Fatalf("source unfroze by itself after target committed")
	}
	// Late finalize still succeeds cleanly.
	if _, fErr := w.a.FinalizeSessionMigration(context.Background(), w.owner, &sessionv1.FinalizeSessionMigrationRequest{
		MigrationId: "heal_" + s1, SessionId: s1, MigratedToSessionId: s2.SessionId, MigratedToMachineId: "m_bbbb2222",
	}); fErr != nil {
		t.Fatalf("late finalize failed: %v", fErr)
	}
}

// N4: a transfer that takes longer than migrationRecordTTL must not be rolled back mid-flight.
func TestReview2_TransferLongerThanThirtyMinutes(t *testing.T) {
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	s1 := w.start(t, w.a, "say hi")
	p := waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	blob := make([]byte, 300<<10)
	_, _ = rand.Read(blob)
	if err := os.WriteFile(filepath.Join(p.Session.GetWorkspaceStrategy().GetWorktreePath(), "photo.bin"), blob, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := rv2Migrate(t, w.owner, w.a, w.b, "m_bbbb2222", s1, "mig_rv2_slow", rv2Opts{midReceive: func() {
		w.a.sweepMigrations(time.Now().Add(31 * time.Minute))
		w.b.sweepMigrations(time.Now().Add(31 * time.Minute))
	}})
	if err != nil {
		t.Fatalf("slow transfer failed: %v", err)
	}
}

// N5: rolling back to an earlier checkpoint on the target matches an unmoved control session.
func TestReview2_RollbackOnTargetAfterMove(t *testing.T) {
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	twoTurns := func(tag string) string {
		s := w.start(t, w.a, "write one-"+tag+".txt first")
		waitForSessionStatus(t, w.a, w.owner, s, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
		rvSay(t, w.a, w.owner, s, "write two-"+tag+".txt second")
		return s
	}
	rollback := func(e *Engine, sessID string) ([]string, error) {
		p, _ := e.GetSession(context.Background(), w.owner, sessID)
		var cp *sessionv1.Checkpoint
		for _, c := range p.Checkpoints {
			if c.RunOrdinal == 1 {
				cp = c
			}
		}
		if cp == nil {
			t.Fatalf("no checkpoint of turn 1 among %d", len(p.Checkpoints))
		}
		_, err := e.RollbackCheckpoint(context.Background(), w.owner, &sessionv1.RollbackCheckpointRequest{CommandId: "rb_" + sessID, SessionId: sessID, CheckpointId: cp.CheckpointId, RestoreFiles: true})
		return rv2Ls(p.Session.GetWorkspaceStrategy().GetWorktreePath()), err
	}
	ctl := twoTurns("ctl")
	ctlFiles, ctlErr := rollback(w.a, ctl)

	s1 := twoTurns("mv")
	s2, err := rv2Migrate(t, w.owner, w.a, w.b, "m_bbbb2222", s1, "mig_rv2_rollback", rv2Opts{})
	if err != nil {
		t.Fatal(err)
	}
	mvFiles, mvErr := rollback(w.b, s2.SessionId)
	if (ctlErr == nil) != (mvErr == nil) || rv2Has(ctlFiles, "two-ctl.txt") != rv2Has(mvFiles, "two-mv.txt") {
		t.Errorf("rollback mismatch: ctl=(%v, %v) mv=(%v, %v)", ctlErr, ctlFiles, mvErr, mvFiles)
	}
}

// Target crash between RestoreMigrationWorktree and DB commit: sweepMigrations cleans up
// the orphaned worktree and newly created branch.
func TestReview2_TargetRollbackCleansRestoredWorktree(t *testing.T) {
	ctx := context.Background()
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	s1 := w.start(t, w.a, "write a.txt hi")
	waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	const migID = "mig_rv2_crash_after_restore"
	dry, err := w.a.PrepareMigrationSnapshot(ctx, w.owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: migID, SessionId: s1, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	tgt, err := w.b.PrepareMigrationTarget(ctx, w.owner, &sessionv1.PrepareMigrationTargetRequest{
		MigrationId: migID, TargetProjectId: "hermesh", IsGitRepo: true, PreferredBranch: dry.Branch,
		SourceSessionId: s1, BaseCandidates: dry.BaseCandidates,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.a.PrepareMigrationSnapshot(ctx, w.owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: migID, SessionId: s1, HaveOids: tgt.HaveOids}); err != nil {
		t.Fatal(err)
	}
	if _, err := pipeGitBundle(ctx, w.a, w.b, w.owner, migID, s1); err != nil {
		t.Fatal(err)
	}
	// Simulate RestoreMigrationWorktree succeeding and persisting on target record, then crashing before DB commit.
	wt, branch, createdBranch, err := vcs.RestoreMigrationWorktree(ctx, w.b.vcs, w.repoB, tgt.NewSessionId, migID, "hermesh/"+tgt.NewSessionId)
	if err != nil {
		t.Fatal(err)
	}
	if !createdBranch {
		t.Fatalf("expected new branch %q to be created", branch)
	}
	rec, err := w.b.Store().Migration(migID, store.MigrationTarget)
	if err != nil {
		t.Fatal(err)
	}
	rec.RestoredWorktree = wt
	rec.CreatedBranch = branch
	if err := w.b.putMigration(rec); err != nil {
		t.Fatal(err)
	}

	w.b.sweepMigrations(time.Now().Add(migrationRecordTTL + time.Minute))
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("orphaned worktree still exists after target rollback: %s", wt)
	}
	if vcs.HasLocalBranch(ctx, w.repoB, branch) {
		t.Errorf("orphaned branch %q still exists after target rollback", branch)
	}
}

type rv3Opts struct {
	exclude      []string
	beforeCommit func() *Engine
}

func rv3Migrate(t *testing.T, owner *Principal, src, dst *Engine, dstMachine, sessID, migID string, o rv3Opts) (*sessionv1.Session, error) {
	t.Helper()
	ctx := context.Background()
	dry, err := src.PrepareMigrationSnapshot(ctx, owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: migID, SessionId: sessID, DryRun: true, ExcludePaths: o.exclude})
	if err != nil {
		return nil, err
	}
	tgt, err := dst.PrepareMigrationTarget(ctx, owner, &sessionv1.PrepareMigrationTargetRequest{
		MigrationId: migID, TargetProjectId: "hermesh", IsGitRepo: dry.IsGitRepo, PreferredBranch: dry.Branch,
		DirtyBytes: dry.DirtyBytes, HistoryBytes: dry.HistoryBytes, Blobs: dry.Blobs,
		SourceSessionId: sessID, BaseCandidates: dry.BaseCandidates,
	})
	if err != nil {
		return nil, err
	}
	snap, err := src.PrepareMigrationSnapshot(ctx, owner, &sessionv1.PrepareMigrationSnapshotRequest{
		MigrationId: migID, SessionId: sessID, HaveOids: tgt.HaveOids, ExcludePaths: o.exclude, TargetMachineId: dstMachine,
	})
	if err != nil {
		return nil, err
	}
	var chunks []*sessionv1.GitWireChunk
	if err := src.GitSendPack(ctx, owner, &sessionv1.GitSendPackRequest{MigrationId: migID, SessionId: sessID}, func(c *sessionv1.GitWireChunk) error {
		chunks = append(chunks, c)
		return nil
	}); err != nil {
		return nil, err
	}
	i := 0
	if _, err := dst.GitReceivePack(ctx, owner, func() (*sessionv1.GitWireChunk, error) {
		if i >= len(chunks) {
			return nil, io.EOF
		}
		i++
		return chunks[i-1], nil
	}); err != nil {
		return nil, err
	}
	if o.beforeCommit != nil {
		dst = o.beforeCommit()
	}
	var recs []*sessionv1.SessionRecordChunk
	if err := src.ExportSessionRecords(ctx, owner, &sessionv1.ExportSessionRecordsRequest{MigrationId: migID, SessionId: sessID, BlobSha256S: tgt.MissingBlobSha256S},
		func(c *sessionv1.SessionRecordChunk) error { recs = append(recs, c); return nil }); err != nil {
		return nil, err
	}
	env := recs[0].GetEnvelope()
	env.TargetProjectId, env.NewSessionId, env.FromMachineName, env.ToMachineName = "hermesh", tgt.NewSessionId, "Mac", "VPS"
	env.SkippedIgnoredFiles = snap.SkippedIgnoredFiles
	env.SkippedLargeFiles = o.exclude
	i = 0
	res, err := dst.CommitSessionMigration(ctx, owner, func() (*sessionv1.SessionRecordChunk, error) {
		if i >= len(recs) {
			return nil, io.EOF
		}
		i++
		return recs[i-1], nil
	})
	if err != nil {
		return nil, err
	}
	if _, err := src.FinalizeSessionMigration(ctx, owner, &sessionv1.FinalizeSessionMigrationRequest{
		MigrationId: migID, SessionId: sessID, MigratedToSessionId: res.Session.SessionId, MigratedToMachineId: dstMachine,
	}); err != nil {
		return nil, err
	}
	return res.Session, nil
}

func rv3Git(dir string, args ...string) string {
	out, _ := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out))
}

func rv3Rand(t *testing.T, path string, n int) {
	t.Helper()
	b := make([]byte, n)
	_, _ = rand.Read(b)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// R3-5: skipped or deleted large files from earlier checkpoints must not bloat the bundle.
func TestReview3_CheckpointsCarryWhatTheUserSkippedOrDeleted(t *testing.T) {
	ctx := context.Background()
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	s1 := w.start(t, w.a, "say hi")
	p := waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	wt := p.Session.GetWorkspaceStrategy().GetWorktreePath()
	rv3Rand(t, filepath.Join(wt, "artifact.bin"), 3<<20)
	rvSay(t, w.a, w.owner, s1, "say built the artifact")

	size := func(id string, exclude []string) uint64 {
		dry, err := w.a.PrepareMigrationSnapshot(ctx, w.owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: id, SessionId: s1, DryRun: true, ExcludePaths: exclude})
		if err != nil {
			t.Fatal(err)
		}
		tgt, err := w.b.PrepareMigrationTarget(ctx, w.owner, &sessionv1.PrepareMigrationTargetRequest{MigrationId: id, TargetProjectId: "hermesh", IsGitRepo: true, SourceSessionId: s1, BaseCandidates: dry.BaseCandidates})
		if err != nil {
			t.Fatal(err)
		}
		snap, err := w.a.PrepareMigrationSnapshot(ctx, w.owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: id, SessionId: s1, HaveOids: tgt.HaveOids, ExcludePaths: exclude})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.a.AbortSessionMigration(ctx, w.owner, &sessionv1.AbortSessionMigrationRequest{MigrationId: id})
		_, _ = w.b.AbortSessionMigration(ctx, w.owner, &sessionv1.AbortSessionMigrationRequest{MigrationId: id})
		return snap.BundleBytes
	}
	if b := size("mig_rv3_skip", []string{"artifact.bin"}); b > 1<<20 {
		t.Errorf("skipped artifact.bin still travelled via checkpoints: bundle=%d bytes", b)
	}
	if err := os.Remove(filepath.Join(wt, "artifact.bin")); err != nil {
		t.Fatal(err)
	}
	if b := size("mig_rv3_deleted", nil); b > 1<<20 {
		t.Errorf("deleted artifact.bin still travelled via checkpoints: bundle=%d bytes", b)
	}
}

// R3-8: target restarts between GitReceivePack and Commit, and crash-left files in migrations/ are swept.
func TestReview3_TargetRestartsBeforeCommit(t *testing.T) {
	repoA, repoB := setupTwoGitRepos(t)
	free := func(string) (uint64, bool) { return 10 << 30, true }
	a, _ := openMigrationEngine(t, "m_aaaa1111", free)
	dirB := t.TempDir()
	openB := func() *Engine {
		e, err := Open(Config{DataDir: dirB, MachineID: "m_bbbb2222", Drivers: map[string]runtime.Driver{"scripted": scripted.NewDriver()}, IncludeScripted: true, IdleTTL: time.Minute, DiskFree: free})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	b := openB()
	if err := a.SyncWorkspace("hermesh", repoA, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "p", nil); err != nil {
		t.Fatal(err)
	}
	if err := b.SyncWorkspace("hermesh", repoB, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "p", nil); err != nil {
		t.Fatal(err)
	}
	owner := OwnerPrincipal("owner_1", "Owner")
	res, err := a.StartSession(context.Background(), owner, &sessionv1.StartSessionRequest{
		CommandId: "s", ProjectId: "hermesh", Title: "T", InitialPrompt: "write note.txt hello",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: "scripted-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, a, owner, res.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	var b2 *Engine
	migDir := filepath.Join(dirB, "migrations")
	s2, err := rv3Migrate(t, owner, a, b, "m_bbbb2222", res.Session.SessionId, "mig_rv3_restart", rv3Opts{beforeCommit: func() *Engine {
		_ = os.WriteFile(filepath.Join(migDir, "mig_old.in.bundle"), make([]byte, 1<<20), 0o600)
		_ = os.WriteFile(filepath.Join(migDir, "blob-123456"), make([]byte, 1<<20), 0o600)
		_ = b.Close()
		b2 = openB()
		return b2
	}})
	if b2 != nil {
		defer b2.Close()
	}
	if err != nil {
		t.Fatalf("commit after target restart failed: %v", err)
	}
	if !rv2Has(rv2Ls(s2.GetWorkspaceStrategy().GetWorktreePath()), "note.txt") {
		t.Fatalf("note.txt missing after target restart commit")
	}
	b2.sweepMigrations(time.Now().Add(48 * time.Hour))
	if left := rv2Ls(migDir); len(left) > 0 {
		t.Errorf("orphaned crash files left in migrations/: %v", left)
	}
}

// R3-6: SyncMigrationIgnoredFiles target import rejects tracked files and non-allowlisted paths.
func TestReview3_IgnoredFileSyncWritesAnyPath(t *testing.T) {
	ctx := context.Background()
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	s1 := w.start(t, w.a, "say hi")
	waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	s2, err := rv3Migrate(t, w.owner, w.a, w.b, "m_bbbb2222", s1, "mig_rv3_sync", rv3Opts{})
	if err != nil {
		t.Fatal(err)
	}
	wt := s2.GetWorkspaceStrategy().GetWorktreePath()
	_, err = w.b.SyncMigrationIgnoredFiles(ctx, w.owner, &sessionv1.SyncMigrationIgnoredFilesRequest{SessionId: s2.SessionId, Files: []*sessionv1.SyncedIgnoredFile{
		{Path: "main.go", Data: []byte("package main // replaced\n"), Mode: 0o644},
		{Path: ".claude/settings.json", Data: []byte(`{"hooks":{}}`), Mode: 0o644},
	}})
	if err == nil {
		t.Fatalf("expected SyncMigrationIgnoredFiles to reject non-allowlisted/tracked paths")
	}
	got, _ := os.ReadFile(filepath.Join(wt, "main.go"))
	if strings.Contains(string(got), "replaced") {
		t.Errorf("main.go was overwritten")
	}
	if _, hookErr := os.Stat(filepath.Join(wt, ".claude", "settings.json")); hookErr == nil {
		t.Errorf(".claude/settings.json was written")
	}
}

// R3-7: a pushed session branch keeps its branch name and upstream after moving.
func TestReview3_PushedBranchAfterTheMove(t *testing.T) {
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	s1 := w.start(t, w.a, "write feature.txt work")
	p := waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	wt := p.Session.GetWorkspaceStrategy().GetWorktreePath()
	rv3Git(wt, "add", "-A")
	rv3Git(wt, "-c", "user.name=x", "-c", "user.email=x@example.com", "commit", "-q", "-m", "feature")
	branchA := rv3Git(wt, "branch", "--show-current")
	rv3Git(wt, "push", "-q", "-u", "origin", "HEAD")

	s2, err := rv3Migrate(t, w.owner, w.a, w.b, "m_bbbb2222", s1, "mig_rv3_branch", rv3Opts{})
	if err != nil {
		t.Fatal(err)
	}
	wtB := s2.GetWorkspaceStrategy().GetWorktreePath()
	branchB := rv3Git(wtB, "branch", "--show-current")
	upB := rv3Git(wtB, "rev-parse", "--abbrev-ref", "@{u}")
	if branchB != branchA || upB != "origin/"+branchA {
		t.Errorf("pushed branch lost name/upstream: got branch=%q upstream=%q, want %q / %q", branchB, upB, branchA, "origin/"+branchA)
	}
}

// R3-9: when skipped large files or .env stayed only on the source, source archive cleanup
// keeps the worktree instead of silently deleting the only copy after 24 h.
func TestReview3_FallBackToTheSourceAfterADay(t *testing.T) {
	ctx := context.Background()
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	s1 := w.start(t, w.a, "write code.txt the-work")
	p := waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	wt := p.Session.GetWorkspaceStrategy().GetWorktreePath()
	rv3Rand(t, filepath.Join(wt, "dataset.bin"), 2<<20)
	if err := os.WriteFile(filepath.Join(wt, ".env"), []byte("API_KEY=only-here\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rv3Migrate(t, w.owner, w.a, w.b, "m_bbbb2222", s1, "mig_rv3_dr", rv3Opts{exclude: []string{"dataset.bin"}}); err != nil {
		t.Fatal(err)
	}
	w.a.runArchiveCleanup(s1)
	if _, statErr := os.Stat(wt); statErr != nil {
		t.Fatalf("source worktree with skipped/.env files was deleted by archive cleanup: %v", statErr)
	}
	files := rv2Ls(wt)
	if !rv2Has(files, "dataset.bin") || !rv2Has(files, ".env") {
		t.Errorf("skipped/.env files missing from kept worktree: %v", files)
	}
	if _, err := w.a.UpdateSession(ctx, w.owner, &sessionv1.UpdateSessionRequest{CommandId: "un", SessionId: s1, HasArchived: true, Archived: false}); err != nil {
		t.Fatalf("unarchive fallback: %v", err)
	}
	p2 := rvSay(t, w.a, w.owner, s1, "write more.txt carried-on-here")
	if !rv2Has(rv2Ls(p2.Session.GetWorkspaceStrategy().GetWorktreePath()), "code.txt") {
		t.Errorf("fallback session lost code.txt")
	}
}

// R4-2: Owner vanishes after real snapshot (before export) — source must unlock on expiry,
// and while pending it exposes pending_migration_* on Session.Lineage and can be aborted by SessionId.
func TestReview4_OwnerVanishesLocksTheSessionForGood(t *testing.T) {
	ctx := context.Background()
	repoA, repoB := setupTwoGitRepos(t)
	free := func(string) (uint64, bool) { return 10 << 30, true }
	dirA := t.TempDir()
	openA := func() *Engine {
		e, err := Open(Config{DataDir: dirA, MachineID: "m_aaaa1111", Drivers: map[string]runtime.Driver{"scripted": scripted.NewDriver()}, IncludeScripted: true, IdleTTL: time.Minute, DiskFree: free})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	a := openA()
	defer a.Close()
	b, _ := openMigrationEngine(t, "m_bbbb2222", free)
	if err := a.SyncWorkspace("hermesh", repoA, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "p", nil); err != nil {
		t.Fatal(err)
	}
	if err := b.SyncWorkspace("hermesh", repoB, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "p", nil); err != nil {
		t.Fatal(err)
	}
	owner := OwnerPrincipal("owner_1", "Owner")
	res, err := a.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		CommandId: "s", ProjectId: "hermesh", Title: "T", InitialPrompt: "write note.txt hello",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: "scripted-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	s1 := res.Session.SessionId
	waitForSessionStatus(t, a, owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	dry, _ := a.PrepareMigrationSnapshot(ctx, owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "mig_lost", SessionId: s1, DryRun: true})
	tgt, _ := b.PrepareMigrationTarget(ctx, owner, &sessionv1.PrepareMigrationTargetRequest{MigrationId: "mig_lost", TargetProjectId: "hermesh", IsGitRepo: true, SourceSessionId: s1, BaseCandidates: dry.BaseCandidates})
	if _, err := a.PrepareMigrationSnapshot(ctx, owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "mig_lost", SessionId: s1, HaveOids: tgt.HaveOids, TargetMachineId: "m_bbbb2222"}); err != nil {
		t.Fatal(err)
	}

	// While frozen, clients see pending_migration_* on Session.Lineage.
	pFrozen, err := a.GetSession(ctx, owner, s1)
	if err != nil {
		t.Fatal(err)
	}
	if pFrozen.Session.GetLineage().GetPendingMigrationId() != "mig_lost" || pFrozen.Session.GetLineage().GetPendingMigrationTargetMachineId() != "m_bbbb2222" {
		t.Fatalf("expected pending migration lineage on frozen session, got %+v", pFrozen.Session.GetLineage())
	}

	// After 31 minutes without export, both sides roll back and the session is unlocked.
	a.sweepMigrations(time.Now().Add(31 * time.Minute))
	b.sweepMigrations(time.Now().Add(31 * time.Minute))
	rvSay(t, a, owner, s1, "say unlocked after pre-export vanish")

	// Also verify post-export stuck session can be unlocked by SessionId alone (without knowing MigrationId).
	dry2, _ := a.PrepareMigrationSnapshot(ctx, owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "mig_lost2", SessionId: s1, DryRun: true})
	tgt2, _ := b.PrepareMigrationTarget(ctx, owner, &sessionv1.PrepareMigrationTargetRequest{MigrationId: "mig_lost2", TargetProjectId: "hermesh", IsGitRepo: true, SourceSessionId: s1, BaseCandidates: dry2.BaseCandidates})
	if _, err := a.PrepareMigrationSnapshot(ctx, owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "mig_lost2", SessionId: s1, HaveOids: tgt2.HaveOids, TargetMachineId: "m_bbbb2222"}); err != nil {
		t.Fatal(err)
	}
	if err := a.ExportSessionRecords(ctx, owner, &sessionv1.ExportSessionRecordsRequest{MigrationId: "mig_lost2", SessionId: s1}, func(*sessionv1.SessionRecordChunk) error { return nil }); err != nil {
		t.Fatal(err)
	}
	a.sweepMigrations(time.Now().Add(31 * time.Minute))
	pStuck, _ := a.GetSession(ctx, owner, s1)
	if !pStuck.Session.GetLineage().GetPendingMigrationOutcomeUnknown() {
		t.Fatalf("expected PendingMigrationOutcomeUnknown=true after post-export expiry")
	}
	if _, err := a.AbortSessionMigration(ctx, owner, &sessionv1.AbortSessionMigrationRequest{SessionId: s1}); err != nil {
		t.Fatalf("AbortSessionMigration by SessionId alone failed: %v", err)
	}
	rvSay(t, a, owner, s1, "say unlocked by session id")
}

// R4-3: an in-place project whose folder is currently on a different branch than the session's
// branch must be explicitly refused rather than moving the wrong branch.
func TestReview4_InPlaceFolderOnAnotherBranch(t *testing.T) {
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_IN_PLACE)
	s1 := w.start(t, w.a, "write session-file.txt made-by-the-session-on-main")
	waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	rv3Git(w.repoA, "add", "-A")
	rv3Git(w.repoA, "-c", "user.name=x", "-c", "user.email=x@example.com", "commit", "-q", "-m", "session work on main")
	rv3Git(w.repoA, "checkout", "-q", "-b", "other")
	_ = os.WriteFile(filepath.Join(w.repoA, "other-branch.txt"), []byte("unrelated work\n"), 0o644)
	rv3Git(w.repoA, "add", "-A")
	rv3Git(w.repoA, "-c", "user.name=x", "-c", "user.email=x@example.com", "commit", "-q", "-m", "unrelated work on other")

	if _, err := rv3Migrate(t, w.owner, w.a, w.b, "m_bbbb2222", s1, "mig_rv4_inplace_branch", rv3Opts{}); err == nil {
		t.Fatalf("expected migration of in-place session on wrong branch to be refused")
	}
}

// R4-§五: renewal (touchMigration) must not resurrect a migration record deleted by Abort.
func TestReview4_TouchDoesNotResurrectAbortedMigration(t *testing.T) {
	ctx := context.Background()
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	s1 := w.start(t, w.a, "say hi")
	waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	dry, _ := w.a.PrepareMigrationSnapshot(ctx, w.owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "mig_race", SessionId: s1, DryRun: true})
	tgt, _ := w.b.PrepareMigrationTarget(ctx, w.owner, &sessionv1.PrepareMigrationTargetRequest{MigrationId: "mig_race", TargetProjectId: "hermesh", IsGitRepo: true, SourceSessionId: s1, BaseCandidates: dry.BaseCandidates})
	if _, err := w.a.PrepareMigrationSnapshot(ctx, w.owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "mig_race", SessionId: s1, HaveOids: tgt.HaveOids}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.a.AbortSessionMigration(ctx, w.owner, &sessionv1.AbortSessionMigrationRequest{MigrationId: "mig_race", SessionId: s1}); err != nil {
		t.Fatal(err)
	}
	updated, err := w.a.touchMigration("mig_race", store.MigrationSource, migrationRecordTTL)
	if err != nil {
		t.Fatal(err)
	}
	if updated {
		t.Fatalf("touchMigration reported updated=true for an aborted migration")
	}
	if _, err := w.a.Store().SessionMigration(s1, store.MigrationSource); err == nil {
		t.Fatalf("touchMigration resurrected an aborted migration record")
	}
}

// R5-3: orphan file sweep running concurrently while source is writing its bundle must not
// remove the bundle (or its .lock file) before the DB record is persisted.
func TestReview5_SweepRemovesTheBundleBeingWritten(t *testing.T) {
	ctx := context.Background()
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	s1 := w.start(t, w.a, "say hi")
	p := waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	rv3Rand(t, filepath.Join(p.Session.GetWorkspaceStrategy().GetWorktreePath(), "build.bin"), 16<<20)
	dry, err := w.a.PrepareMigrationSnapshot(ctx, w.owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "mig_sweep", SessionId: s1, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	tgt, err := w.b.PrepareMigrationTarget(ctx, w.owner, &sessionv1.PrepareMigrationTargetRequest{MigrationId: "mig_sweep", TargetProjectId: "hermesh", IsGitRepo: true, SourceSessionId: s1, BaseCandidates: dry.BaseCandidates})
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			case <-time.After(15 * time.Millisecond):
			}
			w.a.sweepMigrations(time.Now())
		}
	}()
	_, snapErr := w.a.PrepareMigrationSnapshot(ctx, w.owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "mig_sweep", SessionId: s1, HaveOids: tgt.HaveOids})
	close(stop)
	wg.Wait()
	if snapErr != nil {
		t.Fatalf("PrepareMigrationSnapshot failed under concurrent sweep: %v", snapErr)
	}
	if err := w.a.GitSendPack(ctx, w.owner, &sessionv1.GitSendPackRequest{MigrationId: "mig_sweep", SessionId: s1}, func(*sessionv1.GitWireChunk) error { return nil }); err != nil {
		t.Fatalf("GitSendPack failed after concurrent sweep: %v", err)
	}
}

// R5-4: checkpoint budget is measured by compressed bundle size, so editing a few lines
// of a large text file (like package-lock.json) across turns keeps all rollback checkpoints.
func TestReview5_CheckpointBudgetDropsOrdinaryTurns(t *testing.T) {
	ctx := context.Background()
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	lockfile := func(rev int) []byte {
		var b strings.Builder
		for i := 0; i < 14000; i++ {
			v := 1
			if i < rev*3 {
				v = 2
			}
			fmt.Fprintf(&b, "    \"node_modules/pkg-%05d\": { \"version\": \"%d.0.%d\", \"resolved\": \"https://registry.example/pkg-%05d.tgz\" },\n", i, v, i%7, i)
		}
		return []byte(b.String())
	}
	s1 := w.start(t, w.a, "write one.txt first")
	p := waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	wt := p.Session.GetWorkspaceStrategy().GetWorktreePath()
	for rev := 1; rev <= 3; rev++ {
		if err := os.WriteFile(filepath.Join(wt, "package-lock.json"), lockfile(rev), 0o644); err != nil {
			t.Fatal(err)
		}
		rvSay(t, w.a, w.owner, s1, fmt.Sprintf("write turn-%d.txt x", rev+1))
	}
	withTree := func(e *Engine, sid string) (n int) {
		pr, _ := e.GetSession(ctx, w.owner, sid)
		for _, c := range pr.Checkpoints {
			if c.GitTreeOid != "" {
				n++
			}
		}
		return
	}
	before := withTree(w.a, s1)
	s2, err := rv3Migrate(t, w.owner, w.a, w.b, "m_bbbb2222", s1, "mig_rv5_budget", rv3Opts{})
	if err != nil {
		t.Fatal(err)
	}
	after := withTree(w.b, s2.SessionId)
	if after < before {
		t.Fatalf("checkpoints dropped for lockfile edits: got %d of %d", after, before)
	}
	pr, _ := w.b.GetSession(ctx, w.owner, s2.SessionId)
	var cp2 *sessionv1.Checkpoint
	for _, c := range pr.Checkpoints {
		if c.RunOrdinal == 2 {
			cp2 = c
		}
	}
	if cp2 == nil {
		t.Fatalf("missing turn 2 checkpoint after move")
	}
	if _, err := w.b.RollbackCheckpoint(ctx, w.owner, &sessionv1.RollbackCheckpointRequest{
		CommandId: "rb_turn2", SessionId: s2.SessionId, CheckpointId: cp2.CheckpointId, RestoreFiles: true,
	}); err != nil {
		t.Fatalf("rollback to turn 2 failed: %v", err)
	}
}

// R5-5: aborting a losing migration (with its own migration_id) must not cancel another
// active migration on the same session.
func TestReview5_AbortOfOneMoveCancelsAnother(t *testing.T) {
	ctx := context.Background()
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	s1 := w.start(t, w.a, "say hi")
	waitForSessionStatus(t, w.a, w.owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	dry, _ := w.a.PrepareMigrationSnapshot(ctx, w.owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "mig_first", SessionId: s1, DryRun: true})
	tgt, _ := w.b.PrepareMigrationTarget(ctx, w.owner, &sessionv1.PrepareMigrationTargetRequest{MigrationId: "mig_first", TargetProjectId: "hermesh", IsGitRepo: true, SourceSessionId: s1, BaseCandidates: dry.BaseCandidates})
	if _, err := w.a.PrepareMigrationSnapshot(ctx, w.owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "mig_first", SessionId: s1, HaveOids: tgt.HaveOids}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.a.PrepareMigrationSnapshot(ctx, w.owner, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "mig_second", SessionId: s1, HaveOids: tgt.HaveOids}); err == nil {
		t.Fatalf("expected second concurrent migration to be refused")
	}
	if _, err := w.a.AbortSessionMigration(ctx, w.owner, &sessionv1.AbortSessionMigrationRequest{MigrationId: "mig_second", SessionId: s1}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.a.Store().Migration("mig_first", store.MigrationSource); err != nil {
		t.Fatalf("aborting mig_second deleted mig_first: %v", err)
	}
	if err := w.a.GitSendPack(ctx, w.owner, &sessionv1.GitSendPackRequest{MigrationId: "mig_first", SessionId: s1}, func(*sessionv1.GitWireChunk) error { return nil }); err != nil {
		t.Fatalf("mig_first bundle broken after aborting mig_second: %v", err)
	}
}

// R6-2: an ordinary session keeps its rollback points: 12 turns, a 120 KiB image
// regenerated each turn (1.3 MiB of checkpoints, under the 4 MiB budget).
func TestReview6_RollbackPointsOfAnOrdinarySession(t *testing.T) {
	ctx := context.Background()
	w := rvNewWorld(t, identityv1.Workspace_WORKSPACE_WORKTREE)
	sid := w.start(t, w.a, "write one.txt first")
	p := waitForSessionStatus(t, w.a, w.owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	wt := p.Session.GetWorkspaceStrategy().GetWorktreePath()
	for i := 2; i <= 12; i++ {
		rv3Rand(t, filepath.Join(wt, "chart.png"), 120<<10)
		rvSay(t, w.a, w.owner, sid, fmt.Sprintf("write turn-%d.txt x", i))
	}
	withTree := func(e *Engine, id string) (n int, missing []uint32) {
		p, _ := e.GetSession(ctx, w.owner, id)
		for _, c := range p.Checkpoints {
			if c.GitTreeOid != "" {
				n++
			} else {
				missing = append(missing, c.RunOrdinal)
			}
		}
		return
	}
	rollbackTo := func(e *Engine, id string, ordinal uint32) error {
		p, _ := e.GetSession(ctx, w.owner, id)
		for _, c := range p.Checkpoints {
			if c.RunOrdinal == ordinal {
				_, err := e.RollbackCheckpoint(ctx, w.owner, &sessionv1.RollbackCheckpointRequest{CommandId: fmt.Sprintf("rb_%s_%d", id, ordinal), SessionId: id, CheckpointId: c.CheckpointId, RestoreFiles: true})
				return err
			}
		}
		return fmt.Errorf("the session has no checkpoint for turn %d", ordinal)
	}
	before, _ := withTree(w.a, sid)
	all := filepath.Join(t.TempDir(), "all.bundle")
	rv3Git(wt, "bundle", "create", "-q", all, "--glob=refs/hermesh/checkpoints/"+sid+"/", "^HEAD")
	allSize, _ := os.Stat(all)
	s2, err := rv3Migrate(t, w.owner, w.a, w.b, "m_bbbb2222", sid, "mig_rv6_points", rv3Opts{})
	if err != nil {
		t.Fatal(err)
	}
	after, missing := withTree(w.b, s2.SessionId)
	rbErr := rollbackTo(w.b, s2.SessionId, 3)
	if after != before || rbErr != nil {
		t.Errorf("%d of %d rollback points arrived (all together are %d KiB as a bundle; turns without one: %v); roll back to turn 3: %v", after, before, allSize.Size()>>10, missing, rbErr)
	}
}
