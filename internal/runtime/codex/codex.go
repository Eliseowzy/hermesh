// Package codex implements the long-lived Hermesh runtime.Driver for Codex
// via `codex app-server` JSON-RPC over stdio.
package codex

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

type Driver struct {
	PathEnv string
	Binary  string
	BaseEnv func() []string
}

func NewDriver(pathEnv string) *Driver { return &Driver{PathEnv: pathEnv} }

func (d *Driver) probeEnv() []string {
	if d != nil && d.BaseEnv != nil {
		return d.BaseEnv()
	}
	var pathEnv string
	if d != nil {
		pathEnv = d.PathEnv
	}
	return runtime.ProbeEnv(pathEnv)
}

func (d *Driver) buildEnv(layers ...map[string]string) []string {
	return runtime.BuildEnvFrom(d.probeEnv(), layers...)
}

func (d *Driver) Kind() string { return "codex" }

// StartsEarly: app-server is told of a folder by thread/start (cwd), not by where it runs.
func (d *Driver) StartsEarly(*sessionv1.ProviderInstanceConfig) bool { return true }

func (d *Driver) Name() string { return "codex" }

func (d *Driver) Capabilities(_ string) *sessionv1.ProviderCapabilities {
	return &sessionv1.ProviderCapabilities{
		InSessionModelSwitch:  true,
		InSessionOptionSwitch: true,
		InSessionModeSwitch:   true,
		MidTurnSteer:          true,
		LiveApproval:          true,
		LiveUserInput:         true,
		NativeResume:          true,
		NativeFork:            true,
		ConversationRollback:  true,
		SupportsImages:        true,
		SupportsFiles:         true,
		ReportsContextWindow:  true,
		SideChat:              true,
		SupportedRuntimeModes: []identityv1.RuntimeMode{
			identityv1.RuntimeMode_RUNTIME_MODE_SUPERVISED,
			identityv1.RuntimeMode_RUNTIME_MODE_AUTO_EDITS,
			identityv1.RuntimeMode_RUNTIME_MODE_AUTO,
			identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		},
	}
}

var versionRE = regexp.MustCompile(`\d+\.\d+\.\d+[-\w.]*`)

func (d *Driver) dynamicEnv() []string {
	if d == nil || d.PathEnv == "" || d.BaseEnv != nil {
		return d.probeEnv()
	}
	return nil
}

func (d *Driver) effectiveBinary(env []string) string {
	if d != nil && d.Binary != "" {
		return d.Binary
	}
	return runtime.BinaryOverride("codex", env)
}

func (d *Driver) resolveBinary(cfg *sessionv1.ProviderInstanceConfig) string {
	if cfg != nil && cfg.BinaryPath != "" {
		return cfg.BinaryPath
	}
	env := d.dynamicEnv()
	if b := d.effectiveBinary(env); b != "" {
		return b
	}
	searchPath := ""
	if d != nil && d.PathEnv != "" {
		searchPath = d.PathEnv
	} else {
		searchPath = runtime.EnvValue(env, "PATH")
	}
	home, _ := os.UserHomeDir()
	return runtime.LookPath("codex", runtime.SearchPath(searchPath),
		"/opt/homebrew/bin/codex",
		"/usr/local/bin/codex",
		filepath.Join(home, ".local/bin/codex"),
		"/Applications/ChatGPT.app/Contents/Resources/codex-cli/bin/codex",
		"/Applications/Codex.app/Contents/Resources/codex",
		filepath.Join(home, "Applications/ChatGPT.app/Contents/Resources/codex-cli/bin/codex"),
		filepath.Join(home, "Applications/Codex.app/Contents/Resources/codex"),
	)
}

func (d *Driver) Discover(ctx context.Context) runtime.Info {
	info := runtime.Info{Name: "codex"}
	bin := d.resolveBinary(nil)
	if !runtime.Exists(bin) {
		info.Problem, info.Detail = runtime.ProblemNotFound, "codex not found"
		if app := runtime.AppWithoutCLI("Codex.app", "ChatGPT.app"); app != "" && d.effectiveBinary(d.dynamicEnv()) == "" {
			info.Problem, info.Detail = runtime.ProblemAppWithoutCLI, app
		}
		return info
	}
	info.Binary = bin
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	env := d.probeEnv()
	out, problem, detail := runtime.Probe(ctx, env, bin, "--version")
	if problem != runtime.ProblemNone {
		info.Problem, info.Detail = problem, detail
		return info
	}
	info.Available = true
	info.Version = versionRE.FindString(string(out))
	login := runtime.Command(ctx, bin, "login", "status")
	login.Env = env
	baseAuth, baseLabel := loginStatusAuth(login.CombinedOutput())
	if !baseAuth {
		baseAuth, baseLabel = envAPIKeyAuth(env)
	}
	info.LoggedIn = baseAuth
	models, own, lim, cfgAuth, customEndpoint, catErr := catalog(ctx, env, bin, baseAuth, baseLabel)
	if catErr == nil {
		info.LoggedIn = cfgAuth
	}
	info.Models, info.Own, info.Limits = models, own, lim
	info.AllModels = len(info.Models) > 0 && !customEndpoint
	info.ModelsState, info.ModelsAt = runtime.ModelsKnown, time.Now()
	if len(info.Models) == 0 {
		info.ModelsState = runtime.ModelsError
		if !info.LoggedIn {
			info.ModelsState = runtime.ModelsAuthRequired
		}
	}
	return info
}

func loginStatusAuth(out []byte, err error) (bool, string) {
	if err != nil {
		return false, ""
	}
	s := string(out)
	if strings.Contains(s, "Logged in") {
		return true, "Codex Account"
	}
	if strings.Contains(strings.ToLower(s), "api key") {
		return true, "Codex API Key"
	}
	return false, ""
}

func envAPIKeyAuth(env []string) (bool, string) {
	if strings.TrimSpace(runtime.EnvValue(env, "OPENAI_API_KEY")) != "" {
		return true, "OPENAI_API_KEY"
	}
	return false, ""
}

type codexProviderConfig struct {
	Name               string            `json:"name"`
	BaseURL            string            `json:"base_url"`
	EnvKey             string            `json:"env_key"`
	BearerToken        string            `json:"experimental_bearer_token"`
	HTTPHeaders        map[string]string `json:"http_headers"`
	EnvHTTPHeaders     map[string]string `json:"env_http_headers"`
	RequiresOpenAIAuth bool              `json:"requires_openai_auth"`
}

type codexConfig struct {
	Model           string                         `json:"model"`
	ModelProvider   string                         `json:"model_provider"`
	OpenAIBaseURL   string                         `json:"openai_base_url"`
	ReasoningEffort string                         `json:"model_reasoning_effort"`
	ServiceTier     string                         `json:"service_tier"`
	ModelProviders  map[string]codexProviderConfig `json:"model_providers"`
	ShellEnvPolicy  struct {
		Set map[string]string `json:"set"`
	} `json:"shell_environment_policy"`
}

func codexConfigAuth(cfg codexConfig, env []string, baseAuth bool, baseLabel string) (auth bool, label string, customEndpoint bool) {
	mp := strings.TrimSpace(cfg.ModelProvider)
	customEndpoint = (mp != "" && mp != "openai") || strings.TrimSpace(cfg.OpenAIBaseURL) != ""
	lookup := func(key string) string {
		if v := strings.TrimSpace(runtime.EnvValue(env, key)); v != "" {
			return v
		}
		return strings.TrimSpace(cfg.ShellEnvPolicy.Set[key])
	}
	if mp == "" || mp == "openai" {
		if baseAuth {
			return true, baseLabel, customEndpoint
		}
		if lookup("OPENAI_API_KEY") != "" {
			return true, "OPENAI_API_KEY", customEndpoint
		}
		return false, "", customEndpoint
	}
	prov, ok := cfg.ModelProviders[mp]
	if !ok {
		return true, mp, true
	}
	if prov.RequiresOpenAIAuth {
		if baseAuth {
			return true, baseLabel, true
		}
		if lookup("OPENAI_API_KEY") != "" {
			return true, "OPENAI_API_KEY", true
		}
		return false, "", true
	}
	name := cmp.Or(strings.TrimSpace(prov.Name), mp)
	if ek := strings.TrimSpace(prov.EnvKey); ek != "" {
		if lookup(ek) != "" {
			return true, name, true
		}
		return false, "", true
	}
	if len(prov.EnvHTTPHeaders) > 0 {
		for _, envKey := range prov.EnvHTTPHeaders {
			if ek := strings.TrimSpace(envKey); ek != "" && lookup(ek) == "" {
				return false, "", true
			}
		}
		return true, name, true
	}
	return true, name, true
}

func appServer(ctx context.Context, env []string, bin string, do func(call func(method string, params, v any) error) error) error {
	return appServerArgs(ctx, env, bin, []string{"app-server"}, do)
}

