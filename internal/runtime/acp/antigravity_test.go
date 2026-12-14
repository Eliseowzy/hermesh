package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

var fakeBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "hermesh-fakeacp-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	name := "fakeacp"
	if goruntime.GOOS == "windows" {
		name = "fakeacp.exe"
	}
	fakeBin = filepath.Join(dir, name)
	if out, err := exec.Command("go", "build", "-o", fakeBin, "./fakeacp").CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build fakeacp: %v\n%s\n", err, out)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	_ = runtime.ProbeEnv("")
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func isolateAntigravityEnv(t *testing.T) (home, gemini, localAppData string) {
	t.Helper()
	prev := systemBinDirs
	systemBinDirs = nil
	t.Cleanup(func() { systemBinDirs = prev })
	home = t.TempDir()
	gemini = t.TempDir()
	localAppData = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GEMINI_HOME", gemini)
	t.Setenv("LOCALAPPDATA", localAppData)
	return home, gemini, localAppData
}

func agyExeName() string {
	if goruntime.GOOS == "windows" {
		return "agy.exe"
	}
	return "agy"
}

func standaloneExeName() string {
	if goruntime.GOOS == "windows" {
		return "agy_acp_server.exe"
	}
	return "agy_acp_server.par"
}

func installFakeBinary(t *testing.T, dir, name, mode, version string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(fakeBin)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, name)
	if err := os.WriteFile(dst, src, 0o755); err != nil {
		t.Fatal(err)
	}
	if mode != "" {
		if err := os.WriteFile(filepath.Join(dir, "fakeacp.mode"), []byte(mode), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if version != "" {
		if err := os.WriteFile(filepath.Join(dir, "fakeacp.version"), []byte(version), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

func writeAntigravitySettings(t *testing.T, gemini, subDir, body string) {
	t.Helper()
	dir := filepath.Join(gemini, subDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readArgsLog(t *testing.T, path string) [][]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var args []string
		if err := json.Unmarshal([]byte(line), &args); err != nil {
			t.Fatalf("parse args log %q: %v", line, err)
		}
		out = append(out, args)
	}
	return out
}

func setFakeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if content == "" {
		os.Remove(path)
		return
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAntigravityDiscovery(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows"} {
		a := antigravityAgent(goos)
		wantFallback := "agy_acp_server.par"
		if goos == "windows" {
			wantFallback = "agy_acp_server.exe"
		}
		if a.Command != "agy" || !slices.Equal(a.Args, []string{"acp"}) || !slices.Equal(a.DesktopApps, []string{"Antigravity.app"}) || len(a.Auth) != 0 {
			t.Fatalf("%s primary: %+v", goos, a)
		}
		if a.fallback == nil || a.fallback.command != wantFallback || !slices.Equal(a.fallback.paths, []string{".local/share/antigravity-acp/" + wantFallback}) || (goos == "linux") != slices.Equal(a.fallback.args, []string{"--uid="}) {
			t.Fatalf("%s fallback: %+v", goos, a.fallback)
		}
	}
	dir := t.TempDir()
	t.Setenv("GEMINI_HOME", dir)
	p := &Provider{Agent: antigravityAgent("darwin"), Binary: fakeBin}
	if i := p.Discover(context.Background()); !i.Available || i.LoggedIn {
		t.Fatalf("installed without authentication: %+v", i)
	}
	for _, c := range []struct {
		config string
		ready  bool
	}{
		{`{}`, false}, {`invalid`, false}, {`{"auth":{"type":""}}`, false},
		{`{"auth":{"type":"oauth-personal"}}`, true}, {`{"auth":{"type":"oauth-business"}}`, true},
		{"\xef\xbb\xbf" + `{"auth":{"type":"oauth-personal"}}`, true},
	} {
		writeAntigravitySettings(t, dir, antigravityACPDir, c.config)
		if i := p.Discover(context.Background()); !i.Available || i.LoggedIn != c.ready {
			t.Fatalf("%q: %+v", c.config, i)
		}
	}
}

func TestAntigravityAgyCLIDiscoveryAndLaunch(t *testing.T) {
	home, gemini, localAppData := isolateAntigravityEnv(t)

	binDir := t.TempDir()
	agyBin := installFakeBinary(t, binDir, agyExeName(), "acp", "agy 1.5.9")
	setFakeFile(t, binDir, "fakeacp.config", "1")
	setFakeFile(t, binDir, "fakeacp.close", "1")
	setFakeFile(t, binDir, "fakeacp.models", "gemini-4-neon,gemini-3.8-flash")
	argsLog := filepath.Join(t.TempDir(), "args.log")
	t.Setenv("FAKE_ACP_ARGS_LOG", argsLog)
	t.Setenv("FAKE_ACP_STATE", t.TempDir())

	p := &Provider{Agent: antigravityAgent("linux"), PathEnv: binDir}
	i := p.Discover(context.Background())
	if !i.Available || i.Binary != agyBin || i.Version != "1.5.9" || !i.LoggedIn || i.ModelsState != runtime.ModelsKnown || len(i.Models) != 2 {
		t.Fatalf("agy signed in without settings.json: %+v", i)
	}

	for _, cfg := range []string{`{"agentMode":"auto"}`, `{"modelProvider":"gemini"}`} {
		writeAntigravitySettings(t, gemini, "antigravity-cli", cfg)
		pCfg := &Provider{Agent: antigravityAgent("linux"), PathEnv: binDir}
		got := pCfg.Discover(context.Background())
		if !got.Available || !got.LoggedIn || got.ModelsState != runtime.ModelsKnown {
			t.Fatalf("agy with official CLI settings %s: %+v", cfg, got)
		}
	}

	setFakeFile(t, binDir, "fakeacp.auth", "oauth-personal")
	pUnauth := &Provider{Agent: antigravityAgent("linux"), PathEnv: binDir}
	i = pUnauth.Discover(context.Background())
	if !i.Available || i.Binary != agyBin || i.Version != "1.5.9" || i.LoggedIn || i.ModelsState != runtime.ModelsAuthRequired {
		t.Fatalf("agy with -32000 auth required: %+v", i)
	}

	setFakeFile(t, binDir, "fakeacp.auth", "")
	setFakeFile(t, binDir, "fakeacp.new_error", "-32603")
	pErr := &Provider{Agent: antigravityAgent("linux"), PathEnv: binDir}
	i = pErr.Discover(context.Background())
	if !i.Available || i.Binary != agyBin || !i.LoggedIn || i.ModelsState != runtime.ModelsError {
		t.Fatalf("agy with non-auth probe failure must distinguish error from auth_required: %+v", i)
	}
	setFakeFile(t, binDir, "fakeacp.new_error", "")

	os.Remove(argsLog)
	evs, err := runRuntimeTurn(t, p, runtime.StartSpec{
		Workdir: t.TempDir(),
		Gate: func(context.Context, runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
			return runtime.ToolGateResult{Allowed: true}, nil
		},
	}, "say hello from agy")
	if err != nil {
		t.Fatal(err)
	}
	var gotMsg string
	for _, ev := range evs {
		if ev.Kind == runtime.EventAssistantMessage {
			gotMsg = ev.Text
		}
	}
	if gotMsg != "hello from agy" {
		t.Fatalf("agy session msg=%q evs=%+v", gotMsg, evs)
	}
	logged := readArgsLog(t, argsLog)
	if !slices.ContainsFunc(logged, func(a []string) bool { return slices.Equal(a, []string{"acp"}) }) {
		t.Fatalf("expected [acp] invocation in %v", logged)
	}

	setFakeFile(t, binDir, "fakeacp.auth", "oauth-personal")
	var out bytes.Buffer
	if err := p.Login(context.Background(), "oauth-personal", &out); err != nil {
		t.Fatalf("agy login: %v", err)
	}
	setFakeFile(t, binDir, "fakeacp.auth", "")

	localBin := installFakeBinary(t, filepath.Join(home, ".local", "bin"), agyExeName(), "acp", "1.5.9")
	pLocal := &Provider{Agent: antigravityAgent(goruntime.GOOS), PathEnv: t.TempDir()}
	if got := pLocal.Discover(context.Background()); !got.Available || got.Binary != localBin || !got.LoggedIn {
		t.Fatalf("~/.local/bin discovery: %+v", got)
	}
	os.Remove(localBin)

	winBin := installFakeBinary(t, filepath.Join(localAppData, "agy", "bin"), "agy.exe", "acp", "1.5.9")
	pWin := &Provider{Agent: antigravityAgent(goruntime.GOOS), PathEnv: t.TempDir()}
	if got := pWin.Discover(context.Background()); !got.Available || got.Binary != winBin || !got.LoggedIn {
		t.Fatalf("LOCALAPPDATA agy discovery: %+v", got)
	}
}

func TestAntigravityStandaloneFallback(t *testing.T) {
	home, gemini, _ := isolateAntigravityEnv(t)
	standalone := installFakeBinary(t, filepath.Join(home, ".local", "share", "antigravity-acp"), standaloneExeName(), "", "1.4.5")
	argsLog := filepath.Join(t.TempDir(), "args.log")
	t.Setenv("FAKE_ACP_ARGS_LOG", argsLog)
	t.Setenv("FAKE_ACP_STATE", t.TempDir())

	writeAntigravitySettings(t, gemini, "antigravity-cli", `{"auth":{"type":"oauth-personal"}}`)
	p := &Provider{Agent: antigravityAgent(goruntime.GOOS), PathEnv: t.TempDir()}
	i := p.Discover(context.Background())
	if !i.Available || i.Binary != standalone || i.Version != "1.4.5" || i.LoggedIn || i.ModelsState != runtime.ModelsAuthRequired {
		t.Fatalf("standalone without antigravity-acp settings: %+v", i)
	}

	writeAntigravitySettings(t, gemini, antigravityACPDir, `{"auth":{"type":"oauth-personal"}}`)
	i = p.Discover(context.Background())
	if !i.Available || i.Binary != standalone || i.Version != "1.4.5" || !i.LoggedIn {
		t.Fatalf("standalone with antigravity-acp settings: %+v", i)
	}

	for _, tc := range []struct {
		goos string
		want []string
	}{
		{"darwin", []string{}},
		{"linux", []string{"--uid="}},
	} {
		os.Remove(argsLog)
		a := antigravityAgent(tc.goos)
		a.fallback.command = standaloneExeName()
		a.fallback.paths = []string{".local/share/antigravity-acp/" + standaloneExeName()}
		lp := &Provider{Agent: a, PathEnv: t.TempDir()}
		if _, err := runRuntimeTurn(t, lp, runtime.StartSpec{Workdir: t.TempDir()}, "say ok"); err != nil {
			t.Fatalf("%s start: %v", tc.goos, err)
		}
		logged := readArgsLog(t, argsLog)
		if len(logged) == 0 || !slices.Equal(logged[len(logged)-1], tc.want) {
			t.Fatalf("%s standalone args = %v, want %v", tc.goos, logged, tc.want)
		}
	}
}

func TestAntigravityPrecedenceAndIncompatibleAgy(t *testing.T) {
	t.Run("prefers_ready_agy_over_standalone_without_settings_json", func(t *testing.T) {
		home, gemini, _ := isolateAntigravityEnv(t)
		agyDir := t.TempDir()
		agyBin := installFakeBinary(t, agyDir, agyExeName(), "acp", "1.5.9")
		installFakeBinary(t, filepath.Join(home, ".local", "share", "antigravity-acp"), standaloneExeName(), "", "1.4.5")
		writeAntigravitySettings(t, gemini, antigravityACPDir, `{"auth":{"type":"oauth-personal"}}`)

		p := &Provider{Agent: antigravityAgent(goruntime.GOOS), PathEnv: agyDir}
		i := p.Discover(context.Background())
		if !i.Available || i.Binary != agyBin || i.Version != "1.5.9" || !i.LoggedIn {
			t.Fatalf("expected authenticated agy to win: %+v", i)
		}
	})

	t.Run("upgrade_unauthenticated_agy_preserves_working_standalone", func(t *testing.T) {
		home, gemini, _ := isolateAntigravityEnv(t)
		agyDir := t.TempDir()
		agyBin := installFakeBinary(t, agyDir, agyExeName(), "acp", "1.5.9")
		setFakeFile(t, agyDir, "fakeacp.auth", "oauth-personal")
		standaloneDir := filepath.Join(home, ".local", "share", "antigravity-acp")
		standalone := installFakeBinary(t, standaloneDir, standaloneExeName(), "", "1.4.5")
		setFakeFile(t, standaloneDir, "fakeacp.config", "1")
		setFakeFile(t, standaloneDir, "fakeacp.models", "gemini-3.8-flash")
		writeAntigravitySettings(t, gemini, antigravityACPDir, `{"auth":{"type":"oauth-personal"}}`)
		t.Setenv("FAKE_ACP_STATE", t.TempDir())

		p := &Provider{Agent: antigravityAgent(goruntime.GOOS), PathEnv: agyDir}
		i := p.Discover(context.Background())
		if !i.Available || i.Binary != standalone || i.Version != "1.4.5" || !i.LoggedIn || i.ModelsState != runtime.ModelsKnown {
			t.Fatalf("expected working standalone to be preserved: %+v", i)
		}

		evs, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir()}, "say still working")
		if err != nil {
			t.Fatalf("start after discover: %v", err)
		}
		var gotMsg string
		for _, ev := range evs {
			if ev.Kind == runtime.EventAssistantMessage {
				gotMsg = ev.Text
			}
		}
		if gotMsg != "still working" {
			t.Fatalf("session after discover: got=%q evs=%+v", gotMsg, evs)
		}

		cold := &Provider{Agent: antigravityAgent(goruntime.GOOS), PathEnv: agyDir}
		if _, err := runRuntimeTurn(t, cold, runtime.StartSpec{Workdir: t.TempDir()}, "say cold start ok"); err != nil {
			t.Fatalf("cold start: %v", err)
		}

		setFakeFile(t, agyDir, "fakeacp.auth", "")
		setFakeFile(t, agyDir, "fakeacp.config", "1")
		setFakeFile(t, agyDir, "fakeacp.models", "gemini-4-neon")
		i = p.Discover(context.Background())
		if !i.Available || i.Binary != agyBin || i.Version != "1.5.9" || !i.LoggedIn || i.ModelsState != runtime.ModelsKnown {
			t.Fatalf("expected switch to signed-in agy: %+v", i)
		}
	})

	for _, tc := range []struct {
		name, file, val string
	}{
		{"probe_error", "fakeacp.new_error", "-32603"},
		{"broken_version", "fakeacp.version_fail", "1"},
	} {
		t.Run("upgrade_"+tc.name+"_agy_preserves_working_standalone", func(t *testing.T) {
			home, gemini, _ := isolateAntigravityEnv(t)
			agyDir := t.TempDir()
			installFakeBinary(t, agyDir, agyExeName(), "acp", "1.5.9")
			setFakeFile(t, agyDir, tc.file, tc.val)
			standalone := installFakeBinary(t, filepath.Join(home, ".local", "share", "antigravity-acp"), standaloneExeName(), "", "1.4.5")
			writeAntigravitySettings(t, gemini, antigravityACPDir, `{"auth":{"type":"oauth-personal"}}`)

			p := &Provider{Agent: antigravityAgent(goruntime.GOOS), PathEnv: agyDir}
			i := p.Discover(context.Background())
			if !i.Available || i.Binary != standalone || i.Version != "1.4.5" || !i.LoggedIn {
				t.Fatalf("expected working standalone when agy has %s: %+v", tc.name, i)
			}
		})
	}

	t.Run("upgrade_unauthenticated_agy_preserves_configured_standalone_on_probe_error", func(t *testing.T) {
		home, gemini, _ := isolateAntigravityEnv(t)
		agyDir := t.TempDir()
		installFakeBinary(t, agyDir, agyExeName(), "acp", "1.5.9")
		setFakeFile(t, agyDir, "fakeacp.auth", "oauth-personal")
		standaloneDir := filepath.Join(home, ".local", "share", "antigravity-acp")
		standalone := installFakeBinary(t, standaloneDir, standaloneExeName(), "", "1.4.5")
		setFakeFile(t, standaloneDir, "fakeacp.new_error", "-32603")
		writeAntigravitySettings(t, gemini, antigravityACPDir, `{"auth":{"type":"oauth-personal"}}`)

		p := &Provider{Agent: antigravityAgent(goruntime.GOOS), PathEnv: agyDir}
		i := p.Discover(context.Background())
		if !i.Available || i.Binary != standalone || !i.LoggedIn || i.ModelsState != runtime.ModelsError {
			t.Fatalf("expected configured standalone with models_state=error, not agy auth_required: %+v", i)
		}
	})

	t.Run("both_unauthenticated_prefers_agy_and_login_uses_agy", func(t *testing.T) {
		home, _, _ := isolateAntigravityEnv(t)
		agyDir := t.TempDir()
		agyBin := installFakeBinary(t, agyDir, agyExeName(), "acp", "1.5.9")
		setFakeFile(t, agyDir, "fakeacp.auth", "oauth-personal")
		installFakeBinary(t, filepath.Join(home, ".local", "share", "antigravity-acp"), standaloneExeName(), "", "1.4.5")
		argsLog := filepath.Join(t.TempDir(), "args.log")
		t.Setenv("FAKE_ACP_ARGS_LOG", argsLog)

		p := &Provider{Agent: antigravityAgent(goruntime.GOOS), PathEnv: agyDir}
		i := p.Discover(context.Background())
		if !i.Available || i.Binary != agyBin || i.LoggedIn || i.ModelsState != runtime.ModelsAuthRequired {
			t.Fatalf("expected agy auth_required when neither is signed in: %+v", i)
		}
		os.Remove(argsLog)
		var out bytes.Buffer
		if err := p.Login(context.Background(), "oauth-personal", &out); err != nil {
			t.Fatalf("login: %v", err)
		}
		if logged := readArgsLog(t, argsLog); !slices.ContainsFunc(logged, func(a []string) bool { return slices.Equal(a, []string{"acp"}) }) {
			t.Fatalf("expected login to invoke agy acp, got %v", logged)
		}
	})

	for _, mode := range []string{"legacy-error", "ide-launcher"} {
		t.Run("incompatible_agy_"+mode+"_falls_back_to_standalone", func(t *testing.T) {
			home, gemini, _ := isolateAntigravityEnv(t)
			badDir := t.TempDir()
			installFakeBinary(t, badDir, agyExeName(), mode, "1.3.0")
			standalone := installFakeBinary(t, filepath.Join(home, ".local", "share", "antigravity-acp"), standaloneExeName(), "", "1.4.5")
			writeAntigravitySettings(t, gemini, antigravityACPDir, `{"auth":{"type":"oauth-personal"}}`)

			p := &Provider{Agent: antigravityAgent(goruntime.GOOS), PathEnv: badDir}
			i := p.Discover(context.Background())
			if !i.Available || i.Binary != standalone || i.Version != "1.4.5" || !i.LoggedIn {
				t.Fatalf("expected fallback to standalone: %+v", i)
			}
		})
	}

	t.Run("skips_incompatible_agy_for_later_valid_agy_on_path", func(t *testing.T) {
		_, _, _ = isolateAntigravityEnv(t)
		badDir := t.TempDir()
		goodDir := t.TempDir()
		installFakeBinary(t, badDir, agyExeName(), "ide-launcher", "1.0.0")
		goodBin := installFakeBinary(t, goodDir, agyExeName(), "acp", "1.5.9")

		p := &Provider{Agent: antigravityAgent(goruntime.GOOS), PathEnv: badDir + string(os.PathListSeparator) + goodDir}
		i := p.Discover(context.Background())
		if !i.Available || i.Binary != goodBin || i.Version != "1.5.9" || !i.LoggedIn {
			t.Fatalf("expected later valid agy on PATH: %+v", i)
		}
	})

	t.Run("incompatible_agy_without_fallback_reports_not_found", func(t *testing.T) {
		_, _, _ = isolateAntigravityEnv(t)
		badDir := t.TempDir()
		installFakeBinary(t, badDir, agyExeName(), "legacy-error", "1.3.0")

		a := antigravityAgent(goruntime.GOOS)
		a.DesktopApps = nil
		p := &Provider{Agent: a, PathEnv: badDir}
		i := p.Discover(context.Background())
		if i.Available || i.Problem != runtime.ProblemNotFound || !strings.Contains(i.Detail, "agy") || !strings.Contains(i.Detail, standaloneExeName()) {
			t.Fatalf("expected not found detail mentioning both entry points: %+v", i)
		}
		var out bytes.Buffer
		if err := p.Login(context.Background(), "oauth-personal", &out); err == nil || !strings.Contains(err.Error(), "agy") || !strings.Contains(err.Error(), standaloneExeName()) {
			t.Fatalf("expected login not-found error mentioning both entry points: %v", err)
		}
	})
}

func TestAntigravityAgyCapabilityProbeTimeout(t *testing.T) {
	_, _, _ = isolateAntigravityEnv(t)
	dir := t.TempDir()
	bin := installFakeBinary(t, dir, agyExeName(), "help-hangs", "1.5.9")
	a := antigravityAgent(goruntime.GOOS)
	a.DesktopApps = nil
	p := &Provider{Agent: a, PathEnv: dir}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	got := p.Discover(ctx)
	if got.Available || got.Problem != runtime.ProblemTimedOut || got.Binary != bin || !strings.Contains(got.Detail, "agy acp --help") {
		t.Fatalf("expected an inconclusive agy capability probe: %+v", got)
	}

	setFakeFile(t, dir, "fakeacp.mode", "acp")
	got = p.Discover(context.Background())
	if !got.Available || got.Binary != bin || got.Version != "1.5.9" {
		t.Fatalf("expected agy to recover without replacing the executable: %+v", got)
	}
}

func TestAntigravityBinaryOverride(t *testing.T) {
	for _, tc := range []struct {
		bin  string
		want bool
	}{
		{"agy", true},
		{"/usr/local/bin/agy", true},
		{`C:\Users\me\AppData\Local\agy\bin\agy.exe`, true},
		{`C:\bin\AGY.CMD`, true},
		{"agy_acp_server.par", false},
		{`C:\tools\agy_acp_server.exe`, false},
		{"fakeacp", false},
	} {
		if got := isAgyBinary(tc.bin); got != tc.want {
			t.Fatalf("isAgyBinary(%q) = %v, want %v", tc.bin, got, tc.want)
		}
	}

	_, _, _ = isolateAntigravityEnv(t)
	agyBin := installFakeBinary(t, t.TempDir(), agyExeName(), "acp", "1.5.9")
	p := &Provider{Agent: antigravityAgent("linux"), Binary: agyBin}
	cmd := p.resolve(context.Background())
	if cmd.bin != agyBin || !slices.Equal(cmd.args, []string{"acp"}) || cmd.mode != antigravityCLI {
		t.Fatalf("agy override resolve: %+v", cmd)
	}
	if i := p.Discover(context.Background()); !i.Available || !i.LoggedIn || i.Version != "1.5.9" {
		t.Fatalf("agy override discover: %+v", i)
	}

	standalone := installFakeBinary(t, t.TempDir(), standaloneExeName(), "", "1.4.5")
	pStandalone := &Provider{Agent: antigravityAgent("linux"), Binary: standalone}
	cmd = pStandalone.resolve(context.Background())
	if cmd.bin != standalone || !slices.Equal(cmd.args, []string{"--uid="}) || cmd.mode != antigravityStandalone {
		t.Fatalf("standalone override resolve: %+v", cmd)
	}
}

func TestAntigravityPermissionModeAndResume(t *testing.T) {
	t.Setenv("FAKE_ACP_STATE", t.TempDir())
	t.Setenv("FAKE_ACP_REQUIRE_MODE", "1")
	t.Setenv("FAKE_ACP_RESUME", "resume")
	p := &Provider{Agent: antigravityAgent("darwin"), Binary: fakeBin}
	dir := t.TempDir()
	evs, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: dir}, "write hello.txt yes")
	if err != nil {
		t.Fatal(err)
	}
	var ref string
	for _, ev := range evs {
		if ev.Kind == runtime.EventNativeSession {
			ref = ev.NativeID
		}
	}
	evs2, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: dir, ResumeCursor: ref}, "history")
	if err != nil {
		t.Fatal(err)
	}
	var msg string
	for _, ev := range evs2 {
		if ev.Kind == runtime.EventAssistantMessage {
			msg = ev.Text
		}
	}
	if msg != "history: 2 turns" {
		t.Fatalf("got %q, evs=%+v", msg, evs2)
	}
}

