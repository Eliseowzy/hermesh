// Package relaytest has a relay Backend for tests: many owners, kept in
// memory, with what a hosted center's has that the SQLite store of a
// self-hosted relay does not (relay.ShareStore).
package relaytest

import (
	"errors"
	"slices"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/relay"
)

// Backend is a relay.Backend and relay.ShareStore in memory.
type Backend struct {
	mu       sync.Mutex
	owners   map[string]*owner
	pairings map[string]*relay.Pairing
	shares   map[string]*share // by sharer + "/" + share id
	offers   map[string]*relay.ShareOffer
	credit   map[string]int // by sharer: email invites approved
}

type owner struct {
	chain       *identityv1.RootChain
	revocations *identityv1.RevocationList
	machines    map[string]*identityv1.Signed
	grants      map[string]*grant
}

type grant struct {
	g      *identityv1.Grant
	signed *identityv1.Signed
}

type share struct {
	sh              *identityv1.Share
	signed, request *identityv1.Signed
}

var (
	_ relay.Backend    = (*Backend)(nil)
	_ relay.ShareStore = (*Backend)(nil)
)

func New() *Backend {
	return &Backend{owners: map[string]*owner{}, pairings: map[string]*relay.Pairing{}, shares: map[string]*share{}, offers: map[string]*relay.ShareOffer{}, credit: map[string]int{}}
}

func (b *Backend) RelayID() (string, error) { return "r_test", nil }
func (b *Backend) Close() error             { return nil }

func (b *Backend) LogConnection(string, int, string, string, string) {}

// owner is ownerID's records, made on first use (b.mu held).
func (b *Backend) owner(ownerID string) *owner {
	o := b.owners[ownerID]
	if o == nil {
		o = &owner{revocations: &identityv1.RevocationList{OwnerId: ownerID}, machines: map[string]*identityv1.Signed{}, grants: map[string]*grant{}}
		b.owners[ownerID] = o
	}
	return o
}

// DeleteOwner forgets an owner and what is stored under it, as a center
// does for an account that was deleted. Its shares are left to the relay
// (Server.ForgetOwner).
func (b *Backend) DeleteOwner(ownerID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.owners, ownerID)
}

func (b *Backend) RootChain(ownerID string) (*identityv1.RootChain, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if o := b.owners[ownerID]; o != nil {
		return o.chain, nil
	}
	return nil, nil
}

func (b *Backend) SetRootChain(ownerID string, c *identityv1.RootChain) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.owner(ownerID).chain = c
	return nil
}

func (b *Backend) Revocations(ownerID string) (*identityv1.RevocationList, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return proto.Clone(b.owner(ownerID).revocations).(*identityv1.RevocationList), nil
}

func (b *Backend) SetRevocations(ownerID string, r *identityv1.RevocationList) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.owner(ownerID).revocations = proto.Clone(r).(*identityv1.RevocationList)
	return nil
}

func (b *Backend) PutMachineCert(ownerID, machineID string, cert *identityv1.Signed) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.owner(ownerID).machines[machineID] = cert
	return nil
}

func (b *Backend) DeleteMachineCert(ownerID, machineID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.owner(ownerID).machines, machineID)
	return nil
}

func (b *Backend) MachineCerts(ownerID string) (map[string]*identityv1.Signed, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]*identityv1.Signed{}
	for id, c := range b.owner(ownerID).machines {
		out[id] = c
	}
	return out, nil
}

func (b *Backend) PutGrant(ownerID string, g *identityv1.Grant, signed *identityv1.Signed) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	o := b.owner(ownerID)
	if cur := o.grants[g.GrantId]; cur == nil || g.Version > cur.g.Version {
		o.grants[g.GrantId] = &grant{g: g, signed: signed}
	}
	return nil
}

func (b *Backend) DeleteGrant(ownerID, grantID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.owner(ownerID).grants, grantID)
	return nil
}

func (b *Backend) Grants(ownerID string) ([]*identityv1.Signed, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []*identityv1.Signed
	for _, g := range b.owner(ownerID).grants {
		out = append(out, g.signed)
	}
	return out, nil
}

func (b *Backend) GrantForClient(ownerID, clientID string) (*identityv1.Signed, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var best *grant
	for _, g := range b.owner(ownerID).grants {
		if g.g.ClientId == clientID && (best == nil || g.g.Version > best.g.Version) {
			best = g
		}
	}
	if best == nil {
		return nil, nil
	}
	return best.signed, nil
}

func (b *Backend) PutPairing(p *relay.Pairing) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	cp := *p
	b.pairings[p.Code] = &cp
	return nil
}

func (b *Backend) GetPairing(code string) (*relay.Pairing, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p := b.pairings[code]; p != nil {
		cp := *p
		return &cp, nil
	}
	return nil, nil
}

func (b *Backend) ClaimPairing(code, ownerID, accountHint string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.pairings[code]
	if p == nil || (p.OwnerID != "" && p.OwnerID != ownerID) {
		return errors.New("no such pairing request")
	}
	p.OwnerID, p.AccountHint = ownerID, accountHint
	return nil
}

func (b *Backend) CompletePairing(code string, result *identityv1.Signed) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p := b.pairings[code]; p != nil {
		p.Result = result
	}
	return nil
}

