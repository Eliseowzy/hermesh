package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

// The messages below are Codex 0.173's app-server protocol
// (codex-rs/app-server-protocol/schema), as Codex sends them.

// runScriptedAppServer is a Codex app-server whose turns are scripts: a
// turn's prompt is a JSON list of steps, each a message to send or the id of
// one of its own requests whose answer to wait for. It logs every line it
// reads, so a test sees what the session sent. thread/start answers the
// sandbox policy in SCRIPT_SANDBOX; config/read a sandbox_workspace_write.
func runScriptedAppServer(logPath string) {
	logf, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		os.Exit(2)
	}
	var outMu sync.Mutex
	writeRaw := func(b []byte) {
		outMu.Lock()
		os.Stdout.Write(append(b, '\n'))
		outMu.Unlock()
	}
	write := func(v any) {
		b, _ := json.Marshal(v)
		writeRaw(b)
	}
	var ansMu sync.Mutex
	answers := map[string]chan struct{}{}
	answered := func(id string) chan struct{} {
		ansMu.Lock()
		defer ansMu.Unlock()
		if answers[id] == nil {
			answers[id] = make(chan struct{})
		}
		return answers[id]
	}
	turns := 0
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		logf.Write(append(append([]byte{}, sc.Bytes()...), '\n'))
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil || len(m.ID) == 0 {
			continue
		}
		if m.Method == "" {
			close(answered(string(m.ID)))
			continue
		}
		reply := func(res any) { write(map[string]any{"id": m.ID, "result": res}) }
		switch m.Method {
		case "thread/start", "thread/resume", "thread/fork":
			sandbox := os.Getenv("SCRIPT_SANDBOX")
			if sandbox == "" {
				sandbox = "null"
			}
			reply(map[string]any{"thread": map[string]any{"id": "th_1"}, "model": "gpt-5.5", "sandbox": json.RawMessage(sandbox)})
		case "config/read":
			reply(map[string]any{"config": map[string]any{"sandbox_workspace_write": map[string]any{
				"writable_roots": []string{"/extra"}, "network_access": true, "exclude_tmpdir_env_var": false, "exclude_slash_tmp": true,
			}}})
		case "turn/start":
			turns++
			turn := fmt.Sprintf("turn_%d", turns)
			var p struct {
				Input []struct {
					Text string `json:"text"`
				} `json:"input"`
			}
			json.Unmarshal(m.Params, &p)
			reply(map[string]any{"turn": map[string]any{"id": turn, "status": "inProgress"}})
			var steps []struct {
				Send  json.RawMessage `json:"send"`
				Await json.RawMessage `json:"await"`
			}
			json.Unmarshal([]byte(p.Input[0].Text), &steps)
			go func() {
				write(map[string]any{"method": "turn/started", "params": map[string]any{"threadId": "th_1", "turn": map[string]any{"id": turn, "status": "inProgress"}}})
				for _, st := range steps {
					if st.Send != nil {
						writeRaw(st.Send)
					}
					if st.Await != nil {
						<-answered(string(st.Await))
					}
				}
				write(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "th_1", "turn": map[string]any{"id": turn, "status": "completed"}}})
			}()
		default:
			reply(map[string]any{})
		}
	}
	os.Exit(0)
}

func send(id any, method string, params any) map[string]any {
	return map[string]any{"send": map[string]any{"id": id, "method": method, "params": params}}
}

func notify(method string, params any) map[string]any {
	return map[string]any{"send": map[string]any{"method": method, "params": params}}
}

func await(id any) map[string]any { return map[string]any{"await": id} }

type scripted struct {
	t    *testing.T
	sess runtime.Session
	log  string
	mu   sync.Mutex
	asks []runtime.ToolGateRequest
	// answer answers the gate; nil allows.
	answer func(ctx context.Context, req runtime.ToolGateRequest) (runtime.ToolGateResult, error)
}

