package acp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

func TestQoderACPBackgroundTasksAndTranscriptCompletion(t *testing.T) {
	t.Run("qoder_launch_ack_with_terminal_exit_settles_from_transcript_timestamp", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		cfgDir := filepath.Join(t.TempDir(), ".qoder-cn")
		projDir := filepath.Join(cfgDir, "projects", "-Users-demo-scratch")
		tasksDir := filepath.Join(projDir, "sess-qoder-1", "tasks")
		if err := os.MkdirAll(tasksDir, 0o755); err != nil {
			t.Fatal(err)
		}
		outFile := filepath.Join(tasksDir, "b55j0302m.output")
		if err := os.WriteFile(outFile, []byte("extracting pages...\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		transcriptFile := filepath.Join(projDir, "sess-qoder-1.jsonl")

		drv := NewDriver("")
		drv.TaskLogPollInterval = 15 * time.Millisecond
		s := &session{
			drv:       drv,
			bin:       "/usr/local/bin/qodercli",
			args:      []string{"--acp", "--config-dir", cfgDir},
			sessionID: "sess-qoder-1",
			spec: runtime.StartSpec{
				Instance: &sessionv1.ProviderInstanceConfig{
					InstanceId: "qoder-cn",
					AcpFlavor:  "qoder-cn",
				},
			},
			events:        make(chan runtime.Event, 64),
			tools:         map[string]*acpToolState{},
			bgTasks:       map[string]*acpBgTask{},
			terminals:     map[string]*managedTerm{},
			agentTerms:    map[string]*acpAgentTerm{},
			sessionCtx:    ctx,
			sessionCancel: cancel,
			turnCtx:       ctx,
			inPrompt:      true,
			turnSeq:       1,
		}
		s.alive.Store(true)
		s.initTranscriptSession(false)

		sendUpdate := func(u map[string]any) {
			t.Helper()
			raw, err := json.Marshal(map[string]any{"update": u})
			if err != nil {
				t.Fatal(err)
			}
			s.handleSessionUpdate(raw)
		}

		// Qoder's exact 3-frame Bash(run_in_background:true) launch sequence:
		// 1. tool_call (pending)
		sendUpdate(map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "toolu_pdf",
			"title":         "继续抽取140份已归档PDF的限定首页正文",
			"kind":          "execute",
			"status":        "pending",
			"rawInput": map[string]any{
				"command":           "python3 extract_pdfs.py",
				"description":       "继续抽取140份已归档PDF的限定首页正文",
				"run_in_background": true,
			},
		})
		// 2. tool_call_update carrying launch ack via _meta.terminal_output (with trailing periods)
		sendUpdate(map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "toolu_pdf",
			"status":        "in_progress",
			"_meta": map[string]any{
				"terminal_output": map[string]any{
					"terminal_id": "toolu_pdf",
					"data":        "Command running in background with ID: b55j0302m. Output is being written to: " + outFile + ". You will be notified when it completes.",
				},
			},
		})
		// 3. tool_call_update carrying status:"completed" + _meta.terminal_exit:{exit_code:0} on launch ack!
		sendUpdate(map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "toolu_pdf",
			"status":        "completed",
			"_meta": map[string]any{
				"terminal_exit": map[string]any{
					"terminal_id": "toolu_pdf",
					"exit_code":   0,
				},
			},
		})

		s.mu.Lock()
		bg := s.bgTasks["toolu_pdf"]
		if bg == nil || !bg.running {
			s.mu.Unlock()
			t.Fatalf("expected toolu_pdf to remain RUNNING after Qoder launch ack with _meta.terminal_exit, got %+v", bg)
		}
		if bg.agentID != "b55j0302m" {
			s.mu.Unlock()
			t.Fatalf("expected stripped task ID 'b55j0302m', got %q", bg.agentID)
		}
		if bg.logPath != outFile {
			s.mu.Unlock()
			t.Fatalf("expected logPath %q, got %q", outFile, bg.logPath)
		}
		s.mu.Unlock()

		// Background shell finishes in 3.15s and Qoder writes <task-notification> to <sid>.jsonl
		// without sending a second ACP tool_call_update!
		if err := os.WriteFile(outFile, []byte("extracting pages...\nextracted 140 PDFs in 3.15s\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		wantCompletedAt := time.Date(2026, 12, 6, 9, 0, 3, 150_000_000, time.UTC)
		notifLine, _ := json.Marshal(map[string]any{
			"type":      "attachment",
			"timestamp": wantCompletedAt.Format(time.RFC3339Nano),
			"attachment": map[string]any{
				"type": "task_notification",
				"prompt": "<task-notification>\n" +
					"<task-id>b55j0302m</task-id>\n" +
					"<tool-use-id>toolu_pdf</tool-use-id>\n" +
					"<output-file>" + outFile + "</output-file>\n" +
					"<status>completed</status>\n" +
					"<summary>Background command \"继续抽取140份已归档PDF的限定首页正文\" completed (exit code 0)</summary>\n" +
					"</task-notification>",
			},
		})
		if err := os.WriteFile(transcriptFile, append(notifLine, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}

		evs, hasAwaited := s.promoteOpenBackgroundWork()
		if hasAwaited {
			t.Fatalf("expected hasAwaited=false once transcript settled toolu_pdf, got evs=%+v", evs)
		}

		close(s.events)
		var all []runtime.Event
		for ev := range s.events {
			all = append(all, ev)
		}
		all = append(all, evs...)

		var finalBg *runtime.Event
		for i := range all {
			ev := all[i]
			if ev.Kind == runtime.EventBackgroundTask && ev.TaskID == "toolu_pdf" &&
				ev.BackgroundStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED {
				cp := ev
				finalBg = &cp
			}
		}
		if finalBg == nil {
			t.Fatalf("expected COMPLETED EventBackgroundTask for toolu_pdf, got %+v", all)
		}
		if !finalBg.HasExitCode || finalBg.ExitCode != 0 {
			t.Fatalf("expected exitCode=0, got %+v", *finalBg)
		}
		if !strings.Contains(finalBg.Output, "extracted 140 PDFs in 3.15s") {
			t.Fatalf("expected final .output tail in COMPLETED event, got %q", finalBg.Output)
		}
		if !finalBg.BackgroundCompletedAt.Equal(wantCompletedAt) {
			t.Fatalf("expected BackgroundCompletedAt=%v, got %v", wantCompletedAt, finalBg.BackgroundCompletedAt)
		}
	})

	t.Run("monitor_progress_vs_terminal_and_control_tools", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		cfgDir := filepath.Join(t.TempDir(), ".qoder")
		projDir := filepath.Join(cfgDir, "projects", "demo")
		if err := os.MkdirAll(projDir, 0o755); err != nil {
			t.Fatal(err)
		}
		transcriptFile := filepath.Join(projDir, "sess-qoder-2.jsonl")

		drv := NewDriver("")
		drv.TaskLogPollInterval = time.Hour
		s := &session{
			drv:       drv,
			bin:       "/usr/local/bin/qoder",
			args:      []string{"--acp", "--config-dir", cfgDir},
			sessionID: "sess-qoder-2",
			spec: runtime.StartSpec{
				Instance: &sessionv1.ProviderInstanceConfig{
					InstanceId: "qoder",
					AcpFlavor:  "qoder",
				},
			},
			events:        make(chan runtime.Event, 128),
			tools:         map[string]*acpToolState{},
			bgTasks:       map[string]*acpBgTask{},
			terminals:     map[string]*managedTerm{},
			agentTerms:    map[string]*acpAgentTerm{},
			sessionCtx:    ctx,
			sessionCancel: cancel,
			turnCtx:       ctx,
			inPrompt:      true,
			turnSeq:       1,
		}
		s.alive.Store(true)
		s.initTranscriptSession(false)

		sendUpdate := func(u map[string]any) {
			t.Helper()
			raw, err := json.Marshal(map[string]any{"update": u})
			if err != nil {
				t.Fatal(err)
			}
			s.handleSessionUpdate(raw)
		}

		// 1. Monitor progress (<event> without <status>) keeps task RUNNING, then <status>failed</status> settles FAILED (exit 2):
		sendUpdate(map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "toolu_mon",
			"title":         "Monitor",
			"kind":          "execute",
			"status":        "completed",
			"rawInput": map[string]any{
				"command":     "tail -f server.log",
				"description": "Watch server errors",
			},
			"rawOutput": "Command running in background with ID: mon_1",
		})
		appendTranscript := func(obj map[string]any) {
			t.Helper()
			b, _ := json.Marshal(obj)
			f, err := os.OpenFile(transcriptFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = f.Write(append(b, '\n'))
			_ = f.Close()
		}
		appendTranscript(map[string]any{
			"type":      "queue-operation",
			"operation": "enqueue",
			"timestamp": "2026-12-06T10:00:05Z",
			"content":   "<task-notification>\n<task-id>mon_1</task-id>\n<tool-use-id>toolu_mon</tool-use-id>\n<event>WARN connection spike</event>\n</task-notification>",
		})
		s.mu.Lock()
		progEvs := s.syncTranscriptCompletionsLocked()
		stillRunning := s.bgTasks["toolu_mon"] != nil && s.bgTasks["toolu_mon"].running
		s.mu.Unlock()
		if !stillRunning || len(progEvs) != 1 || progEvs[0].BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING {
			t.Fatalf("expected Monitor <event> without <status> to remain RUNNING, got stillRunning=%v evs=%+v", stillRunning, progEvs)
		}

		appendTranscript(map[string]any{
			"type":      "user",
			"timestamp": "2026-12-06T10:00:09Z",
			"message": map[string]any{
				"role":    "user",
				"content": "<task-notification>\n<task-id>mon_1</task-id>\n<tool-use-id>toolu_mon</tool-use-id>\n<status>failed</status>\n<summary>Monitor exited (exit code 2)</summary>\n</task-notification>",
			},
		})
		s.mu.Lock()
		termEvs := s.syncTranscriptCompletionsLocked()
		s.mu.Unlock()
		if len(termEvs) == 0 || termEvs[0].BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED || termEvs[0].ExitCode != 2 {
			t.Fatalf("expected Monitor to settle FAILED with exitCode=2, got %+v", termEvs)
		}

		// 2. Auto-backgrounded timeout Bash reconciled via TaskOutput, and second Bash stopped via TaskStop (no action field):
		sendUpdate(map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "toolu_auto_bg",
			"title":         "Bash",
			"kind":          "execute",
			"status":        "completed",
			"rawInput":      map[string]any{"command": "pytest", "description": "Guarded regression"},
			"rawOutput":     "Command exceeded its timeout and was moved to background (ID: b_auto_1).",
		})
		sendUpdate(map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "toolu_to_stop",
			"title":         "Bash",
			"kind":          "execute",
			"status":        "completed",
			"rawInput":      map[string]any{"command": "sleep 300", "run_in_background": true},
			"rawOutput":     "Command running in background with ID: b_stop_2.",
		})

		// Poll b_auto_1 via TaskOutput:
		sendUpdate(map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "toolu_poll_1",
			"title":         "TaskOutput",
			"kind":          "other",
			"status":        "completed",
			"rawInput":      map[string]any{"task_id": "b_auto_1", "block": true},
			"rawOutput":     "<retrieval_status>success</retrieval_status>\n<task>\n<task_id>b_auto_1</task_id>\n<status>completed</status>\n<output>264 passed in 20s</output>\n</task>",
		})
		// Stop b_stop_2 via TaskStop (without an 'action' field):
		sendUpdate(map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "toolu_taskstop_1",
			"title":         "TaskStop",
			"kind":          "other",
			"status":        "completed",
			"rawInput":      map[string]any{"task_id": "b_stop_2"},
			"rawOutput":     "Successfully stopped task: b_stop_2",
		})

		// 3. Promoted non-asyncLaunch agentTerms with toolID settles on out-of-turn terminal_update:
		sendUpdate(map[string]any{
			"sessionUpdate": "terminal_update",
			"terminalId":    "term_prom_1",
			"toolCallId":    "call_prom_1",
			"title":         "Long build",
			"command":       "make all",
			"output":        "building...\n",
			"status":        "running",
		})
		_, _ = s.promoteOpenBackgroundWork()
		zero := int32(0)
		rawTermDone, _ := json.Marshal(map[string]any{
			"update": map[string]any{
				"sessionUpdate": "terminal_update",
				"terminalId":    "term_prom_1",
				"toolCallId":    "call_prom_1",
				"output":        "building...\ndone\n",
				"status":        "completed",
				"exitCode":      zero,
			},
		})
		s.handleSessionUpdate(rawTermDone)

		s.mu.Lock()
		if s.bgTasks["toolu_auto_bg"] == nil || s.bgTasks["toolu_auto_bg"].running {
			t.Fatalf("expected b_auto_1 settled by TaskOutput, got %+v", s.bgTasks["toolu_auto_bg"])
		}
		if s.bgTasks["toolu_to_stop"] == nil || s.bgTasks["toolu_to_stop"].running {
			t.Fatalf("expected b_stop_2 settled by TaskStop, got %+v", s.bgTasks["toolu_to_stop"])
		}
		if s.bgTasks["toolu_poll_1"] != nil || s.bgTasks["toolu_taskstop_1"] != nil {
			t.Fatalf("TaskOutput/TaskStop must never register as background tasks: %+v", s.bgTasks)
		}
		if s.bgTasks["call_prom_1"] == nil || s.bgTasks["call_prom_1"].running {
			t.Fatalf("expected promoted terminal call_prom_1 to settle on terminal_update(completed), got %+v", s.bgTasks["call_prom_1"])
		}
		s.mu.Unlock()
	})
}
