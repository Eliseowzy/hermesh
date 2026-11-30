package owner

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// MCP connections are the owner's to turn on (docs/connect-methods.md): a
// client whose key a server holds is granted access only while the root
// cert allows it, or, under a cert from before there was a choice, while
// one is connected.

func errMCPOff() error {
	return connect.NewError(connect.CodeFailedPrecondition, errors.New("MCP connections are turned off: turn them on in Settings, under Access, first"))
}

// custodialLive: a grant is an MCP connection's, and neither revoked nor expired.
func custodialLive(c *localv1.Client, now time.Time) bool {
	return c.Custodian != "" && !c.Revoked && (c.ExpiresAt == nil || c.ExpiresAt.AsTime().After(now))
}

// mcpAllowedLocked reports whether MCP connections may be approved, and
// whether that is by no choice of the owner's (connections from before).
// Callers hold o.mu.
func (o *Owner) mcpAllowedLocked() (allowed, inherited bool) {
	if o.trust == nil {
		return false, false
	}
	root := o.trust.Root()
	live := false
	if root.GetCustodialPolicy() == identityv1.CustodialPolicy_CUSTODIAL_POLICY_UNSPECIFIED {
		now := time.Now()
		for _, c := range o.lastClients {
			if custodialLive(c, now) {
				live = true
				break
			}
		}
	}
	return identity.CustodialAllowed(root, live), live
}

func (o *Owner) mcpAllowed() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	allowed, _ := o.mcpAllowedLocked()
	return allowed
}

// SetMCPAllowed turns MCP connections on or off: the next root cert says so
// (Touch ID). Turning them off also revokes every MCP connection, so that
// nothing reaches the owner's machines that way any more; it returns how
// each machine took that, and how many connections it ended.
func (o *Owner) SetMCPAllowed(ctx context.Context, allowed bool) ([]*localv1.MachineAck, uint32, error) {
	if err := o.requireInit(); err != nil {
		return nil, 0, err
	}
	ctl, err := o.latestChain(ctx)
	if err != nil {
		return nil, 0, err
	}
	var ids []string
	if !allowed {
		// As the relay lists them now: one approved a moment ago goes too.
		clients, err := o.listClients(ctx)
		if err != nil {
			return nil, 0, err
		}
		for _, c := range clients {
			if c.Custodian != "" && !c.Revoked {
				ids = append(ids, c.GrantId)
			}
		}
	}
	policy := identityv1.CustodialPolicy_CUSTODIAL_POLICY_DENIED
	if allowed {
		policy = identityv1.CustodialPolicy_CUSTODIAL_POLICY_ALLOWED
	}
	if cur := o.trust.Root(); cur.CustodialPolicy != policy {
		next := &identityv1.RootCert{OwnerId: o.ownerID, RootKeys: cur.RootKeys, Version: cur.Version + 1, IssuedAt: timestamppb.Now(), CustodialPolicy: policy}
		if _, err := o.signChain(ctx, ctl, next); err != nil {
			return nil, 0, err
		}
	}
	if allowed {
		return nil, 0, nil
	}
	// Even with none to revoke: the push carries the root chain to each
	// machine end to end, so a relay can't keep the choice from them.
	acks, err := o.revoke(ctx, &identityv1.RevocationList{OwnerId: o.ownerID, RevokedGrantIds: ids})
	if err != nil {
		return nil, 0, err
	}
	for _, id := range ids {
		o.st.setRevoked(id)
	}
	return acks, uint32(len(ids)), nil
}
