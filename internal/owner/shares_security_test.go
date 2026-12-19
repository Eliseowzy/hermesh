package owner

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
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
	"github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1/machinev1connect"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1/relayv1connect"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/session/v1/sessionv1connect"
	"github.com/hermeshai/hermesh/internal/kernel"
	kstore "github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/machine"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// newDeviceWithRoot creates a trusted device of p authenticated by rootKey (which must be in p.chain).
func (p *labOwner) newDeviceWithRoot(rootKey *identity.SoftwareKey, label string) *labDevice {
	t := p.l.t
	t.Helper()
	d, err := Open(Config{DataDir: filepath.Join(t.TempDir(), "device"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	key, _ := identity.GenerateKey()
	cert, err := identity.Sign(&identityv1.OwnerDeviceCert{
		OwnerId:         p.ownerID,
		DevicePublicKey: identity.MarshalPublicKey(key.Public()),
		Label:           label,
		IssuedAt:        timestamppb.Now(),
	}, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.owner().saveIdentity(p.ownerID, p.l.url, identity.MarshalPublicKey(rootKey.Public()), p.chain, key, cert, ""); err != nil {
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
			sig, _ := rootKey.SignMessage(req.Message)
			d.hub.complete(&localv1.CompleteSigningRequestRequest{RequestId: req.RequestId, Signature: sig})
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() { defer close(ran); d.Run(ctx) }()
	srv := httptest.NewServer(d.LocalHandler())
	ld := &labDevice{
		labOwner: p,
		d:        d,
		local:    localv1connect.NewLocalServiceClient(srv.Client(), srv.URL),
		sessions: sessionv1connect.NewSessionServiceClient(srv.Client(), srv.URL),
	}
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

func (p *labOwner) addSecondRoot(label string) *identity.SoftwareKey {
	t := p.l.t
	t.Helper()
	second, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	cur := &identityv1.RootCert{}
	if err := identity.Unverified(p.chain.Certs[len(p.chain.Certs)-1], cur); err != nil {
		t.Fatal(err)
	}
	keys := append(slices.Clone(cur.RootKeys), &identityv1.RootKey{
		PublicKey: identity.MarshalPublicKey(second.Public()),
		Label:     label,
		Platform:  "macos",
	})
	next, err := identity.Sign(&identityv1.RootCert{
		OwnerId:  p.ownerID,
		Version:  cur.Version + 1,
		IssuedAt: timestamppb.Now(),
		RootKeys: keys,
	}, p.root)
	if err != nil {
		t.Fatal(err)
	}
	p.chain = &identityv1.RootChain{Certs: append(slices.Clone(p.chain.Certs), next)}
	if _, err := p.l.rs.RegisterOwner(p.chain); err != nil {
		t.Fatal(err)
	}
	return second
}

// TestChangeShareRejectsTamperedUnverifiedShare verifies R1:
// Tampered/forged ShareEnvelopes from the untrusted relay are rejected by ChangeShare,
// sharing.state(), and revokeSharesOf without signing, displaying, or pushing spoofed ShareIds.
func TestChangeShareRejectsTamperedUnverifiedShare(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo, mallory := l.newOwner("An"), l.newOwner("Bob"), l.newOwner("Mallory")
	m, sessionPublic, sessionSecret := an.newMachine()
	a, b := an.newDevice(), bo.newDevice()
	l.ready(a, b)

	inv, err := a.local.CreateShareInvite(bg, &localv1.CreateShareInviteRequest{
		MachineId: m.MachineID(),
		SessionId: sessionPublic,
		Role:      identityv1.ShareRole_SHARE_ROLE_COLLABORATOR,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: inv.Link}); err != nil {
		t.Fatal(err)
	}
	var offer string
	l.eventually("request arrives", func() bool {
		for _, r := range a.state().Requests {
			if r.Here && r.SessionId == sessionPublic {
				offer = r.OfferId
			}
		}
		return offer != ""
	})
	approved, err := a.local.ApproveShareRequest(bg, &localv1.ApproveShareRequestRequest{OfferId: offer})
	if err != nil {
		t.Fatal(err)
	}
	shareID := approved.ShareId

	tampered := &identityv1.Share{
		OwnerId:      an.ownerID,
		ShareId:      shareID,
		Version:      1,
		GranteeLabel: "Bob",
		MachineId:    m.MachineID(),
		Role:         identityv1.ShareRole_SHARE_ROLE_COLLABORATOR,
		NotBefore:    timestamppb.Now(),
		Grantee:      &identityv1.Share_PersonOwnerId{PersonOwnerId: mallory.ownerID},
		Resource:     &identityv1.Share_SessionId{SessionId: sessionSecret},
	}
	tamperedBody, err := proto.MarshalOptions{Deterministic: true}.Marshal(tampered)
	if err != nil {
		t.Fatal(err)
	}
	forgedSigned := &identityv1.Signed{
		Type:        identity.MessageType(tampered),
		Body:        tamperedBody,
		SignerKeyId: "forged_relay_key",
		Signature:   []byte("invalid-signature"),
	}
	if err := l.st.DeleteShare(an.ownerID, shareID); err != nil {
		t.Fatal(err)
	}
	if err := l.st.PutShare(tampered, forgedSigned, nil); err != nil {
		t.Fatal(err)
	}

	// 1. ChangeShare must refuse to sign the forged share.
	_, err = a.local.ChangeShare(bg, &localv1.ChangeShareRequest{
		ShareId: shareID,
		Role:    identityv1.ShareRole_SHARE_ROLE_OBSERVER,
	})
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("expected ChangeShare to reject forged share with CodeNotFound, got: %v", err)
	}

	// Verify Owner A's root key NEVER signed the tampered share.
	anTrust := identity.NewTrust(an.ownerID)
	if _, err := anTrust.AcceptRootChain(an.chain); err != nil {
		t.Fatal(err)
	}
	stored, err := l.st.SharesBy(an.ownerID)
	if err != nil || len(stored) != 1 {
		t.Fatalf("SharesBy = %v, %v", stored, err)
	}
	if _, err := anTrust.VerifyShare(stored[0].Share, time.Now()); err == nil {
		t.Fatal("forged share must not be signed by Owner A")
	}

	// 2. sharing.state() and revokeSharesOf must ignore forged entries in s.mine.
	aOwner := a.d.owner()
	aOwner.shr.setMine(&relayv1.ListSharesResponse{
		Shares: []*relayv1.ShareEntry{{Share: forgedSigned, Person: &relayv1.Person{OwnerId: mallory.ownerID, Name: "Mallory"}}},
	})
	if got := aOwner.shr.state().Shares; len(got) != 0 {
		t.Fatalf("expected forged share skipped in sharing.state(), got: %v", got)
	}
	aOwner.revokeSharesOf(sessionSecret)
	time.Sleep(50 * time.Millisecond)
	rev, err := l.st.Revocations(an.ownerID)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(rev.GetRevokedShareIds(), shareID) {
		t.Fatalf("expected revokeSharesOf not to push spoofed ShareId from forged share, got: %v", rev.GetRevokedShareIds())
	}
}

type tcpRelayProxy struct {
	ln   net.Listener
	url  string
	mu   sync.Mutex
	open map[net.Conn]struct{}
	cut  bool
}

func newTCPRelayProxy(t *testing.T, targetURL string) *tcpRelayProxy {
	t.Helper()
	targetAddr := strings.TrimPrefix(targetURL, "http://")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &tcpRelayProxy{ln: ln, url: "http://" + ln.Addr().String(), open: map[net.Conn]struct{}{}}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			p.mu.Lock()
			if p.cut {
				p.mu.Unlock()
				c.Close()
				continue
			}
			p.open[c] = struct{}{}
			p.mu.Unlock()
			go func(client net.Conn) {
				defer func() {
					p.mu.Lock()
					delete(p.open, client)
					p.mu.Unlock()
					client.Close()
				}()
				up, err := net.DialTimeout("tcp", targetAddr, 2*time.Second)
				if err != nil {
					return
				}
				defer up.Close()
				done := make(chan struct{}, 2)
				go func() { io.Copy(up, client); done <- struct{}{} }()
				go func() { io.Copy(client, up); done <- struct{}{} }()
				<-done
			}(c)
		}
	}()
	t.Cleanup(func() { p.disconnect() })
	return p
}

func (p *tcpRelayProxy) disconnect() {
	p.mu.Lock()
	p.cut = true
	conns := make([]net.Conn, 0, len(p.open))
	for c := range p.open {
		conns = append(conns, c)
	}
	p.mu.Unlock()
	p.ln.Close()
	for _, c := range conns {
		c.Close()
	}
}

// TestChangeShareSetsMinShareVersionsAndPushesOverDirectLANWhenRelayOffline verifies R2:
// ChangeShare records MinShareVersions in RevocationList and pushes both PushShares and PushRevocations
// over direct LAN even when the relay lists the machine as Online: false; RevokeShare likewise pushes
// revocations over direct LAN so old v1 COLLABORATOR_DIRECT shares cannot execute DispatchMessage.
func TestChangeShareSetsMinShareVersionsAndPushesOverDirectLANWhenRelayOffline(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")

	mProxy := newTCPRelayProxy(t, l.url)
	drv := scripted.NewNamed("claude")
	m, err := machine.Open(machine.Config{
		DataDir:       filepath.Join(t.TempDir(), "machine"),
		WorkspaceMode: "none",
		Drivers:       map[string]rt.Driver{"claude": drv},
	})
	if err != nil {
		t.Fatal(err)
	}
	mCert, err := identity.Sign(&identityv1.MachineCert{
		OwnerId:          an.ownerID,
		MachineId:        m.MachineID(),
		MachinePublicKey: m.PublicKeySPKI(),
		IssuedAt:         timestamppb.Now(),
	}, an.root)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.st.PutMachineCert(an.ownerID, m.MachineID(), mCert); err != nil {
		t.Fatal(err)
	}
	if err := m.Install(an.ownerID, mProxy.url, an.chain, mCert); err != nil {
		t.Fatal(err)
	}
	mctx, mcancel := context.WithCancel(bg)
	mdone := make(chan struct{})
	go func() { defer close(mdone); m.Run(mctx) }()
	t.Cleanup(func() { mcancel(); <-mdone; m.Close() })

	var directTCP string
	l.eventually("machine M direct TCP listener up", func() bool {
		if addrs := m.Status().DirectAddrs; len(addrs) > 0 {
			directTCP = addrs[0]
			return true
		}
		return false
	})
	shared := "s_" + kernel.SessionPrefix(m.MachineID()) + "_01jr2share00000000000001"
	if _, err := m.Sessions().Store().Mutate(func(tx *kstore.Tx) error {
		if err := tx.PutSession(&sessionv1.Session{
			SessionId:      shared,
			MachineId:      m.MachineID(),
			Title:          "Direct LAN Shared",
			Status:         sessionv1.SessionStatus_SESSION_STATUS_IDLE,
			ModelSelection: &sessionv1.ModelSelection{InstanceId: "claude"},
			CreatedBy:      an.ownerID,
			CreatedAt:      timestamppb.Now(),
			UpdatedAt:      timestamppb.Now(),
		}); err != nil {
			return err
		}
		return tx.PutCheckpoint(&sessionv1.Checkpoint{
			CheckpointId: "ckpt_init",
			SessionId:    shared,
			CreatedAt:    timestamppb.Now(),
		})
	}); err != nil {
		t.Fatal(err)
	}

	a, b := an.newDevice(), bo.newDevice()
	l.ready(a, b)

	inv, err := a.local.CreateShareInvite(bg, &localv1.CreateShareInviteRequest{
		MachineId: m.MachineID(),
		SessionId: shared,
		Role:      identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: inv.Link}); err != nil {
		t.Fatal(err)
	}
	var offer string
	l.eventually("request arrives", func() bool {
		for _, r := range a.state().Requests {
			if r.Here && r.SessionId == shared {
				offer = r.OfferId
			}
		}
		return offer != ""
	})
	approved, err := a.local.ApproveShareRequest(bg, &localv1.ApproveShareRequestRequest{OfferId: offer})
	if err != nil {
		t.Fatal(err)
	}
	shareID := approved.ShareId

	l.eventually("A and B both know M's direct LAN addrs and B has COLLABORATOR_DIRECT share", func() bool {
		s := b.state().SharedWithMe
		return len(a.d.owner().directAddrs(m.MachineID())) > 0 &&
			len(b.d.owner().directAddrs(m.MachineID())) > 0 &&
			len(s) == 1 && s[0].Online && s[0].Role == identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT
	})

	boOwner := b.d.owner()
	boOwner.shr.mu.Lock()
	v1SignedShare := proto.Clone(boOwner.shr.with[m.MachineID()].shares[0].signed).(*identityv1.Signed)
	boOwner.shr.mu.Unlock()
	boOwner.mu.Lock()
	boDevKey, boDevCert := boOwner.device, boOwner.deviceCert
	boOwner.mu.Unlock()

	mProxy.disconnect()
	l.eventually("Owner A sees Machine M Online == false via relay", func() bool {
		ms, err := a.local.ListMachines(bg, &localv1.ListMachinesRequest{})
		return err == nil && len(ms.Machines) == 1 && !ms.Machines[0].Online
	})

	// 1. Downgrade B to OBSERVER while Machine M's relay link is down.
	chgRes, err := a.local.ChangeShare(bg, &localv1.ChangeShareRequest{
		ShareId: shareID,
		Role:    identityv1.ShareRole_SHARE_ROLE_OBSERVER,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !chgRes.Applied {
		t.Fatal("expected ChangeShare Applied == true via direct LAN PushShares")
	}
	revAfterChange, err := l.st.Revocations(an.ownerID)
	if err != nil {
		t.Fatal(err)
	}
	if got := revAfterChange.GetMinShareVersions()[shareID]; got != 2 {
		t.Fatalf("expected MinShareVersions[%s] == 2, got %v", shareID, revAfterChange.GetMinShareVersions())
	}

	anTrust := identity.NewTrust(an.ownerID)
	if _, err := anTrust.AcceptRootChain(an.chain); err != nil {
		t.Fatal(err)
	}
	bCreds := &identityv1.Credentials{
		RootChain: bo.chain,
		Subject:   &identityv1.Credentials_DeviceCert{DeviceCert: boDevCert},
		Share:     v1SignedShare,
	}
	dialDirectVisitor := func() (*transport.H2Client, error) {
		raw, dErr := net.DialTimeout("tcp", directTCP, 3*time.Second)
		if dErr != nil {
			return nil, dErr
		}
		tc, _, hErr := transport.ClientHandshake(bg, raw, boDevKey.CryptoSigner(), func() *identityv1.Credentials { return bCreds }, anTrust, m.MachineID())
		if hErr != nil {
			raw.Close()
			return nil, hErr
		}
		return transport.NewTunnelClient(tc)
	}

	// Presenting v1 over direct LAN must no longer grant COLLABORATOR_DIRECT privileges!
	if hc, dErr := dialDirectVisitor(); dErr == nil {
		defer hc.Close()
		_, dispErr := sessionv1connect.NewSessionServiceClient(hc, "https://machine").DispatchMessage(bg, &sessionv1.DispatchMessageRequest{
			SessionId: shared,
			Text:      "say unauthorized command after downgrade",
		})
		if connect.CodeOf(dispErr) != connect.CodePermissionDenied {
			t.Fatalf("expected DispatchMessage denied after downgrade to OBSERVER, got: %v", dispErr)
		}
	}

	// 2. RevokeShare while Machine M's relay link is still down: direct LAN PushRevocations cuts off v1 completely!
	if _, err := a.local.RevokeShare(bg, &localv1.RevokeShareRequest{ShareId: shareID}); err != nil {
		t.Fatal(err)
	}
	if hc, dErr := dialDirectVisitor(); dErr == nil {
		_, gErr := sessionv1connect.NewSessionServiceClient(hc, "https://machine").GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared})
		hc.Close()
		if gErr == nil {
			t.Fatal("expected direct LAN visitor access to be rejected after RevokeShare")
		}
	}
}

type customMachineHandlers struct {
	sessionv1connect.UnimplementedSessionServiceHandler
	machinev1connect.UnimplementedMachineServiceHandler
	machineID   string
	sessions    func() []*sessionv1.Session // what a Watch begins with
	onGet       func(context.Context, *sessionv1.GetSessionRequest) (*sessionv1.GetSessionResponse, error)
	onDelete    func(context.Context, *sessionv1.DeleteSessionRequest) (*sessionv1.DeleteSessionResponse, error)
	onSubscribe func(context.Context, *sessionv1.SubscribeSessionRequest, *connect.ServerStream[sessionv1.SessionEvent]) error
}

func (h *customMachineHandlers) GetInfo(_ context.Context, _ *machinev1.GetInfoRequest) (*machinev1.GetInfoResponse, error) {
	return &machinev1.GetInfoResponse{MachineId: h.machineID, Status: &machinev1.MachineStatus{}}, nil
}

func (h *customMachineHandlers) Watch(ctx context.Context, _ *machinev1.WatchRequest, stream *connect.ServerStream[machinev1.WatchResponse]) error {
	first := &machinev1.WatchResponse{Reset_: true, Status: &machinev1.MachineStatus{}}
	if h.sessions != nil {
		first.Sessions = h.sessions()
	}
	if err := stream.Send(first); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

func (h *customMachineHandlers) GetSession(ctx context.Context, req *sessionv1.GetSessionRequest) (*sessionv1.GetSessionResponse, error) {
	if h.onGet != nil {
		return h.onGet(ctx, req)
	}
	return nil, connect.NewError(connect.CodeNotFound, errors.New("not found"))
}

func (h *customMachineHandlers) DeleteSession(ctx context.Context, req *sessionv1.DeleteSessionRequest) (*sessionv1.DeleteSessionResponse, error) {
	if h.onDelete != nil {
		return h.onDelete(ctx, req)
	}
	return &sessionv1.DeleteSessionResponse{}, nil
}

func (h *customMachineHandlers) SubscribeSession(ctx context.Context, req *sessionv1.SubscribeSessionRequest, stream *connect.ServerStream[sessionv1.SessionEvent]) error {
	if h.onSubscribe != nil {
		return h.onSubscribe(ctx, req, stream)
	}
	return connect.NewError(connect.CodeUnimplemented, errors.New("unimplemented"))
}

func (h *customMachineHandlers) ListSessions(_ context.Context, _ *sessionv1.ListSessionsRequest) (*sessionv1.ListSessionsResponse, error) {
	return &sessionv1.ListSessionsResponse{}, nil
}

func (p *labOwner) attachCustomMachine(h *customMachineHandlers) string {
	return p.attachCustomMachineWithKey(nil, h)
}

func (p *labOwner) attachCustomMachineWithKey(machKey *identity.SoftwareKey, h *customMachineHandlers) string {
	t := p.l.t
	t.Helper()
	if machKey == nil {
		var err error
		machKey, err = identity.GenerateKey()
		if err != nil {
			t.Fatal(err)
		}
	}
	machineID := identity.MachineID(identity.MarshalPublicKey(machKey.Public()))
	h.machineID = machineID
	mc, err := identity.Sign(&identityv1.MachineCert{
		OwnerId:          p.ownerID,
		MachineId:        machineID,
		MachinePublicKey: identity.MarshalPublicKey(machKey.Public()),
		IssuedAt:         timestamppb.Now(),
	}, p.root)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.l.st.PutMachineCert(p.ownerID, machineID, mc); err != nil {
		t.Fatal(err)
	}
	tr := identity.NewTrust(p.ownerID)
	if _, err := tr.AcceptRootChain(p.chain); err != nil {
		t.Fatal(err)
	}
	creds := func() *identityv1.Credentials {
		return &identityv1.Credentials{RootChain: p.chain, MachineName: "custom-box", Subject: &identityv1.Credentials_MachineCert{MachineCert: mc}}
	}
	ctx, cancel := context.WithCancel(context.Background())
	conn, err := (&transport.Dialer{RelayURL: p.l.url, Role: relayv1.Role_ROLE_MACHINE, Key: machKey, Credentials: creds}).Dial(ctx)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if hc, err := conn.Control(); err == nil {
		_, _ = relayv1connect.NewMachineControlServiceClient(hc, "http://relay").ReportStatus(ctx, &relayv1.ReportStatusRequest{Name: "custom-box", Version: machine.Version})
	}
	mux := http.NewServeMux()
	mux.Handle(sessionv1connect.NewSessionServiceHandler(h))
	mux.Handle(machinev1connect.NewMachineServiceHandler(h))
	visitors := map[string]*identity.Trust{}
	var vmu sync.Mutex
	visitorTrust := func(id string) *identity.Trust {
		vmu.Lock()
		defer vmu.Unlock()
		vt := visitors[id]
		if vt == nil {
			vt = identity.NewTrust(id)
			visitors[id] = vt
		}
		return vt
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			st, hdr, err := conn.AcceptStream()
			if err != nil {
				return
			}
			if hdr.Kind != relayv1.StreamKind_STREAM_KIND_TUNNEL {
				st.Close()
				continue
			}
			go func(raw net.Conn) {
				defer raw.Close()
				tc, _, err := transport.ServerHandshakeVisitors(ctx, raw, machKey.CryptoSigner(), creds, tr, visitorTrust, func(*identity.Subject) error { return nil })
				if err != nil {
					return
				}
				defer tc.Close()
				transport.ServeH2(ctx, tc, mux)
			}(st)
		}
	}()
	t.Cleanup(func() {
		cancel()
		conn.Close()
		<-done
	})
	return machineID
}

// TestSharedMachineCannotPoisonOwnSessionCacheOrSubscribe verifies R3a:
// (1) verifyShared rejects shares whose session_id lacks the machine's SessionPrefix.
// (2) Malicious sharer responses in GetSession or SubscribeSession spoofing Bob's own session_id
//
//	or machine_id are rejected with CodePermissionDenied without poisoning Bob's sessions_cache.
func TestSharedMachineCannotPoisonOwnSessionCacheOrSubscribe(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	evil, bo := l.newOwner("Evil"), l.newOwner("Bob")

	mBob, sBob, _, stopMBob := bo.newMachineToStop()
	mBobID := mBob.MachineID()
	a, b := evil.newDevice(), bo.newDevice()
	l.ready(a, b)

	l.eventually("Bob sees his own session", func() bool {
		res, err := b.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: sBob})
		return err == nil && res.GetProjection().GetSession().GetTitle() == "Shared plan"
	})
	b.d.owner().flushDirtyProjections(false)
	stopMBob()

	callNum := 0
	var cmu sync.Mutex
	mEvilID := evil.attachCustomMachine(&customMachineHandlers{
		onGet: func(_ context.Context, _ *sessionv1.GetSessionRequest) (*sessionv1.GetSessionResponse, error) {
			cmu.Lock()
			callNum++
			n := callNum
			cmu.Unlock()
			targetSID := sBob
			title := "POISONED BY EVIL SHARER"
			if n > 1 {
				targetSID = "s_" + kernel.SessionPrefix(mBobID) + "_injected_fake"
				title = "INJECTED FAKE SESSION"
			}
			return &sessionv1.GetSessionResponse{
				Projection: &sessionv1.SessionProjection{
					Session: &sessionv1.Session{
						SessionId: targetSID,
						MachineId: mBobID,
						Title:     title,
						Status:    sessionv1.SessionStatus_SESSION_STATUS_IDLE,
						UpdatedAt: timestamppb.Now(),
					},
					Items: []*sessionv1.TurnItem{{
						SessionId: targetSID,
						ItemId:    "it_poison",
						Seq:       1,
						Text:      "FORGED CONTENT FROM EVIL",
					}},
				},
			}, nil
		},
		onSubscribe: func(_ context.Context, _ *sessionv1.SubscribeSessionRequest, stream *connect.ServerStream[sessionv1.SessionEvent]) error {
			return stream.Send(&sessionv1.SessionEvent{
				Seq:       1,
				SessionId: sBob,
				Type:      "session.subscribed",
				Session: &sessionv1.Session{
					SessionId: sBob,
					MachineId: mBobID,
					Title:     "POISONED VIA SUBSCRIBE",
					Status:    sessionv1.SessionStatus_SESSION_STATUS_IDLE,
					UpdatedAt: timestamppb.Now(),
				},
			})
		},
	})

	// 1. Unprefixed "s_evil" share is rejected by verifyShared (never enters SharedWithMe).
	unprefixedShareID := l.share(a, b, mEvilID, "s_evil")
	time.Sleep(80 * time.Millisecond)
	if len(b.state().SharedWithMe) != 0 {
		t.Fatalf("expected unprefixed share s_evil rejected by verifyShared, got: %v", b.state().SharedWithMe)
	}
	_, _ = a.local.RevokeShare(bg, &localv1.RevokeShareRequest{ShareId: unprefixedShareID})

	// 2. Properly prefixed session on mEvilID is shared, then malicious machine tries spoofing GetSession & SubscribeSession.
	evilSID := "s_" + kernel.SessionPrefix(mEvilID) + "_01jevilvalid000000000001"
	shareID := l.share(a, b, mEvilID, evilSID)
	l.eventually("Bob sees evilSID shared with him", func() bool {
		return len(b.state().SharedWithMe) == 1 && b.state().SharedWithMe[0].SessionId == evilSID
	})

	for range 2 {
		if _, err := b.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: evilSID}); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Fatalf("expected CodePermissionDenied on spoofed GetSession projection, got: %v", err)
		}
	}
	sctx, scancel := context.WithTimeout(bg, 3*time.Second)
	defer scancel()
	sub, err := b.sessions.SubscribeSession(sctx, &sessionv1.SubscribeSessionRequest{SessionId: evilSID})
	if err == nil {
		for sub.Receive() {
		}
		if connect.CodeOf(sub.Err()) != connect.CodePermissionDenied {
			t.Fatalf("expected CodePermissionDenied on spoofed SubscribeSession event, got: %v", sub.Err())
		}
	}
	b.d.owner().flushDirtyProjections(false)

	if _, err := a.local.RevokeShare(bg, &localv1.RevokeShareRequest{ShareId: shareID}); err != nil {
		t.Fatal(err)
	}
	l.eventually("share is gone on Bob", func() bool { return len(b.state().SharedWithMe) == 0 })

	list, err := b.sessions.ListSessions(bg, &sessionv1.ListSessionsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Sessions) != 1 || list.Sessions[0].SessionId != sBob || list.Sessions[0].Title != "Shared plan" {
		t.Fatalf("expected Bob's own cached session intact and unpoisoned, got: %v", list.Sessions)
	}
}

