package store

import (
	"database/sql"
	"errors"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// Collaborators' messages waiting for the owner (MessageProposal,
// docs/collaboration-collaborator.md §5.3). Kept apart from runs and turn
// items: one becomes part of the conversation only when the owner sends it.

// ProposalRetention is how long one no longer waiting is kept.
const ProposalRetention = 7 * 24 * time.Hour

func (tx *Tx) PutProposal(p *sessionv1.MessageProposal) error {
	b, err := proto.Marshal(p)
	if err != nil {
		return err
	}
	_, err = tx.tx.Exec(
		`INSERT INTO message_proposals(proposal_id, session_id, status, request_id, created_at, updated_at, payload) VALUES(?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(proposal_id) DO UPDATE SET status = excluded.status, updated_at = excluded.updated_at, payload = excluded.payload`,
		p.ProposalId, p.SessionId, int32(p.Status), p.RequestId, p.GetCreatedAt().AsTime().UnixMilli(), p.GetUpdatedAt().AsTime().UnixMilli(), b)
	return err
}

// fillPendingProposals sets what a session shows of the messages waiting
// for its owner, from the table, each time the session is written: no
// caller has to keep the count right.
func (tx *Tx) fillPendingProposals(s *sessionv1.Session) error {
	pending, err := tx.PendingProposals(s.SessionId)
	if err != nil {
		return err
	}
	s.PendingProposals = uint32(len(pending))
	s.PendingProposalAuthors = nil
	for _, p := range pending {
		name := p.GetAuthor().GetLabel()
		if len(s.PendingProposalAuthors) < 3 && !slices.Contains(s.PendingProposalAuthors, name) {
			s.PendingProposalAuthors = append(s.PendingProposalAuthors, name)
		}
	}
	return nil
}

// voidAnswersTo voids the answers waiting for the owner to a request no
// longer waiting: answered, dismissed, or gone with its turn
// (docs/collaboration-collaborator.md §5.3a). In the transaction that ends
// the request, so the owner can never send an answer to a question gone.
func (tx *Tx) voidAnswersTo(req *sessionv1.RuntimeRequest) error {
	voided, err := queryProposals(tx.tx, `SELECT payload FROM message_proposals WHERE request_id = ? AND status = ?`,
		req.RequestId, int32(sessionv1.ProposalStatus_PROPOSAL_STATUS_PENDING))
	if err != nil || len(voided) == 0 {
		return err
	}
	now := timestamppb.Now()
	for _, p := range voided {
		p.Status = sessionv1.ProposalStatus_PROPOSAL_STATUS_VOIDED
		p.UpdatedAt, p.ResolvedAt = now, now
		if err := tx.PutProposal(p); err != nil {
			return err
		}
	}
	sess, err := tx.GetSession(req.SessionId)
	if err != nil {
		return err
	}
	if err := tx.PutSessionPreserveUpdatedAt(sess); err != nil {
		return err
	}
	for _, p := range voided {
		if err := tx.AppendEvent(&sessionv1.SessionEvent{SessionId: req.SessionId, Type: "proposal.updated", Session: sess, Proposal: p}); err != nil {
			return err
		}
	}
	return nil
}

func (tx *Tx) GetProposal(proposalID string) (*sessionv1.MessageProposal, error) {
	var b []byte
	err := tx.tx.QueryRow(`SELECT payload FROM message_proposals WHERE proposal_id = ?`, proposalID).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p := &sessionv1.MessageProposal{}
	return p, proto.Unmarshal(b, p)
}

// PendingProposals is the session's messages waiting for the owner, the
// earliest first.
func (tx *Tx) PendingProposals(sessionID string) ([]*sessionv1.MessageProposal, error) {
	return queryProposals(tx.tx, `SELECT payload FROM message_proposals WHERE session_id = ? AND status = ? ORDER BY created_at ASC`,
		sessionID, int32(sessionv1.ProposalStatus_PROPOSAL_STATUS_PENDING))
}

// ShownProposals is what a session shows of its proposals: those waiting,
// and those declined that their sender has not acknowledged yet.
func (s *Store) ShownProposals(sessionID string) ([]*sessionv1.MessageProposal, error) {
	all, err := queryProposals(s.reader, `SELECT payload FROM message_proposals WHERE session_id = ? AND status IN (?, ?) ORDER BY created_at ASC`,
		sessionID, int32(sessionv1.ProposalStatus_PROPOSAL_STATUS_PENDING), int32(sessionv1.ProposalStatus_PROPOSAL_STATUS_DECLINED))
	if err != nil {
		return nil, err
	}
	out := all[:0]
	cutoff := time.Now().Add(-ProposalRetention)
	for _, p := range all {
		if p.Status == sessionv1.ProposalStatus_PROPOSAL_STATUS_DECLINED && (p.Acknowledged || p.GetResolvedAt().AsTime().Before(cutoff)) {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

// Proposal is one proposal, as last written.
func (s *Store) Proposal(proposalID string) (*sessionv1.MessageProposal, error) {
	var b []byte
	err := s.reader.QueryRow(`SELECT payload FROM message_proposals WHERE proposal_id = ?`, proposalID).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p := &sessionv1.MessageProposal{}
	return p, proto.Unmarshal(b, p)
}

type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

func queryProposals(q querier, query string, args ...any) ([]*sessionv1.MessageProposal, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*sessionv1.MessageProposal
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		p := &sessionv1.MessageProposal{}
		if err := proto.Unmarshal(b, p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
