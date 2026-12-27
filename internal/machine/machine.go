// Package machine implements the execution-machine role of hermeshd: it pairs
// with the owner, keeps an outbound connection to the relay, terminates
// end-to-end tunnels and runs coding-agent sessions.
package machine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/flock"
	"github.com/hermeshai/hermesh/internal/herhost"
	"github.com/hermeshai/hermesh/internal/kernel"
	"github.com/hermeshai/hermesh/internal/kernel/vcs"
	"github.com/hermeshai/hermesh/internal/netproxy"
	"github.com/hermeshai/hermesh/internal/paths"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	screenhost "github.com/hermeshai/hermesh/internal/screen"
	"github.com/hermeshai/hermesh/internal/shellenv"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// Version is set at build time.
var Version = "0.1.0-dev"

type Config struct {
	DataDir      string
	WorktreesDir string
	Logger       *slog.Logger
	Discoverers  map[string]AgentDiscoverer
	Drivers      map[string]rt.Driver
	Limits       Limits
	HTTPClient   *http.Client
	// WorkspaceMode "none" disables git worktrees (benchmarking only).
	WorkspaceMode string
	// SelfErase: a machine on its own (not a trusted device's) stops with
	// ErrErased when its owner erased everything, to be erased (Erase).
	SelfErase bool
	// AllowUnpaired lets an embedded local machine (the desktop app's own
	// execution engine) run locally before it is paired with a relay/owner,
	// starting its mesh listeners and relay link once Install pairs it.
	AllowUnpaired bool
	// HerBin is the her program (docs/her-server.md), "" when this machine
	// has none; HerConsole is the folder of her's console.
	HerBin, HerConsole string
	// HerExtensionHost: while Her is on, the browsers here start her for the
	// Hermesh extension, which lends her the owner's own Chrome.
	HerExtensionHost bool
	// ScreenBin is the helper Computer Control shows this machine's screen
	// with (docs/computer-control.md, docs/computer-control-linux.md), ""
	// when it has none; ScreenArgs are passed to it (the tests' picture).
	ScreenBin  string
	ScreenArgs []string
	// NewHerLink makes Her's link to the mesh (internal/herlink, which is
	// above this package); nil: Her has no mesh tools.
	NewHerLink func(HerLinkConfig) HerLink
	// OnStateChanged, when set, notifies an in-process owner screen watcher
	// that machine agent or provider maintenance status changed.
	OnStateChanged func()
	// Updater manages self-updates of Hermesh on this machine; nil when
	// unavailable (e.g. unit tests without an updater).
	Updater Updater
	// MeshPeers, when set by an in-process Owner, lists all machines in the
	// owner's mesh with live clients for online remote machines, enabling
	// cross-machine read-only session inspection over sessionTools.
	MeshPeers func(ctx context.Context, targetMachine string) ([]ToolMachine, error)
	// CachedSession, when set by an in-process Owner, returns a locally cached
	// session projection when a remote machine is offline.
	CachedSession func(sessionID string) *sessionv1.SessionProjection
	// TestBeforeHer makes this machine act as a hermeshd from before Her
	// (before 0.1.5), for the end-to-end tests of an app newer than its
	// machine (docs/version-skew.md §6.7): its status carries no Her, and
	// Her's admin commands are unknown, answered as that version did.
	TestBeforeHer bool
	// TestRelayOnly opens no direct doors, so that a test which cuts the way
	// to the relay cuts the machine off.
	TestRelayOnly bool
}

