package machine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1/machinev1connect"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/session/v1/sessionv1connect"
	"github.com/hermeshai/hermesh/internal/kernel"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// person is an owner with one trusted device: its root key, chain, device
// key and device cert.
type person struct {
	t       *testing.T
	root    *identity.SoftwareKey
	ownerID string
	chain   *identityv1.RootChain
	device  *identity.SoftwareKey
	cert    *identityv1.Signed
}

func newPerson(t *testing.T) *person {
	t.Helper()
	root, _ := identity.GenerateKey()
	p := &person{t: t, root: root, ownerID: identity.OwnerID(identity.MarshalPublicKey(root.Public())), chain: &identityv1.RootChain{}}
	p.extend(root, root)
	p.device, p.cert = p.newDevice(root)
	return p
}

// extend appends the next root cert, listing devices, signed by signer.
func (p *person) extend(signer *identity.SoftwareKey, devices ...*identity.SoftwareKey) {
	p.t.Helper()
	rc := &identityv1.RootCert{OwnerId: p.ownerID, Version: uint64(len(p.chain.Certs) + 1), IssuedAt: timestamppb.Now()}
	for _, d := range devices {
		rc.RootKeys = append(rc.RootKeys, &identityv1.RootKey{PublicKey: identity.MarshalPublicKey(d.Public()), Platform: "macos"})
	}
	p.chain = &identityv1.RootChain{Certs: append(slices.Clone(p.chain.Certs), p.sign(rc, signer))}
}

func (p *person) sign(m proto.Message, signer identity.Signer) *identityv1.Signed {
	p.t.Helper()
	s, err := identity.Sign(m, signer)
	if err != nil {
		p.t.Fatal(err)
	}
	return s
}

// newDevice is a device key with its cert, signed by the root key signer.
func (p *person) newDevice(signer *identity.SoftwareKey) (*identity.SoftwareKey, *identityv1.Signed) {
	k, _ := identity.GenerateKey()
	return k, p.sign(&identityv1.OwnerDeviceCert{OwnerId: p.ownerID, DevicePublicKey: identity.MarshalPublicKey(k.Public()), IssuedAt: timestamppb.Now()}, signer)
}

// shareWorld is a machine paired with owner a, and b, a person a shares with.
type shareWorld struct {
	*harness
	a, b *person
}

func newShareWorld(t *testing.T, extra map[string]rt.Driver) *shareWorld {
	t.Helper()
	w := &shareWorld{harness: newHarnessWith(t, DefaultLimits(), extra), a: newPerson(t), b: newPerson(t)}
	n := w.n
	tr := identity.NewTrust(w.a.ownerID)
	if _, err := tr.AcceptRootChain(w.a.chain); err != nil {
		t.Fatal(err)
	}
	n.mu.Lock()
	n.ownerID, n.trust, n.machineName = w.a.ownerID, tr, "test-mac"
	n.machineCert = w.a.sign(&identityv1.MachineCert{OwnerId: w.a.ownerID, MachineId: n.machineID, MachinePublicKey: n.PublicKeySPKI(), IssuedAt: timestamppb.Now()}, w.a.root)
	n.mu.Unlock()
	w.p = &Principal{Kind: PrincipalOwner}
	return w
}

// share is a's share of session with b, as an observer, changed by edit.
func (w *shareWorld) share(id, session string, edit func(*identityv1.Share)) *identityv1.Signed {
	sh := &identityv1.Share{OwnerId: w.a.ownerID, ShareId: id, Version: 1,
		Grantee: &identityv1.Share_PersonOwnerId{PersonOwnerId: w.b.ownerID}, GranteeLabel: "Zhou",
		MachineId: w.n.machineID, Resource: &identityv1.Share_SessionId{SessionId: session},
		Role: identityv1.ShareRole_SHARE_ROLE_OBSERVER, NotBefore: timestamppb.Now()}
	if edit != nil {
		edit(sh)
	}
	return w.a.sign(sh, w.a.root)
}

// conn is an end-to-end connection to the machine.
type conn struct {
	hc      *transport.H2Client
	session sessionv1connect.SessionServiceClient
	machine machinev1connect.MachineServiceClient
}

// dial connects to the machine by the door via ("" is the relay's) with a
// device key and the credentials it presents.
func (w *shareWorld) dial(via string, key *identity.SoftwareKey, creds *identityv1.Credentials) (*conn, error) {
	ctx, cancel := context.WithCancel(context.Background())
	w.t.Cleanup(cancel)
	client := w.connect(func(server net.Conn) { w.n.serveTunnel(ctx, server, via, via == directTCP) })
	tr := identity.NewTrust(w.a.ownerID)
	if _, err := tr.AcceptRootChain(w.a.chain); err != nil {
		return nil, err
	}
	hctx, hcancel := context.WithTimeout(ctx, 5*time.Second)
	defer hcancel()
	tc, _, err := transport.ClientHandshake(hctx, client, key.CryptoSigner(), func() *identityv1.Credentials { return creds }, tr, w.n.machineID)
	if err != nil {
		client.Close()
		return nil, err
	}
	// TLS 1.3 reports the server's refusal of the client's certificate on first use.
	hc, err := transport.NewTunnelClient(tc)
	if err != nil {
		return nil, err
	}
	w.t.Cleanup(func() { hc.Close() })
	c := &conn{hc: hc, session: sessionv1connect.NewSessionServiceClient(hc, "https://machine"), machine: machinev1connect.NewMachineServiceClient(hc, "https://machine")}
	if _, err := c.machine.GetInfo(hctx, &machinev1.GetInfoRequest{}); err != nil {
		return nil, err
	}
	return c, nil
}