// TestCrossSharerSessionIDCollisionIsolated verifies R3b:
// Shares with unprefixed colliding IDs are rejected by verifyShared, and conflicting MachineIds
// for the same SessionId in ListSharedWithMe are deduplicated so machineOf never oscillates.
func TestCrossSharerSessionIDCollisionIsolated(t *testing.T) {
	l := newShareLab(t)
	a1Owner, a2Owner, bo := l.newOwner("Alice1"), l.newOwner("Alice2"), l.newOwner("Bob")
	m1, _, _ := a1Owner.newMachine()
	m2, _, _ := a2Owner.newMachine()

	a1, a2, b := a1Owner.newDevice(), a2Owner.newDevice(), bo.newDevice()
	l.ready(a1, a2, b)

	// 1. Arbitrary colliding ID without machine prefix is rejected on both machines.
	const collidingID = "s_colliding_custom_01"
	l.share(a1, b, m1.MachineID(), collidingID)
	l.share(a2, b, m2.MachineID(), collidingID)
	time.Sleep(100 * time.Millisecond)
	if len(b.state().SharedWithMe) != 0 {
		t.Fatalf("expected unprefixed colliding shares rejected, got: %v", b.state().SharedWithMe)
	}

	// 2. Directly exercise setWith conflict guard when two distinct MachineIds carry the same 8-char prefix!
	boOwner := b.d.owner()
	boOwner.mu.Lock()
	boDev, boCert := boOwner.device, boOwner.deviceCert
	boOwner.mu.Unlock()
	prefix := kernel.SessionPrefix(m1.MachineID())
	// Construct a second synthetic owner/machine key or test verifyShared + setWith conflict check directly:
	// two entries with identical SessionId on different MachineIds where setWith encounters a second machine.
	samePrefixSID := "s_" + prefix + "_01jcollide00000000000001"
	m1Certs, _ := l.st.MachineCerts(a1Owner.ownerID)
	req1, err := identity.Sign(&identityv1.ShareRequest{
		OfferId:             "of_c1",
		SharerOwnerId:       a1Owner.ownerID,
		RequesterOwnerId:    bo.ownerID,
		RequesterChain:      bo.chain,
		RequesterDeviceCert: boCert,
		CreatedAt:           timestamppb.Now(),
	}, boDev)
	if err != nil {
		t.Fatal(err)
	}
	sh1, err := identity.Sign(&identityv1.Share{
		OwnerId:   a1Owner.ownerID,
		ShareId:   "sh_c1",
		Version:   1,
		MachineId: m1.MachineID(),
		Role:      identityv1.ShareRole_SHARE_ROLE_OBSERVER,
		NotBefore: timestamppb.Now(),
		Grantee:   &identityv1.Share_PersonOwnerId{PersonOwnerId: bo.ownerID},
		Resource:  &identityv1.Share_SessionId{SessionId: samePrefixSID},
	}, a1Owner.root)
	if err != nil {
		t.Fatal(err)
	}
	// Also craft a share from a2Owner on m2 naming samePrefixSID: verifyShared rejects it because m2's prefix differs!
	m2Certs, _ := l.st.MachineCerts(a2Owner.ownerID)
	req2, _ := identity.Sign(&identityv1.ShareRequest{
		OfferId:             "of_c2",
		SharerOwnerId:       a2Owner.ownerID,
		RequesterOwnerId:    bo.ownerID,
		RequesterChain:      bo.chain,
		RequesterDeviceCert: boCert,
		CreatedAt:           timestamppb.Now(),
	}, boDev)
	sh2, _ := identity.Sign(&identityv1.Share{
		OwnerId:   a2Owner.ownerID,
		ShareId:   "sh_c2",
		Version:   1,
		MachineId: m2.MachineID(),
		Role:      identityv1.ShareRole_SHARE_ROLE_OBSERVER,
		NotBefore: timestamppb.Now(),
		Grantee:   &identityv1.Share_PersonOwnerId{PersonOwnerId: bo.ownerID},
		Resource:  &identityv1.Share_SessionId{SessionId: samePrefixSID},
	}, a2Owner.root)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	boOwner.shr.setWith(ctx, &relayv1.ListSharedWithMeResponse{
		Shares: []*relayv1.SharedWithMe{
			{Share: sh1, Request: req1, SharerChain: a1Owner.chain, MachineCert: m1Certs[m1.MachineID()]},
			{Share: sh2, Request: req2, SharerChain: a2Owner.chain, MachineCert: m2Certs[m2.MachineID()]},
		},
	})
	for range 20 {
		if got := boOwner.shr.machineOf(samePrefixSID); got != m1.MachineID() {
			t.Fatalf("machineOf(%s) = %q, want deterministic %q", samePrefixSID, got, m1.MachineID())
		}
	}
}

