package machine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1/machinev1connect"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1/relayv1connect"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/session/v1/sessionv1connect"
	"github.com/hermeshai/hermesh/internal/kernel"
	"github.com/hermeshai/hermesh/internal/peer"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// ToolMachineNameHeader carries the human machine name on GetSession/GetDiff
// responses served over HERMESH_TOOLS_SOCKET.
const ToolMachineNameHeader = "X-Hermesh-Machine-Name"

// ToolMachine is a machine in the owner's mesh reachable for read-only session
// inspection.
type ToolMachine struct {
	ID       string
	Name     string
	Online   bool
	Local    bool
	LastSeen *timestamppb.Timestamp
	Error    string
	Session  sessionv1connect.SessionServiceClient
	Info     machinev1connect.MachineServiceClient
}

// ToolOfflineMachine describes an offline or unreachable machine during mesh
// fan-out.
type ToolOfflineMachine struct {
	Machine   string                 `json:"machine"`
	MachineID string                 `json:"machine_id"`
	LastSeen  *timestamppb.Timestamp `json:"last_seen,omitempty"`
	Error     string                 `json:"error,omitempty"`
}

type ToolProjectsRequest struct {
	Token   string `json:"token"`
	Machine string `json:"machine,omitempty"`
}

type ToolMachineProjects struct {
	MachineID   string   `json:"machine_id"`
	MachineName string   `json:"machine_name"`
	Status      []byte   `json:"status,omitempty"`
	Projects    [][]byte `json:"projects,omitempty"`
}

type ToolProjectsResponse struct {
	Machines      []ToolMachineProjects `json:"machines"`
	AllowedAgents []string              `json:"allowed_agents,omitempty"`
	Offline       []ToolOfflineMachine  `json:"offline,omitempty"`
}

type ToolListSessionsRequest struct {
	Token           string `json:"token"`
	Machine         string `json:"machine,omitempty"`
	ProjectID       string `json:"project_id,omitempty"`
	Status          int32  `json:"status,omitempty"`
	IncludeArchived bool   `json:"include_archived,omitempty"`
	SinceUnixNano   int64  `json:"since_unix_nano,omitempty"`
	Limit           uint32 `json:"limit,omitempty"`
}

type ToolListSessionsResponse struct {
	Sessions [][]byte             `json:"sessions"`
	Names    map[string]string    `json:"names,omitempty"`
	Offline  []ToolOfflineMachine `json:"offline,omitempty"`
}

type ToolSearchSessionsRequest struct {
	Token           string `json:"token"`
	Machine         string `json:"machine,omitempty"`
	ProjectID       string `json:"project_id,omitempty"`
	Query           string `json:"query"`
	IncludeArchived bool   `json:"include_archived,omitempty"`
	SinceUnixNano   int64  `json:"since_unix_nano,omitempty"`
	Limit           uint32 `json:"limit,omitempty"`
}

type ToolSearchSessionsResponse struct {
	Hits    [][]byte             `json:"hits"`
	Names   map[string]string    `json:"names,omitempty"`
	Offline []ToolOfflineMachine `json:"offline,omitempty"`
}

type toolCaller struct {
	sessionID string
	kp        *kernel.Principal
	mp        *Principal
	grant     *identityv1.Grant
}

type toolCallCtxKey struct{}

type toolCallContext struct {
	caller toolCaller
	header http.Header
}

// prepareSessionBinDir creates <DataDir>/run/session-bin and links the sibling
// `hermesh` CLI binary into it so every coding-agent subprocess has `hermesh`
// on its PATH even when Hermesh was installed only inside an app bundle.
func (n *Machine) prepareSessionBinDir() string {
	if n.cfg.DataDir == "" {
		return ""
	}
	binDir := filepath.Join(n.cfg.DataDir, "run", "session-bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		return ""
	}
	src := strings.TrimSpace(os.Getenv("HERMESH_CLI_BIN"))
	if src == "" {
		if exe, err := os.Executable(); err == nil {
			cand := filepath.Join(filepath.Dir(exe), "hermesh"+filepath.Ext(exe))
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				src = cand
			}
		}
	}
	if src == "" {
		if lp, err := exec.LookPath("hermesh"); err == nil {
			src = lp
		}
	}
	if src != "" {
		dst := filepath.Join(binDir, "hermesh"+filepath.Ext(src))
		_ = os.Remove(dst)
		if err := os.Symlink(src, dst); err != nil {
			_ = os.Link(src, dst)
		}
	}
	return binDir
}

