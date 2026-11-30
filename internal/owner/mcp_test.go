package owner

import (
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// Whether MCP connections may be approved (docs/connect-methods.md §2): the
// owner's choice in the root cert; and for an owner from before there was a
// choice, only while an MCP connection is live, which the status reports as
// inherited.
func TestMCPAllowed(t *testing.T) {
	root, _ := identity.GenerateKey()
	spki := identity.MarshalPublicKey(root.Public())
	ownerID := identity.OwnerID(spki)
	owner := func(policy identityv1.CustodialPolicy, clients ...*localv1.Client) *Owner {
		t.Helper()
		signed, err := identity.Sign(&identityv1.RootCert{OwnerId: ownerID, Version: 1, IssuedAt: timestamppb.Now(),
			RootKeys: []*identityv1.RootKey{{PublicKey: spki, Label: "mac"}}, CustodialPolicy: policy}, root)
		if err != nil {
			t.Fatal(err)
		}
		trust := identity.NewTrust(ownerID)
		if _, err := trust.AcceptRootChain(&identityv1.RootChain{Certs: []*identityv1.Signed{signed}}); err != nil {
			t.Fatal(err)
		}
		return &Owner{ownerID: ownerID, trust: trust, lastClients: clients}
	}
	soon, past := timestamppb.New(time.Now().Add(time.Hour)), timestamppb.New(time.Now().Add(-time.Hour))
	mcp := &localv1.Client{GrantId: "g_mcp", Custodian: "https://hermesh.io", ExpiresAt: soon}
	cli := &localv1.Client{GrantId: "g_cli", ExpiresAt: soon}
	revoked := &localv1.Client{GrantId: "g_gone", Custodian: "https://hermesh.io", ExpiresAt: soon, Revoked: true}
	expired := &localv1.Client{GrantId: "g_old", Custodian: "https://hermesh.io", ExpiresAt: past}
	const none, on, off = identityv1.CustodialPolicy_CUSTODIAL_POLICY_UNSPECIFIED, identityv1.CustodialPolicy_CUSTODIAL_POLICY_ALLOWED, identityv1.CustodialPolicy_CUSTODIAL_POLICY_DENIED
	for _, c := range []struct {
		name               string
		o                  *Owner
		allowed, inherited bool
	}{
		{"no choice, an MCP connection live", owner(none, cli, mcp), true, true},
		{"no choice, only a CLI agent", owner(none, cli), false, false},
		{"no choice, its MCP connections revoked or expired", owner(none, revoked, expired), false, false},
		{"turned on, none connected", owner(on), true, false},
		{"turned on, one connected", owner(on, mcp), true, false},
		{"turned off, one still listed", owner(off, mcp), false, false},
		{"not set up", &Owner{}, false, false},
	} {
		if allowed, inherited := c.o.mcpAllowedLocked(); allowed != c.allowed || inherited != c.inherited {
			t.Errorf("%s: allowed %v, inherited %v", c.name, allowed, inherited)
		}
	}
}
