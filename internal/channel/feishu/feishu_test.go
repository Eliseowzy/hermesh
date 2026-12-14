package feishu

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hermeshai/hermesh/internal/channel"
	"github.com/hermeshai/hermesh/internal/channel/channeltest"
)

func TestConformance(t *testing.T) {
	channeltest.Run(t, func(t *testing.T) channeltest.Harness { return newFake(t) })
}

func TestFramesRoundTrip(t *testing.T) {
	in := frame{seq: 7, logID: 9, service: 3, method: 1, headers: [][2]string{{"type", "event"}, {"message_id", "m1"}},
		typ: "t", payload: []byte(`{"a":1}`), logIDNew: "x"}
	out, err := decodeFrame(encodeFrame(in))
	if err != nil {
		t.Fatal(err)
	}
	if out.seq != 7 || out.logID != 9 || out.service != 3 || out.method != 1 || out.header("message_id") != "m1" ||
		out.header("type") != "event" || string(out.payload) != `{"a":1}` || out.logIDNew != "x" || out.typ != "t" {
		t.Fatalf("round trip: %+v", out)
	}
}

// An event the platform cuts into several frames arrives once, whole.
func TestAnEventInPieces(t *testing.T) {
	f := newFake(t)
	f.fragments = 3
	a := f.Adapter()
	rec := &channeltest.Recorder{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx, rec) }()
	t.Cleanup(func() { cancel(); <-done })
	channeltest.Eventually(t, "connected", func() bool { return rec.Last() == channel.Connected })
	alice := f.Person("Alice")
	text := strings.Repeat("一段比较长的消息，", 40)
	id := f.DM(alice, text)
	channeltest.Eventually(t, "the message", func() bool {
		for _, m := range rec.Snapshot().Messages {
			if m.ID == id {
				return m.Text == text
			}
		}
		return false
	})
	if n := len(rec.Snapshot().Messages); n != 1 {
		t.Fatalf("%d messages", n)
	}
}

func TestRichTextAndMentions(t *testing.T) {
	post := `{"title":"周报","content":[[{"tag":"at","user_id":"@_user_1","user_name":"Her"},{"tag":"text","text":" 看下 "},{"tag":"a","text":"文档","href":"https://example.com/d"},{"tag":"at","user_id":"@_user_2","user_name":"小周"}],[{"tag":"img","image_key":"img_1"}],[{"tag":"code_block","language":"go","text":"x := 1"}]]}`
	text, files := content("post", post, "om_1")
	text = writeOut(text, []mention{{Key: "@_user_1", ID: userID{OpenID: "ou_bot"}, Name: "Her"}, {Key: "@_user_2", ID: userID{OpenID: "ou_z"}, Name: "小周"}}, "ou_bot")
	want := "周报\n看下 文档 (https://example.com/d)@小周\n\n```go\nx := 1\n```"
	if text != want {
		t.Fatalf("post read as\n%q\nwant\n%q", text, want)
	}
	if len(files) != 1 || files[0].Key != "image:img_1" || !files[0].Image {
		t.Fatalf("files: %+v", files)
	}
	// The language key some clients wrap a post in.
	if text, _ := content("post", `{"zh_cn":{"title":"","content":[[{"tag":"text","text":"你好"}]]}}`, "om_2"); text != "你好" {
		t.Fatalf("zh_cn post: %q", text)
	}
	if text, files := content("file", `{"file_key":"f1","file_name":"报告.pdf"}`, "om_3"); text != "" || len(files) != 1 || files[0].Name != "报告.pdf" || files[0].Key != "file:f1" {
		t.Fatalf("file: %q %+v", text, files)
	}
	// Spaces the sender typed stay when nobody is mentioned.
	if got := writeOut("a  b\n\nc", nil, "ou_bot"); got != "a  b\n\nc" {
		t.Fatalf("plain text changed: %q", got)
	}
}

func TestLongCodeSplitsWithFences(t *testing.T) {
	md := "开头\n\n```go\n" + strings.Repeat("fmt.Println(\"一行代码\")\n", 2000) + "```\n\n结尾"
	parts := splitText(md, maxCard)
	if len(parts) < 2 {
		t.Fatalf("%d parts", len(parts))
	}
	var joined strings.Builder
	for i, p := range parts {
		if len(p) > maxCard {
			t.Fatalf("part %d is %d bytes", i, len(p))
		}
		if strings.Count(p, "```")%2 != 0 {
			t.Fatalf("part %d leaves a code block open", i)
		}
		joined.WriteString(p)
	}
	if strings.Count(joined.String(), "fmt.Println") != 2000 || !strings.HasSuffix(parts[len(parts)-1], "结尾") {
		t.Fatal("lines lost in the split")
	}
}

