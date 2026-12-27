package machine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/session/v1/sessionv1connect"
	"github.com/hermeshai/hermesh/internal/kernel"
	"github.com/hermeshai/hermesh/internal/kernel/vcs"
	"github.com/hermeshai/hermesh/pkg/identity"
)

type machineSessionService struct {
	sessionv1connect.SessionServiceHandler
	n *Machine
}

func newMachineSessionService(n *Machine) sessionv1connect.SessionServiceHandler {
	return &machineSessionService{
		SessionServiceHandler: kernel.NewService(n.sessions, n.sessionPrincipal),
		n:                     n,
	}
}

func (s *machineSessionService) ListSessions(ctx context.Context, req *sessionv1.ListSessionsRequest) (*sessionv1.ListSessionsResponse, error) {
	list, next, err := s.n.ListSessionsPage(ctx, principalFrom(ctx), req)
	if err != nil {
		return nil, err
	}
	return &sessionv1.ListSessionsResponse{Sessions: list, Next: next}, nil
}

func (s *machineSessionService) WatchSessions(ctx context.Context, req *sessionv1.WatchSessionsRequest, stream *connect.ServerStream[sessionv1.WatchSessionsResponse]) error {
	send := stream.Send
	if req.View == sessionv1.SessionView_SESSION_VIEW_BASIC {
		send = func(m *sessionv1.WatchSessionsResponse) error {
			return stream.Send(&sessionv1.WatchSessionsResponse{
				Snapshot:          m.Snapshot,
				Sessions:          BasicSessions(m.Sessions),
				DeletedSessionIds: m.DeletedSessionIds,
			})
		}
	}
	return s.n.sessions.WatchSessions(ctx, s.n.sessionPrincipal(ctx), req.IncludeArchived, send)
}

// SubscribeSession, for a visitor, also notes when they stopped watching.
func (s *machineSessionService) SubscribeSession(ctx context.Context, req *sessionv1.SubscribeSessionRequest, stream *connect.ServerStream[sessionv1.SessionEvent]) error {
	if p := principalFrom(ctx); p != nil && p.Kind == PrincipalVisitor && p.sees(req.SessionId) {
		s.n.audit.Log(AuditRecord{Kind: "share_view", Subject: p.ID(), Decision: "allow", Detail: "session " + req.SessionId + " under share " + p.Share.GetShareId()})
		defer s.n.visitorLeft(p, req.SessionId)
	}
	return s.SessionServiceHandler.SubscribeSession(ctx, req, stream)
}

type machineService struct{ n *Machine }

func (s *machineService) GetInfo(ctx context.Context, req *machinev1.GetInfoRequest) (*machinev1.GetInfoResponse, error) {
	// An agent about to pick where to work waits for a fresh check of the
	// coding agents; the owner's devices get what is known (and start the
	// first check), or wait for a new one when the person asked (Check
	// Again).
	switch {
	case principalFrom(ctx).Kind == PrincipalVisitor:
		// A visitor learns the machine's name and version, and starts nothing on it.
	case req.Recheck && principalFrom(ctx).Kind == PrincipalOwner:
		var done <-chan struct{}
		if req.Limits {
			done = s.n.CheckLimits()
		} else {
			if s.n.cfg.Updater != nil {
				s.n.cfg.Updater.CheckNow(ctx)
			}
			done = s.n.CheckAgents(true, 0)
		}
		select {
		case <-done:
		case <-ctx.Done():
		}
	case req.Updates && principalFrom(ctx).Kind == PrincipalOwner:
		done := s.n.CheckAgents(false, AgentsFresh)
		s.n.LookUpReleases(ctx)
		select {
		case <-done:
		case <-ctx.Done():
		}
	case principalFrom(ctx).Kind == PrincipalClient:
		select {
		case <-s.n.CheckAgents(false, AgentsFresh):
		case <-ctx.Done():
		}
	default:
		s.n.CheckAgents(false, AgentsOnce)
	}
	return &machinev1.GetInfoResponse{MachineId: s.n.MachineID(), MachineName: s.n.Name(), Status: s.n.statusFor(principalFrom(ctx))}, nil
}

