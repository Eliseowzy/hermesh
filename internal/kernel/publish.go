package kernel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	_ "image/gif"  // DecodeConfig
	_ "image/jpeg" // DecodeConfig
	_ "image/png"  // DecodeConfig
	"slices"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	publishv1 "github.com/hermeshai/hermesh/gen/go/hermesh/publish/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
)

// The copy of a conversation its owner publishes on a web page (docs/session-web-share.md
// §4). It goes to a server that can read it, so it is made of what is named here and nothing
// else: what people wrote, what the agent said and asked, and how much it did. An item of a
// kind not named here is not in it.

const (
	publishedFormat = 1
	// A segment ends where the next turn does not fit: segments before the last stay the same
	// as the conversation goes on, and need not be sent again. Another size, or another way to
	// cut, makes every published session's next update a whole one.
	publishedSegmentBytes = 256 << 10
	// A picture's target in a reply, before its sha256; alone for one not in the copy.
	publishedImageScheme = "published-image:"
)

var errPublishedTooLong = connect.NewError(connect.CodeResourceExhausted, errors.New("the conversation is too long to share on the web"))

// ExportPublishedSession sends the copy's objects, less those req says are there already, then
// its manifest.
func (e *Engine) ExportPublishedSession(ctx context.Context, p *Principal, req *sessionv1.ExportPublishedSessionRequest, send func(*sessionv1.ExportPublishedSessionResponse) error) error {
	if p == nil {
		return connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER {
		return connect.NewError(connect.CodePermissionDenied, errors.New("only its owner shares a session on the web"))
	}
	proj, err := e.st.Projection(req.GetSessionId())
	if errors.Is(err, store.ErrNotFound) {
		return connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if err != nil {
		return err
	}
	if isHerConversation(proj.Session) {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("a conversation with Her cannot be shared on the web"))
	}
	turns, lastRun := publishedTurns(proj)
	if len(turns) == 0 {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("nothing to share yet: no turn has ended"))
	}
	limits := req.GetLimits()
	var text uint64
	for _, t := range turns {
		text += uint64(proto.Size(t.PublishedTurn))
	}
	if limits.GetTextBytes() > 0 && text > limits.GetTextBytes() {
		return errPublishedTooLong
	}

	x := &publishedExport{e: e, sessionID: req.GetSessionId(), limits: limits, send: send, sent: map[string]bool{},
		images: map[string]*publishv1.PublishedImage{}, shown: map[*publishv1.PublishedPart][]string{}}
	for _, sha := range req.GetHaveSha256S() {
		x.sent[sha] = true
	}
	manifest := &publishv1.PublishedManifest{LastRunId: lastRun, TurnCount: endedTurnCount(proj.Session), CapturedAt: timestamppb.Now()}
	// The replies before the segments: a segment says which pictures are in the copy.
	for _, t := range turns {
		if err := x.replies(ctx, t); err != nil {
			return err
		}
	}
	for _, seg := range publishedSegments(turns) {
		x.listImages(seg)
		if limits.GetSegmentBytes() > 0 && uint64(proto.Size(seg)) > limits.GetSegmentBytes() {
			return errPublishedTooLong
		}
		sha, err := x.message(publishv1.PublishedObjectKind_PUBLISHED_OBJECT_KIND_SEGMENT, seg)
		if err != nil {
			return err
		}
		manifest.SegmentSha256S = append(manifest.SegmentSha256S, sha)
	}
	manifest.HeadSha256, err = x.message(publishv1.PublishedObjectKind_PUBLISHED_OBJECT_KIND_HEAD,
		&publishv1.PublishedHead{Format: publishedFormat, Title: proj.Session.GetTitle()})
	if err != nil {
		return err
	}
	manifest.ImageSha256S = x.imageOrder
	return send(&sessionv1.ExportPublishedSessionResponse{Payload: &sessionv1.ExportPublishedSessionResponse_Manifest{Manifest: manifest}})
}

type publishedTurn struct {
	*publishv1.PublishedTurn
	runID string
}

