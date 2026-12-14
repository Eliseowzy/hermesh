package feishu

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/hermeshai/hermesh/internal/channel"
	"github.com/hermeshai/hermesh/internal/channel/channeltest"
)

// fake is Feishu's Open API and long connection for one app, which the conformance suite drives
// as the platform would.
type fake struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	token    int
	revoked  bool
	limited  time.Duration
	people   map[string]channel.Person  // by name
	groups   map[string]*fakeGroup      // by chat id
	files    map[string][]byte          // uploaded or received, by key
	names    map[string]string          // uploaded files' names, by key
	sentBy   map[string]bool            // the bot's messages
	buttons  map[string]json.RawMessage // a button's value, by its token
	events   []fakeEvent                // not yet answered
	conn     *websocket.Conn
	wake     chan struct{}
	calls    []channeltest.Call
	nextID   int
	eventLog map[string]fakeEvent // every event, by its message id, for Redeliver
	// fragments is how many frames each event is cut into.
	fragments int
	// history holds stored group messages per chat id (oldest first) for GET /open-apis/im/v1/messages.
	history        map[string][]map[string]any
	historyErrCode int
	membersErrCode int
	membersCalls   int
}

type fakeGroup struct {
	name    string
	bot     bool
	members map[string]string
}

type fakeEvent struct {
	id      string // the frame's message_id
	payload []byte
}

var _ channeltest.Harness = (*fake)(nil)

