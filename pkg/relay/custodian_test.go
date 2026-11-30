package relay

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1/relayv1connect"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// A pairing request that names a custodian (the server holds the client's
// key: an MCP connection) comes only from the server's own gateway: over
// the network it is refused, so nobody can borrow that path or its badge.
func TestCustodialPairingsComeOnlyFromTheGateway(t *testing.T) {
	s, err := New(Config{DataDir: t.TempDir(), Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	key, _ := identity.GenerateKey()
	request := func(kind identityv1.PairingKind, owner, custodian string) *identityv1.Signed {
		signed, err := identity.Sign(&identityv1.PairingRequest{Kind: kind, SubjectPublicKey: identity.MarshalPublicKey(key.Public()),
			Label: "Claude (claude.ai)", OwnerId: owner, CreatedAt: timestamppb.Now(), Custodian: custodian}, key)
		if err != nil {
			t.Fatal(err)
		}
		return signed
	}
	c := relayv1connect.NewRelayPublicServiceClient(srv.Client(), srv.URL)
	_, err = c.SubmitPairing(context.Background(), &relayv1.SubmitPairingRequest{Request: request(identityv1.PairingKind_PAIRING_KIND_CLIENT, "o_x", "https://evil.example")})
	if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "custodian") {
		t.Fatalf("a custodial request over the network: %v", err)
	}
	for name, r := range map[string]*identityv1.Signed{
		"no custodian":  request(identityv1.PairingKind_PAIRING_KIND_CLIENT, "o_x", ""),
		"a machine":     request(identityv1.PairingKind_PAIRING_KIND_MACHINE, "o_x", "https://relay.example"),
		"no owner":      request(identityv1.PairingKind_PAIRING_KIND_CLIENT, "", "https://relay.example"),
		"another owner": request(identityv1.PairingKind_PAIRING_KIND_CLIENT, "o_x", "https://relay.example"),
	} {
		if _, _, err := s.SubmitCustodialPairing(r); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// While the owner's root cert turns MCP connections off, the gateway's
// request for one is refused: nothing reaches the owner's devices
// (docs/connect-methods.md §2). A cert that makes no choice, from before
// there was one, leaves it to the devices.
func TestCustodialPairingsRefusedWhileTheOwnerHasThemOff(t *testing.T) {
	s, err := New(Config{DataDir: t.TempDir(), Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	root, _ := identity.GenerateKey()
	spki := identity.MarshalPublicKey(root.Public())
	owner := identity.OwnerID(spki)
	chain := &identityv1.RootChain{}
	extend := func(policy identityv1.CustodialPolicy) {
		t.Helper()
		signed, err := identity.Sign(&identityv1.RootCert{OwnerId: owner, Version: uint64(len(chain.Certs) + 1), IssuedAt: timestamppb.Now(),
			RootKeys: []*identityv1.RootKey{{PublicKey: spki, Label: "mac"}}, CustodialPolicy: policy}, root)
		if err != nil {
			t.Fatal(err)
		}
		chain.Certs = append(chain.Certs, signed)
		if len(chain.Certs) == 1 { // the owner's first device claims the relay
			code, _ := s.ClaimCode()
			device, _ := identity.GenerateKey()
			cert, err := identity.Sign(&identityv1.OwnerDeviceCert{OwnerId: owner, DevicePublicKey: identity.MarshalPublicKey(device.Public()), Label: "mac", IssuedAt: timestamppb.Now()}, root)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := relayv1connect.NewRelayPublicServiceClient(srv.Client(), srv.URL).Claim(context.Background(),
				&relayv1.ClaimRequest{ClaimCode: code, RootChain: chain, DeviceCert: cert}); err != nil {
				t.Fatal(err)
			}
			return
		}
		tn, err := s.loadTenant(owner)
		if err != nil || tn == nil {
			t.Fatalf("tenant: %v", err)
		}
		if err := s.acceptRootChain(tn, chain); err != nil {
			t.Fatal(err)
		}
	}
	submit := func() error {
		t.Helper()
		key, _ := identity.GenerateKey()
		signed, err := identity.Sign(&identityv1.PairingRequest{Kind: identityv1.PairingKind_PAIRING_KIND_CLIENT, SubjectPublicKey: identity.MarshalPublicKey(key.Public()),
			Label: "Claude (claude.ai)", OwnerId: owner, CreatedAt: timestamppb.Now(), Custodian: "https://relay.example"}, key)
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = s.SubmitCustodialPairing(signed)
		return err
	}

	extend(identityv1.CustodialPolicy_CUSTODIAL_POLICY_UNSPECIFIED)
	if err := submit(); err != nil || s.CustodialDenied(owner) {
		t.Fatalf("no choice made: %v, denied %v", err, s.CustodialDenied(owner))
	}
	extend(identityv1.CustodialPolicy_CUSTODIAL_POLICY_DENIED)
	if err := submit(); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), ErrCustodialDenied) || !s.CustodialDenied(owner) {
		t.Fatalf("turned off: %v, denied %v", err, s.CustodialDenied(owner))
	}
	extend(identityv1.CustodialPolicy_CUSTODIAL_POLICY_ALLOWED)
	if err := submit(); err != nil || s.CustodialDenied(owner) {
		t.Fatalf("turned on: %v, denied %v", err, s.CustodialDenied(owner))
	}
	if s.CustodialDenied("o_unknown") {
		t.Fatal("an unknown owner has made no choice")
	}
}
