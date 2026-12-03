package machine

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/internal/netproxy"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	rtacp "github.com/hermeshai/hermesh/internal/runtime/acp"
	rtclaude "github.com/hermeshai/hermesh/internal/runtime/claude"
	rtcodex "github.com/hermeshai/hermesh/internal/runtime/codex"
	"github.com/hermeshai/hermesh/internal/shellenv"
)

const (
	kNetworkProxy = "network_proxy"
	kAgentProxy   = "agent_proxy/"
)

func (n *Machine) loadNetworkProxy() {
	var def *netproxy.StoredConfig
	if raw, _ := n.st.Get(kNetworkProxy); len(raw) > 0 {
		var sc netproxy.StoredConfig
		if json.Unmarshal(raw, &sc) == nil {
			def = &sc
		}
	}
	overrides := map[string]*netproxy.StoredConfig{}
	for _, a := range append(AgentNames(), "fake") {
		if raw, _ := n.st.Get(kAgentProxy + a); len(raw) > 0 {
			var sc netproxy.StoredConfig
			if json.Unmarshal(raw, &sc) == nil {
				overrides[a] = &sc
			}
		}
	}
	n.proxy.Load(def, overrides)
}

func (n *Machine) workloadEnviron() []string {
	if n.proxy == nil {
		return shellenv.Environ()
	}
	return n.proxy.ApplyEnv(shellenv.Environ(), "")
}

func (n *Machine) probeEnvFor(agent string) []string {
	base := rt.ProbeEnv(providerPath(n.cfg.DataDir))
	if n.proxy == nil {
		return base
	}
	return n.proxy.ApplyEnv(base, agent)
}

func (n *Machine) bindDiscovererProxy() {
	for name, d := range n.cfg.Discoverers {
		agent := name
		switch x := d.(type) {
		case *rtclaude.Driver:
			if x.BaseEnv == nil {
				x.BaseEnv = func() []string { return n.probeEnvFor(agent) }
			}
		case *rtcodex.Driver:
			if x.BaseEnv == nil {
				x.BaseEnv = func() []string { return n.probeEnvFor(agent) }
			}
		case *rtacp.Provider:
			if x.BaseEnv == nil {
				x.BaseEnv = func() []string { return n.probeEnvFor(agent) }
			}
		}
	}
}

func (n *Machine) bindRuntimeDriverProxy(drivers map[string]rt.Driver) {
	for _, d := range drivers {
		switch x := d.(type) {
		case *rtclaude.Driver:
			if x.BaseEnv == nil {
				x.BaseEnv = func() []string { return n.probeEnvFor("claude") }
			}
		case *rtcodex.Driver:
			if x.BaseEnv == nil {
				x.BaseEnv = func() []string { return n.probeEnvFor("codex") }
			}
		case *rtacp.Driver:
			if x.BaseEnv == nil {
				x.BaseEnv = func(agent string) []string { return n.probeEnvFor(agent) }
			}
		}
	}
}

func (n *Machine) setNetworkProxy(req *identityv1.SetNetworkProxy) error {
	if req == nil {
		return errors.New("missing proxy configuration")
	}
	agent := strings.TrimSpace(req.Agent)
	if agent != "" {
		valid := slices.Contains(AgentNames(), agent) || (agent == "fake" && (n.cfg.Discoverers["fake"] != nil || n.cfg.Drivers["fake"] != nil))
		if !valid {
			return errors.New("not a coding agent")
		}
	}

	saved, err := n.proxy.Update(agent, req.Config)
	if err != nil {
		return err
	}

	key := kNetworkProxy
	if agent != "" {
		key = kAgentProxy + agent
	}
	if saved == nil {
		err = n.st.Delete(key)
	} else {
		raw, mErr := json.Marshal(saved)
		if mErr != nil {
			return mErr
		}
		err = n.st.Set(key, raw)
	}
	if err != nil {
		return err
	}

	// Reap idle warm provider sessions affected by this proxy change so their
	// next turn seamlessly resumes with the updated proxy environment; active
	// turns and background tasks continue uninterrupted and retire once idle.
	if n.sessions != nil {
		sup := n.sessions.Supervisor()
		sup.ReapIdleMatching(func(e *rt.LeaseEntry) bool {
			if e.DriverKind == "her" {
				return false
			}
			if agent != "" {
				return e.InstanceID == agent
			}
			return !n.proxy.HasOverride(e.InstanceID)
		})
		n.scheduleRetiredBridgeDrain(sup)
		if agent != "" {
			n.sessions.Catalog().Invalidate(agent)
		} else {
			n.sessions.InvalidateCatalog()
		}
	} else {
		n.proxy.CloseRetiredBridges()
	}

	if agent == "" && n.her != nil {
		n.her.RefreshEnv()
	}

	n.recheckProxyAffectedAgents(agent)
	n.notifyStateChanged()
	n.kickStatus()
	return nil
}

