//go:build unix

package weaknet

import (
	"math/rand"
	"net"
	"slices"
	"sync"
	"time"
)

// network is a path between the two ends.
type network struct {
	name       string
	down, up   float64       // bits a second, computer to viewer and back
	delay      time.Duration // one way
	loss       float64       // of the packets, at random
	queue      int           // bytes the bottleneck holds
	stallEvery time.Duration // the path stands still …
	stall      time.Duration // … for this long, this often (a train, a lift)
	jitter     time.Duration // more delay, another for each packet, this much on average: they overtake each other
	burst      float64       // packets lost in a row, on average; 0 for each on its own
	shares     []float64     // it carries these parts of down and up in turn …
	turn       time.Duration // … each for this long

	stallFrom time.Duration // how far into its first interval it starts
	gone      time.Duration // nothing gets through from then on: out of reach of the Wi-Fi
	second    *network      // another path at the same time
	pair      bool          // run only when named: twoPaths, and the one at home
}

var networks = []network{
	{name: "edge-100k", down: 100e3, up: 50e3, delay: 250 * time.Millisecond, loss: .03, queue: 64 << 10},
	{name: "poor-300k", down: 300e3, up: 100e3, delay: 150 * time.Millisecond, loss: .05, queue: 64 << 10},
	{name: "train-800k", down: 800e3, up: 200e3, delay: 80 * time.Millisecond, loss: .02, queue: 128 << 10, stallEvery: 7 * time.Second, stall: 2 * time.Second},
	{name: "weak-1M", down: 1e6, up: 300e3, delay: 50 * time.Millisecond, loss: .01, queue: 128 << 10},
	// Across an ocean: far with nothing else wrong; the same with a delay that varies; and a bad one.
	{name: "far-5M", down: 5e6, up: 2e6, delay: 120 * time.Millisecond, queue: 512 << 10},
	{name: "jitter-5M", down: 5e6, up: 2e6, delay: 120 * time.Millisecond, jitter: 40 * time.Millisecond, loss: .01, burst: 4, queue: 512 << 10},
	{name: "ocean-1M", down: 1e6, up: 500e3, delay: 150 * time.Millisecond, jitter: 60 * time.Millisecond, loss: .03, burst: 4, queue: 256 << 10},
	{name: "good-10M", down: 10e6, up: 5e6, delay: 20 * time.Millisecond, queue: 512 << 10},
	// On the move: the same path carries 3 Mbps, 300 kbps, 1.2 Mbps, 5 Mbps and 150 kbps.
	{name: "moving-3M", down: 3e6, up: 1e6, delay: 50 * time.Millisecond, loss: .01, queue: 256 << 10, shares: []float64{1, .1, .4, 1.7, .05}, turn: 3 * time.Second},
}

func init() {
	networks = append(networks, twoPaths()...)
	networks = append(networks, network{name: "home-200M", down: 200e6, up: 200e6, delay: 2 * time.Millisecond, queue: 4 << 20, pair: true})
}

// twoPaths are a phone's two connections, Wi-Fi first: each alone (-1, -2), and the two (-two).
func twoPaths() (all []network) {
	of := func(n string) network {
		return networks[slices.IndexFunc(networks, func(x network) bool { return x.name == n })]
	}
	later, leaving := of("train-800k"), of("good-10M")
	later.stallFrom, leaving.gone = 3500*time.Millisecond, 11*time.Second
	for _, p := range []struct {
		name string
		a, b network
	}{
		{"trains", of("train-800k"), later},         // both stand still, at other times
		{"corner", of("poor-300k"), of("weak-1M")},  // the Wi-Fi of a far corner
		{"edges", of("edge-100k"), of("edge-100k")}, // both as bad as can be
		{"oceans", of("ocean-1M"), of("jitter-5M")}, // the same place by two ways
		{"leaving", leaving, of("weak-1M")},         // out of the door at 11 s
	} {
		a, b := p.a, p.b
		a.name, b.name = p.name+"-1", p.name+"-2"
		two := a
		two.name, two.second = p.name+"-two", &b
		for _, n := range []network{a, b, two} {
			n.pair = true
			all = append(all, n)
		}
	}
	return all
}

