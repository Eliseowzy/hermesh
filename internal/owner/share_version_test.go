package owner

import (
	"context"
	"slices"
	"testing"

	"connectrpc.com/connect"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/internal/machine"
)

func TestTooOldToShare(t *testing.T) {
	for v, old := range map[string]bool{
		"0.7.1": true, "0.6.0": true, "0.7.2": false, "0.8.0": false, "0.8.0-rc.1": false, "1.0.0": false,
		"0.1.0-dev": false, "": false, "nonsense": false,
	} {
		if got := tooOldToShare(v); got != old {
			t.Errorf("tooOldToShare(%q) = %v, want %v", v, got, old)
		}
	}
}

// A machine on a release from before sharing turns observers away, so its
// sessions are not offered for sharing until it is updated.
func TestSharingFromAnOldMachine(t *testing.T) {
	was := machine.Version
	machine.Version = "0.7.1" // what the lab's machine reports to the relay
	t.Cleanup(func() { machine.Version = was })

	l := newShareLab(t)
	bg := context.Background()
	an := l.newOwner("An")
	l.mu.Lock()
	l.emails[an.ownerID] = "an@example.com"
	l.mu.Unlock()
	m, shared, _ := an.newMachine()
	a := an.newDevice()
	l.ready(a)
	l.eventually("the machine is marked too old to share", func() bool {
		return slices.Contains(a.state().OutdatedMachineIds, m.MachineID()) && a.state().ByEmail
	})

	_, err := a.local.CreateShareInvite(bg, &localv1.CreateShareInviteRequest{MachineId: m.MachineID(), SessionId: shared})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("a link to a session on an old machine: %v", err)
	}
	_, err = a.local.InviteShareByEmail(bg, &localv1.InviteShareByEmailRequest{MachineId: m.MachineID(), SessionId: shared, Email: "bo@example.com", Locale: "en"})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("an email invite to a session on an old machine: %v", err)
	}
	if n := len(a.state().EmailInvites); n != 0 {
		t.Fatalf("%d email invites sent", n)
	}
}
