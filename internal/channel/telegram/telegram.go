// Package telegram is Her's Telegram channel (docs/her-channels.md §6.7): a bot on the Bot API,
// polled for what people write, translated to and from the neutral types of internal/channel.
// It decides nothing; the hub does.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/hermeshai/hermesh/internal/channel"
)

// Config is a bot's token and how to reach the Bot API.
type Config struct {
	Token string
	// Base is the Bot API's address; https://api.telegram.org when empty. A Bot API server of
	// one's own, or a test's, goes here.
	Base string
	HTTP *http.Client
	// Logger logs what the adapter gets past by itself; slog's default when nil.
	Logger *slog.Logger
	// PollTimeout is how long one getUpdates waits for something; 30 seconds when zero.
	PollTimeout time.Duration
}

const (
	maxText     = 4096     // characters of one message, after its markup
	maxCaption  = 1024     // characters of a file's caption
	maxDownload = 20 << 20 // what a bot may download
	maxUpload   = 50 << 20 // what a bot may send
)

// Adapter is one Telegram bot.
type Adapter struct {
	cfg  Config
	http *http.Client
	log  *slog.Logger

	mu       sync.Mutex
	self     channel.Person
	username string
	readsAll bool
	groups   map[string]channel.Place
}

// New is the adapter of a bot; Run connects it.
func New(cfg Config) *Adapter {
	if cfg.Base == "" {
		cfg.Base = "https://api.telegram.org"
	}
	cfg.Base = strings.TrimSuffix(cfg.Base, "/")
	if cfg.PollTimeout == 0 {
		cfg.PollTimeout = 30 * time.Second
	}
	a := &Adapter{cfg: cfg, http: cfg.HTTP, log: cfg.Logger, groups: map[string]channel.Place{}}
	if a.http == nil {
		a.http = &http.Client{}
	}
	if a.log == nil {
		a.log = slog.Default()
	}
	return a
}

func (a *Adapter) Kind() string { return "telegram" }

func (a *Adapter) Capabilities() channel.Capabilities {
	return channel.Capabilities{Edit: true, Buttons: true, Quote: true, Reactions: true, Groups: true, MaxText: 12 * 1024, MaxFile: maxUpload}
}

func (a *Adapter) Self() channel.Person {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.self
}

// Username is the bot's handle, without the @; "" before it is known.
func (a *Adapter) Username() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.username
}

// ReadsAllGroupMessages says whether the bot hears everything in its groups. With Telegram's
// group privacy on (the default) it hears only commands and replies to its own messages, not
// @-mentions; only the owner can turn it off, in @BotFather, as the Bot API cannot.
func (a *Adapter) ReadsAllGroupMessages() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.readsAll
}

// Check asks Telegram who the bot is, which checks its token, without polling for messages:
// another poller would take them from the one running.
func (a *Adapter) Check(ctx context.Context) (channel.Person, error) {
	var me tgUser
	if err := a.call(ctx, "getMe", nil, &me); err != nil {
		return channel.Person{}, err
	}
	a.mu.Lock()
	a.self = channel.Person{ID: strconv.FormatInt(me.ID, 10), Name: me.name()}
	a.username, a.readsAll = me.Username, me.CanReadAll
	a.mu.Unlock()
	return a.Self(), nil
}

