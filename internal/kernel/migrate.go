package kernel

import (
	"archive/tar"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/policy"
	"github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/kernel/vcs"
)

const (
	migrationHardLimitBytes      uint64 = 256 << 20 // 256 MiB max dirty/untracked payload and git bundle
	migrationMinReserveBytes     uint64 = 256 << 20 // 256 MiB free space reserve on target
	migrationSourceHeadroomBytes uint64 = 64 << 20  // 64 MiB free space reserve on source
	migrationIgnoredFileMaxBytes int64  = 10 << 20  // 10 MiB max per on-demand ignored file
	migrationIgnoredTotalMax     int64  = 32 << 20  // 32 MiB max total per on-demand sync
	migrationBlobChunkBytes             = 64 * 1024 // 64 KiB streaming chunk size
	migrationRecordBatchBytes           = 1 << 20   // records per SessionRecordChunk, by encoded size
	// migrationWorktreeCleanupTTL: how long a moved session's source worktree (and the
	// git-ignored files it holds, which the target can still ask for) is kept.
	migrationWorktreeCleanupTTL = 24 * time.Hour
	// migrationRecordTTL: a migration side that makes no progress for this long is rolled
	// back (its source session unfrozen); every step pushes it further.
	migrationRecordTTL = 30 * time.Minute
)

func requireOwnerPrincipal(p *Principal) error {
	if p == nil {
		return connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER {
		return connect.NewError(connect.CodePermissionDenied, errors.New("session migration requires owner privileges"))
	}
	return nil
}

func migratedSessionError(sess *sessionv1.Session) error {
	toID := sess.GetLineage().GetMigratedToSessionId()
	toMachine := sess.GetLineage().GetMigratedToMachineId()
	if toID != "" && toMachine != "" {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("session continues as %s on %s; this archived copy is read-only", toID, toMachine))
	}
	return connect.NewError(connect.CodeFailedPrecondition, errors.New("session continues on another machine; this archived copy is read-only"))
}

// migrationFrozen refuses changes to a session that is the source of a migration in
// flight: what it would do after the snapshot would be in neither machine's copy.
func (e *Engine) migrationFrozen(sessionID string) error {
	if _, err := e.st.SessionMigration(sessionID, store.MigrationSource); err == nil {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("session is being moved to another environment"))
	}
	return nil
}

func (e *Engine) diskFreeBytes(path string) (uint64, bool) {
	if e.cfg.DiskFree == nil || strings.TrimSpace(path) == "" {
		return 0, false
	}
	return e.cfg.DiskFree(path)
}

func (e *Engine) migrationsDir() (string, error) {
	dir := filepath.Join(e.cfg.DataDir, "migrations")
	return dir, os.MkdirAll(dir, 0o700)
}

func migrationFileName(migrationID, suffix string) string {
	var b strings.Builder
	for _, r := range migrationID {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String() + suffix
}

// sessionRepoAndWorkdir is where a session's files are. A worktree that is gone (the
// session was archived, or its worktree released) is an error: its files are not in
// the project's main checkout, and that checkout holds the owner's own changes.
func (e *Engine) sessionRepoAndWorkdir(ctx context.Context, sess *sessionv1.Session) (repoPath, workdir string, isGit bool, err error) {
	if sess.ProjectId == ScratchProjectID {
		wd := strings.TrimSpace(sess.GetWorkspaceStrategy().GetWorktreePath())
		if wd == "" {
			wd = e.scratchDir
		}
		return "", wd, false, nil
	}
	ws, err := e.st.Workspace(sess.ProjectId)
	if err != nil {
		return "", "", false, connect.NewError(connect.CodeNotFound, fmt.Errorf("workspace %q not found", sess.ProjectId))
	}
	repoPath = ws.Path
	workdir = strings.TrimSpace(sess.GetWorkspaceStrategy().GetWorktreePath())
	if workdir == "" {
		workdir = ws.Path
	}
	if _, statErr := os.Stat(workdir); statErr != nil {
		return "", "", false, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the session's files are no longer on this machine (%s)", workdir))
	}
	return repoPath, workdir, vcs.IsGitRepo(ctx, workdir), nil
}

// putMigration writes rec with a fresh expiry.
func (e *Engine) putMigration(rec *store.MigrationRecord) error {
	rec.ExpiresAt = time.Now().Add(migrationRecordTTL)
	_, err := e.st.Mutate(func(tx *store.Tx) error { return tx.PutMigration(rec) })
	return err
}

// rollbackSource undoes a source side that did not finish: the snapshot ref and the
// bundle go, and the session is no longer frozen.
func (e *Engine) rollbackSource(ctx context.Context, rec *store.MigrationRecord) {
	if rec.SnapshotRef != "" {
		vcs.DeleteMigrationRef(ctx, cmp.Or(rec.RepoPath, rec.Workdir), rec.MigrationID)
	}
	if rec.BundlePath != "" {
		_ = os.Remove(rec.BundlePath)
	}
	_, _ = e.st.Mutate(func(tx *store.Tx) error { return tx.DeleteMigration(rec.MigrationID, store.MigrationSource) })
}

// rollbackTarget undoes a target side that was not committed: the refs the bundle
// brought and any partial upload go.
func (e *Engine) rollbackTarget(ctx context.Context, rec *store.MigrationRecord) {
	if rec.IsGit && rec.RepoPath != "" {
		vcs.DeleteMigrationRef(ctx, rec.RepoPath, rec.MigrationID)
		_ = e.vcs.RemoveCheckpoints(ctx, rec.RepoPath, rec.SessionID)
	}
	if dir, err := e.migrationsDir(); err == nil {
		_ = os.Remove(filepath.Join(dir, migrationFileName(rec.MigrationID, ".in.bundle")))
	}
	_, _ = e.st.Mutate(func(tx *store.Tx) error { return tx.DeleteMigration(rec.MigrationID, store.MigrationTarget) })
}

// sweepMigrations rolls back every migration side that expired before now. It runs at
// start (a restart in the middle of a migration) and then every minute.
func (e *Engine) sweepMigrations(now time.Time) {
	recs, err := e.st.Migrations()
	if err != nil {
		return
	}
	for _, rec := range recs {
		if rec.ExpiresAt.After(now) {
			continue
		}
		e.log.Info("rolling back expired session migration", "migration_id", rec.MigrationID, "role", rec.Role, "session_id", rec.SessionID)
		if rec.Role == store.MigrationSource {
			unlock := e.lockSession(rec.SessionID)
			e.rollbackSource(e.bgCtx, rec)
			unlock()
		} else {
			e.rollbackTarget(e.bgCtx, rec)
		}
	}
}

func (e *Engine) migrationSweepLoop() {
	defer e.wg.Done()
	e.sweepMigrations(time.Now())
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-e.bgCtx.Done():
			return
		case now := <-t.C:
			e.sweepMigrations(now)
		}
	}
}