func (s *machineService) Watch(ctx context.Context, req *machinev1.WatchRequest, stream *connect.ServerStream[machinev1.WatchResponse]) error {
	return s.n.Watch(ctx, principalFrom(ctx), req, stream.Send)
}

func (s *machineService) PullWork(ctx context.Context, req *machinev1.PullWorkRequest) (*machinev1.PullWorkResponse, error) {
	return s.n.PullWork(ctx, principalFrom(ctx), req)
}

func (s *machineService) PunchDirect(ctx context.Context, req *machinev1.PunchDirectRequest) (*machinev1.PunchDirectResponse, error) {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("direct punch requires owner"))
	}
	addrs := s.n.punchDirect(req.Targets)
	return &machinev1.PunchDirectResponse{DirectQuicAddrs: addrs}, nil
}

func (s *machineService) ListSessionModels(ctx context.Context, req *machinev1.ListSessionModelsRequest) (*machinev1.ListSessionModelsResponse, error) {
	if req.SessionId == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("session_id is required"))
	}
	p := principalFrom(ctx)
	if p.Kind == PrincipalVisitor && !kernel.Collaborates(p.visitorSessions()[req.SessionId]) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("this session is shared with you to observe"))
	}
	if s.n.sessions == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("sessions are not running"))
	}
	agents, err := s.n.sessions.SessionAgentModels(ctx, req.SessionId)
	if err != nil {
		return nil, err
	}
	return &machinev1.ListSessionModelsResponse{Agents: agents}, nil
}

func (s *machineService) ListProjects(ctx context.Context, _ *machinev1.ListProjectsRequest) (*machinev1.ListProjectsResponse, error) {
	return s.projects(ctx, principalFrom(ctx), true)
}

// projects lists the projects p may see; with base, each one's base branch
// (a git call per project).
func (s *machineService) projects(ctx context.Context, p *Principal, base bool) (*machinev1.ListProjectsResponse, error) {
	if p.Kind == PrincipalVisitor {
		return s.n.visitorProjects(ctx, p), nil
	}
	projects, err := s.n.st.Projects()
	if err != nil {
		return nil, err
	}
	active := s.n.ActiveByProject()
	paths := map[string]string{}
	for _, pr := range projects {
		paths[pr.ID] = pr.Path
	}
	out := &machinev1.ListProjectsResponse{}
	for _, pr := range projects {
		if p.Kind == PrincipalClient && !identity.Allows(p.Grant.ProjectIds, pr.ID) {
			continue
		}
		if pr.Group() {
			// repo false: a member's folder was moved or is no repository now (docs/project-groups.md §4.11).
			mp := &machinev1.Project{ProjectId: pr.ID, Workspace: identityv1.Workspace_WORKSPACE_WORKTREE, Path: pr.Path,
				Description: pr.Description, ActiveSessions: active[pr.ID], Repo: true, Icon: s.n.icons().icon(p, pr.ID)}
			for _, m := range pr.Members {
				mp.Members = append(mp.Members, &identityv1.ProjectGroupMember{ProjectId: m, OffByDefault: slices.Contains(pr.Off, m)})
				mp.Repo = mp.Repo && isRepoTop(paths[m])
			}
			out.Projects = append(out.Projects, mp)
			continue
		}
		isRepo := isRepoTop(pr.Path)
		mp := &machinev1.Project{ProjectId: pr.ID, DefaultBaseRef: pr.DefaultBaseRef, Workspace: pr.Workspace,
			Path: pr.Path, Description: pr.Description, ActiveSessions: active[pr.ID], Repo: isRepo, Icon: s.n.icons().icon(p, pr.ID)}
		if isRepo {
			if fp := vcs.ProbeRepoFingerprint(ctx, pr.Path); fp.CanonicalRemote != "" || fp.RootCommit != "" {
				mp.RepoIdentity = &machinev1.RepoIdentity{
					CanonicalRemote: fp.CanonicalRemote,
					RootCommit:      fp.RootCommit,
				}
			}
		}
		if base {
			mp.Base = projectBase(ctx, pr)
		}
		out.Projects = append(out.Projects, mp)
	}
	return out, nil
}

