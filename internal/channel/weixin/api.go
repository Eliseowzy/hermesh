package weixin

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/hermeshai/hermesh/internal/channel"
)

// The iLink bot gateway WeChat's bots talk to: JSON over HTTPS, as Tencent's own channel plugin
// (@tencent-weixin/openclaw-weixin) uses it. Media goes through WeChat's CDN, encrypted with
// AES-128-ECB under a key that travels in the message.

const (
	// DefaultBase is the gateway; a login may name a nearer one.
	DefaultBase = "https://ilinkai.weixin.qq.com"
	// DefaultCDN is where media is uploaded and, when a message names no full address, fetched.
	DefaultCDN = "https://novac2c.cdn.weixin.qq.com/c2c"

	channelVersion = "0.1.0"
	botAgent       = "Hermesh/" + channelVersion
	// errStale is the gateway saying the bot's token no longer works: it is scanned for again.
	errStale = -14
)

// Item types of a message, and media types of an upload.
const (
	itemText  = 1
	itemImage = 2
	itemVoice = 3
	itemFile  = 4
	itemVideo = 5

	uploadImage = 1
	uploadVideo = 2
	uploadFile  = 3

	msgUser = 1
	msgBot  = 2
	// stateFinish: a message sent whole, not streamed.
	stateFinish = 2
)

// apiError is the gateway's answer when ret or errcode is not 0.
type apiError struct {
	Ret, Code int
	Msg       string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("weixin: ret=%d errcode=%d %s", e.Ret, e.Code, e.Msg)
}

func (e *apiError) stale() bool { return e.Ret == errStale || e.Code == errStale }

// checkRet turns a body's ret/errcode into an error.
func checkRet(ret, code int, msg string) error {
	if ret == 0 && code == 0 {
		return nil
	}
	e := &apiError{Ret: ret, Code: code, Msg: msg}
	if e.stale() {
		return fmt.Errorf("%w: %v", channel.ErrUnauthorized, e)
	}
	return e
}

// headers are what every gateway call carries: who is calling, and a random UIN per call.
func headers(token string) http.Header {
	var n [4]byte
	rand.Read(n[:])
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	h.Set("iLink-App-Id", "bot")
	h.Set("iLink-App-ClientVersion", "256") // 0.1.0 as major<<16 | minor<<8 | patch
	h.Set("X-WECHAT-UIN", base64.StdEncoding.EncodeToString([]byte(strconv.FormatUint(uint64(binary.BigEndian.Uint32(n[:])), 10))))
	h.Set("AuthorizationType", "ilink_bot_token")
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	return h
}

var baseInfo = map[string]string{"channel_version": channelVersion, "bot_agent": botAgent}

// client calls the gateway for one bot.
type client struct {
	base, cdn, token string
	http             *http.Client
}

// post sends body (with base_info) to endpoint and decodes the answer into out.
func (c *client) post(ctx context.Context, endpoint string, body map[string]any, timeout time.Duration, out any) error {
	body["base_info"] = baseInfo
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/"+endpoint, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header = headers(c.token)
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: HTTP %d", channel.ErrUnauthorized, res.StatusCode)
	case res.StatusCode == http.StatusTooManyRequests:
		return &channel.RateLimited{After: 5 * time.Second}
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("weixin: %s: HTTP %d", endpoint, res.StatusCode)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

// wxMessage is a message as the gateway states it.
type wxMessage struct {
	Seq          int64    `json:"seq"`
	MessageID    looseID  `json:"message_id"`
	From         string   `json:"from_user_id"`
	To           string   `json:"to_user_id"`
	ClientID     string   `json:"client_id"`
	CreateMs     int64    `json:"create_time_ms"`
	GroupID      string   `json:"group_id"`
	Type         int      `json:"message_type"`
	State        int      `json:"message_state"`
	Items        []wxItem `json:"item_list"`
	ContextToken string   `json:"context_token"`
}

// looseID is an id the gateway writes as a number (a uint64) or as a string.
type looseID string

func (l *looseID) UnmarshalJSON(b []byte) error {
	*l = looseID(strings.Trim(string(b), `"`))
	if *l == "null" {
		*l = ""
	}
	return nil
}

type wxItem struct {
	Type int `json:"type"`
	Text *struct {
		Text string `json:"text"`
	} `json:"text_item,omitempty"`
	Image *struct {
		Media   *cdnMedia `json:"media,omitempty"`
		AESKey  string    `json:"aeskey,omitempty"`
		MidSize int64     `json:"mid_size,omitempty"`
	} `json:"image_item,omitempty"`
	Voice *struct {
		Media *cdnMedia `json:"media,omitempty"`
		Text  string    `json:"text,omitempty"`
	} `json:"voice_item,omitempty"`
	File *struct {
		Media *cdnMedia `json:"media,omitempty"`
		Name  string    `json:"file_name,omitempty"`
		Len   string    `json:"len,omitempty"`
	} `json:"file_item,omitempty"`
	Video *struct {
		Media *cdnMedia `json:"media,omitempty"`
		Size  int64     `json:"video_size,omitempty"`
	} `json:"video_item,omitempty"`
}

// cdnMedia is a file on the CDN. AESKey is base64: of the 16 bytes, or of their hex.
type cdnMedia struct {
	Param   string `json:"encrypt_query_param,omitempty"`
	AESKey  string `json:"aes_key,omitempty"`
	Encrypt int    `json:"encrypt_type,omitempty"`
	FullURL string `json:"full_url,omitempty"`
}

type updates struct {
	Ret       int         `json:"ret"`
	Code      int         `json:"errcode"`
	Msg       string      `json:"errmsg"`
	Msgs      []wxMessage `json:"msgs"`
	Buf       string      `json:"get_updates_buf"`
	TimeoutMs int         `json:"longpolling_timeout_ms"`
}

// getUpdates waits up to wait for messages after cursor. A wait that ends with nothing is not an
// error: the gateway holds the call until there is something or its own time is up.
func (c *client) getUpdates(ctx context.Context, cursor string, wait time.Duration) (updates, error) {
	var u updates
	err := c.post(ctx, "ilink/bot/getupdates", map[string]any{"get_updates_buf": cursor}, wait+5*time.Second, &u)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return updates{}, nil
		}
		return u, err
	}
	return u, checkRet(u.Ret, u.Code, u.Msg)
}