func startScripted(t *testing.T, mode identityv1.RuntimeMode, im sessionv1.InteractionMode, sandbox string) *scripted {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sc := &scripted{t: t, log: filepath.Join(t.TempDir(), "sent.jsonl")}
	workdir := t.TempDir()
	sess, err := NewDriver("").StartSession(context.Background(), runtime.StartSpec{
		SessionID: "s_script",
		Workdir:   workdir,
		Instance: &sessionv1.ProviderInstanceConfig{
			InstanceId: "codex",
			Driver:     "codex",
			BinaryPath: exe,
			LaunchArgs: []string{"-test.run=^$"},
			Env:        map[string]string{"HERMESH_TEST_CODEX_SCRIPT": sc.log, "SCRIPT_SANDBOX": sandbox},
		},
		EffectiveMode:   mode,
		InteractionMode: im,
		Gate: func(ctx context.Context, req runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
			sc.mu.Lock()
			sc.asks = append(sc.asks, req)
			answer := sc.answer
			sc.mu.Unlock()
			if answer == nil {
				return runtime.ToolGateResult{Allowed: true}, nil
			}
			return answer(ctx, req)
		},
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	t.Cleanup(func() { sess.Close() })
	sc.sess = sess
	return sc
}

// turn runs one turn of steps and returns its events.
func (sc *scripted) turn(steps ...any) []runtime.Event {
	sc.t.Helper()
	b, _ := json.Marshal(steps)
	if err := sc.sess.StartTurn(context.Background(), runtime.TurnInput{RunID: "r", Prompt: string(b)}); err != nil {
		sc.t.Fatalf("StartTurn: %v", err)
	}
	var evs []runtime.Event
	timeout := time.After(10 * time.Second)
	for {
		select {
		case ev := <-sc.sess.Events():
			evs = append(evs, ev)
			if ev.Kind == runtime.EventTurnCompleted || ev.Kind == runtime.EventTurnFailed || ev.Kind == runtime.EventTurnInterrupted {
				return evs
			}
		case <-timeout:
			sc.t.Fatalf("turn did not end; events: %+v", evs)
		}
	}
}

// sent is every message the session sent Codex.
func (sc *scripted) sent() []map[string]json.RawMessage {
	sc.t.Helper()
	b, err := os.ReadFile(sc.log)
	if err != nil {
		sc.t.Fatal(err)
	}
	var out []map[string]json.RawMessage
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var m map[string]json.RawMessage
		if json.Unmarshal([]byte(line), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

// answerTo is the session's whole answer to Codex's request id.
func (sc *scripted) answerTo(id string) map[string]json.RawMessage {
	sc.t.Helper()
	for _, m := range sc.sent() {
		if string(m["id"]) == id && m["method"] == nil {
			return m
		}
	}
	sc.t.Fatalf("no answer to request %s", id)
	return nil
}

// params are the params of each call of method the session made, in order.
func (sc *scripted) params(method string) []map[string]json.RawMessage {
	sc.t.Helper()
	var out []map[string]json.RawMessage
	for _, m := range sc.sent() {
		if string(m["method"]) == `"`+method+`"` {
			var p map[string]json.RawMessage
			json.Unmarshal(m["params"], &p)
			out = append(out, p)
		}
	}
	return out
}

func (sc *scripted) setAnswer(answer func(ctx context.Context, req runtime.ToolGateRequest) (runtime.ToolGateResult, error)) {
	sc.mu.Lock()
	sc.answer = answer
	sc.mu.Unlock()
}

func (sc *scripted) lastAsk() runtime.ToolGateRequest {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if len(sc.asks) == 0 {
		sc.t.Fatal("the owner was never asked")
	}
	return sc.asks[len(sc.asks)-1]
}

func jsonEq(t *testing.T, got json.RawMessage, want string) {
	t.Helper()
	var g, w any
	if json.Unmarshal(got, &g) != nil || json.Unmarshal([]byte(want), &w) != nil {
		t.Fatalf("not JSON: got %s want %s", got, want)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	if string(gb) != string(wb) {
		t.Fatalf("got %s, want %s", gb, wb)
	}
}

// mcpToolApproval is how Codex 0.173 asks to run an MCP tool whose
// annotations do not make it safe (core/src/mcp_tool_call.rs): a form
// elicitation with no fields, marked in _meta.
func mcpToolApproval(id string) map[string]any {
	return send(id, "mcpServer/elicitation/request", map[string]any{
		"threadId": "th_1", "turnId": "turn_1", "serverName": "hermesh", "environmentId": nil,
		"mode": "form", "message": `Allow the hermesh MCP server to run tool "message_send"?`,
		"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		"_meta": map[string]any{
			"codex_approval_kind": "mcp_tool_call", "persist": []string{"session", "always"},
			"tool_name": "message_send", "tool_params": map[string]any{"to": "codex", "message": "hello"},
		},
	})
}

// Issue #90: Codex's MCP tool approval reaches the owner as a tool approval,
// and their answer goes back as the elicitation's action, which Codex reads
// (accept runs the tool, decline is the user's refusal, cancel aborts).
func TestMCPToolApprovalElicitation(t *testing.T) {
	sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "")
	for _, c := range []struct {
		res    runtime.ToolGateResult
		action string
	}{
		{runtime.ToolGateResult{Allowed: true}, "accept"},
		{runtime.ToolGateResult{Allowed: false}, "decline"},
		{runtime.ToolGateResult{CancelTurn: true}, "cancel"},
	} {
		sc.setAnswer(func(context.Context, runtime.ToolGateRequest) (runtime.ToolGateResult, error) { return c.res, nil })
		id := `"mcp_tool_call_approval_` + c.action + `"`
		sc.turn(mcpToolApproval(strings.Trim(id, `"`)), await(strings.Trim(id, `"`)))
		ask := sc.lastAsk()
		if ask.Kind != sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_TOOL_APPROVAL {
			t.Fatalf("asked %v", ask.Kind)
		}
		a := ask.Approval
		if a.ToolCategory != "mcp" || a.ToolName != "mcp__hermesh__message_send" || a.Command != "" ||
			!strings.Contains(a.DiffPreview, `"message": "hello"`) || !strings.Contains(a.Reason, "message_send") {
			t.Fatalf("approval: %+v", a)
		}
		jsonEq(t, sc.answerTo(id)["result"], `{"action":"`+c.action+`","content":{}}`)
	}
}

// A form an MCP server asks through Codex becomes the owner's question, and
// their answer the form's content; a URL to open is declined.
func TestMCPFormElicitation(t *testing.T) {
	sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "")
	sc.setAnswer(func(_ context.Context, req runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
		return runtime.ToolGateResult{Allowed: true, Answers: map[string]*sessionv1.QuestionAnswer{"env": {SelectedOptions: []string{"staging"}}}}, nil
	})
	sc.turn(
		send(5, "mcpServer/elicitation/request", map[string]any{
			"threadId": "th_1", "turnId": "turn_1", "serverName": "deploy", "environmentId": nil,
			"mode": "form", "message": "Where to?", "_meta": nil,
			"requestedSchema": map[string]any{"type": "object", "required": []string{"env"}, "properties": map[string]any{
				"env": map[string]any{"type": "string", "enum": []string{"staging", "prod"}},
			}},
		}),
		await(5),
		send(6, "mcpServer/elicitation/request", map[string]any{
			"threadId": "th_1", "turnId": "turn_1", "serverName": "deploy", "environmentId": nil,
			"mode": "url", "message": "Sign in", "url": "https://example.com/login", "elicitationId": "e1", "_meta": nil,
		}),
		await(6),
	)
	if q := sc.lastAsk().UserInput; q == nil || len(q.Questions) != 1 || q.Questions[0].Id != "env" || len(q.Questions[0].Options) != 2 {
		t.Fatalf("question: %+v", sc.lastAsk())
	}
	jsonEq(t, sc.answerTo("5")["result"], `{"action":"accept","content":{"env":"staging"}}`)
	jsonEq(t, sc.answerTo("6")["result"], `{"action":"decline"}`)
}

// Codex's file change approval names only its item: the approval shows the
// item's files, and the policy judges the one outside the workspace. A
// declined patch changed no file; an applied one did.
func TestFileChangeApproval(t *testing.T) {
	sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "")
	inside := filepath.Join(sc.sess.(*session).spec.Workdir, "a.go")
	outside := filepath.Join(t.TempDir(), "hosts")
	item := func(status string) map[string]any {
		return map[string]any{"id": "call_p", "type": "fileChange", "status": status, "changes": []any{
			map[string]any{"path": inside, "kind": map[string]any{"type": "update", "move_path": nil}, "diff": "-a\n+b"},
			map[string]any{"path": outside, "kind": map[string]any{"type": "add"}, "diff": "+x"},
		}}
	}
	for _, c := range []struct {
		id      int
		allowed bool
		status  string
	}{{7, false, "declined"}, {17, true, "completed"}} {
		sc.setAnswer(func(context.Context, runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
			return runtime.ToolGateResult{Allowed: c.allowed}, nil
		})
		evs := sc.turn(
			notify("item/started", map[string]any{"threadId": "th_1", "turnId": "turn_1", "item": item("inProgress")}),
			send(c.id, "item/fileChange/requestApproval", map[string]any{"threadId": "th_1", "turnId": "turn_1", "itemId": "call_p", "startedAtMs": 1, "reason": "write outside"}),
			await(c.id),
			notify("item/completed", map[string]any{"threadId": "th_1", "turnId": "turn_1", "item": item(c.status)}),
		)
		a := sc.lastAsk().Approval
		if a.ToolCategory != "file_write" || a.TargetPath != outside || !strings.Contains(a.DiffPreview, "-a\n+b") || !strings.Contains(a.DiffPreview, "+x") {
			t.Fatalf("approval: %+v", a)
		}
		var changed []string
		for _, ev := range evs {
			if ev.Kind == runtime.EventFileChanged {
				changed = append(changed, ev.FilePath)
			}
		}
		if c.allowed != (len(changed) == 2) {
			t.Fatalf("%s patch: files changed %v", c.status, changed)
		}
	}
}

// A request for network access is asked as such, not as the command.
func TestNetworkApproval(t *testing.T) {
	sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "")
	sc.turn(
		send(8, "item/commandExecution/requestApproval", map[string]any{
			"kind": "command", "threadId": "th_1", "turnId": "turn_1", "itemId": "c1", "startedAtMs": 1, "environmentId": nil,
			"command": "git fetch", "networkApprovalContext": map[string]any{"host": "github.com", "protocol": "https"},
		}),
		await(8),
	)
	if a := sc.lastAsk().Approval; a.ToolCategory != "network" || a.Command != "" || a.DiffPreview != "github.com" {
		t.Fatalf("approval: %+v", a)
	}
	jsonEq(t, sc.answerTo("8")["result"], `{"decision":"accept"}`)
}