func newFake(t *testing.T) *fake {
	f := &fake{t: t, people: map[string]channel.Person{}, groups: map[string]*fakeGroup{}, files: map[string][]byte{},
		names: map[string]string{}, sentBy: map[string]bool{}, buttons: map[string]json.RawMessage{},
		wake: make(chan struct{}, 1), eventLog: map[string]fakeEvent{}, history: map[string][]map[string]any{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) Adapter() channel.Adapter {
	return New(Config{AppID: "cli_test", AppSecret: "secret", Brand: "feishu", OpenBase: f.srv.URL})
}

func (f *fake) Bot() channel.Person { return channel.Person{ID: "ou_bot", Name: "Her"} }

func (f *fake) Person(name string) channel.Person {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.people[name]
	if !ok {
		p = channel.Person{ID: fmt.Sprintf("ou_%d", 1000+len(f.people)), Name: name}
		f.people[name] = p
	}
	return p
}

func (f *fake) NewGroup(name string) channel.Place {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := fmt.Sprintf("oc_g%d", len(f.groups)+1)
	f.groups[id] = &fakeGroup{name: name, members: map[string]string{}}
	return channel.Place{ID: id, Kind: channel.Group, Name: name}
}

func (f *fake) id(prefix string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	return fmt.Sprintf("%s_%d", prefix, f.nextID)
}

// event queues an event for the app.
func (f *fake) event(kind string, ev any) fakeEvent {
	body, _ := json.Marshal(map[string]any{"schema": "2.0",
		"header": map[string]any{"event_id": f.id("ev"), "event_type": kind, "create_time": fmt.Sprint(time.Now().UnixMilli()), "app_id": "cli_test"},
		"event":  ev})
	e := fakeEvent{id: f.id("frame"), payload: body}
	f.mu.Lock()
	f.events = append(f.events, e)
	f.mu.Unlock()
	f.poke()
	return e
}

func (f *fake) poke() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

func (f *fake) message(chat, chatType string, from channel.Person, kind string, content any, mentions []map[string]any, parent string) string {
	id := f.id("om")
	raw, _ := json.Marshal(content)
	ev := map[string]any{
		"sender": map[string]any{"sender_id": map[string]any{"open_id": from.ID}, "sender_type": "user"},
		"message": map[string]any{"message_id": id, "parent_id": parent, "create_time": fmt.Sprint(time.Now().UnixMilli()), "chat_id": chat,
			"chat_type": chatType, "message_type": kind, "content": string(raw), "mentions": mentions},
	}
	e := f.event("im.message.receive_v1", ev)
	f.mu.Lock()
	f.eventLog[id] = e
	f.mu.Unlock()
	return id
}

func (f *fake) DM(from channel.Person, text string) string {
	return f.message("oc_p2p_"+from.ID, "p2p", from, "text", map[string]string{"text": text}, nil, "")
}

func (f *fake) DMFile(from channel.Person, name string, data []byte, image bool) string {
	key := f.id("file")
	f.mu.Lock()
	f.files[key] = data
	f.mu.Unlock()
	if image {
		return f.message("oc_p2p_"+from.ID, "p2p", from, "image", map[string]string{"image_key": key}, nil, "")
	}
	return f.message("oc_p2p_"+from.ID, "p2p", from, "file", map[string]string{"file_key": key, "file_name": name}, nil, "")
}

func (f *fake) Group(group channel.Place, from channel.Person, text string, mention bool, others []channel.Person, replyTo string) string {
	var mentions []map[string]any
	n := 0
	key := func() string { n++; return fmt.Sprintf("@_user_%d", n) }
	if mention {
		k := key()
		text = k + " " + text
		mentions = append(mentions, map[string]any{"key": k, "id": map[string]string{"open_id": "ou_bot"}, "name": "Her"})
	}
	for _, o := range others {
		k := key()
		text += " " + k
		mentions = append(mentions, map[string]any{"key": k, "id": map[string]string{"open_id": o.ID}, "name": o.Name})
	}
	f.mu.Lock()
	if g := f.groups[group.ID]; g != nil {
		g.members[from.ID] = from.Name
	}
	f.mu.Unlock()
	return f.message(group.ID, "group", from, "text", map[string]string{"text": text}, mentions, replyTo)
}

// Redeliver sends a message's event again, in a frame of its own, as the platform does when the
// first was not answered in time.
func (f *fake) Redeliver(id string) {
	frameID := f.id("frame")
	f.mu.Lock()
	if e, ok := f.eventLog[id]; ok {
		f.events = append(f.events, fakeEvent{id: frameID, payload: e.payload})
	}
	f.mu.Unlock()
	f.poke()
}

func (f *fake) Click(place channel.Place, message string, by channel.Person, token string) {
	f.mu.Lock()
	value := f.buttons[token]
	f.mu.Unlock()
	chat := place.ID
	if place.Kind == channel.DM {
		chat = "oc_p2p_" + place.ID
	}
	f.event("card.action.trigger", map[string]any{"operator": map[string]string{"open_id": by.ID},
		"action":  map[string]any{"tag": "button", "value": value},
		"context": map[string]string{"open_message_id": message, "open_chat_id": chat}})
}

func (f *fake) AddBot(group channel.Place, by channel.Person) {
	f.mu.Lock()
	g := f.groups[group.ID]
	g.bot = true
	g.members[by.ID] = by.Name
	f.mu.Unlock()
	f.event("im.chat.member.bot.added_v1", map[string]any{"chat_id": group.ID, "name": g.name, "operator_id": map[string]string{"open_id": by.ID}})
}

func (f *fake) RemoveBot(group channel.Place) {
	f.mu.Lock()
	g := f.groups[group.ID]
	g.bot = false
	f.mu.Unlock()
	f.event("im.chat.member.bot.deleted_v1", map[string]any{"chat_id": group.ID, "name": g.name})
}

func (f *fake) AddMember(group channel.Place, person channel.Person) {
	f.mu.Lock()
	f.groups[group.ID].members[person.ID] = person.Name
	f.mu.Unlock()
}

func (f *fake) Drop() {
	f.mu.Lock()
	c := f.conn
	f.conn = nil
	f.mu.Unlock()
	if c != nil {
		c.CloseNow()
	}
}

func (f *fake) RateLimit(after time.Duration) {
	f.mu.Lock()
	f.limited = after
	f.mu.Unlock()
}

func (f *fake) Revoke() {
	f.mu.Lock()
	f.revoked = true
	f.mu.Unlock()
}

func (f *fake) Calls() []channeltest.Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]channeltest.Call(nil), f.calls...)
}

func (f *fake) record(c channeltest.Call) {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
}

// The Open API.

