// Package owner implements the owner role of the hermeshd bundled with
// Hermesh.app, on each of the owner's trusted devices: onboarding, devices
// joining and leaving, pairing approval, grants, revocation, machine
// administration and cross-machine session views. Anything that adds
// permissions is signed by this device's root key, held by the app.
package owner

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/oklog/ulid/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1/relayv1connect"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/connaddr"
	"github.com/hermeshai/hermesh/internal/flock"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/internal/peer"
	"github.com/hermeshai/hermesh/internal/screen"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/transport"
)

type Config struct {
	DataDir    string
	Logger     *slog.Logger
	HTTPClient *http.Client
	// MachineConfig is used when this Mac is enabled as an execution machine.
	MachineConfig machine.Config
	// NoLocalMachine: this device can never be an execution machine (an
	// iPhone), so requests to make it one are refused.
	NoLocalMachine bool
}

// errNoLocalMachine refuses making a device that cannot run agents a machine.
var errNoLocalMachine = connect.NewError(connect.CodeFailedPrecondition, errors.New("this device cannot be an execution machine"))

type Owner struct {
	cfg Config
	log *slog.Logger
	st  *store
	// lock holds the profile's directory for this process.
	lock *flock.Lock
	hub  *signHub
	// rep is this device's copy of the owner's world, which the List
	// calls answer from (replica.go).
	rep *replica
	// shr: the sessions shared with other people, and theirs with this
	// owner (shares.go).
	shr *sharing
	pub *publishing
	// act: whether this device is in use, and what others are (activity.go).
	act *activity
	// iceServers are the relay's STUN and TURN servers, kept for Computer
	// Control (screen.go).
	iceServers screen.Servers

	mu            sync.Mutex
	ownerID       string
	relayURL      string
	rootPub       *ecdsa.PublicKey
	trust         *identity.Trust
	device        *identity.SoftwareKey
	deviceCert    *identityv1.Signed
	client        *peer.Client
	dialing       *relayDial           // the dial to the relay under way, if any
	kept          *peer.Client         // client, kept over a pause: not known to work yet
	recheck       chan struct{}        // closed when an in-flight reconnect probe finishes
	recheckSt     *recheckState        // per-machine fast unblock state during reconnect
	relayRetries  uint32               // consecutive failed relay dials since last verified connect
	relayErr      string               // most recent relay dial error (cleared on connect)
	recoverLast   map[string]time.Time // per-machine cooldown for RecoverTunnel
	tunnelTimeout time.Duration        // optional test override for peer.Dialer.TunnelTimeout
	relayInfo     *relayv1.GetInfoResponse
	mcpURL        string       // the relay's own MCP address, with its key (GetMCP)
	avatarURL     string       // the account's picture on a center (fetchAccount)
	accountName   string       // the name others see the account by (fetchAccount)
	accountEmail  string       // the account's address as verified (fetchAccount)
	join          *pendingJoin // this device asking to join an owner
	// byCode: machine and device requests the person looked up by their
	// code here.
	byCode       map[string]bool
	invites      invites                       // join invites shown here (invite.go)
	pendingMu    sync.Mutex                    // pending names (pendingNames)
	cardsMu      sync.Mutex                    // one card sync at a time (cards.go)
	syncMu       sync.Mutex                    // sync X25519 key creation (deltas.go)
	pullMu       sync.Mutex                    // one delta mailbox pull at a time (deltas.go)
	machineCerts map[string]*identityv1.Signed // cached machine certs for delta signature checks
	removed      bool                          // the relay no longer counts this device as the owner's
	signedOut    bool                          // SignOut: set up, but it neither connects nor signs
	leavingPhase string                        // Leave in progress: "leaving_relay" or "leaving_cleanup"
	account      string                        // the account, as the center named it (display)
	relayWake    chan struct{}                 // wakes stayConnected immediately on Setup/ConfirmJoin

	localStartMu sync.Mutex // serializes start/stop/demote/retire of localMachine
	localMachine *machine.Machine
	// lastMachines: the machines as the relay last listed them, shown
	// offline while the relay cannot be reached.
	lastMachines []*localv1.Machine
	// lastClients: the agents as the relay last listed them, shown while it
	// cannot be reached.
	lastClients []*localv1.Client
	// seen: the ids of the other machines the relay last listed online,
	// comma-separated (kSeenOnline).
	seen        string
	localCancel context.CancelFunc
	localDone   chan struct{} // closed once the local machine stopped and closed

	migMu          sync.Mutex
	migCancels     map[string]context.CancelFunc // migration_id -> cancel func
	migHealed      map[string]bool               // old_session_id -> proxy finalize in-flight or done
	migDiverged    map[string]bool               // old_session_id -> source diverged from target copy; never hide
	migUnknown     map[string]bool               // migration_id -> commit outcome unknown locally
	migReconciling map[string]bool               // migration_id -> reconcile goroutine in-flight
	runCtx         context.Context

	// erasing: the erase this device started, until FinishErase (erase.go).
	erasing *eraseRun
	// erased: what the erase that emptied this profile did, for its first
	// run to say (kErased).
	erased *localv1.Erased
	// onErase: the device erasing this profile, whose owner erased
	// everything from another device (set by Device).
	// by: the trusted device that erased, by name.
	onErase func(o *Owner, eraseID, by string)
	// wiping: the profile is being erased (once, however many refusals
	// asked).
	wiping bool

	// Her (her.go). herWake has the waiting messages tried now; herSeen
	// is each machine's Her as last seen, kept in the store.
	herWake        chan struct{}
	herBots        sync.Map // each assistant's delivery lock, by machine/assistant (herBotLock)
	herMu          sync.Mutex
	herSeen        map[string]*machinev1.HerStatus
	herKeptVersion atomic.Uint64

	deviceMu   sync.Mutex
	deviceSeen map[string]machineDeviceInfo
	// herReach, when set, is how tests reach a machine's HerService.
	herReach func(ctx context.Context, machineID string) (herMachine, error)
	// herInfo, when set, is how tests read a machine's status for Her.
	herInfo   func(ctx context.Context, machineID string) (*machinev1.MachineStatus, error)
	consoleMu sync.Mutex
	console   *herConsole // serving the consoles, once asked for one

	directMu       sync.Mutex
	direct         map[string][]string      // machineID -> normalized direct_addrs, persisted under kDirectAddrs
	lastDirect     map[string]directSuccess // machineID -> last winning direct address on netGen, tried first on reconnect
	directFailed   map[string]directFailure // machineID -> last failed direct attempt on current netGen
	directMachines map[string]*peer.Machine // direct tunnels opened while relay isn't ready
	directDialing  map[string]*directDial   // per-machine singleflight for direct dials
	netGen         atomic.Uint64            // incremented on network switch / drop so direct failure cooldown resets
	cellularOnly   atomic.Bool              // true when device has only cellular (no Wi-Fi/wired): skip RFC1918 LAN addrs

	sessionMu       sync.Mutex
	sessionWake     chan struct{}
	sessionSubs     map[chan *sessionv1.WatchSessionsResponse]struct{}
	projCacheMu     sync.Mutex
	projWriteMu     sync.Mutex
	projCache       map[string]*sessionv1.SessionProjection
	projOrder       []string
	projDirty       map[string]dirtyProjection
	projFlushTimer  *time.Timer
	projCacheClosed bool
	projDBClosed    bool
	filesKeptMu     sync.Mutex
	filesKeptLoaded bool
	filesKeptTotal  int64
	blobMu          sync.Mutex
	uploadedBlobs   map[string]bool
	sessionBlobs    map[string]map[string]bool

	devCacheMu   sync.Mutex
	devCacheRoot *identityv1.RootCert
	devCacheList []cachedRootDevice
}

type directSuccess struct {
	addr string
	gen  uint64
}

type directFailure struct {
	gen uint64
	at  time.Time
}

type recheckState struct {
	pingDone chan struct{}
	perMach  map[string]chan struct{}
}

