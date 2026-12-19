package weixin_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hermeshai/hermesh/internal/channel"
	"github.com/hermeshai/hermesh/internal/channel/weixin"
	"github.com/hermeshai/hermesh/internal/channel/weixin/weixinfake"
)

type sink struct {
	mu     sync.Mutex
	msgs   []channel.Message
	states []channel.State
}

func (s *sink) Message(m channel.Message)        { s.mu.Lock(); s.msgs = append(s.msgs, m); s.mu.Unlock() }
func (s *sink) Click(channel.Click) string       { return "" }
func (s *sink) Joined(channel.Joined)            {}
func (s *sink) Left(channel.Left)                {}
func (s *sink) PlaceUpdated(channel.PlaceUpdate) {}
func (s *sink) Status(st channel.Status) {
	s.mu.Lock()
	s.states = append(s.states, st.State)
	s.mu.Unlock()
}

func (s *sink) message(t *testing.T, id string) channel.Message {
	t.Helper()
	var m channel.Message
	eventually(t, "message "+id, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, x := range s.msgs {
			if x.ID == id {
				m = x
				return true
			}
		}
		return false
	})
	return m
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never: %s", what)
}

// signIn scans the fake's code and returns the bot's credentials.
func signIn(t *testing.T, f *weixinfake.Fake, code string) weixin.Credentials {
	t.Helper()
	ctx := context.Background()
	l, err := weixin.Begin(ctx, weixin.LoginConfig{Base: f.URL, Poll: 10 * time.Millisecond, TTL: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if l.URL() != f.QR() || l.State() != weixin.Waiting {
		t.Fatalf("code %q (%s), want %q", l.URL(), l.State(), f.QR())
	}
	f.Scan("wx-lin", code)
	type res struct {
		c   weixin.Credentials
		err error
	}
	done := make(chan res, 1)
	go func() { c, err := l.Wait(ctx); done <- res{c, err} }()
	if code != "" {
		eventually(t, "asked for the pairing code", func() bool { return l.State() == weixin.NeedCode })
		l.Code("000000")
		eventually(t, "a wrong code", func() bool { return l.State() == weixin.BadCode })
		l.Code(code)
	}
	r := <-done
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.c.Owner != "wx-lin" || r.c.Token == "" || r.c.BotID == "" || r.c.Base != f.URL {
		t.Fatalf("credentials %+v", r.c)
	}
	return r.c
}

type memStore struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (s *memStore) Get(k string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[k], nil
}
func (s *memStore) Set(k string, v []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[k] = append([]byte(nil), v...)
	return nil
}

func run(t *testing.T, f *weixinfake.Fake, c weixin.Credentials, st *memStore) (*weixin.Adapter, *sink, context.CancelFunc, chan error) {
	t.Helper()
	a := weixin.New(weixin.Config{Token: c.Token, BotID: c.BotID, Owner: c.Owner, Base: c.Base, CDN: f.URL + "/c2c", Store: st, StateKey: "wx", PollTimeout: time.Second, TypingEvery: 100 * time.Millisecond})
	s := &sink{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx, s) }()
	t.Cleanup(cancel)
	return a, s, cancel, done
}

func TestSignInWithPairingCode(t *testing.T) {
	f := weixinfake.New()
	defer f.Close()
	signIn(t, f, "482913")
}

func TestExpiredCodeIsRefreshed(t *testing.T) {
	f := weixinfake.New()
	defer f.Close()
	l, err := weixin.Begin(context.Background(), weixin.LoginConfig{Base: f.URL, Poll: 10 * time.Millisecond, TTL: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	first := l.URL()
	done := make(chan error, 1)
	go func() { _, err := l.Wait(context.Background()); done <- err }()
	f.Expire()
	eventually(t, "a new code", func() bool { return l.URL() != first && l.URL() == f.QR() })
	f.Scan("wx-lin", "")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestMessagesAndMedia(t *testing.T) {
	f := weixinfake.New()
	defer f.Close()
	c := signIn(t, f, "")
	st := &memStore{m: map[string][]byte{}}
	a, s, cancel, done := run(t, f, c, st)
	if a.Kind() != "weixin" || a.Self().ID != c.BotID || a.Capabilities().Edit || a.Capabilities().Buttons {
		t.Fatalf("adapter %s %+v %+v", a.Kind(), a.Self(), a.Capabilities())
	}
	ctx := context.Background()

	m := s.message(t, f.Text("wx-lin", "帮我看看今天的日程"))
	if m.Place.Kind != channel.DM || m.Place.ID != "wx-lin" || m.From.ID != "wx-lin" || m.Text != "帮我看看今天的日程" || m.Time.IsZero() {
		t.Fatalf("text message %+v", m)
	}
	if v := s.message(t, f.Voice("wx-lin", "明天下午三点开会")); v.Text != "明天下午三点开会" {
		t.Fatalf("voice %+v", v)
	}
	img := []byte("\x89PNG\r\n\x1a\n a picture")
	doc := []byte("季度报告：营收增长 12%")
	vid := []byte("\x00\x00\x00\x18ftypmp42 a video")
	for _, tc := range []struct {
		id    string
		data  []byte
		image bool
		name  string
	}{
		{f.Image("wx-lin", img), img, true, ".jpg"},
		{f.File("wx-lin", "报告.txt", doc), doc, false, "报告.txt"},
		{f.Video("wx-lin", vid), vid, false, ".mp4"},
	} {
		m := s.message(t, tc.id)
		if len(m.Files) != 1 || m.Files[0].Image != tc.image || !strings.HasSuffix(m.Files[0].Name, tc.name) {
			t.Fatalf("files %+v", m.Files)
		}
		rc, err := a.Download(ctx, m, m.Files[0])
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(rc)
		rc.Close()
		if !bytes.Equal(got, tc.data) {
			t.Fatalf("%s: downloaded %q, want %q", m.Files[0].Name, got, tc.data)
		}
	}

	// A reply: its words (Markdown taken off, a long one in several messages), then each file
	// as a message of its own, all with the person's latest context token.
	dir := t.TempDir()
	png := filepath.Join(dir, "chart.png")
	pdf := filepath.Join(dir, "summary.pdf")
	mp4 := filepath.Join(dir, "demo.mp4")
	os.WriteFile(png, img, 0o600)
	os.WriteFile(pdf, doc, 0o600)
	os.WriteFile(mp4, vid, 0o600)
	long := strings.Repeat("这是很长的一段话。", 300) + "\n\n" + strings.Repeat("第二段。", 600)
	id, err := a.Send(ctx, m.Place, channel.Out{Kind: channel.Reply, Text: "## 结果\n**好的**，看 [文档](https://example.com/d)：\n- 一\n- 二\n\n" + long,
		Files: []channel.OutFile{{Path: png, Name: "chart.png", Image: true}, {Path: pdf, Name: "summary.pdf"}, {Path: mp4, Name: "demo.mp4"}}})
	if err != nil || id == "" {
		t.Fatalf("Send: %q %v", id, err)
	}
	sent := f.Sent()
	var texts []weixinfake.Sent
	var media []weixinfake.Sent
	for _, x := range sent {
		if x.To != "wx-lin" || !strings.HasPrefix(x.ContextToken, "ctx-wx-lin-") {
			t.Fatalf("sent to %q with token %q", x.To, x.ContextToken)
		}
		if x.Type == "text" {
			texts = append(texts, x)
		} else {
			media = append(media, x)
		}
	}
	if len(texts) < 2 || !strings.HasPrefix(texts[0].Text, "结果\n好的，看 文档（https://example.com/d）：\n• 一\n• 二") {
		t.Fatalf("texts: %d, first %.80q", len(texts), texts[0].Text)
	}
	for _, x := range texts {
		if n := len([]rune(x.Text)); n > 3800 {
			t.Fatalf("a text of %d characters", n)
		}
	}
	if len(media) != 3 || media[0].Type != "image" || media[1].Type != "file" || media[1].Name != "summary.pdf" || media[2].Type != "video" {
		t.Fatalf("media %+v", media)
	}
	for i, want := range [][]byte{img, doc, vid} {
		if !media[i].KeyOK || !bytes.Equal(media[i].Data, want) {
			t.Fatalf("%s: key ok %v, data %q", media[i].Type, media[i].KeyOK, media[i].Data)
		}
	}

	// After a restart, reading goes on where it stopped and the person can still be written to.
	cancel()
	<-done
	before := len(f.Sent())
	a2, s2, _, _ := run(t, f, c, st)
	later := f.Text("wx-lin", "还在吗")
	if got := s2.message(t, later); got.Text != "还在吗" {
		t.Fatalf("after a restart %+v", got)
	}
	s2.mu.Lock()
	n := len(s2.msgs)
	s2.mu.Unlock()
	if n != 1 {
		t.Fatalf("%d messages after a restart, want only the new one", n)
	}
	if _, err := a2.Send(ctx, m.Place, channel.Out{Kind: channel.Notice, Title: "已连接", Text: "在"}); err != nil {
		t.Fatal(err)
	}
	if last := f.Sent()[len(f.Sent())-1]; len(f.Sent()) != before+1 || last.Text != "【已连接】\n在" {
		t.Fatalf("notice %+v", last)
	}
}

// The bot shown typing, as movieclaw does it: a ticket from getconfig (asked for once and kept),
// "typing" at once and again every few seconds, and a cancel at the end.
func TestTyping(t *testing.T) {
	f := weixinfake.New()
	defer f.Close()
	a, s, _, _ := run(t, f, signIn(t, f, ""), &memStore{m: map[string][]byte{}})
	m := s.message(t, f.Text("wx-lin", "你好"))
	ctx := context.Background()
	a.Typing(ctx, m.Place, true)
	ons := func() int {
		n := 0
		for _, x := range f.Typing() {
			if x.To == "wx-lin" && x.On {
				n++
			}
		}
		return n
	}
	eventually(t, "typing shown again", func() bool { return ons() >= 3 })
	a.Typing(ctx, m.Place, false)
	stopped := func() bool { ty := f.Typing(); return len(ty) > 0 && !ty[len(ty)-1].On }
	eventually(t, "typing stopped", stopped)
	n := len(f.Typing())
	time.Sleep(300 * time.Millisecond)
	if len(f.Typing()) != n {
		t.Fatalf("typing went on after it stopped: %+v", f.Typing()[n:])
	}

	// Started and stopped at once, again and again: it ends stopped, on the ticket kept.
	for range 5 {
		a.Typing(ctx, m.Place, true)
		a.Typing(ctx, m.Place, false)
	}
	time.Sleep(300 * time.Millisecond)
	if !stopped() || f.Configs() != 1 {
		t.Fatalf("typing %+v, %d tickets asked for", f.Typing(), f.Configs())
	}
}

func TestRevokedToken(t *testing.T) {
	f := weixinfake.New()
	defer f.Close()
	c := signIn(t, f, "")
	_, s, _, done := run(t, f, c, &memStore{m: map[string][]byte{}})
	eventually(t, "connected", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.states) > 0 && s.states[len(s.states)-1] == channel.Connected
	})
	f.Revoke()
	select {
	case err := <-done:
		if !errors.Is(err, channel.ErrUnauthorized) {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run went on with a revoked token")
	}
	if f.Started() < 1 {
		t.Fatal("never said it started")
	}
}