// endedTurnCount is the turns of a session that ended, as the apps count them (finishedTurns in
// packages/core): turn_count has one from its start.
func endedTurnCount(s *sessionv1.Session) uint32 {
	n := s.GetProgress().GetTurnCount()
	switch s.GetStatus() {
	case sessionv1.SessionStatus_SESSION_STATUS_RUNNING, sessionv1.SessionStatus_SESSION_STATUS_PREPARING, sessionv1.SessionStatus_SESSION_STATUS_QUEUED:
	case sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT:
		if s.GetActiveRunId() == "" {
			return n
		}
	default:
		return n
	}
	return max(n, 1) - 1
}

// publishedTurns is the turns that ended and what the copy has of each, their replies as the
// agent wrote them; and the last of them, whether it has something to show or not.
func publishedTurns(proj *sessionv1.SessionProjection) (turns []publishedTurn, lastRun string) {
	items := map[string][]*sessionv1.TurnItem{}
	for _, it := range proj.Items {
		items[it.GetRunId()] = append(items[it.GetRunId()], it)
	}
	reqs := map[string]*sessionv1.RuntimeRequest{}
	for _, r := range proj.Requests {
		reqs[r.GetRequestId()] = r
	}
	for _, run := range proj.Runs {
		t := publishedTurn{runID: run.GetRunId(), PublishedTurn: &publishv1.PublishedTurn{At: run.GetStartedAt()}}
		switch run.GetStatus() {
		case sessionv1.RunStatus_RUN_STATUS_COMPLETED:
		case sessionv1.RunStatus_RUN_STATUS_INTERRUPTED, sessionv1.RunStatus_RUN_STATUS_FAILED:
			t.Unfinished = true
		default:
			continue
		}
		lastRun = run.GetRunId()
		if t.At == nil {
			t.At = run.GetCreatedAt()
		}
		if t.Parts = publishedParts(run, items[run.GetRunId()], reqs); len(t.Parts) > 0 {
			turns = append(turns, t)
		}
	}
	return turns, lastRun
}

func publishedParts(run *sessionv1.Run, items []*sessionv1.TurnItem, reqs map[string]*sessionv1.RuntimeRequest) []*publishv1.PublishedPart {
	var parts []*publishv1.PublishedPart
	var commands uint32
	files := map[string]bool{}
	worked := func() {
		if commands > 0 || len(files) > 0 {
			parts = append(parts, &publishv1.PublishedPart{Part: &publishv1.PublishedPart_Work{Work: &publishv1.PublishedWork{Commands: commands, Files: uint32(len(files))}}})
		}
		commands = 0
		clear(files)
	}
	for _, it := range items {
		var part *publishv1.PublishedPart
		switch it.GetKind() {
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE:
			if m := publishedMessage(run, it); m != nil {
				part = &publishv1.PublishedPart{Part: &publishv1.PublishedPart_Message{Message: m}}
			}
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE:
			part = publishedReply(it.GetText())
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_PROPOSED_PLAN:
			text := it.GetText()
			if it.GetPlanTitle() != "" && !strings.HasPrefix(strings.TrimSpace(text), "#") {
				text = "### " + it.GetPlanTitle() + "\n\n" + text
			}
			part = publishedReply(text)
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_RUNTIME_REQUEST:
			if q := publishedQuestion(reqs[it.GetRequestId()]); q != nil {
				part = &publishv1.PublishedPart{Part: &publishv1.PublishedPart_Question{Question: q}}
			}
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION:
			commands++
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_FILE_CHANGE:
			files[it.GetFilePath()] = true
		}
		if part != nil {
			worked()
			parts = append(parts, part)
		}
	}
	worked()
	return parts
}

func publishedReply(text string) *publishv1.PublishedPart {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return &publishv1.PublishedPart{Part: &publishv1.PublishedPart_Reply{Reply: text}}
}

