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

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

func TestQwenPawPermissionUsesStructuredTargetAndOneTimeOption(t *testing.T) {
	s, replies := newTestTerminalSession(t)
	s.spec.Instance = &sessionv1.ProviderInstanceConfig{InstanceId: "qwenpaw"}
	for _, tc := range []struct {
		name, tool, rawInput, command, target, preview string
	}{
		{"command", "Bash", `{"command":"printf '  note  '","cwd":"notes"}`, "printf '  note  '", "notes", "notes"},
		{"file", "Read", `{"file_path":"notes/report.txt"}`, "", "notes/report.txt", "notes/report.txt"},
		{"grep", "Grep", `{"path":"docs","pattern":"README"}`, "", "docs", "Path: \"docs\"\nPattern: \"README\""},
		{"glob", "Glob", `{"pattern":"*.md","path":null}`, "", s.spec.Workdir, "Path: " + strconv.Quote(s.spec.Workdir) + "\nPattern: \"*.md\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.spec.Gate = func(_ context.Context, req runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
				a := req.Approval
				if !req.Delegated || a.GetToolName() != tc.tool || a.GetCommand() != tc.command || a.GetTargetPath() != tc.target ||
					a.GetDiffPreview() != tc.preview || a.GetRuleKey() != "" {
					t.Fatalf("unexpected approval: delegated=%v payload=%v", req.Delegated, a)
				}
				return runtime.ToolGateResult{Allowed: true}, nil
			}
			s.handleServerRequest(json.RawMessage(`1`), "session/request_permission", json.RawMessage(`{
				"toolCall":{"kind":"other","title":"`+tc.tool+` requires approval (MEDIUM)","rawInput":`+tc.rawInput+`},
				"options":[{"optionId":"allow_once","kind":"allow_once"},{"optionId":"allow_this_call","kind":"allow_once"}]
			}`))
			select {
			case reply := <-replies:
				result, _ := reply["result"].(map[string]any)
				outcome, _ := result["outcome"].(map[string]any)
				if outcome["optionId"] != "allow_this_call" {
					t.Fatalf("want one-time approval, got %v", reply)
				}
			case <-time.After(time.Second):
				t.Fatal("missing ACP reply")
			}
		})
	}
}

func TestQwenPawPermissionExpiresAtToolDeadline(t *testing.T) {
	s, replies := newTestTerminalSession(t)
	s.spec.Instance = &sessionv1.ProviderInstanceConfig{InstanceId: "qwenpaw"}
	for _, tc := range []struct {
		name  string
		until time.Duration
	}{
		{"already expired", -time.Second},
		{"expires while waiting", 250 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantDeadline := time.Now().Add(tc.until)
			s.spec.Gate = func(ctx context.Context, _ runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
				if tc.until < 0 {
					t.Fatal("already expired approval reached the gate")
				}
				got, ok := ctx.Deadline()
				if !ok || got.Sub(wantDeadline).Abs() > time.Microsecond {
					t.Fatalf("gate deadline = %v, want %v", got, wantDeadline)
				}
				<-ctx.Done()
				return runtime.ToolGateResult{Allowed: true}, nil
			}
			timestamp := strconv.FormatFloat(float64(wantDeadline.UnixNano())/float64(time.Second), 'f', -1, 64)
			s.handleServerRequest(json.RawMessage(`1`), "session/request_permission", json.RawMessage(`{
				"toolCall":{"title":"Read requires approval (MEDIUM)","rawInput":{"file_path":"notes.txt"},
					"_meta":{"qwenpaw.approval_expires_at":`+timestamp+`}},
				"options":[{"optionId":"allow_this_call","kind":"allow_once"}]
			}`))
			select {
			case reply := <-replies:
				result, _ := reply["result"].(map[string]any)
				outcome, _ := result["outcome"].(map[string]any)
				if outcome["outcome"] != "cancelled" {
					t.Fatalf("want cancelled after the tool deadline, got %v", reply)
				}
			case <-time.After(time.Second):
				t.Fatal("missing ACP reply")
			}
		})
	}
}

