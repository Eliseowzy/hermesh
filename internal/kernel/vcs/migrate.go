package vcs

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	MigrationMaxDirtyBytes         uint64 = 256 << 20 // 256 MiB protocol cap
	MigrationMaxSingleFileBytes    uint64 = 100 << 20 // 100 MiB single-file cap
	MigrationSoftDesktopBytes      uint64 = 50 << 20  // 50 MiB desktop soft confirm
	MigrationSoftMobileBytes       uint64 = 20 << 20  // 20 MiB mobile soft confirm
	MigrationMaxUntrackedFiles     uint64 = 20000
	MigrationCheckpointBudgetBytes uint64 = 32 << 20 // 32 MiB budget for historical checkpoints
	MigrationSafetyHeadroomBytes   uint64 = 1 << 30  // 1 GiB minimum free headroom
	MigrationChunkSize                    = 64 << 10 // 64 KiB streaming pipe buffer
	MigrationRefPrefix                    = "refs/hermesh/migrate/"
)

// MigrationFile describes one dirty or untracked file discovered during pre-scan.
type MigrationFile struct {
	Path      string
	SizeBytes uint64
}

// MigrationWorktreeScan holds read-only pre-flight measurements of a Git worktree.
type MigrationWorktreeScan struct {
	Branch              string
	HeadOID             string
	DirtyBytes          uint64
	BaseChangesBytes    uint64
	UntrackedCount      uint64
	LargeFiles          []MigrationFile
	SkippedIgnoredFiles []string
	HasConflicts        bool
	HasDirtySubmodules  bool
}

// MigrationSnapshot is the ephemeral Git commit graph pinned under refs/hermesh/migrate/<id>.
type MigrationSnapshot struct {
	HeadOID             string
	Branch              string
	SnapshotRef         string
	WorktreeTreeOID     string
	IndexTreeOID        string
	CheckpointRefs      []string
	HasCaseCollision    bool
	CaseCollisionDetail string
}

// regenerableIgnoredDirs matches common regenerable build/dependency caches that
// are ignored by Git and should not be surfaced as skipped sensitive local files.
var regenerableIgnoredDirs = map[string]bool{
	"node_modules":  true,
	".venv":         true,
	"venv":          true,
	"target":        true,
	"dist":          true,
	"build":         true,
	"out":           true,
	"__pycache__":   true,
	".next":         true,
	".nuxt":         true,
	".cache":        true,
	".turbo":        true,
	".pytest_cache": true,
	".mypy_cache":   true,
	".gradle":       true,
	"coverage":      true,
	".DS_Store":     true,
}

func isRegenerableIgnored(relPath string) bool {
	clean := filepath.ToSlash(strings.TrimSuffix(strings.TrimSpace(relPath), "/"))
	if clean == "" {
		return true
	}
	parts := strings.Split(clean, "/")
	for _, seg := range parts {
		if regenerableIgnoredDirs[seg] {
			return true
		}
	}
	lower := strings.ToLower(parts[len(parts)-1])
	if strings.HasSuffix(lower, ".log") || strings.HasSuffix(lower, ".tmp") || strings.HasSuffix(lower, ".pyc") {
		return true
	}
	return false
}

func normalizeExcludeSet(paths []string) map[string]bool {
	out := make(map[string]bool, len(paths))
	for _, p := range paths {
		clean := filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(p), "./"))
		if clean != "" {
			out[clean] = true
		}
	}
	return out
}

func isExcludedPath(rel string, excluded map[string]bool) bool {
	if len(excluded) == 0 {
		return false
	}
	clean := filepath.ToSlash(strings.TrimPrefix(rel, "./"))
	if excluded[clean] {
		return true
	}
	for ex := range excluded {
		if strings.HasPrefix(clean, strings.TrimSuffix(ex, "/")+"/") {
			return true
		}
	}
	return false
}

