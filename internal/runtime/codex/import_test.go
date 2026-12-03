package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

// runThreadStore is a Codex app-server keeping threads, answering thread/list (a page of two
// threads at a time, filtered by cwd as Codex does), thread/read and thread/turns/list in
// Codex 0.173's shapes. It logs each request's method and params.
func runThreadStore(logPath string) {
	logf, _ := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	now := time.Now().Unix()
	str := func(s string) *string { return &s }
	thread := func(id, cwd string, name, originator, parent *string, updated int64, ephemeral bool) map[string]any {
		return map[string]any{"id": id, "cwd": cwd, "name": name, "preview": "first words of " + id,
			"updatedAt": updated, "createdAt": updated - 600, "originator": originator, "parentThreadId": parent, "ephemeral": ephemeral,
			"model": "gpt-6-luna", "reasoningEffort": "xhigh"}
	}
	threads := []map[string]any{
		thread("thr_desktop", "/repo", str("Fix login"), str("Codex Desktop"), nil, now-60, false),
		thread("thr_hermesh", "/repo", str("A Hermesh session"), str("hermesh"), nil, now-120, false),
		thread("thr_cli", "/repo", nil, nil, nil, now-180, false),
		thread("thr_sub", "/repo", nil, str("Codex Desktop"), str("thr_desktop"), now-240, false),
		thread("thr_temp", "/repo", nil, str("codex-tui"), nil, now-300, true),
		thread("thr_old", "/repo", str("Long ago"), str("codex-tui"), nil, now-40*24*3600, false),
		thread("thr_other", "/elsewhere", str("Other"), nil, nil, now-41*24*3600, false),
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var m struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		logf.WriteString(m.Method + " " + string(m.Params) + "\n")
		var p struct {
			Cwd      string  `json:"cwd"`
			Cursor   *string `json:"cursor"`
			ThreadID string  `json:"threadId"`
		}
		json.Unmarshal(m.Params, &p)
		var result any = map[string]any{}
		switch m.Method {
		case "thread/list":
			var page []map[string]any
			for _, t := range threads {
				if p.Cwd == "" || t["cwd"] == p.Cwd {
					page = append(page, t)
				}
			}
			from := 0
			if p.Cursor != nil {
				from, _ = strconv.Atoi(*p.Cursor)
			}
			page = page[from:]
			var next *string
			if len(page) > 2 {
				page, next = page[:2], str(strconv.Itoa(from+2))
			}
			result = map[string]any{"data": page, "nextCursor": next, "backwardsCursor": nil}
		case "thread/read":
			for _, t := range threads {
				if t["id"] == p.ThreadID {
					result = map[string]any{"thread": t}
				}
			}
		case "thread/turns/list":
			// Newest first, as asked; the summary view's user message and final answer.
			result = map[string]any{"nextCursor": "more", "backwardsCursor": nil, "data": []any{
				map[string]any{"id": "turn_2", "status": "interrupted", "startedAt": 1000, "completedAt": nil, "itemsView": "summary", "items": []any{
					map[string]any{"type": "userMessage", "id": "u2", "content": []any{map[string]any{"type": "text", "text": "And the tests?", "text_elements": []any{}}}},
				}},
				map[string]any{"id": "turn_1", "status": "completed", "startedAt": 900, "completedAt": 950, "itemsView": "summary", "items": []any{
					map[string]any{"type": "userMessage", "id": "u1", "content": []any{
						map[string]any{"type": "text", "text": "The login page is blank.", "text_elements": []any{}},
						map[string]any{"type": "image", "url": "data:image/png;base64,AA=="},
					}},
					map[string]any{"type": "agentMessage", "id": "a1", "text": "Fixed the import.", "phase": "final_answer"},
				}},
			}}
		}
		b, _ := json.Marshal(map[string]any{"id": m.ID, "result": result})
		os.Stdout.Write(append(b, '\n'))
	}
}

