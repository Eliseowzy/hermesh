package kernel

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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
	migrationHardLimitBytes      uint64 = 256 << 20 // 256 MiB max dirty/untracked payload
	migrationMinReserveBytes     uint64 = 256 << 20 // 256 MiB free space reserve on target
	migrationSourceHeadroomBytes uint64 = 64 << 20  // 64 MiB free space reserve on source
	migrationIgnoredFileMaxBytes int64  = 10 << 20  // 10 MiB max per on-demand ignored file
	migrationIgnoredTotalMax     int64  = 32 << 20  // 32 MiB max total per on-demand sync
	migrationBlobChunkBytes             = 64 * 1024 // 64 KiB streaming chunk size
	migrationWorktreeCleanupTTL         = 24 * time.Hour
)

type migrationSourceState struct {
	MigrationID    string
	SessionID      string
	RepoPath       string
	Workdir        string
	SnapshotRef    string
	CheckpointRefs []string
	ExcludePaths   []string
	IsGit          bool
}

type migrationTargetState struct {
	MigrationID       string
	TargetProjectID   string
	TargetRepoPath    string
	NewSessionID      string
	IsGit             bool
	PreferredBranch   string
	CaseInsensitiveFS bool
}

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
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("session was migrated to %s on %s", toID, toMachine))
	}
	return connect.NewError(connect.CodeFailedPrecondition, errors.New("session was migrated to another machine"))
}

