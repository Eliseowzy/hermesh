package identity

import (
	"testing"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
)

// MCP connections are let in by the owner's choice in the root cert; a
// cert from before there was one lets them in only while one is connected
// (docs/connect-methods.md §2).
func TestCustodialAllowed(t *testing.T) {
	for _, c := range []struct {
		name   string
		policy identityv1.CustodialPolicy
		live   bool
		want   bool
	}{
		{"allowed, none connected", identityv1.CustodialPolicy_CUSTODIAL_POLICY_ALLOWED, false, true},
		{"denied, one still listed", identityv1.CustodialPolicy_CUSTODIAL_POLICY_DENIED, true, false},
		{"no choice, one connected", identityv1.CustodialPolicy_CUSTODIAL_POLICY_UNSPECIFIED, true, true},
		{"no choice, none connected", identityv1.CustodialPolicy_CUSTODIAL_POLICY_UNSPECIFIED, false, false},
	} {
		if got := CustodialAllowed(&identityv1.RootCert{CustodialPolicy: c.policy}, c.live); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	if CustodialAllowed(nil, false) || !CustodialAllowed(nil, true) {
		t.Error("no root cert is no choice")
	}
}
