package machine

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	rtacp "github.com/hermeshai/hermesh/internal/runtime/acp"
	"github.com/hermeshai/hermesh/internal/shellenv"
)

// probe is a coding agent whose check counts how often it ran, and waits
// for release while held.
type probe struct {
	name      string
	installed atomic.Bool
	runs      atomic.Int32
	hold      sync.Mutex
}

func (p *probe) Discover(context.Context) rt.Info {
	p.hold.Lock()
	defer p.hold.Unlock()
	p.runs.Add(1)
	if !p.installed.Load() {
		return rt.Info{Name: p.name, Detail: p.name + " not found"}
	}
	return rt.Info{Name: p.name, Available: true, Version: "1.0.0", LoggedIn: true}
}

func agentsMachine(t *testing.T, ps ...*probe) *Machine {
	discoverers := map[string]AgentDiscoverer{}
	for _, p := range ps {
		discoverers[p.name] = p
	}
	n, err := Open(Config{DataDir: t.TempDir(), Discoverers: discoverers})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	return n
}

func agent(st *machinev1.MachineStatus, name string) *machinev1.AgentStatus {
	for _, a := range st.Agents {
		if a.Name == name {
			return a
		}
	}
	return nil
}

func TestAgentsCheckedOnlyWhenAsked(t *testing.T) {
	claude := &probe{name: "claude"}
	claude.installed.Store(true)
	n := agentsMachine(t, claude)

	// Nothing checks them on its own, nor does reading the status.
	time.Sleep(50 * time.Millisecond)
	n.Status()
	if got := claude.runs.Load(); got != 0 {
		t.Fatalf("checked %d times before anything asked", got)
	}

	// The app reading this Mac's state starts the first check, once.
	<-n.CheckAgents(false, AgentsOnce)
	for range 3 {
		n.Local().Info()
	}
	if got := claude.runs.Load(); got != 1 {
		t.Fatalf("checked %d times, want 1", got)
	}
	if a := agent(n.Status(), "claude"); a == nil || !a.Available || a.Checking {
		t.Fatalf("claude after the check: %+v", a)
	}

	// Asked again (the app showing its agents), it checks again.
	n.Local().CheckAgents()
	<-n.CheckAgents(false, AgentsOnce)
	if got := claude.runs.Load(); got != 2 {
		t.Fatalf("checked %d times after asking again, want 2", got)
	}

	// A fresh check stands for agents asking where they can work.
	<-n.CheckAgents(false, AgentsFresh)
	if got := claude.runs.Load(); got != 2 {
		t.Fatalf("a fresh check ran again: %d", got)
	}
}

