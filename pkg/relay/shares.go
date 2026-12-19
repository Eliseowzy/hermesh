package relay

import (
	"bytes"
	"context"
	"fmt"
	"net"
	netmail "net/mail"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// Sharing a session with another person (docs/collaboration.md §4.5).
//
// Peers of different owners never see or reach each other, except under a
// share: a Share one owner signed for another, on one machine. While it
// stands, the other owner's trusted devices get a tunnel to that machine,
// and are told the machine exists. The relay judges neither: the machine
// verifies the share and the visitor end to end, and the visitor the
// machine. What the relay adds is the rendezvous, and telling the machine
// which shares stand and each visitor's root chain as it changes.

// ShareStore keeps what owners share with one another: a Backend that has
// it lets them. A relay of one owner has none.
type ShareStore interface {
	// PutShare stores sh only if its version is newer than the stored one,
	// with the request it answered (nil: the one stored with it stays).
	PutShare(sh *identityv1.Share, signed, request *identityv1.Signed) error
	DeleteShare(sharerID, shareID string) error
	// SharesBy is what an owner shares, SharesWith what is shared with one.
	SharesBy(sharerID string) ([]StoredShare, error)
	SharesWith(granteeID string) ([]StoredShare, error)

	// PutShareOffer stores a new offer, asked with by nobody yet; one of
	// the same sharer and id already there stays as it is.
	PutShareOffer(o *ShareOffer) error
	// AskShareOffer records request as requesterID's, on an unexpired offer,
	// not closed, that nobody else asked with (asking again replaces one's
	// own): false when there is no such offer. In one step, so one offer is
	// one person's.
	AskShareOffer(sharerID, offerID, requesterID string, request *identityv1.Signed, now time.Time) (bool, error)
	// ShareOffers is the unexpired offers of sharerID, closed ones too,
	// oldest first.
	ShareOffers(sharerID string, now time.Time) ([]*ShareOffer, error)
	DeleteShareOffer(sharerID, offerID string) error
	// CloseShareOffer keeps an offer until it expires, but nobody may ask
	// with it any more, and forgets its key and any pending request; why is
	// ShareOfferWithdrawn or ShareOfferRefused.
	CloseShareOffer(sharerID, offerID, why string) error
	// ShareInvitesTo is the unexpired email invites to an address that are
	// neither closed nor asked with, oldest first.
	ShareInvitesTo(email string, now time.Time) ([]*ShareOffer, error)
	// ShareRequestsBy is the unexpired offers requesterID asked with that
	// are not closed.
	ShareRequestsBy(requesterID string, now time.Time) ([]*ShareOffer, error)
	// ShareInviteCredit is how many email invites of an owner's it approved,
	// ever; AddShareInviteCredit counts one more.
	ShareInviteCredit(ownerID string) (int, error)
	AddShareInviteCredit(ownerID string) error
	// DeleteShareOffersOf deletes the offers an owner made or asked with,
	// and its credit.
	DeleteShareOffersOf(ownerID string) error
	PurgeShareOffers(now time.Time) error
}

// StoredShare is a signed Share, and the signed ShareRequest it answered
// (nil for none).
type StoredShare struct {
	Share, Request *identityv1.Signed
}

// ShareOffer is an invite link its sharer made, as the relay knows it: by
// its id (the link's key stays on the sharer's device), and, once someone
// asked with it, their request, waiting for the sharer's answer.
type ShareOffer struct {
	SharerID, OfferID string
	ExpiresAt         time.Time
	// RequesterID and Request (the requester's signed
	// identityv1.ShareRequest): "" and nil until someone asks.
	RequesterID string
	Request     *identityv1.Signed
	// Email is the address an invite was emailed to ("" for a link), and
	// Key the link's key, which the email carries (kept while it is open).
	Email string
	Key   []byte
	// Closed is why nobody may ask with it any more ("" while one may).
	Closed string
}

// Why an offer was closed.
const (
	ShareOfferWithdrawn = "withdrawn" // by its sharer
	ShareOfferRefused   = "refused"   // the address refuses invites (not told to the sharer)
)

// ShareInviteMail is an email invite for the center to send: the link is
// its own, made from these.
type ShareInviteMail struct {
	SharerID, OfferID string
	Key               []byte
	To, Locale        string
	ExpiresAt         time.Time
}

const (
	// ShareOfferTTL is how long an invite link is good for.
	ShareOfferTTL = 7 * 24 * time.Hour
	// maxShareOffers bounds the unexpired links of one sharer.
	maxShareOffers = 50
	// shareCallsPerMinute bounds the lookups and requests one owner makes.
	shareCallsPerMinute = 10
	// An owner's email invites that have not been approved yet are bounded,
	// not how many it sends (docs/collaboration.md §4.10.2): first
	// emailInvitesFirst, emailInviteCredit more for each it approved, up to
	// emailInvitesMost. One that is approved stops counting; one pending,
	// withdrawn or refused counts until it is approved or expires.
	emailInvitesFirst = 10
	emailInviteCredit = 2
	emailInvitesMost  = 50
)

func emailInviteQuota(credit int) int {
	return min(emailInvitesFirst+emailInviteCredit*credit, emailInvitesMost)
}

// EventShares: what an owner shares changed, or the root chain of someone
// it shares with.
const EventShares EventKind = "shares"

// visitorTunnel is a tunnel to a machine of another owner, under a share.
type visitorTunnel struct {
	visitor, machine string
	conn             net.Conn
}

func (s *Server) shareStore() ShareStore {
	ss, _ := s.store.(ShareStore)
	return ss
}

// sharesBy is what t's owner shares that still stands.
func (s *Server) sharesBy(t *tenant) ([]*identityv1.Share, []*identityv1.Signed, error) {
	ss := s.shareStore()
	if ss == nil {
		return nil, nil, nil
	}
	all, err := ss.SharesBy(t.ownerID)
	if err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	rev := t.revocations
	s.mu.Unlock()
	var shares []*identityv1.Share
	var signed []*identityv1.Signed
	for _, st := range all {
		sh := &identityv1.Share{}
		if identity.Unverified(st.Share, sh) != nil || sh.OwnerId != t.ownerID || identity.ShareSupported(sh) != nil || identity.ShareRevoked(rev, sh) != nil {
			continue
		}
		if sh.ExpiresAt != nil && time.Now().After(sh.ExpiresAt.AsTime()) {
			continue
		}
		shares, signed = append(shares, sh), append(signed, st.Share)
	}
	return shares, signed, nil
}

// sharedMachine reports whether a share of t's owner with visitorID stands
// on machineID.
func (s *Server) sharedMachine(t *tenant, visitorID, machineID string) bool {
	shares, _, err := s.sharesBy(t)
	if err != nil {
		s.log.Warn("reading an owner's shares", "owner", t.ownerID, "err", err)
		return false
	}
	return slices.ContainsFunc(shares, func(sh *identityv1.Share) bool {
		return sh.GetPersonOwnerId() == visitorID && sh.MachineId == machineID
	})
}

// machineShares is what a machine is told of the shares on it: the shares,
// and the root chain of each person they are with as the relay has it. The
// machine verifies both.
func (s *Server) machineShares(t *tenant, machineID string) *relayv1.MachineShares {
	shares, signed, err := s.sharesBy(t)
	if err != nil {
		s.log.Warn("listing shares for a machine", "owner", t.ownerID, "machine", machineID, "err", err)
		return nil
	}
	out := &relayv1.MachineShares{}
	seen := map[string]bool{}
	for i, sh := range shares {
		if sh.MachineId != machineID {
			continue
		}
		out.Shares = append(out.Shares, signed[i])
		if id := sh.GetPersonOwnerId(); id != "" && !seen[id] {
			seen[id] = true
			if rc, err := s.store.RootChain(id); err == nil && rc != nil {
				out.VisitorChains = append(out.VisitorChains, rc)
			}
		}
	}
	return out
}

func (s *Server) visitorVersionsFor(with map[string]bool) map[string]uint64 {
	vs, ok := s.store.(OwnerVersions)
	if !ok || len(with) == 0 {
		return nil
	}
	ids := make([]string, 0, len(with))
	for id := range with {
		if id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	m, err := vs.OwnerVersions(ids)
	if err != nil {
		return nil
	}
	return m
}

// sharesChanged acts, on this node, on a change to what t's owner shares
// or to a visitor's root chain: its machines here are told, the tunnels of
// shares that are gone close, and its devices' lists are sent again.
func (s *Server) sharesChanged(t *tenant) {
	if s.shareStore() == nil {
		return
	}
	shares, _, err := s.sharesBy(t)
	if err != nil {
		s.log.Warn("reading an owner's shares", "owner", t.ownerID, "err", err)
		return
	}
	with := map[string]bool{}
	for _, sh := range shares {
		with[sh.GetPersonOwnerId()] = true
	}
	vvers := s.visitorVersionsFor(with)
	s.mu.Lock()
	t.sharedWith = with
	t.visitorVersions = vvers
	var ids []string
	for id, set := range t.watchers {
		if len(set) > 0 {
			ids = append(ids, id)
		}
	}
	var stale []*visitorTunnel
	for v := range t.visitors {
		if !slices.ContainsFunc(shares, func(sh *identityv1.Share) bool {
			return sh.GetPersonOwnerId() == v.visitor && sh.MachineId == v.machine
		}) {
			stale = append(stale, v)
		}
	}
	s.wakeOwnerLocked(t)
	s.mu.Unlock()
	for _, v := range stale {
		s.log.Info("closing a visitor's tunnel", "owner", t.ownerID, "visitor", v.visitor, "machine", v.machine)
		v.conn.Close()
	}
	for _, id := range ids {
		ms := s.machineShares(t, id)
		if ms == nil {
			continue
		}
		u := &relayv1.MachineUpdate{Update: &relayv1.MachineUpdate_Shares{Shares: ms}}
		s.mu.Lock()
		for q := range t.watchers[id] {
			q.put(u)
		}
		s.mu.Unlock()
	}
}

// sharesChangedEverywhere is sharesChanged on every node.
func (s *Server) sharesChangedEverywhere(t *tenant) {
	s.sharesChanged(t)
	s.publish(t.ownerID, Event{Kind: EventShares})
}

func (s *Server) sharersWithVisitor(visitorID string) ([]string, []*tenant) {
	seenID := map[string]bool{}
	seenTenant := map[*tenant]bool{}
	var sharerIDs []string
	var localTenants []*tenant
	if ss := s.shareStore(); ss != nil {
		if with, err := ss.SharesWith(visitorID); err != nil {
			s.log.Warn("reading what is shared with an owner", "owner", visitorID, "err", err)
		} else {
			for _, st := range with {
				sh := &identityv1.Share{}
				if identity.Unverified(st.Share, sh) != nil || seenID[sh.OwnerId] {
					continue
				}
				seenID[sh.OwnerId] = true
				sharerIDs = append(sharerIDs, sh.OwnerId)
			}
		}
	}
	s.mu.Lock()
	for _, id := range sharerIDs {
		if t := s.tenants[id]; t != nil && !seenTenant[t] {
			seenTenant[t] = true
			localTenants = append(localTenants, t)
		}
	}
	for id, t := range s.tenants {
		if t.sharedWith[visitorID] {
			if !seenID[id] {
				seenID[id] = true
				sharerIDs = append(sharerIDs, id)
			}
			if !seenTenant[t] {
				seenTenant[t] = true
				localTenants = append(localTenants, t)
			}
		}
	}
	s.mu.Unlock()
	return sharerIDs, localTenants
}

// visitorChangedLocal pushes updated visitor chains to any sharer cached on
// this node without re-publishing EventShares across the cluster.
func (s *Server) visitorChangedLocal(visitorID string) {
	if s.shareStore() == nil {
		return
	}
	_, localTenants := s.sharersWithVisitor(visitorID)
	for _, t := range localTenants {
		s.sharesChanged(t)
	}
}

// visitorChanged tells the machines shared with an owner of that owner's
// longer root chain: a device it removed is no visitor any more.
func (s *Server) visitorChanged(visitorID string) {
	if s.shareStore() == nil {
		return
	}
	sharerIDs, localTenants := s.sharersWithVisitor(visitorID)
	for _, t := range localTenants {
		s.sharesChanged(t)
	}
	for _, id := range sharerIDs {
		s.publish(id, Event{Kind: EventShares})
	}
}

// wakeSharedWith wakes the devices of those t's owner shares with: a
// machine of it came or went.
func (s *Server) wakeSharedWith(t *tenant) {
	s.mu.Lock()
	ids := make([]string, 0, len(t.sharedWith))
	for id := range t.sharedWith {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.wakeOwnerID(id)
	}
}

// sharesOnRemovedMachines is t's shares on the machines cur removes: a
// share goes with its machine.
func (s *Server) sharesOnRemovedMachines(t *tenant, cur *identityv1.RevocationList) []string {
	ss := s.shareStore()
	if ss == nil || len(cur.RevokedMachineIds) == 0 {
		return nil
	}
	all, err := ss.SharesBy(t.ownerID)
	if err != nil {
		return nil
	}
	removed := setOf(cur.RevokedMachineIds)
	var ids []string
	for _, st := range all {
		sh := &identityv1.Share{}
		if identity.Unverified(st.Share, sh) == nil && removed[sh.MachineId] {
			ids = append(ids, sh.ShareId)
		}
	}
	return ids
}

// forgetRevokedShares deletes t's shares that cur revokes, and wakes the
// people they were with, and those the owner still shares with (who saw
// them among the people watching).
func (s *Server) forgetRevokedShares(t *tenant, cur *identityv1.RevocationList) {
	ss := s.shareStore()
	if ss == nil {
		return
	}
	all, err := ss.SharesBy(t.ownerID)
	if err != nil {
		s.log.Warn("reading an owner's shares", "owner", t.ownerID, "err", err)
		return
	}
	gone := false
	for _, st := range all {
		sh := &identityv1.Share{}
		if identity.Unverified(st.Share, sh) != nil || identity.ShareRevoked(cur, sh) == nil {
			continue
		}
		if err := ss.DeleteShare(t.ownerID, sh.ShareId); err != nil {
			s.log.Warn("forgetting a revoked share", "owner", t.ownerID, "share", sh.ShareId, "err", err)
		}
		gone = true
	}
	if gone {
		s.wakeSharedWith(t)
	}
}

// dropShares ends every share an owner had a part in, now that the owner
// is gone (forgotten or erased): those made with it are revoked, by their
// sharers' revocation lists (revoking only lowers permissions); those it
// made, and the requests either way, go with it; and the people concerned
// are told. The store's shares and requests are the relay's to delete: a
// backend that deletes an owner leaves them to this.
func (s *Server) dropShares(ownerID string) {
	ss := s.shareStore()
	if ss == nil {
		return
	}
	with, err := ss.SharesWith(ownerID)
	if err != nil {
		s.log.Warn("reading what is shared with an owner", "owner", ownerID, "err", err)
	}
	bySharer := map[string][]string{}
	for _, st := range with {
		sh := &identityv1.Share{}
		if identity.Unverified(st.Share, sh) == nil {
			bySharer[sh.OwnerId] = append(bySharer[sh.OwnerId], sh.ShareId)
		}
	}
	for sharer, ids := range bySharer {
		if t, err := s.loadTenant(sharer); err == nil && t != nil {
			if err := s.applyRevocations(t, &identityv1.RevocationList{RevokedShareIds: ids}); err != nil {
				s.log.Warn("revoking the shares with a forgotten owner", "owner", sharer, "err", err)
			}
		}
	}
	by, err := ss.SharesBy(ownerID)
	if err != nil {
		s.log.Warn("reading an owner's shares", "owner", ownerID, "err", err)
	}
	told := map[string]bool{}
	for _, st := range by {
		sh := &identityv1.Share{}
		if identity.Unverified(st.Share, sh) != nil {
			continue
		}
		if err := ss.DeleteShare(ownerID, sh.ShareId); err != nil {
			s.log.Warn("forgetting a forgotten owner's share", "owner", ownerID, "share", sh.ShareId, "err", err)
		}
		told[sh.GetPersonOwnerId()] = true
	}
	if err := ss.DeleteShareOffersOf(ownerID); err != nil {
		s.log.Warn("forgetting a forgotten owner's share offers", "owner", ownerID, "err", err)
	}
	for id := range told {
		s.wakeOwnerID(id)
	}
}

// ---------------------------------------------------------------------------
// Tunnels.

// visitorTunnel serves a tunnel a trusted device of one owner asks for to a
// machine of another: only while a share of that machine with its owner
// stands.
func (s *Server) visitorTunnel(p *peer, st net.Conn, sharerID, machineID string) {
	if s.shareStore() == nil {
		return
	}
	t, err := s.loadTenant(sharerID)
	if err != nil || t == nil || !s.sharedMachine(t, p.t.ownerID, machineID) {
		return
	}
	s.mu.Lock()
	machine := t.machines[machineID]
	s.mu.Unlock()
	if machine == nil {
		if s.cluster != nil {
			s.forwardTunnel(st, &ClusterTunnel{OwnerID: sharerID, MachineID: machineID, Role: relayv1.Role_ROLE_VISITOR, SubjectID: p.t.ownerID})
		}
		return
	}
	s.spliceVisitor(t, st, machine, machineID, p.t.ownerID, p.remote)
}

// spliceVisitor splices a visitor's stream with the machine, and keeps it
// to close when the share ends.
func (s *Server) spliceVisitor(t *tenant, st net.Conn, machine *peer, machineID, visitorID, remote string) {
	v := &visitorTunnel{visitor: visitorID, machine: machineID, conn: st}
	s.mu.Lock()
	t.visitors[v] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(t.visitors, v)
		s.mu.Unlock()
	}()
	s.store.LogConnection(t.ownerID, int(relayv1.Role_ROLE_VISITOR), visitorID, remote, "tunnel "+machineID)
	s.spliceToMachine(st, machine, machineID, relayv1.Role_ROLE_VISITOR, visitorID)
}

// ---------------------------------------------------------------------------
// The owner's calls.

// person is how this relay's operator knows an owner.
func (s *Server) person(ownerID string, full bool) *relayv1.Person {
	p := &relayv1.Person{OwnerId: ownerID}
	if s.cfg.AccountName != nil {
		p.Name = s.cfg.AccountName(ownerID)
	}
	if s.cfg.AccountAvatar != nil {
		p.AvatarUrl = s.cfg.AccountAvatar(ownerID)
	}
	if !full {
		return p
	}
	if s.cfg.AccountHint != nil {
		p.AccountHint = s.cfg.AccountHint(ownerID)
	}
	if s.cfg.AccountProvider != nil {
		p.Provider = s.cfg.AccountProvider(ownerID)
	}
	return p
}

var errNoSharing = errf(connect.CodeUnimplemented, "this relay serves one owner: there is nobody to share with")

func (o *ownerControl) OfferShare(ctx context.Context, req *relayv1.OfferShareRequest) (*relayv1.OfferShareResponse, error) {
	s, t := o.s, peerFrom(ctx).t
	ss := s.shareStore()
	if ss == nil {
		return nil, errNoSharing
	}
	if req.OfferId == "" || len(req.OfferId) > 64 {
		return nil, errf(connect.CodeInvalidArgument, "share offer: a bad id")
	}
	now := time.Now()
	ss.PurgeShareOffers(now)
	offers, err := ss.ShareOffers(t.ownerID, now)
	if err != nil {
		return nil, err
	}
	if len(offers) >= maxShareOffers {
		return nil, errf(connect.CodeResourceExhausted, "too many share links are waiting to be used")
	}
	expires := now.Add(ShareOfferTTL)
	if err := ss.PutShareOffer(&ShareOffer{SharerID: t.ownerID, OfferID: req.OfferId, ExpiresAt: expires}); err != nil {
		return nil, err
	}
	return &relayv1.OfferShareResponse{ExpiresAt: timestamppb.New(expires)}, nil
}

var errNoOffer = errf(connect.CodeNotFound, "this link was used by someone else, withdrawn, or has expired; ask for a new one")

// offerFor is the unexpired offer of sharerID that ownerID may ask with:
// nobody else's yet. Nil for none, also for an owner not at this center.
func (s *Server) offerFor(sharerID, offerID, ownerID string) (*ShareOffer, error) {
	offers, err := s.shareStore().ShareOffers(sharerID, time.Now())
	if err != nil {
		return nil, err
	}
	for _, o := range offers {
		if o.OfferID == offerID && o.Closed == "" && (o.RequesterID == "" || o.RequesterID == ownerID) {
			return o, nil
		}
	}
	return nil, nil
}

func (o *ownerControl) LookupShareOffer(ctx context.Context, req *relayv1.LookupShareOfferRequest) (*relayv1.LookupShareOfferResponse, error) {
	s, t := o.s, peerFrom(ctx).t
	if s.shareStore() == nil {
		return nil, errNoSharing
	}
	if !s.shareLimit.Allow(t.ownerID) {
		return nil, errf(connect.CodeResourceExhausted, "too many share links opened; try again in a minute")
	}
	if req.SharerOwnerId == t.ownerID {
		return nil, errf(connect.CodeFailedPrecondition, "this is your own link")
	}
	off, err := s.offerFor(req.SharerOwnerId, req.OfferId, t.ownerID)
	if err != nil {
		return nil, err
	}
	if off == nil {
		return nil, errNoOffer
	}
	return &relayv1.LookupShareOfferResponse{Sharer: s.person(off.SharerID, false), ExpiresAt: timestamppb.New(off.ExpiresAt)}, nil
}

func (o *ownerControl) RequestShare(ctx context.Context, req *relayv1.RequestShareRequest) (*relayv1.RequestShareResponse, error) {
	s, p := o.s, peerFrom(ctx)
	ss := s.shareStore()
	if ss == nil {
		return nil, errNoSharing
	}
	r, err := identity.VerifyShareRequest(req.Request)
	if err != nil {
		return nil, errf(connect.CodeInvalidArgument, err.Error())
	}
	// By the caller, and by the device that is calling.
	if r.RequesterOwnerId != p.t.ownerID || req.Request.SignerKeyId != identity.KeyID(p.subject.PublicKey) {
		return nil, errf(connect.CodePermissionDenied, "share request: not this device's")
	}
	if !s.shareLimit.Allow(p.t.ownerID) {
		return nil, errf(connect.CodeResourceExhausted, "too many share requests; try again in a minute")
	}
	// Only with a link its sharer made, and nobody else asked with.
	ok, err := ss.AskShareOffer(r.SharerOwnerId, r.OfferId, p.t.ownerID, req.Request, time.Now())
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNoOffer
	}
	s.wakeOwnerID(r.SharerOwnerId)
	s.wakeOwnerID(p.t.ownerID) // it waits now
	s.settleOwn(p.t.ownerID, shareThread(r.OfferId, ""))
	go s.notifyShare(r.SharerOwnerId, &sessionv1.Notice{Kind: "share_request", Person: s.person(p.t.ownerID, false).Name, OfferId: r.OfferId})
	return &relayv1.RequestShareResponse{}, nil
}

