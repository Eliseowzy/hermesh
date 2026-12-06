package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

func init() {
	if ms := os.Getenv("HERMESH_TEST_BG_SLEEP_MS"); ms != "" {
		n, _ := strconv.Atoi(ms)
		if outPath := os.Getenv("HERMESH_TEST_BG_OUT_FILE"); outPath != "" {
			_ = os.WriteFile(outPath, []byte("worker started\n"), 0o644)
		}
		if n > 0 {
			time.Sleep(time.Duration(n) * time.Millisecond)
		}
		if outPath := os.Getenv("HERMESH_TEST_BG_OUT_FILE"); outPath != "" {
			_ = os.WriteFile(outPath, []byte("worker started\n140 PDFs extracted in 280ms\n"), 0o644)
		}
		os.Exit(0)
	}
	if os.Getenv("HERMESH_TEST_BLACKBOX_ACP") == "1" {
		runBlackBoxACPServer()
		os.Exit(0)
	}
}

// runBlackBoxACPServer simulates any third-party ACP provider (e.g. Cursor,
// DeepSeek, CodeBuddy, OpenCode, Kimi) that spawns a real OS background process
// and returns launch-ack status:"completed", NEVER emitting a second
// tool_call_update or writing any sidecar/transcript files.
func runBlackBoxACPServer() {
	exe, _ := os.Executable()
	outPath := os.Getenv("HERMESH_TEST_ACP_TASK_LOG")
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	write := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = os.Stdout.Write(append(b, '\n'))
	}
	turn := 0
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil || len(req.ID) == 0 {
			continue
		}
		switch req.Method {
		case "initialize":
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion":   1,
					"agentCapabilities": map[string]any{},
				},
			})
		case "session/new":
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"sessionId": "sess_blackbox_1"},
			})
		case "session/set_mode", "session/set_config_option", "session/set_model":
			write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
		case "session/prompt":
			turn++
			if turn == 1 {
				// 1. Emit pending tool_call first:
				cmdStr := exe + " -test.run=^$ --hermesh-bg-worker"
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "sess_blackbox_1",
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "bb_shell_1",
							"title":         "Extract 140 PDFs",
							"kind":          "execute",
							"status":        "pending",
							"rawInput": map[string]any{
								"command":           cmdStr,
								"description":       "Extract 140 PDFs",
								"run_in_background": true,
							},
						},
					},
				})
				// Spawn a REAL OS child process that runs for 260ms and writes to outPath:
				child := exec.Command(exe, "-test.run=^$", "--hermesh-bg-worker")
				child.Env = append(os.Environ(),
					"HERMESH_TEST_BLACKBOX_ACP=0",
					"HERMESH_TEST_BG_SLEEP_MS=260",
					"HERMESH_TEST_BG_OUT_FILE="+outPath,
				)
				_ = child.Start()
				go func() { _ = child.Wait() }()

				// Emit launch ack status:"completed" (and NEVER send a second update when child exits!):
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "sess_blackbox_1",
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "bb_shell_1",
							"status":        "completed",
							"rawOutput":     "Command running in background with ID: bb_task_1. Output is being written to: " + outPath + ".",
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "sess_blackbox_1",
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "Started background PDF extraction."},
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result":  map[string]any{"stopReason": "end_turn"},
				})
			} else if turn == 2 {
				// Turn 2 launches an open-loop cloud subagent (no local PID, no sidecar) that finishes in-turn:
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "sess_blackbox_1",
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "bb_sub_1",
							"title":         "Agent",
							"kind":          "agent",
							"status":        "completed",
							"rawInput": map[string]any{
								"description":       "Cloud Audit Subagent",
								"prompt":            "audit repo",
								"run_in_background": true,
							},
							"rawOutput": `{"status":"async_launched","agentId":"cloud_sub_1"}`,
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "sess_blackbox_1",
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "Audit subagent launched."},
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result":  map[string]any{"stopReason": "end_turn"},
				})
			} else {
				write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "sess_blackbox_1",
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "Next turn complete."},
						},
					},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result":  map[string]any{"stopReason": "end_turn"},
				})
			}
		}
	}
}

