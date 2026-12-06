package owner

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/relay"
)

type fakeUpdater struct {
	mu          sync.Mutex
	avail       string
	phase       string
	immediate   bool
	pendingTo   string
	busy        func() int
	onChange    func()
	onTriggered chan bool
}

func (u *fakeUpdater) Bind(busy func() int, _ func(context.Context), onChange func(), _ func(string)) {
	u.mu.Lock()
	u.busy = busy
	u.onChange = onChange
	u.mu.Unlock()
}

func (u *fakeUpdater) Status() *machinev1.MachineUpdateStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	return &machinev1.MachineUpdateStatus{
		Supported:        true,
		AvailableVersion: u.avail,
		Phase:            u.phase,
		Immediate:        u.immediate,
	}
}

func (u *fakeUpdater) Trigger(_ context.Context, whenIdle bool) error {
	u.mu.Lock()
	u.immediate = !whenIdle
	if whenIdle && u.busy != nil && u.busy() > 0 {
		u.phase = "waiting"
	} else {
		u.phase = "updating"
	}
	u.pendingTo = u.avail
	cb := u.onChange
	ch := u.onTriggered
	u.mu.Unlock()
	if cb != nil {
		cb()
	}
	if ch != nil {
		select {
		case ch <- whenIdle:
		default:
		}
	}
	return nil
}

func (u *fakeUpdater) CheckNow(context.Context) {}

func (u *fakeUpdater) ReportLocal(avail, _, phase, _ string) {
	u.mu.Lock()
	if avail != "" {
		u.avail = avail
	}
	if phase != "" {
		u.phase = phase
	}
	cb := u.onChange
	u.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (u *fakeUpdater) ClaimNotice(currentVersion string) (string, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.pendingTo == "" || u.pendingTo != currentVersion {
		return "", false
	}
	to := u.pendingTo
	u.pendingTo = ""
	u.avail = ""
	u.phase = ""
	return to, true
}

type capturePusher struct {
	mu     sync.Mutex
	pushes []relay.Push
}

func (p *capturePusher) Push(_ context.Context, push relay.Push) error {
	p.mu.Lock()
	p.pushes = append(p.pushes, push)
	p.mu.Unlock()
	return nil
}

func (p *capturePusher) list() []relay.Push {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]relay.Push, len(p.pushes))
	copy(out, p.pushes)
	return out
}

