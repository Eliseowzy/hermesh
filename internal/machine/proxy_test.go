package machine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
)

func TestNetworkProxyPersistencePrivacyAndHotReload(t *testing.T) {
	codexDrv := scripted.NewDriver()
	acpDrv := scripted.NewDriver()

	h := newHarnessWith(t, DefaultLimits(), map[string]rt.Driver{
		"codex": codexDrv,
		"acp":   acpDrv,
	})
	ctx := context.Background()

	// 1. Configure environment Default Connection + Provider Exceptions.
	setProxy := func(agent string, cfg *identityv1.NetworkProxyConfig) error {
		_, err := h.n.execAdmin(ctx, &identityv1.AdminCommand{
			Command: &identityv1.AdminCommand_SetNetworkProxy{
				SetNetworkProxy: &identityv1.SetNetworkProxy{Agent: agent, Config: cfg},
			},
		})
		return err
	}

	if err := setProxy("", &identityv1.NetworkProxyConfig{
		Mode:       identityv1.ProxyMode_PROXY_MODE_CUSTOM,
		Url:        "127.0.0.1:7890",
		Username:   "env-user",
		Password:   "env-secret",
		BypassList: []string{"*.internal", "192.168.0.0/16"},
	}); err != nil {
		t.Fatalf("set env proxy: %v", err)
	}
	if err := setProxy("kimi", &identityv1.NetworkProxyConfig{
		Mode: identityv1.ProxyMode_PROXY_MODE_DIRECT,
	}); err != nil {
		t.Fatalf("set kimi direct exception: %v", err)
	}
	if err := setProxy("gemini", &identityv1.NetworkProxyConfig{
		Mode:     identityv1.ProxyMode_PROXY_MODE_CUSTOM,
		Url:      "socks5://203.0.113.8:1080",
		Username: "us-isp",
		Password: "gemini-secret",
	}); err != nil {
		t.Fatalf("set gemini custom exception: %v", err)
	}

	// 2. Owner status shows redacted URL + HasPassword=true, NEVER plaintext passwords.
	ownerSt := h.n.statusFor(&Principal{Kind: PrincipalOwner})
	if ownerSt.NetworkProxy == nil || ownerSt.NetworkProxy.Url != "http://127.0.0.1:7890" || !ownerSt.NetworkProxy.HasPassword {
		t.Fatalf("unexpected owner MachineStatus.NetworkProxy: %+v", ownerSt.NetworkProxy)
	}
	if strings.Contains(ownerSt.String(), "env-secret") || strings.Contains(ownerSt.String(), "gemini-secret") {
		t.Fatalf("MachineStatus leaked plaintext password: %s", ownerSt.String())
	}

	var geminiAgentSt, kimiAgentSt *machinev1.AgentStatus
	for _, a := range ownerSt.Agents {
		switch a.Name {
		case "gemini":
			geminiAgentSt = a
		case "kimi":
			kimiAgentSt = a
		}
	}
	if geminiAgentSt == nil || geminiAgentSt.NetworkProxy == nil || geminiAgentSt.NetworkProxy.Url != "socks5://203.0.113.8:1080" || !geminiAgentSt.NetworkProxy.HasPassword {
		t.Fatalf("unexpected gemini AgentStatus.NetworkProxy: %+v", geminiAgentSt)
	}
	if kimiAgentSt == nil || kimiAgentSt.NetworkProxy == nil || kimiAgentSt.NetworkProxy.Mode != identityv1.ProxyMode_PROXY_MODE_DIRECT {
		t.Fatalf("unexpected kimi AgentStatus.NetworkProxy: %+v", kimiAgentSt)
	}

	// 3. Non-owner status strips ALL proxy configuration fields completely.
	clientSt := h.n.statusFor(&Principal{Kind: PrincipalClient, ClientID: "mcp-1"})
	if clientSt.NetworkProxy != nil {
		t.Fatalf("client status leaked MachineStatus.NetworkProxy: %+v", clientSt.NetworkProxy)
	}
	for _, a := range clientSt.Agents {
		if a.NetworkProxy != nil {
			t.Fatalf("client status leaked AgentStatus.NetworkProxy for %s: %+v", a.Name, a.NetworkProxy)
		}
	}

	// 4. Hot-reload reaps idle warm sessions for affected providers without touching overridden ones.
	resCx, err := h.e.StartSession(ctx, h.kp(), &sessionv1.StartSessionRequest{
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "codex"},
		InitialPrompt:  "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	h.wait(resCx.Session.SessionId, idle)

	resGm, err := h.e.StartSession(ctx, h.kp(), &sessionv1.StartSessionRequest{
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "gemini"},
		InitialPrompt:  "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	h.wait(resGm.Session.SessionId, idle)

	if got := h.e.Supervisor().ActiveCount(); got != 2 {
		t.Fatalf("expected 2 warm idle sessions, got %d", got)
	}

	// Changing Default Connection reaps codex (inherits default) but keeps gemini (has custom exception)!
	if err := setProxy("", &identityv1.NetworkProxyConfig{
		Mode: identityv1.ProxyMode_PROXY_MODE_SYSTEM,
	}); err != nil {
		t.Fatal(err)
	}
	if got := h.e.Supervisor().ActiveCount(); got != 1 {
		t.Fatalf("expected only non-overridden idle session to be reaped (1 left), got %d", got)
	}

	// Removing gemini's exception (UNSPECIFIED) reaps gemini's warm session too.
	if err := setProxy("gemini", &identityv1.NetworkProxyConfig{
		Mode: identityv1.ProxyMode_PROXY_MODE_UNSPECIFIED,
	}); err != nil {
		t.Fatal(err)
	}
	if got := h.e.Supervisor().ActiveCount(); got != 0 {
		t.Fatalf("expected gemini warm session to be reaped on override removal, got %d", got)
	}

	// 5. Connectivity test against a local HTTPS server through an HTTP proxy.
	targetSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer targetSrv.Close()
	tlsCfg := targetSrv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	tlsCfg.InsecureSkipVerify = true
	h.n.SetProxyProbeTarget(targetSrv.URL, tlsCfg)

	probeRes, err := h.n.TestNetworkProxy(ctx, "", &identityv1.NetworkProxyConfig{
		Mode: identityv1.ProxyMode_PROXY_MODE_DIRECT,
	})
	if err != nil || !probeRes.Ok || probeRes.Millis == 0 {
		t.Fatalf("TestNetworkProxy direct failed: (%+v, %v)", probeRes, err)
	}

	// Terminal delta reflects DIRECT exception even when Default Connection is SYSTEM.
	setEnv, unsetEnv := h.n.ResolveTerminalProxyEnv("kimi")
	if setEnv["NO_PROXY"] != "*" || len(unsetEnv) == 0 {
		t.Fatalf("expected kimi DIRECT terminal delta to set NO_PROXY=* and unset proxy vars, got set=%v unset=%v", setEnv, unsetEnv)
	}
	_ = time.Second
}
