package machine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	inboxv1 "github.com/hermeshai/hermesh/gen/go/hermesh/inbox/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/internal/herhost"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// Her on the mesh (docs/her-mesh.md): Her is one of the owner's agents.
// The machine she runs on keeps her client key, her inbox key and the
// grant the owner signed for her, and the news of her sessions until her
// has it in her conversation. What she does with them as an agent (her
// tools, her inbox) is the HerLink's, which lives above this package
// because it runs CLI commands.

const (
	// kHerGrant is Her's signed grant; kHerNews the news not yet in her
	// conversation ([]herNews as JSON).
	kHerGrant = "her_grant"
	kHerNews  = "her_news"
	// herNewsRetry is how often news her could not take is tried again.
	herNewsRetry = 5 * time.Second
	// herNewsBatchWait coalesces concurrent turn_done news targeting the same Her conversation.
	herNewsBatchWait = 1500 * time.Millisecond
)

func herKeyPath(dataDir string) string      { return filepath.Join(dataDir, "keys", "her.key") }
func herInboxKeyPath(dataDir string) string { return filepath.Join(dataDir, "keys", "her-inbox.key") }

// HerCredentials are what Her presents as an agent.
type HerCredentials struct {
	RelayURL, OwnerID string
	Key               *identity.SoftwareKey
	RootChain         *identityv1.RootChain
	Grant             *identityv1.Signed
	// InboxKey is her inbox private key (X25519).
	InboxKey         []byte
	LocalMachineID   func() string
	LocalMachineName func() string
	LocalMachineDial func(ctx context.Context, machineID string) (net.Conn, string, bool)
}

// HerLocalProject is a project registered on this machine.
type HerLocalProject struct {
	Address   string
	Workspace string
	Repo      bool
	// A project group's member projects, and those its sessions leave out unless asked for.
	Members, MembersOff []string
}

// HerLocalTopology is this machine's own static mesh view (agents and projects).
type HerLocalTopology struct {
	ID       string
	Name     string
	Platform string
	Agents   []string
	Projects []HerLocalProject
}

// HerLinkConfig is what a HerLink is made with.
type HerLinkConfig struct {
	DataDir    string
	HTTPClient *http.Client
	Logger     *slog.Logger
	// Credentials are Her's now; nil while she has no grant.
	Credentials func() *HerCredentials
	// LocalTopology returns this machine's own ready coding agents and projects.
	LocalTopology func() *HerLocalTopology
	// Changed notifies hermeshd when Her's mesh group or environment changed.
	Changed func()
	// Adopted is told of a grant or root chain the relay had newer.
	Adopted func(*identityv1.RootChain, *identityv1.Signed)
	// Revoked is told that the owner revoked her grant.
	Revoked func()
	// News takes the news of one of her sessions; false: try again later.
	News func(*inboxv1.Message) bool
	// HerTask is the session that is a conversation of Her's (docs/her-conversations.md), by her
	// session id; "" for her main conversation or one that is no session.
	HerTask func(conversation string) string
	// ResolveFile resolves an assistant's file path inside its own folder or sent copies.
	ResolveFile func(bot, path string) (string, error)
}

// HerLink is Her as an agent: the tools her is offered and what runs them,
// and her inbox.
type HerLink interface {
	herhost.Mesh
	// SetLocale records the UI locale of the client talking to Her so sessions
	// she starts generate titles in the user's selected UI language.
	SetLocale(locale string)
	// Render is news as her reads it: the assistant it is for, the
	// conversation of hers that takes it (empty: her main one), who it is
	// from, and the text. ok is false for a message that is not the news of
	// a session.
	Render(m *inboxv1.Message) (bot, conversation, from, text string, ok bool)
	// Run follows her inbox until ctx ends or her grant is revoked.
	Run(ctx context.Context)
	// Close drops her connections.
	Close()
}

