package vcs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	MigrationMaxDirtyBytes      uint64 = 256 << 20 // 256 MiB protocol cap
	MigrationMaxSingleFileBytes uint64 = 100 << 20 // 100 MiB single-file cap
	MigrationSoftDesktopBytes   uint64 = 50 << 20  // 50 MiB desktop soft confirm
	MigrationSoftMobileBytes    uint64 = 20 << 20  // 20 MiB mobile soft confirm
	MigrationChunkSize                 = 64 << 10  // 64 KiB streaming chunk
	MigrationRefPrefix                 = "refs/hermesh/migrate/"
	checkpointRefPrefix                = "refs/hermesh/checkpoints/"
	// migrationGitTimeout bounds one git command of a migration: snapshotting or
	// bundling a large repository takes longer than runGit's 60 s.
	migrationGitTimeout = 15 * time.Minute
)

// ErrShallowSource: the source is a shallow clone and the target does not have the
// commits at its shallow boundary, so the history to send is not all on the source.
var ErrShallowSource = errors.New("this environment has a shallow clone and the target lacks the commits it starts from; fetch the project's history on the target (or unshallow the source) and try again")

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
	// LFSFiles are changed files stored by Git LFS: their content is not in the
	// snapshot's objects, so the migration refuses them.
	LFSFiles []string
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
	gitlinks := map[string]bool{}
	if lsOut, lsErr := runGit(ctx, workdir, nil, "ls-files", "-s", "-z"); lsErr == nil {
		for rec := range strings.SplitSeq(lsOut, "\x00") {
			if meta, path, ok := strings.Cut(rec, "\t"); ok && strings.HasPrefix(meta, "160000 ") {
				gitlinks[path] = true
			}
		}
	}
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
		if gitlinks[path] {
			// A submodule with its own changes: they live in another repository the snapshot does not carry.
			scan.HasDirtySubmodules = true
			continue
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

	scan.LFSFiles = lfsFiles(ctx, workdir, allFiles)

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

func lfsFiles(ctx context.Context, workdir string, files []MigrationFile) []string {
	if len(files) == 0 {
		return nil
	}
	var in strings.Builder
	for _, f := range files {
		in.WriteString(f.Path)
		in.WriteByte(0)
	}
	out, err := runGitWithStdin(ctx, workdir, nil, in.String(), "check-attr", "-z", "--stdin", "filter")
	if err != nil {
		return nil
	}
	parts := strings.Split(out, "\x00")
	var res []string
	for i := 0; i+2 < len(parts); i += 3 {
		if parts[i+2] == "lfs" {
			res = append(res, parts[i])
		}
	}
	return res
}

func cleanExcludes(paths []string) []string {
	var out []string
	for _, p := range paths {
		if clean := filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(p), "./")); clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

// gitPathAbs is `git rev-parse --git-path name` in dir, made absolute.
func gitPathAbs(ctx context.Context, dir, name string) string {
	out, err := runGit(ctx, dir, nil, "rev-parse", "--git-path", name)
	if err != nil {
		return ""
	}
	p := strings.TrimSpace(out)
	if p != "" && !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	return p
}

// CreateMigrationSnapshot captures the exact working tree, staged index, and HEAD
// into an ephemeral stash-like Git commit pinned under refs/hermesh/migrate/<migrationID>,
// without modifying the real HEAD, branches, or index. excludePaths are left out of
// both trees: whatever they hold in HEAD stays, their changes (staged or not) do not travel.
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
	excluded := cleanExcludes(excludePaths)

	tmpDir, err := os.MkdirTemp("", "hermesh-mig-idx-*")
	if err != nil {
		return nil, fmt.Errorf("create shadow index dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	realIdx := gitPathAbs(ctx, workdir, "index")
	// seed makes a private index from a copy of the real one (its stat data spares
	// re-hashing the whole work tree) with the excluded paths put back as in HEAD.
	seed := func(name string) ([]string, error) {
		path := filepath.Join(tmpDir, name)
		env := []string{"GIT_INDEX_FILE=" + path}
		if realIdx == "" || copyFileIfExists(realIdx, path) != nil {
			if _, err := runGitTimeout(ctx, migrationGitTimeout, workdir, env, "read-tree", headOID); err != nil {
				return nil, fmt.Errorf("seed shadow index: %w", err)
			}
		}
		if len(excluded) > 0 {
			args := []string{"reset", "-q", headOID, "--"}
			for _, ex := range excluded {
				args = append(args, ":(literal)"+ex)
			}
			if _, err := runGitTimeout(ctx, migrationGitTimeout, workdir, env, args...); err != nil {
				return nil, fmt.Errorf("leave out skipped files: %w", err)
			}
		}
		return env, nil
	}

	// 1. The staged index, less the excluded paths.
	idxEnv, err := seed("index-staged")
	if err != nil {
		return nil, err
	}
	idxTreeOut, err := runGitTimeout(ctx, migrationGitTimeout, workdir, idxEnv, "write-tree")
	if err != nil {
		return nil, fmt.Errorf("write index tree: %w", err)
	}
	idxTreeOID := strings.TrimSpace(idxTreeOut)

	// 2. The full working tree, less the excluded paths.
	wtEnv, err := seed("index-worktree")
	if err != nil {
		return nil, err
	}
	addArgs := []string{"add", "-A", "--", "."}
	for _, ex := range excluded {
		addArgs = append(addArgs, ":(exclude,literal)"+ex)
	}
	if _, err := runGitTimeout(ctx, migrationGitTimeout, workdir, wtEnv, addArgs...); err != nil {
		return nil, fmt.Errorf("shadow git add: %w", err)
	}
	wtTreeOut, err := runGitTimeout(ctx, migrationGitTimeout, workdir, wtEnv, "write-tree")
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

	// 5. Every checkpoint of the session travels: the target copies all their records.
	var cpRefs []string
	if sessionID != "" {
		prefix := checkpointRefPrefix + sanitizeRefSegment(sessionID) + "/"
		if out, err := runGit(ctx, workdir, nil, "for-each-ref", "--format=%(refname)", prefix); err == nil {
			for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
				if line = strings.TrimSpace(line); line != "" {
					cpRefs = append(cpRefs, line)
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

func shallowCommits(ctx context.Context, dir string) []string {
	path := gitPathAbs(ctx, dir, "shallow")
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	for _, f := range strings.Fields(string(data)) {
		if isOID(f) {
			out = append(out, f)
		}
	}
	return out
}

// MigrationBaseCandidates lists commits the target may already have, for it to say
// which it does (HaveCommits): HEAD's first-parent ancestry (the newest 32, then every
// 2^k-th and the oldest), first-parent samples of recent merge other-parents and recent
// remote-tracking branch tips, and a shallow clone's boundary commits.
func MigrationBaseCandidates(ctx context.Context, workdir string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(oid string) bool {
		if isOID(oid) && !seen[oid] {
			seen[oid] = true
			out = append(out, oid)
			return true
		}
		return false
	}
	sampleLine := func(tip string, dense, maxCount int, includeOldest bool) {
		if !isOID(tip) && tip != "HEAD" {
			return
		}
		if tip != "HEAD" && seen[tip] {
			return
		}
		revs, err := runGitTimeout(ctx, migrationGitTimeout, workdir, nil, "rev-list", "--first-parent", fmt.Sprintf("--max-count=%d", maxCount), tip)
		if err != nil {
			return
		}
		lines := strings.Fields(revs)
		for i, oid := range lines {
			if i > 0 && seen[oid] {
				break
			}
			if i < dense || i&(i-1) == 0 {
				add(oid)
			}
		}
		if includeOldest && len(lines) > 0 {
			add(lines[len(lines)-1])
		}
	}

	sampleLine("HEAD", 32, 65536, true)

	// Non-first parents of recent merges along HEAD's first-parent line
	// (e.g. a feature branch that merged origin/main), sampled along their own
	// first-parent ancestry so a target slightly behind main still matches.
	if parents, err := runGitTimeout(ctx, migrationGitTimeout, workdir, nil, "rev-list", "--first-parent", "--merges", "--max-count=16", "--format=%P", "HEAD"); err == nil {
		for line := range strings.SplitSeq(parents, "\n") {
			if strings.HasPrefix(line, "commit ") {
				continue
			}
			fields := strings.Fields(line)
			for i := 1; i < len(fields); i++ {
				sampleLine(fields[i], 16, 4096, false)
			}
		}
	}
	// Recent remote-tracking branch tips and their recent first-parent ancestry.
	if tips, err := runGitTimeout(ctx, migrationGitTimeout, workdir, nil, "for-each-ref", "--sort=-committerdate", "--count=16", "--format=%(objectname)", "refs/remotes/"); err == nil {
		for _, oid := range strings.Fields(tips) {
			sampleLine(oid, 16, 4096, false)
		}
	}
	for _, oid := range shallowCommits(ctx, workdir) {
		add(oid)
	}
	return out
}

func pathMatchesExcluded(p string, excluded []string) bool {
	if p == "" || len(excluded) == 0 {
		return false
	}
	for _, ex := range excluded {
		if p == ex || strings.HasPrefix(p, ex+"/") {
			return true
		}
	}
	return false
}

func checkpointOrdinal(ref string) int {
	if idx := strings.LastIndex(ref, "/"); idx >= 0 {
		if n, err := strconv.Atoi(ref[idx+1:]); err == nil {
			return n
		}
	}
	return -1
}

// migrationMeasureMaxBytes bounds what one measurement may pack in memory: a checkpoint
// whose objects take more than this on disk is over any budget without packing it.
const migrationMeasureMaxBytes = 32 << 20

// packedExtraBytes is how many bytes refs add to a transfer whose receiver holds every
// commit in nots (each "^<commit>"): git packs only the objects those commits' trees
// lack, as deltas against them, which is what the bundle does with them. A checkpoint is
// a commit with no parent, so plain "^commit" would leave its whole tree in the count:
// --objects-edge-aggressive and --shallow make the trees of all of nots the base. The
// cost follows what refs add, not the size of the snapshot.
func packedExtraBytes(ctx context.Context, repoPath string, refs, nots []string) (uint64, error) {
	args := append(append([]string{"rev-list", "--objects-edge-aggressive"}, refs...), nots...)
	list, err := runGitTimeout(ctx, migrationGitTimeout, repoPath, nil, args...)
	if err != nil {
		return 0, err
	}
	var oids strings.Builder
	for line := range strings.SplitSeq(list, "\n") {
		if oid, _, _ := strings.Cut(strings.TrimSpace(line), " "); isOID(oid) {
			oids.WriteString(oid + "\n")
		}
	}
	if oids.Len() == 0 {
		return 0, nil
	}
	sizes, err := runGitWithStdin(ctx, repoPath, nil, oids.String(), "cat-file", "--batch-check=%(objectsize:disk)")
	if err != nil {
		return 0, err
	}
	var onDisk uint64
	for line := range strings.SplitSeq(sizes, "\n") {
		if n, pErr := strconv.ParseUint(strings.TrimSpace(line), 10, 64); pErr == nil {
			onDisk += n
		}
	}
	if onDisk > migrationMeasureMaxBytes {
		return onDisk, nil
	}
	revs := strings.Join(append(append([]string(nil), refs...), nots...), "\n") + "\n"
	pack, err := runGitWithStdin(ctx, repoPath, nil, revs, "pack-objects", "--revs", "--thin", "--shallow", "--stdout", "-q")
	if err != nil {
		return 0, err
	}
	return uint64(len(pack)), nil
}

// FilterMigrationCheckpoints returns the subset of cpRefs that are safe and within budget
// to include in the migration bundle alongside snapRef:
//   - any checkpoint that introduces a blob at an excluded path (not already in snapRef/haves)
//     is dropped so skipped files never travel via older checkpoints;
//   - a checkpoint costs what it adds to the transfer, packed (so repeated small edits to
//     large text files like lockfiles stay): one that adds more than perRefMaxBytes
//     (e.g. a large artifact deleted before migration), or pushes the checkpoints' total
//     over totalMaxBytes, is dropped (newest checkpoints are prioritized).
func FilterMigrationCheckpoints(ctx context.Context, repoPath, snapRef string, cpRefs, haves, excludePaths []string, perRefMaxBytes, totalMaxBytes uint64) []string {
	if len(cpRefs) == 0 {
		return nil
	}
	excluded := cleanExcludes(excludePaths)
	nots := []string{"^" + snapRef}
	for _, h := range HaveCommits(ctx, repoPath, haves) {
		nots = append(nots, "^"+h)
	}

	// Pass 1: drop any checkpoint that introduces a blob at an excluded path.
	ordered := append([]string(nil), cpRefs...)
	sort.Slice(ordered, func(i, j int) bool {
		return checkpointOrdinal(ordered[i]) > checkpointOrdinal(ordered[j])
	})
	var safe []string
	if len(excluded) == 0 {
		safe = ordered
	} else {
		for _, cpRef := range ordered {
			args := append([]string{"rev-list", "--objects", cpRef}, nots...)
			out, err := runGitTimeout(ctx, migrationGitTimeout, repoPath, nil, args...)
			if err != nil {
				continue
			}
			hasExcluded := false
			for line := range strings.SplitSeq(out, "\n") {
				_, path, _ := strings.Cut(strings.TrimSpace(line), " ")
				if pathMatchesExcluded(path, excluded) {
					hasExcluded = true
					break
				}
			}
			if !hasExcluded {
				safe = append(safe, cpRef)
			}
		}
	}
	if len(safe) == 0 {
		return nil
	}

	// Pass 2: the budget. Most sessions' checkpoints all fit under the smaller limit
	// together, which one measurement shows; otherwise each is measured, newest first,
	// against the snapshot and the checkpoints already kept.
	fits := func(n, limit uint64) bool { return limit == 0 || n <= limit }
	kept := safe
	if all, err := packedExtraBytes(ctx, repoPath, safe, nots); err != nil || !fits(all, perRefMaxBytes) || !fits(all, totalMaxBytes) {
		kept = nil
		var total uint64
		for _, cpRef := range safe {
			n, err := packedExtraBytes(ctx, repoPath, []string{cpRef}, nots)
			if err != nil || !fits(n, perRefMaxBytes) || !fits(total+n, totalMaxBytes) {
				continue
			}
			kept = append(kept, cpRef)
			total += n
			nots = append(nots, "^"+cpRef)
		}
	}
	sort.Slice(kept, func(i, j int) bool {
		return checkpointOrdinal(kept[i]) < checkpointOrdinal(kept[j])
	})
	return kept
}

// IsIgnoredUntrackedPath reports whether relPath is untracked in workdir's git index
// AND matched by git's ignore rules (e.g. .gitignore).
func IsIgnoredUntrackedPath(ctx context.Context, workdir, relPath string) bool {
	if workdir == "" || relPath == "" {
		return false
	}
	slash := filepath.ToSlash(relPath)
	if _, err := runGit(ctx, workdir, nil, "ls-files", "--error-unmatch", "--", ":(literal)"+slash); err == nil {
		return false // tracked in git index
	}
	// git check-ignore takes plain paths (not pathspec magic like :(literal)).
	_, err := runGit(ctx, workdir, nil, "check-ignore", "-q", "--", slash)
	return err == nil
}

// BranchUpstream returns the upstream remote-tracking ref (e.g. "origin/hermesh/s_123")
// configured for branch in workdir, or "" if none is configured.
func BranchUpstream(ctx context.Context, workdir, branch string) string {
	if workdir == "" || strings.TrimSpace(branch) == "" {
		return ""
	}
	remote, err := runGit(ctx, workdir, nil, "config", "--get", "branch."+branch+".remote")
	if err != nil {
		return ""
	}
	mergeRef, err := runGit(ctx, workdir, nil, "config", "--get", "branch."+branch+".merge")
	if err != nil {
		return ""
	}
	remote = strings.TrimSpace(remote)
	mergeRef = strings.TrimSpace(mergeRef)
	remoteBranch, ok := strings.CutPrefix(mergeRef, "refs/heads/")
	if !ok || remote == "" || remoteBranch == "" {
		return ""
	}
	return remote + "/" + remoteBranch
}

// SetBranchUpstream configures branch in repoPath/wtPath to track upstream
// (formatted as "<remote>/<remoteBranch>"). It does a short best-effort fetch of
// the remote-tracking ref if missing so @{u} resolves immediately when online.
func SetBranchUpstream(ctx context.Context, repoPath, wtPath, branch, upstream string) {
	remote, remoteBranch, ok := strings.Cut(strings.TrimSpace(upstream), "/")
	if !ok || remote == "" || remoteBranch == "" || strings.TrimSpace(branch) == "" {
		return
	}
	// Only configure if this remote exists in the target repository.
	if _, err := runGit(ctx, repoPath, nil, "remote", "get-url", remote); err != nil {
		return
	}
	// Always write local branch tracking config first (no network needed).
	_, _ = runGit(ctx, wtPath, nil, "config", "branch."+branch+".remote", remote)
	_, _ = runGit(ctx, wtPath, nil, "config", "branch."+branch+".merge", "refs/heads/"+remoteBranch)
	trackingRef := "refs/remotes/" + remote + "/" + remoteBranch
	if _, err := runGit(ctx, repoPath, nil, "rev-parse", "--verify", "--quiet", trackingRef); err != nil {
		// Best-effort short fetch bounded by caller ctx so @{u} resolves immediately when online.
		_, _ = runGitTimeout(ctx, 5*time.Second, repoPath, nil, "fetch", "--quiet", remote, "refs/heads/"+remoteBranch+":"+trackingRef)
	}
}

// HaveCommits returns the candidates that are commits in repoPath.
func HaveCommits(ctx context.Context, repoPath string, candidates []string) []string {
	var in strings.Builder
	for _, c := range candidates {
		if isOID(c) {
			in.WriteString(c)
			in.WriteByte('\n')
		}
	}
	if in.Len() == 0 {
		return nil
	}
	out, err := runGitWithStdin(ctx, repoPath, nil, in.String(), "cat-file", "--batch-check=%(objectname) %(objecttype)")
	if err != nil {
		return nil
	}
	var res []string
	for line := range strings.SplitSeq(out, "\n") {
		if oid, typ, ok := strings.Cut(strings.TrimSpace(line), " "); ok && typ == "commit" {
			res = append(res, oid)
		}
	}
	return res
}

// CreateMigrationBundle writes refs, and everything they reach that haves (commits the
// target has) do not, to a git bundle at bundlePath. It returns the bundle's size and
// SHA-256. A shallow source whose boundary the target lacks gets ErrShallowSource:
// the history the target would need is not on this machine.
func CreateMigrationBundle(ctx context.Context, repoPath, bundlePath string, refs, haves []string) (uint64, string, error) {
	if len(refs) == 0 {
		return 0, "", errors.New("no refs to bundle")
	}
	var nots []string
	for _, h := range HaveCommits(ctx, repoPath, haves) {
		nots = append(nots, "^"+h)
	}
	if shallow := shallowCommits(ctx, repoPath); len(shallow) > 0 {
		out, err := runGitTimeout(ctx, migrationGitTimeout, repoPath, nil, append(append([]string{"rev-list"}, refs...), nots...)...)
		if err != nil {
			return 0, "", fmt.Errorf("list commits to send: %w", err)
		}
		sending := map[string]bool{}
		for _, oid := range strings.Fields(out) {
			sending[oid] = true
		}
		for _, s := range shallow {
			if sending[s] {
				return 0, "", ErrShallowSource
			}
		}
	}
	args := append([]string{"bundle", "create", "-q", bundlePath}, refs...)
	if _, err := runGitTimeout(ctx, migrationGitTimeout, repoPath, nil, append(args, nots...)...); err != nil {
		return 0, "", fmt.Errorf("create migration bundle: %w", err)
	}
	f, err := os.Open(bundlePath)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return 0, "", err
	}
	return uint64(n), hex.EncodeToString(h.Sum(nil)), nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// FetchMigrationBundle checks the bundle at bundlePath against repoPath and fetches
// from it only this migration's refs: its snapshot ref, and the old session's
// checkpoints renamed to the new session's. Every other ref in the bundle is ignored,
// so a source cannot move the target's branches or tags.
func FetchMigrationBundle(ctx context.Context, repoPath, bundlePath, migrationID, oldSessionID, newSessionID string) error {
	if _, err := runGitTimeout(ctx, migrationGitTimeout, repoPath, nil, "bundle", "verify", "-q", bundlePath); err != nil {
		return fmt.Errorf("verify migration bundle: %w", err)
	}
	heads, err := runGitTimeout(ctx, migrationGitTimeout, repoPath, nil, "bundle", "list-heads", bundlePath)
	if err != nil {
		return fmt.Errorf("read migration bundle: %w", err)
	}
	migRef := MigrationRefPrefix + sanitizeRefSegment(migrationID)
	oldPrefix := checkpointRefPrefix + sanitizeRefSegment(oldSessionID) + "/"
	newPrefix := checkpointRefPrefix + sanitizeRefSegment(newSessionID) + "/"
	want := map[string]string{}
	var specs []string
	for line := range strings.SplitSeq(heads, "\n") {
		oid, ref, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || !isOID(oid) {
			continue
		}
		var dst string
		switch suffix, isCp := strings.CutPrefix(ref, oldPrefix); {
		case ref == migRef:
			dst = migRef
		case oldSessionID != "" && newSessionID != "" && isCp && isDigits(suffix):
			dst = newPrefix + suffix
		default:
			continue
		}
		if _, dup := want[dst]; dup {
			continue
		}
		want[dst] = oid
		specs = append(specs, "+"+ref+":"+dst)
	}
	if want[migRef] == "" {
		return fmt.Errorf("migration bundle does not carry %s", migRef)
	}
	args := []string{"-c", "fetch.writeCommitGraph=false", "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", bundlePath}
	if _, err := runGitTimeout(ctx, migrationGitTimeout, repoPath, nil, append(args, specs...)...); err != nil {
		return fmt.Errorf("fetch migration bundle: %w", err)
	}
	for dst, oid := range want {
		got, err := runGit(ctx, repoPath, nil, "rev-parse", "--verify", "--quiet", dst)
		if err != nil || strings.TrimSpace(got) != oid {
			return fmt.Errorf("migration ref %s did not arrive", dst)
		}
	}
	return nil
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

// DeleteLocalBranch removes refs/heads/<branch> if present.
func DeleteLocalBranch(ctx context.Context, repoPath, branch string) {
	if repoPath == "" || strings.TrimSpace(branch) == "" {
		return
	}
	_, _ = runGit(ctx, repoPath, nil, "update-ref", "-d", "refs/heads/"+branch)
}

// RestoreMigrationWorktree creates a new isolated worktree at the migrated HEAD,
// restores the exact working tree and staged index from refs/hermesh/migrate/<id>,
// copies target .worktreeinclude files, and deletes the ephemeral migration ref.
// An existing branch is only used when it already points at the migrated HEAD; it is never reset.
// createdBranch reports whether branch was newly created by this call.
func RestoreMigrationWorktree(ctx context.Context, m *Manager, repoPath, newSessionID, migrationID, preferredBranch string) (wtPath, branch string, createdBranch bool, err error) {
	ref := MigrationRefPrefix + sanitizeRefSegment(migrationID)
	defer DeleteMigrationRef(context.Background(), repoPath, migrationID)

	headOut, err := runGit(ctx, repoPath, nil, "rev-parse", ref+"^1")
	if err != nil {
		return "", "", false, fmt.Errorf("resolve migration HEAD: %w", err)
	}
	headOID := strings.TrimSpace(headOut)

	sIdxOut, err := runGit(ctx, repoPath, nil, "rev-parse", ref+"^2")
	if err != nil {
		return "", "", false, fmt.Errorf("resolve migration index commit: %w", err)
	}
	sIdxOID := strings.TrimSpace(sIdxOut)

	branch = pickSafeBranch(ctx, repoPath, preferredBranch, headOID)
	unlock := m.lockRepo(repoPath)
	wtPath = m.WorktreePathForRepo(repoPath, newSessionID)
	if mkErr := os.MkdirAll(filepath.Dir(wtPath), 0o755); mkErr != nil {
		unlock()
		return "", "", false, fmt.Errorf("mkdir worktree parent: %w", mkErr)
	}
	existed := HasLocalBranch(ctx, repoPath, branch)
	addArgs := []string{"worktree", "add", "-b", branch, wtPath, headOID}
	if existed {
		addArgs = []string{"worktree", "add", wtPath, branch}
	}
	if _, err := runGitTimeout(ctx, migrationGitTimeout, repoPath, nil, addArgs...); err != nil {
		unlock()
		return "", "", false, fmt.Errorf("create migrated worktree: %w", err)
	}
	createdBranch = !existed
	unlock()

	rollback := func() {
		_ = m.RemoveWorktree(context.Background(), repoPath, wtPath)
		if createdBranch {
			DeleteLocalBranch(context.Background(), repoPath, branch)
		}
	}

	// Restore exact working tree (tracked + untracked + modes + symlinks), preserving raw line endings.
	if _, err := runGitTimeout(ctx, migrationGitTimeout, wtPath, nil, "-c", "core.autocrlf=false", "read-tree", "--reset", "-u", ref+"^{tree}"); err != nil {
		rollback()
		return "", "", false, fmt.Errorf("restore migrated worktree files: %w", err)
	}
	// Restore exact staged index without touching working tree files.
	if _, err := runGitTimeout(ctx, migrationGitTimeout, wtPath, nil, "read-tree", sIdxOID+"^{tree}"); err != nil {
		rollback()
		return "", "", false, fmt.Errorf("restore migrated index state: %w", err)
	}

	// Copy target repository's own .worktreeinclude files if present.
	_ = CopyIncluded(ctx, repoPath, wtPath)
	return wtPath, branch, createdBranch, nil
}

func flipCase(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsUpper(r) {
			return unicode.ToLower(r)
		}
		return unicode.ToUpper(r)
	}, s)
}

// IsCaseInsensitiveFS reports whether dir's filesystem ignores case. It writes
// nothing: it looks up an entry of dir (or dir itself) again with its name's case flipped.
func IsCaseInsensitiveFS(dir string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil || dir == "" {
		return false
	}
	var names []string
	if entries, err := os.ReadDir(abs); err == nil {
		for i, e := range entries {
			if i >= 64 {
				break
			}
			names = append(names, filepath.Join(abs, e.Name()))
		}
	}
	names = append(names, abs)
	for _, p := range names {
		base := filepath.Base(p)
		flipped := flipCase(base)
		if flipped == base {
			continue
		}
		st1, err1 := os.Lstat(p)
		st2, err2 := os.Lstat(filepath.Join(filepath.Dir(p), flipped))
		return err1 == nil && err2 == nil && os.SameFile(st1, st2)
	}
	return false
}