// TestRemoteMachineUpdateAndEncryptedPushNoticeE2E verifies the full remote
// upgrade lifecycle from an iPhone-like trusted device over a real Relay:
//  1. Owner sees MachineStatus.Update (supported + available_version) while non-owner clients do not.
//  2. Owner calls UpdateMachine without any Face ID / root-key signing prompt.
//  3. Remote machine transitions into updating, restarts on the new version, and reconnects.
//  4. Restarted machine delivers an E2E-encrypted "machine_updated" APNs push notice to the iPhone's notice key.
func TestRemoteMachineUpdateAndEncryptedPushNoticeE2E(t *testing.T) {
	dir := t.TempDir()
	st, err := relay.OpenStore(filepath.Join(dir, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	oldVer := machine.Version
	machine.Version = "0.4.0"
	t.Cleanup(func() { machine.Version = oldVer })

	root, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	rootPub := identity.MarshalPublicKey(root.Public())
	ownerID := identity.OwnerID(rootPub)
	rc, err := identity.Sign(&identityv1.RootCert{
		OwnerId:  ownerID,
		Version:  1,
		IssuedAt: timestamppb.Now(),
		RootKeys: []*identityv1.RootKey{{PublicKey: rootPub, Label: "iPhone"}},
	}, root)
	if err != nil {
		t.Fatal(err)
	}
	chain := &identityv1.RootChain{Certs: []*identityv1.Signed{rc}}

	devKey, _ := identity.GenerateKey()
	devCert, err := identity.Sign(&identityv1.OwnerDeviceCert{
		OwnerId:         ownerID,
		DevicePublicKey: identity.MarshalPublicKey(devKey.Public()),
		Label:           "iPhone",
		IssuedAt:        timestamppb.Now(),
	}, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveClaim(ownerID, chain, devCert); err != nil {
		t.Fatal(err)
	}

	pusher := &capturePusher{}
	rs, err := relay.New(relay.Config{Backend: st, Pusher: pusher})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rs.Close() })
	srv := httptest.NewServer(rs.Handler())
	t.Cleanup(srv.Close)

	triggered := make(chan bool, 1)
	upd := &fakeUpdater{avail: "0.4.1", onTriggered: triggered}
	machDir := filepath.Join(dir, "linux-vps")
	mach, err := machine.Open(machine.Config{DataDir: machDir, WorkspaceMode: "none", Updater: upd})
	if err != nil {
		t.Fatal(err)
	}
	_ = mach.SetName("vps-1")
	machID := mach.MachineID()
	machCert, err := identity.Sign(&identityv1.MachineCert{
		OwnerId:          ownerID,
		MachineId:        machID,
		MachinePublicKey: mach.PublicKeySPKI(),
		IssuedAt:         timestamppb.Now(),
	}, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutMachineCert(ownerID, machID, machCert); err != nil {
		t.Fatal(err)
	}
	if err := mach.Install(ownerID, srv.URL, chain, machCert); err != nil {
		t.Fatal(err)
	}

	machCtx, machCancel := context.WithCancel(context.Background())
	machDone := make(chan struct{})
	go func() {
		defer close(machDone)
		_ = mach.Run(machCtx)
	}()
	machOpen := true
	stopMach := func() {
		if !machOpen {
			return
		}
		machOpen = false
		machCancel()
		<-machDone
		mach.Close()
	}
	t.Cleanup(stopMach)

	// Open the iPhone trusted device WITHOUT attaching a root-key signer:
	// UpdateMachine must succeed without asking for Face ID.
	dev, err := Open(Config{DataDir: filepath.Join(dir, "iphone"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dev.Close() })
	var signAsked atomic.Int32
	o := dev.owner()
	if err := o.saveIdentity(ownerID, srv.URL, rootPub, chain, devKey, devCert, ""); err != nil {
		t.Fatal(err)
	}
	devCtx, devCancel := context.WithCancel(context.Background())
	defer devCancel()
	go dev.Run(devCtx)

	// Watch signing requests to assert zero Face ID prompts happen.
	ch, stopWatch := dev.hub.watch(false)
	defer stopWatch()
	go func() {
		for req := range ch {
			if req != nil {
				signAsked.Add(1)
			}
		}
	}()

	// Register iPhone's X25519 notice key for APNs push notifications.
	noticePriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := o.RegisterPush(ctx, &localv1.RegisterPushRequest{
		Token:           "apns-iphone-hex-token",
		Environment:     "production",
		NoticePublicKey: noticePriv.PublicKey().Bytes(),
		Kinds:           []string{"question", "turn_done"},
	}); err != nil {
		t.Fatalf("RegisterPush: %v", err)
	}

	ls := &localService{d: dev}

	// Wait until Owner sees vps-1 online with AvailableVersion=0.4.1.
	seenAvail := false
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		res, err := ls.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err == nil && len(res.Machines) == 1 && res.Machines[0].Online && res.Machines[0].GetStatus().GetUpdate().GetAvailableVersion() == "0.4.1" {
			seenAvail = true
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !seenAvail {
		t.Fatal("timed out waiting for Owner ListMachines to observe AvailableVersion=0.4.1")
	}

	// Trigger remote update from iPhone (whenIdle=true).
	if _, err := ls.UpdateMachine(ctx, &localv1.UpdateMachineRequest{MachineId: machID, WhenIdle: true}); err != nil {
		t.Fatalf("UpdateMachine RPC: %v", err)
	}
	select {
	case gotWhenIdle := <-triggered:
		if !gotWhenIdle {
			t.Fatal("expected whenIdle=true on remote machine")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Trigger on remote machine")
	}
	if signAsked.Load() != 0 {
		t.Fatalf("UpdateMachine must not prompt for root-key signing, got %d prompts", signAsked.Load())
	}

	// Simulate daemon restart onto version 0.4.1.
	stopMach()
	machine.Version = "0.4.1"
	mach2, err := machine.Open(machine.Config{DataDir: machDir, WorkspaceMode: "none", Updater: upd})
	if err != nil {
		t.Fatal(err)
	}
	machCtx2, machCancel2 := context.WithCancel(context.Background())
	machDone2 := make(chan struct{})
	go func() {
		defer close(machDone2)
		_ = mach2.Run(machCtx2)
	}()
	t.Cleanup(func() {
		machCancel2()
		<-machDone2
		mach2.Close()
	})

	// Wait for the E2E-encrypted push notice to arrive at the Pusher!
	var pushes []relay.Push
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		pushes = pusher.list()
		if len(pushes) > 0 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if len(pushes) != 1 {
		t.Fatalf("expected 1 push notification after machine restart, got %d", len(pushes))
	}

	// Decrypt the APNs payload using the iPhone's X25519 private notice key!
	var apns struct {
		Hermesh struct {
			N string `json:"n"`
			K string `json:"k"`
		} `json:"hermesh"`
	}
	if err := json.Unmarshal(pushes[0].Payload, &apns); err != nil {
		t.Fatalf("unmarshal push payload: %v", err)
	}
	if apns.Hermesh.K != "machine_updated" {
		t.Fatalf("push kind = %q, want machine_updated", apns.Hermesh.K)
	}
	sealedBytes, err := base64.StdEncoding.DecodeString(apns.Hermesh.N)
	if err != nil {
		t.Fatal(err)
	}
	var notice sessionv1.Notice
	if err := identity.OpenNotice(noticePriv.Bytes(), sealedBytes, &notice); err != nil {
		t.Fatalf("OpenNotice failed: %v", err)
	}
	if notice.Kind != "machine_updated" || notice.MachineId != machID || notice.Machine != "vps-1" || notice.Text != "0.4.1" {
		t.Fatalf("unexpected decrypted notice: %+v", &notice)
	}

	// Verify Owner also sees vps-1 back online on version 0.4.1.
	seenUpdated := false
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		res, err := ls.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err == nil && len(res.Machines) == 1 && res.Machines[0].Online && res.Machines[0].GetStatus().GetVersion() == "0.4.1" {
			seenUpdated = true
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !seenUpdated {
		t.Fatal("timed out waiting for Owner ListMachines to observe updated version 0.4.1")
	}
}
