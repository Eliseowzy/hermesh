package acp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hermeshai/hermesh/internal/runtime"
)

const (
	modelsFresh      = 24 * time.Hour
	codeAuthRequired = -32000
)

type modelList struct {
	context string
	models  []runtime.Model
	own     runtime.Settings
	state   string
	at      time.Time
	seen    map[string]bool
}

func (l modelList) complete() bool {
	for _, m := range l.models {
		if !l.seen[m.ID] {
			return false
		}
	}
	return true
}

func modelHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}

var (
	acpContextVars = []string{
		"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "GEMINI_HOME",
		"GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION", "GOOGLE_CLOUD_QUOTA_PROJECT",
		"CLOUDSDK_CONFIG", "AGY_ADC_AUTH", "GOOGLE_GENAI_USE_VERTEXAI",
		"OPENAI_BASE_URL", "ANTHROPIC_BASE_URL", "DASHSCOPE_BASE_URL",
		"GOOSE_PROVIDER", "GOOSE_MODEL",
		"COPILOT_PROVIDER_TYPE", "COPILOT_PROVIDER_BASE_URL",
		"MCODE_INSTALL_DIR", "MINIMAX_DATA_DIR", "MAVIS_DATA_DIR", "MAVIS_REGION",
		"QWENPAW_HOME",
	}
	acpSecretVars = []string{
		"GEMINI_API_KEY", "GOOGLE_API_KEY",
		"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN",
		"DASHSCOPE_API_KEY", "QWEN_API_KEY",
		"KIMI_API_KEY", "MOONSHOT_API_KEY",
		"DEEPSEEK_API_KEY", "XAI_API_KEY",
		"MCODE_PROVIDER_API_KEY", "MINIMAX_API_KEY",
		"CURSOR_API_KEY", "CURSOR_AUTH_TOKEN",
		"COPILOT_GITHUB_TOKEN", "GH_TOKEN", "GITHUB_TOKEN", "COPILOT_PROVIDER_API_KEY",
		"AUGMENT_SESSION_AUTH",
	}
)

func modelContext(bin string, env []string) string {
	if env == nil {
		env = os.Environ()
	}
	home, _ := os.UserHomeDir()
	values := map[string]string{"HOME": home}
	for _, k := range acpContextVars {
		if v := runtime.EnvValue(env, k); v != "" || k == "HOME" {
			if v != "" {
				values[k] = v
			}
		}
	}
	for _, k := range acpSecretVars {
		if v := strings.TrimSpace(runtime.EnvValue(env, k)); v != "" {
			values[k] = modelHash(v)
		}
	}
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY", "NO_PROXY"} {
		if v := strings.TrimSpace(runtime.EnvValueFold(env, k)); v != "" {
			values["proxy:"+k] = modelHash(v)
		}
	}
	stamp := bin
	if st, err := os.Stat(bin); err == nil {
		stamp += ":" + strconv.FormatInt(st.Size(), 10) + ":" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
	}
	b, _ := json.Marshal(values)
	return modelHash(stamp + string(b))
}

type modelChoice struct {
	Value   string        `json:"value"`
	Name    string        `json:"name"`
	Group   string        `json:"group"`
	Options []modelChoice `json:"options"`
}

type configOption struct {
	ID           string          `json:"id"`
	Category     string          `json:"category"`
	Type         string          `json:"type"`
	CurrentValue json.RawMessage `json:"currentValue"`
	Options      []modelChoice   `json:"options"`
}

func (o configOption) values() []modelChoice {
	type entry struct {
		choice modelChoice
		group  string
	}
	var raw []entry
	var walk func([]modelChoice, string)
	walk = func(cs []modelChoice, group string) {
		for _, c := range cs {
			if c.Value != "" && !slices.ContainsFunc(raw, func(x entry) bool { return x.choice.Value == c.Value }) {
				raw = append(raw, entry{choice: c, group: group})
			}
			nextGroup := group
			if len(c.Options) > 0 {
				if c.Name != "" {
					nextGroup = c.Name
				} else if c.Group != "" {
					nextGroup = c.Group
				}
			}
			walk(c.Options, nextGroup)
		}
	}
	walk(o.Options, "")
	groupsByName := map[string]map[string]bool{}
	flatByName := map[string]int{}
	for _, e := range raw {
		if e.choice.Name != "" && e.group == "" {
			flatByName[e.choice.Name]++
		}
		if e.choice.Name != "" && e.group != "" {
			if groupsByName[e.choice.Name] == nil {
				groupsByName[e.choice.Name] = map[string]bool{}
			}
			groupsByName[e.choice.Name][e.group] = true
		}
	}
	out := make([]modelChoice, len(raw))
	for i, e := range raw {
		c := e.choice
		switch {
		case e.group != "" && len(groupsByName[c.Name]) > 1:
			c.Name = c.Name + " · " + e.group
		case e.group == "" && flatByName[c.Name] > 1:
			if provider := choiceProvider(c.Value); provider != "" && !strings.HasPrefix(strings.ToLower(c.Name), strings.ToLower(provider)+"/") {
				c.Name = c.Name + " · " + provider
			}
		}
		out[i] = c
	}
	return out
}

