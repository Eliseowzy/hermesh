package relay

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/metrics"
)

// Keeping a phone quiet while its owner uses another device
// (docs/notifications-presence.md). The owner's devices say whether they are
// in use, once the owner agreed to it on a phone; a notice for that phone
// then waits here, sealed as it came, until the owner has dealt with it
// elsewhere (dropped), left the other device, or it has waited long enough
// (sent). Whatever is unknown, out of date or fails counts as nobody using
// anything: the notice goes out at once.
//
// Who is in use is never logged nor counted by owner.

const (
	// activityEvery is how often a device in use says so, and activityKept how
	// long that counts: three times as long and 20 s, so that one or two lost
	// reports change nothing.
	activityEvery = 30 * time.Second
	activityKept  = 3*activityEvery + 20*time.Second
	// activityIdle is how long without input makes a computer not in use.
	activityIdle = 2 * time.Minute
	// activityPerMinute bounds a device's reports.
	activityPerMinute = 30

	// heldAsk is how long a notice that asks for something waits at most;
	// one that tells of a result waits until the owner leaves the other device.
	heldAsk = 3 * time.Minute
	// heldFor: after this a notice is not sent any more.
	heldFor = time.Hour
	// heldMax is how many notices wait for one device; any more go out.
	heldMax = 64
	// heldCheck is how often the notices whose time came are looked for, and
	// heldBatch how many at once.
	heldCheck = 5 * time.Second
	heldBatch = 100
	// heldLease is how long a node has to send what it took before another may.
	heldLease = time.Minute
)

// HeldNotice is a notice that waits, for one device.
type HeldNotice struct {
	OwnerID, DeviceKeyID string
	// Thread is its threadID.
	Thread      string
	Seq         uint64
	Kind, Alert string
	Sealed      []byte
	// RingAt is when it goes out regardless; zero for one that tells of a result.
	RingAt time.Time
	// DropAt is when it is given up.
	DropAt time.Time
	// CheckAt is when to look at it next.
	CheckAt time.Time
}

// HeldStore keeps the notices that wait, across restarts and for every node.
// A Backend may implement it; otherwise they are kept in memory.
type HeldStore interface {
	// HoldNotice keeps n in place of an older one of its device and thread,
	// with the earlier RingAt of the two where both have one. False: n's device
	// has heldMax others waiting, and n is not kept.
	HoldNotice(n HeldNotice, maxPerDevice int) (bool, error)
	// TakeHeld takes up to limit notices, oldest first, that nobody else has
	// taken: ownerID's whatever their CheckAt, or with "" everyone's whose
	// CheckAt has come. They are the caller's until now+lease, and are due
	// then unless it put them back or dropped them.
	TakeHeld(ownerID string, now time.Time, lease time.Duration, limit int) ([]HeldNotice, error)
	// PutBackHeld gives back one that waits on, until at.
	PutBackHeld(n HeldNotice, at time.Time) error
	// DropHeld forgets a thread's notices up to seq: a device's, or with ""
	// every device's. It returns how many there were.
	DropHeld(ownerID, deviceKeyID, thread string, seq uint64) (int, error)
}

// ActivityStore knows which devices are in use, on every node. A Cluster may
// implement it; otherwise it is kept in memory. Either way it forgets by
// itself, and keeps no history.
type ActivityStore interface {
	// SetInUse notes that a device is in use for the next kept, or with 0
	// that it no longer is. It says whether that changed.
	SetInUse(ownerID, deviceKeyID string, kept time.Duration) (changed bool, err error)
	// InUse is the owner's devices in use, and for how much longer that counts.
	InUse(ownerID string) (map[string]time.Duration, error)
	// ForgetInUse forgets all of the owner's.
	ForgetInUse(ownerID string) error
}

// --- The rules ---

// heldRing is when a notice of this kind goes out regardless (zero: it may
// wait as long as the owner uses the other device); false for one that never
// waits.
func heldRing(alert string, now time.Time) (time.Time, bool) {
	switch alert {
	case "question", "session_request", "her_request":
		return now.Add(heldAsk), true
	case "turn_done", "failure", "her_reply":
		return time.Time{}, true
	}
	return time.Time{}, false
}

