package netproxy

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
)

func TestParseServerURLAndBypass(t *testing.T) {
	u, user, pass, err := ParseServerURL("127.0.0.1:7890")
	if err != nil || u != "http://127.0.0.1:7890" || user != "" || pass != "" {
		t.Fatalf("bare host:port: got (%q, %q, %q, %v)", u, user, pass, err)
	}

	u, user, pass, err = ParseServerURL("socks5://us-isp:s3cr3t@203.0.113.8:1080")
	if err != nil || u != "socks5://203.0.113.8:1080" || user != "us-isp" || pass != "s3cr3t" {
		t.Fatalf("embedded socks5 creds: got (%q, %q, %q, %v)", u, user, pass, err)
	}

	u, _, _, err = ParseServerURL("http://[::1]:8888")
	if err != nil || u != "http://[::1]:8888" {
		t.Fatalf("ipv6 url: got (%q, %v)", u, err)
	}

	for _, bad := range []string{"", "127.0.0.1", "ftp://1.2.3.4:21", "http://127.0.0.1:7890/pac", "http://127.0.0.1:99999", "http://127.0.0.1:7890\nX:1"} {
		if _, _, _, err := ParseServerURL(bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}

	bypass, err := NormalizeBypassList([]string{"localhost, *.corp.internal，192.168.0.0/16; https://git.lan:8443/repo", "*.CORP.internal"})
	if err != nil {
		t.Fatalf("NormalizeBypassList: %v", err)
	}
	want := "127.0.0.1,localhost,::1,.corp.internal,192.168.0.0/16,git.lan:8443"
	if got := BuildNoProxyValue(bypass); got != want {
		t.Fatalf("BuildNoProxyValue: got %q, want %q", got, want)
	}

	if _, err := NormalizeBypassList([]string{"bad'quote.com"}); err == nil {
		t.Fatal("expected shell metacharacter in bypass list to fail")
	}
}

func TestKeepPasswordSecurityBoundary(t *testing.T) {
	mgr := NewManager()
	defer mgr.Close()

	saved, err := mgr.Update("codex", &identityv1.NetworkProxyConfig{
		Mode:       identityv1.ProxyMode_PROXY_MODE_CUSTOM,
		Url:        "socks5://203.0.113.8:1080",
		Username:   "alice",
		Password:   "topsecret",
		BypassList: []string{"*.internal"},
	})
	if err != nil || saved.Password != "topsecret" {
		t.Fatalf("initial save: %v", err)
	}

	// Updating bypass_list with keep_password=true on the same url+username keeps password.
	saved2, err := mgr.Update("codex", &identityv1.NetworkProxyConfig{
		Mode:         identityv1.ProxyMode_PROXY_MODE_CUSTOM,
		Url:          "socks5://203.0.113.8:1080",
		Username:     "alice",
		KeepPassword: true,
		BypassList:   []string{"*.internal", "10.0.0.0/8"},
	})
	if err != nil || saved2.Password != "topsecret" {
		t.Fatalf("same host+user keep_password: got (%+v, %v)", saved2, err)
	}

	// Changing host with keep_password=true and empty password MUST be rejected.
	if _, err := mgr.Update("codex", &identityv1.NetworkProxyConfig{
		Mode:         identityv1.ProxyMode_PROXY_MODE_CUSTOM,
		Url:          "socks5://evil.example.com:1080",
		Username:     "alice",
		KeepPassword: true,
	}); err == nil {
		t.Fatal("expected changing host with keep_password=true to fail")
	}

	// Changing username with keep_password=true and empty password MUST be rejected.
	if _, err := mgr.Update("codex", &identityv1.NetworkProxyConfig{
		Mode:         identityv1.ProxyMode_PROXY_MODE_CUSTOM,
		Url:          "socks5://203.0.113.8:1080",
		Username:     "bob",
		KeepPassword: true,
	}); err == nil {
		t.Fatal("expected changing username with keep_password=true to fail")
	}

	// Status never exposes plaintext password.
	st := mgr.AgentStatus("codex")
	if st == nil || !st.HasPassword || strings.Contains(st.Url, "topsecret") {
		t.Fatalf("AgentStatus leaked or lost password flag: %+v", st)
	}

	// Pasting embedded user:pass@ URL when Username already matches extracts embedded password.
	saved3, err := mgr.Update("codex", &identityv1.NetworkProxyConfig{
		Mode:     identityv1.ProxyMode_PROXY_MODE_CUSTOM,
		Url:      "socks5://alice:rotated-secret@203.0.113.8:1080",
		Username: "alice",
	})
	if err != nil || saved3.Password != "rotated-secret" {
		t.Fatalf("embedded password with matching username: got (%+v, %v)", saved3, err)
	}
}

func TestResolutionMatrixExceptionsAlwaysWin(t *testing.T) {
	mgr := NewManager()
	defer mgr.Close()

	baseEnv := []string{
		"PATH=/usr/bin",
		"https_proxy=http://127.0.0.1:7890",
		"HTTPS_PROXY=http://127.0.0.1:7890",
		"http_proxy=http://127.0.0.1:7890",
		"HTTP_PROXY=http://127.0.0.1:7890",
	}

	// Provider exceptions: deepseek -> DIRECT, gemini -> CUSTOM http://10.0.0.2:8080.
	if _, err := mgr.Update("deepseek", &identityv1.NetworkProxyConfig{Mode: identityv1.ProxyMode_PROXY_MODE_DIRECT}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Update("gemini", &identityv1.NetworkProxyConfig{
		Mode: identityv1.ProxyMode_PROXY_MODE_CUSTOM,
		Url:  "http://10.0.0.2:8080",
	}); err != nil {
		t.Fatal(err)
	}

	for _, envMode := range []identityv1.ProxyMode{
		identityv1.ProxyMode_PROXY_MODE_SYSTEM,
		identityv1.ProxyMode_PROXY_MODE_CUSTOM,
		identityv1.ProxyMode_PROXY_MODE_DIRECT,
	} {
		cfg := &identityv1.NetworkProxyConfig{Mode: envMode}
		if envMode == identityv1.ProxyMode_PROXY_MODE_CUSTOM {
			cfg.Url = "http://192.168.1.2:7890"
		}
		if _, err := mgr.Update("", cfg); err != nil {
			t.Fatalf("update default %v: %v", envMode, err)
		}

		// 1. DeepSeek exception (DIRECT) always strips all proxy vars and sets NO_PROXY=*.
		dsEnv := mgr.ApplyEnv(baseEnv, "deepseek")
		if got := envValFold(dsEnv, "HTTPS_PROXY"); got != "" {
			t.Fatalf("default=%v deepseek DIRECT leaked HTTPS_PROXY=%q", envMode, got)
		}
		if got := envValExact(dsEnv, "NO_PROXY"); got != "*" {
			t.Fatalf("default=%v deepseek DIRECT missing NO_PROXY=*, got %q", envMode, got)
		}

		// 2. Gemini exception (CUSTOM) always uses its own proxy (both upper & lower case).
		gmEnv := mgr.ApplyEnv(baseEnv, "gemini")
		if got := envValExact(gmEnv, "HTTPS_PROXY"); got != "http://10.0.0.2:8080" {
			t.Fatalf("default=%v gemini HTTPS_PROXY=%q", envMode, got)
		}
		if got := envValExact(gmEnv, "https_proxy"); got != "http://10.0.0.2:8080" {
			t.Fatalf("default=%v gemini https_proxy=%q", envMode, got)
		}

		// 3. Codex (no exception -> INHERIT) follows Default Connection.
		cxEnv := mgr.ApplyEnv(baseEnv, "codex")
		switch envMode {
		case identityv1.ProxyMode_PROXY_MODE_SYSTEM:
			if got := envValFold(cxEnv, "HTTPS_PROXY"); got != "http://127.0.0.1:7890" {
				t.Fatalf("SYSTEM codex got %q", got)
			}
			// System mode MUST guarantee loopback in NO_PROXY even when baseEnv omitted NO_PROXY!
			if noProxy := envValExact(cxEnv, "NO_PROXY"); !strings.Contains(noProxy, "127.0.0.1") || !strings.Contains(noProxy, "localhost") {
				t.Fatalf("SYSTEM mode did not protect loopback in NO_PROXY: %q", noProxy)
			}
		case identityv1.ProxyMode_PROXY_MODE_CUSTOM:
			if got := envValExact(cxEnv, "https_proxy"); got != "http://192.168.1.2:7890" {
				t.Fatalf("CUSTOM codex got %q", got)
			}
		case identityv1.ProxyMode_PROXY_MODE_DIRECT:
			if got := envValFold(cxEnv, "HTTPS_PROXY"); got != "" {
				t.Fatalf("DIRECT codex got %q", got)
			}
		}
	}
}

// startMockSOCKS5 runs a minimal RFC 1928 + RFC 1929 SOCKS5 server that records
// the ATYP + destination address requested by clients and forwards connections
// to redirectTargetAddr.
type mockSOCKS5 struct {
	addr        string
	ln          net.Listener
	mu          sync.Mutex
	seenDomains []string
	seenAtyps   []byte
}

func startMockSOCKS5(t *testing.T, wantUser, wantPass, redirectTargetAddr string) *mockSOCKS5 {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &mockSOCKS5{addr: ln.Addr().String(), ln: ln}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.handle(c, wantUser, wantPass, redirectTargetAddr)
		}
	}()
	return s
}

