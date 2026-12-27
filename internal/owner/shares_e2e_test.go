package owner

import (
	"bytes"
	"context"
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
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/local/v1/localv1connect"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/session/v1/sessionv1connect"
	"github.com/hermeshai/hermesh/internal/kernel"
	kstore "github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/internal/peer"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/relay"
	"github.com/hermeshai/hermesh/pkg/relay/relaytest"
)

// shareLab is a center of many owners, each with devices running the
// owner kernel, driven through the API the apps use.
type shareLab struct {
	t     *testing.T
	st    *relaytest.Backend
	rs    *relay.Server
	url   string
	mu    sync.Mutex
	names map[string]string
	// emails is each account's address; mails the invites the center sent.
	emails map[string]string
	mails  []relay.ShareInviteMail
	// pushes is what the center handed the push service.
	pushes *capturePusher
}

func newShareLab(t *testing.T) *shareLab {
	t.Helper()
	l := &shareLab{t: t, st: relaytest.New(), names: map[string]string{}, emails: map[string]string{}, pushes: &capturePusher{}}
	rs, err := relay.New(relay.Config{Backend: l.st, Hosted: true, Pusher: l.pushes,
		AccountName:   func(id string) string { l.mu.Lock(); defer l.mu.Unlock(); return l.names[id] },
		AccountAvatar: func(id string) string { return "https://avatars.test/" + id },
		SetAccountName: func(id, name string) (string, error) {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.names[id] = strings.TrimSpace(name)
			return l.names[id], nil
		},
		AccountEmail: func(id string) string { l.mu.Lock(); defer l.mu.Unlock(); return l.emails[id] },
		OwnerByEmail: func(email string) string {
			l.mu.Lock()
			defer l.mu.Unlock()
			for id, e := range l.emails {
				if e == email {
					return id
				}
			}
			return ""
		},
		MailShareInvite: func(_ context.Context, m relay.ShareInviteMail) (bool, error) {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.mails = append(l.mails, m)
			return true, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rs.Close() })
	srv := httptest.NewServer(rs.Handler())
	t.Cleanup(srv.Close)
	l.rs, l.url = rs, srv.URL
	return l
}

// labOwner is a person at the center.
type labOwner struct {
	l       *shareLab
	root    *identity.SoftwareKey
	ownerID string
	chain   *identityv1.RootChain
}

// labDevice is one of a person's devices: the owner kernel behind the
// local API, and the sharing state its Watch last sent.
type labDevice struct {
	*labOwner
	d        *Device
	local    localv1connect.LocalServiceClient
	sessions sessionv1connect.SessionServiceClient

	mu      sync.Mutex
	sharing *localv1.Sharing
}

func (l *shareLab) newOwner(name string) *labOwner {
	l.t.Helper()
	root, _ := identity.GenerateKey()
	pub := identity.MarshalPublicKey(root.Public())
	p := &labOwner{l: l, root: root, ownerID: identity.OwnerID(pub)}
	rc, err := identity.Sign(&identityv1.RootCert{OwnerId: p.ownerID, Version: 1, IssuedAt: timestamppb.Now(),
		RootKeys: []*identityv1.RootKey{{PublicKey: pub, Label: "root"}}}, root)
	if err != nil {
		l.t.Fatal(err)
	}
	p.chain = &identityv1.RootChain{Certs: []*identityv1.Signed{rc}}
	if _, err := l.rs.RegisterOwner(p.chain); err != nil {
		l.t.Fatal(err)
	}
	l.mu.Lock()
	l.names[p.ownerID] = name
	l.mu.Unlock()
	return p
}

// newDevice is a device of p's, signed in, with a signer that signs what
// it is asked with p's root key, and watching as an app does.
func (p *labOwner) newDevice() *labDevice {
	t := p.l.t
	t.Helper()
	d, err := Open(Config{DataDir: filepath.Join(t.TempDir(), "device"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	key, _ := identity.GenerateKey()
	cert, err := identity.Sign(&identityv1.OwnerDeviceCert{OwnerId: p.ownerID, DevicePublicKey: identity.MarshalPublicKey(key.Public()), Label: "Mac", IssuedAt: timestamppb.Now()}, p.root)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.owner().saveIdentity(p.ownerID, p.l.url, identity.MarshalPublicKey(p.root.Public()), p.chain, key, cert, ""); err != nil {
		t.Fatal(err)
	}
	asked, stopSigner := d.hub.watch(false)
	go func() {
		for req := range asked {
			if req.CreateRootKey || req.DeleteRootKey || req.Cancel || req.Show {
				continue
			}
			if !bytes.Equal(req.Message, identity.SigningInput(req.Type, req.Body)) {
				d.hub.complete(&localv1.CompleteSigningRequestRequest{RequestId: req.RequestId, Rejected: true})
				continue
			}
			sig, _ := p.root.SignMessage(req.Message)
			d.hub.complete(&localv1.CompleteSigningRequestRequest{RequestId: req.RequestId, Signature: sig})
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() { defer close(ran); d.Run(ctx) }()
	srv := httptest.NewServer(d.LocalHandler())
	ld := &labDevice{labOwner: p, d: d, local: localv1connect.NewLocalServiceClient(srv.Client(), srv.URL), sessions: sessionv1connect.NewSessionServiceClient(srv.Client(), srv.URL)}
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		stream, err := ld.local.Watch(ctx, &localv1.WatchRequest{})
		if err != nil {
			return
		}
		defer stream.Close()
		for stream.Receive() {
			if sh := stream.Msg().Sharing; sh != nil {
				ld.mu.Lock()
				ld.sharing = sh
				ld.mu.Unlock()
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-watched
		srv.Close()
		<-ran
		stopSigner()
		d.Close()
	})
	return ld
}

// state is the sharing state the device's screens hold.
func (d *labDevice) state() *localv1.Sharing {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sharing == nil {
		return &localv1.Sharing{}
	}
	return d.sharing
}

func (l *shareLab) eventually(what string, ok func() bool) {
	l.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			l.t.Fatalf("%s: never", what)
		}
	}
}

// newMachine is a real machine of p's, connected to the center, with two
// sessions; it returns their ids.
func (p *labOwner) newMachine() (m *machine.Machine, shared, private string) {
	m, shared, private, _ = p.newMachineToStop()
	return m, shared, private
}

// newMachineToStop is newMachine, with what stops the machine.
func (p *labOwner) newMachineToStop() (m *machine.Machine, shared, private string, stop func()) {
	t := p.l.t
	t.Helper()
	m, err := machine.Open(machine.Config{DataDir: filepath.Join(t.TempDir(), "machine"), WorkspaceMode: "none"})
	if err != nil {
		t.Fatal(err)
	}
	cert, err := identity.Sign(&identityv1.MachineCert{OwnerId: p.ownerID, MachineId: m.MachineID(), MachinePublicKey: m.PublicKeySPKI(), IssuedAt: timestamppb.Now()}, p.root)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.l.st.PutMachineCert(p.ownerID, m.MachineID(), cert); err != nil {
		t.Fatal(err)
	}
	if err := m.Install(p.ownerID, p.l.url, p.chain, cert); err != nil {
		t.Fatal(err)
	}
	shared = "s_" + kernel.SessionPrefix(m.MachineID()) + "_01jshare0000000000000001"
	private = "s_" + kernel.SessionPrefix(m.MachineID()) + "_01jshare0000000000000002"
	for id, title := range map[string]string{shared: "Shared plan", private: "Private notes"} {
		if _, err := m.Sessions().Store().Mutate(func(tx *kstore.Tx) error {
			if err := tx.PutSession(&sessionv1.Session{SessionId: id, MachineId: m.MachineID(), Title: title,
				Status: sessionv1.SessionStatus_SESSION_STATUS_IDLE, CreatedBy: p.ownerID, CreatedAt: timestamppb.Now(), UpdatedAt: timestamppb.Now()}); err != nil {
				return err
			}
			return tx.PutTurnItem(&sessionv1.TurnItem{SessionId: id, ItemId: "it_1", RunId: "run_1", Seq: 1, Text: "what " + title + " says"})
		}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }()
	stop = sync.OnceFunc(func() { cancel(); <-done; m.Close() })
	t.Cleanup(stop)
	return m, shared, private, stop
}

// share has a share a session with b, by a link, and returns the share's id.
func (l *shareLab) share(a, b *labDevice, machineID, session string) string {
	l.t.Helper()
	bg := context.Background()
	l.ready(a, b)
	inv, err := a.local.CreateShareInvite(bg, &localv1.CreateShareInviteRequest{MachineId: machineID, SessionId: session})
	if err != nil {
		l.t.Fatal(err)
	}
	if _, err := b.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: inv.Link}); err != nil {
		l.t.Fatal(err)
	}
	var offer string
	l.eventually("the request", func() bool {
		for _, r := range a.state().Requests {
			if r.Here && r.SessionId == session {
				offer = r.OfferId
			}
		}
		return offer != ""
	})
	ok, err := a.local.ApproveShareRequest(bg, &localv1.ApproveShareRequestRequest{OfferId: offer})
	if err != nil {
		l.t.Fatal(err)
	}
	return ok.ShareId
}

// One person shares a session with another by a link; the other watches
// it from two devices and can do nothing else; the share ends.
func TestShareSessionBetweenOwners(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")
	m, shared, private := an.newMachine()
	a, b := an.newDevice(), bo.newDevice()
	l.eventually("each knows its name and that the center shares", func() bool {
		return a.state().Available && a.state().AccountName == "An" && b.state().AccountName == "Bo"
	})

	// An makes a link; Bo opens it; An sees who asks and for what, and approves.
	inv, err := a.local.CreateShareInvite(bg, &localv1.CreateShareInviteRequest{MachineId: m.MachineID(), SessionId: shared})
	if err != nil {
		t.Fatal(err)
	}
	// The desktop app words this refusal by its message (apps/desktop/src/renderer/src/skew.ts inviteErrorKey).
	if _, err := a.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: inv.Link}); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "this is your own link") {
		t.Fatalf("opening one's own link: %v", err)
	}
	// The link names nobody: who made it is what the center says.
	if strings.Contains(inv.Link, "name=") {
		t.Fatalf("the link names its maker: %s", inv.Link)
	}
	pre, err := b.local.PreviewShareInvite(bg, &localv1.PreviewShareInviteRequest{Link: inv.Link})
	if err != nil || pre.Sharer.GetName() != "An" || pre.Sharer.GetAvatarUrl() != "https://avatars.test/"+an.ownerID || pre.Sharer.GetOwnerId() != an.ownerID || pre.ExpiresAt == nil {
		t.Fatalf("previewing: %v %v", pre, err)
	}
	acc, err := b.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: inv.Link})
	if err != nil || acc.Sharer.GetName() != "An" {
		t.Fatalf("accepting: %v %v", acc, err)
	}
	l.eventually("Bo sees that it waits for An", func() bool {
		p := b.state().Pending
		return len(p) == 1 && p[0].Sharer.Name == "An" && p[0].Sharer.OwnerId == an.ownerID && p[0].Sharer.AvatarUrl == "https://avatars.test/"+an.ownerID
	})
	// The link is Bo's now: someone else it reaches can do nothing with it.
	cy := l.newOwner("Cy").newDevice()
	l.eventually("Cy ready", func() bool { return cy.state().Available })
	if _, err := cy.local.PreviewShareInvite(bg, &localv1.PreviewShareInviteRequest{Link: inv.Link}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("someone else previewing a link Bo used: %v", err)
	}
	if _, err := cy.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: inv.Link}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("someone else accepting a link Bo used: %v", err)
	}
	l.eventually("An sees Bo's request, for that session", func() bool {
		r := a.state().Requests
		return len(r) == 1 && r[0].Here && r[0].Requester.Name == "Bo" && r[0].Requester.OwnerId == bo.ownerID && r[0].SessionId == shared && r[0].MachineId == m.MachineID()
	})
	offer := a.state().Requests[0].OfferId
	// A second device of An's sees the request but cannot tell whose it is: it does not approve.
	a2 := an.newDevice()
	l.eventually("An's other device sees the request, not made here", func() bool {
		r := a2.state().Requests
		return len(r) == 1 && !r[0].Here && r[0].SessionId == ""
	})
	if _, err := a2.local.ApproveShareRequest(bg, &localv1.ApproveShareRequestRequest{OfferId: offer}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("approving on a device that did not make the link: %v", err)
	}
	ok, err := a.local.ApproveShareRequest(bg, &localv1.ApproveShareRequestRequest{OfferId: offer})
	if err != nil {
		t.Fatal(err)
	}
	shareID := ok.ShareId
	l.eventually("An sees the share, and no request", func() bool {
		s := a.state()
		return len(s.Requests) == 0 && len(s.Shares) == 1 && s.Shares[0].ShareId == shareID && s.Shares[0].Person.Name == "Bo" && s.Shares[0].SessionId == shared
	})

	// Bo sees the session, as the machine has it.
	l.eventually("Bo sees the shared session", func() bool {
		s := b.state()
		return len(s.Pending) == 0 && len(s.SharedWithMe) == 1 && s.SharedWithMe[0].SessionId == shared && s.SharedWithMe[0].Sharer.Name == "An" &&
			s.SharedWithMe[0].Online && s.SharedWithMe[0].Session.GetTitle() == "Shared plan"
	})
	got, err := b.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared})
	if err != nil || len(got.Projection.GetItems()) != 1 || got.Projection.Items[0].Text != "what Shared plan says" {
		t.Fatalf("Bo reads the session: %v %v", got, err)
	}
	// Another device of Bo's, which never saw the link, gets it too.
	b2 := bo.newDevice()
	l.eventually("Bo's other device sees the shared session", func() bool {
		s := b2.state().SharedWithMe
		return len(s) == 1 && s[0].Session.GetTitle() == "Shared plan"
	})
	if _, err := b2.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared}); err != nil {
		t.Fatalf("Bo's other device reads the session: %v", err)
	}

	// It is not one of Bo's sessions, nor its machine one of Bo's machines.
	b.d.owner().flushDirtyProjections(false)
	if b.d.owner().cachedProjectionOnly(shared) == nil {
		t.Fatal("the session read is not kept on Bo's device")
	}
	list, err := b.sessions.ListSessions(bg, &sessionv1.ListSessionsRequest{})
	if err != nil || len(list.Sessions) != 0 {
		t.Fatalf("Bo's own sessions: %v %v", list.GetSessions(), err)
	}
	machines, err := b.local.ListMachines(bg, &localv1.ListMachinesRequest{})
	if err != nil || len(machines.Machines) != 0 {
		t.Fatalf("Bo's own machines: %v %v", machines.GetMachines(), err)
	}

	// Bo can only watch: nothing is sent, changed or kept to send later, and no other session is read.
	denied := func(what string, err error) {
		t.Helper()
		if connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Fatalf("%s: %v", what, err)
		}
	}
	_, err = b.sessions.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{SessionId: shared, CommandId: "c1", Text: "hello"})
	denied("Bo sends a message", err)
	_, err = b.sessions.UpdateSession(bg, &sessionv1.UpdateSessionRequest{SessionId: shared, Title: "mine"})
	denied("Bo renames", err)
	_, err = b.sessions.DeleteSession(bg, &sessionv1.DeleteSessionRequest{SessionId: shared})
	denied("Bo deletes", err)
	_, err = b.sessions.StartSession(bg, &sessionv1.StartSessionRequest{MachineId: m.MachineID(), CommandId: "c2"})
	denied("Bo starts a session on An's machine", err)
	if out, _ := b.sessions.ListOutbox(bg, &sessionv1.ListOutboxRequest{}); len(out.GetEntries()) != 0 {
		t.Fatalf("kept to send later: %v", out.Entries)
	}
	if _, err := b.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: private}); err == nil {
		t.Fatal("Bo reads a session that is not shared")
	}
	if _, err := m.Sessions().Store().Session(shared); err != nil {
		t.Fatalf("the session after Bo's attempts: %v", err)
	}
	if _, err := b.local.CreateShareInvite(bg, &localv1.CreateShareInviteRequest{MachineId: m.MachineID(), SessionId: shared}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("Bo shares An's session on: %v", err)
	}

	// While Bo has the session open, An sees it; when Bo leaves, when it last had.
	sctx, leave := context.WithCancel(bg)
	stream, err := b.sessions.SubscribeSession(sctx, &sessionv1.SubscribeSessionRequest{SessionId: shared})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for stream.Receive() {
		}
	}()
	viewer := func(d *labDevice) *localv1.SessionViewer {
		for _, p := range d.state().Presence {
			if p.SessionId == shared && len(p.Viewers) == 1 {
				return p.Viewers[0]
			}
		}
		return nil
	}
	l.eventually("An sees Bo watching", func() bool {
		v := viewer(a)
		return v != nil && v.Online && v.Person.Name == "Bo" && v.ShareId == shareID
	})
	leave()
	l.eventually("An sees when Bo last watched", func() bool {
		v := viewer(a)
		return v != nil && !v.Online && v.LastSeen != nil
	})

	// An ends the share: Bo loses the session, and what its device kept of it.
	if _, err := a.local.RevokeShare(bg, &localv1.RevokeShareRequest{ShareId: shareID}); err != nil {
		t.Fatal(err)
	}
	l.eventually("the share is gone on every device", func() bool {
		return len(a.state().Shares) == 0 && len(b.state().SharedWithMe) == 0 && len(b2.state().SharedWithMe) == 0 && len(a.state().Presence) == 0
	})
	l.eventually("Bo's device keeps nothing of it", func() bool { return b.d.owner().cachedProjectionOnly(shared) == nil })
	if _, err := b.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared}); err == nil {
		t.Fatal("Bo reads the session after the share ended")
	}
	// The link is spent: opening it again asks nothing of An.
	if _, err := b.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: inv.Link}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("opening a spent link: %v", err)
	}
	if r := a.state().Requests; len(r) != 0 {
		t.Fatalf("requests after a spent link: %v", r)
	}
}

