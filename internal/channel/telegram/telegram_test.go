package telegram

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/hermeshai/hermesh/internal/channel"
	"github.com/hermeshai/hermesh/internal/channel/channeltest"
)

func TestConformance(t *testing.T) {
	channeltest.Run(t, func(t *testing.T) channeltest.Harness { return newFake(t) })
}

func TestMarkdownToHTML(t *testing.T) {
	for _, tc := range []struct{ md, want string }{
		{"**好的**，马上", "<b>好的</b>，马上"},
		{"用 `a<b` 比较", "用 <code>a&lt;b</code> 比较"},
		{"# 标题\n正文", "<b>标题</b>\n正文"},
		{"- 一\n- 二", "• 一\n• 二"},
		{"看 [文档](https://example.com/a?b=1&c=2)", `看 <a href="https://example.com/a?b=1&amp;c=2">文档</a>`},
		{"*斜体* 和 snake_case_name", "<i>斜体</i> 和 snake_case_name"},
		{"~~删掉~~", "<s>删掉</s>"},
		{"> 引用\n下文", "<blockquote>引用</blockquote>\n下文"},
		{"```go\nif a < b {}\n```", `<pre><code class="language-go">if a &lt; b {}</code></pre>`},
		{"a & b <c>", "a &amp; b &lt;c&gt;"},
	} {
		got := split(tc.md, maxText)
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("%q → %q, want %q", tc.md, got, tc.want)
		}
	}
}

func TestLongTextSplitsBetweenBlocks(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 400; i++ {
		b.WriteString("这是第一段里比较长的一句话，用来把消息撑长。\n\n")
	}
	b.WriteString("```\n" + strings.Repeat("code line\n", 900) + "```\n")
	parts := split(b.String(), maxText)
	if len(parts) < 3 {
		t.Fatalf("%d parts", len(parts))
	}
	for i, p := range parts {
		if length(p) > maxText {
			t.Errorf("part %d is %d long", i, length(p))
		}
		if strings.Count(p, "<pre>") != strings.Count(p, "</pre>") {
			t.Errorf("part %d leaves a code block open", i)
		}
	}
}

func TestMentionsWrittenOut(t *testing.T) {
	text := "@her_test_bot 看看 Bob 的\n第二行"
	got, mentions := writeOut(text, []entity{
		{Type: "mention", Offset: 0, Length: 13},
		{Type: "text_mention", Offset: 17, Length: 3, User: &tgUser{ID: 5, FirstName: "Bob"}},
	}, "7000", "her_test_bot")
	if !mentions || got != "看看 @Bob 的\n第二行" {
		t.Fatalf("%q %v", got, mentions)
	}
	if got, m := writeOut("没有提到\n两行", nil, "7000", "her_test_bot"); m || got != "没有提到\n两行" {
		t.Fatalf("%q %v", got, m)
	}
	if got, m := writeOut("/status@her_test_bot", []entity{{Type: "bot_command", Offset: 0, Length: 20}}, "7000", "her_test_bot"); !m || got != "/status" {
		t.Fatalf("%q %v", got, m)
	}
}

type recordedReq struct {
	method string
	params map[string]any
}

func newRecordingServer(t *testing.T) (*httptest.Server, *Adapter, func() []recordedReq) {
	t.Helper()
	var mu sync.Mutex
	var reqs []recordedReq
	var nextID int64 = 100
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m := route.FindStringSubmatch(r.URL.Path)
		if m == nil {
			http.NotFound(w, r)
			return
		}
		method := m[2]
		p := params(r)
		mu.Lock()
		reqs = append(reqs, recordedReq{method: method, params: p})
		nextID++
		id := nextID
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"result": map[string]any{
				"message_id": id,
				"date":       1700000000,
				"chat":       map[string]any{"id": num(p["chat_id"])},
			},
		})
	}))
	t.Cleanup(srv.Close)
	ad := New(Config{Token: "7000:TEST", Base: srv.URL})
	return srv, ad, func() []recordedReq {
		mu.Lock()
		defer mu.Unlock()
		return append([]recordedReq(nil), reqs...)
	}
}

