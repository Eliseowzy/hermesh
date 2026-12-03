package netproxy

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/internal/shellenv"
	xproxy "golang.org/x/net/proxy"
)

const (
	defaultProbeURL = "https://cloudflare.com/cdn-cgi/trace"
	probeTimeout    = 8 * time.Second
)

type bridgeKey struct {
	scheme string
	addr   string
	user   string
	pass   string
	caFile string
}

type bridgeTarget struct {
	scheme string
	addr   string
	user   string
	pass   string
}

func (k bridgeKey) target() bridgeTarget {
	return bridgeTarget{
		scheme: k.scheme,
		addr:   k.addr,
		user:   k.user,
		pass:   k.pass,
	}
}

// Manager holds the active environment default proxy, per-provider exceptions,
// and on-demand SOCKS5-to-HTTP bridges for a single Machine instance.
type Manager struct {
	mu              sync.Mutex
	defaultCfg      *StoredConfig
	overrides       map[string]*StoredConfig
	bridges         map[bridgeKey]*Bridge
	retired         []*Bridge
	systemBridgeKey *bridgeKey

	probeURL string
	probeTLS *tls.Config
	closed   bool
}

func NewManager() *Manager {
	probeURL := defaultProbeURL
	if v := strings.TrimSpace(os.Getenv("HERMESH_TEST_PROXY_PROBE_URL")); v != "" {
		probeURL = v
	}
	return &Manager{
		overrides: make(map[string]*StoredConfig),
		bridges:   make(map[bridgeKey]*Bridge),
		probeURL:  probeURL,
	}
}

// SetProbeTarget overrides the connectivity probe endpoint (used by tests).
func (m *Manager) SetProbeTarget(targetURL string, tlsCfg *tls.Config) {
	m.mu.Lock()
	m.probeURL = targetURL
	m.probeTLS = tlsCfg
	m.mu.Unlock()
}

// Load initializes the manager from persisted records without validating again.
func (m *Manager) Load(defaultCfg *StoredConfig, overrides map[string]*StoredConfig) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.defaultCfg = defaultCfg.Clone()
	m.overrides = make(map[string]*StoredConfig, len(overrides))
	for k, v := range overrides {
		if v != nil {
			m.overrides[k] = v.Clone()
		}
	}
	m.reconcileBridgesLocked(nil)
}

// Update validates and applies a SetNetworkProxy change for either the
// environment default (agent == "") or a provider exception (agent != ""),
// returning the updated StoredConfig to persist (nil means delete key).
func (m *Manager) Update(agent string, in *identityv1.NetworkProxyConfig) (*StoredConfig, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	isOverride := agent != ""
	var prev *StoredConfig
	if isOverride {
		prev = m.overrides[agent]
	} else {
		prev = m.defaultCfg
	}

	next, err := ValidateAndMerge(in, prev, isOverride)
	if err != nil {
		return nil, err
	}

	if isOverride {
		if next == nil {
			delete(m.overrides, agent)
		} else {
			m.overrides[agent] = next
		}
	} else {
		m.defaultCfg = next
	}

	m.reconcileBridgesLocked(nil)
	return next.Clone(), nil
}

// Close shuts down all active and retired loopback SOCKS5 bridges.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	toClose := make([]*Bridge, 0, len(m.bridges)+len(m.retired))
	for k, br := range m.bridges {
		toClose = append(toClose, br)
		delete(m.bridges, k)
	}
	toClose = append(toClose, m.retired...)
	m.retired = nil
	m.mu.Unlock()

	for _, br := range toClose {
		_ = br.Close()
	}
}

// CloseRetiredBridges shuts down SOCKS5 bridges that are no longer referenced
// by any active proxy configuration, once in-flight sessions using them have retired.
func (m *Manager) CloseRetiredBridges() int {
	m.mu.Lock()
	toClose := m.retired
	m.retired = nil
	m.mu.Unlock()

	for _, br := range toClose {
		_ = br.Close()
	}
	return len(toClose)
}

// HasOverride reports whether agent currently has an explicit exception.
func (m *Manager) HasOverride(agent string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.overrides[agent]
	return ok
}