func TestAntigravityToolFields(t *testing.T) {
	for _, input := range []string{`{"CommandLine":"printf acp-shell-ok"}`, `{"command_line":"printf acp-shell-ok"}`} {
		cmd, _, _ := extractACPRawInput(json.RawMessage(input))
		if cmd != "printf acp-shell-ok" {
			t.Fatalf("cmd = %q", cmd)
		}
	}
	cmd, _, summary := extractACPRawInput(json.RawMessage(`{"CommandLine":"go test ./...","toolSummary":"Unit test execution"}`))
	if cmd != "go test ./..." || summary != "Unit test execution" {
		t.Fatalf("cmd=%q summary=%q", cmd, summary)
	}
	if got := extractACPRawOutput(json.RawMessage(`{"combinedOutput":"acp-shell-ok","exitCode":0}`)); got != "acp-shell-ok" {
		t.Fatal(got)
	}
	for _, title := range []string{"ask_question", "Run ask_question", "AskUserQuestion"} {
		if ev, _, isMeta := parseACPProgressTool(title, "", nil, "completed"); !isMeta || ev != nil {
			t.Fatalf("parseACPProgressTool(%q, completed) = (%+v, %v), want suppressed meta tool", title, ev, isMeta)
		}
		if _, _, isMeta := parseACPProgressTool(title, "", nil, "failed"); isMeta {
			t.Fatalf("parseACPProgressTool(%q, failed) should remain visible on failure", title)
		}
	}
}

