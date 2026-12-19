package relay

import (
	"context"
	"errors"
	"net"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1/relayv1connect"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/transport"
)

type memClusterBackend struct {
	mu          sync.Mutex
	chains      map[string]*identityv1.RootChain
	revocations map[string]*identityv1.RevocationList
	machines    map[string]map[string]*identityv1.Signed
	versions    map[string]uint64
	shares      map[string]StoredShare
	shareParsed map[string]*identityv1.Share
	offers      map[string]*ShareOffer
	credit      map[string]int
}

func newMemClusterBackend() *memClusterBackend {
	return &memClusterBackend{
		chains:      map[string]*identityv1.RootChain{},
		revocations: map[string]*identityv1.RevocationList{},
		machines:    map[string]map[string]*identityv1.Signed{},
		versions:    map[string]uint64{},
		shares:      map[string]StoredShare{},
		shareParsed: map[string]*identityv1.Share{},
		offers:      map[string]*ShareOffer{},
		credit:      map[string]int{},
	}
}

func (b *memClusterBackend) RelayID() (string, error)                          { return "r_cluster_test", nil }
func (b *memClusterBackend) Close() error                                      { return nil }
func (b *memClusterBackend) LogConnection(string, int, string, string, string) {}

func (b *memClusterBackend) RootChain(ownerID string) (*identityv1.RootChain, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.chains[ownerID], nil
}

func (b *memClusterBackend) SetRootChain(ownerID string, c *identityv1.RootChain) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.chains[ownerID] = proto.Clone(c).(*identityv1.RootChain)
	b.versions[ownerID]++
	return nil
}

func (b *memClusterBackend) Revocations(ownerID string) (*identityv1.RevocationList, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if r := b.revocations[ownerID]; r != nil {
		return proto.Clone(r).(*identityv1.RevocationList), nil
	}
	return &identityv1.RevocationList{OwnerId: ownerID}, nil
}

func (b *memClusterBackend) SetRevocations(ownerID string, r *identityv1.RevocationList) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.revocations[ownerID] = proto.Clone(r).(*identityv1.RevocationList)
	b.versions[ownerID]++
	return nil
}

func (b *memClusterBackend) OwnerVersions(ownerIDs []string) (map[string]uint64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]uint64{}
	for _, id := range ownerIDs {
		if _, ok := b.chains[id]; ok {
			out[id] = b.versions[id]
		}
	}
	return out, nil
}

func (b *memClusterBackend) PutMachineCert(ownerID, machineID string, cert *identityv1.Signed) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.machines[ownerID] == nil {
		b.machines[ownerID] = map[string]*identityv1.Signed{}
	}
	b.machines[ownerID][machineID] = cert
	return nil
}

func (b *memClusterBackend) DeleteMachineCert(ownerID, machineID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.machines[ownerID], machineID)
	return nil
}

func (b *memClusterBackend) MachineCerts(ownerID string) (map[string]*identityv1.Signed, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]*identityv1.Signed{}
	for k, v := range b.machines[ownerID] {
		out[k] = v
	}
	return out, nil
}

func (b *memClusterBackend) PutGrant(string, *identityv1.Grant, *identityv1.Signed) error { return nil }
func (b *memClusterBackend) DeleteGrant(string, string) error                             { return nil }
func (b *memClusterBackend) Grants(string) ([]*identityv1.Signed, error)                  { return nil, nil }
func (b *memClusterBackend) GrantForClient(string, string) (*identityv1.Signed, error) {
	return nil, nil
}
func (b *memClusterBackend) PutPairing(*Pairing) error                        { return nil }
func (b *memClusterBackend) GetPairing(string) (*Pairing, error)              { return nil, nil }
func (b *memClusterBackend) ClaimPairing(string, string, string) error        { return nil }
func (b *memClusterBackend) CompletePairing(string, *identityv1.Signed) error { return nil }
func (b *memClusterBackend) PendingPairings(time.Time) (int, error)           { return 0, nil }
func (b *memClusterBackend) OwnerPendingPairings(string, time.Time) ([]string, error) {
	return nil, nil
}
func (b *memClusterBackend) PurgePairings(time.Time) error { return nil }

func (b *memClusterBackend) PutShare(sh *identityv1.Share, signed, request *identityv1.Signed) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	k := sh.OwnerId + "/" + sh.ShareId
	cur := b.shareParsed[k]
	if cur == nil || sh.Version > cur.Version {
		if request == nil {
			request = b.shares[k].Request
		}
		b.shares[k] = StoredShare{Share: signed, Request: request}
		b.shareParsed[k] = sh
	}
	return nil
}