// Approved, the permissions Codex asks for are granted for the turn; refused, none are.
func TestPermissionsApproval(t *testing.T) {
	sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "")
	perms := map[string]any{"network": map[string]any{"enabled": true}, "fileSystem": nil}
	for _, c := range []struct {
		allowed bool
		want    string
	}{{true, `{"permissions":{"network":{"enabled":true},"fileSystem":null},"scope":"turn"}`}, {false, `{"permissions":{},"scope":"turn"}`}} {
		sc.setAnswer(func(context.Context, runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
			return runtime.ToolGateResult{Allowed: c.allowed}, nil
		})
		id := fmt.Sprint(map[bool]int{true: 10, false: 11}[c.allowed])
		sc.turn(
			send(json.Number(id), "item/permissions/requestApproval", map[string]any{
				"threadId": "th_1", "turnId": "turn_1", "itemId": "p1", "environmentId": nil, "startedAtMs": 1,
				"cwd": "/w", "reason": "fetch deps", "permissions": perms,
			}),
			await(json.Number(id)),
		)
		if a := sc.lastAsk().Approval; a.ToolCategory != "permissions" || !strings.Contains(a.DiffPreview, `"enabled": true`) {
			t.Fatalf("approval: %+v", a)
		}
		jsonEq(t, sc.answerTo(id)["result"], c.want)
	}
}