func (e *Engine) collectSessionBlobsAndHistoryBytes(sessionID string) ([]*sessionv1.MigrationBlobMeta, uint64) {
	proj, err := e.st.Projection(sessionID)
	if err != nil || proj == nil {
		return nil, 0
	}
	historyBytes := uint64(proto.Size(proj))
	seen := map[string]bool{}
	var digests []string
	addDigest := func(d string) {
		if d == "" || seen[d] {
			return
		}
		seen[d] = true
		digests = append(digests, d)
	}
	for _, r := range proj.Runs {
		for _, a := range r.Attachments {
			addDigest(a.GetBlobSha256())
		}
	}
	for _, it := range proj.Items {
		addDigest(it.GetInputBlobSha256())
		addDigest(it.GetOutputBlobSha256())
		for _, a := range it.Attachments {
			addDigest(a.GetBlobSha256())
		}
	}
	for _, d := range e.st.SessionTurnImageDigests(sessionID) {
		addDigest(d)
	}

	blobs := make([]*sessionv1.MigrationBlobMeta, 0, len(digests))
	for _, d := range digests {
		data, name, mime, bErr := e.st.GetBlob(d)
		if bErr != nil {
			continue
		}
		sz := uint64(len(data))
		historyBytes += sz
		blobs = append(blobs, &sessionv1.MigrationBlobMeta{
			Sha256:    d,
			Name:      name,
			MimeType:  mime,
			SizeBytes: sz,
		})
	}
	return blobs, historyBytes
}

func scanNonGitDir(dir string, excludePaths []string) (dirtyBytes, fileCount uint64, largeFiles []*sessionv1.MigrationFileInfo, err error) {
	excl := map[string]bool{}
	for _, p := range excludePaths {
		p = strings.TrimPrefix(filepath.ToSlash(filepath.Clean(p)), "./")
		if p != "" && p != "." {
			excl[p] = true
		}
	}
	if _, statErr := os.Stat(dir); statErr != nil {
		return 0, 0, nil, nil
	}
	err = filepath.WalkDir(dir, func(full string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		rel, rErr := filepath.Rel(dir, full)
		if rErr != nil || rel == "." {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if excl[relSlash] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, iErr := d.Info()
		if iErr != nil {
			return nil
		}
		sz := uint64(max(info.Size(), 0))
		dirtyBytes += sz
		fileCount++
		if sz >= 1<<20 {
			largeFiles = append(largeFiles, &sessionv1.MigrationFileInfo{Path: relSlash, SizeBytes: sz})
		}
		return nil
	})
	slices.SortFunc(largeFiles, func(a, b *sessionv1.MigrationFileInfo) int {
		if a.SizeBytes != b.SizeBytes {
			if a.SizeBytes > b.SizeBytes {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	if len(largeFiles) > 50 {
		largeFiles = largeFiles[:50]
	}
	return dirtyBytes, fileCount, largeFiles, err
}

func (e *Engine) PrepareMigrationSnapshot(ctx context.Context, p *Principal, req *sessionv1.PrepareMigrationSnapshotRequest) (*sessionv1.PrepareMigrationSnapshotResponse, error) {
	if err := requireOwnerPrincipal(p); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.MigrationId) == "" || strings.TrimSpace(req.SessionId) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("migration_id and session_id are required"))
	}

	unlock := e.lockSession(req.SessionId)
	defer unlock()

	sess, err := e.st.Session(req.SessionId)
	if errors.Is(err, store.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if err != nil {
		return nil, err
	}
	if isHerConversation(sess) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("Her conversations cannot be migrated yet"))
	}
	if sess.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
		if sess.GetLineage().GetMigratedToSessionId() != "" {
			return nil, migratedSessionError(sess)
		}
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("archived sessions cannot be moved; unarchive it first"))
	}
	if !req.DryRun {
		switch sess.Status {
		case sessionv1.SessionStatus_SESSION_STATUS_RUNNING,
			sessionv1.SessionStatus_SESSION_STATUS_PREPARING,
			sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT:
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("session is currently running; wait for the turn to finish or interrupt first"))
		}
	}
	if existing, err := e.st.SessionMigration(req.SessionId, store.MigrationSource); err == nil {
		if existing.MigrationID != req.MigrationId {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("session already has an active migration"))
		}
		if !req.DryRun {
			e.rollbackSource(ctx, existing) // the same migration asked again: start its snapshot over
		}
	}

	repoPath, workdir, isGit, err := e.sessionRepoAndWorkdir(ctx, sess)
	if err != nil {
		return nil, err
	}
	if !isGit && sess.ProjectId != ScratchProjectID {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("only sessions in a git repository (or without a project) can be moved; this project folder is not a git repository"))
	}
	blobs, historyBytes := e.collectSessionBlobsAndHistoryBytes(req.SessionId)
	srcFree, hasSrcFree := e.diskFreeBytes(workdir)

	resp := &sessionv1.PrepareMigrationSnapshotResponse{
		SessionKind:      sessionv1.MigrationSessionKind_MIGRATION_SESSION_KIND_CODING,
		ProjectId:        sess.ProjectId,
		IsGitRepo:        isGit,
		Blobs:            blobs,
		HistoryBytes:     historyBytes,
		SrcDiskFreeBytes: srcFree,
		SrcPlatform:      goruntime.GOOS + "/" + goruntime.GOARCH,
		SrcWorkdir:       workdir,
	}
	rec := &store.MigrationRecord{
		MigrationID:  req.MigrationId,
		Role:         store.MigrationSource,
		SessionID:    req.SessionId,
		RepoPath:     repoPath,
		Workdir:      workdir,
		IsGit:        isGit,
		ExcludePaths: slices.Clone(req.ExcludePaths),
	}

	if !isGit {
		dirtyBytes, fileCount, largeFiles, sErr := scanNonGitDir(workdir, req.ExcludePaths)
		if sErr != nil {
			return nil, connect.NewError(connect.CodeInternal, sErr)
		}
		resp.DirtyBytes = dirtyBytes
		resp.UntrackedFileCount = fileCount
		resp.LargeFiles = largeFiles
		if !req.DryRun {
			if err := e.putMigration(rec); err != nil {
				return nil, err
			}
		}
		return resp, nil
	}

	scan, sErr := vcs.ScanWorktreeForMigration(ctx, workdir, req.ExcludePaths)
	if sErr != nil {
		return nil, connect.NewError(connect.CodeInternal, sErr)
	}
	resp.Branch = scan.Branch
	resp.HeadOid = scan.HeadOID
	resp.DirtyBytes = scan.DirtyBytes
	resp.BaseChangesBytes = scan.BaseChangesBytes
	resp.UntrackedFileCount = scan.UntrackedCount
	resp.SkippedIgnoredFiles = scan.SkippedIgnoredFiles
	resp.HasConflicts = scan.HasConflicts
	resp.HasDirtySubmodules = scan.HasDirtySubmodules
	for _, lf := range scan.LargeFiles {
		resp.LargeFiles = append(resp.LargeFiles, &sessionv1.MigrationFileInfo{Path: lf.Path, SizeBytes: lf.SizeBytes})
	}
	if req.DryRun {
		resp.BaseCandidates = vcs.MigrationBaseCandidates(ctx, workdir)
		return resp, nil
	}

	switch {
	case scan.HasConflicts:
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("workspace has unresolved merge or rebase conflicts; resolve them before migrating"))
	case scan.HasDirtySubmodules:
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("a git submodule has uncommitted changes, which cannot be moved; commit or discard them first"))
	case len(scan.LFSFiles) > 0:
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("changed files stored by Git LFS cannot be moved (%s); commit and push them, or skip them", strings.Join(scan.LFSFiles, ", ")))
	case hasSrcFree && srcFree < scan.DirtyBytes*2+migrationSourceHeadroomBytes:
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("insufficient disk space on source machine to create migration snapshot"))
	}
	snap, snapErr := vcs.CreateMigrationSnapshot(ctx, workdir, req.MigrationId, req.SessionId, req.ExcludePaths)
	if snapErr != nil {
		return nil, connect.NewError(connect.CodeInternal, snapErr)
	}
	dir, err := e.migrationsDir()
	if err != nil {
		vcs.DeleteMigrationRef(ctx, workdir, req.MigrationId)
		return nil, err
	}
	bundlePath := filepath.Join(dir, migrationFileName(req.MigrationId, ".bundle"))
	n, sum, bErr := vcs.CreateMigrationBundle(ctx, workdir, bundlePath, append([]string{snap.SnapshotRef}, snap.CheckpointRefs...), req.HaveOids)
	if bErr != nil {
		vcs.DeleteMigrationRef(ctx, workdir, req.MigrationId)
		_ = os.Remove(bundlePath)
		if errors.Is(bErr, vcs.ErrShallowSource) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, bErr)
		}
		return nil, connect.NewError(connect.CodeInternal, bErr)
	}
	rec.SnapshotRef = snap.SnapshotRef
	rec.CheckpointRefs = snap.CheckpointRefs
	rec.BundlePath = bundlePath
	rec.BundleBytes = n
	rec.BundleSHA256 = sum
	// From here the session is frozen: nothing it does now would be in either copy.
	if err := e.putMigration(rec); err != nil {
		vcs.DeleteMigrationRef(ctx, workdir, req.MigrationId)
		_ = os.Remove(bundlePath)
		return nil, err
	}
	resp.SnapshotRef = snap.SnapshotRef
	resp.Branch = snap.Branch
	resp.HeadOid = snap.HeadOID
	resp.CheckpointRefs = snap.CheckpointRefs
	resp.HasCaseCollision = snap.HasCaseCollision
	resp.CaseCollisionDetail = snap.CaseCollisionDetail
	resp.BundleBytes = n
	resp.BundleSha256 = sum
	return resp, nil
}

