package kernel

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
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
	// migrationRecordTTL: a migration side that makes no progress for this long expires;
	// active transfers push expires_at forward and are never swept mid-flight.
	// Source sides that have not exported records yet (target cannot have committed) roll
	// back on expiry; once records are exported, an expired source is marked outcome-unknown
	// and stays frozen until the owner reconciles (Finalize or Abort).
	migrationRecordTTL                = 30 * time.Minute
	migrationPostBundleTTL            = 2 * time.Hour
	migrationTouchInterval            = time.Minute
	migrationTouchBytes               = 4 << 20
	migrationMaxCheckpointPerRefBytes = 512 << 10
	migrationMaxCheckpointTotalBytes  = 4 << 20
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

func applyPendingMigration(s *sessionv1.Session, rec *store.MigrationRecord) {
	if s == nil || rec == nil {
		return
	}
	if s.Lineage == nil {
		s.Lineage = &sessionv1.SessionLineage{}
	}
	s.Lineage.PendingMigrationId = rec.MigrationID
	s.Lineage.PendingMigrationTargetMachineId = rec.TargetMachineID
	s.Lineage.PendingMigrationOutcomeUnknown = rec.OutcomeUnknown
}

func (e *Engine) annotatePendingMigration(s *sessionv1.Session) {
	if s == nil {
		return
	}
	if rec, err := e.st.SessionMigration(s.SessionId, store.MigrationSource); err == nil && rec != nil {
		applyPendingMigration(s, rec)
	}
}

