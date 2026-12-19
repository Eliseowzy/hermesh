// Package channeltest holds what tests of chat channels share (docs/her-channels.md §6.5): the
// conformance suite every adapter passes against its channel's fake server, and a recording
// sink. Only tests use it.
package channeltest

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
)

// Harness is one adapter against a fake server of its channel, which the suite drives as the
// channel would: people sending messages, clicking, adding the bot to groups, the connection
// dropping, the channel limiting the rate or refusing the credentials.
type Harness interface {
	// Adapter is the adapter under test, set up to reach the fake server. Not yet running.
	Adapter() channel.Adapter
	// Bot is the bot as the fake server knows it.
	Bot() channel.Person
	// Person is someone on the channel by this name, with an id as the channel gives one; the
	// same name is the same person.
	Person(name string) channel.Person
	// NewGroup is a group by this name, with an id as the channel gives one; the bot is not in it.
	NewGroup(name string) channel.Place

	// DM is someone writing to the bot; the id the channel gives the message.
	DM(from channel.Person, text string) string
	// DMFile is someone sending the bot a file.
	DMFile(from channel.Person, name string, data []byte, image bool) string
	// Group is someone writing in a group; mention says the message @-mentions the bot, others
	// are people it @-mentions besides (written into text as the channel writes mentions),
	// replyTo is the id of the message it quotes, or "".
	Group(group channel.Place, from channel.Person, text string, mention bool, others []channel.Person, replyTo string) string
	// Redeliver delivers the message with this id again, as channels do when unsure it arrived.
	Redeliver(id string)
	// Click is someone pressing a button with this token on the bot's message.
	Click(place channel.Place, message string, by channel.Person, token string)
	// AddBot adds the bot to a group; RemoveBot takes it out.
	AddBot(group channel.Place, by channel.Person)
	RemoveBot(group channel.Place)
	// AddMember puts a person in a group.
	AddMember(group channel.Place, person channel.Person)
	// Drop closes the connection from the server's side; what is sent before the adapter
	// connects again waits for it.
	Drop()
	// RateLimit makes the next call the bot makes be refused, asking to wait after.
	RateLimit(after time.Duration)
	// Revoke makes the credentials stop working.
	Revoke()

	// Calls are what the bot did on the channel, in order.
	Calls() []Call
}

// Call is one thing the bot did on the channel, as the fake server understood it.
type Call struct {
	// Op is "send", "edit", "react" or "note" (the short note a click is answered with).
	Op    string
	Place string
	// Message is the id of the message sent, edited or reacted to.
	Message string
	ReplyTo string
	// Text is the message's words, as a person would read them (no markup).
	Text     string
	Buttons  []string
	Files    []string
	Reaction string
}

// Recorder is a Sink that keeps what it is given.
type Recorder struct {
	// Note is what Click answers with.
	Note string

	mu           sync.Mutex
	Messages     []channel.Message
	Clicks       []channel.Click
	Joins        []channel.Joined
	Leaves       []channel.Left
	PlaceUpdates []channel.PlaceUpdate
	States       []channel.Status
}

func (r *Recorder) Message(m channel.Message) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Messages = append(r.Messages, m)
}

func (r *Recorder) Click(c channel.Click) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Clicks = append(r.Clicks, c)
	return r.Note
}

func (r *Recorder) Joined(j channel.Joined) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Joins = append(r.Joins, j)
}

func (r *Recorder) Left(l channel.Left) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Leaves = append(r.Leaves, l)
}

func (r *Recorder) PlaceUpdated(u channel.PlaceUpdate) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.PlaceUpdates = append(r.PlaceUpdates, u)
}

func (r *Recorder) Status(s channel.Status) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.States = append(r.States, s)
}

