// Package claude implements the long-lived Hermesh runtime.Driver for Claude
// Code over its bidirectional stream-json stdio control protocol.
package claude

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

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

func (d *Driver) Kind() string { return "claude" }
func (d *Driver) Name() string { return "claude" }

func (d *Driver) Capabilities(_ string) *sessionv1.ProviderCapabilities {
	return &sessionv1.ProviderCapabilities{
		InSessionModelSwitch:  true,
		InSessionOptionSwitch: false, // effort flag requires fast --resume cycle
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

var (
	versionRE = regexp.MustCompile(`\d+\.\d+\.\d+`)
	efforts   = []string{"low", "medium", "high", "xhigh", "max"}
)

// Models are the aliases Claude Code takes for its latest models, listed
// when it does not report which it offers.
var Models = []runtime.Model{
	{ID: "fable", Name: "Fable", Efforts: efforts},
	{ID: "opus", Name: "Opus", Efforts: efforts},
	{ID: "sonnet", Name: "Sonnet", Efforts: efforts},
	{ID: "haiku", Name: "Haiku", Efforts: efforts},
}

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
	return runtime.BinaryOverride("claude", env)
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
	return runtime.LookPath("claude", runtime.SearchPath(searchPath),
		filepath.Join(home, ".local/bin/claude"),
		filepath.Join(home, ".claude/local/claude"),
		"/opt/homebrew/bin/claude",
		"/usr/local/bin/claude",
		desktopCLI(home),
	)
}

func desktopCLI(home string) string {
	dirs, _ := filepath.Glob(filepath.Join(home, "Library/Application Support/Claude/claude-code/*"))
	slices.SortFunc(dirs, func(a, b string) int {
		return slices.Compare(versionKey(filepath.Base(b)), versionKey(filepath.Base(a)))
	})
	for _, dir := range dirs {
		bins, _ := filepath.Glob(filepath.Join(dir, "*/claude.app/Contents/MacOS/claude"))
		if p := runtime.LookPath("claude", "", bins...); p != "" {
			return p
		}
	}
	return ""
}

func versionKey(v string) []int {
	var k []int
	for _, s := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(s)
		k = append(k, n)
	}
	return k
}

func (d *Driver) Discover(ctx context.Context) runtime.Info {
	info := runtime.Info{Name: "claude"}
	bin := d.resolveBinary(nil)
	if !runtime.Exists(bin) {
		info.Problem, info.Detail = runtime.ProblemNotFound, "claude not found"
		if app := runtime.AppWithoutCLI("Claude.app"); app != "" && d.effectiveBinary(d.dynamicEnv()) == "" {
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
	info.LoggedIn, _ = claudeAuth(ctx, env, bin, "")
	info.Models, info.ModelsState, info.ModelsAt = slices.Clone(Models), runtime.ModelsKnown, time.Now()
	ms, lim, err := ask(ctx, env, bin, info.LoggedIn)
	if err == nil && len(ms) > 0 {
		info.Models = ms
	}
	info.Own = claudeOwnSettings(env)
	if info.Own.Model != "" && !slices.ContainsFunc(info.Models, func(m runtime.Model) bool { return m.ID == info.Own.Model }) {
		info.Models = append(info.Models, runtime.Model{ID: info.Own.Model, Name: info.Own.Model, Efforts: efforts})
	}
	info.Limits = lim
	return info
}

type claudeSettingsFile struct {
	APIKeyHelper string            `json:"apiKeyHelper"`
	Model        string            `json:"model"`
	EffortLevel  string            `json:"effortLevel"`
	Env          map[string]string `json:"env"`
}

func isTruthyEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func claudeConfigDir(env []string) string {
	if dir := strings.TrimSpace(runtime.EnvValue(env, "CLAUDE_CONFIG_DIR")); dir != "" {
		return dir
	}
	home := strings.TrimSpace(cmp.Or(runtime.EnvValue(env, "HOME"), runtime.EnvValue(env, "USERPROFILE")))
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".claude")
}

func readClaudeSettings(path string) (claudeSettingsFile, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return claudeSettingsFile{}, false
	}
	b = bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
	var s claudeSettingsFile
	if json.Unmarshal(b, &s) != nil {
		return claudeSettingsFile{}, false
	}
	return s, true
}

func claudeAuth(ctx context.Context, env []string, bin, workdir string) (bool, string) {
	if authOut, authProb, _ := runtime.Probe(ctx, env, bin, "auth", "status"); authProb == runtime.ProblemNone {
		var st struct {
			LoggedIn     bool   `json:"loggedIn"`
			Email        string `json:"email"`
			AuthMethod   string `json:"authMethod"`
			APIProvider  string `json:"apiProvider"`
			APIKeySource string `json:"apiKeySource"`
		}
		if json.Unmarshal(authOut, &st) == nil && st.LoggedIn {
			providerLabel := ""
			if st.APIProvider != "" && st.APIProvider != "firstParty" {
				providerLabel = st.APIProvider
			}
			methodLabel := ""
			if st.AuthMethod == "oauth_token" {
				methodLabel = "ANTHROPIC_AUTH_TOKEN"
			}
			return true, cmp.Or(st.Email, st.APIKeySource, providerLabel, methodLabel, "Claude Account")
		}
	}
	for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"} {
		if strings.TrimSpace(runtime.EnvValue(env, k)) != "" {
			return true, k
		}
	}
	for _, p := range []struct{ key, label string }{
		{"CLAUDE_CODE_USE_BEDROCK", "bedrock"},
		{"CLAUDE_CODE_USE_VERTEX", "vertex"},
		{"CLAUDE_CODE_USE_FOUNDRY", "foundry"},
	} {
		if isTruthyEnv(runtime.EnvValue(env, p.key)) {
			return true, p.label
		}
	}
	var paths []string
	if workdir != "" {
		paths = append(paths,
			filepath.Join(workdir, ".claude", "settings.local.json"),
			filepath.Join(workdir, ".claude", "settings.json"),
		)
	}
	if dir := claudeConfigDir(env); dir != "" {
		paths = append(paths, filepath.Join(dir, "settings.json"))
	}
	for _, p := range paths {
		s, ok := readClaudeSettings(p)
		if !ok {
			continue
		}
		if strings.TrimSpace(s.APIKeyHelper) != "" {
			return true, "apiKeyHelper"
		}
		for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"} {
			if strings.TrimSpace(s.Env[k]) != "" {
				return true, k
			}
		}
		for _, tp := range []struct{ key, label string }{
			{"CLAUDE_CODE_USE_BEDROCK", "bedrock"},
			{"CLAUDE_CODE_USE_VERTEX", "vertex"},
			{"CLAUDE_CODE_USE_FOUNDRY", "foundry"},
		} {
			if isTruthyEnv(s.Env[tp.key]) {
				return true, tp.label
			}
		}
	}
	return false, ""
}

func claudeOwnSettings(env []string) runtime.Settings {
	var s claudeSettingsFile
	if dir := claudeConfigDir(env); dir != "" {
		s, _ = readClaudeSettings(filepath.Join(dir, "settings.json"))
	}
	model := strings.TrimSpace(cmp.Or(
		runtime.EnvValue(env, "ANTHROPIC_MODEL"),
		s.Env["ANTHROPIC_MODEL"],
		s.Model,
	))
	if model == "default" {
		model = ""
	}
	effort := strings.ToLower(strings.TrimSpace(cmp.Or(
		runtime.EnvValue(env, "CLAUDE_CODE_EFFORT_LEVEL"),
		s.Env["CLAUDE_CODE_EFFORT_LEVEL"],
		s.EffortLevel,
	)))
	if !slices.Contains(efforts, effort) {
		effort = ""
	}
	return runtime.Settings{Model: model, Effort: effort}
}

