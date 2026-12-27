package flow

import (
	"encoding/binary"
	"sync"
	"time"
)

// ackSize: the last packet that arrived, and which of the 256 up to it did.
const ackSize = 4 + 32

// The most of a message, and of the messages after the one that is waited
// for, that is kept: the other end is trusted, but not with all the memory.
const (
	maxFragments = 16 << 20 / Fragment
	maxAhead     = 4096
)

// Receiver is the end that gets the messages.
type Receiver struct {
	deliver func([]byte)

	mu       sync.Mutex
	paths    []*arrivals
	parts    map[uint32]*message
	expected uint32
}

type message struct {
	b    [][]byte
	have int
}

type arrivals struct {
	ack     func([]byte)
	largest uint32
	seen    [8]uint32 // of the last 256, the bit of each packet's number
	since   int
	carried time.Time
}

// NewReceiver calls deliver with each message, whole and in order, one at a
// time.
func NewReceiver(deliver func([]byte)) *Receiver {
	return &Receiver{deliver: deliver, parts: map[uint32]*message{}, expected: 1}
}

// AddPath gives the receiver a path and returns its number. ack sends what
// Sender.Ack takes back to the other end; it may be lost.
func (r *Receiver) AddPath(ack func([]byte)) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.paths = append(r.paths, &arrivals{ack: ack})
	return len(r.paths) - 1
}

// SetPath is Sender.SetPath, for this end.
func (r *Receiver) SetPath(i int, ack func([]byte)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.paths = append(r.paths[:min(i, len(r.paths))], append([]*arrivals{{ack: ack}}, r.paths[min(i+1, len(r.paths)):]...)...)
}

// Carried says whether part of a message came by the path numbered i in the last while.
func (r *Receiver) Carried(i int, within time.Duration) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return i < len(r.paths) && time.Since(r.paths[i].carried) < within
}

// Arrive takes a packet that came by the path numbered i, and keeps it.
func (r *Receiver) Arrive(i int, b []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(b) < header || i >= len(r.paths) {
		return
	}
	p := r.paths[i]
	pn, msg, at, n := binary.BigEndian.Uint32(b), binary.BigEndian.Uint32(b[4:]), binary.BigEndian.Uint16(b[8:]), binary.BigEndian.Uint16(b[10:])
	next := p.largest > 0 && pn == p.largest+1
	if !p.mark(pn) {
		return
	}
	p.since++
	if msg > 0 {
		p.carried = time.Now()
	}
	if at < n && n <= maxFragments && msg >= r.expected && msg < r.expected+maxAhead {
		r.keep(msg, at, n, b[header:])
	}
	if p.since >= 2 || !next || at == n-1 {
		p.since = 0
		p.ack(p.arrived())
	}
}

func (r *Receiver) keep(msg uint32, at, n uint16, b []byte) {
	m := r.parts[msg]
	if m == nil {
		m = &message{b: make([][]byte, n)}
		r.parts[msg] = m
	}
	if int(at) >= len(m.b) || m.b[at] != nil {
		return
	}
	m.b[at] = b
	m.have++
	for m = r.parts[r.expected]; m != nil && m.have == len(m.b); m = r.parts[r.expected] {
		var whole []byte
		for _, x := range m.b {
			whole = append(whole, x...)
		}
		delete(r.parts, r.expected)
		r.expected++
		r.deliver(whole)
	}
}

// mark notes a packet's arrival, and says whether it is not too old to say so.
func (p *arrivals) mark(pn uint32) bool {
	if pn == 0 || pn+256 <= p.largest {
		return false
	}
	for n := p.largest + 1; n <= pn && n <= p.largest+256; n++ {
		p.seen[n%256/32] &^= 1 << (n % 32)
	}
	p.largest = max(p.largest, pn)
	p.seen[pn%256/32] |= 1 << (pn % 32)
	return true
}

func (p *arrivals) arrived() []byte {
	b := make([]byte, ackSize)
	binary.BigEndian.PutUint32(b, p.largest)
	for d := uint32(0); d < 256 && d < p.largest; d++ {
		if n := p.largest - d; p.seen[n%256/32]&(1<<(n%32)) != 0 {
			b[4+d/8] |= 1 << (d % 8)
		}
	}
	return b
}
