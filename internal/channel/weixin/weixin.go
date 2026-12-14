// Package weixin is Her's WeChat channel (docs/her-channels.md §6.8): a bot of the owner's own,
// signed in by scanning a QR code with WeChat, on Tencent's iLink bot gateway. It talks with the
// person who scanned, in a direct chat: there are no groups. It translates only; the hub decides.
package weixin

import (
	"bytes"
	"context"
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
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hermeshai/hermesh/internal/channel"
)

// Store keeps what the adapter must still know after a restart: where reading stopped, and
// each person's context token, without which a message may not reach them.
type Store interface {
	Get(key string) ([]byte, error)
	Set(key string, value []byte) error
}

// Config is a signed-in bot and where to reach WeChat.
type Config struct {
	Token, BotID string
	// Owner is the WeChat id of whoever scanned.
	Owner string
	// Base is the gateway (DefaultBase when empty); CDN is WeChat's media CDN (DefaultCDN).
	Base, CDN string
	HTTP      *http.Client
	Logger    *slog.Logger
	// Store and StateKey keep the adapter's state; without a Store it lives in memory only.
	Store    Store
	StateKey string
	// PollTimeout is how long one getupdates waits; 35 seconds when zero.
	PollTimeout time.Duration
	// TypingEvery is how often the bot shown typing is shown again; 5 seconds when zero.
	TypingEvery time.Duration
}

const (
	// maxRunes is the most one text message carries; longer goes as several.
	maxRunes = 3800
	maxFile  = 100 << 20
	// ticketLife is how long a typing ticket is used before a new one is asked for.
	ticketLife = 12 * time.Hour
)

// Adapter is one WeChat bot.
type Adapter struct {
	cfg Config
	c   *client
	log *slog.Logger

	mu    sync.Mutex
	state savedState
	// typing keeps the bot shown typing, by person; tickets are what that takes.
	typing  map[string]*typist
	tickets map[string]ticket
}

// typist keeps the bot shown typing to one person until stopped; done closes once it has
// stopped showing it.
type typist struct {
	stop context.CancelFunc
	done chan struct{}
}

type ticket struct {
	value string
	until time.Time
}

type savedState struct {
	Cursor string `json:"cursor,omitempty"`
	// Tokens are the context tokens of the people who wrote, by their id.
	Tokens map[string]string `json:"tokens,omitempty"`
}

// New is the adapter of a bot; Run connects it.
func New(cfg Config) *Adapter {
	if cfg.Base == "" {
		cfg.Base = DefaultBase
	}
	if cfg.CDN == "" {
		cfg.CDN = DefaultCDN
	}
	if cfg.PollTimeout == 0 {
		cfg.PollTimeout = 35 * time.Second
	}
	if cfg.TypingEvery == 0 {
		cfg.TypingEvery = 5 * time.Second
	}
	a := &Adapter{cfg: cfg, log: cfg.Logger, state: savedState{Tokens: map[string]string{}}, typing: map[string]*typist{}, tickets: map[string]ticket{}}
	hc := cfg.HTTP
	if hc == nil {
		hc = &http.Client{}
	}
	a.c = &client{base: strings.TrimSuffix(cfg.Base, "/"), cdn: strings.TrimSuffix(cfg.CDN, "/"), token: cfg.Token, http: hc}
	if a.log == nil {
		a.log = slog.Default()
	}
	if cfg.Store != nil {
		if b, err := cfg.Store.Get(cfg.StateKey); err == nil && len(b) > 0 && json.Unmarshal(b, &a.state) == nil && a.state.Tokens == nil {
			a.state.Tokens = map[string]string{}
		}
	}
	return a
}

func (a *Adapter) Kind() string { return "weixin" }

// Capabilities: plain messages, nothing edited, no buttons. A long text is cut into several
// messages here, so the hub turns only a very long one into a file.
func (a *Adapter) Capabilities() channel.Capabilities {
	return channel.Capabilities{MaxText: 24 * 1024, MaxFile: maxFile}
}

// Self is the bot. WeChat gives it no name of its own: it is Her.
func (a *Adapter) Self() channel.Person { return channel.Person{ID: a.cfg.BotID, Name: "Her"} }

