// Package feishu is Her's Feishu and Lark channel (docs/her-channels.md §6.6): an app's bot on
// the long connection, its messages sent as cards. It translates only; the hub decides.
package feishu

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hermeshai/hermesh/internal/channel"
)

// Config is an app's credentials and where its platform is.
type Config struct {
	AppID, AppSecret string
	// Brand is "feishu" (China) or "lark" (international).
	Brand string
	// OpenBase and AccountsBase are the platform's addresses; the brand's when empty.
	OpenBase, AccountsBase string
	HTTP                   *http.Client
	Logger                 *slog.Logger
}

func bases(brand string) (open, accounts string) {
	if brand == "lark" {
		return "https://open.larksuite.com", "https://accounts.larksuite.com"
	}
	return "https://open.feishu.cn", "https://accounts.feishu.cn"
}

const (
	maxCard   = 20 * 1024 // Markdown in one card; a card may be 30 KB in all
	maxFile   = 30 << 20  // a file the bot may upload
	maxImage  = 10 << 20  // an image the bot may upload
	namesFor  = time.Minute
	reaction  = "GLANCE" // the eyes looking, for 👀
	sentKept  = 4096     // the bot's own messages remembered, to tell a reply to one
	groupKept = 64       // groups whose names and members are remembered
)

// Adapter is one app's bot.
type Adapter struct {
	cfg  Config
	api  *client
	http *http.Client
	log  *slog.Logger

	mu      sync.Mutex
	self    channel.Person
	groups  map[string]*group // by chat id
	people  map[string]string // names by open id
	listed  time.Time         // when the groups were last listed
	sent    map[string]bool   // the bot's own messages
	sentLog []string
}

// group is what is known of a group: its name, and its members' names when listed.
type group struct {
	name    string
	members map[string]string
	at      time.Time
}

// New is the adapter of an app; Run connects it.
func New(cfg Config) *Adapter {
	if cfg.Brand == "" {
		cfg.Brand = "feishu"
	}
	open, accounts := bases(cfg.Brand)
	if cfg.OpenBase == "" {
		cfg.OpenBase = open
	}
	if cfg.AccountsBase == "" {
		cfg.AccountsBase = accounts
	}
	cfg.OpenBase = strings.TrimSuffix(cfg.OpenBase, "/")
	h := cfg.HTTP
	if h == nil {
		h = &http.Client{}
	}
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Adapter{
		cfg: cfg, http: h, log: log,
		api:    &client{base: cfg.OpenBase, appID: cfg.AppID, secret: cfg.AppSecret, http: h},
		groups: map[string]*group{}, people: map[string]string{}, sent: map[string]bool{},
	}
}

func (a *Adapter) Kind() string { return a.cfg.Brand }

func (a *Adapter) Capabilities() channel.Capabilities {
	return channel.Capabilities{Edit: true, Buttons: true, Quote: true, Reactions: true, Groups: true, MaxText: 24 * 1024, MaxFile: maxFile}
}

func (a *Adapter) Self() channel.Person {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.self
}

// Check asks who the bot is, which checks the credentials, without opening the long connection:
// a second one would take events from the one running.
func (a *Adapter) Check(ctx context.Context) (channel.Person, error) {
	var r struct {
		Bot struct {
			AppName        string `json:"app_name"`
			OpenID         string `json:"open_id"`
			ActivateStatus int    `json:"activate_status"`
		} `json:"bot"`
	}
	if err := a.api.call(ctx, http.MethodGet, "/open-apis/bot/v3/info", nil, &r); err != nil {
		var p *channel.Permanent
		if errors.As(err, &p) {
			return channel.Person{}, &errNotReady{Reason: "飞书拒绝了这个应用的机器人：" + p.Err.Error() + "。请确认应用已发布并开启了机器人能力。"}
		}
		return channel.Person{}, err
	}
	a.mu.Lock()
	a.self = channel.Person{ID: r.Bot.OpenID, Name: r.Bot.AppName}
	a.mu.Unlock()
	return a.Self(), nil
}

// The events the app subscribes to (register.go).

type userID struct {
	OpenID string `json:"open_id"`
}