// EnvStatus returns the credential-redacted status for MachineStatus.network_proxy.
func (m *Manager) EnvStatus(baseEnv []string) *machinev1.NetworkProxyStatus {
	detected := DetectedSystemURL(baseEnv)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.defaultCfg.ToStatus(detected)
}

// AgentStatus returns the credential-redacted exception status for AgentStatus.network_proxy,
// or nil when the provider inherits the environment's Default Connection.
func (m *Manager) AgentStatus(agent string) *machinev1.NetworkProxyStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	ov := m.overrides[agent]
	if ov == nil {
		return nil
	}
	return ov.ToStatus("")
}

// Fingerprint returns a credential-safe cache key fragment representing the
// effective proxy configuration for agent (used by ACP model caching).
func (m *Manager) Fingerprint(baseEnv []string, agent string) string {
	env := m.ApplyEnv(baseEnv, agent)
	h := sha256.New()
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY", "NO_PROXY"} {
		h.Write([]byte(k + "=" + envValFold(env, k) + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// ApplyEnv synthesizes the child-process environment for agent (or environment
// workloads when agent == "") according to the resolution rule:
// Provider Exception > Default Connection.
func (m *Manager) ApplyEnv(baseEnv []string, agent string) []string {
	m.mu.Lock()
	eff := m.effectiveLocked(agent)
	switch eff.Mode {
	case identityv1.ProxyMode_PROXY_MODE_DIRECT:
		m.mu.Unlock()
		out := shellenv.WithoutFold(baseEnv, append(ProxyEnvVars, "NODE_USE_ENV_PROXY", "HERMESH_DISABLE_SYSTEM_PROXY")...)
		return append(out,
			"NO_PROXY=*",
			"no_proxy=*",
			"HERMESH_DISABLE_SYSTEM_PROXY=1",
		)

	case identityv1.ProxyMode_PROXY_MODE_CUSTOM:
		proxyURL, err := m.resolveCustomHTTPProxyLocked(eff, baseEnv)
		m.mu.Unlock()
		if err != nil {
			return append([]string(nil), baseEnv...)
		}
		noProxy := BuildNoProxyValue(eff.BypassList)
		out := shellenv.WithoutFold(baseEnv, append(ProxyEnvVars, "NODE_USE_ENV_PROXY", "HERMESH_DISABLE_SYSTEM_PROXY")...)
		return append(out,
			"HTTP_PROXY="+proxyURL,
			"http_proxy="+proxyURL,
			"HTTPS_PROXY="+proxyURL,
			"https_proxy="+proxyURL,
			"ALL_PROXY="+proxyURL,
			"all_proxy="+proxyURL,
			"NO_PROXY="+noProxy,
			"no_proxy="+noProxy,
			"NODE_USE_ENV_PROXY=1",
		)

	default: // PROXY_MODE_SYSTEM
		out := m.applySystemModeLocked(baseEnv)
		m.mu.Unlock()
		return out
	}
}

// TerminalDelta computes the exact set/unset proxy environment delta needed for
// running a local interactive login in Terminal.
func (m *Manager) TerminalDelta(baseEnv []string, agent string) (setEnv map[string]string, unsetEnv []string) {
	m.mu.Lock()
	eff := m.effectiveLocked(agent)
	m.mu.Unlock()

	if eff.Mode == identityv1.ProxyMode_PROXY_MODE_DIRECT {
		return map[string]string{
			"NO_PROXY": "*",
			"no_proxy": "*",
		}, []string{
			"HTTP_PROXY", "http_proxy",
			"HTTPS_PROXY", "https_proxy",
			"ALL_PROXY", "all_proxy",
			"NODE_USE_ENV_PROXY",
		}
	}

	applied := m.ApplyEnv(baseEnv, agent)
	setEnv = make(map[string]string)
	keys := append(append([]string(nil), ProxyEnvVars...), "NODE_USE_ENV_PROXY")
	for _, k := range keys {
		if v := envValExact(applied, k); v != "" {
			setEnv[k] = v
		}
	}
	if len(setEnv) == 0 {
		return nil, nil
	}
	return setEnv, nil
}

func (m *Manager) effectiveLocked(agent string) *StoredConfig {
	if agent != "" {
		if ov := m.overrides[agent]; ov != nil {
			return ov
		}
	}
	if m.defaultCfg != nil && m.defaultCfg.Mode != identityv1.ProxyMode_PROXY_MODE_UNSPECIFIED {
		return m.defaultCfg
	}
	return &StoredConfig{Mode: identityv1.ProxyMode_PROXY_MODE_SYSTEM}
}

func (m *Manager) resolveCustomHTTPProxyLocked(cfg *StoredConfig, baseEnv []string) (string, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return "", err
	}
	if bScheme := bridgeSchemeFor(u.Scheme); bScheme != "" {
		br, err := m.ensureBridgeLocked(bridgeKey{
			scheme: bScheme,
			addr:   u.Host,
			user:   cfg.Username,
			pass:   cfg.Password,
			caFile: caFileFromEnv(baseEnv),
		})
		if err != nil {
			return "", err
		}
		return br.HTTPURL(), nil
	}
	return BuildAuthenticatedURL(cfg.URL, cfg.Username, cfg.Password), nil
}

func (m *Manager) applySystemModeLocked(baseEnv []string) []string {
	out := append([]string(nil), baseEnv...)
	// If OS/shell configured a socks5:// or https:// URL in HTTP(S)_PROXY/ALL_PROXY
	// (e.g. macOS scutil with only SOCKS enabled, or an IP-literal HTTPS proxy
	// that crashes Node undici SNI), transparently bridge HTTP(S)_PROXY to a
	// local loopback HTTP CONNECT listener so Node and CLI runtimes work.
	bridgeRaw := ""
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY"} {
		v := envValFold(out, k)
		if needsLocalBridgeURL(v) {
			bridgeRaw = v
			break
		}
	}
	if bridgeRaw != "" && (needsLocalBridgeURL(envValFold(out, "HTTPS_PROXY")) || envValFold(out, "HTTPS_PROXY") == "") {
		if u, err := url.Parse(bridgeRaw); err == nil && u.Host != "" {
			if bScheme := bridgeSchemeFor(u.Scheme); bScheme != "" {
				user := ""
				pass := ""
				if u.User != nil {
					user = u.User.Username()
					pass, _ = u.User.Password()
				}
				addr := u.Host
				if _, _, sErr := net.SplitHostPort(addr); sErr != nil {
					defPort := "1080"
					if bScheme == "https" {
						defPort = "443"
					}
					addr = net.JoinHostPort(addr, defPort)
				}
				key := bridgeKey{
					scheme: bScheme,
					addr:   addr,
					user:   user,
					pass:   pass,
					caFile: caFileFromEnv(out),
				}
				if br, bErr := m.ensureBridgeLocked(key); bErr == nil {
					m.systemBridgeKey = &key
					httpURL := br.HTTPURL()
					var drop []string
					var add []string
					if needsLocalBridgeURL(envValFold(out, "HTTP_PROXY")) || envValFold(out, "HTTP_PROXY") == "" {
						drop = append(drop, "HTTP_PROXY", "http_proxy")
						add = append(add, "HTTP_PROXY="+httpURL, "http_proxy="+httpURL)
					}
					if needsLocalBridgeURL(envValFold(out, "HTTPS_PROXY")) || envValFold(out, "HTTPS_PROXY") == "" {
						drop = append(drop, "HTTPS_PROXY", "https_proxy")
						add = append(add, "HTTPS_PROXY="+httpURL, "https_proxy="+httpURL)
					}
					out = shellenv.WithoutFold(out, drop...)
					out = append(out, add...)
				}
			}
		}
	}
	if envValFold(out, "HTTPS_PROXY") != "" || envValFold(out, "HTTP_PROXY") != "" || envValFold(out, "ALL_PROXY") != "" {
		mergedNoProxy := ensureLoopbackNoProxy(envValFold(out, "NO_PROXY"))
		out = shellenv.WithoutFold(out, "NO_PROXY", "no_proxy")
		out = append(out, "NO_PROXY="+mergedNoProxy, "no_proxy="+mergedNoProxy)
		if envValFold(out, "HTTPS_PROXY") != "" || envValFold(out, "HTTP_PROXY") != "" {
			if envValFold(out, "NODE_USE_ENV_PROXY") == "" {
				out = append(out, "NODE_USE_ENV_PROXY=1")
			}
		}
	}
	return out
}

func ensureLoopbackNoProxy(raw string) string {
	var extra []string
	for _, part := range strings.Split(raw, ",") {
		if p := strings.TrimSpace(part); p != "" {
			extra = append(extra, p)
		}
	}
	return BuildNoProxyValue(extra)
}

func (m *Manager) ensureBridgeLocked(key bridgeKey) (*Bridge, error) {
	if m.closed {
		return nil, fmt.Errorf("proxy manager closed")
	}
	if br, ok := m.bridges[key]; ok {
		return br, nil
	}
	br, err := startBridge(key)
	if err != nil {
		return nil, err
	}
	m.bridges[key] = br
	return br, nil
}

func (m *Manager) reconcileBridgesLocked(keepExtra *bridgeKey) {
	needed := map[bridgeTarget]bool{}
	mark := func(cfg *StoredConfig) {
		if cfg == nil || cfg.Mode != identityv1.ProxyMode_PROXY_MODE_CUSTOM {
			return
		}
		u, err := url.Parse(cfg.URL)
		if err != nil {
			return
		}
		if bScheme := bridgeSchemeFor(u.Scheme); bScheme != "" {
			needed[bridgeTarget{scheme: bScheme, addr: u.Host, user: cfg.Username, pass: cfg.Password}] = true
		}
	}
	mark(m.defaultCfg)
	for _, ov := range m.overrides {
		mark(ov)
	}
	if m.systemBridgeKey != nil && (m.defaultCfg == nil || m.defaultCfg.Mode == identityv1.ProxyMode_PROXY_MODE_UNSPECIFIED || m.defaultCfg.Mode == identityv1.ProxyMode_PROXY_MODE_SYSTEM) {
		needed[m.systemBridgeKey.target()] = true
	}
	if keepExtra != nil {
		needed[keepExtra.target()] = true
	}
	for k, br := range m.bridges {
		if !needed[k.target()] {
			delete(m.bridges, k)
			m.retired = append(m.retired, br)
		}
	}
}

// Test probes outbound HTTPS connectivity through a draft or system proxy
// configuration without mutating persisted state.
func (m *Manager) Test(ctx context.Context, agent string, draft *identityv1.NetworkProxyConfig, baseEnv []string) (*machinev1.TestNetworkProxyResponse, error) {
	m.mu.Lock()
	var prev *StoredConfig
	if agent != "" {
		prev = m.overrides[agent]
	} else {
		prev = m.defaultCfg
	}
	probeURL := m.probeURL
	probeTLS := m.probeTLS
	m.mu.Unlock()

	mode := identityv1.ProxyMode_PROXY_MODE_SYSTEM
	if draft != nil && draft.Mode != identityv1.ProxyMode_PROXY_MODE_UNSPECIFIED {
		mode = draft.Mode
	}

	var tr *http.Transport
	label := "Direct"
	effTLS := tlsConfigWithCAFile(probeTLS, caFileFromEnv(baseEnv))

	switch mode {
	case identityv1.ProxyMode_PROXY_MODE_CUSTOM:
		resolved, err := ValidateAndMerge(draft, prev, false)
		if err != nil {
			return nil, err
		}
		t, desc, err := buildTestTransport(resolved.URL, resolved.Username, resolved.Password, effTLS)
		if err != nil {
			return nil, err
		}
		tr = t
		label = desc

	case identityv1.ProxyMode_PROXY_MODE_SYSTEM:
		rawSys := rawDetectedProxy(baseEnv)
		if rawSys != "" {
			cleanURL, embUser, embPass, err := ParseServerURL(rawSys)
			if err == nil {
				if t, desc, tErr := buildTestTransport(cleanURL, embUser, embPass, effTLS); tErr == nil {
					tr = t
					label = desc
				}
			}
		}
		if tr == nil {
			tr = &http.Transport{
				DisableKeepAlives:   true,
				TLSClientConfig:     effTLS,
				TLSHandshakeTimeout: 6 * time.Second,
			}
		}

	case identityv1.ProxyMode_PROXY_MODE_DIRECT:
		tr = &http.Transport{
			DisableKeepAlives:   true,
			TLSClientConfig:     effTLS,
			TLSHandshakeTimeout: 6 * time.Second,
		}

	default:
		return nil, fmt.Errorf("unsupported proxy mode %v", mode)
	}
	defer tr.CloseIdleConnections()

	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodHead, probeURL, nil)
	if err != nil {
		return nil, err
	}

	start := time.Now()
	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	ms := uint32(time.Since(start).Milliseconds())
	if ms == 0 {
		ms = 1
	}
	if err != nil {
		return &machinev1.TestNetworkProxyResponse{
			Ok:     false,
			Millis: ms,
			Detail: RedactString(err.Error()),
		}, nil
	}
	_ = resp.Body.Close()

	if resp.StatusCode == http.StatusProxyAuthRequired {
		return &machinev1.TestNetworkProxyResponse{
			Ok:     false,
			Millis: ms,
			Detail: "proxy authentication required (HTTP 407)",
		}, nil
	}
	return &machinev1.TestNetworkProxyResponse{
		Ok:     true,
		Millis: ms,
		Detail: fmt.Sprintf("%s · HTTP %d", label, resp.StatusCode),
	}, nil
}