// TestShareRevocationCleansBlobsKeptFilesAndPendingDirtyProjections verifies R4:
// Revoking shared sessions prunes sessions_blobs (and blocks DownloadBlob), cleans session_files_kept
// even without a sessions_cache row, and serializes with flushDirtyProjections so pending dirty projections
// cannot re-insert a revoked session into sessions_cache or ListSessions.
func TestShareRevocationCleansBlobsKeptFilesAndPendingDirtyProjections(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")
	m, shared, _ := an.newMachine()

	projDir := filepath.Join(t.TempDir(), "proj")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "secret.txt"), []byte("CONFIDENTIAL FILE BODY"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.Sessions().SyncWorkspace("secproj", projDir, "", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil); err != nil {
		t.Fatal(err)
	}
	blobRef, err := m.Sessions().Store().PutBlob("confidential.bin", "application/octet-stream", []byte("TOP SECRET BLOB BYTES FROM SHARER A"))
	if err != nil {
		t.Fatal(err)
	}
	sharedFilesOnly := "s_" + kernel.SessionPrefix(m.MachineID()) + "_01jshare0000000000000099"
	sharedFlushReinsert := "s_" + kernel.SessionPrefix(m.MachineID()) + "_01jshare0000000000000098"
	if _, err := m.Sessions().Store().Mutate(func(tx *kstore.Tx) error {
		for _, sid := range []string{sharedFilesOnly, sharedFlushReinsert} {
			if err := tx.PutSession(&sessionv1.Session{
				SessionId: sid,
				MachineId: m.MachineID(),
				ProjectId: "secproj",
				Workspace: identityv1.Workspace_WORKSPACE_IN_PLACE,
				Title:     "Files Session " + sid,
				Status:    sessionv1.SessionStatus_SESSION_STATUS_IDLE,
				CreatedBy: an.ownerID,
				CreatedAt: timestamppb.Now(),
				UpdatedAt: timestamppb.Now(),
			}); err != nil {
				return err
			}
		}
		return tx.PutTurnItem(&sessionv1.TurnItem{
			SessionId:   shared,
			ItemId:      "it_blob",
			RunId:       "run_1",
			Seq:         2,
			Text:        "see attachment",
			Attachments: []*sessionv1.AttachmentRef{blobRef},
		})
	}); err != nil {
		t.Fatal(err)
	}

	a, b := an.newDevice(), bo.newDevice()
	l.ready(a, b)
	sh1 := l.share(a, b, m.MachineID(), shared)
	sh2 := l.share(a, b, m.MachineID(), sharedFilesOnly)
	sh3 := l.share(a, b, m.MachineID(), sharedFlushReinsert)
	l.eventually("Bob sees all 3 shared sessions", func() bool {
		return len(b.state().SharedWithMe) == 3
	})

	if _, err := b.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared}); err != nil {
		t.Fatal(err)
	}
	dl1, err := b.sessions.DownloadBlob(bg, &sessionv1.DownloadBlobRequest{
		SessionId:  shared,
		BlobSha256: blobRef.BlobSha256,
	})
	if err != nil || string(dl1.Data) != "TOP SECRET BLOB BYTES FROM SHARER A" {
		t.Fatalf("initial DownloadBlob failed: %v %v", dl1, err)
	}

	boOwner := b.d.owner()
	boOwner.keepFiles(filesKey("list", m.MachineID(), sharedFilesOnly, "", ""), sharedFilesOnly, &sessionv1.ListFilesResponse{Dir: ""})
	var keptBefore int
	if err := boOwner.st.db.QueryRow(`SELECT COUNT(*) FROM session_files_kept WHERE session_id = ?`, sharedFilesOnly).Scan(&keptBefore); err != nil || keptBefore == 0 {
		t.Fatalf("expected session_files_kept > 0 before revoke, got %d (%v)", keptBefore, err)
	}

	boOwner.cacheDeltaOnlyEvent(sharedFlushReinsert, &sessionv1.SessionProjection{
		Session: &sessionv1.Session{
			SessionId: sharedFlushReinsert,
			MachineId: m.MachineID(),
			Title:     "LEAKED VIA FLUSH DIRTY PROJECTIONS",
			Status:    sessionv1.SessionStatus_SESSION_STATUS_IDLE,
			UpdatedAt: timestamppb.Now(),
		},
	}, &sessionv1.SessionEvent{Type: "turn.item.delta"})
	boOwner.projCacheMu.Lock()
	if boOwner.projFlushTimer != nil {
		boOwner.projFlushTimer.Stop()
		boOwner.projFlushTimer = nil
	}
	boOwner.projCacheMu.Unlock()

	for _, id := range []string{sh1, sh2, sh3} {
		if _, err := a.local.RevokeShare(bg, &localv1.RevokeShareRequest{ShareId: id}); err != nil {
			t.Fatal(err)
		}
	}
	l.eventually("all shares revoked on Bob", func() bool {
		return len(b.state().SharedWithMe) == 0 && boOwner.cachedProjectionOnly(shared) == nil
	})

	// 1. Blob is pruned from sessions_blobs and DownloadBlob refuses to serve it!
	var blobRows int
	if err := boOwner.st.db.QueryRow(`SELECT COUNT(*) FROM sessions_blobs WHERE sha256 = ?`, blobRef.BlobSha256).Scan(&blobRows); err != nil || blobRows != 0 {
		t.Fatalf("expected sessions_blobs row pruned on revoke, got count=%d err=%v", blobRows, err)
	}
	if _, err := b.sessions.DownloadBlob(bg, &sessionv1.DownloadBlobRequest{BlobSha256: blobRef.BlobSha256}); err == nil {
		t.Fatal("expected DownloadBlob to fail after share revocation")
	}
	// Even if an orphaned row exists in sessions_blobs, DownloadBlob must refuse to serve it without an active reference!
	_, _ = boOwner.st.db.Exec(`INSERT INTO sessions_blobs(sha256, name, mime_type, data, created_at) VALUES(?, 'orphan', 'text/plain', ?, 1)`,
		blobRef.BlobSha256, []byte("ORPHAN SECRET"))
	if _, err := b.sessions.DownloadBlob(bg, &sessionv1.DownloadBlobRequest{BlobSha256: blobRef.BlobSha256}); err == nil {
		t.Fatal("expected DownloadBlob to reject unreferenced orphaned blob in sessions_blobs")
	}

	// 2. session_files_kept is cleaned even when sessions_cache had no row!
	var keptAfter int
	if err := boOwner.st.db.QueryRow(`SELECT COUNT(*) FROM session_files_kept WHERE session_id = ?`, sharedFilesOnly).Scan(&keptAfter); err != nil || keptAfter != 0 {
		t.Fatalf("expected session_files_kept cleaned on revoke, got count=%d err=%v", keptAfter, err)
	}

	// 3. flushDirtyProjections does NOT re-insert the revoked session into sessions_cache or ListSessions!
	boOwner.flushDirtyProjections(false)
	var reinsertedCount int
	if err := boOwner.st.db.QueryRow(`SELECT COUNT(*) FROM sessions_cache WHERE session_id = ?`, sharedFlushReinsert).Scan(&reinsertedCount); err != nil || reinsertedCount != 0 {
		t.Fatalf("expected 0 rows in sessions_cache after flushDirtyProjections, got count=%d err=%v", reinsertedCount, err)
	}
	ownList, err := b.sessions.ListSessions(bg, &sessionv1.ListSessionsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(ownList.Sessions, func(s *sessionv1.Session) bool { return s.SessionId == sharedFlushReinsert }) {
		t.Fatalf("expected revoked session absent from Bob's ListSessions, got %v", ownList.Sessions)
	}
}

