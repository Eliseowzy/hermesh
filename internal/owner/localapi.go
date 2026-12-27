package owner

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/local/v1/localv1connect"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	publishv1 "github.com/hermeshai/hermesh/gen/go/hermesh/publish/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/publish/v1/publishv1connect"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/session/v1/sessionv1connect"
	"github.com/hermeshai/hermesh/internal/localipc"
	"github.com/hermeshai/hermesh/pkg/metrics"
	"sync"
	"time"
)

// ServeLocal serves LocalService on a local endpoint that only the same
// user may connect to. It blocks until ctx is done.
func (d *Device) ServeLocal(ctx context.Context, sockPath string) error {
	ln, err := localipc.Listen(sockPath)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	metrics.Mount(mux, metrics.Default)
	mux.Handle("/", d.LocalHandler())
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	srv := &http.Server{Handler: mux, Protocols: &protocols, ConnContext: func(ctx context.Context, c net.Conn) context.Context {
		if p, ok := localipc.Peer(c); ok {
			return context.WithValue(ctx, callerKey{}, &localv1.Caller{Pid: int32(p.PID), Executable: p.Executable})
		}
		return ctx
	}}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// LocalHandler serves LocalService over HTTP, for a caller that provides
// its own listener and access control (the iPhone app's loopback server).
func (d *Device) LocalHandler() http.Handler {
	mux := http.NewServeMux()
	opts := connect.WithInterceptors(localMetricsInterceptor{}, connect.UnaryInterceptorFunc(d.kickAfterWrites))
	mux.Handle(localv1connect.NewLocalServiceHandler(&localService{d: d}, opts))
	mux.Handle(sessionv1connect.NewSessionServiceHandler(&ownerSessionService{d: d}, opts, connect.WithInterceptors(connect.UnaryInterceptorFunc(d.refuseSharedWrites))))
	return mux
}

type localMetricsInterceptor struct{}

var (
	localRPCCounts  sync.Map // procedure -> *metrics.Counter
	localRPCHists   sync.Map // procedure -> *metrics.Histogram
	localRPCStreams sync.Map // procedure -> *metrics.Gauge
)

func localMethodName(proc string) string {
	return proc[strings.LastIndex(proc, "/")+1:]
}

func localRPCCounter(proc string) *metrics.Counter {
	if c, ok := localRPCCounts.Load(proc); ok {
		return c.(*metrics.Counter)
	}
	c := metrics.Default.Counter(`hermesh_local_rpc_total{method="` + localMethodName(proc) + `"}`)
	actual, _ := localRPCCounts.LoadOrStore(proc, c)
	return actual.(*metrics.Counter)
}

func localRPCHist(proc string) *metrics.Histogram {
	if h, ok := localRPCHists.Load(proc); ok {
		return h.(*metrics.Histogram)
	}
	h := metrics.Default.Histogram(`hermesh_local_rpc_seconds{method="` + localMethodName(proc) + `"}`)
	actual, _ := localRPCHists.LoadOrStore(proc, h)
	return actual.(*metrics.Histogram)
}

func localRPCStreamGauge(proc string) *metrics.Gauge {
	if g, ok := localRPCStreams.Load(proc); ok {
		return g.(*metrics.Gauge)
	}
	g := metrics.Default.Gauge(`hermesh_local_streams_active{method="` + localMethodName(proc) + `"}`)
	actual, _ := localRPCStreams.LoadOrStore(proc, g)
	return actual.(*metrics.Gauge)
}

func (localMetricsInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		proc := req.Spec().Procedure
		localRPCCounter(proc).Inc()
		start := time.Now()
		res, err := next(ctx, req)
		localRPCHist(proc).Since(start)
		return res, err
	}
}

func (localMetricsInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (localMetricsInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		proc := conn.Spec().Procedure
		localRPCCounter(proc).Inc()
		g := localRPCStreamGauge(proc)
		g.Add(1)
		defer g.Add(-1)
		return next(ctx, conn)
	}
}

// kickAfterWrites tells the screens (Watch) to look again after a call that
// may have changed what they show (writes).
func (d *Device) kickAfterWrites(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		res, err := next(ctx, req)
		if writes(req.Spec().Procedure) {
			d.mu.Lock()
			for _, o := range d.profiles {
				o.rep.mu.Lock()
				o.rep.kickLocked()
				o.rep.mu.Unlock()
			}
			d.mu.Unlock()
		}
		return res, err
	}
}

// writes says whether a call may change what the screens show: any but a
// read, and but talking to Her, moving her files and dropping a message
// kept for her, which they don't show.
func writes(procedure string) bool {
	name := procedure[strings.LastIndex(procedure, "/")+1:]
	switch name {
	case "HerCall", "HerSend", "HerUpload", "HerDownload", "DeleteHerWaiting", "OpenScreenTicket", "ReportActivity":
		return false
	}
	return !strings.HasPrefix(name, "Get") && !strings.HasPrefix(name, "List") && !strings.HasPrefix(name, "Lookup")
}

// localService serves the current profile (profiles.go).
type localService struct{ d *Device }

func (l *localService) o() *Owner { return l.d.owner() }

func (l *localService) RegisterPush(ctx context.Context, req *localv1.RegisterPushRequest) (*localv1.RegisterPushResponse, error) {
	return &localv1.RegisterPushResponse{}, l.o().RegisterPush(ctx, req)
}