func (b *Backend) PendingPairings(now time.Time) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, p := range b.pairings {
		if p.Result == nil && now.Before(p.ExpiresAt) {
			n++
		}
	}
	return n, nil
}

func (b *Backend) OwnerPendingPairings(ownerID string, now time.Time) ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, p := range b.pairings {
		if p.OwnerID == ownerID && p.Result == nil && now.Before(p.ExpiresAt) {
			out = append(out, p.Code)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (b *Backend) PurgePairings(now time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for code, p := range b.pairings {
		if now.After(p.ExpiresAt) {
			delete(b.pairings, code)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// relay.ShareStore

func (b *Backend) PutShare(sh *identityv1.Share, signed, request *identityv1.Signed) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	k := sh.OwnerId + "/" + sh.ShareId
	if cur := b.shares[k]; cur == nil || sh.Version > cur.sh.Version {
		if request == nil && cur != nil {
			request = cur.request
		}
		b.shares[k] = &share{sh: sh, signed: signed, request: request}
	}
	return nil
}

func (b *Backend) DeleteShare(sharerID, shareID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.shares, sharerID+"/"+shareID)
	return nil
}

func (b *Backend) sharesWhere(ok func(*identityv1.Share) bool) []relay.StoredShare {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []relay.StoredShare
	for _, s := range b.shares {
		if ok(s.sh) {
			out = append(out, relay.StoredShare{Share: s.signed, Request: s.request})
		}
	}
	return out
}

func (b *Backend) SharesBy(sharerID string) ([]relay.StoredShare, error) {
	return b.sharesWhere(func(sh *identityv1.Share) bool { return sh.OwnerId == sharerID }), nil
}

func (b *Backend) SharesWith(granteeID string) ([]relay.StoredShare, error) {
	return b.sharesWhere(func(sh *identityv1.Share) bool { return sh.GetPersonOwnerId() == granteeID }), nil
}

func (b *Backend) PutShareOffer(o *relay.ShareOffer) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if k := o.SharerID + "/" + o.OfferID; b.offers[k] == nil {
		cp := *o
		b.offers[k] = &cp
	}
	return nil
}

func (b *Backend) AskShareOffer(sharerID, offerID, requesterID string, request *identityv1.Signed, now time.Time) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	o := b.offers[sharerID+"/"+offerID]
	if o == nil || !now.Before(o.ExpiresAt) || o.Closed != "" || (o.RequesterID != "" && o.RequesterID != requesterID) {
		return false, nil
	}
	o.RequesterID, o.Request = requesterID, request
	return true, nil
}

func (b *Backend) ShareOffers(sharerID string, now time.Time) ([]*relay.ShareOffer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []*relay.ShareOffer
	for _, o := range b.offers {
		if o.SharerID == sharerID && now.Before(o.ExpiresAt) {
			cp := *o
			out = append(out, &cp)
		}
	}
	slices.SortFunc(out, func(x, y *relay.ShareOffer) int { return x.ExpiresAt.Compare(y.ExpiresAt) })
	return out, nil
}

func (b *Backend) CloseShareOffer(sharerID, offerID, why string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if o := b.offers[sharerID+"/"+offerID]; o != nil {
		o.Closed, o.Key, o.RequesterID, o.Request = why, nil, "", nil
	}
	return nil
}

func (b *Backend) ShareInvitesTo(email string, now time.Time) ([]*relay.ShareOffer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []*relay.ShareOffer
	for _, o := range b.offers {
		if o.Email == email && o.Closed == "" && o.RequesterID == "" && now.Before(o.ExpiresAt) {
			cp := *o
			out = append(out, &cp)
		}
	}
	slices.SortFunc(out, func(x, y *relay.ShareOffer) int { return x.ExpiresAt.Compare(y.ExpiresAt) })
	return out, nil
}

func (b *Backend) ShareRequestsBy(requesterID string, now time.Time) ([]*relay.ShareOffer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []*relay.ShareOffer
	for _, o := range b.offers {
		if o.RequesterID == requesterID && o.Closed == "" && now.Before(o.ExpiresAt) {
			cp := *o
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (b *Backend) ShareInviteCredit(ownerID string) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.credit[ownerID], nil
}

func (b *Backend) AddShareInviteCredit(ownerID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.credit[ownerID]++
	return nil
}

func (b *Backend) DeleteShareOffer(sharerID, offerID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.offers, sharerID+"/"+offerID)
	return nil
}

func (b *Backend) DeleteShareOffersOf(ownerID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for k, o := range b.offers {
		if o.SharerID == ownerID || o.RequesterID == ownerID {
			delete(b.offers, k)
		}
	}
	delete(b.credit, ownerID)
	return nil
}

func (b *Backend) PurgeShareOffers(now time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for k, o := range b.offers {
		if !now.Before(o.ExpiresAt) {
			delete(b.offers, k)
		}
	}
	return nil
}

// AddOwner makes an owner known, as a center does once the owner's first
// device linked an account: its root chain, and nothing else.
func (b *Backend) AddOwner(chain *identityv1.RootChain) string {
	id := identity.ChainOwner(chain)
	b.SetRootChain(id, chain)
	return id
}