// save keeps the state; a.mu is held.
func (a *Adapter) save() {
	if a.cfg.Store == nil {
		return
	}
	b, _ := json.Marshal(a.state)
	if err := a.cfg.Store.Set(a.cfg.StateKey, b); err != nil {
		a.log.Warn("weixin: keeping state", "err", err)
	}
}

// Run reads messages until ctx ends.
func (a *Adapter) Run(ctx context.Context, sink channel.Sink) error {
	state := channel.Connecting
	report := func(s channel.State) {
		if s != state {
			state = s
			sink.Status(channel.Status{State: s})
		}
	}
	a.c.notify(ctx, "notifystart")
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		a.c.notify(stop, "notifystop")
	}()
	wait := a.cfg.PollTimeout
	fails := 0
	for {
		a.mu.Lock()
		cursor := a.state.Cursor
		a.mu.Unlock()
		u, err := a.c.getUpdates(ctx, cursor, wait)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, channel.ErrUnauthorized) {
			report(channel.Unauthorized)
			return err
		}
		if err != nil {
			fails++
			a.log.Debug("weixin: reading messages", "err", err)
			if fails > 1 {
				report(channel.Reconnecting)
			}
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(min(time.Duration(fails)*2*time.Second, 30*time.Second)):
			}
			continue
		}
		fails = 0
		report(channel.Connected)
		if u.TimeoutMs > 0 {
			wait = time.Duration(u.TimeoutMs) * time.Millisecond
		}
		for _, m := range u.Msgs {
			if msg, ok := a.message(m); ok {
				sink.Message(msg)
			}
		}
		if u.Buf != "" {
			a.mu.Lock()
			a.state.Cursor = u.Buf
			a.save()
			a.mu.Unlock()
		}
	}
}

// fileRef is how a File's Key names a file on the CDN.
type fileRef struct {
	URL string `json:"u"`
	Key string `json:"k,omitempty"` // hex; empty when the file is not encrypted
}

// message is a WeChat message as the hub reads it; not ok for the bot's own, and for groups.
func (a *Adapter) message(m wxMessage) (channel.Message, bool) {
	if m.Type == msgBot || m.From == "" || m.From == a.cfg.BotID || m.GroupID != "" {
		return channel.Message{}, false
	}
	if m.ContextToken != "" {
		a.mu.Lock()
		if a.state.Tokens[m.From] != m.ContextToken {
			a.state.Tokens[m.From] = m.ContextToken
			a.save()
		}
		a.mu.Unlock()
	}
	id := string(m.MessageID)
	if id == "" || id == "0" {
		id = fmt.Sprintf("%s:%d", m.From, m.Seq)
	}
	out := channel.Message{
		Place: channel.Place{ID: m.From, Kind: channel.DM},
		From:  channel.Person{ID: m.From},
		ID:    id,
		Time:  time.UnixMilli(m.CreateMs),
	}
	if m.CreateMs == 0 {
		out.Time = time.Now()
	}
	var words []string
	n := 0
	ref := func(media *cdnMedia, hexKey string) (string, bool) {
		if media == nil || (media.FullURL == "" && media.Param == "") {
			return "", false
		}
		r := fileRef{URL: media.FullURL}
		if r.URL == "" {
			r.URL = a.c.cdn + "/download?encrypted_query_param=" + url.QueryEscape(media.Param)
		}
		if k := mediaKey(hexKey, media); k != nil {
			r.Key = hex.EncodeToString(k)
		}
		b, _ := json.Marshal(r)
		return string(b), true
	}
	for _, it := range m.Items {
		switch {
		case it.Type == itemText && it.Text != nil:
			words = append(words, it.Text.Text)
		case it.Type == itemVoice && it.Voice != nil:
			if t := strings.TrimSpace(it.Voice.Text); t != "" {
				words = append(words, t)
			} else {
				words = append(words, "（一条语音，没能转成文字）")
			}
		case it.Type == itemImage && it.Image != nil:
			if k, ok := ref(it.Image.Media, it.Image.AESKey); ok {
				n++
				out.Files = append(out.Files, channel.File{Key: k, Name: fmt.Sprintf("微信图片-%s-%d.jpg", tail(id), n), Image: true, Size: it.Image.MidSize})
			}
		case it.Type == itemFile && it.File != nil:
			if k, ok := ref(it.File.Media, ""); ok {
				name := strings.TrimSpace(filepath.Base(it.File.Name))
				if name == "" || name == "." || name == "/" {
					name = "文件-" + tail(id)
				}
				var size int64
				fmt.Sscan(it.File.Len, &size)
				out.Files = append(out.Files, channel.File{Key: k, Name: name, Size: size})
			}
		case it.Type == itemVideo && it.Video != nil:
			if k, ok := ref(it.Video.Media, ""); ok {
				n++
				out.Files = append(out.Files, channel.File{Key: k, Name: fmt.Sprintf("微信视频-%s-%d.mp4", tail(id), n), Size: it.Video.Size})
			}
		}
	}
	out.Text = strings.Join(words, "\n")
	return out, out.Text != "" || len(out.Files) > 0
}