// choiceProvider is the provider part of a flat provider/model choice value.
func choiceProvider(value string) string {
	provider, model, ok := strings.Cut(value, "/")
	if !ok || provider == "" || model == "" || strings.ContainsAny(provider, "[]\" ") {
		return ""
	}
	return provider
}

func (o configOption) current() string {
	var v string
	json.Unmarshal(o.CurrentValue, &v)
	return v
}

type sessionOptions struct {
	model, thought *configOption
	legacy         []runtime.Model
	current        string
}

func optionsOf(result json.RawMessage) sessionOptions {
	var r struct {
		ConfigOptions []configOption `json:"configOptions"`
		Models        *struct {
			AvailableModels []struct {
				ModelID string `json:"modelId"`
				Name    string `json:"name"`
			} `json:"availableModels"`
			CurrentModelID string `json:"currentModelId"`
		} `json:"models"`
	}
	json.Unmarshal(result, &r)
	var o sessionOptions
	for i, c := range r.ConfigOptions {
		switch {
		case c.Type != "select":
		case c.Category == "thought_level" || c.ID == "thought_level" || c.ID == "reasoning_effort":
			if o.thought == nil || c.Category == "thought_level" {
				o.thought = &r.ConfigOptions[i]
			}
		case c.Category == "model" || (c.Category == "" && c.ID == "model"):
			if o.model == nil || c.ID == "model" {
				o.model = &r.ConfigOptions[i]
			}
		}
	}
	if o.model == nil && r.Models != nil {
		o.legacy = []runtime.Model{}
		for _, m := range r.Models.AvailableModels {
			if m.ModelID != "" {
				o.legacy = append(o.legacy, runtime.Model{ID: m.ModelID, Name: m.Name})
			}
		}
		o.current = r.Models.CurrentModelID
	}
	return o
}

func (o sessionOptions) efforts() []string {
	if o.thought == nil {
		return nil
	}
	var es []string
	for _, c := range o.thought.values() {
		es = append(es, c.Value)
	}
	return es
}

func (o sessionOptions) list() (models []runtime.Model, own runtime.Settings, ok bool) {
	switch {
	case o.model != nil:
		own.Model = o.model.current()
		for _, c := range o.model.values() {
			m := runtime.Model{ID: c.Value, Name: c.Name}
			if c.Value == own.Model {
				m.Efforts = o.efforts()
			}
			models = append(models, m)
		}
		if o.thought != nil {
			own.Effort = o.thought.current()
		}
		return models, own, true
	case o.legacy != nil:
		return o.legacy, runtime.Settings{Model: o.current}, true
	}
	return nil, own, false
}

func (p *Provider) models(key string) (modelList, bool) {
	p.modelsMu.Lock()
	defer p.modelsMu.Unlock()
	if p.list == nil || p.list.context != key {
		return modelList{}, false
	}
	return *p.list, p.list.complete() && time.Since(p.list.at) < modelsFresh
}

func (p *Provider) clearModels() {
	p.modelsMu.Lock()
	p.list = nil
	p.authKey = ""
	p.authKnown = false
	p.authRequired = false
	p.modelsMu.Unlock()
}

func (p *Provider) cachedAuth(cmd launch, env []string) bool {
	if cmd.mode == antigravityStandalone {
		return antigravityStandaloneConfigured(env)
	}
	if p == nil || cmd.bin == "" {
		return true
	}
	key := modelContext(cmd.bin, env)
	p.modelsMu.Lock()
	defer p.modelsMu.Unlock()
	if p.authKnown && p.authKey == key {
		return !p.authRequired
	}
	return true
}

func (p *Provider) learn(key string, o sessionOptions, initial bool) {
	models, own, ok := o.list()
	if !ok || len(models) == 0 {
		return
	}
	p.modelsMu.Lock()
	defer p.modelsMu.Unlock()
	old := modelList{}
	if p.list != nil && p.list.context == key {
		old = *p.list
	}
	seen := maps.Clone(old.seen)
	if seen == nil {
		seen = map[string]bool{}
	}
	if o.model != nil {
		if cur := o.model.current(); cur != "" {
			seen[cur] = true
		}
	} else {
		for _, m := range models {
			seen[m.ID] = true
		}
	}
	for i, m := range models {
		if k := slices.IndexFunc(old.models, func(x runtime.Model) bool { return x.ID == m.ID }); k >= 0 && m.Efforts == nil {
			models[i].Efforts = old.models[k].Efforts
		}
	}
	if !initial {
		own = old.own
		if own.Model != "" && !slices.ContainsFunc(models, func(x runtime.Model) bool { return x.ID == own.Model }) {
			if k := slices.IndexFunc(old.models, func(x runtime.Model) bool { return x.ID == own.Model }); k >= 0 {
				models = append([]runtime.Model{old.models[k]}, models...)
			}
		}
	}
	p.list = &modelList{context: key, models: models, own: own, state: runtime.ModelsKnown, at: time.Now(), seen: seen}
}