func (o *ownerControl) PublishShare(ctx context.Context, req *relayv1.PublishShareRequest) (*relayv1.PublishShareResponse, error) {
	s, t := o.s, peerFrom(ctx).t
	ss := s.shareStore()
	if ss == nil {
		return nil, errNoSharing
	}
	if !s.shareLimit.Allow(t.ownerID) {
		return nil, errf(connect.CodeResourceExhausted, "too many share requests; try again in a minute")
	}
	sh, err := t.trust.VerifyShare(req.Share, time.Now())
	if err != nil {
		return nil, errf(connect.CodeInvalidArgument, err.Error())
	}
	if err := identity.ShareSupported(sh); err != nil {
		return nil, errf(connect.CodeInvalidArgument, err.Error())
	}
	s.mu.Lock()
	rev := t.revocations
	s.mu.Unlock()
	if err := identity.ShareRevoked(rev, sh); err != nil {
		return nil, errf(connect.CodeFailedPrecondition, err.Error())
	}
	certs, err := s.store.MachineCerts(t.ownerID)
	if err != nil {
		return nil, err
	}
	if certs[sh.MachineId] == nil {
		return nil, errf(connect.CodeFailedPrecondition, "share: not a machine of this owner")
	}
	with := sh.GetPersonOwnerId()
	if with == "" {
		return nil, errf(connect.CodeInvalidArgument, "share: not with a person")
	}
	// A newer version of a share that stands, say with another role
	// (docs/collaboration-collaborator.md §5.2): with the same person, on
	// the same session, answering no request; the one it answered stays.
	if req.OfferId == "" {
		if err := s.changesShare(ss, t.ownerID, sh); err != nil {
			return nil, err
		}
		if other, err := s.loadTenant(with); err != nil {
			return nil, err
		} else if other == nil {
			return nil, errf(connect.CodeFailedPrecondition, "share: that person is not at this center any more")
		}
		if err := ss.PutShare(sh, req.Share, nil); err != nil {
			return nil, err
		}
		s.sharesChangedEverywhere(t)
		s.wakeSharedWith(t)
		return &relayv1.PublishShareResponse{}, nil
	}
	// Only with the person whose waiting request it answers: naming someone
	// who never asked would tell the sharer their name and picture
	// (ListShares), and their devices take no share without their request.
	// The request is kept with it, for the other person's devices.
	offers, err := ss.ShareOffers(t.ownerID, time.Now())
	if err != nil {
		return nil, err
	}
	var asked *identityv1.Signed
	emailed := false
	for _, o := range offers {
		if o.OfferID == req.OfferId && o.Closed == "" && o.Request != nil {
			if o.RequesterID != with {
				return nil, errf(connect.CodeInvalidArgument, "share: not with the person who asked")
			}
			asked, emailed = o.Request, o.Email != ""
		}
	}
	if asked == nil {
		return nil, errf(connect.CodeFailedPrecondition, "share: answers no request waiting")
	}
	existingShares, err := ss.SharesBy(t.ownerID)
	if err != nil {
		return nil, err
	}
	foundExisting := false
	for _, st := range existingShares {
		held := &identityv1.Share{}
		if identity.Unverified(st.Share, held) != nil || held.ShareId != sh.ShareId {
			continue
		}
		foundExisting = true
		if held.GetPersonOwnerId() != with || held.MachineId != sh.MachineId || held.GetSessionId() != sh.GetSessionId() {
			return nil, errf(connect.CodeInvalidArgument, "share: id already used for another share")
		}
		if sh.Version <= held.Version {
			return nil, errf(connect.CodeInvalidArgument, "share: not newer than the one that stands")
		}
	}
	if !foundExisting && sh.Version != 1 {
		return nil, errf(connect.CodeInvalidArgument, "share: a new share begins at version 1")
	}
	if other, err := s.loadTenant(with); err != nil {
		return nil, err
	} else if other == nil {
		return nil, errf(connect.CodeFailedPrecondition, "share: that person is not at this center any more")
	}
	if err := ss.PutShare(sh, req.Share, asked); err != nil {
		return nil, err
	}
	if err := ss.DeleteShareOffer(t.ownerID, req.OfferId); err != nil {
		return nil, err
	}
	s.settleOwn(t.ownerID, shareThread(req.OfferId, ""))
	if emailed {
		if err := ss.AddShareInviteCredit(t.ownerID); err != nil {
			s.log.Warn("counting an approved email invite", "owner", t.ownerID, "err", err)
		}
	}
	s.sharesChangedEverywhere(t)
	// The person it is with, and those the same session is shared with,
	// who see one another.
	s.wakeSharedWith(t)
	go s.notifyShare(with, &sessionv1.Notice{Kind: "share_ready", Person: s.person(t.ownerID, false).Name, SessionId: sh.GetSessionId()})
	return &relayv1.PublishShareResponse{}, nil
}

