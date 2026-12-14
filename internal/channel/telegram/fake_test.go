package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/hermeshai/hermesh/internal/channel"
	"github.com/hermeshai/hermesh/internal/channel/channeltest"
)

// fake is a Bot API server with one bot, which the conformance suite drives as Telegram would.
type fake struct {
	srv   *httptest.Server
	token string
	bot   tgUser

	mu       sync.Mutex
	updates  []map[string]any
	nextUpd  int64
	nextMsg  int64
	wake     chan struct{}
	people   map[string]tgUser // by name
	groups   map[string]int64  // by name
	members  map[string]bool   // "<chat>:<user>"
	files    map[string][]byte // by file id
	sent     map[string]map[string]any
	calls    []channeltest.Call
	limited  time.Duration
	revoked  bool
	dropping bool
	polls    map[net.Conn]bool // connections waiting in getUpdates
	// delivered are the updates confirmed, kept for Redeliver.
	delivered []map[string]any
}

var _ channeltest.Harness = (*fake)(nil)

func newFake(t *testing.T) *fake {
	f := &fake{
		token: "7000:TEST", bot: tgUser{ID: 7000, IsBot: true, FirstName: "Her", Username: "her_test_bot"},
		nextUpd: 1, nextMsg: 100, wake: make(chan struct{}),
		people: map[string]tgUser{}, groups: map[string]int64{}, members: map[string]bool{},
		files: map[string][]byte{}, sent: map[string]map[string]any{}, polls: map[net.Conn]bool{},
	}
	f.srv = httptest.NewUnstartedServer(http.HandlerFunc(f.serve))
	f.srv.Config.ConnState = func(c net.Conn, s http.ConnState) {
		if s == http.StateClosed || s == http.StateHijacked {
			f.mu.Lock()
			delete(f.polls, c)
			f.mu.Unlock()
		}
	}
	f.srv.Config.ConnContext = func(ctx context.Context, c net.Conn) context.Context { return context.WithValue(ctx, connKey, c) }
	f.srv.Start()
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) Adapter() channel.Adapter {
	return New(Config{Token: f.token, Base: f.srv.URL, PollTimeout: time.Second})
}

func (f *fake) Bot() channel.Person { return channel.Person{ID: "7000", Name: "Her"} }

func (f *fake) Person(name string) channel.Person {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.people[name]
	if !ok {
		u = tgUser{ID: int64(1000 + len(f.people)), FirstName: name}
		f.people[name] = u
	}
	return u.person()
}

func (f *fake) NewGroup(name string) channel.Place {
	f.mu.Lock()
	defer f.mu.Unlock()
	id, ok := f.groups[name]
	if !ok {
		id = -100500 - int64(len(f.groups))
		f.groups[name] = id
	}
	return channel.Place{ID: strconv.FormatInt(id, 10), Kind: channel.Group, Name: name}
}

func (f *fake) user(p channel.Person) tgUser {
	id, _ := strconv.ParseInt(p.ID, 10, 64)
	return tgUser{ID: id, FirstName: p.Name}
}

func (f *fake) chat(p channel.Place) tgChat {
	id, _ := strconv.ParseInt(p.ID, 10, 64)
	if p.Kind == channel.DM {
		return tgChat{ID: id, Type: "private", First: p.Name}
	}
	return tgChat{ID: id, Type: "supergroup", Title: p.Name}
}

func (f *fake) msgNum() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextMsg++
	return f.nextMsg
}

func (f *fake) DM(from channel.Person, text string) string {
	u := f.user(from)
	id := f.msgNum()
	f.push(map[string]any{"message": map[string]any{"message_id": id, "date": time.Now().Unix(),
		"chat": tgChat{ID: u.ID, Type: "private", First: u.FirstName}, "from": u, "text": text}})
	return msgID(u.ID, id)
}

