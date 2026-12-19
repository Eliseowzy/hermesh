package e2e

import (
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
	"unicode/utf16"
)

// fakeTelegram is a Telegram Bot API server with one bot, for hermeshd's Telegram adapter to talk
// to (HERMESH_TELEGRAM_API): it serves getUpdates from a queue the test fills, as people write to
// the bot, and keeps what the bot sends.
type fakeTelegram struct {
	t   *testing.T
	srv *httptest.Server
	bot tgUser

	mu         sync.Mutex
	updates    []map[string]any
	nextUpd    int64
	nextMsg    int64
	wake       chan struct{}
	sent       []tgSent
	answers    []string          // answerCallbackQuery texts, in order
	topicEdits []tgTopicEdit     // editForumTopic calls, in order
	members    map[string]bool   // "<chat>:<user>" in a group
	files      map[string][]byte // file_id → content
}

type tgTopicEdit struct {
	Chat   int64
	Thread int64
	Name   string
}

type tgUser struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	Username  string `json:"username,omitempty"`
}

type tgChat struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title,omitempty"`
	First string `json:"first_name,omitempty"`
}

// tgSent is a message the bot sent, as it is now (edits change it).
type tgSent struct {
	Method  string
	Chat    int64
	ID      int64
	Text    string // without the HTML
	HTML    string
	Thread  int64
	ReplyTo int64
	Buttons []tgButton
	Edits   int
	File    string // a document's or photo's name
}

type tgButton struct{ Text, Data string }

func newFakeTelegram(t *testing.T) *fakeTelegram {
	f := &fakeTelegram{
		t:       t,
		bot:     tgUser{ID: 7000, IsBot: true, FirstName: "Her", Username: "her_test_bot"},
		nextUpd: 1,
		nextMsg: 500,
		wake:    make(chan struct{}),
		members: map[string]bool{},
		files:   map[string][]byte{},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTelegram) URL() string { return f.srv.URL }

var tgRoute = regexp.MustCompile(`^/bot([^/]+)/([A-Za-z]+)$`)
var tgFileRoute = regexp.MustCompile(`^/file/bot([^/]+)/(.+)$`)

func (f *fakeTelegram) serve(w http.ResponseWriter, r *http.Request) {
	if m := tgFileRoute.FindStringSubmatch(r.URL.Path); m != nil {
		f.mu.Lock()
		b, ok := f.files[m[2]]
		f.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
		return
	}
	m := tgRoute.FindStringSubmatch(r.URL.Path)
	if m == nil {
		http.NotFound(w, r)
		return
	}
	// A token is the bot's id and a secret: another bot's, or none, is refused as Telegram does.
	if !strings.HasPrefix(m[1], fmt.Sprintf("%d:", f.bot.ID)) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 401, "description": "Unauthorized"})
		return
	}
	p := params(r)
	ok := func(result any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}
	switch m[2] {
	case "getMe":
		ok(map[string]any{"id": f.bot.ID, "is_bot": true, "first_name": f.bot.FirstName, "username": f.bot.Username,
			"can_join_groups": true, "can_read_all_group_messages": true, "supports_inline_queries": false})
	case "deleteWebhook", "setMessageReaction":
		ok(true)
	case "getUpdates":
		ok(f.poll(p))
	case "sendMessage", "sendDocument", "sendPhoto":
		ok(f.send(m[2], p, r))
	case "editMessageText", "editMessageReplyMarkup":
		ok(f.edit(p))
	case "editForumTopic":
		f.mu.Lock()
		f.topicEdits = append(f.topicEdits, tgTopicEdit{
			Chat:   num(p["chat_id"]),
			Thread: num(p["message_thread_id"]),
			Name:   str(p["name"]),
		})
		f.mu.Unlock()
		ok(true)
	case "answerCallbackQuery":
		f.mu.Lock()
		f.answers = append(f.answers, str(p["text"]))
		f.mu.Unlock()
		ok(true)
	case "getChatMember":
		f.mu.Lock()
		in := f.members[str(p["chat_id"])+":"+str(p["user_id"])]
		f.mu.Unlock()
		status := "left"
		if in {
			status = "member"
		}
		uid, _ := strconv.ParseInt(str(p["user_id"]), 10, 64)
		ok(map[string]any{"status": status, "user": map[string]any{"id": uid, "is_bot": false, "first_name": "x"}})
	case "getFile":
		id := str(p["file_id"])
		ok(map[string]any{"file_id": id, "file_unique_id": id, "file_path": id})
	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, `{"ok":false,"error_code":400,"description":"Bad Request: method %s is not in the fake"}`, m[2])
	}
}