// ScanWorktreeForMigration inspects workdir without writing any Git objects.
func ScanWorktreeForMigration(ctx context.Context, workdir string, excludePaths []string) (*MigrationWorktreeScan, error) {
	scan := &MigrationWorktreeScan{}
	head, err := runGit(ctx, workdir, nil, "rev-parse", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("read HEAD: %w", err)
	}
	scan.HeadOID = strings.TrimSpace(head)
	scan.Branch = CurrentBranch(ctx, workdir)

	// Detect in-progress merge / rebase / cherry-pick via git-dir sentinel files.
	if gitDirOut, gErr := runGit(ctx, workdir, nil, "rev-parse", "--git-dir"); gErr == nil {
		gitDir := strings.TrimSpace(gitDirOut)
		if !filepath.IsAbs(gitDir) {
			gitDir = filepath.Join(workdir, gitDir)
		}
		for _, sentinel := range []string{"MERGE_HEAD", "REBASE_HEAD", "CHERRY_PICK_HEAD", "rebase-merge", "rebase-apply"} {
			if _, statErr := os.Stat(filepath.Join(gitDir, sentinel)); statErr == nil {
				scan.HasConflicts = true
				break
			}
		}
	}

	excluded := normalizeExcludeSet(excludePaths)
	out, err := runGit(ctx, workdir, nil, "status", "--porcelain=v1", "-uall", "-z")
	if err != nil {
		return nil, fmt.Errorf("git status: %w", err)
	}

	var allFiles []MigrationFile
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		rec := entries[i]
		if len(rec) < 4 {
			continue
		}
		xy := rec[:2]
		path := rec[3:]
		// Renamed/copied records carry an extra NUL-terminated original path.
		if xy[0] == 'R' || xy[0] == 'C' || xy[1] == 'R' || xy[1] == 'C' {
			i++
		}
		switch xy {
		case "DD", "AU", "UD", "UA", "DU", "AA", "UU":
			scan.HasConflicts = true
		}
		if isExcludedPath(path, excluded) {
			continue
		}
		if xy == "??" {
			scan.UntrackedCount++
		}
		if xy[0] == 'D' || xy[1] == 'D' {
			continue
		}
		abs := filepath.Join(workdir, filepath.FromSlash(path))
		st, statErr := os.Lstat(abs)
		if statErr != nil || st.IsDir() {
			continue
		}
		sz := uint64(max(0, st.Size()))
		scan.DirtyBytes += sz
		allFiles = append(allFiles, MigrationFile{Path: filepath.ToSlash(path), SizeBytes: sz})
	}

	sort.Slice(allFiles, func(i, j int) bool {
		if allFiles[i].SizeBytes != allFiles[j].SizeBytes {
			return allFiles[i].SizeBytes > allFiles[j].SizeBytes
		}
		return allFiles[i].Path < allFiles[j].Path
	})

	// Files >= 1 MiB are reported as candidate large files (capped to top 12) so
	// users can selectively skip oversized artifacts without touching normal code.
	var largeSum uint64
	for _, f := range allFiles {
		if f.SizeBytes >= 1<<20 && len(scan.LargeFiles) < 12 {
			scan.LargeFiles = append(scan.LargeFiles, f)
			largeSum += f.SizeBytes
		}
	}
	if scan.DirtyBytes >= largeSum {
		scan.BaseChangesBytes = scan.DirtyBytes - largeSum
	}

	// Best-effort check for dirty submodules.
	if subOut, sErr := runGit(ctx, workdir, nil, "submodule", "status"); sErr == nil && strings.TrimSpace(subOut) != "" {
		for line := range strings.SplitSeq(subOut, "\n") {
			if strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-") {
				scan.HasDirtySubmodules = true
				break
			}
		}
	}

	// Detect skipped sensitive ignored files (e.g. .env) excluding regenerable caches.
	if ignOut, iErr := runGit(ctx, workdir, nil, "status", "--ignored=matching", "--porcelain=v1", "-z"); iErr == nil {
		for rec := range strings.SplitSeq(ignOut, "\x00") {
			if len(rec) < 4 || rec[:2] != "!!" {
				continue
			}
			rel := filepath.ToSlash(strings.TrimSuffix(rec[3:], "/"))
			if rel == "" || isRegenerableIgnored(rel) {
				continue
			}
			abs := filepath.Join(workdir, filepath.FromSlash(rel))
			if st, err := os.Lstat(abs); err == nil && !st.IsDir() {
				scan.SkippedIgnoredFiles = append(scan.SkippedIgnoredFiles, rel)
				if len(scan.SkippedIgnoredFiles) >= 16 {
					break
				}
			}
		}
	}
	return scan, nil
}