func (e *Engine) annotatePendingMigrations(sessions []*sessionv1.Session) {
	if len(sessions) == 0 {
		return
	}
	recs, err := e.st.Migrations()
	if err != nil || len(recs) == 0 {
		return
	}
	bySession := make(map[string]*store.MigrationRecord)
	for _, r := range recs {
		if r.Role == store.MigrationSource {
			bySession[r.SessionID] = r
		}
	}
	if len(bySession) == 0 {
		return
	}
	for _, s := range sessions {
		if rec := bySession[s.GetSessionId()]; rec != nil {
			applyPendingMigration(s, rec)
		}
	}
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

func activeMigrationKey(migrationID string, role store.MigrationRole) string {
	return fmt.Sprintf("%d:%s", role, migrationID)
}

func (e *Engine) enterActiveMigration(migrationID string, role store.MigrationRole) func() {
	key := activeMigrationKey(migrationID, role)
	e.activeMigMu.Lock()
	e.activeMigs[key]++
	e.activeMigMu.Unlock()
	return func() {
		e.activeMigMu.Lock()
		if n := e.activeMigs[key] - 1; n <= 0 {
			delete(e.activeMigs, key)
		} else {
			e.activeMigs[key] = n
		}
		e.activeMigMu.Unlock()
	}
}

func (e *Engine) isMigrationActive(migrationID string, role store.MigrationRole) bool {
	e.activeMigMu.Lock()
	defer e.activeMigMu.Unlock()
	return e.activeMigs[activeMigrationKey(migrationID, role)] > 0
}

func (e *Engine) hasActiveTargetMigration() bool {
	prefix := fmt.Sprintf("%d:", store.MigrationTarget)
	e.activeMigMu.Lock()
	defer e.activeMigMu.Unlock()
	for k, n := range e.activeMigs {
		if n > 0 && strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

func (e *Engine) activeMigrationIDs() []string {
	e.activeMigMu.Lock()
	defer e.activeMigMu.Unlock()
	var ids []string
	for k, n := range e.activeMigs {
		if n <= 0 {
			continue
		}
		if _, id, ok := strings.Cut(k, ":"); ok && id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// putMigration inserts or replaces rec with a fresh expiry (used at creation time).
func (e *Engine) putMigration(rec *store.MigrationRecord) error {
	rec.ExpiresAt = time.Now().Add(migrationRecordTTL)
	_, err := e.st.Mutate(func(tx *store.Tx) error { return tx.PutMigration(rec) })
	return err
}

// touchMigration refreshes expires_at only if the record still exists, so a concurrent
// AbortSessionMigration can never be resurrected by an in-flight streaming renewal.
func (e *Engine) touchMigration(migrationID string, role store.MigrationRole, ttl time.Duration) (bool, error) {
	var updated bool
	_, err := e.st.Mutate(func(tx *store.Tx) error {
		var uErr error
		updated, uErr = tx.TouchMigration(migrationID, role, time.Now().Add(ttl))
		return uErr
	})
	return updated, err
}

// updateMigration persists state transitions on an existing record without re-inserting
// one already deleted by a concurrent Abort or Finalize.
func (e *Engine) updateMigration(rec *store.MigrationRecord, ttl time.Duration) (bool, error) {
	rec.ExpiresAt = time.Now().Add(ttl)
	var updated bool
	_, err := e.st.Mutate(func(tx *store.Tx) error {
		var uErr error
		updated, uErr = tx.UpdateMigration(rec)
		return uErr
	})
	return updated, err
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
// brought, any partial upload, and any worktree/branch created before a crash go.
func (e *Engine) rollbackTarget(ctx context.Context, rec *store.MigrationRecord) {
	if rec.IsGit && rec.RepoPath != "" {
		wt := rec.RestoredWorktree
		if wt == "" && rec.SessionID != "" {
			wt = e.vcs.ExistingWorktreePath(rec.RepoPath, rec.SessionID)
		}
		if wt != "" {
			_ = e.vcs.RemoveWorktree(ctx, rec.RepoPath, wt)
		}
		if rec.CreatedBranch != "" {
			vcs.DeleteLocalBranch(ctx, rec.RepoPath, rec.CreatedBranch)
		}
		vcs.DeleteMigrationRef(ctx, rec.RepoPath, rec.MigrationID)
		_ = e.vcs.RemoveCheckpoints(ctx, rec.RepoPath, rec.SessionID)
	}
	if dir, err := e.migrationsDir(); err == nil {
		_ = os.Remove(filepath.Join(dir, migrationFileName(rec.MigrationID, ".in.bundle")))
	}
	_, _ = e.st.Mutate(func(tx *store.Tx) error { return tx.DeleteMigration(rec.MigrationID, store.MigrationTarget) })
}

// unusedMigrationFiles lists the files in <DataDir>/migrations/ (such as .bundle,
// .in.bundle, or blob-*) that no transfer in this process is using. The files are read
// before the transfers, so that one starting meanwhile is not missed.
func (e *Engine) unusedMigrationFiles() []string {
	entries, err := os.ReadDir(filepath.Join(e.cfg.DataDir, "migrations"))
	if err != nil {
		return nil
	}
	activeTarget := e.hasActiveTargetMigration()
	var activePrefixes []string
	for _, id := range e.activeMigrationIDs() {
		activePrefixes = append(activePrefixes, migrationFileName(id, "."))
	}
	var names []string
	for _, ent := range entries {
		name := ent.Name()
		if activeTarget && strings.HasPrefix(name, "blob-") {
			continue
		}
		if !slices.ContainsFunc(activePrefixes, func(pfx string) bool { return strings.HasPrefix(name, pfx) }) {
			names = append(names, name)
		}
	}
	return names
}

// sweepOrphanMigrationFiles removes those of files, left over from a previous crash,
// that are not referenced by any live migration record.
func (e *Engine) sweepOrphanMigrationFiles(files []string, live []*store.MigrationRecord) {
	keep := map[string]bool{}
	for _, rec := range live {
		if rec.BundlePath != "" {
			keep[filepath.Base(rec.BundlePath)] = true
		}
		if rec.Role == store.MigrationTarget {
			keep[migrationFileName(rec.MigrationID, ".in.bundle")] = true
		}
	}
	for _, name := range files {
		if !keep[name] {
			_ = os.Remove(filepath.Join(e.cfg.DataDir, "migrations", name))
		}
	}
}

// sweepMigrations cleans up migration sides that expired without progress before now,
// plus any orphaned files left in migrations/ by a crash. Active transfers in this
// process are skipped. A source side that has not yet exported session records cannot
// have committed on the target and rolls back cleanly; once records were exported, the
// target may have committed so the source is marked outcome-unknown and stays frozen
// until the owner reconciles (Finalize or Abort).
func (e *Engine) sweepMigrations(now time.Time) {
	// Before the records: a transfer that ends in between has written its record by
	// then, so its file is either in use here or referenced there.
	files := e.unusedMigrationFiles()
	recs, err := e.st.Migrations()
	if err != nil {
		return
	}
	var surviving []*store.MigrationRecord
	for _, rec := range recs {
		if rec.ExpiresAt.After(now) || e.isMigrationActive(rec.MigrationID, rec.Role) {
			surviving = append(surviving, rec)
			continue
		}
		if rec.Role == store.MigrationSource {
			if !rec.Exported {
				e.log.Info("rolling back expired pre-export session migration source", "migration_id", rec.MigrationID, "session_id", rec.SessionID)
				unlock := e.lockSession(rec.SessionID)
				e.rollbackSource(e.bgCtx, rec)
				unlock()
				continue
			}
			if !rec.OutcomeUnknown {
				e.log.Warn("session migration source timed out after export; keeping session frozen until owner reconciles", "migration_id", rec.MigrationID, "session_id", rec.SessionID)
				rec.OutcomeUnknown = true
				_, _ = e.st.Mutate(func(tx *store.Tx) error {
					_, uErr := tx.UpdateMigration(rec)
					return uErr
				})
			}
			surviving = append(surviving, rec)
			continue
		}
		e.log.Info("rolling back expired session migration target", "migration_id", rec.MigrationID, "session_id", rec.SessionID)
		e.rollbackTarget(e.bgCtx, rec)
	}
	e.sweepOrphanMigrationFiles(files, surviving)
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

// canReadBlob reports whether p may read the stored content digest names.
// A person a session is shared with reads only what that session refers to:
// the content store is the whole machine's, and a digest alone says nothing
// of whose it is.
func (e *Engine) canReadBlob(p *Principal, digest string) bool {
	if p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_PERSON {
		return true
	}
	if !store.IsValidBlobDigest(digest) {
		return false
	}
	for _, id := range p.allowedSessionIDs() {
		proj, err := e.st.Projection(id)
		if err != nil || proj == nil || !p.canViewSession(proj.Session) {
			continue
		}
		if slices.Contains(e.sessionBlobDigests(proj), digest) || (proposalsUse(proj.Proposals, digest) && e.hasPersonUpload(digest)) {
			return true
		}
	}
	return false
}

// proposalsUse reports whether a message waiting for the owner, which
// everyone in the session sees, attaches digest.
func proposalsUse(props []*sessionv1.MessageProposal, digest string) bool {
	for _, q := range props {
		for _, a := range q.Attachments {
			if a.GetBlobSha256() == digest {
				return true
			}
		}
		for _, ans := range q.Answers {
			for _, a := range ans.GetAttachments() {
				if a.GetBlobSha256() == digest {
					return true
				}
			}
		}
	}
	return false
}

// sessionBlobDigests is the stored content a session refers to.
func (e *Engine) sessionBlobDigests(proj *sessionv1.SessionProjection) []string {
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
	for _, req := range proj.Requests {
		for _, qid := range slices.Sorted(maps.Keys(req.GetResolvedAnswers())) {
			for _, a := range req.GetResolvedAnswers()[qid].GetAttachments() {
				addDigest(a.GetBlobSha256())
			}
		}
	}
	for _, d := range e.st.SessionTurnImageDigests(proj.GetSession().GetSessionId()) {
		addDigest(d)
	}
	return digests
}

func (e *Engine) collectSessionBlobsAndHistoryBytes(sessionID string) ([]*sessionv1.MigrationBlobMeta, uint64) {
	proj, err := e.st.Projection(sessionID)
	if err != nil || proj == nil {
		return nil, 0
	}
	historyBytes := uint64(proto.Size(proj))
	digests := e.sessionBlobDigests(proj)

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

	if sess.ProjectId == ScratchProjectID {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("only sessions in a git repository can be moved; sessions without a project cannot be moved yet"))
	}
	if IsGroupSession(sess) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("a project group's session cannot be moved to another machine yet"))
	}
	repoPath, workdir, isGit, err := e.sessionRepoAndWorkdir(ctx, sess)
	if err != nil {
		return nil, err
	}
	if !isGit {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("only sessions in a git repository can be moved; this project folder is not a git repository"))
	}
	// An in-place session edits the project folder directly: if the folder was switched
	// to another branch, its current HEAD and uncommitted files belong to that branch,
	// not this session. Refuse rather than moving another branch under this session's name.
	mode := cmp.Or(sess.Workspace, sess.GetWorkspaceStrategy().GetMode())
	if mode == identityv1.Workspace_WORKSPACE_IN_PLACE {
		if wantBranch := strings.TrimSpace(cmp.Or(sess.GetWorkspaceStrategy().GetBranch(), sess.Branch)); wantBranch != "" {
			if curBranch := vcs.CurrentBranch(ctx, workdir); curBranch != wantBranch {
				return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("project folder is currently on branch %q, not the session's branch %q; switch back to %q before moving", cmp.Or(curBranch, "detached HEAD"), wantBranch, wantBranch))
			}
		}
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
		SrcPlatform:      vcs.HostPlatform(),
		SrcWorkdir:       workdir,
	}
	rec := &store.MigrationRecord{
		MigrationID:     req.MigrationId,
		Role:            store.MigrationSource,
		SessionID:       req.SessionId,
		RepoPath:        repoPath,
		Workdir:         workdir,
		IsGit:           isGit,
		TargetMachineID: strings.TrimSpace(req.TargetMachineId),
		ExcludePaths:    slices.Clone(req.ExcludePaths),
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
	// Mark this migration active while creating the snapshot & bundle so
	// sweepOrphanMigrationFiles does not remove the bundle (or its .lock file) before
	// the DB record is written.
	defer e.enterActiveMigration(req.MigrationId, store.MigrationSource)()
	snap, snapErr := vcs.CreateMigrationSnapshot(ctx, workdir, req.MigrationId, req.SessionId, req.ExcludePaths)
	if snapErr != nil {
		return nil, connect.NewError(connect.CodeInternal, snapErr)
	}
	keptCheckpoints := vcs.FilterMigrationCheckpoints(
		ctx, workdir, snap.SnapshotRef, snap.CheckpointRefs, req.HaveOids, req.ExcludePaths,
		migrationMaxCheckpointPerRefBytes, migrationMaxCheckpointTotalBytes,
	)
	dir, err := e.migrationsDir()
	if err != nil {
		vcs.DeleteMigrationRef(ctx, workdir, req.MigrationId)
		return nil, err
	}
	bundlePath := filepath.Join(dir, migrationFileName(req.MigrationId, ".bundle"))
	n, sum, bErr := vcs.CreateMigrationBundle(ctx, workdir, bundlePath, append([]string{snap.SnapshotRef}, keptCheckpoints...), req.HaveOids)
	if bErr != nil {
		vcs.DeleteMigrationRef(ctx, workdir, req.MigrationId)
		_ = os.Remove(bundlePath)
		if errors.Is(bErr, vcs.ErrShallowSource) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, bErr)
		}
		return nil, connect.NewError(connect.CodeInternal, bErr)
	}
	rec.SnapshotRef = snap.SnapshotRef
	rec.CheckpointRefs = keptCheckpoints
	rec.BundlePath = bundlePath
	rec.BundleBytes = n
	rec.BundleSHA256 = sum
	rec.Upstream = vcs.BranchUpstream(ctx, workdir, snap.Branch)
	rec.SkippedIgnoredFiles = slices.Clone(scan.SkippedIgnoredFiles)
	// From here the session is frozen: nothing it does now would be in either copy.
	if err := e.putMigration(rec); err != nil {
		vcs.DeleteMigrationRef(ctx, workdir, req.MigrationId)
		_ = os.Remove(bundlePath)
		return nil, err
	}
	resp.SnapshotRef = snap.SnapshotRef
	resp.Branch = snap.Branch
	resp.HeadOid = snap.HeadOID
	resp.CheckpointRefs = keptCheckpoints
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

	if req.TargetProjectId == ScratchProjectID {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("only sessions in a git repository can be moved; sessions without a project cannot be moved yet"))
	}
	ws, err := e.st.Workspace(req.TargetProjectId)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("target project %q not found on this machine", req.TargetProjectId))
	}
	targetPath := ws.Path
	if !req.IsGitRepo || !vcs.IsGitRepo(ctx, targetPath) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("target project %q is not a git repository", req.TargetProjectId))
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
		TargetPlatform:        vcs.HostPlatform(),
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
	defer e.enterActiveMigration(rec.MigrationID, store.MigrationSource)()
	if ok, err := e.touchMigration(rec.MigrationID, store.MigrationSource, migrationRecordTTL); err != nil {
		return err
	} else if !ok {
		return connect.NewError(connect.CodeAborted, errors.New("migration was cancelled"))
	}
	f, err := os.Open(rec.BundlePath)
	if err != nil {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("migration bundle is gone: %w", err))
	}
	defer f.Close()
	buf := make([]byte, vcs.MigrationChunkSize)
	first := true
	lastTouch := time.Now()
	var sinceTouch uint64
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
			sinceTouch += uint64(n)
			if sinceTouch >= migrationTouchBytes || time.Since(lastTouch) >= migrationTouchInterval {
				_, _ = e.touchMigration(rec.MigrationID, store.MigrationSource, migrationRecordTTL)
				lastTouch = time.Now()
				sinceTouch = 0
			}
		}
		if errors.Is(rErr, io.EOF) {
			rec.BundleSent = true
			_, _ = e.updateMigration(rec, migrationPostBundleTTL)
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
	defer e.enterActiveMigration(rec.MigrationID, store.MigrationTarget)()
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
	if ok, err := e.touchMigration(rec.MigrationID, store.MigrationTarget, migrationRecordTTL); err != nil {
		return nil, err
	} else if !ok {
		return nil, connect.NewError(connect.CodeAborted, errors.New("migration was cancelled"))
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
	lastTouch := time.Now()
	var sinceTouch uint64
	write := func(b []byte) error {
		got += uint64(len(b))
		if got > declared {
			return connect.NewError(connect.CodeDataLoss, errors.New("more git data arrived than was declared"))
		}
		h.Write(b)
		if _, err := f.Write(b); err != nil {
			return err
		}
		sinceTouch += uint64(len(b))
		if sinceTouch >= migrationTouchBytes || time.Since(lastTouch) >= migrationTouchInterval {
			_, _ = e.touchMigration(rec.MigrationID, store.MigrationTarget, migrationRecordTTL)
			lastTouch = time.Now()
			sinceTouch = 0
		}
		return nil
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
	if ok, err := e.updateMigration(rec, migrationRecordTTL); err != nil {
		return nil, err
	} else if !ok {
		return nil, connect.NewError(connect.CodeAborted, errors.New("migration was cancelled"))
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
	defer e.enterActiveMigration(rec.MigrationID, store.MigrationSource)()
	// Once records begin leaving the source, the target may commit at any moment:
	// mark Exported so expiry will never self-unfreeze the source.
	rec.Exported = true
	rec.OutcomeUnknown = false
	if ok, err := e.updateMigration(rec, migrationRecordTTL); err != nil {
		return err
	} else if !ok {
		return connect.NewError(connect.CodeAborted, errors.New("migration was cancelled"))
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
		SrcPlatform:   vcs.HostPlatform(),
		SrcWorkdir:    rec.Workdir,
		SnapshotRef:   rec.SnapshotRef,
		Branch:        proj.Session.GetWorkspaceStrategy().GetBranch(),
		Session:       proj.Session,
		AllowRuleKeys: allowKeys,
		Upstream:      rec.Upstream,
	}
	if err := send(&sessionv1.SessionRecordChunk{Payload: &sessionv1.SessionRecordChunk_Envelope{Envelope: env}}); err != nil {
		return err
	}

	// Only export checkpoints whose git tree refs actually travelled in the bundle.
	keptOrdinals := map[uint32]bool{}
	for _, ref := range rec.CheckpointRefs {
		if idx := strings.LastIndex(ref, "/"); idx >= 0 {
			if n, pErr := strconv.ParseUint(ref[idx+1:], 10, 32); pErr == nil {
				keptOrdinals[uint32(n)] = true
			}
		}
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
		if c.GitTreeOid != "" && !keptOrdinals[c.RunOrdinal] {
			continue
		}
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
		_, _ = e.touchMigration(rec.MigrationID, store.MigrationSource, migrationRecordTTL)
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
	defer e.enterActiveMigration(rec.MigrationID, store.MigrationTarget)()
	if rec.TargetProjectID == ScratchProjectID || !rec.IsGit {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("only sessions in a git repository can be moved; sessions without a project cannot be moved yet"))
	}
	if !rec.Fetched {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the session's git data has not arrived"))
	}
	if ok, err := e.touchMigration(rec.MigrationID, store.MigrationTarget, migrationRecordTTL); err != nil {
		return nil, err
	} else if !ok {
		return nil, connect.NewError(connect.CodeAborted, errors.New("migration was cancelled"))
	}
	newSessionID := rec.SessionID
	targetProjectID := rec.TargetProjectID
	dir, err := e.migrationsDir()
	if err != nil {
		return nil, err
	}

	inFlight := map[string]*incomingBlob{}
	defer func() {
		for _, b := range inFlight {
			_ = b.f.Close()
			_ = os.Remove(b.f.Name())
		}
	}()
	records := &sessionv1.MigrationRecordBatch{}
	lastTouch := time.Now()
	var sinceTouch uint64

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
				sinceTouch += uint64(len(b.Data))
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
		}
		if sinceTouch >= migrationTouchBytes || time.Since(lastTouch) >= migrationTouchInterval {
			_, _ = e.touchMigration(rec.MigrationID, store.MigrationTarget, migrationRecordTTL)
			lastTouch = time.Now()
			sinceTouch = 0
		}
	}

	oldSessionID := env.Session.SessionId
	if env.SnapshotRef == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("only sessions in a git repository can be moved"))
	}
	// Rename an unpushed hermesh/<old> branch to hermesh/<new>; if the branch was pushed
	// with an upstream (e.g. an open PR), keep its original name and restore its upstream.
	preferred := cmp.Or(env.Branch, rec.PreferredBranch, env.Session.GetWorkspaceStrategy().GetBranch())
	hasDedicatedUpstream := env.Upstream != "" && strings.HasSuffix(env.Upstream, "/"+preferred)
	if preferred == "hermesh/"+oldSessionID && !hasDedicatedUpstream {
		preferred = "hermesh/" + newSessionID
	}
	restoredWorktree, restoredBranch, createdBranch, rErr := vcs.RestoreMigrationWorktree(ctx, e.vcs, rec.RepoPath, newSessionID, env.MigrationId, preferred)
	if rErr != nil {
		return nil, connect.NewError(connect.CodeInternal, rErr)
	}
	// Record the restored worktree (and any newly created branch) before committing the
	// database transaction so a crash before commit is cleaned up by rollbackTarget.
	rec.RestoredWorktree = restoredWorktree
	if createdBranch {
		rec.CreatedBranch = restoredBranch
	}
	if ok, uErr := e.updateMigration(rec, migrationRecordTTL); uErr != nil || !ok {
		_ = e.vcs.RemoveWorktree(context.Background(), rec.RepoPath, restoredWorktree)
		if createdBranch && restoredBranch != "" {
			vcs.DeleteLocalBranch(context.Background(), rec.RepoPath, restoredBranch)
		}
		if uErr != nil {
			return nil, uErr
		}
		return nil, connect.NewError(connect.CodeAborted, errors.New("migration was cancelled"))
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
	// The snapshot was restored into an isolated worktree, so the session must run in
	// worktree mode on the target even if it originated from an in-place project.
	newSess.Workspace = identityv1.Workspace_WORKSPACE_WORKTREE
	newSess.WorkspaceStrategy.Mode = identityv1.Workspace_WORKSPACE_WORKTREE
	newSess.WorkspaceStrategy.WorktreePath = restoredWorktree
	newSess.WorkspaceStrategy.ArchiveCleanupPending = false
	newSess.WorkspaceStrategy.WorktreeKept = false
	if restoredBranch != "" {
		newSess.WorkspaceStrategy.Branch = restoredBranch
		newSess.Branch = restoredBranch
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
	newSess.Lineage.PendingMigrationId = ""
	newSess.Lineage.PendingMigrationTargetMachineId = ""
	newSess.Lineage.PendingMigrationOutcomeUnknown = false
	newSess.Lineage.MigratedFromRunCount = uint32(len(records.Runs))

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
	remapCheckpoint := func(id string) string {
		if id == "" {
			return ""
		}
		return cpIDs[id] // omitted checkpoints become "" rather than dangling old IDs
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
			rc.CheckpointId = remapCheckpoint(r.CheckpointId)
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
			ic.CheckpointId = remapCheckpoint(it.CheckpointId)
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
		if existed, err := tx.DeleteMigrationRows(env.MigrationId, store.MigrationTarget); err != nil {
			return err
		} else if !existed {
			return connect.NewError(connect.CodeAborted, errors.New("migration was cancelled"))
		}
		return tx.PutReceipt(cmdID, "CommitSessionMigration", resp)
	})
	if mutErr != nil {
		if restoredWorktree != "" {
			_ = e.vcs.RemoveWorktree(context.Background(), rec.RepoPath, restoredWorktree)
		}
		if createdBranch && restoredBranch != "" {
			vcs.DeleteLocalBranch(context.Background(), rec.RepoPath, restoredBranch)
		}
		return nil, connect.NewError(connect.CodeInternal, mutErr)
	}
	// Configure branch upstream (and best-effort fetch) only after the DB commit and
	// receipt are durable, so a slow remote can never race with AbortSessionMigration.
	if env.Upstream != "" {
		vcs.SetBranchUpstream(ctx, rec.RepoPath, restoredWorktree, restoredBranch, env.Upstream)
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
	if rec == nil {
		if sess.ActiveRunId != "" || sess.PendingRequestId != "" || sess.ActiveBackgroundCount > 0 {
			unlock()
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("session is running; finalize it once the turn ends"))
		}
		if req.ExpectedRunCount > 0 {
			if runs, rErr := e.st.Runs(req.SessionId); rErr == nil && uint32(len(runs)) > req.ExpectedRunCount {
				unlock()
				return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("source session has %d turns (target started with %d); refusing to archive diverged session", len(runs), req.ExpectedRunCount))
			}
		}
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
	// If skipped large files or git-ignored files (like .env) stayed only on this machine,
	// keep the source worktree instead of auto-deleting them after 24 h; the owner can
	// still release it manually in Storage settings.
	hasLeftBehindFiles := rec != nil && (len(rec.ExcludePaths) > 0 || len(rec.SkippedIgnoredFiles) > 0)
	if hasLeftBehindFiles {
		sess.WorkspaceStrategy.ArchiveCleanupPending = false
		sess.WorkspaceStrategy.WorktreeKept = true
	} else {
		sess.WorkspaceStrategy.ArchiveCleanupPending = true
		sess.WorkspaceStrategy.WorktreeKept = false
	}
	if sess.Lineage == nil {
		sess.Lineage = &sessionv1.SessionLineage{}
	}
	sess.Lineage.MigratedToSessionId = req.MigratedToSessionId
	sess.Lineage.MigratedToMachineId = req.MigratedToMachineId
	sess.Lineage.PendingMigrationId = ""
	sess.Lineage.PendingMigrationTargetMachineId = ""
	sess.Lineage.PendingMigrationOutcomeUnknown = false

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
	if !hasLeftBehindFiles {
		e.scheduleArchiveCleanup(req.SessionId, migrationWorktreeCleanupTTL)
	}
	e.publish(events, nil)
	return &sessionv1.FinalizeSessionMigrationResponse{}, nil
}

