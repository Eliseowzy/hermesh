// Package weixinfake is a WeChat iLink gateway and media CDN for tests: QR sign-in (with a
// pairing code when asked), long-polled messages, sending, and media encrypted as WeChat does.
// Tests drive it from Go, or over HTTP under /e2e/ when the app under test runs elsewhere.
package weixinfake

import (
	"crypto/aes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Sent is a message the bot sent, with its file as the recipient sees it.
type Sent struct {
	To           string `json:"to"`
	ContextToken string `json:"context_token"`
	// Type is "text", "image", "video" or "file".
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	Name string `json:"name,omitempty"`
	Data []byte `json:"data,omitempty"`
	// KeyOK: the message's key opens the uploaded file.
	KeyOK bool `json:"key_ok"`
}

// Typing is the bot shown typing to a person (On), or stopped being shown.
type Typing struct {
	To string `json:"to"`
	On bool   `json:"on"`
}

// Fake is the gateway; URL is its address, and the CDN's is URL+"/c2c".
type Fake struct {
	srv *httptest.Server
	URL string

	mu      sync.Mutex
	qrs     int
	qr      string // the code up now
	status  string // how it stands: wait, scaned, need_verifycode, confirmed, expired
	code    string // the pairing code the phone shows, when one is asked for
	tries   int
	owner   string
	token   string
	bots    int
	stale   bool
	inbox   []json.RawMessage
	notify  chan struct{}
	seq     int64
	tokens  map[string]string // context token by person
	uploads map[string]upload // by upload param
	files   map[string][]byte // ciphertext on the CDN, by download param
	sent    []Sent
	started int
	typing  []Typing
	configs int // getconfig calls
}

type upload struct {
	key  []byte
	data []byte
}

// New starts a fake; Close it.
func New() *Fake {
	f := &Fake{status: "wait", notify: make(chan struct{}, 1), tokens: map[string]string{}, uploads: map[string]upload{}, files: map[string][]byte{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	f.URL = f.srv.URL
	return f
}

func (f *Fake) Close() { f.srv.Close() }

// QR is the code up now: what it says.
func (f *Fake) QR() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.URL + "/qr/" + f.qr
}

// Scan is the owner scanning the code up now with WeChat. code, when not empty, is the pairing
// code the phone then shows and asks to be typed; the scan is confirmed once it is (or at once).
func (f *Fake) Scan(owner, code string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.owner, f.code = owner, code
	if code != "" {
		f.status = "need_verifycode"
	} else {
		f.status = "confirmed"
	}
}

// Expire makes the code up now expire, as one not scanned in time does.
func (f *Fake) Expire() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = "expired"
}

// Revoke makes the bot's token stop working.
func (f *Fake) Revoke() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stale = true
}

// Token is the bot's token, once signed in.
func (f *Fake) Token() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.token
}

// Started is how many times a bot said it started taking messages.
func (f *Fake) Started() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.started
}

// Sent is what the bot sent, in order.
func (f *Fake) Sent() []Sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Sent(nil), f.sent...)
}

// Typing is what showed the bot typing, in order.
func (f *Fake) Typing() []Typing {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Typing(nil), f.typing...)
}

// Configs is how many times the bot asked for its config (a typing ticket).
func (f *Fake) Configs() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.configs
}

// Text is from writing words to the bot; it returns the message's id.
func (f *Fake) Text(from, text string) string {
	return f.deliver(from, []any{map[string]any{"type": 1, "text_item": map[string]any{"text": text}}})
}

// Voice is a voice message, with WeChat's transcription of it.
func (f *Fake) Voice(from, transcript string) string {
	return f.deliver(from, []any{map[string]any{"type": 3, "voice_item": map[string]any{"text": transcript, "media": map[string]any{"encrypt_query_param": "v"}}}})
}

// Image is from sending a picture: put on the CDN encrypted, its key as hex in aeskey.
func (f *Fake) Image(from string, data []byte) string {
	param, key := f.store(data)
	return f.deliver(from, []any{map[string]any{"type": 2, "image_item": map[string]any{
		"aeskey": hex.EncodeToString(key), "media": map[string]any{"encrypt_query_param": param}, "mid_size": len(data)}}})
}

