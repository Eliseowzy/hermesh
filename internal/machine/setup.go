package machine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/shellenv"
)

// What a machine offers the owner's devices while they set it up from
// afar (docs/onboarding.md §5.5): the repositories to make projects of,
// the folders to browse for one, and a test of each coding agent.

const (
	repoDepth   = 3   // levels under the home folder
	repoLimit   = 100 // repositories listed at most
	folderLimit = 500 // folders in one folder listed at most
	branchLimit = 200 // branches of a repository listed at most
)

// repoSkip are folders never searched: dependencies, caches and builds.
var repoSkip = map[string]bool{"node_modules": true, "vendor": true, "dist": true, "build": true, "target": true, "venv": true,
	"__pycache__": true, "go": true, "snap": true}

// protectedOnMac are the folders macOS asks the person before an app reads:
// searching them would put a prompt on a screen nobody may be watching.
var protectedOnMac = map[string]bool{"Desktop": true, "Documents": true, "Downloads": true, "Library": true, "Movies": true,
	"Music": true, "Pictures": true, "Public": true, "Applications": true}

// FindRepos lists the git repositories under the home folder and any extra
// roots (such as folders holding existing projects on other volumes), newest
// commit first, as "~/…" paths under home or full paths elsewhere. It reads
// only directory entries and the .git files that tell the branch and the last
// commit.
func FindRepos(ctx context.Context, extraRoots ...string) []*machinev1.Repo {
	home, _ := os.UserHomeDir()
	var repos []*machinev1.Repo
	var seen []fs.FileInfo
	add := func(path string) bool {
		r := repoAt(home, path)
		if r == nil {
			return false
		}
		if fi, err := os.Stat(path); err == nil {
			for _, s := range seen {
				if os.SameFile(s, fi) {
					return true
				}
			}
			seen = append(seen, fi)
		}
		repos = append(repos, r)
		return true
	}
	var walk func(dir string, depth, maxDepth int, atHome bool)
	walk = func(dir string, depth, maxDepth int, atHome bool) {
		if ctx.Err() != nil || len(repos) >= repoLimit {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || repoSkip[e.Name()] {
				continue
			}
			if atHome && depth == 1 && runtime.GOOS == "darwin" && protectedOnMac[e.Name()] {
				continue
			}
			path := filepath.Join(dir, e.Name())
			if add(path) {
				continue
			}
			if depth < maxDepth {
				walk(path, depth+1, maxDepth, atHome)
			}
		}
	}
	if home != "" {
		walk(home, 1, repoDepth, true)
	}
	for _, root := range extraRoots {
		if root != "" {
			walk(root, 1, 2, false)
		}
	}
	sort.SliceStable(repos, func(i, j int) bool { return repos[i].LastCommit.AsTime().After(repos[j].LastCommit.AsTime()) })
	return repos
}

// FindRepos lists the git repositories under the machine's home folder and
// alongside its existing projects (for projects kept on another volume).
func (n *Machine) FindRepos(ctx context.Context) []*machinev1.Repo {
	home, _ := os.UserHomeDir()
	tempDir := os.TempDir()
	projects, _ := n.Projects()
	var roots []string
	for _, p := range projects {
		parent := filepath.Clean(filepath.Dir(p.Path))
		if parent == "" || parent == "." || parent == filepath.Dir(parent) {
			continue
		}
		if tempDir != "" && samePath(parent, tempDir) {
			continue
		}
		if home != "" && (samePath(parent, home) || samePath(parent, filepath.Dir(home))) {
			continue
		}
		if slices.ContainsFunc(roots, func(r string) bool { return samePath(r, parent) }) {
			continue
		}
		roots = append(roots, parent)
	}
	return FindRepos(ctx, roots...)
}

// ReposUnder lists the Git repositories in a folder, two levels down, by path: a project
// group's members in its root folder (docs/project-groups.md §3.2). under is "~/…" or a
// full path; the folder itself is not one of them.
func ReposUnder(ctx context.Context, under string) ([]*machinev1.Repo, error) {
	home, _ := os.UserHomeDir()
	dir, err := fullPath(home, under)
	if err != nil {
		return nil, err
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no folder %s", under))
	}
	var repos []*machinev1.Repo
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil || ctx.Err() != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || repoSkip[e.Name()] || len(repos) >= repoLimit {
				continue
			}
			path := filepath.Join(dir, e.Name())
			if r := repoAt(home, path); r != nil {
				repos = append(repos, r)
			} else if depth < 2 {
				walk(path, depth+1)
			}
		}
	}
	walk(dir, 1)
	sort.SliceStable(repos, func(i, j int) bool { return repos[i].Path < repos[j].Path })
	return repos, nil
}