type Machine struct {
	cfg       Config
	log       *slog.Logger
	st        *Store
	key       *identity.SoftwareKey
	keyPtr    atomic.Pointer[identity.SoftwareKey]
	machineID string
	idVal     atomic.Value // string: current machineID
	audit     *Audit
	sessions  *kernel.Engine

	maintenance providerManager

	changesOnce      sync.Once
	changeLog        *changeLog
	iconsOnce        sync.Once
	projectIcons     *projectIcons
	wsCache          workspaceCache
	autoReleaseEvery time.Duration
	testNotice       func(*sessionv1.Session, *sessionv1.SessionEvent)

	mu                sync.Mutex
	trust             *identity.Trust
	ownerID           string
	relayURL          string
	machineCert       *identityv1.Signed
	machineName       string
	revocations       *identityv1.RevocationList
	grants            []*identityv1.Grant                // the grants that cover this machine (grants.go)
	shares            map[string]*identityv1.Share       // the shares of its sessions the relay sent, verified (shares.go)
	sharesSigned      []*identityv1.Signed               // those shares as signed, to store
	visitors          map[string]*identity.Trust         // each visitor's own root chain, by their owner id (shares.go)
	shareSeen         map[string]int64                   // when the person of each share last had its session open
	shareCh           chan struct{}                      // closed and replaced when shares, revocations, or expiry change
	lastCollaborators map[[2]string]identityv1.ShareRole // last seen active collaborating [session, person] -> role
	validShareIDs     map[string]bool                    // last seen valid share IDs across held + tunnel shares
	health            []*machinev1.MachineProblem        // what keeps it from working (health.go)
	healthAt          time.Time                          // when it was read
	paused            bool
	infos             map[string]rt.Info       // what the last check of each coding agent found
	checked           time.Time                // when the last check of all of them ended
	checkingAll       int                      // number of full CheckAgents passes currently waiting
	pending           map[string]chan struct{} // per-agent channel closed when its check under way ends
	again             map[string]bool          // force-recheck requested while an agent's check was running
	defaults          map[string]*identityv1.AgentDefaults
	disabled          map[string]bool
	proxy             *netproxy.Manager
	proxyDraining     atomic.Bool
	readingShell      atomic.Bool // statusEnv reads the login shell behind
	limits            map[string]*machinev1.AgentLimits
	maxMode           identityv1.RuntimeMode
	maxModeSet        bool
	modelCache        map[string]cachedAgentModels
	moveFailed        []string // the moves of earlier data that failed at this start (sessions.go); read only after Open
	tunnels           map[*tunnel]struct{}
	connected         bool
	refused           bool       // the relay refused admission when last connecting
	erased            bool       // the owner's erase order came (SelfErase)
	goneSaid          bool       // the log said the owner is gone and how to pair again
	clientsMu         sync.Mutex // rememberClient
	adminSeen         map[string]time.Time
	// grantSeen caches the highest version of each grant recorded in the
	// store, so only first sight and upgrades touch the database.
	grantSeen  map[string]uint64
	statusKick chan struct{}
	meshWake   chan struct{}
	meshPaused bool // kMeshPaused; under mu
	meshCancel context.CancelFunc
	meshDone   chan struct{}
	lock       *flock.Lock
	// conn is the relay connection while there is one (notices go over it).
	conn    *transport.RelayConn
	notices notices
	deltas  deltaState
	// contacts caches the owner's inboxes, for the news it writes (news.go).
	contacts contactBook
	// lettersSeen are the messages delivered to sessions, or being
	// delivered, since it started, and when (letters.go): one the relay
	// hands over again is not delivered twice.
	lettersSeen     map[string]time.Time
	lettersPrunedAt time.Time
	// inboxWake tells the inbox's follower to try the messages it holds
	// again: the machine resumed.
	inboxWake chan struct{}
	// tools is the sessions' own tools socket (sessiontools.go).
	tools sessionTools
	// her runs her while Her is on (her.go); herOn is the owner's setting.
	her *herhost.Host
	// channels are the chat channels Her answers on (channels.go), once Run started them.
	channels *channelRuntime
	// screen shows this machine's screen to one of the owner's devices (screen.go).
	screen *screenhost.Host
	// iceServers are the relay's STUN and TURN servers, kept for it (screen.go).
	iceServers screenhost.Servers
	herOn      bool
	// herData: Her was on here once and her home is still there (HerStatus.data).
	herData bool
	// mesh is Her as one of the owner's agents (her_mesh.go).
	mesh herMesh
	// directPort is the ephemeral TCP port of serveDirect when listening.
	directPort atomic.Int32
	// directQUICPort is the ephemeral UDP port of serveDirectQUIC when listening.
	directQUICPort atomic.Int32
	quicMu         sync.Mutex
	quicCtx        context.Context
	quicPrimary    *transport.QUICEndpoint
	quicV6         map[string]*transport.QUICEndpoint
	directIPMu     sync.Mutex
	directIPs      directIPSnapshot
}

const (
	kOwnerID     = "owner_id"
	kRelayURL    = "relay_url"
	kRootChain   = "root_chain"
	kMachineCert = "machine_cert"
	kRevocations = "revocations"
	kPaused      = "paused"
	kName        = "name"
	kMaxMode     = "max_runtime_mode"
	// kMeshPaused: "1" while the device this machine belongs to is signed
	// out: no relay link and no listeners for others, all else runs.
	kMeshPaused = "mesh_paused"
)

func KeyPath(dataDir string) string { return filepath.Join(dataDir, "keys", "machine.key") }

