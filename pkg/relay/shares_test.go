package relay_test

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1/machinev1connect"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1/relayv1connect"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/relay"
	"github.com/hermeshai/hermesh/pkg/relay/relaytest"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// world is a relay of many owners with sharing.
type world struct {
	t    *testing.T
	st   *relaytest.Backend
	rs   *relay.Server
	url  string
	name map[string]string // each owner's account name

	mu     sync.Mutex
	email  map[string]string // each owner's account address
	mails  []relay.ShareInviteMail
	refuse map[string]bool // addresses that refuse invites
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, st: relaytest.New(), name: map[string]string{}, email: map[string]string{}, refuse: map[string]bool{}}
	rs, err := relay.New(relay.Config{Backend: w.st, Hosted: true,
		AccountName:     func(id string) string { return w.name[id] },
		AccountAvatar:   func(id string) string { return "https://avatars.test/" + id },
		AccountHint:     func(id string) string { return "x***@example.com" },
		AccountProvider: func(string) string { return "github" },
		AccountEmail: func(id string) string {
			w.mu.Lock()
			defer w.mu.Unlock()
			return w.email[id]
		},
		OwnerByEmail: func(email string) string {
			w.mu.Lock()
			defer w.mu.Unlock()
			for id, e := range w.email {
				if strings.EqualFold(e, email) {
					return id
				}
			}
			return ""
		},
		MailShareInvite: func(_ context.Context, m relay.ShareInviteMail) (bool, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if m.To == "broken@example.com" {
				return false, connect.NewError(connect.CodeUnavailable, errors.New("invites by email are paused"))
			}
			if w.refuse[m.To] {
				return false, nil
			}
			w.mails = append(w.mails, m)
			return true, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rs.Close() })
	srv := httptest.NewServer(rs.Handler())
	t.Cleanup(srv.Close)
	w.rs, w.url = rs, srv.URL
	return w
}

// person is an owner at the relay, with one trusted device connected to it.
type person struct {
	w       *world
	root    *identity.SoftwareKey
	ownerID string
	chain   *identityv1.RootChain
	*device
	// stopMachine stops the machine newMachine made last.
	stopMachine func()
}

// device is a trusted device and its connection to the relay.
type device struct {
	key   *identity.SoftwareKey
	cert  *identityv1.Signed
	conn  *transport.RelayConn
	owner relayv1connect.OwnerControlServiceClient
}

func (w *world) sign(m proto.Message, k identity.Signer) *identityv1.Signed {
	w.t.Helper()
	s, err := identity.Sign(m, k)
	if err != nil {
		w.t.Fatal(err)
	}
	return s
}

func (w *world) newPerson(name string) *person {
	w.t.Helper()
	root, _ := identity.GenerateKey()
	p := &person{w: w, root: root, ownerID: identity.OwnerID(identity.MarshalPublicKey(root.Public())), chain: &identityv1.RootChain{}}
	p.extend(root)
	if _, err := w.rs.RegisterOwner(p.chain); err != nil {
		w.t.Fatal(err)
	}
	w.name[p.ownerID] = name
	p.device = p.newDevice(root)
	return p
}

// extend appends the next root cert, listing devices.
func (p *person) extend(devices ...*identity.SoftwareKey) {
	rc := &identityv1.RootCert{OwnerId: p.ownerID, Version: uint64(len(p.chain.Certs) + 1), IssuedAt: timestamppb.Now()}
	for _, d := range devices {
		rc.RootKeys = append(rc.RootKeys, &identityv1.RootKey{PublicKey: identity.MarshalPublicKey(d.Public()), Platform: "macos"})
	}
	p.chain = &identityv1.RootChain{Certs: append(slices.Clone(p.chain.Certs), p.w.sign(rc, p.root))}
}

func (p *person) creds(d *device) *identityv1.Credentials {
	return &identityv1.Credentials{RootChain: p.chain, Subject: &identityv1.Credentials_DeviceCert{DeviceCert: d.cert}}
}