// CreateMigrationSnapshot captures the exact working tree, staged index, and HEAD
// into an ephemeral stash-like Git commit pinned under refs/hermesh/migrate/<migrationID>,
// without modifying the real HEAD, branches, or index.
func CreateMigrationSnapshot(ctx context.Context, workdir, migrationID, sessionID string, excludePaths []string) (*MigrationSnapshot, error) {
	headOut, err := runGit(ctx, workdir, nil, "rev-parse", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("read HEAD: %w", err)
	}
	headOID := strings.TrimSpace(headOut)
	if !isOID(headOID) {
		return nil, fmt.Errorf("invalid HEAD oid %q", headOID)
	}
	branch := CurrentBranch(ctx, workdir)

	// 1. Capture the real staged index tree (read-only).
	idxTreeOut, err := runGit(ctx, workdir, nil, "write-tree")
	if err != nil {
		return nil, fmt.Errorf("write real index tree: %w", err)
	}
	idxTreeOID := strings.TrimSpace(idxTreeOut)

	// 2. Capture the full working tree via a temporary shadow GIT_INDEX_FILE.
	tmpDir, err := os.MkdirTemp("", "hermesh-mig-idx-*")
	if err != nil {
		return nil, fmt.Errorf("create shadow index dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	shadowIdx := filepath.Join(tmpDir, "index")
	env := append(os.Environ(), "GIT_INDEX_FILE="+shadowIdx)

	if _, err := runGit(ctx, workdir, env, "read-tree", headOID); err != nil {
		return nil, fmt.Errorf("seed shadow index: %w", err)
	}
	addArgs := []string{"add", "-A", "--", "."}
	for _, ex := range excludePaths {
		clean := filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(ex), "./"))
		if clean != "" {
			addArgs = append(addArgs, ":(exclude)"+clean)
		}
	}
	if _, err := runGit(ctx, workdir, env, addArgs...); err != nil {
		return nil, fmt.Errorf("shadow git add: %w", err)
	}
	wtTreeOut, err := runGit(ctx, workdir, env, "write-tree")
	if err != nil {
		return nil, fmt.Errorf("shadow git write-tree: %w", err)
	}
	wtTreeOID := strings.TrimSpace(wtTreeOut)

	// 3. Create stash-like dual-parent commit: S_idx (p=H) and S_wt (p=H, p=S_idx).
	sIdxOut, err := runGit(ctx, workdir, nil,
		"-c", "user.name=Hermesh", "-c", "user.email=hermesh@localhost",
		"commit-tree", idxTreeOID, "-p", headOID, "-m", "hermesh migration index",
	)
	if err != nil {
		return nil, fmt.Errorf("commit index snapshot: %w", err)
	}
	sIdxOID := strings.TrimSpace(sIdxOut)

	sWtOut, err := runGit(ctx, workdir, nil,
		"-c", "user.name=Hermesh", "-c", "user.email=hermesh@localhost",
		"commit-tree", wtTreeOID, "-p", headOID, "-p", sIdxOID, "-m", "hermesh migration worktree",
	)
	if err != nil {
		return nil, fmt.Errorf("commit worktree snapshot: %w", err)
	}
	sWtOID := strings.TrimSpace(sWtOut)

	ref := MigrationRefPrefix + sanitizeRefSegment(migrationID)
	if _, err := runGit(ctx, workdir, nil, "update-ref", ref, sWtOID); err != nil {
		return nil, fmt.Errorf("pin migration ref: %w", err)
	}

	// 4. Check for case-insensitive path collisions in the worktree snapshot.
	hasCollision, collisionDetail := detectTreeCaseCollision(ctx, workdir, wtTreeOID)

	// 5. Collect existing session checkpoint refs newest-first (capped to 24 refs).
	var cpRefs []string
	if sessionID != "" {
		prefix := "refs/hermesh/checkpoints/" + sanitizeRefSegment(sessionID) + "/"
		if out, err := runGit(ctx, workdir, nil, "for-each-ref", "--sort=-committerdate", "--format=%(refname)", prefix); err == nil {
			for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
				line = strings.TrimSpace(line)
				if line != "" {
					cpRefs = append(cpRefs, line)
					if len(cpRefs) >= 24 {
						break
					}
				}
			}
		}
	}

	return &MigrationSnapshot{
		HeadOID:             headOID,
		Branch:              branch,
		SnapshotRef:         ref,
		WorktreeTreeOID:     wtTreeOID,
		IndexTreeOID:        idxTreeOID,
		CheckpointRefs:      cpRefs,
		HasCaseCollision:    hasCollision,
		CaseCollisionDetail: collisionDetail,
	}, nil
}

