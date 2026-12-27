package machine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/workstats"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// Local is how the app on a Mac that is only a machine of its owner (not
// one of the owner's trusted devices) reaches this machine: in process, as
// the owner reaches it end to end, for its own projects and sessions. The
// app's local socket admits only this user, who can read the machine's
// files anyway; nothing here adds trust.
type Local struct {
	n *Machine
	p *Principal
}

func (n *Machine) Local() *Local { return &Local{n: n, p: &Principal{Kind: PrincipalOwner}} }

func (l *Local) MachineID() string { return l.n.MachineID() }

// Connected is whether the machine is connected to its relay: whether the
// owner's agents and other devices can reach it.
func (l *Local) Connected() bool { return l.n.Connected() }

// Paired is whether the machine holds an owner's certificate.
func (l *Local) Paired() bool { return l.n.Paired() }

// Info is the machine's state; the coding agents as the last check found
// them (the first check starts if none has run).
func (l *Local) Info() *machinev1.GetInfoResponse {
	l.n.CheckAgents(false, AgentsOnce)
	return &machinev1.GetInfoResponse{MachineId: l.n.MachineID(), MachineName: l.n.Name(), Status: l.n.Status()}
}

// CheckAgents checks the coding agents again, in the background.
func (l *Local) CheckAgents() <-chan struct{} { return l.n.CheckAgents(true, 0) }

// CheckLimits checks the coding agents and refreshes out-of-band rate limits,
// in the background.
func (l *Local) CheckLimits() <-chan struct{} { return l.n.CheckLimits() }

// LookUpReleases looks up the providers' latest releases, in the background.
func (l *Local) LookUpReleases() <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		l.n.LookUpReleases(context.Background())
	}()
	return done
}

// TestAgent runs Test on this device's own machine.
func (l *Local) TestAgent(ctx context.Context, agent string) (*machinev1.TestAgentResponse, error) {
	return l.n.TestAgent(ctx, agent)
}

// TestNetworkProxy probes outbound connectivity through a draft or system proxy
// configuration on this device's own machine.
func (l *Local) TestNetworkProxy(ctx context.Context, agent string, cfg *identityv1.NetworkProxyConfig) (*machinev1.TestNetworkProxyResponse, error) {
	return l.n.TestNetworkProxy(ctx, agent, cfg)
}

// ResolveTerminalProxyEnv returns the proxy environment delta for running an
// interactive login in Terminal on this device's own machine.
func (l *Local) ResolveTerminalProxyEnv(agent string) (map[string]string, []string) {
	return l.n.ResolveTerminalProxyEnv(agent)
}

// FindRepos lists this machine's git repositories for Add a Project.
func (l *Local) FindRepos(ctx context.Context) []*machinev1.Repo {
	return l.n.FindRepos(ctx)
}

// PushShares takes newer versions of the owner's shares, as their devices
// push them; it reports whether each is now the version held.
func (l *Local) PushShares(shares []*identityv1.Signed) bool {
	return l.n.pushShares(shares)
}

// PushRevocations applies the owner's revocations (and a longer root chain),
// as the owner's devices push them.
func (l *Local) PushRevocations(r *identityv1.RevocationList, chain *identityv1.RootChain) {
	if chain != nil {
		l.n.acceptRootChain(chain)
	}
	l.n.applyRevocations(r)
}

// SetHerGrant gives this machine's Her her grant (docs/her-mesh.md §3.3).
func (l *Local) SetHerGrant(signed *identityv1.Signed, chain *identityv1.RootChain) error {
	return l.n.SetHerGrant(signed, chain)
}

// SetHerLocal turns Her on or off on this machine in standalone mode, without
// a root key signature or relay.
func (l *Local) SetHerLocal(_ context.Context, enabled, erase bool) (string, error) {
	return l.n.setHer(enabled, erase)
}

// SetHerCommandConnectorLocal adds, changes or removes a Her command connector
// on this machine in standalone mode.
func (l *Local) SetHerCommandConnectorLocal(ctx context.Context, c *identityv1.SetHerCommandConnector) (string, error) {
	return l.n.execHer(ctx, &identityv1.AdminCommand{
		Command: &identityv1.AdminCommand_SetHerCommandConnector{SetHerCommandConnector: c},
	})
}

// MaintainProviderLocal starts a provider maintenance operation on this
// machine in standalone or signed-out mode, without a root key signature or
// relay.
func (l *Local) MaintainProviderLocal(op *identityv1.MaintainProvider) error {
	return l.n.startProviderOperation(op)
}

// ListProjects lists the projects, without their base branches (which the
// owner's screens do not show, and which cost a git call each).
func (l *Local) ListProjects(ctx context.Context) (*machinev1.ListProjectsResponse, error) {
	return (&machineService{n: l.n}).projects(ctx, l.p, false)
}

