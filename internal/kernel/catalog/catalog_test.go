package catalog

import (
	"context"
	"slices"
	"testing"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

func slugs(inst *sessionv1.ProviderInstance) []string {
	var out []string
	for _, m := range inst.Models {
		out = append(out, m.Slug)
	}
	return out
}

func TestResolveInstanceOffersTheAgentsOwnModels(t *testing.T) {
	live := map[string][]runtime.Model{
		"claude":      {{ID: "opus", Name: "Opus", Efforts: []string{"low", "medium", "high", "max"}}, {ID: "haiku", Name: "Haiku"}},
		"antigravity": {{ID: "small", Name: "SMALL", Efforts: []string{"low", "high"}}, {ID: "large", Name: "LARGE", Efforts: []string{"low", "high", "xhigh"}}},
	}
	s := NewService(nil, func(_ context.Context, agent string, _ bool) ([]runtime.Model, runtime.Settings, bool) {
		ms, ok := live[agent]
		def := runtime.Settings{}
		if agent == "antigravity" {
			def = runtime.Settings{Model: "large", Effort: "xhigh"}
		}
		return ms, def, ok
	})
	ctx := context.Background()

	cl := s.ResolveInstance(ctx, &sessionv1.ProviderInstanceConfig{InstanceId: "claude", Driver: "claude", CustomModels: []string{"my-model"}}, "", true)
	if got := slugs(cl); !slices.Equal(got, []string{"opus", "haiku", "my-model"}) {
		t.Fatalf("claude models = %v", got)
	}
	opus := cl.Models[0]
	if len(opus.OptionDescriptors) != 1 || opus.OptionDescriptors[0].Id != "reasoningEffort" || opus.OptionDescriptors[0].Role != "reasoning" ||
		opus.OptionDescriptors[0].CurrentValue.GetStringValue() != "medium" || len(opus.OptionDescriptors[0].Choices) != 4 {
		t.Fatalf("opus reasoning = %v", opus.OptionDescriptors)
	}
	if len(cl.Models[1].OptionDescriptors) != 0 || slices.ContainsFunc(cl.Models, func(m *sessionv1.ModelCatalogEntry) bool { return m.IsDefault }) {
		t.Fatalf("haiku takes no effort and no model is the default: %v", cl.Models)
	}

	ag := s.ResolveInstance(ctx, &sessionv1.ProviderInstanceConfig{InstanceId: "antigravity", Driver: "acp", AcpFlavor: "antigravity"}, "", true)
	if got := slugs(ag); !slices.Equal(got, []string{"small", "large"}) {
		t.Fatalf("antigravity models = %v", got)
	}
	large := ag.Models[1]
	if !large.IsDefault || ag.Models[0].IsDefault || large.OptionDescriptors[0].Id != "thought_level" || large.OptionDescriptors[0].CurrentValue.GetStringValue() != "xhigh" {
		t.Fatalf("the machine's default (large, xhigh): %v", ag.Models)
	}
	if ag.Models[0].OptionDescriptors[0].CurrentValue.GetStringValue() != "low" {
		t.Fatalf("small's effort = %v", ag.Models[0].OptionDescriptors[0].CurrentValue)
	}

	cx := s.ResolveInstance(ctx, &sessionv1.ProviderInstanceConfig{InstanceId: "codex", Driver: "codex"}, "", true)
	if got, want := slugs(cx), []string{"gpt-5.4", "gpt-5.3-codex", "gpt-5.4-mini"}; !slices.Equal(got, want) {
		t.Fatalf("codex could not tell: the manifest's %v, got %v", want, got)
	}
}

type stubHerDriver struct {
	runtime.Driver
	on     bool
	models []*sessionv1.ModelCatalogEntry
}

func (d *stubHerDriver) Capabilities(string) *sessionv1.ProviderCapabilities {
	return &sessionv1.ProviderCapabilities{NativeResume: true}
}

func (d *stubHerDriver) Probe(context.Context, *sessionv1.ProviderInstanceConfig, string) runtime.ProbeResult {
	if !d.on {
		return runtime.ProbeResult{Installed: false, Compatibility: sessionv1.CompatibilityStatus_COMPATIBILITY_STATUS_UNSUPPORTED}
	}
	return runtime.ProbeResult{Installed: true, Authenticated: len(d.models) > 0, Compatibility: sessionv1.CompatibilityStatus_COMPATIBILITY_STATUS_SUPPORTED, Models: d.models}
}

func TestResolveHerUsesLiveModelsWithoutStaleCache(t *testing.T) {
	drv := &stubHerDriver{}
	s := NewService(map[string]runtime.Driver{"her": drv}, nil)
	cfg := &sessionv1.ProviderInstanceConfig{InstanceId: "her", Driver: "her", DisplayName: "Her", Enabled: true}
	ctx := context.Background()

	off := s.ResolveInstance(ctx, cfg, "", false)
	if off.Installed || len(off.Models) != 0 {
		t.Fatalf("Her off: installed=%v models=%v", off.Installed, slugs(off))
	}

	drv.on = true
	drv.models = []*sessionv1.ModelCatalogEntry{{Slug: "mock/default", Name: "Mock", IsDefault: true}}
	on := s.ResolveInstance(ctx, cfg, "", false)
	if !on.Installed || !slices.Equal(slugs(on), []string{"mock/default"}) {
		t.Fatalf("Her on without explicit refresh: installed=%v models=%v", on.Installed, slugs(on))
	}
}

type stubAuthDriver struct {
	runtime.Driver
	authed bool
	label  string
}

func (d *stubAuthDriver) Capabilities(string) *sessionv1.ProviderCapabilities {
	return &sessionv1.ProviderCapabilities{NativeResume: true}
}

func (d *stubAuthDriver) Probe(context.Context, *sessionv1.ProviderInstanceConfig, string) runtime.ProbeResult {
	return runtime.ProbeResult{
		Installed:     true,
		Authenticated: d.authed,
		AuthLabel:     d.label,
		Compatibility: sessionv1.CompatibilityStatus_COMPATIBILITY_STATUS_SUPPORTED,
	}
}

func TestInvalidateRefreshesCachedAuthState(t *testing.T) {
	drv := &stubAuthDriver{}
	s := NewService(map[string]runtime.Driver{"codex": drv}, nil)
	cfg := &sessionv1.ProviderInstanceConfig{InstanceId: "codex", Driver: "codex", DisplayName: "Codex", Enabled: true}
	ctx := context.Background()

	first := s.ResolveInstance(ctx, cfg, "", false)
	if first.Authenticated {
		t.Fatal("expected unauthenticated before API key is configured")
	}
	drv.authed = true
	drv.label = "Codex API Key"
	if cached := s.ResolveInstance(ctx, cfg, "", false); cached.Authenticated {
		t.Fatal("expected cached snapshot before Invalidate")
	}
	s.Invalidate()
	fresh := s.ResolveInstance(ctx, cfg, "", false)
	if !fresh.Authenticated || fresh.AuthLabel != "Codex API Key" {
		t.Fatalf("after Invalidate: authenticated=%v label=%q", fresh.Authenticated, fresh.AuthLabel)
	}
}

type stubACPDriver struct {
	runtime.Driver
	installed bool
}

func (d *stubACPDriver) Capabilities(string) *sessionv1.ProviderCapabilities {
	return &sessionv1.ProviderCapabilities{NativeResume: true}
}

func (d *stubACPDriver) Probe(context.Context, *sessionv1.ProviderInstanceConfig, string) runtime.ProbeResult {
	if !d.installed {
		return runtime.ProbeResult{Installed: false, Compatibility: sessionv1.CompatibilityStatus_COMPATIBILITY_STATUS_UNSUPPORTED}
	}
	// Mirrors acp.Driver.Probe: `--version` succeeds even before the user signs in.
	return runtime.ProbeResult{Installed: true, Authenticated: true, Version: "1.1.100", Compatibility: sessionv1.CompatibilityStatus_COMPATIBILITY_STATUS_SUPPORTED}
}

func TestResolveInstanceReflectsAgentAuthAndInvalidation(t *testing.T) {
	drv := &stubACPDriver{}
	var loggedIn, authKnown bool
	var models []runtime.Model
	s := NewService(map[string]runtime.Driver{"acp": drv}, func(_ context.Context, agent string, _ bool) ([]runtime.Model, runtime.Settings, bool) {
		if agent != "qoder" || len(models) == 0 {
			return nil, runtime.Settings{}, false
		}
		return models, runtime.Settings{Model: "auto"}, true
	})
	s.SetAgentAuth(func(_ context.Context, agent string, _ bool) (bool, bool) {
		if agent != "qoder" || !authKnown {
			return false, false
		}
		return loggedIn, true
	})
	cfg := &sessionv1.ProviderInstanceConfig{InstanceId: "qoder", Driver: "acp", AcpFlavor: "qoder", DisplayName: "Qoder", Enabled: true}
	ctx := context.Background()

	// Warm the 5-minute catalog cache before qodercli is installed.
	before := s.ResolveInstance(ctx, cfg, "", false)
	if before.Installed || before.Authenticated || len(before.Models) != 0 {
		t.Fatalf("before install: %+v", before)
	}

	// Installed via Hermesh, not signed in yet: Invalidate evicts the 5-minute cache
	// and AgentAuth overrides acp.Driver.Probe's `--version` Authenticated=true.
	drv.installed = true
	authKnown, loggedIn = true, false
	s.Invalidate("qoder")
	unsigned := s.ResolveInstance(ctx, cfg, "", false)
	if !unsigned.Installed || unsigned.Authenticated || len(unsigned.Models) != 0 {
		t.Fatalf("installed but unsigned: installed=%v auth=%v models=%v", unsigned.Installed, unsigned.Authenticated, slugs(unsigned))
	}

	// User completes login and discovery learns Qoder's models: Invalidate makes
	// ListProviders(refresh=false) serve the new models immediately.
	loggedIn = true
	models = []runtime.Model{{ID: "auto", Name: "Auto"}, {ID: "qwen3", Name: "Qwen3 Coder"}}
	s.Invalidate("qoder")
	ready := s.ResolveInstance(ctx, cfg, "", false)
	if !ready.Installed || !ready.Authenticated || !slices.Equal(slugs(ready), []string{"auto", "qwen3"}) || !ready.Models[0].IsDefault {
		t.Fatalf("after login: installed=%v auth=%v models=%v", ready.Installed, ready.Authenticated, ready.Models)
	}
}

func TestResolveInstanceRefreshRediscoversModels(t *testing.T) {
	var refreshCalls []bool
	models := []runtime.Model{{ID: "gpt-5.4", Name: "GPT-5.4"}}
	s := NewService(nil, func(_ context.Context, agent string, refresh bool) ([]runtime.Model, runtime.Settings, bool) {
		refreshCalls = append(refreshCalls, refresh)
		if agent != "codex" {
			return nil, runtime.Settings{}, false
		}
		return slices.Clone(models), runtime.Settings{Model: models[0].ID}, true
	})
	cfg := &sessionv1.ProviderInstanceConfig{InstanceId: "codex", Driver: "codex", DisplayName: "Codex", Enabled: true}
	ctx := context.Background()

	first := s.ResolveInstance(ctx, cfg, "", false)
	if got := slugs(first); !slices.Equal(got, []string{"gpt-5.4"}) {
		t.Fatalf("initial models = %v", got)
	}
	models = append(models, runtime.Model{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra"})
	if got := slugs(s.ResolveInstance(ctx, cfg, "", false)); !slices.Equal(got, []string{"gpt-5.4"}) {
		t.Fatalf("models without refresh = %v, want the cached list", got)
	}
	if !slices.Equal(refreshCalls, []bool{false}) {
		t.Fatalf("model callbacks without refresh = %v", refreshCalls)
	}
	if got := slugs(s.ResolveInstance(ctx, cfg, "", true)); !slices.Equal(got, []string{"gpt-5.4", "gpt-6.3-astra"}) {
		t.Fatalf("models after refresh = %v", got)
	}
	if !slices.Equal(refreshCalls, []bool{false, true}) {
		t.Fatalf("model callbacks with refresh = %v", refreshCalls)
	}
	if got := slugs(s.ResolveInstance(ctx, cfg, "", false)); !slices.Equal(got, []string{"gpt-5.4", "gpt-6.3-astra"}) {
		t.Fatalf("cached models after refresh = %v", got)
	}
}

func TestResolveInstanceRefreshDoesNotDoubleProbeAuthAndModels(t *testing.T) {
	drv := &stubACPDriver{installed: true}
	var authCalls, modelCalls []bool
	models := []runtime.Model{{ID: "auto", Name: "Auto"}}

	s := NewService(map[string]runtime.Driver{"acp": drv}, func(_ context.Context, agent string, refresh bool) ([]runtime.Model, runtime.Settings, bool) {
		if agent != "qoder" {
			return nil, runtime.Settings{}, false
		}
		modelCalls = append(modelCalls, refresh)
		return slices.Clone(models), runtime.Settings{Model: models[0].ID}, true
	})
	s.SetAgentAuth(func(_ context.Context, agent string, refresh bool) (bool, bool) {
		if agent != "qoder" {
			return false, false
		}
		authCalls = append(authCalls, refresh)
		if refresh {
			models = []runtime.Model{{ID: "auto", Name: "Auto"}, {ID: "qwen3", Name: "Qwen3"}}
		}
		return true, true
	})

	cfg := &sessionv1.ProviderInstanceConfig{InstanceId: "qoder", Driver: "acp", AcpFlavor: "qoder", DisplayName: "Qoder", Enabled: true}
	ctx := context.Background()

	got := s.ResolveInstance(ctx, cfg, "", true)
	if !slices.Equal(slugs(got), []string{"auto", "qwen3"}) {
		t.Fatalf("models after refresh = %v", slugs(got))
	}
	if !slices.Equal(authCalls, []bool{true}) {
		t.Fatalf("auth refresh calls = %v, want [true]", authCalls)
	}
	if !slices.Equal(modelCalls, []bool{false}) {
		t.Fatalf("model refresh calls = %v, want [false] (already refreshed by auth)", modelCalls)
	}
}

func TestResolveInstanceCancelledContextDoesNotPoisonCache(t *testing.T) {
	s := NewService(nil, func(ctx context.Context, agent string, _ bool) ([]runtime.Model, runtime.Settings, bool) {
		if agent != "codex" || ctx.Err() != nil {
			return nil, runtime.Settings{}, false
		}
		return []runtime.Model{{ID: "gpt-5.4", Name: "GPT-5.4"}}, runtime.Settings{Model: "gpt-5.4"}, true
	})
	cfg := &sessionv1.ProviderInstanceConfig{InstanceId: "codex", Driver: "codex", DisplayName: "Codex", Enabled: true}

	if got := slugs(s.ResolveInstance(context.Background(), cfg, "", false)); !slices.Equal(got, []string{"gpt-5.4"}) {
		t.Fatalf("initial models = %v", got)
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_ = s.ResolveInstance(cancelled, cfg, "", true)

	// The cancelled refresh must not overwrite the cache with a broken/manifest-only snapshot.
	if got := slugs(s.ResolveInstance(context.Background(), cfg, "", false)); !slices.Equal(got, []string{"gpt-5.4"}) {
		t.Fatalf("models after cancelled refresh = %v, want [gpt-5.4]", got)
	}
}