func (r *recheckState) waitFor(ctx context.Context, machineID string) error {
	if r == nil {
		return nil
	}
	select {
	case <-r.pingDone:
	case <-ctx.Done():
		return ctx.Err()
	}
	if ch, ok := r.perMach[machineID]; ok {
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (o *Owner) waitRecheck(ctx context.Context, machineID string) error {
	o.mu.Lock()
	rc := o.recheckSt
	probe := o.recheck
	o.mu.Unlock()
	if rc != nil {
		return rc.waitFor(ctx, machineID)
	}
	if probe != nil {
		select {
		case <-probe:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

type directDial struct {
	done chan struct{}
	n    *peer.Machine
	err  error
}

const (
	kOwnerID      = "owner_id"
	kRelayURL     = "relay_url"
	kRootPub      = "root_public_key"
	kRootChain    = "root_chain"
	kDeviceCert   = "device_cert"
	kLocalMachine = "local_machine"
	kSignedOut    = "signed_out"
	kAccount      = "account"
	kSeenOnline   = "seen_online"
	// kLastMachines and kLastClients: what the relay last listed, so that a
	// start without the relay still shows them (keepListed, listClients).
	kLastMachines = "last_machines"
	kLastClients  = "last_clients"
	// kMachineDir: where this profile's machine is, when not in its own
	// directory (a device's machine from before profiles, profiles.go).
	kMachineDir = "machine_dir"
	// kDirectAddrs caches each machine's direct LAN/IPv6 E2E tunnel endpoints
	// across app restarts so direct racing can start before relay connects.
	kDirectAddrs = "direct_addrs"
)

// openProfile opens one profile (profiles.go): cfg.DataDir is its
// directory, and hub the device's signer, shared by its profiles.
func openProfile(cfg Config, hub *signHub) (*Owner, error) {
	lock, err := flock.Acquire(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	st, err := openStore(filepath.Join(cfg.DataDir, "owner.db"))
	if err != nil {
		lock.Release()
		return nil, err
	}
	o := &Owner{
		cfg:         cfg,
		log:         cfg.Logger,
		st:          st,
		lock:        lock,
		hub:         hub,
		herWake:     make(chan struct{}, 1),
		relayWake:   make(chan struct{}, 1),
		sessionWake: make(chan struct{}, 1),
		sessionSubs: map[chan *sessionv1.WatchSessionsResponse]struct{}{},
	}
	o.rep = newReplica(o)
	o.shr = newSharing(o)
	o.pub = &publishing{o: o, deleted: map[string]string{}}
	o.act = newActivity(o)
	return o, o.load()
}

func (o *Owner) load() error {
	o.herSeen, _ = o.st.herStatuses()
	account, _ := o.st.get(kAccount)
	o.account = string(account)
	seen, _ := o.st.get(kSeenOnline)
	o.seen = string(seen)
	if b, _ := o.st.get(kLastMachines); len(b) > 0 {
		var kept localv1.ListMachinesResponse
		if proto.Unmarshal(b, &kept) == nil {
			o.lastMachines = kept.Machines
		}
	}
	if b, _ := o.st.get(kLastClients); len(b) > 0 {
		var kept localv1.ListClientsResponse
		if proto.Unmarshal(b, &kept) == nil {
			o.lastClients = kept.Clients
		}
	}
	if b, _ := o.st.get(kDirectAddrs); len(b) > 0 {
		var direct map[string][]string
		if json.Unmarshal(b, &direct) == nil {
			o.direct = direct
		}
	}
	if b, _ := o.st.get(kErased); len(b) > 0 {
		var e localv1.Erased
		if proto.Unmarshal(b, &e) == nil {
			o.erased = &e
		}
	}
	id, _ := o.st.get(kOwnerID)
	if len(id) == 0 {
		o.loadPendingJoin()
		return nil
	}
	signedOut, _ := o.st.get(kSignedOut)
	o.signedOut = string(signedOut) == "1"
	relay, _ := o.st.get(kRelayURL)
	rootPub, _ := o.st.get(kRootPub)
	pub, err := identity.ParsePublicKey(rootPub)
	if err != nil {
		return err
	}
	trust := identity.NewTrust(string(id))
	rc := &identityv1.RootChain{}
	if b, err := o.st.get(kRootChain); err != nil || b == nil || proto.Unmarshal(b, rc) != nil {
		return fmt.Errorf("owner root chain missing: %v", err)
	}
	if _, err := trust.AcceptRootChain(rc); err != nil {
		return err
	}
	dev, err := identity.LoadKey(filepath.Join(o.cfg.DataDir, "keys", "device.key"))
	if err != nil {
		return err
	}
	dc, err := o.st.getSigned(kDeviceCert)
	if err != nil {
		return err
	}
	o.ownerID, o.relayURL, o.rootPub, o.trust, o.device, o.deviceCert = string(id), string(relay), pub, trust, dev, dc
	return nil
}

func (o *Owner) Initialized() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.ownerID != ""
}

// wantsLocalMachine: this device runs its own machine. A profile that is
// signed out runs it too, with its mesh paused (docs/cold-start-tech.md §2.1).
func (o *Owner) wantsLocalMachine() bool {
	if o.cfg.NoLocalMachine {
		return false
	}
	// A trusted device uses its own machine whether or not its owner's
	// other devices may (remoteControl).
	if o.machineOnly() || o.Initialized() {
		return true
	}
	if v, _ := o.st.get(kLocalMachine); len(v) > 0 {
		return string(v) == "1"
	}
	return true
}

// remoteControl: the owner's other devices and agents may use this
// device's machine ("远程控制", SetLocalMachine). kLocalMachine keeps the
// choice; a profile from before it was one has it off unless its machine
// was an environment.
func (o *Owner) remoteControl() bool {
	if o.machineOnly() {
		return true
	}
	v, _ := o.st.get(kLocalMachine)
	return string(v) == "1"
}

// useLocalMachine starts this device's machine when it should run, and
// pauses or resumes its mesh as others may use it (syncLocalMesh).
func (o *Owner) useLocalMachine() {
	if o.wantsLocalMachine() {
		if err := o.startLocalMachine(); err != nil {
			o.log.Warn("local machine did not start", "err", err)
		}
	}
	o.syncLocalMesh()
}

// localOnly: this device answers for its own machine alone, as before it
// belonged to an owner: not set up, or signed out.
func (o *Owner) localOnly() bool {
	return o.local() != nil && (!o.Initialized() || o.isSignedOut())
}

func (o *Owner) wakeRelay() {
	select {
	case o.relayWake <- struct{}{}:
	default:
	}
}

// Run keeps background work going: the local execution machine (if
// enabled) and the owner relay connection. A profile that is signed out
// keeps its machine, with its mesh paused, and connects once signed in.
func (o *Owner) Run(ctx context.Context) {
	o.mu.Lock()
	o.runCtx = ctx
	o.mu.Unlock()
	if o.wantsLocalMachine() {
		if err := o.startLocalMachine(); err != nil {
			o.log.Warn("local machine did not start", "err", err)
		}
	}
	o.syncLocalMesh() // signed out, or remote control off, before the mesh could be paused (a profile from before)
	go o.namePending(ctx)
	go o.deliverWaiting(ctx)
	go o.flushSessionOutboxLoop(ctx)
	o.stayConnected(ctx)
	o.mu.Lock()
	if o.client != nil && o.client != o.kept {
		o.client.Close()
		o.client = nil
	}
	o.mu.Unlock()
	o.closeDirectMachines()
	o.stopLocalMachine()
}

func (o *Owner) isLeaving() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.leavingPhase != ""
}

// stayConnected keeps the relay connection up once set up, so the relay
// sees the owner online and pairing requests reach it without waiting for
// the next call.
func (o *Owner) stayConnected(ctx context.Context) {
	backoff := time.Second
	warned := false
	for ctx.Err() == nil {
		var done <-chan struct{}
		var c *peer.Client
		if o.Initialized() && o.isSignedOut() {
			// Not connected, but Sign In must know whether this is a hosted
			// center (its browser sign-in) after a restart too.
			o.mu.Lock()
			relayURL, known := o.relayURL, o.relayInfo != nil
			o.mu.Unlock()
			if !known {
				o.fetchRelayInfo(relayURL)
			}
		}
		if o.Initialized() && !o.isLeaving() && !o.isSignedOut() {
			started := time.Now()
			var err error
			if c, err = o.relay(ctx); err == nil {
				done = c.Done()
				warned = false
				o.log.Info("owner: relay connected", "after", time.Since(started).Round(time.Millisecond), "rtt_ms", durToMs(c.RTT()))
			} else if !warned && ctx.Err() == nil && !o.isLeaving() {
				warned = true
				o.log.Warn("owner: relay unreachable", "err", err, "retry_in", backoff)
			} else {
				o.log.Debug("relay unreachable", "err", err, "retry_in", backoff)
			}
		}
		if done != nil {
			select {
			case <-ctx.Done():
				continue
			case <-done:
			}
			o.log.Info("owner: relay disconnected")
			o.kickScreens()
			if o.isLeaving() || !o.Initialized() {
				backoff = time.Second
				continue
			}
			if err := c.Refused(); err == nil {
				backoff = time.Second
				continue
			}
			go o.checkRemoved() // refused after admission was pipelined: wait as for a failed dial
		}
		select {
		case <-ctx.Done():
		case <-o.relayWake:
			backoff = time.Second
			continue
		case <-time.After(backoff):
		}
		if o.Initialized() {
			backoff = min(backoff*2, 10*time.Second)
		}
	}
}

func (o *Owner) requireInit() error {
	if !o.Initialized() {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("Hermesh is not set up yet"))
	}
	if o.isSignedOut() {
		return errSignedOut
	}
	return nil
}

var errSignedOut = connect.NewError(connect.CodeFailedPrecondition, errors.New("this account is signed out on this device; sign in again"))

func (o *Owner) isSignedOut() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.signedOut
}

func (o *Owner) credentials() *identityv1.Credentials {
	o.mu.Lock()
	defer o.mu.Unlock()
	// A dial that began before Leave or removal cleared the trust: no chain, so the relay refuses it.
	if o.trust == nil {
		return &identityv1.Credentials{}
	}
	return &identityv1.Credentials{RootChain: o.trust.RootChain(), Subject: &identityv1.Credentials_DeviceCert{DeviceCert: o.deviceCert}}
}

// relayDial is a dial to the relay under way; err is set before done
// closes. again: it ended because its caller left, so a caller that waited
// dials itself.
type relayDial struct {
	done  chan struct{}
	err   error
	again bool
}

// relay returns the owner's relay connection, (re)connecting as needed. It
// dials without o.mu, so that what only reads (the status, the lists the
// replica holds) never waits on the network; a caller that comes while a
// dial is under way waits for that one. Admission is pipelined: the first
// calls, and end-to-end handshakes with the machines last seen online, go
// out with it (stayConnected notices a refusal). A connection kept over a
// pause is tried meanwhile (connectOrKeep).
func (o *Owner) relay(ctx context.Context) (*peer.Client, error) {
	if err := o.requireInit(); err != nil {
		return nil, err
	}
	for {
		o.mu.Lock()
		var kept *peer.Client
		var dead *peer.Client
		if c := o.client; c != nil {
			select {
			case <-c.Done():
				o.client = nil
				if o.kept == c {
					o.kept = nil
				}
				dead = c
			default:
				if c != o.kept {
					o.mu.Unlock()
					return c, nil
				}
				kept = c
			}
		}
		if dead != nil {
			o.mu.Unlock()
			_ = dead.Close()
			continue
		}
		if w := o.dialing; w != nil {
			o.mu.Unlock()
			select {
			case <-w.done:
				if w.err != nil && !w.again {
					return nil, w.err
				}
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		d := o.dialerLocked()
		if d == nil {
			o.mu.Unlock()
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("no relay configured"))
		}
		w := &relayDial{done: make(chan struct{})}
		o.dialing = w
		relayURL := o.relayURL
		o.mu.Unlock()
		// Always prewarm direct tunnels on resume as well as cold dial because
		// keepRelay() closes cached direct sockets across background pauses.
		adoptPrewarm := o.prewarmDirect(ctx, o.seenOnline())
		c, err := connectOrKeep(ctx, d, kept, o.log)
		if adoptPrewarm != nil {
			if err == nil {
				adoptPrewarm(c)
			} else {
				adoptPrewarm(nil)
			}
		}
		if err == nil {
			o.adoptDirectMachines(c)
		}
		o.mu.Lock()
		o.dialing = nil
		if err == nil {
			o.client = c
			o.relayRetries = 0
			o.relayErr = ""
		} else if ctx.Err() == nil {
			o.relayRetries++
			o.relayErr = err.Error()
		}
		if err == nil || ctx.Err() == nil {
			o.kept = nil
		}
		o.mu.Unlock()
		o.kickScreens()
		if err != nil {
			if errors.Is(err, transport.ErrAdmission) {
				go o.checkRemoved()
			}
			w.err, w.again = connect.NewError(connect.CodeUnavailable, fmt.Errorf("relay unreachable: %w", err)), ctx.Err() != nil
			close(w.done)
			return nil, w.err
		}
		// Start these handshakes before waiting callers wake and join them.
		c.Warm(o.seenOnline(), func(id string, err error) {
			o.recoverTunnel(c, id, err)
		})
		o.warmScreenServers(c)
		close(w.done)
		if c == kept {
			return c, nil
		}
		go o.fetchRelayInfo(relayURL)
		go o.fetchMCP()
		go o.fetchAccount()
		go o.refreshCards()
		go func() { // admitted: not removed (with admission pipelined, only once the relay said so)
			actx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if c.Admitted(actx) == nil {
				o.mu.Lock()
				if o.client == c {
					o.removed = false
				}
				o.mu.Unlock()
			}
		}()
		return c, nil
	}
}

// adaptiveProbeTimeout scales a liveness probe timeout from smoothed RTT so
// high-RTT relays (e.g. transpacific) are not torn down by cellular jitter.
func adaptiveProbeTimeout(srtt time.Duration) time.Duration {
	d := max(3*srtt, time.Second)
	return min(d, 4*time.Second)
}

func durToMs(d time.Duration) uint32 {
	if d <= 0 {
		return 0
	}
	ms := d.Milliseconds()
	if ms < 1 {
		return 1
	}
	return uint32(ms)
}

// recoverCooldown bounds how often a single machine's tunnel timeout may drop
// the shared outer relay connection (prevents a sleeping machine from causing
// a reconnect storm).
var recoverCooldown = 30 * time.Second

func (o *Owner) recoverTunnel(c *peer.Client, machineID string, err error) bool {
	if c == nil || err == nil {
		return false
	}
	o.mu.Lock()
	if last, ok := o.recoverLast[machineID]; ok && time.Since(last) < recoverCooldown {
		o.mu.Unlock()
		return false
	}
	o.mu.Unlock()
	if !c.RecoverTunnel(err) {
		return false
	}
	o.mu.Lock()
	if o.recoverLast == nil {
		o.recoverLast = map[string]time.Time{}
	}
	o.recoverLast[machineID] = time.Now()
	o.mu.Unlock()
	if o.log != nil {
		o.log.Info("owner: tunnel recovery replaced relay", "machine", machineID, "err", err)
	}
	o.kickScreens()
	return true
}

func (o *Owner) noteTunnelOK(machineID string) {
	o.mu.Lock()
	delete(o.recoverLast, machineID)
	o.mu.Unlock()
}

func (o *Owner) kickScreens() {
	if o.rep != nil {
		o.rep.kick()
	}
}

// keptHeadStart gives a kept relay connection a brief head-start to prove
// liveness before opening a competing WebSocket connection, avoiding tearing
// down healthy warm E2E tunnels when pipelined WS Challenge returns faster
// than an E2E GetInfo probe (~2 RTTs on high-RTT cellular/WAN links).
func keptHeadStart(srtt time.Duration, hasTunnel bool) time.Duration {
	if hasTunnel {
		return min(max(3*srtt, 200*time.Millisecond), 900*time.Millisecond)
	}
	return min(max(2*srtt, 150*time.Millisecond), 500*time.Millisecond)
}

// connectOrKeep dials the relay. With kept, the connection kept over a
// pause, it verifies kept (outer Ping plus a lightweight tunnel RPC when kept
// holds a cached relayed machine tunnel) with a brief head-start before
// racing a fresh connection, keeping whichever proves usable first.
func connectOrKeep(ctx context.Context, d *peer.Dialer, kept *peer.Client, log *slog.Logger) (*peer.Client, error) {
	if kept == nil {
		started := time.Now()
		c, err := d.Connect(ctx)
		if log != nil {
			if err == nil {
				log.Info("owner: relay cold dial", "dial_ms", time.Since(started).Milliseconds(), "rtt_ms", durToMs(c.RTT()))
			} else {
				log.Debug("owner: relay cold dial failed", "dial_ms", time.Since(started).Milliseconds(), "err", err)
			}
		}
		return c, err
	}
	dctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type dial struct {
		c      *peer.Client
		err    error
		dialMs int64
	}
	type probe struct {
		err      error
		pingMs   int64
		tunnelMs int64
		probed   bool
		machine  string
	}
	dialed, pinged := make(chan dial, 1), make(chan probe, 1)
	dialing := false
	startDial := func() {
		if dialing {
			return
		}
		dialing = true
		go func() {
			started := time.Now()
			c, err := d.Connect(dctx)
			dialed <- dial{c: c, err: err, dialMs: time.Since(started).Milliseconds()}
		}()
	}
	hasCachedTunnel := len(kept.CachedRelayedMachineIDs()) > 0
	go func() {
		pStart := time.Now()
		ids := kept.CachedRelayedMachineIDs()
		slices.Sort(ids)
		if len(ids) == 0 {
			perr := kept.Ping(dctx)
			pinged <- probe{err: perr, pingMs: time.Since(pStart).Milliseconds()}
			return
		}
		// Run outer Ping (to refresh relay SRTT) and all cached relayed tunnel
		// GetInfo probes in parallel so a single sleeping machine does not tear
		// down healthy sibling tunnels on kept, while a carrier where all child
		// tunnels fail is still replaced via redial.
		probeTimeout := adaptiveProbeTimeout(kept.RTT())
		type pingRes struct {
			err error
			ms  int64
		}
		pingDone := make(chan pingRes, 1)
		go func() {
			err := kept.Ping(dctx)
			pingDone <- pingRes{err: err, ms: time.Since(pStart).Milliseconds()}
		}()

		type tunnelRes struct {
			machine string
			probed  bool
			ms      int64
			err     error
		}
		// Use an independent timeout context for child tunnel probes so returning
		// kept early (which cancels dctx) neither aborts still-finishing healthy
		// sibling probes nor leaks sleeping ones past probeTimeout.
		var aborted atomic.Bool
		tctx, tcancel := context.WithTimeout(context.Background(), probeTimeout)
		tCh := make(chan tunnelRes, len(ids))
		for _, id := range ids {
			go func(id string) {
				probed, rtt, terr := kept.ProbeTunnel(tctx, id)
				if probed && terr != nil && !aborted.Load() {
					kept.Forget(id)
				}
				tCh <- tunnelRes{machine: id, probed: probed, ms: rtt.Milliseconds(), err: terr}
			}(id)
		}

		p := <-pingDone
		if p.err != nil {
			aborted.Store(true)
			tcancel()
			pinged <- probe{err: p.err, pingMs: p.ms}
			return
		}

		var firstFailed *tunnelRes
		anyProbed := false
		for rem := len(ids); rem > 0; rem-- {
			select {
			case tr := <-tCh:
				if !tr.probed {
					continue
				}
				anyProbed = true
				if tr.err == nil {
					// Relay carrier and at least one relayed tunnel are verified
					// end-to-end; let remaining sibling probes finish/evict in background.
					if rem > 1 {
						go func() {
							for range rem - 1 {
								<-tCh
							}
							tcancel()
						}()
					} else {
						tcancel()
					}
					pinged <- probe{pingMs: p.ms, probed: true, tunnelMs: tr.ms, machine: tr.machine}
					return
				}
				if firstFailed == nil {
					cp := tr
					firstFailed = &cp
				}
			case <-dctx.Done():
				aborted.Store(true)
				tcancel()
				pinged <- probe{err: dctx.Err(), pingMs: p.ms}
				return
			}
		}
		tcancel()
		if anyProbed && firstFailed != nil {
			pinged <- probe{err: firstFailed.err, pingMs: p.ms, probed: true, tunnelMs: firstFailed.ms, machine: firstFailed.machine}
			return
		}
		pinged <- probe{err: p.err, pingMs: p.ms}
	}()

	var err error
	pinging := true
	head := time.NewTimer(keptHeadStart(kept.RTT(), hasCachedTunnel))
	defer head.Stop()
	select {
	case p := <-pinged:
		pinging = false
		head.Stop()
		if p.err == nil {
			if log != nil {
				log.Info("owner: relay connectOrKeep", "winner", "kept", "relay_ping_ms", p.pingMs, "tunnel_probed", p.probed, "tunnel_probe_ms", p.tunnelMs, "probe_machine", p.machine)
			}
			return kept, nil
		}
		if log != nil {
			log.Info("owner: kept relay failed verification", "relay_ping_ms", p.pingMs, "tunnel_probed", p.probed, "tunnel_probe_ms", p.tunnelMs, "probe_machine", p.machine, "err", p.err)
		}
		startDial()
	case <-head.C:
		startDial()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	for dialing || pinging {
		select {
		case p := <-pinged:
			pinging = false
			if p.err == nil {
				if log != nil {
					log.Info("owner: relay connectOrKeep", "winner", "kept", "relay_ping_ms", p.pingMs, "tunnel_probed", p.probed, "tunnel_probe_ms", p.tunnelMs, "probe_machine", p.machine)
				}
				if dialing {
					go func() {
						if r := <-dialed; r.c != nil {
							r.c.Close()
						}
					}()
				}
				return kept, nil
			}
			if log != nil {
				log.Info("owner: kept relay failed verification", "relay_ping_ms", p.pingMs, "tunnel_probed", p.probed, "tunnel_probe_ms", p.tunnelMs, "probe_machine", p.machine, "err", p.err)
			}
		case r := <-dialed:
			dialing = false
			if r.err == nil {
				if log != nil {
					log.Info("owner: relay connectOrKeep", "winner", "redial", "redial_ms", r.dialMs, "rtt_ms", durToMs(r.c.RTT()))
				}
				kept.Close()
				return r.c, nil
			}
			err = r.err
		}
	}
	if ctx.Err() == nil { // else its caller left: it is tried at the next call
		kept.Close()
	}
	return nil, err
}

type prewarmHit struct {
	id string
	n  *peer.Machine
}

func (o *Owner) prewarmDirect(ctx context.Context, ids []string) func(*peer.Client) {
	if len(ids) == 0 || o.dialer() == nil {
		return nil
	}
	targets := make(map[string][]string, len(ids))
	for _, id := range ids {
		if addrs := o.directAddrs(id); len(addrs) > 0 {
			targets[id] = addrs
		}
	}
	if len(targets) == 0 {
		return nil
	}
	preCtx, cancel := context.WithCancel(ctx)
	hits := make(chan prewarmHit, len(targets))
	var wg sync.WaitGroup
	for id, addrs := range targets {
		wg.Add(1)
		go func(id string, addrs []string) {
			defer wg.Done()
			if n, err := o.dialDirectShared(preCtx, id, addrs); err == nil && n != nil {
				hits <- prewarmHit{id: id, n: n}
			}
		}(id, addrs)
	}
	return func(c *peer.Client) {
		cancel()
		for {
			select {
			case h := <-hits:
				if c == nil {
					o.forgetDirectMachine(h.id, h.n)
				} else {
					o.adoptDirectMachine(c, h.id, h.n)
				}
			default:
				go func() {
					wg.Wait()
					close(hits)
					for h := range hits {
						if c == nil {
							o.forgetDirectMachine(h.id, h.n)
						} else {
							o.adoptDirectMachine(c, h.id, h.n)
						}
					}
				}()
				return
			}
		}
	}
}

// keepRelay keeps the relay connection over a pause, to be tried again
// before it is dialed again (connectOrKeep). Direct sockets (both standalone
// fast-path and cached direct tunnels on the relay client) are closed so
// foreground resume dials fresh over the current interface and never reuses
// a QUIC socket whose peer silently timed out while the app was suspended.
func (o *Owner) keepRelay() {
	o.mu.Lock()
	c := o.client
	o.kept = c
	o.mu.Unlock()
	if c != nil {
		c.ForgetDirect()
	}
	o.closeDirectMachines()
}

// dropRelay closes the relay connection, so the next call dials a new one:
// after the network changed, the old one may be dead without anything
// having noticed yet.
func (o *Owner) dropRelay() {
	o.netGen.Add(1)
	o.mu.Lock()
	c := o.client
	kept := o.kept
	o.client = nil
	o.kept = nil
	o.mu.Unlock()
	if c != nil {
		c.Close()
	}
	if kept != nil && kept != c {
		kept.Close()
	}
	o.closeDirectMachines()
}

// reconnect verifies whether the active relay connection still answers Ping
// before dropping it and restarting the replica. Transient network events (e.g.
// iOS path changes) can fire without disrupting healthy sockets. When the
// relay answers, check cached tunnels, retry failed follows, and try to
// upgrade relayed tunnels to direct QUIC/TCP.
func (o *Owner) reconnect(interfaceSwitched bool) {
	if interfaceSwitched {
		o.netGen.Add(1)
	}
	o.mu.Lock()
	c := o.client
	rctx := o.runCtx
	rep := o.rep
	o.mu.Unlock()
	if c == nil {
		if rep != nil {
			rep.restart()
		}
		if rctx == nil {
			rctx = context.Background()
		}
		go func() {
			dctx, dcancel := context.WithTimeout(rctx, 1500*time.Millisecond)
			o.probeOrCloseDirectMachines(dctx)
			dcancel()
		}()
		return
	}
	perMach := map[string]chan struct{}{}
	for _, id := range c.CachedMachineIDs() {
		perMach[id] = make(chan struct{})
	}
	o.directMu.Lock()
	for id := range o.directMachines {
		if _, ok := perMach[id]; !ok {
			perMach[id] = make(chan struct{})
		}
	}
	o.directMu.Unlock()

	probe := make(chan struct{})
	rc := &recheckState{
		pingDone: make(chan struct{}),
		perMach:  perMach,
	}
	o.mu.Lock()
	if o.client != c {
		o.mu.Unlock()
		return
	}
	o.recheck = probe
	o.recheckSt = rc
	o.mu.Unlock()
	if interfaceSwitched {
		c.ResetPunchCooldown()
	}
	if rctx == nil {
		rctx = context.Background()
	}
	go func() {
		var pingOnce sync.Once
		finishPing := func() { pingOnce.Do(func() { close(rc.pingDone) }) }
		var closedMu sync.Mutex
		closedMach := map[string]bool{}
		finishMach := func(id string) {
			closedMu.Lock()
			if !closedMach[id] {
				closedMach[id] = true
				if ch, ok := rc.perMach[id]; ok {
					close(ch)
				}
			}
			closedMu.Unlock()
		}
		var probeOnce sync.Once
		finishAllProbes := func() {
			probeOnce.Do(func() {
				finishPing()
				for id := range rc.perMach {
					finishMach(id)
				}
				o.mu.Lock()
				if o.recheck == probe {
					o.recheck = nil
					o.recheckSt = nil
				}
				o.mu.Unlock()
				close(probe)
			})
		}
		defer finishAllProbes()

		pctx, cancel := context.WithTimeout(rctx, adaptiveProbeTimeout(c.RTT()))
		err := c.Ping(pctx)
		cancel()
		if err == nil {
			finishPing()
			// Probe each cached machine tunnel (relayed + standalone direct) in
			// parallel, unblocking callers of that specific machine as soon as its
			// own probe finishes rather than waiting on frozen siblings or upgrades.
			var pwg sync.WaitGroup
			for id := range rc.perMach {
				pwg.Add(1)
				go func(id string) {
					defer pwg.Done()
					defer finishMach(id)
					tctx, tcancel := context.WithTimeout(rctx, 15*time.Second)
					o.probeOrForgetMachine(tctx, id)
					tcancel()
				}(id)
			}
			pwg.Wait()
			finishAllProbes()

			if rep != nil {
				rep.retryFailed()
			}
			o.wakeHer()
			o.wakeSessionOutbox()
			preferLAN := interfaceSwitched && !o.cellularOnly.Load()
			uctx, ucancel := context.WithTimeout(rctx, 3500*time.Millisecond)
			upgraded := c.UpgradeToDirect(uctx, preferLAN)
			ucancel()
			if len(upgraded) > 0 {
				for _, id := range upgraded {
					o.noteTunnelOK(id)
				}
				if o.log != nil {
					o.log.Info("owner: upgraded tunnels to direct", "machines", upgraded, "prefer_lan", preferLAN)
				}
			}
			// On cellular -> Wi-Fi (or manual Reconnect Now on Wi-Fi), iOS can
			// fire the path event slightly before LAN DHCP/routes settle. Run
			// one quiet follow-up upgrade check 1.5 s later if any machine is
			// still relayed.
			if preferLAN && len(c.CachedRelayedMachineIDs()) > 0 {
				go func(c *peer.Client) {
					select {
					case <-rctx.Done():
						return
					case <-time.After(1500 * time.Millisecond):
					}
					if o.cellularOnly.Load() {
						return
					}
					fctx, fcancel := context.WithTimeout(rctx, 3*time.Second)
					more := c.UpgradeToDirect(fctx, true)
					fcancel()
					if len(more) > 0 {
						for _, id := range more {
							o.noteTunnelOK(id)
						}
						if o.log != nil {
							o.log.Info("owner: upgraded tunnels to direct (delayed)", "machines", more)
						}
					}
				}(c)
			}
			return
		}
		o.mu.Lock()
		still := o.client == c
		if still {
			o.client = nil
		}
		if o.kept == c {
			o.kept = nil
		}
		o.mu.Unlock()
		c.Close()
		if still && rctx.Err() == nil && rep != nil {
			rep.restart()
		}
		if still {
			dctx, dcancel := context.WithTimeout(rctx, 1500*time.Millisecond)
			o.probeOrCloseDirectMachines(dctx)
			dcancel()
		}
	}()
}

// fetchRelayInfo learns whether the relay is a hosted center (for Status).
func (o *Owner) fetchRelayInfo(relayURL string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	info, err := o.publicClient(relayURL).GetInfo(ctx, &relayv1.GetInfoRequest{})
	if err != nil {
		return
	}
	o.mu.Lock()
	o.relayInfo = info
	o.mu.Unlock()
}

// fetchMCP learns the relay's MCP address, which it tells only the owner's
// devices (for Status).
func (o *Owner) fetchMCP() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ctl, _, err := o.control(ctx)
	if err != nil {
		return
	}
	res, err := ctl.GetMCP(ctx, &relayv1.GetMCPRequest{})
	if err != nil { // a relay older than GetMCP
		return
	}
	o.mu.Lock()
	o.mcpURL = res.Url
	o.mu.Unlock()
}

// fetchAccount learns the account from a center, its name and picture,
// again on each connection, so a changed one shows (for Status). A device
// set up without the account's name (the iPhone) learns it here.
func (o *Owner) fetchAccount() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ctl, _, err := o.control(ctx)
	if err != nil {
		return
	}
	res, err := ctl.GetAccount(ctx, &relayv1.GetAccountRequest{})
	if err != nil {
		return
	}
	o.mu.Lock()
	o.avatarURL, o.accountName, o.accountEmail = res.AvatarUrl, res.Name, res.Email
	renamed := res.Account != "" && res.Account != o.account
	if renamed {
		o.account = res.Account
	}
	o.mu.Unlock()
	if renamed {
		if err := o.st.set(kAccount, []byte(res.Account)); err != nil {
			o.log.Warn("keeping the account's name", "err", err)
		}
	}
}

func (o *Owner) control(ctx context.Context) (relayv1connect.OwnerControlServiceClient, *peer.Client, error) {
	c, err := o.relay(ctx)
	if err != nil {
		return nil, nil, err
	}
	hc, err := c.Control()
	if err != nil {
		return nil, nil, err
	}
	return relayv1connect.NewOwnerControlServiceClient(hc, "http://relay", transport.ClientNoCompression), c, nil
}

// rootKey parses the root public key given with Setup or RequestJoin, or,
// when none was given, has the signer create one.
func (o *Owner) rootKey(ctx context.Context, der []byte) (*ecdsa.PublicKey, error) {
	if len(der) == 0 {
		pub, _, err := o.hub.createKey(ctx)
		return pub, err
	}
	pub, err := identity.ParsePublicKey(der)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("root public key: %w", err))
	}
	return pub, nil
}