// AbortSessionMigration undoes whichever side of the migration this machine holds. A
// target that already committed it undoes nothing and says so. When migration_id is
// omitted and session_id is set, any active/stuck source migration for that session is aborted.
func (e *Engine) AbortSessionMigration(ctx context.Context, p *Principal, req *sessionv1.AbortSessionMigrationRequest) (*sessionv1.AbortSessionMigrationResponse, error) {
	if err := requireOwnerPrincipal(p); err != nil {
		return nil, err
	}
	migID := strings.TrimSpace(req.MigrationId)
	sessID := strings.TrimSpace(req.SessionId)
	if migID == "" && sessID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("migration_id or session_id is required"))
	}
	var srcRec *store.MigrationRecord
	if migID != "" {
		srcRec, _ = e.st.Migration(migID, store.MigrationSource)
	} else if sessID != "" {
		srcRec, _ = e.st.SessionMigration(sessID, store.MigrationSource)
	}
	if srcRec != nil {
		unlock := e.lockSession(srcRec.SessionID)
		e.rollbackSource(ctx, srcRec)
		unlock()
	}
	if migID != "" {
		// Serialize with CommitSessionMigration for the same migration_id so Abort
		// never reports "not committed" while Commit is still writing to SQLite.
		defer e.lockCommand("migrate:" + migID)()
		var committed sessionv1.CommitSessionMigrationResponse
		if ok, _ := e.st.GetReceipt("migrate:"+migID, "CommitSessionMigration", &committed); ok {
			return &sessionv1.AbortSessionMigrationResponse{CommittedSessionId: committed.GetSession().GetSessionId()}, nil
		}
		if rec, err := e.st.Migration(migID, store.MigrationTarget); err == nil {
			e.rollbackTarget(ctx, rec)
		}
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
	// Only paths explicitly recorded as skipped ignored files on this session's
	// migration divider — AND genuinely git-ignored & untracked on this worktree —
	// may be written by ignored-file sync.
	items, _ := e.st.TurnItems(req.SessionId)
	allowedPaths := map[string]bool{}
	for _, it := range items {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_ENVIRONMENT_MIGRATION && it.Migration != nil {
			for _, p := range it.Migration.SkippedIgnoredFiles {
				if norm, _, vErr := validateRelativeWorkspacePath(workdir, p); vErr == nil {
					allowedPaths[norm] = true
				}
			}
		}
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
		if !allowedPaths[rel] {
			return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("file %q was not recorded as a skipped ignored file for this migration", rel))
		}
		if !vcs.IsIgnoredUntrackedPath(ctx, workdir, rel) {
			return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("file %q is tracked or not git-ignored on target", rel))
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