type heldStep int

const (
	heldSend heldStep = iota
	heldWait
	heldDrop
)

// next is what becomes of n now: send it, drop it, or let it wait until the
// time returned. onlyInUse: its device still wants that.
func (n *HeldNotice) next(onlyInUse bool, inUse map[string]time.Duration, now time.Time) (heldStep, time.Time) {
	if !now.Before(n.DropAt) {
		return heldDrop, time.Time{}
	}
	if !onlyInUse {
		return heldSend, time.Time{}
	}
	if inUse[n.DeviceKeyID] > 0 {
		// The owner has the app open: it shows what is unread, and only what
		// waits for an answer is worth a banner.
		if n.RingAt.IsZero() {
			return heldDrop, time.Time{}
		}
		return heldSend, time.Time{}
	}
	if !n.RingAt.IsZero() && !now.Before(n.RingAt) {
		return heldSend, time.Time{}
	}
	elsewhere := time.Duration(0)
	for _, left := range inUse {
		elsewhere = max(elsewhere, left)
	}
	if elsewhere <= 0 {
		return heldSend, time.Time{}
	}
	at := now.Add(elsewhere)
	for _, t := range []time.Time{n.RingAt, n.DropAt} {
		if !t.IsZero() && t.Before(at) {
			at = t
		}
	}
	return heldWait, at
}

// --- What the devices report ---

func (s *Server) activities() ActivityStore {
	if as, ok := s.cluster.(ActivityStore); ok {
		return as
	}
	return &s.activityMem
}

func (s *Server) heldStore() HeldStore {
	if hs, ok := s.store.(HeldStore); ok {
		return hs
	}
	return &s.heldMem
}