// While the sharer's machine is off, the other person reads what its
// device kept, and still sends nothing: not even to be sent later.
func TestSharedSessionWhileItsMachineIsOff(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")
	m, shared, _, stop := an.newMachineToStop()
	a, b := an.newDevice(), bo.newDevice()
	l.eventually("ready", func() bool { return a.state().AccountName == "An" && b.state().Available })
	l.share(a, b, m.MachineID(), shared)
	l.eventually("Bo sees the shared session", func() bool {
		s := b.state().SharedWithMe
		return len(s) == 1 && s[0].Online && s[0].Session != nil
	})
	if _, err := b.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared}); err != nil {
		t.Fatal(err)
	}
	b.d.owner().flushDirtyProjections(false)
	stop()
	l.eventually("Bo sees the machine is off", func() bool {
		s := b.state().SharedWithMe
		return len(s) == 1 && !s[0].Online
	})
	got, err := b.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared})
	if err != nil || !got.FromCache || len(got.Projection.GetItems()) != 1 {
		t.Fatalf("reading what was kept: %v %v", got, err)
	}
	if _, err := b.sessions.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{SessionId: shared, CommandId: "c1", Text: "hello"}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("Bo sends a message while the machine is off: %v", err)
	}
	if out, _ := b.sessions.ListOutbox(bg, &sessionv1.ListOutboxRequest{}); len(out.GetEntries()) != 0 {
		t.Fatalf("kept to send later: %v", out.Entries)
	}
	// After the device starts again, before the relay answers, the session kept is still not one of Bo's own.
	if list := b.d.owner().cachedSessions(true); len(list) != 0 {
		t.Fatalf("among Bo's own sessions: %v", list)
	}
	fresh := newSharing(b.d.owner())
	if fresh.machineOf(shared) != m.MachineID() || !fresh.isShared(m.MachineID()) {
		t.Fatal("what is shared is not kept across a start")
	}
}

