package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

// Importing from an agent that lists its sessions with their folders (Antigravity): it lists them
// (session/list) and replays one (session/load) as updates, the protocol's way to show a
// conversation again (docs/session-import.md §3.3).

// importClient is one agent process spoken to for an import: its requests to the client are
// declined (nothing is run for a list or a replay); its updates go to onUpdate.
type importClient struct {
	in       io.WriteCloser
	mu       sync.Mutex
	next     int64
	pending  map[int64]chan importMsg
	onUpdate func(sessionID string, update json.RawMessage)
	done     chan struct{}
}

type importMsg struct {
	ID     *json.RawMessage `json:"id"`
	Method string           `json:"method"`
	Params json.RawMessage  `json:"params"`
	Result json.RawMessage  `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (c *importClient) send(v any) error {
	b, _ := json.Marshal(v)
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.in.Write(append(b, '\n'))
	return err
}

func (c *importClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	c.next++
	id := c.next
	ch := make(chan importMsg, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	if err := c.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, m.Error.Message)
		}
		return m.Result, nil
	case <-c.done:
		return nil, fmt.Errorf("the agent ended before answering %s", method)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *importClient) read(out io.Reader) {
	defer close(c.done)
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 64<<20)
	for sc.Scan() {
		var m importMsg
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		switch {
		case m.Method != "" && m.ID != nil: // the agent asks the client: not for an import
			c.send(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32601, "message": "not available while importing"}})
		case m.Method == "session/update":
			var p struct {
				SessionID string          `json:"sessionId"`
				Update    json.RawMessage `json:"update"`
			}
			if json.Unmarshal(m.Params, &p) == nil && c.onUpdate != nil {
				c.onUpdate(p.SessionID, p.Update)
			}
		case m.ID != nil:
			var id int64
			json.Unmarshal(*m.ID, &id)
			c.mu.Lock()
			ch := c.pending[id]
			delete(c.pending, id)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		}
	}
}

// withAgent starts the instance's agent as a session would (its binary, arguments, environment
// and sign-in), checks it lists and loads sessions, and hands it to do.
func (d *Driver) withAgent(ctx context.Context, cfg *sessionv1.ProviderInstanceConfig, onUpdate func(string, json.RawMessage), do func(c *importClient) error) error {
	// QwenPaw's ACP server advertises session/list + loadSession, but session/list only queries
	// in-memory sessions of the current process (empty on a fresh spawn) without replaying history.
	if strings.EqualFold(flavorOf(cfg), "qwenpaw") {
		return errNoImport
	}
	env := d.buildEnv(cfg, cfg.GetEnv())
	prov, cmd := d.resolveLaunch(ctx, cfg, env)
	if cmd.probeErr != nil {
		return cmd.probeErr
	}
	if !runtime.Exists(cmd.bin) {
		return errors.New(prov.notFoundDetail())
	}
	proc := runtime.Command(ctx, cmd.bin, cmd.acpArgs()...)
	proc.Env = append(env, cmd.env...)
	proc.Dir, _ = os.UserHomeDir()
	in, err := proc.StdinPipe()
	if err != nil {
		return err
	}
	out, err := proc.StdoutPipe()
	if err != nil {
		return err
	}
	if err := proc.Start(); err != nil {
		return err
	}
	c := &importClient{in: in, pending: map[int64]chan importMsg{}, onUpdate: onUpdate, done: make(chan struct{})}
	go c.read(out)
	defer func() {
		in.Close()
		select {
		case <-c.done:
		case <-time.After(2 * time.Second):
		}
		proc.Process.Kill()
		proc.Wait()
	}()
	initRes, err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false},
		"clientInfo":         map[string]any{"name": "hermesh", "version": "2.0.0"},
	})
	if err != nil {
		return err
	}
	var caps struct {
		AuthMethods       []acpAuthMethod `json:"authMethods"`
		AgentCapabilities struct {
			LoadSession         bool `json:"loadSession"`
			SessionCapabilities struct {
				List json.RawMessage `json:"list"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	json.Unmarshal(initRes, &caps)
	list := strings.TrimSpace(string(caps.AgentCapabilities.SessionCapabilities.List))
	if !caps.AgentCapabilities.LoadSession || list == "" || list == "null" {
		return errNoImport
	}
	if id := selectAuthMethod(prov.Name(), prov.Auth, caps.AuthMethods, env); id != "" {
		if _, err := c.call(ctx, "authenticate", map[string]any{"methodId": id}); err != nil {
			return err
		}
	}
	return do(c)
}

type listedSession struct {
	SessionID string  `json:"sessionId"`
	Cwd       string  `json:"cwd"`
	Title     *string `json:"title"`
	UpdatedAt *string `json:"updatedAt"`
}

// native is a listed session as Hermesh keeps it. Antigravity 1.5 gives some folders as a URI's
// path, still escaped ("Application%20Support"), and an unknown time as year 1.
func (s listedSession) native() runtime.NativeSession {
	n := runtime.NativeSession{ID: s.SessionID, Cwd: s.Cwd}
	if strings.Contains(n.Cwd, "%") {
		if dir, err := url.PathUnescape(n.Cwd); err == nil {
			n.Cwd = dir
		}
	}
	if s.Title != nil {
		n.Title = strings.TrimSpace(*s.Title)
	}
	if s.UpdatedAt != nil {
		if t, err := time.Parse(time.RFC3339Nano, *s.UpdatedAt); err == nil && t.Year() > 1 {
			n.UpdatedAt = t
		}
	}
	// The protocol gives no start: the latest activity stands for it.
	n.CreatedAt = n.UpdatedAt
	return n
}