func (e *Engine) PrepareMigrationTarget(ctx context.Context, p *Principal, req *sessionv1.PrepareMigrationTargetRequest) (*sessionv1.PrepareMigrationTargetResponse, error) {
	if err := requireOwnerPrincipal(p); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.MigrationId) == "" || strings.TrimSpace(req.TargetProjectId) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("migration_id and target_project_id are required"))
	}

	var targetPath string
	if req.TargetProjectId == ScratchProjectID {
		targetPath = e.scratchDir
	} else {
		ws, err := e.st.Workspace(req.TargetProjectId)
		if err != nil {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("target project %q not found on this machine", req.TargetProjectId))
		}
		targetPath = ws.Path
		if req.IsGitRepo && !vcs.IsGitRepo(ctx, targetPath) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("target project %q is not a git repository", req.TargetProjectId))
		}
	}

	existing, _ := e.st.Migration(req.MigrationId, store.MigrationTarget)
	// A session that already continues here (an earlier migration whose reply was lost):
	// a second copy would fork it.
	if src := strings.TrimSpace(req.SourceSessionId); src != "" {
		live, _ := e.st.QuerySessions(store.SessionFilter{})
		for _, s := range live {
			if s.GetLineage().GetMigratedFromSessionId() == src && (existing == nil || s.SessionId != existing.SessionID) {
				return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("this session already continues here as %s", s.SessionId))
			}
		}
	}

	var missing []string
	for _, b := range req.Blobs {
		if b == nil || b.Sha256 == "" {
			continue
		}
		if _, err := os.Stat(e.st.BlobPath(b.Sha256)); err != nil {
			missing = append(missing, b.Sha256)
		}
	}

	// The bundle is kept while git unpacks it, then the worktree is checked out: twice the changes.
	diskRequired := req.DirtyBytes*2 + req.HistoryBytes + migrationMinReserveBytes
	freeBytes, hasDisk := e.diskFreeBytes(targetPath)
	targetBudget := migrationHardLimitBytes
	diskInsufficient := false
	if hasDisk {
		if freeBytes > migrationMinReserveBytes+req.HistoryBytes {
			targetBudget = (freeBytes - migrationMinReserveBytes - req.HistoryBytes) / 2
		} else {
			targetBudget = 0
		}
		diskInsufficient = freeBytes < diskRequired
	}

	var haves []string
	if req.IsGitRepo {
		haves = vcs.HaveCommits(ctx, targetPath, req.BaseCandidates)
	}
	probeDir := targetPath
	if probeDir == "" {
		probeDir = e.cfg.DataDir
	}
	caseInsensitive := vcs.IsCaseInsensitiveFS(probeDir)

	newSessionID := e.newSessionID()
	if existing != nil && existing.SessionID != "" {
		newSessionID = existing.SessionID
	}
	if err := e.putMigration(&store.MigrationRecord{
		MigrationID:       req.MigrationId,
		Role:              store.MigrationTarget,
		SessionID:         newSessionID,
		RepoPath:          targetPath,
		IsGit:             req.IsGitRepo,
		TargetProjectID:   req.TargetProjectId,
		SourceSessionID:   req.SourceSessionId,
		PreferredBranch:   req.PreferredBranch,
		CaseInsensitiveFS: caseInsensitive,
	}); err != nil {
		return nil, err
	}

	return &sessionv1.PrepareMigrationTargetResponse{
		TargetProjectId:       req.TargetProjectId,
		NewSessionId:          newSessionID,
		HaveOids:              haves,
		MissingBlobSha256S:    missing,
		TargetFreeBudgetBytes: targetBudget,
		DiskFreeBytes:         freeBytes,
		DiskRequiredBytes:     diskRequired,
		DiskInsufficient:      diskInsufficient,
		CaseInsensitiveFs:     caseInsensitive,
		TargetPlatform:        goruntime.GOOS + "/" + goruntime.GOARCH,
	}, nil
}

// GitSendPack streams the bundle the real PrepareMigrationSnapshot wrote.
func (e *Engine) GitSendPack(ctx context.Context, p *Principal, req *sessionv1.GitSendPackRequest, send func(*sessionv1.GitWireChunk) error) error {
	if err := requireOwnerPrincipal(p); err != nil {
		return err
	}
	rec, err := e.st.Migration(req.MigrationId, store.MigrationSource)
	if err != nil || rec.BundlePath == "" {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("migration snapshot not prepared"))
	}
	if err := e.putMigration(rec); err != nil {
		return err
	}
	f, err := os.Open(rec.BundlePath)
	if err != nil {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("migration bundle is gone: %w", err))
	}
	defer f.Close()
	buf := make([]byte, vcs.MigrationChunkSize)
	first := true
	for {
		n, rErr := f.Read(buf)
		if n > 0 {
			c := &sessionv1.GitWireChunk{MigrationId: req.MigrationId, Data: slices.Clone(buf[:n])}
			if first {
				c.BundleBytes, c.BundleSha256 = rec.BundleBytes, rec.BundleSHA256
				first = false
			}
			if err := send(c); err != nil {
				return err
			}
		}
		if errors.Is(rErr, io.EOF) {
			return nil
		}
		if rErr != nil {
			return rErr
		}
	}
}

