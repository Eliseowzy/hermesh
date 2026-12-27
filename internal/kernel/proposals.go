package kernel

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
)

// Messages from collaborators whose messages wait for the owner
// (MessageProposal, docs/collaboration-collaborator.md §5.3–§5.5): such a
// message runs nothing until the owner sends it, and then goes the way the
// collaborator's own message would have, in their name.

// maxPendingProposals is how many messages one person may have waiting in a
// session at once.
const (
	maxPendingProposals    = 20
	maxMessageAttachments  = 32
	proposalNoticeCooldown = time.Minute
)

func collectAnswerAttachments(answers map[string]*sessionv1.QuestionAnswer) []*sessionv1.AttachmentRef {
	var all []*sessionv1.AttachmentRef
	for _, ans := range answers {
		if ans != nil {
			all = append(all, ans.Attachments...)
		}
	}
	return all
}

// checkAttachments validates incoming AttachmentRefs (64-char lowercase hex SHA-256,
// count <= maxMessageAttachments) and, for ACTOR_KIND_PERSON callers, verifies that
// each blob either already belongs to sessionID or was uploaded by that person.
func (e *Engine) checkAttachments(ctx context.Context, p *Principal, sessionID string, atts []*sessionv1.AttachmentRef) error {
	if len(atts) > maxMessageAttachments {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("too many attachments (%d > %d)", len(atts), maxMessageAttachments))
	}
	for _, a := range atts {
		if a == nil || !store.IsValidBlobDigest(a.GetBlobSha256()) {
			return connect.NewError(connect.CodeInvalidArgument, errors.New("invalid attachment blob_sha256"))
		}
	}
	if len(atts) == 0 || p == nil || p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_PERSON || ctx.Value(sendingKey{}) != nil {
		return nil
	}
	personID := p.Actor.GetId()
	var inSession []string
	for _, a := range atts {
		d := a.GetBlobSha256()
		if e.personUploaded(personID, d) {
			continue
		}
		if inSession == nil {
			if sessionID != "" {
				if proj, err := e.st.Projection(sessionID); err == nil && proj != nil {
					inSession = e.sessionBlobDigests(proj)
				}
			}
			if inSession == nil {
				inSession = []string{}
			}
		}
		if !slices.Contains(inSession, d) {
			return connect.NewError(connect.CodePermissionDenied, errors.New("attachment does not belong to this session"))
		}
	}
	return nil
}

func (e *Engine) checkModelSelectionAllowed(p *Principal, sess *sessionv1.Session, sel *sessionv1.ModelSelection) error {
	if sel == nil || sel.InstanceId == "" {
		return nil
	}
	if p == nil || p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER {
		if sess == nil || !isHerConversation(sess) {
			if sel.InstanceId == "her" {
				return connect.NewError(connect.CodePermissionDenied, errors.New("only the owner talks with Her"))
			}
			if cfgs, err := e.st.ProviderInstances(); err == nil {
				for _, c := range cfgs {
					if c.InstanceId == sel.InstanceId && c.Driver == "her" {
						return connect.NewError(connect.CodePermissionDenied, errors.New("only the owner talks with Her"))
					}
				}
			}
		}
	}
	return nil
}

// proposalSend is the owner sending a proposal: DispatchMessage or
// RespondRuntimeRequest carry it out as its author, and mark it sent in the
// transaction that makes the message.
type proposalSend struct {
	id       string
	revision uint32
	by       *sessionv1.Actor
}

type sendingKey struct{}

func withSending(ctx context.Context, s *proposalSend) context.Context {
	return context.WithValue(ctx, sendingKey{}, s)
}

// sendingNow is the proposal ctx sends, checked under the session's lock to
// be still waiting, at the revision the owner saw; nil when ctx sends none.
func (e *Engine) sendingNow(ctx context.Context, sessionID string) (*proposalSend, error) {
	s, _ := ctx.Value(sendingKey{}).(*proposalSend)
	if s == nil {
		return nil, nil
	}
	prop, err := e.st.Proposal(s.id)
	if err != nil || prop.SessionId != sessionID {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("message not found"))
	}
	if err := stillWaiting(prop, s.revision); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *proposalSend) approver() *sessionv1.Actor {
	if s == nil {
		return nil
	}
	return proto.Clone(s.by).(*sessionv1.Actor)
}

