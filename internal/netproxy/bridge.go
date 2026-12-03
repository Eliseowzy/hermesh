package netproxy

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	xproxy "golang.org/x/net/proxy"
)

// Bridge runs a local loopback (127.0.0.1:ephemeral) HTTP CONNECT and HTTP
// forwarding proxy backed by an upstream SOCKS5 or HTTPS (TLS) proxy server.
// Domain names in CONNECT requests are passed straight upstream without local
// DNS lookup, and Node/CLI runtimes that fail on SOCKS5 or IP-literal HTTPS
// proxies speak standard HTTP CONNECT over loopback. When the upstream server
// uses credentials, Bridge requires a random per-instance Basic Auth token so
// local multi-user processes cannot piggyback on the upstream proxy and the
// upstream password never enters child env vars.
type Bridge struct {
	ln          net.Listener
	srv         *http.Server
	tr          *http.Transport
	connectDial func(ctx context.Context, network, addr string) (net.Conn, error)
	httpURL     string
	authHdr     string
	mu          sync.Mutex
	closed      bool
	conns       map[net.Conn]struct{}
	closeOnce   sync.Once
}

func startBridge(key bridgeKey) (*Bridge, error) {
	var localToken string
	var expectedAuth string
	if key.user != "" {
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, err
		}
		localToken = hex.EncodeToString(b[:])
		expectedAuth = "Basic " + base64.StdEncoding.EncodeToString([]byte("hermesh:"+localToken))
	}

	netDialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}

	var connectDial func(ctx context.Context, network, addr string) (net.Conn, error)
	var tr *http.Transport

	switch key.scheme {
	case "https":
		tlsCfg := tlsConfigWithCAFile(nil, key.caFile)
		var upstreamAuth string
		var upstreamURL *url.URL
		if key.user != "" {
			upstreamAuth = "Basic " + base64.StdEncoding.EncodeToString([]byte(key.user+":"+key.pass))
			upstreamURL = &url.URL{
				Scheme: "https",
				User:   url.UserPassword(key.user, key.pass),
				Host:   key.addr,
			}
		} else {
			upstreamURL = &url.URL{
				Scheme: "https",
				Host:   key.addr,
			}
		}
		connectDial = func(ctx context.Context, network, target string) (net.Conn, error) {
			return dialHTTPSConnectProxy(ctx, netDialer, tlsCfg, key.addr, upstreamAuth, target)
		}
		tr = &http.Transport{
			Proxy:                 http.ProxyURL(upstreamURL),
			DialContext:           netDialer.DialContext,
			TLSClientConfig:       tlsCfg,
			ForceAttemptHTTP2:     false,
			MaxIdleConns:          32,
			IdleConnTimeout:       60 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}

	default: // "socks5"
		var socksAuth *xproxy.Auth
		if key.user != "" {
			socksAuth = &xproxy.Auth{User: key.user, Password: key.pass}
		}
		dialer, err := xproxy.SOCKS5("tcp", key.addr, socksAuth, netDialer)
		if err != nil {
			return nil, err
		}
		connectDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if cd, ok := dialer.(xproxy.ContextDialer); ok {
				return cd.DialContext(ctx, network, addr)
			}
			return dialer.Dial(network, addr)
		}
		tr = &http.Transport{
			DialContext:           connectDial,
			ForceAttemptHTTP2:     false,
			MaxIdleConns:          32,
			IdleConnTimeout:       60 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}

	br := &Bridge{
		ln:          ln,
		tr:          tr,
		connectDial: connectDial,
		authHdr:     expectedAuth,
		conns:       make(map[net.Conn]struct{}),
	}
	if localToken != "" {
		u := &url.URL{
			Scheme: "http",
			User:   url.UserPassword("hermesh", localToken),
			Host:   ln.Addr().String(),
		}
		br.httpURL = u.String()
	} else {
		br.httpURL = "http://" + ln.Addr().String()
	}

	br.srv = &http.Server{
		Handler:           http.HandlerFunc(br.serveHTTP),
		ReadHeaderTimeout: 15 * time.Second,
	}
	go func() {
		_ = br.srv.Serve(ln)
	}()
	return br, nil
}

// HTTPURL returns the loopback HTTP proxy URL for child processes.
func (b *Bridge) HTTPURL() string {
	return b.httpURL
}

func (b *Bridge) Close() error {
	var err error
	b.closeOnce.Do(func() {
		b.mu.Lock()
		b.closed = true
		active := make([]net.Conn, 0, len(b.conns))
		for c := range b.conns {
			active = append(active, c)
		}
		b.conns = nil
		b.mu.Unlock()

		for _, c := range active {
			_ = c.Close()
		}
		b.tr.CloseIdleConnections()
		err = b.srv.Close()
		_ = b.ln.Close()
	})
	return err
}

func (b *Bridge) trackConn(c net.Conn, add bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if add {
		if b.closed {
			return false
		}
		b.conns[c] = struct{}{}
		return true
	}
	if b.conns != nil {
		delete(b.conns, c)
	}
	return true
}

