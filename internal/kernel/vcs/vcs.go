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
	"runtime"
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
	explicitRoot  bool
	remoteEnvFn   func() []string
	mu            sync.Mutex
	repoLocks     map[string]*sync.Mutex
	worktreeLocks map[string]*worktreeLock
}

// SetRemoteEnv configures the environment used for remote git operations (fetch / ls-remote).
func (m *Manager) SetRemoteEnv(fn func() []string) {
	m.mu.Lock()
	m.remoteEnvFn = fn
	m.mu.Unlock()
}

func (m *Manager) remoteEnv() []string {
	m.mu.Lock()
	fn := m.remoteEnvFn
	m.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return shellenv.Environ()
}

type worktreeLock struct {
	sync.Mutex
	waiting int
}

func NewManager(worktreesRoot string) *Manager {
	return NewManagerWithExplicit(worktreesRoot, false)
}

func NewManagerWithExplicit(worktreesRoot string, explicit bool) *Manager {
	return &Manager{
		worktreesRoot: worktreesRoot,
		explicitRoot:  explicit,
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

func (m *Manager) ExplicitWorktreesRoot() bool { return m.explicitRoot }

func existingAncestor(path string) (string, os.FileInfo) {
	cur := filepath.Clean(path)
	if abs, err := filepath.Abs(cur); err == nil {
		cur = abs
	}
	for {
		if fi, err := os.Stat(cur); err == nil {
			return cur, fi
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return cur, nil
		}
		cur = parent
	}
}

func testMountBucket(path string) string {
	raw := os.Getenv("HERMESH_TEST_SEPARATE_MOUNTS")
	if raw == "" {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = filepath.Clean(path)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	best := ""
	for _, m := range filepath.SplitList(raw) {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		mAbs, err := filepath.Abs(m)
		if err != nil {
			mAbs = filepath.Clean(m)
		}
		if real, err := filepath.EvalSymlinks(mAbs); err == nil {
			mAbs = real
		}
		if abs == mAbs || strings.HasPrefix(abs, mAbs+string(filepath.Separator)) {
			if len(mAbs) > len(best) {
				best = mAbs
			}
		}
	}
	return best
}

// SameFilesystem reports whether pathA and pathB reside on the same mounted
// filesystem / volume (resolving missing leaf paths via their nearest existing
// ancestor directory).
func SameFilesystem(pathA, pathB string) bool {
	if pathA == "" || pathB == "" {
		return true
	}
	if os.Getenv("HERMESH_TEST_SEPARATE_MOUNTS") != "" {
		if testMountBucket(pathA) != testMountBucket(pathB) {
			return false
		}
	}
	ancA, fiA := existingAncestor(pathA)
	ancB, fiB := existingAncestor(pathB)
	if fiA == nil || fiB == nil {
		return true
	}
	if vrA, vrB := volumeRoot(ancA), volumeRoot(ancB); vrA != "" || vrB != "" {
		if vrA != vrB {
			return false
		}
	}
	return sameFilesystemOS(fiA, fiB)
}

// ColocatedWorktreesRoots returns candidate hidden worktree root directories
// alongside repoPath on its own volume (e.g. "/vol3/Projects/.hermesh/worktrees").
func ColocatedWorktreesRoots(repoPath string) []string {
	if repoPath == "" {
		return nil
	}
	clean := filepath.Clean(repoPath)
	if real, err := filepath.EvalSymlinks(clean); err == nil {
		clean = real
	}
	parent := filepath.Dir(clean)
	if parent == "" || parent == "." || parent == clean || parent == filepath.Dir(parent) {
		return nil
	}
	roots := []string{filepath.Join(parent, ".hermesh", "worktrees")}
	if uid := os.Geteuid(); uid >= 0 {
		roots = append(roots, filepath.Join(parent, fmt.Sprintf(".hermesh-%d", uid), "worktrees"))
	}
	return roots
}

func ensureWritableDir(dir string) bool {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	probe, err := os.CreateTemp(dir, ".write-check-*")
	if err != nil {
		return false
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return true
}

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

func isRegularFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

func isDirPath(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func hasValidHeadFile(gitDir string) bool {
	b, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return false
	}
	s := strings.TrimSpace(string(b))
	if after, isSym := strings.CutPrefix(s, "ref:"); isSym {
		return strings.HasPrefix(strings.TrimSpace(after), "refs/")
	}
	return commitIDRE.MatchString(s)
}

func isValidCommonGitDir(commonDir string) bool {
	if !hasValidHeadFile(commonDir) || !isDirPath(filepath.Join(commonDir, "objects")) || !isDirPath(filepath.Join(commonDir, "refs")) {
		return false
	}
	cfg, err := os.ReadFile(filepath.Join(commonDir, "config"))
	return err == nil && !gitConfigNeedsFallback(cfg)
}

func exactRelPathExists(root, slashRel string) bool {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		return true
	}
	cur := root
	for _, part := range strings.Split(slashRel, "/") {
		entries, err := os.ReadDir(cur)
		if err != nil {
			return false
		}
		matched := false
		for _, e := range entries {
			if e.Name() == part {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
		cur = filepath.Join(cur, part)
	}
	return true
}

func hasDotGitEntry(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

func gitConfigNeedsFallback(raw []byte) bool {
	for _, line := range strings.Split(string(raw), "\n") {
		if idx := strings.IndexAny(line, "#;"); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "[") {
			continue
		}
		k, v, hasEq := strings.Cut(line, "=")
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.ToLower(strings.Trim(strings.TrimSpace(v), `"`))
		switch k {
		case "bare":
			if !hasEq || v != "false" {
				return true
			}
		case "worktree", "refstorage":
			return true
		}
	}
	return false
}

// resolveWorktreeGitDirs locates dir's per-worktree git directory and shared
// common git directory without spawning a git subprocess when dir uses standard
// filesystem layout. definite is false when callers must fall back to git.
func resolveWorktreeGitDirs(dir string) (gitDir, commonDir string, definite, isRepo bool) {
	if dir == "" {
		return "", "", false, false
	}
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_CEILING_DIRECTORIES"} {
		if os.Getenv(k) != "" {
			return "", "", false, false
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", "", false, false
	}
	startFI, err := os.Stat(abs)
	if err != nil || !startFI.IsDir() {
		return "", "", true, false
	}
	for c := abs; ; {
		base := filepath.Base(c)
		if base == ".git" || (runtime.GOOS == "windows" && strings.EqualFold(base, ".git")) {
			return "", "", false, false
		}
		p := filepath.Dir(c)
		if p == c {
			break
		}
		c = p
	}
	checkMount := os.Getenv("HERMESH_TEST_SEPARATE_MOUNTS") != ""
	for cur := abs; ; {
		if cur != abs {
			if checkMount && !SameFilesystem(abs, cur) {
				break
			}
			curFI, err := os.Stat(cur)
			if err != nil || !sameFilesystemOS(startFI, curFI) {
				break
			}
		}
		dot := filepath.Join(cur, ".git")
		fi, err := os.Lstat(dot)
		if err == nil {
			if fi.Mode()&os.ModeSymlink != 0 {
				return "", "", false, false
			}
			if fi.IsDir() {
				if !isValidCommonGitDir(dot) {
					return "", "", false, false
				}
				return dot, dot, true, true
			}
			if fi.Mode().IsRegular() && fi.Size() <= 4096 {
				b, rErr := os.ReadFile(dot)
				if rErr != nil {
					return "", "", false, false
				}
				line := strings.TrimSpace(string(b))
				if !strings.HasPrefix(line, "gitdir:") || strings.ContainsAny(line, "\r\n") {
					return "", "", false, false
				}
				gd := strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
				if gd == "" {
					return "", "", false, false
				}
				if !filepath.IsAbs(gd) {
					gd = filepath.Join(cur, gd)
				}
				gd = filepath.Clean(gd)
				if !hasValidHeadFile(gd) {
					return "", "", false, false
				}
				cd := gd
				if cb, cErr := os.ReadFile(filepath.Join(gd, "commondir")); cErr == nil {
					if rel := strings.TrimSpace(string(cb)); rel != "" {
						if filepath.IsAbs(rel) {
							cd = filepath.Clean(rel)
						} else {
							cd = filepath.Clean(filepath.Join(gd, rel))
						}
					}
				}
				if !isValidCommonGitDir(cd) {
					return "", "", false, false
				}
				return gd, cd, true, true
			}
			return "", "", false, false
		}
		if !os.IsNotExist(err) {
			return "", "", false, false
		}
		// Guard against bare repositories (HEAD + objects + refs directly in cur).
		if isRegularFile(filepath.Join(cur, "HEAD")) {
			if _, oErr := os.Stat(filepath.Join(cur, "objects")); oErr == nil {
				return "", "", false, false
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return "", "", true, false
}

func resolveRefOID(commonDir, ref string) (oid string, complete, found bool) {
	cur := ref
	for depth := 0; depth < 5; depth++ {
		if cur == "" || strings.Contains(cur, "..") || strings.HasPrefix(cur, "/") || strings.HasSuffix(cur, "/") ||
			strings.Contains(cur, "//") || strings.Contains(cur, "/.") || strings.Contains(cur, "@{") ||
			strings.HasSuffix(cur, ".lock") || strings.ContainsAny(cur, " \t\r\n~^:?*[\\") {
			return "", false, false
		}
		loose := filepath.Join(commonDir, filepath.FromSlash(cur))
		if b, err := os.ReadFile(loose); err == nil {
			if exactRelPathExists(commonDir, cur) {
				s := strings.TrimSpace(string(b))
				if after, isSym := strings.CutPrefix(s, "ref:"); isSym {
					cur = strings.TrimSpace(after)
					continue
				}
				if commitIDRE.MatchString(s) {
					return s, true, true
				}
				return "", false, false
			}
		} else if !os.IsNotExist(err) {
			return "", false, false
		}
		pb, err := os.ReadFile(filepath.Join(commonDir, "packed-refs"))
		if os.IsNotExist(err) {
			return "", true, false
		}
		if err != nil {
			return "", false, false
		}
		for _, line := range strings.Split(string(pb), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || line[0] == '#' || line[0] == '^' {
				continue
			}
			id, name, ok := strings.Cut(line, " ")
			if ok && strings.TrimSpace(name) == cur {
				if commitIDRE.MatchString(id) {
					return id, true, true
				}
				return "", false, false
			}
		}
		return "", true, false
	}
	return "", false, false
}

func resolveHeadOID(gitDir, commonDir string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return "", false
	}
	s := strings.TrimSpace(string(b))
	if after, isSym := strings.CutPrefix(s, "ref:"); isSym {
		oid, _, found := resolveRefOID(commonDir, strings.TrimSpace(after))
		return oid, found
	}
	if commitIDRE.MatchString(s) {
		return s, true
	}
	return "", false
}

func IsGitRepo(ctx context.Context, dir string) bool {
	if _, _, definite, isRepo := resolveWorktreeGitDirs(dir); definite {
		return isRepo
	}
	out, err := runGit(ctx, dir, nil, "rev-parse", "--is-inside-work-tree")
	return err == nil && strings.TrimSpace(out) == "true"
}

func CurrentBranch(ctx context.Context, dir string) string {
	if gitDir, _, definite, isRepo := resolveWorktreeGitDirs(dir); definite {
		if !isRepo {
			return ""
		}
		if b, err := os.ReadFile(filepath.Join(gitDir, "HEAD")); err == nil {
			s := strings.TrimSpace(string(b))
			if after, isSym := strings.CutPrefix(s, "ref:"); isSym {
				target := strings.TrimSpace(after)
				if branch, ok := strings.CutPrefix(target, "refs/heads/"); ok && branch != "" {
					return branch
				}
			}
		}
	}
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

// HasLocalBranch reports whether a local branch ref exists in dir.
func HasLocalBranch(ctx context.Context, dir, branch string) bool {
	if branch == "" {
		return false
	}
	if _, commonDir, definite, isRepo := resolveWorktreeGitDirs(dir); definite {
		if !isRepo {
			return false
		}
		if _, complete, found := resolveRefOID(commonDir, "refs/heads/"+branch); complete {
			return found
		}
	}
	_, err := runGit(ctx, dir, nil, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

// workspaceError says its kind itself: a number in the path must not read as an HTTP status.
func workspaceError(format string, args ...any) error {
	return rt.Fail(sessionv1.FailureKind_FAILURE_KIND_WORKSPACE, fmt.Sprintf(format, args...))
}

func (m *Manager) SwitchBranch(ctx context.Context, dir, branch string) error {
	unlock := m.lockRepo(dir)
	defer unlock()
	if CurrentBranch(ctx, dir) == branch {
		return nil
	}
	out, err := runGit(ctx, dir, nil, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return workspaceError("read the status of %s: %v", dir, err)
	}
	if strings.TrimSpace(out) != "" {
		return workspaceError("%s has uncommitted changes; commit or stash them before switching to %s", dir, branch)
	}
	if _, err := runGit(ctx, dir, nil, "switch", branch); err != nil {
		return workspaceError("switch %s to %s: %v", dir, branch, err)
	}
	return nil
}

func (m *Manager) FetchBase(ctx context.Context, dir, base string) (string, error) {
	if base == "" || base == "HEAD" {
		base = CurrentBranch(ctx, dir)
	}
	if _, err := m.runGitRemote(ctx, dir, "fetch", "origin", base); err != nil {
		return "", fmt.Errorf("fetch %s from origin: %w", base, err)
	}
	return "origin/" + base, nil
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

// WorktreePath is the default worktree location under m.worktreesRoot.
func (m *Manager) WorktreePath(sessionID string) string {
	return filepath.Join(m.worktreesRoot, sessionID)
}

// WorktreePathForRepo chooses where a new worktree for sessionID in repoPath
// lives: in m.worktreesRoot when explicitly configured or on the same disk as
// repoPath, otherwise in a hidden ".hermesh/worktrees" sibling folder on
// repoPath's own volume so checkouts never copy across disks onto a small home
// partition.
func (m *Manager) WorktreePathForRepo(repoPath, sessionID string) string {
	if m.explicitRoot || repoPath == "" || m.worktreesRoot == "" || SameFilesystem(repoPath, m.worktreesRoot) {
		return filepath.Join(m.worktreesRoot, sessionID)
	}
	for _, root := range ColocatedWorktreesRoots(repoPath) {
		if ensureWritableDir(root) {
			return filepath.Join(root, sessionID)
		}
	}
	return filepath.Join(m.worktreesRoot, sessionID)
}

// ExistingWorktreePath returns an existing worktree directory on disk for
// sessionID (checking both repoPath's colocated roots and m.worktreesRoot), or "".
func (m *Manager) ExistingWorktreePath(repoPath, sessionID string) string {
	if sessionID == "" {
		return ""
	}
	var candidates []string
	for _, root := range ColocatedWorktreesRoots(repoPath) {
		candidates = append(candidates, filepath.Join(root, sessionID))
	}
	if m.worktreesRoot != "" {
		candidates = append(candidates, filepath.Join(m.worktreesRoot, sessionID))
	}
	for _, p := range candidates {
		if st, err := os.Lstat(p); err == nil && st.IsDir() {
			return p
		}
	}
	return ""
}

// ResolveWorktreePath returns sessionID's existing worktree directory if present,
// or where a new worktree for repoPath should be placed.
func (m *Manager) ResolveWorktreePath(repoPath, sessionID string) string {
	if ex := m.ExistingWorktreePath(repoPath, sessionID); ex != "" {
		return ex
	}
	return m.WorktreePathForRepo(repoPath, sessionID)
}

// PrepareWorktree creates or restores an isolated git worktree for sessionID, with the ignored
// local files .worktreeinclude names (CopyIncluded). created: git checked it out just now, so it
// holds its commit's files and those. A folder that is
// there and empty is used as it is (an agent's process may be starting in it).
func (m *Manager) PrepareWorktree(ctx context.Context, repoPath, sessionID, baseRef, branch string) (worktreePath, resolvedBranch string, created bool, err error) {
	return m.PrepareWorktreeAt(ctx, repoPath, m.ResolveWorktreePath(repoPath, sessionID), sessionID, baseRef, branch)
}

// PrepareWorktreeAt is PrepareWorktree with the worktree at wtPath: a project group's member
// in its session's workspace (docs/project-groups.md §4.3.5).
func (m *Manager) PrepareWorktreeAt(ctx context.Context, repoPath, wtPath, sessionID, baseRef, branch string) (worktreePath, resolvedBranch string, created bool, err error) {
	if !IsGitRepo(ctx, repoPath) {
		return "", "", false, fmt.Errorf("project directory %q is not a git repository", repoPath)
	}
	if err := os.MkdirAll(filepath.Dir(wtPath), 0o755); err != nil {
		return "", "", false, err
	}
	defer m.lockWorktree(wtPath)()
	if branch == "" {
		branch = "hermesh/" + sessionID
	}
	if baseRef == "" {
		baseRef = "HEAD"
	}

	if st, statErr := os.Stat(wtPath); statErr == nil && st.IsDir() && hasDotGitEntry(wtPath) && IsGitRepo(ctx, wtPath) {
		return wtPath, branch, false, nil
	}
	if !emptyDir(wtPath) {
		_ = removeAllForce(wtPath)
	}

	if HasLocalBranch(ctx, repoPath, branch) {
		if err := addWorktree(ctx, repoPath, wtPath, branch, ""); err != nil {
			return "", "", false, fmt.Errorf("restore worktree on branch %s: %w", branch, err)
		}
		_ = CopyIncluded(ctx, repoPath, wtPath) // a local file it misses breaks a build, not the session
		return wtPath, branch, true, nil
	}
	if strings.HasPrefix(baseRef, "-") {
		return "", "", false, &BaseRefError{Ref: baseRef}
	}
	if err := addWorktree(ctx, repoPath, wtPath, branch, baseRef); err != nil {
		var baseErr *BaseRefError
		if errors.As(err, &baseErr) {
			return "", "", false, baseErr
		}
		return "", "", false, fmt.Errorf("create worktree from %s: %w", baseRef, err)
	}
	_ = CopyIncluded(ctx, repoPath, wtPath)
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
// a try fails otherwise.
func addWorktree(ctx context.Context, repoPath, wtPath, branch, baseRef string) error {
	newBranch, pruned := baseRef != "", false
	for attempt := 0; ; attempt++ {
		args := []string{"-c", "checkout.workers=4", "worktree", "add", "-q", wtPath, branch}
		if newBranch {
			args = []string{"-c", "checkout.workers=4", "worktree", "add", "-q", "-b", branch, wtPath, baseRef}
		}
		_, err := runGit(ctx, repoPath, nil, args...)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			// A stop kills git outright: the half checkout it leaves (locked) and the branch it
			// made would fail the retry.
			bg := context.WithoutCancel(ctx)
			_, _ = runGit(bg, repoPath, nil, "worktree", "remove", "--force", "--force", wtPath)
			_ = removeAllForce(wtPath)
			if baseRef != "" { // a restored branch holds earlier turns
				_, _ = runGit(bg, repoPath, nil, "branch", "-D", branch)
			}
			return err
		}
		msg := err.Error()
		switch {
		case attempt < 4 && (strings.Contains(msg, ".lock") || strings.Contains(msg, "could not lock") || strings.Contains(msg, "failed to read .git/worktrees")):
			time.Sleep(time.Duration(20*(attempt+1)) * time.Millisecond)
		case newBranch && !isCommit(ctx, repoPath, baseRef):
			return &BaseRefError{Ref: baseRef}
		case !pruned:
			pruned = true
			_, _ = runGit(ctx, repoPath, nil, "worktree", "prune")
		default:
			return err
		}
		// The try that failed may have made the branch, and left files.
		if newBranch {
			newBranch = !HasLocalBranch(ctx, repoPath, branch)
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

// IsCommit: ref resolves to a commit in repo.
func IsCommit(ctx context.Context, repo, ref string) bool { return isCommit(ctx, repo, ref) }

// DeleteBranch deletes a local branch, merged or not: one a failed setup made.
func (m *Manager) DeleteBranch(ctx context.Context, repo, branch string) error {
	_, err := runGit(ctx, repo, nil, "branch", "-D", "--end-of-options", branch)
	return err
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
		return m.runGitRemote(rctx, repo, args...)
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
	err := removeAllWritable(path)
	// Windows refuses to delete what a process still has open, the folder an
	// agent or git that is just exiting ran in among them; it lets go soon after, or a scan of it does,
	// which on a busy runner has taken more than 3s.
	for wait := 100 * time.Millisecond; err != nil && runtime.GOOS == "windows" && wait <= 6400*time.Millisecond; wait *= 2 {
		time.Sleep(wait)
		err = removeAllWritable(path)
	}
	return err
}

func removeAllWritable(path string) error {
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

// HostPlatform returns the GOOS/GOARCH pair for the current machine.
func HostPlatform() string {
	return runtime.GOOS + "/" + runtime.GOARCH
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

	env := []string{"GIT_INDEX_FILE=" + shadowIndex}
	if gitDir, commonDir, definite, isRepo := resolveWorktreeGitDirs(workdir); definite && isRepo {
		if oid, ok := resolveHeadOID(gitDir, commonDir); ok {
			headOID = oid
			_ = copyFileIfExists(filepath.Join(gitDir, "index"), shadowIndex)
		}
	}
	if headOID == "" {
		hOut, headErr := runGit(ctx, workdir, nil, "rev-parse", "--verify", "HEAD")
		headOID = strings.TrimSpace(hOut)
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

// TurnCompareBaseTree chooses the base tree OID for a single turn's diff. When HEAD
// moved non-linearly or across a merge commit (e.g. git rebase / git pull), it compares
// against the post-rewrite HEAD tree so upstream commits do not flood the turn's changes.
func (m *Manager) TurnCompareBaseTree(ctx context.Context, dir, prevTreeOID, prevHeadOID, headOID string) string {
	if prevHeadOID != "" && headOID != "" && prevHeadOID != headOID && !isLinearCommitAdvance(ctx, dir, prevHeadOID, headOID) {
		if ht, err := runGit(ctx, dir, nil, "rev-parse", headOID+"^{tree}"); err == nil {
			return strings.TrimSpace(ht)
		}
	}
	if prevTreeOID != "" {
		return prevTreeOID
	}
	if headOID != "" {
		if ht, err := runGit(ctx, dir, nil, "rev-parse", headOID+"^{tree}"); err == nil {
			return strings.TrimSpace(ht)
		}
	}
	return ""
}

func isLinearCommitAdvance(ctx context.Context, dir, fromHead, toHead string) bool {
	if _, err := runGit(ctx, dir, nil, "merge-base", "--is-ancestor", fromHead, toHead); err != nil {
		return false
	}
	merges, err := runGit(ctx, dir, nil, "rev-list", "--merges", "-n", "1", fromHead+".."+toHead)
	if err != nil || strings.TrimSpace(merges) != "" {
		return false
	}
	// Reject fast-forwards or rebases that pulled commits from other branches or remotes
	// (while still allowing commits made on the current branch itself, pushed or not).
	symOut, _ := runGit(ctx, dir, nil, "rev-parse", "--symbolic-full-name", "HEAD")
	curRef := strings.TrimSpace(symOut)
	revArgs := []string{"rev-list", "--count", fromHead + ".." + toHead}
	totalOut, tErr := runGit(ctx, dir, nil, revArgs...)
	if tErr != nil {
		return true
	}
	ownArgs := []string{"rev-list", "--count", fromHead + ".." + toHead, "--not"}
	if strings.HasPrefix(curRef, "refs/heads/") {
		short := strings.TrimPrefix(curRef, "refs/heads/")
		ownArgs = append(ownArgs, "--exclude="+curRef, "--exclude=refs/remotes/*/"+short)
	}
	ownArgs = append(ownArgs, "--branches", "--remotes")
	ownOut, oErr := runGit(ctx, dir, nil, ownArgs...)
	if oErr != nil {
		return true
	}
	return strings.TrimSpace(totalOut) == strings.TrimSpace(ownOut)
}

func cleanDiffPathFilter(raw string) (string, bool) {
	p := strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/"))
	if p == "" {
		return "", true
	}
	if strings.HasPrefix(p, "-") || strings.HasPrefix(p, "/") {
		return "", false
	}
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(p)))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	return clean, true
}

// CaptureCheckpoint snapshots the entire working tree into a Git tree object via a temporary
// GIT_INDEX_FILE, pinning it under refs/hermesh/checkpoints/<sessionID>/<ordinal>.
func (m *Manager) CaptureCheckpoint(ctx context.Context, workdir, checkpointID, sessionID, runID string, runOrdinal uint32, prevTreeOID string) (*sessionv1.Checkpoint, error) {
	return m.CaptureCheckpointFromPrev(ctx, workdir, checkpointID, sessionID, runID, runOrdinal, prevTreeOID, "")
}

// CaptureCheckpointFromPrev snapshots the working tree like CaptureCheckpoint and calibrates
// the turn's file summary when HEAD moved across a rebase or upstream merge since prevHeadOID.
func (m *Manager) CaptureCheckpointFromPrev(ctx context.Context, workdir, checkpointID, sessionID, runID string, runOrdinal uint32, prevTreeOID, prevHeadOID string) (*sessionv1.Checkpoint, error) {
	if !IsGitRepo(ctx, workdir) {
		return nil, nil
	}
	treeOID, headOID, err := m.snapshotWorkingTree(ctx, workdir)
	if err != nil {
		return nil, err
	}

	pinCheckpoint(ctx, workdir, sessionID, runOrdinal, treeOID)

	compareBase := m.TurnCompareBaseTree(ctx, workdir, prevTreeOID, prevHeadOID, headOID)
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
	// Its own name, as the machine's snapshots: a user with no git identity (a fresh computer, CI) gets the pin too.
	if commitOut, cErr := runGit(ctx, workdir, nil, "-c", "user.name=Hermesh", "-c", "user.email=hermesh@localhost", "commit-tree", treeOID, "-m", "hermesh checkpoint"); cErr == nil {
		_, _ = runGit(ctx, workdir, nil, "update-ref", refName, strings.TrimSpace(commitOut))
	}
}

// SaveWorkingTree snapshots workdir's files like CaptureCheckpoint, for a worktree about to be
// removed: it fails unless the tree is pinned. The tree of the turn pinned at runOrdinal stays
// pinned with it, as its parent. Nothing is pinned when the files are prevTreeOID's.
func (m *Manager) SaveWorkingTree(ctx context.Context, workdir, sessionID string, runOrdinal uint32, prevTreeOID string) (treeOID, headOID string, err error) {
	treeOID, headOID, err = m.snapshotWorkingTree(ctx, workdir)
	if err != nil || treeOID == prevTreeOID {
		return treeOID, headOID, err
	}
	ref := fmt.Sprintf("refs/hermesh/checkpoints/%s/%d", sanitizeRefSegment(sessionID), runOrdinal)
	args := []string{"-c", "user.name=Hermesh", "-c", "user.email=hermesh@localhost", "commit-tree", treeOID, "-m", "hermesh checkpoint"}
	if parent, err := runGit(ctx, workdir, nil, "rev-parse", "--verify", "--quiet", ref); err == nil {
		args = append(args, "-p", strings.TrimSpace(parent))
	}
	commit, err := runGit(ctx, workdir, nil, args...)
	if err != nil {
		return "", "", fmt.Errorf("pin the working tree: %w", err)
	}
	if _, err := runGit(ctx, workdir, nil, "update-ref", ref, strings.TrimSpace(commit)); err != nil {
		return "", "", fmt.Errorf("pin the working tree: %w", err)
	}
	return treeOID, headOID, nil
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
	return m.DiffTreesAt(ctx, dir, baseTreeOID, targetTreeOID, "", false)
}

// DiffTreesAt computes file summary and (unless statOnly) unified diff, optionally restricted to pathFilter.
func (m *Manager) DiffTreesAt(ctx context.Context, dir, baseTreeOID, targetTreeOID, pathFilter string, statOnly bool) (string, []*sessionv1.CheckpointFile, error) {
	if !IsGitRepo(ctx, dir) || baseTreeOID == "" || targetTreeOID == "" || baseTreeOID == targetTreeOID {
		return "", nil, nil
	}
	cleanPath, ok := cleanDiffPathFilter(pathFilter)
	if !ok {
		return "", nil, fmt.Errorf("invalid diff path %q", pathFilter)
	}
	files := diffTreesSummary(ctx, dir, baseTreeOID, targetTreeOID)
	if statOnly {
		return "", files, nil
	}
	args := []string{"diff-tree", "-p", "--no-commit-id", "-r", baseTreeOID, targetTreeOID}
	if cleanPath != "" {
		args = append(args, "--", cleanPath)
	}
	patch, err := runGit(ctx, dir, nil, args...)
	if err != nil {
		return "", nil, err
	}
	return patch, files, nil
}

// DiffWorkingTree computes unified diff and file stats between baseTreeOID (or HEAD) and current working tree.
func (m *Manager) DiffWorkingTree(ctx context.Context, workdir, baseTreeOID string) (string, []*sessionv1.CheckpointFile, error) {
	return m.DiffWorkingTreeAt(ctx, workdir, baseTreeOID, "", false)
}

// DiffWorkingTreeAt computes file stats and (unless statOnly) unified diff between baseTreeOID and the working tree.
func (m *Manager) DiffWorkingTreeAt(ctx context.Context, workdir, baseTreeOID, pathFilter string, statOnly bool) (string, []*sessionv1.CheckpointFile, error) {
	if !IsGitRepo(ctx, workdir) {
		return "", nil, nil
	}
	cleanPath, ok := cleanDiffPathFilter(pathFilter)
	if !ok {
		return "", nil, fmt.Errorf("invalid diff path %q", pathFilter)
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
	files := diffTreesSummary(ctx, workdir, base, treeOID)
	if statOnly {
		return "", files, nil
	}
	args := []string{"diff-tree", "-p", "--no-commit-id", "-r", base, treeOID}
	if cleanPath != "" {
		args = append(args, "--", cleanPath)
	}
	patch, err := runGit(ctx, workdir, nil, args...)
	if err != nil {
		return "", nil, err
	}
	return patch, files, nil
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

// gitBinary resolves the underlying git executable once so macOS calls bypass
// /usr/bin/git's xcrun shim (~4ms saved per subprocess).
var gitBinary = sync.OnceValue(func() string {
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

func (m *Manager) runGitRemote(ctx context.Context, dir string, args ...string) (string, error) {
	base := append([]string(nil), m.remoteEnv()...)
	base = append(base, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	return runGitFullEnv(ctx, dir, rt.DedupEnv(base), "", args...)
}

func runGit(ctx context.Context, dir string, extraEnv []string, args ...string) (string, error) {
	return runGitWithStdin(ctx, dir, extraEnv, "", args...)
}

func runGitWithStdin(ctx context.Context, dir string, extraEnv []string, stdin string, args ...string) (string, error) {
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	env = append(env, extraEnv...)
	return runGitFullEnv(ctx, dir, rt.DedupEnv(env), stdin, args...)
}

func runGitFullEnv(ctx context.Context, dir string, env []string, stdin string, args ...string) (string, error) {
	return runGitFullEnvTimeout(ctx, 60*time.Second, dir, env, stdin, args...)
}

// runGitTimeout is runGit with its own bound, for the commands that take long on large repositories.
func runGitTimeout(ctx context.Context, timeout time.Duration, dir string, extraEnv []string, args ...string) (string, error) {
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	env = append(env, extraEnv...)
	return runGitFullEnvTimeout(ctx, timeout, dir, rt.DedupEnv(env), "", args...)
}

func runGitFullEnvTimeout(ctx context.Context, timeout time.Duration, dir string, env []string, stdin string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	fullArgs := append([]string{
		"-c", "core.hooksPath=/dev/null",
		"-c", "commit.gpgsign=false",
		"-c", "gc.auto=0",
		"-c", "maintenance.auto=false",
	}, args...)
	stdout, stderr, err := rt.RunCommandInput(cctx, gitBinary(), fullArgs, dir, env, stdin)
	if err != nil {
		return string(stdout), fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(stderr)))
	}
	return string(stdout), nil
}