// Snapshot is a copy of what was kept, taken under the lock.
func (r *Recorder) Snapshot() Recorder {
	r.mu.Lock()
	defer r.mu.Unlock()
	return Recorder{
		Messages:     append([]channel.Message(nil), r.Messages...),
		Clicks:       append([]channel.Click(nil), r.Clicks...),
		Joins:        append([]channel.Joined(nil), r.Joins...),
		Leaves:       append([]channel.Left(nil), r.Leaves...),
		PlaceUpdates: append([]channel.PlaceUpdate(nil), r.PlaceUpdates...),
		States:       append([]channel.Status(nil), r.States...),
	}
}

// Last is the latest state reported, Connecting before any.
func (r *Recorder) Last() channel.State {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.States) == 0 {
		return channel.Connecting
	}
	return r.States[len(r.States)-1].State
}

// Eventually waits up to 10 seconds for ok.
func Eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// The people and the group of the test running, as its harness gives them. Subtests run one at a
// time.
var (
	alice, bob channel.Person
	team       channel.Place
)

// running is an adapter of a new harness, running.
type running struct {
	h    Harness
	a    channel.Adapter
	rec  *Recorder
	done chan error
}

func start(t *testing.T, newHarness func(*testing.T) Harness) *running {
	t.Helper()
	h := newHarness(t)
	r := &running{h: h, a: h.Adapter(), rec: &Recorder{}, done: make(chan error, 1)}
	alice, bob, team = h.Person("Alice"), h.Person("Bob"), h.NewGroup("前端组")
	ctx, cancel := context.WithCancel(context.Background())
	go func() { r.done <- r.a.Run(ctx, r.rec) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-r.done:
		case <-time.After(10 * time.Second):
			t.Error("Run did not return after its context ended")
		}
	})
	Eventually(t, "connected", func() bool { return r.rec.Last() == channel.Connected })
	return r
}

func (r *running) message(t *testing.T, id string) channel.Message {
	t.Helper()
	var got channel.Message
	Eventually(t, "message "+id, func() bool {
		for _, m := range r.rec.Snapshot().Messages {
			if m.ID == id {
				got = m
				return true
			}
		}
		return false
	})
	return got
}

func (r *running) calls(op string) []Call {
	var out []Call
	for _, c := range r.h.Calls() {
		if c.Op == op {
			out = append(out, c)
		}
	}
	return out
}