// Open loads machine state from dataDir (creating the machine key if needed).
func Open(cfg Config) (*Machine, error) {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Discoverers == nil {
		cfg.Discoverers = defaultDiscoverers("")
	}
	if cfg.Limits == (Limits{}) {
		cfg.Limits = DefaultLimits()
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = http.DefaultClient
	}
	lock, err := flock.Acquire(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	st, err := OpenStore(filepath.Join(cfg.DataDir, "hermeshd.db"))
	if err != nil {
		lock.Release()
		return nil, err
	}
	key, err := identity.LoadOrCreateKey(KeyPath(cfg.DataDir))
	if err != nil {
		return nil, err
	}
	n := &Machine{cfg: cfg, log: cfg.Logger, st: st, key: key, lock: lock, inboxWake: make(chan struct{}, 1), machineID: identity.MachineID(identity.MarshalPublicKey(key.Public())),
		infos: map[string]rt.Info{}, defaults: map[string]*identityv1.AgentDefaults{}, disabled: map[string]bool{}, proxy: netproxy.NewManager(), tunnels: map[*tunnel]struct{}{}, adminSeen: map[string]time.Time{}, grantSeen: map[string]uint64{},
		shareCh: make(chan struct{}), lastCollaborators: map[[2]string]identityv1.ShareRole{}, validShareIDs: map[string]bool{},
		statusKick: make(chan struct{}, 1), meshWake: make(chan struct{}, 1), revocations: &identityv1.RevocationList{MinGrantVersions: map[string]uint64{}}}
	n.keyPtr.Store(key)
	n.idVal.Store(n.machineID)
	n.bindDiscovererProxy()
	n.her = herhost.New(herhost.Config{Bin: cfg.HerBin, ConsoleDir: cfg.HerConsole, Socket: paths.Her(cfg.DataDir), Env: n.workloadEnviron,
		Version: Version, Logger: n.log, ExtensionHost: cfg.HerExtensionHost, Notice: n.herNotice, Changed: n.herChanged, OnDefaultBotChanged: n.herDeltaChanged, Mesh: n.herMeshNow,
		Prompting: n.herPrompting})
	n.openHerMesh()
	n.screen = screenhost.NewHost(screenhost.HostConfig{Bin: cfg.ScreenBin, Args: cfg.ScreenArgs, Off: ScreenOffPath(cfg.DataDir), Log: n.log, Servers: n.screenServers, NoRelay: n.iceServers.Doubt})
	if n.audit, err = OpenAudit(filepath.Join(cfg.DataDir, "audit"), key); err != nil {
		return nil, err
	}
	if err := n.loadState(); err != nil {
		return nil, err
	}
	if err := n.openSessions(); err != nil {
		return nil, err
	}
	if err := n.openProviderManager(); err != nil {
		n.Close()
		return nil, err
	}
	if n.cfg.Updater != nil {
		n.cfg.Updater.Bind(
			n.Busy,
			func(ctx context.Context) {
				n.Local().InterruptActive(ctx)
			},
			func() {
				n.kickStatus()
				n.notifyStateChanged()
			},
			func(errMsg string) {
				n.machineUpdateNotice("machine_update_failed", errMsg)
			},
		)
	}
	return n, nil
}

func (n *Machine) loadState() error {
	n.loadDefaults()
	n.loadDisabled()
	n.loadNetworkProxy()
	n.loadLimits()
	on, _ := n.st.Get(kHer)
	n.herOn = string(on) == "1"
	n.herData = len(on) > 0 && n.herHomeExists()
	if name, _ := n.st.Get(kName); len(name) > 0 {
		n.machineName = string(name)
	} else if n.cfg.AllowUnpaired {
		def := SanitizeName(HostLabel(""))
		_ = n.st.Set(kName, []byte(def))
		n.machineName = def
	}
	paused, _ := n.st.Get(kMeshPaused)
	n.meshPaused = string(paused) == "1"
	owner, _ := n.st.Get(kOwnerID)
	relay, _ := n.st.Get(kRelayURL)
	n.ownerID, n.relayURL = string(owner), string(relay)
	if n.ownerID == "" {
		return nil
	}
	n.trust = identity.NewTrust(n.ownerID)
	rc := &identityv1.RootChain{}
	if ok, err := n.st.GetProto(kRootChain, rc); err != nil || !ok {
		return fmt.Errorf("stored root chain missing: %v", err)
	}
	if _, err := n.trust.AcceptRootChain(rc); err != nil {
		return fmt.Errorf("stored root chain: %w", err)
	}
	nc := &identityv1.Signed{}
	if ok, _ := n.st.GetProto(kMachineCert, nc); ok {
		if _, _, err := n.trust.VerifyMachineCert(nc); err == nil {
			n.machineCert = nc
		}
	}
	if name, _ := n.st.Get(kName); len(name) > 0 {
		n.machineName = string(name)
	}
	rev := &identityv1.RevocationList{}
	if ok, _ := n.st.GetProto(kRevocations, rev); ok {
		if rev.MinGrantVersions == nil {
			rev.MinGrantVersions = map[string]uint64{}
		}
		n.revocations = rev
	}
	p, _ := n.st.Get(kPaused)
	n.paused = string(p) == "1"
	n.loadGrants()
	n.loadShares()
	n.loadHerGrant()
	return nil
}

func (n *Machine) Close() error {
	n.icons().close()
	n.stopWorkspaceCache()
	n.stopProviderManager()
	n.screen.Stop()
	n.stopHerLink()
	n.tools.closePeer()
	n.stopChannels()
	n.her.Stop()
	if n.sessions != nil {
		_ = n.sessions.Close()
	}
	if n.proxy != nil {
		n.proxy.Close()
	}
	err := n.st.Close()
	n.audit.Close()
	n.lock.Release()
	return err
}

func (n *Machine) MachineID() string {
	if v, _ := n.idVal.Load().(string); v != "" {
		return v
	}
	return n.machineID
}

func (n *Machine) currentKey() *identity.SoftwareKey {
	if k := n.keyPtr.Load(); k != nil {
		return k
	}
	return n.key
}

func (n *Machine) currentTrust() *identity.Trust {
	n.mu.Lock()
	t := n.trust
	n.mu.Unlock()
	return t
}

func (n *Machine) wakeMesh() {
	select {
	case n.meshWake <- struct{}{}:
	default:
	}
}

// SetSelfErase toggles whether a relay erase order makes Run exit with ErrErased.
func (n *Machine) SetSelfErase(v bool) {
	n.mu.Lock()
	n.cfg.SelfErase = v
	n.mu.Unlock()
}

// MaxNameBytes is the longest a machine name may be, in UTF-8 bytes
// (matching agent labels and relay pairing labels).
const MaxNameBytes = 64

func collapseName(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
}

func truncateUTF8(s string, max int) string {
	for len(s) > max {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return strings.TrimSpace(s)
}

// SanitizeName turns s into a valid machine name ("machine" if empty).
func SanitizeName(s string) string {
	if s = CleanName(s); s == "" {
		s = "machine"
	}
	return s
}

// CleanName normalizes s into a valid machine name: collapses whitespace and
// control characters, removes '/' (the separator in machine/project addresses),
// and truncates to MaxNameBytes without splitting UTF-8 runes. Returns "" when
// nothing is left.
func CleanName(s string) string {
	s = collapseName(s)
	if strings.ContainsRune(s, '/') {
		s = strings.Trim(s, "/ ")
		s = strings.ReplaceAll(s, "/", "-")
		s = collapseName(s)
	}
	return truncateUTF8(s, MaxNameBytes)
}

// ValidateName checks a user-chosen machine name: non-empty, no '/', and at
// most MaxNameBytes UTF-8 bytes (after collapsing whitespace and control
// characters).
func ValidateName(s string) (string, error) {
	s = collapseName(s)
	if s == "" {
		return "", errors.New("machine name cannot be empty")
	}
	if strings.ContainsRune(s, '/') {
		return "", errors.New("machine name cannot contain /")
	}
	if len(s) > MaxNameBytes {
		return "", fmt.Errorf("machine name is at most %d bytes", MaxNameBytes)
	}
	return s, nil
}

// SetName sets the machine's name, a setting: the name it reports and
// presents to agents on their end-to-end connections. An agent holds the
// machine to the name it presented when the connection was made, so the
// agents' connections made under another name are closed: one kept from
// command to command (the MCP gateway's, the CLI link's) would go on saying
// the old name, and the agent refuse the machine under its new one.
// maxRuntimeMode is the broadest permission mode the machine's threads may
// run in (SetMaxRuntimeMode); UNSPECIFIED: no limit of its own.
func (n *Machine) readMaxRuntimeMode() identityv1.RuntimeMode {
	b, _ := n.st.Get(kMaxMode)
	if len(b) == 0 {
		return identityv1.RuntimeMode_RUNTIME_MODE_UNSPECIFIED
	}
	v, _ := strconv.Atoi(string(b))
	return identityv1.RuntimeMode(v)
}

func (n *Machine) maxRuntimeMode() identityv1.RuntimeMode {
	n.mu.Lock()
	if n.maxModeSet {
		m := n.maxMode
		n.mu.Unlock()
		return m
	}
	n.mu.Unlock()
	m := n.readMaxRuntimeMode()
	n.mu.Lock()
	if !n.maxModeSet {
		n.maxMode = m
		n.maxModeSet = true
	} else {
		m = n.maxMode
	}
	n.mu.Unlock()
	return m
}

// setMaxRuntimeMode keeps the machine's ceiling and applies it to the threads
// from their next launch or message on.
func (n *Machine) setMaxRuntimeMode(m identityv1.RuntimeMode) error {
	if _, ok := identityv1.RuntimeMode_name[int32(m)]; !ok {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unknown permission mode %d", m))
	}
	if err := n.st.Set(kMaxMode, []byte(strconv.Itoa(int(m)))); err != nil {
		return err
	}
	n.mu.Lock()
	n.maxMode = m
	n.maxModeSet = true
	n.mu.Unlock()
	if n.sessions != nil {
		n.sessions.SetMachineMaxMode(m)
	}
	return nil
}

func (n *Machine) SetName(name string) error {
	name = SanitizeName(name)
	if err := n.st.Set(kName, []byte(name)); err != nil {
		return err
	}
	n.mu.Lock()
	renamed := n.machineName != name
	n.machineName = name
	var close []*tunnel
	if renamed {
		for t := range n.tunnels {
			if t.principal.Kind == PrincipalClient {
				close = append(close, t)
			}
		}
	}
	n.mu.Unlock()
	for _, t := range close {
		t.conn.Close()
	}
	return nil
}

// OwnerID is the owner this machine is paired with ("" if none).
func (n *Machine) OwnerID() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.ownerID
}

func (n *Machine) Paired() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.machineCert != nil
}