func (f *fake) DMFile(from channel.Person, name string, data []byte, image bool) string {
	u := f.user(from)
	id := f.msgNum()
	fid := fmt.Sprintf("file-%d", id)
	f.mu.Lock()
	f.files[fid] = data
	f.mu.Unlock()
	m := map[string]any{"message_id": id, "date": time.Now().Unix(), "chat": tgChat{ID: u.ID, Type: "private", First: u.FirstName}, "from": u}
	if image {
		m["photo"] = []map[string]any{{"file_id": fid, "file_size": len(data)}}
	} else {
		m["document"] = map[string]any{"file_id": fid, "file_name": name, "file_size": len(data)}
	}
	f.push(map[string]any{"message": m})
	return msgID(u.ID, id)
}

func (f *fake) Group(group channel.Place, from channel.Person, text string, mention bool, others []channel.Person, replyTo string) string {
	c, u := f.chat(group), f.user(from)
	id := f.msgNum()
	var ents []map[string]any
	units := func(s string) int { return len(utf16.Encode([]rune(s))) }
	if mention {
		at := "@" + f.bot.Username
		ents = append(ents, map[string]any{"type": "mention", "offset": 0, "length": units(at)})
		text = at + " " + text
	}
	for _, o := range others {
		ents = append(ents, map[string]any{"type": "text_mention", "offset": units(text) + 1, "length": units(o.Name), "user": f.user(o)})
		text += " " + o.Name
	}
	m := map[string]any{"message_id": id, "date": time.Now().Unix(), "chat": c, "from": u, "text": text, "entities": ents}
	if replyTo != "" {
		chat, n, _ := splitID(replyTo)
		m["reply_to_message"] = map[string]any{"message_id": n, "date": time.Now().Unix(), "chat": tgChat{ID: chat, Type: c.Type, Title: c.Title}, "from": f.bot}
	}
	f.push(map[string]any{"message": m})
	return msgID(c.ID, id)
}

func (f *fake) Redeliver(id string) {
	f.mu.Lock()
	var again map[string]any
	for _, u := range append(append([]map[string]any(nil), f.delivered...), f.updates...) {
		if m, ok := u["message"].(map[string]any); ok {
			if msgID(m["chat"].(tgChat).ID, m["message_id"].(int64)) == id {
				again = map[string]any{"message": m}
			}
		}
	}
	f.mu.Unlock()
	if again != nil {
		f.push(again)
	}
}

func (f *fake) Click(place channel.Place, message string, by channel.Person, token string) {
	chat, n, _ := splitID(message)
	c := f.chat(place)
	c.ID = chat
	f.push(map[string]any{"callback_query": map[string]any{"id": fmt.Sprint(time.Now().UnixNano()), "from": f.user(by), "data": token,
		"message": map[string]any{"message_id": n, "date": time.Now().Unix(), "chat": c, "from": f.bot, "text": "…"}}})
}

func (f *fake) AddBot(group channel.Place, by channel.Person) {
	f.push(map[string]any{"my_chat_member": map[string]any{"chat": f.chat(group), "from": f.user(by), "date": time.Now().Unix(),
		"new_chat_member": map[string]any{"user": f.bot, "status": "member"}}})
}

func (f *fake) RemoveBot(group channel.Place) {
	f.push(map[string]any{"my_chat_member": map[string]any{"chat": f.chat(group), "from": f.bot, "date": time.Now().Unix(),
		"new_chat_member": map[string]any{"user": f.bot, "status": "left"}}})
}

func (f *fake) AddMember(group channel.Place, person channel.Person) {
	f.mu.Lock()
	f.members[group.ID+":"+person.ID] = true
	f.mu.Unlock()
}