// herNews is one piece of news waiting for her.
type herNews struct {
	ID   string `json:"id"`
	Kind string `json:"kind,omitempty"`
	Bot  string `json:"bot"`
	// Conversation is the conversation of hers that takes it; empty: her
	// main one.
	Conversation string `json:"conversation,omitempty"`
	FromID       string `json:"from_id"`
	FromName     string `json:"from_name"`
	Text         string `json:"text"`
}

// herMesh is the machine's state of Her as an agent.
type herMesh struct {
	key   *identity.SoftwareKey
	inbox []byte
	link  HerLink
	// grant is her verified grant with its signed form; nil: none.
	// local is true when grant is a synthetic standalone grant for this machine alone.
	grant     *identityv1.Grant
	signed    *identityv1.Signed
	local     bool
	stop      context.CancelFunc // the link's Run, while it runs
	kick      chan struct{}      // news waits
	batchWait time.Duration      // override for tests; 0 uses herNewsBatchWait
}

// openHerMesh makes Her's keys and her link, on a machine that can run her.
func (n *Machine) openHerMesh() {
	n.mesh.kick = make(chan struct{}, 1)
	if n.herUnsupported() != "" {
		return
	}
	key, err := identity.LoadOrCreateKey(herKeyPath(n.cfg.DataDir))
	if err != nil {
		n.log.Warn("Her's client key", "err", err)
		return
	}
	inbox, err := herInboxKey(n.cfg.DataDir)
	if err != nil {
		n.log.Warn("Her's inbox key", "err", err)
		return
	}
	n.mesh.key, n.mesh.inbox = key, inbox
	if n.cfg.NewHerLink != nil {
		n.mesh.link = n.cfg.NewHerLink(HerLinkConfig{DataDir: n.cfg.DataDir, HTTPClient: n.cfg.HTTPClient, Logger: n.log,
			Credentials: n.herCredentials, LocalTopology: n.herLocalTopology, Changed: func() {
				if n.her != nil {
					n.her.MeshChanged()
				}
			}, Adopted: n.herAdopted, Revoked: func() { n.dropHerGrant("the owner revoked it") }, News: n.takeHerNews,
			HerTask: n.herTask, ResolveFile: func(bot, path string) (string, error) {
				if n.her == nil {
					return "", errors.New("Her is off")
				}
				return n.her.ResolveFile(bot, path)
			}})
	}
}

func herInboxKey(dataDir string) ([]byte, error) {
	path := herInboxKeyPath(dataDir)
	b, err := os.ReadFile(path)
	if err == nil && len(b) == 32 {
		return b, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	priv, _, err := identity.NewInboxKey()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return priv, os.WriteFile(path, priv, 0o600)
}

// herClientKey is Her's public client key (SPKI DER), nil on a machine that
// can't run her.
func (n *Machine) herClientKey() []byte {
	if n.mesh.key == nil {
		return nil
	}
	return identity.MarshalPublicKey(n.mesh.key.Public())
}

// loadHerGrant takes up the grant kept from before, if it still holds.
func (n *Machine) loadHerGrant() {
	b, _ := n.st.Get(kHerGrant)
	if len(b) == 0 {
		return
	}
	signed := &identityv1.Signed{}
	err := proto.Unmarshal(b, signed)
	if err == nil {
		err = n.keepHerGrant(signed, false)
	}
	if err != nil {
		n.log.Info("Her's grant no longer holds", "err", err)
		n.st.Set(kHerGrant, []byte{})
	}
}

// keepHerGrant checks a grant for this machine's Her and keeps it: signed
// by the owner's root key, for her key here, naming this machine, and not
// revoked.
func (n *Machine) keepHerGrant(signed *identityv1.Signed, store bool) error {
	if n.mesh.key == nil {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("this machine can't run Her"))
	}
	n.mu.Lock()
	trust := n.trust
	n.mu.Unlock()
	if trust == nil {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("this machine has no owner"))
	}
	g, _, err := trust.VerifyGrant(signed, time.Now())
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	switch {
	case g.HerMachineId != n.MachineID():
		return connect.NewError(connect.CodeInvalidArgument, errors.New("the grant is not for Her on this machine"))
	case !bytes.Equal(g.ClientPublicKey, n.herClientKey()):
		return connect.NewError(connect.CodeInvalidArgument, errors.New("the grant is not for this machine's Her key"))
	}
	n.mu.Lock()
	problem := n.grantProblemLocked(g)
	if cur := n.mesh.grant; problem == nil && cur != nil && !n.mesh.local && cur.GrantId == g.GrantId && g.Version < cur.Version {
		problem = errors.New("grant superseded by a newer version")
	}
	if problem == nil {
		n.mesh.grant, n.mesh.signed, n.mesh.local = g, signed, false
	}
	n.mu.Unlock()
	if problem != nil {
		return connect.NewError(connect.CodeInvalidArgument, problem)
	}
	if store {
		if err := n.st.SetProto(kHerGrant, signed); err != nil {
			return err
		}
	}
	return nil
}

