package machine

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel"
	"github.com/hermeshai/hermesh/internal/kernel/vcs"
)

// A machine's storage (docs/settings-environments.md §5.7): the checkouts it
// made for sessions, their size, and whether each can go now. Releasing one
// removes the directory; the session's branch and checkpoint refs stay, and its
// next message checks it out again and restores the latest checkpoint tree.
// In-place projects and a project's shared Git database belong to no session
// and are never listed.

const (
	autoReleaseAfter = 7 * 24 * time.Hour
	autoRetryAfter   = 24 * time.Hour
	kAutoRelease     = "workspace_auto_release"
	kScanCache       = "workspace_scan_cache_v1"
	cacheDirTagSig   = "Signature: 8a477f597d28d172789f06886806bc55"
)

func storageScanWorkers() int {
	return min(12, max(4, runtime.NumCPU()))
}

var regenerable = map[string]bool{
	"node_modules": true, ".pnpm-store": true, "bower_components": true,
	".venv": true, "venv": true, "__pycache__": true, ".pytest_cache": true, ".mypy_cache": true, ".ruff_cache": true, ".tox": true,
	".gradle": true, ".next": true, ".nuxt": true, ".svelte-kit": true, ".turbo": true, ".parcel-cache": true, ".angular": true, ".expo": true,
	"DerivedData": true, ".build": true, ".swiftpm": true, "xcuserdata": true, "Pods": true, ".dart_tool": true,
	".cache": true, "coverage": true, ".cxx": true, ".kotlin": true,
}

func regenerableFile(name string) bool {
	return name == ".DS_Store" || strings.HasSuffix(name, ".pyc") || strings.HasSuffix(name, ".tsbuildinfo")
}

func regenerablePath(path string) bool {
	parts := strings.Split(strings.TrimSuffix(path, "/"), "/")
	for _, p := range parts[:len(parts)-1] {
		if regenerable[p] {
			return true
		}
	}
	last := parts[len(parts)-1]
	return regenerable[last] || (!strings.HasSuffix(path, "/") && regenerableFile(last))
}

// regenerableInWorktree checks static cache directory names first, then honours
// the standard Cache Directory Tagging Specification (CACHEDIR.TAG, used by
// Cargo target/, uv, zig-cache, sccache, etc.) while refusing symlinks.
func regenerableInWorktree(worktreeRoot, rel string) bool {
	if regenerablePath(rel) {
		return true
	}
	trimmed := strings.TrimSuffix(rel, "/")
	if trimmed == "" {
		return false
	}
	parts := strings.Split(trimmed, "/")
	dirParts := parts
	if !strings.HasSuffix(rel, "/") {
		dirParts = parts[:len(parts)-1]
	}
	cur := worktreeRoot
	for _, seg := range dirParts {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
		cur = filepath.Join(cur, seg)
		st, err := os.Lstat(cur)
		if err != nil || !st.IsDir() {
			return false
		}
		if hasCacheDirTag(cur) {
			return true
		}
	}
	return false
}

func hasCacheDirTag(dir string) bool {
	tagPath := filepath.Join(dir, "CACHEDIR.TAG")
	st, err := os.Lstat(tagPath)
	if err != nil || !st.Mode().IsRegular() || st.Size() < int64(len(cacheDirTagSig)) {
		return false
	}
	f, err := os.Open(tagPath)
	if err != nil {
		return false
	}
	defer f.Close()
	var buf [len(cacheDirTagSig)]byte
	_, err = io.ReadFull(f, buf[:])
	return err == nil && string(buf[:]) == cacheDirTagSig
}

type keptError struct {
	block machinev1.WorkspaceBlock
	path  string
	msg   string
}

func (e *keptError) Error() string { return "workspace kept: " + e.msg }

func kept(code connect.Code, block machinev1.WorkspaceBlock, path, format string, a ...any) error {
	return connect.NewError(code, &keptError{block: block, path: path, msg: fmt.Sprintf(format, a...)})
}

type cachedWorkspaceEntry struct {
	SessionID    string                   `json:"sid"`
	ProjectID    string                   `json:"pid"`
	Title        string                   `json:"title,omitempty"`
	Branch       string                   `json:"branch,omitempty"`
	Path         string                   `json:"path"`
	SizeBytes    uint64                   `json:"size"`
	SizeError    string                   `json:"size_err,omitempty"`
	Block        machinev1.WorkspaceBlock `json:"block"`
	BlockPath    string                   `json:"block_path,omitempty"`
	Fingerprint  string                   `json:"fp"`
	UpdatedAtNs  int64                    `json:"updated_ns"`
	LastActiveNs int64                    `json:"last_active_ns,omitempty"`
	Orphan       bool                     `json:"orphan,omitempty"`
}

type persistedWorkspaceScan struct {
	Version     int                             `json:"v"`
	ScannedAtNs int64                           `json:"scanned_at_ns"`
	Entries     map[string]cachedWorkspaceEntry `json:"entries"`
}

type inflightScan struct {
	done    chan struct{}
	waiters int
	cancel  context.CancelFunc
	rows    []*machinev1.Workspace
	at      time.Time
	err     error
}

type workspaceCache struct {
	mu            sync.Mutex
	loaded        bool
	swept         bool
	stopped       bool
	rows          []*machinev1.Workspace
	entries       map[string]cachedWorkspaceEntry
	at            time.Time
	inflight      *inflightScan
	autoKept      map[string]time.Time
	autoLast      time.Time
	autoRunning   bool
	releasing     map[string]bool
	refreshing    map[string]bool
	compactMu     sync.Mutex
	lowDiskLast   time.Time
	bgCtx         context.Context
	bgCancel      context.CancelFunc
	bgWG          sync.WaitGroup
	reapQueue     []string
	reapRunning   bool
	reapingCount  int
	reapIdleCh    chan struct{}
	cleanup       *machinev1.StorageCleanupStatus
	cleanupCancel context.CancelFunc
	cleanupSeq    uint64
}

func (c *workspaceCache) autoDue(now time.Time, every time.Duration) bool {
	if every == 0 {
		every = time.Hour
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.autoRunning || now.Sub(c.autoLast) < every {
		return false
	}
	c.autoRunning, c.autoLast = true, now
	if c.autoKept == nil {
		c.autoKept = map[string]time.Time{}
	}
	return true
}

func (n *Machine) stopWorkspaceCache() {
	c := &n.wsCache
	c.mu.Lock()
	c.stopped = true
	if c.cleanupCancel != nil {
		c.cleanupCancel()
	}
	if c.bgCancel != nil {
		c.bgCancel()
	}
	if c.inflight != nil && c.inflight.cancel != nil {
		c.inflight.cancel()
	}
	c.mu.Unlock()
	c.bgWG.Wait()
}

func cloneCleanupStatus(s *machinev1.StorageCleanupStatus) *machinev1.StorageCleanupStatus {
	if s == nil {
		return nil
	}
	return &machinev1.StorageCleanupStatus{
		JobId:              s.JobId,
		Phase:              s.Phase,
		TotalWorktrees:     s.TotalWorktrees,
		CompletedWorktrees: s.CompletedWorktrees,
		ReleasedWorktrees:  s.ReleasedWorktrees,
		KeptWorktrees:      s.KeptWorktrees,
		CurrentTitle:       s.CurrentTitle,
		TargetBytes:        s.TargetBytes,
		FreedBytes:         s.FreedBytes,
		Error:              s.Error,
		UpdatedUnixMs:      s.UpdatedUnixMs,
	}
}

func cleanupPhaseActive(p machinev1.StorageCleanupPhase) bool {
	switch p {
	case machinev1.StorageCleanupPhase_STORAGE_CLEANUP_PHASE_RELEASING_WORKTREES,
		machinev1.StorageCleanupPhase_STORAGE_CLEANUP_PHASE_COMPACTING_DATA,
		machinev1.StorageCleanupPhase_STORAGE_CLEANUP_PHASE_PURGING_DISK:
		return true
	default:
		return false
	}
}

// StorageCleanupStatus returns a snapshot of the active or most recently
// completed background storage cleanup job on this machine.
func (n *Machine) StorageCleanupStatus() *machinev1.StorageCleanupStatus {
	c := &n.wsCache
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneCleanupStatus(c.cleanup)
}

func (n *Machine) broadcastCleanupStatus() {
	n.kickStatus()
	n.notifyStateChanged()
}

func (n *Machine) ensureReaperSwept() {
	c := &n.wsCache
	c.mu.Lock()
	if c.stopped || c.swept {
		c.mu.Unlock()
		return
	}
	c.swept = true
	c.mu.Unlock()

	for _, root := range n.managedWorktreeRoots() {
		staging := filepath.Join(root, ".releasing")
		entries, err := os.ReadDir(staging)
		if err != nil {
			continue
		}
		if len(entries) == 0 {
			_ = os.Remove(staging)
			continue
		}
		for _, e := range entries {
			n.enqueueReapDir(filepath.Join(staging, e.Name()))
		}
	}
}

func (n *Machine) enqueueReapDir(staged string) {
	c := &n.wsCache
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		_ = purgeDirectoryTree(staged)
		_ = os.Remove(filepath.Dir(staged))
		return
	}
	if c.reapIdleCh == nil {
		c.reapIdleCh = make(chan struct{})
	}
	c.reapQueue = append(c.reapQueue, staged)
	c.reapingCount++
	if !c.reapRunning {
		c.reapRunning = true
		c.bgWG.Add(1)
		go n.runReapWorker()
	}
	c.mu.Unlock()
}

func (n *Machine) runReapWorker() {
	c := &n.wsCache
	defer c.bgWG.Done()
	for {
		c.mu.Lock()
		if len(c.reapQueue) == 0 {
			c.reapRunning = false
			c.reapingCount = 0
			if c.reapIdleCh != nil {
				close(c.reapIdleCh)
				c.reapIdleCh = nil
			}
			c.mu.Unlock()
			return
		}
		dir := c.reapQueue[0]
		c.reapQueue = c.reapQueue[1:]
		c.mu.Unlock()

		_ = purgeDirectoryTree(dir)
		_ = os.Remove(filepath.Dir(dir))

		c.mu.Lock()
		if c.reapingCount > 0 {
			c.reapingCount--
		}
		c.mu.Unlock()
	}
}

func (n *Machine) waitReaperIdle(ctx context.Context) {
	c := &n.wsCache
	for {
		c.mu.Lock()
		if c.reapingCount == 0 && !c.reapRunning {
			c.mu.Unlock()
			return
		}
		if c.reapIdleCh == nil {
			c.reapIdleCh = make(chan struct{})
		}
		ch := c.reapIdleCh
		c.mu.Unlock()

		select {
		case <-ch:
			return
		case <-ctx.Done():
			return
		}
	}
}

func (n *Machine) ensureWorkspaceCacheLoadedLocked() {
	c := &n.wsCache
	if c.loaded {
		return
	}
	c.loaded = true
	if c.entries == nil {
		c.entries = map[string]cachedWorkspaceEntry{}
	}
	if !c.stopped && c.bgCtx == nil {
		c.bgCtx, c.bgCancel = context.WithCancel(context.Background())
	}
	if n.st == nil {
		return
	}
	raw, err := n.st.Get(kScanCache)
	if err != nil || len(raw) == 0 {
		return
	}
	var saved persistedWorkspaceScan
	if json.Unmarshal(raw, &saved) != nil || saved.Version != 1 || saved.ScannedAtNs <= 0 {
		return
	}
	for k, v := range saved.Entries {
		c.entries[k] = v
	}
	c.at = time.Unix(0, saved.ScannedAtNs)
}

func (n *Machine) persistWorkspaceCacheLocked() {
	c := &n.wsCache
	if n.st == nil || c.at.IsZero() {
		return
	}
	snap := persistedWorkspaceScan{
		Version:     1,
		ScannedAtNs: c.at.UnixNano(),
		Entries:     make(map[string]cachedWorkspaceEntry, len(c.entries)),
	}
	for k, v := range c.entries {
		snap.Entries[k] = v
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return
	}
	_ = n.st.Set(kScanCache, raw)
}

func diskSpaceNearest(path string) (free, total uint64, ok bool) {
	if path == "" {
		return 0, 0, false
	}
	cur := filepath.Clean(path)
	if abs, err := filepath.Abs(cur); err == nil {
		cur = abs
	}
	for {
		if _, err := os.Stat(cur); err == nil {
			return diskSpace(cur)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return 0, 0, false
		}
		cur = parent
	}
}

func (n *Machine) storageDiskSpaceWithPath(rows []*machinev1.Workspace) (free, total uint64, diskPath string) {
	if n.cfg.WorktreesDir != "" {
		if f, sz, ok := diskSpaceNearest(n.cfg.WorktreesDir); ok {
			return f, sz, n.cfg.WorktreesDir
		}
	}
	if len(rows) > 0 {
		byRoot := map[string]uint64{}
		bestDir := ""
		var bestBytes uint64
		for _, w := range rows {
			if w == nil || w.Path == "" {
				continue
			}
			dir := filepath.Dir(filepath.Clean(w.Path))
			byRoot[dir] += w.SizeBytes
			if bestDir == "" || byRoot[dir] > bestBytes {
				bestDir = dir
				bestBytes = byRoot[dir]
			}
		}
		if bestDir != "" {
			if f, sz, ok := diskSpaceNearest(bestDir); ok {
				return f, sz, bestDir
			}
		}
	}
	if n.st != nil {
		if projects, err := n.st.Projects(); err == nil {
			var crossPath string
			allCross := false
			for _, p := range projects {
				if p.InPlace() || p.Path == "" {
					continue
				}
				if vcs.SameFilesystem(p.Path, n.worktreeRoot()) {
					allCross = false
					break
				}
				if crossPath == "" {
					crossPath = p.Path
					allCross = true
				}
			}
			if allCross && crossPath != "" {
				if f, sz, ok := diskSpaceNearest(crossPath); ok {
					return f, sz, crossPath
				}
			}
		}
	}
	wtRoot := n.worktreeRoot()
	if f, sz, ok := diskSpaceNearest(wtRoot); ok {
		return f, sz, wtRoot
	}
	if n.cfg.DataDir != "" {
		if f, sz, ok := diskSpaceNearest(n.cfg.DataDir); ok {
			return f, sz, n.cfg.DataDir
		}
	}
	return 0, 0, ""
}