// GitReceivePack writes the incoming bundle to disk, checks its size and SHA-256
// against what the source declared, and fetches this migration's refs from it.
func (e *Engine) GitReceivePack(ctx context.Context, p *Principal, recv func() (*sessionv1.GitWireChunk, error)) (*sessionv1.GitReceivePackResponse, error) {
	if err := requireOwnerPrincipal(p); err != nil {
		return nil, err
	}
	first, err := recv()
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("read migration bundle: %w", err))
	}
	rec, err := e.st.Migration(first.GetMigrationId(), store.MigrationTarget)
	if err != nil || !rec.IsGit {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("migration target not prepared"))
	}
	declared, wantSum := first.GetBundleBytes(), first.GetBundleSha256()
	if declared == 0 || wantSum == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("the first chunk must declare the bundle's size and SHA-256"))
	}
	if declared > migrationHardLimitBytes {
		return nil, connect.NewError(connect.CodeResourceExhausted, fmt.Errorf("the git data to receive (%d MiB) is over the %d MiB limit", declared>>20, migrationHardLimitBytes>>20))
	}
	if free, ok := e.diskFreeBytes(rec.RepoPath); ok && free < declared*2+migrationMinReserveBytes {
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("insufficient disk space on target machine to receive the git data"))
	}
	if err := e.putMigration(rec); err != nil {
		return nil, err
	}
	dir, err := e.migrationsDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, migrationFileName(rec.MigrationID, ".in.bundle"))
	defer os.Remove(path)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	var got uint64
	write := func(b []byte) error {
		got += uint64(len(b))
		if got > declared {
			return connect.NewError(connect.CodeDataLoss, errors.New("more git data arrived than was declared"))
		}
		h.Write(b)
		_, err := f.Write(b)
		return err
	}
	wErr := write(first.GetData())
	for wErr == nil {
		c, rErr := recv()
		if errors.Is(rErr, io.EOF) {
			break
		}
		if rErr != nil {
			wErr = rErr
			break
		}
		wErr = write(c.GetData())
	}
	if cErr := f.Close(); wErr == nil {
		wErr = cErr
	}
	if wErr != nil {
		return nil, wErr
	}
	if got != declared || hex.EncodeToString(h.Sum(nil)) != wantSum {
		return nil, connect.NewError(connect.CodeDataLoss, fmt.Errorf("git data arrived damaged (%d of %d bytes)", got, declared))
	}
	if err := vcs.FetchMigrationBundle(ctx, rec.RepoPath, path, rec.MigrationID, rec.SourceSessionID, rec.SessionID); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	rec.Fetched = true
	if err := e.putMigration(rec); err != nil {
		return nil, err
	}
	return &sessionv1.GitReceivePackResponse{BytesReceived: got}, nil
}

func (e *Engine) ExportSessionRecords(ctx context.Context, p *Principal, req *sessionv1.ExportSessionRecordsRequest, send func(*sessionv1.SessionRecordChunk) error) error {
	if err := requireOwnerPrincipal(p); err != nil {
		return err
	}
	rec, err := e.st.Migration(req.MigrationId, store.MigrationSource)
	if err != nil || rec.SessionID != req.SessionId {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("migration snapshot not prepared"))
	}
	if err := e.putMigration(rec); err != nil {
		return err
	}
	proj, err := e.st.Projection(req.SessionId)
	if errors.Is(err, store.ErrNotFound) {
		return connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if err != nil {
		return err
	}
	allowMap, _ := e.st.AllowRules(req.SessionId)
	allowKeys := make([]string, 0, len(allowMap))
	for k := range allowMap {
		allowKeys = append(allowKeys, k)
	}
	slices.Sort(allowKeys)

	env := &sessionv1.MigrationSessionEnvelope{
		MigrationId:   req.MigrationId,
		SessionKind:   sessionv1.MigrationSessionKind_MIGRATION_SESSION_KIND_CODING,
		FromMachineId: e.currentMachineID(),
		SrcPlatform:   goruntime.GOOS + "/" + goruntime.GOARCH,
		SrcWorkdir:    rec.Workdir,
		SnapshotRef:   rec.SnapshotRef,
		Branch:        proj.Session.GetWorkspaceStrategy().GetBranch(),
		Session:       proj.Session,
		AllowRuleKeys: allowKeys,
	}
	if err := send(&sessionv1.SessionRecordChunk{Payload: &sessionv1.SessionRecordChunk_Envelope{Envelope: env}}); err != nil {
		return err
	}

	// The records, in batches of about migrationRecordBatchBytes each.
	batch := &sessionv1.MigrationRecordBatch{}
	size := 0
	flush := func(force bool) error {
		if size == 0 || (!force && size < migrationRecordBatchBytes) {
			return nil
		}
		b := batch
		batch, size = &sessionv1.MigrationRecordBatch{}, 0
		return send(&sessionv1.SessionRecordChunk{Payload: &sessionv1.SessionRecordChunk_Records{Records: b}})
	}
	for _, r := range proj.Runs {
		batch.Runs = append(batch.Runs, r)
		size += proto.Size(r)
		if err := flush(false); err != nil {
			return err
		}
	}
	for _, it := range proj.Items {
		batch.Items = append(batch.Items, it)
		size += proto.Size(it)
		if err := flush(false); err != nil {
			return err
		}
	}
	for _, c := range proj.Checkpoints {
		batch.Checkpoints = append(batch.Checkpoints, c)
		size += proto.Size(c)
		if err := flush(false); err != nil {
			return err
		}
	}
	for _, r := range proj.Requests {
		batch.RuntimeRequests = append(batch.RuntimeRequests, r)
		size += proto.Size(r)
		if err := flush(false); err != nil {
			return err
		}
	}
	if err := flush(true); err != nil {
		return err
	}

	for _, sha := range req.BlobSha256S {
		if err := e.sendBlob(sha, send); err != nil {
			return err
		}
	}

	if req.IncludeScratchTar && rec.Workdir != "" {
		if err := streamTarGzDir(ctx, rec.Workdir, rec.ExcludePaths, func(chunk []byte) error {
			return send(&sessionv1.SessionRecordChunk{
				Payload: &sessionv1.SessionRecordChunk_ScratchTarChunk{ScratchTarChunk: chunk},
			})
		}); err != nil {
			return err
		}
	}
	return nil
}