// sessionExtraEnv returns per-session environment variables injected into
// coding-agent subprocesses: pre-authenticated read-only CLI socket + token,
// session ID, and PATH with session-bin prepended.
func (n *Machine) sessionExtraEnv(sessionID string) map[string]string {
	if sessionID == "" {
		return nil
	}
	n.tools.mu.Lock()
	sockPath := n.tools.path
	binDir := n.tools.binDir
	var token string
	if sockPath != "" {
		token = n.ensureSessionTokenLocked(sessionID)
	}
	n.tools.mu.Unlock()
	if sockPath == "" {
		return nil
	}
	env := map[string]string{
		"HERMESH_TOOLS_SOCKET": sockPath,
		"HERMESH_TOOLS_TOKEN":  token,
		"HERMESH_SESSION":      sessionID,
	}
	if binDir != "" {
		basePath := cmp.Or(rt.EnvValue(n.workloadEnviron(), "PATH"), providerPath(n.cfg.DataDir))
		if basePath != "" {
			env["PATH"] = binDir + string(os.PathListSeparator) + basePath
		} else {
			env["PATH"] = binDir
		}
	}
	return env
}

// SessionToolEnv returns the session-scoped CLI environment variables for
// sessionID once the session tools socket is listening.
func (n *Machine) SessionToolEnv(sessionID string) map[string]string {
	return n.sessionExtraEnv(sessionID)
}

func isHerSessionRecord(s *sessionv1.Session) bool {
	return s.GetAgent() == "her" || s.GetModelSelection().GetInstanceId() == "her"
}

func canReadSession(g *identityv1.Grant, machineID string, s *sessionv1.Session) bool {
	if s == nil || isHerSessionRecord(s) {
		return false
	}
	if g == nil {
		return true
	}
	if machineID != "" && !identity.Allows(g.MachineIds, machineID) {
		return false
	}
	if s.GetProjectId() == kernel.ScratchProjectID {
		if !slices.Contains(g.ProjectIds, kernel.ScratchProjectID) {
			return false
		}
	} else if !identity.Allows(g.ProjectIds, s.GetProjectId()) {
		return false
	}
	if g.TaskVisibility == identityv1.TaskVisibility_TASK_VISIBILITY_ALL {
		return true
	}
	return s.GetCreatedBy() == g.ClientId || s.GetActor().GetId() == g.ClientId
}

func (n *Machine) resolveToolCaller(token string) (toolCaller, int, error) {
	if token == "" {
		return toolCaller{}, http.StatusForbidden, errors.New("missing token")
	}
	n.tools.mu.Lock()
	sessionID := n.tools.tokens[token]
	n.tools.mu.Unlock()
	if sessionID == "" {
		return toolCaller{}, http.StatusForbidden, errors.New("unknown token")
	}
	if n.sessions == nil {
		return toolCaller{}, http.StatusForbidden, errors.New("no such session")
	}
	callerSess, err := n.sessions.Store().Session(sessionID)
	if err != nil || callerSess == nil {
		return toolCaller{}, http.StatusForbidden, errors.New("no such session")
	}
	if callerSess.GetActor().GetKind() == sessionv1.ActorKind_ACTOR_KIND_EXTERNAL_AGENT {
		wantGrantID := callerSess.GetActor().GetGrantId()
		wantClientID := cmp.Or(callerSess.GetCreatedBy(), callerSess.GetActor().GetId())
		var active *identityv1.Grant
		for _, g := range n.Local().Grants() {
			if (wantGrantID != "" && g.GrantId == wantGrantID) || (wantGrantID == "" && wantClientID != "" && g.ClientId == wantClientID) {
				active = g
				break
			}
		}
		if active == nil {
			return toolCaller{}, http.StatusForbidden, errors.New("the grant that started this session is no longer active")
		}
		return toolCaller{
			sessionID: sessionID,
			kp:        kernel.GrantPrincipal(active),
			mp:        &Principal{Kind: PrincipalClient, ClientID: active.ClientId, Grant: active},
			grant:     active,
		}, 0, nil
	}
	return toolCaller{
		sessionID: sessionID,
		kp: &kernel.Principal{
			Actor: &sessionv1.Actor{
				Kind:  sessionv1.ActorKind_ACTOR_KIND_HER,
				Id:    "session-tools",
				Label: "Session Tools",
			},
		},
		mp: &Principal{Kind: PrincipalOwner},
	}, 0, nil
}