// Run polls for updates until ctx ends. The offset is kept only here: after a restart Telegram
// hands again what was not confirmed, which the hub knows by its ids.
func (a *Adapter) Run(ctx context.Context, sink channel.Sink) error {
	state := channel.Connecting
	report := func(s channel.State, reason string) {
		if s != state || s == channel.Failed {
			state = s
			sink.Status(channel.Status{State: s, Reason: reason})
		}
	}
	wait := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}
	backoff := func(n int) time.Duration {
		d := 200 * time.Millisecond << min(n, 8)
		return min(d, 30*time.Second)
	}
	// Who the bot is, and no webhook in the way of polling.
	for n := 0; ; n++ {
		_, err := a.Check(ctx)
		if err == nil {
			err = a.call(ctx, "deleteWebhook", map[string]any{"drop_pending_updates": false}, nil)
		}
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, channel.ErrUnauthorized) {
			report(channel.Unauthorized, "")
			return err
		}
		a.log.Warn("telegram: starting", "err", err)
		if n > 0 {
			report(channel.Reconnecting, "")
		}
		if !wait(backoff(n)) {
			return nil
		}
	}
	report(channel.Connected, "")
	var offset int64
	fails := 0
	for {
		var updates []update
		err := a.call(ctx, "getUpdates", map[string]any{
			"offset": offset, "timeout": int(a.cfg.PollTimeout / time.Second),
			"allowed_updates": []string{"message", "callback_query", "my_chat_member"},
		}, &updates)
		if ctx.Err() != nil {
			return nil
		}
		var apiErr *apiError
		switch {
		case err == nil:
			fails = 0
			report(channel.Connected, "")
			for _, u := range updates {
				offset = max(offset, u.UpdateID+1)
				a.handle(ctx, sink, u)
			}
			continue
		case errors.Is(err, channel.ErrUnauthorized):
			report(channel.Unauthorized, "")
			return err
		case errors.As(err, &apiErr) && apiErr.Code == http.StatusConflict:
			report(channel.Failed, "另一个程序也在读取这个 bot 的消息（同一个 token 只能有一处在用），或者它设置了 webhook")
			if !wait(10 * time.Second) {
				return nil
			}
			continue
		}
		if after, ok := channel.RetryAfter(err); ok {
			if !wait(after) {
				return nil
			}
			continue
		}
		a.log.Debug("telegram: polling", "err", err)
		report(channel.Reconnecting, "")
		if !wait(backoff(fails)) {
			return nil
		}
		fails++
	}
}

// handle hands one update to the sink.
func (a *Adapter) handle(ctx context.Context, sink channel.Sink, u update) {
	switch {
	case u.Message != nil:
		m := u.Message
		if m.MigrateTo != 0 {
			to := m.Chat
			to.ID, to.Type = m.MigrateTo, "supergroup"
			p := a.place(to)
			a.mu.Lock()
			delete(a.groups, strconv.FormatInt(m.Chat.ID, 10))
			a.mu.Unlock()
			sink.Joined(channel.Joined{Place: p, Was: strconv.FormatInt(m.Chat.ID, 10)})
			return
		}
		if m.From == nil {
			return
		}
		fromSelf := strconv.FormatInt(m.From.ID, 10) == a.Self().ID
		if m.ForumTopicEdited != nil {
			if !fromSelf && m.ForumTopicEdited.Name != "" {
				p := a.placeForMessage(m)
				if p.Thread != "" {
					p.ThreadName = m.ForumTopicEdited.Name
					sink.PlaceUpdated(channel.PlaceUpdate{Place: p, Renamed: true})
				}
			}
			return
		}
		if m.ForumTopicCreated != nil {
			if !fromSelf {
				p := a.placeForMessage(m)
				if p.Thread != "" && p.ThreadName != "" {
					sink.PlaceUpdated(channel.PlaceUpdate{Place: p, Renamed: false})
				}
			}
			return
		}
		msg := a.message(m)
		if strings.TrimSpace(msg.Text) == "" && len(msg.Files) == 0 {
			return
		}
		sink.Message(msg)
	case u.CallbackQuery != nil:
		q := u.CallbackQuery
		if q.Message == nil {
			a.answer(ctx, q.ID, "")
			return
		}
		note := sink.Click(channel.Click{
			Place: a.placeForMessage(q.Message), By: q.From.person(),
			Message: msgID(q.Message.Chat.ID, q.Message.MessageID), Token: q.Data,
		})
		a.answer(ctx, q.ID, note)
	case u.MyChatMember != nil:
		c := u.MyChatMember
		if c.Chat.Type != "group" && c.Chat.Type != "supergroup" {
			return
		}
		switch c.New.Status {
		case "member", "administrator", "creator":
			sink.Joined(channel.Joined{Place: a.place(c.Chat), By: c.From.person()})
		case "left", "kicked":
			id := strconv.FormatInt(c.Chat.ID, 10)
			a.mu.Lock()
			delete(a.groups, id)
			a.mu.Unlock()
			sink.Left(channel.Left{Place: channel.Place{ID: id, Kind: channel.Group, Name: c.Chat.Title}})
		}
	}
}

