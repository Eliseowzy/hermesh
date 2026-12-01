package store

import (
	"path/filepath"
	"sync/atomic"
	"testing"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// A projection read while a turn ends shows the session and its run both from
// before the end or both from after it, never the session running with its run
// completed.
func TestProjectionIsOneMoment(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "machine.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	put := func(running bool) {
		t.Helper()
		sess := &sessionv1.Session{SessionId: "s", ProjectId: "p", Status: sessionv1.SessionStatus_SESSION_STATUS_IDLE, Result: "done"}
		run := &sessionv1.Run{RunId: "r", SessionId: "s", Ordinal: 1, Status: sessionv1.RunStatus_RUN_STATUS_COMPLETED}
		if running {
			sess.Status, sess.Result, sess.ActiveRunId = sessionv1.SessionStatus_SESSION_STATUS_RUNNING, "", "r"
			run.Status = sessionv1.RunStatus_RUN_STATUS_RUNNING
		}
		if _, err := st.Mutate(func(tx *Tx) error {
			if err := tx.PutSession(sess); err != nil {
				return err
			}
			if err := tx.PutRun(run); err != nil {
				return err
			}
			return tx.AppendEvent(&sessionv1.SessionEvent{SessionId: "s", Type: "session.updated", Session: sess})
		}); err != nil {
			t.Error(err)
		}
	}
	put(true)

	var stop atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; !stop.Load(); i++ {
			put(i%2 == 1)
		}
	}()
	defer func() { stop.Store(true); <-done }()
	for range 300 {
		proj, err := st.Projection("s")
		if err != nil {
			t.Fatal(err)
		}
		sessRunning := proj.Session.Status == sessionv1.SessionStatus_SESSION_STATUS_RUNNING
		runRunning := len(proj.Runs) == 1 && proj.Runs[0].Status == sessionv1.RunStatus_RUN_STATUS_RUNNING
		if sessRunning != runRunning {
			t.Fatalf("session %v with run %v", proj.Session.Status, proj.Runs[0].Status)
		}
	}
}
