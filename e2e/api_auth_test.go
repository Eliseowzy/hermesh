package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime/acp"
)

// TestAPIAuthAgentsEndToEnd verifies that API-authorized Codex and Claude Code
// setups (auth.json API key, custom config.toml model_provider with login-shell
// env_key and custom models, and ~/.claude/settings.json API token with custom
// default model) are recognized as signed in across MachineStatus, CLI
// discovery, SessionService.ListProviders, and end-to-end session execution.
func TestAPIAuthAgentsEndToEnd(t *testing.T) {
	unixOnly(t, "uses POSIX shell stubs and .profile")
	if testing.Short() {
		t.Skip("e2e")
	}

	// Use shortTemp so shell paths never exceed line limits or split on spaces.
	dir, err := os.MkdirTemp(shortTemp, "hm-apiauth-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	home := filepath.Join(dir, "home")
	claudeCfgDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeCfgDir, 0o755); err != nil {
		t.Fatal(err)
	}

	codexModeFile := filepath.Join(dir, "codex-login-mode")
	codexConfigFile := filepath.Join(dir, "codex-config.json")
	codexLogFile := filepath.Join(dir, "codex-threads.log")
	claudeAuthFile := filepath.Join(dir, "claude-auth.json")
	claudeArgsFile := filepath.Join(dir, "claude-args.log")

	if err := os.WriteFile(codexModeFile, []byte("none"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexConfigFile, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudeAuthFile, []byte(`{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	codexBin := filepath.Join(dir, "codex")
	codexScript := fmt.Sprintf(`#!/bin/sh
case "$1" in
--version)
	echo "codex-cli 0.171.0"
	;;
login)
	mode="$(cat %q 2>/dev/null)"
	if [ "$mode" = "auth_json" ]; then
		printf 'API key configured - sk-proj-***e2e\nAuthentication is checked when you send a request.\n' >&2
		exit 0
	fi
	echo "Not logged in" >&2
	exit 1
	;;
*)
	FAKE_CODEX_LOG=%q FAKE_CODEX_CONFIG="$(cat %q)" exec %q "$@"
	;;
esac
`, codexModeFile, codexLogFile, codexConfigFile, filepath.Join(binaries(t), "fakecodex"))
	if err := os.WriteFile(codexBin, []byte(codexScript), 0o755); err != nil {
		t.Fatal(err)
	}

	claudeBin := filepath.Join(dir, "claude")
	claudeScript := fmt.Sprintf(`#!/bin/sh
case "$1" in
--version)
	echo "2.1.330 (Claude Code)"
	exit 0
	;;
auth)
	out="$(cat %q)"
	echo "$out"
	case "$out" in
	*'"loggedIn":true'*) exit 0 ;;
	*) exit 1 ;;
	esac
	;;
esac

model="default"
effort=""
prev=""
for arg in "$@"; do
	if [ "$prev" = "--model" ]; then model="$arg"; fi
	if [ "$prev" = "--effort" ]; then effort="$arg"; fi
	prev="$arg"
done

while IFS= read -r line; do
	case "$line" in
	*'"hermesh-models"'*)
		printf '%%s\n' '{"type":"control_response","response":{"subtype":"success","request_id":"hermesh-models","response":{"models":[{"value":"default","displayName":"Default"},{"value":"opus","displayName":"Opus","supportedEffortLevels":["low","medium","high","xhigh","max"]},{"value":"sonnet","displayName":"Sonnet","supportedEffortLevels":["low","medium","high","xhigh","max"]}]}}}'
		;;
	*'"hermesh-usage"'*)
		printf '%%s\n' '{"type":"control_response","response":{"subtype":"success","request_id":"hermesh-usage","response":{"rate_limits_available":false}}}'
		;;
	*'"hermesh-init"'*)
		printf '%%s\n' "$*" >> %q
		printf '{"type":"system","subtype":"init","session_id":"cl_api_01","model":"%%s"}\n' "$model"
		printf '%%s\n' '{"type":"control_response","response":{"subtype":"success","request_id":"hermesh-init"}}'
		;;
	*'"type":"user"'*)
		printf '{"type":"user","isReplay":true}\n'
		printf '{"type":"assistant","message":{"content":[{"type":"text","text":"claude(%%s/%%s) api ok"}]}}\n' "$model" "$effort"
		printf '%%s\n' '{"type":"result","usage":{"input_tokens":10,"output_tokens":5}}'
		;;
	esac
