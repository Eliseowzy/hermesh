package owner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/local/v1/localv1connect"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/session/v1/sessionv1connect"
	"github.com/hermeshai/hermesh/internal/machine"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/relay"
)

// Remote control ("远程控制") lets the owner's other devices and agents use
// this device's machine; off, the machine still runs for this device: its
// mesh is paused, not the machine. Signing in again leaves it off, and on
// again needs no second signature once the machine is paired.
func TestRemoteControlKeepsLocalUse(t *testing.T) {
	dir := t.TempDir()
	repoDir := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := Open(Config{
		DataDir: filepath.Join(dir, "owner"),
		MachineConfig: machine.Config{
			WorkspaceMode: "none",
			Drivers:       map[string]rt.Driver{"scripted": scripted.NewDriver()},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		d.Run(runCtx)
	}()
	t.Cleanup(func() {
		cancelRun()
		<-runDone
		d.Close()
	})
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	apiSrv := httptest.NewUnstartedServer(d.LocalHandler())
	apiSrv.Config.Protocols = &protocols
	apiSrv.Start()
	t.Cleanup(apiSrv.Close)
	lc := localv1connect.NewLocalServiceClient(apiSrv.Client(), apiSrv.URL)
	sc := sessionv1connect.NewSessionServiceClient(apiSrv.Client(), apiSrv.URL)
	ctx := context.Background()

	status := func() *localv1.GetStatusResponse {
		st, err := lc.GetStatus(ctx, &localv1.GetStatusRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	local := func() *machine.Machine {
		o := d.owner()
		o.mu.Lock()
		defer o.mu.Unlock()
		return o.localMachine
	}
	waitFor("the standalone machine", func() bool { st := status(); return st.LocalMachineEnabled && st.LocalMachineId != "" })
	machineID := status().LocalMachineId

	rs, err := relay.New(relay.Config{DataDir: filepath.Join(dir, "relay")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rs.Close() })
	relaySrv := httptest.NewServer(rs.Handler())
	t.Cleanup(relaySrv.Close)
	claim, err := rs.ClaimCode()
	if err != nil {
		t.Fatal(err)
	}
	rootKey, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	signed := 0
	signCtx, cancelSign := context.WithCancel(ctx)
	t.Cleanup(cancelSign)
	go func() {
		stream, sErr := lc.WatchSigningRequests(signCtx, &localv1.WatchSigningRequestsRequest{})
		if sErr != nil {
			return
		}
		defer stream.Close()
		for stream.Receive() {
			req := stream.Msg()
			signed++
			sig, _ := rootKey.SignMessage(req.Message)
			_, _ = lc.CompleteSigningRequest(signCtx, &localv1.CompleteSigningRequestRequest{RequestId: req.RequestId, Signature: sig})
		}
	}()

	// Set up without making this Mac an environment: its machine runs on,
	// unpaired, for this device alone.
	if _, err := lc.Setup(ctx, &localv1.SetupRequest{RelayUrl: relaySrv.URL, ClaimCode: claim, RootPublicKey: identity.MarshalPublicKey(rootKey.Public()),
		RootLabel: "test-mac", RootPlatform: "macos"}); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if st := status(); !st.Initialized || !st.LocalMachineEnabled || st.LocalMachineId != machineID || st.RemoteControl {
		t.Fatalf("after Setup without this Mac: %+v", st)
	}
	if local().Paired() {
		t.Fatal("this Mac's machine was paired without remote control")
	}
	// Erasing everything lists the Mac once: its machine, which no relay
	// reaches to say it erased, goes with it.
	erase, err := lc.EraseStatus(ctx, &localv1.EraseStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(erase.Items) != 1 || erase.Items[0].Kind != "device" || !erase.Items[0].ThisDevice {
		t.Fatalf("what an erase reaches: %v", erase.Items)
	}

	// On: paired with one signature, and reachable.
	signedBefore := signed
	if _, err := lc.SetLocalMachine(ctx, &localv1.SetLocalMachineRequest{Enabled: true, MachineName: "solo-mac"}); err != nil {
		t.Fatalf("remote control on: %v", err)
	}
	if signed != signedBefore+1 {
		t.Fatalf("turning remote control on signed %d times, want 1", signed-signedBefore)
	}
	if st := status(); !st.RemoteControl || st.LocalMachineId != machineID {
		t.Fatalf("after remote control on: %+v", st)
	}
	waitFor("the machine to reach the relay", func() bool { return local().Connected() })

	// Off: the same machine runs on, its mesh paused, and takes sessions here.
	if _, err := lc.SetLocalMachine(ctx, &localv1.SetLocalMachineRequest{Enabled: false}); err != nil {
		t.Fatalf("remote control off: %v", err)
	}
	if st := status(); st.RemoteControl || !st.LocalMachineEnabled || st.LocalMachineId != machineID {
		t.Fatalf("after remote control off: %+v", st)
	}
	waitFor("the machine to leave the relay", func() bool { return local().MeshPaused() && !local().Connected() })
	if _, err := lc.AddProject(ctx, &localv1.AddProjectRequest{MachineId: machineID, ProjectId: "demo", Path: repoDir,
		Workspace: identityv1.Workspace_WORKSPACE_IN_PLACE}); err != nil {
		t.Fatalf("AddProject with remote control off: %v", err)
	}
	started, err := sc.StartSession(ctx, &sessionv1.StartSessionRequest{ProjectId: "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: "scripted-default"}, InitialPrompt: "hello"})
	if err != nil {
		t.Fatalf("StartSession with remote control off: %v", err)
	}
	waitFor("the session to finish", func() bool {
		got, err := sc.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: started.GetSession().GetSessionId()})
		return err == nil && got.GetProjection().GetSession().GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_IDLE
	})

	// Signing out and in again leaves it off.
	if _, err := lc.SignOut(ctx, &localv1.SignOutRequest{}); err != nil {
		t.Fatalf("SignOut: %v", err)
	}
	if _, err := lc.SignIn(ctx, &localv1.SignInRequest{}); err != nil {
		t.Fatalf("SignIn: %v", err)
	}
	if st := status(); st.RemoteControl || !local().MeshPaused() {
		t.Fatalf("signing in turned remote control on: %+v", st)
	}

	// On again: no second signature.
	signedBefore = signed
	if _, err := lc.SetLocalMachine(ctx, &localv1.SetLocalMachineRequest{Enabled: true}); err != nil {
		t.Fatalf("remote control on again: %v", err)
	}
	if signed != signedBefore {
		t.Fatalf("turning remote control on again signed %d times, want none", signed-signedBefore)
	}
	waitFor("the machine to reach the relay again", func() bool { return status().RemoteControl && local().Connected() })
}
