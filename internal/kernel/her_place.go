package kernel

import (
	"context"
	"errors"

	"google.golang.org/protobuf/proto"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
)

// StartHerPlace makes a session of a conversation of Her's that is a place on a chat channel: a
// group, or someone's direct chat with her bot (docs/her-channels.md §4.6). The conversation is
// made already (conv, her id of it), with what she is told of the place; the session goes on
// with it, so that the owner finds it among their sessions, reads along, writes, and answers her
// approvals there. It is the owner's, as every conversation with Her is, titled with the place's
// name. commandID makes it once.
func (e *Engine) StartHerPlace(ctx context.Context, commandID, title, conv string, src *sessionv1.HerSource) (*sessionv1.Session, error) {
	if conv == "" || src == nil {
		return nil, errors.New("a place needs her conversation and its source")
	}
	res, err := e.StartSession(ctx, OwnerPrincipal("owner", "Owner"), &sessionv1.StartSessionRequest{
		CommandId:      commandID,
		Title:          title,
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "her"},
	})
	if err != nil {
		return nil, err
	}
	sessionID := res.GetSession().GetSessionId()
	unlock := e.lockSession(sessionID)
	defer unlock()
	var out *sessionv1.Session
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sess, err := tx.GetSession(sessionID)
		if err != nil {
			return err
		}
		if sess.GetHerSource() != nil {
			out = sess
			return nil // made already, by an earlier call with this command
		}
		ps := &sessionv1.ProviderSession{
			ProviderSessionId: newID("ps"),
			SessionId:         sessionID,
			InstanceId:        sess.GetModelSelection().GetInstanceId(),
			Driver:            "her",
			NativeSessionId:   conv,
			ResumeCursor:      conv,
		}
		if err := tx.PutProviderSession(ps); err != nil {
			return err
		}
		sess.ActiveProviderSessionId = ps.ProviderSessionId
		sess.ProviderSessionRef = conv
		sess.HerSource = proto.Clone(src).(*sessionv1.HerSource)
		if err := putSessionSynced(tx, sess); err != nil {
			return err
		}
		out = sess
		return tx.AppendEvent(&sessionv1.SessionEvent{SessionId: sessionID, Type: "session.updated", Session: sess})
	})
	if err != nil {
		return nil, err
	}
	e.publish(events, nil)
	return proto.Clone(out).(*sessionv1.Session), nil
}