// newDevice is a device whose cert the root key signer signed, connected to the relay.
func (p *person) newDevice(signer *identity.SoftwareKey) *device {
	t := p.w.t
	t.Helper()
	k, _ := identity.GenerateKey()
	d := &device{key: k, cert: p.w.sign(&identityv1.OwnerDeviceCert{OwnerId: p.ownerID, DevicePublicKey: identity.MarshalPublicKey(k.Public()), IssuedAt: timestamppb.Now()}, signer)}
	conn, err := (&transport.Dialer{RelayURL: p.w.url, Role: relayv1.Role_ROLE_OWNER, Key: k, Credentials: func() *identityv1.Credentials { return p.creds(d) }}).Dial(bg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	hc, err := conn.Control()
	if err != nil {
		t.Fatal(err)
	}
	d.conn, d.owner = conn, relayv1connect.NewOwnerControlServiceClient(hc, "http://relay")
	return d
}

// newMachine is a real machine of p's, connected to the relay.
func (p *person) newMachine() *machine.Machine {
	t := p.w.t
	t.Helper()
	m, err := machine.Open(machine.Config{DataDir: filepath.Join(t.TempDir(), "machine"), WorkspaceMode: "none"})
	if err != nil {
		t.Fatal(err)
	}
	cert := p.w.sign(&identityv1.MachineCert{OwnerId: p.ownerID, MachineId: m.MachineID(), MachinePublicKey: m.PublicKeySPKI(), IssuedAt: timestamppb.Now()}, p.root)
	if err := p.w.st.PutMachineCert(p.ownerID, m.MachineID(), cert); err != nil {
		t.Fatal(err)
	}
	if err := m.Install(p.ownerID, p.w.url, p.chain, cert); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(bg)
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }()
	p.stopMachine = sync.OnceFunc(func() { cancel(); <-done; m.Close() })
	t.Cleanup(p.stopMachine)
	p.w.eventually("the machine online", func() bool {
		list, err := p.owner.ListMachines(bg, &relayv1.ListMachinesRequest{})
		return err == nil && slices.ContainsFunc(list.Machines, func(e *relayv1.MachineEntry) bool { return e.Online })
	})
	return m
}

var bg = context.Background()

// offer registers a link of p's.
func (p *person) offer(id string) {
	p.w.t.Helper()
	if _, err := p.owner.OfferShare(bg, &relayv1.OfferShareRequest{OfferId: id}); err != nil {
		p.w.t.Fatal(err)
	}
}

// publishAsked publishes share in answer to a request p makes for it.
func (a *person) publishAsked(p *person, share *identityv1.Signed) error {
	offer := "offer_" + identity.RandomCode(8)
	a.offer(offer)
	if _, err := p.owner.RequestShare(bg, &relayv1.RequestShareRequest{Request: p.request(p.device, a, offer)}); err != nil {
		return err
	}
	_, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{Share: share, OfferId: offer})
	return err
}

func (w *world) eventually(what string, ok func() bool) {
	w.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			w.t.Fatalf("%s: never", what)
		}
	}
}

// share is a's share of a session on machineID with b, signed by a's root key.
func (a *person) share(id string, b *person, machineID, session string, version uint64) *identityv1.Signed {
	return a.w.sign(&identityv1.Share{OwnerId: a.ownerID, ShareId: id, Version: version,
		Grantee: &identityv1.Share_PersonOwnerId{PersonOwnerId: b.ownerID}, GranteeLabel: a.w.name[b.ownerID],
		MachineId: machineID, Resource: &identityv1.Share_SessionId{SessionId: session},
		Role: identityv1.ShareRole_SHARE_ROLE_OBSERVER, NotBefore: timestamppb.Now()}, a.root)
}

// request is b's request for an offer of a's, signed by b's device d.
func (b *person) request(d *device, a *person, offer string) *identityv1.Signed {
	return b.w.sign(&identityv1.ShareRequest{OfferId: offer, SharerOwnerId: a.ownerID, RequesterOwnerId: b.ownerID,
		RequesterChain: b.chain, RequesterDeviceCert: d.cert, Proof: identity.ShareProof([]byte("key"), offer, a.ownerID, b.ownerID), CreatedAt: timestamppb.Now()}, d.key)
}

// visit is what b's device gets of a's machine under a share: the
// machine's answer to GetInfo, end to end.
func (b *person) visit(d *device, a *person, machineID string, share *identityv1.Signed) (*machinev1.GetInfoResponse, error) {
	hc, err := b.connect(d, a, machineID, share)
	if err != nil {
		return nil, err
	}
	defer hc.Close()
	ctx, cancel := context.WithTimeout(bg, 5*time.Second)
	defer cancel()
	return machinev1connect.NewMachineServiceClient(hc, "https://machine").GetInfo(ctx, &machinev1.GetInfoRequest{})
}