// markSentTx records, in the transaction that made the message, that the
// owner sent the proposal s, as turn runID (and message itemID, when made).
// Before the session is written, so that its count of waiting ones is right.
func markSentTx(tx *store.Tx, s *proposalSend, runID, itemID string) error {
	if s == nil {
		return nil
	}
	prop, err := tx.GetProposal(s.id)
	if err != nil {
		return err
	}
	now := timestamppb.Now()
	prop.Status = sessionv1.ProposalStatus_PROPOSAL_STATUS_SENT
	prop.ResolvedBy = s.approver()
	prop.RunId, prop.ItemId = runID, itemID
	prop.ResolvedAt, prop.UpdatedAt = now, now
	if err := tx.PutProposal(prop); err != nil {
		return err
	}
	return tx.AppendEvent(&sessionv1.SessionEvent{SessionId: prop.SessionId, Type: "proposal.updated", Proposal: prop})
}

func stillWaiting(prop *sessionv1.MessageProposal, revision uint32) error {
	switch prop.Status {
	case sessionv1.ProposalStatus_PROPOSAL_STATUS_PENDING:
	case sessionv1.ProposalStatus_PROPOSAL_STATUS_SENT:
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("this message has already been sent"))
	case sessionv1.ProposalStatus_PROPOSAL_STATUS_DECLINED:
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("this message has already been declined"))
	case sessionv1.ProposalStatus_PROPOSAL_STATUS_WITHDRAWN:
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("its sender has withdrawn this message"))
	default:
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("this message can no longer be sent"))
	}
	if revision != prop.Revision {
		return connect.NewError(connect.CodeAborted, errors.New("this message has changed since you opened it; review it again"))
	}
	return nil
}

// proposeTx writes a new proposal and its event; first reports whether it
// is its author's only one waiting in the session, the one the owner is
// told of (§5.7: one notice, however many follow).
func proposeTx(tx *store.Tx, prop *sessionv1.MessageProposal) (ev *sessionv1.SessionEvent, first bool, err error) {
	pending, err := tx.PendingProposals(prop.SessionId)
	if err != nil {
		return nil, false, err
	}
	mine := 0
	for _, q := range pending {
		if samePerson(q.GetAuthor(), prop.GetAuthor()) {
			mine++
		}
	}
	if mine >= maxPendingProposals {
		return nil, false, connect.NewError(connect.CodeResourceExhausted, errors.New("you have 20 messages waiting for the owner; wait until they handle some"))
	}
	if err := tx.PutProposal(prop); err != nil {
		return nil, false, err
	}
	sess, err := tx.GetSession(prop.SessionId)
	if err != nil {
		return nil, false, err
	}
	if err := tx.PutSessionPreserveUpdatedAt(sess); err != nil {
		return nil, false, err
	}
	ev = &sessionv1.SessionEvent{SessionId: prop.SessionId, Type: "proposal.updated", Session: sess, Proposal: prop}
	return ev, mine == 0, tx.AppendEvent(ev)
}

func samePerson(a, b *sessionv1.Actor) bool {
	return a.GetKind() == sessionv1.ActorKind_ACTOR_KIND_PERSON && b.GetKind() == sessionv1.ActorKind_ACTOR_KIND_PERSON && a.GetId() == b.GetId()
}