// accounts is the platform's registration endpoint, on both brands' hosts.
type accounts struct {
	mu    sync.Mutex
	polls []string // the host of each poll
	next  []map[string]any
	form  url.Values
}

func (s *accounts) client(t *testing.T) *http.Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		s.mu.Lock()
		defer s.mu.Unlock()
		var out map[string]any
		switch r.PostForm.Get("action") {
		case "init":
			out = map[string]any{"nonce": "n"}
		case "begin":
			s.form = r.PostForm
			out = map[string]any{"device_code": "dc", "user_code": "UC", "verification_uri": "https://open.feishu.cn/page/cli?x=1",
				"verification_uri_complete": "https://open.feishu.cn/page/cli?x=1&user_code=UC", "expires_in": 600, "interval": 1}
		case "poll":
			s.polls = append(s.polls, r.Header.Get("X-Host"))
			if r.PostForm.Get("device_code") != "dc" {
				w.WriteHeader(400)
				out = map[string]any{"error": "invalid_grant"}
				break
			}
			out = s.next[0]
			if len(s.next) > 1 {
				s.next = s.next[1:]
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if out["error"] != nil && out["error"] != "authorization_pending" {
			w.WriteHeader(400)
		}
		json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	to, _ := url.Parse(srv.URL)
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.Header.Set("X-Host", r.URL.Host)
		r.URL.Scheme, r.URL.Host = to.Scheme, to.Host
		return http.DefaultTransport.RoundTrip(r)
	})}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestScanningMakesAnApp(t *testing.T) {
	s := &accounts{next: []map[string]any{
		{"error": "authorization_pending"},
		{"client_id": "cli_new", "client_secret": "sec", "user_info": map[string]any{"open_id": "ou_owner", "name": "林", "tenant_brand": "feishu"}},
	}}
	ctx := context.Background()
	reg, err := Begin(ctx, RegisterConfig{Brand: "feishu", HTTP: s.client(t), Name: "Her", Desc: "Her 的飞书机器人"})
	if err != nil {
		t.Fatal(err)
	}
	if s.form.Get("archetype") != "PersonalAgent" || s.form.Get("auth_method") != "client_secret" || s.form.Get("request_user_info") != "open_id" {
		t.Fatalf("begin form: %v", s.form)
	}
	u, _ := url.Parse(reg.URL)
	q := u.Query()
	if q.Get("user_code") != "UC" || q.Get("from") != "sdk" || q.Get("name") != "Her" || q.Get("createOnly") != "true" {
		t.Fatalf("the code's URL: %s", reg.URL)
	}
	packed, err := base64.RawURLEncoding.DecodeString(q.Get("addons"))
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(zr)
	var addons struct {
		Scopes struct{ Tenant []string } `json:"scopes"`
		Events struct {
			Items struct{ Tenant []string } `json:"items"`
		} `json:"events"`
		Callbacks struct{ Items []string } `json:"callbacks"`
	}
	if err := json.Unmarshal(raw, &addons); err != nil {
		t.Fatal(err)
	}
	if len(addons.Scopes.Tenant) != len(scopes) || len(addons.Events.Items.Tenant) != 3 || addons.Callbacks.Items[0] != "card.action.trigger" {
		t.Fatalf("addons: %s", raw)
	}
	if time.Until(reg.Expires) < 9*time.Minute {
		t.Fatalf("expires %v", reg.Expires)
	}
	reg.Interval = 10 * time.Millisecond
	c, err := reg.Wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c != (Credentials{AppID: "cli_new", AppSecret: "sec", OwnerOpenID: "ou_owner", OwnerName: "林", Brand: "feishu"}) {
		t.Fatalf("credentials: %+v", c)
	}
}

// A scanner whose organization is on Lark is followed there.
func TestAScannerOnLark(t *testing.T) {
	s := &accounts{next: []map[string]any{
		{"error": "authorization_pending", "user_info": map[string]any{"tenant_brand": "lark"}},
		{"client_id": "cli_l", "client_secret": "sec", "user_info": map[string]any{"open_id": "ou_o", "tenant_brand": "lark"}},
	}}
	ctx := context.Background()
	reg, err := Begin(ctx, RegisterConfig{HTTP: s.client(t), Name: "Her"})
	if err != nil {
		t.Fatal(err)
	}
	reg.Interval = 10 * time.Millisecond
	c, err := reg.Wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c.Brand != "lark" || c.AppID != "cli_l" {
		t.Fatalf("credentials: %+v", c)
	}
	if strings.Join(s.polls, ",") != "accounts.feishu.cn,accounts.larksuite.com" {
		t.Fatalf("polled %v", s.polls)
	}
}

