package flow

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// line carries packets one way: bps, a delay that varies, and losses.
type line struct {
	bps          float64
	delay, vary  time.Duration
	loss         float64
	dead         func(time.Duration) bool
	then         *line         // what it is like after 8 s
	second       time.Duration // how much longer every second packet takes
	n            int
	rnd          *rand.Rand
	start, clear time.Time
}

func (l *line) send(size int, arrive func()) {
	now := time.Now()
	if l.start.IsZero() {
		l.start, l.clear = now, now
	}
	if l.clear.Before(now) {
		l.clear = now
	}
	if l.then != nil && now.Sub(l.start) > 8*time.Second {
		l.bps, l.delay = l.then.bps, l.then.delay
	}
	l.clear = l.clear.Add(time.Duration(float64(size) * 8 / l.bps * float64(time.Second)))
	if l.rnd.Float64() < l.loss || l.clear.Sub(now) > time.Second || l.dead != nil && l.dead(now.Sub(l.start)) {
		return
	}
	l.n++
	time.AfterFunc(l.clear.Sub(now)+l.delay+time.Duration(l.rnd.Float64()*float64(l.vary))+time.Duration(l.n%2)*l.second, arrive)
}

// run sends messages for a while over lines (there and back of each path)
// and returns when each arrived; each must be whole, and in order. size may
// be 0: nothing to send.
func run(t *testing.T, size func(bps float64) int, lines ...*line) (arrived []time.Duration, s *Sender) {
	t.Helper()
	start := time.Now()
	s = NewSender()
	r := NewReceiver(func(b []byte) {
		if n := binary.BigEndian.Uint32(b); int(n) != len(arrived) || !bytes.Equal(b[4:], bytes.Repeat([]byte{byte(n)}, len(b)-4)) {
			t.Fatalf("message %d came as number %d, or not whole", n, len(arrived))
		}
		arrived = append(arrived, time.Since(start))
	})
	for ; len(lines) > 0; lines = lines[2:] {
		there, back, i := lines[0], lines[1], 0
		i = s.AddPath(func(b []byte) { there.send(len(b)+overhead-header, func() { r.Arrive(i, b) }) })
		r.AddPath(func(b []byte) { back.send(len(b)+overhead-header, func() { s.Ack(i, b) }) })
	}
	done := make(chan struct{})
	go s.Run(done)
	sent := 0
	for time.Since(start) < 20*time.Second {
		if ok, bps := s.Room(); ok {
			if n := size(bps); n > 0 {
				b := bytes.Repeat([]byte{byte(sent)}, n)
				binary.BigEndian.PutUint32(b, uint32(sent))
				s.Send(b)
				sent++
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(20 * time.Second)
	close(done)
	synctest.Wait()
	if len(arrived) != sent {
		t.Fatalf("%d messages of %d arrived", len(arrived), sent)
	}
	return arrived, s
}

func fifth(bps float64) int { return max(300, int(bps/8/5)) }

func both(l line, seed int64) (*line, *line) {
	a, b := l, l
	a.rnd, b.rnd = rand.New(rand.NewSource(seed)), rand.New(rand.NewSource(seed+1))
	return &a, &b
}

func TestArrivesWholeAndInOrder(t *testing.T) {
	for name, l := range map[string]line{
		"slow":    {bps: 100e3, delay: 200 * time.Millisecond, loss: .05},
		"losses":  {bps: 1e6, delay: 50 * time.Millisecond, loss: .1},
		"jitter":  {bps: 5e6, delay: 100 * time.Millisecond, vary: 150 * time.Millisecond, loss: .01},
		"distant": {bps: 5e6, delay: 150 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				there, back := both(l, 1)
				run(t, fifth, there, back)
			})
		})
	}
}

// What a path carries is found, and a packet lost at random does not count
// against it.
func TestMeasures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		there, back := both(line{bps: 2e6, delay: 60 * time.Millisecond, loss: .03}, 1)
		_, s := run(t, fifth, there, back)
		if got := s.Stats()[0]; got.Bps < 1.5e6 || got.Bps > 2.5e6 || got.MinRTT < 120*time.Millisecond || got.MinRTT > 150*time.Millisecond {
			t.Fatalf("a path of 2 Mbps and 120 ms was taken for %.0f kbps and %v", got.Bps/1000, got.MinRTT)
		}
	})
}