func (n *Machine) Name() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.machineName
}

func (n *Machine) isPaused() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.paused
}

func (n *Machine) Connected() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.connected
}

// setAgentInfo records the latest discovery result for name, invalidates any
// cached provider catalog snapshot, and wakes watchers.
func (n *Machine) setAgentInfo(name string, info rt.Info) {
	n.noteAsked(name, info)
	n.mu.Lock()
	n.infos[name] = info
	n.mu.Unlock()
	if n.sessions != nil {
		n.sessions.Catalog().Invalidate(name)
	}
	n.notifyStateChanged()
}

// notifyStateChanged wakes MachineService.Watch and any in-process owner screen
// watcher without sending a relay ReportStatus ping.
func (n *Machine) notifyStateChanged() {
	n.changes().kick()
	if n.cfg.OnStateChanged != nil {
		n.cfg.OnStateChanged()
	}
}

// providerInfo is what the last check found of a coding agent; one it found
// missing, or never checked, is checked again now.
func (n *Machine) providerInfo(name string) rt.Info {
	n.mu.Lock()
	i, ok := n.infos[name]
	p := n.cfg.Discoverers[name]
	n.mu.Unlock()
	if (ok && i.Available) || p == nil {
		return i
	}
	i = p.Discover(context.Background())
	n.setAgentInfo(name, i)
	return i
}

// sessionProviderInfo is providerInfo for starting a session: an agent whose
// last check saw it signed out is also checked again now, so signing in right
// before sending a prompt works without waiting for a UI recheck.
func (n *Machine) sessionProviderInfo(name string) rt.Info {
	n.mu.Lock()
	i, ok := n.infos[name]
	p := n.cfg.Discoverers[name]
	n.mu.Unlock()
	if (ok && i.Available && i.LoggedIn) || p == nil {
		return i
	}
	i = p.Discover(context.Background())
	n.setAgentInfo(name, i)
	return i
}