var (
	msgPath      = regexp.MustCompile(`^/open-apis/im/v1/messages/([^/]+)$`)
	replyPath    = regexp.MustCompile(`^/open-apis/im/v1/messages/([^/]+)/reply$`)
	reactPath    = regexp.MustCompile(`^/open-apis/im/v1/messages/([^/]+)/reactions$`)
	resourcePath = regexp.MustCompile(`^/open-apis/im/v1/messages/([^/]+)/resources/([^/]+)$`)
	chatPath     = regexp.MustCompile(`^/open-apis/im/v1/chats/([^/]+)$`)
	membersPath  = regexp.MustCompile(`^/open-apis/im/v1/chats/([^/]+)/members$`)
)

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	reply := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
	ok := func(data any) { reply(200, map[string]any{"code": 0, "msg": "success", "data": data}) }
	p := r.URL.Path
	f.mu.Lock()
	revoked := f.revoked
	f.mu.Unlock()
	switch p {
	case "/open-apis/auth/v3/tenant_access_token/internal":
		if revoked {
			reply(400, map[string]any{"code": 10014, "msg": "app secret invalid"})
			return
		}
		f.mu.Lock()
		f.token++
		tok := fmt.Sprintf("t-%d", f.token)
		f.mu.Unlock()
		reply(200, map[string]any{"code": 0, "msg": "ok", "tenant_access_token": tok, "expire": 7200})
		return
	case "/callback/ws/endpoint":
		if revoked {
			reply(200, map[string]any{"code": 10014, "msg": "app secret invalid"})
			return
		}
		u := strings.Replace(f.srv.URL, "http", "ws", 1) + "/ws?service_id=7"
		reply(200, map[string]any{"code": 0, "data": map[string]any{"URL": u,
			"ClientConfig": map[string]any{"PingInterval": 120, "ReconnectInterval": 0, "ReconnectNonce": 0, "ReconnectCount": -1}}})
		return
	case "/ws":
		f.serveWS(w, r)
		return
	}
	// Everything else needs a token that works.
	f.mu.Lock()
	good := !revoked && r.Header.Get("Authorization") == fmt.Sprintf("Bearer t-%d", f.token)
	limited := f.limited
	f.limited = 0
	f.mu.Unlock()
	if !good {
		reply(400, map[string]any{"code": 99991663, "msg": "invalid access token"})
		return
	}
	if limited > 0 {
		w.Header().Set("x-ogw-ratelimit-reset", strconv.Itoa(int(limited/time.Second)))
		reply(429, map[string]any{"code": 99991400, "msg": "too many requests"})
		return
	}
	var body map[string]any
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &body)
	}
	switch {
	case p == "/open-apis/bot/v3/info":
		reply(200, map[string]any{"code": 0, "msg": "ok", "bot": map[string]any{"app_name": "Her", "open_id": "ou_bot", "activate_status": 2}})
	case p == "/open-apis/im/v1/messages" && r.Method == http.MethodGet:
		f.serveHistory(r, reply, ok)
	case p == "/open-apis/im/v1/messages" && r.Method == http.MethodPost:
		ok(f.send(r.URL.Query().Get("receive_id_type"), fmt.Sprint(body["receive_id"]), "", body))
	case replyPath.MatchString(p):
		to := replyPath.FindStringSubmatch(p)[1]
		ok(f.send("", "", to, body))
	case msgPath.MatchString(p) && r.Method == http.MethodPatch:
		id := msgPath.FindStringSubmatch(p)[1]
		text, buttons := f.readCard(fmt.Sprint(body["content"]))
		f.record(channeltest.Call{Op: "edit", Message: id, Text: text, Buttons: buttons})
		ok(map[string]any{})
	case msgPath.MatchString(p) && r.Method == http.MethodGet:
		id := msgPath.FindStringSubmatch(p)[1]
		f.mu.Lock()
		ours := f.sentBy[id]
		f.mu.Unlock()
		sender := map[string]any{"id": "ou_someone", "sender_type": "user"}
		if ours {
			sender = map[string]any{"id": "cli_test", "sender_type": "app"}
		}
		ok(map[string]any{"items": []any{map[string]any{"message_id": id, "sender": sender}}})
	case reactPath.MatchString(p):
		id := reactPath.FindStringSubmatch(p)[1]
		rt, _ := body["reaction_type"].(map[string]any)
		f.record(channeltest.Call{Op: "react", Message: id, Reaction: fmt.Sprint(rt["emoji_type"])})
		ok(map[string]any{"reaction_id": "r1"})
	case resourcePath.MatchString(p):
		key := resourcePath.FindStringSubmatch(p)[2]
		f.mu.Lock()
		b, found := f.files[key]
		f.mu.Unlock()
		if !found {
			reply(404, map[string]any{"code": 234003, "msg": "file not found"})
			return
		}
		w.Write(b)
	case p == "/open-apis/im/v1/files" || p == "/open-apis/im/v1/images":
		if err := r.ParseMultipartForm(64 << 20); err != nil {
			reply(400, map[string]any{"code": 234001, "msg": err.Error()})
			return
		}
		field := "file"
		if p == "/open-apis/im/v1/images" {
			field = "image"
		}
		fh := r.MultipartForm.File[field][0]
		file, _ := fh.Open()
		data, _ := io.ReadAll(file)
		key := f.id(field)
		f.mu.Lock()
		f.files[key], f.names[key] = data, fh.Filename
		f.mu.Unlock()
		ok(map[string]any{field + "_key": key})
	case p == "/open-apis/im/v1/chats":
		var items []any
		f.mu.Lock()
		for id, g := range f.groups {
			if g.bot {
				items = append(items, map[string]any{"chat_id": id, "name": g.name})
			}
		}
		f.mu.Unlock()
		ok(map[string]any{"items": items, "has_more": false})
	case membersPath.MatchString(p):
		id := membersPath.FindStringSubmatch(p)[1]
		f.mu.Lock()
		f.membersCalls++
		errCode := f.membersErrCode
		g := f.groups[id]
		var items []any
		if errCode == 0 && g != nil {
			for m, n := range g.members {
				items = append(items, map[string]any{"member_id": m, "name": n, "member_id_type": "open_id"})
			}
		}
		f.mu.Unlock()
		if errCode != 0 {
			reply(400, map[string]any{"code": errCode, "msg": "no permission"})
			return
		}
		ok(map[string]any{"items": items, "has_more": false})
	case chatPath.MatchString(p):
		id := chatPath.FindStringSubmatch(p)[1]
		f.mu.Lock()
		g := f.groups[id]
		f.mu.Unlock()
		if g == nil {
			reply(400, map[string]any{"code": 232011, "msg": "chat not found"})
			return
		}
		ok(map[string]any{"name": g.name, "chat_mode": "group"})
	default:
		reply(404, map[string]any{"code": 404, "msg": "not in the fake: " + r.Method + " " + p})
	}
}

