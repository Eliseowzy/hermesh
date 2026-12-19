package relay

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// holdPusher keeps what goes to the push service, as "phone/thread", with
// "(quiet)" for one without a sound.
type holdPusher struct {
	mu   sync.Mutex
	sent []string
	// cleared is the background pushes, whole.
	cleared []string
	fail    error
}

func (p *holdPusher) fails(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fail = err
}

func (p *holdPusher) Push(_ context.Context, x Push) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fail != nil {
		return p.fail
	}
	if x.Background {
		p.cleared = append(p.cleared, string(x.Payload))
		return nil
	}
	var v struct {
		Aps map[string]any `json:"aps"`
	}
	json.Unmarshal(x.Payload, &v)
	s := x.Token + "/" + x.Thread
	if v.Aps["sound"] == nil {
		s += "(quiet)"
	}
	p.sent = append(p.sent, s)
	return nil
}

// holdLab is a relay with one owner and their devices, called as their
// connections would call it, under synctest's clock.
type holdLab struct {
	t     *testing.T
	nodes []*Server
	push  *holdPusher
	logs  *bytes.Buffer
	root  *identity.SoftwareKey
	roots map[string]*identity.SoftwareKey // a device's own root key, if not root
	owner string
	keys  map[string]*identity.SoftwareKey
	seq   uint64
}

