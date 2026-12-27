package relay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// Notifications for the owner's trusted devices while their app is not
// running (an iPhone). A device registers where to reach it (an APNs
// token) and a notice key, signed with its device key; the relay hands the
// registrations to the owner's machines, which seal each notice to the
// device's notice key; the relay forwards the ciphertext to the push
// service. It learns the token and when something happened, not what.

// Push is one notification for the push service.
type Push struct {
	Token string
	// "production" or "development".
	Environment string
	// The APNs JSON payload.
	Payload []byte
	// Urgent notices are sent at once; others (a new session) may wait for
	// a moment that saves the device's power.
	Urgent bool
	// Groups one session's notifications: a newer one takes the place of
	// the one the device shows.
	Thread string
	// Background: nothing to show. It has the app clear what it shows.
	Background bool
}

// Pusher delivers notifications (APNs, or a spool directory in tests).
type Pusher interface {
	Push(ctx context.Context, p Push) error
}

// PushRefused is the push service's answer to a notification it will not
// take however often it is sent.
type PushRefused struct{ Status, Reason string }

func (e PushRefused) Error() string { return "apns: " + e.Status + " " + e.Reason }

// deadToken: no app answers to the token any more (it was deleted, or the
// token was never one of this environment's). Other refusals may be about
// the notification or this relay.
func (e PushRefused) deadToken() bool {
	return strings.HasPrefix(e.Status, "410") || strings.Contains(e.Reason, "BadDeviceToken")
}

// PushStore keeps push registrations across restarts. A Backend may
// implement it (the SQLite store does); otherwise they live in memory until
// each device registers again (it does whenever its app starts).
type PushStore interface {
	PushTargets(ownerID string) (map[string]*relayv1.PushTarget, error)
	PutPushTarget(ownerID, deviceKeyID string, t *relayv1.PushTarget) error
	DeletePushTarget(ownerID, deviceKeyID string) error
}

// memoryPush is the PushStore of a Backend without one.
type memoryPush struct {
	mu sync.Mutex
	m  map[string]map[string]*relayv1.PushTarget
}

func (m *memoryPush) PushTargets(ownerID string) (map[string]*relayv1.PushTarget, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]*relayv1.PushTarget{}
	for k, v := range m.m[ownerID] {
		out[k] = v
	}
	return out, nil
}

func (m *memoryPush) PutPushTarget(ownerID, key string, t *relayv1.PushTarget) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.m == nil {
		m.m = map[string]map[string]*relayv1.PushTarget{}
	}
	if m.m[ownerID] == nil {
		m.m[ownerID] = map[string]*relayv1.PushTarget{}
	}
	m.m[ownerID][key] = t
	return nil
}

func (m *memoryPush) DeletePushTarget(ownerID, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.m[ownerID], key)
	return nil
}

func (s *Server) pushStore() PushStore {
	if ps, ok := s.store.(PushStore); ok {
		return ps
	}
	return &s.pushMem
}

// verifyPushTarget checks a target against the owner's current trust: its
// device cert verifies, and the registration is signed by that device's
// key, for this owner. It returns the registration and its device key id.
func verifyPushTarget(t *tenant, pt *relayv1.PushTarget) (*identityv1.PushRegistration, string, error) {
	dc, _, err := t.trust.VerifyDeviceCert(pt.DeviceCert)
	if err != nil {
		return nil, "", err
	}
	reg := &identityv1.PushRegistration{}
	pub, err := identity.SelfSigned(pt.Registration, reg, func(r *identityv1.PushRegistration) []byte { return r.DevicePublicKey })
	if err != nil {
		return nil, "", err
	}
	if !bytes.Equal(reg.DevicePublicKey, dc.DevicePublicKey) || reg.OwnerId != t.ownerID {
		return nil, "", errf(connect.CodeInvalidArgument, "push registration is not for this device")
	}
	return reg, identity.KeyID(pub), nil
}

// pushTargets lists the owner's registrations that still verify (a removed
// device's no longer do, and are forgotten).
func (s *Server) pushTargets(t *tenant) map[string]*relayv1.PushTarget {
	all, err := s.pushStore().PushTargets(t.ownerID)
	if err != nil {
		return nil
	}
	for key, pt := range all {
		if _, _, err := verifyPushTarget(t, pt); err != nil {
			s.pushStore().DeletePushTarget(t.ownerID, key)
			delete(all, key)
		}
	}
	return all
}

