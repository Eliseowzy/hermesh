package owner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/oklog/ulid/v2"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/session/v1/sessionv1connect"
	"github.com/hermeshai/hermesh/internal/kernel"
	"github.com/hermeshai/hermesh/internal/kernel/vcs"
	"github.com/hermeshai/hermesh/internal/peer"
)

type migrationFinalizeHeal struct {
	OldSessionID     string
	OldMachineID     string
	NewSessionID     string
	NewMachineID     string
	ExpectedRunCount uint32
}

// convergeMigratedSessionsWithHeals hides a source session that a newer session continues
// (its lineage records migrated_from_session_id == oldID) while the source was never
// finalized: the device that moved it went away before stage 3. A finalized source is
// an ordinary archived session and stays listed. A source that has diverged (ran newer
// turns after an abandon) is never hidden so the user's newer work remains visible.
func convergeMigratedSessionsWithHeals(sessions []*sessionv1.Session) ([]*sessionv1.Session, []migrationFinalizeHeal) {
	return convergeMigratedSessionsWithState(sessions, nil)
}

func convergeMigratedSessionsWithState(sessions []*sessionv1.Session, diverged map[string]bool) ([]*sessionv1.Session, []migrationFinalizeHeal) {
	if len(sessions) == 0 {
		return sessions, nil
	}
	supersededBy := make(map[string]*sessionv1.Session)
	for _, s := range sessions {
		if from := s.GetLineage().GetMigratedFromSessionId(); from != "" {
			supersededBy[from] = s
		}
	}
	out := make([]*sessionv1.Session, 0, len(sessions))
	var heals []migrationFinalizeHeal
	for _, s := range sessions {
		if s == nil {
			continue
		}
		if newer, ok := supersededBy[s.SessionId]; ok && s.GetLineage().GetMigratedToSessionId() == "" && s.Status != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
			migratedRuns := newer.GetLineage().GetMigratedFromRunCount()
			if diverged[s.SessionId] || s.GetProgress().GetTurnCount() > migratedRuns {
				// Source has newer turns than the target copy started with: show both
				// instead of hiding the user's newer work.
				out = append(out, s)
				continue
			}
			heals = append(heals, migrationFinalizeHeal{
				OldSessionID:     s.SessionId,
				OldMachineID:     s.MachineId,
				NewSessionID:     newer.SessionId,
				NewMachineID:     newer.MachineId,
				ExpectedRunCount: migratedRuns,
			})
			continue
		}
		out = append(out, s)
	}
	return out, heals
}

func (o *Owner) divergedMigrations() map[string]bool {
	o.migMu.Lock()
	defer o.migMu.Unlock()
	if len(o.migDiverged) == 0 {
		return nil
	}
	cp := make(map[string]bool, len(o.migDiverged))
	for k, v := range o.migDiverged {
		cp[k] = v
	}
	return cp
}

// healDanglingMigrations issues a best-effort idempotent FinalizeSessionMigration
// when another Owner device sees both a newly committed target session and a still-live
// source session (e.g. if the device that initiated migration dropped offline before Stage 3).
func (o *Owner) healDanglingMigrations(heals []migrationFinalizeHeal) {
	for _, h := range heals {
		if h.OldSessionID == "" || h.OldMachineID == "" || h.NewSessionID == "" {
			continue
		}
		o.migMu.Lock()
		if o.migHealed == nil {
			o.migHealed = map[string]bool{}
		}
		if o.migHealed[h.OldSessionID] || o.migDiverged[h.OldSessionID] {
			o.migMu.Unlock()
			continue
		}
		o.migHealed[h.OldSessionID] = true
		o.migMu.Unlock()

		heal := h
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			expectedRuns := heal.ExpectedRunCount
			if expectedRuns == 0 {
				if dstEp, _, dErr := o.migrationEndpointFor(ctx, heal.NewMachineID); dErr == nil {
					if proj, pErr := dstEp.GetSession(ctx, heal.NewSessionID); pErr == nil && proj != nil {
						if rc := proj.Session.GetLineage().GetMigratedFromRunCount(); rc > 0 {
							expectedRuns = rc
						} else {
							expectedRuns = uint32(len(proj.Runs))
						}
					}
				}
			}
			ep, _, err := o.migrationEndpointFor(ctx, heal.OldMachineID)
			if err == nil {
				err = ep.FinalizeSessionMigration(ctx, &sessionv1.FinalizeSessionMigrationRequest{
					MigrationId:         "heal_" + heal.OldSessionID,
					SessionId:           heal.OldSessionID,
					MigratedToSessionId: heal.NewSessionID,
					MigratedToMachineId: heal.NewMachineID,
					ExpectedRunCount:    expectedRuns,
				})
			}
			if err != nil {
				o.migMu.Lock()
				if connect.CodeOf(err) == connect.CodeFailedPrecondition && strings.Contains(err.Error(), "diverged") {
					if o.migDiverged == nil {
						o.migDiverged = map[string]bool{}
					}
					o.migDiverged[heal.OldSessionID] = true
				} else {
					delete(o.migHealed, heal.OldSessionID)
				}
				o.migMu.Unlock()
			}
		}()
	}
}

// reconcilePendingMigrations resolves any frozen source session whose migration outcome
// is unknown (either flagged outcome_unknown on the source after expiry, or recorded
// locally when the target dropped during CommitSessionMigration): it asks the target's
// AbortSessionMigration(id) whether the move committed, and either finalizes or aborts
// the source accordingly.
func (o *Owner) reconcilePendingMigrations(sessions []*sessionv1.Session) {
	for _, s := range sessions {
		if s == nil || s.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
			continue
		}
		lin := s.GetLineage()
		migID := strings.TrimSpace(lin.GetPendingMigrationId())
		dstMachineID := strings.TrimSpace(lin.GetPendingMigrationTargetMachineId())
		if migID == "" || dstMachineID == "" || s.MachineId == "" {
			continue
		}
		o.migMu.Lock()
		inFlight := o.migCancels[migID] != nil
		locallyUnknown := o.migUnknown[migID]
		alreadyReconciling := o.migReconciling[migID]
		shouldReconcile := !inFlight && !alreadyReconciling && (lin.GetPendingMigrationOutcomeUnknown() || locallyUnknown)
		if shouldReconcile {
			if o.migReconciling == nil {
				o.migReconciling = map[string]bool{}
			}
			o.migReconciling[migID] = true
		}
		o.migMu.Unlock()
		if !shouldReconcile {
			continue
		}

		srcSessionID, srcMachineID := s.SessionId, s.MachineId
		go func() {
			defer func() {
				o.migMu.Lock()
				delete(o.migReconciling, migID)
				o.migMu.Unlock()
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			dstEp, _, err := o.migrationEndpointFor(ctx, dstMachineID)
			if err != nil {
				return // target still unreachable; retry on next ListSessions
			}
			ab, err := dstEp.AbortSessionMigration(ctx, &sessionv1.AbortSessionMigrationRequest{MigrationId: migID})
			if err != nil {
				return // target unreachable; keep source frozen
			}
			srcEp, _, err := o.migrationEndpointFor(ctx, srcMachineID)
			if err != nil {
				return
			}
			if committedID := ab.GetCommittedSessionId(); committedID != "" {
				if o.movePublished(ctx, srcSessionID, committedID, dstMachineID) != nil {
					return // the center is not reached; retry on next ListSessions
				}
				if err := srcEp.FinalizeSessionMigration(ctx, &sessionv1.FinalizeSessionMigrationRequest{
					MigrationId:         migID,
					SessionId:           srcSessionID,
					MigratedToSessionId: committedID,
					MigratedToMachineId: dstMachineID,
				}); err == nil {
					o.migMu.Lock()
					delete(o.migUnknown, migID)
					o.migMu.Unlock()
				}
				return
			}
			// Target explicitly confirmed it did NOT commit this migration: safe to unfreeze source.
			if _, err := srcEp.AbortSessionMigration(ctx, &sessionv1.AbortSessionMigrationRequest{
				MigrationId: migID,
				SessionId:   srcSessionID,
			}); err == nil {
				o.migMu.Lock()
				delete(o.migUnknown, migID)
				o.migMu.Unlock()
			}
		}()
	}
}