// projectWorkspace checks a project directory for a workspace mode; an
// unspecified mode is a worktree for a git repository root and in place
// for any other directory.
func projectWorkspace(ctx context.Context, mode identityv1.Workspace, path string) (identityv1.Workspace, string, error) {
	// "~/app", as a device types it or the repositories found are shown
	// (on Windows also "~\app").
	if home, err := os.UserHomeDir(); err == nil && (path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, "~"+string(filepath.Separator))) {
		path = filepath.Join(home, path[1:])
	}
	switch mode {
	case identityv1.Workspace_WORKSPACE_WORKTREE:
		p, err := ValidateRepo(ctx, path)
		if err != nil {
			err = fmt.Errorf("%w (a project without git works in place)", err)
		}
		return mode, p, err
	case identityv1.Workspace_WORKSPACE_IN_PLACE:
		p, err := ValidateDir(path)
		return mode, p, err
	}
	if p, err := ValidateRepo(ctx, path); err == nil {
		return identityv1.Workspace_WORKSPACE_WORKTREE, p, nil
	}
	p, err := ValidateDir(path)
	return identityv1.Workspace_WORKSPACE_IN_PLACE, p, err
}

// samePath: two project folders are the same folder (mount aliases and links
// resolved where they still exist).
func samePath(a, b string) bool {
	if fiA, err := os.Stat(a); err == nil {
		if fiB, err := os.Stat(b); err == nil && os.SameFile(fiA, fiB) {
			return true
		}
	}
	if ra, err := filepath.EvalSymlinks(a); err == nil {
		a = ra
	}
	if rb, err := filepath.EvalSymlinks(b); err == nil {
		b = rb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

type adminService struct{ n *Machine }

// maxDescription is the longest project description, in characters.
const maxDescription = 200

func (s *adminService) ApplyAdminCommand(ctx context.Context, req *machinev1.ApplyAdminCommandRequest) (*machinev1.ApplyAdminCommandResponse, error) {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("owner only"))
	}
	apply := s.n.ApplyAdminCommand
	if req.Settings != nil {
		apply = func(ctx context.Context, _ *identityv1.Signed) (string, error) {
			return s.n.ApplySettings(ctx, req.Settings)
		}
	}
	msg, err := apply(ctx, req.Command)
	if err != nil {
		return nil, err
	}
	return &machinev1.ApplyAdminCommandResponse{Message: msg}, nil
}

func (s *adminService) PushShares(ctx context.Context, req *machinev1.PushSharesRequest) (*machinev1.PushSharesResponse, error) {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("owner only"))
	}
	return &machinev1.PushSharesResponse{Applied: s.n.pushShares(req.Shares)}, nil
}

func (s *adminService) PushRevocations(ctx context.Context, req *machinev1.PushRevocationsRequest) (*machinev1.PushRevocationsResponse, error) {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("owner only"))
	}
	if req.RootChain != nil {
		s.n.acceptRootChain(req.RootChain)
	}
	s.n.applyRevocations(req.Revocations)
	return &machinev1.PushRevocationsResponse{Applied: true}, nil
}

func (s *adminService) ListRepos(ctx context.Context, req *machinev1.ListReposRequest) (*machinev1.ListReposResponse, error) {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("owner only"))
	}
	if req.Under != "" {
		repos, err := ReposUnder(ctx, req.Under)
		return &machinev1.ListReposResponse{Repos: repos}, err
	}
	return &machinev1.ListReposResponse{Repos: s.n.FindRepos(ctx)}, nil
}

func (s *adminService) ListFolders(ctx context.Context, req *machinev1.ListFoldersRequest) (*machinev1.ListFoldersResponse, error) {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("owner only"))
	}
	return ListFolders(req.Path, req.Hidden)
}

func (s *adminService) TestAgent(ctx context.Context, req *machinev1.TestAgentRequest) (*machinev1.TestAgentResponse, error) {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("owner only"))
	}
	return s.n.TestAgent(ctx, req.Agent)
}

func (s *adminService) TestNetworkProxy(ctx context.Context, req *machinev1.TestNetworkProxyRequest) (*machinev1.TestNetworkProxyResponse, error) {
	if principalFrom(ctx).Kind != PrincipalOwner {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("owner only"))
	}
	return s.n.TestNetworkProxy(ctx, req.Agent, req.Config)
}

