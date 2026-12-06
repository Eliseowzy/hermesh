package claude

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

func TestClaudeBackgroundTaskWireReconciliation(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("fake claude uses a POSIX shell script")
	}
	dir := t.TempDir()
	outFile := filepath.Join(dir, "b_xml_1.output")
	if err := os.WriteFile(outFile, []byte("264 specs green in 20s\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linesFile := filepath.Join(dir, "wire.jsonl")

	wantXMLTime := time.Date(2026, 12, 6, 10, 0, 20, 0, time.UTC)
	wantPatchEndMs := int64(1796551234000)

	wireRecords := []map[string]any{
		{"type": "user", "isReplay": true, "uuid": "u_1", "message": map[string]any{"role": "user", "content": "run"}},
		// 1. Monitor + async Bash + out-of-order Bash + ScheduleWakeup:
		{
			"type": "assistant",
			"message": map[string]any{"content": []any{
				map[string]any{"type": "tool_use", "id": "tu_mon", "name": "Monitor", "input": map[string]any{"command": "tail -f app.log", "description": "Monitor logs"}},
				map[string]any{"type": "tool_use", "id": "tu_xml", "name": "Bash", "input": map[string]any{"command": "pytest", "description": "Run 264 specs", "run_in_background": true}},
				map[string]any{"type": "tool_use", "id": "tu_auto", "name": "Bash", "input": map[string]any{"command": "make check", "description": "Timeout check"}},
				map[string]any{"type": "tool_use", "id": "tu_ooo", "name": "Bash", "input": map[string]any{"command": "echo fast", "description": "Fast bg", "run_in_background": true}},
				map[string]any{"type": "tool_use", "id": "tu_sched", "name": "ScheduleWakeup", "input": map[string]any{"delaySeconds": 30, "reason": "Health poll"}},
			}},
		},
		// Out-of-order: system/task_started + system/task_notification BEFORE tool_result for tu_ooo!
		{"type": "system", "subtype": "task_started", "task_id": "b_ooo_1", "tool_use_id": "tu_ooo", "task_type": "local_bash", "description": "Fast bg"},
		{"type": "system", "subtype": "task_notification", "task_id": "b_ooo_1", "tool_use_id": "tu_ooo", "status": "completed", "summary": "fast done"},
		// Launch acks (including auto-backgrounded timeout ack on tu_auto, and late ack on tu_ooo):
		{
			"type": "user",
			"message": map[string]any{"content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "tu_mon", "content": "Command running in background with ID: m_mon_1."},
				map[string]any{"type": "tool_result", "tool_use_id": "tu_xml", "content": "Command running in background with ID: b_xml_1. Output is being written to: " + outFile + "."},
				map[string]any{"type": "tool_result", "tool_use_id": "tu_auto", "content": "Command exceeded its timeout and was moved to background (ID: b_auto_1)."},
				map[string]any{"type": "tool_result", "tool_use_id": "tu_ooo", "content": "Command running in background with ID: b_ooo_1."},
				map[string]any{"type": "tool_result", "tool_use_id": "tu_sched", "content": "Scheduled"},
			}},
		},
		// Monitor <task-notification> with <event> and NO <status>: must stay RUNNING!
		{
			"type":      "user",
			"timestamp": "2026-12-06T10:00:05Z",
			"message": map[string]any{
				"role":    "user",
				"content": "<task-notification>\n<task-id>m_mon_1</task-id>\n<tool-use-id>tu_mon</tool-use-id>\n<event>worker ready</event>\n</task-notification>",
			},
		},
		// String-content user <task-notification> settling b_xml_1 with exact timestamp and output file:
		{
			"type":      "user",
			"timestamp": wantXMLTime.Format(time.RFC3339Nano),
			"message": map[string]any{
				"role": "user",
				"content": "<task-notification>\n" +
					"<task-id>b_xml_1</task-id>\n" +
					"<tool-use-id>tu_xml</tool-use-id>\n" +
					"<output-file>" + outFile + "</output-file>\n" +
					"<status>completed</status>\n" +
					"<summary>Background command completed (exit code 0)</summary>\n" +
					"</task-notification>",
			},
		},
		// system/task_updated settling b_auto_1 as killed -> STOPPED with end_time:
		{
			"type":    "system",
			"subtype": "task_updated",
			"task_id": "b_auto_1",
			"patch": map[string]any{
				"status":   "killed",
				"end_time": wantPatchEndMs,
			},
		},
		// Stop m_mon_1 via TaskStop and stop active schedule via ScheduleWakeup(stop: true):
		{
			"type": "assistant",
			"message": map[string]any{"content": []any{
				map[string]any{"type": "tool_use", "id": "tu_tstop", "name": "TaskStop", "input": map[string]any{"task_id": "m_mon_1"}},
				map[string]any{"type": "tool_use", "id": "tu_sched_stop", "name": "ScheduleWakeup", "input": map[string]any{"stop": true}},
			}},
		},
		{
			"type": "user",
			"message": map[string]any{"content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "tu_tstop", "content": "Successfully stopped task: m_mon_1"},
				map[string]any{"type": "tool_result", "tool_use_id": "tu_sched_stop", "content": "Stopped wakeup"},
			}},
		},
		// background_tasks_changed task that vanishes before turn result without task_notification:
		{
			"type":    "system",
			"subtype": "background_tasks_changed",
			"tasks": []any{
				map[string]any{"task_id": "b_vanish_1", "task_type": "local_bash", "description": "Quick check"},
			},
		},
		{
			"type":    "system",
			"subtype": "background_tasks_changed",
			"tasks":   []any{},
		},
		{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": "All done."}}}},
		{"type": "result", "subtype": "success", "timestamp": "2026-12-06T10:00:25Z", "usage": map[string]any{"input_tokens": 20, "output_tokens": 10}},
	}

	var buf strings.Builder
	for _, r := range wireRecords {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	if err := os.WriteFile(linesFile, []byte(buf.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	bin := filepath.Join(dir, "fake-claude-bg.sh")
	script := "#!/bin/sh\n" +
		"echo '{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"claude_bg_sess\",\"model\":\"claude-sonnet-4-6\"}'\n" +
		"while IFS= read -r line; do\n" +
		"  case \"$line\" in\n" +
		"    *'\"subtype\":\"initialize\"'*)\n" +
		"      echo '{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"hermesh-init\",\"response\":{}}}'\n" +
		"      ;;\n" +
		"    *'\"type\":\"user\"'*)\n" +
		"      cat \"" + linesFile + "\"\n" +
		"      ;;\n" +
		"  esac\n" +
		"done\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	drv := &Driver{Binary: bin}
	sess, err := drv.StartSession(ctx, runtime.StartSpec{
		SessionID: "s_claude_bg",
		Workdir:   dir,
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	defer sess.Close()

	if err := sess.StartTurn(ctx, runtime.TurnInput{RunID: "r1", Prompt: "run"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}

	var bgEvents []runtime.Event
	lastByID := map[string]runtime.Event{}
	sawMonitorProgress := false
	for ev := range sess.Events() {
		if ev.Kind == runtime.EventBackgroundTask {
			bgEvents = append(bgEvents, ev)
			lastByID[ev.TaskID] = ev
			if ev.TaskID == "m_mon_1" && ev.BackgroundStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING && ev.Text == "worker ready" {
				sawMonitorProgress = true
			}
		}
		if ev.Kind == runtime.EventTurnCompleted {
			break
		}
	}

	if !sawMonitorProgress {
		t.Fatalf("expected Monitor <event> progress while RUNNING, got %+v", bgEvents)
	}
	if ev := lastByID["b_xml_1"]; ev.BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED ||
		!strings.Contains(ev.Output, "264 specs green in 20s") || !ev.BackgroundCompletedAt.Equal(wantXMLTime) {
		t.Fatalf("unexpected b_xml_1 final event: %+v", ev)
	}
	if ev := lastByID["b_auto_1"]; ev.BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED ||
		ev.ExitCode != 130 || !ev.BackgroundCompletedAt.Equal(time.UnixMilli(wantPatchEndMs)) {
		t.Fatalf("expected b_auto_1 STOPPED via task_updated(killed) with end_time, got %+v", ev)
	}
	if ev := lastByID["b_ooo_1"]; ev.BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED {
		t.Fatalf("expected out-of-order b_ooo_1 to stay COMPLETED without zombie resurrection, got %+v", ev)
	}
	if _, zombie := lastByID["claude-bg-tu_ooo"]; zombie {
		t.Fatalf("out-of-order tool_result must not synthesize claude-bg-tu_ooo zombie: %+v", lastByID)
	}
	if ev := lastByID["m_mon_1"]; ev.BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED {
		t.Fatalf("expected m_mon_1 STOPPED via TaskStop, got %+v", ev)
	}
	if ev := lastByID["claude-schedule-tu_sched"]; ev.BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED {
		t.Fatalf("expected schedule STOPPED via ScheduleWakeup(stop:true), got %+v", ev)
	}
	if ev := lastByID["b_vanish_1"]; ev.BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED {
		t.Fatalf("expected vanished background_tasks_changed task b_vanish_1 settled on turn result, got %+v", ev)
	}
}