func newHoldLab(t *testing.T, cfgs ...Config) *holdLab {
	t.Helper()
	if len(cfgs) == 0 {
		cfgs = []Config{{Backend: newMemClusterBackend()}}
	}
	l := &holdLab{t: t, push: &holdPusher{}, logs: &bytes.Buffer{}, keys: map[string]*identity.SoftwareKey{}}
	l.root, _ = identity.GenerateKey()
	l.owner = identity.OwnerID(identity.MarshalPublicKey(l.root.Public()))
	chain := &identityv1.RootChain{Certs: []*identityv1.Signed{l.sign(&identityv1.RootCert{OwnerId: l.owner, Version: 1, IssuedAt: timestamppb.Now(),
		RootKeys: []*identityv1.RootKey{{PublicKey: identity.MarshalPublicKey(l.root.Public())}}}, l.root)}}
	for _, cfg := range cfgs {
		cfg.Hosted, cfg.Pusher, cfg.Logger = true, l.push, slog.New(slog.NewTextHandler(l.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		s, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		l.nodes = append(l.nodes, s)
	}
	if _, err := l.nodes[0].RegisterOwner(chain); err != nil {
		t.Fatal(err)
	}
	return l
}

func (l *holdLab) sign(m proto.Message, k identity.Signer) *identityv1.Signed {
	l.t.Helper()
	s, err := identity.Sign(m, k)
	if err != nil {
		l.t.Fatal(err)
	}
	return s
}

func (l *holdLab) key(device string) *identity.SoftwareKey {
	if l.keys[device] == nil {
		l.keys[device], _ = identity.GenerateKey()
	}
	return l.keys[device]
}

func (l *holdLab) id(device string) string {
	return identity.KeyID(l.key(device).Public())
}

// as is the context of a call by device on node.
func (l *holdLab) as(node int, device string) context.Context {
	l.t.Helper()
	tn, err := l.nodes[node].loadTenant(l.owner)
	if err != nil || tn == nil {
		l.t.Fatalf("tenant: %v", err)
	}
	pub := l.key(device).Public()
	return context.WithValue(context.Background(), peerKey{}, &peer{t: tn, role: relayv1.Role_ROLE_OWNER, subject: &identity.Subject{ID: l.owner, PublicKey: pub},
		deviceCert: l.sign(&identityv1.OwnerDeviceCert{OwnerId: l.owner, DevicePublicKey: identity.MarshalPublicKey(pub), Label: device, IssuedAt: timestamppb.Now()}, cmp.Or(l.roots[device], l.root))})
}

// publish makes the owner's root keys root and more.
func (l *holdLab) publish(version uint64, more ...*identity.SoftwareKey) {
	l.t.Helper()
	tn, _ := l.nodes[0].loadTenant(l.owner)
	keys := []*identityv1.RootKey{{PublicKey: identity.MarshalPublicKey(l.root.Public())}}
	for _, k := range more {
		keys = append(keys, &identityv1.RootKey{PublicKey: identity.MarshalPublicKey(k.Public())})
	}
	chain := proto.Clone(tn.trust.RootChain()).(*identityv1.RootChain)
	chain.Certs = append(chain.Certs, l.sign(&identityv1.RootCert{OwnerId: l.owner, Version: version, IssuedAt: timestamppb.Now(), RootKeys: keys}, l.root))
	if _, err := (&ownerControl{l.nodes[0]}).PublishRootChain(l.as(0, "mac"), &relayv1.PublishRootChainRequest{RootChain: chain}); err != nil {
		l.t.Fatal(err)
	}
	synctest.Wait()
}

// phone registers device for notices; quiet is the owner's choice on it.
func (l *holdLab) phone(node int, device string, quiet bool) {
	l.t.Helper()
	reg := l.sign(&identityv1.PushRegistration{OwnerId: l.owner, DevicePublicKey: identity.MarshalPublicKey(l.key(device).Public()), Token: device,
		Environment: "development", NoticePublicKey: make([]byte, 32), IssuedAt: timestamppb.Now(), OnlyInUse: quiet}, l.key(device))
	if _, err := (&ownerControl{l.nodes[node]}).RegisterPush(l.as(node, device), &relayv1.RegisterPushRequest{Registration: reg}); err != nil {
		l.t.Fatal(err)
	}
	synctest.Wait()
}

func (l *holdLab) report(node int, device string, inUse bool) *relayv1.Activity {
	l.t.Helper()
	res, err := (&ownerControl{l.nodes[node]}).ReportActivity(l.as(node, device), &relayv1.ReportActivityRequest{InUse: inUse})
	if err != nil {
		l.t.Fatal(err)
	}
	synctest.Wait()
	return res.Activity
}

// uses keeps device in use for d, reporting as it should.
func (l *holdLab) uses(device string, d time.Duration) {
	l.t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(min(activityEvery, time.Until(end))) {
		l.report(0, device, true)
	}
	synctest.Wait()
}

func (l *holdLab) notify(node int, req *relayv1.NotifyRequest) {
	l.t.Helper()
	tn, _ := l.nodes[node].loadTenant(l.owner)
	ctx := context.WithValue(context.Background(), peerKey{}, &peer{t: tn, role: relayv1.Role_ROLE_MACHINE, subject: &identity.Subject{ID: "m_1"}})
	if _, err := (&machineControl{l.nodes[node]}).Notify(ctx, req); err != nil {
		l.t.Fatal(err)
	}
	synctest.Wait()
}

// notice sends one about thread to each phone, and returns its seq.
func (l *holdLab) notice(node int, thread, kind, alert string, phones ...string) uint64 {
	l.t.Helper()
	l.seq++
	req := &relayv1.NotifyRequest{}
	for _, p := range phones {
		req.Notices = append(req.Notices, &relayv1.SealedNotice{DeviceKeyId: l.id(p), Sealed: []byte("sealed"), Kind: kind, Alert: alert, Thread: thread, Seq: l.seq})
	}
	l.notify(node, req)
	return l.seq
}

func (l *holdLab) settle(node int, thread string, seq uint64) {
	l.t.Helper()
	l.notify(node, &relayv1.NotifyRequest{Settled: []*relayv1.SettledThread{{Thread: thread, Seq: seq}}})
}

// rang checks what went out since the last look.
func (l *holdLab) rang(when string, want ...string) {
	l.t.Helper()
	synctest.Wait()
	l.push.mu.Lock()
	defer l.push.mu.Unlock()
	names := map[string]string{}
	for _, t := range []string{"a", "b", "c", "d"} {
		names[threadID(t)] = t
	}
	var got []string
	for _, s := range l.push.sent {
		for id, name := range names {
			s = strings.ReplaceAll(s, id, name)
		}
		got = append(got, s)
	}
	l.push.sent = nil
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		l.t.Fatalf("%s: rang %v, want %v", when, got, want)
	}
}

func (l *holdLab) held() int {
	l.nodes[0].heldMem.mu.Lock()
	defer l.nodes[0].heldMem.mu.Unlock()
	return len(l.nodes[0].heldMem.m)
}

// Whoever is in use, whatever the notice and the phone's setting: the phone
// rings, or the notice waits while another device that shows notifications
// is in use, and then not past its time. It is never neither.
func TestHeldNoticeRules(t *testing.T) {
	now := time.Now()
	for _, alert := range []string{"question", "session_request", "her_request", "turn_done", "failure", "her_reply", "session_started", ""} {
		ring, waits := heldRing(alert, now)
		if want := alert != "" && alert != "session_started"; waits != want {
			t.Fatalf("%q may wait: %v", alert, waits)
		}
		if !waits {
			continue
		}
		asks := strings.Contains(alert, "question") || strings.Contains(alert, "request")
		if ring.IsZero() == asks {
			t.Fatalf("%q rings at %v", alert, ring)
		}
		for _, only := range []bool{true, false} {
			for _, mac := range []time.Duration{0, 100 * time.Second} {
				for _, pc := range []time.Duration{0, 20 * time.Second} {
					for _, self := range []time.Duration{0, time.Minute} {
						for _, age := range []time.Duration{0, time.Minute, heldAsk, heldFor} {
							n := HeldNotice{DeviceKeyID: "phone", Alert: alert, RingAt: ring, DropAt: now.Add(heldFor)}
							at := now.Add(age)
							step, until := n.next(only, map[string]time.Duration{"mac": mac, "pc": pc, "phone": self}, at)
							name := fmt.Sprintf("%s only=%v mac=%v pc=%v phone=%v age=%v", alert, only, mac, pc, self, age)
							want := heldSend
							switch {
							case age >= heldFor:
								want = heldDrop
							case !only, self > 0 && asks, asks && age >= heldAsk:
							case self > 0:
								want = heldDrop
							case mac > 0 || pc > 0:
								want = heldWait
							}
							if step != want {
								t.Fatalf("%s: %v, want %v", name, step, want)
							}
							if step != heldWait {
								continue
							}
							if !until.After(at) || until.After(at.Add(max(mac, pc))) || asks && until.After(ring) {
								t.Fatalf("%s: waits until %v", name, until.Sub(now))
							}
						}
					}
				}
			}
		}
	}
}

func TestHeldNotices(t *testing.T) {
	run := func(name string, f func(l *holdLab)) {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newHoldLab(t)
				f(l)
				l.nodes[0].Close()
			})
		})
	}
	run("nobody is in use", func(l *holdLab) {
		l.phone(0, "phone", true)
		l.notice(0, "a", "turn_done", "turn_done", "phone")
		l.rang("at once", "phone/a")
	})
	run("seen on the Mac", func(l *holdLab) {
		l.phone(0, "phone", true)
		l.report(0, "mac", true)
		seq := l.notice(0, "a", "turn_done", "turn_done", "phone")
		l.uses("mac", time.Minute)
		l.settle(0, "a", seq)
		l.report(0, "mac", false)
		time.Sleep(2 * time.Hour)
		l.rang("seen before leaving")
		if l.held() != 0 {
			l.t.Fatal("still kept")
		}
	})
	run("the Mac is locked", func(l *holdLab) {
		l.phone(0, "phone", true)
		l.report(0, "mac", true)
		l.notice(0, "a", "turn_done", "turn_done", "phone")
		l.notice(0, "b", "failure", "failure", "phone")
		l.notice(0, "b", "turn_done", "turn_done", "phone")
		l.uses("mac", 20*time.Minute)
		l.rang("while the Mac is in use")
		l.report(0, "mac", false)
		l.rang("on leaving: one a session, one sound", "phone/a", "phone/b(quiet)")
	})
	run("the Mac goes silent", func(l *holdLab) {
		l.phone(0, "phone", true)
		l.report(0, "mac", true)
		l.notice(0, "a", "turn_done", "turn_done", "phone")
		time.Sleep(activityKept - time.Second)
		l.rang("before the report is too old")
		time.Sleep(heldCheck + 2*time.Second)
		l.rang("after", "phone/a")
	})
	run("a question nobody answers", func(l *holdLab) {
		l.phone(0, "phone", true)
		l.report(0, "mac", true)
		l.notice(0, "a", "question", "question", "phone")
		l.uses("mac", 2*time.Minute)
		l.notice(0, "a", "session_request", "session_request", "phone") // does not start the time anew
		l.uses("mac", 50*time.Second)
		l.rang("before three minutes")
		l.uses("mac", 20*time.Second)
		l.rang("after", "phone/a")
	})
	run("a result nobody looks at", func(l *holdLab) {
		l.phone(0, "phone", true)
		l.report(0, "mac", true)
		l.notice(0, "a", "her", "her_reply", "phone")
		l.uses("mac", heldFor+time.Minute)
		l.report(0, "mac", false)
		l.rang("an hour later")
	})
	run("the phone is picked up", func(l *holdLab) {
		l.phone(0, "phone", true)
		l.report(0, "mac", true)
		l.notice(0, "a", "turn_done", "turn_done", "phone")
		l.notice(0, "b", "question", "question", "phone")
		if a := l.report(0, "phone", true); !a.InUseElsewhere || len(a.Consents) != 1 || a.EverySeconds != 30 || a.IdleSeconds != 120 {
			l.t.Fatalf("the phone is told %v", a)
		}
		l.rang("what asks, and no result", "phone/b")
		l.notice(0, "c", "turn_done", "turn_done", "phone")
		l.rang("in use itself: at once", "phone/c")
		if l.held() != 0 {
			l.t.Fatal("still kept")
		}
	})
	run("only the phone that wants it waits", func(l *holdLab) {
		l.phone(0, "phone", true)
		l.phone(0, "pad", false)
		l.report(0, "mac", true)
		l.notice(0, "a", "turn_done", "turn_done", "phone", "pad")
		l.rang("the other rings as before", "pad/a")
		l.phone(0, "phone", false)
		l.rang("turned off", "phone/a")
		if a := l.report(0, "mac", true); len(a.Consents) != 0 || a.InUseElsewhere {
			l.t.Fatalf("nobody agreed, yet %v", a)
		}
		if in, _ := l.nodes[0].activities().InUse(l.owner); len(in) != 0 {
			l.t.Fatal("kept who is in use without consent")
		}
	})
	run("what never waits", func(l *holdLab) {
		l.phone(0, "phone", true)
		l.report(0, "mac", true)
		l.notice(0, "a", "session_started", "session_started", "phone")
		l.notice(0, "b", "machine_updated", "", "phone")
		l.notice(0, "c", "turn_done", "", "phone") // an older machine's
		tn, _ := l.nodes[0].loadTenant(l.owner)
		l.nodes[0].notifyPairing(l.owner, "d", &identityv1.PairingRequest{SubjectPublicKey: identity.MarshalPublicKey(l.root.Public())})
		synctest.Wait()
		if l.held() != 0 || len(l.push.sent) < 3 || tn == nil {
			l.t.Fatalf("held %d, sent %v", l.held(), l.push.sent)
		}
	})
	run("the push service is away", func(l *holdLab) {
		l.phone(0, "phone", true)
		l.report(0, "mac", true)
		l.notice(0, "a", "turn_done", "turn_done", "phone")
		l.push.fails(errors.New("no network"))
		l.report(0, "mac", false)
		if l.held() != 1 {
			l.t.Fatal("given up")
		}
		l.push.fails(nil)
		time.Sleep(heldLease + heldCheck + time.Second)
		l.rang("once it is back", "phone/a")
		l.report(0, "mac", true)
		l.notice(0, "b", "turn_done", "turn_done", "phone")
		l.push.fails(PushRefused{Status: "410 Gone"})
		l.report(0, "mac", false)
		if l.held() != 0 {
			l.t.Fatal("kept what is refused for good")
		}
	})
	run("more than may wait", func(l *holdLab) {
		l.phone(0, "phone", true)
		l.report(0, "mac", true)
		l.nodes[0].noticeLimit = l.nodes[0].newLimiter("notices", 1000, time.Minute)
		for i := range heldMax + 3 {
			l.notice(0, fmt.Sprint("t", i), "turn_done", "turn_done", "phone")
		}
		if l.held() != heldMax || len(l.push.sent) != 3 {
			l.t.Fatalf("%d wait, %d went out", l.held(), len(l.push.sent))
		}
	})
	run("who may report", func(l *holdLab) {
		l.phone(0, "phone", true)
		ctx := l.as(0, "mac")
		peerFrom(ctx).deviceCert = nil
		if _, err := (&ownerControl{l.nodes[0]}).ReportActivity(ctx, &relayv1.ReportActivityRequest{InUse: true}); connect.CodeOf(err) != connect.CodePermissionDenied {
			l.t.Fatalf("without a device's certificate: %v", err)
		}
		for range activityPerMinute {
			l.report(0, "mac", true)
		}
		if _, err := (&ownerControl{l.nodes[0]}).ReportActivity(l.as(0, "mac"), &relayv1.ReportActivityRequest{InUse: true}); connect.CodeOf(err) != connect.CodeResourceExhausted {
			l.t.Fatalf("too many: %v", err)
		}
	})
	run("the node that took it dies", func(l *holdLab) {
		l.phone(0, "phone", true)
		l.report(0, "mac", true)
		l.notice(0, "a", "turn_done", "turn_done", "phone")
		if ns, _ := l.nodes[0].heldMem.TakeHeld(l.owner, time.Now(), heldLease, 10); len(ns) != 1 {
			l.t.Fatalf("took %d", len(ns))
		}
		l.report(0, "mac", false)
		l.rang("while it is another's")
		time.Sleep(heldLease + heldCheck)
		l.rang("once that one's time is over", "phone/a")
	})
	run("the phone is removed", func(l *holdLab) {
		own, _ := identity.GenerateKey()
		l.roots = map[string]*identity.SoftwareKey{"phone": own}
		l.publish(2, own)
		l.phone(0, "phone", true)
		l.report(0, "mac", true)
		l.notice(0, "a", "question", "question", "phone")
		if l.held() != 1 {
			l.t.Fatal("not held")
		}
		l.publish(3)
		if in, _ := l.nodes[0].activities().InUse(l.owner); len(in) != 0 || l.held() != 0 {
			l.t.Fatalf("kept %v and %d notices", in, l.held())
		}
		time.Sleep(heldFor)
		l.rang("removed")
	})
	run("the owner is forgotten", func(l *holdLab) {
		l.phone(0, "phone", true)
		l.report(0, "mac", true)
		l.notice(0, "a", "turn_done", "turn_done", "phone")
		l.nodes[0].forget(l.owner)
		if in, _ := l.nodes[0].activities().InUse(l.owner); len(in) != 0 || l.held() != 0 {
			l.t.Fatalf("kept %v and %d notices", in, l.held())
		}
	})
}