func (n *Machine) herMeshPeerClient(ctx context.Context, c *HerCredentials) (*peer.Client, *identity.Trust, error) {
	if c == nil || c.RelayURL == "" || c.Grant == nil || c.RootChain == nil {
		return nil, nil, nil
	}
	var g identityv1.Grant
	if err := identity.Unverified(c.Grant, &g); err != nil {
		return nil, nil, err
	}
	trust := identity.NewTrust(c.OwnerID)
	if _, err := trust.AcceptRootChain(c.RootChain); err != nil {
		return nil, nil, err
	}
	n.tools.mu.Lock()
	cur := n.tools.peer
	if cur != nil && (n.tools.relay != c.RelayURL || n.tools.grantV != g.Version) {
		cur.Close()
		cur = nil
		n.tools.peer = nil
	}
	if cur != nil {
		select {
		case <-cur.Done():
			cur.Close()
			cur = nil
			n.tools.peer = nil
		default:
		}
	}
	if cur != nil {
		n.tools.mu.Unlock()
		return cur, trust, nil
	}
	n.tools.mu.Unlock()

	d := &peer.Dialer{
		RelayURL: c.RelayURL,
		Role:     relayv1.Role_ROLE_CLIENT,
		Key:      c.Key,
		Credentials: func() *identityv1.Credentials {
			return &identityv1.Credentials{
				RootChain: c.RootChain,
				Subject:   &identityv1.Credentials_Grant{Grant: c.Grant},
			}
		},
		Trust:      trust,
		HTTPClient: n.cfg.HTTPClient,
		Pipeline:   true,
		InProcess:  c.LocalMachineDial,
	}
	connected, err := d.Connect(ctx)
	if err != nil {
		return nil, nil, err
	}
	n.tools.mu.Lock()
	if n.tools.peer != nil {
		n.tools.peer.Close()
	}
	n.tools.peer = connected
	n.tools.relay = c.RelayURL
	n.tools.grantV = g.Version
	n.tools.mu.Unlock()
	return connected, trust, nil
}

func matchesMachineTarget(m ToolMachine, target string) bool {
	if target == "" {
		return true
	}
	return m.ID == target || m.Name == target || strings.EqualFold(m.Name, target)
}

func (n *Machine) localToolMachine() ToolMachine {
	id := n.MachineID()
	return ToolMachine{
		ID:     id,
		Name:   cmp.Or(n.Name(), id),
		Online: true,
		Local:  true,
	}
}

func (n *Machine) meshPeers(ctx context.Context, targetMachine string, g *identityv1.Grant) ([]ToolMachine, error) {
	local := n.localToolMachine()
	var peers []ToolMachine
	if n.cfg.MeshPeers != nil {
		list, err := n.cfg.MeshPeers(ctx, targetMachine)
		if err == nil && len(list) > 0 {
			hasLocal := false
			for _, m := range list {
				if m.ID == local.ID {
					m.Local = true
					m.Online = true
					if m.Name == "" {
						m.Name = local.Name
					}
					hasLocal = true
				}
				peers = append(peers, m)
			}
			if !hasLocal {
				peers = append(peers, local)
			}
		} else {
			peers = []ToolMachine{local}
		}
	} else if creds := n.herCredentials(); creds != nil && creds.RelayURL != "" && creds.Grant != nil {
		pc, trust, err := n.herMeshPeerClient(ctx, creds)
		if err == nil && pc != nil {
			hc, err := pc.Control()
			if err == nil {
				res, err := relayv1connect.NewClientControlServiceClient(hc, "http://relay", transport.ClientNoCompression).ListMachines(ctx, &relayv1.ListMachinesRequest{})
				if err == nil {
					hasLocal := false
					var entries []ToolMachine
					for _, e := range res.Machines {
						nc, _, vErr := trust.VerifyMachineCert(e.MachineCert)
						if vErr != nil {
							continue
						}
						if nc.MachineId == local.ID {
							hasLocal = true
							entries = append(entries, local)
							continue
						}
						tm := ToolMachine{
							ID:       nc.MachineId,
							Name:     cmp.Or(e.Name, nc.MachineId),
							Online:   e.Online,
							LastSeen: e.LastSeen,
						}
						entries = append(entries, tm)
					}
					if !hasLocal {
						entries = append(entries, local)
					}
					var wg sync.WaitGroup
					for i := range entries {
						if entries[i].Local || !entries[i].Online || !matchesMachineTarget(entries[i], targetMachine) {
							continue
						}
						if g != nil && !identity.Allows(g.MachineIds, entries[i].ID) {
							continue
						}
						wg.Add(1)
						go func(idx int) {
							defer wg.Done()
							dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
							defer cancel()
							pm, mErr := pc.Machine(dctx, entries[idx].ID)
							if mErr != nil {
								entries[idx].Error = mErr.Error()
								return
							}
							if pm.Name != "" {
								entries[idx].Name = pm.Name
							}
							entries[idx].Session = pm.Session
							entries[idx].Info = pm.Info
						}(i)
					}
					wg.Wait()
					peers = entries
				}
			}
		}
		if len(peers) == 0 {
			peers = []ToolMachine{local}
		}
	} else {
		peers = []ToolMachine{local}
	}

	var visible []ToolMachine
	for _, m := range peers {
		if g != nil && !identity.Allows(g.MachineIds, m.ID) {
			continue
		}
		if m.Name == "" {
			m.Name = m.ID
		}
		visible = append(visible, m)
	}
	slices.SortFunc(visible, func(a, b ToolMachine) int { return strings.Compare(a.Name, b.Name) })

	if targetMachine != "" {
		for _, m := range visible {
			if m.ID == targetMachine || m.Name == targetMachine {
				return []ToolMachine{m}, nil
			}
		}
		for _, m := range visible {
			if strings.EqualFold(m.Name, targetMachine) {
				return []ToolMachine{m}, nil
			}
		}
		return nil, &toolMeshError{kind: "not_found", msg: fmt.Sprintf("no machine %q", targetMachine)}
	}
	return visible, nil
}