func (o *Owner) signRoot(ctx context.Context, msgs ...proto.Message) ([]*identityv1.Signed, error) {
	o.mu.Lock()
	pub := o.rootPub
	signedOut := o.signedOut
	o.mu.Unlock()
	if signedOut {
		return nil, errSignedOut
	}
	if pub == nil {
		return nil, o.requireInit()
	}
	return o.hub.signBatch(ctx, pub, msgs)
}

// ---------------------------------------------------------------------------
// Onboarding.

func (o *Owner) Status() *localv1.GetStatusResponse {
	st := o.ownerStatus()
	if !st.Initialized && o.machineOnly() {
		o.machineOnlyStatus(st)
	}
	st.RemoteControl = o.remoteControl()
	st.Signer = o.hub.state()
	return st
}

func (o *Owner) ownerStatus() *localv1.GetStatusResponse {
	o.mu.Lock()
	defer o.mu.Unlock()
	st := &localv1.GetStatusResponse{Initialized: o.ownerID != "", OwnerId: o.ownerID, RelayUrl: o.relayURL, Version: machine.Version,
		Abilities: []string{"her_reply", "her_quotes", "mcp_switch"}}
	if o.ownerID != "" {
		st.ConnectAddress = connaddr.Format(o.relayURL, o.ownerID)
		st.McpAllowed, st.McpInherited = o.mcpAllowedLocked()
	}
	var relayRTT uint32
	if o.client != nil && o.client != o.kept {
		select {
		case <-o.client.Done():
		default:
			st.RelayConnected = true
			relayRTT = durToMs(o.client.RTT())
		}
	}
	switch {
	case o.leavingPhase != "":
		st.RelayHealth = &localv1.RelayHealth{Phase: o.leavingPhase}
	case st.Initialized && !o.signedOut:
		rh := &localv1.RelayHealth{RttMs: relayRTT, RetryCount: o.relayRetries, LastError: o.relayErr}
		switch {
		case st.RelayConnected:
			rh.Phase = "connected"
			rh.RetryCount = 0
			rh.LastError = ""
		case o.dialing != nil && (o.relayRetries > 0 || o.kept != nil):
			rh.Phase = "reconnecting"
		case o.dialing != nil:
			rh.Phase = "connecting"
		case o.relayRetries >= 3:
			rh.Phase = "offline"
		case o.relayRetries > 0:
			rh.Phase = "reconnecting"
		default:
			rh.Phase = "connecting"
		}
		st.RelayHealth = rh
	case o.localMachine != nil:
		st.RelayHealth = &localv1.RelayHealth{Phase: "local"}
	default:
		st.RelayHealth = &localv1.RelayHealth{Phase: "idle"}
	}
	if o.localMachine != nil {
		st.LocalMachineEnabled, st.LocalMachineId, st.LocalMachineName = true, o.localMachine.MachineID(), o.localMachine.Name()
	}
	if o.relayInfo != nil {
		st.Hosted, st.SelfHosted, st.ConsoleUrl = o.relayInfo.Hosted, !o.relayInfo.Hosted, o.relayInfo.ConsoleUrl
	}
	if o.ownerID != "" {
		st.McpUrl, st.AccountAvatarUrl = o.mcpURL, o.avatarURL
	}
	if o.rootPub != nil && o.ownerID != "" {
		st.DeviceKeyId = identity.KeyID(o.rootPub)
	}
	st.Removed, st.SignedOut, st.Account = o.removed, o.signedOut, o.account
	if o.ownerID == "" {
		st.Erased = o.erased
	}
	return st
}

// checkRelay makes sure this network reaches the relay, by HTTPS and by
// WebSocket, before anything asks for Touch ID: a company network or proxy
// that blocks it fails here, with nothing created or signed.
func (o *Owner) checkRelay(ctx context.Context, relayURL string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, err := o.publicClient(relayURL).GetInfo(ctx, &relayv1.GetInfoRequest{})
	if err == nil {
		err = transport.Probe(ctx, relayURL, o.cfg.HTTPClient)
	}
	if err == nil {
		return nil
	}
	host := strings.TrimPrefix(strings.TrimPrefix(relayURL, "https://"), "http://")
	var ce *connect.Error
	if errors.As(err, &ce) {
		err = errors.New(ce.Message()) // "403 Forbidden", from whatever answered instead of the relay
	}
	// The apps recognise this form and say it in the person's language.
	return connect.NewError(connect.CodeUnavailable, fmt.Errorf("relay unreachable (%s): %w", host, err))
}

func (o *Owner) publicClient(relayURL string) relayv1connect.RelayPublicServiceClient {
	return relayv1connect.NewRelayPublicServiceClient(o.cfg.HTTPClient, strings.TrimSuffix(relayURL, "/"))
}

// Setup makes this the owner's first trusted device: root cert v1 lists
// its root key and names the owner, and the relay is claimed (or, on a
// hosted center, the account linked) with it.
func (o *Owner) Setup(ctx context.Context, req *localv1.SetupRequest) (*localv1.SetupResponse, error) {
	if o.Initialized() {
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("already set up"))
	}
	if o.cfg.NoLocalMachine && req.LocalMachineName != "" {
		return nil, errNoLocalMachine
	}
	relayURL := normalizeRelayURL(req.RelayUrl)
	if err := o.checkRelay(ctx, relayURL); err != nil {
		return nil, err
	}
	rootPub, err := o.rootKey(ctx, req.RootPublicKey)
	if err != nil {
		return nil, err
	}
	req.RootPublicKey = identity.MarshalPublicKey(rootPub)
	ownerID := identity.OwnerID(req.RootPublicKey)
	device, err := identity.GenerateKey()
	if err != nil {
		return nil, err
	}
	o.mu.Lock()
	o.rootPub = rootPub
	o.mu.Unlock()
	msgs := []proto.Message{
		// A new owner starts with MCP connections off (docs/connect-methods.md §2).
		&identityv1.RootCert{OwnerId: ownerID, Version: 1, IssuedAt: timestamppb.Now(),
			RootKeys:        []*identityv1.RootKey{{PublicKey: req.RootPublicKey, Label: req.RootLabel, Platform: req.RootPlatform}},
			CustodialPolicy: identityv1.CustodialPolicy_CUSTODIAL_POLICY_DENIED},
		deviceCert(ownerID, device, req.RootLabel)}
	if req.LocalMachineName != "" {
		nc, err := o.localMachineCert(ownerID, rootPub)
		if err != nil {
			return nil, err
		}
		msgs = append(msgs, nc)
		if herPub := o.localMachineHerKeyIfEnabled(); len(herPub) > 0 {
			msgs = append(msgs, HerGrant(ownerID, nc.MachineId, SanitizeMachineName(req.LocalMachineName), herPub))
		}
	}
	signed, err := o.signRoot(ctx, msgs...) // one Touch ID for all of it
	if err != nil {
		return nil, err
	}
	chain := &identityv1.RootChain{Certs: signed[:1]}
	if _, err := o.publicClient(relayURL).Claim(ctx, &relayv1.ClaimRequest{ClaimCode: req.ClaimCode, ClaimVerifier: req.ClaimVerifier, RootChain: chain, DeviceCert: signed[1]}); err != nil {
		return nil, fmt.Errorf("claim relay: %w", err)
	}
	if err := o.saveIdentity(ownerID, relayURL, req.RootPublicKey, chain, device, signed[1], req.Account); err != nil {
		return nil, err
	}
	o.mu.Lock()
	o.join = nil
	o.mu.Unlock()
	o.clearPendingJoin()
	if len(signed) > 2 {
		var signedHerGrant *identityv1.Signed
		if len(signed) > 3 {
			signedHerGrant = signed[3]
		}
		if err := o.installLocalMachine(ctx, signed[2], req.LocalMachineName, signedHerGrant); err != nil {
			return nil, fmt.Errorf("this computer as a machine: %w", err)
		}
	} else {
		_ = o.st.set(kLocalMachine, []byte("0"))
		o.useLocalMachine()
	}
	o.wakeRelay()
	return &localv1.SetupResponse{OwnerId: ownerID, ConnectAddress: connaddr.Format(relayURL, ownerID)}, nil
}

// deviceCert certifies this device's device key, for its root key to sign.
func deviceCert(ownerID string, device *identity.SoftwareKey, label string) *identityv1.OwnerDeviceCert {
	return &identityv1.OwnerDeviceCert{OwnerId: ownerID, DevicePublicKey: identity.MarshalPublicKey(device.Public()), Label: label, IssuedAt: timestamppb.Now()}
}

func (o *Owner) saveIdentity(ownerID, relayURL string, rootPub []byte, chain *identityv1.RootChain, device *identity.SoftwareKey, deviceCert *identityv1.Signed, account string) error {
	trust := identity.NewTrust(ownerID)
	if _, err := trust.AcceptRootChain(chain); err != nil {
		return err
	}
	if _, _, err := trust.VerifyDeviceCert(deviceCert); err != nil {
		return err
	}
	if err := identity.SaveKey(filepath.Join(o.cfg.DataDir, "keys", "device.key"), device); err != nil {
		return err
	}
	b, _ := proto.Marshal(chain)
	for k, v := range map[string][]byte{kOwnerID: []byte(ownerID), kRelayURL: []byte(relayURL), kRootPub: rootPub, kRootChain: b, kAccount: []byte(account), kSignedOut: {}} {
		if err := o.st.set(k, v); err != nil {
			return err
		}
	}
	o.st.setSigned(kDeviceCert, deviceCert)
	pub, _ := identity.ParsePublicKey(rootPub)
	o.mu.Lock()
	if o.client != nil {
		o.client.Close()
		o.client = nil
	}
	o.ownerID, o.relayURL, o.rootPub, o.trust, o.device, o.deviceCert = ownerID, relayURL, pub, trust, device, deviceCert
	o.account, o.signedOut = account, false
	o.mu.Unlock()
	o.closeDirectMachines()
	return nil
}

func (o *Owner) dialerLocked() *peer.Dialer {
	if o.ownerID == "" || o.device == nil || o.trust == nil {
		return nil
	}
	return &peer.Dialer{
		RelayURL:        o.relayURL,
		Role:            relayv1.Role_ROLE_OWNER,
		Key:             o.device,
		Trust:           o.trust,
		HTTPClient:      o.cfg.HTTPClient,
		Pipeline:        true,
		Credentials:     o.credentials,
		Direct:          o.directAddrs,
		DirectHead:      o.directHeadDuration,
		OnDirectSuccess: o.noteDirectSuccess,
		OnDirectFailure: o.noteDirectFailure,
		OnUpgrade: func(machineID, path string, rtt time.Duration) {
			o.noteTunnelOK(machineID)
			if o.log != nil {
				o.log.Info("owner: direct tunnel upgraded", "machine", machineID, "path", path, "rtt_ms", durToMs(rtt))
			}
		},
		TunnelTimeout: o.tunnelTimeout,
		OnTunnelError: func(machineID string, err error) {
			if c := o.liveClient(); c != nil {
				o.recoverTunnel(c, machineID, err)
			}
		},
		Shared: o.shr.dial,
	}
}

func (o *Owner) dialer() *peer.Dialer {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.dialerLocked()
}

// SetCellularOnly records whether this device currently uses cellular only
// (no Wi-Fi or wired interface). When true, RFC1918 LAN direct addresses are
// skipped and already-cached RFC1918 LAN tunnels are dropped immediately so
// calls and streams fail over to IPv6 or the relay without a 1.5 s probe stall.
func (o *Owner) SetCellularOnly(v bool) {
	if o.cellularOnly.Swap(v) != v {
		o.netGen.Add(1)
		if v {
			o.mu.Lock()
			c, kept := o.client, o.kept
			o.mu.Unlock()
			if c != nil {
				c.ForgetLAN()
			}
			if kept != nil && kept != c {
				kept.ForgetLAN()
			}
			o.directMu.Lock()
			var drop []*peer.Machine
			for id, dn := range o.directMachines {
				if dn != nil && isRFC1918Addr(dn.Addr()) {
					drop = append(drop, dn)
					delete(o.directMachines, id)
				}
			}
			o.directMu.Unlock()
			for _, dn := range drop {
				dn.Close()
			}
		}
	}
}