// tail is the end of an id, to tell files apart by.
func tail(id string) string {
	if len(id) > 6 {
		return id[len(id)-6:]
	}
	return id
}

// Send sends m to a person: its words, cut into messages of at most maxRunes, then each file as
// a message of its own (a WeChat message carries one thing).
func (a *Adapter) Send(ctx context.Context, place channel.Place, m channel.Out) (string, error) {
	if place.Kind != channel.DM {
		return "", &channel.Permanent{Err: errors.New("weixin: the bot has no groups")}
	}
	a.mu.Lock()
	token := a.state.Tokens[place.ID]
	a.mu.Unlock()
	text := plain(m.Text)
	if t := strings.TrimSpace(m.Title); t != "" && m.Kind != channel.Reply {
		text = strings.TrimSpace("【" + t + "】\n" + text)
	}
	first := ""
	keep := func(id string) {
		if first == "" {
			first = id
		}
	}
	for _, part := range split(text, maxRunes) {
		id, err := a.c.send(ctx, place.ID, token, map[string]any{"type": itemText, "text_item": map[string]any{"text": part}})
		if err != nil {
			return first, err
		}
		keep(id)
	}
	for _, f := range m.Files {
		id, err := a.sendFile(ctx, place.ID, token, f)
		if err != nil {
			return first, err
		}
		keep(id)
	}
	if first == "" {
		return "", &channel.Permanent{Err: errors.New("weixin: nothing to send")}
	}
	return first, nil
}

// sendFile uploads a file and sends it: as an image, a video, or a file.
func (a *Adapter) sendFile(ctx context.Context, to, token string, f channel.OutFile) (string, error) {
	data, err := os.ReadFile(f.Path)
	if err != nil {
		return "", &channel.Permanent{Err: err}
	}
	if len(data) > maxFile {
		return "", channel.ErrTooLarge
	}
	name := f.Name
	if name == "" {
		name = filepath.Base(f.Path)
	}
	kind := uploadFile
	switch {
	case f.Image || isImage(name):
		kind = uploadImage
	case isVideo(name):
		kind = uploadVideo
	}
	up, err := a.c.upload(ctx, data, kind, to)
	if err != nil {
		return "", err
	}
	media := map[string]any{"encrypt_query_param": up.param, "aes_key": sentKey(up.key), "encrypt_type": 1}
	var item map[string]any
	switch kind {
	case uploadImage:
		item = map[string]any{"type": itemImage, "image_item": map[string]any{"media": media, "mid_size": up.cipherSize}}
	case uploadVideo:
		item = map[string]any{"type": itemVideo, "video_item": map[string]any{"media": media, "video_size": up.cipherSize}}
	default:
		item = map[string]any{"type": itemFile, "file_item": map[string]any{"media": media, "file_name": name, "len": fmt.Sprint(up.size)}}
	}
	return a.c.send(ctx, to, token, item)
}

func isImage(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return true
	}
	return false
}

func isVideo(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".mov", ".m4v":
		return true
	}
	return false
}

// split cuts text into pieces of at most n characters, at a paragraph or line break when there
// is one in the second half.
func split(text string, n int) []string {
	var out []string
	for text = strings.TrimSpace(text); text != ""; {
		if utf8.RuneCountInString(text) <= n {
			out = append(out, text)
			break
		}
		cut := len(string([]rune(text)[:n]))
		piece := text[:cut]
		if i := strings.LastIndex(piece, "\n\n"); i > cut/2 {
			cut = i
		} else if i := strings.LastIndexByte(piece, '\n'); i > cut/2 {
			cut = i
		}
		out = append(out, strings.TrimSpace(text[:cut]))
		text = strings.TrimSpace(text[cut:])
	}
	return out
}

