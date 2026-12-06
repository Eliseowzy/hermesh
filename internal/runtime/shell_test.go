//go:build unix

package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRunShellStreamingCancelKillsDetachedDescendants(t *testing.T) {
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("needs /usr/bin/python3")
	}
	pidFile := filepath.Join(t.TempDir(), "detached.pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmd := `/usr/bin/python3 -c 'import os,sys,time; os.setsid(); open(sys.argv[1],"w").write(str(os.getpid())); sys.stdout.flush(); time.sleep(60)' "` + pidFile + `" & wait`
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = RunShellStreaming(ctx, cmd, t.TempDir(), os.Environ(), nil)
	}()

	var childPID int
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(pidFile); err == nil && strings.TrimSpace(string(b)) != "" {
			childPID, _ = strconv.Atoi(strings.TrimSpace(string(b)))
			if childPID > 1 {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if childPID <= 1 {
		t.Fatal("detached child PID never written")
	}
	t.Cleanup(func() {
		_ = syscall.Kill(childPID, syscall.SIGKILL)
	})

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("RunShellStreaming hung after ctx cancel (child %d holding pipe)", childPID)
	}

	killDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(killDeadline) {
		if syscall.Kill(childPID, 0) != nil {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("detached descendant %d leaked after RunShellStreaming cancel", childPID)
}

func TestCappedBufferPreservesHeadAndTailWithinLimit(t *testing.T) {
	b := NewCappedBuffer(1024)
	_, _ = b.Write([]byte("HEAD_MARKER\n"))
	for i := 0; i < 64; i++ {
		_, _ = b.Write([]byte(strings.Repeat("a", 128)))
	}
	_, _ = b.Write([]byte("\nTAIL_MARKER\n"))

	if !b.Truncated() {
		t.Fatal("expected Truncated()=true")
	}
	s := b.String()
	if len(s) > 1024+64 {
		t.Fatalf("expected bounded length <= 1088, got %d", len(s))
	}
	if !strings.HasPrefix(s, "HEAD_MARKER\n") || !strings.HasSuffix(s, "\nTAIL_MARKER\n") || !strings.Contains(s, "bytes left out") {
		t.Fatalf("unexpected formatted output: %q", s)
	}
	if tail := b.TailString(32); !strings.HasSuffix(tail, "\nTAIL_MARKER\n") {
		t.Fatalf("unexpected TailString: %q", tail)
	}
}