// A request Hermesh does not offer to answer gets an error, not an answer in
// another request's shape.
func TestUnhandledServerRequest(t *testing.T) {
	sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "")
	sc.turn(send(12, "item/tool/call", map[string]any{"threadId": "th_1", "turnId": "turn_1", "callId": "x", "tool": "t", "arguments": map[string]any{}}), await(12))
	ans := sc.answerTo("12")
	if ans["result"] != nil || !strings.Contains(string(ans["error"]), "-32601") {
		t.Fatalf("answer: %s", ans)
	}
}

// When Codex resolves a request itself (serverRequest/resolved), the
// owner's question about it goes.
func TestServerRequestResolvedWithdrawsQuestion(t *testing.T) {
	sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "")
	withdrawn := make(chan error, 1)
	sc.setAnswer(func(ctx context.Context, _ runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
		select {
		case <-ctx.Done():
			withdrawn <- ctx.Err()
			return runtime.ToolGateResult{CancelTurn: true}, ctx.Err()
		case <-time.After(5 * time.Second):
			withdrawn <- nil
			return runtime.ToolGateResult{Allowed: true}, nil
		}
	})
	sc.turn(
		send(13, "item/tool/requestUserInput", map[string]any{
			"threadId": "th_1", "turnId": "turn_1", "itemId": "q", "isBlocking": false, "autoResolutionMs": 10,
			"questions": []any{map[string]any{"id": "q1", "header": "H", "question": "Which?", "isOther": true, "isSecret": false, "options": nil}},
		}),
		notify("serverRequest/resolved", map[string]any{"threadId": "th_1", "requestId": 13}),
		await(13),
	)
	if err := <-withdrawn; err == nil {
		t.Fatal("the question stayed after Codex resolved it")
	}
}