func (n *Machine) kickStatus() {
	select {
	case n.statusKick <- struct{}{}:
	default:
	}
}

func (n *Machine) credentials() *identityv1.Credentials {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.trust == nil || n.machineCert == nil {
		return &identityv1.Credentials{MachineName: n.machineName}
	}
	return &identityv1.Credentials{RootChain: n.trust.RootChain(), MachineName: n.machineName, Subject: &identityv1.Credentials_MachineCert{MachineCert: n.machineCert}}
}

// The coding agents are checked (installed, version, logged in, and the
// account's rate limits where the agent answers them: each CLI is run) only
// when something needs to know: the app showing them, an agent
// asking where it can work, a session about to start. Nothing checks them
// in the background.

// AgentsFresh is how long a check stands for agents asking where they can
// work; past it, they wait for a new one.
const AgentsFresh = 5 * time.Minute

// AgentsOnce, as CheckAgents' maxAge: check only if no check has run yet.
const AgentsOnce = time.Duration(math.MaxInt64)

// CheckAgents checks every coding agent unless (!force) a check is under way or
// the last one ended within maxAge. When force is true, idle agents start a
// fresh check immediately instead of waiting on another slow CLI's in-flight
// probe, and any agent already being checked runs one follow-up pass once its
// current probe finishes. Each agent shows in Status as soon as its check ends.
func (n *Machine) CheckAgents(force bool, maxAge time.Duration) <-chan struct{} {
	n.mu.Lock()
	if !force {
		if n.checkingAll > 0 && len(n.pending) > 0 {
			wait := make([]<-chan struct{}, 0, len(n.pending))
			for _, ch := range n.pending {
				wait = append(wait, ch)
			}
			n.mu.Unlock()
			done := make(chan struct{})
			go func() {
				for _, ch := range wait {
					<-ch
				}
				close(done)
			}()
			return done
		}
		if !n.checked.IsZero() && time.Since(n.checked) < maxAge {
			n.mu.Unlock()
			done := make(chan struct{})
			close(done)
			return done
		}
	}
	if n.pending == nil {
		n.pending = map[string]chan struct{}{}
	}
	if n.again == nil {
		n.again = map[string]bool{}
	}
	type job struct {
		name string
		p    AgentDiscoverer
		ch   chan struct{}
	}
	var start []job
	wait := make([]<-chan struct{}, 0, len(n.cfg.Discoverers))
	for name, p := range n.cfg.Discoverers {
		if ch := n.pending[name]; ch != nil {
			if force {
				n.again[name] = true
			}
			wait = append(wait, ch)
			continue
		}
		ch := make(chan struct{})
		n.pending[name] = ch
		start = append(start, job{name: name, p: p, ch: ch})
		wait = append(wait, ch)
	}
	if len(wait) > 0 {
		n.checkingAll++
	}
	n.mu.Unlock()

	if force {
		shellenv.Reset()
		for _, p := range n.cfg.Discoverers {
			if rc, ok := p.(interface{ ResetCache() }); ok {
				rc.ResetCache()
			}
		}
	}

	for _, j := range start {
		go n.runAgentCheck(j.name, j.p, j.ch, true)
	}

	done := make(chan struct{})
	if len(wait) == 0 {
		n.mu.Lock()
		n.checked = time.Now()
		sess := n.sessions
		n.mu.Unlock()
		if sess != nil {
			sess.InvalidateCatalog()
		}
		close(done)
		return done
	}
	go func() {
		for _, ch := range wait {
			<-ch
		}
		n.mu.Lock()
		n.checkingAll--
		n.checked = time.Now()
		sess := n.sessions
		n.mu.Unlock()
		if sess != nil {
			sess.InvalidateCatalog()
		}
		close(done)
	}()
	return done
}

func (n *Machine) runAgentCheck(name string, p AgentDiscoverer, ch chan struct{}, updateChecked bool) {
	for {
		info := p.Discover(context.Background())
		n.setAgentInfo(name, info)
		n.mu.Lock()
		if !n.again[name] {
			delete(n.pending, name)
			allDone := len(n.pending) == 0
			short := info.Problem == rt.ProblemNoProcesses
			shellHealth := false
			if allDone {
				if updateChecked {
					n.checked = time.Now()
				}
				for _, i := range n.infos {
					short = short || i.Problem == rt.ProblemNoProcesses
				}
				shellHealth = shellenv.LastProblem() != "" || hasProblem(n.health, machinev1.MachineProblemKind_MACHINE_PROBLEM_KIND_SHELL_PATH)
			}
			close(ch)
			n.mu.Unlock()
			n.notifyStateChanged()
			if short || shellHealth {
				n.refreshHealth()
			}
			if n.her != nil {
				n.her.MeshChanged()
			}
			return
		}
		delete(n.again, name)
		n.mu.Unlock()
		if rc, ok := p.(interface{ ResetCache() }); ok {
			rc.ResetCache()
		}
	}
}

