package machine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// Collaborators (docs/collaboration-collaborator.md): what the machine lets
// a person whose share makes them a collaborator do, and what it still keeps
// to the owner.

const (
	observer      = identityv1.ShareRole_SHARE_ROLE_OBSERVER
	collaborator  = identityv1.ShareRole_SHARE_ROLE_COLLABORATOR
	directCollab  = identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT
	queuedStatus  = sessionv1.RunStatus_RUN_STATUS_QUEUED
	runningStatus = sessionv1.RunStatus_RUN_STATUS_RUNNING
)

// shareAs is a's share id of session with b in role, at version.
func (w *shareWorld) shareAs(id, session string, role identityv1.ShareRole, version uint64) *identityv1.Signed {
	return w.share(id, session, func(s *identityv1.Share) { s.Role, s.Version = role, version })
}

// hold has the machine hold shares as the relay sends them.
func (w *shareWorld) hold(shares ...*identityv1.Signed) {
	w.n.acceptShares(&relayv1.MachineShares{Shares: shares, VisitorChains: []*identityv1.RootChain{w.b.chain}})
}

func (c *conn) send(id, text string) (*sessionv1.DispatchMessageResponse, error) {
	res, err := c.session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{SessionId: id, Text: text})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func TestCollaboratorSendsDirectly(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("say hello")
	w.wait(id, idle)
	share := w.shareAs("sh1", id, directCollab, 1)
	w.hold(share)
	v := w.mustVisit(share)

	res, err := v.send(id, "say from zhou")
	if err != nil {
		t.Fatal(err)
	}
	if a := res.Run.GetAuthor(); a.GetKind() != sessionv1.ActorKind_ACTOR_KIND_PERSON || a.GetId() != w.b.ownerID || a.GetLabel() != "Zhou" {
		t.Fatalf("the turn's author is %v", a)
	}
	w.said(id, "from zhou")
	// The call is in the machine's audit log, with the share it came under.
	files, _ := filepath.Glob(filepath.Join(w.n.audit.dir, "*.jsonl"))
	var log []byte
	for _, f := range files {
		b, _ := os.ReadFile(f)
		log = append(log, b...)
	}
	if !strings.Contains(string(log), `"kind":"collaborator_call"`) || !strings.Contains(string(log), "DispatchMessage under share sh1") {
		t.Fatal("the collaborator's message is not in the audit log")
	}
	// The permission mode is the owner's: a message setting it is refused.
	_, err = v.session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{SessionId: id, Text: "say x", RuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS})
	if code(err) != connect.CodePermissionDenied {
		t.Fatalf("a message setting the permission mode: %v", err)
	}
	// "!" runs a command only for the owner: from a collaborator it is a message to the agent.
	w.wait(id, idle)
	if _, err := v.send(id, "!echo should-not-run-as-a-command"); err != nil {
		t.Fatal(err)
	}
	w.wait(id, idle)
	proj, err := w.owner().session.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: id})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range proj.Projection.GetItems() {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION && strings.Contains(it.GetCommand(), "should-not-run") {
			t.Fatal("a collaborator's \"!\" message ran as a command")
		}
	}
}

// A collaborator whose messages wait for the owner starts nothing (their
// message waits); an observer, and a collaborator of another session, are
// refused.
func TestOnlyADirectCollaboratorStartsWork(t *testing.T) {
	w := newShareWorld(t, nil)
	mine, other := w.start("say one"), w.start("say two")
	w.wait(mine, idle)
	w.wait(other, idle)
	review := w.shareAs("sh1", mine, collaborator, 1)
	watch := w.shareAs("sh2", other, observer, 1)
	w.hold(review, watch)

	for _, tc := range []struct {
		name    string
		present *identityv1.Signed
		session string
		want    connect.Code
	}{
		{"waits for the owner", review, mine, 0},
		{"observer of the session", review, other, connect.CodePermissionDenied},
		{"observer, presenting that share", watch, other, connect.CodePermissionDenied},
	} {
		v := w.mustVisit(tc.present)
		if _, err := v.send(tc.session, "say nope"); code(err) != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}
	for _, id := range []string{mine, other} {
		if s := w.wait(id, idle); s.GetProgress().GetTurnCount() != 1 {
			t.Fatalf("session %s ran %d turns", id, s.GetProgress().GetTurnCount())
		}
	}
}