// changesShare checks that sh is a newer version of a share sharerID holds
// at the center, with the same person on the same machine and session.
func (s *Server) changesShare(ss ShareStore, sharerID string, sh *identityv1.Share) error {
	all, err := ss.SharesBy(sharerID)
	if err != nil {
		return err
	}
	for _, st := range all {
		held := &identityv1.Share{}
		if identity.Unverified(st.Share, held) != nil || held.ShareId != sh.ShareId {
			continue
		}
		switch {
		case held.GetPersonOwnerId() != sh.GetPersonOwnerId() || held.MachineId != sh.MachineId || held.GetSessionId() != sh.GetSessionId():
			return errf(connect.CodeInvalidArgument, "share: a change keeps its person, machine and session")
		case sh.Version <= held.Version:
			return errf(connect.CodeFailedPrecondition, "share: not newer than the one that stands")
		}
		return nil
	}
	return errf(connect.CodeFailedPrecondition, "share: answers no request waiting")
}

func (o *ownerControl) DeclineShareRequest(ctx context.Context, req *relayv1.DeclineShareRequestRequest) (*relayv1.DeclineShareRequestResponse, error) {
	s, t := o.s, peerFrom(ctx).t
	ss := s.shareStore()
	if ss == nil {
		return nil, errNoSharing
	}
	// An email invite nobody took is withdrawn, and counts until it would
	// have expired: its email is out already.
	offers, err := ss.ShareOffers(t.ownerID, time.Now())
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(offers, func(o *ShareOffer) bool { return o.OfferID == req.OfferId })
	if i >= 0 && offers[i].Email != "" {
		err = ss.CloseShareOffer(t.ownerID, req.OfferId, ShareOfferWithdrawn)
		var wakeEmail string
		if s.cfg.OwnerByEmail != nil {
			wakeEmail = s.cfg.OwnerByEmail(offers[i].Email)
		}
		if wakeEmail != "" {
			defer s.wakeOwnerID(wakeEmail) // it leaves their list
		}
		if offers[i].RequesterID != "" && offers[i].RequesterID != wakeEmail {
			defer s.wakeOwnerID(offers[i].RequesterID) // it waits no more
		}
	} else {
		err = ss.DeleteShareOffer(t.ownerID, req.OfferId)
		if i >= 0 && offers[i].RequesterID != "" {
			defer s.wakeOwnerID(offers[i].RequesterID) // it waits no more
		}
	}
	if err != nil {
		return nil, err
	}
	s.wakeOwnerID(t.ownerID)
	s.settleOwn(t.ownerID, shareThread(req.OfferId, ""))
	return &relayv1.DeclineShareRequestResponse{}, nil
}

