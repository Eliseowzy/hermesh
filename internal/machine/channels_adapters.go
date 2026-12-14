package machine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"connectrpc.com/connect"

	"github.com/hermeshai/hermesh/internal/channel"
	"github.com/hermeshai/hermesh/internal/channel/feishu"
	"github.com/hermeshai/hermesh/internal/channel/hub"
	"github.com/hermeshai/hermesh/internal/channel/telegram"
	"github.com/hermeshai/hermesh/internal/channel/weixin"
)

// Each channel's adapter, made from an account's credentials (docs/her-channels.md §6.6, §6.7),
// and the Feishu or Lark app made by scanning a QR code (§4.1).

// newChannelAdapter makes the adapter an account runs on. HERMESH_TELEGRAM_API is another
// address for Telegram's Bot API: a Bot API server of the owner's own, or a test's;
// HERMESH_FEISHU_OPEN and HERMESH_FEISHU_ACCOUNTS are a test's Feishu; HERMESH_WEIXIN_API and
// HERMESH_WEIXIN_CDN a test's WeChat.
var newChannelAdapter = func(s channelSecret, log *slog.Logger) (channel.Adapter, error) {
	switch s.Kind {
	case "telegram":
		return telegram.New(telegram.Config{Token: s.Token, Base: os.Getenv("HERMESH_TELEGRAM_API"), Logger: log}), nil
	case "feishu", "lark":
		return feishu.New(feishu.Config{AppID: s.AppID, AppSecret: s.AppSecret, Brand: s.Kind, OpenBase: os.Getenv("HERMESH_FEISHU_OPEN"), Logger: log}), nil
	case "weixin":
		base := s.Base
		if v := os.Getenv("HERMESH_WEIXIN_API"); v != "" {
			base = v
		}
		cfg := weixin.Config{Token: s.Token, BotID: s.BotID, Owner: s.Owner, Base: base, CDN: os.Getenv("HERMESH_WEIXIN_CDN"), Logger: log, StateKey: weixinState(s.BotID)}
		if s.store != nil {
			cfg.Store = s.store
		}
		return weixin.New(cfg), nil
	}
	return nil, fmt.Errorf("unknown channel %q", s.Kind)
}

// checkChannel checks credentials the owner typed in, giving the bot as its channel knows it. It
// does not connect for messages: a second connection would take them from a running one.
var checkChannel = func(ctx context.Context, s channelSecret, log *slog.Logger) (channel.Person, error) {
	ad, err := newChannelAdapter(s, log)
	if err != nil {
		return channel.Person{}, err
	}
	me, err := ad.(interface {
		Check(context.Context) (channel.Person, error)
	}).Check(ctx)
	if errors.Is(err, channel.ErrUnauthorized) {
		return me, connect.NewError(connect.CodePermissionDenied, errors.New(map[string]string{
			"telegram": "Telegram 不认这个 token",
			"feishu":   "飞书不认这组 App ID 和 App Secret",
			"lark":     "Lark 不认这组 App ID 和 App Secret",
		}[s.Kind]))
	}
	return me, err
}

// channelApp is an app being made by scanning a QR code: the code's content, and a wait for the
// scan that gives the app's credentials.
type channelApp struct {
	URL     string
	Expires time.Time
	Wait    func(context.Context) (feishu.Credentials, error)
}

// beginChannelApp starts making a Feishu or Lark app; tests replace it.
var beginChannelApp = func(ctx context.Context, kind string) (*channelApp, error) {
	r, err := feishu.Begin(ctx, feishu.RegisterConfig{Brand: kind, AccountsBase: os.Getenv("HERMESH_FEISHU_ACCOUNTS"), Name: "Her", Desc: "Hermesh 里的 Her：在飞书里回答你，也回答你拉它进的群。"})
	if err != nil {
		return nil, err
	}
	return &channelApp{URL: r.URL, Expires: r.Expires, Wait: r.Wait}, nil
}