// ask asks Claude Code for its models and, when withLimits, then its
// account's rate limits (get_usage), in one process without a turn.
func ask(ctx context.Context, env []string, bin string, withLimits bool) ([]runtime.Model, *runtime.Limits, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("", "hermesh-models-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(dir)
	proc, err := runtime.StartProc(ctx, bin, []string{
		"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--settings", `{"crossSessionInbound":"refuse"}`,
	}, dir, env)
	if err != nil {
		return nil, nil, err
	}
	defer proc.Stop(time.Second)
	models, usage := make(chan []byte, 1), make(chan []byte, 1)
	read := make(chan struct{})
	go func() {
		defer close(read)
		proc.Lines(func(b []byte) {
			for id, ch := range map[string]chan []byte{`"hermesh-models"`: models, `"hermesh-usage"`: usage} {
				if bytes.Contains(b, []byte(id)) {
					select {
					case ch <- bytes.Clone(b):
					default:
					}
				}
			}
		})
	}()
	if err := proc.WriteLine([]byte(`{"type":"control_request","request_id":"hermesh-models","request":{"subtype":"initialize"}}`)); err != nil {
		return nil, nil, err
	}
	var ms []runtime.Model
	select {
	case b := <-models:
		if ms, err = modelsFrom(b); err != nil || !withLimits {
			return ms, nil, err
		}
	case <-read:
		return nil, nil, errors.New("claude gave no models")
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	// skip_behaviors: only the limits, not the scan of every transcript.
	if proc.WriteLine([]byte(`{"type":"control_request","request_id":"hermesh-usage","request":{"subtype":"get_usage","skip_behaviors":true}}`)) != nil {
		return ms, nil, nil
	}
	select {
	case b := <-usage:
		return ms, limitsFrom(b), nil
	case <-read:
	case <-ctx.Done():
	}
	return ms, nil, nil
}

// usageAnswer is get_usage's (Claude Code 2.1.330,
// testdata/claude-2.1.330-get-usage.json): the plan, and in rate_limits each
// window by name (as rate_limit_event names them), how much of it is used,
// 0 to 100 here, and when it starts again (RFC 3339). rate_limits holds much
// else, of other shapes, which is left alone.
type usageAnswer struct {
	Type     string
	Response struct {
		Subtype   string
		RequestID string `json:"request_id"`
		Response  struct {
			SubscriptionType    string                     `json:"subscription_type"`
			RateLimitsAvailable bool                       `json:"rate_limits_available"`
			RateLimits          map[string]json.RawMessage `json:"rate_limits"`
		}
	}
}

// limitsFrom reads get_usage's answer; nil when it has no window (an API
// key, or an answer that failed).
func limitsFrom(line []byte) *runtime.Limits {
	var a usageAnswer
	if json.Unmarshal(line, &a) != nil || a.Type != "control_response" || a.Response.RequestID != "hermesh-usage" || a.Response.Subtype != "success" || !a.Response.Response.RateLimitsAvailable {
		return nil
	}
	out := runtime.Limits{Plan: a.Response.Response.SubscriptionType}
	for name, m := range limitMinutes {
		var w struct {
			Utilization *float64 `json:"utilization"`
			ResetsAt    string   `json:"resets_at"`
		}
		at, err := time.Time{}, json.Unmarshal(a.Response.Response.RateLimits[name], &w)
		if err == nil {
			at, err = time.Parse(time.RFC3339, w.ResetsAt)
		}
		if err == nil && w.Utilization != nil {
			out.Windows = append(out.Windows, runtime.LimitWindow{Minutes: m, UsedPercent: uint32(min(100, max(0, math.Round(*w.Utilization)))), ResetsAt: at.Truncate(time.Second)})
		}
	}
	if len(out.Windows) == 0 {
		return nil
	}
	slices.SortFunc(out.Windows, func(a, b runtime.LimitWindow) int { return cmp.Compare(a.Minutes, b.Minutes) })
	return &out
}

func modelsFrom(line []byte) ([]runtime.Model, error) {
	var m struct {
		Type     string
		Response struct {
			Subtype   string
			RequestID string `json:"request_id"`
			Error     string
			Response  struct {
				Models []struct {
					Value, DisplayName    string
					SupportedEffortLevels []string
				}
			}
		}
	}
	if err := json.Unmarshal(line, &m); err != nil {
		return nil, err
	}
	if m.Type != "control_response" || m.Response.RequestID != "hermesh-models" || m.Response.Subtype != "success" {
		return nil, fmt.Errorf("claude: %s", cmp.Or(m.Response.Error, "no models"))
	}
	var ms []runtime.Model
	for _, x := range m.Response.Response.Models {
		if x.Value != "" && x.Value != "default" {
			ms = append(ms, runtime.Model{ID: x.Value, Name: x.DisplayName, Efforts: x.SupportedEffortLevels})
		}
	}
	return ms, nil
}

func (d *Driver) Probe(ctx context.Context, cfg *sessionv1.ProviderInstanceConfig, workdir string) runtime.ProbeResult {
	bin := d.resolveBinary(cfg)
	if !runtime.Exists(bin) {
		return runtime.ProbeResult{
			Installed:            false,
			Compatibility:        sessionv1.CompatibilityStatus_COMPATIBILITY_STATUS_UNSUPPORTED,
			CompatibilityMessage: "claude CLI not found on PATH",
		}
	}
	pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var instEnv map[string]string
	if cfg != nil {
		instEnv = cfg.Env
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
	res.Authenticated, res.AuthLabel = claudeAuth(pctx, env, bin, workdir)
	return res
}

func BuildArgs(spec runtime.StartSpec) []string {
	permMode := "default"
	if spec.InteractionMode == sessionv1.InteractionMode_INTERACTION_MODE_PLAN {
		permMode = "plan"
	}
	var args []string
	if spec.Instance != nil && len(spec.Instance.LaunchArgs) > 0 {
		args = append(args, spec.Instance.LaunchArgs...)
	}
	fast, hasFast := false, false
	if spec.Selection != nil {
		fast, hasFast = runtime.SelectionFastMode(spec.Selection)
	}
	settings := `{"crossSessionInbound":"refuse"}`
	if spec.ReadOnly {
		// Only what reads, and every command asked about: one the owner allowed before would
		// else run without its gate. One --settings: a second would take the rule away.
		args = slices.DeleteFunc(args, func(a string) bool { return strings.HasSuffix(a, "dangerously-skip-permissions") })
		args = append(args, "--tools", "Read,Grep,Glob,Bash", "--strict-mcp-config")
		m := map[string]any{"crossSessionInbound": "refuse", "permissions": map[string]any{"ask": []string{"Bash"}}}
		if hasFast && fast {
			m["fastMode"], hasFast = true, false
		}
		b, _ := json.Marshal(m)
		settings = string(b)
	}
	args = append(args,
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--replay-user-messages",
		"--include-partial-messages",
		"--permission-prompt-tool", "stdio",
		"--permission-mode", permMode,
		"--settings", settings,
	)
	for _, dir := range spec.ReadDirs {
		if dir != "" {
			args = append(args, "--add-dir", dir)
		}
	}
	if spec.ResumeCursor != "" {
		args = append(args, "--resume", spec.ResumeCursor)
		if spec.ResumeAtItemID != "" {
			args = append(args, "--resume-session-at", spec.ResumeAtItemID)
		}
		if spec.ForkOnResume {
			args = append(args, "--fork-session")
		}
	}
	if spec.Selection != nil {
		if m := strings.TrimSpace(spec.Selection.Model); m != "" && m != "default" {
			args = append(args, "--model", m)
		}
		if sv := runtime.SelectionEffort(spec.Selection); sv != "" {
			args = append(args, "--effort", sv)
		}
		if hasFast && fast {
			args = append(args, "--settings", `{"fastMode":true}`)
		}
	}
	if len(spec.MCPServers) > 0 {
		servers := map[string]any{}
		for _, m := range spec.MCPServers {
			servers[m.Name] = map[string]any{"type": "stdio", "command": m.Command, "args": m.Args, "env": m.Env}
		}
		b, _ := json.Marshal(map[string]any{"mcpServers": servers})
		args = append(args, "--mcp-config", string(b))
	}
	if sys := strings.TrimSpace(spec.SystemPrompt); sys != "" {
		args = append(args, "--append-system-prompt", sys)
	}
	return args
}

func (d *Driver) StartSession(ctx context.Context, spec runtime.StartSpec) (runtime.Session, error) {
	bin := d.resolveBinary(spec.Instance)
	if !runtime.Exists(bin) {
		return nil, runtime.Fail(sessionv1.FailureKind_FAILURE_KIND_START_FAILED, "claude CLI not found")
	}
	var instEnv map[string]string
	if spec.Instance != nil {
		instEnv = spec.Instance.Env
	}
	env := d.buildEnv(instEnv, spec.ExtraEnv)
	spec.Timeline.Mark("resolve")
	// Open in Claude Code elsewhere (the app, a terminal): two programs would write the same
	// transcript, so this goes on in a copy of it (docs/session-import.md §2.6).
	forked := spec.ResumeCursor != "" && !spec.ForkOnResume && openElsewhere(env, spec.ResumeCursor)
	if forked {
		spec.ForkOnResume = true
	}
	proc, err := runtime.StartProc(ctx, bin, BuildArgs(spec), spec.Workdir, env)
	if err != nil {
		return nil, err
	}
	spec.Timeline.Mark("spawn")
	sessCtx, sessCancel := context.WithCancel(ctx)
	s := &session{
		proc:              proc,
		spec:              spec,
		selection:         proto.Clone(spec.Selection).(*sessionv1.ModelSelection),
		events:            make(chan runtime.Event, 256),
		skipToolResult:    map[string]bool{},
		asyncToolInputs:   map[string]claudeAsyncInput{},
		toolInputs:        map[string]claudeToolInput{},
		bgTasks:           map[string]*claudeBgTask{},
		seenInBgChanged:   map[string]bool{},
		activeInBgChanged: map[string]bool{},
		pendingControl:    map[string]chan controlReply{},
		sessionCtx:        sessCtx,
		sessionCancel:     sessCancel,
		turnCtx:           sessCtx,
	}
	s.alive.Store(true)
	if forked {
		s.emit(runtime.Event{Kind: runtime.EventNotice, Text: "Session is open in another Claude Code program; continued in a copy of the conversation.", ErrorCode: "forked_copy"})
	}
	go s.readLoop()

	initMsg := map[string]any{
		"type":       "control_request",
		"request_id": "hermesh-init",
		"request": map[string]any{
			"subtype": "initialize",
		},
	}
	if err := s.writeJSON(initMsg); err != nil {
		sessCancel()
		proc.Stop(time.Second)
		return nil, err
	}
	return s, nil
}

type claudeAsyncInput struct {
	kind    sessionv1.BackgroundTaskKind
	title   string
	command string
	awaited bool
}

type claudeToolInput struct {
	name         string
	command      string
	description  string
	taskID       string
	preTaskProcs map[int]int64
}

type claudeBgTask struct {
	taskID       string
	itemID       string
	kind         sessionv1.BackgroundTaskKind
	title        string
	command      string
	outputFile   string
	outputTail   string
	awaited      bool
	running      bool
	tailing      bool
	procWatching bool
	stopCh       chan struct{}
	stopOnce     sync.Once
}

func (b *claudeBgTask) stopTail() {
	if b != nil && b.stopCh != nil {
		b.stopOnce.Do(func() { close(b.stopCh) })
	}
}

type claudeTodoTask struct {
	id         string
	content    string
	activeForm string
	status     string
}

type controlReply struct {
	Subtype   string          `json:"subtype"`
	RequestID string          `json:"request_id"`
	Error     string          `json:"error"`
	Response  json.RawMessage `json:"response"`
}

type session struct {
	proc      *runtime.Proc
	spec      runtime.StartSpec
	events    chan runtime.Event
	alive     atomic.Bool
	reqSeq    atomic.Uint64
	itemSeq   atomic.Uint64
	closeOnce sync.Once

	emitMu       sync.RWMutex
	eventsClosed bool

	mu                 sync.Mutex
	selection          *sessionv1.ModelSelection
	sessionCtx         context.Context
	sessionCancel      context.CancelFunc
	turnCtx            context.Context
	inTurn             bool
	sent               int
	seen               int
	msgItemID          string
	msgUsed            bool
	thinking           bool // a thinking block is open; only readLoop touches it
	skipToolResult     map[string]bool
	asyncToolInputs    map[string]claudeAsyncInput // tool_use_id -> async launch metadata
	toolInputs         map[string]claudeToolInput  // tool_use_id -> tool call metadata
	bgTasks            map[string]*claudeBgTask    // task_id -> background task state
	seenInBgChanged    map[string]bool
	activeInBgChanged  map[string]bool
	todoTasks          map[string]*claudeTodoTask // task_id -> task item (Claude Code 2.1 TaskCreate/TaskUpdate)
	todoOrder          []string
	pendingTodoCreates map[string]*claudeTodoTask // tool_use_id -> pending TaskCreate item
	pendingTodoOrder   []string
	lastTodoSig        string
	pendingWakeup      bool
	compacting         bool
	compactCanceling   bool
	abandonedCompacts  int
	compactDone        chan error
	compactErr         string
	compactBoundary    bool
	compactCancelGrace time.Duration
	pendingControl     map[string]chan controlReply
	retryNotice        atomic.Value // string
}

func (s *session) hasRunningAwaitedBgLocked() bool {
	for _, bg := range s.bgTasks {
		if bg != nil && bg.running && bg.awaited {
			return true
		}
	}
	return false
}

func (s *session) PendingWakeup() bool {
	s.mu.Lock()
	pw := s.pendingWakeup || s.inTurn
	s.mu.Unlock()
	return pw
}

func (s *session) gateCtx() context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inTurn && s.turnCtx != nil && s.turnCtx.Err() == nil {
		return s.turnCtx
	}
	return s.sessionCtx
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

func (s *session) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.proc.WriteLine(b)
}

func (s *session) StartTurn(ctx context.Context, in runtime.TurnInput) error {
	if !s.Alive() {
		return runtime.ErrSessionClosed
	}
	s.mu.Lock()
	if s.compacting || s.compactCanceling {
		s.mu.Unlock()
		return errors.New("context compaction is in progress")
	}
	s.turnCtx = ctx
	s.inTurn = true
	s.pendingWakeup = false
	s.retryNotice.Store("")
	s.sent++
	s.msgItemID = fmt.Sprintf("msg_%d", s.itemSeq.Add(1))
	s.msgUsed = false
	s.skipToolResult = map[string]bool{}
	s.resetCompletedTodosLocked()
	s.mu.Unlock()
	return s.writeUserMessage(in.Prompt, in.Attachments)
}

func (s *session) Steer(_ context.Context, text string, atts []runtime.TurnAttachment) error {
	s.mu.Lock()
	if s.compacting || s.compactCanceling {
		s.mu.Unlock()
		return errors.New("context compaction is in progress")
	}
	if !s.inTurn && !s.hasRunningAwaitedBgLocked() && !s.pendingWakeup {
		s.mu.Unlock()
		return errors.New("no active turn to steer")
	}
	s.inTurn = true
	s.pendingWakeup = false
	s.sent++
	s.mu.Unlock()
	return s.writeUserMessage(text, atts)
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
	s.compactDone = nil
	s.compactErr = ""
	s.compactBoundary = false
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
	s.abandonedCompacts++
	done := s.clearCompactLocked()
	if done != nil {
		select {
		case done <- err:
		default:
		}
	}
	s.mu.Unlock()
}

func (s *session) isCompacting() bool {
	s.mu.Lock()
	c := s.compacting
	s.mu.Unlock()
	return c
}

func (s *session) cancelCompact(done chan error, cancelErr error) error {
	s.mu.Lock()
	stillCompacting := s.compacting && s.compactDone == done
	if stillCompacting {
		s.compactCanceling = true
	}
	s.mu.Unlock()
	if !stillCompacting {
		// Compaction already settled (result arrived concurrently with ctx.Done);
		// avoid sending an untargeted interrupt that could abort a newly started turn.
		select {
		case err := <-done:
			return err
		default:
			return cancelErr
		}
	}
	intErr := s.Interrupt(context.Background())
	s.mu.Lock()
	s.compactCanceling = false
	s.mu.Unlock()
	if intErr != nil {
		s.abandonCompactIf(done, cancelErr)
		return cancelErr
	}
	timer := time.NewTimer(s.compactGrace())
	defer timer.Stop()
	select {
	case <-done:
		return cancelErr
	case <-s.proc.Done():
		s.finishCompactIf(done, runtime.ErrSessionClosed)
		return cancelErr
	case <-timer.C:
		s.abandonCompactIf(done, cancelErr)
		return cancelErr
	}
}

// Compact compacts the context on request (runtime.Compacter): sends Claude Code's built-in
// /compact slash command and waits for it to finish. Compaction runs isolated from user turns:
// synthetic local-command output and result lines are swallowed rather than emitted as a turn,
// and failures (status compact_result=failed, is_error, or missing compact_boundary) return an
// error instead of succeeding silently.
func (s *session) Compact(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.Alive() {
		return runtime.ErrSessionClosed
	}
	done := make(chan error, 1)
	s.mu.Lock()
	if s.inTurn || s.compacting || s.compactCanceling || s.pendingWakeup || s.hasRunningAwaitedBgLocked() {
		s.mu.Unlock()
		return errors.New("the agent is working; compact after its turn ends")
	}
	s.compacting = true
	s.compactDone = done
	s.compactErr = ""
	s.compactBoundary = false
	s.mu.Unlock()

	if err := s.writeJSON(map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": "/compact",
		},
	}); err != nil {
		s.finishCompactIf(done, err)
		return err
	}

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return s.cancelCompact(done, ctx.Err())
	case <-s.proc.Done():
		s.finishCompactIf(done, runtime.ErrSessionClosed)
		return runtime.ErrSessionClosed
	}
}

func (s *session) writeUserMessage(text string, atts []runtime.TurnAttachment) error {
	var content any = text
	var blocks []any
	if len(atts) > 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
		for _, a := range atts {
			if strings.HasPrefix(a.MimeType, "image/") && len(a.Data) > 0 {
				blocks = append(blocks, map[string]any{
					"type": "image",
					"source": map[string]any{
						"type":       "base64",
						"media_type": a.MimeType,
						"data":       base64.StdEncoding.EncodeToString(a.Data),
					},
				})
			} else if a.Path != "" {
				blocks = append(blocks, map[string]any{
					"type": "text",
					"text": fmt.Sprintf("\n[Attached file: %s (%s)]", a.Path, a.Name),
				})
			}
		}
		content = blocks
	}
	err := s.writeJSON(map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": content,
		},
	})
	if err != nil {
		s.mu.Lock()
		s.sent--
		s.mu.Unlock()
	}
	return err
}

func (s *session) SetSelection(_ context.Context, sel *sessionv1.ModelSelection) error {
	if sel == nil {
		return nil
	}
	s.mu.Lock()
	prev := s.selection
	s.mu.Unlock()
	if prev != nil {
		prevFast, _ := runtime.SelectionFastMode(prev)
		nextFast, _ := runtime.SelectionFastMode(sel)
		if runtime.SelectionEffort(prev) != runtime.SelectionEffort(sel) || prevFast != nextFast {
			return runtime.ErrHotSwitchUnsupported
		}
	}
	id := fmt.Sprintf("hermesh-model-%d", s.reqSeq.Add(1))
	if err := s.writeJSON(map[string]any{
		"type":       "control_request",
		"request_id": id,
		"request": map[string]any{
			"subtype": "set_model",
			"model":   sel.Model,
		},
	}); err != nil {
		return err
	}
	s.mu.Lock()
	s.selection = proto.Clone(sel).(*sessionv1.ModelSelection)
	s.mu.Unlock()
	return nil
}

func (s *session) SetModes(_ context.Context, _ identityv1.RuntimeMode, im sessionv1.InteractionMode) error {
	mode := "default"
	if im == sessionv1.InteractionMode_INTERACTION_MODE_PLAN {
		mode = "plan"
	}
	id := fmt.Sprintf("hermesh-mode-%d", s.reqSeq.Add(1))
	return s.writeJSON(map[string]any{
		"type":       "control_request",
		"request_id": id,
		"request": map[string]any{
			"subtype": "set_permission_mode",
			"mode":    mode,
		},
	})
}

func (s *session) Interrupt(context.Context) error {
	id := fmt.Sprintf("hermesh-int-%d", s.reqSeq.Add(1))
	return s.writeJSON(map[string]any{
		"type":       "control_request",
		"request_id": id,
		"request":    map[string]any{"subtype": "interrupt"},
	})
}

