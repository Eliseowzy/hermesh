package vcs

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupOriginAndClones(t *testing.T) (srcRepo, dstRepo string) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	srcRepo = filepath.Join(root, "src")
	dstRepo = filepath.Join(root, "dst")

	run := func(dir string, args ...string) {
		t.Helper()
		if _, err := runGit(ctx, dir, nil, args...); err != nil {
			t.Fatalf("git %v in %s: %v", args, dir, err)
		}
	}
	if err := os.MkdirAll(origin, 0o755); err != nil {
		t.Fatal(err)
	}
	run(origin, "init", "--bare", "-b", "main", "-q")
	run(root, "clone", "-q", origin, srcRepo)
	run(srcRepo, "checkout", "-B", "main")
	run(srcRepo, "config", "user.name", "Tester")
	run(srcRepo, "config", "user.email", "tester@example.com")
	if err := os.WriteFile(filepath.Join(srcRepo, ".gitignore"), []byte(".env\nnode_modules/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRepo, "app.go"), []byte("package app\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(srcRepo, "add", ".")
	run(srcRepo, "commit", "-q", "-m", "initial")
	run(srcRepo, "push", "-q", "-u", "origin", "HEAD:main")
	run(root, "clone", "-q", origin, dstRepo)
	run(dstRepo, "config", "user.name", "Tester")
	run(dstRepo, "config", "user.email", "tester@example.com")
	return srcRepo, dstRepo
}

// transferBundle runs the kernel's bundle path from srcWorkdir to dstRepo and returns the bundle's size.
func transferBundle(t *testing.T, srcWorkdir, dstRepo, migrationID, oldSessionID, newSessionID string, refs []string) (uint64, error) {
	t.Helper()
	ctx := context.Background()
	haves := HaveCommits(ctx, dstRepo, MigrationBaseCandidates(ctx, srcWorkdir))
	path := filepath.Join(t.TempDir(), "migration.bundle")
	n, _, err := CreateMigrationBundle(ctx, srcWorkdir, path, refs, haves)
	if err != nil {
		return 0, err
	}
	return n, FetchMigrationBundle(ctx, dstRepo, path, migrationID, oldSessionID, newSessionID)
}

func TestPureGitMigrationRoundTrip(t *testing.T) {
	ctx := context.Background()
	srcRepo, dstRepo := setupOriginAndClones(t)

	// Prepare source worktree with unpushed commit, staged file, unstaged edit, untracked file,
	// checkpoint ref, excluded large file, and ignored .env + node_modules.
	srcMgr := NewManagerWithExplicit(filepath.Join(t.TempDir(), "src-wt"), true)
	wtSrc, branch, _, err := srcMgr.PrepareWorktree(ctx, srcRepo, "s_src_01", "main", "feat/migrate-test")
	if err != nil {
		t.Fatalf("PrepareWorktree: %v", err)
	}
	if _, err := runGit(ctx, wtSrc, nil, "config", "user.name", "Tester"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, wtSrc, nil, "config", "user.email", "tester@example.com"); err != nil {
		t.Fatal(err)
	}

	// Unpushed commit + checkpoint
	if err := os.WriteFile(filepath.Join(wtSrc, "app.go"), []byte("package app\n// committed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, wtSrc, nil, "commit", "-q", "-am", "local commit"); err != nil {
		t.Fatal(err)
	}
	if _, err := srcMgr.CaptureCheckpoint(ctx, wtSrc, "cp_1", "s_src_01", "r_1", 1, ""); err != nil {
		t.Fatalf("CaptureCheckpoint: %v", err)
	}

	// Staged, unstaged, untracked, large file (to exclude), .env (ignored sensitive), node_modules (regenerable)
	if err := os.WriteFile(filepath.Join(wtSrc, "staged.go"), []byte("package app\n// staged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, wtSrc, nil, "add", "staged.go"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtSrc, "app.go"), []byte("package app\n// unstaged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtSrc, "notes.txt"), []byte("untracked notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtSrc, "big.bin"), bytes.Repeat([]byte("X"), 2<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtSrc, ".env"), []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(wtSrc, "node_modules", "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtSrc, "node_modules", "pkg", "index.js"), []byte("module.exports={}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Scan without excludes first -> should find big.bin and .env (not node_modules)
	scan1, err := ScanWorktreeForMigration(ctx, wtSrc, nil)
	if err != nil {
		t.Fatalf("ScanWorktreeForMigration: %v", err)
	}
	if scan1.HasConflicts {
		t.Fatalf("unexpected conflicts")
	}
	if len(scan1.LargeFiles) != 1 || scan1.LargeFiles[0].Path != "big.bin" {
		t.Fatalf("LargeFiles = %+v, want [big.bin]", scan1.LargeFiles)
	}
	if len(scan1.SkippedIgnoredFiles) != 1 || scan1.SkippedIgnoredFiles[0] != ".env" {
		t.Fatalf("SkippedIgnoredFiles = %+v, want [.env]", scan1.SkippedIgnoredFiles)
	}

	// Create snapshot excluding big.bin (source big.bin stays untouched!)
	snap, err := CreateMigrationSnapshot(ctx, wtSrc, "mig_test_1", "s_src_01", []string{"big.bin"})
	if err != nil {
		t.Fatalf("CreateMigrationSnapshot: %v", err)
	}
	if len(snap.CheckpointRefs) != 1 {
		t.Fatalf("CheckpointRefs = %v, want 1 checkpoint", snap.CheckpointRefs)
	}

	// The bundle path the kernel runs: the target says which base candidates it has, the
	// source bundles the rest, the target fetches only this migration's refs from it.
	recvBytes, err := transferBundle(t, wtSrc, dstRepo, "mig_test_1", "s_src_01", "s_dst_01", append([]string{snap.SnapshotRef}, snap.CheckpointRefs...))
	if err != nil {
		t.Fatalf("bundle transfer: %v", err)
	}
	if recvBytes == 0 {
		t.Fatalf("expected non-zero bundle bytes")
	}

	// Restore target worktree
	dstMgr := NewManagerWithExplicit(filepath.Join(t.TempDir(), "dst-wt"), true)
	wtDst, dstBranch, _, err := RestoreMigrationWorktree(ctx, dstMgr, dstRepo, "s_dst_01", "mig_test_1", branch)
	if err != nil {
		t.Fatalf("RestoreMigrationWorktree: %v", err)
	}
	if dstBranch != branch {
		t.Fatalf("dstBranch = %q, want %q", dstBranch, branch)
	}

	// Verify exact git status, file contents, exclusion of big.bin, and checkpoint presence on dst!
	statusOut, err := runGit(ctx, wtDst, nil, "status", "--porcelain")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{" M app.go", "A  staged.go", "?? notes.txt"} {
		if !strings.Contains(statusOut, want) {
			t.Fatalf("dst status missing %q:\n%s", want, statusOut)
		}
	}
	if _, err := os.Stat(filepath.Join(wtDst, "big.bin")); !os.IsNotExist(err) {
		t.Fatalf("excluded big.bin should not exist in dst worktree")
	}
	if _, err := os.Stat(filepath.Join(wtSrc, "big.bin")); err != nil {
		t.Fatalf("excluded big.bin must remain intact on source: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wtDst, ".env")); !os.IsNotExist(err) {
		t.Fatalf("ignored .env should not be silently copied")
	}
	// Verify migrated checkpoint ref exists on target!
	if _, err := runGit(ctx, dstRepo, nil, "rev-parse", "--verify", "refs/hermesh/checkpoints/s_dst_01/1"); err != nil {
		t.Fatalf("migrated checkpoint ref missing on target: %v", err)
	}
	// Verify ephemeral migration ref was cleaned up on target!
	if _, err := runGit(ctx, dstRepo, nil, "rev-parse", "--verify", "refs/hermesh/migrate/mig_test_1"); err == nil {
		t.Fatalf("ephemeral migration ref should be deleted on target")
	}
}

func TestDetectCaseCollisionAndBranchConflict(t *testing.T) {
	ctx := context.Background()
	srcRepo, dstRepo := setupOriginAndClones(t)

	// Pre-occupy branch "feat/dup" on dstRepo with a different commit!
	if _, err := runGit(ctx, dstRepo, nil, "checkout", "-q", "-b", "feat/dup"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dstRepo, "other.txt"), []byte("dst\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, dstRepo, nil, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, dstRepo, nil, "commit", "-q", "-m", "dst divergent"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, dstRepo, nil, "checkout", "-q", "main"); err != nil {
		t.Fatal(err)
	}

	// Create case-colliding files on Linux srcRepo (skip collision check if host FS is case-insensitive)
	if !IsCaseInsensitiveFS(srcRepo) {
		if err := os.WriteFile(filepath.Join(srcRepo, "Readme.md"), []byte("a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(srcRepo, "README.md"), []byte("b\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		snap, err := CreateMigrationSnapshot(ctx, srcRepo, "mig_case", "s_case", nil)
		if err != nil {
			t.Fatal(err)
		}
		if !snap.HasCaseCollision {
			t.Fatalf("expected HasCaseCollision=true for Readme.md vs README.md")
		}
		DeleteMigrationRef(ctx, srcRepo, "mig_case")
	}

	// Verify safe branch derivation does not overwrite dst's divergent feat/dup
	headOut, _ := runGit(ctx, srcRepo, nil, "rev-parse", "HEAD")
	picked := pickSafeBranch(ctx, dstRepo, "feat/dup", strings.TrimSpace(headOut))
	if picked != "feat/dup-2" {
		t.Fatalf("pickSafeBranch = %q, want feat/dup-2", picked)
	}
}

func TestScanReportsChangedLFSFiles(t *testing.T) {
	ctx := context.Background()
	src, _ := setupOriginAndClones(t)
	if err := os.WriteFile(filepath.Join(src, ".gitattributes"), []byte("*.psd filter=lfs diff=lfs merge=lfs -text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, src, nil, "add", ".gitattributes"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, src, nil, "commit", "-q", "-m", "lfs attrs"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "art.psd"), []byte("pixels"), 0o644); err != nil {
		t.Fatal(err)
	}
	scan, err := ScanWorktreeForMigration(ctx, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(scan.LFSFiles) != 1 || scan.LFSFiles[0] != "art.psd" {
		t.Fatalf("LFSFiles = %v, want [art.psd]", scan.LFSFiles)
	}
}

func TestIsCaseInsensitiveFSWritesNothing(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Probe.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, upperErr := os.Stat(filepath.Join(dir, "PROBE.TXT"))
	if got := IsCaseInsensitiveFS(dir); got != (upperErr == nil) {
		t.Fatalf("IsCaseInsensitiveFS = %v, want %v", got, upperErr == nil)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("the probe wrote into the directory: %v", entries)
	}
}