type toolMeshError struct {
	kind string
	msg  string
}

func (e *toolMeshError) Error() string { return e.msg }

func writeToolError(w http.ResponseWriter, status int, kind, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg, "kind": kind})
}

func (n *Machine) mountMeshReadHandlers(mux *http.ServeMux) {
	mux.HandleFunc("POST /mesh/projects", n.handleToolProjects)
	mux.HandleFunc("POST /mesh/sessions/list", n.handleToolListSessions)
	mux.HandleFunc("POST /mesh/sessions/search", n.handleToolSearchSessions)

	readOnlyInterceptor := connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			proc := req.Spec().Procedure
			if proc != sessionv1connect.SessionServiceGetSessionProcedure &&
				proc != sessionv1connect.SessionServiceGetDiffProcedure {
				return nil, connect.NewError(connect.CodePermissionDenied, errors.New("hermesh session tools inside a session are read-only"))
			}
			return next(ctx, req)
		}
	})
	svcPath, svcHandler := sessionv1connect.NewSessionServiceHandler(
		&sessionToolsSessionSvc{n: n},
		connect.WithInterceptors(readOnlyInterceptor, hideSeenFrom{hide: func(context.Context) bool { return true }}),
	)
	mux.Handle(svcPath, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		token, _ := strings.CutPrefix(auth, "Bearer ")
		caller, status, err := n.resolveToolCaller(strings.TrimSpace(token))
		if err != nil {
			http.Error(w, err.Error(), status)
			return
		}
		if r.URL.Path != sessionv1connect.SessionServiceGetSessionProcedure &&
			r.URL.Path != sessionv1connect.SessionServiceGetDiffProcedure {
			// Still let Connect format unary errors; block streaming RPCs directly with 403/Connect error.
			if r.Header.Get("Connect-Protocol-Version") == "" && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/proto") && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				http.Error(w, "permission denied", http.StatusForbidden)
				return
			}
		}
		ctx := context.WithValue(r.Context(), toolCallCtxKey{}, &toolCallContext{
			caller: caller,
			header: w.Header(),
		})
		svcHandler.ServeHTTP(w, r.WithContext(ctx))
	}))
}