// File is from sending a file: its key as base64 of its hex, as WeChat writes it.
func (f *Fake) File(from, name string, data []byte) string {
	param, key := f.store(data)
	return f.deliver(from, []any{map[string]any{"type": 4, "file_item": map[string]any{
		"file_name": name, "len": strconv.Itoa(len(data)),
		"media": map[string]any{"encrypt_query_param": param, "aes_key": base64.StdEncoding.EncodeToString([]byte(hex.EncodeToString(key)))}}}})
}

// Video is from sending a video: its key as base64 of the 16 bytes.
func (f *Fake) Video(from string, data []byte) string {
	param, key := f.store(data)
	return f.deliver(from, []any{map[string]any{"type": 5, "video_item": map[string]any{
		"video_size": len(data), "media": map[string]any{"encrypt_query_param": param, "aes_key": base64.StdEncoding.EncodeToString(key)}}}})
}

func (f *Fake) store(data []byte) (string, []byte) {
	key := []byte("0123456789abcdef")
	f.mu.Lock()
	defer f.mu.Unlock()
	param := fmt.Sprintf("in-%d", len(f.files)+1)
	f.files[param] = encrypt(data, key)
	return param, key
}

func (f *Fake) deliver(from string, items []any) string {
	f.mu.Lock()
	f.seq++
	id := strconv.FormatInt(7000000000000000000+f.seq, 10)
	tok := fmt.Sprintf("ctx-%s-%d", from, f.seq)
	f.tokens[from] = tok
	// The id is a uint64 on the wire: a number past what a float holds exactly.
	m := fmt.Sprintf(`{"seq":%d,"message_id":%s,"from_user_id":%q,"to_user_id":"bot","create_time_ms":%d,"message_type":1,"message_state":2,"context_token":%q,"item_list":%s}`,
		f.seq, id, from, time.Now().UnixMilli(), tok, mustJSON(items))
	f.inbox = append(f.inbox, json.RawMessage(m))
	f.mu.Unlock()
	select {
	case f.notify <- struct{}{}:
	default:
	}
	return id
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var in map[string]json.RawMessage
	json.Unmarshal(body, &in)
	reply := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	path := r.URL.Path
	// The bot's own calls carry its token; signing in does not.
	if strings.HasPrefix(path, "/ilink/bot/") && !strings.HasPrefix(path, "/ilink/bot/get_") {
		f.mu.Lock()
		authed := f.token != "" && r.Header.Get("Authorization") == "Bearer "+f.token && r.Header.Get("AuthorizationType") == "ilink_bot_token"
		stale := f.stale
		f.mu.Unlock()
		if !authed || stale {
			reply(map[string]any{"ret": -14, "errcode": -14, "errmsg": "session timeout"})
			return
		}
	}
	switch path {
	case "/ilink/bot/get_bot_qrcode":
		f.mu.Lock()
		f.qrs++
		f.qr, f.status, f.tries = fmt.Sprintf("qr%d", f.qrs), "wait", 0
		q := f.qr
		f.mu.Unlock()
		reply(map[string]any{"qrcode": q, "qrcode_img_content": f.URL + "/qr/" + q})
	case "/ilink/bot/get_qrcode_status":
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.URL.Query().Get("qrcode") != f.qr {
			reply(map[string]any{"status": "expired"})
			return
		}
		switch f.status {
		case "need_verifycode":
			if got := r.URL.Query().Get("verify_code"); got != "" {
				if got == f.code {
					f.status = "confirmed"
				} else if f.tries++; f.tries >= 3 {
					f.status = "verify_code_blocked"
				}
			}
		case "expired":
			reply(map[string]any{"status": "expired"})
			return
		}
		if f.status != "confirmed" {
			reply(map[string]any{"status": f.status})
			return
		}
		if f.token == "" || f.stale {
			f.bots++
			f.token, f.stale = fmt.Sprintf("bot-token-%d", f.bots), false
		}
		f.status = "wait"
		f.qr = ""
		reply(map[string]any{"status": "confirmed", "bot_token": f.token, "ilink_bot_id": "bot-of-" + f.owner, "ilink_user_id": f.owner, "baseurl": f.URL})
	case "/ilink/bot/msg/notifystart":
		f.mu.Lock()
		f.started++
		f.mu.Unlock()
		reply(map[string]any{"ret": 0})
	case "/ilink/bot/msg/notifystop":
		reply(map[string]any{"ret": 0})
	case "/ilink/bot/getupdates":
		var cursor string
		json.Unmarshal(in["get_updates_buf"], &cursor)
		n, _ := strconv.Atoi(cursor)
		deadline := time.After(2 * time.Second)
		for {
			f.mu.Lock()
			if n < len(f.inbox) {
				msgs := append([]json.RawMessage(nil), f.inbox[n:]...)
				next := len(f.inbox)
				f.mu.Unlock()
				reply(map[string]any{"ret": 0, "msgs": msgs, "get_updates_buf": strconv.Itoa(next), "longpolling_timeout_ms": 2000})
				return
			}
			f.mu.Unlock()
			select {
			case <-f.notify:
			case <-deadline:
				reply(map[string]any{"ret": 0, "msgs": []any{}, "get_updates_buf": cursor})
				return
			case <-r.Context().Done():
				return
			}
		}
	case "/ilink/bot/sendmessage":
		f.sendMessage(in["msg"], reply)
	case "/ilink/bot/getconfig":
		// A typing ticket, for someone who wrote, given their context token.
		var req struct {
			To    string `json:"ilink_user_id"`
			Token string `json:"context_token"`
		}
		json.Unmarshal(body, &req)
		f.mu.Lock()
		f.configs++
		ok := req.Token != "" && f.tokens[req.To] == req.Token
		f.mu.Unlock()
		if !ok {
			reply(map[string]any{"ret": -1, "errmsg": "no context token"})
			return
		}
		reply(map[string]any{"ret": 0, "typing_ticket": "typing-" + req.To})
	case "/ilink/bot/sendtyping":
		var req struct {
			To     string `json:"ilink_user_id"`
			Ticket string `json:"typing_ticket"`
			Status int    `json:"status"`
		}
		json.Unmarshal(body, &req)
		if req.Ticket != "typing-"+req.To || req.Status != 1 && req.Status != 2 {
			reply(map[string]any{"ret": -1, "errmsg": "bad typing request"})
			return
		}
		f.mu.Lock()
		f.typing = append(f.typing, Typing{To: req.To, On: req.Status == 1})
		f.mu.Unlock()
		reply(map[string]any{"ret": 0})
	case "/ilink/bot/getuploadurl":
		var req struct {
			Filekey string `json:"filekey"`
			Type    int    `json:"media_type"`
			AESKey  string `json:"aeskey"`
			RawSize int    `json:"rawsize"`
			Size    int    `json:"filesize"`
		}
		json.Unmarshal(body, &req)
		key, err := hex.DecodeString(req.AESKey)
		if err != nil || len(key) != 16 || req.Filekey == "" || req.Size < req.RawSize {
			reply(map[string]any{"ret": -1, "errmsg": "bad upload request"})
			return
		}
		param := "up-" + req.Filekey
		f.mu.Lock()
		f.uploads[param] = upload{key: key}
		f.mu.Unlock()
		reply(map[string]any{"ret": 0, "upload_param": param})
	case "/c2c/upload":
		param := r.URL.Query().Get("encrypted_query_param")
		f.mu.Lock()
		u, ok := f.uploads[param]
		f.mu.Unlock()
		plain, err := decrypt(body, u.key)
		if !ok || err != nil || r.URL.Query().Get("filekey") == "" {
			w.Header().Set("x-error-message", "bad upload")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		u.data = plain
		f.uploads[param] = u
		f.mu.Unlock()
		w.Header().Set("x-encrypted-param", "dl-"+strings.TrimPrefix(param, "up-"))
	case "/c2c/download":
		f.mu.Lock()
		data, ok := f.files[r.URL.Query().Get("encrypted_query_param")]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Write(data)
	case "/e2e/scan":
		// {"owner": "...", "code": "..."}: the owner scans the code up now.
		var p struct{ Owner, Code string }
		json.Unmarshal(body, &p)
		if p.Owner == "" {
			p.Owner = "wx-owner"
		}
		f.Scan(p.Owner, p.Code)
		reply(map[string]any{"ok": true})
	case "/e2e/text":
		var p struct{ From, Text string }
		json.Unmarshal(body, &p)
		reply(map[string]any{"id": f.Text(p.From, p.Text)})
	case "/e2e/image":
		var p struct {
			From string
			Data []byte
		}
		json.Unmarshal(body, &p)
		reply(map[string]any{"id": f.Image(p.From, p.Data)})
	case "/e2e/file":
		var p struct {
			From, Name string
			Data       []byte
		}
		json.Unmarshal(body, &p)
		reply(map[string]any{"id": f.File(p.From, p.Name, p.Data)})
	case "/e2e/sent":
		reply(f.Sent())
	case "/e2e/revoke":
		f.Revoke()
		reply(map[string]any{"ok": true})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *Fake) sendMessage(raw json.RawMessage, reply func(any)) {
	var m struct {
		To       string `json:"to_user_id"`
		ClientID string `json:"client_id"`
		Type     int    `json:"message_type"`
		State    int    `json:"message_state"`
		Token    string `json:"context_token"`
		Items    []struct {
			Type int `json:"type"`
			Text *struct {
				Text string `json:"text"`
			} `json:"text_item"`
			Image *struct{ Media media } `json:"image_item"`
			Video *struct{ Media media } `json:"video_item"`
			File  *struct {
				Media media
				Name  string `json:"file_name"`
				Len   string `json:"len"`
			} `json:"file_item"`
		} `json:"item_list"`
	}
	if json.Unmarshal(raw, &m) != nil || m.To == "" || m.ClientID == "" || m.Type != 2 || m.State != 2 || len(m.Items) != 1 {
		reply(map[string]any{"ret": -1, "errmsg": "a message carries one item, from the bot, finished"})
		return
	}
	it := m.Items[0]
	s := Sent{To: m.To, ContextToken: m.Token}
	f.mu.Lock()
	defer f.mu.Unlock()
	open := func(md media) {
		u, ok := f.uploads["up-"+strings.TrimPrefix(md.Param, "dl-")]
		if !ok {
			return
		}
		s.Data = u.data
		raw, err := base64.StdEncoding.DecodeString(md.AESKey)
		if err != nil {
			return
		}
		k, err := hex.DecodeString(string(raw))
		s.KeyOK = err == nil && string(k) == string(u.key) && md.Encrypt == 1
	}
	switch {
	case it.Type == 1 && it.Text != nil:
		s.Type, s.Text = "text", it.Text.Text
	case it.Type == 2 && it.Image != nil:
		s.Type = "image"
		open(it.Image.Media)
	case it.Type == 5 && it.Video != nil:
		s.Type = "video"
		open(it.Video.Media)
	case it.Type == 4 && it.File != nil:
		s.Type, s.Name = "file", it.File.Name
		open(it.File.Media)
		if it.File.Len != strconv.Itoa(len(s.Data)) {
			s.KeyOK = false
		}
	default:
		reply(map[string]any{"ret": -1, "errmsg": "unknown item"})
		return
	}
	f.sent = append(f.sent, s)
	reply(map[string]any{"ret": 0})
}

type media struct {
	Param   string `json:"encrypt_query_param"`
	AESKey  string `json:"aes_key"`
	Encrypt int    `json:"encrypt_type"`
}

func encrypt(plain, key []byte) []byte {
	b, _ := aes.NewCipher(key)
	pad := 16 - len(plain)%16
	buf := append(append([]byte(nil), plain...), make([]byte, pad)...)
	for i := len(plain); i < len(buf); i++ {
		buf[i] = byte(pad)
	}
	for i := 0; i < len(buf); i += 16 {
		b.Encrypt(buf[i:i+16], buf[i:i+16])
	}
	return buf
}

func decrypt(data, key []byte) ([]byte, error) {
	b, err := aes.NewCipher(key)
	if err != nil || len(data)%16 != 0 || len(data) == 0 {
		return nil, fmt.Errorf("not AES-128-ECB")
	}
	out := make([]byte, len(data))
	for i := 0; i < len(data); i += 16 {
		b.Decrypt(out[i:i+16], data[i:i+16])
	}
	pad := int(out[len(out)-1])
	if pad < 1 || pad > 16 {
		return nil, fmt.Errorf("bad padding")
	}
	return out[:len(out)-pad], nil
}