// params are a call's parameters, from JSON, a form or a multipart form.
func params(r *http.Request) map[string]any {
	out := map[string]any{}
	ct := r.Header.Get("Content-Type")
	switch {
	case strings.HasPrefix(ct, "application/json"):
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &out)
	case strings.HasPrefix(ct, "multipart/form-data"):
		if r.ParseMultipartForm(64<<20) == nil {
			for k, v := range r.MultipartForm.Value {
				out[k] = v[0]
			}
			for k, v := range r.MultipartForm.File {
				out[k+".filename"] = v[0].Filename
			}
		}
	default:
		r.ParseForm()
		for k, v := range r.Form {
			out[k] = v[0]
		}
	}
	for _, k := range []string{"reply_markup", "reply_parameters", "allowed_updates"} {
		if s, ok := out[k].(string); ok {
			var v any
			if json.Unmarshal([]byte(s), &v) == nil {
				out[k] = v
			}
		}
	}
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

func (f *fakeTelegram) poll(p map[string]any) []map[string]any {
	offset := num(p["offset"])
	timeout := time.Duration(num(p["timeout"])) * time.Second
	deadline := time.Now().Add(timeout)
	for {
		f.mu.Lock()
		var out []map[string]any
		for _, u := range f.updates {
			if num(u["update_id"]) >= offset {
				out = append(out, u)
			}
		}
		// What the bot confirmed (an offset past it) is gone, as on Telegram.
		kept := f.updates[:0]
		for _, u := range f.updates {
			if num(u["update_id"]) >= offset {
				kept = append(kept, u)
			}
		}
		f.updates = kept
		wake := f.wake
		f.mu.Unlock()
		if len(out) > 0 || time.Now().After(deadline) {
			if out == nil {
				out = []map[string]any{}
			}
			return out
		}
		select {
		case <-wake:
		case <-time.After(time.Until(deadline)):
		}
	}
}

func (f *fakeTelegram) push(u map[string]any) {
	f.mu.Lock()
	u["update_id"] = f.nextUpd
	f.nextUpd++
	f.updates = append(f.updates, u)
	close(f.wake)
	f.wake = make(chan struct{})
	f.mu.Unlock()
}

var tags = regexp.MustCompile(`<[^>]+>`)

