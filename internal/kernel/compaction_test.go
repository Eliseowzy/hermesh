package kernel

import (
	"context"
	"testing"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

// TestContextCompactedNoticePersistedToSessionProjection verifies end-to-end that a driver's
// EventNotice with ErrorCode "context_compacted" (both with fallback Text and with empty Text,
// during a turn and between turns) is persisted as a SYSTEM_NOTICE TurnItem in the projection
// so desktop and other clients display it.
func TestContextCompactedNoticePersistedToSessionProjection(t *testing.T) {
	ctx := context.Background()
	var sess *customTestSession
	drv := &customTestDriver{
		kind: "custom",
		caps: &sessionv1.ProviderCapabilities{NativeResume: true},
		onStart: func(_ context.Context, _ runtime.StartSpec) (runtime.Session, error) {
			sess = &customTestSession{
				events: make(chan runtime.Event, 16),
				onTurn: func(_ context.Context, _ runtime.TurnInput, ch chan<- runtime.Event) {
					ch <- runtime.Event{
						Kind:      runtime.EventNotice,
						Text:      "Context compacted: the agent summarized the conversation so far and works from the summary now.",
						ErrorCode: "context_compacted",
					}
					ch <- runtime.Event{Kind: runtime.EventAssistantMessage, ItemID: "msg_1", Text: "done"}
					ch <- runtime.Event{Kind: runtime.EventTurnCompleted}
				},
			}
			return sess, nil
		},
	}
	eng, err := Open(Config{
		DataDir:   t.TempDir(),
		MachineID: "m_compact",
		Drivers:   map[string]runtime.Driver{"custom": drv},
		IdleTTL:   time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	owner := OwnerPrincipal("dev_owner", "Owner")
	if _, err := eng.UpsertProviderInstance(ctx, owner, &sessionv1.ProviderInstanceConfig{
		InstanceId:  "custom-agent",
		Driver:      "custom",
		DisplayName: "Custom",
		Enabled:     true,
	}); err != nil {
		t.Fatal(err)
	}

	started, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "custom-agent", Model: "m1"},
		InitialPrompt:  "work",
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	proj := waitForSessionStatus(t, eng, owner, started.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	// Emit a second coded compaction notice between turns (with empty Text) to verify
	// engine.go preserves coded notices even when Text is empty and no run is active.
	sess.events <- runtime.Event{Kind: runtime.EventNotice, ErrorCode: "context_compacted"}

	deadline := time.Now().Add(3 * time.Second)
	var notices []*sessionv1.TurnItem
	for time.Now().Before(deadline) {
		p, err := eng.GetSession(ctx, owner, started.Session.SessionId)
		if err == nil {
			notices = nil
			for _, it := range p.Items {
				if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_SYSTEM_NOTICE && it.Code == "context_compacted" {
					notices = append(notices, it)
				}
			}
			if len(notices) == 2 {
				proj = p
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(notices) != 2 {
		t.Fatalf("context_compacted SYSTEM_NOTICE items = %d, want 2 (items=%+v)", len(notices), proj.Items)
	}
	if notices[0].RunId == "" || notices[0].Text == "" {
		t.Fatalf("in-turn notice should keep runId and text: %+v", notices[0])
	}
	if notices[1].RunId != "" || notices[1].Code != "context_compacted" {
		t.Fatalf("between-turn notice unexpected: %+v", notices[1])
	}
}
