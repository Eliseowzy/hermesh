//go:build linux

package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestWrapCgroupFallbacks(t *testing.T) {
	// Missing binary must stay unwrapped so StartProc fails synchronously.
	bin, args, cg := wrapCgroup("/nonexistent-hermesh-binary-12345", []string{"-v"}, "", os.Environ())
	if bin != "/nonexistent-hermesh-binary-12345" || len(args) != 1 || args[0] != "-v" || cg != nil {
		t.Fatalf("missing binary was wrapped: bin=%q args=%v cg=%v", bin, args, cg)
	}

	// Stripped env without XDG_RUNTIME_DIR must stay unwrapped.
	bin, args, cg = wrapCgroup("/bin/sh", []string{"-c", "true"}, "", []string{"PATH=/usr/bin:/bin"})
	if bin != "/bin/sh" || len(args) != 2 || cg != nil {
		t.Fatalf("env without XDG_RUNTIME_DIR was wrapped: bin=%q args=%v cg=%v", bin, args, cg)
	}
}

func TestParseMemoryEventsAndScopeCleanup(t *testing.T) {
	if got := parseMemoryEventsOOMKill([]byte("low 0\nhigh 4\nmax 2\noom 0\noom_kill 0\n")); got != 0 {
		t.Fatalf("expected 0 oom_kill, got %d", got)
	}
	if got := parseMemoryEventsOOMKill([]byte("low 0\nhigh 4\nmax 2\noom 1\noom_kill 3\n")); got != 3 {
		t.Fatalf("expected 3 oom_kill, got %d", got)
	}

	fakeRoot := t.TempDir()
	unit := "hermesh-proc-test-99.scope"
	scopeDir := filepath.Join(fakeRoot, "user.slice", "user-1000.slice", "user@1000.service", agentSliceName, unit)
	if err := os.MkdirAll(scopeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scopeDir, "memory.events"), []byte("oom 1\noom_kill 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sc := &cgroupScope{unit: unit, root: fakeRoot, dir: scopeDir}
	if !sc.oomKilled(0, nil, false) {
		t.Fatal("expected oomKilled=true from memory.events")
	}
	sc.cleanup(0, []string{"PATH="})
	killBytes, err := os.ReadFile(filepath.Join(scopeDir, "cgroup.kill"))
	if err != nil || string(killBytes) != "1" {
		t.Fatalf("expected cgroup.kill=1 written to scope dir, got %q (err=%v)", killBytes, err)
	}
}

func TestStartProcCgroupGuardrailE2E(t *testing.T) {
	if detectCgroupScope() == "" {
		t.Skip("systemd user scope with cgroup v2 memory controller not available")
	}
	script := `
cg=$(cut -d: -f3 /proc/self/cgroup)
echo "CGROUP=$cg"
echo "HIGH=$(cat /sys/fs/cgroup$cg/memory.high)"
echo "MAX=$(cat /sys/fs/cgroup$cg/memory.max)"
`
	p, err := StartProc(context.Background(), "/bin/sh", []string{"-c", script}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatalf("StartProc: %v", err)
	}
	var cgroupPath, highStr, maxStr string
	if err := p.Lines(func(b []byte) {
		line := string(b)
		if v, ok := strings.CutPrefix(line, "CGROUP="); ok {
			cgroupPath = v
		} else if v, ok := strings.CutPrefix(line, "HIGH="); ok {
			highStr = v
		} else if v, ok := strings.CutPrefix(line, "MAX="); ok {
			maxStr = v
		}
	}); err != nil {
		t.Fatalf("Lines: %v", err)
	}
	<-p.Done()
	if err := p.Err(); err != nil {
		t.Fatalf("Wait: %v (stderr=%q)", err, p.StderrTail())
	}
	if !strings.Contains(cgroupPath, agentSliceName) || !strings.Contains(cgroupPath, "/hermesh-proc-") || !strings.HasSuffix(cgroupPath, ".scope") {
		t.Fatalf("expected process inside %s/hermesh-proc-*.scope, got %q", agentSliceName, cgroupPath)
	}
	high, err := strconv.ParseUint(strings.TrimSpace(highStr), 10, 64)
	if err != nil || high == 0 {
		t.Fatalf("invalid memory.high=%q: %v", highStr, err)
	}
	maxVal, err := strconv.ParseUint(strings.TrimSpace(maxStr), 10, 64)
	if err != nil || maxVal == 0 {
		t.Fatalf("invalid memory.max=%q: %v", maxStr, err)
	}
	if high >= maxVal {
		t.Fatalf("expected memory.high (%d) < memory.max (%d)", high, maxVal)
	}

	// Verify relative executable resolution also works.
	dir := t.TempDir()
	rel := filepath.Join(dir, "check.sh")
	if err := os.WriteFile(rel, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p2, err := StartProc(context.Background(), "./check.sh", nil, dir, os.Environ())
	if err != nil {
		t.Fatalf("StartProc relative: %v", err)
	}
	var got string
	_ = p2.Lines(func(b []byte) { got = string(b) })
	<-p2.Done()
	if err := p2.Err(); err != nil || got != "ok" {
		t.Fatalf("relative exec failed: got=%q err=%v stderr=%q", got, err, p2.StderrTail())
	}
}