func newProposal(p *Principal, sessionID string) *sessionv1.MessageProposal {
	now := timestamppb.Now()
	return &sessionv1.MessageProposal{
		ProposalId: newID("prp"),
		SessionId:  sessionID,
		Revision:   1,
		Author:     proto.Clone(p.Actor).(*sessionv1.Actor),
		Status:     sessionv1.ProposalStatus_PROPOSAL_STATUS_PENDING,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
}

// proposeMessage keeps a message from a collaborator whose messages wait for
// the owner, under the session's lock, which it releases.
func (e *Engine) proposeMessage(ctx context.Context, p *Principal, sess *sessionv1.Session, req *sessionv1.DispatchMessageRequest, quotes []*sessionv1.MessageQuote, intent sessionv1.DispatchIntent, unlock func()) (*sessionv1.DispatchMessageResponse, error) {
	if !p.mayWorkIn(sess) {
		unlock()
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("this session is shared with you to observe"))
	}
	if err := e.checkModelSelectionAllowed(p, sess, req.ModelSelection); err != nil {
		unlock()
		return nil, err
	}
	if err := e.checkAttachments(ctx, p, sess.SessionId, req.Attachments); err != nil {
		unlock()
		return nil, err
	}
	prop := newProposal(p, sess.SessionId)
	prop.Text = req.Text
	prop.Attachments = req.Attachments
	prop.Quotes = quotes
	prop.Intent = intent
	prop.ModelSelection = req.ModelSelection
	prop.InteractionMode = req.InteractionMode
	rKey := receiptKey(p, req.CommandId)
	rMethod := receiptMethod("DispatchMessage", sess.SessionId)
	var res *sessionv1.DispatchMessageResponse
	var ev *sessionv1.SessionEvent
	var first bool
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		var err error
		if ev, first, err = proposeTx(tx, prop); err != nil {
			return err
		}
		res = &sessionv1.DispatchMessageResponse{Session: proto.Clone(ev.Session).(*sessionv1.Session), Proposal: proto.Clone(prop).(*sessionv1.MessageProposal)}
		return tx.PutReceipt(rKey, rMethod, res)
	})
	unlock()
	if err != nil {
		return nil, err
	}
	e.publish(events, nil)
	e.noticeProposal(ev, first)
	return res, nil
}

// proposeAnswer keeps a waiting collaborator's answer to the agent's
// question or plan for the owner to send (D11), under the session's lock,
// which it releases.
func (e *Engine) proposeAnswer(ctx context.Context, p *Principal, sess *sessionv1.Session, target *sessionv1.RuntimeRequest, req *sessionv1.RespondRuntimeRequestRequest, unlock func()) (*sessionv1.RespondRuntimeRequestResponse, error) {
	if !p.mayWorkIn(sess) {
		unlock()
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("this session is shared with you to observe"))
	}
	prop := newProposal(p, target.SessionId)
	prop.RequestId = target.RequestId
	switch {
	case target.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT && !req.Decline && len(req.Answers) > 0:
		prop.Answers = req.Answers
		prop.ApprovePlan = false
	case target.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_PLAN_REVIEW && req.ApprovePlan:
		prop.ApprovePlan = true
		prop.Answers = nil
	default:
		unlock()
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only the session's owner can do this"))
	}
	if err := e.checkAttachments(ctx, p, target.SessionId, collectAnswerAttachments(prop.Answers)); err != nil {
		unlock()
		return nil, err
	}
	rKey := receiptKey(p, req.CommandId)
	rMethod := receiptMethod("RespondRuntimeRequest", target.SessionId)
	var res *sessionv1.RespondRuntimeRequestResponse
	var ev *sessionv1.SessionEvent
	var first bool
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		var err error
		if ev, first, err = proposeTx(tx, prop); err != nil {
			return err
		}
		res = &sessionv1.RespondRuntimeRequestResponse{Session: proto.Clone(ev.Session).(*sessionv1.Session), Request: target, Proposal: proto.Clone(prop).(*sessionv1.MessageProposal)}
		return tx.PutReceipt(rKey, rMethod, res)
	})
	unlock()
	if err != nil {
		return nil, err
	}
	e.publish(events, nil)
	e.noticeProposal(ev, first)
	return res, nil
}