// link is one direction: packets leave it one after another at its rate, then take the delay; what finds the queue full, or
// is unlucky, is gone. The packets are real and so is the time.
type link struct {
	bps     float64
	n       network
	started time.Time

	mu    sync.Mutex
	rnd   *rand.Rand
	free  time.Time
	first int // of n.shares
	waits int // bytes that have not left yet, where the rate changes
	bytes int // carried, with the headers under the payload
	lost  int
	bad   bool // in a run of losses
	ch    chan parcel
}

type parcel struct {
	at time.Time
	f  func()
}

func newLink(n network, bps float64, seed int64) *link {
	l := &link{bps: bps, n: n, started: time.Now(), rnd: rand.New(rand.NewSource(seed)), first: int(seed % 5), ch: make(chan parcel, 1<<16)}
	go func() {
		for p := range l.ch {
			time.Sleep(time.Until(p.at))
			p.f()
		}
	}()
	return l
}

// send carries size bytes and calls f as they arrive, if they do.
func (l *link) send(size int, f func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.free.Before(now) {
		l.free = now
	}
	bps, waits := l.bps, l.free.Sub(now).Seconds()*l.bps/8
	if l.n.turn > 0 {
		bps, waits = bps*l.n.shares[(l.first+int(l.free.Sub(l.started)/l.n.turn))%len(l.n.shares)], float64(l.waits)
	}
	if waits > float64(l.n.queue) || l.unlucky() || l.n.gone > 0 && now.Sub(l.started) > l.n.gone {
		l.lost++
		return
	}
	l.bytes += size
	l.free = l.free.Add(time.Duration(float64(size) * 8 / bps * float64(time.Second)))
	if l.n.turn > 0 {
		l.waits += size
		time.AfterFunc(l.free.Sub(now), func() { l.mu.Lock(); defer l.mu.Unlock(); l.waits -= size })
	}
	if l.n.stallEvery > 0 {
		if in := (l.free.Sub(l.started) + l.n.stallFrom) % l.n.stallEvery; in > l.n.stallEvery-l.n.stall {
			l.free = l.free.Add(l.n.stallEvery - in)
		}
	}
	if l.n.jitter > 0 {
		time.AfterFunc(l.free.Add(l.n.delay+time.Duration(l.rnd.ExpFloat64()*float64(l.n.jitter))).Sub(now), f)
		return
	}
	select {
	case l.ch <- parcel{l.free.Add(l.n.delay), f}:
	default:
	}
}

func (l *link) unlucky() bool {
	if l.n.burst == 0 {
		return l.rnd.Float64() < l.n.loss
	}
	if l.bad {
		l.bad = l.rnd.Float64() > 1/l.n.burst
	} else {
		l.bad = l.rnd.Float64() < l.n.loss/l.n.burst/(1-l.n.loss)
	}
	return l.bad
}

// close ends it once what it holds has arrived.
func (l *link) close() { close(l.ch) }

func (l *link) carried() (int, int) { l.mu.Lock(); defer l.mu.Unlock(); return l.bytes, l.lost }

// linkConn puts a TURN server's socket behind the two links: today's sessions run over it unchanged.
type linkConn struct {
	net.PacketConn
	down, up *link
	in       chan packet
	done     chan struct{}
	once     sync.Once
}

type packet struct {
	b  []byte
	to net.Addr
}

func newLinkConn(c net.PacketConn, down, up *link) *linkConn {
	l := &linkConn{PacketConn: c, down: down, up: up, in: make(chan packet, 4096), done: make(chan struct{})}
	go func() {
		for {
			b := make([]byte, 2048)
			n, from, err := c.ReadFrom(b)
			if err != nil {
				return
			}
			up.send(n+28, func() {
				select {
				case l.in <- packet{b[:n], from}:
				case <-l.done:
				}
			})
		}
	}()
	return l
}

func (l *linkConn) WriteTo(p []byte, to net.Addr) (int, error) {
	b := append([]byte(nil), p...)
	l.down.send(len(p)+28, func() { l.PacketConn.WriteTo(b, to) })
	return len(p), nil
}

func (l *linkConn) ReadFrom(p []byte) (int, net.Addr, error) {
	select {
	case k := <-l.in:
		return copy(p, k.b), k.to, nil
	case <-l.done:
		return 0, nil, net.ErrClosed
	}
}

func (l *linkConn) Close() error {
	l.once.Do(func() { close(l.done) })
	return l.PacketConn.Close()
}
