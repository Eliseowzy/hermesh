package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// TestDaemonRestartRecoveryAndHeldQueue verifies what happens when hermeshd is
// killed mid-turn (SIGKILL, as in an abrupt restart or crash):
//  1. A CLI waiting on an active turn exits retryable (code 7) instead of
//     succeeding silently, the session is marked crashed with the restart
//     reason, and the next message resumes the same provider session.
//  2. A session with an active turn, a steered follow-up, and a queued next-turn
//     message recovers as crashed with its queue held (so the queued message
//     does not run blindly over unfinished work), and resuming the queue runs
//     the queued message to completion.
func TestDaemonRestartRecoveryAndHeldQueue(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	ctx := context.Background()
	w := newOwnerMac(t, []string{"HERMESH_FAKE_PROVIDERS=1"}, &localv1.GrantSpec{})

	// Session 1: CLI waiting on a running turn when hermeshd is killed.
	s1, r := w.startSession(time.Minute, "--agent", "claude", "--wait", "--prompt", "say init1")
	if r.code != 0 || s1.Status != "idle" || s1.Ref == "" {
		t.Fatalf("start s1: %+v", r)
	}
	waiter := start2(t, w, "session", "send", s1.SessionID, "--wait", "--message", "chatter 120s")
	eventually(t, 30*time.Second, "s1 turn running", func() bool { return w.get(s1.SessionID).Status == "running" })

	// Session 2: active turn + live-steered prompt + queued follow-up when hermeshd is killed.
	s2, r := w.startSession(time.Minute, "--agent", "claude", "--prompt", "say init2\nhang")
	if r.code != 0 {
		t.Fatalf("start s2: %+v", r)
	}
	eventually(t, 30*time.Second, "s2 emitted initial output", func() bool {
		g, err := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: s2.SessionID})
		return err == nil && len(g.GetProjection().GetItems()) >= 2
	})

	if _, err := w.app.sessions.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{
		SessionId: s2.SessionID,
		Text:      "say steered_in_s2\nhang",
		Intent:    sessionv1.DispatchIntent_DISPATCH_INTENT_STEER,
	}); err != nil {
		t.Fatalf("steer s2: %v", err)
	}
	eventually(t, 10*time.Second, "steered prompt merged into s2 active turn", func() bool {
		g, err := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: s2.SessionID})
		return err == nil && g.GetProjection().GetSession().GetQueuedRunCount() == 0
	})

	if _, err := w.app.sessions.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{
		SessionId: s2.SessionID,
		Text:      "say resumed_after_daemon_restart",
		Intent:    sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE,
	}); err != nil {
		t.Fatalf("queue s2: %v", err)
	}

	// Abruptly kill -9 hermeshd and bring it back!
	w.restartOwner(true)

	// 1. Waiting CLI on s1 must exit 7 (retryable), s1 is crashed with restart reason, and next send resumes ref.
	if c := waiter.wait(t, 2*time.Minute); c != 7 {
		t.Fatalf("waiting CLI exited %d (want 7):\n%s", c, waiter.output())
	}
	if g := w.get(s1.SessionID); g.Status != "crashed" || g.LastFailure == nil || !strings.Contains(g.LastFailure.Message, "hermeshd restarted") {
		t.Fatalf("s1 after restart: %+v", g)
	}
	if r := w.cli(time.Minute, "session", "send", s1.SessionID, "--wait", "--message", "resumed"); r.code != 0 || !strings.Contains(r.stdout, "resumed: "+s1.Ref) {
		t.Fatalf("s1 resume after restart: %+v", r)
	}

	// 2. s2 must be crashed with QueueHeld=true and 1 queued run (must NOT auto-run queued message after crash).
	proj2, err := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: s2.SessionID})
	if err != nil {
		t.Fatalf("GetSession s2 after restart: %v", err)
	}
	got2 := proj2.GetProjection().GetSession()
	if got2.GetStatus() != sessionv1.SessionStatus_SESSION_STATUS_CRASHED || !got2.GetQueueHeld() || got2.GetQueuedRunCount() != 1 {
		t.Fatalf("s2 after restart: status=%v held=%v queued=%d", got2.GetStatus(), got2.GetQueueHeld(), got2.GetQueuedRunCount())
	}
	if lf := got2.GetProgress().GetLastFailure(); lf == nil || !strings.Contains(lf.GetMessage(), "hermeshd restarted") {
		t.Fatalf("s2 LastFailure after restart: %+v", lf)
	}

	// Resuming s2's held queue clears crash/hold state and executes the queued run on the resumed provider session!
	if _, err := w.app.sessions.ManageQueue(ctx, &sessionv1.ManageQueueRequest{
		SessionId: s2.SessionID,
		Operation: sessionv1.QueueOperation_QUEUE_OPERATION_RESUME_QUEUE,
	}); err != nil {
		t.Fatalf("ManageQueue resume s2: %v", err)
	}
	eventually(t, 30*time.Second, "s2 resumed turn finishes idle", func() bool {
		g := w.get(s2.SessionID)
		return g.Status == "idle" && strings.Contains(g.Result, "resumed_after_daemon_restart")
	})
}