// A path comes to carry much less, or much more, or becomes longer: two
// seconds later what is sent arrives as soon as it can again, and what the
// path carries is used.
func TestFollowsThePath(t *testing.T) {
	for name, c := range map[string][2]line{
		"less":   {{bps: 3e6, delay: 25 * time.Millisecond}, {bps: 300e3, delay: 25 * time.Millisecond}},
		"more":   {{bps: 300e3, delay: 25 * time.Millisecond}, {bps: 3e6, delay: 25 * time.Millisecond}},
		"longer": {{bps: 3e6, delay: 20 * time.Millisecond}, {bps: 3e6, delay: 120 * time.Millisecond}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				there, back := both(c[0], 1)
				there.then, back.then = &c[1], &c[1]
				var sent []time.Duration
				var bytes []int
				start := time.Now()
				arrived, _ := run(t, func(bps float64) int {
					sent, bytes = append(sent, time.Since(start)), append(bytes, fifth(bps))
					return fifth(bps)
				}, there, back)
				var oldest time.Duration
				carried := 0
				for i, at := range sent {
					if at > 10*time.Second {
						oldest = max(oldest, arrived[i]-at)
						carried += bytes[i] * 8
					}
				}
				if share := float64(carried) / 10 / c[1].bps; oldest > 900*time.Millisecond || share < .7 {
					t.Errorf("a message took %v, and %.0f%% of what the path carries was used", oldest, share*100)
				}
			})
		})
	}
}

// A path comes to carry much less while there is little to send, and it does
// not show. The next message is made for the path as it was; those after it
// are not, and do not pile up.
func TestFindsOutBySending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		there, back := both(line{bps: 3e6, delay: 25 * time.Millisecond}, 1)
		there.then = &line{bps: 300e3, delay: 25 * time.Millisecond}
		var sent []time.Duration
		start := time.Now()
		arrived, _ := run(t, func(bps float64) int {
			at, n := time.Since(start), fifth(bps)
			if at > 6*time.Second && at < 9*time.Second { // a key now and then
				if n = 300; at < sent[len(sent)-1]+100*time.Millisecond {
					return 0
				}
			}
			sent = append(sent, at)
			return n
		}, there, back)
		var oldest time.Duration
		for i, at := range sent {
			if at > 9*time.Second+100*time.Millisecond {
				oldest = max(oldest, arrived[i]-at)
			}
		}
		if oldest > 700*time.Millisecond {
			t.Errorf("a message took %v", oldest)
		}
	})
}

// One path goes silent: the other has what was on its way there at once.
func TestTakesOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wifi, wifiBack := both(line{bps: 8e6, delay: 15 * time.Millisecond, dead: func(d time.Duration) bool { return d > 8*time.Second }}, 1)
		cell, cellBack := both(line{bps: 4e6, delay: 40 * time.Millisecond}, 3)
		arrived, s := run(t, func(float64) int { return 5000 }, wifi, wifiBack, cell, cellBack)
		var last, longest time.Duration
		for _, at := range arrived {
			longest, last = max(longest, at-last), at
		}
		// 90 ms to notice, then what was on its way by a path that rested: 215 to 407 ms in 200 runs.
		if longest > 500*time.Millisecond {
			t.Fatalf("nothing arrived for %v", longest)
		}
		if st := s.Stats(); !st[1].Main || !st[0].Silent {
			t.Fatalf("the path that went silent still carries: %+v", st)
		}
	})
}

// sparse sends messages of so many fragments now and then, for some time, over
// paths (there and back of each), and returns how long each took to arrive and
// how many packets went by each path as each message was the newest.
func sparse(t *testing.T, fragments int, every, during time.Duration, lines ...*line) (took []time.Duration, packets [][]int, s *Sender) {
	t.Helper()
	s = NewSender()
	var mu sync.Mutex
	var sent []time.Time
	r := NewReceiver(func([]byte) {
		mu.Lock()
		defer mu.Unlock()
		took = append(took, time.Since(sent[len(took)]))
	})
	for ; len(lines) > 0; lines = lines[2:] {
		there, back, i := lines[0], lines[1], 0
		i = s.AddPath(func(b []byte) {
			if binary.BigEndian.Uint32(b[4:]) > 0 { // not only to see whether it is there
				packets[len(packets)-1][i]++
			}
			there.send(len(b)+overhead-header, func() { r.Arrive(i, b) })
		})
		r.AddPath(func(b []byte) { back.send(len(b)+overhead-header, func() { s.Ack(i, b) }) })
	}
	done := make(chan struct{})
	go s.Run(done)
	for range during / every {
		mu.Lock()
		sent = append(sent, time.Now())
		mu.Unlock()
		s.mu.Lock() // write is called under it
		packets = append(packets, make([]int, len(s.paths)))
		s.mu.Unlock()
		s.Send(make([]byte, fragments*Fragment))
		time.Sleep(every)
	}
	time.Sleep(10 * time.Second)
	close(done)
	synctest.Wait()
	if len(took) != len(sent) {
		t.Fatalf("%d messages of %d arrived", len(took), len(sent))
	}
	return took, packets, s
}