func isRFC1918Addr(addr string) bool {
	addr = strings.TrimPrefix(addr, "quic://")
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = strings.Trim(addr, "[]")
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	return v4[0] == 10 || (v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31) || (v4[0] == 192 && v4[1] == 168)
}

// combineDirectAddrs puts QUIC/HTTP3 addresses ahead of TCP addresses so QUIC
// gets priority (1-RTT, non-HoL streams) while falling back automatically to
// TCP if UDP is blocked.
func combineDirectAddrs(quicAddrs, tcpAddrs []string) []string {
	if len(quicAddrs) == 0 {
		return tcpAddrs
	}
	out := make([]string, 0, len(quicAddrs)+len(tcpAddrs))
	for _, a := range quicAddrs {
		if a = strings.TrimSpace(a); a != "" {
			if !strings.HasPrefix(a, "quic://") {
				a = "quic://" + a
			}
			out = append(out, a)
		}
	}
	for _, a := range tcpAddrs {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}

func (o *Owner) directAddrs(machineID string) []string {
	o.directMu.Lock()
	defer o.directMu.Unlock()
	raw := o.direct[machineID]
	if len(raw) == 0 {
		return nil
	}
	cellular := o.cellularOnly.Load()
	var out []string
	if !cellular {
		out = slices.Clone(raw)
	} else {
		for _, a := range raw {
			if !isRFC1918Addr(a) {
				out = append(out, a)
			}
		}
	}
	if last, ok := o.lastDirect[machineID]; ok && last.addr != "" && last.gen == o.netGen.Load() {
		if idx := slices.Index(out, last.addr); idx > 0 {
			out[0], out[idx] = out[idx], out[0]
		}
	}
	return out
}

const directFailureTTL = 2 * time.Minute

func (o *Owner) noteDirectSuccess(machineID, addr string) {
	if addr == "" {
		return
	}
	gen := o.netGen.Load()
	o.directMu.Lock()
	if o.lastDirect == nil {
		o.lastDirect = map[string]directSuccess{}
	}
	o.lastDirect[machineID] = directSuccess{addr: addr, gen: gen}
	delete(o.directFailed, machineID)
	o.directMu.Unlock()
}

func (o *Owner) noteDirectFailure(machineID string) {
	if machineID == "" {
		return
	}
	gen := o.netGen.Load()
	o.directMu.Lock()
	if o.directFailed == nil {
		o.directFailed = map[string]directFailure{}
	}
	o.directFailed[machineID] = directFailure{gen: gen, at: time.Now()}
	o.directMu.Unlock()
}

// directHeadDuration returns 0 when direct dialing to machineID already failed
// on the current network generation within directFailureTTL so subsequent calls
// start relay tunnels immediately without a wasted head-start delay.
func (o *Owner) directHeadDuration(machineID string, addrs []string) time.Duration {
	gen := o.netGen.Load()
	o.directMu.Lock()
	f, failed := o.directFailed[machineID]
	o.directMu.Unlock()
	if failed && f.gen == gen && time.Since(f.at) < directFailureTTL {
		return 0
	}
	return peer.DirectHeadFor(addrs)
}

func (o *Owner) saveDirectAddrs(machineID string, addrs []string) {
	var clean []string
	for _, a := range addrs {
		if a = strings.TrimSpace(a); a != "" {
			clean = append(clean, a)
		}
	}
	o.directMu.Lock()
	defer o.directMu.Unlock()
	if slices.Equal(o.direct[machineID], clean) {
		return
	}
	if o.direct == nil {
		o.direct = map[string][]string{}
	}
	if len(clean) == 0 {
		delete(o.direct, machineID)
	} else {
		o.direct[machineID] = clean
	}
	if b, err := json.Marshal(o.direct); err == nil && o.st != nil {
		_ = o.st.set(kDirectAddrs, b)
	}
}

func (o *Owner) hasWarmTunnel(machineID string) bool {
	if o.cachedDirectMachine(machineID) != nil {
		return true
	}
	if c := o.liveClient(); c != nil {
		_, _, alive := c.MachineTunnel(machineID)
		return alive
	}
	return false
}

func (o *Owner) canReachDirect(machineID string) bool {
	return len(o.directAddrs(machineID)) > 0 || o.hasWarmTunnel(machineID)
}

func (o *Owner) cachedDirectMachine(machineID string) *peer.Machine {
	o.directMu.Lock()
	defer o.directMu.Unlock()
	n := o.directMachines[machineID]
	if n == nil {
		return nil
	}
	if !n.Alive() {
		delete(o.directMachines, machineID)
		n.Close()
		return nil
	}
	return n
}

func (o *Owner) storeDirectMachine(machineID string, n *peer.Machine) *peer.Machine {
	o.directMu.Lock()
	if o.directMachines == nil {
		o.directMachines = map[string]*peer.Machine{}
	}
	prev := o.directMachines[machineID]
	if prev != nil && prev != n && prev.Alive() {
		o.directMu.Unlock()
		n.Close()
		return prev
	}
	o.directMachines[machineID] = n
	o.directMu.Unlock()
	if prev != nil && prev != n {
		prev.Close()
	}
	return n
}

func (o *Owner) forgetDirectMachine(machineID string, n *peer.Machine) {
	o.directMu.Lock()
	defer o.directMu.Unlock()
	if o.directMachines[machineID] == n {
		delete(o.directMachines, machineID)
		n.Close()
	}
}

func (o *Owner) closeDirectMachines() {
	o.directMu.Lock()
	ms := o.directMachines
	o.directMachines = nil
	o.directMu.Unlock()
	for _, n := range ms {
		n.Close()
	}
}

// forgetMachine drops any cached tunnel (relayed or direct) for machineID
// when the relay reports it offline or removed, so calls do not hang on
// a dead UDP/QUIC socket whose peer exited without sending CONNECTION_CLOSE.
func (o *Owner) forgetMachine(machineID string) {
	o.mu.Lock()
	c := o.client
	kept := o.kept
	o.mu.Unlock()
	if c != nil {
		c.Forget(machineID)
	}
	if kept != nil && kept != c {
		kept.Forget(machineID)
	}
	o.directMu.Lock()
	dn := o.directMachines[machineID]
	delete(o.directMachines, machineID)
	o.directMu.Unlock()
	if dn != nil {
		dn.Close()
	}
}

// probeOrForgetMachine verifies any cached tunnel for machineID when the relay
// advances LastSeen while the machine stays online: a dead socket from a fast
// restart is dropped promptly, while a healthy tunnel (e.g. after ReportStatus)
// stays open without interrupting active watches or RPCs.
func (o *Owner) probeOrForgetMachine(ctx context.Context, machineID string) {
	o.mu.Lock()
	c := o.client
	kept := o.kept
	o.mu.Unlock()
	if c != nil {
		c.ProbeOrForgetMachine(ctx, machineID)
	}
	if kept != nil && kept != c {
		kept.ProbeOrForgetMachine(ctx, machineID)
	}
	o.directMu.Lock()
	dn := o.directMachines[machineID]
	o.directMu.Unlock()
	if dn != nil {
		pctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		started := time.Now()
		_, err := dn.Info.GetInfo(pctx, &machinev1.GetInfoRequest{})
		cancel()
		if err != nil {
			o.forgetDirectMachine(machineID, dn)
			return
		}
		dn.RecordRTT(time.Since(started))
	}
}

func (o *Owner) probeOrCloseDirectMachines(ctx context.Context) {
	o.directMu.Lock()
	var list []*peer.Machine
	for _, n := range o.directMachines {
		list = append(list, n)
	}
	o.directMu.Unlock()
	if len(list) == 0 {
		return
	}
	var wg sync.WaitGroup
	for _, n := range list {
		wg.Add(1)
		go func(n *peer.Machine) {
			defer wg.Done()
			pctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			started := time.Now()
			_, err := n.Info.GetInfo(pctx, &machinev1.GetInfoRequest{})
			cancel()
			if err != nil {
				o.forgetDirectMachine(n.MachineID, n)
				return
			}
			n.RecordRTT(time.Since(started))
		}(n)
	}
	wg.Wait()
}

func (o *Owner) adoptDirectMachine(c *peer.Client, machineID string, n *peer.Machine) {
	if c == nil || n == nil {
		return
	}
	o.directMu.Lock()
	if o.directMachines[machineID] == n {
		delete(o.directMachines, machineID)
	}
	o.directMu.Unlock()
	c.AdoptDirect(machineID, n)
}

func (o *Owner) adoptDirectMachines(c *peer.Client) {
	if c == nil {
		return
	}
	o.directMu.Lock()
	if len(o.directMachines) == 0 {
		o.directMu.Unlock()
		return
	}
	ms := o.directMachines
	o.directMachines = nil
	o.directMu.Unlock()
	for id, n := range ms {
		c.AdoptDirect(id, n)
	}
}

func (o *Owner) forgetMachineConn(c *peer.Client, machineID string, n *peer.Machine) {
	if n == nil {
		return
	}
	o.forgetDirectMachine(machineID, n)
	if c != nil {
		c.ForgetMachine(n)
		return
	}
	o.mu.Lock()
	cur := o.client
	o.mu.Unlock()
	if cur != nil {
		cur.ForgetMachine(n)
	}
}

var (
	tunnelHeardFresh = 3 * time.Second
	tunnelProbeMin   = 3 * time.Second
)

// probeOrForgetMachineConn checks whether n stopped answering before dropping
// it after an application-level RPC deadline. A high-RTT or congested tunnel
// actively carrying HerOpen / Watch data stays open instead of being torn down
// mid-stream, while a genuinely silent/frozen tunnel is evicted.
func (o *Owner) probeOrForgetMachineConn(c *peer.Client, machineID string, n *peer.Machine) {
	if n == nil {
		return
	}
	if !n.Alive() {
		o.forgetMachineConn(c, machineID, n)
		return
	}
	if heard := n.Heard(); !heard.IsZero() && time.Since(heard) < tunnelHeardFresh {
		return
	}
	o.mu.Lock()
	base := o.runCtx
	o.mu.Unlock()
	if base == nil {
		base = context.Background()
	}
	timeout := max(tunnelProbeMin, min(3*n.RTT(), 15*time.Second))
	pctx, cancel := context.WithTimeout(base, timeout)
	defer cancel()
	before := time.Now()
	_, err := n.Info.GetInfo(pctx, &machinev1.GetInfoRequest{})
	if err == nil {
		n.RecordRTT(time.Since(before))
		return
	}
	if n.Alive() && !n.Heard().Before(before) {
		return
	}
	o.forgetMachineConn(c, machineID, n)
}

func (o *Owner) liveClient() *peer.Client {
	o.mu.Lock()
	defer o.mu.Unlock()
	c := o.client
	if c == nil || c == o.kept {
		return nil
	}
	select {
	case <-c.Done():
		return nil
	default:
		return c
	}
}

func (o *Owner) relayPending() bool {
	return o.liveClient() == nil
}

// dialDirectShared coalesces concurrent direct dials for machineID onto one
// shared attempt so simultaneous Her, Thread, Prewarm, and Screen callers never
// open duplicate QUIC handshakes or tear down each other's direct tunnel.
func (o *Owner) dialDirectShared(ctx context.Context, machineID string, addrs []string) (*peer.Machine, error) {
	if n := o.cachedDirectMachine(machineID); n != nil {
		return n, nil
	}
	if len(addrs) == 0 {
		return nil, errors.New("no direct addresses")
	}
	d := o.dialer()
	if d == nil {
		return nil, errors.New("no dialer configured")
	}
	o.directMu.Lock()
	if n := o.directMachines[machineID]; n != nil {
		if n.Alive() {
			o.directMu.Unlock()
			return n, nil
		}
		delete(o.directMachines, machineID)
		o.directMu.Unlock()
		n.Close()
		o.directMu.Lock()
	}
	if in := o.directDialing[machineID]; in != nil {
		o.directMu.Unlock()
		select {
		case <-in.done:
			if in.n != nil && in.n.Alive() {
				return in.n, nil
			}
			if in.err != nil {
				return nil, in.err
			}
			return nil, errors.New("direct dial closed")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if o.directDialing == nil {
		o.directDialing = map[string]*directDial{}
	}
	in := &directDial{done: make(chan struct{})}
	o.directDialing[machineID] = in
	o.directMu.Unlock()

	go func() {
		dctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		n, err := d.DialDirect(dctx, machineID, addrs)
		cancel()
		if err == nil && n != nil {
			if c := o.liveClient(); c != nil {
				if c.AdoptDirect(machineID, n) {
					in.n = n
				} else if cn, _, cerr := o.clientCachedMachine(c, machineID); cerr == nil && cn != nil {
					in.n = cn
				}
			} else {
				in.n = o.storeDirectMachine(machineID, n)
			}
		} else {
			in.err = err
		}
		o.directMu.Lock()
		if o.directDialing[machineID] == in {
			delete(o.directDialing, machineID)
		}
		o.directMu.Unlock()
		close(in.done)
	}()

	select {
	case <-in.done:
		if in.n != nil && in.n.Alive() {
			return in.n, nil
		}
		if in.err != nil {
			return nil, in.err
		}
		return nil, errors.New("direct dial failed")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (o *Owner) clientCachedMachine(c *peer.Client, machineID string) (*peer.Machine, bool, error) {
	if _, _, alive := c.MachineTunnel(machineID); !alive {
		return nil, false, nil
	}
	n, err := c.Machine(context.Background(), machineID)
	return n, err == nil, err
}

// directFastMachine returns a live cached direct tunnel to machineID, or dials
// direct (QUIC/TCP) immediately while the outer relay is still dialing/probing.
func (o *Owner) directFastMachine(ctx context.Context, machineID string) *peer.Machine {
	if n := o.cachedDirectMachine(machineID); n != nil {
		return n
	}
	if !o.relayPending() {
		return nil
	}
	addrs := o.directAddrs(machineID)
	if len(addrs) == 0 {
		return nil
	}
	dctx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	n, _ := o.dialDirectShared(dctx, machineID, addrs)
	return n
}

func (o *Owner) machineViaRelay(ctx context.Context, c *peer.Client, machineID string, relayOnly bool) (*peer.Client, *peer.Machine, error) {
	dial := func(rc *peer.Client) (*peer.Machine, error) {
		if relayOnly {
			return rc.RelayMachine(ctx, machineID)
		}
		return rc.Machine(ctx, machineID)
	}
	n, err := dial(c)
	if err == nil {
		o.noteTunnelOK(machineID)
		return c, n, nil
	}
	if o.recoverTunnel(c, machineID, err) {
		if c2, err2 := o.relay(ctx); err2 == nil {
			if n2, err2 := dial(c2); err2 == nil {
				o.noteTunnelOK(machineID)
				return c2, n2, nil
			} else {
				err = err2
			}
		} else {
			err = err2
		}
	}
	return c, nil, err
}

// machine returns a tunnel to machineID across Her, Thread, Session, and Screen
// callers. When the relay is already verified, c.Machine races direct vs relay
// (with 0 ms head-start if direct recently failed on this network). While the
// relay is still cold-dialing or probing kept, it races singleflight direct
// dialing in parallel with relay setup + RelayMachine without double head-start
// delays or duplicate QUIC handshakes.
func (o *Owner) machine(ctx context.Context, machineID string) (*peer.Client, *peer.Machine, error) {
	if err := o.waitRecheck(ctx, machineID); err != nil {
		return nil, nil, err
	}
	if c := o.liveClient(); c != nil {
		o.adoptDirectMachines(c)
		return o.machineViaRelay(ctx, c, machineID, false)
	}
	if cached := o.cachedDirectMachine(machineID); cached != nil {
		o.noteTunnelOK(machineID)
		return nil, cached, nil
	}
	addrs := o.directAddrs(machineID)
	if len(addrs) == 0 || o.dialer() == nil {
		c, err := o.relay(ctx)
		if err != nil {
			return nil, nil, err
		}
		return o.machineViaRelay(ctx, c, machineID, false)
	}

	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type attempt struct {
		c   *peer.Client
		n   *peer.Machine
		err error
	}
	directCh := make(chan attempt, 1)
	go func() {
		dn, err := o.dialDirectShared(rctx, machineID, addrs)
		directCh <- attempt{n: dn, err: err}
	}()

	slowCh := make(chan attempt, 1)
	slowRunning := false
	startSlow := func() {
		if slowRunning {
			return
		}
		slowRunning = true
		go func() {
			rc, err := o.relay(rctx)
			if err != nil {
				slowCh <- attempt{err: err}
				return
			}
			rc, rn, err := o.machineViaRelay(rctx, rc, machineID, true)
			slowCh <- attempt{c: rc, n: rn, err: err}
		}()
	}

	var directErr error
	directDone := false
	headDur := o.directHeadDuration(machineID, addrs)
	if headDur <= 0 {
		startSlow()
	} else {
		// Start o.relay warm-up immediately in background, only delaying
		// openRelayTunnel by headDur so relay WS/probe overlaps with direct!
		go func() { _, _ = o.relay(rctx) }()
		head := time.NewTimer(headDur)
		defer head.Stop()
		select {
		case a := <-directCh:
			directDone = true
			head.Stop()
			if a.n != nil {
				o.noteTunnelOK(machineID)
				return o.liveClient(), a.n, nil
			}
			directErr = a.err
			startSlow()
		case <-head.C:
			startSlow()
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}

	var slowErr error
	var lastClient *peer.Client
	for !directDone || slowRunning {
		select {
		case a := <-directCh:
			directDone = true
			if a.n != nil {
				cancel()
				o.noteTunnelOK(machineID)
				return o.liveClient(), a.n, nil
			}
			directErr = a.err
		case s := <-slowCh:
			slowRunning = false
			lastClient = s.c
			if s.n != nil {
				cancel()
				return s.c, s.n, nil
			}
			slowErr = s.err
		}
	}
	if slowErr != nil {
		return lastClient, nil, slowErr
	}
	return lastClient, nil, directErr
}

func normalizeRelayURL(s string) string {
	s = strings.TrimSuffix(strings.TrimSpace(s), "/")
	if !strings.Contains(s, "://") {
		// A relay reached by its IP address gets no certificate (it gets them
		// for a domain name): plain HTTP, which the apps warn about.
		host := s
		if h, _, err := net.SplitHostPort(s); err == nil {
			host = h
		}
		if net.ParseIP(strings.Trim(host, "[]")) != nil {
			return "http://" + s
		}
		s = "https://" + s
	}
	return s
}

// ---------------------------------------------------------------------------
// Local execution machine.

func (o *Owner) SetLocalMachine(ctx context.Context, enabled bool, name string) (string, error) {
	if err := o.requireInit(); err != nil {
		return "", err
	}
	if enabled && o.cfg.NoLocalMachine {
		return "", errNoLocalMachine
	}
	if !enabled {
		if err := o.st.set(kLocalMachine, []byte("0")); err != nil {
			return "", err
		}
		o.useLocalMachine()
		return o.Status().LocalMachineId, nil
	}
	o.localStartMu.Lock()
	o.mu.Lock()
	running := o.localMachine
	ownerID := o.ownerID
	rootPub := o.rootPub
	o.mu.Unlock()
	if running != nil && running.Paired() && running.OwnerID() == ownerID {
		o.localStartMu.Unlock()
		if err := o.st.set(kLocalMachine, []byte("1")); err != nil {
			return "", err
		}
		o.syncLocalMesh()
		return running.MachineID(), nil
	}
	if running == nil {
		n, err := o.openLocalMachine()
		if err != nil {
			o.localStartMu.Unlock()
			return "", err
		}
		paired := n.Paired() && n.OwnerID() == ownerID
		n.Close()
		if paired {
			if err := o.st.set(kLocalMachine, []byte("1")); err != nil {
				o.localStartMu.Unlock()
				return "", err
			}
			err := o.startLocalMachineLocked()
			o.localStartMu.Unlock()
			if err != nil {
				return "", err
			}
			o.syncLocalMesh()
			return o.Status().LocalMachineId, nil
		}
	}
	o.localStartMu.Unlock()
	if name == "" {
		name = machine.HostLabel("")
	}
	nc, err := o.localMachineCert(ownerID, rootPub)
	if err != nil {
		return "", err
	}
	msgs := []proto.Message{nc}
	if herPub := o.localMachineHerKeyIfEnabled(); len(herPub) > 0 {
		msgs = append(msgs, HerGrant(ownerID, nc.MachineId, SanitizeMachineName(name), herPub))
	}
	signed, err := o.signRoot(ctx, msgs...)
	if err != nil {
		return "", err
	}
	var signedHerGrant *identityv1.Signed
	if len(signed) > 1 {
		signedHerGrant = signed[1]
	}
	if err := o.installLocalMachine(ctx, signed[0], name, signedHerGrant); err != nil {
		return "", err
	}
	return o.Status().LocalMachineId, nil
}

// localMachineCert certifies this device's own machine, for this device's
// root key to sign: removing the device removes the machine too.
func (o *Owner) localMachineCert(ownerID string, rootPub *ecdsa.PublicKey) (*identityv1.MachineCert, error) {
	o.localStartMu.Lock()
	defer o.localStartMu.Unlock()
	o.mu.Lock()
	running := o.localMachine
	o.mu.Unlock()
	if running != nil {
		return &identityv1.MachineCert{OwnerId: ownerID, MachineId: running.MachineID(), MachinePublicKey: running.PublicKeySPKI(),
			IssuedAt: timestamppb.Now(), DeviceKeyId: identity.KeyID(rootPub)}, nil
	}
	n, err := o.openLocalMachine()
	if err != nil {
		return nil, err
	}
	defer n.Close()
	return &identityv1.MachineCert{OwnerId: ownerID, MachineId: n.MachineID(), MachinePublicKey: n.PublicKeySPKI(),
		IssuedAt: timestamppb.Now(), DeviceKeyId: identity.KeyID(rootPub)}, nil
}

// localMachineHerKeyIfEnabled returns the local machine's Her client public key
// when Her is already enabled locally, so Setup/SetLocalMachine can sign her
// mesh grant in the same single approval batch.
func (o *Owner) localMachineHerKeyIfEnabled() []byte {
	o.localStartMu.Lock()
	defer o.localStartMu.Unlock()
	o.mu.Lock()
	running := o.localMachine
	o.mu.Unlock()
	if running != nil {
		her := running.Status().GetHer()
		if her.GetEnabled() && len(her.GetClientPublicKey()) > 0 {
			return her.GetClientPublicKey()
		}
		return nil
	}
	n, err := o.openLocalMachine()
	if err != nil {
		return nil
	}
	defer n.Close()
	her := n.Status().GetHer()
	if her.GetEnabled() && len(her.GetClientPublicKey()) > 0 {
		return her.GetClientPublicKey()
	}
	return nil
}

// installLocalMachine publishes this device's signed machine cert, installs
// it in place if already running locally (or starts it), names the machine,
// and optionally activates Her's signed mesh grant.
func (o *Owner) installLocalMachine(ctx context.Context, cert *identityv1.Signed, name string, herGrant *identityv1.Signed) error {
	ctl, _, err := o.control(ctx)
	if err != nil {
		return err
	}
	if _, err := ctl.PublishMachineCert(ctx, &relayv1.PublishMachineCertRequest{MachineCert: cert}); err != nil {
		return err
	}
	if err := func() error {
		o.localStartMu.Lock()
		defer o.localStartMu.Unlock()
		o.mu.Lock()
		running := o.localMachine
		ownerID, relayURL, trust := o.ownerID, o.relayURL, o.trust
		o.mu.Unlock()
		if running != nil {
			running.SetSelfErase(false)
			err := running.Install(ownerID, relayURL, trust.RootChain(), cert)
			if err == nil && name != "" {
				err = running.SetName(name)
			}
			if err != nil {
				return err
			}
			return o.st.set(kLocalMachine, []byte("1"))
		}
		n, err := o.openLocalMachine()
		if err != nil {
			return err
		}
		err = n.Install(ownerID, relayURL, trust.RootChain(), cert)
		if err == nil && name != "" {
			err = n.SetName(name)
		}
		n.Close()
		if err != nil {
			return err
		}
		if err := o.st.set(kLocalMachine, []byte("1")); err != nil {
			return err
		}
		return o.startLocalMachineLocked()
	}(); err != nil {
		return err
	}
	o.syncLocalMesh()
	if herGrant != nil {
		if l := o.local(); l != nil {
			if gErr := l.SetHerGrant(herGrant, o.trust.RootChain()); gErr != nil {
				o.log.Warn("local Her did not take her grant on upgrade", "err", gErr)
			}
		}
		if _, pErr := ctl.PublishGrant(ctx, &relayv1.PublishGrantRequest{Grant: herGrant}); pErr != nil {
			o.log.Warn("local Her grant not published yet", "err", pErr)
		} else {
			o.st.putGrant(herGrant, false)
			go o.refreshCards()
		}
	}
	return nil
}

func (o *Owner) openLocalMachine() (*machine.Machine, error) {
	return machine.Open(o.localMachineConfig())
}

func (o *Owner) localMachineConfig() machine.Config {
	cfg := o.cfg.MachineConfig
	cfg.DataDir = filepath.Join(o.cfg.DataDir, "machine")
	if dir, _ := o.st.get(kMachineDir); len(dir) > 0 {
		cfg.DataDir = string(dir)
	}
	if cfg.Logger == nil {
		cfg.Logger = o.log
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = o.cfg.HTTPClient
	}
	// A device that is only a machine has no owner of its own to hear an
	// erase on: its machine does (erase.go).
	cfg.SelfErase = !o.Initialized() && o.machineOnly()
	cfg.AllowUnpaired = true
	if cfg.OnStateChanged == nil {
		cfg.OnStateChanged = func() {
			if o.rep != nil {
				o.rep.kick()
			}
		}
	}
	if cfg.MeshPeers == nil {
		cfg.MeshPeers = o.meshPeersForTools
	}
	if cfg.CachedSession == nil {
		cfg.CachedSession = o.cachedProjectionForTools
	}
	return cfg
}

func (o *Owner) cachedProjectionForTools(sessionID string) *sessionv1.SessionProjection {
	if o.machineOnly() {
		return nil
	}
	return o.cachedProjection(sessionID)
}

func (o *Owner) meshPeersForTools(ctx context.Context, targetMachine string) ([]machine.ToolMachine, error) {
	if o.machineOnly() || o.localOnly() {
		return nil, nil
	}
	listed, _ := o.listedMachines(ctx)
	localID := ""
	if l := o.local(); l != nil {
		localID = l.MachineID()
	}
	out := make([]machine.ToolMachine, 0, len(listed)+1)
	for _, m := range listed {
		if m.Local || (localID != "" && m.MachineId == localID) {
			out = append(out, machine.ToolMachine{
				ID:     m.MachineId,
				Name:   m.MachineName,
				Online: true,
				Local:  true,
			})
			continue
		}
		out = append(out, machine.ToolMachine{
			ID:       m.MachineId,
			Name:     m.MachineName,
			Online:   m.Online,
			LastSeen: m.LastSeen,
		})
	}
	var wg sync.WaitGroup
	for i := range out {
		if out[i].Local || !out[i].Online {
			continue
		}
		if targetMachine != "" && out[i].ID != targetMachine && out[i].Name != targetMachine && !strings.EqualFold(out[i].Name, targetMachine) {
			continue
		}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			pm, err := o.dialRemoteSessionMachine(ctx, out[idx].ID)
			if err != nil {
				out[idx].Error = err.Error()
				return
			}
			if pm.Name != "" {
				out[idx].Name = pm.Name
			}
			out[idx].Session = pm.Session
			out[idx].Info = pm.Info
		}(i)
	}
	wg.Wait()
	return out, nil
}

func (o *Owner) startLocalMachine() error {
	o.localStartMu.Lock()
	defer o.localStartMu.Unlock()
	return o.startLocalMachineLocked()
}

func (o *Owner) startLocalMachineLocked() error {
	o.mu.Lock()
	if o.localMachine != nil {
		o.mu.Unlock()
		return nil
	}
	parent := o.runCtx
	o.mu.Unlock()
	if parent != nil && parent.Err() != nil {
		return nil
	}
	if parent == nil {
		parent = context.Background()
	}
	n, err := o.openLocalMachine()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	o.mu.Lock()
	o.localMachine, o.localCancel, o.localDone = n, cancel, done
	o.mu.Unlock()
	go func() {
		err := n.Run(ctx)
		if err != nil && !errors.Is(err, machine.ErrErased) {
			o.log.Warn("local machine stopped", "err", err)
		}
		n.Close()
		close(done)
		if errors.Is(err, machine.ErrErased) && o.onErase != nil {
			o.mu.Lock()
			o.localCancel, o.localMachine, o.localDone = nil, nil, nil
			o.mu.Unlock()
			o.onErase(o, "", "")
		}
	}()
	return nil
}

// syncLocalMesh pauses the local machine's relay link and listeners while
// the owner's other devices and agents may not use it: signed out, or
// remote control off. Its own use goes on. One not paired has none.
func (o *Owner) syncLocalMesh() {
	o.mu.Lock()
	n := o.localMachine
	o.mu.Unlock()
	if n == nil {
		return
	}
	paused := n.Paired() && (o.isSignedOut() || !o.remoteControl())
	if n.MeshPaused() == paused {
		return
	}
	if err := n.SetMeshPaused(paused); err != nil {
		o.log.Warn("local machine mesh not paused", "paused", paused, "err", err)
	}
}

// stopLocalMachine stops the local machine and waits until it is closed.
func (o *Owner) stopLocalMachine() {
	o.localStartMu.Lock()
	defer o.localStartMu.Unlock()
	o.stopLocalMachineLocked()
}

func (o *Owner) stopLocalMachineLocked() {
	o.mu.Lock()
	cancel, done := o.localCancel, o.localDone
	o.localCancel, o.localMachine, o.localDone = nil, nil, nil
	o.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		o.log.Warn("local machine did not stop in time")
	}
}

// ---------------------------------------------------------------------------
// Pairing.

// SanitizeMachineName turns s into a machine name (see machine.SanitizeName).
func SanitizeMachineName(s string) string { return machine.SanitizeName(s) }

// renameTo validates a user-chosen machine name (non-empty, no '/', <= 64 bytes).
func renameTo(s string) (string, error) {
	name, err := machine.ValidateName(s)
	if err != nil {
		return "", connect.NewError(connect.CodeInvalidArgument, err)
	}
	return name, nil
}

func compareMachineNames(a, b string) int {
	if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

// kPendingNames: machine id → a name chosen at approval, to set on the
// machine once it connects (JSON).
const kPendingNames = "pending_names"

func (o *Owner) pendingNames() map[string]string {
	m := map[string]string{}
	if b, _ := o.st.get(kPendingNames); len(b) > 0 {
		json.Unmarshal(b, &m)
	}
	return m
}

func (o *Owner) setPendingName(machineID, name string) {
	o.pendingMu.Lock()
	defer o.pendingMu.Unlock()
	m := o.pendingNames()
	if name == "" {
		delete(m, machineID)
	} else {
		m[machineID] = name
	}
	b, _ := json.Marshal(m)
	o.st.set(kPendingNames, b)
}

// namePending names the machines approved under another name than the one
// they asked with, once they are online (run in the background).
func (o *Owner) namePending(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
		pending := o.pendingNames()
		if len(pending) == 0 || !o.Initialized() {
			continue
		}
		machines, err := o.ListMachines(ctx)
		if err != nil {
			continue
		}
		for _, m := range machines {
			name, ok := pending[m.MachineId]
			if !ok || !m.Online {
				continue
			}
			if _, err := o.admin(ctx, m.MachineId, func(c *identityv1.AdminCommand) {
				c.Command = &identityv1.AdminCommand_SetName{SetName: &identityv1.SetName{Name: name}}
			}); err == nil {
				o.setPendingName(m.MachineId, "")
			}
		}
	}
}

func (o *Owner) lookupPairing(ctx context.Context, code string) (*identityv1.PairingRequest, *localv1.PairingDetails, error) {
	ctl, _, err := o.control(ctx)
	if err != nil {
		return nil, nil, err
	}
	norm := identity.NormalizePairingCode(code)
	// Claims a request made without an owner; the owner typed its code here.
	res, err := ctl.ClaimPairingRequest(ctx, &relayv1.ClaimPairingRequestRequest{Code: norm})
	if err != nil {
		return nil, nil, err
	}
	return o.pairingDetails(norm, res.Request, res.ExpiresAt)
}

// clientConfirmed: a client request that reached this owner because the
// person said, signed in to their account, that it is theirs: a hosted
// center's account claimed it (through a pairing link, or a code typed in
// the app), or the center's MCP gateway made it after its consent page. Its
// requester shows no verification code; there is nothing to compare.
func clientConfirmed(pr *identityv1.PairingRequest) bool {
	return pr.Kind == identityv1.PairingKind_PAIRING_KIND_CLIENT && (pr.OwnerId == "" || pr.Custodian != "")
}

// pairingDetails checks a pairing request the relay returned for code and
// describes it for the owner.
func (o *Owner) pairingDetails(norm string, request *identityv1.Signed, expiresAt *timestamppb.Timestamp) (*identityv1.PairingRequest, *localv1.PairingDetails, error) {
	pr := &identityv1.PairingRequest{}
	if _, err := identity.SelfSigned(request, pr, func(m *identityv1.PairingRequest) []byte { return m.SubjectPublicKey }); err != nil {
		return nil, nil, connect.NewError(connect.CodeDataLoss, fmt.Errorf("pairing request signature: %w", err))
	}
	// The code is derived from the requester's key. If the relay swapped
	// the key, it no longer matches what the user typed.
	if identity.PairingCode(pr.Kind, pr.SubjectPublicKey) != norm {
		return nil, nil, connect.NewError(connect.CodeDataLoss, errors.New("the request returned for this code does not match it; the relay may be tampering"))
	}
	// An empty owner: a hosted center's account claimed the request, and
	// only this owner's tenant can see it. The requester checks the binding
	// with the verification code the app shows.
	if pr.OwnerId != o.ownerID && pr.OwnerId != "" {
		return nil, nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("pairing request is for a different owner"))
	}
	d := &localv1.PairingDetails{Kind: pr.Kind, Label: pr.Label, Hostname: pr.Hostname, Platform: pr.Platform,
		Fingerprint: identity.ShortFingerprint(pr.SubjectPublicKey), ExpiresAt: expiresAt, Code: norm,
		VerificationCode: identity.VerificationCode(pr.Kind, pr.SubjectPublicKey, o.ownerID), Custodian: pr.Custodian,
		Confirmed: clientConfirmed(pr)}
	// A device that scanned an invite: it types no digits; one shown here and still good proves the
	// request is the scanner's, so there is nothing to compare either.
	if scanned(pr) {
		d.Invited = true
		d.Confirmed = d.Confirmed || o.invitedBy(pr)
	}
	switch pr.Kind {
	case identityv1.PairingKind_PAIRING_KIND_MACHINE:
		d.SubjectId = identity.MachineID(pr.SubjectPublicKey)
	case identityv1.PairingKind_PAIRING_KIND_CLIENT:
		d.SubjectId = identity.ClientID(pr.SubjectPublicKey)
	case identityv1.PairingKind_PAIRING_KIND_DEVICE:
		d.SubjectId = identity.Fingerprint(pr.SubjectPublicKey)
	}
	return pr, d, nil
}

// LookupPairing finds the request with a code the person typed or scanned
// here. A machine's or a device's then has nothing to compare: the code
// comes from its key and pairingDetails checked the request against it, so
// the relay could not have swapped the key (docs/onboarding.md §5.4, §9.5).
func (o *Owner) LookupPairing(ctx context.Context, code string) (*localv1.PairingDetails, error) {
	pr, d, err := o.lookupPairing(ctx, code)
	if err == nil && (pr.Kind == identityv1.PairingKind_PAIRING_KIND_MACHINE || pr.Kind == identityv1.PairingKind_PAIRING_KIND_DEVICE) {
		o.mu.Lock()
		if o.byCode == nil {
			o.byCode = map[string]bool{}
		}
		o.byCode[d.Code] = true
		o.mu.Unlock()
		d.Confirmed = true
		o.kickScreens()
	}
	return d, err
}

// ListPairingRequests returns the requests waiting for this owner, as the
// replica last polled them, without those expired since.
func (o *Owner) ListPairingRequests(ctx context.Context) ([]*localv1.PairingDetails, error) {
	s, err := o.rep.use(ctx)
	if err != nil {
		return nil, err
	}
	if s.warm && !held(ctx) {
		select {
		case <-s.listed:
		case <-time.After(screenWait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	o.rep.mu.Lock()
	list, err := listed(&s.pairings)
	o.rep.mu.Unlock()
	// One the person looked up by its code here stays so (LookupPairing).
	o.mu.Lock()
	for _, d := range list {
		if o.byCode[d.Code] {
			d.Confirmed = true
		}
	}
	o.mu.Unlock()
	return slices.DeleteFunc(list, func(d *localv1.PairingDetails) bool {
		return d.ExpiresAt != nil && d.ExpiresAt.AsTime().Before(time.Now())
	}), err
}

// listPairingRequests asks the relay for the requests waiting for this
// owner. One the relay tampered with is left out (and logged), not shown.
func (o *Owner) listPairingRequests(ctx context.Context) ([]*localv1.PairingDetails, error) {
	ctl, _, err := o.control(ctx)
	if err != nil {
		return nil, err
	}
	res, err := ctl.ListPairingRequests(ctx, &relayv1.ListPairingRequestsRequest{})
	if err != nil {
		return nil, err
	}
	return o.pairingsFrom(res), nil
}

// pairingsFrom is the pairing requests the relay listed (ListPairingRequests,
// or WatchOwner). One the relay tampered with is left out (and logged).
func (o *Owner) pairingsFrom(res *relayv1.ListPairingRequestsResponse) []*localv1.PairingDetails {
	var out []*localv1.PairingDetails
	for _, p := range res.Pairings {
		_, d, err := o.pairingDetails(identity.NormalizePairingCode(p.Code), p.Request, p.ExpiresAt)
		if err != nil {
			o.log.Warn("pending pairing request left out", "code", p.Code, "err", err)
			continue
		}
		// With MCP connections off, a request for one is not the owner's to answer.
		if d.Custodian != "" && !o.mcpAllowed() {
			continue
		}
		out = append(out, d)
	}
	return out
}

// ApproveMachinePairing certifies a machine that asked to join. It returns
// the machine's id and, when the machine asked for them (a Mac joining as a
// machine only, whose owner id came from the center), the two digits the
// signer showed for the person to type there.
func (o *Owner) ApproveMachinePairing(ctx context.Context, code, name string) (string, string, error) {
	pr, _, err := o.lookupPairing(ctx, code)
	if err != nil {
		return "", "", err
	}
	if pr.Kind != identityv1.PairingKind_PAIRING_KIND_MACHINE {
		return "", "", connect.NewError(connect.CodeInvalidArgument, errors.New("this code belongs to an agent; use Add agent"))
	}
	// The machine names itself with the label it asked with; a different
	// name chosen here is set on it once it connects (a setting).
	defName := SanitizeMachineName(pr.Label)
	if strings.TrimSpace(name) == "" {
		name = defName
	} else {
		var err error
		if name, err = renameTo(name); err != nil {
			return "", "", err
		}
	}
	machines, err := o.ListMachines(ctx)
	if err != nil {
		return "", "", err
	}
	machineID := identity.MachineID(pr.SubjectPublicKey)
	taken := map[string]bool{}
	for _, n := range machines {
		if n.MachineId != machineID {
			taken[strings.ToLower(n.MachineName)] = true
		}
	}
	if taken[strings.ToLower(name)] {
		// The name it asked with is taken (two Macs both called "MacBook
		// Pro"): the next free one. A name chosen here must be free.
		if !strings.EqualFold(name, defName) {
			return "", "", connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("a machine named %q already exists", name))
		}
		name = freeName(name, taken)
	}
	if name != defName {
		o.setPendingName(machineID, name)
	}
	if pr.ConfirmMatch {
		ctx = withShowMatch(ctx)
	}
	o.mu.Lock()
	typed := o.byCode[identity.NormalizePairingCode(code)]
	o.mu.Unlock()
	if typed {
		ctx = withConfirmed(ctx)
	}
	signed, err := o.signRoot(ctx, &identityv1.MachineCert{OwnerId: o.ownerID, MachineId: machineID, MachinePublicKey: pr.SubjectPublicKey, IssuedAt: timestamppb.Now()})
	if err != nil {
		return "", "", err
	}
	ctl, _, err := o.control(ctx)
	if err != nil {
		return "", "", err
	}
	if _, err := ctl.CompletePairing(ctx, &relayv1.CompletePairingRequest{Code: identity.NormalizePairingCode(code), Credential: signed[0]}); err != nil {
		return "", "", err
	}
	match := ""
	if pr.ConfirmMatch {
		match = identity.JoinMatchCode(signed[0].Body)
	}
	return machineID, match, nil
}

// freeName is name with the first suffix ("-2", "-3", …) not taken
// (case-insensitively), within a machine name's MaxNameBytes.
func freeName(name string, taken map[string]bool) string {
	lowerTaken := make(map[string]bool, len(taken))
	for k, v := range taken {
		if v {
			lowerTaken[strings.ToLower(k)] = true
		}
	}
	for i := 2; ; i++ {
		suffix := fmt.Sprintf("-%d", i)
		base := name
		maxBase := machine.MaxNameBytes - len(suffix)
		for len(base) > maxBase {
			_, n := utf8.DecodeLastRuneInString(base)
			base = base[:len(base)-n]
		}
		base = strings.TrimRight(strings.TrimSpace(base), "-")
		cand := base + suffix
		if !lowerTaken[strings.ToLower(cand)] {
			return cand
		}
	}
}

func defaultSpec(spec *localv1.GrantSpec) *localv1.GrantSpec {
	s := proto.Clone(spec).(*localv1.GrantSpec)
	if len(s.MachineIds) == 0 {
		s.MachineIds = []string{"*"}
	}
	if len(s.ProjectIds) == 0 {
		s.ProjectIds = []string{"*"}
	}
	if len(s.Agents) == 0 {
		s.Agents = []string{"*"}
	}
	if s.TaskVisibility == identityv1.TaskVisibility_TASK_VISIBILITY_UNSPECIFIED {
		s.TaskVisibility = identityv1.TaskVisibility_TASK_VISIBILITY_OWN
	}
	if s.TtlDays == 0 {
		s.TtlDays = 30
	}
	if s.TtlDays > 90 {
		s.TtlDays = 90
	}
	return s
}

func grantFromSpec(base *identityv1.Grant, spec *localv1.GrantSpec) *identityv1.Grant {
	s := defaultSpec(spec)
	g := proto.Clone(base).(*identityv1.Grant)
	g.ClientLabel = s.Label
	g.MachineIds, g.ProjectIds, g.Agents = s.MachineIds, s.ProjectIds, s.Agents
	g.TaskVisibility, g.MaxConcurrentSessions = s.TaskVisibility, s.MaxConcurrentSessions
	g.MaxRuntimeMode = s.MaxRuntimeMode
	g.NotBefore = timestamppb.New(time.Now().Add(-time.Minute))
	g.ExpiresAt = timestamppb.New(time.Now().Add(time.Duration(s.TtlDays) * 24 * time.Hour))
	return g
}

func (o *Owner) ApproveClientPairing(ctx context.Context, code string, spec *localv1.GrantSpec) (string, string, error) {
	pr, _, err := o.lookupPairing(ctx, code)
	if err != nil {
		return "", "", err
	}
	if pr.Kind != identityv1.PairingKind_PAIRING_KIND_CLIENT {
		return "", "", connect.NewError(connect.CodeInvalidArgument, errors.New("this code belongs to a machine; use Add machine"))
	}
	if spec == nil {
		spec = &localv1.GrantSpec{}
	}
	if spec.Label == "" {
		spec.Label = pr.Label
	}
	if pr.Custodian != "" && !o.mcpAllowed() {
		return "", "", errMCPOff()
	}
	// An MCP connection works for its agent product the way the owner's app
	// does: it sees every session in its projects (and steers its own).
	if pr.Custodian != "" && spec.TaskVisibility == identityv1.TaskVisibility_TASK_VISIBILITY_UNSPECIFIED {
		spec.TaskVisibility = identityv1.TaskVisibility_TASK_VISIBILITY_ALL
	}
	base := &identityv1.Grant{OwnerId: o.ownerID, GrantId: "g_" + strings.ToLower(ulid.Make().String()), Version: 1,
		ClientId: identity.ClientID(pr.SubjectPublicKey), ClientPublicKey: pr.SubjectPublicKey, Custodian: pr.Custodian}
	g := grantFromSpec(base, spec)
	if clientConfirmed(pr) {
		ctx = withConfirmed(ctx)
	}
	signed, err := o.signRoot(ctx, g)
	if err != nil {
		return "", "", err
	}
	ctl, _, err := o.control(ctx)
	if err != nil {
		return "", "", err
	}
	if _, err := ctl.CompletePairing(ctx, &relayv1.CompletePairingRequest{Code: identity.NormalizePairingCode(code), Credential: signed[0]}); err != nil {
		return "", "", err
	}
	o.st.putGrant(signed[0], false)
	go o.refreshCards()
	return g.ClientId, g.GrantId, nil
}

// ---------------------------------------------------------------------------
// Machines.

// ListMachines lists the owner's machines as the relay knows them (see
// machines for the list with this device's own).
func (o *Owner) ListMachines(ctx context.Context) ([]*localv1.Machine, error) {
	ctl, _, err := o.control(ctx)
	if err != nil {
		return nil, err
	}
	res, err := ctl.ListMachines(ctx, &relayv1.ListMachinesRequest{})
	if err != nil {
		return nil, err
	}
	return o.machinesFrom(res), nil
}

// machinesFrom is the machines the relay listed (ListMachines, or
// WatchOwner) that are trustworthy, as this device shows them.
func (o *Owner) machinesFrom(res *relayv1.ListMachinesResponse) []*localv1.Machine {
	o.adoptChain(res.RootChain) // another device may have joined or left
	local := o.Status().LocalMachineId
	// What the relay last gave: a relay just started knows a machine's name
	// and when it was last online only once it is back (reported, lastSeen),
	// and the id is no name to show. One it last listed online was online
	// until about now, when the relay went.
	known := map[string]*localv1.Machine{}
	o.mu.Lock()
	for _, m := range o.lastMachines {
		known[m.MachineId] = m
	}
	o.mu.Unlock()
	wasOnline := o.seenOnline()
	var out []*localv1.Machine
	for _, e := range res.Machines {
		nc, _, err := o.trust.VerifyMachineCert(e.MachineCert)
		if err != nil {
			continue // not trustworthy; never shown
		}
		name := e.Name // as the machine reports it
		if pending, ok := o.pendingNames()[nc.MachineId]; ok {
			name = pending // set on it shortly (namePending)
		}
		k := known[nc.MachineId]
		if name == "" && k != nil {
			name = k.MachineName
		}
		if name == "" {
			name = nc.MachineId
		}
		seen := e.LastSeen
		if seen == nil && !e.Online {
			if slices.Contains(wasOnline, nc.MachineId) {
				seen = timestamppb.Now()
			} else if k != nil {
				seen = k.LastSeen
			}
		}
		out = append(out, &localv1.Machine{MachineId: nc.MachineId, MachineName: name, Online: e.Online, LastSeen: seen, Version: e.Version,
			Local: nc.MachineId == local, DeviceKeyId: nc.DeviceKeyId})
	}
	slices.SortFunc(out, func(a, b *localv1.Machine) int { return compareMachineNames(a.MachineName, b.MachineName) })
	return out
}

// local is this device's own machine, in process, when it runs one: what
// concerns this Mac never goes through the relay.
func (o *Owner) local() *machine.Local {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.localMachine == nil {
		return nil
	}
	return o.localMachine.Local()
}

// machines lists the owner's machines: this device's own from in process,
// with its state (Online: whether the relay can reach it), and the others
// as the replica last polled them from the relay (see listedMachines).
func (o *Owner) machines(ctx context.Context) ([]*localv1.Machine, error) {
	if o.localOnly() {
		if l := o.local(); l != nil {
			info := l.Info()
			return []*localv1.Machine{{
				MachineId:   info.MachineId,
				MachineName: info.MachineName,
				Online:      true,
				Version:     machine.Version,
				Local:       true,
				Status:      info.Status,
				Tunnel:      &localv1.TunnelHealth{Phase: "ready", Path: "local"},
			}}, nil
		}
		return nil, o.requireInit()
	}
	s, err := o.rep.use(ctx)
	if err != nil {
		return nil, err
	}
	o.rep.mu.Lock()
	listed, err := listed(&s.machines)
	o.rep.mu.Unlock()
	if held(ctx) {
		err = nil // a screen shows them as last listed, offline (keepListed), whether or not the relay answers now
	}
	return o.withLocal(listed, err)
}

// listedMachines lists the owner's machines as the relay knows them. Without
// the relay, they are as it last listed them, offline, with its error.
func (o *Owner) listedMachines(ctx context.Context) ([]*localv1.Machine, error) {
	return o.keepListed(o.ListMachines(ctx))
}

// keepListed keeps what the relay listed, offline, for when it cannot be
// reached; then (err) it is what it last listed.
func (o *Owner) keepListed(listed []*localv1.Machine, err error) ([]*localv1.Machine, error) {
	o.mu.Lock()
	if err == nil {
		var off []*localv1.Machine
		var online []string
		for _, m := range listed {
			x := proto.CloneOf(m)
			x.Online = false
			off = append(off, x)
			if m.Online && !m.Local {
				online = append(online, m.MachineId)
			}
		}
		kept := &localv1.ListMachinesResponse{Machines: off}
		if !proto.Equal(kept, &localv1.ListMachinesResponse{Machines: o.lastMachines}) {
			b, _ := proto.Marshal(kept)
			o.st.set(kLastMachines, b)
		}
		o.lastMachines = off
		if v := strings.Join(online, ","); v != o.seen {
			o.seen = v
			o.st.set(kSeenOnline, []byte(v)) // for the next start's first connection (seenOnline)
		}
	} else {
		for _, m := range o.lastMachines {
			listed = append(listed, proto.CloneOf(m))
		}
	}
	o.mu.Unlock()
	return listed, err
}

// seenOnline is the other machines the relay last listed online (kept from
// the last start too): a new relay connection begins the end-to-end
// handshakes with them at once, ahead of the list that names them.
func (o *Owner) seenOnline() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.seen == "" {
		return nil
	}
	return strings.Split(o.seen, ",")
}

// withLocal adds this device's own machine to the machines the relay
// listed; with it, the relay not answering is no error.
func (o *Owner) withLocal(listed []*localv1.Machine, err error) ([]*localv1.Machine, error) {
	l := o.local()
	if l == nil {
		return listed, err
	}
	info := l.Info()
	me := &localv1.Machine{MachineId: info.MachineId, MachineName: info.MachineName, Online: l.Connected(), Version: machine.Version, Local: true, Status: info.Status}
	out := []*localv1.Machine{me}
	for _, m := range listed {
		if m.MachineId == me.MachineId {
			me.LastSeen, me.DeviceKeyId = m.LastSeen, m.DeviceKeyId
		} else {
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(a, b *localv1.Machine) int { return compareMachineNames(a.MachineName, b.MachineName) })
	return out, nil
}

// machineStatus gives each other online machine its state (coding agents,
// sessions, pausing), which the relay does not know, as the replica follows
// it end to end. One not followed (yet) is left without one.
func (o *Owner) machineStatus(machines []*localv1.Machine) {
	o.rep.feeds(func(feeds map[string]*feed) {
		for _, n := range machines {
			if f := feeds[n.MachineId]; n.Online && !n.Local && f != nil && f.ready { // this device's own has its state already
				n.Status = f.status
			}
		}
	})
}

func (o *Owner) findMachine(ctx context.Context, idOrName string) (*localv1.Machine, error) {
	machines, err := o.machines(ctx)
	if err != nil {
		return nil, err
	}
	for _, n := range machines {
		if n.MachineId == idOrName || n.MachineName == idOrName {
			return n, nil
		}
	}
	for _, n := range machines {
		if strings.EqualFold(n.MachineName, idOrName) {
			return n, nil
		}
	}
	return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no machine %q", idOrName))
}

// admin sends a machine an admin command. Settings (projects, pausing, name,
// agent defaults) grant nothing and go without a root signature, over this trusted
// device's own connection; anything else is signed (Touch ID).
func (o *Owner) admin(ctx context.Context, machineID string, build func(*identityv1.AdminCommand)) (string, error) {
	o.mu.Lock()
	ownerID := o.ownerID
	o.mu.Unlock()
	cmd := &identityv1.AdminCommand{OwnerId: ownerID, CommandId: identity.RandomCode(16), TargetMachineId: machineID,
		ExpiresAt: timestamppb.New(time.Now().Add(5 * time.Minute))}
	build(cmd)
	req := &machinev1.ApplyAdminCommandRequest{}
	switch cmd.Command.(type) {
	case *identityv1.AdminCommand_AddProject, *identityv1.AdminCommand_RemoveProject, *identityv1.AdminCommand_SetPaused, *identityv1.AdminCommand_SetName,
		*identityv1.AdminCommand_SetAgentDefaults, *identityv1.AdminCommand_SetAgentEnabled, *identityv1.AdminCommand_SetNetworkProxy,
		*identityv1.AdminCommand_CreateFolder, *identityv1.AdminCommand_SetMaxRuntimeMode, *identityv1.AdminCommand_SetWorkspacePolicy,
		*identityv1.AdminCommand_SetScreenPolicy, *identityv1.AdminCommand_UpdateMachine:
		if l := o.local(); l != nil && l.MachineID() == machineID {
			return l.ApplySettings(ctx, build) // this device's own machine, in process
		}
		req.Settings = cmd
	default:
		signed, err := o.signRoot(ctx, cmd)
		if err != nil {
			return "", err
		}
		req.Command = signed[0]
	}
	c, err := o.relay(ctx)
	if err != nil {
		return "", err
	}
	n, err := c.Machine(ctx, machineID)
	if err != nil {
		return "", connect.NewError(connect.CodeUnavailable, err)
	}
	res, err := n.Admin.ApplyAdminCommand(ctx, req)
	if err != nil {
		c.ForgetMachine(n)
		return "", olderMachine(err)
	}
	return res.Message, nil
}

// machineClient reaches a machine end to end over this device's connection.
func (o *Owner) machineClient(ctx context.Context, machineID string) (*peer.Machine, error) {
	c, err := o.relay(ctx)
	if err != nil {
		return nil, err
	}
	n, err := c.Machine(ctx, machineID)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, err)
	}
	return n, nil
}

// RecheckAgents has a machine check its coding agents now (Check Again), or
// with updates look up the providers' latest releases, and waits for it; the
// new state then reaches this device's replica.
func (o *Owner) RecheckAgents(ctx context.Context, machineID string, withLimits, updates bool) error {
	n, err := o.machineClient(ctx, machineID)
	if err != nil {
		return err
	}
	_, err = n.Info.GetInfo(ctx, &machinev1.GetInfoRequest{Recheck: !updates, Limits: withLimits, Updates: updates})
	return err
}

// MachineRepos lists a machine's git repositories for Add a Project; this
// device's own machine is searched in process.
func (o *Owner) MachineRepos(ctx context.Context, machineID, under string) ([]*machinev1.Repo, error) {
	if l := o.local(); l != nil && l.MachineID() == machineID {
		if under != "" {
			return machine.ReposUnder(ctx, under)
		}
		return l.FindRepos(ctx), nil
	}
	n, err := o.machineClient(ctx, machineID)
	if err != nil {
		return nil, err
	}
	res, err := n.Admin.ListRepos(ctx, &machinev1.ListReposRequest{Under: under})
	if err != nil {
		return nil, err
	}
	return res.Repos, nil
}

// MachineFolders lists the folders in one of a machine's folders, for Add a
// Project; this device's own machine is read in process.
func (o *Owner) MachineFolders(ctx context.Context, machineID, path string, hidden bool) (*machinev1.ListFoldersResponse, error) {
	if l := o.local(); l != nil && l.MachineID() == machineID {
		return machine.ListFolders(path, hidden)
	}
	n, err := o.machineClient(ctx, machineID)
	if err != nil {
		return nil, err
	}
	return n.Admin.ListFolders(ctx, &machinev1.ListFoldersRequest{Path: path, Hidden: hidden})
}

// TestMachineAgent runs Test with a coding agent on a machine.
func (o *Owner) TestMachineAgent(ctx context.Context, machineID, agent string) (*machinev1.TestAgentResponse, error) {
	if l := o.local(); l != nil && l.MachineID() == machineID {
		return l.TestAgent(ctx, agent)
	}
	n, err := o.machineClient(ctx, machineID)
	if err != nil {
		return nil, err
	}
	return n.Admin.TestAgent(ctx, &machinev1.TestAgentRequest{Agent: agent})
}

// TestNetworkProxy probes outbound connectivity through a draft or system proxy
// configuration on a machine.
func (o *Owner) TestNetworkProxy(ctx context.Context, machineID, agent string, cfg *identityv1.NetworkProxyConfig) (*machinev1.TestNetworkProxyResponse, error) {
	if l := o.local(); l != nil && (machineID == "" || l.MachineID() == machineID) {
		return l.TestNetworkProxy(ctx, agent, cfg)
	}
	n, err := o.machineClient(ctx, machineID)
	if err != nil {
		return nil, err
	}
	res, err := n.Admin.TestNetworkProxy(ctx, &machinev1.TestNetworkProxyRequest{Agent: agent, Config: cfg})
	return res, olderMachine(err)
}

// MachineWorkspaces lists a machine's sessions' checkouts
// (docs/settings-environments.md §5.7); this device's own in process.
func (o *Owner) MachineWorkspaces(ctx context.Context, machineID string, cached bool) (*machinev1.ListWorkspacesResponse, error) {
	if l := o.local(); l != nil && l.MachineID() == machineID {
		return l.ListWorkspaces(ctx, cached)
	}
	n, err := o.machineClient(ctx, machineID)
	if err != nil {
		return nil, err
	}
	res, err := n.Admin.ListWorkspaces(ctx, &machinev1.ListWorkspacesRequest{Cached: cached})
	return res, olderMachine(err)
}

// ReleaseMachineWorkspaces releases sessions' checkouts on a machine.
func (o *Owner) ReleaseMachineWorkspaces(ctx context.Context, machineID string, ids []string, force, compactData bool) (*machinev1.ReleaseWorkspacesResponse, error) {
	return o.ReleaseMachineWorkspacesReq(ctx, machineID, &machinev1.ReleaseWorkspacesRequest{
		SessionIds:  ids,
		Force:       force,
		CompactData: compactData,
	})
}

// ReleaseMachineWorkspacesReq forwards a full workspace release / async cleanup request to a machine.
func (o *Owner) ReleaseMachineWorkspacesReq(ctx context.Context, machineID string, req *machinev1.ReleaseWorkspacesRequest) (*machinev1.ReleaseWorkspacesResponse, error) {
	if l := o.local(); l != nil && l.MachineID() == machineID {
		return l.ReleaseWorkspacesReq(ctx, req), nil
	}
	n, err := o.machineClient(ctx, machineID)
	if err != nil {
		return nil, err
	}
	res, err := n.Admin.ReleaseWorkspaces(ctx, req)
	return res, olderMachine(err)
}

// SetWorkspacePolicy has a machine release idle checkouts by itself, or not:
// a setting.
func (o *Owner) SetWorkspacePolicy(ctx context.Context, machineID string, autoRelease bool) error {
	_, err := o.admin(ctx, machineID, func(c *identityv1.AdminCommand) {
		c.Command = &identityv1.AdminCommand_SetWorkspacePolicy{SetWorkspacePolicy: &identityv1.SetWorkspacePolicy{AutoRelease: autoRelease}}
	})
	return err
}

// SetScreenPolicy turns Remote Desktop on or off for a machine: a setting.
func (o *Owner) SetScreenPolicy(ctx context.Context, machineID string, enabled bool) error {
	_, err := o.admin(ctx, machineID, func(c *identityv1.AdminCommand) {
		c.Command = &identityv1.AdminCommand_SetScreenPolicy{SetScreenPolicy: &identityv1.SetScreenPolicy{Enabled: enabled}}
	})
	return err
}

// RenameMachine gives a machine another name: a setting, sent over this
// device's own connection (no Touch ID).
func (o *Owner) RenameMachine(ctx context.Context, machineID, name string) error {
	name, err := renameTo(name)
	if err != nil {
		return err
	}
	n, err := o.findMachine(ctx, machineID)
	if err != nil {
		return err
	}
	machines, err := o.machines(ctx)
	if err != nil {
		return err
	}
	for _, m := range machines {
		if strings.EqualFold(m.MachineName, name) && m.MachineId != n.MachineId {
			return connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("a machine named %q already exists", name))
		}
	}
	_, err = o.admin(ctx, n.MachineId, func(c *identityv1.AdminCommand) {
		c.Command = &identityv1.AdminCommand_SetName{SetName: &identityv1.SetName{Name: name}}
	})
	return err
}

func (o *Owner) SetMachinePaused(ctx context.Context, machineID string, paused bool) error {
	_, err := o.admin(ctx, machineID, func(c *identityv1.AdminCommand) {
		c.Command = &identityv1.AdminCommand_SetPaused{SetPaused: &identityv1.SetPaused{Paused: paused}}
	})
	return err
}

// UpdateMachine asks a machine to update Hermesh to the latest signed release
// (now, or once idle): a setting (no Touch ID).
func (o *Owner) UpdateMachine(ctx context.Context, machineID string, whenIdle bool) error {
	_, err := o.admin(ctx, machineID, func(c *identityv1.AdminCommand) {
		c.Command = &identityv1.AdminCommand_UpdateMachine{UpdateMachine: &identityv1.UpdateMachine{WhenIdle: whenIdle}}
	})
	return err
}

// ReportLocalUpdate reports the desktop app updater's available version or
// remote-update outcome to its local hermeshd.
func (o *Owner) ReportLocalUpdate(availableVersion, requestID, phase, errMsg string) {
	if u := o.cfg.MachineConfig.Updater; u != nil {
		u.ReportLocal(availableVersion, requestID, phase, errMsg)
	}
}

// SetAgentDefaults sets what a coding agent's sessions on a machine run
// with when the client names no model: a setting (no Touch ID).
func (o *Owner) SetAgentDefaults(ctx context.Context, machineID string, d *identityv1.AgentDefaults) error {
	_, err := o.admin(ctx, machineID, func(c *identityv1.AdminCommand) {
		c.Command = &identityv1.AdminCommand_SetAgentDefaults{SetAgentDefaults: d}
	})
	return err
}

// SetAgentEnabled turns a coding agent provider on or off on a machine: a
// setting (no Touch ID).
func (o *Owner) SetAgentEnabled(ctx context.Context, machineID, agent string, enabled bool) error {
	_, err := o.admin(ctx, machineID, func(c *identityv1.AdminCommand) {
		c.Command = &identityv1.AdminCommand_SetAgentEnabled{SetAgentEnabled: &identityv1.SetAgentEnabled{Agent: agent, Enabled: enabled}}
	})
	return err
}

// SetNetworkProxy configures a machine's default workload proxy or a provider
// exception: a setting (no Touch ID).
func (o *Owner) SetNetworkProxy(ctx context.Context, machineID, agent string, cfg *identityv1.NetworkProxyConfig) error {
	_, err := o.admin(ctx, machineID, func(c *identityv1.AdminCommand) {
		c.Command = &identityv1.AdminCommand_SetNetworkProxy{SetNetworkProxy: &identityv1.SetNetworkProxy{Agent: agent, Config: cfg}}
	})
	return err
}

// RemoveMachine removes a machine; with eraseHer, Her's data there is
// erased first (docs/her-server.md §5.6), which needs the machine to answer:
// otherwise nothing is removed.
func (o *Owner) RemoveMachine(ctx context.Context, machineID string, eraseHer bool) error {
	ctl, _, err := o.control(ctx)
	if err != nil {
		return err
	}
	if eraseHer {
		if err := o.SetHer(ctx, machineID, false, true); err != nil {
			return err
		}
	}
	// Her on that machine goes with it (docs/her-mesh.md §3.5).
	her := o.herGrants(ctx, machineID)
	if _, err := ctl.Revoke(ctx, &relayv1.RevokeRequest{Revocations: &identityv1.RevocationList{OwnerId: o.ownerID, RevokedMachineIds: []string{machineID}, RevokedGrantIds: her}}); err != nil {
		return err
	}
	for _, id := range her {
		o.st.setRevoked(id)
	}
	o.forgetHer(machineID)
	if o.Status().LocalMachineId == machineID {
		o.SetLocalMachine(ctx, false, "")
	}
	return nil
}

func (o *Owner) AddProject(ctx context.Context, req *localv1.AddProjectRequest) error {
	_, err := o.admin(ctx, req.MachineId, func(c *identityv1.AdminCommand) {
		c.Command = &identityv1.AdminCommand_AddProject{AddProject: &identityv1.AddProject{ProjectId: req.ProjectId, Path: req.Path, DefaultBaseRef: req.DefaultBaseRef, Workspace: req.Workspace,
			Description: req.Description}}
	})
	return err
}

func (o *Owner) RemoveProject(ctx context.Context, machineID, projectID string) error {
	_, err := o.admin(ctx, machineID, func(c *identityv1.AdminCommand) {
		c.Command = &identityv1.AdminCommand_RemoveProject{RemoveProject: &identityv1.RemoveProject{ProjectId: projectID}}
	})
	return err
}

// onlineMachines returns the machines that can be reached (optionally just
// one): this device's own always, the others when online.
func (o *Owner) onlineMachines(ctx context.Context, only string) ([]*localv1.Machine, []*localv1.Unreachable, error) {
	machines, err := o.machines(ctx)
	if err != nil {
		return nil, nil, err
	}
	on, off := onlineMachinesFrom(machines, only)
	return on, off, nil
}

func onlineMachinesFrom(machines []*localv1.Machine, only string) ([]*localv1.Machine, []*localv1.Unreachable) {
	var on []*localv1.Machine
	var off []*localv1.Unreachable
	for _, n := range machines {
		if only != "" && n.MachineId != only && !strings.EqualFold(n.MachineName, only) {
			continue
		}
		if n.Online || n.Local {
			on = append(on, n)
		} else {
			off = append(off, &localv1.Unreachable{MachineId: n.MachineId, MachineName: n.MachineName, Error: "offline"})
		}
	}
	return on, off
}

// fanOut runs remote on each machine over the relay, and local on this
// device's own in process (skipped when nil); the machines it fails on come
// back unreachable.
func (o *Owner) fanOut(ctx context.Context, machines []*localv1.Machine, local func(l *machine.Local, meta *localv1.Machine) error,
	remote func(ctx context.Context, n *peer.Machine, meta *localv1.Machine) error) ([]*localv1.Unreachable, error) {
	byID := map[string]*localv1.Machine{}
	var ids []string
	var bad []*localv1.Unreachable
	for _, n := range machines {
		if !n.Local {
			byID[n.MachineId] = n
			ids = append(ids, n.MachineId)
			continue
		}
		if l := o.local(); local != nil && l != nil {
			if err := local(l, n); err != nil {
				bad = append(bad, &localv1.Unreachable{MachineId: n.MachineId, MachineName: n.MachineName, Error: err.Error()})
			}
		}
	}
	if len(ids) == 0 {
		return bad, nil
	}
	c, err := o.relay(ctx)
	if err != nil {
		return bad, err
	}
	errs := c.FanOut(ctx, ids, func(ctx context.Context, pn *peer.Machine) error { return remote(ctx, pn, byID[pn.MachineID]) })
	for id, err := range errs {
		bad = append(bad, &localv1.Unreachable{MachineId: id, MachineName: byID[id].MachineName, Error: err.Error()})
	}
	return bad, nil
}

func (o *Owner) ListProjects(ctx context.Context, machineID string) (*localv1.ListProjectsResponse, error) {
	on, off, err := o.onlineMachines(ctx, machineID)
	if err != nil {
		return nil, err
	}
	return o.listProjectsOnline(ctx, on, off)
}

func (o *Owner) listProjectsForMachines(ctx context.Context, machines []*localv1.Machine, machineID string) (*localv1.ListProjectsResponse, error) {
	on, off := onlineMachinesFrom(machines, machineID)
	return o.listProjectsOnline(ctx, on, off)
}

func (o *Owner) listProjectsOnline(ctx context.Context, on []*localv1.Machine, off []*localv1.Unreachable) (*localv1.ListProjectsResponse, error) {
	var mu sync.Mutex
	out := &localv1.ListProjectsResponse{Unreachable: off}
	// The followed machines' projects are in the replica; the others are asked.
	var ask []*localv1.Machine
	o.rep.feeds(func(feeds map[string]*feed) {
		for _, n := range on {
			switch f := feeds[n.MachineId]; {
			case !n.Local && f != nil && (f.ready || held(ctx)):
				out.Projects = append(out.Projects, f.projects...) // as last known, when not followed now
			case n.Local || !held(ctx):
				ask = append(ask, n)
			}
		}
	})
	add := func(res *machinev1.ListProjectsResponse, meta *localv1.Machine) {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range res.Projects {
			out.Projects = append(out.Projects, localProject(meta.MachineId, p))
		}
	}
	bad, err := o.fanOut(ctx, ask, func(l *machine.Local, meta *localv1.Machine) error {
		res, err := l.ListProjects(ctx)
		if err == nil {
			add(res, meta)
		}
		return err
	}, func(ctx context.Context, n *peer.Machine, meta *localv1.Machine) error {
		res, err := n.Info.ListProjects(ctx, &machinev1.ListProjectsRequest{})
		if err == nil {
			add(res, meta)
		}
		return err
	})
	out.Unreachable = append(out.Unreachable, bad...)
	return out, err
}

// ---------------------------------------------------------------------------
// Agents.

func specFromGrant(g *identityv1.Grant) *localv1.GrantSpec {
	ttl := uint32(0)
	if g.ExpiresAt != nil && g.NotBefore != nil {
		ttl = uint32(g.ExpiresAt.AsTime().Sub(g.NotBefore.AsTime()).Hours()/24 + 0.5)
	}
	return &localv1.GrantSpec{Label: g.ClientLabel, MachineIds: g.MachineIds, ProjectIds: g.ProjectIds, Agents: g.Agents,
		TaskVisibility: g.TaskVisibility, TtlDays: ttl, MaxConcurrentSessions: g.MaxConcurrentSessions, MaxRuntimeMode: g.MaxRuntimeMode}
}

// ListClients lists the owner's agents, as the replica last polled them.
func (o *Owner) ListClients(ctx context.Context) ([]*localv1.Client, error) {
	if o.localOnly() {
		if l := o.local(); l != nil {
			return o.standaloneClients(l), nil
		}
	}
	if !o.Initialized() {
		return nil, o.requireInit()
	}
	s, err := o.rep.use(ctx)
	if err != nil {
		return nil, err
	}
	o.rep.mu.Lock()
	list, err := listed(&s.clients)
	names := make(map[string]string, len(s.machines.list))
	for _, m := range s.machines.list {
		names[m.MachineId] = m.MachineName
	}
	o.rep.mu.Unlock()
	if err != nil && held(ctx) { // a screen shows them as last listed while the relay is away
		if len(list) == 0 {
			list = o.keptClients()
		}
		err = nil
	}
	o.mu.Lock()
	if m := o.localMachine; m != nil {
		names[m.MachineID()] = m.Name()
	}
	o.mu.Unlock()
	displayHerNames(list, names)
	return list, err
}

// Only change the display copy. Keep the signed label in Spec and the
// offline cache, and leave agents with a custom name alone.
func displayHerNames(clients []*localv1.Client, names map[string]string) {
	for _, c := range clients {
		if c.HerMachineId == "" || (c.Label != "Her" && !strings.HasPrefix(c.Label, "Her on ")) {
			continue
		}
		if name := names[c.HerMachineId]; name != "" && name != c.HerMachineId {
			c.Label = "Her on " + name
		}
	}
	slices.SortFunc(clients, func(a, b *localv1.Client) int { return strings.Compare(a.Label, b.Label) })
}

func (o *Owner) standaloneClients(l *machine.Local) []*localv1.Client {
	info := l.Info()
	var out []*localv1.Client
	her := info.GetStatus().GetHer()
	if her.GetEnabled() && len(her.GetClientPublicKey()) > 0 {
		pub := her.GetClientPublicKey()
		out = append(out, &localv1.Client{
			ClientId:     identity.ClientID(pub),
			GrantId:      "g_local_her",
			Label:        "Her",
			Fingerprint:  identity.ShortFingerprint(pub),
			GrantVersion: 1,
			Online:       her.GetRunning(),
			HerMachineId: info.MachineId,
			Spec: &localv1.GrantSpec{
				Label:          "Her",
				MachineIds:     []string{"*"},
				ProjectIds:     []string{"*"},
				Agents:         []string{"*"},
				TaskVisibility: identityv1.TaskVisibility_TASK_VISIBILITY_ALL,
			},
		})
	}
	displayHerNames(out, map[string]string{info.MachineId: info.MachineName})
	return out
}

// listClients asks the relay for the owner's agents.
func (o *Owner) listClients(ctx context.Context) ([]*localv1.Client, error) {
	ctl, _, err := o.control(ctx)
	if err != nil {
		return nil, err
	}
	res, err := ctl.ListClients(ctx, &relayv1.ListClientsRequest{})
	if err != nil {
		return nil, err
	}
	return o.keepClients(o.clientsFrom(res)), nil
}

// keepClients keeps the agents the relay listed, for when it cannot be
// reached (lastClients).
func (o *Owner) keepClients(list []*localv1.Client) []*localv1.Client {
	o.mu.Lock()
	defer o.mu.Unlock()
	kept := &localv1.ListClientsResponse{Clients: list}
	if !proto.Equal(kept, &localv1.ListClientsResponse{Clients: o.lastClients}) {
		b, _ := proto.Marshal(kept)
		o.st.set(kLastClients, b)
		o.lastClients = list
	}
	return list
}

// keptClients is the agents as the relay last listed them.
func (o *Owner) keptClients() []*localv1.Client {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]*localv1.Client, 0, len(o.lastClients))
	for _, c := range o.lastClients {
		out = append(out, proto.CloneOf(c))
	}
	return out
}

