package hub

import (
	"encoding/json"
	"sort"
	"strconv"
	"time"

	"github.com/hermeshai/hermesh/internal/channel"
)

// Store keeps the hub's state: hermeshd's database, a map in tests.
type Store interface {
	// Get is the value at key; nil and no error when there is none.
	Get(key string) ([]byte, error)
	Set(key string, value []byte) error
	Delete(key string) error
}

const accountsKey = "channels/accounts"

func stateKey(account string) string        { return "channels/account/" + account }
func recentKey(account, pKey string) string { return "channels/recent/" + account + "/" + pKey }

// bgEntry is one group message kept in the per-place background ring buffer.
type bgEntry struct {
	ID           string    `json:"id"`
	FromID       string    `json:"from_id"`
	FromName     string    `json:"from_name,omitempty"`
	Time         time.Time `json:"time"`
	Text         string    `json:"text,omitempty"`
	MediaSummary string    `json:"media_summary,omitempty"`
	ReplyTo      string    `json:"reply_to,omitempty"`
}

func loadRecent(st Store, account, pKey string) []bgEntry {
	b, err := st.Get(recentKey(account, pKey))
	if err != nil || len(b) == 0 {
		return nil
	}
	var out []bgEntry
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

func saveRecent(st Store, account, pKey string, entries []bgEntry) error {
	if len(entries) == 0 {
		return st.Delete(recentKey(account, pKey))
	}
	b, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	return st.Set(recentKey(account, pKey), b)
}

func deleteRecent(st Store, account, pKey string) {
	_ = st.Delete(recentKey(account, pKey))
}

// Account is a bot on a channel that Her talks through.
type Account struct {
	ID string `json:"id"`
	// Kind is the channel ("feishu", "lark", "telegram").
	Kind string `json:"kind"`
	// Name is the bot's name on the channel.
	Name string `json:"name"`
	// Owner is the channel account of the bot's owner; empty until someone claims it.
	Owner   channel.Person `json:"owner"`
	Created time.Time      `json:"created"`
}

// placeRec is what is kept of a place.
type placeRec struct {
	Place channel.Place `json:"place"`
	// Conv is her conversation for the place; "" for none yet. The owner's direct chat is her
	// main conversation, which needs no id.
	Conv string `json:"conv,omitempty"`
	// Paused: Her does not answer here.
	Paused bool `json:"paused,omitempty"`
	// Gone: the bot is no longer in the group.
	Gone bool `json:"gone,omitempty"`
	// TopicRenamed: the topic/thread has an explicit user-chosen name (either edited in the
	// channel or manually renamed in Hermesh), so auto-titling must not overwrite it.
	TopicRenamed bool `json:"topic_renamed,omitempty"`
	// Askers are the people who asked here, by id: when they last did.
	Askers map[string]time.Time `json:"askers,omitempty"`
	// NextRef numbers the messages handed to Her; Refs are the latest of them, by number.
	NextRef int            `json:"next_ref"`
	Refs    map[string]ref `json:"refs,omitempty"`
	// Last is the number of the latest message handed to Her.
	Last    string    `json:"last,omitempty"`
	Updated time.Time `json:"updated"`
}

// ref is a message handed to Her, by the number she knows it by.
type ref struct {
	Message string `json:"m"`
	From    string `json:"f"`
}

// personRec is what is kept of someone on the channel.
type personRec struct {
	Name    string `json:"name,omitempty"`
	Blocked bool   `json:"blocked,omitempty"`
	// Told: they were told, in their first direct chat, that the owner reads it.
	Told bool `json:"told,omitempty"`
	// Refused is when they were last told the bot does not answer them.
	Refused time.Time `json:"refused,omitzero"`
}

// button is what a button's token stands for.
type button struct {
	Place  string `json:"place"`
	Action string `json:"action"` // "answer", "allow", "deny"
	// Label is the answer an "answer" button gives; Text the question it answers.
	Label string `json:"label,omitempty"`
	Text  string `json:"text,omitempty"`
	// Asker is who asked in the turn the button belongs to: they may stop it or answer.
	Asker  string `json:"asker,omitempty"`
	Call   string `json:"call,omitempty"`
	Agent  string `json:"agent,omitempty"`
	Msg    string `json:"msg,omitempty"` // the key of the message the button is on
	Turn   string `json:"turn,omitempty"`
	Made   int64  `json:"made"`
	Closed bool   `json:"closed,omitempty"`
}

// op is a message to send, change or react to, waiting in the outbox.
type op struct {
	Seq  int64  `json:"seq"`
	Kind string `json:"kind"` // "send", "edit", "react"
	// Key names the message: a sent one's, for later edits and quotes; the one an edit changes.
	Key string `json:"key,omitempty"`
	// Target is a message's id, for a reaction on one that arrived.
	Target string `json:"target,omitempty"`
	// ReplyKey is the key of a message this one quotes, when it was sent by the bot.
	ReplyKey string      `json:"reply_key,omitempty"`
	Out      channel.Out `json:"out"`
	Tries    int         `json:"tries,omitempty"`
}

// acctState is all that is kept of an account, saved as one record.
type acctState struct {
	Places  map[string]*placeRec  `json:"places"`
	People  map[string]*personRec `json:"people"`
	Seen    map[string]int64      `json:"seen"`
	Buttons map[string]*button    `json:"buttons"`
	// Outbox is what waits to be sent, by place; Receipts the ids of messages sent, by key.
	Outbox   map[string][]*op  `json:"outbox"`
	Receipts map[string]string `json:"receipts"`
	// ReceiptAt is when each receipt was made, to forget old ones.
	ReceiptAt map[string]int64 `json:"receipt_at"`
	Seq       int64            `json:"seq"`
}

func newState() *acctState {
	return &acctState{
		Places:    map[string]*placeRec{},
		People:    map[string]*personRec{},
		Seen:      map[string]int64{},
		Buttons:   map[string]*button{},
		Outbox:    map[string][]*op{},
		Receipts:  map[string]string{},
		ReceiptAt: map[string]int64{},
	}
}

func loadState(st Store, account string) (*acctState, error) {
	b, err := st.Get(stateKey(account))
	if err != nil {
		return nil, err
	}
	s := newState()
	if len(b) > 0 {
		if err := json.Unmarshal(b, s); err != nil {
			return nil, err
		}
	}
	// Maps a record from before may lack.
	if s.Places == nil {
		s.Places = map[string]*placeRec{}
	}
	if s.People == nil {
		s.People = map[string]*personRec{}
	}
	if s.Seen == nil {
		s.Seen = map[string]int64{}
	}
	if s.Buttons == nil {
		s.Buttons = map[string]*button{}
	}
	if s.Outbox == nil {
		s.Outbox = map[string][]*op{}
	}
	if s.Receipts == nil {
		s.Receipts = map[string]string{}
	}
	if s.ReceiptAt == nil {
		s.ReceiptAt = map[string]int64{}
	}
	return s, nil
}

// Limits of what is kept.
const (
	seenFor      = 3 * 24 * time.Hour
	seenMost     = 5000
	buttonsFor   = 14 * 24 * time.Hour
	receiptsMost = 3000
	refsMost     = 300
)

// prune forgets what is old: seen ids, buttons, receipts no op waits on.
func (s *acctState) prune(now time.Time) {
	cut := now.Add(-seenFor).Unix()
	for id, at := range s.Seen {
		if at < cut {
			delete(s.Seen, id)
		}
	}
	if len(s.Seen) > seenMost {
		dropOldest(s.Seen, len(s.Seen)-seenMost)
	}
	bcut := now.Add(-buttonsFor).Unix()
	for t, b := range s.Buttons {
		if b.Made < bcut {
			delete(s.Buttons, t)
		}
	}
	if len(s.Receipts) > receiptsMost {
		waiting := map[string]bool{}
		for _, q := range s.Outbox {
			for _, o := range q {
				waiting[o.Key], waiting[o.ReplyKey] = true, true
			}
		}
		at := map[string]int64{}
		for k := range s.Receipts {
			if !waiting[k] {
				at[k] = s.ReceiptAt[k]
			}
		}
		for _, k := range oldest(at, len(s.Receipts)-receiptsMost) {
			delete(s.Receipts, k)
			delete(s.ReceiptAt, k)
		}
	}
	for _, p := range s.Places {
		if len(p.Refs) > refsMost {
			nums := make([]int, 0, len(p.Refs))
			for k := range p.Refs {
				n, _ := strconv.Atoi(k[1:])
				nums = append(nums, n)
			}
			sort.Ints(nums)
			for _, n := range nums[:len(nums)-refsMost] {
				delete(p.Refs, "m"+strconv.Itoa(n))
			}
		}
	}
}

func oldest(m map[string]int64, n int) []string {
	if n <= 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return m[keys[i]] < m[keys[j]] })
	if n > len(keys) {
		n = len(keys)
	}
	return keys[:n]
}

func dropOldest(m map[string]int64, n int) {
	for _, k := range oldest(m, n) {
		delete(m, k)
	}
}