func TestAgentsShowAsTheirChecksEnd(t *testing.T) {
	claude, qoder := &probe{name: "claude"}, &probe{name: "qoder"}
	claude.installed.Store(true)
	qoder.installed.Store(true)
	n := agentsMachine(t, claude, qoder)

	qoder.hold.Lock() // a slow CLI
	done := n.CheckAgents(false, AgentsOnce)
	deadline := time.Now().Add(5 * time.Second)
	for agent(n.Status(), "claude").GetChecking() {
		if time.Now().After(deadline) {
			t.Fatal("claude still checking")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if a := agent(n.Status(), "claude"); !a.Available {
		t.Fatalf("claude: %+v", a)
	}
	// Not checked yet: listed as checking, not as missing.
	if a := agent(n.Status(), "qoder"); a == nil || !a.Checking || a.Available {
		t.Fatalf("qoder while its check runs: %+v", a)
	}
	qoder.hold.Unlock()
	<-done
	if a := agent(n.Status(), "qoder"); a == nil || a.Checking || !a.Available {
		t.Fatalf("qoder after its check: %+v", a)
	}

	// Checked again, an agent keeps what it had until its check ends.
	qoder.hold.Lock()
	done = n.CheckAgents(true, 0)
	if a := agent(n.Status(), "qoder"); a == nil || !a.Checking || !a.Available || a.Version != "1.0.0" {
		t.Fatalf("qoder while checked again: %+v", a)
	}
	qoder.hold.Unlock()
	<-done
}

func TestAgentMissingIsCheckedAgainBeforeASession(t *testing.T) {
	codex := &probe{name: "codex"}
	n := agentsMachine(t, codex)
	<-n.CheckAgents(false, AgentsOnce)
	if n.providerInfo("codex").Available {
		t.Fatal("codex available before it is installed")
	}
	codex.installed.Store(true) // installed since the check
	if i := n.providerInfo("codex"); !i.Available {
		t.Fatalf("codex installed since the check: %+v", i)
	}
	runs := codex.runs.Load()
	n.providerInfo("codex") // known to be there: not checked again
	if codex.runs.Load() != runs {
		t.Fatal("an available agent was checked again")
	}
}

// Listing providers asks for every agent's models, often (each time a page's agents change): a missing agent is
// not checked again for it, which on a Mac with the agents' CLIs installed took seconds each time.
func TestAgentModelsNeverCheckTheAgent(t *testing.T) {
	codex := &probe{name: "codex"}
	n := agentsMachine(t, codex)
	<-n.CheckAgents(false, AgentsOnce)
	runs := codex.runs.Load()
	for range 3 {
		if _, _, ok := n.agentModelList(context.Background(), "codex", false); ok {
			t.Fatal("models of a missing agent")
		}
		if _, _, ok := n.agentModelList(context.Background(), "never-checked", false); ok {
			t.Fatal("models of an agent never checked")
		}
	}
	if got := codex.runs.Load(); got != runs {
		t.Fatalf("codex checked %d more times for its models", got-runs)
	}
}

type limitsProbe struct {
	name      string
	installed atomic.Bool
	loggedIn  atomic.Bool
	runs      atomic.Int32
	limitRuns atomic.Int32
	usedPct   atomic.Uint32
	hold      sync.Mutex
}

func (p *limitsProbe) Discover(context.Context) rt.Info {
	p.hold.Lock()
	defer p.hold.Unlock()
	p.runs.Add(1)
	if !p.installed.Load() {
		return rt.Info{Name: p.name, Detail: p.name + " not found"}
	}
	return rt.Info{Name: p.name, Available: true, Version: "1.5.16", LoggedIn: p.loggedIn.Load()}
}

func (p *limitsProbe) ReadLimits(context.Context) *rt.Limits {
	p.limitRuns.Add(1)
	return &rt.Limits{
		Windows: []rt.LimitWindow{{
			Minutes:     300,
			UsedPercent: p.usedPct.Load(),
			ResetsAt:    time.Now().Add(4 * time.Hour).UTC().Truncate(time.Second),
			Group:       "Gemini Models",
		}},
	}
}

func TestCheckLimitsOnlyWhenAsked(t *testing.T) {
	agy := &limitsProbe{name: "antigravity"}
	agy.installed.Store(true)
	agy.usedPct.Store(17)
	n, err := Open(Config{DataDir: t.TempDir(), Discoverers: map[string]AgentDiscoverer{"antigravity": agy}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })

	// Routine checks (startup, forced recheck, fresh check) never invoke ReadLimits.
	agy.loggedIn.Store(false)
	<-n.CheckAgents(false, AgentsOnce)
	<-n.CheckLimits()
	if got := agy.limitRuns.Load(); got != 0 {
		t.Fatalf("ReadLimits called %d times while signed out, want 0", got)
	}

	agy.loggedIn.Store(true)
	<-n.CheckAgents(true, 0)
	<-n.CheckAgents(false, AgentsFresh)
	if got := agy.limitRuns.Load(); got != 0 {
		t.Fatalf("ReadLimits called %d times during routine CheckAgents, want 0", got)
	}
	if a := agent(n.Status(), "antigravity"); a == nil || a.Limits != nil {
		t.Fatalf("limits populated before CheckLimits: %+v", a)
	}

	// Opening Limits calls ReadLimits and records the snapshot.
	<-n.CheckLimits()
	if got := agy.limitRuns.Load(); got != 1 {
		t.Fatalf("ReadLimits called %d times, want 1", got)
	}
	if a := agent(n.Status(), "antigravity"); a == nil || a.Limits == nil || len(a.Limits.Windows) != 1 || a.Limits.Windows[0].UsedPercent != 17 {
		t.Fatalf("limits after CheckLimits: %+v", a)
	}

	// Even if a routine CheckAgents is already in flight, CheckLimits still queries ReadLimits.
	agy.usedPct.Store(29)
	agy.hold.Lock()
	inFlight := n.CheckAgents(true, 0)
	limitsDone := n.CheckLimits()
	agy.hold.Unlock()
	<-inFlight
	<-limitsDone
	if got := agy.limitRuns.Load(); got != 2 {
		t.Fatalf("ReadLimits called %d times while CheckAgents in flight, want 2", got)
	}
	if a := agent(n.Status(), "antigravity"); a == nil || a.Limits == nil || a.Limits.Windows[0].UsedPercent != 29 {
		t.Fatalf("limits after concurrent CheckLimits: %+v", a)
	}
}

func TestMachineSharesACPProviderBetweenDiscoveryAndSessions(t *testing.T) {
	n, err := Open(Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })

	disc, ok := n.cfg.Discoverers["antigravity"].(*rtacp.Provider)
	if !ok || disc == nil {
		t.Fatalf("missing *rtacp.Provider discoverer for antigravity: %T", n.cfg.Discoverers["antigravity"])
	}
	_, drv, err := n.Sessions().ResolveDriver("antigravity")
	if err != nil {
		t.Fatal(err)
	}
	acpDrv, ok := drv.(*rtacp.Driver)
	if !ok {
		t.Fatalf("expected *rtacp.Driver, got %T", drv)
	}
	if got := acpDrv.ProviderFor("antigravity", ""); got != disc {
		t.Fatal("session ACP driver did not reuse Machine's antigravity Provider")
	}
}

type authModelProbe struct {
	name      string
	installed atomic.Bool
	loggedIn  atomic.Bool
	models    atomic.Value // []rt.Model
	runs      atomic.Int32
	onStart   func(run int32)
	hold      sync.Mutex
}

func (p *authModelProbe) Discover(context.Context) rt.Info {
	p.hold.Lock()
	defer p.hold.Unlock()
	installed := p.installed.Load()
	loggedIn := p.loggedIn.Load()
	ms, _ := p.models.Load().([]rt.Model)
	run := p.runs.Add(1)
	if p.onStart != nil {
		p.onStart(run)
	}
	if !installed {
		return rt.Info{Name: p.name, Problem: rt.ProblemNotFound, Detail: p.name + " not found"}
	}
	if !loggedIn {
		return rt.Info{Name: p.name, Available: true, Version: "1.1.100", LoggedIn: false, ModelsState: rt.ModelsAuthRequired}
	}
	return rt.Info{
		Name:        p.name,
		Available:   true,
		Version:     "1.1.100",
		LoggedIn:    true,
		Models:      ms,
		Own:         rt.Settings{Model: "auto"},
		ModelsState: rt.ModelsKnown,
		AllModels:   len(ms) > 0,
	}
}

func TestForceCheckAgentsNotBlockedBySlowPeerAndInvalidatesCatalog(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake binary")
	}
	fakeBin := filepath.Join(t.TempDir(), "qodercli")
	t.Setenv("HERMESH_QODER_BIN", fakeBin)

	slow := &probe{name: "claude"}
	slow.installed.Store(true)
	qoder := &authModelProbe{name: "qoder"}

	var notified atomic.Int32
	n, err := Open(Config{
		DataDir:        t.TempDir(),
		Discoverers:    map[string]AgentDiscoverer{"claude": slow, "qoder": qoder},
		OnStateChanged: func() { notified.Add(1) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })

	ctx := context.Background()
	owner := toKernelPrincipal(&Principal{Kind: PrincipalOwner})
	qoderInst := func() (installed, auth bool, modelIDs []string) {
		res, err := n.Sessions().ListProviders(ctx, owner, "", false)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range res.Providers {
			if p.InstanceId == "qoder" {
				for _, m := range p.Models {
					modelIDs = append(modelIDs, m.Slug)
				}
				return p.Installed, p.Authenticated, modelIDs
			}
		}
		t.Fatal("qoder missing from ListProviders")
		return false, false, nil
	}

	// Warm ListProviders cache before qodercli is installed.
	if inst, auth, ms := qoderInst(); inst || auth || len(ms) != 0 {
		t.Fatalf("before install: installed=%v auth=%v models=%v", inst, auth, ms)
	}

	// Start a slow check where claude hangs (simulating a slow 20s CLI probe).
	slow.hold.Lock()
	firstDone := n.CheckAgents(false, AgentsOnce)
	deadline := time.Now().Add(5 * time.Second)
	for qoder.runs.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("qoder did not run initial check")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// User installs qodercli (not signed in yet) while claude is STILL blocked.
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\necho 1.1.100\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	qoder.installed.Store(true)
	qoder.loggedIn.Store(false)
	n.CheckAgents(true, 0)
	for agent(n.Status(), "qoder") == nil || !agent(n.Status(), "qoder").Available || agent(n.Status(), "qoder").Checking {
		if time.Now().After(deadline) {
			t.Fatalf("qoder install check blocked by slow peer: %+v", agent(n.Status(), "qoder"))
		}
		time.Sleep(5 * time.Millisecond)
	}
	if a := agent(n.Status(), "qoder"); a.LoggedIn || len(a.Models) != 0 {
		t.Fatalf("expected signed-out qoder after install, got %+v", a)
	}
	if inst, auth, ms := qoderInst(); !inst || auth || len(ms) != 0 {
		t.Fatalf("ListProviders after install before login: installed=%v auth=%v models=%v", inst, auth, ms)
	}

	// User finishes login in Terminal; forced recheck must immediately discover login + models
	// and invalidate the 5-minute ListProviders catalog cache even while claude is still held.
	notifiedBefore := notified.Load()
	qoder.loggedIn.Store(true)
	qoder.models.Store([]rt.Model{{ID: "auto", Name: "Auto"}, {ID: "qwen3", Name: "Qwen3 Coder"}})
	n.CheckAgents(true, 0)
	for !agent(n.Status(), "qoder").GetLoggedIn() {
		if time.Now().After(deadline) {
			t.Fatalf("qoder login check blocked by slow peer: %+v", agent(n.Status(), "qoder"))
		}
		time.Sleep(5 * time.Millisecond)
	}
	if notified.Load() <= notifiedBefore {
		t.Fatal("expected OnStateChanged notification when qoder finished checking")
	}
	a := agent(n.Status(), "qoder")
	if len(a.Models) != 2 || a.Models[0].Id != "auto" || a.Models[1].Id != "qwen3" {
		t.Fatalf("status models after login: %+v", a.Models)
	}
	if inst, auth, ms := qoderInst(); !inst || !auth || !slices.Equal(ms, []string{"auto", "qwen3"}) {
		t.Fatalf("ListProviders after login: installed=%v auth=%v models=%v", inst, auth, ms)
	}

	slow.hold.Unlock()
	<-firstDone
}

func TestForceCheckAgentsQueuesFollowUpWhenProbeAlreadyInFlight(t *testing.T) {
	inFlight := make(chan struct{})
	releaseFirst := make(chan struct{})
	qoder := &authModelProbe{
		name: "qoder",
		onStart: func(run int32) {
			if run == 1 {
				// First probe reads pre-login state, then pauses before returning.
				close(inFlight)
				<-releaseFirst
			}
		},
	}
	qoder.installed.Store(true)
	qoder.loggedIn.Store(false)

	n, err := Open(Config{DataDir: t.TempDir(), Discoverers: map[string]AgentDiscoverer{"qoder": qoder}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })

	_ = n.CheckAgents(true, 0)
	<-inFlight

	// While run 1 is still in flight, user completes login and triggers a forced recheck.
	done := n.CheckAgents(true, 0)
	qoder.loggedIn.Store(true)
	qoder.models.Store([]rt.Model{{ID: "auto", Name: "Auto"}})
	close(releaseFirst)

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("follow-up check timed out")
	}
	a := agent(n.Status(), "qoder")
	if a == nil || !a.LoggedIn || len(a.Models) != 1 || a.Models[0].Id != "auto" {
		t.Fatalf("expected follow-up probe to observe login and models, got %+v", a)
	}
}