func detectTreeCaseCollision(ctx context.Context, dir, treeOID string) (bool, string) {
	out, err := runGit(ctx, dir, nil, "ls-tree", "-r", "--name-only", "-z", treeOID)
	if err != nil {
		return false, ""
	}
	seen := map[string]string{}
	for path := range strings.SplitSeq(out, "\x00") {
		if path == "" {
			continue
		}
		lower := strings.ToLower(path)
		if prev, ok := seen[lower]; ok && prev != path {
			return true, fmt.Sprintf("%s vs %s", prev, path)
		}
		seen[lower] = path
	}
	return false, ""
}

// DeleteMigrationRef removes the temporary refs/hermesh/migrate/<migrationID> ref.
func DeleteMigrationRef(ctx context.Context, repoPath, migrationID string) {
	if repoPath == "" || migrationID == "" {
		return
	}
	ref := MigrationRefPrefix + sanitizeRefSegment(migrationID)
	_, _ = runGit(ctx, repoPath, nil, "update-ref", "-d", ref)
}

// AdvertiseReceivePack returns the Git Smart HTTP info/refs advertisement for
// git-receive-pack on repoPath so a remote source can negotiate a minimal delta pack.
func AdvertiseReceivePack(ctx context.Context, repoPath string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", "receive-pack", "--stateless-rpc", "--advertise-refs", repoPath)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git receive-pack --advertise-refs: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	const hdr = "001f# service=git-receive-pack\n0000"
	out := make([]byte, 0, len(hdr)+stdout.Len())
	out = append(out, hdr...)
	out = append(out, stdout.Bytes()...)
	return out, nil
}

func pktLine(payload string) string {
	return fmt.Sprintf("%04x%s", len(payload)+4, payload)
}

// StreamGitSendPack executes native `git push` from repoPath against an ephemeral
// localhost Smart HTTP shim backed by targetInfoRefs, streaming the resulting
// packfile request body in 64 KiB chunks to writeChunk without touching disk.
func StreamGitSendPack(ctx context.Context, repoPath string, targetInfoRefs []byte, refspecs []string, writeChunk func([]byte) error) error {
	if len(refspecs) == 0 {
		return errors.New("refspecs required")
	}
	var tokBytes [16]byte
	if _, err := rand.Read(tokBytes[:]); err != nil {
		return err
	}
	token := hex.EncodeToString(tokBytes[:])

	// Extract destination ref names for the synthetic Smart HTTP OK response.
	dstRefs := make([]string, 0, len(refspecs))
	for _, spec := range refspecs {
		clean := strings.TrimPrefix(spec, "+")
		if _, dst, ok := strings.Cut(clean, ":"); ok && dst != "" {
			dstRefs = append(dstRefs, dst)
		} else if clean != "" {
			dstRefs = append(dstRefs, clean)
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen git send-pack bridge: %w", err)
	}
	defer ln.Close()

	var streamErr error
	mux := http.NewServeMux()
	mux.HandleFunc("/repo.git/info/refs", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/x-git-receive-pack-advertisement")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(targetInfoRefs)
	})
	mux.HandleFunc("/repo.git/git-receive-pack", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var body io.Reader = r.Body
		if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
			gz, gzErr := gzip.NewReader(r.Body)
			if gzErr != nil {
				streamErr = gzErr
				http.Error(w, gzErr.Error(), http.StatusBadRequest)
				return
			}
			defer gz.Close()
			body = gz
		}
		buf := make([]byte, MigrationChunkSize)
		for {
			n, rErr := body.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				if wErr := writeChunk(chunk); wErr != nil {
					streamErr = wErr
					http.Error(w, wErr.Error(), http.StatusInternalServerError)
					return
				}
			}
			if errors.Is(rErr, io.EOF) {
				break
			}
			if rErr != nil {
				streamErr = rErr
				http.Error(w, rErr.Error(), http.StatusInternalServerError)
				return
			}
		}
		w.Header().Set("Content-Type", "application/x-git-receive-pack-result")
		w.WriteHeader(http.StatusOK)
		var report strings.Builder
		report.WriteString(pktLine("unpack ok\n"))
		for _, dst := range dstRefs {
			report.WriteString(pktLine("ok " + dst + "\n"))
		}
		report.WriteString("0000")
		if bytes.Contains(targetInfoRefs, []byte("side-band-64k")) {
			// Wrap report-status stream in side-band channel 1 packets (max 64 KiB each).
			raw := report.String()
			for len(raw) > 0 {
				n := min(len(raw), 65000)
				_, _ = io.WriteString(w, pktLine("\x01"+raw[:n]))
				raw = raw[n:]
			}
			_, _ = io.WriteString(w, "0000")
		} else {
			_, _ = io.WriteString(w, report.String())
		}
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	args := []string{
		"-c", "core.hooksPath=/dev/null",
		"-c", "http.extraHeader=Authorization: Bearer " + token,
		"push", "--no-verify", "--quiet",
		fmt.Sprintf("http://%s/repo.git", ln.Addr().String()),
	}
	args = append(args, refspecs...)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repoPath
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if streamErr != nil {
			return streamErr
		}
		return fmt.Errorf("git push send-pack: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return streamErr
}

