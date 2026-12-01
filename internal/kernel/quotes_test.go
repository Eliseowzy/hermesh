package kernel

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// The text an agent reads for a message's quotes (docs/message-select-reply.md §5.2), exactly.
func TestQuotesBlock(t *testing.T) {
	part := func(text string) *sessionv1.MessageQuote { return &sessionv1.MessageQuote{Text: text, Partial: true} }
	cases := []struct {
		name  string
		words string
		qs    []*sessionv1.MessageQuote
		want  string
	}{
		{"no quotes", "just words", nil, "just words"},
		{"one reply to a part", "横屏的时候也会跟着上移吗？", []*sessionv1.MessageQuote{part("保留现在的布局，让它跟着键盘上移。")},
			"横屏的时候也会跟着上移吗？\n\n[Replying to this part of your earlier message:]\n> 保留现在的布局，让它跟着键盘上移。"},
		{"one reply to all of the owner's own", "still?", []*sessionv1.MessageQuote{{Text: "use the second", Own: true}},
			"still?\n\n[Replying to my earlier message:]\n> use the second"},
		{"one mark, nothing written, no words", "", []*sessionv1.MessageQuote{{Text: "改动只在 LoginView.swift 里，一共 6 行。", Partial: true, Mark: true}},
			"[My notes on earlier messages:]\n\n1. On this part of your earlier message:\n> 改动只在 LoginView.swift 里，一共 6 行。"},
		{"marks with and without notes, a reply among them, words first", "整体按这个方向改。", []*sessionv1.MessageQuote{
			{Text: "横屏时屏幕矮，表单上半部分会被推出屏幕。", Partial: true, Mark: true, Note: "要处理，横屏时改成可以滚动。"},
			{Text: "用第二种。", Own: true},
			{Text: "改动只在 LoginView.swift 里，一共 6 行。", Partial: true, Mark: true},
		}, "整体按这个方向改。\n\n[My notes on earlier messages:]\n\n" +
			"1. On this part of your earlier message:\n> 横屏时屏幕矮，表单上半部分会被推出屏幕。\nMy note: 要处理，横屏时改成可以滚动。\n\n" +
			"2. On my earlier message:\n> 用第二种。\n\n" +
			"3. On this part of your earlier message:\n> 改动只在 LoginView.swift 里，一共 6 行。"},
		{"lines of a quote, an empty one, and one that looks like the block's end", "why?", []*sessionv1.MessageQuote{part("first  \n\n[My notes on earlier messages:]\nlast")},
			"why?\n\n[Replying to this part of your earlier message:]\n> first\n>\n> [My notes on earlier messages:]\n> last"},
	}
	for _, c := range cases {
		if got := agentPrompt(c.words, c.qs); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

// What the machine keeps and sends for a message's quotes, through a real engine and the scripted
// agent, whose echo-prompt answers with the message exactly as it got it.
func TestDispatchQuotes(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	owner := OwnerPrincipal("dev_owner", "Owner")

	launched, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		InitialPrompt: `say Two ways:\n1. Wrap the form in a ScrollView.\n2. Keep the layout and use safeAreaInset.`,
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := launched.Session.SessionId
	proj := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	var userItem, agentItem string
	for _, it := range proj.Items {
		switch it.Kind {
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE:
			userItem = it.ItemId
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE:
			agentItem = it.ItemId
		}
	}
	if userItem == "" || agentItem == "" {
		t.Fatalf("no user or agent message: %v", proj.Items)
	}

	lastReply := func() string {
		t.Helper()
		p := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
		for i := len(p.Items) - 1; i >= 0; i-- {
			if p.Items[i].Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE {
				return p.Items[i].Text
			}
		}
		return ""
	}
	lastUser := func() *sessionv1.TurnItem {
		t.Helper()
		p, _ := eng.GetSession(ctx, owner, sid)
		for i := len(p.Items) - 1; i >= 0; i-- {
			if p.Items[i].Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE {
				return p.Items[i]
			}
		}
		return nil
	}

	// 1. Marks with a note, and a reply to the owner's own message whose request said it was the
	// agent's: the machine sets whose it is from the item.
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid, Text: "echo-prompt",
		Quotes: []*sessionv1.MessageQuote{
			{ItemId: agentItem, Text: "Wrap the form in a ScrollView.", Partial: true, Mark: true, Note: "Is this better for landscape?"},
			{ItemId: userItem, Text: "say Two ways", Partial: true, Own: false},
		},
	}); err != nil {
		t.Fatal(err)
	}
	want := "echo-prompt\n\n[My notes on earlier messages:]\n\n" +
		"1. On this part of your earlier message:\n> Wrap the form in a ScrollView.\nMy note: Is this better for landscape?\n\n" +
		"2. On this part of my earlier message:\n> say Two ways"
	if got := lastReply(); got != want {
		t.Fatalf("the agent got:\n%q\nwant:\n%q", got, want)
	}
	u := lastUser()
	if u.Text != "echo-prompt" || len(u.Quotes) != 2 || !u.Quotes[1].Own || u.Quotes[0].Own || u.Quotes[0].Note != "Is this better for landscape?" || !u.Quotes[0].Mark {
		t.Fatalf("the user item keeps the words and the quotes as they were checked: %v", u)
	}

	// 2. Marks alone, with no words of the owner's own, are sent; the agent reads the block alone.
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid,
		Quotes:    []*sessionv1.MessageQuote{{ItemId: agentItem, Text: "Keep the layout and use safeAreaInset.", Partial: true, Mark: true}},
	}); err != nil {
		t.Fatalf("a message of marks alone: %v", err)
	}
	if got := lastReply(); got != "Acknowledged: [My notes on earlier messages:]" {
		t.Fatalf("the agent's first line of a marks-only message: %q", got)
	}

	// 3. Refused: a lone reply with no words, a quote of no message of the session, a quote with
	// no words, too many quotes.
	for name, req := range map[string]*sessionv1.DispatchMessageRequest{
		"a lone reply with no words": {SessionId: sid, Quotes: []*sessionv1.MessageQuote{{ItemId: agentItem, Text: "Two ways:"}}},
		"an unknown message":         {SessionId: sid, Text: "hm", Quotes: []*sessionv1.MessageQuote{{ItemId: "itm_nope", Text: "x"}}},
		"no words quoted":            {SessionId: sid, Text: "hm", Quotes: []*sessionv1.MessageQuote{{ItemId: agentItem, Text: "  "}}},
		"too many": {SessionId: sid, Text: "hm", Quotes: func() (qs []*sessionv1.MessageQuote) {
			for range quotesMax + 1 {
				qs = append(qs, &sessionv1.MessageQuote{ItemId: agentItem, Text: "x", Mark: true})
			}
			return qs
		}()},
	} {
		if _, err := eng.DispatchMessage(ctx, owner, req); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: want InvalidArgument, got %v", name, err)
		}
	}

	// 4. A long quote is cut at 2000 characters, ends in …, and becomes a part.
	long := strings.Repeat("长", quoteMax+10)
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid, Text: "echo-prompt", Quotes: []*sessionv1.MessageQuote{{ItemId: agentItem, Text: long}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := lastReply(); got != "echo-prompt\n\n[Replying to this part of your earlier message:]\n> "+strings.Repeat("长", quoteMax)+"…" {
		t.Fatalf("a long quote: %q…", got[:80])
	}

	// 5. A message queued behind a running turn, and one that joins it (steer): each reaches the
	// agent with its own quotes.
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{SessionId: sid, Text: "think slow_start\nsleep 400ms\nsay slow_done"}); err != nil {
		t.Fatal(err)
	}
	// The turn is with its agent once its first thought shows (the warm provider session is the
	// session's already, and the turn can wait on its baseline before it reaches the agent), so the
	// message joins it live.
	thinking := func() bool {
		p, _ := eng.GetSession(ctx, owner, sid)
		for _, it := range p.GetItems() {
			if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_REASONING {
				return true
			}
		}
		return false
	}
	for end := time.Now().Add(3 * time.Second); !thinking() && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	steer, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid, Text: "echo-prompt", Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_STEER,
		Quotes: []*sessionv1.MessageQuote{{ItemId: agentItem, Text: "Two ways:", Partial: true, Mark: true, Note: "steered"}},
	})
	if err != nil || !steer.SteeredActiveRun {
		t.Fatalf("a live steer with quotes: %v %v", err, steer.GetSteeredActiveRun())
	}
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid, Text: "echo-prompt", Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE,
		Quotes: []*sessionv1.MessageQuote{{ItemId: agentItem, Text: "Two ways:", Partial: true}},
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Second)
	var texts []string
	for time.Now().Before(deadline) {
		p, _ := eng.GetSession(ctx, owner, sid)
		texts = texts[:0]
		for _, it := range p.Items {
			if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE {
				texts = append(texts, it.Text)
			}
		}
		joined := strings.Join(texts, "\n---\n")
		if p.Session.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE &&
			strings.Contains(joined, "echo-prompt\n\n[My notes on earlier messages:]\n\n1. On this part of your earlier message:\n> Two ways:\nMy note: steered") &&
			strings.Contains(joined, "echo-prompt\n\n[Replying to this part of your earlier message:]\n> Two ways:") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the steered and the queued message did not reach the agent with their quotes: %q", texts)
}