func (s *mockSOCKS5) handle(c net.Conn, wantUser, wantPass, redirectTargetAddr string) {
	defer c.Close()
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(c, hdr); err != nil || hdr[0] != 0x05 {
		return
	}
	methods := make([]byte, int(hdr[1]))
	if _, err := io.ReadFull(c, methods); err != nil {
		return
	}

	if wantUser != "" {
		_, _ = c.Write([]byte{0x05, 0x02}) // username/password
		ah := make([]byte, 2)
		if _, err := io.ReadFull(c, ah); err != nil || ah[0] != 0x01 {
			return
		}
		u := make([]byte, int(ah[1]))
		if _, err := io.ReadFull(c, u); err != nil {
			return
		}
		pl := make([]byte, 1)
		if _, err := io.ReadFull(c, pl); err != nil {
			return
		}
		p := make([]byte, int(pl[0]))
		if _, err := io.ReadFull(c, p); err != nil {
			return
		}
		if string(u) != wantUser || string(p) != wantPass {
			_, _ = c.Write([]byte{0x01, 0x01}) // auth failed
			return
		}
		_, _ = c.Write([]byte{0x01, 0x00}) // auth ok
	} else {
		_, _ = c.Write([]byte{0x05, 0x00}) // no auth
	}

	// Read CONNECT request: VER CMD RSV ATYP ...
	rh := make([]byte, 4)
	if _, err := io.ReadFull(c, rh); err != nil || rh[1] != 0x01 {
		return
	}
	atyp := rh[3]
	var host string
	switch atyp {
	case 0x01:
		ip := make([]byte, 4)
		if _, err := io.ReadFull(c, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	case 0x03:
		dl := make([]byte, 1)
		if _, err := io.ReadFull(c, dl); err != nil {
			return
		}
		dom := make([]byte, int(dl[0]))
		if _, err := io.ReadFull(c, dom); err != nil {
			return
		}
		host = string(dom)
	case 0x04:
		ip := make([]byte, 16)
		if _, err := io.ReadFull(c, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	default:
		return
	}
	pb := make([]byte, 2)
	if _, err := io.ReadFull(c, pb); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(pb)

	s.mu.Lock()
	s.seenAtyps = append(s.seenAtyps, atyp)
	s.seenDomains = append(s.seenDomains, fmt.Sprintf("%s:%d", host, port))
	s.mu.Unlock()

	dst := redirectTargetAddr
	if dst == "" {
		dst = fmt.Sprintf("%s:%d", host, port)
	}
	up, err := net.Dial("tcp", dst)
	if err != nil {
		_, _ = c.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer up.Close()
	_, _ = c.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _, _ = io.Copy(up, c); _ = up.Close() }()
	go func() { defer wg.Done(); _, _ = io.Copy(c, up); _ = c.Close() }()
	wg.Wait()
}

func TestSOCKS5BridgeRemoteDNSAndLocalTokenIsolation(t *testing.T) {
	upstreamTLS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("proxied-ok"))
	}))
	defer upstreamTLS.Close()

	targetURL, _ := url.Parse(upstreamTLS.URL)
	socks := startMockSOCKS5(t, "socks-user", "super-secret-pass", targetURL.Host)

	mgr := NewManager()
	defer mgr.Close()
	tlsCfg := upstreamTLS.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	tlsCfg.InsecureSkipVerify = true
	mgr.SetProbeTarget("https://codex-api.unresolvable.invalid/v1/health", tlsCfg)

	if _, err := mgr.Update("codex", &identityv1.NetworkProxyConfig{
		Mode:     identityv1.ProxyMode_PROXY_MODE_CUSTOM,
		Url:      "socks5://" + socks.addr,
		Username: "socks-user",
		Password: "super-secret-pass",
	}); err != nil {
		t.Fatal(err)
	}

	env := mgr.ApplyEnv([]string{"PATH=/usr/bin"}, "codex")
	bridgeURLStr := envValExact(env, "HTTPS_PROXY")
	if !strings.HasPrefix(bridgeURLStr, "http://hermesh:") {
		t.Fatalf("expected authenticated loopback HTTP bridge URL, got %q", bridgeURLStr)
	}
	if strings.Contains(bridgeURLStr, "super-secret-pass") {
		t.Fatalf("upstream SOCKS5 password leaked into child env: %q", bridgeURLStr)
	}

	// 1. Unauthenticated local connection to the bridge MUST be rejected with 407.
	bridgeURL, err := url.Parse(bridgeURLStr)
	if err != nil {
		t.Fatal(err)
	}
	noAuthURL := &url.URL{Scheme: "http", Host: bridgeURL.Host}
	unauthClient := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(noAuthURL),
			TLSClientConfig: tlsCfg,
		},
	}
	if _, err := unauthClient.Get("https://codex-api.unresolvable.invalid/hello"); err == nil {
		t.Fatal("expected unauthenticated request to bridge to fail with 407")
	}

	// 2. Request with the child's HTTPS_PROXY succeeds and sends ATYP=0x03 domain to SOCKS5!
	authClient := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(bridgeURL),
			TLSClientConfig: tlsCfg,
		},
	}
	resp, err := authClient.Get("https://codex-api.unresolvable.invalid/hello")
	if err != nil {
		t.Fatalf("proxied HTTPS GET through SOCKS5 bridge failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "proxied-ok" {
		t.Fatalf("unexpected body %q", string(body))
	}

	socks.mu.Lock()
	atyps := append([]byte(nil), socks.seenAtyps...)
	doms := append([]string(nil), socks.seenDomains...)
	socks.mu.Unlock()
	if len(atyps) == 0 || atyps[0] != 0x03 || doms[0] != "codex-api.unresolvable.invalid:443" {
		t.Fatalf("expected SOCKS5 ATYP=0x03 remote DNS for codex-api.unresolvable.invalid:443, got atyps=%v doms=%v", atyps, doms)
	}

	// 3. Manager.Test succeeds with keep_password=true and redacts errors on bad password.
	probeRes, err := mgr.Test(context.Background(), "codex", &identityv1.NetworkProxyConfig{
		Mode:         identityv1.ProxyMode_PROXY_MODE_CUSTOM,
		Url:          "socks5://" + socks.addr,
		Username:     "socks-user",
		KeepPassword: true,
	}, nil)
	if err != nil || !probeRes.Ok || probeRes.Millis == 0 {
		t.Fatalf("Manager.Test ok expected: got (%+v, %v)", probeRes, err)
	}

	badRes, err := mgr.Test(context.Background(), "codex", &identityv1.NetworkProxyConfig{
		Mode:     identityv1.ProxyMode_PROXY_MODE_CUSTOM,
		Url:      "socks5://" + socks.addr,
		Username: "socks-user",
		Password: "wrong-secret-value",
	}, nil)
	if err != nil || badRes.Ok || strings.Contains(badRes.Detail, "wrong-secret-value") {
		t.Fatalf("Manager.Test bad password expected Ok=false without secret leak: got (%+v, %v)", badRes, err)
	}

	// 4. Switching away from SOCKS5 moves the bridge to retired without severing
	// in-flight requests until CloseRetiredBridges() is explicitly called.
	if _, err := mgr.Update("codex", &identityv1.NetworkProxyConfig{
		Mode: identityv1.ProxyMode_PROXY_MODE_DIRECT,
	}); err != nil {
		t.Fatal(err)
	}
	respStillAlive, err := authClient.Get("https://codex-api.unresolvable.invalid/hello")
	if err != nil {
		t.Fatalf("retired SOCKS5 bridge dropped active client before CloseRetiredBridges: %v", err)
	}
	_ = respStillAlive.Body.Close()

	if closed := mgr.CloseRetiredBridges(); closed != 1 {
		t.Fatalf("expected 1 retired bridge closed, got %d", closed)
	}
	if _, err := authClient.Get("https://codex-api.unresolvable.invalid/hello"); err == nil {
		t.Fatal("expected request to retired bridge after CloseRetiredBridges to fail")
	}
}