// Whoever asks without the link's key is declined by the device that made the link.
func TestShareRequestWithoutTheLinkIsDeclined(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")
	m, shared, _ := an.newMachine()
	a, b := an.newDevice(), bo.newDevice()
	l.eventually("ready", func() bool { return a.state().AccountName == "An" && b.state().Available })
	inv, err := a.local.CreateShareInvite(bg, &localv1.CreateShareInviteRequest{MachineId: m.MachineID(), SessionId: shared})
	if err != nil {
		t.Fatal(err)
	}
	link, err := ParseShareLink(inv.Link)
	if err != nil {
		t.Fatal(err)
	}
	link.Key = bytes.Repeat([]byte{7}, 32) // the offer's id leaked, not its key
	if _, err := b.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: link.String()}); err != nil {
		t.Fatal(err)
	}
	ctl, _, err := a.d.owner().control(bg)
	if err != nil {
		t.Fatal(err)
	}
	l.eventually("the request is declined, never shown", func() bool {
		list, err := ctl.ListShares(bg, &relayv1.ListSharesRequest{})
		return err == nil && len(list.Requests) == 0 && len(a.state().Requests) == 0
	})
	if _, err := a.local.ApproveShareRequest(bg, &localv1.ApproveShareRequestRequest{OfferId: link.OfferID}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("approving it: %v", err)
	}
	// The link is spent: An makes another.
	if _, err := b.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: inv.Link}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("the spent link: %v", err)
	}
	inv, err = a.local.CreateShareInvite(bg, &localv1.CreateShareInviteRequest{MachineId: m.MachineID(), SessionId: shared})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: inv.Link}); err != nil {
		t.Fatal(err)
	}
	l.eventually("the real request shows", func() bool { r := a.state().Requests; return len(r) == 1 && r[0].Here })
}

