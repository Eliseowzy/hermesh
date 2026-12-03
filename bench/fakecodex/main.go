// Command fakecodex speaks the Codex app-server protocol (JSON-RPC over
// stdio, JSONL) so load tests exercise the real Codex adapter, process
// spawning and pipes without calling a model. Behaviour per turn:
//
//	FAKE_CODEX_TURN_MS       total turn duration (default 200)
//	FAKE_CODEX_DELTAS        agentMessage delta notifications (default 20)
//	FAKE_CODEX_COMMANDS      commandExecution items (default 2)
//	FAKE_CODEX_OUTPUT_BYTES  aggregated output per command (default 512)
//	FAKE_CODEX_WRITE         files written per turn (default 1)
//	FAKE_CODEX_MESSAGES      agent messages between commands (default 0)
//	FAKE_CODEX_BALLAST_MB    resident memory to hold, like a real CLI (default 0)
//	FAKE_CODEX_REJECT_ANSWER  ask an async question and reject input sent to answer it
//	FAKE_CODEX_MCP_APPROVAL  call the hermesh MCP server's message_send with
//	                         the prompt, asking first as Codex 0.173 does (an
//	                         mcpServer/elicitation/request), and end the turn
//	                         with what came of it
//	FAKE_CODEX_LOG           file to append each thread/start's params to
//	FAKE_CODEX_START_MS      time thread/start takes to answer (default 0)
//	FAKE_CODEX_FAIL_START    a file: while it exists, thread/start removes
//	                         it and Codex exits, as one dying at its start
//	FAKE_CODEX_OVERLOADED    a file holding a count: while it is above 0, a
//	                         turn fails after its commands as Codex's does on
//	                         a model at capacity, and the count goes down
//	FAKE_CODEX_THREADS       a directory keeping threads' names and archived
//	                         state across processes, as Codex does:
//	                         thread/name/set, thread/archive and
//	                         thread/unarchive answer as Codex 0.167 does, and
//	                         thread/resume refuses an archived thread, and
//	                         one another Codex process has open (a file
//	                         <thread>.busy), as Codex 0.169 does, which
//	                         thread/fork still copies; each of these calls
//	                         is appended to calls in it
//	FAKE_CODEX_HISTORY       a JSON file of threads Codex keeps, the most
//	                         recently updated first, as [{"id","cwd","name",
//	                         "preview","originator","created" (unix seconds;
//	                         default an hour ago),"turns":[{"id","prompt",
//	                         "reply"}]}]: thread/list (by cwd, if asked),
//	                         thread/read and thread/turns/list (summary view,
//	                         newest first) answer from it
//
// model/list offers gpt-fake-big (the default) and gpt-fake-small;
// config/read answers FAKE_CODEX_CONFIG, a JSON object (default {});
// account/rateLimits/read answers FAKE_CODEX_RATE_LIMITS (default {});
// thread/start answers the model and reasoning effort the thread runs with.
package main

import (
	"bufio"
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

func envInt(k string, d int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return d
}

var (
	turnMS   = envInt("FAKE_CODEX_TURN_MS", 200)
	deltas   = envInt("FAKE_CODEX_DELTAS", 20)
	commands = envInt("FAKE_CODEX_COMMANDS", 2)
	messages = envInt("FAKE_CODEX_MESSAGES", 0)
	outBytes = envInt("FAKE_CODEX_OUTPUT_BYTES", 512)
	writes   = envInt("FAKE_CODEX_WRITE", 1)
	ballast  []byte
)

type msg struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
}

var (
	outMu sync.Mutex
	out   = bufio.NewWriterSize(os.Stdout, 64<<10)
)

func send(v any) {
	b, _ := json.Marshal(v)
	outMu.Lock()
	out.Write(b)
	out.WriteByte('\n')
	out.Flush()
	outMu.Unlock()
}

func reply(id json.RawMessage, result any) { send(map[string]any{"id": id, "result": result}) }
func notify(method string, params any)     { send(map[string]any{"method": method, "params": params}) }
func fail(id json.RawMessage, message string) {
	send(map[string]any{"id": id, "error": map[string]any{"code": -32600, "message": message}})
}