// send sends one message of one item to a person; its id is the client id given.
func (c *client) send(ctx context.Context, to, contextToken string, item map[string]any) (string, error) {
	id := "hermesh-" + randomHex(8)
	msg := map[string]any{
		"from_user_id": "", "to_user_id": to, "client_id": id,
		"message_type": msgBot, "message_state": stateFinish, "item_list": []any{item},
	}
	if contextToken != "" {
		msg["context_token"] = contextToken
	}
	var r struct {
		Ret  int    `json:"ret"`
		Code int    `json:"errcode"`
		Msg  string `json:"errmsg"`
	}
	if err := c.post(ctx, "ilink/bot/sendmessage", map[string]any{"msg": msg}, 15*time.Second, &r); err != nil {
		return "", err
	}
	if err := checkRet(r.Ret, r.Code, r.Msg); err != nil {
		if errors.Is(err, channel.ErrUnauthorized) {
			return "", err
		}
		return "", &channel.Permanent{Err: err}
	}
	return id, nil
}

// typingTicket is what showing a person the bot typing takes; "" when the gateway gives none.
func (c *client) typingTicket(ctx context.Context, to, contextToken string) (string, error) {
	var r struct {
		Ret    int    `json:"ret"`
		Code   int    `json:"errcode"`
		Msg    string `json:"errmsg"`
		Ticket string `json:"typing_ticket"`
	}
	if err := c.post(ctx, "ilink/bot/getconfig", map[string]any{"ilink_user_id": to, "context_token": contextToken}, 10*time.Second, &r); err != nil {
		return "", err
	}
	return r.Ticket, checkRet(r.Ret, r.Code, r.Msg)
}

// typing shows the person the bot typing, or stops showing it.
func (c *client) typing(ctx context.Context, to, ticket string, on bool) error {
	status := 2
	if on {
		status = 1
	}
	var r struct {
		Ret  int    `json:"ret"`
		Code int    `json:"errcode"`
		Msg  string `json:"errmsg"`
	}
	if err := c.post(ctx, "ilink/bot/sendtyping", map[string]any{"ilink_user_id": to, "typing_ticket": ticket, "status": status}, 10*time.Second, &r); err != nil {
		return err
	}
	return checkRet(r.Ret, r.Code, r.Msg)
}

// notify tells the gateway the bot starts or stops taking messages ("notifystart",
// "notifystop"); it only logs on the gateway's side, so a failure is not one.
func (c *client) notify(ctx context.Context, what string) {
	_ = c.post(ctx, "ilink/bot/msg/"+what, map[string]any{}, 10*time.Second, nil)
}

// uploaded is a file put on the CDN, as a message names it.
type uploaded struct {
	param      string
	key        []byte
	size       int64 // the file's
	cipherSize int64
}