func plain(html string) string {
	s := tags.ReplaceAllString(html, "")
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&", "&quot;", `"`, "&#39;", "'").Replace(s)
}

func buttons(markup any) []tgButton {
	m, _ := markup.(map[string]any)
	rows, _ := m["inline_keyboard"].([]any)
	var out []tgButton
	for _, row := range rows {
		cells, _ := row.([]any)
		for _, c := range cells {
			b, _ := c.(map[string]any)
			out = append(out, tgButton{Text: str(b["text"]), Data: str(b["callback_data"])})
		}
	}
	return out
}

func (f *fakeTelegram) send(method string, p map[string]any, r *http.Request) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	chat := num(p["chat_id"])
	f.nextMsg++
	html := str(p["text"])
	if method != "sendMessage" {
		html = str(p["caption"])
	}
	s := &tgSent{Method: method, Chat: chat, ID: f.nextMsg, HTML: html, Text: plain(html), Thread: num(p["message_thread_id"]), Buttons: buttons(p["reply_markup"])}
	if rp, ok := p["reply_parameters"].(map[string]any); ok {
		s.ReplyTo = num(rp["message_id"])
	} else if p["reply_to_message_id"] != nil {
		s.ReplyTo = num(p["reply_to_message_id"])
	}
	if method == "sendDocument" {
		s.File = str(p["document.filename"])
	}
	if method == "sendPhoto" {
		s.File = str(p["photo.filename"])
	}
	f.sent = append(f.sent, *s)
	return map[string]any{"message_id": s.ID, "date": time.Now().Unix(), "chat": map[string]any{"id": chat, "type": chatType(chat)}, "text": s.Text,
		"from": f.bot}
}

func chatType(id int64) string {
	if id < 0 {
		return "supergroup"
	}
	return "private"
}

func (f *fakeTelegram) edit(p map[string]any) any {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := str(p["chat_id"]) + ":" + str(p["message_id"])
	i := -1
	for j := range f.sent {
		if fmt.Sprintf("%d:%d", f.sent[j].Chat, f.sent[j].ID) == key {
			i = j
		}
	}
	if i < 0 {
		return map[string]any{}
	}
	if p["text"] != nil {
		f.sent[i].HTML = str(p["text"])
		f.sent[i].Text = plain(f.sent[i].HTML)
	}
	f.sent[i].Buttons = buttons(p["reply_markup"])
	f.sent[i].Edits++
	return map[string]any{"message_id": f.sent[i].ID, "date": time.Now().Unix(), "chat": map[string]any{"id": f.sent[i].Chat, "type": chatType(f.sent[i].Chat)}, "text": f.sent[i].Text}
}

// Sent are the messages the bot sent, as they are now.
func (f *fakeTelegram) Sent() []tgSent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]tgSent(nil), f.sent...)
}

// SentTo are those in one chat.
func (f *fakeTelegram) SentTo(chat int64) []tgSent {
	var out []tgSent
	for _, s := range f.Sent() {
		if s.Chat == chat {
			out = append(out, s)
		}
	}
	return out
}

// Find is the first message in chat whose text has want; nil when none.
func (f *fakeTelegram) Find(chat int64, want string) *tgSent {
	for _, s := range f.SentTo(chat) {
		if strings.Contains(s.Text, want) {
			return &s
		}
	}
	return nil
}

func (f *fakeTelegram) Answers() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.answers...)
}

func (f *fakeTelegram) AddMember(chat int64, user int64) {
	f.mu.Lock()
	f.members[fmt.Sprintf("%d:%d", chat, user)] = true
	f.mu.Unlock()
}

// Say is someone writing in a chat; mention names the bot first (@her_test_bot …). It gives
// the message's id.
func (f *fakeTelegram) Say(chat tgChat, from tgUser, text string, mention bool, replyTo int64) int64 {
	f.mu.Lock()
	f.nextMsg++
	id := f.nextMsg
	f.mu.Unlock()
	msg := map[string]any{"message_id": id, "date": time.Now().Unix(), "chat": chat, "from": from, "text": text}
	if mention {
		at := "@" + f.bot.Username
		msg["text"] = at + " " + text
		msg["entities"] = []map[string]any{{"type": "mention", "offset": 0, "length": len(utf16.Encode([]rune(at)))}}
	}
	if replyTo != 0 {
		msg["reply_to_message"] = map[string]any{"message_id": replyTo, "date": time.Now().Unix(), "chat": chat, "from": f.bot, "text": "…"}
	}
	f.push(map[string]any{"message": msg})
	return id
}

func (f *fakeTelegram) TopicEdits() []tgTopicEdit {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]tgTopicEdit(nil), f.topicEdits...)
}

// SayInThread is someone writing in a private-chat thread or forum topic.
func (f *fakeTelegram) SayInThread(chat tgChat, from tgUser, thread int64, topicName, text string) int64 {
	f.mu.Lock()
	f.nextMsg++
	id := f.nextMsg
	f.mu.Unlock()
	msg := map[string]any{
		"message_id":        id,
		"message_thread_id": thread,
		"is_topic_message":  true,
		"date":              time.Now().Unix(),
		"chat":              chat,
		"from":              from,
		"text":              text,
	}
	if topicName != "" {
		msg["reply_to_message"] = map[string]any{
			"message_id":          thread,
			"date":                time.Now().Unix(),
			"chat":                chat,
			"from":                from,
			"forum_topic_created": map[string]any{"name": topicName},
		}
	}
	f.push(map[string]any{"message": msg})
	return id
}

// EditTopic simulates a user renaming a topic in Telegram (forum_topic_edited).
func (f *fakeTelegram) EditTopic(chat tgChat, from tgUser, thread int64, name string) {
	f.mu.Lock()
	f.nextMsg++
	id := f.nextMsg
	f.mu.Unlock()
	f.push(map[string]any{"message": map[string]any{
		"message_id":         id,
		"message_thread_id":  thread,
		"is_topic_message":   true,
		"date":               time.Now().Unix(),
		"chat":               chat,
		"from":               from,
		"forum_topic_edited": map[string]any{"name": name},
	}})
}

// AddBot is the bot added to a group by someone.
func (f *fakeTelegram) AddBot(chat tgChat, by tgUser) {
	f.push(map[string]any{"my_chat_member": map[string]any{
		"chat": chat, "from": by, "date": time.Now().Unix(),
		"old_chat_member": map[string]any{"user": f.bot, "status": "left"},
		"new_chat_member": map[string]any{"user": f.bot, "status": "member"},
	}})
}

// Press is someone pressing a button of a message the bot sent.
func (f *fakeTelegram) Press(chat tgChat, message int64, by tgUser, data string) {
	f.push(map[string]any{"callback_query": map[string]any{
		"id": strconv.FormatInt(time.Now().UnixNano(), 10), "from": by, "chat_instance": "ci", "data": data,
		"message": map[string]any{"message_id": message, "date": time.Now().Unix(), "chat": chat, "from": f.bot, "text": "…"},
	}})
}