// What the relay lists as shared with this owner is believed only as far
// as it checks out.
func TestSharedWithMeIsVerified(t *testing.T) {
	l := newShareLab(t)
	an, bo := l.newOwner("An"), l.newOwner("Bo")
	m, shared, _ := an.newMachine()
	b := bo.newDevice()
	o := b.d.owner()
	sign := func(msg proto.Message, k identity.Signer) *identityv1.Signed {
		t.Helper()
		s, err := identity.Sign(msg, k)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	o.mu.Lock()
	device, deviceCert, trust := o.device, o.deviceCert, o.trust
	o.mu.Unlock()
	certs, _ := l.st.MachineCerts(an.ownerID)
	share := func(session string) *identityv1.Signed {
		return sign(&identityv1.Share{OwnerId: an.ownerID, ShareId: "sh_1", Version: 1, Grantee: &identityv1.Share_PersonOwnerId{PersonOwnerId: bo.ownerID},
			MachineId: m.MachineID(), Resource: &identityv1.Share_SessionId{SessionId: session}, Role: identityv1.ShareRole_SHARE_ROLE_OBSERVER, NotBefore: timestamppb.Now()}, an.root)
	}
	request := func(sharer string, k identity.Signer, cert *identityv1.Signed) *identityv1.Signed {
		return sign(&identityv1.ShareRequest{OfferId: "of_1", SharerOwnerId: sharer, RequesterOwnerId: bo.ownerID, RequesterChain: bo.chain, RequesterDeviceCert: cert, CreatedAt: timestamppb.Now()}, k)
	}
	entry := &relayv1.SharedWithMe{Share: share(shared), Request: request(an.ownerID, device, deviceCert), SharerChain: an.chain, MachineCert: certs[m.MachineID()]}
	if _, _, err := o.shr.verifyShared(entry, bo.ownerID, trust); err != nil {
		t.Fatalf("a share that checks out: %v", err)
	}
	refused := func(what string, change func(e *relayv1.SharedWithMe)) {
		t.Helper()
		e := proto.Clone(entry).(*relayv1.SharedWithMe)
		change(e)
		if _, _, err := o.shr.verifyShared(e, bo.ownerID, trust); err == nil {
			t.Fatalf("%s: believed", what)
		}
	}
	refused("no request of this owner's", func(e *relayv1.SharedWithMe) { e.Request = nil })
	stranger, _ := identity.GenerateKey()
	strangerCert := sign(&identityv1.OwnerDeviceCert{OwnerId: bo.ownerID, DevicePublicKey: identity.MarshalPublicKey(stranger.Public()), IssuedAt: timestamppb.Now()}, stranger)
	refused("a request signed by no device of this owner", func(e *relayv1.SharedWithMe) { e.Request = request(an.ownerID, stranger, strangerCert) })
	// The relay swaps in a sharer of its own making for the one this owner asked.
	eve := l.newOwner("Eve")
	refused("a sharer this owner did not ask", func(e *relayv1.SharedWithMe) { e.Request = request(eve.ownerID, device, deviceCert) })
	refused("a chain that is not the sharer's", func(e *relayv1.SharedWithMe) { e.SharerChain = eve.chain })
	refused("a machine that is not the sharer's", func(e *relayv1.SharedWithMe) { e.MachineCert = nil })
	// A sharer names a session of this owner's own machine, to stand in for it.
	mine, own, _ := bo.newMachine()
	l.eventually("Bo's device lists Bo's machine", func() bool {
		o.mu.Lock()
		defer o.mu.Unlock()
		return slices.ContainsFunc(o.lastMachines, func(x *localv1.Machine) bool { return x.MachineId == mine.MachineID() })
	})
	refused("a share naming this owner's own session", func(e *relayv1.SharedWithMe) { e.Share = share(own) })
}

func TestShareLink(t *testing.T) {
	l := ShareLink{RelayURL: "https://relay.example", OwnerID: "o_abc", OfferID: "of_1", Key: bytes.Repeat([]byte{1}, 32)}
	for _, console := range []string{"", "https://hermesh.example"} {
		l.Console = console
		got, err := ParseShareLink(l.String())
		if err != nil || got.RelayURL != l.RelayURL || got.OwnerID != l.OwnerID || got.OfferID != l.OfferID || !bytes.Equal(got.Key, l.Key) {
			t.Fatalf("%q -> %+v %v", l.String(), got, err)
		}
	}
	if s := l.String(); !strings.HasPrefix(s, "https://hermesh.example/s#") || strings.Contains(strings.SplitN(s, "#", 2)[0], "key") {
		t.Fatalf("the key is not in the fragment alone: %s", s)
	}
	for _, bad := range []string{"", "https://hermesh.example/s", "hermesh://join?relay=x", "https://hermesh.example/s#relay=a&owner=b&offer=c&key=short"} {
		if _, err := ParseShareLink(bad); err == nil {
			t.Fatalf("%q read as a share link", bad)
		}
	}
}

// The other person reaches the shared machine by its direct door, as its
// owner's devices do on the same network, and loses that when the share ends.
func TestSharedMachineReachedDirectly(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")
	m, shared, _ := an.newMachine()
	if st := m.Status(); len(st.DirectAddrs)+len(st.DirectQuicAddrs) == 0 {
		t.Skip("this computer has no address for a direct door")
	}
	a, b := an.newDevice(), bo.newDevice()
	shareID := l.share(a, b, m.MachineID(), shared)
	l.eventually("Bo sees the shared session", func() bool {
		s := b.state().SharedWithMe
		return len(s) == 1 && s[0].Online
	})
	path := func() string {
		c := b.d.owner().liveClient()
		if c == nil {
			return ""
		}
		p, _, alive := c.MachineTunnel(m.MachineID())
		if !alive {
			return ""
		}
		return p
	}
	l.eventually("Bo's device reaches An's machine directly", func() bool { return path() != "" && path() != "relay" })
	if got, err := b.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared}); err != nil || got.Projection.GetItems()[0].Text != "what Shared plan says" {
		t.Fatalf("Bo reads the session directly: %v %v", got, err)
	}

	if _, err := a.local.RevokeShare(bg, &localv1.RevokeShareRequest{ShareId: shareID}); err != nil {
		t.Fatal(err)
	}
	l.eventually("the direct tunnel is cut, and where the machine was forgotten", func() bool {
		return path() == "" && len(b.d.owner().directAddrs(m.MachineID())) == 0
	})
	if _, err := b.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared}); err == nil {
		t.Fatal("Bo reads the session after the share ended")
	}
}

