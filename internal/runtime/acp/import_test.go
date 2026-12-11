package acp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

// Qoder and Qoder CN keep their transcripts each in their own data folder (or the one the
// instance starts them with).
func TestQoderTranscripts(t *testing.T) {
	home := t.TempDir()
	keep := func(dir, id, prompt string) {
		p := filepath.Join(dir, "projects", "-repo")
		os.MkdirAll(p, 0o755)
		line := `{"type":"user","uuid":"u1","parentUuid":null,"timestamp":"2026-12-02T08:33:25Z","cwd":"/repo","message":{"role":"user","content":[{"type":"text","text":"` + prompt + `"}]}}` + "\n" +
			`{"type":"assistant","uuid":"a1","parentUuid":"u1","timestamp":"2026-12-02T08:33:30Z","cwd":"/repo","message":{"role":"assistant","model":"auto","content":[{"type":"text","text":"On it."}]}}` + "\n"
		os.WriteFile(filepath.Join(p, id+".jsonl"), []byte(line), 0o644)
	}
	keep(filepath.Join(home, ".qoder"), "q_intl", "Hi, Qoder!")
	keep(filepath.Join(home, ".qoder-cn"), "q_cn", "你好")
	other := t.TempDir()
	keep(other, "q_elsewhere", "From another folder")

	d := NewDriver("")
	ctx := context.Background()
	inst := func(flavor string, args ...string) *sessionv1.ProviderInstanceConfig {
		return &sessionv1.ProviderInstanceConfig{InstanceId: flavor, Driver: "acp", AcpFlavor: flavor, LaunchArgs: args, Env: map[string]string{"HOME": home}}
	}
	for flavor, want := range map[string]string{"qoder": "q_intl", "qoder-cn": "q_cn"} {
		list, _, err := d.ListNativeSessions(ctx, inst(flavor), runtime.NativeListOptions{})
		if err != nil || len(list) != 1 || list[0].ID != want || list[0].Cwd != "/repo" || list[0].Model != "auto" {
			t.Fatalf("%s listed %+v %v", flavor, list, err)
		}
		conv, err := d.ReadNativeSession(ctx, inst(flavor), want, 100)
		if err != nil || len(conv.Turns) != 1 || conv.Turns[0].Replies[0] != "On it." {
			t.Fatalf("%s read %+v %v", flavor, conv, err)
		}
	}
	if list, _, err := d.ListNativeSessions(ctx, inst("qoder", "--acp", "--config-dir", other), runtime.NativeListOptions{}); err != nil || len(list) != 1 || list[0].ID != "q_elsewhere" {
		t.Fatalf("--config-dir: %+v %v", list, err)
	}
}

// protocolAgent is the fake ACP agent listing its sessions with their folders and replaying one,
// as Antigravity does: two a page, signed in only.
func protocolAgent(t *testing.T, signedIn bool) (*Driver, *sessionv1.ProviderInstanceConfig) {
	t.Helper()
	state := t.TempDir()
	now := time.Now().UTC()
	for id, h := range map[string]map[string]any{
		"s_login":  {"turns": []string{"The login page is blank.", "Add a test."}, "cwd": "/repo", "title": "Fix login", "updatedAt": now.Add(-time.Hour).Format(time.RFC3339Nano)},
		"s_table":  {"turns": []string{"The table is slow."}, "cwd": "/Users/me/Application%20Support/web", "updatedAt": now.Add(-2 * time.Hour).Format(time.RFC3339Nano)},
		"s_nodir":  {"turns": []string{"Where?"}, "cwd": "", "updatedAt": now.Add(-3 * time.Hour).Format(time.RFC3339Nano)},
		"s_old":    {"turns": []string{"Long ago."}, "cwd": "/repo", "updatedAt": now.AddDate(0, -2, 0).Format(time.RFC3339Nano)},
		"s_nodate": {"turns": []string{"Sometime."}, "cwd": "/tmp", "updatedAt": "0001-01-01T00:00:00Z"},
	} {
		b, _ := json.Marshal(h)
		os.WriteFile(filepath.Join(state, id+".json"), b, 0o600)
	}
	env := map[string]string{
		"FAKE_ACP_STATE": state, "FAKE_ACP_LIST": "1", "FAKE_ACP_RESUME": "load", "FAKE_ACP_MODELS": "fake-pro,fake-flash",
		"FAKE_ACP_AUTH": "login", "FAKE_ACP_OFFERED_AUTH": "login", "FAKE_ACP_PREAUTH_ENV": "FAKE_SIGNED_IN",
	}
	if signedIn {
		env["FAKE_SIGNED_IN"] = "1"
	}
	return NewDriver(os.Getenv("PATH")), &sessionv1.ProviderInstanceConfig{InstanceId: "gemini", Driver: "acp", AcpFlavor: "gemini", BinaryPath: fakeBin, Env: env, Enabled: true}
}