func TestHTTPSProxyBridgeAndLocalTokenIsolation(t *testing.T) {
	originTLS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("https-proxy-tunnel-ok"))
	}))
	defer originTLS.Close()
	originURL, _ := url.Parse(originTLS.URL)

	wantProxyAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("tls-u:tls-secret-pw"))
	proxyTLS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != wantProxyAuth {
			w.Header().Set("Proxy-Authenticate", `Basic realm="corp-tls"`)
			http.Error(w, "auth required", http.StatusProxyAuthRequired)
			return
		}
		if r.Method != http.MethodConnect || r.Host != "gemini-api.unresolvable.invalid:443" {
			http.Error(w, "unexpected connect target "+r.Host, http.StatusBadGateway)
			return
		}
		up, dErr := net.Dial("tcp", originURL.Host)
		if dErr != nil {
			http.Error(w, dErr.Error(), http.StatusBadGateway)
			return
		}
		hj := w.(http.Hijacker)
		cc, _, hErr := hj.Hijack()
		if hErr != nil {
			_ = up.Close()
			return
		}
		_, _ = io.WriteString(cc, "HTTP/1.1 200 Connection Established\r\n\r\n")
		go func() { defer up.Close(); defer cc.Close(); _, _ = io.Copy(up, cc) }()
		_, _ = io.Copy(cc, up)
	}))
	defer proxyTLS.Close()

	caFile := t.TempDir() + "/proxy-ca.pem"
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: proxyTLS.Certificate().Raw})
	if err := os.WriteFile(caFile, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	proxyURL, _ := url.Parse(proxyTLS.URL)

	mgr := NewManager()
	defer mgr.Close()

	if _, err := mgr.Update("gemini", &identityv1.NetworkProxyConfig{
		Mode:     identityv1.ProxyMode_PROXY_MODE_CUSTOM,
		Url:      "https://" + proxyURL.Host,
		Username: "tls-u",
		Password: "tls-secret-pw",
	}); err != nil {
		t.Fatal(err)
	}

	env := mgr.ApplyEnv([]string{"SSL_CERT_FILE=" + caFile}, "gemini")
	bridgeURLStr := envValExact(env, "HTTPS_PROXY")
	if !strings.HasPrefix(bridgeURLStr, "http://hermesh:") || strings.Contains(bridgeURLStr, "tls-secret-pw") {
		t.Fatalf("expected local http:// bridge hiding upstream https:// password, got %q", bridgeURLStr)
	}
	bridgeURL, err := url.Parse(bridgeURLStr)
	if err != nil {
		t.Fatal(err)
	}

	originClientTLS := originTLS.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	originClientTLS.InsecureSkipVerify = true
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(bridgeURL),
			TLSClientConfig: originClientTLS,
		},
	}
	resp, err := client.Get("https://gemini-api.unresolvable.invalid/v1/models")
	if err != nil {
		t.Fatalf("GET via HTTPS proxy bridge failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "https-proxy-tunnel-ok" {
		t.Fatalf("unexpected body %q", string(body))
	}
}