func (o *ownerControl) ListShares(ctx context.Context, _ *relayv1.ListSharesRequest) (*relayv1.ListSharesResponse, error) {
	if o.s.shareStore() == nil {
		return nil, errNoSharing
	}
	return o.s.listShares(peerFrom(ctx).t)
}

// listShares is what t's owner shares, and the requests waiting for it.
func (s *Server) listShares(t *tenant) (*relayv1.ListSharesResponse, error) {
	shares, signed, err := s.sharesBy(t)
	if err != nil {
		return nil, err
	}
	out := &relayv1.ListSharesResponse{}
	for i, sh := range shares {
		out.Shares = append(out.Shares, &relayv1.ShareEntry{Share: signed[i], Person: s.person(sh.GetPersonOwnerId(), false)})
	}
	offers, err := s.shareStore().ShareOffers(t.ownerID, time.Now())
	if err != nil {
		return nil, err
	}
	for _, w := range offers {
		if w.Email != "" && w.RequesterID == "" && w.Closed != ShareOfferWithdrawn {
			// Refused ones too: the sharer is not told that the address refuses.
			out.EmailInvites = append(out.EmailInvites, &relayv1.EmailShareInvite{OfferId: w.OfferID, Email: w.Email, ExpiresAt: timestamppb.New(w.ExpiresAt)})
		}
		if w.Request == nil || w.Closed != "" {
			continue
		}
		out.Requests = append(out.Requests, &relayv1.PendingShareRequest{Request: w.Request, Requester: s.person(w.RequesterID, true), ExpiresAt: timestamppb.New(w.ExpiresAt), Email: w.Email})
	}
	// In a set order, so an unchanged list compares equal.
	slices.SortFunc(out.Shares, func(a, b *relayv1.ShareEntry) int { return bytes.Compare(a.Share.GetBody(), b.Share.GetBody()) })
	slices.SortFunc(out.Requests, func(a, b *relayv1.PendingShareRequest) int {
		return bytes.Compare(a.Request.GetBody(), b.Request.GetBody())
	})
	return out, nil
}