// ready waits until the devices know their center lets them share: a
// link opened before is refused as another server's.
func (l *shareLab) ready(ds ...*labDevice) {
	l.t.Helper()
	l.eventually("the center's sharing known", func() bool {
		return !slices.ContainsFunc(ds, func(d *labDevice) bool { return !d.state().Available })
	})
}

// mailedLink is the link the center put in its last invite to an address.
func (l *shareLab) mailedLink(to string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := len(l.mails) - 1; i >= 0; i-- {
		if m := l.mails[i]; m.To == to {
			return ShareLink{RelayURL: l.url, OwnerID: m.SharerID, OfferID: m.OfferID, Key: m.Key}.String()
		}
	}
	l.t.Fatalf("no invite was mailed to %s", to)
	return ""
}

// An invite by email: someone whose account has the address finds it in
// the app; someone who has the email (forwarded, or another account) takes
// it by its link; either way the sharer sees which address it went to,
// and approves on the device that sent it.
func TestShareByEmail(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo, cy := l.newOwner("An"), l.newOwner("Bo"), l.newOwner("Cy")
	l.mu.Lock()
	l.emails[an.ownerID], l.emails[bo.ownerID], l.emails[cy.ownerID] = "an@example.com", "bo@example.com", "cy.personal@example.com"
	l.mu.Unlock()
	m, shared, _ := an.newMachine()
	a, b, c := an.newDevice(), bo.newDevice(), cy.newDevice()
	l.ready(a, b, c)
	l.eventually("email invites offered", func() bool { return a.state().ByEmail && a.state().AccountEmail == "an@example.com" })

	inv, err := a.local.InviteShareByEmail(bg, &localv1.InviteShareByEmailRequest{MachineId: m.MachineID(), SessionId: shared, Email: "Bo@Example.com", Locale: "zh"})
	if err != nil || inv.Already {
		t.Fatalf("invite: %v %v", inv, err)
	}
	l.eventually("a's invite listed", func() bool {
		e := a.state().EmailInvites
		return len(e) == 1 && e[0].Email == "bo@example.com" && e[0].Here && e[0].SessionId == shared
	})
	if again, err := a.local.InviteShareByEmail(bg, &localv1.InviteShareByEmailRequest{MachineId: m.MachineID(), SessionId: shared, Email: "bo@example.com"}); err != nil || !again.Already {
		t.Fatalf("again: %v %v", again, err)
	}

	// Bo's account has the address: the invite is in Bo's app.
	var link string
	l.eventually("bo's invite", func() bool {
		f := b.state().InvitesForMe
		if len(f) == 1 && f[0].Sharer.GetName() == "An" {
			link = f[0].Link
		}
		return link != ""
	})
	if pv, err := b.local.PreviewShareInvite(bg, &localv1.PreviewShareInviteRequest{Link: link}); err != nil || pv.Sharer.GetName() != "An" {
		t.Fatalf("preview: %v %v", pv, err)
	}
	if _, err := b.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: link}); err != nil {
		t.Fatal(err)
	}
	var offer string
	l.eventually("bo's request, from the email", func() bool {
		for _, r := range a.state().Requests {
			if r.Here && r.Email == "bo@example.com" && r.Requester.GetName() == "Bo" {
				offer = r.OfferId
			}
		}
		return offer != "" && len(a.state().EmailInvites) == 0
	})
	l.eventually("taken, out of bo's invites", func() bool { return len(b.state().InvitesForMe) == 0 })
	if _, err := a.local.ApproveShareRequest(bg, &localv1.ApproveShareRequestRequest{OfferId: offer}); err != nil {
		t.Fatal(err)
	}
	l.eventually("shared with bo", func() bool { return len(b.state().SharedWithMe) == 1 })

	// An address no account has: whoever has the email takes it, under any
	// account, and An sees who did and for which address.
	if _, err := a.local.InviteShareByEmail(bg, &localv1.InviteShareByEmailRequest{MachineId: m.MachineID(), SessionId: shared, Email: "cy@work.example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: l.mailedLink("cy@work.example.com")}); err != nil {
		t.Fatal(err)
	}
	l.eventually("cy's request", func() bool {
		return slices.ContainsFunc(a.state().Requests, func(r *localv1.ShareRequest) bool {
			return r.Here && r.Email == "cy@work.example.com" && r.Requester.GetName() == "Cy"
		})
	})

	// Withdrawn: gone from An's list, and the link no longer opens.
	if _, err := a.local.InviteShareByEmail(bg, &localv1.InviteShareByEmailRequest{MachineId: m.MachineID(), SessionId: shared, Email: "dee@example.com"}); err != nil {
		t.Fatal(err)
	}
	var dee string
	l.eventually("dee's invite", func() bool {
		for _, e := range a.state().EmailInvites {
			if e.Email == "dee@example.com" {
				dee = e.OfferId
			}
		}
		return dee != ""
	})
	if _, err := a.local.DeclineShareRequest(bg, &localv1.DeclineShareRequestRequest{OfferId: dee}); err != nil {
		t.Fatal(err)
	}
	l.eventually("withdrawn", func() bool {
		return !slices.ContainsFunc(a.state().EmailInvites, func(e *localv1.EmailInvite) bool { return e.Email == "dee@example.com" })
	})
	if _, err := c.local.PreviewShareInvite(bg, &localv1.PreviewShareInviteRequest{Link: l.mailedLink("dee@example.com")}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("a withdrawn invite opens: %v", err)
	}
}