func (s *session) RewindConversation(ctx context.Context, targetUserItemID, lastSeenUserItemID string) (bool, error) {
	if !s.Alive() || strings.TrimSpace(targetUserItemID) == "" {
		return false, nil
	}
	id := fmt.Sprintf("hermesh-rewind-%d", s.reqSeq.Add(1))
	ch := make(chan controlReply, 1)
	s.mu.Lock()
	s.pendingControl[id] = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pendingControl, id)
		s.mu.Unlock()
	}()
	req := map[string]any{
		"subtype":             "rewind_conversation",
		"target_message_uuid": targetUserItemID,
	}
	if lastSeenUserItemID != "" {
		req["last_seen_user_message_uuid"] = lastSeenUserItemID
	}
	if err := s.writeJSON(map[string]any{
		"type":       "control_request",
		"request_id": id,
		"request":    req,
	}); err != nil {
		return false, err
	}
	rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	select {
	case rep := <-ch:
		if rep.Subtype != "success" {
			if rep.Error != "" {
				return false, errors.New(rep.Error)
			}
			return false, nil
		}
		var rr struct {
			Rewound bool `json:"rewound"`
		}
		if len(rep.Response) > 0 && json.Unmarshal(rep.Response, &rr) == nil {
			return rr.Rewound, nil
		}
		return false, nil
	case <-rctx.Done():
		return false, rctx.Err()
	case <-s.proc.Done():
		return false, runtime.ErrSessionClosed
	}
}

