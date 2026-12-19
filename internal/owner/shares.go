package owner

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/mod/semver"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	optionsv1 "github.com/hermeshai/hermesh/gen/go/hermesh/options/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/internal/peer"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// Sharing a session with another person (docs/collaboration.md §4.6).
//
// The sharer: an invite is an id and a key this device keeps, given to one
// person as a link. That person's request reaches every device of the
// sharer through the relay; only this one can tell, by the key, that it
// comes from whoever holds the link, so only this one signs the share.
//
// The other person: a share made with this owner comes from the relay with
// the sharer's root chain and machine cert. None of it is believed for the
// relay's saying so: the sharer is the owner that one of this owner's own
// devices asked (its signed request comes back with the share), the chain
// must check out against that owner id, and the share and the machine
// against the chain. The machine is then followed like one of this
// owner's, but apart from them: it is no environment of this owner, and
// nothing is ever sent to it but reads.

const (
	kShareInvites = "share_invites" // the invites this device made: []shareInvite, in JSON
	kSharePending = "share_pending" // the invites this device accepted, unanswered: []sharePending, in JSON
	kShareChains  = "share_chains"  // each sharer's root chain as last verified: {owner id: RootChain}, in JSON
	kShareHeld    = "share_held"    // the sessions shared with this owner as last listed: {machine id: [session id]}, in JSON
)

// shareInvite is a share link this device made, until it is used or expires.
type shareInvite struct {
	OfferID   string    `json:"offer"`
	Key       []byte    `json:"key"`
	MachineID string    `json:"machine"`
	SessionID string    `json:"session"`
	Expires   time.Time `json:"expires"`
	// The address the center emailed the link to; "" for a link given by hand.
	Email string `json:"email,omitempty"`
	// The role the share it is approved with gives; unset: observer.
	Role identityv1.ShareRole `json:"role,omitempty"`
}

// inviteRole is the role an invite asks for: one this version shares with.
func inviteRole(r identityv1.ShareRole) (identityv1.ShareRole, error) {
	switch r {
	case identityv1.ShareRole_SHARE_ROLE_UNSPECIFIED:
		return identityv1.ShareRole_SHARE_ROLE_OBSERVER, nil
	case identityv1.ShareRole_SHARE_ROLE_OBSERVER, identityv1.ShareRole_SHARE_ROLE_COLLABORATOR, identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT:
		return r, nil
	}
	return 0, connect.NewError(connect.CodeInvalidArgument, errors.New("not a role to share with"))
}