// threads answers thread/name/set, thread/archive and thread/unarchive, and
// refuses to resume an archived thread, keeping state in FAKE_CODEX_THREADS.
// It reports whether it answered (a resume it lets through is not).
func threads(m msg) bool {
	dir := os.Getenv("FAKE_CODEX_THREADS")
	if dir == "" {
		return false
	}
	var p struct {
		ThreadID string `json:"threadId"`
		Name     string `json:"name"`
	}
	json.Unmarshal(m.Params, &p)
	if f, err := os.OpenFile(filepath.Join(dir, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		fmt.Fprintln(f, strings.TrimSpace(m.Method+" "+p.ThreadID+" "+p.Name))
		f.Close()
	}
	archived := filepath.Join(dir, p.ThreadID+".archived")
	_, err := os.Stat(archived)
	isArchived := err == nil
	switch m.Method {
	case "thread/fork":
		return false
	case "thread/resume":
		if _, err := os.Stat(filepath.Join(dir, p.ThreadID+".busy")); err == nil {
			fail(m.ID, "thread "+p.ThreadID+" already has an active writer")
			return true
		}
		if !isArchived {
			return false
		}
		fail(m.ID, fmt.Sprintf("session %s is archived. Run `codex unarchive %s` to unarchive it first.", p.ThreadID, p.ThreadID))
	case "thread/archive":
		if isArchived {
			fail(m.ID, "no rollout found for thread id "+p.ThreadID)
			return true
		}
		os.WriteFile(archived, nil, 0o644)
		reply(m.ID, map[string]any{})
	case "thread/unarchive":
		if !isArchived {
			fail(m.ID, "no archived rollout found for thread id "+p.ThreadID)
			return true
		}
		os.Remove(archived)
		reply(m.ID, map[string]any{"thread": map[string]any{"id": p.ThreadID}})
	case "thread/name/set":
		if isArchived {
			fail(m.ID, "no rollout found for thread id "+p.ThreadID)
			return true
		}
		os.WriteFile(filepath.Join(dir, p.ThreadID+".name"), []byte(p.Name), 0o644)
		reply(m.ID, map[string]any{})
	}
	return true
}

// history answers thread/list, thread/read and thread/turns/list from FAKE_CODEX_HISTORY,
// as Codex 0.173 does. It reports whether it answered.
func history(m msg) bool {
	file := os.Getenv("FAKE_CODEX_HISTORY")
	if file == "" || (m.Method != "thread/list" && m.Method != "thread/read" && m.Method != "thread/turns/list") {
		return false
	}
	type turn struct{ ID, Prompt, Reply string }
	var threads []struct {
		ID, Cwd, Name, Preview string
		Originator             *string
		Created                int64
		Turns                  []turn
	}
	b, _ := os.ReadFile(file)
	json.Unmarshal(b, &threads)
	var p struct {
		Cwd      string `json:"cwd"`
		ThreadID string `json:"threadId"`
	}
	json.Unmarshal(m.Params, &p)
	now := time.Now().Unix()
	thread := func(i int) map[string]any {
		t := threads[i]
		created := cmp.Or(t.Created, now-3600)
		return map[string]any{"id": t.ID, "cwd": t.Cwd, "name": t.Name, "preview": t.Preview, "originator": t.Originator,
			"updatedAt": max(now-int64(i)*60, created), "createdAt": created, "parentThreadId": nil, "ephemeral": false}
	}
	switch m.Method {
	case "thread/list":
		data := []any{}
		for i, t := range threads {
			if p.Cwd == "" || t.Cwd == p.Cwd {
				data = append(data, thread(i))
			}
		}
		reply(m.ID, map[string]any{"data": data, "nextCursor": nil, "backwardsCursor": nil})
		return true
	}
	for i, t := range threads {
		if t.ID != p.ThreadID {
			continue
		}
		if m.Method == "thread/read" {
			reply(m.ID, map[string]any{"thread": thread(i)})
			return true
		}
		data := []any{}
		for j := len(t.Turns) - 1; j >= 0; j-- {
			tu := t.Turns[j]
			at := now - 3600 + int64(j)*60
			data = append(data, map[string]any{"id": tu.ID, "status": "completed", "startedAt": at, "completedAt": at + 30, "itemsView": "summary", "items": []any{
				map[string]any{"type": "userMessage", "id": tu.ID + "_u", "content": []any{map[string]any{"type": "text", "text": tu.Prompt, "text_elements": []any{}}}},
				map[string]any{"type": "agentMessage", "id": tu.ID + "_a", "text": tu.Reply, "phase": "final_answer"},
			}})
		}
		reply(m.ID, map[string]any{"data": data, "nextCursor": nil, "backwardsCursor": nil})
		return true
	}
	fail(m.ID, "thread not found: "+p.ThreadID)
	return true
}

type state struct {
	mu       sync.Mutex
	thread   string
	cwd      string
	turn     int
	cancel   chan struct{}
	nextItem int
	asks     map[string]chan json.RawMessage // our requests to the client, by id, awaiting its answer
}

// ask sends the client a request and waits for its answer.
func (st *state) ask(method string, params any) json.RawMessage {
	st.mu.Lock()
	st.nextItem++
	id := fmt.Sprintf("req_%d", st.nextItem)
	ch := make(chan json.RawMessage, 1)
	st.asks[id] = ch
	st.mu.Unlock()
	send(map[string]any{"id": id, "method": method, "params": params})
	return <-ch
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "exec" {
		os.Exit(1)
	}
	if mb := envInt("FAKE_CODEX_BALLAST_MB", 0); mb > 0 {
		ballast = make([]byte, mb<<20)
		for i := 0; i < len(ballast); i += 4096 {
			ballast[i] = 1
		}
	}
	st := &state{asks: map[string]chan json.RawMessage{}}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64<<10), 32<<20)
	for sc.Scan() {
		var m msg
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if m.Method == "" && len(m.ID) > 0 { // the client's answer to our request
			var id string
			json.Unmarshal(m.ID, &id)
			st.mu.Lock()
			if ch := st.asks[id]; ch != nil {
				delete(st.asks, id)
				ch <- m.Result
			}
			st.mu.Unlock()
			continue
		}
		switch m.Method {
		case "thread/resume", "thread/fork", "thread/archive", "thread/unarchive", "thread/name/set":
			if threads(m) {
				continue
			}
		}
		if history(m) {
			continue
		}
		switch m.Method {
		case "initialize":
			reply(m.ID, map[string]any{"userAgent": "fakecodex/1.0", "platformOs": "fake"})
		case "initialized":
		case "model/list":
			efforts := []any{map[string]any{"reasoningEffort": "low"}, map[string]any{"reasoningEffort": "high"}}
			reply(m.ID, map[string]any{"data": []any{
				map[string]any{"id": "gpt-fake-big", "displayName": "GPT-Fake-Big", "isDefault": true, "defaultReasoningEffort": "high",
					"supportedReasoningEfforts": append(efforts, map[string]any{"reasoningEffort": "xhigh"})},
				map[string]any{"id": "gpt-fake-small", "displayName": "GPT-Fake-Small", "defaultReasoningEffort": "low", "supportedReasoningEfforts": efforts},
			}})
		case "config/read":
			cfg := json.RawMessage(`{}`)
			if c := os.Getenv("FAKE_CODEX_CONFIG"); c != "" {
				cfg = json.RawMessage(c)
			}
			reply(m.ID, map[string]any{"config": cfg})
		case "account/rateLimits/read":
			reply(m.ID, json.RawMessage(cmp.Or(os.Getenv("FAKE_CODEX_RATE_LIMITS"), `{}`)))
		case "thread/start", "thread/resume", "thread/fork":
			if f := os.Getenv("FAKE_CODEX_FAIL_START"); f != "" && os.Remove(f) == nil {
				fmt.Fprintln(os.Stderr, "fakecodex: failing this start")
				os.Exit(1)
			}
			time.Sleep(time.Duration(envInt("FAKE_CODEX_START_MS", 0)) * time.Millisecond)
			if log := os.Getenv("FAKE_CODEX_LOG"); log != "" && m.Method == "thread/start" {
				if f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
					f.Write(append(append([]byte{}, m.Params...), '\n'))
					f.Close()
				}
			}
			var p struct {
				Cwd      string `json:"cwd"`
				ThreadID string `json:"threadId"`
				Model    string `json:"model"`
				Config   struct {
					Effort string `json:"model_reasoning_effort"`
				} `json:"config"`
			}
			json.Unmarshal(m.Params, &p)
			// What it runs with, as Codex answers: what it was passed,
			// else its configuration, else the default model's.
			var cfg struct {
				Model  string `json:"model"`
				Effort string `json:"model_reasoning_effort"`
			}
			json.Unmarshal([]byte(os.Getenv("FAKE_CODEX_CONFIG")), &cfg)
			model := cmp.Or(p.Model, cfg.Model, "gpt-fake-big")
			effort := cmp.Or(p.Config.Effort, cfg.Effort, map[string]string{"gpt-fake-big": "high", "gpt-fake-small": "low"}[model])
			st.mu.Lock()
			st.cwd = p.Cwd
			st.thread = p.ThreadID
			if st.thread == "" || m.Method == "thread/fork" { // a fork is a new thread

				st.thread = fmt.Sprintf("thr_%d_%d", os.Getpid(), time.Now().UnixNano())
			}
			st.mu.Unlock()
			reply(m.ID, map[string]any{"thread": map[string]any{"id": st.thread}, "model": model, "reasoningEffort": effort})
			notify("thread/started", map[string]any{"thread": map[string]any{"id": st.thread}})
		case "turn/start":
			var p struct {
				Input []struct {
					Text string `json:"text"`
				} `json:"input"`
			}
			json.Unmarshal(m.Params, &p)
			st.mu.Lock()
			st.turn++
			turnID := fmt.Sprintf("turn_%d", st.turn)
			cancel := make(chan struct{})
			st.cancel = cancel
			st.mu.Unlock()
			reply(m.ID, map[string]any{"turn": map[string]any{"id": turnID}})
			text := ""
			if len(p.Input) > 0 {
				text = p.Input[0].Text
			}
			go runTurn(st, turnID, text, cancel)
		case "turn/steer":
			if os.Getenv("FAKE_CODEX_REJECT_ANSWER") == "1" {
				fail(m.ID, "this turn cannot accept an answer")
				continue
			}
			reply(m.ID, map[string]any{})
		case "turn/interrupt":
			st.mu.Lock()
			if st.cancel != nil {
				close(st.cancel)
				st.cancel = nil
			}
			st.mu.Unlock()
			reply(m.ID, map[string]any{})
		default:
			if len(m.ID) > 0 && m.Method != "" {
				reply(m.ID, map[string]any{})
			}
		}
	}
}