// fullPath is a folder as the person writes it ("~", "~/…" or a full path), in full.
func fullPath(home, path string) (string, error) {
	switch {
	case path == "~":
		return home, nil
	case strings.HasPrefix(path, "~/"):
		return filepath.Join(home, path[2:]), nil
	case !filepath.IsAbs(path):
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%q is not a full path", path))
	}
	return filepath.Clean(path), nil
}

// repoAt describes the repository at path, nil if it is none.
func repoAt(home, path string) *machinev1.Repo {
	git := filepath.Join(path, ".git")
	st, err := os.Stat(git)
	if err != nil || !st.IsDir() {
		return nil
	}
	r := &machinev1.Repo{Path: homePath(home, path)}
	if head, err := os.ReadFile(filepath.Join(git, "HEAD")); err == nil {
		r.Branch = strings.TrimPrefix(strings.TrimSpace(string(head)), "ref: refs/heads/")
		if len(r.Branch) == 40 { // detached
			r.Branch = r.Branch[:7]
		}
	}
	for _, f := range []string{"logs/HEAD", "index", "HEAD"} {
		if fi, err := os.Stat(filepath.Join(git, f)); err == nil {
			r.LastCommit = timestamppb.New(fi.ModTime())
			break
		}
	}
	return r
}

// ListFolders lists the folders in one folder for Add a Project's folder
// browser, each with whether it is a git repository. path is "~/…", "~"
// (or empty) or a full path. Like FindRepos it reads only directory
// entries and .git files, and it doesn't look into the folders macOS
// protects: the person opens one of those on purpose.
func ListFolders(path string, hidden bool) (*machinev1.ListFoldersResponse, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dir := path
	switch {
	case path == "" || path == "~":
		dir = home
	case strings.HasPrefix(path, "~/"):
		dir = filepath.Join(home, path[2:])
	case !filepath.IsAbs(path):
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%q is not a full path", path))
	}
	dir = filepath.Clean(dir)
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no folder %s", path))
	case errors.Is(err, fs.ErrPermission):
		return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("not allowed to read %s", path))
	case err != nil:
		return nil, err
	}
	res := &machinev1.ListFoldersResponse{Path: homePath(home, dir), FullPath: dir}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		res.FullPath = real
	}
	if r := repoAt(home, dir); r != nil {
		all := repoBranches(dir)
		res.DefaultBranch = repoDefaultBranch(dir, all)
		res.Repo, res.Branch, res.Branches = true, r.Branch, capBranches(all, branchLimit, r.Branch, res.DefaultBranch)
		res.WorktreeBranches = repoWorktreeBranches(dir)
		res.Dirty = repoDirty(dir)
	}
	for _, e := range entries {
		isDir := e.IsDir()
		if e.Type()&fs.ModeSymlink != 0 {
			st, err := os.Stat(filepath.Join(dir, e.Name()))
			isDir = err == nil && st.IsDir()
		}
		if !isDir {
			res.Files++
			continue
		}
		if !hidden && strings.HasPrefix(e.Name(), ".") || len(res.Folders) >= folderLimit {
			continue
		}
		p := filepath.Join(dir, e.Name())
		f := &machinev1.Folder{Name: e.Name(), Path: homePath(home, p), Protected: dir == home && runtime.GOOS == "darwin" && protectedOnMac[e.Name()]}
		if !f.Protected {
			if r := repoAt(home, p); r != nil {
				f.Repo, f.Branch = true, r.Branch
			}
		}
		res.Folders = append(res.Folders, f)
	}
	// As Finder sorts them: case aside.
	slices.SortStableFunc(res.Folders, func(a, b *machinev1.Folder) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return res, nil
}

// homePath writes a path as the person does: "~/app" under the home folder.
func homePath(home, path string) string {
	if home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if rel, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return "~/" + filepath.ToSlash(rel)
	}
	return path
}

