package claude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/hermeshai/hermesh/internal/runtime"
)

func writeFakeClaude(t *testing.T, script string) (string, string) {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("the fake claude is a POSIX shell script")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-claude.sh")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, bin
}

// TestClaudeCompactSendsSlashCommandAndReportsBoundary verifies that Compact sends Claude Code's
// built-in /compact slash command, waits for its result, emits a context_compacted notice with
// non-empty text, suppresses synthetic local-command output and result lines, and leaves the
// session ready for subsequent user turns.
func TestClaudeCompactSendsSlashCommandAndReportsBoundary(t *testing.T) {
	dir, bin := writeFakeClaude(t, `#!/bin/sh
echo '{"type":"system","subtype":"init","session_id":"claude_sess_1","model":"claude-sonnet-4-6"}'
while IFS= read -r line; do
  case "$line" in
    *'"subtype":"initialize"'*)
      echo '{"type":"control_response","response":{"subtype":"success","request_id":"hermesh-init","response":{}}}'
      ;;
    *'"content":"/compact"'*)
      echo '{"type":"system","subtype":"status","status":"compacting"}'
      echo '{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual","pre_tokens":12000}}'
      echo '{"type":"assistant","message":{"model":"<synthetic>","content":[{"type":"text","text":"Compacted"}]},"local_command_run":{"command":"compact","args":""}}'
      echo '{"type":"result","subtype":"success","is_error":false,"result":"Compacted","local_command":"compact","usage":{"input_tokens":0,"output_tokens":0}}'
      ;;
    *'"type":"user"'*)
      echo '{"type":"user","isReplay":true,"uuid":"u1","message":{"role":"user","content":"after"}}'
      echo '{"type":"assistant","uuid":"a1","message":{"content":[{"type":"text","text":"still works"}]}}'
      echo '{"type":"result","subtype":"success","usage":{"input_tokens":10,"output_tokens":5}}'
      ;;
  esac
done
`)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	drv := &Driver{Binary: bin}
	sess, err := drv.StartSession(ctx, runtime.StartSpec{SessionID: "s_test", Workdir: dir})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	defer sess.Close()

	compacter, ok := sess.(runtime.Compacter)
	if !ok {
		t.Fatal("the Claude session is not a runtime.Compacter")
	}
	if err := compacter.Compact(ctx); err != nil {
		t.Fatalf("Compact: %v", err)
	}

	var noticed bool
	var noticeText string
drain:
	for {
		select {
		case ev := <-sess.Events():
			switch ev.Kind {
			case runtime.EventNotice:
				if ev.ErrorCode == "context_compacted" {
					noticed = true
					noticeText = ev.Text
				}
			case runtime.EventAssistantMessage, runtime.EventAssistantDelta, runtime.EventUsage, runtime.EventTurnCompleted, runtime.EventTurnFailed:
				t.Fatalf("unexpected turn event during Compact: %+v", ev)
			}
		case <-time.After(150 * time.Millisecond):
			break drain
		}
	}
	if !noticed || strings.TrimSpace(noticeText) == "" {
		t.Fatalf("expected context_compacted notice with non-empty text, got noticed=%v text=%q", noticed, noticeText)
	}

	// Follow-up user turn still succeeds with sent/seen counters intact.
	if err := sess.StartTurn(ctx, runtime.TurnInput{RunID: "r2", Prompt: "after"}); err != nil {
		t.Fatalf("StartTurn after Compact: %v", err)
	}
	var gotReply, completed bool
	deadline := time.After(5 * time.Second)
	for !completed {
		select {
		case ev := <-sess.Events():
			if ev.Kind == runtime.EventAssistantMessage && ev.Text == "still works" {
				gotReply = true
			}
			if ev.Kind == runtime.EventTurnCompleted {
				completed = true
			}
		case <-deadline:
			t.Fatal("follow-up turn did not complete")
		}
	}
	if !gotReply {
		t.Fatal("missing assistant reply after Compact")
	}
}

