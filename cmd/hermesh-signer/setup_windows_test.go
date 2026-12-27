package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestCopySelfOverRunning: an update puts the new signer in place while
// the old one still runs from there.
func TestCopySelfOverRunning(t *testing.T) {
	dir := t.TempDir()
	to := filepath.Join(dir, "hermesh-signer.exe")
	ping, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "PING.EXE"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, ping, 0o755); err != nil {
		t.Fatal(err)
	}
	old := exec.Command(to, "-n", "30", "127.0.0.1")
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { old.Process.Kill(); old.Wait() }()

	for range 2 { // and again, with the first one's leftover still held
		if err := copySelf(to); err != nil {
			t.Fatal(err)
		}
	}
	self, _ := os.Executable()
	want, _ := os.ReadFile(self)
	if got, _ := os.ReadFile(to); !bytes.Equal(got, want) {
		t.Fatal("the new signer is not in place")
	}
	if left, _ := filepath.Glob(to + ".old-*"); len(left) != 1 {
		t.Fatalf("left aside: %v (want only the running one's)", left)
	}
}

// TestTerminateSigners: setup stops both the current and a renamed-aside
// signer of this user's in dir, leaving another user's or another folder's.
func TestTerminateSigners(t *testing.T) {
	ping, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "PING.EXE"))
	if err != nil {
		t.Fatal(err)
	}
	startFake := func(dir string) (*exec.Cmd, string) {
		to := filepath.Join(dir, "hermesh-signer.exe")
		if err := os.WriteFile(to, ping, 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(to, "-n", "30", "127.0.0.1")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		})
		return cmd, to
	}

	dir := t.TempDir()
	asideProc, to := startFake(dir)
	if err := copySelf(to); err != nil { // moves running asideProc to hermesh-signer.exe.old-*
		t.Fatal(err)
	}
	curProc, _ := startFake(dir)

	otherDir := t.TempDir()
	otherProc, _ := startFake(otherDir)

	sid, err := userSID()
	if err != nil {
		t.Fatal(err)
	}

	// Another user's SID matches nothing of ours.
	terminateSigners(dir, "S-1-5-21-0-0-0-99999")

	// Our SID terminates both processes in dir and waits for them to exit.
	terminateSigners(dir, sid)

	waitDone := func(name string, cmd *exec.Cmd) {
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s was not terminated synchronously", name)
		}
	}
	waitDone("renamed-aside signer", asideProc)
	waitDone("current signer", curProc)

	// Other directory's process is untouched.
	otherDone := make(chan error, 1)
	go func() { otherDone <- otherProc.Wait() }()
	select {
	case <-otherDone:
		t.Fatal("process outside dir should not have been terminated")
	case <-time.After(150 * time.Millisecond):
	}
}

// TestTakeMutex: a starting signer waits for an ending instance to release
// the single-instance mutex, and leaves when another stays running.
func TestTakeMutex(t *testing.T) {
	name := fmt.Sprintf(`Local\Hermesh Signer Test %d %d`, os.Getpid(), time.Now().UnixNano())
	rel1, taken, err := takeMutex(name, time.Second)
	if err != nil || !taken {
		t.Fatalf("first takeMutex: taken=%v err=%v", taken, err)
	}

	// Another healthy signer stays running: duplicate gives up after wait.
	if _, taken2, err := takeMutex(name, 150*time.Millisecond); err != nil || taken2 {
		t.Fatalf("duplicate while held: taken=%v err=%v", taken2, err)
	}

	// Old signer exits shortly after new one starts: new one takes over.
	go func() {
		time.Sleep(200 * time.Millisecond)
		rel1()
	}()
	rel2, taken3, err := takeMutex(name, 2*time.Second)
	if err != nil || !taken3 {
		t.Fatalf("handoff after old signer exits: taken=%v err=%v", taken3, err)
	}
	defer rel2()
}
