package channeltest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hermeshai/hermesh/internal/channel"
	"github.com/hermeshai/hermesh/internal/channel/hub"
)

// Channel is a fake channel account: what the test says arrives, and what the hub sends is kept.
type Channel struct {
	KindName string
	Caps     channel.Capabilities
	SelfP    channel.Person

	mu      sync.Mutex
	sink    channel.Sink
	ready   chan struct{}
	n       int
	Sent    []Sent
	groups  map[string]channel.Place
	members map[string]map[string]bool
	// Fail makes the next sends fail with it, as many times as FailTimes says.
	fail      error
	failTimes int
}

// Sent is something the hub did on the fake channel.
type Sent struct {
	Op    string // "send", "edit", "react"
	Place channel.Place
	ID    string // the message sent, edited, or reacted to
	Out   channel.Out
}

// NewChannel is a fake channel with every capability.
func NewChannel() *Channel {
	return &Channel{
		KindName: "feishu",
		Caps:     channel.Capabilities{Edit: true, Buttons: true, Quote: true, Reactions: true, Groups: true, MaxText: 4000, MaxFile: 1 << 20},
		SelfP:    channel.Person{ID: "bot", Name: "Her"},
		ready:    make(chan struct{}),
		groups:   map[string]channel.Place{},
		members:  map[string]map[string]bool{},
	}
}

func (c *Channel) Kind() string                       { return c.KindName }
func (c *Channel) Capabilities() channel.Capabilities { return c.Caps }
func (c *Channel) Self() channel.Person               { return c.SelfP }

func (c *Channel) Run(ctx context.Context, sink channel.Sink) error {
	c.mu.Lock()
	c.sink = sink
	select {
	case <-c.ready:
	default:
		close(c.ready)
	}
	c.mu.Unlock()
	sink.Status(channel.Status{State: channel.Connected})
	<-ctx.Done()
	return ctx.Err()
}

// Ready waits for the hub to run the channel.
func (c *Channel) Ready() {
	<-c.ready
}

func (c *Channel) record(s Sent) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failTimes > 0 {
		c.failTimes--
		return "", c.fail
	}
	if s.Op == "send" {
		c.n++
		s.ID = fmt.Sprintf("out%d", c.n)
	}
	c.Sent = append(c.Sent, s)
	return s.ID, nil
}

// FailNext makes the next n calls fail with err.
func (c *Channel) FailNext(n int, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fail, c.failTimes = err, n
}

func (c *Channel) Send(_ context.Context, p channel.Place, m channel.Out) (string, error) {
	for _, f := range m.Files {
		st, err := os.Stat(f.Path)
		if err != nil {
			return "", &channel.Permanent{Err: err}
		}
		if st.Size() > c.Caps.MaxFile {
			return "", channel.ErrTooLarge
		}
	}
	return c.record(Sent{Op: "send", Place: p, Out: m})
}

func (c *Channel) Edit(_ context.Context, p channel.Place, id string, m channel.Out) error {
	_, err := c.record(Sent{Op: "edit", Place: p, ID: id, Out: m})
	return err
}

func (c *Channel) React(_ context.Context, p channel.Place, id, reaction string) error {
	_, err := c.record(Sent{Op: "react", Place: p, ID: id, Out: channel.Out{Text: reaction}})
	return err
}

func (c *Channel) Download(_ context.Context, _ channel.Message, f channel.File) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("content of " + f.Name)), nil
}

func (c *Channel) IsMember(_ context.Context, g channel.Place, person string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.members[g.ID][person], nil
}

func (c *Channel) Groups(context.Context) ([]channel.Place, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []channel.Place
	for _, g := range c.groups {
		out = append(out, g)
	}
	return out, nil
}

// AddMember puts a person in a group the bot is in.
func (c *Channel) AddMember(g channel.Place, person string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.groups[g.ID] = g
	if c.members[g.ID] == nil {
		c.members[g.ID] = map[string]bool{}
	}
	c.members[g.ID][person] = true
}

func (c *Channel) sinkNow() channel.Sink {
	c.Ready()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sink
}

// Say is a message arriving.
func (c *Channel) Say(m channel.Message) {
	if m.Time.IsZero() {
		m.Time = time.Now()
	}
	c.sinkNow().Message(m)
}

// Press is someone pressing a button; it returns the note they are shown.
func (c *Channel) Press(p channel.Place, msg string, by channel.Person, token string) string {
	return c.sinkNow().Click(channel.Click{Place: p, By: by, Message: msg, Token: token})
}