// sessions pages through session/list, stopping once found says so.
func sessions(ctx context.Context, c *importClient, found func(listedSession) bool) error {
	params := map[string]any{}
	for range 1000 {
		raw, err := c.call(ctx, "session/list", params)
		if err != nil {
			return err
		}
		var page struct {
			Sessions   []listedSession `json:"sessions"`
			NextCursor *string         `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return err
		}
		for _, s := range page.Sessions {
			if s.SessionID != "" && s.Cwd != "" && found(s) {
				return nil
			}
		}
		if page.NextCursor == nil || *page.NextCursor == "" {
			return nil
		}
		params["cursor"] = *page.NextCursor
	}
	return nil
}

func (d *Driver) listByProtocol(ctx context.Context, cfg *sessionv1.ProviderInstanceConfig, opts runtime.NativeListOptions) ([]runtime.NativeSession, bool, error) {
	var out []runtime.NativeSession
	capped := false
	err := d.withAgent(ctx, cfg, nil, func(c *importClient) error {
		return sessions(ctx, c, func(s listedSession) bool {
			d.listed.Store(cfg.GetInstanceId()+"\x00"+s.SessionID, s)
			n := s.native()
			if !opts.Since.IsZero() && n.UpdatedAt.Before(opts.Since) {
				return false
			}
			if opts.Max > 0 && len(out) == opts.Max {
				capped = true
				return true
			}
			out = append(out, n)
			return false
		})
	})
	slices.SortStableFunc(out, func(a, b runtime.NativeSession) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return out, capped, err
}

// readByProtocol finds the session (as the last list gave it, else session/list: for its folder), has the agent replay it
// (session/load) and keeps its latest maxTurns turns: each of the owner's messages and the
// agent's text after it, not its thoughts or tool calls; and the model it answers with, when it
// is one the agent lists.
func (d *Driver) readByProtocol(ctx context.Context, cfg *sessionv1.ProviderInstanceConfig, id string, maxTurns int) (*runtime.NativeConversation, error) {
	var (
		turns    []runtime.NativeTurn
		lastKind string
		mu       sync.Mutex
	)
	onUpdate := func(sid string, raw json.RawMessage) {
		if sid != id {
			return
		}
		var u struct {
			Kind    string `json:"sessionUpdate"`
			Content struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(raw, &u) != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		text := u.Content.Text
		switch u.Kind {
		case "user_message_chunk":
			if u.Content.Type != "text" {
				return
			}
			if lastKind != "user_message_chunk" || len(turns) == 0 {
				turns = append(turns, runtime.NativeTurn{Status: sessionv1.RunStatus_RUN_STATUS_COMPLETED})
			}
			turns[len(turns)-1].Prompt += text
		case "agent_message_chunk":
			if u.Content.Type != "text" || len(turns) == 0 {
				return
			}
			t := &turns[len(turns)-1]
			if lastKind == "agent_message_chunk" && len(t.Replies) > 0 {
				t.Replies[len(t.Replies)-1] += text
			} else {
				t.Replies = append(t.Replies, text)
			}
		}
		lastKind = u.Kind
	}
	var (
		listed        *listedSession
		model, effort string
	)
	if s, ok := d.listed.Load(cfg.GetInstanceId() + "\x00" + id); ok {
		known := s.(listedSession)
		listed = &known
	}
	err := d.withAgent(ctx, cfg, onUpdate, func(c *importClient) error {
		if listed == nil {
			if err := sessions(ctx, c, func(s listedSession) bool {
				if s.SessionID == id {
					listed = &s
				}
				return listed != nil
			}); err != nil {
				return err
			}
		}
		if listed == nil {
			return os.ErrNotExist
		}
		res, err := c.call(ctx, "session/load", map[string]any{"sessionId": id, "cwd": listed.native().Cwd, "mcpServers": []any{}})
		// Kept only as one the agent says it has: going on, Hermesh sets it.
		models, own, _ := optionsOf(res).list()
		for _, m := range models {
			if m.ID != "" && m.ID == own.Model {
				model = m.ID
				if own.Effort != "" && slices.Contains(m.Efforts, own.Effort) {
					effort = own.Effort
				}
			}
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	kept := turns[:0]
	for _, t := range turns {
		t.Prompt = strings.TrimSpace(t.Prompt)
		if t.Prompt != "" {
			kept = append(kept, t)
		}
	}
	conv := &runtime.NativeConversation{NativeSession: listed.native(), Earlier: len(kept) > maxTurns}
	conv.Model = model
	conv.Effort = effort
	if len(kept) > maxTurns {
		kept = kept[len(kept)-maxTurns:]
	}
	for i := range kept {
		kept[i].ID = fmt.Sprintf("%s_t%d", id, i+1)
	}
	conv.Turns = kept
	return conv, nil
}