func (e *Engine) diskFreeBytes(path string) (uint64, bool) {
	if e.cfg.DiskFree == nil || strings.TrimSpace(path) == "" {
		return 0, false
	}
	return e.cfg.DiskFree(path)
}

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
		// Worktree may already have been released; fall back to repoPath.
		workdir = ws.Path
	}
	return repoPath, workdir, vcs.IsGitRepo(ctx, workdir), nil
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
	if sess.Status == sessionv1.SessionStatus_SESSION_STATUS_MIGRATED {
		return nil, migratedSessionError(sess)
	}
	if !req.DryRun {
		switch sess.Status {
		case sessionv1.SessionStatus_SESSION_STATUS_RUNNING,
			sessionv1.SessionStatus_SESSION_STATUS_PREPARING,
			sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT:
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("session is currently running; wait for the turn to finish or interrupt first"))
		}
	}

	e.mu.Lock()
	if existing, ok := e.migrating[req.SessionId]; ok && existing != req.MigrationId {
		e.mu.Unlock()
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("session already has an active migration"))
	}
	if !req.DryRun {
		e.migrating[req.SessionId] = req.MigrationId
	}
	e.mu.Unlock()

	releaseOnErr := func() {
		if !req.DryRun {
			e.mu.Lock()
			if e.migrating[req.SessionId] == req.MigrationId {
				delete(e.migrating, req.SessionId)
			}
			delete(e.migrationSources, req.MigrationId)
			e.mu.Unlock()
		}
	}

	repoPath, workdir, isGit, err := e.sessionRepoAndWorkdir(ctx, sess)
	if err != nil {
		releaseOnErr()
		return nil, err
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

	if isGit {
		scan, sErr := vcs.ScanWorktreeForMigration(ctx, workdir, req.ExcludePaths)
		if sErr != nil {
			releaseOnErr()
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
			resp.LargeFiles = append(resp.LargeFiles, &sessionv1.MigrationFileInfo{
				Path:      lf.Path,
				SizeBytes: lf.SizeBytes,
			})
		}

		if !req.DryRun {
			if scan.HasConflicts {
				releaseOnErr()
				return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("workspace has unresolved merge or rebase conflicts; resolve them before migrating"))
			}
			if hasSrcFree && srcFree < scan.DirtyBytes+migrationSourceHeadroomBytes {
				releaseOnErr()
				return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("insufficient disk space on source machine to create migration snapshot"))
			}
			snap, snapErr := vcs.CreateMigrationSnapshot(ctx, workdir, req.MigrationId, req.SessionId, req.ExcludePaths)
			if snapErr != nil {
				releaseOnErr()
				return nil, connect.NewError(connect.CodeInternal, snapErr)
			}
			resp.SnapshotRef = snap.SnapshotRef
			resp.Branch = snap.Branch
			resp.HeadOid = snap.HeadOID
			resp.CheckpointRefs = snap.CheckpointRefs
			resp.HasCaseCollision = snap.HasCaseCollision
			resp.CaseCollisionDetail = snap.CaseCollisionDetail

			e.mu.Lock()
			e.migrationSources[req.MigrationId] = &migrationSourceState{
				MigrationID:    req.MigrationId,
				SessionID:      req.SessionId,
				RepoPath:       repoPath,
				Workdir:        workdir,
				SnapshotRef:    snap.SnapshotRef,
				CheckpointRefs: snap.CheckpointRefs,
				ExcludePaths:   slices.Clone(req.ExcludePaths),
				IsGit:          true,
			}
			e.mu.Unlock()
		}
	} else {
		dirtyBytes, fileCount, largeFiles, sErr := scanNonGitDir(workdir, req.ExcludePaths)
		if sErr != nil {
			releaseOnErr()
			return nil, connect.NewError(connect.CodeInternal, sErr)
		}
		resp.DirtyBytes = dirtyBytes
		resp.UntrackedFileCount = fileCount
		resp.LargeFiles = largeFiles
		if !req.DryRun {
			e.mu.Lock()
			e.migrationSources[req.MigrationId] = &migrationSourceState{
				MigrationID:  req.MigrationId,
				SessionID:    req.SessionId,
				Workdir:      workdir,
				ExcludePaths: slices.Clone(req.ExcludePaths),
				IsGit:        false,
			}
			e.mu.Unlock()
		}
	}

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

	var missing []string
	for _, b := range req.Blobs {
		if b == nil || b.Sha256 == "" {
			continue
		}
		if _, err := os.Stat(e.st.BlobPath(b.Sha256)); err != nil {
			missing = append(missing, b.Sha256)
		}
	}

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

	var infoRefs []byte
	if req.IsGitRepo {
		var err error
		infoRefs, err = vcs.AdvertiseReceivePack(ctx, targetPath)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
	}

	probeDir := targetPath
	if probeDir == "" {
		probeDir = e.cfg.DataDir
	}
	caseInsensitive := vcs.IsCaseInsensitiveFS(probeDir)

	e.mu.Lock()
	var newSessionID string
	if existing := e.migrationTargets[req.MigrationId]; existing != nil && existing.NewSessionID != "" {
		newSessionID = existing.NewSessionID
	} else {
		newSessionID = e.newSessionID()
	}
	e.migrationTargets[req.MigrationId] = &migrationTargetState{
		MigrationID:       req.MigrationId,
		TargetProjectID:   req.TargetProjectId,
		TargetRepoPath:    targetPath,
		NewSessionID:      newSessionID,
		IsGit:             req.IsGitRepo,
		PreferredBranch:   req.PreferredBranch,
		CaseInsensitiveFS: caseInsensitive,
	}
	e.mu.Unlock()

	return &sessionv1.PrepareMigrationTargetResponse{
		TargetProjectId:       req.TargetProjectId,
		NewSessionId:          newSessionID,
		GitInfoRefs:           infoRefs,
		MissingBlobSha256S:    missing,
		TargetFreeBudgetBytes: targetBudget,
		DiskFreeBytes:         freeBytes,
		DiskRequiredBytes:     diskRequired,
		DiskInsufficient:      diskInsufficient,
		CaseInsensitiveFs:     caseInsensitive,
		TargetPlatform:        goruntime.GOOS + "/" + goruntime.GOARCH,
	}, nil
}

