package machine

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// Messages from a collaborator whose messages wait for the owner
// (docs/collaboration-collaborator.md §5.3–§5.7), through the machine's doors.

func (w *shareWorld) projection(id string) *sessionv1.SessionProjection {
	w.t.Helper()
	res, err := w.owner().session.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: id})
	if err != nil {
		w.t.Fatal(err)
	}
	return res.Projection
}

func resolve(c *conn, id string, prop *sessionv1.MessageProposal, send bool) (*sessionv1.ResolveProposalResponse, error) {
	return c.session.ResolveProposal(bg, &sessionv1.ResolveProposalRequest{SessionId: id, ProposalId: prop.ProposalId, Revision: prop.Revision, Send: send})
}

func update(c *conn, id string, prop *sessionv1.MessageProposal, change func(*sessionv1.UpdateProposalRequest)) (*sessionv1.UpdateProposalResponse, error) {
	req := &sessionv1.UpdateProposalRequest{SessionId: id, ProposalId: prop.ProposalId, Revision: prop.Revision}
	change(req)
	return c.session.UpdateProposal(bg, req)
}

func withdraw(r *sessionv1.UpdateProposalRequest) {
	r.Change = &sessionv1.UpdateProposalRequest_Withdraw{Withdraw: true}
}

func edit(text string) func(*sessionv1.UpdateProposalRequest) {
	return func(r *sessionv1.UpdateProposalRequest) {
		r.Change = &sessionv1.UpdateProposalRequest_Edit{Edit: &sessionv1.MessageEdit{Text: text}}
	}
}

func TestProposalWaitsUntilTheOwnerSendsIt(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("say ready")
	w.wait(id, idle)
	var mu sync.Mutex
	var notices []string
	w.n.testNotice = func(_ *sessionv1.Session, ev *sessionv1.SessionEvent) {
		if ev.Type == "proposal.updated" {
			mu.Lock()
			notices = append(notices, ev.GetProposal().GetText())
			mu.Unlock()
		}
	}
	share := w.shareAs("sh1", id, collaborator, 1)
	w.hold(share)
	v := w.mustVisit(share)

	first, err := v.send(id, "say from zhou")
	if err != nil {
		t.Fatal(err)
	}
	prop := first.GetProposal()
	if prop.GetStatus() != sessionv1.ProposalStatus_PROPOSAL_STATUS_PENDING || prop.GetRevision() != 1 || prop.GetAuthor().GetLabel() != "Zhou" || first.GetRun() != nil {
		t.Fatalf("a waiting collaborator's message became %v, run %v", prop, first.GetRun())
	}
	if _, err := v.send(id, "say again"); err != nil {
		t.Fatal(err)
	}
	p := w.projection(id)
	if s := p.Session; s.PendingProposals != 2 || len(s.PendingProposalAuthors) != 1 || s.PendingProposalAuthors[0] != "Zhou" || s.GetProgress().GetTurnCount() != 1 {
		t.Fatalf("session after two waiting: %d waiting by %v, %d turns", s.PendingProposals, s.PendingProposalAuthors, s.GetProgress().GetTurnCount())
	}
	if len(p.Proposals) != 2 {
		t.Fatalf("the session shows %d waiting", len(p.Proposals))
	}
	mu.Lock()
	if len(notices) != 1 || notices[0] != "say from zhou" {
		t.Fatalf("the owner was told of %q", notices)
	}
	mu.Unlock()

	// Only the owner sends it; the collaborator's door does not reach it.
	if _, err := resolve(v, id, prop, true); code(err) != connect.CodePermissionDenied {
		t.Fatalf("a collaborator sending their own message: %v", err)
	}
	res, err := resolve(w.owner(), id, prop, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Proposal.Status != sessionv1.ProposalStatus_PROPOSAL_STATUS_SENT || res.Run.GetAuthor().GetLabel() != "Zhou" || res.Run.GetApprovedBy().GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER {
		t.Fatalf("sent: %v, run by %v approved by %v", res.Proposal.Status, res.Run.GetAuthor(), res.Run.GetApprovedBy())
	}
	w.said(id, "from zhou")
	var msg *sessionv1.TurnItem
	for _, it := range w.projection(id).Items {
		if it.RunId == res.Run.RunId && it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE {
			msg = it
		}
	}
	if msg.GetActor().GetLabel() != "Zhou" || msg.GetApprovedBy().GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER || res.Proposal.ItemId != msg.GetItemId() {
		t.Fatalf("the message is %v", msg)
	}
	// Sent once: the owner's other device gets told so.
	if _, err := resolve(w.owner(), id, prop, true); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("sending it again: %v", err)
	}
	if _, err := update(v, id, prop, withdraw); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("withdrawing a sent message: %v", err)
	}
	if s := w.projection(id).Session; s.PendingProposals != 1 {
		t.Fatalf("%d waiting after sending one", s.PendingProposals)
	}
}