func buildTestTransport(cleanURL, username, password string, tlsCfg *tls.Config) (*http.Transport, string, error) {
	u, err := url.Parse(cleanURL)
	if err != nil {
		return nil, "", err
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "socks5" || scheme == "socks5h" {
		var auth *xproxy.Auth
		if username != "" {
			auth = &xproxy.Auth{User: username, Password: password}
		}
		d, err := xproxy.SOCKS5("tcp", u.Host, auth, &net.Dialer{Timeout: 6 * time.Second})
		if err != nil {
			return nil, "", err
		}
		dialCtx := func(ctx context.Context, network, addr string) (net.Conn, error) {
			if cd, ok := d.(xproxy.ContextDialer); ok {
				return cd.DialContext(ctx, network, addr)
			}
			return d.Dial(network, addr)
		}
		return &http.Transport{
			DialContext:         dialCtx,
			DisableKeepAlives:   true,
			TLSClientConfig:     tlsCfg,
			TLSHandshakeTimeout: 6 * time.Second,
		}, "SOCKS5", nil
	}

	authURL, err := url.Parse(BuildAuthenticatedURL(cleanURL, username, password))
	if err != nil {
		return nil, "", err
	}
	return &http.Transport{
		Proxy:               http.ProxyURL(authURL),
		DisableKeepAlives:   true,
		TLSClientConfig:     tlsCfg,
		TLSHandshakeTimeout: 6 * time.Second,
	}, strings.ToUpper(scheme), nil
}

// DetectedSystemURL extracts the active proxy URL from baseEnv with credentials stripped.
func DetectedSystemURL(baseEnv []string) string {
	return RedactURL(rawDetectedProxy(baseEnv))
}

func rawDetectedProxy(baseEnv []string) string {
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY"} {
		if v := strings.TrimSpace(envValFold(baseEnv, k)); v != "" {
			return v
		}
	}
	return ""
}

func bridgeSchemeFor(rawScheme string) string {
	switch strings.ToLower(strings.TrimSpace(rawScheme)) {
	case "socks5", "socks5h":
		return "socks5"
	case "https":
		return "https"
	default:
		return ""
	}
}

func needsLocalBridgeURL(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(s, "socks5://") || strings.HasPrefix(s, "socks5h://") || strings.HasPrefix(s, "https://")
}

func caFileFromEnv(env []string) string {
	for _, k := range []string{"SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS"} {
		if v := strings.TrimSpace(envValFold(env, k)); v != "" {
			return v
		}
	}
	return ""
}

func envValFold(env []string, name string) string {
	lower := strings.ToLower(name)
	lowerVal, anyVal := "", ""
	hasLower := false
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if k == lower {
			lowerVal = v
			hasLower = true
		} else if strings.EqualFold(k, name) {
			anyVal = v
		}
	}
	if hasLower {
		return lowerVal
	}
	return anyVal
}

func envValExact(env []string, name string) string {
	val := ""
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok && k == name {
			val = v
		}
	}
	return val
}
