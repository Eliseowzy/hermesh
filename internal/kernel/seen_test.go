package kernel

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// What the owner saw of a session is kept with it: it only goes up, no
// further than the turns finished, does not move the session up the list,
// goes back with a rewind, and is the owner's alone to say.
func TestMarkSessionsSeen(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	repo := initGitProject(t)
	_ = eng.SyncWorkspace("repo", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil)
	owner := OwnerPrincipal("dev_owner", "Owner")

	l, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{ProjectId: "repo", InitialPrompt: "say one"})
	if err != nil {
		t.Fatal(err)
	}
	sid := l.Session.SessionId
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{SessionId: sid, Text: "say two"}); err != nil {
		t.Fatal(err)
	}
	before := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE).Session
	if before.GetProgress().GetTurnCount() != 2 {
		t.Fatalf("turns = %d, want 2", before.GetProgress().GetTurnCount())
	}

	mark := func(p *Principal, turns uint32) error {
		_, err := eng.MarkSessionsSeen(ctx, p, &sessionv1.MarkSessionsSeenRequest{Sessions: []*sessionv1.SeenSession{
			{SessionId: "s_gone", Turns: 1}, {SessionId: sid, Turns: turns},
		}})
		return err
	}
	seen := func() *sessionv1.Session {
		t.Helper()
		s, err := eng.Store().Session(sid)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, step := range []struct{ turns, want uint32 }{{1, 1}, {9, 2}, {1, 2}} {
		if err := mark(owner, step.turns); err != nil {
			t.Fatal(err)
		}
		if got := seen().SeenTurns; got != step.want {
			t.Fatalf("seen %d: kept %d, want %d", step.turns, got, step.want)
		}
	}
	if !seen().UpdatedAt.AsTime().Equal(before.UpdatedAt.AsTime()) {
		t.Fatal("looking at a session changed when it was updated")
	}

	for name, p := range map[string]*Principal{
		"an agent": testGrant(identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS),
		"a person": VisitorPrincipal("o_other", "Other", map[string]identityv1.ShareRole{sid: identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT}),
	} {
		if err := mark(p, 2); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("%s marks a session seen: %v, want PermissionDenied", name, err)
		}
	}

	if _, err := eng.RollbackCheckpoint(ctx, owner, &sessionv1.RollbackCheckpointRequest{SessionId: sid, BeforeRunOrdinal: 2}); err != nil {
		t.Fatal(err)
	}
	if got := seen().SeenTurns; got != 1 {
		t.Fatalf("after a rewind to turn 1: seen %d", got)
	}
}

// A turn stopped on a question it goes on from is not finished: seeing the
// question is not seeing how the turn ends.
func TestQuestionMidTurnIsNotTheTurnSeen(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	owner := OwnerPrincipal("dev_owner", "Owner")
	l, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{InitialPrompt: "ask q1|Env|Target?|staging,prod"})
	if err != nil {
		t.Fatal(err)
	}
	sid := l.Session.SessionId
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)
	if _, err := eng.MarkSessionsSeen(ctx, owner, &sessionv1.MarkSessionsSeenRequest{Sessions: []*sessionv1.SeenSession{{SessionId: sid, Turns: 1}}}); err != nil {
		t.Fatal(err)
	}
	if s, _ := eng.Store().Session(sid); s.SeenTurns != 0 {
		t.Fatalf("seen %d turns while the first still asks", s.SeenTurns)
	}
}
