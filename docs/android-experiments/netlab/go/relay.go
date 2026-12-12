package main

/*
#cgo LDFLAGS: -llog -landroid
#include <android/log.h>
#include <android/multinetwork.h>
#include <stdlib.h>
static void alog(const char *s) { __android_log_write(ANDROID_LOG_INFO, "NETLAB", s); }
static int bindfd(unsigned long long h, int fd) { return android_setsocknetwork((net_handle_t)h, fd); }
*/
import "C"

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// The recovery experiment (N3): three connections to the same relay, made with the
// kernel's own Dialer and kept by its own watchdog, that differ only in what makes
// them connect again:
//   watchdog  nothing but the connection closing (a socket error or the watchdog)
//   callback  that, and the system saying the default network changed
//   bound     as callback, with each socket bound to the network the system named

func ev(format string, a ...any) {
	s := C.CString(fmt.Sprintf(format, a...))
	C.alog(s)
	C.free(unsafe.Pointer(s))
}

type worker struct {
	name string
	kick chan struct{} // nil: never told about the network
	bind bool
}

var (
	relayOnce sync.Once
	current   atomic.Uint64 // the default network's handle, 0 for none
	workers   []*worker
)

func source() string {
	c, err := net.Dial("udp4", "10.0.2.2:9")
	if err != nil {
		return "none"
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.String()
}

func boundClient() *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, _ string, rc syscall.RawConn) error {
		h := current.Load()
		if h == 0 {
			return nil
		}
		var r C.int
		rc.Control(func(fd uintptr) { r = C.bindfd(C.ulonglong(h), C.int(fd)) })
		if r != 0 {
			ev("EV bound bind_fail handle=%d", h)
		}
		return nil
	}}
	return &http.Client{Transport: &http.Transport{DialContext: d.DialContext}}
}

func (w *worker) run(url string) {
	key, err := identity.GenerateKey()
	if err != nil {
		ev("EV %s fatal %v", w.name, err)
		return
	}
	// The kernel's own wait between tries (internal/owner): a second, doubling to ten,
	// from a second again once connected or told the network changed.
	backoff := time.Second
	for {
		d := &transport.Dialer{RelayURL: url, Role: relayv1.Role_ROLE_CLIENT, Key: key,
			Credentials: func() *identityv1.Credentials { return &identityv1.Credentials{} }}
		if w.bind {
			d.HTTPClient = boundClient()
		}
		ctx, cancel := context.WithCancel(context.Background())
		res := make(chan *transport.RelayConn, 1)
		started := time.Now()
		go func() {
			c, err := d.Dial(ctx)
			if err != nil {
				ev("EV %s dial_fail ms=%d err=%q", w.name, time.Since(started).Milliseconds(), err.Error())
				res <- nil
				return
			}
			res <- c
		}()
		var c *transport.RelayConn
		select {
		case c = <-res:
			cancel()
		case <-w.kick:
			cancel()
			if c := <-res; c != nil {
				c.Close()
			}
			ev("EV %s redial reason=kick", w.name)
			backoff = time.Second
			continue
		}
		if c == nil {
			select {
			case <-time.After(backoff):
				backoff = min(backoff*2, 10*time.Second)
			case <-w.kick:
				backoff = time.Second
			}
			continue
		}
		ev("EV %s up dial_ms=%d src=%s", w.name, time.Since(started).Milliseconds(), source())
		up := time.Now()
		backoff = time.Second
		select {
		case <-c.Done():
			ev("EV %s down reason=closed after_ms=%d", w.name, time.Since(up).Milliseconds())
		case <-w.kick:
			c.Close()
			ev("EV %s down reason=kick after_ms=%d", w.name, time.Since(up).Milliseconds())
		}
	}
}

// raw keeps a plain TCP connection that sends nothing, to see when and how the
// system ends a connection made on a network that is no longer the default.
func raw(name, addr string) {
	for {
		c, err := net.DialTimeout("tcp4", addr, 5*time.Second)
		if err != nil {
			time.Sleep(time.Second)
			continue
		}
		up := time.Now()
		ev("EV %s up local=%s", name, c.LocalAddr())
		buf := make([]byte, 16)
		for {
			if _, err = c.Read(buf); err != nil {
				break
			}
		}
		ev("EV %s down after_ms=%d err=%q", name, time.Since(up).Milliseconds(), err.Error())
		c.Close()
	}
}

func relayStart(url string) {
	relayOnce.Do(func() {
		go raw("raw_silent", "10.0.2.2:18081")
		go raw("raw_chatty", "10.0.2.2:18082")
		workers = []*worker{{name: "watchdog"}, {name: "callback", kick: make(chan struct{}, 1)}, {name: "bound", kick: make(chan struct{}, 1), bind: true}}
		for _, w := range workers {
			go w.run(url)
		}
	})
}

func netChanged(handle uint64) {
	current.Store(handle)
	for _, w := range workers {
		if w.kick != nil {
			select {
			case w.kick <- struct{}{}:
			default:
			}
		}
	}
}