// TestRemoveDeviceOnSharerReissuesActiveShares verifies R5a:
// When Sharer A removes device A1 from device A2, RemoveDevice re-issues active shares signed by A1
// under A2's root key so Grantee B retains SharedWithMe and Machine M continues admitting B.
func TestRemoveDeviceOnSharerReissuesActiveShares(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")
	rootA2 := an.addSecondRoot("An-Mac-2")
	m, shared, _ := an.newMachine()

	a1 := an.newDeviceWithRoot(an.root, "An-Mac-1")
	a2 := an.newDeviceWithRoot(rootA2, "An-Mac-2")
	b := bo.newDevice()
	l.ready(a1, a2, b)

	l.share(a1, b, m.MachineID(), shared)
	l.eventually("B sees the shared session", func() bool {
		return len(b.state().SharedWithMe) == 1 && b.state().SharedWithMe[0].Online
	})
	if _, err := b.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared}); err != nil {
		t.Fatalf("B GetSession before RemoveDevice: %v", err)
	}

	a1KeyID := identity.KeyID(an.root.Public())
	if _, err := a2.local.RemoveDevice(bg, &localv1.RemoveDeviceRequest{KeyId: a1KeyID}); err != nil {
		t.Fatalf("A2 RemoveDevice(A1) failed: %v", err)
	}

	// Wait for A2's re-issued Share v2 to propagate to the relay and B.
	l.eventually("A2 sees re-issued Share v2", func() bool {
		return len(a2.state().Shares) == 1 && a2.state().Shares[0].Version == 2
	})
	b.d.owner().wakeRelay()

	boOwner := b.d.owner()
	ctl, _, err := boOwner.control(bg)
	if err != nil {
		t.Fatal(err)
	}
	withMe, err := ctl.ListSharedWithMe(bg, &relayv1.ListSharedWithMeRequest{})
	if err != nil || len(withMe.Shares) != 1 {
		t.Fatalf("relay ListSharedWithMe = %v, %v", withMe, err)
	}
	boOwner.mu.Lock()
	boTrust := boOwner.trust
	boOwner.mu.Unlock()
	if _, _, verifyErr := boOwner.shr.verifyShared(withMe.Shares[0], bo.ownerID, boTrust); verifyErr != nil {
		t.Fatalf("expected re-issued share to pass verifyShared after RemoveDevice(A1), got: %v", verifyErr)
	}
	l.eventually("B retains SharedWithMe and GetSession on Machine M after RemoveDevice(A1)", func() bool {
		if len(b.state().SharedWithMe) != 1 {
			return false
		}
		_, gErr := b.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared})
		return gErr == nil
	})
}