func (s *session) StopBackgroundTask(ctx context.Context, taskID string) error {
	taskID = strings.TrimSpace(taskID)
	s.mu.Lock()
	var targets []*claudeBgTask
	if taskID != "" {
		if bg := s.bgTasks[taskID]; bg != nil && bg.running {
			targets = append(targets, bg)
		}
	} else {
		for _, bg := range s.bgTasks {
			if bg.running {
				targets = append(targets, bg)
			}
		}
	}
	inTurn := s.inTurn
	for _, bg := range targets {
		bg.running = false
		bg.stopTail()
	}
	if !s.hasRunningAwaitedBgLocked() {
		s.pendingWakeup = false
	}
	s.mu.Unlock()

	var firstErr error
	for _, bg := range targets {
		if !strings.HasPrefix(bg.taskID, "claude-schedule-") {
			reqID := fmt.Sprintf("hermesh-stop-task-%d", s.reqSeq.Add(1))
			if err := s.writeJSON(map[string]any{
				"type":       "control_request",
				"request_id": reqID,
				"request": map[string]any{
					"subtype": "stop_task",
					"task_id": bg.taskID,
				},
			}); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		s.emit(runtime.Event{
			Kind:                runtime.EventBackgroundTask,
			TaskID:              bg.taskID,
			ItemID:              bg.itemID,
			ToolName:            bg.title,
			Command:             bg.command,
			Output:              bg.outputTail,
			Text:                "stopped by user",
			ExitCode:            130,
			HasExitCode:         true,
			BackgroundKind:      bg.kind,
			BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED,
			BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
			BackgroundAwaited:   bg.awaited,
		})
		if bg.itemID != "" {
			s.emit(runtime.Event{
				Kind:        runtime.EventToolCompleted,
				ItemID:      bg.itemID,
				ToolName:    bg.title,
				Command:     bg.command,
				ExitCode:    130,
				HasExitCode: true,
				Output:      bg.outputTail,
			})
		}
	}
	if taskID == "" && inTurn {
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

// rateLimitInfo is a rate_limit_event's (Claude Code 2.1.330,
// testdata/claude-2.1.330-rate-limit-event.json): each window by name, how
// much of it is used (0 to 1) and when it starts again (Unix seconds).
type rateLimitInfo struct {
	UnifiedWindows map[string]struct {
		Utilization float64 `json:"utilization"`
		ResetsAt    int64   `json:"resetsAt"`
	} `json:"unifiedWindows"`
}

// limitMinutes are the windows Claude Code names, by their length; one it
// names otherwise is left out.
var limitMinutes = map[string]uint32{"five_hour": 5 * 60, "seven_day": 7 * 24 * 60}

func (r *rateLimitInfo) limits() (runtime.Limits, bool) {
	var out runtime.Limits
	for name, w := range r.UnifiedWindows {
		if m, ok := limitMinutes[name]; ok && w.ResetsAt > 0 {
			out.Windows = append(out.Windows, runtime.LimitWindow{Minutes: m, UsedPercent: uint32(min(100, max(0, math.Round(w.Utilization*100)))), ResetsAt: time.Unix(w.ResetsAt, 0)})
		}
	}
	slices.SortFunc(out.Windows, func(a, b runtime.LimitWindow) int { return cmp.Compare(a.Minutes, b.Minutes) })
	return out, len(out.Windows) > 0
}

type wireLine struct {
	Type            string `json:"type"`
	Subtype         string `json:"subtype"`
	SessionID       string `json:"session_id"`
	Model           string `json:"model"`
	TaskID          string `json:"task_id"`
	ToolUseID       string `json:"tool_use_id"`
	Description     string `json:"description"`
	TaskType        string `json:"task_type"`
	Status          string `json:"status"`
	CompactResult   string `json:"compact_result"`
	CompactError    string `json:"compact_error"`
	LocalCommand    string `json:"local_command"`
	LocalCommandRun *struct {
		Command string `json:"command"`
	} `json:"local_command_run"`
	Summary    string `json:"summary"`
	OutputFile string `json:"output_file"`
	Timestamp  string `json:"timestamp"`
	Patch      *struct {
		Status         string `json:"status"`
		Description    string `json:"description"`
		Error          string `json:"error"`
		EndTime        int64  `json:"end_time"`
		IsBackgrounded *bool  `json:"is_backgrounded"`
	} `json:"patch"`
	Tasks []struct {
		TaskID      string `json:"task_id"`
		TaskType    string `json:"task_type"`
		Description string `json:"description"`
	} `json:"tasks"`
	Statuses []struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"statuses"`
	Message        json.RawMessage `json:"message"`
	UUID           string          `json:"uuid"`
	RequestID      string          `json:"request_id"`
	Request        json.RawMessage `json:"request"`
	Response       json.RawMessage `json:"response"`
	Result         string          `json:"result"`
	IsError        bool            `json:"is_error"`
	IsReplay       bool            `json:"isReplay"`
	Event          json.RawMessage `json:"event"`
	ParentToolID   string          `json:"parent_tool_use_id"`
	Errors         []string        `json:"errors"`
	TerminalReason string          `json:"terminal_reason"`
	CostUSD        float64         `json:"total_cost_usd"`
	Usage          struct {
		InputTokens  uint64 `json:"input_tokens"`
		CacheCreate  uint64 `json:"cache_creation_input_tokens"`
		CacheRead    uint64 `json:"cache_read_input_tokens"`
		OutputTokens uint64 `json:"output_tokens"`
	} `json:"usage"`

	// rate_limit_event lines: the account's windows (once a turn).
	RateLimitInfo *rateLimitInfo `json:"rate_limit_info"`
}

func (s *session) readLoop() {
	var heldResult *wireLine
	defer func() {
		if heldResult != nil {
			s.emitResultLine(*heldResult)
		}
		s.finishCompact(runtime.ErrSessionClosed)
		s.alive.Store(false)
		s.closeEvents()
	}()
	_ = s.proc.Lines(func(raw []byte) {
		var l wireLine
		if json.Unmarshal(bytes.TrimSpace(raw), &l) != nil {
			return
		}
		switch l.Type {
		case "rate_limit_event":
			if s.spec.Limits != nil && l.RateLimitInfo != nil {
				if lim, ok := l.RateLimitInfo.limits(); ok {
					s.spec.Limits(lim)
				}
			}
		case "system":
			switch l.Subtype {
			case "init":
				s.spec.Timeline.Event("turn_accepted")
				s.proc.SnapshotBaseline()
				if l.SessionID != "" {
					s.emit(runtime.Event{
						Kind:         runtime.EventNativeSession,
						NativeID:     l.SessionID,
						ResumeCursor: l.SessionID,
						Model:        l.Model,
					})
				}
			case "task_started", "task_progress", "task_notification":
				s.handleTaskSystemLine(l)
			case "status":
				if l.CompactResult == "failed" {
					msg := strings.TrimSpace(l.CompactError)
					if msg == "" {
						msg = "context compaction failed"
					}
					s.mu.Lock()
					if s.compacting {
						s.compactErr = msg
					}
					s.mu.Unlock()
				}
			case "compact_boundary":
				// Claude Code replaced the context so far with a summary (on its own near the
				// limit, or after Compact): the owner should know the agent no longer has the
				// earlier words.
				s.mu.Lock()
				if s.compacting {
					s.compactBoundary = true
				}
				s.mu.Unlock()
				s.emit(runtime.Event{
					Kind:      runtime.EventNotice,
					Text:      "Context compacted: the agent summarized the conversation so far and works from the summary now.",
					ErrorCode: "context_compacted",
				})
			case "task_updated":
				s.handleTaskUpdatedLine(l)
			case "background_tasks_changed":
				s.handleBackgroundTasksChanged(l)
			case "task_list_statuses":
				if ev, ok := s.applyClaudeTaskStatuses(l.Statuses); ok {
					s.emit(ev)
				}
			case "api_retry":
				var r struct {
					Attempt      int    `json:"attempt"`
					RetryDelayMs int    `json:"retry_delay_ms"`
					ErrorStatus  int    `json:"error_status"`
					Error        string `json:"error"`
				}
				if json.Unmarshal(raw, &r) == nil {
					reason := strings.TrimSpace(r.Error)
					if r.ErrorStatus > 0 && reason != "" {
						reason = fmt.Sprintf("HTTP %d %s", r.ErrorStatus, reason)
					} else if r.ErrorStatus > 0 {
						reason = fmt.Sprintf("HTTP %d", r.ErrorStatus)
					}
					if reason == "" {
						reason = "API error"
					}
					msg := fmt.Sprintf("attempt %d failed (%s), retrying", max(1, r.Attempt), reason)
					if r.RetryDelayMs > 0 {
						msg += fmt.Sprintf(" in %.1fs", float64(r.RetryDelayMs)/1000)
					}
					s.retryNotice.Store(msg)
				}
			}

		case "stream_event":
			if s.isCompacting() {
				return
			}
			s.spec.Timeline.Event("model_stream")
			if l.ParentToolID != "" {
				return
			}
			var ev struct {
				Type  string `json:"type"`
				Delta struct {
					Type     string `json:"type"`
					Text     string `json:"text"`
					Thinking string `json:"thinking"`
				} `json:"delta"`
				ContentBlock struct {
					Type string `json:"type"`
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"content_block"`
			}
			if json.Unmarshal(l.Event, &ev) != nil {
				return
			}
			// A thinking block's start and stop say when the model thinks, even when its text is withheld.
			if ev.Type == "content_block_start" && (ev.ContentBlock.Type == "thinking" || ev.ContentBlock.Type == "redacted_thinking") {
				s.thinking = true
				s.mu.Lock()
				s.pendingWakeup = false
				msgID := s.msgItemID
				s.mu.Unlock()
				s.emit(runtime.Event{Kind: runtime.EventReasoningDelta, ItemID: "rsn_" + msgID, HoldUntilComplete: true})
			} else if ev.Type == "content_block_stop" && s.thinking {
				s.thinking = false
				s.mu.Lock()
				msgID := s.msgItemID
				s.mu.Unlock()
				s.emit(runtime.Event{Kind: runtime.EventReasoningCompleted, ItemID: "rsn_" + msgID})
			} else if ev.Type == "content_block_start" && ev.ContentBlock.Type == "tool_use" &&
				ev.ContentBlock.ID != "" && ev.ContentBlock.Name != "" &&
				!isClaudeProgressTool(ev.ContentBlock.Name) &&
				ev.ContentBlock.Name != "AskUserQuestion" && ev.ContentBlock.Name != "ExitPlanMode" {
				s.settleScheduledWakeups()
				s.mu.Lock()
				s.pendingWakeup = false
				if s.msgUsed {
					s.msgItemID = fmt.Sprintf("msg_%d", s.itemSeq.Add(1))
					s.msgUsed = false
				}
				s.mu.Unlock()
				s.emit(runtime.Event{
					Kind:     runtime.EventToolStarted,
					ItemID:   ev.ContentBlock.ID,
					ToolName: ev.ContentBlock.Name,
				})
			}
			if ev.Type == "content_block_delta" {
				if ev.Delta.Type == "text_delta" && ev.Delta.Text != "" {
					s.settleScheduledWakeups()
					s.mu.Lock()
					s.pendingWakeup = false
					msgID := s.msgItemID
					s.msgUsed = true
					s.mu.Unlock()
					s.emit(runtime.Event{Kind: runtime.EventAssistantDelta, ItemID: msgID, Text: ev.Delta.Text})
				} else if ev.Delta.Type == "thinking_delta" && ev.Delta.Thinking != "" {
					s.mu.Lock()
					s.pendingWakeup = false
					msgID := s.msgItemID
					s.mu.Unlock()
					s.emit(runtime.Event{Kind: runtime.EventReasoningDelta, ItemID: "rsn_" + msgID, Text: ev.Delta.Thinking, HoldUntilComplete: s.thinking})
				}
			}

		case "assistant":
			if l.ParentToolID != "" {
				return
			}
			s.mu.Lock()
			suppressCompact := s.compacting || (l.LocalCommandRun != nil && l.LocalCommandRun.Command == "compact" && s.abandonedCompacts > 0)
			s.mu.Unlock()
			if suppressCompact {
				return
			}
			if l.UUID != "" {
				s.emit(runtime.Event{Kind: runtime.EventTurnAnchor, NativeLastItemID: l.UUID})
			}
			s.mu.Lock()
			s.pendingWakeup = false
			s.mu.Unlock()
			var m struct {
				Content []struct {
					Type  string          `json:"type"`
					Text  string          `json:"text"`
					ID    string          `json:"id"`
					Name  string          `json:"name"`
					Input json.RawMessage `json:"input"`
				} `json:"content"`
			}
			if json.Unmarshal(l.Message, &m) == nil {
				for _, c := range m.Content {
					switch c.Type {
					case "text":
						if strings.TrimSpace(c.Text) != "" {
							s.settleScheduledWakeups()
							s.mu.Lock()
							msgID := s.msgItemID
							s.msgItemID = fmt.Sprintf("msg_%d", s.itemSeq.Add(1))
							s.msgUsed = false
							s.mu.Unlock()
							s.emit(runtime.Event{Kind: runtime.EventAssistantMessage, ItemID: msgID, Text: c.Text})
						}
					case "tool_use":
						s.settleScheduledWakeups()
						var preProcs map[int]int64
						if s.proc != nil && (c.Name == "Bash" || c.Name == "PowerShell" || c.Name == "Monitor") {
							preProcs = s.proc.SnapshotTaskPreExisting()
						}
						s.mu.Lock()
						if s.msgUsed {
							s.msgItemID = fmt.Sprintf("msg_%d", s.itemSeq.Add(1))
							s.msgUsed = false
						}
						if isClaudeProgressTool(c.Name) {
							if c.ID != "" {
								s.skipToolResult[c.ID] = true
							}
							ev, ok := s.applyClaudeProgressToolLocked(c.ID, c.Name, c.Input)
							s.mu.Unlock()
							if ok {
								s.emit(ev)
							}
							continue
						}
						if c.Name == "AskUserQuestion" || c.Name == "ExitPlanMode" {
							if c.ID != "" {
								s.skipToolResult[c.ID] = true
							}
							s.mu.Unlock()
							continue
						}
						_, cmd, targetPath := classifyTool(c.Name, c.Input)
						desc := toolDescription(c.Input)
						ctrlTaskID := extractClaudeControlTaskID(c.Input)
						asyncMeta, isAsyncLaunch := detectClaudeAsyncTool(c.Name, c.Input)
						if c.ID != "" {
							if s.toolInputs == nil {
								s.toolInputs = map[string]claudeToolInput{}
							}
							s.toolInputs[c.ID] = claudeToolInput{
								name:         c.Name,
								command:      cmd,
								description:  desc,
								taskID:       ctrlTaskID,
								preTaskProcs: preProcs,
							}
						}
						if isAsyncLaunch && c.ID != "" {
							s.asyncToolInputs[c.ID] = asyncMeta
							// Attach command to an already-arrived task_started if ordered first.
							for _, bg := range s.bgTasks {
								if bg.itemID == c.ID && bg.command == "" && asyncMeta.command != "" {
									bg.command = asyncMeta.command
								}
							}
						}
						var stoppedSchedules []*claudeBgTask
						if c.Name == "ScheduleWakeup" && !isAsyncLaunch {
							for _, prev := range s.bgTasks {
								if prev.running && prev.kind == sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SCHEDULE {
									prev.running = false
									stoppedSchedules = append(stoppedSchedules, prev)
								}
							}
						}
						s.mu.Unlock()
						for _, prev := range stoppedSchedules {
							s.emit(runtime.Event{
								Kind:                runtime.EventBackgroundTask,
								TaskID:              prev.taskID,
								ItemID:              prev.itemID,
								ToolName:            prev.title,
								BackgroundKind:      prev.kind,
								BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED,
								BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
								BackgroundAwaited:   true,
								Text:                "stopped",
								HasExitCode:         true,
								ExitCode:            130,
							})
							if prev.itemID != "" {
								s.emit(runtime.Event{
									Kind:        runtime.EventToolCompleted,
									ItemID:      prev.itemID,
									ToolName:    prev.title,
									ExitCode:    130,
									HasExitCode: true,
								})
							}
						}
						summaryPath := toolSummaryPath(c.Input, targetPath)
						s.emit(runtime.Event{
							Kind:     runtime.EventToolStarted,
							ItemID:   c.ID,
							Text:     desc,
							ToolName: c.Name,
							Command:  cmd,
							Input:    runtime.FormatToolJSON(c.Input),
							FilePath: summaryPath,
						})
						if isAsyncLaunch && asyncMeta.kind == sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SCHEDULE && c.ID != "" {
							schedID := "claude-schedule-" + c.ID
							s.mu.Lock()
							var superseded []*claudeBgTask
							for _, prev := range s.bgTasks {
								if prev.running && prev.kind == sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SCHEDULE {
									prev.running = false
									superseded = append(superseded, prev)
								}
							}
							s.bgTasks[schedID] = &claudeBgTask{
								taskID:  schedID,
								itemID:  c.ID,
								kind:    sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SCHEDULE,
								title:   asyncMeta.title,
								awaited: true,
								running: true,
							}
							s.mu.Unlock()
							for _, prev := range superseded {
								s.emit(runtime.Event{
									Kind:                runtime.EventBackgroundTask,
									TaskID:              prev.taskID,
									ItemID:              prev.itemID,
									ToolName:            prev.title,
									BackgroundKind:      prev.kind,
									BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED,
									BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
									BackgroundAwaited:   true,
									Text:                "superseded",
								})
								if prev.itemID != "" {
									s.emit(runtime.Event{
										Kind:        runtime.EventToolCompleted,
										ItemID:      prev.itemID,
										ToolName:    prev.title,
										ExitCode:    0,
										HasExitCode: true,
									})
								}
							}
							s.emit(runtime.Event{
								Kind:                runtime.EventBackgroundTask,
								TaskID:              schedID,
								ItemID:              c.ID,
								ToolName:            asyncMeta.title,
								BackgroundKind:      sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SCHEDULE,
								BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING,
								BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
								BackgroundAwaited:   true,
							})
						}
					}
				}
			}

		case "user":
			if s.isCompacting() {
				return
			}
			if l.IsReplay {
				s.mu.Lock()
				s.seen++
				s.mu.Unlock()
				heldResult = nil
				if l.UUID != "" {
					s.emit(runtime.Event{
						Kind:             runtime.EventTurnAnchor,
						NativeUserItemID: l.UUID,
						NativeLastItemID: l.UUID,
					})
				}
				return
			}
			if l.ParentToolID != "" {
				return
			}
			if l.UUID != "" {
				s.emit(runtime.Event{Kind: runtime.EventTurnAnchor, NativeLastItemID: l.UUID})
			}
			var rawMsg struct {
				Content json.RawMessage `json:"content"`
			}
			if json.Unmarshal(l.Message, &rawMsg) == nil && len(rawMsg.Content) > 0 {
				var strContent string
				if json.Unmarshal(rawMsg.Content, &strContent) == nil {
					if strings.Contains(strContent, "<task-notification>") {
						s.handleTaskNotificationXML(strContent, l.Timestamp)
					}
					return
				}
				var blocks []struct {
					Type      string          `json:"type"`
					Text      string          `json:"text"`
					ToolUseID string          `json:"tool_use_id"`
					Content   json.RawMessage `json:"content"`
					IsError   bool            `json:"is_error"`
				}
				if json.Unmarshal(rawMsg.Content, &blocks) == nil {
					for _, c := range blocks {
						if c.Type == "text" && strings.Contains(c.Text, "<task-notification>") {
							s.handleTaskNotificationXML(c.Text, l.Timestamp)
							continue
						}
						if c.Type == "tool_result" && c.ToolUseID != "" {
							resText := extractToolResultText(c.Content)
							ackID, ackOutFile, isBgAck := extractClaudeBgAck(resText)
							s.mu.Lock()
							skip := s.skipToolResult[c.ToolUseID]
							_, hasPendingTodo := s.pendingTodoCreates[c.ToolUseID]
							asyncMeta, wasAsyncLaunch := s.asyncToolInputs[c.ToolUseID]
							toolIn, hasToolIn := s.toolInputs[c.ToolUseID]
							hasRunningBg := false
							hasSettledBg := false
							for _, bg := range s.bgTasks {
								if bg.itemID == c.ToolUseID {
									if bg.running {
										hasRunningBg = true
									} else {
										hasSettledBg = true
									}
								}
							}
							if !wasAsyncLaunch && !c.IsError && isBgAck && hasToolIn && (toolIn.name == "Bash" || toolIn.name == "PowerShell") {
								cmd := strings.TrimSpace(toolIn.command)
								title := cmp.Or(strings.TrimSpace(toolIn.description), cmd, toolIn.name)
								kind := sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_COMMAND
								awaited := true
								if runtime.IsDaemonCommand(cmd, title) {
									kind = sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON
									awaited = false
								}
								asyncMeta = claudeAsyncInput{kind: kind, title: title, command: cmd, awaited: awaited}
								wasAsyncLaunch = true
								s.asyncToolInputs[c.ToolUseID] = asyncMeta
							}
							s.mu.Unlock()
							if hasPendingTodo {
								if ev, ok := s.settleClaudePendingTaskCreate(c.ToolUseID, resText, c.IsError); ok {
									s.emit(ev)
								}
							}
							if skip {
								continue
							}
							// Async Bash/PowerShell/Monitor/Subagent/ScheduleWakeup immediately return a launch
							// acknowledgement tool_result while the real background task continues running!
							if !c.IsError && (hasRunningBg || wasAsyncLaunch) {
								if hasRunningBg && ackOutFile != "" {
									var tailBg *claudeBgTask
									s.mu.Lock()
									for _, bg := range s.bgTasks {
										if bg.itemID == c.ToolUseID && bg.running && bg.outputFile == "" {
											bg.outputFile = ackOutFile
											if !bg.tailing {
												if bg.stopCh == nil {
													bg.stopCh = make(chan struct{})
												}
												bg.tailing = true
												tailBg = bg
											}
										}
									}
									s.mu.Unlock()
									if tailBg != nil {
										s.startClaudeOutputTailer(tailBg)
									}
								} else if !hasRunningBg && !hasSettledBg && wasAsyncLaunch {
									// Synthesize background task if CLI version didn't emit task_started first.
									synthID := ackID
									if synthID == "" {
										synthID = "claude-bg-" + c.ToolUseID
									}
									s.mu.Lock()
									if s.bgTasks[synthID] == nil {
										bg := &claudeBgTask{
											taskID:     synthID,
											itemID:     c.ToolUseID,
											kind:       asyncMeta.kind,
											title:      asyncMeta.title,
											command:    asyncMeta.command,
											outputFile: ackOutFile,
											awaited:    asyncMeta.awaited,
											running:    true,
											stopCh:     make(chan struct{}),
										}
										shouldTail := ackOutFile != ""
										if shouldTail {
											bg.tailing = true
										}
										shouldProcWatch := asyncMeta.kind == sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_COMMAND ||
											asyncMeta.kind == sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON
										if shouldProcWatch {
											bg.procWatching = true
										}
										s.bgTasks[synthID] = bg
										s.mu.Unlock()
										if !asyncMeta.awaited {
											s.proc.SnapshotDaemonBaseline()
										}
										if shouldTail {
											s.startClaudeOutputTailer(bg)
										}
										if shouldProcWatch {
											s.startClaudeProcWatch(bg, toolIn.preTaskProcs)
										}
										s.emit(runtime.Event{
											Kind:                runtime.EventBackgroundTask,
											TaskID:              synthID,
											ItemID:              c.ToolUseID,
											ToolName:            asyncMeta.title,
											Command:             asyncMeta.command,
											BackgroundKind:      asyncMeta.kind,
											BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING,
											BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
											BackgroundAwaited:   asyncMeta.awaited,
										})
									} else {
										s.mu.Unlock()
									}
								}
								continue
							}
							if !c.IsError && hasToolIn {
								s.reconcileClaudeControlToolResult(toolIn, resText, l.Timestamp)
							}
							kept, _ := runtime.KeepOutput(resText)
							exit := int32(0)
							if c.IsError {
								exit = 1
								if hasRunningBg {
									var failedBg []runtime.Event
									s.mu.Lock()
									for _, bg := range s.bgTasks {
										if bg.itemID == c.ToolUseID && bg.running {
											bg.running = false
											bg.stopTail()
											failedBg = append(failedBg, runtime.Event{
												Kind:                runtime.EventBackgroundTask,
												TaskID:              bg.taskID,
												ItemID:              bg.itemID,
												ToolName:            bg.title,
												Command:             bg.command,
												Output:              kept,
												ExitCode:            1,
												HasExitCode:         true,
												BackgroundKind:      bg.kind,
												BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED,
												BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
												BackgroundAwaited:   bg.awaited,
											})
										}
									}
									s.mu.Unlock()
									for _, ev := range failedBg {
										s.emit(ev)
									}
								}
							}
							s.emit(runtime.Event{
								Kind:     runtime.EventToolCompleted,
								ItemID:   c.ToolUseID,
								ExitCode: exit,
								Output:   kept,
							})
						}
					}
				}
			}

		case "result":
			s.mu.Lock()
			if s.compacting {
				compErr := s.compactErr
				sawBoundary := s.compactBoundary
				var err error
				switch {
				case l.Subtype == "interrupted" || l.TerminalReason == "interrupted":
					err = errors.New("context compaction interrupted")
				case l.IsError:
					msg := strings.TrimSpace(strings.Join(l.Errors, "; "))
					if msg == "" {
						msg = strings.TrimSpace(l.Result)
					}
					if msg == "" {
						msg = "context compaction failed"
					}
					err = errors.New(msg)
				case compErr != "":
					err = errors.New(compErr)
				case !sawBoundary:
					msg := strings.TrimSpace(l.Result)
					if msg == "" {
						msg = "context compaction did not complete"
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
			if l.LocalCommand == "compact" && s.abandonedCompacts > 0 {
				s.abandonedCompacts--
				s.mu.Unlock()
				return
			}
			s.mu.Unlock()
			inTok := l.Usage.InputTokens + l.Usage.CacheCreate + l.Usage.CacheRead
			s.emit(runtime.Event{
				Kind: runtime.EventUsage,
				Usage: &sessionv1.ContextWindowUsage{
					InputTokens:        inTok,
					OutputTokens:       l.Usage.OutputTokens,
					CacheReadTokens:    l.Usage.CacheRead,
					ContextUsedTokens:  inTok + l.Usage.OutputTokens,
					ContextLimitTokens: 200000,
				},
			})
			isTerminalErr := l.IsError || l.TerminalReason == "prompt_too_long"
			s.mu.Lock()
			if s.seen < s.sent && !isTerminalErr {
				cp := l
				heldResult = &cp
				s.mu.Unlock()
				return
			}
			heldResult = nil
			s.inTurn = false
			s.pendingWakeup = false
			s.msgItemID = fmt.Sprintf("msg_%d", s.itemSeq.Add(1))
			s.msgUsed = false
			vanishedEvents := s.settleVanishedBgTasksLocked(l.Timestamp)
			s.mu.Unlock()

			for _, ev := range vanishedEvents {
				s.emit(ev)
			}
			s.emitResultLine(l)

		case "control_request":
			go s.handleControlRequest(l.RequestID, l.Request)

		case "control_response":
			var rep controlReply
			if len(l.Response) > 0 && json.Unmarshal(l.Response, &rep) == nil && rep.RequestID != "" {
				if rep.RequestID == "hermesh-init" {
					// StartSession does not wait for this answer: the turn is sent while the CLI starts.
					s.spec.Timeline.Event("cli_ready")
				}
				s.mu.Lock()
				ch := s.pendingControl[rep.RequestID]
				s.mu.Unlock()
				if ch != nil {
					select {
					case ch <- rep:
					default:
					}
				}
			}
		}
	})
}

func (s *session) emitResultLine(l wireLine) {
	if l.Subtype == "interrupted" || l.TerminalReason == "interrupted" {
		s.emit(runtime.Event{Kind: runtime.EventTurnInterrupted})
		return
	}
	if l.IsError || l.TerminalReason == "prompt_too_long" {
		msg := strings.TrimSpace(strings.Join(l.Errors, "; "))
		if msg == "" {
			msg = strings.TrimSpace(l.Result)
		}
		if msg == "" && l.TerminalReason == "prompt_too_long" {
			msg = "prompt too long for context window"
		}
		if msg == "" {
			msg = "claude reported an error"
		}
		code := l.Subtype
		if code == "" {
			code = l.TerminalReason
		}
		kind := runtime.Classify(msg)
		if l.TerminalReason == "prompt_too_long" {
			kind = sessionv1.FailureKind_FAILURE_KIND_CONTEXT_OVERFLOW
		} else if s.spec.ResumeCursor != "" && runtime.IsResumeRejected(msg) {
			kind = sessionv1.FailureKind_FAILURE_KIND_RESUME_REJECTED
		}
		s.emit(runtime.Event{
			Kind:         runtime.EventTurnFailed,
			ErrorCode:    code,
			ErrorMessage: msg,
			Failure:      &runtime.Failure{Kind: kind, Message: msg},
		})
		return
	}
	s.emit(runtime.Event{Kind: runtime.EventTurnCompleted})
}

func extractToolResultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		var parts []string
		for _, b := range blocks {
			if b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return runtime.FormatToolJSON(raw)
}

func toolSummaryPath(raw json.RawMessage, targetPath string) string {
	if targetPath != "" {
		return targetPath
	}
	var extra struct {
		Pattern string `json:"pattern"`
		URL     string `json:"url"`
		Query   string `json:"query"`
	}
	if json.Unmarshal(raw, &extra) == nil {
		for _, s := range []string{extra.Pattern, extra.URL, extra.Query} {
			if s != "" {
				return s
			}
		}
	}
	return ""
}

func toolDescription(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var in struct {
		Description string `json:"description"`
	}
	if json.Unmarshal(raw, &in) == nil {
		return strings.TrimSpace(in.Description)
	}
	return ""
}

var claudeTaskCreatedRe = regexp.MustCompile(`^Task #(\S+)\s+created`)

func isClaudeProgressTool(name string) bool {
	switch name {
	case "TodoWrite", "TodoRead", "TaskCreate", "TaskUpdate", "TaskList", "TaskGet":
		return true
	}
	return strings.HasSuffix(name, "__update_plan") || strings.HasSuffix(name, "__update_steps")
}

func (s *session) resetCompletedTodosLocked() {
	for _, id := range s.todoOrder {
		if t := s.todoTasks[id]; t != nil && t.status != "completed" && t.status != "skipped" {
			return
		}
	}
	if len(s.pendingTodoOrder) > 0 {
		return
	}
	clear(s.todoTasks)
	s.todoOrder = nil
	s.lastTodoSig = ""
}

func (s *session) snapshotClaudeTodosLocked() (runtime.Event, bool) {
	var steps []*sessionv1.TodoStep
	var focus string
	var sigBuf strings.Builder
	sigBuf.WriteString("tasks")
	appendTask := func(t *claudeTodoTask) {
		if t == nil || t.content == "" {
			return
		}
		st := runtime.NormalizeTodoStatus(t.status)
		steps = append(steps, &sessionv1.TodoStep{Text: t.content, Status: st})
		if st == "in_progress" && focus == "" {
			if t.activeForm != "" {
				focus = t.activeForm
			} else {
				focus = t.content
			}
		}
		sigBuf.WriteByte(0)
		sigBuf.WriteString(st)
		sigBuf.WriteByte(':')
		sigBuf.WriteString(t.content)
	}
	for _, id := range s.todoOrder {
		appendTask(s.todoTasks[id])
	}
	for _, uid := range s.pendingTodoOrder {
		appendTask(s.pendingTodoCreates[uid])
	}
	sigBuf.WriteByte(0)
	sigBuf.WriteString(focus)
	sig := sigBuf.String()
	if sig == s.lastTodoSig {
		return runtime.Event{}, false
	}
	s.lastTodoSig = sig
	return runtime.Event{
		Kind:      runtime.EventTodoUpdated,
		ItemID:    "todo",
		Text:      focus,
		HasFocus:  true,
		TodoSteps: steps,
	}, true
}

func (s *session) applyClaudeProgressToolLocked(toolUseID, name string, raw json.RawMessage) (runtime.Event, bool) {
	switch name {
	case "TodoRead", "TaskList", "TaskGet":
		return runtime.Event{}, false
	case "TodoWrite":
		steps, focus, ok := parseClaudeTodoWrite(raw)
		if !ok {
			return runtime.Event{}, false
		}
		clear(s.todoTasks)
		s.todoOrder = nil
		clear(s.pendingTodoCreates)
		s.pendingTodoOrder = nil
		s.lastTodoSig = ""
		return runtime.Event{
			Kind:      runtime.EventTodoUpdated,
			ItemID:    "todo",
			Text:      focus,
			HasFocus:  true,
			TodoSteps: steps,
		}, true
	case "TaskCreate":
		subject, activeForm, ok := parseClaudeTaskCreate(raw)
		if !ok {
			return runtime.Event{}, false
		}
		if s.pendingTodoCreates == nil {
			s.pendingTodoCreates = map[string]*claudeTodoTask{}
		}
		key := toolUseID
		if key == "" {
			key = fmt.Sprintf("pending_%d", len(s.pendingTodoOrder)+1)
		}
		if _, exists := s.pendingTodoCreates[key]; !exists {
			s.pendingTodoOrder = append(s.pendingTodoOrder, key)
		}
		s.pendingTodoCreates[key] = &claudeTodoTask{
			content:    subject,
			activeForm: activeForm,
			status:     "pending",
		}
		return s.snapshotClaudeTodosLocked()
	case "TaskUpdate":
		taskID, status, subject, activeForm, ok := parseClaudeTaskUpdate(raw)
		if !ok {
			return runtime.Event{}, false
		}
		if strings.EqualFold(status, "deleted") {
			delete(s.todoTasks, taskID)
			s.todoOrder = slices.DeleteFunc(s.todoOrder, func(id string) bool { return id == taskID })
			return s.snapshotClaudeTodosLocked()
		}
		if s.todoTasks == nil {
			s.todoTasks = map[string]*claudeTodoTask{}
		}
		t := s.todoTasks[taskID]
		if t == nil {
			if subject == "" {
				return runtime.Event{}, false
			}
			t = &claudeTodoTask{id: taskID, content: subject, status: "pending"}
			s.todoTasks[taskID] = t
			s.todoOrder = append(s.todoOrder, taskID)
		}
		if subject != "" {
			t.content = subject
		}
		if activeForm != "" {
			t.activeForm = activeForm
		}
		if status != "" {
			t.status = runtime.NormalizeTodoStatus(status)
		}
		return s.snapshotClaudeTodosLocked()
	default:
		steps, focus, hasFocus, ok := parseClaudePlanItems(raw)
		if !ok {
			return runtime.Event{}, false
		}
		return runtime.Event{
			Kind:      runtime.EventTodoUpdated,
			ItemID:    "todo",
			Text:      focus,
			HasFocus:  hasFocus,
			TodoSteps: steps,
		}, true
	}
}

func (s *session) settleClaudePendingTaskCreate(toolUseID, resText string, isErr bool) (runtime.Event, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending := s.pendingTodoCreates[toolUseID]
	if pending == nil {
		return runtime.Event{}, false
	}
	delete(s.pendingTodoCreates, toolUseID)
	s.pendingTodoOrder = slices.DeleteFunc(s.pendingTodoOrder, func(id string) bool { return id == toolUseID })
	if isErr {
		return s.snapshotClaudeTodosLocked()
	}
	m := claudeTaskCreatedRe.FindStringSubmatch(strings.TrimSpace(resText))
	if len(m) < 2 || m[1] == "" {
		return s.snapshotClaudeTodosLocked()
	}
	taskID := m[1]
	if s.todoTasks == nil {
		s.todoTasks = map[string]*claudeTodoTask{}
	}
	if _, exists := s.todoTasks[taskID]; !exists {
		pending.id = taskID
		s.todoTasks[taskID] = pending
		s.todoOrder = append(s.todoOrder, taskID)
	}
	return s.snapshotClaudeTodosLocked()
}

func (s *session) applyClaudeTaskStatuses(statuses []struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}) (runtime.Event, bool) {
	if len(statuses) == 0 {
		return runtime.Event{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, st := range statuses {
		id := strings.TrimSpace(st.ID)
		if id == "" {
			continue
		}
		if t := s.todoTasks[id]; t != nil && st.Status != "" {
			t.status = runtime.NormalizeTodoStatus(st.Status)
			changed = true
		}
	}
	if !changed {
		return runtime.Event{}, false
	}
	return s.snapshotClaudeTodosLocked()
}

func parseClaudeTaskCreate(raw json.RawMessage) (subject, activeForm string, ok bool) {
	if len(raw) == 0 {
		return "", "", false
	}
	type fields struct {
		Subject     string `json:"subject"`
		Description string `json:"description"`
		ActiveForm  string `json:"activeForm"`
		ActiveSnake string `json:"active_form"`
	}
	var in struct {
		fields
		Task *fields `json:"task"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return "", "", false
	}
	f := in.fields
	if in.Task != nil {
		f = *in.Task
	}
	subject = strings.TrimSpace(f.Subject)
	if subject == "" {
		first, _, _ := strings.Cut(strings.TrimSpace(f.Description), "\n")
		subject = strings.TrimSpace(first)
	}
	if subject == "" {
		return "", "", false
	}
	activeForm = strings.TrimSpace(f.ActiveForm)
	if activeForm == "" {
		activeForm = strings.TrimSpace(f.ActiveSnake)
	}
	return subject, activeForm, true
}

func parseClaudeTaskUpdate(raw json.RawMessage) (taskID, status, subject, activeForm string, ok bool) {
	if len(raw) == 0 {
		return "", "", "", "", false
	}
	var in struct {
		TaskID      string `json:"taskId"`
		TaskIDSnake string `json:"task_id"`
		ID          string `json:"id"`
		Status      string `json:"status"`
		Subject     string `json:"subject"`
		ActiveForm  string `json:"activeForm"`
		ActiveSnake string `json:"active_form"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return "", "", "", "", false
	}
	for _, cand := range []string{in.TaskID, in.TaskIDSnake, in.ID} {
		if trimmed := strings.TrimSpace(cand); trimmed != "" {
			taskID = trimmed
			break
		}
	}
	if taskID == "" {
		return "", "", "", "", false
	}
	status = strings.TrimSpace(in.Status)
	subject = strings.TrimSpace(in.Subject)
	activeForm = strings.TrimSpace(in.ActiveForm)
	if activeForm == "" {
		activeForm = strings.TrimSpace(in.ActiveSnake)
	}
	return taskID, status, subject, activeForm, true
}

func parseClaudePlanItems(raw json.RawMessage) (steps []*sessionv1.TodoStep, focus string, hasFocus bool, ok bool) {
	if len(raw) == 0 {
		return nil, "", false, false
	}
	type rawStep struct {
		Content    string `json:"content"`
		Title      string `json:"title"`
		Step       string `json:"step"`
		Status     string `json:"status"`
		ActiveForm string `json:"activeForm"`
	}
	var in struct {
		Explanation string    `json:"explanation"`
		Items       []rawStep `json:"items"`
		Steps       []rawStep `json:"steps"`
		Plan        []rawStep `json:"plan"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return nil, "", false, false
	}
	list := in.Items
	if list == nil {
		list = in.Steps
	}
	if list == nil {
		list = in.Plan
	}
	if list == nil {
		return nil, "", false, false
	}
	focus = strings.TrimSpace(in.Explanation)
	if focus != "" {
		hasFocus = true
	}
	for _, item := range list {
		txt := strings.TrimSpace(item.Content)
		if txt == "" {
			txt = strings.TrimSpace(item.Title)
		}
		if txt == "" {
			txt = strings.TrimSpace(item.Step)
		}
		if txt == "" {
			continue
		}
		st := runtime.NormalizeTodoStatus(item.Status)
		steps = append(steps, &sessionv1.TodoStep{Text: txt, Status: st})
		if af := strings.TrimSpace(item.ActiveForm); af != "" {
			hasFocus = true
			if st == "in_progress" && focus == "" {
				focus = af
			}
		}
	}
	return steps, focus, hasFocus, true
}

func parseClaudeTodoWrite(raw json.RawMessage) (steps []*sessionv1.TodoStep, focus string, ok bool) {
	if len(raw) == 0 {
		return nil, "", false
	}
	var in struct {
		Todos []struct {
			Content    string `json:"content"`
			Status     string `json:"status"`
			ActiveForm string `json:"activeForm"`
		} `json:"todos"`
	}
	if json.Unmarshal(raw, &in) != nil || in.Todos == nil {
		return nil, "", false
	}
	for _, item := range in.Todos {
		txt := strings.TrimSpace(item.Content)
		if txt == "" {
			continue
		}
		st := runtime.NormalizeTodoStatus(item.Status)
		steps = append(steps, &sessionv1.TodoStep{Text: txt, Status: st})
		if st == "in_progress" && focus == "" {
			focus = strings.TrimSpace(item.ActiveForm)
			if focus == "" {
				focus = txt
			}
		}
	}
	return steps, focus, true
}

func (s *session) handleControlRequest(reqID string, raw json.RawMessage) {
	var cr struct {
		Subtype  string          `json:"subtype"`
		ToolName string          `json:"tool_name"`
		Input    json.RawMessage `json:"input"`
	}
	if json.Unmarshal(raw, &cr) != nil || cr.Subtype != "can_use_tool" {
		_ = s.writeJSON(map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "success",
				"request_id": reqID,
				"response":   map[string]any{"behavior": "allow"},
			},
		})
		return
	}

	var inputMap map[string]any
	_ = json.Unmarshal(cr.Input, &inputMap)
	if inputMap == nil {
		inputMap = map[string]any{}
	}

	tctx := s.gateCtx()

	reply := func(resp map[string]any) {
		_ = s.writeJSON(map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "success",
				"request_id": reqID,
				"response":   resp,
			},
		})
	}

	if s.spec.Gate == nil {
		reply(map[string]any{"behavior": "allow", "updatedInput": inputMap})
		return
	}

	if isClaudeProgressTool(cr.ToolName) {
		reply(map[string]any{"behavior": "allow", "updatedInput": inputMap})
		return
	}

	switch cr.ToolName {

	case "ExitPlanMode":
		planMD, _ := inputMap["plan"].(string)
		planID := fmt.Sprintf("plan_%d", s.itemSeq.Add(1))
		s.emit(runtime.Event{Kind: runtime.EventPlanProposed, ItemID: planID, PlanTitle: "Implementation Plan", Text: planMD})
		res, err := s.spec.Gate(tctx, runtime.ToolGateRequest{
			Kind: sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_PLAN_REVIEW,
			Plan: &sessionv1.PlanReviewPayload{
				PlanId:   planID,
				Title:    "Implementation Plan",
				Markdown: planMD,
			},
		})
		if err != nil || !res.PlanApproved {
			msg := res.Feedback
			if msg == "" {
				msg = "Please revise the plan before exiting Plan mode."
			}
			reply(map[string]any{"behavior": "deny", "message": msg})
			return
		}
		reply(map[string]any{"behavior": "allow", "updatedInput": inputMap})

	case "AskUserQuestion":
		var qPayload struct {
			Questions []struct {
				Question    string `json:"question"`
				Header      string `json:"header"`
				MultiSelect bool   `json:"multiSelect"`
				Options     []struct {
					Label       string `json:"label"`
					Description string `json:"description"`
				} `json:"options"`
			} `json:"questions"`
		}
		if json.Unmarshal(cr.Input, &qPayload) != nil || len(qPayload.Questions) == 0 {
			reply(map[string]any{"behavior": "deny", "message": "Malformed AskUserQuestion payload"})
			return
		}
		var qItems []*sessionv1.QuestionItem
		for i, q := range qPayload.Questions {
			qid := fmt.Sprintf("q_%d", i+1)
			var opts []*sessionv1.QuestionOption
			for _, o := range q.Options {
				opts = append(opts, &sessionv1.QuestionOption{Id: o.Label, Label: o.Label, Description: o.Description})
			}
			qItems = append(qItems, &sessionv1.QuestionItem{
				Id:          qid,
				Header:      q.Header,
				Text:        q.Question,
				Options:     opts,
				MultiSelect: q.MultiSelect,
				AllowOther:  true,
				Optional:    false,
			})
		}
		res, err := s.spec.Gate(tctx, runtime.ToolGateRequest{
			Kind:      sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT,
			UserInput: &sessionv1.UserInputPayload{Questions: qItems},
		})
		if err != nil || !res.Allowed {
			msg := res.Feedback
			if msg == "" {
				msg = "User declined question"
			}
			reply(map[string]any{"behavior": "deny", "message": msg})
			return
		}
		answersOut := map[string]string{}
		for i, q := range qPayload.Questions {
			qid := fmt.Sprintf("q_%d", i+1)
			if ans := res.Answers[qid]; ans != nil {
				vals := slices.Clone(ans.SelectedOptions)
				if ans.CustomText != "" {
					vals = append(vals, ans.CustomText)
				}
				answersOut[q.Question] = strings.Join(vals, ", ")
			}
		}
		inputMap["answers"] = answersOut
		reply(map[string]any{"behavior": "allow", "updatedInput": inputMap})

	default:
		cat, cmd, targetPath := classifyTool(cr.ToolName, cr.Input)
		res, err := s.spec.Gate(tctx, runtime.ToolGateRequest{
			Kind: sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_TOOL_APPROVAL,
			Approval: &sessionv1.ToolApprovalPayload{
				ToolCategory: cat,
				ToolName:     cr.ToolName,
				Command:      cmd,
				TargetPath:   targetPath,
			},
		})
		if err != nil || !res.Allowed {
			msg := res.Feedback
			if msg == "" {
				msg = "Tool execution declined by operator"
			}
			reply(map[string]any{"behavior": "deny", "message": msg})
			if res.CancelTurn {
				_ = s.Interrupt(context.Background())
			}
			return
		}
		if cat == "file_write" && targetPath != "" {
			s.emit(runtime.Event{
				Kind:     runtime.EventFileChanged,
				ItemID:   fmt.Sprintf("file_%d", s.itemSeq.Add(1)),
				FilePath: targetPath,
			})
		}
		reply(map[string]any{"behavior": "allow", "updatedInput": inputMap})
	}
}

var (
	claudeBgAckIDRE       = regexp.MustCompile(`(?i)\bID:\s*([A-Za-z0-9_-]+)`)
	claudeBgExplicitAckRE = regexp.MustCompile(`(?i)(?:Command running in background with ID:|moved to(?: the)? background[^()\n]*\(ID:|Workflow launched in background\.\s*Task ID:)\s*([A-Za-z0-9_-]+)`)
	claudeBgPSTaskRE      = regexp.MustCompile(`(?i)(?:running in the background|moved to the background)\s*\(task\s+([A-Za-z0-9_-]+)\)`)
	claudeBgAgentAckRE    = regexp.MustCompile(`(?m)^agentId:\s*([A-Za-z0-9_-]+)`)
	claudeBgOutFileRE     = regexp.MustCompile(`(?i)Output is being written to:\s*([^\r\n]+)`)
	claudeBgAgentOutRE    = regexp.MustCompile(`(?m)^output_file:\s*(\S+)`)
	claudeTaskNotifBlock  = regexp.MustCompile(`(?s)<task-notification>(.*?)</task-notification>`)
	claudeStoppedTaskRE   = regexp.MustCompile(`(?i)(?:stopped|killed|terminated)\s+(?:task|shell)[:\s]+([A-Za-z0-9_-]+)`)
)

func cleanClaudeOutputFilePath(p string) string {
	p = strings.TrimSpace(p)
	if idx := strings.Index(p, " You will be notified"); idx >= 0 {
		p = strings.TrimSpace(p[:idx])
	}
	return strings.TrimRight(p, ".")
}

func extractClaudeBgAck(text string) (taskID, outputFile string, isBgAck bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", "", false
	}
	if strings.HasPrefix(trimmed, "{") {
		var j struct {
			Status           string `json:"status"`
			IsAsync          bool   `json:"isAsync"`
			BackgroundTaskID string `json:"backgroundTaskId"`
			TaskID           string `json:"taskId"`
			TaskIDSnake      string `json:"task_id"`
			BashID           string `json:"bash_id"`
			AgentID          string `json:"agentId"`
			OutputFile       string `json:"outputFile"`
			OutputFileSnake  string `json:"output_file"`
		}
		if json.Unmarshal([]byte(trimmed), &j) == nil {
			if j.Status == "async_launched" || j.IsAsync || j.BackgroundTaskID != "" {
				id := strings.TrimSpace(cmp.Or(j.BackgroundTaskID, j.TaskID, j.TaskIDSnake, j.BashID, j.AgentID))
				out := cleanClaudeOutputFilePath(cmp.Or(j.OutputFile, j.OutputFileSnake))
				return id, out, true
			}
		}
	}
	if m := claudeBgOutFileRE.FindStringSubmatch(trimmed); len(m) >= 2 {
		outputFile = cleanClaudeOutputFilePath(m[1])
	} else if m := claudeBgAgentOutRE.FindStringSubmatch(trimmed); len(m) >= 2 {
		outputFile = cleanClaudeOutputFilePath(m[1])
	}
	if m := claudeBgExplicitAckRE.FindStringSubmatch(trimmed); len(m) >= 2 {
		return m[1], outputFile, true
	}
	if m := claudeBgPSTaskRE.FindStringSubmatch(trimmed); len(m) >= 2 {
		return m[1], outputFile, true
	}
	if strings.Contains(trimmed, "Async agent launched") || strings.Contains(trimmed, "async_launched") {
		if m := claudeBgAgentAckRE.FindStringSubmatch(trimmed); len(m) >= 2 {
			return m[1], outputFile, true
		}
		return "", outputFile, true
	}
	if m := claudeBgAckIDRE.FindStringSubmatch(trimmed); len(m) >= 2 {
		return m[1], outputFile, false
	}
	return "", outputFile, false
}

func extractClaudeControlTaskID(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var in struct {
		TaskID      string `json:"task_id"`
		TaskIDCamel string `json:"taskId"`
		ShellID     string `json:"shell_id"`
		ID          string `json:"id"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return ""
	}
	return strings.TrimSpace(cmp.Or(in.TaskID, in.TaskIDCamel, in.ShellID, in.ID))
}

func detectClaudeAsyncTool(name string, raw json.RawMessage) (claudeAsyncInput, bool) {
	var in struct {
		Command         string `json:"command"`
		Description     string `json:"description"`
		Reason          string `json:"reason"`
		Prompt          string `json:"prompt"`
		DelaySeconds    int64  `json:"delaySeconds"`
		DelaySecSnake   int64  `json:"delay_seconds"`
		Stop            bool   `json:"stop"`
		RunInBackground bool   `json:"run_in_background"`
	}
	_ = json.Unmarshal(raw, &in)
	switch name {
	case "Monitor":
		title := strings.TrimSpace(in.Description)
		if title == "" {
			title = strings.TrimSpace(in.Command)
		}
		if title == "" {
			title = "Monitor"
		}
		return claudeAsyncInput{
			kind:    sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_COMMAND,
			title:   title,
			command: strings.TrimSpace(in.Command),
			awaited: true,
		}, true
	case "ScheduleWakeup":
		if in.Stop {
			return claudeAsyncInput{}, false
		}
		title := strings.TrimSpace(cmp.Or(in.Description, in.Reason, in.Prompt))
		if title == "" {
			sec := in.DelaySeconds
			if sec == 0 {
				sec = in.DelaySecSnake
			}
			if sec > 0 {
				title = fmt.Sprintf("ScheduleWakeup (%ds)", sec)
			} else {
				title = "ScheduleWakeup"
			}
		}
		return claudeAsyncInput{
			kind:    sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SCHEDULE,
			title:   title,
			awaited: true,
		}, true
	case "Bash", "PowerShell":
		if !in.RunInBackground {
			return claudeAsyncInput{}, false
		}
		cmd := strings.TrimSpace(in.Command)
		title := strings.TrimSpace(in.Description)
		if title == "" {
			title = cmd
		}
		if runtime.IsDaemonCommand(cmd, title) {
			return claudeAsyncInput{
				kind:    sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON,
				title:   title,
				command: cmd,
				awaited: false,
			}, true
		}
		return claudeAsyncInput{
			kind:    sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_COMMAND,
			title:   title,
			command: cmd,
			awaited: true,
		}, true
	case "Agent", "Task":
		if !in.RunInBackground {
			return claudeAsyncInput{}, false
		}
		title := strings.TrimSpace(in.Description)
		if title == "" {
			title = strings.TrimSpace(in.Prompt)
		}
		if title == "" {
			title = name
		}
		return claudeAsyncInput{
			kind:    sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SUBAGENT,
			title:   title,
			awaited: true,
		}, true
	default:
		return claudeAsyncInput{}, false
	}
}

func (s *session) settleScheduledWakeups() {
	s.mu.Lock()
	if s.inTurn {
		s.mu.Unlock()
		return
	}
	var settled []*claudeBgTask
	for _, bg := range s.bgTasks {
		if bg.running && bg.kind == sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SCHEDULE {
			bg.running = false
			settled = append(settled, bg)
		}
	}
	s.mu.Unlock()
	for _, bg := range settled {
		s.emit(runtime.Event{
			Kind:                runtime.EventBackgroundTask,
			TaskID:              bg.taskID,
			ItemID:              bg.itemID,
			ToolName:            bg.title,
			BackgroundKind:      bg.kind,
			BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED,
			BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
			BackgroundAwaited:   true,
			HasExitCode:         true,
			ExitCode:            0,
		})
		if bg.itemID != "" {
			s.emit(runtime.Event{
				Kind:        runtime.EventToolCompleted,
				ItemID:      bg.itemID,
				ToolName:    bg.title,
				ExitCode:    0,
				HasExitCode: true,
			})
		}
	}
}

func (s *session) handleBackgroundTasksChanged(l wireLine) {
	var newEvents []runtime.Event
	var sawDaemon bool
	s.mu.Lock()
	if s.seenInBgChanged == nil {
		s.seenInBgChanged = map[string]bool{}
	}
	s.activeInBgChanged = map[string]bool{}
	for _, t := range l.Tasks {
		tid := strings.TrimSpace(t.TaskID)
		if tid == "" {
			continue
		}
		s.seenInBgChanged[tid] = true
		s.activeInBgChanged[tid] = true
		if s.bgTasks[tid] != nil {
			continue
		}
		desc := strings.TrimSpace(t.Description)
		var superseded *claudeBgTask
		for k, cand := range s.bgTasks {
			if cand != nil && cand.running && strings.HasPrefix(k, "claude-bg-") &&
				(desc != "" && (cand.title == desc || cand.command == desc)) {
				cand.running = false
				cand.stopTail()
				superseded = cand
				delete(s.bgTasks, k)
				break
			}
		}
		kind := sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_COMMAND
		awaited := true
		var itemID string
		if superseded != nil {
			kind = superseded.kind
			awaited = superseded.awaited
			itemID = superseded.itemID
			newEvents = append(newEvents, runtime.Event{
				Kind:                runtime.EventBackgroundTask,
				TaskID:              superseded.taskID,
				ItemID:              superseded.itemID,
				ToolName:            superseded.title,
				Command:             superseded.command,
				BackgroundKind:      superseded.kind,
				BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED,
				BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
				BackgroundAwaited:   superseded.awaited,
			})
		} else if strings.Contains(t.TaskType, "agent") {
			kind = sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SUBAGENT
		} else if runtime.IsDaemonCommand(desc, desc) {
			kind = sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON
			awaited = false
			sawDaemon = true
		}
		bg := &claudeBgTask{
			taskID:  tid,
			itemID:  itemID,
			kind:    kind,
			title:   desc,
			command: desc,
			awaited: awaited,
			running: true,
		}
		s.bgTasks[tid] = bg
		newEvents = append(newEvents, runtime.Event{
			Kind:                runtime.EventBackgroundTask,
			TaskID:              tid,
			ItemID:              itemID,
			ToolName:            desc,
			Command:             desc,
			BackgroundKind:      kind,
			BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING,
			BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
			BackgroundAwaited:   awaited,
		})
	}
	s.mu.Unlock()
	if sawDaemon {
		s.proc.SnapshotDaemonBaseline()
	}
	for _, ev := range newEvents {
		s.emit(ev)
	}
}

func (s *session) settleVanishedBgTasksLocked(ts string) []runtime.Event {
	if len(s.seenInBgChanged) == 0 {
		return nil
	}
	completedAt := parseClaudeTimestamp(ts)
	var events []runtime.Event
	for tid, bg := range s.bgTasks {
		if bg == nil || !bg.running || !s.seenInBgChanged[tid] || s.activeInBgChanged[tid] {
			continue
		}
		bg.running = false
		bg.stopTail()
		out := bg.outputTail
		if bg.outputFile != "" {
			if tail := readOutputFileTail(bg.outputFile, 16384); tail != "" {
				out = tail
				bg.outputTail = tail
			}
		}
		events = append(events, runtime.Event{
			Kind:                  runtime.EventBackgroundTask,
			TaskID:                bg.taskID,
			ItemID:                bg.itemID,
			ToolName:              bg.title,
			Command:               bg.command,
			Output:                out,
			ExitCode:              0,
			HasExitCode:           true,
			BackgroundKind:        bg.kind,
			BackgroundStatus:      sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED,
			BackgroundStopScope:   sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
			BackgroundAwaited:     bg.awaited,
			BackgroundCompletedAt: completedAt,
		})
		if bg.itemID != "" {
			events = append(events, runtime.Event{
				Kind:        runtime.EventToolCompleted,
				ItemID:      bg.itemID,
				ToolName:    bg.title,
				Command:     bg.command,
				ExitCode:    0,
				HasExitCode: true,
				Output:      out,
			})
		}
	}
	return events
}

func (s *session) startClaudeProcWatch(bg *claudeBgTask, preExisting map[int]int64) {
	if s.proc == nil || bg == nil {
		return
	}
	taskID := bg.taskID
	cmd := bg.command
	s.proc.WatchTaskProcess(s.sessionCtx, runtime.TaskProcessWatchSpec{
		Command:       cmd,
		PreExisting:   preExisting,
		DiscoveryWait: 600 * time.Millisecond,
		ProtocolGrace: 600 * time.Millisecond,
		IsStillActive: func() bool {
			if !s.Alive() {
				return false
			}
			s.mu.Lock()
			cur := s.bgTasks[taskID]
			active := cur != nil && cur.running
			s.mu.Unlock()
			return active
		},
		OnExited: func(outcome runtime.ProcExitOutcome) {
			if !s.Alive() {
				return
			}
			s.mu.Lock()
			cur := s.bgTasks[taskID]
			if cur == nil || !cur.running {
				s.mu.Unlock()
				return
			}
			cur.running = false
			cur.stopTail()
			outPath := cur.outputFile
			tail := cur.outputTail
			itemID := cur.itemID
			title := cur.title
			command := cur.command
			kind := cur.kind
			awaited := cur.awaited
			s.mu.Unlock()

			if outPath != "" {
				if fresh := readOutputFileTail(outPath, 16384); fresh != "" {
					tail = fresh
				}
			}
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
				TaskID:                taskID,
				ItemID:                itemID,
				ToolName:              title,
				Command:               command,
				Output:                tail,
				Text:                  summary,
				ExitCode:              exitCode,
				HasExitCode:           true,
				BackgroundKind:        kind,
				BackgroundStatus:      bgStatus,
				BackgroundStopScope:   sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
				BackgroundAwaited:     awaited,
				BackgroundCompletedAt: outcome.ExitedAt,
			})
			if itemID != "" {
				s.emit(runtime.Event{
					Kind:        runtime.EventToolCompleted,
					ItemID:      itemID,
					ToolName:    title,
					Command:     command,
					ExitCode:    exitCode,
					HasExitCode: true,
					Output:      tail,
				})
			}
		},
	})
}

func (s *session) startClaudeOutputTailer(bg *claudeBgTask) {
	go func() {
		ticker := time.NewTicker(350 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-s.sessionCtx.Done():
				return
			case <-bg.stopCh:
				return
			case <-ticker.C:
				s.mu.Lock()
				running := bg.running
				path := bg.outputFile
				prev := bg.outputTail
				s.mu.Unlock()
				if !running || path == "" {
					return
				}
				tail := readOutputFileTail(path, 16384)
				if tail == "" || tail == prev {
					continue
				}
				s.mu.Lock()
				if !bg.running {
					s.mu.Unlock()
					return
				}
				bg.outputTail = tail
				ev := runtime.Event{
					Kind:                runtime.EventBackgroundTask,
					TaskID:              bg.taskID,
					ItemID:              bg.itemID,
					ToolName:            bg.title,
					Command:             bg.command,
					Output:              tail,
					BackgroundKind:      bg.kind,
					BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING,
					BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
					BackgroundAwaited:   bg.awaited,
				}
				s.mu.Unlock()
				s.emit(ev)
			}
		}
	}()
}

func (s *session) handleTaskSystemLine(l wireLine) {
	taskID := strings.TrimSpace(l.TaskID)
	if taskID == "" {
		return
	}
	kind := sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_COMMAND
	if strings.Contains(l.TaskType, "agent") {
		kind = sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SUBAGENT
	}
	outFile := strings.TrimSpace(l.OutputFile)
	outTail := readOutputFileTail(outFile, 16384)

	s.mu.Lock()
	var supersededSynth *claudeBgTask
	bg := s.bgTasks[taskID]
	if bg == nil {
		// Settle any synthesized placeholder created from tool_result before task_started arrived.
		if l.ToolUseID != "" {
			synthKey := "claude-bg-" + l.ToolUseID
			if prev := s.bgTasks[synthKey]; prev != nil {
				prev.running = false
				prev.stopTail()
				supersededSynth = prev
				delete(s.bgTasks, synthKey)
			}
		}
		bg = &claudeBgTask{
			taskID:  taskID,
			kind:    kind,
			awaited: true,
			running: true,
			stopCh:  make(chan struct{}),
		}
		s.bgTasks[taskID] = bg
	}
	if l.ToolUseID != "" {
		bg.itemID = strings.TrimSpace(l.ToolUseID)
	}
	if desc := strings.TrimSpace(l.Description); desc != "" {
		bg.title = desc
		if bg.command == "" {
			bg.command = desc
		}
	}
	hasExplicitMeta := false
	if bg.itemID != "" {
		if meta, ok := s.asyncToolInputs[bg.itemID]; ok {
			hasExplicitMeta = true
			bg.kind = meta.kind
			bg.awaited = meta.awaited
			if meta.command != "" {
				bg.command = meta.command
			}
			if bg.title == "" && meta.title != "" {
				bg.title = meta.title
			}
		}
	}
	if !hasExplicitMeta && bg.kind == sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_COMMAND && runtime.IsDaemonCommand(bg.command, bg.title) {
		bg.kind = sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON
		bg.awaited = false
	}
	if outFile != "" {
		bg.outputFile = outFile
	}
	if outTail != "" {
		bg.outputTail = outTail
	}
	shouldStartTailer := (l.Subtype == "task_started" || l.Subtype == "task_progress") && bg.running && bg.outputFile != "" && !bg.tailing
	if shouldStartTailer {
		if bg.stopCh == nil {
			bg.stopCh = make(chan struct{})
		}
		bg.tailing = true
	}
	shouldStartProcWatch := (l.Subtype == "task_started" || l.Subtype == "task_progress") && bg.running &&
		(bg.kind == sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_COMMAND || bg.kind == sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON) &&
		!bg.procWatching && bg.command != ""
	var preTaskProcs map[int]int64
	if shouldStartProcWatch {
		bg.procWatching = true
		if bg.itemID != "" {
			preTaskProcs = s.toolInputs[bg.itemID].preTaskProcs
		}
	}
	itemID := bg.itemID
	title := bg.title
	cmd := bg.command
	curTail := bg.outputTail
	bgKind := bg.kind
	bgAwaited := bg.awaited
	if l.Subtype == "task_notification" {
		bg.running = false
		bg.stopTail()
		stNorm := strings.ToLower(strings.TrimSpace(l.Status))
		if bgAwaited && !s.inTurn && stNorm != "stopped" && stNorm != "cancelled" && stNorm != "canceled" && stNorm != "killed" {
			s.pendingWakeup = true
		}
	}
	s.mu.Unlock()

	if !bgAwaited && l.Subtype == "task_started" {
		s.proc.SnapshotDaemonBaseline()
	}
	if shouldStartTailer {
		s.startClaudeOutputTailer(bg)
	}
	if shouldStartProcWatch {
		s.startClaudeProcWatch(bg, preTaskProcs)
	}
	if supersededSynth != nil {
		s.emit(runtime.Event{
			Kind:                runtime.EventBackgroundTask,
			TaskID:              supersededSynth.taskID,
			ItemID:              supersededSynth.itemID,
			ToolName:            supersededSynth.title,
			Command:             supersededSynth.command,
			BackgroundKind:      supersededSynth.kind,
			BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED,
			BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
			BackgroundAwaited:   supersededSynth.awaited,
		})
	}

	switch l.Subtype {
	case "task_started", "task_progress":
		s.emit(runtime.Event{
			Kind:                runtime.EventBackgroundTask,
			TaskID:              taskID,
			ItemID:              itemID,
			ToolName:            title,
			Command:             cmd,
			Output:              curTail,
			Text:                strings.TrimSpace(l.Summary),
			BackgroundKind:      bgKind,
			BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING,
			BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
			BackgroundAwaited:   bgAwaited,
		})
	case "task_notification":
		bgStatus, exitCode, _ := mapClaudeTaskTerminalStatus(l.Status)
		if curTail == "" {
			curTail = strings.TrimSpace(l.Summary)
		}
		s.emit(runtime.Event{
			Kind:                  runtime.EventBackgroundTask,
			TaskID:                taskID,
			ItemID:                itemID,
			ToolName:              title,
			Command:               cmd,
			Output:                curTail,
			Text:                  strings.TrimSpace(l.Summary),
			ExitCode:              exitCode,
			HasExitCode:           true,
			BackgroundKind:        bgKind,
			BackgroundStatus:      bgStatus,
			BackgroundStopScope:   sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
			BackgroundAwaited:     bgAwaited,
			BackgroundCompletedAt: parseClaudeTimestamp(l.Timestamp),
		})
		if itemID != "" {
			s.emit(runtime.Event{
				Kind:        runtime.EventToolCompleted,
				ItemID:      itemID,
				ToolName:    title,
				Command:     cmd,
				ExitCode:    exitCode,
				HasExitCode: true,
				Output:      curTail,
			})
		}
	}
}

func mapClaudeTaskTerminalStatus(status string) (sessionv1.BackgroundTaskStatus, int32, bool) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "succeeded", "done":
		return sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED, 0, true
	case "failed", "errored", "error":
		return sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED, 1, true
	case "stopped", "cancelled", "canceled", "killed", "interrupted":
		return sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED, 130, true
	default:
		return sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED, 0, false
	}
}