// beginWeixinLogin starts signing a WeChat bot in; tests replace it.
var beginWeixinLogin = func(ctx context.Context) (*weixin.Login, error) {
	return weixin.Begin(ctx, weixin.LoginConfig{Base: os.Getenv("HERMESH_WEIXIN_API")})
}

// channelReg is a registration by QR code, as the apps follow it.
type channelReg struct {
	cancel context.CancelFunc
	login  *weixin.Login
	// State is "waiting", "connected", "expired", "denied" or "failed"; for WeChat also
	// "scanned" (confirm on the phone), "need_code" and "bad_code" (type the digits the phone
	// shows), and "blocked" (too many wrong digits).
	State string `json:"state"`
	// URL is what the code says now: WeChat's changes when an unscanned one is refreshed.
	URL     string `json:"url,omitempty"`
	Account string `json:"account_id,omitempty"`
	Name    string `json:"name,omitempty"`
	Error   string `json:"error,omitempty"`
	ended   time.Time
}

func (c *channelRuntime) register(ctx context.Context, kind string) (any, error) {
	if kind == "weixin" {
		return c.registerWeixin(ctx)
	}
	if kind != "feishu" && kind != "lark" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%q apps are not made by scanning a code", kind))
	}
	begin, cancel := context.WithTimeout(ctx, 20*time.Second)
	app, err := beginChannelApp(begin, kind)
	cancel()
	if err != nil {
		return nil, err
	}
	id := "reg-" + randomID(8)
	wait, stop := context.WithDeadline(context.Background(), app.Expires.Add(time.Minute))
	reg := &channelReg{cancel: stop, State: "waiting"}
	c.mu.Lock()
	c.forgetRegistrations()
	c.regs[id] = reg
	c.mu.Unlock()
	go func() {
		defer stop()
		account, name, err := c.made(wait, kind, app)
		c.mu.Lock()
		defer c.mu.Unlock()
		reg.ended = time.Now()
		switch {
		case err == nil:
			reg.State, reg.Account, reg.Name = "connected", account, name
		case errors.Is(err, feishu.ErrExpired) || errors.Is(err, context.DeadlineExceeded):
			reg.State = "expired"
		case errors.Is(err, feishu.ErrDenied):
			reg.State = "denied"
		case errors.Is(err, context.Canceled):
			reg.State = "failed"
		default:
			reg.State, reg.Error = "failed", err.Error()
			c.n.log.Warn("making a channel app", "kind", kind, "err", err)
		}
	}()
	return map[string]any{"id": id, "url": app.URL, "expires": app.Expires}, nil
}

// made waits for the scan, then adds the app it made as an account, owned by whoever scanned,
// and has the bot greet them.
func (c *channelRuntime) made(ctx context.Context, kind string, app *channelApp) (string, string, error) {
	creds, err := app.Wait(ctx)
	if err != nil {
		return "", "", err
	}
	if creds.Brand == "feishu" || creds.Brand == "lark" {
		kind = creds.Brand
	}
	s := channelSecret{Kind: kind, AppID: creds.AppID, AppSecret: creds.AppSecret}
	log := c.n.log.With("part", "channels")
	check, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	me, err := checkChannel(check, s, log)
	switch {
	case err == nil:
	case errors.Is(err, channel.ErrUnauthorized) || ctx.Err() != nil:
		return "", "", err
	default:
		// The app is made but does not work yet (an administrator has to approve it, or the
		// platform is out of reach): it is kept, shows why, and connects once it can.
		log.Warn("a new app does not connect yet", "kind", kind, "err", err)
		me = channel.Person{Name: "Her"}
	}
	// The scan may not say the owner's name; the hub learns it from their messages.
	owner := channel.Person{ID: creds.OwnerOpenID, Name: creds.OwnerName}
	a := hub.Account{ID: newChannelID(kind), Kind: kind, Name: me.Name, Owner: owner}
	if err := c.add(a, s); err != nil {
		return "", "", err
	}
	if err := c.hub.Welcome(a.ID); err != nil {
		log.Warn("greeting the owner", "account", a.ID, "err", err)
	}
	return a.ID, me.Name, nil
}