// ApplyAdminCommand verifies a root-signed command and executes it.
func (n *Machine) ApplyAdminCommand(ctx context.Context, signed *identityv1.Signed) (string, error) {
	trust := n.currentTrust()
	if trust == nil {
		return "", connect.NewError(connect.CodePermissionDenied, errors.New("this machine has no owner"))
	}
	cmd, err := trust.VerifyAdminCommand(signed, n.MachineID(), time.Now())
	if err != nil {
		n.audit.Log(AuditRecord{Kind: "admin", Decision: "deny", Reason: err.Error()})
		return "", connect.NewError(connect.CodePermissionDenied, err)
	}
	return n.applyAdmin(ctx, cmd, "owner")
}

// ApplySettings applies an unsigned command from one of the owner's
// trusted devices (the caller checked the principal): only the machine's
// settings, which grant nothing (projects, pausing, the name, agent
// defaults).
func (n *Machine) ApplySettings(ctx context.Context, cmd *identityv1.AdminCommand) (string, error) {
	switch cmd.Command.(type) {
	case *identityv1.AdminCommand_AddProject, *identityv1.AdminCommand_RemoveProject, *identityv1.AdminCommand_SetProjectGroup, *identityv1.AdminCommand_SetPaused, *identityv1.AdminCommand_SetName,
		*identityv1.AdminCommand_SetAgentDefaults, *identityv1.AdminCommand_SetAgentEnabled, *identityv1.AdminCommand_SetNetworkProxy,
		*identityv1.AdminCommand_CreateFolder, *identityv1.AdminCommand_SetMaxRuntimeMode, *identityv1.AdminCommand_SetWorkspacePolicy,
		*identityv1.AdminCommand_SetScreenPolicy, *identityv1.AdminCommand_UpdateMachine:
	default:
		n.audit.Log(AuditRecord{Kind: "admin", Decision: "deny", Reason: "unsigned command that is not a setting"})
		return "", connect.NewError(connect.CodePermissionDenied, errors.New("only settings (projects, pausing, the name, agent defaults, storage) may be sent without a signature"))
	}
	if cmd.OwnerId != n.OwnerID() || cmd.TargetMachineId != n.MachineID() {
		return "", connect.NewError(connect.CodePermissionDenied, errors.New("settings for another owner or machine"))
	}
	if cmd.ExpiresAt == nil || time.Now().After(cmd.ExpiresAt.AsTime()) {
		return "", connect.NewError(connect.CodePermissionDenied, errors.New("expired command"))
	}
	return n.applyAdmin(ctx, cmd, "owner device")
}

func (n *Machine) applyAdmin(ctx context.Context, cmd *identityv1.AdminCommand, subject string) (string, error) {
	n.mu.Lock()
	for id, t := range n.adminSeen {
		if time.Since(t) > 10*time.Minute {
			delete(n.adminSeen, id)
		}
	}
	if _, dup := n.adminSeen[cmd.CommandId]; dup {
		n.mu.Unlock()
		return "", connect.NewError(connect.CodeAlreadyExists, errors.New("command already applied"))
	}
	n.adminSeen[cmd.CommandId] = time.Now()
	n.mu.Unlock()
	msg, err := n.execAdmin(ctx, cmd)
	dec := "allow"
	reason := ""
	if err != nil {
		dec, reason = "error", err.Error()
	}
	n.audit.Log(AuditRecord{Kind: "admin", Subject: subject, Action: fmt.Sprintf("%T", cmd.Command), Decision: dec, Reason: reason, Detail: msg})
	return msg, err
}