// requestUserInput's free-form answer is offered only where Codex takes one.
func TestRequestUserInputIsOther(t *testing.T) {
	sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "")
	sc.setAnswer(func(context.Context, runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
		return runtime.ToolGateResult{Allowed: true, Answers: map[string]*sessionv1.QuestionAnswer{"pick": {SelectedOptions: []string{"A"}}}}, nil
	})
	opts := []any{map[string]any{"label": "A", "description": ""}, map[string]any{"label": "B", "description": ""}}
	sc.turn(
		send(14, "item/tool/requestUserInput", map[string]any{
			"threadId": "th_1", "turnId": "turn_1", "itemId": "q", "isBlocking": true, "autoResolutionMs": nil,
			"questions": []any{
				map[string]any{"id": "pick", "header": "", "question": "A or B?", "isOther": false, "isSecret": false, "options": opts},
				map[string]any{"id": "free", "header": "", "question": "Why?", "isOther": false, "isSecret": false, "options": nil},
			},
		}),
		await(14),
	)
	qs := sc.lastAsk().UserInput.Questions
	if qs[0].AllowOther || !qs[1].AllowOther {
		t.Fatalf("questions: %+v", qs)
	}
	jsonEq(t, sc.answerTo("14")["result"], `{"answers":{"pick":{"answers":["A"]},"free":{"answers":[]}}}`)
}

// The session opts into the experimental API its background terminal calls
// need, and turn/start carries the sandbox as the policy it takes (it has no
// mode), only when the mode changes: the thread's own for the mode it started
// in, Codex's for the others, workspace-write's from the user's config.
func TestInitializeAndSandboxPolicy(t *testing.T) {
	started := `{"type":"workspaceWrite","writableRoots":["/mine"],"networkAccess":true,"excludeTmpdirEnvVar":false,"excludeSlashTmp":false}`
	sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, started)
	init := sc.params("initialize")
	jsonEq(t, init[0]["capabilities"], `{"experimentalApi":true}`)

	steps := []struct {
		mode   identityv1.RuntimeMode
		im     sessionv1.InteractionMode
		policy string // "" for none
		appr   string
	}{
		{identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "", "on-request"},
		{identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS, 0, `{"type":"dangerFullAccess"}`, "never"},
		{identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS, sessionv1.InteractionMode_INTERACTION_MODE_PLAN, `{"type":"readOnly"}`, "on-request"},
		{identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, started, "on-request"},
	}
	for _, st := range steps {
		if err := sc.sess.SetModes(context.Background(), st.mode, st.im); err != nil {
			t.Fatal(err)
		}
		sc.turn()
	}
	turns := sc.params("turn/start")
	for i, st := range steps {
		p := turns[i]
		if p["sandbox"] != nil {
			t.Fatalf("turn %d sent sandbox, which turn/start does not take: %s", i, p["sandbox"])
		}
		jsonEq(t, p["approvalPolicy"], `"`+st.appr+`"`)
		if st.policy == "" {
			if p["sandboxPolicy"] != nil {
				t.Fatalf("turn %d changed an unchanged sandbox: %s", i, p["sandboxPolicy"])
			}
			continue
		}
		jsonEq(t, p["sandboxPolicy"], st.policy)
	}

	// Started read-only (Plan), workspace-write comes from the user's config.
	sc = startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, sessionv1.InteractionMode_INTERACTION_MODE_PLAN, `{"type":"readOnly","networkAccess":false}`)
	sc.sess.SetModes(context.Background(), identityv1.RuntimeMode_RUNTIME_MODE_AUTO, sessionv1.InteractionMode_INTERACTION_MODE_CODE)
	sc.turn()
	jsonEq(t, sc.params("turn/start")[0]["sandboxPolicy"],
		`{"type":"workspaceWrite","writableRoots":["/extra"],"networkAccess":true,"excludeTmpdirEnvVar":false,"excludeSlashTmp":true}`)
}

