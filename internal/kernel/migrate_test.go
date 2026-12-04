package kernel

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
)

func setupTwoGitRepos(t *testing.T) (srcRepo, dstRepo string) {
	t.Helper()
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	srcRepo = filepath.Join(root, "src")
	dstRepo = filepath.Join(root, "dst")
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
		}
	}
	if err := os.MkdirAll(origin, 0o755); err != nil {
		t.Fatal(err)
	}
	run(origin, "init", "--bare", "-b", "main", "-q")
	run(root, "clone", "-q", origin, srcRepo)
	run(srcRepo, "checkout", "-B", "main")
	run(srcRepo, "config", "user.name", "Test")
	run(srcRepo, "config", "user.email", "test@hermesh.local")
	_ = os.WriteFile(filepath.Join(srcRepo, ".gitignore"), []byte(".env\n"), 0o644)
	_ = os.WriteFile(filepath.Join(srcRepo, "main.go"), []byte("package main\n"), 0o644)
	run(srcRepo, "add", ".")
	run(srcRepo, "commit", "-q", "-m", "initial")
	run(srcRepo, "push", "-q", "-u", "origin", "HEAD:main")
	run(root, "clone", "-q", origin, dstRepo)
	run(dstRepo, "config", "user.name", "Test")
	run(dstRepo, "config", "user.email", "test@hermesh.local")
	return srcRepo, dstRepo
}

func openMigrationEngine(t *testing.T, machineID string, diskFree func(string) (uint64, bool)) (*Engine, *scripted.Driver) {
	t.Helper()
	drv := scripted.NewDriver()
	eng, err := Open(Config{
		DataDir:         t.TempDir(),
		MachineID:       machineID,
		Drivers:         map[string]runtime.Driver{"scripted": drv},
		IncludeScripted: true,
		IdleTTL:         time.Minute,
		DiskFree:        diskFree,
	})
	if err != nil {
		t.Fatalf("Open(%s): %v", machineID, err)
	}
	t.Cleanup(func() { eng.Close() })
	return eng, drv
}

