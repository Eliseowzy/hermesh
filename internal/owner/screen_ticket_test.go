package owner

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/pkg/identity"
)

func TestOpenScreenTicketRequiresSignerAndIsSingleUse(t *testing.T) {
	dir := t.TempDir()
	d, err := Open(Config{
		DataDir:       dir,
		MachineConfig: machine.Config{DataDir: filepath.Join(dir, "machine"), Discoverers: map[string]machine.AgentDiscoverer{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// Before owner setup, opening a ticket is refused.
	if _, _, err := d.openScreenTicket(context.Background(), "m_remote"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("uninitialized device: got %v", err)
	}

	root, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	o := d.owner()
	o.mu.Lock()
	o.ownerID = "o_test"
	o.rootPub = root.Public()
	o.mu.Unlock()

	// Rejects denied signer confirmation.
	ch, stop := d.hub.watch(true)
	defer stop()
	deniedErr := make(chan error, 1)
	go func() {
		_, _, err := d.openScreenTicket(context.Background(), "m_remote")
		deniedErr <- err
	}()
	req := <-ch
	if err := d.hub.complete(&localv1.CompleteSigningRequestRequest{RequestId: req.RequestId, Rejected: true}); err != nil {
		t.Fatal(err)
	}
	if err := <-deniedErr; err == nil {
		t.Fatal("expected error when signer denies OpenScreen")
	}

	// Approved signer confirmation issues a single-use ticket bound to m_remote.
	type res struct {
		port  uint32
		token string
		err   error
	}
	gotCh := make(chan res, 1)
	go func() {
		p, tok, err := d.openScreenTicket(context.Background(), "m_remote")
		gotCh <- res{p, tok, err}
	}()
	req = <-ch
	sig, err := root.SignMessage(req.Message)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.hub.complete(&localv1.CompleteSigningRequestRequest{RequestId: req.RequestId, Signature: sig}); err != nil {
		t.Fatal(err)
	}
	got := <-gotCh
	if got.err != nil || got.port == 0 || got.token == "" {
		t.Fatalf("approved OpenScreenTicket: %+v", got)
	}

	// Missing token is 401.
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/screen/m_remote", got.port))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without token: status %d", resp.StatusCode)
	}

	// Wrong machine ID consumes the ticket and returns 401.
	rWrong, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/screen/m_other", got.port), nil)
	rWrong.Header.Set("Authorization", "Bearer "+got.token)
	resp, err = http.DefaultClient.Do(rWrong)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong machine: status %d", resp.StatusCode)
	}

	// Issue a fresh ticket, use it once (without Upgrade header so serveScreen returns 400 after passing auth), then verify replay is 401.
	go func() {
		p, tok, err := d.openScreenTicket(context.Background(), "m_remote")
		gotCh <- res{p, tok, err}
	}()
	req = <-ch
	sig, _ = root.SignMessage(req.Message)
	_ = d.hub.complete(&localv1.CompleteSigningRequestRequest{RequestId: req.RequestId, Signature: sig})
	got2 := <-gotCh
	if got2.err != nil {
		t.Fatal(got2.err)
	}

	rOnce, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/screen/m_remote", got2.port), nil)
	rOnce.Header.Set("Authorization", "Bearer "+got2.token)
	resp, err = http.DefaultClient.Do(rOnce)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest { // passed auth (not 401), rejected by serveScreen missing Upgrade
		t.Fatalf("expected 400 after passing ticket auth, got %d", resp.StatusCode)
	}

	// Replay of the same token must fail with 401.
	rReplay, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/screen/m_remote", got2.port), nil)
	rReplay.Header.Set("Authorization", "Bearer "+got2.token)
	resp, err = http.DefaultClient.Do(rReplay)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("replayed token: expected 401, got %d", resp.StatusCode)
	}

	// Local machine cannot open Remote Desktop to itself.
	lm, err := machine.Open(machine.Config{DataDir: filepath.Join(dir, "localm"), Discoverers: map[string]machine.AgentDiscoverer{}})
	if err != nil {
		t.Fatal(err)
	}
	defer lm.Close()
	o.mu.Lock()
	o.localMachine = lm
	o.mu.Unlock()
	if _, _, err := d.openScreenTicket(context.Background(), lm.MachineID()); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("local machine self-screen: expected InvalidArgument, got %v", err)
	}
	o.mu.Lock()
	o.localMachine = nil
	o.mu.Unlock()
}
