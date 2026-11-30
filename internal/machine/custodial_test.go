package machine

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// A machine refuses an MCP connection's grant (one with a custodian) once
// the owner's root chain turns MCP connections off, whichever device signed
// the grant, and lets it in again when a later cert turns them on
// (docs/connect-methods.md §2). A grant whose client holds its own key is
// never touched by the choice.
func TestMachineRefusesCustodialGrantsWhenDenied(t *testing.T) {
	h := newHarness(t, Limits{})
	root, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	spki := identity.MarshalPublicKey(root.Public())
	owner := identity.OwnerID(spki)
	trust := identity.NewTrust(owner)
	chain := &identityv1.RootChain{}
	extend := func(policy identityv1.CustodialPolicy) {
		t.Helper()
		signed, err := identity.Sign(&identityv1.RootCert{OwnerId: owner, Version: uint64(len(chain.Certs) + 1), IssuedAt: timestamppb.Now(),
			RootKeys: []*identityv1.RootKey{{PublicKey: spki, Label: "mac"}}, CustodialPolicy: policy}, root)
		if err != nil {
			t.Fatal(err)
		}
		chain.Certs = append(chain.Certs, signed)
		if changed, err := trust.AcceptRootChain(chain); err != nil || !changed {
			t.Fatalf("root cert v%d: %v %v", len(chain.Certs), changed, err)
		}
	}
	extend(identityv1.CustodialPolicy_CUSTODIAL_POLICY_UNSPECIFIED) // an owner from before the choice
	h.n.mu.Lock()
	h.n.trust = trust
	h.n.mu.Unlock()

	mcp := &identityv1.Grant{OwnerId: owner, GrantId: "g_mcp", Version: 1, ClientId: "c_mcp", MachineIds: []string{"*"}, Custodian: "https://hermesh.io"}
	cli := &identityv1.Grant{OwnerId: owner, GrantId: "g_cli", Version: 1, ClientId: "c_cli", MachineIds: []string{"*"}}
	if err := h.n.checkGrant(mcp); err != nil {
		t.Fatalf("an MCP connection before any choice: %v", err)
	}

	extend(identityv1.CustodialPolicy_CUSTODIAL_POLICY_DENIED)
	if err := h.n.checkGrant(mcp); err == nil || !strings.Contains(err.Error(), "MCP connections turned off") {
		t.Fatalf("an MCP connection with them turned off: %v", err)
	}
	if err := h.n.checkGrant(cli); err != nil {
		t.Fatalf("a CLI agent with MCP connections turned off: %v", err)
	}
	// Not among those shown as able to start sessions here, either.
	h.n.mu.Lock()
	h.n.grants = []*identityv1.Grant{mcp, cli}
	h.n.mu.Unlock()
	if gs := h.n.Local().Grants(); len(gs) != 1 || gs[0].GrantId != "g_cli" {
		t.Fatalf("grants shown with MCP connections turned off: %v", gs)
	}

	extend(identityv1.CustodialPolicy_CUSTODIAL_POLICY_ALLOWED)
	if err := h.n.checkGrant(mcp); err != nil {
		t.Fatalf("an MCP connection with them turned on again: %v", err)
	}
}