// connect is b's device's end-to-end connection to a's machine under a share.
func (b *person) connect(d *device, a *person, machineID string, share *identityv1.Signed) (*transport.H2Client, error) {
	raw, err := d.conn.OpenSharedTunnel(a.ownerID, machineID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(bg, 5*time.Second)
	defer cancel()
	tr := identity.NewTrust(a.ownerID)
	if _, err := tr.AcceptRootChain(a.chain); err != nil {
		return nil, err
	}
	creds := b.creds(d)
	creds.Share = share
	tc, _, err := transport.ClientHandshake(ctx, raw, d.key.CryptoSigner(), func() *identityv1.Credentials { return creds }, tr, machineID)
	if err != nil {
		raw.Close()
		return nil, err
	}
	return transport.NewTunnelClient(tc)
}

func code(err error) connect.Code {
	if err == nil {
		return 0
	}
	return connect.CodeOf(err)
}

// The whole of it through a real relay: a request, the share that answers
// it, what both sides are told, the tunnel, and its end.
func TestShareThroughRelay(t *testing.T) {
	w := newWorld(t)
	a, b, c := w.newPerson("An"), w.newPerson("Zhou"), w.newPerson("Gu")
	m := a.newMachine()
	other := a.newMachine()
	share := a.share("sh1", b, m.MachineID(), "s_one", 1)

	if info, err := a.owner.GetAccount(bg, &relayv1.GetAccountRequest{}); err != nil || info.Name != "An" {
		t.Fatalf("GetAccount = %v, %v", info, err)
	}
	// Without a share the relay opens nothing across owners, whatever the device presents.
	if _, err := b.visit(b.device, a, m.MachineID(), share); err == nil {
		t.Fatal("a tunnel to another owner's machine without a share")
	}

	// What each side's devices are told, as it changes.
	watch := func(p *person) func(what string, ok func(*relayv1.OwnerUpdate) bool) {
		ctx, cancel := context.WithCancel(bg)
		t.Cleanup(cancel)
		st, err := p.owner.WatchOwner(ctx, &relayv1.WatchOwnerRequest{})
		if err != nil {
			t.Fatal(err)
		}
		cur := &relayv1.OwnerUpdate{}
		return func(what string, ok func(*relayv1.OwnerUpdate) bool) {
			t.Helper()
			timer := time.AfterFunc(10*time.Second, cancel)
			defer timer.Stop()
			for cur.Shares == nil || cur.SharedWithMe == nil || !ok(cur) {
				if !st.Receive() {
					t.Fatalf("%s: never (%d shares, %d requests, %d shared with me)", what, len(cur.Shares.GetShares()), len(cur.Shares.GetRequests()), len(cur.SharedWithMe.GetShares()))
				}
				if u := st.Msg(); u.Shares != nil {
					cur.Shares = u.Shares
				}
				if u := st.Msg(); u.SharedWithMe != nil {
					cur.SharedWithMe = u.SharedWithMe
				}
			}
		}
	}
	aSees, bSees := watch(a), watch(b)
	aSees("empty lists", func(u *relayv1.OwnerUpdate) bool { return u.Shares != nil && u.SharedWithMe != nil })

	// b asks with a's link; a is told who asks, by their account.
	a.offer("offer1")
	if _, err := b.owner.RequestShare(bg, &relayv1.RequestShareRequest{Request: b.request(b.device, a, "offer1")}); err != nil {
		t.Fatal(err)
	}
	aSees("the request", func(u *relayv1.OwnerUpdate) bool { return len(u.Shares.Requests) == 1 })
	list, err := a.owner.ListShares(bg, &relayv1.ListSharesRequest{})
	if err != nil || len(list.Requests) != 1 {
		t.Fatalf("ListShares = %v, %v", list, err)
	}
	want := &relayv1.Person{OwnerId: b.ownerID, Name: "Zhou", AvatarUrl: "https://avatars.test/" + b.ownerID, AccountHint: "x***@example.com", Provider: "github"}
	if !proto.Equal(list.Requests[0].Requester, want) {
		t.Fatalf("requester = %v", list.Requests[0].Requester)
	}
	if req, err := identity.VerifyShareRequest(list.Requests[0].Request); err != nil || req.OfferId != "offer1" {
		t.Fatalf("the request as a gets it: %v", err)
	}

	// a answers with the share: the request is gone, b is told, the machine too.
	if _, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{Share: share, OfferId: "offer1"}); err != nil {
		t.Fatal(err)
	}
	aSees("the share", func(u *relayv1.OwnerUpdate) bool { return len(u.Shares.Shares) == 1 && len(u.Shares.Requests) == 0 })
	bSees("the share", func(u *relayv1.OwnerUpdate) bool { return len(u.SharedWithMe.Shares) == 1 })
	with, err := b.owner.ListSharedWithMe(bg, &relayv1.ListSharedWithMeRequest{})
	if err != nil || len(with.Shares) != 1 {
		t.Fatalf("ListSharedWithMe = %v, %v", with, err)
	}
	got := with.Shares[0]
	if !proto.Equal(got.Share, share) || !proto.Equal(got.SharerChain, a.chain) || got.Sharer.Name != "An" || got.Sharer.AccountHint != "" || !got.Online || got.MachineCert == nil {
		t.Fatalf("what b is told = %v", got)
	}
	// With b's own request, which its other devices know the sharer by.
	if req, err := identity.VerifyShareRequest(got.Request); err != nil || req.SharerOwnerId != a.ownerID || req.RequesterOwnerId != b.ownerID {
		t.Fatalf("the request b gets back: %v", err)
	}
	tr := identity.NewTrust(a.ownerID)
	tr.AcceptRootChain(got.SharerChain)
	if mc, _, err := tr.VerifyMachineCert(got.MachineCert); err != nil || mc.MachineId != m.MachineID() {
		t.Fatalf("the machine cert b is given: %v", err)
	}

	// The tunnel: b's device reaches a's machine, and the machine knows it as a visitor.
	w.eventually("the visitor let in", func() bool {
		info, err := b.visit(b.device, a, m.MachineID(), share)
		return err == nil && info.MachineId == m.MachineID()
	})
	// Not a's other machine, not as someone else, not c at all.
	if _, err := b.visit(b.device, a, other.MachineID(), share); err == nil {
		t.Fatal("a tunnel to a machine that is not shared")
	}
	if _, err := c.visit(c.device, a, m.MachineID(), share); err == nil {
		t.Fatal("a tunnel for someone the machine is not shared with")
	}
	// The plain tunnel of an owner's own machines reaches no one else's.
	if raw, err := b.conn.OpenTunnel(m.MachineID()); err == nil {
		raw.SetReadDeadline(time.Now().Add(3 * time.Second))
		if n, _ := raw.Read(make([]byte, 1)); n != 0 {
			t.Fatal("b's own tunnel reached a's machine")
		}
		raw.Close()
	}
	// c shares nothing with b and is told nothing of a.
	if l, err := c.owner.ListSharedWithMe(bg, &relayv1.ListSharedWithMeRequest{}); err != nil || len(l.Shares) != 0 {
		t.Fatalf("c is told %v, %v", l, err)
	}

	// An answer to b's request cannot be a share with someone else.
	a.offer("offer2")
	if _, err := b.owner.RequestShare(bg, &relayv1.RequestShareRequest{Request: b.request(b.device, a, "offer2")}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{Share: a.share("shx", c, m.MachineID(), "s_one", 1), OfferId: "offer2"}); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("a share with c in answer to b: %v", err)
	}
	if _, err := a.owner.DeclineShareRequest(bg, &relayv1.DeclineShareRequestRequest{OfferId: "offer2"}); err != nil {
		t.Fatal(err)
	}

	// A second person on the same session: each learns the other's name, no more.
	if err := a.publishAsked(c, a.share("sh2", c, m.MachineID(), "s_one", 1)); err != nil {
		t.Fatal(err)
	}
	bSees("the other person", func(u *relayv1.OwnerUpdate) bool {
		s := u.SharedWithMe.Shares
		return len(s) == 1 && len(s[0].Others) == 1 && proto.Equal(s[0].Others[0], &relayv1.Person{OwnerId: c.ownerID, Name: "Gu", AvatarUrl: "https://avatars.test/" + c.ownerID})
	})

	// b leaves: gone for both, and the tunnel closes.
	raw, err := b.conn.OpenSharedTunnel(a.ownerID, m.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := b.owner.DropShare(bg, &relayv1.DropShareRequest{SharerOwnerId: a.ownerID, ShareId: "sh1"}); err != nil {
		t.Fatal(err)
	}
	aSees("the share gone", func(u *relayv1.OwnerUpdate) bool { return len(u.Shares.Shares) == 1 })
	bSees("the share gone", func(u *relayv1.OwnerUpdate) bool { return len(u.SharedWithMe.Shares) == 0 })
	raw.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := raw.Read(make([]byte, 1)); err == nil || isTimeout(err) {
		t.Fatalf("the open tunnel after the share ended: %v", err)
	}
	if _, err := b.visit(b.device, a, m.MachineID(), share); err == nil {
		t.Fatal("a tunnel under a share that ended")
	}
	// Publishing it again does not bring it back: the revocation stands.
	if _, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{Share: share}); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("publishing a revoked share: %v", err)
	}
	// b cannot drop a share that is not theirs.
	if _, err := b.owner.DropShare(bg, &relayv1.DropShareRequest{SharerOwnerId: a.ownerID, ShareId: "sh2"}); err != nil {
		t.Fatal(err)
	}
	if l, _ := c.owner.ListSharedWithMe(bg, &relayv1.ListSharedWithMeRequest{}); len(l.GetShares()) != 1 {
		t.Fatal("b dropped c's share")
	}

	// a removes the machine: the shares on it go with it.
	if _, err := a.owner.Revoke(bg, &relayv1.RevokeRequest{Revocations: &identityv1.RevocationList{RevokedMachineIds: []string{m.MachineID()}}}); err != nil {
		t.Fatal(err)
	}
	aSees("no shares", func(u *relayv1.OwnerUpdate) bool { return len(u.Shares.Shares) == 0 })
	if l, _ := c.owner.ListSharedWithMe(bg, &relayv1.ListSharedWithMeRequest{}); len(l.GetShares()) != 0 {
		t.Fatalf("c still has %v", l.Shares)
	}
}

