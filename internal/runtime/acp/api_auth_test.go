package acp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/shellenv"
)

func isolateACPAPIEnv(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ENV", "")
	for _, k := range append(slices_clone(acpContextVars), acpSecretVars...) {
		if k != "HOME" && k != "USERPROFILE" {
			t.Setenv(k, "")
		}
	}
	for _, k := range []string{
		"FAKE_ACP_OPTIONS", "FAKE_ACP_CONFIG", "FAKE_ACP_MODELS", "FAKE_ACP_EFFORTS",
		"FAKE_ACP_CLOSE", "FAKE_ACP_LEGACY", "FAKE_ACP_AUTH", "FAKE_ACP_OFFERED_AUTH",
		"FAKE_ACP_PREAUTH_ENV", "FAKE_ACP_HEADLESS_NO_BROWSER", "FAKE_ACP_OPTIONS_ERROR",
		"FAKE_ACP_CONFIG_FILE",
	} {
		t.Setenv(k, "")
	}
	t.Setenv("FAKE_ACP_STATE", t.TempDir())
	shellenv.Reset()
	t.Cleanup(shellenv.Reset)
}

func slices_clone(in []string) []string {
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func TestGrokAPIKeyOverridesCachedToken(t *testing.T) {
	isolateACPAPIEnv(t)
	t.Setenv("FAKE_ACP_OPTIONS", "1")
	t.Setenv("FAKE_ACP_MODELS", "grok-4,grok-4-mini")
	t.Setenv("FAKE_ACP_OFFERED_AUTH", "cached_token,xai.api_key")
	t.Setenv("FAKE_ACP_AUTH", "xai.api_key")

	ag, _ := AgentByName("grok")
	drv := NewDriver(os.Getenv("PATH"))
	p := &Provider{Agent: ag, PathEnv: os.Getenv("PATH"), Binary: fakeBin, drv: drv}
	drv.RegisterProvider(p)
	cfg := &sessionv1.ProviderInstanceConfig{InstanceId: "grok", Driver: "acp", AcpFlavor: "grok", BinaryPath: fakeBin, Enabled: true}
	ctx := context.Background()

	// Without XAI_API_KEY, grok tries cached_token and fails (-32000).
	infoOut := p.Discover(ctx)
	if !infoOut.Available || infoOut.LoggedIn || infoOut.ModelsState != runtime.ModelsAuthRequired {
		t.Fatalf("grok without XAI_API_KEY Discover = %+v", infoOut)
	}
	if pr := drv.Probe(ctx, cfg, ""); pr.Authenticated {
		t.Fatalf("grok without XAI_API_KEY Probe should be unauthenticated: %+v", pr)
	}

	// With XAI_API_KEY, selectAuthMethod chooses xai.api_key over cached_token.
	t.Setenv("XAI_API_KEY", "xai-live-key")
	infoIn := p.Discover(ctx)
	if !infoIn.LoggedIn || infoIn.ModelsState != runtime.ModelsKnown || modelsText(infoIn.Models) != "grok-4(GROK-4) grok-4-mini(GROK-4-MINI)" {
		t.Fatalf("grok with XAI_API_KEY Discover = %+v", infoIn)
	}
	if pr := drv.Probe(ctx, cfg, ""); !pr.Authenticated {
		t.Fatalf("grok with XAI_API_KEY Probe = %+v", pr)
	}
	evs, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir(), Instance: cfg}, "say grok api ok")
	if err != nil {
		t.Fatalf("grok runtime turn failed: %v", err)
	}
	var got string
	for _, ev := range evs {
		if ev.Kind == runtime.EventAssistantMessage {
			got = ev.Text
		}
	}
	if got != "grok api ok" {
		t.Fatalf("grok reply = %q, evs = %+v", got, evs)
	}
}

