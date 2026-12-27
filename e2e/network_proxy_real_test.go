package e2e

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha512"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/cgi"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/internal/machine"
)

// isolateAgentsEnv points all coding agents except keep to a nonexistent path
// so E2E daemons do not spend 30s probing unrelated CLIs installed on the host.
func isolateAgentsEnv(dir string, keep ...string) []string {
	keepSet := make(map[string]bool, len(keep))
	for _, k := range keep {
		keepSet[k] = true
	}
	missing := filepath.Join(dir, "no-such-agent-binary")
	var env []string
	for _, a := range machine.AgentNames() {
		if !keepSet[a] {
			env = append(env, "HERMESH_"+strings.ToUpper(a)+"_BIN="+missing)
		}
	}
	return env
}

type realTestPKI struct {
	caFile  string
	tlsCert tls.Certificate
}

func newRealTestPKI(t *testing.T, dir string, dnsNames ...string) realTestPKI {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Hour)
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Hermesh E2E Proxy Root CA"},
		NotBefore:             now,
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	caFile := filepath.Join(dir, "e2e-ca.pem")
	if err := os.WriteFile(caFile, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: dnsNames[0]},
		DNSNames:     dnsNames,
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    now,
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	leafKeyDER, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		t.Fatal(err)
	}
	leafCertPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})
	leafKeyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: leafKeyDER})
	pair, err := tls.X509KeyPair(leafCertPEM, leafKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return realTestPKI{caFile: caFile, tlsCert: pair}
}

type realConnectProxy struct {
	addr     string
	mu       sync.Mutex
	wantAuth string
	hits     map[string]int
}

func (p *realConnectProxy) count(host string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hits[host]
}

func (p *realConnectProxy) setAuth(user, pass string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if user == "" {
		p.wantAuth = ""
	} else {
		p.wantAuth = "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
	}
}

// startRealHTTPConnectProxy runs a real HTTP CONNECT + HTTP forwarding proxy
// enforcing Basic Authentication (when user != "") and routing allowed target
// hostnames to local TCP addresses (returning 502 for unmapped hosts so
// NO_PROXY bypasses are strictly verified).
func startRealHTTPConnectProxy(t *testing.T, user, pass string, routes map[string]string) *realConnectProxy {
	t.Helper()
	return startRealConnectProxyWithTLS(t, user, pass, routes, nil)
}

func startRealHTTPSConnectProxy(t *testing.T, user, pass string, routes map[string]string, cert tls.Certificate) *realConnectProxy {
	t.Helper()
	return startRealConnectProxyWithTLS(t, user, pass, routes, &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	})
}

func startRealConnectProxyWithTLS(t *testing.T, user, pass string, routes map[string]string, tlsCfg *tls.Config) *realConnectProxy {
	t.Helper()
	p := &realConnectProxy{hits: make(map[string]int)}
	p.setAuth(user, pass)

	var ln net.Listener
	var err error
	if tlsCfg != nil {
		ln, err = tls.Listen("tcp", "127.0.0.1:0", tlsCfg)
	} else {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatal(err)
	}
	p.addr = ln.Addr().String()

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p.mu.Lock()
			wantAuth := p.wantAuth
			p.mu.Unlock()
			if wantAuth != "" && strings.TrimSpace(r.Header.Get("Proxy-Authorization")) != wantAuth {
				w.Header().Set("Proxy-Authenticate", `Basic realm="hermesh-e2e"`)
				http.Error(w, "proxy authentication required", http.StatusProxyAuthRequired)
				return
			}
			host := r.Host
			if h, _, sErr := net.SplitHostPort(host); sErr == nil {
				host = h
			}
			host = strings.ToLower(host)
			dst, ok := routes[host]
			if !ok {
				http.Error(w, "unmapped host "+host, http.StatusBadGateway)
				return
			}
			p.mu.Lock()
			p.hits[host]++
			p.mu.Unlock()

			if r.Method == http.MethodConnect {
				up, err := net.DialTimeout("tcp", dst, 5*time.Second)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadGateway)
					return
				}
				hj, ok := w.(http.Hijacker)
				if !ok {
					_ = up.Close()
					http.Error(w, "no hijack", http.StatusInternalServerError)
					return
				}
				clientConn, buf, err := hj.Hijack()
				if err != nil {
					_ = up.Close()
					return
				}
				_ = clientConn.SetDeadline(time.Time{})
				_, _ = io.WriteString(clientConn, "HTTP/1.1 200 Connection Established\r\n\r\n")
				if buf != nil && buf.Reader.Buffered() > 0 {
					b := make([]byte, buf.Reader.Buffered())
					n, _ := buf.Read(b)
					if n > 0 {
						_, _ = up.Write(b[:n])
					}
				}
				var wg sync.WaitGroup
				wg.Add(2)
				pipe := func(d, s net.Conn) {
					defer wg.Done()
					_, _ = io.Copy(d, s)
					if cw, ok := d.(interface{ CloseWrite() error }); ok {
						_ = cw.CloseWrite()
					} else {
						_ = d.Close()
					}
				}
				go pipe(up, clientConn)
				go pipe(clientConn, up)
				wg.Wait()
				_ = clientConn.Close()
				_ = up.Close()
				return
			}

			outReq, err := http.NewRequestWithContext(r.Context(), r.Method, "http://"+dst+r.URL.RequestURI(), r.Body)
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
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close(); _ = ln.Close() })
	return p
}

type realSOCKS5Proxy struct {
	addr string
	mu   sync.Mutex
	hits map[string]int
}

func (s *realSOCKS5Proxy) count(host string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[host]
}

// startRealSOCKS5TunnelProxy runs an RFC 1928 + RFC 1929 SOCKS5 server that
// requires remote DNS (ATYP=0x03) and splices TCP streams to mapped local origins.
func startRealSOCKS5TunnelProxy(t *testing.T, user, pass string, routes map[string]string) *realSOCKS5Proxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	s := &realSOCKS5Proxy{addr: ln.Addr().String(), hits: make(map[string]int)}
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
				if user == "" {
					_, _ = conn.Write([]byte{0x05, 0x00})
				} else {
					_, _ = conn.Write([]byte{0x05, 0x02})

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
				}

				req := make([]byte, 4)
				if _, err := io.ReadFull(conn, req); err != nil || req[0] != 0x05 || req[1] != 0x01 {
					return
				}
				if req[3] != 0x03 { // Enforce ATYP=0x03 domain name (no local DNS leak)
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

				host := strings.ToLower(string(dom))
				dst, ok := routes[host]
				if !ok {
					_, _ = conn.Write([]byte{0x05, 0x04, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				s.mu.Lock()
				s.hits[host]++
				s.mu.Unlock()

				up, err := net.DialTimeout("tcp", dst, 5*time.Second)
				if err != nil {
					_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				defer up.Close()
				_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})

				var wg sync.WaitGroup
				wg.Add(2)
				pipe := func(d, src net.Conn) {
					defer wg.Done()
					_, _ = io.Copy(d, src)
					if cw, ok := d.(interface{ CloseWrite() error }); ok {
						_ = cw.CloseWrite()
					} else {
						_ = d.Close()
					}
				}
				go pipe(up, conn)
				go pipe(conn, up)
				wg.Wait()
			}(c)
		}
	}()
	return s
}