// checkAgent starts or joins a forced discovery pass for one agent through the
// same pending/again coordination and cache-reset path as CheckAgents. Returns
// nil when the agent has no discoverer or is disabled.
func (n *Machine) checkAgent(name string) <-chan struct{} {
	n.mu.Lock()
	p := n.cfg.Discoverers[name]
	disabled := n.disabled[name]
	if p == nil || disabled {
		n.mu.Unlock()
		return nil
	}
	if n.pending == nil {
		n.pending = map[string]chan struct{}{}
	}
	if n.again == nil {
		n.again = map[string]bool{}
	}
	if ch := n.pending[name]; ch != nil {
		n.again[name] = true
		n.mu.Unlock()
		if rc, ok := p.(interface{ ResetCache() }); ok {
			rc.ResetCache()
		}
		return ch
	}
	ch := make(chan struct{})
	n.pending[name] = ch
	n.mu.Unlock()

	if rc, ok := p.(interface{ ResetCache() }); ok {
		rc.ResetCache()
	}
	go n.runAgentCheck(name, p, ch, false)
	return ch
}

// refreshAgent forces one agent check through the unified checkAgent pipeline
// and waits until it finishes or ctx is cancelled. A cancelled ctx never starts
// a probe or overwrites n.infos with an unavailable result.
func (n *Machine) refreshAgent(ctx context.Context, name string) {
	if ctx.Err() != nil {
		return
	}
	ch := n.checkAgent(name)
	if ch == nil {
		return
	}
	select {
	case <-ch:
	case <-ctx.Done():
	}
}

// CheckLimits refreshes coding agents and also asks any LimitsReader for its
// account's rate limits. It is called only when the owner opens the Limits view.
func (n *Machine) CheckLimits() <-chan struct{} {
	checkDone := n.CheckAgents(true, 0)
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for name, p := range n.cfg.Discoverers {
			if n.isAgentDisabled(name) {
				continue
			}
			lr, ok := p.(LimitsReader)
			if !ok {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				n.mu.Lock()
				info, known := n.infos[name]
				n.mu.Unlock()
				if !known || !info.Available || !info.LoggedIn {
					<-checkDone
					n.mu.Lock()
					info = n.infos[name]
					n.mu.Unlock()
					if !info.Available || !info.LoggedIn {
						return
					}
				}
				if lim := lr.ReadLimits(context.Background()); lim != nil {
					n.noteLimits(name, *lim)
				}
			}()
		}
		<-checkDone
		wg.Wait()
	}()
	return done
}