done
`, claudeAuthFile, claudeArgsFile)
	if err := os.WriteFile(claudeBin, []byte(claudeScript), 0o755); err != nil {
		t.Fatal(err)
	}

	missing := filepath.Join(dir, "not-installed")
	daemonEnv := []string{
		"HOME=" + home,
		"CLAUDE_CONFIG_DIR=" + claudeCfgDir,
		"SHELL=/bin/sh",
		"ENV=",
		"OPENAI_API_KEY=",
		"ANTHROPIC_API_KEY=",
		"ANTHROPIC_AUTH_TOKEN=",
		"HERMESH_CODEX_BIN=" + codexBin,
		"HERMESH_CLAUDE_BIN=" + claudeBin,
	}
	for _, a := range acp.Agents {
		daemonEnv = append(daemonEnv, "HERMESH_"+strings.ToUpper(a.Name)+"_BIN="+missing)
	}

	w := newOwnerMac(t, daemonEnv, &localv1.GrantSpec{Agents: []string{"codex", "claude"}})
	ctx := context.Background()

	machineAgents := func() (string, map[string]*machinev1.AgentStatus, bool) {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil || len(res.Machines) == 0 {
			return "", nil, false
		}
		m := res.Machines[0]
		out := map[string]*machinev1.AgentStatus{}
		checking := false
		for _, a := range m.Status.GetAgents() {
			out[a.Name] = a
			checking = checking || a.Checking
		}
		return m.MachineId, out, !checking && len(out) > 0
	}

	var machineID string
	// 1. Initially signed out: neither Codex nor Claude is ready or listed by CLI.
	eventually(t, 30*time.Second, "initial check finished with both agents signed out", func() bool {
		id, ags, settled := machineAgents()
		if !settled {
			return false
		}
		machineID = id
		cx, cl := ags["codex"], ags["claude"]
		return cx != nil && cx.Available && !cx.LoggedIn && cl != nil && cl.Available && !cl.LoggedIn
	})

	provSnap, err := w.app.sessions.ListProviders(ctx, &sessionv1.ListProvidersRequest{MachineId: machineID})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range provSnap.Providers {
		if (p.InstanceId == "codex" || p.InstanceId == "claude") && p.Authenticated {
			t.Fatalf("expected %s unauthenticated initially, got %+v", p.InstanceId, p)
		}
	}
	if r := w.cli(30*time.Second, "agent", "list", "-o", "json"); r.code != 0 || strings.Contains(r.stdout, `"codex"`) || strings.Contains(r.stdout, `"claude"`) {
		t.Fatalf("expected no usable agents before API auth, got: %s", r.stdout)
	}

	// 2. Codex API key via auth.json (`API key configured - ...` without "Logged in"):
	// Recheck immediately marks Codex signed in, invalidates the SessionService
	// provider cache, exposes Codex to CLI, and selects Codex as default agent.
	if err := os.WriteFile(codexModeFile, []byte("auth_json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := w.app.client.CheckAgents(ctx, &localv1.CheckAgentsRequest{MachineId: machineID}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 20*time.Second, "codex logged in via API key", func() bool {
		_, ags, settled := machineAgents()
		return settled && ags["codex"].GetLoggedIn()
	})

	provSnap, err = w.app.sessions.ListProviders(ctx, &sessionv1.ListProvidersRequest{MachineId: machineID})
	if err != nil {
		t.Fatal(err)
	}
	findProv := func(id string) *sessionv1.ProviderInstance {
		for _, p := range provSnap.Providers {
			if p.InstanceId == id {
				return p
			}
		}
		return nil
	}
	if cxProv := findProv("codex"); cxProv == nil || !cxProv.Authenticated || cxProv.AuthLabel != "Codex API Key" {
		t.Fatalf("expected codex authenticated via Codex API Key immediately after CheckAgents, got %+v", cxProv)
	}
	if r := w.cli(30*time.Second, "agent", "list", "--agent", "codex", "-o", "json"); r.code != 0 || !strings.Contains(r.stdout, `"codex"`) {
		t.Fatalf("codex missing from agent list after API key setup: %+v", r)
	}
	// Starting a session with no --agent automatically picks Codex and completes a turn.
	s1, r1 := w.startSession(60*time.Second, "--wait", "--prompt", "codex api key turn")
	if r1.code != 0 || s1.Status != "idle" || s1.LastFailure != nil {
		t.Fatalf("default session start with Codex API key failed: %d %s %s", r1.code, r1.stdout, r1.stderr)
	}

	// 3. Codex third-party custom model_provider (`Not logged in` from `codex login status`,
	// custom model_provider `crs` requiring `HERMESH_E2E_CRS_KEY` from login shell `.profile`,
	// and custom model `gpt-5.4-crs`).
	if err := os.WriteFile(codexModeFile, []byte("none"), 0o644); err != nil {
		t.Fatal(err)
	}
	customCodexCfg := `{
		"model": "gpt-5.4-crs",
		"model_provider": "crs",
		"model_providers": {
			"crs": {
				"name": "CRS",
				"base_url": "https://crs.example.com/v1",
				"env_key": "HERMESH_E2E_CRS_KEY",
				"requires_openai_auth": false
			}
		}
	}`
	if err := os.WriteFile(codexConfigFile, []byte(customCodexCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := w.app.client.CheckAgents(ctx, &localv1.CheckAgentsRequest{MachineId: machineID}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 20*time.Second, "codex signed out while HERMESH_E2E_CRS_KEY missing", func() bool {
		_, ags, settled := machineAgents()
		return settled && !ags["codex"].GetLoggedIn()
	})

	// User exports HERMESH_E2E_CRS_KEY in ~/.profile and clicks Recheck without restarting hermeshd.
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte("export HERMESH_E2E_CRS_KEY=sk-crs-live-e2e\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := w.app.client.CheckAgents(ctx, &localv1.CheckAgentsRequest{MachineId: machineID}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 20*time.Second, "codex logged in via custom provider + shell CRS_OAI_KEY", func() bool {
		_, ags, settled := machineAgents()
		cx := ags["codex"]
		return settled && cx.GetLoggedIn() && cx.GetOwn().GetModel() == "gpt-5.4-crs" &&
			slices.ContainsFunc(cx.GetModels(), func(m *machinev1.AgentModel) bool { return m.Id == "gpt-5.4-crs" })
	})

	provSnap, err = w.app.sessions.ListProviders(ctx, &sessionv1.ListProvidersRequest{MachineId: machineID})
	if err != nil {
		t.Fatal(err)
	}
	cxProv := findProv("codex")
	if cxProv == nil || !cxProv.Authenticated || cxProv.AuthLabel != "CRS" {
		t.Fatalf("expected CRS authenticated provider snapshot, got %+v", cxProv)
	}
	if !slices.ContainsFunc(cxProv.Models, func(m *sessionv1.ModelCatalogEntry) bool { return m.Slug == "gpt-5.4-crs" && m.IsDefault }) {
		t.Fatalf("expected gpt-5.4-crs marked IsDefault in Codex catalog, got %+v", cxProv.Models)
	}
	// Custom endpoint unlocks AllModels so arbitrary relay models (e.g. deepseek-r1) can run.
	s2, r2 := w.startSession(60*time.Second, "--agent", "codex", "--model", "deepseek-r1", "--wait", "--prompt", "custom relay model turn")
	if r2.code != 0 || s2.Status != "idle" || s2.LastFailure != nil {
		t.Fatalf("custom relay model session failed: %d %s %s", r2.code, r2.stdout, r2.stderr)
	}
	bLog, _ := os.ReadFile(codexLogFile)
	lines := strings.Split(strings.TrimSpace(string(bLog)), "\n")
	var lastCodexStart map[string]any
	_ = json.Unmarshal([]byte(lines[len(lines)-1]), &lastCodexStart)
	if lastCodexStart["model"] != "deepseek-r1" {
		t.Fatalf("expected thread/start model deepseek-r1, got %v", lastCodexStart)
	}

	// 4. Claude Code API mode via ~/.claude/settings.json (ANTHROPIC_AUTH_TOKEN + custom default model glm-5).
	claudeSettings := `{
		"model": "glm-5",
		"effortLevel": "high",
		"env": {
			"ANTHROPIC_AUTH_TOKEN": "sk-zhipu-e2e",
			"ANTHROPIC_BASE_URL": "https://open.bigmodel.cn/api/anthropic"
		}
	}`
	if err := os.WriteFile(filepath.Join(claudeCfgDir, "settings.json"), []byte(claudeSettings), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudeAuthFile, []byte(`{"loggedIn":true,"authMethod":"oauth_token","apiProvider":"firstParty"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := w.app.client.CheckAgents(ctx, &localv1.CheckAgentsRequest{MachineId: machineID}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 20*time.Second, "claude logged in with Own model glm-5", func() bool {
		_, ags, settled := machineAgents()
		cl := ags["claude"]
		return settled && cl.GetLoggedIn() && cl.GetOwn().GetModel() == "glm-5" && cl.GetOwn().GetEffort() == "high"
	})

	provSnap, err = w.app.sessions.ListProviders(ctx, &sessionv1.ListProvidersRequest{MachineId: machineID})
	if err != nil {
		t.Fatal(err)
	}
	clProv := findProv("claude")
	if clProv == nil || !clProv.Authenticated || clProv.AuthLabel != "ANTHROPIC_AUTH_TOKEN" {
		t.Fatalf("expected claude authenticated with ANTHROPIC_AUTH_TOKEN, got %+v", clProv)
	}
	if !slices.ContainsFunc(clProv.Models, func(m *sessionv1.ModelCatalogEntry) bool { return m.Slug == "glm-5" && m.IsDefault }) {
		t.Fatalf("expected glm-5 marked IsDefault in Claude catalog, got %+v", clProv.Models)
	}

	s3, r3 := w.startSession(60*time.Second, "--agent", "claude", "--wait", "--prompt", "claude api turn")
	if r3.code != 0 || s3.Status != "idle" || s3.LastFailure != nil || !strings.Contains(s3.Result, "claude(glm-5/high) api ok") {
		t.Fatalf("claude API session failed: %d %+v\n%s\n%s", r3.code, s3, r3.stdout, r3.stderr)
	}
	cArgs, _ := os.ReadFile(claudeArgsFile)
	if !strings.Contains(string(cArgs), "--model glm-5") || !strings.Contains(string(cArgs), "--effort high") {
		t.Fatalf("expected claude launched with --model glm-5 --effort high, got: %s", cArgs)
	}
}