// connect is the client end of a loopback connection whose other end serve gets.
// directTCP is the direct door's via, as serveDirect passes it.
const directTCP = "direct TCP, not through the relay"

func (w *shareWorld) connect(serve func(net.Conn)) net.Conn {
	w.t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		w.t.Fatal(err)
	}
	defer ln.Close()
	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		w.t.Fatal(err)
	}
	server, err := ln.Accept()
	if err != nil {
		w.t.Fatal(err)
	}
	go serve(server)
	return client
}

func (w *shareWorld) visitorCreds(share *identityv1.Signed) *identityv1.Credentials {
	return &identityv1.Credentials{RootChain: w.b.chain, Subject: &identityv1.Credentials_DeviceCert{DeviceCert: w.b.cert}, Share: share}
}

// visit connects b's device under share, through the relay's door.
func (w *shareWorld) visit(share *identityv1.Signed) (*conn, error) {
	return w.dial("", w.b.device, w.visitorCreds(share))
}

func (w *shareWorld) mustVisit(share *identityv1.Signed) *conn {
	w.t.Helper()
	c, err := w.visit(share)
	if err != nil {
		w.t.Fatalf("visitor refused: %v", err)
	}
	return c
}

func (w *shareWorld) owner() *conn {
	w.t.Helper()
	c, err := w.dial("", w.a.device, &identityv1.Credentials{RootChain: w.a.chain, Subject: &identityv1.Credentials_DeviceCert{DeviceCert: w.a.cert}})
	if err != nil {
		w.t.Fatal(err)
	}
	return c
}

func code(err error) connect.Code {
	if err == nil {
		return 0
	}
	return connect.CodeOf(err)
}

var bg = context.Background()

// The RPCs a person a session is shared with may call, and no other
// (docs/collaboration.md §4.4.2). A new RPC is not theirs until it is added
// here and marked in its definition, both.
var visitorRPCs = []string{
	"hermesh.machine.v1.MachineService.GetInfo",
	"hermesh.machine.v1.MachineService.Watch",
	"hermesh.session.v1.SessionService.DownloadBlob",
	"hermesh.session.v1.SessionService.GetDiff",
	"hermesh.session.v1.SessionService.GetSession",
	"hermesh.session.v1.SessionService.ListCheckpoints",
	"hermesh.session.v1.SessionService.ListSessions",
	"hermesh.session.v1.SessionService.ReadFile",
	"hermesh.session.v1.SessionService.ReadFileBytes",
	"hermesh.session.v1.SessionService.ResolveFiles",
	"hermesh.session.v1.SessionService.SubscribeSession",
}

// collaboratorRPCs are those a collaborator reaches beside visitorRPCs
// (docs/collaboration-collaborator.md §5.4).
var collaboratorRPCs = []string{
	"hermesh.session.v1.SessionService.DispatchMessage",
	"hermesh.session.v1.SessionService.InterruptSession",
	"hermesh.session.v1.SessionService.ManageQueue",
	"hermesh.session.v1.SessionService.RespondRuntimeRequest",
	"hermesh.session.v1.SessionService.StopBackgroundTask",
	"hermesh.session.v1.SessionService.UpdateProposal",
	"hermesh.session.v1.SessionService.UploadBlob",
	"hermesh.machine.v1.MachineService.ListSessionModels",
}

// sessionAndMachineMethods is every RPC the machine serves.
func sessionAndMachineMethods(t *testing.T) []protoreflect.MethodDescriptor {
	t.Helper()
	var out []protoreflect.MethodDescriptor
	for _, file := range []string{"hermesh/machine/v1/machine.proto", "hermesh/session/v1/session.proto", "hermesh/her/v1/her.proto", "hermesh/screen/v1/screen.proto"} {
		fd, err := protoregistry.GlobalFiles.FindFileByPath(file)
		if err != nil {
			t.Fatal(err)
		}
		for i := range fd.Services().Len() {
			svc := fd.Services().Get(i)
			for j := range svc.Methods().Len() {
				out = append(out, svc.Methods().Get(j))
			}
		}
	}
	if len(out) < 60 {
		t.Fatalf("only %d RPCs found: the list of services is wrong", len(out))
	}
	return out
}

// Every RPC the machine serves, called as a visitor with an empty request:
// those not in visitorRPCs are refused as not permitted; those in it are
// not. The owner's device, by the same calls, is never refused that way.
func TestVisitorReachesOnlyItsRPCs(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("hello")
	w.wait(id, idle)
	visitor, owner := w.mustVisit(w.share("sh1", id, nil)), w.owner()

	var allowed []string
	for _, m := range sessionAndMachineMethods(t) {
		name := string(m.FullName())
		asVisitor, asOwner := callEmpty(visitor.hc, m), callEmpty(owner.hc, m)
		if code(asVisitor) != connect.CodePermissionDenied {
			allowed = append(allowed, name)
		}
		if slices.Contains(visitorRPCs, name) && code(asOwner) == connect.CodePermissionDenied {
			t.Errorf("%s refuses the owner: %v", name, asOwner)
		}
	}
	slices.Sort(allowed)
	if !slices.Equal(allowed, visitorRPCs) {
		t.Errorf("a visitor reaches\n  %s\nwant\n  %s", strings.Join(allowed, "\n  "), strings.Join(visitorRPCs, "\n  "))
	}
	// What the machine serves beside RPCs.
	res, err := visitor.hc.Get("https://machine/her/console/")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("her console answers a visitor with %d", res.StatusCode)
	}
}