// Codex's token usage is the thread's running total and its latest call's:
// a turn's usage is what the total grew by in it, the context what the
// latest call held, out of the model's window.
func TestTokenUsage(t *testing.T) {
	sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "")
	usage := func(turn string, in, cached, out, ctxTokens uint64) map[string]any {
		return notify("thread/tokenUsage/updated", map[string]any{"threadId": "th_1", "turnId": turn, "tokenUsage": map[string]any{
			"total":              map[string]any{"totalTokens": in + out, "inputTokens": in, "cachedInputTokens": cached, "cacheWriteInputTokens": 0, "outputTokens": out, "reasoningOutputTokens": 0},
			"last":               map[string]any{"totalTokens": ctxTokens, "inputTokens": ctxTokens, "cachedInputTokens": 0, "cacheWriteInputTokens": 0, "outputTokens": 0, "reasoningOutputTokens": 0},
			"modelContextWindow": 258400,
		}})
	}
	last := func(evs []runtime.Event) *sessionv1.ContextWindowUsage {
		var u *sessionv1.ContextWindowUsage
		for _, ev := range evs {
			if ev.Kind == runtime.EventUsage {
				u = ev.Usage
			}
		}
		if u == nil {
			t.Fatal("no usage")
		}
		return u
	}
	// A resumed thread's earlier spending (Codex replays it) is not this turn's.
	u := last(sc.turn(usage("turn_0", 5000, 0, 500, 4000), usage("turn_1", 6000, 800, 600, 4800)))
	if u.InputTokens != 1000 || u.OutputTokens != 100 || u.CacheReadTokens != 800 || u.ContextUsedTokens != 4800 || u.ContextLimitTokens != 258400 {
		t.Fatalf("turn 1: %+v", u)
	}
	u = last(sc.turn(usage("turn_2", 6500, 800, 650, 5300)))
	if u.InputTokens != 500 || u.OutputTokens != 50 || u.ContextUsedTokens != 5300 {
		t.Fatalf("turn 2: %+v", u)
	}
}

// A command Codex's user declined did not succeed.
func TestDeclinedCommandFails(t *testing.T) {
	sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "")
	evs := sc.turn(notify("item/completed", map[string]any{"threadId": "th_1", "turnId": "turn_1", "item": map[string]any{
		"id": "c1", "type": "commandExecution", "command": "rm -rf build", "cwd": "/w", "status": "declined", "exitCode": nil, "aggregatedOutput": nil,
	}}))
	for _, ev := range evs {
		if ev.Kind == runtime.EventToolCompleted && ev.ItemID == "c1" {
			if ev.ExitCode == 0 {
				t.Fatalf("declined command reported success: %+v", ev)
			}
			return
		}
	}
	t.Fatal("no completion for the command")
}

func TestWillRetryNoticeNormalizedAndSurfaced(t *testing.T) {
	s := &session{}
	s.handleNotification("error", json.RawMessage(`{"willRetry":true,"error":{"message":"Selected model is at capacity. Please try a different model."}}`))
	got, _ := s.retryNotice.Load().(string)
	if runtime.TransientNoticeFromStderr(got) == "" || !strings.Contains(got, "at capacity") {
		t.Fatalf("expected capacity notice to survive TransientNoticeFromStderr, got %q", got)
	}

	s.handleNotification("error", json.RawMessage(`{"willRetry":true,"error":{"message":"Connection reset by peer"}}`))
	got, _ = s.retryNotice.Load().(string)
	if notice := runtime.TransientNoticeFromStderr(got); !strings.Contains(notice, "Connection reset by peer") || !strings.Contains(notice, "retrying") {
		t.Fatalf("expected plain willRetry message to gain retrying marker, got %q (notice=%q)", got, notice)
	}
}