func TestARegistrationThatEnds(t *testing.T) {
	for _, tc := range []struct {
		answer string
		want   error
	}{{"expired_token", ErrExpired}, {"access_denied", ErrDenied}} {
		s := &accounts{next: []map[string]any{{"error": tc.answer}}}
		reg, err := Begin(context.Background(), RegisterConfig{HTTP: s.client(t)})
		if err != nil {
			t.Fatal(err)
		}
		reg.Interval = 10 * time.Millisecond
		if _, err := reg.Wait(context.Background()); !errors.Is(err, tc.want) {
			t.Fatalf("%s: %v", tc.answer, err)
		}
	}
	// Cancelled by whoever waits.
	s := &accounts{next: []map[string]any{{"error": "authorization_pending"}}}
	reg, err := Begin(context.Background(), RegisterConfig{HTTP: s.client(t)})
	if err != nil {
		t.Fatal(err)
	}
	reg.Interval = 10 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := reg.Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancelled: %v", err)
	}
}

// A card says what the hub sent: its title on top, the text greyed when muted, the buttons'
// tokens and place in their values.
func TestCards(t *testing.T) {
	var c struct {
		Config struct {
			UpdateMulti bool `json:"update_multi"`
		} `json:"config"`
		Header struct {
			Title    struct{ Content string } `json:"title"`
			Template string                   `json:"template"`
		} `json:"header"`
	}
	raw := card(channel.Out{Kind: channel.Approval, Title: "需要批准", Text: "删除 3 个文件",
		Buttons: []channel.Button{{Label: "允许", Token: "t1", Style: channel.Primary}}}, channel.Place{ID: "oc_1", Kind: channel.Group})
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatal(err)
	}
	if !c.Config.UpdateMulti || c.Header.Title.Content != "需要批准" || c.Header.Template != "orange" {
		t.Fatalf("card: %s", raw)
	}
	if !strings.Contains(raw, `"value":{"t":"t1","p":"oc_1"}`) || !strings.Contains(raw, "primary_filled") {
		t.Fatalf("button: %s", raw)
	}
	if muted := card(channel.Out{Kind: channel.Progress, Text: "已完成", Muted: true}, channel.Place{}); !strings.Contains(muted, "grey") {
		t.Fatalf("muted: %s", muted)
	}
}

