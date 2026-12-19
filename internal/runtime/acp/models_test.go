package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

func modelsText(ms []runtime.Model) string {
	var parts []string
	for _, m := range ms {
		parts = append(parts, fmt.Sprintf("%s(%s)%s", m.ID, m.Name, strings.Join(m.Efforts, "/")))
	}
	return strings.Join(parts, " ")
}

func runRuntimeTurn(t *testing.T, p *Provider, spec runtime.StartSpec, prompt string) ([]runtime.Event, error) {
	t.Helper()
	cmd := p.resolveForStart(context.Background(), os.Environ())
	s, err := p.startRuntimeSession(context.Background(), cmd, os.Environ(), spec)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	if err := s.StartTurn(context.Background(), runtime.TurnInput{RunID: "r1", Prompt: prompt}); err != nil {
		return nil, err
	}
	var evs []runtime.Event
	timeout := time.After(8 * time.Second)
	for {
		select {
		case <-timeout:
			t.Fatal("timed out waiting for ACP turn")
		case ev, ok := <-s.Events():
			if !ok {
				return evs, nil
			}
			evs = append(evs, ev)
			if ev.Kind == runtime.EventTurnCompleted || ev.Kind == runtime.EventTurnFailed || ev.Kind == runtime.EventTurnInterrupted {
				return evs, nil
			}
		}
	}
}

func TestModelDiscovery(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     []string
		state   string
		models  string
		own     string
		methods string
	}{
		{"options", []string{"FAKE_ACP_OPTIONS=1", "FAKE_ACP_MODELS=small,large"}, "known", "small(SMALL) large(LARGE)", "small ",
			"initialize session/options"},
		{"session", []string{"FAKE_ACP_CONFIG=1", "FAKE_ACP_MODELS=small,large", "FAKE_ACP_EFFORTS=small=low,high;large=low,high,xhigh", "FAKE_ACP_CLOSE=1"},
			"known", "small(SMALL)low/high large(LARGE)low/high/xhigh", "small high",
			"initialize session/new session/set_config_option session/close"},
		{"unclosable", []string{"FAKE_ACP_CONFIG=1", "FAKE_ACP_MODELS=small"}, "known", "small(SMALL)", "small ", "initialize session/new"},
		{"legacy", []string{"FAKE_ACP_LEGACY=1", "FAKE_ACP_MODELS=a,b"}, "known", "a(A) b(B)", "a ", "initialize session/new"},
		{"unsupported", nil, "unsupported", "", " ", "initialize session/new"},
		{"auth", []string{"FAKE_ACP_AUTH=login"}, "auth_required", "", " ", "initialize session/new"},
		{"error", []string{"FAKE_ACP_OPTIONS=1", "FAKE_ACP_OPTIONS_ERROR=-32603"}, "error", "", " ", "initialize session/options"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, k := range []string{"FAKE_ACP_OPTIONS", "FAKE_ACP_CONFIG", "FAKE_ACP_MODELS", "FAKE_ACP_EFFORTS", "FAKE_ACP_CLOSE", "FAKE_ACP_LEGACY", "FAKE_ACP_AUTH", "FAKE_ACP_OPTIONS_ERROR"} {
				t.Setenv(k, "")
			}
			for _, kv := range tc.env {
				k, v, _ := strings.Cut(kv, "=")
				t.Setenv(k, v)
			}
			t.Setenv("FAKE_ACP_STATE", t.TempDir())
			log := filepath.Join(t.TempDir(), "methods")
			t.Setenv("FAKE_ACP_LOG", log)
			p := &Provider{Agent: Agent{Name: "fake", Command: "fakeacp"}, Binary: fakeBin}
			i := p.Discover(context.Background())
			if !i.Available || i.ModelsState != tc.state || modelsText(i.Models) != tc.models || i.Own.Model+" "+i.Own.Effort != tc.own ||
				i.ModelsAt.IsZero() || i.AllModels != (tc.models != "") || i.LoggedIn != (tc.state != "auth_required") {
				t.Fatalf("info: %+v", i)
			}
			methods := func() string {
				b, _ := os.ReadFile(log)
				return strings.Join(strings.Fields(strings.ReplaceAll(string(b), "session/set_config_option\nsession/set_config_option", "session/set_config_option")), " ")
			}
			if got := methods(); got != tc.methods {
				t.Fatalf("methods %q, want %q", got, tc.methods)
			}
			again := p.Discover(context.Background())
			if read := methods() != tc.methods; read != (tc.state == "auth_required" || tc.state == "error") {
				t.Fatalf("checked again (read again: %v): %q", read, methods())
			}
			if again.ModelsState != tc.state || modelsText(again.Models) != tc.models {
				t.Fatalf("again: %+v", again)
			}
		})
	}
}