func (f *fake) addHistory(chat string, item map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.history[chat] = append(f.history[chat], item)
}

func (f *fake) serveHistory(r *http.Request, reply func(int, any), ok func(any)) {
	q := r.URL.Query()
	if q.Get("container_id_type") != "chat" {
		reply(400, map[string]any{"code": 230001, "msg": "invalid container_id_type"})
		return
	}
	chat := q.Get("container_id")
	f.mu.Lock()
	errCode := f.historyErrCode
	all := append([]map[string]any(nil), f.history[chat]...)
	f.mu.Unlock()
	if errCode != 0 {
		reply(400, map[string]any{"code": errCode, "msg": "no permission"})
		return
	}
	var startSec, endSec int64
	if s := q.Get("start_time"); s != "" {
		startSec, _ = strconv.ParseInt(s, 10, 64)
	}
	if s := q.Get("end_time"); s != "" {
		endSec, _ = strconv.ParseInt(s, 10, 64)
	}
	// Filter and order newest first when ByCreateTimeDesc.
	filtered := make([]map[string]any, 0, len(all))
	for _, it := range all {
		ms, _ := strconv.ParseInt(fmt.Sprint(it["create_time"]), 10, 64)
		sec := ms / 1000
		if startSec > 0 && sec < startSec {
			continue
		}
		if endSec > 0 && sec > endSec {
			continue
		}
		filtered = append(filtered, it)
	}
	if q.Get("sort_type") == "ByCreateTimeDesc" {
		for i, j := 0, len(filtered)-1; i < j; i, j = i+1, j-1 {
			filtered[i], filtered[j] = filtered[j], filtered[i]
		}
	}
	pageSize := 20
	if ps, err := strconv.Atoi(q.Get("page_size")); err == nil && ps > 0 {
		pageSize = ps
	}
	offset := 0
	if tok := q.Get("page_token"); tok != "" {
		offset, _ = strconv.Atoi(tok)
	}
	if offset > len(filtered) {
		offset = len(filtered)
	}
	end := min(offset+pageSize, len(filtered))
	page := filtered[offset:end]
	hasMore := end < len(filtered)
	nextToken := ""
	if hasMore {
		nextToken = strconv.Itoa(end)
	}
	ok(map[string]any{"items": page, "has_more": hasMore, "page_token": nextToken})
}

func (f *fake) send(idType, to, replyTo string, body map[string]any) map[string]any {
	id := f.id("om")
	c := channeltest.Call{Op: "send", Message: id, ReplyTo: replyTo, Place: to}
	content := fmt.Sprint(body["content"])
	switch body["msg_type"] {
	case "interactive":
		if len(content) > 30*1024 {
			f.t.Errorf("a card of %d bytes, over the platform's 30 KB", len(content))
		}
		c.Text, c.Buttons = f.readCard(content)
	case "file", "image":
		var k map[string]string
		json.Unmarshal([]byte(content), &k)
		f.mu.Lock()
		c.Files = append(c.Files, f.names[k["file_key"]+k["image_key"]])
		f.mu.Unlock()
	}
	f.mu.Lock()
	f.sentBy[id] = true
	f.mu.Unlock()
	f.record(c)
	return map[string]any{"message_id": id}
}

