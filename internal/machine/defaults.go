package machine

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strings"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	rt "github.com/hermeshai/hermesh/internal/runtime"
)

type cachedAgentModels struct {
	models      []rt.Model
	own         rt.Settings
	protoModels []*machinev1.AgentModel
	protoOwn    *identityv1.AgentDefaults
}

func sameRTModel(a, b rt.Model) bool {
	return a.ID == b.ID && a.Name == b.Name && slices.Equal(a.Efforts, b.Efforts)
}

// A coding agent's defaults on this machine are what its sessions run with
// when the client starting one names no model: a setting from the owner's
// devices (AdminCommand.set_agent_defaults). They are passed per session;
// the agent's own configuration is never changed.

const (
	kAgentDefaults = "agent_defaults/"
	kAgentDisabled = "agent_disabled/"
)

var (
	modelRE  = regexp.MustCompile(`^[A-Za-z0-9._:/%~+@\[\]-]{0,160}$`)
	effortRE = regexp.MustCompile(`^[a-z]{0,16}$`)
)

func (n *Machine) loadDefaults() {
	for _, a := range AgentNames() {
		d := &identityv1.AgentDefaults{}
		if ok, _ := n.st.GetProto(kAgentDefaults+a, d); ok {
			n.defaults[a] = d
		}
	}
}

func (n *Machine) loadDisabled() {
	for _, a := range append(AgentNames(), "fake") {
		if b, _ := n.st.Get(kAgentDisabled + a); string(b) == "1" {
			n.disabled[a] = true
		}
	}
}

func (n *Machine) isAgentDisabled(agent string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.disabled[agent]
}

func (n *Machine) setAgentEnabled(agent string, enabled bool) error {
	valid := slices.Contains(AgentNames(), agent) || (agent == "fake" && (n.cfg.Discoverers["fake"] != nil || n.cfg.Drivers["fake"] != nil))
	if !valid {
		return errors.New("not a coding agent")
	}
	var err error
	if enabled {
		err = n.st.Delete(kAgentDisabled + agent)
	} else {
		err = n.st.Set(kAgentDisabled+agent, []byte("1"))
	}
	if err != nil {
		return err
	}
	n.mu.Lock()
	if enabled {
		delete(n.disabled, agent)
	} else {
		n.disabled[agent] = true
	}
	n.mu.Unlock()
	if n.sessions != nil {
		if err := n.sessions.SetProviderEnabled(agent, enabled); err != nil {
			return err
		}
	}
	n.notifyStateChanged()
	n.kickStatus()
	if n.her != nil {
		n.her.MeshChanged()
	}
	return nil
}

func (n *Machine) setAgentDefaults(d *identityv1.AgentDefaults) error {
	if _, ok := identityv1.AgentSpeed_name[int32(d.Speed)]; !ok {
		return errors.New("unknown speed")
	}
	switch {
	case !slices.Contains(AgentNames(), d.Agent):
		return errors.New("not a coding agent")
	case !modelRE.MatchString(d.Model):
		return errors.New("not a model name")
	case !effortRE.MatchString(d.Effort):
		return errors.New("not a reasoning effort")
	case d.Speed != identityv1.AgentSpeed_AGENT_SPEED_UNSPECIFIED && d.Agent != "codex":
		return errors.New("only Codex has a speed")
	}
	d = &identityv1.AgentDefaults{Agent: d.Agent, Model: d.Model, Effort: d.Effort, Speed: d.Speed}
	if err := n.st.SetProto(kAgentDefaults+d.Agent, d); err != nil {
		return err
	}
	n.mu.Lock()
	n.defaults[d.Agent] = d
	n.mu.Unlock()
	if n.sessions != nil {
		n.sessions.Catalog().Invalidate(d.Agent)
	}
	n.notifyStateChanged()
	return nil
}

// agentDefaults is what agent's sessions run with when the client names no
// model.
func (n *Machine) agentDefaults(agent string) rt.Settings {
	n.mu.Lock()
	defer n.mu.Unlock()
	d := n.defaults[agent]
	return rt.Settings{Model: d.GetModel(), Effort: d.GetEffort(), Speed: d.GetSpeed()}
}