// answer stops the spinner on the button pressed, with the note when there is one.
func (a *Adapter) answer(ctx context.Context, id, note string) {
	p := map[string]any{"callback_query_id": id}
	if note != "" {
		p["text"] = note
	}
	if err := a.call(ctx, "answerCallbackQuery", p, nil); err != nil {
		a.log.Debug("telegram: answering a click", "err", err)
	}
}

// place is a chat as a place; a group is remembered as one the bot is in.
func (a *Adapter) place(c tgChat) channel.Place {
	id := strconv.FormatInt(c.ID, 10)
	if c.Type == "private" {
		return channel.Place{ID: id, Kind: channel.DM, Name: strings.TrimSpace(c.First + " " + c.Last)}
	}
	p := channel.Place{ID: id, Kind: channel.Group, Name: c.Title}
	a.mu.Lock()
	a.groups[id] = p
	a.mu.Unlock()
	return p
}

// placeForMessage returns a message's place, including its thread/topic identity when the message
// belongs to a private-chat thread (Threaded Mode) or a supergroup forum topic.
func (a *Adapter) placeForMessage(m *tgMessage) channel.Place {
	if m == nil {
		return channel.Place{}
	}
	p := a.place(m.Chat)
	thread := m.MessageThreadID
	// Thread ID 1 is Telegram's General topic sentinel; omitting message_thread_id routes to it,
	// whereas passing message_thread_id=1 returns 400 Bad Request: message thread not found.
	if thread <= 0 || thread == 1 {
		return p
	}
	// Plain replies in non-forum supergroups can also carry message_thread_id without
	// is_topic_message; only treat group messages as topics when Telegram marks them as such.
	if m.Chat.Type != "private" && !m.IsTopicMessage {
		return p
	}
	p.Thread = strconv.FormatInt(thread, 10)
	if m.ForumTopicCreated != nil && m.ForumTopicCreated.Name != "" {
		p.ThreadName = m.ForumTopicCreated.Name
	} else if m.ReplyTo != nil && m.ReplyTo.ForumTopicCreated != nil && m.ReplyTo.ForumTopicCreated.Name != "" {
		p.ThreadName = m.ReplyTo.ForumTopicCreated.Name
	}
	return p
}

func msgID(chat, msg int64) string {
	return strconv.FormatInt(chat, 10) + ":" + strconv.FormatInt(msg, 10)
}

// splitID is a message id's chat and number.
func splitID(id string) (int64, int64, error) {
	chat, msg, ok := strings.Cut(id, ":")
	c, err1 := strconv.ParseInt(chat, 10, 64)
	m, err2 := strconv.ParseInt(msg, 10, 64)
	if !ok || err1 != nil || err2 != nil {
		return 0, 0, &channel.Permanent{Err: fmt.Errorf("not a Telegram message id: %q", id)}
	}
	return c, m, nil
}

// message is a Telegram message as the hub reads it.
func (a *Adapter) message(m *tgMessage) channel.Message {
	self := a.Self()
	a.mu.Lock()
	username := a.username
	a.mu.Unlock()
	text, entities := m.Text, m.Entities
	if text == "" {
		text, entities = m.Caption, m.CaptionEntities
	}
	words, mentions := writeOut(text, entities, self.ID, username)
	out := channel.Message{
		Place: a.placeForMessage(m), From: m.From.person(), ID: msgID(m.Chat.ID, m.MessageID),
		Time: time.Unix(m.Date, 0), Text: words, MentionsBot: mentions,
		FromSelf: strconv.FormatInt(m.From.ID, 10) == self.ID,
	}
	// Messages inside a forum topic often carry a synthetic reply_to_message pointing at the
	// forum_topic_created service message; do not treat that as replying to the bot.
	if r := m.ReplyTo; r != nil && r.ForumTopicCreated == nil {
		out.ReplyTo = msgID(r.Chat.ID, r.MessageID)
		out.ReplyToBot = r.From != nil && strconv.FormatInt(r.From.ID, 10) == self.ID
	}
	num := strconv.FormatInt(m.MessageID, 10)
	if len(m.Photo) > 0 {
		big := m.Photo[len(m.Photo)-1]
		out.Files = append(out.Files, channel.File{Key: big.FileID, Name: "photo-" + num + ".jpg", Image: true, Size: big.FileSize})
	}
	for _, f := range []*tgFile{m.Document, m.Video, m.Audio, m.Voice} {
		if f == nil {
			continue
		}
		name := f.FileName
		if name == "" {
			name = "file-" + num + extension(f.MimeType)
		}
		out.Files = append(out.Files, channel.File{Key: f.FileID, Name: name, Size: f.FileSize, Image: strings.HasPrefix(f.MimeType, "image/")})
	}
	return out
}