func (s *Server) broadcastPushTargets(t *tenant) {
	list := &relayv1.PushTargets{}
	for _, pt := range s.pushTargets(t) {
		list.Targets = append(list.Targets, pt)
	}
	s.broadcastMachineUpdate(t, &relayv1.MachineUpdate{Update: &relayv1.MachineUpdate_PushTargets{PushTargets: list}})
}

func (o *ownerControl) RegisterPush(ctx context.Context, req *relayv1.RegisterPushRequest) (*relayv1.RegisterPushResponse, error) {
	p := peerFrom(ctx)
	t := p.t
	if p.deviceCert == nil {
		return nil, errf(connect.CodePermissionDenied, "only a trusted device registers for notifications")
	}
	pt := &relayv1.PushTarget{Registration: req.Registration, DeviceCert: p.deviceCert}
	reg, key, err := verifyPushTarget(t, pt)
	if err != nil {
		return nil, errf(connect.CodeInvalidArgument, err.Error())
	}
	if key != identity.KeyID(p.subject.PublicKey) {
		return nil, errf(connect.CodePermissionDenied, "a device registers only itself")
	}
	switch {
	case reg.Token == "":
		err = o.s.pushStore().DeletePushTarget(t.ownerID, key)
	case !validPushToken(reg.Environment, reg.Token) || len(reg.NoticePublicKey) != 32 || len(reg.Kinds) > 8:
		return nil, errf(connect.CodeInvalidArgument, "bad push registration")
	default:
		err = o.s.pushStore().PutPushTarget(t.ownerID, key, pt)
	}
	if err != nil {
		return nil, err
	}
	o.s.pushTargetsChanged(t)
	return &relayv1.RegisterPushResponse{}, nil
}

// Notices a machine may send per minute: a runaway session must not flood the owner's phone.
const noticesPerMinute = 60

func (n *machineControl) Notify(ctx context.Context, req *relayv1.NotifyRequest) (*relayv1.NotifyResponse, error) {
	s := n.s
	p := peerFrom(ctx)
	if s.cfg.Pusher == nil || len(req.Notices)+len(req.Settled) == 0 {
		return &relayv1.NotifyResponse{}, nil
	}
	if len(req.Notices) > 16 || len(req.Settled) > 16 {
		return nil, errf(connect.CodeInvalidArgument, "too many notices at once")
	}
	if !s.noticeLimit.Allow("m:" + p.subject.ID) {
		return nil, errf(connect.CodeResourceExhausted, "too many notices")
	}
	for _, st := range req.Settled {
		if len(st.Thread) <= 64 {
			s.settleNotices(p.t.ownerID, st.Thread, st.Seq)
		}
	}
	targets := s.pushTargets(p.t)
	for _, sn := range req.Notices {
		pt := targets[sn.DeviceKeyId]
		if pt == nil || len(sn.Sealed) == 0 || len(sn.Sealed) > 3000 || len(sn.Thread) > 64 || len(sn.Kind) > 64 {
			continue
		}
		reg := &identityv1.PushRegistration{}
		identity.Unverified(pt.Registration, reg) // verified by pushTargets
		if !s.hold(p.t.ownerID, reg, sn) {
			s.deliver(p.t.ownerID, sn.DeviceKeyId, reg, sn.Sealed, sn.Kind, sn.Thread, sn.Seq)
		}
	}
	return &relayv1.NotifyResponse{}, nil
}

// notifyPairing tells the owner's devices of a new request to connect: the
// relay knows its contents anyway (it is public), and seals it like a
// machine's notice so the phone reads both alike.
func (s *Server) notifyPairing(ownerID, code string, pr *identityv1.PairingRequest) {
	if s.cfg.Pusher == nil || ownerID == "" {
		return
	}
	t, err := s.loadTenant(ownerID)
	if err != nil || t == nil {
		return
	}
	notice := &sessionv1.Notice{Kind: "pairing", At: timestamppb.Now(), PairingKind: pr.Kind, PairingLabel: pr.Label,
		VerificationCode: identity.VerificationCode(pr.Kind, pr.SubjectPublicKey, ownerID), PairingCode: code}
	s.pushNotice(t, notice, pairingThread(code))
}

// The threads of the relay's own notices: one a request to connect, one a share.
func pairingThread(code string) string             { return "pairing:" + code }
func shareThread(offerID, sessionID string) string { return "share:" + offerID + sessionID }