func TestKernelGitMigrationEndToEndAndHandoff(t *testing.T) {
	ctx := context.Background()
	srcRepo, dstRepo := setupTwoGitRepos(t)

	hugeFree := func(string) (uint64, bool) { return 10 << 30, true }
	srcEng, _ := openMigrationEngine(t, "m_src11111", hugeFree)
	dstEng, _ := openMigrationEngine(t, "m_dst22222", hugeFree)

	if err := srcEng.SyncWorkspace("hermesh", srcRepo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "src", nil); err != nil {
		t.Fatal(err)
	}
	if err := dstEng.SyncWorkspace("hermesh", dstRepo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "dst", nil); err != nil {
		t.Fatal(err)
	}

	owner := OwnerPrincipal("owner_1", "Owner")

	// Start a session on srcEng with an attachment blob and complete 1 turn.
	att, err := srcEng.Store().PutBlob("note.txt", "text/plain", []byte("important spec"))
	if err != nil {
		t.Fatal(err)
	}
	started, err := srcEng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		CommandId:     "cmd_start_1",
		ProjectId:     "hermesh",
		Title:         "Migrate Me",
		InitialPrompt: "Implement feature X",
		Attachments:   []*sessionv1.AttachmentRef{att},
		ModelSelection: &sessionv1.ModelSelection{
			InstanceId: "scripted",
			Model:      "scripted-1",
		},
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	srcSessID := started.Session.SessionId
	proj := waitForSessionStatus(t, srcEng, owner, srcSessID, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	wtSrc := proj.Session.GetWorkspaceStrategy().GetWorktreePath()
	if wtSrc == "" {
		t.Fatalf("expected worktree path on source session")
	}

	// Create unpushed commit, staged file, unstaged edit, untracked file, excluded large file, and ignored .env.
	runGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimRight(string(out), "\r\n")
	}
	runGit(wtSrc, "config", "user.name", "Test")
	runGit(wtSrc, "config", "user.email", "test@hermesh.local")
	_ = os.WriteFile(filepath.Join(wtSrc, "main.go"), []byte("package main\n// committed\n"), 0o644)
	runGit(wtSrc, "commit", "-q", "-am", "local unpushed commit")

	_ = os.WriteFile(filepath.Join(wtSrc, "staged.go"), []byte("package main\nvar S = 1\n"), 0o644)
	runGit(wtSrc, "add", "staged.go")
	_ = os.WriteFile(filepath.Join(wtSrc, "main.go"), []byte("package main\n// committed\n// unstaged edit\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wtSrc, "new.txt"), []byte("hello untracked\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wtSrc, "big.bin"), make([]byte, 2<<20), 0o644)
	_ = os.WriteFile(filepath.Join(wtSrc, ".env"), []byte("SECRET_TOKEN=xyz\n"), 0o600)

	migID := "mig_e2e_001"

	// Stage 0: Dry-run scan on source.
	drySnap, err := srcEng.PrepareMigrationSnapshot(ctx, owner, &sessionv1.PrepareMigrationSnapshotRequest{
		MigrationId: migID,
		SessionId:   srcSessID,
		DryRun:      true,
	})
	if err != nil {
		t.Fatalf("PrepareMigrationSnapshot(dry_run): %v", err)
	}
	if !drySnap.IsGitRepo || len(drySnap.SkippedIgnoredFiles) != 1 || drySnap.SkippedIgnoredFiles[0] != ".env" {
		t.Fatalf("unexpected drySnap: isGit=%v skipped=%v", drySnap.IsGitRepo, drySnap.SkippedIgnoredFiles)
	}
	if len(drySnap.LargeFiles) == 0 || drySnap.LargeFiles[0].Path != "big.bin" {
		t.Fatalf("expected big.bin in large_files, got %v", drySnap.LargeFiles)
	}

	// Stage 1: Snapshot excluding big.bin + PrepareMigrationTarget.
	snap, err := srcEng.PrepareMigrationSnapshot(ctx, owner, &sessionv1.PrepareMigrationSnapshotRequest{
		MigrationId:  migID,
		SessionId:    srcSessID,
		ExcludePaths: []string{"big.bin"},
		DryRun:       false,
	})
	if err != nil {
		t.Fatalf("PrepareMigrationSnapshot: %v", err)
	}
	if snap.SnapshotRef == "" {
		t.Fatalf("expected non-empty snapshot_ref")
	}

	tgt, err := dstEng.PrepareMigrationTarget(ctx, owner, &sessionv1.PrepareMigrationTargetRequest{
		MigrationId:     migID,
		TargetProjectId: "hermesh",
		IsGitRepo:       true,
		PreferredBranch: snap.Branch,
		DirtyBytes:      snap.DirtyBytes,
		HistoryBytes:    snap.HistoryBytes,
		Blobs:           snap.Blobs,
	})
	if err != nil {
		t.Fatalf("PrepareMigrationTarget: %v", err)
	}
	if tgt.NewSessionId == "" || len(tgt.GitInfoRefs) == 0 || len(tgt.MissingBlobSha256S) != 1 {
		t.Fatalf("unexpected target prep: newID=%q infoRefs=%d missingBlobs=%v", tgt.NewSessionId, len(tgt.GitInfoRefs), tgt.MissingBlobSha256S)
	}

	// Stream GitSendPack -> GitReceivePack in memory.
	refspecs := []string{"+" + snap.SnapshotRef + ":" + snap.SnapshotRef}
	for _, cpRef := range snap.CheckpointRefs {
		parts := strings.Split(cpRef, "/")
		cpID := parts[len(parts)-1]
		refspecs = append(refspecs, "+"+cpRef+":refs/hermesh/checkpoints/"+tgt.NewSessionId+"/"+cpID)
	}
	var gitChunks []*sessionv1.GitWireChunk
	if err := srcEng.GitSendPack(ctx, owner, &sessionv1.GitSendPackRequest{
		MigrationId:    migID,
		SessionId:      srcSessID,
		TargetInfoRefs: tgt.GitInfoRefs,
		Refspecs:       refspecs,
	}, func(c *sessionv1.GitWireChunk) error {
		gitChunks = append(gitChunks, c)
		return nil
	}); err != nil {
		t.Fatalf("GitSendPack: %v", err)
	}
	if len(gitChunks) == 0 {
		t.Fatalf("expected git pack chunks")
	}
	gitChunks[0].TargetProjectId = "hermesh"
	gIdx := 0
	recvRes, err := dstEng.GitReceivePack(ctx, owner, func() (*sessionv1.GitWireChunk, error) {
		if gIdx >= len(gitChunks) {
			return nil, io.EOF
		}
		c := gitChunks[gIdx]
		gIdx++
		return c, nil
	})
	if err != nil {
		t.Fatalf("GitReceivePack: %v", err)
	}
	if recvRes.BytesReceived == 0 {
		t.Fatalf("expected bytes received > 0")
	}

	// Stage 2: ExportSessionRecords -> CommitSessionMigration.
	var recChunks []*sessionv1.SessionRecordChunk
	if err := srcEng.ExportSessionRecords(ctx, owner, &sessionv1.ExportSessionRecordsRequest{
		MigrationId: migID,
		SessionId:   srcSessID,
		BlobSha256S: tgt.MissingBlobSha256S,
	}, func(c *sessionv1.SessionRecordChunk) error {
		recChunks = append(recChunks, c)
		return nil
	}); err != nil {
		t.Fatalf("ExportSessionRecords: %v", err)
	}
	// Enrich envelope with target metadata (as Owner does).
	env := recChunks[0].GetEnvelope()
	env.TargetProjectId = "hermesh"
	env.NewSessionId = tgt.NewSessionId
	env.FromMachineName = "Source Mac"
	env.ToMachineName = "Target VPS"
	env.SkippedIgnoredFiles = snap.SkippedIgnoredFiles
	env.SkippedLargeFiles = []string{"big.bin"}

	rIdx := 0
	commitRes, err := dstEng.CommitSessionMigration(ctx, owner, func() (*sessionv1.SessionRecordChunk, error) {
		if rIdx >= len(recChunks) {
			return nil, io.EOF
		}
		c := recChunks[rIdx]
		rIdx++
		return c, nil
	})
	if err != nil {
		t.Fatalf("CommitSessionMigration: %v", err)
	}
	dstSessID := commitRes.Session.SessionId
	if dstSessID != tgt.NewSessionId {
		t.Fatalf("dstSessID=%q want %q", dstSessID, tgt.NewSessionId)
	}
	if commitRes.Session.GetLineage().GetMigratedFromSessionId() != srcSessID {
		t.Fatalf("missing lineage migrated_from_session_id")
	}

	// Idempotent retry of CommitSessionMigration returns exact cached response!
	rIdx = 0
	commitRetry, err := dstEng.CommitSessionMigration(ctx, owner, func() (*sessionv1.SessionRecordChunk, error) {
		if rIdx >= len(recChunks) {
			return nil, io.EOF
		}
		c := recChunks[rIdx]
		rIdx++
		return c, nil
	})
	if err != nil || commitRetry.Session.SessionId != dstSessID {
		t.Fatalf("idempotent commit retry failed: %v %v", commitRetry, err)
	}

	// Verify restored worktree files & git status!
	wtDst := commitRes.Session.GetWorkspaceStrategy().GetWorktreePath()
	statusDst := runGit(wtDst, "status", "--porcelain=v1")
	for _, want := range []string{"A  staged.go", " M main.go", "?? new.txt"} {
		if !strings.Contains(statusDst, want) {
			t.Fatalf("dst status missing %q:\n%s", want, statusDst)
		}
	}
	if _, err := os.Stat(filepath.Join(wtDst, "big.bin")); !os.IsNotExist(err) {
		t.Fatalf("excluded big.bin should not exist in target worktree")
	}
	if _, err := os.Stat(filepath.Join(wtDst, ".env")); !os.IsNotExist(err) {
		t.Fatalf("ignored .env should not be synced automatically")
	}

	// Verify blob was transferred.
	blobBytes, _, _, err := dstEng.Store().GetBlob(att.BlobSha256)
	if err != nil || string(blobBytes) != "important spec" {
		t.Fatalf("target blob missing or corrupted: %q (%v)", string(blobBytes), err)
	}

	// Stage 3: FinalizeSessionMigration on source.
	if _, err := srcEng.FinalizeSessionMigration(ctx, owner, &sessionv1.FinalizeSessionMigrationRequest{
		MigrationId:         migID,
		SessionId:           srcSessID,
		MigratedToSessionId: dstSessID,
		MigratedToMachineId: "m_dst22222",
	}); err != nil {
		t.Fatalf("FinalizeSessionMigration: %v", err)
	}

	// Source session must disappear from ListSessions and reject writes.
	listed, err := srcEng.ListSessions(ctx, owner, &sessionv1.ListSessionsRequest{IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range listed.Sessions {
		if s.SessionId == srcSessID {
			t.Fatalf("migrated source session should not appear in ListSessions")
		}
	}
	if _, err := srcEng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd_after_migrate",
		SessionId: srcSessID,
		Text:      "hello?",
	}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("expected FailedPrecondition dispatching to migrated session, got %v", err)
	}

	// On-demand .env sync: export from source -> import into target.
	expEnv, err := srcEng.SyncMigrationIgnoredFiles(ctx, owner, &sessionv1.SyncMigrationIgnoredFilesRequest{
		FromSessionId: srcSessID,
		Paths:         []string{".env"},
	})
	if err != nil || len(expEnv.Files) != 1 {
		t.Fatalf("export ignored files: %v (%v)", expEnv, err)
	}
	impEnv, err := dstEng.SyncMigrationIgnoredFiles(ctx, owner, &sessionv1.SyncMigrationIgnoredFilesRequest{
		SessionId: dstSessID,
		Files:     expEnv.Files,
	})
	if err != nil || impEnv.SyncedCount != 1 {
		t.Fatalf("import ignored files: %v (%v)", impEnv, err)
	}
	gotEnv, err := os.ReadFile(filepath.Join(wtDst, ".env"))
	if err != nil || string(gotEnv) != "SECRET_TOKEN=xyz\n" {
		t.Fatalf("synced .env mismatch: %q (%v)", string(gotEnv), err)
	}

	// Dispatch a follow-up turn on target using `echo-prompt` and verify context handoff includes <environment_handoff>!
	if _, err := dstEng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd_continue_1",
		SessionId: dstSessID,
		Text:      "echo-prompt",
	}); err != nil {
		t.Fatalf("DispatchMessage on target: %v", err)
	}
	dstProj := waitForSessionStatus(t, dstEng, owner, dstSessID, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	var lastAssistant string
	for _, it := range dstProj.Items {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE {
			lastAssistant = it.Text
		}
	}
	if !strings.Contains(lastAssistant, "<environment_handoff>") || !strings.Contains(lastAssistant, "Target VPS") {
		t.Fatalf("expected <environment_handoff> in target continuation prompt, got:\n%s", lastAssistant)
	}
}