// migrationEndpoint unifies local in-process kernel.Engine and remote E2E
// SessionServiceClient so Owner.MigrateSession runs the exact same zero-disk
// streaming pipeline symmetrically across Local <-> Remote and Remote A <-> Remote B.
type migrationEndpoint interface {
	MachineID() string
	GetSession(ctx context.Context, sessionID string) (*sessionv1.SessionProjection, error)
	InterruptSession(ctx context.Context, req *sessionv1.InterruptSessionRequest) error
	DispatchMessage(ctx context.Context, req *sessionv1.DispatchMessageRequest) (*sessionv1.DispatchMessageResponse, error)
	ManageQueue(ctx context.Context, req *sessionv1.ManageQueueRequest) error
	// SubscribeSession follows the session's events after afterSeq until send fails or ctx ends.
	SubscribeSession(ctx context.Context, sessionID string, afterSeq uint64, send func(*sessionv1.SessionEvent) error) error
	PrepareMigrationSnapshot(ctx context.Context, req *sessionv1.PrepareMigrationSnapshotRequest) (*sessionv1.PrepareMigrationSnapshotResponse, error)
	PrepareMigrationTarget(ctx context.Context, req *sessionv1.PrepareMigrationTargetRequest) (*sessionv1.PrepareMigrationTargetResponse, error)
	GitSendPack(ctx context.Context, req *sessionv1.GitSendPackRequest, send func(*sessionv1.GitWireChunk) error) error
	GitReceivePack(ctx context.Context, recv func() (*sessionv1.GitWireChunk, error)) (*sessionv1.GitReceivePackResponse, error)
	ExportSessionRecords(ctx context.Context, req *sessionv1.ExportSessionRecordsRequest, send func(*sessionv1.SessionRecordChunk) error) error
	CommitSessionMigration(ctx context.Context, recv func() (*sessionv1.SessionRecordChunk, error)) (*sessionv1.CommitSessionMigrationResponse, error)
	FinalizeSessionMigration(ctx context.Context, req *sessionv1.FinalizeSessionMigrationRequest) error
	AbortSessionMigration(ctx context.Context, req *sessionv1.AbortSessionMigrationRequest) (*sessionv1.AbortSessionMigrationResponse, error)
	SyncMigrationIgnoredFiles(ctx context.Context, req *sessionv1.SyncMigrationIgnoredFilesRequest) (*sessionv1.SyncMigrationIgnoredFilesResponse, error)
}

type localMigrationEndpoint struct {
	machineID string
	eng       *kernel.Engine
	p         *kernel.Principal
}

func (l *localMigrationEndpoint) MachineID() string { return l.machineID }
func (l *localMigrationEndpoint) GetSession(ctx context.Context, sessionID string) (*sessionv1.SessionProjection, error) {
	return l.eng.GetSession(ctx, l.p, sessionID)
}
func (l *localMigrationEndpoint) InterruptSession(ctx context.Context, req *sessionv1.InterruptSessionRequest) error {
	_, err := l.eng.InterruptSession(ctx, l.p, req)
	return err
}
func (l *localMigrationEndpoint) DispatchMessage(ctx context.Context, req *sessionv1.DispatchMessageRequest) (*sessionv1.DispatchMessageResponse, error) {
	return l.eng.DispatchMessage(ctx, l.p, req)
}
func (l *localMigrationEndpoint) ManageQueue(ctx context.Context, req *sessionv1.ManageQueueRequest) error {
	_, err := l.eng.ManageQueue(ctx, l.p, req)
	return err
}
func (l *localMigrationEndpoint) SubscribeSession(ctx context.Context, sessionID string, afterSeq uint64, send func(*sessionv1.SessionEvent) error) error {
	return l.eng.SubscribeSession(ctx, l.p, sessionID, afterSeq, send)
}
func (l *localMigrationEndpoint) PrepareMigrationSnapshot(ctx context.Context, req *sessionv1.PrepareMigrationSnapshotRequest) (*sessionv1.PrepareMigrationSnapshotResponse, error) {
	return l.eng.PrepareMigrationSnapshot(ctx, l.p, req)
}
func (l *localMigrationEndpoint) PrepareMigrationTarget(ctx context.Context, req *sessionv1.PrepareMigrationTargetRequest) (*sessionv1.PrepareMigrationTargetResponse, error) {
	return l.eng.PrepareMigrationTarget(ctx, l.p, req)
}
func (l *localMigrationEndpoint) GitSendPack(ctx context.Context, req *sessionv1.GitSendPackRequest, send func(*sessionv1.GitWireChunk) error) error {
	return l.eng.GitSendPack(ctx, l.p, req, send)
}
func (l *localMigrationEndpoint) GitReceivePack(ctx context.Context, recv func() (*sessionv1.GitWireChunk, error)) (*sessionv1.GitReceivePackResponse, error) {
	return l.eng.GitReceivePack(ctx, l.p, recv)
}
func (l *localMigrationEndpoint) ExportSessionRecords(ctx context.Context, req *sessionv1.ExportSessionRecordsRequest, send func(*sessionv1.SessionRecordChunk) error) error {
	return l.eng.ExportSessionRecords(ctx, l.p, req, send)
}
func (l *localMigrationEndpoint) CommitSessionMigration(ctx context.Context, recv func() (*sessionv1.SessionRecordChunk, error)) (*sessionv1.CommitSessionMigrationResponse, error) {
	return l.eng.CommitSessionMigration(ctx, l.p, recv)
}
func (l *localMigrationEndpoint) FinalizeSessionMigration(ctx context.Context, req *sessionv1.FinalizeSessionMigrationRequest) error {
	_, err := l.eng.FinalizeSessionMigration(ctx, l.p, req)
	return err
}
func (l *localMigrationEndpoint) AbortSessionMigration(ctx context.Context, req *sessionv1.AbortSessionMigrationRequest) (*sessionv1.AbortSessionMigrationResponse, error) {
	return l.eng.AbortSessionMigration(ctx, l.p, req)
}
func (l *localMigrationEndpoint) SyncMigrationIgnoredFiles(ctx context.Context, req *sessionv1.SyncMigrationIgnoredFilesRequest) (*sessionv1.SyncMigrationIgnoredFilesResponse, error) {
	return l.eng.SyncMigrationIgnoredFiles(ctx, l.p, req)
}

type remoteMigrationEndpoint struct {
	machineID string
	client    sessionv1connect.SessionServiceClient
	tunnel    *peer.Machine
}

