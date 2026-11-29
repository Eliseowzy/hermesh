// Package vcs provides Git worktree isolation, shadow-index tree checkpoints
// (without polluting the user's index or commit log), unified diffs, and
// checkpoint file rollback for Hermesh sessions.
package vcs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/shellenv"
)

type Manager struct {
	worktreesRoot string
	mu            sync.Mutex
	repoLocks     map[string]*sync.Mutex
	worktreeLocks map[string]*worktreeLock
}

type worktreeLock struct {
	sync.Mutex
	waiting int
}

func NewManager(worktreesRoot string) *Manager {
	return &Manager{
		worktreesRoot: worktreesRoot,
		repoLocks:     map[string]*sync.Mutex{},
		worktreeLocks: map[string]*worktreeLock{},
	}
}

// lockWorktree lets one PrepareWorktree at a time work on a worktree: a session's folder is
// asked for from several places at once, and each would clear what the other is making.
// Worktrees of different sessions are made side by side, in one repository too.
func (m *Manager) lockWorktree(path string) func() {
	m.mu.Lock()
	lk := m.worktreeLocks[path]
	if lk == nil {
		lk = &worktreeLock{}
		m.worktreeLocks[path] = lk
	}
	lk.waiting++
	m.mu.Unlock()
	lk.Lock()
	return func() {
		lk.Unlock()
		m.mu.Lock()
		if lk.waiting--; lk.waiting == 0 {
			delete(m.worktreeLocks, path)
		}
		m.mu.Unlock()
	}
}

func (m *Manager) WorktreesRoot() string { return m.worktreesRoot }

func (m *Manager) lockRepo(repoPath string) func() {
	m.mu.Lock()
	lk := m.repoLocks[repoPath]
	if lk == nil {
		lk = &sync.Mutex{}
		m.repoLocks[repoPath] = lk
	}
	m.mu.Unlock()
	lk.Lock()
	return lk.Unlock
}

func IsGitRepo(ctx context.Context, dir string) bool {
	out, err := runGit(ctx, dir, nil, "rev-parse", "--is-inside-work-tree")
	return err == nil && strings.TrimSpace(out) == "true"
}

func CurrentBranch(ctx context.Context, dir string) string {
	out, err := runGit(ctx, dir, nil, "symbolic-ref", "--short", "-q", "HEAD")
	if err == nil && strings.TrimSpace(out) != "" {
		return strings.TrimSpace(out)
	}
	out, err = runGit(ctx, dir, nil, "rev-parse", "--short", "HEAD")
	if err == nil {
		return strings.TrimSpace(out)
	}
	return ""
}

func (m *Manager) SwitchBranch(ctx context.Context, dir, branch string) error {
	unlock := m.lockRepo(dir)
	defer unlock()
	if CurrentBranch(ctx, dir) == branch {
		return nil
	}
	out, err := runGit(ctx, dir, nil, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return fmt.Errorf("read the status of %s: %w", dir, err)
	}
	if strings.TrimSpace(out) != "" {
		return fmt.Errorf("%s has uncommitted changes; commit or stash them before switching to %s", dir, branch)
	}
	if _, err := runGit(ctx, dir, nil, "switch", branch); err != nil {
		return fmt.Errorf("switch %s to %s: %w", dir, branch, err)
	}
	return nil
}

func FetchBase(ctx context.Context, dir, base string) (string, error) {
	if base == "" || base == "HEAD" {
		base = CurrentBranch(ctx, dir)
	}
	if _, err := runGit(ctx, dir, nil, "fetch", "origin", base); err != nil {
		return "", fmt.Errorf("fetch %s from origin: %w", base, err)
	}
	return "origin/" + base, nil
}

// WorktreePath is where sessionID's worktree is, or will be.
func (m *Manager) WorktreePath(sessionID string) string {
	return filepath.Join(m.worktreesRoot, sessionID)
}