func isTimeout(err error) bool {
	te, ok := err.(interface{ Timeout() bool })
	return ok && te.Timeout()
}

// What the relay refuses to store or pass on.
func TestShareRelayRefuses(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPerson("An"), w.newPerson("Zhou")
	m := a.newMachine()
	stranger := &person{w: w}
	stranger.root, _ = identity.GenerateKey()
	stranger.ownerID = identity.OwnerID(identity.MarshalPublicKey(stranger.root.Public()))

	for name, tc := range map[string]struct {
		share *identityv1.Signed
		want  connect.Code
	}{
		"signed by the other person": {w.sign(&identityv1.Share{OwnerId: a.ownerID, ShareId: "x", Version: 1, Grantee: &identityv1.Share_PersonOwnerId{PersonOwnerId: b.ownerID},
			MachineId: m.MachineID(), Resource: &identityv1.Share_SessionId{SessionId: "s"}, Role: identityv1.ShareRole_SHARE_ROLE_OBSERVER}, b.root), connect.CodeInvalidArgument},
		"signed by a device key": {w.sign(&identityv1.Share{OwnerId: a.ownerID, ShareId: "x", Version: 1, Grantee: &identityv1.Share_PersonOwnerId{PersonOwnerId: b.ownerID},
			MachineId: m.MachineID(), Resource: &identityv1.Share_SessionId{SessionId: "s"}, Role: identityv1.ShareRole_SHARE_ROLE_OBSERVER}, a.key), connect.CodeInvalidArgument},
		"of a machine that is not theirs": {a.share("x", b, "m_someone_elses", "s", 1), connect.CodeFailedPrecondition},
		"with someone not here":           {a.share("x", stranger, m.MachineID(), "s", 1), connect.CodeFailedPrecondition},
	} {
		if _, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{Share: tc.share}); code(err) != tc.want {
			t.Errorf("a share %s: %v", name, err)
		}
	}
	// b cannot publish a share of a's, even one a signed.
	if _, err := b.owner.PublishShare(bg, &relayv1.PublishShareRequest{Share: a.share("x", b, m.MachineID(), "s", 1)}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("a share published by the other person: %v", err)
	}
	if l, _ := a.owner.ListShares(bg, &relayv1.ListSharesRequest{}); len(l.GetShares()) != 0 {
		t.Fatalf("stored: %v", l.Shares)
	}

	// Requests: in someone else's name, for someone not here, with no link.
	c := w.newPerson("Gu")
	if _, err := b.owner.RequestShare(bg, &relayv1.RequestShareRequest{Request: c.request(c.device, a, "o")}); code(err) != connect.CodePermissionDenied {
		t.Errorf("a request in someone else's name: %v", err)
	}
	if _, err := b.owner.RequestShare(bg, &relayv1.RequestShareRequest{Request: b.request(b.device, stranger, "o")}); code(err) != connect.CodeNotFound {
		t.Errorf("a request to someone not here: %v", err)
	}
	if _, err := b.owner.RequestShare(bg, &relayv1.RequestShareRequest{Request: b.request(b.device, a, "never_made")}); code(err) != connect.CodeNotFound {
		t.Errorf("a request with a link a never made: %v", err)
	}
	if _, err := b.owner.LookupShareOffer(bg, &relayv1.LookupShareOfferRequest{SharerOwnerId: a.ownerID, OfferId: "never_made"}); code(err) != connect.CodeNotFound {
		t.Errorf("looking up a link a never made: %v", err)
	}
	// a makes a link: whoever holds it learns a's name and picture, no more.
	a.offer("same")
	got, err := b.owner.LookupShareOffer(bg, &relayv1.LookupShareOfferRequest{SharerOwnerId: a.ownerID, OfferId: "same"})
	if err != nil || !proto.Equal(got.Sharer, &relayv1.Person{OwnerId: a.ownerID, Name: "An", AvatarUrl: "https://avatars.test/" + a.ownerID}) || got.ExpiresAt == nil {
		t.Fatalf("looking up a's link: %v %v", got, err)
	}
	if _, err := a.owner.LookupShareOffer(bg, &relayv1.LookupShareOfferRequest{SharerOwnerId: a.ownerID, OfferId: "same"}); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("a looking up its own link: %v", err)
	}
	// The same offer again takes no second place.
	for range 3 {
		if _, err := b.owner.RequestShare(bg, &relayv1.RequestShareRequest{Request: b.request(b.device, a, "same")}); err != nil {
			t.Fatal(err)
		}
	}
	if l, _ := a.owner.ListShares(bg, &relayv1.ListSharesRequest{}); len(l.GetRequests()) != 1 {
		t.Fatalf("requests waiting: %d", len(l.GetRequests()))
	}
	// One link is one person's: once b asked with it, c can neither look it up nor ask.
	if _, err := c.owner.LookupShareOffer(bg, &relayv1.LookupShareOfferRequest{SharerOwnerId: a.ownerID, OfferId: "same"}); code(err) != connect.CodeNotFound {
		t.Errorf("c looking up a link b asked with: %v", err)
	}
	if _, err := c.owner.RequestShare(bg, &relayv1.RequestShareRequest{Request: c.request(c.device, a, "same")}); code(err) != connect.CodeNotFound {
		t.Errorf("c asking with a link b asked with: %v", err)
	}
	// a declines it: the link is spent.
	if _, err := a.owner.DeclineShareRequest(bg, &relayv1.DeclineShareRequestRequest{OfferId: "same"}); err != nil {
		t.Fatal(err)
	}
	if l, _ := a.owner.ListShares(bg, &relayv1.ListSharesRequest{}); len(l.GetRequests()) != 0 {
		t.Fatalf("requests waiting after declining: %d", len(l.GetRequests()))
	}
	if _, err := b.owner.RequestShare(bg, &relayv1.RequestShareRequest{Request: b.request(b.device, a, "same")}); code(err) != connect.CodeNotFound {
		t.Errorf("asking again with a declined link: %v", err)
	}
	// One owner's lookups and requests are limited by the minute.
	var refused error
	for range 20 {
		if _, err := c.owner.LookupShareOffer(bg, &relayv1.LookupShareOfferRequest{SharerOwnerId: a.ownerID, OfferId: "x"}); code(err) != connect.CodeNotFound {
			refused = err
			break
		}
	}
	if code(refused) != connect.CodeResourceExhausted {
		t.Fatalf("20 lookups in a row: %v", refused)
	}
	// A sharer's links waiting to be used are bounded.
	for i := range 50 {
		a.offer(fmt.Sprintf("of_%d", i))
	}
	if _, err := a.owner.OfferShare(bg, &relayv1.OfferShareRequest{OfferId: "one_too_many"}); code(err) != connect.CodeResourceExhausted {
		t.Fatalf("the 51st link: %v", err)
	}
	if _, err := a.owner.OfferShare(bg, &relayv1.OfferShareRequest{OfferId: ""}); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("a link without an id: %v", err)
	}
}