func (r *remoteMigrationEndpoint) MachineID() string { return r.machineID }
func (r *remoteMigrationEndpoint) GetSession(ctx context.Context, sessionID string) (*sessionv1.SessionProjection, error) {
	res, err := r.client.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sessionID})
	if err != nil {
		return nil, err
	}
	return res.GetProjection(), nil
}
func (r *remoteMigrationEndpoint) InterruptSession(ctx context.Context, req *sessionv1.InterruptSessionRequest) error {
	_, err := r.client.InterruptSession(ctx, req)
	return err
}
func (r *remoteMigrationEndpoint) DispatchMessage(ctx context.Context, req *sessionv1.DispatchMessageRequest) (*sessionv1.DispatchMessageResponse, error) {
	return r.client.DispatchMessage(ctx, req)
}
func (r *remoteMigrationEndpoint) ManageQueue(ctx context.Context, req *sessionv1.ManageQueueRequest) error {
	_, err := r.client.ManageQueue(ctx, req)
	return err
}
func (r *remoteMigrationEndpoint) SubscribeSession(ctx context.Context, sessionID string, afterSeq uint64, send func(*sessionv1.SessionEvent) error) error {
	stream, err := r.client.SubscribeSession(ctx, &sessionv1.SubscribeSessionRequest{SessionId: sessionID, AfterSeq: afterSeq})
	if err != nil {
		return err
	}
	defer stream.Close()
	for stream.Receive() {
		if err := send(stream.Msg()); err != nil {
			return err
		}
	}
	return stream.Err()
}
func (r *remoteMigrationEndpoint) PrepareMigrationSnapshot(ctx context.Context, req *sessionv1.PrepareMigrationSnapshotRequest) (*sessionv1.PrepareMigrationSnapshotResponse, error) {
	return r.client.PrepareMigrationSnapshot(ctx, req)
}
func (r *remoteMigrationEndpoint) PrepareMigrationTarget(ctx context.Context, req *sessionv1.PrepareMigrationTargetRequest) (*sessionv1.PrepareMigrationTargetResponse, error) {
	return r.client.PrepareMigrationTarget(ctx, req)
}
func (r *remoteMigrationEndpoint) GitSendPack(ctx context.Context, req *sessionv1.GitSendPackRequest, send func(*sessionv1.GitWireChunk) error) error {
	stream, err := r.client.GitSendPack(ctx, req)
	if err != nil {
		return err
	}
	defer stream.Close()
	for stream.Receive() {
		if err := send(stream.Msg()); err != nil {
			return err
		}
	}
	return stream.Err()
}
func (r *remoteMigrationEndpoint) GitReceivePack(ctx context.Context, recv func() (*sessionv1.GitWireChunk, error)) (*sessionv1.GitReceivePackResponse, error) {
	stream, err := r.client.GitReceivePack(ctx)
	if err != nil {
		return nil, err
	}
	for {
		chunk, err := recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			_, _ = stream.CloseAndReceive()
			return nil, err
		}
		if err := stream.Send(chunk); err != nil {
			_, _ = stream.CloseAndReceive()
			return nil, err
		}
	}
	return stream.CloseAndReceive()
}
func (r *remoteMigrationEndpoint) ExportSessionRecords(ctx context.Context, req *sessionv1.ExportSessionRecordsRequest, send func(*sessionv1.SessionRecordChunk) error) error {
	stream, err := r.client.ExportSessionRecords(ctx, req)
	if err != nil {
		return err
	}
	defer stream.Close()
	for stream.Receive() {
		if err := send(stream.Msg()); err != nil {
			return err
		}
	}
	return stream.Err()
}
func (r *remoteMigrationEndpoint) CommitSessionMigration(ctx context.Context, recv func() (*sessionv1.SessionRecordChunk, error)) (*sessionv1.CommitSessionMigrationResponse, error) {
	stream, err := r.client.CommitSessionMigration(ctx)
	if err != nil {
		return nil, err
	}
	for {
		chunk, err := recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			_, _ = stream.CloseAndReceive()
			return nil, err
		}
		if err := stream.Send(chunk); err != nil {
			_, _ = stream.CloseAndReceive()
			return nil, err
		}
	}
	return stream.CloseAndReceive()
}
func (r *remoteMigrationEndpoint) FinalizeSessionMigration(ctx context.Context, req *sessionv1.FinalizeSessionMigrationRequest) error {
	_, err := r.client.FinalizeSessionMigration(ctx, req)
	return err
}
func (r *remoteMigrationEndpoint) AbortSessionMigration(ctx context.Context, req *sessionv1.AbortSessionMigrationRequest) (*sessionv1.AbortSessionMigrationResponse, error) {
	return r.client.AbortSessionMigration(ctx, req)
}
func (r *remoteMigrationEndpoint) SyncMigrationIgnoredFiles(ctx context.Context, req *sessionv1.SyncMigrationIgnoredFilesRequest) (*sessionv1.SyncMigrationIgnoredFilesResponse, error) {
	return r.client.SyncMigrationIgnoredFiles(ctx, req)
}

func (o *Owner) migrationEndpointFor(ctx context.Context, machineID string) (migrationEndpoint, string, error) {
	if eng, mid := o.localEngineFor(machineID); eng != nil {
		return &localMigrationEndpoint{
			machineID: mid,
			eng:       eng,
			p:         o.ownerPrincipal(),
		}, mid, nil
	}
	pm, err := o.dialRemoteSessionMachine(ctx, machineID)
	if err != nil {
		return nil, "", err
	}
	return &remoteMigrationEndpoint{
		machineID: machineID,
		client:    pm.Session,
		tunnel:    pm,
	}, machineID, nil
}

// holdTunnel keeps an endpoint's tunnel open until release, though a faster
// one is found meanwhile: closing it ends what is being moved.
func holdTunnel(ep migrationEndpoint) (release func()) {
	if r, ok := ep.(*remoteMigrationEndpoint); ok {
		return r.tunnel.Hold()
	}
	return func() {}
}

func (o *Owner) machineDisplayName(ctx context.Context, machineID string) string {
	o.mu.Lock()
	lm := o.localMachine
	last := o.lastMachines
	o.mu.Unlock()
	if lm != nil && (lm.MachineID() == machineID || lm.Name() == machineID) {
		return cmp.Or(lm.Name(), machineID)
	}
	for _, m := range last {
		if m.MachineId == machineID {
			return cmp.Or(m.MachineName, machineID)
		}
	}
	if ms, err := o.ListMachines(ctx); err == nil {
		for _, m := range ms {
			if m.MachineId == machineID {
				return cmp.Or(m.MachineName, machineID)
			}
		}
	}
	return machineID
}

func (o *Owner) resolveTargetProjectID(ctx context.Context, srcMachineID, srcProjectID, dstMachineID string) string {
	if srcProjectID == kernel.ScratchProjectID {
		return ""
	}
	res, err := o.ListProjects(ctx, "")
	if err != nil {
		return "" // unknown: never guess the target's repository
	}
	var srcRemote, srcRoot string
	var dstProjects []*localv1.Project
	for _, p := range res.GetProjects() {
		if p.MachineId == srcMachineID && p.ProjectId == srcProjectID {
			srcRemote = p.GetRepoIdentity().GetCanonicalRemote()
			srcRoot = p.GetRepoIdentity().GetRootCommit()
		}
		if p.MachineId == dstMachineID {
			dstProjects = append(dstProjects, p)
		}
	}
	return matchTargetProject(srcProjectID, srcRemote, srcRoot, dstProjects)
}