type mention struct {
	Key  string `json:"key"`
	ID   userID `json:"id"`
	Name string `json:"name"`
}

type messageEvent struct {
	Sender struct {
		SenderID   userID `json:"sender_id"`
		SenderType string `json:"sender_type"`
	} `json:"sender"`
	Message struct {
		MessageID   string    `json:"message_id"`
		ParentID    string    `json:"parent_id"`
		CreateTime  string    `json:"create_time"`
		ChatID      string    `json:"chat_id"`
		ChatType    string    `json:"chat_type"`
		MessageType string    `json:"message_type"`
		Content     string    `json:"content"`
		Mentions    []mention `json:"mentions"`
	} `json:"message"`
}

type botMemberEvent struct {
	ChatID     string `json:"chat_id"`
	Name       string `json:"name"`
	OperatorID userID `json:"operator_id"`
}

type cardEvent struct {
	Operator userID `json:"operator"`
	Action   struct {
		Value json.RawMessage `json:"value"`
	} `json:"action"`
	Context struct {
		MessageID string `json:"open_message_id"`
		ChatID    string `json:"open_chat_id"`
	} `json:"context"`
}

// buttonValue is what a button carries back: its token, and the place it is in.
type buttonValue struct {
	Token string `json:"t"`
	Place string `json:"p"`
	DM    bool   `json:"dm,omitempty"`
}

// dispatch hands one event to the sink; what it returns is the answer to a card's callback.
func (a *Adapter) dispatch(ctx context.Context, sink channel.Sink, payload []byte) any {
	var env struct {
		Header struct {
			EventType string `json:"event_type"`
		} `json:"header"`
		Event json.RawMessage `json:"event"`
	}
	if json.Unmarshal(payload, &env) != nil {
		return nil
	}
	switch env.Header.EventType {
	case "im.message.receive_v1":
		var e messageEvent
		if json.Unmarshal(env.Event, &e) == nil && e.Message.MessageID != "" {
			sink.Message(a.message(ctx, e))
		}
	case "im.chat.member.bot.added_v1":
		var e botMemberEvent
		if json.Unmarshal(env.Event, &e) == nil {
			a.mu.Lock()
			a.groups[e.ChatID] = &group{name: e.Name}
			a.mu.Unlock()
			sink.Joined(channel.Joined{Place: channel.Place{ID: e.ChatID, Kind: channel.Group, Name: e.Name},
				By: channel.Person{ID: e.OperatorID.OpenID, Name: a.name(ctx, e.ChatID, e.OperatorID.OpenID)}})
		}
	case "im.chat.member.bot.deleted_v1":
		var e botMemberEvent
		if json.Unmarshal(env.Event, &e) == nil {
			a.mu.Lock()
			delete(a.groups, e.ChatID)
			a.mu.Unlock()
			sink.Left(channel.Left{Place: channel.Place{ID: e.ChatID, Kind: channel.Group, Name: e.Name}})
		}
	case "card.action.trigger":
		var e cardEvent
		if json.Unmarshal(env.Event, &e) != nil {
			return nil
		}
		var v buttonValue
		json.Unmarshal(e.Action.Value, &v)
		if v.Token == "" {
			return nil
		}
		place := channel.Place{ID: v.Place, Kind: channel.Group}
		if v.DM {
			place.Kind = channel.DM
		} else if place.ID == "" {
			place.ID = e.Context.ChatID
		}
		groupChat := ""
		if place.Kind == channel.Group {
			groupChat = place.ID
		}
		note := sink.Click(channel.Click{Place: place, Message: e.Context.MessageID, Token: v.Token,
			By: channel.Person{ID: e.Operator.OpenID, Name: a.name(ctx, groupChat, e.Operator.OpenID)}})
		if note != "" {
			return map[string]any{"toast": map[string]any{"type": "info", "content": note}}
		}
	}
	return nil
}