// The owner sends the version they saw; its sender edits and withdraws only
// their own, and a declined one shows until its sender has seen it.
func TestProposalEditWithdrawDecline(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("say ready")
	w.wait(id, idle)
	share := w.shareAs("sh1", id, collaborator, 1)
	w.hold(share)
	v := w.mustVisit(share)
	propose := func(text string) *sessionv1.MessageProposal {
		t.Helper()
		res, err := v.send(id, text)
		if err != nil {
			t.Fatal(err)
		}
		return res.Proposal
	}

	prop := propose("say first draft")
	edited, err := update(v, id, prop, edit("say second draft"))
	if err != nil {
		t.Fatal(err)
	}
	if edited.Proposal.Revision != 2 || edited.Proposal.Text != "say second draft" {
		t.Fatalf("edited: %v", edited.Proposal)
	}
	if _, err := resolve(w.owner(), id, prop, true); code(err) != connect.CodeAborted {
		t.Fatalf("sending the version before the edit: %v", err)
	}
	if _, err := update(w.owner(), id, edited.Proposal, edit("say owner's")); code(err) != connect.CodePermissionDenied {
		t.Fatalf("the owner editing a collaborator's message: %v", err)
	}
	if _, err := update(v, id, edited.Proposal, withdraw); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve(w.owner(), id, edited.Proposal, true); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("sending a withdrawn message: %v", err)
	}

	declined := propose("say no")
	if _, err := resolve(w.owner(), id, declined, false); err != nil {
		t.Fatal(err)
	}
	p := w.projection(id)
	if len(p.Proposals) != 1 || p.Proposals[0].Status != sessionv1.ProposalStatus_PROPOSAL_STATUS_DECLINED || p.Session.PendingProposals != 0 {
		t.Fatalf("after declining: %v, %d waiting", p.Proposals, p.Session.PendingProposals)
	}
	if _, err := update(v, id, p.Proposals[0], func(r *sessionv1.UpdateProposalRequest) {
		r.Change = &sessionv1.UpdateProposalRequest_Acknowledge{Acknowledge: true}
	}); err != nil {
		t.Fatal(err)
	}
	if p := w.projection(id); len(p.Proposals) != 0 || p.Session.GetProgress().GetTurnCount() != 1 {
		t.Fatalf("after acknowledging: %v, %d turns", p.Proposals, p.Session.GetProgress().GetTurnCount())
	}
}

func TestProposalsPerPersonAreLimited(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("say ready")
	w.wait(id, idle)
	share := w.shareAs("sh1", id, collaborator, 1)
	w.hold(share)
	v := w.mustVisit(share)
	for i := range maxPendingProposalsForTest {
		if _, err := v.send(id, fmt.Sprintf("say %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := v.send(id, "say one too many"); code(err) != connect.CodeResourceExhausted {
		t.Fatalf("message %d: %v", maxPendingProposalsForTest+1, err)
	}
}

const maxPendingProposalsForTest = 20

// An answer to the agent's question waits too, and goes void once the
// question is answered otherwise; one the owner sends answers it.
func TestAnswerProposals(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("say ready")
	w.wait(id, idle)
	share := w.shareAs("sh1", id, collaborator, 1)
	w.hold(share)
	v := w.mustVisit(share)
	answer := func(reqID string) *sessionv1.MessageProposal {
		t.Helper()
		res, err := v.session.RespondRuntimeRequest(bg, &sessionv1.RespondRuntimeRequestRequest{SessionId: id, RequestId: reqID,
			Answers: map[string]*sessionv1.QuestionAnswer{"q1": {CustomText: "a"}}})
		if err != nil {
			t.Fatal(err)
		}
		if res.Proposal.GetRequestId() != reqID {
			t.Fatalf("the answer became %v", res.Proposal)
		}
		return res.Proposal
	}

	w.send(id, "ask Pick|Which one?|a,b\nsay first answered")
	s := w.wait(id, waiting)
	voided := answer(s.PendingRequestId)
	if _, err := w.owner().session.RespondRuntimeRequest(bg, &sessionv1.RespondRuntimeRequestRequest{SessionId: id, RequestId: s.PendingRequestId,
		Answers: map[string]*sessionv1.QuestionAnswer{"q1": {CustomText: "b"}}}); err != nil {
		t.Fatal(err)
	}
	w.said(id, "first answered")
	if _, err := resolve(w.owner(), id, voided, true); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("sending an answer to a question answered: %v", err)
	}
	if n := w.projection(id).Session.PendingProposals; n != 0 {
		t.Fatalf("%d waiting after the question was answered", n)
	}

	w.send(id, "ask Pick|Which one?|a,b\nsay second answered")
	s = w.wait(id, waiting)
	prop := answer(s.PendingRequestId)
	if _, err := resolve(w.owner(), id, prop, true); err != nil {
		t.Fatal(err)
	}
	w.said(id, "second answered")
	for _, r := range w.projection(id).Requests {
		if r.RequestId == s.PendingRequestId && r.GetResolvedBy().GetLabel() != "Zhou" {
			t.Fatalf("the question was answered by %v", r.GetResolvedBy())
		}
	}

	// An interrupted turn takes the answers waiting to its question along.
	w.send(id, "ask Pick|Which one?|a,b\nsay never")
	s = w.wait(id, waiting)
	gone := answer(s.PendingRequestId)
	if _, err := w.owner().session.InterruptSession(bg, &sessionv1.InterruptSessionRequest{SessionId: id}); err != nil {
		t.Fatal(err)
	}
	w.wait(id, idle)
	if _, err := resolve(w.owner(), id, gone, true); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("sending an answer to an interrupted turn's question: %v", err)
	}
}

