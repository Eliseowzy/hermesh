package store

import (
	"database/sql"
	"errors"

	"google.golang.org/protobuf/proto"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// Side chats (docs/side-chat.md): a session of its own that belongs to another, is in no
// list, and is told of on the one it belongs to (Session.side_chat).

// SideRelationship is a side chat's lineage relationship.
const SideRelationship = "side"

// SideOf is the session s is the side chat of; empty when s is none.
func SideOf(s *sessionv1.Session) string {
	if l := s.GetLineage(); l.GetRelationship() == SideRelationship {
		return l.GetParentSessionId()
	}
	return ""
}

const sideChatQuery = `SELECT payload, last_seq FROM sessions WHERE side_of = ? AND side_of <> '' LIMIT 1`

func scanSideChat(row *sql.Row) (*sessionv1.Session, error) {
	var b []byte
	var lastSeq uint64
	err := row.Scan(&b, &lastSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s := &sessionv1.Session{}
	if err := proto.Unmarshal(b, s); err != nil {
		return nil, err
	}
	ensureProgressSeq(s, lastSeq)
	return s, nil
}

// SideChat is parentID's side chat; ErrNotFound when it has none.
func (s *Store) SideChat(parentID string) (*sessionv1.Session, error) {
	return scanSideChat(s.reader.QueryRow(sideChatQuery, parentID))
}

// SideChat is parentID's side chat; ErrNotFound when it has none.
func (tx *Tx) SideChat(parentID string) (*sessionv1.Session, error) {
	return scanSideChat(tx.tx.QueryRow(sideChatQuery, parentID))
}

// fillSideChat sets what s says of its side chat from the side chat itself, at every write of
// s, so a copy of s read earlier never puts an older one back.
func (tx *Tx) fillSideChat(s *sessionv1.Session) error {
	side, err := tx.SideChat(s.SessionId)
	if errors.Is(err, ErrNotFound) {
		s.SideChat = nil
		return nil
	}
	if err != nil {
		return err
	}
	s.SideChat = &sessionv1.SideChatSummary{
		SessionId: side.SessionId,
		Status:    side.Status,
		TurnCount: side.GetProgress().GetTurnCount(),
		SeenTurns: side.SeenTurns,
	}
	return nil
}

// refreshSideParent writes the session a side chat belongs to again when what it says of the
// side chat has changed. It keeps its place in the list.
func (tx *Tx) refreshSideParent(parentID string) error {
	if parentID == "" {
		return nil
	}
	parent, err := tx.GetSession(parentID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	was := parent.SideChat
	if err := tx.fillSideChat(parent); err != nil {
		return err
	}
	if proto.Equal(was, parent.SideChat) {
		return nil
	}
	if err := tx.PutSessionPreserveUpdatedAt(parent); err != nil {
		return err
	}
	return tx.AppendEvent(&sessionv1.SessionEvent{SessionId: parentID, Type: "session.updated", Session: parent})
}
