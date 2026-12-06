package vcs

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeRemoteURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://github.com/hermeshai/hermesh.git", "github.com/hermeshai/hermesh"},
		{"https://GitHub.com/hermeshai/hermesh/", "github.com/hermeshai/hermesh"},
		{"https://token@github.com/hermeshai/hermesh.git", "github.com/hermeshai/hermesh"},
		{"git@github.com:hermeshai/hermesh.git", "github.com/hermeshai/hermesh"},
		{"ssh://git@github.com:22/hermeshai/hermesh.git", "github.com/hermeshai/hermesh"},
		{"git@gitlab.internal.corp:team/sub/service.git", "gitlab.internal.corp/team/sub/service"},
		{"https://gitlab.internal.corp/team/sub/service", "gitlab.internal.corp/team/sub/service"},
		{"file:///tmp/local.git", ""},
		{"/tmp/local.git", ""},
		{`C:\Users\dev\repo`, ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := NormalizeRemoteURL(tc.in); got != tc.want {
			t.Errorf("NormalizeRemoteURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestProbeRepoFingerprint(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	run := func(args ...string) {
		t.Helper()
		if _, err := runGit(ctx, dir, nil, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	run("init", "-q")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "README.md")
	run("commit", "-m", "initial")
	run("remote", "add", "origin", "git@github.com:HermeshAI/hermesh.git")

	fp := ProbeRepoFingerprint(ctx, dir)
	if fp.CanonicalRemote != "github.com/HermeshAI/hermesh" {
		t.Fatalf("CanonicalRemote = %q, want github.com/HermeshAI/hermesh", fp.CanonicalRemote)
	}
	if !isOID(fp.RootCommit) {
		t.Fatalf("RootCommit = %q, want valid git OID", fp.RootCommit)
	}
}