func TestQwenDashScopeAndOpenAIAPIKeySelection(t *testing.T) {
	isolateACPAPIEnv(t)
	t.Setenv("FAKE_ACP_OPTIONS", "1")
	t.Setenv("FAKE_ACP_MODELS", "qwen3-coder-plus")
	t.Setenv("FAKE_ACP_OFFERED_AUTH", "qwen-oauth,openai")
	t.Setenv("FAKE_ACP_AUTH", "openai")

	ag, _ := AgentByName("qwen")
	drv := NewDriver(os.Getenv("PATH"))
	p := &Provider{Agent: ag, PathEnv: os.Getenv("PATH"), Binary: fakeBin, drv: drv}
	drv.RegisterProvider(p)
	cfg := &sessionv1.ProviderInstanceConfig{InstanceId: "qwen", Driver: "acp", AcpFlavor: "qwen", BinaryPath: fakeBin, Enabled: true}
	ctx := context.Background()

	if info := p.Discover(ctx); info.LoggedIn || info.ModelsState != runtime.ModelsAuthRequired {
		t.Fatalf("qwen signed out Discover = %+v", info)
	}
	if pr := drv.Probe(ctx, cfg, ""); pr.Authenticated {
		t.Fatalf("qwen signed out Probe = %+v", pr)
	}

	t.Setenv("DASHSCOPE_API_KEY", "sk-dashscope-test")
	info := p.Discover(ctx)
	if !info.LoggedIn || info.ModelsState != runtime.ModelsKnown || modelsText(info.Models) != "qwen3-coder-plus(QWEN3-CODER-PLUS)" {
		t.Fatalf("qwen with DASHSCOPE_API_KEY Discover = %+v", info)
	}
	if pr := drv.Probe(ctx, cfg, ""); !pr.Authenticated {
		t.Fatalf("qwen with DASHSCOPE_API_KEY Probe = %+v", pr)
	}
	if _, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir(), Instance: cfg}, "say qwen api ok"); err != nil {
		t.Fatalf("qwen runtime turn failed: %v", err)
	}
}

func TestCursorHeadlessAPIKeySkipsBrowserLogin(t *testing.T) {
	isolateACPAPIEnv(t)
	t.Setenv("FAKE_ACP_OPTIONS", "1")
	t.Setenv("FAKE_ACP_MODELS", "claude-4.5-sonnet")
	t.Setenv("FAKE_ACP_OFFERED_AUTH", "cursor_login")
	t.Setenv("FAKE_ACP_AUTH", "cursor_login")
	t.Setenv("FAKE_ACP_HEADLESS_NO_BROWSER", "1")
	t.Setenv("FAKE_ACP_PREAUTH_ENV", "CURSOR_API_KEY")

	ag, _ := AgentByName("cursor")
	drv := NewDriver(os.Getenv("PATH"))
	p := &Provider{Agent: ag, PathEnv: os.Getenv("PATH"), Binary: fakeBin, drv: drv}
	drv.RegisterProvider(p)
	cfg := &sessionv1.ProviderInstanceConfig{InstanceId: "cursor", Driver: "acp", AcpFlavor: "cursor", BinaryPath: fakeBin, Enabled: true}
	ctx := context.Background()

	// Headless without CURSOR_API_KEY fails cursor_login browser flow.
	if info := p.Discover(ctx); info.LoggedIn || info.ModelsState != runtime.ModelsAuthRequired {
		t.Fatalf("headless cursor without CURSOR_API_KEY Discover = %+v", info)
	}
	if pr := drv.Probe(ctx, cfg, ""); pr.Authenticated {
		t.Fatalf("headless cursor without CURSOR_API_KEY Probe = %+v", pr)
	}

	// Setting CURSOR_API_KEY skips cursor_login and runs headless cleanly.
	t.Setenv("CURSOR_API_KEY", "crsr_headless_test")
	info := p.Discover(ctx)
	if !info.LoggedIn || info.ModelsState != runtime.ModelsKnown {
		t.Fatalf("headless cursor with CURSOR_API_KEY Discover = %+v", info)
	}
	if pr := drv.Probe(ctx, cfg, ""); !pr.Authenticated {
		t.Fatalf("headless cursor with CURSOR_API_KEY Probe = %+v", pr)
	}
	if _, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir(), Instance: cfg}, "say cursor headless ok"); err != nil {
		t.Fatalf("headless cursor runtime turn failed: %v", err)
	}
}

func TestGeminiSelectAuthMethodAndAntigravityIsolation(t *testing.T) {
	methods := []acpAuthMethod{{ID: "oauth-personal"}, {ID: "gemini-api-key"}, {ID: "vertex-ai"}}
	if got := selectAuthMethod("gemini", nil, methods, []string{"GEMINI_API_KEY=AIza-test"}); got != "gemini-api-key" {
		t.Fatalf("gemini API key method = %q, want gemini-api-key", got)
	}
	if got := selectAuthMethod("gemini", nil, methods, []string{"GOOGLE_GENAI_USE_VERTEXAI=true"}); got != "vertex-ai" {
		t.Fatalf("gemini vertex method = %q, want vertex-ai", got)
	}
	if got := selectAuthMethod("antigravity", nil, methods, []string{"GEMINI_API_KEY=AIza-test"}); got != "" {
		t.Fatalf("antigravity must not auto-authenticate via gemini rule, got %q", got)
	}
}