func isBackupSnapshotName(name string) bool {
	return strings.Contains(name, ".db.bak-v")
}

func isRotatedLogName(name string) bool {
	return strings.HasSuffix(name, ".log.1") || strings.HasSuffix(name, ".log.old")
}

func dirTreeBytes(root string) uint64 {
	var total uint64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if fi, iErr := d.Info(); iErr == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
			total += uint64(fi.Size())
		}
		return nil
	})
	return total
}

func (n *Machine) rootLogsDir() string {
	if n.cfg.DataDir == "" {
		return ""
	}
	clean := filepath.Clean(n.cfg.DataDir)
	if filepath.Base(clean) == "machine" {
		cand := filepath.Join(filepath.Dir(clean), "logs")
		if st, err := os.Stat(cand); err == nil && st.IsDir() {
			return cand
		}
	}
	cand := filepath.Join(clean, "logs")
	if st, err := os.Stat(cand); err == nil && st.IsDir() {
		return cand
	}
	return ""
}

func (n *Machine) inspectDataStorage(rows []*machinev1.Workspace, wtDiskPath string) *machinev1.MachineDataStorage {
	if n.cfg.DataDir == "" {
		return nil
	}
	out := &machinev1.MachineDataStorage{
		DataDir: n.cfg.DataDir,
	}
	if free, total, ok := diskSpaceNearest(n.cfg.DataDir); ok {
		out.DiskFreeBytes = free
		out.DiskTotalBytes = total
	}
	if wtDiskPath == "" {
		_, _, wtDiskPath = n.storageDiskSpaceWithPath(rows)
	}
	if wtDiskPath != "" && !vcs.SameFilesystem(n.cfg.DataDir, wtDiskPath) {
		out.SeparateDisk = true
	} else if !out.SeparateDisk && n.st != nil {
		// Even if all projects use in_place mode (0 worktrees), highlight when
		// projects live on a separate data volume from DataDir.
		if projects, err := n.st.Projects(); err == nil && len(projects) > 0 {
			allSeparate := true
			hasAny := false
			for _, p := range projects {
				if p.Path == "" {
					continue
				}
				hasAny = true
				if vcs.SameFilesystem(p.Path, n.cfg.DataDir) {
					allSeparate = false
					break
				}
			}
			if hasAny && allSeparate {
				out.SeparateDisk = true
			}
		}
	}

	var v1Migrated bool
	if n.sessions != nil {
		if st, err := n.sessions.Store().InspectStorage(); err == nil {
			out.DatabaseBytes += st.DBBytes
			out.ReclaimableBytes += st.ReclaimableDBBytes
			out.BlobsBytes += st.BlobsBytes
			out.ReclaimableBytes += st.OrphanBlobsBytes
		}
		v1Migrated = n.sessions.Store().V1SessionsMigrated()
	}
	if n.st != nil {
		out.DatabaseBytes += n.st.FileBytes()
		out.ReclaimableBytes += n.st.ReclaimableBytes(v1Migrated)
	}
	// Include Her's state directory when present (non-reclaimable).
	if herBytes := dirTreeBytes(filepath.Join(n.cfg.DataDir, "her")); herBytes > 0 {
		out.DatabaseBytes += herBytes
	}

	// Scan DataDir top-level migration backup snapshots (*.db.bak-v*), audit log,
	// idle session temp folders, and daemon logs.
	if entries, err := os.ReadDir(n.cfg.DataDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !isBackupSnapshotName(e.Name()) {
				continue
			}
			if fi, iErr := e.Info(); iErr == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
				sz := uint64(fi.Size())
				out.BackupsAndLogsBytes += sz
				out.ReclaimableBytes += sz
			}
		}
	}
	out.BackupsAndLogsBytes += dirTreeBytes(filepath.Join(n.cfg.DataDir, "audit"))

	if logsDir := n.rootLogsDir(); logsDir != "" {
		if entries, err := os.ReadDir(logsDir); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				if fi, iErr := e.Info(); iErr == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
					sz := uint64(fi.Size())
					out.BackupsAndLogsBytes += sz
					if isRotatedLogName(e.Name()) {
						out.ReclaimableBytes += sz
					}
				}
			}
		}
	}

	sessRoot := filepath.Join(n.cfg.DataDir, "sessions")
	if entries, err := os.ReadDir(sessRoot); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			sid := e.Name()
			tmpBytes := dirTreeBytes(filepath.Join(sessRoot, sid, "tmp"))
			if tmpBytes == 0 {
				continue
			}
			out.BackupsAndLogsBytes += tmpBytes
			busy := false
			if n.sessions != nil {
				if sess, sErr := n.sessions.Store().Session(sid); sErr == nil && sess != nil && sessionBusyForRelease(sess) {
					busy = true
				}
			}
			if !busy {
				out.ReclaimableBytes += tmpBytes
			}
		}
	}

	out.TotalBytes = out.DatabaseBytes + out.BlobsBytes + out.BackupsAndLogsBytes
	if out.ReclaimableBytes > out.TotalBytes {
		out.ReclaimableBytes = out.TotalBytes
	}
	return out
}

// CompactDataStorage reclaims lossless machine data space: migration backups,
// rotated logs, idle session temp directories, orphan blobs, settled
// session_events, legacy hermeshd.db V1 tables, and SQLite free pages.
func (n *Machine) CompactDataStorage(ctx context.Context, manual bool) (uint64, error) {
	if n.cfg.DataDir == "" {
		return 0, nil
	}
	n.wsCache.compactMu.Lock()
	defer n.wsCache.compactMu.Unlock()

	before := n.inspectDataStorage(nil, "").GetTotalBytes()
	now := time.Now()

	// 1. Delete raw backup/log/tmp files FIRST so a nearly-full system disk
	// regains breathing room before SQLite VACUUM runs.
	if entries, err := os.ReadDir(n.cfg.DataDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !isBackupSnapshotName(e.Name()) {
				continue
			}
			if !manual {
				if fi, iErr := e.Info(); iErr == nil && now.Sub(fi.ModTime()) < autoReleaseAfter {
					continue
				}
			}
			_ = os.Remove(filepath.Join(n.cfg.DataDir, e.Name()))
		}
	}
	if manual {
		if logsDir := n.rootLogsDir(); logsDir != "" {
			if entries, err := os.ReadDir(logsDir); err == nil {
				for _, e := range entries {
					if !e.IsDir() && isRotatedLogName(e.Name()) {
						_ = os.Remove(filepath.Join(logsDir, e.Name()))
					}
				}
			}
		}
	}
	sessRoot := filepath.Join(n.cfg.DataDir, "sessions")
	if entries, err := os.ReadDir(sessRoot); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			sid := e.Name()
			busy := false
			if n.sessions != nil {
				if sess, sErr := n.sessions.Store().Session(sid); sErr == nil && sess != nil && sessionBusyForRelease(sess) {
					busy = true
				}
			}
			if !busy {
				_ = os.RemoveAll(filepath.Join(sessRoot, sid, "tmp"))
			}
		}
	}

	diskFreeFn := func(dir string) (uint64, bool) {
		f, _, ok := diskSpaceNearest(dir)
		return f, ok
	}
	minIdleAge := autoReleaseAfter
	if manual {
		minIdleAge = 0
	}

	var firstErr error
	var freedSum uint64
	var v1Migrated bool
	if n.sessions != nil {
		v1Migrated = n.sessions.Store().V1SessionsMigrated()
		freed, err := n.sessions.Store().CompactStorage(ctx, minIdleAge, manual, diskFreeFn)
		freedSum += freed
		if err != nil {
			firstErr = err
		}
	}
	if n.st != nil {
		freed, err := n.st.CompactStorage(ctx, v1Migrated, manual, diskFreeFn)
		freedSum += freed
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}

	after := n.inspectDataStorage(nil, "").GetTotalBytes()
	if before > after && before-after > freedSum {
		freedSum = before - after
	}
	if freedSum > 0 {
		n.log.Info("machine data storage compacted", "manual", manual, "freed_bytes", freedSum)
	}
	return freedSum, firstErr
}

func (n *Machine) triggerLowDiskCompaction() {
	c := &n.wsCache
	c.mu.Lock()
	if c.stopped || time.Since(c.lowDiskLast) < time.Hour {
		c.mu.Unlock()
		return
	}
	if c.bgCtx == nil {
		c.bgCtx, c.bgCancel = context.WithCancel(context.Background())
	}
	c.lowDiskLast = time.Now()
	bgCtx := c.bgCtx
	c.bgWG.Add(1)
	c.mu.Unlock()

	go func() {
		defer c.bgWG.Done()
		ctx, cancel := context.WithTimeout(bgCtx, 5*time.Minute)
		defer cancel()
		_, _ = n.CompactDataStorage(ctx, true)
	}()
}

func sortWorkspacesLargestFirst(rows []*machinev1.Workspace) {
	slices.SortStableFunc(rows, func(a, b *machinev1.Workspace) int {
		if a.SizeBytes != b.SizeBytes {
			if a.SizeBytes > b.SizeBytes {
				return -1
			}
			return 1
		}
		return strings.Compare(a.SessionId, b.SessionId)
	})
}

func (n *Machine) worktreeRoot() string {
	if n.cfg.WorktreesDir != "" {
		return n.cfg.WorktreesDir
	}
	return filepath.Join(n.cfg.DataDir, "worktrees")
}

func (n *Machine) expectedWorktreePath(sessionID string) string {
	return filepath.Join(n.worktreeRoot(), sessionID)
}