// ApplySettings applies a setting (a project, pausing, the name) as the
// owner's devices send it.
func (l *Local) ApplySettings(ctx context.Context, build func(*identityv1.AdminCommand)) (string, error) {
	cmd := &identityv1.AdminCommand{OwnerId: l.n.OwnerID(), CommandId: identity.RandomCode(16), TargetMachineId: l.n.MachineID(),
		ExpiresAt: timestamppb.New(time.Now().Add(5 * time.Minute))}
	build(cmd)
	return l.n.ApplySettings(ctx, cmd)
}

func (l *Local) ListSessions(req *sessionv1.ListSessionsRequest) (*sessionv1.ListSessionsResponse, error) {
	list, next, err := l.n.ListSessionsPage(context.Background(), l.p, req)
	if err != nil {
		return nil, err
	}
	return &sessionv1.ListSessionsResponse{Sessions: list, Next: next}, nil
}

func (l *Local) WatchSessions(ctx context.Context, send func(*sessionv1.WatchSessionsResponse) error) error {
	return l.n.sessions.WatchSessions(ctx, toKernelPrincipal(l.p), true, send)
}

// Watch follows this machine (MachineService.Watch), in process.
func (l *Local) Watch(ctx context.Context, req *machinev1.WatchRequest, send func(*machinev1.WatchResponse) error) error {
	return l.n.Watch(ctx, l.p, req, send)
}

func (l *Local) Interrupt(ctx context.Context, id string) (*sessionv1.Session, error) {
	res, err := l.n.sessions.InterruptSession(ctx, toKernelPrincipal(l.p), &sessionv1.InterruptSessionRequest{SessionId: id})
	if err != nil {
		return nil, err
	}
	return res.Session, nil
}

func (l *Local) Archive(ctx context.Context, id string) (*sessionv1.Session, error) {
	res, err := l.n.sessions.UpdateSession(ctx, toKernelPrincipal(l.p), &sessionv1.UpdateSessionRequest{SessionId: id, HasArchived: true, Archived: true})
	if err != nil {
		return nil, err
	}
	return res.Session, nil
}

func (l *Local) Unarchive(ctx context.Context, id string) (*sessionv1.Session, error) {
	res, err := l.n.sessions.UpdateSession(ctx, toKernelPrincipal(l.p), &sessionv1.UpdateSessionRequest{SessionId: id, HasArchived: true, Archived: false})
	if err != nil {
		return nil, err
	}
	return res.Session, nil
}

func (l *Local) Delete(ctx context.Context, id string) error {
	return l.n.sessions.DeleteSession(ctx, toKernelPrincipal(l.p), id)
}

func (l *Local) Rename(ctx context.Context, id, title string) (*sessionv1.Session, error) {
	res, err := l.n.sessions.UpdateSession(ctx, toKernelPrincipal(l.p), &sessionv1.UpdateSessionRequest{SessionId: id, Title: title})
	if err != nil {
		return nil, err
	}
	return res.Session, nil
}

func (l *Local) Diff(ctx context.Context, req *sessionv1.GetDiffRequest) (*sessionv1.GetDiffResponse, error) {
	return l.n.sessions.GetDiff(ctx, toKernelPrincipal(l.p), req)
}

// WorkSeq is where this machine's work counts are (work.go).
func (l *Local) WorkSeq() int64 { return l.n.st.WorkSeq() }

// SessionPresence is who the machine's shared sessions are shared with and
// who has each open now, as its owner's devices are told (shares.go).
func (l *Local) SessionPresence() *machinev1.SessionPresenceList {
	return l.n.presenceFor(&Principal{Kind: PrincipalOwner})
}

// CountWork adds up this machine's work counts over a range (work.go), in
// process: the owner device it runs on reads them here, never copies them.
func (l *Local) CountWork(ctx context.Context, a workstats.Ask) (sessions, turns []workstats.Row, keys map[int64]WorkKey, err error) {
	return l.n.st.CountWork(ctx, a)
}

// kClients: the agents that reached this machine, by client id, with the
// name and grant their owner-signed grant gave them (JSON), so the app on a
// machine only can name who started a session.
const kClients = "clients"

type knownClient struct {
	Label   string `json:"label"`
	GrantID string `json:"grant_id"`
	Her     bool   `json:"her,omitempty"`
	// Seen: when it last reached this machine (Unix seconds), kept to the
	// minute or so.
	Seen int64 `json:"seen,omitempty"`
}

func (n *Machine) knownClients() map[string]knownClient { return n.st.knownClients() }

func (s *Store) knownClients() map[string]knownClient {
	m := map[string]knownClient{}
	if b, _ := s.Get(kClients); len(b) > 0 {
		json.Unmarshal(b, &m)
	}
	return m
}