func (e *Engine) GitSendPack(ctx context.Context, p *Principal, req *sessionv1.GitSendPackRequest, send func(*sessionv1.GitWireChunk) error) error {
	if err := requireOwnerPrincipal(p); err != nil {
		return err
	}
	if strings.TrimSpace(req.MigrationId) == "" || len(req.Refspecs) == 0 {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("migration_id and refspecs are required"))
	}

	e.mu.Lock()
	src := e.migrationSources[req.MigrationId]
	e.mu.Unlock()

	var repoPath string
	if src != nil {
		repoPath = src.RepoPath
	} else if req.SessionId != "" {
		sess, err := e.st.Session(req.SessionId)
		if err != nil {
			return connect.NewError(connect.CodeNotFound, errors.New("session not found"))
		}
		rp, _, _, rErr := e.sessionRepoAndWorkdir(ctx, sess)
		if rErr != nil {
			return rErr
		}
		repoPath = rp
	}
	if repoPath == "" {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("migration snapshot not prepared"))
	}

	return vcs.StreamGitSendPack(ctx, repoPath, req.TargetInfoRefs, req.Refspecs, func(chunk []byte) error {
		return send(&sessionv1.GitWireChunk{
			MigrationId: req.MigrationId,
			Data:        chunk,
		})
	})
}

func (e *Engine) GitReceivePack(ctx context.Context, p *Principal, recv func() (*sessionv1.GitWireChunk, error)) (*sessionv1.GitReceivePackResponse, error) {
	if err := requireOwnerPrincipal(p); err != nil {
		return nil, err
	}
	first, err := recv()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return &sessionv1.GitReceivePackResponse{}, nil
		}
		return nil, err
	}
	migrationID := first.GetMigrationId()
	targetProjectID := first.GetTargetProjectId()

	e.mu.Lock()
	tgt := e.migrationTargets[migrationID]
	e.mu.Unlock()

	var repoPath string
	if tgt != nil {
		repoPath = tgt.TargetRepoPath
	} else if targetProjectID != "" {
		ws, wErr := e.st.Workspace(targetProjectID)
		if wErr != nil {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("target project %q not found", targetProjectID))
		}
		repoPath = ws.Path
	}
	if repoPath == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("migration target not prepared"))
	}

	pr, pw := io.Pipe()
	var totalBytes uint64
	go func() {
		defer pw.Close()
		if len(first.Data) > 0 {
			totalBytes += uint64(len(first.Data))
			if _, wErr := pw.Write(first.Data); wErr != nil {
				return
			}
		}
		for {
			chunk, rErr := recv()
			if errors.Is(rErr, io.EOF) {
				return
			}
			if rErr != nil {
				_ = pw.CloseWithError(rErr)
				return
			}
			if len(chunk.Data) > 0 {
				totalBytes += uint64(len(chunk.Data))
				if _, wErr := pw.Write(chunk.Data); wErr != nil {
					return
				}
			}
		}
	}()

	received, err := vcs.ApplyGitReceivePack(ctx, repoPath, pr)
	if err != nil {
		_ = pr.Close()
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if received > totalBytes {
		totalBytes = received
	}
	return &sessionv1.GitReceivePackResponse{BytesReceived: totalBytes}, nil
}

