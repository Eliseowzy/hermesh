package machine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
)

func TestListFolders(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	write := func(rel, content string) {
		p := filepath.Join(home, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A repository on feat/x with a branch in a folder and one packed.
	write("code/app/.git/HEAD", "ref: refs/heads/feat/x\n")
	write("code/app/.git/refs/heads/main", "0\n")
	write("code/app/.git/refs/heads/feat/x", "0\n")
	write("code/app/.git/packed-refs", "# pack-refs with: peeled\n0 refs/heads/old\n0 refs/tags/v1\n0 refs/remotes/origin/main\n")
	// Its default branch as origin says, and a branch another worktree has (a session's).
	write("code/app/.git/refs/remotes/origin/HEAD", "ref: refs/remotes/origin/main\n")
	write("code/app/.git/worktrees/th_1/HEAD", "ref: refs/heads/old\n")
	write("code/app/.git/worktrees/th_2/HEAD", "0123456789012345678901234567890123456789\n")
	write("code/app/main.go", "package main\n")
	write("code/Notes/a.md", "")
	write("code/.cache/x", "")
	write("code/readme.txt", "")
	os.Symlink(filepath.Join(home, "code", "Notes"), filepath.Join(home, "code", "linked"))
	os.Symlink(filepath.Join(home, "code", "readme.txt"), filepath.Join(home, "code", "file-link"))
	write("Documents/thesis/.git/HEAD", "ref: refs/heads/main\n")

	res, err := ListFolders("~/code", false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Path != "~/code" || res.Repo || res.Files != 2 {
		t.Fatalf("path %q repo %v files %d", res.Path, res.Repo, res.Files)
	}
	var names []string
	for _, f := range res.Folders {
		names = append(names, f.Name)
	}
	if !slices.Equal(names, []string{"app", "linked", "Notes"}) {
		t.Fatalf("folders %v: hidden ones left out, a link to a folder kept, case aside", names)
	}
	if app := res.Folders[0]; app.Path != "~/code/app" || !app.Repo || app.Branch != "feat/x" {
		t.Fatalf("app %+v", app)
	}
	if res.Folders[2].Repo {
		t.Fatal("Notes is no repository")
	}

	withHidden, err := ListFolders("~/code", true)
	if err != nil || len(withHidden.Folders) != 4 || withHidden.Folders[0].Name != ".cache" {
		t.Fatalf("hidden: %v %v", withHidden, err)
	}

	// Inside the repository: its branches, local ones only.
	repo, err := ListFolders(filepath.Join(home, "code", "app"), false)
	if err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(filepath.Join(home, "code", "app"))
	if repo.Path != "~/code/app" || repo.FullPath != real || !repo.Repo || repo.Branch != "feat/x" || !slices.Equal(repo.Branches, []string{"feat/x", "main", "old"}) || repo.Files != 1 {
		t.Fatalf("repo %+v", repo)
	}
	// Which is the default, and which another worktree has checked out (a detached one has none).
	if repo.DefaultBranch != "main" || !slices.Equal(repo.WorktreeBranches, []string{"old"}) {
		t.Fatalf("default %q, in worktrees %v", repo.DefaultBranch, repo.WorktreeBranches)
	}
	// Without origin/HEAD: main or master, when there is one.
	if got := repoDefaultBranch(t.TempDir(), []string{"dev", "master"}); got != "master" {
		t.Fatalf("default without origin: %q", got)
	}
	if got := repoDefaultBranch(t.TempDir(), []string{"dev"}); got != "" {
		t.Fatalf("no default: %q", got)
	}

	top, err := ListFolders("", false)
	if err != nil || top.Path != "~" {
		t.Fatalf("home: %v %v", top, err)
	}
	for _, f := range top.Folders {
		if f.Name == "Documents" {
			// Not looked into on a Mac, where that asks the person.
			if mac := runtime.GOOS == "darwin"; f.Protected != mac || f.Repo {
				t.Fatalf("Documents %+v", f)
			}
		}
	}

	if _, err := ListFolders("~/nowhere", false); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing folder: %v", err)
	}
	if _, err := ListFolders("code", false); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("relative path: %v", err)
	}
	if root, err := ListFolders("/", false); runtime.GOOS != "windows" && (err != nil || root.Path != "/") {
		t.Fatalf("root folder: %+v %v", root, err)
	}
}

func TestFindReposIncludesProjectVolumes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	vol := filepath.Join(t.TempDir(), "vol3", "Projects")
	os.MkdirAll(vol, 0o755)
	ctx := context.Background()

	homeRepo, err := CreateFolder(ctx, &identityv1.CreateFolder{Parent: "~", Name: "home-repo", GitInit: true})
	if err != nil {
		t.Fatal(err)
	}
	firstVolRepo, err := CreateFolder(ctx, &identityv1.CreateFolder{Parent: vol, Name: "strm-a", GitInit: true})
	if err != nil {
		t.Fatal(err)
	}
	siblingVolRepo, err := CreateFolder(ctx, &identityv1.CreateFolder{Parent: vol, Name: "strm-b", GitInit: true})
	if err != nil {
		t.Fatal(err)
	}
	// Link inside home to strm-b so FindRepos sees it from both roots and deduplicates by inode.
	_ = os.Symlink(siblingVolRepo, filepath.Join(home, "strm-b-link"))

	n, err := Open(Config{DataDir: t.TempDir(), Discoverers: map[string]AgentDiscoverer{}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if err := addProject(n, &identityv1.AddProject{ProjectId: "strm-a", Path: firstVolRepo}); err != nil {
		t.Fatal(err)
	}

	var paths []string
	for _, r := range n.FindRepos(ctx) {
		paths = append(paths, r.Path)
	}
	if !slices.Contains(paths, homeRepo) || !slices.Contains(paths, firstVolRepo) {
		t.Fatalf("repos found: %v (want %q and %q)", paths, homeRepo, firstVolRepo)
	}
	if !slices.Contains(paths, siblingVolRepo) && !slices.Contains(paths, "~/strm-b-link") {
		t.Fatalf("sibling repo on volume missing: %v", paths)
	}
	countB := 0
	for _, p := range paths {
		if p == siblingVolRepo || p == "~/strm-b-link" {
			countB++
		}
	}
	if countB != 1 {
		t.Fatalf("duplicate entries for linked volume repo: %v", paths)
	}
}

func TestListFoldersSkipsHermeshAndKeepsMainAndCurrent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	write := func(rel, content string) {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Case 1: >branchLimit hermesh/* session branches alphabetically before main must not push main out.
	write("repo1/.git/HEAD", "ref: refs/heads/ci/fast-pr-checks\n")
	write("repo1/.git/refs/heads/ci/fast-pr-checks", "0\n")
	write("repo1/.git/refs/heads/main", "0\n")
	var packed strings.Builder
	for i := range branchLimit + 20 {
		name := fmt.Sprintf("hermesh/s_%04d", i)
		if i%2 == 0 {
			write("repo1/.git/refs/heads/"+name, "0\n")
		} else {
			fmt.Fprintf(&packed, "0 refs/heads/%s\n", name)
		}
	}
	write("repo1/.git/packed-refs", packed.String())
	write("repo1/.git/worktrees/s_0000/HEAD", "ref: refs/heads/hermesh/s_0000\n")
	write("repo1/.git/worktrees/other/HEAD", "ref: refs/heads/fix/other\n")

	r1, err := ListFolders(filepath.Join(home, "repo1"), false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r1.Branches, []string{"ci/fast-pr-checks", "main"}) {
		t.Fatalf("repo1 branches = %v, want [ci/fast-pr-checks main]", r1.Branches)
	}
	if r1.DefaultBranch != "main" {
		t.Fatalf("repo1 default = %q, want main", r1.DefaultBranch)
	}
	if !slices.Equal(r1.WorktreeBranches, []string{"fix/other"}) {
		t.Fatalf("repo1 worktree branches = %v, want [fix/other]", r1.WorktreeBranches)
	}

	// Case 2: >branchLimit user branches before main & z-current; cap at branchLimit while preserving both.
	write("repo2/.git/HEAD", "ref: refs/heads/z-current\n")
	write("repo2/.git/refs/heads/main", "0\n")
	write("repo2/.git/refs/heads/z-current", "0\n")
	for i := range branchLimit + 15 {
		write(fmt.Sprintf("repo2/.git/refs/heads/a-%04d", i), "0\n")
	}

	r2, err := ListFolders(filepath.Join(home, "repo2"), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(r2.Branches) != branchLimit {
		t.Fatalf("repo2 branch count = %d, want %d", len(r2.Branches), branchLimit)
	}
	if r2.DefaultBranch != "main" {
		t.Fatalf("repo2 default = %q, want main", r2.DefaultBranch)
	}
	if !slices.Contains(r2.Branches, "main") || !slices.Contains(r2.Branches, "z-current") {
		t.Fatalf("repo2 branches missing main or z-current: tail=%v", r2.Branches[len(r2.Branches)-5:])
	}
	if !slices.IsSorted(r2.Branches) {
		t.Fatalf("repo2 branches not sorted")
	}
}

func TestListFoldersDirtyState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	ctx := context.Background()

	if _, err := CreateFolder(ctx, &identityv1.CreateFolder{Parent: "~", Name: "repo", GitInit: true}); err != nil {
		t.Fatal(err)
	}
	repoDir := filepath.Join(home, "repo")
	tracked := filepath.Join(repoDir, "main.go")
	if err := os.WriteFile(tracked, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, repoDir, "add", "main.go"); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, repoDir, "-c", "user.name=T", "-c", "user.email=t@h.local", "commit", "-q", "-m", "add main.go"); err != nil {
		t.Fatal(err)
	}

	// Clean repository: not dirty.
	res, err := ListFolders(repoDir, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Dirty {
		t.Fatalf("clean repo reported dirty")
	}

	// Untracked file alone does not block git switch, so Dirty stays false.
	untracked := filepath.Join(repoDir, "notes.tmp")
	if err := os.WriteFile(untracked, []byte("scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res, err = ListFolders(repoDir, false); err != nil || res.Dirty {
		t.Fatalf("untracked-only repo: dirty=%v err=%v", res.GetDirty(), err)
	}

	// Modified tracked file marks repository dirty.
	if err := os.WriteFile(tracked, []byte("package main // edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res, err = ListFolders(repoDir, false); err != nil || !res.Dirty {
		t.Fatalf("modified tracked file: dirty=%v err=%v", res.GetDirty(), err)
	}

	// Restoring tracked file clears dirty; staging a file marks dirty again.
	if _, err := git(ctx, repoDir, "checkout", "--", "main.go"); err != nil {
		t.Fatal(err)
	}
	if res, err = ListFolders(repoDir, false); err != nil || res.Dirty {
		t.Fatalf("restored repo: dirty=%v err=%v", res.GetDirty(), err)
	}
	if _, err := git(ctx, repoDir, "add", "notes.tmp"); err != nil {
		t.Fatal(err)
	}
	if res, err = ListFolders(repoDir, false); err != nil || !res.Dirty {
		t.Fatalf("staged addition: dirty=%v err=%v", res.GetDirty(), err)
	}
}