func TestForceCheckAgentsRefreshesLoginShellPathInstallDirAndOverrides(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix login-shell profile test")
	}
	unset := func(key string) {
		prev, had := os.LookupEnv(key)
		_ = os.Unsetenv(key)
		t.Cleanup(func() {
			if had {
				_ = os.Setenv(key, prev)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
	for _, k := range []string{"HERMESH_MINIMAX_BIN", "HERMESH_QODER_CN_BIN", "HERMESH_QODER-CN_BIN", "MCODE_INSTALL_DIR"} {
		unset(k)
	}

	writeCLI := func(path, ver string) string {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		script := "#!/bin/sh\n" +
			"if [ \"$1\" = \"--version\" ]; then echo " + ver + "; exit 0; fi\n" +
			"if [ \"$1\" = \"acp\" ] || [ \"$1\" = \"--acp\" ]; then read -r _; echo '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"protocolVersion\":1}}'; exit 0; fi\n" +
			"echo " + ver + "\n"
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ENV", "")
	t.Setenv("PATH", "/usr/bin:/bin")
	shellenv.Reset()
	t.Cleanup(shellenv.Reset)

	n, err := Open(Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()

	<-n.CheckAgents(false, AgentsOnce)
	if a := agent(n.Status(), "minimax"); a != nil {
		t.Fatalf("expected minimax absent initially, got %+v", a)
	}

	// 1. Add data-disk bin directory to ~/.profile after startup; forced recheck must refresh PATH.
	volPathBin := writeCLI(filepath.Join(t.TempDir(), "vol3-path", "bin", "mcode"), "0.8.2")
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte("export PATH=\""+filepath.Dir(volPathBin)+":$PATH\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	<-n.CheckAgents(true, 0)
	if a := agent(n.Status(), "minimax"); a == nil || !a.Available || a.Binary != volPathBin {
		t.Fatalf("expected minimax discovered from refreshed login-shell PATH %q, got %+v", volPathBin, a)
	}

	// 2. Official MCODE_INSTALL_DIR without adding to PATH or touching ~/.minimax-code.
	volInstallDir := filepath.Join(t.TempDir(), "vol3-mcode")
	volInstallBin := writeCLI(filepath.Join(volInstallDir, "bin", "mcode"), "0.8.5")
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte("export MCODE_INSTALL_DIR=\""+volInstallDir+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	<-n.CheckAgents(true, 0)
	if a := agent(n.Status(), "minimax"); a == nil || !a.Available || a.Binary != volInstallBin {
		t.Fatalf("expected minimax discovered via MCODE_INSTALL_DIR %q, got %+v", volInstallBin, a)
	}

	// 3. Login-shell HERMESH_MINIMAX_BIN and normalized HERMESH_QODER_CN_BIN overrides.
	customMcode := writeCLI(filepath.Join(t.TempDir(), "custom", "mcode"), "0.8.6")
	customQoderCN := writeCLI(filepath.Join(t.TempDir(), "custom", "qoderclicn"), "1.1.104")
	profileOverrides := "export HERMESH_MINIMAX_BIN=\"" + customMcode + "\"\nexport HERMESH_QODER_CN_BIN=\"" + customQoderCN + "\"\n"
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte(profileOverrides), 0o644); err != nil {
		t.Fatal(err)
	}
	<-n.CheckAgents(true, 0)
	st := n.Status()
	if a := agent(st, "minimax"); a == nil || !a.Available || a.Binary != customMcode {
		t.Fatalf("expected minimax via login-shell HERMESH_MINIMAX_BIN %q, got %+v", customMcode, a)
	}
	if a := agent(st, "qoder-cn"); a == nil || !a.Available || a.Binary != customQoderCN {
		t.Fatalf("expected qoder-cn via login-shell HERMESH_QODER_CN_BIN %q, got %+v", customQoderCN, a)
	}
	for _, pm := range st.ProviderMaintenance {
		if (pm.Provider == "minimax" || pm.Provider == "qoder-cn") && pm.Package != "" {
			t.Fatalf("expected managed npm recipe hidden when login-shell binary override is set: %+v", pm)
		}
	}
}

type modelsProbe struct {
	name   string
	mu     sync.Mutex
	models []rt.Model
	runs   int
}

func (p *modelsProbe) Discover(context.Context) rt.Info {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.runs++
	return rt.Info{
		Name:        p.name,
		Available:   true,
		Version:     "1.0.0",
		LoggedIn:    true,
		Models:      slices.Clone(p.models),
		Own:         rt.Settings{Model: p.models[0].ID},
		ModelsState: rt.ModelsKnown,
	}
}

func (p *modelsProbe) setModels(ms ...rt.Model) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.models = ms
}

func (p *modelsProbe) runCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.runs
}

type stubProviderDriver struct {
	rt.Driver
	probe rt.ProbeResult
}

func (d *stubProviderDriver) Capabilities(string) *sessionv1.ProviderCapabilities {
	return &sessionv1.ProviderCapabilities{NativeResume: true}
}

func (d *stubProviderDriver) Probe(context.Context, *sessionv1.ProviderInstanceConfig, string) rt.ProbeResult {
	return d.probe
}

// Refreshing ListProviders checks the agent again so a model the agent started
// offering after its last check shows up without restarting hermeshd.
func TestListProvidersRefreshRechecksAgentModels(t *testing.T) {
	codex := &modelsProbe{name: "codex", models: []rt.Model{{ID: "gpt-5.4", Name: "GPT-5.4"}}}
	n, err := Open(Config{
		DataDir: t.TempDir(),
		Drivers: map[string]rt.Driver{"codex": &stubProviderDriver{probe: rt.ProbeResult{
			Installed:     true,
			Authenticated: true,
			AuthLabel:     "Codex Account",
			Compatibility: sessionv1.CompatibilityStatus_COMPATIBILITY_STATUS_SUPPORTED,
		}}},
		Discoverers: map[string]AgentDiscoverer{"codex": codex},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	<-n.CheckAgents(false, AgentsOnce)

	ctx := context.Background()
	owner := toKernelPrincipal(&Principal{Kind: PrincipalOwner})
	modelIDs := func(refresh bool) []string {
		t.Helper()
		res, err := n.Sessions().ListProviders(ctx, owner, "", refresh)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range res.Providers {
			if p.InstanceId != "codex" {
				continue
			}
			var ids []string
			for _, m := range p.Models {
				ids = append(ids, m.Slug)
			}
			return ids
		}
		t.Fatal("codex missing from ListProviders")
		return nil
	}

	if got := modelIDs(false); !slices.Equal(got, []string{"gpt-5.4"}) {
		t.Fatalf("initial models = %v", got)
	}
	runs := codex.runCount()
	codex.setModels(rt.Model{ID: "gpt-5.4", Name: "GPT-5.4"}, rt.Model{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra"})
	if got := modelIDs(false); !slices.Equal(got, []string{"gpt-5.4"}) {
		t.Fatalf("models without refresh = %v, want the last check's", got)
	}
	if got := codex.runCount(); got != runs {
		t.Fatalf("refresh=false checked codex %d times", got-runs)
	}
	if got := modelIDs(true); !slices.Equal(got, []string{"gpt-5.4", "gpt-6.3-astra"}) {
		t.Fatalf("models after refresh = %v", got)
	}
	if got := codex.runCount(); got != runs+1 {
		t.Fatalf("refresh=true checked codex %d times, want 1", got-runs)
	}
	if got := modelIDs(false); !slices.Equal(got, []string{"gpt-5.4", "gpt-6.3-astra"}) {
		t.Fatalf("cached models after refresh = %v", got)
	}
}

// cachedACPProbe mimics an ACP discoverer whose 24h model cache only refreshes
// after ResetCache() is called, and tracks concurrent Discover invocations.
type cachedACPProbe struct {
	name          string
	mu            sync.Mutex
	upstream      []rt.Model
	cached        []rt.Model
	runs          int
	resets        int
	inFlight      atomic.Int32
	maxConcurrent atomic.Int32
	onDiscover    func(ctx context.Context, run int)
}

func (p *cachedACPProbe) ResetCache() {
	p.mu.Lock()
	p.cached = nil
	p.resets++
	p.mu.Unlock()
}

func (p *cachedACPProbe) setUpstream(ms ...rt.Model) {
	p.mu.Lock()
	p.upstream = slices.Clone(ms)
	p.mu.Unlock()
}

func (p *cachedACPProbe) Discover(ctx context.Context) rt.Info {
	cur := p.inFlight.Add(1)
	for {
		prev := p.maxConcurrent.Load()
		if cur <= prev || p.maxConcurrent.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer p.inFlight.Add(-1)

	p.mu.Lock()
	p.runs++
	run := p.runs
	hook := p.onDiscover
	p.mu.Unlock()

	if hook != nil {
		hook(ctx, run)
	}
	if ctx.Err() != nil {
		return rt.Info{Name: p.name, Problem: rt.ProblemTimedOut}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.cached) == 0 {
		p.cached = slices.Clone(p.upstream)
	}
	return rt.Info{
		Name:        p.name,
		Available:   true,
		Version:     "1.0.0",
		LoggedIn:    true,
		Models:      slices.Clone(p.cached),
		Own:         rt.Settings{Model: p.cached[0].ID},
		ModelsState: rt.ModelsKnown,
	}
}

func (p *cachedACPProbe) counts() (runs, resets int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.runs, p.resets
}

func TestListProvidersRefreshResetsACPCacheAndDiscoversOnce(t *testing.T) {
	qoder := &cachedACPProbe{
		name:     "qoder",
		upstream: []rt.Model{{ID: "auto", Name: "Auto"}},
	}
	n, err := Open(Config{
		DataDir: t.TempDir(),
		// Empty AuthLabel exercises both AgentAuth and AgentModels in ResolveInstance.
		Drivers: map[string]rt.Driver{"acp": &stubProviderDriver{probe: rt.ProbeResult{
			Installed:     true,
			Authenticated: true,
			Compatibility: sessionv1.CompatibilityStatus_COMPATIBILITY_STATUS_SUPPORTED,
		}}},
		Discoverers: map[string]AgentDiscoverer{"qoder": qoder},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	<-n.CheckAgents(false, AgentsOnce)

	ctx := context.Background()
	owner := toKernelPrincipal(&Principal{Kind: PrincipalOwner})
	qoderModels := func(refresh bool) []string {
		t.Helper()
		res, err := n.Sessions().ListProviders(ctx, owner, "", refresh)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range res.Providers {
			if p.InstanceId != "qoder" {
				continue
			}
			var ids []string
			for _, m := range p.Models {
				ids = append(ids, m.Slug)
			}
			return ids
		}
		t.Fatal("qoder missing from ListProviders")
		return nil
	}

	if got := qoderModels(false); !slices.Equal(got, []string{"auto"}) {
		t.Fatalf("initial models = %v", got)
	}
	runsBefore, resetsBefore := qoder.counts()
	qoder.setUpstream(rt.Model{ID: "auto", Name: "Auto"}, rt.Model{ID: "qwen3", Name: "Qwen3"})

	if got := qoderModels(true); !slices.Equal(got, []string{"auto", "qwen3"}) {
		t.Fatalf("models after refresh = %v, want ResetCache to surface qwen3", got)
	}
	runsAfter, resetsAfter := qoder.counts()
	if runsAfter-runsBefore != 1 {
		t.Fatalf("refresh=true ran Discover %d times, want 1 (no auth+models double probe)", runsAfter-runsBefore)
	}
	if resetsAfter <= resetsBefore {
		t.Fatalf("refresh=true did not call ResetCache (before=%d after=%d)", resetsBefore, resetsAfter)
	}
	if got := qoderModels(false); !slices.Equal(got, []string{"auto", "qwen3"}) {
		t.Fatalf("cached models after refresh = %v", got)
	}
	if runsCached, _ := qoder.counts(); runsCached != runsAfter {
		t.Fatalf("refresh=false after refresh ran Discover %d times", runsCached-runsAfter)
	}
}

func TestListProvidersRefreshCancelledContextDoesNotCorruptAgentState(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var sawCancelled atomic.Bool
	codex := &cachedACPProbe{
		name:     "codex",
		upstream: []rt.Model{{ID: "gpt-5.4", Name: "GPT-5.4"}},
		onDiscover: func(ctx context.Context, run int) {
			if run == 2 {
				close(started)
				<-release
				if ctx.Err() != nil {
					sawCancelled.Store(true)
				}
			}
		},
	}
	var notified atomic.Int32
	n, err := Open(Config{
		DataDir: t.TempDir(),
		Drivers: map[string]rt.Driver{"codex": &stubProviderDriver{probe: rt.ProbeResult{
			Installed:     true,
			Authenticated: true,
			AuthLabel:     "Codex Account",
			Compatibility: sessionv1.CompatibilityStatus_COMPATIBILITY_STATUS_SUPPORTED,
		}}},
		Discoverers:    map[string]AgentDiscoverer{"codex": codex},
		OnStateChanged: func() { notified.Add(1) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	<-n.CheckAgents(false, AgentsOnce)

	owner := toKernelPrincipal(&Principal{Kind: PrincipalOwner})
	// Warm catalog cache with initial healthy state.
	if _, err := n.Sessions().ListProviders(context.Background(), owner, "", false); err != nil {
		t.Fatal(err)
	}

	// 1. Already-cancelled context must not trigger Discover, mutate state, or broadcast.
	runsBefore, _ := codex.counts()
	notifiedBefore := notified.Load()
	alreadyCancelled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if _, err := n.Sessions().ListProviders(alreadyCancelled, owner, "", true); err != nil {
		t.Fatal(err)
	}
	if runsAfter, _ := codex.counts(); runsAfter != runsBefore {
		t.Fatalf("cancelled ctx triggered Discover %d times", runsAfter-runsBefore)
	}
	if notified.Load() != notifiedBefore {
		t.Fatalf("cancelled ctx broadcast state change")
	}
	if a := agent(n.Status(), "codex"); a == nil || !a.Available || !a.LoggedIn || len(a.Models) != 1 {
		t.Fatalf("already-cancelled ctx corrupted agent state: %+v", a)
	}

	// 2. Cancelling mid-flight unblocks the caller promptly and does not overwrite healthy state with unavailable.
	midCtx, cancelMid := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = n.Sessions().ListProviders(midCtx, owner, "", true)
	}()
	<-started
	cancelMid()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("ListProviders did not return promptly after ctx cancel")
	}
	if a := agent(n.Status(), "codex"); a == nil || !a.Available || !a.LoggedIn || len(a.Models) != 1 {
		t.Fatalf("mid-flight cancel corrupted agent state: %+v", a)
	}

	codex.setUpstream(rt.Model{ID: "gpt-5.4", Name: "GPT-5.4"}, rt.Model{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra"})
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for len(agent(n.Status(), "codex").GetModels()) != 2 {
		if time.Now().After(deadline) {
			t.Fatalf("detached background check did not finish cleanly: %+v", agent(n.Status(), "codex"))
		}
		time.Sleep(5 * time.Millisecond)
	}
	if sawCancelled.Load() {
		t.Fatal("background Discover observed cancelled caller ctx")
	}
}

func TestListProvidersRefreshCoordinatesWithCheckAgentsAndChecksOtherAgents(t *testing.T) {
	inFlight := make(chan struct{})
	releaseFirst := make(chan struct{})
	codex := &cachedACPProbe{
		name:     "codex",
		upstream: []rt.Model{{ID: "gpt-5.4", Name: "GPT-5.4"}},
		onDiscover: func(_ context.Context, run int) {
			if run == 1 {
				close(inFlight)
				<-releaseFirst
			}
		},
	}
	claude := &cachedACPProbe{
		name:     "claude",
		upstream: []rt.Model{{ID: "opus", Name: "Opus"}},
	}

	n, err := Open(Config{
		DataDir: t.TempDir(),
		Drivers: map[string]rt.Driver{
			"codex": &stubProviderDriver{probe: rt.ProbeResult{
				Installed:     true,
				Authenticated: true,
				AuthLabel:     "Codex Account",
				Compatibility: sessionv1.CompatibilityStatus_COMPATIBILITY_STATUS_SUPPORTED,
			}},
		},
		Discoverers: map[string]AgentDiscoverer{"codex": codex, "claude": claude},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })

	// Start single-agent check on codex first while claude has never been checked.
	owner := toKernelPrincipal(&Principal{Kind: PrincipalOwner})
	firstCheckDone := n.checkAgent("codex")
	<-inFlight

	// While codex is in flight, CheckAgents(false, AgentsOnce) must still check claude
	// instead of mistaking single-agent pending state for a full check.
	checkOnceDone := n.CheckAgents(false, AgentsOnce)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if runs, _ := claude.counts(); runs > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("CheckAgents(false, AgentsOnce) skipped claude while codex single-agent refresh was pending")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Queue a concurrent ListProviders(refresh=true) on codex after upstream models change.
	codex.setUpstream(rt.Model{ID: "gpt-5.4", Name: "GPT-5.4"}, rt.Model{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra"})
	secondModels := make(chan []string, 1)
	go func() {
		res, err := n.Sessions().ListProviders(context.Background(), owner, "", true)
		if err != nil {
			secondModels <- nil
			return
		}
		for _, p := range res.Providers {
			if p.InstanceId == "codex" {
				var ids []string
				for _, m := range p.Models {
					ids = append(ids, m.Slug)
				}
				secondModels <- ids
				return
			}
		}
		secondModels <- nil
	}()
	// Give ListProviders(refresh=true) time to join pending and mark again=true before releasing pass 1.
	for {
		n.mu.Lock()
		queued := n.again["codex"]
		n.mu.Unlock()
		if queued {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("concurrent refresh did not queue again on pending codex check")
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(releaseFirst)

	<-firstCheckDone
	if got := <-secondModels; !slices.Equal(got, []string{"gpt-5.4", "gpt-6.3-astra"}) {
		t.Fatalf("concurrent refresh models = %v, want updated models", got)
	}
	<-checkOnceDone
	if maxConc := codex.maxConcurrent.Load(); maxConc != 1 {
		t.Fatalf("codex Discover ran %d times concurrently, want 1", maxConc)
	}
}
