package main

/*
#include <android/multinetwork.h>
static int bindfd2(unsigned long long h, int fd) { return android_setsocknetwork((net_handle_t)h, fd); }
*/
import "C"

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/quic-go/quic-go"
)

// The migration experiment (N4): three QUIC connections to the same server, each
// echoing a number every 200 ms, that differ in what they do when the system says
// the default network changed:
//   q_keep     nothing: the same socket, wherever the system routes it
//   q_redial   close and connect again
//   q_migrate  open a socket on the new network, probe that path and switch the
//              connection to it (QUIC connection migration); connect again if that fails
//   q_tol_keep, q_tol_migrate  as q_keep and q_migrate, on a socket that reports a
//              packet the system would not send ("network is unreachable", which the
//              QUIC library takes as the end of the connection) as sent and lost
// Every wait between two echoes longer than 500 ms is reported as a gap.

// tolerant is a UDP socket whose sends never fail for want of a route: for the moment
// between two networks the packet is dropped, as on any lossy path.
type tolerant struct{ *net.UDPConn }

func noRoute(err error) bool {
	return errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETDOWN)
}

func (c tolerant) WriteTo(b []byte, addr net.Addr) (int, error) {
	n, err := c.UDPConn.WriteTo(b, addr)
	if noRoute(err) {
		return len(b), nil
	}
	return n, err
}

func (c tolerant) WriteMsgUDP(b, oob []byte, addr *net.UDPAddr) (int, int, error) {
	n, oobn, err := c.UDPConn.WriteMsgUDP(b, oob, addr)
	if noRoute(err) {
		return len(b), len(oob), nil
	}
	return n, oobn, err
}

type qworker struct {
	name    string
	kick    chan uint64
	migrate bool
	tol     bool
	last    atomic.Int64 // when the last echo came
}

var (
	quicOnce sync.Once
	qworkers []*qworker
)

func qconfig() *quic.Config {
	return &quic.Config{HandshakeIdleTimeout: 5 * time.Second, MaxIdleTimeout: 15 * time.Second, KeepAlivePeriod: 5 * time.Second}
}

func udpSocket(handle uint64, tol bool) (net.PacketConn, error) {
	lc := net.ListenConfig{Control: func(_, _ string, rc syscall.RawConn) error {
		if handle == 0 {
			return nil
		}
		var r C.int
		rc.Control(func(fd uintptr) { r = C.bindfd2(C.ulonglong(handle), C.int(fd)) })
		if r != 0 {
			ev("EV quic bind_fail handle=%d", handle)
		}
		return nil
	}}
	pc, err := lc.ListenPacket(context.Background(), "udp4", ":0")
	if err != nil {
		return nil, err
	}
	if tol {
		return tolerant{pc.(*net.UDPConn)}, nil
	}
	return pc, nil
}

func (w *qworker) echoed() {
	now := time.Now().UnixNano()
	if before := w.last.Swap(now); before != 0 && now-before > int64(500*time.Millisecond) {
		ev("EV %s gap ms=%d", w.name, (now-before)/1e6)
	}
}

func (w *qworker) run(addr string) {
	server, _ := net.ResolveUDPAddr("udp4", addr)
	conf := &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"netlab"}}
	backoff := time.Second
	for {
		pc, err := udpSocket(0, w.tol)
		if err != nil {
			time.Sleep(time.Second)
			continue
		}
		transports := []*quic.Transport{{Conn: pc}}
		closeAll := func() {
			for _, t := range transports {
				t.Close()
			}
		}
		started := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		conn, err := transports[0].Dial(ctx, server, conf, qconfig())
		var st *quic.Stream
		if err == nil {
			st, err = conn.OpenStreamSync(ctx)
		}
		cancel()
		if err != nil {
			ev("EV %s dial_fail ms=%d err=%q", w.name, time.Since(started).Milliseconds(), err.Error())
			closeAll()
			select {
			case <-time.After(backoff):
				backoff = min(backoff*2, 10*time.Second)
			case <-w.kick:
				backoff = time.Second
			}
			continue
		}
		backoff = time.Second
		ev("EV %s up dial_ms=%d src=%s", w.name, time.Since(started).Milliseconds(), source())
		go func() {
			buf := make([]byte, 8)
			for n := uint64(0); ; n++ {
				binary.BigEndian.PutUint64(buf, n)
				if _, err := st.Write(buf); err != nil {
					return
				}
				time.Sleep(200 * time.Millisecond)
			}
		}()
		go func() {
			buf := make([]byte, 8)
			for {
				if _, err := io.ReadFull(st, buf); err != nil {
					return
				}
				w.echoed()
			}
		}()
		up := time.Now()
	connected:
		for {
			select {
			case <-conn.Context().Done():
				ev("EV %s down reason=closed after_ms=%d err=%q", w.name, time.Since(up).Milliseconds(), context.Cause(conn.Context()).Error())
				break connected
			case handle := <-w.kick:
				if !w.migrate {
					conn.CloseWithError(0, "network changed")
					ev("EV %s down reason=kick after_ms=%d", w.name, time.Since(up).Milliseconds())
					break connected
				}
				if handle == 0 {
					continue // no network: wait for the next one
				}
				t := time.Now()
				err := func() error {
					npc, err := udpSocket(handle, w.tol)
					if err != nil {
						return err
					}
					tr := &quic.Transport{Conn: npc}
					transports = append(transports, tr)
					path, err := conn.AddPath(tr)
					if err != nil {
						return err
					}
					pctx, pcancel := context.WithTimeout(context.Background(), 3*time.Second)
					defer pcancel()
					if err := path.Probe(pctx); err != nil {
						return err
					}
					return path.Switch()
				}()
				if err != nil {
					ev("EV %s migrate_fail ms=%d err=%q", w.name, time.Since(t).Milliseconds(), err.Error())
					conn.CloseWithError(0, "migration failed")
					ev("EV %s down reason=migrate_fail after_ms=%d", w.name, time.Since(up).Milliseconds())
					break connected
				}
				ev("EV %s migrated ms=%d src=%s", w.name, time.Since(t).Milliseconds(), source())
			}
		}
		closeAll()
	}
}

func quicStart(addr string) {
	quicOnce.Do(func() {
		qworkers = []*qworker{{name: "q_keep"}, {name: "q_redial", kick: make(chan uint64, 1)}, {name: "q_migrate", kick: make(chan uint64, 1), migrate: true},
			{name: "q_tol_keep", tol: true}, {name: "q_tol_migrate", kick: make(chan uint64, 1), migrate: true, tol: true}}
		for _, w := range qworkers {
			go w.run(addr)
		}
	})
}

func quicNetChanged(handle uint64) {
	for _, w := range qworkers {
		if w.kick == nil {
			continue
		}
		select {
		case <-w.kick: // only the latest network matters
		default:
		}
		select {
		case w.kick <- handle:
		default:
		}
	}
}