// What is on its way goes a second time only where packets are lost: for 10 s after one was.
func TestSendsAgainWhereItLoses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		there, back := both(line{bps: 5e6, delay: 120 * time.Millisecond}, 1)
		there.dead = func(d time.Duration) bool { return d > 9900*time.Millisecond && d < 10100*time.Millisecond } // the message at 10 s
		_, packets, _ := sparse(t, 3, 500*time.Millisecond, 30*time.Second, there, back)
		for i, n := range packets {
			switch at := time.Duration(i) * 500 * time.Millisecond; {
			case at < 10*time.Second || at > 22*time.Second:
				if n[0] != 3 {
					t.Errorf("at %v, nothing lost lately, 3 fragments went as %d packets", at, n[0])
				}
			case at > 11*time.Second && at < 20*time.Second:
				if n[0] < 6 {
					t.Errorf("at %v, soon after a loss, 3 fragments went as %d packets", at, n[0])
				}
			}
		}
	})
}

// Every second packet takes longer and is overtaken by the next, and none is lost: once that is found out each goes once, and the
// path is used in full.
func TestLateIsNotLost(t *testing.T) {
	slow := line{bps: 5e6, delay: 50 * time.Millisecond}
	synctest.Test(t, func(t *testing.T) {
		there, back := both(slow, 1)
		there.second = 30 * time.Millisecond
		_, packets, _ := sparse(t, 40, time.Second, 20*time.Second, there, back)
		for i, n := range packets[15:] {
			if n[0] != 40 {
				t.Errorf("at %d s, 40 fragments went as %d packets", 15+i, n[0])
			}
		}
	})
	synctest.Test(t, func(t *testing.T) {
		there, back := both(slow, 1)
		there.second = 30 * time.Millisecond
		if _, s := run(t, fifth, there, back); s.Stats()[0].Bps < 4e6 {
			t.Errorf("a path of 5 Mbps was taken for %.0f kbps", s.Stats()[0].Bps/1000)
		}
	})
}

// The first page does not wait for the rate to be found: it takes little longer than on a path that is known.
func TestBeginsQuickly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		there, back := both(line{bps: 5e6, delay: 120 * time.Millisecond}, 1)
		took, _, _ := sparse(t, 100, 5*time.Second, 10*time.Second, there, back)
		if took[0] > took[1]+600*time.Millisecond {
			t.Errorf("the first took %v, and one later %v", took[0], took[1])
		}
	})
}

// Two paths carry, neither ever lost a packet, and one goes silent: what went by it goes by the other at once, before the silence is noticed.
func TestSendsAgainByTheOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wifi, wifiBack := both(line{bps: 600e3, delay: 100 * time.Millisecond, dead: func(d time.Duration) bool { return d > 8*time.Second }}, 1)
		cell, cellBack := both(line{bps: 600e3, delay: 100 * time.Millisecond}, 3)
		took, packets, _ := sparse(t, 1, 300*time.Millisecond, 16*time.Second, wifi, wifiBack, cell, cellBack)
		for i, d := range took {
			if d > 150*time.Millisecond {
				t.Errorf("the message at %v took %v; packets by each path: %v", time.Duration(i)*300*time.Millisecond, d, packets[i])
			}
		}
	})
}

// All of a message is lost, each time it went, while a path stands still: it goes again soon after, not after a wait for each of those times.
func TestSendsAgainAfterAStandstill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		there, back := both(line{bps: 5e6, delay: 80 * time.Millisecond}, 1)
		there.dead = func(d time.Duration) bool {
			return d > 4900*time.Millisecond && d < 5100*time.Millisecond || d > 9900*time.Millisecond && d < 10500*time.Millisecond
		}
		took, packets, _ := sparse(t, 1, 5*time.Second, 15*time.Second, there, back)
		if n := packets[2][0]; n != 4 {
			t.Errorf("the message at 10 s went %d times, want 3 while nothing gets through and one after", n)
		}
		if took[2] > 1500*time.Millisecond {
			t.Errorf("the message at 10 s took %v, and the path stood still for half a second of it", took[2])
		}
	})
}