// SetHerGrant gives this machine's Her her grant and puts her on the mesh.
func (n *Machine) SetHerGrant(signed *identityv1.Signed, chain *identityv1.RootChain) error {
	if chain != nil {
		n.acceptRootChain(chain)
	}
	n.stopHerLink()
	if err := n.keepHerGrant(signed, true); err != nil {
		return err
	}
	n.log.Info("Her has her grant")
	n.startHerLink()
	return nil
}

// ensureLocalHerGrant equips Her with a standalone in-process grant for this
// machine when unpaired and AllowUnpaired is enabled, so Her can orchestrate
// local coding agents without a relay or owner root key.
func (n *Machine) ensureLocalHerGrant() {
	if !n.cfg.AllowUnpaired || n.mesh.key == nil || n.herUnsupported() != "" {
		return
	}
	pub := n.herClientKey()
	if len(pub) == 0 {
		return
	}
	n.mu.Lock()
	if n.machineCert != nil || !n.herOn || (n.mesh.grant != nil && !n.mesh.local) {
		n.mu.Unlock()
		return
	}
	myID := n.MachineID()
	if n.mesh.local && n.mesh.grant != nil && n.mesh.grant.HerMachineId == myID {
		n.mu.Unlock()
		return
	}
	g := &identityv1.Grant{
		GrantId:         "g_local_her",
		Version:         1,
		ClientId:        identity.ClientID(pub),
		ClientPublicKey: pub,
		ClientLabel:     "Her",
		MachineIds:      []string{"*"},
		ProjectIds:      []string{"*"},
		Agents:          []string{"*"},
		TaskVisibility:  identityv1.TaskVisibility_TASK_VISIBILITY_ALL,
		HerMachineId:    myID,
	}
	signed, err := identity.Sign(g, n.mesh.key)
	if err != nil {
		n.mu.Unlock()
		return
	}
	n.mesh.grant, n.mesh.signed, n.mesh.local = g, signed, true
	n.mu.Unlock()
}

func (n *Machine) dialHerInProcess(_ context.Context, machineID string) (net.Conn, string, bool) {
	myID := n.MachineID()
	if machineID != myID {
		return nil, "", false
	}
	n.mu.Lock()
	myName := n.machineName
	g := n.mesh.grant
	local := n.mesh.local
	n.mu.Unlock()
	if g == nil {
		return nil, "", false
	}
	if !local {
		if err := n.checkGrant(g); err != nil {
			return nil, "", false
		}
	}
	n.rememberClient(g.ClientId, g)
	c1, c2 := net.Pipe()
	p := &Principal{Kind: PrincipalClient, ClientID: g.ClientId, Grant: g}
	base := n.handler()
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	})
	go func() {
		defer c2.Close()
		transport.ServeH2(context.Background(), c2, h)
	}()
	return c1, myName, true
}