func (e *Engine) noticeProposal(ev *sessionv1.SessionEvent, first bool) {
	if !first || e.cfg.OnNotice == nil || ev == nil {
		return
	}
	key := [2]string{ev.GetSessionId(), ev.GetProposal().GetAuthor().GetId()}
	now := time.Now()
	e.proposalNoticeMu.Lock()
	if e.proposalNoticeAt == nil {
		e.proposalNoticeAt = map[[2]string]time.Time{}
	}
	if last, ok := e.proposalNoticeAt[key]; ok && now.Sub(last) < proposalNoticeCooldown {
		e.proposalNoticeMu.Unlock()
		return
	}
	e.proposalNoticeAt[key] = now
	e.proposalNoticeMu.Unlock()
	e.cfg.OnNotice(ev.Session, ev)
}

func (e *Engine) clearProposalNoticeCooldown(sessionID, personID string) {
	if sessionID == "" || personID == "" {
		return
	}
	e.proposalNoticeMu.Lock()
	delete(e.proposalNoticeAt, [2]string{sessionID, personID})
	e.proposalNoticeMu.Unlock()
}

// UpdateProposal is a collaborator editing or withdrawing their message
// waiting for the owner, or acknowledging that the owner declined it.
func (e *Engine) UpdateProposal(ctx context.Context, p *Principal, req *sessionv1.UpdateProposalRequest) (*sessionv1.UpdateProposalResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	preSess, err := e.st.Session(req.SessionId)
	if errors.Is(err, store.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if err != nil {
		return nil, err
	}
	if !p.canViewSession(preSess) || !p.mayWorkIn(preSess) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	rKey := receiptKey(p, req.CommandId)
	rMethod := receiptMethod("UpdateProposal", req.SessionId)
	var cached sessionv1.UpdateProposalResponse
	defer e.lockCommand(rKey)()
	if ok, err := e.st.GetReceipt(rKey, rMethod, &cached); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	} else if ok {
		return &cached, nil
	}
	unlock := sync.OnceFunc(e.lockSession(req.SessionId))
	defer unlock()
	sess, err := e.st.Session(req.SessionId)
	if errors.Is(err, store.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if err != nil {
		return nil, err
	}
	if !p.canViewSession(sess) || !p.mayWorkIn(sess) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	prop, err := e.st.Proposal(req.ProposalId)
	if err != nil || prop.SessionId != req.SessionId {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("message not found"))
	}
	if !samePerson(prop.GetAuthor(), p.Actor) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("you can change only your own messages"))
	}
	now := timestamppb.Now()
	switch c := req.Change.(type) {
	case *sessionv1.UpdateProposalRequest_Edit:
		if err := stillWaiting(prop, req.Revision); err != nil {
			return nil, err
		}
		if prop.RequestId != "" {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("an answer cannot be edited; withdraw it and answer again"))
		}
		if err := e.checkModelSelectionAllowed(p, sess, prop.ModelSelection); err != nil {
			return nil, err
		}
		if err := e.checkAttachments(ctx, p, req.SessionId, c.Edit.GetAttachments()); err != nil {
			return nil, err
		}
		quotes, err := e.checkQuotes(sess, c.Edit.GetQuotes())
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(c.Edit.GetText()) == "" && len(c.Edit.GetAttachments()) == 0 && !hasMark(quotes) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("message text or attachment is required"))
		}
		prop.Text, prop.Attachments, prop.Quotes = c.Edit.GetText(), c.Edit.GetAttachments(), quotes
		prop.Revision++
	case *sessionv1.UpdateProposalRequest_Withdraw:
		if err := stillWaiting(prop, req.Revision); err != nil {
			if prop.Status == sessionv1.ProposalStatus_PROPOSAL_STATUS_SENT {
				return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this message has already been sent; it cannot be withdrawn"))
			}
			return nil, err
		}
		prop.Status = sessionv1.ProposalStatus_PROPOSAL_STATUS_WITHDRAWN
		prop.ResolvedAt = now
	case *sessionv1.UpdateProposalRequest_Acknowledge:
		if prop.Status != sessionv1.ProposalStatus_PROPOSAL_STATUS_DECLINED {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("only a declined message is acknowledged"))
		}
		prop.Acknowledged = true
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("no change given"))
	}
	prop.UpdatedAt = now
	res, events, err := e.writeProposal(prop, func(tx *store.Tx, res *sessionv1.UpdateProposalResponse) error {
		return tx.PutReceipt(rKey, rMethod, res)
	})
	if err != nil {
		return nil, err
	}
	unlock()
	e.publish(events, nil)
	return res, nil
}

