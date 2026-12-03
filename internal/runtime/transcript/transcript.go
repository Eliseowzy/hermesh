// Package transcript reads the conversations Claude Code keeps, and agents keeping them as it does
// (Qoder), to import them (docs/session-import.md §3.1).
//
// Each conversation is a transcript of its own, <dir>/projects/<folder>/<id>.jsonl, one record a
// line; the agents have no command that lists or reads them. Only what the records have long
// carried is read: a record's type, uuid and parent, its time and folder, and a message's role
// and text.
package transcript

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

// Bytes read from a transcript's start (its folder, first prompt and time) and end (its latest
// title, folder, model and time) to list it: transcripts run to a hundred megabytes.
const (
	headBytes = 64 << 10
	tailBytes = 256 << 10
)

// record is what is read of a transcript's line.
type record struct {
	Type              string          `json:"type"`
	UUID              string          `json:"uuid"`
	ParentUUID        *string         `json:"parentUuid"`
	LogicalParentUUID *string         `json:"logicalParentUuid"`
	Timestamp         string          `json:"timestamp"`
	Cwd               string          `json:"cwd"`
	RelocatedCwd      string          `json:"relocatedCwd"`
	IsSidechain       bool            `json:"isSidechain"`
	IsMeta            bool            `json:"isMeta"`
	IsCompactSummary  bool            `json:"isCompactSummary"`
	CustomTitle       string          `json:"customTitle"`
	AgentName         string          `json:"agentName"`
	Message           json.RawMessage `json:"message"`
}

type message struct {
	Role    string          `json:"role"`
	Model   string          `json:"model"`
	Content json.RawMessage `json:"content"`
}

func (r *record) time() time.Time {
	t, _ := time.Parse(time.RFC3339Nano, r.Timestamp)
	return t
}

// conversational: a message of the owner or Claude in the main conversation.
func (r *record) conversational() bool {
	return (r.Type == "user" || r.Type == "assistant") && !r.IsSidechain
}

// prompt is the owner's words in a user record: none for tool results, Claude Code's own notes,
// a compaction's summary, and what the app adds (system reminders, local command output).
func (r *record) prompt() string {
	if r.Type != "user" || r.IsMeta || r.IsCompactSummary || r.IsSidechain {
		return ""
	}
	var m message
	if json.Unmarshal(r.Message, &m) != nil {
		return ""
	}
	var parts []string
	var s string
	if json.Unmarshal(m.Content, &s) == nil {
		parts = []string{s}
	} else {
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		json.Unmarshal(m.Content, &blocks)
		for _, b := range blocks {
			if b.Type == "text" {
				parts = append(parts, b.Text)
			}
		}
	}
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || strings.HasPrefix(p, "<system-reminder>") || strings.HasPrefix(p, "<local-command-") || strings.HasPrefix(p, "<command-") {
			continue
		}
		out = append(out, p)
	}
	return strings.Join(out, "\n\n")
}

// replies are the text Claude wrote in an assistant record (not its thinking or tool calls).
func (r *record) replies() (texts []string, model string) {
	if r.Type != "assistant" || r.IsSidechain {
		return nil, ""
	}
	var m message
	if json.Unmarshal(r.Message, &m) != nil {
		return nil, ""
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	json.Unmarshal(m.Content, &blocks)
	for _, b := range blocks {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			texts = append(texts, b.Text)
		}
	}
	return texts, m.Model
}

// lines decodes the whole records in b, skipping a line cut at either end.
func lines(b []byte, cutStart bool) []record {
	if cutStart {
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		} else {
			return nil
		}
	}
	var out []record
	for _, l := range bytes.Split(b, []byte{'\n'}) {
		var r record
		if len(l) > 0 && json.Unmarshal(l, &r) == nil {
			out = append(out, r)
		}
	}
	return out
}

