package feishu

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/hermeshai/hermesh/internal/channel"
)

// The long connection (docs/her-channels.md §6.6): a WebSocket whose frames are protobuf
// (pbbp2.Frame). Method 0 is control (ping, pong); method 1 carries an event or a card's
// callback, which is answered on the same connection with the frame sent back, its payload the
// answer.

type frame struct {
	seq, logID      uint64
	service, method int32
	headers         [][2]string
	encoding, typ   string
	payload         []byte
	logIDNew        string
}

func (f frame) header(k string) string {
	for _, h := range f.headers {
		if h[0] == k {
			return h[1]
		}
	}
	return ""
}

func decodeFrame(b []byte) (frame, error) {
	var f frame
	for len(b) > 0 {
		num, wt, n := protowire.ConsumeTag(b)
		if n < 0 {
			return f, protowire.ParseError(n)
		}
		b = b[n:]
		switch wt {
		case protowire.VarintType:
			v, n := protowire.ConsumeVarint(b)
			if n < 0 {
				return f, protowire.ParseError(n)
			}
			b = b[n:]
			switch num {
			case 1:
				f.seq = v
			case 2:
				f.logID = v
			case 3:
				f.service = int32(v)
			case 4:
				f.method = int32(v)
			}
		case protowire.BytesType:
			v, n := protowire.ConsumeBytes(b)
			if n < 0 {
				return f, protowire.ParseError(n)
			}
			b = b[n:]
			switch num {
			case 5:
				var kv [2]string
				for h := v; len(h) > 0; {
					hn, _, m := protowire.ConsumeTag(h)
					if m < 0 {
						return f, protowire.ParseError(m)
					}
					h = h[m:]
					val, m := protowire.ConsumeBytes(h)
					if m < 0 {
						return f, protowire.ParseError(m)
					}
					h = h[m:]
					if hn == 1 || hn == 2 {
						kv[hn-1] = string(val)
					}
				}
				f.headers = append(f.headers, kv)
			case 6:
				f.encoding = string(v)
			case 7:
				f.typ = string(v)
			case 8:
				f.payload = append([]byte(nil), v...)
			case 9:
				f.logIDNew = string(v)
			}
		default:
			n := protowire.ConsumeFieldValue(num, wt, b)
			if n < 0 {
				return f, protowire.ParseError(n)
			}
			b = b[n:]
		}
	}
	return f, nil
}

func encodeFrame(f frame) []byte {
	var b []byte
	b = protowire.AppendVarint(protowire.AppendTag(b, 1, protowire.VarintType), f.seq)
	b = protowire.AppendVarint(protowire.AppendTag(b, 2, protowire.VarintType), f.logID)
	b = protowire.AppendVarint(protowire.AppendTag(b, 3, protowire.VarintType), uint64(uint32(f.service)))
	b = protowire.AppendVarint(protowire.AppendTag(b, 4, protowire.VarintType), uint64(uint32(f.method)))
	for _, h := range f.headers {
		var hb []byte
		hb = protowire.AppendString(protowire.AppendTag(hb, 1, protowire.BytesType), h[0])
		hb = protowire.AppendString(protowire.AppendTag(hb, 2, protowire.BytesType), h[1])
		b = protowire.AppendBytes(protowire.AppendTag(b, 5, protowire.BytesType), hb)
	}
	if f.encoding != "" {
		b = protowire.AppendString(protowire.AppendTag(b, 6, protowire.BytesType), f.encoding)
	}
	if f.typ != "" {
		b = protowire.AppendString(protowire.AppendTag(b, 7, protowire.BytesType), f.typ)
	}
	if f.payload != nil {
		b = protowire.AppendBytes(protowire.AppendTag(b, 8, protowire.BytesType), f.payload)
	}
	if f.logIDNew != "" {
		b = protowire.AppendString(protowire.AppendTag(b, 9, protowire.BytesType), f.logIDNew)
	}
	return b
}

// timing is how the server wants the connection kept: pings, and waits before connecting again.
// A pong may change it while the pings go on.
type timing struct {
	mu                    sync.Mutex
	ping, interval, nonce time.Duration
}

func (t *timing) get() (ping, interval, nonce time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ping, t.interval, t.nonce
}

func (t *timing) apply(raw json.RawMessage) {
	var c struct {
		PingInterval      *float64
		ReconnectInterval *float64
		ReconnectNonce    *float64
	}
	if json.Unmarshal(raw, &c) != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	set := func(v *float64, d *time.Duration, least float64) {
		if v != nil && *v >= least && *v <= 3600 {
			*d = time.Duration(*v * float64(time.Second))
		}
	}
	set(c.PingInterval, &t.ping, 1)
	set(c.ReconnectInterval, &t.interval, 0)
	set(c.ReconnectNonce, &t.nonce, 0)
}

// errNotReady is the platform not opening a long connection for the app yet; Reason says why.
type errNotReady struct{ Reason string }

func (e *errNotReady) Error() string { return e.Reason }