func TestAntigravityStepsFocusAndToolSummary(t *testing.T) {
	t.Setenv("FAKE_ACP_STATE", t.TempDir())
	p := &Provider{Agent: antigravityAgent("darwin"), Binary: fakeBin}
	prompt := strings.Join([]string{
		"focus Inspecting auth flow",
		"steps Check existing motion=in_progress|Rewrite CSS=pending|Run benchmarks=skipped",
		"run-summary Benchmark CALayer orbit|printf bench-ok",
		"steps Check existing motion=done|Rewrite CSS=done|Run benchmarks=skipped",
		"say All done.",
	}, "\n")
	evs, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir()}, prompt)
	if err != nil {
		t.Fatal(err)
	}
	var focuses []string
	var todoEvents []runtime.Event
	var toolStarts []runtime.Event
	for _, ev := range evs {
		switch ev.Kind {
		case runtime.EventFocusUpdated:
			focuses = append(focuses, ev.Text)
		case runtime.EventTodoUpdated:
			todoEvents = append(todoEvents, ev)
		case runtime.EventToolStarted:
			if strings.Contains(ev.ToolName, "update_steps") || strings.Contains(ev.ToolName, "update_focus") {
				t.Fatalf("meta progress tool leaked as EventToolStarted: %+v", ev)
			}
			toolStarts = append(toolStarts, ev)
		case runtime.EventToolCompleted:
			if strings.Contains(ev.ToolName, "update_steps") || strings.Contains(ev.ToolName, "update_focus") {
				t.Fatalf("meta progress tool leaked as EventToolCompleted: %+v", ev)
			}
		}
	}
	if !slices.Equal(focuses, []string{"Inspecting auth flow"}) {
		t.Fatalf("focuses = %v", focuses)
	}
	if len(todoEvents) != 2 {
		t.Fatalf("expected 2 deduplicated EventTodoUpdated, got %d: %+v", len(todoEvents), todoEvents)
	}
	if todoEvents[0].ItemID != "todo" || todoEvents[0].HasFocus || len(todoEvents[0].TodoSteps) != 3 ||
		todoEvents[0].TodoSteps[0].Status != "in_progress" || todoEvents[0].TodoSteps[2].Status != "skipped" {
		t.Fatalf("unexpected first todo event: %+v", todoEvents[0])
	}
	if todoEvents[1].TodoSteps[0].Status != "completed" || todoEvents[1].TodoSteps[1].Status != "completed" {
		t.Fatalf("expected done normalized to completed, got %+v", todoEvents[1].TodoSteps)
	}
	if len(toolStarts) != 1 || toolStarts[0].Text != "Benchmark CALayer orbit" || toolStarts[0].Command != "printf bench-ok" {
		t.Fatalf("expected run-summary tool start with Text and Command, got %+v", toolStarts)
	}

	// Verify bare, MCP-namespaced, and shell-kind collision cases directly:
	if ev, _, isMeta := parseACPProgressTool("mcp__ccd_turn__update_plan", "other", json.RawMessage(`{"items":[{"content":"Audit ACP","status":"in_progress"}]}`), "completed"); !isMeta || ev == nil || len(ev.TodoSteps) != 1 || ev.TodoSteps[0].Text != "Audit ACP" {
		t.Fatalf("expected MCP update_plan parsed as TodoUpdated, got isMeta=%v ev=%+v", isMeta, ev)
	}
	if _, _, isMeta := parseACPProgressTool("Run update_steps", "execute", json.RawMessage(`{"command":"echo hi"}`), "completed"); isMeta {
		t.Fatal("shell execute tool must never be misclassified as meta progress tool")
	}
}

func TestACPLogin(t *testing.T) {
	t.Setenv("FAKE_ACP_AUTH", "oauth-personal")
	state := t.TempDir()
	t.Setenv("FAKE_ACP_STATE", state)
	p := &Provider{Agent: antigravityAgent("darwin"), Binary: fakeBin}
	var out bytes.Buffer
	if err := p.Login(context.Background(), "oauth-personal", &out); err != nil {
		t.Fatal(err)
	}
	files, _ := os.ReadDir(state)
	if len(files) != 0 {
		t.Fatal("login must not create a model session")
	}
	if err := p.Login(context.Background(), "not-offered", &out); err == nil || !strings.Contains(err.Error(), "oauth-personal") {
		t.Fatalf("method validation: %v", err)
	}
	t.Setenv("FAKE_ACP_AUTH_WAIT", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out.Reset()
	if err := p.Login(ctx, "oauth-personal", &out); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancel: %v", err)
	}
	if !strings.Contains(out.String(), "https://example.test/login") {
		t.Fatalf("login link was not forwarded: %s", out.String())
	}
}

func TestAntigravityAuthHint(t *testing.T) {
	t.Setenv("FAKE_ACP_STATE", t.TempDir())
	t.Setenv("FAKE_ACP_AUTH", "oauth-personal")
	callsFile := filepath.Join(t.TempDir(), "new.calls")
	t.Setenv("FAKE_ACP_NEW_CALLS_FILE", callsFile)
	drv := NewDriver("")
	drv.SessionStartRetryDelay = 5 * time.Millisecond
	p := &Provider{Agent: antigravityAgent("darwin"), Binary: fakeBin, drv: drv}
	if _, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir()}, "say never"); err == nil || !strings.Contains(err.Error(), "hermesh agent login antigravity") {
		t.Fatalf("auth hint: %v", err)
	}
	if calls, _ := os.ReadFile(callsFile); len(calls) != 1 {
		t.Fatalf("auth error must fail immediately without retrying session/new, got %d calls", len(calls))
	}
}

func TestAntigravitySessionNewAndResumeTransientRecovery(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("FAKE_ACP_STATE", stateDir)
	t.Setenv("FAKE_ACP_RESUME", "resume")

	drv := NewDriver("")
	drv.SessionStartRetryDelay = 5 * time.Millisecond

	t.Run("in_proc_session_new_retry", func(t *testing.T) {
		callsFile := filepath.Join(t.TempDir(), "new.calls")
		argsLog := filepath.Join(t.TempDir(), "args.log")
		t.Setenv("FAKE_ACP_NEW_CALLS_FILE", callsFile)
		t.Setenv("FAKE_ACP_NEW_FAIL_FIRST", "1")
		t.Setenv("FAKE_ACP_NEW_CRASH_FIRST", "0")
		t.Setenv("FAKE_ACP_ARGS_LOG", argsLog)

		p := &Provider{Agent: antigravityAgent("darwin"), Binary: fakeBin, drv: drv}
		evs, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir()}, "say recovered in-proc")
		if err != nil {
			t.Fatalf("expected transient -32603 recovery, got %v", err)
		}
		if calls, _ := os.ReadFile(callsFile); len(calls) != 2 {
			t.Fatalf("expected 2 session/new calls, got %d", len(calls))
		}
		if spawns := readArgsLog(t, argsLog); len(spawns) != 1 {
			t.Fatalf("expected in-proc retry without respawning binary, got %d spawns", len(spawns))
		}
		var got string
		for _, ev := range evs {
			if ev.Kind == runtime.EventAssistantMessage {
				got = ev.Text
			}
		}
		if got != "recovered in-proc" {
			t.Fatalf("unexpected reply %q", got)
		}
	})

	t.Run("wedged_and_crashed_proc_respawn_retry", func(t *testing.T) {
		callsFile := filepath.Join(t.TempDir(), "new.calls")
		argsLog := filepath.Join(t.TempDir(), "args.log")
		t.Setenv("FAKE_ACP_NEW_CALLS_FILE", callsFile)
		t.Setenv("FAKE_ACP_NEW_CRASH_FIRST", "1")
		t.Setenv("FAKE_ACP_NEW_FAIL_FIRST", "3")
		t.Setenv("FAKE_ACP_ARGS_LOG", argsLog)

		p := &Provider{Agent: antigravityAgent("darwin"), Binary: fakeBin, drv: drv}
		evs, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir()}, "write note.txt ok")
		if err != nil {
			t.Fatalf("expected respawn recovery after crash + -32603, got %v", err)
		}
		if spawns := readArgsLog(t, argsLog); len(spawns) < 2 {
			t.Fatalf("expected fresh process respawn, got %d spawns", len(spawns))
		}
		var nativeID string
		for _, ev := range evs {
			if ev.Kind == runtime.EventNativeSession {
				nativeID = ev.NativeID
			}
		}
		if nativeID == "" {
			t.Fatal("missing native session id")
		}

		// Transient -32603 on session/resume must recover the existing native session
		// rather than throwing away native conversation state.
		resCalls := filepath.Join(t.TempDir(), "resume.calls")
		t.Setenv("FAKE_ACP_NEW_FAIL_FIRST", "0")
		t.Setenv("FAKE_ACP_NEW_CRASH_FIRST", "0")
		t.Setenv("FAKE_ACP_RESUME_CALLS_FILE", resCalls)
		t.Setenv("FAKE_ACP_RESUME_FAIL_FIRST", "1")

		evs2, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir(), ResumeCursor: nativeID}, "history")
		if err != nil {
			t.Fatalf("expected transient session/resume recovery, got %v", err)
		}
		var hist string
		for _, ev := range evs2 {
			if ev.Kind == runtime.EventAssistantMessage {
				hist = ev.Text
			}
		}
		if hist != "history: 2 turns" {
			t.Fatalf("expected native history preserved, got %q", hist)
		}

		// Missing session (-32002) must still fail immediately without retrying.
		resMissingCalls := filepath.Join(t.TempDir(), "resume_missing.calls")
		t.Setenv("FAKE_ACP_RESUME_CALLS_FILE", resMissingCalls)
		t.Setenv("FAKE_ACP_RESUME_FAIL_FIRST", "0")
		_, err = runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir(), ResumeCursor: "fake-does-not-exist"}, "history")
		if err == nil {
			t.Fatal("expected missing session resume to fail")
		}
		if calls, _ := os.ReadFile(resMissingCalls); len(calls) != 1 {
			t.Fatalf("missing session (-32002) must not retry session/resume, got %d calls", len(calls))
		}
	})
}