func (n *Machine) execAdmin(ctx context.Context, cmd *identityv1.AdminCommand) (string, error) {
	switch cmd.Command.(type) {
	case *identityv1.AdminCommand_SetHer, *identityv1.AdminCommand_SetHerAssistantMode, *identityv1.AdminCommand_SetHerCommandConnector:
		if n.cfg.TestBeforeHer {
			return "", connect.NewError(connect.CodeInvalidArgument, errors.New("unknown admin command")) // as 0.1.4 answered
		}
	}
	switch c := cmd.Command.(type) {
	case *identityv1.AdminCommand_AddProject:
		p := c.AddProject
		if !identity.ValidProjectID(p.ProjectId) {
			return "", connect.NewError(connect.CodeInvalidArgument, errors.New(identity.ProjectIDError))
		}
		if p.ProjectId == kernel.ScratchProjectID {
			return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%q is the name of the machine's temporary workspace; choose another", kernel.ScratchProjectID))
		}
		if utf8.RuneCountInString(p.Description) > maxDescription {
			return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("the description is longer than %d characters", maxDescription))
		}
		// p.Agents, from an older device, is ignored: every signed-in agent
		// provider may work here (docs/settings-environments.md §5.6).
		mode, path, err := projectWorkspace(ctx, p.Workspace, p.Path)
		if err != nil {
			return "", connect.NewError(connect.CodeInvalidArgument, err)
		}
		base := p.DefaultBaseRef
		if mode == identityv1.Workspace_WORKSPACE_IN_PLACE {
			if base != "" {
				return "", connect.NewError(connect.CodeInvalidArgument, errors.New("an in-place project has no base ref (sessions work in the directory as it is)"))
			}
		} else if base == "" {
			base = "HEAD"
		}
		// Adding a project again with its own folder changes its settings (the
		// apps do this); pointing an existing name at another folder would move
		// every grant that names it there, so that takes a remove first. Adding a
		// second name for the same underlying folder (e.g. through a bind mount)
		// is also refused so one directory never becomes two projects.
		if old, err := n.st.Project(p.ProjectId); err != nil {
			return "", err
		} else if old != nil {
			if old.Group() {
				// An app from before project groups edits a project by adding it again: that
				// would make the group a plain project (docs/project-groups.md §4.10).
				return "", connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("%q is a project group; update the app to change it", p.ProjectId))
			}
			if !samePath(old.Path, path) {
				return "", connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("project %q is already the folder %s; remove it first to use another folder", p.ProjectId, old.Path))
			}
			path = old.Path
		} else if all, err := n.st.Projects(); err != nil {
			return "", err
		} else {
			for _, ex := range all {
				if !ex.Group() && samePath(ex.Path, path) {
					return "", connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("folder %s is already the project %q", path, ex.ID))
				}
			}
		}
		defer n.changes().project(p.ProjectId)
		if err := n.st.PutProject(Project{ID: p.ProjectId, Path: path, DefaultBaseRef: base, Workspace: mode, Description: strings.TrimSpace(p.Description)}); err != nil {
			return "", err
		}
		n.icons().check(p.ProjectId)
		if n.sessions != nil {
			_ = n.sessions.SyncWorkspace(p.ProjectId, path, base, mode, strings.TrimSpace(p.Description), nil)
		}
		if n.her != nil {
			n.her.MeshChanged()
		}
		if mode == identityv1.Workspace_WORKSPACE_IN_PLACE {
			return "project " + p.ProjectId + " added (sessions work in place)", nil
		}
		return "project " + p.ProjectId + " added (a worktree per session)", nil
	case *identityv1.AdminCommand_SetProjectGroup:
		return n.setProjectGroup(ctx, c.SetProjectGroup)
	case *identityv1.AdminCommand_RemoveProject:
		if g, err := n.groupOf(c.RemoveProject.ProjectId); err != nil {
			return "", err
		} else if g != "" {
			return "", connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("project %q is in the project group %q; take it out of the group first", c.RemoveProject.ProjectId, g))
		}
		defer n.changes().project(c.RemoveProject.ProjectId)
		if n.sessions != nil && c.RemoveProject.ProjectId != kernel.ScratchProjectID {
			_ = n.sessions.RemoveWorkspace(c.RemoveProject.ProjectId)
		}
		err := n.st.DeleteProject(c.RemoveProject.ProjectId)
		if err == nil {
			n.icons().forget(c.RemoveProject.ProjectId)
		}
		if err == nil && n.her != nil {
			n.her.MeshChanged()
		}
		return "project removed", err
	case *identityv1.AdminCommand_SetName:
		if err := n.SetName(c.SetName.Name); err != nil {
			return "", err
		}
		n.kickStatus()
		if n.her != nil {
			n.her.MeshChanged()
		}
		return "renamed to " + n.Name(), nil
	case *identityv1.AdminCommand_CreateFolder:
		path, err := CreateFolder(ctx, c.CreateFolder)
		if err != nil {
			return "", err
		}
		return "folder " + path + " created", nil
	case *identityv1.AdminCommand_SetMaxRuntimeMode:
		if err := n.setMaxRuntimeMode(c.SetMaxRuntimeMode.Mode); err != nil {
			return "", err
		}
		return "permission mode limited to " + c.SetMaxRuntimeMode.Mode.String(), nil
	case *identityv1.AdminCommand_MaintainProvider:
		return "", n.startProviderOperation(c.MaintainProvider)
	case *identityv1.AdminCommand_SetAgentDefaults:
		if err := n.setAgentDefaults(c.SetAgentDefaults); err != nil {
			return "", connect.NewError(connect.CodeInvalidArgument, err)
		}
		return "defaults set for " + c.SetAgentDefaults.Agent, nil
	case *identityv1.AdminCommand_SetAgentEnabled:
		if err := n.setAgentEnabled(c.SetAgentEnabled.Agent, c.SetAgentEnabled.Enabled); err != nil {
			return "", connect.NewError(connect.CodeInvalidArgument, err)
		}
		return fmt.Sprintf("agent %s enabled=%t", c.SetAgentEnabled.Agent, c.SetAgentEnabled.Enabled), nil
	case *identityv1.AdminCommand_SetNetworkProxy:
		if err := n.setNetworkProxy(c.SetNetworkProxy); err != nil {
			return "", connect.NewError(connect.CodeInvalidArgument, err)
		}
		if c.SetNetworkProxy.GetAgent() != "" {
			return "network proxy updated for " + c.SetNetworkProxy.GetAgent(), nil
		}
		return "network proxy updated", nil
	case *identityv1.AdminCommand_SetPaused:
		n.mu.Lock()
		n.paused = c.SetPaused.Paused
		n.mu.Unlock()
		v := "0"
		if c.SetPaused.Paused {
			v = "1"
		}
		n.st.Set(kPaused, []byte(v))
		if !c.SetPaused.Paused {
			select {
			case n.inboxWake <- struct{}{}:
			default:
			}
		}
		return "paused=" + v, nil
	case *identityv1.AdminCommand_SetWorkspacePolicy:
		if err := n.setAutoRelease(c.SetWorkspacePolicy.AutoRelease); err != nil {
			return "", err
		}
		return fmt.Sprintf("auto-release=%t", c.SetWorkspacePolicy.AutoRelease), nil
	case *identityv1.AdminCommand_SetScreenPolicy:
		if err := n.setScreenPolicy(c.SetScreenPolicy.Enabled); err != nil {
			return "", err
		}
		return fmt.Sprintf("screen=%t", c.SetScreenPolicy.Enabled), nil
	case *identityv1.AdminCommand_UpdateMachine:
		if n.cfg.TestBeforeHer || n.cfg.Updater == nil {
			return "", connect.NewError(connect.CodeFailedPrecondition, errors.New("self-update is not supported on this environment"))
		}
		if err := n.cfg.Updater.Trigger(ctx, c.UpdateMachine.GetWhenIdle()); err != nil {
			return "", connect.NewError(connect.CodeFailedPrecondition, err)
		}
		if c.UpdateMachine.GetWhenIdle() {
			return "update scheduled when idle", nil
		}
		return "update started", nil
	case *identityv1.AdminCommand_SetHer:
		return n.setHer(c.SetHer.Enabled, c.SetHer.Erase)
	case *identityv1.AdminCommand_SetHerAssistantMode, *identityv1.AdminCommand_SetHerCommandConnector:
		return n.execHer(ctx, cmd)
	}
	return "", errUnknownAdmin
}