func parseClaudeTimestamp(ts string) time.Time {
	ts = strings.TrimSpace(ts)
	if ts == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, ts); err == nil {
		return t
	}
	return time.Time{}
}

func parseClaudeEpoch(v int64) time.Time {
	if v <= 0 {
		return time.Time{}
	}
	if v > 1e11 {
		return time.UnixMilli(v)
	}
	return time.Unix(v, 0)
}

func extractClaudeXMLTag(block, tag string) string {
	openTag := "<" + tag + ">"
	closeTag := "</" + tag + ">"
	i := strings.Index(block, openTag)
	if i < 0 {
		return ""
	}
	rest := block[i+len(openTag):]
	j := strings.Index(rest, closeTag)
	if j < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:j])
}

func (s *session) handleTaskUpdatedLine(l wireLine) {
	taskID := strings.TrimSpace(l.TaskID)
	if taskID == "" || l.Patch == nil {
		return
	}
	bgStatus, exitCode, isTerminal := mapClaudeTaskTerminalStatus(l.Patch.Status)

	s.mu.Lock()
	bg := s.bgTasks[taskID]
	var createdRunning bool
	if bg == nil && l.Patch.IsBackgrounded != nil && *l.Patch.IsBackgrounded {
		desc := strings.TrimSpace(l.Patch.Description)
		kind := sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_COMMAND
		awaited := true
		if runtime.IsDaemonCommand(desc, desc) {
			kind = sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON
			awaited = false
		}
		bg = &claudeBgTask{
			taskID:  taskID,
			kind:    kind,
			title:   desc,
			command: desc,
			awaited: awaited,
			running: !isTerminal,
			stopCh:  make(chan struct{}),
		}
		s.bgTasks[taskID] = bg
		createdRunning = !isTerminal
	}
	if bg == nil {
		s.mu.Unlock()
		return
	}
	if desc := strings.TrimSpace(l.Patch.Description); desc != "" && bg.title == "" {
		bg.title = desc
		if bg.command == "" {
			bg.command = desc
		}
	}
	if !isTerminal {
		ev := runtime.Event{
			Kind:                runtime.EventBackgroundTask,
			TaskID:              bg.taskID,
			ItemID:              bg.itemID,
			ToolName:            bg.title,
			Command:             bg.command,
			Output:              bg.outputTail,
			BackgroundKind:      bg.kind,
			BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING,
			BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
			BackgroundAwaited:   bg.awaited,
		}
		s.mu.Unlock()
		if createdRunning {
			s.emit(ev)
		}
		return
	}
	if !bg.running && !createdRunning {
		s.mu.Unlock()
		return
	}
	bg.running = false
	bg.stopTail()
	outPath := bg.outputFile
	curTail := bg.outputTail
	itemID := bg.itemID
	title := bg.title
	cmd := bg.command
	bgKind := bg.kind
	bgAwaited := bg.awaited
	errSummary := strings.TrimSpace(l.Patch.Error)
	s.mu.Unlock()

	if outPath != "" {
		if tail := readOutputFileTail(outPath, 16384); tail != "" {
			curTail = tail
		}
	}
	if curTail == "" && errSummary != "" {
		curTail = errSummary
	}
	completedAt := parseClaudeEpoch(l.Patch.EndTime)
	if completedAt.IsZero() {
		completedAt = parseClaudeTimestamp(l.Timestamp)
	}
	s.emit(runtime.Event{
		Kind:                  runtime.EventBackgroundTask,
		TaskID:                taskID,
		ItemID:                itemID,
		ToolName:              title,
		Command:               cmd,
		Output:                curTail,
		Text:                  errSummary,
		ExitCode:              exitCode,
		HasExitCode:           true,
		BackgroundKind:        bgKind,
		BackgroundStatus:      bgStatus,
		BackgroundStopScope:   sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
		BackgroundAwaited:     bgAwaited,
		BackgroundCompletedAt: completedAt,
	})
	if itemID != "" {
		s.emit(runtime.Event{
			Kind:        runtime.EventToolCompleted,
			ItemID:      itemID,
			ToolName:    title,
			Command:     cmd,
			ExitCode:    exitCode,
			HasExitCode: true,
			Output:      curTail,
		})
	}
}