func TestSendPrivateThreadedModeAndForumTopics(t *testing.T) {
	_, ad, gotReqs := newRecordingServer(t)
	ctx := context.Background()

	dir := t.TempDir()
	docPath := filepath.Join(dir, "report.txt")
	if err := os.WriteFile(docPath, []byte("hello report"), 0o600); err != nil {
		t.Fatal(err)
	}
	photoPath := filepath.Join(dir, "chart.png")
	if err := os.WriteFile(photoPath, []byte("fakepng"), 0o600); err != nil {
		t.Fatal(err)
	}

	dmThread := channel.Place{ID: "1001", Kind: channel.DM, Name: "Alice", Thread: "42"}

	// 1. Plain sendMessage with buttons in private chat thread.
	if _, err := ad.Send(ctx, dmThread, channel.Out{
		Kind:    channel.Question,
		Text:    "choose one",
		Buttons: []channel.Button{{Label: "Yes", Token: "tok_yes"}},
	}); err != nil {
		t.Fatalf("send with buttons: %v", err)
	}

	// 2. Long text split across multiple sendMessage calls: every part must carry message_thread_id.
	longText := strings.Repeat("这是一段用于触发分片的长文本。\n\n", 320)
	if _, err := ad.Send(ctx, dmThread, channel.Out{Kind: channel.Reply, Text: longText}); err != nil {
		t.Fatalf("send split: %v", err)
	}

	// 3. sendDocument and sendPhoto in private chat thread.
	if _, err := ad.Send(ctx, dmThread, channel.Out{
		Kind:  channel.Reply,
		Text:  "see files",
		Files: []channel.OutFile{{Path: docPath, Name: "report.txt"}, {Path: photoPath, Name: "chart.png", Image: true}},
	}); err != nil {
		t.Fatalf("send files: %v", err)
	}

	// 4. Forum supergroup topic.
	forumTopic := channel.Place{ID: "-100500", Kind: channel.Group, Name: "Eng", Thread: "77"}
	if _, err := ad.Send(ctx, forumTopic, channel.Out{Kind: channel.Reply, Text: "topic reply"}); err != nil {
		t.Fatalf("send forum topic: %v", err)
	}

	// 5. Non-threaded control case & General topic sentinel ("1"): must omit message_thread_id.
	dmMain := channel.Place{ID: "1001", Kind: channel.DM, Name: "Alice"}
	if _, err := ad.Send(ctx, dmMain, channel.Out{Kind: channel.Reply, Text: "main chat"}); err != nil {
		t.Fatalf("send main: %v", err)
	}
	forumGeneral := channel.Place{ID: "-100500", Kind: channel.Group, Name: "Eng", Thread: "1"}
	if _, err := ad.Send(ctx, forumGeneral, channel.Out{Kind: channel.Reply, Text: "general"}); err != nil {
		t.Fatalf("send general: %v", err)
	}

	// 6. Invalid thread ID returns a permanent error.
	if _, err := ad.Send(ctx, channel.Place{ID: "1001", Kind: channel.DM, Thread: "not-a-number"}, channel.Out{Kind: channel.Reply, Text: "bad"}); !channel.IsPermanent(err) {
		t.Fatalf("expected permanent error for invalid thread id, got %v", err)
	}

	reqs := gotReqs()
	var splitCount, docCount, photoCount, forumCount, omittedCount int
	for _, rq := range reqs {
		tid, hasTID := rq.params["message_thread_id"]
		switch {
		case rq.method == "sendMessage" && str(rq.params["chat_id"]) == "1001" && str(rq.params["text"]) == "main chat":
			if hasTID {
				t.Errorf("non-threaded DM unexpectedly sent message_thread_id=%v", tid)
			}
			omittedCount++
		case rq.method == "sendMessage" && str(rq.params["chat_id"]) == "-100500" && str(rq.params["text"]) == "general":
			if hasTID {
				t.Errorf("General topic (thread=1) unexpectedly sent message_thread_id=%v", tid)
			}
			omittedCount++
		case rq.method == "sendMessage" && str(rq.params["chat_id"]) == "-100500":
			if str(tid) != "77" {
				t.Errorf("forum topic sendMessage got message_thread_id=%v, want 77", tid)
			}
			forumCount++
		case rq.method == "sendDocument":
			if str(tid) != "42" {
				t.Errorf("sendDocument got message_thread_id=%v, want 42", tid)
			}
			docCount++
		case rq.method == "sendPhoto":
			if str(tid) != "42" {
				t.Errorf("sendPhoto got message_thread_id=%v, want 42", tid)
			}
			photoCount++
		case rq.method == "sendMessage" && str(rq.params["chat_id"]) == "1001":
			if str(tid) != "42" {
				t.Errorf("threaded DM sendMessage got message_thread_id=%v, want 42 (text=%q)", tid, str(rq.params["text"]))
			}
			if strings.Contains(str(rq.params["text"]), "触发分片") {
				splitCount++
			}
		}
	}
	if splitCount < 2 {
		t.Errorf("expected split text across >=2 sendMessage calls, got %d", splitCount)
	}
	if docCount != 1 || photoCount != 1 || forumCount != 1 || omittedCount != 2 {
		t.Errorf("counts: doc=%d photo=%d forum=%d omitted=%d", docCount, photoCount, forumCount, omittedCount)
	}
}