// leavingActivity says once that the Mac is in use, and from then on that
// nobody is: it was left while its notice was being kept.
type leavingActivity struct {
	*testClusterMember
	asked bool
}

func (a *leavingActivity) SetInUse(string, string, time.Duration) (bool, error) { return false, nil }
func (a *leavingActivity) ForgetInUse(string) error                             { return nil }
func (a *leavingActivity) InUse(string) (map[string]time.Duration, error) {
	if a.asked {
		return nil, nil
	}
	a.asked = true
	return map[string]time.Duration{"mac": time.Minute}, nil
}

func TestLeftWhileANoticeIsKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		act := &leavingActivity{testClusterMember: &testClusterMember{bus: &testClusterBus{nodes: map[string]ClusterNode{}, subs: map[string]map[string]bool{}}, id: "n1"}}
		l := newHoldLab(t, Config{Backend: newMemClusterBackend(), Cluster: act})
		l.phone(0, "phone", true)
		act.asked = false
		l.notice(0, "a", "turn_done", "turn_done", "phone")
		l.rang("at once", "phone/a")
		l.nodes[0].Close()
	})
}

// The report says one thing, as the owner was told when they agreed
// (docs/notifications-presence.md §1.1), and the relay's log says nothing of it.
func TestActivityReportSaysOneThing(t *testing.T) {
	fields := (&relayv1.ReportActivityRequest{}).ProtoReflect().Descriptor().Fields()
	if fields.Len() != 1 || fields.Get(0).Name() != "in_use" {
		t.Fatalf("a device reports %v: the owner agreed to in_use alone", fields)
	}
	synctest.Test(t, func(t *testing.T) {
		l := newHoldLab(t)
		l.phone(0, "phone", true)
		l.logs.Reset()
		l.report(0, "mac", true)
		l.notice(0, "a", "turn_done", "turn_done", "phone")
		l.report(0, "mac", false)
		l.report(0, "phone", true)
		if l.logs.Len() != 0 {
			t.Fatalf("logged:\n%s", l.logs)
		}
		l.nodes[0].Close()
	})
}