// testAgentSelection builds the ModelSelection TestAgent runs with from this
// machine's configured AgentDefaults, leaving unset fields empty so the coding
// agent's own live configuration handles them.
func (n *Machine) testAgentSelection(agent string) *sessionv1.ModelSelection {
	n.mu.Lock()
	d := n.defaults[agent]
	info := n.infos[agent]
	n.mu.Unlock()
	if d == nil {
		return nil
	}
	var opts map[string]*sessionv1.OptionValue
	runs := cmp.Or(d.Model, info.Own.Model)
	if d.Effort != "" && takesEffort(info, runs, d.Effort) {
		opts = map[string]*sessionv1.OptionValue{
			"effort": {Kind: &sessionv1.OptionValue_StringValue{StringValue: d.Effort}},
		}
	}
	if d.Speed != identityv1.AgentSpeed_AGENT_SPEED_UNSPECIFIED {
		if opts == nil {
			opts = map[string]*sessionv1.OptionValue{}
		}
		speedStr := "standard"
		if d.Speed == identityv1.AgentSpeed_AGENT_SPEED_FAST {
			speedStr = "fast"
		}
		opts["speed"] = &sessionv1.OptionValue{Kind: &sessionv1.OptionValue_StringValue{StringValue: speedStr}}
		opts["fast_mode"] = &sessionv1.OptionValue{Kind: &sessionv1.OptionValue_BoolValue{BoolValue: d.Speed == identityv1.AgentSpeed_AGENT_SPEED_FAST}}
	}
	if d.Model == "" && len(opts) == 0 {
		return nil
	}
	return &sessionv1.ModelSelection{
		InstanceId: agent,
		Model:      d.Model,
		Options:    opts,
	}
}

// checkSettings refuses a model or reasoning effort the agent does not
// offer here, naming the ones it does. Only an agent that lists every model
// it takes (Codex) has its model checked; an effort must be one the model
// the session runs offers (runs: "" or unlisted, one any listed model does).
func checkSettings(agent string, i rt.Info, model, effort, runs string) error {
	if model != "" && i.AllModels && !slices.ContainsFunc(i.Models, func(m rt.Model) bool { return m.ID == model }) {
		var ids []string
		for _, m := range i.Models {
			ids = append(ids, m.ID)
		}
		return cerr(connect.CodeInvalidArgument, "%s on this machine has no model %q (one of: %s)", agent, model, strings.Join(ids, ", "))
	}
	if effort == "" {
		return nil
	}
	var efforts []string
	if k := slices.IndexFunc(i.Models, func(m rt.Model) bool { return m.ID == runs }); k >= 0 {
		efforts = i.Models[k].Efforts
	} else {
		for _, m := range i.Models {
			for _, e := range m.Efforts {
				if !slices.Contains(efforts, e) {
					efforts = append(efforts, e)
				}
			}
		}
	}
	switch {
	case len(efforts) == 0:
		return cerr(connect.CodeInvalidArgument, "%s on this machine takes no reasoning effort", agent)
	case !slices.Contains(efforts, effort) && runs != "":
		return cerr(connect.CodeInvalidArgument, "%s's model %s has no reasoning effort %q (one of: %s)", agent, runs, effort, strings.Join(efforts, ", "))
	case !slices.Contains(efforts, effort):
		return cerr(connect.CodeInvalidArgument, "%s has no reasoning effort %q (one of: %s)", agent, effort, strings.Join(efforts, ", "))
	}
	return nil
}

// takesEffort: the model listed by that id takes effort, or is not listed
// (what it takes is not known).
func takesEffort(i rt.Info, model, effort string) bool {
	k := slices.IndexFunc(i.Models, func(m rt.Model) bool { return m.ID == model })
	return effort == "" || k < 0 || slices.Contains(i.Models[k].Efforts, effort)
}

// agentModels fills in what a's status says of models: the ones it offers,
// this machine's defaults and the agent's own configuration. n.mu is held.
func (n *Machine) agentModels(a *machinev1.AgentStatus, i rt.Info) {
	c, ok := n.modelCache[a.Name]
	if !ok || c.own != i.Own || !slices.EqualFunc(c.models, i.Models, sameRTModel) {
		var pm []*machinev1.AgentModel
		if len(i.Models) > 0 {
			pm = make([]*machinev1.AgentModel, len(i.Models))
			for idx, m := range i.Models {
				pm[idx] = &machinev1.AgentModel{Id: m.ID, Name: m.Name, Efforts: slices.Clone(m.Efforts)}
			}
		}
		var own *identityv1.AgentDefaults
		if i.Own != (rt.Settings{}) {
			own = &identityv1.AgentDefaults{Agent: a.Name, Model: i.Own.Model, Effort: i.Own.Effort, Speed: i.Own.Speed}
		}
		c = cachedAgentModels{
			models:      slices.Clone(i.Models),
			own:         i.Own,
			protoModels: pm,
			protoOwn:    own,
		}
		if n.modelCache == nil {
			n.modelCache = map[string]cachedAgentModels{}
		}
		n.modelCache[a.Name] = c
	}
	a.Models = c.protoModels
	a.Defaults = n.defaults[a.Name]
	a.Own = c.protoOwn
	a.ModelsState = i.ModelsState
	if !i.ModelsAt.IsZero() {
		a.ModelsObservedAtUnixMs = i.ModelsAt.UnixMilli()
	}
}