// message is a received message as the hub reads it.
func (a *Adapter) message(ctx context.Context, e messageEvent) channel.Message {
	m := e.Message
	from := e.Sender.SenderID.OpenID
	self := a.Self()
	out := channel.Message{ID: m.MessageID, From: channel.Person{ID: from}, FromSelf: from != "" && from == self.ID}
	if ms, err := strconv.ParseInt(m.CreateTime, 10, 64); err == nil {
		out.Time = time.UnixMilli(ms)
	} else {
		out.Time = time.Now()
	}
	if m.ChatType == "p2p" {
		out.Place = channel.Place{ID: from, Kind: channel.DM}
	} else {
		out.Place = channel.Place{ID: m.ChatID, Kind: channel.Group, Name: a.groupName(ctx, m.ChatID)}
	}
	for _, mn := range m.Mentions {
		if mn.ID.OpenID == self.ID && self.ID != "" {
			out.MentionsBot = true
		} else if mn.Name != "" {
			a.mu.Lock()
			a.people[mn.ID.OpenID] = mn.Name
			a.mu.Unlock()
		}
	}
	groupChat := ""
	if out.Place.Kind == channel.Group {
		groupChat = m.ChatID
	}
	out.From.Name = a.name(ctx, groupChat, from)
	if out.Place.Kind == channel.DM {
		out.Place.Name = out.From.Name
	}
	text, files := content(m.MessageType, m.Content, m.MessageID)
	out.Text, out.Files = writeOut(text, m.Mentions, self.ID), files
	if m.ParentID != "" {
		out.ReplyTo = m.ParentID
		out.ReplyToBot = a.isOurs(ctx, m.ParentID)
	}
	return out
}

// writeOut is a message's words with mentions written out: the bot's own taken out, anyone
// else's as @ and their name.
func writeOut(text string, mentions []mention, bot string) string {
	for _, mn := range mentions {
		with := "@" + mn.Name
		if mn.ID.OpenID == bot && bot != "" {
			with = ""
		}
		text = strings.ReplaceAll(text, mn.Key, with)
	}
	if len(mentions) > 0 {
		lines := strings.Split(text, "\n")
		for i, l := range lines {
			lines[i] = strings.Join(strings.Fields(l), " ")
		}
		text = strings.Join(lines, "\n")
	}
	return strings.TrimSpace(text)
}

// content is a message's words and files, by its type.
func content(kind, raw, id string) (string, []channel.File) {
	var c struct {
		Text     string          `json:"text"`
		Title    string          `json:"title"`
		Content  [][]postNode    `json:"content"`
		ImageKey string          `json:"image_key"`
		FileKey  string          `json:"file_key"`
		FileName string          `json:"file_name"`
		ZhCN     json.RawMessage `json:"zh_cn"`
		EnUS     json.RawMessage `json:"en_us"`
	}
	json.Unmarshal([]byte(raw), &c)
	switch kind {
	case "text":
		return c.Text, nil
	case "post":
		if c.Content == nil {
			for _, lang := range []json.RawMessage{c.ZhCN, c.EnUS} {
				if len(lang) > 0 {
					json.Unmarshal(lang, &c)
					break
				}
			}
		}
		var lines []string
		var files []channel.File
		if c.Title != "" {
			lines = append(lines, c.Title)
		}
		for _, row := range c.Content {
			var b strings.Builder
			for _, n := range row {
				switch n.Tag {
				case "text", "md":
					b.WriteString(n.Text)
				case "a":
					if n.Text != "" && n.Text != n.Href {
						b.WriteString(n.Text + " (" + n.Href + ")")
					} else {
						b.WriteString(n.Href)
					}
				case "at":
					if strings.HasPrefix(n.UserID, "@_") {
						b.WriteString(n.UserID)
					} else {
						b.WriteString("@" + n.UserName)
					}
				case "img":
					files = append(files, channel.File{Key: "image:" + n.ImageKey, Name: fmt.Sprintf("image-%d.png", len(files)+1), Image: true})
				case "media":
					files = append(files, channel.File{Key: "file:" + n.FileKey, Name: "video.mp4"})
				case "code_block":
					b.WriteString("```" + n.Language + "\n" + n.Text + "\n```")
				}
			}
			lines = append(lines, b.String())
		}
		return strings.Join(lines, "\n"), files
	case "image":
		return "", []channel.File{{Key: "image:" + c.ImageKey, Name: "image.png", Image: true}}
	case "file", "media":
		name := c.FileName
		if name == "" {
			name = "file"
		}
		return "", []channel.File{{Key: "file:" + c.FileKey, Name: name}}
	case "audio":
		return "", []channel.File{{Key: "file:" + c.FileKey, Name: "voice.opus"}}
	case "sticker":
		return "[表情]", nil
	case "interactive":
		if text := interactiveText(raw); text != "" {
			return text, nil
		}
		return "[卡片消息]", nil
	}
	return "", nil
}