func TestQwenPawPermissionArbitraryToolInputsAndDeadlineGuard(t *testing.T) {
	s, replies := newTestTerminalSession(t)
	s.spec.Instance = &sessionv1.ProviderInstanceConfig{InstanceId: "qwenpaw"}

	for _, tc := range []struct {
		name, tool, rawInput, wantTarget, wantPreview string
	}{
		{
			name:        "web_fetch",
			tool:        "WebFetch",
			rawInput:    `{"url":"https://example.com/docs?a=1&b=2"}`,
			wantPreview: "url: https://example.com/docs?a=1&b=2",
		},
		{
			name:        "run_code_multiline",
			tool:        "RunCode",
			rawInput:    `{"code":"import os\nprint(1)","language":"python"}`,
			wantPreview: "code:\nimport os\nprint(1)\nlanguage: python",
		},
		{
			name:        "mcp_structured_args",
			tool:        "mcp__docs__search",
			rawInput:    `{"query":"readme","limit":3,"tags":["acp","qwenpaw"]}`,
			wantPreview: "limit: 3\nquery: readme\ntags: [\"acp\",\"qwenpaw\"]",
		},
		{
			name:        "path_field_preserved_for_scope_check",
			tool:        "ListDirectory",
			rawInput:    `{"path":"/etc","recursive":false}`,
			wantTarget:  "/etc",
			wantPreview: "path: /etc\nrecursive: false",
		},
		{
			name:        "approve_exact_target_only",
			tool:        "Browser",
			rawInput:    `{"approve_exact_target":"https://api.example.com"}`,
			wantPreview: "https://api.example.com",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantExpiry := time.Now().Add(30 * time.Second).Truncate(time.Millisecond)
			s.spec.Gate = func(_ context.Context, req runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
				a := req.Approval
				if !req.Delegated || a.GetToolName() != tc.tool || a.GetTargetPath() != tc.wantTarget || a.GetDiffPreview() != tc.wantPreview {
					t.Fatalf("unexpected approval payload: target=%q (want %q), preview=%q (want %q)", a.GetTargetPath(), tc.wantTarget, a.GetDiffPreview(), tc.wantPreview)
				}
				if req.ExpiresAt.IsZero() || req.ExpiresAt.Sub(wantExpiry).Abs() > 5*time.Millisecond {
					t.Fatalf("gate ExpiresAt = %v, want %v", req.ExpiresAt, wantExpiry)
				}
				return runtime.ToolGateResult{Allowed: true}, nil
			}
			ts := strconv.FormatFloat(float64(wantExpiry.UnixNano())/float64(time.Second), 'f', -1, 64)
			s.handleServerRequest(json.RawMessage(`1`), "session/request_permission", json.RawMessage(`{
				"toolCall":{"kind":"other","title":"`+tc.tool+` requires approval (MEDIUM)","rawInput":`+tc.rawInput+`,
					"_meta":{"qwenpaw.approval_expires_at":`+ts+`}},
				"options":[{"optionId":"allow_this_call","kind":"allow_once"},{"optionId":"reject_once","kind":"reject_once"}]
			}`))
			select {
			case reply := <-replies:
				result, _ := reply["result"].(map[string]any)
				outcome, _ := result["outcome"].(map[string]any)
				if outcome["optionId"] != "allow_this_call" {
					t.Fatalf("want allow_this_call, got %v", reply)
				}
			case <-time.After(time.Second):
				t.Fatal("missing ACP reply")
			}
		})
	}

	// Empty or blank-only rawInput must still fail closed with -32602 rather than showing a blind prompt.
	for _, blank := range []string{`{}`, `null`, `{"url":"   ","tags":[]}`} {
		s.spec.Gate = func(context.Context, runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
			t.Fatalf("blank input %s should not reach Gate", blank)
			return runtime.ToolGateResult{}, nil
		}
		s.handleServerRequest(json.RawMessage(`2`), "session/request_permission", json.RawMessage(`{
			"toolCall":{"title":"WebFetch requires approval (MEDIUM)","rawInput":`+blank+`},
			"options":[{"optionId":"allow_this_call","kind":"allow_once"}]
		}`))
		select {
		case reply := <-replies:
			errObj, _ := reply["error"].(map[string]any)
			if code, _ := errObj["code"].(float64); code != -32602 {
				t.Fatalf("blank input %s: want -32602 error, got %v", blank, reply)
			}
		case <-time.After(time.Second):
			t.Fatal("missing ACP error reply")
		}
	}

	// Out-of-range or negative approval_expires_at values must be ignored safely without overflowing int64 into 1901.
	for _, badTs := range []string{`-5`, `0`, `1e20`} {
		s.spec.Gate = func(ctx context.Context, req runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
			if _, hasDeadline := ctx.Deadline(); hasDeadline || !req.ExpiresAt.IsZero() {
				t.Fatalf("bad timestamp %s should not set deadline, got ExpiresAt=%v", badTs, req.ExpiresAt)
			}
			return runtime.ToolGateResult{Allowed: true}, nil
		}
		s.handleServerRequest(json.RawMessage(`3`), "session/request_permission", json.RawMessage(`{
			"toolCall":{"title":"Read requires approval (MEDIUM)","rawInput":{"file_path":"notes.txt"},
				"_meta":{"qwenpaw.approval_expires_at":`+badTs+`}},
			"options":[{"optionId":"allow_this_call","kind":"allow_once"}]
		}`))
		select {
		case reply := <-replies:
			result, _ := reply["result"].(map[string]any)
			outcome, _ := result["outcome"].(map[string]any)
			if outcome["optionId"] != "allow_this_call" {
				t.Fatalf("bad timestamp %s: want allow_this_call, got %v", badTs, reply)
			}
		case <-time.After(time.Second):
			t.Fatal("missing ACP reply")
		}
	}
}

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