// TestClaudeCompactErrorsAndCancellation verifies clean error reporting for Claude Code's
// compact_result=failed status, missing compact_boundary, and caller ctx cancellation.
func TestClaudeCompactErrorsAndCancellation(t *testing.T) {
	t.Run("safeguard_failed_status", func(t *testing.T) {
		dir, bin := writeFakeClaude(t, `#!/bin/sh
echo '{"type":"system","subtype":"init","session_id":"claude_sess_1","model":"claude-sonnet-4-6"}'
while IFS= read -r line; do
  case "$line" in
    *'"subtype":"initialize"'*)
      echo '{"type":"control_response","response":{"subtype":"success","request_id":"hermesh-init","response":{}}}'
      ;;
    *'"content":"/compact"'*)
      echo '{"type":"system","subtype":"status","status":"compacting"}'
      echo '{"type":"system","subtype":"status","status":null,"compact_result":"failed","compact_error":"skipped: SAFEGUARD_COMPACT_FAILED"}'
      echo '{"type":"assistant","message":{"model":"<synthetic>","content":[{"type":"text","text":"Not compacted · SAFEGUARD_COMPACT_FAILED"}]},"local_command_run":{"command":"compact","args":""}}'
      echo '{"type":"result","subtype":"success","is_error":false,"result":"Not compacted · SAFEGUARD_COMPACT_FAILED","local_command":"compact","usage":{"input_tokens":0,"output_tokens":0}}'
      ;;
  esac
done
`)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		sess, err := (&Driver{Binary: bin}).StartSession(ctx, runtime.StartSpec{SessionID: "s_fail", Workdir: dir})
		if err != nil {
			t.Fatalf("StartSession: %v", err)
		}
		defer sess.Close()
		err = sess.(runtime.Compacter).Compact(ctx)
		if err == nil || !strings.Contains(err.Error(), "SAFEGUARD_COMPACT_FAILED") {
			t.Fatalf("Compact err = %v, want SAFEGUARD_COMPACT_FAILED", err)
		}
		select {
		case ev := <-sess.Events():
			if ev.Kind == runtime.EventNotice && ev.ErrorCode == "context_compacted" {
				t.Fatalf("unexpected context_compacted notice on failure: %+v", ev)
			}
			if ev.Kind == runtime.EventTurnCompleted || ev.Kind == runtime.EventAssistantMessage {
				t.Fatalf("unexpected turn event on compaction failure: %+v", ev)
			}
		case <-time.After(150 * time.Millisecond):
		}
	})

	t.Run("missing_compact_boundary_fails", func(t *testing.T) {
		dir, bin := writeFakeClaude(t, `#!/bin/sh
echo '{"type":"system","subtype":"init","session_id":"claude_sess_1","model":"claude-sonnet-4-6"}'
while IFS= read -r line; do
  case "$line" in
    *'"subtype":"initialize"'*)
      echo '{"type":"control_response","response":{"subtype":"success","request_id":"hermesh-init","response":{}}}'
      ;;
    *'"content":"/compact"'*)
      echo '{"type":"result","subtype":"success","is_error":false,"result":"Nothing to compact"}'
      ;;
  esac
done
`)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		sess, err := (&Driver{Binary: bin}).StartSession(ctx, runtime.StartSpec{SessionID: "s_nobound", Workdir: dir})
		if err != nil {
			t.Fatalf("StartSession: %v", err)
		}
		defer sess.Close()
		if err := sess.(runtime.Compacter).Compact(ctx); err == nil {
			t.Fatal("expected error when compact_boundary is not emitted")
		}
	})

	t.Run("ctx_cancel_interrupts_and_swallows_result", func(t *testing.T) {
		dir, bin := writeFakeClaude(t, `#!/bin/sh
echo '{"type":"system","subtype":"init","session_id":"claude_sess_1","model":"claude-sonnet-4-6"}'
while IFS= read -r line; do
  case "$line" in
    *'"subtype":"initialize"'*)
      echo '{"type":"control_response","response":{"subtype":"success","request_id":"hermesh-init","response":{}}}'
      ;;
    *'"content":"/compact"'*)
      echo '{"type":"system","subtype":"status","status":"compacting"}'
      ;;
    *'"subtype":"interrupt"'*)
      echo '{"type":"result","subtype":"interrupted","local_command":"compact"}'
      ;;
    *'"type":"user"'*)
      echo '{"type":"user","isReplay":true,"uuid":"u2","message":{"role":"user","content":"next"}}'
      echo '{"type":"result","subtype":"success","usage":{"input_tokens":5,"output_tokens":2}}'
      ;;
  esac
done
`)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		sess, err := (&Driver{Binary: bin}).StartSession(ctx, runtime.StartSpec{SessionID: "s_cancel", Workdir: dir})
		if err != nil {
			t.Fatalf("StartSession: %v", err)
		}
		defer sess.Close()
		cctx, ccancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer ccancel()
		err = sess.(runtime.Compacter).Compact(cctx)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Compact err = %v, want context.DeadlineExceeded", err)
		}
		// Compact must wait for the interrupted compaction result before returning,
		// releasing the compacting lock and swallowing the interrupted result.
		cs := sess.(*session)
		if cs.isCompacting() {
			t.Fatal("compacting remained true after cancelled Compact returned")
		}
		select {
		case ev := <-sess.Events():
			if ev.Kind == runtime.EventTurnInterrupted || ev.Kind == runtime.EventTurnCompleted {
				t.Fatalf("unexpected turn event after cancelled Compact: %+v", ev)
			}
		case <-time.After(100 * time.Millisecond):
		}
		if err := sess.StartTurn(ctx, runtime.TurnInput{RunID: "r_after", Prompt: "next"}); err != nil {
			t.Fatalf("StartTurn immediately after cancelled Compact failed: %v", err)
		}
		waitDone := time.After(3 * time.Second)
		for {
			select {
			case ev := <-sess.Events():
				if ev.Kind == runtime.EventTurnCompleted {
					return
				}
			case <-waitDone:
				t.Fatal("subsequent turn did not complete after cancelled Compact")
			}
		}
	})

	t.Run("cancel_after_result_skips_interrupt", func(t *testing.T) {
		dir, bin := writeFakeClaude(t, `#!/bin/sh
echo '{"type":"system","subtype":"init","session_id":"claude_sess_1","model":"claude-sonnet-4-6"}'
while IFS= read -r line; do
  case "$line" in
    *'"subtype":"initialize"'*)
      echo '{"type":"control_response","response":{"subtype":"success","request_id":"hermesh-init","response":{}}}'
      ;;
    *'"subtype":"interrupt"'*)
      echo "interrupted" >> interrupts.log
      ;;
  esac
done
`)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		sess, err := (&Driver{Binary: bin}).StartSession(ctx, runtime.StartSpec{SessionID: "s_race_done", Workdir: dir})
		if err != nil {
			t.Fatalf("StartSession: %v", err)
		}
		defer sess.Close()
		cs := sess.(*session)
		// Simulate result already having cleared compacting and resolved done, with a new user turn now active.
		done := make(chan error, 1)
		done <- nil
		cs.mu.Lock()
		cs.inTurn = true
		cs.mu.Unlock()
		if err := cs.cancelCompact(done, context.Canceled); err != nil {
			t.Fatalf("cancelCompact after settled result = %v, want nil", err)
		}
		time.Sleep(100 * time.Millisecond)
		if b, err := os.ReadFile(filepath.Join(dir, "interrupts.log")); err == nil && len(b) > 0 {
			t.Fatalf("spurious interrupt sent after compaction settled: %q", string(b))
		}
	})

	t.Run("cancel_fallback_and_swallows_late_compact_result", func(t *testing.T) {
		dir, bin := writeFakeClaude(t, `#!/bin/sh
echo '{"type":"system","subtype":"init","session_id":"claude_sess_1","model":"claude-sonnet-4-6"}'
while IFS= read -r line; do
  case "$line" in
    *'"subtype":"initialize"'*)
      echo '{"type":"control_response","response":{"subtype":"success","request_id":"hermesh-init","response":{}}}'
      ;;
    *'"content":"/compact"'*)
      echo '{"type":"system","subtype":"status","status":"compacting"}'
      ;;
    *'"subtype":"interrupt"'*)
      # Intentionally ignore interrupt so Compact hits the bounded fallback cleanup.
      ;;
    *'"type":"user"'*)
      echo '{"type":"user","isReplay":true,"uuid":"u3","message":{"role":"user","content":"after"}}'
      # Late synthetic output and result from the abandoned /compact arrive mid-turn.
      echo '{"type":"assistant","message":{"model":"<synthetic>","content":[{"type":"text","text":"Interrupted"}]},"local_command_run":{"command":"compact","args":""}}'
      echo '{"type":"result","subtype":"interrupted","local_command":"compact"}'
      echo '{"type":"assistant","uuid":"a3","message":{"content":[{"type":"text","text":"after fallback"}]}}'
      echo '{"type":"result","subtype":"success","usage":{"input_tokens":8,"output_tokens":4}}'
      ;;
  esac
done
`)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		sess, err := (&Driver{Binary: bin}).StartSession(ctx, runtime.StartSpec{SessionID: "s_fallback", Workdir: dir})
		if err != nil {
			t.Fatalf("StartSession: %v", err)
		}
		defer sess.Close()
		cs := sess.(*session)
		cs.mu.Lock()
		cs.compactCancelGrace = 150 * time.Millisecond
		cs.mu.Unlock()
		cctx, ccancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer ccancel()
		start := time.Now()
		err = sess.(runtime.Compacter).Compact(cctx)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Compact err = %v, want context.DeadlineExceeded", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("Compact fallback took too long: %v", elapsed)
		}
		if sess.(*session).isCompacting() {
			t.Fatal("compacting remained true after fallback cleanup")
		}

		// Start a new user turn; late local_command=="compact" result must be swallowed and
		// must not interrupt or terminate the real user turn.
		if err := sess.StartTurn(ctx, runtime.TurnInput{RunID: "r_after_fb", Prompt: "after"}); err != nil {
			t.Fatalf("StartTurn after fallback: %v", err)
		}
		var gotReply, completed bool
		waitDone := time.After(3 * time.Second)
		for !completed {
			select {
			case ev := <-sess.Events():
				switch ev.Kind {
				case runtime.EventTurnInterrupted:
					t.Fatalf("late local_command=compact result leaked EventTurnInterrupted: %+v", ev)
				case runtime.EventAssistantMessage:
					if ev.Text == "Interrupted" {
						t.Fatalf("late synthetic compact assistant message leaked: %+v", ev)
					}
					if ev.Text == "after fallback" {
						gotReply = true
					}
				case runtime.EventTurnCompleted:
					completed = true
				}
			case <-waitDone:
				t.Fatal("follow-up turn did not complete after fallback")
			}
		}
		if !gotReply {
			t.Fatal("missing assistant reply after fallback")
		}
		cs.mu.Lock()
		abandoned := cs.abandonedCompacts
		cs.mu.Unlock()
		if abandoned != 0 {
			t.Fatalf("abandonedCompacts = %d, want 0 after consuming late compact result", abandoned)
		}
	})

	t.Run("user_typed_slash_compact_via_start_turn_completes", func(t *testing.T) {
		dir, bin := writeFakeClaude(t, `#!/bin/sh
echo '{"type":"system","subtype":"init","session_id":"claude_sess_1","model":"claude-sonnet-4-6"}'
while IFS= read -r line; do
  case "$line" in
    *'"subtype":"initialize"'*)
      echo '{"type":"control_response","response":{"subtype":"success","request_id":"hermesh-init","response":{}}}'
      ;;
    *'"content":"/compact"'*)
      echo '{"type":"user","isReplay":true,"uuid":"u_slash","message":{"role":"user","content":"/compact"}}'
      echo '{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual","pre_tokens":4000}}'
      echo '{"type":"assistant","message":{"model":"<synthetic>","content":[{"type":"text","text":"Compacted"}]},"local_command_run":{"command":"compact","args":""}}'
      echo '{"type":"result","subtype":"success","is_error":false,"result":"Compacted","local_command":"compact","usage":{"input_tokens":0,"output_tokens":0}}'
      ;;
    *'"type":"user"'*)
      echo '{"type":"user","isReplay":true,"uuid":"u_next","message":{"role":"user","content":"next"}}'
      echo '{"type":"assistant","uuid":"a_next","message":{"content":[{"type":"text","text":"ready"}]}}'
      echo '{"type":"result","subtype":"success","usage":{"input_tokens":5,"output_tokens":2}}'
      ;;
  esac
done
`)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		sess, err := (&Driver{Binary: bin}).StartSession(ctx, runtime.StartSpec{SessionID: "s_user_slash", Workdir: dir})
		if err != nil {
			t.Fatalf("StartSession: %v", err)
		}
		defer sess.Close()

		// User types /compact directly as a normal prompt via StartTurn (not Compact()).
		if err := sess.StartTurn(ctx, runtime.TurnInput{RunID: "r_slash", Prompt: "/compact"}); err != nil {
			t.Fatalf("StartTurn(/compact): %v", err)
		}
		var sawNotice, sawCompleted bool
		waitDone := time.After(3 * time.Second)
		for !sawCompleted {
			select {
			case ev := <-sess.Events():
				if ev.Kind == runtime.EventNotice && ev.ErrorCode == "context_compacted" {
					sawNotice = true
				}
				if ev.Kind == runtime.EventTurnCompleted {
					sawCompleted = true
				}
			case <-waitDone:
				t.Fatal("StartTurn(/compact) did not emit EventTurnCompleted")
			}
		}
		if !sawNotice {
			t.Fatal("missing context_compacted notice for user-typed /compact")
		}
		cs := sess.(*session)
		cs.mu.Lock()
		inTurn := cs.inTurn
		cs.mu.Unlock()
		if inTurn {
			t.Fatal("inTurn remained true after StartTurn(/compact) completed")
		}
		// Subsequent turn works normally.
		if err := sess.StartTurn(ctx, runtime.TurnInput{RunID: "r_next", Prompt: "next"}); err != nil {
			t.Fatalf("StartTurn after /compact: %v", err)
		}
		waitNext := time.After(3 * time.Second)
		for {
			select {
			case ev := <-sess.Events():
				if ev.Kind == runtime.EventTurnCompleted {
					return
				}
			case <-waitNext:
				t.Fatal("follow-up turn did not complete")
			}
		}
	})
}