// A shared session its owner deletes is shared with nobody: the other
// person loses it, and the machine itself turns away the share.
func TestDeletingASharedSessionEndsItsShare(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")
	m, shared, _ := an.newMachine()
	a, b := an.newDevice(), bo.newDevice()
	l.share(a, b, m.MachineID(), shared)
	l.eventually("Bo sees the shared session", func() bool {
		s := b.state().SharedWithMe
		return len(s) == 1 && s[0].Online && s[0].Session != nil
	})

	// What Bo's device presents to the machine under the share, kept to try again after.
	held := b.d.owner().shr.dial(m.MachineID())
	if held == nil {
		t.Fatal("Bo's device holds no share for the machine")
	}
	addrs := combineDirectAddrs(m.Status().DirectQuicAddrs, m.Status().DirectAddrs)
	direct := func() error {
		d := b.d.owner().dialer()
		d.Shared = func(string) *peer.SharedMachine { return held }
		ctx, cancel := context.WithTimeout(bg, 5*time.Second)
		defer cancel()
		pm, err := d.DialDirect(ctx, m.MachineID(), addrs)
		if err != nil {
			return err
		}
		defer pm.Close()
		_, err = pm.Info.GetInfo(ctx, &machinev1.GetInfoRequest{})
		return err
	}
	if len(addrs) > 0 {
		if err := direct(); err != nil {
			t.Fatalf("Bo reaches the machine directly under the share: %v", err)
		}
	}

	if _, err := a.sessions.DeleteSession(bg, &sessionv1.DeleteSessionRequest{SessionId: shared}); err != nil {
		t.Fatal(err)
	}
	l.eventually("the share is gone for both", func() bool {
		return len(a.state().Shares) == 0 && len(b.state().SharedWithMe) == 0
	})
	// The machine, reached past the relay, refuses the share Bo's device held.
	if len(addrs) == 0 {
		t.Log("this computer has no address for a direct door: the machine's own refusal is not checked")
		return
	}
	l.eventually("the machine refuses Bo's share", func() bool { return direct() != nil })
}