func validWorktreeDirName(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.HasPrefix(id, ".") && !strings.ContainsAny(id, `/\`)
}

func isLinkedWorktreeMarker(dir string) bool {
	st, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil && st.Mode().IsRegular()
}

func (n *Machine) managedWorktreeRoots() []string {
	var roots []string
	add := func(dir string) {
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		if slices.ContainsFunc(roots, func(ex string) bool { return samePath(ex, clean) }) {
			return
		}
		roots = append(roots, clean)
	}
	add(n.worktreeRoot())
	if n.cfg.DataDir != "" {
		add(filepath.Join(n.cfg.DataDir, "worktrees"))
	}
	if n.st != nil {
		if projects, err := n.st.Projects(); err == nil {
			for _, p := range projects {
				for _, r := range vcs.ColocatedWorktreesRoots(p.Path) {
					add(r)
				}
			}
		}
	}
	if n.sessions != nil {
		if wss, err := n.sessions.Store().Workspaces(); err == nil {
			for _, ws := range wss {
				if ws.ProjectID == kernel.ScratchProjectID {
					continue
				}
				for _, r := range vcs.ColocatedWorktreesRoots(ws.Path) {
					add(r)
				}
			}
		}
	}
	return roots
}

func (n *Machine) isManagedWorktreePath(path, sessionID string) bool {
	if path == "" || !validWorktreeDirName(sessionID) {
		return false
	}
	clean := filepath.Clean(path)
	if filepath.Base(clean) != sessionID {
		return false
	}
	parent := filepath.Dir(clean)
	for _, root := range n.managedWorktreeRoots() {
		if samePath(parent, root) {
			return true
		}
	}
	if filepath.Base(parent) == "worktrees" && isLinkedWorktreeMarker(clean) {
		return true
	}
	return false
}

func (n *Machine) findExistingManagedWorktree(projectID, sessionID string) string {
	if !validWorktreeDirName(sessionID) {
		return ""
	}
	if projectID != "" && projectID != kernel.ScratchProjectID {
		if repo := n.repoPathForProject(projectID); repo != "" {
			for _, root := range vcs.ColocatedWorktreesRoots(repo) {
				cand := filepath.Join(root, sessionID)
				if st, err := os.Lstat(cand); err == nil && st.IsDir() {
					return cand
				}
			}
		}
	}
	for _, root := range n.managedWorktreeRoots() {
		cand := filepath.Join(root, sessionID)
		if st, err := os.Lstat(cand); err == nil && st.IsDir() {
			return cand
		}
	}
	return ""
}

func (n *Machine) sessionWorktreePath(s *sessionv1.Session) (string, bool) {
	if s == nil || s.ProjectId == kernel.ScratchProjectID || !validWorktreeDirName(s.SessionId) {
		return "", false
	}
	mode := cmp.Or(s.Workspace, s.GetWorkspaceStrategy().GetMode())
	if mode == identityv1.Workspace_WORKSPACE_IN_PLACE {
		return "", false
	}
	if wt := s.GetWorkspaceStrategy().GetWorktreePath(); wt != "" {
		if _, err := os.Lstat(wt); err == nil {
			if n.isManagedWorktreePath(wt, s.SessionId) {
				return wt, true
			}
			return "", false
		} else if !os.IsNotExist(err) {
			if n.isManagedWorktreePath(wt, s.SessionId) {
				return wt, true
			}
			return "", false
		}
		if ex := n.findExistingManagedWorktree(s.ProjectId, s.SessionId); ex != "" {
			return ex, true
		}
		clean := filepath.Clean(wt)
		if n.isManagedWorktreePath(clean, s.SessionId) ||
			(filepath.Base(clean) == s.SessionId && filepath.Base(filepath.Dir(clean)) == "worktrees") {
			return wt, true
		}
		return "", false
	}
	if ex := n.findExistingManagedWorktree(s.ProjectId, s.SessionId); ex != "" {
		return ex, true
	}
	return "", false
}

func (n *Machine) projectIDForRepoPath(repoDir, sessionID string) string {
	if repoDir != "" {
		if n.st != nil {
			if projects, err := n.st.Projects(); err == nil {
				for _, p := range projects {
					if p.Path != "" && samePath(p.Path, repoDir) {
						return p.ID
					}
				}
			}
		}
		if n.sessions != nil {
			if wss, err := n.sessions.Store().Workspaces(); err == nil {
				for _, ws := range wss {
					if ws.ProjectID != kernel.ScratchProjectID && ws.Path != "" && samePath(ws.Path, repoDir) {
						return ws.ProjectID
					}
				}
			}
		}
	}
	if n.sessions != nil && sessionID != "" {
		if del, err := n.sessions.Store().DeletedSession(sessionID); err == nil && del != nil && del.ProjectID != "" {
			return del.ProjectID
		}
	}
	if repoDir != "" {
		return filepath.Base(repoDir)
	}
	return ""
}

type orphanWorktreeCandidate struct {
	id   string
	path string
}

func (n *Machine) discoverOrphanWorktrees(seenSessionIDs map[string]bool, claimedPaths []string) []orphanWorktreeCandidate {
	var orphans []orphanWorktreeCandidate
	seenOrphanID := map[string]bool{}
	for _, root := range n.managedWorktreeRoots() {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, d := range entries {
			if !d.IsDir() {
				continue
			}
			name := d.Name()
			if !validWorktreeDirName(name) || seenSessionIDs[name] || seenOrphanID[name] {
				continue
			}
			full := filepath.Join(root, name)
			if slices.ContainsFunc(claimedPaths, func(cp string) bool { return cp != "" && samePath(cp, full) }) {
				continue
			}
			seenOrphanID[name] = true
			orphans = append(orphans, orphanWorktreeCandidate{id: name, path: full})
		}
	}
	return orphans
}

func (n *Machine) findOrphanWorktreeByID(id string) (string, bool) {
	if !validWorktreeDirName(id) {
		return "", false
	}
	for _, root := range n.managedWorktreeRoots() {
		cand := filepath.Join(root, id)
		if st, err := os.Lstat(cand); err == nil && st.IsDir() {
			return cand, true
		}
	}
	return "", false
}

func (n *Machine) repoPathForProject(projectID string) string {
	if p, err := n.st.Project(projectID); err == nil && p != nil {
		return p.Path
	}
	if n.sessions != nil {
		if ws, err := n.sessions.Store().Workspace(projectID); err == nil && ws.Path != "" {
			return ws.Path
		}
	}
	return ""
}

// ListWorkspaces lists the sessions' checkouts, largest first: the last scan
// overlaid with live session state when cached and there is one, otherwise a
// coalesced incremental scan.
func (n *Machine) ListWorkspaces(ctx context.Context, cached bool) (*machinev1.ListWorkspacesResponse, error) {
	n.ensureReaperSwept()
	c := &n.wsCache
	auto := n.AutoRelease()

	c.mu.Lock()
	n.ensureWorkspaceCacheLoadedLocked()
	hasCache := !c.at.IsZero()
	scannedAt := c.at
	c.mu.Unlock()

	if cached && hasCache {
		rows, ok := n.overlayCachedWorkspaces(ctx)
		if ok {
			freeBytes, totalBytes, wtDisk := n.storageDiskSpaceWithPath(rows)
			return &machinev1.ListWorkspacesResponse{
				Workspaces:     rows,
				ScannedAt:      timestamppb.New(scannedAt),
				AutoRelease:    auto,
				DiskFreeBytes:  freeBytes,
				DiskTotalBytes: totalBytes,
				Data:           n.inspectDataStorage(rows, wtDisk),
				Cleanup:        n.StorageCleanupStatus(),
			}, nil
		}
	}

	rows, now, err := n.coalescedScanWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	freeBytes, totalBytes, wtDisk := n.storageDiskSpaceWithPath(rows)
	return &machinev1.ListWorkspacesResponse{
		Workspaces:     slices.Clone(rows),
		ScannedAt:      timestamppb.New(now),
		AutoRelease:    auto,
		DiskFreeBytes:  freeBytes,
		DiskTotalBytes: totalBytes,
		Data:           n.inspectDataStorage(rows, wtDisk),
		Cleanup:        n.StorageCleanupStatus(),
	}, nil
}

// overlayCachedWorkspaces projects persisted/in-memory cached entries onto the
// current live session table so titles, busy states, and deleted directories
// are always up to date in < 2ms. Any newly settled or uncached worktree is
// inspected individually without re-walking unchanged checkouts.
func (n *Machine) overlayCachedWorkspaces(ctx context.Context) ([]*machinev1.Workspace, bool) {
	if n.sessions == nil {
		return nil, true
	}
	sessions, err := n.sessions.ListAllSessions(true)
	if err != nil {
		return nil, false
	}

	c := &n.wsCache
	c.mu.Lock()
	entriesSnap := make(map[string]cachedWorkspaceEntry, len(c.entries))
	for k, v := range c.entries {
		entriesSnap[k] = v
	}
	releasingSnap := make(map[string]bool, len(c.releasing))
	for k, v := range c.releasing {
		releasingSnap[k] = v
	}
	c.mu.Unlock()

	var out []*machinev1.Workspace
	var updatedEntries []cachedWorkspaceEntry
	var removedIDs []string
	seenLive := map[string]bool{}
	seenSessionIDs := make(map[string]bool, len(sessions))
	var claimedPaths []string
	var batch *repoScanBatch

	for _, s := range sessions {
		seenSessionIDs[s.SessionId] = true
		path, ok := n.sessionWorktreePath(s)
		if !ok {
			continue
		}
		claimedPaths = append(claimedPaths, path)
		if st, sErr := os.Lstat(path); sErr != nil || !st.IsDir() {
			if _, had := entriesSnap[s.SessionId]; had {
				removedIDs = append(removedIDs, s.SessionId)
			}
			continue
		}
		seenLive[s.SessionId] = true
		busy := releasingSnap[s.SessionId] || sessionBusyForRelease(s)
		ce, hasEntry := entriesSnap[s.SessionId]

		// If a session was never cached, or was previously cached while BUSY and has
		// now settled, or ran a new turn since its entry was recorded, inspect just
		// this single worktree so cached reads never report stale BUSY/clean states.
		sessUpdatedNs := s.GetUpdatedAt().AsTime().UnixNano()
		needsSingleInspect := !hasEntry ||
			ce.Orphan ||
			ce.Path != path ||
			(!busy && ce.Block == machinev1.WorkspaceBlock_WORKSPACE_BLOCK_BUSY) ||
			(!busy && ce.UpdatedAtNs != 0 && sessUpdatedNs != ce.UpdatedAtNs)

		if needsSingleInspect {
			if batch == nil {
				batch = newRepoScanBatch()
			}
			repo := batch.repoFor(n, s.ProjectId)
			w, newCE := n.inspectWorkspaceIncremental(ctx, s, repo, batch, ce, hasEntry)
			if w == nil {
				continue
			}
			updatedEntries = append(updatedEntries, newCE)
			out = append(out, w)
			continue
		}

		block, blockPath := ce.Block, ce.BlockPath
		if busy {
			block, blockPath = machinev1.WorkspaceBlock_WORKSPACE_BLOCK_BUSY, ""
		}
		out = append(out, &machinev1.Workspace{
			SessionId:  s.SessionId,
			ProjectId:  s.ProjectId,
			Title:      s.Title,
			Path:       path,
			SizeBytes:  ce.SizeBytes,
			SizeError:  ce.SizeError,
			Status:     s.Status,
			LastActive: s.UpdatedAt,
			Block:      block,
			BlockPath:  blockPath,
			Branch:     cmp.Or(ce.Branch, s.Branch, s.GetWorkspaceStrategy().GetBranch()),
		})
	}

	for _, orph := range n.discoverOrphanWorktrees(seenSessionIDs, claimedPaths) {
		seenLive[orph.id] = true
		busy := releasingSnap[orph.id]
		ce, hasEntry := entriesSnap[orph.id]
		needsSingleInspect := !hasEntry ||
			!ce.Orphan ||
			ce.Path != orph.path ||
			(!busy && ce.Block == machinev1.WorkspaceBlock_WORKSPACE_BLOCK_BUSY)
		if needsSingleInspect {
			if batch == nil {
				batch = newRepoScanBatch()
			}
			w, newCE := n.inspectOrphanIncremental(ctx, orph.id, orph.path, batch, ce, hasEntry)
			if w == nil {
				continue
			}
			updatedEntries = append(updatedEntries, newCE)
			out = append(out, w)
			continue
		}
		block, blockPath := ce.Block, ce.BlockPath
		if busy {
			block, blockPath = machinev1.WorkspaceBlock_WORKSPACE_BLOCK_BUSY, ""
		}
		var lastActive *timestamppb.Timestamp
		if ce.LastActiveNs > 0 {
			lastActive = timestamppb.New(time.Unix(0, ce.LastActiveNs))
		}
		out = append(out, &machinev1.Workspace{
			SessionId:  orph.id,
			ProjectId:  ce.ProjectID,
			Title:      cmp.Or(ce.Title, orph.id),
			Path:       orph.path,
			SizeBytes:  ce.SizeBytes,
			SizeError:  ce.SizeError,
			Status:     sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED,
			LastActive: lastActive,
			Block:      block,
			BlockPath:  blockPath,
			Branch:     ce.Branch,
		})
	}

	for id := range entriesSnap {
		if !seenLive[id] {
			removedIDs = append(removedIDs, id)
		}
	}

	sortWorkspacesLargestFirst(out)

	if len(updatedEntries) > 0 || len(removedIDs) > 0 {
		c.mu.Lock()
		for _, id := range removedIDs {
			delete(c.entries, id)
		}
		for _, ce := range updatedEntries {
			if c.releasing[ce.SessionID] {
				continue
			}
			c.entries[ce.SessionID] = ce
		}
		c.rows = slices.Clone(out)
		n.persistWorkspaceCacheLocked()
		c.mu.Unlock()
	}
	return out, true
}

// coalescedScanWorkspaces merges concurrent ListWorkspaces(cached: false) calls
// into a single scan whose context stays alive as long as at least one caller
// is still waiting.
func (n *Machine) coalescedScanWorkspaces(ctx context.Context) ([]*machinev1.Workspace, time.Time, error) {
	if err := ctx.Err(); err != nil {
		return nil, time.Time{}, err
	}
	c := &n.wsCache
	c.mu.Lock()
	n.ensureWorkspaceCacheLoadedLocked()
	if c.stopped {
		c.mu.Unlock()
		return nil, time.Time{}, context.Canceled
	}
	call := c.inflight
	if call == nil {
		scanCtx, cancel := context.WithCancel(c.bgCtx)
		call = &inflightScan{
			done:    make(chan struct{}),
			waiters: 1,
			cancel:  cancel,
		}
		c.inflight = call
		c.mu.Unlock()

		go func() {
			rows, at, err := n.runIncrementalScan(scanCtx)
			cancel()
			c.mu.Lock()
			call.rows, call.at, call.err = rows, at, err
			if c.inflight == call {
				c.inflight = nil
			}
			close(call.done)
			c.mu.Unlock()
		}()
	} else {
		call.waiters++
		c.mu.Unlock()
	}

	select {
	case <-call.done:
		return call.rows, call.at, call.err
	case <-ctx.Done():
		c.mu.Lock()
		call.waiters--
		if call.waiters <= 0 && call.cancel != nil {
			call.cancel()
		}
		c.mu.Unlock()
		return nil, time.Time{}, ctx.Err()
	}
}

// onWorkspaceSessionChanged schedules a lightweight background single-worktree
// refresh when a session settles after a turn so cached storage numbers stay
// warm before the owner even opens Settings.
func (n *Machine) onWorkspaceSessionChanged(sess *sessionv1.Session) {
	if sess == nil || sessionBusyForRelease(sess) {
		return
	}
	if _, ok := n.sessionWorktreePath(sess); !ok {
		return
	}
	c := &n.wsCache
	c.mu.Lock()
	if !c.loaded || c.at.IsZero() || c.stopped || c.bgCtx == nil {
		c.mu.Unlock()
		return
	}
	if c.refreshing == nil {
		c.refreshing = map[string]bool{}
	}
	id := sess.SessionId
	if c.refreshing[id] || c.releasing[id] {
		c.mu.Unlock()
		return
	}
	c.refreshing[id] = true
	bgCtx := c.bgCtx
	c.bgWG.Add(1)
	c.mu.Unlock()

	go func() {
		defer c.bgWG.Done()
		defer func() {
			c.mu.Lock()
			delete(c.refreshing, id)
			c.mu.Unlock()
		}()
		if bgCtx.Err() != nil || n.sessions == nil {
			return
		}
		fresh, err := n.sessions.Store().Session(id)
		if err != nil || fresh == nil || sessionBusyForRelease(fresh) {
			return
		}
		wt, ok := n.sessionWorktreePath(fresh)
		if !ok {
			return
		}
		if st, sErr := os.Lstat(wt); sErr != nil || !st.IsDir() {
			n.forgetWorkspace(id)
			return
		}
		c.mu.Lock()
		prev, hasPrev := c.entries[id]
		c.mu.Unlock()

		batch := newRepoScanBatch()
		repo := batch.repoFor(n, fresh.ProjectId)
		w, newCE := n.inspectWorkspaceIncremental(bgCtx, fresh, repo, batch, prev, hasPrev)
		if bgCtx.Err() != nil || w == nil {
			return
		}
		c.mu.Lock()
		if !c.stopped && !c.releasing[id] {
			c.entries[id] = newCE
			idx := slices.IndexFunc(c.rows, func(x *machinev1.Workspace) bool { return x.SessionId == id })
			if idx >= 0 {
				c.rows[idx] = w
			} else {
				c.rows = append(c.rows, w)
			}
			sortWorkspacesLargestFirst(c.rows)
			n.persistWorkspaceCacheLocked()
		}
		c.mu.Unlock()
	}()
}

func sessionBusyForRelease(s *sessionv1.Session) bool {
	if s.ActiveRunId != "" || s.PendingRequestId != "" || s.ActiveBackgroundCount > 0 || s.ActiveDaemonCount > 0 {
		return true
	}
	if side := s.SideChat; side != nil { // it reads in the same folder
		switch side.Status {
		case sessionv1.SessionStatus_SESSION_STATUS_RUNNING, sessionv1.SessionStatus_SESSION_STATUS_PREPARING, sessionv1.SessionStatus_SESSION_STATUS_QUEUED:
			return true
		}
	}
	switch s.Status {
	case sessionv1.SessionStatus_SESSION_STATUS_IDLE,
		sessionv1.SessionStatus_SESSION_STATUS_CRASHED,
		sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED:
		return false
	default:
		return true
	}
}

type refCommitTree struct {
	commit string
	tree   string
}

type repoRefSnapshot struct {
	commonDirInfo os.FileInfo
	refs          map[string]refCommitTree
}

type repoScanBatch struct {
	mu    sync.Mutex
	repos map[string]string
	snaps map[string]*repoRefSnapshot
}

func newRepoScanBatch() *repoScanBatch {
	return &repoScanBatch{
		repos: map[string]string{},
		snaps: map[string]*repoRefSnapshot{},
	}
}

func (b *repoScanBatch) repoFor(n *Machine, projectID string) string {
	b.mu.Lock()
	if p, ok := b.repos[projectID]; ok {
		b.mu.Unlock()
		return p
	}
	b.mu.Unlock()
	p := n.repoPathForProject(projectID)
	b.mu.Lock()
	b.repos[projectID] = p
	b.mu.Unlock()
	return p
}

func (b *repoScanBatch) snapshot(ctx context.Context, repo string) *repoRefSnapshot {
	if b == nil || repo == "" {
		return nil
	}
	b.mu.Lock()
	if s, ok := b.snaps[repo]; ok {
		b.mu.Unlock()
		return s
	}
	b.mu.Unlock()

	snap := &repoRefSnapshot{refs: map[string]refCommitTree{}}
	if fi, err := os.Stat(filepath.Join(repo, ".git")); err == nil && fi.IsDir() {
		snap.commonDirInfo = fi
	}
	if out, err := git(ctx, repo, "for-each-ref", "--format=%(refname)%00%(objectname)%00%(tree)", "refs/heads/"); err == nil {
		for line := range strings.SplitSeq(strings.TrimRight(out, "\r\n"), "\n") {
			if line == "" {
				continue
			}
			parts := strings.Split(line, "\x00")
			if len(parts) == 3 && parts[0] != "" && parts[1] != "" {
				snap.refs[parts[0]] = refCommitTree{commit: parts[1], tree: parts[2]}
			}
		}
	}

	b.mu.Lock()
	b.snaps[repo] = snap
	b.mu.Unlock()
	return snap
}

func (n *Machine) runIncrementalScan(ctx context.Context) ([]*machinev1.Workspace, time.Time, error) {
	if n.sessions == nil {
		now := time.Now()
		return nil, now, nil
	}
	rows, err := n.sessions.ListAllSessions(true)
	if err != nil {
		return nil, time.Time{}, err
	}

	c := &n.wsCache
	c.mu.Lock()
	prevEntries := make(map[string]cachedWorkspaceEntry, len(c.entries))
	for k, v := range c.entries {
		prevEntries[k] = v
	}
	c.mu.Unlock()

	batch := newRepoScanBatch()
	type scanItem struct {
		sess   *sessionv1.Session
		orphan *orphanWorktreeCandidate
	}
	var todo []scanItem
	seenSessionIDs := make(map[string]bool, len(rows))
	var claimedPaths []string
	for _, s := range rows {
		seenSessionIDs[s.SessionId] = true
		path, ok := n.sessionWorktreePath(s)
		if !ok {
			continue
		}
		claimedPaths = append(claimedPaths, path)
		if st, sErr := os.Lstat(path); sErr != nil || !st.IsDir() {
			continue
		}
		_ = batch.repoFor(n, s.ProjectId)
		todo = append(todo, scanItem{sess: s})
	}
	orphans := n.discoverOrphanWorktrees(seenSessionIDs, claimedPaths)
	for i := range orphans {
		todo = append(todo, scanItem{orphan: &orphans[i]})
	}
	// Preload each repository's branch commit+tree table once before fanning out.
	for _, repo := range batch.repos {
		if ctx.Err() != nil {
			return nil, time.Time{}, ctx.Err()
		}
		if repo != "" {
			batch.snapshot(ctx, repo)
		}
	}

	out := make([]*machinev1.Workspace, len(todo))
	nextEntries := make([]cachedWorkspaceEntry, len(todo))
	hasEntry := make([]bool, len(todo))

	work := make(chan int, len(todo))
	for i := range todo {
		work <- i
	}
	close(work)

	var wg sync.WaitGroup
	for range min(storageScanWorkers(), len(todo)) {
		wg.Go(func() {
			for i := range work {
				if ctx.Err() != nil {
					return
				}
				item := todo[i]
				if item.sess != nil {
					s := item.sess
					prev, ok := prevEntries[s.SessionId]
					w, ce := n.inspectWorkspaceIncremental(ctx, s, batch.repoFor(n, s.ProjectId), batch, prev, ok)
					if w != nil {
						out[i] = w
						nextEntries[i] = ce
						hasEntry[i] = true
					}
				} else if item.orphan != nil {
					prev, ok := prevEntries[item.orphan.id]
					w, ce := n.inspectOrphanIncremental(ctx, item.orphan.id, item.orphan.path, batch, prev, ok)
					if w != nil {
						out[i] = w
						nextEntries[i] = ce
						hasEntry[i] = true
					}
				}
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, time.Time{}, err
	}

	var valid []*machinev1.Workspace
	newMap := make(map[string]cachedWorkspaceEntry, len(todo))
	for i, w := range out {
		if w != nil && hasEntry[i] {
			valid = append(valid, w)
			newMap[w.SessionId] = nextEntries[i]
		}
	}
	sortWorkspacesLargestFirst(valid)

	now := time.Now()
	c.mu.Lock()
	// Filter out any worktrees concurrently released while the scan was in flight.
	filtered := valid[:0]
	for _, w := range valid {
		if c.releasing[w.SessionId] {
			delete(newMap, w.SessionId)
			continue
		}
		if _, sErr := os.Lstat(w.Path); os.IsNotExist(sErr) {
			delete(newMap, w.SessionId)
			continue
		}
		filtered = append(filtered, w)
	}
	c.rows = slices.Clone(filtered)
	c.entries = newMap
	c.at = now
	n.persistWorkspaceCacheLocked()
	c.mu.Unlock()

	return filtered, now, nil
}

func (n *Machine) inspectWorkspaceIncremental(
	ctx context.Context,
	sess *sessionv1.Session,
	repo string,
	batch *repoScanBatch,
	prev cachedWorkspaceEntry,
	hasPrev bool,
) (*machinev1.Workspace, cachedWorkspaceEntry) {
	if fresh, err := n.sessions.Store().Session(sess.SessionId); err == nil && fresh != nil {
		sess = fresh
	}
	path, ok := n.sessionWorktreePath(sess)
	if !ok {
		return nil, cachedWorkspaceEntry{}
	}
	n.wsCache.mu.Lock()
	releasing := n.wsCache.releasing[sess.SessionId]
	n.wsCache.mu.Unlock()
	busy := releasing || sessionBusyForRelease(sess)

	w := &machinev1.Workspace{
		SessionId:  sess.SessionId,
		ProjectId:  sess.ProjectId,
		Title:      sess.Title,
		Path:       path,
		Status:     sess.Status,
		LastActive: sess.UpdatedAt,
	}

	recordedBranch := cmp.Or(sess.Branch, sess.GetWorkspaceStrategy().GetBranch())
	actualBranch := recordedBranch
	var fp string
	switch {
	case busy:
		w.Block = machinev1.WorkspaceBlock_WORKSPACE_BLOCK_BUSY
	case kernel.IsGroupSession(sess):
		var chkErr error
		if fp, chkErr = n.checkGroupCheckout(ctx, sess, path, false, batch); chkErr != nil {
			w.Block, w.BlockPath = blockOf(chkErr)
		}
	case repo == "":
		w.Block = machinev1.WorkspaceBlock_WORKSPACE_BLOCK_UNVERIFIED
	default:
		br, chkErr, sizeFP := checkSessionCheckoutWithBranch(ctx, n.sessions, sess, repo, path, batch)
		if br != "" {
			actualBranch = br
		}
		fp = sizeFP
		if chkErr != nil {
			w.Block, w.BlockPath = blockOf(chkErr)
		}
	}
	w.Branch = actualBranch

	var size uint64
	var sizeErr string
	if !busy && hasPrev && fp != "" && prev.Fingerprint == fp && prev.Path == path && prev.SizeError == "" && prev.SizeBytes > 0 {
		size = prev.SizeBytes
	} else {
		sz, err := workspaceBytes(ctx, path)
		if err != nil {
			if _, statErr := os.Lstat(path); os.IsNotExist(statErr) {
				return nil, cachedWorkspaceEntry{}
			}
			sizeErr = err.Error()
		}
		size = sz
	}
	w.SizeBytes = size
	w.SizeError = sizeErr

	ce := cachedWorkspaceEntry{
		SessionID:   sess.SessionId,
		ProjectID:   sess.ProjectId,
		Title:       sess.Title,
		Branch:      actualBranch,
		Path:        path,
		SizeBytes:   size,
		SizeError:   sizeErr,
		Block:       w.Block,
		BlockPath:   w.BlockPath,
		Fingerprint: fp,
		UpdatedAtNs: sess.GetUpdatedAt().AsTime().UnixNano(),
	}
	return w, ce
}

type orphanWorktreeMeta struct {
	gitdir    string
	repoDir   string
	branch    string
	headOID   string
	headTree  string
	hasBranch bool
	lastMod   time.Time
}

// verifyOrphanWorktree validates that path is a genuine linked Git worktree
// (never a standalone repo or symlink) whose commondir points to an existing
// repository's .git directory, and extracts its repo path, branch, and HEAD.
func verifyOrphanWorktree(ctx context.Context, path string, batch *repoScanBatch) (*orphanWorktreeMeta, error) {
	unverified := func(format string, a ...any) error {
		return kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_UNVERIFIED, "", format, a...)
	}
	dotGitPath := filepath.Join(path, ".git")
	marker, err := os.Lstat(dotGitPath)
	if err != nil || !marker.Mode().IsRegular() {
		return nil, unverified("expected a linked worktree")
	}
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() {
		return nil, unverified("expected worktree directory")
	}
	rawGit, err := os.ReadFile(dotGitPath)
	if err != nil {
		return nil, unverified("cannot read .git marker")
	}
	rest, ok := strings.CutPrefix(strings.TrimSpace(string(rawGit)), "gitdir:")
	if !ok {
		return nil, unverified("invalid .git marker")
	}
	gd := filepath.FromSlash(strings.TrimSpace(rest))
	if !filepath.IsAbs(gd) {
		gd = filepath.Join(path, gd)
	}
	gd = filepath.Clean(gd)

	backRaw, err := os.ReadFile(filepath.Join(gd, "gitdir"))
	if err != nil {
		return nil, unverified("missing worktree gitdir backlink")
	}
	backPath := filepath.FromSlash(strings.TrimSpace(string(backRaw)))
	if !filepath.IsAbs(backPath) {
		backPath = filepath.Join(gd, backPath)
	}
	backInfo, err := os.Stat(backPath)
	if err != nil || !os.SameFile(marker, backInfo) {
		return nil, unverified("worktree backlink mismatch")
	}

	commonDir := gd
	if cdRaw, cErr := os.ReadFile(filepath.Join(gd, "commondir")); cErr == nil {
		cdRel := filepath.FromSlash(strings.TrimSpace(string(cdRaw)))
		if filepath.IsAbs(cdRel) {
			commonDir = cdRel
		} else {
			commonDir = filepath.Join(gd, cdRel)
		}
	}
	commonDir = filepath.Clean(commonDir)
	commonInfo, err := os.Stat(commonDir)
	if err != nil || !commonInfo.IsDir() || filepath.Base(commonDir) != ".git" {
		return nil, unverified("missing parent repository .git directory")
	}
	repoDir := filepath.Dir(commonDir)
	repoGitInfo, err := os.Stat(filepath.Join(repoDir, ".git"))
	if err != nil || !os.SameFile(commonInfo, repoGitInfo) {
		return nil, unverified("parent repository .git mismatch")
	}

	meta := &orphanWorktreeMeta{
		gitdir:  gd,
		repoDir: repoDir,
		lastMod: st.ModTime(),
	}
	if idxInfo, iErr := os.Stat(filepath.Join(gd, "index")); iErr == nil && idxInfo.ModTime().After(meta.lastMod) {
		meta.lastMod = idxInfo.ModTime()
	}

	if headRaw, hErr := os.ReadFile(filepath.Join(gd, "HEAD")); hErr == nil {
		headLine := strings.TrimSpace(string(headRaw))
		if b, hasRef := strings.CutPrefix(headLine, "ref: refs/heads/"); hasRef && b != "" {
			meta.branch = b
			ref := "refs/heads/" + b
			if snap := batch.snapshot(ctx, repoDir); snap != nil {
				if ct, ok := snap.refs[ref]; ok && ct.commit != "" && ct.tree != "" {
					meta.headOID = ct.commit
					meta.headTree = ct.tree
					meta.hasBranch = true
				}
			}
			if !meta.hasBranch {
				if out, gErr := git(ctx, repoDir, "rev-parse", ref+"^{commit}", ref+"^{tree}"); gErr == nil {
					lines := strings.Fields(out)
					if len(lines) == 2 && isHexOID(lines[0]) && isHexOID(lines[1]) {
						meta.headOID = lines[0]
						meta.headTree = lines[1]
						meta.hasBranch = true
					}
				}
			}
		} else if isHexOID(headLine) {
			meta.headOID = headLine
		}
	}
	return meta, nil
}

func checkOrphanCheckoutFast(ctx context.Context, path string, meta *orphanWorktreeMeta) (error, string) {
	indexPath := filepath.Join(meta.gitdir, "index")
	if flagged, ok := scanIndexSpecialFlags(indexPath, len(meta.headOID) == 40); ok {
		if flagged != "" {
			return kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_CHANGES, flagged, "Git skips checking %q", flagged), ""
		}
	} else {
		flags, lErr := git(ctx, path, "ls-files", "-v", "-z")
		if lErr != nil {
			return lErr, ""
		}
		for entry := range strings.SplitSeq(flags, "\x00") {
			if len(entry) > 2 && (entry[0] == 'S' || entry[0] >= 'a' && entry[0] <= 'z') {
				return kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_CHANGES, entry[2:], "Git skips checking %q", entry[2:]), ""
			}
		}
	}

	statusOut, err := git(ctx, path, "-c", "core.quotepath=false", "-c", "core.fsmonitor=false",
		"status", "--porcelain=v1", "-z", "-unormal", "--ignored=matching", "--ignore-submodules=none")
	if err != nil {
		return err, ""
	}

	dummySess := &sessionv1.Session{UpdatedAt: timestamppb.New(meta.lastMod)}
	fp := computeSizeFingerprint(dummySess, meta.headOID, meta.headTree, indexPath, path, statusOut)

	if !meta.hasBranch {
		return kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_CHANGES, ".", "session branch was removed; review before force-releasing"), fp
	}

	var (
		firstStaged string
		firstDirty  string
		ignoredList []string
	)
	tokens := strings.Split(statusOut, "\x00")
	for i := 0; i < len(tokens); i++ {
		entry := tokens[i]
		if len(entry) < 4 {
			continue
		}
		x, y := entry[0], entry[1]
		rel := entry[3:]
		if x == '!' && y == '!' {
			ignoredList = append(ignoredList, rel)
			continue
		}
		if x != ' ' && x != '?' && firstStaged == "" {
			firstStaged = rel
		}
		if firstDirty == "" {
			firstDirty = rel
		}
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			i++
		}
	}
	if firstStaged != "" {
		return kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_CHANGES, firstStaged, "save or move staged changes before releasing it (%s)", firstStaged), fp
	}
	if firstDirty != "" {
		return kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_CHANGES, firstDirty, "save or move local changes before releasing it (%s)", firstDirty), fp
	}
	for _, file := range ignoredList {
		if !regenerableInWorktree(path, file) {
			return kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_LOCAL_FILES, file, "save or move local files before releasing it (%s)", file), fp
		}
	}
	return nil, fp
}

func (n *Machine) inspectOrphanIncremental(
	ctx context.Context,
	id string,
	path string,
	batch *repoScanBatch,
	prev cachedWorkspaceEntry,
	hasPrev bool,
) (*machinev1.Workspace, cachedWorkspaceEntry) {
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() {
		return nil, cachedWorkspaceEntry{}
	}
	n.wsCache.mu.Lock()
	busy := n.wsCache.releasing[id]
	n.wsCache.mu.Unlock()

	lastMod := st.ModTime()
	meta, vErr := verifyOrphanWorktree(ctx, path, batch)
	projectID := ""
	title := id
	var fp string
	var block machinev1.WorkspaceBlock
	var blockPath string

	if vErr != nil {
		projectID = n.projectIDForRepoPath("", id)
		block, blockPath = blockOf(vErr)
	} else {
		lastMod = meta.lastMod
		projectID = n.projectIDForRepoPath(meta.repoDir, id)
		if meta.branch != "" && meta.branch != "hermesh/"+id {
			title = meta.branch
		}
		if busy {
			block = machinev1.WorkspaceBlock_WORKSPACE_BLOCK_BUSY
		} else {
			chkErr, sizeFP := checkOrphanCheckoutFast(ctx, path, meta)
			fp = sizeFP
			if chkErr != nil {
				block, blockPath = blockOf(chkErr)
			}
		}
	}

	var size uint64
	var sizeErr string
	if !busy && hasPrev && prev.Orphan && fp != "" && prev.Fingerprint == fp && prev.Path == path && prev.SizeError == "" && prev.SizeBytes > 0 {
		size = prev.SizeBytes
	} else {
		sz, err := workspaceBytes(ctx, path)
		if err != nil {
			if _, statErr := os.Lstat(path); os.IsNotExist(statErr) {
				return nil, cachedWorkspaceEntry{}
			}
			sizeErr = err.Error()
		}
		size = sz
	}

	orphanBranch := ""
	if meta != nil {
		orphanBranch = meta.branch
	}
	lastActive := timestamppb.New(lastMod)
	w := &machinev1.Workspace{
		SessionId:  id,
		ProjectId:  projectID,
		Title:      title,
		Path:       path,
		SizeBytes:  size,
		SizeError:  sizeErr,
		Status:     sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED,
		LastActive: lastActive,
		Block:      block,
		BlockPath:  blockPath,
		Branch:     orphanBranch,
	}
	ce := cachedWorkspaceEntry{
		SessionID:    id,
		ProjectID:    projectID,
		Title:        title,
		Branch:       orphanBranch,
		Path:         path,
		SizeBytes:    size,
		SizeError:    sizeErr,
		Block:        block,
		BlockPath:    blockPath,
		Fingerprint:  fp,
		LastActiveNs: lastMod.UnixNano(),
		Orphan:       true,
	}
	return w, ce
}

func blockOf(err error) (machinev1.WorkspaceBlock, string) {
	var k *keptError
	if errors.As(err, &k) {
		return k.block, k.path
	}
	return machinev1.WorkspaceBlock_WORKSPACE_BLOCK_UNVERIFIED, ""
}

func purgeDirectoryTree(path string) error {
	if err := removeWorktreeDir(path); err == nil {
		return nil
	}
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			_ = os.Chmod(p, 0o700)
		} else {
			_ = os.Chmod(p, 0o600)
		}
		return nil
	})
	return removeWorktreeDir(path)
}

// removeVerifiedWorktree removes a worktree directory that checkSessionCheckout
// (or verifyWorktreeOwnership under force release) has validated. Read-only
// cache subdirectories (e.g. Go modcache 0o555 dirs) can cause git worktree
// remove to fail mid-delete; making entries user-writable and pruning prevents
// leaving a half-deleted corrupt directory behind.
func removeVerifiedWorktree(ctx context.Context, repo, path string) error {
	if _, err := gitUnlimited(ctx, repo, "worktree", "remove", "--force", "--", filepath.ToSlash(path)); err == nil {
		return nil
	}
	rmErr := purgeDirectoryTree(path)
	_, _ = gitUnlimited(ctx, repo, "worktree", "prune")
	return rmErr
}

// removeVerifiedWorktreeFast detaches path from the visible filesystem in <15ms
// by atomically renaming it into a sibling .releasing/ staging directory on the
// same volume, pruning Git's worktree registry immediately, and unlinking large
// node_modules / target trees asynchronously in the background reaper. Falls back
// to synchronous removal if os.Rename fails (e.g. Windows open file handle).
func (n *Machine) removeVerifiedWorktreeFast(ctx context.Context, repo, path string) error {
	cleanPath := filepath.Clean(path)
	stagingRoot := filepath.Join(filepath.Dir(cleanPath), ".releasing")
	if mkErr := os.MkdirAll(stagingRoot, 0o700); mkErr == nil {
		staged := filepath.Join(stagingRoot, fmt.Sprintf("%s.%d", filepath.Base(cleanPath), time.Now().UnixNano()))
		if rnErr := os.Rename(cleanPath, staged); rnErr == nil {
			if repo != "" {
				_, _ = gitUnlimited(context.WithoutCancel(ctx), repo, "worktree", "prune")
			}
			n.enqueueReapDir(staged)
			return nil
		}
	}
	if repo != "" {
		return removeVerifiedWorktree(context.WithoutCancel(ctx), repo, cleanPath)
	}
	return purgeDirectoryTree(cleanPath)
}

func (n *Machine) isRegisteredProjectPath(path string) bool {
	if path == "" {
		return false
	}
	if n.st != nil {
		if projects, err := n.st.Projects(); err == nil {
			for _, p := range projects {
				if p.Path != "" && samePath(p.Path, path) {
					return true
				}
			}
		}
	}
	if n.sessions != nil {
		if wss, err := n.sessions.Store().Workspaces(); err == nil {
			for _, ws := range wss {
				if ws.Path != "" && samePath(ws.Path, path) {
					return true
				}
			}
		}
	}
	return false
}

// releaseOnArchive removes an archived session's worktree, its uncommitted
// changes in a checkpoint first, unless files are in it that the owner did not
// agree to delete (WorkspaceStrategy.archive_delete_files) or that cannot be
// checked; then it stays (still visible in Storage), so archiving never fails.
func (n *Machine) releaseOnArchive(ctx context.Context, sess *sessionv1.Session) (rel kernel.ArchiveRelease) {
	path, ok := n.sessionWorktreePath(sess)
	if !ok {
		return rel
	}
	id := sess.SessionId
	if n.cfg.WorkspaceMode == "none" {
		if !n.isManagedWorktreePath(path, id) {
			return kernel.ArchiveRelease{Kept: true}
		}
		st, err := os.Lstat(path)
		if os.IsNotExist(err) {
			n.forgetWorkspace(id)
			return rel
		}
		if err != nil || !st.IsDir() {
			return kernel.ArchiveRelease{Kept: true}
		}
		_ = os.RemoveAll(path)
		n.forgetWorkspace(id)
		return rel
	}
	n.wsCache.mu.Lock()
	if n.wsCache.releasing == nil {
		n.wsCache.releasing = map[string]bool{}
	}
	if n.wsCache.releasing[id] {
		n.wsCache.mu.Unlock()
		return kernel.ArchiveRelease{Kept: true}
	}
	n.wsCache.releasing[id] = true
	n.wsCache.mu.Unlock()
	defer func() {
		n.wsCache.mu.Lock()
		delete(n.wsCache.releasing, id)
		n.wsCache.mu.Unlock()
	}()

	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		n.forgetWorkspace(id)
		return rel
	}
	if err != nil || !st.IsDir() || !n.isManagedWorktreePath(path, id) {
		n.log.Info("archive kept workspace", "session", id, "reason", "unverified worktree path")
		return kernel.ArchiveRelease{Kept: true}
	}
	cctx := context.WithoutCancel(ctx)
	c, err := n.readSessionCheckout(cctx, sess, path)
	if err != nil {
		n.log.Info("archive kept workspace", "session", id, "err", err)
		return kernel.ArchiveRelease{Kept: true}
	}
	rel.Uncommitted = c.uncommitted
	keep := func(msg string, args ...any) kernel.ArchiveRelease {
		n.log.Info(msg, append([]any{"session", id}, args...)...)
		rel.Kept = true
		return rel
	}
	if c.block != nil {
		return keep("archive kept workspace", "err", c.block)
	}
	for _, f := range c.local {
		if !slices.Contains(sess.GetWorkspaceStrategy().GetArchiveDeleteFiles(), f) {
			return keep("archive kept workspace", "file", f)
		}
	}
	if err := n.sessions.SaveWorktreeLocked(cctx, sess, path); err != nil {
		return keep("archive kept workspace: its changes could not be saved", "err", err)
	}
	if kernel.IsGroupSession(sess) {
		err = n.removeGroupCheckout(cctx, sess, path)
	} else {
		err = n.removeVerifiedWorktreeFast(cctx, n.repoPathForProject(sess.ProjectId), path)
	}
	if err != nil {
		return keep("archive failed to remove worktree; keeping it", "err", err)
	}
	if c.branch != "" {
		n.sessions.SyncReleasedWorktreeLocked(id, c.branch)
	}
	n.forgetWorkspace(id)
	n.log.Info("workspace released", "session", id)
	return rel
}

// ReleaseWorkspaces releases each session's checkout that holds no unsaved
// local changes or files; the others stay and say why.
func (n *Machine) ReleaseWorkspaces(ctx context.Context, ids []string) *machinev1.ReleaseWorkspacesResponse {
	return n.ReleaseWorkspacesForce(ctx, ids, false)
}

// ReleaseWorkspacesForce releases each session's checkout; when force is true,
// idle checkouts with uncommitted changes or local ignored files (CHANGES /
// LOCAL_FILES) are also released, while BUSY and UNVERIFIED checkouts stay.
func (n *Machine) ReleaseWorkspacesForce(ctx context.Context, ids []string, force bool) *machinev1.ReleaseWorkspacesResponse {
	return n.ReleaseWorkspacesOpts(ctx, ids, force, false)
}

func (n *Machine) ReleaseWorkspacesOpts(ctx context.Context, ids []string, force, compactData bool) *machinev1.ReleaseWorkspacesResponse {
	return n.ReleaseWorkspacesReq(ctx, &machinev1.ReleaseWorkspacesRequest{
		SessionIds:  ids,
		Force:       force,
		CompactData: compactData,
	})
}

func (n *Machine) ReleaseWorkspacesReq(ctx context.Context, req *machinev1.ReleaseWorkspacesRequest) *machinev1.ReleaseWorkspacesResponse {
	if req == nil {
		return &machinev1.ReleaseWorkspacesResponse{}
	}
	n.ensureReaperSwept()
	if req.Cancel {
		c := &n.wsCache
		c.mu.Lock()
		cancel := c.cleanupCancel
		if c.cleanup != nil && cleanupPhaseActive(c.cleanup.Phase) {
			c.cleanup.Phase = machinev1.StorageCleanupPhase_STORAGE_CLEANUP_PHASE_CANCELED
			c.cleanup.UpdatedUnixMs = time.Now().UnixMilli()
		}
		snap := cloneCleanupStatus(c.cleanup)
		c.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		n.broadcastCleanupStatus()
		return &machinev1.ReleaseWorkspacesResponse{Cleanup: snap}
	}
	if req.Async {
		return n.startAsyncCleanup(req)
	}

	res := &machinev1.ReleaseWorkspacesResponse{}
	for _, id := range req.SessionIds {
		r := &machinev1.WorkspaceRelease{SessionId: id}
		if err := n.releaseWorkspaceFull(ctx, id, req.Force, req.AllowUnverified); err != nil {
			var k *keptError
			if errors.As(err, &k) {
				r.Block, r.BlockPath = k.block, k.path
			} else {
				r.Error = err.Error()
			}
		} else {
			r.Released = true
		}
		res.Results = append(res.Results, r)
	}
	if req.CompactData {
		freed, err := n.CompactDataStorage(ctx, true)
		res.FreedDataBytes = freed
		if err != nil {
			res.DataError = err.Error()
		}
	}
	res.Cleanup = n.StorageCleanupStatus()
	return res
}

func (n *Machine) startAsyncCleanup(req *machinev1.ReleaseWorkspacesRequest) *machinev1.ReleaseWorkspacesResponse {
	c := &n.wsCache
	ids := slices.Clone(req.SessionIds)

	var reclaimDataTarget uint64
	if req.CompactData {
		if ds := n.inspectDataStorage(nil, ""); ds != nil {
			reclaimDataTarget = ds.ReclaimableBytes
		}
	}

	c.mu.Lock()
	n.ensureWorkspaceCacheLoadedLocked()
	if c.stopped {
		c.mu.Unlock()
		return &machinev1.ReleaseWorkspacesResponse{}
	}
	if c.cleanup != nil && cleanupPhaseActive(c.cleanup.Phase) {
		snap := cloneCleanupStatus(c.cleanup)
		c.mu.Unlock()
		return &machinev1.ReleaseWorkspacesResponse{Cleanup: snap}
	}

	var wtTarget uint64
	for _, id := range ids {
		if ce, ok := c.entries[id]; ok {
			wtTarget += ce.SizeBytes
		}
	}

	initialPhase := machinev1.StorageCleanupPhase_STORAGE_CLEANUP_PHASE_RELEASING_WORKTREES
	if len(ids) == 0 && req.CompactData {
		initialPhase = machinev1.StorageCleanupPhase_STORAGE_CLEANUP_PHASE_COMPACTING_DATA
	}
	c.cleanupSeq++
	jobID := fmt.Sprintf("cleanup-%d-%d", time.Now().UnixMilli(), c.cleanupSeq)
	jobCtx, jobCancel := context.WithCancel(c.bgCtx)
	c.cleanupCancel = jobCancel
	c.cleanup = &machinev1.StorageCleanupStatus{
		JobId:          jobID,
		Phase:          initialPhase,
		TotalWorktrees: uint32(len(ids)),
		TargetBytes:    wtTarget + reclaimDataTarget,
		UpdatedUnixMs:  time.Now().UnixMilli(),
	}
	snap := cloneCleanupStatus(c.cleanup)
	c.bgWG.Add(1)
	c.mu.Unlock()

	n.broadcastCleanupStatus()

	go func() {
		defer c.bgWG.Done()
		defer jobCancel()
		n.runAsyncCleanupJob(jobCtx, jobID, ids, req.Force, req.AllowUnverified, req.CompactData)
	}()

	return &machinev1.ReleaseWorkspacesResponse{Cleanup: snap}
}

func (n *Machine) runAsyncCleanupJob(
	ctx context.Context,
	jobID string,
	ids []string,
	force, allowUnverified, compactData bool,
) {
	c := &n.wsCache
	var firstErr string
	lastBroadcast := time.Now()

	updateJob := func(forceBroadcast bool, fn func(st *machinev1.StorageCleanupStatus)) {
		c.mu.Lock()
		if c.cleanup == nil || c.cleanup.JobId != jobID {
			c.mu.Unlock()
			return
		}
		fn(c.cleanup)
		c.cleanup.UpdatedUnixMs = time.Now().UnixMilli()
		c.mu.Unlock()

		if forceBroadcast || time.Since(lastBroadcast) >= 350*time.Millisecond {
			lastBroadcast = time.Now()
			n.broadcastCleanupStatus()
		}
	}

	for _, id := range ids {
		if ctx.Err() != nil {
			updateJob(true, func(st *machinev1.StorageCleanupStatus) {
				st.Phase = machinev1.StorageCleanupPhase_STORAGE_CLEANUP_PHASE_CANCELED
				st.CurrentTitle = ""
				c.cleanupCancel = nil
			})
			return
		}
		c.mu.Lock()
		ce := c.entries[id]
		c.mu.Unlock()
		title := cmp.Or(ce.Title, id)
		estBytes := ce.SizeBytes

		updateJob(false, func(st *machinev1.StorageCleanupStatus) {
			st.CurrentTitle = title
		})

		err := n.releaseWorkspaceFull(ctx, id, force, allowUnverified)
		if ctx.Err() != nil {
			updateJob(true, func(st *machinev1.StorageCleanupStatus) {
				st.Phase = machinev1.StorageCleanupPhase_STORAGE_CLEANUP_PHASE_CANCELED
				st.CurrentTitle = ""
				c.cleanupCancel = nil
			})
			return
		}
		updateJob(false, func(st *machinev1.StorageCleanupStatus) {
			st.CompletedWorktrees++
			if err == nil {
				st.ReleasedWorktrees++
				st.FreedBytes += estBytes
			} else {
				st.KeptWorktrees++
				var k *keptError
				if !errors.As(err, &k) && firstErr == "" {
					firstErr = err.Error()
				}
			}
		})
	}

	if compactData && ctx.Err() == nil {
		updateJob(true, func(st *machinev1.StorageCleanupStatus) {
			st.Phase = machinev1.StorageCleanupPhase_STORAGE_CLEANUP_PHASE_COMPACTING_DATA
			st.CurrentTitle = ""
		})
		freed, err := n.CompactDataStorage(ctx, true)
		if err != nil && !errors.Is(err, context.Canceled) && firstErr == "" {
			firstErr = err.Error()
		}
		updateJob(true, func(st *machinev1.StorageCleanupStatus) {
			st.FreedBytes += freed
		})
	}

	if ctx.Err() != nil {
		updateJob(true, func(st *machinev1.StorageCleanupStatus) {
			st.Phase = machinev1.StorageCleanupPhase_STORAGE_CLEANUP_PHASE_CANCELED
			st.CurrentTitle = ""
			c.cleanupCancel = nil
		})
		return
	}

	c.mu.Lock()
	reapBusy := c.reapingCount > 0 || c.reapRunning
	c.mu.Unlock()
	if reapBusy {
		updateJob(true, func(st *machinev1.StorageCleanupStatus) {
			st.Phase = machinev1.StorageCleanupPhase_STORAGE_CLEANUP_PHASE_PURGING_DISK
			st.CurrentTitle = ""
		})
		n.waitReaperIdle(ctx)
	}

	updateJob(true, func(st *machinev1.StorageCleanupStatus) {
		st.CurrentTitle = ""
		st.Error = firstErr
		if ctx.Err() != nil {
			st.Phase = machinev1.StorageCleanupPhase_STORAGE_CLEANUP_PHASE_CANCELED
		} else if firstErr != "" && st.ReleasedWorktrees == 0 && st.FreedBytes == 0 {
			st.Phase = machinev1.StorageCleanupPhase_STORAGE_CLEANUP_PHASE_FAILED
		} else {
			st.Phase = machinev1.StorageCleanupPhase_STORAGE_CLEANUP_PHASE_COMPLETED
		}
		c.cleanupCancel = nil
	})
}

// forkUsesWorktree keeps the worktree at path, made for session id, while a fork of it works
// there (docs/session-fork.md).
func (n *Machine) forkUsesWorktree(path, id string) error {
	if n.sessions == nil || len(n.sessions.WorktreeUsers(path, id)) == 0 {
		return nil
	}
	return kept(connect.CodeFailedPrecondition, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_BUSY, "", "a fork of this session works in this workspace")
}

func (n *Machine) releaseWorkspace(ctx context.Context, id string) error {
	return n.releaseWorkspaceOpts(ctx, id, false)
}

func (n *Machine) releaseWorkspaceOpts(ctx context.Context, id string, force bool) error {
	return n.releaseWorkspaceFull(ctx, id, force, false)
}

func (n *Machine) releaseOrphanWorkspaceLocked(ctx context.Context, id, path string, force, allowUnverified bool) error {
	if n.cfg.WorkspaceMode == "none" || !n.isManagedWorktreePath(path, id) || n.isRegisteredProjectPath(path) {
		return cerr(connect.CodeFailedPrecondition, "only a managed Git worktree can be released")
	}
	if err := n.forkUsesWorktree(path, id); err != nil {
		return err
	}
	n.wsCache.mu.Lock()
	if n.wsCache.releasing == nil {
		n.wsCache.releasing = map[string]bool{}
	}
	if n.wsCache.releasing[id] {
		n.wsCache.mu.Unlock()
		return kept(connect.CodeUnavailable, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_BUSY, "", "the workspace is already being released")
	}
	n.wsCache.releasing[id] = true
	n.wsCache.mu.Unlock()
	defer func() {
		n.wsCache.mu.Lock()
		delete(n.wsCache.releasing, id)
		n.wsCache.mu.Unlock()
	}()

	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		n.forgetWorkspace(id)
		return nil
	}
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Mode()&fs.ModeSymlink != 0 {
		return kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_UNVERIFIED, "", "cannot verify this session's checkout")
	}
	repoDir := ""
	meta, err := verifyOrphanWorktree(ctx, path, nil)
	if err != nil {
		if !allowUnverified {
			return err
		}
	} else {
		repoDir = meta.repoDir
		if !force {
			if chkErr, _ := checkOrphanCheckoutFast(ctx, path, meta); chkErr != nil {
				return chkErr
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := n.removeVerifiedWorktreeFast(context.WithoutCancel(ctx), repoDir, path); err != nil {
		return err
	}
	n.forgetWorkspace(id)
	n.log.Info("orphan workspace released", "session", id, "force", force, "allow_unverified", allowUnverified)
	return nil
}

func (n *Machine) releaseWorkspaceFull(ctx context.Context, id string, force, allowUnverified bool) error {
	if n.sessions == nil {
		return cerr(connect.CodeNotFound, "session not found")
	}
	return n.sessions.WithSessionLock(id, func() error {
		sess, err := n.sessions.Store().Session(id)
		if err != nil || sess == nil {
			if orphanPath, ok := n.findOrphanWorktreeByID(id); ok {
				return n.releaseOrphanWorkspaceLocked(ctx, id, orphanPath, force, allowUnverified)
			}
			return cerr(connect.CodeNotFound, "session %q not found", id)
		}
		if sessionBusyForRelease(sess) {
			return kept(connect.CodeFailedPrecondition, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_BUSY, "", "wait for the session to be idle before releasing its workspace")
		}
		path, ok := n.sessionWorktreePath(sess)
		if !ok || n.cfg.WorkspaceMode == "none" {
			return cerr(connect.CodeFailedPrecondition, "only a managed Git worktree can be released")
		}
		if err := n.forkUsesWorktree(path, id); err != nil {
			return err
		}

		n.wsCache.mu.Lock()
		if n.wsCache.releasing == nil {
			n.wsCache.releasing = map[string]bool{}
		}
		if n.wsCache.releasing[id] {
			n.wsCache.mu.Unlock()
			return kept(connect.CodeUnavailable, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_BUSY, "", "the workspace is already being released")
		}
		n.wsCache.releasing[id] = true
		n.wsCache.mu.Unlock()
		defer func() {
			n.wsCache.mu.Lock()
			delete(n.wsCache.releasing, id)
			n.wsCache.mu.Unlock()
		}()

		st, err := os.Lstat(path)
		missing := os.IsNotExist(err)
		if err != nil && !missing {
			return err
		}
		if !missing && (!st.IsDir() || st.Mode()&fs.ModeSymlink != 0 || !n.isManagedWorktreePath(path, id) || n.isRegisteredProjectPath(path)) {
			return kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_UNVERIFIED, "", "cannot verify this session's checkout")
		}

		var repo string
		var actualBranch string
		group := kernel.IsGroupSession(sess)
		checkCheckout := func() error {
			if group {
				_, err := n.checkGroupCheckout(ctx, sess, path, force, nil)
				if err != nil && allowUnverified {
					if blk, _ := blockOf(err); blk == machinev1.WorkspaceBlock_WORKSPACE_BLOCK_UNVERIFIED {
						return nil
					}
				}
				return err
			}
			repo = n.repoPathForProject(sess.ProjectId)
			if repo == "" {
				if allowUnverified {
					return nil
				}
				return kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_UNVERIFIED, "", "cannot open project %q", sess.ProjectId)
			}
			if force {
				_, br, hasBr, _, _, vErr := verifyWorktreeOwnership(ctx, repo, path, nil)
				if vErr != nil {
					if allowUnverified {
						repo = ""
						return nil
					}
					return vErr
				}
				if hasBr {
					actualBranch = br
				}
				return nil
			}
			br, cErr, _ := checkSessionCheckoutWithBranch(ctx, n.sessions, sess, repo, path, nil)
			if cErr != nil {
				if allowUnverified {
					if blk, _ := blockOf(cErr); blk == machinev1.WorkspaceBlock_WORKSPACE_BLOCK_UNVERIFIED {
						repo = ""
						return nil
					}
				}
				return cErr
			}
			actualBranch = br
			return nil
		}

		if !missing {
			if err := checkCheckout(); err != nil {
				return err
			}
		}

		hadLiveProc := sess.ActiveProviderSessionId != "" && n.sessions.Supervisor().Get(sess.ActiveProviderSessionId) != nil
		if hadLiveProc {
			n.sessions.Supervisor().Detach(sess.ActiveProviderSessionId, false)
		}
		if missing {
			n.sessions.SyncReleasedWorktreeLocked(id, "")
			n.forgetWorkspace(id)
			return nil
		}
		if hadLiveProc {
			// Re-check in case the provider flushed files while shutting down.
			if err := checkCheckout(); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if group {
			if err := n.removeGroupCheckout(context.WithoutCancel(ctx), sess, path); err != nil {
				return err
			}
		} else if err := n.removeVerifiedWorktreeFast(context.WithoutCancel(ctx), repo, path); err != nil {
			return err
		}
		n.sessions.SyncReleasedWorktreeLocked(id, actualBranch)
		n.forgetWorkspace(id)
		n.log.Info("workspace released", "session", id, "force", force, "allow_unverified", allowUnverified)
		return nil
	})
}

func (n *Machine) forgetWorkspace(id string) {
	c := &n.wsCache
	c.mu.Lock()
	n.ensureWorkspaceCacheLoadedLocked()
	c.rows = slices.DeleteFunc(slices.Clone(c.rows), func(w *machinev1.Workspace) bool { return w.SessionId == id })
	if c.entries != nil {
		if _, had := c.entries[id]; had {
			delete(c.entries, id)
			n.persistWorkspaceCacheLocked()
		}
	}
	c.mu.Unlock()
}

// AutoRelease is whether idle checkouts are released by themselves.
func (n *Machine) AutoRelease() bool {
	v, _ := n.st.Get(kAutoRelease)
	return string(v) == "1"
}

func (n *Machine) setAutoRelease(on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	return n.st.Set(kAutoRelease, []byte(v))
}

func (n *Machine) autoRelease(ctx context.Context, now time.Time) {
	c := &n.wsCache
	defer func() {
		c.mu.Lock()
		c.autoRunning = false
		c.mu.Unlock()
	}()
	if !n.AutoRelease() || n.sessions == nil {
		return
	}
	_, _ = n.CompactDataStorage(ctx, false)
	if n.cfg.WorkspaceMode == "none" {
		return
	}
	rows, err := n.sessions.ListAllSessions(true)
	if err != nil {
		n.log.Warn("auto-release: listing sessions", "err", err)
		return
	}
	cutoff := now.Add(-autoReleaseAfter)
	seenSessionIDs := make(map[string]bool, len(rows))
	var claimedPaths []string
	tryRelease := func(id string) {
		c.mu.Lock()
		last, tried := c.autoKept[id]
		c.mu.Unlock()
		if tried && now.Sub(last) < autoRetryAfter {
			return
		}
		if err := n.releaseWorkspace(ctx, id); err != nil {
			c.mu.Lock()
			if c.autoKept == nil {
				c.autoKept = map[string]time.Time{}
			}
			c.autoKept[id] = now
			c.mu.Unlock()
			n.log.Info("auto-release kept a workspace", "session", id, "err", err)
			return
		}
		c.mu.Lock()
		delete(c.autoKept, id)
		c.mu.Unlock()
	}
	for _, s := range rows {
		if ctx.Err() != nil {
			return
		}
		seenSessionIDs[s.SessionId] = true
		path, ok := n.sessionWorktreePath(s)
		if !ok {
			continue
		}
		claimedPaths = append(claimedPaths, path)
		if sessionBusyForRelease(s) || !s.GetUpdatedAt().AsTime().Before(cutoff) {
			continue
		}
		if _, err := os.Lstat(path); err != nil {
			continue
		}
		tryRelease(s.SessionId)
	}
	for _, orph := range n.discoverOrphanWorktrees(seenSessionIDs, claimedPaths) {
		if ctx.Err() != nil {
			return
		}
		st, err := os.Lstat(orph.path)
		if err != nil || !st.IsDir() {
			continue
		}
		lastMod := st.ModTime()
		if meta, mErr := verifyOrphanWorktree(ctx, orph.path, nil); mErr == nil && meta.lastMod.After(lastMod) {
			lastMod = meta.lastMod
		}
		if !lastMod.Before(cutoff) {
			continue
		}
		tryRelease(orph.id)
	}
}

// verifyWorktreeOwnership checks that path is a genuine linked Git worktree of
// repo (never a standalone repository or symlink), returning gitdir, checked-out
// branch name (if symbolic HEAD), whether that branch exists in repo, headCommitOID,
// and headTreeOID. Sessions where an agent created a feature/PR branch inside the
// worktree remain verifiably owned by repo via commondir and backlink checks.
func verifyWorktreeOwnership(ctx context.Context, repo, path string, batch *repoScanBatch) (gitdir, actualBranch string, hasBranch bool, headOID, headTree string, err error) {
	unverified := func(format string, a ...any) error {
		return kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_UNVERIFIED, "", format, a...)
	}
	dotGitPath := filepath.Join(path, ".git")
	marker, err := os.Lstat(dotGitPath)
	if err != nil || !marker.Mode().IsRegular() {
		return "", "", false, "", "", unverified("expected a linked worktree")
	}
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() {
		return "", "", false, "", "", unverified("expected worktree directory")
	}

	snap := batch.snapshot(ctx, repo)
	resolveBranchInRepo := func(br string) (string, string, bool) {
		if br == "" {
			return "", "", false
		}
		ref := "refs/heads/" + br
		if snap != nil {
			if ct, ok := snap.refs[ref]; ok && ct.commit != "" && ct.tree != "" {
				return ct.commit, ct.tree, true
			}
		}
		if out, gErr := git(ctx, repo, "rev-parse", ref+"^{commit}", ref+"^{tree}"); gErr == nil {
			lines := strings.Fields(out)
			if len(lines) == 2 && isHexOID(lines[0]) && isHexOID(lines[1]) {
				return lines[0], lines[1], true
			}
		}
		return "", "", false
	}

	if rawGit, rErr := os.ReadFile(dotGitPath); rErr == nil {
		line := strings.TrimSpace(string(rawGit))
		if rest, ok := strings.CutPrefix(line, "gitdir:"); ok {
			gd := filepath.FromSlash(strings.TrimSpace(rest))
			if !filepath.IsAbs(gd) {
				gd = filepath.Join(path, gd)
			}
			gd = filepath.Clean(gd)
			// Verify <gitdir>/gitdir points back to path/.git (ensuring path is toplevel).
			if backRaw, bErr := os.ReadFile(filepath.Join(gd, "gitdir")); bErr == nil {
				backPath := filepath.FromSlash(strings.TrimSpace(string(backRaw)))
				if !filepath.IsAbs(backPath) {
					backPath = filepath.Join(gd, backPath)
				}
				if backInfo, sErr := os.Stat(backPath); sErr == nil && os.SameFile(marker, backInfo) {
					// Verify <gitdir>/commondir points to repo's .git directory.
					commonDir := gd
					if cdRaw, cErr := os.ReadFile(filepath.Join(gd, "commondir")); cErr == nil {
						cdRel := filepath.FromSlash(strings.TrimSpace(string(cdRaw)))
						if filepath.IsAbs(cdRel) {
							commonDir = cdRel
						} else {
							commonDir = filepath.Join(gd, cdRel)
						}
					}
					var repoGitInfo os.FileInfo
					if snap != nil && snap.commonDirInfo != nil {
						repoGitInfo = snap.commonDirInfo
					} else if fi, rgErr := os.Stat(filepath.Join(repo, ".git")); rgErr == nil && fi.IsDir() {
						repoGitInfo = fi
					}
					if commonInfo, ciErr := os.Stat(commonDir); ciErr == nil && repoGitInfo != nil && os.SameFile(commonInfo, repoGitInfo) {
						if headRaw, hErr := os.ReadFile(filepath.Join(gd, "HEAD")); hErr == nil {
							headLine := strings.TrimSpace(string(headRaw))
							if br, hasRef := strings.CutPrefix(headLine, "ref: refs/heads/"); hasRef && br != "" {
								cOID, tOID, ok := resolveBranchInRepo(br)
								return gd, br, ok, cOID, tOID, nil
							}
							if isHexOID(headLine) {
								return gd, "", false, headLine, "", nil
							}
							return gd, "", false, "", "", nil
						}
					}
				}
			}
		}
	}

	// Fallback to git subprocess verification for unusual gitdir layouts.
	top, err := git(ctx, path, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", false, "", "", err
	}
	topInfo, err := os.Stat(strings.TrimSpace(top))
	if err != nil || !os.SameFile(st, topInfo) {
		return "", "", false, "", "", unverified("Git selected a different working directory")
	}
	repoCommonOut, err := git(ctx, repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", "", false, "", "", unverified("cannot read project Git directory: %v", err)
	}
	wtDirsOut, err := git(ctx, path, "rev-parse", "--path-format=absolute", "--git-common-dir", "--git-dir")
	if err != nil {
		return "", "", false, "", "", unverified("cannot read worktree metadata")
	}
	wtDirLines := strings.Split(strings.TrimSpace(wtDirsOut), "\n")
	if len(wtDirLines) < 2 {
		return "", "", false, "", "", unverified("cannot read worktree metadata")
	}
	repoCommonInfo, rErr := os.Stat(strings.TrimSpace(repoCommonOut))
	wtCommonInfo, wErr := os.Stat(strings.TrimSpace(wtDirLines[0]))
	if rErr != nil || wErr != nil || !os.SameFile(repoCommonInfo, wtCommonInfo) {
		return "", "", false, "", "", unverified("the checkout does not belong to the recorded project")
	}
	gd := strings.TrimSpace(wtDirLines[1])
	if !filepath.IsAbs(gd) {
		gd = filepath.Join(path, gd)
	}
	headSym, symErr := git(ctx, path, "symbolic-ref", "-q", "HEAD")
	if symErr == nil {
		if br, ok := strings.CutPrefix(strings.TrimSpace(headSym), "refs/heads/"); ok && br != "" {
			cOID, tOID, found := resolveBranchInRepo(br)
			return gd, br, found, cOID, tOID, nil
		}
	}
	return gd, "", false, "", "", nil
}

func isHexOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// scanIndexSpecialFlags inspects a SHA-1 Git index v2/v3 file directly in
// memory for assume-unchanged (CE_VALID) or skip-worktree (CE_SKIP_WORKTREE)
// entries, returning (flaggedPath, parsedOK). Any unrecognized version or
// layout returns ("", false) so the caller falls back to `git ls-files -v -z`.
func scanIndexSpecialFlags(indexPath string, isSHA1 bool) (string, bool) {
	if !isSHA1 {
		return "", false
	}
	b, err := os.ReadFile(indexPath)
	if err != nil || len(b) < 32 || string(b[:4]) != "DIRC" {
		return "", false
	}
	ver := binary.BigEndian.Uint32(b[4:8])
	if ver != 2 && ver != 3 {
		return "", false
	}
	count := int(binary.BigEndian.Uint32(b[8:12]))
	limit := len(b) - 20
	off := 12
	for range count {
		if off+62 > limit {
			return "", false
		}
		flags := binary.BigEndian.Uint16(b[off+60 : off+62])
		if stage := (flags >> 12) & 0x3; stage != 0 {
			return "", false
		}
		assumeValid := (flags & 0x8000) != 0
		extended := (flags & 0x4000) != 0
		headerLen := 62
		skipWorktree := false
		if extended {
			if ver < 3 || off+64 > limit {
				return "", false
			}
			extFlags := binary.BigEndian.Uint16(b[off+62 : off+64])
			skipWorktree = (extFlags & 0x4000) != 0
			headerLen = 64
		}
		nameStart := off + headerLen
		nul := bytes.IndexByte(b[nameStart:limit], 0)
		if nul < 0 {
			return "", false
		}
		if assumeValid || skipWorktree {
			return string(b[nameStart : nameStart+nul]), true
		}
		off += (headerLen + nul + 1 + 7) &^ 7
	}
	return "", true
}

// checkSessionCheckout returns nil when the checkout at path belongs to sess, is
// on a valid branch in repo, and holds no unsaved changes beyond its latest checkpoint
// tree (or branch HEAD when no checkpoint exists) and no non-regenerable ignored files.
func checkSessionCheckout(ctx context.Context, eng *kernel.Engine, sess *sessionv1.Session, repo, path string) error {
	_, err, _ := checkSessionCheckoutWithBranch(ctx, eng, sess, repo, path, nil)
	return err
}

func checkSessionCheckoutWithBranch(ctx context.Context, eng *kernel.Engine, sess *sessionv1.Session, repo, path string, batch *repoScanBatch) (string, error, string) {
	return checkCheckout(ctx, eng, sess, "", repo, path, batch)
}

// checkIndexFlags blocks a checkout with files Git is told not to check: it
// reports no change to them.
func checkIndexFlags(ctx context.Context, path, gitdir, headOID string) error {
	skipped := func(rel string) error {
		return kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_CHANGES, rel, "Git skips checking %q", rel)
	}
	if flagged, ok := scanIndexSpecialFlags(filepath.Join(gitdir, "index"), len(headOID) == 40); ok {
		if flagged != "" {
			return skipped(flagged)
		}
		return nil
	}
	flags, err := git(ctx, path, "ls-files", "-v", "-z")
	if err != nil {
		return err
	}
	for entry := range strings.SplitSeq(flags, "\x00") {
		if len(entry) > 2 && (entry[0] == 'S' || entry[0] >= 'a' && entry[0] <= 'z') {
			return skipped(entry[2:])
		}
	}
	return nil
}

// checkCheckout is checkSessionCheckoutWithBranch for the session's own checkout (member
// "") or for the worktree of one member of a group session's.
func checkCheckout(ctx context.Context, eng *kernel.Engine, sess *sessionv1.Session, member, repo, path string, batch *repoScanBatch) (string, error, string) {
	unverified := func(format string, a ...any) error {
		return kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_UNVERIFIED, "", format, a...)
	}
	if eng == nil {
		return "", unverified("missing session engine"), ""
	}
	gitdir, actualBranch, hasBranch, headOID, headTree, err := verifyWorktreeOwnership(ctx, repo, path, batch)
	if err != nil {
		return "", err, ""
	}

	indexPath := filepath.Join(gitdir, "index")
	if err := checkIndexFlags(ctx, path, gitdir, headOID); err != nil {
		return actualBranch, err, ""
	}

	// Single git status pass reports staged changes, unstaged/untracked changes,
	// and matching ignored entries together while preserving Git's untrackedCache.
	statusOut, err := git(ctx, path, "-c", "core.quotepath=false", "-c", "core.fsmonitor=false",
		"status", "--porcelain=v1", "-z", "-unormal", "--ignored=matching", "--ignore-submodules=none")
	if err != nil {
		return actualBranch, err, ""
	}

	var expectedTree string
	if ckpts, cErr := eng.Store().Checkpoints(sess.SessionId); cErr == nil && len(ckpts) > 0 {
		expectedTree = ckpts[len(ckpts)-1].GitTreeOid
		if member != "" {
			expectedTree = kernel.MemberCheckpointOf(ckpts[len(ckpts)-1], member).GetGitTreeOid()
		}
	}
	if expectedTree == "" {
		expectedTree = headTree
	}
	if expectedTree == "" {
		if ht, hErr := git(ctx, path, "rev-parse", "HEAD^{tree}"); hErr == nil {
			expectedTree = strings.TrimSpace(ht)
			headTree = expectedTree
		}
	}

	fp := computeSizeFingerprint(sess, headOID, expectedTree, indexPath, path, statusOut)

	if !hasBranch {
		return actualBranch, kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_CHANGES, ".", "session checkout is not on a saved branch; review before force-releasing"), fp
	}

	var (
		firstStaged string
		firstDirty  string
		ignoredList []string
	)
	tokens := strings.Split(statusOut, "\x00")
	for i := 0; i < len(tokens); i++ {
		entry := tokens[i]
		if len(entry) < 4 {
			continue
		}
		x, y := entry[0], entry[1]
		rel := entry[3:]
		if x == '!' && y == '!' {
			ignoredList = append(ignoredList, rel)
			continue
		}
		if x != ' ' && x != '?' && firstStaged == "" {
			firstStaged = rel
		}
		if firstDirty == "" {
			firstDirty = rel
		}
		// In porcelain v1 -z, rename/copy entries carry a second NUL-terminated orig_path.
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			i++
		}
	}

	if firstStaged != "" {
		return actualBranch, kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_CHANGES, firstStaged, "save or move staged changes before releasing it (%s)", firstStaged), fp
	}

	if firstDirty == "" {
		// Working tree + index match HEAD^{tree} with zero untracked non-ignored files.
		if headTree != "" && expectedTree != headTree {
			changedPath := firstDiffTreePath(ctx, path, expectedTree, headTree)
			return actualBranch, kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_CHANGES, changedPath, "save or move local changes before releasing it (%s)", changedPath), fp
		}
	} else if headTree != "" && expectedTree == headTree {
		// Expected tree is HEAD^{tree}, so any dirty/untracked non-ignored file diverges.
		return actualBranch, kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_CHANGES, firstDirty, "save or move local changes before releasing it (%s)", firstDirty), fp
	} else {
		// Session checkpoint captured uncommitted/untracked files (expectedTree != HEAD^{tree});
		// snapshot working tree to verify they still match expectedTree exactly.
		curTree, _, sErr := eng.VCS().SnapshotWorkingTree(ctx, path)
		if sErr != nil {
			return actualBranch, sErr, fp
		}
		if curTree != "" && curTree != expectedTree {
			changedPath := firstDiffTreePath(ctx, path, expectedTree, curTree)
			return actualBranch, kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_CHANGES, changedPath, "save or move local changes before releasing it (%s)", changedPath), fp
		}
	}

	files := &localFiles{repo: repo, root: path, builds: map[string]bool{}}
	local, err := files.mayMatter(ctx, ignoredList)
	if err != nil {
		return actualBranch, err, fp
	}
	if len(local) > 0 {
		return actualBranch, kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_LOCAL_FILES, local[0], "save or move local files before releasing it (%s)", local[0]), fp
	}
	return actualBranch, nil, fp
}

// computeSizeFingerprint builds a fast (~0.08ms) metadata digest covering
// session turn state, HEAD/checkpoint trees, .git/index, git status porcelain
// output, worktree root, and every dirty/ignored entry (plus immediate children
// of ignored directories such as her/target/debug or node_modules/.pnpm) so
// unchanged idle worktrees safely reuse their measured byte size while external
// Finder/terminal changes invalidate immediately.
func computeSizeFingerprint(sess *sessionv1.Session, headOID, expectedTree, indexPath, wtPath, statusOut string) string {
	h := sha256.New()
	fmt.Fprintf(h, "v1|%d|%d|%s|%s|", sess.GetUpdatedAt().AsTime().UnixNano(), sess.Status, headOID, expectedTree)
	writeStatSig(h, indexPath)
	writeStatSig(h, wtPath)
	h.Write([]byte(statusOut))
	h.Write([]byte{'|'})

	tokens := strings.Split(statusOut, "\x00")
	for i := 0; i < len(tokens); i++ {
		entry := tokens[i]
		if len(entry) < 4 {
			continue
		}
		x, y := entry[0], entry[1]
		rel := entry[3:]
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			i++
		}
		trimmed := strings.TrimSuffix(rel, "/")
		if trimmed == "" {
			continue
		}
		full := filepath.Join(wtPath, filepath.FromSlash(trimmed))
		st := writeStatSig(h, full)
		if st != nil && st.IsDir() {
			if children, err := os.ReadDir(full); err == nil {
				fmt.Fprintf(h, "n=%d;", len(children))
				for k := range min(32, len(children)) {
					name := children[k].Name()
					h.Write([]byte(name))
					writeStatSig(h, filepath.Join(full, name))
				}
			}
		}
	}
	sum := h.Sum(nil)
	return hex.EncodeToString(sum[:16])
}

func writeStatSig(w io.Writer, p string) os.FileInfo {
	st, err := os.Lstat(p)
	if err != nil {
		w.Write([]byte("missing;"))
		return nil
	}
	fmt.Fprintf(w, "%d:%d:%d;", st.Mode(), st.Size(), st.ModTime().UnixNano())
	return st
}

func firstDiffTreePath(ctx context.Context, path, fromTree, toTree string) string {
	out, err := git(ctx, path, "diff-tree", "-r", "--name-only", "-z", fromTree, toTree)
	if err == nil {
		for f := range strings.SplitSeq(out, "\x00") {
			if f != "" {
				return f
			}
		}
	}
	return "."
}

var adminMethods = sync.OnceValue(func() []string {
	ms := machinev1.File_hermesh_machine_v1_machine_proto.Services().ByName("MachineAdminService").Methods()
	out := make([]string, ms.Len())
	for i := range ms.Len() {
		out[i] = string(ms.Get(i).Name())
	}
	return out
})

func (s *adminService) ListWorkspaces(ctx context.Context, req *machinev1.ListWorkspacesRequest) (*machinev1.ListWorkspacesResponse, error) {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("owner only"))
	}
	return s.n.ListWorkspaces(ctx, req.Cached)
}

func (s *adminService) ReleaseWorkspaces(ctx context.Context, req *machinev1.ReleaseWorkspacesRequest) (*machinev1.ReleaseWorkspacesResponse, error) {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("owner only"))
	}
	return s.n.ReleaseWorkspacesReq(ctx, req), nil
}

func (l *Local) ListWorkspaces(ctx context.Context, cached bool) (*machinev1.ListWorkspacesResponse, error) {
	return l.n.ListWorkspaces(ctx, cached)
}

func (l *Local) ReleaseWorkspaces(ctx context.Context, ids []string) *machinev1.ReleaseWorkspacesResponse {
	return l.n.ReleaseWorkspaces(ctx, ids)
}

func (l *Local) ReleaseWorkspacesForce(ctx context.Context, ids []string, force bool) *machinev1.ReleaseWorkspacesResponse {
	return l.n.ReleaseWorkspacesForce(ctx, ids, force)
}

func (l *Local) ReleaseWorkspacesOpts(ctx context.Context, ids []string, force, compactData bool) *machinev1.ReleaseWorkspacesResponse {
	return l.n.ReleaseWorkspacesOpts(ctx, ids, force, compactData)
}

func (l *Local) ReleaseWorkspacesReq(ctx context.Context, req *machinev1.ReleaseWorkspacesRequest) *machinev1.ReleaseWorkspacesResponse {
	return l.n.ReleaseWorkspacesReq(ctx, req)
}

// checkGroupCheckout checks a group session's workspace at root as one: each member's
// worktree as a session's checkout is checked, a block naming the member's folder; anything
// else, in no repository, keeps it unless it is a copy of the root folder's as it was made
// (docs/project-groups.md §4.3.6). force checks only that each worktree is the session's own.
func (n *Machine) checkGroupCheckout(ctx context.Context, sess *sessionv1.Session, root string, force bool, batch *repoScanBatch) (string, error) {
	members, err := n.sessions.GroupMembers(sess)
	if err != nil {
		return "", kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_UNVERIFIED, "", "%v", err)
	}
	inMember := func(err error, mount string) error {
		var k *keptError
		if errors.As(err, &k) {
			return kept(connect.CodeAborted, k.block, path.Join(mount, k.path), "%s: %s", mount, k.msg)
		}
		return fmt.Errorf("%s: %w", mount, err)
	}
	var mounts []string
	var fps []string
	for _, m := range members {
		mounts = append(mounts, m.Mount)
		dir := filepath.Join(root, filepath.FromSlash(m.Mount))
		if _, err := os.Lstat(dir); os.IsNotExist(err) {
			continue
		}
		if force {
			if _, _, _, _, _, err := verifyWorktreeOwnership(ctx, m.Repo, dir, batch); err != nil {
				return "", inMember(err, m.Mount)
			}
			continue
		}
		_, err, fp := checkCheckout(ctx, n.sessions, sess, m.ProjectID, m.Repo, dir, batch)
		if err != nil {
			return "", inMember(err, m.Mount)
		}
		fps = append(fps, fp)
	}
	if !force {
		stray, changed, err := n.sessions.GroupStray(sess.SessionId, root, mounts)
		switch {
		case err != nil:
			return "", err
		case changed:
			return "", kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_LOCAL_FILES, stray, "%q, this session's copy of the root folder's file, was changed; the change is in no repository", stray)
		case stray != "":
			return "", kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_LOCAL_FILES, stray, "%q in the workspace is in no repository; move it before releasing it", stray)
		}
	}
	return strings.Join(fps, ","), nil
}

// removeGroupCheckout removes a group session's workspace whole, then has each member's
// repository forget its worktree; the branches stay.
func (n *Machine) removeGroupCheckout(ctx context.Context, sess *sessionv1.Session, root string) error {
	if err := n.removeVerifiedWorktreeFast(ctx, "", root); err != nil {
		return err
	}
	members, _ := n.sessions.GroupMembers(sess)
	for _, m := range members {
		_, _ = gitUnlimited(ctx, m.Repo, "worktree", "prune")
	}
	return nil
}