// Join is the bot being added to a group; Leave taken out of one.
func (c *Channel) Join(j channel.Joined) {
	c.mu.Lock()
	c.groups[j.Place.ID] = j.Place
	c.mu.Unlock()
	c.sinkNow().Joined(j)
}

func (c *Channel) Leave(p channel.Place) {
	c.mu.Lock()
	delete(c.groups, p.ID)
	c.mu.Unlock()
	c.sinkNow().Left(channel.Left{Place: p})
}

// UpdatePlace simulates a channel place/topic metadata update (e.g. forum_topic_edited).
func (c *Channel) UpdatePlace(u channel.PlaceUpdate) {
	c.sinkNow().PlaceUpdated(u)
}

// RenameTopic records an outbound topic rename on the fake channel (channel.TopicRenamer).
func (c *Channel) RenameTopic(_ context.Context, p channel.Place, name string) error {
	_, err := c.record(Sent{Op: "rename_topic", Place: p, Out: channel.Out{Title: name}})
	return err
}

// All is a copy of what the hub did.
func (c *Channel) All() []Sent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Sent(nil), c.Sent...)
}

// Find is what the hub did that matches, in order.
func (c *Channel) Find(match func(Sent) bool) []Sent {
	var out []Sent
	for _, s := range c.All() {
		if match(s) {
			out = append(out, s)
		}
	}
	return out
}

// Her is a fake Her: conversations that answer each message by a script.
type Her struct {
	// Script is what Her does with a message: the events she sends, in order. Nil answers every
	// message with a short reply.
	Script func(conv string, p hub.Prompt) []any
	// Dir is where files are kept.
	Dir string

	mu      sync.Mutex
	convs   map[string]*conv
	keys    map[string]string // the conversation each NewPlace.Key made
	n       int
	Starts  []hub.NewPlace
	Renames []PlaceRename
	Prompts []Got
	Answers []string
	Cleared []string
	offline bool
}

// PlaceRename is a RenamePlace call handed to the fake Her.
type PlaceRename struct {
	Conv  string
	Title string
	Lock  bool
}

// Got is a message Her was handed.
type Got struct {
	Conv   string
	Prompt hub.Prompt
}

type conv struct {
	id        string
	followers []chan json.RawMessage
	gone      bool
	ids       map[string]bool
}

// NewHer is a fake Her with her main conversation ("").
func NewHer(dir string) *Her {
	return &Her{Dir: dir, convs: map[string]*conv{"": {ids: map[string]bool{}}}, keys: map[string]string{}}
}

// Offline makes Her not take anything.
func (h *Her) Offline(off bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.offline = off
}

func (h *Her) Start(_ context.Context, p hub.NewPlace) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.offline {
		return "", errors.New("Her is not running")
	}
	h.Starts = append(h.Starts, p)
	// As the machine's sessions do: the same key, the same conversation, even one gone since.
	if id, ok := h.keys[p.Key]; ok {
		return id, nil
	}
	h.n++
	id := fmt.Sprintf("conv%d", h.n)
	h.convs[id] = &conv{id: id, ids: map[string]bool{}}
	h.keys[p.Key] = id
	return id, nil
}

func (h *Her) Exists(_ context.Context, id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.convs[id]
	return c != nil && !c.gone
}

