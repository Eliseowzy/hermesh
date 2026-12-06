package update

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestManagerSelfUpdateWhenIdleAndPromoteImmediate(t *testing.T) {
	r := newRelease(t)
	r.publish("0.2.0")
	dir := programsAt(t, "0.1.0")
	executable = func() (string, error) { return filepath.Join(dir, Programs[0]), nil }
	t.Cleanup(func() { executable = os.Executable })
	setVar(t, &testInterval, "15ms")
	data := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	var restarted atomic.Int32
	var busy atomic.Int32
	busy.Store(1)

	mgr := NewManager(ManagerOptions{
		DataDir:         data,
		Current:         "0.1.0",
		Logger:          log,
		ForceSupervised: true,
		Restart:         func() { restarted.Add(1) },
	})
	mgr.Bind(func() int { return int(busy.Load()) }, nil, func() {}, nil)

	if !mgr.Status().Supported {
		t.Fatal("expected modeSelf manager to report Supported=true")
	}

	// Trigger whenIdle while busy=1: must wait without installing yet.
	if err := mgr.Trigger(context.Background(), true); err != nil {
		t.Fatalf("Trigger whenIdle: %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	if got := mgr.Status().Phase; got != "waiting" {
		t.Fatalf("expected phase=waiting while busy, got %q", got)
	}
	if restarted.Load() != 0 {
		t.Fatal("restarted while busy before promotion")
	}

	// Promoting to immediate (whenIdle=false) installs and restarts even while busy=1.
	if err := mgr.Trigger(context.Background(), false); err != nil {
		t.Fatalf("Trigger immediate promotion: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for restarted.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if restarted.Load() != 1 {
		t.Fatalf("expected 1 restart after immediate promotion, got %d (status=%+v)", restarted.Load(), mgr.Status())
	}
	b, _ := os.ReadFile(filepath.Join(dir, Programs[0]))
	if !strings.Contains(string(b), "0.2.0") {
		t.Fatalf("binary not updated to 0.2.0: %q", string(b))
	}

	// Old process version does not claim the notice prematurely; restarted 0.2.0 claims once.
	if _, ok := mgr.ClaimNotice("0.1.0"); ok {
		t.Fatal("0.1.0 should not claim 0.2.0 notice")
	}
	nextMgr := NewManager(ManagerOptions{
		DataDir:         data,
		Current:         "0.2.0",
		Logger:          log,
		ForceSupervised: true,
		Restart:         func() {},
	})
	to, ok := nextMgr.ClaimNotice("0.2.0")
	if !ok || to != "0.2.0" {
		t.Fatalf("ClaimNotice(0.2.0) = (%q, %v), want (0.2.0, true)", to, ok)
	}
	if _, ok := nextMgr.ClaimNotice("0.2.0"); ok {
		t.Fatal("second ClaimNotice should be false")
	}
}

func TestManagerAppModeAndReportLocal(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS .app bundle layout test")
	}
	r := newRelease(t)
	r.publish("0.3.0")
	appsDir := t.TempDir()
	binPath := filepath.Join(appsDir, "Hermesh.app", "Contents", "Helpers", "hermeshd")
	if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	executable = func() (string, error) { return binPath, nil }
	t.Cleanup(func() { executable = os.Executable })
	setVar(t, &testInterval, "20ms")

	var launched atomic.Value
	var failedMsg atomic.Value
	data := t.TempDir()
	mgr := NewManager(ManagerOptions{
		DataDir: data,
		Current: "0.2.0",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		LaunchApp: func(appPath string) error {
			launched.Store(appPath)
			return nil
		},
	})
	mgr.Bind(func() int { return 0 }, nil, func() {}, func(msg string) { failedMsg.Store(msg) })

	if !mgr.Status().Supported {
		t.Fatal("expected macOS Hermesh.app in writable folder to report Supported=true")
	}
	if err := mgr.Trigger(context.Background(), false); err != nil {
		t.Fatalf("Trigger app update: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for launched.Load() == nil && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	wantApp, _ := filepath.EvalSymlinks(filepath.Join(appsDir, "Hermesh.app"))
	if got, _ := launched.Load().(string); got != wantApp {
		t.Fatalf("launched app = %q, want %q", got, wantApp)
	}
	st := mgr.Status()
	if st.Phase != "updating" || st.RequestId == "" || !st.Immediate || st.AvailableVersion != "0.3.0" {
		t.Fatalf("unexpected app update status: %+v", st)
	}

	// Simulate desktop updater reporting failure for the active request.
	mgr.ReportLocal("0.3.0", st.RequestId, "failed", "read-only volume")
	if got := mgr.Status(); got.Phase != "failed" || got.Error != "read-only volume" {
		t.Fatalf("after ReportLocal failed: %+v", got)
	}
	if got, _ := failedMsg.Load().(string); got != "read-only volume" {
		t.Fatalf("onFailed = %q, want read-only volume", got)
	}
	if _, ok := mgr.ClaimNotice("0.3.0"); ok {
		t.Fatal("failed app update must clear pending notice")
	}
}
