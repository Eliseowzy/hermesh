// Package channel is what Her's chat channels share (docs/her-channels.md §6.2): the neutral
// types of places, people, what arrives and what is sent, and the Adapter each channel
// (Feishu, Telegram) implements. It knows no channel and no Her.
//
// An adapter only translates: the channel's formats to these and back. It decides nothing:
// whether a message is answered, who may click, what was seen before are the hub's
// (internal/channel/hub).
package channel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

// PlaceKind is what a place is: a chat with one person, or a group.
type PlaceKind int

const (
	DM PlaceKind = iota + 1
	Group
)

func (k PlaceKind) String() string {
	switch k {
	case DM:
		return "dm"
	case Group:
		return "group"
	}
	return "unknown"
}

func (k PlaceKind) MarshalText() ([]byte, error) { return []byte(k.String()), nil }

func (k *PlaceKind) UnmarshalText(b []byte) error {
	switch string(b) {
	case "dm":
		*k = DM
	case "group":
		*k = Group
	default:
		return fmt.Errorf("unknown place kind %q", b)
	}
	return nil
}

// Place is where a message is said: a direct chat or a group, by the channel's id of it. A direct
// chat's ID is the other person's id (Person.ID): a message sent to it reaches them, also before
// they ever wrote.
type Place struct {
	ID   string    `json:"id"`
	Kind PlaceKind `json:"kind"`
	// Name is the group's name, or the person's for a direct chat; empty when the channel did not
	// say.
	Name string `json:"name"`
	// Thread is an optional thread or topic id inside the chat (e.g. a Telegram private-chat
	// thread or supergroup forum topic); empty for the chat's main stream.
	Thread string `json:"thread,omitempty"`
	// ThreadName is the thread or topic's title when the channel gave one; empty otherwise.
	ThreadName string `json:"thread_name,omitempty"`
}

// Person is someone on the channel, by the channel's id of them.
type Person struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// File is a file or image that came with a message, to fetch with Adapter.Download.
type File struct {
	// Key is the adapter's own reference to the file.
	Key   string
	Name  string
	Image bool
	Size  int64
}

// Message is a message that arrived, as the channel stated it.
type Message struct {
	Place Place
	From  Person
	// ID is the channel's id of the message: the same each time the channel delivers it again,
	// and no other message of the account's has it (an adapter whose channel numbers messages
	// per chat puts the chat in it).
	ID   string
	Time time.Time
	// Text is the message's words. Mentions are written out: the bot's own is taken out, anyone
	// else's is their name with an @.
	Text  string
	Files []File
	// FromSelf: the bot itself sent it.
	FromSelf bool
	// MentionsBot: the message @-mentions the bot.
	MentionsBot bool
	// ReplyTo is the id of the message it quotes, if it quotes one; ReplyToBot that this is one
	// of the bot's.
	ReplyTo    string
	ReplyToBot bool
}

// Click is a button on one of the bot's messages being pressed.
type Click struct {
	Place Place
	By    Person
	// Message is the id of the message the button is on.
	Message string
	// Token is the button's token as it was sent (Button.Token).
	Token string
}

// Joined is the bot being added to a place (a group); By is who added it, when the channel says.
type Joined struct {
	Place Place
	By    Person
	// Was is the place's id before, when a group the bot is in moved to a new id (a Telegram
	// group becoming a supergroup); empty otherwise.
	Was string
}

// Left is the bot leaving a place, or being removed from it.
type Left struct {
	Place Place
}

// PlaceUpdate is metadata learned about a place outside a regular chat message (e.g. a
// Telegram forum topic created or renamed). Renamed is true when a user explicitly edited the
// topic's name.
type PlaceUpdate struct {
	Place   Place
	Renamed bool
}

// State is how an adapter's connection is.
type State int

const (
	Connecting State = iota
	Connected
	// Reconnecting: the connection was lost and is being made again.
	Reconnecting
	// Unauthorized: the credentials no longer work. The adapter stops trying until it is
	// started again with others.
	Unauthorized
	// Failed: something the adapter cannot get past by itself, as Status.Reason says (another
	// program polling the same Telegram bot, an app waiting for an administrator's approval).
	Failed
)

func (s State) String() string {
	return [...]string{"connecting", "connected", "reconnecting", "unauthorized", "failed"}[s]
}

func (s State) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// Status is an adapter's state, with why for the ones that need it.
type Status struct {
	State  State  `json:"state"`
	Reason string `json:"reason,omitempty"`
}

// Sink takes what an adapter receives. Its methods are called from the adapter's own
// goroutines, one event at a time per place; they return quickly.
type Sink interface {
	Message(Message)
	// Click returns a short note for the person who clicked ("等待主人批准"), or "" for none.
	Click(Click) string
	Joined(Joined)
	Left(Left)
	PlaceUpdated(PlaceUpdate)
	Status(Status)
}

// Kind of an outgoing message: how the channel may show it.
type Kind int

const (
	// Reply is an answer: words, and maybe files.
	Reply Kind = iota + 1
	// Progress shows that work is under way, with a button to stop it; edited as the work goes
	// on, and once more when it ends.
	Progress
	// Question asks something with answers to choose from.
	Question
	// Approval asks the owner to allow something.
	Approval
	// Notice is a short line from the bot itself (a welcome, a refusal).
	Notice
)

// Style of a button.
type Style int