func extension(mime string) string {
	switch mime {
	case "audio/ogg":
		return ".ogg"
	case "audio/mpeg":
		return ".mp3"
	case "video/mp4":
		return ".mp4"
	}
	return ""
}

// writeOut is a message's words with its mentions written out: the bot's own taken out (and
// said), anyone else's as @ and their name. Entities count UTF-16 units.
func writeOut(text string, entities []entity, botID, username string) (string, bool) {
	u := utf16.Encode([]rune(text))
	var b strings.Builder
	mentions, at := false, 0
	for _, e := range entities {
		if e.Offset < at || e.Offset+e.Length > len(u) {
			continue
		}
		part := string(utf16.Decode(u[e.Offset : e.Offset+e.Length]))
		var with string
		switch e.Type {
		case "mention":
			if username != "" && strings.EqualFold(part, "@"+username) {
				mentions = true
			} else {
				with = part
			}
		case "text_mention":
			if e.User != nil && strconv.FormatInt(e.User.ID, 10) == botID {
				mentions = true
			} else if e.User != nil {
				with = "@" + e.User.name()
			} else {
				with = part
			}
		case "bot_command":
			cmd, to, ok := strings.Cut(part, "@")
			if ok && username != "" && strings.EqualFold(to, username) {
				mentions = true
				with = cmd
			} else {
				with = part
			}
		default:
			continue
		}
		b.WriteString(string(utf16.Decode(u[at:e.Offset])))
		b.WriteString(with)
		at = e.Offset + e.Length
	}
	b.WriteString(string(utf16.Decode(u[at:])))
	if at == 0 {
		return text, false
	}
	// Where a mention was taken out, two spaces may meet.
	out := b.String()
	for strings.Contains(out, "  ") {
		out = strings.ReplaceAll(out, "  ", " ")
	}
	return strings.TrimSpace(out), mentions
}

// Send sends m, in parts when it is long; it gives the id of the part with the buttons, or of
// the last.
func (a *Adapter) Send(ctx context.Context, place channel.Place, m channel.Out) (string, error) {
	for _, f := range m.Files {
		st, err := os.Stat(f.Path)
		if err != nil {
			return "", &channel.Permanent{Err: err}
		}
		if st.Size() > maxUpload {
			return "", fmt.Errorf("%s: %w", f.Name, channel.ErrTooLarge)
		}
	}
	chat, err := strconv.ParseInt(place.ID, 10, 64)
	if err != nil {
		return "", &channel.Permanent{Err: fmt.Errorf("not a Telegram chat: %q", place.ID)}
	}
	thread, err := threadID(place.Thread)
	if err != nil {
		return "", err
	}
	var reply int64
	if m.ReplyTo != "" {
		if _, n, err := splitID(m.ReplyTo); err == nil {
			reply = n
		}
	}
	parts := split(withTitle(m.Title, m.Text), maxText)
	// One short part goes as the caption of a single file.
	caption := ""
	if len(m.Files) == 1 && len(parts) == 1 && len(m.Buttons) == 0 && length(parts[0]) <= maxCaption {
		caption, parts = parts[0], nil
	}
	var last, withButtons string
	for i, html := range parts {
		p := map[string]any{"chat_id": chat, "text": html, "parse_mode": "HTML", "link_preview_options": map[string]any{"is_disabled": true}}
		if thread != 0 {
			p["message_thread_id"] = thread
		}
		if i == 0 && reply != 0 {
			p["reply_parameters"] = map[string]any{"message_id": reply, "allow_sending_without_reply": true}
		}
		if i == len(parts)-1 && len(m.Buttons) > 0 {
			p["reply_markup"] = keyboard(m.Buttons)
		}
		var sent tgMessage
		if err := a.call(ctx, "sendMessage", p, &sent); err != nil {
			return last, err
		}
		last = msgID(chat, sent.MessageID)
		if i == len(parts)-1 && len(m.Buttons) > 0 {
			withButtons = last
		}
	}
	for i, f := range m.Files {
		var sent tgMessage
		var r int64
		if len(parts) == 0 && i == 0 {
			r = reply
		}
		if err := a.upload(ctx, chat, thread, f, caption, r, &sent); err != nil {
			return last, err
		}
		caption = ""
		last = msgID(chat, sent.MessageID)
	}
	if withButtons != "" {
		return withButtons, nil
	}
	return last, nil
}