// TestClaudeCompactRejectsBusyAndConcurrent verifies that Compact is refused while a turn runs
// and that StartTurn / concurrent Compact are refused while compaction is in progress.
func TestClaudeCompactRejectsBusyAndConcurrent(t *testing.T) {
	dir, bin := writeFakeClaude(t, `#!/bin/sh
echo '{"type":"system","subtype":"init","session_id":"claude_sess_1","model":"claude-sonnet-4-6"}'
while IFS= read -r line; do
  case "$line" in
    *'"subtype":"initialize"'*)
      echo '{"type":"control_response","response":{"subtype":"success","request_id":"hermesh-init","response":{}}}'
      ;;
    *'"content":"slow-turn"'*)
      echo '{"type":"user","isReplay":true,"uuid":"u1","message":{"role":"user","content":"slow-turn"}}'
      sleep 0.35
      echo '{"type":"result","subtype":"success","usage":{"input_tokens":5,"output_tokens":2}}'
      ;;
    *'"content":"/compact"'*)
      echo '{"type":"system","subtype":"status","status":"compacting"}'
      sleep 0.35
      echo '{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual","pre_tokens":500}}'
      echo '{"type":"result","subtype":"success","is_error":false,"local_command":"compact"}'
      ;;
  esac
done
`)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := (&Driver{Binary: bin}).StartSession(ctx, runtime.StartSpec{SessionID: "s_busy", Workdir: dir})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	defer sess.Close()
	compacter := sess.(runtime.Compacter)

	// 1. Refuse Compact while a turn is running.
	if err := sess.StartTurn(ctx, runtime.TurnInput{RunID: "r1", Prompt: "slow-turn"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := compacter.Compact(ctx); err == nil {
		t.Fatal("Compact succeeded during active turn; want error")
	}
	for {
		ev := <-sess.Events()
		if ev.Kind == runtime.EventTurnCompleted {
			break
		}
	}

	// 2. While Compact is in progress, reject both a concurrent Compact and StartTurn.
	compactRes := make(chan error, 1)
	go func() { compactRes <- compacter.Compact(ctx) }()
	cs := sess.(*session)
	waitStart := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitStart) && !cs.isCompacting() {
		time.Sleep(5 * time.Millisecond)
	}
	if !cs.isCompacting() {
		t.Fatal("Compact did not enter compacting state")
	}
	if err := compacter.Compact(ctx); err == nil {
		t.Fatal("concurrent Compact succeeded; want error")
	}
	if err := sess.StartTurn(ctx, runtime.TurnInput{RunID: "r_race", Prompt: "slow-turn"}); err == nil {
		t.Fatal("StartTurn succeeded while Compact was running; want error")
	}
	if err := <-compactRes; err != nil {
		t.Fatalf("Compact: %v", err)
	}
}