const (
	Default Style = iota
	Primary
	Danger
)

// Button is one of a message's buttons. Its Token comes back in the Click; it is short and opaque
// (at most 48 bytes of [A-Za-z0-9_-]), as some channels allow little data on a button.
type Button struct {
	Label string
	Token string
	Style Style
}

// OutFile is a file to send, from the local disk.
type OutFile struct {
	Path  string
	Name  string
	Image bool
}

// Out is a message to send, or what one sent becomes when edited.
type Out struct {
	Kind Kind
	// Title is a short heading, where the channel shows one (a card's header).
	Title string
	// Text is Markdown.
	Text    string
	Buttons []Button
	// ReplyTo is the id of the message this answers: the channel quotes it where it can.
	ReplyTo string
	Files   []OutFile
	// Muted: shown quietly, as a finished progress message is.
	Muted bool
}

// Capabilities are what a channel can do, which the hub shapes its messages by.
type Capabilities struct {
	Edit      bool
	Buttons   bool
	Quote     bool
	Reactions bool
	// Groups: the bot can be in groups (a WeChat bot talks only with its owner).
	Groups bool
	// MaxText is the longest Text, in bytes, one message carries; longer goes as a file.
	MaxText int
	// MaxFile is the largest file, in bytes, the bot may send.
	MaxFile int64
}

// Adapter is one channel account (a Feishu app, a Telegram bot), connected.
type Adapter interface {
	// Kind is the channel: "feishu", "lark", "telegram".
	Kind() string
	Capabilities() Capabilities
	// Self is the bot as the channel knows it; valid once Run has reported Connected.
	Self() Person
	// Run connects and hands what arrives to sink until ctx ends, reconnecting by itself when
	// the connection drops. It returns when ctx ends, or with ErrUnauthorized.
	Run(ctx context.Context, sink Sink) error
	// Send sends a message to a place and returns its id.
	Send(ctx context.Context, place Place, m Out) (string, error)
	// Edit changes a message sent earlier (Capabilities.Edit).
	Edit(ctx context.Context, place Place, id string, m Out) error
	// React puts a reaction on a message (Capabilities.Reactions): "eyes" is the only one used.
	React(ctx context.Context, place Place, id, reaction string) error
	// Download fetches a file that came with a message.
	Download(ctx context.Context, msg Message, f File) (io.ReadCloser, error)
	// IsMember says whether a person is in a group the bot is in.
	IsMember(ctx context.Context, group Place, person string) (bool, error)
	// Groups are the groups the bot is in now.
	Groups(ctx context.Context) ([]Place, error)
}

// Typer is a channel that can show the bot as typing in a direct chat (WeChat, which has no
// reactions). The hub shows it while a turn the place is told runs.
type Typer interface {
	// Typing shows the bot typing in place from now until it is called with false or ctx
	// ends. It does not wait, and a failure only loses the sign.
	Typing(ctx context.Context, place Place, on bool)
}

// HistoryQuery selects a page of earlier messages from a place.
type HistoryQuery struct {
	// Limit is the maximum number of messages to return (0 uses the adapter's default).
	Limit int
	// Before and After bound message timestamps when non-zero.
	Before time.Time
	After  time.Time
	// PageToken continues an earlier History call (opaque, adapter-defined).
	PageToken string
}

// HistoryPage is one page of messages from HistoryReader.History, ordered oldest first.
type HistoryPage struct {
	Messages  []Message
	HasMore   bool
	NextToken string
}

// HistoryReader is an optional capability for channels whose API can fetch earlier messages
// of a place on demand.
type HistoryReader interface {
	History(ctx context.Context, place Place, q HistoryQuery) (HistoryPage, error)
}

// MemberLister is an optional capability for channels whose API can list a group's members.
type MemberLister interface {
	Members(ctx context.Context, group Place) ([]Person, error)
}

// TopicRenamer is an optional capability for channels whose API can rename a thread/topic
// (e.g. Telegram's editForumTopic).
type TopicRenamer interface {
	RenameTopic(ctx context.Context, place Place, name string) error
}

// ErrUnauthorized is the channel refusing the credentials.
var ErrUnauthorized = errors.New("the channel refused the credentials")

// ErrMissingScope is the channel refusing an operation because the app lacks a required permission.
var ErrMissingScope = errors.New("the channel app lacks required permission")

// ErrTooLarge is a file or text over what the channel takes.
var ErrTooLarge = errors.New("too large for the channel")

// RateLimited is the channel asking to wait before the next call.
type RateLimited struct{ After time.Duration }

func (e *RateLimited) Error() string { return fmt.Sprintf("rate limited: retry after %s", e.After) }

// RetryAfter is how long err asks to wait, when it is a RateLimited.
func RetryAfter(err error) (time.Duration, bool) {
	var r *RateLimited
	if errors.As(err, &r) {
		return r.After, true
	}
	return 0, false
}

// Permanent marks an error that sending again will not get past (a message the channel refuses,
// a place the bot is no longer in).
type Permanent struct{ Err error }

func (e *Permanent) Error() string { return e.Err.Error() }
func (e *Permanent) Unwrap() error { return e.Err }

// IsPermanent says whether err should not be tried again.
func IsPermanent(err error) bool {
	var p *Permanent
	return errors.As(err, &p) || errors.Is(err, ErrTooLarge) || errors.Is(err, ErrUnauthorized)
}