func threadID(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, &channel.Permanent{Err: fmt.Errorf("not a Telegram thread: %q", s)}
	}
	if n == 1 {
		return 0, nil
	}
	return n, nil
}

// upload sends a file, as a photo when it is an image Telegram shows as one.
func (a *Adapter) upload(ctx context.Context, chat, thread int64, f channel.OutFile, caption string, reply int64, out *tgMessage) error {
	method, field := "sendDocument", "document"
	if f.Image && photo(f.Path) {
		method, field = "sendPhoto", "photo"
	}
	file, err := os.Open(f.Path)
	if err != nil {
		return &channel.Permanent{Err: err}
	}
	defer file.Close()
	name := f.Name
	if name == "" {
		name = filepath.Base(f.Path)
	}
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	w.WriteField("chat_id", strconv.FormatInt(chat, 10))
	if thread != 0 {
		w.WriteField("message_thread_id", strconv.FormatInt(thread, 10))
	}
	if caption != "" {
		w.WriteField("caption", caption)
		w.WriteField("parse_mode", "HTML")
	}
	if reply != 0 {
		rp, _ := json.Marshal(map[string]any{"message_id": reply, "allow_sending_without_reply": true})
		w.WriteField("reply_parameters", string(rp))
	}
	part, err := w.CreateFormFile(field, name)
	if err != nil {
		return err
	}
	if _, err := io.Copy(part, file); err != nil {
		return err
	}
	w.Close()
	return a.do(ctx, method, w.FormDataContentType(), &body, out)
}

// photo says whether Telegram takes the file as a photo: a picture of an ordinary kind and size.
func photo(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png", ".webp":
	default:
		return false
	}
	st, err := os.Stat(path)
	return err == nil && st.Size() <= 10<<20
}

func keyboard(buttons []channel.Button) map[string]any {
	var rows [][]map[string]any
	short := len(buttons) <= 3
	for _, b := range buttons {
		short = short && len([]rune(b.Label)) <= 8
	}
	for _, b := range buttons {
		cell := map[string]any{"text": b.Label, "callback_data": b.Token}
		if short && len(rows) == 1 {
			rows[0] = append(rows[0], cell)
			continue
		}
		rows = append(rows, []map[string]any{cell})
	}
	if rows == nil {
		rows = [][]map[string]any{}
	}
	return map[string]any{"inline_keyboard": rows}
}

// Edit changes a message's words and buttons; no buttons takes them off.
func (a *Adapter) Edit(ctx context.Context, place channel.Place, id string, m channel.Out) error {
	chat, msg, err := splitID(id)
	if err != nil {
		return err
	}
	parts := split(withTitle(m.Title, m.Text), maxText)
	html := parts[0]
	if m.Muted {
		html = "<i>" + html + "</i>"
		if length(html) > maxText {
			html = parts[0]
		}
	}
	p := map[string]any{"chat_id": chat, "message_id": msg, "text": html, "parse_mode": "HTML",
		"link_preview_options": map[string]any{"is_disabled": true}, "reply_markup": keyboard(m.Buttons)}
	err = a.call(ctx, "editMessageText", p, nil)
	var apiErr *apiError
	if errors.As(err, &apiErr) && strings.Contains(apiErr.Description, "message is not modified") {
		return nil
	}
	return err
}