func (b *Bridge) authorized(r *http.Request) bool {
	if b.authHdr == "" {
		return true
	}
	got := strings.TrimSpace(r.Header.Get("Proxy-Authorization"))
	return len(got) == len(b.authHdr) && subtle.ConstantTimeCompare([]byte(got), []byte(b.authHdr)) == 1
}

func (b *Bridge) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if !b.authorized(r) {
		w.Header().Set("Proxy-Authenticate", `Basic realm="hermesh-proxy"`)
		http.Error(w, "Proxy Authentication Required", http.StatusProxyAuthRequired)
		return
	}

	if r.Method == http.MethodConnect {
		b.handleConnect(w, r)
		return
	}
	b.handleHTTP(w, r)
}

func (b *Bridge) handleConnect(w http.ResponseWriter, r *http.Request) {
	target := r.Host
	if _, _, err := net.SplitHostPort(target); err != nil {
		target = net.JoinHostPort(target, "443")
	}

	upConn, err := b.connectDial(r.Context(), "tcp", target)
	if err != nil {
		http.Error(w, RedactString(err.Error()), http.StatusBadGateway)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upConn.Close()
		http.Error(w, "hijacking not supported", http.StatusInternalServerError)
		return
	}
	clientConn, clientBuf, err := hj.Hijack()
	if err != nil {
		_ = upConn.Close()
		return
	}
	_ = clientConn.SetDeadline(time.Time{})
	if !b.trackConn(clientConn, true) || !b.trackConn(upConn, true) {
		b.trackConn(clientConn, false)
		b.trackConn(upConn, false)
		_ = clientConn.Close()
		_ = upConn.Close()
		return
	}
	defer func() {
		b.trackConn(clientConn, false)
		b.trackConn(upConn, false)
		_ = clientConn.Close()
		_ = upConn.Close()
	}()

	if _, err := io.WriteString(clientConn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		_ = clientConn.Close()
		_ = upConn.Close()
		return
	}

	if clientBuf != nil && clientBuf.Reader.Buffered() > 0 {
		buffered := make([]byte, clientBuf.Reader.Buffered())
		n, _ := clientBuf.Read(buffered)
		if n > 0 {
			if _, wErr := upConn.Write(buffered[:n]); wErr != nil {
				_ = clientConn.Close()
				_ = upConn.Close()
				return
			}
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)
	pipe := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		} else {
			_ = dst.Close()
		}
	}
	go pipe(upConn, clientConn)
	go pipe(clientConn, upConn)
	wg.Wait()
	_ = clientConn.Close()
	_ = upConn.Close()
}

func (b *Bridge) handleHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL == nil || (r.URL.Scheme != "http" && r.URL.Scheme != "https") || r.URL.Host == "" {
		http.Error(w, "bad proxy request", http.StatusBadRequest)
		return
	}
	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	outReq.Header.Del("Proxy-Authorization")
	outReq.Header.Del("Proxy-Connection")

	resp, err := b.tr.RoundTrip(outReq)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			http.Error(w, RedactString(err.Error()), http.StatusBadGateway)
		}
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
}

type prefixConn struct {
	net.Conn
	r io.Reader
}

func (p *prefixConn) Read(b []byte) (int, error) {
	return p.r.Read(b)
}

func dialHTTPSConnectProxy(ctx context.Context, netDialer *net.Dialer, tlsCfg *tls.Config, proxyAddr, authHdr, target string) (net.Conn, error) {
	td := &tls.Dialer{
		NetDialer: netDialer,
		Config:    tlsCfg,
	}
	conn, err := td.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))

	var reqBuf strings.Builder
	reqBuf.WriteString("CONNECT ")
	reqBuf.WriteString(target)
	reqBuf.WriteString(" HTTP/1.1\r\nHost: ")
	reqBuf.WriteString(target)
	reqBuf.WriteString("\r\n")
	if authHdr != "" {
		reqBuf.WriteString("Proxy-Authorization: ")
		reqBuf.WriteString(authHdr)
		reqBuf.WriteString("\r\n")
	}
	reqBuf.WriteString("\r\n")

	if _, err := io.WriteString(conn, reqBuf.String()); err != nil {
		_ = conn.Close()
		return nil, err
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, fmt.Errorf("upstream HTTPS proxy %s returned %s", proxyAddr, resp.Status)
	}
	_ = conn.SetDeadline(time.Time{})

	if br.Buffered() > 0 {
		return &prefixConn{
			Conn: conn,
			r:    io.MultiReader(io.LimitReader(br, int64(br.Buffered())), conn),
		}, nil
	}
	return conn, nil
}

func tlsConfigWithCAFile(base *tls.Config, caFile string) *tls.Config {
	var cfg *tls.Config
	if base != nil {
		cfg = base.Clone()
	} else {
		cfg = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	caFile = strings.TrimSpace(caFile)
	if caFile == "" || cfg.RootCAs != nil {
		return cfg
	}
	pemBytes, err := os.ReadFile(caFile)
	if err != nil || len(pemBytes) == 0 {
		return cfg
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if pool.AppendCertsFromPEM(pemBytes) {
		cfg.RootCAs = pool
	}
	return cfg
}
