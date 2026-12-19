package kernel

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
)

// What the owner has seen of each session, kept with it so that every
// device of theirs knows (docs/notifications.md §4).

// finishedTurns is how many turns s has finished: its count takes one in
// from its start, so one still under way, or stopped on a question it goes
// on from, is not in it yet.
func finishedTurns(s *sessionv1.Session) uint32 {
	turns := s.GetProgress().GetTurnCount()
	underWay := false
	switch s.GetStatus() {
	case sessionv1.SessionStatus_SESSION_STATUS_RUNNING, sessionv1.SessionStatus_SESSION_STATUS_PREPARING:
		underWay = true
	case sessionv1.SessionStatus_SESSION_STATUS_QUEUED:
		underWay = !s.QueueHeld
	case sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT:
		underWay = s.ActiveRunId != ""
	}
	if underWay && turns > 0 {
		turns--
	}
	return turns
}

// MarkSessionsSeen notes which turns the owner saw the end of. It only goes
// up, and no further than the turns finished here. A session that is gone,
// or on its way to another machine, is passed over: the others still count.
func (e *Engine) MarkSessionsSeen(_ context.Context, p *Principal, req *sessionv1.MarkSessionsSeenRequest) (*sessionv1.MarkSessionsSeenResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only the owner's devices say what the owner saw"))
	}
	for _, seen := range req.Sessions {
		if e.migrationFrozen(seen.SessionId) != nil {
			continue
		}
		events, err := e.st.Mutate(func(tx *store.Tx) error {
			s, err := tx.GetSession(seen.SessionId)
			if errors.Is(err, store.ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			turns := min(seen.Turns, finishedTurns(s))
			if turns <= s.SeenTurns {
				return nil
			}
			s.SeenTurns = turns
			// Looking at a session does not move it up the list.
			if err := tx.PutSessionPreserveUpdatedAt(s); err != nil {
				return err
			}
			return tx.AppendEvent(&sessionv1.SessionEvent{SessionId: s.SessionId, Type: "session.updated", Session: s})
		})
		if err != nil {
			return nil, err
		}
		e.publish(events, nil)
	}
	return &sessionv1.MarkSessionsSeenResponse{}, nil
}