// Asked (agy 1.5.16 `-p /usage`, recorded), Antigravity says its quota a
// group of models at a time, what is left of each window: it reads as how
// much is used, each group's windows the shortest first, in the order agy
// gives the groups. An answer that is not /usage's, or has no window, says
// nothing.
func TestAgyUsage(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "agy-1.5.16-usage.json"))
	if err != nil {
		t.Fatal(err)
	}
	at := func(s string) time.Time { v, _ := time.Parse(time.RFC3339, s); return v }
	want := []runtime.LimitWindow{
		{Minutes: 300, UsedPercent: 3, ResetsAt: at("2026-11-24T22:18:29Z"), Group: "Gemini Models"},
		{Minutes: 10080, UsedPercent: 17, ResetsAt: at("2026-11-30T20:03:19Z"), Group: "Gemini Models"},
		{Minutes: 300, UsedPercent: 0, ResetsAt: at("2026-11-24T22:37:18Z"), Group: "Claude and GPT models"},
		{Minutes: 10080, UsedPercent: 88, ResetsAt: at("2026-11-25T12:22:09Z"), Group: "Claude and GPT models"},
	}
	if got := usageFrom(b); got == nil || got.Plan != "" || !slices.Equal(got.Windows, want) {
		t.Fatalf("limits: %+v", got)
	}
	// agy 1.5.28+ omits reset_time on unstarted windows and omits remaining_fraction when unavailable.
	modern := `{"command":{"name":"usage","data":{"groups":[` +
		`{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":0.98,"reset_time":"2026-12-14T11:00:50Z"},{"window":"weekly"}]},` +
		`{"name":"Claude and GPT models","buckets":[{"window":"weekly","remaining_fraction":1},{"window":"5h","remaining_fraction":1}]}]}}}`
	wantModern := []runtime.LimitWindow{
		{Minutes: 300, UsedPercent: 2, ResetsAt: at("2026-12-14T11:00:50Z"), Group: "Gemini Models"},
		{Minutes: 300, UsedPercent: 0, Group: "Claude and GPT models"},
		{Minutes: 10080, UsedPercent: 0, Group: "Claude and GPT models"},
	}
	if got := usageFrom([]byte(modern)); got == nil || !slices.Equal(got.Windows, wantModern) {
		t.Fatalf("modern limits: %+v", got)
	}
	for _, out := range []string{
		`{"status":"SUCCESS","response":"ok"}`,
		`{"command":{"name":"credits","data":{"groups":[{"name":"x","buckets":[{"window":"5h","remaining_fraction":1,"reset_time":"2026-11-24T22:37:18Z"}]}]}}}`,
		`{"command":{"name":"usage","data":{"groups":[{"name":"x","buckets":[{"window":"monthly","remaining_fraction":1,"reset_time":"2026-11-24T22:37:18Z"}]}]}}}`,
		`{"command":{"name":"usage","data":{"groups":[{"name":"x","buckets":[{"window":"5h","remaining_fraction":1,"reset_time":"not-a-time"}]}]}}}`,
		`not json`,
	} {
		if l := usageFrom([]byte(out)); l != nil {
			t.Fatalf("%s: %+v", out, l)
		}
	}
}