// PrepareWorktree creates or restores an isolated git worktree for sessionID. created: git
// checked it out just now, so it holds its commit's files and nothing else. A folder that is
// there and empty is used as it is (an agent's process may be starting in it).
func (m *Manager) PrepareWorktree(ctx context.Context, repoPath, sessionID, baseRef, branch string) (worktreePath, resolvedBranch string, created bool, err error) {
	if !IsGitRepo(ctx, repoPath) {
		return "", "", false, fmt.Errorf("project directory %q is not a git repository", repoPath)
	}
	if err := os.MkdirAll(m.worktreesRoot, 0o755); err != nil {
		return "", "", false, err
	}
	wtPath := m.WorktreePath(sessionID)
	defer m.lockWorktree(wtPath)()
	if branch == "" {
		branch = "hermesh/" + sessionID
	}
	if baseRef == "" {
		baseRef = "HEAD"
	}

	if st, statErr := os.Stat(wtPath); statErr == nil && st.IsDir() && IsGitRepo(ctx, wtPath) {
		return wtPath, branch, false, nil
	}
	if !emptyDir(wtPath) {
		_ = os.RemoveAll(wtPath)
	}

	if _, bErr := runGit(ctx, repoPath, nil, "rev-parse", "--verify", "refs/heads/"+branch); bErr == nil {
		if err := addWorktree(ctx, repoPath, wtPath, branch, ""); err != nil {
			return "", "", false, fmt.Errorf("restore worktree on branch %s: %w", branch, err)
		}
		return wtPath, branch, true, nil
	}
	if _, err := runGit(ctx, repoPath, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", baseRef+"^{commit}"); err != nil {
		return "", "", false, &BaseRefError{Ref: baseRef}
	}
	if err := addWorktree(ctx, repoPath, wtPath, branch, baseRef); err != nil {
		return "", "", false, fmt.Errorf("create worktree from %s: %w", baseRef, err)
	}
	return wtPath, branch, true, nil
}

func emptyDir(path string) bool {
	entries, err := os.ReadDir(path)
	return err == nil && len(entries) == 0
}