// publishedMessage is a message a person wrote; nil for one Her, another agent or this machine
// sent.
func publishedMessage(run *sessionv1.Run, it *sessionv1.TurnItem) *publishv1.PublishedMessage {
	by := it.GetActor()
	if by == nil {
		by = run.GetAuthor()
	}
	m := &publishv1.PublishedMessage{Text: it.GetText(), Attachments: uint32(len(it.GetAttachments()))}
	switch by.GetKind() {
	case sessionv1.ActorKind_ACTOR_KIND_OWNER:
	case sessionv1.ActorKind_ACTOR_KIND_PERSON:
		m.Author = by.GetLabel()
	default:
		return nil
	}
	// The answers to a question, which the question has: this has the secret ones too.
	if strings.HasPrefix(m.Text, answersMessagePrefix) {
		return nil
	}
	for _, q := range it.GetQuotes() {
		m.Quotes = append(m.Quotes, &publishv1.PublishedQuote{Text: q.GetText(), Note: q.GetNote()})
	}
	if strings.TrimSpace(m.Text) == "" && len(m.Quotes) == 0 && m.Attachments == 0 {
		return nil
	}
	return m
}

// publishedQuestion is a settled question of the agent's; nil for one that waits, and for an
// approval, a plan's review or a secret asked for.
func publishedQuestion(req *sessionv1.RuntimeRequest) *publishv1.PublishedQuestion {
	if req.GetKind() != sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT || req.GetStatus() == sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING {
		return nil
	}
	out := &publishv1.PublishedQuestion{Outcome: publishv1.PublishedQuestionOutcome_PUBLISHED_QUESTION_OUTCOME_UNANSWERED}
	answered := req.GetQuestionResolution() == sessionv1.QuestionResolution_QUESTION_RESOLUTION_ANSWERED
	if answered {
		out.Outcome = publishv1.PublishedQuestionOutcome_PUBLISHED_QUESTION_OUTCOME_ANSWERED
	}
	for _, q := range req.GetUserInput().GetQuestions() {
		item := &publishv1.PublishedQuestionItem{Header: q.GetHeader(), Text: q.GetText(), Secret: q.GetSecret()}
		for _, o := range q.GetOptions() {
			item.Options = append(item.Options, o.GetLabel())
		}
		if a := req.GetResolvedAnswers()[q.GetId()]; a != nil && answered && !q.GetSecret() {
			item.Selected, item.Answer = a.GetSelectedOptions(), a.GetCustomText()
		}
		out.Items = append(out.Items, item)
	}
	if len(out.Items) == 0 {
		return nil
	}
	return out
}

// publishedSegments cuts the turns into segments, from the first: a turn whole, unless it alone
// is more than a segment, which is cut between its parts. A part is never cut.
func publishedSegments(turns []publishedTurn) []*publishv1.PublishedSegment {
	var out []*publishv1.PublishedSegment
	cur, size := &publishv1.PublishedSegment{}, 0
	add := func(t *publishv1.PublishedTurn, n int) {
		if size > 0 && size+n > publishedSegmentBytes {
			out = append(out, cur)
			cur, size = &publishv1.PublishedSegment{}, 0
		}
		cur.Turns = append(cur.Turns, t)
		size += n
	}
	for _, t := range turns {
		if n := proto.Size(t.PublishedTurn); n <= publishedSegmentBytes {
			add(t.PublishedTurn, n)
			continue
		}
		piece, n := &publishv1.PublishedTurn{At: t.At}, 0
		for _, part := range t.Parts {
			pn := proto.Size(part)
			if n > 0 && n+pn > publishedSegmentBytes {
				add(piece, n)
				piece, n = &publishv1.PublishedTurn{At: t.At, Continued: true}, 0
			}
			piece.Parts = append(piece.Parts, part)
			n += pn
		}
		piece.Unfinished = t.Unfinished
		add(piece, n)
	}
	return append(out, cur)
}