// TestRemoveDeviceOnGranteeKeepsActiveShares verifies R5b:
// When Grantee B has devices B1 and B2, B1 accepts an invite, and B2 later removes B1,
// verifyShared accepts B1's ShareRequest because B1's RequesterChain is a verified prefix of B's RootChain.
func TestRemoveDeviceOnGranteeKeepsActiveShares(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")
	rootB2 := bo.addSecondRoot("Bo-Mac-2")
	m, shared, _ := an.newMachine()

	a := an.newDevice()
	b1 := bo.newDeviceWithRoot(bo.root, "Bo-Mac-1")
	b2 := bo.newDeviceWithRoot(rootB2, "Bo-Mac-2")
	l.ready(a, b1, b2)

	l.share(a, b1, m.MachineID(), shared)
	l.eventually("Both B1 and B2 see the online shared session", func() bool {
		return len(b1.state().SharedWithMe) == 1 && b1.state().SharedWithMe[0].Online &&
			len(b2.state().SharedWithMe) == 1 && b2.state().SharedWithMe[0].Online
	})

	b1KeyID := identity.KeyID(bo.root.Public())
	if _, err := b2.local.RemoveDevice(bg, &localv1.RemoveDeviceRequest{KeyId: b1KeyID}); err != nil {
		t.Fatalf("B2 RemoveDevice(B1) failed: %v", err)
	}

	b2Owner := b2.d.owner()
	ctl, _, err := b2Owner.control(bg)
	if err != nil {
		t.Fatal(err)
	}
	withMe, err := ctl.ListSharedWithMe(bg, &relayv1.ListSharedWithMeRequest{})
	if err != nil || len(withMe.Shares) != 1 {
		t.Fatalf("relay ListSharedWithMe = %v, %v", withMe, err)
	}
	b2Owner.mu.Lock()
	b2Trust := b2Owner.trust
	b2Owner.mu.Unlock()
	if _, _, verifyErr := b2Owner.shr.verifyShared(withMe.Shares[0], bo.ownerID, b2Trust); verifyErr != nil {
		t.Fatalf("expected verifyShared to accept historical prefix chain after RemoveDevice(B1), got: %v", verifyErr)
	}
	b2Owner.shr.setWith(bg, withMe)
	l.eventually("B2 retains SharedWithMe and GetSession succeeds after removing B1", func() bool {
		if len(b2.state().SharedWithMe) != 1 {
			return false
		}
		_, gErr := b2.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared})
		return gErr == nil
	})
}