// rememberClient keeps an agent's name and grant as its grant says, and
// when it came, when they are new or the time is a minute old.
func (n *Machine) rememberClient(clientID string, g *identityv1.Grant) {
	if g == nil {
		return
	}
	n.clientsMu.Lock()
	defer n.clientsMu.Unlock()
	m := n.knownClients()
	now := time.Now().Unix()
	c := knownClient{Label: g.ClientLabel, GrantID: g.GrantId, Her: g.HerMachineId != "", Seen: now}
	if old := m[clientID]; old.Label == c.Label && old.GrantID == c.GrantID && old.Her == c.Her && now-old.Seen < 60 {
		return
	}
	m[clientID] = c
	b, _ := json.Marshal(m)
	n.st.Set(kClients, b)
}

// KnownClient is an agent that reached this machine.
type KnownClient struct {
	ID, GrantID, Label string
	Seen               time.Time // zero when not recorded (before it was)
}

// Clients are the agents that reached this machine.
func (l *Local) Clients() []KnownClient {
	var out []KnownClient
	for id, c := range l.n.knownClients() {
		k := KnownClient{ID: id, GrantID: c.GrantID, Label: c.Label}
		if c.Seen > 0 {
			k.Seen = time.Unix(c.Seen, 0)
		}
		out = append(out, k)
	}
	return out
}

// InterruptActive stops every turn under way (running, or waiting for an
// answer), as the owner would.
func (l *Local) InterruptActive(ctx context.Context) {
	res, err := l.ListSessions(&sessionv1.ListSessionsRequest{})
	if err != nil {
		return
	}
	for _, s := range res.Sessions {
		switch s.Status {
		case sessionv1.SessionStatus_SESSION_STATUS_QUEUED, sessionv1.SessionStatus_SESSION_STATUS_PREPARING,
			sessionv1.SessionStatus_SESSION_STATUS_RUNNING, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT:
			if _, err := l.Interrupt(ctx, s.SessionId); err != nil {
				l.n.log.Warn("interrupting a session before leaving", "session", s.SessionId, "err", err)
			}
		}
	}
}

// LeaveOwner has the relay remove this machine from its owner, as a
// trusted device would.
func (n *Machine) LeaveOwner(ctx context.Context) error {
	d := &transport.Dialer{RelayURL: n.RelayURL(), Role: relayv1.Role_ROLE_MACHINE, Key: n.currentKey(), Credentials: n.credentials, HTTPClient: n.cfg.HTTPClient}
	conn, err := d.Dial(ctx)
	if gone(err) {
		return nil // removed already
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	c, err := n.control(conn)
	if err == nil {
		_, err = c.Leave(ctx, &relayv1.LeaveRequest{})
	}
	if err == nil {
		return nil
	}
	// The relay drops this machine's connections as it removes it, possibly
	// before the answer arrives: being refused now says it did.
	again, derr := d.Dial(ctx)
	if derr == nil {
		again.Close()
	}
	if gone(derr) {
		return nil
	}
	return err
}

// Retire forgets the owner of the machine in cfg.DataDir (which must not be
// running) and retires its key: it comes back under a new key, so a new
// machine id, with its projects and sessions. A removed machine's id never
// comes back to its owner; a new one can. The old key stays in
// keys/retired, for the audit log's checkpoints it signed.
func Retire(cfg Config) error {
	n, err := Open(cfg)
	if err != nil {
		return err
	}
	old := n.machineID
	err = n.Unpair()
	if err == nil {
		n.audit.Log(AuditRecord{Kind: "retired", Subject: old, Detail: "the machine key is replaced; this machine gets a new id"})
	}
	n.Close()
	if err != nil {
		return err
	}
	dir := filepath.Join(filepath.Dir(KeyPath(cfg.DataDir)), "retired")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Rename(KeyPath(cfg.DataDir), filepath.Join(dir, old+".key"))
}

// retiredKeys are the keys this machine had before (Retire).
func retiredKeys(dataDir string) []identity.Signer {
	paths, _ := filepath.Glob(filepath.Join(filepath.Dir(KeyPath(dataDir)), "retired", "*.key"))
	var keys []identity.Signer
	for _, p := range paths {
		if k, err := identity.LoadKey(p); err == nil {
			keys = append(keys, k)
		}
	}
	return keys
}

// SignPairingRequest signs pr with this machine's key, for a pairing the
// caller drives itself (the app's join as a machine only).
func (n *Machine) SignPairingRequest(pr *identityv1.PairingRequest) (*identityv1.Signed, error) {
	return identity.Sign(pr, n.currentKey())
}

// Refused reports whether the relay refused this machine the last time it
// connected because it is no longer its owner's: the owner removed it, or
// is gone. Other refusals (a relay being reset, a passing failure) are not
// that.
func (n *Machine) Refused() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.refused
}

