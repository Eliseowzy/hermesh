package kernel

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/policy"
	"github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/runtime"
)

// Side chats (docs/side-chat.md): the owner asks about a session without interrupting it, in
// a session of its own that knows what that one is about, and only reads.

const (
	sideHandoffChars  = 24000 // of its session, for an agent that starts without its history
	sideOwnChars      = 8000  // of the side chat so far, for the same
	sideProgressChars = 6000  // of what its session did since the last question
)

// OpenSideChat returns the session's side chat, made empty when it has none yet.
func (e *Engine) OpenSideChat(_ context.Context, p *Principal, req *sessionv1.OpenSideChatRequest) (*sessionv1.OpenSideChatResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only the owner has side chats"))
	}
	defer e.lockSession(req.ParentSessionId)()
	parent, err := e.st.Session(req.ParentSessionId)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if side, err := e.st.SideChat(parent.SessionId); err == nil {
		return &sessionv1.OpenSideChatResponse{Session: side}, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	switch {
	case isHerConversation(parent):
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("a conversation with Her has no side chat"))
	case store.SideOf(parent) != "":
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("a side chat has no side chat of its own"))
	case parent.GetProgress().GetTurnCount() == 0:
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the session has nothing to ask about yet"))
	}
	if err := e.sideParentOpen(parent); err != nil {
		return nil, err
	}
	if err := e.checkSideAgent(parent.ProjectId, parent.GetModelSelection().GetInstanceId()); err != nil {
		return nil, err
	}
	side := &sessionv1.Session{
		SessionId:      e.newSessionID(),
		MachineId:      e.currentMachineID(),
		ProjectId:      parent.ProjectId,
		Title:          parent.Title,
		TitleRenamed:   true, // none is generated
		TitleState:     sessionv1.TitleState_TITLE_STATE_LOCKED,
		TitleLocale:    parent.TitleLocale,
		Status:         sessionv1.SessionStatus_SESSION_STATUS_IDLE,
		CreatedBy:      "owner",
		ModelSelection: proto.CloneOf(parent.ModelSelection),
		// Its gate asks no mode (sideGate); the narrowest, for whatever else might.
		RuntimeMode:          identityv1.RuntimeMode_RUNTIME_MODE_SUPERVISED,
		EffectiveRuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_SUPERVISED,
		MaxRuntimeMode:       identityv1.RuntimeMode_RUNTIME_MODE_SUPERVISED,
		InteractionMode:      sessionv1.InteractionMode_INTERACTION_MODE_CODE,
		Actor:                proto.CloneOf(p.Actor),
		Progress:             &sessionv1.SessionProgress{},
		Lineage: &sessionv1.SessionLineage{
			ParentSessionId: parent.SessionId,
			Relationship:    store.SideRelationship,
			Controllable:    true,
		},
	}
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		if err := putSessionSynced(tx, side); err != nil {
			return err
		}
		return tx.AppendEvent(&sessionv1.SessionEvent{SessionId: side.SessionId, Type: "session.created", Session: side})
	})
	if err != nil {
		return nil, err
	}
	e.publish(events, nil)
	return &sessionv1.OpenSideChatResponse{Session: side}, nil
}

// sideParentOpen refuses a side chat of a session that is over, or on its way elsewhere.
func (e *Engine) sideParentOpen(parent *sessionv1.Session) error {
	if parent.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("the session is archived; unarchive it first"))
	}
	return e.migrationFrozen(parent.SessionId)
}

// checkSideAgent refuses an agent not known to keep to reading.
func (e *Engine) checkSideAgent(projectID, instanceID string) error {
	cfg, drv, err := e.resolveInstanceConfig(nil, projectID, instanceID)
	if err != nil {
		return err
	}
	if !drv.Capabilities(cfg.GetAcpFlavor()).GetSideChat() {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("%s does not support side chats", cmp.Or(cfg.GetDisplayName(), instanceID)))
	}
	return nil
}

// checkSideDispatch refuses a question in a side chat whose session cannot be asked about.
func (e *Engine) checkSideDispatch(sess *sessionv1.Session) error {
	parentID := store.SideOf(sess)
	if parentID == "" {
		return nil
	}
	parent, err := e.st.Session(parentID)
	if err != nil {
		return connect.NewError(connect.CodeNotFound, errors.New("the side chat's session is gone"))
	}
	return e.sideParentOpen(parent)
}

