//go:build unix

package weaknet

import (
	"sort"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hermeshai/hermesh/internal/screen/flow"
)

// connect joins the product's transport over links: down and up, of each path.
func connect(deliver func([]byte), links ...*link) *flow.Sender {
	s, r := flow.NewSender(), flow.NewReceiver(deliver)
	for ; len(links) > 0; links = links[2:] {
		down, up, i := links[0], links[1], 0
		i = s.AddPath(func(b []byte) { down.send(len(b)+around, func() { r.Arrive(i, b) }) })
		r.AddPath(func(b []byte) { up.send(len(b)+around, func() { s.Ack(i, b) }) })
	}
	return s
}

// What a packet has around it: IP and UDP, TURN's channel, RTP, and SRTP's tag.
const around = 28 + 4 + 12 + 10

// Over every network, the candidate transport fills the path with a source that always has more, delivers all of it in order,
// and does not build a queue it then waits behind.
func TestFlow(t *testing.T) {
	for _, n := range networks {
		if n.gone > 0 && n.second == nil {
			continue // nothing could deliver all of it
		}
		t.Run(n.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				down, up := newLink(n, n.down, 1), newLink(n, n.up, 2)
				links := []*link{down, up}
				if n.second != nil {
					links = append(links, newLink(*n.second, n.second.down, 3), newLink(*n.second, n.second.up, 4))
				}
				var mu sync.Mutex
				var took []time.Duration
				sent := map[byte]time.Time{}
				got, want, bytes := 0, 0, 0
				f := connect(func(b []byte) {
					mu.Lock()
					defer mu.Unlock()
					if b[0] != byte(got) {
						t.Errorf("message %d came as %d", b[0], byte(got))
					}
					got++
					bytes += len(b)
					took = append(took, time.Since(sent[b[0]]))
				}, links...)
				const run = 20 * time.Second
				stop := time.Now().Add(run)
				for time.Now().Before(stop) {
					if ok, bps := f.Room(); ok {
						b := make([]byte, max(300, int(bps/8/5))) // a fifth of a second's worth
						b[0] = byte(want)
						mu.Lock()
						sent[b[0]] = time.Now()
						mu.Unlock()
						want++
						f.Send(b)
					}
					time.Sleep(min(f.Step(), 2*time.Millisecond))
				}
				time.Sleep(time.Minute)
				for _, l := range links {
					l.close()
				}
				mu.Lock()
				defer mu.Unlock()
				sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
				if len(took) == 0 {
					t.Fatal("nothing arrived")
				}
				all := 0.0
				for m := &n; m != nil; m = m.second {
					bps := m.down
					if m.stallEvery > 0 {
						bps *= 1 - m.stall.Seconds()/m.stallEvery.Seconds()
					}
					if m.gone > 0 {
						bps *= m.gone.Seconds() / run.Seconds()
					}
					all += bps
				}
				share := float64(bytes) * 8 / run.Seconds() / all
				carried, lost := down.carried()
				t.Logf("%.0f%% of the path used, message p50 %v p95 %v, carried %d KB, lost %d, estimate %.0fk", share*100, took[len(took)/2].Round(time.Millisecond), took[len(took)*95/100].Round(time.Millisecond), carried>>10, lost, f.Stats()[0].Bps/1000)
				least := .6
				if n.jitter > 0 {
					least = .4 // it takes longer to tell a lost packet from one that others overtook; 42 to 52% over twelve seeds
				}
				if n.second != nil {
					least = .3 // the better one alone is meant to carry, where it is good enough
				}
				if share < least {
					t.Errorf("used %.0f%% of the path, want %.0f%%", share*100, least*100)
				}
				if p := took[len(took)/2]; p > 4*n.delay+time.Second {
					t.Errorf("a message takes %v", p)
				}
			})
		})
	}
}

// A letter now and then, much smaller than a packet, over two routes: each arrives, whatever stands still meanwhile.
func TestSmallOverTwo(t *testing.T) {
	for _, n := range networks {
		if n.second == nil {
			continue
		}
		t.Run(n.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				links := []*link{newLink(n, n.down, 1), newLink(n, n.up, 2), newLink(*n.second, n.second.down, 3), newLink(*n.second, n.second.up, 4)}
				var mu sync.Mutex
				var took []time.Duration
				var sent [100]time.Time
				f := connect(func(b []byte) {
					mu.Lock()
					defer mu.Unlock()
					took = append(took, time.Since(sent[b[0]]))
				}, links...)
				for start, k := time.Now(), 0; time.Since(start) < 30*time.Second; time.Sleep(min(f.Step(), 2*time.Millisecond)) {
					if k < len(sent) && time.Since(start) >= time.Duration(k)*200*time.Millisecond {
						mu.Lock()
						sent[k] = time.Now()
						mu.Unlock()
						f.Send(append([]byte{byte(k)}, make([]byte, 120)...))
						k++
					}
				}
				time.Sleep(time.Minute)
				for _, l := range links {
					l.close()
				}
				mu.Lock()
				defer mu.Unlock()
				if len(took) != len(sent) {
					t.Fatalf("%d of %d arrived", len(took), len(sent))
				}
				sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
				t.Logf("p50 %v, p95 %v, longest %v", took[50].Round(time.Millisecond), took[95].Round(time.Millisecond), took[99].Round(time.Millisecond))
			})
		})
	}
}