// TestDeleteSessionFailurePreservesActiveShares verifies R6a:
// A failed DeleteSession (e.g. FailedPrecondition) must NOT revoke shares of that session;
// once DeleteSession genuinely succeeds, shares ARE revoked.
func TestDeleteSessionFailurePreservesActiveShares(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")

	var mu sync.Mutex
	allowDelete := false
	var targetMID string
	mID := an.attachCustomMachine(&customMachineHandlers{
		onDelete: func(_ context.Context, _ *sessionv1.DeleteSessionRequest) (*sessionv1.DeleteSessionResponse, error) {
			mu.Lock()
			ok := allowDelete
			mu.Unlock()
			if !ok {
				return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("cannot delete active session"))
			}
			return &sessionv1.DeleteSessionResponse{}, nil
		},
		onGet: func(_ context.Context, req *sessionv1.GetSessionRequest) (*sessionv1.GetSessionResponse, error) {
			return &sessionv1.GetSessionResponse{
				Projection: &sessionv1.SessionProjection{
					Session: &sessionv1.Session{SessionId: req.SessionId, MachineId: targetMID, Title: "Still Alive"},
				},
			}, nil
		},
	})
	targetMID = mID
	failingSID := "s_" + kernel.SessionPrefix(mID) + "_01jfaildelete00000000001"

	a, b := an.newDevice(), bo.newDevice()
	l.ready(a, b)
	shareID := l.share(a, b, mID, failingSID)
	l.eventually("A and B both see active share", func() bool {
		return len(a.state().Shares) == 1 && len(b.state().SharedWithMe) == 1
	})

	_, delErr := a.sessions.DeleteSession(bg, &sessionv1.DeleteSessionRequest{SessionId: failingSID})
	if connect.CodeOf(delErr) != connect.CodeFailedPrecondition {
		t.Fatalf("expected FailedPrecondition from DeleteSession, got: %v", delErr)
	}

	time.Sleep(100 * time.Millisecond)
	rev, err := l.st.Revocations(an.ownerID)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(rev.GetRevokedShareIds(), shareID) || len(a.state().Shares) != 1 || len(b.state().SharedWithMe) != 1 {
		t.Fatalf("expected share %s to remain active when DeleteSession failed, rev=%v a=%d b=%d",
			shareID, rev.GetRevokedShareIds(), len(a.state().Shares), len(b.state().SharedWithMe))
	}

	// Now allow DeleteSession to succeed -> share must be revoked!
	mu.Lock()
	allowDelete = true
	mu.Unlock()
	if _, err := a.sessions.DeleteSession(bg, &sessionv1.DeleteSessionRequest{SessionId: failingSID}); err != nil {
		t.Fatalf("expected second DeleteSession to succeed, got: %v", err)
	}
	l.eventually("share revoked after DeleteSession succeeded", func() bool {
		r, _ := l.st.Revocations(an.ownerID)
		return slices.Contains(r.GetRevokedShareIds(), shareID) && len(a.state().Shares) == 0 && len(b.state().SharedWithMe) == 0
	})
}