func (n *Machine) scheduleRetiredBridgeDrain(sup *rt.Supervisor) {
	if sup == nil || !sup.HasRetiring() {
		n.proxy.CloseRetiredBridges()
		return
	}
	if !n.proxyDraining.CompareAndSwap(false, true) {
		return
	}
	go func() {
		t := time.NewTicker(200 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-sup.Done():
				n.proxyDraining.Store(false)
				return
			case now := <-t.C:
				sup.ReapIdle(now)
				if !sup.HasRetiring() {
					n.proxy.CloseRetiredBridges()
					n.proxyDraining.Store(false)
					if sup.HasRetiring() && n.proxyDraining.CompareAndSwap(false, true) {
						continue
					}
					return
				}
			}
		}
	}()
}

func (n *Machine) recheckProxyAffectedAgents(agent string) {
	if agent != "" {
		if p := n.cfg.Discoverers[agent]; p != nil {
			if rc, ok := p.(interface{ ResetCache() }); ok {
				rc.ResetCache()
			}
			go func() {
				info := p.Discover(context.Background())
				n.setAgentInfo(agent, info)
			}()
		}
		return
	}
	for name, p := range n.cfg.Discoverers {
		if n.proxy.HasOverride(name) {
			continue
		}
		if rc, ok := p.(interface{ ResetCache() }); ok {
			rc.ResetCache()
		}
		go func(agentName string, disc AgentDiscoverer) {
			info := disc.Discover(context.Background())
			n.setAgentInfo(agentName, info)
		}(name, p)
	}
}

// TestNetworkProxy probes outbound connectivity through a draft or system proxy
// configuration on this machine without mutating persisted state.
func (n *Machine) TestNetworkProxy(ctx context.Context, agent string, cfg *identityv1.NetworkProxyConfig) (*machinev1.TestNetworkProxyResponse, error) {
	agent = strings.TrimSpace(agent)
	if agent != "" {
		valid := slices.Contains(AgentNames(), agent) || (agent == "fake" && (n.cfg.Discoverers["fake"] != nil || n.cfg.Drivers["fake"] != nil))
		if !valid {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("not a coding agent"))
		}
	}
	res, err := n.proxy.Test(ctx, agent, cfg, shellenv.Environ())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	return res, nil
}

// ResolveTerminalProxyEnv returns the exact environment delta for running an
// interactive provider login in the local user's Terminal.
func (n *Machine) ResolveTerminalProxyEnv(agent string) (map[string]string, []string) {
	return n.proxy.TerminalDelta(shellenv.Environ(), strings.TrimSpace(agent))
}

// SetProxyProbeTarget overrides the connectivity probe URL for deterministic tests.
func (n *Machine) SetProxyProbeTarget(targetURL string, tlsCfg *tls.Config) {
	if n.proxy != nil {
		n.proxy.SetProbeTarget(targetURL, tlsCfg)
	}
}

func formatProxyDiagnostic(st *machinev1.NetworkProxyStatus) string {
	if st == nil {
		return "system"
	}
	switch st.Mode {
	case identityv1.ProxyMode_PROXY_MODE_DIRECT:
		return "direct"
	case identityv1.ProxyMode_PROXY_MODE_CUSTOM:
		auth := ""
		if st.Username != "" {
			auth = " (auth)"
		}
		return fmt.Sprintf("custom %s%s", st.Url, auth)
	default:
		if st.DetectedSystemUrl != "" {
			return fmt.Sprintf("system (%s)", st.DetectedSystemUrl)
		}
		return "system (direct)"
	}
}
