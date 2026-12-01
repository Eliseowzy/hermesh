package transport

import (
	"context"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/http2"
)

// ServeH2 serves HTTP/2 (prior knowledge) on an established connection
// until it closes. ctx becomes the base context of every request.
func ServeH2(ctx context.Context, c net.Conn, h http.Handler) {
	// One tunnel carries every concurrent call of an agent (event streams
	// stay open for a whole turn), so allow far more than the default 250.
	srv := &http2.Server{MaxConcurrentStreams: 4096}
	srv.ServeConn(c, &http2.ServeConnOpts{Context: ctx, Handler: h})
}

// H2Client is an http.Client bound to a single established connection.
type H2Client struct {
	*http.Client
	cc     *http2.ClientConn
	conn   net.Conn
	read   atomic.Int64 // unix nanos of the most recent stream frame read from conn
	closed atomic.Bool
}

// readTrackingConn notes when the peer last sent a stream's headers or data:
// what its handlers send. PING acks, SETTINGS and WINDOW_UPDATE come from the
// peer's HTTP/2 stack even while its handlers answer nothing, so they do not
// count (a frozen machine's tunnel would otherwise look busy to a probe).
type readTrackingConn struct {
	net.Conn
	read *atomic.Int64
	hdr  [9]byte // the frame header being read
	have int     // bytes of it read so far
	skip int     // payload bytes of the current frame still to come
}

func (c *readTrackingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	for b := p[:n]; len(b) > 0; {
		if c.skip > 0 {
			k := min(c.skip, len(b))
			c.skip -= k
			b = b[k:]
			continue
		}
		k := copy(c.hdr[c.have:], b)
		c.have += k
		b = b[k:]
		if c.have < len(c.hdr) {
			break
		}
		c.have = 0
		c.skip = int(c.hdr[0])<<16 | int(c.hdr[1])<<8 | int(c.hdr[2])
		stream := (uint32(c.hdr[5])<<24 | uint32(c.hdr[6])<<16 | uint32(c.hdr[7])<<8 | uint32(c.hdr[8])) & 0x7fffffff
		switch http2.FrameType(c.hdr[3]) {
		case http2.FrameData, http2.FrameHeaders, http2.FrameContinuation:
			if stream != 0 {
				c.read.Store(time.Now().UnixNano())
			}
		}
	}
	return n, err
}

// NewH2Client starts an HTTP/2 client on c. Requests must use a base URL
// like "http://peer" or "https://peer"; the host is ignored.
func NewH2Client(c net.Conn) (*H2Client, error) {
	return newH2Client(c, &http2.Transport{AllowHTTP: true})
}

// A tunnel's far end can stop answering while its connection to the relay
// still stands (a machine frozen or asleep, for the time the relay takes to
// notice): after tunnelIdle with nothing read the client pings, and closes
// the tunnel when no answer comes within tunnelPing. tunnelPing allows
// several round trips on high-RTT / lossy relayed links (3 s+ RTT) so
// transient congestion or TCP retransmissions do not drop live tunnels. Only
// the client checks: a machine keeps the tunnels of an iPhone suspended in
// the background, as the relay keeps its connection (ownerQuiet in pkg/relay).
var (
	tunnelIdle = 15 * time.Second
	tunnelPing = 15 * time.Second
)

// NewTunnelClient is NewH2Client for an end-to-end tunnel to a machine: it
// also notices a machine that stopped answering.
func NewTunnelClient(c net.Conn) (*H2Client, error) {
	return newH2Client(c, &http2.Transport{AllowHTTP: true, ReadIdleTimeout: tunnelIdle, PingTimeout: tunnelPing})
}

func newH2Client(c net.Conn, t *http2.Transport) (*H2Client, error) {
	hc := &H2Client{conn: c}
	hc.read.Store(time.Now().UnixNano())
	cc, err := t.NewClientConn(&readTrackingConn{Conn: c, read: &hc.read})
	if err != nil {
		return nil, err
	}
	hc.Client = &http.Client{Transport: cc}
	hc.cc = cc
	return hc, nil
}

func (c *H2Client) Close() error {
	c.closed.Store(true)
	c.cc.Close()
	return c.conn.Close()
}

// MarkRetired stops new requests from being scheduled on c immediately while
// leaving in-flight streams open until Retire or Close finishes.
func (c *H2Client) MarkRetired() {
	if c != nil {
		c.closed.Store(true)
	}
}

// Retire drains active HTTP/2 streams up to ctx's deadline and then closes c.
// If no streams are active, it closes c immediately.
func (c *H2Client) Retire(ctx context.Context) error {
	if c == nil {
		return nil
	}
	c.closed.Store(true)
	if c.cc.State().StreamsActive > 0 {
		_ = c.cc.Shutdown(ctx)
	}
	return c.Close()
}

// Alive reports whether the connection can take new requests.
func (c *H2Client) Alive() bool { return !c.closed.Load() && c.cc.CanTakeNewRequest() }

// RTT returns 0 (HTTP/2 does not expose transport-layer SRTT; peer tracks RPC RTT).
func (c *H2Client) RTT() time.Duration { return 0 }

// Heard returns when the peer last sent a stream's headers or data.
func (c *H2Client) Heard() time.Time {
	if c == nil {
		return time.Time{}
	}
	ns := c.read.Load()
	if ns <= 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

// ConnListener turns pushed connections into a net.Listener.
type ConnListener struct {
	ch     chan net.Conn
	once   sync.Once
	closed chan struct{}
	addr   net.Addr
}

func NewConnListener() *ConnListener {
	return &ConnListener{ch: make(chan net.Conn), closed: make(chan struct{}), addr: dummyAddr("tunnel")}
}

func (l *ConnListener) Push(c net.Conn) error {
	select {
	case l.ch <- c:
		return nil
	case <-l.closed:
		return net.ErrClosed
	}
}

func (l *ConnListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *ConnListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *ConnListener) Addr() net.Addr { return l.addr }

type dummyAddr string

func (a dummyAddr) Network() string { return string(a) }
func (a dummyAddr) String() string  { return string(a) }