// callEmpty calls method m with an empty request and returns its error.
func callEmpty(hc connect.HTTPClient, m protoreflect.MethodDescriptor) error {
	ctx, cancel := context.WithTimeout(bg, 5*time.Second)
	defer cancel()
	c := connect.NewClient[emptypb.Empty, emptypb.Empty](hc, "https://machine/"+string(m.Parent().FullName())+"/"+string(m.Name()))
	req := connect.NewRequest(&emptypb.Empty{})
	switch {
	case m.IsStreamingClient() && m.IsStreamingServer():
		s := c.CallBidiStream(ctx)
		s.Send(&emptypb.Empty{})
		s.CloseRequest()
		_, err := s.Receive()
		s.CloseResponse()
		return streamErr(err)
	case m.IsStreamingClient():
		s := c.CallClientStream(ctx)
		s.Send(&emptypb.Empty{})
		_, err := s.CloseAndReceive()
		return err
	case m.IsStreamingServer():
		s, err := c.CallServerStream(ctx, req)
		if err != nil {
			return err
		}
		defer s.Close()
		if s.Receive() {
			return nil
		}
		return s.Err()
	}
	_, err := c.CallUnary(ctx, req)
	return err
}

func streamErr(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// A visitor sees the shared session and nothing else of the machine.
func TestVisitorSeesOnlyTheSharedSession(t *testing.T) {
	w := newShareWorld(t, nil)
	shared, other := w.start("say shared work"), w.start("say other work")
	w.wait(shared, idle)
	w.wait(other, idle)
	v := w.mustVisit(w.share("sh1", shared, nil))

	list, err := v.session.ListSessions(bg, &sessionv1.ListSessionsRequest{IncludeArchived: true})
	if err != nil || len(list.Sessions) != 1 || list.Sessions[0].SessionId != shared {
		t.Fatalf("ListSessions = %v, %v", list.GetSessions(), err)
	}
	got, err := v.session.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared})
	if err != nil || len(got.Projection.Items) == 0 {
		t.Fatalf("GetSession(shared) = %v", err)
	}
	if len(got.Projection.ProviderSessions) != 0 {
		t.Fatal("a visitor got the agent's own session records")
	}
	if p, _ := w.owner().session.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared}); len(p.GetProjection().GetProviderSessions()) == 0 {
		t.Fatal("the test session has no provider session to hide")
	}
	if _, err := v.session.ListCheckpoints(bg, &sessionv1.ListCheckpointsRequest{SessionId: shared}); err != nil {
		t.Fatalf("ListCheckpoints(shared) = %v", err)
	}
	if _, err := v.session.GetDiff(bg, &sessionv1.GetDiffRequest{SessionId: shared}); code(err) == connect.CodePermissionDenied {
		t.Fatalf("GetDiff(shared) = %v", err)
	}

	// The same RPCs, pointed at a session that is not shared.
	for name, err := range map[string]error{
		"GetSession":      second(v.session.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: other})),
		"ListCheckpoints": second(v.session.ListCheckpoints(bg, &sessionv1.ListCheckpointsRequest{SessionId: other})),
		"GetDiff":         second(v.session.GetDiff(bg, &sessionv1.GetDiffRequest{SessionId: other})),
		"ResolveFiles":    second(v.session.ResolveFiles(bg, &sessionv1.ResolveFilesRequest{SessionId: other, Paths: []string{"a.txt"}})),
		"ReadFile":        second(v.session.ReadFile(bg, &sessionv1.ReadFileRequest{SessionId: other, Path: "a.txt"})),
		"ReadFileBytes":   second(v.session.ReadFileBytes(bg, &sessionv1.ReadFileBytesRequest{SessionId: other, Path: "a.txt"})),
		"DownloadBlob":    second(v.session.DownloadBlob(bg, &sessionv1.DownloadBlobRequest{BlobSha256: "turnitem:" + other + ":x:out"})),
		"SubscribeSession": func() error {
			s, err := v.session.SubscribeSession(bg, &sessionv1.SubscribeSessionRequest{SessionId: other})
			if err != nil {
				return err
			}
			defer s.Close()
			s.Receive()
			return s.Err()
		}(),
	} {
		if code(err) != connect.CodePermissionDenied {
			t.Errorf("%s of a session that is not shared: %v", name, err)
		}
	}

	// The machine's feed: the one session, its project's id alone, the
	// machine's name and version alone.
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	feed, err := v.machine.Watch(ctx, &machinev1.WatchRequest{})
	if err != nil || !feed.Receive() {
		t.Fatalf("Watch: %v %v", err, feed.Err())
	}
	first := feed.Msg()
	if len(first.Sessions) != 1 || first.Sessions[0].SessionId != shared {
		t.Fatalf("Watch sessions = %v", first.Sessions)
	}
	if want := []*machinev1.Project{{ProjectId: "demo"}}; len(first.Projects) != 1 || !proto.Equal(first.Projects[0], want[0]) {
		t.Fatalf("Watch projects = %v", first.Projects)
	}
	kind, _ := hostDevice()
	wantStatus := &machinev1.MachineStatus{Name: "test-mac", ProtocolVersion: transport.ProtocolVersion, Version: Version, DeviceKind: kind}
	if !proto.Equal(first.Status, wantStatus) || first.WorkSeq != 0 {
		t.Fatalf("Watch status = %v, work %d", first.Status, first.WorkSeq)
	}
	info, err := v.machine.GetInfo(bg, &machinev1.GetInfoRequest{Recheck: true, Limits: true})
	if err != nil || !proto.Equal(info.Status, wantStatus) {
		t.Fatalf("GetInfo = %v, %v", info, err)
	}

	// A session of the same project started later does not reach the visitor's feed.
	later := w.start("say later work")
	w.wait(later, idle)
	// ... while a change to the shared one does.
	w.send(shared, "say more")
	for {
		if !feed.Receive() {
			t.Fatalf("Watch ended: %v", feed.Err())
		}
		m := feed.Msg()
		for _, s := range m.Sessions {
			if s.SessionId != shared {
				t.Fatalf("the feed sent a visitor session %s", s.SessionId)
			}
		}
		if len(m.Projects) > 1 || len(m.DeletedSessionIds) > 0 {
			t.Fatalf("the feed sent a visitor %v %v", m.Projects, m.DeletedSessionIds)
		}
		if s := m.Sessions; len(s) == 1 && s[0].Status == idle && strings.Contains(s[0].Result, "more") {
			break
		}
	}
}

