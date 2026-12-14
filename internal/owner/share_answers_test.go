package owner

import (
	"context"
	"testing"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
)

// A request its sharer declines stops waiting on the requester's side too.
func TestDeclinedRequestLeavesTheRequester(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")
	m, shared, _ := an.newMachine()
	a, b := an.newDevice(), bo.newDevice()
	l.ready(a, b)
	inv, err := a.local.CreateShareInvite(bg, &localv1.CreateShareInviteRequest{MachineId: m.MachineID(), SessionId: shared})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: inv.Link}); err != nil {
		t.Fatal(err)
	}
	l.eventually("Bo waits for An", func() bool { return len(b.state().Pending) == 1 })
	var offer string
	l.eventually("An sees the request", func() bool {
		if r := a.state().Requests; len(r) == 1 {
			offer = r[0].OfferId
		}
		return offer != ""
	})
	if _, err := a.local.DeclineShareRequest(bg, &localv1.DeclineShareRequestRequest{OfferId: offer}); err != nil {
		t.Fatal(err)
	}
	l.eventually("Bo waits no more", func() bool { s := b.state(); return len(s.Pending) == 0 && len(s.SharedWithMe) == 0 })
}