// matchTargetProject picks the target's project for the source's: the same remote, else
// the same root commit, else the same project id unless the two are known to be
// different repositories.
func matchTargetProject(srcProjectID, srcRemote, srcRoot string, dstProjects []*localv1.Project) string {
	if srcRemote != "" {
		for _, p := range dstProjects {
			if p.GetRepoIdentity().GetCanonicalRemote() == srcRemote {
				return p.ProjectId
			}
		}
	}
	if srcRoot != "" {
		for _, p := range dstProjects {
			if p.GetRepoIdentity().GetRootCommit() == srcRoot {
				return p.ProjectId
			}
		}
	}
	for _, p := range dstProjects {
		if p.ProjectId != srcProjectID {
			continue
		}
		id := p.GetRepoIdentity()
		if (srcRemote != "" && id.GetCanonicalRemote() != "" && id.GetCanonicalRemote() != srcRemote) ||
			(srcRoot != "" && id.GetRootCommit() != "" && id.GetRootCommit() != srcRoot) {
			return ""
		}
		return p.ProjectId
	}
	return ""
}

func isRunningStatus(st sessionv1.SessionStatus) bool {
	return st == sessionv1.SessionStatus_SESSION_STATUS_RUNNING ||
		st == sessionv1.SessionStatus_SESSION_STATUS_PREPARING ||
		st == sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT
}

var errTurnEnded = errors.New("turn ended")

// waitTurnEnd returns once the session is not running. It follows the session's events
// rather than asking for its whole projection again and again.
func waitTurnEnd(ctx context.Context, ep migrationEndpoint, sessionID string) error {
	proj, err := ep.GetSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if !isRunningStatus(proj.GetSession().GetStatus()) {
		return nil
	}
	err = ep.SubscribeSession(ctx, sessionID, proj.GetSession().GetProgress().GetLastEventSeq(), func(ev *sessionv1.SessionEvent) error {
		if s := ev.GetSession(); s != nil && !isRunningStatus(s.Status) {
			return errTurnEnded
		}
		return nil
	})
	if errors.Is(err, errTurnEnded) {
		return nil
	}
	if err == nil && ctx.Err() == nil {
		return waitTurnEnd(ctx, ep, sessionID) // the stream ended: look again
	}
	return cmp.Or(ctx.Err(), err)
}

func (o *Owner) registerMigrationCancel(migrationID string, cancel context.CancelFunc) func() {
	o.migMu.Lock()
	if o.migCancels == nil {
		o.migCancels = map[string]context.CancelFunc{}
	}
	o.migCancels[migrationID] = cancel
	o.migMu.Unlock()
	return func() {
		o.migMu.Lock()
		delete(o.migCancels, migrationID)
		o.migMu.Unlock()
	}
}

func (o *Owner) CancelSessionMigration(_ context.Context, req *localv1.CancelSessionMigrationRequest) (*localv1.CancelSessionMigrationResponse, error) {
	if req == nil || strings.TrimSpace(req.MigrationId) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("migration_id is required"))
	}
	o.migMu.Lock()
	cancel := o.migCancels[req.MigrationId]
	o.migMu.Unlock()
	if cancel != nil {
		cancel()
	}
	return &localv1.CancelSessionMigrationResponse{}, nil
}

