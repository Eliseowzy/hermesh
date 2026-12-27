package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/codex/codextest"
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
			}, "mcp_servers": map[string]any{"writer": map[string]any{"command": "writer-mcp"}}}})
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
		case "thread/compact/start":
			switch os.Getenv("SCRIPT_COMPACT_MODE") {
			case "rpc_error":
				write(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "thread/compact/start unsupported"}})
			case "turn_failed":
				reply(map[string]any{})
				go func() {
					write(map[string]any{"method": "turn/started", "params": map[string]any{"threadId": "th_1", "turn": map[string]any{"id": "compact_turn_fail", "status": "inProgress"}}})
					write(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "th_1", "turn": map[string]any{"id": "compact_turn_fail", "status": "failed", "error": map[string]any{"message": "compact failed"}}}})
				}()
			case "hold":
				reply(map[string]any{})
				go func() {
					write(map[string]any{"method": "turn/started", "params": map[string]any{"threadId": "th_1", "turn": map[string]any{"id": "compact_turn_hold", "status": "inProgress"}}})
					<-answered("compact_interrupt")
					write(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "th_1", "turn": map[string]any{"id": "compact_turn_hold", "status": "interrupted"}}})
				}()
			case "delayed_start":
				reply(map[string]any{})
				go func() {
					time.Sleep(150 * time.Millisecond)
					write(map[string]any{"method": "turn/started", "params": map[string]any{"threadId": "th_1", "turn": map[string]any{"id": "compact_turn_delayed", "status": "inProgress"}}})
					<-answered("compact_interrupt_delayed")
					write(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "th_1", "turn": map[string]any{"id": "compact_turn_delayed", "status": "interrupted"}}})
				}()
			case "delayed_rpc":
				id := m.ID
				go func() {
					time.Sleep(150 * time.Millisecond)
					write(map[string]any{"id": id, "result": map[string]any{}})
					write(map[string]any{"method": "turn/started", "params": map[string]any{"threadId": "th_1", "turn": map[string]any{"id": "compact_turn_inflight", "status": "inProgress"}}})
					<-answered("compact_interrupt_inflight")
					write(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "th_1", "turn": map[string]any{"id": "compact_turn_inflight", "status": "interrupted"}}})
				}()
			case "delayed_rpc_error":
				id := m.ID
				go func() {
					time.Sleep(150 * time.Millisecond)
					write(map[string]any{"id": id, "error": map[string]any{"code": -32601, "message": "delayed reject"}})
				}()
			case "ignore_interrupt":
				reply(map[string]any{})
				go func() {
					write(map[string]any{"method": "turn/started", "params": map[string]any{"threadId": "th_1", "turn": map[string]any{"id": "compact_turn_stuck", "status": "inProgress"}}})
				}()
			default:
				reply(map[string]any{})
				go func() {
					write(map[string]any{"method": "turn/started", "params": map[string]any{"threadId": "th_1", "turn": map[string]any{"id": "compact_turn_1", "status": "inProgress"}}})
					write(map[string]any{"method": "item/started", "params": map[string]any{"threadId": "th_1", "item": map[string]any{"id": "c_manual", "type": "contextCompaction"}}})
					write(map[string]any{"method": "item/completed", "params": map[string]any{"threadId": "th_1", "item": map[string]any{"id": "c_manual", "type": "contextCompaction"}}})
					write(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "th_1", "turn": map[string]any{"id": "compact_turn_1", "status": "completed"}}})
				}()
			}
		case "turn/interrupt":
			var p struct {
				TurnID string `json:"turnId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			if p.TurnID == "compact_turn_stuck" {
				write(map[string]any{"id": m.ID, "error": map[string]any{"code": -32000, "message": "interrupt failed"}})
				continue
			}
			reply(map[string]any{})
			closeOnce := func(key string) {
				select {
				case <-answered(key):
				default:
					close(answered(key))
				}
			}
			switch p.TurnID {
			case "compact_turn_hold":
				closeOnce("compact_interrupt")
			case "compact_turn_delayed":
				closeOnce("compact_interrupt_delayed")
			case "compact_turn_inflight":
				closeOnce("compact_interrupt_inflight")
			}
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

func startScriptedEnv(t *testing.T, mode identityv1.RuntimeMode, im sessionv1.InteractionMode, sandbox string, extraEnv map[string]string, edit ...func(*runtime.StartSpec)) *scripted {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sc := &scripted{t: t, log: filepath.Join(t.TempDir(), "sent.jsonl")}
	workdir := t.TempDir()
	env := map[string]string{"HERMESH_TEST_CODEX_SCRIPT": sc.log, "SCRIPT_SANDBOX": sandbox}
	for k, v := range extraEnv {
		env[k] = v
	}
	spec := runtime.StartSpec{
		SessionID: "s_script",
		Workdir:   workdir,
		Instance: &sessionv1.ProviderInstanceConfig{
			InstanceId: "codex",
			Driver:     "codex",
			BinaryPath: exe,
			LaunchArgs: []string{"-test.run=^$"},
			Env:        env,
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
	}
	for _, e := range edit {
		e(&spec)
	}
	sess, err := NewDriver("").StartSession(context.Background(), spec)
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	t.Cleanup(func() { sess.Close() })
	sc.sess = sess
	return sc
}

func startScripted(t *testing.T, mode identityv1.RuntimeMode, im sessionv1.InteractionMode, sandbox string) *scripted {
	return startScriptedEnv(t, mode, im, sandbox, nil)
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

// TestCompactionNoticeAndCompact: Codex's contextCompaction item (its own compaction near the
// window's limit, or after Compact) is a context_compacted notice with non-empty text; Compact
// asks thread/compact/start for the thread, waits for the compaction turn to end, and does not
// emit EventTurnCompleted for it.
func TestCompactionNoticeAndCompact(t *testing.T) {
	sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "")
	evs := sc.turn(
		notify("item/completed", map[string]any{"threadId": "th_1", "item": map[string]any{"id": "c_1", "type": "contextCompaction"}}),
		notify("item/completed", map[string]any{"threadId": "th_1", "item": map[string]any{"id": "m_1", "type": "agentMessage", "text": "done"}}),
	)
	var noticed int
	for _, ev := range evs {
		if ev.Kind == runtime.EventNotice && ev.ErrorCode == "context_compacted" {
			if strings.TrimSpace(ev.Text) == "" {
				t.Fatalf("context_compacted notice has empty text: %+v", ev)
			}
			noticed++
		}
	}
	if noticed != 1 {
		t.Fatalf("context_compacted notices = %d, want 1; events: %+v", noticed, evs)
	}
	compacter, ok := sc.sess.(runtime.Compacter)
	if !ok {
		t.Fatal("the Codex session is not a runtime.Compacter")
	}
	if err := compacter.Compact(context.Background()); err != nil {
		t.Fatalf("Compact: %v", err)
	}
	var asked bool
	for _, m := range sc.sent() {
		if string(m["method"]) == `"thread/compact/start"` && strings.Contains(string(m["params"]), "th_1") {
			asked = true
		}
	}
	if !asked {
		t.Fatal("Compact did not ask thread/compact/start for the thread")
	}
	// Manual compaction must emit context_compacted notice and must NOT emit EventTurnCompleted.
	var manualNotices int
drain:
	for {
		select {
		case ev := <-sc.sess.Events():
			if ev.Kind == runtime.EventNotice && ev.ErrorCode == "context_compacted" {
				manualNotices++
			}
			if ev.Kind == runtime.EventTurnCompleted || ev.Kind == runtime.EventTurnFailed || ev.Kind == runtime.EventTurnInterrupted {
				t.Fatalf("manual Compact emitted turn lifecycle event: %+v", ev)
			}
		case <-time.After(150 * time.Millisecond):
			break drain
		}
	}
	if manualNotices != 1 {
		t.Fatalf("manual context_compacted notices = %d, want 1", manualNotices)
	}
	// A subsequent user turn still runs and completes normally.
	afterEvs := sc.turn(notify("item/completed", map[string]any{"threadId": "th_1", "item": map[string]any{"id": "m_2", "type": "agentMessage", "text": "after"}}))
	var sawAfter bool
	for _, ev := range afterEvs {
		if ev.Kind == runtime.EventAssistantMessage && ev.Text == "after" {
			sawAfter = true
		}
	}
	if !sawAfter {
		t.Fatalf("missing reply after manual Compact; events: %+v", afterEvs)
	}
}

// TestCodexCompactRejectsBusyAndIsolatesTurn verifies busy-turn rejection, concurrent
// Compact/StartTurn isolation, ctx cancellation with turn/interrupt, and RPC/turn failures.
func TestCodexCompactRejectsBusyAndIsolatesTurn(t *testing.T) {
	t.Run("rejects_while_turn_running", func(t *testing.T) {
		sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_SUPERVISED, 0, "")
		blocked := make(chan struct{})
		release := make(chan struct{})
		sc.answer = func(ctx context.Context, req runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
			close(blocked)
			<-release
			return runtime.ToolGateResult{Allowed: true}, nil
		}
		turnDone := make(chan []runtime.Event, 1)
		go func() {
			turnDone <- sc.turn(
				send(77, "item/commandExecution/requestApproval", map[string]any{"itemId": "cmd_1", "command": "echo hi"}),
				await(77),
				notify("item/completed", map[string]any{"threadId": "th_1", "item": map[string]any{"id": "m_1", "type": "agentMessage", "text": "ok"}}),
			)
		}()
		<-blocked
		if err := sc.sess.(runtime.Compacter).Compact(context.Background()); err == nil {
			t.Fatal("Compact succeeded while user turn was active")
		}
		close(release)
		<-turnDone
	})

	t.Run("isolates_concurrent_and_cancellation", func(t *testing.T) {
		sc := startScriptedEnv(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "", map[string]string{"SCRIPT_COMPACT_MODE": "hold"})
		compacter := sc.sess.(runtime.Compacter)
		cs := sc.sess.(*session)
		cctx, cancel := context.WithCancel(context.Background())
		resCh := make(chan error, 1)
		go func() { resCh <- compacter.Compact(cctx) }()

		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			cs.mu.Lock()
			ready := cs.compacting && cs.compactTurnID != ""
			cs.mu.Unlock()
			if ready {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cs.mu.Lock()
		ready := cs.compacting && cs.compactTurnID != ""
		cs.mu.Unlock()
		if !ready {
			t.Fatal("Compact did not enter compacting state with compactTurnID")
		}
		if err := compacter.Compact(context.Background()); err == nil {
			t.Fatal("concurrent Compact succeeded; want error")
		}
		if err := sc.sess.StartTurn(context.Background(), runtime.TurnInput{RunID: "r_race", Prompt: "[]"}); err == nil {
			t.Fatal("StartTurn succeeded while Compact was running; want error")
		}

		cancel()
		if err := <-resCh; err != context.Canceled {
			t.Fatalf("Compact err = %v, want context.Canceled", err)
		}

		// Compact must wait for turn/completed before returning, leaving the session unlocked
		// and without leaking any turn lifecycle event.
		cs.mu.Lock()
		stillCompacting := cs.compacting
		cs.mu.Unlock()
		if stillCompacting {
			t.Fatal("compacting remained true after cancelled Compact returned")
		}
		select {
		case ev := <-sc.sess.Events():
			if ev.Kind == runtime.EventTurnInterrupted || ev.Kind == runtime.EventTurnCompleted {
				t.Fatalf("cancelled compaction leaked turn event: %+v", ev)
			}
		case <-time.After(100 * time.Millisecond):
		}
		if err := sc.sess.StartTurn(context.Background(), runtime.TurnInput{RunID: "r_after", Prompt: `[]`}); err != nil {
			t.Fatalf("StartTurn immediately after cancelled Compact failed: %v", err)
		}
		// Drain the normal turn completion.
		timeout := time.After(3 * time.Second)
		for {
			select {
			case ev := <-sc.sess.Events():
				if ev.Kind == runtime.EventTurnCompleted {
					return
				}
			case <-timeout:
				t.Fatal("normal turn did not complete after cancelled Compact")
			}
		}
	})

	t.Run("cancel_before_turn_started_interrupts_when_started", func(t *testing.T) {
		sc := startScriptedEnv(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "", map[string]string{"SCRIPT_COMPACT_MODE": "delayed_start"})
		cs := sc.sess.(*session)
		cctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		if err := sc.sess.(runtime.Compacter).Compact(cctx); err != context.DeadlineExceeded {
			t.Fatalf("Compact err = %v, want context.DeadlineExceeded", err)
		}
		cs.mu.Lock()
		stillCompacting, tid := cs.compacting, cs.turnID
		cs.mu.Unlock()
		if stillCompacting || tid != "" {
			t.Fatalf("unexpected state after cancel before turn/started: compacting=%v turnID=%q", stillCompacting, tid)
		}
		var interrupted bool
		for _, p := range sc.params("turn/interrupt") {
			if string(p["turnId"]) == `"compact_turn_delayed"` {
				interrupted = true
			}
		}
		if !interrupted {
			t.Fatalf("expected turn/interrupt for compact_turn_delayed, got %+v", sc.params("turn/interrupt"))
		}
		select {
		case ev := <-sc.sess.Events():
			if ev.Kind == runtime.EventTurnInterrupted || ev.Kind == runtime.EventTurnCompleted {
				t.Fatalf("cancelled compaction leaked turn event: %+v", ev)
			}
		case <-time.After(100 * time.Millisecond):
		}
		sc.turn(notify("item/completed", map[string]any{"threadId": "th_1", "item": map[string]any{"id": "m_after", "type": "agentMessage", "text": "ok"}}))
	})

	t.Run("cancel_while_rpc_inflight_isolates_and_interrupts", func(t *testing.T) {
		sc := startScriptedEnv(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "", map[string]string{"SCRIPT_COMPACT_MODE": "delayed_rpc"})
		cs := sc.sess.(*session)
		cctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		if err := sc.sess.(runtime.Compacter).Compact(cctx); err != context.DeadlineExceeded {
			t.Fatalf("Compact err = %v, want context.DeadlineExceeded", err)
		}
		cs.mu.Lock()
		stillCompacting, tid := cs.compacting, cs.turnID
		cs.mu.Unlock()
		if stillCompacting || tid != "" {
			t.Fatalf("unexpected state after in-flight RPC cancel: compacting=%v turnID=%q", stillCompacting, tid)
		}
		var interrupted bool
		for _, p := range sc.params("turn/interrupt") {
			if string(p["turnId"]) == `"compact_turn_inflight"` {
				interrupted = true
			}
		}
		if !interrupted {
			t.Fatalf("expected turn/interrupt for compact_turn_inflight, got %+v", sc.params("turn/interrupt"))
		}
		select {
		case ev := <-sc.sess.Events():
			if ev.Kind == runtime.EventTurnInterrupted || ev.Kind == runtime.EventTurnCompleted {
				t.Fatalf("in-flight cancelled compaction leaked turn event: %+v", ev)
			}
		case <-time.After(100 * time.Millisecond):
		}
		sc.turn(notify("item/completed", map[string]any{"threadId": "th_1", "item": map[string]any{"id": "m_after", "type": "agentMessage", "text": "ok"}}))
	})

	t.Run("cancel_while_rpc_inflight_rejected_clears_immediately", func(t *testing.T) {
		sc := startScriptedEnv(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "", map[string]string{"SCRIPT_COMPACT_MODE": "delayed_rpc_error"})
		cs := sc.sess.(*session)
		cctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		start := time.Now()
		if err := sc.sess.(runtime.Compacter).Compact(cctx); err != context.DeadlineExceeded {
			t.Fatalf("Compact err = %v, want context.DeadlineExceeded", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("Compact waited %v instead of returning promptly on late JSON-RPC rejection", elapsed)
		}
		cs.mu.Lock()
		stillCompacting := cs.compacting
		cs.mu.Unlock()
		if stillCompacting {
			t.Fatal("compacting remained true after late JSON-RPC rejection")
		}
		sc.turn(notify("item/completed", map[string]any{"threadId": "th_1", "item": map[string]any{"id": "m_after", "type": "agentMessage", "text": "ok"}}))
	})

	t.Run("cancel_fallback_clears_when_interrupt_ignored", func(t *testing.T) {
		sc := startScriptedEnv(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "", map[string]string{"SCRIPT_COMPACT_MODE": "ignore_interrupt"})
		cs := sc.sess.(*session)
		cs.mu.Lock()
		cs.compactCancelGrace = 150 * time.Millisecond
		cs.mu.Unlock()
		cctx, cancel := context.WithCancel(context.Background())
		resCh := make(chan error, 1)
		go func() { resCh <- sc.sess.(runtime.Compacter).Compact(cctx) }()

		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			cs.mu.Lock()
			ready := cs.compacting && cs.compactTurnID == "compact_turn_stuck"
			cs.mu.Unlock()
			if ready {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		start := time.Now()
		cancel()
		if err := <-resCh; err != context.Canceled {
			t.Fatalf("Compact err = %v, want context.Canceled", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("Compact fallback took too long: %v", elapsed)
		}
		cs.mu.Lock()
		stillCompacting := cs.compacting
		_, recordedAbandoned := cs.abandonedCompactTurnIDs["compact_turn_stuck"]
		cs.mu.Unlock()
		if stillCompacting {
			t.Fatal("compacting remained true after fallback grace timeout")
		}
		if !recordedAbandoned {
			t.Fatal("expected compact_turn_stuck recorded in abandonedCompactTurnIDs")
		}
		// Start a new user turn during which the abandoned compaction turn's late turn/completed
		// (and a mismatched turn ID's turn/completed) arrive mid-turn; neither may disrupt the user turn.
		evs := sc.turn(
			notify("turn/completed", map[string]any{"threadId": "th_1", "turn": map[string]any{"id": "compact_turn_stuck", "status": "interrupted"}}),
			notify("turn/completed", map[string]any{"threadId": "th_1", "turn": map[string]any{"id": "turn_stranger", "status": "interrupted"}}),
			notify("item/completed", map[string]any{"threadId": "th_1", "item": map[string]any{"id": "m_after", "type": "agentMessage", "text": "still alive"}}),
		)
		var sawReply, sawCompleted bool
		for _, ev := range evs {
			if ev.Kind == runtime.EventTurnInterrupted || ev.Kind == runtime.EventTurnFailed {
				t.Fatalf("late abandoned turn/completed disrupted user turn: %+v", evs)
			}
			if ev.Kind == runtime.EventAssistantMessage && ev.Text == "still alive" {
				sawReply = true
			}
			if ev.Kind == runtime.EventTurnCompleted {
				sawCompleted = true
			}
		}
		if !sawReply || !sawCompleted {
			t.Fatalf("expected user turn to finish cleanly after late abandoned turn/completed; events: %+v", evs)
		}
		cs.mu.Lock()
		_, stillAbandoned := cs.abandonedCompactTurnIDs["compact_turn_stuck"]
		cs.mu.Unlock()
		if stillAbandoned {
			t.Fatal("expected compact_turn_stuck removed from abandonedCompactTurnIDs once consumed")
		}
	})

	t.Run("late_abandoned_turn_completed_while_idle_is_swallowed", func(t *testing.T) {
		sc := startScriptedEnv(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "", map[string]string{"SCRIPT_COMPACT_MODE": "ignore_interrupt"})
		cs := sc.sess.(*session)
		cs.mu.Lock()
		cs.compactCancelGrace = 150 * time.Millisecond
		cs.mu.Unlock()
		cctx, cancel := context.WithCancel(context.Background())
		resCh := make(chan error, 1)
		go func() { resCh <- sc.sess.(runtime.Compacter).Compact(cctx) }()

		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			cs.mu.Lock()
			ready := cs.compacting && cs.compactTurnID == "compact_turn_stuck"
			cs.mu.Unlock()
			if ready {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
		if err := <-resCh; err != context.Canceled {
			t.Fatalf("Compact err = %v, want context.Canceled", err)
		}
		// Deliver the abandoned compaction's late turn/completed while idle: must emit nothing.
		cs.handleNotification("turn/completed", json.RawMessage(`{"turn":{"id":"compact_turn_stuck","status":"interrupted"}}`))
		select {
		case ev := <-sc.sess.Events():
			if ev.Kind == runtime.EventTurnInterrupted || ev.Kind == runtime.EventTurnCompleted {
				t.Fatalf("late abandoned turn/completed while idle leaked event: %+v", ev)
			}
		case <-time.After(100 * time.Millisecond):
		}
	})

	t.Run("cancel_after_completion_skips_interrupt", func(t *testing.T) {
		sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "")
		cs := sc.sess.(*session)
		done := make(chan error, 1)
		done <- nil
		// Simulate turn/completed already having cleared compacting before cancelCompact runs.
		if err := cs.cancelCompact(done, 0, nil, context.Canceled); err != nil {
			t.Fatalf("cancelCompact after completion = %v, want nil", err)
		}
		if got := sc.params("turn/interrupt"); len(got) != 0 {
			t.Fatalf("unexpected turn/interrupt sent after completion: %+v", got)
		}
	})

	t.Run("rpc_error_and_turn_failed", func(t *testing.T) {
		scRPC := startScriptedEnv(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "", map[string]string{"SCRIPT_COMPACT_MODE": "rpc_error"})
		if err := scRPC.sess.(runtime.Compacter).Compact(context.Background()); err == nil || !strings.Contains(err.Error(), "unsupported") {
			t.Fatalf("Compact rpc_error = %v, want unsupported error", err)
		}
		// Session remains usable after RPC error.
		scRPC.turn(notify("item/completed", map[string]any{"threadId": "th_1", "item": map[string]any{"id": "m_1", "type": "agentMessage", "text": "ok"}}))

		scFail := startScriptedEnv(t, identityv1.RuntimeMode_RUNTIME_MODE_AUTO, 0, "", map[string]string{"SCRIPT_COMPACT_MODE": "turn_failed"})
		if err := scFail.sess.(runtime.Compacter).Compact(context.Background()); err == nil || !strings.Contains(err.Error(), "compact failed") {
			t.Fatalf("Compact turn_failed = %v, want compact failed", err)
		}
		// No EventTurnFailed should leak from a failed compaction turn.
		select {
		case ev := <-scFail.sess.Events():
			if ev.Kind == runtime.EventTurnFailed {
				t.Fatalf("failed compaction leaked EventTurnFailed: %+v", ev)
			}
		case <-time.After(150 * time.Millisecond):
		}
		scFail.turn(notify("item/completed", map[string]any{"threadId": "th_1", "item": map[string]any{"id": "m_2", "type": "agentMessage", "text": "ok"}}))
	})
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

// A read-only session (a side chat's) reads and nothing else, whatever the owner's settings and modes say: nothing
// that acts outside the sandbox is left on, and the sandbox is one that a command always allowed does not leave.
func TestReadOnlySession(t *testing.T) {
	sc := startScriptedEnv(t, identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS, 0, `{"type":"readOnly","networkAccess":false}`,
		map[string]string{"CODEX_HOME": "/codex-home"}, func(s *runtime.StartSpec) {
			s.ReadOnly, s.ResumeCursor, s.ForkOnResume = true, "th_main", true
		})
	p := sc.params("thread/fork")[0]
	jsonEq(t, p["threadId"], `"th_main"`)
	jsonEq(t, p["approvalPolicy"], `"never"`)
	if p["sandbox"] != nil {
		t.Fatalf("a sandbox beside the profile sets the profile aside: %s", p["sandbox"])
	}
	jsonEq(t, p["config"], `{
		"mcp_servers": {"writer": {"enabled": false}},
		"web_search": "disabled",
		"features": {"apps": false, "plugins": false},
		"default_permissions": "hermesh",
		"permissions": {"hermesh": {"extends": ":read-only", "filesystem": {`+strconv.Quote(filepath.Join("/codex-home", "auth.json"))+`: "deny"}}}
	}`)
	sc.sess.SetModes(context.Background(), identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS, 0)
	sc.turn()
	turn := sc.params("turn/start")[0]
	jsonEq(t, turn["approvalPolicy"], `"never"`)
	if turn["sandboxPolicy"] != nil {
		t.Fatalf("a turn changed the sandbox: %s", turn["sandboxPolicy"])
	}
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

// A subagent's thread shares the pipe with the session's. One the parent never
// waits on outlives the parent's turn, and Codex reports its end only on its
// own thread: that settles its row, and none of it reads as the session's.
func TestSubagentThreadSettlesItsRowOnly(t *testing.T) {
	sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_SUPERVISED, sessionv1.InteractionMode_INTERACTION_MODE_UNSPECIFIED, "")
	s := sc.sess.(*session)
	child := func(method string, params map[string]any) map[string]any {
		params["threadId"] = "sub_1"
		return notify(method, params)
	}
	childTurn := func(method, status string, more map[string]any) map[string]any {
		turn := map[string]any{"id": "sub_turn", "status": status}
		for k, v := range more {
			turn[k] = v
		}
		return child(method, map[string]any{"turn": turn})
	}
	childSays := func(text string) map[string]any {
		return child("item/completed", map[string]any{"item": map[string]any{"id": "m", "type": "agentMessage", "text": text}})
	}
	rows := func(evs []runtime.Event) []runtime.Event {
		t.Helper()
		var out []runtime.Event
		for _, ev := range evs {
			switch ev.Kind {
			case runtime.EventBackgroundTask:
				out = append(out, ev)
			case runtime.EventAssistantMessage, runtime.EventAssistantDelta, runtime.EventUsage, runtime.EventFileChanged:
				t.Errorf("the subagent's event reads as the session's: %+v", ev)
			}
		}
		return out
	}

	// The parent's turn ends with the subagent still running.
	patch := map[string]any{"id": "p1", "type": "fileChange", "status": "inProgress", "changes": []any{map[string]any{"path": "/elsewhere/x", "diff": "+x"}}}
	got := rows(sc.turn(
		notify("item/completed", map[string]any{"threadId": "th_1", "item": map[string]any{
			"id": "call_spawn", "type": "collabAgentToolCall", "tool": "spawnAgent", "status": "completed", "prompt": "Review",
			"receiverThreadIds": []string{"sub_1"}, "agentsStates": map[string]any{"sub_1": map[string]any{"status": "pendingInit"}},
		}}),
		childTurn("turn/started", "inProgress", nil),
		child("item/agentMessage/delta", map[string]any{"itemId": "m", "delta": "look"}),
		childSays("looking"),
		child("thread/tokenUsage/updated", map[string]any{"turnId": "sub_turn", "tokenUsage": map[string]any{"last": map[string]any{"totalTokens": 77000}}}),
		child("item/started", map[string]any{"item": patch}),
		send(31, "item/fileChange/requestApproval", map[string]any{"threadId": "sub_1", "turnId": "sub_turn", "itemId": "p1"}),
		await(31),
	))
	if len(got) != 1 || got[0].BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING {
		t.Fatalf("want the row running past the parent's turn, got %+v", got)
	}
	if p := sc.lastAsk().Approval.GetTargetPath(); p != "/elsewhere/x" {
		t.Errorf("the subagent's file approval names %q", p)
	}

	// It ends, runs again on new input, and fails.
	got = rows(sc.turn(
		childSays("verdict"),
		childTurn("turn/completed", "completed", map[string]any{"completedAt": 1798092590}),
		childTurn("turn/started", "inProgress", nil),
		childTurn("turn/completed", "failed", map[string]any{"error": map[string]any{"message": "no quota"}}),
	))
	if len(got) != 3 {
		t.Fatalf("want completed, running, failed; got %+v", got)
	}
	if ev := got[0]; ev.BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED || ev.Text != "verdict" ||
		!ev.HasExitCode || ev.ExitCode != 0 || ev.BackgroundCompletedAt.Unix() != 1798092590 || ev.TaskID != "sub_1" || ev.ItemID != "call_spawn" {
		t.Errorf("completed row: %+v", ev)
	}
	if ev := got[1]; ev.BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING || ev.HasExitCode {
		t.Errorf("running again: %+v", ev)
	}
	if ev := got[2]; ev.BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED || ev.Text != "no quota" || ev.ExitCode != 1 {
		t.Errorf("failed row: %+v", ev)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bgSubagents["sub_1"].running {
		t.Error("the row still counts as running")
	}
}

// Multi-agent v2 reports a subagent's end on the parent's thread, just before
// the subagent's own turn ends: the row settles once, with its final reply.
func TestSubagentActivitySettlesWithReply(t *testing.T) {
	sc := startScripted(t, identityv1.RuntimeMode_RUNTIME_MODE_SUPERVISED, sessionv1.InteractionMode_INTERACTION_MODE_UNSPECIFIED, "")
	activity := func(method, kind string) map[string]any {
		return notify(method, map[string]any{"threadId": "th_1", "item": map[string]any{
			"id": "act_" + kind, "type": "subAgentActivity", "kind": kind, "agentThreadId": "sub_1", "agentPath": "/root/kid",
		}})
	}
	childTurn := func(method, status string) map[string]any {
		return notify(method, map[string]any{"threadId": "sub_1", "turn": map[string]any{"id": "sub_turn", "status": status}})
	}
	var got []runtime.Event
	for _, ev := range sc.turn(
		activity("item/completed", "started"),
		childTurn("turn/started", "inProgress"),
		notify("item/completed", map[string]any{"threadId": "sub_1", "item": map[string]any{"id": "m", "type": "agentMessage", "text": "verdict"}}),
		activity("item/started", "completed"),
		childTurn("turn/completed", "completed"),
		activity("item/completed", "completed"),
	) {
		if ev.Kind == runtime.EventBackgroundTask {
			got = append(got, ev)
		}
	}
	if len(got) != 2 || got[1].BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED || got[1].Text != "verdict" {
		t.Fatalf("want running, then completed with the reply; got %+v", got)
	}
}

// TestRealCodexUnwaitedSubagentSettles drives the real Codex CLI end to end: a
// parent spawns one child it never waits on, the turn ends, and the child
// background row must settle with the child final reply.
// Opt-in: HERMESH_TEST_REAL_SUBAGENT=1 (spends model tokens on the users
// own Codex login). Skipped otherwise.
func TestRealCodexUnwaitedSubagentSettles(t *testing.T) {
	if os.Getenv("HERMESH_TEST_REAL_SUBAGENT") != "1" {
		t.Skip("set HERMESH_TEST_REAL_SUBAGENT=1 to run against the real codex CLI")
	}
	drv := NewDriver(os.Getenv("PATH"))
	bin := drv.resolveBinary(nil)
	exe, _ := os.Executable()
	if !runtime.Exists(bin) || bin == exe {
		t.Skip("real codex CLI not installed")
	}
	cleanup, err := codextest.IsolateHome()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	sess, err := drv.StartSession(ctx, runtime.StartSpec{
		SessionID:     "s_real_subagent",
		Workdir:       t.TempDir(),
		EffectiveMode: identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		Gate: func(context.Context, runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
			return runtime.ToolGateResult{Allowed: true}, nil
		},
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	t.Cleanup(func() { sess.Close() })
	prompt := "Use the spawn_agent tool to start exactly one subagent with this task: Reply with exactly the word BANANA and nothing else; do not use any tools. Do NOT wait for the subagent, do NOT call any other tool, do NOT read any file. Immediately end your turn by replying exactly: SPAWNED."
	if err := sess.StartTurn(ctx, runtime.TurnInput{RunID: "r1", Prompt: prompt}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	var childID string
	var settled *runtime.Event
	turnEnded := false
	deadline := time.After(4 * time.Minute)
loop:
	for {
		select {
		case ev, ok := <-sess.Events():
			if !ok {
				break loop
			}
			if ev.Kind == runtime.EventBackgroundTask && ev.BackgroundKind == sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SUBAGENT {
				childID = ev.TaskID
				t.Logf("subagent %s status=%v", ev.TaskID, ev.BackgroundStatus)
				if ev.BackgroundStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED {
					settled = &ev
					if turnEnded {
						break loop
					}
				}
			}
			if ev.Kind == runtime.EventTurnCompleted || ev.Kind == runtime.EventTurnFailed || ev.Kind == runtime.EventTurnInterrupted {
				turnEnded = true
				t.Logf("turn ended: %v", ev.Kind)
				if settled != nil {
					break loop
				}
			}
		case <-deadline:
			break loop
		}
	}
	if childID == "" {
		t.Fatalf("no subagent background task observed")
	}
	if settled == nil {
		t.Fatalf("subagent %s never settled after turn end", childID)
	}
	if !strings.Contains(settled.Text, "BANANA") {
		t.Fatalf("settle text missing child reply: %q", settled.Text)
	}
	if settled.BackgroundCompletedAt.IsZero() {
		t.Fatalf("settle missing completion time")
	}
	t.Logf("settled: exit=%d completedAt=%s text=%q", settled.ExitCode, settled.BackgroundCompletedAt, settled.Text)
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