// sharedStores are what a hosted center's nodes share.
type sharedBackend struct {
	*memClusterBackend
	*memoryPush
	*memoryHeld
}

type sharedMember struct {
	*testClusterMember
	*memoryActivity
}

// On two nodes: a device reports to one and the machine is on the other; a
// notice goes out once though both look; and one that was dealt with is
// cleared by the node that sent it, whichever hears of it.
func TestHeldNoticesOnTwoNodes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := sharedBackend{newMemClusterBackend(), &memoryPush{}, &memoryHeld{}}
		bus := &testClusterBus{nodes: map[string]ClusterNode{}, subs: map[string]map[string]bool{}}
		act := &memoryActivity{}
		l := newHoldLab(t,
			Config{Backend: st, Cluster: sharedMember{&testClusterMember{bus: bus, id: "n1"}, act}},
			Config{Backend: st, Cluster: sharedMember{&testClusterMember{bus: bus, id: "n2"}, act}})
		l.phone(0, "phone", true)
		l.report(0, "mac", true)
		l.notice(1, "a", "turn_done", "turn_done", "phone")
		l.notice(1, "b", "turn_done", "turn_done", "phone")
		l.rang("the Mac is in use on the other node")
		l.settle(0, "b", l.seq)
		for _, n := range l.nodes {
			go n.checkHeld(l.owner)
		}
		l.report(0, "mac", false)
		for _, n := range l.nodes {
			go n.checkHeld(l.owner)
		}
		l.rang("on leaving, once", "phone/a")

		seq := l.notice(1, "c", "turn_done", "turn_done", "phone")
		l.rang("sent by the second node", "phone/c")
		l.settle(0, "c", seq)
		time.Sleep(retractEvery + time.Second)
		synctest.Wait()
		l.push.mu.Lock()
		defer l.push.mu.Unlock()
		if !slices.ContainsFunc(l.push.cleared, func(p string) bool { return strings.Contains(p, threadID("c")) }) {
			t.Errorf("dealt with on the first node: cleared %v", l.push.cleared)
		}
		for _, n := range l.nodes {
			n.Close()
		}
	})
}