// sendBlob streams one blob from its file, never holding it whole.
func (e *Engine) sendBlob(sha string, send func(*sessionv1.SessionRecordChunk) error) error {
	name, mime, size, err := e.st.BlobInfo(sha)
	if err != nil {
		return nil // gone here too: the target keeps the reference without the bytes
	}
	f, err := os.Open(e.st.BlobPath(sha))
	if err != nil {
		return nil
	}
	defer f.Close()
	total := uint64(max(size, 0))
	buf := make([]byte, migrationBlobChunkBytes)
	var sent uint64
	for {
		n, rErr := f.Read(buf)
		sent += uint64(n)
		eof := errors.Is(rErr, io.EOF)
		if rErr != nil && !eof {
			return rErr
		}
		if n > 0 || eof {
			if err := send(&sessionv1.SessionRecordChunk{Payload: &sessionv1.SessionRecordChunk_Blob{Blob: &sessionv1.MigrationBlobChunk{
				Sha256:    sha,
				Name:      name,
				MimeType:  mime,
				TotalSize: total,
				Data:      slices.Clone(buf[:n]),
				Eof:       eof,
			}}}); err != nil {
				return err
			}
		}
		if eof {
			return nil
		}
	}
}

func streamTarGzDir(ctx context.Context, dir string, excludePaths []string, writeChunk func([]byte) error) error {
	excl := map[string]bool{}
	for _, p := range excludePaths {
		p = strings.TrimPrefix(filepath.ToSlash(filepath.Clean(p)), "./")
		if p != "" && p != "." {
			excl[p] = true
		}
	}
	pr, pw := io.Pipe()
	go func() {
		gw := gzip.NewWriter(pw)
		tw := tar.NewWriter(gw)
		walkErr := filepath.WalkDir(dir, func(full string, d fs.DirEntry, err error) error {
			if err != nil || ctx.Err() != nil {
				return ctx.Err()
			}
			rel, rErr := filepath.Rel(dir, full)
			if rErr != nil || rel == "." {
				return nil
			}
			relSlash := filepath.ToSlash(rel)
			if excl[relSlash] {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			info, iErr := d.Info()
			if iErr != nil || !info.Mode().IsRegular() {
				return nil
			}
			hdr, hErr := tar.FileInfoHeader(info, "")
			if hErr != nil {
				return hErr
			}
			hdr.Name = relSlash
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			f, oErr := os.Open(full)
			if oErr != nil {
				return oErr
			}
			_, cErr := io.Copy(tw, f)
			_ = f.Close()
			return cErr
		})
		_ = tw.Close()
		_ = gw.Close()
		_ = pw.CloseWithError(walkErr)
	}()

	buf := make([]byte, migrationBlobChunkBytes)
	for {
		n, rErr := pr.Read(buf)
		if n > 0 {
			cp := make([]byte, n)
			copy(cp, buf[:n])
			if wErr := writeChunk(cp); wErr != nil {
				_ = pr.Close()
				return wErr
			}
		}
		if errors.Is(rErr, io.EOF) {
			return nil
		}
		if rErr != nil {
			return rErr
		}
	}
}

func extractTarGzDir(r io.Reader, dstDir string) error {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	gr, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	cleanDst := filepath.Clean(dstDir) + string(filepath.Separator)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		cleanRel := filepath.Clean(filepath.FromSlash(hdr.Name))
		if filepath.IsAbs(cleanRel) || strings.HasPrefix(cleanRel, "..") {
			return fmt.Errorf("unsafe tar path %q", hdr.Name)
		}
		target := filepath.Join(dstDir, cleanRel)
		if !strings.HasPrefix(filepath.Clean(target), cleanDst) {
			return fmt.Errorf("tar path escapes target %q", hdr.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, os.FileMode(hdr.Mode)&0o755|0o600)
		if err != nil {
			return err
		}
		_, cErr := io.Copy(f, tr)
		closeErr := f.Close()
		if cErr != nil {
			return cErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
}

// incomingBlob is a blob being streamed to a file, hashed on the way.
type incomingBlob struct {
	name, mime string
	f          *os.File
	h          hash.Hash
	n          int64
}

func (e *Engine) CommitSessionMigration(ctx context.Context, p *Principal, recv func() (*sessionv1.SessionRecordChunk, error)) (*sessionv1.CommitSessionMigrationResponse, error) {
	if err := requireOwnerPrincipal(p); err != nil {
		return nil, err
	}

	first, err := recv()
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("read migration envelope: %w", err))
	}
	env := first.GetEnvelope()
	if env == nil || env.Session == nil || env.MigrationId == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("first chunk must carry migration envelope"))
	}

	cmdID := "migrate:" + env.MigrationId
	defer e.lockCommand(cmdID)()

	var cached sessionv1.CommitSessionMigrationResponse
	if ok, rErr := e.st.GetReceipt(cmdID, "CommitSessionMigration", &cached); rErr != nil {
		return nil, connect.NewError(connect.CodeInternal, rErr)
	} else if ok {
		for {
			if _, dErr := recv(); dErr != nil {
				break
			}
		}
		return &cached, nil
	}

	rec, err := e.st.Migration(env.MigrationId, store.MigrationTarget)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("migration target not prepared"))
	}
	if rec.IsGit && !rec.Fetched {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the session's git data has not arrived"))
	}
	newSessionID := rec.SessionID
	targetProjectID := rec.TargetProjectID
	dir, err := e.migrationsDir()
	if err != nil {
		return nil, err
	}

	// A scratch workspace is extracted while it streams in.
	var restoredWorktree, restoredBranch string
	var tarW *io.PipeWriter
	var tarDone chan error
	if targetProjectID == ScratchProjectID {
		restoredWorktree = filepath.Join(e.cfg.DataDir, "sessions", newSessionID, "workspace")
		if err := os.MkdirAll(restoredWorktree, 0o755); err != nil {
			return nil, err
		}
	}
	stopTar := func() error {
		if tarW == nil {
			return nil
		}
		_ = tarW.Close()
		err := <-tarDone
		tarW = nil
		return err
	}
	defer func() {
		if tarW != nil {
			_ = tarW.CloseWithError(errors.New("migration aborted"))
			<-tarDone
		}
	}()

	inFlight := map[string]*incomingBlob{}
	defer func() {
		for _, b := range inFlight {
			_ = b.f.Close()
			_ = os.Remove(b.f.Name())
		}
	}()
	records := &sessionv1.MigrationRecordBatch{}

	for {
		chunk, rErr := recv()
		if errors.Is(rErr, io.EOF) {
			break
		}
		if rErr != nil {
			return nil, rErr
		}
		switch pl := chunk.Payload.(type) {
		case *sessionv1.SessionRecordChunk_Records:
			records.Runs = append(records.Runs, pl.Records.GetRuns()...)
			records.Items = append(records.Items, pl.Records.GetItems()...)
			records.Checkpoints = append(records.Checkpoints, pl.Records.GetCheckpoints()...)
			records.RuntimeRequests = append(records.RuntimeRequests, pl.Records.GetRuntimeRequests()...)
		case *sessionv1.SessionRecordChunk_Blob:
			b := pl.Blob
			if b == nil || b.Sha256 == "" {
				continue
			}
			cur := inFlight[b.Sha256]
			if cur == nil {
				f, cErr := os.CreateTemp(dir, "blob-*")
				if cErr != nil {
					return nil, cErr
				}
				cur = &incomingBlob{name: b.Name, mime: b.MimeType, f: f, h: sha256.New()}
				inFlight[b.Sha256] = cur
			}
			if len(b.Data) > 0 {
				cur.h.Write(b.Data)
				cur.n += int64(len(b.Data))
				if _, wErr := cur.f.Write(b.Data); wErr != nil {
					return nil, wErr
				}
			}
			if b.Eof {
				delete(inFlight, b.Sha256)
				_ = cur.f.Close()
				if got := hex.EncodeToString(cur.h.Sum(nil)); got != b.Sha256 {
					_ = os.Remove(cur.f.Name())
					return nil, connect.NewError(connect.CodeDataLoss, fmt.Errorf("blob %s checksum mismatch (got %s)", b.Sha256, got))
				}
				if iErr := e.st.ImportBlobFile(cur.name, cur.mime, cur.f.Name(), b.Sha256, cur.n); iErr != nil {
					_ = os.Remove(cur.f.Name())
					return nil, connect.NewError(connect.CodeInternal, iErr)
				}
			}
		case *sessionv1.SessionRecordChunk_ScratchTarChunk:
			if restoredWorktree == "" || targetProjectID != ScratchProjectID {
				continue
			}
			if tarW == nil {
				pr, pw := io.Pipe()
				tarW, tarDone = pw, make(chan error, 1)
				go func() {
					err := extractTarGzDir(pr, restoredWorktree)
					_ = pr.CloseWithError(err)
					tarDone <- err
				}()
			}
			if _, wErr := tarW.Write(pl.ScratchTarChunk); wErr != nil {
				return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("extract scratch workspace: %w", stopTar()))
			}
		}
	}
	if err := stopTar(); err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("extract scratch workspace: %w", err))
	}

	oldSessionID := env.Session.SessionId
	if targetProjectID != ScratchProjectID {
		if !rec.IsGit || env.SnapshotRef == "" {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("only sessions in a git repository (or without a project) can be moved"))
		}
		// The session's own branch is named after it; the new session gets its own name.
		preferred := cmp.Or(env.Branch, rec.PreferredBranch, env.Session.GetWorkspaceStrategy().GetBranch())
		if preferred == "hermesh/"+oldSessionID {
			preferred = "hermesh/" + newSessionID
		}
		wt, branch, rErr := vcs.RestoreMigrationWorktree(ctx, e.vcs, rec.RepoPath, newSessionID, env.MigrationId, preferred)
		if rErr != nil {
			return nil, connect.NewError(connect.CodeInternal, rErr)
		}
		restoredWorktree = wt
		restoredBranch = branch
	}

	// Build new session record on target machine.
	now := timestamppb.Now()
	newSess := proto.Clone(env.Session).(*sessionv1.Session)
	newSess.SessionId = newSessionID
	newSess.MachineId = e.currentMachineID()
	newSess.ProjectId = targetProjectID
	newSess.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
	newSess.ActiveRunId = ""
	newSess.PendingRequestId = ""
	newSess.ActiveProviderSessionId = ""
	newSess.ActiveBackgroundCount = 0
	newSess.ActiveDaemonCount = 0
	newSess.ArchivedAt = nil
	newSess.UpdatedAt = now
	if newSess.WorkspaceStrategy == nil {
		newSess.WorkspaceStrategy = &sessionv1.WorkspaceStrategy{}
	}
	newSess.WorkspaceStrategy.WorktreePath = restoredWorktree
	newSess.WorkspaceStrategy.ArchiveCleanupPending = false
	newSess.WorkspaceStrategy.WorktreeKept = false
	if restoredBranch != "" {
		newSess.WorkspaceStrategy.Branch = restoredBranch
	}

	fromAgent := cmp.Or(env.Session.Agent, env.Session.GetModelSelection().GetInstanceId())
	if env.TargetModel != nil && env.TargetModel.InstanceId != "" {
		newSess.ModelSelection = proto.Clone(env.TargetModel).(*sessionv1.ModelSelection)
		newSess.Agent = env.TargetModel.InstanceId
	}
	toAgent := cmp.Or(newSess.Agent, newSess.GetModelSelection().GetInstanceId())
	newSess.EffectiveRuntimeMode = policy.EffectiveMode(e.machineMax(), p.GrantCeiling, newSess.RuntimeMode)

	if newSess.Lineage == nil {
		newSess.Lineage = &sessionv1.SessionLineage{}
	}
	newSess.Lineage.MigratedFromSessionId = oldSessionID
	newSess.Lineage.MigratedFromMachineId = env.FromMachineId
	newSess.Lineage.MigratedFromMachineName = env.FromMachineName
	newSess.Lineage.MigratedToSessionId = ""
	newSess.Lineage.MigratedToMachineId = ""

	// Runs, checkpoints and requests are keyed by their own id on every machine: the
	// copies get new ids (a session that comes back would otherwise collide with itself).
	runIDs, cpIDs, reqIDs := map[string]string{}, map[string]string{}, map[string]string{}
	for _, r := range records.Runs {
		runIDs[r.RunId] = newID("run")
	}
	for _, c := range records.Checkpoints {
		cpIDs[c.CheckpointId] = newID("ckpt")
	}
	for _, r := range records.RuntimeRequests {
		reqIDs[r.RequestId] = newID("req")
	}
	remap := func(m map[string]string, id string) string {
		if n, ok := m[id]; ok {
			return n
		}
		return id
	}

	var maxSeq uint64
	for _, it := range records.Items {
		maxSeq = max(maxSeq, it.Seq)
	}
	dividerItem := &sessionv1.TurnItem{
		ItemId:    fmt.Sprintf("mig_%s", env.MigrationId),
		SessionId: newSessionID,
		Seq:       maxSeq + 1,
		Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_ENVIRONMENT_MIGRATION,
		Status:    "completed",
		CreatedAt: now,
		UpdatedAt: now,
		Migration: &sessionv1.EnvironmentMigrationInfo{
			FromMachineId:       env.FromMachineId,
			FromMachineName:     env.FromMachineName,
			ToMachineId:         e.currentMachineID(),
			ToMachineName:       env.ToMachineName,
			FromAgent:           fromAgent,
			ToAgent:             toAgent,
			SkippedIgnoredFiles: slices.Clone(env.SkippedIgnoredFiles),
			SkippedLargeFiles:   slices.Clone(env.SkippedLargeFiles),
			Branch:              cmp.Or(restoredBranch, env.Branch),
			FromSessionId:       oldSessionID,
		},
	}

	if newSess.Progress == nil {
		newSess.Progress = &sessionv1.SessionProgress{}
	}
	newSess.Progress.LastEventSeq = dividerItem.Seq

	// Messages queued on the source stay queued here, held until the user resumes them.
	var queued uint32
	for _, r := range records.Runs {
		if r.Status == sessionv1.RunStatus_RUN_STATUS_QUEUED {
			queued++
		}
	}
	newSess.QueuedRunCount = queued
	if queued > 0 {
		newSess.QueueHeld = true
		newSess.Status = sessionv1.SessionStatus_SESSION_STATUS_QUEUED
	}

	resp := &sessionv1.CommitSessionMigrationResponse{Session: newSess}

	events, mutErr := e.st.Mutate(func(tx *store.Tx) error {
		if err := tx.PutSession(newSess); err != nil {
			return err
		}
		for _, r := range records.Runs {
			rc := proto.Clone(r).(*sessionv1.Run)
			rc.RunId = runIDs[r.RunId]
			rc.SessionId = newSessionID
			rc.CheckpointId = remap(cpIDs, r.CheckpointId)
			if rc.Status == sessionv1.RunStatus_RUN_STATUS_RUNNING {
				rc.Status = sessionv1.RunStatus_RUN_STATUS_INTERRUPTED
			}
			// A queued message runs with the agent the session continues with.
			if rc.Status == sessionv1.RunStatus_RUN_STATUS_QUEUED && env.TargetModel.GetInstanceId() != "" {
				rc.ModelSelection = proto.Clone(env.TargetModel).(*sessionv1.ModelSelection)
			}
			if err := tx.PutRun(rc); err != nil {
				return err
			}
		}
		for _, it := range records.Items {
			ic := proto.Clone(it).(*sessionv1.TurnItem)
			ic.SessionId = newSessionID
			ic.RunId = remap(runIDs, it.RunId)
			ic.RequestId = remap(reqIDs, it.RequestId)
			ic.CheckpointId = remap(cpIDs, it.CheckpointId)
			ic.Streaming = false
			if err := tx.PutTurnItem(ic); err != nil {
				return err
			}
		}
		if err := tx.PutTurnItem(dividerItem); err != nil {
			return err
		}
		for _, cp := range records.Checkpoints {
			cpc := proto.Clone(cp).(*sessionv1.Checkpoint)
			cpc.CheckpointId = cpIDs[cp.CheckpointId]
			cpc.SessionId = newSessionID
			cpc.RunId = remap(runIDs, cp.RunId)
			if err := tx.PutCheckpoint(cpc); err != nil {
				return err
			}
		}
		for _, rr := range records.RuntimeRequests {
			rrc := proto.Clone(rr).(*sessionv1.RuntimeRequest)
			rrc.RequestId = reqIDs[rr.RequestId]
			rrc.SessionId = newSessionID
			rrc.RunId = remap(runIDs, rr.RunId)
			if err := tx.PutRuntimeRequest(rrc); err != nil {
				return err
			}
		}
		for _, key := range env.AllowRuleKeys {
			if err := tx.AddAllowRule(newSessionID, key); err != nil {
				return err
			}
		}
		if err := tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: newSessionID,
			Type:      "session.created",
			Session:   newSess,
		}); err != nil {
			return err
		}
		if err := tx.DeleteMigration(env.MigrationId, store.MigrationTarget); err != nil {
			return err
		}
		return tx.PutReceipt(cmdID, "CommitSessionMigration", resp)
	})
	if mutErr != nil {
		if restoredBranch != "" {
			_ = e.vcs.RemoveWorktree(context.Background(), rec.RepoPath, restoredWorktree)
		}
		return nil, connect.NewError(connect.CodeInternal, mutErr)
	}
	e.publish(events, nil)
	return resp, nil
}

