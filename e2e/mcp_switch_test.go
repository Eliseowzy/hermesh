package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
)

// TestMCPSwitch: MCP connections are the owner's to turn on
// (docs/connect-methods.md). A new owner has them off: an app that connects
// is told so, and nothing reaches the Mac. Turned on, the app's request
// arrives and, approved, it works. Turned off, the app is disconnected at
// once and the next one is told why; turned on again, each app is approved
// anew. The agent connected by the CLI works throughout.
func TestMCPSwitch(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	ctx := context.Background()
	w := newOwnerMac(t, []string{"HERMESH_FAKE_PROVIDERS=1"}, &localv1.GrantSpec{})
	w.relay.stop()
	w.relayArgs = append(w.relayArgs, "--mcp")
	w.startRelay()
	address := mcpAddress(t, w.app)
	eventually(t, 30*time.Second, "the machine back online", func() bool {
		return !strings.Contains(w.cli(30*time.Second, "project", "list").stdout, "offline")
	})
	eventually(t, 30*time.Second, "the owner back on the relay", func() bool {
		_, err := w.app.client.ListPairingRequests(ctx, &localv1.ListPairingRequestsRequest{})
		return err == nil
	})

	allowed := func() (bool, bool) {
		t.Helper()
		st, err := w.app.client.GetStatus(ctx, &localv1.GetStatusRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return st.McpAllowed, st.McpInherited
	}
	requests := func() []*localv1.PairingDetails {
		t.Helper()
		l, err := w.app.client.ListPairingRequests(ctx, &localv1.ListPairingRequestsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return l.Pairings
	}
	mcpClients := func() (live int) {
		t.Helper()
		l, err := w.app.client.ListClients(ctx, &localv1.ListClientsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range l.Clients {
			if c.Custodian != "" && !c.Revoked {
				live++
			}
		}
		return live
	}
	cliWorks := func(when string) {
		t.Helper()
		if r := w.cli(30*time.Second, "project", "list"); r.code != 0 || strings.Contains(r.stdout, "offline") {
			t.Fatalf("the CLI agent %s: %d %s %s", when, r.code, r.stdout, r.stderr)
		}
	}
	const offWords = "MCP connections are turned off"

	// --- Off for a new owner -----------------------------------------------
	if on, inherited := allowed(); on || inherited {
		t.Fatalf("a new owner: MCP allowed %v, inherited %v", on, inherited)
	}
	app := newOAuthApp(t, address, "Assistant")
	page := app.authorize()
	if !strings.Contains(page, offWords) || !strings.Contains(page, "Settings › Access") {
		t.Fatalf("the consent page with MCP connections off:\n%s", page)
	}
	progress := app.connect(page)
	if !strings.Contains(progress, offWords) {
		t.Fatalf("after connecting with MCP connections off:\n%s", progress)
	}
	session := app.mcpSession(app.finish(progress).Access)
	doc := callTool(t, session, "project_list", nil)
	if !doc.OK || len(projectsOf(doc).Projects) != 0 || !strings.Contains(doc.Note, offWords) || !strings.Contains(doc.Note, "hermesh CLI") {
		t.Fatalf("a tool with MCP connections off: %s", doc.raw)
	}
	if st := statusOf(t, session); st.State != "awaiting_approval" || !strings.Contains(st.Next, offWords) {
		t.Fatalf("status with MCP connections off: %+v", st)
	}
	if r := requests(); len(r) != 0 {
		t.Fatalf("requests on the Mac with MCP connections off: %v", r)
	}
	cliWorks("with MCP connections off")

	// --- The owner turns them on ---------------------------------------------
	allowMCP(t, w.app)
	if on, inherited := allowed(); !on || inherited {
		t.Fatalf("after turning them on: MCP allowed %v, inherited %v", on, inherited)
	}
	// The app's next use sends its request, which names who holds its key.
	var req *localv1.PairingDetails
	eventually(t, 30*time.Second, "the app's request on the Mac", func() bool {
		callTool(t, session, "project_list", nil)
		r := requests()
		if len(r) != 1 {
			return false
		}
		req = r[0]
		return true
	})
	if req.Custodian == "" || req.Label != "Assistant (127.0.0.1)" {
		t.Fatalf("the app's request: %+v", req)
	}
	if _, err := w.app.client.ApproveClientPairing(ctx, &localv1.ApproveClientPairingRequest{Code: req.Code, Spec: &localv1.GrantSpec{}}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 30*time.Second, "the app working once approved", func() bool {
		doc = callTool(t, session, "project_list", nil)
		return doc.OK && len(projectsOf(doc).Projects) == 1
	})
	if n := mcpClients(); n != 1 {
		t.Fatalf("MCP connections once approved: %d", n)
	}

	// --- The owner turns them off: nothing reaches the Mac by MCP ------------
	off, err := w.app.client.SetMCPAllowed(ctx, &localv1.SetMCPAllowedRequest{Allowed: false})
	if err != nil || off.Disconnected != 1 {
		t.Fatalf("turning MCP connections off: %+v %v", off, err)
	}
	for _, a := range off.Acks {
		if !a.Ok {
			t.Fatalf("a machine didn't take the revocation: %+v", a)
		}
	}
	if on, _ := allowed(); on {
		t.Fatal("MCP connections still allowed after turning them off")
	}
	if doc = callTool(t, session, "project_list", nil); doc.OK || doc.Error.Kind != "revoked" {
		t.Fatalf("a call after MCP connections were turned off: %s", doc.raw)
	}
	if n := mcpClients(); n != 0 {
		t.Fatalf("MCP connections left after they were turned off: %d", n)
	}
	cliWorks("after MCP connections were turned off")
	// The next app is told, and no request reaches the Mac.
	app2 := newOAuthApp(t, address, "Second app")
	page2 := app2.connect(app2.authorize())
	if !strings.Contains(page2, offWords) {
		t.Fatalf("connecting after MCP connections were turned off:\n%s", page2)
	}
	session2 := app2.mcpSession(app2.finish(page2).Access)
	if doc = callTool(t, session2, "project_list", nil); !doc.OK || !strings.Contains(doc.Note, offWords) {
		t.Fatalf("a tool after MCP connections were turned off: %s", doc.raw)
	}
	if r := requests(); len(r) != 0 {
		t.Fatalf("requests on the Mac after MCP connections were turned off: %v", r)
	}

	// --- On again: each app is approved anew ----------------------------------
	allowMCP(t, w.app)
	if n := mcpClients(); n != 0 {
		t.Fatalf("turning MCP connections on brought %d back", n)
	}
	eventually(t, 30*time.Second, "the second app's request on the Mac", func() bool {
		callTool(t, session2, "project_list", nil)
		r := requests()
		return len(r) == 1 && r[0].Label == "Second app (127.0.0.1)"
	})
}
