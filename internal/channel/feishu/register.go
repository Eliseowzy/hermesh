package feishu

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Making an app by scanning a QR code (docs/her-channels.md §4.1, B.1): the platform's device
// flow makes an app of the scanner's, with the permissions, events and callbacks asked for here,
// and gives its credentials and who scanned. Nothing is set up by hand.

// What the app asks for (B.1).
var (
	scopes = []string{"im:message:send_as_bot", "im:message:update", "im:message.p2p_msg:readonly",
		"im:message.group_at_msg:readonly", "im:message:readonly", "im:message.reactions:write_only",
		"im:resource", "im:chat:read", "im:chat.members:read", "im:chat.members:bot_access", "im:message.group_msg"}
	events    = []string{"im.message.receive_v1", "im.chat.member.bot.added_v1", "im.chat.member.bot.deleted_v1"}
	callbacks = []string{"card.action.trigger"}
)

// Manual is what an app made by hand needs, as the scan asks for it: the permissions, in the form
// the developer console imports, and the events and callbacks to subscribe to over the long
// connection.
func Manual() map[string]any {
	return map[string]any{
		"scopes":    map[string]any{"scopes": map[string]any{"tenant": scopes, "user": []string{}}},
		"events":    events,
		"callbacks": callbacks,
	}
}

// RegisterConfig is where and what to register.
type RegisterConfig struct {
	// Brand is "feishu" or "lark": where the code is made. A scanner of the other is followed.
	Brand string
	// AccountsBase is the platform's accounts address; the brand's when empty.
	AccountsBase string
	HTTP         *http.Client
	// Name and Desc are the app's.
	Name, Desc string
}

// Registration is a QR code waiting to be scanned.
type Registration struct {
	// URL is what the code says; on a phone it opens the platform's app.
	URL      string
	Expires  time.Time
	Interval time.Duration

	cfg    RegisterConfig
	device string
	brand  string
}

// Credentials are an app made by a scan, and who scanned: its owner.
type Credentials struct {
	AppID, AppSecret string
	OwnerOpenID      string
	// OwnerName may be empty.
	OwnerName string
	// Brand is where the scanner's organization is: "feishu" or "lark".
	Brand string
}

// The ways a registration ends without an app.
var (
	ErrExpired = errors.New("the code expired before it was scanned")
	ErrDenied  = errors.New("the scan was cancelled")
)

func (c RegisterConfig) base(brand string) string {
	if c.AccountsBase != "" && (brand == c.Brand || c.Brand == "") {
		return strings.TrimSuffix(c.AccountsBase, "/")
	}
	_, accounts := bases(brand)
	return accounts
}

// Begin makes a QR code for a new app.
func Begin(ctx context.Context, cfg RegisterConfig) (*Registration, error) {
	if cfg.Brand == "" {
		cfg.Brand = "feishu"
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{}
	}
	r := &Registration{cfg: cfg, brand: cfg.Brand}
	if _, _, err := r.post(ctx, url.Values{"action": {"init"}}); err != nil {
		return nil, err
	}
	status, body, err := r.post(ctx, url.Values{"action": {"begin"}, "archetype": {"PersonalAgent"},
		"auth_method": {"client_secret"}, "request_user_info": {"open_id"}})
	if err != nil {
		return nil, err
	}
	device, _ := body["device_code"].(string)
	link, _ := body["verification_uri_complete"].(string)
	if link == "" {
		link, _ = body["verification_uri"].(string)
	}
	if status >= 400 || device == "" || link == "" {
		return nil, fmt.Errorf("feishu: no code to scan (HTTP %d, %v %v)", status, body["error"], body["error_description"])
	}
	u, err := url.Parse(link)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	if body["verification_uri_complete"] == nil {
		if code, _ := body["user_code"].(string); code != "" {
			q.Set("user_code", code)
		}
	}
	addons, err := packAddons()
	if err != nil {
		return nil, err
	}
	for k, v := range map[string]string{"from": "sdk", "source": "node-sdk", "tp": "sdk", "name": cfg.Name, "desc": cfg.Desc, "addons": addons, "createOnly": "true"} {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	r.URL, r.device = u.String(), device
	expires, interval := number(body["expires_in"], number(body["expire_in"], 600)), number(body["interval"], 5)
	r.Expires = time.Now().Add(time.Duration(expires) * time.Second)
	r.Interval = time.Duration(interval) * time.Second
	return r, nil
}

// packAddons is what the app asks for, as the platform's SDKs pack it: JSON, gzip, base64url.
func packAddons() (string, error) {
	addons := map[string]any{"preset": false, "scopes": map[string]any{"tenant": scopes},
		"events": map[string]any{"items": map[string]any{"tenant": events}}, "callbacks": map[string]any{"items": callbacks}}
	raw, err := json.Marshal(addons)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(raw)
	w.Close()
	return base64.RawURLEncoding.EncodeToString(buf.Bytes()), nil
}

func number(v any, or int) int {
	switch x := v.(type) {
	case float64:
		if x > 0 {
			return int(x)
		}
	case string:
		if n, err := strconv.Atoi(x); err == nil && n > 0 {
			return n
		}
	}
	return or
}

// Wait polls until the code is scanned and the app made, it expires, or ctx ends.
func (r *Registration) Wait(ctx context.Context) (Credentials, error) {
	interval := r.Interval
	for {
		if time.Now().After(r.Expires) {
			return Credentials{}, ErrExpired
		}
		status, body, err := r.post(ctx, url.Values{"action": {"poll"}, "device_code": {r.device}})
		if ctx.Err() != nil {
			return Credentials{}, ctx.Err()
		}
		if err == nil {
			e, _ := body["error"].(string)
			switch e {
			case "expired_token":
				return Credentials{}, ErrExpired
			case "access_denied":
				return Credentials{}, ErrDenied
			}
			info, _ := body["user_info"].(map[string]any)
			brand, _ := info["tenant_brand"].(string)
			if brand == "" {
				brand, _ = body["tenant_brand"].(string)
			}
			brand = strings.ToLower(brand)
			id, _ := body["client_id"].(string)
			secret, _ := body["client_secret"].(string)
			if id != "" && secret != "" && status < 400 {
				c := Credentials{AppID: id, AppSecret: secret, Brand: r.brand}
				if brand == "feishu" || brand == "lark" {
					c.Brand = brand
				}
				c.OwnerOpenID, _ = info["open_id"].(string)
				c.OwnerName, _ = info["name"].(string)
				return c, nil
			}
			if (brand == "feishu" || brand == "lark") && brand != r.brand {
				r.brand = brand // the scanner is on the other platform: ask there
				continue
			}
			switch e {
			case "authorization_pending", "":
			case "slow_down":
				interval += 5 * time.Second
			default:
				desc, _ := body["error_description"].(string)
				return Credentials{}, fmt.Errorf("feishu: registration: %s %s", e, desc)
			}
		}
		select {
		case <-ctx.Done():
			return Credentials{}, ctx.Err()
		case <-time.After(interval):
		}
	}
}

// post calls the registration endpoint with a form.
func (r *Registration) post(ctx context.Context, form url.Values) (int, map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.cfg.base(r.brand)+"/oauth/v1/app/registration", strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := r.cfg.HTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	out := map[string]any{}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	json.Unmarshal(b, &out)
	return res.StatusCode, out, nil
}