// Discover checks every coding agent now and returns what it found.
func (n *Machine) Discover(ctx context.Context) map[string]rt.Info {
	select {
	case <-n.CheckAgents(true, 0):
	case <-ctx.Done():
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return maps.Clone(n.infos)
}

// statusEnv is the environment Status finds the system's proxy in. Every
// screen waits for the status before it shows anything, so it doesn't wait
// for the login shell, which may be slow or stuck: that is read behind, and
// the screens are told once it was.
func (n *Machine) statusEnv() []string {
	env, ready := shellenv.Cached()
	if !ready && n.readingShell.CompareAndSwap(false, true) {
		go func() {
			shellenv.Path()
			n.readingShell.Store(false)
			if _, ready := shellenv.Cached(); ready {
				n.notifyStateChanged()
			}
		}()
	}
	return env
}

func (n *Machine) Status() *machinev1.MachineStatus {
	n.freshHealth()
	maxMode := n.maxRuntimeMode()
	var envProxy *machinev1.NetworkProxyStatus
	if !n.cfg.TestBeforeHer && n.proxy != nil {
		envProxy = n.proxy.EnvStatus(n.statusEnv())
	}
	n.mu.Lock()
	deviceKind, deviceModel := hostDevice()
	st := &machinev1.MachineStatus{Name: n.machineName, ProtocolVersion: transport.ProtocolVersion, Platform: runtime.GOOS + "/" + runtime.GOARCH,
		MaxSessions: uint32(n.cfg.Limits.MaxConcurrent), Paused: n.paused, Version: Version,
		MaxRuntimeMode: maxMode, DeviceKind: deviceKind, DeviceModel: deviceModel, NetworkProxy: envProxy}
	for _, name := range append(AgentNames(), "fake") {
		// Claude Code and Codex are always listed; other agents when found
		// (working or not), when their app lacks the CLI, or while their
		// first check is under way. Keep a missing provider visible when
		// the owner has configured its session defaults, proxy exception, or disabled it on this machine.
		i, ok := n.infos[name]
		d := n.defaults[name]
		disabled := n.disabled[name]
		checking := n.pending[name] != nil
		var agentProxy *machinev1.NetworkProxyStatus
		if !n.cfg.TestBeforeHer && n.proxy != nil {
			agentProxy = n.proxy.AgentStatus(name)
		}
		hasProxy := agentProxy != nil
		configured := d.GetModel() != "" || d.GetEffort() != "" || d.GetSpeed() != 0 || hasProxy
		if (ok && (i.Available || i.Problem != rt.ProblemNotFound || name == "claude" || name == "codex" || configured || disabled)) || (!ok && (checking || disabled || hasProxy)) {
			var lim *machinev1.AgentLimits
			if !disabled {
				lim = n.limits[name]
			}
			a := &machinev1.AgentStatus{Name: name, Available: i.Available, Version: i.Version,
				LoggedIn: i.LoggedIn, Detail: i.Detail, Checking: checking, Problem: machinev1.AgentProblem(i.Problem), Binary: i.Binary, Limits: lim, Disabled: disabled, NetworkProxy: agentProxy}
			n.agentModels(a, i)
			st.Agents = append(st.Agents, a)
		}
	}
	st.Problems = n.health
	n.mu.Unlock()
	if n.sessions != nil {
		sum := n.sessions.SessionSummary()
		st.RunningSessions = uint32(sum.Running)
		st.Sessions = sum.Counts
	} else {
		st.Sessions = map[string]uint32{}
	}
	if !n.cfg.TestBeforeHer {
		st.Her = n.herStatus()
	}
	st.Screen = n.screenStatus()
	st.DirectAddrs, st.DirectQuicAddrs = n.directStatusAddrs()
	st.Methods = adminMethods()
	// What a hermeshd from before Her (TestBeforeHer) can't do, it doesn't say: quotes came after.
	if !n.cfg.TestBeforeHer {
		st.Abilities = []string{"session_quotes", "side_chat", "network_proxy", "machine_update", "session_migration", "project_groups", "project_group_root", "project_group_subset", "project_group_in_place", "outside_files_checked", identity.UnicodeProjectNames}
		if vcs.HasGit() {
			st.Abilities = append(st.Abilities, "git")
		}
		if n.cfg.Updater != nil {
			st.Update = n.cfg.Updater.Status()
		}
	}
	if free, _, ok := diskSpaceNearest(n.worktreeRoot()); ok {
		st.DiskFreeBytes = free
	} else if free, _, ok := diskSpaceNearest(n.cfg.DataDir); ok {
		st.DiskFreeBytes = free
	}
	n.providerStatus(st)
	if !n.cfg.TestBeforeHer {
		st.StorageCleanup = n.StorageCleanupStatus()
	}
	return st
}

// Run serves until ctx is done.
func (n *Machine) Run(ctx context.Context) error {
	if !n.Paired() && !n.cfg.AllowUnpaired {
		return errors.New("this machine is not paired yet; run `hermeshd pair <connection address>`")
	}
	go n.Janitor(ctx)
	go n.CountWork(ctx)
	go n.icons().checkAll(true)
	go n.serveSessionTools(ctx)
	go n.serveControl(ctx)
	n.ensureLocalHerGrant()
	n.startHer()
	n.startChannels()
	n.log.Info("hermeshd machine running", "machine", n.MachineID(), "name", n.Name(), "paired", n.Paired(), "relay", n.RelayURL())
	for {
		if n.Paired() {
			n.startMeshIfNeeded(ctx)
		}
		n.mu.Lock()
		erased := n.erased
		done := n.meshDone
		n.mu.Unlock()
		if erased {
			n.stopMesh()
			return ErrErased
		}
		select {
		case <-ctx.Done():
			n.stopMesh()
			return nil
		case <-n.meshWake:
		case <-done:
		}
	}
}

func (n *Machine) startMeshIfNeeded(parent context.Context) {
	n.mu.Lock()
	if n.machineCert == nil || n.meshPaused || n.meshCancel != nil || parent.Err() != nil {
		n.mu.Unlock()
		return
	}
	mctx, mcancel := context.WithCancel(parent)
	done := make(chan struct{})
	n.meshCancel, n.meshDone = mcancel, done
	n.mu.Unlock()

	var wg sync.WaitGroup
	wg.Go(func() { n.serveLocal(mctx) })
	if !n.cfg.TestRelayOnly {
		wg.Go(func() { n.serveDirect(mctx) })
		wg.Go(func() { n.serveDirectQUIC(mctx) })
	}
	wg.Go(func() {
		n.runLink(mctx)
		mcancel()
	})
	go func() {
		wg.Wait()
		n.mu.Lock()
		if n.meshDone == done {
			n.meshCancel, n.meshDone = nil, nil
		}
		n.mu.Unlock()
		close(done)
		n.wakeMesh()
	}()
}

// SetMeshPaused stops (or starts again) the relay link and the listeners
// for other devices and agents, keeping the machine's cert, its grants, its
// sessions and Her running: its device signed out (docs/cold-start-tech.md
// §2.1). It lasts across restarts.
func (n *Machine) SetMeshPaused(paused bool) error {
	v := []byte{}
	if paused {
		v = []byte("1")
	}
	if err := n.st.Set(kMeshPaused, v); err != nil {
		return err
	}
	n.mu.Lock()
	n.meshPaused = paused
	n.mu.Unlock()
	if paused {
		n.stopMesh()
	} else {
		n.wakeMesh()
	}
	n.kickStatus()
	return nil
}

// MeshPaused reports SetMeshPaused.
func (n *Machine) MeshPaused() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.meshPaused
}

// StopMesh disconnects the relay link and mesh listeners without stopping
// local sessions or Her.
func (n *Machine) StopMesh() {
	n.mu.Lock()
	n.machineCert = nil
	n.mu.Unlock()
	n.stopMesh()
}

func (n *Machine) stopMesh() {
	n.mu.Lock()
	mcancel, done := n.meshCancel, n.meshDone
	n.meshCancel, n.meshDone = nil, nil
	var closeTunnels []*tunnel
	for t := range n.tunnels {
		closeTunnels = append(closeTunnels, t)
	}
	n.connected = false
	n.mu.Unlock()
	for _, t := range closeTunnels {
		_ = t.conn.Close()
	}
	if mcancel != nil {
		mcancel()
	}
	if done != nil {
		<-done
	}
}