// RenameTopic renames a Telegram forum topic or private-chat thread via editForumTopic.
func (a *Adapter) RenameTopic(ctx context.Context, place channel.Place, name string) error {
	chat, err := strconv.ParseInt(place.ID, 10, 64)
	if err != nil {
		return &channel.Permanent{Err: fmt.Errorf("not a Telegram chat: %q", place.ID)}
	}
	thread, err := threadID(place.Thread)
	if err != nil || thread <= 0 {
		return &channel.Permanent{Err: fmt.Errorf("not a Telegram topic: %q", place.Thread)}
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	// Telegram's editForumTopic accepts 1..128 characters.
	if r := []rune(name); len(r) > 128 {
		name = string(r[:128])
	}
	err = a.call(ctx, "editForumTopic", map[string]any{
		"chat_id":           chat,
		"message_thread_id": thread,
		"name":              name,
	}, nil)
	var apiErr *apiError
	if errors.As(err, &apiErr) && strings.Contains(strings.ToUpper(apiErr.Description), "TOPIC_NOT_MODIFIED") {
		return nil
	}
	return err
}

// React puts 👀 on a message, the one reaction used.
func (a *Adapter) React(ctx context.Context, place channel.Place, id, reaction string) error {
	chat, msg, err := splitID(id)
	if err != nil {
		return err
	}
	emoji := map[string]string{"eyes": "👀"}[reaction]
	if emoji == "" {
		emoji = "👀"
	}
	return a.call(ctx, "setMessageReaction", map[string]any{"chat_id": chat, "message_id": msg,
		"reaction": []map[string]any{{"type": "emoji", "emoji": emoji}}}, nil)
}

// Download fetches a file that came with a message; a bot may fetch up to 20 MB.
func (a *Adapter) Download(ctx context.Context, msg channel.Message, f channel.File) (io.ReadCloser, error) {
	if f.Size > maxDownload {
		return nil, fmt.Errorf("%s: %w", f.Name, channel.ErrTooLarge)
	}
	var file struct {
		FilePath string `json:"file_path"`
		FileSize int64  `json:"file_size"`
	}
	if err := a.call(ctx, "getFile", map[string]any{"file_id": f.Key}, &file); err != nil {
		var apiErr *apiError
		if errors.As(err, &apiErr) && strings.Contains(apiErr.Description, "file is too big") {
			return nil, fmt.Errorf("%s: %w", f.Name, channel.ErrTooLarge)
		}
		return nil, err
	}
	if file.FileSize > maxDownload {
		return nil, fmt.Errorf("%s: %w", f.Name, channel.ErrTooLarge)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.cfg.Base+"/file/bot"+a.cfg.Token+"/"+file.FilePath, nil)
	if err != nil {
		return nil, err
	}
	res, err := a.http.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("telegram: downloading %s: %s", f.Name, res.Status)
	}
	return res.Body, nil
}

// IsMember asks Telegram whether someone is in a group.
func (a *Adapter) IsMember(ctx context.Context, group channel.Place, person string) (bool, error) {
	var m struct {
		Status   string `json:"status"`
		IsMember bool   `json:"is_member"`
	}
	err := a.call(ctx, "getChatMember", map[string]any{"chat_id": group.ID, "user_id": person}, &m)
	var apiErr *apiError
	if errors.As(err, &apiErr) && apiErr.Code == http.StatusBadRequest {
		return false, nil // not someone Telegram knows there
	}
	if err != nil {
		return false, err
	}
	switch m.Status {
	case "member", "administrator", "creator":
		return true, nil
	case "restricted":
		return m.IsMember, nil
	}
	return false, nil
}

// Groups are the groups the bot was seen in since it started, as the Bot API cannot list them.
func (a *Adapter) Groups(context.Context) ([]channel.Place, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]channel.Place, 0, len(a.groups))
	for _, g := range a.groups {
		out = append(out, g)
	}
	return out, nil
}

// apiError is the Bot API refusing a call.
type apiError struct {
	Method      string
	Code        int
	Description string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("telegram %s: %d %s", e.Method, e.Code, e.Description)
}

// call calls a Bot API method with JSON parameters, putting its result in out.
func (a *Adapter) call(ctx context.Context, method string, params map[string]any, out any) error {
	if params == nil {
		params = map[string]any{}
	}
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return a.do(ctx, method, "application/json", bytes.NewReader(body), out)
}