func (e *Engine) ExportSessionRecords(ctx context.Context, p *Principal, req *sessionv1.ExportSessionRecordsRequest, send func(*sessionv1.SessionRecordChunk) error) error {
	if err := requireOwnerPrincipal(p); err != nil {
		return err
	}
	if strings.TrimSpace(req.SessionId) == "" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("session_id is required"))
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

	e.mu.Lock()
	src := e.migrationSources[req.MigrationId]
	e.mu.Unlock()

	_, workdir, _, _ := e.sessionRepoAndWorkdir(ctx, proj.Session)
	snapRef := ""
	if src != nil {
		snapRef = src.SnapshotRef
		if src.Workdir != "" {
			workdir = src.Workdir
		}
	}

	env := &sessionv1.MigrationSessionEnvelope{
		MigrationId:     req.MigrationId,
		SessionKind:     sessionv1.MigrationSessionKind_MIGRATION_SESSION_KIND_CODING,
		FromMachineId:   e.currentMachineID(),
		SrcPlatform:     goruntime.GOOS + "/" + goruntime.GOARCH,
		SrcWorkdir:      workdir,
		SnapshotRef:     snapRef,
		Branch:          proj.Session.GetWorkspaceStrategy().GetBranch(),
		Session:         proj.Session,
		Runs:            proj.Runs,
		Items:           proj.Items,
		Checkpoints:     proj.Checkpoints,
		RuntimeRequests: proj.Requests,
		AllowRuleKeys:   allowKeys,
	}
	if err := send(&sessionv1.SessionRecordChunk{
		Payload: &sessionv1.SessionRecordChunk_Envelope{Envelope: env},
	}); err != nil {
		return err
	}

	for _, sha := range req.BlobSha256S {
		data, name, mime, bErr := e.st.GetBlob(sha)
		if bErr != nil {
			continue
		}
		total := uint64(len(data))
		if len(data) == 0 {
			if err := send(&sessionv1.SessionRecordChunk{
				Payload: &sessionv1.SessionRecordChunk_Blob{Blob: &sessionv1.MigrationBlobChunk{
					Sha256:    sha,
					Name:      name,
					MimeType:  mime,
					TotalSize: 0,
					Eof:       true,
				}},
			}); err != nil {
				return err
			}
			continue
		}
		for off := 0; off < len(data); off += migrationBlobChunkBytes {
			end := min(off+migrationBlobChunkBytes, len(data))
			if err := send(&sessionv1.SessionRecordChunk{
				Payload: &sessionv1.SessionRecordChunk_Blob{Blob: &sessionv1.MigrationBlobChunk{
					Sha256:    sha,
					Name:      name,
					MimeType:  mime,
					TotalSize: total,
					Data:      data[off:end],
					Eof:       end == len(data),
				}},
			}); err != nil {
				return err
			}
		}
	}

	if req.IncludeScratchTar && workdir != "" {
		if err := streamTarGzDir(ctx, workdir, req.ExcludePaths, func(chunk []byte) error {
			return send(&sessionv1.SessionRecordChunk{
				Payload: &sessionv1.SessionRecordChunk_ScratchTarChunk{ScratchTarChunk: chunk},
			})
		}); err != nil {
			return err
		}
	}
	return nil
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

	e.mu.Lock()
	tgt := e.migrationTargets[env.MigrationId]
	e.mu.Unlock()

	newSessionID := env.NewSessionId
	if newSessionID == "" && tgt != nil {
		newSessionID = tgt.NewSessionID
	}
	if newSessionID == "" {
		newSessionID = e.newSessionID()
	}

	targetProjectID := cmp.Or(env.TargetProjectId, env.Session.ProjectId)
	if tgt != nil && tgt.TargetProjectID != "" {
		targetProjectID = tgt.TargetProjectID
	}

	// Receive blobs and optional scratch tar stream.
	type blobBuf struct {
		name string
		mime string
		buf  bytes.Buffer
	}
	inFlightBlobs := map[string]*blobBuf{}
	var scratchTar bytes.Buffer

	for {
		chunk, rErr := recv()
		if errors.Is(rErr, io.EOF) {
			break
		}
		if rErr != nil {
			return nil, rErr
		}
		switch pl := chunk.Payload.(type) {
		case *sessionv1.SessionRecordChunk_Blob:
			b := pl.Blob
			if b == nil || b.Sha256 == "" {
				continue
			}
			cur := inFlightBlobs[b.Sha256]
			if cur == nil {
				cur = &blobBuf{name: b.Name, mime: b.MimeType}
				inFlightBlobs[b.Sha256] = cur
			}
			if len(b.Data) > 0 {
				cur.buf.Write(b.Data)
			}
			if b.Eof {
				raw := cur.buf.Bytes()
				sum := sha256.Sum256(raw)
				got := hex.EncodeToString(sum[:])
				if got != b.Sha256 {
					return nil, connect.NewError(connect.CodeDataLoss, fmt.Errorf("blob %s checksum mismatch (got %s)", b.Sha256, got))
				}
				if _, putErr := e.st.PutBlob(cur.name, cur.mime, raw); putErr != nil {
					return nil, connect.NewError(connect.CodeInternal, putErr)
				}
				delete(inFlightBlobs, b.Sha256)
			}
		case *sessionv1.SessionRecordChunk_ScratchTarChunk:
			scratchTar.Write(pl.ScratchTarChunk)
		}
	}

	var restoredWorktree string
	var restoredBranch string
	var targetRepoPath string

	if targetProjectID == ScratchProjectID {
		restoredWorktree = filepath.Join(e.cfg.DataDir, "sessions", newSessionID, "workspace")
		if scratchTar.Len() > 0 {
			if err := extractTarGzDir(&scratchTar, restoredWorktree); err != nil {
				return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("extract scratch workspace: %w", err))
			}
		} else {
			_ = os.MkdirAll(restoredWorktree, 0o755)
		}
	} else {
		if tgt != nil && tgt.TargetRepoPath != "" {
			targetRepoPath = tgt.TargetRepoPath
		} else {
			ws, wErr := e.st.Workspace(targetProjectID)
			if wErr != nil {
				return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("target project %q not found", targetProjectID))
			}
			targetRepoPath = ws.Path
		}
		if env.SnapshotRef != "" {
			wt, branch, rErr := vcs.RestoreMigrationWorktree(ctx, e.vcs, targetRepoPath, newSessionID, env.MigrationId, cmp.Or(env.Branch, env.Session.GetWorkspaceStrategy().GetBranch()))
			vcs.DeleteMigrationRef(ctx, targetRepoPath, env.MigrationId)
			if rErr != nil {
				return nil, connect.NewError(connect.CodeInternal, rErr)
			}
			restoredWorktree = wt
			restoredBranch = branch
		} else {
			restoredWorktree = targetRepoPath
		}
	}

	// Build new session record on target machine.
	now := timestamppb.Now()
	newSess := proto.Clone(env.Session).(*sessionv1.Session)
	oldSessionID := env.Session.SessionId
	newSess.SessionId = newSessionID
	newSess.MachineId = e.currentMachineID()
	newSess.ProjectId = targetProjectID
	newSess.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
	newSess.ActiveRunId = ""
	newSess.PendingRequestId = ""
	newSess.ActiveProviderSessionId = ""
	newSess.ActiveBackgroundCount = 0
	newSess.ActiveDaemonCount = 0
	newSess.UpdatedAt = now
	if newSess.WorkspaceStrategy == nil {
		newSess.WorkspaceStrategy = &sessionv1.WorkspaceStrategy{}
	}
	newSess.WorkspaceStrategy.WorktreePath = restoredWorktree
	newSess.WorkspaceStrategy.ArchiveCleanupPending = false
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

	// Determine max existing item seq so the migration divider sits cleanly at the tail.
	var maxSeq uint64
	for _, it := range env.Items {
		if it.Seq > maxSeq {
			maxSeq = it.Seq
		}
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

	resp := &sessionv1.CommitSessionMigrationResponse{Session: newSess}

	events, mutErr := e.st.Mutate(func(tx *store.Tx) error {
		if err := tx.PutSession(newSess); err != nil {
			return err
		}
		for _, r := range env.Runs {
			rc := proto.Clone(r).(*sessionv1.Run)
			rc.SessionId = newSessionID
			if rc.Status == sessionv1.RunStatus_RUN_STATUS_RUNNING || rc.Status == sessionv1.RunStatus_RUN_STATUS_QUEUED {
				rc.Status = sessionv1.RunStatus_RUN_STATUS_INTERRUPTED
			}
			if err := tx.PutRun(rc); err != nil {
				return err
			}
		}
		for _, it := range env.Items {
			ic := proto.Clone(it).(*sessionv1.TurnItem)
			ic.SessionId = newSessionID
			ic.Streaming = false
			if err := tx.PutTurnItem(ic); err != nil {
				return err
			}
		}
		if err := tx.PutTurnItem(dividerItem); err != nil {
			return err
		}
		for _, cp := range env.Checkpoints {
			cpc := proto.Clone(cp).(*sessionv1.Checkpoint)
			cpc.SessionId = newSessionID
			if err := tx.PutCheckpoint(cpc); err != nil {
				return err
			}
		}
		for _, rr := range env.RuntimeRequests {
			rrc := proto.Clone(rr).(*sessionv1.RuntimeRequest)
			rrc.SessionId = newSessionID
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
		return tx.PutReceipt(cmdID, "CommitSessionMigration", resp)
	})
	if mutErr != nil {
		return nil, connect.NewError(connect.CodeInternal, mutErr)
	}

	e.mu.Lock()
	delete(e.migrationTargets, env.MigrationId)
	e.mu.Unlock()

	e.publish(events, nil)
	return resp, nil
}

func (e *Engine) FinalizeSessionMigration(ctx context.Context, p *Principal, req *sessionv1.FinalizeSessionMigrationRequest) (*sessionv1.FinalizeSessionMigrationResponse, error) {
	if err := requireOwnerPrincipal(p); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.SessionId) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("session_id is required"))
	}

	unlock := e.lockSession(req.SessionId)
	sess, err := e.st.Session(req.SessionId)
	if errors.Is(err, store.ErrNotFound) {
		unlock()
		e.clearMigrationSource(ctx, req.MigrationId, req.SessionId)
		return &sessionv1.FinalizeSessionMigrationResponse{}, nil
	}
	if err != nil {
		unlock()
		return nil, err
	}
	if sess.Status == sessionv1.SessionStatus_SESSION_STATUS_MIGRATED {
		unlock()
		e.clearMigrationSource(ctx, req.MigrationId, req.SessionId)
		return &sessionv1.FinalizeSessionMigrationResponse{}, nil
	}

	e.cancelTitleGen(req.SessionId)
	if sess.ActiveProviderSessionId != "" {
		e.sup.Detach(sess.ActiveProviderSessionId, false)
	}

	now := timestamppb.Now()
	sess.Status = sessionv1.SessionStatus_SESSION_STATUS_MIGRATED
	sess.ActiveRunId = ""
	sess.PendingRequestId = ""
	sess.ActiveProviderSessionId = ""
	if sess.WorkspaceStrategy != nil {
		sess.WorkspaceStrategy.ArchiveCleanupPending = true
	}
	if sess.Lineage == nil {
		sess.Lineage = &sessionv1.SessionLineage{}
	}
	sess.Lineage.MigratedToSessionId = req.MigratedToSessionId
	sess.Lineage.MigratedToMachineId = req.MigratedToMachineId
	sess.UpdatedAt = now

	_, mutErr := e.st.Mutate(func(tx *store.Tx) error {
		if err := tx.PutSession(sess); err != nil {
			return err
		}
		return tx.MarkSessionDeletedTombstone(sess.SessionId, sess.ProjectId, cmp.Or(sess.CreatedBy, sess.GetActor().GetId()))
	})
	unlock()
	if mutErr != nil {
		return nil, mutErr
	}

	e.clearMigrationSource(ctx, req.MigrationId, req.SessionId)
	e.scheduleArchiveCleanup(req.SessionId, migrationWorktreeCleanupTTL)
	e.publish(nil, []string{req.SessionId})
	return &sessionv1.FinalizeSessionMigrationResponse{}, nil
}

