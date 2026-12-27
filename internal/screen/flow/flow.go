// Package flow carries whole messages, in order, over packets that may be
// lost, and says when there is room for the next one. Remote Desktop's
// picture goes by it (internal/screen): the next picture is made only when
// the last one is on its way, so what is sent is never out of date.
//
//   - It measures what a path delivers and its round trip, and sends at that
//     rate (as BBR does): a packet lost at random does not slow it.
//   - With nothing new to send, what is not yet known to have arrived is sent
//     once more, without waiting to hear that it was lost, by a path that has
//     lost something lately.
//   - It may have two paths, a phone's Wi-Fi and its mobile network. The
//     better one carries; the other takes over when nothing is heard on it,
//     and helps while it is slow.
//
// Every rule here was chosen by comparison in bench/weaknet, which runs this
// package over modelled networks.
package flow

import (
	"encoding/binary"
	"maps"
	"math"
	"slices"
	"sync"
	"time"
)

const (
	// Fragment is the most of a message one packet carries.
	Fragment = 1100
	header   = 12
	// overhead is what a packet has around its fragment on the wire: IP and
	// UDP, TURN's channel, RTP, SRTP's tag, and the header here.
	overhead = 28 + 4 + 12 + 10 + header

	// A path that carries less than this gets the other's help.
	slow = 1e6
	// How often the preferred path is tried again after another took over.
	retry = 30 * time.Second
	// How long after a loss a path is taken to lose more, and after a packet
	// was late, to let others be.
	lossy = 10 * time.Second
)

type frag struct {
	msg   uint32
	i, n  uint16
	b     []byte
	got   bool
	sent  time.Time
	sends int
	by    *path
}

type packet struct {
	f           *frag
	at          time.Time
	delivered   float64
	deliveredAt time.Time
	limited     bool
	filled      bool // a good part of a window was on its way with it
	alone       bool // next to nothing was before it: its round trip is the path's own
	size        int
}

type sample struct {
	at time.Time
	v  float64
}

// most adds to what was measured lately, of which each is kept only while
// nothing later is as much: the first is the most.
func most(l []sample, x sample, keep time.Duration) []sample {
	for len(l) > 0 && l[len(l)-1].v <= x.v {
		l = l[:len(l)-1]
	}
	l = append(l, x)
	for x.at.Sub(l[0].at) > keep {
		l = l[1:]
	}
	return l
}

// Sender is the end that has the messages.
type Sender struct {
	mu      sync.Mutex
	paths   []*path
	main    *path // the one that carries
	mainAt  time.Time
	queue   []*frag
	unacked []*frag
	msg     uint32
	wake    chan struct{}
}

// path is what a Sender knows of one path. What each delivers is measured
// for itself.
type path struct {
	*Sender
	write func([]byte)

	pn          uint32
	out         map[uint32]*packet
	flight      int
	delivered   float64
	deliveredAt time.Time
	rtt, minRTT time.Duration
	trips       [2]time.Duration // the last two round trips
	varies      time.Duration    // how far round trips are from rtt, on average
	known       uint32           // the last packet known to have arrived
	quickest    []sample         // the shortest round trips of the last 15 s, as seconds below zero (most)
	slowed      int              // how many round trips in a row took longer than the window accounts for
	slowedAt    time.Time        // the first of them
	emptied     bool             // next to nothing is sent, until a packet has told how long the path takes without a queue
	bw          []sample         // what it delivered lately, in bits a second (most)
	full        float64
	fullN       int
	startup     bool
	again       bool    // startup is not the first
	thin        float64 // until this much is delivered the path was not full, for want of something to send; 0: it is
	round       time.Time
	lastAck     time.Time
	stood       time.Time // when it was last heard again after a standstill
	next        time.Time
	lostAt      time.Time            // when a packet was last given up on
	gone        map[uint32]time.Time // when what was given up on had left, while the other end may yet tell of it
	late        []sample             // by how many seconds packets came later than the usual round trip after others had overtaken them (most)
	asked       time.Time            // when the other end was last asked what came, having said nothing
	silent      bool                 // nothing is heard on it, though there should be, and there is another: only tried now and then
	try         bool                 // to ask it now
}

const never = time.Hour

func NewSender() *Sender { return &Sender{wake: make(chan struct{}, 1)} }