// sideWorkdir is the folder of the session a side chat belongs to. One still setting its
// folder up, in its first turn, is waited for.
func (e *Engine) sideWorkdir(ctx context.Context, side *sessionv1.Session) (string, error) {
	for {
		parent, err := e.st.Session(store.SideOf(side))
		if err != nil {
			return "", err
		}
		if parent.ActiveRunId == "" || parent.ActiveProviderSessionId != "" || parent.GetWorkspaceStrategy().GetMode() != identityv1.Workspace_WORKSPACE_WORKTREE {
			return e.resolveWorkdirCtx(ctx, parent)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// sideGate answers what a side chat's agent asks to do: it may read and search, and is told so
// of anything else. It never asks the owner, so a side chat never waits for an approval.
func (e *Engine) sideGate(projectID, workdir string, req runtime.ToolGateRequest) runtime.ToolGateResult {
	deny := func(why string) runtime.ToolGateResult {
		return runtime.ToolGateResult{Feedback: "This is a side chat: it only reads. " + why}
	}
	a := req.Approval
	if req.Kind != sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_TOOL_APPROVAL || a == nil {
		return deny("Nobody answers requests here; write what you would ask in your reply instead.")
	}
	switch a.ToolCategory {
	case "read":
		scope := policy.SandboxScope{WorkspaceRoot: workdir}
		if e.cfg.ReadDirs != nil {
			scope.ExtraRoots = e.cfg.ReadDirs(projectID)
		}
		if a.TargetPath != "" {
			if inside, _, _ := scope.CheckPath(a.TargetPath); !inside {
				return deny("Files outside the project cannot be read here.")
			}
		}
		return runtime.ToolGateResult{Allowed: true}
	case "command":
		if policy.ReadOnlyCommand(a.Command) {
			return runtime.ToolGateResult{Allowed: true}
		}
		return deny("Only plain ls, cat, head, tail, wc, rg, grep, find, sort, uniq and read-only git commands run here, with no redirection, variables or command substitution.")
	}
	return deny("Do not try another way. If the owner wants this done, say they can bring it back to the main conversation, or turn this side chat into a session of its own.")
}

// followSide has a session's side chat archived, or restored, with it. The session is locked.
func (e *Engine) followSide(ctx context.Context, parentID string, archived bool, graceSeconds uint32) {
	side, err := e.st.SideChat(parentID)
	if err != nil || archived == (side.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED) {
		return
	}
	owner := OwnerPrincipal("owner", "Owner")
	if archived {
		e.stopSide(ctx, side)
	}
	if _, err := e.UpdateSession(ctx, owner, &sessionv1.UpdateSessionRequest{
		SessionId: side.SessionId, HasArchived: true, Archived: archived, ArchiveGraceSeconds: graceSeconds,
	}); err != nil {
		e.log.Warn("the side chat did not follow its session", "session", parentID, "archived", archived, "err", err)
	}
}

// stopSide ends what a side chat is answering, and drops the questions behind it.
func (e *Engine) stopSide(ctx context.Context, side *sessionv1.Session) {
	owner := OwnerPrincipal("owner", "Owner")
	runs, _ := e.st.Runs(side.SessionId)
	for _, r := range runs {
		if r.Status == sessionv1.RunStatus_RUN_STATUS_QUEUED {
			_, _ = e.ManageQueue(ctx, owner, &sessionv1.ManageQueueRequest{
				SessionId: side.SessionId, RunId: r.RunId, Operation: sessionv1.QueueOperation_QUEUE_OPERATION_CANCEL,
			})
		}
	}
	if side.ActiveRunId != "" {
		_, _ = e.InterruptSession(ctx, owner, &sessionv1.InterruptSessionRequest{SessionId: side.SessionId, RunId: side.ActiveRunId, Force: true})
	}
}

// sideTurn is what one question in a side chat takes from the session it belongs to.
type sideTurn struct {
	e        *Engine
	parentID string
	sideID   string
	run      *sessionv1.Run
	runs     []*sessionv1.Run // the side chat's
	since    time.Time        // what its session did up to here, the agent knows
	forked   bool             // it starts from its session's own conversation, whose running turn is not all there
	toldAt   time.Time
}

func (e *Engine) newSideTurn(side *sessionv1.Session, runs []*sessionv1.Run, run *sessionv1.Run) (*sideTurn, error) {
	t := &sideTurn{e: e, parentID: store.SideOf(side), sideID: side.SessionId, run: run, runs: runs, since: time.Now()}
	if side.SideToldAt != nil {
		t.since = side.SideToldAt.AsTime()
	}
	_, err := e.st.Session(t.parentID)
	return t, err
}

// forkOf binds a side chat not yet started to a copy of its session's own conversation: the
// agent then has all of it, already in the provider's cache. nil when it has to be told instead:
// another agent, which has not got it.
func (t *sideTurn) forkOf(sideID string, cfg *sessionv1.ProviderInstanceConfig) *sessionv1.ProviderSession {
	parent, err := t.e.st.Session(t.parentID)
	if err != nil || parent.ActiveProviderSessionId == "" {
		return nil
	}
	pss, _ := t.e.st.ProviderSessions(t.parentID)
	i := slices.IndexFunc(pss, func(ps *sessionv1.ProviderSession) bool {
		return ps.ProviderSessionId == parent.ActiveProviderSessionId
	})
	if i < 0 || pss[i].InstanceId != cfg.InstanceId || pss[i].ResumeCursor == "" {
		return nil
	}
	t.forked = true
	return &sessionv1.ProviderSession{
		ProviderSessionId: newID("ps"),
		SessionId:         sideID,
		InstanceId:        cfg.InstanceId,
		Driver:            cfg.Driver,
		ResumeCursor:      pss[i].ResumeCursor,
		ResumeAtItemId:    pss[i].ResumeAtItemId,
		ForkOnResume:      true,
	}
}

// handoff tells an agent that starts without either conversation of both.
func (t *sideTurn) handoff() string {
	t.forked, t.since = false, time.Now()
	entries, plan := t.entries(t.parentID, func(*sessionv1.TurnItem) bool { return true })
	var b strings.Builder
	b.WriteString("<main_conversation>\n")
	if plan != "" {
		b.WriteString("[Latest plan]: " + truncateMiddle(plan, sideHandoffChars/4) + "\n")
	}
	b.WriteString(keepLatest(entries, sideHandoffChars*3/4))
	b.WriteString("\n</main_conversation>")
	own, _ := t.entries(t.sideID, func(it *sessionv1.TurnItem) bool { return it.RunId != t.run.RunId })
	if len(own) > 0 {
		b.WriteString("\n\n<side_chat_so_far>\n" + keepLatest(own, sideOwnChars) + "\n</side_chat_so_far>")
	}
	return strings.ToValidUTF8(b.String(), "")
}

func (t *sideTurn) entries(sessionID string, include func(*sessionv1.TurnItem) bool) (entries []string, plan string) {
	items, _ := t.e.st.TurnItems(sessionID)
	reqs, _ := t.e.st.RuntimeRequests(sessionID)
	byID := map[string]*sessionv1.RuntimeRequest{}
	for _, r := range reqs {
		byID[r.RequestId] = r
	}
	items = slices.DeleteFunc(items, func(it *sessionv1.TurnItem) bool { return !include(it) })
	entries, plan, _ = handoffEntries(items, byID, t.e.attachmentPath(sessionID))
	return entries, plan
}

// keepLatest joins the last of entries that fit in max characters, the very last one always.
func keepLatest(entries []string, max int) string {
	used, from := 0, len(entries)
	for from > 0 && (from == len(entries) || used+len(entries[from-1]) < max) {
		from--
		used += len(entries[from]) + 1
	}
	kept := strings.Join(entries[from:], "\n")
	if from > 0 {
		kept = fmt.Sprintf("... (%d earlier entries left out) ...\n", from) + kept
	}
	return kept
}

const sideBoundary = `[Hermesh] You are now in a side chat, not in the main conversation. You know all of the conversation before this, and answer from it freely. But its tasks, plans and to-dos are carried on by the main conversation, which may be working right now: do not take them over, and do not offer to redo them.
You can only read here: open and search files, and run plain ls, cat, rg, grep, find and read-only git commands such as git status, git log and git diff. You cannot change any file or state, run other commands, or use the hermesh command. When asked to change something, say that it can be brought back to the main conversation, or that this side chat can be turned into a session of its own.
Answer from what you already know first, and look at files only when you have to. Be direct and brief, in the language of the question. How the main conversation is getting on comes with each question for you to know; speak of it only when the question is about it.`

// sidePromoted goes before the first message of a session a side chat was turned into.
const sidePromoted = "[Hermesh] This side chat is now a session of its own. What was said about only reading here no longer applies: you can change files and run commands as in any session, in the same folder as the main conversation. What you were told of how that one is getting on may no longer be so."

// preamble is what goes before the owner's question: how the main conversation is getting on,
// and first of all, to an agent that has not been told, what a side chat is.
func (t *sideTurn) preamble(ps *sessionv1.ProviderSession, handedOff bool) string {
	progress := t.progress()
	knows := !handedOff && slices.ContainsFunc(t.runs, func(r *sessionv1.Run) bool {
		return r.RunId != t.run.RunId && r.ProviderSessionId == ps.ProviderSessionId && r.Status == sessionv1.RunStatus_RUN_STATUS_COMPLETED
	})
	if knows {
		return progress
	}
	return sideBoundary + "\n\n" + progress
}

func (t *sideTurn) progress() string {
	t.toldAt = time.Now()
	parent, err := t.e.st.Session(t.parentID)
	if err != nil {
		return ""
	}
	var active *sessionv1.Run
	if parent.ActiveRunId != "" {
		active, _ = t.e.st.Run(parent.ActiveRunId)
	}
	taskTold, rewound := false, ""
	var doing []string
	entries, _ := t.entries(t.parentID, func(it *sessionv1.TurnItem) bool {
		if it.Command != "" && it.Status == "running" {
			doing = append(doing, fmt.Sprintf("%s (for %s)", truncateMiddle(it.Command, 500), time.Since(it.GetCreatedAt().AsTime()).Round(time.Second)))
			return false
		}
		in := it.GetUpdatedAt().AsTime().After(t.since) || (t.forked && active != nil && it.RunId == active.RunId)
		if in && active != nil && it.RunId == active.RunId && it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE {
			taskTold = true
		}
		if in && it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_SYSTEM_NOTICE && strings.HasPrefix(it.ItemId, "rb_") {
			rewound = fmt.Sprintf("taken back to turn %d", parent.GetProgress().GetTurnCount())
		}
		return in
	})
	if parent.GetProgress().GetTurnCount() == 0 {
		rewound = "taken back to its start"
	}

	var b strings.Builder
	b.WriteString("<main_conversation_now>\n[Status]: " + t.status(parent, active) + "\n")
	if rewound != "" {
		b.WriteString("[Rewound]: it was " + rewound + "; what came after that no longer holds.\n")
	}
	if active != nil && !taskTold {
		b.WriteString("[Its task now]: " + truncateMiddle(strings.TrimSpace(active.Prompt), 1500) + "\n")
	}
	if tool := parent.GetProgress().GetCurrentTool(); len(doing) == 0 && active != nil && tool != "" {
		doing = []string{truncateMiddle(tool, 500)}
	}
	if len(doing) > 0 {
		b.WriteString("[Doing now]: " + strings.Join(doing, "; "))
		if t.forked {
			b.WriteString(". This is live and certain. Your copy of the conversation was taken while this ran, so it may say there that the call was interrupted and its outcome unknown: that is not so, and not worth a mention.")
		}
		b.WriteString("\n")
	}
	if len(entries) > 0 {
		b.WriteString("[New since you last knew]:\n" + keepLatest(entries, sideProgressChars) + "\n")
	}
	b.WriteString("</main_conversation_now>")
	return strings.ToValidUTF8(b.String(), "")
}

func (t *sideTurn) status(parent *sessionv1.Session, active *sessionv1.Run) string {
	turn := parent.GetProgress().GetTurnCount()
	var s string
	switch parent.Status {
	case sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT:
		s = fmt.Sprintf("in turn %d, stopped until the owner answers", turn)
		reqs, _ := t.e.st.RuntimeRequests(parent.SessionId)
		for _, r := range reqs {
			if r.RequestId != parent.PendingRequestId {
				continue
			}
			if a := r.GetApproval(); a != nil {
				s = fmt.Sprintf("in turn %d, waiting for the owner to approve: %s", turn, truncateMiddle(cmp.Or(a.Command, a.TargetPath, a.ToolName), 500))
			}
		}
	case sessionv1.SessionStatus_SESSION_STATUS_RUNNING, sessionv1.SessionStatus_SESSION_STATUS_PREPARING:
		s = fmt.Sprintf("working on turn %d", turn)
		if active.GetStartedAt() != nil {
			s += " for " + time.Since(active.StartedAt.AsTime()).Round(time.Second).String()
		}
	case sessionv1.SessionStatus_SESSION_STATUS_CRASHED:
		s = fmt.Sprintf("turn %d ended on an error: %s", turn, truncateMiddle(parent.Error, 500))
	default:
		s = fmt.Sprintf("idle, %d turns done", turn)
	}
	if parent.Branch != "" {
		s += ", on branch " + parent.Branch
	}
	return s
}

// told notes, once the question has gone to the agent, how far it knows of its session.
func (t *sideTurn) told() {
	_, err := t.e.st.Mutate(func(tx *store.Tx) error {
		s, err := tx.GetSession(t.sideID)
		if err != nil {
			return err
		}
		s.SideToldAt = timestamppb.New(t.toldAt)
		return tx.PutSessionPreserveUpdatedAt(s)
	})
	if err != nil {
		t.e.log.Warn("side chat progress mark not kept", "session", t.sideID, "err", err)
	}
}