// applyRevocations merges r (which can only reduce permissions), closes
// affected tunnels and cancels sessions of revoked agents.
func (n *Machine) applyRevocations(r *identityv1.RevocationList) {
	if r == nil {
		return
	}
	n.mu.Lock()
	cur := proto.Clone(n.revocations).(*identityv1.RevocationList)
	before := proto.Clone(cur).(*identityv1.RevocationList)
	mergeRevocations(cur, r)
	if proto.Equal(cur, before) {
		n.mu.Unlock()
		return
	}
	wasCollaborating := n.collaboratingLocked()
	for k, v := range n.lastCollaborators {
		if v > wasCollaborating[k] {
			wasCollaborating[k] = v
		}
	}
	n.revocations = cur
	stopped := n.roleChangesLocked(wasCollaborating)
	n.lastCollaborators = n.collaboratingLocked()
	n.validShareIDs = n.validSharesLocked()
	n.notifySharesChangedLocked()
	var close []*tunnel
	for t := range n.tunnels {
		if t.principal.Kind == PrincipalClient && n.grantProblemLocked(t.principal.Grant) != nil {
			close = append(close, t)
		}
		if t.principal.Kind == PrincipalVisitor && n.shareProblemLocked(t.principal.Share) != nil && n.newerHeldLocked(t.principal.Share) == nil {
			close = append(close, t)
		}
	}
	n.mu.Unlock()
	n.st.SetProto(kRevocations, cur)
	for _, t := range close {
		t.conn.Close()
	}
	n.endPersonWork(stopped)
	for _, id := range r.RevokedGrantIds {
		for _, c := range n.clientsForGrant(id) {
			if n.sessions != nil {
				n.sessions.InterruptByClient(context.Background(), c)
			}
		}
	}
	n.checkHerGrant()
	n.audit.Log(AuditRecord{Kind: "revocations", Detail: fmt.Sprintf("grants=%v machines=%v min=%v shares=%v min_shares=%v", cur.RevokedGrantIds, cur.RevokedMachineIds, cur.MinGrantVersions, cur.RevokedShareIds, cur.MinShareVersions)})
	n.changes().kick()
}

func (n *Machine) clientsForGrant(grantID string) []string {
	if n.sessions == nil {
		return nil
	}
	all, err := n.sessions.ListAllSessions(true)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, s := range all {
		if s.GetActor().GetGrantId() != grantID {
			continue
		}
		cid := s.CreatedBy
		if cid == "" {
			cid = s.GetActor().GetId()
		}
		if cid != "" && !seen[cid] {
			seen[cid] = true
			out = append(out, cid)
		}
	}
	return out
}

func mergeRevocations(cur, in *identityv1.RevocationList) {
	add := func(dst *[]string, ids []string) {
		for _, id := range ids {
			found := false
			for _, x := range *dst {
				if x == id {
					found = true
					break
				}
			}
			if !found {
				*dst = append(*dst, id)
			}
		}
	}
	add(&cur.RevokedGrantIds, in.RevokedGrantIds)
	add(&cur.RevokedMachineIds, in.RevokedMachineIds)
	if cur.MinGrantVersions == nil {
		cur.MinGrantVersions = map[string]uint64{}
	}
	for k, v := range in.MinGrantVersions {
		if v > cur.MinGrantVersions[k] {
			cur.MinGrantVersions[k] = v
		}
	}
	add(&cur.RevokedShareIds, in.RevokedShareIds)
	for k, v := range in.MinShareVersions {
		if cur.MinShareVersions == nil {
			cur.MinShareVersions = map[string]uint64{}
		}
		if v > cur.MinShareVersions[k] {
			cur.MinShareVersions[k] = v
		}
	}
}

// grantProblemLocked reports why a grant may not be used now.
func (n *Machine) grantProblemLocked(g *identityv1.Grant) error {
	for _, id := range n.revocations.RevokedGrantIds {
		if id == g.GrantId {
			return errors.New("grant revoked")
		}
	}
	if g.Version < n.revocations.MinGrantVersions[g.GrantId] {
		return errors.New("grant superseded by a newer version")
	}
	if g.ExpiresAt != nil && time.Now().After(g.ExpiresAt.AsTime().Add(identity.ClockSkew)) {
		return errors.New("grant expired")
	}
	if !identity.Allows(g.MachineIds, n.MachineID()) {
		return errors.New("grant does not cover this machine")
	}
	// The owner turned MCP connections off (docs/connect-methods.md §2): a
	// grant for a key a server holds is refused, whichever device signed it.
	if g.Custodian != "" && n.trust != nil && n.trust.Root().GetCustodialPolicy() == identityv1.CustodialPolicy_CUSTODIAL_POLICY_DENIED {
		return errors.New("the owner has MCP connections turned off")
	}
	return nil
}

func (n *Machine) checkGrant(g *identityv1.Grant) error {
	n.mu.Lock()
	maxSeen, ok := n.grantSeen[g.GrantId]
	n.mu.Unlock()
	if !ok || g.Version > maxSeen {
		stored, err := n.st.SeeGrantVersion(g.GrantId, g.Version)
		if err != nil {
			return err
		}
		n.mu.Lock()
		if cur, ok := n.grantSeen[g.GrantId]; !ok || stored > cur {
			n.grantSeen[g.GrantId] = stored
		}
		maxSeen = n.grantSeen[g.GrantId]
		n.mu.Unlock()
	}
	if g.Version < maxSeen {
		return errors.New("a newer version of this grant exists")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.grantProblemLocked(g)
}

func (n *Machine) RelayURL() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.relayURL
}

func (n *Machine) Projects() ([]Project, error) { return n.st.Projects() }

func (n *Machine) VerifyAudit() (int, error) {
	return VerifyAudit(filepath.Join(n.cfg.DataDir, "audit"), append([]identity.Signer{n.currentKey()}, retiredKeys(n.cfg.DataDir)...)...)
}