func TestBackgroundTaskLifecycleAndCollabStates(t *testing.T) {
	s := &session{
		events:      make(chan runtime.Event, 128),
		runningCmds: map[string]*codexCmdState{},
		bgCmds:      map[string]*codexCmdState{},
		bgSubagents: map[string]*codexSubagentState{},
	}

	// 1. Spawn 2 subagents, then partial wait where sub_a completed and sub_b is still running:
	s.handleNotification("item/completed", json.RawMessage(`{
		"item": {
			"id": "call_spawn",
			"type": "collabAgentToolCall",
			"tool": "spawnAgent",
			"prompt": "Audit providers",
			"status": "completed",
			"receiverThreadIds": ["sub_a", "sub_b"]
		}
	}`))
	s.handleNotification("item/completed", json.RawMessage(`{
		"item": {
			"id": "call_wait_1",
			"type": "collabAgentToolCall",
			"tool": "wait",
			"status": "completed",
			"receiverThreadIds": ["sub_a", "sub_b"],
			"agentsStates": {
				"sub_a": {"status": "completed", "message": "Audit A complete"},
				"sub_b": {"status": "running"}
			}
		}
	}`))
	if s.bgSubagents["sub_a"] == nil || s.bgSubagents["sub_a"].running {
		t.Fatalf("expected sub_a settled by agentsStates[completed], got %+v", s.bgSubagents["sub_a"])
	}
	if s.bgSubagents["sub_b"] == nil || !s.bgSubagents["sub_b"].running {
		t.Fatalf("expected sub_b to remain RUNNING when agentsStates[sub_b]=running, got %+v", s.bgSubagents["sub_b"])
	}

	// 2. subAgentActivity(completed) settles sub_b without explicit wait; resumeAgent + interruptAgent toggle cleanly:
	s.handleNotification("item/completed", json.RawMessage(`{
		"item": {
			"id": "act_1",
			"type": "subAgentActivity",
			"agentThreadId": "sub_b",
			"kind": "completed"
		}
	}`))
	if s.bgSubagents["sub_b"].running {
		t.Fatalf("expected sub_b settled by subAgentActivity(completed)")
	}
	s.handleNotification("item/completed", json.RawMessage(`{
		"item": {
			"id": "call_resume",
			"type": "collabAgentToolCall",
			"tool": "resumeAgent",
			"status": "completed",
			"receiverThreadIds": ["sub_b"]
		}
	}`))
	if !s.bgSubagents["sub_b"].running {
		t.Fatalf("expected sub_b re-activated by resumeAgent")
	}
	s.handleNotification("item/completed", json.RawMessage(`{
		"item": {
			"id": "call_int",
			"type": "collabAgentToolCall",
			"tool": "interruptAgent",
			"status": "completed",
			"receiverThreadIds": ["sub_b"]
		}
	}`))
	if s.bgSubagents["sub_b"].running {
		t.Fatalf("expected sub_b stopped by interruptAgent")
	}

	// 3. Background command promoted via processId settles on process/exited:
	s.bgCmds["cmd_bg_1"] = &codexCmdState{itemID: "cmd_bg_1", processID: "proc_77", command: "pytest -q"}
	s.handleNotification("process/outputDelta", json.RawMessage(`{"processHandle":"proc_77","delta":"running...\n"}`))
	s.handleNotification("process/exited", json.RawMessage(`{"processHandle":"proc_77","exitCode":0,"stdout":"all 264 green"}`))
	if s.bgCmds["cmd_bg_1"] != nil {
		t.Fatalf("expected cmd_bg_1 popped on process/exited, got %+v", s.bgCmds["cmd_bg_1"])
	}

	close(s.events)
	bgByID := map[string]runtime.Event{}
	for ev := range s.events {
		if ev.Kind == runtime.EventBackgroundTask {
			bgByID[ev.TaskID] = ev
		}
	}
	if ev := bgByID["sub_a"]; ev.BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED || ev.Text != "Audit A complete" {
		t.Fatalf("unexpected sub_a final event: %+v", ev)
	}
	if ev := bgByID["sub_b"]; ev.BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED {
		t.Fatalf("unexpected sub_b final event: %+v", ev)
	}
	if ev := bgByID["cmd_bg_1"]; ev.BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED || ev.Output != "all 264 green" {
		t.Fatalf("unexpected cmd_bg_1 final event: %+v", ev)
	}
}