// AddPath gives the sender a path, the one to prefer first, and returns its
// number. write sends one packet, and may keep it.
func (s *Sender) AddPath(write func([]byte)) int {
	s.mu.Lock()
	n := len(s.paths)
	s.mu.Unlock()
	s.SetPath(n, write)
	return n
}

// SetPath gives the sender a new path as the one numbered i: nothing that is
// known of the one before holds for it, and what was on its way there goes
// again. i is at most the number of paths there are.
func (s *Sender) SetPath(i int, write func([]byte)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	p := &path{Sender: s, write: write, out: map[uint32]*packet{}, gone: map[uint32]time.Time{}, startup: true, deliveredAt: now, lastAck: now, rtt: time.Second, minRTT: never, next: now, round: now}
	if i == len(s.paths) {
		s.paths = append(s.paths, p)
	} else {
		old := s.paths[i]
		s.paths[i] = p
		old.giveBack()
		if s.main == old {
			s.main = nil
			for _, o := range s.paths {
				if s.main == nil && !o.silent {
					s.main, s.mainAt = o, now
				}
			}
		}
	}
	if s.main == nil {
		s.main, s.mainAt = p, now
	}
}

// giveBack puts what is on its way by a path to the front, for another.
func (p *path) giveBack() {
	var again []*frag
	for _, u := range p.unacked {
		if !u.got && u.by == p && !slices.Contains(p.queue, u) {
			again = append(again, u)
		}
	}
	p.Sender.queue = append(again, p.queue...)
}

func (p *path) rate() float64 {
	if len(p.bw) == 0 {
		return 300e3 // a guess, until something is measured
	}
	return math.Max(p.bw[0].v, 50e3)
}

// Room says whether the next message would leave at once, and the rate the
// paths in use have together.
func (s *Sender) Room() (bool, float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	room, bps := false, 0.0
	for _, p := range s.paths {
		if p.rests() {
			continue
		}
		room = room || float64(p.flight) < p.window()
		bps += p.rate()
	}
	return room && len(s.queue) == 0, bps
}

// Stats is a path as measured, for the log and the lab.
type Stats struct {
	Bps         float64
	RTT, MinRTT time.Duration
	Flight      int
	Silent      bool
	Main        bool
}

func (s *Sender) Stats() (all []Stats) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.paths {
		all = append(all, Stats{Bps: p.rate(), RTT: p.rtt, MinRTT: p.minRTT, Flight: p.flight, Silent: p.silent, Main: p == s.main})
	}
	return all
}

// helped says whether the other paths carry too: the main one is slow, or
// has just begun, or another has it now that is not preferred and it is time
// to see how the preferred one does.
func (s *Sender) helped(now time.Time) bool {
	return s.main.rate() < slow || s.main != s.paths[0] && now.Sub(s.mainAt)%retry < 2*time.Second
}

// rests says whether a path is not to be counted on now.
func (p *path) rests() bool {
	return p.silent || p != p.main && !p.main.silent && !p.helped(time.Now())
}

// choose moves to another path when it is clearly better: a message of the
// size of a new page would be there in less than two thirds of the time.
func (s *Sender) choose(now time.Time) {
	cost := func(p *path) time.Duration {
		return p.rtt/2 + time.Duration(30e3*8/p.rate()*float64(time.Second))
	}
	for _, p := range s.paths {
		if p == s.main || p.silent || p.minRTT == never || len(p.bw) == 0 {
			continue
		}
		if s.main.silent || now.Sub(s.mainAt) > time.Second && s.main.minRTT != never && 3*cost(p) < 2*cost(s.main) || p == s.paths[0] && p.rate() >= 2*slow {
			s.main, s.mainAt = p, now
		}
	}
}

// arrival is when bytes more would have arrived by this path.
func (p *path) arrival(bytes int) time.Duration {
	secs := func(b int) time.Duration { return time.Duration(float64(b) * 8 / p.rate() * float64(time.Second)) }
	return p.rtt/2 + max(0, secs(p.flight)-p.minRTT) + secs(bytes)
}

// slower says whether another path would have all that waits there before
// this one has its next packet there: messages are in order, and a packet on
// the slower path would hold them up.
func (p *path) slower() bool {
	if len(p.paths) < 2 || p.minRTT == never {
		return false
	}
	all := 0
	for _, g := range p.queue {
		all += len(g.b) + overhead
	}
	for _, o := range p.paths {
		if o != p && !o.rests() && o.minRTT != never && p.arrival(len(p.queue[0].b)+overhead) > o.arrival(all) {
			return true
		}
	}
	return false
}

