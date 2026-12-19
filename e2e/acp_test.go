package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime/acp"
)

// TestACPAgents drives ACP agents (Gemini and Cursor, played by a scripted
// agent that speaks real ACP) through the real relay, owner daemon and
// agent CLI: discovery, tool calls into the worktree, follow-up turns,
// cancel, and resume after a daemon restart.
func TestACPAgents(t *testing.T) {
	unixOnly(t, "its fake Cursor is a shell script")
	if testing.Short() {
		t.Skip("e2e")
	}
	bin := binaries(t)
	fake := filepath.Join(bin, "fakeacp")
	// Cursor needs `authenticate` and accepts one model, like the real CLI's
	// login and model checks.
	scripts := t.TempDir()
	cursor := filepath.Join(scripts, "cursor-agent")
	if err := os.WriteFile(cursor, []byte("#!/bin/sh\nFAKE_ACP_AUTH=cursor_login FAKE_ACP_MODELS=fast-model exec "+fake+" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The owner grants this agent Gemini and Cursor only.
	w := newOwnerMac(t, []string{"HERMESH_GEMINI_BIN=" + fake, "HERMESH_CURSOR_BIN=" + cursor, "FAKE_ACP_STATE=" + filepath.Join(scripts, "fakeacp")},
		&localv1.GrantSpec{Agents: []string{"gemini", "cursor"}})
	cli := w.cli

	// Discovery: the project lists the installed ACP agents this agent may
	// use, and not the ones outside its grant.
	if r := cli(30*time.Second, "project", "list"); !strings.Contains(r.stdout, "owner-mac/demo") || !strings.Contains(r.stdout, "gemini") ||
		!strings.Contains(r.stdout, "cursor") || strings.Contains(r.stdout, "claude") {
		t.Fatalf("projects: %+v", r)
	}

	// Turn 1: a message, a file write and a shell command in the worktree.
	s1, r := w.startSession(time.Minute, "--agent", "gemini", "--wait",
		"--prompt", "say working on it\nwrite hello.txt hello from gemini\nshell echo shell-ran > ran.txt\nsay done")
	if r.code != 0 || s1.Status != "idle" {
		t.Fatalf("gemini session: %+v", r)
	}
	if !strings.Contains(r.stdout, "done") {
		t.Fatalf("turn result: %s", r.stdout)
	}
	d := cli(30*time.Second, "session", "diff", s1.SessionID)
	if !strings.Contains(d.stdout, "+hello from gemini") || !strings.Contains(d.stdout, "+shell-ran") {
		t.Fatalf("diff: %+v", d)
	}
	if _, err := os.Stat(filepath.Join(w.repo, "hello.txt")); err == nil {
		t.Fatal("the agent wrote into the owner's working tree")
	}
	logsOut := cli(30*time.Second, "session", "events", s1.SessionID, "--limit", "1000")
	for _, want := range []string{"working on it", "Write hello.txt", "echo shell-ran"} {
		if !strings.Contains(logsOut.stdout, want) {
			t.Fatalf("logs missing %q:\n%s", want, logsOut.stdout)
		}
	}

	// Turn 2 continues the same ACP session.
	if r := cli(time.Minute, "session", "send", s1.SessionID, "--wait", "--message", "history"); r.code != 0 || !strings.Contains(r.stdout, "history: 2 turns") {
		t.Fatalf("turn 2: %+v", r)
	}

	// Cursor: authenticate + model selection.
	if s, r := w.startSession(time.Minute, "--agent", "cursor", "--model", "fast-model", "--wait", "--prompt", "say from cursor"); r.code != 0 || s.Status != "idle" {
		t.Fatalf("cursor session: %+v", r)
	}
	if s, r := w.startSession(time.Minute, "--agent", "cursor", "--model", "no-such-model", "--wait", "--prompt", "say x"); r.code != 5 ||
		!strings.Contains(r.stdout, "no-such-model") || s.LastFailure == nil || s.LastFailure.Kind != "model_unavailable" {
		t.Fatalf("unknown model must fail as model_unavailable: %+v", r)
	}
	if _, r := w.startSession(time.Minute, "--agent", "codex", "--prompt", "say x"); r.code != 3 {
		t.Fatalf("agent outside the grant: %+v", r)
	}

	// Interrupt a running turn: the session stays, idle.
	long, _ := w.startSession(30*time.Second, "--agent", "gemini", "--prompt", "say starting\nsleep 60s")
	eventually(t, 30*time.Second, "long session running", func() bool { return w.get(long.SessionID).Status == "running" })
	if c := cli(30*time.Second, "session", "interrupt", long.SessionID); c.code != 0 {
		t.Fatalf("interrupt: %+v", c)
	}
	eventually(t, 30*time.Second, "idle after the interrupt", func() bool { return w.get(long.SessionID).Status == "idle" })

	// The agent process dies in the middle of a turn: the turn is
	// interrupted (exit 7, retryable) and the next message resumes the same
	// ACP session (session/load) with its history.
	_, r = w.send(time.Minute, s1.SessionID, "write partial.txt half done\ncrash")
	if r.code != 7 || !strings.Contains(r.stdout, "agent_crashed") {
		t.Fatalf("crash: %+v", r)
	}
	if d := cli(30*time.Second, "session", "diff", s1.SessionID, "--turn", "3"); !strings.Contains(d.stdout, "+half done") {
		t.Fatalf("the interrupted turn's work: %+v", d)
	}
	if r := cli(time.Minute, "session", "send", s1.SessionID, "--wait", "--message", "history"); r.code != 0 || !strings.Contains(r.stdout, "history: 4 turns") {
		t.Fatalf("after the crash: %+v", r)
	}

	// Restart the daemon: the idle session resumes its ACP session
	// (session/load) on the next message, with its history intact.
	w.restartOwner(false)
	if r := cli(time.Minute, "session", "send", s1.SessionID, "--wait", "--message", "history"); r.code != 0 || !strings.Contains(r.stdout, "history: 5 turns") {
		t.Fatalf("after restart: %+v\n%s", r, w.owner.output())
	}
	if r := cli(30*time.Second, "session", "events", s1.SessionID, "--limit", "1000"); strings.Contains(r.stdout, "replayed") {
		t.Fatalf("the replayed history was logged as new events:\n%s", r.stdout)
	}
}

// Antigravity uses Google's official ACP server (built into `agy acp`, with the
// standalone archive as fallback). Exercise its registered name through the
// relay, owner and CLI, including permission-gated edits and resume.
func TestAntigravityACP(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	for _, mode := range []string{"scripted", "agy_cli", "upgrade_keeps_standalone", "real"} {
		real := mode == "real"
		t.Run(mode, func(t *testing.T) {
			var env []string
			var argsLog string
			var wantArgs string
			switch mode {
			case "real":
				if os.Getenv("HERMESH_REAL_CLI") != "1" {
					t.Skip("set HERMESH_REAL_CLI=1")
				}
				for _, p := range acp.Providers("") {
					if p.Name() == "antigravity" {
						i := p.Discover(context.Background())
						if !i.Available || !i.LoggedIn {
							t.Skipf("Antigravity ACP not ready: %+v", i)
						}
						env = append(env, "HERMESH_ANTIGRAVITY_BIN="+i.Binary)
					}
				}
			case "agy_cli":
				// Keyring-authenticated `agy acp`: official CLI settings.json has no auth.type.
				gemini := t.TempDir()
				os.Mkdir(filepath.Join(gemini, "antigravity-cli"), 0o700)
				os.WriteFile(filepath.Join(gemini, "antigravity-cli", "settings.json"), []byte(`{"agentMode":"auto"}`), 0o600)
				agyDir := t.TempDir()
				src, err := os.ReadFile(filepath.Join(binaries(t), "fakeacp"+exe))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(agyDir, "agy"+exe), src, 0o755); err != nil {
					t.Fatal(err)
				}
				os.WriteFile(filepath.Join(agyDir, "fakeacp.mode"), []byte("acp"), 0o600)
				os.WriteFile(filepath.Join(agyDir, "fakeacp.version"), []byte("agy 1.5.9"), 0o600)
				argsLog = filepath.Join(t.TempDir(), "args.log")
				wantArgs = `["acp"]`
				home := t.TempDir()
				env = []string{
					"HOME=" + home,
					"USERPROFILE=" + home,
					"GEMINI_HOME=" + gemini,
					"PATH=" + agyDir + string(os.PathListSeparator) + os.Getenv("PATH"),
					"SHELL=/bin/sh",
					"FAKE_ACP_ARGS_LOG=" + argsLog,
					"FAKE_ACP_STATE=" + t.TempDir(),
					"FAKE_ACP_RESUME=resume",
					"FAKE_ACP_REQUIRE_MODE=1",
				}
			case "upgrade_keeps_standalone":
				// Existing standalone user installs unauthenticated `agy`: must keep
				// running the working standalone archive rather than breaking sessions.
				home := t.TempDir()
				gemini := t.TempDir()
				os.Mkdir(filepath.Join(gemini, "antigravity-acp"), 0o700)
				os.WriteFile(filepath.Join(gemini, "antigravity-acp", "settings.json"), []byte(`{"auth":{"type":"oauth-personal"}}`), 0o600)
				src, err := os.ReadFile(filepath.Join(binaries(t), "fakeacp"+exe))
				if err != nil {
					t.Fatal(err)
				}
				agyDir := t.TempDir()
				if err := os.WriteFile(filepath.Join(agyDir, "agy"+exe), src, 0o755); err != nil {
					t.Fatal(err)
				}
				os.WriteFile(filepath.Join(agyDir, "fakeacp.mode"), []byte("acp"), 0o600)
				os.WriteFile(filepath.Join(agyDir, "fakeacp.version"), []byte("agy 1.5.9"), 0o600)
				os.WriteFile(filepath.Join(agyDir, "fakeacp.auth"), []byte("oauth-personal"), 0o600)
				standaloneDir := filepath.Join(home, ".local", "share", "antigravity-acp")
				os.MkdirAll(standaloneDir, 0o755)
				standaloneName := "agy_acp_server.par"
				if exe != "" {
					standaloneName = "agy_acp_server" + exe
				}
				if err := os.WriteFile(filepath.Join(standaloneDir, standaloneName), src, 0o755); err != nil {
					t.Fatal(err)
				}
				os.WriteFile(filepath.Join(standaloneDir, "fakeacp.version"), []byte("1.4.5"), 0o600)
				env = []string{
					"HOME=" + home,
					"USERPROFILE=" + home,
					"GEMINI_HOME=" + gemini,
					"PATH=" + agyDir + string(os.PathListSeparator) + os.Getenv("PATH"),
					"SHELL=/bin/sh",
					"FAKE_ACP_STATE=" + t.TempDir(),
					"FAKE_ACP_RESUME=resume",
					"FAKE_ACP_REQUIRE_MODE=1",
				}
			default:
				gemini := t.TempDir()
				os.Mkdir(filepath.Join(gemini, "antigravity-acp"), 0o700)
				os.WriteFile(filepath.Join(gemini, "antigravity-acp", "settings.json"), []byte(`{"auth":{"type":"oauth-personal"}}`), 0o600)
				env = []string{"GEMINI_HOME=" + gemini, "HERMESH_ANTIGRAVITY_BIN=" + filepath.Join(binaries(t), "fakeacp"+exe),
					"FAKE_ACP_STATE=" + t.TempDir(), "FAKE_ACP_RESUME=resume", "FAKE_ACP_REQUIRE_MODE=1"}
			}
			w := newOwnerMac(t, env, &localv1.GrantSpec{Agents: []string{"antigravity"}})
			if r := w.cli(30*time.Second, "project", "list"); r.code != 0 || !strings.Contains(r.stdout, "antigravity") {
				t.Fatalf("discovery: %+v", r)
			}
			prompt := "write agy.txt official-acp\nshell echo acp-shell-ok\nsay done"
			if real {
				prompt = "Create agy.txt containing exactly official-acp. Then run the shell command echo acp-shell-ok. Reply done. Do not make any other changes."
			}
			s, r := w.startSession(3*time.Minute, "--agent", "antigravity", "--wait", "--prompt", prompt)
			if r.code != 0 || s.Status != "idle" {
				t.Fatalf("first turn: %+v", r)
			}
			if d := w.cli(30*time.Second, "session", "diff", s.SessionID); d.code != 0 || !strings.Contains(d.stdout, "+official-acp") {
				t.Fatalf("diff: %+v", d)
			}
			if _, err := os.Stat(filepath.Join(w.repo, "agy.txt")); err == nil {
				t.Fatal("modified the owner's checkout")
			}
			if e := w.cli(30*time.Second, "session", "events", s.SessionID, "--limit", "1000"); !strings.Contains(e.stdout, "acp-shell-ok") {
				t.Fatalf("tool output: %+v", e)
			}
			prompt = "history"
			want := "history: 2 turns"
			if real {
				prompt, want = "What file did you just create? Reply with only its file name, without using any tools.", "agy.txt"
			}
			if r := w.cli(3*time.Minute, "session", "send", s.SessionID, "--wait", "--message", prompt); r.code != 0 || !strings.Contains(r.stdout, want) {
				t.Fatalf("follow-up: %+v", r)
			}
			w.restartOwner(false)
			if !real {
				want = "history: 3 turns"
			}
			if r := w.cli(3*time.Minute, "session", "send", s.SessionID, "--wait", "--message", prompt); r.code != 0 || !strings.Contains(r.stdout, want) {
				t.Fatalf("resume after daemon restart: %+v", r)
			}
			if argsLog != "" && wantArgs != "" {
				b, err := os.ReadFile(argsLog)
				if err != nil || !strings.Contains(string(b), wantArgs) {
					t.Fatalf("expected %s in args log: err=%v log=%q", wantArgs, err, string(b))
				}
			}
		})
	}
}

func TestAntigravityQuotaNotice(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	env, _ := antigravityEnv(t)
	w := newOwnerMac(t, env, &localv1.GrantSpec{Agents: []string{"antigravity"}})
	const notice = "⚠ Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 97h47m55s."
	s, r := w.startSession(time.Minute, "--agent", "antigravity", "--wait", "--prompt", "write partial.txt kept\nsay "+notice)
	if r.code == 0 || s.LastFailure == nil || s.LastFailure.Kind != "quota" || s.LastFailure.Message != notice {
		t.Fatalf("expected a quota failure after the file edit: %+v", r)
	}
	if d := w.cli(time.Minute, "session", "diff", s.SessionID); !strings.Contains(d.stdout, "+kept") {
		t.Fatalf("partial file edit missing: %+v", d)
	}
	// A response discussing the warning must still stream and finish normally.
	s, r = w.send(time.Minute, s.SessionID, "say "+notice+" This is an example.")
	if r.code != 0 || !strings.Contains(s.Result, "This is an example.") {
		t.Fatalf("ordinary response: %+v", r)
	}
}

func TestAntigravityEntityNotFoundAutoRetry(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	env, _ := antigravityEnv(t)
	scripts := filepath.Join(t.TempDir(), "scripts.json")
	b, _ := json.Marshal(map[string]string{
		"[Hermesh] Your last reply was interrupted by a transient network error. This is an automatic retry: continue from where you stopped.": "say recovered after 404",
	})
	if err := os.WriteFile(scripts, b, 0o600); err != nil {
		t.Fatal(err)
	}
	env = append(env, "FAKE_ACP_STATE="+t.TempDir(), "FAKE_ACP_RESUME=resume", "HERMESH_FAKE_SCRIPTS="+scripts)
	w := newOwnerMac(t, env, &localv1.GrantSpec{Agents: []string{"antigravity"}}, "--retry-delay", "200ms")

	const banner = "⚠ NOT_FOUND (code 404): Requested entity was not found."
	s, r := w.startSession(time.Minute, "--agent", "antigravity", "--wait", "--prompt", "write partial.txt kept\nstream "+banner)
	if r.code != 0 || s.Status != "idle" || s.LastFailure != nil || s.Result != "recovered after 404" || s.Ref == "" {
		t.Fatalf("expected automatic in-turn recovery after 404 banner: s=%+v r=%+v", s, r)
	}
	if d := w.cli(time.Minute, "session", "diff", s.SessionID); !strings.Contains(d.stdout, "+kept") {
		t.Fatalf("partial file edit missing: %+v", d)
	}
	var page struct {
		Events []struct {
			Type    string
			Message string
			IsError bool `json:"is_error"`
			Failure *struct{ Kind string }
		}
	}
	json.Unmarshal([]byte(w.cli(time.Minute, "session", "events", s.SessionID, "--limit", "1000", "-o", "json").stdout), &page)
	var retryErrs, started, completed int
	for _, e := range page.Events {
		if e.Type != "error" && strings.Contains(e.Message, "NOT_FOUND") {
			t.Fatalf("404 banner leaked into non-error event: %+v", e)
		}
		switch e.Type {
		case "turn_started":
			started++
		case "turn_completed":
			if e.IsError {
				t.Fatalf("expected non-error turn_completed, got %+v", e)
			}
			completed++
		case "error":
			if e.Failure == nil || e.Failure.Kind != "network" || e.Message != banner+" (retrying in 200ms, 1 of 3)" {
				t.Fatalf("unexpected retry error event: %+v", e)
			}
			retryErrs++
		}
	}
	if retryErrs != 1 || started != 1 || completed != 1 {
		t.Fatalf("expected 1 retry error in 1 completed turn, got errs=%d started=%d completed=%d (%+v)", retryErrs, started, completed, page.Events)
	}

	// A response quoting the banner and explaining more must still stream normally.
	s2, r := w.send(time.Minute, s.SessionID, "say "+banner+" This is an example.")
	if r.code != 0 || s2.Ref != s.Ref || !strings.Contains(s2.Result, "This is an example.") {
		t.Fatalf("ordinary response quoting 404 banner: s=%+v r=%+v", s2, r)
	}
}

func TestAntigravityResumeLoadFallback(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	env, methods := antigravityEnv(t)
	state := t.TempDir()
	env = append(env, "FAKE_ACP_RESUME=load-fallback", "FAKE_ACP_STATE="+state, "FAKE_ACP_REQUIRE_MODE=1")
	w := newOwnerMac(t, env, &localv1.GrantSpec{Agents: []string{"antigravity"}})
	s, r := w.startSession(time.Minute, "--agent", "antigravity", "--wait", "--prompt", "say first reply")
	if r.code != 0 || s.Ref == "" || s.Result != "first reply" {
		t.Fatalf("first turn: %+v", r)
	}
	if _, r := w.send(time.Minute, s.SessionID, "crash"); r.code != 7 || !strings.Contains(r.stdout, "agent_crashed") {
		t.Fatalf("crash: %+v", r)
	}

	// The agent's conversation is gone: after trying to load it, the turn runs
	// in a new one (c59679c2: a lease that cannot resume is recycled).
	history := filepath.Join(state, s.Ref+".json")
	if err := os.Rename(history, history+".unavailable"); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(methods)
	fresh, r := w.send(time.Minute, s.SessionID, "say after the load failed")
	if r.code != 0 || fresh.Result != "after the load failed" || fresh.Ref == "" || fresh.Ref == s.Ref {
		t.Fatalf("after the failed load: %+v", r)
	}
	after, _ := os.ReadFile(methods)
	if called := strings.Fields(string(after[len(before):])); !slices.Contains(called, "session/load") ||
		slices.Index(called, "session/load") > slices.Index(called, "session/new") {
		t.Fatalf("not loaded before a new conversation: %v", called)
	}
	if err := os.Rename(history+".unavailable", history); err != nil {
		t.Fatal(err)
	}

	// It stays in the new conversation.
	resumed, r := w.send(time.Minute, s.SessionID, "history")
	if r.code != 0 || resumed.Ref != fresh.Ref || resumed.Result != "history: 2 turns" {
		t.Fatalf("resumed with history: %+v", r)
	}
	if r := w.cli(time.Minute, "session", "events", s.SessionID, "--limit", "1000"); r.code != 0 || strings.Contains(r.stdout, "replayed say first reply") {
		t.Fatalf("history replay was stored as a new message: %+v", r)
	}
}

// TestAntigravityCapabilityProbeTimeout exercises the user-facing login
// command with a hanging capability probe, with and without the old server.
// An invalid method stops the handshake before authentication.
func TestAntigravityCapabilityProbeTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	bin := binaries(t)
	home, dir := t.TempDir(), t.TempDir()
	fake, err := os.ReadFile(filepath.Join(bin, "fakeacp"+exe))
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, mode); err != nil {
			t.Fatal(err)
		}
	}
	write("agy"+exe, fake, 0o755)
	write("fakeacp.mode", []byte("help-hangs"), 0o600)
	env := []string{
		"HOME=" + home,
		"USERPROFILE=" + home,
		"LOCALAPPDATA=" + t.TempDir(),
		"HERMESH_HOME=" + t.TempDir(),
		"GEMINI_HOME=" + t.TempDir(),
		"HERMESH_ANTIGRAVITY_BIN=",
		"PATH=" + dir,
		"SHELL=/bin/sh",
		"FAKE_ACP_STATE=" + t.TempDir(),
		"FAKE_ACP_AUTH=oauth-personal",
	}
	login := func() result {
		return run(t, env, 30*time.Second, filepath.Join(bin, "hermesh"+exe),
			"agent", "login", "antigravity", "--method", "probe-invalid")
	}
	if r := login(); r.code == 0 || !strings.Contains(r.stderr, "agy acp --help") || !strings.Contains(r.stderr, "timed out") {
		t.Fatalf("expected the capability timeout: %+v", r)
	}

	standalone := "agy_acp_server.par"
	if exe != "" {
		standalone = "agy_acp_server" + exe
	}
	write(standalone, fake, 0o755)
	if r := login(); r.code == 0 || !strings.Contains(r.stderr, "available: other, oauth-personal") {
		t.Fatalf("expected the standalone server's authentication methods: %+v", r)
	}
}