// FinalizeSessionMigration turns the source into an ordinary archived session that
// points at its continuation. Its worktree, with the files that did not travel, is
// kept for migrationWorktreeCleanupTTL and then released like any archived session's.
func (e *Engine) FinalizeSessionMigration(ctx context.Context, p *Principal, req *sessionv1.FinalizeSessionMigrationRequest) (*sessionv1.FinalizeSessionMigrationResponse, error) {
	if err := requireOwnerPrincipal(p); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.SessionId) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("session_id is required"))
	}

	unlock := e.lockSession(req.SessionId)
	rec, _ := e.st.Migration(req.MigrationId, store.MigrationSource)
	if rec == nil {
		rec, _ = e.st.SessionMigration(req.SessionId, store.MigrationSource)
	}
	sess, err := e.st.Session(req.SessionId)
	if errors.Is(err, store.ErrNotFound) {
		if rec != nil {
			e.rollbackSource(ctx, rec)
		}
		unlock()
		return &sessionv1.FinalizeSessionMigrationResponse{}, nil
	}
	if err != nil {
		unlock()
		return nil, err
	}
	if sess.GetLineage().GetMigratedToSessionId() != "" {
		if rec != nil {
			e.rollbackSource(ctx, rec)
		}
		unlock()
		return &sessionv1.FinalizeSessionMigrationResponse{}, nil
	}
	// Without a record (a heal from another device), the session may have run since.
	if rec == nil && (sess.ActiveRunId != "" || sess.PendingRequestId != "" || sess.ActiveBackgroundCount > 0) {
		unlock()
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("session is running; finalize it once the turn ends"))
	}

	e.cancelTitleGen(req.SessionId)
	if sess.ActiveProviderSessionId != "" {
		e.sup.Detach(sess.ActiveProviderSessionId, false)
	}

	now := timestamppb.Now()
	if sess.Status != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
		sess.Status = sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED
		sess.ArchivedAt = now
	}
	sess.ActiveRunId = ""
	sess.PendingRequestId = ""
	sess.ActiveProviderSessionId = ""
	if sess.WorkspaceStrategy == nil {
		sess.WorkspaceStrategy = &sessionv1.WorkspaceStrategy{}
	}
	sess.WorkspaceStrategy.ArchiveCleanupPending = true
	sess.WorkspaceStrategy.WorktreeKept = false
	if sess.Lineage == nil {
		sess.Lineage = &sessionv1.SessionLineage{}
	}
	sess.Lineage.MigratedToSessionId = req.MigratedToSessionId
	sess.Lineage.MigratedToMachineId = req.MigratedToMachineId

	events, mutErr := e.st.Mutate(func(tx *store.Tx) error {
		if err := putSessionSynced(tx, sess); err != nil {
			return err
		}
		if rec != nil {
			if err := tx.DeleteMigration(rec.MigrationID, store.MigrationSource); err != nil {
				return err
			}
		}
		return tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: sess.SessionId,
			Type:      "session.updated",
			Session:   sess,
		})
	})
	unlock()
	if mutErr != nil {
		return nil, mutErr
	}
	if rec != nil {
		if rec.SnapshotRef != "" {
			vcs.DeleteMigrationRef(ctx, cmp.Or(rec.RepoPath, rec.Workdir), rec.MigrationID)
		}
		if rec.BundlePath != "" {
			_ = os.Remove(rec.BundlePath)
		}
	}
	e.scheduleArchiveCleanup(req.SessionId, migrationWorktreeCleanupTTL)
	e.publish(events, nil)
	return &sessionv1.FinalizeSessionMigrationResponse{}, nil
}