// gone reports whether err is the relay refusing a machine it no longer
// counts as its owner's (pkg/relay's admission errors).
func gone(err error) bool {
	if !errors.Is(err, transport.ErrAdmission) {
		return false
	}
	msg := err.Error()
	for _, s := range []string{"machine removed", "unknown or removed machine", "no longer serves this device's owner", "does not serve that owner"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// Adopt takes a longer root chain and a newer cert for this machine's key,
// issued by one of the owner's devices in this process (a machine only
// becoming a trusted device), without waiting for the relay to pass them on.
func (n *Machine) Adopt(chain *identityv1.RootChain, cert *identityv1.Signed) {
	n.acceptRootChain(chain)
	n.acceptMachineCert(cert)
}

// Unpair forgets the owner, so the machine can pair again; its key,
// projects and sessions stay.
func (n *Machine) Unpair() error {
	for _, k := range []string{kOwnerID, kRelayURL, kMachineCert, kGrants} {
		if err := n.st.Set(k, []byte{}); err != nil {
			return err
		}
	}
	n.mu.Lock()
	n.ownerID, n.relayURL, n.trust, n.machineCert, n.refused, n.grants = "", "", nil, nil, false, nil
	n.mu.Unlock()
	n.audit.Log(AuditRecord{Kind: "unpaired"})
	return nil
}

// DemoteToLocal transitions a running paired machine back to standalone local
// mode without stopping kernel.Engine or Her: it stops mesh listeners and the
// relay link, archives the previous machine key into keys/retired, generates a
// fresh machine key + id, rebinds local sessions, clears cloud credentials, and
// switches Her back to her in-process local grant.
func (n *Machine) DemoteToLocal() (string, error) {
	n.mu.Lock()
	n.ownerID, n.relayURL, n.trust, n.machineCert = "", "", nil, nil
	n.refused, n.erased, n.goneSaid = false, false, false
	n.cfg.SelfErase = false
	n.mu.Unlock()

	n.stopMesh()
	n.stopHerLink()

	oldID := n.MachineID()
	keyPath := KeyPath(n.cfg.DataDir)
	retiredDir := filepath.Join(filepath.Dir(keyPath), "retired")
	if err := os.MkdirAll(retiredDir, 0o700); err != nil {
		return "", err
	}
	newKey, err := identity.GenerateKey()
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(keyPath); err == nil {
		if err := os.Rename(keyPath, filepath.Join(retiredDir, oldID+".key")); err != nil {
			return "", err
		}
	}
	if err := identity.SaveKey(keyPath, newKey); err != nil {
		return "", err
	}
	newID := identity.MachineID(identity.MarshalPublicKey(newKey.Public()))
	n.audit.RotateSigner(oldID, newKey)

	for _, k := range []string{kOwnerID, kRelayURL, kRootChain, kMachineCert, kGrants, kRevocations, kHerGrant} {
		if err := n.st.Set(k, []byte{}); err != nil {
			return "", err
		}
	}

	n.mu.Lock()
	n.key = newKey
	n.keyPtr.Store(newKey)
	n.machineID = newID
	n.idVal.Store(newID)
	n.ownerID, n.relayURL, n.trust, n.machineCert = "", "", nil, nil
	n.refused, n.erased, n.goneSaid = false, false, false
	n.cfg.SelfErase = false
	n.grants = nil
	n.revocations = &identityv1.RevocationList{MinGrantVersions: map[string]uint64{}}
	n.mesh.grant, n.mesh.signed, n.mesh.local = nil, nil, false
	herOn := n.herOn
	n.mu.Unlock()

	if n.mesh.link != nil {
		n.mesh.link.Close()
	}
	if n.sessions != nil {
		n.sessions.SetMachineID(newID)
	}
	n.ensureLocalHerGrant()
	if herOn {
		n.startHerLink()
	} else {
		n.her.MeshChanged()
	}
	n.kickStatus()
	return newID, nil
}

// StopScreen ends the Computer Control session under way, if any.
func (l *Local) StopScreen() { l.n.screen.Stop() }

// LastScreenInput is when Computer Control last moved or typed here.
func (l *Local) LastScreenInput() time.Time { return l.n.screen.LastInput() }

// RefreshScreen clears cached desktop permission state on this machine.
func (l *Local) RefreshScreen() {
	l.n.screen.Refresh()
	l.n.kickStatus()
}

// PromptScreenPermission prompts the OS on this machine to register hermeshd
// for a desktop permission ("screen" or "accessibility").
func (l *Local) PromptScreenPermission(ctx context.Context, kind string) error {
	err := l.n.screen.PromptPermission(ctx, kind)
	l.n.kickStatus()
	return err
}