func second[T any](_ T, err error) error { return err }

// Stored content is the whole machine's: a visitor reads by digest only
// what the shared session refers to.
func TestVisitorDownloadsOnlySharedContent(t *testing.T) {
	w := newShareWorld(t, nil)
	put := func(name, text string) *sessionv1.AttachmentRef {
		ref, err := w.e.Store().PutBlob(name, "text/plain", []byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	mine, theirs := put("shared.txt", "attached to the shared session"), put("secret.txt", "attached to another session")
	if sum := sha256.Sum256([]byte("attached to another session")); theirs.BlobSha256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("a blob's digest is not its SHA-256: %s", theirs.BlobSha256)
	}
	start := func(ref *sessionv1.AttachmentRef) string {
		res, err := w.e.StartSession(bg, w.kp(), &sessionv1.StartSessionRequest{ProjectId: "demo",
			ModelSelection: &sessionv1.ModelSelection{InstanceId: "fake"}, InitialPrompt: "say read it", Attachments: []*sessionv1.AttachmentRef{ref}})
		if err != nil {
			t.Fatal(err)
		}
		return res.Session.SessionId
	}
	shared, other := start(mine), start(theirs)
	w.wait(shared, idle)
	w.wait(other, idle)
	v := w.mustVisit(w.share("sh1", shared, nil))

	got, err := v.session.DownloadBlob(bg, &sessionv1.DownloadBlobRequest{BlobSha256: mine.BlobSha256})
	if err != nil || string(got.Data) != "attached to the shared session" {
		t.Fatalf("the shared session's attachment: %v", err)
	}
	if _, err := v.session.DownloadBlob(bg, &sessionv1.DownloadBlobRequest{BlobSha256: theirs.BlobSha256, SessionId: shared}); code(err) != connect.CodeNotFound {
		t.Fatalf("another session's attachment, by its digest: %v", err)
	}
	// The owner still reads both.
	if _, err := w.owner().session.DownloadBlob(bg, &sessionv1.DownloadBlobRequest{BlobSha256: theirs.BlobSha256}); err != nil {
		t.Fatal(err)
	}
}

// A secret the session asks for never reaches a visitor: not while it
// waits, not once the owner typed it.
func TestVisitorNeverSeesASecret(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("ask-secret Deploy token|needed to deploy")
	sess := w.wait(id, waiting)
	v := w.mustVisit(w.share("sh1", id, nil))
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	events, err := v.session.SubscribeSession(ctx, &sessionv1.SubscribeSessionRequest{SessionId: id})
	if err != nil {
		t.Fatal(err)
	}
	const secret = "hunter2-very-secret-value"
	if _, err := w.owner().session.RespondRuntimeRequest(bg, &sessionv1.RespondRuntimeRequestRequest{SessionId: id, RequestId: sess.PendingRequestId, SecretValue: secret}); err != nil {
		t.Fatal(err)
	}
	w.said(id, "secret_received_len=25")
	var seen int
	for events.Receive() {
		ev := events.Msg()
		seen++
		if b, _ := proto.Marshal(ev); strings.Contains(string(b), secret) {
			t.Fatalf("event %q carries the secret", ev.Type)
		}
		if ev.GetSession().GetStatus() == idle && ev.Seq > sess.GetProgress().GetLastEventSeq() {
			break
		}
	}
	if seen < 3 {
		t.Fatalf("only %d events reached the visitor: %v", seen, events.Err())
	}
	proj, err := v.session.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: id})
	if b, _ := proto.Marshal(proj); err != nil || strings.Contains(string(b), secret) {
		t.Fatalf("the session as a visitor reads it carries the secret (%v)", err)
	}
	// The visitor saw that a secret was asked for, and cannot answer it.
	if !strings.Contains(proj.String(), "Deploy token") {
		t.Fatal("the request itself is not shown to the visitor")
	}
	if _, err := v.session.RespondRuntimeRequest(bg, &sessionv1.RespondRuntimeRequestRequest{SessionId: id, RequestId: sess.PendingRequestId, Decline: true}); code(err) != connect.CodePermissionDenied {
		t.Fatalf("a visitor answered a request: %v", err)
	}
}