// clear says whether a path shows no queue: one of the last two round trips
// was about as short as any. (Both are longer when packets wait; one alone
// may be by chance.)
func (p *path) clear() bool { return min(p.trips[0], p.trips[1]) <= p.minRTT*5/4 }

// free says whether a path that has just begun shows no queue yet. What was
// measured is less than it carries then, and does not hold it back.
func (p *path) free() bool { return p.startup && p.clear() }

func (p *path) window() float64 {
	switch {
	case p.minRTT == never:
		return 12 * Fragment
	case p.emptied:
		return 2 * Fragment
	}
	gain, least := 1.25, 6.*Fragment
	if p.free() {
		gain, least = 2.9, min(12*Fragment+p.delivered, 24*Fragment)
	} else if p.startup {
		gain = 2 // or it could not find out that there is more
	}
	// Round trips vary more as a queue grows: a window that followed would let it grow.
	varies := min(2*p.varies, p.minRTT/2)
	return math.Max(p.rate()/8*(gain*p.minRTT.Seconds()+varies.Seconds()), least)
}

// Send takes a message, which it keeps.
func (s *Sender) Send(b []byte) {
	s.mu.Lock()
	s.msg++
	n := (len(b) + Fragment - 1) / Fragment
	for i := range n {
		g := &frag{msg: s.msg, i: uint16(i), n: uint16(n), b: b[i*Fragment : min(len(b), (i+1)*Fragment)]}
		s.queue, s.unacked = append(s.queue, g), append(s.unacked, g)
	}
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run sends until done is closed.
func (s *Sender) Run(done <-chan struct{}) {
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		wait := s.Step()
		if wait == 0 {
			continue
		}
		t.Reset(wait)
		select {
		case <-done:
			return
		case <-s.wake:
		case <-t.C:
		}
	}
}

// Step sends what may be sent now, and returns when to come back: at once
// after a packet, soon while anything is on its way, later when nothing is.
func (s *Sender) Step() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.paths) == 0 {
		return 20 * time.Millisecond
	}
	if len(s.paths) > 1 {
		s.choose(time.Now())
	}
	wait := 2 * time.Millisecond
	if len(s.queue) == 0 && len(s.unacked) == 0 {
		wait = 20 * time.Millisecond
	}
	for _, p := range s.paths {
		wait = min(wait, p.step())
	}
	return wait
}

const later = never

func (p *path) step() time.Duration {
	now := time.Now()
	p.lose(now)
	if len(p.paths) > 1 {
		p.listen(now)
	}
	if wait := p.next.Sub(now); wait > 0 {
		return wait
	}
	ping := p.try || p.flight == 0 && (p.emptied || !p.silent && p.rests() && now.Sub(p.lastAck) > time.Second)
	if !ping && (p.rests() || float64(p.flight) >= p.window()) {
		return later
	}
	var g *frag
	limited := false
	for len(p.queue) > 0 && g == nil && !ping && !p.slower() {
		if g = p.queue[0]; g.got {
			g = nil
		}
		p.Sender.queue = p.queue[1:]
	}
	if g == nil && !ping { // nothing new: once more what may not have arrived, where packets are lost; at once if by another path
		limited = true
		if float64(p.flight) < p.rate()/8*p.minRTT.Seconds() {
			p.thin = p.delivered + float64(p.flight) + 1
		}
		for _, u := range p.unacked {
			if !u.got && u.sends > 0 && u.sends < 3 && (now.Sub(p.lostAt) < lossy && now.Sub(u.sent) > p.rtt/2+10*time.Millisecond || u.by != p) {
				g = u
				break
			}
		}
	}
	if ping { // is it there, and how far?
		g, p.try, limited = &frag{n: 1, got: true}, false, true
	}
	if g == nil {
		return later
	}
	p.pn++
	size := len(g.b) + overhead
	g.sent, g.by = now, p
	g.sends++
	if p.flight == 0 {
		p.deliveredAt = now
	}
	p.out[p.pn] = &packet{f: g, at: now, delivered: p.delivered, deliveredAt: p.deliveredAt, size: size,
		limited: limited || p.thin > 0 || len(p.queue) == 0 || p.emptied,
		filled:  !p.emptied && float64(p.flight+size) > .3*p.window(),
		alone:   p.emptied && p.flight < 2*Fragment,
	}
	p.flight += size
	pace := p.rate()
	switch {
	case p.free(): // the first window goes all but at once, as TCP's does
		pace = math.Max(2.9*pace, 2e6)
	case p.startup:
		pace *= 2
	default: // two round trips in eight faster, the next slower
		switch int(now.Sub(p.round)/max(p.minRTT, 20*time.Millisecond)) % 8 {
		case 0, 1:
			pace *= 1.5
		case 2:
			pace *= .5
		}
	}
	// A timer comes late by a millisecond or so: what it cost is made up for.
	from := p.next
	if now.Sub(from) > 3*time.Millisecond {
		from = now.Add(-3 * time.Millisecond)
	}
	if p.flight == size {
		from = now
	}
	p.next = from.Add(time.Duration(float64(size) * 8 / pace * float64(time.Second)))
	b := make([]byte, header, header+len(g.b))
	binary.BigEndian.PutUint32(b, p.pn)
	binary.BigEndian.PutUint32(b[4:], g.msg)
	binary.BigEndian.PutUint16(b[8:], g.i)
	binary.BigEndian.PutUint16(b[10:], g.n)
	p.write(append(b, g.b...))
	return 0
}