func TestAntigravityNotSignedIn(t *testing.T) {
	t.Setenv("GEMINI_HOME", t.TempDir())
	log := filepath.Join(t.TempDir(), "methods")
	t.Setenv("FAKE_ACP_LOG", log)
	p := &Provider{Agent: antigravityAgent("darwin"), Binary: fakeBin}
	if i := p.Discover(context.Background()); i.LoggedIn || i.ModelsState != runtime.ModelsAuthRequired || len(i.Models) != 0 {
		t.Fatalf("info: %+v", i)
	}
	if b, _ := os.ReadFile(log); len(b) != 0 {
		t.Fatalf("started: %s", b)
	}
}

func TestSessionModelAndEffort(t *testing.T) {
	t.Setenv("FAKE_ACP_STATE", t.TempDir())
	t.Setenv("FAKE_ACP_OPTIONS", "")
	t.Setenv("FAKE_ACP_CONFIG", "1")
	t.Setenv("FAKE_ACP_MODELS", "small,large")
	t.Setenv("FAKE_ACP_EFFORTS", "small=low,high;large=low,high,xhigh")
	p := &Provider{Agent: Agent{Name: "fake", Command: "fakeacp"}, Binary: fakeBin}

	start := func(model, effort string) ([]runtime.Event, error) {
		t.Helper()
		sel := &sessionv1.ModelSelection{Model: model, Options: map[string]*sessionv1.OptionValue{}}
		if effort != "" {
			sel.Options["reasoningEffort"] = &sessionv1.OptionValue{Kind: &sessionv1.OptionValue_StringValue{StringValue: effort}}
		}
		return runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir(), Selection: sel}, "settings")
	}

	for _, c := range []struct{ model, effort, runs string }{
		{"", "", "small high"},
		{"large", "xhigh", "large xhigh"},
		{"large", "", "large high"},
		{"", "low", "small low"},
	} {
		evs, err := start(c.model, c.effort)
		if err != nil {
			t.Fatal(err)
		}
		var native runtime.Event
		var msg string
		for _, ev := range evs {
			if ev.Kind == runtime.EventNativeSession {
				native = ev
			}
			if ev.Kind == runtime.EventAssistantMessage {
				msg = ev.Text
			}
		}
		if native.Model+" "+native.Effort != c.runs || !strings.Contains(msg, "settings: "+c.runs) {
			t.Fatalf("%+v: native %+v, msg %q", c, native, msg)
		}
	}
	// UI/manifest "thought_level" and CLI "effort" option keys must also apply initial effort cleanly.
	for _, optKey := range []string{"thought_level", "effort"} {
		evs, err := runRuntimeTurn(t, p, runtime.StartSpec{
			Workdir: t.TempDir(),
			Selection: &sessionv1.ModelSelection{
				Model: "large",
				Options: map[string]*sessionv1.OptionValue{
					optKey:  {Kind: &sessionv1.OptionValue_StringValue{StringValue: "low"}},
					"speed": {Kind: &sessionv1.OptionValue_StringValue{StringValue: "fast"}},
				},
			},
		}, "settings")
		if err != nil {
			t.Fatalf("option key %s: %v", optKey, err)
		}
		var got string
		for _, ev := range evs {
			if ev.Kind == runtime.EventAssistantMessage {
				got = ev.Text
			}
		}
		if !strings.Contains(got, "settings: large low") {
			t.Fatalf("option key %s: got %q, want large low", optKey, got)
		}
	}
	for _, c := range []struct{ model, effort, refusal string }{
		{"huge", "", `model "huge": not offered by the agent (available: small, large)`},
		{"small", "xhigh", `reasoning effort "xhigh": not offered by the agent (available: low, high)`},
	} {
		_, err := start(c.model, c.effort)
		if err == nil || runtime.FailureOf(err, 0).Kind != sessionv1.FailureKind_FAILURE_KIND_MODEL_UNAVAILABLE || !strings.Contains(err.Error(), c.refusal) {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	l, fresh := p.models(modelContext(fakeBin, os.Environ()))
	if !fresh || modelsText(l.models) != "small(SMALL)low/high large(LARGE)low/high/xhigh" || l.own.Model+" "+l.own.Effort != "small high" {
		t.Fatalf("learned: %+v", l)
	}
}

func TestSessionLegacyModel(t *testing.T) {
	t.Setenv("FAKE_ACP_STATE", t.TempDir())
	t.Setenv("FAKE_ACP_LEGACY", "1")
	t.Setenv("FAKE_ACP_MODELS", "a,b")
	p := &Provider{Agent: Agent{Name: "fake", Command: "fakeacp"}, Binary: fakeBin}

	evs, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir(), Selection: &sessionv1.ModelSelection{Model: "b"}}, "settings")
	if err != nil {
		t.Fatal(err)
	}
	var native runtime.Event
	var msg string
	for _, ev := range evs {
		if ev.Kind == runtime.EventNativeSession {
			native = ev
		}
		if ev.Kind == runtime.EventAssistantMessage {
			msg = ev.Text
		}
	}
	if native.Model != "b" || !strings.Contains(msg, "settings: b") {
		t.Fatalf("events: %+v", evs)
	}
	if _, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir(), Selection: &sessionv1.ModelSelection{Model: "c"}}, "settings"); err == nil || !strings.Contains(err.Error(), "available: a, b") {
		t.Fatal(err)
	}
	_, err = runRuntimeTurn(t, p, runtime.StartSpec{
		Workdir: t.TempDir(),
		Selection: &sessionv1.ModelSelection{
			Options: map[string]*sessionv1.OptionValue{
				"reasoningEffort": {Kind: &sessionv1.OptionValue_StringValue{StringValue: "high"}},
			},
		},
	}, "settings")
	if err == nil || !strings.Contains(err.Error(), "takes no reasoning effort") {
		t.Fatal(err)
	}
}