// What a machine refuses at the handshake.
func TestVisitorRefused(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("hello")
	w.wait(id, idle)
	c := newPerson(t)
	other, _ := identity.GenerateKey()
	// A share a signed for one session, its body changed afterwards to name another.
	tampered := w.share("x13", id, nil)
	if sh := (&identityv1.Share{}); proto.Unmarshal(tampered.Body, sh) != nil {
		t.Fatal("reading the share")
	} else {
		sh.Resource = &identityv1.Share_SessionId{SessionId: w.start("another")}
		tampered.Body, _ = proto.Marshal(sh)
	}

	for name, tc := range map[string]struct {
		via   string
		key   *identity.SoftwareKey
		creds *identityv1.Credentials
	}{
		"a project": {"", w.b.device, w.visitorCreds(w.share("x2", id, func(s *identityv1.Share) {
			s.Resource = &identityv1.Share_ProjectId{ProjectId: "demo"}
		}))},
		"the whole machine": {"", w.b.device, w.visitorCreds(w.share("x3", id, func(s *identityv1.Share) {
			s.Resource = &identityv1.Share_WholeMachine{WholeMachine: true}
		}))},
		"a team": {"", w.b.device, w.visitorCreds(w.share("x4", id, func(s *identityv1.Share) {
			s.Grantee = &identityv1.Share_TeamId{TeamId: "t1"}
		}))},
		"another machine's share":       {"", w.b.device, w.visitorCreds(w.share("x5", id, func(s *identityv1.Share) { s.MachineId = "m_other" }))},
		"expired":                       {"", w.b.device, w.visitorCreds(w.share("x6", id, func(s *identityv1.Share) { s.ExpiresAt = timestamppb.New(time.Now().Add(-time.Hour)) }))},
		"signed by the visitor":         {"", w.b.device, w.visitorCreds(w.b.sign(&identityv1.Share{OwnerId: w.a.ownerID, ShareId: "x7", Version: 1, Grantee: &identityv1.Share_PersonOwnerId{PersonOwnerId: w.b.ownerID}, MachineId: w.n.machineID, Resource: &identityv1.Share_SessionId{SessionId: id}, Role: identityv1.ShareRole_SHARE_ROLE_OBSERVER}, w.b.root))},
		"another person with b's share": {"", c.device, &identityv1.Credentials{RootChain: c.chain, Subject: &identityv1.Credentials_DeviceCert{DeviceCert: c.cert}, Share: w.share("x8", id, nil)}},
		"a key b's cert does not name":  {"", other, w.visitorCreds(w.share("x9", id, nil))},
		"by this computer's own door":   {"from this computer, not through the relay", w.b.device, w.visitorCreds(w.share("x10", id, nil))},
		"b's device without a share":    {"", w.b.device, &identityv1.Credentials{RootChain: w.b.chain, Subject: &identityv1.Credentials_DeviceCert{DeviceCert: w.b.cert}}},
		"directly, without a share":     {directTCP, w.b.device, &identityv1.Credentials{RootChain: w.b.chain, Subject: &identityv1.Credentials_DeviceCert{DeviceCert: w.b.cert}}},
		"directly, another person":      {directTCP, c.device, &identityv1.Credentials{RootChain: c.chain, Subject: &identityv1.Credentials_DeviceCert{DeviceCert: c.cert}, Share: w.share("x11", id, nil)}},
		"directly, expired":             {directTCP, w.b.device, w.visitorCreds(w.share("x12", id, func(s *identityv1.Share) { s.ExpiresAt = timestamppb.New(time.Now().Add(-time.Hour)) }))},
		"changed after it was signed":   {"", w.b.device, w.visitorCreds(tampered)},
	} {
		if _, err := w.dial(tc.via, tc.key, tc.creds); err == nil {
			t.Errorf("%s: let in", name)
		}
	}
	// None of it touched the owner's own trust, and b is still let in by a good share.
	if w.n.currentTrust().RootVersion() != 1 || w.n.currentTrust().OwnerID() != w.a.ownerID {
		t.Fatal("the owner's trust changed")
	}
	w.mustVisit(w.share("ok", id, nil))

	// The direct door lets b in under a good share, to the shared session alone.
	v, err := w.dial(directTCP, w.b.device, w.visitorCreds(w.share("direct", id, nil)))
	if err != nil {
		t.Fatalf("a visitor was refused by the direct door: %v", err)
	}
	if _, err := v.session.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: id}); err != nil {
		t.Fatalf("the shared session, directly: %v", err)
	}
	// And is told where the direct doors are, as the owner's devices are.
	own := w.n.Status()
	if st, err := v.machine.GetInfo(bg, &machinev1.GetInfoRequest{}); err != nil ||
		!slices.Equal(st.Status.GetDirectAddrs(), own.DirectAddrs) || !slices.Equal(st.Status.GetDirectQuicAddrs(), own.DirectQuicAddrs) {
		t.Fatalf("a visitor is not told where the direct doors are (%v)", err)
	}
}

// A conversation with Her is the owner's alone, whatever a share says.
func TestVisitorNeverSeesHer(t *testing.T) {
	w := newShareWorld(t, map[string]rt.Driver{"her": scripted.NewNamed("her")})
	res, err := w.e.StartSession(bg, kernel.OwnerPrincipal("owner", "Owner"), &sessionv1.StartSessionRequest{ProjectId: "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "her"}, InitialPrompt: "say hi"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Session.SessionId
	v := w.mustVisit(w.share("sh1", id, nil))
	if _, err := v.session.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: id}); code(err) != connect.CodePermissionDenied {
		t.Fatalf("GetSession of a conversation with Her: %v", err)
	}
	if list, err := v.session.ListSessions(bg, &sessionv1.ListSessionsRequest{IncludeArchived: true}); err != nil || len(list.Sessions) != 0 {
		t.Fatalf("ListSessions = %v, %v", list.GetSessions(), err)
	}
}

// waitClosed waits for the machine to close c's connection.
func waitClosed(t *testing.T, c *conn) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(bg, time.Second)
		_, err := c.session.ListSessions(ctx, &sessionv1.ListSessionsRequest{})
		cancel()
		if err != nil && code(err) != connect.CodePermissionDenied {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the connection is still open")
}