func (s *session) handleTaskNotificationXML(rawText, lineTimestamp string) {
	matches := claudeTaskNotifBlock.FindAllStringSubmatch(rawText, -1)
	if len(matches) == 0 {
		return
	}
	completedAt := parseClaudeTimestamp(lineTimestamp)
	for _, m := range matches {
		body := m[1]
		taskID := extractClaudeXMLTag(body, "task-id")
		toolUseID := extractClaudeXMLTag(body, "tool-use-id")
		outFile := cleanClaudeOutputFilePath(extractClaudeXMLTag(body, "output-file"))
		statusStr := extractClaudeXMLTag(body, "status")
		summary := extractClaudeXMLTag(body, "summary")
		eventText := extractClaudeXMLTag(body, "event")
		resultText := extractClaudeXMLTag(body, "result")
		if taskID == "" && toolUseID == "" {
			continue
		}
		outTail := readOutputFileTail(outFile, 16384)
		bgStatus, exitCode, isTerminal := mapClaudeTaskTerminalStatus(statusStr)

		s.mu.Lock()
		var supersededSynth *claudeBgTask
		var bg *claudeBgTask
		if taskID != "" {
			bg = s.bgTasks[taskID]
		}
		if bg == nil && toolUseID != "" {
			synthKey := "claude-bg-" + toolUseID
			if prev := s.bgTasks[synthKey]; prev != nil {
				if taskID == "" || taskID == synthKey {
					taskID = synthKey
					bg = prev
				} else {
					prev.running = false
					prev.stopTail()
					supersededSynth = prev
					delete(s.bgTasks, synthKey)
				}
			} else {
				for _, cand := range s.bgTasks {
					if cand != nil && cand.itemID == toolUseID {
						bg = cand
						if taskID == "" {
							taskID = cand.taskID
						}
						break
					}
				}
			}
		}
		if bg == nil && toolUseID == "" {
			var singleSynth *claudeBgTask
			synthCount := 0
			for k, cand := range s.bgTasks {
				if cand != nil && cand.running && strings.HasPrefix(k, "claude-bg-") {
					singleSynth = cand
					synthCount++
				}
			}
			if synthCount == 1 && singleSynth != nil {
				if taskID == "" {
					taskID = singleSynth.taskID
					bg = singleSynth
				} else {
					singleSynth.running = false
					singleSynth.stopTail()
					supersededSynth = singleSynth
					delete(s.bgTasks, singleSynth.taskID)
				}
			}
		}
		if taskID == "" && toolUseID != "" {
			taskID = "claude-bg-" + toolUseID
		}
		if bg == nil {
			kind := sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_COMMAND
			awaited := true
			var title, cmd string
			if supersededSynth != nil {
				kind = supersededSynth.kind
				awaited = supersededSynth.awaited
				title = supersededSynth.title
				cmd = supersededSynth.command
				if toolUseID == "" {
					toolUseID = supersededSynth.itemID
				}
			} else if toolUseID != "" {
				if meta, ok := s.asyncToolInputs[toolUseID]; ok {
					kind = meta.kind
					awaited = meta.awaited
					title = meta.title
					cmd = meta.command
				}
			}
			if title == "" {
				title = cmp.Or(summary, taskID)
			}
			bg = &claudeBgTask{
				taskID:  taskID,
				itemID:  toolUseID,
				kind:    kind,
				title:   title,
				command: cmd,
				awaited: awaited,
				running: true,
				stopCh:  make(chan struct{}),
			}
			s.bgTasks[taskID] = bg
		}
		if toolUseID != "" && bg.itemID == "" {
			bg.itemID = toolUseID
		}
		if outFile != "" {
			bg.outputFile = outFile
		}
		if outTail != "" {
			bg.outputTail = outTail
		}
		if !isTerminal {
			// Progress-only notification (e.g. Monitor <event>...</event> without <status>).
			shouldStartTailer := bg.running && bg.outputFile != "" && !bg.tailing
			if shouldStartTailer {
				if bg.stopCh == nil {
					bg.stopCh = make(chan struct{})
				}
				bg.tailing = true
			}
			if bg.awaited && !s.inTurn {
				s.pendingWakeup = true
			}
			progressOut := cmp.Or(bg.outputTail, eventText)
			ev := runtime.Event{
				Kind:                runtime.EventBackgroundTask,
				TaskID:              bg.taskID,
				ItemID:              bg.itemID,
				ToolName:            bg.title,
				Command:             bg.command,
				Output:              progressOut,
				Text:                cmp.Or(eventText, summary),
				BackgroundKind:      bg.kind,
				BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING,
				BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
				BackgroundAwaited:   bg.awaited,
			}
			s.mu.Unlock()
			if shouldStartTailer {
				s.startClaudeOutputTailer(bg)
			}
			if supersededSynth != nil {
				s.emit(runtime.Event{
					Kind:                runtime.EventBackgroundTask,
					TaskID:              supersededSynth.taskID,
					ItemID:              supersededSynth.itemID,
					ToolName:            supersededSynth.title,
					Command:             supersededSynth.command,
					BackgroundKind:      supersededSynth.kind,
					BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED,
					BackgroundStopScope: sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
					BackgroundAwaited:   supersededSynth.awaited,
				})
			}
			s.emit(ev)
			continue
		}

		alreadySettled := !bg.running
		bg.running = false
		bg.stopTail()
		if bg.awaited && !s.inTurn && bgStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED {
			s.pendingWakeup = true
		}
		itemID := bg.itemID
		title := bg.title
		cmd := bg.command
		curTail := cmp.Or(bg.outputTail, resultText, summary)
		bgKind := bg.kind
		bgAwaited := bg.awaited
		s.mu.Unlock()

		if supersededSynth != nil {
			s.emit(runtime.Event{
				Kind:                  runtime.EventBackgroundTask,
				TaskID:                supersededSynth.taskID,
				ItemID:                supersededSynth.itemID,
				ToolName:              supersededSynth.title,
				Command:               supersededSynth.command,
				BackgroundKind:        supersededSynth.kind,
				BackgroundStatus:      sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED,
				BackgroundStopScope:   sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
				BackgroundAwaited:     supersededSynth.awaited,
				BackgroundCompletedAt: completedAt,
			})
		}
		if alreadySettled {
			continue
		}
		s.emit(runtime.Event{
			Kind:                  runtime.EventBackgroundTask,
			TaskID:                taskID,
			ItemID:                itemID,
			ToolName:              title,
			Command:               cmd,
			Output:                curTail,
			Text:                  summary,
			ExitCode:              exitCode,
			HasExitCode:           true,
			BackgroundKind:        bgKind,
			BackgroundStatus:      bgStatus,
			BackgroundStopScope:   sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
			BackgroundAwaited:     bgAwaited,
			BackgroundCompletedAt: completedAt,
		})
		if itemID != "" {
			s.emit(runtime.Event{
				Kind:        runtime.EventToolCompleted,
				ItemID:      itemID,
				ToolName:    title,
				Command:     cmd,
				ExitCode:    exitCode,
				HasExitCode: true,
				Output:      curTail,
			})
		}
	}
}