// dropHerGrant takes Her off the mesh: her grant is gone here, and her is
// no longer offered the tools.
func (n *Machine) dropHerGrant(why string) {
	n.mu.Lock()
	had := n.mesh.grant != nil
	n.mesh.grant, n.mesh.signed, n.mesh.local = nil, nil, false
	stop := n.mesh.stop
	n.mesh.stop = nil
	n.mu.Unlock()
	if !had {
		return
	}
	n.log.Info("Her is off the mesh", "why", why)
	n.st.Set(kHerGrant, []byte{})
	n.st.Set(kHerNews, []byte{})
	if stop != nil {
		stop()
	}
	if n.mesh.link != nil {
		n.mesh.link.Close()
	}
	n.her.MeshChanged()
}

// checkHerGrant drops Her's grant once a revocation covers it.
func (n *Machine) checkHerGrant() {
	n.mu.Lock()
	g := n.mesh.grant
	var problem error
	if g != nil {
		problem = n.grantProblemLocked(g)
	}
	n.mu.Unlock()
	if problem != nil {
		n.dropHerGrant(problem.Error())
	}
}

// herAdopted keeps a newer version of her grant that the relay had.
func (n *Machine) herAdopted(chain *identityv1.RootChain, signed *identityv1.Signed) {
	if chain != nil {
		n.acceptRootChain(chain)
	}
	if signed != nil {
		if err := n.keepHerGrant(signed, true); err != nil {
			n.log.Debug("a newer grant for Her that doesn't hold", "err", err)
		}
	}
}

func (n *Machine) herCredentials() *HerCredentials {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.mesh.signed == nil {
		return nil
	}
	if n.mesh.local {
		return &HerCredentials{
			Key:              n.mesh.key,
			Grant:            n.mesh.signed,
			InboxKey:         n.mesh.inbox,
			LocalMachineID:   n.MachineID,
			LocalMachineName: n.Name,
			LocalMachineDial: n.dialHerInProcess,
		}
	}
	if n.trust == nil {
		return nil
	}
	return &HerCredentials{
		RelayURL:         n.relayURL,
		OwnerID:          n.ownerID,
		Key:              n.mesh.key,
		RootChain:        n.trust.RootChain(),
		Grant:            n.mesh.signed,
		InboxKey:         n.mesh.inbox,
		LocalMachineID:   n.MachineID,
		LocalMachineName: n.Name,
		LocalMachineDial: n.dialHerInProcess,
	}
}

func (n *Machine) setHerLocale(locale string) {
	n.mu.Lock()
	link := n.mesh.link
	n.mu.Unlock()
	if link != nil {
		link.SetLocale(locale)
	}
}

func (n *Machine) herLocalTopology() *HerLocalTopology {
	n.mu.Lock()
	g := n.mesh.grant
	name := n.machineName
	n.mu.Unlock()
	if g == nil {
		return nil
	}
	myID := n.MachineID()
	if name == "" {
		name = myID
	}
	st := n.Status()
	var agents []string
	for _, ag := range st.GetAgents() {
		if !ag.Disabled && ag.Available && ag.LoggedIn && identity.Allows(g.Agents, ag.Name) {
			agents = append(agents, ag.Name)
		}
	}
	var projects []HerLocalProject
	if list, err := n.st.Projects(); err == nil {
		for _, p := range list {
			if !identity.Allows(g.ProjectIds, p.ID) {
				continue
			}
			ws := "worktree"
			if p.Workspace == identityv1.Workspace_WORKSPACE_IN_PLACE {
				ws = "in_place"
			}
			projects = append(projects, HerLocalProject{Address: name + "/" + p.ID, Workspace: ws, Repo: p.Group() || isRepoTop(p.Path), Members: p.Members, MembersOff: p.Off})
		}
	}
	return &HerLocalTopology{
		ID:       myID,
		Name:     name,
		Platform: st.GetPlatform(),
		Agents:   agents,
		Projects: projects,
	}
}