// Edit: WeChat messages are not edited (Capabilities.Edit is false).
func (a *Adapter) Edit(context.Context, channel.Place, string, channel.Out) error {
	return &channel.Permanent{Err: errors.New("weixin: messages cannot be edited")}
}

// React: WeChat has no reactions for bots; nothing happens. Typing shows a turn under way.
func (a *Adapter) React(context.Context, channel.Place, string, string) error { return nil }

// Typing shows the person the bot typing (channel.Typer), as movieclaw's WeChat channel does:
// a ticket from getconfig, kept for 12 hours; "typing" sent at once and again every few seconds,
// since WeChat lets it lapse; and a cancel when the turn ends. A failure only loses the sign.
func (a *Adapter) Typing(ctx context.Context, place channel.Place, on bool) {
	if place.Kind != channel.DM {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	prev := a.typing[place.ID]
	if prev != nil {
		prev.stop()
		delete(a.typing, place.ID)
	}
	if !on {
		return
	}
	ctx, stop := context.WithCancel(ctx)
	t := &typist{stop: stop, done: make(chan struct{})}
	a.typing[place.ID] = t
	go a.keepTyping(ctx, place.ID, prev, t.done)
}

// keepTyping shows the person the bot typing until ctx ends, then stops showing it; it starts once the
// one before it (prev) has finished, so a cancel never lands after a new start.
func (a *Adapter) keepTyping(ctx context.Context, to string, prev *typist, done chan struct{}) {
	defer close(done)
	if prev != nil {
		<-prev.done
	}
	tk := a.ticket(ctx, to)
	if tk == "" {
		return
	}
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := a.c.typing(stop, to, tk, false); err != nil {
			a.log.Debug("weixin: stopping typing", "err", err)
		}
	}()
	for {
		if err := a.c.typing(ctx, to, tk, true); err != nil && ctx.Err() == nil {
			a.log.Debug("weixin: typing", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(a.cfg.TypingEvery):
		}
	}
}

// ticket is the typing ticket for a person, asked for when there is none still good; "" when
// the gateway gives none, which is asked again next time.
func (a *Adapter) ticket(ctx context.Context, to string) string {
	a.mu.Lock()
	t, token := a.tickets[to], a.state.Tokens[to]
	a.mu.Unlock()
	if t.value != "" && time.Now().Before(t.until) {
		return t.value
	}
	v, err := a.c.typingTicket(ctx, to, token)
	if err != nil {
		if ctx.Err() == nil {
			a.log.Info("weixin: no typing ticket", "err", err)
		}
		return ""
	}
	if v != "" {
		a.mu.Lock()
		a.tickets[to] = ticket{value: v, until: time.Now().Add(ticketLife)}
		a.mu.Unlock()
	}
	return v
}

// Download fetches a file that came with a message, decrypting it.
func (a *Adapter) Download(ctx context.Context, _ channel.Message, f channel.File) (io.ReadCloser, error) {
	var r fileRef
	if err := json.Unmarshal([]byte(f.Key), &r); err != nil || r.URL == "" {
		return nil, &channel.Permanent{Err: fmt.Errorf("weixin: not a file reference: %q", f.Key)}
	}
	data, err := a.c.fetch(ctx, r.URL, maxFile)
	if err != nil {
		return nil, err
	}
	if r.Key != "" {
		key, err := hex.DecodeString(r.Key)
		if err != nil || len(key) != 16 {
			return nil, &channel.Permanent{Err: errors.New("weixin: a file's key is not 16 bytes")}
		}
		if data, err = decrypt(data, key); err != nil {
			return nil, err
		}
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

// IsMember: there are no groups.
func (a *Adapter) IsMember(context.Context, channel.Place, string) (bool, error) { return false, nil }

// Groups: there are none.
func (a *Adapter) Groups(context.Context) ([]channel.Place, error) { return nil, nil }

// Owner is who scanned; the account is theirs from the start.
func (a *Adapter) Owner() channel.Person { return channel.Person{ID: a.cfg.Owner} }