// repoBranches lists a repository's user-facing local branches by name, from
// its refs and packed-refs: no git process. Session worktree branches
// ("hermesh/…") are skipped so they never crowd out real branches.
func repoBranches(repo string) []string {
	git := filepath.Join(repo, ".git")
	names := map[string]bool{}
	heads := filepath.Join(git, "refs", "heads")
	filepath.WalkDir(heads, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if rel, err := filepath.Rel(heads, p); err == nil {
				if name := filepath.ToSlash(rel); !strings.HasPrefix(name, "hermesh/") {
					names[name] = true
				}
			}
		}
		return nil
	})
	if b, err := os.ReadFile(filepath.Join(git, "packed-refs")); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if _, ref, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
				if name, ok := strings.CutPrefix(ref, "refs/heads/"); ok && !strings.HasPrefix(name, "hermesh/") {
					names[name] = true
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// capBranches limits a sorted branch list to at most limit entries while
// always keeping any existing branch named in keep (such as the current or
// default branch).
func capBranches(branches []string, limit int, keep ...string) []string {
	if len(branches) <= limit {
		return branches
	}
	pinned := make(map[string]bool, len(keep))
	var out []string
	for _, k := range keep {
		if k != "" && !pinned[k] && slices.Contains(branches, k) {
			pinned[k] = true
			out = append(out, k)
		}
	}
	for _, b := range branches {
		if len(out) >= limit {
			break
		}
		if !pinned[b] {
			out = append(out, b)
		}
	}
	slices.Sort(out)
	return out
}

// repoDefaultBranch is a repository's default branch: the one origin/HEAD
// points at, else main or master when it has one, else none. Read from
// .git, as its branches are.
func repoDefaultBranch(repo string, branches []string) string {
	if b, err := os.ReadFile(filepath.Join(repo, ".git", "refs", "remotes", "origin", "HEAD")); err == nil {
		if name, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "ref: refs/remotes/origin/"); ok && name != "" {
			return name
		}
	}
	for _, name := range []string{"main", "master"} {
		if slices.Contains(branches, name) {
			return name
		}
	}
	return ""
}

// repoWorktreeBranches lists the branches checked out in a repository's
// other worktrees (.git/worktrees/*/HEAD): git checks a branch out in one
// place at a time.
func repoWorktreeBranches(repo string) []string {
	entries, err := os.ReadDir(filepath.Join(repo, ".git", "worktrees"))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		head, err := os.ReadFile(filepath.Join(repo, ".git", "worktrees", e.Name(), "HEAD"))
		if err != nil {
			continue
		}
		if name, ok := strings.CutPrefix(strings.TrimSpace(string(head)), "ref: refs/heads/"); ok && !strings.HasPrefix(name, "hermesh/") && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// repoDirty reports whether a repository has uncommitted tracked changes, using
// the same check SwitchBranch enforces before switching branches in place.
func repoDirty(repo string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, _, err := runGit(ctx, repo, os.Environ(), []string{"status", "--porcelain", "--untracked-files=no"})
	return err == nil && strings.TrimSpace(out) != ""
}

// testPrompt is the turn Test runs: short, no tools, one word back.
const testPrompt = "Reply with the single word ready, and nothing else. Use no tools."

// testTimeout bounds a test turn, sign-in prompts and slow starts included.
const testTimeout = 90 * time.Second

// TestAgent runs one short turn of a coding agent in a scratch folder and
// reports its answer: proof that it is installed and signed in. Nothing is
// kept and no tool may run.
func (n *Machine) TestAgent(ctx context.Context, name string) (*machinev1.TestAgentResponse, error) {
	_, hasDisc := n.cfg.Discoverers[name]
	_, hasDrv := n.cfg.Drivers[name]
	if !hasDisc && !hasDrv {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no coding agent %q here", name))
	}
	if n.sessions == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("sessions engine not initialized"))
	}
	inst, drv, err := n.sessions.ResolveDriver(name)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "hermesh-test-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "tmp")
	_ = os.Mkdir(tmp, 0o700)
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	start := time.Now()
	n.audit.Log(AuditRecord{Kind: "test", Subject: name})
	envMap := map[string]string{}
	for _, kv := range shellenv.Env(tmp) {
		if k, v, ok := strings.Cut(kv, "="); ok {
			envMap[k] = v
		}
	}
	sel := n.testAgentSelection(name)
	sess, err := drv.StartSession(ctx, rt.StartSpec{
		SessionID:     "test",
		Workdir:       dir,
		Instance:      inst,
		Selection:     sel,
		EffectiveMode: identityv1.RuntimeMode_RUNTIME_MODE_SUPERVISED,
		ExtraEnv:      envMap,
		Gate: func(context.Context, rt.ToolGateRequest) (rt.ToolGateResult, error) {
			return rt.ToolGateResult{Allowed: false, Feedback: "a test turn uses no tools"}, nil
		},
	})
	if err != nil {
		return &machinev1.TestAgentResponse{Reply: err.Error(), Millis: uint32(time.Since(start).Milliseconds())}, nil
	}
	defer sess.Close()
	if err := sess.StartTurn(ctx, rt.TurnInput{
		RunID:         "run_test",
		Prompt:        testPrompt,
		Selection:     sel,
		EffectiveMode: identityv1.RuntimeMode_RUNTIME_MODE_SUPERVISED,
	}); err != nil {
		return &machinev1.TestAgentResponse{Reply: err.Error(), Millis: uint32(time.Since(start).Milliseconds())}, nil
	}
	var streamed strings.Builder
	var reply string
	for {
		select {
		case <-ctx.Done():
			return &machinev1.TestAgentResponse{Reply: "no answer in time", Millis: uint32(time.Since(start).Milliseconds())}, nil
		case e, ok := <-sess.Events():
			if !ok {
				return &machinev1.TestAgentResponse{Reply: "it stopped before answering", Millis: uint32(time.Since(start).Milliseconds())}, nil
			}
			switch e.Kind {
			case rt.EventAssistantDelta:
				streamed.WriteString(e.Text)
			case rt.EventAssistantMessage:
				if strings.TrimSpace(e.Text) != "" {
					reply = strings.TrimSpace(e.Text)
				}
			case rt.EventTurnFailed:
				why := strings.TrimSpace(e.ErrorMessage)
				if why == "" && e.Failure != nil {
					why = strings.TrimSpace(e.Failure.Message)
				}
				if why == "" {
					why = strings.TrimSpace(e.Text)
				}
				return &machinev1.TestAgentResponse{Reply: why, Millis: uint32(time.Since(start).Milliseconds())}, nil
			case rt.EventTurnCompleted:
				if reply == "" {
					reply = strings.TrimSpace(e.Text)
				}
				if reply == "" {
					reply = strings.TrimSpace(streamed.String())
				}
				return &machinev1.TestAgentResponse{Ok: reply != "", Reply: reply, Millis: uint32(time.Since(start).Milliseconds())}, nil
			}
		}
	}
}

