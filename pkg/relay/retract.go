package relay

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// Taking notices back: once the owner has dealt with a thread's notices, on
// whatever device, the ones their other devices show are cleared by a
// background push naming the threads (docs/notifications.md §6.3). The push
// service promises neither that such a push arrives nor more than two or
// three of them an hour, so they are few, and each names all there is to
// clear; what still stays, the app clears when it is opened. That is also
// why this is kept in memory: a relay that restarts forgets it.

const (
	// retractEvery is the least time between two background pushes to a device.
	retractEvery = 20 * time.Minute
	// retractKept is how long a thread is remembered.
	retractKept = 24 * time.Hour
	// retractMax is how many threads one push names: well under the 4 KB a
	// push may have.
	retractMax = 64
)

// noticeLog is what the relay sent of each owner's threads, and which are
// dealt with.
type noticeLog struct {
	every time.Duration

	mu     sync.Mutex
	owners map[string]*ownerNotices
	swept  time.Time
}

type ownerNotices struct {
	settled map[string]noticeMark // by threadID
	devices map[string]*deviceNotices
}

type deviceNotices struct {
	sent map[string]noticeMark // by threadID
	// last is when the last background push went; due says one is to come.
	last time.Time
	due  bool
}

// noticeMark is how far a thread has come.
type noticeMark struct {
	seq uint64
	at  time.Time
}

func (l *noticeLog) ownerLocked(ownerID string) *ownerNotices {
	if l.owners == nil {
		l.owners = map[string]*ownerNotices{}
	}
	o := l.owners[ownerID]
	if o == nil {
		o = &ownerNotices{settled: map[string]noticeMark{}, devices: map[string]*deviceNotices{}}
		l.owners[ownerID] = o
	}
	return o
}

// send notes that a notice goes to a device. It is false for one whose
// thread was dealt with first: the two came in the other order. A notice
// without a seq is an older machine's, which settles none.
func (l *noticeLog) send(ownerID, device, thread string, seq uint64, now time.Time) bool {
	if seq == 0 || thread == "" {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweepLocked(now)
	o := l.ownerLocked(ownerID)
	if seq <= o.settled[thread].seq {
		return false
	}
	d := o.devices[device]
	if d == nil {
		d = &deviceNotices{sent: map[string]noticeMark{}}
		o.devices[device] = d
	}
	if seq > d.sent[thread].seq {
		d.sent[thread] = noticeMark{seq, now}
	}
	return true
}

// settle notes that a thread's notices up to seq are dealt with. It returns
// the devices to send a background push to, and after how long.
func (l *noticeLog) settle(ownerID, thread string, seq uint64, now time.Time) map[string]time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweepLocked(now)
	o := l.ownerLocked(ownerID)
	if seq <= o.settled[thread].seq {
		return nil
	}
	o.settled[thread] = noticeMark{seq, now}
	out := map[string]time.Duration{}
	for key, d := range o.devices {
		if sent, ok := d.sent[thread]; ok && sent.seq <= seq && !d.due {
			d.due = true
			out[key] = max(0, l.every-now.Sub(d.last))
		}
	}
	return out
}

// dealtWith says whether a thread's notices up to seq are.
func (l *noticeLog) dealtWith(ownerID, thread string, seq uint64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	o := l.owners[ownerID]
	return o != nil && seq <= o.settled[thread].seq
}

// retract is what a device is to clear now: each thread it was sent notices
// of that is dealt with, and up to which seq.
func (l *noticeLog) retract(ownerID, device string, now time.Time) map[string]uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweepLocked(now)
	o := l.owners[ownerID]
	if o == nil || o.devices[device] == nil {
		return nil
	}
	d := o.devices[device]
	d.due, d.last = false, now
	out := map[string]uint64{}
	for thread, sent := range d.sent {
		if s := o.settled[thread]; s.seq >= sent.seq {
			out[thread] = s.seq
		}
	}
	for len(out) > retractMax { // the oldest go first
		oldest := ""
		for t := range out {
			if oldest == "" || o.settled[t].at.Before(o.settled[oldest].at) {
				oldest = t
			}
		}
		delete(out, oldest)
	}
	return out
}

// sweepLocked forgets, every hour, what is past retractKept.
func (l *noticeLog) sweepLocked(now time.Time) {
	if now.Sub(l.swept) < time.Hour {
		return
	}
	l.swept = now
	old := func(m map[string]noticeMark) {
		for t, n := range m {
			if now.Sub(n.at) > retractKept {
				delete(m, t)
			}
		}
	}
	for id, o := range l.owners {
		old(o.settled)
		for key, d := range o.devices {
			old(d.sent)
			if len(d.sent) == 0 && !d.due && now.Sub(d.last) > l.every {
				delete(o.devices, key)
			}
		}
		if len(o.settled) == 0 && len(o.devices) == 0 {
			delete(l.owners, id)
		}
	}
}

// settleNotices takes back what ownerID's devices were sent of thread up to seq.
func (s *Server) settleNotices(ownerID, thread string, seq uint64) {
	if s.cfg.Pusher == nil || ownerID == "" || thread == "" {
		return
	}
	thread = threadID(thread)
	s.takeBack(ownerID, thread, seq)
	s.dropSettled(ownerID, thread, seq) // noted first: one held just now looks (keepHeld)
	s.publish(ownerID, Event{Kind: EventSettled, ID: settledID(thread, seq)})
}

// takeBack has the devices this node sent a thread's notices to clear them.
func (s *Server) takeBack(ownerID, thread string, seq uint64) {
	for device, wait := range s.notices.settle(ownerID, thread, seq, time.Now()) {
		time.AfterFunc(wait, func() { s.retract(ownerID, device) })
	}
}

// settledID names a thread and how far it is dealt with in an Event.
func settledID(thread string, seq uint64) string {
	return thread + ":" + strconv.FormatUint(seq, 10)
}

func parseSettledID(id string) (thread string, seq uint64, ok bool) {
	thread, n, _ := strings.Cut(id, ":")
	seq, err := strconv.ParseUint(n, 10, 64)
	return thread, seq, err == nil && thread != ""
}

// settleOwn is settleNotices for a thread of the relay's own notices, up to now.
func (s *Server) settleOwn(ownerID, thread string) {
	s.settleNotices(ownerID, thread, uint64(time.Now().UnixMicro()))
}

func (s *Server) retract(ownerID, device string) {
	select {
	case <-s.stop:
		return
	default:
	}
	threads := s.notices.retract(ownerID, device, time.Now())
	if len(threads) == 0 {
		return
	}
	t, err := s.loadTenant(ownerID)
	if err != nil || t == nil {
		return
	}
	pt := s.pushTargets(t)[device]
	if pt == nil {
		return
	}
	reg := &identityv1.PushRegistration{}
	identity.Unverified(pt.Registration, reg) // verified by pushTargets
	payload, _ := json.Marshal(map[string]any{
		"aps":     map[string]any{"content-available": 1},
		"hermesh": map[string]any{"r": threads},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.cfg.Pusher.Push(ctx, Push{Token: reg.Token, Environment: reg.Environment, Payload: payload, Background: true}); err != nil {
		s.pushFailed(ownerID, device, reg, err)
	}
}
