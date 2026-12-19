package machine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/internal/kernel"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// Sessions the owner shared with other people (docs/collaboration.md). A
// trusted device of such a person, a visitor, connects through the relay and
// presents the share the owner signed with its own root chain and device
// cert. It is let in only by what it presents and what this machine has
// verified; the relay's word counts for nothing.
//
// Besides the share a visitor presents, the machine holds the shares the
// relay sends it (acceptShares), each verified: they say which other
// sessions the same person may see, and who else a session is shared with.

// kShares: the verified shares and the root chains of the people they are
// with (relayv1.MachineShares), so that a device a visitor removed stays
// out across a restart.
const kShares = "shares"

// maxShareTunnels bounds the connections under one share at a time: a
// person's few devices, never enough to wear the machine out.
const maxShareTunnels = 8

// visitorTrust is the Trust for the person ownerID, anchored on that id:
// the longest chain of theirs this machine has verified. It is never the
// owner's own trust.
func (n *Machine) visitorTrust(ownerID string) *identity.Trust {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.visitorTrustLocked(ownerID)
}

func (n *Machine) visitorTrustLocked(ownerID string) *identity.Trust {
	if ownerID == "" || ownerID == n.ownerID {
		return nil
	}
	t := n.visitors[ownerID]
	if t == nil {
		t = identity.NewTrust(ownerID)
		if n.visitors == nil {
			n.visitors = map[string]*identity.Trust{}
		}
		n.visitors[ownerID] = t
	}
	return t
}

// shareProblemLocked reports why a verified share may not be used now.
func (n *Machine) shareProblemLocked(sh *identityv1.Share) error {
	if err := identity.ShareRevoked(n.revocations, sh); err != nil {
		return err
	}
	if sh.GetMachineId() != n.MachineID() {
		return errors.New("share is for another machine")
	}
	if sh.ExpiresAt != nil && time.Now().After(sh.ExpiresAt.AsTime().Add(identity.ClockSkew)) {
		return errors.New("share expired")
	}
	if sh.GetVersion() < n.grantSeen[shareSeenKey(sh.GetShareId())] {
		return errors.New("a newer version of this share exists")
	}
	return identity.ShareSupported(sh)
}

// shareSeenKey is where the highest version seen of a share is recorded,
// beside those of grants.
func shareSeenKey(shareID string) string { return "share:" + shareID }

