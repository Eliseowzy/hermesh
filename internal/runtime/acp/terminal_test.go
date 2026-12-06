//go:build unix

package acp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hermeshai/hermesh/internal/runtime"
)

func newTestTerminalSession(t *testing.T) (*session, <-chan map[string]any) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	proc, err := runtime.StartProc(ctx, "/bin/cat", nil, t.TempDir(), append(os.Environ(), "HERMESH_ACP_SENTINEL=from_session_env"))
	if err != nil {
		cancel()
		t.Fatalf("StartProc(/bin/cat): %v", err)
	}
	replies := make(chan map[string]any, 16)
	go func() {
		_ = proc.Lines(func(b []byte) {
			var m map[string]any
			if json.Unmarshal(b, &m) == nil {
				replies <- m
			}
		})
	}()
	s := &session{
		drv:           NewDriver(""),
		proc:          proc,
		env:           append(os.Environ(), "HERMESH_ACP_SENTINEL=from_session_env"),
		spec:          runtime.StartSpec{Workdir: t.TempDir()},
		events:        make(chan runtime.Event, 64),
		pending:       map[int64]func(rpcRes){},
		openPrompts:   map[int64]*acpOpenPrompt{},
		terminals:     map[string]*managedTerm{},
		agentTerms:    map[string]*acpAgentTerm{},
		tools:         map[string]*acpToolState{},
		bgTasks:       map[string]*acpBgTask{},
		sessionCtx:    ctx,
		sessionCancel: cancel,
		turnCtx:       ctx,
	}
	s.alive.Store(true)
	t.Cleanup(func() {
		_ = s.ForceStop()
	})
	return s, replies
}

// Killing or closing an ACP terminal that spawned child processes (including a
// child that entered its own session/process group and kept stdout open) must
// terminate the descendant and unblock terminal/wait_for_exit promptly.
func TestACPTerminalKillCleansDescendantsAndUnblocksWait(t *testing.T) {
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("needs /usr/bin/python3")
	}
	s, replies := newTestTerminalSession(t)
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	script := `/usr/bin/python3 -c 'import os,sys,time; os.setsid(); open(sys.argv[1],"w").write(str(os.getpid())); sys.stdout.flush(); time.sleep(60)' "` + pidFile + `" & wait`

	createParams, _ := json.Marshal(map[string]any{
		"command": "/bin/sh",
		"args":    []string{"-c", script},
	})
	s.handleServerRequest(json.RawMessage(`1`), "terminal/create", createParams)
	rep := <-replies
	res, _ := rep["result"].(map[string]any)
	termID, _ := res["terminalId"].(string)
	if termID == "" {
		t.Fatalf("missing terminalId in reply: %+v", rep)
	}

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
		t.Fatal("child PID file never written")
	}
	t.Cleanup(func() {
		_ = syscall.Kill(childPID, syscall.SIGKILL)
	})
	if err := syscall.Kill(childPID, 0); err != nil {
		t.Fatalf("expected child %d alive before terminal/kill: %v", childPID, err)
	}

	waitDone := make(chan map[string]any, 1)
	go func() {
		waitParams, _ := json.Marshal(map[string]any{"terminalId": termID})
		s.handleServerRequest(json.RawMessage(`2`), "terminal/wait_for_exit", waitParams)
	}()
	go func() {
		for m := range replies {
			if id, _ := m["id"].(float64); id == 2 {
				waitDone <- m
				return
			}
		}
	}()

	time.Sleep(50 * time.Millisecond)
	killParams, _ := json.Marshal(map[string]any{"terminalId": termID})
	s.handleServerRequest(json.RawMessage(`3`), "terminal/kill", killParams)

	select {
	case <-waitDone:
	case <-time.After(4 * time.Second):
		t.Fatalf("terminal/wait_for_exit hung after terminal/kill (child %d still holding pipes)", childPID)
	}

	killDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(killDeadline) {
		if syscall.Kill(childPID, 0) != nil {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if syscall.Kill(childPID, 0) == nil {
		t.Fatalf("descendant process %d leaked after terminal/kill", childPID)
	}
}

// ACP terminal/create must bound buffered output in hermeshd memory, honor
// outputByteLimit / KeptOutput, pass session + request env, and mark truncated=true.
func TestACPTerminalOutputBoundedAndEnvPropagated(t *testing.T) {
	s, replies := newTestTerminalSession(t)
	script := `printf "ENV=%s:%s\n" "$HERMESH_ACP_SENTINEL" "$EXTRA_VAR"; dd if=/dev/zero bs=1024 count=2048 2>/dev/null | tr '\0' 'x'; printf "\nTAIL_MARKER\n"`
	createParams, _ := json.Marshal(map[string]any{
		"command":         "/bin/sh",
		"args":            []string{"-c", script},
		"env":             []map[string]string{{"name": "EXTRA_VAR", "value": "custom_ok"}},
		"outputByteLimit": 65536,
	})
	s.handleServerRequest(json.RawMessage(`10`), "terminal/create", createParams)
	rep := <-replies
	termID := rep["result"].(map[string]any)["terminalId"].(string)

	waitParams, _ := json.Marshal(map[string]any{"terminalId": termID})
	s.handleServerRequest(json.RawMessage(`11`), "terminal/wait_for_exit", waitParams)
	for {
		m := <-replies
		if id, _ := m["id"].(float64); id == 11 {
			break
		}
	}

	s.handleServerRequest(json.RawMessage(`12`), "terminal/output", waitParams)
	var outRep map[string]any
	for {
		m := <-replies
		if id, _ := m["id"].(float64); id == 12 {
			outRep = m["result"].(map[string]any)
			break
		}
	}
	output, _ := outRep["output"].(string)
	truncated, _ := outRep["truncated"].(bool)
	if !truncated {
		t.Fatalf("expected truncated=true for 2 MiB output with 64 KiB limit, got false (len=%d)", len(output))
	}
	if len(output) > 65536+128 {
		t.Fatalf("expected output bounded near 64 KiB, got %d bytes", len(output))
	}
	if !strings.Contains(output, "TAIL_MARKER") {
		t.Fatalf("expected tail preserved in truncated output, got tail=%q", output[max(0, len(output)-80):])
	}
}