// writeProposal stores a changed proposal with its event, and the session
// whose count of waiting ones it may change.
func (e *Engine) writeProposal(prop *sessionv1.MessageProposal, receipt func(*store.Tx, *sessionv1.UpdateProposalResponse) error) (*sessionv1.UpdateProposalResponse, []*sessionv1.SessionEvent, error) {
	var res *sessionv1.UpdateProposalResponse
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		if err := tx.PutProposal(prop); err != nil {
			return err
		}
		sess, err := tx.GetSession(prop.SessionId)
		if err != nil {
			return err
		}
		if err := tx.PutSessionPreserveUpdatedAt(sess); err != nil {
			return err
		}
		if err := tx.AppendEvent(&sessionv1.SessionEvent{SessionId: prop.SessionId, Type: "proposal.updated", Session: sess, Proposal: prop}); err != nil {
			return err
		}
		res = &sessionv1.UpdateProposalResponse{Proposal: proto.Clone(prop).(*sessionv1.MessageProposal)}
		if receipt == nil {
			return nil
		}
		return receipt(tx, res)
	})
	return res, events, err
}

// ResolveProposal is the owner sending or declining a collaborator's
// message (§5.5). Sending carries it out as its author would have, with the
// owner recorded as who confirmed it; if that fails, it stays waiting.
func (e *Engine) ResolveProposal(ctx context.Context, p *Principal, req *sessionv1.ResolveProposalRequest) (*sessionv1.ResolveProposalResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only the session's owner sends or declines its collaborators' messages"))
	}
	rKey := receiptKey(p, req.CommandId)
	rMethod := receiptMethod("ResolveProposal", req.SessionId)
	var cached sessionv1.ResolveProposalResponse
	defer e.lockCommand(rKey)()
	if ok, err := e.st.GetReceipt(rKey, rMethod, &cached); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	} else if ok {
		return &cached, nil
	}
	prop, err := e.st.Proposal(req.ProposalId)
	if err != nil || prop.SessionId != req.SessionId {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("message not found"))
	}
	if !req.Send {
		unlock := sync.OnceFunc(e.lockSession(req.SessionId))
		defer unlock()
		if prop, err = e.st.Proposal(req.ProposalId); err != nil {
			return nil, err
		}
		if err := stillWaiting(prop, req.Revision); err != nil {
			return nil, err
		}
		now := timestamppb.Now()
		prop.Status = sessionv1.ProposalStatus_PROPOSAL_STATUS_DECLINED
		prop.ResolvedBy = proto.Clone(p.Actor).(*sessionv1.Actor)
		prop.ResolvedAt, prop.UpdatedAt = now, now
		var res *sessionv1.ResolveProposalResponse
		_, events, err := e.writeProposal(prop, func(tx *store.Tx, _ *sessionv1.UpdateProposalResponse) error {
			sess, err := tx.GetSession(req.SessionId)
			if err != nil {
				return err
			}
			res = &sessionv1.ResolveProposalResponse{Session: sess, Proposal: proto.Clone(prop).(*sessionv1.MessageProposal)}
			return tx.PutReceipt(rKey, rMethod, res)
		})
		if err != nil {
			return nil, err
		}
		unlock()
		e.clearProposalNoticeCooldown(req.SessionId, prop.GetAuthor().GetId())
		e.publish(events, nil)
		return res, nil
	}

	author := prop.GetAuthor()
	if e.cfg.PersonCollaborates != nil && !e.cfg.PersonCollaborates(req.SessionId, author.GetId()) {
		e.voidProposals(req.SessionId, func(q *sessionv1.MessageProposal) bool { return q.ProposalId == prop.ProposalId })
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("its sender may no longer work in this session"))
	}
	preSess, err := e.st.Session(req.SessionId)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	as := VisitorPrincipal(author.GetId(), author.GetLabel(), map[string]identityv1.ShareRole{req.SessionId: identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT})
	as.Actor = proto.Clone(author).(*sessionv1.Actor)
	if prop.RequestId == "" {
		if err := e.checkModelSelectionAllowed(as, preSess, prop.ModelSelection); err != nil {
			return nil, err
		}
	}
	sctx := withSending(ctx, &proposalSend{id: prop.ProposalId, revision: req.Revision, by: p.Actor})
	var run *sessionv1.Run
	if prop.RequestId != "" {
		if _, err := e.RespondRuntimeRequest(sctx, as, &sessionv1.RespondRuntimeRequestRequest{
			SessionId:   req.SessionId,
			RequestId:   prop.RequestId,
			Answers:     prop.Answers,
			ApprovePlan: prop.ApprovePlan,
		}); err != nil {
			return nil, err
		}
	} else {
		dres, err := e.DispatchMessage(sctx, as, &sessionv1.DispatchMessageRequest{
			SessionId:       req.SessionId,
			Text:            prop.Text,
			Attachments:     prop.Attachments,
			Quotes:          prop.Quotes,
			Intent:          prop.Intent,
			ModelSelection:  prop.ModelSelection,
			InteractionMode: prop.InteractionMode,
		})
		if err != nil {
			return nil, err
		}
		run = dres.GetRun()
	}
	e.clearProposalNoticeCooldown(req.SessionId, author.GetId())
	sent, err := e.st.Proposal(prop.ProposalId)
	if err != nil {
		return nil, err
	}
	sess, err := e.st.Session(req.SessionId)
	if err != nil {
		return nil, err
	}
	res := &sessionv1.ResolveProposalResponse{Session: sess, Proposal: sent, Run: run}
	if _, err := e.st.Mutate(func(tx *store.Tx) error { return tx.PutReceipt(rKey, rMethod, res) }); err != nil {
		return nil, err
	}
	return res, nil
}