func (e *Engine) clearMigrationSource(ctx context.Context, migrationID, sessionID string) {
	e.mu.Lock()
	src := e.migrationSources[migrationID]
	delete(e.migrationSources, migrationID)
	if sessionID != "" && (migrationID == "" || e.migrating[sessionID] == migrationID) {
		delete(e.migrating, sessionID)
	}
	e.mu.Unlock()
	if src != nil && src.RepoPath != "" && migrationID != "" {
		vcs.DeleteMigrationRef(ctx, src.RepoPath, migrationID)
	}
}

func (e *Engine) AbortSessionMigration(ctx context.Context, p *Principal, req *sessionv1.AbortSessionMigrationRequest) (*sessionv1.AbortSessionMigrationResponse, error) {
	if err := requireOwnerPrincipal(p); err != nil {
		return nil, err
	}
	e.clearMigrationSource(ctx, req.MigrationId, req.SessionId)

	e.mu.Lock()
	tgt := e.migrationTargets[req.MigrationId]
	delete(e.migrationTargets, req.MigrationId)
	if req.SessionId == "" && req.MigrationId != "" {
		for sid, mid := range e.migrating {
			if mid == req.MigrationId {
				delete(e.migrating, sid)
			}
		}
	}
	e.mu.Unlock()
	if tgt != nil && tgt.TargetRepoPath != "" && req.MigrationId != "" {
		vcs.DeleteMigrationRef(ctx, tgt.TargetRepoPath, req.MigrationId)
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
			if !info.Mode().IsRegular() {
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