// Nothing gets through for a while, there and back: what comes next is there soon after, not after waits that grew.
func TestComesBack(t *testing.T) {
	for _, dead := range []time.Duration{300 * time.Millisecond, time.Second, 5 * time.Second} {
		t.Run(dead.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				there, back := both(line{bps: 300e3, delay: 150 * time.Millisecond, dead: func(d time.Duration) bool { return d > 8*time.Second && d < 8*time.Second+dead }}, 1)
				arrived, _ := run(t, fifth, there, back)
				for _, at := range arrived {
					if at > 8*time.Second+dead {
						if at > 9*time.Second+dead+dead/8 {
							t.Errorf("the first message after came %v after", at-8*time.Second-dead)
						}
						break
					}
				}
			})
		})
	}
}

// The preferred path never worked: the other has it all.
func TestNeverThere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wifi, wifiBack := both(line{bps: 8e6, delay: 15 * time.Millisecond, dead: func(time.Duration) bool { return true }}, 1)
		cell, cellBack := both(line{bps: 4e6, delay: 40 * time.Millisecond}, 3)
		arrived, _ := run(t, func(float64) int { return 5000 }, wifi, wifiBack, cell, cellBack)
		var last, longest time.Duration
		for _, at := range arrived {
			longest, last = max(longest, at-last), at
		}
		if longest > 1500*time.Millisecond {
			t.Errorf("nothing arrived for %v", longest)
		}
	})
}

// The beginning, when twice what the path holds is on its way, ends though there is never enough to send to see that it carries no more.
func TestBeginningEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		there, back := both(line{bps: 10e6, delay: 20 * time.Millisecond}, 1)
		_, _, s := sparse(t, 80, time.Second, 5*time.Second, there, back)
		if s.paths[0].startup {
			t.Fatalf("still beginning after 5 s: %+v", s.Stats()[0])
		}
	})
}

// What comes from the other end is only as good as the network.
func TestIgnoresNonsense(t *testing.T) {
	s, r := NewSender(), NewReceiver(func([]byte) { t.Fatal("delivered") })
	s.AddPath(func([]byte) {})
	r.AddPath(func([]byte) {})
	ack := make([]byte, ackSize)
	binary.BigEndian.PutUint32(ack, 1<<31)
	for _, b := range [][]byte{nil, {1}, ack} {
		s.Ack(0, b)
		s.Ack(7, b)
		r.Arrive(0, b)
		r.Arrive(7, b)
	}
	packet := func(pn, msg uint32, at, n uint16) []byte {
		b := binary.BigEndian.AppendUint32(nil, pn)
		b = binary.BigEndian.AppendUint32(b, msg)
		return binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(b, at), n)
	}
	r.Arrive(0, packet(1, 1, 5, 2))         // a part past the end
	r.Arrive(0, packet(2, 1, 0, 65535))     // larger than any message
	r.Arrive(0, packet(3, 1<<30, 0, 1))     // far ahead
	r.Arrive(0, packet(4, 1, 0, 0))         // of no parts
	r.Arrive(0, packet(1<<31, 1<<31, 0, 1)) // a number out of nowhere
	if len(r.parts) != 0 {
		t.Fatalf("%d messages kept", len(r.parts))
	}
}

// A path is replaced while it has something on its way: that goes again.
func TestReplacesAPath(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		done := make(chan struct{})
		defer close(done)
		s := NewSender()
		var got atomic.Int32
		r := NewReceiver(func([]byte) { got.Add(1) })
		s.AddPath(func([]byte) {}) // nothing arrives
		r.AddPath(func([]byte) {})
		go s.Run(done)
		for range 5 {
			s.Send(make([]byte, 3000))
		}
		time.Sleep(100 * time.Millisecond)
		r.SetPath(0, func(b []byte) { go s.Ack(0, b) })
		s.SetPath(0, func(b []byte) { go r.Arrive(0, b) })
		time.Sleep(2 * time.Second)
		if n := got.Load(); n != 5 {
			t.Fatalf("%d of 5 messages arrived", n)
		}
		if !r.Carried(0, 5*time.Second) || r.Carried(1, 5*time.Second) {
			t.Fatal("which path carried is not known")
		}
	})
}