func (st *state) item() string {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.nextItem++
	return fmt.Sprintf("item_%d", st.nextItem)
}

func runTurn(st *state, turnID, prompt string, cancel chan struct{}) {
	notify("turn/started", map[string]any{"turn": map[string]any{"id": turnID}})
	steps := deltas + commands*2 + messages + writes*2 + 1
	pause := time.Duration(turnMS) * time.Millisecond / time.Duration(max(steps, 1))
	wait := func() bool {
		select {
		case <-cancel:
			return false
		case <-time.After(pause):
			return true
		}
	}
	interrupted := func() {
		notify("turn/completed", map[string]any{"turn": map[string]any{"id": turnID, "status": "interrupted"}})
	}
	if os.Getenv("FAKE_CODEX_REJECT_ANSWER") == "1" {
		notify("item/completed", map[string]any{"item": map[string]any{
			"id": st.item(), "type": "agentMessage", "delivery": "async",
			"questions": []any{map[string]any{"title": "Which color?", "options": []string{"Red", "Blue"}}},
		}})
		<-cancel
		interrupted()
		return
	}
	if os.Getenv("FAKE_CODEX_MCP_APPROVAL") == "1" {
		mcpApproval(st, turnID, prompt)
		return
	}
	output := strings.Repeat("x", outBytes)
	for i := 0; i < commands; i++ {
		id := st.item()
		notify("item/started", map[string]any{"item": map[string]any{"id": id, "type": "commandExecution", "command": "echo fake", "status": "inProgress"}})
		if !wait() {
			interrupted()
			return
		}
		notify("item/completed", map[string]any{"item": map[string]any{"id": id, "type": "commandExecution", "command": "echo fake", "status": "completed", "exitCode": 0, "aggregatedOutput": output}})
		if !wait() {
			interrupted()
			return
		}
		// spread the commentary messages over the commands
		if messages > 0 && i*messages/max(commands, 1) != (i+1)*messages/max(commands, 1) {
			notify("item/completed", map[string]any{"item": map[string]any{"id": st.item(), "type": "agentMessage",
				"text": fmt.Sprintf("Step %d: looked at the output, now checking the next file in the module and running its tests.", i)}})
			if !wait() {
				interrupted()
				return
			}
		}
	}
	if overloaded() {
		e := map[string]any{"message": "Selected model is at capacity. Please try a different model.", "codexErrorInfo": "serverOverloaded", "additionalDetails": nil}
		st.mu.Lock()
		thread := st.thread
		st.mu.Unlock()
		notify("error", map[string]any{"error": e, "willRetry": false, "threadId": thread, "turnId": turnID})
		notify("turn/completed", map[string]any{"turn": map[string]any{"id": turnID, "status": "failed", "error": e}})
		return
	}
	for i := 0; i < writes; i++ {
		id := st.item()
		name := fmt.Sprintf("fake-%s-%d.txt", turnID, i)
		notify("item/started", map[string]any{"item": map[string]any{"id": id, "type": "fileChange", "changes": []any{map[string]any{"path": name, "kind": "add", "diff": ""}}, "status": "inProgress"}})
		st.mu.Lock()
		cwd := st.cwd
		st.mu.Unlock()
		os.WriteFile(filepath.Join(cwd, name), []byte(prompt+"\n"), 0o644)
		if !wait() {
			interrupted()
			return
		}
		notify("item/completed", map[string]any{"item": map[string]any{"id": id, "type": "fileChange", "status": "completed"}})
		if !wait() {
			interrupted()
			return
		}
	}
	msgID := st.item()
	for i := 0; i < deltas; i++ {
		notify("item/agentMessage/delta", map[string]any{"itemId": msgID, "delta": "tok "})
		if !wait() {
			interrupted()
			return
		}
	}
	final := "done: " + prompt
	notify("item/completed", map[string]any{"item": map[string]any{"id": msgID, "type": "agentMessage", "text": final}})
	notify("thread/tokenUsage/updated", map[string]any{"tokenUsage": map[string]any{"total": map[string]any{"inputTokens": 100, "outputTokens": 50}}})
	notify("turn/completed", map[string]any{"turn": map[string]any{"id": turnID, "status": "completed"}})
}