func (l *localService) ReportActivity(_ context.Context, req *localv1.ReportActivityRequest) (*localv1.ReportActivityResponse, error) {
	return &localv1.ReportActivityResponse{InUse: l.o().act.report(req)}, nil
}

type callerKey struct{}

// callerFrom is the local process that made the call in ctx, if known.
func callerFrom(ctx context.Context) *localv1.Caller {
	c, _ := ctx.Value(callerKey{}).(*localv1.Caller)
	return c
}

// GetStatus never waits on the relay: RelayConnected is the connection the
// owner keeps (stayConnected).
func (l *localService) GetStatus(ctx context.Context, _ *localv1.GetStatusRequest) (*localv1.GetStatusResponse, error) {
	return l.o().Status(), nil
}

func (l *localService) ListProfiles(context.Context, *localv1.ListProfilesRequest) (*localv1.ListProfilesResponse, error) {
	return &localv1.ListProfilesResponse{Profiles: l.d.ListProfiles()}, nil
}

func (l *localService) SwitchProfile(_ context.Context, req *localv1.SwitchProfileRequest) (*localv1.SwitchProfileResponse, error) {
	return &localv1.SwitchProfileResponse{}, l.d.SwitchProfile(req.Id)
}

func (l *localService) AddProfile(context.Context, *localv1.AddProfileRequest) (*localv1.AddProfileResponse, error) {
	id, err := l.d.AddProfile()
	return &localv1.AddProfileResponse{Id: id}, err
}

func (l *localService) SignOut(ctx context.Context, _ *localv1.SignOutRequest) (*localv1.SignOutResponse, error) {
	return &localv1.SignOutResponse{}, l.d.SignOut(ctx)
}

func (l *localService) SignIn(ctx context.Context, req *localv1.SignInRequest) (*localv1.SignInResponse, error) {
	return &localv1.SignInResponse{}, l.d.SignIn(ctx, req)
}

func (l *localService) Setup(ctx context.Context, req *localv1.SetupRequest) (*localv1.SetupResponse, error) {
	return l.o().Setup(ctx, req)
}

func (l *localService) RequestJoin(ctx context.Context, req *localv1.RequestJoinRequest) (*localv1.RequestJoinResponse, error) {
	if err := l.d.checkNewOwner(req.OwnerId); err != nil {
		return nil, err
	}
	return l.o().RequestJoin(ctx, req)
}

func (l *localService) WaitJoin(ctx context.Context, req *localv1.WaitJoinRequest) (*localv1.WaitJoinResponse, error) {
	return l.o().WaitJoin(ctx, req.Code)
}

func (l *localService) ConfirmJoin(ctx context.Context, req *localv1.ConfirmJoinRequest) (*localv1.ConfirmJoinResponse, error) {
	return l.o().ConfirmJoin(ctx, req.Code, req.Accept, req.MatchCode)
}

func (l *localService) ListDevices(ctx context.Context, _ *localv1.ListDevicesRequest) (*localv1.ListDevicesResponse, error) {
	d, err := l.o().ListDevices(ctx)
	return &localv1.ListDevicesResponse{Devices: d}, err
}

func (l *localService) ApproveDevicePairing(ctx context.Context, req *localv1.ApproveDevicePairingRequest) (*localv1.ApproveDevicePairingResponse, error) {
	id, match, err := l.o().ApproveDevicePairing(ctx, req.Code)
	l.o().wrote(ctx, err, true)
	return &localv1.ApproveDevicePairingResponse{KeyId: id, MatchCode: match}, err
}

func (l *localService) RemoveDevice(ctx context.Context, req *localv1.RemoveDeviceRequest) (*localv1.RemoveDeviceResponse, error) {
	res, err := l.o().RemoveDevice(ctx, req.KeyId, req.EraseHer)
	l.o().wrote(ctx, err, true)
	return res, err
}

func (l *localService) Leave(ctx context.Context, req *localv1.LeaveRequest) (*localv1.LeaveResponse, error) {
	return &localv1.LeaveResponse{}, l.d.Leave(ctx, req.GetForceLocal())
}

func (l *localService) EraseEverything(ctx context.Context, _ *localv1.EraseEverythingRequest) (*localv1.EraseEverythingResponse, error) {
	id, err := l.d.EraseEverything(ctx)
	if err != nil {
		return nil, err
	}
	return &localv1.EraseEverythingResponse{EraseId: id}, nil
}

func (l *localService) EraseStatus(ctx context.Context, req *localv1.EraseStatusRequest) (*localv1.EraseStatusResponse, error) {
	return l.o().EraseStatus(ctx, req.EraseId)
}

func (l *localService) FinishErase(ctx context.Context, _ *localv1.FinishEraseRequest) (*localv1.FinishEraseResponse, error) {
	return &localv1.FinishEraseResponse{}, l.d.FinishErase(ctx)
}

func (l *localService) WatchSigningRequests(ctx context.Context, req *localv1.WatchSigningRequestsRequest, stream *connect.ServerStream[localv1.SigningRequest]) error {
	ch, stop := l.d.hub.watch(req.Show, req.Cancel)
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case r := <-ch:
			if err := stream.Send(r); err != nil {
				return err
			}
		}
	}
}

func (l *localService) CompleteSigningRequest(ctx context.Context, req *localv1.CompleteSigningRequestRequest) (*localv1.CompleteSigningRequestResponse, error) {
	if err := l.d.hub.complete(req); err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	return &localv1.CompleteSigningRequestResponse{}, nil
}

