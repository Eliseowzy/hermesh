package machine

import (
	"cmp"
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	rt "github.com/hermeshai/hermesh/internal/runtime"
)

// TestAgentDefaults: a Codex session started without a model runs with the
// machine's defaults; one naming a model keeps it, with the default effort
// and speed; a session's process started again keeps what the session
// started with, whatever the defaults are by then. Every coding agent takes
// defaults (an unknown one none), and only Codex a speed.
func TestAgentDefaults(t *testing.T) {
	codex := newRecorder("codex")
	h := newHarnessWith(t, DefaultLimits(), map[string]rt.Driver{"codex": codex})
	ctx := context.Background()
	set := func(d *identityv1.AgentDefaults) error {
		_, err := h.n.execAdmin(ctx, &identityv1.AdminCommand{Command: &identityv1.AdminCommand_SetAgentDefaults{SetAgentDefaults: d}})
		return err
	}
	start := func(model string) string {
		t.Helper()
		res, err := h.e.StartSession(ctx, h.kp(), &sessionv1.StartSessionRequest{
			ProjectId:      "demo",
			ModelSelection: &sessionv1.ModelSelection{InstanceId: "codex", Model: model},
			InitialPrompt:  "say one",
		})
		if err != nil {
			t.Fatal(err)
		}
		h.wait(res.Session.SessionId, idle)
		return res.Session.SessionId
	}
	want := func(i int, model, effort string, speed identityv1.AgentSpeed) {
		t.Helper()
		if s := codex.spec(i); s.Model != model || s.Effort != effort || s.Speed != speed {
			t.Fatalf("start %d ran with %q/%q/%v, want %q/%q/%v", i, s.Model, s.Effort, s.Speed, model, effort, speed)
		}
	}

	start("")
	want(0, "", "", identityv1.AgentSpeed_AGENT_SPEED_UNSPECIFIED)

	std := identityv1.AgentSpeed_AGENT_SPEED_STANDARD
	if err := set(&identityv1.AgentDefaults{Agent: "codex", Model: "gpt-5.6-luna", Effort: "low", Speed: std}); err != nil {
		t.Fatal(err)
	}
	for _, a := range h.n.Status().Agents {
		if a.Name == "codex" && a.Defaults.GetModel() != "gpt-5.6-luna" {
			t.Fatalf("status: %v", a)
		}
	}
	id := start("")
	want(1, "gpt-5.6-luna", "low", std)
	start("gpt-6-astra")
	want(2, "gpt-6-astra", "low", std)

	if err := set(&identityv1.AgentDefaults{Agent: "codex"}); err != nil {
		t.Fatal(err)
	}
	h.stopProcess(id)
	h.send(id, "again")
	h.wait(id, idle)
	if codex.spec(-1).ResumeRef == "" {
		t.Fatal("not resumed")
	}
	want(-1, "gpt-5.6-luna", "low", std)

	if err := set(&identityv1.AgentDefaults{Agent: "antigravity", Model: "gemini-4-neon", Effort: "xhigh"}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []*identityv1.AgentDefaults{
		{Agent: "fake", Model: "m"},
		{Agent: "antigravity", Speed: identityv1.AgentSpeed_AGENT_SPEED_FAST},
		{Agent: "claude", Speed: identityv1.AgentSpeed_AGENT_SPEED_FAST},
		{Agent: "codex", Model: "two words"},
		{Agent: "codex", Effort: "High"},
		{Agent: "codex", Speed: 9},
	} {
		if set(d) == nil {
			t.Errorf("%v accepted", d)
		}
	}
}

// catalog is an agent that lists every model it takes, as Codex does.
type catalog struct{ recorder }

func (c *catalog) Discover(ctx context.Context) rt.Info {
	i := c.recorder.Discover(ctx)
	i.Models = []rt.Model{
		{ID: "gpt-big", Efforts: []string{"low", "high", "xhigh"}},
		{ID: "gpt-small", Efforts: []string{"low", "high"}},
	}
	i.AllModels = true
	i.ModelsState = rt.ModelsKnown
	i.ModelsAt = time.Now()
	return i
}

func TestModelAndEffort(t *testing.T) {
	codex := &catalog{recorder: *newRecorder("codex")}
	h := newHarnessWith(t, DefaultLimits(), map[string]rt.Driver{"codex": codex})
	ctx := context.Background()
	start := func(agent, model, effort string) (*sessionv1.Session, error) {
		var opts map[string]*sessionv1.OptionValue
		if effort != "" {
			opts = map[string]*sessionv1.OptionValue{
				"effort": {Kind: &sessionv1.OptionValue_StringValue{StringValue: effort}},
			}
		}
		res, err := h.e.StartSession(ctx, h.kp(), &sessionv1.StartSessionRequest{
			ProjectId:      "demo",
			ModelSelection: &sessionv1.ModelSelection{InstanceId: agent, Model: model, Options: opts},
			InitialPrompt:  "say one",
		})
		if err != nil {
			return nil, err
		}
		return res.Session, nil
	}
	for _, c := range []struct{ agent, model, effort, refusal string }{
		{"codex", "aurora", "", `codex on this machine has no model "aurora" (one of: gpt-big, gpt-small)`},
		{"codex", "gpt-small", "xhigh", `codex's model gpt-small has no reasoning effort "xhigh" (one of: low, high)`},
		{"codex", "", "max", `codex has no reasoning effort "max" (one of: low, high, xhigh)`},
		{"fake", "", "high", "fake on this machine takes no reasoning effort"},
	} {
		if _, err := start(c.agent, c.model, c.effort); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), c.refusal) {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	if all, _ := h.e.ListAllSessions(true); len(all) != 0 {
		t.Fatal("a session was made for a refused model or effort")
	}
	for _, c := range []struct{ agent, model, effort string }{{"codex", "gpt-small", "high"}, {"codex", "", "xhigh"}, {"fake", "aurora", ""}} {
		s, err := start(c.agent, c.model, c.effort)
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		h.wait(s.SessionId, idle)
	}
	for i, effort := range []string{"high", "xhigh"} {
		if s := codex.spec(i); s.Effort != effort {
			t.Fatalf("start %d ran with effort %q, want %q", i, s.Effort, effort)
		}
	}
	// The catalog's static thought_level is no choice of the owner's: an agent taking no effort starts without it.
	res, err := h.e.StartSession(ctx, h.kp(), &sessionv1.StartSessionRequest{
		ProjectId: "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "fake", Options: map[string]*sessionv1.OptionValue{
			"thought_level": {Kind: &sessionv1.OptionValue_StringValue{StringValue: "medium"}},
		}},
		InitialPrompt: "say one",
	})
	if err != nil {
		t.Fatalf("static thought_level: %v", err)
	}
	h.wait(res.Session.SessionId, idle)

	if _, err := h.n.execAdmin(ctx, &identityv1.AdminCommand{Command: &identityv1.AdminCommand_SetAgentDefaults{
		SetAgentDefaults: &identityv1.AgentDefaults{Agent: "codex", Model: "gpt-big", Effort: "xhigh"}}}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ model, effort string }{{"", "xhigh"}, {"gpt-small", ""}, {"gpt-big", "xhigh"}} {
		s, err := start("codex", c.model, "")
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		h.wait(s.SessionId, idle)
		if got := codex.spec(-1); got.Model != cmp.Or(c.model, "gpt-big") || got.Effort != c.effort {
			t.Fatalf("%+v ran with %q/%q", c, got.Model, got.Effort)
		}
	}
}