// Nobody can ask anything of an owner who made no link: such a person is
// never shown a request, nor told anyone's name.
func TestNoRequestWithoutALink(t *testing.T) {
	w := newWorld(t)
	v, x := w.newPerson("Vee"), w.newPerson("Mallory")
	for i := range 5 {
		if _, err := x.owner.RequestShare(bg, &relayv1.RequestShareRequest{Request: x.request(x.device, v, fmt.Sprintf("guess_%d", i))}); code(err) != connect.CodeNotFound {
			t.Fatalf("a request of someone who made no link: %v", err)
		}
	}
	if l, err := v.owner.ListShares(bg, &relayv1.ListSharesRequest{}); err != nil || len(l.Requests) != 0 {
		t.Fatalf("what Vee is shown: %v %v", l, err)
	}
}

// A device its owner removed stops being a visitor: the relay passes the
// longer chain on to the machine, which refuses the device from then on.
func TestShareVisitorChainReachesMachine(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPerson("An"), w.newPerson("Zhou")
	m := a.newMachine()
	share := a.share("sh1", b, m.MachineID(), "s_one", 1)
	if err := a.publishAsked(b, share); err != nil {
		t.Fatal(err)
	}
	// b's second trusted device, with a device key of its own.
	second, _ := identity.GenerateKey()
	b.extend(b.root, second)
	if _, err := b.owner.PublishRootChain(bg, &relayv1.PublishRootChainRequest{RootChain: b.chain}); err != nil {
		t.Fatal(err)
	}
	lost := b.newDevice(second)
	w.eventually("the second device let in", func() bool {
		_, err := b.visit(lost, a, m.MachineID(), share)
		return err == nil
	})

	var open *transport.H2Client
	w.eventually("the first device let in", func() bool {
		var err error
		open, err = b.connect(b.device, a, m.MachineID(), share)
		return err == nil
	})
	defer open.Close()
	info := func() error {
		ctx, cancel := context.WithTimeout(bg, 2*time.Second)
		defer cancel()
		_, err := machinev1connect.NewMachineServiceClient(open, "https://machine").GetInfo(ctx, &machinev1.GetInfoRequest{})
		return err
	}
	if err := info(); err != nil {
		t.Fatal(err)
	}

	// b removes the second device. The relay itself disconnects that
	// device; what shows that the machine got the longer chain is that it
	// closes the connections it had with b's devices, to check each anew.
	b.extend(b.root)
	if _, err := b.owner.PublishRootChain(bg, &relayv1.PublishRootChainRequest{RootChain: b.chain}); err != nil {
		t.Fatal(err)
	}
	w.eventually("the machine closed b's connection", func() bool { return info() != nil })
	if _, err := b.visit(b.device, a, m.MachineID(), share); err != nil {
		t.Fatalf("b's remaining device, anew: %v", err)
	}
	select {
	case <-lost.conn.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the relay kept the removed device connected")
	}
}

