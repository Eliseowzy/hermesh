package herhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
)

// What the chat channels need of her (internal/channel/hub, docs/her-channels.md §6.1): Her's
// main conversation, which is the owner's direct chat with her bot, and a conversation for each
// other place, told what the place is.

// NewPlaceConversation starts a conversation of Her's for a place on a chat channel: label names
// the place where she searches her conversations, note is what she is told of it after her
// system prompt, and scopes lists optional host tool scopes activated for this place. Gives the
// conversation's id.
func (h *Host) NewPlaceConversation(ctx context.Context, label, note string, scopes []string) (string, error) {
	c := conversations{h}
	bot, err := c.bot()
	if err != nil {
		return "", err
	}
	place := map[string]any{"label": label, "note": note}
	if len(scopes) > 0 {
		place["scopes"] = scopes
	}
	raw, err := c.call(ctx, "bots/conversation_new", map[string]any{"bot_id": bot, "place": place})
	if err != nil {
		return "", err
	}
	var r struct {
		SessionID string `json:"session_id"`
	}
	if json.Unmarshal(raw, &r); r.SessionID == "" {
		return "", fmt.Errorf("bots/conversation_new: no session in %s", raw)
	}
	return r.SessionID, nil
}

// openAny attaches conn to one of Her's conversations, "" for her main one; gives bots/open's
// reply and the conversation's session id.
func (h *Host) openAny(ctx context.Context, conn *conn, conv string) (json.RawMessage, string, error) {
	c := conversations{h}
	if conv != "" {
		opened, err := c.open(ctx, conn, conv)
		return opened, conv, err
	}
	bot, err := c.bot()
	if err != nil {
		return nil, "", err
	}
	opened, err := callOn(ctx, conn, "bots/open", map[string]any{"bot_id": bot, "history_limit": 0, "events": convEvents})
	if err != nil {
		return nil, "", err
	}
	var r struct {
		Snapshot struct {
			Session struct {
				SessionID string `json:"session_id"`
			} `json:"session"`
		} `json:"snapshot"`
	}
	if json.Unmarshal(opened, &r); r.Snapshot.Session.SessionID == "" {
		return nil, "", fmt.Errorf("bots/open: no session in its reply")
	}
	return opened, r.Snapshot.Session.SessionID, nil
}

// FollowConversation gives the events of one of Her's conversations, "" for her main one, from
// what runs in it now (an active turn, approvals waiting), until ctx ends or her goes away; the
// channel is closed then. Deltas are left out.
func (h *Host) FollowConversation(ctx context.Context, conv string) (<-chan json.RawMessage, error) {
	conn, err := h.dial(ctx, true)
	if err != nil {
		return nil, err
	}
	opened, id, err := h.openAny(ctx, conn, conv)
	if err != nil {
		conn.Close()
		return nil, err
	}
	seed := snapshotEvents(opened)
	f := &followed{id: id, conn: conn, events: make(chan json.RawMessage, max(256, len(seed)+256))}
	for _, ev := range seed {
		f.events <- ev
	}
	go f.relay()
	go func() {
		<-ctx.Done()
		conn.Close()
	}()
	return f.events, nil
}

// ConversationOp sends op (session/op) to one of Her's conversations, "" for her main one.
func (h *Host) ConversationOp(ctx context.Context, conv string, op any) error {
	conn, err := h.dial(ctx, false)
	if err != nil {
		return err
	}
	defer conn.Close()
	_, id, err := h.openAny(ctx, conn, conv)
	if err != nil {
		return err
	}
	if b, err := json.Marshal(map[string]any{"session_id": id, "op": op}); err == nil {
		h.prompting("session/op", b)
	}
	_, err = callOn(ctx, conn, "session/op", map[string]any{"session_id": id, "op": op})
	return err
}

// ConversationExists says whether one of Her's conversations besides her main one is still
// there: not deleted.
func (h *Host) ConversationExists(ctx context.Context, conv string) (bool, error) {
	c := conversations{h}
	bot, err := c.bot()
	if err != nil {
		return false, err
	}
	raw, err := c.call(ctx, "bots/conversations", map[string]any{"bot_id": bot})
	if err != nil {
		return false, err
	}
	var r struct {
		Conversations []struct {
			SessionID string `json:"session_id"`
		} `json:"conversations"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return false, err
	}
	for _, s := range r.Conversations {
		if s.SessionID == conv {
			return true, nil
		}
	}
	return false, nil
}

// ClearMain sends Her's main conversation to her trash, as its 清空对话 does; the next message
// starts another.
func (h *Host) ClearMain(ctx context.Context) error {
	c := conversations{h}
	bot, err := c.bot()
	if err != nil {
		return err
	}
	_, err = c.call(ctx, "bots/clear", map[string]any{"bot_id": bot})
	return err
}

// BotFolder is the working folder of Her's bot, where what she makes and is sent stays.
func (h *Host) BotFolder() (string, error) {
	bot, err := conversations{h}.bot()
	if err != nil {
		return "", err
	}
	h.mu.Lock()
	home := h.home
	h.mu.Unlock()
	if home == "" {
		return "", errors.New("Her is not running")
	}
	return filepath.Join(home, "bots", bot, "files"), nil
}