// TestDeepSeekFromDesktopApp: someone with only the DSH Desktop app (no
// `dsh` on PATH) can use DeepSeek Harness: hermeshd runs the dsh the app
// keeps, as the app does (its executable as Node on its CLI script).
func TestDeepSeekFromDesktopApp(t *testing.T) {
	unixOnly(t, "it reads a macOS app bundle")
	if testing.Short() {
		t.Skip("e2e")
	}
	for _, p := range []string{"/opt/homebrew/bin/dsh", "/usr/local/bin/dsh"} {
		if _, err := os.Stat(p); err == nil {
			t.Skipf("%s is installed, and is found first", p)
		}
	}
	fake := filepath.Join(binaries(t), "fakeacp")
	home := t.TempDir()
	app := filepath.Join(home, "Applications/DSH Desktop.app/Contents")
	script := filepath.Join(app, "Resources/app.asar.unpacked/lib/desktop-cli.js")
	os.MkdirAll(filepath.Dir(script), 0o755)
	os.WriteFile(script, nil, 0o644)
	os.MkdirAll(filepath.Join(app, "MacOS"), 0o755)
	os.WriteFile(filepath.Join(app, "MacOS/DSH Desktop"), []byte(fmt.Sprintf("#!/bin/sh\n"+
		"[ \"$ELECTRON_RUN_AS_NODE\" = 1 ] && [ \"$1\" = %q ] || { echo 'not run as Node on its CLI' >&2; exit 3; }\n"+
		"shift\n[ \"$1 $2\" = '--profile acp' ] && shift 2\nexec %q \"$@\"\n", script, fake)), 0o755)

	w := newOwnerMac(t, []string{"HOME=" + home, "PATH=/usr/bin:/bin", "SHELL=/bin/sh", "FAKE_ACP_STATE=" + t.TempDir()},
		&localv1.GrantSpec{Agents: []string{"deepseek"}})
	if r := w.cli(30*time.Second, "project", "list"); !strings.Contains(r.stdout, "deepseek") {
		t.Fatalf("projects: %+v", r)
	}
	s, r := w.startSession(time.Minute, "--agent", "deepseek", "--wait", "--prompt", "say hello from deepseek")
	if r.code != 0 || s.Status != "idle" || !strings.Contains(r.stdout, "hello from deepseek") {
		t.Fatalf("deepseek session: %+v", r)
	}
}