// ApplyGitReceivePack pipes an incoming Git receive-pack stream directly into
// `git receive-pack --stateless-rpc <repoPath>`, verifying unpack success.
func ApplyGitReceivePack(ctx context.Context, repoPath string, body io.Reader) (uint64, error) {
	cmd := exec.CommandContext(ctx, "git", "-c", "core.hooksPath=/dev/null", "-c", "receive.denyNonFastForwards=false", "receive-pack", "--stateless-rpc", repoPath)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")

	cr := &countingReader{r: body}
	cmd.Stdin = cr
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return cr.n, fmt.Errorf("git receive-pack: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	outStr := stdout.String()
	if strings.Contains(outStr, "unpack ") && !strings.Contains(outStr, "unpack ok") {
		return cr.n, fmt.Errorf("git receive-pack unpack failed: %s", strings.TrimSpace(outStr))
	}
	if strings.Contains(outStr, "\nng ") || strings.HasPrefix(outStr, "ng ") {
		return cr.n, fmt.Errorf("git receive-pack rejected ref: %s", strings.TrimSpace(outStr))
	}
	return cr.n, nil
}

type countingReader struct {
	r io.Reader
	n uint64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += uint64(n)
	return n, err
}

// pickSafeBranch finds a branch name that is neither checked out by another
// worktree nor pointing at a divergent commit in repoPath.
func pickSafeBranch(ctx context.Context, repoPath, preferred, headOID string) string {
	base := strings.TrimSpace(preferred)
	if base == "" || base == "HEAD" {
		base = "hermesh/migrated"
	}
	checkedOut := checkedOutBranches(ctx, repoPath)
	for i := 0; i < 64; i++ {
		cand := base
		if i > 0 {
			cand = fmt.Sprintf("%s-%d", base, i+1)
		}
		if checkedOut[cand] {
			continue
		}
		if existing, err := runGit(ctx, repoPath, nil, "rev-parse", "--verify", "--quiet", "refs/heads/"+cand+"^{commit}"); err == nil {
			if strings.TrimSpace(existing) != headOID {
				continue
			}
		}
		return cand
	}
	return fmt.Sprintf("%s-%d", base, time.Now().Unix())
}

func checkedOutBranches(ctx context.Context, repoPath string) map[string]bool {
	out, err := runGit(ctx, repoPath, nil, "worktree", "list", "--porcelain")
	if err != nil {
		return nil
	}
	res := map[string]bool{}
	for line := range strings.SplitSeq(out, "\n") {
		if b, ok := strings.CutPrefix(strings.TrimSpace(line), "branch refs/heads/"); ok {
			res[b] = true
		}
	}
	return res
}

// RestoreMigrationWorktree creates a new isolated worktree at the migrated HEAD,
// restores the exact working tree and staged index from refs/hermesh/migrate/<id>,
// copies target .worktreeinclude files, and deletes the ephemeral migration ref.
func RestoreMigrationWorktree(ctx context.Context, m *Manager, repoPath, newSessionID, migrationID, preferredBranch string) (wtPath, branch string, err error) {
	ref := MigrationRefPrefix + sanitizeRefSegment(migrationID)
	defer DeleteMigrationRef(context.Background(), repoPath, migrationID)

	headOut, err := runGit(ctx, repoPath, nil, "rev-parse", ref+"^1")
	if err != nil {
		return "", "", fmt.Errorf("resolve migration HEAD: %w", err)
	}
	headOID := strings.TrimSpace(headOut)

	sIdxOut, err := runGit(ctx, repoPath, nil, "rev-parse", ref+"^2")
	if err != nil {
		return "", "", fmt.Errorf("resolve migration index commit: %w", err)
	}
	sIdxOID := strings.TrimSpace(sIdxOut)

	branch = pickSafeBranch(ctx, repoPath, preferredBranch, headOID)
	unlock := m.lockRepo(repoPath)
	wtPath = m.WorktreePathForRepo(repoPath, newSessionID)
	if mkErr := os.MkdirAll(filepath.Dir(wtPath), 0o755); mkErr != nil {
		unlock()
		return "", "", fmt.Errorf("mkdir worktree parent: %w", mkErr)
	}
	if _, err := runGit(ctx, repoPath, nil, "worktree", "add", "-B", branch, wtPath, headOID); err != nil {
		unlock()
		return "", "", fmt.Errorf("create migrated worktree: %w", err)
	}
	unlock()

	rollback := func() {
		_ = m.RemoveWorktree(context.Background(), repoPath, wtPath)
	}

	// Restore exact working tree (tracked + untracked + modes + symlinks), preserving raw line endings.
	if _, err := runGit(ctx, wtPath, nil, "-c", "core.autocrlf=false", "read-tree", "--reset", "-u", ref+"^{tree}"); err != nil {
		rollback()
		return "", "", fmt.Errorf("restore migrated worktree files: %w", err)
	}
	// Restore exact staged index without touching working tree files.
	if _, err := runGit(ctx, wtPath, nil, "read-tree", sIdxOID+"^{tree}"); err != nil {
		rollback()
		return "", "", fmt.Errorf("restore migrated index state: %w", err)
	}

	// Copy target repository's own .worktreeinclude files if present.
	_ = CopyIncluded(ctx, repoPath, wtPath)
	return wtPath, branch, nil
}

// EstimateCheckoutBytes sums the tracked blob sizes of HEAD in repoPath so the
// target environment can budget disk space for creating a new worktree.
func EstimateCheckoutBytes(ctx context.Context, repoPath string) uint64 {
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := runGit(pctx, repoPath, nil, "ls-tree", "-r", "-l", "HEAD")
	if err != nil {
		return 0
	}
	var total uint64
	for line := range strings.SplitSeq(out, "\n") {
		tab := strings.IndexByte(line, '\t')
		if tab <= 0 {
			continue
		}
		fields := strings.Fields(line[:tab])
		if len(fields) >= 4 {
			if sz, err := strconv.ParseUint(fields[3], 10, 64); err == nil {
				total += sz
			}
		}
	}
	return total
}

// IsCaseInsensitiveFS probes whether dir resides on a case-insensitive filesystem.
func IsCaseInsensitiveFS(dir string) bool {
	if dir == "" {
		return false
	}
	probeA := filepath.Join(dir, fmt.Sprintf(".hermesh-case-probe-%d-a", time.Now().UnixNano()))
	probeB := strings.TrimSuffix(probeA, "-a") + "-A"
	f, err := os.OpenFile(probeA, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return false
	}
	_ = f.Close()
	defer os.Remove(probeA)
	_, err = os.Stat(probeB)
	return err == nil
}

// BuildMigrationRefspecs maps source migration & checkpoint refs to target refs.
func BuildMigrationRefspecs(migrationRef, oldSessionID, newSessionID string, checkpointRefs []string) []string {
	specs := []string{fmt.Sprintf("+%s:%s", migrationRef, migrationRef)}
	oldPrefix := "refs/hermesh/checkpoints/" + sanitizeRefSegment(oldSessionID) + "/"
	newPrefix := "refs/hermesh/checkpoints/" + sanitizeRefSegment(newSessionID) + "/"
	for _, ref := range checkpointRefs {
		if suffix, ok := strings.CutPrefix(ref, oldPrefix); ok && suffix != "" {
			specs = append(specs, fmt.Sprintf("+%s:%s%s", ref, newPrefix, suffix))
		}
	}
	return slices.Compact(specs)
}