func (o *ownerControl) ListSharedWithMe(ctx context.Context, _ *relayv1.ListSharedWithMeRequest) (*relayv1.ListSharedWithMeResponse, error) {
	if o.s.shareStore() == nil {
		return nil, errNoSharing
	}
	return o.s.listSharedWith(peerFrom(ctx).t.ownerID)
}

// listSharedWith is what others share with an owner that still stands.
func (s *Server) listSharedWith(ownerID string) (*relayv1.ListSharedWithMeResponse, error) {
	with, err := s.shareStore().SharesWith(ownerID)
	if err != nil {
		return nil, err
	}
	out := &relayv1.ListSharedWithMeResponse{}
	type sharerLists struct {
		t        *tenant
		shares   []*identityv1.Share
		machines map[string]*relayv1.MachineEntry
	}
	sharers := map[string]*sharerLists{}
	for _, st := range with {
		sg := st.Share
		sh := &identityv1.Share{}
		if identity.Unverified(sg, sh) != nil || sh.GetPersonOwnerId() != ownerID {
			continue
		}
		l := sharers[sh.OwnerId]
		if l == nil {
			l = &sharerLists{machines: map[string]*relayv1.MachineEntry{}}
			sharers[sh.OwnerId] = l
			if l.t, err = s.loadTenant(sh.OwnerId); err != nil {
				return nil, err
			}
			if l.t != nil {
				if l.shares, _, err = s.sharesBy(l.t); err != nil {
					return nil, err
				}
				entries, err := s.machineEntries(l.t, nil, false)
				if err != nil {
					return nil, err
				}
				for _, e := range entries {
					mc := &identityv1.MachineCert{}
					if identity.Unverified(e.MachineCert, mc) == nil {
						l.machines[mc.MachineId] = e
					}
				}
			}
		}
		// Only what its sharer still shares: a revoked one may linger a moment.
		if l.t == nil || !slices.ContainsFunc(l.shares, func(o *identityv1.Share) bool { return o.ShareId == sh.ShareId && o.Version == sh.Version }) {
			continue
		}
		e := &relayv1.SharedWithMe{Share: sg, Request: st.Request, SharerChain: l.t.trust.RootChain(), Sharer: s.person(sh.OwnerId, false)}
		if m := l.machines[sh.MachineId]; m != nil {
			e.MachineCert, e.MachineName, e.Online = m.MachineCert, m.Name, m.Online
		}
		for _, o := range l.shares {
			if id := o.GetPersonOwnerId(); id != ownerID && o.MachineId == sh.MachineId && o.GetSessionId() == sh.GetSessionId() && sh.GetSessionId() != "" &&
				!slices.ContainsFunc(e.Others, func(p *relayv1.Person) bool { return p.OwnerId == id }) {
				e.Others = append(e.Others, s.person(id, false))
			}
		}
		slices.SortFunc(e.Others, func(a, b *relayv1.Person) int { return bytes.Compare([]byte(a.OwnerId), []byte(b.OwnerId)) })
		out.Shares = append(out.Shares, e)
	}
	slices.SortFunc(out.Shares, func(a, b *relayv1.SharedWithMe) int { return bytes.Compare(a.Share.GetBody(), b.Share.GetBody()) })
	asked, err := s.shareStore().ShareRequestsBy(ownerID, time.Now())
	if err != nil {
		return nil, err
	}
	for _, o := range asked {
		out.WaitingOfferIds = append(out.WaitingOfferIds, o.OfferID)
	}
	slices.Sort(out.WaitingOfferIds)
	// Email invites to the owner's own address: the account shows it was
	// theirs when they signed in with it.
	if s.cfg.AccountEmail != nil {
		if email, err := cleanEmail(s.cfg.AccountEmail(ownerID)); err == nil {
			invites, err := s.shareStore().ShareInvitesTo(email, time.Now())
			if err != nil {
				return nil, err
			}
			for _, o := range invites {
				if o.SharerID != ownerID {
					out.EmailInvites = append(out.EmailInvites, &relayv1.EmailInviteForMe{Sharer: s.person(o.SharerID, false), OfferId: o.OfferID, Key: o.Key, ExpiresAt: timestamppb.New(o.ExpiresAt)})
				}
			}
		}
	}
	return out, nil
}