func (l *localService) ShowSigner(context.Context, *localv1.ShowSignerRequest) (*localv1.ShowSignerResponse, error) {
	l.d.hub.show()
	return &localv1.ShowSignerResponse{}, nil
}

func (l *localService) SetLocalMachine(ctx context.Context, req *localv1.SetLocalMachineRequest) (*localv1.SetLocalMachineResponse, error) {
	id, err := l.o().SetLocalMachine(ctx, req.Enabled, req.MachineName)
	l.o().wrote(ctx, err, true)
	if err != nil {
		return nil, err
	}
	return &localv1.SetLocalMachineResponse{MachineId: id}, nil
}

func (l *localService) LookupPairing(ctx context.Context, req *localv1.LookupPairingRequest) (*localv1.LookupPairingResponse, error) {
	d, err := l.o().LookupPairing(ctx, req.Code)
	if err != nil {
		return nil, err
	}
	return &localv1.LookupPairingResponse{Details: d}, nil
}

func (l *localService) CreateJoinInvite(ctx context.Context, _ *localv1.CreateJoinInviteRequest) (*localv1.CreateJoinInviteResponse, error) {
	return l.o().CreateJoinInvite(ctx)
}

func (l *localService) ListPairingRequests(ctx context.Context, _ *localv1.ListPairingRequestsRequest) (*localv1.ListPairingRequestsResponse, error) {
	ps, err := l.o().ListPairingRequests(ctx)
	if err != nil {
		return nil, err
	}
	return &localv1.ListPairingRequestsResponse{Pairings: ps}, nil
}

func (l *localService) ApproveMachinePairing(ctx context.Context, req *localv1.ApproveMachinePairingRequest) (*localv1.ApproveMachinePairingResponse, error) {
	id, match, err := l.o().ApproveMachinePairing(ctx, req.Code, req.MachineName)
	l.o().wrote(ctx, err, true)
	if err != nil {
		return nil, err
	}
	return &localv1.ApproveMachinePairingResponse{MachineId: id, MatchCode: match}, nil
}

func (l *localService) ApproveClientPairing(ctx context.Context, req *localv1.ApproveClientPairingRequest) (*localv1.ApproveClientPairingResponse, error) {
	if req.Spec == nil {
		req.Spec = &localv1.GrantSpec{}
	}
	cid, gid, err := l.o().ApproveClientPairing(ctx, req.Code, req.Spec)
	l.o().wrote(ctx, err, true)
	if err != nil {
		return nil, err
	}
	return &localv1.ApproveClientPairingResponse{ClientId: cid, GrantId: gid}, nil
}

func (l *localService) ListMachines(ctx context.Context, _ *localv1.ListMachinesRequest) (*localv1.ListMachinesResponse, error) {
	if m, ok, err := l.o().onlyMachine(); ok {
		if err != nil {
			return nil, err
		}
		machines := l.o().onlyMachineList(m)
		l.o().withHer(machines)
		l.o().withDevice(machines)
		return &localv1.ListMachinesResponse{Machines: machines}, nil
	}
	machines, err := l.o().machines(ctx)
	if err != nil {
		return nil, err
	}
	l.o().machineStatus(machines)
	l.o().withHer(machines)
	l.o().withDevice(machines)
	return &localv1.ListMachinesResponse{Machines: machines}, nil
}

func (l *localService) RenameMachine(ctx context.Context, req *localv1.RenameMachineRequest) (*localv1.RenameMachineResponse, error) {
	if m, ok, err := l.o().onlyMachine(); ok {
		var name string
		if err == nil {
			name, err = renameTo(req.MachineName)
		}
		if err == nil {
			err = onlyMachineSettings(ctx, m, req.MachineId, func(c *identityv1.AdminCommand) {
				c.Command = &identityv1.AdminCommand_SetName{SetName: &identityv1.SetName{Name: name}}
			})
		}
		return &localv1.RenameMachineResponse{}, err
	}
	err := l.o().RenameMachine(ctx, req.MachineId, req.MachineName)
	l.o().wrote(ctx, err, true, req.MachineId)
	return &localv1.RenameMachineResponse{}, err
}

func (l *localService) SetMachinePaused(ctx context.Context, req *localv1.SetMachinePausedRequest) (*localv1.SetMachinePausedResponse, error) {
	if m, ok, err := l.o().onlyMachine(); ok {
		if err == nil {
			err = onlyMachineSettings(ctx, m, req.MachineId, func(c *identityv1.AdminCommand) {
				c.Command = &identityv1.AdminCommand_SetPaused{SetPaused: &identityv1.SetPaused{Paused: req.Paused}}
			})
		}
		return &localv1.SetMachinePausedResponse{}, err
	}
	err := l.o().SetMachinePaused(ctx, req.MachineId, req.Paused)
	l.o().wrote(ctx, err, false, req.MachineId)
	return &localv1.SetMachinePausedResponse{}, err
}

func (l *localService) UpdateMachine(ctx context.Context, req *localv1.UpdateMachineRequest) (*localv1.UpdateMachineResponse, error) {
	if req.MachineId == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("missing machine id"))
	}
	if m, ok, err := l.o().onlyMachine(); ok {
		if err == nil {
			err = onlyMachineSettings(ctx, m, req.MachineId, func(c *identityv1.AdminCommand) {
				c.Command = &identityv1.AdminCommand_UpdateMachine{UpdateMachine: &identityv1.UpdateMachine{WhenIdle: req.WhenIdle}}
			})
		}
		return &localv1.UpdateMachineResponse{}, err
	}
	err := l.o().UpdateMachine(ctx, req.MachineId, req.WhenIdle)
	l.o().wrote(ctx, err, false, req.MachineId)
	return &localv1.UpdateMachineResponse{}, err
}