// herLinkNow returns Her's mesh link while Her is on and holds a grant.
func (n *Machine) herLinkNow() HerLink {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.mesh.link == nil || n.mesh.grant == nil || !n.herOn {
		return nil
	}
	return n.mesh.link
}

// herMeshNow is what serves her's host tools: both her mesh link (while she holds a grant)
// and channel-scoped deferred tool groups (independent of mesh grant), while Her is on.
func (n *Machine) herMeshNow() herhost.Mesh {
	n.mu.Lock()
	on := n.herOn
	n.mu.Unlock()
	if !on {
		return nil
	}
	return &hostToolsMux{n: n}
}

// startHerLink follows Her's inbox and offers her the tools, while Her is
// on and holds a grant.
func (n *Machine) startHerLink() {
	n.mu.Lock()
	run := n.mesh.link != nil && n.mesh.grant != nil && n.herOn && n.mesh.stop == nil
	var ctx context.Context
	if run {
		ctx, n.mesh.stop = context.WithCancel(context.Background())
	}
	n.mu.Unlock()
	if run {
		go n.mesh.link.Run(ctx)
		go n.deliverHerNews(ctx)
	}
	n.her.MeshChanged()
}

// stopHerLink stops following her inbox (Her turned off, or hermeshd
// stopping); her grant stays.
func (n *Machine) stopHerLink() {
	n.mu.Lock()
	stop := n.mesh.stop
	n.mesh.stop = nil
	n.mu.Unlock()
	if stop != nil {
		stop()
		n.mesh.link.Close()
	}
}

// herTakes hands m to this machine's own Her when it is addressed to her,
// without the post office.
func (n *Machine) herTakes(m *inboxv1.Message) bool {
	n.mu.Lock()
	mine := n.mesh.grant != nil && n.mesh.link != nil && m.GetTo().GetInbox() == n.mesh.grant.ClientId
	n.mu.Unlock()
	return mine && n.takeHerNews(m)
}