// The invites to a session its owner deletes go with it, whichever device
// deletes it: a link nobody opened opens no more, and a request waiting for
// an answer waits no more.
func TestDeletingASessionWithdrawsItsInvites(t *testing.T) {
	for _, other := range []bool{false, true} {
		t.Run(map[bool]string{false: "on the device that made them", true: "on another device"}[other], func(t *testing.T) {
			l := newShareLab(t)
			bg := context.Background()
			an, bo, cy := l.newOwner("An"), l.newOwner("Bo"), l.newOwner("Cy")
			m, shared, private := an.newMachine()
			a, b, c := an.newDevice(), bo.newDevice(), cy.newDevice()
			l.ready(a, b, c)
			invite := func(session string) string {
				inv, err := a.local.CreateShareInvite(bg, &localv1.CreateShareInviteRequest{MachineId: m.MachineID(), SessionId: session})
				if err != nil {
					t.Fatal(err)
				}
				return inv.Link
			}
			opens := func(link string) error {
				_, err := c.local.PreviewShareInvite(bg, &localv1.PreviewShareInviteRequest{Link: link})
				return err
			}
			asked, unopened, kept := invite(shared), invite(shared), invite(private)
			if _, err := b.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: asked}); err != nil {
				t.Fatal(err)
			}
			l.eventually("An sees the request", func() bool { return len(a.state().Requests) == 1 })
			if err := opens(unopened); err != nil {
				t.Fatalf("before the delete: %v", err)
			}

			by := a
			if other {
				by = an.newDevice()
				l.ready(by)
			}
			if _, err := by.sessions.DeleteSession(bg, &sessionv1.DeleteSessionRequest{SessionId: shared}); err != nil {
				t.Fatal(err)
			}
			l.eventually("the request is gone for both", func() bool { return len(a.state().Requests) == 0 && len(b.state().Pending) == 0 })
			l.eventually("the unopened link opens no more", func() bool { return connect.CodeOf(opens(unopened)) == connect.CodeNotFound })
			if err := opens(kept); err != nil {
				t.Fatalf("the invite to another session: %v", err)
			}
		})
	}
}