// addWorktree runs git worktree add at wtPath: of a new branch off baseRef, or of the branch
// there is when baseRef is "". Sessions that start together add worktrees to one repository
// with no lock of ours, so a try that lost the race for one of git's lock files is made
// again; and what a worktree deleted behind git's back left registered is pruned, once, when
// a try fails otherwise. Files are checked out by two workers: a quarter faster for one
// worktree, and no slower for eight made at once, as four are (docs/perf.md §6).
func addWorktree(ctx context.Context, repoPath, wtPath, branch, baseRef string) error {
	newBranch, pruned := baseRef != "", false
	for attempt := 0; ; attempt++ {
		args := []string{"-c", "checkout.workers=2", "worktree", "add", wtPath, branch}
		if newBranch {
			args = []string{"-c", "checkout.workers=2", "worktree", "add", "-b", branch, wtPath, baseRef}
		}
		_, err := runGit(ctx, repoPath, nil, args...)
		if err == nil || ctx.Err() != nil {
			return err
		}
		msg := err.Error()
		switch {
		case attempt < 4 && (strings.Contains(msg, ".lock") || strings.Contains(msg, "could not lock") || strings.Contains(msg, "failed to read .git/worktrees")):
			time.Sleep(time.Duration(20*(attempt+1)) * time.Millisecond)
		case !pruned:
			pruned = true
			_, _ = runGit(ctx, repoPath, nil, "worktree", "prune")
		default:
			return err
		}
		// The try that failed may have made the branch, and left files.
		if newBranch {
			_, bErr := runGit(ctx, repoPath, nil, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
			newBranch = bErr != nil
		}
		if !emptyDir(wtPath) {
			_ = os.RemoveAll(wtPath)
		}
	}
}

type BaseRefError struct {
	Ref     string
	Looked  bool
	Remotes []string
	Fetch   error
}

func (e *BaseRefError) Error() string {
	return fmt.Sprintf("base ref %q does not resolve to a commit in the local repository%s", e.Ref, e.Upstream())
}

func (e *BaseRefError) Upstream() string {
	switch {
	case !e.Looked:
		return ""
	case e.Fetch != nil:
		return ", and fetching it failed: " + strings.ReplaceAll(e.Fetch.Error(), "\n", "; ")
	case len(e.Remotes) == 0:
		return ", which has no remote to fetch it from"
	case len(e.Remotes) == 1:
		return " or on its remote " + e.Remotes[0]
	}
	return " or on its remotes " + strings.Join(e.Remotes, ", ")
}

type upstreamRef struct{ src, dst string }

var commitIDRE = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

func upstreamRefs(baseRef, r string, remotes []string) []upstreamRef {
	switch {
	case commitIDRE.MatchString(baseRef):
		return []upstreamRef{{baseRef, ""}}
	case strings.HasPrefix(baseRef, "refs/tags/"):
		return []upstreamRef{{baseRef, baseRef}}
	case strings.HasPrefix(baseRef, "refs/heads/"):
		return []upstreamRef{{baseRef, "refs/remotes/" + r + "/" + strings.TrimPrefix(baseRef, "refs/heads/")}}
	case strings.HasPrefix(baseRef, "refs/"):
		return nil
	}
	for _, other := range remotes {
		if b, ok := strings.CutPrefix(baseRef, other+"/"); ok {
			if other != r {
				return nil
			}
			return []upstreamRef{{"refs/heads/" + b, "refs/remotes/" + r + "/" + b}}
		}
	}
	return []upstreamRef{{"refs/tags/" + baseRef, "refs/tags/" + baseRef}, {"refs/heads/" + baseRef, "refs/remotes/" + r + "/" + baseRef}}
}

func validRefs(ctx context.Context, repo string, names ...string) bool {
	for _, n := range names {
		if _, err := runGit(ctx, repo, nil, "check-ref-format", n); err != nil {
			return false
		}
	}
	return true
}

func isCommit(ctx context.Context, repo, ref string) bool {
	_, err := runGit(ctx, repo, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	return err == nil
}

// FetchRef fetches a missing base ref alone from the repository's remotes (origin first).
func (m *Manager) FetchRef(ctx context.Context, repo, baseRef string) (local, remote string, err error) {
	if strings.HasPrefix(baseRef, "-") || strings.TrimSpace(baseRef) == "" {
		return "", "", &BaseRefError{Ref: baseRef}
	}
	unlock := m.lockRepo("fetch:" + repo)
	defer unlock()
	if isCommit(ctx, repo, baseRef) {
		return baseRef, "", nil
	}
	if _, err := runGit(ctx, repo, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", baseRef+"^{object}"); err == nil {
		return "", "", &BaseRefError{Ref: baseRef}
	}
	out, err := runGit(ctx, repo, nil, "remote")
	if err != nil {
		return "", "", err
	}
	remotes := strings.Fields(out)
	if i := slices.Index(remotes, "origin"); i > 0 {
		remotes = append([]string{"origin"}, slices.Delete(remotes, i, i+1)...)
	}
	missing := &BaseRefError{Ref: baseRef, Looked: true, Remotes: remotes}
	var failed []error
	gitRemote := func(args ...string) (string, error) {
		rctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		return runGit(rctx, repo, shellenv.Environ(), args...)
	}
	fetch := func(r, refspec string) bool {
		_, fErr := gitRemote("fetch", "--quiet", "--no-tags", "--no-recurse-submodules", r, refspec)
		if fErr != nil {
			failed = append(failed, fmt.Errorf("%s: %w", r, fErr))
		}
		return fErr == nil
	}
	for _, r := range remotes {
		wants := slices.DeleteFunc(upstreamRefs(baseRef, r, remotes), func(u upstreamRef) bool {
			return u.dst != "" && !validRefs(ctx, repo, u.src, u.dst)
		})
		switch {
		case len(wants) == 0:
			continue
		case wants[0].dst == "":
			if fetch(r, baseRef) && isCommit(ctx, repo, baseRef) {
				return baseRef, r, nil
			}
			continue
		}
		args := []string{"ls-remote", r}
		for _, u := range wants {
			args = append(args, u.src)
		}
		lsOut, lsErr := gitRemote(args...)
		if lsErr != nil {
			failed = append(failed, fmt.Errorf("%s: %w", r, lsErr))
			continue
		}
		there := map[string]bool{}
		for _, line := range strings.Split(lsOut, "\n") {
			if _, name, ok := strings.Cut(line, "\t"); ok {
				there[strings.TrimSpace(name)] = true
			}
		}
		for _, u := range wants {
			if !there[u.src] {
				continue
			}
			refspec := u.src + ":" + u.dst
			if strings.HasPrefix(u.dst, "refs/remotes/") {
				refspec = "+" + refspec
			}
			if fetch(r, refspec) && isCommit(ctx, repo, u.dst) {
				return u.dst, r, nil
			}
			break
		}
	}
	missing.Fetch = errors.Join(failed...)
	return "", "", missing
}

// RemoveWorktree detaches and deletes a session's isolated worktree while leaving its branch intact.
func (m *Manager) RemoveWorktree(ctx context.Context, repoPath, worktreePath string) error {
	if worktreePath == "" {
		return nil
	}
	rmErr := removeAllForce(worktreePath)
	if repoPath != "" {
		_, _ = runGit(ctx, repoPath, nil, "worktree", "prune")
	}
	return rmErr
}

func removeAllForce(path string) error {
	if err := os.RemoveAll(path); err == nil {
		return nil
	}
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			_ = os.Chmod(p, 0o700)
		} else {
			_ = os.Chmod(p, 0o600)
		}
		return nil
	})
	return os.RemoveAll(path)
}