// A registration whose token is dead is forgotten, whichever push finds it
// out, and with it the owner's choice on that device; no other refusal
// costs a device its notifications, nor a token it no longer has.
func TestDeadPushToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newHoldLab(t)
		s := l.nodes[0]
		registered := func(when string, want bool) {
			t.Helper()
			synctest.Wait()
			all, err := s.pushStore().PushTargets(l.owner)
			if got := all[l.id("phone")] != nil; err != nil || got != want {
				t.Fatalf("%s: registered %v (%v), want %v", when, got, err, want)
			}
		}
		for _, err := range []error{errors.New("no network"), PushRefused{Status: "413 Payload Too Large", Reason: `{"reason":"PayloadTooLarge"}`},
			PushRefused{Status: "400 Bad Request", Reason: `{"reason":"DeviceTokenNotForTopic"}`}} {
			l.phone(0, "phone", false)
			l.push.fails(err)
			l.notice(0, "a", "turn_done", "", "phone")
			registered(err.Error(), true)
		}
		for _, err := range []error{PushRefused{Status: "410 Gone", Reason: `{"reason":"Unregistered"}`}, PushRefused{Status: "400 Bad Request", Reason: `{"reason":"BadDeviceToken"}`}} {
			l.phone(0, "phone", false)
			l.push.fails(err)
			l.notice(0, "a", "turn_done", "", "phone")
			registered(err.Error(), false)
		}

		// Held until the Mac is left; nobody reports for a phone that is gone.
		l.push.fails(nil)
		l.phone(0, "phone", true)
		l.report(0, "mac", true)
		l.notice(0, "b", "turn_done", "turn_done", "phone")
		l.push.fails(PushRefused{Status: "410 Gone"})
		l.report(0, "mac", false)
		registered("held", false)
		if n := len(l.report(0, "mac", true).Consents); n != 0 || l.held() != 0 {
			t.Fatalf("%d consents and %d held notices are left", n, l.held())
		}

		// It registered anew while the push for its old token was on its way.
		l.phone(0, "phone", false)
		s.pushFailed(l.owner, l.id("phone"), &identityv1.PushRegistration{Token: "old", Environment: "development"}, PushRefused{Status: "410 Gone"})
		registered("another token", true)
		s.Close()
	})
}
