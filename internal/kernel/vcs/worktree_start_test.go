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