// TestCodeBuddy: CodeBuddy Code installed as its npm package puts
// `codebuddy` on PATH; hermeshd finds it there and starts it as an ACP agent.
func TestCodeBuddy(t *testing.T) {
	unixOnly(t, "its fake CodeBuddy is a shell script")
	if testing.Short() {
		t.Skip("e2e")
	}
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "codebuddy"), []byte(fmt.Sprintf("#!/bin/sh\n"+
		"[ \"$1\" = --acp ] && shift\nexec %q \"$@\"\n", filepath.Join(binaries(t), "fakeacp"))), 0o755)
	w := newOwnerMac(t, []string{"PATH=" + bin + ":/usr/bin:/bin", "SHELL=/bin/sh", "FAKE_ACP_STATE=" + t.TempDir()},
		&localv1.GrantSpec{Agents: []string{"codebuddy"}})
	if r := w.cli(30*time.Second, "project", "list"); !strings.Contains(r.stdout, "codebuddy") {
		t.Fatalf("projects: %+v", r)
	}
	s, r := w.startSession(time.Minute, "--agent", "codebuddy", "--wait", "--prompt", "say hello from codebuddy")
	if r.code != 0 || s.Status != "idle" || !strings.Contains(r.stdout, "hello from codebuddy") {
		t.Fatalf("codebuddy session: %+v", r)
	}
}