type captureSink struct {
	msgs    []channel.Message
	clicks  []channel.Click
	updates []channel.PlaceUpdate
}

func (s *captureSink) Message(m channel.Message)          { s.msgs = append(s.msgs, m) }
func (s *captureSink) Click(c channel.Click) string       { s.clicks = append(s.clicks, c); return "" }
func (s *captureSink) Joined(channel.Joined)              {}
func (s *captureSink) Left(channel.Left)                  {}
func (s *captureSink) PlaceUpdated(u channel.PlaceUpdate) { s.updates = append(s.updates, u) }
func (s *captureSink) Status(channel.Status)              {}

func TestInboundThreadedMessagesAndCallbacks(t *testing.T) {
	_, ad, _ := newRecordingServer(t)
	ad.mu.Lock()
	ad.self = channel.Person{ID: "7000", Name: "Her"}
	ad.username = "her_test_bot"
	ad.mu.Unlock()

	sink := &captureSink{}
	ctx := context.Background()
	alice := &tgUser{ID: 1001, FirstName: "Alice"}
	bot := &tgUser{ID: 7000, IsBot: true, FirstName: "Her"}

	// 1. Private chat threaded message with topic title on reply_to_message.forum_topic_created.
	ad.handle(ctx, sink, update{Message: &tgMessage{
		MessageID:       10,
		MessageThreadID: 42,
		IsTopicMessage:  true,
		Date:            1700000001,
		Chat:            tgChat{ID: 1001, Type: "private", First: "Alice"},
		From:            alice,
		Text:            "hello thread",
		ReplyTo: &tgMessage{
			MessageID:         42,
			Chat:              tgChat{ID: 1001, Type: "private", First: "Alice"},
			From:              bot,
			ForumTopicCreated: &tgForumTopicCreated{Name: "Kyoto Trip"},
		},
	}})

	// 2. Private chat threaded message without is_topic_message flag (still treated as private thread).
	ad.handle(ctx, sink, update{Message: &tgMessage{
		MessageID:       11,
		MessageThreadID: 43,
		Date:            1700000002,
		Chat:            tgChat{ID: 1001, Type: "private", First: "Alice"},
		From:            alice,
		Text:            "second thread",
	}})

	// 3. Callback click inside a private chat thread.
	ad.handle(ctx, sink, update{CallbackQuery: &callbackQuery{
		ID:   "cb-1",
		From: alice,
		Data: "tok_yes",
		Message: &tgMessage{
			MessageID:       12,
			MessageThreadID: 42,
			Chat:            tgChat{ID: 1001, Type: "private", First: "Alice"},
			From:            bot,
		},
	}})

	// 4. Supergroup forum topic: carries Thread + ThreadName, ignores synthetic forum_topic_created ReplyToBot.
	ad.handle(ctx, sink, update{Message: &tgMessage{
		MessageID:       20,
		MessageThreadID: 77,
		IsTopicMessage:  true,
		Date:            1700000003,
		Chat:            tgChat{ID: -100500, Type: "supergroup", Title: "Eng"},
		From:            alice,
		Text:            "status?",
		ReplyTo: &tgMessage{
			MessageID:         77,
			Chat:              tgChat{ID: -100500, Type: "supergroup", Title: "Eng"},
			From:              bot,
			ForumTopicCreated: &tgForumTopicCreated{Name: "Deploy"},
		},
	}})

	// 5. Supergroup General topic (thread_id=1) -> Thread must be "".
	ad.handle(ctx, sink, update{Message: &tgMessage{
		MessageID:       21,
		MessageThreadID: 1,
		IsTopicMessage:  true,
		Date:            1700000004,
		Chat:            tgChat{ID: -100500, Type: "supergroup", Title: "Eng"},
		From:            alice,
		Text:            "in general",
	}})

	// 6. Non-forum supergroup plain reply carrying message_thread_id without is_topic_message -> Thread must be "".
	ad.handle(ctx, sink, update{Message: &tgMessage{
		MessageID:       22,
		MessageThreadID: 99,
		IsTopicMessage:  false,
		Date:            1700000005,
		Chat:            tgChat{ID: -100501, Type: "supergroup", Title: "PlainGroup"},
		From:            alice,
		Text:            "plain reply",
	}})

	if len(sink.msgs) != 5 {
		t.Fatalf("expected 5 messages, got %d", len(sink.msgs))
	}
	if p := sink.msgs[0].Place; p.Kind != channel.DM || p.ID != "1001" || p.Thread != "42" || p.ThreadName != "Kyoto Trip" {
		t.Errorf("msg[0].Place = %+v", p)
	}
	if sink.msgs[0].ReplyTo != "" || sink.msgs[0].ReplyToBot {
		t.Errorf("msg[0] should ignore forum_topic_created reply_to_message: ReplyTo=%q ReplyToBot=%v", sink.msgs[0].ReplyTo, sink.msgs[0].ReplyToBot)
	}
	if p := sink.msgs[1].Place; p.Kind != channel.DM || p.Thread != "43" {
		t.Errorf("msg[1].Place = %+v", p)
	}
	if len(sink.clicks) != 1 || sink.clicks[0].Place.Thread != "42" || sink.clicks[0].Place.ID != "1001" {
		t.Errorf("clicks = %+v", sink.clicks)
	}
	if p := sink.msgs[2].Place; p.Kind != channel.Group || p.ID != "-100500" || p.Thread != "77" || p.ThreadName != "Deploy" {
		t.Errorf("msg[2].Place = %+v", p)
	}
	if sink.msgs[2].ReplyTo != "" || sink.msgs[2].ReplyToBot {
		t.Errorf("msg[2] forum_topic_created should not trigger ReplyToBot: %+v", sink.msgs[2])
	}
	if p := sink.msgs[3].Place; p.Thread != "" {
		t.Errorf("General topic should have empty Thread, got %+v", p)
	}
	if p := sink.msgs[4].Place; p.Thread != "" {
		t.Errorf("non-forum supergroup reply should have empty Thread, got %+v", p)
	}
	groups, _ := ad.Groups(ctx)
	for _, g := range groups {
		if g.Thread != "" {
			t.Errorf("Adapter.Groups() should not store thread on group cache: %+v", g)
		}
	}
}

