package kernel

import (
	"context"
	"errors"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/runtime"
)

// StartHerPlace makes a session of a conversation of Her's that is a place on a chat channel: a
// group, or someone's direct chat with her bot (docs/her-channels.md §4.6). The conversation is
// made already (conv, her id of it), with what she is told of the place; the session goes on
// with it, so that the owner finds it among their sessions, reads along, writes, and answers her
// approvals there. It is the owner's, as every conversation with Her is, titled with the place's
// name. When autoTitle is true (e.g. an unnamed Telegram private-chat topic), the session starts
// in TITLE_STATE_SEED so the first inbound message generates a descriptive title. commandID makes
// it once.
func (e *Engine) StartHerPlace(ctx context.Context, commandID, title, conv string, src *sessionv1.HerSource, autoTitle bool) (*sessionv1.Session, error) {
	if conv == "" || src == nil {
		return nil, errors.New("a place needs her conversation and its source")
	}
	startTitle := title
	if autoTitle {
		startTitle = ""
	}
	res, err := e.StartSession(ctx, OwnerPrincipal("owner", "Owner"), &sessionv1.StartSessionRequest{
		CommandId:      commandID,
		Title:          startTitle,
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
		if autoTitle {
			if clean := runtime.CleanTitle(title); clean != "" {
				sess.Title = clean
			}
			sess.TitleRenamed = false
			sess.TitleState = sessionv1.TitleState_TITLE_STATE_SEED
			sess.TitleSeq = 0
			sess.TitleLocale = ""
		}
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

// UpdateHerPlaceTitle updates a channel place session's HerSource.PlaceName and, when lock is
// true (an explicit rename on the channel) or the owner has not renamed the session in Hermesh,
// updates its Title as well.
func (e *Engine) UpdateHerPlaceTitle(ctx context.Context, sessionID, title string, lock bool) error {
	clean := runtime.CleanTitle(title)
	if sessionID == "" || clean == "" {
		return nil
	}
	if lock {
		e.cancelTitleGen(sessionID)
	}
	unlock := e.lockSession(sessionID)
	var activePS string
	var titleChanged bool
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sess, err := tx.GetSession(sessionID)
		if err != nil {
			return err
		}
		changed := false
		if sess.HerSource != nil && sess.HerSource.PlaceName != clean {
			sess.HerSource.PlaceName = clean
			changed = true
		}
		if lock || !sess.TitleRenamed {
			if sess.Title != clean {
				sess.Title = clean
				titleChanged = true
				changed = true
			}
			if lock && (!sess.TitleRenamed || sess.TitleState != sessionv1.TitleState_TITLE_STATE_LOCKED || sess.TitleGenerating) {
				sess.TitleRenamed = true
				sess.TitleState = sessionv1.TitleState_TITLE_STATE_LOCKED
				sess.TitleGenerating = false
				sess.TitleSeq++
				changed = true
			}
		}
		if !changed {
			return nil
		}
		activePS = sess.ActiveProviderSessionId
		if err := putSessionSynced(tx, sess); err != nil {
			return err
		}
		return tx.AppendEvent(&sessionv1.SessionEvent{SessionId: sessionID, Type: "session.updated", Session: sess})
	})
	unlock()
	if err != nil {
		return err
	}
	e.publish(events, nil)
	if titleChanged && activePS != "" {
		if lease := e.sup.Get(activePS); lease != nil {
			if titler, ok := lease.Session.(runtime.Titler); ok {
				tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
				_ = titler.SetTitle(tctx, clean)
				cancel()
			}
		}
	}
	return nil
}

// UpdateHerPlaceName keeps HerSource.PlaceName in sync with a renamed channel topic without
// altering the session's title state.
func (e *Engine) UpdateHerPlaceName(_ context.Context, sessionID, placeName string) error {
	clean := strings.TrimSpace(placeName)
	if sessionID == "" || clean == "" {
		return nil
	}
	unlock := e.lockSession(sessionID)
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sess, err := tx.GetSession(sessionID)
		if err != nil {
			return err
		}
		if sess.HerSource == nil || sess.HerSource.PlaceName == clean {
			return nil
		}
		sess.HerSource.PlaceName = clean
		if err := putSessionSynced(tx, sess); err != nil {
			return err
		}
		return tx.AppendEvent(&sessionv1.SessionEvent{SessionId: sessionID, Type: "session.updated", Session: sess})
	})
	unlock()
	if err != nil {
		return err
	}
	e.publish(events, nil)
	return nil
}