// Revoking a share cuts its visitor off at once, and keeps them out: by
// the machine alone, whatever the relay does afterwards.
func TestShareRevoked(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("hello")
	w.wait(id, idle)
	share := w.share("sh1", id, nil)
	v := w.mustVisit(share)
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	events, err := v.session.SubscribeSession(ctx, &sessionv1.SubscribeSessionRequest{SessionId: id})
	if err != nil || !events.Receive() {
		t.Fatalf("subscribe: %v", err)
	}

	// The owner's device pushes the revocation end to end, past the relay.
	if _, err := machinev1connect.NewMachineAdminServiceClient(w.owner().hc, "https://machine").PushRevocations(bg,
		&machinev1.PushRevocationsRequest{Revocations: &identityv1.RevocationList{OwnerId: w.a.ownerID, RevokedShareIds: []string{"sh1"}}}); err != nil {
		t.Fatal(err)
	}
	for events.Receive() {
	}
	if events.Err() == nil {
		t.Fatal("the visitor's event stream ended without an error")
	}
	waitClosed(t, v)
	if _, err := w.visit(share); err == nil {
		t.Fatal("a revoked share was let in again")
	}
	// The relay sending the share again changes nothing.
	w.n.acceptShares(&relayv1.MachineShares{Shares: []*identityv1.Signed{share}, VisitorChains: []*identityv1.RootChain{w.b.chain}})
	if _, err := w.visit(share); err == nil {
		t.Fatal("a revoked share was let in after the relay sent it again")
	}
	// It is still refused by a machine that restarted.
	stored := &identityv1.RevocationList{}
	if ok, _ := w.n.st.GetProto(kRevocations, stored); !ok || !slices.Contains(stored.RevokedShareIds, "sh1") {
		t.Fatal("the revocation is not stored")
	}
}

// For one share a machine accepts only the newest version it has seen.
func TestShareOlderVersionRefused(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("hello")
	w.wait(id, idle)
	v1 := w.share("sh1", id, nil)
	v2 := w.share("sh1", id, func(s *identityv1.Share) { s.Version = 2 })
	old := w.mustVisit(v1)
	w.mustVisit(v2)
	if _, err := w.visit(v1); err == nil {
		t.Fatal("version 1 was let in after version 2 was seen")
	}
	// The connection made under version 1 is refused on its next call.
	if _, err := old.session.ListSessions(bg, &sessionv1.ListSessionsRequest{}); code(err) != connect.CodePermissionDenied {
		t.Fatalf("a call under the older version: %v", err)
	}
	// The owner raises the least version: version 2 goes too.
	w.n.applyRevocations(&identityv1.RevocationList{MinShareVersions: map[string]uint64{"sh1": 3}})
	if _, err := w.visit(v2); err == nil {
		t.Fatal("version 2 was let in under a least version of 3")
	}
}

// A device its person removed is refused once the machine has their longer chain.
func TestVisitorRemovedDeviceRefused(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("hello")
	w.wait(id, idle)
	share := w.share("sh1", id, nil)
	// b has a second trusted device, which made its own device key.
	second, _ := identity.GenerateKey()
	w.b.extend(w.b.root, w.b.root, second)
	lostKey, lostCert := w.b.newDevice(second)
	lostCreds := &identityv1.Credentials{RootChain: w.b.chain, Subject: &identityv1.Credentials_DeviceCert{DeviceCert: lostCert}, Share: share}
	lost, err := w.dial("", lostKey, lostCreds)
	if err != nil {
		t.Fatal(err)
	}
	first := w.mustVisit(share) // b's first device, under the same share

	// b removes the second device; the relay passes the longer chain on.
	w.b.extend(w.b.root, w.b.root)
	w.n.acceptShares(&relayv1.MachineShares{Shares: []*identityv1.Signed{share}, VisitorChains: []*identityv1.RootChain{w.b.chain}})
	waitClosed(t, lost)
	waitClosed(t, first) // every device of b's connects again, to be checked against the chain as it is
	if _, err := w.dial("", lostKey, lostCreds); err == nil {
		t.Fatal("the removed device was let in again")
	}
	w.mustVisit(share)

	// The chain is stored: a machine that restarted still refuses the device.
	stored := &relayv1.MachineShares{}
	if ok, _ := w.n.st.GetProto(kShares, stored); !ok || len(stored.VisitorChains) != 1 || len(stored.VisitorChains[0].Certs) != 3 {
		t.Fatalf("stored visitor chains = %v", stored.VisitorChains)
	}
	// A chain for someone no share is with is not taken from the relay.
	c := newPerson(t)
	w.n.acceptShares(&relayv1.MachineShares{Shares: []*identityv1.Signed{share}, VisitorChains: []*identityv1.RootChain{w.b.chain, c.chain}})
	w.n.mu.Lock()
	_, known := w.n.visitors[c.ownerID]
	w.n.mu.Unlock()
	if known {
		t.Fatal("the machine keeps a chain for a stranger")
	}
}