// checkShare records the share's version as seen and reports why it may not
// be used now: revoked, superseded, a version older than one seen (a replay),
// or of a kind this version does not let in.
func (n *Machine) checkShare(sh *identityv1.Share) error {
	key := shareSeenKey(sh.GetShareId())
	n.mu.Lock()
	maxSeen, ok := n.grantSeen[key]
	n.mu.Unlock()
	if !ok || sh.Version > maxSeen {
		stored, err := n.st.SeeGrantVersion(key, sh.Version)
		if err != nil {
			return err
		}
		n.mu.Lock()
		if cur, ok := n.grantSeen[key]; !ok || stored > cur {
			n.grantSeen[key] = stored
		}
		n.mu.Unlock()
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.shareProblemLocked(sh)
}

// liveShare is what the share a visitor presented counts as now: itself, or
// a newer version of it this machine holds (the sharer changed the role), so
// a change takes effect without the visitor connecting again
// (docs/collaboration-collaborator.md §5.2a). What it lets the visitor do is
// read from the shares held on each request (visitorSessions), never from
// the version presented.
func (n *Machine) liveShare(presented *identityv1.Share) error {
	err := n.checkShare(presented)
	if err == nil {
		return nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.newerHeldLocked(presented) != nil {
		return nil
	}
	return err
}

// newerHeldLocked is a usable version of sh newer than sh that this machine
// holds, for the same person and session, else nil.
func (n *Machine) newerHeldLocked(sh *identityv1.Share) *identityv1.Share {
	held := n.shares[sh.GetShareId()]
	if held == nil || held.GetVersion() <= sh.GetVersion() || held.GetPersonOwnerId() != sh.GetPersonOwnerId() ||
		held.GetSessionId() != sh.GetSessionId() || n.shareProblemLocked(held) != nil {
		return nil
	}
	return held
}

// acceptVisitor decides whether a visitor whose credentials verified may
// connect now.
func (n *Machine) acceptVisitor(sh *identityv1.Share) error {
	if err := n.liveShare(sh); err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	open := 0
	for t := range n.tunnels {
		if t.principal.Kind == PrincipalVisitor && t.principal.Share.GetShareId() == sh.GetShareId() {
			open++
		}
	}
	if open >= maxShareTunnels {
		return errors.New("too many connections under this share")
	}
	return nil
}

// visitorSessions is the sessions the person of share presented may see now,
// each with the role their share gives them there: that share's, and those
// of the other shares with the same person that the relay sent and this
// machine verified. Read on each request, so a share revoked, added or
// changed since the visitor connected counts at once.
func (n *Machine) visitorSessions(presented *identityv1.Share) map[string]identityv1.ShareRole {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := map[string]identityv1.ShareRole{}
	add := func(sh *identityv1.Share) {
		if sh.GetPersonOwnerId() != presented.GetPersonOwnerId() || n.shareProblemLocked(sh) != nil {
			return
		}
		// Two shares of one session with one person: the one that lets them do more.
		if id := sh.GetSessionId(); id != "" && sh.GetRole() > out[id] {
			out[id] = sh.GetRole()
		}
	}
	add(presented)
	for _, sh := range n.shares {
		add(sh)
	}
	return out
}

// acceptShares takes the shares the relay holds for this machine, all of
// them, and the root chains of the people they are with. A share counts only
// if the owner's root key signed it for this machine; a chain only if it
// extends the one held for a person a share is with.
func (n *Machine) acceptShares(in *relayv1.MachineShares) {
	trust := n.currentTrust()
	if trust == nil {
		return
	}
	// Before checkShare below marks newer versions seen, which makes the
	// versions held now count as superseded.
	n.mu.Lock()
	wasCollaborating := n.collaboratingLocked()
	for k, v := range n.lastCollaborators {
		if v > wasCollaborating[k] {
			wasCollaborating[k] = v
		}
	}
	n.mu.Unlock()
	var kept []*identityv1.Signed
	shares := map[string]*identityv1.Share{}
	named := map[string]bool{} // the shares the set still has, in any version
	for _, ss := range in.GetShares() {
		sh, err := trust.VerifyShare(ss, time.Now())
		if err != nil || sh.MachineId != n.MachineID() || identity.ShareSupported(sh) != nil {
			continue
		}
		named[sh.ShareId] = true
		if cur := shares[sh.ShareId]; cur != nil && cur.Version >= sh.Version {
			continue
		}
		if n.checkShare(sh) != nil {
			continue
		}
		shares[sh.ShareId] = sh
		kept = append(kept, ss)
	}
	people := map[string]bool{}
	for _, sh := range shares {
		people[sh.GetPersonOwnerId()] = true
	}
	var changed []string
	for _, c := range in.GetVisitorChains() {
		id := identity.ChainOwner(c)
		if !people[id] {
			continue
		}
		vt := n.visitorTrust(id)
		if vt == nil {
			continue
		}
		if grew, err := vt.AcceptRootChain(c); err != nil {
			n.log.Warn("ignored a visitor's root chain", "owner", id, "err", err)
		} else if grew {
			changed = append(changed, id)
		}
	}
	n.mu.Lock()
	// A newer version the owner pushed (PushShares) stays while the set still
	// carries an older one: the relay may not have it yet.
	for _, ss := range n.sharesSigned {
		held := &identityv1.Share{}
		if identity.Unverified(ss, held) != nil || !named[held.ShareId] || n.shareProblemLocked(held) != nil {
			continue
		}
		if cur := shares[held.ShareId]; cur == nil || cur.Version < held.Version {
			shares[held.ShareId] = held
			kept = append(kept, ss)
		}
	}
	// A session newly shared is news to a visitor's open watch, which sends
	// only the sessions that changed.
	had := map[string]bool{}
	for _, sh := range n.shares {
		had[sh.GetPersonOwnerId()+"/"+sh.GetSessionId()] = true
	}
	var added []string
	for _, sh := range shares {
		if !had[sh.GetPersonOwnerId()+"/"+sh.GetSessionId()] {
			added = append(added, sh.GetSessionId())
		}
	}
	n.shares, n.sharesSigned = shares, kept
	// A visitor whose trusted devices changed connects again, to be checked
	// against the chain as it is now; one whose share is gone is cut off.
	var close []*tunnel
	for t := range n.tunnels {
		if t.principal.Kind != PrincipalVisitor {
			continue
		}
		sh := t.principal.Share
		if slices.Contains(changed, sh.GetPersonOwnerId()) || (n.shareProblemLocked(sh) != nil && n.newerHeldLocked(sh) == nil) {
			close = append(close, t)
		}
	}
	stopped := n.roleChangesLocked(wasCollaborating)
	n.lastCollaborators = n.collaboratingLocked()
	n.validShareIDs = n.validSharesLocked()
	n.notifySharesChangedLocked()
	n.mu.Unlock()
	n.saveShares()
	for _, t := range close {
		t.conn.Close()
	}
	n.endPersonWork(stopped)
	for _, id := range changed {
		n.audit.Log(AuditRecord{Kind: "visitor_chain", Subject: id, Detail: fmt.Sprintf("a visitor's trusted devices changed (root cert v%d)", n.visitorTrust(id).RootVersion())})
	}
	for _, id := range added {
		n.changes().session(id)
	}
	n.changes().kick()
}

// collaboratingLocked is each session and person a share held now lets work
// in the conversation.
// pushShares takes newer versions of shares the owner pushed, with those
// held (MachineAdminService.PushShares); applied is whether each is now the
// version held.
func (n *Machine) pushShares(pushed []*identityv1.Signed) (applied bool) {
	n.mu.Lock()
	all := append(slices.Clone(n.sharesSigned), pushed...)
	n.mu.Unlock()
	n.acceptShares(&relayv1.MachineShares{Shares: all})
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, ss := range pushed {
		sh := &identityv1.Share{}
		if identity.Unverified(ss, sh) != nil {
			return false
		}
		if held := n.shares[sh.ShareId]; held == nil || held.Version != sh.Version {
			return false
		}
	}
	return true
}

func (n *Machine) shareChangedChan() <-chan struct{} {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.shareCh == nil {
		n.shareCh = make(chan struct{})
	}
	return n.shareCh
}

func (n *Machine) notifySharesChangedLocked() {
	if n.shareCh != nil {
		close(n.shareCh)
	}
	n.shareCh = make(chan struct{})
}

func (n *Machine) validSharesLocked() map[string]bool {
	out := map[string]bool{}
	for _, sh := range n.shares {
		if sh != nil && n.shareProblemLocked(sh) == nil {
			out[sh.GetShareId()] = true
		}
	}
	for t := range n.tunnels {
		if t.principal.Kind == PrincipalVisitor && t.principal.Share != nil && n.shareProblemLocked(t.principal.Share) == nil {
			out[t.principal.Share.GetShareId()] = true
		}
	}
	return out
}

func (n *Machine) collaboratingLocked() map[[2]string]identityv1.ShareRole {
	out := map[[2]string]identityv1.ShareRole{}
	add := func(sh *identityv1.Share) {
		if sh == nil {
			return
		}
		k := [2]string{sh.GetSessionId(), sh.GetPersonOwnerId()}
		if kernel.Collaborates(sh.GetRole()) && n.shareProblemLocked(sh) == nil && sh.GetRole() > out[k] {
			out[k] = sh.GetRole()
		}
	}
	for _, sh := range n.shares {
		add(sh)
	}
	for t := range n.tunnels {
		if t.principal.Kind == PrincipalVisitor {
			add(t.principal.Share)
		}
	}
	return out
}

func (n *Machine) sweepExpired() {
	n.mu.Lock()
	var closeTunnels []*tunnel
	var expiredClients []string
	for t := range n.tunnels {
		if t.principal.Kind == PrincipalClient && n.grantProblemLocked(t.principal.Grant) != nil {
			closeTunnels = append(closeTunnels, t)
			if t.principal.ClientID != "" && !slices.Contains(expiredClients, t.principal.ClientID) {
				expiredClients = append(expiredClients, t.principal.ClientID)
			}
		}
		if t.principal.Kind == PrincipalVisitor && n.shareProblemLocked(t.principal.Share) != nil && n.newerHeldLocked(t.principal.Share) == nil {
			closeTunnels = append(closeTunnels, t)
		}
	}
	stopped := n.roleChangesLocked(n.lastCollaborators)
	n.lastCollaborators = n.collaboratingLocked()
	curValid := n.validSharesLocked()
	sharesChanged := !maps.Equal(curValid, n.validShareIDs)
	n.validShareIDs = curValid
	if sharesChanged || len(closeTunnels) > 0 || len(stopped) > 0 {
		n.notifySharesChangedLocked()
	}
	n.mu.Unlock()

	for _, t := range closeTunnels {
		_ = t.conn.Close()
	}
	if len(stopped) > 0 {
		n.endPersonWork(stopped)
	}
	if n.sessions != nil {
		for _, cid := range expiredClients {
			n.sessions.InterruptByClient(context.Background(), cid)
		}
	}
	if sharesChanged || len(closeTunnels) > 0 || len(stopped) > 0 {
		n.changes().kick()
	}
}

// roleChange is a person whose work in a session must change with their
// share: they may no longer work there (stopped), or their messages now
// wait for the owner where they ran at once.
type roleChange struct {
	session, person string
	stopped         bool
}

// roleChangesLocked is how the people of before work now.
func (n *Machine) roleChangesLocked(before map[[2]string]identityv1.ShareRole) []roleChange {
	now := n.collaboratingLocked()
	var out []roleChange
	for k, was := range before {
		switch {
		case now[k] == identityv1.ShareRole_SHARE_ROLE_UNSPECIFIED:
			out = append(out, roleChange{session: k[0], person: k[1], stopped: true})
		case was == identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT && now[k] == identityv1.ShareRole_SHARE_ROLE_COLLABORATOR:
			out = append(out, roleChange{session: k[0], person: k[1]})
		}
	}
	return out
}

// endPersonWork stops the work of each person in the session they may no
// longer work in (docs/collaboration-collaborator.md §4.2), and moves the
// queued messages of one whose messages now wait into what waits for the
// owner (§5.3b).
func (n *Machine) endPersonWork(changes []roleChange) {
	if n.sessions == nil {
		return
	}
	for _, c := range changes {
		if !c.stopped {
			n.sessions.QueuedToProposals(c.session, c.person)
			continue
		}
		n.sessions.EndPersonWork(context.Background(), c.session, c.person)
		n.audit.Log(AuditRecord{Kind: "collaborator_stopped", Subject: c.person, Session: c.session})
	}
}

// personCollaborates is whether a held share still lets person work in
// session (kernel.Config.PersonCollaborates).
func (n *Machine) personCollaborates(sessionID, personID string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.collaboratingLocked()[[2]string{sessionID, personID}] != identityv1.ShareRole_SHARE_ROLE_UNSPECIFIED
}

// saveShares stores the shares held and every visitor's chain, those of
// people no share names now too: a device its person removed must not come
// back with a later share.
func (n *Machine) saveShares() {
	n.mu.Lock()
	out := &relayv1.MachineShares{Shares: n.sharesSigned}
	for _, vt := range n.visitors {
		if c := vt.RootChain(); c != nil {
			out.VisitorChains = append(out.VisitorChains, c)
		}
	}
	n.mu.Unlock()
	n.st.SetProto(kShares, out)
}

func (n *Machine) loadShares() {
	in := &relayv1.MachineShares{}
	if ok, _ := n.st.GetProto(kShares, in); !ok {
		return
	}
	for _, c := range in.VisitorChains {
		if vt := n.visitorTrustLocked(identity.ChainOwner(c)); vt != nil {
			vt.AcceptRootChain(c)
		}
	}
	shares := map[string]*identityv1.Share{}
	for _, ss := range in.Shares {
		if sh, err := n.trust.VerifyShare(ss, time.Now()); err == nil && identity.ShareSupported(sh) == nil {
			shares[sh.ShareId] = sh
			n.sharesSigned = append(n.sharesSigned, ss)
			// The highest version seen of it, which a replay of an older one must not undercut.
			if v, err := n.st.SeeGrantVersion(shareSeenKey(sh.ShareId), sh.Version); err == nil {
				n.grantSeen[shareSeenKey(sh.ShareId)] = v
			}
		}
	}
	n.shares = shares
	n.lastCollaborators = n.collaboratingLocked()
	n.validShareIDs = n.validSharesLocked()
	if b, _ := n.st.Get(kShareSeen); len(b) > 0 {
		json.Unmarshal(b, &n.shareSeen)
	}
}

// visitorStatus is what a visitor learns of the machine: what it is called,
// what kind of computer it is, which Hermesh it runs and where its direct
// doors are. Nothing of its agents, sessions or health.
func (n *Machine) visitorStatus() *machinev1.MachineStatus {
	kind, _ := hostDevice()
	st := &machinev1.MachineStatus{Name: n.Name(), ProtocolVersion: transport.ProtocolVersion, Version: Version, DeviceKind: kind}
	// The direct doors let a visitor in as the relay does, so someone on the
	// same office network need not go round through the relay.
	st.DirectAddrs, st.DirectQuicAddrs = n.directStatusAddrs()
	return st
}

// visitorProjects names the projects of the sessions shared with a visitor:
// their ids alone, as each session's own record already gives it. No path,
// description, repository or count.
func (n *Machine) visitorProjects(ctx context.Context, p *Principal) *machinev1.ListProjectsResponse {
	out := &machinev1.ListProjectsResponse{}
	seen := map[string]bool{}
	for _, id := range slices.Sorted(maps.Keys(p.visitorSessions())) {
		s, err := n.GetSessionFor(ctx, p, id)
		if err != nil || seen[s.ProjectId] {
			continue
		}
		seen[s.ProjectId] = true
		out.Projects = append(out.Projects, &machinev1.Project{ProjectId: s.ProjectId})
	}
	slices.SortFunc(out.Projects, func(a, b *machinev1.Project) int { return cmp.Compare(a.ProjectId, b.ProjectId) })
	return out
}

// workSeqFor is the change count of the work figures, which a visitor has no part in.
func (n *Machine) workSeqFor(p *Principal) int64 {
	if p.Kind == PrincipalVisitor {
		return 0
	}
	return n.st.WorkSeq()
}

// kShareSeen: when each person last had each shared session open, as JSON
// {"<share id>": unix seconds}.
const kShareSeen = "share_seen"

// visitorLeft records that the visitor of p stopped watching a session now.
func (n *Machine) visitorLeft(p *Principal, sessionID string) {
	n.mu.Lock()
	var ids []string
	for _, sh := range n.shares {
		if sh.GetPersonOwnerId() == p.Share.GetPersonOwnerId() && sh.GetSessionId() == sessionID {
			ids = append(ids, sh.ShareId)
		}
	}
	if p.Share.GetSessionId() == sessionID && !slices.Contains(ids, p.Share.GetShareId()) {
		ids = append(ids, p.Share.GetShareId())
	}
	if n.shareSeen == nil {
		n.shareSeen = map[string]int64{}
	}
	for _, id := range ids {
		n.shareSeen[id] = time.Now().Unix()
	}
	// Shares that are gone are forgotten with it.
	for id := range n.shareSeen {
		if n.shares[id] == nil && !slices.Contains(ids, id) {
			delete(n.shareSeen, id)
		}
	}
	b, _ := json.Marshal(n.shareSeen)
	n.mu.Unlock()
	n.st.Set(kShareSeen, b)
	n.changes().kick()
}

// presenceFor is who p's shared sessions are shared with and who has each
// open now (docs/collaboration.md §3.4): for the owner's devices every
// shared session, for a visitor those shared with them, for an agent none.
// A person is online while one of their devices holds an event stream of
// the session; the owner likewise.
func (n *Machine) presenceFor(p *Principal) *machinev1.SessionPresenceList {
	out := &machinev1.SessionPresenceList{}
	if n.sessions == nil || p.Kind == PrincipalClient {
		return out
	}
	mine := p.visitorSessions()
	n.mu.Lock()
	by := map[string]*machinev1.SessionPresence{}
	for _, sh := range n.shares {
		id := sh.GetSessionId()
		if n.shareProblemLocked(sh) != nil || (p.Kind == PrincipalVisitor && mine[id] == identityv1.ShareRole_SHARE_ROLE_UNSPECIFIED) {
			continue
		}
		sp := by[id]
		if sp == nil {
			sp = &machinev1.SessionPresence{SessionId: id}
			by[id] = sp
			out.Sessions = append(out.Sessions, sp)
		}
		v := &machinev1.SessionViewer{OwnerId: sh.GetPersonOwnerId(), Label: sh.GetGranteeLabel(), Role: sh.GetRole()}
		if p.Kind == PrincipalOwner {
			v.ShareId = sh.ShareId
			if at := n.shareSeen[sh.ShareId]; at != 0 {
				v.LastSeen = timestamppb.New(time.Unix(at, 0))
			}
		}
		sp.Viewers = append(sp.Viewers, v)
	}
	n.mu.Unlock()
	for _, sp := range out.Sessions {
		owner, people := n.sessions.Viewers(sp.SessionId)
		sp.OwnerOnline = owner
		for _, v := range sp.Viewers {
			if v.Online = slices.Contains(people, v.OwnerId); v.Online {
				v.LastSeen = nil
			}
		}
		slices.SortFunc(sp.Viewers, func(a, b *machinev1.SessionViewer) int {
			return cmp.Or(cmp.Compare(a.OwnerId, b.OwnerId), cmp.Compare(a.ShareId, b.ShareId))
		})
	}
	slices.SortFunc(out.Sessions, func(a, b *machinev1.SessionPresence) int { return cmp.Compare(a.SessionId, b.SessionId) })
	return out
}