func (n *Machine) handleToolProjects(w http.ResponseWriter, r *http.Request) {
	var req ToolProjectsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeToolError(w, http.StatusBadRequest, "usage", "bad request")
		return
	}
	caller, status, err := n.resolveToolCaller(req.Token)
	if err != nil {
		writeToolError(w, status, "permission_denied", err.Error())
		return
	}
	peers, err := n.meshPeers(r.Context(), req.Machine, caller.grant)
	if err != nil {
		var me *toolMeshError
		if errors.As(err, &me) {
			writeToolError(w, http.StatusNotFound, me.kind, me.msg)
			return
		}
		writeToolError(w, http.StatusUnprocessableEntity, "error", err.Error())
		return
	}

	type machineResult struct {
		entry   ToolMachineProjects
		offline *ToolOfflineMachine
	}
	results := make([]machineResult, len(peers))
	var wg sync.WaitGroup
	for i, m := range peers {
		if m.Local {
			n.CheckAgents(false, AgentsOnce)
			st := n.statusFor(caller.mp)
			prRes, pErr := (&machineService{n: n}).projects(r.Context(), caller.mp, true)
			if pErr != nil {
				results[i].offline = &ToolOfflineMachine{Machine: m.Name, MachineID: m.ID, Error: pErr.Error()}
				continue
			}
			stBytes, _ := proto.Marshal(st)
			var pBytes [][]byte
			for _, p := range prRes.GetProjects() {
				b, _ := proto.Marshal(p)
				pBytes = append(pBytes, b)
			}
			results[i].entry = ToolMachineProjects{
				MachineID:   m.ID,
				MachineName: m.Name,
				Status:      stBytes,
				Projects:    pBytes,
			}
			continue
		}
		if !m.Online || m.Info == nil {
			results[i].offline = &ToolOfflineMachine{Machine: m.Name, MachineID: m.ID, LastSeen: m.LastSeen, Error: m.Error}
			continue
		}
		wg.Add(1)
		go func(idx int, tm ToolMachine) {
			defer wg.Done()
			var info *machinev1.GetInfoResponse
			var infoErr error
			got := make(chan struct{})
			go func() {
				info, infoErr = tm.Info.GetInfo(r.Context(), &machinev1.GetInfoRequest{})
				close(got)
			}()
			prRes, pErr := tm.Info.ListProjects(r.Context(), &machinev1.ListProjectsRequest{})
			<-got
			if pErr != nil {
				results[idx].offline = &ToolOfflineMachine{Machine: tm.Name, MachineID: tm.ID, LastSeen: tm.LastSeen, Error: pErr.Error()}
				return
			}
			if infoErr != nil {
				results[idx].offline = &ToolOfflineMachine{Machine: tm.Name, MachineID: tm.ID, LastSeen: tm.LastSeen, Error: infoErr.Error()}
				return
			}
			name := tm.Name
			if info.GetMachineName() != "" {
				name = info.GetMachineName()
			}
			stBytes, _ := proto.Marshal(info.GetStatus())
			var pBytes [][]byte
			for _, p := range prRes.GetProjects() {
				if caller.grant != nil && !identity.Allows(caller.grant.ProjectIds, p.GetProjectId()) {
					continue
				}
				b, _ := proto.Marshal(p)
				pBytes = append(pBytes, b)
			}
			results[idx].entry = ToolMachineProjects{
				MachineID:   tm.ID,
				MachineName: name,
				Status:      stBytes,
				Projects:    pBytes,
			}
		}(i, m)
	}
	wg.Wait()

	allowedAgents := []string{"*"}
	if caller.grant != nil && len(caller.grant.Agents) > 0 {
		allowedAgents = slices.Clone(caller.grant.Agents)
	}
	out := ToolProjectsResponse{
		Machines:      make([]ToolMachineProjects, 0, len(peers)),
		AllowedAgents: allowedAgents,
		Offline:       []ToolOfflineMachine{},
	}
	for _, res := range results {
		if res.offline != nil {
			out.Offline = append(out.Offline, *res.offline)
		} else if res.entry.MachineID != "" {
			out.Machines = append(out.Machines, res.entry)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (n *Machine) handleToolListSessions(w http.ResponseWriter, r *http.Request) {
	var req ToolListSessionsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeToolError(w, http.StatusBadRequest, "usage", "bad request")
		return
	}
	caller, status, err := n.resolveToolCaller(req.Token)
	if err != nil {
		writeToolError(w, status, "permission_denied", err.Error())
		return
	}
	peers, err := n.meshPeers(r.Context(), req.Machine, caller.grant)
	if err != nil {
		var me *toolMeshError
		if errors.As(err, &me) {
			writeToolError(w, http.StatusNotFound, me.kind, me.msg)
			return
		}
		writeToolError(w, http.StatusUnprocessableEntity, "error", err.Error())
		return
	}

	var sinceTS *timestamppb.Timestamp
	if req.SinceUnixNano > 0 {
		sinceTS = timestamppb.New(time.Unix(0, req.SinceUnixNano))
	}
	limit := req.Limit
	if limit == 0 {
		limit = 50
	} else if limit > 200 {
		limit = 200
	}

	names := map[string]string{}
	for _, m := range peers {
		names[m.ID] = m.Name
	}
	type listPart struct {
		sessions []*sessionv1.Session
		offline  *ToolOfflineMachine
	}
	parts := make([]listPart, len(peers))
	var wg sync.WaitGroup
	for i, m := range peers {
		if m.Local {
			list, _, lErr := n.ListSessionsPage(r.Context(), caller.mp, &sessionv1.ListSessionsRequest{
				ProjectId:       req.ProjectID,
				Status:          sessionv1.SessionStatus(req.Status),
				IncludeArchived: req.IncludeArchived,
				Since:           sinceTS,
				Limit:           limit,
			})
			if lErr != nil {
				parts[i].offline = &ToolOfflineMachine{Machine: m.Name, MachineID: m.ID, Error: lErr.Error()}
				continue
			}
			for _, s := range list {
				if !req.IncludeArchived && req.Status == 0 && s.GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
					continue
				}
				if canReadSession(caller.grant, m.ID, s) {
					parts[i].sessions = append(parts[i].sessions, s)
				}
			}
			continue
		}
		if !m.Online || m.Session == nil {
			parts[i].offline = &ToolOfflineMachine{Machine: m.Name, MachineID: m.ID, LastSeen: m.LastSeen, Error: m.Error}
			continue
		}
		wg.Add(1)
		go func(idx int, tm ToolMachine) {
			defer wg.Done()
			res, lErr := tm.Session.ListSessions(r.Context(), &sessionv1.ListSessionsRequest{
				ProjectId:       req.ProjectID,
				Status:          sessionv1.SessionStatus(req.Status),
				IncludeArchived: req.IncludeArchived,
				Since:           sinceTS,
				Limit:           limit,
			})
			if lErr != nil {
				parts[idx].offline = &ToolOfflineMachine{Machine: tm.Name, MachineID: tm.ID, LastSeen: tm.LastSeen, Error: lErr.Error()}
				return
			}
			for _, s := range res.GetSessions() {
				if !req.IncludeArchived && req.Status == 0 && s.GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
					continue
				}
				if canReadSession(caller.grant, tm.ID, s) {
					parts[idx].sessions = append(parts[idx].sessions, s)
				}
			}
		}(i, m)
	}
	wg.Wait()

	var all []*sessionv1.Session
	var offline []ToolOfflineMachine
	for _, p := range parts {
		if p.offline != nil {
			offline = append(offline, *p.offline)
		}
		all = append(all, p.sessions...)
	}
	slices.SortFunc(all, NewestFirst)
	if len(all) > int(limit) {
		all = all[:limit]
	}
	raw := make([][]byte, 0, len(all))
	for _, s := range all {
		b, _ := proto.Marshal(s)
		raw = append(raw, b)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(ToolListSessionsResponse{
		Sessions: raw,
		Names:    names,
		Offline:  offline,
	})
}