func (o *Owner) MigrateSession(ctx context.Context, req *localv1.MigrateSessionRequest, send func(*localv1.MigrateSessionProgress) error) error {
	if req == nil || strings.TrimSpace(req.SourceSessionId) == "" || strings.TrimSpace(req.TargetMachineId) == "" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("source_session_id and target_machine_id are required"))
	}

	migrationID := strings.TrimSpace(req.MigrationId)
	if migrationID == "" {
		migrationID = "mig_" + strings.ToLower(ulid.Make().String())
	}

	mCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer o.registerMigrationCancel(migrationID, cancel)()

	emit := func(p *localv1.MigrateSessionProgress) error {
		p.MigrationId = migrationID
		return send(p)
	}
	fail := func(err error) error {
		if errors.Is(err, context.Canceled) || mCtx.Err() != nil {
			_ = emit(&localv1.MigrateSessionProgress{
				Phase: localv1.MigrationPhase_MIGRATION_PHASE_CANCELLED,
			})
			return nil
		}
		_ = emit(&localv1.MigrateSessionProgress{
			Phase: localv1.MigrationPhase_MIGRATION_PHASE_FAILED,
			Error: connectMessage(err),
		})
		return nil
	}

	// Resolve source and target endpoints symmetrically.
	srcEng, srcMachineID, err := o.resolveMachineForSession(mCtx, req.SourceSessionId)
	if err != nil {
		return fail(err)
	}
	var srcEp migrationEndpoint
	if srcEng != nil {
		srcEp = &localMigrationEndpoint{machineID: srcMachineID, eng: srcEng, p: o.ownerPrincipal()}
	} else {
		srcEp, srcMachineID, err = o.migrationEndpointFor(mCtx, srcMachineID)
		if err != nil {
			return fail(err)
		}
	}

	defer holdTunnel(srcEp)()

	dstEp, dstMachineID, err := o.migrationEndpointFor(mCtx, req.TargetMachineId)
	if err != nil {
		return fail(err)
	}
	defer holdTunnel(dstEp)()
	if srcMachineID == dstMachineID {
		return fail(errors.New("source and target environments are the same"))
	}

	srcMachineName := o.machineDisplayName(mCtx, srcMachineID)
	dstMachineName := o.machineDisplayName(mCtx, dstMachineID)

	// Load source session to inspect state and project.
	srcProj, err := srcEp.GetSession(mCtx, req.SourceSessionId)
	if err != nil || srcProj == nil || srcProj.Session == nil {
		if err == nil {
			err = errors.New("source session not found")
		}
		return fail(err)
	}
	srcSess := srcProj.Session
	if srcSess.ProjectId == kernel.ScratchProjectID {
		return fail(errors.New("only sessions in a git repository can be moved; sessions without a project cannot be moved yet"))
	}
	// Whether the queue was already held before this migration: if the migration holds
	// it (interrupting the turn), the target resumes it (or source resumes on failure/cancel).
	queueHeldBefore := srcSess.QueueHeld

	targetProjectID := strings.TrimSpace(req.TargetProjectId)
	if targetProjectID == "" {
		targetProjectID = o.resolveTargetProjectID(mCtx, srcMachineID, srcSess.ProjectId, dstMachineID)
	}
	if targetProjectID == "" {
		return fail(fmt.Errorf("%s does not have this project configured", dstMachineName))
	}

	// Handle running source session according to running_policy.
	committed := false
	outcomeUnknown := false
	heldByMigration := false
	defer func() {
		if committed || outcomeUnknown || !heldByMigration {
			return
		}
		resCtx, resCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer resCancel()
		_ = srcEp.ManageQueue(resCtx, &sessionv1.ManageQueueRequest{
			CommandId: "mig_unhold_" + migrationID,
			SessionId: req.SourceSessionId,
			Operation: sessionv1.QueueOperation_QUEUE_OPERATION_RESUME_QUEUE,
		})
	}()
	if isRunningStatus(srcSess.Status) {
		switch req.RunningPolicy {
		case localv1.MigrationRunningPolicy_MIGRATION_RUNNING_POLICY_INTERRUPT_NOW:
			if err := emit(&localv1.MigrateSessionProgress{Phase: localv1.MigrationPhase_MIGRATION_PHASE_WAITING_TURN}); err != nil {
				return err
			}
			_ = srcEp.InterruptSession(mCtx, &sessionv1.InterruptSessionRequest{
				CommandId: "mig_int_" + migrationID,
				SessionId: req.SourceSessionId,
				Reason:    "migrating session to " + dstMachineName,
				HoldQueue: true,
			})
			heldByMigration = !queueHeldBefore
			wCtx, wCancel := context.WithTimeout(mCtx, 15*time.Second)
			err := waitTurnEnd(wCtx, srcEp, req.SourceSessionId)
			wCancel()
			if mCtx.Err() != nil {
				return fail(mCtx.Err())
			}
			if err != nil {
				return fail(fmt.Errorf("the turn did not stop: %w", err))
			}
		case localv1.MigrationRunningPolicy_MIGRATION_RUNNING_POLICY_WAIT_TURN_END:
			if err := emit(&localv1.MigrateSessionProgress{Phase: localv1.MigrationPhase_MIGRATION_PHASE_WAITING_TURN}); err != nil {
				return err
			}
			if err := waitTurnEnd(mCtx, srcEp, req.SourceSessionId); err != nil {
				return fail(err)
			}
		default:
			return fail(errors.New("source session is currently running"))
		}
	}

	// Stage 0: Dry-run scan & unified dynamic limit decision gate.
	if err := emit(&localv1.MigrateSessionProgress{Phase: localv1.MigrationPhase_MIGRATION_PHASE_PREPARING}); err != nil {
		return err
	}
	drySnap, err := srcEp.PrepareMigrationSnapshot(mCtx, &sessionv1.PrepareMigrationSnapshotRequest{
		MigrationId:  migrationID,
		SessionId:    req.SourceSessionId,
		ExcludePaths: req.ExcludePaths,
		DryRun:       true,
	})
	if err != nil {
		return fail(err)
	}
	if drySnap.HasConflicts {
		return fail(errors.New("workspace has unresolved merge conflicts; resolve them before migrating"))
	}
	if drySnap.HasDirtySubmodules {
		return fail(errors.New("a git submodule has uncommitted changes, which cannot be moved; commit or discard them first"))
	}

	tgtPrep, err := dstEp.PrepareMigrationTarget(mCtx, &sessionv1.PrepareMigrationTargetRequest{
		MigrationId:     migrationID,
		TargetProjectId: targetProjectID,
		IsGitRepo:       drySnap.IsGitRepo,
		PreferredBranch: drySnap.Branch,
		DirtyBytes:      drySnap.DirtyBytes,
		HistoryBytes:    drySnap.HistoryBytes,
		Blobs:           drySnap.Blobs,
		SourceSessionId: req.SourceSessionId,
		BaseCandidates:  drySnap.BaseCandidates,
	})
	if err != nil {
		return fail(err)
	}

	// Registered after the unhold defer so LIFO aborts (unfreezing source) before resuming the queue.
	// When outcomeUnknown is true (target unreachable during commit), source MUST stay frozen
	// until reconciliation confirms whether the target committed.
	defer func() {
		if committed || outcomeUnknown {
			return
		}
		abCtx, abCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer abCancel()
		_, _ = srcEp.AbortSessionMigration(abCtx, &sessionv1.AbortSessionMigrationRequest{
			MigrationId: migrationID,
			SessionId:   req.SourceSessionId,
		})
		_, _ = dstEp.AbortSessionMigration(abCtx, &sessionv1.AbortSessionMigrationRequest{
			MigrationId: migrationID,
		})
	}()

	effectiveLimit := min(vcs.MigrationMaxDirtyBytes, tgtPrep.TargetFreeBudgetBytes)
	hasSingleOversize := false
	for _, f := range drySnap.LargeFiles {
		if f.SizeBytes > vcs.MigrationMaxSingleFileBytes || (effectiveLimit > 0 && f.SizeBytes > effectiveLimit) {
			hasSingleOversize = true
			break
		}
	}

	// Decision 1: Target disk insufficient and cannot be solved by skipping large files.
	if tgtPrep.DiskInsufficient && (effectiveLimit == 0 || drySnap.BaseChangesBytes > effectiveLimit || len(drySnap.LargeFiles) == 0) {
		_ = emit(&localv1.MigrateSessionProgress{
			Phase: localv1.MigrationPhase_MIGRATION_PHASE_NEEDS_DECISION,
			Decision: &localv1.MigrationDecision{
				Kind:                localv1.MigrationDecisionKind_MIGRATION_DECISION_KIND_DISK_FULL,
				EffectiveLimitBytes: effectiveLimit,
				BaseChangesBytes:    drySnap.BaseChangesBytes,
				TotalTransferBytes:  drySnap.DirtyBytes + drySnap.HistoryBytes,
				DiskFreeBytes:       tgtPrep.DiskFreeBytes,
				DiskRequiredBytes:   tgtPrep.DiskRequiredBytes,
				DiskMachineName:     dstMachineName,
			},
		})
		return nil
	}

	// Decision 2: Dirty payload exceeds effectiveLimit (or single file > 100 MiB) — interactive skip list.
	if drySnap.DirtyBytes > effectiveLimit || hasSingleOversize {
		_ = emit(&localv1.MigrateSessionProgress{
			Phase: localv1.MigrationPhase_MIGRATION_PHASE_NEEDS_DECISION,
			Decision: &localv1.MigrationDecision{
				Kind:                localv1.MigrationDecisionKind_MIGRATION_DECISION_KIND_OVERSIZE_FILES,
				EffectiveLimitBytes: effectiveLimit,
				BaseChangesBytes:    drySnap.BaseChangesBytes,
				TotalTransferBytes:  drySnap.DirtyBytes,
				DiskFreeBytes:       tgtPrep.DiskFreeBytes,
				DiskRequiredBytes:   tgtPrep.DiskRequiredBytes,
				DiskMachineName:     dstMachineName,
				OversizeFiles:       drySnap.LargeFiles,
			},
		})
		return nil
	}

	// Decision 3: Soft confirmation for large transfers (>50 MiB desktop / >20 MiB mobile).
	softLimit := vcs.MigrationSoftDesktopBytes
	if req.MobileInitiator {
		softLimit = vcs.MigrationSoftMobileBytes
	}
	largeTransfer := func(total uint64) {
		_ = emit(&localv1.MigrateSessionProgress{
			Phase: localv1.MigrationPhase_MIGRATION_PHASE_NEEDS_DECISION,
			Decision: &localv1.MigrationDecision{
				Kind:                localv1.MigrationDecisionKind_MIGRATION_DECISION_KIND_LARGE_TRANSFER,
				EffectiveLimitBytes: effectiveLimit,
				BaseChangesBytes:    drySnap.BaseChangesBytes,
				TotalTransferBytes:  total,
				DiskFreeBytes:       tgtPrep.DiskFreeBytes,
				DiskRequiredBytes:   tgtPrep.DiskRequiredBytes,
				DiskMachineName:     dstMachineName,
			},
		})
	}
	if !req.AllowLargeTransfer && drySnap.DirtyBytes+drySnap.HistoryBytes > softLimit {
		largeTransfer(drySnap.DirtyBytes + drySnap.HistoryBytes)
		return nil
	}

	// Stage 1: the real snapshot, bundled without what the target already has.
	snap, err := srcEp.PrepareMigrationSnapshot(mCtx, &sessionv1.PrepareMigrationSnapshotRequest{
		MigrationId:     migrationID,
		SessionId:       req.SourceSessionId,
		ExcludePaths:    req.ExcludePaths,
		HaveOids:        tgtPrep.HaveOids,
		TargetMachineId: dstMachineID,
	})
	if err != nil {
		return fail(err)
	}
	if snap.HasCaseCollision && tgtPrep.CaseInsensitiveFs {
		return fail(fmt.Errorf("filename case collision on target filesystem: %s", snap.CaseCollisionDetail))
	}
	// The bundle's real size (changes plus any history the target lacks) decides now.
	if snap.IsGitRepo {
		if snap.BundleBytes > effectiveLimit {
			return fail(fmt.Errorf("the git data to send is %d MiB (the changes plus history %s does not have), over the %d MiB that can move", snap.BundleBytes>>20, dstMachineName, effectiveLimit>>20))
		}
		if !req.AllowLargeTransfer && snap.BundleBytes+snap.HistoryBytes > softLimit {
			largeTransfer(snap.BundleBytes + snap.HistoryBytes)
			return nil
		}
	}

	bytesTotal := max(snap.BundleBytes+snap.HistoryBytes, 1)
	if !snap.IsGitRepo {
		bytesTotal = max(snap.DirtyBytes+snap.HistoryBytes, 1)
	}
	var bytesTransferred uint64
	if err := emit(&localv1.MigrateSessionProgress{
		Phase:            localv1.MigrationPhase_MIGRATION_PHASE_TRANSFERRING,
		BytesTransferred: 0,
		BytesTotal:       bytesTotal,
	}); err != nil {
		return err
	}

	if snap.IsGitRepo {
		if err := pipeGitPack(mCtx, srcEp, dstEp, migrationID, req.SourceSessionId, func(delta uint64) {
			bytesTransferred += delta
			_ = emit(&localv1.MigrateSessionProgress{
				Phase:            localv1.MigrationPhase_MIGRATION_PHASE_TRANSFERRING,
				BytesTransferred: min(bytesTransferred, bytesTotal),
				BytesTotal:       bytesTotal,
			})
		}); err != nil {
			return fail(err)
		}
	}

	// Stage 2: Stream SQLite records + missing blobs (+ scratch tar) -> Atomic Target Commit.
	if err := emit(&localv1.MigrateSessionProgress{
		Phase:            localv1.MigrationPhase_MIGRATION_PHASE_RESTORING,
		BytesTransferred: bytesTotal,
		BytesTotal:       bytesTotal,
		NewSessionId:     tgtPrep.NewSessionId,
	}); err != nil {
		return err
	}

	commitRes, err := pipeSessionRecords(mCtx, srcEp, dstEp, &sessionv1.ExportSessionRecordsRequest{
		MigrationId:  migrationID,
		SessionId:    req.SourceSessionId,
		BlobSha256S:  tgtPrep.MissingBlobSha256S,
		ExcludePaths: req.ExcludePaths,
	}, func(env *sessionv1.MigrationSessionEnvelope) {
		env.TargetProjectId = targetProjectID
		env.NewSessionId = tgtPrep.NewSessionId
		env.FromMachineName = srcMachineName
		env.ToMachineName = dstMachineName
		env.TargetModel = req.TargetModel
		env.SkippedIgnoredFiles = snap.SkippedIgnoredFiles
		env.SkippedLargeFiles = req.ExcludePaths
	})
	newSessionID := tgtPrep.NewSessionId
	if err != nil {
		// Once CommitSessionMigration has started, only an explicit "not committed"
		// answer from the target makes it safe to unfreeze the source. If the target
		// is unreachable, keep the source frozen until reconciliation settles the outcome.
		abCtx, abCancel := context.WithTimeout(context.Background(), 5*time.Second)
		ab, abErr := dstEp.AbortSessionMigration(abCtx, &sessionv1.AbortSessionMigrationRequest{MigrationId: migrationID})
		abCancel()
		if abErr != nil {
			outcomeUnknown = true
			o.migMu.Lock()
			if o.migUnknown == nil {
				o.migUnknown = map[string]bool{}
			}
			o.migUnknown[migrationID] = true
			o.migMu.Unlock()
			return fail(fmt.Errorf("lost connection to %s during commit; keeping source session paused until %s reconnects to confirm: %s", dstMachineName, dstMachineName, connectMessage(err)))
		}
		if ab.GetCommittedSessionId() == "" {
			return fail(err)
		}
		newSessionID = ab.GetCommittedSessionId()
	}

	// Point of No Return: target commit succeeded!
	committed = true
	if newSess := commitRes.GetSession(); newSess != nil {
		newSessionID = cmp.Or(newSess.GetSessionId(), newSessionID)
		o.cacheSession(newSess, nil)
	}

	moveErr := o.movePublished(context.WithoutCancel(ctx), req.SourceSessionId, newSessionID, dstMachineID)

	// Stage 3: Finalize source (with persistent outbox fallback if source went unreachable).
	_ = emit(&localv1.MigrateSessionProgress{
		Phase:               localv1.MigrationPhase_MIGRATION_PHASE_FINALIZING,
		BytesTransferred:    bytesTotal,
		BytesTotal:          bytesTotal,
		NewSessionId:        newSessionID,
		SkippedIgnoredFiles: snap.SkippedIgnoredFiles,
		SkippedLargeFiles:   req.ExcludePaths,
	})

	finReq := &sessionv1.FinalizeSessionMigrationRequest{
		MigrationId:         migrationID,
		SessionId:           req.SourceSessionId,
		MigratedToSessionId: newSessionID,
		MigratedToMachineId: dstMachineID,
	}
	var warnings []string
	finCtx, finCancel := context.WithTimeout(context.Background(), 10*time.Second)
	finErr := srcEp.FinalizeSessionMigration(finCtx, finReq)
	if finErr == nil {
		if p, err := srcEp.GetSession(finCtx, req.SourceSessionId); err == nil && p.GetSession() != nil {
			o.cacheSession(p.Session, nil) // now archived, pointing at the new session
			if n := droppedRollbackPoints(p.Checkpoints, snap.CheckpointRefs); n > 0 {
				warnings = append(warnings, fmt.Sprintf("earlier rollback points did not move (%d of them: too large, or holding skipped files); those turns cannot be rolled back on %s", n, dstMachineName))
			}
		}
	} else {
		o.removeCachedSession(req.SourceSessionId) // hidden until the outbox finalizes it
	}
	finCancel()
	if moveErr != nil {
		warnings = append(warnings, "its shared link stays with the session on "+srcMachineName+": "+connectMessage(moveErr))
	}
	if finErr != nil {
		_ = o.enqueueOutbox("fin_mig_"+migrationID, srcMachineID, req.SourceSessionId, "FinalizeSessionMigration", "finalize session migration", finReq)
	}

	// Messages the migration held in the queue continue on the target.
	if heldByMigration && commitRes.GetSession().GetQueuedRunCount() > 0 {
		qCtx, qCancel := context.WithTimeout(context.Background(), 15*time.Second)
		if err := dstEp.ManageQueue(qCtx, &sessionv1.ManageQueueRequest{
			CommandId: "mig_resume_" + migrationID,
			SessionId: newSessionID,
			Operation: sessionv1.QueueOperation_QUEUE_OPERATION_RESUME_QUEUE,
		}); err != nil {
			warnings = append(warnings, "queued messages are paused on "+dstMachineName+": "+connectMessage(err))
		}
		qCancel()
	}
	// The message the user typed during the migration goes to the new session.
	if prompt := strings.TrimSpace(req.QueuedPrompt); prompt != "" {
		dispCtx, dispCancel := context.WithTimeout(context.Background(), 15*time.Second)
		if _, err := dstEp.DispatchMessage(dispCtx, &sessionv1.DispatchMessageRequest{
			CommandId: "mig_prompt_" + migrationID,
			SessionId: newSessionID,
			Text:      prompt,
		}); err != nil {
			warnings = append(warnings, "your message was not sent: "+connectMessage(err))
		}
		dispCancel()
	}

	return emit(&localv1.MigrateSessionProgress{
		Phase:               localv1.MigrationPhase_MIGRATION_PHASE_COMPLETED,
		BytesTransferred:    bytesTotal,
		BytesTotal:          bytesTotal,
		NewSessionId:        newSessionID,
		SkippedIgnoredFiles: snap.SkippedIgnoredFiles,
		SkippedLargeFiles:   req.ExcludePaths,
		Warning:             strings.Join(warnings, "; "),
	})
}