// errUnknownAdmin answers a command this version doesn't know: one from a
// device newer than this machine (docs/version-skew.md §6.3).
var errUnknownAdmin = connect.NewError(connect.CodeUnimplemented, errors.New("unknown admin command"))

// groupOf names a project group that has the project as a member, or "".
func (n *Machine) groupOf(projectID string) (string, error) {
	all, err := n.st.Projects()
	if err != nil {
		return "", err
	}
	for _, p := range all {
		if slices.Contains(p.Members, projectID) {
			return p.ID, nil
		}
	}
	return "", nil
}

// setProjectGroup adds or changes a project group (docs/project-groups.md §4.1.1): at least
// two of this machine's projects, each a Git repository's top level and none a group, in its
// root folder when it has one. A session already started keeps the members it has. Given the
// name and folder of an in-place project, it makes that project the group (§4.7).
func (n *Machine) setProjectGroup(ctx context.Context, g *identityv1.SetProjectGroup) (string, error) {
	invalid := func(format string, a ...any) (string, error) {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(format, a...))
	}
	if !identity.ValidProjectID(g.ProjectId) {
		return invalid(identity.ProjectIDError)
	}
	if g.ProjectId == kernel.ScratchProjectID {
		return invalid("%q is the name of the machine's temporary workspace; choose another", kernel.ScratchProjectID)
	}
	desc := strings.TrimSpace(g.Description)
	if utf8.RuneCountInString(desc) > maxDescription {
		return invalid("the description is longer than %d characters", maxDescription)
	}
	root := ""
	if g.RootPath != "" {
		home, _ := os.UserHomeDir()
		r, err := fullPath(home, g.RootPath)
		if err != nil {
			return "", err
		}
		if st, err := os.Stat(r); err != nil || !st.IsDir() {
			return invalid("no folder %s", g.RootPath)
		}
		if real, err := filepath.EvalSymlinks(r); err == nil {
			r = real
		}
		if out, err := git(ctx, r, "rev-parse", "--is-inside-work-tree"); err == nil && strings.TrimSpace(out) == "true" {
			return invalid("%s is in a Git repository: a project group's root folder is a plain folder with its repositories in it", g.RootPath)
		}
		root = r
	}
	all, err := n.st.Projects()
	if err != nil {
		return "", err
	}
	old, err := n.st.Project(g.ProjectId)
	if err != nil {
		return "", err
	}
	switch {
	case old == nil:
	case old.Group():
		if !(old.Path == "" && root == "" || old.Path != "" && root != "" && samePath(old.Path, root)) {
			return "", connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the project group %q has its root folder already; remove the group and make it again to change it", g.ProjectId))
		}
	case old.InPlace() && root != "" && samePath(old.Path, root):
		// An in-place project of a folder with repositories in it becomes a group (§4.7).
	default:
		return "", connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("%q is a project, not a project group; choose another name", g.ProjectId))
	}
	if root != "" {
		for _, ex := range all {
			if ex.ID != g.ProjectId && ex.Path != "" && samePath(ex.Path, root) {
				return "", connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("folder %s is already the project %q", root, ex.ID))
			}
		}
	}
	var members, off []string
	for _, m := range g.Members {
		id := m.GetProjectId()
		if id == g.ProjectId {
			return invalid("a project group cannot be its own member")
		}
		if slices.Contains(members, id) {
			return invalid("project %q is in the group twice", id)
		}
		p, err := n.st.Project(id)
		if err != nil {
			return "", err
		}
		switch {
		case p == nil:
			return invalid("this machine has no project %q", id)
		case p.Group():
			return invalid("%q is a project group; a group's members are projects", id)
		case !isRepoTop(p.Path):
			return invalid("project %q (%s) is not a Git repository's top level", id, p.Path)
		case root != "" && !inFolder(root, p.Path):
			return invalid("project %q (%s) is not in the root folder %s", id, p.Path, root)
		}
		members = append(members, id)
		if m.GetOffByDefault() {
			off = append(off, id)
		}
	}
	if len(members) < 2 {
		return invalid("a project group needs at least two projects")
	}
	if len(off) == len(members) {
		return invalid("new sessions of a project group take at least one of its projects: leave one on by default")
	}
	defer n.changes().project(g.ProjectId)
	if err := n.st.PutProject(Project{ID: g.ProjectId, Path: root, Workspace: identityv1.Workspace_WORKSPACE_WORKTREE, Description: desc, Members: members, Off: off}); err != nil {
		return "", err
	}
	if n.sessions != nil {
		_ = n.sessions.SyncGroup(g.ProjectId, root, desc, members, off)
	}
	if n.her != nil {
		n.her.MeshChanged()
	}
	return fmt.Sprintf("project group %s set (%s)", g.ProjectId, strings.Join(members, ", ")), nil
}

// inFolder: path is in the folder dir, below it, links resolved.
func inFolder(dir, path string) bool {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		path = r
	}
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		dir = r
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
