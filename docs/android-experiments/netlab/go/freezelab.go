package main

import (
	"context"
	"sync"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// The freeze experiment (N5): two relay connections made with the kernel's Dialer,
// while the app is sent to the background, frozen for a while, and brought back:
//   f_keep   keeps its connection through the freeze, as the kernel's Pause does, and
//            leaves it to the connection's own watchdog to find it dead afterwards
//   f_fresh  closes its connection when the app stops and dials when it starts again
// When the app is back, each reports how long until a ping to the relay is answered.

type fworker struct {
	name   string
	fresh  bool
	pause  chan struct{}
	resume chan struct{}
	mu     sync.Mutex
	conn   *transport.RelayConn
}

var (
	freezeOnce sync.Once
	fworkers   []*fworker
)

func (w *fworker) set(c *transport.RelayConn) { w.mu.Lock(); w.conn = c; w.mu.Unlock() }
func (w *fworker) get() *transport.RelayConn  { w.mu.Lock(); defer w.mu.Unlock(); return w.conn }

func (w *fworker) run(url string) {
	key, _ := identity.GenerateKey()
	backoff := time.Second
	for {
		d := &transport.Dialer{RelayURL: url, Role: relayv1.Role_ROLE_CLIENT, Key: key,
			Credentials: func() *identityv1.Credentials { return &identityv1.Credentials{} }}
		started := time.Now()
		c, err := d.Dial(context.Background())
		if err != nil {
			ev("EV %s dial_fail ms=%d err=%q", w.name, time.Since(started).Milliseconds(), err.Error())
			time.Sleep(backoff)
			backoff = min(backoff*2, 10*time.Second)
			continue
		}
		backoff = time.Second
		w.set(c)
		ev("EV %s up dial_ms=%d", w.name, time.Since(started).Milliseconds())
		up := time.Now()
		var pause chan struct{}
		if w.fresh {
			pause = w.pause
		}
		select {
		case <-c.Done():
			w.set(nil)
			ev("EV %s down reason=closed after_ms=%d", w.name, time.Since(up).Milliseconds())
		case <-pause:
			w.set(nil)
			c.Close()
			ev("EV %s down reason=app_stopped after_ms=%d", w.name, time.Since(up).Milliseconds())
			<-w.resume
		}
	}
}

// usable reports how long, from the app's return, until the relay answers a ping.
func (w *fworker) usable() {
	t := time.Now()
	for time.Since(t) < 90*time.Second {
		if c := w.get(); c != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			err := c.Ping(ctx)
			cancel()
			if err == nil {
				ev("EV %s usable ms=%d", w.name, time.Since(t).Milliseconds())
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	ev("EV %s usable never", w.name)
}

func freezeStart(url string) {
	freezeOnce.Do(func() {
		fworkers = []*fworker{{name: "f_keep"}, {name: "f_fresh", fresh: true, pause: make(chan struct{}, 1), resume: make(chan struct{}, 1)}}
		for _, w := range fworkers {
			go w.run(url)
		}
	})
}

func appPaused() {
	for _, w := range fworkers {
		if w.fresh {
			select {
			case <-w.resume:
			default:
			}
			select {
			case w.pause <- struct{}{}:
			default:
			}
		}
	}
}

func appResumed() {
	for _, w := range fworkers {
		if w.fresh {
			select {
			case w.resume <- struct{}{}:
			default:
			}
		}
		go w.usable()
	}
}
