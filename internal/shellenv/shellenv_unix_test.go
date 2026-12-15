//go:build unix

package shellenv

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A daemon's child gets what the login shell exports and the daemon's
// environment lacks, the daemon's own winning, a value with a newline
// whole, and the shell's own variables not at all.
func TestEnvironLoginShell(t *testing.T) {
	home := t.TempDir()
	profile := "export HERMESH_T_LOGIN=from-profile\nexport HERMESH_T_BOTH=from-profile\nexport HERMESH_T_LINES='a\nb'\necho noise\n"
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte(profile), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ENV", "")
	t.Setenv("HERMESH_T_BOTH", "from-daemon")
	reset := func() {
		mu.Lock()
		path, login, problem = "", nil, ""
		mu.Unlock()
	}
	reset()
	t.Cleanup(reset)

	env := Environ()
	for _, want := range []string{"HERMESH_T_LOGIN=from-profile", "HERMESH_T_BOTH=from-daemon", "HERMESH_T_LINES=a\nb"} {
		if !slices.Contains(env, want) {
			t.Errorf("no %q in %q", want, env)
		}
	}
	paths := 0
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if slices.Contains([]string{"PWD", "SHLVL", "_"}, name) && os.Getenv(name) == "" {
			t.Errorf("the shell's own %q", kv)
		}
		if name == "PATH" {
			paths++
		}
	}
	if paths != 1 {
		t.Errorf("%d PATH variables", paths)
	}
}

func TestResetPicksUpUpdatedShellProfile(t *testing.T) {
	home := t.TempDir()
	profilePath := filepath.Join(home, ".profile")
	if err := os.WriteFile(profilePath, []byte("export HERMESH_T_API_KEY=initial\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ENV", "")
	Reset()
	t.Cleanup(Reset)

	if !slices.Contains(Environ(), "HERMESH_T_API_KEY=initial") {
		t.Fatalf("missing initial key in %q", Environ())
	}
	if err := os.WriteFile(profilePath, []byte("export HERMESH_T_API_KEY=updated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(Environ(), "HERMESH_T_API_KEY=updated") {
		t.Fatal("cached environment changed before Reset")
	}
	Reset()
	if !slices.Contains(Environ(), "HERMESH_T_API_KEY=updated") {
		t.Fatalf("Reset did not reload .profile: %q", Environ())
	}
}

// loginShell makes /bin/sh with this profile the login shell, not read yet.
func loginShell(t *testing.T, profile string) {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte(profile), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ENV", "")
	Reset()
	t.Cleanup(Reset)
}

// A program the profile leaves running holds the shell's output open: what
// the shell said is used all the same, without waiting for that program.
func TestProfileLeavesAProgramRunning(t *testing.T) {
	loginShell(t, "export HERMESH_T_LEFT=read\nsleep 20 &\n")
	began := time.Now()
	env := Environ()
	if took := time.Since(began); took > 8*time.Second {
		t.Fatalf("waited %s for the program the profile left running", took)
	}
	if why := LastProblem(); why != "" || !slices.Contains(env, "HERMESH_T_LEFT=read") {
		t.Fatalf("problem %q in %q", why, env)
	}
}

// A profile that never ends is given up on, the program it waits for too,
// and meanwhile what starts no shell answers at once.
func TestProfileNeverEnds(t *testing.T) {
	was := timeout
	timeout = 2 * time.Second
	t.Cleanup(func() { timeout = was })
	pid := filepath.Join(t.TempDir(), "pid")
	loginShell(t, "sh -c 'echo $$ >"+pid+"; exec sleep 20'\n")
	began := time.Now()
	read := make(chan struct{})
	go func() { Path(); close(read) }()
	for {
		if b, _ := os.ReadFile(pid); len(b) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	asked := time.Now()
	LastProblem()
	CachedGetenv("HERMESH_T_LEFT")
	if _, ready := Cached(); ready {
		t.Error("the environment is said to be read while the shell still runs")
	}
	if took := time.Since(asked); took > time.Second {
		t.Errorf("what starts no shell waited %s for one", took)
	}
	<-read
	if took := time.Since(began); took > 8*time.Second {
		t.Fatalf("waited %s for a profile that never ends", took)
	}
	if why := LastProblem(); !strings.Contains(why, "did not finish within 2 s") {
		t.Fatalf("problem %q", why)
	}
	if _, ready := Cached(); !ready {
		t.Error("a failed read stands for retryAfter")
	}
	b, _ := os.ReadFile(pid)
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(3 * time.Second); syscall.Kill(n, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the program the profile waited for still runs")
		}
	}
}