// The shares the relay sends tell a machine which other sessions a visitor
// may see, without the visitor connecting again; only owner-signed ones count.
func TestSharesFromTheRelay(t *testing.T) {
	w := newShareWorld(t, nil)
	one, two, three := w.start("say one"), w.start("say two"), w.start("say three")
	for _, id := range []string{one, two, three} {
		w.wait(id, idle)
	}
	v := w.mustVisit(w.share("sh1", one, nil))
	ids := func() []string {
		list, err := v.session.ListSessions(bg, &sessionv1.ListSessionsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range list.Sessions {
			out = append(out, s.SessionId)
		}
		slices.Sort(out)
		return out
	}
	forged := w.b.sign(&identityv1.Share{OwnerId: w.a.ownerID, ShareId: "sh3", Version: 1, Grantee: &identityv1.Share_PersonOwnerId{PersonOwnerId: w.b.ownerID},
		MachineId: w.n.machineID, Resource: &identityv1.Share_SessionId{SessionId: three}, Role: identityv1.ShareRole_SHARE_ROLE_OBSERVER}, w.b.root)
	c := newPerson(t)
	forOther := w.share("sh4", three, func(s *identityv1.Share) { s.Grantee = &identityv1.Share_PersonOwnerId{PersonOwnerId: c.ownerID} })
	w.n.acceptShares(&relayv1.MachineShares{Shares: []*identityv1.Signed{w.share("sh1", one, nil), w.share("sh2", two, nil), forged, forOther}})
	want := []string{one, two}
	slices.Sort(want)
	if got := ids(); !slices.Equal(got, want) {
		t.Fatalf("sessions = %v, want %v", got, want)
	}
	// One of them is revoked: gone on the next call.
	w.n.applyRevocations(&identityv1.RevocationList{RevokedShareIds: []string{"sh2"}})
	if got := ids(); !slices.Equal(got, []string{one}) {
		t.Fatalf("sessions after revoking = %v", got)
	}
}

// No more than maxShareTunnels connections under one share.
func TestShareTunnelLimit(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("hello")
	w.wait(id, idle)
	share := w.share("sh1", id, nil)
	for range maxShareTunnels {
		w.mustVisit(share)
	}
	if _, err := w.visit(share); err == nil {
		t.Fatal("one connection too many was let in")
	}
	w.owner() // the owner's devices are not counted
}

// Who has a shared session open (docs/collaboration.md §3.4).
func TestSessionPresence(t *testing.T) {
	w := newShareWorld(t, nil)
	id, other := w.start("hello"), w.start("hello")
	w.wait(id, idle)
	w.wait(other, idle)
	c := newPerson(t)
	share := w.share("sh1", id, nil)
	w.n.acceptShares(&relayv1.MachineShares{Shares: []*identityv1.Signed{share,
		w.share("sh2", id, func(s *identityv1.Share) {
			s.Grantee, s.GranteeLabel = &identityv1.Share_PersonOwnerId{PersonOwnerId: c.ownerID}, "Gu"
		}),
		w.share("sh3", other, func(s *identityv1.Share) {
			s.Grantee, s.GranteeLabel = &identityv1.Share_PersonOwnerId{PersonOwnerId: c.ownerID}, "Gu"
		})}})
	owner, v := w.owner(), w.mustVisit(share)

	watch := func(c *conn) (func(what string, ok func(*machinev1.SessionPresenceList) bool) *machinev1.SessionPresenceList, context.CancelFunc) {
		ctx, cancel := context.WithCancel(bg)
		feed, err := c.machine.Watch(ctx, &machinev1.WatchRequest{})
		if err != nil {
			t.Fatal(err)
		}
		var last *machinev1.SessionPresenceList
		return func(what string, ok func(*machinev1.SessionPresenceList) bool) *machinev1.SessionPresenceList {
			t.Helper()
			deadline := time.AfterFunc(10*time.Second, cancel)
			defer deadline.Stop()
			for last == nil || !ok(last) {
				if !feed.Receive() {
					t.Fatalf("%s: never; last presence %v (%v)", what, last, feed.Err())
				}
				if p := feed.Msg().Presence; p != nil {
					last = p
				}
			}
			return last
		}, cancel
	}
	viewer := func(l *machinev1.SessionPresenceList, session, person string) *machinev1.SessionViewer {
		for _, s := range l.GetSessions() {
			for _, vw := range s.Viewers {
				if s.SessionId == session && vw.OwnerId == person {
					return vw
				}
			}
		}
		return nil
	}
	ownerSees, stopOwner := watch(owner)
	defer stopOwner()
	visitorSees, stopVisitor := watch(v)
	defer stopVisitor()

	// Nobody has it open yet. The owner's devices get every shared session, with each share's id.
	p := ownerSees("the first list", func(l *machinev1.SessionPresenceList) bool { return len(l.Sessions) == 2 })
	if vw := viewer(p, id, w.b.ownerID); vw == nil || vw.Online || vw.Label != "Zhou" || vw.ShareId != "sh1" || vw.LastSeen != nil {
		t.Fatalf("the owner's list = %v", p)
	}
	// The visitor gets the session shared with them, the other person it is shared with too, and no share ids.
	p = visitorSees("the first list", func(l *machinev1.SessionPresenceList) bool { return len(l.Sessions) > 0 })
	if len(p.Sessions) != 1 || p.Sessions[0].SessionId != id || p.Sessions[0].OwnerOnline || len(p.Sessions[0].Viewers) != 2 {
		t.Fatalf("the visitor's list = %v", p)
	}
	if vw := viewer(p, id, c.ownerID); vw == nil || vw.Label != "Gu" || vw.ShareId != "" || vw.Online {
		t.Fatalf("the visitor's list = %v", p)
	}

	// The visitor opens the session: online for both.
	vctx, vstop := context.WithCancel(bg)
	if _, err := v.session.SubscribeSession(vctx, &sessionv1.SubscribeSessionRequest{SessionId: id}); err != nil {
		t.Fatal(err)
	}
	ownerSees("the visitor online", func(l *machinev1.SessionPresenceList) bool { return viewer(l, id, w.b.ownerID).GetOnline() })
	visitorSees("themself online", func(l *machinev1.SessionPresenceList) bool { return viewer(l, id, w.b.ownerID).GetOnline() })

	// The owner opens it: the visitor sees the owner online.
	octx, ostop := context.WithCancel(bg)
	if _, err := owner.session.SubscribeSession(octx, &sessionv1.SubscribeSessionRequest{SessionId: id}); err != nil {
		t.Fatal(err)
	}
	visitorSees("the owner online", func(l *machinev1.SessionPresenceList) bool { return l.Sessions[0].OwnerOnline })
	ostop()
	visitorSees("the owner gone", func(l *machinev1.SessionPresenceList) bool { return !l.Sessions[0].OwnerOnline })

	// The visitor closes it: offline, and the owner alone learns when they last looked.
	vstop()
	p = ownerSees("the visitor gone", func(l *machinev1.SessionPresenceList) bool {
		vw := viewer(l, id, w.b.ownerID)
		return !vw.GetOnline() && vw.GetLastSeen() != nil
	})
	if since := time.Since(viewer(p, id, w.b.ownerID).LastSeen.AsTime()); since < 0 || since > time.Minute {
		t.Fatalf("last seen %v ago", since)
	}
	p = visitorSees("themself gone", func(l *machinev1.SessionPresenceList) bool { return !viewer(l, id, w.b.ownerID).GetOnline() })
	for _, vw := range p.Sessions[0].Viewers {
		if vw.LastSeen != nil {
			t.Fatal("a visitor learned when someone last looked")
		}
	}
	// An agent's feed carries no one.
	if l := w.n.presenceFor(&Principal{Kind: PrincipalClient, ClientID: "c_test", Grant: &identityv1.Grant{ProjectIds: []string{"*"}}}); len(l.Sessions) != 0 {
		t.Fatalf("an agent's list = %v", l)
	}
}

// The direct QUIC door lets a visitor in under a good share, as the TCP one does.
func TestVisitorByDirectQUIC(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("hello")
	w.wait(id, idle)
	ctx, cancel := context.WithCancel(bg)
	t.Cleanup(cancel)
	ep, err := transport.ListenQUICEndpointVisitors("udp4", "127.0.0.1:0", w.n.currentKey().CryptoSigner(), w.n.credentials, w.n.currentTrust(), w.n.visitorTrust, w.n.acceptDirectQUIC)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ep.Close() })
	go func() {
		for {
			qc, err := ep.Accept(ctx)
			if err != nil {
				return
			}
			go w.n.serveQUICTunnel(ctx, qc, "direct QUIC, not through the relay")
		}
	}()
	tr := identity.NewTrust(w.a.ownerID)
	if _, err := tr.AcceptRootChain(w.a.chain); err != nil {
		t.Fatal(err)
	}
	dial := func(creds *identityv1.Credentials) (sessionv1connect.SessionServiceClient, error) {
		dctx, dcancel := context.WithTimeout(ctx, 5*time.Second)
		defer dcancel()
		h3, _, err := transport.DialQUIC(dctx, ep.Addr().String(), w.b.device.CryptoSigner(), func() *identityv1.Credentials { return creds }, tr, w.n.machineID)
		if err != nil {
			return nil, err
		}
		t.Cleanup(func() { h3.Close() })
		s := sessionv1connect.NewSessionServiceClient(h3, "https://machine")
		_, err = s.GetSession(dctx, &sessionv1.GetSessionRequest{SessionId: id})
		return s, err
	}
	if _, err := dial(w.visitorCreds(w.share("q1", id, nil))); err != nil {
		t.Fatalf("a visitor was refused by the direct QUIC door: %v", err)
	}
	if _, err := dial(&identityv1.Credentials{RootChain: w.b.chain, Subject: &identityv1.Credentials_DeviceCert{DeviceCert: w.b.cert}}); err == nil {
		t.Fatal("b's device without a share was let in by the direct QUIC door")
	}
	if _, err := dial(w.visitorCreds(w.share("q2", id, func(s *identityv1.Share) { s.ExpiresAt = timestamppb.New(time.Now().Add(-time.Hour)) }))); err == nil {
		t.Fatal("an expired share was let in by the direct QUIC door")
	}
}