// clientsFrom is the agents the relay listed (ListClients, or WatchOwner)
// whose grants this owner signed.
func (o *Owner) clientsFrom(res *relayv1.ListClientsResponse) []*localv1.Client {
	byGrant := map[string]*localv1.Client{}
	var out []*localv1.Client
	for _, c := range res.Clients {
		g, _, err := o.trust.VerifyGrant(c.Grant, time.Now())
		expired := false
		if err != nil {
			// Expired grants still show up so they can be renewed.
			g = &identityv1.Grant{}
			if identity.Unverified(c.Grant, g) != nil || g.OwnerId != o.ownerID {
				continue
			}
			expired = true
		}
		a := &localv1.Client{ClientId: g.ClientId, GrantId: g.GrantId, Label: g.ClientLabel, Fingerprint: identity.ShortFingerprint(g.ClientPublicKey),
			Spec: specFromGrant(g), GrantVersion: g.Version, ExpiresAt: g.ExpiresAt, Online: c.Online && !expired, LastSeen: c.LastSeen, Revoked: c.Revoked,
			Custodian: g.Custodian, Icon: g.ClientIcon, Image: g.ClientImage, HerMachineId: g.HerMachineId}
		if len(c.MachineIds) > 0 { // without removed machines; an update signs them away
			a.Spec.MachineIds = c.MachineIds
		}
		if prev := byGrant[g.GrantId]; prev == nil || prev.GrantVersion < a.GrantVersion {
			byGrant[g.GrantId] = a
		}
	}
	for _, a := range byGrant {
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b *localv1.Client) int { return strings.Compare(a.Label, b.Label) })
	return out
}