func TestProtocolSessionImport(t *testing.T) {
	d, cfg := protocolAgent(t, true)
	ctx := context.Background()
	all, capped, err := d.ListNativeSessions(ctx, cfg, runtime.NativeListOptions{})
	if err != nil || capped {
		t.Fatal(err, capped)
	}
	var ids []string
	for _, s := range all {
		ids = append(ids, s.ID)
	}
	// Without a folder, not offered; without a time, last.
	if strings.Join(ids, " ") != "s_login s_table s_old s_nodate" || all[0].Title != "Fix login" || all[0].Cwd != "/repo" ||
		all[1].Cwd != "/Users/me/Application Support/web" || !all[3].UpdatedAt.IsZero() || !all[0].CreatedAt.Equal(all[0].UpdatedAt) {
		t.Fatalf("listed %+v", all)
	}
	if recent, _, _ := d.ListNativeSessions(ctx, cfg, runtime.NativeListOptions{Since: time.Now().AddDate(0, 0, -30)}); len(recent) != 2 {
		t.Fatalf("in 30 days: %+v", recent)
	}
	if two, capped, _ := d.ListNativeSessions(ctx, cfg, runtime.NativeListOptions{Max: 2}); len(two) != 2 || !capped {
		t.Fatalf("at most two: %+v %v", two, capped)
	}

	// Listed already: read without listing again (a list takes Antigravity seconds).
	calls := filepath.Join(t.TempDir(), "calls")
	cfg.Env["FAKE_ACP_LOG"] = calls
	conv, err := d.ReadNativeSession(ctx, cfg, "s_login", 100)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(calls); !strings.Contains(string(b), "session/load") || strings.Contains(string(b), "session/list") {
		t.Fatalf("calls for a listed session:\n%s", b)
	}
	var turns []string
	for _, tu := range conv.Turns {
		turns = append(turns, tu.Prompt+" -> "+strings.Join(tu.Replies, "+"))
	}
	if strings.Join(turns, " | ") != "The login page is blank. -> replayed The login page is blank. | Add a test. -> replayed Add a test." ||
		conv.Title != "Fix login" || conv.Cwd != "/repo" || conv.Earlier || conv.Model != "fake-flash" {
		t.Fatalf("read %q %+v", turns, conv.NativeSession)
	}
	if last, _ := d.ReadNativeSession(ctx, cfg, "s_login", 1); len(last.Turns) != 1 || !last.Earlier || last.Turns[0].Prompt != "Add a test." {
		t.Fatalf("latest turn: %+v", last.Turns)
	}
	// A model the agent answers with but does not list is not kept: the default goes on.
	cfg.Env["FAKE_ACP_LOAD_MODEL"] = "fake-retired"
	if odd, _ := d.ReadNativeSession(ctx, cfg, "s_login", 100); odd == nil || odd.Model != "" {
		t.Fatalf("an unlisted model kept: %+v", odd)
	}
	if _, err := d.ReadNativeSession(ctx, cfg, "s_none", 100); err == nil {
		t.Fatal("read a session the agent does not have")
	}
}

// Signed out, the agent refuses to list; one that does not list its sessions is not asked.
func TestProtocolSessionImportRefused(t *testing.T) {
	d, cfg := protocolAgent(t, false)
	if _, _, err := d.ListNativeSessions(context.Background(), cfg, runtime.NativeListOptions{}); err == nil || !strings.Contains(err.Error(), "Authentication required") {
		t.Fatalf("signed out: %v", err)
	}
	d, cfg = protocolAgent(t, true)
	delete(cfg.Env, "FAKE_ACP_LIST")
	if _, _, err := d.ListNativeSessions(context.Background(), cfg, runtime.NativeListOptions{}); err != errNoImport {
		t.Fatalf("no session/list: %v", err)
	}
}