// mcpApproval calls message_send as Codex 0.173 does a tool that is not
// read-only (core/src/mcp_tool_call.rs): it asks with a form elicitation
// that has no fields, marked in _meta, runs the tool on accept and reports
// a decline as the user's refusal.
func mcpApproval(st *state, turnID, prompt string) {
	st.mu.Lock()
	thread := st.thread
	st.mu.Unlock()
	id := st.item()
	args := map[string]any{"message": prompt}
	item := map[string]any{"id": id, "type": "mcpToolCall", "server": "hermesh", "tool": "message_send", "arguments": args, "status": "inProgress"}
	notify("item/started", map[string]any{"item": item})
	var res struct {
		Action string `json:"action"`
	}
	json.Unmarshal(st.ask("mcpServer/elicitation/request", map[string]any{
		"threadId": thread, "turnId": turnID, "serverName": "hermesh", "mode": "form",
		"message":         `Allow the hermesh MCP server to run tool "message_send"?`,
		"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		"_meta":           map[string]any{"codex_approval_kind": "mcp_tool_call", "persist": []string{"session", "always"}, "tool_name": "message_send", "tool_params": args},
	}), &res)
	outcome := "sent"
	switch res.Action {
	case "accept":
		item["status"], item["result"] = "completed", map[string]any{"content": []any{map[string]any{"type": "text", "text": "Sent msg_1."}}}
	case "decline":
		item["status"], item["error"] = "failed", map[string]any{"message": "user rejected MCP tool call"}
		outcome = "the user rejected it"
	default:
		item["status"], item["error"] = "failed", map[string]any{"message": "user cancelled MCP tool call"}
		outcome = "cancelled"
	}
	notify("item/completed", map[string]any{"item": item})
	notify("item/completed", map[string]any{"item": map[string]any{"id": st.item(), "type": "agentMessage", "text": "message_send: " + outcome}})
	notify("turn/completed", map[string]any{"turn": map[string]any{"id": turnID, "status": "completed"}})
}

// overloaded counts FAKE_CODEX_OVERLOADED down: whether this turn fails on
// a model at capacity.
func overloaded() bool {
	f := os.Getenv("FAKE_CODEX_OVERLOADED")
	if f == "" {
		return false
	}
	b, _ := os.ReadFile(f)
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if n <= 0 {
		return false
	}
	os.WriteFile(f, []byte(strconv.Itoa(n-1)), 0o644)
	return true
}