// TestACPAPIAuthAgentsEndToEnd verifies ACP API-key and headless setups end-to-end:
//   - Grok (`grok`) selecting `xai.api_key` over `cached_token` when XAI_API_KEY is exported
//   - Qwen Code (`qwen`) selecting `openai` when DASHSCOPE_API_KEY is exported
//   - Cursor (`cursor-agent`) skipping browser `cursor_login` on headless machines when CURSOR_API_KEY is exported
//   - OpenCode (`opencode`) refreshing its cached 24h model list immediately on CheckAgents after config edits
//   - SessionService.ListProviders reporting Authenticated=false while signed out and Authenticated=true once configured
func TestACPAPIAuthAgentsEndToEnd(t *testing.T) {
	unixOnly(t, "uses POSIX shell stubs and .profile")
	if testing.Short() {
		t.Skip("e2e")
	}

	for _, k := range []string{"XAI_API_KEY", "DASHSCOPE_API_KEY", "OPENAI_API_KEY", "QWEN_API_KEY", "CURSOR_API_KEY", "CURSOR_AUTH_TOKEN"} {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}

	dir, err := os.MkdirTemp(shortTemp, "hm-acp-api-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeBin := filepath.Join(binaries(t), "fakeacp")

	writeStub := func(name, extraEnv string) string {
		p := filepath.Join(dir, name)
		script := fmt.Sprintf("#!/bin/sh\n%s exec %q \"$@\"\n", extraEnv, fakeBin)
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}

	grokBin := writeStub("grok", fmt.Sprintf(
		"FAKE_ACP_STATE=%q FAKE_ACP_OPTIONS=1 FAKE_ACP_MODELS=grok-4 FAKE_ACP_OFFERED_AUTH=cached_token,xai.api_key FAKE_ACP_AUTH=xai.api_key",
		filepath.Join(dir, "state-grok"),
	))
	qwenBin := writeStub("qwen", fmt.Sprintf(
		"FAKE_ACP_STATE=%q FAKE_ACP_OPTIONS=1 FAKE_ACP_MODELS=qwen3-coder-plus FAKE_ACP_OFFERED_AUTH=qwen-oauth,openai FAKE_ACP_AUTH=openai",
		filepath.Join(dir, "state-qwen"),
	))
	cursorBin := writeStub("cursor-agent", fmt.Sprintf(
		"FAKE_ACP_STATE=%q FAKE_ACP_OPTIONS=1 FAKE_ACP_MODELS=cursor-fast FAKE_ACP_OFFERED_AUTH=cursor_login FAKE_ACP_AUTH=cursor_login FAKE_ACP_HEADLESS_NO_BROWSER=1 FAKE_ACP_PREAUTH_ENV=CURSOR_API_KEY",
		filepath.Join(dir, "state-cursor"),
	))
	opencodeCfg := filepath.Join(dir, "opencode-models.json")
	if err := os.WriteFile(opencodeCfg, []byte(`[{"id":"model","category":"model","type":"select","currentValue":"free-default","options":[{"value":"free-default","name":"Free Default"}]}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	opencodeBin := writeStub("opencode", fmt.Sprintf(
		"FAKE_ACP_STATE=%q FAKE_ACP_OPTIONS=1 FAKE_ACP_CONFIG_FILE=%q",
		filepath.Join(dir, "state-opencode"), opencodeCfg,
	))

	missing := filepath.Join(dir, "not-installed")
	daemonEnv := []string{
		"HOME=" + home,
		"SHELL=/bin/sh",
		"ENV=",
		"HERMESH_CODEX_BIN=" + missing,
		"HERMESH_CLAUDE_BIN=" + missing,
		"HERMESH_GROK_BIN=" + grokBin,
		"HERMESH_QWEN_BIN=" + qwenBin,
		"HERMESH_CURSOR_BIN=" + cursorBin,
		"HERMESH_OPENCODE_BIN=" + opencodeBin,
	}
	for _, a := range acp.Agents {
		switch a.Name {
		case "grok", "qwen", "cursor", "opencode":
		default:
			daemonEnv = append(daemonEnv, "HERMESH_"+strings.ToUpper(a.Name)+"_BIN="+missing)
		}
	}

	w := newOwnerMac(t, daemonEnv, &localv1.GrantSpec{Agents: []string{"grok", "qwen", "cursor", "opencode"}})
	ctx := context.Background()

	machineAgents := func() (string, map[string]*machinev1.AgentStatus, bool) {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil || len(res.Machines) == 0 {
			return "", nil, false
		}
		m := res.Machines[0]
		out := map[string]*machinev1.AgentStatus{}
		checking := false
		for _, a := range m.Status.GetAgents() {
			out[a.Name] = a
			checking = checking || a.Checking
		}
		return m.MachineId, out, !checking && len(out) >= 4
	}

	var machineID string
	// 1. Before API keys are exported: grok, qwen, and headless cursor are signed out,
	// and ListProviders accurately reports Authenticated=false for all three.
	eventually(t, 30*time.Second, "initial ACP check finished", func() bool {
		id, ags, settled := machineAgents()
		if !settled {
			return false
		}
		machineID = id
		return !ags["grok"].GetLoggedIn() && !ags["qwen"].GetLoggedIn() && !ags["cursor"].GetLoggedIn() &&
			ags["opencode"].GetLoggedIn() && ags["opencode"].GetOwn().GetModel() == "free-default"
	})

	provSnap, err := w.app.sessions.ListProviders(ctx, &sessionv1.ListProvidersRequest{MachineId: machineID})
	if err != nil {
		t.Fatal(err)
	}
	provMap := map[string]*sessionv1.ProviderInstance{}
	for _, p := range provSnap.Providers {
		provMap[p.InstanceId] = p
	}
	for _, id := range []string{"grok", "qwen", "cursor"} {
		if provMap[id] == nil || provMap[id].Authenticated {
			t.Fatalf("expected %s Authenticated=false before API keys, got %+v", id, provMap[id])
		}
	}

	// 2. Export API keys in ~/.profile AND add a custom model to opencode's config, then Recheck.
	profile := strings.Join([]string{
		"export XAI_API_KEY=xai-e2e-live",
		"export DASHSCOPE_API_KEY=sk-dashscope-e2e",
		"export CURSOR_API_KEY=crsr-headless-e2e",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte(profile), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(opencodeCfg, []byte(`[{"id":"model","category":"model","type":"select","currentValue":"deepseek-v3-api","options":[{"value":"deepseek-v3-api","name":"DeepSeek V3 API"}]}]`), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := w.app.client.CheckAgents(ctx, &localv1.CheckAgentsRequest{MachineId: machineID}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 30*time.Second, "all ACP API agents signed in and opencode model cache refreshed", func() bool {
		_, ags, settled := machineAgents()
		return settled &&
			ags["grok"].GetLoggedIn() &&
			ags["qwen"].GetLoggedIn() &&
			ags["cursor"].GetLoggedIn() &&
			ags["opencode"].GetOwn().GetModel() == "deepseek-v3-api"
	})

	provSnap, err = w.app.sessions.ListProviders(ctx, &sessionv1.ListProvidersRequest{MachineId: machineID})
	if err != nil {
		t.Fatal(err)
	}
	provMap = map[string]*sessionv1.ProviderInstance{}
	for _, p := range provSnap.Providers {
		provMap[p.InstanceId] = p
	}
	for _, id := range []string{"grok", "qwen", "cursor", "opencode"} {
		if provMap[id] == nil || !provMap[id].Authenticated {
			t.Fatalf("expected %s Authenticated=true after API keys + CheckAgents, got %+v", id, provMap[id])
		}
	}
	if !slices.ContainsFunc(provMap["opencode"].Models, func(m *sessionv1.ModelCatalogEntry) bool { return m.Slug == "deepseek-v3-api" && m.IsDefault }) {
		t.Fatalf("expected deepseek-v3-api refreshed in opencode catalog, got %+v", provMap["opencode"].Models)
	}

	// 3. Run real ACP sessions end-to-end for grok, qwen, and headless cursor!
	for _, agentName := range []string{"grok", "qwen", "cursor"} {
		want := "say " + agentName + " api e2e ok"
		s, r := w.startSession(60*time.Second, "--agent", agentName, "--wait", "--prompt", want)
		if r.code != 0 || s.Status != "idle" || s.LastFailure != nil || !strings.Contains(s.Result, agentName+" api e2e ok") {
			t.Fatalf("%s session failed: code=%d s=%+v out=%s err=%s", agentName, r.code, s, r.stdout, r.stderr)
		}
	}
}