type byokQuotaDriver struct {
	recorder
}

func (d *byokQuotaDriver) StartSession(ctx context.Context, spec rt.StartSpec) (rt.Session, error) {
	if spec.Selection.GetModel() == "" {
		return nil, rt.Fail(sessionv1.FailureKind_FAILURE_KIND_START_FAILED, "429 default model quota exhausted")
	}
	return d.recorder.StartSession(ctx, spec)
}

func TestTestAgentHonorsDefaults(t *testing.T) {
	codex := &catalog{recorder: *newRecorder("codex")}
	minimax := &byokQuotaDriver{recorder: *newRecorder("minimax")}
	h := newHarnessWith(t, DefaultLimits(), map[string]rt.Driver{"codex": codex, "minimax": minimax})
	ctx := context.Background()
	set := func(d *identityv1.AgentDefaults) {
		t.Helper()
		if _, err := h.n.execAdmin(ctx, &identityv1.AdminCommand{Command: &identityv1.AdminCommand_SetAgentDefaults{SetAgentDefaults: d}}); err != nil {
			t.Fatal(err)
		}
	}

	// Unconfigured defaults leave Selection empty so the agent uses its live settings.
	if res, err := h.n.TestAgent(ctx, "codex"); err != nil || !res.Ok {
		t.Fatalf("TestAgent codex (unset): res=%+v err=%v", res, err)
	}
	if got := codex.spec(-1); got.Model != "" || got.Effort != "" || got.Speed != identityv1.AgentSpeed_AGENT_SPEED_UNSPECIFIED {
		t.Fatalf("unset defaults ran with %+v", got)
	}

	// Configured model, effort, and speed are passed to TestAgent.
	fast := identityv1.AgentSpeed_AGENT_SPEED_FAST
	set(&identityv1.AgentDefaults{Agent: "codex", Model: "gpt-big", Effort: "xhigh", Speed: fast})
	if res, err := h.n.TestAgent(ctx, "codex"); err != nil || !res.Ok {
		t.Fatalf("TestAgent codex (set): res=%+v err=%v", res, err)
	}
	if got := codex.spec(-1); got.Model != "gpt-big" || got.Effort != "xhigh" || got.Speed != fast {
		t.Fatalf("configured defaults ran with %+v", got)
	}

	// An effort unsupported by the chosen model is omitted rather than failing the test turn.
	set(&identityv1.AgentDefaults{Agent: "codex", Model: "gpt-small", Effort: "xhigh"})
	if res, err := h.n.TestAgent(ctx, "codex"); err != nil || !res.Ok {
		t.Fatalf("TestAgent codex (gpt-small): res=%+v err=%v", res, err)
	}
	if got := codex.spec(-1); got.Model != "gpt-small" || got.Effort != "" {
		t.Fatalf("gpt-small ran with %+v", got)
	}

	// Issue #139: when an agent's own default model is out of quota (429), choosing a
	// custom provider model in settings lets TestAgent run against that model.
	if res, err := h.n.TestAgent(ctx, "minimax"); err != nil || res.Ok || !strings.Contains(res.Reply, "429") {
		t.Fatalf("TestAgent minimax before defaults: res=%+v err=%v", res, err)
	}
	set(&identityv1.AgentDefaults{Agent: "minimax", Model: "custom_provider%3Agateway/mock-m3"})
	if res, err := h.n.TestAgent(ctx, "minimax"); err != nil || !res.Ok {
		t.Fatalf("TestAgent minimax with BYOK default model: res=%+v err=%v", res, err)
	}
	if got := minimax.spec(-1); got.Model != "custom_provider%3Agateway/mock-m3" {
		t.Fatalf("minimax ran with model %q", got.Model)
	}
	set(&identityv1.AgentDefaults{Agent: "minimax"})
	if res, err := h.n.TestAgent(ctx, "minimax"); err != nil || res.Ok || !strings.Contains(res.Reply, "429") {
		t.Fatalf("TestAgent minimax after clearing defaults: res=%+v err=%v", res, err)
	}
}