// interactiveText extracts readable text from a Feishu interactive card's history representation,
// returning "" when none can be parsed so callers fall back to "[卡片消息]".
func interactiveText(raw string) string {
	var card struct {
		Title    string       `json:"title"`
		Elements [][]postNode `json:"elements"`
	}
	if json.Unmarshal([]byte(raw), &card) != nil {
		return ""
	}
	var lines []string
	if t := strings.TrimSpace(card.Title); t != "" {
		lines = append(lines, t)
	}
	for _, row := range card.Elements {
		var b strings.Builder
		for _, n := range row {
			switch n.Tag {
			case "text", "md", "lark_md":
				b.WriteString(n.Text)
			case "a":
				if n.Text != "" && n.Text != n.Href {
					b.WriteString(n.Text + " (" + n.Href + ")")
				} else {
					b.WriteString(n.Href)
				}
			case "at":
				if n.UserName != "" {
					b.WriteString("@" + n.UserName)
				}
			}
		}
		if s := strings.TrimSpace(b.String()); s != "" {
			lines = append(lines, s)
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

type postNode struct {
	Tag      string `json:"tag"`
	Text     string `json:"text"`
	Href     string `json:"href"`
	UserID   string `json:"user_id"`
	UserName string `json:"user_name"`
	ImageKey string `json:"image_key"`
	FileKey  string `json:"file_key"`
	Language string `json:"language"`
}

// remember notes a message as the bot's own.
func (a *Adapter) remember(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sent[id] {
		return
	}
	a.sent[id] = true
	a.sentLog = append(a.sentLog, id)
	if len(a.sentLog) > sentKept {
		delete(a.sent, a.sentLog[0])
		a.sentLog = a.sentLog[1:]
	}
}

// isOurs says whether a message is the bot's: remembered, or asked of the platform.
func (a *Adapter) isOurs(ctx context.Context, id string) bool {
	a.mu.Lock()
	ours := a.sent[id]
	a.mu.Unlock()
	if ours {
		return true
	}
	var r struct {
		Items []struct {
			Sender struct {
				ID         string `json:"id"`
				SenderType string `json:"sender_type"`
			} `json:"sender"`
		} `json:"items"`
	}
	if err := a.api.call(ctx, http.MethodGet, "/open-apis/im/v1/messages/"+url.PathEscape(id), nil, &r); err != nil || len(r.Items) == 0 {
		return false
	}
	s := r.Items[0].Sender
	return s.SenderType == "app" && s.ID == a.cfg.AppID
}

// groupName is a group's name, asked of the platform the first time.
func (a *Adapter) groupName(ctx context.Context, chat string) string {
	a.mu.Lock()
	g := a.groups[chat]
	a.mu.Unlock()
	if g != nil && g.name != "" {
		return g.name
	}
	var r struct {
		Name string `json:"name"`
	}
	if err := a.api.call(ctx, http.MethodGet, "/open-apis/im/v1/chats/"+url.PathEscape(chat), nil, &r); err != nil {
		return ""
	}
	a.mu.Lock()
	if a.groups[chat] == nil {
		a.trimGroups()
		a.groups[chat] = &group{}
	}
	a.groups[chat].name = r.Name
	a.mu.Unlock()
	return r.Name
}

// trimGroups forgets a group when too many are kept. a.mu is held.
func (a *Adapter) trimGroups() {
	if len(a.groups) < groupKept {
		return
	}
	var oldest string
	for id, g := range a.groups {
		if oldest == "" || g.at.Before(a.groups[oldest].at) {
			oldest = id
		}
	}
	delete(a.groups, oldest)
}

// members are a group's members' names by open id, listed again after a minute.
func (a *Adapter) members(ctx context.Context, chat string) (map[string]string, error) {
	a.mu.Lock()
	g := a.groups[chat]
	if g != nil && g.members != nil && time.Since(g.at) < namesFor {
		m := g.members
		a.mu.Unlock()
		return m, nil
	}
	a.mu.Unlock()
	out := map[string]string{}
	token := ""
	for range 50 {
		q := url.Values{"member_id_type": {"open_id"}, "page_size": {"100"}}
		if token != "" {
			q.Set("page_token", token)
		}
		var r struct {
			Items []struct {
				MemberID string `json:"member_id"`
				Name     string `json:"name"`
			} `json:"items"`
			HasMore   bool   `json:"has_more"`
			PageToken string `json:"page_token"`
		}
		if err := a.api.call(ctx, http.MethodGet, "/open-apis/im/v1/chats/"+url.PathEscape(chat)+"/members?"+q.Encode(), nil, &r); err != nil {
			return nil, err
		}
		for _, it := range r.Items {
			out[it.MemberID] = it.Name
		}
		if !r.HasMore || r.PageToken == "" {
			break
		}
		token = r.PageToken
	}
	a.mu.Lock()
	if a.groups[chat] == nil {
		a.trimGroups()
		a.groups[chat] = &group{}
	}
	a.groups[chat].members, a.groups[chat].at = out, time.Now()
	for id, n := range out {
		if n != "" {
			a.people[id] = n
		}
	}
	a.mu.Unlock()
	return out, nil
}

// name is someone's name: from a mention, the group's members, or the members of the bot's
// groups, which are listed at most once a minute. The events do not say it, and the bot may not
// read the directory.
func (a *Adapter) name(ctx context.Context, chat, openID string) string {
	if openID == "" {
		return ""
	}
	a.mu.Lock()
	n := a.people[openID]
	a.mu.Unlock()
	if n != "" {
		return n
	}
	if chat != "" {
		if m, err := a.members(ctx, chat); err == nil && m[openID] != "" {
			return m[openID]
		}
	}
	a.mu.Lock()
	recent := time.Since(a.listed) < namesFor
	if !recent {
		a.listed = time.Now()
	}
	a.mu.Unlock()
	if !recent {
		groups, _ := a.Groups(ctx)
		for _, g := range groups {
			if m, err := a.members(ctx, g.ID); err == nil && m[openID] != "" {
				return m[openID]
			}
		}
	}
	return ""
}

// SetName says what someone is called, as known from elsewhere (the owner who scanned the code).
func (a *Adapter) SetName(openID, name string) {
	if openID == "" || name == "" {
		return
	}
	a.mu.Lock()
	a.people[openID] = name
	a.mu.Unlock()
}

// Send sends m as cards, a long text in several; files go after it, each a message of its own.
// It gives the id of the card with the buttons, or of the last message.
func (a *Adapter) Send(ctx context.Context, place channel.Place, m channel.Out) (string, error) {
	type upload struct {
		data  []byte
		f     channel.OutFile
		image bool
	}
	var files []upload
	for _, f := range m.Files {
		st, err := os.Stat(f.Path)
		if err != nil {
			return "", &channel.Permanent{Err: err}
		}
		image := f.Image && st.Size() <= maxImage
		if st.Size() > maxFile {
			return "", fmt.Errorf("%s: %w", f.Name, channel.ErrTooLarge)
		}
		data, err := os.ReadFile(f.Path)
		if err != nil {
			return "", &channel.Permanent{Err: err}
		}
		files = append(files, upload{data: data, f: f, image: image})
	}
	reply := m.ReplyTo
	var last, withButtons string
	parts := splitText(m.Text, maxCard)
	if strings.TrimSpace(m.Text) == "" && m.Title == "" && len(files) > 0 {
		parts = nil
	}
	for i, text := range parts {
		part := m
		part.Text = text
		if i > 0 {
			part.Title = ""
		}
		if i < len(parts)-1 {
			part.Buttons = nil
		}
		id, err := a.post(ctx, place, reply, "interactive", card(part, place))
		if err != nil {
			return last, err
		}
		reply, last = "", id
		if len(part.Buttons) > 0 {
			withButtons = id
		}
	}
	for _, u := range files {
		name := u.f.Name
		if name == "" {
			name = filepath.Base(u.f.Path)
		}
		var kind, body string
		if u.image {
			var r struct {
				ImageKey string `json:"image_key"`
			}
			if err := a.api.upload(ctx, "/open-apis/im/v1/images", map[string]string{"image_type": "message"}, "image", name, u.data, &r); err != nil {
				return last, err
			}
			kind, body = "image", mustJSON(map[string]string{"image_key": r.ImageKey})
		} else {
			var r struct {
				FileKey string `json:"file_key"`
			}
			if err := a.api.upload(ctx, "/open-apis/im/v1/files", map[string]string{"file_type": fileType(name), "file_name": name}, "file", name, u.data, &r); err != nil {
				return last, err
			}
			kind, body = "file", mustJSON(map[string]string{"file_key": r.FileKey})
		}
		id, err := a.post(ctx, place, reply, kind, body)
		if err != nil {
			return last, err
		}
		reply, last = "", id
	}
	if withButtons != "" {
		return withButtons, nil
	}
	return last, nil
}

// post sends one message: as a reply when reply is a message's id.
func (a *Adapter) post(ctx context.Context, place channel.Place, reply, kind, body string) (string, error) {
	msg := map[string]any{"msg_type": kind, "content": body, "uuid": uuid()}
	var r struct {
		MessageID string `json:"message_id"`
	}
	var err error
	if reply != "" {
		err = a.api.call(ctx, http.MethodPost, "/open-apis/im/v1/messages/"+url.PathEscape(reply)+"/reply", msg, &r)
		if isAPI(err, 230011) || isAPI(err, 231003) { // the message quoted was withdrawn or is gone
			err = nil
			reply = ""
		}
	}
	if reply == "" && r.MessageID == "" && err == nil {
		idType := "chat_id"
		if place.Kind == channel.DM {
			idType = "open_id"
		}
		msg["receive_id"] = place.ID
		err = a.api.call(ctx, http.MethodPost, "/open-apis/im/v1/messages?receive_id_type="+idType, msg, &r)
	}
	if err != nil {
		return "", err
	}
	a.remember(r.MessageID)
	return r.MessageID, nil
}

// fileType is the kind the platform files a document under.
func fileType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pdf":
		return "pdf"
	case ".doc", ".docx":
		return "doc"
	case ".xls", ".xlsx", ".csv":
		return "xls"
	case ".ppt", ".pptx":
		return "ppt"
	case ".mp4":
		return "mp4"
	case ".opus":
		return "opus"
	}
	return "stream"
}

// Edit changes a card the bot sent; no buttons takes them off.
func (a *Adapter) Edit(ctx context.Context, place channel.Place, id string, m channel.Out) error {
	parts := splitText(m.Text, maxCard)
	m.Text = parts[0]
	return a.api.call(ctx, http.MethodPatch, "/open-apis/im/v1/messages/"+url.PathEscape(id), map[string]any{"content": card(m, place)}, nil)
}

// React puts the eyes on a message, the one reaction used.
func (a *Adapter) React(ctx context.Context, place channel.Place, id, _ string) error {
	return a.api.call(ctx, http.MethodPost, "/open-apis/im/v1/messages/"+url.PathEscape(id)+"/reactions",
		map[string]any{"reaction_type": map[string]string{"emoji_type": reaction}}, nil)
}

// Download fetches a file that came with a message.
func (a *Adapter) Download(ctx context.Context, msg channel.Message, f channel.File) (io.ReadCloser, error) {
	kind, key, ok := strings.Cut(f.Key, ":")
	if !ok {
		return nil, &channel.Permanent{Err: fmt.Errorf("not a Feishu file: %q", f.Key)}
	}
	return a.api.get(ctx, "/open-apis/im/v1/messages/"+url.PathEscape(msg.ID)+"/resources/"+url.PathEscape(key)+"?type="+kind)
}

// IsMember says whether someone is in a group, by its members, listed again when they are not
// among those listed before.
func (a *Adapter) IsMember(ctx context.Context, g channel.Place, person string) (bool, error) {
	m, err := a.members(ctx, g.ID)
	if err != nil {
		return false, err
	}
	if _, in := m[person]; in {
		return true, nil
	}
	a.mu.Lock()
	if gr := a.groups[g.ID]; gr != nil {
		gr.members = nil
	}
	a.mu.Unlock()
	if m, err = a.members(ctx, g.ID); err != nil {
		return false, err
	}
	_, in := m[person]
	return in, nil
}

// Groups are the groups the bot is in.
func (a *Adapter) Groups(ctx context.Context) ([]channel.Place, error) {
	var out []channel.Place
	token := ""
	for range 50 {
		q := url.Values{"page_size": {"100"}}
		if token != "" {
			q.Set("page_token", token)
		}
		var r struct {
			Items []struct {
				ChatID string `json:"chat_id"`
				Name   string `json:"name"`
			} `json:"items"`
			HasMore   bool   `json:"has_more"`
			PageToken string `json:"page_token"`
		}
		if err := a.api.call(ctx, http.MethodGet, "/open-apis/im/v1/chats?"+q.Encode(), nil, &r); err != nil {
			return nil, err
		}
		for _, it := range r.Items {
			out = append(out, channel.Place{ID: it.ChatID, Kind: channel.Group, Name: it.Name})
		}
		if !r.HasMore || r.PageToken == "" {
			break
		}
		token = r.PageToken
	}
	return out, nil
}

var (
	_ channel.Adapter       = (*Adapter)(nil)
	_ channel.HistoryReader = (*Adapter)(nil)
	_ channel.MemberLister  = (*Adapter)(nil)
)

const (
	defaultHistoryLimit = 20
	maxHistoryLimit     = 50
)

// History fetches earlier messages of a Feishu/Lark group chat via GET /open-apis/im/v1/messages.
// Phase 1 scopes history reading strictly to group chats.
func (a *Adapter) History(ctx context.Context, place channel.Place, q channel.HistoryQuery) (channel.HistoryPage, error) {
	if place.Kind != channel.Group || place.ID == "" {
		return channel.HistoryPage{}, &channel.Permanent{Err: errors.New("history is only supported for group chats")}
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultHistoryLimit
	} else if limit > maxHistoryLimit {
		limit = maxHistoryLimit
	}
	params := url.Values{
		"container_id_type": {"chat"},
		"container_id":      {place.ID},
		"sort_type":         {"ByCreateTimeDesc"},
		"page_size":         {strconv.Itoa(limit)},
	}
	if !q.After.IsZero() {
		params.Set("start_time", strconv.FormatInt(q.After.Unix(), 10))
	}
	if !q.Before.IsZero() {
		params.Set("end_time", strconv.FormatInt(q.Before.Unix(), 10))
	}
	if q.PageToken != "" {
		params.Set("page_token", q.PageToken)
	}
	var r struct {
		HasMore   bool   `json:"has_more"`
		PageToken string `json:"page_token"`
		Items     []struct {
			MessageID  string `json:"message_id"`
			ParentID   string `json:"parent_id"`
			MsgType    string `json:"msg_type"`
			CreateTime string `json:"create_time"`
			Deleted    bool   `json:"deleted"`
			Sender     struct {
				ID         string `json:"id"`
				IDType     string `json:"id_type"`
				SenderType string `json:"sender_type"`
			} `json:"sender"`
			Body struct {
				Content string `json:"content"`
			} `json:"body"`
			Mentions []struct {
				Key  string `json:"key"`
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"mentions"`
		} `json:"items"`
	}
	if err := a.api.call(ctx, http.MethodGet, "/open-apis/im/v1/messages?"+params.Encode(), nil, &r); err != nil {
		if isNotAllowed(err) {
			return channel.HistoryPage{}, &channel.Permanent{
				Err: fmt.Errorf("%w: 飞书应用缺少读取群聊历史消息的权限（请确认已开通 im:message.group_msg 或 im:message:readonly 并重新发布应用）: %v", channel.ErrMissingScope, err),
			}
		}
		if isAPI(err, 230002) {
			return channel.HistoryPage{}, &channel.Permanent{Err: fmt.Errorf("机器人已不在该群聊中: %v", err)}
		}
		return channel.HistoryPage{}, err
	}

	// Best-effort cached member lookup so we resolve sender names without N+1 API calls.
	memberNames, _ := a.members(ctx, place.ID)
	self := a.Self()
	resolvedPlace := place
	if resolvedPlace.Name == "" {
		a.mu.Lock()
		if g := a.groups[place.ID]; g != nil {
			resolvedPlace.Name = g.name
		}
		a.mu.Unlock()
	}

	msgs := make([]channel.Message, 0, len(r.Items))
	for _, it := range r.Items {
		fromSelf := (it.Sender.SenderType == "app" && it.Sender.ID == a.cfg.AppID) ||
			(self.ID != "" && it.Sender.ID == self.ID)
		from := channel.Person{ID: it.Sender.ID}
		if fromSelf {
			from.Name = self.Name
			if from.Name == "" {
				from.Name = "Her"
			}
		} else {
			from.Name = memberNames[it.Sender.ID]
			if from.Name == "" {
				a.mu.Lock()
				from.Name = a.people[it.Sender.ID]
				a.mu.Unlock()
			}
		}
		var ts time.Time
		if ms, err := strconv.ParseInt(it.CreateTime, 10, 64); err == nil {
			ts = time.UnixMilli(ms)
		}
		mentions := make([]mention, 0, len(it.Mentions))
		mentionsBot := false
		for _, mn := range it.Mentions {
			mentions = append(mentions, mention{Key: mn.Key, ID: userID{OpenID: mn.ID}, Name: mn.Name})
			if self.ID != "" && mn.ID == self.ID {
				mentionsBot = true
			} else if mn.ID != "" && mn.Name != "" {
				a.mu.Lock()
				a.people[mn.ID] = mn.Name
				a.mu.Unlock()
			}
		}
		var text string
		var files []channel.File
		if it.Deleted {
			text = "[消息已撤回]"
		} else {
			rawText, rawFiles := content(it.MsgType, it.Body.Content, it.MessageID)
			text, files = writeOut(rawText, mentions, self.ID), rawFiles
		}
		msgs = append(msgs, channel.Message{
			Place:       resolvedPlace,
			From:        from,
			ID:          it.MessageID,
			Time:        ts,
			Text:        text,
			Files:       files,
			FromSelf:    fromSelf,
			MentionsBot: mentionsBot,
			ReplyTo:     it.ParentID,
		})
	}
	// API returned ByCreateTimeDesc (newest first); reverse to chronological order (oldest first).
	slices.Reverse(msgs)
	return channel.HistoryPage{
		Messages:  msgs,
		HasMore:   r.HasMore,
		NextToken: r.PageToken,
	}, nil
}

// Members lists the members of a Feishu/Lark group chat, reusing the adapter's cached member table.
func (a *Adapter) Members(ctx context.Context, group channel.Place) ([]channel.Person, error) {
	if group.Kind != channel.Group || group.ID == "" {
		return nil, &channel.Permanent{Err: errors.New("members is only supported for group chats")}
	}
	m, err := a.members(ctx, group.ID)
	if err != nil {
		if isNotAllowed(err) {
			return nil, &channel.Permanent{
				Err: fmt.Errorf("%w: 飞书应用缺少读取群成员列表的权限（请确认已开通 im:chat:readonly 或 im:chat.members:read 并重新发布应用）: %v", channel.ErrMissingScope, err),
			}
		}
		if isAPI(err, 230002) {
			return nil, &channel.Permanent{Err: fmt.Errorf("机器人已不在该群聊中: %v", err)}
		}
		return nil, err
	}
	out := make([]channel.Person, 0, len(m))
	for id, name := range m {
		out = append(out, channel.Person{ID: id, Name: name})
	}
	slices.SortFunc(out, func(x, y channel.Person) int {
		if c := strings.Compare(x.Name, y.Name); c != 0 {
			return c
		}
		return strings.Compare(x.ID, y.ID)
	})
	return out, nil
}

func uuid() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
