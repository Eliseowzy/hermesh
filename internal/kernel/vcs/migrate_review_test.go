package vcs

// Regression tests for the defects found in the review of PR #128. Each test states
// what a correct implementation does; the original probe's name is kept.

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func rvGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := runGit(context.Background(), dir, nil, args...)
	if err != nil {
		t.Fatalf("git %v in %s: %v", args, dir, err)
	}
	return strings.TrimSpace(out)
}

func rvRandFile(t *testing.T, path string, n int) {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// R1: a change that does not compress (once failed on git's 1 MiB http.postBuffer probe).
func TestReview_LargeIncompressibleChange(t *testing.T) {
	ctx := context.Background()
	src, dst := setupOriginAndClones(t)
	rvRandFile(t, filepath.Join(src, "photo.bin"), 3<<20) // 3 MiB untracked, incompressible

	snap, err := CreateMigrationSnapshot(ctx, src, "mig_r1", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	n, err := transferBundle(t, src, dst, "mig_r1", "", "", []string{snap.SnapshotRef})
	if err != nil {
		t.Fatalf("transfer: %v", err)
	}
	if n < 3<<20 {
		t.Fatalf("bundle is %d bytes, smaller than the incompressible file", n)
	}
	mgr := NewManagerWithExplicit(filepath.Join(t.TempDir(), "wt"), true)
	wt, _, _, err := RestoreMigrationWorktree(ctx, mgr, dst, "s_dst_r1", "mig_r1", "main")
	if err != nil {
		t.Fatalf("restore on target fails: %v", err)
	}
	if st, err := os.Stat(filepath.Join(wt, "photo.bin")); err != nil || st.Size() != 3<<20 {
		t.Fatalf("photo.bin on target: %v", err)
	}
}

// R2: a proxy in the environment must not matter (the transfer has no HTTP leg any more).
func TestReview_ProxyEnvBreaksLoopbackBridge(t *testing.T) {
	ctx := context.Background()
	src, dst := setupOriginAndClones(t)
	if err := os.WriteFile(filepath.Join(src, "n.txt"), []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i, mode := range []string{"env http_proxy", "git config http.proxy"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("NO_PROXY", "")
			t.Setenv("no_proxy", "")
			if mode == "env http_proxy" {
				t.Setenv("http_proxy", "http://127.0.0.1:9") // nothing listens: stands for any proxy
				t.Setenv("HTTP_PROXY", "http://127.0.0.1:9")
			} else {
				rvGit(t, src, "config", "http.proxy", "http://127.0.0.1:9")
				defer rvGit(t, src, "config", "--unset", "http.proxy")
			}
			id := fmt.Sprintf("mig_r2_%d", i)
			snap, err := CreateMigrationSnapshot(ctx, src, id, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := transferBundle(t, src, dst, id, "", "", []string{snap.SnapshotRef}); err != nil {
				t.Errorf("transfer with a proxy configured: %v", err)
			}
		})
	}
}

// R3: the target is ahead of the source and the repository has no tags: only the change travels.
func TestReview_TargetAheadSendsWholeHistory(t *testing.T) {
	ctx := context.Background()
	src, dst := setupOriginAndClones(t)
	// 20 commits of 200 KiB incompressible data each: ~4 MiB of history both sides share.
	for i := range 20 {
		rvRandFile(t, filepath.Join(src, "assets", fmt.Sprintf("a%02d.bin", i)), 200<<10)
		rvGit(t, src, "add", "-A")
		rvGit(t, src, "commit", "-q", "-m", fmt.Sprintf("c%d", i))
	}
	rvGit(t, src, "push", "-q", "origin", "HEAD:main")
	rvGit(t, dst, "pull", "-q", "origin", "main")
	// Somebody else pushes one more commit; only the target pulls it.
	other := filepath.Join(t.TempDir(), "other")
	rvGit(t, filepath.Dir(other), "clone", "-q", rvGit(t, src, "remote", "get-url", "origin"), other)
	rvGit(t, other, "config", "user.name", "o")
	rvGit(t, other, "config", "user.email", "o@example.com")
	if err := os.WriteFile(filepath.Join(other, "new.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rvGit(t, other, "add", "-A")
	rvGit(t, other, "commit", "-q", "-m", "newer")
	rvGit(t, other, "push", "-q", "origin", "HEAD:main")
	rvGit(t, dst, "pull", "-q", "origin", "main")

	// The session's whole change on the source: one line.
	if err := os.WriteFile(filepath.Join(src, "app.go"), []byte("package app\n// one line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	scan, err := ScanWorktreeForMigration(ctx, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := CreateMigrationSnapshot(ctx, src, "mig_r3", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	total, err := transferBundle(t, src, dst, "mig_r3", "", "", []string{snap.SnapshotRef})
	t.Logf("pre-flight DirtyBytes=%d; bundle bytes=%d; err=%v", scan.DirtyBytes, total, err)
	if err != nil {
		t.Fatal(err)
	}
	if total > 1<<20 {
		t.Errorf("a %d-byte change sent %d bytes: the shared history was sent again", scan.DirtyBytes, total)
	}
}

// R4: a file the user chose to skip must not travel, staged or not.
func TestReview_SkippedFileStillTravelsWhenStaged(t *testing.T) {
	ctx := context.Background()
	src, dst := setupOriginAndClones(t)
	rvRandFile(t, filepath.Join(src, "huge.bin"), 600<<10)
	rvGit(t, src, "add", "huge.bin") // staged, as an agent's `git add -A` leaves it

	snap, err := CreateMigrationSnapshot(ctx, src, "mig_r4", "", []string{"huge.bin"})
	if err != nil {
		t.Fatal(err)
	}
	idxFiles := rvGit(t, src, "ls-tree", "-r", "--name-only", snap.SnapshotRef+"^2")
	n, err := transferBundle(t, src, dst, "mig_r4", "", "", []string{snap.SnapshotRef})
	if err != nil {
		t.Fatalf("transfer: %v", err)
	}
	mgr := NewManagerWithExplicit(filepath.Join(t.TempDir(), "wt"), true)
	wt, _, _, err := RestoreMigrationWorktree(ctx, mgr, dst, "s_dst_r4", "mig_r4", "main")
	if err != nil {
		t.Fatal(err)
	}
	status := rvGit(t, wt, "status", "--porcelain")
	t.Logf("index snapshot holds: %q; bytes sent=%d; target status:\n%s", idxFiles, n, status)
	if strings.Contains(idxFiles, "huge.bin") {
		t.Errorf("the skipped file is in the index snapshot and was sent (%d bytes)", n)
	}
	if strings.Contains(status, "huge.bin") {
		t.Errorf("target shows the skipped file: %q", status)
	}
	if n > 300<<10 {
		t.Errorf("bundle is %d bytes: the skipped 600 KiB file travelled", n)
	}
	if got := rvGit(t, src, "diff", "--cached", "--name-only"); got != "huge.bin" {
		t.Errorf("the source's own index changed: staged=%q", got)
	}
}

// R5: the target fetches only the migration's refs, whatever else the bundle carries.
func TestReview_TargetAcceptsAnyRefUpdate(t *testing.T) {
	ctx := context.Background()
	src, dst := setupOriginAndClones(t)
	// Unpushed work on a branch of the target that is not checked out.
	rvGit(t, dst, "checkout", "-q", "-b", "precious")
	if err := os.WriteFile(filepath.Join(dst, "work.txt"), []byte("unpushed work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rvGit(t, dst, "add", "-A")
	rvGit(t, dst, "commit", "-q", "-m", "precious work")
	precious := rvGit(t, dst, "rev-parse", "precious")
	rvGit(t, dst, "checkout", "-q", "main")

	if err := os.WriteFile(filepath.Join(src, "n.txt"), []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := CreateMigrationSnapshot(ctx, src, "mig_r5", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	// A source that bundles other refs than it was asked for.
	rvGit(t, src, "update-ref", "refs/heads/precious", snap.SnapshotRef)
	rvGit(t, src, "update-ref", "refs/tags/v9.9.9", snap.SnapshotRef)
	_, err = transferBundle(t, src, dst, "mig_r5", "", "", []string{snap.SnapshotRef, "refs/heads/precious", "refs/tags/v9.9.9"})
	now, _ := runGit(ctx, dst, nil, "rev-parse", "--verify", "precious")
	tag, _ := runGit(ctx, dst, nil, "rev-parse", "--verify", "refs/tags/v9.9.9")
	t.Logf("err=%v precious before=%s after=%s tag=%s", err, precious[:8], strings.TrimSpace(now), strings.TrimSpace(tag))
	if err != nil {
		t.Fatalf("the migration's own ref should still arrive: %v", err)
	}
	if strings.TrimSpace(now) != precious {
		t.Errorf("the target's branch `precious` was moved by the incoming bundle (was %s)", precious[:8])
	}
	if strings.TrimSpace(tag) != "" {
		t.Errorf("the incoming bundle created tag v9.9.9 on the target")
	}
}

// R6: a bundle that does not deliver the migration's ref must surface as an error.
func TestReview_RejectedRefIsReportedAsSuccess(t *testing.T) {
	ctx := context.Background()
	src, dst := setupOriginAndClones(t)
	if err := os.WriteFile(filepath.Join(src, "n.txt"), []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := CreateMigrationSnapshot(ctx, src, "mig_r6", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	// The bundle carries the snapshot under another name only.
	rvGit(t, src, "update-ref", "refs/heads/other", snap.SnapshotRef)
	if _, err := transferBundle(t, src, dst, "mig_r6", "", "", []string{"refs/heads/other"}); err == nil {
		t.Errorf("the migration ref never arrived, yet the transfer reports success")
	}
	// A truncated bundle.
	path := filepath.Join(t.TempDir(), "b.bundle")
	if _, _, err := CreateMigrationBundle(ctx, src, path, []string{snap.SnapshotRef}, nil); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if err := os.WriteFile(path, data[:len(data)/2], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := FetchMigrationBundle(ctx, dst, path, "mig_r6", "", ""); err == nil {
		t.Errorf("a truncated bundle was accepted")
	}
	if _, err := runGit(ctx, dst, nil, "rev-parse", "--verify", snap.SnapshotRef); err == nil {
		t.Errorf("the migration ref exists on the target after a failed transfer")
	}
}

// R7: the source is a shallow clone (git clone --depth 1), usual on cloud machines.
// With the target behind the shallow tip the history is not on the source: refused
// clearly. With the target at the tip: it works and the target stays complete.
func TestReview_ShallowSource(t *testing.T) {
	ctx := context.Background()
	src0, dst := setupOriginAndClones(t)
	for i := range 3 {
		if err := os.WriteFile(filepath.Join(src0, fmt.Sprintf("f%d.txt", i)), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		rvGit(t, src0, "add", "-A")
		rvGit(t, src0, "commit", "-q", "-m", fmt.Sprintf("c%d", i))
	}
	rvGit(t, src0, "push", "-q", "origin", "HEAD:main")
	origin := rvGit(t, src0, "remote", "get-url", "origin")
	shallow := filepath.Join(t.TempDir(), "shallow")
	rvGit(t, filepath.Dir(shallow), "clone", "-q", "--depth", "1", "file://"+origin, shallow)
	if err := os.WriteFile(filepath.Join(shallow, "n.txt"), []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("target behind the shallow tip", func(t *testing.T) {
		snap, err := CreateMigrationSnapshot(ctx, shallow, "mig_r7", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = transferBundle(t, shallow, dst, "mig_r7", "", "", []string{snap.SnapshotRef})
		if !errors.Is(err, ErrShallowSource) {
			t.Errorf("want ErrShallowSource, got %v", err)
		}
		if _, refErr := runGit(ctx, dst, nil, "rev-parse", "--verify", snap.SnapshotRef); refErr == nil {
			t.Errorf("a partial history reached the target")
		}
	})
	t.Run("target has the shallow tip", func(t *testing.T) {
		rvGit(t, dst, "pull", "-q", "origin", "main")
		snap, err := CreateMigrationSnapshot(ctx, shallow, "mig_r7yes", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := transferBundle(t, shallow, dst, "mig_r7yes", "", "", []string{snap.SnapshotRef}); err != nil {
			t.Fatalf("shallow source cannot migrate: %v", err)
		}
		mgr := NewManagerWithExplicit(filepath.Join(t.TempDir(), "wt"), true)
		if _, _, _, err := RestoreMigrationWorktree(ctx, mgr, dst, "s_dst_mig_r7yes", "mig_r7yes", "main"); err != nil {
			t.Errorf("restore: %v", err)
		}
		if out, _ := runGit(ctx, dst, nil, "rev-parse", "--is-shallow-repository"); strings.TrimSpace(out) == "true" {
			t.Errorf("the target repository became shallow")
		}
	})
}

// R8: every checkpoint travels, since the kernel copies every Checkpoint record.
func TestReview_OlderCheckpointsDoNotTravel(t *testing.T) {
	ctx := context.Background()
	src, dst := setupOriginAndClones(t)
	for i := 1; i <= 30; i++ {
		if err := os.WriteFile(filepath.Join(src, "turn.txt"), fmt.Appendf(nil, "turn %d\n", i), 0o644); err != nil {
			t.Fatal(err)
		}
		tree, _, err := NewManager(t.TempDir()).SnapshotWorkingTree(ctx, src)
		if err != nil {
			t.Fatal(err)
		}
		pinCheckpoint(ctx, src, "s_src", uint32(i), tree)
	}
	snap, err := CreateMigrationSnapshot(ctx, src, "mig_r8", "s_src", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.CheckpointRefs) < 30 {
		t.Fatalf("%d of 30 checkpoint trees stay behind while their records are copied", 30-len(snap.CheckpointRefs))
	}
	if _, err := transferBundle(t, src, dst, "mig_r8", "s_src", "s_dst", append([]string{snap.SnapshotRef}, snap.CheckpointRefs...)); err != nil {
		t.Fatal(err)
	}
	out := rvGit(t, dst, "for-each-ref", "--format=%(refname)", "refs/hermesh/checkpoints/s_dst/")
	if got := len(strings.Fields(out)); got != 30 {
		t.Errorf("target has %d checkpoint refs for the new session, want 30", got)
	}
}

// V1: skipping a large file that is untracked (the usual case), and a whole untracked folder.
func TestReview2_SkipUntrackedFileAndFolder(t *testing.T) {
	ctx := context.Background()
	src, _ := setupOriginAndClones(t)
	rvRandFile(t, filepath.Join(src, "huge.bin"), 64<<10)
	rvRandFile(t, filepath.Join(src, "out/build.bin"), 64<<10)
	if err := os.WriteFile(filepath.Join(src, "keep.txt"), []byte("k\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := CreateMigrationSnapshot(ctx, src, "mig_v1", "", []string{"huge.bin", "out"})
	if err != nil {
		t.Fatalf("snapshot with untracked paths skipped fails: %v", err)
	}
	files := rvGit(t, src, "ls-tree", "-r", "--name-only", snap.WorktreeTreeOID)
	if strings.Contains(files, "huge.bin") || strings.Contains(files, "out/") || !strings.Contains(files, "keep.txt") {
		t.Errorf("skipped paths are in the snapshot, or kept ones are missing: %q", files)
	}
}

// V2: the session's branch merged the latest main. The target is up to date with main and
// lacks only the session's own two small commits.
func TestReview2_BranchThatMergedMainSendsMainAgain(t *testing.T) {
	ctx := context.Background()
	src, dst := setupOriginAndClones(t)
	origin := rvGit(t, src, "remote", "get-url", "origin")
	rvGit(t, src, "checkout", "-q", "-b", "feature")
	if err := os.WriteFile(filepath.Join(src, "feature.txt"), []byte("f1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rvGit(t, src, "add", "-A")
	rvGit(t, src, "-c", "user.name=x", "-c", "user.email=x@example.com", "commit", "-q", "-m", "feature work")

	other := filepath.Join(t.TempDir(), "other")
	rvGit(t, t.TempDir(), "clone", "-q", origin, other)
	rvRandFile(t, filepath.Join(other, "assets.bin"), 4<<20)
	rvGit(t, other, "add", "-A")
	rvGit(t, other, "-c", "user.name=x", "-c", "user.email=x@example.com", "commit", "-q", "-m", "main moves on")
	rvGit(t, other, "push", "-q", "origin", "HEAD")
	mainBranch := rvGit(t, other, "branch", "--show-current")
	rvGit(t, dst, "pull", "-q", "origin", mainBranch)
	rvGit(t, src, "fetch", "-q", "origin")

	rvGit(t, src, "-c", "user.name=x", "-c", "user.email=x@example.com", "merge", "-q", "--no-edit", "origin/"+mainBranch)
	if err := os.WriteFile(filepath.Join(src, "wip.txt"), []byte("24 bytes of real change\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cands := MigrationBaseCandidates(ctx, src)
	haves := HaveCommits(ctx, dst, cands)
	snap, err := CreateMigrationSnapshot(ctx, src, "mig_v2", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	n, _, err := CreateMigrationBundle(ctx, src, filepath.Join(t.TempDir(), "b.bundle"), []string{snap.SnapshotRef}, haves)
	if err != nil {
		t.Fatal(err)
	}
	if n > 1<<20 {
		t.Errorf("bundle is %d bytes although target has main's tip (haves=%d of %d)", n, len(haves), len(cands))
	}
}

// R4-4: the session's branch merged main, and the target last fetched one small commit
// earlier (so it already has main's 4 MiB commit, just not main's newest tip).
func TestReview4_MergedMainNewerThanTheTargetHas(t *testing.T) {
	ctx := context.Background()
	src, dst := setupOriginAndClones(t)
	origin := rvGit(t, src, "remote", "get-url", "origin")
	commit := func(dir, msg string) {
		rvGit(t, dir, "add", "-A")
		rvGit(t, dir, "-c", "user.name=x", "-c", "user.email=x@example.com", "commit", "-q", "-m", msg)
	}
	rvGit(t, src, "checkout", "-q", "-b", "feature")
	_ = os.WriteFile(filepath.Join(src, "feature.txt"), []byte("f1\n"), 0o644)
	commit(src, "feature work")

	other := filepath.Join(t.TempDir(), "other")
	rvGit(t, t.TempDir(), "clone", "-q", origin, other)
	rvRandFile(t, filepath.Join(other, "assets.bin"), 4<<20)
	commit(other, "main: 4 MiB of assets")
	rvGit(t, other, "push", "-q", "origin", "HEAD")
	mainBranch := rvGit(t, other, "branch", "--show-current")
	rvGit(t, dst, "pull", "-q", "origin", mainBranch)
	_ = os.WriteFile(filepath.Join(other, "typo.txt"), []byte("one more small commit\n"), 0o644)
	commit(other, "main: a typo fix")
	rvGit(t, other, "push", "-q", "origin", "HEAD")

	rvGit(t, src, "fetch", "-q", "origin")
	rvGit(t, src, "-c", "user.name=x", "-c", "user.email=x@example.com", "merge", "-q", "--no-edit", "origin/"+mainBranch)
	_ = os.WriteFile(filepath.Join(src, "wip.txt"), []byte("24 bytes of real change\n"), 0o644)

	cands := MigrationBaseCandidates(ctx, src)
	haves := HaveCommits(ctx, dst, cands)
	snap, err := CreateMigrationSnapshot(ctx, src, "mig_r4", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	n, _, err := CreateMigrationBundle(ctx, src, filepath.Join(t.TempDir(), "b.bundle"), []string{snap.SnapshotRef}, haves)
	if err != nil {
		t.Fatal(err)
	}
	if n > 1<<20 {
		t.Errorf("bundle is %d bytes although target has the 4 MiB commit (haves=%d of %d)", n, len(haves), len(cands))
	}
}

// R6-1: what the checkpoints add is measured against the snapshot, not by packing the
// snapshot again for each of them. Twelve turns regenerated a 120 KiB image; 24 MiB are
// uncommitted.
func TestReview6_CheckpointBudgetCostFollowsTheCheckpoints(t *testing.T) {
	ctx := context.Background()
	src, _ := setupOriginAndClones(t)
	m := NewManager(t.TempDir())
	for i := 1; i <= 12; i++ {
		rvRandFile(t, filepath.Join(src, "chart.png"), 120<<10)
		tree, _, err := m.SnapshotWorkingTree(ctx, src)
		if err != nil {
			t.Fatal(err)
		}
		pinCheckpoint(ctx, src, "s_src", uint32(i), tree)
	}
	rvRandFile(t, filepath.Join(src, "dataset.bin"), 24<<20)
	snap, err := CreateMigrationSnapshot(ctx, src, "mig_r6", "s_src", nil)
	if err != nil {
		t.Fatal(err)
	}
	haves := []string{rvGit(t, src, "rev-parse", "HEAD")}
	start := time.Now()
	if _, _, err := CreateMigrationBundle(ctx, src, filepath.Join(t.TempDir(), "snap.bundle"), []string{snap.SnapshotRef}, haves); err != nil {
		t.Fatal(err)
	}
	oneBundle := time.Since(start)

	start = time.Now()
	kept := FilterMigrationCheckpoints(ctx, src, snap.SnapshotRef, snap.CheckpointRefs, haves, nil, 512<<10, 768<<10)
	took := time.Since(start)
	// Turn 12's image is the snapshot's own; each older turn adds its 120 KiB one, and six of those fit in 768 KiB.
	var got []int
	for _, ref := range kept {
		got = append(got, checkpointOrdinal(ref))
	}
	if fmt.Sprint(got) != "[6 7 8 9 10 11 12]" {
		t.Errorf("kept the checkpoints of turns %v, want the newest that fit: [6 7 8 9 10 11 12]", got)
	}
	if took > 3*oneBundle+3*time.Second {
		t.Errorf("measuring 12 checkpoints took %s, while bundling the whole snapshot once takes %s: the snapshot is packed again for each checkpoint", took.Round(10*time.Millisecond), oneBundle.Round(10*time.Millisecond))
	}

	// All of them fit a budget of 4 MiB, and what they add to the bundle is what was measured.
	all := FilterMigrationCheckpoints(ctx, src, snap.SnapshotRef, snap.CheckpointRefs, haves, nil, 512<<10, 4<<20)
	if len(all) != 12 {
		t.Errorf("%d of 12 checkpoints kept under a 4 MiB budget", len(all))
	}
	snapBytes, _, _ := CreateMigrationBundle(ctx, src, filepath.Join(t.TempDir(), "a.bundle"), []string{snap.SnapshotRef}, haves)
	allBytes, _, err := CreateMigrationBundle(ctx, src, filepath.Join(t.TempDir(), "b.bundle"), append([]string{snap.SnapshotRef}, all...), haves)
	if err != nil {
		t.Fatal(err)
	}
	if extra := allBytes - snapBytes; extra < 11*120<<10 || extra > 4<<20 {
		t.Errorf("the 12 checkpoints add %d KiB to the bundle, want the 11 older images (1320 KiB) and under the budget", extra>>10)
	}
}