func TestOptionsOf(t *testing.T) {
	for _, tc := range []struct {
		data, models, own string
		ok                bool
	}{
		{`{}`, "", " ", false},
		{`{"configOptions":[]}`, "", " ", false},
		{`invalid`, "", " ", false},
		{`{"configOptions":[{"id":"model","type":"boolean","currentValue":true}]}`, "", " ", false},
		{`{"configOptions":[{"id":"model","type":"select","currentValue":"","options":[]}]}`, "", " ", true},
		{`{"configOptions":[{"id":"other","type":"boolean","currentValue":true},{"id":"llm","category":"model","type":"select","currentValue":"x","options":[{"group":"g","options":[{"value":"x","name":"X"},{"value":"x"},{"value":"y"}]}]},{"id":"t","category":"thought_level","type":"select","currentValue":"low","options":[{"value":"low"},{"value":"max"}]}]}`,
			"x(X)low/max y()", "x low", true},
		{`{"configOptions":[{"id":"model","category":"model","type":"select","currentValue":"auto","options":[{"value":"auto","name":"Auto"},{"value":"qmodel_latest","name":"QModel"}]},{"id":"reasoning_effort","category":"model","type":"select","currentValue":"high","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"},{"value":"xhigh","name":"XHigh"}]}]}`,
			"auto(Auto)low/high/xhigh qmodel_latest(QModel)", "auto high", true},
		{`{"configOptions":[{"id":"reasoning_effort","category":"model","type":"select","currentValue":"high","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]},{"id":"model","category":"model","type":"select","currentValue":"auto","options":[{"value":"auto","name":"Auto"},{"value":"qmodel_latest","name":"QModel"}]}]}`,
			"auto(Auto)low/high qmodel_latest(QModel)", "auto high", true},
		{`{"configOptions":[{"id":"other_model","category":"model","type":"select","currentValue":"alt","options":[{"value":"alt","name":"Alt"}]},{"id":"model","category":"model","type":"select","currentValue":"auto","options":[{"value":"auto","name":"Auto"}]},{"id":"t","category":"thought_level","type":"select","currentValue":"max","options":[{"value":"max"}]},{"id":"reasoning_effort","category":"model","type":"select","currentValue":"low","options":[{"value":"low"}]}]}`,
			"auto(Auto)max", "auto max", true},
		{`{"configOptions":[{"id":"model","category":"model","type":"select","currentValue":"[\"deepseek-official\",\"deepseek-v4-flash\"]","options":[{"group":"deepseek-official","name":"DeepSeek","options":[{"value":"[\"deepseek-official\",\"deepseek-v4-flash\"]","name":"deepseek-v4-flash"},{"value":"[\"deepseek-official\",\"deepseek-flash\"]","name":"DeepSeek-V4.1-Flash"}]},{"group":"deepseek-account","name":"DeepSeek Account","options":[{"value":"[\"deepseek-account\",\"deepseek-flash\"]","name":"DeepSeek-V4.1-Flash"}]}]},{"id":"reasoning_effort","category":"thought_level","type":"select","currentValue":"high","options":[{"value":"off","name":"Off"},{"value":"high","name":"High"}]}]}`,
			`["deepseek-official","deepseek-v4-flash"](deepseek-v4-flash)off/high ["deepseek-official","deepseek-flash"](DeepSeek-V4.1-Flash · DeepSeek) ["deepseek-account","deepseek-flash"](DeepSeek-V4.1-Flash · DeepSeek Account)`,
			`["deepseek-official","deepseek-v4-flash"] high`, true},
		{`{"configOptions":[{"id":"model","category":"model","type":"select","currentValue":"openai-codex/gpt-5.6-luna","options":[{"value":"deepseek/deepseek-flash","name":"DeepSeek-V4.1-Flash","description":"deepseek/deepseek-flash"},{"value":"openai-codex/gpt-5.6-luna","name":"GPT-5.6 Luna","description":"openai-codex/gpt-5.6-luna"},{"value":"openrouter/openai/gpt-5.6-luna","name":"GPT-5.6 Luna","description":"openrouter/openai/gpt-5.6-luna"}]}]}`,
			"deepseek/deepseek-flash(DeepSeek-V4.1-Flash) openai-codex/gpt-5.6-luna(GPT-5.6 Luna · openai-codex) openrouter/openai/gpt-5.6-luna(GPT-5.6 Luna · openrouter)",
			"openai-codex/gpt-5.6-luna ", true},
		// Flat provider/model choices with unique names keep their names.
		{`{"configOptions":[{"id":"model","category":"model","type":"select","currentValue":"openai/gpt-5","options":[{"value":"anthropic/claude-sonnet-4-5","name":"Anthropic/Claude Sonnet 4.5"},{"value":"openai/gpt-5","name":"GPT-5"}]}]}`,
			"anthropic/claude-sonnet-4-5(Anthropic/Claude Sonnet 4.5) openai/gpt-5(GPT-5)", "openai/gpt-5 ", true},
		// A shared name that already starts with its provider is not suffixed again.
		{`{"configOptions":[{"id":"model","category":"model","type":"select","currentValue":"anthropic/sonnet","options":[{"value":"anthropic/sonnet","name":"Anthropic/Sonnet"},{"value":"openrouter/anthropic/sonnet","name":"Anthropic/Sonnet"}]}]}`,
			"anthropic/sonnet(Anthropic/Sonnet) openrouter/anthropic/sonnet(Anthropic/Sonnet · openrouter)", "anthropic/sonnet ", true},
		{`{"models":{"availableModels":[{"modelId":"m","name":"M"}],"currentModelId":"m"}}`, "m(M)", "m ", true},
		{`{"models":{"availableModels":[],"currentModelId":""}}`, "", " ", true},
	} {
		models, own, ok := optionsOf(json.RawMessage(tc.data)).list()
		if ok != tc.ok || modelsText(models) != tc.models || own.Model+" "+own.Effort != tc.own {
			t.Errorf("%s: %v %s %+v", tc.data, ok, modelsText(models), own)
		}
	}
	if strings.Contains(modelContext(fakeBin, []string{"GEMINI_HOME=/private/path"}), "/private/path") {
		t.Fatal("context exposes configuration path")
	}
}