// SnapshotWorkingTree computes the git tree OID of workdir's current files (tracked + untracked,
// excluding standard gitignore) via a throwaway shadow index without touching the real index.
func (m *Manager) SnapshotWorkingTree(ctx context.Context, workdir string) (treeOID, headOID string, err error) {
	return m.snapshotWorkingTree(ctx, workdir)
}

func (m *Manager) snapshotWorkingTree(ctx context.Context, workdir string) (treeOID, headOID string, err error) {
	tmpDir, err := os.MkdirTemp("", "hermesh-idx-*")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(tmpDir)
	shadowIndex := filepath.Join(tmpDir, "index")

	hOut, headErr := runGit(ctx, workdir, nil, "rev-parse", "--verify", "HEAD")
	headOID = strings.TrimSpace(hOut)
	env := []string{"GIT_INDEX_FILE=" + shadowIndex}
	if headErr == nil && headOID != "" {
		if realGitDir, gErr := runGit(ctx, workdir, nil, "rev-parse", "--git-dir"); gErr == nil {
			realIndex := strings.TrimSpace(realGitDir)
			if !filepath.IsAbs(realIndex) {
				realIndex = filepath.Join(workdir, realIndex)
			}
			realIndex = filepath.Join(realIndex, "index")
			_ = copyFileIfExists(realIndex, shadowIndex)
		}
	}

	if _, err := runGit(ctx, workdir, env, "add", "-A"); err != nil {
		return "", "", fmt.Errorf("shadow git add: %w", err)
	}
	treeOut, err := runGit(ctx, workdir, env, "write-tree")
	if err != nil {
		return "", "", fmt.Errorf("shadow git write-tree: %w", err)
	}
	return strings.TrimSpace(treeOut), headOID, nil
}

// CaptureCheckpoint snapshots the entire working tree into a Git tree object via a temporary
// GIT_INDEX_FILE, pinning it under refs/hermesh/checkpoints/<sessionID>/<ordinal>.
func (m *Manager) CaptureCheckpoint(ctx context.Context, workdir, checkpointID, sessionID, runID string, runOrdinal uint32, prevTreeOID string) (*sessionv1.Checkpoint, error) {
	if !IsGitRepo(ctx, workdir) {
		return nil, nil
	}
	treeOID, headOID, err := m.snapshotWorkingTree(ctx, workdir)
	if err != nil {
		return nil, err
	}

	pinCheckpoint(ctx, workdir, sessionID, runOrdinal, treeOID)

	compareBase := prevTreeOID
	if compareBase == "" && headOID != "" {
		if ht, hErr := runGit(ctx, workdir, nil, "rev-parse", headOID+"^{tree}"); hErr == nil {
			compareBase = strings.TrimSpace(ht)
		}
	}
	var files []*sessionv1.CheckpointFile
	if compareBase != "" && compareBase != treeOID {
		files = diffTreesSummary(ctx, workdir, compareBase, treeOID)
	}

	return &sessionv1.Checkpoint{
		CheckpointId: checkpointID,
		SessionId:    sessionID,
		RunId:        runID,
		RunOrdinal:   runOrdinal,
		GitTreeOid:   treeOID,
		HeadOid:      headOID,
		Files:        files,
	}, nil
}