func (n *Machine) handleToolSearchSessions(w http.ResponseWriter, r *http.Request) {
	var req ToolSearchSessionsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeToolError(w, http.StatusBadRequest, "usage", "bad request")
		return
	}
	caller, status, err := n.resolveToolCaller(req.Token)
	if err != nil {
		writeToolError(w, status, "permission_denied", err.Error())
		return
	}
	peers, err := n.meshPeers(r.Context(), req.Machine, caller.grant)
	if err != nil {
		var me *toolMeshError
		if errors.As(err, &me) {
			writeToolError(w, http.StatusNotFound, me.kind, me.msg)
			return
		}
		writeToolError(w, http.StatusUnprocessableEntity, "error", err.Error())
		return
	}

	var sinceTS *timestamppb.Timestamp
	if req.SinceUnixNano > 0 {
		sinceTS = timestamppb.New(time.Unix(0, req.SinceUnixNano))
	}
	limit := req.Limit
	if limit == 0 {
		limit = 20
	} else if limit > 50 {
		limit = 50
	}

	names := map[string]string{}
	for _, m := range peers {
		names[m.ID] = m.Name
	}
	type searchPart struct {
		hits    []*sessionv1.SessionSearchHit
		offline *ToolOfflineMachine
	}
	parts := make([]searchPart, len(peers))
	var wg sync.WaitGroup
	for i, m := range peers {
		if m.Local {
			if n.sessions == nil {
				continue
			}
			res, sErr := n.sessions.SearchSessions(r.Context(), caller.kp, &sessionv1.SearchSessionsRequest{
				ProjectId:       req.ProjectID,
				Query:           req.Query,
				IncludeArchived: req.IncludeArchived,
				Since:           sinceTS,
				Limit:           limit,
			})
			if sErr != nil {
				parts[i].offline = &ToolOfflineMachine{Machine: m.Name, MachineID: m.ID, Error: sErr.Error()}
				continue
			}
			for _, h := range res.GetHits() {
				if canReadSession(caller.grant, m.ID, h.GetSession()) {
					parts[i].hits = append(parts[i].hits, h)
				}
			}
			continue
		}
		if !m.Online || m.Session == nil {
			parts[i].offline = &ToolOfflineMachine{Machine: m.Name, MachineID: m.ID, LastSeen: m.LastSeen, Error: m.Error}
			continue
		}
		wg.Add(1)
		go func(idx int, tm ToolMachine) {
			defer wg.Done()
			res, sErr := tm.Session.SearchSessions(r.Context(), &sessionv1.SearchSessionsRequest{
				ProjectId:       req.ProjectID,
				Query:           req.Query,
				IncludeArchived: req.IncludeArchived,
				Since:           sinceTS,
				Limit:           limit,
			})
			if sErr != nil {
				parts[idx].offline = &ToolOfflineMachine{Machine: tm.Name, MachineID: tm.ID, LastSeen: tm.LastSeen, Error: sErr.Error()}
				return
			}
			for _, h := range res.GetHits() {
				if h.GetSession() != nil && h.GetSession().MachineId == "" {
					cp := proto.CloneOf(h)
					cp.Session.MachineId = tm.ID
					h = cp
				}
				if canReadSession(caller.grant, tm.ID, h.GetSession()) {
					parts[idx].hits = append(parts[idx].hits, h)
				}
			}
		}(i, m)
	}
	wg.Wait()

	var all []*sessionv1.SessionSearchHit
	var offline []ToolOfflineMachine
	for _, p := range parts {
		if p.offline != nil {
			offline = append(offline, *p.offline)
		}
		all = append(all, p.hits...)
	}
	slices.SortFunc(all, func(x, y *sessionv1.SessionSearchHit) int {
		return NewestFirst(x.GetSession(), y.GetSession())
	})
	if len(all) > int(limit) {
		all = all[:limit]
	}
	raw := make([][]byte, 0, len(all))
	for _, h := range all {
		b, _ := proto.Marshal(h)
		raw = append(raw, b)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(ToolSearchSessionsResponse{
		Hits:    raw,
		Names:   names,
		Offline: offline,
	})
}

