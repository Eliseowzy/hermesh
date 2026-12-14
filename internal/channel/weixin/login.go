package weixin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Signing in by QR code (docs/her-channels.md §4.1): the owner scans a code with WeChat and
// confirms on the phone; WeChat may ask for digits the phone shows. The bot that comes of it is
// the scanner's own: whoever scanned is its owner.

// LoginConfig is where to sign in.
type LoginConfig struct {
	// Base is the gateway; DefaultBase when empty.
	Base string
	HTTP *http.Client
	// TTL is how long the whole sign-in may take; five minutes when zero.
	TTL time.Duration
	// Poll is the pause between two checks of the code; a second when zero.
	Poll time.Duration
}

// Credentials are a signed-in bot, and who scanned: its owner.
type Credentials struct {
	Token, BotID string
	// Owner is the scanner's WeChat id.
	Owner string
	// Base is the gateway the bot is to use (a nearer one than DefaultBase, sometimes).
	Base string
}

// The states a login shows while it waits.
const (
	Waiting  = "waiting"   // the code is up, not scanned
	Scanned  = "scanned"   // scanned: confirm on the phone
	NeedCode = "need_code" // type the digits the phone shows
	BadCode  = "bad_code"  // those digits were wrong: type them again
)

// The ways a login ends without a bot.
var (
	ErrExpired = errors.New("the code expired before it was scanned")
	ErrBlocked = errors.New("too many wrong pairing codes")
)

// Login is a QR code being scanned.
type Login struct {
	cfg  LoginConfig
	http *http.Client

	mu     sync.Mutex
	url    string // what the code says; it changes when the code is refreshed
	qrcode string
	state  string
	host   string
	code   string
	codeCh chan struct{}
	ends   time.Time
}

// Begin gets a code to scan.
func Begin(ctx context.Context, cfg LoginConfig) (*Login, error) {
	if cfg.Base == "" {
		cfg.Base = DefaultBase
	}
	cfg.Base = strings.TrimSuffix(cfg.Base, "/")
	if cfg.TTL == 0 {
		cfg.TTL = 5 * time.Minute
	}
	if cfg.Poll == 0 {
		cfg.Poll = time.Second
	}
	l := &Login{cfg: cfg, http: cfg.HTTP, state: Waiting, host: cfg.Base, codeCh: make(chan struct{}, 1), ends: time.Now().Add(cfg.TTL)}
	if l.http == nil {
		l.http = &http.Client{}
	}
	if err := l.fetchCode(ctx); err != nil {
		return nil, err
	}
	return l, nil
}

// URL is what the code says now, and State how the login stands.
func (l *Login) URL() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.url
}

func (l *Login) State() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state
}

// Expires is when the login gives up.
func (l *Login) Expires() time.Time { return l.ends }

// Code gives the digits the phone shows, when the state is NeedCode or BadCode.
func (l *Login) Code(code string) {
	l.mu.Lock()
	l.code = strings.TrimSpace(code)
	l.state = Scanned
	l.mu.Unlock()
	select {
	case l.codeCh <- struct{}{}:
	default:
	}
}

func (l *Login) fetchCode(ctx context.Context) error {
	c := &client{base: l.cfg.Base, http: l.http}
	var r struct {
		QR  string `json:"qrcode"`
		URL string `json:"qrcode_img_content"`
		Ret int    `json:"ret"`
		Msg string `json:"errmsg"`
	}
	if err := c.post(ctx, "ilink/bot/get_bot_qrcode?bot_type=3", map[string]any{"local_token_list": []string{}}, 15*time.Second, &r); err != nil {
		return err
	}
	if r.QR == "" || r.URL == "" {
		return fmt.Errorf("weixin: no QR code (ret=%d %s)", r.Ret, r.Msg)
	}
	l.mu.Lock()
	l.qrcode, l.url, l.state = r.QR, r.URL, Waiting
	l.mu.Unlock()
	return nil
}

type qrStatus struct {
	Status   string `json:"status"`
	Token    string `json:"bot_token"`
	BotID    string `json:"ilink_bot_id"`
	UserID   string `json:"ilink_user_id"`
	Base     string `json:"baseurl"`
	Redirect string `json:"redirect_host"`
}

// poll asks how the code stands. The gateway holds the call a while; a call that fails or times
// out is just more waiting.
func (l *Login) poll(ctx context.Context) qrStatus {
	l.mu.Lock()
	q := url.Values{"qrcode": {l.qrcode}}
	if l.code != "" {
		q.Set("verify_code", l.code)
	}
	target := l.host + "/ilink/bot/get_qrcode_status?" + q.Encode()
	l.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return qrStatus{Status: "wait"}
	}
	h := headers("")
	h.Del("AuthorizationType")
	req.Header = h
	res, err := l.http.Do(req)
	if err != nil {
		return qrStatus{Status: "wait"}
	}
	defer res.Body.Close()
	var s qrStatus
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK || json.Unmarshal(b, &s) != nil || s.Status == "" {
		return qrStatus{Status: "wait"}
	}
	return s
}

// Wait follows the code until it is scanned and confirmed, refreshing it (a few times) when it
// expires, and waiting for the digits when WeChat asks for them.
func (l *Login) Wait(ctx context.Context) (Credentials, error) {
	ctx, cancel := context.WithDeadline(ctx, l.ends)
	defer cancel()
	refreshed := 0
	for {
		s := l.poll(ctx)
		if ctx.Err() != nil {
			return Credentials{}, ErrExpired
		}
		switch s.Status {
		case "scaned":
			l.mu.Lock()
			l.code, l.state = "", Scanned
			l.mu.Unlock()
		case "need_verifycode":
			l.mu.Lock()
			if l.code != "" {
				l.state = BadCode
			} else {
				l.state = NeedCode
			}
			l.code = ""
			l.mu.Unlock()
			select {
			case <-ctx.Done():
				return Credentials{}, ErrExpired
			case <-l.codeCh:
			}
			continue
		case "verify_code_blocked":
			return Credentials{}, ErrBlocked
		case "expired":
			if refreshed++; refreshed > 3 {
				return Credentials{}, ErrExpired
			}
			if err := l.fetchCode(ctx); err != nil {
				return Credentials{}, err
			}
		case "scaned_but_redirect":
			if s.Redirect != "" {
				l.mu.Lock()
				l.host = "https://" + s.Redirect
				l.mu.Unlock()
			}
		case "confirmed", "binded_redirect":
			if s.Token == "" || s.BotID == "" {
				return Credentials{}, errors.New("weixin: the sign-in gave no bot")
			}
			base := s.Base
			if base == "" {
				base = l.cfg.Base
			}
			return Credentials{Token: s.Token, BotID: s.BotID, Owner: s.UserID, Base: base}, nil
		}
		select {
		case <-ctx.Done():
			return Credentials{}, ErrExpired
		case <-time.After(l.cfg.Poll):
		}
	}
}