// takeHerNews queues the news of one of Her's sessions for her
// conversation. false: it could not be kept, and waits where it is.
func (n *Machine) takeHerNews(m *inboxv1.Message) bool {
	if sn := m.GetSessionNews(); sn.GetKind() == "question" {
		if exp := sn.GetQuestion().GetExpiresAt(); exp != nil && !exp.AsTime().After(time.Now()) {
			n.log.Info("dropping expired session question for Her", "news", m.MessageId, "session", sn.GetSessionId())
			return true
		}
	}
	bot, conversation, from, text, ok := n.mesh.link.Render(m)
	if !ok {
		return true // nothing she reads
	}
	if bots := n.her.Bots(); len(bots) == 1 {
		bot = bots[0]
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	queue := n.herNewsLocked()
	for _, q := range queue {
		if q.ID == m.MessageId {
			return true
		}
	}
	queue = append(queue, herNews{ID: m.MessageId, Kind: m.GetSessionNews().GetKind(), Bot: bot, Conversation: conversation, FromID: m.GetFrom().GetSession(), FromName: from, Text: text})
	if err := n.setHerNewsLocked(queue); err != nil {
		n.log.Warn("keeping news for Her", "err", err)
		return false
	}
	select {
	case n.mesh.kick <- struct{}{}:
	default:
	}
	return true
}

// herPrompting follows a conversation of Her's that is a session again before the owner's message
// reaches it from her own chat, so that its turn is seen (docs/her-conversations.md §5.3).
func (n *Machine) herPrompting(conversation string) {
	if task := n.herTask(conversation); task != "" {
		if err := n.sessions.Wake(context.Background(), task); err != nil {
			n.log.Info("following Her's conversation again", "session", task, "err", err)
		}
	}
}

// herTask is the session that is Her's conversation conversation; "" for none.
func (n *Machine) herTask(conversation string) string {
	if conversation == "" || n.sessions == nil {
		return ""
	}
	return n.sessions.SessionOfNative("her", conversation)
}

func (n *Machine) herNewsLocked() []herNews {
	var queue []herNews
	if b, _ := n.st.Get(kHerNews); len(b) > 0 {
		json.Unmarshal(b, &queue)
	}
	return queue
}

func (n *Machine) setHerNewsLocked(queue []herNews) error {
	if len(queue) == 0 {
		return n.st.Set(kHerNews, []byte{}) // the store keeps no NULL
	}
	b, err := json.Marshal(queue)
	if err != nil {
		return err
	}
	return n.st.Set(kHerNews, b)
}

// deliverHerNews hands the queue to her, oldest first, until ctx ends: an
// entry leaves once her has it in the conversation.
func (n *Machine) deliverHerNews(ctx context.Context) {
	for ctx.Err() == nil {
		n.mu.Lock()
		queue := n.herNewsLocked()
		n.mu.Unlock()
		if len(queue) == 0 {
			select {
			case <-ctx.Done():
			case <-n.mesh.kick:
			}
			continue
		}
		q := queue[0]
		deliveredIDs := map[string]bool{q.ID: true}
		combinedText := q.Text
		if q.Kind == "turn_done" {
			wait := n.mesh.batchWait
			if wait == 0 {
				wait = herNewsBatchWait
			}
			if wait > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
			}
			n.mu.Lock()
			queue = n.herNewsLocked()
			n.mu.Unlock()
			if len(queue) == 0 {
				continue
			}
			q = queue[0]
			deliveredIDs = map[string]bool{q.ID: true}
			combinedText = q.Text
			if q.Kind == "turn_done" {
				for _, x := range queue[1:] {
					if x.Kind == "turn_done" && x.Bot == q.Bot && x.Conversation == q.Conversation {
						deliveredIDs[x.ID] = true
						combinedText += "\n\n" + x.Text
					}
				}
			}
		}
		// The news wakes Her in that conversation: its session follows her again, so that what she
		// does is seen (docs/her-conversations.md §5.3).
		if task := n.herTask(q.Conversation); task != "" {
			if err := n.sessions.Wake(ctx, task); err != nil {
				n.log.Info("following Her's conversation again", "session", task, "err", err)
			}
		}
		err := n.her.News(ctx, q.Bot, q.Conversation, q.ID, q.FromID, q.FromName, combinedText)
		if err != nil && !errors.Is(err, herhost.ErrRefused) {
			if ctx.Err() == nil {
				n.log.Info("her did not take news yet", "news", q.ID, "err", err)
			}
			select {
			case <-ctx.Done():
			case <-time.After(herNewsRetry):
			}
			continue
		}
		if err != nil {
			n.log.Warn("her would not take news", "news", q.ID, "err", err)
		} else {
			n.log.Info("news in Her's conversation", "news", q.ID, "from", q.FromID, "count", len(deliveredIDs))
		}
		n.mu.Lock()
		queue = n.herNewsLocked()
		kept := queue[:0]
		for _, x := range queue {
			if !deliveredIDs[x.ID] {
				kept = append(kept, x)
			}
		}
		err = n.setHerNewsLocked(kept)
		n.mu.Unlock()
		if err != nil {
			// Not removed: it would be delivered again without end.
			n.log.Warn("news for Her could not be taken off the queue", "err", err)
			return
		}
	}
}

// setHerGrant is MachineAdminService.SetHerGrant.
func (s *adminService) SetHerGrant(ctx context.Context, req *machinev1.SetHerGrantRequest) (*machinev1.SetHerGrantResponse, error) {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("owner only"))
	}
	if req.Grant == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("missing grant"))
	}
	if err := s.n.SetHerGrant(req.Grant, req.RootChain); err != nil {
		return nil, err
	}
	return &machinev1.SetHerGrantResponse{}, nil
}