type sessionToolsSessionSvc struct {
	sessionv1connect.UnimplementedSessionServiceHandler
	n *Machine
}

func (s *sessionToolsSessionSvc) callCtx(ctx context.Context) (*toolCallContext, error) {
	tc, ok := ctx.Value(toolCallCtxKey{}).(*toolCallContext)
	if !ok || tc == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing tool session credentials"))
	}
	return tc, nil
}

func (s *sessionToolsSessionSvc) setMachineHeader(tc *toolCallContext, name string) {
	if tc != nil && tc.header != nil && name != "" {
		tc.header.Set(ToolMachineNameHeader, name)
	}
}

func (s *sessionToolsSessionSvc) GetSession(ctx context.Context, req *sessionv1.GetSessionRequest) (*sessionv1.GetSessionResponse, error) {
	tc, err := s.callCtx(ctx)
	if err != nil {
		return nil, err
	}
	caller := tc.caller
	localID := s.n.MachineID()
	localName := cmp.Or(s.n.Name(), localID)

	if s.n.sessions != nil {
		if rec, err := s.n.sessions.Store().Session(req.GetSessionId()); err == nil && rec != nil {
			if !canReadSession(caller.grant, localID, rec) {
				return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no session %q on the machines this client can reach", req.GetSessionId()))
			}
			proj, err := s.n.sessions.GetSession(ctx, caller.kp, req.GetSessionId())
			if err != nil {
				return nil, err
			}
			s.setMachineHeader(tc, localName)
			return &sessionv1.GetSessionResponse{Projection: proj}, nil
		}
	}

	peers, _ := s.n.meshPeers(ctx, "", caller.grant)
	var ownerPeer *ToolMachine
	for i := range peers {
		if !peers[i].Local && kernel.OwnsSession(peers[i].ID, req.GetSessionId()) {
			ownerPeer = &peers[i]
			break
		}
	}
	if ownerPeer != nil {
		if ownerPeer.Online && ownerPeer.Session != nil {
			res, err := ownerPeer.Session.GetSession(ctx, req)
			if err == nil {
				if !canReadSession(caller.grant, ownerPeer.ID, res.GetProjection().GetSession()) {
					return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no session %q on the machines this client can reach", req.GetSessionId()))
				}
				s.setMachineHeader(tc, ownerPeer.Name)
				return res, nil
			}
			if code := connect.CodeOf(err); code == connect.CodeNotFound || code == connect.CodePermissionDenied {
				return nil, err
			}
		}
		if s.n.cfg.CachedSession != nil {
			if proj := s.n.cfg.CachedSession(req.GetSessionId()); proj != nil && canReadSession(caller.grant, ownerPeer.ID, proj.GetSession()) {
				s.setMachineHeader(tc, ownerPeer.Name)
				return &sessionv1.GetSessionResponse{Projection: proj}, nil
			}
		}
		why := cmp.Or(ownerPeer.Error, "offline")
		return nil, connect.NewError(connect.CodeUnavailable, fmt.Errorf("machine %s cannot be reached (%s)", ownerPeer.Name, why))
	}

	if s.n.cfg.CachedSession != nil {
		if proj := s.n.cfg.CachedSession(req.GetSessionId()); proj != nil && canReadSession(caller.grant, proj.GetSession().GetMachineId(), proj.GetSession()) {
			name := cmp.Or(proj.GetSession().GetMachineId(), localName)
			for _, m := range peers {
				if m.ID == proj.GetSession().GetMachineId() {
					name = m.Name
					break
				}
			}
			s.setMachineHeader(tc, name)
			return &sessionv1.GetSessionResponse{Projection: proj}, nil
		}
	}
	return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no session %q on the machines this client can reach", req.GetSessionId()))
}