// A session shared later reaches the visitor's open feed, which sends only
// the sessions that changed.
func TestNewShareReachesAnOpenWatch(t *testing.T) {
	w := newShareWorld(t, nil)
	one, two := w.start("say one"), w.start("say two")
	w.wait(one, idle)
	w.wait(two, idle)
	w.n.acceptShares(&relayv1.MachineShares{Shares: []*identityv1.Signed{w.share("sh1", one, nil)}})
	v := w.mustVisit(w.share("sh1", one, nil))
	ctx, cancel := context.WithTimeout(bg, 10*time.Second)
	defer cancel()
	feed, err := v.machine.Watch(ctx, &machinev1.WatchRequest{})
	if err != nil || !feed.Receive() || len(feed.Msg().Sessions) != 1 {
		t.Fatalf("Watch: %v %v", err, feed.Err())
	}
	w.n.acceptShares(&relayv1.MachineShares{Shares: []*identityv1.Signed{w.share("sh1", one, nil), w.share("sh2", two, nil)}})
	for feed.Receive() {
		if slices.ContainsFunc(feed.Msg().Sessions, func(s *sessionv1.Session) bool { return s.SessionId == two }) {
			return
		}
	}
	t.Fatalf("the feed never sent the session shared later: %v", feed.Err())
}
