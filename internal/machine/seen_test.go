package machine

import (
	"testing"

	"google.golang.org/protobuf/proto"

	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// What the owner has seen leaves every place an answer carries a session
// in, and the kernel's own session, which the answer shares, keeps it.
func TestWithoutSeen(t *testing.T) {
	s := &sessionv1.Session{SessionId: "s_1", Title: "t", SeenTurns: 3, SideChat: &sessionv1.SideChatSummary{SessionId: "s_2"}, Progress: &sessionv1.SessionProgress{TurnCount: 4}}
	want := proto.CloneOf(s)
	want.SeenTurns, want.SideChat = 0, nil
	for _, m := range []struct{ in, want proto.Message }{
		{s, want},
		{&sessionv1.SessionEvent{Seq: 1, Session: s}, &sessionv1.SessionEvent{Seq: 1, Session: want}},
		{&sessionv1.DispatchMessageResponse{Session: s}, &sessionv1.DispatchMessageResponse{Session: want}},
		{&sessionv1.ListSessionsResponse{Sessions: []*sessionv1.Session{{SessionId: "s_0"}, s}}, &sessionv1.ListSessionsResponse{Sessions: []*sessionv1.Session{{SessionId: "s_0"}, want}}},
		{&sessionv1.SearchSessionsResponse{Hits: []*sessionv1.SessionSearchHit{{Session: s}}}, &sessionv1.SearchSessionsResponse{Hits: []*sessionv1.SessionSearchHit{{Session: want}}}},
		{&machinev1.WatchResponse{Sessions: []*sessionv1.Session{s}}, &machinev1.WatchResponse{Sessions: []*sessionv1.Session{want}}},
		{&sessionv1.GetSessionResponse{Projection: &sessionv1.SessionProjection{Session: s, Items: []*sessionv1.TurnItem{{ItemId: "i"}}}},
			&sessionv1.GetSessionResponse{Projection: &sessionv1.SessionProjection{Session: want, Items: []*sessionv1.TurnItem{{ItemId: "i"}}}}},
	} {
		if got := hiddenSeen.without(m.in); !proto.Equal(got, m.want) {
			t.Errorf("%T: %v\nwant %v", m.in, got, m.want)
		}
	}
	if s.SeenTurns != 3 {
		t.Fatal("the session itself lost what the owner has seen")
	}
}