// A collaborator whose messages ran at once and now wait: their queued
// messages move to what waits for the owner, others' stay queued. Made an
// observer, what they have waiting goes void.
func TestRoleChangesMoveWhatWaits(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("say ready")
	w.wait(id, idle)
	w.hold(w.shareAs("sh1", id, directCollab, 1))
	v := w.mustVisit(w.shareAs("sh1", id, directCollab, 1))

	w.send(id, "sleep 5s\nsay busy")
	w.wait(id, running)
	queue := func(c *conn, text string) {
		t.Helper()
		if _, err := c.session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{SessionId: id, Text: text, Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE}); err != nil {
			t.Fatal(err)
		}
	}
	queue(v, "say zhou's queued")
	queue(w.owner(), "say owner's queued")

	w.hold(w.shareAs("sh1", id, collaborator, 2))
	p := w.projection(id)
	if len(p.Proposals) != 1 || p.Proposals[0].Text != "say zhou's queued" || p.Proposals[0].GetAuthor().GetLabel() != "Zhou" {
		t.Fatalf("waiting after the change: %v", p.Proposals)
	}
	var queued []string
	for _, r := range p.Runs {
		if r.Status == queuedStatus {
			queued = append(queued, r.Prompt)
		}
	}
	if len(queued) != 1 || queued[0] != "say owner's queued" || p.Session.QueuedRunCount != 1 {
		t.Fatalf("queued after the change: %q (%d)", queued, p.Session.QueuedRunCount)
	}

	w.hold(w.shareAs("sh1", id, observer, 3))
	deadline := time.Now().Add(5 * time.Second)
	for {
		p = w.projection(id)
		if len(p.Proposals) == 0 && p.Session.PendingProposals == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("an observer still has %v waiting", p.Proposals)
		}
		time.Sleep(20 * time.Millisecond)
	}
	w.said(id, "owner's queued")
}

// A waiting message's attachment stays and opens for the session's people
// until the owner sends it; what a person uploads unused is limited.
func TestProposalAttachments(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("say ready")
	w.wait(id, idle)
	share := w.shareAs("sh1", id, collaborator, 1)
	w.hold(share)
	v := w.mustVisit(share)

	up, err := v.session.UploadBlob(bg, &sessionv1.UploadBlobRequest{Name: "notes.txt", MimeType: "text/plain", Data: []byte("zhou's notes")})
	if err != nil {
		t.Fatal(err)
	}
	res, err := v.session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{SessionId: id, Text: "say read the notes", Attachments: []*sessionv1.AttachmentRef{up.Attachment}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.n.sessions.Store().CompactStorage(bg, 0, false, nil); err != nil {
		t.Fatal(err)
	}
	got, err := v.session.DownloadBlob(bg, &sessionv1.DownloadBlobRequest{BlobSha256: up.Attachment.BlobSha256})
	if err != nil || string(got.Data) != "zhou's notes" {
		t.Fatalf("the waiting message's attachment after compaction: %v", err)
	}
	if _, err := resolve(w.owner(), id, res.Proposal, true); err != nil {
		t.Fatal(err)
	}
	w.said(id, "read the notes")

	big := make([]byte, 40<<20)
	for i := range 2 {
		big[0] = byte(i)
		if _, err := v.session.UploadBlob(bg, &sessionv1.UploadBlobRequest{Name: "big.bin", Data: big}); err != nil {
			t.Fatalf("upload %d: %v", i, err)
		}
	}
	big[0] = 9
	if _, err := v.session.UploadBlob(bg, &sessionv1.UploadBlobRequest{Name: "big.bin", Data: big}); code(err) != connect.CodeResourceExhausted {
		t.Fatalf("a third 40 MB nothing uses: %v", err)
	}
	// The owner's uploads have no such limit.
	if _, err := w.owner().session.UploadBlob(bg, &sessionv1.UploadBlobRequest{Name: "big.bin", Data: big}); err != nil {
		t.Fatal(err)
	}
}