// isRepoTop: path is the top level of a git repository now (its .git a
// folder, or a worktree's .git file), read from the file system alone.
func isRepoTop(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(path, ".git"))
	return err == nil
}

// CreateFolder makes a new empty folder for a project (a setting, the owner's
// devices only): in any writable folder on the machine, named by one plain
// name, never over something there. With GitInit it becomes a git repository
// with one empty commit, so sessions can take worktrees of it. It returns the
// new folder as the person writes it ("~/code/app" or "/vol3/projects/app").
func CreateFolder(ctx context.Context, c *identityv1.CreateFolder) (string, error) {
	home, _ := os.UserHomeDir()
	parent := c.Parent
	switch {
	case parent == "" || parent == "~":
		if home == "" {
			return "", errors.New("home directory unknown")
		}
		parent = home
	case strings.HasPrefix(parent, "~/") || strings.HasPrefix(parent, "~"+string(filepath.Separator)):
		if home == "" {
			return "", errors.New("home directory unknown")
		}
		parent = filepath.Join(home, parent[2:])
	case !filepath.IsAbs(parent):
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%q is not a full path", c.Parent))
	}
	name := c.Name
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\`) || len(name) > 255 {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%q is not a folder name (one name, not starting with a dot)", name))
	}
	realParent, err := filepath.EvalSymlinks(parent)
	switch {
	case errors.Is(err, fs.ErrPermission):
		return "", connect.NewError(connect.CodePermissionDenied, fmt.Errorf("not allowed to open %s", c.Parent))
	case err != nil:
		return "", connect.NewError(connect.CodeNotFound, fmt.Errorf("no folder %s", c.Parent))
	}
	if st, err := os.Stat(realParent); err != nil || !st.IsDir() {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s is not a folder", c.Parent))
	}
	dir := filepath.Join(realParent, name)
	if err := os.Mkdir(dir, 0o755); errors.Is(err, fs.ErrExist) {
		return "", connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("%s is already there", name))
	} else if errors.Is(err, fs.ErrPermission) {
		target := c.Parent
		if target == "" {
			target = "~"
		}
		return "", connect.NewError(connect.CodePermissionDenied, fmt.Errorf("not allowed to create a folder in %s", target))
	} else if err != nil {
		return "", err
	}
	if c.GitInit {
		if err := initRepo(ctx, dir); err != nil {
			_ = os.RemoveAll(dir)
			return "", fmt.Errorf("make it a git repository: %w", err)
		}
	}
	realHome := home
	if home != "" {
		if rh, err := filepath.EvalSymlinks(home); err == nil {
			realHome = rh
		}
	}
	return homePath(realHome, dir), nil
}

// initRepo makes dir a git repository with one empty commit, authored as the
// machine's git user, or as Hermesh when it has none.
func initRepo(ctx context.Context, dir string) error {
	if _, err := git(ctx, dir, "init", "-q"); err != nil {
		return err
	}
	args := []string{"commit", "-q", "--allow-empty", "-m", "Initial commit"}
	if who, _ := git(ctx, dir, "config", "user.email"); strings.TrimSpace(who) == "" {
		args = append([]string{"-c", "user.name=Hermesh", "-c", "user.email=hermesh@localhost"}, args...)
	}
	_, err := git(ctx, dir, args...)
	return err
}