// consents is the registrations by which the owner agreed that their devices
// report: none, and nobody does.
func consents(targets map[string]*relayv1.PushTarget) []*relayv1.PushTarget {
	var out []*relayv1.PushTarget
	for _, key := range sortedKeys(targets) {
		reg := &identityv1.PushRegistration{}
		identity.Unverified(targets[key].Registration, reg) // verified by pushTargets
		if reg.OnlyInUse {
			out = append(out, targets[key])
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// activity is what a device is told; nil where the relay sends no
// notifications, and so has no use for any of it.
func (s *Server) activity(t *tenant, device string) *relayv1.Activity {
	if s.cfg.Pusher == nil {
		return nil
	}
	a := &relayv1.Activity{Consents: consents(s.pushTargets(t)), EverySeconds: uint32(activityEvery.Seconds()), IdleSeconds: uint32(activityIdle.Seconds())}
	if len(a.Consents) == 0 {
		return a
	}
	inUse, err := s.activities().InUse(t.ownerID)
	if err != nil {
		s.log.Warn("reading which devices are in use", "err", err)
		return a
	}
	for other := range inUse {
		a.InUseElsewhere = a.InUseElsewhere || other != device
	}
	return a
}

func (o *ownerControl) ReportActivity(ctx context.Context, req *relayv1.ReportActivityRequest) (*relayv1.ReportActivityResponse, error) {
	s := o.s
	p := peerFrom(ctx)
	if p.deviceCert == nil {
		return nil, errf(connect.CodePermissionDenied, "only a trusted device reports whether it is in use")
	}
	device := identity.KeyID(p.subject.PublicKey)
	if !s.activityLimit.Allow(p.t.ownerID + ":" + device) {
		return nil, errf(connect.CodeResourceExhausted, "too many reports")
	}
	if s.cfg.Pusher == nil {
		return &relayv1.ReportActivityResponse{}, nil
	}
	kept := time.Duration(0)
	if req.InUse && len(consents(s.pushTargets(p.t))) > 0 {
		kept = activityKept
	}
	changed, err := s.activities().SetInUse(p.t.ownerID, device, kept)
	if err != nil {
		s.log.Warn("noting which devices are in use", "err", err)
	} else if changed {
		s.activityChanged(p.t.ownerID)
	}
	return &relayv1.ReportActivityResponse{Activity: s.activity(p.t, device)}, nil
}

// activityChanged looks again at what waits for the owner, and has their
// devices hear of it.
func (s *Server) activityChanged(ownerID string) {
	go s.checkHeld(ownerID)
	s.wakeOwnerID(ownerID)
}

// consentChanged: a device registered anew, perhaps with another choice, or
// was removed.
func (s *Server) consentChanged(t *tenant) {
	if s.cfg.Pusher == nil {
		return
	}
	if len(consents(s.pushTargets(t))) == 0 {
		if err := s.activities().ForgetInUse(t.ownerID); err != nil {
			s.log.Warn("forgetting which devices are in use", "err", err)
		}
	}
	go s.checkHeld(t.ownerID)
	s.wakeOwner(t)
}

// --- What waits ---

var (
	mHeldNot     = metrics.Default.Counter(`hermesh_relay_held_notices_total{event="sent_at_once"}`)
	mHeld        = metrics.Default.Counter(`hermesh_relay_held_notices_total{event="held"}`)
	mHeldSettled = metrics.Default.Counter(`hermesh_relay_held_notices_total{event="settled"}`)
	mHeldLeft    = metrics.Default.Counter(`hermesh_relay_held_notices_total{event="sent_on_leaving"}`)
	mHeldDue     = metrics.Default.Counter(`hermesh_relay_held_notices_total{event="sent_when_due"}`)
	mHeldDropped = metrics.Default.Counter(`hermesh_relay_held_notices_total{event="dropped"}`)
)

// hold keeps a machine's notice for later if the owner uses another device.
// False: it is to go out now.
func (s *Server) hold(ownerID string, reg *identityv1.PushRegistration, sn *relayv1.SealedNotice) bool {
	if !reg.OnlyInUse || sn.Seq == 0 || sn.Thread == "" {
		return false
	}
	now := time.Now()
	n := HeldNotice{OwnerID: ownerID, DeviceKeyID: sn.DeviceKeyId, Thread: threadID(sn.Thread), Seq: sn.Seq, Kind: sn.Kind, Alert: sn.Alert,
		Sealed: sn.Sealed, DropAt: now.Add(heldFor)}
	if s.keepHeld(&n, now) {
		return true
	}
	mHeldNot.Inc()
	// It goes out, and stands for what its thread had waiting.
	if _, err := s.heldStore().DropHeld(ownerID, n.DeviceKeyID, n.Thread, n.Seq); err != nil {
		s.log.Warn("dropping a held notice", "err", err)
	}
	return false
}

func (s *Server) keepHeld(n *HeldNotice, now time.Time) bool {
	var waits bool
	if n.RingAt, waits = heldRing(n.Alert, now); !waits {
		return false
	}
	covered := func() (time.Time, bool) {
		inUse, err := s.activities().InUse(n.OwnerID)
		if err != nil {
			s.log.Warn("reading which devices are in use", "err", err)
			return time.Time{}, false
		}
		if inUse[n.DeviceKeyID] > 0 {
			return time.Time{}, false
		}
		step, at := n.next(true, inUse, now)
		return at, step == heldWait
	}
	at, ok := covered()
	if !ok {
		return false
	}
	n.CheckAt = at
	if kept, err := s.heldStore().HoldNotice(*n, heldMax); err != nil || !kept {
		if err != nil {
			s.log.Warn("holding a notice", "err", err)
		}
		return false
	}
	mHeld.Inc()
	// The owner may have left, or dealt with it, before it was kept.
	if s.notices.dealtWith(n.OwnerID, n.Thread, n.Seq) {
		s.dropSettled(n.OwnerID, n.Thread, n.Seq)
	} else if _, ok := covered(); !ok {
		go s.checkHeld(n.OwnerID)
	}
	return true
}

func (s *Server) dropSettled(ownerID, thread string, seq uint64) {
	k, err := s.heldStore().DropHeld(ownerID, "", thread, seq)
	if err != nil {
		s.log.Warn("dropping held notices", "err", err)
	}
	mHeldSettled.Add(int64(k))
}

// heldLoop sends what has waited long enough, until the server closes.
func (s *Server) heldLoop() {
	tk := time.NewTicker(heldCheck)
	defer tk.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-tk.C:
			s.checkHeld("")
		}
	}
}

// checkHeld looks at what waits for an owner, or with "" at everyone's whose
// time has come, and sends, drops or leaves each.
func (s *Server) checkHeld(ownerID string) {
	limit := heldBatch
	if ownerID != "" {
		limit = 16 * heldMax // all of them: what waits on would be taken again
	}
	for {
		taken := time.Now()
		ns, err := s.heldStore().TakeHeld(ownerID, taken, heldLease, limit)
		if err != nil {
			select {
			case <-s.stop: // closing
			default:
				s.log.Warn("reading held notices", "err", err)
			}
			return
		}
		byOwner := map[string][]HeldNotice{}
		for _, n := range ns {
			byOwner[n.OwnerID] = append(byOwner[n.OwnerID], n)
		}
		var wg sync.WaitGroup
		for owner, ns := range byOwner {
			wg.Go(func() { s.checkOwnerHeld(owner, ns, taken) })
		}
		wg.Wait()
		if ownerID != "" || len(ns) < limit {
			return
		}
	}
}

func (s *Server) checkOwnerHeld(ownerID string, ns []HeldNotice, taken time.Time) {
	t, err := s.loadTenant(ownerID)
	if err != nil {
		return // looked at again once the lease is over
	}
	var targets map[string]*relayv1.PushTarget
	if t != nil {
		targets = s.pushTargets(t)
	}
	inUse, err := s.activities().InUse(ownerID)
	if err != nil {
		s.log.Warn("reading which devices are in use", "err", err)
		inUse = nil
	}
	slices.SortFunc(ns, func(a, b HeldNotice) int { return cmp.Compare(a.Seq, b.Seq) })
	rang := map[string]bool{}
	waits := false
	for _, n := range ns {
		// What can't be sent well within the lease is left to the next look.
		if time.Since(taken) > heldLease/2 {
			return
		}
		pt := targets[n.DeviceKeyID]
		step, at, reg := heldDrop, time.Time{}, &identityv1.PushRegistration{}
		if pt != nil {
			identity.Unverified(pt.Registration, reg) // verified by pushTargets
			step, at = n.next(reg.OnlyInUse, inUse, time.Now())
		}
		switch step {
		case heldWait:
			waits = true
			err = s.heldStore().PutBackHeld(n, at)
		case heldDrop:
			mHeldDropped.Inc()
			_, err = s.heldStore().DropHeld(ownerID, n.DeviceKeyID, n.Thread, n.Seq)
		case heldSend:
			// Of several at once only the first makes a sound.
			if s.notices.send(ownerID, n.DeviceKeyID, n.Thread, n.Seq, time.Now()) {
				ctx, cancel := context.WithTimeout(context.Background(), heldLease/4)
				perr := s.cfg.Pusher.Push(ctx, noticePush(reg, n.Sealed, n.Kind, n.Thread, n.Seq, rang[n.DeviceKeyID]))
				cancel()
				if perr != nil {
					s.pushFailed(ownerID, n.DeviceKeyID, reg, perr)
					if !errors.As(perr, new(PushRefused)) {
						continue // tried again once the lease is over
					}
				} else if rang[n.DeviceKeyID] = true; !n.RingAt.IsZero() && !time.Now().Before(n.RingAt) {
					mHeldDue.Inc()
				} else {
					mHeldLeft.Inc()
				}
			}
			_, err = s.heldStore().DropHeld(ownerID, n.DeviceKeyID, n.Thread, n.Seq)
		}
		if err != nil {
			s.log.Warn("keeping held notices", "err", err)
		}
	}
	// Whoever looked because a device was left found these taken.
	if now, err := s.activities().InUse(ownerID); waits && (err != nil || !slices.Equal(sortedKeys(now), sortedKeys(inUse))) {
		s.checkHeld(ownerID)
	}
}

// --- In memory ---

type memoryHeld struct {
	mu sync.Mutex
	m  map[heldKey]*heldEntry
}

type heldKey struct{ owner, device, thread string }

type heldEntry struct {
	HeldNotice
	taken time.Time // whose it is until then
}

func (m *memoryHeld) HoldNotice(n HeldNotice, maxPerDevice int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := heldKey{n.OwnerID, n.DeviceKeyID, n.Thread}
	if old := m.m[k]; old != nil {
		if old.Seq >= n.Seq {
			return true, nil
		}
		if !old.RingAt.IsZero() && !n.RingAt.IsZero() && old.RingAt.Before(n.RingAt) {
			n.RingAt = old.RingAt
			if n.RingAt.Before(n.CheckAt) {
				n.CheckAt = n.RingAt
			}
		}
	} else {
		waiting := 0
		for o := range m.m {
			if o.owner == k.owner && o.device == k.device {
				waiting++
			}
		}
		if waiting >= maxPerDevice {
			return false, nil
		}
	}
	if m.m == nil {
		m.m = map[heldKey]*heldEntry{}
	}
	m.m[k] = &heldEntry{HeldNotice: n}
	return true, nil
}

func (m *memoryHeld) TakeHeld(ownerID string, now time.Time, lease time.Duration, limit int) ([]HeldNotice, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var due []*heldEntry
	for k, e := range m.m {
		if !now.Before(e.taken) && (k.owner == ownerID || ownerID == "" && !now.Before(e.CheckAt)) {
			due = append(due, e)
		}
	}
	slices.SortFunc(due, func(a, b *heldEntry) int { return a.CheckAt.Compare(b.CheckAt) })
	var out []HeldNotice
	for _, e := range due[:min(limit, len(due))] {
		e.taken = now.Add(lease)
		e.CheckAt = e.taken
		out = append(out, e.HeldNotice)
	}
	return out, nil
}

func (m *memoryHeld) PutBackHeld(n HeldNotice, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.m[heldKey{n.OwnerID, n.DeviceKeyID, n.Thread}]; e != nil && e.Seq == n.Seq {
		e.CheckAt, e.taken = at, time.Time{}
	}
	return nil
}

func (m *memoryHeld) DropHeld(ownerID, deviceKeyID, thread string, seq uint64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for k, e := range m.m {
		if k.owner == ownerID && k.thread == thread && (deviceKeyID == "" || k.device == deviceKeyID) && e.Seq <= seq {
			delete(m.m, k)
			n++
		}
	}
	return n, nil
}

func (m *memoryHeld) forget(ownerID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.m {
		if k.owner == ownerID {
			delete(m.m, k)
		}
	}
}

type memoryActivity struct {
	mu sync.Mutex
	m  map[string]map[string]time.Time // owner, device: in use until
}

func (m *memoryActivity) SetInUse(ownerID, device string, kept time.Duration) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	was := now.Before(m.m[ownerID][device])
	if kept <= 0 {
		delete(m.m[ownerID], device)
		if len(m.m[ownerID]) == 0 {
			delete(m.m, ownerID)
		}
		return was, nil
	}
	if m.m == nil {
		m.m = map[string]map[string]time.Time{}
	}
	if m.m[ownerID] == nil {
		m.m[ownerID] = map[string]time.Time{}
	}
	m.m[ownerID][device] = now.Add(kept)
	return !was, nil
}

func (m *memoryActivity) InUse(ownerID string) (map[string]time.Duration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	out := map[string]time.Duration{}
	for device, until := range m.m[ownerID] {
		if now.Before(until) {
			out[device] = until.Sub(now)
		} else {
			delete(m.m[ownerID], device)
		}
	}
	if len(m.m[ownerID]) == 0 {
		delete(m.m, ownerID)
	}
	return out, nil
}

func (m *memoryActivity) ForgetInUse(ownerID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.m, ownerID)
	return nil
}