// voidProposals voids the session's waiting proposals match picks.
func (e *Engine) voidProposals(sessionID string, match func(*sessionv1.MessageProposal) bool) {
	unlock := sync.OnceFunc(e.lockSession(sessionID))
	defer unlock()
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		pending, err := tx.PendingProposals(sessionID)
		if err != nil {
			return err
		}
		now := timestamppb.Now()
		var voided []*sessionv1.MessageProposal
		for _, q := range pending {
			if !match(q) {
				continue
			}
			q.Status = sessionv1.ProposalStatus_PROPOSAL_STATUS_VOIDED
			q.ResolvedAt, q.UpdatedAt = now, now
			if err := tx.PutProposal(q); err != nil {
				return err
			}
			voided = append(voided, q)
		}
		if len(voided) == 0 {
			return nil
		}
		sess, err := tx.GetSession(sessionID)
		if err != nil {
			return err
		}
		if err := tx.PutSessionPreserveUpdatedAt(sess); err != nil {
			return err
		}
		for _, q := range voided {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{SessionId: sessionID, Type: "proposal.updated", Session: sess, Proposal: q}); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		unlock()
		e.publish(events, nil)
	}
}

// QueuedToProposals turns a person's queued messages into ones waiting for
// the owner, when the owner makes the person's messages wait
// (docs/collaboration-collaborator.md §5.3b): in one transaction each leaves
// the queue and comes back as a proposal with its text, attachments, model
// and time, so no one sees it in both places or in neither.
func (e *Engine) QueuedToProposals(sessionID, personID string) {
	if sessionID == "" || personID == "" {
		return
	}
	unlock := sync.OnceFunc(e.lockSession(sessionID))
	defer unlock()
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(sessionID)
		if err != nil {
			return err
		}
		queued, err := tx.QueuedRuns(sessionID)
		if err != nil {
			return err
		}
		var moved []*sessionv1.Run
		var props []*sessionv1.MessageProposal
		now := timestamppb.Now()
		for _, r := range queued {
			if r.GetAuthor().GetKind() != sessionv1.ActorKind_ACTOR_KIND_PERSON || r.GetAuthor().GetId() != personID {
				continue
			}
			r.Status = sessionv1.RunStatus_RUN_STATUS_CANCELLED
			r.CompletedAt = now
			if err := tx.PutRun(r); err != nil {
				return err
			}
			_ = tx.DeleteTurnItemsAfterRunIds(sessionID, map[string]bool{r.RunId: true})
			prop := &sessionv1.MessageProposal{
				ProposalId:      newID("prp"),
				SessionId:       sessionID,
				Revision:        1,
				Author:          proto.Clone(r.Author).(*sessionv1.Actor),
				Text:            r.Prompt,
				Attachments:     r.Attachments,
				Quotes:          r.Quotes,
				Intent:          r.Intent,
				ModelSelection:  r.ModelSelection,
				InteractionMode: r.InteractionMode,
				Status:          sessionv1.ProposalStatus_PROPOSAL_STATUS_PENDING,
				CreatedAt:       r.CreatedAt,
				UpdatedAt:       now,
			}
			if prop.CreatedAt == nil {
				prop.CreatedAt = now
			}
			if err := tx.PutProposal(prop); err != nil {
				return err
			}
			moved = append(moved, r)
			props = append(props, prop)
		}
		if len(moved) == 0 {
			return nil
		}
		rem, err := tx.QueuedRuns(sessionID)
		if err != nil {
			return err
		}
		sNow.QueuedRunCount = uint32(len(rem))
		if sNow.ActiveRunId == "" && len(rem) == 0 {
			sNow.QueueHeld = false
			if sNow.Status == sessionv1.SessionStatus_SESSION_STATUS_QUEUED {
				sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
			}
		}
		if err := putSessionSynced(tx, sNow); err != nil {
			return err
		}
		for _, r := range moved {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{SessionId: sessionID, Type: "queue.updated", Session: sNow, Run: r}); err != nil {
				return err
			}
		}
		for _, prop := range props {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{SessionId: sessionID, Type: "proposal.updated", Session: sNow, Proposal: prop}); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		unlock()
		e.publish(events, nil)
	}
}