func (b *memClusterBackend) DeleteShare(sharerID, shareID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.shares, sharerID+"/"+shareID)
	delete(b.shareParsed, sharerID+"/"+shareID)
	return nil
}

func (b *memClusterBackend) SharesBy(sharerID string) ([]StoredShare, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []StoredShare
	for k, sh := range b.shareParsed {
		if sh.OwnerId == sharerID {
			out = append(out, b.shares[k])
		}
	}
	return out, nil
}

func (b *memClusterBackend) SharesWith(granteeID string) ([]StoredShare, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []StoredShare
	for k, sh := range b.shareParsed {
		if sh.GetPersonOwnerId() == granteeID {
			out = append(out, b.shares[k])
		}
	}
	return out, nil
}

func (b *memClusterBackend) PutShareOffer(o *ShareOffer) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	cp := *o
	b.offers[o.SharerID+"/"+o.OfferID] = &cp
	return nil
}

func (b *memClusterBackend) AskShareOffer(sharerID, offerID, requesterID string, request *identityv1.Signed, now time.Time) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	o := b.offers[sharerID+"/"+offerID]
	if o == nil || !now.Before(o.ExpiresAt) || o.Closed != "" || (o.RequesterID != "" && o.RequesterID != requesterID) {
		return false, nil
	}
	o.RequesterID, o.Request = requesterID, request
	return true, nil
}

