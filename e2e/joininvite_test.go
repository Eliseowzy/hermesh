package e2e

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/internal/owner"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// TestJoinByInvite: a new device scans the QR a trusted device shows
// (docs/cold-start-iphone.md). The owner's device sees its request as the
// scanner's (nothing to compare), signs with no digits to show, and the new
// device joins without typing any. A request with a key that is not the
// invite's, or an invite already spent, proves nothing: its code must be compared.
func TestJoinByInvite(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	bin := binaries(t)
	daemonBin := filepath.Join(bin, "hermeshd"+exe)
	relayBin := filepath.Join(bin, "hermesh-relay"+exe)
	tmp := t.TempDir()
	sockDir, err := os.MkdirTemp(shortTemp, "hminv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	var logs []*proc
	t.Cleanup(func() {
		if t.Failed() {
			for _, p := range logs {
				t.Logf("==== %s ====\n%s", p.name, p.output())
			}
		}
	})
	ctx := context.Background()
	relayURL, claim, _ := coldStartRelay(t, relayBin, filepath.Join(tmp, "relay"), &logs)

	// The Mac: the owner's first device.
	sockMac := filepath.Join(sockDir, "mac.sock")
	mac := start(t, "mac", []string{"HERMESH_FAKE_PROVIDERS=1"}, daemonBin, "run", "--owner", "--data-dir", filepath.Join(tmp, "mac"), "--socket", sockMac)
	logs = append(logs, mac)
	t.Cleanup(mac.stop)
	rootMac, _ := identity.GenerateKey()
	appMac := newTestApp(t, sockMac, rootMac)
	setup, err := appMac.client.Setup(ctx, &localv1.SetupRequest{RelayUrl: relayURL, ClaimCode: claim, RootPublicKey: rootPub(rootMac),
		RootLabel: "MacBook Pro", RootPlatform: "macos", LocalMachineName: "macbook-pro"})
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	var shownDigits []bool // for each root cert the Mac signs: are digits shown after
	appMac.check = func(r *localv1.SigningRequest) error {
		if r.Type == "hermesh.identity.v1.RootCert" {
			appMac.mu.Lock()
			shownDigits = append(shownDigits, !r.Invited)
			appMac.mu.Unlock()
		}
		return nil
	}

	inv, err := appMac.client.CreateJoinInvite(ctx, &localv1.CreateJoinInviteRequest{})
	if err != nil {
		t.Fatalf("CreateJoinInvite: %v", err)
	}
	link, err := owner.ParseInviteLink(inv.Link)
	if err != nil {
		t.Fatalf("the QR's link %q: %v", inv.Link, err)
	}
	if link.OwnerID != setup.OwnerId || link.Name != "MacBook Pro" {
		t.Fatalf("the invite names %q on %q, want %q on MacBook Pro", link.OwnerID, link.Name, setup.OwnerId)
	}

	// The phone: a fresh device (its own hermeshd) that scanned the QR.
	join := func(name string, key []byte) (*testApp, *localv1.RequestJoinResponse) {
		sock := filepath.Join(sockDir, name+".sock")
		p := start(t, name, nil, daemonBin, "run", "--owner", "--no-machine", "--data-dir", filepath.Join(tmp, name), "--socket", sock)
		logs = append(logs, p)
		t.Cleanup(p.stop)
		root, _ := identity.GenerateKey()
		app := newTestApp(t, sock, root)
		res, err := app.client.RequestJoin(ctx, &localv1.RequestJoinRequest{RelayUrl: link.RelayURL, OwnerId: link.OwnerID,
			RootPublicKey: rootPub(root), RootLabel: name, RootPlatform: "ios", InviteKey: key})
		if err != nil {
			t.Fatalf("%s RequestJoin: %v", name, err)
		}
		return app, res
	}
	pairing := func(code string) *localv1.PairingDetails {
		var d *localv1.PairingDetails
		eventually(t, 15*time.Second, "the request on the Mac", func() bool {
			res, err := appMac.client.ListPairingRequests(ctx, &localv1.ListPairingRequestsRequest{})
			if err != nil {
				return false
			}
			i := slices.IndexFunc(res.Pairings, func(p *localv1.PairingDetails) bool { return p.Code == code })
			if i >= 0 {
				d = res.Pairings[i]
			}
			return i >= 0
		})
		return d
	}

	phone, req := join("iphone", link.Key)
	d := pairing(req.Code)
	if d.Kind != identityv1.PairingKind_PAIRING_KIND_DEVICE || !d.Invited || !d.Confirmed {
		t.Fatalf("the scanner's request on the Mac: kind %v, invited %v, confirmed %v; want a device, invited and confirmed", d.Kind, d.Invited, d.Confirmed)
	}
	if _, err := appMac.client.ApproveDevicePairing(ctx, &localv1.ApproveDevicePairingRequest{Code: req.Code}); err != nil {
		t.Fatalf("ApproveDevicePairing: %v", err)
	}
	var w *localv1.WaitJoinResponse
	eventually(t, 60*time.Second, "the approval reaches the phone", func() bool {
		w, err = phone.client.WaitJoin(ctx, &localv1.WaitJoinRequest{Code: req.Code})
		return err == nil && w.Done
	})
	if w.MatchRequired || w.ApprovedBy != "MacBook Pro" {
		t.Fatalf("WaitJoin: match required %v, approved by %q; want no digits, by MacBook Pro", w.MatchRequired, w.ApprovedBy)
	}
	if _, err := phone.client.ConfirmJoin(ctx, &localv1.ConfirmJoinRequest{Code: req.Code, Accept: true}); err != nil {
		t.Fatalf("ConfirmJoin without digits: %v", err)
	}
	st, err := phone.client.GetStatus(ctx, &localv1.GetStatusRequest{})
	if err != nil || !st.Initialized || st.OwnerId != setup.OwnerId {
		t.Fatalf("the phone after joining: %v %v", st, err)
	}
	appMac.mu.Lock()
	if !slices.Equal(shownDigits, []bool{false}) {
		t.Errorf("the Mac's signer would show digits %v, want none for the scanner", shownDigits)
	}
	appMac.mu.Unlock()

	// The same QR again, after it admitted the phone: spent. And a key that is not the invite's. Both come
	// from scanning (no digits to type), but neither proves anything: their codes are compared.
	_, again := join("second", link.Key)
	if d := pairing(again.Code); !d.Invited || d.Confirmed {
		t.Fatalf("a spent invite: invited %v, confirmed %v; want scanned, not confirmed", d.Invited, d.Confirmed)
	}
	_, other := join("stranger", []byte("not the key the Mac showed, 32b"))
	if d := pairing(other.Code); !d.Invited || d.Confirmed {
		t.Fatalf("a request with the wrong key: invited %v, confirmed %v; want scanned, not confirmed", d.Invited, d.Confirmed)
	}
	// A request that never scanned anything: neither.
	_, plain := join("plain", nil)
	if d := pairing(plain.Code); d.Invited || d.Confirmed {
		t.Fatalf("an ordinary request: invited %v, confirmed %v; want neither", d.Invited, d.Confirmed)
	}
}