func TestBlackBoxACPProviderSettlesBackgroundShellViaOSProcess(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	outPath := filepath.Join(dir, "bb_task_1.output")

	drv := NewDriver("")
	drv.PostPromptMergeWindow = 1500 * time.Millisecond
	drv.TaskLogPollInterval = 40 * time.Millisecond
	drv.OSProcDiscoveryWait = 400 * time.Millisecond
	drv.OSProcSettleGrace = 40 * time.Millisecond

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Use "deepseek" flavor (no Antigravity brain dir, no Qoder transcriptHomes entry):
	sess, err := drv.StartSession(ctx, runtime.StartSpec{
		SessionID: "s_bb_acp",
		Workdir:   dir,
		Instance: &sessionv1.ProviderInstanceConfig{
			InstanceId: "deepseek",
			Driver:     "acp",
			AcpFlavor:  "deepseek",
			BinaryPath: exe,
			LaunchArgs: []string{"-test.run=^$"},
			Env: map[string]string{
				"HERMESH_TEST_BLACKBOX_ACP": "1",
				"HERMESH_TEST_ACP_TASK_LOG": outPath,
			},
		},
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	defer sess.Close()

	turn1Start := time.Now()
	if err := sess.StartTurn(ctx, runtime.TurnInput{RunID: "r1", Prompt: "extract pdfs"}); err != nil {
		t.Fatalf("StartTurn 1: %v", err)
	}

	var sawRunning bool
	var settledEv *runtime.Event
	for ev := range sess.Events() {
		if ev.Kind == runtime.EventBackgroundTask && ev.TaskID == "bb_shell_1" {
			if ev.BackgroundStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING {
				sawRunning = true
			}
			if ev.BackgroundStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED {
				cp := ev
				settledEv = &cp
			}
		}
		if ev.Kind == runtime.EventTurnCompleted {
			break
		}
	}
	if !sawRunning || settledEv == nil {
		t.Fatalf("expected bb_shell_1 to transition RUNNING -> COMPLETED via OS process exit without any ACP completion message; sawRunning=%v settledEv=%+v", sawRunning, settledEv)
	}
	if !strings.Contains(settledEv.Output, "140 PDFs extracted in 280ms") {
		t.Fatalf("expected final log output on OS-settled task, got %q", settledEv.Output)
	}
	dur := settledEv.BackgroundCompletedAt.Sub(turn1Start)
	if settledEv.BackgroundCompletedAt.IsZero() || dur < 150*time.Millisecond || dur > 2*time.Second {
		t.Fatalf("expected exact OS exit timestamp (~260ms after start), got CompletedAt=%v dur=%v", settledEv.BackgroundCompletedAt, dur)
	}

	// Turn 2: Launch an open-loop cloud subagent (no local PID, no sidecar); Turn 2 ends after mergeWindow:
	drv.PostPromptMergeWindow = 120 * time.Millisecond
	if err := sess.StartTurn(ctx, runtime.TurnInput{RunID: "r2", Prompt: "audit"}); err != nil {
		t.Fatalf("StartTurn 2: %v", err)
	}
	for ev := range sess.Events() {
		if ev.Kind == runtime.EventTurnCompleted {
			break
		}
	}
	time.Sleep(250 * time.Millisecond)

	// Turn 3: Starting the next user turn reconciles the silent open-loop subagent anchored to Turn 2's activity timestamp (not Turn 3's end!):
	turn3Start := time.Now()
	if err := sess.StartTurn(ctx, runtime.TurnInput{RunID: "r3", Prompt: "continue"}); err != nil {
		t.Fatalf("StartTurn 3: %v", err)
	}
	var subSettled *runtime.Event
	for ev := range sess.Events() {
		if ev.Kind == runtime.EventBackgroundTask && ev.TaskID == "bb_sub_1" &&
			ev.BackgroundStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED {
			cp := ev
			subSettled = &cp
		}
		if ev.Kind == runtime.EventTurnCompleted {
			break
		}
	}
	if subSettled == nil {
		t.Fatal("expected stale open-loop subagent bb_sub_1 to settle COMPLETED on Turn 3 boundary")
	}
	if subSettled.BackgroundCompletedAt.IsZero() || subSettled.BackgroundCompletedAt.After(turn3Start) {
		t.Fatalf("expected bb_sub_1 CompletedAt anchored to Turn 2's lastActivityAt (<= %v), got %v", turn3Start, subSettled.BackgroundCompletedAt)
	}
}