func TestInProgressAsyncLaunchPollsTaskLogImmediately(t *testing.T) {
	tmp := t.TempDir()
	tasksDir := filepath.Join(tmp, ".system_generated", "tasks")
	if err := os.MkdirAll(tasksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(tasksDir, "task-42.log")
	if err := os.WriteFile(logFile, []byte("Compiling crate A...\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drv := NewDriver("")
	drv.TaskLogPollInterval = 15 * time.Millisecond
	s := &session{
		drv:           drv,
		events:        make(chan runtime.Event, 32),
		tools:         map[string]*acpToolState{},
		bgTasks:       map[string]*acpBgTask{},
		terminals:     map[string]*managedTerm{},
		agentTerms:    map[string]*acpAgentTerm{},
		sessionCtx:    ctx,
		sessionCancel: cancel,
		turnCtx:       ctx,
		inPrompt:      true,
	}
	s.alive.Store(true)

	logURI := "file://" + filepath.ToSlash(logFile)
	ackText := "Tool is running as a background task with task id: conv-1/task-42\nTask Description: cargo build\nTask logs are available at: " + logURI
	rawUpdate, _ := json.Marshal(map[string]any{
		"update": map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "call_bg_inprog",
			"title":         "run_command",
			"kind":          "execute",
			"status":        "in_progress",
			"rawInput":      map[string]any{"CommandLine": "cargo build", "toolSummary": "Build workspace"},
			"rawOutput":     ackText,
		},
	})
	s.handleSessionUpdate(rawUpdate)

	if err := os.WriteFile(logFile, []byte("Compiling crate A...\nCompiling crate B...\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-s.events:
			if ev.Kind == runtime.EventBackgroundTask && strings.Contains(ev.Output, "Compiling crate B...") {
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for live task log poll while tool status is in_progress")
		}
	}
}

func TestAntigravityReadLimitsOnDemandAndCooldown(t *testing.T) {
	_, _, _ = isolateAntigravityEnv(t)
	usage, err := os.ReadFile(filepath.Join("testdata", "agy-1.5.16-usage.json"))
	if err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	installFakeBinary(t, binDir, agyExeName(), "acp", "agy 1.5.30")
	setFakeFile(t, binDir, "fakeacp.usage", string(usage))
	argsLog := filepath.Join(t.TempDir(), "args.log")
	t.Setenv("FAKE_ACP_ARGS_LOG", argsLog)
	t.Setenv("FAKE_ACP_STATE", t.TempDir())

	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	p := &Provider{
		Agent:   antigravityAgent(goruntime.GOOS),
		PathEnv: binDir,
		now:     func() time.Time { return now },
	}
	countUsageCalls := func() (subcmd, legacy int) {
		t.Helper()
		for _, args := range readArgsLog(t, argsLog) {
			if len(args) >= 2 && args[0] == "usage" && args[1] == "--json" {
				subcmd++
			}
			if len(args) >= 2 && args[0] == "-p" && args[1] == "/usage" {
				legacy++
			}
		}
		return subcmd, legacy
	}

	// Routine Discover must NOT query usage.
	info := p.Discover(context.Background())
	if !info.Available || !info.LoggedIn || info.Limits != nil {
		t.Fatalf("Discover should not populate Limits: %+v", info)
	}
	if subcmd, legacy := countUsageCalls(); subcmd != 0 || legacy != 0 {
		t.Fatalf("Discover invoked usage %d/%d times, want 0/0", subcmd, legacy)
	}

	// Explicit ReadLimits runs `agy usage --json` once and parses all 4 windows.
	lim := p.ReadLimits(context.Background())
	if lim == nil || len(lim.Windows) != 4 {
		t.Fatalf("first ReadLimits: %+v", lim)
	}
	if subcmd, legacy := countUsageCalls(); subcmd != 1 || legacy != 0 {
		t.Fatalf("after first ReadLimits, usage calls = %d/%d, want 1/0", subcmd, legacy)
	}

	// Within the 60s cooldown, ReadLimits does not re-run `agy`.
	now = now.Add(30 * time.Second)
	if again := p.ReadLimits(context.Background()); again != nil {
		t.Fatalf("within cooldown, expected nil, got %+v", again)
	}
	if subcmd, legacy := countUsageCalls(); subcmd != 1 || legacy != 0 {
		t.Fatalf("within cooldown, usage calls = %d/%d, want 1/0", subcmd, legacy)
	}

	// Past the 60s cooldown, ReadLimits runs `agy usage --json` again.
	now = now.Add(31 * time.Second)
	if fresh := p.ReadLimits(context.Background()); fresh == nil || len(fresh.Windows) != 4 {
		t.Fatalf("after cooldown, ReadLimits = %+v", fresh)
	}
	if subcmd, legacy := countUsageCalls(); subcmd != 2 || legacy != 0 {
		t.Fatalf("after cooldown, usage calls = %d/%d, want 2/0", subcmd, legacy)
	}

	// Older agy without the `usage` subcommand falls back to `-p /usage --output-format json`.
	t.Setenv("FAKE_ACP_USAGE_LEGACY", "1")
	now = now.Add(61 * time.Second)
	if fallback := p.ReadLimits(context.Background()); fallback == nil || len(fallback.Windows) != 4 {
		t.Fatalf("legacy fallback ReadLimits = %+v", fallback)
	}
	if subcmd, legacy := countUsageCalls(); subcmd != 3 || legacy != 1 {
		t.Fatalf("after legacy fallback, usage calls = %d/%d, want 3/1", subcmd, legacy)
	}

	// API-key / non-unknown-subcommand failure does NOT fall back to `-p /usage`.
	t.Setenv("FAKE_ACP_USAGE_LEGACY", "")
	setFakeFile(t, binDir, "fakeacp.usage", "")
	now = now.Add(61 * time.Second)
	if none := p.ReadLimits(context.Background()); none != nil {
		t.Fatalf("api-key failure ReadLimits = %+v, want nil", none)
	}
	if subcmd, legacy := countUsageCalls(); subcmd != 4 || legacy != 1 {
		t.Fatalf("after api-key failure, usage calls = %d/%d, want 4/1", subcmd, legacy)
	}

	// Non-antigravity and standalone ACP servers never invoke usage queries.
	other := &Provider{Agent: Agent{Name: "gemini", Command: "gemini", Args: []string{"--acp"}}, PathEnv: binDir}
	if l := other.ReadLimits(context.Background()); l != nil {
		t.Fatalf("non-antigravity ReadLimits: %+v", l)
	}
	standalone := installFakeBinary(t, t.TempDir(), standaloneExeName(), "", "1.4.5")
	pStandalone := &Provider{Agent: antigravityAgent(goruntime.GOOS), Binary: standalone}
	if l := pStandalone.ReadLimits(context.Background()); l != nil {
		t.Fatalf("standalone ReadLimits: %+v", l)
	}
}

func TestAntigravityStreamedQuotaBannerAndAuthInvalidation(t *testing.T) {
	home, gemini, _ := isolateAntigravityEnv(t)
	agyDir := t.TempDir()
	agyBin := installFakeBinary(t, agyDir, agyExeName(), "acp", "1.5.20")
	setFakeFile(t, agyDir, "fakeacp.auth", "oauth-personal")

	standaloneDir := filepath.Join(home, ".local", "share", "antigravity-acp")
	standalone := installFakeBinary(t, standaloneDir, standaloneExeName(), "", "1.4.5")
	setFakeFile(t, standaloneDir, "fakeacp.account", "acct-old")
	setFakeFile(t, standaloneDir, "fakeacp.exhausted_account", "acct-old")
	writeAntigravitySettings(t, gemini, antigravityACPDir, `{"auth":{"type":"oauth-personal"}}`)
	t.Setenv("FAKE_ACP_STATE", t.TempDir())

	p := &Provider{Agent: antigravityAgent(goruntime.GOOS), PathEnv: agyDir}
	if i := p.Discover(context.Background()); i.Binary != standalone {
		t.Fatalf("expected initial fallback to standalone, got %+v", i)
	}

	// Standalone streams `⚠ Individual quota reached...` and finishes with end_turn:
	// must emit EventTurnFailed (FAILURE_KIND_QUOTA) with zero assistant message items,
	// and invalidate chosenLaunch so signing into `agy` switches immediately on next start.
	evs, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir()}, "say should-not-run")
	if err != nil {
		t.Fatalf("StartSession failed unexpectedly: %v", err)
	}
	var gotFail *runtime.Failure
	for _, ev := range evs {
		if ev.Kind == runtime.EventAssistantDelta || ev.Kind == runtime.EventAssistantMessage {
			t.Fatalf("quota banner leaked as assistant text: %+v", ev)
		}
		if ev.Kind == runtime.EventTurnFailed {
			gotFail = ev.Failure
		}
	}
	if gotFail == nil || gotFail.Kind != sessionv1.FailureKind_FAILURE_KIND_QUOTA || !strings.Contains(gotFail.Message, "Individual quota reached") {
		t.Fatalf("expected FAILURE_KIND_QUOTA, got %+v (evs=%+v)", gotFail, evs)
	}

	if want := 97*time.Hour + 29*time.Minute + 39*time.Second; gotFail.RetryAfter != want {
		t.Fatalf("quota reset delay = %v, want %v", gotFail.RetryAfter, want)
	}

	// User signs into `agy` with a fresh account: next session must use `agy` without waiting for Discover().
	setFakeFile(t, agyDir, "fakeacp.auth", "")
	setFakeFile(t, agyDir, "fakeacp.account", "acct-new")
	argsLog := filepath.Join(t.TempDir(), "args.log")
	t.Setenv("FAKE_ACP_ARGS_LOG", argsLog)
	evs2, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir()}, "say switched ok")
	if err != nil {
		t.Fatalf("turn after account switch: %v", err)
	}
	var reply string
	for _, ev := range evs2 {
		if ev.Kind == runtime.EventAssistantMessage {
			reply = ev.Text
		}
	}
	if reply != "switched ok" {
		t.Fatalf("reply = %q, want %q", reply, "switched ok")
	}
	if !slices.ContainsFunc(readArgsLog(t, argsLog), func(a []string) bool { return slices.Equal(a, []string{"acp"}) }) {
		t.Fatalf("expected session start to switch to agy acp (%s), got args %v", agyBin, readArgsLog(t, argsLog))
	}

	// Ordinary warnings or multi-line explanations mentioning the banner must remain assistant messages.
	for _, msg := range []string{
		"⚠ Heads up: port 8080 is already in use.",
		"⚠ Individual quota reached. Please upgrade your subscription to increase your limits.\\nReason: old account.",
		"⚠ Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 97h47m55s. This is an example.",
		"⚠ NOT_FOUND (code 404): Requested entity was not found. This is an example.",
	} {
		evsMsg, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir()}, "stream "+msg)
		if err != nil {
			t.Fatalf("stream %q: %v", msg, err)
		}
		var text string
		for _, ev := range evsMsg {
			if ev.Kind == runtime.EventTurnFailed {
				t.Fatalf("false-positive quota failure on %q: %+v", msg, ev)
			}
			if ev.Kind == runtime.EventAssistantMessage {
				text = ev.Text
			}
		}
		want := strings.ReplaceAll(msg, `\n`, "\n")
		if text != want {
			t.Fatalf("got assistant text %q, want %q", text, want)
		}
	}

	// Clean-turn and mid-turn (after tool execution) streamed failure banners must emit
	// EventTurnFailed with the classified FailureKind without leaking as assistant text.
	for _, tc := range []struct {
		banner string
		want   sessionv1.FailureKind
		status int
	}{
		{"⚠ There was a network issue connecting to the server, please try again.", sessionv1.FailureKind_FAILURE_KIND_NETWORK, 0},
		{"⚠️ There was a network issue connecting to the server, please try again.", sessionv1.FailureKind_FAILURE_KIND_NETWORK, 0},
		{"⚠ Our servers are experiencing high traffic right now, please try again in a minute.", sessionv1.FailureKind_FAILURE_KIND_RATE_LIMIT, 0},
		{"⚠ NOT_FOUND (code 404): Requested entity was not found.", sessionv1.FailureKind_FAILURE_KIND_NETWORK, 404},
		{"⚠ agent executor error: expected tool step at index 195, got CORTEX_STEP_TYPE_UNSPECIFIED", sessionv1.FailureKind_FAILURE_KIND_PROVIDER_ERROR, 0},
	} {
		work := t.TempDir()
		evsMid, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: work}, "write demo.html <h1>ok</h1>\nstream "+tc.banner)
		if err != nil {
			t.Fatalf("mid-turn banner %q: %v", tc.banner, err)
		}
		var sawTool bool
		var fail *runtime.Failure
		for _, ev := range evsMid {
			if ev.Kind == runtime.EventToolStarted || ev.Kind == runtime.EventToolCompleted || ev.Kind == runtime.EventFileChanged {
				sawTool = true
			}
			if ev.Kind == runtime.EventAssistantDelta || ev.Kind == runtime.EventAssistantMessage {
				t.Fatalf("error banner %q leaked as assistant text: %+v", tc.banner, ev)
			}
			if ev.Kind == runtime.EventTurnFailed {
				fail = ev.Failure
			}
		}
		if !sawTool {
			t.Fatalf("expected tool activity before mid-turn failure on %q, got %+v", tc.banner, evsMid)
		}
		if fail == nil || fail.Kind != tc.want || fail.HTTPStatus != tc.status || !runtime.Retryable(fail.Kind) {
			t.Fatalf("banner %q: got failure %+v, want retryable kind %v status %d", tc.banner, fail, tc.want, tc.status)
		}
	}
}

func TestAntigravityLogRetryNoticeCheckpointsAcrossSteps(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "acp-server-test.log")
	if err := os.WriteFile(logPath, []byte("E1129 15:00:00.000 100 run.go:308] Run: attempt 1 failed (EOF), retrying in 2.345s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &session{
		args: []string{"acp", "--log-file=" + logPath},
	}
	// Checkpoint at turn start ignores pre-existing historical retries.
	s.checkpointAgyLog()
	if got := s.recentAgyRetryNotice(); got != "" {
		t.Fatalf("expected empty retry notice right after checkpoint, got %q", got)
	}

	appendLog := func(line string) {
		t.Helper()
		f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(line + "\n"); err != nil {
			t.Fatal(err)
		}
	}

	appendLog(`E1129 15:42:58.123 100 run.go:308] Run: attempt 2 failed (Post "https://daily-cloudcode-pa.googleapis.com/v1internal:streamGenerateContent?alt=sse": EOF), retrying in 6.798192s`)
	got := s.recentAgyRetryNotice()
	if !strings.Contains(got, "attempt 2 failed") || !strings.Contains(got, "6.7s") || strings.Contains(got, "E1129") {
		t.Fatalf("unexpected retry notice %q", got)
	}

	// Once streamGenerateContent logs a ResponseID, the earlier retry is obsolete even before checkpointAgyLog.
	appendLog(`I1129 15:43:05.000 100 client.go:210] streamGenerateContent succeeded ResponseID: resp_abc`)
	if got := s.recentAgyRetryNotice(); got != "" {
		t.Fatalf("expected retry notice to clear after ResponseID log line, got %q", got)
	}

	// Another retry followed by checkpointAgyLog (simulating emitted event) also clears cleanly.
	appendLog(`E1129 15:44:00.000 100 run.go:308] Run: attempt 1 failed (HTTP 429 rate limit), retrying in 4.123s`)
	if got := s.recentAgyRetryNotice(); !strings.Contains(got, "429") {
		t.Fatalf("expected 429 retry notice, got %q", got)
	}
	s.checkpointAgyLog()
	if got := s.recentAgyRetryNotice(); got != "" {
		t.Fatalf("expected empty notice after event checkpoint, got %q", got)
	}
}

