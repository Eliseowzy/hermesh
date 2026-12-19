package machine

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"

	herv1 "github.com/hermeshai/hermesh/gen/go/hermesh/her/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/channel"
	"github.com/hermeshai/hermesh/internal/channel/hub"
	"github.com/hermeshai/hermesh/internal/kernel"
)

// The chat channels Her answers on (docs/her-channels.md): the hub runs the accounts the owner
// added, each on its channel's adapter; this file is where the hub meets Her and the machine's
// sessions, keeps the accounts' credentials, and serves the apps' channels/* calls.

// channelRuntime is the machine's hub and what goes with it.
type channelRuntime struct {
	n   *Machine
	hub *hub.Hub

	mu   sync.Mutex
	regs map[string]*channelReg // QR registrations under way, by id
	ads  map[string]channel.Adapter
}

const kChannelSecret = "channels/secret/" // + account id: its sealed credentials

// channelSecret is what an account's adapter needs to run.
type channelSecret struct {
	Kind      string `json:"kind"`
	AppID     string `json:"app_id,omitempty"`
	AppSecret string `json:"app_secret,omitempty"`
	Token     string `json:"token,omitempty"`
	// A WeChat bot's: its id, who scanned for it, and the gateway it was given.
	BotID string `json:"bot_id,omitempty"`
	Owner string `json:"owner,omitempty"`
	Base  string `json:"base,omitempty"`

	// store keeps what a WeChat bot must still know after a restart (not part of the secret).
	store hub.Store
}

// weixinState is where a WeChat bot's adapter keeps its state.
func weixinState(botID string) string { return "channels/weixin/" + botID }

// startChannels starts the accounts added before.
func (n *Machine) startChannels() {
	files := filepath.Join(n.cfg.DataDir, "channels", "files")
	c := &channelRuntime{n: n, regs: map[string]*channelReg{}, ads: map[string]channel.Adapter{}}
	c.hub = hub.New(hub.Config{
		Store: n.st,
		Her:   channelHer{n},
		Log:   n.log.With("part", "channels"),
		Files: files,
		Changed: func() {
			if n.her != nil {
				go n.her.MeshChanged()
			}
		},
	})
	n.mu.Lock()
	n.channels = c
	n.mu.Unlock()
	saved, err := c.hub.Saved()
	if err != nil {
		n.log.Warn("reading the channels' accounts", "err", err)
		return
	}
	for _, a := range saved {
		if err := c.run(a); err != nil {
			n.log.Warn("starting a channel's account", "account", a.ID, "err", err)
		}
	}
}

func (n *Machine) stopChannels() {
	n.mu.Lock()
	c := n.channels
	n.mu.Unlock()
	if c != nil {
		c.mu.Lock()
		for _, reg := range c.regs {
			reg.cancel()
		}
		c.mu.Unlock()
		c.hub.Close()
	}
}

func (n *Machine) channelRuntime() (*channelRuntime, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.channels == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("channels are not running yet"))
	}
	return n.channels, nil
}

// run starts a saved account on its adapter.
func (c *channelRuntime) run(a hub.Account) error {
	s, err := c.secret(a.ID)
	if err != nil {
		return err
	}
	s.store = c.n.st
	ad, err := newChannelAdapter(s, c.n.log.With("part", "channels", "account", a.ID))
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.ads[a.ID] = ad
	c.mu.Unlock()
	return c.hub.Add(a, ad)
}

// add keeps a new account's credentials and starts it.
func (c *channelRuntime) add(a hub.Account, s channelSecret) error {
	if err := c.setSecret(a.ID, s); err != nil {
		return err
	}
	return c.run(a)
}

func (c *channelRuntime) remove(id string) error {
	s, _ := c.secret(id)
	if err := c.hub.Remove(id); err != nil {
		return err
	}
	if s.Kind == "weixin" && s.BotID != "" {
		c.n.st.Delete(weixinState(s.BotID))
	}
	c.mu.Lock()
	delete(c.ads, id)
	c.mu.Unlock()
	return c.n.st.Delete(kChannelSecret + id)
}

func (c *channelRuntime) adapter(id string) channel.Adapter {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ads[id]
}

// The credentials are sealed with a key of the machine's own, so that the store alone, as in a
// backup, does not give them away.

