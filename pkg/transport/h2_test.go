package transport

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/http2"
)

// A tunnel's client notices a machine that stopped answering (frozen, or
// asleep with the relay still holding its connection): the calls on the
// tunnel end and it takes no new ones. While the machine answers, an idle
// stream stays open. A plain client (the relay's control stream, which the
// relay connection's own pings watch) waits on.
func TestTunnelClientNoticesSilentPeer(t *testing.T) {
	idle, ping := tunnelIdle, tunnelPing
	tunnelIdle, tunnelPing = 100*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { tunnelIdle, tunnelPing = idle, ping })

	for _, tc := range []struct {
		name   string
		client func(net.Conn) (*H2Client, error)
		closed bool
	}{
		{"tunnel", NewTunnelClient, true},
		{"plain", NewH2Client, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// client ↔ a link that can go silent without closing ↔ server.
			clientSide, linkA := net.Pipe()
			linkB, serverSide := net.Pipe()
			var silent atomic.Bool
			pump := func(dst, src net.Conn) {
				b := make([]byte, 32<<10)
				for {
					n, err := src.Read(b)
					if n > 0 && !silent.Load() {
						if _, err := dst.Write(b[:n]); err != nil {
							return
						}
					}
					if err != nil {
						return
					}
				}
			}
			go pump(linkB, linkA)
			go pump(linkA, linkB)
			t.Cleanup(func() {
				for _, c := range []net.Conn{clientSide, linkA, linkB, serverSide} {
					c.Close()
				}
			})
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			go ServeH2(ctx, serverSide, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.(http.Flusher).Flush() // a stream with nothing to say, as a watch
				<-r.Context().Done()
			}))

			c, err := tc.client(clientSide)
			if err != nil {
				t.Fatal(err)
			}
			res, err := c.Get("http://peer/")
			if err != nil {
				t.Fatal(err)
			}
			ended := make(chan struct{})
			go func() {
				io.Copy(io.Discard, res.Body)
				close(ended)
			}()

			select {
			case <-ended:
				t.Fatal("an idle stream ended while the peer answered")
			case <-time.After(5 * (tunnelIdle + tunnelPing)):
			}
			if !c.Alive() {
				t.Fatal("the connection takes no new requests while the peer answers")
			}

			silent.Store(true)
			select {
			case <-ended:
				if !tc.closed {
					t.Fatal("a plain client gave up on a silent peer")
				}
				if c.Alive() {
					t.Error("the tunnel still takes new requests after its peer went silent")
				}
			case <-time.After(5 * (tunnelIdle + tunnelPing)):
				if tc.closed {
					t.Fatal("the stream is still open: the silent peer went unnoticed")
				}
			}
		})
	}
}

func TestH2ClientHeardAdvancesOnStreamedReads(t *testing.T) {
	clientSide, serverSide := net.Pipe()
	t.Cleanup(func() {
		clientSide.Close()
		serverSide.Close()
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	sendTick := make(chan struct{})
	go ServeH2(ctx, serverSide, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fl := w.(http.Flusher)
		w.Write([]byte("chunk-1\n"))
		fl.Flush()
		select {
		case <-sendTick:
			w.Write([]byte("chunk-2\n"))
			fl.Flush()
		case <-r.Context().Done():
		}
	}))

	c, err := NewTunnelClient(clientSide)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })

	res, err := c.Get("http://peer/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	buf := make([]byte, 64)
	if _, err := res.Body.Read(buf); err != nil {
		t.Fatal(err)
	}
	h1 := c.Heard()
	if h1.IsZero() {
		t.Fatal("Heard() was zero after reading response chunk")
	}

	time.Sleep(25 * time.Millisecond)
	beforeSecond := time.Now()
	close(sendTick)
	if _, err := io.ReadAll(res.Body); err != nil {
		t.Fatal(err)
	}
	h2 := c.Heard()
	if h2.Before(beforeSecond) || !h2.After(h1) {
		t.Fatalf("Heard() did not advance on streamed chunk: h1=%v beforeSecond=%v h2=%v", h1, beforeSecond, h2)
	}
}

// Only what the peer's handlers send counts as heard: a ping's ack, which its
// HTTP/2 stack sends while its handlers answer nothing, does not; a stream's
// data does, however its frames are cut across reads.
func TestH2ClientHeardIgnoresTransportFrames(t *testing.T) {
	clientSide, serverSide := net.Pipe()
	t.Cleanup(func() {
		clientSide.Close()
		serverSide.Close()
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go ServeH2(ctx, serverSide, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	c, err := NewTunnelClient(clientSide)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	// The server's SETTINGS come in with the first ping's ack.
	if err := c.cc.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	// Unchanged rather than earlier than the ping: Windows' clock can read the
	// same instant for both.
	before := c.Heard()
	if err := c.cc.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	if h := c.Heard(); !h.Equal(before) {
		t.Fatalf("a ping's ack counted as heard: %v, was %v", h, before)
	}

	// Frames read a byte at a time: SETTINGS, WINDOW_UPDATE and PING leave it, DATA on a stream sets it.
	var frames bytes.Buffer
	fr := http2.NewFramer(&frames, nil)
	fr.WriteSettings()
	fr.WriteWindowUpdate(0, 1024)
	fr.WritePing(true, [8]byte{})
	quiet := frames.Len()
	fr.WriteData(1, false, []byte("hello"))
	var read atomic.Int64
	conn := &readTrackingConn{Conn: oneByteConn{bytes.NewReader(frames.Bytes())}, read: &read}
	for i := 0; ; i++ {
		if _, err := conn.Read(make([]byte, 1)); err != nil {
			break
		}
		if i < quiet && read.Load() != 0 {
			t.Fatalf("heard after %d bytes of SETTINGS, WINDOW_UPDATE and PING", i+1)
		}
	}
	if read.Load() == 0 {
		t.Fatal("a stream's DATA frame was not heard")
	}
}

// oneByteConn is a net.Conn that reads a byte at a time from r.
type oneByteConn struct{ r io.Reader }

func (c oneByteConn) Read(p []byte) (int, error)     { return c.r.Read(p[:min(1, len(p))]) }
func (oneByteConn) Write(p []byte) (int, error)      { return len(p), nil }
func (oneByteConn) Close() error                     { return nil }
func (oneByteConn) LocalAddr() net.Addr              { return nil }
func (oneByteConn) RemoteAddr() net.Addr             { return nil }
func (oneByteConn) SetDeadline(time.Time) error      { return nil }
func (oneByteConn) SetReadDeadline(time.Time) error  { return nil }
func (oneByteConn) SetWriteDeadline(time.Time) error { return nil }
