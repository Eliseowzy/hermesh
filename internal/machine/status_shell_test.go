//go:build unix

package machine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hermeshai/hermesh/internal/shellenv"
)

// The status, which every screen waits for before it shows anything, doesn't
// wait for the login shell; the proxy the shell sets shows once it was read.
func TestStatusDoesNotWaitForTheLoginShell(t *testing.T) {
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY", "https_proxy", "http_proxy", "all_proxy"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte("sleep 3\nexport HTTPS_PROXY=http://shell.test:8080\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ENV", "")
	shellenv.Reset()
	t.Cleanup(shellenv.Reset)

	told := make(chan struct{}, 16)
	n, err := Open(Config{DataDir: t.TempDir(), Discoverers: map[string]AgentDiscoverer{}, OnStateChanged: func() {
		select {
		case told <- struct{}{}:
		default:
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	for len(told) > 0 {
		<-told
	}

	began := time.Now()
	n.Status()
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("the status waited %s for the login shell", took)
	}
	select {
	case <-told:
	case <-time.After(15 * time.Second):
		t.Fatal("the screens were not told that the shell was read")
	}
	if got := n.Status().NetworkProxy.GetDetectedSystemUrl(); got != "http://shell.test:8080" {
		t.Fatalf("detected proxy %q", got)
	}
}