func (o *Owner) latestGrant(ctx context.Context, grantID string) (*identityv1.Grant, error) {
	ctl, _, err := o.control(ctx)
	if err != nil {
		return nil, err
	}
	res, err := ctl.ListClients(ctx, &relayv1.ListClientsRequest{})
	if err != nil {
		return nil, err
	}
	var best *identityv1.Grant
	for _, c := range res.Clients {
		g := &identityv1.Grant{}
		if identity.Unverified(c.Grant, g) != nil || g.GrantId != grantID {
			continue
		}
		if best == nil || g.Version > best.Version {
			best = g
		}
	}
	if best == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no agent with grant %s", grantID))
	}
	return best, nil
}

// UpdateClient re-issues the grant with a new spec. Older versions are
// invalidated immediately (they may have been more permissive).
func (o *Owner) UpdateClient(ctx context.Context, grantID string, spec *localv1.GrantSpec) (uint64, []*localv1.MachineAck, error) {
	cur, err := o.latestGrant(ctx, grantID)
	if err != nil {
		return 0, nil, err
	}
	if cur.HerMachineId != "" {
		// docs/her-mesh.md §3.2: it has no scope and no expiry to change.
		return 0, nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("Her's access is whole and doesn't expire: turn Her off to end it"))
	}
	return o.publishGrant(ctx, grantFromSpec(cur, spec), cur.Version)
}

