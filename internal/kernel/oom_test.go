package kernel

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
)

type oomFakeDriver struct {
	*scripted.Driver
	oom       atomic.Bool
	forceHits atomic.Int32
}

type oomFakeSession struct {
	runtime.Session
	drv *oomFakeDriver
}

func (s *oomFakeSession) OOMKilled() bool { return s.drv.oom.Load() }

func (s *oomFakeSession) ForceStop() error {
	s.drv.forceHits.Add(1)
	return s.Session.ForceStop()
}

func (d *oomFakeDriver) StartSession(ctx context.Context, spec runtime.StartSpec) (runtime.Session, error) {
	inner, err := d.Driver.StartSession(ctx, spec)
	if err != nil {
		return nil, err
	}
	return &oomFakeSession{Session: inner, drv: d}, nil
}

// A child tool triggering a cgroup OOM kill while the coding agent itself stays
// alive must immediately ForceStop the runaway session on the watchdog tick and
// settle CRASHED with a non-retryable oom_killed failure (preventing 9x retry loops).
func TestWatchdogStopsRunawaySessionOnCgroupOOM(t *testing.T) {
	ctx := context.Background()
	drv := &oomFakeDriver{Driver: scripted.NewDriver()}
	eng, owner, _ := openLivenessTestEngine(t, Config{
		Drivers:          map[string]runtime.Driver{"scripted": drv},
		IncludeScripted:  true,
		StreamIdleSettle: 25 * time.Millisecond,
		QuietThreshold:   40 * time.Millisecond,
		StallTimeout:     10 * time.Second,
		WatchdogInterval: 20 * time.Millisecond,
	})
	defer eng.Close()

	res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "repo",
		RuntimeMode:   identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		InitialPrompt: "write before_oom.txt|partial_work\nhang",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := res.Session.SessionId

	// Simulate kernel cgroup OOM killing a child tool inside the session's scope.
	time.Sleep(80 * time.Millisecond)
	drv.oom.Store(true)

	settled := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_CRASHED)
	if drv.forceHits.Load() == 0 {
		t.Fatal("expected ForceStop to be invoked on the runaway session")
	}
	runs := settled.GetRuns()
	if len(runs) != 1 {
		t.Fatalf("expected 1 run, got %d", len(runs))
	}
	r := runs[0]
	if r.GetErrorCode() != oomKilledCode {
		t.Fatalf("expected error_code=%q, got %q", oomKilledCode, r.GetErrorCode())
	}
	f := r.GetFailure()
	if f == nil || f.GetRetryable() || !strings.Contains(f.GetMessage(), "memory limit") {
		t.Fatalf("expected non-retryable OOM failure, got %+v", f)
	}
	if len(settled.GetCheckpoints()) < 2 {
		t.Fatalf("expected partial work checkpoint preserved before OOM stop, got %d checkpoints", len(settled.GetCheckpoints()))
	}
}

// When the agent process itself dies from a cgroup OOM kill, the closed session
// must report a non-retryable oom_killed failure rather than a generic retryable crash.
func TestProcessExitWithCgroupOOMReportsNonRetryableOOM(t *testing.T) {
	ctx := context.Background()
	drv := &oomFakeDriver{Driver: scripted.NewDriver()}
	drv.oom.Store(true)

	eng, owner, _ := openLivenessTestEngine(t, Config{
		Drivers:         map[string]runtime.Driver{"scripted": drv},
		IncludeScripted: true,
	})
	defer eng.Close()

	res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "repo",
		RuntimeMode:   identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		InitialPrompt: "crash simulated oom exit",
	})
	if err != nil {
		t.Fatal(err)
	}
	settled := waitForSessionStatus(t, eng, owner, res.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_CRASHED)
	r := settled.GetRuns()[0]
	if r.GetErrorCode() != oomKilledCode || r.GetFailure().GetRetryable() {
		t.Fatalf("expected non-retryable oom_killed on process exit, got code=%q failure=%+v", r.GetErrorCode(), r.GetFailure())
	}
}