// A person's uploads, for the limit on what they upload that no message
// uses yet (§5.8). Compaction removes such content in time: nothing refers
// to it.
const (
	personUploadLimit  = 100 << 20
	personUploadWindow = 24 * time.Hour
)

type personUploadRec struct {
	id      uint64
	digest  string
	size    int
	at      time.Time
	pending bool
}

func (e *Engine) seedPersonUploads() {
	sessions, err := e.st.QuerySessions(store.SessionFilter{IncludeArchived: true, IncludeSide: true})
	if err != nil {
		return
	}
	e.uploadsMu.Lock()
	defer e.uploadsMu.Unlock()
	if e.personUploads == nil {
		e.personUploads = map[string][]personUploadRec{}
	}
	seen := map[[2]string]bool{}
	for _, s := range sessions {
		proj, err := e.st.Projection(s.SessionId)
		if err != nil || proj == nil {
			continue
		}
		committed := map[string]bool{}
		for _, d := range e.sessionBlobDigests(proj) {
			committed[d] = true
		}
		for _, q := range proj.Proposals {
			if q.GetAuthor().GetKind() != sessionv1.ActorKind_ACTOR_KIND_PERSON {
				continue
			}
			pid := q.GetAuthor().GetId()
			if pid == "" {
				continue
			}
			at := time.Now()
			if q.GetCreatedAt() != nil {
				at = q.GetCreatedAt().AsTime()
			}
			add := func(d string) {
				if d == "" || committed[d] || seen[[2]string{pid, d}] {
					return
				}
				_, _, sz, bErr := e.st.BlobInfo(d)
				if bErr != nil {
					return
				}
				seen[[2]string{pid, d}] = true
				e.personUploads[pid] = append(e.personUploads[pid], personUploadRec{
					digest: d,
					size:   int(sz),
					at:     at,
				})
			}
			for _, a := range q.Attachments {
				add(a.GetBlobSha256())
			}
			for _, ans := range q.Answers {
				for _, a := range ans.GetAttachments() {
					add(a.GetBlobSha256())
				}
			}
		}
	}
}