func (c *channelRuntime) registration(id string) (any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	reg := c.regs[id]
	if reg == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no registration %s", id))
	}
	view := *reg
	view.cancel, view.login = nil, nil
	if reg.login != nil && reg.ended.IsZero() {
		view.State, view.URL = reg.login.State(), reg.login.URL()
	}
	return view, nil
}

// registerWeixin shows a code to scan with WeChat. The bot it signs in is the scanner's: they
// own the account from the start, with no claim code.
func (c *channelRuntime) registerWeixin(ctx context.Context) (any, error) {
	begin, cancel := context.WithTimeout(ctx, 20*time.Second)
	l, err := beginWeixinLogin(begin)
	cancel()
	if err != nil {
		return nil, err
	}
	id := "reg-" + randomID(8)
	wait, stop := context.WithDeadline(context.Background(), l.Expires().Add(time.Minute))
	reg := &channelReg{cancel: stop, login: l, State: weixin.Waiting}
	c.mu.Lock()
	c.forgetRegistrations()
	c.regs[id] = reg
	c.mu.Unlock()
	go func() {
		defer stop()
		account, name, err := c.signedIn(wait, l)
		c.mu.Lock()
		defer c.mu.Unlock()
		reg.ended = time.Now()
		switch {
		case err == nil:
			reg.State, reg.Account, reg.Name = "connected", account, name
		case errors.Is(err, weixin.ErrExpired) || errors.Is(err, context.DeadlineExceeded):
			reg.State = "expired"
		case errors.Is(err, weixin.ErrBlocked):
			reg.State = "blocked"
		case errors.Is(err, context.Canceled):
			reg.State = "failed"
		default:
			reg.State, reg.Error = "failed", err.Error()
			c.n.log.Warn("signing in a WeChat bot", "err", err)
		}
	}()
	return map[string]any{"id": id, "url": l.URL(), "expires": l.Expires()}, nil
}

// signedIn waits for the scan, then adds the bot as an account the scanner owns, and greets
// them. Scanning again for a bot already here gives it its new token instead.
func (c *channelRuntime) signedIn(ctx context.Context, l *weixin.Login) (string, string, error) {
	cr, err := l.Wait(ctx)
	if err != nil {
		return "", "", err
	}
	s := channelSecret{Kind: "weixin", Token: cr.Token, BotID: cr.BotID, Owner: cr.Owner, Base: cr.Base}
	for _, v := range c.hub.List() {
		if v.Kind != "weixin" {
			continue
		}
		if old, err := c.secret(v.ID); err == nil && old.BotID == cr.BotID {
			saved, err := c.hub.Saved()
			if err != nil {
				return "", "", err
			}
			for _, a := range saved {
				if a.ID == v.ID {
					return a.ID, a.Name, c.add(a, s)
				}
			}
		}
	}
	a := hub.Account{ID: newChannelID("weixin"), Kind: "weixin", Name: "Her", Owner: channel.Person{ID: cr.Owner}}
	if err := c.add(a, s); err != nil {
		return "", "", err
	}
	if err := c.hub.Welcome(a.ID); err != nil {
		c.n.log.Warn("greeting the owner", "account", a.ID, "err", err)
	}
	return a.ID, a.Name, nil
}

// registrationCode gives a WeChat sign-in the digits its phone shows.
func (c *channelRuntime) registrationCode(id, code string) error {
	c.mu.Lock()
	reg := c.regs[id]
	c.mu.Unlock()
	if reg == nil || reg.login == nil {
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("no WeChat sign-in %s", id))
	}
	if code == "" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("no pairing code"))
	}
	reg.login.Code(code)
	return nil
}

func (c *channelRuntime) cancelRegistration(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if reg := c.regs[id]; reg != nil {
		reg.cancel()
		delete(c.regs, id)
	}
}

// forgetRegistrations drops the ones that ended a while ago. c.mu is held.
func (c *channelRuntime) forgetRegistrations() {
	for id, reg := range c.regs {
		if !reg.ended.IsZero() && time.Since(reg.ended) > 10*time.Minute {
			delete(c.regs, id)
		}
	}
}
