package machine

import (
	"testing"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1/machinev1connect"
)

func (c *conn) admin() machinev1connect.MachineAdminServiceClient {
	return machinev1connect.NewMachineAdminServiceClient(c.hc, "https://machine")
}

// The owner's device pushes a changed share to the machine, and it takes
// effect at once; the relay's set, behind with the older version, does not
// undo it (docs/collaboration-collaborator.md §5.2).
func TestPushedShareTakesEffect(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("say ready")
	w.wait(id, idle)
	v1 := w.shareAs("sh1", id, directCollab, 1)
	w.hold(v1)
	v := w.mustVisit(v1)

	v2 := w.shareAs("sh1", id, collaborator, 2)
	if _, err := v.admin().PushShares(bg, &machinev1.PushSharesRequest{Shares: []*identityv1.Signed{v2}}); code(err) != connect.CodePermissionDenied {
		t.Fatalf("a visitor pushing shares: %v", err)
	}
	res, err := w.owner().admin().PushShares(bg, &machinev1.PushSharesRequest{Shares: []*identityv1.Signed{v2}})
	if err != nil || !res.Applied {
		t.Fatalf("push: %v, applied %v", err, res.GetApplied())
	}
	waits := func(when string) {
		t.Helper()
		res, err := v.send(id, "say "+when)
		if err != nil || res.GetProposal() == nil {
			t.Fatalf("%s: a message %v, err %v", when, res, err)
		}
	}
	waits("after the push")
	w.hold(v1)
	waits("after the relay's older set")
	w.hold(v2)
	waits("after the relay caught up")
	// An older version pushed changes nothing.
	if res, err := w.owner().admin().PushShares(bg, &machinev1.PushSharesRequest{Shares: []*identityv1.Signed{v1}}); err != nil || res.Applied {
		t.Fatalf("pushing the older version: %v, applied %v", err, res.GetApplied())
	}
	waits("after an older push")
	// A share the relay no longer has is gone, pushed or not.
	w.hold()
	if _, err := v.send(id, "say gone"); err == nil {
		t.Fatal("a message under a share that ended")
	}
}

// A collaborator's model menu: the session's agents and their models, and
// no more; an observer gets none.
func TestCollaboratorModelList(t *testing.T) {
	w := newShareWorld(t, nil)
	id, other := w.start("say one"), w.start("say two")
	w.wait(id, idle)
	w.wait(other, idle)
	collab, watch := w.shareAs("sh1", id, collaborator, 1), w.shareAs("sh2", other, observer, 1)
	w.hold(collab, watch)
	v := w.mustVisit(collab)

	res, err := v.machine.ListSessionModels(bg, &machinev1.ListSessionModelsRequest{SessionId: id})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Agents) == 0 {
		t.Fatal("no agents for the collaborator")
	}
	if _, err := v.machine.ListSessionModels(bg, &machinev1.ListSessionModelsRequest{SessionId: other}); code(err) != connect.CodePermissionDenied {
		t.Fatalf("the model list of a session observed: %v", err)
	}
}
