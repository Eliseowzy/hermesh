package e2e

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
)

type e2eHTTPProxy struct {
	user string
	pass string
	dest string

	mu   sync.Mutex
	hits map[string]int
}

func startE2EHTTPProxy(t *testing.T, user, pass, upstreamAddr string) (string, *e2eHTTPProxy) {
	t.Helper()
	p := &e2eHTTPProxy{
		user: user,
		pass: pass,
		dest: upstreamAddr,
		hits: make(map[string]int),
	}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != wantAuth {
			w.Header().Set("Proxy-Authenticate", `Basic realm="e2e"`)
			http.Error(w, "proxy auth required", http.StatusProxyAuthRequired)
			return
		}
		p.mu.Lock()
		p.hits[r.URL.Path]++
		p.mu.Unlock()

		outReq, err := http.NewRequestWithContext(r.Context(), r.Method, "http://"+p.dest+r.URL.RequestURI(), r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		resp, err := http.DefaultTransport.RoundTrip(outReq)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, vv := range resp.Header {
			for _, v := range vv {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String(), p
}

func (p *e2eHTTPProxy) hitCount(path string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hits[path]
}

type e2eSOCKS5Proxy struct {
	mu      sync.Mutex
	domains []string
}

func startE2ESOCKS5Proxy(t *testing.T, user, pass, upstreamAddr string) (string, *e2eSOCKS5Proxy) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	s := &e2eSOCKS5Proxy{}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				hdr := make([]byte, 2)
				if _, err := io.ReadFull(conn, hdr); err != nil || hdr[0] != 0x05 {
					return
				}
				methods := make([]byte, int(hdr[1]))
				if _, err := io.ReadFull(conn, methods); err != nil {
					return
				}
				_, _ = conn.Write([]byte{0x05, 0x02}) // RFC 1929 username/password

				ver := make([]byte, 2)
				if _, err := io.ReadFull(conn, ver); err != nil || ver[0] != 0x01 {
					return
				}
				uBuf := make([]byte, int(ver[1]))
				if _, err := io.ReadFull(conn, uBuf); err != nil {
					return
				}
				pLen := make([]byte, 1)
				if _, err := io.ReadFull(conn, pLen); err != nil {
					return
				}
				pBuf := make([]byte, int(pLen[0]))
				if _, err := io.ReadFull(conn, pBuf); err != nil {
					return
				}
				if string(uBuf) != user || string(pBuf) != pass {
					_, _ = conn.Write([]byte{0x01, 0x01})
					return
				}
				_, _ = conn.Write([]byte{0x01, 0x00})

				req := make([]byte, 4)
				if _, err := io.ReadFull(conn, req); err != nil || req[0] != 0x05 || req[1] != 0x01 {
					return
				}
				if req[3] != 0x03 { // Require remote DNS domain frame (ATYP=0x03)
					_, _ = conn.Write([]byte{0x05, 0x08, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				dLen := make([]byte, 1)
				if _, err := io.ReadFull(conn, dLen); err != nil {
					return
				}
				dom := make([]byte, int(dLen[0]))
				if _, err := io.ReadFull(conn, dom); err != nil {
					return
				}
				portBytes := make([]byte, 2)
				if _, err := io.ReadFull(conn, portBytes); err != nil {
					return
				}
				_ = binary.BigEndian.Uint16(portBytes)

				domain := string(dom)
				s.mu.Lock()
				s.domains = append(s.domains, domain)
				s.mu.Unlock()

				if domain != "api.proxy-e2e.invalid" {
					_, _ = conn.Write([]byte{0x05, 0x04, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				up, err := net.DialTimeout("tcp", upstreamAddr, 5*time.Second)
				if err != nil {
					_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				defer up.Close()
				_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})

				done := make(chan struct{}, 2)
				go func() { _, _ = io.Copy(up, conn); done <- struct{}{} }()
				go func() { _, _ = io.Copy(conn, up); done <- struct{}{} }()
				<-done
			}(c)
		}
	}()
	return ln.Addr().String(), s
}

func (s *e2eSOCKS5Proxy) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.domains)
}

type netcheckRecord struct {
	Agent      string `json:"agent"`
	HTTPProxy  string `json:"http_proxy"`
	HTTPSProxy string `json:"https_proxy"`
	NoProxy    string `json:"no_proxy"`
	NodeEnv    string `json:"node_env"`
	Status     int    `json:"status"`
	Error      string `json:"error"`
}

func buildNetcheckHelper(t *testing.T, dir string) string {
	t.Helper()
	src := filepath.Join(dir, "netcheck.go")
	bin := filepath.Join(dir, "netcheck")
	code := `package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

func main() {
	agent := os.Args[1]
	logFile := os.Args[2]
	hp := os.Getenv("HTTP_PROXY")
	rec := map[string]any{
		"agent":       agent,
		"http_proxy":  hp,
		"https_proxy": os.Getenv("HTTPS_PROXY"),
		"no_proxy":    os.Getenv("NO_PROXY"),
		"node_env":    os.Getenv("NODE_USE_ENV_PROXY"),
	}

	tr := &http.Transport{DisableKeepAlives: true}
	if hp != "" {
		u, err := url.Parse(hp)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			rec["error"] = fmt.Sprintf("unsupported HTTP_PROXY scheme: %q", hp)
			write(logFile, rec)
			return
		}
		tr.Proxy = http.ProxyURL(u)
	}
	client := &http.Client{Transport: tr, Timeout: 4 * time.Second}
	resp, err := client.Get("http://api.proxy-e2e.invalid/agent/" + strings.TrimSpace(agent))
	if err != nil {
		rec["error"] = err.Error()
	} else {
		rec["status"] = resp.StatusCode
		_ = resp.Body.Close()
	}
	write(logFile, rec)
}

func write(path string, v any) {
	b, _ := json.Marshal(v)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}
`
	if err := os.WriteFile(src, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-o", bin, src).CombinedOutput(); err != nil {
		t.Fatalf("build netcheck: %v\n%s", err, out)
	}
	return bin
}

// TestNetworkProxyRoutingAndPrecedence verifies end-to-end outbound network proxy
// configuration on a real hermeshd + Owner + CLI setup:
//   - TestNetworkProxy connectivity probing (407 rejection + HTTP & SOCKS5 success)
//   - Environment Default Connection routing child provider sessions through an
//     authenticated HTTP proxy + password redaction & keep_password preservation
//   - Provider Exceptions (SOCKS5 -> local HTTP bridge with remote DNS & ephemeral
//     token isolation, plus Always Direct) reaping idle warm processes and
//     overriding Default Connection across mode switches.
func TestNetworkProxyRoutingAndPrecedence(t *testing.T) {
	unixOnly(t, "uses POSIX wrapper scripts for fake providers")
	if testing.Short() {
		t.Skip("e2e")
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok:" + r.URL.Path))
	}))
	defer upstream.Close()
	upstreamAddr := upstream.Listener.Addr().String()

	httpProxyAddr, httpProxy := startE2EHTTPProxy(t, "env-user", "env-secret", upstreamAddr)
	socksProxyAddr, socksProxy := startE2ESOCKS5Proxy(t, "socks-user", "socks-secret", upstreamAddr)

	dir := t.TempDir()
	netcheck := buildNetcheckHelper(t, dir)
	checkLog := filepath.Join(dir, "netcheck.jsonl")
	bins := binaries(t)

	codexScript := filepath.Join(dir, "codex")
	if err := os.WriteFile(codexScript, []byte(fmt.Sprintf(`#!/bin/sh
case "$1" in
--version) echo "codex-cli 0.164.0";;
login) echo "Logged in using ChatGPT";;
*)
  %q codex %q
  exec %q "$@"
  ;;
esac
`, netcheck, checkLog, filepath.Join(bins, "fakecodex"))), 0o755); err != nil {
		t.Fatal(err)
	}

	deepseekScript := filepath.Join(dir, "deepseek-cli")
	if err := os.WriteFile(deepseekScript, []byte(fmt.Sprintf(`#!/bin/sh
case "$1" in
--version) exec %q "$@";;
*)
  %q deepseek %q
  exec %q "$@"
  ;;
esac
`, filepath.Join(bins, "fakeacp"), netcheck, checkLog, filepath.Join(bins, "fakeacp"))), 0o755); err != nil {
		t.Fatal(err)
	}

	w := newOwnerMac(
		t,
		append(isolateAgentsEnv(dir, "codex", "deepseek"),
			"HERMESH_CODEX_BIN="+codexScript,
			"HERMESH_DEEPSEEK_BIN="+deepseekScript,
			"FAKE_ACP_STATE="+filepath.Join(dir, "fakeacp"),
			"HERMESH_TEST_PROXY_PROBE_URL=http://api.proxy-e2e.invalid/probe",
		),
		&localv1.GrantSpec{Agents: []string{"codex", "deepseek"}},
	)
	ctx := context.Background()

	var machineID string
	eventually(t, 30*time.Second, "codex and deepseek discovered", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil || len(res.Machines) == 0 {
			return false
		}
		machineID = res.Machines[0].MachineId
		var codexOK, deepseekOK bool
		for _, a := range res.Machines[0].Status.GetAgents() {
			if a.Name == "codex" && a.Available && a.LoggedIn {
				codexOK = true
			}
			if a.Name == "deepseek" && a.Available {
				deepseekOK = true
			}
		}
		return codexOK && deepseekOK
	})

	readRecords := func() []netcheckRecord {
		t.Helper()
		b, err := os.ReadFile(checkLog)
		if err != nil {
			return nil
		}
		var out []netcheckRecord
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if line == "" {
				continue
			}
			var r netcheckRecord
			if err := json.Unmarshal([]byte(line), &r); err != nil {
				t.Fatalf("parse netcheck line %q: %v", line, err)
			}
			out = append(out, r)
		}
		return out
	}

	latestFor := func(agent string) netcheckRecord {
		t.Helper()
		recs := readRecords()
		for i := len(recs) - 1; i >= 0; i-- {
			if recs[i].Agent == agent {
				return recs[i]
			}
		}
		t.Fatalf("no netcheck record for %s in %+v", agent, recs)
		return netcheckRecord{}
	}

	// 1. TestNetworkProxy validates credentials and reaches api.proxy-e2e.invalid over both HTTP and SOCKS5.
	badProbe, err := w.app.client.TestNetworkProxy(ctx, &localv1.TestNetworkProxyRequest{
		MachineId: machineID,
		Config: &identityv1.NetworkProxyConfig{
			Mode:     identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:      "http://" + httpProxyAddr,
			Username: "env-user",
			Password: "wrong-password",
		},
	})
	if err != nil || badProbe.GetOk() {
		t.Fatalf("expected 407 probe failure, got resp=%+v err=%v", badProbe, err)
	}

	okHTTP, err := w.app.client.TestNetworkProxy(ctx, &localv1.TestNetworkProxyRequest{
		MachineId: machineID,
		Config: &identityv1.NetworkProxyConfig{
			Mode:     identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:      httpProxyAddr, // bare host:port normalized to http://
			Username: "env-user",
			Password: "env-secret",
		},
	})
	if err != nil || !okHTTP.GetOk() || okHTTP.GetMillis() == 0 {
		t.Fatalf("expected HTTP proxy probe success, got resp=%+v err=%v", okHTTP, err)
	}

	okSOCKS, err := w.app.client.TestNetworkProxy(ctx, &localv1.TestNetworkProxyRequest{
		MachineId: machineID,
		Agent:     "codex",
		Config: &identityv1.NetworkProxyConfig{
			Mode:     identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:      "socks5://" + socksProxyAddr,
			Username: "socks-user",
			Password: "socks-secret",
		},
	})
	if err != nil || !okSOCKS.GetOk() || socksProxy.count() == 0 {
		t.Fatalf("expected SOCKS5 proxy probe success with remote DNS, got resp=%+v err=%v socksCount=%d", okSOCKS, err, socksProxy.count())
	}

	// 2. Configure Environment Default Connection to the authenticated HTTP proxy.
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Config: &identityv1.NetworkProxyConfig{
			Mode:       identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:        httpProxyAddr,
			Username:   "env-user",
			Password:   "env-secret",
			BypassList: []string{"*.corp.internal"},
		},
	}); err != nil {
		t.Fatalf("SetNetworkProxy default: %v", err)
	}

	// Update bypass_list with keep_password=true and empty password; stored password must be preserved.
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Config: &identityv1.NetworkProxyConfig{
			Mode:         identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:          "http://" + httpProxyAddr,
			Username:     "env-user",
			KeepPassword: true,
			BypassList:   []string{"*.corp.internal", "10.0.0.0/8"},
		},
	}); err != nil {
		t.Fatalf("SetNetworkProxy keep_password: %v", err)
	}

	eventually(t, 10*time.Second, "default proxy status reflected with redacted password", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil || len(res.Machines) == 0 {
			return false
		}
		np := res.Machines[0].Status.GetNetworkProxy()
		return np.GetMode() == identityv1.ProxyMode_PROXY_MODE_CUSTOM &&
			np.GetUrl() == "http://"+httpProxyAddr &&
			np.GetUsername() == "env-user" &&
			np.GetHasPassword() &&
			len(np.GetBypassList()) == 2
	})

	// Both codex and deepseek sessions inherit the Environment Default HTTP proxy.
	if s, r := w.startSession(60*time.Second, "--agent", "codex", "--prompt", "hi", "--wait"); r.code != 0 || s.Status != "idle" {
		t.Fatalf("codex session under default proxy: %+v", r)
	}
	codexRec1 := latestFor("codex")
	if codexRec1.Status != 200 || httpProxy.hitCount("/agent/codex") == 0 || codexRec1.NodeEnv != "1" || !strings.Contains(codexRec1.NoProxy, ".corp.internal") {
		t.Fatalf("codex did not route through default HTTP proxy: %+v", codexRec1)
	}

	if s, r := w.startSession(60*time.Second, "--agent", "deepseek", "--prompt", "say ok", "--wait"); r.code != 0 || s.Status != "idle" {
		t.Fatalf("deepseek session under default proxy: %+v", r)
	}
	dsRec1 := latestFor("deepseek")
	if dsRec1.Status != 200 || httpProxy.hitCount("/agent/deepseek") == 0 {
		t.Fatalf("deepseek did not route through default HTTP proxy: %+v", dsRec1)
	}

	// 3. Configure Provider Exceptions:
	//    - codex -> authenticated SOCKS5 proxy (exercising local HTTP->SOCKS5 bridge + warm process reap)
	//    - deepseek -> Always Direct (bypassing the environment HTTP proxy)
	socksBefore := socksProxy.count()
	httpCodexBefore := httpProxy.hitCount("/agent/codex")
	httpDeepseekBefore := httpProxy.hitCount("/agent/deepseek")

	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Agent:     "codex",
		Config: &identityv1.NetworkProxyConfig{
			Mode:     identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:      "socks5://" + socksProxyAddr,
			Username: "socks-user",
			Password: "socks-secret",
		},
	}); err != nil {
		t.Fatalf("SetNetworkProxy codex SOCKS5: %v", err)
	}

	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Agent:     "deepseek",
		Config: &identityv1.NetworkProxyConfig{
			Mode: identityv1.ProxyMode_PROXY_MODE_DIRECT,
		},
	}); err != nil {
		t.Fatalf("SetNetworkProxy deepseek DIRECT: %v", err)
	}

	eventually(t, 10*time.Second, "provider exceptions reflected on AgentStatus", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil || len(res.Machines) == 0 {
			return false
		}
		var gotCodex, gotDeepseek *machinev1.NetworkProxyStatus
		for _, a := range res.Machines[0].Status.GetAgents() {
			if a.Name == "codex" {
				gotCodex = a.GetNetworkProxy()
			}
			if a.Name == "deepseek" {
				gotDeepseek = a.GetNetworkProxy()
			}
		}
		return gotCodex.GetMode() == identityv1.ProxyMode_PROXY_MODE_CUSTOM &&
			gotCodex.GetHasPassword() &&
			gotDeepseek.GetMode() == identityv1.ProxyMode_PROXY_MODE_DIRECT
	})

	if s, r := w.startSession(60*time.Second, "--agent", "codex", "--prompt", "second", "--wait"); r.code != 0 || s.Status != "idle" {
		t.Fatalf("codex session under SOCKS5 override: %+v", r)
	}
	codexRec2 := latestFor("codex")
	if codexRec2.Status != 200 || socksProxy.count() <= socksBefore || httpProxy.hitCount("/agent/codex") != httpCodexBefore {
		t.Fatalf("codex did not switch from HTTP proxy to SOCKS5 bridge: rec=%+v socks=%d->%d http=%d->%d",
			codexRec2, socksBefore, socksProxy.count(), httpCodexBefore, httpProxy.hitCount("/agent/codex"))
	}
	if strings.Contains(codexRec2.HTTPProxy, "socks-secret") || !strings.HasPrefix(codexRec2.HTTPProxy, "http://hermesh:") {
		t.Fatalf("expected loopback bridge token URL without upstream SOCKS5 secret, got %q", codexRec2.HTTPProxy)
	}

	if s, r := w.startSession(60*time.Second, "--agent", "deepseek", "--prompt", "say direct", "--wait"); r.code != 0 || s.Status != "idle" {
		t.Fatalf("deepseek session under DIRECT override: %+v", r)
	}
	dsRec2 := latestFor("deepseek")
	if dsRec2.HTTPProxy != "" || dsRec2.HTTPSProxy != "" || httpProxy.hitCount("/agent/deepseek") != httpDeepseekBefore {
		t.Fatalf("deepseek DIRECT exception leaked proxy env: rec=%+v httpHits=%d->%d",
			dsRec2, httpDeepseekBefore, httpProxy.hitCount("/agent/deepseek"))
	}

	// 4. Precedence Iron Rule: switching Environment Default Connection to DIRECT
	//    must NOT disable codex's custom SOCKS5 exception.
	socksBeforeDirectSwitch := socksProxy.count()
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Config: &identityv1.NetworkProxyConfig{
			Mode: identityv1.ProxyMode_PROXY_MODE_DIRECT,
		},
	}); err != nil {
		t.Fatalf("SetNetworkProxy default DIRECT: %v", err)
	}

	if s, r := w.startSession(60*time.Second, "--agent", "codex", "--prompt", "third", "--wait"); r.code != 0 || s.Status != "idle" {
		t.Fatalf("codex session after default switched to DIRECT: %+v", r)
	}
	codexRec3 := latestFor("codex")
	if codexRec3.Status != 200 || socksProxy.count() <= socksBeforeDirectSwitch {
		t.Fatalf("codex exception did not override DIRECT default connection: rec=%+v socks=%d->%d",
			codexRec3, socksBeforeDirectSwitch, socksProxy.count())
	}

	// 5. ResolveTerminalProxyEnv reflects per-provider effective proxy env for interactive login terminals.
	termCodex, err := w.app.client.ResolveTerminalProxyEnv(ctx, &localv1.ResolveTerminalProxyEnvRequest{Agent: "codex"})
	if err != nil || !strings.HasPrefix(termCodex.GetSetEnv()["HTTPS_PROXY"], "http://hermesh:") {
		t.Fatalf("ResolveTerminalProxyEnv(codex): resp=%+v err=%v", termCodex, err)
	}
	termDeepseek, err := w.app.client.ResolveTerminalProxyEnv(ctx, &localv1.ResolveTerminalProxyEnvRequest{Agent: "deepseek"})
	if err != nil || termDeepseek.GetSetEnv()["NO_PROXY"] != "*" || len(termDeepseek.GetUnsetEnv()) == 0 {
		t.Fatalf("ResolveTerminalProxyEnv(deepseek): resp=%+v err=%v", termDeepseek, err)
	}
}
