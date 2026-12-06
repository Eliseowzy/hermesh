package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// TestAgentDefaults: the owner sets, from the app, the model, reasoning
// effort and speed Codex's sessions on this Mac run with. An agent starting
// a session without a model gets them, passed to Codex for that session
// alone; one naming a model gets that model. The app shows the models Codex
// offers and Codex's own configuration (what following it means), which
// Hermesh never changes; cleared, sessions follow it again. Each session
// shows the app the model and effort it runs with, as Codex answered.
func TestAgentDefaults(t *testing.T) {
	unixOnly(t, "its fake codex is a shell script")
	if testing.Short() {
		t.Skip("e2e")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "threads")
	codex := filepath.Join(dir, "codex")
	os.WriteFile(codex, []byte(`#!/bin/sh
case "$1" in
--version) echo "codex-cli 0.164.0";;
login) echo "Logged in using ChatGPT";;
*) FAKE_CODEX_LOG=`+log+` FAKE_CODEX_CONFIG='{"model":"gpt-fake-big","model_reasoning_effort":"high","service_tier":"priority"}' exec `+filepath.Join(binaries(t), "fakecodex")+` "$@";;
esac
`), 0o755)
	w := newOwnerMac(t, []string{"HERMESH_CODEX_BIN=" + codex}, &localv1.GrantSpec{Agents: []string{"codex"}})
	ctx := context.Background()
	status := func() (string, *machinev1.AgentStatus) {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil || len(res.Machines) == 0 {
			return "", nil
		}
		for _, a := range res.Machines[0].Status.GetAgents() {
			if a.Name == "codex" {
				return res.Machines[0].MachineId, a
			}
		}
		return res.Machines[0].MachineId, nil
	}
	eventually(t, 30*time.Second, "codex checked", func() bool { _, a := status(); return a.GetLoggedIn() })
	machineID, a := status()
	if len(a.Models) != 2 || a.Models[1].Id != "gpt-fake-small" || strings.Join(a.Models[1].Efforts, ",") != "low,high" {
		t.Fatalf("models: %v", a.Models)
	}
	if own := a.Own; own.GetModel() != "gpt-fake-big" || own.GetEffort() != "high" || own.GetSpeed() != identityv1.AgentSpeed_AGENT_SPEED_FAST || a.Defaults != nil {
		t.Fatalf("own %v, defaults %v", own, a.Defaults)
	}

	// An agent picking a model and reasoning effort sees the ones Codex
	// offers, and what a session runs with by default, in the agent list;
	// a model it does not offer, or an effort the model does not take, is
	// refused before a session starts, with the ones there are.
	var listed struct {
		Agents []struct {
			Agent, Machine string
			DefaultModel   string `json:"default_model"`
			DefaultEffort  string `json:"default_effort"`
			Models         []struct {
				ID      string
				Efforts []string
			}
		}
	}
	if r := w.cli(30*time.Second, "agent", "list", "--agent", "codex", "-o", "json"); json.Unmarshal([]byte(r.stdout), &listed) != nil || len(listed.Agents) != 1 {
		t.Fatalf("agent list: %+v", r)
	}
	if ag := listed.Agents[0]; ag.Agent != "codex" || ag.Machine != "owner-mac" || ag.DefaultModel != "gpt-fake-big" || ag.DefaultEffort != "high" || len(ag.Models) != 2 ||
		strings.Join(ag.Models[0].Efforts, ",") != "low,high,xhigh" || ag.Models[1].ID != "gpt-fake-small" || strings.Join(ag.Models[1].Efforts, ",") != "low,high" {
		t.Fatalf("listed: %+v", ag)
	}
	refused := func(want string, args ...string) {
		t.Helper()
		var failed struct {
			Error struct{ Kind, Message string }
		}
		if _, r := w.startSession(30*time.Second, append([]string{"--agent", "codex", "--prompt", "hi"}, args...)...); r.code == 0 || json.Unmarshal([]byte(r.stdout), &failed) != nil ||
			failed.Error.Kind != "usage" || !strings.Contains(failed.Error.Message, want) {
			t.Fatalf("%v: %+v", args, r)
		}
	}
	refused(`codex on this machine has no model "aurora" (one of: gpt-fake-big, gpt-fake-small)`, "--model", "aurora")
	refused(`codex's model gpt-fake-small has no reasoning effort "xhigh" (one of: low, high)`, "--model", "gpt-fake-small", "--effort", "xhigh")
	if b, _ := os.ReadFile(log); len(b) != 0 {
		t.Fatalf("codex started a thread for a refused model or effort: %s", b)
	}

	set := func(d *identityv1.AgentDefaults) {
		t.Helper()
		if _, err := w.app.client.SetAgentDefaults(ctx, &localv1.SetAgentDefaultsRequest{MachineId: machineID, Defaults: d}); err != nil {
			t.Fatal(err)
		}
	}
	// What the app shows of a session: its model and reasoning effort.
	shown := func(id string) string {
		t.Helper()
		res, err := w.app.client.ListSessions(ctx, &localv1.ListSessionsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range res.Sessions {
			if s.SessionId == id {
				return s.Model + " " + s.Effort
			}
		}
		t.Fatalf("session %s not listed", id)
		return ""
	}
	var started string
	// What Codex was told by the last session started, in thread/start.
	last := func(args ...string) map[string]any {
		t.Helper()
		s, r := w.startSession(60*time.Second, append([]string{"--agent", "codex", "--prompt", "hi", "--wait"}, args...)...)
		if r.code != 0 || s.Status != "idle" {
			t.Fatalf("start: %d %s %s", r.code, r.stdout, r.stderr)
		}
		started = s.SessionID
		b, _ := os.ReadFile(log)
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		var p map[string]any
		json.Unmarshal([]byte(lines[len(lines)-1]), &p)
		return p
	}

	set(&identityv1.AgentDefaults{Agent: "codex", Model: "gpt-fake-small", Effort: "low", Speed: identityv1.AgentSpeed_AGENT_SPEED_STANDARD})
	if _, a := status(); a.Defaults.GetModel() != "gpt-fake-small" || a.Own.GetModel() != "gpt-fake-big" {
		t.Fatalf("after setting: defaults %v, own %v", a.Defaults, a.Own)
	}
	testCodex := func() map[string]any {
		t.Helper()
		res, err := w.app.client.TestMachineAgent(ctx, &localv1.TestMachineAgentRequest{MachineId: machineID, Agent: "codex"})
		if err != nil || !res.GetOk() {
			t.Fatalf("TestMachineAgent: res=%+v err=%v", res, err)
		}
		b, _ := os.ReadFile(log)
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		var tp map[string]any
		json.Unmarshal([]byte(lines[len(lines)-1]), &tp)
		return tp
	}
	if tp := testCodex(); tp["model"] != "gpt-fake-small" || tp["config"].(map[string]any)["model_reasoning_effort"] != "low" {
		t.Fatalf("TestMachineAgent did not pass defaults: %v", tp)
	} else if tier, ok := tp["serviceTier"]; !ok || tier != nil {
		t.Fatalf("TestMachineAgent did not pass standard speed: %v", tp)
	}
	p := last()
	if tier, ok := p["serviceTier"]; p["model"] != "gpt-fake-small" || !ok || tier != nil || p["config"].(map[string]any)["model_reasoning_effort"] != "low" {
		t.Fatalf("defaults not passed: %v", p)
	}
	if got := shown(started); got != "gpt-fake-small low" {
		t.Fatalf("shown with the defaults: %q", got)
	}
	if p := last("--model", "gpt-fake-big"); p["model"] != "gpt-fake-big" || p["config"].(map[string]any)["model_reasoning_effort"] != "low" {
		t.Fatalf("the agent's model: %v", p)
	}
	if got := shown(started); got != "gpt-fake-big low" {
		t.Fatalf("shown with the agent's model: %q", got)
	}

	// The agent's effort, for the model it names, wins over the default.
	if p := last("--model", "gpt-fake-big", "--effort", "xhigh"); p["model"] != "gpt-fake-big" || p["config"].(map[string]any)["model_reasoning_effort"] != "xhigh" {
		t.Fatalf("the agent's effort: %v", p)
	}
	if got := shown(started); got != "gpt-fake-big xhigh" {
		t.Fatalf("shown with the agent's effort: %q", got)
	}

	// Cleared, a session follows Codex's own configuration, resolved when it starts and stored
	// with it so that a resumed process runs as it began (docs/technical-design.md, Agent
	// defaults): its model and effort, and no speed of the owner's.
	set(&identityv1.AgentDefaults{Agent: "codex"})
	if tp := testCodex(); tp["model"] != nil {
		t.Fatalf("cleared TestMachineAgent forced model: %v", tp)
	} else if _, ok := tp["serviceTier"]; ok {
		t.Fatalf("cleared TestMachineAgent still set speed: %v", tp)
	}
	p = last()
	if _, ok := p["serviceTier"]; ok || p["model"] != "gpt-fake-big" {
		t.Fatalf("cleared, but not Codex's own model, or a speed still set: %v", p)
	}
	// Besides that effort, only the session's own tools are in its config (docs/agent-messages.md §7.4).
	if cfg, _ := p["config"].(map[string]any); cfg["model_reasoning_effort"] != "high" || cfg["mcp_servers"] == nil {
		t.Fatalf("cleared, but not Codex's own effort, or the tools are missing: %v", p)
	}
	// Following Codex's own configuration, the session shows what that is.
	if got := shown(started); got != "gpt-fake-big high" {
		t.Fatalf("shown following codex: %q", got)
	}
}

// TestAgentEnabled: disabling a scanned coding agent hides it from model
// pickers (ListProviders), CLI (agent list & project list), and refuses new
// sessions until the owner re-enables it.
func TestAgentEnabled(t *testing.T) {
	unixOnly(t, "its fake codex is a shell script")
	if testing.Short() {
		t.Skip("e2e")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "threads")
	codex := filepath.Join(dir, "codex")
	os.WriteFile(codex, []byte(`#!/bin/sh
case "$1" in
--version) echo "codex-cli 0.164.0";;
login) echo "Logged in using ChatGPT";;
*) FAKE_CODEX_LOG="`+log+`" FAKE_CODEX_CONFIG='{"model":"gpt-fake-big","model_reasoning_effort":"high"}' exec "`+filepath.Join(binaries(t), "fakecodex")+`" "$@";;
esac
`), 0o755)
	w := newOwnerMac(t, []string{"HERMESH_CODEX_BIN=" + codex}, &localv1.GrantSpec{Agents: []string{"codex"}})
	ctx := context.Background()
	status := func() (string, *machinev1.AgentStatus) {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil || len(res.Machines) == 0 {
			return "", nil
		}
		for _, a := range res.Machines[0].Status.GetAgents() {
			if a.Name == "codex" {
				return res.Machines[0].MachineId, a
			}
		}
		return res.Machines[0].MachineId, nil
	}
	eventually(t, 30*time.Second, "codex checked", func() bool { _, a := status(); return a.GetLoggedIn() })
	machineID, a := status()
	if a.GetDisabled() {
		t.Fatal("newly scanned provider should be enabled by default")
	}

	hasProvider := func(name string) bool {
		res, err := w.app.sessions.ListProviders(ctx, &sessionv1.ListProvidersRequest{MachineId: machineID, Refresh: true})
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
	cliAgentCount := func() int {
		var listed struct {
			Agents []struct{ Agent string }
		}
		r := w.cli(30*time.Second, "agent", "list", "--agent", "codex", "-o", "json")
		if r.code != 0 || json.Unmarshal([]byte(r.stdout), &listed) != nil {
			t.Fatalf("agent list: %+v", r)
		}
		return len(listed.Agents)
	}
	cliProjectState := func() (int, string) {
		var listed struct {
			Projects []struct {
				Agents []struct{ Name string }
				State  string
			}
		}
		r := w.cli(30*time.Second, "project", "list", "-o", "json")
		if r.code != 0 || json.Unmarshal([]byte(r.stdout), &listed) != nil || len(listed.Projects) == 0 {
			t.Fatalf("project list: %+v", r)
		}
		return len(listed.Projects[0].Agents), listed.Projects[0].State
	}

	if !hasProvider("codex") || cliAgentCount() != 1 {
		t.Fatalf("codex should be visible before disabling: provider=%v cli=%d", hasProvider("codex"), cliAgentCount())
	}
	if n, st := cliProjectState(); n != 1 || st != "ready" {
		t.Fatalf("project list before disable: agents=%d state=%q", n, st)
	}

	// Disable codex via LocalService.SetAgentEnabled.
	if _, err := w.app.client.SetAgentEnabled(ctx, &localv1.SetAgentEnabledRequest{
		MachineId: machineID,
		Agent:     "codex",
		Enabled:   false,
	}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 15*time.Second, "codex disabled in owner status", func() bool { _, a := status(); return a.GetDisabled() })
	if hasProvider("codex") {
		t.Fatal("disabled codex still listed in SessionService.ListProviders")
	}
	if n := cliAgentCount(); n != 0 {
		t.Fatalf("disabled codex still listed in CLI agent list: %d", n)
	}
	if n, st := cliProjectState(); n != 0 || st != "no_agent" {
		t.Fatalf("project list after disable: agents=%d state=%q, want 0 / no_agent", n, st)
	}
	if _, r := w.startSession(30*time.Second, "--agent", "codex", "--prompt", "hi"); r.code == 0 {
		t.Fatalf("startSession succeeded on disabled codex: %+v", r)
	}

	// Re-enable codex and verify everything recovers.
	if _, err := w.app.client.SetAgentEnabled(ctx, &localv1.SetAgentEnabledRequest{
		MachineId: machineID,
		Agent:     "codex",
		Enabled:   true,
	}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 15*time.Second, "codex re-enabled in owner status", func() bool { _, a := status(); return a != nil && !a.GetDisabled() })
	if !hasProvider("codex") || cliAgentCount() != 1 {
		t.Fatalf("codex not restored after re-enable: provider=%v cli=%d", hasProvider("codex"), cliAgentCount())
	}
	if n, st := cliProjectState(); n != 1 || st != "ready" {
		t.Fatalf("project list after re-enable: agents=%d state=%q, want 1 / ready", n, st)
	}
	if s, r := w.startSession(60*time.Second, "--agent", "codex", "--prompt", "hi", "--wait"); r.code != 0 || s.Status != "idle" {
		t.Fatalf("startSession after re-enable: code=%d status=%q stdout=%s stderr=%s", r.code, s.Status, r.stdout, r.stderr)
	}
}