// Run is the conformance suite (docs/her-channels.md §6.5): what every adapter must do,
// whatever its channel.
func Run(t *testing.T, newHarness func(*testing.T) Harness) {
	t.Run("1 direct message", func(t *testing.T) {
		r := start(t, newHarness)
		if self := r.a.Self(); self.ID != r.h.Bot().ID {
			t.Fatalf("Self = %+v, want %+v", self, r.h.Bot())
		}
		id := r.h.DM(alice, "你好，帮我看看日程")
		m := r.message(t, id)
		if m.Place.Kind != channel.DM || m.Place.ID == "" || m.From.ID != alice.ID || m.Text != "你好，帮我看看日程" || m.FromSelf {
			t.Fatalf("message: %+v", m)
		}
		if m.Time.IsZero() {
			t.Error("the message has no time")
		}
		data := []byte("季度报告的内容")
		fid := r.h.DMFile(alice, "报告.txt", data, false)
		fm := r.message(t, fid)
		if len(fm.Files) != 1 || fm.Files[0].Name != "报告.txt" {
			t.Fatalf("file message: %+v", fm)
		}
		rc, err := r.a.Download(context.Background(), fm, fm.Files[0])
		if err != nil {
			t.Fatalf("Download: %v", err)
		}
		got, _ := io.ReadAll(rc)
		rc.Close()
		if !bytes.Equal(got, data) {
			t.Fatalf("downloaded %q, want %q", got, data)
		}
	})

	t.Run("2 group addressing and mentions", func(t *testing.T) {
		r := start(t, newHarness)
		r.h.AddBot(team, alice)
		plain := r.h.Group(team, alice, "大家早", false, nil, "")
		at := r.h.Group(team, alice, "这周谁值班", true, []channel.Person{bob}, "")
		pm, am := r.message(t, plain), r.message(t, at)
		if pm.MentionsBot || pm.Place.Kind != channel.Group || pm.Place.ID != team.ID {
			t.Fatalf("plain group message: %+v", pm)
		}
		if !am.MentionsBot {
			t.Fatalf("a message that @-mentions the bot: %+v", am)
		}
		if strings.Contains(am.Text, "@_") || !strings.Contains(am.Text, "@Bob") || strings.Contains(am.Text, "@"+r.h.Bot().Name) {
			t.Fatalf("mentions written out: %q", am.Text)
		}
		if !strings.Contains(am.Text, "这周谁值班") {
			t.Fatalf("text: %q", am.Text)
		}
		sent, err := r.a.Send(context.Background(), team, channel.Out{Kind: channel.Reply, Text: "我在"})
		if err != nil {
			t.Fatal(err)
		}
		quote := r.h.Group(team, bob, "那明天呢", false, nil, sent)
		qm := r.message(t, quote)
		if !qm.ReplyToBot || qm.ReplyTo != sent {
			t.Fatalf("a reply to the bot's message: %+v", qm)
		}
	})

	t.Run("3 redelivery keeps the id", func(t *testing.T) {
		r := start(t, newHarness)
		id := r.h.DM(alice, "一次")
		r.message(t, id)
		r.h.Redeliver(id)
		Eventually(t, "the message twice", func() bool {
			n := 0
			for _, m := range r.rec.Snapshot().Messages {
				if m.ID == id {
					n++
				}
			}
			return n == 2
		})
	})

	t.Run("4 send, quote, edit, react", func(t *testing.T) {
		r := start(t, newHarness)
		caps := r.a.Capabilities()
		in := r.message(t, r.h.DM(alice, "开始"))
		ctx := context.Background()
		id, err := r.a.Send(ctx, in.Place, channel.Out{Kind: channel.Reply, Text: "**好的**，马上", ReplyTo: in.ID})
		if err != nil || id == "" {
			t.Fatalf("Send: %q %v", id, err)
		}
		sends := r.calls("send")
		if len(sends) == 0 || sends[len(sends)-1].Message != id || !strings.Contains(sends[len(sends)-1].Text, "好的，马上") || strings.Contains(sends[len(sends)-1].Text, "**") {
			t.Fatalf("sent: %+v", sends)
		}
		if caps.Quote && sends[len(sends)-1].ReplyTo != in.ID {
			t.Fatalf("the reply quotes %q, want %q", sends[len(sends)-1].ReplyTo, in.ID)
		}
		if caps.Buttons {
			bid, err := r.a.Send(ctx, in.Place, channel.Out{Kind: channel.Approval, Text: "要删除 3 个文件", Buttons: []channel.Button{
				{Label: "允许", Token: "b1", Style: channel.Primary}, {Label: "拒绝", Token: "b2", Style: channel.Danger}}})
			if err != nil {
				t.Fatal(err)
			}
			last := r.calls("send")
			if c := last[len(last)-1]; c.Message != bid || strings.Join(c.Buttons, ",") != "b1,b2" {
				t.Fatalf("buttons: %+v", c)
			}
		}
		if caps.Edit {
			if err := r.a.Edit(ctx, in.Place, id, channel.Out{Kind: channel.Progress, Text: "完成了", Muted: true}); err != nil {
				t.Fatalf("Edit: %v", err)
			}
			edits := r.calls("edit")
			if len(edits) != 1 || edits[0].Message != id || !strings.Contains(edits[0].Text, "完成了") {
				t.Fatalf("edits: %+v", edits)
			}
		}
		if caps.Reactions {
			if err := r.a.React(ctx, in.Place, in.ID, "eyes"); err != nil {
				t.Fatalf("React: %v", err)
			}
			if rs := r.calls("react"); len(rs) != 1 || rs[0].Message != in.ID || rs[0].Reaction == "" {
				t.Fatalf("reactions: %+v", rs)
			}
		}
		dir := t.TempDir()
		path := filepath.Join(dir, "结果.csv")
		if err := os.WriteFile(path, []byte("a,b\n1,2\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := r.a.Send(ctx, in.Place, channel.Out{Kind: channel.Reply, Text: "附上结果", Files: []channel.OutFile{{Path: path, Name: "结果.csv"}}}); err != nil {
			t.Fatalf("Send with a file: %v", err)
		}
		var files []string
		for _, c := range r.calls("send") {
			files = append(files, c.Files...)
		}
		if !strings.Contains(strings.Join(files, ","), "结果.csv") {
			t.Fatalf("the file was not sent: %+v", r.h.Calls())
		}
	})

	t.Run("5 clicks", func(t *testing.T) {
		r := start(t, newHarness)
		if !r.a.Capabilities().Buttons {
			t.Skip("no buttons on this channel")
		}
		r.rec.Note = "等待主人批准"
		in := r.message(t, r.h.DM(alice, "开始"))
		id, err := r.a.Send(context.Background(), in.Place, channel.Out{Kind: channel.Question, Text: "选哪个", Buttons: []channel.Button{{Label: "甲", Token: "q1"}}})
		if err != nil {
			t.Fatal(err)
		}
		r.h.Click(in.Place, id, bob, "q1")
		Eventually(t, "the click", func() bool { return len(r.rec.Snapshot().Clicks) == 1 })
		c := r.rec.Snapshot().Clicks[0]
		if c.By.ID != bob.ID || c.Token != "q1" || c.Message != id || c.Place.ID != in.Place.ID {
			t.Fatalf("click: %+v", c)
		}
		Eventually(t, "the note to who clicked", func() bool {
			ns := r.calls("note")
			return len(ns) == 1 && ns[0].Text == "等待主人批准"
		})
	})

	t.Run("6 reconnects without losing or doubling", func(t *testing.T) {
		r := start(t, newHarness)
		r.message(t, r.h.DM(alice, "之前"))
		r.h.Drop()
		id := r.h.DM(alice, "断开期间")
		r.message(t, id)
		Eventually(t, "connected again", func() bool { return r.rec.Last() == channel.Connected })
		next := r.h.DM(alice, "之后")
		r.message(t, next)
		n := 0
		for _, m := range r.rec.Snapshot().Messages {
			if m.ID == id {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("the message sent while disconnected arrived %d times", n)
		}
		reconnecting := false
		for _, s := range r.rec.Snapshot().States {
			reconnecting = reconnecting || s.State == channel.Reconnecting
		}
		if !reconnecting {
			t.Error("no Reconnecting was reported")
		}
	})

	t.Run("7 rate limits", func(t *testing.T) {
		r := start(t, newHarness)
		in := r.message(t, r.h.DM(alice, "开始"))
		r.h.RateLimit(3 * time.Second)
		_, err := r.a.Send(context.Background(), in.Place, channel.Out{Kind: channel.Reply, Text: "一"})
		after, ok := channel.RetryAfter(err)
		if !ok || after < time.Second || after > 10*time.Second {
			t.Fatalf("Send while limited: %v (retry after %v)", err, after)
		}
		if channel.IsPermanent(err) {
			t.Fatal("a rate limit is permanent")
		}
		if _, err := r.a.Send(context.Background(), in.Place, channel.Out{Kind: channel.Reply, Text: "一"}); err != nil {
			t.Fatalf("Send after the limit: %v", err)
		}
	})

	t.Run("8 long text and large files", func(t *testing.T) {
		r := start(t, newHarness)
		caps := r.a.Capabilities()
		if caps.MaxText <= 0 || caps.MaxFile <= 0 {
			t.Fatalf("capabilities: %+v", caps)
		}
		in := r.message(t, r.h.DM(alice, "开始"))
		var b strings.Builder
		for i := 0; b.Len() < caps.MaxText-200; i++ {
			b.WriteString("第")
			b.WriteString(strings.Repeat("长", 1+i%7))
			b.WriteString("段。\n\n")
		}
		long := b.String()
		before := len(r.calls("send"))
		if _, err := r.a.Send(context.Background(), in.Place, channel.Out{Kind: channel.Reply, Text: long}); err != nil {
			t.Fatalf("Send of %d bytes (MaxText %d): %v", len(long), caps.MaxText, err)
		}
		var got strings.Builder
		for _, c := range r.calls("send")[before:] {
			got.WriteString(c.Text)
		}
		if squeeze(got.String()) != squeeze(long) {
			t.Fatalf("the long text arrived changed: %d bytes sent, %d arrived", len(long), got.Len())
		}
		big := filepath.Join(t.TempDir(), "big.bin")
		f, err := os.Create(big)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(caps.MaxFile + 1); err != nil {
			t.Fatal(err)
		}
		f.Close()
		_, err = r.a.Send(context.Background(), in.Place, channel.Out{Kind: channel.Reply, Text: "大文件", Files: []channel.OutFile{{Path: big, Name: "big.bin"}}})
		if !errors.Is(err, channel.ErrTooLarge) {
			t.Fatalf("Send of a file over MaxFile: %v", err)
		}
	})

	t.Run("9 joining and leaving groups", func(t *testing.T) {
		r := start(t, newHarness)
		r.h.AddBot(team, alice)
		Eventually(t, "joined", func() bool { return len(r.rec.Snapshot().Joins) == 1 })
		if j := r.rec.Snapshot().Joins[0]; j.Place.ID != team.ID || j.Place.Kind != channel.Group {
			t.Fatalf("joined: %+v", j)
		}
		groups, err := r.a.Groups(context.Background())
		if err != nil || len(groups) != 1 || groups[0].ID != team.ID {
			t.Fatalf("Groups: %+v %v", groups, err)
		}
		r.h.AddMember(team, bob)
		if in, err := r.a.IsMember(context.Background(), team, bob.ID); err != nil || !in {
			t.Fatalf("IsMember(bob): %v %v", in, err)
		}
		stranger := r.h.Person("Stranger")
		if in, err := r.a.IsMember(context.Background(), team, stranger.ID); err != nil || in {
			t.Fatalf("IsMember(stranger): %v %v", in, err)
		}
		r.h.RemoveBot(team)
		Eventually(t, "left", func() bool { return len(r.rec.Snapshot().Leaves) == 1 })
		if l := r.rec.Snapshot().Leaves[0]; l.Place.ID != team.ID {
			t.Fatalf("left: %+v", l)
		}
	})

	t.Run("10 revoked credentials", func(t *testing.T) {
		r := start(t, newHarness)
		in := r.message(t, r.h.DM(alice, "开始"))
		r.h.Revoke()
		_, err := r.a.Send(context.Background(), in.Place, channel.Out{Kind: channel.Reply, Text: "还在吗"})
		if !errors.Is(err, channel.ErrUnauthorized) {
			t.Fatalf("Send with revoked credentials: %v", err)
		}
		r.h.Drop()
		select {
		case err := <-r.done:
			r.done <- err
			if !errors.Is(err, channel.ErrUnauthorized) {
				t.Fatalf("Run returned %v", err)
			}
		case <-time.After(15 * time.Second):
			t.Fatal("Run kept trying with revoked credentials")
		}
		if r.rec.Last() != channel.Unauthorized {
			t.Fatalf("last state %v", r.rec.Last())
		}
	})
}

// squeeze is text without its whitespace, so that where a long text was cut does not count.
func squeeze(s string) string {
	return strings.Join(strings.Fields(s), "")
}