func (h *Her) Send(_ context.Context, id string, p hub.Prompt) error {
	h.mu.Lock()
	if h.offline {
		h.mu.Unlock()
		return errors.New("Her is not running")
	}
	c := h.convs[id]
	if c == nil || c.gone {
		h.mu.Unlock()
		return fmt.Errorf("no conversation %q", id)
	}
	if c.ids[p.ID] {
		h.mu.Unlock()
		return nil
	}
	c.ids[p.ID] = true
	h.Prompts = append(h.Prompts, Got{Conv: id, Prompt: p})
	script := h.Script
	h.mu.Unlock()
	var events []any
	if script != nil {
		events = script(id, p)
	} else {
		events = Turn(p.Text, Reply("收到："+lastLine(p.Text)))
	}
	h.Emit(id, events...)
	return nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

// Emit sends events in a conversation, as Her would.
func (h *Her) Emit(id string, events ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.convs[id]
	if c == nil {
		return
	}
	for _, ev := range events {
		b, _ := json.Marshal(ev)
		for _, f := range c.followers {
			f <- b
		}
	}
}

func (h *Her) Follow(ctx context.Context, id string) (<-chan json.RawMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.offline {
		return nil, errors.New("Her is not running")
	}
	c := h.convs[id]
	if c == nil || c.gone {
		return nil, fmt.Errorf("no conversation %q", id)
	}
	ch := make(chan json.RawMessage, 256)
	c.followers = append(c.followers, ch)
	go func() {
		<-ctx.Done()
		h.mu.Lock()
		defer h.mu.Unlock()
		for i, f := range c.followers {
			if f == ch {
				c.followers = append(c.followers[:i], c.followers[i+1:]...)
				close(ch)
				return
			}
		}
	}()
	return ch, nil
}

// Following says how many follow a conversation.
func (h *Her) Following(id string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.convs[id]; c != nil {
		return len(c.followers)
	}
	return 0
}

// Answer records the owner's answer, and Her says it was resolved.
func (h *Her) Answer(_ context.Context, id, agent, call string, allow bool) error {
	decision := "approve"
	if !allow {
		decision = "deny"
	}
	h.mu.Lock()
	h.Answers = append(h.Answers, fmt.Sprintf("%s:%s:%s", id, callKey(agent, call), decision))
	h.mu.Unlock()
	ev := map[string]any{"type": "approval_resolved", "call_id": call, "decision": map[string]any{"type": decision}}
	if agent != "" {
		h.Emit(id, map[string]any{"type": "agent_event", "agent_id": agent, "event": ev})
		return nil
	}
	h.Emit(id, ev)
	return nil
}

func callKey(agent, call string) string {
	if agent == "" {
		return call
	}
	return agent + "/" + call
}

func (h *Her) Clear(_ context.Context, id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.Cleared = append(h.Cleared, id)
	if c := h.convs[id]; c != nil && id != "" {
		c.gone = true
		for _, f := range c.followers {
			close(f)
		}
		c.followers = nil
	}
	return nil
}

// Delete is the owner deleting a conversation's session.
func (h *Her) Delete(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.convs[id]; c != nil {
		c.gone = true
		for _, f := range c.followers {
			close(f)
		}
		c.followers = nil
	}
}

func (h *Her) File(_ context.Context, path string) (string, error) {
	if filepath.IsAbs(path) {
		return path, nil
	}
	return filepath.Join(h.Dir, path), nil
}

func (h *Her) Keep(_ context.Context, name string, r io.Reader) (string, error) {
	path := filepath.Join(h.Dir, "inbox", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, b, 0o600)
}

// Got is a copy of the messages Her was handed.
func (h *Her) GotPrompts() []Got {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Got(nil), h.Prompts...)
}

// Events Her sends, for scripts.

var taskN int
var taskMu sync.Mutex

// Turn is a whole turn: it starts, takes the user's message (text), does steps, ends.
func Turn(text string, steps ...any) []any {
	taskMu.Lock()
	taskN++
	id := fmt.Sprintf("task%d", taskN)
	taskMu.Unlock()
	out := []any{
		map[string]any{"type": "task_started", "task_id": id},
		UserMessage(text),
	}
	out = append(out, steps...)
	return append(out, map[string]any{"type": "task_completed", "task_id": id})
}

// UserMessage is a message joining the conversation.
func UserMessage(text string) any {
	return map[string]any{"type": "message_completed", "message_id": "u", "message": map[string]any{
		"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}}}
}

// Reply is Her sending words.
func Reply(text string) any {
	return map[string]any{"type": "tool_started", "call_id": "c", "name": "send_to_user", "args": map[string]any{"text": text}}
}

// ReplyTo is Her answering a particular message by its number.
func ReplyTo(text, num string) any {
	return map[string]any{"type": "tool_started", "call_id": "c", "name": "send_to_user", "args": map[string]any{"text": text, "reply_to": num}}
}

// Ask is Her asking with answers to choose from.
func Ask(text string, options ...string) any {
	var opts []any
	for _, o := range options {
		opts = append(opts, map[string]any{"label": o})
	}
	return map[string]any{"type": "tool_started", "call_id": "c", "name": "send_to_user", "args": map[string]any{"type": "question", "text": text, "options": opts}}
}

// Step is Her doing something, by its title.
func Step(title string) any {
	return map[string]any{"type": "tool_started", "call_id": "s", "name": "bash", "title": title}
}

// Approval is Her asking the owner to allow a call.
func Approval(call, summary string) any {
	return map[string]any{"type": "approval_requested", "call_id": call, "name": "bash", "summary": summary}
}

func (h *Her) RenamePlace(_ context.Context, conv, title string, lock bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.Renames = append(h.Renames, PlaceRename{Conv: conv, Title: title, Lock: lock})
	return nil
}

// SnapshotRenames returns a copy of Renames under the lock.
func (h *Her) SnapshotRenames() []PlaceRename {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]PlaceRename(nil), h.Renames...)
}

var _ hub.Her = (*Her)(nil)
var _ hub.PlaceRenamer = (*Her)(nil)
var _ channel.TopicRenamer = (*Channel)(nil)