func TestEmptyModelCatalogNotCached(t *testing.T) {
	cfgFile := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgFile, []byte(`[{"id":"model","category":"model","type":"select","currentValue":"auto","options":[]}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_ACP_STATE", t.TempDir())
	t.Setenv("FAKE_ACP_OPTIONS", "")
	t.Setenv("FAKE_ACP_CONFIG", "1")
	t.Setenv("FAKE_ACP_CLOSE", "1")
	t.Setenv("FAKE_ACP_CONFIG_FILE", cfgFile)
	log := filepath.Join(t.TempDir(), "methods")
	t.Setenv("FAKE_ACP_LOG", log)
	p := &Provider{Agent: Agent{Name: "qoder", Command: "fakeacp"}, Binary: fakeBin}

	// First check sees an empty catalog (e.g. account with no enabled models):
	// state is known with 0 models, and session/close still runs.
	i := p.Discover(context.Background())
	if !i.Available || !i.LoggedIn || i.ModelsState != runtime.ModelsKnown || len(i.Models) != 0 || i.AllModels {
		t.Fatalf("empty discovery: %+v", i)
	}
	b, _ := os.ReadFile(log)
	if got := strings.Join(strings.Fields(string(b)), " "); got != "initialize session/new session/close" {
		t.Fatalf("methods %q, want initialize session/new session/close", got)
	}

	// Once models become available for the account, the next check must re-probe
	// immediately instead of serving a 24-hour cached empty list.
	if err := os.WriteFile(cfgFile, []byte(`[{"id":"model","category":"model","type":"select","currentValue":"auto","options":[{"value":"auto","name":"Auto"},{"value":"qwen3","name":"Qwen3"}]}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	recovered := p.Discover(context.Background())
	if !recovered.Available || !recovered.LoggedIn || recovered.ModelsState != runtime.ModelsKnown ||
		modelsText(recovered.Models) != "auto(Auto) qwen3(Qwen3)" || recovered.Own.Model != "auto" || !recovered.AllModels {
		t.Fatalf("recovered discovery: %+v", recovered)
	}

	// A later empty config option must not wipe out already learned models.
	probeEnv := runtime.ProbeEnv(p.PathEnv)
	p.learn(modelContext(fakeBin, probeEnv), optionsOf(json.RawMessage(`{"configOptions":[{"id":"model","category":"model","type":"select","currentValue":"auto","options":[]}]}`)), false)
	if l, fresh := p.models(modelContext(fakeBin, probeEnv)); !fresh || modelsText(l.models) != "auto(Auto) qwen3(Qwen3)" {
		t.Fatalf("empty learn wiped cache: fresh=%v list=%+v", fresh, l)
	}
}

func TestQoderReasoningEffortConfigOption(t *testing.T) {
	t.Setenv("FAKE_ACP_STATE", t.TempDir())
	t.Setenv("FAKE_ACP_OPTIONS", "")
	t.Setenv("FAKE_ACP_CONFIG", "1")
	t.Setenv("FAKE_ACP_CLOSE", "1")
	t.Setenv("FAKE_ACP_MODEL_ID", "model")
	t.Setenv("FAKE_ACP_EFFORT_ID", "reasoning_effort")
	t.Setenv("FAKE_ACP_EFFORT_CATEGORY", "model")
	t.Setenv("FAKE_ACP_MODELS", "auto,qmodel_latest")
	t.Setenv("FAKE_ACP_EFFORTS", "auto=low,high;qmodel_latest=low,high,xhigh")
	p := &Provider{Agent: Agent{Name: "qoder", Command: "fakeacp"}, Binary: fakeBin}

	info := p.Discover(context.Background())
	if !info.Available || !info.LoggedIn || info.ModelsState != runtime.ModelsKnown ||
		modelsText(info.Models) != "auto(AUTO)low/high qmodel_latest(QMODEL_LATEST)low/high/xhigh" ||
		info.Own.Model != "auto" || info.Own.Effort != "high" {
		t.Fatalf("discover: %+v", info)
	}

	evs, err := runRuntimeTurn(t, p, runtime.StartSpec{
		Workdir: t.TempDir(),
		Selection: &sessionv1.ModelSelection{
			Model: "qmodel_latest",
			Options: map[string]*sessionv1.OptionValue{
				"reasoningEffort": {Kind: &sessionv1.OptionValue_StringValue{StringValue: "low"}},
			},
		},
	}, "settings")
	if err != nil {
		t.Fatal(err)
	}
	var native runtime.Event
	var msg string
	for _, ev := range evs {
		if ev.Kind == runtime.EventNativeSession {
			native = ev
		}
		if ev.Kind == runtime.EventAssistantMessage {
			msg = ev.Text
		}
	}
	if native.Model != "qmodel_latest" || native.Effort != "low" || !strings.Contains(msg, "settings: qmodel_latest low") {
		t.Fatalf("runtime turn: native=%+v msg=%q", native, msg)
	}
}

func TestPartialLearnDoesNotSkipFullEffortProbe(t *testing.T) {
	t.Setenv("FAKE_ACP_STATE", t.TempDir())
	t.Setenv("FAKE_ACP_OPTIONS", "")
	t.Setenv("FAKE_ACP_CONFIG", "1")
	t.Setenv("FAKE_ACP_CLOSE", "1")
	t.Setenv("FAKE_ACP_MODELS", "small,large")
	t.Setenv("FAKE_ACP_EFFORTS", "small=low,high;large=low,high,xhigh")
	log := filepath.Join(t.TempDir(), "methods")
	t.Setenv("FAKE_ACP_LOG", log)
	p := &Provider{Agent: Agent{Name: "fake", Command: "fakeacp"}, Binary: fakeBin}

	// A live session on the default model learns the model list with efforts
	// only for the active model ("small"), leaving "large" without efforts.
	if _, err := runRuntimeTurn(t, p, runtime.StartSpec{Workdir: t.TempDir()}, "settings"); err != nil {
		t.Fatal(err)
	}
	if _, fresh := p.models(modelContext(fakeBin, os.Environ())); fresh {
		t.Fatal("partial live-session learn must not mark cache fresh before all models are probed")
	}

	// Discover must still run the full readModels probe to populate efforts for
	// the remaining models, and then cache the complete result.
	if err := os.WriteFile(log, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	info := p.Discover(context.Background())
	if !info.Available || !info.LoggedIn || info.ModelsState != runtime.ModelsKnown ||
		modelsText(info.Models) != "small(SMALL)low/high large(LARGE)low/high/xhigh" ||
		info.Own.Model != "small" || info.Own.Effort != "high" {
		t.Fatalf("discover after partial learn: %+v", info)
	}
	firstProbe, _ := os.ReadFile(log)
	if !strings.Contains(string(firstProbe), "session/set_config_option") {
		t.Fatalf("expected full probe to query remaining models, got methods: %q", string(firstProbe))
	}

	// Subsequent Discover must use the cached complete list without re-probing.
	again := p.Discover(context.Background())
	secondProbe, _ := os.ReadFile(log)
	if string(secondProbe) != string(firstProbe) {
		t.Fatalf("expected second Discover to use cache, got methods: %q", string(secondProbe))
	}
	if modelsText(again.Models) != "small(SMALL)low/high large(LARGE)low/high/xhigh" {
		t.Fatalf("cached discover: %+v", again)
	}
}

func TestLearnPreservesOwnModelWhenOmittedAfterSwitch(t *testing.T) {
	p := &Provider{Agent: Agent{Name: "deepseek", Command: "dsh"}}
	const key = "ctx"
	initial := json.RawMessage(`{
		"configOptions": [
			{
				"id": "model",
				"category": "model",
				"type": "select",
				"currentValue": "[\"deepseek-official\",\"deepseek-v4-flash\"]",
				"options": [
					{
						"group": "deepseek-official",
						"name": "DeepSeek",
						"options": [
							{"value": "[\"deepseek-official\",\"deepseek-v4-flash\"]", "name": "deepseek-v4-flash"},
							{"value": "[\"deepseek-official\",\"deepseek-flash\"]", "name": "DeepSeek-V4.1-Flash"}
						]
					},
					{
						"group": "deepseek-account",
						"name": "DeepSeek Account",
						"options": [
							{"value": "[\"deepseek-account\",\"deepseek-flash\"]", "name": "DeepSeek-V4.1-Flash"}
						]
					}
				]
			},
			{
				"id": "reasoning_effort",
				"category": "thought_level",
				"type": "select",
				"currentValue": "high",
				"options": [{"value": "off", "name": "Off"}, {"value": "high", "name": "High"}]
			}
		]
	}`)
	afterSwitch := json.RawMessage(`{
		"configOptions": [
			{
				"id": "model",
				"category": "model",
				"type": "select",
				"currentValue": "[\"deepseek-official\",\"deepseek-flash\"]",
				"options": [
					{
						"group": "deepseek-official",
						"name": "DeepSeek",
						"options": [
							{"value": "[\"deepseek-official\",\"deepseek-flash\"]", "name": "DeepSeek-V4.1-Flash"}
						]
					},
					{
						"group": "deepseek-account",
						"name": "DeepSeek Account",
						"options": [
							{"value": "[\"deepseek-account\",\"deepseek-flash\"]", "name": "DeepSeek-V4.1-Flash"}
						]
					}
				]
			},
			{
				"id": "reasoning_effort",
				"category": "thought_level",
				"type": "select",
				"currentValue": "high",
				"options": [{"value": "off", "name": "Off"}, {"value": "high", "name": "High"}]
			}
		]
	}`)
	p.learn(key, optionsOf(initial), true)
	p.learn(key, optionsOf(afterSwitch), false)
	p.markProbed(key)
	l, fresh := p.models(key)
	if !fresh {
		t.Fatalf("expected fresh model list, got %+v", l)
	}
	want := `["deepseek-official","deepseek-v4-flash"](deepseek-v4-flash)off/high ["deepseek-official","deepseek-flash"](DeepSeek-V4.1-Flash · DeepSeek)off/high ["deepseek-account","deepseek-flash"](DeepSeek-V4.1-Flash · DeepSeek Account)`
	if got := modelsText(l.models); got != want {
		t.Fatalf("models:\n got: %s\nwant: %s", got, want)
	}
	if l.own.Model != `["deepseek-official","deepseek-v4-flash"]` || l.own.Effort != "high" {
		t.Fatalf("own: %+v", l.own)
	}
}

func TestQwenPawDiscoveryAuthInstallAndCapabilities(t *testing.T) {
	ag, ok := AgentByName("qwenpaw")
	if !ok {
		t.Fatal("qwenpaw missing from Agents")
	}

	// 1. Default install discovery via ~/.qwenpaw/bin/qwenpaw and $QWENPAW_HOME/bin/qwenpaw.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("QWENPAW_HOME", "")
	binName := "qwenpaw"
	if goruntime.GOOS == "windows" {
		binName += ".exe"
	}
	homeBin := filepath.Join(home, ".qwenpaw", "bin", binName)
	if err := os.MkdirAll(filepath.Dir(homeBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(homeBin, []byte("#!/bin/sh\necho 0.1.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := &Provider{Agent: ag, PathEnv: "/nonexistent"}
	if got := p.binary(); got != homeBin {
		t.Fatalf("default ~/.qwenpaw/bin/qwenpaw discovery = %q, want %q", got, homeBin)
	}
	customHome := t.TempDir()
	customBin := filepath.Join(customHome, "bin", binName)
	if err := os.MkdirAll(filepath.Dir(customBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(customBin, []byte("#!/bin/sh\necho 0.1.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QWENPAW_HOME", customHome)
	if got := p.binary(); got != customBin {
		t.Fatalf("QWENPAW_HOME discovery = %q, want %q", got, customBin)
	}
	ctxA := modelContext(fakeBin, []string{"HOME=" + home, "QWENPAW_HOME=/tmp/qpa"})
	ctxB := modelContext(fakeBin, []string{"HOME=" + home, "QWENPAW_HOME=/tmp/qpb"})
	if ctxA == ctxB {
		t.Fatal("expected QWENPAW_HOME to affect modelContext cache key")
	}

	// 2. Capabilities("qwenpaw") advertises only SUPERVISED while keeping InSessionModeSwitch=true.
	drv := NewDriver("")
	caps := drv.Capabilities("qwenpaw")
	if !caps.GetInSessionModeSwitch() || len(caps.GetSupportedRuntimeModes()) != 1 {
		t.Fatalf("Capabilities(qwenpaw) = %+v, want InSessionModeSwitch=true and [SUPERVISED]", caps)
	}

	// 3. Unconfigured QwenPaw (session/new returns models:{availableModels:[], currentModelId:""})
	// must report ModelsAuthRequired / LoggedIn=false and fail StartSession with FAILURE_KIND_AUTH.
	t.Setenv("FAKE_ACP_STATE", t.TempDir())
	t.Setenv("FAKE_ACP_LEGACY", "1")
	t.Setenv("FAKE_ACP_MODELS", "")
	qp := &Provider{Agent: ag, Binary: fakeBin}
	info := qp.Discover(context.Background())
	if info.ModelsState != runtime.ModelsAuthRequired || info.LoggedIn {
		t.Fatalf("unconfigured QwenPaw Discover = %+v, want ModelsAuthRequired and LoggedIn=false", info)
	}
	_, err := runRuntimeTurn(t, qp, runtime.StartSpec{
		Workdir:   t.TempDir(),
		Selection: &sessionv1.ModelSelection{InstanceId: "qwenpaw"},
	}, "hello")
	if err == nil || runtime.FailureOf(err, 0).Kind != sessionv1.FailureKind_FAILURE_KIND_AUTH || !strings.Contains(err.Error(), "qwenpaw models config") {
		t.Fatalf("unconfigured QwenPaw start err = %v, want FAILURE_KIND_AUTH mentioning 'qwenpaw models config'", err)
	}

	// 4. Once models are configured, QwenPaw reports ModelsKnown / LoggedIn=true and runs turns cleanly.
	t.Setenv("FAKE_ACP_MODELS", "dashscope::qwen-max")
	qp.ResetCache()
	configured := qp.Discover(context.Background())
	if configured.ModelsState != runtime.ModelsKnown || !configured.LoggedIn || configured.Own.Model != "dashscope::qwen-max" {
		t.Fatalf("configured QwenPaw Discover = %+v, want ModelsKnown and LoggedIn=true", configured)
	}
}