func TestMiniMaxConfigOptionsSessionImport(t *testing.T) {
	state := t.TempDir()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	b, _ := json.Marshal(map[string]any{
		"turns":     []string{"Refactor ACP session loader."},
		"cwd":       "/repo",
		"title":     "MiniMax ACP import",
		"updatedAt": now,
	})
	if err := os.WriteFile(filepath.Join(state, "mm_1.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	cfgFile := filepath.Join(t.TempDir(), "mcode-options.json")
	writeOpts := func(curModel, curEffort string) {
		raw := `[
			{"type":"select","id":"permissionMode","category":"_permission","currentValue":"default","options":[{"value":"default","name":"Default"}]},
			{"type":"select","id":"model","category":"model","currentValue":` + `"` + curModel + `"` + `,"options":[
				{"value":"m:minimax:MiniMax-M3.1-Flash:v:thinking","name":"MiniMax-M3.1-Flash · thinking"},
				{"value":"m:custom_provider%3Amy-prov:gpt-4o:u","name":"GPT-4o"}
			]},
			{"type":"select","id":"thinkingEffort","category":"thought_level","currentValue":` + `"` + curEffort + `"` + `,"options":[
				{"value":"low","name":"Low"},
				{"value":"high","name":"High"}
			]}
		]`
		if err := os.WriteFile(cfgFile, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeOpts("m:minimax:MiniMax-M3.1-Flash:v:thinking", "high")

	d := NewDriver(os.Getenv("PATH"))
	cfg := &sessionv1.ProviderInstanceConfig{
		InstanceId: "minimax", Driver: "acp", AcpFlavor: "minimax", BinaryPath: fakeBin, Enabled: true,
		Env: map[string]string{
			"FAKE_ACP_STATE":       state,
			"FAKE_ACP_LIST":        "1",
			"FAKE_ACP_RESUME":      "load",
			"FAKE_ACP_CONFIG":      "1",
			"FAKE_ACP_CONFIG_FILE": cfgFile,
		},
	}
	ctx := context.Background()
	list, _, err := d.ListNativeSessions(ctx, cfg, runtime.NativeListOptions{})
	if err != nil || len(list) != 1 || list[0].ID != "mm_1" {
		t.Fatalf("MiniMax list = %+v, err = %v", list, err)
	}
	conv, err := d.ReadNativeSession(ctx, cfg, "mm_1", 100)
	if err != nil {
		t.Fatal(err)
	}
	if conv.Model != "m:minimax:MiniMax-M3.1-Flash:v:thinking" || conv.Effort != "high" || len(conv.Turns) != 1 {
		t.Fatalf("MiniMax read = %+v (turns=%+v)", conv.NativeSession, conv.Turns)
	}

	// Unlisted model or effort falls back cleanly instead of carrying an invalid value.
	writeOpts("m:minimax:retired:u", "high")
	if odd, err := d.ReadNativeSession(ctx, cfg, "mm_1", 100); err != nil || odd.Model != "" || odd.Effort != "" {
		t.Fatalf("unlisted configOptions model kept: %+v %v", odd, err)
	}
}

func TestQwenPawSessionImportSkipped(t *testing.T) {
	calls := filepath.Join(t.TempDir(), "calls")
	d := NewDriver(os.Getenv("PATH"))
	cfg := &sessionv1.ProviderInstanceConfig{
		InstanceId: "qwenpaw",
		Driver:     "acp",
		AcpFlavor:  "qwenpaw",
		BinaryPath: fakeBin,
		Enabled:    true,
		Env: map[string]string{
			"FAKE_ACP_STATE":  t.TempDir(),
			"FAKE_ACP_LIST":   "1",
			"FAKE_ACP_RESUME": "load",
			"FAKE_ACP_LOG":    calls,
		},
	}
	if _, _, err := d.ListNativeSessions(context.Background(), cfg, runtime.NativeListOptions{}); err != errNoImport {
		t.Fatalf("QwenPaw ListNativeSessions err = %v, want errNoImport", err)
	}
	if _, err := d.ReadNativeSession(context.Background(), cfg, "qp_1", 10); err != errNoImport {
		t.Fatalf("QwenPaw ReadNativeSession err = %v, want errNoImport", err)
	}
	if b, _ := os.ReadFile(calls); len(b) != 0 {
		t.Fatalf("expected QwenPaw import skip without spawning subprocess, got log:\n%s", b)
	}
}