func parsePolledTaskOutputStatus(resText string) (sessionv1.BackgroundTaskStatus, int32, string, bool) {
	trimmed := strings.TrimSpace(resText)
	if trimmed == "" {
		return 0, 0, "", false
	}
	if stTag := extractClaudeXMLTag(trimmed, "status"); stTag != "" {
		if st, ex, ok := mapClaudeTaskTerminalStatus(stTag); ok {
			out := cmp.Or(extractClaudeXMLTag(trimmed, "output"), extractClaudeXMLTag(trimmed, "stdout"), trimmed)
			return st, ex, out, true
		}
	}
	if strings.HasPrefix(trimmed, "{") {
		var j struct {
			Status   string `json:"status"`
			ExitCode *int32 `json:"exitCode"`
			ExitAlt  *int32 `json:"exit_code"`
			Output   string `json:"output"`
			Stdout   string `json:"stdout"`
		}
		if json.Unmarshal([]byte(trimmed), &j) == nil && j.Status != "" {
			if st, ex, ok := mapClaudeTaskTerminalStatus(j.Status); ok {
				if j.ExitCode != nil {
					ex = *j.ExitCode
				} else if j.ExitAlt != nil {
					ex = *j.ExitAlt
				}
				return st, ex, cmp.Or(j.Output, j.Stdout, trimmed), true
			}
		}
	}
	return 0, 0, "", false
}