func (l *localService) ReportLocalUpdate(_ context.Context, req *localv1.ReportLocalUpdateRequest) (*localv1.ReportLocalUpdateResponse, error) {
	l.o().ReportLocalUpdate(req.AvailableVersion, req.RequestId, req.Phase, req.Error)
	return &localv1.ReportLocalUpdateResponse{}, nil
}

func (l *localService) MaintainProvider(ctx context.Context, req *localv1.MaintainProviderRequest) (*localv1.MaintainProviderResponse, error) {
	if req.Operation == nil || req.MachineId == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("missing target or operation"))
	}
	if _, ok, _ := l.o().onlyMachine(); ok {
		return nil, errNoRootKey("install or update coding agents")
	}
	if l.o().localOnly() {
		if m := l.o().local(); m != nil {
			if err := onlyThisMachine(m, req.MachineId); err != nil {
				return nil, err
			}
			err := m.MaintainProviderLocal(req.Operation)
			l.o().wrote(ctx, err, false, req.MachineId)
			return &localv1.MaintainProviderResponse{}, err
		}
	}
	_, err := l.o().admin(ctx, req.MachineId, func(c *identityv1.AdminCommand) {
		c.Command = &identityv1.AdminCommand_MaintainProvider{MaintainProvider: req.Operation}
	})
	l.o().wrote(ctx, err, false, req.MachineId)
	return &localv1.MaintainProviderResponse{}, err
}

func (l *localService) SetAgentDefaults(ctx context.Context, req *localv1.SetAgentDefaultsRequest) (*localv1.SetAgentDefaultsResponse, error) {
	if req.Defaults == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("no defaults"))
	}
	if m, ok, err := l.o().onlyMachine(); ok {
		if err == nil {
			err = onlyMachineSettings(ctx, m, req.MachineId, func(c *identityv1.AdminCommand) {
				c.Command = &identityv1.AdminCommand_SetAgentDefaults{SetAgentDefaults: req.Defaults}
			})
		}
		return &localv1.SetAgentDefaultsResponse{}, err
	}
	err := l.o().SetAgentDefaults(ctx, req.MachineId, req.Defaults)
	l.o().wrote(ctx, err, false, req.MachineId)
	return &localv1.SetAgentDefaultsResponse{}, err
}

func (l *localService) SetAgentEnabled(ctx context.Context, req *localv1.SetAgentEnabledRequest) (*localv1.SetAgentEnabledResponse, error) {
	if req.Agent == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("missing agent"))
	}
	if m, ok, err := l.o().onlyMachine(); ok {
		if err == nil {
			err = onlyMachineSettings(ctx, m, req.MachineId, func(c *identityv1.AdminCommand) {
				c.Command = &identityv1.AdminCommand_SetAgentEnabled{SetAgentEnabled: &identityv1.SetAgentEnabled{Agent: req.Agent, Enabled: req.Enabled}}
			})
		}
		return &localv1.SetAgentEnabledResponse{}, err
	}
	err := l.o().SetAgentEnabled(ctx, req.MachineId, req.Agent, req.Enabled)
	l.o().wrote(ctx, err, false, req.MachineId)
	return &localv1.SetAgentEnabledResponse{}, err
}

func (l *localService) SetNetworkProxy(ctx context.Context, req *localv1.SetNetworkProxyRequest) (*localv1.SetNetworkProxyResponse, error) {
	if m, ok, err := l.o().onlyMachine(); ok {
		if err == nil {
			err = onlyMachineSettings(ctx, m, req.MachineId, func(c *identityv1.AdminCommand) {
				c.Command = &identityv1.AdminCommand_SetNetworkProxy{SetNetworkProxy: &identityv1.SetNetworkProxy{Agent: req.Agent, Config: req.Config}}
			})
		}
		return &localv1.SetNetworkProxyResponse{}, err
	}
	err := l.o().SetNetworkProxy(ctx, req.MachineId, req.Agent, req.Config)
	l.o().wrote(ctx, err, false, req.MachineId)
	return &localv1.SetNetworkProxyResponse{}, err
}

func (l *localService) TestNetworkProxy(ctx context.Context, req *localv1.TestNetworkProxyRequest) (*machinev1.TestNetworkProxyResponse, error) {
	if m, ok, err := l.o().onlyMachine(); ok {
		if err != nil {
			return nil, err
		}
		if req.MachineId != "" && m.MachineID() != req.MachineId {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("unknown machine"))
		}
		return m.TestNetworkProxy(ctx, req.Agent, req.Config)
	}
	return l.o().TestNetworkProxy(ctx, req.MachineId, req.Agent, req.Config)
}

func (l *localService) ResolveTerminalProxyEnv(_ context.Context, req *localv1.ResolveTerminalProxyEnvRequest) (*localv1.ResolveTerminalProxyEnvResponse, error) {
	m, ok, _ := l.o().onlyMachine()
	if !ok {
		m = l.o().local()
	}
	if m == nil {
		return &localv1.ResolveTerminalProxyEnvResponse{}, nil
	}
	setEnv, unsetEnv := m.ResolveTerminalProxyEnv(req.Agent)
	return &localv1.ResolveTerminalProxyEnvResponse{SetEnv: setEnv, UnsetEnv: unsetEnv}, nil
}

