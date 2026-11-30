package e2e

import (
	"bytes"
	"context"
	"slices"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// TestSessionQuotes: a coding session's message that quotes and marks earlier words
// (docs/message-select-reply.md §5), through the app's own API to the real hermeshd and a scripted
// agent. The machine says it can; the agent gets the owner's words, then the block, exactly (the
// scripted agent's echo-prompt answers with what it got); marks alone are a message; the session
// keeps the words and the quotes apart, for the apps to draw.
func TestSessionQuotes(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	w := newOwnerMac(t, []string{"HERMESH_FAKE_PROVIDERS=1"}, &localv1.GrantSpec{})
	mac := localMachine(t, w.app.client)
	if m := listedMachine(t, w.app.client, mac); !slices.Contains(m.GetStatus().GetAbilities(), "session_quotes") {
		t.Fatalf("the machine does not say it takes quotes: %v", m.GetStatus().GetAbilities())
	}

	s, r := w.startSession(time.Minute, "--agent", "claude", "--wait", "--prompt",
		`say 有两种改法：\n1. 去掉固定高度，用 ScrollView 包住表单。\n2. 保留现在的布局，把按钮放进 safeAreaInset。`)
	if r.code != 0 || s.Status != "idle" {
		t.Fatalf("start: %+v", r)
	}
	items := func() []*sessionv1.TurnItem {
		g, err := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: s.SessionID})
		if err != nil {
			t.Fatal(err)
		}
		return g.GetProjection().GetItems()
	}
	var agentItem, ownItem string
	for _, it := range items() {
		switch it.Kind {
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE:
			agentItem = it.ItemId
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE:
			ownItem = it.ItemId
		}
	}
	reply := func(n int) string {
		var got string
		eventually(t, 30*time.Second, "the agent answers", func() bool {
			var texts []string
			for _, it := range items() {
				if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE {
					texts = append(texts, it.Text)
				}
			}
			if len(texts) < n || w.get(s.SessionID).Status != "idle" {
				return false
			}
			got = texts[n-1]
			return true
		})
		return got
	}

	// Words, a mark with a note, a mark with nothing written, and a reply to the owner's own words.
	if _, err := w.app.sessions.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{
		SessionId: s.SessionID, Text: "echo-prompt",
		Quotes: []*sessionv1.MessageQuote{
			{ItemId: agentItem, Text: "去掉固定高度，用 ScrollView 包住表单。", Partial: true, Mark: true, Note: "横屏的问题是不是用这个方案更合适？"},
			{ItemId: agentItem, Text: "保留现在的布局，把按钮放进 safeAreaInset。", Partial: true, Mark: true},
			{ItemId: ownItem, Text: "有两种改法", Partial: true},
		},
	}); err != nil {
		t.Fatal(err)
	}
	want := "echo-prompt\n\n[My notes on earlier messages:]\n\n" +
		"1. On this part of your earlier message:\n> 去掉固定高度，用 ScrollView 包住表单。\nMy note: 横屏的问题是不是用这个方案更合适？\n\n" +
		"2. On this part of your earlier message:\n> 保留现在的布局，把按钮放进 safeAreaInset。\n\n" +
		"3. On this part of my earlier message:\n> 有两种改法"
	if got := reply(2); got != want {
		t.Fatalf("the agent got:\n%s\nwant:\n%s", got, want)
	}
	var sent *sessionv1.TurnItem
	for _, it := range items() {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE && it.Text == "echo-prompt" {
			sent = it
		}
	}
	if sent == nil || len(sent.Quotes) != 3 || sent.Quotes[0].Note == "" || !sent.Quotes[2].Own || sent.Quotes[0].Own {
		t.Fatalf("the session keeps the words and the quotes apart: %v", sent)
	}

	// Marks alone: no words of the owner's own. The agent's first line is the block's.
	if _, err := w.app.sessions.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{
		SessionId: s.SessionID,
		Quotes:    []*sessionv1.MessageQuote{{ItemId: agentItem, Text: "用 ScrollView 包住表单", Partial: true, Mark: true, Note: "先不要这个"}},
	}); err != nil {
		t.Fatalf("marks alone: %v", err)
	}
	if got := reply(3); got != "Acknowledged: [My notes on earlier messages:]" {
		t.Fatalf("marks alone, the agent got: %q", got)
	}

}

// TestHerQuotes: a message to Her that quotes and marks (docs/message-select-reply.md §5.4), through
// the real hermeshd and her with her-mock as the model: her is told the owner's words, then one
// block for each, in order, a note after its words.
func TestHerQuotes(t *testing.T) {
	her, mockBin := herBinaries(t)
	mock := startHerMock(t, mockBin)
	w := newOwnerMac(t, herEnv(her, herConsole(t), herHome(t, mock.models), mock.base), &localv1.GrantSpec{})
	t.Cleanup(w.owner.stop)
	c := w.app.client
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	mac := localMachine(t, c)
	if st, err := c.GetStatus(ctx, &localv1.GetStatusRequest{}); err != nil || !slices.Contains(st.Abilities, "her_quotes") {
		t.Fatalf("what this hermeshd can do: %v %v", st.GetAbilities(), err)
	}
	turnHerOn(t, c, mac)
	bot := defaultBot(t, c, mac)
	talk(t, c, mac, bot.ID, "two hotels: by the park, by the lake")

	stream, _ := herOpen(t, ctx, c, mac, herSetup("bots/open", map[string]string{"bot_id": bot.ID}))
	defer stream.Close()
	res, err := c.HerSend(ctx, &localv1.HerSendRequest{MachineId: mac, BotId: bot.ID, Text: "[[mock:send]] two things",
		Quotes: []*localv1.HerReply{
			{Ref: "call_1", Text: "by the lake", Partial: true, Mark: true, Note: "is it near dinner?"},
			{Ref: "hw_1", Own: true, Text: "two hotels", Partial: true},
		}})
	if err != nil || !res.Delivered {
		t.Fatalf("HerSend: %v %v", res, err)
	}
	// As the event's JSON carries it: the words, then each block.
	told := []byte(`two things\n<resource uri=\"her-reply:call_1\">\nA note on this earlier message of yours, quoted in part:\n> by the lake\nMy note: is it near dinner?\n</resource>\n<resource uri=\"her-reply:hw_1\">\nReplying to this earlier message of mine, quoted in part:\n> two hotels\n</resource>`)
	for stream.Receive() {
		n := stream.Msg().GetNotification()
		if n != nil && n.Method == "session/event" && bytes.Contains(n.Params, []byte("send_to_user")) && bytes.Contains(n.Params, told) {
			return
		}
	}
	t.Fatalf("her model was not told what the message quotes: %v", stream.Err())
}