// endpoint asks for the long connection's address.
func (a *Adapter) endpoint(ctx context.Context, t *timing) (string, int32, error) {
	var r struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			URL          string          `json:"URL"`
			ClientConfig json.RawMessage `json:"ClientConfig"`
		} `json:"data"`
	}
	status, err := a.api.raw(ctx, "POST", "/callback/ws/endpoint", "application/json; charset=utf-8",
		jsonBody(map[string]string{"AppID": a.cfg.AppID, "AppSecret": a.cfg.AppSecret}), "", &r)
	if err != nil {
		return "", 0, err
	}
	switch {
	case r.Code == 0 && r.Data.URL != "":
	case r.Code == 0 || r.Code == 1 || r.Code == 1000040343 || status >= 500:
		return "", 0, fmt.Errorf("feishu: no long connection yet (HTTP %d, code %d)", status, r.Code)
	case authFailed[r.Code] || status == 401:
		return "", 0, fmt.Errorf("%w: %s", channel.ErrUnauthorized, r.Msg)
	default:
		return "", 0, &errNotReady{Reason: fmt.Sprintf("飞书还没有为这个应用打开长连接（%d %s）。请确认应用已发布，并在事件订阅里选择了“使用长连接接收”。", r.Code, r.Msg)}
	}
	t.apply(r.Data.ClientConfig)
	u, err := url.Parse(r.Data.URL)
	if err != nil {
		return "", 0, err
	}
	service, _ := strconv.Atoi(u.Query().Get("service_id"))
	return r.Data.URL, int32(service), nil
}

// Run keeps the long connection, connecting again when it drops, until ctx ends.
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
	t := &timing{ping: 120 * time.Second, interval: 120 * time.Second, nonce: 30 * time.Second}
	for fails := 0; ; {
		err := a.connect(ctx, sink, t, func() { fails = 0; report(channel.Connected, "") })
		if ctx.Err() != nil {
			return nil
		}
		var notReady *errNotReady
		switch {
		case errors.Is(err, channel.ErrUnauthorized):
			report(channel.Unauthorized, "")
			return err
		case errors.As(err, &notReady):
			report(channel.Failed, notReady.Reason)
			if !wait(time.Minute) {
				return nil
			}
			continue
		}
		a.log.Debug("feishu: connection", "err", err)
		if state == channel.Connected {
			report(channel.Reconnecting, "")
		}
		// The first try comes soon, as the server's nonce spreads it; the next ones further apart,
		// up to the server's interval.
		_, interval, nonce := t.get()
		d := time.Duration(rand.Int64N(int64(min(nonce, 5*time.Second)) + 1))
		if fails > 0 {
			d = min(time.Second<<min(fails, 7), max(interval, time.Second))
		}
		fails++
		if !wait(d) {
			return nil
		}
	}
}

// connect opens the connection and reads from it until it ends; connected is called once it is
// open.
func (a *Adapter) connect(ctx context.Context, sink channel.Sink, t *timing, connected func()) error {
	if _, err := a.Check(ctx); err != nil {
		return err
	}
	addr, service, err := a.endpoint(ctx, t)
	if err != nil {
		return err
	}
	dial, cancel := context.WithTimeout(ctx, 30*time.Second)
	conn, _, err := websocket.Dial(dial, addr, &websocket.DialOptions{HTTPClient: a.http})
	cancel()
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(16 << 20)
	connected()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	ping := func() error {
		return conn.Write(ctx, websocket.MessageBinary, encodeFrame(frame{service: service, headers: [][2]string{{"type", "ping"}}}))
	}
	go func() {
		for {
			every, _, _ := t.get()
			select {
			case <-ctx.Done():
				return
			case <-time.After(every):
				if ping() != nil {
					conn.CloseNow()
					return
				}
			}
		}
	}()
	parts := map[string][][]byte{}
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		f, err := decodeFrame(data)
		if err != nil {
			a.log.Debug("feishu: a frame", "err", err)
			continue
		}
		if f.method == 0 {
			if f.header("type") == "pong" && len(f.payload) > 0 {
				t.apply(f.payload)
			}
			continue
		}
		payload := f.payload
		if sum, _ := strconv.Atoi(f.header("sum")); sum > 1 && sum <= 1024 {
			id, seq := f.header("message_id"), 0
			seq, _ = strconv.Atoi(f.header("seq"))
			if parts[id] == nil {
				parts[id] = make([][]byte, sum)
			}
			if seq < 0 || seq >= len(parts[id]) {
				continue
			}
			parts[id][seq] = payload
			whole := true
			for _, p := range parts[id] {
				whole = whole && p != nil
			}
			if !whole {
				continue
			}
			payload = bytes.Join(parts[id], nil)
			delete(parts, id)
		}
		began := time.Now()
		answer := a.dispatch(ctx, sink, payload)
		resp := map[string]any{"code": 200}
		if answer != nil {
			b, _ := json.Marshal(answer)
			resp["data"] = base64.StdEncoding.EncodeToString(b)
		}
		f.headers = append(f.headers, [2]string{"biz_rt", strconv.FormatInt(time.Since(began).Milliseconds(), 10)})
		f.payload, _ = json.Marshal(resp)
		if err := conn.Write(ctx, websocket.MessageBinary, encodeFrame(f)); err != nil {
			return err
		}
	}
}