func (c *channelRuntime) key() ([]byte, error) {
	path := filepath.Join(c.n.cfg.DataDir, "keys", "channels.key")
	b, err := os.ReadFile(path)
	if err == nil && len(b) == 32 {
		return b, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	b = make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return b, os.WriteFile(path, b, 0o600)
}

func (c *channelRuntime) aead() (cipher.AEAD, error) {
	k, err := c.key()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (c *channelRuntime) setSecret(id string, s channelSecret) error {
	plain, err := json.Marshal(s)
	if err != nil {
		return err
	}
	g, err := c.aead()
	if err != nil {
		return err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	return c.n.st.Set(kChannelSecret+id, g.Seal(nonce, nonce, plain, []byte(id)))
}

func (c *channelRuntime) secret(id string) (channelSecret, error) {
	var s channelSecret
	b, err := c.n.st.Get(kChannelSecret + id)
	if err != nil {
		return s, err
	}
	g, err := c.aead()
	if err != nil {
		return s, err
	}
	if len(b) < g.NonceSize() {
		return s, fmt.Errorf("no credentials for %s", id)
	}
	plain, err := g.Open(nil, b[:g.NonceSize()], b[g.NonceSize():], []byte(id))
	if err != nil {
		return s, fmt.Errorf("the credentials of %s cannot be read: %w", id, err)
	}
	return s, json.Unmarshal(plain, &s)
}

// channelHer is Her as the hub reaches her: her main conversation through her, and each other
// place's as one of the machine's sessions, so that the owner reads along and writes there.
type channelHer struct{ n *Machine }

var _ hub.Her = channelHer{}
var _ hub.PlaceRenamer = channelHer{}

var owner = kernel.OwnerPrincipal("owner", "Owner")

func (c channelHer) Start(ctx context.Context, p hub.NewPlace) (string, error) {
	h, err := c.n.herHost()
	if err != nil {
		return "", err
	}
	if c.n.sessions == nil {
		return "", errors.New("sessions are not running")
	}
	conv, err := h.NewPlaceConversation(ctx, p.Label, p.Note, p.Scopes)
	if err != nil {
		return "", err
	}
	kind := "dm"
	if p.Place.Kind == channel.Group {
		kind = "group"
	}
	placeName := p.Place.Name
	if p.Place.Thread != "" {
		placeName = p.Title
	}
	src := &sessionv1.HerSource{Channel: p.Channel, PlaceKind: kind, PlaceName: placeName, AccountId: p.Account, PlaceId: p.Place.ID}
	if _, err := c.n.sessions.StartHerPlace(ctx, "channel-place:"+p.Key, p.Title, conv, src, p.AutoTitle); err != nil {
		return "", err
	}
	return conv, nil
}

func (c channelHer) RenamePlace(ctx context.Context, conv, title string, lock bool) error {
	sid := c.session(conv)
	if sid == "" {
		return nil
	}
	return c.n.sessions.UpdateHerPlaceTitle(ctx, sid, title, lock)
}

// syncChannelSessionTitle pushes an auto-generated or owner-renamed channel topic title back to
// the hub (and, for DM topics on channels implementing TopicRenamer, to Telegram's editForumTopic)
// and keeps HerSource.PlaceName aligned with the topic's name.
func (n *Machine) syncChannelSessionTitle(sess *sessionv1.Session) {
	if sess == nil {
		return
	}
	src := sess.GetHerSource()
	if src == nil || src.AccountId == "" || sess.ProviderSessionRef == "" || sess.TitleGenerating {
		return
	}
	if sess.TitleState == sessionv1.TitleState_TITLE_STATE_SEED || sess.TitleState == sessionv1.TitleState_TITLE_STATE_UNSPECIFIED {
		return
	}
	title := strings.TrimSpace(sess.Title)
	if title == "" {
		return
	}
	n.mu.Lock()
	c := n.channels
	sessions := n.sessions
	n.mu.Unlock()
	if c == nil || sessions == nil {
		return
	}
	accountID, conv, sessionID, prevPlaceName, locked := src.AccountId, sess.ProviderSessionRef, sess.SessionId, src.PlaceName, sess.TitleRenamed
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		placeName, _, err := c.hub.SyncTopicTitle(ctx, accountID, conv, title, locked)
		if err != nil {
			n.log.Debug("syncing channel topic title", "session", sessionID, "err", err)
		}
		if placeName != "" && placeName != prevPlaceName {
			_ = sessions.UpdateHerPlaceName(ctx, sessionID, placeName)
		}
	}()
}

// session is the machine's session that is Her's conversation conv; "" for none.
func (c channelHer) session(conv string) string {
	if conv == "" || c.n.sessions == nil {
		return ""
	}
	return c.n.sessions.SessionOfNative("her", conv)
}

func (c channelHer) Exists(_ context.Context, conv string) bool {
	return conv == "" || c.session(conv) != ""
}

func (c channelHer) Send(ctx context.Context, conv string, m hub.Prompt) error {
	if conv == "" {
		h, err := c.n.herHost()
		if err != nil {
			return err
		}
		mode := "follow_up"
		if m.Steer {
			mode = "steer"
		}
		return h.ConversationOp(ctx, "", map[string]any{"type": "prompt", "id": m.ID, "mode": mode,
			"input": []map[string]string{{"type": "text", "text": m.Text}}})
	}
	sid := c.session(conv)
	if sid == "" {
		return fmt.Errorf("Her's conversation %s is not a session", conv)
	}
	intent := sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE
	if m.Steer {
		intent = sessionv1.DispatchIntent_DISPATCH_INTENT_STEER
	}
	_, err := c.n.sessions.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{SessionId: sid, CommandId: m.ID, Text: m.Text, Intent: intent})
	return err
}

func (c channelHer) Follow(ctx context.Context, conv string) (<-chan json.RawMessage, error) {
	h, err := c.n.herHost()
	if err != nil {
		return nil, err
	}
	return h.FollowConversation(ctx, conv)
}

func (c channelHer) Answer(ctx context.Context, conv, agent, call string, allow bool) error {
	h, err := c.n.herHost()
	if err != nil {
		return err
	}
	decision := map[string]any{"type": "deny"}
	if allow {
		decision = map[string]any{"type": "approve"}
	}
	op := map[string]any{"type": "approval", "call_id": call, "decision": decision}
	if agent != "" {
		op = map[string]any{"type": "agent_approval", "agent": agent, "call_id": call, "decision": decision}
	}
	return h.ConversationOp(ctx, conv, op)
}

func (c channelHer) Clear(ctx context.Context, conv string) error {
	h, err := c.n.herHost()
	if err != nil {
		return err
	}
	if conv == "" {
		return h.ClearMain(ctx)
	}
	if sid := c.session(conv); sid != "" {
		return c.n.sessions.DeleteSession(ctx, owner, sid)
	}
	return h.Conversations().DeleteConversation(ctx, conv)
}

func (c channelHer) File(_ context.Context, path string) (string, error) {
	if filepath.IsAbs(path) {
		return path, nil
	}
	h, err := c.n.herHost()
	if err != nil {
		return "", err
	}
	folder, err := h.BotFolder()
	if err != nil {
		return "", err
	}
	return filepath.Join(folder, filepath.Clean(path)), nil
}

// Keep keeps a file someone sent in Her's folder, under inbox/<date>/, with a name of its own.
func (c channelHer) Keep(_ context.Context, name string, r io.Reader) (string, error) {
	h, err := c.n.herHost()
	if err != nil {
		return "", err
	}
	folder, err := h.BotFolder()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(folder, "inbox", time.Now().Format("2006-01-02"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name = safeFileName(name)
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	path := filepath.Join(dir, name)
	for i := 2; ; i++ {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			path = filepath.Join(dir, fmt.Sprintf("%s-%d%s", base, i, ext))
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = io.Copy(f, r)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(path)
			return "", err
		}
		return path, nil
	}
}

// safeFileName is name without folders or characters a file name cannot hold.
func safeFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		return "file"
	}
	return name
}

// channelCall serves a channels/* call from the owner's apps.
func (n *Machine) channelCall(ctx context.Context, method string, params json.RawMessage) (*herv1.CallResponse, error) {
	c, err := n.channelRuntime()
	if err != nil {
		return nil, err
	}
	res, err := c.call(ctx, method, params)
	if err != nil {
		var ce *connect.Error
		if errors.As(err, &ce) {
			return nil, err
		}
		return &herv1.CallResponse{Response: &herv1.Response{Error: &herv1.Error{Code: -32000, Message: err.Error()}}}, nil
	}
	b, err := json.Marshal(res)
	if err != nil {
		return nil, err
	}
	return &herv1.CallResponse{Response: &herv1.Response{Result: b}}, nil
}