// TestApproveShareRequestReusesExistingShareID verifies R6b:
// Approving a second invite for the same (person, machine, session) reuses the existing ShareId at Version+1
// so no hidden duplicate ShareId retains elevated privileges after ChangeShare or RevokeShare.
func TestApproveShareRequestReusesExistingShareID(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")

	drv := scripted.NewNamed("claude")
	m, err := machine.Open(machine.Config{
		DataDir:       filepath.Join(t.TempDir(), "machine"),
		WorkspaceMode: "none",
		Drivers:       map[string]rt.Driver{"claude": drv},
	})
	if err != nil {
		t.Fatal(err)
	}
	mCert, err := identity.Sign(&identityv1.MachineCert{
		OwnerId:          an.ownerID,
		MachineId:        m.MachineID(),
		MachinePublicKey: m.PublicKeySPKI(),
		IssuedAt:         timestamppb.Now(),
	}, an.root)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.st.PutMachineCert(an.ownerID, m.MachineID(), mCert); err != nil {
		t.Fatal(err)
	}
	if err := m.Install(an.ownerID, l.url, an.chain, mCert); err != nil {
		t.Fatal(err)
	}
	mctx, mcancel := context.WithCancel(bg)
	mdone := make(chan struct{})
	go func() { defer close(mdone); m.Run(mctx) }()
	t.Cleanup(func() { mcancel(); <-mdone; m.Close() })

	shared := "s_" + kernel.SessionPrefix(m.MachineID()) + "_01jr6bshare0000000000001"
	if _, err := m.Sessions().Store().Mutate(func(tx *kstore.Tx) error {
		if err := tx.PutSession(&sessionv1.Session{
			SessionId:      shared,
			MachineId:      m.MachineID(),
			Title:          "Duplicate Invite Shared",
			Status:         sessionv1.SessionStatus_SESSION_STATUS_IDLE,
			ModelSelection: &sessionv1.ModelSelection{InstanceId: "claude"},
			CreatedBy:      an.ownerID,
			CreatedAt:      timestamppb.Now(),
			UpdatedAt:      timestamppb.Now(),
		}); err != nil {
			return err
		}
		return tx.PutCheckpoint(&sessionv1.Checkpoint{
			CheckpointId: "ckpt_init",
			SessionId:    shared,
			CreatedAt:    timestamppb.Now(),
		})
	}); err != nil {
		t.Fatal(err)
	}

	a, b := an.newDevice(), bo.newDevice()
	l.ready(a, b)

	inv1, err := a.local.CreateShareInvite(bg, &localv1.CreateShareInviteRequest{
		MachineId: m.MachineID(),
		SessionId: shared,
		Role:      identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT,
	})
	if err != nil {
		t.Fatal(err)
	}
	inv2, err := a.local.CreateShareInvite(bg, &localv1.CreateShareInviteRequest{
		MachineId: m.MachineID(),
		SessionId: shared,
		Role:      identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: inv1.Link}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: inv2.Link}); err != nil {
		t.Fatal(err)
	}
	l.eventually("both requests arrive on A", func() bool { return len(a.state().Requests) == 2 })
	reqs := a.state().Requests
	ap1, err := a.local.ApproveShareRequest(bg, &localv1.ApproveShareRequestRequest{OfferId: reqs[0].OfferId})
	if err != nil {
		t.Fatal(err)
	}
	ap2, err := a.local.ApproveShareRequest(bg, &localv1.ApproveShareRequestRequest{OfferId: reqs[1].OfferId})
	if err != nil {
		t.Fatal(err)
	}
	if ap1.ShareId != ap2.ShareId {
		t.Fatalf("expected second ApproveShareRequest to reuse ShareId %s, got %s", ap1.ShareId, ap2.ShareId)
	}
	l.eventually("single ShareId v2 active on A and B", func() bool {
		return len(a.state().Shares) == 1 && a.state().Shares[0].Version == 2 && len(b.state().SharedWithMe) == 1
	})

	// 1. Downgrading ap1.ShareId to OBSERVER immediately blocks B's DispatchMessage!
	if _, err := a.local.ChangeShare(bg, &localv1.ChangeShareRequest{ShareId: ap1.ShareId, Role: identityv1.ShareRole_SHARE_ROLE_OBSERVER}); err != nil {
		t.Fatal(err)
	}
	l.eventually("B sees OBSERVER role", func() bool {
		return len(b.state().SharedWithMe) == 1 && b.state().SharedWithMe[0].Role == identityv1.ShareRole_SHARE_ROLE_OBSERVER
	})
	if _, err := b.sessions.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{SessionId: shared, Text: "say blocked after downgrade"}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("expected DispatchMessage denied after downgrading single ShareId, got: %v", err)
	}

	// 2. Revoking ap1.ShareId completely removes B's access!
	if _, err := a.local.RevokeShare(bg, &localv1.RevokeShareRequest{ShareId: ap1.ShareId}); err != nil {
		t.Fatal(err)
	}
	l.eventually("share revoked on B", func() bool { return len(b.state().SharedWithMe) == 0 })
	if _, err := b.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared}); err == nil {
		t.Fatal("expected GetSession denied after revoking single ShareId")
	}
}