// A collaborator interrupts, but approves no permission and answers no
// secret; they answer the agent's question.
func TestCollaboratorStopsAndAnswersButApprovesNothing(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("say ready")
	w.wait(id, idle)
	share := w.shareAs("sh1", id, directCollab, 1)
	w.hold(share)
	v := w.mustVisit(share)

	if _, err := v.send(id, "sleep 5s\nsay late"); err != nil {
		t.Fatal(err)
	}
	w.wait(id, running)
	if _, err := v.session.InterruptSession(bg, &sessionv1.InterruptSessionRequest{SessionId: id}); err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	w.wait(id, idle)
	runs := w.projection(id).Runs
	if last := runs[len(runs)-1]; last.Status != sessionv1.RunStatus_RUN_STATUS_INTERRUPTED || last.GetInterruptedBy().GetLabel() != "Zhou" {
		t.Fatalf("the interrupted turn: %v by %v", last.Status, last.GetInterruptedBy())
	}

	for _, tc := range []struct{ script, want string }{
		{"ask-secret Token|to deploy", "secret"},
		{"shell rm -rf build|done", "permission"},
	} {
		if _, err := w.owner().session.UpdateSession(bg, &sessionv1.UpdateSessionRequest{SessionId: id, RuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_SUPERVISED}); err != nil {
			t.Fatal(err)
		}
		w.send(id, tc.script)
		s := w.wait(id, waiting)
		_, err := v.session.RespondRuntimeRequest(bg, &sessionv1.RespondRuntimeRequestRequest{SessionId: id, RequestId: s.PendingRequestId, Decision: sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_ONCE, SecretValue: "x"})
		if code(err) != connect.CodePermissionDenied {
			t.Fatalf("a collaborator answered a %s request: %v", tc.want, err)
		}
		if _, err := w.owner().session.InterruptSession(bg, &sessionv1.InterruptSessionRequest{SessionId: id}); err != nil {
			t.Fatal(err)
		}
		w.wait(id, idle)
	}

	w.send(id, "ask Pick|Which one?|a,b\nsay answered")
	s := w.wait(id, waiting)
	if _, err := v.session.RespondRuntimeRequest(bg, &sessionv1.RespondRuntimeRequestRequest{SessionId: id, RequestId: s.PendingRequestId,
		Answers: map[string]*sessionv1.QuestionAnswer{"q1": {CustomText: "a"}}}); err != nil {
		t.Fatalf("a collaborator answering the agent's question: %v", err)
	}
	w.said(id, "answered")
}

// A collaborator edits and removes only their own queued messages, and
// changes the order of none.
func TestCollaboratorQueue(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("say ready")
	w.wait(id, idle)
	share := w.shareAs("sh1", id, directCollab, 1)
	w.hold(share)
	v := w.mustVisit(share)

	w.send(id, "sleep 5s\nsay busy")
	w.wait(id, running)
	queue := func(c *conn, text string) string {
		t.Helper()
		res, err := c.session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{SessionId: id, Text: text, Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE})
		if err != nil {
			t.Fatal(err)
		}
		if res.Run.GetStatus() != queuedStatus {
			t.Fatalf("%q was not queued: %v", text, res.Run.GetStatus())
		}
		return res.Run.RunId
	}
	ownersRun, mine := queue(w.owner(), "say owner's"), queue(v, "say zhou's")
	manage := func(op sessionv1.QueueOperation, run string) error {
		_, err := v.session.ManageQueue(bg, &sessionv1.ManageQueueRequest{SessionId: id, RunId: run, Operation: op, Text: "say edited"})
		return err
	}
	for _, tc := range []struct {
		name string
		op   sessionv1.QueueOperation
		run  string
	}{
		{"edit the owner's", sessionv1.QueueOperation_QUEUE_OPERATION_EDIT, ownersRun},
		{"remove the owner's", sessionv1.QueueOperation_QUEUE_OPERATION_CANCEL, ownersRun},
		{"move own up", sessionv1.QueueOperation_QUEUE_OPERATION_REORDER, mine},
		{"steer with own now", sessionv1.QueueOperation_QUEUE_OPERATION_PROMOTE_TO_STEER, mine},
		{"resume the queue", sessionv1.QueueOperation_QUEUE_OPERATION_RESUME_QUEUE, mine},
	} {
		if err := manage(tc.op, tc.run); code(err) != connect.CodePermissionDenied {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	if err := manage(sessionv1.QueueOperation_QUEUE_OPERATION_EDIT, mine); err != nil {
		t.Fatalf("edit own: %v", err)
	}
	if err := manage(sessionv1.QueueOperation_QUEUE_OPERATION_CANCEL, mine); err != nil {
		t.Fatalf("remove own: %v", err)
	}
	if _, err := w.owner().session.InterruptSession(bg, &sessionv1.InterruptSessionRequest{SessionId: id}); err != nil {
		t.Fatal(err)
	}
}

// The owner changes the role: the visitor's connection stays and the new
// role holds from the next call on (§5.2a). Made an observer, their turn is
// interrupted and their queued messages removed; other people's go on (§4.2).
func TestRoleChangeTakesEffectWithoutReconnecting(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("say ready")
	w.wait(id, idle)
	v1 := w.shareAs("sh1", id, observer, 1)
	w.hold(v1)
	v := w.mustVisit(v1)
	if _, err := v.send(id, "say early"); code(err) != connect.CodePermissionDenied {
		t.Fatalf("an observer sent a message: %v", err)
	}
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	events, err := v.session.SubscribeSession(ctx, &sessionv1.SubscribeSessionRequest{SessionId: id})
	if err != nil || !events.Receive() {
		t.Fatalf("subscribe: %v", err)
	}

	w.hold(w.shareAs("sh1", id, directCollab, 2))
	res, err := v.send(id, "sleep 5s\nsay zhou's turn")
	if err != nil {
		t.Fatalf("made a collaborator, on the same connection: %v", err)
	}
	w.wait(id, running)
	queued, err := v.session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{SessionId: id, Text: "say zhou queued", Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE})
	if err != nil {
		t.Fatal(err)
	}
	owners, err := w.owner().session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{SessionId: id, Text: "say owner after", Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE})
	if err != nil {
		t.Fatal(err)
	}

	w.hold(w.shareAs("sh1", id, observer, 3))
	if _, err := v.send(id, "say again"); code(err) != connect.CodePermissionDenied {
		t.Fatalf("made an observer again, a message: %v", err)
	}
	runs := map[string]sessionv1.RunStatus{}
	for deadline := time.Now().Add(15 * time.Second); runs[owners.Run.RunId] != sessionv1.RunStatus_RUN_STATUS_COMPLETED && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		proj, err := w.owner().session.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: id})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range proj.Projection.GetRuns() {
			runs[r.RunId] = r.Status
		}
	}
	if got := runs[res.Run.RunId]; got != sessionv1.RunStatus_RUN_STATUS_INTERRUPTED {
		t.Errorf("their running turn is %v, want interrupted", got)
	}
	if got := runs[queued.Run.RunId]; got != sessionv1.RunStatus_RUN_STATUS_CANCELLED {
		t.Errorf("their queued message is %v, want cancelled", got)
	}
	if got := runs[owners.Run.RunId]; got != sessionv1.RunStatus_RUN_STATUS_COMPLETED {
		t.Errorf("the owner's queued message is %v, want completed", got)
	}
	// All along the event stream stayed open.
	got := make(chan bool, 1)
	go func() { got <- events.Receive() }()
	select {
	case ok := <-got:
		if !ok {
			t.Fatalf("the event stream ended: %v", events.Err())
		}
	case <-time.After(5 * time.Second):
	}
}

