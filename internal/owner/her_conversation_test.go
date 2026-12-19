package owner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	herv1 "github.com/hermeshai/hermesh/gen/go/hermesh/her/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
)

// herScript is a machine whose her answers each Open with the results the
// test gives for its setup's methods, then the test's notifications.
type herScript struct {
	herMachine // only HerOpen is called
	results    map[string]string
	notes      []*herv1.Notification
}

func (h *herScript) HerOpen(_ context.Context, req *herv1.OpenRequest, send func(*herv1.OpenEvent) error) error {
	op := &herv1.Opened{ConnectionId: "c1"}
	for _, r := range req.Setup {
		op.Responses = append(op.Responses, &herv1.Response{Result: []byte(h.results[r.Method])})
	}
	if err := send(&herv1.OpenEvent{Kind: &herv1.OpenEvent_Opened{Opened: op}}); err != nil {
		return err
	}
	for _, n := range h.notes {
		if err := send(&herv1.OpenEvent{Kind: &herv1.OpenEvent_Notification{Notification: n}}); err != nil {
			return err
		}
	}
	return nil
}

// scriptedOwner is an owner whose machine m_1 is h, its store in dir.
func scriptedOwner(t *testing.T, dir string, h *herScript) (*Device, *Owner) {
	t.Helper()
	d, err := Open(Config{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	o := d.owner()
	o.herReach = func(context.Context, string) (herMachine, error) { return h, nil }
	return d, o
}

// herFollow opens a her connection on m_1 with setup, as the Her entry
// does, and takes all it sends.
func herFollow(t *testing.T, o *Owner, setup ...*herv1.Request) {
	t.Helper()
	if err := o.HerOpen(context.Background(), "m_1", &herv1.OpenRequest{Setup: setup}, func(*herv1.OpenEvent) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

var herSubscribe = &herv1.Request{Method: "bots/subscribe"}

func herOpenBot(id string) *herv1.Request {
	return &herv1.Request{Method: "bots/open", Params: []byte(`{"bot_id":"` + id + `"}`)}
}

const (
	herBotJSON   = `{"id":"her","name":"Her","default":true,"avatar":{"kind":"mark"},"created_at":"2026-11-01T00:00:00Z"}`
	otherBotJSON = `{"id":"other","name":"Other","avatar":{"kind":"mark"},"created_at":"2026-11-01T00:00:00Z"}`
)

// Items of her's history, and the session events that add them.

func herUserMsg(id, text string) string {
	return fmt.Sprintf(`{"type":"message","message_id":%q,"message":{"role":"user","content":[{"type":"text","text":%q}],"ts":1}}`, id, text)
}

// herAssistantMsg is an assistant's message: its thinking, words for
// itself, and a call for each "id:tool".
func herAssistantMsg(id string, calls ...string) string {
	content := []string{`{"type":"thinking","text":"hmm"}`, `{"type":"text","text":"for myself"}`}
	for _, c := range calls {
		callID, tool, _ := strings.Cut(c, ":")
		content = append(content, fmt.Sprintf(`{"type":"tool_call","id":%q,"name":%q,"arguments":{"text":"to the owner"}}`, callID, tool))
	}
	return fmt.Sprintf(`{"type":"message","message_id":%q,"message":{"role":"assistant","content":[%s],"ts":2,"usage":{"input":1,"output":1}}}`, id, strings.Join(content, ","))
}

func herToolResult(callID string) string {
	return fmt.Sprintf(`{"type":"tool_result","call_id":%q,"result":{"tool_name":"t","content":[],"is_error":false}}`, callID)
}

func herTaskEnd(id, outcome string) string {
	return fmt.Sprintf(`{"type":"task_end","task_id":%q,"outcome":%q,"ts":3}`, id, outcome)
}

// herOpened is what bots/open answers with: the conversation conv, the end
// of its history, and a cursor to what came before.
func herOpened(conv string, lastSeq int, items ...string) string {
	return fmt.Sprintf(`{"session_id":%q,"snapshot":{"session":{"session_id":%q,"title":"Her"},"last_seq":%d,"transcript":{"items":[%s],"before":"earlier"},"usage":{"per_model":{}},"active_task":null}}`,
		conv, conv, lastSeq, strings.Join(items, ","))
}

// herSessionEvent is session/event on conv: the event's seq, its type and
// its other fields.
func herSessionEvent(conv string, seq int, typ, fields string) *herv1.Notification {
	if fields != "" {
		fields = "," + fields
	}
	return &herv1.Notification{Method: "session/event", Params: []byte(fmt.Sprintf(`{"session_id":%q,"event":{"seq":%d,"ts":9,"type":%q%s}}`, conv, seq, typ, fields))}
}

// herMessageEvent is message_completed for a message item.
func herMessageEvent(conv string, seq int, item string) *herv1.Notification {
	var it map[string]json.RawMessage
	json.Unmarshal([]byte(item), &it)
	return herSessionEvent(conv, seq, "message_completed", fmt.Sprintf(`"message_id":%s,"message":%s`, it["message_id"], it["message"]))
}

// keptOf is what GetHerConversation gives for m_1: Her's id and name, each
// item of Her's conversation ("user u1", "assistant a1 c1:send_to_user"
// with any other content's type, "result c1", "end t1 completed"), and the
// snapshot.
func keptOf(t *testing.T, d *Device) (bot string, items []string, snapshot map[string]json.RawMessage) {
	t.Helper()
	res, err := (&localService{d: d}).GetHerConversation(context.Background(), &localv1.GetHerConversationRequest{MachineId: "m_1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Bot) > 0 {
		var b struct{ ID, Name string }
		if err := json.Unmarshal(res.Bot, &b); err != nil {
			t.Fatal(err)
		}
		bot = b.ID + " " + b.Name
	}
	if len(res.Snapshot) == 0 {
		return bot, nil, nil
	}
	if err := json.Unmarshal(res.Snapshot, &snapshot); err != nil {
		t.Fatal(err)
	}
	var transcript struct {
		Items []struct {
			Type      string `json:"type"`
			MessageID string `json:"message_id"`
			CallID    string `json:"call_id"`
			TaskID    string `json:"task_id"`
			CardID    string `json:"card_id"`
			Outcome   string `json:"outcome"`
			Message   struct {
				Role    string `json:"role"`
				Content []struct{ Type, ID, Name string }
			} `json:"message"`
		} `json:"items"`
	}
	if err := json.Unmarshal(snapshot["transcript"], &transcript); err != nil {
		t.Fatal(err)
	}
	items = []string{}
	for _, it := range transcript.Items {
		switch {
		case it.Type == "message" && it.Message.Role == "assistant":
			s := "assistant " + it.MessageID
			for _, c := range it.Message.Content {
				if c.Type == "tool_call" {
					s += " " + c.ID + ":" + c.Name
				} else {
					s += " " + c.Type
				}
			}
			items = append(items, s)
		case it.Type == "message":
			items = append(items, it.Message.Role+" "+it.MessageID)
		case it.Type == "tool_result":
			items = append(items, "result "+it.CallID)
		case it.Type == "task_end":
			items = append(items, "end "+it.TaskID+" "+it.Outcome)
		case it.Type == "card_resolved":
			items = append(items, "card "+it.CardID+" "+it.Outcome)
		}
	}
	return bot, items, snapshot
}

// The Her entry's streams leave here Her, as bots/subscribe and
// bots/changed list the assistants, and the end of Her's conversation as
// the entry shows it: the owner's messages, Her's with only the calls that
// sent the owner something and their results, and how each task ended;
// none of her's own steps, no earlier history, nothing of another
// assistant. Events after the conversation opened add to it in order, as
// the entry's own view applies them; a restart keeps it.
func TestHerConversationKept(t *testing.T) {
	dir := t.TempDir()
	h := &herScript{results: map[string]string{"bots/subscribe": `{"bots":[` + otherBotJSON + `,` + herBotJSON + `]}`}}
	d, o := scriptedOwner(t, dir, h)
	if bot, items, _ := keptOf(t, d); bot != "" || items != nil {
		t.Fatalf("kept before anything was opened: %q %q", bot, items)
	}
	// Whose conversation it is can't be told before Her was listed.
	h.results["bots/open"] = herOpened("conv-her", 4, herUserMsg("u0", "too early"))
	herFollow(t, o, herOpenBot("her"))
	if bot, items, _ := keptOf(t, d); bot != "" || items != nil {
		t.Fatalf("kept before Her was listed: %q %q", bot, items)
	}

	herFollow(t, o, herSubscribe)
	h.results["bots/open"] = herOpened("conv-her", 4,
		herUserMsg("u1", "hello"),
		herAssistantMsg("a1", "c1:read_file", "c2:send_to_user"),
		herToolResult("c1"),
		herToolResult("c2"),
		herAssistantMsg("a2"), // her's own words, which the entry doesn't show
		herTaskEnd("t1", "completed"),
	)
	sent := `{"role":"assistant","content":[{"type":"tool_call","id":"c3","name":"send_to_user","arguments":{"text":"a routine"}},{"type":"tool_call","id":"c4","name":"manage_routine","arguments":{}}],"ts":5}`
	h.notes = []*herv1.Notification{
		herSessionEvent("conv-her", 4, "task_completed", `"task_id":"old","reason":"done","usage":{}`), // in the snapshot already
		herMessageEvent("conv-her", 5, herUserMsg("u2", "a routine, please")),
		herSessionEvent("conv-her", 6, "tool_started", `"call_id":"c3","name":"send_to_user"`),
		herSessionEvent("conv-her", 7, "message_completed", `"message_id":"a3","message":`+sent),
		herSessionEvent("conv-her", 8, "tool_completed", `"call_id":"c3","result":{"tool_name":"send_to_user","content":[],"is_error":false}`),
		herSessionEvent("conv-her", 9, "tool_completed", `"call_id":"c4","result":{"tool_name":"manage_routine","content":[],"is_error":false}`),
		herSessionEvent("conv-other", 10, "task_failed", `"task_id":"elsewhere","error":{"kind":"x","message":"x"}`), // another conversation's
		herSessionEvent("conv-her", 10, "task_failed", `"task_id":"t2","error":{"kind":"provider","message":"down"},"usage":{},"returned_input":[]`),
		{Method: "bots/changed", Params: []byte(`{"bots":[` + strings.Replace(herBotJSON, `"Her"`, `"Her 2"`, 1) + `]}`)},
	}
	herFollow(t, o, herOpenBot("her"))
	want := strings.Join([]string{"user u1", "assistant a1 c2:send_to_user", "result c2", "end t1 completed",
		"user u2", "assistant a3 c3:send_to_user c4:manage_routine", "result c3", "result c4", "end t2 failed"}, "|")
	bot, items, snapshot := keptOf(t, d)
	if bot != "her Her 2" || strings.Join(items, "|") != want {
		t.Fatalf("kept %q %q\nwant %s", bot, items, want)
	}
	var transcript struct {
		Before *string `json:"before"`
		Items  []struct {
			Error struct{ Message string }
			TS    int
		}
	}
	json.Unmarshal(snapshot["transcript"], &transcript)
	if string(snapshot["last_seq"]) != "10" || transcript.Before != nil || snapshot["active_task"] != nil || !strings.Contains(string(snapshot["session"]), `"conv-her"`) {
		t.Fatalf("snapshot: %s", snapshot)
	}
	if last := transcript.Items[len(transcript.Items)-1]; last.Error.Message != "down" || last.TS != 9 {
		t.Fatalf("the failed task's end: %+v", last)
	}

	// Another assistant's conversation leaves Her's as it was.
	h.notes = nil
	h.results["bots/open"] = herOpened("conv-other", 3, herUserMsg("x1", "not Her"))
	herFollow(t, o, herOpenBot("other"))
	if _, again, _ := keptOf(t, d); strings.Join(again, "|") != want {
		t.Fatalf("after another assistant's: %q", again)
	}

	d.Close()
	d, _ = scriptedOwner(t, dir, h)
	defer d.Close()
	if bot, again, _ := keptOf(t, d); bot != "her Her 2" || strings.Join(again, "|") != want {
		t.Fatalf("after a restart: %q %q", bot, again)
	}
}

// A conversation is kept to its last 100 messages, the owner's and Her's,
// with what came after the first of them; going back in it drops what came
// from where it went back to.
func TestHerConversationTrimmed(t *testing.T) {
	h := &herScript{results: map[string]string{"bots/subscribe": `{"bots":[` + herBotJSON + `]}`}}
	d, o := scriptedOwner(t, t.TempDir(), h)
	defer d.Close()
	herFollow(t, o, herSubscribe)
	var history []string
	for i := range 60 {
		history = append(history, herUserMsg(fmt.Sprint("u", i), "hi"), herAssistantMsg(fmt.Sprint("a", i), fmt.Sprint("c", i, ":send_to_user")),
			herToolResult(fmt.Sprint("c", i)), herTaskEnd(fmt.Sprint("t", i), "completed"))
	}
	h.results["bots/open"] = herOpened("conv-her", 240, history...)
	h.notes = []*herv1.Notification{herMessageEvent("conv-her", 241, herUserMsg("u60", "one more"))}
	herFollow(t, o, herOpenBot("her"))
	// 121 messages: a10 is the 100th from the end. It stays with its result
	// and task's end, then 49 exchanges of four items, then u60.
	_, items, _ := keptOf(t, d)
	if len(items) != 3+49*4+1 || items[0] != "assistant a10 c10:send_to_user" || items[1] != "result c10" || items[len(items)-1] != "user u60" {
		t.Fatalf("kept %d: %q … %q", len(items), items[:min(3, len(items))], items[len(items)-1])
	}

	h.notes = []*herv1.Notification{
		herSessionEvent("conv-her", 241, "session_rewound", `"message_id":"u58"`),
		herMessageEvent("conv-her", 242, herUserMsg("u58b", "said again")),
	}
	herFollow(t, o, herOpenBot("her"))
	_, items, _ = keptOf(t, d)
	if tail := strings.Join(items[len(items)-3:], "|"); tail != "result c57|end t57 completed|user u58b" {
		t.Fatalf("after going back: … %s", tail)
	}
	h.notes = []*herv1.Notification{herSessionEvent("conv-her", 241, "session_rewound", `"message_id":"long-gone"`)}
	herFollow(t, o, herOpenBot("her"))
	if _, items, snapshot := keptOf(t, d); len(items) != 0 || snapshot == nil {
		t.Fatalf("after going back past all that is kept: %q", items)
	}
}

// What is kept of a machine's Her goes when Her is turned off there, and
// when the machine is removed.
func TestHerConversationForgotten(t *testing.T) {
	h := &herScript{results: map[string]string{"bots/subscribe": `{"bots":[` + herBotJSON + `]}`, "bots/open": herOpened("conv-her", 1, herUserMsg("u1", "hello"))}}
	d, o := scriptedOwner(t, t.TempDir(), h)
	defer d.Close()
	keep := func() {
		t.Helper()
		herFollow(t, o, herSubscribe)
		herFollow(t, o, herOpenBot("her"))
		if bot, items, _ := keptOf(t, d); bot == "" || len(items) != 1 {
			t.Fatalf("not kept: %q %q", bot, items)
		}
	}
	status := func(her *machinev1.HerStatus) {
		o.withHer([]*localv1.Machine{{MachineId: "m_1", Status: &machinev1.MachineStatus{Her: her}}})
	}
	on := &machinev1.HerStatus{Enabled: true, Running: true, ModelReady: true}
	status(on)
	keep()
	status(on)
	status(&machinev1.HerStatus{Enabled: true, Running: true}) // the model's login expired
	if bot, _, _ := keptOf(t, d); bot == "" {
		t.Fatal("forgotten while Her is on")
	}
	status(&machinev1.HerStatus{Version: "0.3.0"})
	if bot, items, _ := keptOf(t, d); bot != "" || items != nil {
		t.Fatalf("Her turned off: %q %q", bot, items)
	}

	keep()
	o.forgetHer("m_1")
	if bot, items, _ := keptOf(t, d); bot != "" || items != nil {
		t.Fatalf("the machine removed: %q %q", bot, items)
	}
	if _, err := (&localService{d: d}).GetHerConversation(context.Background(), &localv1.GetHerConversationRequest{}); err == nil {
		t.Fatal("no machine: no error")
	}
}

// A secure card's end is kept, as her's history has it or as a
// card_changed says it live, so a device opening Her's conversation
// offline draws the card ended; its steps on the way aren't.
func TestHerConversationCardEnded(t *testing.T) {
	h := &herScript{results: map[string]string{"bots/subscribe": `{"bots":[` + herBotJSON + `]}`}}
	d, o := scriptedOwner(t, t.TempDir(), h)
	defer d.Close()
	herFollow(t, o, herSubscribe)
	h.results["bots/open"] = herOpened("conv-her", 4,
		herUserMsg("u1", "connect notion"),
		herAssistantMsg("a1", "c1:send_to_user"),
		herToolResult("c1"),
		`{"type":"card_resolved","card_id":"c_old","outcome":"declined","note":""}`,
	)
	h.notes = []*herv1.Notification{
		herSessionEvent("conv-her", 5, "card_changed", `"card_id":"c_new","state":"sign_in"`),
		herSessionEvent("conv-her", 6, "card_changed", `"card_id":"c_new","state":"done","note":"Notion connected: 14 tools"`),
	}
	herFollow(t, o, herOpenBot("her"))
	want := "user u1|assistant a1 c1:send_to_user|result c1|card c_old declined|card c_new done"
	_, items, snapshot := keptOf(t, d)
	if strings.Join(items, "|") != want {
		t.Fatalf("kept %q\nwant %s", items, want)
	}
	if !strings.Contains(string(snapshot["transcript"]), `"note":"Notion connected: 14 tools"`) {
		t.Fatalf("the card's note is not kept: %s", snapshot["transcript"])
	}
}

// herCalls is a machine whose her answers each Call with the result the
// test gives for its method.
type herCalls struct {
	herScript
	call map[string]string
}

func (h *herCalls) HerCall(_ context.Context, req *herv1.CallRequest) (*herv1.CallResponse, error) {
	r, ok := h.call[req.GetRequest().GetMethod()]
	if !ok {
		return &herv1.CallResponse{Response: &herv1.Response{Error: &herv1.Error{Code: -32601, Message: "no such method"}}}, nil
	}
	return &herv1.CallResponse{Response: &herv1.Response{Result: []byte(r)}}, nil
}

// The first page of the files Her sent, as deliveries/list answered it, is
// kept with her conversation and served with it (docs/her-deliverables.md
// §4.4): not a later page, a search or a filter, nor another assistant's;
// deliveries/seen moves its mark, never back; a restart keeps it, and
// forgetting the machine's Her forgets it.
func TestHerDeliveriesKept(t *testing.T) {
	dir := t.TempDir()
	h := &herCalls{herScript: herScript{results: map[string]string{"bots/subscribe": `{"bots":[` + herBotJSON + `,` + otherBotJSON + `]}`}}, call: map[string]string{}}
	d, err := Open(Config{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	o := d.owner()
	o.herReach = func(context.Context, string) (herMachine, error) { return h, nil }
	herFollow(t, o, herSubscribe)
	kept := func(d *Device) string {
		t.Helper()
		res, err := (&localService{d: d}).GetHerConversation(context.Background(), &localv1.GetHerConversationRequest{MachineId: "m_1"})
		if err != nil {
			t.Fatal(err)
		}
		return string(res.Deliveries)
	}
	call := func(method, params string) {
		t.Helper()
		if _, err := o.HerCall(context.Background(), "m_1", &herv1.CallRequest{Request: &herv1.Request{Method: method, Params: []byte(params)}}); err != nil {
			t.Fatal(err)
		}
	}
	const first = `{"files":[{"path":"/f/a.md","name":"a.md","kind":"doc","versions":[]}],"seen":2,"next":4}`
	h.call["deliveries/list"] = first
	call("deliveries/list", `{"bot_id":"her"}`)
	if got := kept(d); got != first {
		t.Fatalf("the first page: %s", got)
	}
	h.call["deliveries/list"] = `{"files":[],"seen":2}`
	for _, params := range []string{`{"bot_id":"her","before":4}`, `{"bot_id":"her","query":"a"}`, `{"bot_id":"her","kind":"image"}`, `{"bot_id":"her","media":false}`, `{"bot_id":"her","source":{"kind":"conversation"}}`, `{"bot_id":"other"}`} {
		call("deliveries/list", params)
		if got := kept(d); got != first {
			t.Fatalf("after %s: %s", params, got)
		}
	}
	h.call["deliveries/seen"] = `{}`
	call("deliveries/seen", `{"bot_id":"her","seq":5}`)
	call("deliveries/seen", `{"bot_id":"her","seq":3}`)
	var page struct {
		Seen  int `json:"seen"`
		Next  int `json:"next"`
		Files []struct {
			Name string `json:"name"`
		} `json:"files"`
	}
	if json.Unmarshal([]byte(kept(d)), &page); page.Seen != 5 || page.Next != 4 || len(page.Files) != 1 || page.Files[0].Name != "a.md" {
		t.Fatalf("seen up to 5, the rest as it was: %+v", page)
	}
	d.Close()
	d, err = Open(Config{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if !strings.Contains(kept(d), `"seen":5`) {
		t.Fatalf("after a restart: %s", kept(d))
	}
	if err := d.owner().st.dropHerKept("m_1"); err != nil || kept(d) != "" {
		t.Fatalf("forgotten with Her: %q %v", kept(d), err)
	}
}

func TestHerConversationIncrementalOpen(t *testing.T) {
	dir := t.TempDir()
	h := &herScript{results: map[string]string{
		"bots/subscribe": `{"bots":[` + herBotJSON + `]}`,
		"bots/open":      herOpened("conv-her", 4, herUserMsg("u1", "hello")),
	}}
	d, o := scriptedOwner(t, dir, h)
	herFollow(t, o, herSubscribe)
	herFollow(t, o, herOpenBot("her"))
	_, items, snap := keptOf(t, d)
	if strings.Join(items, "|") != "user u1" || string(snap["last_seq"]) != "4" {
		t.Fatalf("initial kept: %q seq=%s", items, snap["last_seq"])
	}
	d.Close()

	// Reopen from disk (fresh herFollower with nil conv) and receive an
	// incremental bots/open response carrying missed events plus a live event.
	u2 := `{"seq":5,"ts":9,"type":"message_completed","message_id":"u2","message":{"role":"user","content":[{"type":"text","text":"missed"}],"ts":5}}`
	a2 := `{"seq":6,"ts":9,"type":"message_completed","message_id":"a2","message":{"role":"assistant","content":[{"type":"tool_call","id":"c1","name":"send_to_user","arguments":{"text":"reply"}}],"ts":6}}`
	h2 := &herScript{
		results: map[string]string{
			"bots/open": fmt.Sprintf(`{"session_id":"conv-her","incremental":true,"resume_epoch":"ep1","last_seq":7,"events":[%s,%s]}`, u2, a2),
		},
		notes: []*herv1.Notification{
			herSessionEvent("conv-her", 8, "task_completed", `"task_id":"t1","reason":"done","usage":{}`),
		},
	}
	d, o = scriptedOwner(t, dir, h2)
	defer d.Close()
	herFollow(t, o, &herv1.Request{Method: "bots/open", Params: []byte(`{"bot_id":"her","session_id":"conv-her","resume_epoch":"ep1","after_seq":4}`)})

	_, items, snap = keptOf(t, d)
	want := "user u1|user u2|assistant a2 c1:send_to_user|end t1 completed"
	if strings.Join(items, "|") != want || string(snap["last_seq"]) != "8" {
		t.Fatalf("after incremental open: items=%q seq=%s, want %q seq=8", items, snap["last_seq"], want)
	}
}

func TestHerAnswerBudgetScalesWithHighRTT(t *testing.T) {
	if got := herAnswerBudget(herRemote{rtt: func() time.Duration { return 200 * time.Millisecond }}); got != 20*time.Second {
		t.Fatalf("normal 200ms RTT budget = %v, want 20s", got)
	}
	if got := herAnswerBudget(herRemote{rtt: func() time.Duration { return 3500 * time.Millisecond }}); got != 35*time.Second {
		t.Fatalf("high 3.5s RTT budget = %v, want 35s", got)
	}
	if got := herAnswerBudget(herRemote{rtt: func() time.Duration { return 9 * time.Second }}); got != 60*time.Second {
		t.Fatalf("extreme 9s RTT budget = %v, want 60s cap", got)
	}
}

func TestHerWaitingSettledByOpenEventsAndDelta(t *testing.T) {
	h := &herScript{results: map[string]string{"bots/subscribe": `{"bots":[` + herBotJSON + `]}`}}
	d, o := scriptedOwner(t, t.TempDir(), h)
	defer d.Close()

	seed := func(ids ...string) {
		t.Helper()
		for _, id := range ids {
			if err := o.st.addHerWaiting(&localv1.HerWaiting{
				Id:        id,
				MachineId: "m_1",
				BotId:     "her",
				Text:      "prompt " + id,
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	waitingIDs := func() string {
		t.Helper()
		list, err := o.st.herWaiting("m_1", "")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, w := range list {
			out = append(out, w.Id)
		}
		return strings.Join(out, "|")
	}

	// 1. Full bots/open snapshot settles both committed user messages and queued prompts,
	//    even before bots/subscribe has completed, while keeping unrelated waiting messages.
	seed("hw_snap_msg", "hw_snap_queued", "hw_inc_msg", "hw_live_queue", "hw_delta_msg", "hw_still_waiting")
	h.results["bots/open"] = fmt.Sprintf(
		`{"session_id":"conv-her","snapshot":{"session":{"session_id":"conv-her","title":"Her"},"last_seq":2,"transcript":{"items":[%s]},"queued":[{"id":"hw_snap_queued","preview":"queued"}]}}`,
		herUserMsg("hw_snap_msg", "delivered before timeout"),
	)
	herFollow(t, o, herOpenBot("her"))
	if got := waitingIDs(); got != "hw_inc_msg|hw_live_queue|hw_delta_msg|hw_still_waiting" {
		t.Fatalf("after full bots/open: got %q", got)
	}

	// 2. Incremental bots/open events settle missed user messages, and live session/event
	//    queue_changed settles prompts accepted into Her's input queue.
	herFollow(t, o, herSubscribe)
	incMsg := `{"seq":3,"ts":9,"type":"message_completed","message_id":"hw_inc_msg","message":{"role":"user","content":[{"type":"text","text":"inc"}],"ts":3}}`
	h.results["bots/open"] = fmt.Sprintf(`{"session_id":"conv-her","incremental":true,"resume_epoch":"ep1","last_seq":3,"events":[%s]}`, incMsg)
	h.notes = []*herv1.Notification{
		herSessionEvent("conv-her", 4, "queue_changed", `"queued":[{"id":"hw_live_queue","preview":"live queued"}]`),
	}
	herFollow(t, o, &herv1.Request{Method: "bots/open", Params: []byte(`{"bot_id":"her","session_id":"conv-her","resume_epoch":"ep1","after_seq":2}`)})
	if got := waitingIDs(); got != "hw_delta_msg|hw_still_waiting" {
		t.Fatalf("after incremental open + live queue_changed: got %q", got)
	}

	// 3. Relay encrypted delta sync (applyHerDelta) settles user messages confirmed in snapshot.
	deltaPlain := fmt.Sprintf(
		`{"bot":%s,"snapshot":{"session":{"session_id":"conv-her","title":"Her"},"last_seq":5,"transcript":{"items":[%s]}}}`,
		herBotJSON,
		herUserMsg("hw_delta_msg", "via delta"),
	)
	if !o.applyHerDelta("m_1", []byte(deltaPlain)) {
		t.Fatal("expected applyHerDelta to apply newer snapshot")
	}
	if got := waitingIDs(); got != "hw_still_waiting" {
		t.Fatalf("after applyHerDelta: got %q, want hw_still_waiting", got)
	}
}

func TestSetHerAssistantModeDefaultBotUpdatesKeptSnapshot(t *testing.T) {
	h := &herCalls{
		herScript: herScript{results: map[string]string{
			"bots/subscribe": `{"bots":[` + otherBotJSON + `,` + herBotJSON + `]}`,
			"bots/open":      `{"session_id":"conv-her","snapshot":{"session":{"session_id":"conv-her","title":"Her","permission_mode":"auto"},"last_seq":1,"transcript":{"items":[]}}}`,
		}},
		call: map[string]string{"session/op": `{}`},
	}
	d, o := scriptedOwner(t, t.TempDir(), &h.herScript)
	defer d.Close()
	o.herReach = func(context.Context, string) (herMachine, error) { return h, nil }

	// Seed kept snapshot first via subscribe + open.
	herFollow(t, o, herSubscribe)
	herFollow(t, o, herOpenBot("her"))

	if err := o.SetHerAssistantMode(context.Background(), "m_1", "", "bypass-permissions"); err != nil {
		t.Fatal(err)
	}
	res, err := (&localService{d: d}).GetHerConversation(context.Background(), &localv1.GetHerConversationRequest{MachineId: "m_1"})
	if err != nil {
		t.Fatal(err)
	}
	var snap struct {
		Session struct {
			PermissionMode string `json:"permission_mode"`
		} `json:"session"`
	}
	if err := json.Unmarshal(res.Snapshot, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Session.PermissionMode != "bypass-permissions" {
		t.Fatalf("expected kept snapshot permission_mode bypass-permissions, got %q", snap.Session.PermissionMode)
	}
}

func TestOtherConversationOpenDoesNotOverwriteKeptMainSnapshot(t *testing.T) {
	h := &herScript{results: map[string]string{
		"bots/subscribe": `{"bots":[` + herBotJSON + `]}`,
		"bots/open":      herOpened("conv-main", 2, herUserMsg("u_main", "主对话消息")),
	}}
	d, o := scriptedOwner(t, t.TempDir(), h)
	defer d.Close()

	// Seed Her's main conversation cache.
	herFollow(t, o, herSubscribe)
	herFollow(t, o, herOpenBot("her"))

	// Also seed a waiting message for a separate Telegram topic conversation to verify settlement still works.
	if err := o.st.addHerWaiting(&localv1.HerWaiting{
		Id: "hw_topic_1", MachineId: "m_1", BotId: "her", Conversation: "conv-topic-42", Text: "话题消息",
	}); err != nil {
		t.Fatal(err)
	}

	// Opening the non-main topic conversation must settle its waiting prompt without replacing herKept.
	h.results["bots/open"] = herOpened("conv-topic-42", 5, herUserMsg("hw_topic_1", "话题消息"))
	herFollow(t, o, &herv1.Request{Method: "bots/open", Params: []byte(`{"bot_id":"her","conversation":"conv-topic-42"}`)})

	res, err := (&localService{d: d}).GetHerConversation(context.Background(), &localv1.GetHerConversationRequest{MachineId: "m_1"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res.Snapshot), "主对话消息") || strings.Contains(string(res.Snapshot), "话题消息") {
		t.Fatalf("non-main conversation polluted herKept snapshot: %s", res.Snapshot)
	}
	list, err := o.st.herWaiting("m_1", "her")
	if err != nil || len(list) != 0 {
		t.Fatalf("expected hw_topic_1 settled on topic bots/open, remaining: %+v (%v)", list, err)
	}
}