// publishedExport sends one copy's objects, each once.
type publishedExport struct {
	e         *Engine
	sessionID string
	limits    *publishv1.PublishLimits
	send      func(*sessionv1.ExportPublishedSessionResponse) error
	sent      map[string]bool
	// The pictures in the copy, by sha256 and as first shown; and those of each reply.
	images     map[string]*publishv1.PublishedImage
	imageOrder []string
	imageBytes uint64
	shown      map[*publishv1.PublishedPart][]string
}

func (x *publishedExport) object(kind publishv1.PublishedObjectKind, sha string, data []byte) error {
	if x.sent[sha] {
		return nil
	}
	x.sent[sha] = true
	return x.send(&sessionv1.ExportPublishedSessionResponse{Payload: &sessionv1.ExportPublishedSessionResponse_Object{
		Object: &publishv1.PublishedObject{Kind: kind, Sha256: sha, Data: data}}})
}

func (x *publishedExport) message(kind publishv1.PublishedObjectKind, m proto.Message) (string, error) {
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	if err != nil {
		return "", err
	}
	sha := publishedSHA(data)
	return sha, x.object(kind, sha, data)
}

func publishedSHA(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// replies makes a turn's replies fit to leave this machine, and sends the pictures they show.
func (x *publishedExport) replies(ctx context.Context, t publishedTurn) error {
	var files *filesScope
	var failed error
	for _, part := range t.Parts {
		reply, ok := part.Part.(*publishv1.PublishedPart_Reply)
		if !ok {
			continue
		}
		reply.Reply = publishReply(reply.Reply, func(target string) string {
			asked := replyPath(target, true)
			if asked == "" || failed != nil {
				return ""
			}
			if files == nil {
				// As a person the session is shared with reads its files: what the conversation
				// shows, not all that its owner may open.
				who := VisitorPrincipal("", "", map[string]identityv1.ShareRole{x.sessionID: identityv1.ShareRole_SHARE_ROLE_OBSERVER})
				var err error
				if files, err = x.e.filesScope(ctx, who, x.sessionID, t.runID); err != nil {
					return "" // the project is gone, and its pictures
				}
			}
			var sha string
			if sha, failed = x.picture(ctx, files, asked); sha != "" {
				x.shown[part] = append(x.shown[part], sha)
			}
			return sha
		})
		if failed != nil {
			return failed
		}
	}
	return ctx.Err()
}

// picture sends the picture a reply shows, and is its sha256; "" for one the copy goes without.
func (x *publishedExport) picture(ctx context.Context, files *filesScope, asked string) (string, error) {
	if !files.shown.shows(ctx, asked) {
		return "", nil
	}
	s, rel, _ := files.route(asked)
	f, err := x.e.fileSource(ctx, s, rel)
	if err != nil || f.size > maxFileImage {
		return "", nil
	}
	data, err := f.bytes(ctx, x.e, s)
	if err != nil || len(data) > maxFileImage || imageMime(data) == "" {
		return "", nil
	}
	sha := publishedSHA(data)
	if x.images[sha] != nil {
		return sha, nil
	}
	n := uint64(len(data))
	if m := x.limits.GetImages(); m > 0 && len(x.imageOrder) >= int(m) {
		return "", nil
	}
	if m := x.limits.GetImagesBytes(); m > 0 && x.imageBytes+n > m {
		return "", nil
	}
	img := &publishv1.PublishedImage{Sha256: sha}
	if c, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil { // no WebP
		img.Width, img.Height = uint32(c.Width), uint32(c.Height)
	}
	x.images[sha], x.imageOrder, x.imageBytes = img, append(x.imageOrder, sha), x.imageBytes+n
	return sha, x.object(publishv1.PublishedObjectKind_PUBLISHED_OBJECT_KIND_IMAGE, sha, data)
}

func (x *publishedExport) listImages(seg *publishv1.PublishedSegment) {
	var listed []string
	for _, t := range seg.Turns {
		for _, part := range t.Parts {
			for _, sha := range x.shown[part] {
				if !slices.Contains(listed, sha) {
					listed = append(listed, sha)
					seg.Images = append(seg.Images, x.images[sha])
				}
			}
		}
	}
}
