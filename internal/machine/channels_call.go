package machine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"

	"github.com/hermeshai/hermesh/internal/channel"
	"github.com/hermeshai/hermesh/internal/channel/feishu"
	"github.com/hermeshai/hermesh/internal/channel/hub"
)

// The apps' channels/* calls, beside her's own methods on HerService.Call (docs/her-channels.md
// §4.6): hermeshd answers them itself, so a machine without channels refuses them as her refuses
// a method she does not know.

// channelMethods are the channels/* calls hermeshd answers, reported with her's own methods so
// the apps show channels only where a machine has them.
var channelMethods = []string{"channels/list", "channels/places", "channels/set_paused", "channels/set_blocked",
	"channels/clear", "channels/claim_code", "channels/remove", "channels/connect", "channels/register",
	"channels/registration", "channels/register_cancel", "channels/register_code"}

// channelParams are the parameters of every channels/* call; each uses some.
type channelParams struct {
	Account string `json:"account_id"`
	Place   string `json:"place"`
	Person  string `json:"person"`
	On      bool   `json:"on"`
	// Kind is the channel an account is made for: feishu, lark or telegram.
	Kind      string `json:"kind"`
	Token     string `json:"token"`
	AppID     string `json:"app_id"`
	AppSecret string `json:"app_secret"`
	// ID is a QR registration's; Code the pairing code WeChat shows on the phone, for it.
	ID   string `json:"id"`
	Code string `json:"code"`
}

// channelAccount is an account as the apps show it.
type channelAccount struct {
	hub.AccountView
	// Problem says what the owner has to do for the account to work, when anything: "claim"
	// (nobody owns the bot yet), "unauthorized" (its credentials stopped working), "failed".
	Problem string `json:"problem,omitempty"`
	// GroupPrivacy: on Telegram, the bot hears only commands in groups until the owner turns its
	// privacy off in @BotFather or makes it an admin.
	GroupPrivacy bool `json:"group_privacy,omitempty"`
	// Username is the bot's handle where the channel has one (Telegram).
	Username string `json:"username,omitempty"`
}

func (c *channelRuntime) call(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	var p channelParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
	}
	ok := map[string]any{}
	switch method {
	case "channels/list":
		// manual: for a Feishu or Lark app made by hand, what to set up as a scan would.
		return map[string]any{"accounts": c.list(), "kinds": []string{"feishu", "lark", "telegram", "weixin"}, "manual": feishu.Manual()}, nil
	case "channels/places":
		places, err := c.hub.Places(p.Account)
		if err != nil {
			return nil, err
		}
		return map[string]any{"places": places}, nil
	case "channels/set_paused":
		return ok, c.hub.SetPaused(p.Account, p.Place, p.On)
	case "channels/set_blocked":
		return ok, c.hub.SetBlocked(p.Account, p.Person, p.On)
	case "channels/clear":
		return ok, c.hub.Clear(ctx, p.Account, p.Place)
	case "channels/claim_code":
		code, until, err := c.hub.ClaimCode(p.Account)
		if err != nil {
			return nil, err
		}
		return map[string]any{"code": code, "until": until}, nil
	case "channels/remove":
		return ok, c.remove(p.Account)
	case "channels/connect":
		return c.connect(ctx, p)
	case "channels/register":
		return c.register(ctx, p.Kind)
	case "channels/registration":
		return c.registration(p.ID)
	case "channels/register_code":
		return ok, c.registrationCode(p.ID, p.Code)
	case "channels/register_cancel":
		c.cancelRegistration(p.ID)
		return ok, nil
	}
	return nil, connect.NewError(connect.CodeUnimplemented, fmt.Errorf("unknown method %s", method))
}

func (c *channelRuntime) list() []channelAccount {
	views := c.hub.List()
	out := make([]channelAccount, 0, len(views))
	for _, v := range views {
		a := channelAccount{AccountView: v}
		switch {
		case v.Status.State == channel.Unauthorized:
			a.Problem = "unauthorized"
		case v.Status.State == channel.Failed:
			a.Problem = "failed"
		case !v.Claimed:
			a.Problem = "claim"
		}
		if ad := c.adapter(v.ID); ad != nil {
			if g, ok := ad.(interface{ ReadsAllGroupMessages() bool }); ok && v.Status.State == channel.Connected {
				a.GroupPrivacy = !g.ReadsAllGroupMessages()
			}
			if u, ok := ad.(interface{ Username() string }); ok {
				a.Username = u.Username()
			}
		}
		out = append(out, a)
	}
	return out
}

// connect adds an account by credentials typed in: a Telegram bot's token, or the App ID and
// App Secret of a Feishu or Lark app made by hand. The credentials are checked first; the owner
// then claims the bot with the code it gives.
func (c *channelRuntime) connect(ctx context.Context, p channelParams) (any, error) {
	s := channelSecret{Kind: p.Kind, Token: p.Token, AppID: p.AppID, AppSecret: p.AppSecret}
	switch p.Kind {
	case "telegram":
		if p.Token == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("a Telegram bot needs its token"))
		}
	case "feishu", "lark":
		if p.AppID == "" || p.AppSecret == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("an app needs its App ID and App Secret"))
		}
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unknown channel %q", p.Kind))
	}
	check, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	me, err := checkChannel(check, s, c.n.log)
	if err != nil {
		return nil, err
	}
	for _, a := range c.hub.List() {
		if a.Kind == p.Kind && a.Name == me.Name && c.sameBot(a.ID, s) {
			return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("this bot is connected already"))
		}
	}
	a := hub.Account{ID: newChannelID(p.Kind), Kind: p.Kind, Name: me.Name}
	if err := c.add(a, s); err != nil {
		return nil, err
	}
	code, until, err := c.hub.ClaimCode(a.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"account_id": a.ID, "name": me.Name, "code": code, "until": until}, nil
}

// sameBot says whether account id runs on the credentials s.
func (c *channelRuntime) sameBot(id string, s channelSecret) bool {
	old, err := c.secret(id)
	return err == nil && old.Kind == s.Kind && old.Token == s.Token && old.AppID == s.AppID
}

func newChannelID(kind string) string {
	prefix := map[string]string{"feishu": "fs", "lark": "lk", "telegram": "tg", "weixin": "wx"}[kind]
	if prefix == "" {
		prefix = "ch"
	}
	return prefix + "-" + randomID(6)
}

func randomID(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
