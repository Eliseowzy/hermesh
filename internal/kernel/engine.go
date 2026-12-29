package kernel

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/oklog/ulid/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	optionsv1 "github.com/hermeshai/hermesh/gen/go/hermesh/options/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/catalog"
	"github.com/hermeshai/hermesh/internal/kernel/policy"
	"github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/kernel/vcs"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/metrics"
)

// ScratchProjectID is the workspace the kernel makes on every machine for
// sessions that name no project. It is not one of the machine's projects, so a
// grant's "*" does not cover it: a grant must list it by name.
const ScratchProjectID = "scratch"

const (
	DefaultQuestionTimeout = 30 * time.Minute
	maxInlineToolOutput    = 16384
	maxDiffPageBytes       = 256 << 10

	// Starts the message that answers a question asked before this machine restarted.
	answersMessagePrefix    = "Answers to previous questions:\n"
	declinedQuestionMessage = "The user declined to answer. Do not wait for an answer; continue with your best judgment and state the assumption you made."
	noAnswerQuestionFormat  = "No one answered within %s. Do not wait for an answer; continue with your best judgment and state the assumption you made."
	noAnswerersPrompt       = "No one can answer questions in this session. Continue with your best judgment and state the assumption you made."
)

// Principal represents the verified cryptographic identity calling the kernel.
type Principal struct {
	Actor             *sessionv1.Actor
	GrantCeiling      identityv1.RuntimeMode
	AllowedProjects   []string
	AllowedAgents     []string
	TaskVisibility    identityv1.TaskVisibility
	CanApproveRequest bool
	CanManageProvider bool
	// A person the owner shared sessions with (VisitorPrincipal): the
	// sessions it may see, and nothing else of the machine, and the role its
	// share gives it in each.
	AllowedSessions []string
	SessionRoles    map[string]identityv1.ShareRole
	LiveRoles       func() map[string]identityv1.ShareRole
	ShareChanged    func() <-chan struct{}
	// ReadOnly callers reach no RPC marked ACCESS_WRITE (ReadOnlyDenied).
	ReadOnly bool
}

func (p *Principal) sessionRoles() map[string]identityv1.ShareRole {
	if p == nil {
		return nil
	}
	if p.LiveRoles != nil {
		return p.LiveRoles()
	}
	return p.SessionRoles
}

func (p *Principal) allowedSessionIDs() []string {
	if p == nil {
		return nil
	}
	if p.LiveRoles != nil {
		roles := p.LiveRoles()
		out := make([]string, 0, len(roles))
		for id, r := range roles {
			if r != identityv1.ShareRole_SHARE_ROLE_UNSPECIFIED {
				out = append(out, id)
			}
		}
		slices.Sort(out)
		return out
	}
	return p.AllowedSessions
}

func denyPersonPrincipal(p *Principal) error {
	if p != nil && p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_PERSON {
		return connect.NewError(connect.CodePermissionDenied, errors.New("not available to a person a session is shared with"))
	}
	return nil
}

func receiptKey(p *Principal, commandID string) string {
	if commandID == "" {
		return ""
	}
	if p == nil || p.Actor == nil {
		return commandID
	}
	actorID := p.Actor.GetId()
	if p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_OWNER {
		actorID = "owner"
	}
	return fmt.Sprintf("%d:%s:%s", p.Actor.GetKind(), actorID, commandID)
}

func receiptMethod(method, sessionID string) string {
	if sessionID == "" {
		return method
	}
	return method + "@" + sessionID
}

// VisitorPrincipal is another person a session is shared with
// (docs/collaboration.md): it sees the sessions in roles, and in those where
// its role lets it, works in the conversation
// (docs/collaboration-collaborator.md); it changes nothing else. ownerID is
// that person's owner id, label the name their share carries.
func VisitorPrincipal(ownerID, label string, roles map[string]identityv1.ShareRole) *Principal {
	return &Principal{
		Actor:           &sessionv1.Actor{Kind: sessionv1.ActorKind_ACTOR_KIND_PERSON, Id: ownerID, Label: label},
		AllowedSessions: slices.Sorted(maps.Keys(roles)),
		SessionRoles:    roles,
		ReadOnly:        true,
	}
}

// Collaborates reports whether a share's role lets its person work in the
// session's conversation.
func Collaborates(r identityv1.ShareRole) bool {
	return r == identityv1.ShareRole_SHARE_ROLE_COLLABORATOR || r == identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT
}

// collaboratorMaySend refuses a person's message the kernel must not run,
// whatever the machine's door let through (docs/collaboration-collaborator.md
// §5.9): from one who only observes the session, and one that sets the
// permission mode, which is the owner's. review is a message that must wait
// for the owner to send it (a MessageProposal). Anyone else's passes.
func collaboratorMaySend(p *Principal, s *sessionv1.Session, req *sessionv1.DispatchMessageRequest) (review bool, err error) {
	if p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_PERSON {
		return false, nil
	}
	ok, direct := p.collaboratorIn(s)
	switch {
	case !ok:
		return false, connect.NewError(connect.CodePermissionDenied, errors.New("this session is shared with you to observe"))
	case req.RuntimeMode != identityv1.RuntimeMode_RUNTIME_MODE_UNSPECIFIED:
		return false, connect.NewError(connect.CodePermissionDenied, errors.New("the session's permission mode is its owner's to choose"))
	}
	return !direct, nil
}

// mayWorkIn reports whether p may act in session s's conversation beyond
// reading it: anyone but a person who only observes it.
func (p *Principal) mayWorkIn(s *sessionv1.Session) bool {
	if p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_PERSON {
		return true
	}
	ok, _ := p.collaboratorIn(s)
	return ok
}

// collaboratorMayManageQueue keeps a person to editing and removing their
// own queued messages: moving one up or steering with it now changes when
// other people's run, which is the owner's to decide
// (docs/collaboration-collaborator.md §5.6a).
func (e *Engine) collaboratorMayManageQueue(p *Principal, s *sessionv1.Session, req *sessionv1.ManageQueueRequest) error {
	if p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_PERSON {
		return nil
	}
	if !p.mayWorkIn(s) {
		return connect.NewError(connect.CodePermissionDenied, errors.New("this session is shared with you to observe"))
	}
	if req.Operation != sessionv1.QueueOperation_QUEUE_OPERATION_EDIT && req.Operation != sessionv1.QueueOperation_QUEUE_OPERATION_CANCEL {
		return connect.NewError(connect.CodePermissionDenied, errors.New("only the session's owner changes the order of the queue"))
	}
	run, err := e.st.Run(req.RunId)
	if err != nil || run.GetSessionId() != s.GetSessionId() || run.GetAuthor().GetKind() != sessionv1.ActorKind_ACTOR_KIND_PERSON || run.GetAuthor().GetId() != p.Actor.GetId() {
		return connect.NewError(connect.CodePermissionDenied, errors.New("you can change only your own queued messages"))
	}
	return nil
}

// collaboratorIn is how p may work in session s: not at all (a person who
// only observes it, or not a person), or as a collaborator, whose messages
// run at once (direct) or wait for the owner. The owner, Her and clients are
// not collaborators: their own rules apply.
func (p *Principal) collaboratorIn(s *sessionv1.Session) (ok, direct bool) {
	if p == nil || p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_PERSON || !p.canViewSession(s) {
		return false, false
	}
	r := p.sessionRoles()[s.GetSessionId()]
	return Collaborates(r), r == identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT
}

// ReadOnlyDenied is the error for a read-only caller of an RPC whose access
// is not ACCESS_READ (unmarked ones included), else nil. The doors already
// keep such a caller to the RPCs marked for it; this is the second check,
// by a different mark, so that one RPC marked wrongly is not a way to write.
func ReadOnlyDenied(p *Principal, access optionsv1.Access) error {
	if p != nil && p.ReadOnly && access != optionsv1.Access_ACCESS_READ {
		return connect.NewError(connect.CodePermissionDenied, errors.New("read only"))
	}
	return nil
}

func OwnerPrincipal(deviceID, label string) *Principal {
	if label == "" {
		label = "Owner"
	}
	return &Principal{
		Actor: &sessionv1.Actor{
			Kind:  sessionv1.ActorKind_ACTOR_KIND_OWNER,
			Id:    deviceID,
			Label: label,
		},
		CanApproveRequest: true,
		CanManageProvider: true,
	}
}

func GrantPrincipal(g *identityv1.Grant) *Principal {
	kind := sessionv1.ActorKind_ACTOR_KIND_EXTERNAL_AGENT
	label := g.GetClientLabel()
	if g.GetHerMachineId() != "" {
		kind = sessionv1.ActorKind_ACTOR_KIND_HER
		if label == "" {
			label = "Her"
		}
	}
	return &Principal{
		Actor: &sessionv1.Actor{
			Kind:    kind,
			Id:      g.GetClientId(),
			Label:   label,
			GrantId: g.GetGrantId(),
		},
		GrantCeiling:      g.GetMaxRuntimeMode(),
		AllowedProjects:   g.GetProjectIds(),
		AllowedAgents:     g.GetAgents(),
		TaskVisibility:    g.GetTaskVisibility(),
		CanApproveRequest: false,
		CanManageProvider: false,
	}
}

func (p *Principal) allowsProject(projectID string) bool {
	if p == nil {
		return false
	}
	if p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_OWNER || p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_HER {
		return true
	}
	if projectID == ScratchProjectID {
		return slices.Contains(p.AllowedProjects, ScratchProjectID)
	}
	return identity.Allows(p.AllowedProjects, projectID)
}

func (p *Principal) allowsAgent(instanceID, driverKind, acpFlavor string) bool {
	if p == nil {
		return false
	}
	if (instanceID == "her" || driverKind == "her") && p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER {
		return false
	}
	// A collaborator picks a model as the owner does
	// (docs/collaboration-collaborator.md D2); a person reaches no other use of it.
	if p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_OWNER || p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_HER ||
		p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_PERSON {
		return true
	}
	return identity.Allows(p.AllowedAgents, instanceID) ||
		identity.Allows(p.AllowedAgents, driverKind) ||
		(acpFlavor != "" && identity.Allows(p.AllowedAgents, acpFlavor))
}

// isHerConversation: the session is a conversation of the owner's with Her (docs/her-conversations.md).
func isHerConversation(s *sessionv1.Session) bool {
	return s.GetAgent() == "her" || s.GetModelSelection().GetInstanceId() == "her"
}

func (p *Principal) canViewSession(s *sessionv1.Session) bool {
	if p == nil || s == nil {
		return false
	}
	// The owner's conversations with Her are theirs alone: no agent sees them, Her's tools included.
	// So are their side chats (docs/side-chat.md §5).
	if isHerConversation(s) || store.SideOf(s) != "" {
		return p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_OWNER
	}
	if p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_OWNER || p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_HER {
		return true
	}
	// A person sees the sessions shared with them, whatever their project.
	if p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_PERSON {
		if p.LiveRoles != nil {
			return p.LiveRoles()[s.GetSessionId()] != identityv1.ShareRole_SHARE_ROLE_UNSPECIFIED
		}
		return slices.Contains(p.AllowedSessions, s.GetSessionId())
	}
	if !p.allowsProject(s.ProjectId) {
		return false
	}
	if p.TaskVisibility == identityv1.TaskVisibility_TASK_VISIBILITY_ALL {
		return true
	}
	return s.GetActor().GetId() == p.Actor.GetId() || s.GetCreatedBy() == p.Actor.GetId()
}

// canStopSession: the owner, Her and the client that started a session may
// interrupt or archive it; another client that sees it may only write to it.
func (p *Principal) canStopSession(s *sessionv1.Session) bool {
	if !p.canViewSession(s) {
		return false
	}
	switch p.Actor.GetKind() {
	case sessionv1.ActorKind_ACTOR_KIND_OWNER, sessionv1.ActorKind_ACTOR_KIND_HER:
		return true
	}
	return s.GetActor().GetId() == p.Actor.GetId() || s.GetCreatedBy() == p.Actor.GetId()
}

func defaultRuntimeModeFor(p *Principal, requested identityv1.RuntimeMode) identityv1.RuntimeMode {
	if policy.Rank(requested) > 0 {
		return requested
	}
	if p != nil && (p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_HER || p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_EXTERNAL_AGENT) {
		if policy.Rank(p.GrantCeiling) > 0 {
			return p.GrantCeiling
		}
		return identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS
	}
	return policy.DefaultSessionRuntimeMode
}

type NoticeHook func(sess *sessionv1.Session, ev *sessionv1.SessionEvent)

type Config struct {
	DataDir         string
	WorktreesDir    string
	MachineID       string
	Logger          *slog.Logger
	Drivers         map[string]runtime.Driver
	IncludeScripted bool
	IdleTTL         time.Duration
	QuestionTimeout time.Duration
	MachineMaxMode  identityv1.RuntimeMode
	// DiskFree returns available disk space in bytes for path (or its nearest existing parent).
	DiskFree         func(path string) (uint64, bool)
	IsPaused         func() bool
	DefaultAgent     func(projectID string) string
	AgentReady       func(instanceID string) bool
	MCPServers       func(sessionID string) []runtime.MCPServer
	SystemPrompt     func(sessionID string) string
	ReadDirs         func(projectID string) []string
	ExtraEnv         func(sessionID string) map[string]string
	WorkloadEnv      func() []string
	ResolveSelection func(instanceID string, sel *sessionv1.ModelSelection) (*sessionv1.ModelSelection, error)
	ReleaseOnArchive func(ctx context.Context, sess *sessionv1.Session) ArchiveRelease
	// CheckArchive is what archiving sess would take with its worktree.
	CheckArchive func(ctx context.Context, sess *sessionv1.Session) (*sessionv1.ArchiveCheck, error)
	OnNotice     NoticeHook
	// PersonCollaborates reports whether a person may still work in a
	// session (their share's role, on the machine): the owner cannot send a
	// message waiting from one who no longer may. Nil: everyone may.
	PersonCollaborates func(sessionID, personID string) bool
	OnWork             func(sess *sessionv1.Session, run *sessionv1.Run, ev *sessionv1.SessionEvent)
	OnSessionChanged   func(sess *sessionv1.Session)
	OnSessionDeleted   func(sessionID string)
	// OnLimits is told what a session's coding agent said of its account's
	// rate limits (runtime.StartSpec.Limits).
	OnLimits         func(sess *sessionv1.Session, l runtime.Limits)
	OnDeliverMessage func(ctx context.Context, p *Principal, req *sessionv1.DeliverMessageRequest) (*sessionv1.DeliverMessageResponse, error)
	// AgentModels: each coding agent's own list of models, as the machine
	// last read it (or reads it again now when refresh is true); nil offers
	// the manifest's.
	AgentModels catalog.AgentModels
	// AgentAuth reports whether an installed coding agent is signed in on this
	// machine so ListProviders reflects ACP authentication state accurately.
	AgentAuth catalog.AgentAuth
	// PrimaryTitleGenerator, when set and enabled (e.g. Her's smallest model),
	// runs stateless title generation before falling back to the session's CLI.
	PrimaryTitleGenerator runtime.TitleGenerator
	// CachedAgentModels returns an agent's already-cached model list in memory
	// without triggering any subprocess or network discovery.
	CachedAgentModels func(agent string) []runtime.Model
	// AutoImportEvery is how often the agents' new conversations are imported, for the
	// instances that import by themselves; zero uses 2 minutes (docs/session-import.md §2.5).
	AutoImportEvery time.Duration
	// GitRemoteSyncCooldown throttles on-demand background remote ref probes per
	// repository; zero uses the production default (60s).
	GitRemoteSyncCooldown time.Duration
	// WakeupHandoffGrace bounds how long an awaiting_background run waits for an
	// out-of-turn wakeup after its last awaited background task settles; zero uses
	// the production default (3s).
	WakeupHandoffGrace time.Duration
	// StreamIdleSettle bounds how long a streaming AssistantMessage or Reasoning
	// item keeps Streaming=true without a new delta; zero uses 8s.
	StreamIdleSettle time.Duration
	// QuietThreshold is how long an active RUNNING turn may emit zero events
	// before liveness introspection updates SessionProgress.QuietSince; zero uses 15s.
	QuietThreshold time.Duration
	// StallTimeout is how long an active RUNNING turn with zero events, zero
	// awaited background tasks, zero foreground tools, and no meaningful CPU or
	// retry progress may sit before failing with FAILURE_KIND_STALLED; zero
	// uses 10m (<0 disables).
	StallTimeout time.Duration
	// ToolTimeout bounds how long an active foreground tool call may sit with
	// zero output or CPU progress before failing with FAILURE_KIND_STALLED;
	// zero uses 2h (<0 disables).
	ToolTimeout time.Duration
	// TurnTimeout bounds the total wall-clock duration of a single turn attempt
	// even while making progress; <=0 disables.
	TurnTimeout time.Duration
	// RetryDelay enables automatic in-turn backoff retries (1x, 4x, 10x) when a
	// turn fails due to transient rate-limit or network errors; <=0 disables.
	RetryDelay time.Duration
	// WatchdogInterval sets the active-turn liveness check cadence; zero uses
	// min(StreamIdleSettle/2, 2s).
	WatchdogInterval time.Duration
}

var turnRetryFactors = []time.Duration{1, 4, 10}

const (
	rateLimitRetryNote   = "[Hermesh] Your last reply was stopped by a rate limit or capacity error from the model provider. This is an automatic retry: continue from where you stopped."
	serviceBusyRetryNote = "[Hermesh] Your last reply was stopped because the model provider's servers were temporarily busy or unavailable. This is an automatic retry: continue from where you stopped."
	networkRetryNote     = "[Hermesh] Your last reply was interrupted by a transient network error. This is an automatic retry: continue from where you stopped."
)

func (e *Engine) streamIdleSettle() time.Duration {
	if e.cfg.StreamIdleSettle > 0 {
		return e.cfg.StreamIdleSettle
	}
	return 8 * time.Second
}

func (e *Engine) quietThreshold() time.Duration {
	if e.cfg.QuietThreshold > 0 {
		return e.cfg.QuietThreshold
	}
	return 15 * time.Second
}

func freshDiagnosticStderr(cur, settled string) string {
	if cur == "" || settled == "" {
		return cur
	}
	if cur == settled {
		return ""
	}
	if idx := strings.Index(cur, settled); idx >= 0 {
		return cur[idx+len(settled):]
	}
	// Proc.Diagnose keeps a 10-line sliding window ("a | b | c"), so older lines
	// in settled may roll off the front of cur while the settled tail remains.
	lastSeg := settled
	if i := strings.LastIndex(settled, " | "); i >= 0 {
		lastSeg = settled[i+3:]
	}
	if lastSeg != "" {
		if idx := strings.Index(cur, lastSeg); idx >= 0 {
			return cur[idx+len(lastSeg):]
		}
	}
	return cur
}

func (e *Engine) stallTimeout() time.Duration {
	if e.cfg.StallTimeout < 0 {
		return 0
	}
	if e.cfg.StallTimeout > 0 {
		return e.cfg.StallTimeout
	}
	return 10 * time.Minute
}

func (e *Engine) toolTimeout() time.Duration {
	if e.cfg.ToolTimeout < 0 {
		return 0
	}
	if e.cfg.ToolTimeout > 0 {
		return e.cfg.ToolTimeout
	}
	return 2 * time.Hour
}

func (e *Engine) turnTimeout() time.Duration {
	if e.cfg.TurnTimeout > 0 {
		return e.cfg.TurnTimeout
	}
	return 0
}

func (e *Engine) retryDelay() time.Duration {
	if e.cfg.RetryDelay > 0 {
		return e.cfg.RetryDelay
	}
	return 0
}

func (e *Engine) watchdogInterval() time.Duration {
	if e.cfg.WatchdogInterval > 0 {
		return e.cfg.WatchdogInterval
	}
	d := min(e.streamIdleSettle()/2, 2*time.Second)
	for _, lim := range []time.Duration{e.stallTimeout(), e.toolTimeout(), e.turnTimeout()} {
		if lim > 0 && lim/4 < d {
			d = lim / 4
		}
	}
	if d < 10*time.Millisecond {
		d = 10 * time.Millisecond
	}
	return d
}

type shellSub struct {
	includeArchived bool
	ch              chan *sessionv1.WatchSessionsResponse
}

type sessionSub struct {
	actorID string
	kind    sessionv1.ActorKind
	ch      chan *sessionv1.SessionEvent
	// lag is signalled when a stored event or a text delta did not fit in
	// ch: the subscriber then reads what it missed from the store, and the
	// texts being typed out whole. dropped is the newest such stored
	// event's seq (written under Engine.mu).
	lag     chan struct{}
	dropped atomic.Uint64
}

// liveItem is an item whose text is being typed out. Its deltas are not
// stored, so who subscribes in the middle is sent the text so far.
type liveItem struct {
	item *sessionv1.TurnItem // as last published whole
	text strings.Builder
}

type Engine struct {
	officeMu   sync.Mutex
	cfg        Config
	machineID  atomic.Value // string: Config.MachineID, updated on live Retire / DemoteToLocal
	maxMode    atomic.Int32 // the machine's ceiling (Config.MachineMaxMode, then SetMachineMaxMode)
	log        *slog.Logger
	st         *store.Store
	vcs        *vcs.Manager
	cat        *catalog.Service
	sup        *runtime.Supervisor
	scratchDir string
	bgCtx      context.Context
	bgCancel   context.CancelFunc
	embeds     fileEmbeds

	mu                   sync.Mutex
	wg                   sync.WaitGroup
	sessionLocks         map[string]*sync.Mutex
	cmdLocks             map[string]*refLock                                            // command_id -> in-flight idempotent command
	waiters              map[string]chan runtime.ToolGateResult                         // request_id -> waiter
	deliverers           map[string]func(context.Context, runtime.ToolGateResult) error // request_id -> synchronous provider delivery
	runCancels           map[string]context.CancelFunc                                  // run_id -> cancel
	runDoneChs           map[string]<-chan struct{}                                     // run_id -> runCtx.Done()
	runTimelines         sync.Map                                                       // run_id -> *runtime.Timeline, from StartSession to the run
	runInterruptedBy     map[string]string                                              // run_id -> "interrupted by <actor>"
	runInterrupter       map[string]*sessionv1.Actor                                    // run_id -> who asked, when someone did
	runOrigins           map[string]string                                              // continuation run_id -> origin run_id
	uploadsMu            sync.Mutex
	nextUploadID         uint64
	personUploads        map[string][]personUploadRec // person id -> their recent uploads
	proposalNoticeMu     sync.Mutex
	proposalNoticeAt     map[[2]string]time.Time       // [session_id, person_id] -> last OnNotice time
	retryWakes           map[string]chan struct{}      // session_id -> early retry wakeup
	pumps                map[string]*leasePump         // provider_session_id -> pump
	titleSem             chan struct{}                 // bounds concurrent title generations
	titleCancels         map[string]context.CancelFunc // session_id -> cancel
	titleDoneChs         map[string]chan struct{}      // session_id -> closed on completion
	archiveTimers        map[string]*time.Timer        // session_id -> deferred archive cleanup
	sessionSubs          map[string]map[*sessionSub]struct{}
	live                 map[string]map[string]*liveItem // session -> item
	shellSubs            map[*shellSub]struct{}
	gh                   *vcs.GitHubChecker
	gitSyncMu            sync.Mutex
	gitSyncLastAt        map[string]time.Time
	gitSyncInFlight      map[string]chan struct{}
	prSyncInFlight       map[string]chan struct{}
	gitRefreshFlight     *gitRefreshCall
	inPlaceMu            sync.Mutex
	inPlaceNotify        chan struct{}
	inPlaceSwitchTickets map[string]uint64
	inPlaceNextTicket    uint64
	imports              importState
	activeMigMu          sync.Mutex
	activeMigs           map[string]int
}

type gitRefreshCall struct {
	done chan struct{}
	err  error
}

func Open(cfg Config) (*Engine, error) {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.QuestionTimeout <= 0 {
		cfg.QuestionTimeout = DefaultQuestionTimeout
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "sessions.db"))
	if err != nil {
		return nil, err
	}
	scratchDir := filepath.Join(cfg.DataDir, "scratch_workspace")
	_ = os.MkdirAll(scratchDir, 0o755)

	cat := catalog.NewService(cfg.Drivers, cfg.AgentModels)
	cat.SetAgentAuth(cfg.AgentAuth)
	bgCtx, bgCancel := context.WithCancel(context.Background())
	wtRoot := filepath.Join(cfg.DataDir, "worktrees")
	explicitWT := false
	if strings.TrimSpace(cfg.WorktreesDir) != "" {
		wtRoot = filepath.Clean(cfg.WorktreesDir)
		explicitWT = true
	}
	gh := vcs.NewGitHubChecker()
	gh.SetLogger(cfg.Logger)
	e := &Engine{
		cfg:                  cfg,
		log:                  cfg.Logger,
		st:                   st,
		vcs:                  vcs.NewManagerWithExplicit(wtRoot, explicitWT),
		cat:                  cat,
		sup:                  runtime.NewSupervisor(cfg.IdleTTL),
		scratchDir:           scratchDir,
		bgCtx:                bgCtx,
		bgCancel:             bgCancel,
		sessionLocks:         map[string]*sync.Mutex{},
		cmdLocks:             map[string]*refLock{},
		waiters:              map[string]chan runtime.ToolGateResult{},
		deliverers:           map[string]func(context.Context, runtime.ToolGateResult) error{},
		runCancels:           map[string]context.CancelFunc{},
		runDoneChs:           map[string]<-chan struct{}{},
		runInterruptedBy:     map[string]string{},
		runInterrupter:       map[string]*sessionv1.Actor{},
		runOrigins:           map[string]string{},
		retryWakes:           map[string]chan struct{}{},
		pumps:                map[string]*leasePump{},
		titleSem:             make(chan struct{}, maxConcurrentTitleGens),
		titleCancels:         map[string]context.CancelFunc{},
		titleDoneChs:         map[string]chan struct{}{},
		archiveTimers:        map[string]*time.Timer{},
		sessionSubs:          map[string]map[*sessionSub]struct{}{},
		live:                 map[string]map[string]*liveItem{},
		shellSubs:            map[*shellSub]struct{}{},
		gh:                   gh,
		gitSyncLastAt:        map[string]time.Time{},
		gitSyncInFlight:      map[string]chan struct{}{},
		prSyncInFlight:       map[string]chan struct{}{},
		inPlaceNotify:        make(chan struct{}),
		inPlaceSwitchTickets: map[string]uint64{},
		activeMigs:           map[string]int{},
	}
	e.sup.SetOnReap(e.onLeaseReaped)
	if cfg.WorkloadEnv != nil {
		e.vcs.SetRemoteEnv(cfg.WorkloadEnv)
		e.gh.SetEnv(cfg.WorkloadEnv)
	}
	e.machineID.Store(cfg.MachineID)
	e.maxMode.Store(int32(cfg.MachineMaxMode))
	if err := e.seedDefaults(); err != nil {
		bgCancel()
		_ = st.Close()
		return nil, err
	}
	if cfg.MachineID != "" {
		_ = e.rebindSessionsMachineID(cfg.MachineID)
	}
	if err := e.recoverOrphans(); err != nil {
		e.log.Warn("orphan recovery warning", "err", err)
	}
	e.seedPersonUploads()
	e.wg.Add(1)
	go e.autoImportLoop()
	e.wg.Add(1)
	go e.migrationSweepLoop()
	return e, nil
}

func (e *Engine) Close() error {
	e.bgCancel()
	e.stopArchiveTimers()
	_ = e.sup.Close()
	e.wg.Wait()
	return e.st.Close()
}

func (e *Engine) spawnRun(sessionID, runID string, freshContext bool) {
	runCtx, cancelRun := context.WithCancel(e.bgCtx)
	e.mu.Lock()
	e.runCancels[runID] = cancelRun
	e.runDoneChs[runID] = runCtx.Done()
	e.mu.Unlock()

	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer func() {
			cancelRun()
			e.mu.Lock()
			delete(e.runCancels, runID)
			delete(e.runDoneChs, runID)
			e.mu.Unlock()
		}()
		e.driveRun(runCtx, sessionID, runID, freshContext)
	}()
}

func (e *Engine) onLeaseReaped(lease *runtime.LeaseEntry) {
	if lease != nil {
		e.stopLeasePump(lease.ProviderSessionID, lease)
	}
	if lease == nil || e.bgCtx.Err() != nil {
		return
	}
	e.settleSessionBackgroundTasks(lease.SessionID, lease.ProviderSessionID, "session closed after inactivity")
}

func (e *Engine) settleSessionBackgroundTasks(sessionID, matchPSID, summary string) {
	e.settleBackgroundTasksFiltered(sessionID, matchPSID, summary, false)
}

func (e *Engine) stopAwaitedBackgroundTasks(sessionID, matchPSID, summary string) {
	e.settleBackgroundTasksFiltered(sessionID, matchPSID, summary, true)
}

func (e *Engine) settleBackgroundTasksFiltered(sessionID, matchPSID, summary string, awaitedOnly bool) {
	if sessionID == "" || e.bgCtx.Err() != nil {
		return
	}
	var targetPSID string
	var awaitedCnt, daemonCnt uint32
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sess, err := tx.GetSession(sessionID)
		if err != nil {
			return nil
		}
		if matchPSID != "" && sess.ActiveProviderSessionId != "" && sess.ActiveProviderSessionId != matchPSID {
			return nil
		}
		targetPSID = sess.ActiveProviderSessionId
		clampOrphanAwaited := sess.ActiveRunId == "" ||
			summary == "session closed after inactivity" ||
			summary == "provider session replaced"
		var stopped []*sessionv1.BackgroundTask
		var items []*sessionv1.TurnItem
		if awaitedOnly {
			tasks, tErr := tx.BackgroundTasks(sessionID)
			if tErr != nil {
				return tErr
			}
			for _, bt := range tasks {
				if bt.Status == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING && bt.Awaited && bt.Kind != sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON {
					st, it, sErr := tx.StopRunningBackgroundTasksClamped(sessionID, bt.TaskId, summary, clampOrphanAwaited, false)
					if sErr != nil {
						return sErr
					}
					stopped = append(stopped, st...)
					items = append(items, it...)
				}
			}
		} else {
			var sErr error
			stopped, items, sErr = tx.StopRunningBackgroundTasksClamped(sessionID, "", summary, clampOrphanAwaited, false)
			if sErr != nil {
				return sErr
			}
		}
		if len(stopped) == 0 {
			return nil
		}
		awaitedCnt, daemonCnt, _ = tx.RefreshSessionBackgroundCounts(sess)
		if err := putSessionSynced(tx, sess); err != nil {
			return err
		}
		for _, it := range items {
			_ = tx.AppendEvent(&sessionv1.SessionEvent{SessionId: sess.SessionId, Type: "item.updated", Session: sess, Item: it})
		}
		for _, bt := range stopped {
			_ = tx.AppendEvent(&sessionv1.SessionEvent{SessionId: sess.SessionId, Type: "background_task.updated", Session: sess, BackgroundTask: bt})
		}
		return nil
	})
	if err == nil && len(events) > 0 {
		if lease := e.sup.Get(targetPSID); lease != nil {
			lease.SetBackgroundCounts(int(awaitedCnt), int(daemonCnt))
		}
		e.publish(events, nil)
	}
}

// machineMax is the machine's own permission-mode ceiling (UNSPECIFIED: none).
func (e *Engine) machineMax() identityv1.RuntimeMode { return identityv1.RuntimeMode(e.maxMode.Load()) }

// SetMachineMaxMode changes the machine's ceiling: launches and dispatches from
// now on are clamped to it (a run in flight keeps the mode it started with).
func (e *Engine) SetMachineMaxMode(m identityv1.RuntimeMode) { e.maxMode.Store(int32(m)) }

func (e *Engine) Store() *store.Store             { return e.st }
func (e *Engine) Supervisor() *runtime.Supervisor { return e.sup }
func (e *Engine) VCS() *vcs.Manager               { return e.vcs }
func (e *Engine) Catalog() *catalog.Service       { return e.cat }

func (e *Engine) BusyCount() int {
	sessions, err := e.st.QuerySessions(store.SessionFilter{IncludeSide: true})
	if err != nil {
		return 0
	}
	n := 0
	for _, s := range sessions {
		switch s.Status {
		case sessionv1.SessionStatus_SESSION_STATUS_PREPARING,
			sessionv1.SessionStatus_SESSION_STATUS_QUEUED,
			sessionv1.SessionStatus_SESSION_STATUS_RUNNING,
			sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT:
			n++
		}
	}
	return n
}

func (e *Engine) SessionSummary() store.SessionSummary {
	sum, err := e.st.SessionSummary()
	if err != nil {
		return store.SessionSummary{Counts: map[string]uint32{}, ActiveByProject: map[string]uint32{}}
	}
	return sum
}

func (e *Engine) RunningCount() uint32 {
	return uint32(e.SessionSummary().Running)
}

func (e *Engine) ActiveByProject() map[string]uint32 {
	return e.SessionSummary().ActiveByProject
}

func (e *Engine) sessionWorktreeDir(sess *sessionv1.Session, repoPath string) (string, bool) {
	if sess == nil || sess.ProjectId == ScratchProjectID {
		return "", false
	}
	mode := cmp.Or(sess.Workspace, sess.GetWorkspaceStrategy().GetMode())
	if mode == identityv1.Workspace_WORKSPACE_IN_PLACE {
		return "", false
	}
	if wt := sess.GetWorkspaceStrategy().GetWorktreePath(); wt != "" {
		if st, err := os.Lstat(wt); err == nil {
			if st.IsDir() {
				return wt, true
			}
			return wt, true
		}
		if ex := e.vcs.ExistingWorktreePath(repoPath, sess.SessionId); ex != "" {
			return ex, true
		}
		return wt, true
	}
	if ex := e.vcs.ExistingWorktreePath(repoPath, sess.SessionId); ex != "" {
		return ex, true
	}
	if mode == identityv1.Workspace_WORKSPACE_WORKTREE {
		return e.vcs.WorktreePathForRepo(repoPath, sess.SessionId), true
	}
	return "", false
}

// ListAllSessions returns every stored session on this machine without actor filtering.
// ownsWorktree: the worktree at path was made for sess, and is named after it; a fork works in
// its source's (docs/session-fork.md).
func ownsWorktree(sess *sessionv1.Session, path string) bool {
	return path != "" && filepath.Base(filepath.Clean(path)) == sess.GetSessionId()
}

// WorktreeUsers lists the sessions other than sessionID, not archived, that work in the
// worktree at path: forks of the session it was made for. It is not taken away from them.
func (e *Engine) WorktreeUsers(path, sessionID string) []string {
	rows, err := e.st.ListSessions("", false, 0)
	if err != nil || path == "" {
		return nil
	}
	var ids []string
	for _, s := range rows {
		if wt := s.GetWorkspaceStrategy().GetWorktreePath(); s.SessionId != sessionID && wt != "" && filepath.Clean(wt) == filepath.Clean(path) {
			ids = append(ids, s.SessionId)
		}
	}
	return ids
}

func (e *Engine) ListAllSessions(includeArchived bool) ([]*sessionv1.Session, error) {
	return e.st.ListSessions("", includeArchived, 0)
}

// ResolveDriver returns the configured provider instance and runtime driver for instanceID.
func (e *Engine) ResolveDriver(instanceID string) (*sessionv1.ProviderInstanceConfig, runtime.Driver, error) {
	return e.resolveInstanceConfig(OwnerPrincipal("owner", "Owner"), ScratchProjectID, instanceID)
}

func (e *Engine) seedDefaults() error {
	existing, err := e.st.ProviderInstances()
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, c := range existing {
		have[c.InstanceId] = true
	}
	_, err = e.st.Mutate(func(tx *store.Tx) error {
		// Always register a default "scratch" workspace so ad-hoc sessions work immediately.
		if _, wErr := e.st.Workspace(ScratchProjectID); errors.Is(wErr, store.ErrNotFound) {
			if err := tx.PutWorkspace(store.WorkspaceRow{
				ProjectID:     ScratchProjectID,
				Path:          e.scratchDir,
				WorkspaceMode: int32(identityv1.Workspace_WORKSPACE_IN_PLACE),
				Description:   "Scratch workspace",
			}); err != nil {
				return err
			}
		}
		for _, def := range catalog.DefaultInstances(e.cfg.IncludeScripted) {
			if !have[def.InstanceId] && e.cat.Driver(def.Driver) != nil {
				if err := tx.PutProviderInstance(def); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return err
}

// SyncWorkspace keeps workspaces synchronized with Machine's configured projects.
func (e *Engine) SyncWorkspace(projectID, path, defaultBaseRef string, mode identityv1.Workspace, description string, agents []string) error {
	_, err := e.st.Mutate(func(tx *store.Tx) error {
		return tx.PutWorkspace(store.WorkspaceRow{
			ProjectID:      projectID,
			Path:           path,
			DefaultBaseRef: defaultBaseRef,
			WorkspaceMode:  int32(mode),
			Description:    description,
			Agents:         agents,
		})
	})
	return err
}

// SyncGroup keeps a project group's workspace row synchronized with the machine's: its root
// folder (empty without one), a worktree of each member per session, and the members new
// sessions leave out unless asked for (docs/project-groups.md).
func (e *Engine) SyncGroup(projectID, root, description string, members, off []string) error {
	_, err := e.st.Mutate(func(tx *store.Tx) error {
		return tx.PutWorkspace(store.WorkspaceRow{
			ProjectID:     projectID,
			Path:          root,
			WorkspaceMode: int32(identityv1.Workspace_WORKSPACE_WORKTREE),
			Description:   description,
			Members:       members,
			MembersOff:    off,
		})
	})
	return err
}

func (e *Engine) RemoveWorkspace(projectID string) error {
	_, err := e.st.Mutate(func(tx *store.Tx) error {
		return tx.RemoveWorkspace(projectID)
	})
	return err
}

func syncSessionSummary(s *sessionv1.Session) {
	if s == nil {
		return
	}
	if s.Progress == nil {
		s.Progress = &sessionv1.SessionProgress{}
	}
	if sel := s.ModelSelection; sel != nil {
		prevAgent := s.Agent
		if sel.InstanceId != "" {
			s.Agent = sel.InstanceId
		}
		if sel.Model != "" {
			s.Model = sel.Model
		} else if prevAgent != "" && s.Agent != prevAgent {
			s.Model = ""
		}
		s.Effort = extractEffort(sel.Options)
	}
	if ws := s.WorkspaceStrategy; ws != nil {
		s.Workspace = ws.Mode
		if ws.Branch != "" {
			s.Branch = ws.Branch
		}
	}
	if s.CreatedBy == "" && s.Actor != nil {
		if s.Actor.Kind == sessionv1.ActorKind_ACTOR_KIND_OWNER {
			s.CreatedBy = "owner"
		} else {
			s.CreatedBy = s.Actor.Id
		}
	}
	switch s.Status {
	case sessionv1.SessionStatus_SESSION_STATUS_RUNNING:
		s.Progress.Phase = "running"
	case sessionv1.SessionStatus_SESSION_STATUS_PREPARING:
		s.Progress.Phase = "preparing"
		s.Progress.QuietSince = nil
	case sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT:
		s.Progress.Phase = "waiting_input"
		s.Progress.QuietSince = nil
	case sessionv1.SessionStatus_SESSION_STATUS_QUEUED:
		s.Progress.Phase = "queued"
		s.Progress.QuietSince = nil
	default:
		s.Progress.Phase = ""
		s.Progress.CurrentTool = ""
		s.Progress.TurnStartedAt = nil
		s.Progress.QuietSince = nil
	}
}

func extractEffort(opts map[string]*sessionv1.OptionValue) string {
	for _, key := range []string{"reasoningEffort", "thought_level", "effort"} {
		if v, ok := opts[key]; ok && v != nil {
			if sv, ok := v.Kind.(*sessionv1.OptionValue_StringValue); ok && sv.StringValue != "" {
				return sv.StringValue
			}
		}
	}
	return ""
}

func (e *Engine) wakeupHandoffGrace() time.Duration {
	if e.cfg.WakeupHandoffGrace > 0 {
		return e.cfg.WakeupHandoffGrace
	}
	return 3 * time.Second
}

func firstNonEmptyTrimmed(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

// deriveSessionActivityTx deterministically projects Session.Progress.Phase and
// Session.Progress.CurrentTool from the live database state of the active Run
// and its background tasks, eliminating imperative race-prone CurrentTool writes.
func deriveSessionActivityTx(tx *store.Tx, s *sessionv1.Session) {
	if s == nil || s.Progress == nil || s.Status != sessionv1.SessionStatus_SESSION_STATUS_RUNNING {
		return
	}
	if s.ActiveRunId == "" {
		s.Progress.Phase = "running"
		s.Progress.CurrentTool = ""
		return
	}

	bgByItemID := map[string]*sessionv1.BackgroundTask{}
	var awaitedBgs []*sessionv1.BackgroundTask
	if s.ActiveBackgroundCount > 0 || s.ActiveDaemonCount > 0 {
		if tasks, err := tx.BackgroundTasks(s.SessionId); err == nil {
			for _, bt := range tasks {
				if bt.Status != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING {
					continue
				}
				if bt.ItemId != "" {
					bgByItemID[bt.ItemId] = bt
				}
				if bt.Awaited && bt.Kind != sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON {
					awaitedBgs = append(awaitedBgs, bt)
				}
			}
		}
	}

	items, _ := tx.RunItemActivities(s.SessionId, s.ActiveRunId)
	var (
		fgToolLabel           string
		hasStreamingReply     bool
		hasStreamingReasoning bool
		lastWorkSeq           uint64
		lastReplySeq          uint64
		todoFocus             string
	)
	for _, it := range items {
		switch it.Kind {
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_TOOL_CALL,
			sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION:
			if it.Seq > lastWorkSeq {
				lastWorkSeq = it.Seq
			}
			if it.Status == "running" && bgByItemID[it.ItemID] == nil {
				if it.Label != "" {
					fgToolLabel = it.Label
				}
			}
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE:
			if it.Streaming || it.Status == "running" {
				hasStreamingReply = true
			}
			if it.HasText && it.Seq > lastReplySeq {
				lastReplySeq = it.Seq
			}
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_REASONING:
			if it.Seq > lastWorkSeq {
				lastWorkSeq = it.Seq
			}
			if it.Streaming {
				hasStreamingReasoning = true
			}
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_TODO_LIST:
			if it.Seq > lastWorkSeq {
				lastWorkSeq = it.Seq
			}
			todoFocus = it.Label
		}
	}

	switch {
	case fgToolLabel != "":
		s.Progress.Phase = "running"
		s.Progress.CurrentTool = fgToolLabel
		s.Progress.QuietSince = nil
	case hasStreamingReply:
		s.Progress.Phase = "responding"
		s.Progress.CurrentTool = ""
		s.Progress.QuietSince = nil
	case len(awaitedBgs) > 0:
		latest := awaitedBgs[len(awaitedBgs)-1]
		lbl := firstNonEmptyTrimmed(latest.Title, latest.Command)
		if len(awaitedBgs) > 1 && lbl != "" {
			lbl = fmt.Sprintf("%s (+%d)", lbl, len(awaitedBgs)-1)
		}
		s.Progress.Phase = "awaiting_background"
		s.Progress.CurrentTool = lbl
		s.Progress.QuietSince = nil
	case s.Progress.QuietSince != nil && !hasStreamingReasoning:
		s.Progress.Phase = "waiting"
	case lastReplySeq > lastWorkSeq && !hasStreamingReasoning:
		s.Progress.Phase = "responding"
		s.Progress.CurrentTool = ""
	case todoFocus != "":
		s.Progress.Phase = "running"
		s.Progress.CurrentTool = todoFocus
	case hasStreamingReasoning:
		s.Progress.Phase = "thinking"
		s.Progress.CurrentTool = ""
		s.Progress.QuietSince = nil
	default:
		if s.Progress.Phase != "awaiting_background" {
			s.Progress.Phase = "running"
		}
		s.Progress.CurrentTool = ""
	}
}

func putSessionSynced(tx *store.Tx, s *sessionv1.Session) error {
	syncSessionSummary(s)
	deriveSessionActivityTx(tx, s)
	return tx.PutSession(s)
}

func putSessionSyncedIfChanged(tx *store.Tx, s *sessionv1.Session) (bool, error) {
	before := proto.Clone(s).(*sessionv1.Session)
	syncSessionSummary(s)
	deriveSessionActivityTx(tx, s)
	if proto.Equal(before, s) {
		return false, nil
	}
	return true, tx.PutSession(s)
}

// recoverOrphans reconciles sessions interrupted by a daemon crash or power loss:
// in-flight runs become INTERRUPTED, LIVE_RPC requests downgrade to RESUME_TURN
// so they remain answerable, and QUEUED runs stay intact in queue order.
func (e *Engine) recoverOrphans() error {
	sessions, err := e.st.QuerySessions(store.SessionFilter{IncludeArchived: true, IncludeSide: true})
	if err != nil {
		return err
	}
	for _, s := range sessions {
		hasOrphanBg := s.ActiveBackgroundCount > 0 || s.ActiveDaemonCount > 0
		if s.Status != sessionv1.SessionStatus_SESSION_STATUS_RUNNING &&
			s.Status != sessionv1.SessionStatus_SESSION_STATUS_PREPARING &&
			s.Status != sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT &&
			!hasOrphanBg &&
			!s.TitleGenerating {
			continue
		}
		runs, _ := e.st.Runs(s.SessionId)
		reqs, _ := e.st.RuntimeRequests(s.SessionId)
		pss, _ := e.st.ProviderSessions(s.SessionId)
		events, err := e.st.Mutate(func(tx *store.Tx) error {
			sess, err := tx.GetSession(s.SessionId)
			if err != nil {
				return nil
			}
			if sess.Progress == nil {
				sess.Progress = &sessionv1.SessionProgress{}
			}
			for _, ps := range pss {
				if ps.ProcessAlive {
					ps.ProcessAlive = false
					_ = tx.PutProviderSession(ps)
				}
			}
			stoppedBg, stoppedItems, _ := tx.StopRunningBackgroundTasksClamped(sess.SessionId, "", "hermeshd restarted while background task was running", true, true)
			for _, sit := range stoppedItems {
				_ = tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId: sess.SessionId,
					Type:      "item.updated",
					Item:      sit,
				})
			}
			for _, bt := range stoppedBg {
				_ = tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId:      sess.SessionId,
					Type:           "background_task.updated",
					BackgroundTask: bt,
				})
			}
			_, _, _ = tx.RefreshSessionBackgroundCounts(sess)
			hasPendingResumeReq := false
			for _, rq := range reqs {
				if rq.Status == sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING {
					if rq.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT ||
						rq.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_PLAN_REVIEW {
						rq.ResponseMode = sessionv1.ResponseMode_RESPONSE_MODE_RESUME_TURN
						_ = tx.PutRuntimeRequest(rq)
						hasPendingResumeReq = true
					} else {
						rq.Status = sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_EXPIRED
						rq.ResolvedAt = timestamppb.Now()
						_ = tx.PutRuntimeRequest(rq)
					}
				}
			}
			var crashedRun *sessionv1.Run
			for _, r := range runs {
				if r.Status == sessionv1.RunStatus_RUN_STATUS_RUNNING ||
					r.Status == sessionv1.RunStatus_RUN_STATUS_PREPARING ||
					r.Status == sessionv1.RunStatus_RUN_STATUS_WAITING_REQUEST {
					if hasPendingResumeReq && r.Status == sessionv1.RunStatus_RUN_STATUS_WAITING_REQUEST {
						r.Status = sessionv1.RunStatus_RUN_STATUS_INTERRUPTED
						r.ErrorMessage = "hermeshd restarted while turn was active"
						r.CompletedAt = timestamppb.Now()
						_ = tx.PutRun(r)
						settled, _ := tx.SettleRunItems(sess.SessionId, r.RunId, "interrupted")
						for _, sit := range settled {
							_ = tx.AppendEvent(&sessionv1.SessionEvent{
								SessionId: sess.SessionId,
								Type:      "item.updated",
								Item:      sit,
							})
						}
						continue
					}
					crashFail := &sessionv1.Failure{
						Kind:      sessionv1.FailureKind_FAILURE_KIND_AGENT_CRASHED,
						Retryable: true,
						Message:   "hermeshd restarted while turn was active",
						Hint:      "The next message resumes the session.",
					}
					r.Status = sessionv1.RunStatus_RUN_STATUS_FAILED
					r.Failure = crashFail
					r.ErrorCode = "daemon_restarted"
					r.ErrorMessage = crashFail.Message
					r.CompletedAt = timestamppb.Now()
					_ = tx.PutRun(r)
					settled, _ := tx.SettleRunItems(sess.SessionId, r.RunId, "failed")
					for _, sit := range settled {
						_ = tx.AppendEvent(&sessionv1.SessionEvent{
							SessionId: sess.SessionId,
							Type:      "item.updated",
							Item:      sit,
						})
					}
					errItem := &sessionv1.TurnItem{
						ItemId:    newID("err"),
						SessionId: sess.SessionId,
						RunId:     r.RunId,
						Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_ERROR,
						Status:    "failed",
						Text:      crashFail.Message,
						Failure:   crashFail,
					}
					_ = tx.PutTurnItem(errItem)
					_ = tx.AppendEvent(&sessionv1.SessionEvent{
						SessionId: sess.SessionId,
						Type:      "item.created",
						Item:      errItem,
					})
					crashedRun = r
				}
			}
			queued, _ := tx.QueuedRuns(sess.SessionId)
			sess.QueuedRunCount = uint32(len(queued))
			sess.ActiveRunId = ""
			sess.TitleGenerating = false
			if sess.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
				sess.PendingRequestId = ""
				sess.Progress.PendingQuestion = nil
			} else if hasPendingResumeReq {
				sess.Status = sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT
			} else if crashedRun != nil {
				sess.Progress.LastFailure = crashedRun.Failure
				sess.Error = crashedRun.ErrorMessage
				if len(queued) > 0 {
					sess.QueueHeld = true // Hold queue after unexpected crash so user can inspect or resume.
				}
				sess.Status = sessionv1.SessionStatus_SESSION_STATUS_CRASHED
				sess.PendingRequestId = ""
				sess.Progress.PendingQuestion = nil
			} else {
				sess.PendingRequestId = ""
				sess.Progress.PendingQuestion = nil
				if sess.Status != sessionv1.SessionStatus_SESSION_STATUS_CRASHED {
					if len(queued) > 0 {
						sess.Status = sessionv1.SessionStatus_SESSION_STATUS_QUEUED
					} else {
						sess.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
					}
				}
			}
			if err := putSessionSynced(tx, sess); err != nil {
				return err
			}
			return tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sess.SessionId,
				Type:      "session.recovered",
				Session:   sess,
				Run:       crashedRun,
			})
		})
		if err == nil {
			e.publish(events, nil)
		}
	}
	for _, s := range sessions {
		if s.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED && s.GetWorkspaceStrategy().GetArchiveCleanupPending() {
			grace := DefaultArchiveGrace
			if s.GetLineage().GetMigratedToSessionId() != "" {
				grace = migrationWorktreeCleanupTTL
			}
			rem := grace - time.Since(s.GetArchivedAt().AsTime())
			if rem < 50*time.Millisecond {
				rem = 50 * time.Millisecond
			}
			e.scheduleArchiveCleanup(s.SessionId, rem)
		}
	}
	e.backfillLegacySessionPRs(sessions)
	return nil
}

func (e *Engine) backfillLegacySessionPRs(sessions []*sessionv1.Session) {
	type backfillPatch struct {
		sessionID string
		prs       []*sessionv1.SessionPullRequest
	}
	var patches []backfillPatch
	for _, s := range sessions {
		if s == nil || s.ActiveRunId != "" || IsGroupSession(s) {
			continue
		}
		gs := s.GetGitStatus()
		if gs == nil || len(gs.GetPullRequests()) > 0 || (gs.GetPrUrl() == "" && gs.GetPrNumber() == 0) {
			continue
		}
		prevPRs := trackedPullRequestsFromStatus(gs)
		detected := e.detectSessionPRsFromItems(e.bgCtx, s.SessionId)
		mergedPRs := mergeSessionPullRequests(prevPRs, true, detected, false)
		if len(mergedPRs) > 0 {
			patches = append(patches, backfillPatch{sessionID: s.SessionId, prs: mergedPRs})
		}
	}
	if len(patches) == 0 {
		return
	}
	var syncCandidates []*sessionv1.Session
	_, _ = e.st.Mutate(func(tx *store.Tx) error {
		for _, pt := range patches {
			cur, err := tx.GetSession(pt.sessionID)
			if err != nil || cur.ActiveRunId != "" || len(cur.GetGitStatus().GetPullRequests()) > 0 {
				continue
			}
			stratBranch := cmp.Or(cur.GetWorkspaceStrategy().GetBranch(), cur.Branch)
			next := mergePRsIntoGitStatus(cur.GitStatus, pt.prs, stratBranch)
			if proto.Equal(cur.GitStatus, next) {
				continue
			}
			cur.GitStatus = next
			if pErr := tx.PutSessionPreserveUpdatedAt(cur); pErr != nil {
				return pErr
			}
			syncCandidates = append(syncCandidates, proto.Clone(cur).(*sessionv1.Session))
		}
		return nil
	})
	if len(syncCandidates) > 0 {
		e.maybeTriggerGitHubPRSync(syncCandidates)
	}
}

func (e *Engine) lockSession(sessionID string) func() {
	e.mu.Lock()
	lk := e.sessionLocks[sessionID]
	if lk == nil {
		lk = &sync.Mutex{}
		e.sessionLocks[sessionID] = lk
	}
	e.mu.Unlock()
	lk.Lock()
	return lk.Unlock
}

// WithSessionLock serializes external workspace maintenance (e.g. ReleaseWorkspaces)
// with session mutations, run dispatch, and archive/unarchive transitions.
func (e *Engine) WithSessionLock(sessionID string, fn func() error) error {
	unlock := e.lockSession(sessionID)
	defer unlock()
	return fn()
}

type refLock struct {
	mu sync.Mutex
	n  int
}

// lockCommand serializes requests that share a command_id, so a retry that
// arrives while the first attempt is still running waits and then replays its
// receipt instead of executing the command a second time.
func (e *Engine) lockCommand(commandID string) func() {
	if commandID == "" {
		return func() {}
	}
	e.mu.Lock()
	l := e.cmdLocks[commandID]
	if l == nil {
		l = &refLock{}
		e.cmdLocks[commandID] = l
	}
	l.n++
	e.mu.Unlock()
	l.mu.Lock()
	return func() {
		l.mu.Unlock()
		e.mu.Lock()
		if l.n--; l.n == 0 {
			delete(e.cmdLocks, commandID)
		}
		e.mu.Unlock()
	}
}

func newID(prefix string) string {
	return prefix + "_" + strings.ToLower(ulid.Make().String())
}

// SessionPrefix returns the deterministic 8-char machine routing tag embedded in session IDs.
func SessionPrefix(machineID string) string {
	s := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(machineID)), "m_")
	if len(s) > 8 {
		s = s[:8]
	}
	return s
}

// OwnsSession reports whether sessionID carries machineID's routing prefix.
func OwnsSession(machineID, sessionID string) bool {
	parts := strings.SplitN(sessionID, "_", 3)
	if len(parts) != 3 || (parts[0] != "s" && parts[0] != "th") {
		return false
	}
	p := SessionPrefix(machineID)
	return p != "" && p == parts[1]
}

func (e *Engine) currentMachineID() string {
	if v, _ := e.machineID.Load().(string); v != "" {
		return v
	}
	return e.cfg.MachineID
}

// SetMachineID updates the machine id stamped on new and existing local
// sessions (e.g. when a machine retires its previous mesh key in place).
func (e *Engine) SetMachineID(machineID string) {
	if machineID == "" {
		return
	}
	e.machineID.Store(machineID)
	_ = e.rebindSessionsMachineID(machineID)
}

func (e *Engine) rebindSessionsMachineID(machineID string) error {
	all, err := e.st.QuerySessions(store.SessionFilter{IncludeArchived: true, IncludeSide: true})
	if err != nil {
		return err
	}
	var changed []*sessionv1.Session
	for _, s := range all {
		if s.MachineId != machineID {
			changed = append(changed, s)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	var updated []*sessionv1.Session
	_, err = e.st.Mutate(func(tx *store.Tx) error {
		for _, old := range changed {
			cur, gErr := tx.GetSession(old.SessionId)
			if gErr != nil {
				continue
			}
			if cur.MachineId == machineID {
				continue
			}
			cur.MachineId = machineID
			if pErr := tx.PutSessionPreserveUpdatedAt(cur); pErr != nil {
				return pErr
			}
			updated = append(updated, proto.Clone(cur).(*sessionv1.Session))
		}
		return nil
	})
	if err == nil && len(updated) > 0 {
		e.notifyOutOfBandSessionChanges(updated)
	}
	return err
}

func (e *Engine) notifyOutOfBandSessionChanges(updated []*sessionv1.Session) {
	if len(updated) == 0 {
		return
	}
	if e.cfg.OnSessionChanged != nil {
		for _, s := range updated {
			e.cfg.OnSessionChanged(s)
		}
	}
	e.mu.Lock()
	for sub := range e.shellSubs {
		var filtered []*sessionv1.Session
		for _, s := range updated {
			if sub.includeArchived || s.Status != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
				filtered = append(filtered, s)
			}
		}
		if len(filtered) == 0 {
			continue
		}
		select {
		case sub.ch <- &sessionv1.WatchSessionsResponse{Sessions: filtered}:
		default:
		}
	}
	e.mu.Unlock()
}

func (e *Engine) inspectSessionGitStatus(ctx context.Context, sess *sessionv1.Session, cp *sessionv1.Checkpoint, cumStat *sessionv1.DiffStat) *sessionv1.GitStatus {
	return e.inspectSessionGitStatusBatch(ctx, sess, cp, cumStat, nil)
}

func (e *Engine) inspectSessionGitStatusBatch(ctx context.Context, sess *sessionv1.Session, cp *sessionv1.Checkpoint, cumStat *sessionv1.DiffStat, batch *vcs.BatchCache) *sessionv1.GitStatus {
	if sess == nil {
		return nil
	}
	if sess.Agent == "her" || sess.GetModelSelection().GetInstanceId() == "her" || sess.ProjectId == "" || store.SideOf(sess) != "" {
		return nil
	}
	prevGS := sess.GetGitStatus()
	strat := sess.GetWorkspaceStrategy()
	stratBranch := cmp.Or(strat.GetBranch(), sess.Branch)
	prevPRs := trackedPullRequestsFromStatus(prevGS)
	legacyBackfill := prevGS != nil && len(prevGS.GetPullRequests()) == 0 && len(prevPRs) > 0
	prs := prevPRs
	if cp != nil || prevGS == nil || legacyBackfill {
		detected := e.detectSessionPRsFromItems(ctx, sess.SessionId)
		prs = mergeSessionPullRequests(prevPRs, prevGS == nil || legacyBackfill, detected, cp != nil)
	}

	ws, err := e.st.Workspace(sess.ProjectId)
	if err != nil {
		if cp == nil && prevGS.GetState() == sessionv1.GitState_GIT_STATE_MERGED && len(prevGS.GetPullRequests()) > 0 {
			return proto.Clone(prevGS).(*sessionv1.GitStatus)
		}
		return mergePRsIntoGitStatus(&sessionv1.GitStatus{State: sessionv1.GitState_GIT_STATE_CLEAN}, prs, stratBranch)
	}
	mode := strat.GetMode()
	if mode == identityv1.Workspace_WORKSPACE_UNSPECIFIED {
		mode = sess.Workspace
	}
	sessionBranch := stratBranch
	if cp == nil && prevGS.GetBranch() != "" {
		sessionBranch = prevGS.GetBranch()
	}
	workdir := ws.Path
	if mode == identityv1.Workspace_WORKSPACE_WORKTREE {
		workdir = strat.GetWorktreePath()
	}

	if IsGroupSession(sess) {
		var hosts map[string]bool
		if e.gh != nil {
			hosts = e.gh.KnownHosts()
		}
		gs := e.groupGitStatus(ctx, sess, batch, hosts)
		if gs == nil {
			gs = &sessionv1.GitStatus{State: sessionv1.GitState_GIT_STATE_CLEAN}
		}
		carryMemberPRs(gs, prevGS)
		attachMemberPRs(gs, prs)
		rollUpGroup(gs)
		return gs
	}
	ckpts, _ := e.st.Checkpoints(sess.SessionId)
	var initialHeadOID, initialTreeOID string
	var preExistingDirty map[string]bool
	if len(ckpts) > 0 && ckpts[0].RunOrdinal == 0 {
		initialHeadOID = ckpts[0].HeadOid
		initialTreeOID = ckpts[0].GitTreeOid
		if len(ckpts[0].Files) > 0 {
			preExistingDirty = make(map[string]bool, len(ckpts[0].Files))
			for _, f := range ckpts[0].Files {
				if f.Path != "" {
					preExistingDirty[f.Path] = true
				}
			}
		}
	}
	latestCp := cp
	if latestCp == nil && len(ckpts) > 0 && ckpts[len(ckpts)-1].RunOrdinal > 0 {
		latestCp = ckpts[len(ckpts)-1]
	}
	diffStat := cumStat
	if diffStat == nil {
		diffStat = sess.GetProgress().GetDiffStat()
	}
	hasChangesHint := diffStat.GetFilesChanged() > 0

	gCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	// An in-place session shares the project folder with other sessions:
	// 1. If a settled in-place session was already classified CLEAN (only RefreshGitStatus
	//    calls inspectSessionGitStatus with cp == nil), keep it CLEAN without inheriting
	//    later commits or branch switches made in the shared folder.
	// 2. If its own turns neither modified files in ws.Path nor executed git ref mutations,
	//    keep it CLEAN (with an empty branch so unrelated shared-folder branches do not bleed onto its card).
	if mode != identityv1.Workspace_WORKSPACE_WORKTREE {
		if cp == nil && prevGS.GetState() == sessionv1.GitState_GIT_STATE_CLEAN && !hasChangesHint && len(prs) == 0 {
			return &sessionv1.GitStatus{State: sessionv1.GitState_GIT_STATE_CLEAN}
		}
		unchangedCheckpoints := initialTreeOID != "" && latestCp != nil &&
			latestCp.GitTreeOid == initialTreeOID && latestCp.HeadOid == initialHeadOID && !hasChangesHint
		if unchangedCheckpoints || !e.inPlaceSessionMutatedRepo(sess.SessionId, ws.Path, initialHeadOID, latestCp) {
			if len(prs) > 0 {
				return mergePRsIntoGitStatus(&sessionv1.GitStatus{State: sessionv1.GitState_GIT_STATE_CLEAN}, prs, stratBranch)
			}
			return &sessionv1.GitStatus{State: sessionv1.GitState_GIT_STATE_CLEAN}
		}
		if prevBr := prevGS.GetBranch(); cp == nil && prevBr != "" {
			sessionBranch = prevBr
		}
	}

	var knownGitHubHosts map[string]bool
	if e.gh != nil {
		knownGitHubHosts = e.gh.KnownHosts()
	}
	localGS := e.vcs.InspectGitStatus(gCtx, vcs.GitStatusInput{
		Workdir:           workdir,
		RepoPath:          ws.Path,
		SessionBranch:     sessionBranch,
		BaseRef:           cmp.Or(strat.GetBaseRef(), ws.DefaultBaseRef),
		InitialHeadOID:    initialHeadOID,
		InitialTreeOID:    initialTreeOID,
		PreExistingDirty:  preExistingDirty,
		LockSessionBranch: mode != identityv1.Workspace_WORKSPACE_WORKTREE && cp == nil && prevGS.GetBranch() != "",
		HasChangesHint:    hasChangesHint,
		KnownGitHubHosts:  knownGitHubHosts,
		Batch:             batch,
	})
	if localGS == nil {
		if cp == nil && prevGS.GetState() == sessionv1.GitState_GIT_STATE_MERGED {
			localGS = proto.Clone(prevGS).(*sessionv1.GitStatus)
		} else {
			localGS = &sessionv1.GitStatus{State: sessionv1.GitState_GIT_STATE_CLEAN}
		}
	}
	return mergePRsIntoGitStatus(localGS, prs, stratBranch)
}

var (
	gitRefMutateRE       = regexp.MustCompile(`\bgit\b[^\n;|&]*\b(commit|checkout|switch|merge|rebase|cherry-pick|reset|pull|am|stash|apply)\b`)
	ghPRCreateOrMutateRE = regexp.MustCompile(`\bgh\b[^\n;|&]*\bpr\s+(create|edit|merge|reopen|ready)\b`)
	prMutateToolNameRE   = regexp.MustCompile(`(^|[^a-z0-9])((create|open|edit|update|merge|reopen)[_-]?(pr|pull[_-]?request)|(pr|pull[_-]?request)[_-]?(create|open|edit|update|merge|reopen))([^a-z0-9]|$)`)
)

func prCanonicalKey(rawURL string, num uint32) string {
	if ref, ok := vcs.ParseGitHubPRURL(rawURL); ok {
		return fmt.Sprintf("%s/%s/%s#%d", ref.Repo.Host, strings.ToLower(ref.Repo.Owner), strings.ToLower(ref.Repo.Name), ref.Number)
	}
	if u := strings.ToLower(strings.TrimSpace(rawURL)); u != "" {
		return u
	}
	if num > 0 {
		return fmt.Sprintf("#%d", num)
	}
	return ""
}

func prRepoWebURL(rawURL, fallback string) string {
	if ref, ok := vcs.ParseGitHubPRURL(rawURL); ok {
		if u := ref.Repo.WebURL(); u != "" {
			return u
		}
	}
	return fallback
}

func trackedPullRequestsFromStatus(gs *sessionv1.GitStatus) []*sessionv1.SessionPullRequest {
	if gs == nil {
		return nil
	}
	if list := gs.GetPullRequests(); len(list) > 0 {
		out := make([]*sessionv1.SessionPullRequest, 0, len(list))
		seen := make(map[string]bool, len(list))
		for _, item := range list {
			if item == nil || (item.Url == "" && item.Number == 0) {
				continue
			}
			key := prCanonicalKey(item.Url, item.Number)
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			cp := proto.Clone(item).(*sessionv1.SessionPullRequest)
			cp.RepoUrl = prRepoWebURL(cp.Url, cp.RepoUrl)
			out = append(out, cp)
		}
		return out
	}
	if gs.GetPrUrl() == "" && gs.GetPrNumber() == 0 {
		return nil
	}
	return []*sessionv1.SessionPullRequest{{
		Url:     gs.GetPrUrl(),
		Number:  gs.GetPrNumber(),
		State:   gs.GetPrState(),
		Title:   gs.GetPrTitle(),
		BaseRef: gs.GetTargetRef(),
		HeadRef: gs.GetBranch(),
		RepoUrl: prRepoWebURL(gs.GetPrUrl(), ""),
	}}
}

func mergeSessionPullRequests(prev []*sessionv1.SessionPullRequest, legacyBackfill bool, detected []vcs.GitHubPRRef, onNewTurn bool) []*sessionv1.SessionPullRequest {
	if len(prev) == 0 && len(detected) == 0 {
		return nil
	}
	prevByKey := make(map[string]*sessionv1.SessionPullRequest, len(prev))
	for _, p := range prev {
		if k := prCanonicalKey(p.GetUrl(), p.GetNumber()); k != "" {
			prevByKey[k] = p
		}
	}
	detectedSet := make(map[string]vcs.GitHubPRRef, len(detected))
	for _, r := range detected {
		if k := prCanonicalKey(r.URL, r.Number); k != "" {
			detectedSet[k] = r
		}
	}
	buildFromRef := func(ref vcs.GitHubPRRef) *sessionv1.SessionPullRequest {
		key := prCanonicalKey(ref.URL, ref.Number)
		if existing, ok := prevByKey[key]; ok {
			cp := proto.Clone(existing).(*sessionv1.SessionPullRequest)
			cp.Url = ref.URL
			cp.Number = ref.Number
			cp.RepoUrl = prRepoWebURL(ref.URL, cp.RepoUrl)
			if onNewTurn && cp.State == sessionv1.PullRequestState_PULL_REQUEST_STATE_CLOSED {
				cp.State = sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN
			}
			return cp
		}
		return &sessionv1.SessionPullRequest{
			Url:     ref.URL,
			Number:  ref.Number,
			State:   sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN,
			RepoUrl: ref.Repo.WebURL(),
		}
	}

	out := make([]*sessionv1.SessionPullRequest, 0, len(prev)+len(detected))
	seen := make(map[string]bool, len(prev)+len(detected))
	if legacyBackfill {
		for _, ref := range detected {
			k := prCanonicalKey(ref.URL, ref.Number)
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, buildFromRef(ref))
		}
		for _, p := range prev {
			k := prCanonicalKey(p.GetUrl(), p.GetNumber())
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			cp := proto.Clone(p).(*sessionv1.SessionPullRequest)
			if onNewTurn && len(detected) == 0 && cp.State == sessionv1.PullRequestState_PULL_REQUEST_STATE_CLOSED {
				cp.State = sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN
			}
			out = append(out, cp)
		}
		return out
	}

	for i, p := range prev {
		k := prCanonicalKey(p.GetUrl(), p.GetNumber())
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		if ref, touched := detectedSet[k]; touched {
			out = append(out, buildFromRef(ref))
			continue
		}
		cp := proto.Clone(p).(*sessionv1.SessionPullRequest)
		if onNewTurn && len(detected) == 0 && i == len(prev)-1 && cp.State == sessionv1.PullRequestState_PULL_REQUEST_STATE_CLOSED {
			cp.State = sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN
		}
		out = append(out, cp)
	}
	for _, ref := range detected {
		k := prCanonicalKey(ref.URL, ref.Number)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, buildFromRef(ref))
	}
	return out
}

func upsertPRInfo(prs []*sessionv1.SessionPullRequest, info vcs.PRInfo) []*sessionv1.SessionPullRequest {
	if info.URL == "" && info.Number == 0 {
		return prs
	}
	targetKey := prCanonicalKey(info.URL, info.Number)
	out := make([]*sessionv1.SessionPullRequest, 0, len(prs)+1)
	matched := false
	for _, p := range prs {
		cp := proto.Clone(p).(*sessionv1.SessionPullRequest)
		k := prCanonicalKey(cp.Url, cp.Number)
		if !matched && (k == targetKey || (cp.Url == "" && cp.Number > 0 && cp.Number == info.Number)) {
			matched = true
			if info.URL != "" {
				cp.Url = info.URL
			}
			if info.Number > 0 {
				cp.Number = info.Number
			}
			cp.State = info.State
			if info.Title != "" {
				cp.Title = info.Title
			}
			if info.BaseRefName != "" {
				cp.BaseRef = info.BaseRefName
			}
			if info.HeadRefName != "" {
				cp.HeadRef = info.HeadRefName
			}
			cp.RepoUrl = prRepoWebURL(cp.Url, cp.RepoUrl)
		}
		out = append(out, cp)
	}
	if !matched {
		out = append(out, &sessionv1.SessionPullRequest{
			Url:     info.URL,
			Number:  info.Number,
			State:   info.State,
			Title:   info.Title,
			BaseRef: info.BaseRefName,
			HeadRef: info.HeadRefName,
			RepoUrl: prRepoWebURL(info.URL, ""),
		})
	}
	return out
}

func combineTrackedPullRequests(prefer, base []*sessionv1.SessionPullRequest) []*sessionv1.SessionPullRequest {
	if len(prefer) == 0 {
		return base
	}
	if len(base) == 0 {
		return prefer
	}
	preferByKey := make(map[string]*sessionv1.SessionPullRequest, len(prefer))
	for _, p := range prefer {
		if k := prCanonicalKey(p.GetUrl(), p.GetNumber()); k != "" {
			preferByKey[k] = p
		}
	}
	out := make([]*sessionv1.SessionPullRequest, 0, len(base)+len(prefer))
	seen := make(map[string]bool, len(base)+len(prefer))
	for _, b := range base {
		k := prCanonicalKey(b.GetUrl(), b.GetNumber())
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		if p, ok := preferByKey[k]; ok {
			out = append(out, proto.Clone(p).(*sessionv1.SessionPullRequest))
		} else {
			out = append(out, proto.Clone(b).(*sessionv1.SessionPullRequest))
		}
	}
	for _, p := range prefer {
		k := prCanonicalKey(p.GetUrl(), p.GetNumber())
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, proto.Clone(p).(*sessionv1.SessionPullRequest))
	}
	return out
}

func prStatePriority(st sessionv1.PullRequestState) int {
	switch st {
	case sessionv1.PullRequestState_PULL_REQUEST_STATE_CLOSED:
		return 1
	case sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED:
		return 2
	case sessionv1.PullRequestState_PULL_REQUEST_STATE_DRAFT:
		return 3
	default:
		return 4
	}
}

func pickPrimaryPullRequest(prs []*sessionv1.SessionPullRequest) *sessionv1.SessionPullRequest {
	var best *sessionv1.SessionPullRequest
	bestRank := 0
	for _, p := range prs {
		if p == nil {
			continue
		}
		r := prStatePriority(p.State)
		if best == nil || r >= bestRank {
			best = p
			bestRank = r
		}
	}
	return best
}

func hasPRForBranch(prs []*sessionv1.SessionPullRequest, branch string) bool {
	if branch == "" {
		return false
	}
	for _, p := range prs {
		if p == nil {
			continue
		}
		if p.HeadRef == "" || p.HeadRef == branch {
			return true
		}
	}
	return false
}

func mergePRIntoGitStatus(local *sessionv1.GitStatus, prURL string, prNum uint32, prState sessionv1.PullRequestState, baseRef, headRef string) *sessionv1.GitStatus {
	if prURL == "" && prNum == 0 {
		return local
	}
	return mergePRsIntoGitStatus(local, []*sessionv1.SessionPullRequest{{
		Url:     prURL,
		Number:  prNum,
		State:   prState,
		BaseRef: baseRef,
		HeadRef: headRef,
		RepoUrl: prRepoWebURL(prURL, ""),
	}}, "")
}

func mergePRsIntoGitStatus(local *sessionv1.GitStatus, rawPRs []*sessionv1.SessionPullRequest, stratBranch string) *sessionv1.GitStatus {
	prs := make([]*sessionv1.SessionPullRequest, 0, len(rawPRs))
	seen := make(map[string]bool, len(rawPRs))
	for _, p := range rawPRs {
		if p == nil || (p.Url == "" && p.Number == 0) {
			continue
		}
		k := prCanonicalKey(p.Url, p.Number)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		cp := proto.Clone(p).(*sessionv1.SessionPullRequest)
		cp.RepoUrl = prRepoWebURL(cp.Url, cp.RepoUrl)
		prs = append(prs, cp)
	}
	if len(prs) == 0 {
		return local
	}

	var gs *sessionv1.GitStatus
	if local != nil {
		gs = proto.Clone(local).(*sessionv1.GitStatus)
	} else {
		gs = &sessionv1.GitStatus{State: sessionv1.GitState_GIT_STATE_CLEAN}
	}

	if gs.State == sessionv1.GitState_GIT_STATE_MERGED {
		for _, p := range prs {
			if p.State == sessionv1.PullRequestState_PULL_REQUEST_STATE_CLOSED {
				continue
			}
			if (p.HeadRef != "" && p.HeadRef == gs.Branch) || (len(prs) == 1 && p.HeadRef == "") {
				p.State = sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED
			}
		}
	}

	gs.PullRequests = prs
	primary := pickPrimaryPullRequest(prs)
	if primary == nil {
		return gs
	}

	// When the agent switches to a new feature branch and pushes commits after earlier PRs have
	// already merged or closed, keep the workspace state PUSHED on that new branch rather than
	// masking it as MERGED under an older PR.
	untrackedPushedBranch := gs.State == sessionv1.GitState_GIT_STATE_PUSHED &&
		gs.Branch != "" &&
		(stratBranch == "" || gs.Branch != stratBranch) &&
		!hasPRForBranch(prs, gs.Branch)
	if untrackedPushedBranch &&
		(primary.State == sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED ||
			primary.State == sessionv1.PullRequestState_PULL_REQUEST_STATE_CLOSED) {
		gs.PrUrl = ""
		gs.PrNumber = 0
		gs.PrState = sessionv1.PullRequestState_PULL_REQUEST_STATE_UNSPECIFIED
		gs.PrTitle = ""
		return gs
	}

	gs.PrUrl = primary.Url
	gs.PrNumber = primary.Number
	gs.PrState = primary.State
	gs.PrTitle = primary.Title
	if gs.Branch == "" && primary.HeadRef != "" {
		gs.Branch = primary.HeadRef
	}
	if gs.State != sessionv1.GitState_GIT_STATE_DIRTY && gs.State != sessionv1.GitState_GIT_STATE_UNPUSHED {
		if !untrackedPushedBranch {
			if primary.HeadRef != "" {
				gs.Branch = primary.HeadRef
			}
			if primary.RepoUrl != "" {
				gs.RepoUrl = primary.RepoUrl
			}
		}
		switch primary.State {
		case sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED:
			gs.State = sessionv1.GitState_GIT_STATE_MERGED
			if primary.BaseRef != "" {
				gs.TargetRef = primary.BaseRef
			}
		case sessionv1.PullRequestState_PULL_REQUEST_STATE_CLOSED:
			if gs.State == sessionv1.GitState_GIT_STATE_UNSPECIFIED {
				gs.State = sessionv1.GitState_GIT_STATE_CLEAN
			}
			if primary.BaseRef != "" && (gs.TargetRef == "" || strings.HasPrefix(gs.TargetRef, "origin/")) {
				gs.TargetRef = primary.BaseRef
			}
		default:
			if gs.State == sessionv1.GitState_GIT_STATE_CLEAN ||
				gs.State == sessionv1.GitState_GIT_STATE_UNSPECIFIED ||
				gs.State == sessionv1.GitState_GIT_STATE_MERGED {
				gs.State = sessionv1.GitState_GIT_STATE_PUSHED
			}
			if primary.BaseRef != "" && (gs.TargetRef == "" || strings.HasPrefix(gs.TargetRef, "origin/")) {
				gs.TargetRef = primary.BaseRef
			}
		}
	}
	return gs
}

func (e *Engine) detectSessionPRsFromItems(_ context.Context, sessionID string) []vcs.GitHubPRRef {
	items, err := e.st.TurnItems(sessionID)
	if err != nil || len(items) == 0 {
		return nil
	}

	var out []vcs.GitHubPRRef
	indexByKey := make(map[string]int)
	record := func(ref vcs.GitHubPRRef) {
		key := prCanonicalKey(ref.URL, ref.Number)
		if key == "" {
			return
		}
		if idx, exists := indexByKey[key]; exists {
			out[idx] = ref
			return
		}
		indexByKey[key] = len(out)
		out = append(out, ref)
	}

	for _, it := range items {
		if it.ExitCode != 0 || it.Status == "failed" || it.Status == "error" {
			continue
		}
		switch it.Kind {
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION:
			if !ghPRCreateOrMutateRE.MatchString(it.Command) {
				continue
			}
			refs := vcs.ExtractGitHubPRURLs(it.Output)
			if len(refs) == 0 {
				refs = vcs.ExtractGitHubPRURLs(it.Command)
			}
			if len(refs) > 0 {
				record(refs[len(refs)-1])
			}
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_TOOL_CALL:
			isPRCmd := ghPRCreateOrMutateRE.MatchString(it.Input)
			isPRTool := isPRCmd || prMutateToolNameRE.MatchString(strings.ToLower(it.ToolName))
			if !isPRTool {
				continue
			}
			refs := vcs.ExtractGitHubPRURLs(it.Output)
			if len(refs) == 0 {
				refs = vcs.ExtractGitHubPRURLs(it.Text)
			}
			if len(refs) == 0 && isPRCmd {
				refs = vcs.ExtractGitHubPRURLs(it.Input)
			}
			if len(refs) > 0 {
				record(refs[len(refs)-1])
			}
		}
	}
	return out
}

func (e *Engine) detectSessionPRFromItems(ctx context.Context, sessionID string) (vcs.GitHubPRRef, bool) {
	refs := e.detectSessionPRsFromItems(ctx, sessionID)
	if len(refs) == 0 {
		return vcs.GitHubPRRef{}, false
	}
	return refs[len(refs)-1], true
}

func (e *Engine) inPlaceSessionMutatedRepo(sessionID, repoPath, initialHeadOID string, latestCp *sessionv1.Checkpoint) bool {
	items, err := e.st.TurnItems(sessionID)
	if err != nil {
		return true
	}
	headMoved := initialHeadOID != "" && latestCp != nil && latestCp.HeadOid != "" && latestCp.HeadOid != initialHeadOID
	var sawWorkspaceWrite, sawShellCmd, sawGitRefCmd bool
	cleanRepo := filepath.Clean(repoPath)
	withinRepo := func(p string) bool {
		if p == "" {
			return false
		}
		if !filepath.IsAbs(p) {
			return true
		}
		cp := filepath.Clean(p)
		return cp == cleanRepo || strings.HasPrefix(cp, cleanRepo+string(filepath.Separator))
	}
	for _, it := range items {
		switch it.Kind {
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_FILE_CHANGE:
			if it.FilePath == "" || withinRepo(it.FilePath) {
				sawWorkspaceWrite = true
			}
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_TOOL_CALL:
			tn := strings.ToLower(strings.TrimSpace(it.ToolName))
			if (tn == "write" || tn == "edit" || tn == "write_file" || tn == "edit_file" || tn == "multiedit") &&
				(it.FilePath == "" || withinRepo(it.FilePath)) {
				sawWorkspaceWrite = true
			}
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION:
			sawShellCmd = true
			if gitRefMutateRE.MatchString(it.Command) {
				sawGitRefCmd = true
			}
		}
	}
	if sawWorkspaceWrite || sawGitRefCmd {
		return true
	}
	if headMoved {
		// HEAD changed while the session never ran a git ref-mutating command -> concurrent external switch/commit.
		return false
	}
	return sawShellCmd
}

const defaultGitRemoteSyncCooldown = 10 * time.Second

func (e *Engine) gitRemoteSyncCooldown() time.Duration {
	if e.cfg.GitRemoteSyncCooldown > 0 {
		return e.cfg.GitRemoteSyncCooldown
	}
	return defaultGitRemoteSyncCooldown
}

func (e *Engine) startRemoteGitSync(projectID string, force bool) <-chan struct{} {
	if projectID == "" || e.bgCtx.Err() != nil {
		return nil
	}
	now := time.Now()
	e.gitSyncMu.Lock()
	if waitCh := e.gitSyncInFlight[projectID]; waitCh != nil {
		e.gitSyncMu.Unlock()
		return waitCh
	}
	if !force && now.Sub(e.gitSyncLastAt[projectID]) < e.gitRemoteSyncCooldown() {
		e.gitSyncMu.Unlock()
		return nil
	}
	done := make(chan struct{})
	e.gitSyncInFlight[projectID] = done
	e.gitSyncLastAt[projectID] = now
	e.gitSyncMu.Unlock()

	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer func() {
			e.gitSyncMu.Lock()
			if e.gitSyncInFlight[projectID] == done {
				delete(e.gitSyncInFlight, projectID)
			}
			e.gitSyncMu.Unlock()
			close(done)
		}()
		ws, err := e.st.Workspace(projectID)
		if err != nil || ws.Path == "" {
			return
		}
		syncCtx, cancel := context.WithTimeout(e.bgCtx, 8*time.Second)
		updated, syncErr := e.vcs.SyncRemoteTargetBranch(syncCtx, ws.Path, ws.DefaultBaseRef)
		cancel()
		if syncErr != nil || !updated || e.bgCtx.Err() != nil {
			return
		}
		all, err := e.st.ListSessions(projectID, false, 100)
		if err != nil {
			return
		}
		type gitPatch struct {
			sessionID string
			gitStatus *sessionv1.GitStatus
		}
		var patches []gitPatch
		batch := vcs.NewBatchCache()
		for _, s := range all {
			if s.ActiveRunId != "" || s.GetGitStatus().GetState() != sessionv1.GitState_GIT_STATE_PUSHED {
				continue
			}
			next := e.inspectSessionGitStatusBatch(e.bgCtx, s, nil, nil, batch)
			if !proto.Equal(s.GitStatus, next) {
				patches = append(patches, gitPatch{sessionID: s.SessionId, gitStatus: next})
			}
		}
		if len(patches) == 0 || e.bgCtx.Err() != nil {
			return
		}
		var changed []*sessionv1.Session
		_, _ = e.st.Mutate(func(tx *store.Tx) error {
			for _, pt := range patches {
				cur, gErr := tx.GetSession(pt.sessionID)
				if gErr != nil || cur.ActiveRunId != "" {
					continue
				}
				merged := pt.gitStatus
				if curGS := cur.GetGitStatus(); curGS != nil && !IsGroupSession(cur) {
					if curPRs := trackedPullRequestsFromStatus(curGS); len(curPRs) > 0 {
						combined := combineTrackedPullRequests(curPRs, trackedPullRequestsFromStatus(merged))
						merged = mergePRsIntoGitStatus(merged, combined, cmp.Or(cur.GetWorkspaceStrategy().GetBranch(), cur.Branch))
					}
				}
				if proto.Equal(cur.GitStatus, merged) {
					continue
				}
				cur.GitStatus = merged
				if pErr := tx.PutSessionPreserveUpdatedAt(cur); pErr != nil {
					return pErr
				}
				changed = append(changed, proto.Clone(cur).(*sessionv1.Session))
			}
			return nil
		})
		if len(changed) > 0 {
			e.notifyOutOfBandSessionChanges(changed)
		}
	}()
	return done
}

func (e *Engine) maybeTriggerGitHubPRSync(candidates []*sessionv1.Session) {
	_ = e.startGitHubPRSync(candidates, false)
}

func (e *Engine) startGitHubPRSync(candidates []*sessionv1.Session, force bool) []<-chan struct{} {
	if e.gh == nil || len(candidates) == 0 || e.bgCtx.Err() != nil {
		return nil
	}
	var pending []*sessionv1.Session
	var waits []<-chan struct{}
	waitSeen := make(map[<-chan struct{}]bool)
	var batchDone chan struct{}

	e.gitSyncMu.Lock()
	for _, s := range candidates {
		if s == nil || s.ActiveRunId != "" || store.SideOf(s) != "" {
			continue
		}
		if waitCh := e.prSyncInFlight[s.SessionId]; waitCh != nil {
			if !waitSeen[waitCh] {
				waitSeen[waitCh] = true
				waits = append(waits, waitCh)
			}
			continue
		}
		gs := s.GetGitStatus()
		if gs == nil {
			continue
		}
		if prSyncWantedFor(gs, force) || IsGroupSession(s) && slices.ContainsFunc(gs.Members, func(m *sessionv1.MemberGitStatus) bool { return prSyncWantedFor(m.Status, force) }) {
			if batchDone == nil {
				batchDone = make(chan struct{})
				waits = append(waits, batchDone)
			}
			e.prSyncInFlight[s.SessionId] = batchDone
			pending = append(pending, proto.Clone(s).(*sessionv1.Session))
		}
	}
	e.gitSyncMu.Unlock()
	if len(pending) == 0 {
		return waits
	}

	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer func() {
			e.gitSyncMu.Lock()
			for _, s := range pending {
				if e.prSyncInFlight[s.SessionId] == batchDone {
					delete(e.prSyncInFlight, s.SessionId)
				}
			}
			e.gitSyncMu.Unlock()
			close(batchDone)
		}()
		syncCtx, cancel := context.WithTimeout(e.bgCtx, 10*time.Second)
		defer cancel()

		knownHosts := e.gh.KnownHosts()
		repoByProject := make(map[string]vcs.GitHubRepo)
		hasRepoByProject := make(map[string]bool)
		var lookups []vcs.PRLookup

		for _, s := range pending {
			if IsGroupSession(s) {
				lookups = append(lookups, e.memberPRLookupsWithForce(syncCtx, s, knownHosts, force)...)
				continue
			}
			gs := s.GetGitStatus()
			prs := trackedPullRequestsFromStatus(gs)
			for i, pr := range prs {
				if !force && (pr.State == sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED ||
					pr.State == sessionv1.PullRequestState_PULL_REQUEST_STATE_CLOSED) {
					continue
				}
				if ref, ok := vcs.ParseGitHubPRURL(pr.Url); ok && isAllowedPRHost(ref.Repo.Host, knownHosts) {
					lookups = append(lookups, vcs.PRLookup{
						Key:    fmt.Sprintf("%s\x01pr:%d", s.SessionId, i),
						Repo:   ref.Repo,
						Number: ref.Number,
					})
				}
			}
			br := gs.GetBranch()
			if br == "" || br == gs.GetTargetRef() || (len(prs) > 0 && (gs.GetState() != sessionv1.GitState_GIT_STATE_PUSHED || hasPRForBranch(prs, br))) {
				continue
			}
			repo, seen := repoByProject[s.ProjectId]
			ok := hasRepoByProject[s.ProjectId]
			if !seen {
				if ws, wErr := e.st.Workspace(s.ProjectId); wErr == nil && ws.Path != "" {
					repo, ok = vcs.OriginGitHubRepo(syncCtx, ws.Path, knownHosts)
				}
				repoByProject[s.ProjectId] = repo
				hasRepoByProject[s.ProjectId] = ok
			}
			if ok {
				lookups = append(lookups, vcs.PRLookup{
					Key:    s.SessionId + "\x01br",
					Repo:   repo,
					Branch: br,
				})
			}
		}
		if len(lookups) == 0 || e.bgCtx.Err() != nil {
			return
		}

		results := e.gh.QueryBatchOptions(syncCtx, lookups, force)
		if len(results) == 0 || e.bgCtx.Err() != nil {
			return
		}
		var sessionOrder []string
		sessionResults := map[string][]vcs.PRInfo{}
		var memberOrder []string
		memberResults := map[string]map[string][]vcs.PRInfo{}
		for _, lk := range lookups {
			info, ok := results[lk.Key]
			if !ok {
				continue
			}
			baseKey, _, _ := strings.Cut(lk.Key, "\x01")
			if sid, pid, isMember := strings.Cut(baseKey, memberPRKeySep); isMember {
				if memberResults[sid] == nil {
					memberResults[sid] = map[string][]vcs.PRInfo{}
					memberOrder = append(memberOrder, sid)
				}
				memberResults[sid][pid] = append(memberResults[sid][pid], info)
				continue
			}
			if _, seen := sessionResults[baseKey]; !seen {
				sessionOrder = append(sessionOrder, baseKey)
			}
			sessionResults[baseKey] = append(sessionResults[baseKey], info)
		}

		type adoptCandidate struct {
			headRef string
			baseRef string
		}
		adoptHeadBranches := map[string]adoptCandidate{}
		for _, sid := range sessionOrder {
			infos := sessionResults[sid]
			var activeInfo *vcs.PRInfo
			for i := range infos {
				inf := &infos[i]
				if (inf.State == sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN ||
					inf.State == sessionv1.PullRequestState_PULL_REQUEST_STATE_DRAFT) &&
					inf.HeadRefName != "" && inf.BaseRefName != "" && inf.HeadRefName != inf.BaseRefName {
					activeInfo = inf
				}
			}
			if activeInfo == nil {
				continue
			}
			sSnap, sErr := e.st.Session(sid)
			if sErr != nil || sSnap.GetWorkspaceStrategy().GetMode() != identityv1.Workspace_WORKSPACE_IN_PLACE ||
				sSnap.GetWorkspaceStrategy().GetBranch() != activeInfo.BaseRefName {
				continue
			}
			if prevRepo := sSnap.GetGitStatus().GetRepoUrl(); prevRepo != "" {
				if ref, ok := vcs.ParseGitHubPRURL(activeInfo.URL); ok && ref.Repo.WebURL() != "" && !strings.EqualFold(prevRepo, ref.Repo.WebURL()) {
					continue
				}
			}
			ws, wErr := e.st.Workspace(sSnap.ProjectId)
			if wErr == nil && vcs.HasLocalBranch(syncCtx, ws.Path, activeInfo.HeadRefName) {
				adoptHeadBranches[sid] = adoptCandidate{headRef: activeInfo.HeadRefName, baseRef: activeInfo.BaseRefName}
			}
		}

		var changed []*sessionv1.Session
		_, _ = e.st.Mutate(func(tx *store.Tx) error {
			for _, sid := range sessionOrder {
				infos := sessionResults[sid]
				cur, gErr := tx.GetSession(sid)
				if gErr != nil || cur.ActiveRunId != "" {
					continue
				}
				prs := trackedPullRequestsFromStatus(cur.GitStatus)
				for _, info := range infos {
					prs = upsertPRInfo(prs, info)
				}
				stratBranch := cmp.Or(cur.GetWorkspaceStrategy().GetBranch(), cur.Branch)
				next := mergePRsIntoGitStatus(cur.GitStatus, prs, stratBranch)
				adopt := adoptHeadBranches[sid]
				branchUpdated := adopt.headRef != "" &&
					cur.GetWorkspaceStrategy().GetMode() == identityv1.Workspace_WORKSPACE_IN_PLACE &&
					cur.GetWorkspaceStrategy().GetBranch() == adopt.baseRef &&
					next.GetState() != sessionv1.GitState_GIT_STATE_DIRTY &&
					next.GetState() != sessionv1.GitState_GIT_STATE_UNPUSHED
				if proto.Equal(cur.GitStatus, next) && !branchUpdated {
					continue
				}
				cur.GitStatus = next
				if branchUpdated {
					cur.WorkspaceStrategy.Branch = adopt.headRef
					syncSessionSummary(cur)
				}
				if pErr := tx.PutSessionPreserveUpdatedAt(cur); pErr != nil {
					return pErr
				}
				changed = append(changed, proto.Clone(cur).(*sessionv1.Session))
			}
			for _, sid := range memberOrder {
				infos := memberResults[sid]
				cur, gErr := tx.GetSession(sid)
				if gErr != nil || cur.ActiveRunId != "" || cur.GitStatus == nil {
					continue
				}
				next := applyMemberPRBatches(cur.GitStatus, infos)
				if proto.Equal(cur.GitStatus, next) {
					continue
				}
				cur.GitStatus = next
				if pErr := tx.PutSessionPreserveUpdatedAt(cur); pErr != nil {
					return pErr
				}
				changed = append(changed, proto.Clone(cur).(*sessionv1.Session))
			}
			return nil
		})
		if len(changed) > 0 {
			e.notifyOutOfBandSessionChanges(changed)
		}
	}()
	return waits
}

// prSyncWantedFor says whether a Git status has a pull request to follow: one known and still
// non-terminal (or forced), or a pushed branch that may have one.
func prSyncWantedFor(gs *sessionv1.GitStatus, force bool) bool {
	if gs == nil {
		return false
	}
	prs := trackedPullRequestsFromStatus(gs)
	if len(prs) > 0 {
		if force {
			return true
		}
		for _, p := range prs {
			if p.State != sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED &&
				p.State != sessionv1.PullRequestState_PULL_REQUEST_STATE_CLOSED {
				return true
			}
		}
		return gs.GetState() == sessionv1.GitState_GIT_STATE_PUSHED &&
			gs.GetBranch() != "" &&
			gs.GetBranch() != gs.GetTargetRef() &&
			!hasPRForBranch(prs, gs.GetBranch())
	}
	return gs.GetState() == sessionv1.GitState_GIT_STATE_PUSHED && gs.GetBranch() != "" && gs.GetBranch() != gs.GetTargetRef()
}

func waitSyncChannels(ctx context.Context, chs []<-chan struct{}) {
	for _, ch := range chs {
		if ch == nil {
			continue
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return
		}
	}
}

func isAllowedPRHost(host string, knownHosts map[string]bool) bool {
	return host == "github.com" || knownHosts[host] || strings.HasPrefix(host, "github.") || strings.Contains(host, ".github.")
}

const maxResolvePullRequestsBatch = 32

func (e *Engine) ResolvePullRequests(ctx context.Context, p *Principal, req *sessionv1.ResolvePullRequestsRequest) (*sessionv1.ResolvePullRequestsResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if err := denyPersonPrincipal(p); err != nil {
		return nil, err
	}
	if e.gh == nil {
		return &sessionv1.ResolvePullRequestsResponse{}, nil
	}
	knownHosts := e.gh.KnownHosts()
	hostList := make([]string, 0, len(knownHosts))
	for h, ok := range knownHosts {
		if ok && h != "" {
			hostList = append(hostList, h)
		}
	}
	slices.Sort(hostList)
	if len(req.GetRefs()) == 0 {
		return &sessionv1.ResolvePullRequestsResponse{KnownHosts: hostList}, nil
	}

	limit := min(len(req.Refs), maxResolvePullRequestsBatch)
	lookups := make([]vcs.PRLookup, 0, limit)
	type indexedRef struct {
		host   string
		owner  string
		repo   string
		number uint32
		key    string
	}
	validRefs := make([]indexedRef, 0, limit)
	seen := make(map[string]bool, limit)

	for i := 0; i < limit; i++ {
		r := req.Refs[i]
		host := strings.ToLower(strings.TrimSpace(r.GetHost()))
		if host == "" {
			host = "github.com"
		}
		owner := strings.TrimSpace(r.GetOwner())
		repo := strings.TrimSuffix(strings.TrimSpace(r.GetRepo()), ".git")
		num := r.GetNumber()
		if owner == "" || repo == "" || num == 0 || !isAllowedPRHost(host, knownHosts) {
			continue
		}
		key := fmt.Sprintf("%s/%s/%s#%d", host, strings.ToLower(owner), strings.ToLower(repo), num)
		if !seen[key] {
			seen[key] = true
			lookups = append(lookups, vcs.PRLookup{
				Key:    key,
				Repo:   vcs.GitHubRepo{Host: host, Owner: owner, Name: repo},
				Number: num,
			})
		}
		validRefs = append(validRefs, indexedRef{
			host:   host,
			owner:  owner,
			repo:   repo,
			number: num,
			key:    key,
		})
	}

	if len(lookups) == 0 {
		return &sessionv1.ResolvePullRequestsResponse{KnownHosts: hostList}, nil
	}

	qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	resolved := e.gh.QueryBatchRich(qCtx, lookups)

	out := make([]*sessionv1.ResolvedPullRequest, 0, len(validRefs))
	emitted := make(map[string]bool, len(validRefs))
	for _, vr := range validRefs {
		if emitted[vr.key] {
			continue
		}
		emitted[vr.key] = true
		if info, ok := resolved[vr.key]; ok {
			out = append(out, &sessionv1.ResolvedPullRequest{
				Host:    vr.host,
				Owner:   vr.owner,
				Repo:    vr.repo,
				Number:  info.Number,
				Url:     info.URL,
				State:   info.State,
				Title:   info.Title,
				BaseRef: info.BaseRefName,
				HeadRef: info.HeadRefName,
				Found:   true,
			})
		} else {
			out = append(out, &sessionv1.ResolvedPullRequest{
				Host:   vr.host,
				Owner:  vr.owner,
				Repo:   vr.repo,
				Number: vr.number,
				Found:  false,
			})
		}
	}
	return &sessionv1.ResolvePullRequestsResponse{
		PullRequests: out,
		KnownHosts:   hostList,
	}, nil
}

func (e *Engine) RefreshGitStatus(ctx context.Context, p *Principal, sessionIDs []string) (*sessionv1.RefreshGitStatusResponse, error) {
	return e.RefreshGitStatusWithOptions(ctx, p, &sessionv1.RefreshGitStatusRequest{SessionIds: sessionIDs})
}

func (e *Engine) RefreshGitStatusWithOptions(ctx context.Context, p *Principal, req *sessionv1.RefreshGitStatusRequest) (*sessionv1.RefreshGitStatusResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if err := denyPersonPrincipal(p); err != nil {
		return nil, err
	}
	var sessionIDs []string
	var syncRemote, force bool
	if req != nil {
		sessionIDs = req.SessionIds
		syncRemote = req.SyncRemote
		force = req.Force
	}
	reloadSessions := func(list []*sessionv1.Session) {
		for i, cur := range list {
			if cur == nil {
				continue
			}
			if fresh, gErr := e.st.Session(cur.SessionId); gErr == nil && p.canViewSession(fresh) {
				list[i] = fresh
			}
		}
	}
	awaitRemote := func(out []*sessionv1.Session, prWaits, remoteWaits []<-chan struct{}) {
		if !syncRemote || (len(prWaits) == 0 && (!force || len(remoteWaits) == 0)) {
			return
		}
		wCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if len(prWaits) > 0 {
			waitSyncChannels(wCtx, prWaits)
			reloadSessions(out)
			if force && wCtx.Err() == nil {
				if extra := e.startGitHubPRSync(out, true); len(extra) > 0 {
					waitSyncChannels(wCtx, extra)
					reloadSessions(out)
				}
			}
		}
		if force && len(remoteWaits) > 0 && wCtx.Err() == nil {
			stillPushed := false
			for _, cur := range out {
				gs := cur.GetGitStatus()
				if gs.GetState() == sessionv1.GitState_GIT_STATE_PUSHED &&
					gs.GetPrState() != sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED &&
					gs.GetPrState() != sessionv1.PullRequestState_PULL_REQUEST_STATE_CLOSED {
					stillPushed = true
					break
				}
			}
			if stillPushed {
				waitSyncChannels(wCtx, remoteWaits)
				reloadSessions(out)
			}
		}
	}

	if len(sessionIDs) == 0 {
		all, err := e.refreshAllSettledGitStatus(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]*sessionv1.Session, 0, len(all))
		for _, s := range all {
			if p.canViewSession(s) {
				out = append(out, proto.Clone(s).(*sessionv1.Session))
			}
		}
		prWaits := e.startGitHubPRSync(out, force)
		awaitRemote(out, prWaits, nil)
		return &sessionv1.RefreshGitStatusResponse{Sessions: out}, nil
	}

	var candidates []*sessionv1.Session
	seen := make(map[string]bool, len(sessionIDs))
	for _, id := range sessionIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		s, err := e.st.Session(id)
		if err == nil && p.canViewSession(s) {
			candidates = append(candidates, s)
		}
		if len(candidates) >= 64 {
			break
		}
	}
	if len(candidates) == 0 {
		return &sessionv1.RefreshGitStatusResponse{}, nil
	}
	out, err := e.refreshGitStatusCandidates(ctx, candidates)
	if err != nil {
		return nil, err
	}
	prWaits := e.startGitHubPRSync(out, force)
	var remoteWaits []<-chan struct{}
	if len(sessionIDs) <= 20 || force {
		seenProj := make(map[string]bool)
		for _, cur := range out {
			if cur.GetGitStatus().GetState() == sessionv1.GitState_GIT_STATE_PUSHED && !seenProj[cur.ProjectId] {
				seenProj[cur.ProjectId] = true
				if ch := e.startRemoteGitSync(cur.ProjectId, force); ch != nil {
					remoteWaits = append(remoteWaits, ch)
				}
			}
		}
	}
	awaitRemote(out, prWaits, remoteWaits)
	return &sessionv1.RefreshGitStatusResponse{Sessions: out}, nil
}

func (e *Engine) refreshAllSettledGitStatus(ctx context.Context) ([]*sessionv1.Session, error) {
	e.gitSyncMu.Lock()
	if call := e.gitRefreshFlight; call != nil {
		e.gitSyncMu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return nil, call.err
			}
			all, err := e.st.ListSessions("", false, 30)
			if err != nil {
				return nil, err
			}
			out := make([]*sessionv1.Session, 0, len(all))
			for _, s := range all {
				if s.ActiveRunId == "" {
					out = append(out, s)
				}
			}
			return out, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &gitRefreshCall{done: make(chan struct{})}
	e.gitRefreshFlight = call
	e.gitSyncMu.Unlock()

	var updated []*sessionv1.Session
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		var runErr error
		defer func() {
			call.err = runErr
			e.gitSyncMu.Lock()
			if e.gitRefreshFlight == call {
				e.gitRefreshFlight = nil
			}
			e.gitSyncMu.Unlock()
			close(call.done)
		}()

		fCtx, cancel := context.WithTimeout(e.bgCtx, 10*time.Second)
		defer cancel()

		all, err := e.st.ListSessions("", false, 30)
		if err != nil {
			runErr = err
			return
		}
		var candidates []*sessionv1.Session
		for _, s := range all {
			if s.ActiveRunId == "" {
				candidates = append(candidates, s)
			}
		}
		if len(candidates) == 0 {
			return
		}
		updated, runErr = e.refreshGitStatusCandidates(fCtx, candidates)
	}()

	select {
	case <-call.done:
		return updated, call.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (e *Engine) refreshGitStatusCandidates(ctx context.Context, candidates []*sessionv1.Session) ([]*sessionv1.Session, error) {
	batch := vcs.NewBatchCache()
	computed := make([]*sessionv1.GitStatus, len(candidates))
	inspected := make([]bool, len(candidates))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, s := range candidates {
		if s.ActiveRunId != "" {
			continue
		}
		i, s := i, s
		wg.Go(func() {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			computed[i] = e.inspectSessionGitStatusBatch(ctx, s, nil, nil, batch)
			inspected[i] = true
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	type gitPatch struct {
		sessionID string
		gitStatus *sessionv1.GitStatus
	}
	var patches []gitPatch
	for i, s := range candidates {
		if inspected[i] && !proto.Equal(s.GitStatus, computed[i]) {
			patches = append(patches, gitPatch{sessionID: s.SessionId, gitStatus: computed[i]})
		}
	}

	byID := make(map[string]*sessionv1.Session, len(candidates))
	for _, s := range candidates {
		byID[s.SessionId] = s
	}

	if len(patches) > 0 {
		var changed []*sessionv1.Session
		_, err := e.st.Mutate(func(tx *store.Tx) error {
			for _, pt := range patches {
				cur, gErr := tx.GetSession(pt.sessionID)
				if gErr != nil || cur.ActiveRunId != "" {
					continue
				}
				merged := pt.gitStatus
				if curGS := cur.GetGitStatus(); curGS != nil && !IsGroupSession(cur) {
					if curPRs := trackedPullRequestsFromStatus(curGS); len(curPRs) > 0 {
						combined := combineTrackedPullRequests(curPRs, trackedPullRequestsFromStatus(merged))
						merged = mergePRsIntoGitStatus(merged, combined, cmp.Or(cur.GetWorkspaceStrategy().GetBranch(), cur.Branch))
					}
				}
				if proto.Equal(cur.GitStatus, merged) {
					byID[cur.SessionId] = proto.Clone(cur).(*sessionv1.Session)
					continue
				}
				cur.GitStatus = merged
				if pErr := tx.PutSessionPreserveUpdatedAt(cur); pErr != nil {
					return pErr
				}
				cloned := proto.Clone(cur).(*sessionv1.Session)
				changed = append(changed, cloned)
				byID[cur.SessionId] = cloned
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		e.notifyOutOfBandSessionChanges(changed)
	}

	out := make([]*sessionv1.Session, 0, len(candidates))
	for _, s := range candidates {
		out = append(out, byID[s.SessionId])
	}
	return out, nil
}

func (e *Engine) newSessionID() string {
	if p := SessionPrefix(e.currentMachineID()); p != "" {
		return "s_" + p + "_" + strings.ToLower(ulid.Make().String())
	}
	return newID("s")
}

// Viewers reports who has sessionID open now, by their SubscribeSession
// streams: whether the owner does, on any device, and the owner ids of the
// people it is shared with who do.
func (e *Engine) Viewers(sessionID string) (owner bool, people []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for sub := range e.sessionSubs[sessionID] {
		switch sub.kind {
		case sessionv1.ActorKind_ACTOR_KIND_OWNER:
			owner = true
		case sessionv1.ActorKind_ACTOR_KIND_PERSON:
			if !slices.Contains(people, sub.actorID) {
				people = append(people, sub.actorID)
			}
		}
	}
	return owner, people
}

// Following reports whether actorID currently has an active SubscribeSession stream on sessionID.
func (e *Engine) Following(sessionID, actorID string) bool {
	if actorID == "" {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for sub := range e.sessionSubs[sessionID] {
		if sub.actorID == actorID {
			return true
		}
	}
	return false
}

// InterruptByClient stops active or waiting runs on sessions created by clientID (e.g. when a grant is revoked).
func (e *Engine) InterruptByClient(ctx context.Context, clientID string) {
	if clientID == "" {
		return
	}
	all, err := e.st.ListSessions("", true, 0)
	if err != nil {
		return
	}
	owner := OwnerPrincipal("owner", "Owner")
	for _, s := range all {
		if s.CreatedBy != clientID && s.GetActor().GetId() != clientID {
			continue
		}
		switch s.Status {
		case sessionv1.SessionStatus_SESSION_STATUS_QUEUED,
			sessionv1.SessionStatus_SESSION_STATUS_PREPARING,
			sessionv1.SessionStatus_SESSION_STATUS_RUNNING,
			sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT:
			_, _ = e.InterruptSession(ctx, owner, &sessionv1.InterruptSessionRequest{
				SessionId: s.SessionId,
				HoldQueue: true,
			})
		}
	}
}

// EndPersonWork stops what a person started in a session they may no longer
// work in, made an observer or no longer shared with
// (docs/collaboration-collaborator.md §4.2, D13): their messages waiting for
// the owner are voided, their queued ones removed, and the turn they
// started, if one runs, is interrupted. Other people's work goes on.
func (e *Engine) EndPersonWork(ctx context.Context, sessionID, personID string) {
	if sessionID == "" || personID == "" {
		return
	}
	byPerson := func(a *sessionv1.Actor) bool {
		return a.GetKind() == sessionv1.ActorKind_ACTOR_KIND_PERSON && a.GetId() == personID
	}
	e.voidProposals(sessionID, func(q *sessionv1.MessageProposal) bool { return byPerson(q.GetAuthor()) })
	owner := OwnerPrincipal("owner", "Owner")
	runs, err := e.st.Runs(sessionID)
	if err != nil {
		return
	}
	personRuns := map[string]bool{}
	lastNonSystemByPS := map[string]string{}
	lastNonSystem := ""
	e.mu.Lock()
	origins := maps.Clone(e.runOrigins)
	e.mu.Unlock()
	for _, r := range runs {
		if byPerson(r.GetAuthor()) {
			personRuns[r.RunId] = true
		}
		if r.GetAuthor().GetKind() == sessionv1.ActorKind_ACTOR_KIND_SYSTEM && r.GetAuthor().GetId() == "background" {
			orig := origins[r.RunId]
			for orig != "" && origins[orig] != "" && origins[orig] != orig {
				orig = origins[orig]
			}
			if orig == "" && r.ProviderSessionId != "" {
				orig = lastNonSystemByPS[r.ProviderSessionId]
			}
			if orig == "" {
				orig = lastNonSystem
			}
			if orig != "" && personRuns[orig] {
				personRuns[r.RunId] = true
			}
		} else {
			lastNonSystem = r.RunId
			if r.ProviderSessionId != "" {
				lastNonSystemByPS[r.ProviderSessionId] = r.RunId
			}
		}
	}
	for _, r := range runs {
		if r.Status == sessionv1.RunStatus_RUN_STATUS_QUEUED && byPerson(r.GetAuthor()) {
			_, _ = e.ManageQueue(ctx, owner, &sessionv1.ManageQueueRequest{SessionId: sessionID, RunId: r.RunId, Operation: sessionv1.QueueOperation_QUEUE_OPERATION_CANCEL})
		}
	}
	stopPersonTasks := func() {
		tasks, tErr := e.st.BackgroundTasks(sessionID)
		if tErr != nil {
			return
		}
		for _, bt := range tasks {
			if bt.Status == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING && personRuns[bt.RunId] {
				_, _ = e.StopBackgroundTask(ctx, owner, &sessionv1.StopBackgroundTaskRequest{
					SessionId: sessionID,
					TaskId:    bt.TaskId,
				})
			}
		}
	}
	stopPersonTasks()
	sess, err := e.st.Session(sessionID)
	if err != nil || sess.ActiveRunId == "" {
		return
	}
	if active, err := e.st.Run(sess.ActiveRunId); err == nil && (byPerson(active.GetAuthor()) || personRuns[active.RunId]) {
		_, _ = e.InterruptSession(ctx, owner, &sessionv1.InterruptSessionRequest{SessionId: sessionID, RunId: active.RunId})
		stopPersonTasks()
	}
}

// noteLiveLocked keeps the texts being typed out, as ev changes them.
func (e *Engine) noteLiveLocked(ev *sessionv1.SessionEvent) {
	live := e.live[ev.SessionId]
	switch it := ev.Item; {
	case it != nil && it.Streaming:
		if live == nil {
			live = map[string]*liveItem{}
			e.live[ev.SessionId] = live
		}
		l := &liveItem{item: it}
		l.text.WriteString(it.Text)
		live[it.ItemId] = l
	case it != nil:
		delete(live, it.ItemId)
	case ev.TextDelta != "":
		if l := live[ev.TargetItemId]; l != nil {
			l.text.WriteString(ev.TextDelta)
		}
	}
	switch ev.Type {
	case "run.completed", "run.failed", "run.interrupted":
		maps.DeleteFunc(live, func(_ string, l *liveItem) bool { return l.item.RunId == ev.Run.GetRunId() })
	}
	if len(live) == 0 {
		delete(e.live, ev.SessionId)
	}
}

// liveItemsLocked returns the session's items being typed out, each with
// its text so far.
func (e *Engine) liveItemsLocked(sessionID string) map[string]*sessionv1.TurnItem {
	out := map[string]*sessionv1.TurnItem{}
	for id, l := range e.live[sessionID] {
		it := proto.CloneOf(l.item)
		it.Text = l.text.String()
		out[id] = it
	}
	return out
}

func (e *Engine) publish(events []*sessionv1.SessionEvent, deletedSessionIDs []string) {
	if len(events) == 0 && len(deletedSessionIDs) == 0 {
		return
	}
	var updatedSessions []*sessionv1.Session
	seenSession := map[string]bool{}
	for _, ev := range events {
		e.mu.Lock()
		e.noteLiveLocked(ev)
		subs := e.sessionSubs[ev.SessionId]
		for sub := range subs {
			select {
			case sub.ch <- ev:
			default:
				if ev.Seq != 0 || ev.TextDelta != "" {
					if ev.Seq > sub.dropped.Load() {
						sub.dropped.Store(ev.Seq)
					}
					select {
					case sub.lag <- struct{}{}:
					default:
					}
				}
			}
		}
		e.mu.Unlock()

		var sess *sessionv1.Session
		skipSessionWake := ev.Seq == 0 || (ev.Session == nil && (ev.Type == "item.delta" ||
			(ev.Type == "item.updated" && ev.Run == nil && ev.Item.GetKind() == sessionv1.TurnItemKind_TURN_ITEM_KIND_REASONING && ev.Item.GetStreaming())))
		if ev.Session != nil {
			sess = ev.Session
		} else if !skipSessionWake {
			if s, err := e.st.Session(ev.SessionId); err == nil {
				sess = s
			}
		}
		// A side chat is told of on its session, and to whoever has it open: no list, notice
		// or count has it (docs/side-chat.md §4.3).
		if store.SideOf(sess) != "" {
			continue
		}
		if sess != nil && !seenSession[ev.SessionId] {
			seenSession[ev.SessionId] = true
			updatedSessions = append(updatedSessions, sess)
		}
		if sess != nil {
			if e.cfg.OnNotice != nil && (ev.Type == "session.created" || ev.Type == "request.created" || ev.Type == "request.resolved" || ev.Type == "run.failed" || ev.Type == "run.completed" || ev.Type == "session.recovered") {
				e.cfg.OnNotice(sess, ev)
			}
			if e.cfg.OnWork != nil && (ev.Type == "session.created" || ev.Type == "run.started" || ((ev.Type == "item.updated" || ev.Type == "queue.updated") && ev.Run != nil) || ev.Type == "request.created" || ev.Type == "request.resolved" || ev.Type == "run.failed" || ev.Type == "run.completed" || ev.Type == "run.interrupted" || ev.Type == "session.updated" || ev.Type == "session.recovered") {
				e.cfg.OnWork(sess, ev.Run, ev)
			}
		}
	}

	if e.cfg.OnSessionChanged != nil {
		for _, s := range updatedSessions {
			e.cfg.OnSessionChanged(s)
		}
	}
	if e.cfg.OnSessionDeleted != nil {
		for _, id := range deletedSessionIDs {
			e.cfg.OnSessionDeleted(id)
		}
	}

	if len(updatedSessions) > 0 || len(deletedSessionIDs) > 0 {
		e.notifyInPlace()
		e.mu.Lock()
		for sub := range e.shellSubs {
			var filtered []*sessionv1.Session
			for _, s := range updatedSessions {
				if sub.includeArchived || s.Status != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
					filtered = append(filtered, s)
				}
			}
			if len(filtered) == 0 && len(deletedSessionIDs) == 0 {
				continue
			}
			msg := &sessionv1.WatchSessionsResponse{
				Sessions:          filtered,
				DeletedSessionIds: deletedSessionIDs,
			}
			select {
			case sub.ch <- msg:
			default:
			}
		}
		e.mu.Unlock()
	}
}

// ---------------------------------------------------------------------------
// Provider Catalog Operations

func (e *Engine) ListProviders(ctx context.Context, p *Principal, projectID string, refresh bool) (*sessionv1.ListProvidersResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if err := denyPersonPrincipal(p); err != nil {
		return nil, err
	}
	var workdir string
	if projectID != "" && p.allowsProject(projectID) {
		if ws, err := e.st.Workspace(projectID); err == nil {
			workdir = ws.Path
		}
	}
	cfgs, err := e.st.ProviderInstances()
	if err != nil {
		return nil, err
	}
	var allowed []*sessionv1.ProviderInstanceConfig
	for _, cfg := range cfgs {
		if !cfg.Enabled {
			continue
		}
		if !p.allowsAgent(cfg.InstanceId, cfg.Driver, cfg.AcpFlavor) {
			continue
		}
		if cfg.Driver == "her" && p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER {
			continue
		}
		allowed = append(allowed, cfg)
	}
	out := make([]*sessionv1.ProviderInstance, len(allowed))
	if len(allowed) == 1 {
		out[0] = e.cat.ResolveInstance(ctx, allowed[0], workdir, refresh)
	} else if len(allowed) > 1 {
		sem := make(chan struct{}, 6)
		var wg sync.WaitGroup
		for i, cfg := range allowed {
			i, cfg := i, cfg
			wg.Go(func() {
				sem <- struct{}{}
				defer func() { <-sem }()
				out[i] = e.cat.ResolveInstance(ctx, cfg, workdir, refresh)
			})
		}
		wg.Wait()
	}
	return &sessionv1.ListProvidersResponse{
		Providers:      out,
		MaxRuntimeMode: policy.EffectiveCeiling(e.machineMax(), p.GrantCeiling),
	}, nil
}

// InvalidateCatalog clears cached provider snapshots so the next ListProviders
// probes fresh authentication and model state.
func (e *Engine) InvalidateCatalog() {
	if e != nil && e.cat != nil {
		e.cat.Invalidate()
	}
}

func (e *Engine) UpsertProviderInstance(ctx context.Context, p *Principal, cfg *sessionv1.ProviderInstanceConfig) (*sessionv1.ProviderInstance, error) {
	if err := denyPersonPrincipal(p); err != nil {
		return nil, err
	}
	if p == nil || !p.CanManageProvider {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only the owner may configure provider instances"))
	}
	if cfg == nil || strings.TrimSpace(cfg.InstanceId) == "" || strings.TrimSpace(cfg.Driver) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("instance_id and driver are required"))
	}
	if e.cat.Driver(cfg.Driver) == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unknown provider driver %q", cfg.Driver))
	}
	// Preserve existing secret env values when caller sends redacted placeholder "••••••••".
	existing, _ := e.st.ProviderInstances()
	for _, old := range existing {
		if old.InstanceId == cfg.InstanceId && len(old.Env) > 0 {
			if cfg.Env == nil {
				cfg.Env = map[string]string{}
			}
			for k, v := range cfg.Env {
				if v == "••••••••" {
					if prevVal, ok := old.Env[k]; ok {
						cfg.Env[k] = prevVal
					}
				}
			}
		}
	}
	if _, err := e.st.Mutate(func(tx *store.Tx) error {
		return tx.PutProviderInstance(cfg)
	}); err != nil {
		return nil, err
	}
	return e.cat.ResolveInstance(ctx, cfg, "", true), nil
}

func (e *Engine) RemoveProviderInstance(_ context.Context, p *Principal, instanceID string) error {
	if err := denyPersonPrincipal(p); err != nil {
		return err
	}
	if p == nil || !p.CanManageProvider {
		return connect.NewError(connect.CodePermissionDenied, errors.New("only the owner may remove provider instances"))
	}
	_, err := e.st.Mutate(func(tx *store.Tx) error {
		return tx.DeleteProviderInstance(instanceID)
	})
	return err
}

// SetProviderEnabled toggles whether a configured provider instance may be used
// and invalidates its cached catalog snapshot.
func (e *Engine) SetProviderEnabled(instanceID string, enabled bool) error {
	cfgs, err := e.st.ProviderInstances()
	if err != nil {
		return err
	}
	var target *sessionv1.ProviderInstanceConfig
	for _, c := range cfgs {
		if c.InstanceId == instanceID {
			target = proto.Clone(c).(*sessionv1.ProviderInstanceConfig)
			break
		}
	}
	if target == nil || target.Enabled == enabled {
		return nil
	}
	target.Enabled = enabled
	if _, err := e.st.Mutate(func(tx *store.Tx) error {
		return tx.PutProviderInstance(target)
	}); err != nil {
		return err
	}
	e.cat.Invalidate(instanceID)
	return nil
}

func (e *Engine) resolveInstanceConfig(p *Principal, projectID, instanceID string) (*sessionv1.ProviderInstanceConfig, runtime.Driver, error) {
	cfgs, err := e.st.ProviderInstances()
	if err != nil {
		return nil, nil, err
	}
	var chosen *sessionv1.ProviderInstanceConfig
	if instanceID != "" {
		for _, c := range cfgs {
			if c.InstanceId == instanceID {
				chosen = c
				break
			}
		}
	} else {
		var preferred []string
		if e.cfg.DefaultAgent != nil {
			if da := strings.TrimSpace(e.cfg.DefaultAgent(projectID)); da != "" {
				preferred = append(preferred, da)
			}
		}
		preferred = append(preferred, "scripted", "fake", "claude", "codex", "gemini", "antigravity", "cursor", "opencode")
		usable := func(c *sessionv1.ProviderInstanceConfig) bool {
			return c.Enabled && e.cat.Driver(c.Driver) != nil &&
				(p == nil || p.allowsAgent(c.InstanceId, c.Driver, c.AcpFlavor)) &&
				e.projectAllowsInstance(projectID, c.InstanceId) == nil
		}
		ready := func(id string) bool {
			return e.cfg.AgentReady == nil || e.cfg.AgentReady(id)
		}
		pick := func(requireReady bool) *sessionv1.ProviderInstanceConfig {
			for _, want := range preferred {
				for _, c := range cfgs {
					if c.InstanceId == want && usable(c) && (!requireReady || ready(c.InstanceId)) {
						return c
					}
				}
			}
			for _, c := range cfgs {
				if usable(c) && (!requireReady || ready(c.InstanceId)) {
					return c
				}
			}
			return nil
		}
		chosen = pick(true)
		if chosen == nil && e.cfg.AgentReady != nil {
			chosen = pick(false)
		}
	}
	if chosen == nil {
		if instanceID == "" {
			return nil, nil, connect.NewError(connect.CodePermissionDenied, errors.New("no permitted provider instance available"))
		}
		return nil, nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("provider instance %q is not configured", instanceID))
	}
	if !chosen.Enabled {
		return nil, nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("provider instance %q is disabled", chosen.InstanceId))
	}
	drv := e.cat.Driver(chosen.Driver)
	if drv == nil {
		return nil, nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("driver %q is unavailable", chosen.Driver))
	}
	return chosen, drv, nil
}

// principalAllowsInstance reports whether p may run turns on the configured
// provider instance instanceID (owner and Her are always allowed).
func (e *Engine) principalAllowsInstance(p *Principal, instanceID string) bool {
	cfgs, _ := e.st.ProviderInstances()
	for _, c := range cfgs {
		if c.InstanceId == instanceID {
			return p.allowsAgent(c.InstanceId, c.Driver, c.AcpFlavor)
		}
	}
	return p.allowsAgent(instanceID, "", "")
}

// projectAllowsInstance checks that the project is set up for the provider
// instance (the machine's Project.agents): by instance id, driver or ACP
// flavour. It holds for the owner too: it is the project's own setting, not a grant's.
// SessionAgentModels is the agents a message in session sessionID may name,
// enabled, installed and allowed in its project, and their models, without
// accounts, paths or settings: what a collaborator picks from
// (docs/collaboration-collaborator.md §5.4).
func (e *Engine) SessionAgentModels(ctx context.Context, sessionID string) ([]*machinev1.SessionAgentModels, error) {
	sess, err := e.st.Session(sessionID)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	providers, err := e.ListProviders(ctx, OwnerPrincipal("owner", "Owner"), sess.ProjectId, false)
	if err != nil {
		return nil, err
	}
	var out []*machinev1.SessionAgentModels
	for _, pi := range providers.Providers {
		if pi.Driver == "her" || pi.InstanceId == "her" {
			continue
		}
		if !pi.Enabled || !pi.Installed || e.projectAllowsInstance(sess.ProjectId, pi.InstanceId) != nil {
			continue
		}
		out = append(out, &machinev1.SessionAgentModels{
			InstanceId: pi.InstanceId, Driver: pi.Driver, AcpFlavor: pi.AcpFlavor, DisplayName: pi.DisplayName, Models: pi.Models,
		})
	}
	return out, nil
}

func (e *Engine) projectAllowsInstance(projectID, instanceID string) error {
	if projectID == "" {
		return nil
	}
	ws, err := e.st.Workspace(projectID)
	if err != nil || len(ws.Agents) == 0 {
		return nil
	}
	ok := slices.Contains(ws.Agents, instanceID)
	cfgs, _ := e.st.ProviderInstances()
	for _, c := range cfgs {
		if c.InstanceId == instanceID {
			ok = ok || slices.Contains(ws.Agents, c.Driver) || (c.AcpFlavor != "" && slices.Contains(ws.Agents, c.AcpFlavor))
		}
	}
	if !ok {
		return connect.NewError(connect.CodePermissionDenied, fmt.Errorf("project %q is not set up for %q (it is for: %s)", projectID, instanceID, strings.Join(ws.Agents, ", ")))
	}
	return nil
}

// ---------------------------------------------------------------------------
// Session Start & Dispatch

func checkProviderInteractionMode(cfg *sessionv1.ProviderInstanceConfig, mode sessionv1.InteractionMode) error {
	if mode == sessionv1.InteractionMode_INTERACTION_MODE_PLAN && cfg.GetDriver() == "acp" && cmp.Or(cfg.GetAcpFlavor(), cfg.GetInstanceId()) == "qwenpaw" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("QwenPaw does not support plan mode"))
	}
	return nil
}

// isSubagent: the session is a sub-agent of its parent, which titles it; work Her sent is not one.
func isSubagent(req *sessionv1.StartSessionRequest) bool {
	return req.ParentSessionId != "" && req.ParentRelationship != "her"
}

// completeSelection fills in a new session's model selection: the instance, and the model and
// options the owner set for it, else its default.
func (e *Engine) completeSelection(ctx context.Context, instCfg *sessionv1.ProviderInstanceConfig, dir string, sel *sessionv1.ModelSelection) (*sessionv1.ModelSelection, error) {
	if sel.InstanceId == "" {
		sel.InstanceId = instCfg.InstanceId
	}
	if e.cfg.ResolveSelection != nil {
		return e.cfg.ResolveSelection(sel.InstanceId, sel)
	}
	if sel.Model == "" {
		resolvedInst := e.cat.ResolveInstance(ctx, instCfg, dir, false)
		def := catalog.DefaultSelection(resolvedInst)
		sel.Model = def.Model
		if len(sel.Options) == 0 {
			sel.Options = def.Options
		}
	}
	return sel, nil
}

func (e *Engine) StartSession(ctx context.Context, p *Principal, req *sessionv1.StartSessionRequest) (*sessionv1.StartSessionResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if err := denyPersonPrincipal(p); err != nil {
		return nil, err
	}
	if e.cfg.IsPaused != nil && e.cfg.IsPaused() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("machine is paused"))
	}
	projectID := strings.TrimSpace(req.ProjectId)
	if projectID == "" {
		projectID = ScratchProjectID
	}
	if !p.allowsProject(projectID) {
		return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("grant does not permit project %q", projectID))
	}
	tl := runtime.NewTimeline(time.Now())
	rKey := receiptKey(p, req.CommandId)
	var cached sessionv1.StartSessionResponse
	defer e.lockCommand(rKey)()
	if ok, err := e.st.GetReceipt(rKey, "StartSession", &cached); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	} else if ok {
		return &cached, nil
	}
	if err := e.checkAttachments(ctx, p, "", req.Attachments); err != nil {
		return nil, err
	}
	ws, err := e.st.Workspace(projectID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("project %q not found on machine", projectID))
	}
	if err != nil {
		return nil, err
	}

	sel := proto.Clone(req.ModelSelection).(*sessionv1.ModelSelection)
	if sel == nil {
		sel = &sessionv1.ModelSelection{}
	}
	instCfg, _, err := e.resolveInstanceConfig(p, projectID, sel.InstanceId)
	if err != nil {
		return nil, err
	}
	if !p.allowsAgent(instCfg.InstanceId, instCfg.Driver, instCfg.AcpFlavor) {
		return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("grant does not permit provider %q", instCfg.InstanceId))
	}
	// Only Her (or the owner) says that work is Her's, sent from a conversation of the owner's with her.
	if req.ParentRelationship == "her" && p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_HER && p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only Her sends work from her conversations"))
	}
	// A conversation with Her is the owner's own (docs/her-conversations.md): no agent opens one.
	if instCfg.Driver == "her" && p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only the owner talks with Her"))
	}
	if err := e.projectAllowsInstance(projectID, instCfg.InstanceId); err != nil {
		return nil, err
	}
	if err := checkProviderInteractionMode(instCfg, req.InteractionMode); err != nil {
		return nil, err
	}
	// A project group's sessions take a worktree of each member they work in, or work in the
	// group's root folder in place (docs/project-groups.md §4.3, §4.7). Members a request's
	// strategy names are not taken from it: member_project_ids says which.
	var groupWS *sessionv1.WorkspaceStrategy
	selDir := ws.Path
	if len(ws.Members) > 0 {
		if groupWS, selDir, err = e.groupStrategy(ctx, projectID, ws, req.Workspace, req.MemberProjectIds); err != nil {
			return nil, err
		}
	} else if len(req.MemberProjectIds) > 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("project %q is not a project group: member_project_ids is for a group's session", projectID))
	}
	if sel, err = e.completeSelection(ctx, instCfg, selDir, sel); err != nil {
		return nil, err
	}

	reqRuntimeMode := defaultRuntimeModeFor(p, req.RuntimeMode)
	maxMode := policy.EffectiveCeiling(e.machineMax(), p.GrantCeiling)
	effMode := policy.EffectiveMode(e.machineMax(), p.GrantCeiling, reqRuntimeMode)

	imode := req.InteractionMode
	if imode == sessionv1.InteractionMode_INTERACTION_MODE_UNSPECIFIED {
		imode = sessionv1.InteractionMode_INTERACTION_MODE_CODE
	}

	wsStrategy := proto.Clone(req.Workspace).(*sessionv1.WorkspaceStrategy)
	if wsStrategy == nil {
		wsStrategy = &sessionv1.WorkspaceStrategy{}
	}
	wsStrategy.Members = nil
	if groupWS != nil {
		wsStrategy = groupWS
	} else if wsStrategy.Mode == identityv1.Workspace_WORKSPACE_UNSPECIFIED {
		if wsStrategy.BaseRef != "" && vcs.IsGitRepo(ctx, ws.Path) {
			wsStrategy.Mode = identityv1.Workspace_WORKSPACE_WORKTREE
		} else {
			wsStrategy.Mode = identityv1.Workspace(ws.WorkspaceMode)
			if wsStrategy.Mode == identityv1.Workspace_WORKSPACE_UNSPECIFIED {
				if vcs.IsGitRepo(ctx, ws.Path) {
					wsStrategy.Mode = identityv1.Workspace_WORKSPACE_WORKTREE
				} else {
					wsStrategy.Mode = identityv1.Workspace_WORKSPACE_IN_PLACE
				}
			}
		}
	}
	if groupWS == nil && wsStrategy.Mode == identityv1.Workspace_WORKSPACE_WORKTREE && !vcs.IsGitRepo(ctx, ws.Path) {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("project %q is not a git repository; it works in_place only", projectID))
	}
	if wsStrategy.Mode == identityv1.Workspace_WORKSPACE_IN_PLACE && req.GetWorkspace().GetBaseRef() != "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("an in-place session takes no base_ref"))
	}
	if wsStrategy.Mode == identityv1.Workspace_WORKSPACE_WORKTREE && wsStrategy.BaseRef == "" {
		wsStrategy.BaseRef = ws.DefaultBaseRef
	}

	sessionID := e.newSessionID()
	hasInitial := strings.TrimSpace(req.InitialPrompt) != "" || len(req.Attachments) > 0
	titleLocale := runtime.ResolveLocale(req.Locale)
	title := runtime.CleanTitle(req.Title)
	titleRenamed := title != ""
	var (
		titleState      = sessionv1.TitleState_TITLE_STATE_LOCKED
		titleGenerating bool
		titleSeq        uint64 = 1
	)
	if title == "" {
		if !hasInitial {
			title = runtime.LocalizedSeedFallback(titleLocale, "empty", "")
			titleState = sessionv1.TitleState_TITLE_STATE_SEED
			titleSeq = 0
		} else {
			seed, isFinal := runtime.DeriveSeedTitle(req.InitialPrompt, req.Attachments, titleLocale)
			title = seed
			if isSubagent(req) || isFinal || !e.hasTitleGenerator() {
				titleState = sessionv1.TitleState_TITLE_STATE_FINAL
			} else {
				titleState = sessionv1.TitleState_TITLE_STATE_SEED
				titleGenerating = true
			}
		}
	} else if p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER &&
		strings.TrimSpace(req.Locale) != "" &&
		!isSubagent(req) &&
		hasInitial &&
		!runtime.TitleMatchesLocaleScript(title, titleLocale) &&
		e.hasTitleGenerator() {
		// An agent (such as Her) supplied a title in a different language than the
		// client's UI locale: keep it as the 0ms seed and translate/refine in Pass 1.
		titleRenamed = false
		titleState = sessionv1.TitleState_TITLE_STATE_SEED
		titleGenerating = true
	}

	// The folder is set up at the first turn, which says in the conversation how it went
	// (prepareWorkspace): a worktree made, a branch switched to. Here only what needs no git
	// work, so the answer comes at once: a worktree's branch is named, and a switch is
	// refused while another session works in the folder.
	wsStrategy.WorktreePath = ""
	if wsStrategy.Mode == identityv1.Workspace_WORKSPACE_WORKTREE {
		if wsStrategy.Branch == "" {
			wsStrategy.Branch = "hermesh/" + sessionID
		}
	} else if cur := vcs.CurrentBranch(ctx, ws.Path); wsStrategy.Branch == "" {
		wsStrategy.Branch = cur
	} else if busy := e.busyInPlaceSession(projectID, ""); wsStrategy.Branch != cur && busy != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, formatBusyInPlaceError(busy, ws.Path, false))
	}

	status := sessionv1.SessionStatus_SESSION_STATUS_IDLE
	if hasInitial {
		status = sessionv1.SessionStatus_SESSION_STATUS_RUNNING
	}

	lineage := &sessionv1.SessionLineage{Relationship: "root", Controllable: true}
	switch {
	case req.ParentSessionId != "" && req.ParentRelationship == "her":
		// Work Her sent from a conversation of hers, which may be on another machine: the
		// conversation does not control it, and it is titled like any other session.
		lineage = &sessionv1.SessionLineage{ParentSessionId: req.ParentSessionId, Relationship: "her"}
	case req.ParentSessionId != "":
		lineage = &sessionv1.SessionLineage{
			ParentSessionId: req.ParentSessionId,
			Relationship:    "subagent",
			Controllable:    true,
		}
	}

	createdBy := p.Actor.GetId()
	if p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_OWNER {
		createdBy = "owner"
	}

	sess := &sessionv1.Session{
		SessionId:            sessionID,
		MachineId:            e.currentMachineID(),
		ProjectId:            projectID,
		Title:                title,
		TitleRenamed:         titleRenamed,
		TitleLocale:          titleLocale,
		TitleGenerating:      titleGenerating,
		TitleState:           titleState,
		TitleSeq:             titleSeq,
		Status:               status,
		CreatedBy:            createdBy,
		CreatedAs:            strings.TrimSpace(req.Conversation),
		ModelSelection:       sel,
		RuntimeMode:          reqRuntimeMode,
		EffectiveRuntimeMode: effMode,
		MaxRuntimeMode:       maxMode,
		InteractionMode:      imode,
		WorkspaceStrategy:    wsStrategy,
		Actor:                proto.Clone(p.Actor).(*sessionv1.Actor),
		Lineage:              lineage,
		Progress:             &sessionv1.SessionProgress{},
	}

	var initRun *sessionv1.Run
	var res *sessionv1.StartSessionResponse
	tl.Mark("validate")
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		if err := putSessionSynced(tx, sess); err != nil {
			return err
		}
		if err := tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: sessionID,
			Type:      "session.created",
			Session:   sess,
		}); err != nil {
			return err
		}
		if hasInitial {
			now := timestamppb.Now()
			initRun = &sessionv1.Run{
				RunId:                  newID("run"),
				SessionId:              sessionID,
				Ordinal:                1,
				Status:                 sessionv1.RunStatus_RUN_STATUS_RUNNING,
				Author:                 proto.Clone(p.Actor).(*sessionv1.Actor),
				AuthorConversation:     strings.TrimSpace(req.Conversation),
				Prompt:                 req.InitialPrompt,
				Attachments:            req.Attachments,
				Intent:                 sessionv1.DispatchIntent_DISPATCH_INTENT_START,
				ModelSelection:         proto.Clone(sel).(*sessionv1.ModelSelection),
				RuntimeMode:            effMode,
				InteractionMode:        imode,
				QuestionTimeoutSeconds: req.QuestionTimeoutSeconds,
				StartedAt:              now,
			}
			sess.Progress.TurnCount = 1
			sess.Progress.TurnStartedAt = now
			sess.ActiveRunId = initRun.RunId
			if err := tx.PutRun(initRun); err != nil {
				return err
			}
			if err := tx.SetRunGrantCeiling(initRun.RunId, p.GrantCeiling); err != nil {
				return err
			}
			userItem := &sessionv1.TurnItem{
				ItemId:      newID("itm"),
				SessionId:   sessionID,
				RunId:       initRun.RunId,
				Kind:        sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE,
				Status:      "completed",
				Actor:       proto.Clone(p.Actor).(*sessionv1.Actor),
				Text:        req.InitialPrompt,
				Attachments: req.Attachments,
			}
			if err := tx.PutTurnItem(userItem); err != nil {
				return err
			}
			if err := putSessionSynced(tx, sess); err != nil {
				return err
			}
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sessionID,
				Type:      "item.updated",
				Session:   sess,
				Run:       initRun,
				Item:      userItem,
			}); err != nil {
				return err
			}
		}
		res = &sessionv1.StartSessionResponse{
			Session:    proto.Clone(sess).(*sessionv1.Session),
			InitialRun: initRun,
		}
		return tx.PutReceipt(rKey, "StartSession", res)
	})
	if err != nil {
		return nil, err
	}
	e.publish(events, nil)

	if titleGenerating {
		e.spawnTitleGen(sessionID, titleSeq, titleGenModeInitial, nil)
	}
	if initRun != nil {
		tl.Mark("commit")
		e.runTimelines.Store(initRun.RunId, tl)
		e.spawnRun(sessionID, initRun.RunId, false)
	}
	return res, nil
}

func (e *Engine) DispatchMessage(ctx context.Context, p *Principal, req *sessionv1.DispatchMessageRequest) (*sessionv1.DispatchMessageResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	tl := runtime.NewTimeline(time.Now())
	preSess, err := e.st.Session(req.SessionId)
	if errors.Is(err, store.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if err != nil {
		return nil, err
	}
	if !p.canViewSession(preSess) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied for session"))
	}
	if _, err := collaboratorMaySend(p, preSess, req); err != nil {
		return nil, err
	}
	rKey := receiptKey(p, req.CommandId)
	rMethod := receiptMethod("DispatchMessage", req.SessionId)
	var cached sessionv1.DispatchMessageResponse
	defer e.lockCommand(rKey)()
	if ok, err := e.st.GetReceipt(rKey, rMethod, &cached); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	} else if ok {
		return &cached, nil
	}
	if err := e.checkSideDispatch(preSess); err != nil {
		return nil, err
	}
	quotes, err := e.checkQuotes(preSess, req.Quotes)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Text) == "" && len(req.Attachments) == 0 && !hasMark(quotes) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("message text or attachment is required"))
	}

	unlock := e.lockSession(req.SessionId)
	sess, err := e.st.Session(req.SessionId)
	if errors.Is(err, store.ErrNotFound) {
		unlock()
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if err != nil {
		unlock()
		return nil, err
	}
	if !p.canViewSession(sess) {
		unlock()
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied for session"))
	}
	review, err := collaboratorMaySend(p, sess, req)
	if err != nil {
		unlock()
		return nil, err
	}
	if err := e.checkModelSelectionAllowed(p, sess, req.ModelSelection); err != nil {
		unlock()
		return nil, err
	}
	if err := e.checkAttachments(ctx, p, sess.SessionId, req.Attachments); err != nil {
		unlock()
		return nil, err
	}
	send, err := e.sendingNow(ctx, sess.SessionId)
	if err != nil {
		unlock()
		return nil, err
	}
	if sess.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
		unlock()
		if sess.GetLineage().GetMigratedToSessionId() != "" {
			return nil, migratedSessionError(sess)
		}
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("archived session is read-only; unarchive first"))
	}
	if err := e.migrationFrozen(sess.SessionId); err != nil {
		unlock()
		return nil, err
	}
	if e.cfg.IsPaused != nil && e.cfg.IsPaused() {
		unlock()
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("machine is paused"))
	}

	intent := req.Intent
	if intent == sessionv1.DispatchIntent_DISPATCH_INTENT_UNSPECIFIED {
		intent = sessionv1.DispatchIntent_DISPATCH_INTENT_AUTO
	}
	if review {
		return e.proposeMessage(ctx, p, sess, req, quotes, intent, unlock)
	}

	// A client's message to the question its own turn asks answers it
	// (docs/agent-messages.md §7.2); the owner's goes past the question, as
	// the apps' composer does, and so does a collaborator's and a message
	// naming another model.
	if _, shell := shellShortcut(sess, p.Actor, req.Text); !shell && intent == sessionv1.DispatchIntent_DISPATCH_INTENT_AUTO && req.ModelSelection == nil &&
		sess.Status == sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT && sess.PendingRequestId != "" &&
		p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER && p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_HER &&
		p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_PERSON {
		reqs, _ := e.st.RuntimeRequests(sess.SessionId)
		for _, r := range reqs {
			if r.RequestId != sess.PendingRequestId || r.Status != sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING ||
				r.Kind != sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT {
				continue
			}
			run, _ := e.st.Run(r.RunId)
			if !e.canAnswerQuestion(p, sess, run) || !sameConversation(p, strings.TrimSpace(req.Conversation), sess, run) {
				break
			}
			qid := "q1"
			if qs := r.GetUserInput().GetQuestions(); len(qs) > 0 {
				qid = qs[0].Id
			}
			unlock()
			res, err := e.RespondRuntimeRequest(ctx, p, &sessionv1.RespondRuntimeRequestRequest{
				SessionId: sess.SessionId,
				RequestId: r.RequestId,
				Answers:   map[string]*sessionv1.QuestionAnswer{qid: {CustomText: req.Text, Attachments: req.Attachments}},
			})
			if err != nil {
				return nil, err
			}
			return &sessionv1.DispatchMessageResponse{Session: res.Session}, nil
		}
	}

	// Resolve effective selection & modes (applying optional per-dispatch overrides).
	sel := proto.Clone(sess.ModelSelection).(*sessionv1.ModelSelection)
	if req.ModelSelection != nil && req.ModelSelection.InstanceId != "" {
		instCfg, _, err := e.resolveInstanceConfig(p, sess.ProjectId, req.ModelSelection.InstanceId)
		if err != nil {
			unlock()
			return nil, err
		}
		if !p.allowsAgent(instCfg.InstanceId, instCfg.Driver, instCfg.AcpFlavor) {
			unlock()
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("grant does not permit target provider"))
		}
		sel = proto.Clone(req.ModelSelection).(*sessionv1.ModelSelection)
		if sel.Model == "" && sess.ModelSelection != nil && sess.ModelSelection.InstanceId == sel.InstanceId {
			sel.Model = sess.ModelSelection.Model
		}
	} else if req.ModelSelection != nil && req.ModelSelection.Model != "" {
		if sel == nil {
			sel = &sessionv1.ModelSelection{}
		}
		sel.Model = req.ModelSelection.Model
		if len(req.ModelSelection.Options) > 0 {
			sel.Options = proto.Clone(req.ModelSelection).(*sessionv1.ModelSelection).Options
		}
	}
	if !e.principalAllowsInstance(p, sel.GetInstanceId()) {
		unlock()
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("grant does not permit this session's provider"))
	}
	if err := e.projectAllowsInstance(sess.ProjectId, sel.GetInstanceId()); err != nil {
		unlock()
		return nil, err
	}
	reqMode := sess.RuntimeMode
	if req.RuntimeMode != identityv1.RuntimeMode_RUNTIME_MODE_UNSPECIFIED {
		reqMode = req.RuntimeMode
	}
	effMode := policy.EffectiveMode(e.machineMax(), p.GrantCeiling, reqMode)
	imode := sess.InteractionMode
	if req.InteractionMode != sessionv1.InteractionMode_INTERACTION_MODE_UNSPECIFIED {
		imode = req.InteractionMode
	}
	if imode == sessionv1.InteractionMode_INTERACTION_MODE_PLAN {
		instCfg, _, _ := e.resolveInstanceConfig(p, sess.ProjectId, sel.GetInstanceId())
		if err := checkProviderInteractionMode(instCfg, imode); err != nil {
			unlock()
			return nil, err
		}
	}

	if store.SideOf(sess) != "" {
		if err := e.checkSideAgent(sess.ProjectId, sel.GetInstanceId()); err != nil {
			unlock()
			return nil, err
		}
		reqMode, effMode, imode = sess.RuntimeMode, sess.RuntimeMode, sessionv1.InteractionMode_INTERACTION_MODE_CODE
	}

	isActive := sess.ActiveRunId != "" && (sess.Status == sessionv1.SessionStatus_SESSION_STATUS_RUNNING ||
		sess.Status == sessionv1.SessionStatus_SESSION_STATUS_PREPARING ||
		sess.Status == sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)
	_, isShellShortcut := shellShortcut(sess, p.Actor, req.Text)

	providerStarting := false
	// Mid-turn STEER path when an active run is running! (Shell shortcuts run in their own turn.)
	if isActive && !isShellShortcut && intent != sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE && intent != sessionv1.DispatchIntent_DISPATCH_INTENT_FRESH_CONTEXT {
		lease := e.sup.Get(sess.ActiveProviderSessionId)
		providerStarting = lease == nil && sess.Status == sessionv1.SessionStatus_SESSION_STATUS_RUNNING && sess.PendingRequestId == ""
		canLiveSteer := sess.Status == sessionv1.SessionStatus_SESSION_STATUS_RUNNING &&
			sess.PendingRequestId == "" &&
			lease != nil && SelectionsEqual(lease.Selection, sel)
		if canLiveSteer {
			atts := e.loadTurnAttachments(sess.SessionId, req.Attachments)
			if sErr := lease.Session.Steer(ctx, agentPrompt(req.Text, quotes), atts); sErr == nil {
				e.notePumpActivity(lease.ProviderSessionID)
				var res *sessionv1.DispatchMessageResponse
				events, mErr := e.st.Mutate(func(tx *store.Tx) error {
					sNow, err := tx.GetSession(sess.SessionId)
					if err != nil {
						return err
					}
					activeRun, err := tx.GetRun(sNow.ActiveRunId)
					if err != nil {
						return err
					}
					if p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_OWNER && req.RuntimeMode != identityv1.RuntimeMode_RUNTIME_MODE_UNSPECIFIED {
						sNow.RuntimeMode = reqMode
						sNow.EffectiveRuntimeMode = effMode
						activeRun.RuntimeMode = policy.EffectiveMode(e.machineMax(), e.st.RunGrantCeiling(activeRun.RunId), effMode)
						if err := tx.PutRun(activeRun); err != nil {
							return err
						}
					}
					item := &sessionv1.TurnItem{
						ItemId:      newID("itm"),
						SessionId:   sNow.SessionId,
						RunId:       activeRun.RunId,
						Kind:        sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE,
						Status:      "steered",
						Actor:       proto.Clone(p.Actor).(*sessionv1.Actor),
						Text:        req.Text,
						Attachments: req.Attachments,
						Quotes:      quotes,
						ApprovedBy:  send.approver(),
					}
					if err := tx.PutTurnItem(item); err != nil {
						return err
					}
					if err := markSentTx(tx, send, activeRun.RunId, item.ItemId); err != nil {
						return err
					}
					if err := putSessionSynced(tx, sNow); err != nil {
						return err
					}
					if err := tx.AppendEvent(&sessionv1.SessionEvent{
						SessionId: sNow.SessionId,
						Type:      "item.updated",
						Session:   sNow,
						Run:       activeRun,
						Item:      item,
					}); err != nil {
						return err
					}
					res = &sessionv1.DispatchMessageResponse{
						Session:          proto.Clone(sNow).(*sessionv1.Session),
						Run:              proto.Clone(activeRun).(*sessionv1.Run),
						SteeredActiveRun: true,
					}
					return tx.PutReceipt(rKey, rMethod, res)
				})
				unlock()
				if mErr != nil {
					return nil, mErr
				}
				e.publish(events, nil)
				return res, nil
			}
		}
	}

	// Otherwise, either start immediately (if idle and queue not held) or enqueue
	// (interrupting after commit when steering an active or suspended-on-input turn)!
	var startedRun *sessionv1.Run
	var interruptRunID, interruptPSID, interruptPendingReqID string
	var res *sessionv1.DispatchMessageResponse
	var dispatchTitleSeq uint64
	freshCtx := intent == sessionv1.DispatchIntent_DISPATCH_INTENT_FRESH_CONTEXT

	tl.Mark("validate")
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(sess.SessionId)
		if err != nil {
			return err
		}
		if sNow.Progress == nil {
			sNow.Progress = &sessionv1.SessionProgress{}
		}
		if !sNow.TitleRenamed && sNow.TitleState == sessionv1.TitleState_TITLE_STATE_SEED && !sNow.TitleGenerating && sNow.GetLineage().GetRelationship() != "subagent" {
			inferredLocale := ""
			if req.Locale == "" && sNow.TitleLocale == "" {
				inferredLocale = runtime.InferLocaleFromPrompt(req.Text)
			}
			loc := runtime.ResolveLocale(req.Locale, sNow.TitleLocale, inferredLocale)
			sNow.TitleLocale = loc
			isFork := sNow.GetLineage().GetRelationship() == "fork"
			seed, isFinal := runtime.DeriveSeedTitle(req.Text, req.Attachments, loc)
			if !isFork {
				sNow.Title = seed
			}
			sNow.TitleSeq++
			if !isFork && (isFinal || !e.hasTitleGenerator()) {
				sNow.TitleState = sessionv1.TitleState_TITLE_STATE_FINAL
			} else if e.hasTitleGenerator() {
				sNow.TitleGenerating = true
				dispatchTitleSeq = sNow.TitleSeq
			} else {
				sNow.Title = seed
				sNow.TitleState = sessionv1.TitleState_TITLE_STATE_FINAL
			}
		}
		if sNow.ActiveRunId == "" {
			if prev := sNow.GetModelSelection().GetInstanceId(); prev != "" && sel.GetInstanceId() != "" && prev != sel.GetInstanceId() {
				sNow.ContextUsage = nil
			}
			sNow.ModelSelection = sel
			sNow.RuntimeMode = reqMode
			sNow.EffectiveRuntimeMode = effMode
			sNow.InteractionMode = imode
		} else if p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_OWNER && req.RuntimeMode != identityv1.RuntimeMode_RUNTIME_MODE_UNSPECIFIED {
			sNow.RuntimeMode = reqMode
			sNow.EffectiveRuntimeMode = effMode
			if activeRun, rErr := tx.GetRun(sNow.ActiveRunId); rErr == nil {
				activeRun.RuntimeMode = policy.EffectiveMode(e.machineMax(), e.st.RunGrantCeiling(activeRun.RunId), effMode)
				if err := tx.PutRun(activeRun); err != nil {
					return err
				}
			}
		}

		queued, err := tx.QueuedRuns(sNow.SessionId)
		if err != nil {
			return err
		}
		isPerson := p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_PERSON
		if rev, cErr := collaboratorMaySend(p, sNow, req); cErr != nil {
			return cErr
		} else if rev {
			return connect.NewError(connect.CodeAborted, errors.New("collaborator role changed; retry message"))
		}
		ownerGatePending := false
		if !p.CanApproveRequest && sNow.PendingRequestId != "" {
			if pr, pErr := tx.GetRuntimeRequest(sNow.PendingRequestId); pErr == nil &&
				pr.Status == sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING &&
				(pr.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_TOOL_APPROVAL ||
					pr.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_SECRET_INPUT) {
				ownerGatePending = true
			}
		}
		if ownerGatePending && intent == sessionv1.DispatchIntent_DISPATCH_INTENT_STEER {
			return connect.NewError(connect.CodePermissionDenied, errors.New("only a trusted owner device may steer past an approval or secret request"))
		}
		queueIntent := intent == sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE
		waitingGateSteer := !ownerGatePending &&
			sNow.ActiveRunId != "" &&
			sNow.Status == sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT &&
			sNow.PendingRequestId != "" &&
			!queueIntent &&
			!freshCtx &&
			!isShellShortcut
		targetInstCfg, targetDrv, _ := e.resolveInstanceConfig(nil, sNow.ProjectId, sel.GetInstanceId())
		var targetCaps *sessionv1.ProviderCapabilities
		if targetDrv != nil {
			targetCaps = targetDrv.Capabilities(targetInstCfg.GetAcpFlavor())
		}
		sameSel := SelectionsEqual(sNow.ModelSelection, sel)
		steerInterrupt := !ownerGatePending && sNow.ActiveRunId != "" && !isShellShortcut && (waitingGateSteer ||
			(intent == sessionv1.DispatchIntent_DISPATCH_INTENT_STEER && (!targetCaps.GetMidTurnSteer() || !sameSel)))
		if steerInterrupt {
			if !isPerson {
				sNow.QueueHeld = false
			}
			interruptRunID = sNow.ActiveRunId
			interruptPSID = sNow.ActiveProviderSessionId
			interruptPendingReqID = sNow.PendingRequestId
		}
		shouldQueue := sNow.ActiveRunId != "" ||
			ownerGatePending ||
			(sNow.QueueHeld && (isPerson || len(queued) > 0 || queueIntent)) ||
			(queueIntent && len(queued) > 0)

		if shouldQueue {
			// RUNNING can precede the provider connection. Preserve AUTO's live
			// delivery until StartTurn, ahead of explicit next-turn messages.
			queuedIntent := intent
			deferAuto := providerStarting && intent == sessionv1.DispatchIntent_DISPATCH_INTENT_AUTO &&
				sameSel && targetCaps.GetMidTurnSteer() && !ownerGatePending && !sNow.QueueHeld
			if deferAuto {
				queuedIntent = sessionv1.DispatchIntent_DISPATCH_INTENT_STEER
			}
			qOrder := 1000.0
			if len(queued) > 0 {
				qOrder = queued[len(queued)-1].QueueOrder + 1000
				if !ownerGatePending && (steerInterrupt || intent == sessionv1.DispatchIntent_DISPATCH_INTENT_STEER) {
					qOrder = queued[0].QueueOrder - 1000
				} else if deferAuto {
					// Keep successive follow-ups in send order.
					i := slices.IndexFunc(queued, func(r *sessionv1.Run) bool {
						return r.Intent != sessionv1.DispatchIntent_DISPATCH_INTENT_STEER
					})
					if i == 0 {
						qOrder = queued[0].QueueOrder - 1000
					} else if i > 0 {
						qOrder = (queued[i-1].QueueOrder + queued[i].QueueOrder) / 2
					}
				}
			}
			qRun := &sessionv1.Run{
				RunId:                  newID("run"),
				SessionId:              sNow.SessionId,
				Ordinal:                0,
				Status:                 sessionv1.RunStatus_RUN_STATUS_QUEUED,
				QueueOrder:             qOrder,
				Author:                 proto.Clone(p.Actor).(*sessionv1.Actor),
				AuthorConversation:     strings.TrimSpace(req.Conversation),
				Prompt:                 req.Text,
				Attachments:            req.Attachments,
				Quotes:                 quotes,
				Intent:                 queuedIntent,
				ModelSelection:         proto.Clone(sel).(*sessionv1.ModelSelection),
				RuntimeMode:            effMode,
				InteractionMode:        imode,
				QuestionTimeoutSeconds: req.QuestionTimeoutSeconds,
				ApprovedBy:             send.approver(),
			}
			if err := tx.PutRun(qRun); err != nil {
				return err
			}
			if err := tx.SetRunGrantCeiling(qRun.RunId, p.GrantCeiling); err != nil {
				return err
			}
			if err := markSentTx(tx, send, qRun.RunId, ""); err != nil {
				return err
			}
			sNow.QueuedRunCount = uint32(len(queued) + 1)
			if sNow.ActiveRunId == "" {
				sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_QUEUED
			}
			if err := putSessionSynced(tx, sNow); err != nil {
				return err
			}
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sNow.SessionId,
				Type:      "run.queued",
				Session:   sNow,
				Run:       qRun,
			}); err != nil {
				return err
			}
			res = &sessionv1.DispatchMessageResponse{
				Session: proto.Clone(sNow).(*sessionv1.Session),
				Run:     proto.Clone(qRun).(*sessionv1.Run),
			}
			if !steerInterrupt && intent == sessionv1.DispatchIntent_DISPATCH_INTENT_STEER {
				e.wakeRetryWait(sNow.SessionId)
			}
			return tx.PutReceipt(rKey, rMethod, res)
		}

		supersededReq, supersededItem, err := dismissPendingRequestTx(tx, sNow, p.Actor)
		if err != nil {
			return err
		}

		now := timestamppb.Now()
		if !isPerson {
			sNow.QueueHeld = false
		}
		sNow.Error = ""
		sNow.Result = ""
		sNow.Progress.LastFailure = nil
		sNow.Progress.TurnCount++
		sNow.Progress.LastMessageExcerpt = "" // what the agent says in this turn
		sNow.Progress.TurnStartedAt = now
		startedRun = &sessionv1.Run{
			RunId:                  newID("run"),
			SessionId:              sNow.SessionId,
			Ordinal:                sNow.Progress.TurnCount,
			Status:                 sessionv1.RunStatus_RUN_STATUS_RUNNING,
			Author:                 proto.Clone(p.Actor).(*sessionv1.Actor),
			AuthorConversation:     strings.TrimSpace(req.Conversation),
			Prompt:                 req.Text,
			Attachments:            req.Attachments,
			Quotes:                 quotes,
			Intent:                 intent,
			ModelSelection:         proto.Clone(sel).(*sessionv1.ModelSelection),
			RuntimeMode:            effMode,
			InteractionMode:        imode,
			QuestionTimeoutSeconds: req.QuestionTimeoutSeconds,
			StartedAt:              now,
			ApprovedBy:             send.approver(),
		}
		sNow.ActiveRunId = startedRun.RunId
		sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_RUNNING
		if err := tx.PutRun(startedRun); err != nil {
			return err
		}
		if err := tx.SetRunGrantCeiling(startedRun.RunId, p.GrantCeiling); err != nil {
			return err
		}
		swItem, err := maybeRecordModelSwitchBeforeRunTx(tx, sNow.SessionId, startedRun)
		if err != nil {
			return err
		}
		userItem := &sessionv1.TurnItem{
			ItemId:      newID("itm"),
			SessionId:   sNow.SessionId,
			RunId:       startedRun.RunId,
			Kind:        sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE,
			Status:      "completed",
			Actor:       proto.Clone(p.Actor).(*sessionv1.Actor),
			Text:        req.Text,
			Attachments: req.Attachments,
			Quotes:      quotes,
			ApprovedBy:  send.approver(),
		}
		if err := tx.PutTurnItem(userItem); err != nil {
			return err
		}
		if err := markSentTx(tx, send, startedRun.RunId, userItem.ItemId); err != nil {
			return err
		}
		if err := putSessionSynced(tx, sNow); err != nil {
			return err
		}
		if supersededReq != nil {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sNow.SessionId,
				Type:      "request.resolved",
				Session:   sNow,
				Item:      supersededItem,
				Request:   supersededReq,
			}); err != nil {
				return err
			}
		}
		if swItem != nil {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sNow.SessionId,
				Type:      "item.updated",
				Session:   sNow,
				Run:       startedRun,
				Item:      swItem,
			}); err != nil {
				return err
			}
		}
		if err := tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: sNow.SessionId,
			Type:      "item.updated",
			Session:   sNow,
			Run:       startedRun,
			Item:      userItem,
		}); err != nil {
			return err
		}
		res = &sessionv1.DispatchMessageResponse{
			Session: proto.Clone(sNow).(*sessionv1.Session),
			Run:     proto.Clone(startedRun).(*sessionv1.Run),
		}
		return tx.PutReceipt(rKey, rMethod, res)
	})
	unlock()
	if err != nil {
		return nil, err
	}
	e.publish(events, nil)
	if dispatchTitleSeq > 0 {
		e.spawnTitleGen(sess.SessionId, dispatchTitleSeq, titleGenModeInitial, nil)
	}
	if interruptRunID != "" {
		who := "owner"
		if p.Actor != nil && p.Actor.Kind != sessionv1.ActorKind_ACTOR_KIND_OWNER && p.Actor.Id != "" {
			who = p.Actor.Id
		}
		e.interruptActiveRunForSteer(ctx, sess.SessionId, interruptRunID, interruptPSID, interruptPendingReqID, "steered by "+who)
	}
	if startedRun != nil {
		tl.Mark("commit")
		e.runTimelines.Store(startedRun.RunId, tl)
		e.spawnRun(sess.SessionId, startedRun.RunId, freshCtx)
	}
	return res, nil
}

// DeliverMessage handles SessionService.DeliverMessage for signed inter-agent mail.
func (e *Engine) DeliverMessage(ctx context.Context, p *Principal, req *sessionv1.DeliverMessageRequest) (*sessionv1.DeliverMessageResponse, error) {
	if err := denyPersonPrincipal(p); err != nil {
		return nil, err
	}
	if e.cfg.OnDeliverMessage != nil {
		return e.cfg.OnDeliverMessage(ctx, p, req)
	}
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("mail delivery is not configured on this engine"))
}

// DeliverInboundMail records a verified inbound agent/Her mail item on sessionID and answers, steers, queues, or starts a turn.
func (e *Engine) DeliverInboundMail(ctx context.Context, p *Principal, sessionID, msgID, senderConv, fromAddr, fromName, inReplyTo, promptText, rawText string, attachments []*sessionv1.AttachmentRef) (*sessionv1.Session, string, error) {
	if p == nil {
		return nil, "", connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if err := denyPersonPrincipal(p); err != nil {
		return nil, "", err
	}
	if err := e.checkAttachments(ctx, p, sessionID, attachments); err != nil {
		return nil, "", err
	}
	unlock := e.lockSession(sessionID)
	sess, err := e.st.Session(sessionID)
	if errors.Is(err, store.ErrNotFound) {
		unlock()
		return nil, "", connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if err != nil {
		unlock()
		return nil, "", err
	}
	if !p.canViewSession(sess) {
		unlock()
		return nil, "", connect.NewError(connect.CodePermissionDenied, errors.New("permission denied for session"))
	}
	if sess.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
		unlock()
		return nil, "", connect.NewError(connect.CodeFailedPrecondition, errors.New("archived session cannot receive messages"))
	}
	if err := e.migrationFrozen(sess.SessionId); err != nil {
		unlock()
		return nil, "", err
	}
	if e.cfg.IsPaused != nil && e.cfg.IsPaused() {
		unlock()
		return nil, "", connect.NewError(connect.CodeUnavailable, errors.New("this machine is paused"))
	}

	senderActor := proto.Clone(p.Actor).(*sessionv1.Actor)
	if senderActor.Label == "" {
		if fromName != "" {
			senderActor.Label = fromName
		} else {
			senderActor.Label = fromAddr
		}
	}
	if promptText == "" {
		promptText = fmt.Sprintf("[Message from %s (%s)]\n%s", senderActor.Label, fromAddr, rawText)
	}

	// 1. Answer pending USER_INPUT question if this sender is authorized to answer it!
	if sess.PendingRequestId != "" && sess.Status == sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT {
		reqs, _ := e.st.RuntimeRequests(sessionID)
		var pendingReq *sessionv1.RuntimeRequest
		for _, r := range reqs {
			if r.RequestId == sess.PendingRequestId && r.Status == sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING {
				pendingReq = r
				break
			}
		}
		if pendingReq != nil && pendingReq.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT {
			activeRun, _ := e.st.Run(pendingReq.RunId)
			if e.canAnswerQuestion(p, sess, activeRun) && sameConversation(p, senderConv, sess, activeRun) {
				ansMap := map[string]*sessionv1.QuestionAnswer{}
				if qs := pendingReq.GetUserInput().GetQuestions(); len(qs) > 0 {
					ansMap[qs[0].Id] = &sessionv1.QuestionAnswer{CustomText: rawText, Attachments: attachments}
				} else {
					ansMap["q1"] = &sessionv1.QuestionAnswer{CustomText: rawText, Attachments: attachments}
				}
				evs, mErr := e.st.Mutate(func(tx *store.Tx) error {
					sNow, err := tx.GetSession(sessionID)
					if err != nil {
						return err
					}
					item := &sessionv1.TurnItem{
						ItemId:        newID("mail"),
						SessionId:     sessionID,
						RunId:         pendingReq.RunId,
						Kind:          sessionv1.TurnItemKind_TURN_ITEM_KIND_MESSAGE_RECEIVED,
						Status:        "completed",
						Actor:         senderActor,
						Text:          rawText,
						Attachments:   attachments,
						MailMessageId: msgID,
						MailAddress:   fromAddr,
						MailName:      fromName,
						MailDelivered: "answer",
						MailInReplyTo: inReplyTo,
					}
					if err := tx.PutTurnItem(item); err != nil {
						return err
					}
					if err := putSessionSynced(tx, sNow); err != nil {
						return err
					}
					return tx.AppendEvent(&sessionv1.SessionEvent{
						SessionId: sessionID,
						Type:      "item.updated",
						Session:   sNow,
						Item:      item,
					})
				})
				unlock()
				if mErr != nil {
					return nil, "", mErr
				}
				e.publish(evs, nil)
				res, rErr := e.RespondRuntimeRequest(ctx, p, &sessionv1.RespondRuntimeRequestRequest{
					SessionId: sessionID,
					RequestId: pendingReq.RequestId,
					Answers:   ansMap,
				})
				if rErr != nil {
					return nil, "", rErr
				}
				return res.Session, "answer", nil
			}
		}
	}

	// 2. Live steer if currently running and this sender owns the active turn
	// (or is the session's creator following up on an owner-woken turn)!
	if sess.ActiveRunId != "" && sess.Status == sessionv1.SessionStatus_SESSION_STATUS_RUNNING && sess.PendingRequestId == "" {
		activeRun, _ := e.st.Run(sess.ActiveRunId)
		createdBy := cmp.Or(sess.CreatedBy, sess.GetActor().GetId())
		sameAsker := activeRun != nil && activeRun.GetAuthor().GetId() == senderActor.GetId()
		creatorOnOwner := activeRun != nil &&
			createdBy != "" &&
			senderActor.GetId() == createdBy &&
			activeRun.GetAuthor().GetKind() == sessionv1.ActorKind_ACTOR_KIND_OWNER
		if sameAsker || creatorOnOwner {
			if lease := e.sup.Get(sess.ActiveProviderSessionId); lease != nil {
				if sErr := lease.Session.Steer(ctx, promptText, e.loadTurnAttachments(sessionID, attachments)); sErr == nil {
					e.notePumpActivity(lease.ProviderSessionID)
					var updated *sessionv1.Session
					events, mErr := e.st.Mutate(func(tx *store.Tx) error {
						sNow, err := tx.GetSession(sessionID)
						if err != nil {
							return err
						}
						item := &sessionv1.TurnItem{
							ItemId:        newID("mail"),
							SessionId:     sessionID,
							RunId:         sNow.ActiveRunId,
							Kind:          sessionv1.TurnItemKind_TURN_ITEM_KIND_MESSAGE_RECEIVED,
							Status:        "completed",
							Actor:         senderActor,
							Text:          rawText,
							Attachments:   attachments,
							MailMessageId: msgID,
							MailAddress:   fromAddr,
							MailName:      fromName,
							MailDelivered: "joined",
							MailInReplyTo: inReplyTo,
						}
						if err := tx.PutTurnItem(item); err != nil {
							return err
						}
						if err := putSessionSynced(tx, sNow); err != nil {
							return err
						}
						updated = proto.Clone(sNow).(*sessionv1.Session)
						return tx.AppendEvent(&sessionv1.SessionEvent{
							SessionId: sessionID,
							Type:      "item.updated",
							Session:   sNow,
							Item:      item,
						})
					})
					unlock()
					if mErr != nil {
						return nil, "", mErr
					}
					e.publish(events, nil)
					return updated, "joined", nil
				}
			}
		}
	}

	// 3. Otherwise either enqueue (if busy/held) or start a turn on the idle session!
	var startedRun *sessionv1.Run
	var updated *sessionv1.Session
	var delivered string
	effMode := policy.EffectiveMode(e.machineMax(), p.GrantCeiling, sess.RuntimeMode)
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(sessionID)
		if err != nil {
			return err
		}
		if sNow.Progress == nil {
			sNow.Progress = &sessionv1.SessionProgress{}
		}
		queued, _ := tx.QueuedRuns(sessionID)
		if sNow.ActiveRunId != "" || sNow.QueueHeld || len(queued) > 0 {
			delivered = "queued"
			qIntent := sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE
			if sNow.ActiveRunId != "" && sNow.Status == sessionv1.SessionStatus_SESSION_STATUS_RUNNING && sNow.PendingRequestId == "" && !sNow.QueueHeld {
				if activeRun, _ := tx.GetRun(sNow.ActiveRunId); activeRun != nil {
					createdBy := cmp.Or(sNow.CreatedBy, sNow.GetActor().GetId())
					if activeRun.GetAuthor().GetId() == senderActor.GetId() ||
						(createdBy != "" && senderActor.GetId() == createdBy && activeRun.GetAuthor().GetKind() == sessionv1.ActorKind_ACTOR_KIND_OWNER) {
						qIntent = sessionv1.DispatchIntent_DISPATCH_INTENT_STEER
					}
				}
			}
			qOrder := 1000.0
			if len(queued) > 0 {
				if qIntent == sessionv1.DispatchIntent_DISPATCH_INTENT_STEER {
					qOrder = queued[0].QueueOrder - 1000.0
				} else {
					qOrder = queued[len(queued)-1].QueueOrder + 1000.0
				}
			}
			qRun := &sessionv1.Run{
				RunId:              newID("run"),
				SessionId:          sessionID,
				Ordinal:            0,
				Status:             sessionv1.RunStatus_RUN_STATUS_QUEUED,
				QueueOrder:         qOrder,
				Author:             senderActor,
				AuthorConversation: senderConv,
				Prompt:             promptText,
				Attachments:        attachments,
				Intent:             qIntent,
				ModelSelection:     proto.Clone(sNow.ModelSelection).(*sessionv1.ModelSelection),
				RuntimeMode:        effMode,
				InteractionMode:    sNow.InteractionMode,
			}
			if err := tx.PutRun(qRun); err != nil {
				return err
			}
			if err := tx.SetRunGrantCeiling(qRun.RunId, p.GrantCeiling); err != nil {
				return err
			}
			mailItem := &sessionv1.TurnItem{
				ItemId:        newID("mail"),
				SessionId:     sessionID,
				RunId:         qRun.RunId,
				Kind:          sessionv1.TurnItemKind_TURN_ITEM_KIND_MESSAGE_RECEIVED,
				Status:        "completed",
				Actor:         senderActor,
				Text:          rawText,
				Attachments:   attachments,
				MailMessageId: msgID,
				MailAddress:   fromAddr,
				MailName:      fromName,
				MailDelivered: delivered,
				MailInReplyTo: inReplyTo,
			}
			if err := tx.PutTurnItem(mailItem); err != nil {
				return err
			}
			sNow.QueuedRunCount = uint32(len(queued) + 1)
			if sNow.ActiveRunId == "" {
				sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_QUEUED
			}
			if err := putSessionSynced(tx, sNow); err != nil {
				return err
			}
			updated = proto.Clone(sNow).(*sessionv1.Session)
			_ = tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sessionID,
				Type:      "item.updated",
				Session:   sNow,
				Run:       qRun,
				Item:      mailItem,
			})
			return tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sessionID,
				Type:      "run.queued",
				Session:   sNow,
				Run:       qRun,
			})
		}

		delivered = "turn"
		supReq, supItem, dErr := dismissPendingRequestTx(tx, sNow, senderActor)
		if dErr != nil {
			return dErr
		}
		now := timestamppb.Now()
		sNow.Error = ""
		sNow.Result = ""
		sNow.Progress.LastFailure = nil
		sNow.Progress.TurnCount++
		sNow.Progress.LastMessageExcerpt = "" // what the agent says in this turn
		sNow.Progress.TurnStartedAt = now
		startedRun = &sessionv1.Run{
			RunId:              newID("run"),
			SessionId:          sessionID,
			Ordinal:            sNow.Progress.TurnCount,
			Status:             sessionv1.RunStatus_RUN_STATUS_RUNNING,
			Author:             senderActor,
			AuthorConversation: senderConv,
			Prompt:             promptText,
			Attachments:        attachments,
			Intent:             sessionv1.DispatchIntent_DISPATCH_INTENT_START,
			ModelSelection:     proto.Clone(sNow.ModelSelection).(*sessionv1.ModelSelection),
			RuntimeMode:        effMode,
			InteractionMode:    sNow.InteractionMode,
			StartedAt:          now,
		}
		sNow.ActiveRunId = startedRun.RunId
		sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_RUNNING
		sNow.EffectiveRuntimeMode = effMode
		if err := tx.PutRun(startedRun); err != nil {
			return err
		}
		if err := tx.SetRunGrantCeiling(startedRun.RunId, p.GrantCeiling); err != nil {
			return err
		}
		swItem, err := maybeRecordModelSwitchBeforeRunTx(tx, sessionID, startedRun)
		if err != nil {
			return err
		}
		mailItem := &sessionv1.TurnItem{
			ItemId:        newID("mail"),
			SessionId:     sessionID,
			RunId:         startedRun.RunId,
			Kind:          sessionv1.TurnItemKind_TURN_ITEM_KIND_MESSAGE_RECEIVED,
			Status:        "completed",
			Actor:         senderActor,
			Text:          rawText,
			Attachments:   attachments,
			MailMessageId: msgID,
			MailAddress:   fromAddr,
			MailName:      fromName,
			MailDelivered: delivered,
			MailInReplyTo: inReplyTo,
		}
		if err := tx.PutTurnItem(mailItem); err != nil {
			return err
		}
		if err := putSessionSynced(tx, sNow); err != nil {
			return err
		}
		updated = proto.Clone(sNow).(*sessionv1.Session)
		if supReq != nil {
			_ = tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sessionID,
				Type:      "request.resolved",
				Session:   sNow,
				Item:      supItem,
				Request:   supReq,
			})
		}
		if swItem != nil {
			_ = tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sessionID,
				Type:      "item.updated",
				Session:   sNow,
				Run:       startedRun,
				Item:      swItem,
			})
		}
		return tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: sessionID,
			Type:      "item.updated",
			Session:   sNow,
			Run:       startedRun,
			Item:      mailItem,
		})
	})
	unlock()
	if err != nil {
		return nil, "", err
	}
	e.publish(events, nil)
	if startedRun != nil {
		e.spawnRun(sessionID, startedRun.RunId, false)
	}
	return updated, delivered, nil
}

// RecordSentMail appends a TURN_ITEM_KIND_MESSAGE_SENT item when a session sends mail via herlink/MCP.
func (e *Engine) RecordSentMail(sessionID, msgID, toAddr, toName, inReplyTo, body, delivered string) {
	evs, err := e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(sessionID)
		if err != nil {
			return err
		}
		it := &sessionv1.TurnItem{
			ItemId:        newID("sent"),
			SessionId:     sessionID,
			RunId:         sNow.ActiveRunId,
			Kind:          sessionv1.TurnItemKind_TURN_ITEM_KIND_MESSAGE_SENT,
			Status:        "completed",
			Text:          body,
			MailMessageId: msgID,
			MailAddress:   toAddr,
			MailName:      toName,
			MailDelivered: delivered,
			MailInReplyTo: inReplyTo,
		}
		if err := tx.PutTurnItem(it); err != nil {
			return err
		}
		return tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: sessionID,
			Type:      "item.updated",
			Session:   sNow,
			Item:      it,
		})
	})
	if err == nil {
		e.publish(evs, nil)
	}
}

// ---------------------------------------------------------------------------
// Core Run Execution Loop (TransitionPolicy + Checkpoints + RuntimeRequest Gate + Queue Drain)

func (e *Engine) resolveWorkdir(sess *sessionv1.Session) (string, error) {
	return e.resolveWorkdirCtx(e.bgCtx, sess)
}

func (e *Engine) resolveWorkdirCtx(ctx context.Context, sess *sessionv1.Session) (string, error) {
	if store.SideOf(sess) != "" {
		return e.sideWorkdir(ctx, sess)
	}
	if IsGroupSession(sess) {
		return e.restoreGroup(ctx, sess)
	}
	ws, err := e.st.Workspace(sess.ProjectId)
	if err != nil {
		return "", err
	}
	if sess.GetWorkspaceStrategy().GetMode() == identityv1.Workspace_WORKSPACE_WORKTREE {
		wtPath := sess.GetWorkspaceStrategy().GetWorktreePath()
		if wtPath != "" {
			if st, err := os.Stat(wtPath); err == nil && st.IsDir() && vcs.IsGitRepo(ctx, wtPath) {
				return wtPath, nil
			}
		}
		if ex := e.vcs.ExistingWorktreePath(ws.Path, sess.SessionId); ex != "" && vcs.IsGitRepo(ctx, ex) {
			if ex != wtPath {
				_, _ = e.st.Mutate(func(tx *store.Tx) error {
					sNow, gErr := tx.GetSession(sess.SessionId)
					if gErr != nil {
						return gErr
					}
					if sNow.WorkspaceStrategy == nil {
						sNow.WorkspaceStrategy = &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE}
					}
					sNow.WorkspaceStrategy.WorktreePath = ex
					return putSessionSynced(tx, sNow)
				})
			}
			return ex, nil
		}
		targetWTDir := e.vcs.ResolveWorktreePath(ws.Path, sess.SessionId)
		_, statErr := os.Stat(targetWTDir)
		needsRestore := os.IsNotExist(statErr) || !vcs.IsGitRepo(ctx, targetWTDir)

		baseRef := sess.GetWorkspaceStrategy().GetBaseRef()
		restored, branch, _, err := e.vcs.PrepareWorktree(ctx, ws.Path, sess.SessionId, baseRef, sess.GetWorkspaceStrategy().GetBranch())
		var baseErr *vcs.BaseRefError
		if errors.As(err, &baseErr) && !sess.GetWorkspaceStrategy().GetFromRemote() {
			fetchStart := time.Now()
			if localRef, remote, fErr := e.vcs.FetchRef(ctx, ws.Path, baseRef); fErr == nil {
				e.log.Info("fetched the base ref", "session", sess.SessionId, "ref", baseRef, "remote", remote, "took", time.Since(fetchStart).Round(time.Millisecond))
				restored, branch, _, err = e.vcs.PrepareWorktree(ctx, ws.Path, sess.SessionId, localRef, sess.GetWorkspaceStrategy().GetBranch())
			} else {
				err = fErr
			}
		}
		if err != nil {
			if errors.As(err, &baseErr) {
				return "", runtime.Fail(sessionv1.FailureKind_FAILURE_KIND_BASE_REF_UNAVAILABLE,
					fmt.Sprintf("Cannot create the worktree for project %q: base ref %q does not resolve to a commit in local repository %q%s.", sess.ProjectId, baseErr.Ref, ws.Path, baseErr.Upstream()))
			}
			return "", err
		}
		if needsRestore {
			if ckpts, cErr := e.st.Checkpoints(sess.SessionId); cErr == nil && len(ckpts) > 0 {
				if latest := ckpts[len(ckpts)-1]; latest.GitTreeOid != "" {
					if rErr := e.vcs.RestoreTree(ctx, restored, latest.GitTreeOid); rErr != nil {
						e.log.Warn("restore worktree checkpoint failed", "session", sess.SessionId, "err", rErr)
					}
				}
			}
		}
		_, _ = e.st.Mutate(func(tx *store.Tx) error {
			sNow, err := tx.GetSession(sess.SessionId)
			if err != nil {
				return err
			}
			if sNow.WorkspaceStrategy == nil {
				sNow.WorkspaceStrategy = &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE}
			}
			sNow.WorkspaceStrategy.WorktreePath = restored
			sNow.WorkspaceStrategy.Branch = branch
			return putSessionSynced(tx, sNow)
		})
		return restored, nil
	}
	return ws.Path, nil
}

// workspaceErrorCode is a run's error code when its folder could not be set up.
const workspaceErrorCode = "workspace_error"

// workdirForRun is the folder a run works in. A session's first turn sets it up and says so
// in the conversation (prepareWorkspace), as does the turn after one whose setup failed; a
// later turn finds it (resolveWorkdir), a released worktree restored. newWorktree: it is a
// worktree checked out just now.
func (e *Engine) workdirForRun(ctx context.Context, sess *sessionv1.Session, run *sessionv1.Run, runs []*sessionv1.Run) (workdir string, newWorktree bool, err error) {
	if store.SideOf(sess) != "" {
		workdir, err = e.sideWorkdir(ctx, sess)
		return workdir, false, err
	}
	first := run.Ordinal == 1
	var prev *sessionv1.Run
	for _, r := range runs {
		if r.RunId == run.RunId || r.Ordinal == 0 || r.Ordinal >= run.Ordinal {
			continue
		}
		if r.Status == sessionv1.RunStatus_RUN_STATUS_ROLLED_BACK || r.Status == sessionv1.RunStatus_RUN_STATUS_CANCELLED {
			continue
		}
		if prev == nil || r.Ordinal > prev.Ordinal {
			prev = r
		}
	}
	if prev != nil && prev.ErrorCode == workspaceErrorCode {
		first = true
	}
	if first {
		return e.prepareWorkspace(ctx, sess, run.RunId)
	}
	if sess.GetWorkspaceStrategy().GetMode() == identityv1.Workspace_WORKSPACE_IN_PLACE {
		ws, err := e.st.Workspace(sess.ProjectId)
		if err != nil {
			return "", false, err
		}
		if !vcs.IsGitRepo(ctx, ws.Path) {
			return ws.Path, false, nil
		}
		cur := vcs.CurrentBranch(ctx, ws.Path)
		target := sess.GetWorkspaceStrategy().GetBranch()
		if target == "" || target == cur {
			return ws.Path, false, nil
		}
		if !vcs.HasLocalBranch(ctx, ws.Path, target) {
			if cur != "" {
				events, mErr := e.st.Mutate(func(tx *store.Tx) error {
					sNow, err := tx.GetSession(sess.SessionId)
					if err != nil {
						return err
					}
					if sNow.WorkspaceStrategy == nil {
						sNow.WorkspaceStrategy = &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE}
					}
					if sNow.WorkspaceStrategy.Branch == cur {
						return nil
					}
					sNow.WorkspaceStrategy.Branch = cur
					if err := putSessionSynced(tx, sNow); err != nil {
						return err
					}
					return tx.AppendEvent(&sessionv1.SessionEvent{
						SessionId: sess.SessionId,
						Type:      "session.updated",
						Session:   sNow,
					})
				})
				if mErr == nil {
					e.publish(events, nil)
					if sess.WorkspaceStrategy != nil {
						sess.WorkspaceStrategy.Branch = cur
					}
					sess.Branch = cur
				}
			}
			return ws.Path, false, nil
		}
		return e.prepareWorkspace(ctx, sess, run.RunId)
	}
	workdir, err = e.resolveWorkdir(sess)
	return workdir, false, err
}

// prepareWorkspace sets a session's folder up as its owner chose: a worktree made (from its
// base fetched from origin first, if asked), a branch switched to in the folder itself, or
// the folder kept as it is. It is one WORKSPACE item of the run, running while a step takes,
// then completed or failed; a run stopped meanwhile leaves it running, to be settled with
// the run. A folder that is not a git repository is used as it is, with no item.
func (e *Engine) prepareWorkspace(ctx context.Context, sess *sessionv1.Session, runID string) (workdir string, newWorktree bool, err error) {
	ws, err := e.st.Workspace(sess.ProjectId)
	if err != nil {
		return "", false, err
	}
	strat := sess.GetWorkspaceStrategy()
	worktree := strat.GetMode() == identityv1.Workspace_WORKSPACE_WORKTREE
	if !worktree && !vcs.IsGitRepo(ctx, ws.Path) {
		return ws.Path, false, nil
	}
	step := &sessionv1.WorkspaceStep{Mode: strat.GetMode(), Branch: strat.GetBranch(), BaseRef: strat.GetBaseRef(), Path: ws.Path}
	item := &sessionv1.TurnItem{
		ItemId:    newID("wsp"),
		SessionId: sess.SessionId,
		RunId:     runID,
		Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_WORKSPACE,
		Workspace: step,
	}
	put := func(status string) {
		item.Status = status
		evs, _ := e.st.Mutate(func(tx *store.Tx) error {
			if err := tx.PutTurnItem(item); err != nil {
				return err
			}
			return tx.AppendEvent(&sessionv1.SessionEvent{SessionId: sess.SessionId, Type: "item.updated", Item: item})
		})
		e.publish(evs, nil)
	}
	fail := func(err error) (string, bool, error) {
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		f := runtime.FailureOf(err, sessionv1.FailureKind_FAILURE_KIND_WORKSPACE)
		item.Failure = f.Proto()
		item.Text = item.Failure.Message // redacted, as it goes to every device
		put("failed")
		return "", false, runtime.Fail(f.Kind, f.Message)
	}
	if IsGroupSession(sess) {
		return e.prepareGroup(ctx, sess, step, put, fail)
	}

	if !worktree {
		cur := vcs.CurrentBranch(ctx, ws.Path)
		if step.Branch == "" || step.Branch == cur {
			step.Action = sessionv1.WorkspaceAction_WORKSPACE_ACTION_KEEP
			step.Branch = cur
			put("completed")
			return ws.Path, false, nil
		}
		step.Action = sessionv1.WorkspaceAction_WORKSPACE_ACTION_SWITCH
		step.PreviousBranch = cur
		put("running")
		if err := e.waitAndSwitchInPlaceBranch(ctx, sess.ProjectId, sess.SessionId, ws.Path, step); err != nil {
			return fail(err)
		}
		put("completed")
		return ws.Path, false, nil
	}

	base := strat.GetBaseRef()
	if strat.GetFromRemote() && !strings.HasPrefix(base, "origin/") {
		step.Action = sessionv1.WorkspaceAction_WORKSPACE_ACTION_FETCH
		put("running")
		fetched, err := e.vcs.FetchBase(ctx, ws.Path, base)
		if err != nil {
			return fail(err)
		}
		base = fetched
		step.BaseRef = base
	}
	step.Action = sessionv1.WorkspaceAction_WORKSPACE_ACTION_CREATE
	put("running")
	prepare := func(base string) (string, string, bool, error) {
		if wt := strat.GetWorktreePath(); wt != "" && !ownsWorktree(sess, wt) {
			// A fork works in its source's worktree, on its branch (docs/session-fork.md).
			return e.vcs.PrepareWorktreeAt(ctx, ws.Path, wt, sess.SessionId, base, strat.GetBranch())
		}
		return e.vcs.PrepareWorktree(ctx, ws.Path, sess.SessionId, base, strat.GetBranch())
	}
	wtPath, branch, created, err := prepare(base)
	var baseErr *vcs.BaseRefError
	if errors.As(err, &baseErr) && !strat.GetFromRemote() {
		fetchStart := time.Now()
		if localRef, remote, fErr := e.vcs.FetchRef(ctx, ws.Path, base); fErr == nil {
			e.log.Info("fetched the base ref", "session", sess.SessionId, "ref", base, "remote", remote, "took", time.Since(fetchStart).Round(time.Millisecond))
			wtPath, branch, created, err = prepare(localRef)
		} else {
			err = fErr
		}
	}
	if errors.As(err, &baseErr) {
		return fail(runtime.Fail(sessionv1.FailureKind_FAILURE_KIND_BASE_REF_UNAVAILABLE,
			fmt.Sprintf("Cannot create the worktree for project %q: base ref %q does not resolve to a commit in local repository %q%s.", sess.ProjectId, baseErr.Ref, ws.Path, baseErr.Upstream())))
	}
	if err != nil {
		return fail(err)
	}
	step.Branch, step.Path = branch, wtPath
	_, _ = e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(sess.SessionId)
		if err != nil {
			return err
		}
		if sNow.WorkspaceStrategy == nil {
			sNow.WorkspaceStrategy = &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE}
		}
		sNow.WorkspaceStrategy.WorktreePath = wtPath
		sNow.WorkspaceStrategy.Branch = branch
		sNow.WorkspaceStrategy.BaseRef = base
		return putSessionSynced(tx, sNow)
	})
	put("completed")
	return wtPath, created, nil
}

func (e *Engine) loadTurnAttachments(sessionID string, refs []*sessionv1.AttachmentRef) []runtime.TurnAttachment {
	var out []runtime.TurnAttachment
	for _, r := range refs {
		data, name, mime, err := e.st.GetBlob(r.BlobSha256)
		if err != nil {
			continue
		}
		if r.Name != "" {
			name = r.Name
		}
		if r.MimeType != "" {
			mime = r.MimeType
		}
		path := e.attachmentPath(sessionID)(&sessionv1.AttachmentRef{BlobSha256: r.BlobSha256, Name: name})
		if path == "" {
			continue
		}
		if sessionID != "" && runtime.IsOfficeFile(name) {
			data, err = os.ReadFile(path)
			if err != nil {
				continue
			}
		}
		out = append(out, runtime.TurnAttachment{
			Name:     name,
			MimeType: mime,
			Path:     path,
			Data:     data,
		})
	}
	return out
}

func (e *Engine) buildStartSpec(runCtx context.Context, sess *sessionv1.Session, workdir string, instCfg *sessionv1.ProviderInstanceConfig, curRun *sessionv1.Run, resumeCursor, resumeAtItemID string, forkOnResume bool) runtime.StartSpec {
	spec := runtime.StartSpec{
		SessionID:       sess.SessionId,
		Workdir:         workdir,
		Title:           sess.Title,
		Instance:        instCfg,
		Selection:       curRun.ModelSelection,
		EffectiveMode:   curRun.RuntimeMode,
		InteractionMode: curRun.InteractionMode,
		ResumeCursor:    resumeCursor,
		ResumeAtItemID:  resumeAtItemID,
		ForkOnResume:    forkOnResume,
		Gate:            e.makeGate(sess.SessionId, workdir),
		StartCtx:        runCtx,
	}
	parentID := store.SideOf(sess)
	spec.ReadOnly = parentID != ""
	if e.cfg.MCPServers != nil && !spec.ReadOnly {
		spec.MCPServers = e.cfg.MCPServers(sess.SessionId)
	}
	if e.cfg.SystemPrompt != nil && !spec.ReadOnly {
		spec.SystemPrompt = e.cfg.SystemPrompt(sess.SessionId)
	}
	if note := e.groupLayoutNote(cmp.Or(parentID, sess.SessionId)); note != "" {
		spec.SystemPrompt = strings.TrimSpace(spec.SystemPrompt + "\n\n" + note)
	}
	if e.cfg.OnLimits != nil {
		spec.Limits = func(l runtime.Limits) { e.cfg.OnLimits(sess, l) }
	}
	if e.cfg.ReadDirs != nil {
		spec.ReadDirs = e.cfg.ReadDirs(sess.ProjectId)
	}
	if e.cfg.ExtraEnv != nil && !spec.ReadOnly {
		spec.ExtraEnv = e.cfg.ExtraEnv(sess.SessionId)
	}
	if spec.ExtraEnv == nil {
		spec.ExtraEnv = map[string]string{}
	}
	if spec.ReadOnly {
		spec.ExtraEnv["GIT_OPTIONAL_LOCKS"] = "0" // git status writes no index
	}
	// The agent knows it is a Hermesh session; the hooks a user installed for
	// it then leave it alone, its machine handing it its messages (hermesh hook).
	if _, ok := spec.ExtraEnv["HERMESH_SESSION"]; !ok {
		spec.ExtraEnv["HERMESH_SESSION"] = sess.SessionId
	}
	if e.cfg.DataDir != "" {
		tmp := filepath.Join(e.cfg.DataDir, "sessions", sess.SessionId, "tmp")
		_ = os.MkdirAll(tmp, 0o700)
		if spec.ExtraEnv == nil {
			spec.ExtraEnv = map[string]string{}
		}
		for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
			if _, ok := spec.ExtraEnv[k]; !ok {
				spec.ExtraEnv[k] = tmp
			}
		}
	}
	return spec
}

func (e *Engine) driveRun(runCtx context.Context, sessionID, runID string, freshContext bool) {
	tl := runtime.NewTimeline(time.Now())
	if v, ok := e.runTimelines.LoadAndDelete(runID); ok {
		tl = v.(*runtime.Timeline)
	}
	var agent string
	startKind := "warm"
	defer func() { e.logStartTimeline(tl, sessionID, runID, agent, startKind, false) }()
	if runCtx.Err() != nil {
		e.finishRunInterrupted(sessionID, runID, "interrupted", nil, nil)
		return
	}

	sess, err := e.st.Session(sessionID)
	if err != nil {
		return
	}
	runs, _ := e.st.Runs(sessionID)
	var curRun *sessionv1.Run
	for _, r := range runs {
		if r.RunId == runID {
			curRun = r
			break
		}
	}
	if curRun == nil || curRun.Status != sessionv1.RunStatus_RUN_STATUS_RUNNING {
		return
	}

	tl.Mark("dispatch")
	// The folder is set up before the agent is started. Or beside it: a new session's worktree,
	// when its agent can be started in the folder while it is still empty (startsEarly).
	// wsDone: the folder is set up, or could not be (wsErr).
	var (
		workdir     string
		newWorktree bool // checked out just now
		wsErr       error
		wsReplaced  bool // git made the folder anew: an agent started in the old one is in none
		wsDone      = make(chan struct{})
	)
	initSess := sess
	earlyDir, early := e.startsEarly(initSess, curRun)
	if early {
		workdir = earlyDir
		before, _ := os.Stat(workdir)
		go func() {
			defer close(wsDone)
			at := time.Now()
			_, newWorktree, wsErr = e.prepareWorkspace(runCtx, initSess, runID)
			if after, err := os.Stat(workdir); wsErr == nil && (err != nil || !os.SameFile(before, after)) {
				wsReplaced = true
			}
			tl.Span("workspace", time.Since(at))
		}()
		defer func() { <-wsDone }()
	} else {
		workdir, newWorktree, wsErr = e.workdirForRun(runCtx, initSess, curRun, runs)
		close(wsDone)
		tl.Mark("workspace")
	}
	// workspaceFailed waits for the folder, and ends the run when it could not be set up.
	workspaceFailed := func() bool {
		<-wsDone
		if wsErr == nil {
			return false
		}
		if runCtx.Err() != nil {
			if e.bgCtx.Err() == nil {
				e.finishRunInterrupted(sessionID, runID, "interrupted", nil, nil)
			}
			return true
		}
		e.finishRunFailed(sessionID, runID, workspaceErrorCode, wsErr.Error(), runtime.FailureOf(wsErr, sessionv1.FailureKind_FAILURE_KIND_WORKSPACE))
		return true
	}
	if !early && workspaceFailed() {
		return
	}

	// The baseline checkpoint (ordinal 0) before the very first run, so even run 1 can be
	// rewound: taken while the agent starts, and waited for before the turn is attached.
	parentID := store.SideOf(sess)
	existingCkpts, _ := e.st.Checkpoints(sessionID)
	prevTreeOID := ""
	baseline := make(chan struct{})
	if parentID != "" { // it changes nothing there would be to go back to
		close(baseline)
	} else if len(existingCkpts) == 0 {
		go func() {
			defer close(baseline)
			if <-wsDone; wsErr != nil {
				return
			}
			ckptAt := time.Now()
			capture := func() (*sessionv1.Checkpoint, error) {
				if IsGroupSession(initSess) {
					return e.captureGroupCheckpoint(runCtx, initSess, newID("ckpt"), "", 0, newWorktree), nil
				}
				if newWorktree { // nothing has written to it yet: no file needs reading
					return e.vcs.CaptureNewWorktreeCheckpoint(runCtx, workdir, newID("ckpt"), sessionID)
				}
				return e.vcs.CaptureCheckpoint(runCtx, workdir, newID("ckpt"), sessionID, "", 0, "")
			}
			if baseCp, cpErr := capture(); cpErr == nil && baseCp != nil {
				prevTreeOID = baseCp.GitTreeOid
				_, _ = e.st.Mutate(func(tx *store.Tx) error { return tx.PutCheckpoint(baseCp) })
			}
			tl.Span("baseline_checkpoint", time.Since(ckptAt))
		}()
		defer func() { <-baseline }() // a run that ends early still waits for it, so nothing outlives the run
	} else {
		prevTreeOID = existingCkpts[len(existingCkpts)-1].GitTreeOid
		close(baseline)
	}

	runPrompt := agentPrompt(curRun.Prompt, curRun.Quotes)
	if shellCmd, isShell := shellShortcut(sess, curRun.GetAuthor(), curRun.Prompt); isShell {
		<-baseline
		var interrupted bool
		runPrompt, interrupted = e.execOwnerShellCommand(runCtx, sess, curRun, workdir, prevTreeOID, shellCmd)
		if interrupted {
			return
		}
	}

	instCfg, drv, err := e.resolveInstanceConfig(nil, sess.ProjectId, curRun.ModelSelection.GetInstanceId())
	if err != nil {
		e.finishRunFailed(sessionID, runID, "provider_unavailable", err.Error(), &runtime.Failure{
			Kind:    sessionv1.FailureKind_FAILURE_KIND_START_FAILED,
			Message: err.Error(),
		})
		return
	}
	if err := checkProviderInteractionMode(instCfg, curRun.InteractionMode); err != nil {
		e.finishRunFailed(sessionID, runID, "invalid_interaction_mode", err.Error(), runtime.FailureOf(err, sessionv1.FailureKind_FAILURE_KIND_INVALID_REQUEST))
		return
	}
	agent = instCfg.InstanceId
	caps := drv.Capabilities(instCfg.AcpFlavor)
	defer e.clearRetryWake(sessionID)

	var side *sideTurn
	if parentID != "" {
		if side, err = e.newSideTurn(sess, runs, curRun); err != nil {
			e.finishRunFailed(sessionID, runID, "session_start_failed", err.Error(), runtime.FailureOf(err, sessionv1.FailureKind_FAILURE_KIND_START_FAILED))
			return
		}
	}

	retryCount := 0
	var retryPromptOverride string
	for allowWarmLease := true; ; allowWarmLease = false {
		var currentPS *sessionv1.ProviderSession
		if sLatest, sErr := e.st.Session(sessionID); sErr == nil {
			sess = sLatest
		}
		if sess.ActiveProviderSessionId != "" {
			pss, _ := e.st.ProviderSessions(sessionID)
			for _, ps := range pss {
				if ps.ProviderSessionId == sess.ActiveProviderSessionId {
					currentPS = ps
					break
				}
			}
		}
		if side != nil && currentPS == nil {
			currentPS = side.forkOf(sessionID, instCfg)
		}
		var liveLease *runtime.LeaseEntry
		if allowWarmLease && currentPS != nil {
			liveLease = e.sup.Get(currentPS.ProviderSessionId)
			if liveLease != nil && liveLease.ShouldRetireNow(time.Now()) {
				liveLease = nil
			}
		}

		plan := DecideTransition(TransitionInput{
			CurrentBinding:      currentPS,
			LiveLease:           liveLease,
			NextSelection:       curRun.ModelSelection,
			NextEffectiveMode:   curRun.RuntimeMode,
			NextInteractionMode: curRun.InteractionMode,
			FreshContext:        freshContext,
			Capabilities:        caps,
		})

		var handoffPrefix string
		var activeLease *runtime.LeaseEntry
		var activePS *sessionv1.ProviderSession
		var resumeCursor string

		switch plan.Action {
		case TransitionReuseInPlace:
			activeLease = liveLease
			activePS = currentPS

		case TransitionSwitchInSession:
			prevSel := proto.Clone(liveLease.Selection).(*sessionv1.ModelSelection)
			if plan.ModelChanged || plan.OptionsChanged {
				if err := liveLease.Session.SetSelection(runCtx, curRun.ModelSelection); err != nil {
					e.sup.Detach(currentPS.ProviderSessionId, false)
					liveLease = nil
				} else {
					liveLease.Selection = proto.Clone(curRun.ModelSelection).(*sessionv1.ModelSelection)
				}
			}
			if liveLease != nil && plan.ModeChanged {
				if err := liveLease.Session.SetModes(runCtx, curRun.RuntimeMode, curRun.InteractionMode); err != nil {
					e.stopLeasePump(currentPS.ProviderSessionId, liveLease)
					e.sup.Detach(currentPS.ProviderSessionId, false)
					e.settleSessionBackgroundTasks(sessionID, currentPS.ProviderSessionId, "provider session replaced")
					liveLease = nil
				} else {
					liveLease.RuntimeMode = curRun.RuntimeMode
					liveLease.InteractionMode = curRun.InteractionMode
				}
			}
			if liveLease != nil {
				activeLease = liveLease
				activePS = currentPS
				if plan.ModelChanged {
					e.recordSwitchItem(sessionID, runID, prevSel, curRun.ModelSelection, "", "")
				}
			}
		}

		reusedWarmLease := activeLease != nil && isSubprocessCredentialDriver(activeLease.DriverKind)

		if activeLease == nil {
			if runCtx.Err() != nil {
				if e.bgCtx.Err() == nil {
					e.finishRunInterrupted(sessionID, runID, "interrupted", nil, nil)
				}
				return
			}
			if currentPS != nil {
				e.stopLeasePump(currentPS.ProviderSessionId, nil)
				e.sup.Detach(currentPS.ProviderSessionId, false)
			}
			e.settleSessionBackgroundTasks(sessionID, "", "provider session replaced")
			buildHandoff := func() string {
				if freshContext {
					return ""
				}
				if side != nil {
					return side.handoff()
				}
				priorItems, _ := e.st.TurnItems(sessionID)
				var historyItems []*sessionv1.TurnItem
				for _, it := range priorItems {
					if it.RunId != runID {
						historyItems = append(historyItems, it)
					}
				}
				priorReqs, _ := e.st.RuntimeRequests(sessionID)
				return BuildContextHandoffWithDetails(historyItems, existingCkpts, priorReqs, e.attachmentPath(sessionID), defaultHandoffBudgetChars)
			}

			resumeAtItemID := ""
			forkOnResume := false
			var unstartedPrompts []string
			if currentPS == nil && !freshContext {
				for _, pr := range priorUnexecutedRuns(runs, curRun) {
					unstartedPrompts = append(unstartedPrompts, pr.Prompt)
				}
			}
			if plan.Action == TransitionSpawnAndResume && currentPS != nil {
				resumeCursor = currentPS.ResumeCursor
				resumeAtItemID = currentPS.ResumeAtItemId
				forkOnResume = currentPS.ForkOnResume
				activePS = currentPS
			} else {
				if len(unstartedPrompts) == 0 || side != nil {
					handoffPrefix = buildHandoff()
				}
				activePS = &sessionv1.ProviderSession{
					ProviderSessionId: newID("ps"),
					SessionId:         sessionID,
					InstanceId:        instCfg.InstanceId,
					Driver:            instCfg.Driver,
					ProcessAlive:      true,
				}
			}

			startKind = "new"
			if resumeCursor != "" {
				startKind = "resume"
			}
			tl.Mark("plan")
			startAt := time.Now()
			spec := e.buildStartSpec(runCtx, sess, workdir, instCfg, curRun, resumeCursor, resumeAtItemID, forkOnResume)
			spec.Timeline = tl
			if early {
				spec.WorkdirReady = func(ctx context.Context) error {
					select {
					case <-wsDone:
						if wsErr == nil && wsReplaced {
							return errors.New("the session's folder was made anew")
						}
						return wsErr
					default:
					}
					select {
					case <-wsDone:
						if wsErr == nil && wsReplaced {
							return errors.New("the session's folder was made anew")
						}
						return wsErr
					case <-ctx.Done():
						return ctx.Err()
					}
				}
			}
			drvSess, startErr := drv.StartSession(e.bgCtx, spec)
			if early {
				early = false // a start tried again finds the folder set up
				failed := workspaceFailed()
				if (failed || wsReplaced) && drvSess != nil {
					_ = drvSess.ForceStop()
				}
				if failed {
					return
				}
				if wsReplaced {
					spec.WorkdirReady = nil
					startAt = time.Now()
					drvSess, startErr = drv.StartSession(e.bgCtx, spec)
				}
			}
			if startErr != nil && resumeCursor != "" && runCtx.Err() == nil && e.bgCtx.Err() == nil {
				startFail := runtime.FailureOf(startErr, sessionv1.FailureKind_FAILURE_KIND_START_FAILED)
				if !isPreservedResumeFailureKind(startFail.Kind) {
					// Native session cursor expired or cannot be resumed; self-heal by spawning a
					// fresh ProviderSession carrying the Hermesh transcript handoff.
					if currentPS != nil {
						_, _ = e.st.Mutate(func(tx *store.Tx) error {
							if ps, err := tx.GetProviderSession(currentPS.ProviderSessionId); err == nil {
								ps.ProcessAlive = false
								ps.ResumeAtItemId = ""
								ps.ForkOnResume = false
								_ = tx.PutProviderSession(ps)
							}
							return nil
						})
					}
					handoffPrefix = buildHandoff()
					plan.HandoffStrategy = "transcript_pack"
					resumeCursor = ""
					activePS = &sessionv1.ProviderSession{
						ProviderSessionId: newID("ps"),
						SessionId:         sessionID,
						InstanceId:        instCfg.InstanceId,
						Driver:            instCfg.Driver,
						ProcessAlive:      true,
					}
					startKind = "new"
					startAt = time.Now()
					spec = e.buildStartSpec(runCtx, sess, workdir, instCfg, curRun, "", "", false)
					spec.Timeline = tl
					drvSess, startErr = drv.StartSession(e.bgCtx, spec)
				}
			}
			if startErr != nil {
				if runCtx.Err() != nil {
					if e.bgCtx.Err() == nil {
						e.finishRunInterrupted(sessionID, runID, "interrupted", nil, nil)
					}
					return
				}
				startFail := runtime.FailureOf(startErr, sessionv1.FailureKind_FAILURE_KIND_START_FAILED)
				if maxAtt := e.turnRetryMaxAttempts(startFail, time.Since(startAt)); maxAtt > 0 && retryCount < maxAtt {
					<-baseline
					nextNote, ok := e.waitTurnAutoRetry(runCtx, sessionID, runID, curRun.Ordinal, workdir, prevTreeOID, startFail, startErr.Error(), retryCount, maxAtt)
					if !ok {
						return
					}
					retryCount++
					if resumeCursor != "" {
						retryPromptOverride = nextNote
					}
					continue
				}
				e.finishRunFailed(sessionID, runID, "session_start_failed", startErr.Error(), startFail)
				return
			}
			if runCtx.Err() != nil {
				_ = drvSess.ForceStop()
				if e.bgCtx.Err() == nil {
					e.finishRunInterrupted(sessionID, runID, "interrupted", nil, nil)
				}
				return
			}
			e.log.Info("agent started", "session", sessionID, "agent", instCfg.InstanceId, "resumed", resumeCursor != "", "took", time.Since(startAt).Round(time.Millisecond))
			activePS.ProcessAlive = true
			events, _ := e.st.Mutate(func(tx *store.Tx) error {
				sNow, err := tx.GetSession(sessionID)
				if err != nil {
					return err
				}
				sNow.ActiveProviderSessionId = activePS.ProviderSessionId
				if err := tx.PutProviderSession(activePS); err != nil {
					return err
				}
				return putSessionSynced(tx, sNow)
			})
			e.publish(events, nil)
			tl.Mark("bind")

			if handoffPrefix != "" || (currentPS != nil && currentPS.ProviderSessionId != activePS.ProviderSessionId) {
				var fromSel *sessionv1.ModelSelection
				if liveLease != nil {
					fromSel = liveLease.Selection
				} else {
					for i := len(runs) - 1; i >= 0; i-- {
						if runs[i].RunId != runID && runs[i].ModelSelection != nil {
							fromSel = runs[i].ModelSelection
							break
						}
					}
				}
				if (fromSel != nil && !SelectionsEqual(fromSel, curRun.ModelSelection)) || plan.HandoffStrategy != "" || (currentPS != nil && currentPS.ProviderSessionId != activePS.ProviderSessionId) {
					e.recordSwitchItem(sessionID, runID, fromSel, curRun.ModelSelection, plan.HandoffStrategy, handoffPrefix)
				}
			}

			activeLease = &runtime.LeaseEntry{
				ProviderSessionID: activePS.ProviderSessionId,
				SessionID:         sessionID,
				InstanceID:        instCfg.InstanceId,
				DriverKind:        instCfg.Driver,
				Selection:         proto.Clone(curRun.ModelSelection).(*sessionv1.ModelSelection),
				RuntimeMode:       curRun.RuntimeMode,
				InteractionMode:   curRun.InteractionMode,
				Session:           drvSess,
			}
			<-baseline // registered, an idle lease may be reaped: only once the turn can attach
			e.sup.Register(activeLease)
			e.startLeasePump(activeLease, workdir)
		}

		<-baseline
		tl.Mark("baseline_wait")
		pump := e.ensureLeasePump(activeLease, workdir)
		turn := pump.attachTurn(runID, curRun.Ordinal, workdir, prevTreeOID, reusedWarmLease)
		pump.mu.Lock()
		turn.canAutoRetry = true
		turn.retryCount = retryCount
		turn.attemptStartedAt = time.Now()
		turn.startKind = startKind
		pump.mu.Unlock()
		turn.timeline.Store(tl)
		activeLease.SetInTurn(true)

		var postRewindNotice string
		_, _ = e.st.Mutate(func(tx *store.Tx) error {
			if ps, psErr := tx.GetProviderSession(activePS.ProviderSessionId); psErr == nil && ps.PostRewindNotice != "" {
				postRewindNotice = ps.PostRewindNotice
				ps.PostRewindNotice = ""
				_ = tx.PutProviderSession(ps)
			}
			rNow, err := tx.GetRun(runID)
			if err != nil {
				return err
			}
			rNow.ProviderSessionId = activePS.ProviderSessionId
			rNow.HandoffSummary = handoffPrefix
			return tx.PutRun(rNow)
		})
		tl.Mark("attach")

		promptToSend := runPrompt
		turnAttachments := curRun.Attachments
		if retryPromptOverride != "" && plan.Action == TransitionSpawnAndResume && resumeCursor != "" {
			promptToSend = retryPromptOverride
		} else {
			if !freshContext && handoffPrefix == "" {
				unexecuted := priorUnexecutedRuns(runs, curRun)
				if len(unexecuted) > 0 {
					var parts []string
					appendDedup := func(s string) {
						trimmed := strings.TrimSpace(s)
						if trimmed == "" {
							return
						}
						if len(parts) > 0 && strings.TrimSpace(parts[len(parts)-1]) == trimmed {
							return
						}
						parts = append(parts, s)
					}
					var mergedAtts []*sessionv1.AttachmentRef
					seenBlob := map[string]bool{}
					for _, pr := range unexecuted {
						appendDedup(agentPrompt(pr.Prompt, pr.Quotes))
						for _, att := range pr.Attachments {
							if att.GetBlobSha256() != "" && !seenBlob[att.BlobSha256] {
								seenBlob[att.BlobSha256] = true
								mergedAtts = append(mergedAtts, att)
							}
						}
					}
					appendDedup(runPrompt)
					if len(parts) > 0 {
						promptToSend = strings.Join(parts, "\n\n")
					}
					if len(mergedAtts) > 0 {
						for _, att := range curRun.Attachments {
							if att.GetBlobSha256() == "" || !seenBlob[att.BlobSha256] {
								if att.GetBlobSha256() != "" {
									seenBlob[att.BlobSha256] = true
								}
								mergedAtts = append(mergedAtts, att)
							}
						}
						turnAttachments = mergedAtts
					}
				}
			}
			if postRewindNotice != "" {
				promptToSend = postRewindNotice + "\n\n" + promptToSend
			}
			if side != nil {
				promptToSend = side.preamble(activePS, handoffPrefix != "") + "\n\n" + promptToSend
			}
			if handoffPrefix != "" {
				promptToSend = handoffPrefix + "\n\n" + promptToSend
			}
		}

		// Stopped while the agent started (a steer or an interrupt that found no agent
		// to tell yet): the turn is not sent, or it would run on with no one waiting.
		if runCtx.Err() != nil {
			if e.bgCtx.Err() == nil && pump.clearActiveIf(runID) {
				activeLease.SetInTurn(false)
				cp, cumStat := e.captureTurnCheckpoint(sessionID, runID, curRun.Ordinal, workdir, prevTreeOID)
				e.finishRunInterrupted(sessionID, runID, "interrupted", cp, cumStat)
			}
			return
		}
		if err := activeLease.Session.StartTurn(runCtx, runtime.TurnInput{
			RunID:           runID,
			Prompt:          promptToSend,
			HandoffPrefix:   handoffPrefix,
			Attachments:     e.loadTurnAttachments(sessionID, turnAttachments),
			Selection:       curRun.ModelSelection,
			EffectiveMode:   curRun.RuntimeMode,
			InteractionMode: curRun.InteractionMode,
		}); err != nil {
			pump.clearActiveIf(runID)
			activeLease.SetInTurn(false)
			e.stopLeasePump(activePS.ProviderSessionId, activeLease)
			e.sup.DetachSession(activePS.ProviderSessionId, activeLease.Session, false)
			e.settleSessionBackgroundTasks(sessionID, activePS.ProviderSessionId, "turn failed to start")
			f := runtime.FailureOf(err, sessionv1.FailureKind_FAILURE_KIND_UNKNOWN)
			if reusedWarmLease && allowWarmLease && runCtx.Err() == nil && e.bgCtx.Err() == nil && (isCredentialFailureKind(f.GetKind()) || f.GetKind() == sessionv1.FailureKind_FAILURE_KIND_NETWORK) {
				continue
			}
			if maxAtt := e.turnRetryMaxAttempts(f, 0); maxAtt > 0 && retryCount < maxAtt && runCtx.Err() == nil && e.bgCtx.Err() == nil {
				nextNote, ok := e.waitTurnAutoRetry(runCtx, sessionID, runID, curRun.Ordinal, workdir, prevTreeOID, f, err.Error(), retryCount, maxAtt)
				if !ok {
					return
				}
				retryCount++
				retryPromptOverride = nextNote
				continue
			}
			e.finishRunFailed(sessionID, runID, "turn_start_failed", err.Error(), f)
			return
		}
		tl.Mark("turn_send")
		if side != nil {
			side.told()
		}
		e.drainPendingSteerRuns(runCtx, sessionID, runID, activeLease)

		select {
		case <-turn.doneCh:
			if turn.retryFreshLease.Load() && allowWarmLease && runCtx.Err() == nil && e.bgCtx.Err() == nil {
				continue
			}
			if turn.retryAuto.Load() && runCtx.Err() == nil && e.bgCtx.Err() == nil {
				f := turn.retryFailure
				if f == nil {
					f = runtime.FailureOf(errors.New(turn.retryErrorMsg), sessionv1.FailureKind_FAILURE_KIND_UNKNOWN)
				}
				maxAtt := max(1, e.turnRetryMaxAttempts(f, time.Since(turn.attemptStartedAt)))
				nextNote, ok := e.waitTurnAutoRetry(runCtx, sessionID, runID, curRun.Ordinal, workdir, prevTreeOID, f, turn.retryErrorMsg, retryCount, maxAtt)
				if !ok {
					return
				}
				retryCount++
				retryPromptOverride = nextNote
				continue
			}
			return
		case <-runCtx.Done():
			if e.bgCtx.Err() != nil {
				return
			}
			if pump.clearActiveIf(runID) {
				activeLease.SetInTurn(false)
				// A stop that found no agent to tell (it was starting just then) left the
				// sent turn running: the agent goes with it, not to hold up the next.
				if e.sup.Get(activePS.ProviderSessionId) == activeLease {
					e.stopLeasePump(activePS.ProviderSessionId, activeLease)
					e.sup.DetachSession(activePS.ProviderSessionId, activeLease.Session, true)
				}
				cp, cumStat := e.captureTurnCheckpoint(sessionID, runID, curRun.Ordinal, workdir, prevTreeOID)
				e.finishRunInterrupted(sessionID, runID, "interrupted", cp, cumStat)
			}
			return
		}
	}
}

// startsEarly: the run is a new session's first, in a worktree still to be made, by an agent
// whose process can be started before its folder is set up (runtime.EarlyStarter). The
// worktree's folder is made here, empty: only then is it known to be the session's own.
func (e *Engine) startsEarly(sess *sessionv1.Session, run *sessionv1.Run) (string, bool) {
	if store.SideOf(sess) != "" || run.Ordinal != 1 || sess.ActiveProviderSessionId != "" || sess.GetWorkspaceStrategy().GetMode() != identityv1.Workspace_WORKSPACE_WORKTREE {
		return "", false
	}
	if _, isShell := ParseShellShortcut(run.GetAuthor(), run.Prompt); isShell {
		return "", false
	}
	instCfg, drv, err := e.resolveInstanceConfig(nil, sess.ProjectId, run.ModelSelection.GetInstanceId())
	if err != nil {
		return "", false
	}
	if es, ok := drv.(runtime.EarlyStarter); !ok || !es.StartsEarly(instCfg) {
		return "", false
	}
	ws, err := e.st.Workspace(sess.ProjectId)
	if err != nil {
		return "", false
	}
	wtDir := e.vcs.WorktreePathForRepo(ws.Path, sess.SessionId)
	if IsGroupSession(sess) {
		wtDir = e.groupWorkspaceDir(sess)
	}
	if err := os.MkdirAll(filepath.Dir(wtDir), 0o755); err != nil {
		return "", false
	}
	if err := os.Mkdir(wtDir, 0o755); err != nil {
		return "", false
	}
	return wtDir, true
}

// logStartTimeline says, once, how long each phase of starting a run took: in the log, and in
// hermesh_run_start_seconds. output: the agent's first output came (the total is to it).
func (e *Engine) logStartTimeline(tl *runtime.Timeline, sessionID, runID, agent, kind string, output bool) {
	phases, spans, events, total, ok := tl.Finish()
	if !ok || agent == "" {
		return
	}
	observe := func(phase string, took time.Duration) {
		metrics.Default.Histogram(`hermesh_run_start_seconds{agent="` + agent + `",start="` + kind + `",phase="` + phase + `"}`).Observe(took)
	}
	group := func(ps []runtime.TimelinePhase, observed bool) []any {
		var attrs []any
		for _, p := range ps {
			if observed {
				observe(p.Name, p.Took)
			}
			attrs = append(attrs, slog.Duration(p.Name, p.Took.Round(100*time.Microsecond)))
		}
		return attrs
	}
	if output {
		observe("total", total)
	}
	e.log.Info("run start timeline", "session", sessionID, "run", runID, "agent", agent, "start", kind, "output", output,
		"total", total.Round(time.Millisecond), slog.Group("phases", group(phases, true)...), slog.Group("spans", group(spans, true)...), slog.Group("at", group(events, false)...))
}

// drainPendingSteerRuns injects any same-selection steering prompts that arrived while the
// workspace or provider process was still starting up right after StartTurn attaches.
func (e *Engine) drainPendingSteerRuns(ctx context.Context, sessionID, activeRunID string, lease *runtime.LeaseEntry) {
	if lease == nil || lease.Session == nil || !lease.Session.Alive() {
		return
	}
	for {
		unlock := e.lockSession(sessionID)
		sess, err := e.st.Session(sessionID)
		if err != nil || sess.ActiveRunId != activeRunID || sess.Status != sessionv1.SessionStatus_SESSION_STATUS_RUNNING || sess.PendingRequestId != "" {
			unlock()
			return
		}
		runs, _ := e.st.Runs(sessionID)
		var qRun *sessionv1.Run
		for _, r := range runs {
			if r.Status == sessionv1.RunStatus_RUN_STATUS_QUEUED {
				qRun = r
				break
			}
		}
		if qRun == nil || qRun.Intent != sessionv1.DispatchIntent_DISPATCH_INTENT_STEER {
			unlock()
			return
		}
		_, isShell := shellShortcut(sess, qRun.GetAuthor(), qRun.Prompt)
		if isShell || (qRun.ModelSelection != nil && !SelectionsEqual(lease.Selection, qRun.ModelSelection)) {
			unlock()
			return
		}
		if sErr := lease.Session.Steer(ctx, agentPrompt(qRun.Prompt, qRun.Quotes), e.loadTurnAttachments(sessionID, qRun.Attachments)); sErr != nil {
			unlock()
			return
		}
		e.notePumpActivity(lease.ProviderSessionID)
		events, mErr := e.st.Mutate(func(tx *store.Tx) error {
			sNow, gErr := tx.GetSession(sessionID)
			if gErr != nil {
				return gErr
			}
			sNow.QueueHeld = false
			qRun.Status = sessionv1.RunStatus_RUN_STATUS_CANCELLED
			qRun.CompletedAt = timestamppb.Now()
			_ = tx.PutRun(qRun)
			item := promoteQueuedRunItemTx(tx, sessionID, activeRunID, qRun)
			rem, _ := tx.QueuedRuns(sessionID)
			sNow.QueuedRunCount = uint32(len(rem))
			_ = putSessionSynced(tx, sNow)
			return tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sessionID,
				Type:      "queue.promoted",
				Session:   sNow,
				Run:       qRun,
				Item:      item,
			})
		})
		unlock()
		if mErr != nil {
			return
		}
		e.publish(events, nil)
	}
}

func (e *Engine) captureTurnCheckpoint(sessionID, runID string, ordinal uint32, workdir, prevTreeOID string) (*sessionv1.Checkpoint, *sessionv1.DiffStat) {
	if e.bgCtx.Err() != nil || workdir == "" {
		return nil, nil
	}
	existingCkpts, _ := e.st.Checkpoints(sessionID)
	sess, err := e.st.Session(sessionID)
	if err == nil && store.SideOf(sess) != "" {
		return nil, nil
	}
	if err == nil && IsGroupSession(sess) {
		cp := e.captureGroupCheckpoint(e.bgCtx, sess, newID("ckpt"), runID, ordinal, false)
		e.pinTurnImages(e.bgCtx, sessionID, runID, ordinal, workdir, "")
		if cp == nil {
			return nil, nil
		}
		if len(existingCkpts) > 0 && existingCkpts[0].RunOrdinal == 0 {
			return cp, e.groupChangedSince(e.bgCtx, sess, existingCkpts[0], cp)
		}
		return cp, summarizeDiffFiles(cp.Files)
	}
	prevHeadOID := ""
	if len(existingCkpts) > 0 {
		prevHeadOID = existingCkpts[len(existingCkpts)-1].HeadOid
	}
	cp, cpErr := e.vcs.CaptureCheckpointFromPrev(e.bgCtx, workdir, newID("ckpt"), sessionID, runID, ordinal, prevTreeOID, prevHeadOID)
	treeOID := ""
	if cpErr == nil && cp != nil {
		treeOID = cp.GitTreeOid
	}
	e.pinTurnImages(e.bgCtx, sessionID, runID, ordinal, workdir, treeOID)
	if cpErr != nil || cp == nil {
		return nil, nil
	}
	var cumStat *sessionv1.DiffStat
	baseTree := ""
	if len(existingCkpts) > 0 && existingCkpts[0].RunOrdinal == 0 {
		baseTree = existingCkpts[0].GitTreeOid
	}
	if baseTree != "" {
		if _, files, dErr := e.vcs.DiffTreesAt(e.bgCtx, workdir, baseTree, cp.GitTreeOid, "", true); dErr == nil {
			cumStat = summarizeDiffFiles(files)
		}
	} else {
		cumStat = summarizeDiffFiles(cp.Files)
	}
	return cp, cumStat
}

func isSubprocessCredentialDriver(driverKind string) bool {
	switch driverKind {
	case "", "her", "scripted", "fake":
		return false
	default:
		return true
	}
}

func isCredentialFailureKind(k sessionv1.FailureKind) bool {
	return k == sessionv1.FailureKind_FAILURE_KIND_QUOTA || k == sessionv1.FailureKind_FAILURE_KIND_AUTH
}

func isAutoRetryableTurnFailure(f *runtime.Failure) bool {
	if f == nil {
		return false
	}
	return f.Kind == sessionv1.FailureKind_FAILURE_KIND_RATE_LIMIT ||
		f.Kind == sessionv1.FailureKind_FAILURE_KIND_NETWORK ||
		runtime.IsServiceBusyFailure(f)
}

func isPreservedResumeFailureKind(k sessionv1.FailureKind) bool {
	switch k {
	case sessionv1.FailureKind_FAILURE_KIND_AUTH,
		sessionv1.FailureKind_FAILURE_KIND_QUOTA,
		sessionv1.FailureKind_FAILURE_KIND_RATE_LIMIT,
		sessionv1.FailureKind_FAILURE_KIND_NETWORK,
		sessionv1.FailureKind_FAILURE_KIND_PROVIDER_ERROR:
		return true
	default:
		return false
	}
}

func shouldRecycleLeaseOnFailure(k sessionv1.FailureKind) bool {
	switch k {
	case sessionv1.FailureKind_FAILURE_KIND_NETWORK,
		sessionv1.FailureKind_FAILURE_KIND_AGENT_CRASHED,
		sessionv1.FailureKind_FAILURE_KIND_RESUME_REJECTED:
		return true
	default:
		return false
	}
}

func (e *Engine) turnRetryMaxAttempts(f *runtime.Failure, attemptElapsed time.Duration) int {
	if e.retryDelay() <= 0 || !isAutoRetryableTurnFailure(f) {
		return 0
	}
	if f.GetKind() == sessionv1.FailureKind_FAILURE_KIND_NETWORK && attemptElapsed >= 2*time.Minute {
		return 1
	}
	return len(turnRetryFactors)
}

func (e *Engine) turnRetryWait(k sessionv1.FailureKind, attempt int) time.Duration {
	base := e.retryDelay()
	if base <= 0 || attempt < 0 || attempt >= len(turnRetryFactors) {
		return 0
	}
	if k == sessionv1.FailureKind_FAILURE_KIND_NETWORK && base > 5*time.Second {
		base = 5 * time.Second
	}
	return base * turnRetryFactors[attempt]
}

func (e *Engine) shouldAutoRetryTurn(cur *activeTurnHandle, f *runtime.Failure) bool {
	if cur == nil || f == nil || e.bgCtx.Err() != nil {
		return false
	}
	if !cur.canAutoRetry {
		return false
	}
	maxAtt := e.turnRetryMaxAttempts(f, time.Since(cur.attemptStartedAt))
	return maxAtt > 0 && cur.retryCount < maxAtt
}

func (e *Engine) retryWakeCh(sessionID string) chan struct{} {
	e.mu.Lock()
	defer e.mu.Unlock()
	ch := e.retryWakes[sessionID]
	if ch == nil {
		ch = make(chan struct{}, 1)
		e.retryWakes[sessionID] = ch
	}
	return ch
}

func (e *Engine) wakeRetryWait(sessionID string) {
	e.mu.Lock()
	ch := e.retryWakes[sessionID]
	e.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (e *Engine) clearRetryWake(sessionID string) {
	e.mu.Lock()
	delete(e.retryWakes, sessionID)
	e.mu.Unlock()
}

func (e *Engine) waitTurnAutoRetry(runCtx context.Context, sessionID, runID string, ordinal uint32, workdir, prevTreeOID string, f *runtime.Failure, fallbackMsg string, retryCount, maxRetries int) (string, bool) {
	wait := e.turnRetryWait(f.Kind, retryCount)
	in := strings.TrimSuffix(wait.String(), "m0s")
	if in != wait.String() {
		in += "m"
	}
	baseMsg := strings.TrimSpace(cmp.Or(f.Message, fallbackMsg))
	msg := fmt.Sprintf("%s (retrying in %s, %d of %d)", baseMsg, in, retryCount+1, maxRetries)
	pf := f.Proto()
	pf.Hint = "the machine retries the turn by itself; wait for the turn to end instead of sending the message again"
	statusHint := fmt.Sprintf("retrying in %s (%d of %d)", in, retryCount+1, maxRetries)
	switch {
	case runtime.IsServiceBusyFailure(f):
		statusHint = fmt.Sprintf("service busy, retrying in %s (%d of %d)", in, retryCount+1, maxRetries)
	case f.GetKind() == sessionv1.FailureKind_FAILURE_KIND_RATE_LIMIT:
		statusHint = fmt.Sprintf("rate limited, retrying in %s (%d of %d)", in, retryCount+1, maxRetries)
	case f.GetKind() == sessionv1.FailureKind_FAILURE_KIND_NETWORK:
		statusHint = fmt.Sprintf("connection interrupted, retrying in %s (%d of %d)", in, retryCount+1, maxRetries)
	}

	evs, _ := e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(sessionID)
		if err != nil {
			return err
		}
		if sNow.Progress == nil {
			sNow.Progress = &sessionv1.SessionProgress{}
		}
		now := timestamppb.Now()
		errItem := &sessionv1.TurnItem{
			ItemId:    newID("err"),
			SessionId: sessionID,
			RunId:     runID,
			Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_ERROR,
			Status:    "retrying",
			Text:      msg,
			Failure:   pf,
			CreatedAt: now,
		}
		if err := tx.PutTurnItem(errItem); err != nil {
			return err
		}
		if sNow.Progress.QuietSince == nil {
			sNow.Progress.QuietSince = now
		}
		sNow.Progress.CurrentTool = statusHint
		if err := putSessionSynced(tx, sNow); err != nil {
			return err
		}
		return tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: sessionID,
			Type:      "item.created",
			Session:   sNow,
			Item:      errItem,
		})
	})
	e.publish(evs, nil)

	wakeCh := e.retryWakeCh(sessionID)
	timer := time.NewTimer(wait)
	select {
	case <-timer.C:
	case <-wakeCh:
		timer.Stop()
	case <-e.bgCtx.Done():
		timer.Stop()
		return "", false
	case <-runCtx.Done():
		timer.Stop()
		if e.bgCtx.Err() == nil {
			cp, cumStat := e.captureTurnCheckpoint(sessionID, runID, ordinal, workdir, prevTreeOID)
			e.finishRunInterrupted(sessionID, runID, "interrupted", cp, cumStat)
		}
		return "", false
	}

	clearEvs, _ := e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(sessionID)
		if err != nil || sNow.Progress == nil {
			return nil
		}
		changed := false
		if sNow.Progress.QuietSince != nil {
			sNow.Progress.QuietSince = nil
			changed = true
		}
		if sNow.Progress.CurrentTool == statusHint {
			sNow.Progress.CurrentTool = ""
			changed = true
		}
		if !changed {
			return nil
		}
		if err := putSessionSynced(tx, sNow); err != nil {
			return err
		}
		return tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: sessionID,
			Type:      "session.updated",
			Session:   sNow,
		})
	})
	e.publish(clearEvs, nil)

	if runtime.IsServiceBusyFailure(f) {
		return serviceBusyRetryNote, true
	}
	if f.GetKind() == sessionv1.FailureKind_FAILURE_KIND_RATE_LIMIT {
		return rateLimitRetryNote, true
	}
	return networkRetryNote, true
}

type activeTurnHandle struct {
	runID            string
	ordinal          uint32
	workdir          string
	prevTreeOID      string
	segmentSeq       uint32
	awaitingWakeup   bool
	reusedWarmLease  bool
	canAutoRetry     bool
	retryCount       int
	attemptStartedAt time.Time
	startKind        string                           // how the run's agent was started: new, resume, warm
	timeline         atomic.Pointer[runtime.Timeline] // until the turn's first output
	hadActivity      atomic.Bool
	retryFreshLease  atomic.Bool
	retryAuto        atomic.Bool
	retryFailure     *runtime.Failure
	retryErrorMsg    string
	lastResultText   string
	wokeAt           time.Time // when a wakeup last resumed the run
	awaitedDoneAt    time.Time // when the last of its awaited background tasks ended while it ran
	heldPlan         *sessionv1.PlanReviewPayload
	heldQuestion     *sessionv1.UserInputPayload
	doneCh           chan struct{}
	doneOnce         sync.Once
}

func (h *activeTurnHandle) closeDone() {
	if h != nil {
		h.doneOnce.Do(func() { close(h.doneCh) })
	}
}

type leasePump struct {
	lease            *runtime.LeaseEntry
	stopCh           chan struct{}
	wakeCh           chan struct{}
	stopOnce         sync.Once
	mu               sync.Mutex
	workdir          string
	active           *activeTurnHandle
	itemScopes       map[string]string
	lastWake         string
	lastWakeRunID    string
	handoffTimer     *time.Timer
	handoffStartedAt time.Time
}

func (p *leasePump) stop() {
	if p != nil {
		p.cancelHandoffTimer()
		p.stopOnce.Do(func() { close(p.stopCh) })
	}
}

func (p *leasePump) cancelHandoffTimer() {
	p.mu.Lock()
	if p.handoffTimer != nil {
		p.handoffTimer.Stop()
		p.handoffTimer = nil
	}
	p.handoffStartedAt = time.Time{}
	p.mu.Unlock()
}

func (p *leasePump) setAwaitingWakeup(runID string, v bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active == nil || p.active.runID != runID {
		return false
	}
	p.active.awaitingWakeup = v
	if !v && p.handoffTimer != nil {
		p.handoffTimer.Stop()
		p.handoffTimer = nil
		p.handoffStartedAt = time.Time{}
	}
	return true
}

func (p *leasePump) isAwaitingWakeup(runID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.active != nil && p.active.runID == runID && p.active.awaitingWakeup
}

func (p *leasePump) resumeActiveWakeup() *activeTurnHandle {
	p.mu.Lock()
	cur := p.active
	resumed := false
	if cur != nil && cur.awaitingWakeup {
		cur.awaitingWakeup = false
		cur.wokeAt = time.Now()
		resumed = true
		if p.handoffTimer != nil {
			p.handoffTimer.Stop()
			p.handoffTimer = nil
		}
		p.handoffStartedAt = time.Time{}
	}
	p.mu.Unlock()
	if resumed {
		p.lease.SetInTurn(true)
	}
	return cur
}

func (p *leasePump) takeActiveIf(runID string) *activeTurnHandle {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active != nil && p.active.runID == runID {
		cur := p.active
		p.active = nil
		if p.handoffTimer != nil {
			p.handoffTimer.Stop()
			p.handoffTimer = nil
		}
		p.handoffStartedAt = time.Time{}
		return cur
	}
	return nil
}

func (p *leasePump) takeAwaitingIf(runID string) *activeTurnHandle {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active != nil && p.active.runID == runID && p.active.awaitingWakeup {
		cur := p.active
		p.active = nil
		if p.handoffTimer != nil {
			p.handoffTimer.Stop()
			p.handoffTimer = nil
		}
		p.handoffStartedAt = time.Time{}
		return cur
	}
	return nil
}

func (p *leasePump) attachTurn(runID string, ordinal uint32, workdir, prevTreeOID string, reusedWarmLease bool) *activeTurnHandle {
	p.mu.Lock()
	defer p.mu.Unlock()
	if workdir != "" {
		p.workdir = workdir
	}
	if p.active != nil && p.active.runID == runID {
		p.active.ordinal = ordinal
		p.active.prevTreeOID = prevTreeOID
		if reusedWarmLease {
			p.active.reusedWarmLease = true
		}
		if workdir != "" {
			p.active.workdir = workdir
		}
		return p.active
	}
	h := &activeTurnHandle{
		runID:           runID,
		ordinal:         ordinal,
		workdir:         p.workdir,
		prevTreeOID:     prevTreeOID,
		reusedWarmLease: reusedWarmLease,
		doneCh:          make(chan struct{}),
	}
	p.active = h
	if p.wakeCh != nil {
		select {
		case p.wakeCh <- struct{}{}:
		default:
		}
	}
	return h
}

func (p *leasePump) getActive() *activeTurnHandle {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.active
}

func (p *leasePump) takeActive() *activeTurnHandle {
	p.mu.Lock()
	defer p.mu.Unlock()
	cur := p.active
	p.active = nil
	if p.handoffTimer != nil {
		p.handoffTimer.Stop()
		p.handoffTimer = nil
	}
	p.handoffStartedAt = time.Time{}
	return cur
}

func (p *leasePump) clearActiveIf(runID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active != nil && p.active.runID == runID {
		cur := p.active
		p.active = nil
		if p.handoffTimer != nil {
			p.handoffTimer.Stop()
			p.handoffTimer = nil
		}
		p.handoffStartedAt = time.Time{}
		cur.closeDone()
		return true
	}
	return false
}

func (p *leasePump) rememberScopedItem(nativeID, scopedID string) {
	if nativeID == "" || scopedID == "" {
		return
	}
	p.mu.Lock()
	p.itemScopes[nativeID] = scopedID
	p.mu.Unlock()
}

func (p *leasePump) lookupScopedItem(nativeID string) string {
	if nativeID == "" {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.itemScopes[nativeID]
}

func (e *Engine) startLeasePump(lease *runtime.LeaseEntry, workdir string) *leasePump {
	e.mu.Lock()
	if existing := e.pumps[lease.ProviderSessionID]; existing != nil && existing.lease == lease {
		e.mu.Unlock()
		return existing
	}
	pump := &leasePump{
		lease:      lease,
		stopCh:     make(chan struct{}),
		wakeCh:     make(chan struct{}, 1),
		workdir:    workdir,
		itemScopes: map[string]string{},
	}
	e.pumps[lease.ProviderSessionID] = pump
	e.mu.Unlock()

	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		e.runLeasePump(pump)
	}()
	return pump
}

func (e *Engine) stopLeasePump(psID string, lease *runtime.LeaseEntry) {
	if psID == "" {
		return
	}
	e.mu.Lock()
	p := e.pumps[psID]
	if p != nil && (lease == nil || p.lease == lease) {
		delete(e.pumps, psID)
	} else {
		p = nil
	}
	e.mu.Unlock()
	if p != nil {
		p.stop()
	}
}

func (e *Engine) ensureLeasePump(lease *runtime.LeaseEntry, workdir string) *leasePump {
	return e.startLeasePump(lease, workdir)
}

func (e *Engine) getLeasePump(psID string) *leasePump {
	if psID == "" {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pumps[psID]
}

func (e *Engine) notePumpActivity(psID string) {
	if p := e.getLeasePump(psID); p != nil {
		if cur := p.getActive(); cur != nil {
			cur.hadActivity.Store(true)
		}
	}
}

// ensureContinuationTurn attaches to an already-active run on pump's session or
// spawns a system-authored Continuation Run when out-of-turn agent work arrives
// on an already-idle session.
func (e *Engine) ensureContinuationTurn(pump *leasePump) *activeTurnHandle {
	if cur := pump.resumeActiveWakeup(); cur != nil {
		return cur
	}
	sessionID := pump.lease.SessionID
	unlock := e.lockSession(sessionID)

	if cur := pump.resumeActiveWakeup(); cur != nil {
		unlock()
		return cur
	}
	sess, err := e.st.Session(sessionID)
	if err != nil || sess.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
		unlock()
		return nil
	}
	existingCkpts, _ := e.st.Checkpoints(sessionID)
	prevTreeOID := ""
	if len(existingCkpts) > 0 {
		prevTreeOID = existingCkpts[len(existingCkpts)-1].GitTreeOid
	}
	pump.mu.Lock()
	workdir := pump.workdir
	wakeReason := pump.lastWake
	wakeRunID := pump.lastWakeRunID
	pump.mu.Unlock()
	if workdir == "" {
		workdir, _ = e.resolveWorkdir(sess)
	}
	if wakeReason == "" {
		wakeReason = "background_task"
	}

	// If a foreground run was just dispatched and holds ActiveRunId, attach to it.
	if sess.ActiveRunId != "" {
		r, rErr := e.st.Run(sess.ActiveRunId)
		ord := sess.GetProgress().GetTurnCount()
		if rErr == nil {
			ord = r.Ordinal
		}
		h := pump.attachTurn(sess.ActiveRunId, ord, workdir, prevTreeOID, false)
		pump.lease.SetInTurn(true)
		unlock()
		return h
	}

	var contRun *sessionv1.Run
	events, mErr := e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(sessionID)
		if err != nil {
			return err
		}
		if sNow.Progress == nil {
			sNow.Progress = &sessionv1.SessionProgress{}
		}
		supReq, supItem, err := dismissPendingRequestTx(tx, sNow, nil)
		if err != nil {
			return err
		}
		now := timestamppb.Now()
		sNow.Error = ""
		sNow.Result = ""
		sNow.Progress.LastFailure = nil
		sNow.Progress.TurnCount++
		sNow.Progress.LastMessageExcerpt = "" // what the agent says in this turn
		sNow.Progress.TurnStartedAt = now
		contRun = &sessionv1.Run{
			RunId:             newID("run"),
			SessionId:         sessionID,
			Ordinal:           sNow.Progress.TurnCount,
			Status:            sessionv1.RunStatus_RUN_STATUS_RUNNING,
			Author:            &sessionv1.Actor{Kind: sessionv1.ActorKind_ACTOR_KIND_SYSTEM, Id: "background", Label: "Background"},
			WakeReason:        wakeReason,
			Intent:            sessionv1.DispatchIntent_DISPATCH_INTENT_START,
			ModelSelection:    proto.Clone(sNow.ModelSelection).(*sessionv1.ModelSelection),
			RuntimeMode:       sNow.EffectiveRuntimeMode,
			InteractionMode:   sNow.InteractionMode,
			ProviderSessionId: pump.lease.ProviderSessionID,
			CreatedAt:         now,
			StartedAt:         now,
		}
		sNow.ActiveRunId = contRun.RunId
		sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_RUNNING
		if err := tx.PutRun(contRun); err != nil {
			return err
		}
		if err := putSessionSynced(tx, sNow); err != nil {
			return err
		}
		if supReq != nil {
			_ = tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sessionID,
				Type:      "request.resolved",
				Session:   sNow,
				Item:      supItem,
				Request:   supReq,
			})
		}
		return tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: sessionID,
			Type:      "run.started",
			Session:   sNow,
			Run:       contRun,
		})
	})
	if mErr != nil || contRun == nil {
		unlock()
		return nil
	}

	contCtx, contCancel := context.WithCancel(e.bgCtx)
	runID := contRun.RunId
	e.mu.Lock()
	e.runCancels[runID] = contCancel
	e.runDoneChs[runID] = contCtx.Done()
	if wakeRunID != "" {
		e.runOrigins[runID] = wakeRunID
	}
	e.mu.Unlock()

	h := pump.attachTurn(runID, contRun.Ordinal, workdir, prevTreeOID, false)
	pump.lease.SetInTurn(true)
	unlock()

	e.publish(events, nil)

	// Watch for explicit InterruptSession cancelling contCtx!
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		select {
		case <-h.doneCh:
		case <-contCtx.Done():
			if e.bgCtx.Err() == nil && pump.clearActiveIf(runID) {
				pump.lease.SetInTurn(false)
				cp, cumStat := e.captureTurnCheckpoint(sessionID, runID, h.ordinal, h.workdir, h.prevTreeOID)
				e.finishRunInterrupted(sessionID, runID, "interrupted", cp, cumStat)
			}
		}
		contCancel()
		e.mu.Lock()
		delete(e.runCancels, runID)
		delete(e.runDoneChs, runID)
		e.mu.Unlock()
	}()
	return h
}

func (e *Engine) runLeasePump(pump *leasePump) {
	sessionID := pump.lease.SessionID
	psID := pump.lease.ProviderSessionID

	type liveStreamState struct {
		runID             string
		lastAt            time.Time
		lastPersistAt     time.Time
		holdUntilComplete bool
	}

	msgBufs := map[string]*strings.Builder{}
	rsnBufs := map[string]*strings.Builder{}
	liveMsg := map[string]liveStreamState{}
	liveRsn := map[string]liveStreamState{}
	activeTools := map[string]string{}
	var lastAssistantText string
	var pendingPlan *sessionv1.PlanReviewPayload
	var pendingQuestion *sessionv1.UserInputPayload
	var lastNoticeFailure *runtime.Failure
	var lastNoticeAt time.Time

	resetTurnBuffers := func() {
		clear(msgBufs)
		clear(rsnBufs)
		clear(liveMsg)
		clear(liveRsn)
		clear(activeTools)
		lastAssistantText = ""
		pendingPlan = nil
		pendingQuestion = nil
		lastNoticeFailure = nil
		lastNoticeAt = time.Time{}
	}

	// Reasoning still streaming (item -> run): shown as thinking until it ends or goes idle.
	settleReasoning := func(keep string) {
		for itemID, st := range liveRsn {
			if itemID == keep {
				continue
			}
			delete(liveRsn, itemID)
			var text string
			if buf := rsnBufs[itemID]; buf != nil {
				text = buf.String()
			}
			evs, _ := e.st.Mutate(func(tx *store.Tx) error {
				it := &sessionv1.TurnItem{
					ItemId:    itemID,
					SessionId: sessionID,
					RunId:     st.runID,
					Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_REASONING,
					Status:    "completed",
					Text:      text,
					Streaming: false,
				}
				if err := tx.PutTurnItem(it); err != nil {
					return err
				}
				if sNow, sErr := tx.GetSession(sessionID); sErr == nil {
					_ = putSessionSynced(tx, sNow)
				}
				return tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId: sessionID,
					Type:      "item.updated",
					Item:      it,
				})
			})
			e.publish(evs, nil)
		}
	}

	// Assistant prose still streaming: settled when its completion arrives, a tool starts, or deltas pause.
	settleAssistant := func(keep string) {
		for itemID, st := range liveMsg {
			if itemID == keep {
				continue
			}
			delete(liveMsg, itemID)
			var text string
			if buf := msgBufs[itemID]; buf != nil {
				text = buf.String()
			}
			if text != "" {
				lastAssistantText = text
			}
			evs, _ := e.st.Mutate(func(tx *store.Tx) error {
				it := &sessionv1.TurnItem{
					ItemId:    itemID,
					SessionId: sessionID,
					RunId:     st.runID,
					Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE,
					Status:    "completed",
					Text:      text,
					Streaming: false,
				}
				if err := tx.PutTurnItem(it); err != nil {
					return err
				}
				if sNow, sErr := tx.GetSession(sessionID); sErr == nil && text != "" {
					if sNow.Progress == nil {
						sNow.Progress = &sessionv1.SessionProgress{}
					}
					sNow.Progress.LastMessageExcerpt = excerptText(text, 240)
					_ = putSessionSynced(tx, sNow)
				}
				return tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId: sessionID,
					Type:      "item.updated",
					Item:      it,
				})
			})
			e.publish(evs, nil)
		}
	}

	pumpSess := pump.lease.Session
	eventsCh := pumpSess.Events()

	idleSettle := e.streamIdleSettle()
	quietThresh := e.quietThreshold()
	stallLimit := e.stallTimeout()
	toolLimit := e.toolTimeout()
	turnLimit := e.turnTimeout()
	wdInterval := e.watchdogInterval()

	const minActiveCPUTicks = 5 // 50ms of cumulative CPU time (in 10ms ticks)

	var (
		wdTicker      *time.Ticker
		wdCh          <-chan time.Time
		watchedRunID  string
		turnStartedAt time.Time
		lastEventAt   time.Time
		lastAliveAt   time.Time
		prevLastOut   time.Time
		prevCPUTicks  uint64
		prevHasCPU    bool
		quietMarked   bool
		diagTool      string
		lastDiagErr   string
		settledStderr string
		lastRetryHint string
	)
	stopWatchdog := func() {
		if wdTicker != nil {
			wdTicker.Stop()
			wdTicker = nil
			wdCh = nil
		}
		watchedRunID = ""
		turnStartedAt = time.Time{}
		quietMarked = false
		diagTool = ""
		lastDiagErr = ""
		settledStderr = ""
		lastRetryHint = ""
	}
	defer stopWatchdog()

	ensureWatchdog := func(runID string, now time.Time) {
		if runID == "" {
			stopWatchdog()
			return
		}
		if wdTicker == nil {
			wdTicker = time.NewTicker(wdInterval)
			wdCh = wdTicker.C
		}
		if watchedRunID != runID {
			watchedRunID = runID
			turnStartedAt = now
			lastEventAt = now
			lastAliveAt = now
			quietMarked = false
			diagTool = ""
			lastDiagErr = ""
			settledStderr = ""
			lastRetryHint = ""
			if dg, ok := pumpSess.(runtime.Diagnoser); ok {
				d := dg.Diagnose()
				prevLastOut = d.LastOutput
				prevCPUTicks = d.CPUTicks
				prevHasCPU = d.HasCPU
				settledStderr = d.Stderr
			} else if ls, ok := pumpSess.(runtime.LivenessSampler); ok {
				prevLastOut, prevCPUTicks, prevHasCPU = ls.SampleLiveness()
			} else {
				prevLastOut = time.Time{}
				prevCPUTicks = 0
				prevHasCPU = false
			}
		}
	}

	clearQuietProgress := func() {
		lastRetryHint = ""
		lastNoticeFailure = nil
		lastNoticeAt = time.Time{}
		if !quietMarked && diagTool == "" && lastDiagErr == "" {
			return
		}
		if dg, ok := pumpSess.(runtime.Diagnoser); ok {
			settledStderr = dg.Diagnose().Stderr
		} else if lastDiagErr != "" {
			settledStderr = lastDiagErr
		}
		lastDiagErr = ""
		if !quietMarked && diagTool == "" {
			return
		}
		clearedTool := diagTool
		quietMarked = false
		diagTool = ""
		evs, _ := e.st.Mutate(func(tx *store.Tx) error {
			sNow, err := tx.GetSession(sessionID)
			if err != nil || sNow.Progress == nil {
				return nil
			}
			changed := false
			if sNow.Progress.QuietSince != nil {
				sNow.Progress.QuietSince = nil
				changed = true
			}
			if clearedTool != "" && sNow.Progress.CurrentTool == clearedTool {
				sNow.Progress.CurrentTool = ""
				changed = true
			}
			if !changed {
				return nil
			}
			if err := putSessionSynced(tx, sNow); err != nil {
				return err
			}
			return tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sessionID,
				Type:      "session.updated",
				Session:   sNow,
			})
		})
		e.publish(evs, nil)
	}

	for {
		if cur := pump.getActive(); cur != nil {
			ensureWatchdog(cur.runID, time.Now())
		} else if len(liveMsg) == 0 && len(liveRsn) == 0 {
			stopWatchdog()
		}

		var ev runtime.Event
		var ok bool
		select {
		case <-e.bgCtx.Done():
			e.stopLeasePump(psID, pump.lease)
			return
		case <-pump.stopCh:
			return
		case <-pump.wakeCh:
			continue
		case now := <-wdCh:
			for itemID, st := range liveRsn {
				if !st.holdUntilComplete && now.Sub(st.lastAt) >= idleSettle {
					delete(liveRsn, itemID)
					var text string
					if buf := rsnBufs[itemID]; buf != nil {
						text = buf.String()
					}
					evs, _ := e.st.Mutate(func(tx *store.Tx) error {
						it := &sessionv1.TurnItem{
							ItemId:    itemID,
							SessionId: sessionID,
							RunId:     st.runID,
							Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_REASONING,
							Status:    "completed",
							Text:      text,
							Streaming: false,
						}
						if err := tx.PutTurnItem(it); err != nil {
							return err
						}
						return tx.AppendEvent(&sessionv1.SessionEvent{
							SessionId: sessionID,
							Type:      "item.updated",
							Item:      it,
						})
					})
					e.publish(evs, nil)
				}
			}
			for itemID, st := range liveMsg {
				if now.Sub(st.lastAt) >= idleSettle {
					delete(liveMsg, itemID)
					var text string
					if buf := msgBufs[itemID]; buf != nil {
						text = buf.String()
					}
					if text != "" {
						lastAssistantText = text
					}
					evs, _ := e.st.Mutate(func(tx *store.Tx) error {
						it := &sessionv1.TurnItem{
							ItemId:    itemID,
							SessionId: sessionID,
							RunId:     st.runID,
							Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE,
							Status:    "completed",
							Text:      text,
							Streaming: false,
						}
						if err := tx.PutTurnItem(it); err != nil {
							return err
						}
						if sNow, sErr := tx.GetSession(sessionID); sErr == nil && text != "" {
							if sNow.Progress == nil {
								sNow.Progress = &sessionv1.SessionProgress{}
							}
							sNow.Progress.LastMessageExcerpt = excerptText(text, 240)
							_ = putSessionSynced(tx, sNow)
						}
						return tx.AppendEvent(&sessionv1.SessionEvent{
							SessionId: sessionID,
							Type:      "item.updated",
							Item:      it,
						})
					})
					e.publish(evs, nil)
				}
			}

			cur := pump.getActive()
			if cur == nil {
				continue
			}
			ensureWatchdog(cur.runID, now)
			sess, sErr := e.st.Session(sessionID)
			if sErr != nil || sess.ActiveRunId != cur.runID {
				continue
			}
			if sess.Status != sessionv1.SessionStatus_SESSION_STATUS_RUNNING || sess.PendingRequestId != "" {
				lastEventAt = now
				lastAliveAt = now
				clearQuietProgress()
				continue
			}

			if od, ok := pumpSess.(runtime.OOMDetector); ok && od.OOMKilled() {
				oomTurn := pump.takeActive()
				if oomTurn == nil {
					continue
				}
				settleReasoning("")
				settleAssistant("")
				resetTurnBuffers()
				pump.lease.SetInTurn(false)
				stopWatchdog()

				e.mu.Lock()
				if e.pumps[psID] == pump {
					delete(e.pumps, psID)
				}
				e.mu.Unlock()
				e.sup.DetachSession(psID, pumpSess, true)
				e.settleSessionBackgroundTasks(sessionID, psID, oomKilledReason)

				cp, cumStat := e.captureTurnCheckpoint(sessionID, oomTurn.runID, oomTurn.ordinal, oomTurn.workdir, oomTurn.prevTreeOID)
				e.finishRunFailedWithCheckpoint(sessionID, oomTurn.runID, oomKilledCode, oomKilledMessage, oomKilledFailure(), cp, cumStat)
				oomTurn.closeDone()
				return
			}

			isQuiet := now.Sub(lastEventAt) >= quietThresh
			bgActive := sess.ActiveBackgroundCount > 0
			var (
				diag        runtime.Diagnosis
				haveDiag    bool
				childActive bool
			)
			baseCPUTicks := prevCPUTicks
			baseHasCPU := prevHasCPU
			var retryHint string
			if !isQuiet {
				if ls, ok := pumpSess.(runtime.LivenessSampler); ok {
					lastOut, cpuTicks, hasCPU := ls.SampleLiveness()
					outAdv := !lastOut.IsZero() && lastOut.After(prevLastOut)
					cpuAdv := hasCPU && baseHasCPU && cpuTicks >= baseCPUTicks+minActiveCPUTicks
					if hasCPU {
						prevCPUTicks = cpuTicks
						prevHasCPU = true
					}
					if bgActive || outAdv || cpuAdv {
						if !lastOut.IsZero() {
							prevLastOut = lastOut
						}
						lastAliveAt = now
					} else if dg, hasDiag := pumpSess.(runtime.Diagnoser); hasDiag {
						diag = dg.Diagnose()
						haveDiag = true
					}
				} else if dg, hasDiag := pumpSess.(runtime.Diagnoser); hasDiag {
					diag = dg.Diagnose()
					haveDiag = true
				}
			} else if dg, hasDiag := pumpSess.(runtime.Diagnoser); hasDiag {
				diag = dg.Diagnose()
				haveDiag = true
			}
			if haveDiag {
				childActive = len(diag.Running) > 0
				outAdvanced := !diag.LastOutput.IsZero() && diag.LastOutput.After(prevLastOut)
				cpuAdvanced := diag.HasCPU && baseHasCPU && diag.CPUTicks >= baseCPUTicks+minActiveCPUTicks
				if !diag.LastOutput.IsZero() {
					prevLastOut = diag.LastOutput
				}
				if diag.HasCPU {
					prevCPUTicks = diag.CPUTicks
					prevHasCPU = true
				}
				lastDiagErr = diag.Stderr
				freshErr := freshDiagnosticStderr(diag.Stderr, settledStderr)
				retryHint = runtime.TransientNoticeFromStderr(freshErr)
				retryAdvanced := retryHint != "" && retryHint != lastRetryHint
				if retryAdvanced {
					lastRetryHint = retryHint
				}
				if bgActive || outAdvanced || cpuAdvanced || retryAdvanced {
					lastAliveAt = now
				}
			} else if bgActive {
				lastAliveAt = now
			}

			if turnLimit > 0 && !turnStartedAt.IsZero() && now.Sub(turnStartedAt) >= turnLimit {
				timedOutTurn := pump.takeActive()
				if timedOutTurn == nil {
					continue
				}
				settleReasoning("")
				settleAssistant("")
				resetTurnBuffers()
				pump.lease.SetInTurn(false)
				stopWatchdog()

				e.mu.Lock()
				if e.pumps[psID] == pump {
					delete(e.pumps, psID)
				}
				e.mu.Unlock()
				e.sup.DetachSession(psID, pumpSess, true)
				e.settleSessionBackgroundTasks(sessionID, psID, "provider turn timed out")

				timeoutMsg := fmt.Sprintf("the turn exceeded the %s limit", turnLimit.Round(time.Millisecond))
				cp, cumStat := e.captureTurnCheckpoint(sessionID, timedOutTurn.runID, timedOutTurn.ordinal, timedOutTurn.workdir, timedOutTurn.prevTreeOID)
				e.finishRunFailedWithCheckpoint(sessionID, timedOutTurn.runID, "turn_timeout", timeoutMsg, &runtime.Failure{
					Kind:    sessionv1.FailureKind_FAILURE_KIND_TIMEOUT,
					Message: timeoutMsg,
				}, cp, cumStat)
				timedOutTurn.closeDone()
				return
			}

			var activeTool string
			for _, tn := range activeTools {
				activeTool = tn
				break
			}
			activeLimit := stallLimit
			if activeTool != "" {
				activeLimit = toolLimit
			}

			if activeLimit > 0 && now.Sub(lastAliveAt) >= activeLimit {
				stalledTurn := pump.takeActive()
				if stalledTurn == nil {
					continue
				}
				if !haveDiag {
					if dg, ok := pumpSess.(runtime.Diagnoser); ok {
						diag = dg.Diagnose()
					}
				}
				reason := fmt.Sprintf("no output from the agent for %s", activeLimit.Round(time.Millisecond))
				if activeTool != "" {
					clipped, _ := runtime.Truncate(activeTool, 200)
					reason = fmt.Sprintf("no output for %s while running %s", activeLimit.Round(time.Millisecond), clipped)
				}
				stallMsg := reason
				if detail := diag.String(); detail != "" {
					stallMsg += "; " + detail
				}
				stallFail := &runtime.Failure{
					Kind:    sessionv1.FailureKind_FAILURE_KIND_STALLED,
					Message: stallMsg,
				}
				if lastNoticeFailure != nil && lastNoticeAt.After(lastEventAt) && lastNoticeFailure.Kind != sessionv1.FailureKind_FAILURE_KIND_UNKNOWN {
					stallFail = &runtime.Failure{
						Kind:       lastNoticeFailure.Kind,
						Message:    stallMsg + "; last error: " + lastNoticeFailure.Message,
						HTTPStatus: lastNoticeFailure.HTTPStatus,
					}
				}
				e.log.Warn("stopping a stalled turn", "session", sessionID, "reason", reason, "running", strings.Join(diag.Running, ", "), "stderr", diag.Stderr)

				settleReasoning("")
				settleAssistant("")
				resetTurnBuffers()
				pump.lease.SetInTurn(false)
				stopWatchdog()

				e.mu.Lock()
				if e.pumps[psID] == pump {
					delete(e.pumps, psID)
				}
				e.mu.Unlock()
				e.sup.DetachSession(psID, pumpSess, true)
				e.settleSessionBackgroundTasks(sessionID, psID, "provider session stalled")

				cp, cumStat := e.captureTurnCheckpoint(sessionID, stalledTurn.runID, stalledTurn.ordinal, stalledTurn.workdir, stalledTurn.prevTreeOID)
				e.finishRunFailedWithCheckpoint(sessionID, stalledTurn.runID, "turn_stalled", stallFail.Message, stallFail, cp, cumStat)
				stalledTurn.closeDone()
				return
			}

			if now.Sub(lastEventAt) >= quietThresh {
				if childActive {
					childCmd := diag.Running[0]
					curTool := sess.GetProgress().GetCurrentTool()
					if quietMarked || curTool != childCmd {
						evs, _ := e.st.Mutate(func(tx *store.Tx) error {
							sNow, err := tx.GetSession(sessionID)
							if err != nil || sNow.ActiveRunId != cur.runID || sNow.Status != sessionv1.SessionStatus_SESSION_STATUS_RUNNING {
								return nil
							}
							if sNow.Progress == nil {
								sNow.Progress = &sessionv1.SessionProgress{}
							}
							sNow.Progress.QuietSince = nil
							syncSessionSummary(sNow)
							deriveSessionActivityTx(tx, sNow)
							if sNow.Progress.Phase == "running" || sNow.Progress.Phase == "responding" {
								sNow.Progress.Phase = "running"
								sNow.Progress.CurrentTool = childCmd
								diagTool = childCmd
							}
							quietMarked = false
							if err := tx.PutSession(sNow); err != nil {
								return err
							}
							return tx.AppendEvent(&sessionv1.SessionEvent{
								SessionId: sessionID,
								Type:      "session.updated",
								Session:   sNow,
							})
						})
						e.publish(evs, nil)
					}
				} else if !bgActive && (len(liveRsn) == 0 || retryHint != "") {
					if retryHint != "" && len(liveRsn) > 0 {
						settleReasoning("")
					}
					curTool := sess.GetProgress().GetCurrentTool()
					needQuiet := sess.GetProgress().GetQuietSince() == nil
					needHint := curTool != retryHint
					if needQuiet || needHint {
						qAt := lastEventAt
						evs, _ := e.st.Mutate(func(tx *store.Tx) error {
							sNow, err := tx.GetSession(sessionID)
							if err != nil || sNow.ActiveRunId != cur.runID || sNow.Status != sessionv1.SessionStatus_SESSION_STATUS_RUNNING {
								return nil
							}
							if sNow.Progress == nil {
								sNow.Progress = &sessionv1.SessionProgress{}
							}
							if sNow.Progress.QuietSince == nil {
								sNow.Progress.QuietSince = timestamppb.New(qAt)
							}
							sNow.Progress.CurrentTool = retryHint
							diagTool = retryHint
							quietMarked = true
							if err := putSessionSynced(tx, sNow); err != nil {
								return err
							}
							return tx.AppendEvent(&sessionv1.SessionEvent{
								SessionId: sessionID,
								Type:      "session.updated",
								Session:   sNow,
							})
						})
						e.publish(evs, nil)
					}
				}
			}
			continue
		case ev, ok = <-eventsCh:
		}
		if !ok {
			settleReasoning("")
			settleAssistant("")
			e.mu.Lock()
			if e.pumps[psID] == pump {
				delete(e.pumps, psID)
			}
			e.mu.Unlock()
			if e.bgCtx.Err() != nil {
				return
			}
			e.sup.DetachSession(psID, pumpSess, false)

			// Settle any background tasks tied to this closed process.
			e.settleSessionBackgroundTasks(sessionID, psID, "provider session exited")

			if cur := pump.takeActive(); cur != nil {
				resetTurnBuffers()
				pump.lease.SetInTurn(false)
				e.mu.Lock()
				doneCh := e.runDoneChs[cur.runID]
				e.mu.Unlock()
				cancelled := false
				if doneCh != nil {
					select {
					case <-doneCh:
						cancelled = true
					default:
					}
				}
				cp, cumStat := e.captureTurnCheckpoint(sessionID, cur.runID, cur.ordinal, cur.workdir, cur.prevTreeOID)
				if cancelled {
					e.finishRunInterrupted(sessionID, cur.runID, "interrupted", cp, cumStat)
				} else if od, ok := pumpSess.(runtime.OOMDetector); ok && od.OOMKilled() {
					e.finishRunFailedWithCheckpoint(sessionID, cur.runID, oomKilledCode, oomKilledMessage, oomKilledFailure(), cp, cumStat)
				} else {
					e.finishRunFailedWithCheckpoint(sessionID, cur.runID, "session_closed", "agent process exited unexpectedly", &runtime.Failure{
						Kind:    sessionv1.FailureKind_FAILURE_KIND_AGENT_CRASHED,
						Message: "agent process exited unexpectedly",
					}, cp, cumStat)
				}
				cur.closeDone()
			}
			return
		}

		evNow := time.Now()
		switch ev.Kind {
		case runtime.EventNativeSession, runtime.EventUsage, runtime.EventNotice:
		default:
			lastEventAt = evNow
			lastAliveAt = evNow
			clearQuietProgress()
		}
		pump.lease.Touch()

		// Any next step of the model ends its thinking; reasoning ends its own other reasoning.
		switch ev.Kind {
		case runtime.EventReasoningDelta, runtime.EventNativeSession, runtime.EventTurnAnchor, runtime.EventUsage, runtime.EventNotice, runtime.EventBackgroundTask:
		default:
			settleReasoning("")
		}
		switch ev.Kind {
		case runtime.EventAssistantDelta, runtime.EventAssistantMessage, runtime.EventNativeSession, runtime.EventTurnAnchor, runtime.EventUsage, runtime.EventNotice, runtime.EventBackgroundTask:
		default:
			settleAssistant("")
		}

		switch ev.Kind {
		case runtime.EventNativeSession, runtime.EventTurnAnchor, runtime.EventUsage, runtime.EventNotice, runtime.EventTurnCompleted, runtime.EventTurnInterrupted, runtime.EventTurnFailed:
		default:
			if cur := pump.getActive(); cur != nil {
				cur.hadActivity.Store(true)
				if tl := cur.timeline.Swap(nil); tl != nil {
					tl.Mark("first_output")
					e.logStartTimeline(tl, sessionID, cur.runID, pump.lease.InstanceID, cur.startKind, true)
				}
			}
		}

		switch ev.Kind {
		case runtime.EventNativeSession:
			events, _ := e.st.Mutate(func(tx *store.Tx) error {
				ps, err := tx.GetProviderSession(psID)
				if err != nil {
					return err
				}
				if ev.NativeID != "" {
					ps.NativeSessionId = ev.NativeID
				}
				if ev.ResumeCursor != "" {
					ps.ResumeCursor = ev.ResumeCursor
				}
				ps.ResumeAtItemId = ""
				ps.ForkOnResume = false
				if err := tx.PutProviderSession(ps); err != nil {
					return err
				}
				if sNow, sErr := tx.GetSession(sessionID); sErr == nil {
					prev := sNow.ProviderSessionRef
					ref := ps.ResumeCursor
					if ref == "" {
						ref = ps.NativeSessionId
					}
					if ref != "" {
						sNow.ProviderSessionRef = ref
					}
					if ev.Model != "" {
						sNow.Model = ev.Model
					}
					if ev.Effort != "" {
						sNow.Effort = ev.Effort
					}
					if isHerConversation(sNow) && sNow.ProviderSessionRef != prev {
						sNow.UpdatedAt = timestamppb.Now()
						_ = tx.AppendEvent(&sessionv1.SessionEvent{SessionId: sessionID, Type: "session.updated", Session: sNow})
					}
					_ = putSessionSynced(tx, sNow)
				}
				return nil
			})
			e.publish(events, nil)

		case runtime.EventTurnAnchor:
			if cur := pump.getActive(); cur != nil && (ev.NativeUserItemID != "" || ev.NativeLastItemID != "") {
				_, _ = e.st.Mutate(func(tx *store.Tx) error {
					rNow, err := tx.GetRun(cur.runID)
					if err != nil {
						return err
					}
					if ev.NativeUserItemID != "" && rNow.NativeUserItemId == "" {
						rNow.NativeUserItemId = ev.NativeUserItemID
					}
					if ev.NativeLastItemID != "" {
						rNow.NativeLastItemId = ev.NativeLastItemID
					}
					return tx.PutRun(rNow)
				})
			}

		case runtime.EventBackgroundTask:
			taskID := ev.TaskID
			if taskID == "" {
				taskID = ev.ItemID
			}
			if taskID == "" {
				continue
			}
			scopedItemID := pump.lookupScopedItem(ev.ItemID)
			if scopedItemID != "" {
				delete(activeTools, scopedItemID)
			}
			cur := pump.getActive()
			runID := ""
			if cur != nil {
				runID = cur.runID
				if scopedItemID == "" && ev.ItemID != "" {
					scopedItemID = scopeRunItemID(cur.runID, ev.ItemID, "tool")
					pump.rememberScopedItem(ev.ItemID, scopedItemID)
				}
			}
			label := strings.TrimSpace(ev.ToolName)
			if label == "" {
				label = strings.TrimSpace(ev.Command)
			}
			if label != "" || runID != "" {
				pump.mu.Lock()
				if label != "" {
					pump.lastWake = label
				}
				if runID != "" {
					pump.lastWakeRunID = runID
				}
				pump.mu.Unlock()
			}
			var awaitedCnt, daemonCnt uint32
			var ephemeralBgEv *sessionv1.SessionEvent
			evs, err := e.st.Mutate(func(tx *store.Tx) error {
				sNow, err := tx.GetSession(sessionID)
				if err != nil {
					return err
				}
				prevBg, prevErr := tx.GetBackgroundTask(sessionID, taskID)
				effRunID := runID
				if effRunID == "" && prevBg != nil {
					effRunID = prevBg.GetRunId()
				}
				effItemID := scopedItemID
				if effItemID == "" && prevBg != nil {
					effItemID = prevBg.GetItemId()
				}
				if effRunID != "" && runID == "" {
					pump.mu.Lock()
					pump.lastWakeRunID = effRunID
					pump.mu.Unlock()
				}
				prevAwaited, prevDaemon := sNow.ActiveBackgroundCount, sNow.ActiveDaemonCount
				bt := &sessionv1.BackgroundTask{
					TaskId:     taskID,
					SessionId:  sessionID,
					RunId:      effRunID,
					ItemId:     effItemID,
					Kind:       ev.BackgroundKind,
					Status:     ev.BackgroundStatus,
					Title:      label,
					Command:    ev.Command,
					OutputTail: ev.Output,
					Summary:    ev.Text,
					Awaited:    ev.BackgroundAwaited,
					StopScope:  ev.BackgroundStopScope,
				}
				if ev.HasExitCode {
					code := ev.ExitCode
					bt.ExitCode = &code
				}
				if !ev.BackgroundStartedAt.IsZero() {
					bt.StartedAt = timestamppb.New(ev.BackgroundStartedAt)
				}
				if !ev.BackgroundCompletedAt.IsZero() {
					bt.CompletedAt = timestamppb.New(ev.BackgroundCompletedAt)
				}
				if err := tx.PutBackgroundTask(bt); err != nil {
					return err
				}
				var settledItem *sessionv1.TurnItem
				if bt.Status != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING &&
					bt.Status != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_UNSPECIFIED &&
					bt.ItemId != "" {
					if it, iErr := tx.GetTurnItem(sessionID, bt.ItemId); iErr == nil && it.Status == "running" {
						it.Streaming = false
						switch bt.Status {
						case sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED:
							it.Status = "failed"
						case sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED:
							it.Status = "interrupted"
						default:
							it.Status = "completed"
						}
						if bt.ExitCode != nil {
							it.ExitCode = *bt.ExitCode
						}
						if it.Output == "" && bt.OutputTail != "" {
							out, trunc := truncateTurnOutput(bt.OutputTail)
							it.Output = out
							it.OutputTruncated = trunc
							it.OutputSize = uint64(len(bt.OutputTail))
						}
						if err := tx.PutTurnItem(it); err != nil {
							return err
						}
						settledItem = it
					}
				}
				awaitedCnt, daemonCnt, _ = tx.RefreshSessionBackgroundCounts(sNow)
				isRunningTailRefresh := prevErr == nil &&
					prevBg.GetStatus() == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING &&
					bt.Status == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING &&
					settledItem == nil &&
					awaitedCnt == prevAwaited &&
					daemonCnt == prevDaemon
				if isRunningTailRefresh {
					ephemeralBgEv = &sessionv1.SessionEvent{
						SessionId:      sessionID,
						Type:           "background_task.updated",
						BackgroundTask: proto.Clone(bt).(*sessionv1.BackgroundTask),
					}
					return nil
				}
				if err := putSessionSynced(tx, sNow); err != nil {
					return err
				}
				if settledItem != nil {
					if err := tx.AppendEvent(&sessionv1.SessionEvent{
						SessionId: sessionID,
						Type:      "item.updated",
						Session:   sNow,
						Item:      settledItem,
					}); err != nil {
						return err
					}
				}
				return tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId:      sessionID,
					Type:           "background_task.updated",
					Session:        sNow,
					BackgroundTask: bt,
				})
			})
			if err == nil {
				pump.lease.SetBackgroundCounts(int(awaitedCnt), int(daemonCnt))
				if ephemeralBgEv != nil {
					e.publish([]*sessionv1.SessionEvent{ephemeralBgEv}, nil)
				} else {
					e.publish(evs, nil)
				}
				if awaitedCnt > 0 {
					pump.cancelHandoffTimer()
				} else if cur != nil && pump.isAwaitingWakeup(cur.runID) {
					e.scheduleWakeupHandoffCheck(pump, cur.runID, e.wakeupHandoffGrace())
				} else if cur != nil && ev.BackgroundAwaited && ev.BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING &&
					ev.BackgroundStatus != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_UNSPECIFIED {
					pump.mu.Lock()
					cur.awaitedDoneAt = time.Now()
					pump.mu.Unlock()
				}
			}

		case runtime.EventUsage:
			if ev.Usage != nil {
				cur := pump.getActive()
				_, _ = e.st.Mutate(func(tx *store.Tx) error {
					sNow, err := tx.GetSession(sessionID)
					if err != nil {
						return err
					}
					sNow.ContextUsage = ev.Usage
					if sNow.Progress == nil {
						sNow.Progress = &sessionv1.SessionProgress{}
					}
					sNow.Progress.Usage = &sessionv1.Usage{
						InputTokens:  ev.Usage.InputTokens,
						OutputTokens: ev.Usage.OutputTokens,
					}
					if cur != nil {
						if rNow, rErr := tx.GetRun(cur.runID); rErr == nil {
							rNow.Usage = ev.Usage
							_ = tx.PutRun(rNow)
						}
					}
					return putSessionSynced(tx, sNow)
				})
			}

		case runtime.EventToolStarted, runtime.EventToolCompleted:
			status := "running"
			if ev.Kind == runtime.EventToolCompleted {
				status = "completed"
				if ev.ExitCode != 0 {
					status = "failed"
				}
			}
			inlineBlob := func(name, raw string) (text string, truncated bool, sha string, size uint64) {
				size = uint64(len(raw))
				if len(raw) <= maxInlineToolOutput {
					return raw, false, "", size
				}
				if ref, bErr := e.st.PutBlob(name, "text/plain; charset=utf-8", []byte(raw)); bErr == nil {
					sha = ref.BlobSha256
				}
				cut := maxInlineToolOutput
				for cut > 0 && !utf8.RuneStart(raw[cut]) {
					cut--
				}
				return raw[:cut] + "\n...[output truncated]...", true, sha, size
			}
			input, inputTruncated, inputBlobSha, inputSize := inlineBlob("input.txt", ev.Input)
			output, truncated, blobSha, outputSize := inlineBlob("output.txt", ev.Output)
			existingScoped := pump.lookupScopedItem(ev.ItemID)
			cur := pump.getActive()
			// A background task completing on its own updates its original TurnItem
			// without spawning an empty Continuation Run or falsely clearing awaitingWakeup.
			if (cur == nil || pump.isAwaitingWakeup(cur.runID)) && ev.Kind == runtime.EventToolCompleted && existingScoped != "" {
				evs, _ := e.st.Mutate(func(tx *store.Tx) error {
					prev, err := tx.GetTurnItem(sessionID, existingScoped)
					if err != nil {
						return nil
					}
					prev.Status = status
					prev.ExitCode = ev.ExitCode
					if input != "" {
						prev.Input = input
						prev.InputTruncated = inputTruncated
						prev.InputBlobSha256 = inputBlobSha
						prev.InputSize = inputSize
					}
					if output != "" {
						prev.Output = output
						prev.OutputTruncated = truncated
						prev.OutputBlobSha256 = blobSha
						prev.OutputSize = outputSize
					}
					if err := tx.PutTurnItem(prev); err != nil {
						return err
					}
					if sNow, sErr := tx.GetSession(sessionID); sErr == nil {
						_ = putSessionSynced(tx, sNow)
					}
					return tx.AppendEvent(&sessionv1.SessionEvent{
						SessionId: sessionID,
						Type:      "item.updated",
						Item:      prev,
					})
				})
				e.publish(evs, nil)
				continue
			}
			cur = e.ensureContinuationTurn(pump)
			if cur == nil {
				continue
			}
			itemID := existingScoped
			if itemID == "" {
				if ev.ItemID != "" {
					itemID = scopeRunItemID(cur.runID, ev.ItemID, "tool")
					pump.rememberScopedItem(ev.ItemID, itemID)
				} else {
					itemID = newID("tool")
				}
			}
			if ev.Kind == runtime.EventToolStarted {
				activeTools[itemID] = cmp.Or(strings.TrimSpace(ev.Command), strings.TrimSpace(ev.ToolName), "tool")
			} else {
				delete(activeTools, itemID)
			}
			evs, _ := e.st.Mutate(func(tx *store.Tx) error {
				prev, _ := tx.GetTurnItem(sessionID, itemID)
				ownerRunID := cur.runID
				toolName := ev.ToolName
				cmd := ev.Command
				filePath := ev.FilePath
				text := strings.TrimSpace(ev.Text)
				if prev != nil {
					if prev.RunId != "" {
						ownerRunID = prev.RunId
					}
					if toolName == "" {
						toolName = prev.ToolName
					}
					if cmd == "" {
						cmd = prev.Command
					}
					if filePath == "" {
						filePath = prev.FilePath
					}
					if text == "" {
						text = prev.Text
					}
					if input == "" && prev.Input != "" {
						input = prev.Input
						inputTruncated = prev.InputTruncated
						inputBlobSha = prev.InputBlobSha256
						inputSize = prev.InputSize
					}
					if output == "" && prev.Output != "" {
						output = prev.Output
						truncated = prev.OutputTruncated
						blobSha = prev.OutputBlobSha256
						outputSize = prev.OutputSize
					}
				}
				kind := sessionv1.TurnItemKind_TURN_ITEM_KIND_TOOL_CALL
				if cmd != "" || (prev != nil && prev.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION) {
					kind = sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION
				}
				it := &sessionv1.TurnItem{
					ItemId:           itemID,
					SessionId:        sessionID,
					RunId:            ownerRunID,
					Kind:             kind,
					Status:           status,
					Text:             text,
					ToolName:         toolName,
					Command:          cmd,
					Input:            input,
					InputTruncated:   inputTruncated,
					InputBlobSha256:  inputBlobSha,
					InputSize:        inputSize,
					FilePath:         filePath,
					ExitCode:         ev.ExitCode,
					Output:           output,
					OutputTruncated:  truncated,
					OutputBlobSha256: blobSha,
					OutputSize:       outputSize,
				}
				if err := tx.PutTurnItem(it); err != nil {
					return err
				}
				if sNow, sErr := tx.GetSession(sessionID); sErr == nil {
					_ = putSessionSynced(tx, sNow)
					return tx.AppendEvent(&sessionv1.SessionEvent{
						SessionId: sessionID,
						Type:      "item.updated",
						Session:   sNow,
						Item:      it,
					})
				}
				return tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId: sessionID,
					Type:      "item.updated",
					Item:      it,
				})
			})
			e.publish(evs, nil)
			if ev.Kind == runtime.EventToolCompleted {
				if od, ok := pumpSess.(runtime.OOMDetector); ok && od.OOMKilled() {
					if oomTurn := pump.takeActive(); oomTurn != nil {
						settleReasoning("")
						settleAssistant("")
						resetTurnBuffers()
						pump.lease.SetInTurn(false)
						stopWatchdog()
						e.mu.Lock()
						if e.pumps[psID] == pump {
							delete(e.pumps, psID)
						}
						e.mu.Unlock()
						e.sup.DetachSession(psID, pumpSess, true)
						e.settleSessionBackgroundTasks(sessionID, psID, oomKilledReason)
						cp, cumStat := e.captureTurnCheckpoint(sessionID, oomTurn.runID, oomTurn.ordinal, oomTurn.workdir, oomTurn.prevTreeOID)
						e.finishRunFailedWithCheckpoint(sessionID, oomTurn.runID, oomKilledCode, oomKilledMessage, oomKilledFailure(), cp, cumStat)
						oomTurn.closeDone()
						return
					}
				}
			}

		case runtime.EventAssistantDelta:
			cur := e.ensureContinuationTurn(pump)
			if cur == nil {
				continue
			}
			itemID := scopeSegmentItemID(cur.runID, cur.segmentSeq, ev.ItemID, "msg")
			prevSt, alreadyLive := liveMsg[itemID]
			buf := msgBufs[itemID]
			if buf == nil {
				buf = &strings.Builder{}
				msgBufs[itemID] = buf
			}
			buf.WriteString(ev.Text)
			fullText := buf.String()
			lastAssistantText = fullText
			settleAssistant(itemID)
			if !alreadyLive {
				liveMsg[itemID] = liveStreamState{runID: cur.runID, lastAt: evNow, lastPersistAt: evNow}
				evs, _ := e.st.Mutate(func(tx *store.Tx) error {
					it := &sessionv1.TurnItem{
						ItemId:    itemID,
						SessionId: sessionID,
						RunId:     cur.runID,
						Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE,
						Status:    "running",
						Text:      fullText,
						Streaming: true,
					}
					if err := tx.PutTurnItem(it); err != nil {
						return err
					}
					var sNow *sessionv1.Session
					if s, sErr := tx.GetSession(sessionID); sErr == nil {
						if changed, _ := putSessionSyncedIfChanged(tx, s); changed {
							sNow = s
						}
					}
					return tx.AppendEvent(&sessionv1.SessionEvent{
						SessionId: sessionID,
						Type:      "item.updated",
						Session:   sNow,
						Item:      it,
					})
				})
				e.publish(evs, nil)
				continue
			}
			lastPersist := prevSt.lastPersistAt
			if evNow.Sub(lastPersist) >= 500*time.Millisecond {
				lastPersist = evNow
				_, _ = e.st.Mutate(func(tx *store.Tx) error {
					return tx.PutTurnItem(&sessionv1.TurnItem{
						ItemId:    itemID,
						SessionId: sessionID,
						RunId:     cur.runID,
						Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE,
						Status:    "running",
						Text:      fullText,
						Streaming: true,
					})
				})
			}
			liveMsg[itemID] = liveStreamState{runID: cur.runID, lastAt: evNow, lastPersistAt: lastPersist}
			if ev.Text != "" {
				e.publish([]*sessionv1.SessionEvent{{
					SessionId:    sessionID,
					Type:         "item.delta",
					TextDelta:    ev.Text,
					TargetItemId: itemID,
				}}, nil)
			}

		case runtime.EventAssistantMessage:
			cur := e.ensureContinuationTurn(pump)
			if cur == nil {
				continue
			}
			itemID := scopeSegmentItemID(cur.runID, cur.segmentSeq, ev.ItemID, "msg")
			text := ev.Text
			if text == "" && msgBufs[itemID] != nil {
				text = msgBufs[itemID].String()
			}
			delete(liveMsg, itemID)
			delete(msgBufs, itemID)
			if text != "" {
				lastAssistantText = text
			}
			evs, _ := e.st.Mutate(func(tx *store.Tx) error {
				it := &sessionv1.TurnItem{
					ItemId:    itemID,
					SessionId: sessionID,
					RunId:     cur.runID,
					Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE,
					Status:    "completed",
					Text:      text,
					Streaming: false,
				}
				if err := tx.PutTurnItem(it); err != nil {
					return err
				}
				var sNow *sessionv1.Session
				if s, sErr := tx.GetSession(sessionID); sErr == nil {
					sNow = s
					if text != "" {
						if sNow.Progress == nil {
							sNow.Progress = &sessionv1.SessionProgress{}
						}
						sNow.Progress.LastMessageExcerpt = excerptText(text, 240)
					}
					_ = putSessionSynced(tx, sNow)
				}
				return tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId: sessionID,
					Type:      "item.updated",
					Session:   sNow,
					Item:      it,
				})
			})
			e.publish(evs, nil)

		case runtime.EventReasoningDelta:
			cur := e.ensureContinuationTurn(pump)
			if cur == nil {
				continue
			}
			itemID := scopeSegmentItemID(cur.runID, cur.segmentSeq, ev.ItemID, "rsn")
			prevSt, alreadyLive := liveRsn[itemID]
			settleReasoning(itemID)
			buf := rsnBufs[itemID]
			if buf == nil {
				buf = &strings.Builder{}
				rsnBufs[itemID] = buf
			}
			buf.WriteString(ev.Text)
			fullText := buf.String()
			if !alreadyLive {
				liveRsn[itemID] = liveStreamState{
					runID:             cur.runID,
					lastAt:            evNow,
					lastPersistAt:     evNow,
					holdUntilComplete: ev.HoldUntilComplete,
				}
				evs, _ := e.st.Mutate(func(tx *store.Tx) error {
					it := &sessionv1.TurnItem{
						ItemId:    itemID,
						SessionId: sessionID,
						RunId:     cur.runID,
						Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_REASONING,
						Status:    "running",
						Text:      fullText,
						Streaming: true,
					}
					if err := tx.PutTurnItem(it); err != nil {
						return err
					}
					var sNow *sessionv1.Session
					if s, sErr := tx.GetSession(sessionID); sErr == nil {
						if changed, _ := putSessionSyncedIfChanged(tx, s); changed {
							sNow = s
						}
					}
					return tx.AppendEvent(&sessionv1.SessionEvent{
						SessionId: sessionID,
						Type:      "item.updated",
						Session:   sNow,
						Item:      it,
					})
				})
				e.publish(evs, nil)
				continue
			}
			lastPersist := prevSt.lastPersistAt
			if evNow.Sub(lastPersist) >= 500*time.Millisecond {
				lastPersist = evNow
				_, _ = e.st.Mutate(func(tx *store.Tx) error {
					return tx.PutTurnItem(&sessionv1.TurnItem{
						ItemId:    itemID,
						SessionId: sessionID,
						RunId:     cur.runID,
						Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_REASONING,
						Status:    "running",
						Text:      fullText,
						Streaming: true,
					})
				})
			}
			liveRsn[itemID] = liveStreamState{
				runID:             cur.runID,
				lastAt:            evNow,
				lastPersistAt:     lastPersist,
				holdUntilComplete: prevSt.holdUntilComplete || ev.HoldUntilComplete,
			}
			if ev.Text != "" {
				e.publish([]*sessionv1.SessionEvent{{
					SessionId:    sessionID,
					Type:         "item.delta",
					TextDelta:    ev.Text,
					TargetItemId: itemID,
				}}, nil)
			}

		case runtime.EventFileChanged:
			cur := e.ensureContinuationTurn(pump)
			if cur == nil {
				continue
			}
			var itemID string
			if ev.ItemID != "" {
				itemID = scopeRunItemID(cur.runID, ev.ItemID, "file")
			} else {
				itemID = newID("file")
			}
			evs, _ := e.st.Mutate(func(tx *store.Tx) error {
				it := &sessionv1.TurnItem{
					ItemId:    itemID,
					SessionId: sessionID,
					RunId:     cur.runID,
					Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_FILE_CHANGE,
					Status:    "completed",
					FilePath:  ev.FilePath,
					Diff:      ev.Diff,
					Additions: ev.Additions,
					Deletions: ev.Deletions,
				}
				if err := tx.PutTurnItem(it); err != nil {
					return err
				}
				if sNow, sErr := tx.GetSession(sessionID); sErr == nil {
					_ = putSessionSynced(tx, sNow)
				}
				return tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId: sessionID,
					Type:      "item.updated",
					Item:      it,
				})
			})
			e.publish(evs, nil)

		case runtime.EventQuestionAsked:
			if e.ensureContinuationTurn(pump) != nil && ev.Question != nil && len(ev.Question.Questions) > 0 {
				pendingQuestion = ev.Question
			}

		case runtime.EventPlanProposed:
			cur := e.ensureContinuationTurn(pump)
			if cur == nil {
				continue
			}
			var itemID string
			if ev.ItemID != "" {
				itemID = scopeRunItemID(cur.runID, ev.ItemID, "plan")
			} else {
				itemID = newID("plan")
			}
			if ev.RequestReview {
				pendingPlan = &sessionv1.PlanReviewPayload{
					PlanId:   itemID,
					Title:    ev.PlanTitle,
					Markdown: ev.Text,
				}
			} else if pendingPlan != nil && pendingPlan.PlanId == itemID {
				pendingPlan = nil
			}
			evs, _ := e.st.Mutate(func(tx *store.Tx) error {
				it := &sessionv1.TurnItem{
					ItemId:    itemID,
					SessionId: sessionID,
					RunId:     cur.runID,
					Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_PROPOSED_PLAN,
					Status:    "completed",
					PlanTitle: ev.PlanTitle,
					Text:      ev.Text,
				}
				if err := tx.PutTurnItem(it); err != nil {
					return err
				}
				if sNow, sErr := tx.GetSession(sessionID); sErr == nil {
					_ = putSessionSynced(tx, sNow)
				}
				return tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId: sessionID,
					Type:      "item.updated",
					Item:      it,
				})
			})
			e.publish(evs, nil)

		case runtime.EventTodoUpdated:
			cur := e.ensureContinuationTurn(pump)
			if cur == nil {
				continue
			}
			rawID := ev.ItemID
			if rawID == "" {
				rawID = "todo"
			}
			itemID := scopeRunItemID(cur.runID, rawID, "todo")
			evs, _ := e.st.Mutate(func(tx *store.Tx) error {
				prev, _ := tx.GetTurnItem(sessionID, itemID)
				focus := strings.TrimSpace(ev.Text)
				if !ev.HasFocus && prev != nil {
					prevInProg := firstInProgressTodoText(prev.TodoSteps)
					curInProg := firstInProgressTodoText(ev.TodoSteps)
					if len(prev.TodoSteps) > 0 && curInProg != "" && curInProg != prevInProg {
						focus = curInProg
					} else {
						focus = prev.Text
					}
				} else if !ev.HasFocus && focus == "" {
					focus = firstInProgressTodoText(ev.TodoSteps)
				}
				it := &sessionv1.TurnItem{
					ItemId:    itemID,
					SessionId: sessionID,
					RunId:     cur.runID,
					Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_TODO_LIST,
					Status:    "completed",
					Text:      focus,
					TodoSteps: ev.TodoSteps,
				}
				if err := tx.PutTurnItem(it); err != nil {
					return err
				}
				var sNow *sessionv1.Session
				if s, sErr := tx.GetSession(sessionID); sErr == nil {
					sNow = s
					_ = putSessionSynced(tx, sNow)
				}
				return tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId: sessionID,
					Type:      "item.updated",
					Session:   sNow,
					Item:      it,
				})
			})
			e.publish(evs, nil)

		case runtime.EventFocusUpdated:
			cur := e.ensureContinuationTurn(pump)
			if cur == nil {
				continue
			}
			focus := strings.TrimSpace(ev.Text)
			itemID := scopeRunItemID(cur.runID, "todo", "todo")
			evs, _ := e.st.Mutate(func(tx *store.Tx) error {
				prev, _ := tx.GetTurnItem(sessionID, itemID)
				if focus == "" && prev == nil {
					return nil
				}
				var steps []*sessionv1.TodoStep
				if prev != nil {
					steps = prev.TodoSteps
				}
				it := &sessionv1.TurnItem{
					ItemId:    itemID,
					SessionId: sessionID,
					RunId:     cur.runID,
					Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_TODO_LIST,
					Status:    "completed",
					Text:      focus,
					TodoSteps: steps,
				}
				if err := tx.PutTurnItem(it); err != nil {
					return err
				}
				var sNow *sessionv1.Session
				if s, sErr := tx.GetSession(sessionID); sErr == nil {
					sNow = s
					_ = putSessionSynced(tx, sNow)
				}
				return tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId: sessionID,
					Type:      "item.updated",
					Session:   sNow,
					Item:      it,
				})
			})
			e.publish(evs, nil)

		case runtime.EventNotice:
			if ev.Failure != nil {
				lastNoticeFailure = ev.Failure
				lastNoticeAt = evNow
			}
			text := ev.Text
			if text == "" && ev.Notice != nil {
				text = ev.Notice.Text
				if text == "" {
					text = ev.Notice.FailureMessage
				}
			}
			if text != "" || ev.ErrorCode != "" {
				runID := ""
				if cur := pump.getActive(); cur != nil {
					runID = cur.runID
				}
				evs, _ := e.st.Mutate(func(tx *store.Tx) error {
					it := &sessionv1.TurnItem{
						ItemId:    newID("ntc"),
						SessionId: sessionID,
						RunId:     runID,
						Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_SYSTEM_NOTICE,
						Status:    "completed",
						Text:      text,
						Code:      ev.ErrorCode,
					}
					if err := tx.PutTurnItem(it); err != nil {
						return err
					}
					return tx.AppendEvent(&sessionv1.SessionEvent{
						SessionId: sessionID,
						Type:      "item.updated",
						Item:      it,
					})
				})
				e.publish(evs, nil)
			}

		case runtime.EventTurnCompleted:
			cur := pump.getActive()
			if cur == nil {
				resetTurnBuffers()
				continue
			}
			for itemID, buf := range msgBufs {
				if buf.Len() > 0 {
					full := buf.String()
					lastAssistantText = full
					evs, _ := e.st.Mutate(func(tx *store.Tx) error {
						it := &sessionv1.TurnItem{
							ItemId:    itemID,
							SessionId: sessionID,
							RunId:     cur.runID,
							Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE,
							Status:    "completed",
							Text:      full,
							Streaming: false,
						}
						if err := tx.PutTurnItem(it); err != nil {
							return err
						}
						var sNow *sessionv1.Session
						if s, sErr := tx.GetSession(sessionID); sErr == nil {
							sNow = s
							if sNow.Progress == nil {
								sNow.Progress = &sessionv1.SessionProgress{}
							}
							sNow.Progress.LastMessageExcerpt = excerptText(full, 240)
							_ = putSessionSynced(tx, sNow)
						}
						return tx.AppendEvent(&sessionv1.SessionEvent{
							SessionId: sessionID,
							Type:      "item.updated",
							Session:   sNow,
							Item:      it,
						})
					})
					e.publish(evs, nil)
				}
			}
			if ev.Text != "" {
				lastAssistantText = ev.Text
			}
			pump.mu.Lock()
			if strings.TrimSpace(lastAssistantText) != "" {
				cur.lastResultText = lastAssistantText
			}
			if pendingPlan != nil {
				cur.heldPlan = pendingPlan
			}
			if pendingQuestion != nil {
				cur.heldQuestion = pendingQuestion
			}
			cur.segmentSeq++
			resultText := cur.lastResultText
			planToReview := cur.heldPlan
			questionToAsk := cur.heldQuestion
			pump.mu.Unlock()
			resetTurnBuffers()

			hold, hasAwaitedBg, _ := e.shouldHoldRunForBackground(sessionID, cur.runID, pump)
			// A task that ended during this wakeup was not what woke the agent, and one that
			// ended after its reply it has not been told of: that task's own wakeup may still
			// come, as for a task that ends between wakeups.
			pump.mu.Lock()
			since := ev.TasksAsOf
			if since.IsZero() {
				since = cur.wokeAt
			}
			if !since.IsZero() && cur.awaitedDoneAt.After(since) {
				hold = true
			}
			pump.mu.Unlock()
			if hold && planToReview == nil && questionToAsk == nil {
				if pump.setAwaitingWakeup(cur.runID, true) {
					pump.lease.SetInTurn(false)
					evs, _ := e.st.Mutate(func(tx *store.Tx) error {
						sNow, sErr := tx.GetSession(sessionID)
						if sErr != nil {
							return sErr
						}
						if err := putSessionSynced(tx, sNow); err != nil {
							return err
						}
						return tx.AppendEvent(&sessionv1.SessionEvent{
							SessionId: sessionID,
							Type:      "session.updated",
							Session:   sNow,
						})
					})
					e.publish(evs, nil)
					if !hasAwaitedBg {
						e.scheduleWakeupHandoffCheck(pump, cur.runID, e.wakeupHandoffGrace())
					}
					continue
				}
			}

			if pump.takeActiveIf(cur.runID) == nil {
				continue
			}
			capturedCp, cumStat := e.captureTurnCheckpoint(sessionID, cur.runID, cur.ordinal, cur.workdir, cur.prevTreeOID)
			pump.lease.SetInTurn(false)
			e.finishRunCompleted(sessionID, cur.runID, psID, capturedCp, cumStat, resultText, planToReview, questionToAsk)
			cur.closeDone()

		case runtime.EventTurnInterrupted:
			if e.bgCtx.Err() != nil {
				return
			}
			cur := pump.takeActive()
			if cur == nil {
				resetTurnBuffers()
				continue
			}
			for itemID, buf := range msgBufs {
				if _, stillLive := liveMsg[itemID]; stillLive && buf.Len() > 0 {
					evs, _ := e.st.Mutate(func(tx *store.Tx) error {
						it := &sessionv1.TurnItem{
							ItemId:    itemID,
							SessionId: sessionID,
							RunId:     cur.runID,
							Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE,
							Status:    "interrupted",
							Text:      buf.String(),
							Streaming: false,
						}
						if err := tx.PutTurnItem(it); err != nil {
							return err
						}
						return tx.AppendEvent(&sessionv1.SessionEvent{
							SessionId: sessionID,
							Type:      "item.updated",
							Item:      it,
						})
					})
					e.publish(evs, nil)
				}
			}
			resetTurnBuffers()
			cp, cumStat := e.captureTurnCheckpoint(sessionID, cur.runID, cur.ordinal, cur.workdir, cur.prevTreeOID)
			pump.lease.SetInTurn(false)
			e.finishRunInterrupted(sessionID, cur.runID, "interrupted", cp, cumStat)
			cur.closeDone()

		case runtime.EventTurnFailed:
			cur := pump.takeActive()
			resetTurnBuffers()
			if od, ok := pumpSess.(runtime.OOMDetector); ok && od.OOMKilled() {
				pump.lease.SetInTurn(false)
				stopWatchdog()
				e.mu.Lock()
				if e.pumps[psID] == pump {
					delete(e.pumps, psID)
				}
				e.mu.Unlock()
				e.sup.DetachSession(psID, pumpSess, true)
				e.settleSessionBackgroundTasks(sessionID, psID, oomKilledReason)
				if cur != nil {
					cp, cumStat := e.captureTurnCheckpoint(sessionID, cur.runID, cur.ordinal, cur.workdir, cur.prevTreeOID)
					e.finishRunFailedWithCheckpoint(sessionID, cur.runID, oomKilledCode, oomKilledMessage, oomKilledFailure(), cp, cumStat)
					cur.closeDone()
				}
				return
			}
			if isCredentialFailureKind(ev.Failure.GetKind()) && pump.lease.DriverKind != "her" {
				pump.lease.SetInTurn(false)
				stopWatchdog()
				e.mu.Lock()
				if e.pumps[psID] == pump {
					delete(e.pumps, psID)
				}
				e.mu.Unlock()
				e.sup.DetachSession(psID, pumpSess, false)
				e.settleSessionBackgroundTasks(sessionID, psID, "provider session closed")
				if cur != nil && cur.reusedWarmLease && !cur.hadActivity.Load() && e.bgCtx.Err() == nil {
					cur.retryFreshLease.Store(true)
					cur.closeDone()
					return
				}
				if cur != nil {
					cp, cumStat := e.captureTurnCheckpoint(sessionID, cur.runID, cur.ordinal, cur.workdir, cur.prevTreeOID)
					e.finishRunFailedWithCheckpoint(sessionID, cur.runID, ev.ErrorCode, ev.ErrorMessage, ev.Failure, cp, cumStat)
					cur.closeDone()
				}
				return
			}
			if e.shouldAutoRetryTurn(cur, ev.Failure) && pump.lease.DriverKind != "her" {
				pump.lease.SetInTurn(false)
				stopWatchdog()
				e.mu.Lock()
				if e.pumps[psID] == pump {
					delete(e.pumps, psID)
				}
				e.mu.Unlock()
				e.sup.DetachSession(psID, pumpSess, false)
				e.settleSessionBackgroundTasks(sessionID, psID, "provider session retrying")
				cur.retryFailure = ev.Failure
				cur.retryErrorMsg = ev.ErrorMessage
				cur.retryAuto.Store(true)
				cur.closeDone()
				return
			}
			if isSubprocessCredentialDriver(pump.lease.DriverKind) && shouldRecycleLeaseOnFailure(ev.Failure.GetKind()) {
				pump.lease.SetInTurn(false)
				stopWatchdog()
				e.mu.Lock()
				if e.pumps[psID] == pump {
					delete(e.pumps, psID)
				}
				e.mu.Unlock()
				e.sup.DetachSession(psID, pumpSess, false)
				e.settleSessionBackgroundTasks(sessionID, psID, "provider session recycled")
				if cur != nil {
					cp, cumStat := e.captureTurnCheckpoint(sessionID, cur.runID, cur.ordinal, cur.workdir, cur.prevTreeOID)
					e.finishRunFailedWithCheckpoint(sessionID, cur.runID, ev.ErrorCode, ev.ErrorMessage, ev.Failure, cp, cumStat)
					cur.closeDone()
				}
				return
			}
			if cur != nil {
				cp, cumStat := e.captureTurnCheckpoint(sessionID, cur.runID, cur.ordinal, cur.workdir, cur.prevTreeOID)
				pump.lease.SetInTurn(false)
				e.finishRunFailedWithCheckpoint(sessionID, cur.runID, ev.ErrorCode, ev.ErrorMessage, ev.Failure, cp, cumStat)
				cur.closeDone()
			} else {
				pump.lease.SetInTurn(false)
			}
		}
	}
}

const (
	oomKilledCode    = "oom_killed"
	oomKilledReason  = "session exceeded memory limit (OOM)"
	oomKilledMessage = "session exceeded memory limit and was killed by the OS memory guardrail"
	oomKilledHint    = "a command in this session used too much memory and triggered an OOM kill; narrow the workload or reduce concurrency before continuing"
)

func oomKilledFailure() *runtime.Failure {
	return &runtime.Failure{
		Kind:         sessionv1.FailureKind_FAILURE_KIND_AGENT_CRASHED,
		Message:      oomKilledMessage,
		Hint:         oomKilledHint,
		NonRetryable: true,
	}
}

func truncateTurnOutput(output string) (string, bool) {
	if len(output) <= 32768 {
		return output, false
	}
	cut := 32768
	for cut > 0 && !utf8.RuneStart(output[cut]) {
		cut--
	}
	return output[:cut] + "\n...[output truncated]...", true
}

func firstInProgressTodoText(steps []*sessionv1.TodoStep) string {
	for _, st := range steps {
		if st.GetStatus() == "in_progress" {
			if txt := strings.TrimSpace(st.GetText()); txt != "" {
				return txt
			}
		}
	}
	return ""
}

func (e *Engine) shouldHoldRunForBackground(sessionID, runID string, pump *leasePump) (hold bool, hasAwaitedBg bool, pendingWake bool) {
	if sess, err := e.st.Session(sessionID); err == nil && sess.ActiveBackgroundCount > 0 {
		hasAwaitedBg = true
	}
	runHadAwaitedBg := hasAwaitedBg
	if !runHadAwaitedBg && runID != "" {
		if bgs, err := e.st.BackgroundTasks(sessionID); err == nil {
			for _, bt := range bgs {
				if bt.RunId == runID && bt.Awaited && bt.Kind != sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON {
					runHadAwaitedBg = true
					break
				}
			}
		}
	}
	if runHadAwaitedBg && pump != nil && pump.lease != nil && pump.lease.Session != nil {
		if probe, ok := pump.lease.Session.(runtime.WakeupProbe); ok && probe.PendingWakeup() {
			pendingWake = true
		}
	}
	return hasAwaitedBg || pendingWake, hasAwaitedBg, pendingWake
}

func (e *Engine) scheduleWakeupHandoffCheck(pump *leasePump, runID string, delay time.Duration) {
	if pump == nil || runID == "" || e.bgCtx.Err() != nil {
		return
	}
	pump.mu.Lock()
	if pump.active == nil || pump.active.runID != runID || !pump.active.awaitingWakeup {
		pump.mu.Unlock()
		return
	}
	if pump.handoffTimer != nil {
		pump.handoffTimer.Stop()
	}
	if pump.handoffStartedAt.IsZero() {
		pump.handoffStartedAt = time.Now()
	}
	pump.handoffTimer = time.AfterFunc(delay, func() {
		if e.bgCtx.Err() != nil || !pump.isAwaitingWakeup(runID) {
			return
		}
		sessionID := pump.lease.SessionID
		psID := pump.lease.ProviderSessionID
		_, hasAwaitedBg, pendingWake := e.shouldHoldRunForBackground(sessionID, runID, pump)
		if hasAwaitedBg {
			pump.cancelHandoffTimer()
			return
		}
		if pendingWake {
			pump.mu.Lock()
			started := pump.handoffStartedAt
			pump.mu.Unlock()
			if time.Since(started) < 2*time.Minute {
				e.scheduleWakeupHandoffCheck(pump, runID, 250*time.Millisecond)
				return
			}
		}
		cur := pump.takeAwaitingIf(runID)
		if cur == nil {
			return
		}
		pump.mu.Lock()
		resultText := cur.lastResultText
		planToReview := cur.heldPlan
		questionToAsk := cur.heldQuestion
		pump.mu.Unlock()
		capturedCp, cumStat := e.captureTurnCheckpoint(sessionID, cur.runID, cur.ordinal, cur.workdir, cur.prevTreeOID)
		pump.lease.SetInTurn(false)
		e.finishRunCompleted(sessionID, cur.runID, psID, capturedCp, cumStat, resultText, planToReview, questionToAsk)
		cur.closeDone()
	})
	pump.mu.Unlock()
}

func scopeRunItemID(runID, rawID, fallbackPrefix string) string {
	if rawID == "" {
		return fallbackPrefix + "_" + runID
	}
	if strings.HasPrefix(rawID, runID+":") || strings.HasSuffix(rawID, "_"+runID) {
		return rawID
	}
	return runID + ":" + rawID
}

func scopeSegmentItemID(runID string, segmentSeq uint32, rawID, fallbackPrefix string) string {
	if segmentSeq == 0 {
		return scopeRunItemID(runID, rawID, fallbackPrefix)
	}
	if rawID == "" {
		return fmt.Sprintf("%s_%d_%s", fallbackPrefix, segmentSeq, runID)
	}
	segPrefix := fmt.Sprintf("%s:seg%d:", runID, segmentSeq)
	if strings.HasPrefix(rawID, segPrefix) {
		return rawID
	}
	return segPrefix + rawID
}

func excerptText(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "…"
}

func summarizeDiffFiles(files []*sessionv1.CheckpointFile) *sessionv1.DiffStat {
	if len(files) == 0 {
		return nil
	}
	st := &sessionv1.DiffStat{FilesChanged: uint32(len(files))}
	for _, f := range files {
		st.Insertions += f.Additions
		st.Deletions += f.Deletions
	}
	return st
}

func normSelectionModel(m string) string {
	m = strings.TrimSpace(m)
	if m == "default" {
		return ""
	}
	return m
}

func sameModelAndInstance(a, b *sessionv1.ModelSelection) bool {
	return a.GetInstanceId() == b.GetInstanceId() && normSelectionModel(a.GetModel()) == normSelectionModel(b.GetModel())
}

func maybeRecordModelSwitchBeforeRunTx(tx *store.Tx, sessionID string, run *sessionv1.Run) (*sessionv1.TurnItem, error) {
	if run == nil || run.Ordinal <= 1 || run.ModelSelection == nil {
		return nil, nil
	}
	prior, err := tx.PriorRun(sessionID, run.Ordinal)
	if err != nil || prior == nil || prior.ModelSelection == nil {
		return nil, nil
	}
	if sameModelAndInstance(prior.ModelSelection, run.ModelSelection) {
		return nil, nil
	}
	it := &sessionv1.TurnItem{
		ItemId:        "sw_" + run.RunId,
		SessionId:     sessionID,
		RunId:         run.RunId,
		Kind:          sessionv1.TurnItemKind_TURN_ITEM_KIND_MODEL_SWITCH,
		Status:        "completed",
		FromSelection: proto.Clone(prior.ModelSelection).(*sessionv1.ModelSelection),
		ToSelection:   proto.Clone(run.ModelSelection).(*sessionv1.ModelSelection),
	}
	if err := tx.PutTurnItem(it); err != nil {
		return nil, err
	}
	return it, nil
}

func (e *Engine) recordSwitchItem(sessionID, runID string, fromSel, toSel *sessionv1.ModelSelection, handoffStrategy, summary string) {
	kind := sessionv1.TurnItemKind_TURN_ITEM_KIND_MODEL_SWITCH
	if handoffStrategy != "" {
		kind = sessionv1.TurnItemKind_TURN_ITEM_KIND_HANDOFF
	}
	itemID := "sw_" + runID
	evs, _ := e.st.Mutate(func(tx *store.Tx) error {
		if existing, err := tx.GetTurnItem(sessionID, itemID); err == nil && existing != nil {
			if existing.FromSelection != nil {
				fromSel = existing.FromSelection
			}
			if handoffStrategy == "" && existing.Kind == kind {
				return nil
			}
		}
		it := &sessionv1.TurnItem{
			ItemId:          itemID,
			SessionId:       sessionID,
			RunId:           runID,
			Kind:            kind,
			Status:          "completed",
			FromSelection:   fromSel,
			ToSelection:     toSel,
			HandoffStrategy: handoffStrategy,
			Text:            summary,
		}
		if err := tx.PutTurnItem(it); err != nil {
			return err
		}
		return tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: sessionID,
			Type:      "item.updated",
			Item:      it,
		})
	})
	e.publish(evs, nil)
}

// currentInPlaceBranch returns the working tree's current Git branch for an
// in_place session so post-turn metadata tracks branches created or switched
// by the agent.
func (e *Engine) currentInPlaceBranch(ctx context.Context, sess *sessionv1.Session, cp *sessionv1.Checkpoint, gitStatus *sessionv1.GitStatus) string {
	if sess == nil || sess.GetWorkspaceStrategy().GetMode() != identityv1.Workspace_WORKSPACE_IN_PLACE {
		return ""
	}
	if cp != nil {
		if b := strings.TrimSpace(gitStatus.GetBranch()); b != "" {
			return b
		}
	}
	ws, err := e.st.Workspace(sess.ProjectId)
	if err != nil || !vcs.IsGitRepo(ctx, ws.Path) {
		return ""
	}
	return strings.TrimSpace(vcs.CurrentBranch(ctx, ws.Path))
}

func (e *Engine) finishRunCompleted(sessionID, runID, psID string, cp *sessionv1.Checkpoint, cumStat *sessionv1.DiffStat, resultText string, pendingPlan *sessionv1.PlanReviewPayload, pendingQuestion *sessionv1.UserInputPayload) {
	e.maybeRefineTitleBeforeTurnEnd(sessionID, runID, cp, resultText)
	unlock := e.lockSession(sessionID)
	preSess, _ := e.st.Session(sessionID)
	gitStatus := e.inspectSessionGitStatus(e.bgCtx, preSess, cp, cumStat)
	syncedBranch := e.currentInPlaceBranch(e.bgCtx, preSess, cp, gitStatus)
	if pendingPlan != nil {
		if existing, rErr := e.st.RuntimeRequests(sessionID); rErr == nil {
			for _, rq := range existing {
				if rq.RunId == runID && rq.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_PLAN_REVIEW {
					pendingPlan = nil
					break
				}
			}
		}
	}
	var nextQueued *sessionv1.Run
	var nextItem *sessionv1.TurnItem
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sess, err := tx.GetSession(sessionID)
		if err != nil {
			return err
		}
		if sess.Progress == nil {
			sess.Progress = &sessionv1.SessionProgress{}
		}
		r, err := tx.GetRun(runID)
		if err != nil {
			return err
		}
		if r.Status != sessionv1.RunStatus_RUN_STATUS_RUNNING && r.Status != sessionv1.RunStatus_RUN_STATUS_WAITING_REQUEST {
			return nil
		}
		settled, _ := tx.SettleRunItems(sessionID, runID, "completed")
		for _, sit := range settled {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sessionID,
				Type:      "item.updated",
				Item:      sit,
			}); err != nil {
				return err
			}
		}
		r.Status = sessionv1.RunStatus_RUN_STATUS_COMPLETED
		r.CompletedAt = timestamppb.Now()
		var cpItem *sessionv1.TurnItem
		if cp != nil {
			r.CheckpointId = cp.CheckpointId
			if err := tx.PutCheckpoint(cp); err != nil {
				return err
			}
			cpItem = &sessionv1.TurnItem{
				ItemId:       "ckpt_" + cp.CheckpointId,
				SessionId:    sessionID,
				RunId:        runID,
				Kind:         sessionv1.TurnItemKind_TURN_ITEM_KIND_CHECKPOINT,
				Status:       "completed",
				CheckpointId: cp.CheckpointId,
			}
			_ = tx.PutTurnItem(cpItem)
		}
		if cumStat != nil {
			sess.Progress.DiffStat = cumStat
		}
		sess.GitStatus = gitStatus
		if syncedBranch != "" && sess.GetWorkspaceStrategy().GetMode() == identityv1.Workspace_WORKSPACE_IN_PLACE {
			if sess.WorkspaceStrategy.Branch != syncedBranch {
				sess.WorkspaceStrategy.Branch = syncedBranch
			}
		}
		if strings.TrimSpace(resultText) != "" {
			sess.Result = resultText
			sess.Progress.LastMessageExcerpt = excerptText(resultText, 240)
		}
		if err := tx.PutRun(r); err != nil {
			return err
		}
		if ps, psErr := tx.GetProviderSession(psID); psErr == nil {
			ps.SyncedRunOrdinal = r.Ordinal
			_ = tx.PutProviderSession(ps)
		}

		queued, _ := tx.QueuedRuns(sessionID)
		var completedSess *sessionv1.Session
		var resumeReq *sessionv1.RuntimeRequest
		var resumeReqItem *sessionv1.TurnItem
		if len(queued) > 0 && !sess.QueueHeld {
			completedSess = proto.Clone(sess).(*sessionv1.Session)
			completedSess.ActiveRunId = ""
			completedSess.QueuedRunCount = uint32(len(queued))
			completedSess.Status = sessionv1.SessionStatus_SESSION_STATUS_QUEUED
			syncSessionSummary(completedSess)

			now := timestamppb.Now()
			nextQueued = queued[0]
			sess.Result = ""
			sess.Progress.TurnCount++
			sess.Progress.LastMessageExcerpt = "" // what the agent says in this turn
			sess.Progress.TurnStartedAt = now
			nextQueued.Ordinal = sess.Progress.TurnCount
			nextQueued.Status = sessionv1.RunStatus_RUN_STATUS_RUNNING
			nextQueued.StartedAt = now
			if err := tx.PutRun(nextQueued); err != nil {
				return err
			}
			nextItem = activateQueuedRunItemTx(tx, sessionID, nextQueued, now)
			sess.ActiveRunId = nextQueued.RunId
			sess.QueuedRunCount = uint32(len(queued) - 1)
			sess.Status = sessionv1.SessionStatus_SESSION_STATUS_RUNNING
			sess.ModelSelection = nextQueued.ModelSelection
			sess.EffectiveRuntimeMode = nextQueued.RuntimeMode
			sess.InteractionMode = nextQueued.InteractionMode
			sess.PendingRequestId = ""
			sess.Progress.PendingQuestion = nil
		} else if pendingPlan != nil {
			reqID := newID("req")
			resumeReq = &sessionv1.RuntimeRequest{
				RequestId:    reqID,
				SessionId:    sessionID,
				RunId:        runID,
				Kind:         sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_PLAN_REVIEW,
				Status:       sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING,
				ResponseMode: sessionv1.ResponseMode_RESPONSE_MODE_RESUME_TURN,
				PlanReview:   pendingPlan,
			}
			if err := tx.PutRuntimeRequest(resumeReq); err != nil {
				return err
			}
			resumeReqItem = &sessionv1.TurnItem{
				ItemId:    "reqitm_" + reqID,
				SessionId: sessionID,
				RunId:     runID,
				Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_RUNTIME_REQUEST,
				Status:    "waiting",
				RequestId: reqID,
			}
			if err := tx.PutTurnItem(resumeReqItem); err != nil {
				return err
			}
			sess.ActiveRunId = ""
			sess.QueuedRunCount = uint32(len(queued))
			sess.Status = sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT
			sess.PendingRequestId = reqID
			sess.Progress.PendingQuestion = nil
		} else if pendingQuestion != nil && sess.GetHerSource() == nil {
			// In a place on a chat channel she asks the people there, who answer there; the owner is
			// not kept waiting on it (docs/her-channels.md §4.6).
			// The agent ended its turn on a question (Her's, docs/her-conversations.md §5.3): the session
			// waits on it, and the answer, or any message, starts the next turn.
			reqID := newID("req")
			resumeReq = &sessionv1.RuntimeRequest{
				RequestId:    reqID,
				SessionId:    sessionID,
				RunId:        runID,
				Kind:         sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT,
				Status:       sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING,
				ResponseMode: sessionv1.ResponseMode_RESPONSE_MODE_RESUME_TURN,
				UserInput:    pendingQuestion,
			}
			if err := tx.PutRuntimeRequest(resumeReq); err != nil {
				return err
			}
			resumeReqItem = &sessionv1.TurnItem{
				ItemId:    "reqitm_" + reqID,
				SessionId: sessionID,
				RunId:     runID,
				Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_RUNTIME_REQUEST,
				Status:    "waiting",
				RequestId: reqID,
			}
			if err := tx.PutTurnItem(resumeReqItem); err != nil {
				return err
			}
			sess.ActiveRunId = ""
			sess.QueuedRunCount = uint32(len(queued))
			sess.Status = sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT
			sess.PendingRequestId = reqID
			sess.Progress.PendingQuestion = &sessionv1.Question{
				QuestionId:           reqID,
				Turn:                 r.Ordinal,
				Items:                pendingQuestion.Questions,
				AskedAt:              timestamppb.Now(),
				LocalAnswerAvailable: true,
			}
		} else {
			sess.ActiveRunId = ""
			sess.QueuedRunCount = uint32(len(queued))
			keepBgReq := false
			if sess.PendingRequestId != "" {
				if curReq, rErr := tx.GetRuntimeRequest(sess.PendingRequestId); rErr == nil &&
					curReq.Status == sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING && curReq.RunId == "" {
					keepBgReq = true
				}
			}
			if len(queued) > 0 {
				sess.Status = sessionv1.SessionStatus_SESSION_STATUS_QUEUED
				sess.PendingRequestId = ""
				sess.Progress.PendingQuestion = nil
			} else if keepBgReq {
				sess.Status = sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT
			} else {
				sess.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
				sess.PendingRequestId = ""
				sess.Progress.PendingQuestion = nil
			}
		}
		if err := putSessionSynced(tx, sess); err != nil {
			return err
		}
		completedSnapshot := sess
		if completedSess != nil {
			completedSnapshot = completedSess
		}
		if err := tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId:  sessionID,
			Type:       "run.completed",
			Session:    completedSnapshot,
			Run:        r,
			Item:       cpItem,
			Checkpoint: cp,
		}); err != nil {
			return err
		}
		if resumeReq != nil {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sessionID,
				Type:      "request.created",
				Session:   sess,
				Run:       r,
				Item:      resumeReqItem,
				Request:   resumeReq,
			}); err != nil {
				return err
			}
		}
		return appendRunStarted(tx, sess, nextQueued, nextItem)
	})
	unlock()
	if err == nil {
		e.publish(events, nil)
		if nextQueued != nil {
			e.spawnRun(sessionID, nextQueued.RunId, nextQueued.Intent == sessionv1.DispatchIntent_DISPATCH_INTENT_FRESH_CONTEXT)
		} else if settled, sErr := e.st.Session(sessionID); sErr == nil {
			e.maybeTriggerGitHubPRSync([]*sessionv1.Session{settled})
		}
	}
}

func (e *Engine) finishRunInterrupted(sessionID, runID, reason string, cp *sessionv1.Checkpoint, cumStat *sessionv1.DiffStat) {
	unlock := e.lockSession(sessionID)
	preSess, _ := e.st.Session(sessionID)
	gitStatus := e.inspectSessionGitStatus(e.bgCtx, preSess, cp, cumStat)
	syncedBranch := e.currentInPlaceBranch(e.bgCtx, preSess, cp, gitStatus)
	var nextQueued *sessionv1.Run
	var nextItem *sessionv1.TurnItem
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sess, err := tx.GetSession(sessionID)
		if err != nil {
			return err
		}
		if sess.Progress == nil {
			sess.Progress = &sessionv1.SessionProgress{}
		}
		r, err := tx.GetRun(runID)
		if err != nil {
			return err
		}
		if r.Status == sessionv1.RunStatus_RUN_STATUS_INTERRUPTED || r.Status == sessionv1.RunStatus_RUN_STATUS_COMPLETED {
			return nil
		}
		settled, _ := tx.SettleRunItems(sessionID, runID, "interrupted")
		for _, sit := range settled {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sessionID,
				Type:      "item.updated",
				Item:      sit,
			}); err != nil {
				return err
			}
		}
		e.mu.Lock()
		if recorded := e.runInterruptedBy[runID]; recorded != "" {
			reason = recorded
			delete(e.runInterruptedBy, runID)
		}
		r.InterruptedBy = e.runInterrupter[runID]
		delete(e.runInterrupter, runID)
		e.mu.Unlock()
		if strings.TrimSpace(reason) == "" {
			reason = "interrupted"
		}
		intFailure := &sessionv1.Failure{
			Kind:    sessionv1.FailureKind_FAILURE_KIND_INTERRUPTED,
			Message: reason,
		}
		r.Status = sessionv1.RunStatus_RUN_STATUS_INTERRUPTED
		r.ErrorMessage = reason
		r.Failure = intFailure
		r.CompletedAt = timestamppb.Now()
		if cp != nil {
			r.CheckpointId = cp.CheckpointId
			_ = tx.PutCheckpoint(cp)
		}
		if cumStat != nil {
			sess.Progress.DiffStat = cumStat
		}
		sess.GitStatus = gitStatus
		if syncedBranch != "" && sess.GetWorkspaceStrategy().GetMode() == identityv1.Workspace_WORKSPACE_IN_PLACE {
			if sess.WorkspaceStrategy.Branch != syncedBranch {
				sess.WorkspaceStrategy.Branch = syncedBranch
			}
		}
		if err := tx.PutRun(r); err != nil {
			return err
		}
		queued, _ := tx.QueuedRuns(sessionID)
		if len(queued) > 0 && !sess.QueueHeld {
			now := timestamppb.Now()
			nextQueued = queued[0]
			sess.Result = ""
			sess.Progress.TurnCount++
			sess.Progress.LastMessageExcerpt = "" // what the agent says in this turn
			sess.Progress.TurnStartedAt = now
			sess.Progress.LastFailure = nil
			nextQueued.Ordinal = sess.Progress.TurnCount
			nextQueued.Status = sessionv1.RunStatus_RUN_STATUS_RUNNING
			nextQueued.StartedAt = now
			_ = tx.PutRun(nextQueued)
			nextItem = activateQueuedRunItemTx(tx, sessionID, nextQueued, now)
			sess.ActiveRunId = nextQueued.RunId
			sess.QueuedRunCount = uint32(len(queued) - 1)
			sess.Status = sessionv1.SessionStatus_SESSION_STATUS_RUNNING
			sess.ModelSelection = nextQueued.ModelSelection
			sess.EffectiveRuntimeMode = nextQueued.RuntimeMode
			sess.InteractionMode = nextQueued.InteractionMode
		} else {
			sess.ActiveRunId = ""
			sess.QueuedRunCount = uint32(len(queued))
			sess.Progress.LastFailure = intFailure
			if len(queued) > 0 {
				sess.Status = sessionv1.SessionStatus_SESSION_STATUS_QUEUED
			} else {
				sess.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
			}
		}
		supReq, supItem, dErr := dismissPendingRequestTx(tx, sess, nil)
		if dErr != nil {
			return dErr
		}
		sess.PendingRequestId = ""
		sess.Progress.PendingQuestion = nil
		if err := putSessionSynced(tx, sess); err != nil {
			return err
		}
		if supReq != nil {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sessionID,
				Type:      "request.resolved",
				Session:   sess,
				Item:      supItem,
				Request:   supReq,
			}); err != nil {
				return err
			}
		}
		if err := tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: sessionID,
			Type:      "run.interrupted",
			Session:   sess,
			Run:       r,
		}); err != nil {
			return err
		}
		return appendRunStarted(tx, sess, nextQueued, nextItem)
	})
	unlock()
	if err == nil {
		e.publish(events, nil)
		if nextQueued != nil {
			e.spawnRun(sessionID, nextQueued.RunId, nextQueued.Intent == sessionv1.DispatchIntent_DISPATCH_INTENT_FRESH_CONTEXT)
		} else if settled, sErr := e.st.Session(sessionID); sErr == nil {
			e.maybeTriggerGitHubPRSync([]*sessionv1.Session{settled})
		}
	}
}

func appendRunStarted(tx *store.Tx, sess *sessionv1.Session, run *sessionv1.Run, item *sessionv1.TurnItem) error {
	if run == nil {
		return nil
	}
	if swItem, err := tx.GetTurnItem(sess.SessionId, "sw_"+run.RunId); err == nil && swItem != nil {
		if err := tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: sess.SessionId,
			Type:      "item.updated",
			Session:   sess,
			Run:       run,
			Item:      swItem,
		}); err != nil {
			return err
		}
	}
	return tx.AppendEvent(&sessionv1.SessionEvent{
		SessionId: sess.SessionId,
		Type:      "run.started",
		Session:   sess,
		Run:       run,
		Item:      item,
	})
}

// activateQueuedRunItemTx materializes the root TurnItem for a queued Run starting its own turn.
// Inbound mail runs reuse their existing MESSAGE_RECEIVED item (re-sequenced to the start of the
// turn) instead of creating a duplicate USER_MESSAGE bubble.
func activateQueuedRunItemTx(tx *store.Tx, sessionID string, run *sessionv1.Run, now *timestamppb.Timestamp) *sessionv1.TurnItem {
	_, _ = maybeRecordModelSwitchBeforeRunTx(tx, sessionID, run)
	if items, err := tx.RunTurnItems(sessionID, run.RunId); err == nil {
		for _, existing := range items {
			if existing.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_MESSAGE_RECEIVED {
				if seq, sErr := tx.NextSeq(sessionID); sErr == nil {
					existing.Seq = seq
				}
				existing.CreatedAt = now
				_ = tx.PutTurnItem(existing)
				return existing
			}
		}
	}
	item := &sessionv1.TurnItem{
		ItemId:      newID("itm"),
		SessionId:   sessionID,
		RunId:       run.RunId,
		Kind:        sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE,
		Status:      "completed",
		Actor:       run.Author,
		Text:        run.Prompt,
		Attachments: run.Attachments,
		Quotes:      run.Quotes,
		ApprovedBy:  run.ApprovedBy,
	}
	_ = tx.PutTurnItem(item)
	return item
}

// promoteQueuedRunItemTx moves a queued Run's prompt into activeRunID when promoted to live steer.
// Inbound mail runs move their MESSAGE_RECEIVED item (marking MailDelivered="joined") instead of
// creating a second USER_MESSAGE item.
func promoteQueuedRunItemTx(tx *store.Tx, sessionID, activeRunID string, qRun *sessionv1.Run) *sessionv1.TurnItem {
	if items, err := tx.RunTurnItems(sessionID, qRun.RunId); err == nil {
		for _, existing := range items {
			if existing.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_MESSAGE_RECEIVED {
				existing.RunId = activeRunID
				existing.MailDelivered = "joined"
				if seq, sErr := tx.NextSeq(sessionID); sErr == nil {
					existing.Seq = seq
				}
				existing.CreatedAt = timestamppb.Now()
				_ = tx.PutTurnItem(existing)
				return existing
			}
		}
	}
	item := &sessionv1.TurnItem{
		ItemId:      newID("itm"),
		SessionId:   sessionID,
		RunId:       activeRunID,
		Kind:        sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE,
		Status:      "promoted_to_steer",
		Actor:       qRun.Author,
		Text:        qRun.Prompt,
		Attachments: qRun.Attachments,
		Quotes:      qRun.Quotes,
		ApprovedBy:  qRun.ApprovedBy,
	}
	_ = tx.PutTurnItem(item)
	return item
}

func (e *Engine) finishRunFailed(sessionID, runID, code, msg string, f *runtime.Failure) {
	e.finishRunFailedWithCheckpoint(sessionID, runID, code, msg, f, nil, nil)
}

func (e *Engine) finishRunFailedWithCheckpoint(sessionID, runID, code, msg string, f *runtime.Failure, cp *sessionv1.Checkpoint, cumStat *sessionv1.DiffStat) {
	e.cancelTitleGen(sessionID)
	e.waitTitleGen(sessionID, 2*time.Second)
	unlock := e.lockSession(sessionID)
	preSess, _ := e.st.Session(sessionID)
	gitStatus := e.inspectSessionGitStatus(e.bgCtx, preSess, cp, cumStat)
	var syncedBranch string
	if code != workspaceErrorCode {
		syncedBranch = e.currentInPlaceBranch(e.bgCtx, preSess, cp, gitStatus)
	}
	var protoFail *sessionv1.Failure
	if f != nil {
		protoFail = f.Proto()
	} else {
		protoFail = &sessionv1.Failure{
			Kind:    sessionv1.FailureKind_FAILURE_KIND_UNKNOWN,
			Message: msg,
		}
	}
	var nextQueued *sessionv1.Run
	var nextItem *sessionv1.TurnItem
	var failedTurnOrd uint32
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sess, err := tx.GetSession(sessionID)
		if err != nil {
			return err
		}
		if sess.Progress == nil {
			sess.Progress = &sessionv1.SessionProgress{}
		}
		if sess.TitleGenerating {
			sess.TitleGenerating = false
			if sess.TitleState == sessionv1.TitleState_TITLE_STATE_SEED {
				sess.TitleState = sessionv1.TitleState_TITLE_STATE_PROVISIONAL
			}
		}
		r, err := tx.GetRun(runID)
		if err != nil {
			return err
		}
		if r.Status != sessionv1.RunStatus_RUN_STATUS_RUNNING && r.Status != sessionv1.RunStatus_RUN_STATUS_WAITING_REQUEST {
			return nil
		}
		failedTurnOrd = r.Ordinal
		settled, _ := tx.SettleRunItems(sessionID, runID, "failed")
		for _, sit := range settled {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sessionID,
				Type:      "item.updated",
				Item:      sit,
			}); err != nil {
				return err
			}
		}
		r.Status = sessionv1.RunStatus_RUN_STATUS_FAILED
		r.Failure = protoFail
		r.ErrorCode = code
		r.ErrorMessage = msg
		r.CompletedAt = timestamppb.Now()
		if cp != nil {
			r.CheckpointId = cp.CheckpointId
			_ = tx.PutCheckpoint(cp)
		}
		if cumStat != nil {
			sess.Progress.DiffStat = cumStat
		}
		sess.GitStatus = gitStatus
		if syncedBranch != "" && sess.GetWorkspaceStrategy().GetMode() == identityv1.Workspace_WORKSPACE_IN_PLACE {
			if sess.WorkspaceStrategy.Branch != syncedBranch {
				sess.WorkspaceStrategy.Branch = syncedBranch
			}
		}
		if err := tx.PutRun(r); err != nil {
			return err
		}
		errItem := &sessionv1.TurnItem{
			ItemId:    newID("err"),
			SessionId: sessionID,
			RunId:     runID,
			Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_ERROR,
			Status:    "failed",
			Text:      msg,
			Failure:   protoFail,
		}
		_ = tx.PutTurnItem(errItem)
		queued, _ := tx.QueuedRuns(sessionID)
		var supReq *sessionv1.RuntimeRequest
		var supItem *sessionv1.TurnItem
		if sess.ActiveRunId == runID {
			var dErr error
			supReq, supItem, dErr = dismissPendingRequestTx(tx, sess, nil)
			if dErr != nil {
				return dErr
			}
			sess.PendingRequestId = ""
			sess.Progress.PendingQuestion = nil
			isStall := protoFail.GetKind() == sessionv1.FailureKind_FAILURE_KIND_STALLED
			if isStall && len(queued) > 0 && !sess.QueueHeld {
				now := timestamppb.Now()
				nextQueued = queued[0]
				sess.Error = ""
				sess.Progress.LastFailure = nil
				sess.Progress.TurnCount++
				sess.Progress.LastMessageExcerpt = "" // what the agent says in this turn
				sess.Progress.TurnStartedAt = now
				nextQueued.Ordinal = sess.Progress.TurnCount
				nextQueued.Status = sessionv1.RunStatus_RUN_STATUS_RUNNING
				nextQueued.StartedAt = now
				_ = tx.PutRun(nextQueued)
				nextItem = activateQueuedRunItemTx(tx, sessionID, nextQueued, now)
				sess.ActiveRunId = nextQueued.RunId
				sess.QueuedRunCount = uint32(len(queued) - 1)
				sess.Status = sessionv1.SessionStatus_SESSION_STATUS_RUNNING
				sess.ModelSelection = nextQueued.ModelSelection
				sess.EffectiveRuntimeMode = nextQueued.RuntimeMode
				sess.InteractionMode = nextQueued.InteractionMode
			} else {
				sess.ActiveRunId = ""
				sess.Progress.LastFailure = protoFail
				sess.Error = msg
				sess.QueuedRunCount = uint32(len(queued))
				if len(queued) > 0 {
					sess.QueueHeld = true
				}
				isCrash := code == workspaceErrorCode ||
					code == "provider_unavailable" ||
					code == "session_closed" ||
					code == oomKilledCode ||
					protoFail.GetKind() == sessionv1.FailureKind_FAILURE_KIND_AGENT_CRASHED ||
					protoFail.GetKind() == sessionv1.FailureKind_FAILURE_KIND_START_FAILED
				if isCrash {
					sess.Status = sessionv1.SessionStatus_SESSION_STATUS_CRASHED
				} else {
					sess.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
				}
			}
		}
		if err := putSessionSynced(tx, sess); err != nil {
			return err
		}
		if supReq != nil {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sessionID,
				Type:      "request.resolved",
				Session:   sess,
				Item:      supItem,
				Request:   supReq,
			}); err != nil {
				return err
			}
		}
		if err := tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: sessionID,
			Type:      "run.failed",
			Session:   sess,
			Run:       r,
			Item:      errItem,
		}); err != nil {
			return err
		}
		return appendRunStarted(tx, sess, nextQueued, nextItem)
	})
	unlock()
	if err == nil {
		if failedTurnOrd > 0 && protoFail.GetKind() != sessionv1.FailureKind_FAILURE_KIND_INTERRUPTED {
			e.log.Warn("turn failed", "session", sessionID, "turn", failedTurnOrd, "kind", protoFail.GetKind().String(), "message", protoFail.GetMessage())
		}
		e.publish(events, nil)
		if nextQueued != nil {
			e.spawnRun(sessionID, nextQueued.RunId, nextQueued.Intent == sessionv1.DispatchIntent_DISPATCH_INTENT_FRESH_CONTEXT)
		}
	}
}

// ---------------------------------------------------------------------------
// Policy Gate & Durable RuntimeRequest Lifecycle

func (e *Engine) makeGate(sessionID, workdir string) runtime.GateFunc {
	return func(ctx context.Context, req runtime.ToolGateRequest) (runtime.ToolGateResult, error) {
		sess, err := e.st.Session(sessionID)
		if err != nil {
			return runtime.ToolGateResult{}, err
		}
		if store.SideOf(sess) != "" {
			return e.sideGate(sess.ProjectId, workdir, req), nil
		}
		if !req.Background && sess.ActiveProviderSessionId != "" {
			if pump := e.getLeasePump(sess.ActiveProviderSessionId); pump != nil {
				if sess.ActiveRunId == "" {
					if h := e.ensureContinuationTurn(pump); h != nil {
						if refreshed, rErr := e.st.Session(sessionID); rErr == nil {
							sess = refreshed
						}
					}
				} else {
					pump.resumeActiveWakeup()
				}
			}
		}
		runID := sess.ActiveRunId
		if req.Background {
			runID = ""
		}
		var curRun *sessionv1.Run
		if runID != "" {
			curRun, _ = e.st.Run(runID)
		}

		if req.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_TOOL_APPROVAL && req.Approval != nil {
			var extraRoots []string
			if e.cfg.ReadDirs != nil {
				extraRoots = e.cfg.ReadDirs(sess.ProjectId)
			}
			sandbox := policy.SandboxScope{WorkspaceRoot: workdir, ExtraRoots: extraRoots}
			if !req.Delegated {
				mode, imode := sess.EffectiveRuntimeMode, sess.InteractionMode
				if curRun != nil {
					mode, imode = curRun.RuntimeMode, curRun.InteractionMode
				}
				rules, _ := e.st.AllowRules(sessionID)
				dec := policy.EvaluateTool(policy.ToolEvalInput{
					Category:        req.Approval.ToolCategory,
					ToolName:        req.Approval.ToolName,
					Command:         req.Approval.Command,
					TargetPath:      req.Approval.TargetPath,
					EffectiveMode:   mode,
					GrantCeiling:    e.st.RunGrantCeiling(runID),
					InteractionMode: imode,
					Sandbox:         sandbox,
					AllowedRuleKeys: rules,
				})
				if dec.Allow {
					return runtime.ToolGateResult{Allowed: true}, nil
				}
				if dec.DenyImmediately {
					return runtime.ToolGateResult{Allowed: false, Feedback: dec.Reason}, nil
				}
				req.Approval.OutsideWorkspace = dec.OutsideWorkspace
				req.Approval.RuleKey = dec.RuleKey
				if req.Approval.Reason == "" {
					req.Approval.Reason = dec.Reason
				}
			} else if req.Approval.TargetPath != "" && workdir != "" {
				inside, _, _ := sandbox.CheckPath(req.Approval.TargetPath)
				req.Approval.OutsideWorkspace = !inside
			}
		}

		// Handle question_timeout_seconds == 0 (no one can answer; resolve immediately without pausing).
		var qTimeout time.Duration
		if req.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT {
			if curRun != nil && curRun.QuestionTimeoutSeconds != nil {
				if *curRun.QuestionTimeoutSeconds == 0 {
					return runtime.ToolGateResult{Allowed: false, Feedback: noAnswerersPrompt}, nil
				}
				qTimeout = time.Duration(*curRun.QuestionTimeoutSeconds) * time.Second
			} else {
				qTimeout = e.cfg.QuestionTimeout
			}
		}

		if req.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT {
			e.maybeRefineTitleBeforeTurnEnd(sessionID, runID, nil, "")
		}

		reqID := newID("req")
		waitCh := make(chan runtime.ToolGateResult, 1)
		e.mu.Lock()
		e.waiters[reqID] = waitCh
		if req.Deliver != nil {
			e.deliverers[reqID] = req.Deliver
		}
		e.mu.Unlock()
		defer func() {
			e.mu.Lock()
			delete(e.waiters, reqID)
			delete(e.deliverers, reqID)
			e.mu.Unlock()
		}()

		now := time.Now()
		var expiresAt *timestamppb.Timestamp
		if qTimeout > 0 {
			expiresAt = timestamppb.New(now.Add(qTimeout))
		} else if !req.ExpiresAt.IsZero() {
			expiresAt = timestamppb.New(req.ExpiresAt)
		}

		rr := &sessionv1.RuntimeRequest{
			RequestId:    reqID,
			SessionId:    sessionID,
			RunId:        runID,
			Kind:         req.Kind,
			Status:       sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING,
			ResponseMode: sessionv1.ResponseMode_RESPONSE_MODE_LIVE_RPC,
			Approval:     req.Approval,
			UserInput:    req.UserInput,
			PlanReview:   req.Plan,
			SecretInput:  req.Secret,
			ExpiresAt:    expiresAt,
		}
		events, err := e.st.Mutate(func(tx *store.Tx) error {
			sNow, err := tx.GetSession(sessionID)
			if err != nil {
				return err
			}
			if sNow.Progress == nil {
				sNow.Progress = &sessionv1.SessionProgress{}
			}
			var rNow *sessionv1.Run
			if runID != "" {
				rNow, err = tx.GetRun(runID)
				if err != nil {
					return err
				}
				rNow.Status = sessionv1.RunStatus_RUN_STATUS_WAITING_REQUEST
			}
			sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT
			sNow.PendingRequestId = reqID
			if req.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT && req.UserInput != nil {
				var turn uint32
				if rNow != nil {
					turn = rNow.Ordinal
				}
				sNow.Progress.PendingQuestion = &sessionv1.Question{
					QuestionId:           reqID,
					Turn:                 turn,
					Items:                req.UserInput.Questions,
					AskedAt:              timestamppb.New(now),
					ExpiresAt:            expiresAt,
					LocalAnswerAvailable: true,
				}
			}
			if err := tx.PutRuntimeRequest(rr); err != nil {
				return err
			}
			item := &sessionv1.TurnItem{
				ItemId:    "reqitm_" + reqID,
				SessionId: sessionID,
				RunId:     runID,
				Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_RUNTIME_REQUEST,
				Status:    "waiting",
				RequestId: reqID,
			}
			if err := tx.PutTurnItem(item); err != nil {
				return err
			}
			if rNow != nil {
				if err := tx.PutRun(rNow); err != nil {
					return err
				}
			}
			if err := putSessionSynced(tx, sNow); err != nil {
				return err
			}
			return tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sessionID,
				Type:      "request.created",
				Session:   sNow,
				Run:       rNow,
				Item:      item,
				Request:   rr,
			})
		})
		if err != nil {
			return runtime.ToolGateResult{}, err
		}
		e.publish(events, nil)

		var timerC <-chan time.Time
		if qTimeout > 0 {
			timer := time.NewTimer(qTimeout)
			defer timer.Stop()
			timerC = timer.C
		}

		var runDoneCh <-chan struct{}
		if !req.Background && runID != "" {
			e.mu.Lock()
			runDoneCh = e.runDoneChs[runID]
			e.mu.Unlock()
		}

		expirePending := func() {
			if e.bgCtx.Err() == nil {
				expEvs, _ := e.st.Mutate(func(tx *store.Tx) error {
					cur, err := tx.GetRuntimeRequest(reqID)
					if err != nil || cur.Status != sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING {
						return nil
					}
					cur.Status = sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_DISMISSED
					if cur.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT {
						cur.QuestionResolution = sessionv1.QuestionResolution_QUESTION_RESOLUTION_CANCELLED
					}
					cur.ResolvedAt = timestamppb.Now()
					if err := tx.PutRuntimeRequest(cur); err != nil {
						return err
					}
					reqItem := &sessionv1.TurnItem{
						ItemId:    "reqitm_" + reqID,
						SessionId: sessionID,
						RunId:     cur.RunId,
						Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_RUNTIME_REQUEST,
						Status:    "dismissed",
						RequestId: reqID,
					}
					_ = tx.PutTurnItem(reqItem)
					sNow, sErr := tx.GetSession(sessionID)
					if sErr == nil && !req.Delegated && sNow.PendingRequestId == reqID {
						sNow.PendingRequestId = ""
						if sNow.Progress != nil {
							sNow.Progress.PendingQuestion = nil
						}
						_ = putSessionSynced(tx, sNow)
					}
					return tx.AppendEvent(&sessionv1.SessionEvent{
						SessionId: sessionID,
						Type:      "request.resolved",
						Session:   sNow,
						Item:      reqItem,
						Request:   cur,
					})
				})
				e.publish(expEvs, nil)
			}
		}

		select {
		case res := <-waitCh:
			if res.CancelTurn {
				expirePending()
			}
			return res, nil
		case <-timerC:
			expEvs, _ := e.st.Mutate(func(tx *store.Tx) error {
				cur, err := tx.GetRuntimeRequest(reqID)
				if err != nil || cur.Status != sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING {
					return nil
				}
				cur.Status = sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_EXPIRED
				cur.QuestionResolution = sessionv1.QuestionResolution_QUESTION_RESOLUTION_TIMED_OUT
				cur.ResolvedAt = timestamppb.Now()
				_ = tx.PutRuntimeRequest(cur)
				reqItem := &sessionv1.TurnItem{
					ItemId:    "reqitm_" + reqID,
					SessionId: sessionID,
					RunId:     runID,
					Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_RUNTIME_REQUEST,
					Status:    "expired",
					RequestId: reqID,
				}
				_ = tx.PutTurnItem(reqItem)
				sNow, sErr := tx.GetSession(sessionID)
				if sErr != nil {
					return nil
				}
				if rNow, rErr := tx.GetRun(runID); rErr == nil {
					rNow.Status = sessionv1.RunStatus_RUN_STATUS_RUNNING
					_ = tx.PutRun(rNow)
				}
				if sNow.ActiveRunId != "" {
					sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_RUNNING
				} else {
					sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
				}
				if sNow.PendingRequestId == reqID {
					sNow.PendingRequestId = ""
				}
				if sNow.Progress != nil {
					sNow.Progress.PendingQuestion = nil
				}
				_ = putSessionSynced(tx, sNow)
				return tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId: sessionID,
					Type:      "request.resolved",
					Session:   sNow,
					Item:      reqItem,
					Request:   cur,
				})
			})
			e.publish(expEvs, nil)
			return runtime.ToolGateResult{Allowed: false, Feedback: fmt.Sprintf(noAnswerQuestionFormat, qTimeout)}, nil
		case <-runDoneCh:
			expirePending()
			return runtime.ToolGateResult{CancelTurn: true}, context.Canceled
		case <-ctx.Done():
			expirePending()
			if req.Delegated {
				// Answered where the agent itself asked (Her's chat): the turn goes on.
				e.resumeAfterRequest(sessionID, runID, reqID)
			}
			return runtime.ToolGateResult{CancelTurn: true}, ctx.Err()
		}
	}
}

// resumeAfterRequest puts a session back to running once a request it waited on was settled
// elsewhere, unless it already waits on another.
func (e *Engine) resumeAfterRequest(sessionID, runID, reqID string) {
	if e.bgCtx.Err() != nil {
		return
	}
	evs, _ := e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(sessionID)
		if err != nil || sNow.PendingRequestId != reqID {
			return nil
		}
		sNow.PendingRequestId = ""
		if sNow.Progress != nil {
			sNow.Progress.PendingQuestion = nil
		}
		if rNow, rErr := tx.GetRun(runID); rErr == nil && rNow.Status == sessionv1.RunStatus_RUN_STATUS_WAITING_REQUEST {
			rNow.Status = sessionv1.RunStatus_RUN_STATUS_RUNNING
			_ = tx.PutRun(rNow)
		}
		if sNow.Status == sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT {
			if sNow.ActiveRunId != "" {
				sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_RUNNING
			} else {
				sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
			}
		}
		if err := putSessionSynced(tx, sNow); err != nil {
			return err
		}
		return tx.AppendEvent(&sessionv1.SessionEvent{SessionId: sessionID, Type: "session.updated", Session: sNow})
	})
	e.publish(evs, nil)
}

// sameConversation says whether a client's message comes from the name
// (conversation) that asked: one client's agents write under several names,
// and another name's message waits for a turn of its own. The owner and Her
// answer whatever asks.
func sameConversation(p *Principal, conv string, sess *sessionv1.Session, run *sessionv1.Run) bool {
	switch p.Actor.GetKind() {
	case sessionv1.ActorKind_ACTOR_KIND_OWNER, sessionv1.ActorKind_ACTOR_KIND_HER:
		return true
	}
	return conv == cmp.Or(run.GetAuthorConversation(), sess.GetCreatedAs())
}

func (e *Engine) canAnswerQuestion(p *Principal, sess *sessionv1.Session, run *sessionv1.Run) bool {
	if p == nil {
		return false
	}
	if p.CanApproveRequest ||
		p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_OWNER ||
		p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_HER {
		return true
	}
	// A collaborator whose messages run at once answers as the owner would;
	// one whose messages wait for the owner does not answer directly.
	if p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_PERSON {
		_, direct := p.collaboratorIn(sess)
		return direct
	}
	id := p.Actor.GetId()
	if id == "" {
		return false
	}
	if sess.GetActor().GetId() == id || sess.GetCreatedBy() == id {
		return true
	}
	if run != nil && run.GetAuthor().GetId() == id {
		return true
	}
	return false
}

func (e *Engine) RespondRuntimeRequest(ctx context.Context, p *Principal, req *sessionv1.RespondRuntimeRequestRequest) (*sessionv1.RespondRuntimeRequestResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	preSess, err := e.st.Session(req.SessionId)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if !p.canViewSession(preSess) || (p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_PERSON && !p.mayWorkIn(preSess)) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	if req.Decline && len(req.Answers) > 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("declining a question takes no answer content"))
	}
	rKey := receiptKey(p, req.CommandId)
	rMethod := receiptMethod("RespondRuntimeRequest", req.SessionId)
	var cached sessionv1.RespondRuntimeRequestResponse
	defer e.lockCommand(rKey)()
	if ok, err := e.st.GetReceipt(rKey, rMethod, &cached); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	} else if ok {
		return &cached, nil
	}

	unlock := e.lockSession(req.SessionId)
	sess, err := e.st.Session(req.SessionId)
	if err != nil {
		unlock()
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if !p.canViewSession(sess) || (p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_PERSON && !p.mayWorkIn(sess)) {
		unlock()
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	if err := e.checkAttachments(ctx, p, req.SessionId, collectAnswerAttachments(req.Answers)); err != nil {
		unlock()
		return nil, err
	}
	reqs, _ := e.st.RuntimeRequests(req.SessionId)
	var target *sessionv1.RuntimeRequest
	for _, r := range reqs {
		if r.RequestId == req.RequestId {
			target = r
			break
		}
	}
	if target == nil && req.RequestId == "" && sess.PendingRequestId != "" {
		for _, r := range reqs {
			if r.RequestId == sess.PendingRequestId {
				target = r
				break
			}
		}
	}
	if target == nil {
		unlock()
		return nil, connect.NewError(connect.CodeNotFound, errors.New("runtime request not found"))
	}
	if target.Status != sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING {
		unlock()
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("runtime request is already resolved"))
	}
	send, err := e.sendingNow(ctx, req.SessionId)
	if err != nil {
		unlock()
		return nil, err
	}
	// The turn this answer resumes is not the proposal's to send again.
	ctx = withSending(ctx, nil)
	if ok, direct := p.collaboratorIn(sess); ok && !direct {
		return e.proposeAnswer(ctx, p, sess, target, req, unlock)
	}

	// Enforce cryptographic security boundary: external Grants CANNOT approve
	// tool executions, plan mode exits, or supply secrets! Only Owner can.
	if target.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_TOOL_APPROVAL ||
		target.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_PLAN_REVIEW ||
		target.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_SECRET_INPUT {
		// A collaborator whose messages run at once may approve a plan, which
		// only lets the agent go on in the session's permission mode
		// (docs/collaboration-collaborator.md D8, D11).
		_, direct := p.collaboratorIn(sess)
		if !p.CanApproveRequest && !(direct && target.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_PLAN_REVIEW) {
			unlock()
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only a trusted owner device may approve permissions, plans, or secrets"))
		}
	} else if target.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT {
		targetRun, _ := e.st.Run(target.RunId)
		if !e.canAnswerQuestion(p, sess, targetRun) {
			unlock()
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("caller is not authorized to answer this question"))
		}
		if req.Decline && len(req.Answers) > 0 {
			unlock()
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("cannot decline and provide answers simultaneously"))
		}
	}

	e.mu.Lock()
	waitCh := e.waiters[target.RequestId]
	deliver := e.deliverers[target.RequestId]
	e.mu.Unlock()

	var gateRes runtime.ToolGateResult
	var resumePrompt string

	switch target.Kind {
	case sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_TOOL_APPROVAL:
		dec := req.Decision
		if dec == sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_FOR_SESSION &&
			target.GetApproval().GetToolCategory() == runtime.QwenPawApprovalCategory {
			unlock()
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("QwenPaw approvals only support allowing the current request"))
		}
		if dec == sessionv1.ApprovalDecision_APPROVAL_DECISION_UNSPECIFIED {
			dec = sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_ONCE
		}
		target.ResolvedDecision = dec
		target.ResolvedFeedback = req.Feedback
		switch dec {
		case sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_ONCE,
			sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_FOR_SESSION:
			gateRes = runtime.ToolGateResult{Allowed: true}
		case sessionv1.ApprovalDecision_APPROVAL_DECISION_DECLINE:
			gateRes = runtime.ToolGateResult{Allowed: false, Feedback: req.Feedback}
		case sessionv1.ApprovalDecision_APPROVAL_DECISION_CANCEL_TURN:
			gateRes = runtime.ToolGateResult{Allowed: false, CancelTurn: true}
		}

	case sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT:
		if req.Decline {
			target.QuestionResolution = sessionv1.QuestionResolution_QUESTION_RESOLUTION_DECLINED
			gateRes = runtime.ToolGateResult{Allowed: false, Feedback: declinedQuestionMessage}
			resumePrompt = declinedQuestionMessage
		} else {
			target.QuestionResolution = sessionv1.QuestionResolution_QUESTION_RESOLUTION_ANSWERED
			target.ResolvedAnswers = req.Answers
			gateRes = runtime.ToolGateResult{Allowed: true, Answers: req.Answers}
			var parts []string
			for qid, a := range req.Answers {
				vals := append([]string{}, a.SelectedOptions...)
				if a.CustomText != "" {
					vals = append(vals, a.CustomText)
				}
				parts = append(parts, qid+": "+strings.Join(vals, ", "))
			}
			resumePrompt = answersMessagePrefix + strings.Join(parts, "\n")
		}

	case sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_PLAN_REVIEW:
		target.ResolvedFeedback = req.Feedback
		if req.ApprovePlan {
			target.ResolvedDecision = sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_ONCE
			gateRes = runtime.ToolGateResult{Allowed: true, PlanApproved: true}
			if sess.InteractionMode == sessionv1.InteractionMode_INTERACTION_MODE_PLAN {
				resumePrompt = "Plan approved. Proceed with implementation in Code mode."
			} else {
				resumePrompt = "Approved. Proceed."
			}
		} else if req.Decision == sessionv1.ApprovalDecision_APPROVAL_DECISION_CANCEL_TURN {
			target.ResolvedDecision = sessionv1.ApprovalDecision_APPROVAL_DECISION_CANCEL_TURN
			gateRes = runtime.ToolGateResult{Allowed: false, PlanApproved: false, CancelTurn: true}
		} else {
			target.ResolvedDecision = sessionv1.ApprovalDecision_APPROVAL_DECISION_DECLINE
			gateRes = runtime.ToolGateResult{Allowed: false, PlanApproved: false, Feedback: req.Feedback}
			if fb := strings.TrimSpace(req.Feedback); fb != "" {
				resumePrompt = "Please revise the plan: " + fb
			} else {
				resumePrompt = "Please revise the plan."
			}
		}

	case sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_SECRET_INPUT:
		// NEVER persist req.SecretValue onto target!
		target.ResolvedDecision = sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_ONCE
		gateRes = runtime.ToolGateResult{Allowed: true, SecretValue: req.SecretValue}
	}

	if deliver != nil {
		dctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		dErr := deliver(dctx, gateRes)
		cancel()
		if dErr != nil {
			unlock()
			return nil, fmt.Errorf("could not answer the agent's question: %w", dErr)
		}
	}

	target.Status = sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_RESOLVED
	target.ResolvedBy = proto.Clone(p.Actor).(*sessionv1.Actor)
	target.ResolvedAt = timestamppb.Now()

	var res *sessionv1.RespondRuntimeRequestResponse
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(req.SessionId)
		if err != nil {
			return err
		}
		if sNow.Progress == nil {
			sNow.Progress = &sessionv1.SessionProgress{}
		}
		if target.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_TOOL_APPROVAL &&
			req.Decision == sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_FOR_SESSION &&
			target.Approval != nil && target.Approval.RuleKey != "" {
			if err := tx.AddAllowRule(req.SessionId, target.Approval.RuleKey); err != nil {
				return err
			}
		}
		if target.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_PLAN_REVIEW && req.ApprovePlan {
			sNow.InteractionMode = sessionv1.InteractionMode_INTERACTION_MODE_CODE
			if rNow, rErr := tx.GetRun(target.RunId); rErr == nil {
				rNow.InteractionMode = sessionv1.InteractionMode_INTERACTION_MODE_CODE
				if err := tx.PutRun(rNow); err != nil {
					return err
				}
			}
			if lease := e.sup.Get(sNow.ActiveProviderSessionId); lease != nil {
				_ = lease.Session.SetModes(ctx, sNow.EffectiveRuntimeMode, sessionv1.InteractionMode_INTERACTION_MODE_CODE)
				lease.InteractionMode = sessionv1.InteractionMode_INTERACTION_MODE_CODE
			}
		}
		if err := markSentTx(tx, send, target.RunId, ""); err != nil {
			return err
		}
		if err := tx.PutRuntimeRequest(target); err != nil {
			return err
		}
		reqItem := &sessionv1.TurnItem{
			ItemId:    "reqitm_" + target.RequestId,
			SessionId: req.SessionId,
			RunId:     target.RunId,
			Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_RUNTIME_REQUEST,
			Status:    "completed",
			RequestId: target.RequestId,
		}
		_ = tx.PutTurnItem(reqItem)
		if waitCh != nil {
			if target.RunId != "" {
				if rNow, rErr := tx.GetRun(target.RunId); rErr == nil {
					rNow.Status = sessionv1.RunStatus_RUN_STATUS_RUNNING
					_ = tx.PutRun(rNow)
				}
			}
			if sNow.ActiveRunId != "" {
				sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_RUNNING
			} else {
				sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
			}
			sNow.PendingRequestId = ""
			sNow.Progress.PendingQuestion = nil
		} else {
			sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
			sNow.PendingRequestId = ""
			sNow.Progress.PendingQuestion = nil
		}
		if err := putSessionSynced(tx, sNow); err != nil {
			return err
		}
		if err := tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: req.SessionId,
			Type:      "request.resolved",
			Session:   sNow,
			Item:      reqItem,
			Request:   target,
		}); err != nil {
			return err
		}
		res = &sessionv1.RespondRuntimeRequestResponse{
			Session: proto.Clone(sNow).(*sessionv1.Session),
			Request: proto.Clone(target).(*sessionv1.RuntimeRequest),
		}
		return tx.PutReceipt(rKey, rMethod, res)
	})
	unlock()
	if err != nil {
		return nil, err
	}
	e.publish(events, nil)

	if waitCh != nil {
		waitCh <- gateRes
	} else if resumePrompt != "" {
		if dispRes, dErr := e.DispatchMessage(ctx, p, &sessionv1.DispatchMessageRequest{
			SessionId: req.SessionId,
			Text:      resumePrompt,
			Intent:    sessionv1.DispatchIntent_DISPATCH_INTENT_START,
		}); dErr == nil && dispRes.GetSession() != nil {
			res.Session = dispRes.Session
		}
	}
	return res, nil
}

func dismissPendingRequestTx(tx *store.Tx, sNow *sessionv1.Session, actor *sessionv1.Actor) (*sessionv1.RuntimeRequest, *sessionv1.TurnItem, error) {
	if sNow.PendingRequestId == "" {
		return nil, nil, nil
	}
	var supersededReq *sessionv1.RuntimeRequest
	var supersededItem *sessionv1.TurnItem
	if prevReq, rErr := tx.GetRuntimeRequest(sNow.PendingRequestId); rErr == nil &&
		prevReq.Status == sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING {
		prevReq.Status = sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_DISMISSED
		if prevReq.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT {
			prevReq.QuestionResolution = sessionv1.QuestionResolution_QUESTION_RESOLUTION_CANCELLED
		}
		if actor != nil {
			prevReq.ResolvedBy = proto.Clone(actor).(*sessionv1.Actor)
		}
		prevReq.ResolvedAt = timestamppb.Now()
		if err := tx.PutRuntimeRequest(prevReq); err != nil {
			return nil, nil, err
		}
		supersededItem = &sessionv1.TurnItem{
			ItemId:    "reqitm_" + prevReq.RequestId,
			SessionId: sNow.SessionId,
			RunId:     prevReq.RunId,
			Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_RUNTIME_REQUEST,
			Status:    "dismissed",
			RequestId: prevReq.RequestId,
		}
		_ = tx.PutTurnItem(supersededItem)
		supersededReq = prevReq
	}
	sNow.PendingRequestId = ""
	if sNow.Progress != nil {
		sNow.Progress.PendingQuestion = nil
	}
	return supersededReq, supersededItem, nil
}

// ---------------------------------------------------------------------------
// Interrupt, Queue Management, Session Updates, Checkpoints, Diff & Fork

func (e *Engine) InterruptSession(ctx context.Context, p *Principal, req *sessionv1.InterruptSessionRequest) (*sessionv1.InterruptSessionResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	unlock := e.lockSession(req.SessionId)
	sess, err := e.st.Session(req.SessionId)
	if err != nil {
		unlock()
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if collab, _ := p.collaboratorIn(sess); !p.canStopSession(sess) && !collab {
		unlock()
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}

	if req.RunId != "" && req.RunId != sess.ActiveRunId {
		unlock()
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("run is not this session's active run"))
	}
	activeRunID := sess.ActiveRunId
	psID := sess.ActiveProviderSessionId
	isPerson := p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_PERSON
	holdQueue := req.HoldQueue && !isPerson
	force := req.Force && !isPerson
	var dismissEvents []*sessionv1.SessionEvent

	if req.RunId == "" && activeRunID == "" && sess.PendingRequestId == "" && !holdQueue && (sess.ActiveBackgroundCount > 0 || sess.ActiveDaemonCount > 0) {
		unlock()
		stopRes, err := e.StopBackgroundTask(ctx, p, &sessionv1.StopBackgroundTaskRequest{SessionId: req.SessionId})
		if err != nil {
			return nil, err
		}
		return &sessionv1.InterruptSessionResponse{Session: stopRes.Session}, nil
	}

	if holdQueue || (activeRunID == "" && sess.PendingRequestId != "") {
		dismissEvents, _ = e.st.Mutate(func(tx *store.Tx) error {
			sNow, err := tx.GetSession(req.SessionId)
			if err != nil {
				return err
			}
			if holdQueue {
				sNow.QueueHeld = true
			}
			var supReq *sessionv1.RuntimeRequest
			var supItem *sessionv1.TurnItem
			if activeRunID == "" && sNow.PendingRequestId != "" {
				canDismiss := true
				if !p.CanApproveRequest {
					if pr, pErr := tx.GetRuntimeRequest(sNow.PendingRequestId); pErr == nil &&
						pr.Status == sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING &&
						(pr.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_TOOL_APPROVAL ||
							pr.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_SECRET_INPUT) {
						canDismiss = false
					}
				}
				if canDismiss {
					supReq, supItem, err = dismissPendingRequestTx(tx, sNow, p.Actor)
					if err != nil {
						return err
					}
					queued, _ := tx.QueuedRuns(req.SessionId)
					sNow.QueuedRunCount = uint32(len(queued))
					if len(queued) > 0 {
						sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_QUEUED
					} else {
						sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
					}
				}
			}
			if err := putSessionSynced(tx, sNow); err != nil {
				return err
			}
			if supReq != nil {
				return tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId: req.SessionId,
					Type:      "request.resolved",
					Session:   sNow,
					Item:      supItem,
					Request:   supReq,
				})
			}
			return nil
		})
	}
	unlock()
	if len(dismissEvents) > 0 {
		e.publish(dismissEvents, nil)
	}

	who := "owner"
	if p.Actor != nil && p.Actor.Kind != sessionv1.ActorKind_ACTOR_KIND_OWNER && p.Actor.Id != "" {
		who = p.Actor.Id
	}
	intReason := "interrupted by " + who
	if !isPerson && strings.TrimSpace(req.Reason) != "" {
		intReason = req.Reason
	}
	pendingReqID := sess.PendingRequestId
	if activeRunID != "" {
		e.mu.Lock()
		e.runInterruptedBy[activeRunID] = intReason
		e.runInterrupter[activeRunID] = proto.Clone(p.Actor).(*sessionv1.Actor)
		var waitCh chan runtime.ToolGateResult
		if pendingReqID != "" {
			waitCh = e.waiters[pendingReqID]
		}
		e.mu.Unlock()
		if waitCh != nil {
			select {
			case waitCh <- runtime.ToolGateResult{CancelTurn: true}:
			default:
			}
		}
	}
	lease := e.sup.Get(psID)
	if force || lease == nil {
		if lease != nil {
			e.stopLeasePump(psID, lease)
			e.sup.DetachSession(psID, lease.Session, true)
		}
		e.settleSessionBackgroundTasks(req.SessionId, psID, intReason)
		if activeRunID != "" {
			e.mu.Lock()
			cancel := e.runCancels[activeRunID]
			e.mu.Unlock()
			if cancel != nil {
				cancel()
			}
			if force {
				e.finishRunInterrupted(req.SessionId, activeRunID, intReason, nil, nil)
			}
		}
	} else {
		if activeRunID != "" {
			if pump := e.getLeasePump(psID); pump != nil && pump.isAwaitingWakeup(activeRunID) {
				if bc, ok := lease.Session.(runtime.BackgroundController); ok {
					tasks, _ := e.st.BackgroundTasks(req.SessionId)
					for _, bt := range tasks {
						if bt.Status == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING && bt.Awaited && bt.Kind != sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON {
							_ = bc.StopBackgroundTask(ctx, bt.TaskId)
						}
					}
				}
				e.stopAwaitedBackgroundTasks(req.SessionId, psID, intReason)
				if cur := pump.takeAwaitingIf(activeRunID); cur != nil {
					lease.SetInTurn(false)
					cp, cumStat := e.captureTurnCheckpoint(req.SessionId, activeRunID, cur.ordinal, cur.workdir, cur.prevTreeOID)
					e.finishRunInterrupted(req.SessionId, activeRunID, intReason, cp, cumStat)
					cur.closeDone()
				}
				updated, uErr := e.st.Session(req.SessionId)
				if uErr != nil {
					return nil, uErr
				}
				return &sessionv1.InterruptSessionResponse{Session: updated}, nil
			}
		}
		_ = lease.Session.Interrupt(ctx)
		if activeRunID != "" {
			sid := req.SessionId
			rid := activeRunID
			targetSession := lease.Session
			time.AfterFunc(2*time.Second, func() {
				if e.bgCtx.Err() != nil {
					return
				}
				e.mu.Lock()
				cancel, stillActive := e.runCancels[rid]
				e.mu.Unlock()
				if !stillActive {
					return
				}
				e.stopLeasePump(psID, lease)
				e.sup.DetachSession(psID, targetSession, true)
				e.settleSessionBackgroundTasks(sid, psID, "session force-stopped")
				if cancel != nil {
					cancel()
				}
			})
		}
	}

	updated, err := e.st.Session(req.SessionId)
	if err != nil {
		return nil, err
	}
	return &sessionv1.InterruptSessionResponse{Session: updated}, nil
}

func (e *Engine) StopBackgroundTask(ctx context.Context, p *Principal, req *sessionv1.StopBackgroundTaskRequest) (*sessionv1.StopBackgroundTaskResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	preSess, err := e.st.Session(req.SessionId)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if !p.canViewSession(preSess) || !p.mayWorkIn(preSess) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	rKey := receiptKey(p, req.CommandId)
	rMethod := receiptMethod("StopBackgroundTask", req.SessionId)
	var cached sessionv1.StopBackgroundTaskResponse
	defer e.lockCommand(rKey)()
	if ok, err := e.st.GetReceipt(rKey, rMethod, &cached); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	} else if ok {
		return &cached, nil
	}

	unlock := e.lockSession(req.SessionId)
	sess, err := e.st.Session(req.SessionId)
	if err != nil {
		unlock()
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if !p.canViewSession(sess) || !p.mayWorkIn(sess) {
		unlock()
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}

	existingTasks, _ := e.st.BackgroundTasks(req.SessionId)
	effectiveTaskID := strings.TrimSpace(req.TaskId)
	if effectiveTaskID != "" {
		for _, bt := range existingTasks {
			if bt.TaskId == effectiveTaskID && bt.StopScope == sessionv1.BackgroundTaskStopScope_BACKGROUND_TASK_STOP_SCOPE_SESSION {
				// Session-scoped background tasks share session/cancel, stopping all session tasks.
				effectiveTaskID = ""
				break
			}
		}
	}
	var targetTaskIDs []string
	for _, bt := range existingTasks {
		if bt.Status == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING &&
			(effectiveTaskID == "" || bt.TaskId == effectiveTaskID) {
			targetTaskIDs = append(targetTaskIDs, bt.TaskId)
		}
	}
	psID := sess.ActiveProviderSessionId
	unlock()

	if lease := e.sup.Get(psID); lease != nil {
		if bc, ok := lease.Session.(runtime.BackgroundController); ok {
			_ = bc.StopBackgroundTask(ctx, effectiveTaskID)
		} else {
			_ = lease.Session.Interrupt(ctx)
		}
	}

	unlock = e.lockSession(req.SessionId)
	var res *sessionv1.StopBackgroundTaskResponse
	var awaitedCnt, daemonCnt uint32
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(req.SessionId)
		if err != nil {
			return err
		}
		stopped, items, err := tx.StopRunningBackgroundTasksClamped(req.SessionId, effectiveTaskID, "stopped by user", sNow.ActiveRunId == "", false)
		if err != nil {
			return err
		}
		resStopped := stopped
		if len(resStopped) < len(targetTaskIDs) {
			seen := make(map[string]bool, len(resStopped))
			for _, bt := range resStopped {
				seen[bt.TaskId] = true
			}
			for _, tid := range targetTaskIDs {
				if seen[tid] {
					continue
				}
				if bt, gErr := tx.GetBackgroundTask(req.SessionId, tid); gErr == nil &&
					bt.Status != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING {
					resStopped = append(resStopped, bt)
				}
			}
		}
		awaitedCnt, daemonCnt, _ = tx.RefreshSessionBackgroundCounts(sNow)
		if err := putSessionSynced(tx, sNow); err != nil {
			return err
		}
		for _, it := range items {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: req.SessionId,
				Type:      "item.updated",
				Session:   sNow,
				Item:      it,
			}); err != nil {
				return err
			}
		}
		for _, bt := range stopped {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId:      req.SessionId,
				Type:           "background_task.updated",
				Session:        sNow,
				BackgroundTask: bt,
			}); err != nil {
				return err
			}
		}
		res = &sessionv1.StopBackgroundTaskResponse{
			Session:      proto.Clone(sNow).(*sessionv1.Session),
			StoppedTasks: resStopped,
		}
		return tx.PutReceipt(rKey, rMethod, res)
	})
	unlock()
	if err != nil {
		return nil, err
	}
	if lease := e.sup.Get(psID); lease != nil {
		lease.SetBackgroundCounts(int(awaitedCnt), int(daemonCnt))
	}
	e.publish(events, nil)
	if awaitedCnt == 0 {
		if pump := e.getLeasePump(psID); pump != nil {
			if cur := pump.getActive(); cur != nil && pump.isAwaitingWakeup(cur.runID) {
				e.scheduleWakeupHandoffCheck(pump, cur.runID, 50*time.Millisecond)
			}
		}
	}
	return res, nil
}

func (e *Engine) ManageQueue(ctx context.Context, p *Principal, req *sessionv1.ManageQueueRequest) (*sessionv1.ManageQueueResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	preSess, err := e.st.Session(req.SessionId)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if !p.canViewSession(preSess) || (p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_PERSON && !p.mayWorkIn(preSess)) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	rKey := receiptKey(p, req.CommandId)
	rMethod := receiptMethod("ManageQueue", req.SessionId)
	var cached sessionv1.ManageQueueResponse
	defer e.lockCommand(rKey)()
	if ok, err := e.st.GetReceipt(rKey, rMethod, &cached); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	} else if ok {
		return &cached, nil
	}

	unlock := e.lockSession(req.SessionId)
	sess, err := e.st.Session(req.SessionId)
	if err != nil {
		unlock()
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if !p.canViewSession(sess) {
		unlock()
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	if err := e.collaboratorMayManageQueue(p, sess, req); err != nil {
		unlock()
		return nil, err
	}
	if req.Operation == sessionv1.QueueOperation_QUEUE_OPERATION_EDIT {
		if err := e.checkAttachments(ctx, p, req.SessionId, req.Attachments); err != nil {
			unlock()
			return nil, err
		}
	}
	if err := e.migrationFrozen(sess.SessionId); err != nil {
		unlock()
		return nil, err
	}

	// Promote-to-steer while an active run is running:
	liveSteerAttempted := false
	if req.Operation == sessionv1.QueueOperation_QUEUE_OPERATION_PROMOTE_TO_STEER && sess.ActiveRunId != "" {
		if sess.ActiveRunId == req.RunId {
			var res *sessionv1.ManageQueueResponse
			_, _ = e.st.Mutate(func(tx *store.Tx) error {
				rem, _ := tx.QueuedRuns(req.SessionId)
				res = &sessionv1.ManageQueueResponse{Session: proto.Clone(sess).(*sessionv1.Session), QueuedRuns: rem}
				return tx.PutReceipt(rKey, rMethod, res)
			})
			unlock()
			return res, nil
		}
		runs, _ := e.st.Runs(req.SessionId)
		var qRun *sessionv1.Run
		for _, r := range runs {
			if r.RunId == req.RunId && r.Status == sessionv1.RunStatus_RUN_STATUS_QUEUED {
				qRun = r
				break
			}
		}
		if qRun == nil {
			unlock()
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("run is no longer queued"))
		}
		_, isShellShortcut := shellShortcut(sess, qRun.GetAuthor(), qRun.Prompt)
		lease := e.sup.Get(sess.ActiveProviderSessionId)
		canLiveSteer := !isShellShortcut &&
			qRun.Intent != sessionv1.DispatchIntent_DISPATCH_INTENT_FRESH_CONTEXT &&
			sess.Status == sessionv1.SessionStatus_SESSION_STATUS_RUNNING &&
			sess.PendingRequestId == "" &&
			lease != nil &&
			(qRun.ModelSelection == nil || SelectionsEqual(lease.Selection, qRun.ModelSelection))
		if canLiveSteer {
			liveSteerAttempted = true
			if err := lease.Session.Steer(ctx, agentPrompt(qRun.Prompt, qRun.Quotes), e.loadTurnAttachments(req.SessionId, qRun.Attachments)); err == nil {
				var res *sessionv1.ManageQueueResponse
				events, mErr := e.st.Mutate(func(tx *store.Tx) error {
					sNow, _ := tx.GetSession(req.SessionId)
					sNow.QueueHeld = false
					qRun.Status = sessionv1.RunStatus_RUN_STATUS_CANCELLED
					qRun.CompletedAt = timestamppb.Now()
					_ = tx.PutRun(qRun)
					item := promoteQueuedRunItemTx(tx, req.SessionId, sNow.ActiveRunId, qRun)
					rem, _ := tx.QueuedRuns(req.SessionId)
					sNow.QueuedRunCount = uint32(len(rem))
					_ = putSessionSynced(tx, sNow)
					_ = tx.AppendEvent(&sessionv1.SessionEvent{
						SessionId: req.SessionId,
						Type:      "queue.promoted",
						Session:   sNow,
						Run:       qRun,
						Item:      item,
					})
					res = &sessionv1.ManageQueueResponse{Session: proto.Clone(sNow).(*sessionv1.Session), QueuedRuns: rem}
					return tx.PutReceipt(rKey, rMethod, res)
				})
				unlock()
				if mErr != nil {
					return nil, mErr
				}
				e.publish(events, nil)
				return res, nil
			}
		}
	}

	var startNow *sessionv1.Run
	var interruptRunID, interruptPSID, interruptPendingReqID string
	var res *sessionv1.ManageQueueResponse
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(req.SessionId)
		if err != nil {
			return err
		}
		if sNow.Progress == nil {
			sNow.Progress = &sessionv1.SessionProgress{}
		}
		queued, err := tx.QueuedRuns(req.SessionId)
		if err != nil {
			return err
		}

		var updatedRuns []*sessionv1.Run
		var startedItem *sessionv1.TurnItem

		switch req.Operation {
		case sessionv1.QueueOperation_QUEUE_OPERATION_EDIT:
			var target *sessionv1.Run
			for _, r := range queued {
				if r.RunId == req.RunId {
					target = r
					break
				}
			}
			if target == nil {
				return connect.NewError(connect.CodeFailedPrecondition, errors.New("run is no longer queued"))
			}
			if strings.TrimSpace(req.Text) == "" && len(req.Attachments) == 0 {
				return connect.NewError(connect.CodeInvalidArgument, errors.New("edited message cannot be empty"))
			}
			var editedMail *sessionv1.TurnItem
			if items, iErr := tx.RunTurnItems(req.SessionId, target.RunId); iErr == nil {
				for _, existing := range items {
					if existing.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_MESSAGE_RECEIVED {
						oldRaw := existing.Text
						existing.Text = req.Text
						if req.Attachments != nil {
							existing.Attachments = req.Attachments
						}
						_ = tx.PutTurnItem(existing)
						editedMail = existing
						if oldRaw != "" && strings.HasSuffix(target.Prompt, "\n\n"+oldRaw) {
							target.Prompt = strings.TrimSuffix(target.Prompt, "\n\n"+oldRaw) + "\n\n" + req.Text
						} else {
							target.Prompt = req.Text
						}
						break
					}
				}
			}
			if editedMail == nil {
				target.Prompt = req.Text
			}
			if req.Attachments != nil {
				target.Attachments = req.Attachments
			}
			if err := tx.PutRun(target); err != nil {
				return err
			}
			startedItem = editedMail
			updatedRuns = []*sessionv1.Run{target}

		case sessionv1.QueueOperation_QUEUE_OPERATION_CANCEL:
			var target *sessionv1.Run
			for _, r := range queued {
				if r.RunId == req.RunId {
					target = r
					break
				}
			}
			if target == nil {
				return connect.NewError(connect.CodeFailedPrecondition, errors.New("run is no longer queued"))
			}
			target.Status = sessionv1.RunStatus_RUN_STATUS_CANCELLED
			target.CompletedAt = timestamppb.Now()
			if err := tx.PutRun(target); err != nil {
				return err
			}
			_ = tx.DeleteTurnItemsAfterRunIds(req.SessionId, map[string]bool{target.RunId: true})
			updatedRuns = []*sessionv1.Run{target}

		case sessionv1.QueueOperation_QUEUE_OPERATION_REORDER:
			idx := slices.IndexFunc(queued, func(r *sessionv1.Run) bool { return r.RunId == req.RunId })
			if idx < 0 {
				return connect.NewError(connect.CodeFailedPrecondition, errors.New("run is no longer queued"))
			}
			moving := queued[idx]
			rest := slices.Delete(slices.Clone(queued), idx, idx+1)
			insertAt := len(rest)
			if req.BeforeRunId != "" {
				if bIdx := slices.IndexFunc(rest, func(r *sessionv1.Run) bool { return r.RunId == req.BeforeRunId }); bIdx >= 0 {
					insertAt = bIdx
				}
			}
			reordered := slices.Insert(rest, insertAt, moving)
			for i, r := range reordered {
				r.QueueOrder = float64((i + 1) * 1000)
				if err := tx.PutRun(r); err != nil {
					return err
				}
			}
			updatedRuns = reordered

		case sessionv1.QueueOperation_QUEUE_OPERATION_PROMOTE_TO_STEER:
			sNow.QueueHeld = false
			if sNow.ActiveRunId != "" {
				if sNow.ActiveRunId != req.RunId {
					idx := slices.IndexFunc(queued, func(r *sessionv1.Run) bool { return r.RunId == req.RunId })
					if idx < 0 {
						return connect.NewError(connect.CodeFailedPrecondition, errors.New("run is no longer queued"))
					}
					moving := queued[idx]
					_, isShell := shellShortcut(sNow, moving.GetAuthor(), moving.Prompt)
					sameSel := moving.ModelSelection == nil || SelectionsEqual(sNow.ModelSelection, moving.ModelSelection)
					targetID := cmp.Or(moving.GetModelSelection().GetInstanceId(), sNow.GetModelSelection().GetInstanceId())
					instCfg, drv, _ := e.resolveInstanceConfig(nil, sNow.ProjectId, targetID)
					var caps *sessionv1.ProviderCapabilities
					if drv != nil {
						caps = drv.Capabilities(instCfg.GetAcpFlavor())
					}
					deferToLiveSteer := !liveSteerAttempted &&
						caps.GetMidTurnSteer() && sameSel && !isShell &&
						moving.Intent != sessionv1.DispatchIntent_DISPATCH_INTENT_FRESH_CONTEXT &&
						sNow.PendingRequestId == "" &&
						(e.sup.Get(sNow.ActiveProviderSessionId) == nil || sNow.Status == sessionv1.SessionStatus_SESSION_STATUS_PREPARING)
					if deferToLiveSteer {
						moving.Intent = sessionv1.DispatchIntent_DISPATCH_INTENT_STEER
					}
					if idx > 0 {
						rest := slices.Delete(slices.Clone(queued), idx, idx+1)
						reordered := slices.Insert(rest, 0, moving)
						for i, r := range reordered {
							r.QueueOrder = float64((i + 1) * 1000)
							if err := tx.PutRun(r); err != nil {
								return err
							}
						}
						updatedRuns = reordered
					} else {
						if deferToLiveSteer {
							if err := tx.PutRun(moving); err != nil {
								return err
							}
						}
						updatedRuns = []*sessionv1.Run{moving}
					}
					if !deferToLiveSteer {
						interruptRunID = sNow.ActiveRunId
						interruptPSID = sNow.ActiveProviderSessionId
						interruptPendingReqID = sNow.PendingRequestId
					}
				}
				break
			}
			if len(queued) == 0 {
				return connect.NewError(connect.CodeFailedPrecondition, errors.New("run is no longer queued"))
			}
			if req.RunId != "" && !slices.ContainsFunc(queued, func(r *sessionv1.Run) bool { return r.RunId == req.RunId }) {
				return connect.NewError(connect.CodeFailedPrecondition, errors.New("run is no longer queued"))
			}
			fallthrough

		case sessionv1.QueueOperation_QUEUE_OPERATION_RESUME_QUEUE:
			sNow.QueueHeld = false
			if sNow.ActiveRunId == "" && len(queued) > 0 {
				supReq, supItem, dErr := dismissPendingRequestTx(tx, sNow, p.Actor)
				if dErr != nil {
					return dErr
				}
				pickIdx := 0
				if req.RunId != "" {
					if idx := slices.IndexFunc(queued, func(r *sessionv1.Run) bool { return r.RunId == req.RunId }); idx >= 0 {
						pickIdx = idx
					}
				}
				now := timestamppb.Now()
				startNow = queued[pickIdx]
				sNow.Error = ""
				sNow.Progress.LastFailure = nil
				sNow.Progress.TurnCount++
				sNow.Progress.LastMessageExcerpt = "" // what the agent says in this turn
				sNow.Progress.TurnStartedAt = now
				startNow.Ordinal = sNow.Progress.TurnCount
				startNow.Status = sessionv1.RunStatus_RUN_STATUS_RUNNING
				startNow.StartedAt = now
				if err := tx.PutRun(startNow); err != nil {
					return err
				}
				startedItem = activateQueuedRunItemTx(tx, req.SessionId, startNow, now)
				sNow.ActiveRunId = startNow.RunId
				if sNow.ActiveRunId != "" {
					sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_RUNNING
				} else {
					sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
				}
				sNow.ModelSelection = startNow.ModelSelection
				sNow.EffectiveRuntimeMode = startNow.RuntimeMode
				sNow.InteractionMode = startNow.InteractionMode
				updatedRuns = []*sessionv1.Run{startNow}
				if supReq != nil {
					_ = tx.AppendEvent(&sessionv1.SessionEvent{
						SessionId: req.SessionId,
						Type:      "request.resolved",
						Session:   sNow,
						Item:      supItem,
						Request:   supReq,
					})
				}
			}

		default:
			return connect.NewError(connect.CodeInvalidArgument, errors.New("unsupported queue operation"))
		}

		rem, err := tx.QueuedRuns(req.SessionId)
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
		if len(updatedRuns) == 0 {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: req.SessionId,
				Type:      "queue.updated",
				Session:   sNow,
			}); err != nil {
				return err
			}
		} else {
			for i, ur := range updatedRuns {
				var it *sessionv1.TurnItem
				if i == 0 {
					it = startedItem
					if startedItem != nil && ur != nil {
						if swItem, sErr := tx.GetTurnItem(req.SessionId, "sw_"+ur.RunId); sErr == nil && swItem != nil {
							_ = tx.AppendEvent(&sessionv1.SessionEvent{
								SessionId: req.SessionId,
								Type:      "item.updated",
								Session:   sNow,
								Run:       ur,
								Item:      swItem,
							})
						}
					}
				}
				if err := tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId: req.SessionId,
					Type:      "queue.updated",
					Session:   sNow,
					Run:       ur,
					Item:      it,
				}); err != nil {
					return err
				}
			}
		}
		res = &sessionv1.ManageQueueResponse{
			Session:    proto.Clone(sNow).(*sessionv1.Session),
			QueuedRuns: rem,
		}
		return tx.PutReceipt(rKey, rMethod, res)
	})
	unlock()
	if err != nil {
		return nil, err
	}
	e.publish(events, nil)
	if interruptRunID != "" {
		who := "owner"
		if p.Actor != nil && p.Actor.Kind != sessionv1.ActorKind_ACTOR_KIND_OWNER && p.Actor.Id != "" {
			who = p.Actor.Id
		}
		e.interruptActiveRunForSteer(ctx, req.SessionId, interruptRunID, interruptPSID, interruptPendingReqID, "steered by "+who)
	}
	if startNow != nil {
		e.spawnRun(req.SessionId, startNow.RunId, startNow.Intent == sessionv1.DispatchIntent_DISPATCH_INTENT_FRESH_CONTEXT)
	}
	return res, nil
}

func (e *Engine) interruptActiveRunForSteer(ctx context.Context, sessionID, activeRunID, psID, pendingReqID, reason string) {
	if cur, err := e.st.Session(sessionID); err != nil || cur.ActiveRunId != activeRunID {
		return
	}
	e.mu.Lock()
	cancel, stillActive := e.runCancels[activeRunID]
	if !stillActive {
		e.mu.Unlock()
		return
	}
	e.runInterruptedBy[activeRunID] = reason
	var waitCh chan runtime.ToolGateResult
	if pendingReqID != "" {
		waitCh = e.waiters[pendingReqID]
	}
	e.mu.Unlock()

	if waitCh != nil {
		select {
		case waitCh <- runtime.ToolGateResult{CancelTurn: true}:
		default:
		}
	}
	lease := e.sup.Get(psID)
	if lease == nil {
		if cancel != nil {
			cancel()
		}
		return
	}
	_ = lease.Session.Interrupt(ctx)
	targetSession := lease.Session
	time.AfterFunc(2*time.Second, func() {
		if e.bgCtx.Err() != nil {
			return
		}
		e.mu.Lock()
		cancelNow, activeNow := e.runCancels[activeRunID]
		e.mu.Unlock()
		if !activeNow {
			return
		}
		e.stopLeasePump(psID, lease)
		e.sup.DetachSession(psID, targetSession, true)
		if cancelNow != nil {
			cancelNow()
		}
	})
}

func (e *Engine) UpdateSession(ctx context.Context, p *Principal, req *sessionv1.UpdateSessionRequest) (*sessionv1.UpdateSessionResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if err := denyPersonPrincipal(p); err != nil {
		return nil, err
	}
	preSess, err := e.st.Session(req.SessionId)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if !p.canViewSession(preSess) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	rKey := receiptKey(p, req.CommandId)
	rMethod := receiptMethod("UpdateSession", req.SessionId)
	var cached sessionv1.UpdateSessionResponse
	defer e.lockCommand(rKey)()
	if ok, err := e.st.GetReceipt(rKey, rMethod, &cached); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	} else if ok {
		return &cached, nil
	}

	unlock := e.lockSession(req.SessionId)
	defer unlock()

	sess, err := e.st.Session(req.SessionId)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if !p.canViewSession(sess) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	if err := e.migrationFrozen(sess.SessionId); err != nil {
		return nil, err
	}
	if len(req.AddMemberProjectIds) > 0 {
		if err := e.addGroupMembers(ctx, sess, req.AddMemberProjectIds); err != nil {
			return nil, err
		}
		if sess, err = e.st.Session(req.SessionId); err != nil {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
		}
	}

	nextSel := proto.Clone(sess.ModelSelection).(*sessionv1.ModelSelection)
	if req.ModelSelection != nil && req.ModelSelection.InstanceId != "" {
		instCfg, _, err := e.resolveInstanceConfig(p, sess.ProjectId, req.ModelSelection.InstanceId)
		if err != nil {
			return nil, err
		}
		if !p.allowsAgent(instCfg.InstanceId, instCfg.Driver, instCfg.AcpFlavor) {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("grant does not permit target provider"))
		}
		if err := e.projectAllowsInstance(sess.ProjectId, instCfg.InstanceId); err != nil {
			return nil, err
		}
		nextSel = proto.Clone(req.ModelSelection).(*sessionv1.ModelSelection)
	} else if req.ModelSelection != nil && (req.ModelSelection.Model != "" || len(req.ModelSelection.Options) > 0) {
		if nextSel == nil {
			nextSel = &sessionv1.ModelSelection{}
		}
		if req.ModelSelection.Model != "" {
			nextSel.Model = req.ModelSelection.Model
		}
		if len(req.ModelSelection.Options) > 0 {
			nextSel.Options = proto.Clone(req.ModelSelection).(*sessionv1.ModelSelection).Options
		}
	}

	// Pinning, renaming or archiving must not recompute the ceiling with the caller's grant.
	nextReqMode, nextEffMode, nextMaxMode := sess.RuntimeMode, sess.EffectiveRuntimeMode, sess.MaxRuntimeMode
	if req.RuntimeMode != identityv1.RuntimeMode_RUNTIME_MODE_UNSPECIFIED {
		nextReqMode = req.RuntimeMode
		nextEffMode = policy.EffectiveMode(e.machineMax(), p.GrantCeiling, nextReqMode)
		nextMaxMode = policy.EffectiveCeiling(e.machineMax(), p.GrantCeiling)
	}

	nextIMode := sess.InteractionMode
	if req.InteractionMode != sessionv1.InteractionMode_INTERACTION_MODE_UNSPECIFIED {
		nextIMode = req.InteractionMode
	}

	instCfg, drv, _ := e.resolveInstanceConfig(p, sess.ProjectId, nextSel.GetInstanceId())
	if err := checkProviderInteractionMode(instCfg, nextIMode); err != nil {
		return nil, err
	}
	var caps *sessionv1.ProviderCapabilities
	if drv != nil && instCfg != nil {
		caps = drv.Capabilities(instCfg.AcpFlavor)
	}
	var currentPS *sessionv1.ProviderSession
	if sess.ActiveProviderSessionId != "" {
		pss, _ := e.st.ProviderSessions(req.SessionId)
		for _, ps := range pss {
			if ps.ProviderSessionId == sess.ActiveProviderSessionId {
				currentPS = ps
				break
			}
		}
	}
	lease := e.sup.Get(sess.ActiveProviderSessionId)
	plan := DecideTransition(TransitionInput{
		CurrentBinding:      currentPS,
		LiveLease:           lease,
		NextSelection:       nextSel,
		NextEffectiveMode:   nextEffMode,
		NextInteractionMode: nextIMode,
		Capabilities:        caps,
	})

	if sess.ActiveRunId == "" && plan.Action == TransitionSwitchInSession && lease != nil {
		if plan.ModelChanged || plan.OptionsChanged {
			if err := lease.Session.SetSelection(ctx, nextSel); err == nil {
				lease.Selection = proto.Clone(nextSel).(*sessionv1.ModelSelection)
			}
		}
		if plan.ModeChanged {
			if err := lease.Session.SetModes(ctx, nextEffMode, nextIMode); err == nil {
				lease.RuntimeMode = nextEffMode
				lease.InteractionMode = nextIMode
			}
		}
	} else if sess.ActiveRunId != "" && req.RuntimeMode != identityv1.RuntimeMode_RUNTIME_MODE_UNSPECIFIED && lease != nil && lease.RuntimeMode != nextEffMode {
		switch instCfg.GetDriver() {
		case "her", "codex":
			if err := lease.Session.SetModes(ctx, nextEffMode, nextIMode); err == nil {
				lease.RuntimeMode = nextEffMode
			}
		}
	}

	var autoApproveReq *sessionv1.RuntimeRequest
	var autoApproveWaitCh chan runtime.ToolGateResult
	if p.CanApproveRequest && req.RuntimeMode != identityv1.RuntimeMode_RUNTIME_MODE_UNSPECIFIED && sess.PendingRequestId != "" {
		reqs, _ := e.st.RuntimeRequests(req.SessionId)
		var pending *sessionv1.RuntimeRequest
		for _, r := range reqs {
			if r.RequestId == sess.PendingRequestId {
				pending = r
				break
			}
		}
		if pending != nil &&
			pending.Status == sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING &&
			pending.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_TOOL_APPROVAL &&
			pending.Approval != nil &&
			pending.Approval.ToolCategory != runtime.QwenPawApprovalCategory &&
			pending.Approval.ToolCategory != "her" {
			evalMode := nextEffMode
			if pending.RunId != "" {
				evalMode = policy.EffectiveMode(e.machineMax(), e.st.RunGrantCeiling(pending.RunId), nextEffMode)
			}
			workdir, _ := e.resolveWorkdirCtx(ctx, sess)
			rules, _ := e.st.AllowRules(req.SessionId)
			var extraRoots []string
			if e.cfg.ReadDirs != nil {
				extraRoots = e.cfg.ReadDirs(sess.ProjectId)
			}
			dec := policy.EvaluateTool(policy.ToolEvalInput{
				Category:        pending.Approval.ToolCategory,
				ToolName:        pending.Approval.ToolName,
				Command:         pending.Approval.Command,
				TargetPath:      pending.Approval.TargetPath,
				EffectiveMode:   evalMode,
				GrantCeiling:    e.st.RunGrantCeiling(pending.RunId),
				InteractionMode: nextIMode,
				Sandbox:         policy.SandboxScope{WorkspaceRoot: workdir, ExtraRoots: extraRoots},
				AllowedRuleKeys: rules,
			})
			if dec.Allow {
				e.mu.Lock()
				waitCh := e.waiters[pending.RequestId]
				deliver := e.deliverers[pending.RequestId]
				e.mu.Unlock()
				deliveredOK := true
				if deliver != nil {
					dctx, cancel := context.WithTimeout(ctx, 30*time.Second)
					if err := deliver(dctx, runtime.ToolGateResult{Allowed: true}); err != nil {
						deliveredOK = false
					}
					cancel()
				}
				if deliveredOK {
					autoApproveReq = pending
					autoApproveWaitCh = waitCh
				}
			}
		}
	}

	cleanTitle := runtime.CleanTitle(req.Title)
	if cleanTitle != "" || req.RegenerateTitle {
		e.cancelTitleGen(req.SessionId)
	}
	if cleanTitle != "" && lease != nil {
		if titler, ok := lease.Session.(runtime.Titler); ok {
			_ = titler.SetTitle(ctx, cleanTitle)
		}
	}

	if req.HasArchived && !p.canStopSession(sess) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only the client that started the session may archive it"))
	}
	workspaceBranch := strings.TrimSpace(req.WorkspaceBranch)
	if workspaceBranch != "" && sess.GetWorkspaceStrategy().GetMode() != identityv1.Workspace_WORKSPACE_IN_PLACE {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("workspace_branch can only be updated for in_place sessions"))
	}
	archivingNow := req.HasArchived && req.Archived && sess.Status != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED
	unarchivingNow := req.HasArchived && !req.Archived && sess.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED
	if archivingNow && (sess.ActiveRunId != "" || sess.PendingRequestId != "" || sess.ActiveBackgroundCount > 0 ||
		sess.Status == sessionv1.SessionStatus_SESSION_STATUS_QUEUED ||
		sess.Status == sessionv1.SessionStatus_SESSION_STATUS_PREPARING ||
		sess.Status == sessionv1.SessionStatus_SESSION_STATUS_RUNNING ||
		sess.Status == sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("cannot archive a session while a run is active; interrupt it first"))
	}
	grace := min(time.Duration(req.ArchiveGraceSeconds)*time.Second, MaxArchiveGrace)
	wasCleanupPending := sess.GetWorkspaceStrategy().GetArchiveCleanupPending()
	deferCleanup := archivingNow && grace > 0
	immediateCleanup := (archivingNow && grace == 0) ||
		(req.HasArchived && req.Archived && sess.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED && grace == 0 && wasCleanupPending)
	if immediateCleanup || unarchivingNow {
		e.cancelArchiveCleanup(req.SessionId)
	}
	if archivingNow {
		e.followSide(ctx, req.SessionId, true, req.ArchiveGraceSeconds)
	}
	if immediateCleanup && sess.ActiveDaemonCount > 0 && lease != nil {
		if bc, ok := lease.Session.(runtime.BackgroundController); ok {
			_ = bc.StopBackgroundTask(ctx, "")
		}
	}

	var res *sessionv1.UpdateSessionResponse
	var regenTitleSeq uint64
	var archiveAwaitedCnt, archiveDaemonCnt uint32
	var refreshedArchiveBg bool
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(req.SessionId)
		if err != nil {
			return err
		}
		if prev := sNow.GetModelSelection().GetInstanceId(); prev != "" && nextSel.GetInstanceId() != "" && prev != nextSel.GetInstanceId() {
			sNow.ContextUsage = nil
		}
		sNow.ModelSelection = nextSel
		sNow.RuntimeMode = nextReqMode
		sNow.EffectiveRuntimeMode = nextEffMode
		sNow.MaxRuntimeMode = nextMaxMode
		sNow.InteractionMode = nextIMode
		// The running turn's gate reads its run's mode: a mode set now applies to its next tool call,
		// still within the ceiling of the grant that started it, and queued runs inherit it too.
		if req.RuntimeMode != identityv1.RuntimeMode_RUNTIME_MODE_UNSPECIFIED {
			if sNow.ActiveRunId != "" {
				rNow, err := tx.GetRun(sNow.ActiveRunId)
				if err != nil {
					return err
				}
				rNow.RuntimeMode = policy.EffectiveMode(e.machineMax(), e.st.RunGrantCeiling(rNow.RunId), nextEffMode)
				if err := tx.PutRun(rNow); err != nil {
					return err
				}
			}
			if queued, qErr := tx.QueuedRuns(req.SessionId); qErr == nil {
				for _, qr := range queued {
					qr.RuntimeMode = policy.EffectiveMode(e.machineMax(), e.st.RunGrantCeiling(qr.RunId), nextEffMode)
					if err := tx.PutRun(qr); err != nil {
						return err
					}
				}
			}
		}
		var resolvedItem *sessionv1.TurnItem
		if autoApproveReq != nil && sNow.PendingRequestId == autoApproveReq.RequestId {
			if sNow.Progress == nil {
				sNow.Progress = &sessionv1.SessionProgress{}
			}
			autoApproveReq.ResolvedDecision = sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_ONCE
			autoApproveReq.Status = sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_RESOLVED
			autoApproveReq.ResolvedBy = proto.Clone(p.Actor).(*sessionv1.Actor)
			autoApproveReq.ResolvedAt = timestamppb.Now()
			if err := tx.PutRuntimeRequest(autoApproveReq); err != nil {
				return err
			}
			resolvedItem = &sessionv1.TurnItem{
				ItemId:    "reqitm_" + autoApproveReq.RequestId,
				SessionId: req.SessionId,
				RunId:     autoApproveReq.RunId,
				Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_RUNTIME_REQUEST,
				Status:    "completed",
				RequestId: autoApproveReq.RequestId,
			}
			_ = tx.PutTurnItem(resolvedItem)
			if autoApproveWaitCh != nil {
				if autoApproveReq.RunId != "" {
					if rNow, rErr := tx.GetRun(autoApproveReq.RunId); rErr == nil {
						rNow.Status = sessionv1.RunStatus_RUN_STATUS_RUNNING
						_ = tx.PutRun(rNow)
					}
				}
				if sNow.ActiveRunId != "" {
					sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_RUNNING
				} else {
					sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
				}
			} else {
				sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
			}
			sNow.PendingRequestId = ""
			sNow.Progress.PendingQuestion = nil
		}
		if cleanTitle != "" {
			sNow.Title = cleanTitle
			sNow.TitleRenamed = true
			sNow.TitleState = sessionv1.TitleState_TITLE_STATE_LOCKED
			sNow.TitleGenerating = false
			sNow.TitleSeq++
			if req.Locale != "" {
				sNow.TitleLocale = runtime.ResolveLocale(req.Locale, sNow.TitleLocale)
			}
		} else if req.RegenerateTitle && e.hasTitleGenerator() {
			sNow.TitleLocale = runtime.ResolveLocale(req.Locale, sNow.TitleLocale)
			sNow.TitleRenamed = false
			sNow.TitleState = sessionv1.TitleState_TITLE_STATE_SEED
			sNow.TitleGenerating = true
			sNow.TitleSeq++
			regenTitleSeq = sNow.TitleSeq
		}
		if req.HasPinned {
			sNow.Pinned = req.Pinned
		}
		if workspaceBranch != "" {
			if sNow.WorkspaceStrategy == nil {
				sNow.WorkspaceStrategy = &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE}
			}
			sNow.WorkspaceStrategy.Branch = workspaceBranch
		}
		var stoppedBg []*sessionv1.BackgroundTask
		var stoppedItems []*sessionv1.TurnItem
		if immediateCleanup && sNow.ActiveDaemonCount > 0 {
			stoppedBg, stoppedItems, err = tx.StopRunningBackgroundTasks(req.SessionId, "", "session archived")
			if err != nil {
				return err
			}
			archiveAwaitedCnt, archiveDaemonCnt, _ = tx.RefreshSessionBackgroundCounts(sNow)
			refreshedArchiveBg = true
		}
		if req.HasArchived {
			if req.Archived {
				if sNow.Status != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
					sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED
					sNow.ArchivedAt = timestamppb.Now()
				}
				if deferCleanup || immediateCleanup {
					if sNow.WorkspaceStrategy == nil {
						sNow.WorkspaceStrategy = &sessionv1.WorkspaceStrategy{}
					}
					sNow.WorkspaceStrategy.ArchiveCleanupPending = deferCleanup
					sNow.WorkspaceStrategy.WorktreeKept = false
					sNow.WorkspaceStrategy.ArchivedUncommittedFiles = 0
					if archivingNow {
						sNow.WorkspaceStrategy.ArchiveDeleteFiles = req.ArchiveDeleteFiles
					}
				}
			} else if sNow.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
				wasCleanupPending = sNow.GetWorkspaceStrategy().GetArchiveCleanupPending()
				sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
				sNow.ArchivedAt = nil
				if sNow.WorkspaceStrategy != nil {
					sNow.WorkspaceStrategy.ArchiveCleanupPending = false
					sNow.WorkspaceStrategy.WorktreeKept = false
					sNow.WorkspaceStrategy.ArchiveDeleteFiles = nil
					sNow.WorkspaceStrategy.ArchivedUncommittedFiles = 0
				}
			}
		}
		pinOnly := req.HasPinned &&
			cleanTitle == "" &&
			!req.RegenerateTitle &&
			!req.HasArchived &&
			workspaceBranch == "" &&
			req.ModelSelection == nil &&
			req.RuntimeMode == identityv1.RuntimeMode_RUNTIME_MODE_UNSPECIFIED &&
			req.InteractionMode == sessionv1.InteractionMode_INTERACTION_MODE_UNSPECIFIED
		if pinOnly {
			syncSessionSummary(sNow)
			if err := tx.PutSessionPreserveUpdatedAt(sNow); err != nil {
				return err
			}
		} else if err := putSessionSynced(tx, sNow); err != nil {
			return err
		}
		for _, it := range stoppedItems {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: req.SessionId,
				Type:      "item.updated",
				Session:   sNow,
				Item:      it,
			}); err != nil {
				return err
			}
		}
		for _, bt := range stoppedBg {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId:      req.SessionId,
				Type:           "background_task.updated",
				Session:        sNow,
				BackgroundTask: bt,
			}); err != nil {
				return err
			}
		}
		if resolvedItem != nil && autoApproveReq != nil {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: req.SessionId,
				Type:      "request.resolved",
				Session:   sNow,
				Item:      resolvedItem,
				Request:   autoApproveReq,
			}); err != nil {
				return err
			}
		}
		if err := tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: req.SessionId,
			Type:      "session.updated",
			Session:   sNow,
		}); err != nil {
			return err
		}
		res = &sessionv1.UpdateSessionResponse{
			Session:           proto.Clone(sNow).(*sessionv1.Session),
			TransitionApplied: string(plan.Action),
		}
		return tx.PutReceipt(rKey, rMethod, res)
	})
	if err != nil {
		return nil, err
	}
	if refreshedArchiveBg && lease != nil {
		lease.SetBackgroundCounts(int(archiveAwaitedCnt), int(archiveDaemonCnt))
	}
	nativeRef := currentPS.GetNativeSessionId()
	if deferCleanup {
		e.scheduleArchiveCleanup(req.SessionId, grace)
	}
	if immediateCleanup {
		rel := e.execArchiveSideEffects(ctx, sess, res.Session, drv, nativeRef)
		if rel.Kept {
			res.TransitionApplied = "workspace_kept"
		}
		if rel != (ArchiveRelease{}) || len(res.Session.GetWorkspaceStrategy().GetArchiveDeleteFiles()) > 0 {
			rel.record(res.Session)
			relEvs, mErr := e.st.Mutate(func(tx *store.Tx) error {
				sNow, gErr := tx.GetSession(req.SessionId)
				if gErr == nil {
					rel.record(sNow)
					syncSessionSummary(sNow)
					_ = tx.PutSessionPreserveUpdatedAt(sNow)
					res.Session = proto.Clone(sNow).(*sessionv1.Session)
				}
				if req.CommandId != "" {
					return tx.PutReceipt(rKey, rMethod, res)
				}
				return nil
			})
			if mErr == nil && len(relEvs) > 0 {
				events = append(events, relEvs...)
			}
			for _, ev := range events {
				if ev.Session != nil && ev.Session.SessionId == req.SessionId {
					rel.record(ev.Session)
				}
			}
		}
	}
	if unarchivingNow {
		e.followSide(ctx, req.SessionId, false, 0)
	}
	if unarchivingNow && !wasCleanupPending {
		if e.cfg.DataDir != "" {
			_ = os.MkdirAll(filepath.Join(e.cfg.DataDir, "sessions", sess.SessionId, "tmp"), 0o700)
		}
		if nativeRef != "" {
			if arch, ok := drv.(runtime.Archiver); ok {
				_ = arch.Archive(ctx, nativeRef, false)
			}
		}
		if res != nil && res.Session != nil {
			if _, rErr := e.resolveWorkdirCtx(ctx, res.Session); rErr != nil {
				e.log.Warn("unarchive workdir restore failed", "session", res.Session.SessionId, "err", rErr)
			}
		}
	}
	e.publish(events, nil)
	if autoApproveWaitCh != nil {
		autoApproveWaitCh <- runtime.ToolGateResult{Allowed: true}
	}
	if regenTitleSeq > 0 {
		e.spawnTitleGen(req.SessionId, regenTitleSeq, titleGenModeRegenerate, nil)
	}
	return res, nil
}

const (
	DefaultArchiveGrace = 6 * time.Second
	MaxArchiveGrace     = 60 * time.Second
)

func (e *Engine) stopArchiveTimers() {
	e.mu.Lock()
	for id, t := range e.archiveTimers {
		t.Stop()
		delete(e.archiveTimers, id)
	}
	e.mu.Unlock()
}

func (e *Engine) cancelArchiveCleanup(sessionID string) {
	if sessionID == "" {
		return
	}
	e.mu.Lock()
	if t, ok := e.archiveTimers[sessionID]; ok {
		t.Stop()
		delete(e.archiveTimers, sessionID)
	}
	e.mu.Unlock()
}

func (e *Engine) scheduleArchiveCleanup(sessionID string, delay time.Duration) {
	if sessionID == "" {
		return
	}
	e.mu.Lock()
	if e.bgCtx.Err() != nil {
		e.mu.Unlock()
		return
	}
	if old, ok := e.archiveTimers[sessionID]; ok {
		old.Stop()
		delete(e.archiveTimers, sessionID)
	}
	if delay <= 0 {
		e.wg.Add(1)
		e.mu.Unlock()
		go func() {
			defer e.wg.Done()
			e.runArchiveCleanup(sessionID)
		}()
		return
	}
	var t *time.Timer
	t = time.AfterFunc(delay, func() {
		e.mu.Lock()
		if e.archiveTimers[sessionID] == t {
			delete(e.archiveTimers, sessionID)
		}
		if e.bgCtx.Err() != nil {
			e.mu.Unlock()
			return
		}
		e.wg.Add(1)
		e.mu.Unlock()
		defer e.wg.Done()
		e.runArchiveCleanup(sessionID)
	})
	e.archiveTimers[sessionID] = t
	e.mu.Unlock()
}

func (e *Engine) execArchiveSideEffects(ctx context.Context, before, current *sessionv1.Session, drv runtime.Driver, nativeRef string) (rel ArchiveRelease) {
	if before.GetActiveProviderSessionId() != "" {
		e.sup.Detach(before.GetActiveProviderSessionId(), false)
	}
	if e.cfg.DataDir != "" {
		_ = os.RemoveAll(filepath.Join(e.cfg.DataDir, "sessions", before.GetSessionId(), "tmp"))
	}
	if nativeRef != "" && drv != nil {
		if arch, ok := drv.(runtime.Archiver); ok {
			_ = arch.Archive(ctx, nativeRef, true)
		}
	}
	var repoPath string
	if ws, wErr := e.st.Workspace(before.GetProjectId()); wErr == nil {
		repoPath = ws.Path
	}
	if wtPath, ok := e.sessionWorktreeDir(before, repoPath); ok && wtPath != "" {
		if !ownsWorktree(before, wtPath) {
			return rel // a fork's: its source's worktree, not its to release
		}
		if len(e.WorktreeUsers(wtPath, before.GetSessionId())) > 0 {
			return ArchiveRelease{Kept: true} // its forks still work in it
		}
		if e.cfg.ReleaseOnArchive != nil {
			rel = e.cfg.ReleaseOnArchive(ctx, current)
		} else if IsGroupSession(before) {
			_ = e.RemoveGroupWorkspace(ctx, before)
		} else if repoPath != "" {
			_ = e.vcs.RemoveWorktree(ctx, repoPath, wtPath)
		}
	}
	return rel
}

func (e *Engine) runArchiveCleanup(sessionID string) {
	unlock := e.lockSession(sessionID)
	defer unlock()
	if e.bgCtx.Err() != nil {
		return
	}
	sess, err := e.st.Session(sessionID)
	if err != nil || sess.Status != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED || !sess.GetWorkspaceStrategy().GetArchiveCleanupPending() {
		return
	}
	_, drv, _ := e.resolveInstanceConfig(nil, sess.ProjectId, sess.GetModelSelection().GetInstanceId())
	var currentPS *sessionv1.ProviderSession
	if sess.ActiveProviderSessionId != "" {
		pss, _ := e.st.ProviderSessions(sessionID)
		for _, ps := range pss {
			if ps.ProviderSessionId == sess.ActiveProviderSessionId {
				currentPS = ps
				break
			}
		}
	}
	lease := e.sup.Get(sess.ActiveProviderSessionId)
	if sess.ActiveDaemonCount > 0 && lease != nil {
		if bc, ok := lease.Session.(runtime.BackgroundController); ok {
			_ = bc.StopBackgroundTask(e.bgCtx, "")
		}
	}
	rel := e.execArchiveSideEffects(e.bgCtx, sess, sess, drv, currentPS.GetNativeSessionId())
	var deferredAwaitedCnt, deferredDaemonCnt uint32
	var refreshedDeferredBg bool
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(sessionID)
		if err != nil {
			return err
		}
		if sNow.Status != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
			return nil
		}
		var stoppedBg []*sessionv1.BackgroundTask
		var stoppedItems []*sessionv1.TurnItem
		if sNow.ActiveDaemonCount > 0 {
			stoppedBg, stoppedItems, err = tx.StopRunningBackgroundTasks(sessionID, "", "session archived")
			if err != nil {
				return err
			}
			deferredAwaitedCnt, deferredDaemonCnt, _ = tx.RefreshSessionBackgroundCounts(sNow)
			refreshedDeferredBg = true
		}
		rel.record(sNow)
		syncSessionSummary(sNow)
		if err := tx.PutSessionPreserveUpdatedAt(sNow); err != nil {
			return err
		}
		for _, it := range stoppedItems {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sessionID,
				Type:      "item.updated",
				Session:   sNow,
				Item:      it,
			}); err != nil {
				return err
			}
		}
		for _, bt := range stoppedBg {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId:      sessionID,
				Type:           "background_task.updated",
				Session:        sNow,
				BackgroundTask: bt,
			}); err != nil {
				return err
			}
		}
		return tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: sessionID,
			Type:      "session.updated",
			Session:   sNow,
		})
	})
	if err == nil && refreshedDeferredBg && lease != nil {
		lease.SetBackgroundCounts(int(deferredAwaitedCnt), int(deferredDaemonCnt))
	}
	if err == nil && len(events) > 0 {
		e.publish(events, nil)
	}
}

// ClearWorktreeKeptLocked clears WorktreeKept on an archived session once its
// worktree is released later (caller must already hold WithSessionLock).
func (e *Engine) ClearWorktreeKeptLocked(sessionID string) {
	e.SyncReleasedWorktreeLocked(sessionID, "")
}

// SyncReleasedWorktreeLocked clears WorktreeKept and, when actualBranch is
// non-empty and differs from the recorded session branch (for example after an
// agent created a feature/PR branch inside the worktree), updates the session's
// recorded branch so future turns restore that branch. Caller must hold WithSessionLock.
func (e *Engine) SyncReleasedWorktreeLocked(sessionID, actualBranch string) {
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(sessionID)
		if err != nil || sNow == nil {
			return nil
		}
		changed := false
		if sNow.GetWorkspaceStrategy().GetWorktreeKept() {
			sNow.WorkspaceStrategy.WorktreeKept = false
			changed = true
		}
		if actualBranch != "" {
			if sNow.Branch != actualBranch {
				sNow.Branch = actualBranch
				changed = true
			}
			if sNow.WorkspaceStrategy != nil && sNow.WorkspaceStrategy.Branch != actualBranch {
				sNow.WorkspaceStrategy.Branch = actualBranch
				changed = true
			}
		}
		if !changed {
			return nil
		}
		syncSessionSummary(sNow)
		if err := tx.PutSessionPreserveUpdatedAt(sNow); err != nil {
			return err
		}
		return tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: sessionID,
			Type:      "session.updated",
			Session:   sNow,
		})
	})
	if err == nil && len(events) > 0 {
		e.publish(events, nil)
	}
}

func (e *Engine) ListCheckpoints(_ context.Context, p *Principal, sessionID string) ([]*sessionv1.Checkpoint, error) {
	sess, err := e.st.Session(sessionID)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if !p.canViewSession(sess) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	return e.st.Checkpoints(sessionID)
}

func (e *Engine) GetDiff(ctx context.Context, p *Principal, req *sessionv1.GetDiffRequest) (*sessionv1.GetDiffResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	sess, err := e.st.Session(req.SessionId)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if !p.canViewSession(sess) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	group := IsGroupSession(sess)
	// Never resolveWorkdir: it makes a released worktree again, under an archive that is removing
	// it too. With the worktree gone, the project's repository has its checkpoints.
	workdir, gone := "", false
	if !group {
		ws, err := e.st.Workspace(sess.ProjectId)
		if err != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		workdir = ws.Path
		if sess.GetWorkspaceStrategy().GetMode() == identityv1.Workspace_WORKSPACE_WORKTREE {
			if wt, ok := e.sessionWorktreeDir(sess, ws.Path); ok && vcs.IsGitRepo(ctx, wt) {
				workdir = wt
			} else {
				gone = true
			}
		}
		if !vcs.IsGitRepo(ctx, workdir) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("session works in place without a Git repository"))
		}
	}
	if !group && req.ProjectId != "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("project_id is for a project group's session"))
	}
	ckpts, _ := e.st.Checkpoints(req.SessionId)

	var fullDiff string
	var files []*sessionv1.CheckpointFile
	var baseCommit, headCommit string

	if group { // each member's own commits: no one base or head commit
		if fullDiff, files, err = e.groupDiff(ctx, sess, req, ckpts); err != nil {
			return nil, err
		}
	} else if req.Turn > 0 {
		var prevCp, turnCp *sessionv1.Checkpoint
		for _, c := range ckpts {
			if c.RunOrdinal < req.Turn {
				prevCp = c
			}
			if c.RunOrdinal == req.Turn {
				turnCp = c
				break
			}
		}
		if turnCp != nil && prevCp != nil {
			baseCommit = prevCp.HeadOid
			headCommit = turnCp.HeadOid
			compareBase := e.vcs.TurnCompareBaseTree(ctx, workdir, prevCp.GitTreeOid, prevCp.HeadOid, turnCp.HeadOid)
			fullDiff, files, err = e.vcs.DiffTreesAt(ctx, workdir, compareBase, turnCp.GitTreeOid, req.Path, req.StatOnly)
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
		} else if turnCp != nil {
			files = turnCp.Files
			headCommit = turnCp.HeadOid
			if !req.StatOnly && turnCp.HeadOid != "" {
				compareBase := e.vcs.TurnCompareBaseTree(ctx, workdir, "", "", turnCp.HeadOid)
				if compareBase != "" {
					fullDiff, _, err = e.vcs.DiffTreesAt(ctx, workdir, compareBase, turnCp.GitTreeOid, req.Path, false)
					if err != nil {
						return nil, connect.NewError(connect.CodeInvalidArgument, err)
					}
				}
			}
		}
	} else {
		baseTree := ""
		if req.CheckpointId != "" {
			for _, c := range ckpts {
				if c.CheckpointId == req.CheckpointId {
					baseTree = c.GitTreeOid
					baseCommit = c.HeadOid
					break
				}
			}
		} else if len(ckpts) > 0 && ckpts[0].RunOrdinal == 0 {
			baseTree = ckpts[0].GitTreeOid
			baseCommit = ckpts[0].HeadOid
		}
		mode := cmp.Or(sess.Workspace, sess.GetWorkspaceStrategy().GetMode())
		expectedBranch := strings.TrimSpace(cmp.Or(sess.GetWorkspaceStrategy().GetBranch(), sess.Branch))
		if gone {
			if len(ckpts) > 0 {
				latestCp := ckpts[len(ckpts)-1]
				headCommit = latestCp.HeadOid
				if baseTree == "" {
					baseTree = e.vcs.TurnCompareBaseTree(ctx, workdir, "", "", latestCp.HeadOid)
				}
				fullDiff, files, err = e.vcs.DiffTreesAt(ctx, workdir, baseTree, latestCp.GitTreeOid, req.Path, req.StatOnly)
				if err != nil {
					return nil, connect.NewError(connect.CodeInvalidArgument, err)
				}
			}
		} else if mode == identityv1.Workspace_WORKSPACE_IN_PLACE && expectedBranch != "" && vcs.CurrentBranch(ctx, workdir) != expectedBranch {
			if len(ckpts) > 1 {
				latestCp := ckpts[len(ckpts)-1]
				headCommit = latestCp.HeadOid
				if baseTree != "" && latestCp.GitTreeOid != "" {
					fullDiff, files, err = e.vcs.DiffTreesAt(ctx, workdir, baseTree, latestCp.GitTreeOid, req.Path, req.StatOnly)
					if err != nil {
						return nil, connect.NewError(connect.CodeInvalidArgument, err)
					}
				}
			}
		} else {
			fullDiff, files, err = e.vcs.DiffWorkingTreeAt(ctx, workdir, baseTree, req.Path, req.StatOnly)
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
		}
	}

	stat := summarizeDiffFiles(files)
	if stat == nil {
		stat = &sessionv1.DiffStat{}
	}
	if req.StatOnly {
		return &sessionv1.GetDiffResponse{
			Stat:       stat,
			Files:      files,
			BaseCommit: baseCommit,
			HeadCommit: headCommit,
		}, nil
	}

	start := int(min(req.Offset, uint64(len(fullDiff))))
	rem := fullDiff[start:]
	truncated := false
	var nextOffset uint64
	if len(rem) > maxDiffPageBytes {
		cut := maxDiffPageBytes
		for cut > 0 && !utf8.RuneStart(rem[cut]) {
			cut--
		}
		rem = rem[:cut]
		truncated = true
		nextOffset = uint64(start + cut)
	}
	return &sessionv1.GetDiffResponse{
		Diff:       rem,
		Stat:       stat,
		Files:      files,
		Truncated:  truncated,
		NextOffset: nextOffset,
		BaseCommit: baseCommit,
		HeadCommit: headCommit,
	}, nil
}

func (e *Engine) RollbackCheckpoint(ctx context.Context, p *Principal, req *sessionv1.RollbackCheckpointRequest) (*sessionv1.RollbackCheckpointResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if err := denyPersonPrincipal(p); err != nil {
		return nil, err
	}
	preSess, err := e.st.Session(req.SessionId)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if !p.canViewSession(preSess) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	rKey := receiptKey(p, req.CommandId)
	rMethod := receiptMethod("RollbackCheckpoint", req.SessionId)
	var cached sessionv1.RollbackCheckpointResponse
	defer e.lockCommand(rKey)()
	if ok, err := e.st.GetReceipt(rKey, rMethod, &cached); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	} else if ok {
		return &cached, nil
	}
	if isHerConversation(preSess) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("conversation rewind is not supported for Her"))
	}
	if preSess.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("cannot rollback an archived session"))
	}
	if err := e.migrationFrozen(preSess.SessionId); err != nil {
		return nil, err
	}

	if req.InterruptActive && (preSess.ActiveRunId != "" || preSess.PendingRequestId != "" || preSess.ActiveBackgroundCount > 0) {
		_, _ = e.InterruptSession(ctx, p, &sessionv1.InterruptSessionRequest{
			SessionId: req.SessionId,
			HoldQueue: true,
			Reason:    "rewinding session",
		})
		deadline := time.Now().Add(3 * time.Second)
		forced := false
		for time.Now().Before(deadline) {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			cur, sErr := e.st.Session(req.SessionId)
			if sErr != nil || cur.ActiveRunId == "" {
				break
			}
			if !forced && time.Until(deadline) <= 1500*time.Millisecond {
				forced = true
				_, _ = e.InterruptSession(ctx, p, &sessionv1.InterruptSessionRequest{
					SessionId: req.SessionId,
					HoldQueue: true,
					Force:     true,
					Reason:    "rewinding session",
				})
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
	}

	unlock := e.lockSession(req.SessionId)
	defer unlock()

	sess, err := e.st.Session(req.SessionId)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if !p.canViewSession(sess) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	if isHerConversation(sess) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("conversation rewind is not supported for Her"))
	}
	if sess.ActiveRunId != "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("cannot rollback while a run is active; stop it first"))
	}

	mode := req.Mode
	if mode == sessionv1.RewindMode_REWIND_MODE_UNSPECIFIED {
		if req.RestoreFiles {
			mode = sessionv1.RewindMode_REWIND_MODE_CONVERSATION_AND_CODE
		} else {
			mode = sessionv1.RewindMode_REWIND_MODE_CONVERSATION_ONLY
		}
	}
	restoreCode := mode == sessionv1.RewindMode_REWIND_MODE_CONVERSATION_AND_CODE || mode == sessionv1.RewindMode_REWIND_MODE_CODE_ONLY
	rewindConv := mode == sessionv1.RewindMode_REWIND_MODE_CONVERSATION_AND_CODE || mode == sessionv1.RewindMode_REWIND_MODE_CONVERSATION_ONLY

	runs, _ := e.st.Runs(req.SessionId)
	ckpts, _ := e.st.Checkpoints(req.SessionId)
	var target *sessionv1.Checkpoint
	var maxOrdinal uint32

	if req.BeforeRunOrdinal > 0 {
		hasTargetTurn := false
		for _, r := range runs {
			if r.Ordinal >= req.BeforeRunOrdinal &&
				r.Status != sessionv1.RunStatus_RUN_STATUS_ROLLED_BACK &&
				r.Status != sessionv1.RunStatus_RUN_STATUS_CANCELLED {
				hasTargetTurn = true
				break
			}
		}
		if !hasTargetTurn {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("turn not found"))
		}
		maxOrdinal = req.BeforeRunOrdinal - 1
		if req.CheckpointId != "" {
			for _, c := range ckpts {
				if c.CheckpointId == req.CheckpointId {
					target = c
					break
				}
			}
		} else {
			for _, c := range ckpts {
				if c.RunOrdinal <= maxOrdinal && (target == nil || c.RunOrdinal >= target.RunOrdinal) {
					target = c
				}
			}
		}
	} else {
		for _, c := range ckpts {
			if c.CheckpointId == req.CheckpointId {
				target = c
				break
			}
		}
		if target == nil {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("checkpoint not found"))
		}
		maxOrdinal = target.RunOrdinal
	}

	var restoredCumStat *sessionv1.DiffStat
	if restoreCode && IsGroupSession(sess) {
		if len(target.GetMembers()) == 0 {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("no git checkpoint available to restore files"))
		}
		if _, err := e.resolveWorkdir(sess); err != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		if err := e.restoreGroupCheckpoint(ctx, sess, target); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		if len(ckpts) > 0 && ckpts[0].RunOrdinal == 0 {
			restoredCumStat = cmp.Or(e.groupChangedSince(ctx, sess, ckpts[0], target), &sessionv1.DiffStat{})
		}
	} else if restoreCode {
		if target == nil || target.GitTreeOid == "" {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("no git checkpoint available to restore files"))
		}
		workdir, err := e.resolveWorkdir(sess)
		if err != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		if sess.GetWorkspaceStrategy().GetMode() == identityv1.Workspace_WORKSPACE_WORKTREE && target.HeadOid != "" {
			_ = e.vcs.ResetWorktreeHeadIfUnpushed(ctx, workdir, sess.GetWorkspaceStrategy().GetBranch(), target.HeadOid)
		}
		if err := e.vcs.RestoreTree(ctx, workdir, target.GitTreeOid); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		if len(ckpts) > 0 && ckpts[0].RunOrdinal == 0 {
			if target.GitTreeOid == ckpts[0].GitTreeOid {
				restoredCumStat = &sessionv1.DiffStat{}
			} else if _, files, dErr := e.vcs.DiffTrees(ctx, workdir, ckpts[0].GitTreeOid, target.GitTreeOid); dErr == nil {
				restoredCumStat = summarizeDiffFiles(files)
			}
		}
	}

	if !rewindConv {
		gitStatus := e.inspectSessionGitStatus(ctx, sess, target, restoredCumStat)
		var res *sessionv1.RollbackCheckpointResponse
		events, err := e.st.Mutate(func(tx *store.Tx) error {
			sNow, err := tx.GetSession(req.SessionId)
			if err != nil {
				return err
			}
			if sNow.Progress == nil {
				sNow.Progress = &sessionv1.SessionProgress{}
			}
			if restoredCumStat != nil {
				sNow.Progress.DiffStat = restoredCumStat
			}
			sNow.GitStatus = gitStatus
			if sNow.ActiveProviderSessionId != "" {
				if ps, psErr := tx.GetProviderSession(sNow.ActiveProviderSessionId); psErr == nil {
					ps.PostRewindNotice = fmt.Sprintf("[Hermesh] Note: the user restored workspace files to the checkpoint before turn #%d while keeping the conversation history.", maxOrdinal+1)
					_ = tx.PutProviderSession(ps)
				}
			}
			noticeText := fmt.Sprintf("Restored workspace files to before turn #%d (conversation kept)", maxOrdinal+1)
			if maxOrdinal == 0 {
				noticeText = "Restored workspace files to initial state (conversation kept)"
			}
			notice := &sessionv1.TurnItem{
				ItemId:       newID("rb"),
				SessionId:    req.SessionId,
				Kind:         sessionv1.TurnItemKind_TURN_ITEM_KIND_SYSTEM_NOTICE,
				Status:       "completed",
				CheckpointId: target.GetCheckpointId(),
				Text:         noticeText,
			}
			if err := tx.PutTurnItem(notice); err != nil {
				return err
			}
			if err := putSessionSynced(tx, sNow); err != nil {
				return err
			}
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: req.SessionId,
				Type:      "item.started",
				Session:   sNow,
				Item:      notice,
			}); err != nil {
				return err
			}
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: req.SessionId,
				Type:      "session.updated",
				Session:   sNow,
			}); err != nil {
				return err
			}
			res = &sessionv1.RollbackCheckpointResponse{
				Session:    proto.Clone(sNow).(*sessionv1.Session),
				Checkpoint: target,
			}
			return tx.PutReceipt(rKey, rMethod, res)
		})
		if err != nil {
			return nil, err
		}
		e.publish(events, nil)
		return res, nil
	}

	// Conversation rewind (CONVERSATION_AND_CODE or CONVERSATION_ONLY):
	if sess.ActiveProviderSessionId != "" {
		if lease := e.sup.Get(sess.ActiveProviderSessionId); lease != nil {
			if bc, ok := lease.Session.(runtime.BackgroundController); ok {
				_ = bc.StopBackgroundTask(ctx, "")
			}
		}
	}

	var keptRun, targetRun, tipRun *sessionv1.Run
	for _, r := range runs {
		if r.Ordinal == 0 || r.Status == sessionv1.RunStatus_RUN_STATUS_ROLLED_BACK || r.Status == sessionv1.RunStatus_RUN_STATUS_CANCELLED || r.Status == sessionv1.RunStatus_RUN_STATUS_QUEUED {
			continue
		}
		if r.Ordinal <= maxOrdinal {
			keptRun = r
		} else if targetRun == nil {
			targetRun = r
		}
		if r.NativeUserItemId != "" {
			tipRun = r
		}
	}

	pss, _ := e.st.ProviderSessions(req.SessionId)
	psByID := map[string]*sessionv1.ProviderSession{}
	for _, ps := range pss {
		psByID[ps.ProviderSessionId] = ps
	}

	nextActivePSID := ""
	var updatedColdPS *sessionv1.ProviderSession
	hotRewound := false

	if maxOrdinal > 0 && keptRun != nil && keptRun.ProviderSessionId != "" {
		if keptPS := psByID[keptRun.ProviderSessionId]; keptPS != nil {
			if keptPS.ProviderSessionId == sess.ActiveProviderSessionId &&
				targetRun != nil && targetRun.ProviderSessionId == keptPS.ProviderSessionId &&
				targetRun.NativeUserItemId != "" {
				if liveLease := e.sup.Get(keptPS.ProviderSessionId); liveLease != nil && liveLease.Session != nil && liveLease.Session.Alive() {
					if rewinder, ok := liveLease.Session.(runtime.ConversationRewinder); ok {
						tipUUID := ""
						if tipRun != nil && tipRun.ProviderSessionId == keptPS.ProviderSessionId {
							tipUUID = tipRun.NativeUserItemId
						}
						if okRew, rErr := rewinder.RewindConversation(ctx, targetRun.NativeUserItemId, tipUUID); rErr == nil && okRew {
							hotRewound = true
							nextActivePSID = keptPS.ProviderSessionId
						}
					}
				}
			}
			if !hotRewound {
				instCfg, drv, _ := e.resolveInstanceConfig(nil, sess.ProjectId, keptPS.InstanceId)
				var caps *sessionv1.ProviderCapabilities
				if drv != nil {
					caps = drv.Capabilities(instCfg.GetAcpFlavor())
				}
				if keptPS.ResumeCursor != "" && keptRun.NativeLastItemId != "" && (caps.GetConversationRollback() || caps.GetNativeFork()) {
					cpPS := proto.Clone(keptPS).(*sessionv1.ProviderSession)
					cpPS.ProcessAlive = false
					cpPS.ResumeAtItemId = keptRun.NativeLastItemId
					cpPS.ForkOnResume = true
					cpPS.PostRewindNotice = ""
					updatedColdPS = cpPS
					nextActivePSID = cpPS.ProviderSessionId
				}
			}
		}
	}

	if !hotRewound && sess.ActiveProviderSessionId != "" {
		e.stopLeasePump(sess.ActiveProviderSessionId, nil)
		e.sup.Detach(sess.ActiveProviderSessionId, false)
	}

	var rbCp *sessionv1.Checkpoint
	if restoreCode {
		rbCp = target
	}
	gitStatus := e.inspectSessionGitStatus(ctx, sess, rbCp, restoredCumStat)

	var res *sessionv1.RollbackCheckpointResponse
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(req.SessionId)
		if err != nil {
			return err
		}
		if sNow.Progress == nil {
			sNow.Progress = &sessionv1.SessionProgress{}
		}
		supReq, supItem, dErr := dismissPendingRequestTx(tx, sNow, p.Actor)
		if dErr != nil {
			return dErr
		}
		removedRuns := map[string]bool{}
		var cancelledQueued []*sessionv1.Run
		now := timestamppb.Now()
		for _, r := range runs {
			if r.Status == sessionv1.RunStatus_RUN_STATUS_QUEUED {
				if req.BeforeRunOrdinal > 0 {
					r.Status = sessionv1.RunStatus_RUN_STATUS_CANCELLED
					r.CompletedAt = now
					_ = tx.PutRun(r)
					cancelledQueued = append(cancelledQueued, r)
				}
				continue
			}
			if r.Ordinal > maxOrdinal && r.Status != sessionv1.RunStatus_RUN_STATUS_ROLLED_BACK && r.Status != sessionv1.RunStatus_RUN_STATUS_CANCELLED {
				r.Status = sessionv1.RunStatus_RUN_STATUS_ROLLED_BACK
				_ = tx.PutRun(r)
				removedRuns[r.RunId] = true
			}
		}
		if err := tx.DeleteTurnItemsAfterRunIds(req.SessionId, removedRuns); err != nil {
			return err
		}
		if err := tx.DeleteCheckpointsAfterOrdinal(req.SessionId, maxOrdinal); err != nil {
			return err
		}
		_, _, _ = tx.StopRunningBackgroundTasks(req.SessionId, "", "rewound to earlier turn")
		_, _, _ = tx.RefreshSessionBackgroundCounts(sNow)

		if !hotRewound && sNow.ActiveProviderSessionId != "" && (updatedColdPS == nil || updatedColdPS.ProviderSessionId != sNow.ActiveProviderSessionId) {
			if prevPS, psErr := tx.GetProviderSession(sNow.ActiveProviderSessionId); psErr == nil {
				prevPS.ProcessAlive = false
				prevPS.PostRewindNotice = ""
				_ = tx.PutProviderSession(prevPS)
			}
		}
		if updatedColdPS != nil {
			if err := tx.PutProviderSession(updatedColdPS); err != nil {
				return err
			}
		} else if hotRewound && nextActivePSID != "" {
			if hotPS, psErr := tx.GetProviderSession(nextActivePSID); psErr == nil && hotPS.PostRewindNotice != "" {
				hotPS.PostRewindNotice = ""
				_ = tx.PutProviderSession(hotPS)
			}
		}

		sNow.Progress.TurnCount = maxOrdinal
		sNow.SeenTurns = min(sNow.SeenTurns, maxOrdinal) // the turns to come count from here
		sNow.Progress.LastFailure = nil
		sNow.Progress.PendingQuestion = nil
		if restoredCumStat != nil {
			sNow.Progress.DiffStat = restoredCumStat
		}
		if maxOrdinal == 0 {
			sNow.Result = ""
			sNow.Progress.LastMessageExcerpt = ""
			sNow.ContextUsage = nil
			sNow.ProviderSessionRef = ""
		}
		remQueued, _ := tx.QueuedRuns(req.SessionId)
		sNow.ActiveProviderSessionId = nextActivePSID
		sNow.ActiveRunId = ""
		sNow.PendingRequestId = ""
		sNow.QueuedRunCount = uint32(len(remQueued))
		if len(remQueued) == 0 {
			sNow.QueueHeld = false
		}
		sNow.Error = ""
		sNow.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
		sNow.GitStatus = gitStatus

		noticeText := fmt.Sprintf("Rewound session to checkpoint #%d (restore_files=%v)", maxOrdinal, restoreCode)
		if req.BeforeRunOrdinal > 0 {
			if maxOrdinal == 0 {
				noticeText = fmt.Sprintf("Rewound session to start (restore_files=%v)", restoreCode)
			} else {
				noticeText = fmt.Sprintf("Rewound session before turn #%d (restore_files=%v)", req.BeforeRunOrdinal, restoreCode)
			}
		}
		var notice *sessionv1.TurnItem
		if maxOrdinal > 0 || req.BeforeRunOrdinal == 0 {
			notice = &sessionv1.TurnItem{
				ItemId:       newID("rb"),
				SessionId:    req.SessionId,
				Kind:         sessionv1.TurnItemKind_TURN_ITEM_KIND_SYSTEM_NOTICE,
				Status:       "completed",
				CheckpointId: target.GetCheckpointId(),
				Text:         noticeText,
			}
			_ = tx.PutTurnItem(notice)
		}
		if err := putSessionSynced(tx, sNow); err != nil {
			return err
		}
		if supReq != nil {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: req.SessionId,
				Type:      "request.resolved",
				Session:   sNow,
				Item:      supItem,
				Request:   supReq,
			}); err != nil {
				return err
			}
		}
		for _, cr := range cancelledQueued {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: req.SessionId,
				Type:      "run.updated",
				Session:   sNow,
				Run:       cr,
			}); err != nil {
				return err
			}
		}
		evCp := target
		if evCp == nil {
			evCp = &sessionv1.Checkpoint{
				SessionId:  req.SessionId,
				RunOrdinal: maxOrdinal,
			}
		}
		if err := tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId:  req.SessionId,
			Type:       "session.rolled_back",
			Session:    sNow,
			Checkpoint: evCp,
			Item:       notice,
		}); err != nil {
			return err
		}
		res = &sessionv1.RollbackCheckpointResponse{
			Session:    proto.Clone(sNow).(*sessionv1.Session),
			Checkpoint: target,
		}
		return tx.PutReceipt(rKey, rMethod, res)
	})
	if err != nil {
		return nil, err
	}
	e.publish(events, nil)
	return res, nil
}

func (e *Engine) ForkSession(ctx context.Context, p *Principal, req *sessionv1.ForkSessionRequest) (*sessionv1.ForkSessionResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if err := denyPersonPrincipal(p); err != nil {
		return nil, err
	}
	preSess, err := e.st.Session(req.SourceSessionId)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("source session not found"))
	}
	if !p.canViewSession(preSess) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	rKey := receiptKey(p, req.CommandId)
	rMethod := receiptMethod("ForkSession", req.SourceSessionId)
	var cached sessionv1.ForkSessionResponse
	defer e.lockCommand(rKey)()
	if ok, err := e.st.GetReceipt(rKey, rMethod, &cached); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	} else if ok {
		return &cached, nil
	}

	srcProj, err := e.st.Projection(req.SourceSessionId)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("source session not found"))
	}
	if !p.canViewSession(srcProj.Session) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	if isHerConversation(srcProj.Session) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("conversation fork is not supported for Her"))
	}

	// A side chat turned into a session of its own works as the one it belongs to does.
	base := srcProj.Session
	if parentID := store.SideOf(base); parentID != "" {
		if base, err = e.st.Session(parentID); err != nil {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("the side chat's session is gone"))
		}
		if srcProj.Session.GetProgress().GetTurnCount() == 0 {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("nothing was asked in the side chat"))
		}
	}

	upTo := req.UpToRunOrdinal
	if req.BeforeRunOrdinal > 0 {
		upTo = req.BeforeRunOrdinal - 1
	} else if upTo == 0 {
		upTo = srcProj.Session.GetProgress().GetTurnCount()
	}
	includedRuns := map[string]bool{}
	var copiedRuns []*sessionv1.Run
	for _, r := range srcProj.Runs {
		if r.Ordinal > 0 && r.Ordinal <= upTo &&
			r.Status != sessionv1.RunStatus_RUN_STATUS_ROLLED_BACK &&
			r.Status != sessionv1.RunStatus_RUN_STATUS_CANCELLED &&
			r.Status != sessionv1.RunStatus_RUN_STATUS_QUEUED {
			includedRuns[r.RunId] = true
			copiedRuns = append(copiedRuns, r)
		}
	}

	sel := proto.Clone(srcProj.Session.ModelSelection).(*sessionv1.ModelSelection)
	if req.ModelSelection != nil && req.ModelSelection.InstanceId != "" {
		instCfg, _, err := e.resolveInstanceConfig(p, srcProj.Session.ProjectId, req.ModelSelection.InstanceId)
		if err != nil {
			return nil, err
		}
		if !p.allowsAgent(instCfg.InstanceId, instCfg.Driver, instCfg.AcpFlavor) {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("grant does not permit target provider"))
		}
		sel = proto.Clone(req.ModelSelection).(*sessionv1.ModelSelection)
	} else if !e.principalAllowsInstance(p, sel.GetInstanceId()) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("grant does not permit this session's provider"))
	}
	if err := e.projectAllowsInstance(srcProj.Session.ProjectId, sel.GetInstanceId()); err != nil {
		return nil, err
	}
	if base.InteractionMode == sessionv1.InteractionMode_INTERACTION_MODE_PLAN {
		instCfg, _, _ := e.resolveInstanceConfig(p, srcProj.Session.ProjectId, sel.GetInstanceId())
		if err := checkProviderInteractionMode(instCfg, base.InteractionMode); err != nil {
			return nil, err
		}
	}

	newSessionID := e.newSessionID()
	// A fork copies the conversation only. It works in its source's workspace as it is now: the
	// same folder, branch and repositories, its files not put back to the turn it forks from
	// (docs/session-fork.md). req.Workspace is not used.
	wsStrategy := &sessionv1.WorkspaceStrategy{}
	if s := base.GetWorkspaceStrategy(); s != nil {
		wsStrategy = proto.Clone(s).(*sessionv1.WorkspaceStrategy)
	}

	forkLocale := runtime.ResolveLocale(req.Locale, srcProj.Session.GetTitleLocale())
	title := runtime.CleanTitle(req.Title)
	forkTitleRenamed := title != ""
	forkTitleState := sessionv1.TitleState_TITLE_STATE_LOCKED
	var forkTitleSeq uint64 = 1
	if title == "" {
		title = runtime.LocalizedSeedFallback(forkLocale, "fork", srcProj.Session.Title)
		if base != srcProj.Session && len(copiedRuns) > 0 {
			title, _ = runtime.DeriveSeedTitle(copiedRuns[0].Prompt, copiedRuns[0].Attachments, forkLocale)
		}
		forkTitleState = sessionv1.TitleState_TITLE_STATE_SEED
		forkTitleSeq = 0
	}

	createdBy := p.Actor.GetId()
	if p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_OWNER {
		createdBy = "owner"
	}

	forked := &sessionv1.Session{
		SessionId:            newSessionID,
		MachineId:            e.currentMachineID(),
		ProjectId:            srcProj.Session.ProjectId,
		Title:                title,
		TitleRenamed:         forkTitleRenamed,
		TitleLocale:          forkLocale,
		TitleState:           forkTitleState,
		TitleSeq:             forkTitleSeq,
		Status:               sessionv1.SessionStatus_SESSION_STATUS_IDLE,
		CreatedBy:            createdBy,
		ModelSelection:       sel,
		RuntimeMode:          base.RuntimeMode,
		EffectiveRuntimeMode: policy.EffectiveMode(e.machineMax(), p.GrantCeiling, base.RuntimeMode),
		MaxRuntimeMode:       policy.EffectiveCeiling(e.machineMax(), p.GrantCeiling),
		InteractionMode:      base.InteractionMode,
		WorkspaceStrategy:    wsStrategy,
		Actor:                proto.Clone(p.Actor).(*sessionv1.Actor),
		Progress:             &sessionv1.SessionProgress{TurnCount: uint32(len(copiedRuns))},
		Lineage: &sessionv1.SessionLineage{
			ParentSessionId:      base.SessionId,
			ForkedFromRunOrdinal: upTo,
			Relationship:         "fork",
			Controllable:         true,
		},
	}

	var forkPS *sessionv1.ProviderSession
	if len(copiedRuns) > 0 {
		lastCopied := copiedRuns[len(copiedRuns)-1]
		if lastCopied.ProviderSessionId != "" {
			var srcPS *sessionv1.ProviderSession
			for _, ps := range srcProj.ProviderSessions {
				if ps.ProviderSessionId == lastCopied.ProviderSessionId {
					srcPS = ps
					break
				}
			}
			if srcPS != nil && srcPS.ResumeCursor != "" && srcPS.InstanceId == sel.GetInstanceId() {
				instCfg, drv, _ := e.resolveInstanceConfig(nil, srcProj.Session.ProjectId, sel.GetInstanceId())
				var caps *sessionv1.ProviderCapabilities
				if drv != nil {
					caps = drv.Capabilities(instCfg.GetAcpFlavor())
				}
				// A side chat is copied whole: only its agent knows the main conversation too.
				if caps.GetNativeFork() || base != srcProj.Session && caps.GetSideChat() {
					// Truncated forks require a turn anchor so later turns on the source session are excluded.
					hasLaterSourceRuns := false
					for _, r := range srcProj.Runs {
						if r.Ordinal > lastCopied.Ordinal && r.ProviderSessionId == srcPS.ProviderSessionId &&
							r.Status != sessionv1.RunStatus_RUN_STATUS_ROLLED_BACK &&
							r.Status != sessionv1.RunStatus_RUN_STATUS_CANCELLED &&
							r.Status != sessionv1.RunStatus_RUN_STATUS_QUEUED {
							hasLaterSourceRuns = true
							break
						}
					}
					if !hasLaterSourceRuns || lastCopied.NativeLastItemId != "" {
						forkPS = &sessionv1.ProviderSession{
							ProviderSessionId: newID("ps"),
							SessionId:         newSessionID,
							InstanceId:        srcPS.InstanceId,
							Driver:            srcPS.Driver,
							ResumeCursor:      srcPS.ResumeCursor,
							ResumeAtItemId:    lastCopied.NativeLastItemId,
							ForkOnResume:      true,
							ProcessAlive:      false,
						}
						if base != srcProj.Session {
							forkPS.PostRewindNotice = sidePromoted
						}
						forked.ActiveProviderSessionId = forkPS.ProviderSessionId
					}
				}
			}
		}
	}

	var res *sessionv1.ForkSessionResponse
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		if forkPS != nil {
			if err := tx.PutProviderSession(forkPS); err != nil {
				return err
			}
		}
		if err := putSessionSynced(tx, forked); err != nil {
			return err
		}
		runIDMap := map[string]string{}
		for _, r := range copiedRuns {
			cp := proto.Clone(r).(*sessionv1.Run)
			cp.RunId = newID("run")
			cp.SessionId = newSessionID
			if forkPS != nil && r.ProviderSessionId != "" {
				cp.ProviderSessionId = forkPS.ProviderSessionId
			} else {
				cp.ProviderSessionId = ""
			}
			runIDMap[r.RunId] = cp.RunId
			if err := tx.PutRun(cp); err != nil {
				return err
			}
		}
		for _, it := range srcProj.Items {
			if newRunID, ok := runIDMap[it.RunId]; ok && it.Kind != sessionv1.TurnItemKind_TURN_ITEM_KIND_RUNTIME_REQUEST {
				cpIt := proto.Clone(it).(*sessionv1.TurnItem)
				cpIt.ItemId = newID("itm")
				cpIt.SessionId = newSessionID
				cpIt.RunId = newRunID
				cpIt.Seq = 0
				if err := tx.PutTurnItem(cpIt); err != nil {
					return err
				}
			}
		}
		if err := tx.AppendEvent(&sessionv1.SessionEvent{
			SessionId: newSessionID,
			Type:      "session.forked",
			Session:   forked,
		}); err != nil {
			return err
		}
		res = &sessionv1.ForkSessionResponse{Session: proto.Clone(forked).(*sessionv1.Session)}
		return tx.PutReceipt(rKey, rMethod, res)
	})
	if err != nil {
		return nil, err
	}
	e.publish(events, nil)
	return res, nil
}

func (e *Engine) DeleteSession(ctx context.Context, p *Principal, sessionID string) error {
	if p == nil {
		return connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if err := denyPersonPrincipal(p); err != nil {
		return err
	}
	unlock := e.lockSession(sessionID)
	sess, err := e.st.Session(sessionID)
	if errors.Is(err, store.ErrNotFound) {
		unlock()
		return nil
	}
	if err != nil {
		unlock()
		return err
	}
	if !p.canViewSession(sess) {
		unlock()
		return connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	if side, sErr := e.st.SideChat(sessionID); sErr == nil {
		if err := e.DeleteSession(ctx, OwnerPrincipal("owner", "Owner"), side.SessionId); err != nil {
			unlock()
			return err
		}
	}
	e.cancelTitleGen(sessionID)
	e.cancelArchiveCleanup(sessionID)
	if sess.ActiveRunId != "" {
		e.mu.Lock()
		if cancel, ok := e.runCancels[sess.ActiveRunId]; ok {
			cancel()
		}
		e.mu.Unlock()
	}
	if sess.ActiveProviderSessionId != "" {
		e.sup.Detach(sess.ActiveProviderSessionId, true)
	}
	// Snapshot cleanup targets before removing the session's DB rows.
	var deleter runtime.Deleter
	var nativeRefs []string
	if _, drv, _ := e.resolveInstanceConfig(p, sess.ProjectId, sess.GetModelSelection().GetInstanceId()); drv != nil {
		if del, ok := drv.(runtime.Deleter); ok {
			deleter = del
			pss, _ := e.st.ProviderSessions(sessionID)
			for _, ps := range pss {
				if ref := ps.GetNativeSessionId(); ref != "" {
					nativeRefs = append(nativeRefs, ref)
				}
			}
		}
	}
	var wsPath, worktreePath, sessionDir string
	if ws, wErr := e.st.Workspace(sess.ProjectId); wErr == nil {
		wsPath = ws.Path
	}
	if wt, ok := e.sessionWorktreeDir(sess, wsPath); ok {
		worktreePath = wt
	}
	var groupMembers []GroupMember
	if IsGroupSession(sess) {
		groupMembers, _ = e.GroupMembers(sess) // members gone from the machine have nothing left to clean
	}
	// The worktree stays when it is its source's (a fork's) or its forks still work in it.
	keepWorktree := worktreePath != "" && (!ownsWorktree(sess, worktreePath) || len(e.WorktreeUsers(worktreePath, sessionID)) > 0)
	removeGroup := len(groupMembers) > 0 && !keepWorktree
	if IsGroupSession(sess) || keepWorktree {
		worktreePath = ""
	}
	if e.cfg.DataDir != "" {
		sessionDir = filepath.Join(e.cfg.DataDir, "sessions", sessionID)
	}
	var candidateBlobs []string
	if items, iErr := e.st.TurnItems(sessionID); iErr == nil {
		for _, it := range items {
			if it.InputBlobSha256 != "" {
				candidateBlobs = append(candidateBlobs, it.InputBlobSha256)
			}
			if it.OutputBlobSha256 != "" {
				candidateBlobs = append(candidateBlobs, it.OutputBlobSha256)
			}
			for _, a := range it.Attachments {
				if a.BlobSha256 != "" {
					candidateBlobs = append(candidateBlobs, a.BlobSha256)
				}
			}
		}
	}
	if runs, rErr := e.st.Runs(sessionID); rErr == nil {
		for _, r := range runs {
			for _, a := range r.Attachments {
				if a.BlobSha256 != "" {
					candidateBlobs = append(candidateBlobs, a.BlobSha256)
				}
			}
		}
	}
	if reqs, qErr := e.st.RuntimeRequests(sessionID); qErr == nil {
		for _, req := range reqs {
			for _, ans := range req.GetResolvedAnswers() {
				for _, a := range ans.GetAttachments() {
					if a.GetBlobSha256() != "" {
						candidateBlobs = append(candidateBlobs, a.GetBlobSha256())
					}
				}
			}
		}
	}
	candidateBlobs = append(candidateBlobs, e.st.SessionTurnImageDigests(sessionID)...)
	events, err := e.st.Mutate(func(tx *store.Tx) error {
		return tx.DeleteSession(sessionID)
	})
	if err != nil {
		unlock()
		return err
	}
	// Fast metadata cleanup runs synchronously with a context detached from caller
	// cancellation so an expired client deadline never leaks checkpoint refs or blobs.
	// Hold lockSession until fast metadata cleanup finishes so a reconnect retry of
	// DeleteSession does not observe ErrNotFound and return before refs/blobs prune.
	if wsPath != "" {
		refCtx, cancelRefs := context.WithTimeout(e.bgCtx, 30*time.Second)
		if vcs.IsGitRepo(refCtx, wsPath) {
			_ = e.vcs.RemoveCheckpoints(refCtx, wsPath, sessionID)
		}
		cancelRefs()
	}
	for _, m := range groupMembers {
		refCtx, cancelRefs := context.WithTimeout(e.bgCtx, 30*time.Second)
		_ = e.vcs.RemoveCheckpoints(refCtx, m.Repo, sessionID)
		cancelRefs()
	}
	e.st.PruneBlobs(candidateBlobs)
	unlock()
	if store.SideOf(sess) != "" { // its session says so; no list had it
		e.publish(events, nil)
	} else {
		e.publish(nil, []string{sessionID})
	}

	// Potentially slow filesystem and provider-side cleanup (removing large worktrees,
	// session directories, or external provider conversations) runs asynchronously so
	// DeleteSession returns promptly instead of timing out the caller.
	if (deleter != nil && len(nativeRefs) > 0) || worktreePath != "" || len(groupMembers) > 0 || sessionDir != "" {
		e.mu.Lock()
		if e.bgCtx.Err() == nil {
			e.wg.Add(1)
			e.mu.Unlock()
			go func() {
				defer e.wg.Done()
				cleanupCtx, cancel := context.WithTimeout(e.bgCtx, 2*time.Minute)
				defer cancel()
				if deleter != nil {
					for _, ref := range nativeRefs {
						_ = deleter.Delete(cleanupCtx, ref)
					}
				}
				if worktreePath != "" {
					_ = e.vcs.RemoveWorktree(cleanupCtx, wsPath, worktreePath)
				}
				if removeGroup {
					_ = e.RemoveGroupWorkspace(cleanupCtx, sess)
				}
				if sessionDir != "" {
					_ = os.RemoveAll(sessionDir)
				}
			}()
		} else {
			e.mu.Unlock()
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Reads & Streaming Subscriptions

func (e *Engine) GetSession(_ context.Context, p *Principal, sessionID string) (*sessionv1.SessionProjection, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	proj, err := e.st.Projection(sessionID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if err != nil {
		return nil, err
	}
	if !p.canViewSession(proj.Session) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	normalizeLegacyQuotaItems(proj)
	e.annotatePendingMigration(proj.Session)
	if p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_PERSON {
		// How the agent's own conversation is resumed is not part of what is shared.
		proj.ProviderSessions = nil
		return proj, nil
	}
	for _, ps := range proj.ProviderSessions {
		ps.ProcessAlive = e.sup.Get(ps.ProviderSessionId) != nil
	}
	return proj, nil
}

// Older daemons recorded Antigravity's terminal quota notice as a successful
// assistant reply. Adapt the read projection without rewriting session history.
func normalizeLegacyQuotaItems(proj *sessionv1.SessionProjection) {
	for i, item := range proj.Items {
		if item.Kind != sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE {
			continue
		}
		failure := runtime.AntigravityQuotaFailure(item.Text)
		if failure == nil {
			continue
		}
		next := i + 1
		for next < len(proj.Items) && proj.Items[next].Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_CHECKPOINT {
			next++
		}
		if next < len(proj.Items) && proj.Items[next].RunId == item.RunId {
			continue
		}
		for j, run := range proj.Runs {
			if run.RunId != item.RunId || run.GetModelSelection().GetInstanceId() != "antigravity" ||
				run.Status != sessionv1.RunStatus_RUN_STATUS_COMPLETED {
				continue
			}
			item.Kind = sessionv1.TurnItemKind_TURN_ITEM_KIND_ERROR
			item.Failure = failure.Proto()
			item.Status = "failed"
			run.Status = sessionv1.RunStatus_RUN_STATUS_FAILED
			run.Failure = item.Failure
			run.ErrorCode = "quota"
			run.ErrorMessage = item.Failure.Message
			if j == len(proj.Runs)-1 && proj.Session.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE && proj.Session.Progress != nil {
				proj.Session.Progress.LastFailure = item.Failure
			}
			break
		}
	}
}

const turnItemBlobPrefix = "turnitem:"

func isCompactExemptMetaTool(it *sessionv1.TurnItem) bool {
	if it.GetKind() != sessionv1.TurnItemKind_TURN_ITEM_KIND_TOOL_CALL || it.GetCommand() != "" {
		return false
	}
	norm := strings.ToLower(strings.TrimSpace(it.GetToolName()))
	for _, pfx := range []string{"run ", "call ", "tool: ", "tool "} {
		if strings.HasPrefix(norm, pfx) {
			norm = strings.TrimSpace(strings.TrimPrefix(norm, pfx))
			break
		}
	}
	if idx := strings.LastIndex(norm, "__"); idx >= 0 {
		norm = norm[idx+2:]
	} else if idx := strings.LastIndexByte(norm, '/'); idx >= 0 {
		norm = norm[idx+1:]
	} else if idx := strings.LastIndexByte(norm, '.'); idx >= 0 {
		norm = norm[idx+1:]
	}
	for _, sfx := range []string{"update_focus", "update_steps", "todowrite", "todo_write", "update_plan"} {
		if norm == sfx || (strings.HasPrefix(norm, "mcp_") && strings.HasSuffix(norm, "_"+sfx)) {
			return true
		}
	}
	switch norm {
	case "todoread", "taskcreate", "taskupdate", "tasklist", "taskget":
		return true
	}
	return false
}

// CompactProjection returns a slimmed copy of proj that omits settled REASONING
// text and folded tool input/output/diff inline bodies, synthesizing virtual
// "turnitem:<session_id>:<item_id>:(in|out|diff)" blob keys so clients can
// fetch opened tool details on demand via DownloadBlob without mutating cached items.
func CompactProjection(proj *sessionv1.SessionProjection) *sessionv1.SessionProjection {
	if proj == nil || len(proj.Items) == 0 {
		return proj
	}
	sid := proj.GetSession().GetSessionId()
	activeRunID := proj.GetSession().GetActiveRunId()
	items := make([]*sessionv1.TurnItem, len(proj.Items))
	changed := false
	for i, it := range proj.Items {
		if it == nil {
			continue
		}
		switch it.Kind {
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_REASONING:
			if it.Text != "" && (!it.Streaming || activeRunID == "" || it.RunId != activeRunID) {
				cp := proto.Clone(it).(*sessionv1.TurnItem)
				cp.Text = ""
				items[i] = cp
				changed = true
				continue
			}
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_TOOL_CALL,
			sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION,
			sessionv1.TurnItemKind_TURN_ITEM_KIND_FILE_CHANGE:
			if isCompactExemptMetaTool(it) || sid == "" || it.ItemId == "" {
				break
			}
			hasIn := len(it.Input) > 0
			hasDiff := it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_FILE_CHANGE && len(it.Diff) > 0
			hasOut := it.Kind != sessionv1.TurnItemKind_TURN_ITEM_KIND_FILE_CHANGE && len(it.Output) > 0
			if hasIn || hasDiff || hasOut {
				cp := proto.Clone(it).(*sessionv1.TurnItem)
				if hasIn {
					if uint64(len(cp.Input)) > cp.InputSize {
						cp.InputSize = uint64(len(cp.Input))
					}
					cp.InputTruncated = true
					if cp.InputBlobSha256 == "" {
						cp.InputBlobSha256 = fmt.Sprintf("%s%s:%s:in", turnItemBlobPrefix, sid, cp.ItemId)
					}
					cp.Input = ""
				}
				if hasDiff {
					if uint64(len(cp.Diff)) > cp.OutputSize {
						cp.OutputSize = uint64(len(cp.Diff))
					}
					cp.OutputTruncated = true
					if cp.OutputBlobSha256 == "" {
						cp.OutputBlobSha256 = fmt.Sprintf("%s%s:%s:diff", turnItemBlobPrefix, sid, cp.ItemId)
					}
					cp.Diff = ""
				} else if hasOut {
					if uint64(len(cp.Output)) > cp.OutputSize {
						cp.OutputSize = uint64(len(cp.Output))
					}
					cp.OutputTruncated = true
					if cp.OutputBlobSha256 == "" {
						cp.OutputBlobSha256 = fmt.Sprintf("%s%s:%s:out", turnItemBlobPrefix, sid, cp.ItemId)
					}
					cp.Output = ""
				}
				items[i] = cp
				changed = true
				continue
			}
		}
		items[i] = it
	}
	if !changed {
		return proj
	}
	return &sessionv1.SessionProjection{
		Session:          proj.Session,
		Runs:             proj.Runs,
		Items:            items,
		Requests:         proj.Requests,
		Checkpoints:      proj.Checkpoints,
		ProviderSessions: proj.ProviderSessions,
		BackgroundTasks:  proj.BackgroundTasks,
		HasEarlierItems:  proj.HasEarlierItems,
	}
}

// PaginateProjection returns a shallow copy of proj sliced to at most itemLimit
// TurnItems (either the latest tail when beforeItemSeq == 0, or the page strictly
// before beforeItemSeq), snapping page starts to run boundaries when reasonable
// so turn headers stay stable across upward pagination.
func PaginateProjection(proj *sessionv1.SessionProjection, itemLimit uint32, beforeItemSeq uint64) (*sessionv1.SessionProjection, bool) {
	if proj == nil || itemLimit == 0 {
		return proj, proj.GetHasEarlierItems()
	}
	items := proj.GetItems()
	limit := int(itemLimit)
	if beforeItemSeq > 0 {
		end, _ := slices.BinarySearchFunc(items, beforeItemSeq, func(it *sessionv1.TurnItem, target uint64) int {
			return cmp.Compare(it.GetSeq(), target)
		})
		start := max(0, end-limit)
		if start > 0 && start < end {
			rid := items[start].GetRunId()
			for start > 0 && items[start-1].GetRunId() == rid && end-start < limit*2 {
				start--
			}
		}
		hasEarlier := start > 0 || proj.GetHasEarlierItems()
		return &sessionv1.SessionProjection{
			Session:          proj.Session,
			Runs:             proj.Runs,
			Items:            slices.Clone(items[start:end]),
			Requests:         proj.Requests,
			Checkpoints:      proj.Checkpoints,
			ProviderSessions: proj.ProviderSessions,
			BackgroundTasks:  proj.BackgroundTasks,
			HasEarlierItems:  hasEarlier,
		}, hasEarlier
	}
	if len(items) <= limit {
		return proj, proj.GetHasEarlierItems()
	}
	start := len(items) - limit
	if activeID := proj.GetSession().GetActiveRunId(); activeID != "" {
		for i := start - 1; i >= 0 && start-i < 256; i-- {
			if items[i].GetRunId() == activeID {
				start = i
			}
		}
	}
	if start > 0 {
		rid := items[start].GetRunId()
		for start > 0 && items[start-1].GetRunId() == rid && len(items)-start < limit*2 {
			start--
		}
	}
	if start == 0 {
		return proj, proj.GetHasEarlierItems()
	}
	return &sessionv1.SessionProjection{
		Session:          proj.Session,
		Runs:             proj.Runs,
		Items:            slices.Clone(items[start:]),
		Requests:         proj.Requests,
		Checkpoints:      proj.Checkpoints,
		ProviderSessions: proj.ProviderSessions,
		BackgroundTasks:  proj.BackgroundTasks,
		HasEarlierItems:  true,
	}, true
}

// ParseTurnItemBlobKey parses "turnitem:<session_id>:<item_id>:(in|out|diff)".
func ParseTurnItemBlobKey(key string) (sessionID, itemID, field string, ok bool) {
	rest, found := strings.CutPrefix(key, turnItemBlobPrefix)
	if !found {
		return "", "", "", false
	}
	sid, tail, found := strings.Cut(rest, ":")
	if !found || sid == "" {
		return "", "", "", false
	}
	last := strings.LastIndexByte(tail, ':')
	if last <= 0 {
		return "", "", "", false
	}
	itemID, field = tail[:last], tail[last+1:]
	if field != "in" && field != "out" && field != "diff" {
		return "", "", "", false
	}
	return sid, itemID, field, true
}

func (e *Engine) ReadTurnItemBlob(ctx context.Context, p *Principal, key string) (data []byte, name, mimeType string, err error) {
	sid, itemID, field, ok := ParseTurnItemBlobKey(key)
	if !ok {
		return nil, "", "", connect.NewError(connect.CodeNotFound, errors.New("blob not found"))
	}
	if _, err := e.GetSessionRecord(ctx, p, sid); err != nil {
		return nil, "", "", err
	}
	it, err := e.st.TurnItem(sid, itemID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, "", "", connect.NewError(connect.CodeNotFound, errors.New("blob not found"))
	}
	if err != nil {
		return nil, "", "", err
	}
	switch field {
	case "in":
		if it.InputBlobSha256 != "" && !strings.HasPrefix(it.InputBlobSha256, turnItemBlobPrefix) {
			if b, n, m, bErr := e.st.GetBlob(it.InputBlobSha256); bErr == nil {
				return b, n, m, nil
			}
		}
		return []byte(it.Input), "tool-input.txt", "text/plain; charset=utf-8", nil
	case "diff":
		if it.OutputBlobSha256 != "" && !strings.HasPrefix(it.OutputBlobSha256, turnItemBlobPrefix) {
			if b, n, m, bErr := e.st.GetBlob(it.OutputBlobSha256); bErr == nil {
				return b, n, m, nil
			}
		}
		return []byte(it.Diff), "tool-diff.patch", "text/plain; charset=utf-8", nil
	default:
		if it.OutputBlobSha256 != "" && !strings.HasPrefix(it.OutputBlobSha256, turnItemBlobPrefix) {
			if b, n, m, bErr := e.st.GetBlob(it.OutputBlobSha256); bErr == nil {
				return b, n, m, nil
			}
		}
		return []byte(it.Output), "tool-output.txt", "text/plain; charset=utf-8", nil
	}
}

// GetSessionRecord loads and authorizes only the Session metadata record without
// reading runs, turn items, checkpoints, or background tasks from SQLite.
func (e *Engine) GetSessionRecord(_ context.Context, p *Principal, sessionID string) (*sessionv1.Session, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	sess, err := e.st.Session(sessionID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if err != nil {
		return nil, err
	}
	if !p.canViewSession(sess) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}
	return sess, nil
}

// priorUnexecutedRuns returns prior runs after the latest provider-bound run
// whose prompt never reached any provider session (for example, runs that
// failed during workspace setup before attach).
func priorUnexecutedRuns(runs []*sessionv1.Run, curRun *sessionv1.Run) []*sessionv1.Run {
	if curRun == nil {
		return nil
	}
	var lastBoundOrdinal uint32
	for _, r := range runs {
		if r.RunId == curRun.RunId || r.Ordinal == 0 || r.Ordinal >= curRun.Ordinal {
			continue
		}
		if r.Status == sessionv1.RunStatus_RUN_STATUS_ROLLED_BACK || r.Status == sessionv1.RunStatus_RUN_STATUS_CANCELLED {
			continue
		}
		if r.ProviderSessionId != "" && r.Ordinal > lastBoundOrdinal {
			lastBoundOrdinal = r.Ordinal
		}
	}
	var out []*sessionv1.Run
	for _, pr := range runs {
		if pr.RunId == curRun.RunId || pr.ProviderSessionId != "" ||
			(strings.TrimSpace(pr.Prompt) == "" && len(pr.Quotes) == 0 && len(pr.Attachments) == 0) {
			continue
		}
		if pr.Ordinal <= lastBoundOrdinal || pr.Ordinal >= curRun.Ordinal {
			continue
		}
		if pr.Status == sessionv1.RunStatus_RUN_STATUS_FAILED ||
			// someone stopped it: what it was to run never runs (a restart keeps it)
			(pr.Status == sessionv1.RunStatus_RUN_STATUS_INTERRUPTED &&
				!strings.HasPrefix(pr.ErrorMessage, "steered by ") &&
				!strings.HasPrefix(pr.ErrorMessage, "interrupted by ")) {
			out = append(out, pr)
		}
	}
	return out
}

// formatBusyInPlaceError says its kind itself: a number in the path must not read as an HTTP status.
func formatBusyInPlaceError(s *sessionv1.Session, wsPath string, waitingInput bool) error {
	who := "a session"
	if title := strings.TrimSpace(s.GetTitle()); title != "" {
		who = fmt.Sprintf("session %q", title)
	}
	msg := fmt.Sprintf("%s is working in %s now; switch branches once it is done", who, wsPath)
	if waitingInput {
		msg = fmt.Sprintf("%s is waiting for input in %s now; finish or stop it before switching branches", who, wsPath)
	}
	return runtime.Fail(sessionv1.FailureKind_FAILURE_KIND_WORKSPACE, msg)
}

func (e *Engine) notifyInPlace() {
	e.inPlaceMu.Lock()
	e.notifyInPlaceLocked()
	e.inPlaceMu.Unlock()
}

func (e *Engine) notifyInPlaceLocked() {
	if e.inPlaceNotify != nil {
		close(e.inPlaceNotify)
	}
	e.inPlaceNotify = make(chan struct{})
}

// sessionsInPlaceOf are the sessions of projectID, and the in-place sessions of the project
// groups it is in, which work in its folder too (docs/project-groups.md §4.7).
func (e *Engine) sessionsInPlaceOf(projectID string) ([]*sessionv1.Session, error) {
	sessions, err := e.st.ListSessions(projectID, false, 0)
	if err != nil {
		return nil, err
	}
	wss, _ := e.st.Workspaces()
	for _, w := range wss {
		if !slices.Contains(w.Members, projectID) {
			continue
		}
		gs, err := e.st.ListSessions(w.ProjectID, false, 0)
		if err != nil {
			continue
		}
		for _, s := range gs {
			if inPlaceGroup(s) && slices.ContainsFunc(s.GetWorkspaceStrategy().GetMembers(), func(m *sessionv1.MemberWorktree) bool { return m.ProjectId == projectID }) {
				sessions = append(sessions, s)
			}
		}
	}
	return sessions, nil
}

// ActiveInPlaceMembers counts, for each project, the active in-place sessions of project
// groups it is in: they work in its own checkout, so they count as its too (§4.8.3).
// groupActive is the active sessions of each project, so groups with none are not looked at.
func (e *Engine) ActiveInPlaceMembers(groupActive map[string]uint32) map[string]uint32 {
	out := map[string]uint32{}
	wss, _ := e.st.Workspaces()
	for _, w := range wss {
		if len(w.Members) == 0 || w.Path == "" || groupActive[w.ProjectID] == 0 {
			continue
		}
		gs, err := e.st.ListSessions(w.ProjectID, false, 0)
		if err != nil {
			continue
		}
		for _, s := range gs {
			if !inPlaceGroup(s) {
				continue
			}
			switch s.GetStatus() {
			case sessionv1.SessionStatus_SESSION_STATUS_QUEUED, sessionv1.SessionStatus_SESSION_STATUS_PREPARING,
				sessionv1.SessionStatus_SESSION_STATUS_RUNNING, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT:
				for _, m := range s.GetWorkspaceStrategy().GetMembers() {
					out[m.ProjectId]++
				}
			}
		}
	}
	return out
}

func (e *Engine) busyInPlaceSession(projectID, except string) *sessionv1.Session {
	sessions, err := e.sessionsInPlaceOf(projectID)
	if err != nil {
		return &sessionv1.Session{}
	}
	for _, s := range sessions {
		if s.SessionId == except || s.GetWorkspaceStrategy().GetMode() != identityv1.Workspace_WORKSPACE_IN_PLACE {
			continue
		}
		switch s.GetStatus() {
		case sessionv1.SessionStatus_SESSION_STATUS_QUEUED:
			if s.GetQueueHeld() && s.GetActiveRunId() == "" {
				continue
			}
			return s
		case sessionv1.SessionStatus_SESSION_STATUS_PREPARING,
			sessionv1.SessionStatus_SESSION_STATUS_RUNNING,
			sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT:
			return s
		}
	}
	return nil
}

func (e *Engine) blockingInPlaceForSwitchLocked(projectID, except string, myTicket uint64) (blocker *sessionv1.Session, waitingInput bool) {
	sessions, err := e.sessionsInPlaceOf(projectID)
	if err != nil {
		return &sessionv1.Session{}, false
	}
	for _, s := range sessions {
		if s.SessionId == except || s.GetWorkspaceStrategy().GetMode() != identityv1.Workspace_WORKSPACE_IN_PLACE {
			continue
		}
		switch s.GetStatus() {
		case sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT:
			return s, true
		case sessionv1.SessionStatus_SESSION_STATUS_QUEUED:
			if s.GetQueueHeld() && s.GetActiveRunId() == "" {
				continue
			}
			if blocker == nil {
				blocker = s
			}
		case sessionv1.SessionStatus_SESSION_STATUS_PREPARING, sessionv1.SessionStatus_SESSION_STATUS_RUNNING:
			if otherTicket, ok := e.inPlaceSwitchTickets[s.SessionId]; ok && otherTicket > myTicket {
				continue
			}
			if blocker == nil {
				blocker = s
			}
		}
	}
	return blocker, false
}

func (e *Engine) waitAndSwitchInPlaceBranch(ctx context.Context, projectID, sessionID, wsPath string, step *sessionv1.WorkspaceStep) error {
	e.inPlaceMu.Lock()
	if e.inPlaceSwitchTickets == nil {
		e.inPlaceSwitchTickets = make(map[string]uint64)
	}
	if e.inPlaceNotify == nil {
		e.inPlaceNotify = make(chan struct{})
	}
	e.inPlaceNextTicket++
	myTicket := e.inPlaceNextTicket
	e.inPlaceSwitchTickets[sessionID] = myTicket
	e.inPlaceMu.Unlock()

	released := false
	releaseTicket := func() {
		if released {
			return
		}
		released = true
		e.inPlaceMu.Lock()
		delete(e.inPlaceSwitchTickets, sessionID)
		e.notifyInPlaceLocked()
		e.inPlaceMu.Unlock()
	}
	defer releaseTicket()

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		e.inPlaceMu.Lock()
		waitCh := e.inPlaceNotify
		blocker, waitingInput := e.blockingInPlaceForSwitchLocked(projectID, sessionID, myTicket)
		e.inPlaceMu.Unlock()

		if blocker == nil {
			cur := vcs.CurrentBranch(ctx, wsPath)
			if cur != "" {
				step.PreviousBranch = cur
			}
			if step.Branch != "" && cur != step.Branch {
				if err := e.vcs.SwitchBranch(ctx, wsPath, step.Branch); err != nil {
					return err
				}
			}
			releaseTicket()
			return nil
		}
		if waitingInput {
			return formatBusyInPlaceError(blocker, wsPath, true)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-e.bgCtx.Done():
			return e.bgCtx.Err()
		case <-waitCh:
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (e *Engine) ListSessions(_ context.Context, p *Principal, req *sessionv1.ListSessionsRequest) (*sessionv1.ListSessionsResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	var since time.Time
	if req.Since != nil {
		since = req.Since.AsTime()
	}
	var fetchLimit uint32
	if req.Limit > 0 && p.Actor.GetKind() == sessionv1.ActorKind_ACTOR_KIND_OWNER {
		fetchLimit = req.Limit + 1
	}
	all, err := e.st.QuerySessions(store.SessionFilter{
		ProjectID:       req.ProjectId,
		Status:          req.Status,
		Since:           since,
		IncludeArchived: req.IncludeArchived,
		Before:          req.Before,
		Limit:           fetchLimit,
	})
	if err != nil {
		return nil, err
	}
	var out []*sessionv1.Session
	for _, s := range all {
		if p.canViewSession(s) {
			out = append(out, s)
		}
	}
	var next *sessionv1.SessionCursor
	if req.Limit > 0 && uint32(len(out)) > req.Limit {
		out = out[:req.Limit]
		last := out[len(out)-1]
		next = &sessionv1.SessionCursor{
			UpdatedAt: last.UpdatedAt,
			SessionId: last.SessionId,
		}
	}
	if req.View == sessionv1.SessionView_SESSION_VIEW_BASIC {
		slim := make([]*sessionv1.Session, len(out))
		for i, s := range out {
			slim[i] = basicSessionCopy(s)
		}
		out = slim
	}
	e.annotatePendingMigrations(out)
	return &sessionv1.ListSessionsResponse{Sessions: out, Next: next}, nil
}

func (e *Engine) WatchSessions(ctx context.Context, p *Principal, includeArchived bool, send func(*sessionv1.WatchSessionsResponse) error) error {
	if p == nil {
		return connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if err := denyPersonPrincipal(p); err != nil {
		return err
	}
	sub := &shellSub{
		includeArchived: includeArchived,
		ch:              make(chan *sessionv1.WatchSessionsResponse, 64),
	}
	e.mu.Lock()
	e.shellSubs[sub] = struct{}{}
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.shellSubs, sub)
		e.mu.Unlock()
	}()

	initialRes, err := e.ListSessions(ctx, p, &sessionv1.ListSessionsRequest{IncludeArchived: includeArchived})
	if err != nil {
		return err
	}
	if err := send(&sessionv1.WatchSessionsResponse{Snapshot: true, Sessions: initialRes.Sessions}); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case msg := <-sub.ch:
			var visible []*sessionv1.Session
			for _, s := range msg.Sessions {
				if p.canViewSession(s) {
					visible = append(visible, s)
				}
			}
			if len(visible) == 0 && len(msg.DeletedSessionIds) == 0 {
				continue
			}
			if err := send(&sessionv1.WatchSessionsResponse{
				Sessions:          visible,
				DeletedSessionIds: msg.DeletedSessionIds,
			}); err != nil {
				return err
			}
		}
	}
}

func (e *Engine) SubscribeSession(ctx context.Context, p *Principal, sessionID string, afterSeq uint64, send func(*sessionv1.SessionEvent) error) error {
	if p == nil {
		return connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	sess, err := e.st.Session(sessionID)
	if errors.Is(err, store.ErrNotFound) {
		return connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	if err != nil {
		return err
	}
	if !p.canViewSession(sess) {
		return connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
	}

	sub := &sessionSub{
		actorID: p.Actor.GetId(),
		kind:    p.Actor.GetKind(),
		ch:      make(chan *sessionv1.SessionEvent, 256),
		lag:     make(chan struct{}, 1),
	}
	e.mu.Lock()
	if e.sessionSubs[sessionID] == nil {
		e.sessionSubs[sessionID] = map[*sessionSub]struct{}{}
	}
	e.sessionSubs[sessionID][sub] = struct{}{}
	live := e.liveItemsLocked(sessionID)
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.sessionSubs[sessionID], sub)
		e.mu.Unlock()
	}()

	// live is what ch's deltas go on from. An item the store has as ended
	// meanwhile is not sent as still being typed out.
	sendEvent := send
	send = func(ev *sessionv1.SessionEvent) error {
		if ev.Item != nil && !ev.Item.Streaming {
			delete(live, ev.Item.ItemId)
		}
		return sendEvent(ev)
	}
	sendLive := func() error {
		for _, it := range live {
			if err := send(&sessionv1.SessionEvent{SessionId: sessionID, Type: "item.updated", Item: it}); err != nil {
				return err
			}
		}
		live = nil
		return nil
	}

	history, err := e.st.EventsAfter(sessionID, afterSeq)
	if err != nil {
		return err
	}
	highWater := afterSeq
	emitRequestEvent := func(seq uint64, r *sessionv1.RuntimeRequest) error {
		evType := "request.resolved"
		if r.GetStatus() == sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING {
			evType = "request.created"
		}
		return send(&sessionv1.SessionEvent{
			Seq:       seq,
			SessionId: sessionID,
			Type:      evType,
			Request:   r,
		})
	}
	if len(history) == 0 {
		if cur, sErr := e.st.Session(sessionID); sErr == nil && cur != nil {
			curSeq := cur.GetProgress().GetLastEventSeq()
			if afterSeq < curSeq {
				// Catch-up events were compacted; replay settled state from Projection.
				if proj, pErr := e.st.Projection(sessionID); pErr == nil && proj != nil {
					for _, it := range proj.Items {
						if it.Seq > afterSeq {
							if err := send(&sessionv1.SessionEvent{
								Seq:       it.Seq,
								SessionId: sessionID,
								Type:      "item.updated",
								Item:      it,
							}); err != nil {
								return err
							}
						}
					}
					for _, req := range proj.Requests {
						if err := emitRequestEvent(curSeq, req); err != nil {
							return err
						}
					}
					for _, prop := range proj.Proposals {
						if err := send(&sessionv1.SessionEvent{
							Seq:       curSeq,
							SessionId: sessionID,
							Type:      "proposal.updated",
							Proposal:  prop,
						}); err != nil {
							return err
						}
					}
					for _, bt := range proj.BackgroundTasks {
						if err := send(&sessionv1.SessionEvent{
							Seq:            curSeq,
							SessionId:      sessionID,
							Type:           "background_task.updated",
							BackgroundTask: bt,
						}); err != nil {
							return err
						}
					}
					var latestRun *sessionv1.Run
					if len(proj.Runs) > 0 {
						latestRun = proj.Runs[len(proj.Runs)-1]
					}
					evType := "session.updated"
					if latestRun != nil {
						switch latestRun.Status {
						case sessionv1.RunStatus_RUN_STATUS_COMPLETED:
							evType = "run.completed"
						case sessionv1.RunStatus_RUN_STATUS_FAILED:
							evType = "run.failed"
						case sessionv1.RunStatus_RUN_STATUS_INTERRUPTED:
							evType = "run.interrupted"
						}
					}
					highWater = curSeq
					if err := send(&sessionv1.SessionEvent{
						Seq:       curSeq,
						SessionId: sessionID,
						Type:      evType,
						Session:   proj.Session,
						Run:       latestRun,
					}); err != nil {
						return err
					}
				}
			} else {
				// Confirm subscription readiness immediately in 1 RTT when the client is
				// already caught up at afterSeq so callers never need a synthetic timer.
				if curSeq > highWater {
					highWater = curSeq
				}
				if err := send(&sessionv1.SessionEvent{
					Seq:       curSeq,
					SessionId: sessionID,
					Type:      "session.subscribed",
					Session:   cur,
				}); err != nil {
					return err
				}
			}
		}
	} else if history[0].Seq > afterSeq+1 {
		firstEvSeq, hasFirst := e.st.FirstEventSeq(sessionID)
		compactedGap := (afterSeq > 0 && hasFirst && firstEvSeq > afterSeq) ||
			(afterSeq == 0 && history[0].Type != "session.created")
		if compactedGap {
			if proj, pErr := e.st.Projection(sessionID); pErr == nil && proj != nil {
				gapSeq := history[0].Seq - 1
				histReqs := map[string]bool{}
				histProps := map[string]bool{}
				histTasks := map[string]bool{}
				for _, ev := range history {
					if ev.Request != nil {
						histReqs[ev.Request.RequestId] = true
					}
					if ev.Proposal != nil {
						histProps[ev.Proposal.ProposalId] = true
					}
					if ev.BackgroundTask != nil {
						histTasks[ev.BackgroundTask.TaskId] = true
					}
				}
				for _, it := range proj.Items {
					if it.Seq > afterSeq && it.Seq < history[0].Seq {
						if err := send(&sessionv1.SessionEvent{
							Seq:       it.Seq,
							SessionId: sessionID,
							Type:      "item.updated",
							Item:      it,
						}); err != nil {
							return err
						}
					}
				}
				for _, req := range proj.Requests {
					if !histReqs[req.RequestId] {
						if err := emitRequestEvent(gapSeq, req); err != nil {
							return err
						}
					}
				}
				for _, prop := range proj.Proposals {
					if !histProps[prop.ProposalId] {
						if err := send(&sessionv1.SessionEvent{
							Seq:       gapSeq,
							SessionId: sessionID,
							Type:      "proposal.updated",
							Proposal:  prop,
						}); err != nil {
							return err
						}
					}
				}
				for _, bt := range proj.BackgroundTasks {
					if !histTasks[bt.TaskId] {
						if err := send(&sessionv1.SessionEvent{
							Seq:            gapSeq,
							SessionId:      sessionID,
							Type:           "background_task.updated",
							BackgroundTask: bt,
						}); err != nil {
							return err
						}
					}
				}
				highWater = gapSeq
			}
		}
	}
	for _, ev := range history {
		if ev.Seq > highWater {
			highWater = ev.Seq
			if err := send(ev); err != nil {
				return err
			}
		}
	}
	if err := sendLive(); err != nil {
		return err
	}

	checkStillAllowed := func() error {
		if p.LiveRoles == nil {
			return nil
		}
		cur, sErr := e.st.Session(sessionID)
		if errors.Is(sErr, store.ErrNotFound) {
			return connect.NewError(connect.CodeNotFound, errors.New("session not found"))
		}
		if sErr != nil {
			return sErr
		}
		if !p.canViewSession(cur) {
			return connect.NewError(connect.CodePermissionDenied, errors.New("permission denied"))
		}
		return nil
	}

	// catchUp sends, in order, the stored events this subscriber missed
	// while it was behind and its buffer was full, then the texts being
	// typed out.
	catchUp := func() error {
		if err := checkStillAllowed(); err != nil {
			return err
		}
		e.mu.Lock() // nothing is published between what is dropped here and live
		for {
			drained := true
			for {
				select {
				case <-sub.ch:
					drained = false
				default:
					goto chEmpty
				}
			}
		chEmpty:
			select {
			case <-sub.lag:
				drained = false
			default:
			}
			if drained {
				break
			}
		}
		live = e.liveItemsLocked(sessionID)
		e.mu.Unlock()
		missed, err := e.st.EventsAfter(sessionID, highWater)
		if err != nil {
			return err
		}
		for _, ev := range missed {
			if ev.Seq > highWater {
				if err := checkStillAllowed(); err != nil {
					return err
				}
				highWater = ev.Seq
				if err := send(ev); err != nil {
					return err
				}
			}
		}
		if highWater < sub.dropped.Load() {
			// Compacted meanwhile: end the stream; resubscribing from
			// highWater replays the session's current state.
			return connect.NewError(connect.CodeUnavailable, errors.New("subscriber fell behind; subscribe again"))
		}
		return sendLive()
	}

	var authTickC <-chan time.Time
	if p.LiveRoles != nil {
		authTicker := time.NewTicker(time.Second)
		defer authTicker.Stop()
		authTickC = authTicker.C
	}

	for {
		var shareCh <-chan struct{}
		if p.ShareChanged != nil {
			shareCh = p.ShareChanged()
		}
		if err := checkStillAllowed(); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-shareCh:
			if err := checkStillAllowed(); err != nil {
				return err
			}
		case <-authTickC:
			if err := checkStillAllowed(); err != nil {
				return err
			}
		case <-sub.lag:
			if err := catchUp(); err != nil {
				return err
			}
		case ev := <-sub.ch:
			if err := checkStillAllowed(); err != nil {
				return err
			}
			// A drop is signalled before any later event enters ch, so
			// checking here first never lets highWater or stale Seq=0 deltas
			// pass a dropped event.
			select {
			case <-sub.lag:
				if err := catchUp(); err != nil {
					return err
				}
				continue
			default:
			}
			if ev.Seq != 0 {
				if ev.Seq <= highWater {
					continue
				}
				highWater = ev.Seq
			}
			if err := send(ev); err != nil {
				return err
			}
		}
	}
}