// Drop closes the connections waiting in getUpdates, and the next one's too.
func (f *fake) Drop() {
	f.mu.Lock()
	f.dropping = true
	for c := range f.polls {
		c.Close()
		f.dropping = false
	}
	f.mu.Unlock()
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

func (f *fake) push(u map[string]any) {
	f.mu.Lock()
	u["update_id"] = f.nextUpd
	f.nextUpd++
	f.updates = append(f.updates, u)
	close(f.wake)
	f.wake = make(chan struct{})
	f.mu.Unlock()
}

var route = regexp.MustCompile(`^/bot([^/]+)/([A-Za-z]+)$`)
var fileRoute = regexp.MustCompile(`^/file/bot([^/]+)/(.+)$`)

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	fail := func(code int, desc string, extra map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		body := map[string]any{"ok": false, "error_code": code, "description": desc}
		for k, v := range extra {
			body[k] = v
		}
		json.NewEncoder(w).Encode(body)
	}
	if m := fileRoute.FindStringSubmatch(r.URL.Path); m != nil {
		f.mu.Lock()
		b, ok := f.files[m[2]]
		f.mu.Unlock()
		if !ok || m[1] != f.token {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
		return
	}
	m := route.FindStringSubmatch(r.URL.Path)
	if m == nil || m[1] != f.token {
		fail(404, "Not Found", nil)
		return
	}
	method := m[2]
	p := params(r)
	f.mu.Lock()
	revoked, limited := f.revoked, f.limited
	if limited > 0 && method != "getUpdates" {
		f.limited = 0
	}
	f.mu.Unlock()
	if revoked {
		fail(401, "Unauthorized", nil)
		return
	}
	if limited > 0 && method != "getUpdates" {
		fail(429, "Too Many Requests: retry later", map[string]any{"parameters": map[string]any{"retry_after": int(limited / time.Second)}})
		return
	}
	ok := func(result any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}
	switch method {
	case "getMe":
		ok(map[string]any{"id": f.bot.ID, "is_bot": true, "first_name": f.bot.FirstName, "username": f.bot.Username, "can_read_all_group_messages": false})
	case "deleteWebhook":
		ok(true)
	case "getUpdates":
		f.poll(w, r, p, ok)
	case "sendMessage", "sendDocument", "sendPhoto":
		ok(f.send(method, p))
	case "editMessageText":
		key := str(p["chat_id"]) + ":" + str(p["message_id"])
		f.mu.Lock()
		f.calls = append(f.calls, channeltest.Call{Op: "edit", Place: str(p["chat_id"]), Message: key, Text: plain(str(p["text"])), Buttons: tokens(p["reply_markup"])})
		f.mu.Unlock()
		ok(map[string]any{"message_id": num(p["message_id"]), "date": time.Now().Unix(), "chat": map[string]any{"id": num(p["chat_id"])}})
	case "setMessageReaction":
		rs, _ := p["reaction"].([]any)
		emoji := ""
		if len(rs) > 0 {
			emoji = str(rs[0].(map[string]any)["emoji"])
		}
		f.mu.Lock()
		f.calls = append(f.calls, channeltest.Call{Op: "react", Place: str(p["chat_id"]), Message: str(p["chat_id"]) + ":" + str(p["message_id"]), Reaction: emoji})
		f.mu.Unlock()
		ok(true)
	case "answerCallbackQuery":
		if t := str(p["text"]); t != "" {
			f.mu.Lock()
			f.calls = append(f.calls, channeltest.Call{Op: "note", Text: t})
			f.mu.Unlock()
		}
		ok(true)
	case "getChatMember":
		f.mu.Lock()
		in := f.members[str(p["chat_id"])+":"+str(p["user_id"])]
		f.mu.Unlock()
		if !in {
			fail(400, "Bad Request: user not found", nil)
			return
		}
		ok(map[string]any{"status": "member", "user": map[string]any{"id": num(p["user_id"])}})
	case "getFile":
		id := str(p["file_id"])
		f.mu.Lock()
		b, found := f.files[id]
		f.mu.Unlock()
		if !found {
			fail(400, "Bad Request: invalid file_id", nil)
			return
		}
		ok(map[string]any{"file_id": id, "file_size": len(b), "file_path": id})
	default:
		fail(400, "Bad Request: no method "+method+" in the fake", nil)
	}
}

// poll answers getUpdates: what is past the offset, or after waiting for something. Updates
// before the offset are confirmed, and gone; the ones handed out are kept for Redeliver.
func (f *fake) poll(w http.ResponseWriter, r *http.Request, p map[string]any, ok func(any)) {
	conn := r.Context().Value(connKey).(net.Conn)
	f.mu.Lock()
	if f.dropping {
		f.dropping = false
		f.mu.Unlock()
		conn.Close()
		return
	}
	f.polls[conn] = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		delete(f.polls, conn)
		f.mu.Unlock()
	}()
	offset := num(p["offset"])
	deadline := time.Now().Add(time.Duration(num(p["timeout"])) * time.Second)
	for {
		f.mu.Lock()
		kept := f.updates[:0]
		var out []map[string]any
		for _, u := range f.updates {
			if u["update_id"].(int64) >= offset {
				kept = append(kept, u)
				out = append(out, u)
			} else {
				f.delivered = append(f.delivered, u)
			}
		}
		f.updates = kept
		wake := f.wake
		f.mu.Unlock()
		if len(out) > 0 || time.Now().After(deadline) {
			if out == nil {
				out = []map[string]any{}
			}
			ok(out)
			return
		}
		select {
		case <-wake:
		case <-r.Context().Done():
			return
		case <-time.After(time.Until(deadline)):
		}
	}
}