func TestHistoryGroupMessagesPaginationAndOrdering(t *testing.T) {
	f := newFake(t)
	g := f.NewGroup("研发群")
	alice := f.Person("小周")
	bob := f.Person("王磊")
	f.AddMember(g, alice)
	f.AddMember(g, bob)

	base := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	f.addHistory(g.ID, map[string]any{
		"message_id":  "om_h1",
		"msg_type":    "text",
		"create_time": fmt.Sprint(base.UnixMilli()),
		"sender":      map[string]any{"id": alice.ID, "id_type": "open_id", "sender_type": "user"},
		"body":        map[string]any{"content": mustJSON(map[string]string{"text": "周三封板，周四灰度"})},
	})
	f.addHistory(g.ID, map[string]any{
		"message_id":  "om_h2",
		"msg_type":    "interactive",
		"create_time": fmt.Sprint(base.Add(time.Minute).UnixMilli()),
		"sender":      map[string]any{"id": "cli_test", "id_type": "app_id", "sender_type": "app"},
		"body":        map[string]any{"content": mustJSON(map[string]any{"title": "发版记录", "elements": [][]map[string]string{{{"tag": "text", "text": "已记录周三封板"}}}})},
	})
	f.addHistory(g.ID, map[string]any{
		"message_id":  "om_h3",
		"msg_type":    "text",
		"create_time": fmt.Sprint(base.Add(2 * time.Minute).UnixMilli()),
		"deleted":     true,
		"sender":      map[string]any{"id": bob.ID, "id_type": "open_id", "sender_type": "user"},
		"body":        map[string]any{"content": "{}"},
	})
	f.addHistory(g.ID, map[string]any{
		"message_id":  "om_h4",
		"msg_type":    "text",
		"create_time": fmt.Sprint(base.Add(3 * time.Minute).UnixMilli()),
		"parent_id":   "om_h1",
		"sender":      map[string]any{"id": bob.ID, "id_type": "open_id", "sender_type": "user"},
		"body":        map[string]any{"content": mustJSON(map[string]string{"text": "@_user_1 收到，我来跟进"})},
		"mentions":    []map[string]any{{"key": "@_user_1", "id": alice.ID, "name": alice.Name}},
	})

	ad := f.Adapter().(*Adapter)
	if _, err := ad.Check(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Page 1 (limit 2): newest 2 messages, returned oldest-first (om_h3 then om_h4).
	p1, err := ad.History(context.Background(), g, channel.HistoryQuery{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !p1.HasMore || p1.NextToken == "" || len(p1.Messages) != 2 {
		t.Fatalf("page 1: %+v", p1)
	}
	if p1.Messages[0].ID != "om_h3" || p1.Messages[0].Text != "[消息已撤回]" {
		t.Fatalf("msg 0: %+v", p1.Messages[0])
	}
	if p1.Messages[1].ID != "om_h4" || p1.Messages[1].From.Name != "王磊" || p1.Messages[1].Text != "@小周 收到，我来跟进" || p1.Messages[1].ReplyTo != "om_h1" {
		t.Fatalf("msg 1: %+v", p1.Messages[1])
	}

	// Page 2 using NextToken: older 2 messages (om_h1 then om_h2).
	p2, err := ad.History(context.Background(), g, channel.HistoryQuery{Limit: 2, PageToken: p1.NextToken})
	if err != nil {
		t.Fatal(err)
	}
	if p2.HasMore || len(p2.Messages) != 2 {
		t.Fatalf("page 2: %+v", p2)
	}
	if p2.Messages[0].ID != "om_h1" || p2.Messages[0].From.Name != "小周" || p2.Messages[0].Text != "周三封板，周四灰度" {
		t.Fatalf("page 2 msg 0: %+v", p2.Messages[0])
	}
	if p2.Messages[1].ID != "om_h2" || !p2.Messages[1].FromSelf || !strings.Contains(p2.Messages[1].Text, "已记录周三封板") {
		t.Fatalf("page 2 msg 1: %+v", p2.Messages[1])
	}
}

func TestHistoryMissingScopeAndDMRejection(t *testing.T) {
	f := newFake(t)
	g := f.NewGroup("研发群")
	ad := f.Adapter().(*Adapter)

	// Missing im:message.group_msg (99991672) degrades to ErrMissingScope + Permanent.
	f.mu.Lock()
	f.historyErrCode = 99991672
	f.mu.Unlock()
	_, err := ad.History(context.Background(), g, channel.HistoryQuery{Limit: 10})
	if !errors.Is(err, channel.ErrMissingScope) || !channel.IsPermanent(err) || !strings.Contains(err.Error(), "im:message.group_msg") {
		t.Fatalf("expected ErrMissingScope with hint, got: %v", err)
	}

	// Phase 1 rejects DM history requests.
	_, err = ad.History(context.Background(), channel.Place{ID: "ou_1", Kind: channel.DM}, channel.HistoryQuery{Limit: 10})
	if err == nil || !channel.IsPermanent(err) {
		t.Fatalf("expected permanent error for DM history, got: %v", err)
	}
}

func TestMembersListsCachesAndHandlesMissingScope(t *testing.T) {
	f := newFake(t)
	g := f.NewGroup("研发群")
	alice := f.Person("小周")
	bob := f.Person("王磊")
	f.AddMember(g, alice)
	f.AddMember(g, bob)

	ad := f.Adapter().(*Adapter)
	members, err := ad.Members(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != 2 || members[0].Name != "小周" || members[1].Name != "王磊" {
		t.Fatalf("members (expected sorted): %+v", members)
	}
	// Second call hits the 1-minute cache without hitting Feishu API again.
	if _, err := ad.Members(context.Background(), g); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	calls := f.membersCalls
	f.mu.Unlock()
	if calls != 1 {
		t.Fatalf("expected cached members lookup (1 API call), got %d", calls)
	}

	// Missing scope on a different group surfaces ErrMissingScope cleanly.
	g2 := f.NewGroup("新群")
	f.mu.Lock()
	f.membersErrCode = 99991672
	f.mu.Unlock()
	_, err = ad.Members(context.Background(), g2)
	if !errors.Is(err, channel.ErrMissingScope) || !channel.IsPermanent(err) {
		t.Fatalf("expected ErrMissingScope for members, got: %v", err)
	}
}