// A relay of one owner has no sharing, and says so.
func TestNoSharingOnASelfHostedRelay(t *testing.T) {
	rs, err := relay.New(relay.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	srv := httptest.NewServer(rs.Handler())
	defer srv.Close()
	info, err := relayv1connect.NewRelayPublicServiceClient(srv.Client(), srv.URL).GetInfo(bg, &relayv1.GetInfoRequest{})
	if err != nil || info.Sharing || info.ShareByEmail {
		t.Fatalf("GetInfo = %v, %v", info, err)
	}
	w := newWorld(t)
	if info, err := relayv1connect.NewRelayPublicServiceClient(srv.Client(), w.url).GetInfo(bg, &relayv1.GetInfoRequest{}); err != nil || !info.Sharing {
		t.Fatalf("GetInfo of a relay with sharing = %v, %v", info, err)
	}
}

// A machine that goes offline, and an owner that is forgotten: the other
// side is told, and nothing of the share stays.
func TestShareOwnerGone(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPerson("An"), w.newPerson("Zhou")
	m := a.newMachine()
	share := a.share("sh1", b, m.MachineID(), "s_one", 1)
	if err := a.publishAsked(b, share); err != nil {
		t.Fatal(err)
	}
	shared := func(p *person) []*relayv1.SharedWithMe {
		l, err := p.owner.ListSharedWithMe(bg, &relayv1.ListSharedWithMeRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return l.Shares
	}
	w.eventually("b sees the machine online", func() bool { s := shared(b); return len(s) == 1 && s[0].Online })

	// b is told by its watch, not only when it asks.
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	st, err := b.owner.WatchOwner(ctx, &relayv1.WatchOwnerRequest{})
	if err != nil || !st.Receive() {
		t.Fatalf("WatchOwner: %v", err)
	}
	a.stopMachine()
	timer := time.AfterFunc(10*time.Second, cancel)
	for {
		if !st.Receive() {
			t.Fatalf("b was never told the machine went offline: %v", st.Err())
		}
		if l := st.Msg().SharedWithMe; l != nil && len(l.Shares) == 1 && !l.Shares[0].Online {
			break
		}
	}
	timer.Stop()

	// b is forgotten (its account deleted): a's share with it is revoked.
	w.st.DeleteOwner(b.ownerID)
	w.rs.ForgetOwner(b.ownerID)
	if l, err := a.owner.ListShares(bg, &relayv1.ListSharesRequest{}); err != nil || len(l.Shares) != 0 {
		t.Fatalf("a still shares %v (%v)", l.GetShares(), err)
	}
	rev, _ := w.st.Revocations(a.ownerID)
	if !slices.Contains(rev.RevokedShareIds, "sh1") {
		t.Fatalf("a's revocations = %v", rev)
	}
	select {
	case <-b.conn.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the forgotten owner's device is still connected")
	}

	// a is forgotten: what it shared with c is gone for c.
	c := w.newPerson("Gu")
	if err := a.publishAsked(c, a.share("sh2", c, m.MachineID(), "s_one", 1)); err != nil {
		t.Fatal(err)
	}
	if len(shared(c)) != 1 {
		t.Fatal("c has no share")
	}
	w.st.DeleteOwner(a.ownerID)
	w.rs.ForgetOwner(a.ownerID)
	if s := shared(c); len(s) != 0 {
		t.Fatalf("c still has %v", s)
	}
	if _, err := c.visit(c.device, a, m.MachineID(), share); err == nil {
		t.Fatal("a tunnel to a forgotten owner's machine")
	}
}

// Someone who never asked anything of a is no share of a's to make: a
// learns nothing of them, not even their name, by naming them in one.
func TestShareWithSomeoneWhoNeverAsked(t *testing.T) {
	w := newWorld(t)
	a, v := w.newPerson("An"), w.newPerson("Vee")
	m := a.newMachine()
	_, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{Share: a.share("x", v, m.MachineID(), "s", 1)})
	l, _ := a.owner.ListShares(bg, &relayv1.ListSharesRequest{})
	for _, e := range l.GetShares() {
		if e.Person.GetName() != "" || e.Person.GetAvatarUrl() != "" {
			t.Fatalf("a learned who %s is: %q %q (publish: %v)", v.ownerID, e.Person.GetName(), e.Person.GetAvatarUrl(), err)
		}
	}
	if err == nil {
		t.Fatal("a share with someone who never asked was taken")
	}
}

// A newer version of a share that stands needs no request: its sharer
// changes the role (docs/collaboration-collaborator.md §5.2). Only of a
// share they hold, for the same person, machine and session.
func TestShareChangesWithoutARequest(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPerson("An"), w.newPerson("Zhou")
	m := a.newMachine()
	if err := a.publishAsked(b, a.share("sh1", b, m.MachineID(), "s1", 1)); err != nil {
		t.Fatal(err)
	}
	version := func(v uint64, role identityv1.ShareRole, session string) *identityv1.Signed {
		return w.sign(&identityv1.Share{OwnerId: a.ownerID, ShareId: "sh1", Version: v,
			Grantee: &identityv1.Share_PersonOwnerId{PersonOwnerId: b.ownerID}, GranteeLabel: "Zhou",
			MachineId: m.MachineID(), Resource: &identityv1.Share_SessionId{SessionId: session},
			Role: role, NotBefore: timestamppb.Now()}, a.root)
	}
	collab := identityv1.ShareRole_SHARE_ROLE_COLLABORATOR
	if _, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{Share: version(2, collab, "s1")}); err != nil {
		t.Fatal(err)
	}
	w.eventually("b sees the new role", func() bool {
		l, err := b.owner.ListSharedWithMe(bg, &relayv1.ListSharedWithMeRequest{})
		if err != nil || len(l.Shares) != 1 {
			return false
		}
		sh := &identityv1.Share{}
		return identity.Unverified(l.Shares[0].Share, sh) == nil && sh.Version == 2 && sh.Role == collab
	})
	for name, tc := range map[string]struct {
		share *identityv1.Signed
		want  connect.Code
	}{
		"not newer":            {version(2, identityv1.ShareRole_SHARE_ROLE_OBSERVER, "s1"), connect.CodeFailedPrecondition},
		"of another session":   {version(3, collab, "s2"), connect.CodeInvalidArgument},
		"of no share it holds": {a.share("sh9", b, m.MachineID(), "s1", 2), connect.CodeFailedPrecondition},
	} {
		if _, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{Share: tc.share}); code(err) != tc.want {
			t.Errorf("a change %s: %v", name, err)
		}
	}
}