// Revoking a collaborator's share stops their work too.
func TestRevokedCollaboratorsWorkStops(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("say ready")
	w.wait(id, idle)
	share := w.shareAs("sh1", id, directCollab, 1)
	w.hold(share)
	v := w.mustVisit(share)
	res, err := v.send(id, "sleep 10s\nsay never")
	if err != nil {
		t.Fatal(err)
	}
	w.wait(id, running)
	w.n.applyRevocations(&identityv1.RevocationList{RevokedShareIds: []string{"sh1"}})
	w.wait(id, idle)
	proj, err := w.owner().session.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: id})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(proj.Projection.GetRuns(), func(r *sessionv1.Run) bool { return r.RunId == res.Run.RunId })
	if i < 0 || proj.Projection.Runs[i].Status != sessionv1.RunStatus_RUN_STATUS_INTERRUPTED {
		t.Fatal("the revoked collaborator's turn was not interrupted")
	}
}

// Who a session is shared with carries each person's role.
func TestPresenceCarriesTheRole(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("say ready")
	w.wait(id, idle)
	w.hold(w.shareAs("sh1", id, collaborator, 1))
	got := w.n.presenceFor(&Principal{Kind: PrincipalOwner})
	if len(got.Sessions) != 1 || len(got.Sessions[0].Viewers) != 1 || got.Sessions[0].Viewers[0].Role != collaborator {
		t.Fatalf("presence = %v", got)
	}
}

// The RPCs a collaborator reaches: an observer's, and those of working in
// the conversation; none of the owner's.
func TestCollaboratorReachesOnlyItsRPCs(t *testing.T) {
	w := newShareWorld(t, nil)
	id := w.start("say hello")
	w.wait(id, idle)
	share := w.shareAs("sh1", id, collaborator, 1)
	w.hold(share)
	visitor := w.mustVisit(share)
	want := slices.Clone(visitorRPCs)
	want = append(want, collaboratorRPCs...)
	slices.Sort(want)
	var allowed []string
	for _, m := range sessionAndMachineMethods(t) {
		if code(callEmpty(visitor.hc, m)) != connect.CodePermissionDenied {
			allowed = append(allowed, string(m.FullName()))
		}
	}
	slices.Sort(allowed)
	if !slices.Equal(allowed, want) {
		t.Errorf("a collaborator reaches\n  %s\nwant\n  %s", strings.Join(allowed, "\n  "), strings.Join(want, "\n  "))
	}
}