func threadStore(t *testing.T) (*sessionv1.ProviderInstanceConfig, func() string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "requests")
	cfg := &sessionv1.ProviderInstanceConfig{InstanceId: "codex", Driver: "codex", BinaryPath: exe,
		LaunchArgs: []string{"-test.run=^$"}, Env: map[string]string{"HERMESH_TEST_CODEX_THREADS": log}}
	return cfg, func() string { b, _ := os.ReadFile(log); return string(b) }
}

// TestListNativeSessions: the owner's threads in every folder, page after page from Codex's
// index, newest first, leaving out Hermesh's, sub-agents' and ephemeral ones; since a time,
// and at most so many.
func TestListNativeSessions(t *testing.T) {
	cfg, requests := threadStore(t)
	d := NewDriver("")
	ids := func(list []runtime.NativeSession) string {
		var out []string
		for _, s := range list {
			out = append(out, s.ID)
		}
		return strings.Join(out, " ")
	}
	all, capped, err := d.ListNativeSessions(context.Background(), cfg, runtime.NativeListOptions{})
	if err != nil || capped {
		t.Fatal(err, capped)
	}
	if ids(all) != "thr_desktop thr_cli thr_old thr_other" || all[0].Title != "Fix login" || all[1].Title != "" ||
		all[0].Preview != "first words of thr_desktop" || all[0].Cwd != "/repo" || time.Since(all[0].UpdatedAt) > time.Hour ||
		all[0].UpdatedAt.Sub(all[0].CreatedAt) != 10*time.Minute {
		t.Fatalf("listed %+v", all)
	}
	if r := requests(); strings.Count(r, "thread/list ") != 4 || strings.Contains(r, `"cwd"`) ||
		!strings.Contains(r, `"sortKey":"updated_at"`) || !strings.Contains(r, `"useStateDbOnly":true`) {
		t.Fatalf("requests:\n%s", r)
	}
	recent, _, _ := d.ListNativeSessions(context.Background(), cfg, runtime.NativeListOptions{Since: time.Now().AddDate(0, 0, -30)})
	if ids(recent) != "thr_desktop thr_cli" {
		t.Fatalf("in 30 days: %s", ids(recent))
	}
	two, capped, _ := d.ListNativeSessions(context.Background(), cfg, runtime.NativeListOptions{Max: 2})
	if ids(two) != "thr_desktop thr_cli" || !capped {
		t.Fatalf("at most 2: %s, capped %v", ids(two), capped)
	}
}

// TestReadNativeSession: the thread and its latest turns, oldest first, each the owner's
// words and Codex's answer, and that earlier turns were left out.
func TestReadNativeSession(t *testing.T) {
	cfg, requests := threadStore(t)
	conv, err := NewDriver("").ReadNativeSession(context.Background(), cfg, "thr_desktop", 2)
	if err != nil {
		t.Fatal(err)
	}
	if conv.ID != "thr_desktop" || conv.Title != "Fix login" || conv.Cwd != "/repo" || !conv.Earlier || len(conv.Turns) != 2 ||
		conv.Model != "gpt-6-luna" || conv.Effort != "xhigh" {
		t.Fatalf("read %+v", conv)
	}
	first, second := conv.Turns[0], conv.Turns[1]
	if first.ID != "turn_1" || first.Prompt != "The login page is blank." || len(first.Replies) != 1 || first.Replies[0] != "Fixed the import." ||
		first.Status != sessionv1.RunStatus_RUN_STATUS_COMPLETED || first.StartedAt.Unix() != 900 || first.CompletedAt.Unix() != 950 {
		t.Fatalf("first turn %+v", first)
	}
	if second.ID != "turn_2" || second.Prompt != "And the tests?" || len(second.Replies) != 0 ||
		second.Status != sessionv1.RunStatus_RUN_STATUS_INTERRUPTED || !second.CompletedAt.IsZero() {
		t.Fatalf("second turn %+v", second)
	}
	if r := requests(); !strings.Contains(r, `thread/turns/list {"itemsView":"summary","limit":2,"sortDirection":"desc","threadId":"thr_desktop"}`) {
		t.Fatalf("requests:\n%s", r)
	}
}