// CheckAgents checks a machine's coding agents again: another machine end
// to end, waiting for it; this device's own in the background.
func (l *localService) CheckAgents(ctx context.Context, req *localv1.CheckAgentsRequest) (*localv1.CheckAgentsResponse, error) {
	if req.MachineId != "" && (l.o().local() == nil || l.o().local().MachineID() != req.MachineId) {
		err := l.o().RecheckAgents(ctx, req.MachineId, req.Limits, req.Updates)
		l.o().wrote(ctx, err, false, req.MachineId)
		return &localv1.CheckAgentsResponse{}, err
	}
	m, ok, err := l.o().onlyMachine()
	if !ok {
		m = l.o().local()
	}
	if err == nil && m == nil {
		err = connect.NewError(connect.CodeFailedPrecondition, errors.New("this computer shares no coding agents"))
	}
	if err != nil {
		return nil, err
	}
	var done <-chan struct{}
	if req.Updates {
		done = m.LookUpReleases()
	} else if req.Limits {
		done = m.CheckLimits()
	} else {
		done = m.CheckAgents()
	}
	go func() {
		<-done
		l.o().wrote(context.Background(), nil, false)
	}()
	return &localv1.CheckAgentsResponse{}, nil
}

func (l *localService) ListMachineRepos(ctx context.Context, req *localv1.ListMachineReposRequest) (*localv1.ListMachineReposResponse, error) {
	repos, err := l.o().MachineRepos(ctx, req.MachineId, req.Under)
	return &localv1.ListMachineReposResponse{Repos: repos}, err
}

func (l *localService) ListProjectPictures(ctx context.Context, req *localv1.ListProjectPicturesRequest) (*machinev1.ListProjectPicturesResponse, error) {
	return l.o().ProjectPictures(ctx, req)
}

func (l *localService) GetProjectPicture(ctx context.Context, req *localv1.GetProjectPictureRequest) (*machinev1.ProjectPicture, error) {
	return l.o().ProjectPicture(ctx, req)
}

func (l *localService) SetProjectIcon(ctx context.Context, req *localv1.SetProjectIconRequest) (*machinev1.SetProjectIconResponse, error) {
	res, err := l.o().SetProjectIcon(ctx, req)
	l.o().wrote(ctx, err, false, req.MachineId)
	return res, err
}

func (l *localService) ListMachineFolders(ctx context.Context, req *localv1.ListMachineFoldersRequest) (*machinev1.ListFoldersResponse, error) {
	return l.o().MachineFolders(ctx, req.MachineId, req.Path, req.Hidden)
}

func (l *localService) TestMachineAgent(ctx context.Context, req *localv1.TestMachineAgentRequest) (*machinev1.TestAgentResponse, error) {
	return l.o().TestMachineAgent(ctx, req.MachineId, req.Agent)
}

func (l *localService) ListWorkspaces(ctx context.Context, req *localv1.ListWorkspacesRequest) (*machinev1.ListWorkspacesResponse, error) {
	return l.o().MachineWorkspaces(ctx, req.MachineId, req.Cached)
}

func (l *localService) ReleaseWorkspaces(ctx context.Context, req *localv1.ReleaseWorkspacesRequest) (*machinev1.ReleaseWorkspacesResponse, error) {
	return l.o().ReleaseMachineWorkspacesReq(ctx, req.MachineId, &machinev1.ReleaseWorkspacesRequest{
		SessionIds:      req.SessionIds,
		Force:           req.Force,
		CompactData:     req.CompactData,
		Async:           req.Async,
		Cancel:          req.Cancel,
		AllowUnverified: req.AllowUnverified,
	})
}

func (l *localService) SetWorkspacePolicy(ctx context.Context, req *localv1.SetWorkspacePolicyRequest) (*localv1.SetWorkspacePolicyResponse, error) {
	policy := &identityv1.SetWorkspacePolicy{AutoRelease: req.AutoRelease}
	if m, ok, err := l.o().onlyMachine(); ok {
		if err == nil {
			err = onlyMachineSettings(ctx, m, req.MachineId, func(c *identityv1.AdminCommand) {
				c.Command = &identityv1.AdminCommand_SetWorkspacePolicy{SetWorkspacePolicy: policy}
			})
		}
		return &localv1.SetWorkspacePolicyResponse{}, err
	}
	return &localv1.SetWorkspacePolicyResponse{}, l.o().SetWorkspacePolicy(ctx, req.MachineId, req.AutoRelease)
}

func (l *localService) SetScreenPolicy(ctx context.Context, req *localv1.SetScreenPolicyRequest) (*localv1.SetScreenPolicyResponse, error) {
	policy := &identityv1.SetScreenPolicy{Enabled: req.Enabled}
	if m, ok, err := l.o().onlyMachine(); ok {
		if err == nil {
			err = onlyMachineSettings(ctx, m, req.MachineId, func(c *identityv1.AdminCommand) {
				c.Command = &identityv1.AdminCommand_SetScreenPolicy{SetScreenPolicy: policy}
			})
		}
		return &localv1.SetScreenPolicyResponse{}, err
	}
	return &localv1.SetScreenPolicyResponse{}, l.o().SetScreenPolicy(ctx, req.MachineId, req.Enabled)
}