// quiet is how long nothing has been heard on a path after it should have
// been: 0 while it may yet come, and when nothing is on its way.
func (p *path) quiet(now time.Time) time.Duration {
	since := now
	for _, k := range p.out {
		if k.at.Before(since) {
			since = k.at
		}
	}
	if p.lastAck.After(since) {
		since = p.lastAck
	}
	return max(0, now.Sub(since)-p.rtt-max(4*p.varies, 50*time.Millisecond))
}

// listen finds that a path has gone silent while another has not: what is on
// its way there goes to the front, for the other.
func (p *path) listen(now time.Time) {
	if p.silent || p.minRTT == never || p.quiet(now) == 0 || !slices.ContainsFunc(p.paths, func(o *path) bool { return o != p && !o.silent }) {
		return
	}
	p.silent = true
	p.giveBack()
}

// lose finds what has to be sent again. A later packet having arrived is all
// but enough, unless packets were late lately, overtaken by others: then this
// one may be as late as they were. When nothing is heard though it should be,
// nothing is given up on, as all may only be waiting in a queue: the other end
// is asked, with a packet that has nothing in it, and its answer says what
// came and what did not. That is every half round trip, and less often the
// longer it lasts.
func (p *path) lose(now time.Time) {
	for len(p.late) > 0 && now.Sub(p.late[0].at) > lossy {
		p.late = p.late[1:]
	}
	late := 10 * time.Millisecond
	if len(p.late) > 0 {
		late = max(late, min(p.rtt/2, time.Duration(1.25*p.late[0].v*float64(time.Second))))
	}
	var gone []uint32
	for pn, k := range p.out {
		if pn < p.known && now.Sub(k.at) > p.rtt+late {
			gone = append(gone, pn)
		}
	}
	slices.Sort(gone)
	for _, pn := range slices.Backward(gone) { // each goes to the front: the oldest last
		p.drop(pn, p.out[pn])
	}
	if quiet := p.quiet(now); quiet > 0 && now.Sub(p.asked) > min(max(p.rtt/2, quiet/8), 5*time.Second) {
		p.try, p.asked = true, now
	}
}

func (p *path) drop(pn uint32, k *packet) {
	p.lostAt = time.Now()
	delete(p.out, pn)
	p.gone[pn] = k.at
	maps.DeleteFunc(p.gone, func(n uint32, _ time.Time) bool { return n+256 <= p.known })
	p.flight -= k.size
	if !k.f.got && !k.f.sent.After(k.at) && !slices.Contains(p.queue, k.f) {
		p.Sender.queue = append([]*frag{k.f}, p.queue...)
	}
}