func appServerArgs(ctx context.Context, env []string, bin string, args []string, do func(call func(method string, params, v any) error) error) error {
	cmd := runtime.Command(ctx, bin, args...)
	cmd.Env = env
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer cmd.Wait()
	defer in.Close()
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	id := 0
	call := func(method string, params, v any) error {
		id++
		b, _ := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
		if _, err := in.Write(append(b, '\n')); err != nil {
			return err
		}
		for sc.Scan() {
			var m struct {
				ID     *int            `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(sc.Bytes(), &m) != nil || m.ID == nil || *m.ID != id {
				continue
			}
			if m.Error != nil {
				return errors.New(m.Error.Message)
			}
			return json.Unmarshal(m.Result, v)
		}
		return fmt.Errorf("codex app-server ended before answering %s", method)
	}
	if err := call("initialize", map[string]any{"clientInfo": map[string]any{"name": "hermesh", "version": "0.1.0"}}, &struct{}{}); err != nil {
		return err
	}
	return do(call)
}

// Archive archives or unarchives a native Codex thread in Codex's local database.
func (d *Driver) Archive(ctx context.Context, ref string, archived bool) error {
	bin := d.resolveBinary(nil)
	if bin == "" {
		return errors.New("codex not found")
	}
	method := "thread/unarchive"
	if archived {
		method = "thread/archive"
	}
	return appServer(ctx, d.probeEnv(), bin, func(call func(string, any, any) error) error {
		err := call(method, map[string]any{"threadId": ref}, &struct{}{})
		if err != nil && strings.Contains(err.Error(), "rollout found") {
			return nil
		}
		return err
	})
}

// catalog asks Codex for its models and own settings and, when authenticated,
// then its account's rate limits (account/rateLimits/read), in one app-server
// without a turn.
func catalog(ctx context.Context, env []string, bin string, baseAuth bool, baseLabel string) (models []runtime.Model, own runtime.Settings, lim *runtime.Limits, auth bool, customEndpoint bool, err error) {
	auth = baseAuth
	err = appServer(ctx, env, bin, func(call func(string, any, any) error) error {
		var cfg codexConfig
		if models, own, cfg, err = catalogFrom(call); err != nil {
			return err
		}
		auth, _, customEndpoint = codexConfigAuth(cfg, env, baseAuth, baseLabel)
		if !auth {
			return nil
		}
		lim = limitsFrom(call)
		return nil
	})
	return models, own, lim, auth, customEndpoint, err
}

// limitsFrom asks account/rateLimits/read (Codex 0.171,
// testdata/codex-0.171-rate-limits-read.json), which answers rateLimits as
// account/rateLimits/updated tells them; nil when it says no window or fails.
func limitsFrom(call func(method string, params, v any) error) *runtime.Limits {
	var res struct {
		RateLimits rateLimits `json:"rateLimits"`
	}
	if call("account/rateLimits/read", nil, &res) != nil {
		return nil
	}
	if lim, ok := res.RateLimits.limits(); ok {
		return &lim
	}
	return nil
}

func catalogFrom(call func(method string, params, v any) error) ([]runtime.Model, runtime.Settings, codexConfig, error) {
	var own runtime.Settings
	var list struct {
		Data []struct {
			ID, DisplayName           string
			IsDefault                 bool
			DefaultReasoningEffort    string
			SupportedReasoningEfforts []struct {
				ReasoningEffort string
			}
		}
	}
	if err := call("model/list", map[string]any{}, &list); err != nil {
		return nil, own, codexConfig{}, err
	}
	var models []runtime.Model
	var defaultEfforts []string
	for _, m := range list.Data {
		x := runtime.Model{ID: m.ID, Name: m.DisplayName}
		for _, e := range m.SupportedReasoningEfforts {
			x.Efforts = append(x.Efforts, e.ReasoningEffort)
		}
		models = append(models, x)
		if m.IsDefault && own.Model == "" {
			own.Model, own.Effort = m.ID, m.DefaultReasoningEffort
			defaultEfforts = slices.Clone(x.Efforts)
		}
	}
	var cfg struct {
		Config codexConfig `json:"config"`
	}
	if err := call("config/read", map[string]any{}, &cfg); err != nil {
		return models, own, codexConfig{}, err
	}
	if m := strings.TrimSpace(cfg.Config.Model); m != "" {
		own.Model, own.Effort = m, ""
		found := false
		for _, x := range list.Data {
			if x.ID == own.Model {
				own.Effort = x.DefaultReasoningEffort
				found = true
			}
		}
		if !found {
			effs := slices.Clone(defaultEfforts)
			if len(effs) == 0 {
				effs = []string{"low", "medium", "high", "xhigh"}
			}
			if re := strings.TrimSpace(cfg.Config.ReasoningEffort); re != "" && !slices.Contains(effs, re) {
				effs = append(effs, re)
			}
			models = append(models, runtime.Model{ID: m, Name: m, Efforts: effs})
		}
	}
	if cfg.Config.ReasoningEffort != "" {
		own.Effort = cfg.Config.ReasoningEffort
	}
	own.Speed = identityv1.AgentSpeed_AGENT_SPEED_STANDARD
	if cfg.Config.ServiceTier == "priority" || cfg.Config.ServiceTier == "fast" {
		own.Speed = identityv1.AgentSpeed_AGENT_SPEED_FAST
	}
	return models, own, cfg.Config, nil
}

func (d *Driver) Probe(ctx context.Context, cfg *sessionv1.ProviderInstanceConfig, _ string) runtime.ProbeResult {
	bin := d.resolveBinary(cfg)
	if !runtime.Exists(bin) {
		return runtime.ProbeResult{
			Installed:            false,
			Compatibility:        sessionv1.CompatibilityStatus_COMPATIBILITY_STATUS_UNSUPPORTED,
			CompatibilityMessage: "codex CLI not found on PATH",
		}
	}
	pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var instEnv map[string]string
	args := []string{"app-server"}
	if cfg != nil {
		instEnv = cfg.Env
		if len(cfg.LaunchArgs) > 0 {
			args = slices.Clone(cfg.LaunchArgs)
		}
	}
	env := d.buildEnv(instEnv)
	out, prob, detail := runtime.Probe(pctx, env, bin, "--version")
	if prob != runtime.ProblemNone {
		return runtime.ProbeResult{
			Installed:            true,
			Binary:               bin,
			Compatibility:        sessionv1.CompatibilityStatus_COMPATIBILITY_STATUS_BROKEN,
			CompatibilityMessage: detail,
		}
	}
	res := runtime.ProbeResult{
		Installed:     true,
		Binary:        bin,
		Version:       versionRE.FindString(string(out)),
		Compatibility: sessionv1.CompatibilityStatus_COMPATIBILITY_STATUS_SUPPORTED,
	}
	login := runtime.Command(pctx, bin, "login", "status")
	login.Env = env
	auth, label := loginStatusAuth(login.CombinedOutput())
	if !auth {
		auth, label = envAPIKeyAuth(env)
		var ccfg struct {
			Config codexConfig `json:"config"`
		}
		if appServerArgs(pctx, env, bin, args, func(call func(string, any, any) error) error {
			return call("config/read", map[string]any{}, &ccfg)
		}) == nil {
			auth, label, _ = codexConfigAuth(ccfg.Config, env, auth, label)
		}
	}
	res.Authenticated = auth
	res.AuthLabel = label
	return res
}

func mapSandboxAndPolicy(readOnly bool, rm identityv1.RuntimeMode, im sessionv1.InteractionMode) (sandbox, approvalPolicy string) {
	if readOnly {
		return "read-only", "never"
	}
	if im == sessionv1.InteractionMode_INTERACTION_MODE_PLAN {
		return "read-only", "on-request"
	}
	switch rm {
	case identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS:
		return "danger-full-access", "never"
	case identityv1.RuntimeMode_RUNTIME_MODE_SUPERVISED:
		return "workspace-write", "untrusted"
	default:
		return "workspace-write", "on-request"
	}
}

func (d *Driver) StartSession(ctx context.Context, spec runtime.StartSpec) (runtime.Session, error) {
	bin := d.resolveBinary(spec.Instance)
	if !runtime.Exists(bin) {
		return nil, runtime.Fail(sessionv1.FailureKind_FAILURE_KIND_START_FAILED, "codex CLI not found")
	}
	var instEnv map[string]string
	var args = []string{"app-server"}
	if spec.Instance != nil {
		instEnv = spec.Instance.Env
		if len(spec.Instance.LaunchArgs) > 0 {
			args = slices.Clone(spec.Instance.LaunchArgs)
		}
	}
	env := d.buildEnv(instEnv, spec.ExtraEnv)
	spec.Timeline.Mark("resolve")
	proc, err := runtime.StartProc(ctx, bin, args, spec.Workdir, env)
	if err != nil {
		return nil, err
	}
	spec.Timeline.Mark("spawn")
	sessCtx, sessCancel := context.WithCancel(ctx)
	s := &session{
		proc:             proc,
		spec:             spec,
		pendingInitTitle: spec.Title,
		events:           make(chan runtime.Event, 256),
		pending:          map[int64]chan rpcRes{},
		runningCmds:      map[string]*codexCmdState{},
		bgCmds:           map[string]*codexCmdState{},
		bgSubagents:      map[string]*codexSubagentState{},
		sandboxes:        map[string]json.RawMessage{},
		fileChanges:      map[string][]fileChange{},
		serverReqs:       map[string]context.CancelFunc{},
		selection:        proto.Clone(spec.Selection).(*sessionv1.ModelSelection),
		effectiveMode:    spec.EffectiveMode,
		interactionMode:  spec.InteractionMode,
		sessionCtx:       sessCtx,
		sessionCancel:    sessCancel,
		turnCtx:          sessCtx,
	}
	s.alive.Store(true)
	go s.readLoop()

	startCtx := cmp.Or(spec.StartCtx, ctx)
	// thread/backgroundTerminals/list and terminate are experimental: without
	// experimentalApi Codex refuses them.
	hello, err := s.call(startCtx, "initialize", map[string]any{
		"clientInfo":   map[string]any{"name": "hermesh", "version": "2.0.0"},
		"capabilities": map[string]any{"experimentalApi": true},
	})
	if err != nil {
		proc.Stop(time.Second)
		return nil, fmt.Errorf("codex initialize: %w", err)
	}
	_ = s.notify("initialized", nil)
	spec.Timeline.Mark("initialize")
	if spec.WorkdirReady != nil {
		if err := spec.WorkdirReady(startCtx); err != nil {
			proc.Stop(time.Second)
			return nil, err
		}
		spec.Timeline.Mark("workspace_wait")
	}

	sandbox, approval := mapSandboxAndPolicy(spec.ReadOnly, spec.EffectiveMode, spec.InteractionMode)
	params := map[string]any{
		"cwd":            spec.Workdir,
		"sandbox":        sandbox,
		"approvalPolicy": approval,
	}
	if sys := strings.TrimSpace(spec.SystemPrompt); sys != "" {
		params["developerInstructions"] = sys
	}
	applyThreadSelectionParams(params, spec.Selection, spec.MCPServers, sandbox, spec.ExtraEnv)
	if spec.ReadOnly {
		var h struct {
			UserAgent string `json:"userAgent"` // "hermesh/0.180.0 (…"
		}
		_ = json.Unmarshal(hello, &h)
		err := runtime.CheckSideChatVersion("Codex", readOnlyMinVersion, versionRE.FindString(h.UserAgent))
		if err == nil {
			err = s.applyReadOnlyParams(startCtx, params, env)
		}
		if err != nil {
			proc.Stop(time.Second)
			return nil, err
		}
	}

	method := "thread/start"
	if spec.ResumeCursor != "" {
		params["threadId"] = spec.ResumeCursor
		_, _ = s.call(startCtx, "thread/unarchive", map[string]any{"threadId": spec.ResumeCursor})
		if spec.ForkOnResume {
			method = "thread/fork"
			if spec.ResumeAtItemID != "" {
				params["lastTurnId"] = spec.ResumeAtItemID
			}
		} else {
			method = "thread/resume"
		}
	}
	forked := false
	raw, err := s.call(startCtx, method, params)
	if err != nil && method == "thread/resume" && strings.Contains(strings.ToLower(err.Error()), "active writer") {
		for attempt := 0; attempt < 3 && err != nil; attempt++ {
			select {
			case <-startCtx.Done():
				proc.Stop(time.Second)
				return nil, startCtx.Err()
			case <-time.After(200 * time.Millisecond):
			}
			raw, err = s.call(startCtx, "thread/resume", params)
		}
		if err != nil && strings.Contains(strings.ToLower(err.Error()), "active writer") {
			method = "thread/fork"
			raw, err = s.call(startCtx, "thread/fork", params)
			if err == nil {
				forked = true
			}
		}
	}
	if err != nil {
		proc.Stop(time.Second)
		if method == "thread/resume" && runtime.IsResumeRejected(err.Error()) {
			return nil, runtime.Fail(sessionv1.FailureKind_FAILURE_KIND_RESUME_REJECTED, err.Error())
		}
		return nil, fmt.Errorf("codex %s: %w", method, err)
	}
	var tr struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
		Model           string          `json:"model"`
		ReasoningEffort string          `json:"reasoningEffort"`
		Sandbox         json.RawMessage `json:"sandbox"`
	}
	_ = json.Unmarshal(raw, &tr)
	if tr.Thread.ID == "" {
		proc.Stop(time.Second)
		return nil, errors.New("codex returned empty thread id")
	}
	s.mu.Lock() // readLoop reads it to tell the thread's notifications from its subagents'
	s.codexThreadID = tr.Thread.ID
	s.mu.Unlock()
	s.sandbox = sandbox
	if len(tr.Sandbox) > 0 && string(tr.Sandbox) != "null" {
		s.sandboxes[sandbox] = tr.Sandbox
	}
	if spec.ResumeCursor != "" {
		spec.Timeline.Mark("session_resume")
	} else {
		spec.Timeline.Mark("session_new")
	}
	s.emit(runtime.Event{
		Kind:         runtime.EventNativeSession,
		NativeID:     tr.Thread.ID,
		ResumeCursor: tr.Thread.ID,
		Model:        tr.Model,
		Effort:       tr.ReasoningEffort,
	})
	if forked {
		s.emit(runtime.Event{
			Kind:      runtime.EventNotice,
			Text:      "Thread is open in another Codex program; continued in a copy of the conversation.",
			ErrorCode: "forked_copy",
		})
	}
	if method == "thread/resume" {
		s.syncResumedBackgroundTerminals(ctx)
	}
	s.proc.SnapshotBaseline()
	spec.Timeline.Mark("proc_baseline")
	return s, nil
}

// readOnlyMinVersion is the first Codex whose permission profiles extend another and deny a path.
const readOnlyMinVersion = "0.133.0"

// applyReadOnlyParams leaves a read-only thread nothing that acts outside the sandbox: no MCP servers, connectors,
// plugins or web search of the owner's. The sandbox itself, which its sub-agents have too, is a profile that denies
// reading a file: Codex runs a command the owner has always allowed (~/.codex/rules) outside any other, and this one
// also keeps its own credentials from the agent.
func (s *session) applyReadOnlyParams(ctx context.Context, params map[string]any, env []string) error {
	raw, err := s.call(ctx, "config/read", map[string]any{"cwd": s.spec.Workdir})
	var cfg struct {
		Config struct {
			MCPServers map[string]json.RawMessage `json:"mcp_servers"`
		} `json:"config"`
	}
	if err == nil {
		err = json.Unmarshal(raw, &cfg)
	}
	if err != nil {
		return fmt.Errorf("codex config/read: %w", err)
	}
	config, _ := params["config"].(map[string]any)
	if config == nil {
		config = map[string]any{}
		params["config"] = config
	}
	servers := map[string]any{}
	for name := range cfg.Config.MCPServers {
		servers[name] = map[string]any{"enabled": false}
	}
	config["mcp_servers"] = servers
	config["web_search"] = "disabled"
	config["features"] = map[string]any{"apps": false, "plugins": false}
	home := runtime.EnvValue(env, "CODEX_HOME")
	if home == "" {
		dir, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		home = filepath.Join(dir, ".codex")
	}
	delete(params, "sandbox") // it would set the profile aside
	config["default_permissions"] = "hermesh"
	config["permissions"] = map[string]any{"hermesh": map[string]any{
		"extends":    ":read-only",
		"filesystem": map[string]any{filepath.Join(home, "auth.json"): "deny"},
	}}
	return nil
}

func applyThreadSelectionParams(params map[string]any, sel *sessionv1.ModelSelection, mcpServers []runtime.MCPServer, sandbox string, extraEnv map[string]string) {
	config := map[string]any{}
	if sel != nil {
		if sel.Model != "" && sel.Model != "default" {
			params["model"] = sel.Model
		}
		if eff := runtime.SelectionEffort(sel); eff != "" {
			config["model_reasoning_effort"] = eff
		}
		if fast, ok := runtime.SelectionFastMode(sel); ok {
			if fast {
				params["serviceTier"] = "fast"
			} else {
				params["serviceTier"] = nil
			}
		}
	}
	if len(mcpServers) > 0 {
		servers := map[string]any{}
		for _, m := range mcpServers {
			servers[m.Name] = map[string]any{"command": m.Command, "args": m.Args, "env": m.Env}
		}
		config["mcp_servers"] = servers
	}
	if sock := strings.TrimSpace(extraEnv["HERMESH_TOOLS_SOCKET"]); sock != "" {
		// Codex's default shell_environment_policy scrubs *TOKEN*/*KEY*/*SECRET*
		// variables (stripping HERMESH_TOOLS_TOKEN), and login shells (-lc) run
		// ~/.zprofile / path_helper which can reorder an older global hermesh
		// ahead of <session-bin>/hermesh.
		setEnv := map[string]string{"HERMESH_TOOLS_SOCKET": sock}
		for _, k := range []string{"HERMESH_TOOLS_TOKEN", "HERMESH_SESSION", "PATH"} {
			if v := extraEnv[k]; v != "" {
				setEnv[k] = v
			}
		}
		config["allow_login_shell"] = false
		config["shell_environment_policy"] = map[string]any{"set": setEnv}
		if sandbox != "danger-full-access" && filepath.IsAbs(sock) && !strings.HasPrefix(sock, `\\`) {
			baseProfile := ":workspace"
			if sandbox == "read-only" {
				baseProfile = ":read-only"
			}
			unixSockets := map[string]any{filepath.Clean(sock): "allow"}
			if resolved, err := filepath.EvalSymlinks(sock); err == nil && resolved != "" {
				unixSockets[resolved] = "allow"
			}
			// Top-level "sandbox" overrides default_permissions and clears
			// activePermissionProfile in Codex app-server, so let the named
			// profile carry both the base sandbox (:workspace / :read-only)
			// and the local AF_UNIX tools socket allowlist without opening internet.
			delete(params, "sandbox")
			config["features"] = map[string]any{"network_proxy": true}
			config["default_permissions"] = "hermesh"
			config["permissions"] = map[string]any{
				"hermesh": map[string]any{
					"extends": baseProfile,
					"network": map[string]any{
						"enabled":      true,
						"mode":         "limited",
						"unix_sockets": unixSockets,
					},
				},
			}
		}
	}
	if len(config) > 0 {
		params["config"] = config
	}
}

func applyTurnSelectionParams(params map[string]any, sel *sessionv1.ModelSelection) {
	if sel == nil {
		return
	}
	if sel.Model != "" && sel.Model != "default" {
		params["model"] = sel.Model
	}
	if eff := runtime.SelectionEffort(sel); eff != "" {
		params["effort"] = eff
	}
	if fast, ok := runtime.SelectionFastMode(sel); ok {
		if fast {
			params["serviceTier"] = "fast"
		} else {
			params["serviceTier"] = nil
		}
	}
}

type rpcRes struct {
	result json.RawMessage
	err    error
}

type codexCmdState struct {
	itemID       string
	processID    string
	command      string
	output       string
	startedAt    time.Time
	lastEmit     time.Time
	preTaskProcs map[int]int64
}

type codexSubagentState struct {
	threadID string
	itemID   string
	title    string
	running  bool
	// lastText is its latest message: its final reply, once its turn ends.
	lastText string
}

func tailUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

type session struct {
	proc          *runtime.Proc
	spec          runtime.StartSpec
	codexThreadID string
	events        chan runtime.Event
	alive         atomic.Bool
	nextID        atomic.Int64
	itemSeq       atomic.Uint64
	closeOnce     sync.Once

	emitMu       sync.RWMutex
	eventsClosed bool

	titleMu          sync.Mutex
	pendingInitTitle string
	initTitleDone    chan struct{}

	mu                      sync.Mutex
	pending                 map[int64]chan rpcRes
	sessionCtx              context.Context
	sessionCancel           context.CancelFunc
	turnCtx                 context.Context
	turnID                  string
	startingTurn            bool
	compacting              bool
	compactCanceled         bool
	compactTurnID           string
	compactDone             chan error
	compactCancelGrace      time.Duration
	abandonedCompactTurnIDs map[string]struct{}
	turnCompleted           bool
	msgItemID               string
	msgUsed                 bool
	lastTurnErr             string
	retryNotice             atomic.Value                   // string
	runningCmds             map[string]*codexCmdState      // itemId -> running command state
	bgCmds                  map[string]*codexCmdState      // taskId (itemId or processId) -> background terminal state
	bgSubagents             map[string]*codexSubagentState // child threadId -> background subagent state
	selection               *sessionv1.ModelSelection
	effectiveMode           identityv1.RuntimeMode
	interactionMode         sessionv1.InteractionMode
	sandbox                 string                        // the sandbox mode the thread runs with
	sandboxes               map[string]json.RawMessage    // sandbox mode -> the policy Codex answered for it
	fileChanges             map[string][]fileChange       // fileChange itemId -> its changes, for its approval
	serverReqs              map[string]context.CancelFunc // Codex's pending requests to us, by id
	usage, turnBase         tokenCounts                   // the thread's token totals: now, and when this turn started
}

type fileChange struct {
	Path string `json:"path"`
	Diff string `json:"diff"`
}

type tokenCounts struct {
	TotalTokens       uint64 `json:"totalTokens"`
	InputTokens       uint64 `json:"inputTokens"`
	CachedInputTokens uint64 `json:"cachedInputTokens"`
	OutputTokens      uint64 `json:"outputTokens"`
}

func (s *session) gateCtx() context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.turnID != "" && s.turnCtx != nil && s.turnCtx.Err() == nil {
		return s.turnCtx
	}
	if s.sessionCtx != nil {
		return s.sessionCtx
	}
	return context.Background()
}

func (s *session) Events() <-chan runtime.Event { return s.events }
func (s *session) Alive() bool                  { return s.alive.Load() }
func (s *session) Diagnose() runtime.Diagnosis {
	d := s.proc.Diagnose()
	notice, _ := s.retryNotice.Load().(string)
	if notice != "" {
		notice = runtime.Redact(notice)
		if d.Stderr != "" {
			if !strings.HasSuffix(d.Stderr, notice) {
				d.Stderr += "\n" + notice
			}
		} else {
			d.Stderr = notice
		}
	}
	return d
}
func (s *session) SampleLiveness() (time.Time, uint64, bool) { return s.proc.SampleLiveness() }
func (s *session) OOMKilled() bool                           { return s.proc.OOMKilled() }

func (s *session) PendingWakeup() bool {
	s.mu.Lock()
	inTurn := s.turnID != ""
	s.mu.Unlock()
	return inTurn
}

func (s *session) flushInitialTitleAsync() {
	s.titleMu.Lock()
	defer s.titleMu.Unlock()
	if s.pendingInitTitle == "" {
		return
	}
	title := s.pendingInitTitle
	s.pendingInitTitle = ""
	s.pipelineInitialTitleLocked(title)
}

func (s *session) pipelineInitialTitleLocked(title string) {
	id := s.nextID.Add(1)
	ch := make(chan rpcRes, 1)
	done := make(chan struct{})
	s.mu.Lock()
	s.pending[id] = ch
	s.mu.Unlock()
	if err := s.writeJSON(map[string]any{
		"id":     id,
		"method": "thread/name/set",
		"params": map[string]any{"threadId": s.codexThreadID, "name": title},
	}); err != nil {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
		close(done)
		s.initTitleDone = done
		return
	}
	s.initTitleDone = done
	go func() {
		defer close(done)
		select {
		case <-ch:
		case <-s.sessionCtx.Done():
			s.mu.Lock()
			delete(s.pending, id)
			s.mu.Unlock()
		case <-s.proc.Done():
		}
	}()
}

func (s *session) SetTitle(ctx context.Context, title string) error {
	if s.codexThreadID == "" || title == "" {
		return nil
	}
	s.titleMu.Lock()
	defer s.titleMu.Unlock()
	if s.pendingInitTitle != "" {
		initTitle := s.pendingInitTitle
		s.pendingInitTitle = ""
		if _, err := s.call(ctx, "thread/name/set", map[string]any{"threadId": s.codexThreadID, "name": initTitle}); err != nil {
			return err
		}
	}
	if s.initTitleDone != nil {
		select {
		case <-s.initTitleDone:
		case <-ctx.Done():
			return ctx.Err()
		case <-s.proc.Done():
			return fmt.Errorf("codex exited: %v", s.proc.Err())
		}
	}
	_, err := s.call(ctx, "thread/name/set", map[string]any{"threadId": s.codexThreadID, "name": title})
	return err
}

func (s *session) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.proc.WriteLine(b)
}

func (s *session) notify(method string, params any) error {
	m := map[string]any{"method": method}
	if params != nil {
		m["params"] = params
	}
	return s.writeJSON(m)
}

func (s *session) sendRPC(method string, params any) (int64, chan rpcRes, error) {
	id := s.nextID.Add(1)
	ch := make(chan rpcRes, 1)
	s.mu.Lock()
	s.pending[id] = ch
	s.mu.Unlock()
	if err := s.writeJSON(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
		return 0, nil, err
	}
	return id, ch, nil
}

func (s *session) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id, ch, err := s.sendRPC(method, params)
	if err != nil {
		return nil, err
	}
	select {
	case r := <-ch:
		return r.result, r.err
	case <-ctx.Done():
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
		return nil, ctx.Err()
	case <-s.proc.Done():
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
		return nil, fmt.Errorf("codex exited: %v", s.proc.Err())
	}
}

func buildTurnInput(text string, atts []runtime.TurnAttachment) []any {
	out := []any{map[string]any{"type": "text", "text": text}}
	for _, a := range atts {
		if strings.HasPrefix(a.MimeType, "image/") && a.Path != "" {
			out = append(out, map[string]any{"type": "localImage", "path": a.Path})
		} else if a.Path != "" {
			out = append(out, map[string]any{"type": "text", "text": fmt.Sprintf("[Attached: %s]", a.Path)})
		}
	}
	return out
}

func (s *session) StartTurn(ctx context.Context, in runtime.TurnInput) error {
	if !s.Alive() {
		return runtime.ErrSessionClosed
	}
	s.mu.Lock()
	if s.compacting {
		s.mu.Unlock()
		return errors.New("context compaction is in progress")
	}
	s.startingTurn = true
	s.turnCtx = ctx
	s.retryNotice.Store("")
	if in.Selection != nil {
		s.selection = proto.Clone(in.Selection).(*sessionv1.ModelSelection)
	}
	if in.EffectiveMode != identityv1.RuntimeMode_RUNTIME_MODE_UNSPECIFIED {
		s.effectiveMode = in.EffectiveMode
	}
	if in.InteractionMode != sessionv1.InteractionMode_INTERACTION_MODE_UNSPECIFIED {
		s.interactionMode = in.InteractionMode
	}
	sel := s.selection
	rm, im := s.effectiveMode, s.interactionMode
	s.msgItemID = fmt.Sprintf("msg_%d", s.itemSeq.Add(1))
	s.msgUsed = false
	s.lastTurnErr = ""
	s.turnCompleted = false
	s.turnBase = s.usage
	curSandbox := s.sandbox
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.startingTurn = false
		s.mu.Unlock()
	}()

	sandbox, approval := mapSandboxAndPolicy(s.spec.ReadOnly, rm, im)
	params := map[string]any{
		"threadId":       s.codexThreadID,
		"input":          buildTurnInput(in.Prompt, in.Attachments),
		"approvalPolicy": approval,
	}
	if sandbox != curSandbox {
		params["sandboxPolicy"] = s.sandboxPolicy(ctx, sandbox)
	}
	applyTurnSelectionParams(params, sel)

	res, err := s.call(ctx, "turn/start", params)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.sandbox = sandbox
	s.mu.Unlock()
	var tr struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(res, &tr)
	if tr.Turn.ID != "" {
		s.mu.Lock()
		if !s.turnCompleted {
			s.turnID = tr.Turn.ID
		}
		s.mu.Unlock()
		s.emit(runtime.Event{
			Kind:             runtime.EventTurnAnchor,
			NativeUserItemID: tr.Turn.ID,
			NativeLastItemID: tr.Turn.ID,
		})
	}
	return nil
}

// sandboxPolicy is turn/start's sandboxPolicy for a sandbox mode, as turn/start
// takes no mode: the policy Codex answered for that mode when the thread
// started, else the mode's own, a workspace-write one with the
// sandbox_workspace_write settings thread/start would have applied.
func (s *session) sandboxPolicy(ctx context.Context, mode string) any {
	s.mu.Lock()
	p, ok := s.sandboxes[mode]
	s.mu.Unlock()
	if ok {
		return p
	}
	switch mode {
	case "danger-full-access":
		return map[string]any{"type": "dangerFullAccess"}
	case "read-only":
		return map[string]any{"type": "readOnly"}
	}
	policy := map[string]any{"type": "workspaceWrite"}
	var cfg struct {
		Config struct {
			WorkspaceWrite *struct {
				WritableRoots       []string `json:"writable_roots"`
				NetworkAccess       bool     `json:"network_access"`
				ExcludeTmpdirEnvVar bool     `json:"exclude_tmpdir_env_var"`
				ExcludeSlashTmp     bool     `json:"exclude_slash_tmp"`
			} `json:"sandbox_workspace_write"`
		} `json:"config"`
	}
	if raw, err := s.call(ctx, "config/read", map[string]any{"cwd": s.spec.Workdir}); err == nil && json.Unmarshal(raw, &cfg) == nil && cfg.Config.WorkspaceWrite != nil {
		w := cfg.Config.WorkspaceWrite
		if len(w.WritableRoots) > 0 {
			policy["writableRoots"] = w.WritableRoots
		}
		policy["networkAccess"] = w.NetworkAccess
		policy["excludeTmpdirEnvVar"] = w.ExcludeTmpdirEnvVar
		policy["excludeSlashTmp"] = w.ExcludeSlashTmp
	}
	return policy
}

func (s *session) Steer(ctx context.Context, text string, atts []runtime.TurnAttachment) error {
	s.mu.Lock()
	tid := s.turnID
	s.mu.Unlock()
	if tid == "" {
		return errors.New("no active turn to steer")
	}
	_, err := s.call(ctx, "turn/steer", map[string]any{
		"threadId":       s.codexThreadID,
		"expectedTurnId": tid,
		"input":          buildTurnInput(text, atts),
	})
	return err
}

func (s *session) SetSelection(_ context.Context, sel *sessionv1.ModelSelection) error {
	s.mu.Lock()
	s.selection = proto.Clone(sel).(*sessionv1.ModelSelection)
	s.mu.Unlock()
	return nil
}

func (s *session) SetModes(_ context.Context, rm identityv1.RuntimeMode, im sessionv1.InteractionMode) error {
	s.mu.Lock()
	s.effectiveMode = rm
	s.interactionMode = im
	s.mu.Unlock()
	return nil
}

func (s *session) Interrupt(ctx context.Context) error {
	s.mu.Lock()
	tid := s.turnID
	s.mu.Unlock()
	if tid == "" {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := s.call(cctx, "turn/interrupt", map[string]any{"threadId": s.codexThreadID, "turnId": tid})
	return err
}

const defaultCompactCancelGrace = 5 * time.Second

func (s *session) compactGrace() time.Duration {
	s.mu.Lock()
	d := s.compactCancelGrace
	s.mu.Unlock()
	if d > 0 {
		return d
	}
	return defaultCompactCancelGrace
}

func (s *session) clearCompactLocked() chan error {
	done := s.compactDone
	s.compacting = false
	s.compactCanceled = false
	s.compactTurnID = ""
	s.compactDone = nil
	return done
}

func (s *session) finishCompact(err error) {
	s.mu.Lock()
	done := s.clearCompactLocked()
	if done != nil {
		select {
		case done <- err:
		default:
		}
	}
	s.mu.Unlock()
}

func (s *session) finishCompactIf(target chan error, err error) {
	s.mu.Lock()
	if s.compactDone != target {
		s.mu.Unlock()
		return
	}
	done := s.clearCompactLocked()
	if done != nil {
		select {
		case done <- err:
		default:
		}
	}
	s.mu.Unlock()
}

func (s *session) abandonCompactIf(target chan error, err error) {
	s.mu.Lock()
	if s.compactDone != target {
		s.mu.Unlock()
		return
	}
	if s.compactTurnID != "" {
		if s.abandonedCompactTurnIDs == nil {
			s.abandonedCompactTurnIDs = map[string]struct{}{}
		}
		s.abandonedCompactTurnIDs[s.compactTurnID] = struct{}{}
	}
	done := s.clearCompactLocked()
	if done != nil {
		select {
		case done <- err:
		default:
		}
	}
	s.mu.Unlock()
}

func (s *session) interruptCompactTurn(tid string) {
	if tid == "" || !s.Alive() {
		return
	}
	ictx, icancel := context.WithTimeout(context.Background(), s.compactGrace())
	defer icancel()
	_, _ = s.call(ictx, "turn/interrupt", map[string]any{
		"threadId": s.codexThreadID,
		"turnId":   tid,
	})
}

func (s *session) cancelCompact(done chan error, rpcID int64, rpcCh chan rpcRes, cancelErr error) error {
	defer func() {
		if rpcID != 0 {
			s.mu.Lock()
			delete(s.pending, rpcID)
			s.mu.Unlock()
		}
	}()
	s.mu.Lock()
	if !s.compacting || s.compactDone != done {
		s.mu.Unlock()
		select {
		case err := <-done:
			return err
		default:
			return cancelErr
		}
	}
	s.compactCanceled = true
	tid := s.compactTurnID
	s.mu.Unlock()

	if tid != "" {
		go s.interruptCompactTurn(tid)
	}

	timer := time.NewTimer(s.compactGrace())
	defer timer.Stop()
	for {
		select {
		case <-done:
			return cancelErr
		case r := <-rpcCh:
			rpcCh = nil
			if r.err != nil {
				// In-flight thread/compact/start was rejected by Codex; no turn will start.
				s.finishCompactIf(done, cancelErr)
				return cancelErr
			}
		case <-s.proc.Done():
			s.finishCompactIf(done, runtime.ErrSessionClosed)
			return cancelErr
		case <-timer.C:
			s.abandonCompactIf(done, cancelErr)
			return cancelErr
		}
	}
}

// Compact compacts the thread's context on request (runtime.Compacter): Codex summarizes the
// conversation so far in a turn of its own, and reports the contextCompaction item when it is done.
// Compaction runs isolated from user turns: its turn/started and turn/completed notifications do
// not touch user turn state or emit EventTurnCompleted.
func (s *session) Compact(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.Alive() {
		return runtime.ErrSessionClosed
	}
	if s.codexThreadID == "" {
		return errors.New("codex thread not initialized")
	}
	done := make(chan error, 1)
	s.mu.Lock()
	if s.turnID != "" || s.startingTurn || s.compacting {
		s.mu.Unlock()
		return errors.New("the agent is working; compact after its turn ends")
	}
	s.compacting = true
	s.compactCanceled = false
	s.compactTurnID = ""
	s.compactDone = done
	s.lastTurnErr = ""
	s.mu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	rpcID, rpcCh, err := s.sendRPC("thread/compact/start", map[string]any{"threadId": s.codexThreadID})
	if err != nil {
		s.finishCompactIf(done, err)
		return err
	}
	select {
	case r := <-rpcCh:
		if r.err != nil {
			// Codex rejected thread/compact/start via JSON-RPC error; no turn will start.
			s.finishCompactIf(done, r.err)
			return r.err
		}
	case err := <-done:
		s.mu.Lock()
		delete(s.pending, rpcID)
		s.mu.Unlock()
		return err
	case <-cctx.Done():
		cancelErr := cctx.Err()
		if ctx.Err() != nil {
			cancelErr = ctx.Err()
		}
		return s.cancelCompact(done, rpcID, rpcCh, cancelErr)
	case <-s.proc.Done():
		s.mu.Lock()
		delete(s.pending, rpcID)
		s.mu.Unlock()
		s.finishCompactIf(done, runtime.ErrSessionClosed)
		return runtime.ErrSessionClosed
	}

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return s.cancelCompact(done, 0, nil, ctx.Err())
	case <-s.proc.Done():
		s.finishCompactIf(done, runtime.ErrSessionClosed)
		return runtime.ErrSessionClosed
	}
}

func (s *session) RewindConversation(ctx context.Context, targetUserItemID, _ string) (bool, error) {
	if !s.Alive() || s.codexThreadID == "" || strings.TrimSpace(targetUserItemID) == "" {
		return false, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := s.call(cctx, "thread/revert", map[string]any{
		"threadId":     s.codexThreadID,
		"beforeTurnId": targetUserItemID,
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *session) syncResumedBackgroundTerminals(ctx context.Context) {
	lctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	raw, err := s.call(lctx, "thread/backgroundTerminals/list", map[string]any{
		"threadId": s.codexThreadID,
	})
	if err != nil || len(raw) == 0 {
		return
	}
	var page struct {
		Data []struct {
			ProcessID string `json:"processId"`
			Command   string `json:"command"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &page) != nil {
		return
	}
	var events []runtime.Event
	s.mu.Lock()
	for _, t := range page.Data {
		pid := strings.TrimSpace(t.ProcessID)
		if pid == "" {
			continue
		}
		cmd := strings.TrimSpace(t.Command)
		if cmd == "" {
			cmd = "background terminal " + pid
		}
		if s.bgCmds[pid] == nil {
			s.bgCmds[pid] = &codexCmdState{itemID: pid, processID: pid, command: cmd}
			events = append(events, runtime.Event{
				Kind:                runtime.EventBackgroundTask,
				TaskID:              pid,
				ToolName:            cmd,
				Command:             cmd,
				BackgroundKind:      sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON,
				BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING,
				BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
				BackgroundAwaited:   false,
			})
		}
	}
	s.mu.Unlock()
	for _, ev := range events {
		s.emit(ev)
	}
}

func (s *session) StopBackgroundTask(ctx context.Context, taskID string) error {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	taskID = strings.TrimSpace(taskID)

	s.mu.Lock()
	var targets []*codexCmdState
	var subTargets []*codexSubagentState
	if taskID != "" {
		if st := s.bgCmds[taskID]; st != nil {
			targets = append(targets, st)
			delete(s.bgCmds, taskID)
		} else if sub := s.bgSubagents[taskID]; sub != nil {
			if sub.running {
				sub.running = false
				subTargets = append(subTargets, sub)
			}
		} else {
			for k, st := range s.bgCmds {
				if st != nil && st.processID == taskID {
					targets = append(targets, st)
					delete(s.bgCmds, k)
					break
				}
			}
			if len(targets) == 0 {
				targets = append(targets, &codexCmdState{itemID: taskID, processID: taskID})
			}
		}
	} else {
		for k, st := range s.bgCmds {
			targets = append(targets, st)
			delete(s.bgCmds, k)
		}
		for _, sub := range s.bgSubagents {
			if sub != nil && sub.running {
				sub.running = false
				subTargets = append(subTargets, sub)
			}
		}
	}
	hasActiveTurn := s.turnID != ""
	s.mu.Unlock()

	var firstErr error
	for _, sub := range subTargets {
		s.emit(runtime.Event{
			Kind:                runtime.EventBackgroundTask,
			TaskID:              sub.threadID,
			ItemID:              sub.itemID,
			ToolName:            sub.title,
			Text:                "stopped by user",
			ExitCode:            130,
			HasExitCode:         true,
			BackgroundKind:      sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SUBAGENT,
			BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED,
			BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SESSION,
			BackgroundAwaited:   false,
		})
	}
	for _, st := range targets {
		procID := st.processID
		if procID == "" {
			procID = st.itemID
		}
		_, err := s.call(cctx, "thread/backgroundTerminals/terminate", map[string]any{
			"threadId":  s.codexThreadID,
			"processId": procID,
		})
		if err != nil && firstErr == nil {
			firstErr = err
		}
		s.emit(runtime.Event{
			Kind:                runtime.EventBackgroundTask,
			TaskID:              st.itemID,
			ItemID:              st.itemID,
			ToolName:            st.command,
			Command:             st.command,
			Output:              st.output,
			Text:                "stopped by user",
			ExitCode:            130,
			HasExitCode:         true,
			BackgroundKind:      sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON,
			BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED,
			BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
			BackgroundAwaited:   false,
		})
		if st.itemID != "" {
			s.emit(runtime.Event{
				Kind:        runtime.EventToolCompleted,
				ItemID:      st.itemID,
				ToolName:    "CommandExecution",
				Command:     st.command,
				ExitCode:    130,
				HasExitCode: true,
				Output:      st.output,
			})
		}
	}
	if (taskID == "" || len(subTargets) > 0) && hasActiveTurn {
		if err := s.Interrupt(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *session) ForceStop() error {
	s.alive.Store(false)
	if s.sessionCancel != nil {
		s.sessionCancel()
	}
	s.closeOnce.Do(func() { s.proc.Stop(0) })
	return nil
}

func (s *session) Close() error {
	s.alive.Store(false)
	if s.sessionCancel != nil {
		s.sessionCancel()
	}
	s.closeOnce.Do(func() { s.proc.Stop(2 * time.Second) })
	return nil
}

func (s *session) emit(ev runtime.Event) {
	switch ev.Kind {
	case runtime.EventNativeSession, runtime.EventUsage, runtime.EventNotice:
	default:
		s.retryNotice.Store("")
	}
	s.emitMu.RLock()
	defer s.emitMu.RUnlock()
	if s.eventsClosed {
		return
	}
	select {
	case s.events <- ev:
	case <-s.proc.Done():
	}
}

func (s *session) closeEvents() {
	s.emitMu.Lock()
	if !s.eventsClosed {
		s.eventsClosed = true
		close(s.events)
	}
	s.emitMu.Unlock()
}

func (s *session) readLoop() {
	defer func() {
		s.finishCompact(runtime.ErrSessionClosed)
		s.alive.Store(false)
		s.closeEvents()
	}()
	_ = s.proc.Lines(func(raw []byte) {
		var m struct {
			ID     *json.RawMessage `json:"id"`
			Method string           `json:"method"`
			Params json.RawMessage  `json:"params"`
			Result json.RawMessage  `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(bytes.TrimSpace(raw), &m) != nil {
			return
		}
		switch {
		case m.ID != nil && m.Method == "":
			var id int64
			_ = json.Unmarshal(*m.ID, &id)
			s.mu.Lock()
			ch := s.pending[id]
			delete(s.pending, id)
			s.mu.Unlock()
			if ch != nil {
				r := rpcRes{result: m.Result}
				if m.Error != nil {
					r.err = fmt.Errorf("%s (code %d)", m.Error.Message, m.Error.Code)
				}
				ch <- r
			}
		case m.ID != nil:
			// Codex gives up on a request itself (serverRequest/resolved) when
			// its turn ends or a question resolves on its own: the owner's
			// goes with it. Known before the next line is read.
			ctx, cancel := context.WithCancel(s.gateCtx())
			s.mu.Lock()
			s.serverReqs[string(*m.ID)] = cancel
			s.mu.Unlock()
			go s.handleServerRequest(ctx, *m.ID, m.Method, m.Params)
		default:
			s.handleNotification(m.Method, m.Params)
		}
	})
}

// handleServerRequest answers Codex's requests to us, each in the shape its
// method's response takes (Codex reads any other answer as a refusal).
func (s *session) handleServerRequest(ctx context.Context, id json.RawMessage, method string, params json.RawMessage) {
	defer func() {
		s.mu.Lock()
		cancel := s.serverReqs[string(id)]
		delete(s.serverReqs, string(id))
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}()

	reply := func(res any) {
		_ = s.writeJSON(map[string]any{"id": id, "result": res})
	}
	gate := s.spec.Gate
	if gate == nil {
		gate = func(context.Context, runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
			return runtime.ToolGateResult{Allowed: true}, nil
		}
	}
	approve := func(a *sessionv1.ToolApprovalPayload) string {
		res, err := gate(ctx, runtime.ToolGateRequest{Kind: sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_TOOL_APPROVAL, Approval: a})
		switch {
		case err != nil || res.CancelTurn:
			return "cancel"
		case !res.Allowed:
			return "decline"
		}
		return "accept"
	}

	switch method {
	case "item/commandExecution/requestApproval":
		var p struct {
			Command                string `json:"command"`
			Reason                 string `json:"reason"`
			NetworkApprovalContext *struct {
				Host string `json:"host"`
			} `json:"networkApprovalContext"`
		}
		_ = json.Unmarshal(params, &p)
		a := &sessionv1.ToolApprovalPayload{ToolCategory: "command", ToolName: "CommandExecution", Command: p.Command, Reason: p.Reason}
		if n := p.NetworkApprovalContext; n != nil {
			// Not the command, which already runs: the host it reaches.
			a = &sessionv1.ToolApprovalPayload{ToolCategory: "network", ToolName: "NetworkAccess", DiffPreview: n.Host, Reason: cmp.Or(p.Reason, "Network access to "+n.Host)}
		}
		reply(map[string]any{"decision": approve(a)})

	case "item/fileChange/requestApproval":
		var p struct {
			ItemID    string `json:"itemId"`
			Reason    string `json:"reason"`
			GrantRoot string `json:"grantRoot"`
		}
		_ = json.Unmarshal(params, &p)
		// The request names no file: its item, started just before, does.
		s.mu.Lock()
		changes := s.fileChanges[p.ItemID]
		s.mu.Unlock()
		a := &sessionv1.ToolApprovalPayload{ToolCategory: "file_write", ToolName: "FileChange", TargetPath: p.GrantRoot, Reason: p.Reason}
		var diffs []string
		for _, c := range changes {
			diffs = append(diffs, c.Path+"\n"+c.Diff)
		}
		// The path the policy judges: one outside the workspace, if any is.
		if a.TargetPath == "" && len(changes) > 0 {
			a.TargetPath = changes[0].Path
			for _, c := range changes {
				if !within(s.spec.Workdir, c.Path) {
					a.TargetPath = c.Path
					break
				}
			}
		}
		a.DiffPreview, _ = runtime.KeepOutput(strings.Join(diffs, "\n"))
		reply(map[string]any{"decision": approve(a)})

	case "mcpServer/elicitation/request":
		var p struct {
			ServerName string `json:"serverName"`
			Message    string `json:"message"`
			Meta       struct {
				Kind       string          `json:"codex_approval_kind"`
				ToolName   string          `json:"tool_name"`
				ToolParams json.RawMessage `json:"tool_params"`
			} `json:"_meta"`
		}
		_ = json.Unmarshal(params, &p)
		if p.Meta.Kind == "mcp_tool_call" {
			// Codex asks to run an MCP tool as a form with no fields: accept runs it.
			action := approve(&sessionv1.ToolApprovalPayload{
				ToolCategory: "mcp",
				ToolName:     "mcp__" + p.ServerName + "__" + p.Meta.ToolName,
				DiffPreview:  runtime.FormatToolJSON(p.Meta.ToolParams),
				Reason:       p.Message,
			})
			reply(map[string]any{"action": action, "content": map[string]any{}})
			return
		}
		qItems, form, ok := runtime.ParseElicitationForm(params)
		if !ok { // a URL to open, or a mode Hermesh cannot show
			reply(map[string]any{"action": "decline"})
			return
		}
		res, err := gate(ctx, runtime.ToolGateRequest{
			Kind:      sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT,
			UserInput: &sessionv1.UserInputPayload{Questions: qItems},
		})
		switch {
		case err != nil || res.CancelTurn:
			reply(map[string]any{"action": "cancel"})
		case !res.Allowed:
			reply(map[string]any{"action": "decline"})
		default:
			reply(map[string]any{"action": "accept", "content": form.Content(res.Answers)})
		}

	case "item/permissions/requestApproval":
		var p struct {
			Reason      string          `json:"reason"`
			Permissions json.RawMessage `json:"permissions"`
		}
		_ = json.Unmarshal(params, &p)
		granted := json.RawMessage(`{}`)
		if approve(&sessionv1.ToolApprovalPayload{
			ToolCategory: "permissions",
			ToolName:     "RequestPermissions",
			DiffPreview:  runtime.FormatToolJSON(p.Permissions),
			Reason:       p.Reason,
		}) == "accept" && len(p.Permissions) > 0 {
			granted = p.Permissions
		}
		reply(map[string]any{"permissions": granted, "scope": "turn"})

	case "item/tool/requestUserInput":
		var p struct {
			Questions []struct {
				ID       string `json:"id"`
				Header   string `json:"header"`
				Question string `json:"question"`
				IsOther  bool   `json:"isOther"`
				IsSecret bool   `json:"isSecret"`
				Options  []struct {
					Label       string `json:"label"`
					Description string `json:"description"`
				} `json:"options"`
			} `json:"questions"`
		}
		if json.Unmarshal(params, &p) != nil || len(p.Questions) == 0 {
			reply(map[string]any{"answers": map[string]any{}})
			return
		}
		var qItems []*sessionv1.QuestionItem
		for _, q := range p.Questions {
			if q.IsSecret {
				continue
			}
			var opts []*sessionv1.QuestionOption
			for _, o := range q.Options {
				opts = append(opts, &sessionv1.QuestionOption{Id: o.Label, Label: o.Label, Description: o.Description})
			}
			qItems = append(qItems, &sessionv1.QuestionItem{
				Id:         q.ID,
				Header:     q.Header,
				Text:       q.Question,
				Options:    opts,
				AllowOther: q.IsOther || len(opts) == 0,
				Optional:   false,
			})
		}
		answersOut := map[string]any{}
		if len(qItems) > 0 {
			res, err := gate(ctx, runtime.ToolGateRequest{
				Kind:      sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT,
				UserInput: &sessionv1.UserInputPayload{Questions: qItems},
			})
			if err != nil || !res.Allowed {
				reply(map[string]any{"answers": map[string]any{}})
				return
			}
			for _, q := range p.Questions {
				if q.IsSecret {
					continue
				}
				list := []string{}
				if ans := res.Answers[q.ID]; ans != nil {
					list = append(list, ans.SelectedOptions...)
					if ans.CustomText != "" {
						list = append(list, ans.CustomText)
					}
				}
				answersOut[q.ID] = map[string]any{"answers": list}
			}
		}
		for _, q := range p.Questions {
			if !q.IsSecret {
				continue
			}
			res, err := gate(ctx, runtime.ToolGateRequest{
				Kind: sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_SECRET_INPUT,
				Secret: &sessionv1.SecretInputPayload{
					Label:    cmp.Or(q.Header, q.ID),
					Reason:   q.Question,
					Delivery: "memory",
				},
			})
			if err != nil || !res.Allowed {
				reply(map[string]any{"answers": map[string]any{}})
				return
			}
			answersOut[q.ID] = map[string]any{"answers": []string{res.SecretValue}}
		}
		reply(map[string]any{"answers": answersOut})

	default:
		// Dynamic tools, ChatGPT token refresh and attestation are only asked
		// of clients that offer them; Hermesh offers none.
		_ = s.writeJSON(map[string]any{"id": id, "error": map[string]any{"code": -32601, "message": "hermesh does not handle " + method}})
	}
}

// rateLimits is account/rateLimits/updated's (Codex 0.171,
// testdata/codex-0.171-rate-limits-updated.json): a primary and a secondary
// window, either of them null, each how much is used (whole percent), how
// long (minutes) and when it starts again (Unix seconds); and the plan.
type rateLimits struct {
	Primary, Secondary *rateWindow
	PlanType           string `json:"planType"`
}

type rateWindow struct {
	UsedPercent        float64 `json:"usedPercent"`
	WindowDurationMins uint32  `json:"windowDurationMins"`
	ResetsAt           int64   `json:"resetsAt"`
}

func (r rateLimits) limits() (runtime.Limits, bool) {
	out := runtime.Limits{Plan: r.PlanType}
	for _, w := range []*rateWindow{r.Primary, r.Secondary} {
		if w != nil && w.WindowDurationMins > 0 && w.ResetsAt > 0 {
			out.Windows = append(out.Windows, runtime.LimitWindow{Minutes: w.WindowDurationMins, UsedPercent: uint32(min(100, max(0, math.Round(w.UsedPercent)))), ResetsAt: time.Unix(w.ResetsAt, 0)})
		}
	}
	slices.SortFunc(out.Windows, func(a, b runtime.LimitWindow) int { return cmp.Compare(a.Minutes, b.Minutes) })
	return out, len(out.Windows) > 0
}

// handleNotification tells the session's own thread from its subagents': Codex
// sends the notifications of every thread a subagent runs in down the same
// pipe, and a subagent's turn, messages and token usage are not the session's.
func (s *session) handleNotification(method string, params json.RawMessage) {
	var p struct {
		ThreadID string `json:"threadId"`
	}
	_ = json.Unmarshal(params, &p)
	s.mu.Lock()
	own := p.ThreadID == "" || s.codexThreadID == "" || p.ThreadID == s.codexThreadID
	s.mu.Unlock()
	if own {
		s.handleThreadNotification(method, params)
	} else {
		s.handleSubagentNotification(p.ThreadID, method, params)
	}
}

// handleSubagentNotification follows a subagent's thread for its background
// row. The turn's end settles it, waited on or not: Codex reports nothing on
// the parent thread for a subagent the parent never waits on.
func (s *session) handleSubagentNotification(threadID, method string, params json.RawMessage) {
	switch method {
	case "serverRequest/resolved": // the subagent's approvals are asked here too
		s.handleThreadNotification(method, params)

	case "item/started", "item/completed":
		var p struct {
			Item struct {
				ID      string       `json:"id"`
				Type    string       `json:"type"`
				Text    string       `json:"text"`
				Changes []fileChange `json:"changes"`
			} `json:"item"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		done := method == "item/completed"
		switch p.Item.Type {
		case "subAgentActivity": // its own subagents have rows too
			s.handleThreadNotification(method, params)
		case "fileChange": // for its approval, which names no file
			s.mu.Lock()
			if done {
				delete(s.fileChanges, p.Item.ID)
			} else {
				s.fileChanges[p.Item.ID] = p.Item.Changes
			}
			s.mu.Unlock()
		case "agentMessage":
			if text := strings.TrimSpace(p.Item.Text); done && text != "" {
				s.mu.Lock()
				if sub := s.bgSubagents[threadID]; sub != nil {
					sub.lastText = text
				}
				s.mu.Unlock()
			}
		}

	case "turn/started", "turn/completed":
		var p struct {
			Turn struct {
				Status      string `json:"status"`
				CompletedAt int64  `json:"completedAt"`
				Error       struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"turn"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		st, exit, hasExit, settled := codexCollabStateOutcome(p.Turn.Status)
		s.mu.Lock()
		sub := s.bgSubagents[threadID]
		// A settled subagent runs again when it is sent more work.
		if sub == nil || sub.running != settled {
			s.mu.Unlock()
			return
		}
		sub.running = !settled
		ev := runtime.Event{
			Kind:                runtime.EventBackgroundTask,
			TaskID:              threadID,
			ItemID:              sub.itemID,
			ToolName:            sub.title,
			BackgroundKind:      sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SUBAGENT,
			BackgroundStatus:    st,
			BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SESSION,
			HasExitCode:         hasExit,
			ExitCode:            exit,
		}
		if settled {
			ev.Text, _ = runtime.KeepOutput(cmp.Or(sub.lastText, p.Turn.Error.Message))
			if p.Turn.CompletedAt > 0 {
				ev.BackgroundCompletedAt = time.Unix(p.Turn.CompletedAt, 0)
			}
		}
		sub.lastText = ""
		s.mu.Unlock()
		s.emit(ev)
	}
}

func (s *session) handleThreadNotification(method string, params json.RawMessage) {
	switch method {
	case "serverRequest/resolved":
		var p struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(params, &p) == nil {
			s.mu.Lock()
			cancel := s.serverReqs[string(p.RequestID)]
			s.mu.Unlock()
			if cancel != nil {
				cancel()
			}
		}

	case "account/rateLimits/updated":
		var p struct {
			RateLimits rateLimits `json:"rateLimits"`
		}
		if s.spec.Limits != nil && json.Unmarshal(params, &p) == nil {
			if lim, ok := p.RateLimits.limits(); ok {
				s.spec.Limits(lim)
			}
		}

	case "turn/started":
		var p struct {
			Turn struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		_ = json.Unmarshal(params, &p)
		s.mu.Lock()
		if s.compacting {
			var interruptTID string
			if p.Turn.ID != "" {
				s.compactTurnID = p.Turn.ID
				if s.compactCanceled {
					interruptTID = p.Turn.ID
				}
			}
			s.mu.Unlock()
			if interruptTID != "" {
				go s.interruptCompactTurn(interruptTID)
			}
			return
		}
		if p.Turn.ID != "" {
			s.turnID = p.Turn.ID
		}
		s.mu.Unlock()
		s.spec.Timeline.Event("turn_accepted")
		go s.flushInitialTitleAsync()

	case "turn/plan/updated":
		var p struct {
			Explanation string `json:"explanation"`
			Plan        []struct {
				Step   string `json:"step"`
				Status string `json:"status"`
			} `json:"plan"`
		}
		if json.Unmarshal(params, &p) == nil && p.Plan != nil {
			var steps []*sessionv1.TodoStep
			for _, item := range p.Plan {
				if txt := strings.TrimSpace(item.Step); txt != "" {
					steps = append(steps, &sessionv1.TodoStep{
						Text:   txt,
						Status: runtime.NormalizeTodoStatus(item.Status),
					})
				}
			}
			expl := strings.TrimSpace(p.Explanation)
			s.emit(runtime.Event{
				Kind:      runtime.EventTodoUpdated,
				ItemID:    "todo",
				Text:      expl,
				HasFocus:  expl != "",
				TodoSteps: steps,
			})
		}

	case "item/agentMessage/delta":
		var p struct {
			ItemID string `json:"itemId"`
			Delta  string `json:"delta"`
		}
		if json.Unmarshal(params, &p) == nil && p.Delta != "" {
			msgID := p.ItemID
			if msgID == "" {
				s.mu.Lock()
				msgID = s.msgItemID
				s.msgUsed = true
				s.mu.Unlock()
			}
			s.emit(runtime.Event{Kind: runtime.EventAssistantDelta, ItemID: msgID, Text: p.Delta})
		}

	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		var p struct {
			ItemID string `json:"itemId"`
			Delta  string `json:"delta"`
		}
		if json.Unmarshal(params, &p) == nil && p.Delta != "" {
			rsnID := p.ItemID
			if rsnID == "" {
				s.mu.Lock()
				rsnID = s.msgItemID
				s.mu.Unlock()
			}
			if !strings.HasPrefix(rsnID, "rsn_") {
				rsnID = "rsn_" + rsnID
			}
			s.emit(runtime.Event{Kind: runtime.EventReasoningDelta, ItemID: rsnID, Text: p.Delta, HoldUntilComplete: true})
		}

	case "item/commandExecution/terminalInteraction":
		var p struct {
			ItemID    string `json:"itemId"`
			ProcessID string `json:"processId"`
		}
		if json.Unmarshal(params, &p) == nil && p.ItemID != "" && p.ProcessID != "" {
			s.mu.Lock()
			if st := s.runningCmds[p.ItemID]; st != nil {
				st.processID = p.ProcessID
			}
			if st := s.bgCmds[p.ItemID]; st != nil {
				st.processID = p.ProcessID
			}
			s.mu.Unlock()
		}

	case "item/commandExecution/outputDelta":
		var p struct {
			ItemID    string `json:"itemId"`
			ProcessID string `json:"processId"`
			Delta     string `json:"delta"`
		}
		if json.Unmarshal(params, &p) == nil && (p.ItemID != "" || p.ProcessID != "") && p.Delta != "" {
			var bgEv *runtime.Event
			s.mu.Lock()
			var procID string
			if p.ItemID != "" {
				if st := s.runningCmds[p.ItemID]; st != nil {
					st.output = tailUTF8(st.output+p.Delta, 16384)
					procID = st.processID
				}
			}
			if p.ProcessID != "" {
				procID = p.ProcessID
			}
			bgSt := s.findBgCmdLocked(p.ItemID, procID)
			if bgSt != nil {
				bgSt.output = tailUTF8(bgSt.output+p.Delta, 16384)
				now := time.Now()
				if now.Sub(bgSt.lastEmit) >= 250*time.Millisecond {
					bgSt.lastEmit = now
					bgEv = &runtime.Event{
						Kind:                runtime.EventBackgroundTask,
						TaskID:              bgSt.itemID,
						ItemID:              bgSt.itemID,
						ToolName:            bgSt.command,
						Command:             bgSt.command,
						Output:              bgSt.output,
						BackgroundKind:      sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON,
						BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING,
						BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
						BackgroundAwaited:   false,
					}
				}
			}
			s.mu.Unlock()
			if bgEv != nil {
				s.emit(*bgEv)
			}
		}

	case "process/outputDelta":
		var p struct {
			ProcessHandle string `json:"processHandle"`
			Delta         string `json:"delta"`
		}
		if json.Unmarshal(params, &p) == nil && p.ProcessHandle != "" && p.Delta != "" {
			var bgEv *runtime.Event
			s.mu.Lock()
			if bgSt := s.findBgCmdLocked("", p.ProcessHandle); bgSt != nil {
				bgSt.output = tailUTF8(bgSt.output+p.Delta, 16384)
				now := time.Now()
				if now.Sub(bgSt.lastEmit) >= 250*time.Millisecond {
					bgSt.lastEmit = now
					bgEv = &runtime.Event{
						Kind:                runtime.EventBackgroundTask,
						TaskID:              bgSt.itemID,
						ItemID:              bgSt.itemID,
						ToolName:            bgSt.command,
						Command:             bgSt.command,
						Output:              bgSt.output,
						BackgroundKind:      sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON,
						BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING,
						BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
						BackgroundAwaited:   false,
					}
				}
			}
			s.mu.Unlock()
			if bgEv != nil {
				s.emit(*bgEv)
			}
		}

	case "process/exited":
		var p struct {
			ProcessHandle string `json:"processHandle"`
			ExitCode      int32  `json:"exitCode"`
			Stdout        string `json:"stdout"`
			Stderr        string `json:"stderr"`
		}
		if json.Unmarshal(params, &p) == nil && p.ProcessHandle != "" {
			var bgEv *runtime.Event
			var toolEv *runtime.Event
			s.mu.Lock()
			bgSt := s.popBgCmdLocked("", p.ProcessHandle)
			s.mu.Unlock()
			if bgSt != nil {
				combined := strings.TrimSpace(p.Stdout)
				if strings.TrimSpace(p.Stderr) != "" {
					if combined != "" {
						combined += "\n" + strings.TrimSpace(p.Stderr)
					} else {
						combined = strings.TrimSpace(p.Stderr)
					}
				}
				if combined == "" {
					combined = bgSt.output
				}
				kept, _ := runtime.KeepOutput(combined)
				bgStatus := sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED
				if p.ExitCode != 0 {
					bgStatus = sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED
				}
				bgEv = &runtime.Event{
					Kind:                runtime.EventBackgroundTask,
					TaskID:              bgSt.itemID,
					ItemID:              bgSt.itemID,
					ToolName:            bgSt.command,
					Command:             bgSt.command,
					Output:              kept,
					ExitCode:            p.ExitCode,
					HasExitCode:         true,
					BackgroundKind:      sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON,
					BackgroundStatus:    bgStatus,
					BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
					BackgroundAwaited:   false,
				}
				toolEv = &runtime.Event{
					Kind:        runtime.EventToolCompleted,
					ItemID:      bgSt.itemID,
					ToolName:    "CommandExecution",
					Command:     bgSt.command,
					ExitCode:    p.ExitCode,
					HasExitCode: true,
					Output:      kept,
				}
			}
			if bgEv != nil {
				s.emit(*bgEv)
			}
			if toolEv != nil {
				s.emit(*toolEv)
			}
		}

	case "rawResponseItem/completed":
		var p struct {
			Item struct {
				Type string `json:"type"`
			} `json:"item"`
		}
		if json.Unmarshal(params, &p) == nil {
			if p.Item.Type == "function_call_output" || p.Item.Type == "custom_tool_call_output" {
				s.promoteYieldedRunningCmds()
			}
		}

	case "item/started", "item/completed":
		var p struct {
			Item struct {
				ID                string          `json:"id"`
				Type              string          `json:"type"`
				Text              string          `json:"text"`
				Prompt            string          `json:"prompt"`
				Command           string          `json:"command"`
				Cwd               string          `json:"cwd"`
				ProcessID         string          `json:"processId"`
				StartedAtMs       *int64          `json:"startedAtMs"`
				CompletedAtMs     *int64          `json:"completedAtMs"`
				Server            string          `json:"server"`
				Tool              string          `json:"tool"`
				Arguments         json.RawMessage `json:"arguments"`
				Query             string          `json:"query"`
				Status            string          `json:"status"`
				ExitCode          *int            `json:"exitCode"`
				AggregatedOutput  string          `json:"aggregatedOutput"`
				ReceiverThreadIDs []string        `json:"receiverThreadIds"`
				AgentsStates      map[string]*struct {
					Status  string `json:"status"`
					Message string `json:"message"`
				} `json:"agentsStates"`
				AgentThreadID string          `json:"agentThreadId"`
				AgentPath     string          `json:"agentPath"`
				ActivityKind  string          `json:"kind"`
				Result        json.RawMessage `json:"result"`
				Error         *struct {
					Message string `json:"message"`
				} `json:"error"`
				Changes   []fileChange `json:"changes"`
				Delivery  string       `json:"delivery"`
				Questions []struct {
					Title   string   `json:"title"`
					Options []string `json:"options"`
				} `json:"questions"`
			} `json:"item"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		done := method == "item/completed"
		if p.Item.Type != "userMessage" {
			s.spec.Timeline.Event("model_stream")
		}
		switch p.Item.Type {
		case "contextCompaction":
			// Codex replaced the context so far with a summary (on its own near the window's limit, or
			// after Compact): the owner should know the agent no longer has the earlier words.
			if done {
				s.emit(runtime.Event{
					Kind:      runtime.EventNotice,
					Text:      "Context compacted: the agent summarized the conversation so far and works from the summary now.",
					ErrorCode: "context_compacted",
				})
			}
		case "reasoning":
			if !done {
				s.promoteYieldedRunningCmds()
			}
			// When the model thinks, even when it gives no summary of it.
			if p.Item.ID != "" {
				if done {
					s.emit(runtime.Event{Kind: runtime.EventReasoningCompleted, ItemID: "rsn_" + p.Item.ID})
				} else {
					s.emit(runtime.Event{Kind: runtime.EventReasoningDelta, ItemID: "rsn_" + p.Item.ID, HoldUntilComplete: true})
				}
			}
		case "agentMessage":
			if !done {
				s.promoteYieldedRunningCmds()
			}
			if done && strings.TrimSpace(p.Item.Text) != "" {
				msgID := p.Item.ID
				s.mu.Lock()
				if msgID == "" {
					msgID = s.msgItemID
				}
				s.msgItemID = fmt.Sprintf("msg_%d", s.itemSeq.Add(1))
				s.msgUsed = false
				s.mu.Unlock()
				s.emit(runtime.Event{Kind: runtime.EventAssistantMessage, ItemID: msgID, Text: p.Item.Text})
			}
			if done && p.Item.Delivery == "async" && len(p.Item.Questions) > 0 && s.spec.Gate != nil {
				var qItems []*sessionv1.QuestionItem
				var titles []string
				for i, q := range p.Item.Questions {
					var opts []*sessionv1.QuestionOption
					for _, o := range q.Options {
						opts = append(opts, &sessionv1.QuestionOption{Id: o, Label: o})
					}
					qItems = append(qItems, &sessionv1.QuestionItem{
						Id:         fmt.Sprint(i + 1),
						Text:       q.Title,
						Options:    opts,
						AllowOther: true,
					})
					titles = append(titles, q.Title)
				}
				tctx := s.gateCtx()
				go func() {
					_, _ = s.spec.Gate(tctx, runtime.ToolGateRequest{
						Kind:      sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT,
						UserInput: &sessionv1.UserInputPayload{Questions: qItems},
						Deliver: func(ctx context.Context, res runtime.ToolGateResult) error {
							if res.CancelTurn {
								return nil
							}
							if !res.Allowed {
								_ = s.Steer(ctx, res.Feedback, nil)
								return nil
							}
							var lines []string
							for i, title := range titles {
								var vals []string
								if ans := res.Answers[fmt.Sprint(i+1)]; ans != nil {
									vals = append(vals, ans.SelectedOptions...)
									if strings.TrimSpace(ans.CustomText) != "" {
										vals = append(vals, strings.TrimSpace(ans.CustomText))
									}
								}
								val := strings.Join(vals, ", ")
								if len(titles) == 1 {
									lines = append(lines, val)
								} else {
									lines = append(lines, title+": "+val)
								}
							}
							return s.Steer(ctx, strings.Join(lines, "\n"), nil)
						},
					})
				}()
			}
		case "commandExecution":
			s.advanceFallbackMsgID()
			if !done {
				var preProcs map[int]int64
				if s.proc != nil {
					preProcs = s.proc.SnapshotTaskPreExisting()
				}
				s.mu.Lock()
				if s.runningCmds == nil {
					s.runningCmds = map[string]*codexCmdState{}
				}
				st := s.runningCmds[p.Item.ID]
				if st == nil {
					startedAt := time.Now()
					if p.Item.StartedAtMs != nil && *p.Item.StartedAtMs > 0 {
						startedAt = time.UnixMilli(*p.Item.StartedAtMs)
					}
					st = &codexCmdState{itemID: p.Item.ID, startedAt: startedAt, preTaskProcs: preProcs}
					s.runningCmds[p.Item.ID] = st
				} else if st.preTaskProcs == nil && preProcs != nil {
					st.preTaskProcs = preProcs
				}
				if p.Item.Command != "" {
					st.command = p.Item.Command
				}
				if p.Item.ProcessID != "" {
					st.processID = p.Item.ProcessID
				}
				s.mu.Unlock()
				cmdIn := codexCmdInput(p.Item.Command, p.Item.Cwd)
				s.emit(runtime.Event{Kind: runtime.EventToolStarted, ItemID: p.Item.ID, ToolName: "CommandExecution", Command: p.Item.Command, Input: cmdIn})
			} else {
				exit := int32(0)
				if p.Item.ExitCode != nil {
					exit = int32(*p.Item.ExitCode)
				} else if p.Item.Status == "failed" || p.Item.Status == "declined" {
					exit = 1
				}
				s.mu.Lock()
				runSt := s.runningCmds[p.Item.ID]
				delete(s.runningCmds, p.Item.ID)
				procID := p.Item.ProcessID
				if procID == "" && runSt != nil {
					procID = runSt.processID
				}
				bgSt := s.popBgCmdLocked(p.Item.ID, procID)
				wasBg := bgSt != nil
				s.mu.Unlock()

				rawOut := p.Item.AggregatedOutput
				if rawOut == "" {
					if bgSt != nil && bgSt.output != "" {
						rawOut = bgSt.output
					} else if runSt != nil && runSt.output != "" {
						rawOut = runSt.output
					}
				}
				kept, _ := runtime.KeepOutput(rawOut)
				cmd := p.Item.Command
				if cmd == "" && bgSt != nil {
					cmd = bgSt.command
				} else if cmd == "" && runSt != nil {
					cmd = runSt.command
				}
				if wasBg {
					bgStatus := sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED
					summary := fmt.Sprintf("Completed (exit code %d)", exit)
					if exit != 0 {
						bgStatus = sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED
						summary = fmt.Sprintf("Failed (exit code %d)", exit)
					}
					bgTaskID := p.Item.ID
					if bgSt.itemID != "" {
						bgTaskID = bgSt.itemID
					}
					var completedAt time.Time
					if p.Item.CompletedAtMs != nil && *p.Item.CompletedAtMs > 0 {
						completedAt = time.UnixMilli(*p.Item.CompletedAtMs)
					}
					s.emit(runtime.Event{
						Kind:                  runtime.EventBackgroundTask,
						TaskID:                bgTaskID,
						ItemID:                bgTaskID,
						ToolName:              cmd,
						Command:               cmd,
						Output:                kept,
						Text:                  summary,
						ExitCode:              exit,
						HasExitCode:           true,
						BackgroundKind:        sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON,
						BackgroundStatus:      bgStatus,
						BackgroundStopScope:   sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
						BackgroundAwaited:     false,
						BackgroundCompletedAt: completedAt,
					})
				}
				s.emit(runtime.Event{Kind: runtime.EventToolCompleted, ItemID: p.Item.ID, ToolName: "CommandExecution", Command: cmd, Input: codexCmdInput(cmd, p.Item.Cwd), ExitCode: exit, HasExitCode: true, Output: kept})
			}
		case "collabAgentToolCall":
			s.advanceFallbackMsgID()
			toolLabel := "Subagent"
			if p.Item.Tool != "" {
				toolLabel = "Subagent:" + p.Item.Tool
			}
			summary := strings.TrimSpace(p.Item.Prompt)
			collabInMap := map[string]any{}
			if p.Item.Tool != "" {
				collabInMap["tool"] = p.Item.Tool
			}
			if summary != "" {
				collabInMap["prompt"] = summary
			}
			if len(p.Item.ReceiverThreadIDs) > 0 {
				collabInMap["receiverThreadIds"] = p.Item.ReceiverThreadIDs
			}
			collabIn := runtime.MarshalToolInput(collabInMap)
			if !done {
				s.emit(runtime.Event{Kind: runtime.EventToolStarted, ItemID: p.Item.ID, ToolName: toolLabel, Input: collabIn, FilePath: summary})
			} else {
				exit := int32(0)
				if p.Item.Status == "failed" {
					exit = 1
				}
				s.emit(runtime.Event{Kind: runtime.EventToolCompleted, ItemID: p.Item.ID, ToolName: toolLabel, Input: collabIn, FilePath: summary, ExitCode: exit, HasExitCode: true})
				var subEvents []runtime.Event
				s.mu.Lock()
				switch p.Item.Tool {
				case "spawnAgent":
					if exit == 0 {
						for _, cid := range p.Item.ReceiverThreadIDs {
							if cid == "" {
								continue
							}
							lbl := summary
							if lbl == "" {
								lbl = "Subagent " + cid
							}
							s.bgSubagents[cid] = &codexSubagentState{threadID: cid, itemID: p.Item.ID, title: lbl, running: true}
							subEvents = append(subEvents, runtime.Event{
								Kind:                runtime.EventBackgroundTask,
								TaskID:              cid,
								ItemID:              p.Item.ID,
								ToolName:            lbl,
								BackgroundKind:      sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SUBAGENT,
								BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING,
								BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SESSION,
								BackgroundAwaited:   false,
							})
						}
					}
				case "resumeAgent", "sendInput", "sendMessage", "followupTask":
					if exit == 0 {
						for _, cid := range p.Item.ReceiverThreadIDs {
							sub := s.bgSubagents[cid]
							if sub == nil || sub.running {
								continue
							}
							if stEntry := p.Item.AgentsStates[cid]; stEntry != nil {
								if _, _, _, settled := codexCollabStateOutcome(stEntry.Status); settled {
									continue
								}
							}
							sub.running = true
							subEvents = append(subEvents, runtime.Event{
								Kind:                runtime.EventBackgroundTask,
								TaskID:              cid,
								ItemID:              sub.itemID,
								ToolName:            sub.title,
								BackgroundKind:      sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SUBAGENT,
								BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING,
								BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SESSION,
								BackgroundAwaited:   false,
							})
						}
					}
				}

				for cid, stEntry := range p.Item.AgentsStates {
					if stEntry == nil {
						continue
					}
					st, stExit, hasEx, settled := codexCollabStateOutcome(stEntry.Status)
					if !settled {
						continue
					}
					if sub := s.bgSubagents[cid]; sub != nil && sub.running {
						sub.running = false
						subEvents = append(subEvents, runtime.Event{
							Kind:                runtime.EventBackgroundTask,
							TaskID:              cid,
							ItemID:              sub.itemID,
							ToolName:            sub.title,
							Text:                strings.TrimSpace(stEntry.Message),
							BackgroundKind:      sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SUBAGENT,
							BackgroundStatus:    st,
							BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SESSION,
							BackgroundAwaited:   false,
							HasExitCode:         hasEx,
							ExitCode:            stExit,
						})
					}
				}

				switch p.Item.Tool {
				case "wait", "closeAgent", "interruptAgent":
					targets := p.Item.ReceiverThreadIDs
					if len(targets) == 0 {
						for cid := range s.bgSubagents {
							targets = append(targets, cid)
						}
					}
					for _, cid := range targets {
						sub := s.bgSubagents[cid]
						if sub == nil || !sub.running {
							continue
						}
						if stEntry := p.Item.AgentsStates[cid]; stEntry != nil {
							if _, _, _, settled := codexCollabStateOutcome(stEntry.Status); !settled && p.Item.Tool == "wait" {
								continue
							}
						}
						sub.running = false
						st := sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED
						stExit := exit
						if p.Item.Tool == "closeAgent" || p.Item.Tool == "interruptAgent" {
							st = sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED
							stExit = 130
						} else if exit != 0 {
							st = sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED
						}
						subEvents = append(subEvents, runtime.Event{
							Kind:                runtime.EventBackgroundTask,
							TaskID:              cid,
							ItemID:              sub.itemID,
							ToolName:            sub.title,
							BackgroundKind:      sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SUBAGENT,
							BackgroundStatus:    st,
							BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SESSION,
							BackgroundAwaited:   false,
							HasExitCode:         true,
							ExitCode:            stExit,
						})
					}
				}
				s.mu.Unlock()
				for _, ev := range subEvents {
					s.emit(ev)
				}
			}
		case "subAgentActivity":
			cid := strings.TrimSpace(p.Item.AgentThreadID)
			if cid == "" {
				break
			}
			var subEv *runtime.Event
			s.mu.Lock()
			switch strings.ToLower(strings.TrimSpace(p.Item.ActivityKind)) {
			case "started":
				if s.bgSubagents[cid] == nil {
					lbl := strings.TrimSpace(p.Item.AgentPath)
					if lbl == "" {
						lbl = "Subagent " + cid
					}
					s.bgSubagents[cid] = &codexSubagentState{threadID: cid, itemID: p.Item.ID, title: lbl, running: true}
					subEv = &runtime.Event{
						Kind:                runtime.EventBackgroundTask,
						TaskID:              cid,
						ItemID:              p.Item.ID,
						ToolName:            lbl,
						BackgroundKind:      sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SUBAGENT,
						BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING,
						BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SESSION,
						BackgroundAwaited:   false,
					}
				}
			case "completed":
				if sub := s.bgSubagents[cid]; sub != nil && sub.running {
					sub.running = false
					text, _ := runtime.KeepOutput(sub.lastText)
					subEv = &runtime.Event{
						Kind:                runtime.EventBackgroundTask,
						TaskID:              cid,
						ItemID:              sub.itemID,
						ToolName:            sub.title,
						Text:                text,
						BackgroundKind:      sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SUBAGENT,
						BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED,
						BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SESSION,
						BackgroundAwaited:   false,
						HasExitCode:         true,
						ExitCode:            0,
					}
				}
			case "interrupted":
				if sub := s.bgSubagents[cid]; sub != nil && sub.running {
					sub.running = false
					subEv = &runtime.Event{
						Kind:                runtime.EventBackgroundTask,
						TaskID:              cid,
						ItemID:              sub.itemID,
						ToolName:            sub.title,
						BackgroundKind:      sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SUBAGENT,
						BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED,
						BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SESSION,
						BackgroundAwaited:   false,
						HasExitCode:         true,
						ExitCode:            130,
					}
				}
			}
			s.mu.Unlock()
			if subEv != nil {
				s.emit(*subEv)
			}
		case "mcpToolCall":
			s.advanceFallbackMsgID()
			name := p.Item.Tool
			if p.Item.Server != "" && p.Item.Tool != "" {
				name = "mcp__" + p.Item.Server + "__" + p.Item.Tool
			}
			mcpIn := runtime.FormatToolJSON(p.Item.Arguments)
			if !done {
				s.emit(runtime.Event{Kind: runtime.EventToolStarted, ItemID: p.Item.ID, ToolName: name, Input: mcpIn})
			} else {
				exit := int32(0)
				out := runtime.FormatToolJSON(p.Item.Result)
				if p.Item.Error != nil && p.Item.Error.Message != "" {
					exit = 1
					out = p.Item.Error.Message
				} else if p.Item.Status == "failed" {
					exit = 1
				}
				kept, _ := runtime.KeepOutput(out)
				s.emit(runtime.Event{Kind: runtime.EventToolCompleted, ItemID: p.Item.ID, ToolName: name, Input: mcpIn, ExitCode: exit, Output: kept})
			}
		case "webSearch":
			s.advanceFallbackMsgID()
			var wsIn string
			if p.Item.Query != "" {
				wsIn = runtime.MarshalToolInput(map[string]any{"query": p.Item.Query})
			}
			if !done {
				s.emit(runtime.Event{Kind: runtime.EventToolStarted, ItemID: p.Item.ID, ToolName: "WebSearch", Input: wsIn, FilePath: p.Item.Query})
			} else {
				s.emit(runtime.Event{Kind: runtime.EventToolCompleted, ItemID: p.Item.ID, ToolName: "WebSearch", Input: wsIn, FilePath: p.Item.Query})
			}
		case "fileChange":
			s.advanceFallbackMsgID()
			s.mu.Lock()
			if done {
				delete(s.fileChanges, p.Item.ID)
			} else {
				s.fileChanges[p.Item.ID] = p.Item.Changes
			}
			s.mu.Unlock()
			// A declined or failed patch changed nothing.
			if done && (p.Item.Status == "completed" || p.Item.Status == "") {
				for _, ch := range p.Item.Changes {
					s.emit(runtime.Event{Kind: runtime.EventFileChanged, ItemID: p.Item.ID + "_" + ch.Path, FilePath: ch.Path, Diff: ch.Diff})
				}
			}
		case "plan":
			if done && strings.TrimSpace(p.Item.Text) != "" {
				s.emit(runtime.Event{
					Kind:          runtime.EventPlanProposed,
					ItemID:        p.Item.ID,
					PlanTitle:     "Implementation Plan",
					Text:          p.Item.Text,
					RequestReview: true,
				})
			}
		}

	case "error":
		var p struct {
			WillRetry bool `json:"willRetry"`
			Error     struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(params, &p) == nil && p.Error.Message != "" {
			if p.WillRetry {
				msg := strings.TrimSpace(p.Error.Message)
				if runtime.TransientNoticeFromStderr(msg) == "" {
					msg += ", retrying"
				}
				s.retryNotice.Store(msg)
			} else {
				s.mu.Lock()
				s.lastTurnErr = p.Error.Message
				s.mu.Unlock()
			}
		}

	case "thread/tokenUsage/updated":
		// total is the whole thread's, last the latest model call's: what the
		// context holds now, as Codex itself counts it.
		var p struct {
			TurnID     string `json:"turnId"`
			TokenUsage struct {
				Total, Last        tokenCounts
				ModelContextWindow uint64 `json:"modelContextWindow"`
			} `json:"tokenUsage"`
		}
		if json.Unmarshal(params, &p) == nil {
			s.mu.Lock()
			sameTurn := !s.compacting && (p.TurnID == "" || p.TurnID == s.turnID)
			if !sameTurn {
				s.turnBase = p.TokenUsage.Total // another turn's, as a resumed thread's: spent before this one
			}
			s.usage = p.TokenUsage.Total
			base := s.turnBase
			s.mu.Unlock()
			if sameTurn {
				s.promoteYieldedRunningCmds()
			}
			used := cmp.Or(p.TokenUsage.Last.TotalTokens, p.TokenUsage.Last.InputTokens+p.TokenUsage.Last.OutputTokens)
			s.emit(runtime.Event{
				Kind: runtime.EventUsage,
				Usage: &sessionv1.ContextWindowUsage{
					InputTokens:        since(p.TokenUsage.Total.InputTokens, base.InputTokens),
					OutputTokens:       since(p.TokenUsage.Total.OutputTokens, base.OutputTokens),
					CacheReadTokens:    since(p.TokenUsage.Total.CachedInputTokens, base.CachedInputTokens),
					ContextUsedTokens:  used,
					ContextLimitTokens: cmp.Or(p.TokenUsage.ModelContextWindow, 272000),
				},
			})
		}

	case "turn/completed":
		var p struct {
			Turn struct {
				ID     string `json:"id"`
				Status string `json:"status"`
				Error  *struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"turn"`
		}
		_ = json.Unmarshal(params, &p)
		s.mu.Lock()
		if s.compacting && (p.Turn.ID == "" || s.compactTurnID == "" || p.Turn.ID == s.compactTurnID) {
			lastErr := s.lastTurnErr
			s.lastTurnErr = ""
			var err error
			switch p.Turn.Status {
			case "completed", "":
			case "interrupted", "cancelled":
				err = errors.New("context compaction interrupted")
			default:
				msg := "codex compaction " + p.Turn.Status
				if p.Turn.Error != nil && p.Turn.Error.Message != "" {
					msg = p.Turn.Error.Message
				} else if lastErr != "" {
					msg = lastErr
				}
				err = errors.New(msg)
			}
			done := s.clearCompactLocked()
			if done != nil {
				select {
				case done <- err:
				default:
				}
			}
			s.mu.Unlock()
			return
		}
		if p.Turn.ID != "" {
			if _, abandoned := s.abandonedCompactTurnIDs[p.Turn.ID]; abandoned {
				delete(s.abandonedCompactTurnIDs, p.Turn.ID)
				s.mu.Unlock()
				return
			}
			if s.turnID != "" && p.Turn.ID != s.turnID {
				s.mu.Unlock()
				return
			}
		}
		s.turnID = ""
		s.turnCompleted = true
		lastErr := s.lastTurnErr
		s.lastTurnErr = ""
		var promoted []runtime.Event
		var promotedStates []*codexCmdState
		if p.Turn.Status == "completed" || p.Turn.Status == "" {
			promoted, promotedStates = s.promoteRunningCmdsLocked(false)
		}
		s.runningCmds = nil
		s.mu.Unlock()
		go s.flushInitialTitleAsync()
		if len(promoted) > 0 {
			s.proc.SnapshotDaemonBaseline()
		}
		for _, ev := range promoted {
			s.emit(ev)
		}
		for _, st := range promotedStates {
			s.startCodexProcWatch(st)
		}
		switch p.Turn.Status {
		case "completed", "":
			s.emit(runtime.Event{Kind: runtime.EventTurnCompleted})
		case "interrupted", "cancelled":
			s.emit(runtime.Event{Kind: runtime.EventTurnInterrupted})
		default:
			msg := "codex turn " + p.Turn.Status
			if p.Turn.Error != nil && p.Turn.Error.Message != "" {
				msg = p.Turn.Error.Message
			} else if lastErr != "" {
				msg = lastErr
			}
			f := runtime.FailureOf(errors.New(msg), sessionv1.FailureKind_FAILURE_KIND_PROVIDER_ERROR)
			s.emit(runtime.Event{Kind: runtime.EventTurnFailed, ErrorCode: p.Turn.Status, ErrorMessage: msg, Failure: f})
		}
	}
}

func (s *session) advanceFallbackMsgID() {
	s.mu.Lock()
	if s.msgUsed {
		s.msgItemID = fmt.Sprintf("msg_%d", s.itemSeq.Add(1))
		s.msgUsed = false
	}
	s.mu.Unlock()
}

// since is how far a running total grew from base; none if it shrank, as a reverted thread's can.
func since(total, base uint64) uint64 {
	if total < base {
		return 0
	}
	return total - base
}

// within reports whether path is root or under it; a relative path is the workspace's.
func within(root, path string) bool {
	if !filepath.IsAbs(path) {
		return true
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func codexCmdInput(cmd, cwd string) string {
	if cmd == "" {
		return ""
	}
	m := map[string]any{"command": cmd}
	if cwd != "" {
		m["cwd"] = cwd
	}
	return runtime.MarshalToolInput(m)
}

func (s *session) promoteRunningCmdsLocked(requireProcessID bool) ([]runtime.Event, []*codexCmdState) {
	if len(s.runningCmds) == 0 {
		return nil, nil
	}
	if s.bgCmds == nil {
		s.bgCmds = map[string]*codexCmdState{}
	}
	var promoted []runtime.Event
	var promotedStates []*codexCmdState
	for id, st := range s.runningCmds {
		if requireProcessID && st.processID == "" {
			continue
		}
		delete(s.runningCmds, id)
		s.bgCmds[id] = st
		promotedStates = append(promotedStates, st)
		promoted = append(promoted, runtime.Event{
			Kind:                runtime.EventBackgroundTask,
			TaskID:              id,
			ItemID:              id,
			ToolName:            st.command,
			Command:             st.command,
			Output:              st.output,
			BackgroundKind:      sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON,
			BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING,
			BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
			BackgroundAwaited:   false,
			BackgroundStartedAt: st.startedAt,
		})
	}
	return promoted, promotedStates
}

func (s *session) promoteYieldedRunningCmds() {
	s.mu.Lock()
	promoted, promotedStates := s.promoteRunningCmdsLocked(true)
	s.mu.Unlock()
	if len(promoted) == 0 {
		return
	}
	s.proc.SnapshotDaemonBaseline()
	for _, ev := range promoted {
		s.emit(ev)
	}
	for _, st := range promotedStates {
		s.startCodexProcWatch(st)
	}
}

func (s *session) startCodexProcWatch(st *codexCmdState) {
	if s.proc == nil || st == nil || st.itemID == "" {
		return
	}
	taskID := st.itemID
	cmd := st.command
	pre := st.preTaskProcs
	s.proc.WatchTaskProcess(s.sessionCtx, runtime.TaskProcessWatchSpec{
		Command:       cmd,
		PreExisting:   pre,
		DiscoveryWait: 600 * time.Millisecond,
		ProtocolGrace: 600 * time.Millisecond,
		IsStillActive: func() bool {
			if !s.Alive() {
				return false
			}
			s.mu.Lock()
			active := s.bgCmds[taskID] != nil
			s.mu.Unlock()
			return active
		},
		OnExited: func(outcome runtime.ProcExitOutcome) {
			if !s.Alive() {
				return
			}
			s.mu.Lock()
			bgSt := s.popBgCmdLocked(taskID, "")
			s.mu.Unlock()
			if bgSt == nil {
				return
			}
			kept, _ := runtime.KeepOutput(bgSt.output)
			bgStatus := sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED
			exitCode := int32(0)
			if outcome.HasExitCode && outcome.ExitCode != 0 {
				bgStatus = sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED
				exitCode = outcome.ExitCode
			}
			summary := fmt.Sprintf("Completed (exit code %d)", exitCode)
			if bgStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED {
				summary = fmt.Sprintf("Failed (exit code %d)", exitCode)
			}
			s.emit(runtime.Event{
				Kind:                  runtime.EventBackgroundTask,
				TaskID:                bgSt.itemID,
				ItemID:                bgSt.itemID,
				ToolName:              bgSt.command,
				Command:               bgSt.command,
				Output:                kept,
				Text:                  summary,
				ExitCode:              exitCode,
				HasExitCode:           true,
				BackgroundKind:        sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON,
				BackgroundStatus:      bgStatus,
				BackgroundStopScope:   sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
				BackgroundAwaited:     false,
				BackgroundCompletedAt: outcome.ExitedAt,
			})
			s.emit(runtime.Event{
				Kind:        runtime.EventToolCompleted,
				ItemID:      bgSt.itemID,
				ToolName:    "CommandExecution",
				Command:     bgSt.command,
				ExitCode:    exitCode,
				HasExitCode: true,
				Output:      kept,
			})
		},
	})
}

func (s *session) findBgCmdLocked(itemID, procID string) *codexCmdState {
	if itemID != "" {
		if st := s.bgCmds[itemID]; st != nil {
			if procID != "" && st.processID == "" {
				st.processID = procID
			}
			return st
		}
	}
	if procID != "" {
		if st := s.bgCmds[procID]; st != nil {
			return st
		}
		for _, st := range s.bgCmds {
			if st != nil && st.processID == procID {
				return st
			}
		}
	}
	return nil
}

func (s *session) popBgCmdLocked(itemID, procID string) *codexCmdState {
	if itemID != "" {
		if st := s.bgCmds[itemID]; st != nil {
			delete(s.bgCmds, itemID)
			return st
		}
	}
	if procID != "" {
		if st := s.bgCmds[procID]; st != nil {
			delete(s.bgCmds, procID)
			return st
		}
		for k, st := range s.bgCmds {
			if st != nil && st.processID == procID {
				delete(s.bgCmds, k)
				return st
			}
		}
	}
	return nil
}

func codexCollabStateOutcome(status string) (sessionv1.BackgroundTaskStatus, int32, bool, bool) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed":
		return sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED, 0, true, true
	case "errored", "failed", "notfound":
		return sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED, 1, true, true
	case "interrupted", "shutdown", "cancelled", "canceled", "stopped":
		return sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED, 130, true, true
	default:
		return sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING, 0, false, false
	}
}