// CaptureNewWorktreeCheckpoint is the baseline checkpoint (ordinal 0) of a worktree git has
// just checked out and nothing has written to yet (PrepareWorktree's created): its tree is
// its commit's, so no file is read. CaptureCheckpoint would hash every one of them: right
// after a checkout, git add trusts no file's stat data (450 ms against 6 ms for a worktree
// of this repository).
func (m *Manager) CaptureNewWorktreeCheckpoint(ctx context.Context, workdir, checkpointID, sessionID string) (*sessionv1.Checkpoint, error) {
	out, err := runGit(ctx, workdir, nil, "rev-parse", "HEAD", "HEAD^{tree}")
	oids := strings.Fields(out)
	if err != nil || len(oids) != 2 {
		return m.CaptureCheckpoint(ctx, workdir, checkpointID, sessionID, "", 0, "")
	}
	pinCheckpoint(ctx, workdir, sessionID, 0, oids[1])
	return &sessionv1.Checkpoint{
		CheckpointId: checkpointID,
		SessionId:    sessionID,
		GitTreeOid:   oids[1],
		HeadOid:      oids[0],
	}, nil
}

// pinCheckpoint keeps a checkpoint's tree from git's garbage collection, under
// refs/hermesh/checkpoints/<sessionID>/<ordinal>.
func pinCheckpoint(ctx context.Context, workdir, sessionID string, runOrdinal uint32, treeOID string) {
	refName := fmt.Sprintf("refs/hermesh/checkpoints/%s/%d", sanitizeRefSegment(sessionID), runOrdinal)
	if commitOut, cErr := runGit(ctx, workdir, nil, "commit-tree", treeOID, "-m", "hermesh checkpoint"); cErr == nil {
		_, _ = runGit(ctx, workdir, nil, "update-ref", refName, strings.TrimSpace(commitOut))
	}
}

// ResetWorktreeHeadIfUnpushed moves a dedicated worktree branch's HEAD (and index)
// back to targetHeadOID when commits exist past targetHeadOID and none of them
// have been pushed to origin/<branch> or upstream.
func (m *Manager) ResetWorktreeHeadIfUnpushed(ctx context.Context, workdir, branch, targetHeadOID string) error {
	targetHeadOID = strings.TrimSpace(targetHeadOID)
	if !IsGitRepo(ctx, workdir) || targetHeadOID == "" {
		return nil
	}
	curOut, err := runGit(ctx, workdir, nil, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return nil
	}
	curHead := strings.TrimSpace(curOut)
	if curHead == "" || curHead == targetHeadOID {
		return nil
	}
	if _, err := runGit(ctx, workdir, nil, "merge-base", "--is-ancestor", targetHeadOID, curHead); err != nil {
		return nil
	}
	var remoteRefs []string
	if b := strings.TrimSpace(branch); b != "" {
		remoteRefs = append(remoteRefs, "refs/remotes/origin/"+b)
	}
	remoteRefs = append(remoteRefs, "@{u}")
	for _, ref := range remoteRefs {
		rOut, rErr := runGit(ctx, workdir, nil, "rev-parse", "--verify", ref)
		if rErr != nil {
			continue
		}
		remoteOID := strings.TrimSpace(rOut)
		if remoteOID == "" || remoteOID == targetHeadOID {
			continue
		}
		if _, aErr := runGit(ctx, workdir, nil, "merge-base", "--is-ancestor", targetHeadOID, remoteOID); aErr == nil {
			// Commits past targetHeadOID are already on remote; leave HEAD intact.
			return nil
		}
	}
	_, err = runGit(ctx, workdir, nil, "reset", targetHeadOID)
	return err
}