// upload encrypts data and puts it on the CDN for the person to.
func (c *client) upload(ctx context.Context, data []byte, mediaType int, to string) (uploaded, error) {
	key := make([]byte, 16)
	rand.Read(key)
	sum := md5.Sum(data)
	cipherText := encrypt(data, key)
	filekey := randomHex(16)
	var r struct {
		Ret     int    `json:"ret"`
		Code    int    `json:"errcode"`
		Msg     string `json:"errmsg"`
		Param   string `json:"upload_param"`
		FullURL string `json:"upload_full_url"`
	}
	err := c.post(ctx, "ilink/bot/getuploadurl", map[string]any{
		"filekey": filekey, "media_type": mediaType, "to_user_id": to,
		"rawsize": len(data), "rawfilemd5": hex.EncodeToString(sum[:]), "filesize": len(cipherText),
		"no_need_thumb": true, "aeskey": hex.EncodeToString(key),
	}, 15*time.Second, &r)
	if err == nil {
		err = checkRet(r.Ret, r.Code, r.Msg)
	}
	if err != nil {
		return uploaded{}, err
	}
	target := strings.TrimSpace(r.FullURL)
	if target == "" {
		if r.Param == "" {
			return uploaded{}, errors.New("weixin: getuploadurl gave no address")
		}
		target = c.cdn + "/upload?encrypted_query_param=" + url.QueryEscape(r.Param) + "&filekey=" + url.QueryEscape(filekey)
	}
	var param string
	for try := 1; ; try++ {
		param, err = c.put(ctx, target, cipherText)
		if err == nil || try == 3 || errors.As(err, new(*channel.Permanent)) {
			break
		}
	}
	if err != nil {
		return uploaded{}, err
	}
	return uploaded{param: param, key: key, size: int64(len(data)), cipherSize: int64(len(cipherText))}, nil
}

// put posts ciphertext to the CDN; the answer's x-encrypted-param is how a message names it.
func (c *client) put(ctx context.Context, target string, body []byte) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	res, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 400 && res.StatusCode < 500 {
		return "", &channel.Permanent{Err: fmt.Errorf("weixin: CDN upload: HTTP %d %s", res.StatusCode, res.Header.Get("x-error-message"))}
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("weixin: CDN upload: HTTP %d", res.StatusCode)
	}
	param := res.Header.Get("x-encrypted-param")
	if param == "" {
		return "", errors.New("weixin: the CDN gave no x-encrypted-param")
	}
	return param, nil
}

// fetch downloads a file from the CDN, at most max bytes.
func (c *client) fetch(ctx context.Context, target string, max int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	// The address carries its own authorization: the bot's token is not sent to the CDN.
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("weixin: CDN download: HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, channel.ErrTooLarge
	}
	return data, nil
}

// encrypt is AES-128-ECB with PKCS7 padding.
func encrypt(plain, key []byte) []byte {
	b, _ := aes.NewCipher(key)
	pad := 16 - len(plain)%16
	buf := make([]byte, len(plain)+pad)
	copy(buf, plain)
	for i := len(plain); i < len(buf); i++ {
		buf[i] = byte(pad)
	}
	for i := 0; i < len(buf); i += 16 {
		b.Encrypt(buf[i:i+16], buf[i:i+16])
	}
	return buf
}

// decrypt undoes encrypt. Padding that does not check out is left on: a few bytes too many at
// the end of an image or a file harm less than losing it.
func decrypt(data, key []byte) ([]byte, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	if len(data)%16 != 0 {
		return nil, errors.New("weixin: the encrypted file is not whole blocks")
	}
	out := make([]byte, len(data))
	for i := 0; i < len(data); i += 16 {
		b.Decrypt(out[i:i+16], data[i:i+16])
	}
	if n := len(out); n > 0 {
		pad := int(out[n-1])
		if pad >= 1 && pad <= 16 && bytes.Equal(out[n-pad:], bytes.Repeat([]byte{byte(pad)}, pad)) {
			return out[:n-pad], nil
		}
	}
	return out, nil
}

// mediaKey reads a file's key, as hex (an image's aeskey) or as media.aes_key: base64 of the 16
// bytes, or of their 32 hex digits. nil: the file is not encrypted.
func mediaKey(hexKey string, m *cdnMedia) []byte {
	if k, err := hex.DecodeString(hexKey); err == nil && len(k) == 16 {
		return k
	}
	if m == nil || m.AESKey == "" {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(m.AESKey)
	if err != nil {
		return nil
	}
	if len(raw) == 16 {
		return raw
	}
	if k, err := hex.DecodeString(string(raw)); err == nil && len(k) == 16 {
		return k
	}
	return nil
}

// sentKey is how a message being sent names its file's key: base64 of the key's hex, as
// WeChat's own clients write it.
func sentKey(key []byte) string {
	return base64.StdEncoding.EncodeToString([]byte(hex.EncodeToString(key)))
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