// droppedRollbackPoints counts the source's checkpoints with files whose git data is not
// among keptRefs (refs/hermesh/checkpoints/<session>/<ordinal>): over the checkpoint
// budget, or holding a skipped file. ExportSessionRecords leaves those out, so the moved
// session has no rollback point for those turns.
func droppedRollbackPoints(checkpoints []*sessionv1.Checkpoint, keptRefs []string) int {
	kept := map[string]bool{}
	for _, ref := range keptRefs {
		kept[ref[strings.LastIndex(ref, "/")+1:]] = true
	}
	n := 0
	for _, c := range checkpoints {
		if c.GetGitTreeOid() != "" && !kept[strconv.FormatUint(uint64(c.GetRunOrdinal()), 10)] {
			n++
		}
	}
	return n
}

// pipeGitPack streams the source's git bundle into the target, chunk by chunk, through
// a bounded in-memory channel.
func pipeGitPack(
	ctx context.Context,
	srcEp, dstEp migrationEndpoint,
	migrationID, srcSessionID string,
	onProgress func(delta uint64),
) error {
	pCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	ch := make(chan *sessionv1.GitWireChunk, 4)
	var sendErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(ch)
		var lastEmit time.Time
		var pending uint64
		sendErr = srcEp.GitSendPack(pCtx, &sessionv1.GitSendPackRequest{
			MigrationId: migrationID,
			SessionId:   srcSessionID,
		}, func(chunk *sessionv1.GitWireChunk) error {
			chunk.MigrationId = migrationID
			select {
			case ch <- chunk:
			case <-pCtx.Done():
				return pCtx.Err()
			}
			pending += uint64(len(chunk.Data))
			if onProgress != nil && (time.Since(lastEmit) >= 120*time.Millisecond || pending >= 256<<10) {
				onProgress(pending)
				pending = 0
				lastEmit = time.Now()
			}
			return nil
		})
		if sendErr != nil {
			cancel()
		} else if onProgress != nil && pending > 0 {
			onProgress(pending)
		}
	}()

	_, recvErr := dstEp.GitReceivePack(pCtx, func() (*sessionv1.GitWireChunk, error) {
		select {
		case c, ok := <-ch:
			if !ok {
				if sendErr != nil {
					return nil, sendErr
				}
				return nil, io.EOF
			}
			return c, nil
		case <-pCtx.Done():
			return nil, pCtx.Err()
		}
	})
	if recvErr != nil {
		cancel()
	}
	wg.Wait()
	if recvErr != nil {
		return recvErr
	}
	return sendErr
}