func buildMockGrokTarball(t *testing.T, version string) (tgz []byte, shasumHex string, integrity string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	addFile := func(name string, mode int64, body string) {
		b := []byte(body)
		if err := tw.WriteHeader(&tar.Header{
			Name: name,
			Mode: mode,
			Size: int64(len(b)),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(b); err != nil {
			t.Fatal(err)
		}
	}

	pkgJSON := fmt.Sprintf(`{"name":"@xai-official/grok","version":%q,"bin":{"grok":"bin/grok.js"}}`, version)
	grokBin := fmt.Sprintf(`#!/usr/bin/env node
if (process.argv.includes("--version")) {
  console.log(%q);
  process.exit(0);
}
const rl = require("node:readline").createInterface({ input: process.stdin });
rl.on("line", (line) => {
  try {
    const m = JSON.parse(line);
    if (m.method === "initialize") {
      console.log(JSON.stringify({ jsonrpc: "2.0", id: m.id, result: { protocolVersion: 1 } }));
      process.exit(0);
    }
  } catch {}
});
`, version)

	addFile("package/package.json", 0o644, pkgJSON)
	addFile("package/bin/grok.js", 0o755, grokBin)
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	s1 := sha1.Sum(raw)
	s512 := sha512.Sum512(raw)
	return raw, hex.EncodeToString(s1[:]), "sha512-" + base64.StdEncoding.EncodeToString(s512[:])
}

// TestNetworkProxyRealHTTPSNodeGitAndNPM exercises real production user workflows
// end-to-end over TLS 1.3 HTTPS CONNECT and SOCKS5-to-HTTP bridges:
//   - Real Node.js (`fetch` + `NODE_USE_ENV_PROXY=1`) HTTPS requests + TLS SNI
//   - Real `NO_PROXY` bypass for loopback (`127.0.0.1`) and wildcard domain (`*.internal.corp`)
//   - Real `git` smart-HTTPS (`git-http-backend`) remote tag fetch during worktree creation
//   - Real `npm install --global` via `MaintainProvider` installing a CLI package over SOCKS5 proxy.
func TestNetworkProxyRealHTTPSNodeGitAndNPM(t *testing.T) {
	unixOnly(t, "uses POSIX scripts, git-http-backend, node, curl, and npm")
	if testing.Short() {
		t.Skip("e2e")
	}
	for _, tool := range []string{"node", "npm", "curl", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	gitExecBytes, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatalf("git --exec-path: %v", err)
	}
	gitHTTPBackend := filepath.Join(strings.TrimSpace(string(gitExecBytes)), "git-http-backend")
	if _, err := os.Stat(gitHTTPBackend); err != nil {
		t.Skipf("git-http-backend not available at %s", gitHTTPBackend)
	}

	dir := t.TempDir()
	pki := newRealTestPKI(t, dir,
		"api.llm-e2e.invalid",
		"git.proxy-e2e.invalid",
		"registry.npmjs.org",
		"lan.internal.corp",
		"localhost",
	)

	// Prepare a bare Git repository served by real git-http-backend at https://git.proxy-e2e.invalid/repo.git
	gitRoot := filepath.Join(dir, "gitroot")
	if err := os.MkdirAll(gitRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	bareRepo := filepath.Join(gitRoot, "repo.git")
	seedRepo := gitRepo(t, map[string]string{"README.md": "# demo\n"})
	gitOut(t, seedRepo, "clone", "--bare", seedRepo, bareRepo)
	// Push a remote-only commit and tag `v2.0-proxied` into bareRepo.
	pusher := filepath.Join(dir, "pusher")
	gitOut(t, seedRepo, "clone", bareRepo, pusher)
	if err := os.WriteFile(filepath.Join(pusher, "proxied-release.txt"), []byte("fetched-over-https-proxy\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, pusher, "add", "proxied-release.txt")
	gitOut(t, pusher, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-m", "proxied release")
	gitOut(t, pusher, "tag", "v2.0-proxied")
	gitOut(t, pusher, "push", "origin", "refs/tags/v2.0-proxied")

	// Prepare synthetic @xai-official/grok@1.0.92 tarball for real npm install.
	const grokVersion = "1.0.92"
	grokTgz, grokShasum, grokIntegrity := buildMockGrokTarball(t, grokVersion)

	gitCGI := &cgi.Handler{
		Path: gitHTTPBackend,
		Env: []string{
			"GIT_PROJECT_ROOT=" + gitRoot,
			"GIT_HTTP_EXPORT_ALL=1",
		},
	}

	// Start TLS 1.3 origin server handling api.llm-e2e.invalid, git.proxy-e2e.invalid, and registry.npmjs.org.
	tlsLn, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{pki.tlsCert},
		MinVersion:   tls.VersionTLS12,
	})
	if err != nil {
		t.Fatal(err)
	}
	tlsOriginAddr := tlsLn.Addr().String()
	tlsSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host := r.Host
			if h, _, sErr := net.SplitHostPort(host); sErr == nil {
				host = h
			}
			switch strings.ToLower(host) {
			case "api.llm-e2e.invalid":
				sni := ""
				if r.TLS != nil {
					sni = r.TLS.ServerName
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":   true,
					"sni":  sni,
					"path": r.URL.Path,
				})
			case "git.proxy-e2e.invalid":
				gitCGI.ServeHTTP(w, r)
			case "registry.npmjs.org":
				if strings.HasSuffix(r.URL.Path, ".tgz") {
					w.Header().Set("Content-Type", "application/octet-stream")
					_, _ = w.Write(grokTgz)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				meta := map[string]any{
					"name": "@xai-official/grok",
					"dist-tags": map[string]string{
						"latest": grokVersion,
					},
					"versions": map[string]any{
						grokVersion: map[string]any{
							"name":    "@xai-official/grok",
							"version": grokVersion,
							"bin":     map[string]string{"grok": "bin/grok.js"},
							"dist": map[string]any{
								"tarball":   "https://registry.npmjs.org/@xai-official/grok/-/grok-" + grokVersion + ".tgz",
								"shasum":    grokShasum,
								"integrity": grokIntegrity,
							},
						},
					},
				}
				_ = json.NewEncoder(w).Encode(meta)
			default:
				http.Error(w, "unknown TLS host "+host, http.StatusNotFound)
			}
		}),
	}
	go func() { _ = tlsSrv.Serve(tlsLn) }()
	t.Cleanup(func() { _ = tlsSrv.Close(); _ = tlsLn.Close() })

	// Start a separate intranet TLS server on 127.0.0.1:<lanPort> NOT reachable via the proxies
	// (so requests to 127.0.0.1 and lan.internal.corp ONLY succeed if NO_PROXY bypasses the proxy!).
	lanLn, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{pki.tlsCert},
		MinVersion:   tls.VersionTLS12,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, lanPort, _ := net.SplitHostPort(lanLn.Addr().String())
	lanSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("lan-bypass-ok"))
		}),
	}
	go func() { _ = lanSrv.Serve(lanLn) }()
	t.Cleanup(func() { _ = lanSrv.Close(); _ = lanLn.Close() })

	routes := map[string]string{
		"api.llm-e2e.invalid":   tlsOriginAddr,
		"git.proxy-e2e.invalid": tlsOriginAddr,
		"registry.npmjs.org":    tlsOriginAddr,
	}
	httpProxy := startRealHTTPConnectProxy(t, "corp-user", "corp-pass", routes)
	socksProxy := startRealSOCKS5TunnelProxy(t, "socks-user", "socks-pass", routes)

	// Real Node.js + curl probe script executed inside the live codex wrapper.
	probeLog := filepath.Join(dir, "real-probe.jsonl")
	nodeProbeJS := filepath.Join(dir, "probe.mjs")
	if err := os.WriteFile(nodeProbeJS, []byte(fmt.Sprintf(`import fs from "node:fs";
import { execFileSync } from "node:child_process";

const out = {
  httpsProxy: process.env.HTTPS_PROXY || "",
  noProxy: process.env.NO_PROXY || "",
  nodeUseEnvProxy: process.env.NODE_USE_ENV_PROXY || "",
};

try {
  const r = await fetch("https://api.llm-e2e.invalid/v1/chat", { signal: AbortSignal.timeout(5000) });
  out.llmStatus = r.status;
  out.llmBody = await r.json();
} catch (e) {
  out.llmError = String(e?.cause || e);
}

try {
  const rLoop = await fetch("https://127.0.0.1:%s/health", { signal: AbortSignal.timeout(5000) });
  out.loopbackStatus = rLoop.status;
  out.loopbackText = await rLoop.text();
} catch (e) {
  out.loopbackError = String(e?.cause || e);
}

try {
  const cOut = execFileSync("curl", [
    "-fsS",
    "--cacert", %q,
    "--resolve", "lan.internal.corp:%s:127.0.0.1",
    "https://lan.internal.corp:%s/health",
  ], { encoding: "utf8", timeout: 5000 });
  out.corpBypass = cOut.trim();
} catch (e) {
  out.corpBypassError = String(e?.stderr || e);
}

fs.appendFileSync(%q, JSON.stringify(out) + "\n");
process.exit(0);
`, lanPort, pki.caFile, lanPort, lanPort, probeLog)), 0o600); err != nil {
		t.Fatal(err)
	}

	bins := binaries(t)
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	codexWrapper := filepath.Join(dir, "codex-real-probe")
	if err := os.WriteFile(codexWrapper, []byte(fmt.Sprintf(`#!/bin/sh
case "$1" in
--version) echo "codex-cli 0.164.0";;
login) echo "Logged in using ChatGPT";;
app-server)
  %q %q </dev/null >/dev/null 2>&1
  exec %q "$@"
  ;;
*)
  exec %q "$@"
  ;;
esac
`, nodeBin, nodeProbeJS, filepath.Join(bins, "fakecodex"), filepath.Join(bins, "fakecodex"))), 0o755); err != nil {
		t.Fatal(err)
	}

	// Isolated HOME and writable NPM_CONFIG_PREFIX for real `npm install --global` via MaintainProvider.
	isoHome := filepath.Join(dir, "home")
	npmPrefix := filepath.Join(dir, "npm-global")
	for _, sub := range []string{isoHome, filepath.Join(npmPrefix, "bin"), filepath.Join(npmPrefix, "lib", "node_modules")} {
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Disable system git credential helpers (such as macOS osxkeychain in
	// /opt/homebrew/etc/gitconfig) so headless CI runners never block on a
	// non-existent login keychain inside isoHome after an authenticated 407/200.
	if err := os.WriteFile(filepath.Join(isoHome, ".gitconfig"), []byte("[credential]\n\thelper =\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	daemonEnv := append(isolateAgentsEnv(dir, "codex", "grok"),
		"HOME="+isoHome,
		"SHELL=/bin/sh",
		"GIT_CONFIG_NOSYSTEM=1",
		"HERMESH_FAKE_TITLE_GEN=1",
		"NPM_CONFIG_PREFIX="+npmPrefix,
		"NODE_EXTRA_CA_CERTS="+pki.caFile,
		"GIT_SSL_CAINFO="+pki.caFile,
		"SSL_CERT_FILE="+pki.caFile,
		"HERMESH_CODEX_BIN="+codexWrapper,
		newNpmReleases(t, map[string]string{"@xai-official/grok": grokVersion}).env(),
	)
	w := newOwnerMac(
		t,
		daemonEnv,
		&localv1.GrantSpec{Agents: []string{"codex"}},
	)
	ctx := context.Background()

	// Point project `demo` upstream remote to https://git.proxy-e2e.invalid/repo.git (reachable ONLY via proxy!).
	gitOut(t, w.repo, "remote", "add", "upstream", "https://git.proxy-e2e.invalid/repo.git")

	var machineID string
	eventually(t, 30*time.Second, "codex available on owner-mac", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil || len(res.Machines) == 0 {
			return false
		}
		machineID = res.Machines[0].MachineId
		for _, a := range res.Machines[0].Status.GetAgents() {
			if a.Name == "codex" && a.Available && a.LoggedIn {
				return true
			}
		}
		return false
	})

	// 1. Under DIRECT mode, git worktree fetch of remote-only tag `v2.0-proxied` MUST fail
	//    because `git.proxy-e2e.invalid` is unresolvable without the proxy.
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Config:    &identityv1.NetworkProxyConfig{Mode: identityv1.ProxyMode_PROXY_MODE_DIRECT},
	}); err != nil {
		t.Fatalf("SetNetworkProxy DIRECT: %v", err)
	}
	failedSess, failedRes := w.startSession(60*time.Second, "--agent", "codex", "--base", "v2.0-proxied", "--wait", "--prompt", "hi")
	if failedRes.code != 5 || failedSess.LastFailure == nil || failedSess.LastFailure.Kind != "base_ref_unavailable" {
		t.Fatalf("expected git fetch to fail under DIRECT mode, got sess=%+v res=%+v", failedSess, failedRes)
	}

	// 2. Configure Environment Default Connection to the authenticated HTTP CONNECT proxy
	//    with wildcard bypass `*.internal.corp`, then retry starting from `v2.0-proxied`!
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Config: &identityv1.NetworkProxyConfig{
			Mode:       identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:        httpProxy.addr,
			Username:   "corp-user",
			Password:   "corp-pass",
			BypassList: []string{"*.internal.corp"},
		},
	}); err != nil {
		t.Fatalf("SetNetworkProxy HTTP CONNECT: %v", err)
	}

	okSess, okRes := w.startSession(60*time.Second, "--agent", "codex", "--base", "v2.0-proxied", "--wait", "--prompt", "hi")
	if okRes.code != 0 || okSess.Status != "idle" {
		t.Fatalf("expected git fetch + codex session to succeed over HTTPS proxy: sess=%+v out=%s err=%s", okSess, okRes.stdout, okRes.stderr)
	}
	if b, err := os.ReadFile(filepath.Join(w.worktree(okSess.SessionID), "proxied-release.txt")); err != nil || strings.TrimSpace(string(b)) != "fetched-over-https-proxy" {
		t.Fatalf("worktree missing proxied-release.txt fetched over HTTPS proxy: %q (%v)", b, err)
	}
	if httpProxy.count("git.proxy-e2e.invalid") == 0 {
		t.Fatal("expected git fetch to tunnel CONNECT git.proxy-e2e.invalid:443 through HTTP proxy")
	}

	type realProbeRecord struct {
		HTTPSProxy      string `json:"httpsProxy"`
		NoProxy         string `json:"noProxy"`
		NodeUseEnvProxy string `json:"nodeUseEnvProxy"`
		LLMStatus       int    `json:"llmStatus"`
		LLMBody         struct {
			OK  bool   `json:"ok"`
			SNI string `json:"sni"`
		} `json:"llmBody"`
		LLMError        string `json:"llmError"`
		LoopbackStatus  int    `json:"loopbackStatus"`
		LoopbackText    string `json:"loopbackText"`
		LoopbackError   string `json:"loopbackError"`
		CorpBypass      string `json:"corpBypass"`
		CorpBypassError string `json:"corpBypassError"`
	}
	latestProbe := func() realProbeRecord {
		t.Helper()
		b, err := os.ReadFile(probeLog)
		if err != nil {
			t.Fatalf("read probeLog: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		var rec realProbeRecord
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &rec); err != nil {
			t.Fatalf("parse probe line %q: %v", lines[len(lines)-1], err)
		}
		return rec
	}

	p1 := latestProbe()
	if p1.LLMStatus != 200 || !p1.LLMBody.OK || p1.LLMBody.SNI != "api.llm-e2e.invalid" || httpProxy.count("api.llm-e2e.invalid") == 0 {
		t.Fatalf("real Node fetch over HTTPS CONNECT proxy failed: %+v", p1)
	}
	if p1.LoopbackStatus != 200 || p1.LoopbackText != "lan-bypass-ok" {
		t.Fatalf("127.0.0.1 loopback did not bypass proxy via NO_PROXY: %+v", p1)
	}
	if p1.CorpBypass != "lan-bypass-ok" {
		t.Fatalf("*.internal.corp wildcard did not bypass proxy via NO_PROXY: %+v", p1)
	}

	// 3. Switch codex to authenticated SOCKS5 Provider Exception -> real Node HTTPS TLS
	//    tunnels through loopback HTTP-to-SOCKS5 bridge with ATYP=0x03 remote DNS + TLS SNI!
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Agent:     "codex",
		Config: &identityv1.NetworkProxyConfig{
			Mode:       identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:        "socks5://" + socksProxy.addr,
			Username:   "socks-user",
			Password:   "socks-pass",
			BypassList: []string{"*.internal.corp"},
		},
	}); err != nil {
		t.Fatalf("SetNetworkProxy codex SOCKS5: %v", err)
	}
	if s, r := w.startSession(60*time.Second, "--agent", "codex", "--wait", "--prompt", "over socks5"); r.code != 0 || s.Status != "idle" {
		t.Fatalf("codex session over SOCKS5 bridge failed: %+v", r)
	}
	p2 := latestProbe()
	if p2.LLMStatus != 200 || p2.LLMBody.SNI != "api.llm-e2e.invalid" || socksProxy.count("api.llm-e2e.invalid") == 0 {
		t.Fatalf("real Node fetch over SOCKS5->HTTP bridge failed: %+v socksHits=%d", p2, socksProxy.count("api.llm-e2e.invalid"))
	}
	if p2.CorpBypass != "lan-bypass-ok" || strings.Contains(p2.HTTPSProxy, "socks-pass") {
		t.Fatalf("SOCKS5 bridge leaked secret or broke bypass: %+v", p2)
	}

	// 4. Switch Environment Default to DIRECT, set `grok` Provider Exception to SOCKS5,
	//    and run real `MaintainProvider(grok, install, 1.0.92)` (`npm install --global`)!
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Config:    &identityv1.NetworkProxyConfig{Mode: identityv1.ProxyMode_PROXY_MODE_DIRECT},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Agent:     "grok",
		Config: &identityv1.NetworkProxyConfig{
			Mode:     identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:      "socks5://" + socksProxy.addr,
			Username: "socks-user",
			Password: "socks-pass",
		},
	}); err != nil {
		t.Fatalf("SetNetworkProxy grok SOCKS5: %v", err)
	}

	if _, err := w.app.client.CheckAgents(ctx, &localv1.CheckAgentsRequest{MachineId: machineID, Updates: true}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 20*time.Second, "grok latest release looked up", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil || len(res.Machines) == 0 {
			return false
		}
		for _, c := range res.Machines[0].Status.GetProviderMaintenance() {
			if c.Provider == "grok" && c.TargetVersion == grokVersion {
				return true
			}
		}
		return false
	})
	reqID := fmt.Sprintf("grok-install-%d", time.Now().UnixNano())
	if _, err := w.app.client.MaintainProvider(ctx, &localv1.MaintainProviderRequest{
		MachineId: machineID,
		Operation: &identityv1.MaintainProvider{
			RequestId:     reqID,
			Provider:      "grok",
			Action:        "install",
			TargetVersion: grokVersion,
		},
	}); err != nil {
		t.Fatalf("MaintainProvider(grok install): %v", err)
	}

	eventually(t, 90*time.Second, "MaintainProvider npm install grok over SOCKS5 proxy succeeds", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil || len(res.Machines) == 0 {
			return false
		}
		st := res.Machines[0].Status
		for _, op := range st.GetProviderOperations() {
			if op.GetRequest().GetRequestId() == reqID {
				if op.Phase == "failed" || op.Phase == "interrupted" {
					t.Fatalf("MaintainProvider grok install %s: %s", op.Phase, op.Detail)
				}
				if op.Phase == "succeeded" {
					for _, a := range st.GetAgents() {
						if a.Name == "grok" && a.Available && a.Version == grokVersion {
							return true
						}
					}
				}
			}
		}
		return false
	})
	if socksProxy.count("registry.npmjs.org") == 0 {
		t.Fatal("expected real npm install to tunnel registry.npmjs.org through grok's SOCKS5 proxy exception")
	}
}