// AbortSessionMigration undoes whichever side of the migration this machine holds. A
// target that already committed it undoes nothing and says so.
func (e *Engine) AbortSessionMigration(ctx context.Context, p *Principal, req *sessionv1.AbortSessionMigrationRequest) (*sessionv1.AbortSessionMigrationResponse, error) {
	if err := requireOwnerPrincipal(p); err != nil {
		return nil, err
	}
	if req.MigrationId == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("migration_id is required"))
	}
	if rec, err := e.st.Migration(req.MigrationId, store.MigrationSource); err == nil {
		unlock := e.lockSession(rec.SessionID)
		e.rollbackSource(ctx, rec)
		unlock()
	}
	var committed sessionv1.CommitSessionMigrationResponse
	if ok, _ := e.st.GetReceipt("migrate:"+req.MigrationId, "CommitSessionMigration", &committed); ok {
		return &sessionv1.AbortSessionMigrationResponse{CommittedSessionId: committed.GetSession().GetSessionId()}, nil
	}
	if rec, err := e.st.Migration(req.MigrationId, store.MigrationTarget); err == nil {
		e.rollbackTarget(ctx, rec)
	}
	return &sessionv1.AbortSessionMigrationResponse{}, nil
}

func validateRelativeWorkspacePath(workdir, rel string) (string, string, error) {
	cleanSlash := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(rel)), "./")
	if cleanSlash == "" || cleanSlash == "." || strings.HasPrefix(cleanSlash, "/") || strings.HasPrefix(cleanSlash, "..") || strings.Contains(cleanSlash, "/../") {
		return "", "", fmt.Errorf("invalid relative path %q", rel)
	}
	full := filepath.Join(workdir, filepath.FromSlash(cleanSlash))
	absRoot, err := filepath.Abs(workdir)
	if err != nil {
		return "", "", err
	}
	absFull, err := filepath.Abs(full)
	if err != nil {
		return "", "", err
	}
	if absFull != absRoot && !strings.HasPrefix(absFull, absRoot+string(filepath.Separator)) {
		return "", "", fmt.Errorf("path %q escapes workspace", rel)
	}
	return cleanSlash, absFull, nil
}