// notifyShare tells ownerID's trusted devices about a share
// (docs/collaboration.md): someone accepted their invite and waits for them
// to confirm, someone invited them by email, or a sharer confirmed. Like a
// request to connect, it comes whatever kinds the device asked for.
func (s *Server) notifyShare(ownerID string, notice *sessionv1.Notice) {
	if s.cfg.Pusher == nil || ownerID == "" {
		return
	}
	t, err := s.loadTenant(ownerID)
	if err != nil || t == nil {
		return
	}
	notice.At = timestamppb.Now()
	s.pushNotice(t, notice, shareThread(notice.OfferId, notice.SessionId))
}

// pushNotice seals notice to each of t's push targets and delivers it.
func (s *Server) pushNotice(t *tenant, notice *sessionv1.Notice, thread string) {
	seq := uint64(time.Now().UnixMicro())
	for key, pt := range s.pushTargets(t) {
		reg := &identityv1.PushRegistration{}
		identity.Unverified(pt.Registration, reg) // verified by pushTargets
		sealed, err := identity.SealNotice(reg.NoticePublicKey, notice)
		if err != nil {
			continue
		}
		s.deliver(t.ownerID, key, reg, sealed, notice.Kind, thread, seq)
	}
}

// deliver hands one sealed notice to the push service.
func (s *Server) deliver(ownerID, device string, reg *identityv1.PushRegistration, sealed []byte, kind, thread string, seq uint64) {
	thread = threadID(thread)
	if !s.notices.send(ownerID, device, thread, seq, time.Now()) {
		return
	}
	p := noticePush(reg, sealed, kind, thread, seq, false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.cfg.Pusher.Push(ctx, p); err != nil {
			s.pushFailed(ownerID, device, reg, err)
		}
	}()
}

// pushFailed notes why a push to reg's device did not go out, and forgets
// the registration once its token is dead: the app registers again whenever
// it is opened.
func (s *Server) pushFailed(ownerID, device string, reg *identityv1.PushRegistration, err error) {
	s.log.Warn("push failed", "owner", ownerID, "err", err)
	var refused PushRefused
	if !errors.As(err, &refused) || !refused.deadToken() {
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
	now := &identityv1.PushRegistration{}
	identity.Unverified(pt.Registration, now) // verified by pushTargets
	if now.Token != reg.Token || now.Environment != reg.Environment {
		return // it registered anew meanwhile
	}
	if err := s.pushStore().DeletePushTarget(ownerID, device); err != nil {
		s.log.Warn("forgetting a dead push token", "owner", ownerID, "err", err)
		return
	}
	s.pushTargetsChanged(t)
}

// pushTargetsChanged has the owner's machines and devices, and the other
// nodes, hear of it.
func (s *Server) pushTargetsChanged(t *tenant) {
	s.broadcastPushTargets(t)
	s.publish(t.ownerID, Event{Kind: EventPush})
	s.consentChanged(t)
}

// noticePush is a sealed notice for the push service; thread is its
// threadID. What the person sees before their phone opens it says nothing
// ("Hermesh: something needs you"); the app's notification extension
// replaces it with the content. quiet: it comes along with another one, and
// makes no sound of its own.
func noticePush(reg *identityv1.PushRegistration, sealed []byte, kind, thread string, seq uint64, quiet bool) Push {
	// A question, a request to connect, or someone waiting for the owner to
	// confirm a share or let them see a page also breaks through Focus as time-sensitive; Her says
	// too much for that.
	timeSensitive := kind == "question" || kind == "session_request" || kind == "pairing" || kind == "share_request" || kind == "publish_request"
	aps := map[string]any{
		"alert":              map[string]string{"title-loc-key": "notice.title", "loc-key": "notice.body"},
		"mutable-content":    1,
		"sound":              "default",
		"thread-id":          thread,
		"interruption-level": "active",
	}
	if timeSensitive {
		aps["interruption-level"] = "time-sensitive"
	}
	// A new session is for the list, not worth a sound.
	started := kind == "session_started"
	if started {
		aps["interruption-level"] = "passive"
	}
	if started || quiet {
		delete(aps, "sound")
	}
	payload, _ := json.Marshal(map[string]any{
		"aps": aps,
		// t and s are what a later push names to take this one back (retract.go).
		"hermesh": map[string]any{"n": base64.StdEncoding.EncodeToString(sealed), "k": kind, "t": thread, "s": seq},
	})
	return Push{Token: reg.Token, Environment: reg.Environment, Payload: payload, Urgent: !started, Thread: thread}
}

// threadID is an opaque, stable name for a thread (the push service sees it).
func threadID(thread string) string {
	if thread == "" {
		return ""
	}
	h := sha256.Sum256([]byte("hermesh-thread\x00" + thread))
	return hex.EncodeToString(h[:8])
}