func (l *localService) PromptScreenPermission(ctx context.Context, req *localv1.PromptScreenPermissionRequest) (*localv1.PromptScreenPermissionResponse, error) {
	o := l.o()
	m, _, _ := o.onlyMachine()
	if m == nil {
		m = o.local()
	}
	if m == nil {
		return &localv1.PromptScreenPermissionResponse{}, nil
	}
	if req.Kind == "" || req.Kind == "refresh" {
		m.RefreshScreen()
		return &localv1.PromptScreenPermissionResponse{}, nil
	}
	return &localv1.PromptScreenPermissionResponse{}, m.PromptScreenPermission(ctx, req.Kind)
}

func (l *localService) OpenScreenTicket(ctx context.Context, req *localv1.OpenScreenTicketRequest) (*localv1.OpenScreenTicketResponse, error) {
	port, token, err := l.d.openScreenTicket(ctx, req.MachineId)
	if err != nil {
		return nil, err
	}
	return &localv1.OpenScreenTicketResponse{Port: port, Token: token}, nil
}

// GetDiagnostics describes this Mac: what it is to its owner, then its
// machine, when it shares its coding agents.
func (l *localService) GetDiagnostics(ctx context.Context, _ *localv1.GetDiagnosticsRequest) (*localv1.GetDiagnosticsResponse, error) {
	st := l.o().Status()
	role := "not set up"
	switch {
	case st.MachineOnly:
		role = "machine only"
	case st.Initialized:
		role = "trusted device"
	case st.LocalMachineEnabled:
		role = "local only"
	}
	text := fmt.Sprintf("this device  %s, owner %s\n", role, st.OwnerId)
	m, ok, err := l.o().onlyMachine()
	if !ok {
		m, err = l.o().local(), nil
	}
	switch {
	case err != nil:
		text += "its machine  not running: " + err.Error() + "\n"
	case m == nil:
		text += "its machine  none: it shares no coding agents\n"
	default:
		text += m.Diagnostics()
	}
	return &localv1.GetDiagnosticsResponse{Text: text}, nil
}

func (l *localService) RemoveMachine(ctx context.Context, req *localv1.RemoveMachineRequest) (*localv1.RemoveMachineResponse, error) {
	err := l.o().RemoveMachine(ctx, req.MachineId, req.EraseHer)
	l.o().wrote(ctx, err, true)
	return &localv1.RemoveMachineResponse{}, err
}

func (l *localService) ListProjects(ctx context.Context, req *localv1.ListProjectsRequest) (*localv1.ListProjectsResponse, error) {
	if m, ok, err := l.o().onlyMachine(); ok {
		if err == nil {
			err = onlyThisMachine(m, req.MachineId)
		}
		if err != nil {
			return nil, err
		}
		return onlyMachineProjects(ctx, m)
	}
	return l.o().ListProjects(ctx, req.MachineId)
}

func (l *localService) AddProject(ctx context.Context, req *localv1.AddProjectRequest) (*localv1.AddProjectResponse, error) {
	if m, ok, err := l.o().onlyMachine(); ok {
		if err == nil {
			err = onlyMachineSettings(ctx, m, req.MachineId, func(c *identityv1.AdminCommand) {
				c.Command = &identityv1.AdminCommand_AddProject{AddProject: &identityv1.AddProject{ProjectId: req.ProjectId, Path: req.Path, DefaultBaseRef: req.DefaultBaseRef,
					Workspace: req.Workspace, Description: req.Description}}
			})
		}
		return &localv1.AddProjectResponse{}, err
	}
	err := l.o().AddProject(ctx, req)
	l.o().wrote(ctx, err, false, req.MachineId)
	return &localv1.AddProjectResponse{}, err
}

// CreateMachineFolder makes a new empty folder on a machine, for a project (docs/thread-composer.md §4.3).
func (l *localService) CreateMachineFolder(ctx context.Context, req *localv1.CreateMachineFolderRequest) (*localv1.CreateMachineFolderResponse, error) {
	build := func(c *identityv1.AdminCommand) {
		c.Command = &identityv1.AdminCommand_CreateFolder{CreateFolder: &identityv1.CreateFolder{Parent: req.Parent, Name: req.Name, GitInit: req.GitInit}}
	}
	if m, ok, err := l.o().onlyMachine(); ok {
		if err == nil {
			err = onlyMachineSettings(ctx, m, req.MachineId, build)
		}
		return &localv1.CreateMachineFolderResponse{}, err
	}
	_, err := l.o().admin(ctx, req.MachineId, build)
	return &localv1.CreateMachineFolderResponse{}, err
}

// SetMachineMaxRuntimeMode limits the permission mode a machine's threads may run in.
func (l *localService) SetMachineMaxRuntimeMode(ctx context.Context, req *localv1.SetMachineMaxRuntimeModeRequest) (*localv1.SetMachineMaxRuntimeModeResponse, error) {
	build := func(c *identityv1.AdminCommand) {
		c.Command = &identityv1.AdminCommand_SetMaxRuntimeMode{SetMaxRuntimeMode: &identityv1.SetMaxRuntimeMode{Mode: req.Mode}}
	}
	if m, ok, err := l.o().onlyMachine(); ok {
		if err == nil {
			err = onlyMachineSettings(ctx, m, req.MachineId, build)
		}
		return &localv1.SetMachineMaxRuntimeModeResponse{}, err
	}
	_, err := l.o().admin(ctx, req.MachineId, build)
	l.o().wrote(ctx, err, false, req.MachineId)
	return &localv1.SetMachineMaxRuntimeModeResponse{}, err
}