// RestoreTree resets tracked and untracked files in workdir to match treeOID.
func (m *Manager) RestoreTree(ctx context.Context, workdir, treeOID string) error {
	if !IsGitRepo(ctx, workdir) || treeOID == "" {
		return fmt.Errorf("cannot restore git tree %q in %q", treeOID, workdir)
	}
	tmpDir, err := os.MkdirTemp("", "hermesh-restore-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(tmpDir, "index")}
	if _, err := runGit(ctx, workdir, env, "read-tree", "--reset", treeOID); err != nil {
		return fmt.Errorf("read-tree %s: %w", treeOID, err)
	}
	if _, err := runGit(ctx, workdir, env, "checkout-index", "-f", "-a"); err != nil {
		return fmt.Errorf("checkout-index %s: %w", treeOID, err)
	}
	if _, err := runGit(ctx, workdir, env, "clean", "-fd"); err != nil {
		return fmt.Errorf("clean untracked files after restore: %w", err)
	}
	return nil
}

// DiffTrees computes unified diff and file summary between two git tree OIDs in repoOrWorkdir.
func (m *Manager) DiffTrees(ctx context.Context, dir, baseTreeOID, targetTreeOID string) (string, []*sessionv1.CheckpointFile, error) {
	if !IsGitRepo(ctx, dir) || baseTreeOID == "" || targetTreeOID == "" || baseTreeOID == targetTreeOID {
		return "", nil, nil
	}
	patch, err := runGit(ctx, dir, nil, "diff-tree", "-p", "--no-commit-id", "-r", baseTreeOID, targetTreeOID)
	if err != nil {
		return "", nil, err
	}
	return patch, diffTreesSummary(ctx, dir, baseTreeOID, targetTreeOID), nil
}

// DiffWorkingTree computes unified diff and file stats between baseTreeOID (or HEAD) and current working tree.
func (m *Manager) DiffWorkingTree(ctx context.Context, workdir, baseTreeOID string) (string, []*sessionv1.CheckpointFile, error) {
	if !IsGitRepo(ctx, workdir) {
		return "", nil, nil
	}
	treeOID, headOID, err := m.snapshotWorkingTree(ctx, workdir)
	if err != nil {
		return "", nil, err
	}
	base := baseTreeOID
	if base == "" && headOID != "" {
		if ht, hErr := runGit(ctx, workdir, nil, "rev-parse", headOID+"^{tree}"); hErr == nil {
			base = strings.TrimSpace(ht)
		}
	}
	if base == "" {
		emptyOut, _ := runGit(ctx, workdir, nil, "hash-object", "-t", "tree", "/dev/null")
		base = strings.TrimSpace(emptyOut)
		if base == "" {
			base = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
		}
	}
	if base == treeOID {
		return "", nil, nil
	}
	patch, err := runGit(ctx, workdir, nil, "diff-tree", "-p", "--no-commit-id", "-r", base, treeOID)
	if err != nil {
		return "", nil, err
	}
	return patch, diffTreesSummary(ctx, workdir, base, treeOID), nil
}

func diffTreesSummary(ctx context.Context, workdir, baseTree, nextTree string) []*sessionv1.CheckpointFile {
	statusMap := map[string]string{}
	if nameStatus, err := runGit(ctx, workdir, nil, "diff-tree", "--name-status", "--no-commit-id", "-r", baseTree, nextTree); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(nameStatus), "\n") {
			parts := strings.SplitN(line, "\t", 2)
			if len(parts) == 2 {
				statusMap[parts[1]] = parts[0]
			}
		}
	}
	numstat, err := runGit(ctx, workdir, nil, "diff-tree", "--numstat", "--no-commit-id", "-r", baseTree, nextTree)
	if err != nil {
		return nil
	}
	var out []*sessionv1.CheckpointFile
	for _, line := range strings.Split(strings.TrimSpace(numstat), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		add, _ := strconv.Atoi(parts[0])
		del, _ := strconv.Atoi(parts[1])
		st := statusMap[parts[2]]
		if st == "" {
			st = "M"
		}
		out = append(out, &sessionv1.CheckpointFile{
			Path:      parts[2],
			Status:    st,
			Additions: uint32(max(0, add)),
			Deletions: uint32(max(0, del)),
		})
	}
	return out
}

func copyFileIfExists(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func sanitizeRefSegment(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "session"
	}
	return b.String()
}

func runGit(ctx context.Context, dir string, extraEnv []string, args ...string) (string, error) {
	return runGitWithStdin(ctx, dir, extraEnv, "", args...)
}

func runGitWithStdin(ctx context.Context, dir string, extraEnv []string, stdin string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	fullArgs := append([]string{
		"-c", "core.hooksPath=/dev/null",
		"-c", "commit.gpgsign=false",
		"-c", "gc.auto=0",
		"-c", "maintenance.auto=false",
	}, args...)
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	env = append(env, extraEnv...)
	stdout, stderr, err := rt.RunCommandInput(cctx, gitBin(), fullArgs, dir, env, stdin)
	if err != nil {
		return string(stdout), fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(stderr)))
	}
	return string(stdout), nil
}

// gitBin is the git binary itself: on macOS /usr/bin/git is an xcrun shim
// that execs the real one, which doubles the cost of every git command
// (11.8 ms against 5.9 ms here).
var gitBin = sync.OnceValue(func() string {
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		return "git"
	}
	p := filepath.Join(strings.TrimSpace(string(out)), "git")
	if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
		return p
	}
	return "git"
})