// sharePending is a share link this device accepted, until its maker answers.
type sharePending struct {
	OfferID  string `json:"offer"`
	SharerID string `json:"sharer"`
	// The sharer as the center knew them when this device asked.
	Name    string    `json:"name"`
	Avatar  string    `json:"avatar,omitempty"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	// Seen: the relay listed it as waiting, so once it does not, it was
	// answered (a list made before the request does not count).
	Seen bool `json:"seen,omitempty"`
}

// ShareLink is a share invite as given to the other person. It names
// nobody: who made it is what the center says of its owner id
// (PreviewShareInvite), not what the link says.
type ShareLink struct {
	RelayURL, OwnerID, OfferID string
	Key                        []byte
	// The hosted center's console, which serves /s to someone without the app.
	Console string
}

// String is https://<console>/s#relay=…&owner=…&offer=…&key=… (the
// fragment never reaches the center's server), or hermesh://share?… where
// there is no console.
func (l ShareLink) String() string {
	q := url.Values{}
	q.Set("relay", l.RelayURL)
	q.Set("owner", l.OwnerID)
	q.Set("offer", l.OfferID)
	q.Set("key", base64.RawURLEncoding.EncodeToString(l.Key))
	if u, err := url.Parse(l.Console); err == nil && u.Scheme == "https" && u.Host != "" {
		return "https://" + u.Host + "/s#" + q.Encode()
	}
	return "hermesh://share?" + q.Encode()
}

// ParseShareLink reads a link String made.
func ParseShareLink(s string) (ShareLink, error) {
	bad := errors.New("not a share link")
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil {
		return ShareLink{}, bad
	}
	var q url.Values
	var console string
	switch {
	case u.Scheme == "hermesh" && u.Host == "share":
		q = u.Query()
	case u.Scheme == "https" && u.Host != "" && u.Path == "/s":
		q, _ = url.ParseQuery(u.EscapedFragment()) // a malformed one fails on its key below
		console = "https://" + u.Host
	default:
		return ShareLink{}, bad
	}
	key, err := base64.RawURLEncoding.DecodeString(q.Get("key"))
	if err != nil || len(key) < 16 || q.Get("relay") == "" || q.Get("owner") == "" || q.Get("offer") == "" {
		return ShareLink{}, bad
	}
	return ShareLink{RelayURL: q.Get("relay"), OwnerID: q.Get("owner"), OfferID: q.Get("offer"), Key: key, Console: console}, nil
}

// sharing is what this device holds of shares, of both kinds.
type sharing struct {
	o *Owner

	mu sync.Mutex
	// mine is what this owner shares and is asked for, as the relay lists it.
	mine *relayv1.ListSharesResponse
	// with is what others share with this owner, verified, by machine.
	with map[string]*sharedMachine
	// held is the sessions shared with this owner as the relay last listed
	// them, by machine, kept across starts: until the relay answers again,
	// what this device kept of them is still theirs and not this owner's.
	held map[string][]string
	// trusts is each sharer's root chain, by owner id: the longest verified.
	trusts map[string]*identity.Trust
	// presence is who has the shared sessions of a machine open, as the
	// machine last said: of this owner's machines and of those shared with it.
	presence map[string]*machinev1.SessionPresenceList
	// declining: the requests this device is refusing by itself (a proof
	// that does not match the invite), so each is refused once.
	declining map[string]bool
	// forMe is the email invites to this account's address, as the relay
	// lists them.
	forMe []*relayv1.EmailInviteForMe
	// everShared remembers machines seen as shared with this owner so a
	// response arriving after revocation is never mistaken for an own machine.
	everShared map[string]bool
}

// sharedMachine is a machine of another owner with sessions shared with this one.
type sharedMachine struct {
	sharerID string
	sharer   *relayv1.Person
	trust    *identity.Trust
	name     string
	online   bool
	shares   []*sharedShare
	// sessions is what the machine's Watch sent, while it is followed.
	sessions map[string]*sessionv1.Session
	cancel   context.CancelFunc // stops the follow
}

type sharedShare struct {
	share   *identityv1.Share
	signed  *identityv1.Signed
	offerID string
	others  []*relayv1.Person
}

// newSharing reads held from the store here and never later: it is asked
// for under the store's own reads (cachedSessions), which hold the one
// connection the store has.
func newSharing(o *Owner) *sharing {
	s := &sharing{o: o, with: map[string]*sharedMachine{}, held: map[string][]string{}, trusts: map[string]*identity.Trust{}, presence: map[string]*machinev1.SessionPresenceList{}, declining: map[string]bool{}, everShared: map[string]bool{}}
	s.loadJSON(kShareHeld, &s.held)
	for id := range s.held {
		s.everShared[id] = true
	}
	return s
}

// forget drops everything held, on leaving the owner.
func (s *sharing) forget() {
	s.stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mine, s.held, s.forMe = nil, map[string][]string{}, nil
	clear(s.with)
	clear(s.trusts)
	clear(s.presence)
	clear(s.declining)
	clear(s.everShared)
}

func (s *sharing) loadJSON(key string, v any) {
	if b, _ := s.o.st.get(key); len(b) > 0 {
		json.Unmarshal(b, v)
	}
}

func (s *sharing) saveJSON(key string, v any) {
	b, _ := json.Marshal(v)
	if err := s.o.st.set(key, b); err != nil {
		s.o.log.Warn("keeping share state", "key", key, "err", err)
	}
}

// invites is the links this device made that are still good.
func (s *sharing) invites() []shareInvite {
	var all []shareInvite
	s.loadJSON(kShareInvites, &all)
	now := time.Now()
	return slices.DeleteFunc(all, func(i shareInvite) bool { return now.After(i.Expires) })
}

func (s *sharing) invite(offerID string) *shareInvite {
	for _, i := range s.invites() {
		if i.OfferID == offerID {
			return &i
		}
	}
	return nil
}

func (s *sharing) spendInvite(offerID string) {
	s.saveJSON(kShareInvites, slices.DeleteFunc(s.invites(), func(i shareInvite) bool { return i.OfferID == offerID }))
}

// pendings is the links this device accepted that are neither answered
// nor expired.
func (s *sharing) pendings() []sharePending {
	var all []sharePending
	s.loadJSON(kSharePending, &all)
	now := time.Now()
	return slices.DeleteFunc(all, func(p sharePending) bool { return now.After(p.Expires) })
}

// trustFor is the trust in a sharer, begun from the chain this device
// last verified for them.
func (s *sharing) trustFor(sharerID string) *identity.Trust {
	if t := s.trusts[sharerID]; t != nil {
		return t
	}
	t := identity.NewTrust(sharerID)
	var kept map[string][]byte
	s.loadJSON(kShareChains, &kept)
	if b := kept[sharerID]; len(b) > 0 {
		rc := &identityv1.RootChain{}
		if proto.Unmarshal(b, rc) == nil {
			t.AcceptRootChain(rc)
		}
	}
	s.trusts[sharerID] = t
	return t
}

func (s *sharing) keepChains() {
	kept := map[string][]byte{}
	for id, t := range s.trusts {
		if rc := t.RootChain(); rc != nil && len(rc.Certs) > 0 {
			kept[id], _ = proto.Marshal(rc)
		}
	}
	s.saveJSON(kShareChains, kept)
}

// ---------------------------------------------------------------------------
// From the relay.

// setMine keeps what this owner shares and is asked for.
func (s *sharing) setMine(l *relayv1.ListSharesResponse) {
	s.mu.Lock()
	s.mine = l
	s.mu.Unlock()
	s.refuseForged(l)
}

// refuseForged declines the requests for this device's own invites whose
// proof does not match: nobody who holds the link made them.
func (s *sharing) refuseForged(l *relayv1.ListSharesResponse) {
	me := s.o.ownerIDNow()
	for _, r := range l.GetRequests() {
		req, err := identity.VerifyShareRequest(r.Request)
		if err != nil {
			continue
		}
		inv := s.invite(req.OfferId)
		if inv == nil || hmac.Equal(req.Proof, identity.ShareProof(inv.Key, req.OfferId, me, req.RequesterOwnerId)) {
			continue
		}
		s.mu.Lock()
		again := s.declining[req.OfferId]
		s.declining[req.OfferId] = true
		s.mu.Unlock()
		if again {
			continue
		}
		go func(offer string) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if ctl, _, err := s.o.control(ctx); err == nil {
				ctl.DeclineShareRequest(ctx, &relayv1.DeclineShareRequestRequest{OfferId: offer})
			}
		}(req.OfferId)
	}
}

func isRootChainPrefix(prefix, full *identityv1.RootChain) bool {
	pc, fc := prefix.GetCerts(), full.GetCerts()
	if len(pc) == 0 || len(pc) > len(fc) {
		return false
	}
	for i := range pc {
		if !bytes.Equal(pc[i].GetBody(), fc[i].GetBody()) {
			return false
		}
	}
	return true
}

func verifyOwnShareWith(trust *identity.Trust, env *identityv1.Signed, now time.Time) (*identityv1.Share, error) {
	if trust == nil || env == nil {
		return nil, errors.New("share: missing trust or envelope")
	}
	sh, err := trust.VerifyShare(env, now)
	if err != nil {
		return nil, err
	}
	if sh.GetOwnerId() != trust.OwnerID() {
		return nil, errors.New("share: wrong owner")
	}
	if err := identity.ShareSupported(sh); err != nil {
		return nil, err
	}
	return sh, nil
}

func (o *Owner) verifyOwnShare(env *identityv1.Signed, now time.Time) (*identityv1.Share, error) {
	o.mu.Lock()
	trust := o.trust
	o.mu.Unlock()
	return verifyOwnShareWith(trust, env, now)
}

// verifyShared checks one share the relay says was made with this owner,
// and returns it with the trust in its sharer.
func (s *sharing) verifyShared(e *relayv1.SharedWithMe, me string, trust *identity.Trust) (*sharedShare, *identity.Trust, error) {
	// This owner asked that sharer: one of its own devices signed the request.
	req, err := identity.VerifyShareRequest(e.Request)
	if err != nil {
		return nil, nil, err
	}
	if req.RequesterOwnerId != me {
		return nil, nil, errors.New("the request is not this owner's")
	}
	if _, _, err := trust.VerifyDeviceCert(req.RequesterDeviceCert); err != nil && !isRootChainPrefix(req.RequesterChain, trust.RootChain()) {
		return nil, nil, fmt.Errorf("the request is of no device of this owner: %w", err)
	}
	st := s.trustFor(req.SharerOwnerId)
	if _, err := st.AcceptRootChain(e.SharerChain); err != nil {
		return nil, nil, err
	}
	sh, err := st.VerifyShare(e.Share, time.Now())
	if err != nil {
		return nil, nil, err
	}
	if err := identity.ShareSupported(sh); err != nil {
		return nil, nil, err
	}
	if sh.GetPersonOwnerId() != me {
		return nil, nil, errors.New("the share is with someone else")
	}
	if mc, _, err := st.VerifyMachineCert(e.MachineCert); err != nil || mc.MachineId != sh.MachineId {
		return nil, nil, errors.New("the share's machine is not its sharer's")
	}
	if !kernel.OwnsSession(sh.MachineId, sh.GetSessionId()) {
		return nil, nil, errors.New("the share's session does not belong to its machine")
	}
	// A share never stands in for a session of this owner's own (which a
	// sharer may know the id of: this owner shared it with them).
	if s.o.ownSession(sh.GetSessionId(), func(mid string) bool {
		_, ok := s.held[mid]
		return ok || s.everShared[mid]
	}) {
		return nil, nil, errors.New("the share names a session of this owner's")
	}
	return &sharedShare{share: sh, signed: e.Share, offerID: req.OfferId, others: e.Others}, st, nil
}

// setWith keeps what others share with this owner, follows the machines
// it is on (until ctx ends) and forgets what is no longer shared.
func (s *sharing) setWith(ctx context.Context, l *relayv1.ListSharedWithMeResponse) {
	o := s.o
	o.mu.Lock()
	me, trust := o.ownerID, o.trust
	o.mu.Unlock()
	if trust == nil {
		return
	}
	s.mu.Lock()
	next := map[string]*sharedMachine{}
	claimedSession := map[string]string{}
	for _, e := range l.GetShares() {
		ss, st, err := s.verifyShared(e, me, trust)
		if err != nil {
			o.log.Warn("owner: a share the relay lists does not check out", "err", err)
			continue
		}
		sid := ss.share.GetSessionId()
		if prevMachine, ok := claimedSession[sid]; ok && prevMachine != ss.share.MachineId {
			o.log.Warn("owner: skipping conflicting shared session across machines", "session", sid, "machine", ss.share.MachineId, "kept_machine", prevMachine)
			continue
		}
		claimedSession[sid] = ss.share.MachineId
		s.everShared[ss.share.MachineId] = true
		m := next[ss.share.MachineId]
		if m == nil {
			m = &sharedMachine{sharerID: ss.share.OwnerId, sharer: e.Sharer, trust: st, name: e.MachineName, online: e.Online}
			if old := s.with[ss.share.MachineId]; old != nil && old.sharerID == m.sharerID {
				m.sessions, m.cancel = old.sessions, old.cancel
			}
			next[ss.share.MachineId] = m
		}
		m.shares = append(m.shares, ss)
	}
	type ref struct{ machine, session string }
	var gone []ref // sessions no longer shared
	var forget []string
	held := map[string][]string{}
	for id, m := range next {
		for _, x := range m.shares {
			held[id] = append(held[id], x.share.GetSessionId())
		}
	}
	for id, sessions := range s.held {
		for _, sid := range sessions {
			if !slices.Contains(held[id], sid) {
				gone = append(gone, ref{id, sid})
			}
		}
	}
	s.held = held
	for id, old := range s.with {
		m := next[id]
		if m == nil {
			if old.cancel != nil {
				old.cancel()
			}
			delete(s.presence, id)
			forget = append(forget, id)
		}
	}
	for id, m := range next {
		for sid := range m.sessions {
			if !slices.ContainsFunc(m.shares, func(x *sharedShare) bool { return x.share.GetSessionId() == sid }) {
				delete(m.sessions, sid)
			}
		}
		// The machine may have sent a session before its share came, which followOnce leaves out, and
		// sends it again only when it changes: with a new share, what the machine has is asked anew.
		if old := s.with[id]; old != nil && m.cancel != nil && slices.ContainsFunc(m.shares, func(x *sharedShare) bool {
			return !slices.ContainsFunc(old.shares, func(y *sharedShare) bool { return y.share.GetSessionId() == x.share.GetSessionId() })
		}) {
			m.cancel()
			m.cancel = nil
		}
		if m.online && m.cancel == nil {
			fctx, cancel := context.WithCancel(ctx)
			m.cancel = cancel
			go s.follow(fctx, id, m)
		}
		if !m.online && m.cancel != nil {
			m.cancel()
			m.cancel = nil
		}
	}
	s.with = next
	s.forMe = l.GetEmailInvites()
	// An answered invite is no longer waiting.
	pending := slices.DeleteFunc(s.pendings(), func(p sharePending) bool {
		for _, m := range next {
			if slices.ContainsFunc(m.shares, func(x *sharedShare) bool { return x.offerID == p.OfferID && m.sharerID == p.SharerID }) {
				return true
			}
		}
		return false
	})
	pending = slices.DeleteFunc(pending, func(p sharePending) bool { return p.Seen && !slices.Contains(l.GetWaitingOfferIds(), p.OfferID) })
	for i := range pending {
		pending[i].Seen = pending[i].Seen || slices.Contains(l.GetWaitingOfferIds(), pending[i].OfferID)
	}
	s.keepChains()
	s.saveJSON(kShareHeld, held)
	s.mu.Unlock()
	s.saveJSON(kSharePending, pending)
	for _, id := range forget {
		if c := o.liveClient(); c != nil {
			c.Forget(id)
		}
		o.saveDirectAddrs(id, nil) // where it was is no business of this device's now
	}
	// What this device kept of a session that is no longer shared goes with it.
	for _, g := range gone {
		o.removeCachedSharedSession(g.session, g.machine)
	}
	o.rep.kick()
}

// follow keeps a shared machine's sessions and who watches them, from its
// Watch, until ctx ends.
func (s *sharing) follow(ctx context.Context, machineID string, m *sharedMachine) {
	for wait := time.Second; ctx.Err() == nil; wait = min(wait*2, 30*time.Second) {
		if s.followOnce(ctx, machineID, m) {
			wait = time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

// followOnce follows until the stream ends, and reports whether it began.
func (s *sharing) followOnce(ctx context.Context, machineID string, m *sharedMachine) bool {
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	_, pm, err := s.o.machine(dctx, machineID)
	cancel()
	if err != nil {
		return false
	}
	stream, err := pm.Info.Watch(ctx, &machinev1.WatchRequest{View: sessionv1.SessionView_SESSION_VIEW_BASIC})
	if err != nil {
		return false
	}
	defer stream.Close()
	began := false
	for stream.Receive() {
		u := stream.Msg()
		if u.Status != nil {
			s.o.saveDirectAddrs(machineID, combineDirectAddrs(u.Status.DirectQuicAddrs, u.Status.DirectAddrs))
			if !began {
				go s.o.upgradeShared(ctx, machineID)
			}
		}
		began = true
		s.mu.Lock()
		if ctx.Err() != nil { // followed anew: what that brings is newer
			s.mu.Unlock()
			return began
		}
		if s.with[machineID] != m {
			// Replaced meanwhile: what it holds was carried over.
			m = cmp.Or(s.with[machineID], m)
		}
		if u.Reset_ || m.sessions == nil {
			m.sessions = map[string]*sessionv1.Session{}
		}
		for _, x := range machine.BasicSessions(u.Sessions) {
			if x == nil || x.SessionId == "" || !kernel.OwnsSession(machineID, x.SessionId) {
				continue
			}
			if x.MachineId != "" && x.MachineId != machineID {
				continue
			}
			if !slices.ContainsFunc(m.shares, func(ss *sharedShare) bool { return ss.share.GetSessionId() == x.SessionId }) {
				continue
			}
			x.MachineId = machineID
			m.sessions[x.SessionId] = x
		}
		for _, id := range u.DeletedSessionIds {
			delete(m.sessions, id)
		}
		if u.Presence != nil {
			s.presence[machineID] = u.Presence
		}
		s.mu.Unlock()
		s.o.rep.kick()
	}
	return began
}

// upgradeShared moves a shared machine reached through the relay onto one
// of its direct doors, once its Watch named them: on the same office
// network the two need not go round through the relay. Network changes
// later go through peer.Client.UpgradeToDirect as for this owner's own.
func (o *Owner) upgradeShared(ctx context.Context, machineID string) {
	c, d := o.liveClient(), o.dialer()
	if c == nil || d == nil {
		return
	}
	if path, _, alive := c.MachineTunnel(machineID); !alive || path != "relay" {
		return
	}
	addrs := o.directAddrs(machineID)
	if len(addrs) == 0 {
		return
	}
	dctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	if n, err := d.DialDirect(dctx, machineID, addrs); err == nil {
		c.AdoptDirect(machineID, n)
	}
}

// stop ends every follow (the replica's sources stopped).
func (s *sharing) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.with {
		if m.cancel != nil {
			m.cancel()
			m.cancel = nil
		}
	}
}

// setPresence keeps who watches the shared sessions of one of this owner's machines.
func (s *sharing) setPresence(machineID string, p *machinev1.SessionPresenceList) {
	s.mu.Lock()
	s.presence[machineID] = p
	s.mu.Unlock()
}

// dial is how a machine shared with this owner is reached; nil for a
// machine that is not.
func (s *sharing) dial(machineID string) *peer.SharedMachine {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.with[machineID]
	if m == nil || len(m.shares) == 0 {
		return nil
	}
	share := m.shares[0].signed
	return &peer.SharedMachine{SharerOwnerID: m.sharerID, Trust: m.trust, Credentials: func() *identityv1.Credentials {
		c := s.o.credentials()
		c.Share = share
		return c
	}}
}

// collaborates reports whether a share with this owner lets them work in
// session sessionID, or, given none, in a session on machine machineID.
func (s *sharing) collaborates(sessionID, machineID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, m := range s.with {
		for _, ss := range m.shares {
			if !kernel.Collaborates(ss.share.GetRole()) {
				continue
			}
			if sessionID != "" && ss.share.GetSessionId() == sessionID || sessionID == "" && id == machineID {
				return true
			}
		}
	}
	return false
}

// machineOf is the machine a session shared with this owner is on, or "".
func (s *sharing) machineOf(sessionID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, sessions := range s.held {
		if slices.Contains(sessions, sessionID) {
			return id
		}
	}
	return ""
}

// isShared reports whether a machine is another owner's, shared with this one.
func (s *sharing) isShared(machineID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.held[machineID]
	return ok
}

func (s *sharing) wasShared(machineID string) bool {
	if machineID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, held := s.held[machineID]
	return held || s.with[machineID] != nil || s.everShared[machineID]
}

func (s *sharing) holdsGrant(machineID, sessionID string) bool {
	if machineID == "" || sessionID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.with[machineID]
	return m != nil && slices.ContainsFunc(m.shares, func(x *sharedShare) bool {
		return x.share.GetSessionId() == sessionID
	})
}

func (o *Owner) isOwnMachine(machineID string) bool {
	if machineID == "" {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.localMachine != nil && o.localMachine.MachineID() == machineID {
		return true
	}
	if o.machineCerts != nil && o.machineCerts[machineID] != nil {
		return true
	}
	return slices.ContainsFunc(o.lastMachines, func(m *localv1.Machine) bool { return m.GetMachineId() == machineID })
}

// ownSession reports whether a session is on one of this owner's machines,
// as far as this device knows them.
func (o *Owner) ownSession(sessionID string, isShared func(string) bool) bool {
	o.mu.Lock()
	lm, machines := o.localMachine, slices.Clone(o.lastMachines)
	o.mu.Unlock()
	if lm != nil && lm.Sessions() != nil {
		if _, err := lm.Sessions().Store().Session(sessionID); err == nil || kernel.OwnsSession(lm.MachineID(), sessionID) {
			return true
		}
	}
	if slices.ContainsFunc(machines, func(m *localv1.Machine) bool { return kernel.OwnsSession(m.GetMachineId(), sessionID) }) {
		return true
	}
	if o.st != nil && o.st.db != nil {
		var cachedMachine string
		if o.st.db.QueryRow(`SELECT machine_id FROM sessions_cache WHERE session_id = ?`, sessionID).Scan(&cachedMachine) == nil && cachedMachine != "" {
			if isShared == nil || !isShared(cachedMachine) {
				return true
			}
		}
	}
	return false
}

// refuseSharedWrites refuses, before it is queued or sent, any call on a
// session or machine shared with this owner but the ones its definition
// opens to observers (hermesh.options.v1.share_access): the machine would
// refuse it too, but a message kept here to send later would look sent.
func (d *Device) refuseSharedWrites(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		md, _ := req.Spec().Schema.(protoreflect.MethodDescriptor)
		msg, _ := req.Any().(proto.Message)
		if md == nil || msg == nil {
			return next(ctx, req)
		}
		if opts, _ := md.Options().(*descriptorpb.MethodOptions); opts != nil {
			if a, _ := proto.GetExtension(opts, optionsv1.E_ShareAccess).(optionsv1.ShareAccess); a == optionsv1.ShareAccess_SHARE_ACCESS_OBSERVER {
				return next(ctx, req)
			}
		}
		str := func(name protoreflect.Name) string {
			if fd := msg.ProtoReflect().Descriptor().Fields().ByName(name); fd != nil && fd.Kind() == protoreflect.StringKind && !fd.IsList() {
				return msg.ProtoReflect().Get(fd).String()
			}
			return ""
		}
		o := d.owner()
		sid, mid := str("session_id"), str("machine_id")
		if !(sid != "" && o.shr.machineOf(sid) != "" || mid != "" && o.shr.isShared(mid)) {
			return next(ctx, req)
		}
		// A collaborator's own calls (docs/collaboration-collaborator.md
		// §5.4): on a session they work in, or, with no session, on a
		// machine where they work in one. Never kept to send later: the
		// machine is asked now or not at all.
		if a, _ := proto.GetExtension(md.Options(), optionsv1.E_ShareAccess).(optionsv1.ShareAccess); a == optionsv1.ShareAccess_SHARE_ACCESS_COLLABORATOR && o.shr.collaborates(sid, mid) {
			return next(ctx, req)
		}
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("this session is shared with you to observe; only its owner changes it"))
	}
}

// ---------------------------------------------------------------------------
// What the screens show.

func localPerson(p *relayv1.Person) *localv1.SharePerson {
	if p == nil {
		return nil
	}
	return &localv1.SharePerson{OwnerId: p.OwnerId, Name: p.Name, AvatarUrl: p.AvatarUrl, AccountHint: p.AccountHint, Provider: p.Provider}
}

// state is everything the screens show of sharing.
func (s *sharing) state() *localv1.Sharing {
	o := s.o
	o.mu.Lock()
	out := &localv1.Sharing{Available: o.relayInfo.GetSharing(), AccountName: o.accountName, ByEmail: o.relayInfo.GetShareByEmail(), AccountEmail: o.accountEmail}
	me, avatar, trust := o.ownerID, o.avatarURL, o.trust
	relayURL, console := o.relayURL, o.relayInfo.GetConsoleUrl()
	lm := o.localMachine
	for _, m := range o.lastMachines {
		if out.Available && !m.Local && tooOldToShare(m.Version) {
			out.OutdatedMachineIds = append(out.OutdatedMachineIds, m.MachineId)
		}
	}
	o.mu.Unlock()
	if !out.Available {
		return out
	}
	invites := s.invites()
	pending := s.pendings()
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	people := map[string]*localv1.SharePerson{me: {OwnerId: me, Name: out.AccountName, AvatarUrl: avatar}}
	for _, e := range s.mine.GetShares() {
		sh, err := verifyOwnShareWith(trust, e.Share, now)
		if err != nil {
			continue
		}
		p := localPerson(e.Person)
		if p == nil {
			p = &localv1.SharePerson{OwnerId: sh.GetPersonOwnerId()}
		}
		if p.Name == "" {
			p.Name = sh.GranteeLabel
		}
		people[p.OwnerId] = p
		out.Shares = append(out.Shares, &localv1.Share{ShareId: sh.ShareId, MachineId: sh.MachineId, SessionId: sh.GetSessionId(), Person: p, CreatedAt: sh.NotBefore,
			Role: sh.Role, Version: sh.Version})
	}
	for _, r := range s.mine.GetRequests() {
		req, err := identity.VerifyShareRequest(r.Request)
		if err != nil || req.RequesterOwnerId != r.Requester.GetOwnerId() {
			continue
		}
		lr := &localv1.ShareRequest{OfferId: req.OfferId, Requester: localPerson(r.Requester), ExpiresAt: r.ExpiresAt, Email: r.Email}
		if i := slices.IndexFunc(invites, func(i shareInvite) bool { return i.OfferID == req.OfferId }); i >= 0 {
			inv := invites[i]
			if !hmac.Equal(req.Proof, identity.ShareProof(inv.Key, req.OfferId, me, req.RequesterOwnerId)) {
				continue // not from whoever holds the link: being declined
			}
			lr.Here, lr.MachineId, lr.SessionId = true, inv.MachineID, inv.SessionID
			lr.Role, _ = inviteRole(inv.Role)
		}
		out.Requests = append(out.Requests, lr)
	}
	for _, e := range s.mine.GetEmailInvites() {
		li := &localv1.EmailInvite{OfferId: e.OfferId, Email: e.Email, ExpiresAt: e.ExpiresAt}
		if i := slices.IndexFunc(invites, func(i shareInvite) bool { return i.OfferID == e.OfferId }); i >= 0 {
			li.Here, li.MachineId, li.SessionId = true, invites[i].MachineID, invites[i].SessionID
			li.Role, _ = inviteRole(invites[i].Role)
		}
		out.EmailInvites = append(out.EmailInvites, li)
	}
	for _, e := range s.forMe {
		if e.GetSharer().GetOwnerId() == me || slices.ContainsFunc(pending, func(p sharePending) bool { return p.OfferID == e.OfferId }) {
			continue
		}
		link := ShareLink{RelayURL: relayURL, OwnerID: e.Sharer.OwnerId, OfferID: e.OfferId, Key: e.Key, Console: console}
		out.InvitesForMe = append(out.InvitesForMe, &localv1.InviteForMe{OfferId: e.OfferId, Sharer: localPerson(e.Sharer), Link: link.String(), ExpiresAt: e.ExpiresAt})
	}
	for id, m := range s.with {
		sharer := localPerson(m.sharer)
		people[m.sharerID] = sharer
		for _, ss := range m.shares {
			for _, p := range ss.others {
				people[p.OwnerId] = localPerson(p)
			}
			sid := ss.share.GetSessionId()
			out.SharedWithMe = append(out.SharedWithMe, &localv1.SharedSession{ShareId: ss.share.ShareId, Sharer: sharer, MachineId: id,
				MachineName: m.name, Online: m.online, SessionId: sid, Session: m.sessions[sid], Role: ss.share.GetRole()})
		}
	}
	for _, p := range pending {
		out.Pending = append(out.Pending, &localv1.PendingShare{OfferId: p.OfferID, Sharer: &localv1.SharePerson{OwnerId: p.SharerID, Name: p.Name, AvatarUrl: p.Avatar},
			CreatedAt: timestamppb.New(p.Created), ExpiresAt: timestamppb.New(p.Expires)})
	}
	lists := map[string]*machinev1.SessionPresenceList{}
	for id, l := range s.presence {
		// A machine that cannot be reached has nobody watching that this device knows of.
		if m := s.with[id]; m == nil || m.online {
			lists[id] = l
		}
	}
	if lm != nil {
		lists[lm.MachineID()] = lm.Local().SessionPresence()
	}
	for _, l := range lists {
		for _, sp := range l.GetSessions() {
			lp := &localv1.SessionPresence{SessionId: sp.SessionId, OwnerOnline: sp.OwnerOnline}
			for _, v := range sp.Viewers {
				p := people[v.OwnerId]
				if p == nil {
					p = &localv1.SharePerson{OwnerId: v.OwnerId}
				}
				if p.Name == "" { // the name the share was signed with
					p = proto.Clone(p).(*localv1.SharePerson)
					p.Name = v.Label
				}
				lp.Viewers = append(lp.Viewers, &localv1.SessionViewer{Person: p, Online: v.Online, ShareId: v.ShareId, LastSeen: v.LastSeen, Role: v.Role})
			}
			out.Presence = append(out.Presence, lp)
		}
	}
	slices.SortFunc(out.Shares, func(a, b *localv1.Share) int { return cmp.Compare(a.ShareId, b.ShareId) })
	slices.SortFunc(out.Requests, func(a, b *localv1.ShareRequest) int { return cmp.Compare(a.OfferId, b.OfferId) })
	slices.SortFunc(out.SharedWithMe, func(a, b *localv1.SharedSession) int { return cmp.Compare(a.ShareId, b.ShareId) })
	slices.SortFunc(out.Pending, func(a, b *localv1.PendingShare) int { return cmp.Compare(a.OfferId, b.OfferId) })
	slices.SortFunc(out.EmailInvites, func(a, b *localv1.EmailInvite) int { return cmp.Compare(a.Email, b.Email) })
	slices.SortFunc(out.InvitesForMe, func(a, b *localv1.InviteForMe) int { return cmp.Compare(a.OfferId, b.OfferId) })
	slices.SortFunc(out.Presence, func(a, b *localv1.SessionPresence) int { return cmp.Compare(a.SessionId, b.SessionId) })
	return out
}

// ---------------------------------------------------------------------------
// The sharer's calls.

var errNoSharing = connect.NewError(connect.CodeFailedPrecondition, errors.New("this server serves one owner: there is nobody to share with"))

func (o *Owner) ownerIDNow() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.ownerID
}

// shareMinVersion is the first release whose machines take observers.
const shareMinVersion = "v0.7.2-0"

// tooOldToShare reports whether a machine of this version turns observers
// away. A build from source ("-dev"), or a version not known, is taken as
// able to.
func tooOldToShare(version string) bool {
	if version == "" || strings.HasSuffix(version, "-dev") {
		return false
	}
	v := "v" + version
	return semver.IsValid(v) && semver.Compare(v, shareMinVersion) < 0
}

// sharingReady reports why this device cannot share now, if it cannot.
func (o *Owner) sharingReady() error {
	if err := o.requireInit(); err != nil {
		return err
	}
	if o.isSignedOut() {
		return errSignedOut
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.relayInfo.GetSharing() {
		return errNoSharing
	}
	return nil
}

// newShareLink is a new link of this owner's to a session: its id and key.
func (o *Owner) newShareLink(machineID, sessionID string) (ShareLink, error) {
	if err := o.sharingReady(); err != nil {
		return ShareLink{}, err
	}
	if machineID == "" || sessionID == "" {
		return ShareLink{}, connect.NewError(connect.CodeInvalidArgument, errors.New("which session, on which machine"))
	}
	if o.shr.isShared(machineID) {
		return ShareLink{}, connect.NewError(connect.CodePermissionDenied, errors.New("this session is shared with you; only its owner shares it"))
	}
	o.mu.Lock()
	link := ShareLink{RelayURL: o.relayURL, OwnerID: o.ownerID, Console: o.relayInfo.GetConsoleUrl()}
	named := o.accountName != ""
	old := slices.ContainsFunc(o.lastMachines, func(m *localv1.Machine) bool { return m.MachineId == machineID && !m.Local && tooOldToShare(m.Version) })
	o.mu.Unlock()
	if old {
		return ShareLink{}, connect.NewError(connect.CodeFailedPrecondition, errors.New("this machine's Hermesh is too old to take observers; update it first"))
	}
	if !named {
		return ShareLink{}, connect.NewError(connect.CodeFailedPrecondition, errors.New("choose the name others see you by first"))
	}
	link.Key = make([]byte, 32)
	if _, err := rand.Read(link.Key); err != nil {
		return ShareLink{}, err
	}
	link.OfferID = "of_" + identity.RandomCode(20)
	return link, nil
}

// CreateShareInvite makes a link that lets one person ask to observe a
// session of this owner's.
func (o *Owner) CreateShareInvite(ctx context.Context, machineID, sessionID string, role identityv1.ShareRole) (*localv1.CreateShareInviteResponse, error) {
	role, err := inviteRole(role)
	if err != nil {
		return nil, err
	}
	link, err := o.newShareLink(machineID, sessionID)
	if err != nil {
		return nil, err
	}
	// The relay takes requests only with an offer it was told of.
	ctl, _, err := o.control(ctx)
	if err != nil {
		return nil, err
	}
	off, err := ctl.OfferShare(ctx, &relayv1.OfferShareRequest{OfferId: link.OfferID})
	if err != nil {
		return nil, err
	}
	until := off.ExpiresAt.AsTime()
	o.shr.saveJSON(kShareInvites, append(o.shr.invites(), shareInvite{OfferID: link.OfferID, Key: link.Key, MachineID: machineID, SessionID: sessionID, Expires: until, Role: role}))
	return &localv1.CreateShareInviteResponse{Link: link.String(), ExpiresAt: timestamppb.New(until)}, nil
}

// InviteShareByEmail has the center email a new link to an address. It
// is approved like any link, on this device. Whether the address is
// anyone's at the center is not told.
func (o *Owner) InviteShareByEmail(ctx context.Context, machineID, sessionID, email, locale string, role identityv1.ShareRole) (*localv1.InviteShareByEmailResponse, error) {
	role, err := inviteRole(role)
	if err != nil {
		return nil, err
	}
	link, err := o.newShareLink(machineID, sessionID)
	if err != nil {
		return nil, err
	}
	o.mu.Lock()
	byEmail := o.relayInfo.GetShareByEmail()
	o.mu.Unlock()
	if !byEmail {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this server sends no invites by email; share a link instead"))
	}
	ctl, _, err := o.control(ctx)
	if err != nil {
		return nil, err
	}
	res, err := ctl.InviteShareByEmail(ctx, &relayv1.InviteShareByEmailRequest{OfferId: link.OfferID, Key: link.Key, Email: email, Locale: locale})
	if err != nil {
		return nil, err
	}
	if !res.Already {
		o.shr.saveJSON(kShareInvites, append(o.shr.invites(), shareInvite{OfferID: link.OfferID, Key: link.Key, MachineID: machineID, SessionID: sessionID,
			Expires: res.ExpiresAt.AsTime(), Email: strings.ToLower(strings.TrimSpace(email)), Role: role}))
	}
	o.rep.kick()
	return &localv1.InviteShareByEmailResponse{ExpiresAt: res.ExpiresAt, Already: res.Already}, nil
}

// ApproveShareRequest signs the share a request asks for and publishes it.
// Only on the device that made the link: no other can tell whose request
// it is.
func (o *Owner) ApproveShareRequest(ctx context.Context, offerID string) (string, error) {
	if err := o.sharingReady(); err != nil {
		return "", err
	}
	inv := o.shr.invite(offerID)
	if inv == nil {
		return "", connect.NewError(connect.CodeFailedPrecondition, errors.New("this request answers a link made on another device, or one that expired; approve it there"))
	}
	ctl, _, err := o.control(ctx)
	if err != nil {
		return "", err
	}
	// Read afresh: what is signed is who asks now.
	list, err := ctl.ListShares(ctx, &relayv1.ListSharesRequest{})
	if err != nil {
		return "", err
	}
	me := o.ownerIDNow()
	var req *identityv1.ShareRequest
	var who *relayv1.Person
	for _, r := range list.Requests {
		if x, err := identity.VerifyShareRequest(r.Request); err == nil && x.OfferId == offerID && x.SharerOwnerId == me &&
			hmac.Equal(x.Proof, identity.ShareProof(inv.Key, offerID, me, x.RequesterOwnerId)) {
			req, who = x, r.Requester
		}
	}
	if req == nil {
		return "", connect.NewError(connect.CodeNotFound, errors.New("no such request; it may have been withdrawn"))
	}
	now := time.Now()
	var existing *identityv1.Share
	var extraRevokeIDs []string
	for _, e := range list.Shares {
		sh, err := o.verifyOwnShare(e.Share, now)
		if err != nil {
			continue
		}
		if sh.GetPersonOwnerId() == req.RequesterOwnerId && sh.MachineId == inv.MachineID && sh.GetSessionId() == inv.SessionID {
			if existing == nil {
				existing = sh
			} else if sh.Version > existing.Version || (sh.Version == existing.Version && sh.ShareId < existing.ShareId) {
				extraRevokeIDs = append(extraRevokeIDs, existing.ShareId)
				existing = sh
			} else if sh.ShareId != existing.ShareId {
				extraRevokeIDs = append(extraRevokeIDs, sh.ShareId)
			}
		}
	}
	shareID := "sh_" + identity.RandomCode(20)
	version := uint64(1)
	if existing != nil {
		shareID = existing.ShareId
		version = existing.Version + 1
	}
	share := &identityv1.Share{OwnerId: me, ShareId: shareID, Version: version,
		Grantee: &identityv1.Share_PersonOwnerId{PersonOwnerId: req.RequesterOwnerId}, GranteeLabel: who.GetName(),
		MachineId: inv.MachineID, Resource: &identityv1.Share_SessionId{SessionId: inv.SessionID},
		Role: identityv1.ShareRole_SHARE_ROLE_OBSERVER, NotBefore: timestamppb.Now()}
	if r, err := inviteRole(inv.Role); err == nil {
		share.Role = r
	}
	signed, err := o.signRoot(ctx, share)
	if err != nil {
		return "", err
	}
	if _, err := ctl.PublishShare(ctx, &relayv1.PublishShareRequest{Share: signed[0], OfferId: offerID}); err != nil {
		return "", err
	}
	if share.Version > 1 || len(extraRevokeIDs) > 0 {
		o.pushSharesToMachine(ctx, share.MachineId, signed)
		rev := &identityv1.RevocationList{OwnerId: me, RevokedShareIds: extraRevokeIDs}
		if share.Version > 1 {
			rev.MinShareVersions = map[string]uint64{share.ShareId: share.Version}
		}
		_, _ = o.revoke(ctx, rev)
	}
	o.shr.spendInvite(offerID)
	return share.ShareId, nil
}

func (o *Owner) pushSharesToMachine(ctx context.Context, machineID string, signed []*identityv1.Signed) bool {
	machines, err := o.machines(ctx)
	if err != nil {
		return false
	}
	i := slices.IndexFunc(machines, func(m *localv1.Machine) bool {
		return m.MachineId == machineID && (m.Online || m.Local || o.canReachDirect(m.MachineId))
	})
	if i < 0 {
		return false
	}
	pctx := ctx
	if !machines[i].Online && !machines[i].Local {
		var cancel context.CancelFunc
		pctx, cancel = context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
	}
	var mu sync.Mutex
	applied := false
	_, _ = o.fanOut(pctx, machines[i:i+1], func(l *machine.Local, _ *localv1.Machine) error {
		ok := l.PushShares(signed)
		mu.Lock()
		applied = ok
		mu.Unlock()
		return nil
	}, func(ctx context.Context, n *peer.Machine, _ *localv1.Machine) error {
		res, err := n.Admin.PushShares(ctx, &machinev1.PushSharesRequest{Shares: signed})
		mu.Lock()
		applied = err == nil && res.Applied
		mu.Unlock()
		return err
	})
	mu.Lock()
	defer mu.Unlock()
	return applied
}

// ChangeShare gives a share of this owner's another role: version+1 of it,
// signed on this device like the first, published to the relay and pushed
// to its machine (docs/collaboration-collaborator.md §5.2). applied: the
// machine took it now; else it takes it from the relay when it connects.
func (o *Owner) ChangeShare(ctx context.Context, shareID string, role identityv1.ShareRole) (applied bool, err error) {
	if err := o.sharingReady(); err != nil {
		return false, err
	}
	if role, err = inviteRole(role); err != nil {
		return false, err
	}
	ctl, _, err := o.control(ctx)
	if err != nil {
		return false, err
	}
	// Read afresh: what is signed is the version the center holds now.
	list, err := ctl.ListShares(ctx, &relayv1.ListSharesRequest{})
	if err != nil {
		return false, err
	}
	now := time.Now()
	var cur *identityv1.Share
	for _, e := range list.Shares {
		if sh, vErr := o.verifyOwnShare(e.Share, now); vErr == nil && sh.ShareId == shareID {
			if cur == nil || sh.Version > cur.Version {
				cur = sh
			}
		}
	}
	if cur == nil {
		return false, connect.NewError(connect.CodeNotFound, errors.New("no such share; it may have ended"))
	}
	if cur.Role == role {
		return true, nil
	}
	next := proto.Clone(cur).(*identityv1.Share)
	next.Version++
	next.Role = role
	next.NotBefore = timestamppb.Now()
	signed, err := o.signRoot(ctx, next)
	if err != nil {
		return false, err
	}
	if _, err := ctl.PublishShare(ctx, &relayv1.PublishShareRequest{Share: signed[0]}); err != nil {
		return false, err
	}
	applied = o.pushSharesToMachine(ctx, next.MachineId, signed)
	_, _ = o.revoke(ctx, &identityv1.RevocationList{OwnerId: o.ownerIDNow(), MinShareVersions: map[string]uint64{shareID: next.Version}})
	return applied, nil
}

// ListSessionModels is what a message in a session may name, from the
// session's machine: this owner's, or one shared with them.
func (o *Owner) ListSessionModels(ctx context.Context, sessionID string) (*machinev1.ListSessionModelsResponse, error) {
	eng, machineID, err := o.resolveMachineForSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if eng != nil {
		agents, err := eng.SessionAgentModels(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		return &machinev1.ListSessionModelsResponse{Agents: agents}, nil
	}
	pm, err := o.dialRemoteSessionMachine(ctx, machineID)
	if err != nil {
		return nil, err
	}
	return pm.Info.ListSessionModels(ctx, &machinev1.ListSessionModelsRequest{SessionId: sessionID})
}

// DeclineShareRequest forgets a request, and the link it answers.
func (o *Owner) DeclineShareRequest(ctx context.Context, offerID string) error {
	if err := o.sharingReady(); err != nil {
		return err
	}
	ctl, _, err := o.control(ctx)
	if err != nil {
		return err
	}
	if _, err := ctl.DeclineShareRequest(ctx, &relayv1.DeclineShareRequestRequest{OfferId: offerID}); err != nil {
		return err
	}
	o.shr.spendInvite(offerID)
	return nil
}

// RevokeShare ends a share of this owner's: the relay closes its tunnels
// and every machine that can be reached is told end to end.
func (o *Owner) RevokeShare(ctx context.Context, shareID string) error {
	if err := o.sharingReady(); err != nil {
		return err
	}
	_, err := o.revoke(ctx, &identityv1.RevocationList{OwnerId: o.ownerIDNow(), RevokedShareIds: []string{shareID}})
	return err
}

// revokeSharesOf ends the shares of a session that was deleted, and
// withdraws this device's invites to it.
func (o *Owner) revokeSharesOf(sessionID string) {
	o.withdrawInvitesTo([]string{sessionID})
	o.shr.mu.Lock()
	entries := slices.Clone(o.shr.mine.GetShares())
	o.shr.mu.Unlock()
	now := time.Now()
	var ids []string
	for _, e := range entries {
		if sh, err := o.verifyOwnShare(e.Share, now); err == nil && sh.GetSessionId() == sessionID {
			ids = append(ids, sh.ShareId)
		}
	}
	if len(ids) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := o.revoke(ctx, &identityv1.RevocationList{OwnerId: o.ownerIDNow(), RevokedShareIds: ids}); err != nil {
			o.log.Warn("owner: ending the shares of a deleted session", "session", sessionID, "err", err)
		}
	}()
}

// withdrawInvitesTo takes back the invites this device made to sessions that
// were deleted, answered or not. Only it knows which session an invite is
// for, so it does this whichever device deleted them.
func (o *Owner) withdrawInvitesTo(sessionIDs []string) {
	if len(sessionIDs) == 0 {
		return
	}
	all := o.shr.invites()
	var offers []string
	for _, i := range all {
		if slices.Contains(sessionIDs, i.SessionID) {
			offers = append(offers, i.OfferID)
		}
	}
	if len(offers) == 0 {
		return
	}
	// Here first: from now on none can be approved, even if the relay is not reached.
	o.shr.saveJSON(kShareInvites, slices.DeleteFunc(all, func(i shareInvite) bool { return slices.Contains(offers, i.OfferID) }))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ctl, _, err := o.control(ctx)
		for _, id := range offers {
			if err == nil {
				_, err = ctl.DeclineShareRequest(ctx, &relayv1.DeclineShareRequestRequest{OfferId: id})
			}
		}
		if err != nil {
			o.log.Warn("owner: withdrawing the invites to a deleted session", "err", err)
		}
	}()
}

// SetAccountName changes the name others see this account by.
func (o *Owner) SetAccountName(ctx context.Context, name string) (string, error) {
	if err := o.requireInit(); err != nil {
		return "", err
	}
	ctl, _, err := o.control(ctx)
	if err != nil {
		return "", err
	}
	res, err := ctl.SetAccountName(ctx, &relayv1.SetAccountNameRequest{Name: name})
	if err != nil {
		return "", err
	}
	o.mu.Lock()
	o.accountName = res.Name
	o.mu.Unlock()
	o.rep.kick()
	return res.Name, nil
}

// ---------------------------------------------------------------------------
// The other person's calls.

// PreviewShareInvite says who made a share link, as the center knows them.
func (o *Owner) PreviewShareInvite(ctx context.Context, link string) (*localv1.PreviewShareInviteResponse, error) {
	_, off, err := o.lookupShareInvite(ctx, link)
	if err != nil {
		return nil, err
	}
	return &localv1.PreviewShareInviteResponse{Sharer: localPerson(off.Sharer), ExpiresAt: off.ExpiresAt}, nil
}

// lookupShareInvite reads a link given to this owner, and asks the relay
// who made it: a link that is not of this owner's center, or whose offer
// is gone or someone else's, is refused.
func (o *Owner) lookupShareInvite(ctx context.Context, link string) (ShareLink, *relayv1.LookupShareOfferResponse, error) {
	if err := o.requireInit(); err != nil {
		return ShareLink{}, nil, err
	}
	if o.isSignedOut() {
		return ShareLink{}, nil, errSignedOut
	}
	l, err := ParseShareLink(link)
	if err != nil {
		return ShareLink{}, nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	o.mu.Lock()
	me, relayURL := o.ownerID, o.relayURL
	sharing := o.relayInfo.GetSharing()
	o.mu.Unlock()
	if normalizeRelayURL(l.RelayURL) != normalizeRelayURL(relayURL) || !sharing {
		return ShareLink{}, nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this link is from another server; sign in there to open it"))
	}
	if l.OwnerID == me {
		return ShareLink{}, nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this is your own link; send it to the person you share with"))
	}
	ctl, _, err := o.control(ctx)
	if err != nil {
		return ShareLink{}, nil, err
	}
	off, err := ctl.LookupShareOffer(ctx, &relayv1.LookupShareOfferRequest{SharerOwnerId: l.OwnerID, OfferId: l.OfferID})
	if err != nil {
		return ShareLink{}, nil, err
	}
	return l, off, nil
}

// AcceptShareInvite asks the person who made a link for the share.
func (o *Owner) AcceptShareInvite(ctx context.Context, link string) (*localv1.AcceptShareInviteResponse, error) {
	l, off, err := o.lookupShareInvite(ctx, link)
	if err != nil {
		return nil, err
	}
	o.mu.Lock()
	me, trust, device, cert := o.ownerID, o.trust, o.device, o.deviceCert
	o.mu.Unlock()
	req, err := identity.Sign(&identityv1.ShareRequest{OfferId: l.OfferID, SharerOwnerId: l.OwnerID, RequesterOwnerId: me,
		RequesterChain: trust.RootChain(), RequesterDeviceCert: cert,
		Proof: identity.ShareProof(l.Key, l.OfferID, l.OwnerID, me), CreatedAt: timestamppb.Now()}, device)
	if err != nil {
		return nil, err
	}
	ctl, _, err := o.control(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := ctl.RequestShare(ctx, &relayv1.RequestShareRequest{Request: req}); err != nil {
		return nil, err
	}
	sharer := off.Sharer
	pending := slices.DeleteFunc(o.shr.pendings(), func(p sharePending) bool { return p.OfferID == l.OfferID })
	o.shr.saveJSON(kSharePending, append(pending, sharePending{OfferID: l.OfferID, SharerID: l.OwnerID, Name: sharer.GetName(), Avatar: sharer.GetAvatarUrl(),
		Created: time.Now(), Expires: off.ExpiresAt.AsTime()}))
	o.rep.kick()
	return &localv1.AcceptShareInviteResponse{Sharer: localPerson(sharer)}, nil
}

// DropShare leaves a share made with this owner.
func (o *Owner) DropShare(ctx context.Context, shareID string) error {
	if err := o.requireInit(); err != nil {
		return err
	}
	var sharer string
	o.shr.mu.Lock()
	for _, m := range o.shr.with {
		if slices.ContainsFunc(m.shares, func(x *sharedShare) bool { return x.share.ShareId == shareID }) {
			sharer = m.sharerID
		}
	}
	o.shr.mu.Unlock()
	if sharer == "" {
		return connect.NewError(connect.CodeNotFound, errors.New("no such share"))
	}
	ctl, _, err := o.control(ctx)
	if err != nil {
		return err
	}
	_, err = ctl.DropShare(ctx, &relayv1.DropShareRequest{SharerOwnerId: sharer, ShareId: shareID})
	return err
}