// SetProjectGroup makes or changes a project group on a machine (docs/project-groups.md §3.2).
func (l *localService) SetProjectGroup(ctx context.Context, req *localv1.SetProjectGroupRequest) (*localv1.SetProjectGroupResponse, error) {
	if req.Group == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("no group"))
	}
	build := func(c *identityv1.AdminCommand) {
		c.Command = &identityv1.AdminCommand_SetProjectGroup{SetProjectGroup: req.Group}
	}
	if m, ok, err := l.o().onlyMachine(); ok {
		if err == nil {
			err = onlyMachineSettings(ctx, m, req.MachineId, build)
		}
		return &localv1.SetProjectGroupResponse{}, err
	}
	_, err := l.o().admin(ctx, req.MachineId, build)
	l.o().wrote(ctx, err, false, req.MachineId)
	return &localv1.SetProjectGroupResponse{}, err
}

func (l *localService) RemoveProject(ctx context.Context, req *localv1.RemoveProjectRequest) (*localv1.RemoveProjectResponse, error) {
	if m, ok, err := l.o().onlyMachine(); ok {
		if err == nil {
			err = onlyMachineSettings(ctx, m, req.MachineId, func(c *identityv1.AdminCommand) {
				c.Command = &identityv1.AdminCommand_RemoveProject{RemoveProject: &identityv1.RemoveProject{ProjectId: req.ProjectId}}
			})
		}
		return &localv1.RemoveProjectResponse{}, err
	}
	err := l.o().RemoveProject(ctx, req.MachineId, req.ProjectId)
	l.o().wrote(ctx, err, false, req.MachineId)
	return &localv1.RemoveProjectResponse{}, err
}

func (l *localService) ListClients(ctx context.Context, _ *localv1.ListClientsRequest) (*localv1.ListClientsResponse, error) {
	if m, ok, err := l.o().onlyMachine(); ok {
		if err != nil {
			return nil, err
		}
		return &localv1.ListClientsResponse{Clients: onlyMachineClients(m)}, nil
	}
	clients, err := l.o().ListClients(ctx)
	if err != nil {
		return nil, err
	}
	return &localv1.ListClientsResponse{Clients: clients}, nil
}

func (l *localService) RenameClient(ctx context.Context, req *localv1.RenameClientRequest) (*localv1.RenameClientResponse, error) {
	v, err := l.o().RenameClient(ctx, req.GrantId, req.Label, req.Icon, req.Image)
	l.o().wrote(ctx, err, true)
	if err != nil {
		return nil, err
	}
	return &localv1.RenameClientResponse{GrantVersion: v}, nil
}

func (l *localService) UpdateClient(ctx context.Context, req *localv1.UpdateClientRequest) (*localv1.UpdateClientResponse, error) {
	if req.Spec == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("missing spec"))
	}
	v, acks, err := l.o().UpdateClient(ctx, req.GrantId, req.Spec)
	l.o().wrote(ctx, err, true)
	if err != nil {
		return nil, err
	}
	return &localv1.UpdateClientResponse{GrantVersion: v, Acks: acks}, nil
}

func (l *localService) RevokeClient(ctx context.Context, req *localv1.RevokeClientRequest) (*localv1.RevokeClientResponse, error) {
	acks, err := l.o().RevokeClient(ctx, req.GrantId)
	l.o().wrote(ctx, err, true)
	if err != nil {
		return nil, err
	}
	return &localv1.RevokeClientResponse{Acks: acks}, nil
}

func (l *localService) SetMCPAllowed(ctx context.Context, req *localv1.SetMCPAllowedRequest) (*localv1.SetMCPAllowedResponse, error) {
	acks, n, err := l.o().SetMCPAllowed(ctx, req.Allowed)
	l.o().wrote(ctx, err, true)
	if err != nil {
		return nil, err
	}
	return &localv1.SetMCPAllowedResponse{Acks: acks, Disconnected: n}, nil
}

func (l *localService) ListSessions(ctx context.Context, req *localv1.ListSessionsRequest) (*localv1.ListSessionsResponse, error) {
	if m, ok, err := l.o().onlyMachine(); ok {
		if err != nil {
			return nil, err
		}
		res, err := m.ListSessions(&sessionv1.ListSessionsRequest{Limit: req.Limit, Before: req.Before, View: req.View, IncludeArchived: true})
		if err != nil {
			return nil, err
		}
		return &localv1.ListSessionsResponse{Sessions: res.Sessions, Next: res.Next}, nil
	}
	return l.o().ListSessions(ctx, req)
}

func (l *localService) QueryWork(ctx context.Context, req *localv1.QueryWorkRequest) (*localv1.QueryWorkResponse, error) {
	if m, ok, err := l.o().onlyMachine(); ok {
		if err != nil {
			return nil, err
		}
		return QueryWorkOnly(ctx, m, req)
	}
	return l.o().QueryWork(ctx, req)
}

func (l *localService) WatchSessions(ctx context.Context, _ *localv1.WatchSessionsRequest, stream *connect.ServerStream[localv1.WatchSessionsResponse]) error {
	if m, ok, err := l.o().onlyMachine(); ok {
		if err != nil {
			return err
		}
		return onlyMachineWatch(ctx, m, stream.Send)
	}
	if l.o().localOnly() {
		if m := l.o().local(); m != nil {
			return onlyMachineWatch(ctx, m, stream.Send)
		}
	}
	return l.o().WatchSessions(ctx, stream.Send)
}