func TestDaemonWithoutLaunchAckSettlesOnRealExit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &session{
		drv:           NewDriver(""),
		prov:          &Provider{Agent: antigravityAgent("darwin")},
		events:        make(chan runtime.Event, 64),
		tools:         map[string]*acpToolState{},
		bgTasks:       map[string]*acpBgTask{},
		terminals:     map[string]*managedTerm{},
		agentTerms:    map[string]*acpAgentTerm{},
		sessionCtx:    ctx,
		sessionCancel: cancel,
		turnCtx:       ctx,
		inPrompt:      true,
		turnSeq:       4,
	}
	s.alive.Store(true)

	// 1. Cross-turn daemon (exact wire sequence of `agy acp` IsDaemon:true without launch ack):
	sendUpdate := func(u map[string]any) {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"update": u})
		if err != nil {
			t.Fatal(err)
		}
		s.handleSessionUpdate(raw)
	}

	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "call_electron_preview",
		"title":         "run_command",
		"kind":          "execute",
		"status":        "in_progress",
		"rawInput": map[string]any{
			"CommandLine":       "HERMESH_USER_DATA=/tmp/preview ./apps/desktop/node_modules/.bin/electron ./apps/desktop",
			"IsDaemon":          true,
			"WaitMsBeforeAsync": 3000,
			"toolSummary":       "Launch Desktop preview Electron process",
		},
	})

	// Turn 4 ends; daemon later exits in wakeup / Turn 5 with status:"completed" and exit code 0:
	s.mu.Lock()
	s.inPrompt = false
	s.turnSeq = 5
	s.mu.Unlock()

	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    "call_electron_preview",
		"status":        "completed",
		"content": []any{
			map[string]any{
				"type": "content",
				"content": map[string]any{
					"type": "text",
					"text": "Command exited with code 0.\n\nCommand output:\nsandbox_extension_issue_file failed: Operation not permitted\n",
				},
			},
		},
	})

	// 2. Same-turn fast failure after an initial in_progress chunk (non-zero exit code):
	s.mu.Lock()
	s.inPrompt = true
	s.turnSeq = 6
	s.mu.Unlock()

	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "call_fast_fail_daemon",
		"title":         "run_command",
		"kind":          "execute",
		"status":        "in_progress",
		"rawInput": map[string]any{
			"CommandLine": "electron ./missing",
			"IsDaemon":    true,
			"toolSummary": "Broken preview launch",
		},
	})
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    "call_fast_fail_daemon",
		"status":        "completed",
		"content": []any{
			map[string]any{
				"type": "content",
				"content": map[string]any{
					"type": "text",
					"text": "Created At: 2026-11-29T22:17:00+08:00\nCompleted At: 2026-11-29T22:17:01+08:00\nCommand exited with code 2.\n\nCommand output:\nfatal error\n",
				},
			},
		},
	})

	close(s.events)
	bgFinal := map[string]runtime.Event{}
	toolDone := map[string]runtime.Event{}
	for ev := range s.events {
		switch ev.Kind {
		case runtime.EventBackgroundTask:
			bgFinal[ev.TaskID] = ev
		case runtime.EventToolCompleted:
			toolDone[ev.ItemID] = ev
		}
	}

	ev1, ok := bgFinal["call_electron_preview"]
	if !ok || ev1.BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED || !ev1.HasExitCode || ev1.ExitCode != 0 {
		t.Fatalf("expected call_electron_preview to settle COMPLETED (exit 0), got %+v", ev1)
	}
	if td1, ok := toolDone["call_electron_preview"]; !ok || td1.ExitCode != 0 {
		t.Fatalf("expected EventToolCompleted (exit 0) for call_electron_preview, got %+v", td1)
	}

	ev2, ok := bgFinal["call_fast_fail_daemon"]
	if !ok || ev2.BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED || !ev2.HasExitCode || ev2.ExitCode != 2 {
		t.Fatalf("expected call_fast_fail_daemon to settle FAILED (exit 2), got %+v", ev2)
	}
	if td2, ok := toolDone["call_fast_fail_daemon"]; !ok || td2.ExitCode != 2 {
		t.Fatalf("expected EventToolCompleted (exit 2) for call_fast_fail_daemon, got %+v", td2)
	}
}

func TestNonBackgroundToolsAndGrepOutputNeverBecomeZombieTasks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &session{
		drv:           NewDriver(""),
		prov:          &Provider{Agent: antigravityAgent("darwin")},
		events:        make(chan runtime.Event, 64),
		tools:         map[string]*acpToolState{},
		bgTasks:       map[string]*acpBgTask{},
		terminals:     map[string]*managedTerm{},
		agentTerms:    map[string]*acpAgentTerm{},
		sessionCtx:    ctx,
		sessionCancel: cancel,
		turnCtx:       ctx,
		inPrompt:      true,
		turnSeq:       1,
	}
	s.alive.Store(true)

	sendUpdate := func(u map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"update": u})
		s.handleSessionUpdate(raw)
	}

	// 1. read_file reading test source containing background-task ack strings & "agents.go" in title:
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "call_read_conf",
		"title":         "File internal/runtime/acp/agents.go",
		"kind":          "read",
		"status":        "in_progress",
		"rawInput":      map[string]any{"Path": "/repo/internal/runtime/acp/agents.go"},
	})
	if promoted, _ := s.promoteOpenBackgroundWork(); len(promoted) != 0 {
		t.Fatalf("read tool must never promote to background task: %+v", promoted)
	}
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    "call_read_conf",
		"status":        "completed",
		"rawOutput":     "Showing lines 1-20 of 20\nTool is running as a background task with task id: conv_55/task-xcode\nCommand running in background with ID: gem_pty_dev\n",
	})

	// 2. Synchronous git grep / tail whose stdout contains launch-ack strings:
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "call_grep_bg",
		"title":         "run_command",
		"kind":          "execute",
		"status":        "in_progress",
		"rawInput":      map[string]any{"CommandLine": "git grep 'Tool is running as a background task'", "toolSummary": "Search ack strings"},
	})
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    "call_grep_bg",
		"status":        "completed",
		"rawOutput":     "Created At: 2026-11-29T22:34:04+08:00\nCompleted At: 2026-11-29T22:34:05+08:00\nCommand exited with code 0.\n\nCommand output:\nTool is running as a background task with task id: conv_99/task-10\nCommand running in background with ID: term_cargo_1\n",
	})

	close(s.events)
	var toolCompleted int
	for ev := range s.events {
		if ev.Kind == runtime.EventBackgroundTask {
			t.Fatalf("unexpected false-positive EventBackgroundTask: %+v", ev)
		}
		if ev.Kind == runtime.EventToolCompleted {
			toolCompleted++
		}
	}
	if toolCompleted != 2 {
		t.Fatalf("expected 2 EventToolCompleted events, got %d", toolCompleted)
	}
}