// TestMiniMax: MiniMax Code installed via its standalone installer (~/.minimax-code/bin/mcode)
// or on PATH; hermeshd discovers it and runs `mcode acp`.
func TestMiniMax(t *testing.T) {
	unixOnly(t, "its fake MiniMax CLI is a shell script")
	if testing.Short() {
		t.Skip("e2e")
	}
	home := t.TempDir()
	mcodeBin := filepath.Join(home, ".minimax-code", "bin", "mcode")
	if err := os.MkdirAll(filepath.Dir(mcodeBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mcodeBin, []byte(fmt.Sprintf("#!/bin/sh\n"+
		"if [ \"$1\" = --version ]; then echo 0.8.2; exit 0; fi\n"+
		"[ \"$1\" = acp ] && shift\nexec %q \"$@\"\n", filepath.Join(binaries(t), "fakeacp"))), 0o755); err != nil {
		t.Fatal(err)
	}
	w := newOwnerMac(t, []string{"HOME=" + home, "PATH=/usr/bin:/bin", "SHELL=/bin/sh", "FAKE_ACP_STATE=" + t.TempDir()},
		&localv1.GrantSpec{Agents: []string{"minimax"}})
	if r := w.cli(30*time.Second, "project", "list"); !strings.Contains(r.stdout, "minimax") {
		t.Fatalf("projects: %+v", r)
	}
	s, r := w.startSession(time.Minute, "--agent", "minimax", "--wait", "--prompt", "say hello from minimax")
	if r.code != 0 || s.Status != "idle" || !strings.Contains(r.stdout, "hello from minimax") {
		t.Fatalf("minimax session: %+v", r)
	}
}

// TestOMP: OMP installed by its installer (~/.local/bin/omp, not on PATH);
// hermeshd finds it there, runs `omp acp`, and names its flat provider/model
// choices by provider only where two share a name.
func TestOMP(t *testing.T) {
	unixOnly(t, "its fake OMP is a shell script")
	if testing.Short() {
		t.Skip("e2e")
	}
	home := t.TempDir()
	ompBin := filepath.Join(home, ".local", "bin", "omp")
	if err := os.MkdirAll(filepath.Dir(ompBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ompBin, []byte(fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", filepath.Join(binaries(t), "fakeacp"))), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(home, "omp-models.json")
	if err := os.WriteFile(cfg, []byte(`[{"id":"model","category":"model","type":"select","currentValue":"openai-codex/gpt-5.6-luna","options":[`+
		`{"value":"deepseek/deepseek-flash","name":"DeepSeek-V4.1-Flash"},`+
		`{"value":"openai-codex/gpt-5.6-luna","name":"GPT-5.6 Luna"},`+
		`{"value":"openrouter/openai/gpt-5.6-luna","name":"GPT-5.6 Luna"}]}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	argsLog := filepath.Join(home, "args")
	w := newOwnerMac(t, []string{"HOME=" + home, "PATH=/usr/bin:/bin", "SHELL=/bin/sh", "ENV=", "FAKE_ACP_STATE=" + t.TempDir(),
		"FAKE_ACP_OPTIONS=1", "FAKE_ACP_CONFIG=1", "FAKE_ACP_CONFIG_FILE=" + cfg, "FAKE_ACP_ARGS_LOG=" + argsLog},
		&localv1.GrantSpec{Agents: []string{"omp"}})

	want := map[string]string{
		"deepseek/deepseek-flash":        "DeepSeek-V4.1-Flash",
		"openai-codex/gpt-5.6-luna":      "GPT-5.6 Luna · openai-codex",
		"openrouter/openai/gpt-5.6-luna": "GPT-5.6 Luna · openrouter",
	}
	var got map[string]string
	eventually(t, 30*time.Second, "OMP discovered with its models", func() bool {
		res, err := w.app.client.ListMachines(context.Background(), &localv1.ListMachinesRequest{})
		if err != nil || len(res.Machines) == 0 {
			return false
		}
		for _, a := range res.Machines[0].Status.GetAgents() {
			if a.GetName() == "omp" && a.GetAvailable() && a.GetLoggedIn() && !a.GetChecking() {
				got = map[string]string{}
				for _, m := range a.GetModels() {
					got[m.GetId()] = m.GetName()
				}
				return len(got) == len(want)
			}
		}
		return false
	})
	for id, name := range want {
		if got[id] != name {
			t.Fatalf("OMP model names: want %v, got %v", want, got)
		}
	}

	s, r := w.startSession(time.Minute, "--agent", "omp", "--model", "openai-codex/gpt-5.6-luna", "--wait", "--prompt", "say hello from omp")
	if r.code != 0 || s.Status != "idle" || !strings.Contains(r.stdout, "hello from omp") {
		t.Fatalf("omp session: %+v", r)
	}
	if args, err := os.ReadFile(argsLog); err != nil || !strings.Contains(string(args), `["acp"]`) {
		t.Fatalf("want OMP launched as `omp acp`, got %s (%v)", args, err)
	}
}

// TestMiniMaxRealCLI exercises the real `@minimax-ai/code` (`mcode`) binary end-to-end against
// a local OpenAI-compatible mock server: unauthenticated discovery, protocol verification,
// BYOK model discovery & defaults, native session import, in-place continuation, and fresh turns.
func TestMiniMaxRealCLI(t *testing.T) {
	mcode := os.Getenv("HERMESH_REAL_MCODE_BIN")
	if mcode == "" {
		t.Skip("set HERMESH_REAL_MCODE_BIN to run against a real mcode binary")
	}
	if testing.Short() {
		t.Skip("e2e")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		var payload struct {
			Stream   bool `json:"stream"`
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &payload)
		prompt := "ok"
		if len(payload.Messages) > 0 {
			raw := payload.Messages[len(payload.Messages)-1].Content
			var s string
			if json.Unmarshal(raw, &s) == nil {
				prompt = s
			} else {
				var blocks []struct {
					Text string `json:"text"`
				}
				if json.Unmarshal(raw, &blocks) == nil && len(blocks) > 0 {
					prompt = blocks[len(blocks)-1].Text
				}
			}
			if idx := strings.LastIndex(prompt, "</system-reminder>"); idx >= 0 {
				prompt = strings.TrimSpace(prompt[idx+len("</system-reminder>"):])
			}
		}
		reply := "mcode-real-reply: " + strings.TrimSpace(prompt)
		if payload.Stream {
			rw.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(rw, "data: %s\n\n", mustJSON(map[string]any{
				"id": "chatcmpl-1", "object": "chat.completion.chunk",
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "content": reply}, "finish_reason": nil}},
			}))
			fmt.Fprintf(rw, "data: %s\n\n", mustJSON(map[string]any{
				"id": "chatcmpl-1", "object": "chat.completion.chunk",
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
				"usage":   map[string]any{"prompt_tokens": 12, "completion_tokens": 6, "total_tokens": 18},
			}))
			fmt.Fprint(rw, "data: [DONE]\n\n")
			return
		}
		rw.Header().Set("Content-Type", "application/json")
		fmt.Fprint(rw, mustJSON(map[string]any{
			"id": "chatcmpl-1", "object": "chat.completion",
			"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": reply}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 12, "completion_tokens": 6, "total_tokens": 18},
		}))
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	missing := filepath.Join(t.TempDir(), "not-installed")
	nodeDir := filepath.Dir(mcode)
	if resolved, err := filepath.EvalSymlinks(mcode); err == nil {
		_ = resolved
	}
	env := []string{
		"HERMESH_MINIMAX_BIN=" + mcode,
		"MINIMAX_DATA_DIR=" + dataDir,
		"OPENAI_API_KEY=sk-local-mock",
		"NO_PROXY=127.0.0.1,localhost",
		"HTTP_PROXY=",
		"HTTPS_PROXY=",
		"ALL_PROXY=",
		"PATH=" + nodeDir + ":" + os.Getenv("PATH"),
		"HERMESH_CODEX_BIN=" + missing,
		"HERMESH_CLAUDE_BIN=" + missing,
	}
	for _, a := range acp.Agents {
		if a.Name != "minimax" {
			env = append(env, "HERMESH_"+strings.ToUpper(a.Name)+"_BIN="+missing)
		}
	}
	w := newOwnerMac(t, env, &localv1.GrantSpec{Agents: []string{"minimax"}})
	ctx := context.Background()

	// 1. Signed-out discovery reports installed + version, logged_in=false.
	var machineID string
	eventually(t, 45*time.Second, "signed-out minimax discovery", func() bool {
		ms, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil || len(ms.Machines) != 1 {
			return false
		}
		machineID = ms.Machines[0].MachineId
		for _, a := range ms.Machines[0].GetStatus().GetAgents() {
			if a.Name == "minimax" && !a.Checking {
				if !a.Available || a.LoggedIn || a.Version == "" {
					t.Fatalf("unexpected signed-out minimax status: %+v", a)
				}
				return true
			}
		}
		return false
	})

	// 2. Provider maintenance `verify` initializes real `mcode acp` over JSON-RPC.
	reqID := fmt.Sprintf("minimax-verify-%d", time.Now().UnixNano())
	if _, err := w.app.client.MaintainProvider(ctx, &localv1.MaintainProviderRequest{
		MachineId: machineID,
		Operation: &identityv1.MaintainProvider{RequestId: reqID, Provider: "minimax", Action: "verify"},
	}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 45*time.Second, "minimax protocol verify", func() bool {
		ms, _ := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		for _, op := range ms.GetMachines()[0].GetStatus().GetProviderOperations() {
			if op.GetRequest().GetRequestId() == reqID {
				if op.Phase == "failed" {
					t.Fatalf("verify failed: %s", op.Detail)
				}
				return op.Phase == "succeeded"
			}
		}
		return false
	})

	// 3. Configure BYOK provider in isolated MINIMAX_DATA_DIR and create a real native mcode session.
	runMcode := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(mcode, args...)
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("mcode %v failed: %v\n%s", args, err, out)
		}
		return string(out)
	}
	runMcode("provider", "add", "--name", "local-mock", "--base-url", srv.URL+"/v1", "--api-format", "openai-completions", "--model", "mock-m3", "--api-key-env", "OPENAI_API_KEY", "--use")
	execOut := runMcode("exec", "--cwd", w.repo, "--no-ptc", "Ping from native mcode")
	if !strings.Contains(execOut, "mcode-real-reply: Ping from native mcode") {
		t.Fatalf("unexpected mcode exec output: %s", execOut)
	}

	// 4. Force re-discovery and verify signed-in status + URL-encoded custom provider model ID + SetAgentDefaults.
	if _, err := w.app.client.CheckAgents(ctx, &localv1.CheckAgentsRequest{MachineId: machineID}); err != nil {
		t.Fatal(err)
	}
	var discoveredModel string
	eventually(t, 45*time.Second, "signed-in minimax discovery", func() bool {
		ms, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil || len(ms.Machines) != 1 {
			return false
		}
		for _, a := range ms.Machines[0].GetStatus().GetAgents() {
			if a.Name == "minimax" && !a.Checking && a.LoggedIn && a.GetOwn().GetModel() != "" {
				discoveredModel = a.GetOwn().GetModel()
				return true
			}
		}
		return false
	})
	if _, err := w.app.client.SetAgentDefaults(ctx, &localv1.SetAgentDefaultsRequest{
		MachineId: machineID,
		Defaults:  &identityv1.AgentDefaults{Agent: "minimax", Model: discoveredModel},
	}); err != nil {
		t.Fatalf("SetAgentDefaults(%q): %v", discoveredModel, err)
	}

	// 5. List and import the real mcode SQLite session via `mcode acp` (`session/list` + `session/load`).
	sc := w.app.sessions
	var listed *sessionv1.ListImportableSessionsResponse
	eventually(t, 45*time.Second, "real mcode importable session listed", func() bool {
		var err error
		listed, err = sc.ListImportableSessions(ctx, &sessionv1.ListImportableSessionsRequest{
			MachineId: machineID, InstanceId: "minimax", ProjectId: "demo",
		})
		return err == nil && len(listed.GetFolders()) == 1 && len(listed.Folders[0].Sessions) == 1
	})
	nativeID := listed.Folders[0].Sessions[0].NativeId
	imp, err := sc.ImportSession(ctx, &sessionv1.ImportSessionRequest{
		MachineId: machineID, ProjectId: "demo", InstanceId: "minimax", NativeId: nativeID,
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := imp.Session.SessionId
	projRes, err := sc.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sid})
	if err != nil {
		t.Fatal(err)
	}
	var items []string
	for _, it := range projRes.Projection.Items {
		items = append(items, it.Text)
	}
	joined := strings.Join(items, " | ")
	if !strings.Contains(joined, "Ping from native mcode") || !strings.Contains(joined, "mcode-real-reply: Ping from native mcode") ||
		projRes.Projection.Session.GetModelSelection().GetModel() != discoveredModel {
		t.Fatalf("imported real mcode session items=%q model=%q wantModel=%q", joined, projRes.Projection.Session.GetModelSelection().GetModel(), discoveredModel)
	}

	// 6. Continue the imported session in-place through real `mcode acp` (`session/resume`).
	if _, err := sc.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{SessionId: sid, Text: "Follow up from Hermesh"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 60*time.Second, "real mcode continued turn", func() bool {
		r, err := sc.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sid})
		return err == nil && r.Projection.Session.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE && r.Projection.Session.Progress.GetTurnCount() == 2
	})
	after, _ := sc.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sid})
	var afterTexts []string
	for _, it := range after.Projection.Items {
		afterTexts = append(afterTexts, it.Text)
	}
	if !strings.Contains(strings.Join(afterTexts, " | "), "mcode-real-reply: Follow up from Hermesh") {
		t.Fatalf("continued items = %v", afterTexts)
	}

	// 7. Start a brand-new Hermesh session via the `hermesh` CLI against real `mcode acp`.
	s, r := w.startSession(time.Minute, "--agent", "minimax", "--wait", "--prompt", "Fresh Hermesh turn")
	if r.code != 0 || s.Status != "idle" || !strings.Contains(r.stdout, "mcode-real-reply: Fresh Hermesh turn") {
		t.Fatalf("fresh minimax session: s=%+v r=%+v", s, r)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestAntigravityACPMidTurnSteer exercises real mid-turn steering (`hermesh session steer`)
// over ACP through the full Relay + hermeshd + CLI stack, both with fakeacp and with the
// real `agy acp` server (HERMESH_REAL_CLI=1), verifying that active commands finish
// uninterrupted and the steered prompt joins the running turn without cancelling it.
func TestAntigravityACPMidTurnSteer(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	for _, mode := range []string{"scripted", "real"} {
		real := mode == "real"
		t.Run(mode, func(t *testing.T) {
			var env []string
			var modelArgs []string
			if real {
				if os.Getenv("HERMESH_REAL_CLI") != "1" {
					t.Skip("set HERMESH_REAL_CLI=1")
				}
				for _, p := range acp.Providers("") {
					if p.Name() == "antigravity" {
						i := p.Discover(context.Background())
						if !i.Available || !i.LoggedIn {
							t.Skipf("Antigravity ACP not ready: %+v", i)
						}
						env = append(env, "HERMESH_ANTIGRAVITY_BIN="+i.Binary)
						for _, m := range i.Models {
							if strings.Contains(strings.ToLower(m.ID), "flash") {
								modelArgs = []string{"--model", m.ID}
								break
							}
						}
					}
				}
			} else {
				env, _ = antigravityEnv(t)
			}
			w := newOwnerMac(t, env, &localv1.GrantSpec{Agents: []string{"antigravity"}})
			initPrompt := "read README.md\nsleep 1500ms\nsay FIRST_STEP_COMPLETE"
			steerPrompt := "say STEERED_IN_PLACE"
			if real {
				initPrompt = "Run the shell command `sleep 4 && echo SHELL_NOT_KILLED`, then include FIRST_STEP_COMPLETE in your reply."
				steerPrompt = "Without stopping the running command, also include the exact token STEERED_IN_PLACE in your reply."
			}
			startArgs := append([]string{"--agent", "antigravity", "--mode", "full-access", "--prompt", initPrompt}, modelArgs...)
			s, r := w.startSession(time.Minute, startArgs...)
			if r.code != 0 || s.SessionID == "" {
				t.Fatalf("startSession: %+v", r)
			}
			eventually(t, 20*time.Second, "antigravity tool started", func() bool {
				ev := w.cli(10*time.Second, "session", "events", s.SessionID, "--limit", "50")
				return ev.code == 0 && (strings.Contains(ev.stdout, "tool") || strings.Contains(ev.stdout, "sleep") || strings.Contains(ev.stdout, "README"))
			})
			sr := w.cli(20*time.Second, "session", "steer", s.SessionID, steerPrompt)
			if sr.code != 0 || !strings.Contains(sr.stdout, "· running ·") || !strings.Contains(sr.stdout, "· 1 turn") {
				t.Fatalf("expected live mid-turn steer keeping 1 running turn, got code=%d out=%q err=%q", sr.code, sr.stdout, sr.stderr)
			}
			eventually(t, 90*time.Second, "steered antigravity turn completed", func() bool {
				st := w.cli(10*time.Second, "session", "get", s.SessionID, "-o", "json")
				return st.code == 0 && strings.Contains(st.stdout, `"status": "idle"`)
			})
			ev := w.cli(15*time.Second, "session", "events", s.SessionID, "--limit", "500")
			if strings.Contains(ev.stdout, "interrupted") {
				t.Fatalf("turn must NOT be interrupted during mid-turn steer:\n%s", ev.stdout)
			}
			if !strings.Contains(ev.stdout, "FIRST_STEP_COMPLETE") || !strings.Contains(ev.stdout, "STEERED_IN_PLACE") {
				t.Fatalf("expected both FIRST_STEP_COMPLETE and STEERED_IN_PLACE in completed turn events:\n%s", ev.stdout)
			}
			if real && !strings.Contains(ev.stdout, "SHELL_NOT_KILLED") {
				t.Fatalf("expected running shell command to finish unkilled (SHELL_NOT_KILLED):\n%s", ev.stdout)
			}
		})
	}
}

// TestAntigravityQuotaAccountSwitch reproduces switching accounts in `agy`
// after (and before) an Antigravity session hits `⚠ Individual quota reached…`,
// verifying that the live Hermesh session recycles the old `agy acp` subprocess
// and resumes seamlessly under the new account without restarting hermeshd.
func TestAntigravityQuotaAccountSwitch(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	gemini := t.TempDir()
	os.Mkdir(filepath.Join(gemini, "antigravity-cli"), 0o700)
	os.WriteFile(filepath.Join(gemini, "antigravity-cli", "settings.json"), []byte(`{"agentMode":"auto"}`), 0o600)

	agyDir := t.TempDir()
	src, err := os.ReadFile(filepath.Join(binaries(t), "fakeacp"+exe))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyDir, "agy"+exe), src, 0o755); err != nil {
		t.Fatal(err)
	}
	setAgy := func(name, val string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(agyDir, name), []byte(val), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	setAgy("fakeacp.mode", "acp")
	setAgy("fakeacp.version", "agy 1.5.20")
	setAgy("fakeacp.account", "acct-a")
	setAgy("fakeacp.exhausted_account", "")

	home := t.TempDir()
	env := []string{
		"HOME=" + home,
		"USERPROFILE=" + home,
		"GEMINI_HOME=" + gemini,
		"PATH=" + agyDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"SHELL=/bin/sh",
		"FAKE_ACP_STATE=" + t.TempDir(),
		"FAKE_ACP_RESUME=resume",
		"FAKE_ACP_REQUIRE_MODE=1",
	}
	w := newOwnerMac(t, env, &localv1.GrantSpec{Agents: []string{"antigravity"}})

	// 1. Start session under acct-a, then exhaust acct-a: streamed `⚠ Individual quota reached…`
	// must fail as `quota` and detach the warm `agy acp` subprocess.
	s1, r := w.startSession(time.Minute, "--agent", "antigravity", "--title", "Mac/iPhone Her 环境胶囊快捷切换", "--wait",
		"--prompt", "write capsule.txt v1\nsay capsule ready")
	if r.code != 0 || s1.Status != "idle" || s1.Ref == "" {
		t.Fatalf("initial turn: %+v", r)
	}

	setAgy("fakeacp.exhausted_account", "acct-a")
	failed, r := w.send(time.Minute, s1.SessionID, "say blocked")
	if r.code != 5 || failed.LastFailure == nil || failed.LastFailure.Kind != "quota" ||
		!strings.Contains(failed.LastFailure.Message, "Individual quota reached") {
		t.Fatalf("expected quota failure on exhausted account, got s=%+v r=%+v", failed, r)
	}

	// Switch `agy` account on disk to acct-b (without restarting hermeshd or waiting for IdleTTL):
	// continuing the exact same session spawns a new `agy acp` process and resumes native history.
	setAgy("fakeacp.account", "acct-b")
	resumed, r := w.send(time.Minute, s1.SessionID, "history")
	if r.code != 0 || resumed.LastFailure != nil || resumed.Ref != s1.Ref || resumed.Result != "history: 2 turns" {
		t.Fatalf("expected resumed session on acct-b, got s=%+v r=%+v", resumed, r)
	}

	// 2. While s1's warm `agy acp` process (acct-b) is still sitting idle in hermeshd,
	// acct-b runs out of quota AND the user has already switched `agy` to acct-c:
	// the very next message in s1 must transparently recycle the stale warm process and succeed.
	setAgy("fakeacp.exhausted_account", "acct-b")
	setAgy("fakeacp.account", "acct-c")
	resumed2, r := w.send(time.Minute, s1.SessionID, "history")
	if r.code != 0 || resumed2.LastFailure != nil || resumed2.Ref != s1.Ref || resumed2.Result != "history: 3 turns" {
		t.Fatalf("expected transparent warm-lease refresh to acct-c, got s=%+v r=%+v", resumed2, r)
	}
}

// TestAntigravitySubagentInTurnCompletionE2E reproduces Antigravity launching
// multiple subagents in two batches inside a single session/prompt turn without
// returning conversationId in ACP tool_call_update output, verifying that
// hermeshd binds and settles every subagent from .system_generated/{subagents,messages}
// so the session returns to IDLE with zero running background tasks.
func TestAntigravitySubagentInTurnCompletionE2E(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	env, _ := antigravityEnv(t)
	w := newOwnerMac(t, env, &localv1.GrantSpec{Agents: []string{"antigravity"}})

	prompt := strings.Join([]string{
		"agy-subagent-launch sub-1|Core Harness Researcher|research",
		"agy-subagent-launch sub-2|Eval Module Persistence Researcher|research",
		"agy-subagent-launch sub-3|Relay Transport Researcher|research",
		"agy-subagent-launch sub-4|Core Harness Researcher|research",
		"agy-subagent-reply sub-1|Core Harness Researcher|research|Core harness report ready",
		"agy-subagent-reply sub-2|Eval Module Persistence Researcher|research|Eval persistence report ready",
		"agy-subagent-reply sub-3|Relay Transport Researcher|research|Relay transport report ready",
		"agy-subagent-reply sub-4|Core Harness Researcher|research|Core harness second pass ready",
		"agy-subagent-launch sub-5|Eval Module Persistence Researcher|research",
		"agy-subagent-launch sub-6|UI Timeline Researcher|research",
		"agy-subagent-reply sub-5|Eval Module Persistence Researcher|research|Eval batch 2 report ready",
		"agy-subagent-reply sub-6|UI Timeline Researcher|research|UI timeline report ready",
		"say Synthesized all 6 research reports.",
	}, "\n")

	s, r := w.startSession(time.Minute, "--agent", "antigravity", "--wait", "--prompt", prompt)
	if r.code != 0 || s.Status != "idle" || !strings.Contains(s.Result, "Synthesized all 6 research reports.") {
		t.Fatalf("expected completed idle session after in-turn subagents, got s=%+v r=%+v", s, r)
	}

	projRes, err := w.app.sessions.GetSession(context.Background(), &sessionv1.GetSessionRequest{SessionId: s.SessionID})
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	proj := projRes.GetProjection()
	if got := proj.GetSession(); got.GetStatus() != sessionv1.SessionStatus_SESSION_STATUS_IDLE || got.GetActiveBackgroundCount() != 0 {
		t.Fatalf("expected IDLE with ActiveBackgroundCount=0, got status=%v activeBg=%d", got.GetStatus(), got.GetActiveBackgroundCount())
	}
	runs := proj.GetRuns()
	if len(runs) != 1 || runs[0].GetStatus() != sessionv1.RunStatus_RUN_STATUS_COMPLETED {
		t.Fatalf("expected 1 COMPLETED run, got %+v", runs)
	}
	bgs := proj.GetBackgroundTasks()
	if len(bgs) != 6 {
		t.Fatalf("expected 6 background tasks, got %d: %+v", len(bgs), bgs)
	}
	for _, bt := range bgs {
		if bt.GetStatus() != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED {
			t.Fatalf("expected COMPLETED background task, got %+v", bt)
		}
		if !strings.Contains(bt.GetOutputTail(), "report ready") && !strings.Contains(bt.GetOutputTail(), "pass ready") {
			t.Fatalf("expected subagent reply tail on settled task %s, got %q", bt.GetTaskId(), bt.GetOutputTail())
		}
	}

	// Follow-up prompt must start a brand-new run rather than steering into a stuck awaiting_background run.
	s2, r2 := w.send(time.Minute, s.SessionID, "history")
	if r2.code != 0 || s2.Status != "idle" || s2.Result != "history: 2 turns" {
		t.Fatalf("expected clean follow-up turn after subagent settlement, got s=%+v r=%+v", s2, r2)
	}
	projRes2, err := w.app.sessions.GetSession(context.Background(), &sessionv1.GetSessionRequest{SessionId: s.SessionID})
	if err != nil {
		t.Fatalf("GetSession after follow-up: %v", err)
	}
	if len(projRes2.GetProjection().GetRuns()) != 2 {
		t.Fatalf("expected 2 runs after follow-up message, got %d", len(projRes2.GetProjection().GetRuns()))
	}
}