// TestNetworkProxyMidTurnHotReloadAndRemoteRelay verifies:
//  1. Changing a provider's proxy while a turn is actively streaming over a SOCKS5
//     bridge does NOT sever the active HTTPS stream; once Turn 1 completes, the warm
//     process retires on idle, the retired SOCKS5 bridge closes its port, and Turn 2
//     seamlessly resumes conversation history on a new process using the new proxy.
//  2. Pairing a remote `work-mac` over `hermesh-relay`: setting a broken outbound
//     proxy (`127.0.0.1:1`) never disconnects the Relay control-plane, remote
//     sessions honor `work-mac`'s proxy & provider exceptions, and restarting
//     `work-mac`'s `hermeshd` restores SQLite proxy settings + SOCKS5 bridges on boot.
func TestNetworkProxyMidTurnHotReloadAndRemoteRelay(t *testing.T) {
	unixOnly(t, "uses POSIX scripts, node, and multi-daemon Unix sockets")
	if testing.Short() {
		t.Skip("e2e")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}

	dir := t.TempDir()
	pki := newRealTestPKI(t, dir, "api.llm-e2e.invalid")

	streamStarted := make(chan struct{})
	var streamStartOnce sync.Once
	releaseStream := make(chan struct{})

	tlsLn, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{pki.tlsCert},
		MinVersion:   tls.VersionTLS12,
	})
	if err != nil {
		t.Fatal(err)
	}
	tlsOriginAddr := tlsLn.Addr().String()
	tlsSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/stream":
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("chunk-1:"))
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				streamStartOnce.Do(func() { close(streamStarted) })
				<-releaseStream
				_, _ = w.Write([]byte("chunk-2-done"))
			default:
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			}
		}),
	}
	go func() { _ = tlsSrv.Serve(tlsLn) }()
	t.Cleanup(func() {
		select {
		case <-releaseStream:
		default:
			close(releaseStream)
		}
		_ = tlsSrv.Close()
		_ = tlsLn.Close()
	})

	routes := map[string]string{"api.llm-e2e.invalid": tlsOriginAddr}
	httpProxy := startRealHTTPConnectProxy(t, "http-u", "http-p", routes)
	socksProxy := startRealSOCKS5TunnelProxy(t, "socks-u", "socks-p", routes)

	streamOutFile := filepath.Join(dir, "midturn-stream.json")
	streamJS := filepath.Join(dir, "stream.mjs")
	if err := os.WriteFile(streamJS, []byte(fmt.Sprintf(`import fs from "node:fs";
const r = await fetch("https://api.llm-e2e.invalid/v1/stream");
const text = await r.text();
fs.writeFileSync(%q, JSON.stringify({
  ppid: process.ppid,
  httpsProxy: process.env.HTTPS_PROXY || "",
  status: r.status,
  body: text,
}));
process.exit(0);
`, streamOutFile)), 0o600); err != nil {
		t.Fatal(err)
	}

	turn2OutFile := filepath.Join(dir, "turn2.json")
	turn2JS := filepath.Join(dir, "turn2.mjs")
	if err := os.WriteFile(turn2JS, []byte(fmt.Sprintf(`import fs from "node:fs";
const r = await fetch("https://api.llm-e2e.invalid/v1/chat");
const body = await r.json();
fs.writeFileSync(%q, JSON.stringify({
  ppid: process.ppid,
  httpsProxy: process.env.HTTPS_PROXY || "",
  status: r.status,
  ok: body.ok,
}));
process.exit(0);
`, turn2OutFile)), 0o600); err != nil {
		t.Fatal(err)
	}

	bins := binaries(t)
	ownerEnv := append(isolateAgentsEnv(dir, "deepseek"),
		"SHELL=/bin/sh",
		"NODE_EXTRA_CA_CERTS="+pki.caFile,
		"HERMESH_DEEPSEEK_BIN="+filepath.Join(bins, "fakeacp"),
		"FAKE_ACP_STATE="+filepath.Join(dir, "owner-acp-state"),
		"HERMESH_TEST_PROXY_PROBE_URL=http://api.llm-e2e.invalid/probe",
	)
	w := newOwnerMac(t, ownerEnv, &localv1.GrantSpec{Agents: []string{"deepseek"}})
	ctx := context.Background()

	var ownerMachineID string
	eventually(t, 30*time.Second, "deepseek available on owner-mac", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil || len(res.Machines) == 0 {
			return false
		}
		ownerMachineID = res.Machines[0].MachineId
		for _, a := range res.Machines[0].Status.GetAgents() {
			if a.Name == "deepseek" && a.Available {
				return true
			}
		}
		return false
	})

	// Part A: Mid-turn hot-reload without dropping active SOCKS5 stream.
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: ownerMachineID,
		Agent:     "deepseek",
		Config: &identityv1.NetworkProxyConfig{
			Mode:     identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:      "socks5://" + socksProxy.addr,
			Username: "socks-u",
			Password: "socks-p",
		},
	}); err != nil {
		t.Fatal(err)
	}

	type asyncTurnResult struct {
		sess sessionJSON
		res  result
	}
	turn1Done := make(chan asyncTurnResult, 1)
	go func() {
		s, r := w.startSession(60*time.Second,
			"--agent", "deepseek",
			"--mode", "full-auto",
			"--wait",
			"--prompt", fmt.Sprintf("shell node %q\nsay turn1-complete", streamJS),
		)
		turn1Done <- asyncTurnResult{sess: s, res: r}
	}()

	select {
	case <-streamStarted:
	case <-time.After(30 * time.Second):
		t.Fatal("timed out waiting for Turn 1 active HTTPS stream over SOCKS5 bridge")
	}

	// Switch deepseek from SOCKS5 to HTTP CONNECT proxy WHILE Turn 1 is actively streaming!
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: ownerMachineID,
		Agent:     "deepseek",
		Config: &identityv1.NetworkProxyConfig{
			Mode:     identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:      httpProxy.addr,
			Username: "http-u",
			Password: "http-p",
		},
	}); err != nil {
		t.Fatalf("mid-turn SetNetworkProxy failed: %v", err)
	}

	// Give any premature bridge-closer a chance to misbehave before releasing the stream.
	time.Sleep(150 * time.Millisecond)
	close(releaseStream)

	t1 := <-turn1Done
	if t1.res.code != 0 || t1.sess.Status != "idle" || t1.sess.Result != "turn1-complete" {
		t.Fatalf("Turn 1 interrupted or failed during mid-turn proxy switch: sess=%+v out=%s err=%s", t1.sess, t1.res.stdout, t1.res.stderr)
	}

	var s1Out struct {
		PPID       int    `json:"ppid"`
		HTTPSProxy string `json:"httpsProxy"`
		Status     int    `json:"status"`
		Body       string `json:"body"`
	}
	if b, err := os.ReadFile(streamOutFile); err != nil || json.Unmarshal(b, &s1Out) != nil {
		t.Fatalf("read Turn 1 stream result: %v (%s)", err, b)
	}
	if s1Out.Status != 200 || s1Out.Body != "chunk-1:chunk-2-done" {
		t.Fatalf("Turn 1 stream corrupted during hot-reload: %+v", s1Out)
	}
	oldBridgeURL, err := url.Parse(s1Out.HTTPSProxy)
	if err != nil || oldBridgeURL.Host == "" {
		t.Fatalf("unexpected Turn 1 bridge URL: %q", s1Out.HTTPSProxy)
	}

	// Immediately send Turn 2 on the SAME session: the warm process from Turn 1 must
	// retire, conversation history must resume (`history: 2 turns`), and Turn 2 must
	// route through the NEW HTTP CONNECT proxy!
	socksBeforeTurn2 := socksProxy.count("api.llm-e2e.invalid")
	httpBeforeTurn2 := httpProxy.count("api.llm-e2e.invalid")
	t2Sess, t2Res := w.send(60*time.Second, t1.sess.SessionID, fmt.Sprintf("shell node %q\nhistory", turn2JS))
	if t2Res.code != 0 || t2Sess.Status != "idle" || t2Sess.Result != "history: 2 turns" {
		t.Fatalf("Turn 2 failed to resume session on new proxy: sess=%+v out=%s err=%s", t2Sess, t2Res.stdout, t2Res.stderr)
	}

	var s2Out struct {
		PPID       int    `json:"ppid"`
		HTTPSProxy string `json:"httpsProxy"`
		Status     int    `json:"status"`
		OK         bool   `json:"ok"`
	}
	if b, err := os.ReadFile(turn2OutFile); err != nil || json.Unmarshal(b, &s2Out) != nil {
		t.Fatalf("read Turn 2 result: %v (%s)", err, b)
	}
	if s2Out.Status != 200 || !s2Out.OK || httpProxy.count("api.llm-e2e.invalid") <= httpBeforeTurn2 || socksProxy.count("api.llm-e2e.invalid") != socksBeforeTurn2 {
		t.Fatalf("Turn 2 did not switch to new HTTP proxy: out=%+v http=%d->%d socks=%d->%d",
			s2Out, httpBeforeTurn2, httpProxy.count("api.llm-e2e.invalid"), socksBeforeTurn2, socksProxy.count("api.llm-e2e.invalid"))
	}
	if strings.Contains(s2Out.HTTPSProxy, oldBridgeURL.Host) {
		t.Fatalf("Turn 2 reused stale SOCKS5 bridge %q instead of new HTTP proxy %q", oldBridgeURL.Host, s2Out.HTTPSProxy)
	}

	// Retired SOCKS5 bridge listener must be closed once Turn 1 retired.
	eventually(t, 5*time.Second, "retired SOCKS5 bridge listener closed", func() bool {
		c, err := net.DialTimeout("tcp", oldBridgeURL.Host, 150*time.Millisecond)
		if err == nil {
			_ = c.Close()
			return false
		}
		return true
	})

	// Part B: Remote `work-mac` over Relay + Dead-Proxy Control-Plane Isolation + Restart Persistence.
	home, err := w.app.client.GetStatus(ctx, &localv1.GetStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	workEnv := append(isolateAgentsEnv(dir, "deepseek"),
		"SHELL=/bin/sh",
		"NODE_EXTRA_CA_CERTS="+pki.caFile,
		"HERMESH_DEEPSEEK_BIN="+filepath.Join(bins, "fakeacp"),
		"FAKE_ACP_STATE="+filepath.Join(dir, "work-acp-state"),
		"HERMESH_TEST_PROXY_PROBE_URL=http://api.llm-e2e.invalid/probe",
	)
	workClient, _ := w.otherMac("work-mac", workEnv)
	workDaemon := w.logs[len(w.logs)-1]
	workID := w.joinTyped(workClient, home, "work-mac").LocalMachineId

	remoteRepo := gitRepo(t, map[string]string{"README.md": "# remote\n"})
	var lastWorkState string
	workReady := false
	for deadline := time.Now().Add(12 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil {
			lastWorkState = fmt.Sprintf("err=%v", err)
			continue
		}
		for _, m := range res.Machines {
			if m.MachineId == workID {
				var names []string
				for _, a := range m.Status.GetAgents() {
					if a.Available {
						names = append(names, a.Name)
					}
				}
				lastWorkState = fmt.Sprintf("online=%v tunnel=%+v unreachable=%q hasStatus=%v avail=%v", m.Online, m.Tunnel, m.Unreachable, m.Status != nil, names)
				if m.Online && slices.Contains(names, "deepseek") {
					workReady = true
				}
			}
		}
		if workReady {
			break
		}
	}
	if !workReady {
		t.Fatalf("work-mac not ready: %s", lastWorkState)
	}
	if _, err := w.app.client.AddProject(ctx, &localv1.AddProjectRequest{
		MachineId: workID,
		ProjectId: "remote-demo",
		Path:      remoteRepo,
	}); err != nil {
		t.Fatalf("AddProject on work-mac: %v", err)
	}

	// 1. Dead outbound proxy safety net: setting 127.0.0.1:1 on remote work-mac MUST NOT
	//    sever work-mac's Relay control-plane or block subsequent admin recovery!
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: workID,
		Config: &identityv1.NetworkProxyConfig{
			Mode: identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:  "http://127.0.0.1:1",
		},
	}); err != nil {
		t.Fatalf("SetNetworkProxy dead port on work-mac: %v", err)
	}
	deadProbe, err := w.app.client.TestNetworkProxy(ctx, &localv1.TestNetworkProxyRequest{
		MachineId: workID,
		Config: &identityv1.NetworkProxyConfig{
			Mode: identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:  "http://127.0.0.1:1",
		},
	})
	if err != nil || deadProbe.GetOk() {
		t.Fatalf("expected dead proxy probe over Relay to return Ok=false without RPC error, got (%+v, %v)", deadProbe, err)
	}

	// 2. Recover remotely: configure work-mac Default = HTTP proxy + deepseek Exception = SOCKS5 proxy!
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: workID,
		Config: &identityv1.NetworkProxyConfig{
			Mode:     identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:      httpProxy.addr,
			Username: "http-u",
			Password: "http-p",
		},
	}); err != nil {
		t.Fatalf("recover work-mac default proxy: %v", err)
	}
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: workID,
		Agent:     "deepseek",
		Config: &identityv1.NetworkProxyConfig{
			Mode:     identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:      "socks5://" + socksProxy.addr,
			Username: "socks-u",
			Password: "socks-p",
		},
	}); err != nil {
		t.Fatalf("set work-mac deepseek SOCKS5 exception: %v", err)
	}

	remoteProbeOut := filepath.Join(dir, "remote-probe.json")
	remoteProbeJS := filepath.Join(dir, "remote-probe.mjs")
	if err := os.WriteFile(remoteProbeJS, []byte(fmt.Sprintf(`import fs from "node:fs";
const r = await fetch("https://api.llm-e2e.invalid/v1/chat");
const body = await r.json();
fs.writeFileSync(%q, JSON.stringify({ status: r.status, ok: body.ok, proxy: process.env.HTTPS_PROXY || "" }));
process.exit(0);
`, remoteProbeOut)), 0o600); err != nil {
		t.Fatal(err)
	}

	socksBeforeRemote := socksProxy.count("api.llm-e2e.invalid")
	rRemote1 := w.cli(60*time.Second, "session", "start", "--project", "work-mac/remote-demo", "--agent", "deepseek", "--mode", "full-auto", "--wait", "-o", "json", "--prompt", fmt.Sprintf("shell node %q\nsay remote-ok-1", remoteProbeJS))
	if rRemote1.code != 0 || firstSession(rRemote1.stdout).Result != "remote-ok-1" || socksProxy.count("api.llm-e2e.invalid") <= socksBeforeRemote {
		t.Fatalf("remote work-mac session before restart failed: res=%+v socks=%d->%d", rRemote1, socksBeforeRemote, socksProxy.count("api.llm-e2e.invalid"))
	}

	// 3. Stop work-mac's hermeshd completely and restart it: persisted SQLite proxy config
	//    and on-demand SOCKS5 bridge must come back automatically without reconfiguration!
	workDaemon.stop()
	eventually(t, 30*time.Second, "work-mac offline after stop", func() bool {
		res, _ := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		for _, m := range res.GetMachines() {
			if m.MachineId == workID {
				return !m.Online
			}
		}
		return false
	})

	_, _ = w.otherMac("work-mac", workEnv)
	eventually(t, 60*time.Second, "work-mac back online with persisted proxy status", func() bool {
		res, _ := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		for _, m := range res.GetMachines() {
			if m.MachineId == workID && m.Online {
				np := m.Status.GetNetworkProxy()
				var dsProxy *machinev1.NetworkProxyStatus
				for _, a := range m.Status.GetAgents() {
					if a.Name == "deepseek" && a.Available {
						dsProxy = a.GetNetworkProxy()
					}
				}
				return np.GetMode() == identityv1.ProxyMode_PROXY_MODE_CUSTOM &&
					np.GetHasPassword() &&
					dsProxy.GetMode() == identityv1.ProxyMode_PROXY_MODE_CUSTOM &&
					dsProxy.GetHasPassword()
			}
		}
		return false
	})

	_ = os.Remove(remoteProbeOut)
	socksBeforeRestartRun := socksProxy.count("api.llm-e2e.invalid")
	rRemote2 := w.cli(60*time.Second, "session", "start", "--project", "work-mac/remote-demo", "--agent", "deepseek", "--mode", "full-auto", "--wait", "-o", "json", "--prompt", fmt.Sprintf("shell node %q\nsay remote-ok-after-restart", remoteProbeJS))
	if rRemote2.code != 0 || firstSession(rRemote2.stdout).Result != "remote-ok-after-restart" || socksProxy.count("api.llm-e2e.invalid") <= socksBeforeRestartRun {
		t.Fatalf("remote work-mac session after daemon restart did not route through persisted SOCKS5 proxy: res=%+v socks=%d->%d",
			rRemote2, socksBeforeRestartRun, socksProxy.count("api.llm-e2e.invalid"))
	}
}