func (s *sessionToolsSessionSvc) GetDiff(ctx context.Context, req *sessionv1.GetDiffRequest) (*sessionv1.GetDiffResponse, error) {
	tc, err := s.callCtx(ctx)
	if err != nil {
		return nil, err
	}
	caller := tc.caller
	localID := s.n.MachineID()
	localName := cmp.Or(s.n.Name(), localID)

	if s.n.sessions != nil {
		if rec, err := s.n.sessions.Store().Session(req.GetSessionId()); err == nil && rec != nil {
			if !canReadSession(caller.grant, localID, rec) {
				return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no session %q on the machines this client can reach", req.GetSessionId()))
			}
			res, err := s.n.sessions.GetDiff(ctx, caller.kp, req)
			if err != nil {
				return nil, err
			}
			s.setMachineHeader(tc, localName)
			return res, nil
		}
	}

	peers, _ := s.n.meshPeers(ctx, "", caller.grant)
	var ownerPeer *ToolMachine
	for i := range peers {
		if !peers[i].Local && kernel.OwnsSession(peers[i].ID, req.GetSessionId()) {
			ownerPeer = &peers[i]
			break
		}
	}
	if ownerPeer == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no session %q on the machines this client can reach", req.GetSessionId()))
	}
	if !ownerPeer.Online || ownerPeer.Session == nil {
		why := cmp.Or(ownerPeer.Error, "offline")
		return nil, connect.NewError(connect.CodeUnavailable, fmt.Errorf("machine %s cannot be reached (%s)", ownerPeer.Name, why))
	}
	if req.GetOffset() == 0 {
		sRes, sErr := ownerPeer.Session.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: req.GetSessionId()})
		if sErr != nil {
			return nil, sErr
		}
		if !canReadSession(caller.grant, ownerPeer.ID, sRes.GetProjection().GetSession()) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no session %q on the machines this client can reach", req.GetSessionId()))
		}
	}
	res, err := ownerPeer.Session.GetDiff(ctx, req)
	if err != nil {
		return nil, err
	}
	s.setMachineHeader(tc, ownerPeer.Name)
	return res, nil
}
