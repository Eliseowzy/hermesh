package acp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

// ask runs one turn of a started session and returns what the agent said.
func ask(t *testing.T, s runtime.Session, prompt string) string {
	t.Helper()
	if err := s.StartTurn(context.Background(), runtime.TurnInput{RunID: "r", Prompt: prompt}); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	timeout := time.After(8 * time.Second)
	for {
		select {
		case <-timeout:
			t.Fatalf("%q did not end; said %q", prompt, b.String())
		case ev, ok := <-s.Events():
			if !ok {
				t.Fatalf("%q: the agent went away", prompt)
			}
			if ev.Kind == runtime.EventAssistantDelta {
				b.WriteString(ev.Text)
			}
			if ev.Kind == runtime.EventTurnCompleted {
				return b.String()
			}
			if ev.Kind == runtime.EventTurnFailed {
				t.Fatalf("%q failed: %+v", prompt, ev)
			}
		}
	}
}

// A side chat is a copy of its session under rules of its own; a session made of it is a copy
// again, without them; neither is the session they come from.
func TestSideChatSession(t *testing.T) {
	home, state := t.TempDir(), t.TempDir()
	agy := installFakeBinary(t, t.TempDir(), agyExeName(), "acp", "agy 1.6.4")
	writeAntigravitySettings(t, home, "antigravity-cli", "\ufeff"+`{"modelProvider":"own","permissions":{"allow":["command(touch)"]}}`)
	for _, tc := range []struct{ flavor, bin, version, sideMode, ownMode string }{
		{"opencode", fakeBin, "2.6.7", "hermesh-side", "build"},
		{"antigravity", agy, "1.6.4", "default", "default"},
	} {
		t.Run(tc.flavor, func(t *testing.T) {
			argsLog := filepath.Join(t.TempDir(), "args")
			start := func(version string, edit func(*runtime.StartSpec)) (runtime.Session, error) {
				spec := runtime.StartSpec{Workdir: t.TempDir(), Instance: &sessionv1.ProviderInstanceConfig{
					InstanceId: tc.flavor, AcpFlavor: tc.flavor, BinaryPath: tc.bin,
					Env: map[string]string{
						"FAKE_ACP_STATE": state, "FAKE_ACP_FORK": "1", "FAKE_ACP_RESUME": "resume", "FAKE_ACP_ARGS_LOG": argsLog,
						"FAKE_ACP_AGENT_VERSION": version, "GEMINI_HOME": home,
					},
				}}
				edit(&spec)
				s, err := (&Driver{}).StartSession(context.Background(), spec)
				if err == nil {
					t.Cleanup(func() { s.Close() })
				}
				return s, err
			}
			must := func(s runtime.Session, err error) (runtime.Session, string) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
				return s, s.(*session).sessionID
			}
			main, mainID := must(start(tc.version, func(*runtime.StartSpec) {}))
			ask(t, main, "say one")
			side := func(s *runtime.StartSpec) { s.ReadOnly, s.ForkOnResume, s.ResumeCursor = true, true, mainID }
			chat, chatID := must(start(tc.version, side))
			if got := ask(t, chat, "history"); chatID == mainID || !strings.Contains(got, "history: 2 turns") {
				t.Errorf("the side chat %s of %s knows %q", chatID, mainID, got)
			}
			chat.(*session).SetModes(context.Background(), 0, sessionv1.InteractionMode_INTERACTION_MODE_PLAN)
			if got := ask(t, chat, "mode"); !strings.Contains(got, "mode: "+tc.sideMode) {
				t.Errorf("the side chat answers in %q", got)
			}
			own, ownID := must(start(tc.version, func(s *runtime.StartSpec) { s.ForkOnResume, s.ResumeCursor = true, chatID }))
			if got := ask(t, own, "mode"); ownID == chatID || !strings.Contains(got, "mode: "+tc.ownMode) {
				t.Errorf("a session made of it, %s of %s, is in %q", ownID, chatID, got)
			}
			if got := ask(t, main, "history"); !strings.Contains(got, "history: 2 turns") {
				t.Errorf("the session itself now has %q", got)
			}
			if _, err := start("1.0.0", side); err == nil || !strings.Contains(err.Error(), "or later; this is 1.0.0") {
				t.Errorf("one too old: %v", err)
			}
		})
	}
	var got struct {
		ModelProvider string
		Permissions   struct{ Allow, Deny []string }
	}
	b, _ := os.ReadFile(filepath.Join(home, "antigravity-cli", "hermesh-side", "settings.json"))
	if err := json.Unmarshal(b, &got); err != nil || got.ModelProvider != "own" || got.Permissions.Allow != nil ||
		!slices.Contains(got.Permissions.Deny, "command(*)") || !slices.Contains(got.Permissions.Deny, "write_file(*)") {
		t.Errorf("agy's settings for side chats: %v %s", err, b)
	}
}

func TestReadOnlyLaunch(t *testing.T) {
	cmd := launch{}
	if err := opencodeReadOnly(nil, &cmd, []string{`OPENCODE_CONFIG_CONTENT={"model":"a/b","agents":{"mine":{}}}`}); err != nil {
		t.Fatal(err)
	}
	want := `OPENCODE_CONFIG_CONTENT={"agents":{"hermesh-side":{"description":"Hermesh side chat: reads only","mode":"primary","permissions":[` +
		`{"action":"*","effect":"deny","resource":"*"},{"action":"read","effect":"allow","resource":"*"},` +
		`{"action":"glob","effect":"allow","resource":"*"},{"action":"grep","effect":"allow","resource":"*"}]},"mine":{}},"model":"a/b"}`
	if len(cmd.env) != 1 || cmd.env[0] != want {
		t.Errorf("OpenCode's env: %q", cmd.env)
	}

	p, env := &Provider{Agent: Agent{Name: "antigravity"}}, []string{"GEMINI_HOME=" + t.TempDir()}
	cmd = launch{bin: "agy", args: []string{"acp", "--dangerously-skip-permissions"}, mode: antigravityCLI}
	if err := antigravityReadOnly(p, &cmd, env); err != nil || !slices.Equal(cmd.args, []string{"acp", "--cli_dir_name", "hermesh-side"}) {
		t.Errorf("agy's arguments: %v %q", err, cmd.args)
	}
	if err := antigravityReadOnly(p, &launch{mode: antigravityStandalone}, env); err == nil {
		t.Error("the standalone server was started read-only")
	}
	if (&Driver{}).Capabilities("gemini").SideChat || !(&Driver{}).Capabilities("opencode").SideChat {
		t.Error("side chats are for the agents known to keep to reading")
	}
	if _, err := (&Driver{}).StartSession(context.Background(), runtime.StartSpec{ReadOnly: true, Instance: &sessionv1.ProviderInstanceConfig{AcpFlavor: "gemini", BinaryPath: fakeBin}}); err == nil {
		t.Error("an agent not known to was started read-only")
	}
}