// cleanEmail is an address as invites are kept by: bare and in lower case.
func cleanEmail(s string) (string, error) {
	s = strings.TrimSpace(s)
	a, err := netmail.ParseAddress(s)
	if err != nil || a.Name != "" || a.Address != s || len(s) > 254 {
		return "", errf(connect.CodeInvalidArgument, "not an email address")
	}
	return strings.ToLower(s), nil
}

func (o *ownerControl) InviteShareByEmail(ctx context.Context, req *relayv1.InviteShareByEmailRequest) (*relayv1.InviteShareByEmailResponse, error) {
	s, t := o.s, peerFrom(ctx).t
	ss := s.shareStore()
	if ss == nil || s.cfg.MailShareInvite == nil {
		return nil, errf(connect.CodeUnimplemented, "this relay sends no invites by email; share a link instead")
	}
	if req.OfferId == "" || len(req.OfferId) > 64 || len(req.Key) < 16 || len(req.Key) > 64 {
		return nil, errf(connect.CodeInvalidArgument, "share offer: a bad id or key")
	}
	to, err := cleanEmail(req.Email)
	if err != nil {
		return nil, err
	}
	// No rate: a team lead may invite a dozen at once. The invites waiting
	// bound it, and the center bounds addresses a day.
	if s.cfg.AccountName == nil || s.cfg.AccountName(t.ownerID) == "" {
		return nil, errf(connect.CodeFailedPrecondition, "choose the name others see you by first")
	}
	// The email names its sender by address: a name is anyone's to choose.
	mine := ""
	if s.cfg.AccountEmail != nil {
		mine, _ = cleanEmail(s.cfg.AccountEmail(t.ownerID))
	}
	if mine == "" {
		return nil, errf(connect.CodeFailedPrecondition, "your account has no email address to send invites from")
	}
	if mine == to {
		return nil, errf(connect.CodeInvalidArgument, "this is your own address")
	}
	now := time.Now()
	ss.PurgeShareOffers(now)
	offers, err := ss.ShareOffers(t.ownerID, now)
	if err != nil {
		return nil, err
	}
	waiting := 0
	for _, off := range offers {
		if off.Email == "" {
			continue
		}
		waiting++
		// Not again to the same address; a refused one looks the same.
		if off.Email == to && off.Closed != ShareOfferWithdrawn {
			return &relayv1.InviteShareByEmailResponse{ExpiresAt: timestamppb.New(off.ExpiresAt), Already: true, OfferId: off.OfferID}, nil
		}
	}
	if len(offers) >= maxShareOffers {
		return nil, errf(connect.CodeResourceExhausted, "too many share links are waiting to be used")
	}
	credit, err := ss.ShareInviteCredit(t.ownerID)
	if err != nil {
		return nil, err
	}
	if waiting >= emailInviteQuota(credit) {
		return nil, connect.NewError(connect.CodeResourceExhausted, fmt.Errorf("%d of your email invites are waiting to be taken; send more once they are taken or expire", waiting))
	}
	off := &ShareOffer{SharerID: t.ownerID, OfferID: req.OfferId, ExpiresAt: now.Add(ShareOfferTTL), Email: to, Key: req.Key}
	if err := ss.PutShareOffer(off); err != nil {
		return nil, err
	}
	sent, err := s.cfg.MailShareInvite(ctx, ShareInviteMail{SharerID: t.ownerID, OfferID: off.OfferID, Key: off.Key, To: to, Locale: req.Locale, ExpiresAt: off.ExpiresAt})
	if err != nil {
		ss.DeleteShareOffer(t.ownerID, off.OfferID)
		return nil, err
	}
	if !sent {
		if err := ss.CloseShareOffer(t.ownerID, off.OfferID, ShareOfferRefused); err != nil {
			return nil, err
		}
	} else if s.cfg.OwnerByEmail != nil {
		if id := s.cfg.OwnerByEmail(to); id != "" {
			s.wakeOwnerID(id)
			go s.notifyShare(id, &sessionv1.Notice{Kind: "share_invite", Person: s.person(t.ownerID, false).Name, OfferId: off.OfferID})
		}
	}
	s.wakeOwnerID(t.ownerID)
	return &relayv1.InviteShareByEmailResponse{ExpiresAt: timestamppb.New(off.ExpiresAt), OfferId: off.OfferID}, nil
}

