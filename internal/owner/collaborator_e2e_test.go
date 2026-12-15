package owner

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// An invites Bo to collaborate; Bo's messages wait for An, through both
// devices, the center and the machine; An changes Bo's role and it takes
// effect (docs/collaboration-collaborator.md).
func TestCollaboratorBetweenOwners(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")
	m, shared, _ := an.newMachine()
	a, b := an.newDevice(), bo.newDevice()
	l.ready(a, b)

	inv, err := a.local.CreateShareInvite(bg, &localv1.CreateShareInviteRequest{MachineId: m.MachineID(), SessionId: shared, Role: identityv1.ShareRole_SHARE_ROLE_COLLABORATOR})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: inv.Link}); err != nil {
		t.Fatal(err)
	}
	var offer string
	l.eventually("the request, with the role asked", func() bool {
		for _, r := range a.state().Requests {
			if r.Here && r.SessionId == shared && r.Role == identityv1.ShareRole_SHARE_ROLE_COLLABORATOR {
				offer = r.OfferId
			}
		}
		return offer != ""
	})
	ok, err := a.local.ApproveShareRequest(bg, &localv1.ApproveShareRequestRequest{OfferId: offer})
	if err != nil {
		t.Fatal(err)
	}
	l.eventually("Bo sees the session to work in", func() bool {
		s := b.state().SharedWithMe
		return len(s) == 1 && s[0].Online && s[0].Role == identityv1.ShareRole_SHARE_ROLE_COLLABORATOR
	})

	propose := func(text string) *sessionv1.MessageProposal {
		t.Helper()
		res, err := b.sessions.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{SessionId: shared, Text: text})
		if err != nil || res.Proposal == nil {
			t.Fatalf("Bo's message %q: %v, %v", text, res, err)
		}
		return res.Proposal
	}
	prop := propose("please check the tests")
	got, err := a.sessions.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: shared})
	if err != nil || len(got.Projection.Proposals) != 1 || got.Projection.Session.PendingProposals != 1 {
		t.Fatalf("An sees %v (%v)", got.GetProjection().GetProposals(), err)
	}
	if _, err := b.sessions.ResolveProposal(bg, &sessionv1.ResolveProposalRequest{SessionId: shared, ProposalId: prop.ProposalId, Revision: 1, Send: true}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("Bo sending their own message: %v", err)
	}
	if _, err := a.sessions.ResolveProposal(bg, &sessionv1.ResolveProposalRequest{SessionId: shared, ProposalId: prop.ProposalId, Revision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.sessions.UpdateProposal(bg, &sessionv1.UpdateProposalRequest{SessionId: shared, ProposalId: prop.ProposalId, Revision: 1,
		Change: &sessionv1.UpdateProposalRequest_Acknowledge{Acknowledge: true}}); err != nil {
		t.Fatalf("Bo acknowledging the decline: %v", err)
	}
	if _, err := b.local.ListSessionModels(bg, &machinev1.ListSessionModelsRequest{SessionId: shared}); err != nil {
		t.Fatalf("Bo's model list: %v", err)
	}

	// An makes Bo an observer: at once on the machine, then everywhere.
	changed, err := a.local.ChangeShare(bg, &localv1.ChangeShareRequest{ShareId: ok.ShareId, Role: identityv1.ShareRole_SHARE_ROLE_OBSERVER})
	if err != nil || !changed.Applied {
		t.Fatalf("change: %v, applied %v", err, changed.GetApplied())
	}
	if _, err := b.sessions.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{SessionId: shared, Text: "one more"}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("Bo's message as an observer: %v", err)
	}
	l.eventually("both see the new role", func() bool {
		mine, with := a.state().Shares, b.state().SharedWithMe
		return len(mine) == 1 && mine[0].Role == identityv1.ShareRole_SHARE_ROLE_OBSERVER && mine[0].Version == 2 &&
			len(with) == 1 && with[0].Role == identityv1.ShareRole_SHARE_ROLE_OBSERVER
	})
	if _, err := a.local.ChangeShare(bg, &localv1.ChangeShareRequest{ShareId: ok.ShareId, Role: identityv1.ShareRole_SHARE_ROLE_COLLABORATOR}); err != nil {
		t.Fatal(err)
	}
	l.eventually("Bo works in it again", func() bool {
		res, err := b.sessions.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{SessionId: shared, Text: "back again"})
		return err == nil && res.Proposal != nil
	})
}

// While the machine is off, a collaborator's message is refused, not kept
// to send later (docs/collaboration-collaborator.md §5.4).
func TestCollaboratorSendsNothingLater(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")
	m, shared, _, stop := an.newMachineToStop()
	a, b := an.newDevice(), bo.newDevice()
	l.ready(a, b)
	id := l.share(a, b, m.MachineID(), shared)
	if _, err := a.local.ChangeShare(bg, &localv1.ChangeShareRequest{ShareId: id, Role: identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT}); err != nil {
		t.Fatal(err)
	}
	l.eventually("Bo collaborates", func() bool {
		s := b.state().SharedWithMe
		return len(s) == 1 && s[0].Online && s[0].Role == identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT
	})
	stop()
	l.eventually("Bo sees the machine is off", func() bool {
		s := b.state().SharedWithMe
		return len(s) == 1 && !s[0].Online
	})
	if _, err := b.sessions.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{SessionId: shared, CommandId: "c1", Text: "hello"}); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("Bo sends while the machine is off: %v", err)
	}
	if out, _ := b.sessions.ListOutbox(bg, &sessionv1.ListOutboxRequest{}); len(out.GetEntries()) != 0 {
		t.Fatalf("kept to send later: %v", out.Entries)
	}
}