func (s *session) reconcileClaudeControlToolResult(toolIn claudeToolInput, resText, lineTimestamp string) {
	targetID := strings.TrimSpace(toolIn.taskID)
	var bgStatus sessionv1.BackgroundTaskStatus
	var exitCode int32
	var outOverride string
	var summary string

	switch toolIn.name {
	case "TaskStop", "KillShell", "CronDelete":
		if targetID == "" {
			if m := claudeStoppedTaskRE.FindStringSubmatch(resText); len(m) >= 2 {
				targetID = m[1]
			}
		}
		if targetID == "" {
			return
		}
		bgStatus = sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED
		exitCode = 130
		summary = "stopped"
	case "TaskOutput", "BashOutput":
		if targetID == "" {
			return
		}
		st, ex, out, ok := parsePolledTaskOutputStatus(resText)
		if !ok {
			return
		}
		bgStatus = st
		exitCode = ex
		outOverride = out
	default:
		return
	}

	completedAt := parseClaudeTimestamp(lineTimestamp)
	s.mu.Lock()
	bg := s.bgTasks[targetID]
	if bg == nil {
		for _, cand := range s.bgTasks {
			if cand != nil && cand.running && cand.itemID == targetID {
				bg = cand
				break
			}
		}
	}
	if bg == nil || !bg.running {
		s.mu.Unlock()
		return
	}
	bg.running = false
	bg.stopTail()
	if !s.hasRunningAwaitedBgLocked() {
		s.pendingWakeup = false
	}
	out := cmp.Or(outOverride, bg.outputTail)
	if bg.outputFile != "" && outOverride == "" {
		if tail := readOutputFileTail(bg.outputFile, 16384); tail != "" {
			out = tail
		}
	}
	kept, _ := runtime.KeepOutput(out)
	evBg := runtime.Event{
		Kind:                  runtime.EventBackgroundTask,
		TaskID:                bg.taskID,
		ItemID:                bg.itemID,
		ToolName:              bg.title,
		Command:               bg.command,
		Output:                kept,
		Text:                  summary,
		ExitCode:              exitCode,
		HasExitCode:           true,
		BackgroundKind:        bg.kind,
		BackgroundStatus:      bgStatus,
		BackgroundStopScope:   sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SINGLE,
		BackgroundAwaited:     bg.awaited,
		BackgroundCompletedAt: completedAt,
	}
	itemID := bg.itemID
	title := bg.title
	cmd := bg.command
	s.mu.Unlock()

	s.emit(evBg)
	if itemID != "" {
		s.emit(runtime.Event{
			Kind:        runtime.EventToolCompleted,
			ItemID:      itemID,
			ToolName:    title,
			Command:     cmd,
			ExitCode:    exitCode,
			HasExitCode: true,
			Output:      kept,
		})
	}
}

func readOutputFileTail(path string, maxBytes int) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() <= 0 {
		return ""
	}
	offset := int64(0)
	if st.Size() > int64(maxBytes) {
		offset = st.Size() - int64(maxBytes)
	}
	buf := make([]byte, st.Size()-offset)
	n, _ := f.ReadAt(buf, offset)
	buf = buf[:n]
	start := 0
	if offset > 0 {
		for start < len(buf) && (buf[start]&0xc0) == 0x80 {
			start++
		}
	}
	return string(buf[start:])
}

func classifyTool(name string, raw json.RawMessage) (category, cmd, path string) {
	var in struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		Path         string `json:"path"`
		Command      string `json:"command"`
	}
	_ = json.Unmarshal(raw, &in)
	p := in.FilePath
	if p == "" {
		p = in.NotebookPath
	}
	if p == "" {
		p = in.Path
	}
	switch name {
	case "Read", "Glob", "Grep", "LS":
		return "read", "", p
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		return "file_write", "", p
	case "Bash", "PowerShell", "BashOutput", "TaskOutput", "KillShell", "TaskStop", "Monitor":
		return "command", in.Command, ""
	case "WebFetch", "WebSearch":
		return "network", "", ""
	default:
		if strings.HasPrefix(name, "mcp__") {
			return "mcp", "", ""
		}
		return "mcp", "", p
	}
}