// measure takes a round trip. When for a second each took longer than the
// window accounts for, the path carries much less than it did or has itself
// become longer. Both look the same until the queue is gone, so for once it is
// let go.
func (p *path) measure(now time.Time, rtt time.Duration, alone bool) {
	if alone && p.emptied {
		p.quickest, p.emptied, p.slowed = nil, false, 0
	}
	p.quickest = most(p.quickest, sample{now, -rtt.Seconds()}, 15*time.Second)
	p.minRTT = max(time.Duration(-p.quickest[0].v*float64(time.Second)), 100*time.Microsecond)
	if rtt.Seconds() <= p.window()*8/p.rate()+.02 {
		p.slowed, p.emptied = 0, false
		return
	}
	if p.slowed++; p.slowed == 1 {
		p.slowedAt = now
	}
	p.emptied = p.emptied || !p.startup && now.Sub(p.slowedAt) > max(time.Second, 4*p.minRTT)
}

// Ack takes what the Receiver said of the path numbered i.
func (s *Sender) Ack(i int, b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i >= len(s.paths) || len(b) != ackSize {
		return
	}
	p := s.paths[i]
	now := time.Now()
	largest := binary.BigEndian.Uint32(b)
	if largest > p.pn {
		return // of no packet that was sent
	}
	if p.quiet(now) > 0 {
		p.stood = now
	}
	p.lastAck, p.silent, p.try = now, false, false
	before := p.known
	p.known = max(p.known, largest)
	var newest *packet
	for d := uint32(0); d < 256 && d < largest; d++ {
		if b[4+d/8]&(1<<(d%8)) == 0 {
			continue
		}
		pn := largest - d
		k := p.out[pn]
		at, late := p.gone[pn]
		if k != nil {
			at, late = k.at, pn < before
		}
		if late {
			p.late = most(p.late, sample{now, (now.Sub(at) - p.rtt).Seconds()}, lossy)
			delete(p.gone, pn)
		}
		if k == nil {
			continue
		}
		delete(p.out, pn)
		p.flight -= k.size
		p.delivered += float64(k.size)
		k.f.got = true
		if newest == nil {
			newest = k
		}
	}
	if newest == nil {
		return
	}
	if p.delivered >= p.thin {
		p.thin = 0
	}
	p.deliveredAt = now
	rtt := now.Sub(newest.at)
	if p.minRTT == never {
		p.rtt = rtt
	}
	p.trips[0], p.trips[1] = p.trips[1], rtt
	p.varies = (3*p.varies + (rtt - p.rtt).Abs()) / 4
	p.rtt = (7*p.rtt + rtt) / 8
	p.measure(now, rtt, newest.alone)
	took := math.Max(now.Sub(newest.deliveredAt).Seconds(), newest.at.Sub(newest.deliveredAt).Seconds())
	if took > 0 && took >= p.minRTT.Seconds()*.9 && newest.f.msg > 0 {
		bps := (p.delivered - newest.delivered) * 8 / took
		waits := p.slowed >= 8 && newest.at.After(p.stood)
		if !newest.limited || len(p.bw) == 0 || bps > p.rate() || waits && newest.filled {
			// Old ones go only as new ones come: having had little to send says nothing about the path.
			// Where packets wait, what arrives now is all that it carries.
			keep := max(12*p.minRTT, 4*time.Second)
			if waits {
				keep = max(p.minRTT, time.Second/2)
			}
			p.bw = most(p.bw, sample{now, bps}, keep)
		}
	}
	if p.startup && len(p.bw) > 0 && p.rtt > p.minRTT*5/4+2*p.varies {
		p.startup = false // packets wait on the way: it is full, though there may never be enough to send to see its rate stay the same
	}
	if !p.startup && len(p.bw) > 0 {
		// It carries half as much again as it did: find out quickly how much more there is.
		if r := p.rate(); r > 1.5*p.full && p.clear() {
			p.startup, p.again, p.fullN, p.round, p.full = true, true, 0, now, r
		} else {
			p.full = min(p.full, r)
		}
	}
	if p.again && p.thin > 0 {
		p.startup = false // there is not enough to send to find out, and by when there is it may carry less
	}
	if p.startup && now.Sub(p.round) > p.rtt+4*p.varies && !newest.limited {
		p.round = now
		if r := p.rate(); r > p.full*1.2 {
			p.full, p.fullN = r, 0
		} else if p.fullN++; p.fullN >= 3 {
			p.startup = false
		}
	}
	live := p.unacked[:0]
	for _, g := range p.unacked {
		if !g.got {
			live = append(live, g)
		}
	}
	clear(p.unacked[len(live):])
	p.Sender.unacked = live
}
