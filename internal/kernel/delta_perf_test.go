package kernel

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

func TestStreamingDeltasSuppressRedundantSessionWakesWhilePreservingPhaseAndStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const deltaCount = 40
	var sessionChanges atomic.Int64
	var sawRespondingPhase atomic.Bool

	ready := make(chan struct{})
	var liveDeltas atomic.Int64
	drv := &customTestDriver{
		kind: "custom",
		caps: &sessionv1.ProviderCapabilities{NativeResume: true},
		onStart: func(_ context.Context, _ runtime.StartSpec) (runtime.Session, error) {
			return &customTestSession{
				events: make(chan runtime.Event, 128),
				onTurn: func(_ context.Context, _ runtime.TurnInput, ch chan<- runtime.Event) {
					<-ready
					for i := 0; i < deltaCount; i++ {
						ch <- runtime.Event{Kind: runtime.EventReasoningDelta, ItemID: "rsn_1", Text: "r"}
					}
					for i := 0; i < deltaCount; i++ {
						ch <- runtime.Event{Kind: runtime.EventAssistantDelta, ItemID: "msg_1", Text: "x"}
					}
					ch <- runtime.Event{Kind: runtime.EventAssistantMessage, ItemID: "msg_1", Text: strings.Repeat("x", deltaCount)}
					ch <- runtime.Event{Kind: runtime.EventTurnCompleted}
				},
			}, nil
		},
	}

	eng, err := Open(Config{
		DataDir:   t.TempDir(),
		MachineID: "m_delta_perf",
		Drivers:   map[string]runtime.Driver{"custom": drv},
		IdleTTL:   time.Minute,
		OnSessionChanged: func(sess *sessionv1.Session) {
			sessionChanges.Add(1)
			if sess.GetProgress().GetPhase() == "responding" {
				sawRespondingPhase.Store(true)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	owner := OwnerPrincipal("dev_owner", "Owner")
	_, _ = eng.UpsertProviderInstance(ctx, owner, &sessionv1.ProviderInstanceConfig{
		InstanceId: "custom-agent", Driver: "custom", DisplayName: "Custom", Enabled: true,
	})

	l, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "custom-agent", Model: "m1"},
		InitialPrompt:  "stream test",
	})
	if err != nil {
		t.Fatal(err)
	}

	subCtx, subCancel := context.WithCancel(ctx)
	defer subCancel()
	subscribed := make(chan struct{})
	go func() {
		var once atomic.Bool
		_ = eng.SubscribeSession(subCtx, owner, l.Session.SessionId, 0, func(ev *sessionv1.SessionEvent) error {
			if once.CompareAndSwap(false, true) {
				close(subscribed)
			}
			if ev.Type == "item.delta" {
				liveDeltas.Add(1)
			}
			return nil
		})
	}()
	<-subscribed
	close(ready)

	proj := waitForSessionStatus(t, eng, owner, l.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if !sawRespondingPhase.Load() {
		t.Fatal("expected first assistant delta to transition Session.Progress.Phase to responding")
	}

	// 80 streamed deltas must NOT fire 80 OnSessionChanged wakes (only lifecycle + first responding transition).
	if got := sessionChanges.Load(); got > 12 {
		t.Fatalf("expected <=12 OnSessionChanged wakes across %d reasoning+assistant deltas, got %d", 2*deltaCount, got)
	}

	wantText := strings.Repeat("x", deltaCount)
	if proj.GetSession().GetProgress().GetLastMessageExcerpt() != wantText {
		t.Fatalf("unexpected LastMessageExcerpt: %q", proj.GetSession().GetProgress().GetLastMessageExcerpt())
	}

	// Live subscriber receives all subsequent streaming deltas (2*(deltaCount-1)) in memory.
	if got := liveDeltas.Load(); got != int64(2*(deltaCount-1)) {
		t.Fatalf("expected %d live in-memory item.delta events, got %d", 2*(deltaCount-1), got)
	}

	events, err := eng.Store().EventsAfter(l.Session.SessionId, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if ev.Type == "item.delta" {
			t.Fatalf("ephemeral item.delta must not be persisted to session_events: %+v", ev)
		}
	}
	if len(events) > 10 {
		t.Fatalf("expected bounded settled events (<=10) in session_events, got %d", len(events))
	}
}