func TestKernelMigrationAuthAndGuards(t *testing.T) {
	ctx := context.Background()
	srcRepo, _ := setupTwoGitRepos(t)
	lowDisk := func(string) (uint64, bool) { return 100 << 20, true } // 100 MiB < 256 MiB reserve
	eng, _ := openMigrationEngine(t, "m_guard111", lowDisk)
	if err := eng.SyncWorkspace("hermesh", srcRepo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "src", nil); err != nil {
		t.Fatal(err)
	}

	owner := OwnerPrincipal("owner_1", "Owner")
	guest := GrantPrincipal(&identityv1.Grant{
		GrantId:    "g_1",
		ClientId:   "ext_1",
		ProjectIds: []string{"hermesh"},
		Agents:     []string{"scripted"},
	})

	// Non-owner must get PermissionDenied.
	if _, err := eng.PrepareMigrationTarget(ctx, guest, &sessionv1.PrepareMigrationTargetRequest{
		MigrationId:     "mig_denied",
		TargetProjectId: "hermesh",
	}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("expected PermissionDenied for guest, got %v", err)
	}

	// Low disk space must report DiskInsufficient = true and TargetFreeBudgetBytes = 0.
	prep, err := eng.PrepareMigrationTarget(ctx, owner, &sessionv1.PrepareMigrationTargetRequest{
		MigrationId:     "mig_lowdisk",
		TargetProjectId: "hermesh",
		IsGitRepo:       true,
		DirtyBytes:      50 << 20,
	})
	if err != nil {
		t.Fatalf("PrepareMigrationTarget: %v", err)
	}
	if !prep.DiskInsufficient || prep.TargetFreeBudgetBytes != 0 {
		t.Fatalf("expected DiskInsufficient=true & budget=0, got %+v", prep)
	}

	// Abort cleans up prepared state cleanly.
	if _, err := eng.AbortSessionMigration(ctx, owner, &sessionv1.AbortSessionMigrationRequest{
		MigrationId: "mig_lowdisk",
	}); err != nil {
		t.Fatalf("AbortSessionMigration: %v", err)
	}
}
