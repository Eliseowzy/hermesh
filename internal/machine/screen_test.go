package machine

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"connectrpc.com/connect"

	screenv1 "github.com/hermeshai/hermesh/gen/go/hermesh/screen/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/screen/v1/screenv1connect"
)

func writeTestScreenHelper(t *testing.T, statusJSON string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		p := filepath.Join(t.TempDir(), "hermesh-screen.cmd")
		if err := os.WriteFile(p, []byte("@echo "+statusJSON+"\r\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := filepath.Join(t.TempDir(), "hermesh-screen")
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho '"+statusJSON+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// Computer Control is the owner's devices' alone: agents are refused its
// service as they are the admin calls, and their view of the machine's
// status says nothing of it. A machine without the helper offers no screen.
func TestScreenIsTheOwnersOnly(t *testing.T) {
	if !isAdminProcedure(screenv1connect.ScreenServiceConnectProcedure) {
		t.Fatal("agents may call ScreenService")
	}
	// On Linux the machine asks the helper whether a desktop is there (--status).
	helper := writeTestScreenHelper(t, `{"available":true,"way":"test"}`)
	n, err := Open(Config{DataDir: t.TempDir(), ScreenBin: helper, Discoverers: map[string]AgentDiscoverer{}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if st := n.statusFor(&Principal{Kind: PrincipalOwner}).Screen; st == nil || !st.Available || st.Off || st.Way != "test" || !st.CanControl || st.Viewer != "" {
		t.Fatalf("the owner's view: %v", st)
	}
	if err := n.setScreenPolicy(false); err != nil {
		t.Fatal(err)
	}
	if st := n.statusFor(&Principal{Kind: PrincipalOwner}).Screen; st == nil || st.Available || !st.Off || st.Way != "test" {
		t.Fatalf("after turning off: %v", st)
	}
	if err := n.setScreenPolicy(true); err != nil {
		t.Fatal(err)
	}
	if st := n.statusFor(&Principal{Kind: PrincipalOwner}).Screen; st == nil || !st.Available || st.Off {
		t.Fatalf("after turning back on: %v", st)
	}
	if st := n.statusFor(&Principal{Kind: PrincipalClient}).Screen; st != nil {
		t.Fatalf("an agent's view: %v", st)
	}

	// Missing macOS permissions are surfaced without turning Her on.
	missingHelper := writeTestScreenHelper(t, `{"available":true,"way":"darwin","error":"screen_recording","can_control":false}`)
	ungranted, err := Open(Config{DataDir: t.TempDir(), ScreenBin: missingHelper, Discoverers: map[string]AgentDiscoverer{}})
	if err != nil {
		t.Fatal(err)
	}
	defer ungranted.Close()
	if st := ungranted.statusFor(&Principal{Kind: PrincipalOwner}).Screen; st == nil || !st.Available || st.Way != "darwin" || st.Error != "screen_recording" || st.CanControl {
		t.Fatalf("missing permissions view: %v", st)
	}

	without, err := Open(Config{DataDir: t.TempDir(), Discoverers: map[string]AgentDiscoverer{}})
	if err != nil {
		t.Fatal(err)
	}
	defer without.Close()
	if st := without.statusFor(&Principal{Kind: PrincipalOwner}).Screen; st != nil {
		t.Fatalf("no helper, yet: %v", st)
	}
	if _, err := without.screen.Connect(context.Background(), &screenv1.ConnectRequest{Offer: "v=0"}); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("no helper, yet Connect: %v", err)
	}
}