var (
	markup = regexp.MustCompile(`\*\*|<font[^>]*>|</font>|~~`)
)

// readCard is a card's words as a person reads them, and its buttons' tokens; the buttons' values
// are kept for Click.
func (f *fake) readCard(content string) (string, []string) {
	var card struct {
		Header struct {
			Title struct {
				Content string `json:"content"`
			} `json:"title"`
		} `json:"header"`
		Body struct {
			Elements []json.RawMessage `json:"elements"`
		} `json:"body"`
	}
	if err := json.Unmarshal([]byte(content), &card); err != nil {
		f.t.Errorf("not a card: %v", err)
	}
	var text []string
	var tokens []string
	if card.Header.Title.Content != "" {
		text = append(text, card.Header.Title.Content)
	}
	var walk func(raw json.RawMessage)
	walk = func(raw json.RawMessage) {
		var el struct {
			Tag       string            `json:"tag"`
			Content   string            `json:"content"`
			Columns   []json.RawMessage `json:"columns"`
			Elements  []json.RawMessage `json:"elements"`
			Behaviors []struct {
				Value json.RawMessage `json:"value"`
			} `json:"behaviors"`
		}
		json.Unmarshal(raw, &el)
		switch el.Tag {
		case "markdown":
			text = append(text, markup.ReplaceAllString(el.Content, ""))
		case "button":
			for _, b := range el.Behaviors {
				var v struct {
					T string `json:"t"`
				}
				json.Unmarshal(b.Value, &v)
				tokens = append(tokens, v.T)
				f.mu.Lock()
				f.buttons[v.T] = b.Value
				f.mu.Unlock()
			}
		}
		for _, c := range append(el.Columns, el.Elements...) {
			walk(c)
		}
	}
	for _, e := range card.Body.Elements {
		walk(e)
	}
	return strings.Join(text, "\n"), tokens
}

// serveWS is the long connection: events go out as frames; each frame sent back answers one.
func (f *fake) serveWS(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	f.mu.Lock()
	if old := f.conn; old != nil {
		old.CloseNow()
	}
	f.conn = conn
	f.mu.Unlock()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	sent := map[string]bool{}
	go func() {
		defer cancel()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			fr, err := decodeFrame(data)
			if err != nil || fr.method == 0 {
				continue
			}
			var resp struct {
				Code int    `json:"code"`
				Data string `json:"data"`
			}
			json.Unmarshal(fr.payload, &resp)
			if resp.Data != "" {
				b, _ := base64.StdEncoding.DecodeString(resp.Data)
				var a struct {
					Toast struct {
						Content string `json:"content"`
					} `json:"toast"`
				}
				json.Unmarshal(b, &a)
				if a.Toast.Content != "" {
					f.record(channeltest.Call{Op: "note", Text: a.Toast.Content})
				}
			}
			// Answered: not sent again.
			id := fr.header("message_id")
			f.mu.Lock()
			for i, e := range f.events {
				if e.id == id {
					f.events = append(f.events[:i], f.events[i+1:]...)
					break
				}
			}
			f.mu.Unlock()
		}
	}()
	for {
		f.mu.Lock()
		var next []fakeEvent
		for _, e := range f.events {
			if !sent[e.id] {
				next = append(next, e)
			}
		}
		f.mu.Unlock()
		f.mu.Lock()
		n := max(f.fragments, 1)
		f.mu.Unlock()
		for _, e := range next {
			size := (len(e.payload) + n - 1) / n
			for i := range n {
				part := e.payload[min(i*size, len(e.payload)):min((i+1)*size, len(e.payload))]
				fr := frame{service: 7, method: 1, headers: [][2]string{{"type", "event"}, {"message_id", e.id}, {"sum", strconv.Itoa(n)}, {"seq", strconv.Itoa(i)}}, payload: part}
				if err := conn.Write(ctx, websocket.MessageBinary, encodeFrame(fr)); err != nil {
					return
				}
			}
			sent[e.id] = true
		}
		select {
		case <-ctx.Done():
			return
		case <-f.wake:
		case <-time.After(50 * time.Millisecond):
		}
	}
}