// RenameClient gives an agent another name: its grant, signed again with
// the label alone changed (what it may use, and until when, stay).
// RenameClient gives a grant a new name and, when icon is not nil, a new
// icon (an image with "image").
func (o *Owner) RenameClient(ctx context.Context, grantID, label string, icon *string, img []byte) (uint64, error) {
	label = strings.Join(strings.FieldsFunc(label, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if label == "" || len(label) > 64 {
		return 0, connect.NewError(connect.CodeInvalidArgument, errors.New("a name is 1 to 64 bytes"))
	}
	if icon != nil {
		if !grantIcons.MatchString(*icon) {
			return 0, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unknown icon %q", *icon))
		}
		if *icon != "image" {
			img = nil
		} else if len(img) == 0 {
			return 0, connect.NewError(connect.CodeInvalidArgument, errors.New("the icon \"image\" needs a picture"))
		} else {
			var err error
			if img, err = grantImage(img); err != nil {
				return 0, err
			}
		}
	}
	cur, err := o.latestGrant(ctx, grantID)
	if err != nil {
		return 0, err
	}
	g := proto.Clone(cur).(*identityv1.Grant)
	g.ClientLabel = label
	if icon != nil {
		g.ClientIcon, g.ClientImage = *icon, img
	}
	v, _, err := o.publishGrant(ctx, g, cur.Version)
	return v, err
}

// publishGrant signs g as the version after cur and publishes it; machines
// then take no older one.
func (o *Owner) publishGrant(ctx context.Context, g *identityv1.Grant, cur uint64) (uint64, []*localv1.MachineAck, error) {
	grantID := g.GrantId
	g.Version = cur + 1
	if g.Custodian != "" && !o.mcpAllowed() {
		return 0, nil, errMCPOff()
	}
	signed, err := o.signRoot(ctx, g)
	if err != nil {
		return 0, nil, err
	}
	ctl, _, err := o.control(ctx)
	if err != nil {
		return 0, nil, err
	}
	if _, err := ctl.PublishGrant(ctx, &relayv1.PublishGrantRequest{Grant: signed[0]}); err != nil {
		return 0, nil, err
	}
	o.st.putGrant(signed[0], false)
	go o.refreshCards()
	acks, err := o.revoke(ctx, &identityv1.RevocationList{OwnerId: o.ownerID, MinGrantVersions: map[string]uint64{grantID: g.Version}})
	return g.Version, acks, err
}

func (o *Owner) RevokeClient(ctx context.Context, grantID string) ([]*localv1.MachineAck, error) {
	acks, err := o.revoke(ctx, &identityv1.RevocationList{OwnerId: o.ownerID, RevokedGrantIds: []string{grantID}})
	if err == nil {
		o.st.setRevoked(grantID)
	}
	return acks, err
}

// revoke tells the relay (which disconnects affected peers at once) and
// then pushes the list to every online machine over E2E, so a relay that
// swallows revocations is noticed.
func (o *Owner) revoke(ctx context.Context, r *identityv1.RevocationList) ([]*localv1.MachineAck, error) {
	ctl, _, err := o.control(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := ctl.Revoke(ctx, &relayv1.RevokeRequest{Revocations: r}); err != nil {
		return nil, err
	}
	machines, err := o.machines(ctx)
	if err != nil {
		return nil, err
	}
	var on, directOnly []*localv1.Machine
	var acks []*localv1.MachineAck
	for _, n := range machines {
		switch {
		case n.Online || n.Local:
			on = append(on, n)
		case o.canReachDirect(n.MachineId):
			directOnly = append(directOnly, n)
		default:
			acks = append(acks, &localv1.MachineAck{MachineId: n.MachineId, MachineName: n.MachineName, Error: "offline; it will apply the change when it reconnects"})
		}
	}
	var mu sync.Mutex
	applied := func(meta *localv1.Machine) {
		mu.Lock()
		acks = append(acks, &localv1.MachineAck{MachineId: meta.MachineId, MachineName: meta.MachineName, Ok: true})
		mu.Unlock()
	}
	pushLocal := func(l *machine.Local, meta *localv1.Machine) error {
		l.PushRevocations(r, o.trust.RootChain())
		applied(meta)
		return nil
	}
	pushRemote := func(ctx context.Context, n *peer.Machine, meta *localv1.Machine) error {
		_, err := n.Admin.PushRevocations(ctx, &machinev1.PushRevocationsRequest{Revocations: r, RootChain: o.trust.RootChain()})
		if err == nil {
			applied(meta)
		}
		return err
	}
	bad, err := o.fanOut(ctx, on, pushLocal, pushRemote)
	for _, b := range bad {
		acks = append(acks, &localv1.MachineAck{MachineId: b.MachineId, MachineName: b.MachineName, Error: b.Error})
	}
	if len(directOnly) > 0 {
		dctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		badDirect, _ := o.fanOut(dctx, directOnly, pushLocal, pushRemote)
		cancel()
		for _, b := range badDirect {
			acks = append(acks, &localv1.MachineAck{MachineId: b.MachineId, MachineName: b.MachineName, Error: "offline; it will apply the change when it reconnects"})
		}
	}
	return acks, err
}

// ---------------------------------------------------------------------------
// Sessions.

// ListSessions takes the sessions of every reachable machine (or one), or
// its page of them, and merges the pages into one. In the BASIC view a
// followed machine's first page is in the replica (its newest
// keepSessions, all of them when it has no more); the others are asked.
func (o *Owner) ListSessions(ctx context.Context, req *localv1.ListSessionsRequest) (*localv1.ListSessionsResponse, error) {
	on, off, err := o.onlineMachines(ctx, req.MachineId)
	if err != nil {
		return nil, err
	}
	var mu sync.Mutex
	more := false
	out := &localv1.ListSessionsResponse{Unreachable: off}
	basic := req.View == sessionv1.SessionView_SESSION_VIEW_BASIC
	var ask []*localv1.Machine
	o.rep.feeds(func(feeds map[string]*feed) {
		for _, n := range on {
			f := feeds[n.MachineId]
			if !n.Local && held(ctx) && (f == nil || !f.ready) {
				continue // a screen's: those it does not follow now come with what it held of them
			}
			if n.Local || f == nil || !f.ready || !basic || req.Before != nil || f.more && (req.Limit == 0 || req.Limit > keepSessions) {
				ask = append(ask, n)
				continue
			}
			for _, s := range f.sessions {
				out.Sessions = append(out.Sessions, s)
			}
			more = more || f.more
		}
	})
	page := &sessionv1.ListSessionsRequest{Limit: req.Limit, Before: req.Before, View: req.View, IncludeArchived: true}
	add := func(res *sessionv1.ListSessionsResponse) {
		if basic {
			res.Sessions = machine.BasicSessions(res.Sessions) // a machine from before views sends them whole
		}
		mu.Lock()
		out.Sessions = append(out.Sessions, res.Sessions...)
		more = more || res.Next != nil
		mu.Unlock()
	}
	bad, err := o.fanOut(ctx, ask, func(l *machine.Local, _ *localv1.Machine) error {
		res, err := l.ListSessions(page)
		if err == nil {
			add(res)
		}
		return err
	}, func(ctx context.Context, n *peer.Machine, meta *localv1.Machine) error {
		res, err := n.Session.ListSessions(ctx, page)
		if err == nil {
			res.Sessions = slices.DeleteFunc(res.Sessions, func(s *sessionv1.Session) bool {
				return !o.validateRemoteSession(meta.MachineId, "", s)
			})
			add(res)
		}
		return err
	})
	out.Unreachable = append(out.Unreachable, bad...)
	// Include locally queued offline sessions that have not yet reached their target machine.
	seen := make(map[string]bool, len(out.Sessions))
	for _, s := range out.Sessions {
		seen[s.SessionId] = true
	}
	for _, cs := range o.cachedSessions(false) {
		if !cs.OfflineQueued || seen[cs.SessionId] {
			continue
		}
		if req.MachineId != "" && cs.MachineId != req.MachineId {
			continue
		}
		if basic {
			cs = machine.BasicSession(cs)
		}
		out.Sessions = append(out.Sessions, cs)
	}
	var heals []migrationFinalizeHeal
	out.Sessions, heals = convergeMigratedSessionsWithState(out.Sessions, o.divergedMigrations())
	if len(heals) > 0 {
		o.healDanglingMigrations(heals)
	}
	o.reconcilePendingMigrations(out.Sessions)
	if req.Limit > 0 {
		out.Sessions, out.Next = onePage(out.Sessions, int(req.Limit), req.Before, more)
	} else {
		slices.SortFunc(out.Sessions, func(a, b *sessionv1.Session) int { return b.UpdatedAt.AsTime().Compare(a.UpdatedAt.AsTime()) })
	}
	return out, err
}

// onePage cuts the machines' pages (each machine's newest past before, a
// first page with its unsettled sessions too) to the newest limit across
// them, plus on a first page the unsettled ones, and says where the next
// page starts: just past the last one kept, when some machine has more or
// some were cut. A machine too old to page answers with all its sessions.
func onePage(sessions []*sessionv1.Session, limit int, before *sessionv1.SessionCursor, more bool) ([]*sessionv1.Session, *sessionv1.SessionCursor) {
	slices.SortFunc(sessions, machine.NewestFirst)
	var page, unsettled []*sessionv1.Session
	for _, s := range sessions {
		if !machine.Past(s, before) {
			continue
		}
		if len(page) < limit {
			page = append(page, s)
			continue
		}
		more = true // the next page brings it
		if before == nil && machine.Unsettled(s) {
			unsettled = append(unsettled, s)
		}
	}
	var next *sessionv1.SessionCursor
	if more && len(page) > 0 {
		next = machine.CursorAt(page[len(page)-1])
	}
	return append(page, unsettled...), next
}

func (o *Owner) hasReplacementFor(machineID string, old *peer.Machine) bool {
	if old == nil {
		return false
	}
	if c := o.liveClient(); c != nil && c.HasReplacement(machineID, old) {
		return true
	}
	return false
}