func (l *localService) MigrateSession(ctx context.Context, req *localv1.MigrateSessionRequest, stream *connect.ServerStream[localv1.MigrateSessionProgress]) error {
	return l.o().MigrateSession(ctx, req, stream.Send)
}

func (l *localService) CancelSessionMigration(ctx context.Context, req *localv1.CancelSessionMigrationRequest) (*localv1.CancelSessionMigrationResponse, error) {
	return l.o().CancelSessionMigration(ctx, req)
}

func (l *localService) CreateShareInvite(ctx context.Context, req *localv1.CreateShareInviteRequest) (*localv1.CreateShareInviteResponse, error) {
	return l.o().CreateShareInvite(ctx, req.MachineId, req.SessionId, req.Role)
}

func (l *localService) InviteShareByEmail(ctx context.Context, req *localv1.InviteShareByEmailRequest) (*localv1.InviteShareByEmailResponse, error) {
	return l.o().InviteShareByEmail(ctx, req.MachineId, req.SessionId, req.Email, req.Locale, req.Role)
}

func (l *localService) ApproveShareRequest(ctx context.Context, req *localv1.ApproveShareRequestRequest) (*localv1.ApproveShareRequestResponse, error) {
	id, err := l.o().ApproveShareRequest(ctx, req.OfferId)
	if err != nil {
		return nil, err
	}
	return &localv1.ApproveShareRequestResponse{ShareId: id}, nil
}

func (l *localService) DeclineShareRequest(ctx context.Context, req *localv1.DeclineShareRequestRequest) (*localv1.DeclineShareRequestResponse, error) {
	return &localv1.DeclineShareRequestResponse{}, l.o().DeclineShareRequest(ctx, req.OfferId)
}

func (l *localService) ChangeShare(ctx context.Context, req *localv1.ChangeShareRequest) (*localv1.ChangeShareResponse, error) {
	applied, err := l.o().ChangeShare(ctx, req.ShareId, req.Role)
	if err != nil {
		return nil, err
	}
	return &localv1.ChangeShareResponse{Applied: applied}, nil
}

func (l *localService) ListSessionModels(ctx context.Context, req *machinev1.ListSessionModelsRequest) (*machinev1.ListSessionModelsResponse, error) {
	return l.o().ListSessionModels(ctx, req.SessionId)
}

func (l *localService) RevokeShare(ctx context.Context, req *localv1.RevokeShareRequest) (*localv1.RevokeShareResponse, error) {
	return &localv1.RevokeShareResponse{}, l.o().RevokeShare(ctx, req.ShareId)
}

func (l *localService) PublishSession(ctx context.Context, req *localv1.PublishSessionRequest) (*localv1.PublishSessionResponse, error) {
	s, err := l.o().PublishSession(ctx, req.SessionId, req.Mode)
	if err != nil {
		return nil, err
	}
	return &localv1.PublishSessionResponse{Session: s}, nil
}

func (l *localService) UnpublishSession(ctx context.Context, req *publishv1.UnpublishSessionRequest) (*publishv1.UnpublishSessionResponse, error) {
	return askCenter(ctx, l.o(), req, publishv1connect.PublishServiceClient.UnpublishSession)
}

func (l *localService) SetPublishedSessionMode(ctx context.Context, req *publishv1.SetPublishedSessionModeRequest) (*publishv1.SetPublishedSessionModeResponse, error) {
	return askCenter(ctx, l.o(), req, publishv1connect.PublishServiceClient.SetPublishedSessionMode)
}

func (l *localService) AddPublishedSessionViewer(ctx context.Context, req *publishv1.AddPublishedSessionViewerRequest) (*publishv1.AddPublishedSessionViewerResponse, error) {
	return askCenter(ctx, l.o(), req, publishv1connect.PublishServiceClient.AddPublishedSessionViewer)
}

func (l *localService) RemovePublishedSessionViewer(ctx context.Context, req *publishv1.RemovePublishedSessionViewerRequest) (*publishv1.RemovePublishedSessionViewerResponse, error) {
	return askCenter(ctx, l.o(), req, publishv1connect.PublishServiceClient.RemovePublishedSessionViewer)
}

func (l *localService) AnswerPublishedSessionRequest(ctx context.Context, req *publishv1.AnswerPublishedSessionRequestRequest) (*publishv1.AnswerPublishedSessionRequestResponse, error) {
	return askCenter(ctx, l.o(), req, publishv1connect.PublishServiceClient.AnswerPublishedSessionRequest)
}

func (l *localService) PreviewShareInvite(ctx context.Context, req *localv1.PreviewShareInviteRequest) (*localv1.PreviewShareInviteResponse, error) {
	return l.o().PreviewShareInvite(ctx, req.Link)
}

func (l *localService) AcceptShareInvite(ctx context.Context, req *localv1.AcceptShareInviteRequest) (*localv1.AcceptShareInviteResponse, error) {
	return l.o().AcceptShareInvite(ctx, req.Link)
}

func (l *localService) DropShare(ctx context.Context, req *localv1.DropShareRequest) (*localv1.DropShareResponse, error) {
	return &localv1.DropShareResponse{}, l.o().DropShare(ctx, req.ShareId)
}

func (l *localService) SetAccountName(ctx context.Context, req *localv1.SetAccountNameRequest) (*localv1.SetAccountNameResponse, error) {
	name, err := l.o().SetAccountName(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	return &localv1.SetAccountNameResponse{Name: name}, nil
}