// pipeSessionRecords streams ExportSessionRecords directly into CommitSessionMigration
// via a bounded in-memory channel (zero disk buffering on Owner).
func pipeSessionRecords(
	ctx context.Context,
	srcEp, dstEp migrationEndpoint,
	expReq *sessionv1.ExportSessionRecordsRequest,
	enrich func(*sessionv1.MigrationSessionEnvelope),
) (*sessionv1.CommitSessionMigrationResponse, error) {
	pCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	ch := make(chan *sessionv1.SessionRecordChunk, 4)
	var expErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(ch)
		expErr = srcEp.ExportSessionRecords(pCtx, expReq, func(chunk *sessionv1.SessionRecordChunk) error {
			if env := chunk.GetEnvelope(); env != nil && enrich != nil {
				enrich(env)
			}
			select {
			case ch <- chunk:
				return nil
			case <-pCtx.Done():
				return pCtx.Err()
			}
		})
		if expErr != nil {
			cancel()
		}
	}()

	res, commitErr := dstEp.CommitSessionMigration(pCtx, func() (*sessionv1.SessionRecordChunk, error) {
		select {
		case c, ok := <-ch:
			if !ok {
				if expErr != nil {
					return nil, expErr
				}
				return nil, io.EOF
			}
			return c, nil
		case <-pCtx.Done():
			return nil, pCtx.Err()
		}
	})
	if commitErr != nil {
		cancel()
	}
	wg.Wait()
	if commitErr != nil {
		return nil, commitErr
	}
	if expErr != nil {
		return nil, expErr
	}
	return res, nil
}

// SyncMigrationIgnoredFiles orchestrates on-demand syncing of git-ignored files
// (such as .env) from the migrated source session to the target session.
func (o *Owner) SyncMigrationIgnoredFiles(ctx context.Context, req *sessionv1.SyncMigrationIgnoredFilesRequest) (*sessionv1.SyncMigrationIgnoredFilesResponse, error) {
	if req == nil || strings.TrimSpace(req.SessionId) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("session_id is required"))
	}
	dstEng, dstMachineID, err := o.resolveMachineForSession(ctx, req.SessionId)
	if err != nil {
		return nil, err
	}
	var dstEp migrationEndpoint
	if dstEng != nil {
		dstEp = &localMigrationEndpoint{machineID: dstMachineID, eng: dstEng, p: o.ownerPrincipal()}
	} else {
		dstEp, _, err = o.migrationEndpointFor(ctx, dstMachineID)
		if err != nil {
			return nil, err
		}
	}

	defer holdTunnel(dstEp)()

	fromSessionID := strings.TrimSpace(req.FromSessionId)
	fromMachineID := strings.TrimSpace(req.FromMachineId)
	paths := req.Paths
	if fromSessionID == "" || fromMachineID == "" || len(paths) == 0 {
		proj, gErr := dstEp.GetSession(ctx, req.SessionId)
		if gErr != nil || proj == nil || proj.Session == nil {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("target session not found"))
		}
		if fromSessionID == "" {
			fromSessionID = proj.Session.GetLineage().GetMigratedFromSessionId()
		}
		if fromMachineID == "" {
			fromMachineID = proj.Session.GetLineage().GetMigratedFromMachineId()
		}
		if len(paths) == 0 {
			for i := len(proj.Items) - 1; i >= 0; i-- {
				if m := proj.Items[i].GetMigration(); m != nil && len(m.SkippedIgnoredFiles) > 0 {
					paths = m.SkippedIgnoredFiles
					break
				}
			}
		}
	}
	if fromSessionID == "" || fromMachineID == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("session has no migration source lineage"))
	}
	if len(paths) == 0 {
		return &sessionv1.SyncMigrationIgnoredFilesResponse{}, nil
	}

	srcEp, _, err := o.migrationEndpointFor(ctx, fromMachineID)
	if err != nil {
		return nil, err
	}
	defer holdTunnel(srcEp)()
	exported, err := srcEp.SyncMigrationIgnoredFiles(ctx, &sessionv1.SyncMigrationIgnoredFilesRequest{
		FromSessionId: fromSessionID,
		Paths:         paths,
	})
	if err != nil {
		return nil, err
	}
	wantPaths := make(map[string]bool, len(paths))
	for _, p := range paths {
		if norm := strings.TrimPrefix(path.Clean(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")), "./"); norm != "" && norm != "." {
			wantPaths[norm] = true
		}
	}
	filtered := make([]*sessionv1.SyncedIgnoredFile, 0, len(exported.Files))
	for _, f := range exported.Files {
		if f == nil {
			continue
		}
		norm := strings.TrimPrefix(path.Clean(strings.ReplaceAll(strings.TrimSpace(f.Path), "\\", "/")), "./")
		if !wantPaths[norm] {
			continue
		}
		filtered = append(filtered, f)
	}
	if len(filtered) == 0 {
		return &sessionv1.SyncMigrationIgnoredFilesResponse{}, nil
	}
	return dstEp.SyncMigrationIgnoredFiles(ctx, &sessionv1.SyncMigrationIgnoredFilesRequest{
		SessionId:     req.SessionId,
		FromMachineId: fromMachineID,
		FromSessionId: fromSessionID,
		Files:         filtered,
	})
}