func TestAntigravityDefaultBrainMessagesDirSettlesDaemonAndManageTaskList(t *testing.T) {
	_, gemini, _ := isolateAntigravityEnv(t)
	convID := "conv-brain-auto-1"
	brainDir := filepath.Join(gemini, "antigravity-cli", "brain", convID)
	msgsDir := filepath.Join(brainDir, ".system_generated", "messages")
	tasksDir := filepath.Join(brainDir, ".system_generated", "tasks")
	if err := os.MkdirAll(msgsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(tasksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Pre-existing message before session resume must not replay onto new tasks:
	staleMsg := filepath.Join(msgsDir, "stale.json")
	if err := os.WriteFile(staleMsg, []byte(`{"sender":"conv-brain-auto-1/task-old","content":"Task id \"conv-brain-auto-1/task-old\" finished with result:\nCommand exited with code 1.\n","sourceMetadata":{"tool":{"toolCall":{"id":"call_daemon_msg"}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drv := NewDriver("")
	drv.TaskLogPollInterval = 15 * time.Millisecond
	s := &session{
		drv:           drv,
		prov:          &Provider{Agent: antigravityAgent("darwin")},
		sessionID:     convID,
		env:           os.Environ(),
		events:        make(chan runtime.Event, 64),
		tools:         map[string]*acpToolState{},
		bgTasks:       map[string]*acpBgTask{},
		terminals:     map[string]*managedTerm{},
		agentTerms:    map[string]*acpAgentTerm{},
		sessionCtx:    ctx,
		sessionCancel: cancel,
		turnCtx:       ctx,
		inPrompt:      true,
		turnSeq:       1,
	}
	s.alive.Store(true)
	s.initAntigravitySession(true)

	sendUpdate := func(u map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"update": u})
		s.handleSessionUpdate(raw)
	}

	// Register two daemons with NO task-*.log URI sent over ACP:
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "call_daemon_msg",
		"title":         "run_command",
		"kind":          "execute",
		"status":        "in_progress",
		"rawInput":      map[string]any{"CommandLine": "electron ./app1", "IsDaemon": true, "toolSummary": "App 1"},
	})
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "call_daemon_list",
		"title":         "run_command",
		"kind":          "execute",
		"status":        "in_progress",
		"rawInput":      map[string]any{"CommandLine": "electron ./app2", "IsDaemon": true, "toolSummary": "App 2"},
	})

	// Write final task log + completion message for call_daemon_msg (matched via sourceMetadata.tool.toolCall.id + Log: URI):
	taskLog := filepath.Join(tasksDir, "task-240.log")
	if err := os.WriteFile(taskLog, []byte("clean electron log output\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	logURI := "file://" + filepath.ToSlash(taskLog)
	freshMsg := filepath.Join(msgsDir, "done_240.json")
	msgBody := fmt.Sprintf(`{"sender":"%s/task-240","content":"Task id \"%s/task-240\" finished with result:\nCommand exited with code 0.\nLog: %s","sourceMetadata":{"tool":{"toolCall":{"id":"call_daemon_msg"}}}}`, convID, convID, logURI)
	if err := os.WriteFile(freshMsg, []byte(msgBody), 0o644); err != nil {
		t.Fatal(err)
	}

	// Wait for poller to settle call_daemon_msg from default brain messages dir:
	deadline := time.After(2 * time.Second)
	sawMsgSettled := false
	for !sawMsgSettled {
		select {
		case ev := <-s.events:
			if ev.Kind == runtime.EventBackgroundTask && ev.TaskID == "call_daemon_msg" &&
				ev.BackgroundStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED {
				if !strings.Contains(ev.Output, "clean electron log output") {
					t.Fatalf("expected Log: URI tail from task-240.log, got %q", ev.Output)
				}
				sawMsgSettled = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for auto-derived brain messages dir to settle call_daemon_msg")
		}
	}

	// Now reconcile call_daemon_list via authoritative manage_task(list) -> "No background tasks are currently running.":
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "call_mt_list",
		"title":         "manage_task",
		"kind":          "other",
		"status":        "completed",
		"rawInput":      map[string]any{"Action": "list"},
		"rawOutput":     "No background tasks are currently running.",
	})

	sawListSettled := false
	deadline = time.After(2 * time.Second)
	for !sawListSettled {
		select {
		case ev := <-s.events:
			if ev.Kind == runtime.EventBackgroundTask && ev.TaskID == "call_daemon_list" &&
				ev.BackgroundStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED {
				sawListSettled = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for manage_task(list) to settle call_daemon_list")
		}
	}
}

// A task that ends at once can write its finished message before the agent
// says it started the task: the message settles the task once it is known.
func TestAntigravityTaskFinishedBeforeItWasKnown(t *testing.T) {
	brain := t.TempDir()
	tasks := filepath.Join(brain, ".system_generated", "tasks")
	msgs := filepath.Join(brain, ".system_generated", "messages")
	if err := os.MkdirAll(tasks, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(msgs, 0o755); err != nil {
		t.Fatal(err)
	}
	s := &session{agyMessagesDir: msgs, bgTasks: map[string]*acpBgTask{
		"tc_1": {taskID: "tc_1", agentID: "conv/task-1", logPath: filepath.Join(tasks, "task-1.log"), running: true, awaited: true},
	}}
	if err := os.WriteFile(filepath.Join(msgs, "msg_2.json"), []byte(`{"sender":"conv/task-2","content":"Task id \"conv/task-2\" finished with result:\nCommand exited with code 0.\n"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if evs := s.syncAntigravityCompletionsLocked(); len(evs) != 0 {
		t.Fatalf("settled before its task was known: %+v", evs)
	}
	s.bgTasks["tc_2"] = &acpBgTask{taskID: "tc_2", agentID: "conv/task-2", logPath: filepath.Join(tasks, "task-2.log"), running: true, awaited: true}
	evs := s.syncAntigravityCompletionsLocked()
	if !slices.ContainsFunc(evs, func(ev runtime.Event) bool {
		return ev.TaskID == "tc_2" && ev.BackgroundStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED
	}) || s.bgTasks["tc_2"].running {
		t.Fatalf("task-2 not settled by its earlier message: %+v", evs)
	}
	if evs := s.syncAntigravityCompletionsLocked(); len(evs) != 0 {
		t.Fatalf("settled twice: %+v", evs)
	}
}

func TestAntigravitySubagentLaunchAndIdleReconcile(t *testing.T) {
	_, gemini, _ := isolateAntigravityEnv(t)
	convID := "conv-sub-reconcile-1"
	brainDir := filepath.Join(gemini, "antigravity-cli", "brain", convID)
	sysDir := filepath.Join(brainDir, ".system_generated")
	msgsDir := filepath.Join(sysDir, "messages")
	subsDir := filepath.Join(sysDir, "subagents")
	if err := os.MkdirAll(msgsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(subsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Pre-existing subagent and message from before session resume must be ignored:
	if err := os.WriteFile(filepath.Join(subsDir, "sub-old.json"), []byte(`{"conversationId":"sub-old","subagentDescriptor":{"typeName":"self","role":"Silent Worker"},"state":"SUBAGENT_STATE_ALIVE","spawnStepIndex":12}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(msgsDir, "msg-old.json"), []byte(`{"sender":"sub-old","content":"stale completion"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drv := NewDriver("")
	drv.TaskLogPollInterval = 15 * time.Millisecond
	s := &session{
		drv:           drv,
		prov:          &Provider{Agent: antigravityAgent("darwin")},
		sessionID:     convID,
		env:           os.Environ(),
		events:        make(chan runtime.Event, 128),
		tools:         map[string]*acpToolState{},
		bgTasks:       map[string]*acpBgTask{},
		terminals:     map[string]*managedTerm{},
		agentTerms:    map[string]*acpAgentTerm{},
		sessionCtx:    ctx,
		sessionCancel: cancel,
		turnCtx:       ctx,
		inPrompt:      true,
		turnSeq:       1,
	}
	s.alive.Store(true)
	s.initAntigravitySession(true)

	sendUpdate := func(u map[string]any) {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"update": u})
		if err != nil {
			t.Fatal(err)
		}
		s.handleSessionUpdate(raw)
	}

	// 1. Split ACP updates with real Antigravity Created At / Completed At headers:
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "call_sub_split",
		"title":         "invoke_subagent",
		"kind":          "other",
		"status":        "in_progress",
		"rawInput": map[string]any{
			"TypeName": "self",
			"Role":     "Apple Swift & iOS Syncer",
			"Prompt":   "Sync iOS strings",
		},
	})
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    "call_sub_split",
		"content": []any{
			map[string]any{
				"type": "content",
				"content": map[string]any{
					"type": "text",
					"text": "Created At: 2026-12-04T09:43:07+08:00\nCompleted At: 2026-12-04T09:43:09+08:00\nCreated the following subagent:\n{\n  \"conversationId\":  \"sub-ios-1\",\n  \"logAbsoluteUri\":  \"file:///tmp/sub-ios-1/transcript.jsonl\"\n}\nThe subagent will send you a message when it has completed its task or requires guidance.",
				},
			},
		},
	})
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    "call_sub_split",
		"status":        "completed",
	})

	// 2. Blank pending placeholder -> single completed update with Created At / Completed At:
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "call_sub_single",
		"title":         "Run invoke_subagent",
		"kind":          "other",
		"status":        "pending",
		"rawInput":      map[string]any{},
	})
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    "call_sub_single",
		"status":        "completed",
		"rawInput": map[string]any{
			"TypeName": "self",
			"Role":     "Desktop & Core Locales Syncer",
			"Prompt":   "Sync Desktop locales",
		},
		"content": []any{
			map[string]any{
				"type": "content",
				"content": map[string]any{
					"type": "text",
					"text": "Created At: 2026-12-04T09:42:59+08:00\nCompleted At: 2026-12-04T09:43:09+08:00\nCreated the following subagent:\n{\n  \"conversationId\":  \"sub-desk-2\"\n}\nThe subagent will send you a message when it has completed its task.",
				},
			},
		},
	})

	// 3. Subagent with NO conversationId over ACP (bound via .system_generated/subagents/*.json):
	if err := os.WriteFile(filepath.Join(subsDir, "sub-silent-3.json"), []byte(`{"conversationId":"sub-silent-3","subagentDescriptor":{"typeName":"self","role":"Silent Worker"},"state":"SUBAGENT_STATE_ALIVE","spawnStepIndex":700}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "call_sub_silent",
		"title":         "invoke_subagent",
		"kind":          "other",
		"status":        "in_progress",
		"rawInput": map[string]any{
			"TypeName": "self",
			"Role":     "Silent Worker",
			"Prompt":   "Work quietly",
		},
	})
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    "call_sub_silent",
		"status":        "completed",
	})

	// 4. Synchronous git grep printing subagent output and failed invoke_subagent must NEVER become BackgroundTasks:
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "call_grep_sub",
		"title":         "run_command",
		"kind":          "execute",
		"status":        "completed",
		"rawInput":      map[string]any{"CommandLine": "git grep 'Created the following subagent'"},
		"rawOutput":     "Created At: 2026-12-04T10:00:00+08:00\nCompleted At: 2026-12-04T10:00:01+08:00\nCommand exited with code 0.\n\nCommand output:\nCreated the following subagent:\n{\"conversationId\": \"sub-fake\"}\n",
	})
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "call_sub_err",
		"title":         "invoke_subagent",
		"kind":          "other",
		"status":        "completed",
		"rawInput":      map[string]any{"TypeName": "nonexistent", "Role": "Broken Subagent", "Prompt": "Fail"},
		"rawOutput":     "Encountered error in tool execution: unknown subagent type \"nonexistent\"",
	})
	// Unbound subagent (no conversationId on wire and no .system_generated/subagents/*.json) reconciled by role via manage_subagents(list):
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "call_sub_role_only",
		"title":         "invoke_subagent",
		"kind":          "other",
		"status":        "completed",
		"rawInput":      map[string]any{"TypeName": "self", "Role": "Role-Matched Syncer", "Prompt": "Sync"},
	})

	s.mu.Lock()
	for _, id := range []string{"call_sub_split", "call_sub_single", "call_sub_silent", "call_sub_role_only"} {
		if bg := s.bgTasks[id]; bg == nil || !bg.running {
			s.mu.Unlock()
			t.Fatalf("expected %s to be registered and RUNNING after launch ack, got %+v", id, bg)
		}
	}
	for _, badID := range []string{"call_grep_sub", "call_sub_err"} {
		if bad := s.bgTasks[badID]; bad != nil {
			s.mu.Unlock()
			t.Fatalf("%s must not register as BackgroundTask: %+v", badID, bad)
		}
	}
	s.mu.Unlock()

	// 5. Deliver send_message completion for sub-ios-1 -> settles call_sub_split with message content:
	if err := os.WriteFile(filepath.Join(msgsDir, "done_ios.json"), []byte(`{"sender":"sub-ios-1","content":"Apple/iOS localization sync complete.","sourceMetadata":{"tool":{"toolCall":{"id":"call_inner_send"}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var seenBg []runtime.Event
	waitBg := func(taskID string, want sessionv1.BackgroundTaskStatus) runtime.Event {
		t.Helper()
		for i, ev := range seenBg {
			if ev.TaskID == taskID && ev.BackgroundStatus == want {
				seenBg = append(seenBg[:i], seenBg[i+1:]...)
				return ev
			}
		}
		deadline := time.After(2 * time.Second)
		for {
			select {
			case ev := <-s.events:
				if ev.Kind == runtime.EventBackgroundTask {
					if ev.TaskID == taskID && ev.BackgroundStatus == want {
						return ev
					}
					seenBg = append(seenBg, ev)
				}
			case <-deadline:
				t.Fatalf("timed out waiting for %s -> %v", taskID, want)
			}
		}
	}
	iosDone := waitBg("call_sub_split", sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED)
	if !strings.Contains(iosDone.Output, "Apple/iOS localization sync complete.") {
		t.Fatalf("expected subagent final message in output, got %q", iosDone.Output)
	}

	// 6. manage_subagents(list) with sub-desk-2 + Role-Matched Syncer idle and sub-silent-3 still running:
	sendUpdate(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "call_ms_list_1",
		"title":         "manage_subagents",
		"kind":          "other",
		"status":        "completed",
		"rawInput":      map[string]any{"Action": "list"},
		"rawOutput": "Created At: 2026-12-04T09:53:10+08:00\nCompleted At: 2026-12-04T09:53:10+08:00\nYou have 4 active subagent(s):\n" +
			`[{"role":"Silent Worker","type":"self","conversationId":"sub-old","state":"idle"},` +
			`{"role":"Desktop & Core Locales Syncer","type":"self","conversationId":"sub-desk-2","state":"idle"},` +
			`{"role":"Role-Matched Syncer","type":"self","conversationId":"sub-unseen-4","state":"idle"},` +
			`{"role":"Silent Worker","type":"self","conversationId":"sub-silent-3","state":"running","stateDetail":"thinking"}]`,
	})
	waitBg("call_sub_single", sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED)
	waitBg("call_sub_role_only", sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED)
	s.mu.Lock()
	if !s.bgTasks["call_sub_silent"].running {
		s.mu.Unlock()
		t.Fatalf("expected call_sub_silent (state:running) to stay RUNNING after partial manage_subagents(list)")
	}
	s.mu.Unlock()

	// 7. Antigravity server restart system message settles remaining running subagents as STOPPED:
	if err := os.WriteFile(filepath.Join(msgsDir, "sys_restart.json"), []byte(`{"sender":"system","hideFromUser":true,"content":"[Notice] All your subagents and background tasks have been stopped due to server restart."}`), 0o644); err != nil {
		t.Fatal(err)
	}
	restartEv := waitBg("call_sub_silent", sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED)
	if restartEv.Text != "server restarted" {
		t.Fatalf("expected summary 'server restarted', got %q", restartEv.Text)
	}
}

func TestAntigravitySubagentInTurnAndEdgeSettlement(t *testing.T) {
	newTestSession := func(t *testing.T, convID string, isResume bool, preCreateBrain bool) (*session, string, string, func(map[string]any)) {
		t.Helper()
		_, gemini, _ := isolateAntigravityEnv(t)
		brainDir := filepath.Join(gemini, "antigravity-cli", "brain", convID)
		msgsDir := filepath.Join(brainDir, ".system_generated", "messages")
		subsDir := filepath.Join(brainDir, ".system_generated", "subagents")
		if preCreateBrain {
			if err := os.MkdirAll(msgsDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(subsDir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		drv := NewDriver("")
		drv.TaskLogPollInterval = time.Hour // drive sync deterministically in unit tests
		s := &session{
			drv:           drv,
			prov:          &Provider{Agent: antigravityAgent("darwin")},
			sessionID:     convID,
			env:           os.Environ(),
			events:        make(chan runtime.Event, 128),
			tools:         map[string]*acpToolState{},
			bgTasks:       map[string]*acpBgTask{},
			terminals:     map[string]*managedTerm{},
			agentTerms:    map[string]*acpAgentTerm{},
			sessionCtx:    ctx,
			sessionCancel: cancel,
			turnCtx:       ctx,
			inPrompt:      true,
			turnSeq:       1,
		}
		s.alive.Store(true)
		if !isResume {
			s.initAntigravitySession(false)
		}
		sendUpdate := func(u map[string]any) {
			t.Helper()
			raw, err := json.Marshal(map[string]any{"update": u})
			if err != nil {
				t.Fatal(err)
			}
			s.handleSessionUpdate(raw)
		}
		return s, subsDir, msgsDir, sendUpdate
	}

	writeJSON := func(t *testing.T, path string, v any) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	launchSubagentNoOutput := func(send func(map[string]any), callID, role, typeName string) {
		send(map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    callID,
			"title":         "invoke_subagent",
			"kind":          "other",
			"status":        "in_progress",
			"rawInput": map[string]any{
				"Role":     role,
				"TypeName": typeName,
				"Prompt":   "Research " + role,
			},
		})
		send(map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    callID,
			"status":        "completed",
		})
	}

	t.Run("lazy_brain_dir_on_new_session_two_batches_in_turn_settle", func(t *testing.T) {
		// Brain dir does NOT exist yet when session/new initializes or when tool_call arrives:
		// newly created subagents/*.json and messages/*.json must NOT be snapshotted as initial stale state.
		s, subsDir, msgsDir, send := newTestSession(t, "conv-sub-lazy-new", false, false)
		type spec struct {
			callID   string
			convID   string
			role     string
			typeName string
			step     int
			reply    string
		}
		batch := []spec{
			{"call_1", "sub-conv-1", "Core Harness Researcher", "research", 10, "Core harness report"},
			{"call_2", "sub-conv-2", "Eval Module Persistence Researcher", "research", 11, "Eval persistence report"},
			{"call_3", "sub-conv-3", "Relay Transport Researcher", "research", 12, "Relay transport report"},
			{"call_4", "sub-conv-4", "Core Harness Researcher", "research", 13, "Core harness batch 1b"},
			{"call_5", "sub-conv-5", "Eval Module Persistence Researcher", "research", 25, "Eval persistence batch 2"},
			{"call_6", "sub-conv-6", "UI Timeline Researcher", "research", 26, "UI timeline report"},
		}
		for _, sp := range batch {
			launchSubagentNoOutput(send, sp.callID, sp.role, sp.typeName)
			writeJSON(t, filepath.Join(subsDir, sp.convID+".json"), map[string]any{
				"conversationId": sp.convID,
				"state":          "SUBAGENT_STATE_ALIVE",
				"spawnStepIndex": sp.step,
				"subagentDescriptor": map[string]any{
					"role":     sp.role,
					"typeName": sp.typeName,
				},
			})
			writeJSON(t, filepath.Join(msgsDir, "msg_"+sp.convID+".json"), map[string]any{
				"sender":  sp.convID,
				"content": sp.reply,
				"renderDetails": map[string]any{
					"messageTitle": fmt.Sprintf("Message from %s (%s)", sp.role, sp.typeName),
				},
				"sourceMetadata": map[string]any{
					"tool": map[string]any{
						"toolCall": map[string]any{"id": "sub_send_" + sp.convID},
					},
				},
			})
		}

		// In-turn completion: promoteOpenBackgroundWork immediately settles all 6 and returns hasAwaited=false.
		evs, hasAwaited := s.promoteOpenBackgroundWork()
		if hasAwaited {
			t.Fatalf("expected hasAwaited=false after all 6 subagents settled, got true")
		}
		settled := map[string]runtime.Event{}
		for _, ev := range evs {
			if ev.Kind == runtime.EventBackgroundTask && ev.BackgroundStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED {
				settled[ev.TaskID] = ev
			}
		}
		if len(settled) != len(batch) {
			t.Fatalf("expected %d settled subagents, got %d: %+v", len(batch), len(settled), evs)
		}
		for _, sp := range batch {
			bg := s.bgTasks[sp.callID]
			if bg == nil || bg.running || bg.agentID != sp.convID {
				t.Fatalf("%s: expected bound to %s and not running, got %+v", sp.callID, sp.convID, bg)
			}
			if ev := settled[sp.callID]; ev.Output != sp.reply {
				t.Fatalf("%s: output=%q, want %q", sp.callID, ev.Output, sp.reply)
			}
		}
	})

	t.Run("message_title_fallback_and_non_subagent_guards", func(t *testing.T) {
		s, _, msgsDir, send := newTestSession(t, "conv-sub-fallback", false, true)
		launchSubagentNoOutput(send, "call_fb_1", "Eval (v2) Researcher", "research")

		// Non-subagent user message with matching title must never settle the subagent.
		writeJSON(t, filepath.Join(msgsDir, "msg_user.json"), map[string]any{
			"sender":  "user",
			"content": "please check",
			"renderDetails": map[string]any{
				"messageTitle": "Message from Eval (v2) Researcher (research)",
			},
		})
		s.mu.Lock()
		if evs := s.syncAntigravityCompletionsLocked(); len(evs) != 0 {
			s.mu.Unlock()
			t.Fatalf("user message must not settle subagent: %+v", evs)
		}
		s.mu.Unlock()

		// Real subagent message with no subagents/*.json binds via messageTitle and settles.
		writeJSON(t, filepath.Join(msgsDir, "msg_sub_1.json"), map[string]any{
			"sender":  "conv-fb-1",
			"content": "v2 findings",
			"renderDetails": map[string]any{
				"messageTitle": "Message from Eval (v2) Researcher (research)",
			},
		})
		s.mu.Lock()
		evs := s.syncAntigravityCompletionsLocked()
		s.mu.Unlock()
		if !slices.ContainsFunc(evs, func(ev runtime.Event) bool {
			return ev.Kind == runtime.EventBackgroundTask && ev.TaskID == "call_fb_1" &&
				ev.BackgroundStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED &&
				ev.Output == "v2 findings"
		}) {
			t.Fatalf("expected call_fb_1 settled via title fallback, got %+v", evs)
		}

		// A second message from the already-settled conv-fb-1 must NOT hijack a new subagent of the same role.
		launchSubagentNoOutput(send, "call_fb_2", "Eval (v2) Researcher", "research")
		writeJSON(t, filepath.Join(msgsDir, "msg_sub_1_followup.json"), map[string]any{
			"sender":  "conv-fb-1",
			"content": "late followup from old subagent",
			"renderDetails": map[string]any{
				"messageTitle": "Message from Eval (v2) Researcher (research)",
			},
		})
		s.mu.Lock()
		evs2 := s.syncAntigravityCompletionsLocked()
		stillRunning := s.bgTasks["call_fb_2"].running
		s.mu.Unlock()
		if len(evs2) != 0 || !stillRunning {
			t.Fatalf("second message from settled conv-fb-1 must not settle call_fb_2: evs=%+v running=%v", evs2, stillRunning)
		}
	})

	t.Run("message_before_subagents_json_rescanned_after_bind", func(t *testing.T) {
		s, subsDir, msgsDir, send := newTestSession(t, "conv-sub-reorder", false, true)
		launchSubagentNoOutput(send, "call_re_1", "Late Metadata Researcher", "research")

		writeJSON(t, filepath.Join(msgsDir, "msg_early.json"), map[string]any{
			"sender":  "conv-re-1",
			"content": "early result",
		})
		s.mu.Lock()
		if evs := s.syncAntigravityCompletionsLocked(); len(evs) != 0 {
			s.mu.Unlock()
			t.Fatalf("expected no match before subagents json exists: %+v", evs)
		}
		s.mu.Unlock()

		writeJSON(t, filepath.Join(subsDir, "conv-re-1.json"), map[string]any{
			"conversationId": "conv-re-1",
			"state":          "SUBAGENT_STATE_ALIVE",
			"spawnStepIndex": 5,
			"subagentDescriptor": map[string]any{
				"role":     "Late Metadata Researcher",
				"typeName": "research",
			},
		})
		s.mu.Lock()
		evs := s.syncAntigravityCompletionsLocked()
		s.mu.Unlock()
		if !slices.ContainsFunc(evs, func(ev runtime.Event) bool {
			return ev.Kind == runtime.EventBackgroundTask && ev.TaskID == "call_re_1" &&
				ev.BackgroundStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED &&
				ev.Output == "early result"
		}) {
			t.Fatalf("expected msg_early.json to settle after subagent binding, got %+v", evs)
		}
	})

	t.Run("subagent_error_message_and_killed_state", func(t *testing.T) {
		s, subsDir, msgsDir, send := newTestSession(t, "conv-sub-err-kill", false, true)
		launchSubagentNoOutput(send, "call_err", "Sandbox Engineer", "self")
		launchSubagentNoOutput(send, "call_kill", "Floating Tables Porter", "self")

		writeJSON(t, filepath.Join(subsDir, "conv-err.json"), map[string]any{
			"conversationId":     "conv-err",
			"state":              "SUBAGENT_STATE_ALIVE",
			"spawnStepIndex":     20,
			"subagentDescriptor": map[string]any{"role": "Sandbox Engineer", "typeName": "self"},
		})
		writeJSON(t, filepath.Join(subsDir, "conv-kill.json"), map[string]any{
			"conversationId":     "conv-kill",
			"state":              "SUBAGENT_STATE_KILLED",
			"spawnStepIndex":     21,
			"subagentDescriptor": map[string]any{"role": "Floating Tables Porter", "typeName": "self"},
		})
		writeJSON(t, filepath.Join(msgsDir, "msg_err.json"), map[string]any{
			"sender": "system",
			"renderDetails": map[string]any{
				"messageTitle": "Error from Sandbox Engineer (self)",
			},
			"content": `The subagent Sandbox Engineer (self) with id "conv-err" encountered an error and has either stopped or failed to start execution: RESOURCE_EXHAUSTED`,
		})

		s.mu.Lock()
		evs := s.syncAntigravityCompletionsLocked()
		s.mu.Unlock()

		var sawErr, sawKill bool
		for _, ev := range evs {
			if ev.Kind != runtime.EventBackgroundTask {
				continue
			}
			if ev.TaskID == "call_err" && ev.BackgroundStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED && ev.ExitCode == 1 {
				sawErr = true
			}
			if ev.TaskID == "call_kill" && ev.BackgroundStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED {
				sawKill = true
			}
		}
		if !sawErr || !sawKill {
			t.Fatalf("expected call_err FAILED and call_kill STOPPED, got evs=%+v", evs)
		}
	})

	t.Run("finish_deferred_prompt_settles_before_turn_completed", func(t *testing.T) {
		s, subsDir, msgsDir, send := newTestSession(t, "conv-sub-deferred", false, true)
		launchSubagentNoOutput(send, "call_def_1", "Deferred Researcher", "research")

		_, hasAwaited := s.promoteOpenBackgroundWork()
		if !hasAwaited {
			t.Fatal("expected hasAwaited=true while subagent is still running")
		}
		s.mu.Lock()
		s.inPrompt = false
		s.awaitingMerge = true
		s.mu.Unlock()

		writeJSON(t, filepath.Join(subsDir, "conv-def-1.json"), map[string]any{
			"conversationId":     "conv-def-1",
			"state":              "SUBAGENT_STATE_ALIVE",
			"spawnStepIndex":     8,
			"subagentDescriptor": map[string]any{"role": "Deferred Researcher", "typeName": "research"},
		})
		writeJSON(t, filepath.Join(msgsDir, "msg_def_1.json"), map[string]any{
			"sender":  "conv-def-1",
			"content": "settled during merge window",
			"renderDetails": map[string]any{
				"messageTitle": "Message from Deferred Researcher (research)",
			},
		})

		s.finishDeferredPrompt()
		close(s.events)
		var bgIdx, turnIdx = -1, -1
		idx := 0
		for ev := range s.events {
			if ev.Kind == runtime.EventBackgroundTask && ev.TaskID == "call_def_1" &&
				ev.BackgroundStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED {
				bgIdx = idx
			}
			if ev.Kind == runtime.EventTurnCompleted {
				turnIdx = idx
			}
			idx++
		}
		if bgIdx < 0 || turnIdx < 0 || bgIdx >= turnIdx {
			t.Fatalf("expected EventBackgroundTask(COMPLETED) before EventTurnCompleted, got bgIdx=%d turnIdx=%d", bgIdx, turnIdx)
		}
	})
}