func (a *Adapter) do(ctx context.Context, method, contentType string, body io.Reader, out any) error {
	timeout := 60 * time.Second
	if method == "getUpdates" {
		timeout = a.cfg.PollTimeout + 15*time.Second
	} else if strings.HasPrefix(method, "send") && contentType != "application/json" {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.Base+"/bot"+a.cfg.Token+"/"+method, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	res, err := a.http.Do(req)
	if err != nil {
		return a.scrub(err)
	}
	defer res.Body.Close()
	var r struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(&r); err != nil {
		return fmt.Errorf("telegram %s: %s: %w", method, res.Status, err)
	}
	if r.OK {
		if out != nil && len(r.Result) > 0 {
			return json.Unmarshal(r.Result, out)
		}
		return nil
	}
	code := r.ErrorCode
	if code == 0 {
		code = res.StatusCode
	}
	e := &apiError{Method: method, Code: code, Description: r.Description}
	switch {
	case code == http.StatusUnauthorized:
		return fmt.Errorf("%w: %v", channel.ErrUnauthorized, e)
	case code == http.StatusTooManyRequests:
		return &channel.RateLimited{After: time.Duration(max(r.Parameters.RetryAfter, 1)) * time.Second}
	case code == http.StatusForbidden || (code == http.StatusBadRequest && method != "getUpdates" && method != "getChatMember" && method != "getFile" && !strings.Contains(r.Description, "message is not modified")):
		return &channel.Permanent{Err: e}
	}
	return e
}

// scrub keeps the token out of an error, which net/http writes with the URL.
func (a *Adapter) scrub(err error) error {
	if a.cfg.Token == "" || !strings.Contains(err.Error(), a.cfg.Token) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), a.cfg.Token, "<token>"))
}

// The Bot API's types, as much of them as the adapter reads.

type update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *tgMessage     `json:"message"`
	CallbackQuery *callbackQuery `json:"callback_query"`
	MyChatMember  *chatMember    `json:"my_chat_member"`
}

type tgUser struct {
	ID         int64  `json:"id"`
	IsBot      bool   `json:"is_bot"`
	FirstName  string `json:"first_name"`
	LastName   string `json:"last_name"`
	Username   string `json:"username"`
	CanReadAll bool   `json:"can_read_all_group_messages"`
}

func (u *tgUser) name() string {
	if n := strings.TrimSpace(u.FirstName + " " + u.LastName); n != "" {
		return n
	}
	return u.Username
}

func (u *tgUser) person() channel.Person {
	if u == nil {
		return channel.Person{}
	}
	return channel.Person{ID: strconv.FormatInt(u.ID, 10), Name: u.name()}
}

type tgChat struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
	First string `json:"first_name"`
	Last  string `json:"last_name"`
}

type entity struct {
	Type   string  `json:"type"`
	Offset int     `json:"offset"`
	Length int     `json:"length"`
	User   *tgUser `json:"user"`
}

type photoSize struct {
	FileID   string `json:"file_id"`
	FileSize int64  `json:"file_size"`
}

type tgFile struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type"`
	FileSize int64  `json:"file_size"`
}

type tgForumTopicCreated struct {
	Name string `json:"name"`
}

type tgForumTopicEdited struct {
	Name string `json:"name"`
}

type tgMessage struct {
	MessageID         int64                `json:"message_id"`
	MessageThreadID   int64                `json:"message_thread_id"`
	IsTopicMessage    bool                 `json:"is_topic_message"`
	ForumTopicCreated *tgForumTopicCreated `json:"forum_topic_created"`
	ForumTopicEdited  *tgForumTopicEdited  `json:"forum_topic_edited"`
	Date              int64                `json:"date"`
	Chat              tgChat               `json:"chat"`
	From              *tgUser              `json:"from"`
	Text              string               `json:"text"`
	Entities          []entity             `json:"entities"`
	Caption           string               `json:"caption"`
	CaptionEntities   []entity             `json:"caption_entities"`
	ReplyTo           *tgMessage           `json:"reply_to_message"`
	Photo             []photoSize          `json:"photo"`
	Document          *tgFile              `json:"document"`
	Video             *tgFile              `json:"video"`
	Audio             *tgFile              `json:"audio"`
	Voice             *tgFile              `json:"voice"`
	MigrateTo         int64                `json:"migrate_to_chat_id"`
}

type callbackQuery struct {
	ID      string     `json:"id"`
	From    *tgUser    `json:"from"`
	Message *tgMessage `json:"message"`
	Data    string     `json:"data"`
}

type chatMember struct {
	Chat tgChat  `json:"chat"`
	From *tgUser `json:"from"`
	New  struct {
		Status string `json:"status"`
	} `json:"new_chat_member"`
}
