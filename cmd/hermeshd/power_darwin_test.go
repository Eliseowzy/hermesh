//go:build darwin

package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestPowerGuardLeaseAndCleanStop(t *testing.T) {
	tmp, err := os.MkdirTemp("/tmp", "hmpwr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(tmp) })

	sockPath := filepath.Join(tmp, "power.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var active atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			active.Add(1)
			go func(conn net.Conn) {
				defer active.Add(-1)
				defer conn.Close()
				_, _ = io.Copy(io.Discard, conn)
			}(c)
		}
	}()

	prefsDir := filepath.Join(tmp, "desktop")
	if err := os.MkdirAll(prefsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	prefsFile := filepath.Join(prefsDir, "preferences.json")
	writePref := func(on bool) {
		val := "false"
		if on {
			val = "true"
		}
		if err := os.WriteFile(prefsFile, []byte(`{"keepAwakeLidClosed":`+val+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("HERMESH_POWER_SOCKET", sockPath)
	writePref(false)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stop := startPowerGuard(ctx, tmp, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer stop()

	time.Sleep(250 * time.Millisecond)
	if got := active.Load(); got != 0 {
		t.Fatalf("expected 0 active leases while off, got %d", got)
	}

	// Enabling keepAwakeLidClosed opens a lease connection.
	writePref(true)
	deadline := time.Now().Add(3 * time.Second)
	for active.Load() != 1 && time.Now().Before(deadline) {
		time.Sleep(30 * time.Millisecond)
	}
	if got := active.Load(); got != 1 {
		t.Fatalf("expected 1 active lease once enabled, got %d", got)
	}

	// Turning keepAwakeLidClosed off closes the lease immediately.
	writePref(false)
	deadline = time.Now().Add(3 * time.Second)
	for active.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(30 * time.Millisecond)
	}
	if got := active.Load(); got != 0 {
		t.Fatalf("expected 0 active leases after turning off, got %d", got)
	}

	// Re-enabling and then stopping hermeshd closes the lease and reaps caffeinate.
	writePref(true)
	deadline = time.Now().Add(3 * time.Second)
	for active.Load() != 1 && time.Now().Before(deadline) {
		time.Sleep(30 * time.Millisecond)
	}
	if got := active.Load(); got != 1 {
		t.Fatalf("expected 1 active lease after re-enable, got %d", got)
	}

	stop()
	deadline = time.Now().Add(2 * time.Second)
	for active.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := active.Load(); got != 0 {
		t.Fatalf("expected lease closed after stop(), got %d", got)
	}
}