func (b *memClusterBackend) ShareOffers(sharerID string, now time.Time) ([]*ShareOffer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []*ShareOffer
	for _, o := range b.offers {
		if o.SharerID == sharerID && now.Before(o.ExpiresAt) {
			cp := *o
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (b *memClusterBackend) DeleteShareOffer(sharerID, offerID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.offers, sharerID+"/"+offerID)
	return nil
}

func (b *memClusterBackend) CloseShareOffer(sharerID, offerID, why string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if o := b.offers[sharerID+"/"+offerID]; o != nil {
		o.Closed, o.Key, o.RequesterID, o.Request = why, nil, "", nil
	}
	return nil
}

func (b *memClusterBackend) ShareInvitesTo(string, time.Time) ([]*ShareOffer, error) { return nil, nil }
func (b *memClusterBackend) ShareRequestsBy(string, time.Time) ([]*ShareOffer, error) {
	return nil, nil
}
func (b *memClusterBackend) ShareInviteCredit(ownerID string) (int, error) {
	return b.credit[ownerID], nil
}
func (b *memClusterBackend) AddShareInviteCredit(ownerID string) error {
	b.credit[ownerID]++
	return nil
}
func (b *memClusterBackend) DeleteShareOffersOf(string) error { return nil }
func (b *memClusterBackend) PurgeShareOffers(time.Time) error { return nil }

type testClusterBus struct {
	mu         sync.Mutex
	nodes      map[string]ClusterNode
	subs       map[string]map[string]bool
	dropShares bool
	dropAll    bool
}

type testClusterMember struct {
	bus *testClusterBus
	id  string
}

func (m *testClusterMember) Start(n ClusterNode) error {
	m.bus.mu.Lock()
	defer m.bus.mu.Unlock()
	m.bus.nodes[m.id] = n
	return nil
}
func (m *testClusterMember) NodeID() string                      { return m.id }
func (m *testClusterMember) Connected(string, Presence) error    { return nil }
func (m *testClusterMember) Reported(string, Presence) error     { return nil }
func (m *testClusterMember) Disconnected(string, Presence) error { return nil }
func (m *testClusterMember) Presence(string) ([]Presence, map[string]Seen, error) {
	return nil, nil, nil
}
func (m *testClusterMember) Locate(string, string) (*Presence, error) { return nil, nil }
func (m *testClusterMember) OpenTunnel(string, *ClusterTunnel) (net.Conn, error) {
	return nil, errors.New("unused")
}
func (m *testClusterMember) Allow(string, string, int, time.Duration) (bool, error) {
	return false, errors.New("local")
}
func (m *testClusterMember) Subscribe(ownerID string) error {
	m.bus.mu.Lock()
	defer m.bus.mu.Unlock()
	if m.bus.subs[ownerID] == nil {
		m.bus.subs[ownerID] = map[string]bool{}
	}
	m.bus.subs[ownerID][m.id] = true
	return nil
}
func (m *testClusterMember) Unsubscribe(ownerID string) {
	m.bus.mu.Lock()
	defer m.bus.mu.Unlock()
	delete(m.bus.subs[ownerID], m.id)
}
func (m *testClusterMember) Publish(ownerID string, e Event) error {
	m.bus.mu.Lock()
	if m.bus.dropAll || (m.bus.dropShares && e.Kind == EventShares) {
		m.bus.mu.Unlock()
		return nil
	}
	var targets []ClusterNode
	for nid := range m.bus.subs[ownerID] {
		if nid != m.id && m.bus.nodes[nid] != nil {
			targets = append(targets, m.bus.nodes[nid])
		}
	}
	m.bus.mu.Unlock()
	for _, n := range targets {
		go n.Event(ownerID, e)
	}
	return nil
}

func TestClusterVisitorChainRotationPropagatesViaReloadAndCheckTenants(t *testing.T) {
	runScenario := func(t *testing.T, cacheVisitorOnNode2, dropAllEvents bool) {
		t.Helper()
		ctx := context.Background()
		st := newMemClusterBackend()
		bus := &testClusterBus{nodes: map[string]ClusterNode{}, subs: map[string]map[string]bool{}}

		node1, err := New(Config{Backend: st, Hosted: true, Cluster: &testClusterMember{bus: bus, id: "node-1"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { node1.Close() })
		srv1 := httptest.NewServer(node1.Handler())
		t.Cleanup(srv1.Close)

		node2, err := New(Config{Backend: st, Hosted: true, Cluster: &testClusterMember{bus: bus, id: "node-2"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { node2.Close() })
		srv2 := httptest.NewServer(node2.Handler())
		t.Cleanup(srv2.Close)

		mustSign := func(m proto.Message, k identity.Signer) *identityv1.Signed {
			s, err := identity.Sign(m, k)
			if err != nil {
				t.Fatal(err)
			}
			return s
		}

		aRoot, _ := identity.GenerateKey()
		aID := identity.OwnerID(identity.MarshalPublicKey(aRoot.Public()))
		aChain := &identityv1.RootChain{Certs: []*identityv1.Signed{mustSign(&identityv1.RootCert{
			OwnerId:  aID,
			Version:  1,
			IssuedAt: timestamppb.Now(),
			RootKeys: []*identityv1.RootKey{{PublicKey: identity.MarshalPublicKey(aRoot.Public())}},
		}, aRoot)}}
		if _, err := node2.RegisterOwner(aChain); err != nil {
			t.Fatal(err)
		}

		bRoot1, _ := identity.GenerateKey()
		bRoot2, _ := identity.GenerateKey()
		bID := identity.OwnerID(identity.MarshalPublicKey(bRoot1.Public()))
		bCert1 := mustSign(&identityv1.RootCert{
			OwnerId:  bID,
			Version:  1,
			IssuedAt: timestamppb.Now(),
			RootKeys: []*identityv1.RootKey{{PublicKey: identity.MarshalPublicKey(bRoot1.Public())}},
		}, bRoot1)
		bCert2 := mustSign(&identityv1.RootCert{
			OwnerId:  bID,
			Version:  2,
			IssuedAt: timestamppb.Now(),
			RootKeys: []*identityv1.RootKey{
				{PublicKey: identity.MarshalPublicKey(bRoot1.Public())},
				{PublicKey: identity.MarshalPublicKey(bRoot2.Public())},
			},
		}, bRoot1)
		bChainV2 := &identityv1.RootChain{Certs: []*identityv1.Signed{bCert1, bCert2}}
		if _, err := node1.RegisterOwner(bChainV2); err != nil {
			t.Fatal(err)
		}
		if cacheVisitorOnNode2 {
			if _, err := node2.loadTenant(bID); err != nil {
				t.Fatal(err)
			}
		}

		mKey, _ := identity.GenerateKey()
		mID := identity.MachineID(identity.MarshalPublicKey(mKey.Public()))
		mCert := mustSign(&identityv1.MachineCert{
			OwnerId:          aID,
			MachineId:        mID,
			MachinePublicKey: identity.MarshalPublicKey(mKey.Public()),
			IssuedAt:         timestamppb.Now(),
		}, aRoot)
		if err := st.PutMachineCert(aID, mID, mCert); err != nil {
			t.Fatal(err)
		}
		sh := &identityv1.Share{
			OwnerId:   aID,
			ShareId:   "sh_cluster_1",
			Version:   1,
			Grantee:   &identityv1.Share_PersonOwnerId{PersonOwnerId: bID},
			MachineId: mID,
			Resource:  &identityv1.Share_SessionId{SessionId: "s_1"},
			Role:      identityv1.ShareRole_SHARE_ROLE_OBSERVER,
			NotBefore: timestamppb.Now(),
		}
		if err := st.PutShare(sh, mustSign(sh, aRoot), nil); err != nil {
			t.Fatal(err)
		}
		// Refresh sharer A's sharedWith set on node2 now that sh_cluster_1 is stored.
		if aTenant, err := node2.loadTenant(aID); err == nil && aTenant != nil {
			node2.sharesChanged(aTenant)
		}

		mConn, err := (&transport.Dialer{
			RelayURL: srv2.URL,
			Role:     relayv1.Role_ROLE_MACHINE,
			Key:      mKey,
			Credentials: func() *identityv1.Credentials {
				return &identityv1.Credentials{RootChain: aChain, Subject: &identityv1.Credentials_MachineCert{MachineCert: mCert}}
			},
		}).Dial(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { mConn.Close() })
		mHC, err := mConn.Control()
		if err != nil {
			t.Fatal(err)
		}
		wctx, wcancel := context.WithCancel(ctx)
		t.Cleanup(wcancel)
		mStream, err := relayv1connect.NewMachineControlServiceClient(mHC, "http://relay").WatchUpdates(wctx, &relayv1.WatchUpdatesRequest{})
		if err != nil {
			t.Fatal(err)
		}

		var mu sync.Mutex
		maxVisitorChainLen := 0
		go func() {
			for mStream.Receive() {
				if ms := mStream.Msg().GetShares(); ms != nil {
					for _, vc := range ms.GetVisitorChains() {
						mu.Lock()
						if len(vc.Certs) > maxVisitorChainLen {
							maxVisitorChainLen = len(vc.Certs)
						}
						mu.Unlock()
					}
				}
			}
		}()

		waitChainLen := func(want int) {
			t.Helper()
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(15 * time.Millisecond) {
				mu.Lock()
				got := maxVisitorChainLen
				mu.Unlock()
				if got == want {
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("Machine M VisitorChain len = %d, want %d", got, want)
				}
			}
		}
		waitChainLen(2)

		bDevKey, _ := identity.GenerateKey()
		bDevCert := mustSign(&identityv1.OwnerDeviceCert{
			OwnerId:         bID,
			DevicePublicKey: identity.MarshalPublicKey(bDevKey.Public()),
			IssuedAt:        timestamppb.Now(),
		}, bRoot1)
		bConn, err := (&transport.Dialer{
			RelayURL: srv1.URL,
			Role:     relayv1.Role_ROLE_OWNER,
			Key:      bDevKey,
			Credentials: func() *identityv1.Credentials {
				return &identityv1.Credentials{RootChain: bChainV2, Subject: &identityv1.Credentials_DeviceCert{DeviceCert: bDevCert}}
			},
		}).Dial(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { bConn.Close() })
		bHC, err := bConn.Control()
		if err != nil {
			t.Fatal(err)
		}
		bOwnerCtl := relayv1connect.NewOwnerControlServiceClient(bHC, "http://relay")

		bus.mu.Lock()
		bus.dropShares = !dropAllEvents
		bus.dropAll = dropAllEvents
		bus.mu.Unlock()

		bCert3 := mustSign(&identityv1.RootCert{
			OwnerId:  bID,
			Version:  3,
			IssuedAt: timestamppb.Now(),
			RootKeys: []*identityv1.RootKey{{PublicKey: identity.MarshalPublicKey(bRoot1.Public())}},
		}, bRoot1)
		bChainV3 := &identityv1.RootChain{Certs: append(slices.Clone(bChainV2.Certs), bCert3)}
		if _, err := bOwnerCtl.PublishRootChain(ctx, &relayv1.PublishRootChainRequest{RootChain: bChainV3}); err != nil {
			t.Fatal(err)
		}

		if cacheVisitorOnNode2 && !dropAllEvents {
			// EventChain reached node2 -> reload(bTenant) -> visitorChangedLocal(bID) immediately pushes v3!
			waitChainLen(3)
			return
		}

		time.Sleep(50 * time.Millisecond)
		bus.mu.Lock()
		bus.dropShares = false
		bus.dropAll = false
		bus.mu.Unlock()

		// Even when ALL pub/sub packets were lost (or Visitor B was never cached on node2),
		// one checkTenants tick detects B's bumped OwnerVersion via t.sharedWith and pushes v3 VisitorChains.
		node2.checkTenants(time.Now())
		waitChainLen(3)
	}

	t.Run("ReloadPropagatesVisitorChainImmediatelyOnEventChain", func(t *testing.T) {
		runScenario(t, true, false)
	})
	t.Run("CheckTenantsSelfHealsUncachedVisitorAfterDroppedPubSub", func(t *testing.T) {
		runScenario(t, false, true)
	})
	t.Run("CheckTenantsSelfHealsCachedVisitorAfterAllDroppedPubSub", func(t *testing.T) {
		runScenario(t, true, true)
	})
}