// summarize lists a transcript from its start and end. Its folder is where it began (each record
// has the shell's folder of the moment, which follows a cd), or where Claude Code moved it.
func summarize(path string, info os.FileInfo) (runtime.NativeSession, bool) {
	f, err := os.Open(path)
	if err != nil {
		return runtime.NativeSession{}, false
	}
	defer f.Close()
	size := info.Size()
	head := make([]byte, min(size, headBytes))
	if _, err := io.ReadFull(f, head); err != nil {
		return runtime.NativeSession{}, false
	}
	tail := head
	cut := false
	if size > headBytes {
		n := min(size, tailBytes)
		tail = make([]byte, n)
		if _, err := f.ReadAt(tail, size-n); err != nil && err != io.EOF {
			return runtime.NativeSession{}, false
		}
		cut = size > n
	}
	s := runtime.NativeSession{ID: strings.TrimSuffix(filepath.Base(path), ".jsonl"), UpdatedAt: info.ModTime()}
	for _, r := range lines(head, false) {
		if s.Cwd == "" && r.Cwd != "" {
			s.Cwd = r.Cwd
		}
		if s.CreatedAt.IsZero() && r.Timestamp != "" {
			s.CreatedAt = r.time()
		}
		if s.Preview == "" {
			s.Preview = r.prompt()
		}
	}
	if s.Preview == "" {
		// Nothing the owner said, as far as its start shows (a session begun and left).
		return runtime.NativeSession{}, false
	}
	for _, r := range lines(tail, cut) {
		switch {
		case r.CustomTitle != "":
			s.Title = r.CustomTitle
		case r.AgentName != "" && s.Title == "":
			s.Title = r.AgentName
		case r.RelocatedCwd != "":
			s.Cwd = r.RelocatedCwd
		case r.conversational():
			if t := r.time(); !t.IsZero() {
				s.UpdatedAt = t
			}
			if _, model := r.replies(); model != "" && !strings.HasPrefix(model, "<") {
				s.Model = model
			}
		}
	}
	s.Title = strings.TrimSpace(s.Title)
	if s.CreatedAt.IsZero() {
		s.CreatedAt = s.UpdatedAt
	}
	return s, s.Cwd != ""
}

// List lists the transcripts kept under dir (<dir>/projects/<folder>/<id>.jsonl), the most
// recently updated first.
func List(ctx context.Context, dir string, opts runtime.NativeListOptions) ([]runtime.NativeSession, bool, error) {
	files, err := filepath.Glob(filepath.Join(dir, "projects", "*", "*.jsonl"))
	if err != nil {
		return nil, false, err
	}
	type file struct {
		path string
		info os.FileInfo
	}
	var all []file
	for _, p := range files {
		info, err := os.Stat(p)
		if err != nil || !opts.Since.IsZero() && info.ModTime().Before(opts.Since) {
			continue
		}
		all = append(all, file{p, info})
	}
	slices.SortFunc(all, func(a, b file) int { return b.info.ModTime().Compare(a.info.ModTime()) })
	var out []runtime.NativeSession
	for _, f := range all {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if opts.Max > 0 && len(out) == opts.Max {
			return out, true, nil
		}
		if s, ok := summarize(f.path, f.info); ok {
			out = append(out, s)
		}
	}
	slices.SortStableFunc(out, func(a, b runtime.NativeSession) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return out, false, nil
}

// Read reads a transcript whole and follows its conversation back from its last
// message (a rewind leaves branches behind; a compaction links back by logicalParentUuid), then
// gives its latest maxTurns turns: each prompt and Claude's text replies to it.
func Read(ctx context.Context, dir, id string, maxTurns int) (*runtime.NativeConversation, error) {
	paths, _ := filepath.Glob(filepath.Join(dir, "projects", "*", id+".jsonl"))
	if len(paths) == 0 {
		return nil, os.ErrNotExist
	}
	info, err := os.Stat(paths[0])
	if err != nil {
		return nil, err
	}
	sum, _ := summarize(paths[0], info)
	f, err := os.Open(paths[0])
	if err != nil {
		return nil, err
	}
	defer f.Close()
	byID := map[string]*record{}
	var last *record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 256<<20)
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var r record
		if json.Unmarshal(sc.Bytes(), &r) != nil || r.UUID == "" {
			continue
		}
		r.Message = slices.Clone(r.Message)
		byID[r.UUID] = &r
		if r.conversational() {
			last = &r
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	var chain []*record
	for r, seen := last, map[string]bool{}; r != nil && !seen[r.UUID]; {
		seen[r.UUID] = true
		chain = append(chain, r)
		next := r.ParentUUID
		if next == nil || *next == "" {
			next = r.LogicalParentUUID
		}
		if next == nil {
			break
		}
		r = byID[*next]
	}
	slices.Reverse(chain)

	var turns []runtime.NativeTurn
	for _, r := range chain {
		if p := r.prompt(); p != "" {
			turns = append(turns, runtime.NativeTurn{ID: r.UUID, Prompt: p, Status: sessionv1.RunStatus_RUN_STATUS_COMPLETED, StartedAt: r.time(), CompletedAt: r.time()})
			continue
		}
		if len(turns) == 0 {
			continue
		}
		t := &turns[len(turns)-1]
		if texts, _ := r.replies(); len(texts) > 0 {
			t.Replies = append(t.Replies, texts...)
		}
		if at := r.time(); !at.IsZero() {
			t.CompletedAt = at
		}
	}
	conv := &runtime.NativeConversation{NativeSession: sum, Earlier: len(turns) > maxTurns}
	conv.ID = id
	if len(turns) > maxTurns {
		turns = turns[len(turns)-maxTurns:]
	}
	conv.Turns = turns
	return conv, nil
}