func TestModelCacheRefreshesOnAPIKeyChangeAndResetCache(t *testing.T) {
	isolateACPAPIEnv(t)
	cfgFile := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgFile, []byte(`[{"id":"model","category":"model","type":"select","currentValue":"free-m","options":[{"value":"free-m","name":"Free"}]}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_ACP_OPTIONS", "1")
	t.Setenv("FAKE_ACP_CONFIG_FILE", cfgFile)

	ag, _ := AgentByName("opencode")
	p := &Provider{Agent: ag, PathEnv: os.Getenv("PATH"), Binary: fakeBin}
	ctx := context.Background()

	first := p.Discover(ctx)
	if modelsText(first.Models) != "free-m(Free)" {
		t.Fatalf("first models = %q", modelsText(first.Models))
	}

	// Update config file on disk; 24h cache holds until either an API key env var changes or ResetCache is called.
	if err := os.WriteFile(cfgFile, []byte(`[{"id":"model","category":"model","type":"select","currentValue":"kimi-k2","options":[{"value":"kimi-k2","name":"Kimi K2"}]}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if cached := p.Discover(ctx); modelsText(cached.Models) != "free-m(Free)" {
		t.Fatalf("expected cached models before key change or ResetCache, got %q", modelsText(cached.Models))
	}

	// 1. ResetCache (called by CheckAgents(force=true)) refreshes immediately.
	p.ResetCache()
	afterReset := p.Discover(ctx)
	if modelsText(afterReset.Models) != "kimi-k2(Kimi K2)" {
		t.Fatalf("after ResetCache models = %q", modelsText(afterReset.Models))
	}

	// 2. Changing a non-Google API key (e.g. KIMI_API_KEY) invalidates modelContext automatically.
	if err := os.WriteFile(cfgFile, []byte(`[{"id":"model","category":"model","type":"select","currentValue":"deepseek-v3","options":[{"value":"deepseek-v3","name":"DeepSeek V3"}]}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KIMI_API_KEY", strings.Repeat("k", 16))
	afterKey := p.Discover(ctx)
	if modelsText(afterKey.Models) != "deepseek-v3(DeepSeek V3)" {
		t.Fatalf("after KIMI_API_KEY change models = %q", modelsText(afterKey.Models))
	}
}

func TestMiniMaxAPIKeyAuthSelection(t *testing.T) {
	isolateACPAPIEnv(t)
	// mcode acp omits authMethods in initialize when clientCapabilities.auth.terminal is unset,
	// yet requires authenticate(minimax-code-api-key[-global]) to activate MCODE_PROVIDER_API_KEY.
	t.Setenv("FAKE_ACP_CONFIG", "1")
	t.Setenv("FAKE_ACP_MODELS", "m:minimax:MiniMax-M3.1-Flash:v:thinking")
	t.Setenv("FAKE_ACP_AUTH", "minimax-code-api-key")

	ag, ok := AgentByName("minimax")
	if !ok || ag.Command != "mcode" {
		t.Fatalf("AgentByName(minimax) = %+v, %v", ag, ok)
	}
	drv := NewDriver(os.Getenv("PATH"))
	p := &Provider{Agent: ag, PathEnv: os.Getenv("PATH"), Binary: fakeBin, drv: drv}
	drv.RegisterProvider(p)
	cfg := &sessionv1.ProviderInstanceConfig{InstanceId: "minimax", Driver: "acp", AcpFlavor: "minimax", BinaryPath: fakeBin, Enabled: true}
	ctx := context.Background()

	// Without MCODE_PROVIDER_API_KEY and signed out, Discover sees -32000 AuthRequired.
	if info := p.Discover(ctx); info.LoggedIn || info.ModelsState != runtime.ModelsAuthRequired {
		t.Fatalf("minimax signed out Discover = %+v", info)
	}

	// With MCODE_PROVIDER_API_KEY, CN region selects minimax-code-api-key.
	t.Setenv("MCODE_PROVIDER_API_KEY", "sk-mcode-cn-test")
	info := p.Discover(ctx)
	if !info.LoggedIn || info.ModelsState != runtime.ModelsKnown || len(info.Models) != 1 {
		t.Fatalf("minimax CN Discover = %+v", info)
	}

	// With MAVIS_REGION=global, selectAuthMethod switches to minimax-code-api-key-global and invalidates modelContext.
	t.Setenv("FAKE_ACP_AUTH", "minimax-code-api-key-global")
	t.Setenv("MAVIS_REGION", "global")
	infoGlobal := p.Discover(ctx)
	if !infoGlobal.LoggedIn || infoGlobal.ModelsState != runtime.ModelsKnown {
		t.Fatalf("minimax global Discover = %+v", infoGlobal)
	}
	evs, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir(), Instance: cfg}, "say minimax ready")
	if err != nil {
		t.Fatalf("minimax runtime turn failed: %v", err)
	}
	var got string
	for _, ev := range evs {
		if ev.Kind == runtime.EventAssistantMessage {
			got = ev.Text
		}
	}
	if got != "minimax ready" {
		t.Fatalf("minimax reply = %q, evs = %+v", got, evs)
	}
}