func (e *Engine) personUploaded(personID, digest string) bool {
	if personID == "" || digest == "" {
		return false
	}
	e.uploadsMu.Lock()
	defer e.uploadsMu.Unlock()
	for _, u := range e.personUploads[personID] {
		if !u.pending && u.digest == digest {
			return true
		}
	}
	return false
}

func (e *Engine) hasPersonUpload(digest string) bool {
	if digest == "" {
		return false
	}
	e.uploadsMu.Lock()
	defer e.uploadsMu.Unlock()
	for _, list := range e.personUploads {
		for _, u := range list {
			if !u.pending && u.digest == digest {
				return true
			}
		}
	}
	return false
}

// personUpload checks that a person who collaborates somewhere may upload
// size bytes more; done records the upload once stored. Anyone else may.
func (e *Engine) personUpload(p *Principal, size int) (done func(digest string, err error), err error) {
	noop := func(string, error) {}
	if p == nil || p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_PERSON {
		return noop, nil
	}
	collaborates := false
	for _, r := range p.sessionRoles() {
		collaborates = collaborates || Collaborates(r)
	}
	if !collaborates {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("read only"))
	}
	used := map[string]bool{}
	inProposal := map[string]bool{}
	for _, id := range p.allowedSessionIDs() {
		proj, err := e.st.Projection(id)
		if err != nil || proj == nil {
			continue
		}
		for _, d := range e.sessionBlobDigests(proj) {
			used[d] = true
		}
		for _, q := range proj.Proposals {
			for _, a := range q.Attachments {
				inProposal[a.GetBlobSha256()] = true
			}
			for _, ans := range q.Answers {
				for _, a := range ans.GetAttachments() {
					inProposal[a.GetBlobSha256()] = true
				}
			}
		}
	}
	person := p.Actor.GetId()
	e.uploadsMu.Lock()
	if e.personUploads == nil {
		e.personUploads = map[string][]personUploadRec{}
	}
	now := time.Now()
	cutoff := now.Add(-personUploadWindow)
	recent := e.personUploads[person][:0]
	unused := size
	for _, u := range e.personUploads[person] {
		if !u.pending && u.at.Before(cutoff) && !inProposal[u.digest] {
			continue
		}
		recent = append(recent, u)
		if u.pending || !used[u.digest] {
			unused += u.size
		}
	}
	e.personUploads[person] = recent
	if unused > personUploadLimit {
		e.uploadsMu.Unlock()
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("you have uploaded 100 MB that no message uses yet; send or remove some first"))
	}
	e.nextUploadID++
	resID := e.nextUploadID
	e.personUploads[person] = append(e.personUploads[person], personUploadRec{
		id:      resID,
		size:    size,
		at:      now,
		pending: true,
	})
	e.uploadsMu.Unlock()

	return func(digest string, err error) {
		e.uploadsMu.Lock()
		defer e.uploadsMu.Unlock()
		list := e.personUploads[person]
		idx := slices.IndexFunc(list, func(u personUploadRec) bool { return u.pending && u.id == resID })
		if idx < 0 {
			return
		}
		if err != nil || digest == "" {
			e.personUploads[person] = slices.Delete(list, idx, idx+1)
			return
		}
		dup := slices.IndexFunc(list, func(u personUploadRec) bool { return !u.pending && u.digest == digest })
		if dup >= 0 {
			list[dup].at = time.Now()
			e.personUploads[person] = slices.Delete(list, idx, idx+1)
			return
		}
		list[idx].digest = digest
		list[idx].at = time.Now()
		list[idx].pending = false
		list[idx].id = 0
	}, nil
}