func TestTopicServiceMessagesAndRenameTopic(t *testing.T) {
	_, ad, getReqs := newRecordingServer(t)
	ad.mu.Lock()
	ad.self = channel.Person{ID: "7000", Name: "Her"}
	ad.username = "her_test_bot"
	ad.mu.Unlock()

	sink := &captureSink{}
	ctx := context.Background()
	alice := &tgUser{ID: 1001, FirstName: "Alice"}
	bot := &tgUser{ID: 7000, IsBot: true, FirstName: "Her"}

	// 1. forum_topic_created emits PlaceUpdated(Renamed=false) and is NOT forwarded as a chat message.
	ad.handle(ctx, sink, update{Message: &tgMessage{
		MessageID:         1,
		MessageThreadID:   42,
		IsTopicMessage:    true,
		Date:              1700000001,
		Chat:              tgChat{ID: 1001, Type: "private", First: "Alice"},
		From:              alice,
		ForumTopicCreated: &tgForumTopicCreated{Name: "新聊天"},
	}})

	// 2. forum_topic_edited from user emits PlaceUpdated(Renamed=true) and is NOT forwarded as a chat message.
	ad.handle(ctx, sink, update{Message: &tgMessage{
		MessageID:        2,
		MessageThreadID:  42,
		IsTopicMessage:   true,
		Date:             1700000002,
		Chat:             tgChat{ID: 1001, Type: "private", First: "Alice"},
		From:             alice,
		ForumTopicEdited: &tgForumTopicEdited{Name: "排查昨日报错日志"},
	}})

	// 3. forum_topic_edited from bot itself is ignored (prevents echo loop after editForumTopic).
	ad.handle(ctx, sink, update{Message: &tgMessage{
		MessageID:        3,
		MessageThreadID:  42,
		IsTopicMessage:   true,
		Date:             1700000003,
		Chat:             tgChat{ID: 1001, Type: "private", First: "Alice"},
		From:             bot,
		ForumTopicEdited: &tgForumTopicEdited{Name: "Echo Title"},
	}})

	// 4. Icon-only forum_topic_edited (empty Name) is ignored.
	ad.handle(ctx, sink, update{Message: &tgMessage{
		MessageID:        4,
		MessageThreadID:  42,
		IsTopicMessage:   true,
		Date:             1700000004,
		Chat:             tgChat{ID: 1001, Type: "private", First: "Alice"},
		From:             alice,
		ForumTopicEdited: &tgForumTopicEdited{},
	}})

	// 5. Empty non-text service message in DM is dropped instead of prompting Her.
	ad.handle(ctx, sink, update{Message: &tgMessage{
		MessageID:       5,
		MessageThreadID: 42,
		IsTopicMessage:  true,
		Date:            1700000005,
		Chat:            tgChat{ID: 1001, Type: "private", First: "Alice"},
		From:            alice,
	}})

	if len(sink.msgs) != 0 {
		t.Fatalf("service messages must not reach sink.Message, got %+v", sink.msgs)
	}
	if len(sink.updates) != 2 {
		t.Fatalf("expected 2 PlaceUpdates, got %+v", sink.updates)
	}
	if sink.updates[0].Renamed || sink.updates[0].Place.Thread != "42" || sink.updates[0].Place.ThreadName != "新聊天" {
		t.Errorf("update[0] = %+v", sink.updates[0])
	}
	if !sink.updates[1].Renamed || sink.updates[1].Place.Thread != "42" || sink.updates[1].Place.ThreadName != "排查昨日报错日志" {
		t.Errorf("update[1] = %+v", sink.updates[1])
	}

	// 6. RenameTopic calls editForumTopic with chat_id, message_thread_id, and name.
	if err := ad.RenameTopic(ctx, channel.Place{ID: "1001", Kind: channel.DM, Thread: "42"}, "  支付网关升级  "); err != nil {
		t.Fatalf("RenameTopic: %v", err)
	}
	reqs := getReqs()
	if len(reqs) != 1 || reqs[0].method != "editForumTopic" {
		t.Fatalf("reqs = %+v", reqs)
	}
	if num(reqs[0].params["chat_id"]) != 1001 || num(reqs[0].params["message_thread_id"]) != 42 || reqs[0].params["name"] != "支付网关升级" {
		t.Fatalf("editForumTopic params = %+v", reqs[0].params)
	}

	// 7. TOPIC_NOT_MODIFIED from Telegram is treated as success.
	notModSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":          false,
			"error_code":  400,
			"description": "Bad Request: TOPIC_NOT_MODIFIED",
		})
	}))
	defer notModSrv.Close()
	ad2 := New(Config{Token: "7000:TEST", Base: notModSrv.URL})
	if err := ad2.RenameTopic(ctx, channel.Place{ID: "1001", Kind: channel.DM, Thread: "42"}, "unchanged"); err != nil {
		t.Fatalf("TOPIC_NOT_MODIFIED should return nil, got %v", err)
	}
}
