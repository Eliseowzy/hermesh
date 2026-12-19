package vcs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Sessions that start together each add a worktree to the same repository, with no lock of
// Hermesh's between them: every one is made, on its own branch.
func TestPrepareWorktreesTogether(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	mgr := NewManager(filepath.Join(t.TempDir(), "worktrees"))

	const n = 16
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			wt, branch, created, err := mgr.PrepareWorktree(ctx, repo, fmt.Sprintf("s_%02d", i), "main", "")
			switch {
			case err != nil:
				errs[i] = err
			case !created || branch != fmt.Sprintf("hermesh/s_%02d", i):
				errs[i] = fmt.Errorf("created = %v, branch = %q", created, branch)
			default:
				_, errs[i] = os.Stat(filepath.Join(wt, "README.md"))
			}
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("worktree %d: %v", i, err)
		}
	}
}

// A session's worktree asked for from two places at once is made once: neither clears what
// the other is making.
func TestPrepareOneWorktreeTwice(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	mgr := NewManager(filepath.Join(t.TempDir(), "worktrees"))

	const n = 4
	var wg sync.WaitGroup
	var made [n]bool
	var errs [n]error
	for i := range n {
		wg.Go(func() { _, _, made[i], errs[i] = mgr.PrepareWorktree(ctx, repo, "s_same", "main", "") })
	}
	wg.Wait()
	created := 0
	for i := range n {
		if errs[i] != nil {
			t.Errorf("caller %d: %v", i, errs[i])
		}
		if made[i] {
			created++
		}
	}
	if _, err := os.Stat(filepath.Join(mgr.WorktreePath("s_same"), "README.md")); err != nil || created != 1 {
		t.Fatalf("the worktree was made %d times (%v)", created, err)
	}
	if len(mgr.worktreeLocks) != 0 {
		t.Fatalf("%d locks are kept", len(mgr.worktreeLocks))
	}
}

// A worktree's folder that is there and empty is the one git checks out into: a process
// started in it meanwhile stays in the worktree. And a worktree there already is not "created".
func TestPrepareWorktreeInEmptyFolder(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	mgr := NewManager(filepath.Join(t.TempDir(), "worktrees"))

	wt := mgr.WorktreePath("s_early")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(wt)
	if err != nil {
		t.Fatal(err)
	}
	got, _, created, err := mgr.PrepareWorktree(ctx, repo, "s_early", "main", "")
	if err != nil || got != wt || !created {
		t.Fatalf("PrepareWorktree = %q, created %v, %v", got, created, err)
	}
	after, err := os.Stat(wt)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("the folder was made anew (%v)", err)
	}
	if _, err := os.Stat(filepath.Join(wt, "README.md")); err != nil {
		t.Fatalf("the worktree has no files: %v", err)
	}

	if _, _, created, err := mgr.PrepareWorktree(ctx, repo, "s_early", "main", ""); err != nil || created {
		t.Fatalf("a worktree there already: created %v, %v", created, err)
	}
}

// A new worktree's baseline checkpoint, taken without reading its files, is the one reading
// them gives: the same tree, kept under the same ref.
func TestNewWorktreeCheckpointIsTheHashedOne(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	mgr := NewManager(filepath.Join(t.TempDir(), "worktrees"))
	wt, _, _, err := mgr.PrepareWorktree(ctx, repo, "s_cp0", "main", "")
	if err != nil {
		t.Fatal(err)
	}

	fast, err := mgr.CaptureNewWorktreeCheckpoint(ctx, wt, "ckpt_fast", "s_cp0")
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := runGit(ctx, wt, nil, "rev-parse", "refs/hermesh/checkpoints/s_cp0/0^{tree}")
	if err != nil {
		t.Fatalf("the checkpoint is not kept under its ref: %v", err)
	}
	hashed, err := mgr.CaptureCheckpoint(ctx, wt, "ckpt_hashed", "s_cp0", "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if fast.GitTreeOid == "" || fast.GitTreeOid != hashed.GitTreeOid || fast.HeadOid != hashed.HeadOid || fast.RunOrdinal != 0 {
		t.Fatalf("fast = %v, hashed = %v", fast, hashed)
	}
	if strings.TrimSpace(pinned) != fast.GitTreeOid {
		t.Fatalf("the ref keeps tree %q, want %q", pinned, fast.GitTreeOid)
	}
	if len(fast.Files) != 0 || len(hashed.Files) != 0 {
		t.Fatalf("a new worktree has no changed files: %v, %v", fast.Files, hashed.Files)
	}
}