func (o *ownerControl) DropShare(ctx context.Context, req *relayv1.DropShareRequest) (*relayv1.DropShareResponse, error) {
	s, me := o.s, peerFrom(ctx).t.ownerID
	if s.shareStore() == nil {
		return nil, errNoSharing
	}
	t, err := s.loadTenant(req.SharerOwnerId)
	if err != nil {
		return nil, err
	}
	if t != nil {
		shares, _, err := s.sharesBy(t)
		if err != nil {
			return nil, err
		}
		// Only a share with the caller: leaving it lowers nobody else's permissions.
		if slices.ContainsFunc(shares, func(sh *identityv1.Share) bool { return sh.ShareId == req.ShareId && sh.GetPersonOwnerId() == me }) {
			if err := s.applyRevocations(t, &identityv1.RevocationList{RevokedShareIds: []string{req.ShareId}}); err != nil {
				return nil, err
			}
		}
	}
	return &relayv1.DropShareResponse{}, nil
}

func (o *ownerControl) SetAccountName(ctx context.Context, req *relayv1.SetAccountNameRequest) (*relayv1.SetAccountNameResponse, error) {
	if o.s.cfg.SetAccountName == nil {
		return nil, errf(connect.CodeUnimplemented, "this relay has no accounts")
	}
	name, err := o.s.cfg.SetAccountName(peerFrom(ctx).t.ownerID, req.Name)
	if err != nil {
		return nil, err
	}
	return &relayv1.SetAccountNameResponse{Name: name}, nil
}