// TestNetworkProxyFullConfigurationMatrix exhaustively verifies every user-facing
// proxy configuration combination end-to-end without touching Claude:
//   - Full 3x3 matrix: (System / Custom / Direct) x (Inherit / Custom / Direct)
//     across codex, deepseek, and gemini
//   - System mode with missing NO_PROXY (loopback 127.0.0.1 protection) AND
//     System mode with SOCKS5-only ALL_PROXY (transparent HTTP bridge)
//   - All 4 proxy URL schemes: http://, https:// (TLS proxy), socks5://, socks5h://
//   - Full credential lifecycle: unauthenticated HTTP & SOCKS5 -> auth ON ->
//     password rotation -> keep_password=true -> Custom->Direct->Custom mode
//     round-trip preserving password -> auth OFF -> exception removal (Follow Default)
//   - Independent Bypass Lists between Environment Default and Provider Exceptions.
func TestNetworkProxyFullConfigurationMatrix(t *testing.T) {
	unixOnly(t, "uses POSIX scripts, node, and curl")
	if testing.Short() {
		t.Skip("e2e")
	}
	for _, tool := range []string{"node", "curl"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}

	dir := t.TempDir()
	pki := newRealTestPKI(t, dir,
		"api.matrix-e2e.invalid",
		"app.default-only.corp",
		"app.gemini-only.corp",
		"localhost",
	)

	// Origin TLS server reachable ONLY via the configured proxies.
	originLn, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{pki.tlsCert},
		MinVersion:   tls.VersionTLS12,
	})
	if err != nil {
		t.Fatal(err)
	}
	originAddr := originLn.Addr().String()
	originSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "path": r.URL.Path})
		}),
	}
	go func() { _ = originSrv.Serve(originLn) }()
	t.Cleanup(func() { _ = originSrv.Close(); _ = originLn.Close() })

	// Direct-only TLS server on 127.0.0.1:<directPort> NOT mapped in any proxy
	// (succeeds ONLY when bypassed via loopback / NO_PROXY / Direct mode!).
	directLn, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{pki.tlsCert},
		MinVersion:   tls.VersionTLS12,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, directPort, _ := net.SplitHostPort(directLn.Addr().String())
	directSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("direct-ok"))
		}),
	}
	go func() { _ = directSrv.Serve(directLn) }()
	t.Cleanup(func() { _ = directSrv.Close(); _ = directLn.Close() })

	routes := map[string]string{"api.matrix-e2e.invalid": originAddr}
	sysProxy := startRealHTTPConnectProxy(t, "", "", routes)                                     // System HTTP proxy (no auth)
	httpNoAuth := startRealHTTPConnectProxy(t, "", "", routes)                                   // Custom HTTP proxy (no auth)
	httpsTLSProxy := startRealHTTPSConnectProxy(t, "tls-user", "tls-pass1", routes, pki.tlsCert) // Custom HTTPS TLS proxy (auth + rotation)
	socksNoAuth := startRealSOCKS5TunnelProxy(t, "", "", routes)                                 // Unauthenticated SOCKS5 proxy
	socks5hAuth := startRealSOCKS5TunnelProxy(t, "s5-user", "s5-pass", routes)                   // Authenticated socks5h:// proxy

	probeOut := filepath.Join(dir, "matrix-probe.json")
	probeScript := filepath.Join(dir, "matrix-probe.mjs")
	if err := os.WriteFile(probeScript, []byte(fmt.Sprintf(`import fs from "node:fs";
import { execFileSync } from "node:child_process";

const rec = {
  httpsProxy: process.env.HTTPS_PROXY || "",
  noProxy: process.env.NO_PROXY || "",
  nodeEnvProxy: process.env.NODE_USE_ENV_PROXY || "",
  extStatus: 0,
  loopback: "",
  defaultBypass: "",
  geminiBypass: "",
};

try {
  const r = await fetch("https://api.matrix-e2e.invalid/v1/ping", { signal: AbortSignal.timeout(5000) });
  rec.extStatus = r.status;
} catch (e) {
  rec.extErr = String(e?.cause || e);
}

try {
  const rl = await fetch("https://127.0.0.1:%s/local", { signal: AbortSignal.timeout(5000) });
  rec.loopback = await rl.text();
} catch (e) {
  rec.loopbackErr = String(e?.cause || e);
}

for (const [key, host] of [["defaultBypass", "app.default-only.corp"], ["geminiBypass", "app.gemini-only.corp"]]) {
  try {
    rec[key] = execFileSync("curl", [
      "-fsS",
      "--max-time", "3",
      "--cacert", %q,
      "--resolve", host + ":%s:127.0.0.1",
      "https://" + host + ":%s/check",
    ], { encoding: "utf8" }).trim();
  } catch {
    rec[key] = "proxied-502";
  }
}

fs.writeFileSync(%q, JSON.stringify(rec));
process.exit(0);
`, directPort, pki.caFile, directPort, directPort, probeOut)), 0o600); err != nil {
		t.Fatal(err)
	}

	bins := binaries(t)
	codexWrap := filepath.Join(dir, "codex-matrix")
	if err := os.WriteFile(codexWrap, []byte(fmt.Sprintf(`#!/bin/sh
case "$1" in
--version) echo "codex-cli 0.164.0";;
login) echo "Logged in using ChatGPT";;
*)
  node %q </dev/null >/dev/null 2>&1
  exec %q "$@"
  ;;
esac
`, probeScript, filepath.Join(bins, "fakecodex"))), 0o755); err != nil {
		t.Fatal(err)
	}

	isoHome := filepath.Join(dir, "home")
	if err := os.MkdirAll(isoHome, 0o755); err != nil {
		t.Fatal(err)
	}

	// Start owner-mac with sysProxy in HTTPS_PROXY/HTTP_PROXY and NO_PROXY=""
	// to test real System mode + missing-NO_PROXY loopback protection!
	daemonEnv := append(isolateAgentsEnv(dir, "codex", "deepseek", "gemini"),
		"HOME="+isoHome,
		"SHELL=/bin/sh",
		"NODE_EXTRA_CA_CERTS="+pki.caFile,
		"SSL_CERT_FILE="+pki.caFile,
		"HERMESH_TEST_PROXY_PROBE_URL=https://api.matrix-e2e.invalid/v1/ping",
		"HTTP_PROXY=http://"+sysProxy.addr,
		"http_proxy=http://"+sysProxy.addr,
		"HTTPS_PROXY=http://"+sysProxy.addr,
		"https_proxy=http://"+sysProxy.addr,
		"ALL_PROXY=",
		"all_proxy=",
		"NO_PROXY=",
		"no_proxy=",
		"HERMESH_CODEX_BIN="+codexWrap,
		"HERMESH_DEEPSEEK_BIN="+filepath.Join(bins, "fakeacp"),
		"HERMESH_GEMINI_BIN="+filepath.Join(bins, "fakeacp"),
		"FAKE_ACP_STATE="+filepath.Join(dir, "acp-state"),
	)
	w := newOwnerMac(t, daemonEnv, &localv1.GrantSpec{Agents: []string{"codex", "deepseek", "gemini"}})
	ctx := context.Background()

	var machineID string
	eventually(t, 30*time.Second, "codex, deepseek, and gemini ready", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil || len(res.Machines) == 0 {
			return false
		}
		machineID = res.Machines[0].MachineId
		ready := map[string]bool{}
		for _, a := range res.Machines[0].Status.GetAgents() {
			if a.Available {
				ready[a.Name] = true
			}
		}
		return ready["codex"] && ready["deepseek"] && ready["gemini"]
	})

	type probeResult struct {
		HTTPSProxy    string `json:"httpsProxy"`
		NoProxy       string `json:"noProxy"`
		NodeEnvProxy  string `json:"nodeEnvProxy"`
		ExtStatus     int    `json:"extStatus"`
		Loopback      string `json:"loopback"`
		DefaultBypass string `json:"defaultBypass"`
		GeminiBypass  string `json:"geminiBypass"`
	}
	runAgentProbe := func(project, agent string) probeResult {
		t.Helper()
		_ = os.Remove(probeOut)
		var r result
		if agent == "codex" {
			r = w.cli(60*time.Second, "session", "start", "--project", project, "--agent", "codex", "--wait", "-o", "json", "--prompt", "hi")
		} else {
			r = w.cli(60*time.Second, "session", "start", "--project", project, "--agent", agent, "--mode", "full-auto", "--wait", "-o", "json", "--prompt", fmt.Sprintf("shell node %q\nsay ok", probeScript))
		}
		if r.code != 0 || firstSession(r.stdout).Status != "idle" {
			t.Fatalf("runAgentProbe(%s, %s) failed: code=%d out=%s err=%s", project, agent, r.code, r.stdout, r.stderr)
		}
		b, err := os.ReadFile(probeOut)
		if err != nil {
			t.Fatalf("missing probe output for %s: %v", agent, err)
		}
		var pr probeResult
		if err := json.Unmarshal(b, &pr); err != nil {
			t.Fatalf("decode probe output %q: %v", b, err)
		}
		return pr
	}

	// Verify UI "Test Connection" RPC across System, Direct, HTTP, HTTPS (TLS), SOCKS5, SOCKS5h, and wrong-password 407!
	for _, tc := range []struct {
		name   string
		cfg    *identityv1.NetworkProxyConfig
		wantOK bool
	}{
		{"System", &identityv1.NetworkProxyConfig{Mode: identityv1.ProxyMode_PROXY_MODE_SYSTEM}, true},
		{"Direct (unroutable origin)", &identityv1.NetworkProxyConfig{Mode: identityv1.ProxyMode_PROXY_MODE_DIRECT}, false},
		{"HTTP no-auth", &identityv1.NetworkProxyConfig{Mode: identityv1.ProxyMode_PROXY_MODE_CUSTOM, Url: httpNoAuth.addr}, true},
		{"HTTPS TLS auth", &identityv1.NetworkProxyConfig{Mode: identityv1.ProxyMode_PROXY_MODE_CUSTOM, Url: "https://" + httpsTLSProxy.addr, Username: "tls-user", Password: "tls-pass1"}, true},
		{"HTTPS TLS bad password", &identityv1.NetworkProxyConfig{Mode: identityv1.ProxyMode_PROXY_MODE_CUSTOM, Url: "https://" + httpsTLSProxy.addr, Username: "tls-user", Password: "wrong-secret"}, false},
		{"SOCKS5 no-auth", &identityv1.NetworkProxyConfig{Mode: identityv1.ProxyMode_PROXY_MODE_CUSTOM, Url: "socks5://" + socksNoAuth.addr}, true},
		{"SOCKS5h embedded auth", &identityv1.NetworkProxyConfig{Mode: identityv1.ProxyMode_PROXY_MODE_CUSTOM, Url: fmt.Sprintf("socks5h://s5-user:s5-pass@%s", socks5hAuth.addr)}, true},
	} {
		tr, err := w.app.client.TestNetworkProxy(ctx, &localv1.TestNetworkProxyRequest{
			MachineId: machineID,
			Config:    tc.cfg,
		})
		if err != nil || tr.Ok != tc.wantOK || strings.Contains(tr.Detail, "wrong-secret") {
			t.Fatalf("TestNetworkProxy(%s): got (%+v, %v), wantOK=%v", tc.name, tr, err, tc.wantOK)
		}
	}

	// Set initial Provider Exceptions for Row 1:
	//   - deepseek -> Always Direct
	//   - gemini   -> Unauthenticated SOCKS5 (socks5://)
	//   - codex    -> Follow Default (Inherit)
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Agent:     "deepseek",
		Config:    &identityv1.NetworkProxyConfig{Mode: identityv1.ProxyMode_PROXY_MODE_DIRECT},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Agent:     "gemini",
		Config: &identityv1.NetworkProxyConfig{
			Mode: identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:  "socks5://" + socksNoAuth.addr,
		},
	}); err != nil {
		t.Fatal(err)
	}

	// =========================================================================
	// ROW 1: Default = SYSTEM (sysProxy active in env, NO_PROXY initially empty)
	// =========================================================================
	sysBefore := sysProxy.count("api.matrix-e2e.invalid")
	rSysCodex := runAgentProbe("demo", "codex")
	if rSysCodex.ExtStatus != 200 || sysProxy.count("api.matrix-e2e.invalid") <= sysBefore || rSysCodex.Loopback != "direct-ok" {
		t.Fatalf("(1,1) System x Inherit failed or broke 127.0.0.1 loopback: %+v", rSysCodex)
	}

	sysBefore = sysProxy.count("api.matrix-e2e.invalid")
	rSysDirect := runAgentProbe("demo", "deepseek")
	if rSysDirect.ExtStatus != 0 || sysProxy.count("api.matrix-e2e.invalid") != sysBefore || rSysDirect.NoProxy != "*" || rSysDirect.Loopback != "direct-ok" {
		t.Fatalf("(1,2) System x Direct leaked into sysProxy: %+v", rSysDirect)
	}

	sysBefore = sysProxy.count("api.matrix-e2e.invalid")
	socksNoAuthBefore := socksNoAuth.count("api.matrix-e2e.invalid")
	rSysCustom := runAgentProbe("demo", "gemini")
	if rSysCustom.ExtStatus != 200 || socksNoAuth.count("api.matrix-e2e.invalid") <= socksNoAuthBefore || sysProxy.count("api.matrix-e2e.invalid") != sysBefore {
		t.Fatalf("(1,3) System x Unauthenticated SOCKS5 Custom failed: %+v", rSysCustom)
	}
	// Unauthenticated SOCKS5 bridge URL should be plain http://127.0.0.1:<port> without Basic Auth token.
	if strings.Contains(rSysCustom.HTTPSProxy, "@") {
		t.Fatalf("expected unauthenticated SOCKS5 bridge URL without userinfo, got %q", rSysCustom.HTTPSProxy)
	}

	// =========================================================================
	// ROW 2: Default = CUSTOM (unauth http:// -> auth https:// TLS proxy + rotation + bypass isolation)
	// =========================================================================
	// 2a. Unauthenticated HTTP proxy on Default Connection.
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Config: &identityv1.NetworkProxyConfig{
			Mode: identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:  httpNoAuth.addr,
		},
	}); err != nil {
		t.Fatal(err)
	}
	noAuthBefore := httpNoAuth.count("api.matrix-e2e.invalid")
	if r := runAgentProbe("demo", "codex"); r.ExtStatus != 200 || httpNoAuth.count("api.matrix-e2e.invalid") <= noAuthBefore {
		t.Fatalf("(2a) Custom unauthenticated HTTP proxy failed: %+v", r)
	}

	// 2b. Switch Default to https:// (TLS-wrapped proxy) with Basic Auth + password rotation + keep_password + BypassList!
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Config: &identityv1.NetworkProxyConfig{
			Mode:     identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:      "https://" + httpsTLSProxy.addr,
			Username: "tls-user",
			Password: "tls-pass1",
		},
	}); err != nil {
		t.Fatalf("SetNetworkProxy https:// TLS proxy: %v", err)
	}
	tlsBefore := httpsTLSProxy.count("api.matrix-e2e.invalid")
	if r := runAgentProbe("demo", "codex"); r.ExtStatus != 200 || httpsTLSProxy.count("api.matrix-e2e.invalid") <= tlsBefore {
		t.Fatalf("(2b) Custom https:// TLS proxy failed: %+v", r)
	}

	// Rotate upstream proxy password to tls-pass2 -> update Hermesh password -> update BypassList with keep_password=true!
	httpsTLSProxy.setAuth("tls-user", "tls-pass2")
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Config: &identityv1.NetworkProxyConfig{
			Mode:     identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:      "https://" + httpsTLSProxy.addr,
			Username: "tls-user",
			Password: "tls-pass2",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Config: &identityv1.NetworkProxyConfig{
			Mode:         identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:          "https://" + httpsTLSProxy.addr,
			Username:     "tls-user",
			KeepPassword: true,
			BypassList:   []string{"*.default-only.corp", "git.corp.local:8443", "10.0.0.0/8"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Switch gemini exception to socks5h:// with embedded user:pass@ URL and its OWN BypassList!
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Agent:     "gemini",
		Config: &identityv1.NetworkProxyConfig{
			Mode:       identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:        fmt.Sprintf("socks5h://s5-user:s5-pass@%s", socks5hAuth.addr),
			BypassList: []string{"*.gemini-only.corp"},
		},
	}); err != nil {
		t.Fatalf("SetNetworkProxy gemini socks5h: %v", err)
	}

	// Verify (2,1) Custom x Inherit (codex): uses httpsTLSProxy + honors *.default-only.corp ONLY.
	tlsBefore = httpsTLSProxy.count("api.matrix-e2e.invalid")
	rCustInherit := runAgentProbe("demo", "codex")
	if rCustInherit.ExtStatus != 200 || httpsTLSProxy.count("api.matrix-e2e.invalid") <= tlsBefore {
		t.Fatalf("(2,1) Custom x Inherit after password rotation failed: %+v", rCustInherit)
	}
	if rCustInherit.DefaultBypass != "direct-ok" || rCustInherit.GeminiBypass != "proxied-502" {
		t.Fatalf("(2,1) Default bypass list leaked or failed: %+v", rCustInherit)
	}
	if !strings.Contains(rCustInherit.NoProxy, "git.corp.local:8443") || !strings.Contains(rCustInherit.NoProxy, "10.0.0.0/8") {
		t.Fatalf("(2,1) Expected host:port and CIDR in NO_PROXY: %q", rCustInherit.NoProxy)
	}

	// Verify (2,2) Custom x Direct (deepseek): bypasses httpsTLSProxy completely.
	tlsBefore = httpsTLSProxy.count("api.matrix-e2e.invalid")
	rCustDirect := runAgentProbe("demo", "deepseek")
	if rCustDirect.ExtStatus != 0 || httpsTLSProxy.count("api.matrix-e2e.invalid") != tlsBefore || rCustDirect.NoProxy != "*" {
		t.Fatalf("(2,2) Custom x Direct leaked into httpsTLSProxy: %+v", rCustDirect)
	}

	// Verify (2,3) Custom x Custom (gemini): uses socks5hAuth + honors *.gemini-only.corp ONLY (NOT *.default-only.corp!).
	s5hBefore := socks5hAuth.count("api.matrix-e2e.invalid")
	rCustCustom := runAgentProbe("demo", "gemini")
	if rCustCustom.ExtStatus != 200 || socks5hAuth.count("api.matrix-e2e.invalid") <= s5hBefore {
		t.Fatalf("(2,3) Custom x Custom (socks5h://) failed: %+v", rCustCustom)
	}
	if rCustCustom.GeminiBypass != "direct-ok" || rCustCustom.DefaultBypass != "proxied-502" {
		t.Fatalf("(2,3) Per-provider bypass list was not isolated from Default bypass list: %+v", rCustCustom)
	}

	// =========================================================================
	// ROW 3: Default = DIRECT (sysProxy still in daemon startup env!)
	// =========================================================================
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Config:    &identityv1.NetworkProxyConfig{Mode: identityv1.ProxyMode_PROXY_MODE_DIRECT},
	}); err != nil {
		t.Fatal(err)
	}

	sysBefore = sysProxy.count("api.matrix-e2e.invalid")
	tlsBefore = httpsTLSProxy.count("api.matrix-e2e.invalid")
	if r := runAgentProbe("demo", "codex"); r.ExtStatus != 0 || r.NoProxy != "*" || sysProxy.count("api.matrix-e2e.invalid") != sysBefore || httpsTLSProxy.count("api.matrix-e2e.invalid") != tlsBefore {
		t.Fatalf("(3,1) Direct x Inherit leaked proxy: %+v", r)
	}
	if r := runAgentProbe("demo", "deepseek"); r.ExtStatus != 0 || r.NoProxy != "*" {
		t.Fatalf("(3,2) Direct x Direct leaked proxy: %+v", r)
	}
	s5hBefore = socks5hAuth.count("api.matrix-e2e.invalid")
	if r := runAgentProbe("demo", "gemini"); r.ExtStatus != 200 || socks5hAuth.count("api.matrix-e2e.invalid") <= s5hBefore {
		t.Fatalf("(3,3) Direct x Custom failed to keep gemini's socks5h exception active: %+v", r)
	}

	// =========================================================================
	// LIFECYCLE: Mode round-trip (Direct -> Custom with keep_password=true),
	//            Exception Removal (Follow Default), and Toggling Auth OFF!
	// =========================================================================
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Config: &identityv1.NetworkProxyConfig{
			Mode:         identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:          "https://" + httpsTLSProxy.addr,
			Username:     "tls-user",
			KeepPassword: true,
			BypassList:   []string{"*.default-only.corp"},
		},
	}); err != nil {
		t.Fatalf("Direct -> Custom round-trip with keep_password failed: %v", err)
	}
	// Remove both gemini and deepseek exceptions -> both must immediately follow Default (httpsTLSProxy)!
	for _, ag := range []string{"gemini", "deepseek"} {
		if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
			MachineId: machineID,
			Agent:     ag,
			Config:    &identityv1.NetworkProxyConfig{Mode: identityv1.ProxyMode_PROXY_MODE_UNSPECIFIED},
		}); err != nil {
			t.Fatalf("remove %s exception: %v", ag, err)
		}
	}
	for _, ag := range []string{"gemini", "deepseek"} {
		before := httpsTLSProxy.count("api.matrix-e2e.invalid")
		if r := runAgentProbe("demo", ag); r.ExtStatus != 200 || httpsTLSProxy.count("api.matrix-e2e.invalid") <= before {
			t.Fatalf("after removing exception, %s did not fall back to Default httpsTLSProxy: %+v", ag, r)
		}
	}

	// Toggle Authentication OFF on httpsTLSProxy (server also disables auth) -> HasPassword becomes false!
	httpsTLSProxy.setAuth("", "")
	if _, err := w.app.client.SetNetworkProxy(ctx, &localv1.SetNetworkProxyRequest{
		MachineId: machineID,
		Config: &identityv1.NetworkProxyConfig{
			Mode: identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			Url:  "https://" + httpsTLSProxy.addr,
		},
	}); err != nil {
		t.Fatalf("toggle auth off: %v", err)
	}
	eventually(t, 10*time.Second, "HasPassword cleared when auth turned off", func() bool {
		res, _ := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		return len(res.GetMachines()) > 0 && !res.Machines[0].Status.GetNetworkProxy().GetHasPassword() && res.Machines[0].Status.GetNetworkProxy().GetUsername() == ""
	})
	tlsBefore = httpsTLSProxy.count("api.matrix-e2e.invalid")
	if r := runAgentProbe("demo", "codex"); r.ExtStatus != 200 || httpsTLSProxy.count("api.matrix-e2e.invalid") <= tlsBefore {
		t.Fatalf("codex failed after toggling auth off: %+v", r)
	}

	// =========================================================================
	// BONUS: System mode with SOCKS5-only ALL_PROXY (e.g. macOS SOCKS5 system proxy)
	// =========================================================================
	home, err := w.app.client.GetStatus(ctx, &localv1.GetStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	socksSysEnv := append(isolateAgentsEnv(dir, "gemini"),
		"HOME="+isoHome,
		"SHELL=/bin/sh",
		"NODE_EXTRA_CA_CERTS="+pki.caFile,
		"HTTP_PROXY=",
		"http_proxy=",
		"HTTPS_PROXY=",
		"https_proxy=",
		"ALL_PROXY=socks5://"+socksNoAuth.addr,
		"all_proxy=socks5://"+socksNoAuth.addr,
		"NO_PROXY=",
		"no_proxy=",
		"HERMESH_GEMINI_BIN="+filepath.Join(bins, "fakeacp"),
		"FAKE_ACP_STATE="+filepath.Join(dir, "socks-sys-acp"),
	)
	socksSysClient, _ := w.otherMac("socks-sys-mac", socksSysEnv)
	socksSysID := w.joinTyped(socksSysClient, home, "socks-sys-mac").LocalMachineId
	socksSysRepo := gitRepo(t, map[string]string{"README.md": "# socks-sys\n"})
	eventually(t, 30*time.Second, "socks-sys-mac online with gemini and detected socks5 system proxy", func() bool {
		res, _ := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		for _, m := range res.GetMachines() {
			if m.MachineId == socksSysID && m.Online {
				if m.Status.GetNetworkProxy().GetDetectedSystemUrl() != "socks5://"+socksNoAuth.addr {
					return false
				}
				for _, a := range m.Status.GetAgents() {
					if a.Name == "gemini" && a.Available {
						return true
					}
				}
			}
		}
		return false
	})
	if _, err := w.app.client.AddProject(ctx, &localv1.AddProjectRequest{
		MachineId: socksSysID,
		ProjectId: "sys-demo",
		Path:      socksSysRepo,
	}); err != nil {
		t.Fatal(err)
	}
	socksNoAuthBefore = socksNoAuth.count("api.matrix-e2e.invalid")
	rSysSOCKS := runAgentProbe("socks-sys-mac/sys-demo", "gemini")
	if rSysSOCKS.ExtStatus != 200 || socksNoAuth.count("api.matrix-e2e.invalid") <= socksNoAuthBefore || rSysSOCKS.Loopback != "direct-ok" {
		t.Fatalf("System mode with ALL_PROXY=socks5:// did not auto-bridge for Node: %+v", rSysSOCKS)
	}
}