type missingAgent struct{}

func (missingAgent) Discover(context.Context) rt.Info {
	return rt.Info{Problem: rt.ProblemNotFound}
}

func TestStartSessionPicksAvailableAgentWhenOmitted(t *testing.T) {
	codex := newRecorder("codex")
	gemini := newRecorder("gemini")
	n, err := Open(Config{
		DataDir: t.TempDir(),
		Drivers: map[string]rt.Driver{
			"claude": newRecorder("claude"),
			"codex":  codex,
			"acp":    gemini,
		},
		Discoverers: map[string]AgentDiscoverer{
			"claude": missingAgent{},
			"codex":  codex,
			"gemini": gemini,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.Close() })
	<-n.CheckAgents(true, 0)
	repo := testRepo(t)
	if err := n.st.PutProject(Project{ID: "demo", Path: repo, DefaultBaseRef: "HEAD", Workspace: identityv1.Workspace_WORKSPACE_WORKTREE}); err != nil {
		t.Fatal(err)
	}
	if err := n.sessions.SyncWorkspace("demo", repo, "HEAD", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Omitting agent when Claude Code is unavailable picks Codex rather than failing on claude.
	pAll := toKernelPrincipal(&Principal{
		Kind:     PrincipalClient,
		ClientID: "c_all",
		Grant:    &identityv1.Grant{GrantId: "g_all", ClientId: "c_all", MachineIds: []string{"*"}, ProjectIds: []string{"*"}, Agents: []string{"*"}},
	})
	res, err := n.sessions.StartSession(ctx, pAll, &sessionv1.StartSessionRequest{
		ProjectId:     "demo",
		InitialPrompt: "say one",
	})
	if err != nil {
		t.Fatalf("StartSession with omitted agent: %v", err)
	}
	if got := res.Session.GetModelSelection().GetInstanceId(); got != "codex" {
		t.Fatalf("picked instance %q, want codex", got)
	}

	// When a grant permits only gemini, omitting agent picks gemini instead of failing on codex/claude.
	pGemini := toKernelPrincipal(&Principal{
		Kind:     PrincipalClient,
		ClientID: "c_gem",
		Grant:    &identityv1.Grant{GrantId: "g_gem", ClientId: "c_gem", MachineIds: []string{"*"}, ProjectIds: []string{"*"}, Agents: []string{"gemini"}},
	})
	res2, err := n.sessions.StartSession(ctx, pGemini, &sessionv1.StartSessionRequest{
		ProjectId:     "demo",
		InitialPrompt: "say two",
	})
	if err != nil {
		t.Fatalf("StartSession with gemini-only grant: %v", err)
	}
	if got := res2.Session.GetModelSelection().GetInstanceId(); got != "gemini" {
		t.Fatalf("picked instance %q, want gemini", got)
	}
}

func TestAgentEnabled(t *testing.T) {
	dir := t.TempDir()
	codex := newRecorder("codex")
	gemini := newRecorder("gemini")
	open := func() *Machine {
		n, err := Open(Config{
			DataDir: dir,
			Drivers: map[string]rt.Driver{
				"claude": newRecorder("claude"),
				"codex":  codex,
				"acp":    gemini,
			},
			Discoverers: map[string]AgentDiscoverer{
				"claude": missingAgent{},
				"codex":  codex,
				"gemini": gemini,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		<-n.CheckAgents(true, 0)
		return n
	}

	n := open()
	repo := testRepo(t)
	if err := n.st.PutProject(Project{ID: "demo", Path: repo, DefaultBaseRef: "HEAD", Workspace: identityv1.Workspace_WORKSPACE_WORKTREE}); err != nil {
		t.Fatal(err)
	}
	if err := n.sessions.SyncWorkspace("demo", repo, "HEAD", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}
	n.mu.Lock()
	n.mesh.grant = &identityv1.Grant{GrantId: "g_her", ClientId: "c_her", MachineIds: []string{"*"}, ProjectIds: []string{"*"}, Agents: []string{"*"}}
	n.mu.Unlock()
	n.noteLimits("codex", rt.Limits{Plan: "pro", Windows: []rt.LimitWindow{{Minutes: 300, UsedPercent: 25, ResetsAt: time.Now().Add(time.Hour)}}})

	ctx := context.Background()
	ownerP := toKernelPrincipal(&Principal{Kind: PrincipalOwner})
	clientP := &Principal{
		Kind:     PrincipalClient,
		ClientID: "c_cli",
		Grant:    &identityv1.Grant{GrantId: "g_cli", ClientId: "c_cli", MachineIds: []string{"*"}, ProjectIds: []string{"*"}, Agents: []string{"*"}},
	}
	hasStatusAgent := func(st *machinev1.MachineStatus, name string) (*machinev1.AgentStatus, bool) {
		for _, a := range st.GetAgents() {
			if a.Name == name {
				return a, true
			}
		}
		return nil, false
	}
	hasProvider := func(m *Machine, name string) bool {
		res, err := m.sessions.ListProviders(ctx, ownerP, "", true)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range res.Providers {
			if p.InstanceId == name {
				return true
			}
		}
		return false
	}
	hasHerAgent := func(m *Machine, name string) bool {
		top := m.herLocalTopology()
		if top == nil {
			return false
		}
		for _, a := range top.Agents {
			if a == name {
				return true
			}
		}
		return false
	}

	// Reject unknown provider names.
	if _, err := n.execAdmin(ctx, &identityv1.AdminCommand{Command: &identityv1.AdminCommand_SetAgentEnabled{
		SetAgentEnabled: &identityv1.SetAgentEnabled{Agent: "unknown-agent", Enabled: false},
	}}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("unknown agent: want InvalidArgument, got %v", err)
	}

	// Disable codex.
	if _, err := n.execAdmin(ctx, &identityv1.AdminCommand{Command: &identityv1.AdminCommand_SetAgentEnabled{
		SetAgentEnabled: &identityv1.SetAgentEnabled{Agent: "codex", Enabled: false},
	}}); err != nil {
		t.Fatal(err)
	}

	// Owner sees codex as disabled with limits hidden; clients and Her mesh do not see it at all.
	ag, ok := hasStatusAgent(n.Status(), "codex")
	if !ok || !ag.Disabled || ag.Limits != nil {
		t.Fatalf("owner status for disabled codex: ok=%v ag=%+v", ok, ag)
	}
	if _, ok := hasStatusAgent(n.statusFor(clientP), "codex"); ok {
		t.Fatal("disabled codex leaked to non-owner statusFor")
	}
	if _, ok := hasStatusAgent(n.statusFor(clientP), "gemini"); !ok {
		t.Fatal("enabled gemini missing from non-owner statusFor")
	}
	if hasHerAgent(n, "codex") || !hasHerAgent(n, "gemini") {
		t.Fatalf("herLocalTopology agents: %+v", n.herLocalTopology())
	}
	if hasProvider(n, "codex") || !hasProvider(n, "gemini") {
		t.Fatal("ListProviders should omit disabled codex and keep enabled gemini")
	}

	// Explicit StartSession and TestAgent refuse disabled codex; omitted agent skips to gemini.
	if _, err := n.sessions.StartSession(ctx, ownerP, &sessionv1.StartSessionRequest{
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "codex"},
		InitialPrompt:  "hi",
	}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("StartSession disabled codex: want FailedPrecondition, got %v", err)
	}
	if _, err := n.TestAgent(ctx, "codex"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("TestAgent disabled codex: want FailedPrecondition, got %v", err)
	}
	res, err := n.sessions.StartSession(ctx, toKernelPrincipal(clientP), &sessionv1.StartSessionRequest{
		ProjectId:     "demo",
		InitialPrompt: "pick enabled",
	})
	if err != nil {
		t.Fatalf("StartSession omitted agent: %v", err)
	}
	if got := res.Session.GetModelSelection().GetInstanceId(); got != "gemini" {
		t.Fatalf("omitted agent picked %q, want gemini", got)
	}

	// Persistence across machine restart.
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	n = open()
	defer n.Close()
	if ag, ok := hasStatusAgent(n.Status(), "codex"); !ok || !ag.Disabled {
		t.Fatalf("after restart: codex should stay disabled, got ok=%v ag=%+v", ok, ag)
	}
	if _, ok := hasStatusAgent(n.statusFor(clientP), "codex"); ok {
		t.Fatal("after restart: disabled codex leaked to client")
	}
	if hasProvider(n, "codex") {
		t.Fatal("after restart: disabled codex leaked to ListProviders")
	}

	// Re-enabling restores visibility and session creation.
	if _, err := n.execAdmin(ctx, &identityv1.AdminCommand{Command: &identityv1.AdminCommand_SetAgentEnabled{
		SetAgentEnabled: &identityv1.SetAgentEnabled{Agent: "codex", Enabled: true},
	}}); err != nil {
		t.Fatal(err)
	}
	if ag, ok := hasStatusAgent(n.Status(), "codex"); !ok || ag.Disabled {
		t.Fatalf("after re-enable: owner status ok=%v ag=%+v", ok, ag)
	}
	if _, ok := hasStatusAgent(n.statusFor(clientP), "codex"); !ok {
		t.Fatal("after re-enable: codex missing from client statusFor")
	}
	if !hasProvider(n, "codex") {
		t.Fatal("after re-enable: codex missing from ListProviders")
	}
	if _, err := n.sessions.StartSession(ctx, ownerP, &sessionv1.StartSessionRequest{
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "codex"},
		InitialPrompt:  "back online",
	}); err != nil {
		t.Fatalf("StartSession after re-enable: %v", err)
	}
}