func (p *Provider) markProbed(key string) {
	p.modelsMu.Lock()
	defer p.modelsMu.Unlock()
	if p.list == nil || p.list.context != key {
		return
	}
	if p.list.seen == nil {
		p.list.seen = map[string]bool{}
	}
	for _, m := range p.list.models {
		p.list.seen[m.ID] = true
	}
}

func (p *Provider) fillModels(ctx context.Context, info *runtime.Info, cmd launch, env []string) {
	key := modelContext(cmd.bin, env)
	l, fresh := p.models(key)
	if !fresh {
		state := p.readModels(ctx, key, cmd, env)
		if next, ok := p.models(key); ok {
			l = next
		} else if state != runtime.ModelsError || len(l.models) == 0 {
			l = modelList{state: state, at: time.Now()}
			if state == runtime.ModelsUnsupported {
				p.modelsMu.Lock()
				p.list = &modelList{context: key, state: state, at: l.at}
				p.modelsMu.Unlock()
			}
		}
	}
	info.Models, info.Own, info.ModelsState, info.ModelsAt = slices.Clone(l.models), l.own, l.state, l.at
	info.AllModels = len(l.models) > 0
	if l.state == runtime.ModelsAuthRequired {
		info.LoggedIn = false
	}
	p.modelsMu.Lock()
	p.authKey = key
	p.authKnown = true
	p.authRequired = l.state == runtime.ModelsAuthRequired
	p.modelsMu.Unlock()
}

func (p *Provider) readModels(ctx context.Context, key string, cmd launch, env []string) string {
	dir, err := os.MkdirTemp("", "hermesh-models-")
	if err != nil {
		return runtime.ModelsError
	}
	defer os.RemoveAll(dir)
	proc, err := runtime.StartProc(ctx, cmd.bin, cmd.acpArgs(), dir, env)
	if err != nil {
		return runtime.ModelsError
	}
	defer proc.Stop(time.Second)
	s := newProbeSession(proc, ctx)
	go s.readLoop()
	failed := func(err error) string {
		var rpc *rpcError
		if errors.As(err, &rpc) && rpc.Code == codeAuthRequired {
			return runtime.ModelsAuthRequired
		}
		return runtime.ModelsError
	}
	res, err := s.call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false},
		"clientInfo":         map[string]any{"name": "hermesh", "version": "0.1.0"},
	})
	if err != nil {
		return failed(err)
	}
	var init struct {
		AgentCapabilities struct {
			SessionCapabilities struct {
				Options json.RawMessage `json:"options"`
				Close   json.RawMessage `json:"close"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
		AuthMethods []acpAuthMethod `json:"authMethods"`
	}
	json.Unmarshal(res, &init)
	offered := func(c json.RawMessage) bool { return len(c) > 0 && string(c) != "null" }
	if m := selectAuthMethod(p.Name(), p.Auth, init.AuthMethods, env); m != "" {
		if _, err := s.call(ctx, "authenticate", map[string]any{"methodId": m}); err != nil {
			return runtime.ModelsAuthRequired
		}
	}
	caps := init.AgentCapabilities.SessionCapabilities
	params := map[string]any{"cwd": dir, "mcpServers": []any{}}
	if offered(caps.Options) {
		res, err := s.call(ctx, "session/options", params)
		if err != nil {
			return failed(err)
		}
		o := optionsOf(res)
		models, _, ok := o.list()
		if !ok {
			return runtime.ModelsUnsupported
		}
		if len(models) == 0 {
			if strings.EqualFold(p.Name(), "qwenpaw") {
				return runtime.ModelsAuthRequired
			}
			return runtime.ModelsKnown
		}
		p.learn(key, o, true)
		p.markProbed(key)
		return ""
	}
	res, err = s.call(ctx, "session/new", params)
	if err != nil {
		return failed(err)
	}
	var r struct {
		SessionID string `json:"sessionId"`
	}
	json.Unmarshal(res, &r)
	o := optionsOf(res)
	models, _, ok := o.list()
	if !ok {
		return runtime.ModelsUnsupported
	}
	if len(models) == 0 {
		if offered(caps.Close) {
			s.call(ctx, "session/close", map[string]any{"sessionId": r.SessionID})
		}
		if strings.EqualFold(p.Name(), "qwenpaw") {
			return runtime.ModelsAuthRequired
		}
		return runtime.ModelsKnown
	}
	p.learn(key, o, true)
	if o.model != nil && o.thought != nil {
		for _, c := range o.model.values() {
			if c.Value == o.model.current() {
				continue
			}
			res, err := s.call(ctx, "session/set_config_option", map[string]any{"sessionId": r.SessionID, "configId": o.model.ID, "value": c.Value})
			if err != nil {
				break
			}
			p.learn(key, optionsOf(res), false)
		}
	}
	p.markProbed(key)
	if offered(caps.Close) {
		s.call(ctx, "session/close", map[string]any{"sessionId": r.SessionID})
	}
	return ""
}