// Archiving a shared session ends nothing: the other person still reads it.
func TestArchivingASharedSessionKeepsItsShare(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")
	m, shared, _ := an.newMachine()
	a, b := an.newDevice(), bo.newDevice()
	l.share(a, b, m.MachineID(), shared)
	for _, archived := range []bool{true, false} {
		if _, err := a.sessions.UpdateSession(bg, &sessionv1.UpdateSessionRequest{SessionId: shared, HasArchived: true, Archived: archived}); err != nil {
			t.Fatal(err)
		}
		l.eventually("Bo sees whether it is archived", func() bool {
			s := b.state().SharedWithMe
			return len(s) == 1 && s[0].Session != nil && (s[0].Session.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED) == archived
		})
		if _, err := b.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared}); err != nil {
			t.Fatalf("Bo reads it, archived %v: %v", archived, err)
		}
	}
}

// A relay someone runs for themselves serves one owner: the apps are told
// there is nobody to share with, as its GetInfo says.
func TestSharingUnavailableOnASelfHostedRelay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	rs, err := relay.New(relay.Config{DataDir: filepath.Join(dir, "relay")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rs.Close() })
	srv := httptest.NewServer(rs.Handler())
	t.Cleanup(srv.Close)
	claim, err := rs.ClaimCode()
	if err != nil {
		t.Fatal(err)
	}

	// The owner's first device claims the relay, signing with a new root key.
	d, err := Open(Config{DataDir: filepath.Join(dir, "device"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	root, _ := identity.GenerateKey()
	asked, stopSigner := d.hub.watch(false)
	t.Cleanup(stopSigner)
	go func() {
		for req := range asked {
			switch {
			case req.CreateRootKey:
				d.hub.complete(&localv1.CompleteSigningRequestRequest{RequestId: req.RequestId, PublicKey: identity.MarshalPublicKey(root.Public())})
			case req.DeleteRootKey || req.Cancel || req.Show:
			default:
				sig, _ := root.SignMessage(req.Message)
				d.hub.complete(&localv1.CompleteSigningRequestRequest{RequestId: req.RequestId, Signature: sig})
			}
		}
	}()
	if _, err := d.owner().Setup(ctx, &localv1.SetupRequest{RelayUrl: srv.URL, ClaimCode: claim, RootLabel: "Mac", RootPlatform: "macos"}); err != nil {
		t.Fatal(err)
	}
	rctx, stop := context.WithCancel(ctx)
	ran := make(chan struct{})
	go func() { defer close(ran); d.Run(rctx) }()
	t.Cleanup(func() { stop(); <-ran })

	o := d.owner()
	var info *relayv1.GetInfoResponse
	for deadline := time.Now().Add(15 * time.Second); info == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the device never learned what the relay is")
		}
		o.mu.Lock()
		info = o.relayInfo
		o.mu.Unlock()
	}
	if info.Hosted || info.Sharing {
		t.Fatalf("the self-hosted relay says hosted=%v sharing=%v", info.Hosted, info.Sharing)
	}
	if !o.Status().SelfHosted {
		t.Fatal("the status does not say the relay is the owner's own")
	}
	// A screen that opens now is told sharing is not available.
	lsrv := httptest.NewServer(d.LocalHandler())
	t.Cleanup(lsrv.Close)
	wctx, wcancel := context.WithCancel(ctx)
	defer wcancel()
	stream, err := localv1connect.NewLocalServiceClient(lsrv.Client(), lsrv.URL).Watch(wctx, &localv1.WatchRequest{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Receive() {
		t.Fatalf("watch: %v", stream.Err())
	}
	if sh := stream.Msg().Sharing; sh == nil || sh.Available {
		t.Fatalf("sharing on a self-hosted relay: %v", sh)
	}
}

// A machine may send a session before its share reaches the device it is shared with, and sends it
// again only when it changes: the device has it all the same once it holds the share.
func TestSessionSentBeforeItsShare(t *testing.T) {
	l := newShareLab(t)
	an, bo := l.newOwner("An"), l.newOwner("Bo")
	a, b := an.newDevice(), bo.newDevice()
	h := &customMachineHandlers{}
	var one, two string
	h.sessions = func() []*sessionv1.Session {
		return []*sessionv1.Session{{SessionId: one, MachineId: h.machineID, Title: "First"}, {SessionId: two, MachineId: h.machineID, Title: "Second"}}
	}
	key, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	prefix := "s_" + kernel.SessionPrefix(identity.MachineID(identity.MarshalPublicKey(key.Public())))
	one, two = prefix+"_01jfirst000000000000001", prefix+"_01jsecond00000000000001"
	machineID := an.attachCustomMachineWithKey(key, h)
	titles := func() map[string]string {
		out := map[string]string{}
		for _, x := range b.state().SharedWithMe {
			out[x.SessionId] = x.Session.GetTitle()
		}
		return out
	}

	// Bo's device follows the machine, which sends both sessions: only the one shared shows.
	l.share(a, b, machineID, one)
	l.eventually("the first session", func() bool { return titles()[one] == "First" })
	if got := titles(); len(got) != 1 {
		t.Fatalf("not shared, yet there: %v", got)
	}
	l.share(a, b, machineID, two)
	l.eventually("the second session, sent before its share", func() bool { return titles()[two] == "Second" })
	if got := titles(); got[one] != "First" {
		t.Fatalf("the first went: %v", got)
	}
}