func TestPrepareWorktreeCrossMountPlacement(t *testing.T) {
	ctx := context.Background()
	homeWT := filepath.Join(t.TempDir(), "home-data", "worktrees")
	extVol := t.TempDir()
	t.Setenv("HERMESH_TEST_SEPARATE_MOUNTS", extVol)

	// 1. Project on the same filesystem as homeWT stays in homeWT.
	sameRepo := initTestRepo(t)
	mgr := NewManager(homeWT)
	wtSame, _, created, err := mgr.PrepareWorktree(ctx, sameRepo, "s_same_disk", "main", "")
	if err != nil || !created {
		t.Fatalf("same-disk PrepareWorktree: created=%v err=%v", created, err)
	}
	if wtSame != filepath.Join(homeWT, "s_same_disk") {
		t.Fatalf("same-disk worktree path = %q, want %q", wtSame, filepath.Join(homeWT, "s_same_disk"))
	}

	// 2. Project on a separate volume co-locates its worktree in <project-parent>/.hermesh/worktrees/<id>,
	// never cloning checkout files onto homeWT's volume.
	extParent := filepath.Join(extVol, "Projects")
	if err := os.MkdirAll(extParent, 0o755); err != nil {
		t.Fatal(err)
	}
	extRepo := filepath.Join(extParent, "bigrepo")
	if err := os.MkdirAll(extRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "t@t"},
		{"config", "user.name", "t"},
	} {
		if _, err := runGit(ctx, extRepo, nil, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(extRepo, "README.md"), []byte("# bigrepo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, extRepo, nil, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, extRepo, nil, "commit", "-m", "init"); err != nil {
		t.Fatal(err)
	}

	wtCross, _, created, err := mgr.PrepareWorktree(ctx, extRepo, "s_cross_disk", "main", "")
	if err != nil || !created {
		t.Fatalf("cross-disk PrepareWorktree: created=%v err=%v", created, err)
	}
	wantCross := filepath.Join(extParent, ".hermesh", "worktrees", "s_cross_disk")
	if realWant, rErr := filepath.EvalSymlinks(filepath.Dir(wantCross)); rErr == nil {
		wantCross = filepath.Join(realWant, "s_cross_disk")
	}
	if realGot, rErr := filepath.EvalSymlinks(wtCross); rErr == nil {
		wtCross = realGot
	}
	if wtCross != wantCross {
		t.Fatalf("cross-disk worktree path = %q, want %q", wtCross, wantCross)
	}
	if _, err := os.Stat(filepath.Join(homeWT, "s_cross_disk")); !os.IsNotExist(err) {
		t.Fatalf("cross-disk worktree unexpectedly touched homeWT: %v", err)
	}

	// 3. Explicit --worktrees-dir overrides automatic placement even across mounts.
	explicitRoot := filepath.Join(t.TempDir(), "custom-worktrees")
	explicitMgr := NewManagerWithExplicit(explicitRoot, true)
	wtExplicit, _, created, err := explicitMgr.PrepareWorktree(ctx, extRepo, "s_explicit_dir", "main", "")
	if err != nil || !created {
		t.Fatalf("explicit PrepareWorktree: created=%v err=%v", created, err)
	}
	if wtExplicit != filepath.Join(explicitRoot, "s_explicit_dir") {
		t.Fatalf("explicit worktree path = %q, want %q", wtExplicit, filepath.Join(explicitRoot, "s_explicit_dir"))
	}
}

func TestFastGitMetadataMatchesRepoAndWorktrees(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	mgr := NewManager(filepath.Join(t.TempDir(), "worktrees"))

	// Plain non-git directory and missing directory.
	plain := t.TempDir()
	if IsGitRepo(ctx, plain) || IsGitRepo(ctx, filepath.Join(plain, "missing")) {
		t.Fatal("expected plain/missing directory not to be a git repo")
	}
	if got := CurrentBranch(ctx, plain); got != "" {
		t.Fatalf("CurrentBranch(plain) = %q, want empty", got)
	}
	if HasLocalBranch(ctx, plain, "main") {
		t.Fatal("HasLocalBranch(plain) = true, want false")
	}

	// Main repository root and nested subdirectory.
	sub := filepath.Join(repo, "nested", "dir")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{repo, sub} {
		if !IsGitRepo(ctx, dir) {
			t.Fatalf("IsGitRepo(%q) = false, want true", dir)
		}
		if got := CurrentBranch(ctx, dir); got != "main" {
			t.Fatalf("CurrentBranch(%q) = %q, want main", dir, got)
		}
		if !HasLocalBranch(ctx, dir, "main") || HasLocalBranch(ctx, dir, "no-such-branch") {
			t.Fatalf("HasLocalBranch mismatch in %q", dir)
		}
		// Git ref names are case-sensitive even on case-insensitive filesystems, and reject trailing slashes.
		if HasLocalBranch(ctx, dir, "MAIN") || HasLocalBranch(ctx, dir, "main/") {
			t.Fatalf("HasLocalBranch accepted wrong case or trailing slash in %q", dir)
		}
	}

	// Incomplete .git directory (only HEAD, no objects/refs/config) must not be treated as a git worktree.
	bogus := t.TempDir()
	if err := os.MkdirAll(filepath.Join(bogus, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bogus, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if IsGitRepo(ctx, bogus) {
		t.Fatal("IsGitRepo(incomplete .git) = true, want false")
	}

	// Linked worktree on a slashed branch name, plus packed-refs lookup.
	wt, branch, _, err := mgr.PrepareWorktree(ctx, repo, "s_meta", "main", "hermesh/s_meta")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, nil, "pack-refs", "--all"); err != nil {
		t.Fatal(err)
	}
	if !IsGitRepo(ctx, wt) {
		t.Fatal("IsGitRepo(worktree) = false, want true")
	}
	if got := CurrentBranch(ctx, wt); got != branch {
		t.Fatalf("CurrentBranch(worktree) = %q, want %q", got, branch)
	}
	if !HasLocalBranch(ctx, wt, "main") || !HasLocalBranch(ctx, repo, "hermesh/s_meta") {
		t.Fatal("packed branch ref not detected")
	}

	// Detached HEAD falls back to short commit hash; bare repository is not a worktree.
	if _, err := runGit(ctx, wt, nil, "checkout", "--detach", "HEAD"); err != nil {
		t.Fatal(err)
	}
	wantShort, err := runGit(ctx, wt, nil, "rev-parse", "--short", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if got := CurrentBranch(ctx, wt); got != strings.TrimSpace(wantShort) {
		t.Fatalf("CurrentBranch(detached) = %q, want %q", got, strings.TrimSpace(wantShort))
	}

	bareDir := filepath.Join(t.TempDir(), "bare.git")
	if _, err := runGit(ctx, plain, nil, "init", "--bare", bareDir); err != nil {
		t.Fatal(err)
	}
	if IsGitRepo(ctx, bareDir) {
		t.Fatal("IsGitRepo(bare) = true, want false")
	}
}