// insideResolved reports whether path, with every symlink resolved, is inside root
// (resolved too): a link in the workspace must not lead a sync outside it.
func insideResolved(root, path string) bool {
	r, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	return p == r || strings.HasPrefix(p, r+string(filepath.Separator))
}

func (e *Engine) SyncMigrationIgnoredFiles(ctx context.Context, p *Principal, req *sessionv1.SyncMigrationIgnoredFilesRequest) (*sessionv1.SyncMigrationIgnoredFilesResponse, error) {
	if err := requireOwnerPrincipal(p); err != nil {
		return nil, err
	}

	// Mode 1: Export from source session (req.Files is empty).
	if len(req.Files) == 0 {
		srcID := cmp.Or(req.FromSessionId, req.SessionId)
		if srcID == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("from_session_id or session_id is required"))
		}
		sess, err := e.st.Session(srcID)
		if errors.Is(err, store.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("source session not found"))
		}
		if err != nil {
			return nil, err
		}
		_, workdir, _, err := e.sessionRepoAndWorkdir(ctx, sess)
		if err != nil {
			return nil, err
		}
		var out []*sessionv1.SyncedIgnoredFile
		var total int64
		for _, rawPath := range req.Paths {
			rel, full, vErr := validateRelativeWorkspacePath(workdir, rawPath)
			if vErr != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, vErr)
			}
			info, sErr := os.Lstat(full)
			if sErr != nil {
				continue
			}
			if !info.Mode().IsRegular() || !insideResolved(workdir, full) {
				continue
			}
			if info.Size() > migrationIgnoredFileMaxBytes {
				return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("file %s exceeds 10 MiB limit", rel))
			}
			total += info.Size()
			if total > migrationIgnoredTotalMax {
				return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("total ignored files exceed 32 MiB limit"))
			}
			data, rErr := os.ReadFile(full)
			if rErr != nil {
				return nil, connect.NewError(connect.CodeInternal, rErr)
			}
			out = append(out, &sessionv1.SyncedIgnoredFile{
				Path: rel,
				Data: data,
				Mode: uint32(info.Mode().Perm()),
			})
		}
		return &sessionv1.SyncMigrationIgnoredFilesResponse{
			Files:       out,
			SyncedCount: uint32(len(out)),
		}, nil
	}

	// Mode 2: Import into target session (req.Files is non-empty).
	if strings.TrimSpace(req.SessionId) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("session_id is required"))
	}
	unlock := e.lockSession(req.SessionId)
	defer unlock()

	sess, err := e.st.Session(req.SessionId)
	if errors.Is(err, store.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("target session not found"))
	}
	if err != nil {
		return nil, err
	}
	_, workdir, _, err := e.sessionRepoAndWorkdir(ctx, sess)
	if err != nil {
		return nil, err
	}
	syncedPaths := map[string]bool{}
	var count uint32
	for _, f := range req.Files {
		if f == nil {
			continue
		}
		rel, full, vErr := validateRelativeWorkspacePath(workdir, f.Path)
		if vErr != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, vErr)
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		if !insideResolved(workdir, filepath.Dir(full)) {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("path %q leads outside the workspace", rel))
		}
		if st, err := os.Lstat(full); err == nil && !st.Mode().IsRegular() {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%q exists and is not a regular file", rel))
		}
		mode := os.FileMode(f.Mode) & 0o644
		if mode == 0 {
			mode = 0o600
		}
		mode |= 0o600
		tmp := full + ".hermesh-sync.tmp"
		if err := os.WriteFile(tmp, f.Data, mode); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		if err := os.Rename(tmp, full); err != nil {
			_ = os.Remove(tmp)
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		syncedPaths[rel] = true
		count++
	}

	// Update any ENVIRONMENT_MIGRATION divider item to remove the now-synced paths.
	if count > 0 {
		items, _ := e.st.TurnItems(req.SessionId)
		var updatedItems []*sessionv1.TurnItem
		for _, it := range items {
			if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_ENVIRONMENT_MIGRATION && it.Migration != nil && len(it.Migration.SkippedIgnoredFiles) > 0 {
				var remaining []string
				for _, p := range it.Migration.SkippedIgnoredFiles {
					if !syncedPaths[p] {
						remaining = append(remaining, p)
					}
				}
				if len(remaining) != len(it.Migration.SkippedIgnoredFiles) {
					ic := proto.Clone(it).(*sessionv1.TurnItem)
					ic.Migration.SkippedIgnoredFiles = remaining
					if len(remaining) == 0 {
						ic.Migration.IgnoredFilesSynced = true
					}
					ic.UpdatedAt = timestamppb.Now()
					updatedItems = append(updatedItems, ic)
				}
			}
		}
		if len(updatedItems) > 0 {
			events, _ := e.st.Mutate(func(tx *store.Tx) error {
				for _, ic := range updatedItems {
					if err := tx.PutTurnItem(ic); err != nil {
						return err
					}
					if err := tx.AppendEvent(&sessionv1.SessionEvent{
						SessionId: req.SessionId,
						Type:      "item.updated",
						Item:      ic,
					}); err != nil {
						return err
					}
				}
				return nil
			})
			e.publish(events, nil)
		}
	}

	return &sessionv1.SyncMigrationIgnoredFilesResponse{SyncedCount: count}, nil
}