type ctxKey struct{}

var connKey = ctxKey{}

func (f *fake) send(method string, p map[string]any) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextMsg++
	chat := num(p["chat_id"])
	text := str(p["text"])
	if method != "sendMessage" {
		text = str(p["caption"])
	}
	c := channeltest.Call{Op: "send", Place: str(p["chat_id"]), Message: msgID(chat, f.nextMsg), Text: plain(text), Buttons: tokens(p["reply_markup"])}
	if rp, ok := p["reply_parameters"].(map[string]any); ok {
		c.ReplyTo = msgID(chat, num(rp["message_id"]))
	}
	for _, field := range []string{"document", "photo"} {
		if name := str(p[field+".filename"]); name != "" {
			c.Files = append(c.Files, name)
		}
	}
	f.calls = append(f.calls, c)
	return map[string]any{"message_id": f.nextMsg, "date": time.Now().Unix(), "chat": map[string]any{"id": chat}, "from": f.bot}
}

// params are a call's parameters, from JSON or a multipart form.
func params(r *http.Request) map[string]any {
	out := map[string]any{}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if r.ParseMultipartForm(64<<20) == nil {
			for k, v := range r.MultipartForm.Value {
				out[k] = v[0]
			}
			for k, v := range r.MultipartForm.File {
				out[k+".filename"] = v[0].Filename
			}
		}
		if s, ok := out["reply_parameters"].(string); ok {
			var v any
			json.Unmarshal([]byte(s), &v)
			out["reply_parameters"] = v
		}
		return out
	}
	b, _ := io.ReadAll(r.Body)
	json.Unmarshal(b, &out)
	return out
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatInt(int64(x), 10)
	}
	return fmt.Sprint(v)
}

func num(v any) int64 {
	n, _ := strconv.ParseInt(str(v), 10, 64)
	return n
}

var tags = regexp.MustCompile(`<[^>]+>`)

func plain(h string) string {
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&", "&#34;", `"`, "&#39;", "'").Replace(tags.ReplaceAllString(h, ""))
}

func tokens(markup any) []string {
	m, _ := markup.(map[string]any)
	rows, _ := m["inline_keyboard"].([]any)
	var out []string
	for _, row := range rows {
		cells, _ := row.([]any)
		for _, c := range cells {
			out = append(out, str(c.(map[string]any)["callback_data"]))
		}
	}
	return out
}