// AbortSessionMigration reconciles or abandons a pending/stuck migration on a session.
// If the target environment is reachable and already committed the migration, it
// finalizes the source instead of unfreezing it and returns CommittedSessionId.
func (o *Owner) AbortSessionMigration(ctx context.Context, req *sessionv1.AbortSessionMigrationRequest) (*sessionv1.AbortSessionMigrationResponse, error) {
	if req == nil || (strings.TrimSpace(req.SessionId) == "" && strings.TrimSpace(req.MigrationId) == "") {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("session_id or migration_id is required"))
	}
	sessID := strings.TrimSpace(req.SessionId)
	migID := strings.TrimSpace(req.MigrationId)
	if sessID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("session_id is required"))
	}
	srcEng, srcMachineID, err := o.resolveMachineForSession(ctx, sessID)
	if err != nil {
		return nil, err
	}
	var srcEp migrationEndpoint
	if srcEng != nil {
		srcEp = &localMigrationEndpoint{machineID: srcMachineID, eng: srcEng, p: o.ownerPrincipal()}
	} else {
		srcEp, _, err = o.migrationEndpointFor(ctx, srcMachineID)
		if err != nil {
			return nil, err
		}
	}
	var dstMachineID string
	if proj, gErr := srcEp.GetSession(ctx, sessID); gErr == nil && proj != nil && proj.Session != nil {
		if migID == "" {
			migID = strings.TrimSpace(proj.Session.GetLineage().GetPendingMigrationId())
		}
		dstMachineID = strings.TrimSpace(proj.Session.GetLineage().GetPendingMigrationTargetMachineId())
	}
	if migID != "" {
		_, _ = o.CancelSessionMigration(ctx, &localv1.CancelSessionMigrationRequest{MigrationId: migID})
	}
	if migID != "" && dstMachineID != "" {
		if dstEp, _, dErr := o.migrationEndpointFor(ctx, dstMachineID); dErr == nil {
			abCtx, abCancel := context.WithTimeout(ctx, 5*time.Second)
			ab, abErr := dstEp.AbortSessionMigration(abCtx, &sessionv1.AbortSessionMigrationRequest{MigrationId: migID})
			abCancel()
			if abErr == nil && ab.GetCommittedSessionId() != "" {
				if err := o.movePublished(ctx, sessID, ab.GetCommittedSessionId(), dstMachineID); err != nil {
					return nil, err
				}
				if fErr := srcEp.FinalizeSessionMigration(ctx, &sessionv1.FinalizeSessionMigrationRequest{
					MigrationId:         migID,
					SessionId:           sessID,
					MigratedToSessionId: ab.GetCommittedSessionId(),
					MigratedToMachineId: dstMachineID,
				}); fErr != nil {
					return nil, fErr
				}
				o.migMu.Lock()
				delete(o.migUnknown, migID)
				o.migMu.Unlock()
				return &sessionv1.AbortSessionMigrationResponse{CommittedSessionId: ab.GetCommittedSessionId()}, nil
			}
		}
	}
	res, err := srcEp.AbortSessionMigration(ctx, &sessionv1.AbortSessionMigrationRequest{
		MigrationId: migID,
		SessionId:   sessID,
	})
	if err == nil && migID != "" {
		o.migMu.Lock()
		delete(o.migUnknown, migID)
		o.migMu.Unlock()
	}
	return res, err
}

// ---------------------------------------------------------------------------
// ownerSessionService migration RPC handlers

func (s *ownerSessionService) SyncMigrationIgnoredFiles(ctx context.Context, req *sessionv1.SyncMigrationIgnoredFilesRequest) (*sessionv1.SyncMigrationIgnoredFilesResponse, error) {
	return s.o().SyncMigrationIgnoredFiles(ctx, req)
}

func (s *ownerSessionService) PrepareMigrationSnapshot(context.Context, *sessionv1.PrepareMigrationSnapshotRequest) (*sessionv1.PrepareMigrationSnapshotResponse, error) {
	return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("use LocalService.MigrateSession"))
}

func (s *ownerSessionService) PrepareMigrationTarget(context.Context, *sessionv1.PrepareMigrationTargetRequest) (*sessionv1.PrepareMigrationTargetResponse, error) {
	return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("use LocalService.MigrateSession"))
}

func (s *ownerSessionService) GitSendPack(context.Context, *sessionv1.GitSendPackRequest, *connect.ServerStream[sessionv1.GitWireChunk]) error {
	return connect.NewError(connect.CodeFailedPrecondition, errors.New("use LocalService.MigrateSession"))
}

func (s *ownerSessionService) GitReceivePack(context.Context, *connect.ClientStream[sessionv1.GitWireChunk]) (*sessionv1.GitReceivePackResponse, error) {
	return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("use LocalService.MigrateSession"))
}

func (s *ownerSessionService) ExportSessionRecords(context.Context, *sessionv1.ExportSessionRecordsRequest, *connect.ServerStream[sessionv1.SessionRecordChunk]) error {
	return connect.NewError(connect.CodeFailedPrecondition, errors.New("use LocalService.MigrateSession"))
}

func (s *ownerSessionService) CommitSessionMigration(context.Context, *connect.ClientStream[sessionv1.SessionRecordChunk]) (*sessionv1.CommitSessionMigrationResponse, error) {
	return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("use LocalService.MigrateSession"))
}

func (s *ownerSessionService) FinalizeSessionMigration(context.Context, *sessionv1.FinalizeSessionMigrationRequest) (*sessionv1.FinalizeSessionMigrationResponse, error) {
	return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("use LocalService.MigrateSession"))
}

func (s *ownerSessionService) AbortSessionMigration(ctx context.Context, req *sessionv1.AbortSessionMigrationRequest) (*sessionv1.AbortSessionMigrationResponse, error) {
	return s.o().AbortSessionMigration(ctx, req)
}
