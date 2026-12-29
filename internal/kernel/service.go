package kernel

import (
	"context"
	"errors"
	"io"

	"connectrpc.com/connect"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/session/v1/sessionv1connect"
	"github.com/hermeshai/hermesh/internal/kernel/store"
)

// Service adapts Engine to sessionv1connect.SessionServiceHandler.
type Service struct {
	engine    *Engine
	principal func(context.Context) *Principal
}

var _ sessionv1connect.SessionServiceHandler = (*Service)(nil)

func NewService(engine *Engine, principal func(context.Context) *Principal) *Service {
	return &Service{engine: engine, principal: principal}
}

func (s *Service) ListProviders(ctx context.Context, req *sessionv1.ListProvidersRequest) (*sessionv1.ListProvidersResponse, error) {
	return s.engine.ListProviders(ctx, s.principal(ctx), req.ProjectId, req.Refresh)
}

func (s *Service) UpsertProviderInstance(ctx context.Context, req *sessionv1.UpsertProviderInstanceRequest) (*sessionv1.UpsertProviderInstanceResponse, error) {
	inst, err := s.engine.UpsertProviderInstance(ctx, s.principal(ctx), req.Config)
	if err != nil {
		return nil, err
	}
	return &sessionv1.UpsertProviderInstanceResponse{Provider: inst}, nil
}

func (s *Service) RemoveProviderInstance(ctx context.Context, req *sessionv1.RemoveProviderInstanceRequest) (*sessionv1.RemoveProviderInstanceResponse, error) {
	return &sessionv1.RemoveProviderInstanceResponse{}, s.engine.RemoveProviderInstance(ctx, s.principal(ctx), req.InstanceId)
}

func (s *Service) StartSession(ctx context.Context, req *sessionv1.StartSessionRequest) (*sessionv1.StartSessionResponse, error) {
	return s.engine.StartSession(ctx, s.principal(ctx), req)
}

func (s *Service) GetSession(ctx context.Context, req *sessionv1.GetSessionRequest) (*sessionv1.GetSessionResponse, error) {
	proj, err := s.engine.GetSession(ctx, s.principal(ctx), req.SessionId)
	if err != nil {
		return nil, err
	}
	var hasEarlier bool
	if req.GetItemLimit() > 0 {
		proj, hasEarlier = PaginateProjection(proj, req.GetItemLimit(), req.GetBeforeItemSeq())
	} else {
		hasEarlier = proj.GetHasEarlierItems()
	}
	if req.GetCompact() {
		proj = CompactProjection(proj)
	}
	return &sessionv1.GetSessionResponse{Projection: proj, HasEarlierItems: hasEarlier}, nil
}

func (s *Service) ListSessions(ctx context.Context, req *sessionv1.ListSessionsRequest) (*sessionv1.ListSessionsResponse, error) {
	return s.engine.ListSessions(ctx, s.principal(ctx), req)
}

func (s *Service) SearchSessions(ctx context.Context, req *sessionv1.SearchSessionsRequest) (*sessionv1.SearchSessionsResponse, error) {
	return s.engine.SearchSessions(ctx, s.principal(ctx), req)
}

func (s *Service) WatchSessions(ctx context.Context, req *sessionv1.WatchSessionsRequest, stream *connect.ServerStream[sessionv1.WatchSessionsResponse]) error {
	return s.engine.WatchSessions(ctx, s.principal(ctx), req.IncludeArchived, stream.Send)
}

func (s *Service) SubscribeSession(ctx context.Context, req *sessionv1.SubscribeSessionRequest, stream *connect.ServerStream[sessionv1.SessionEvent]) error {
	return s.engine.SubscribeSession(ctx, s.principal(ctx), req.SessionId, req.AfterSeq, stream.Send)
}

func (s *Service) DispatchMessage(ctx context.Context, req *sessionv1.DispatchMessageRequest) (*sessionv1.DispatchMessageResponse, error) {
	return s.engine.DispatchMessage(ctx, s.principal(ctx), req)
}

func (s *Service) DeliverMessage(ctx context.Context, req *sessionv1.DeliverMessageRequest) (*sessionv1.DeliverMessageResponse, error) {
	return s.engine.DeliverMessage(ctx, s.principal(ctx), req)
}

func (s *Service) InterruptSession(ctx context.Context, req *sessionv1.InterruptSessionRequest) (*sessionv1.InterruptSessionResponse, error) {
	return s.engine.InterruptSession(ctx, s.principal(ctx), req)
}

func (s *Service) StopBackgroundTask(ctx context.Context, req *sessionv1.StopBackgroundTaskRequest) (*sessionv1.StopBackgroundTaskResponse, error) {
	return s.engine.StopBackgroundTask(ctx, s.principal(ctx), req)
}

func (s *Service) ManageQueue(ctx context.Context, req *sessionv1.ManageQueueRequest) (*sessionv1.ManageQueueResponse, error) {
	return s.engine.ManageQueue(ctx, s.principal(ctx), req)
}

func (s *Service) UpdateProposal(ctx context.Context, req *sessionv1.UpdateProposalRequest) (*sessionv1.UpdateProposalResponse, error) {
	return s.engine.UpdateProposal(ctx, s.principal(ctx), req)
}

func (s *Service) ResolveProposal(ctx context.Context, req *sessionv1.ResolveProposalRequest) (*sessionv1.ResolveProposalResponse, error) {
	return s.engine.ResolveProposal(ctx, s.principal(ctx), req)
}

func (s *Service) UpdateSession(ctx context.Context, req *sessionv1.UpdateSessionRequest) (*sessionv1.UpdateSessionResponse, error) {
	return s.engine.UpdateSession(ctx, s.principal(ctx), req)
}

func (s *Service) MarkSessionsSeen(ctx context.Context, req *sessionv1.MarkSessionsSeenRequest) (*sessionv1.MarkSessionsSeenResponse, error) {
	return s.engine.MarkSessionsSeen(ctx, s.principal(ctx), req)
}

func (s *Service) RespondRuntimeRequest(ctx context.Context, req *sessionv1.RespondRuntimeRequestRequest) (*sessionv1.RespondRuntimeRequestResponse, error) {
	return s.engine.RespondRuntimeRequest(ctx, s.principal(ctx), req)
}

func (s *Service) ListCheckpoints(ctx context.Context, req *sessionv1.ListCheckpointsRequest) (*sessionv1.ListCheckpointsResponse, error) {
	list, err := s.engine.ListCheckpoints(ctx, s.principal(ctx), req.SessionId)
	if err != nil {
		return nil, err
	}
	return &sessionv1.ListCheckpointsResponse{Checkpoints: list}, nil
}

func (s *Service) RollbackCheckpoint(ctx context.Context, req *sessionv1.RollbackCheckpointRequest) (*sessionv1.RollbackCheckpointResponse, error) {
	return s.engine.RollbackCheckpoint(ctx, s.principal(ctx), req)
}

func (s *Service) GetDiff(ctx context.Context, req *sessionv1.GetDiffRequest) (*sessionv1.GetDiffResponse, error) {
	return s.engine.GetDiff(ctx, s.principal(ctx), req)
}

func (s *Service) ResolveFiles(ctx context.Context, req *sessionv1.ResolveFilesRequest) (*sessionv1.ResolveFilesResponse, error) {
	return s.engine.ResolveFiles(ctx, s.principal(ctx), req)
}

func (s *Service) ListFiles(ctx context.Context, req *sessionv1.ListFilesRequest) (*sessionv1.ListFilesResponse, error) {
	return s.engine.ListFiles(ctx, s.principal(ctx), req)
}

func (s *Service) ReadFile(ctx context.Context, req *sessionv1.ReadFileRequest) (*sessionv1.ReadFileResponse, error) {
	return s.engine.ReadFile(ctx, s.principal(ctx), req)
}

func (s *Service) ReadFileBytes(ctx context.Context, req *sessionv1.ReadFileBytesRequest) (*sessionv1.ReadFileBytesResponse, error) {
	return s.engine.ReadFileBytes(ctx, s.principal(ctx), req)
}

func (s *Service) RunCommand(ctx context.Context, req *sessionv1.RunCommandRequest, stream *connect.ServerStream[sessionv1.RunCommandEvent]) error {
	return s.engine.RunCommand(ctx, s.principal(ctx), req, stream.Send)
}

func (s *Service) RefreshGitStatus(ctx context.Context, req *sessionv1.RefreshGitStatusRequest) (*sessionv1.RefreshGitStatusResponse, error) {
	return s.engine.RefreshGitStatusWithOptions(ctx, s.principal(ctx), req)
}

func (s *Service) CheckArchive(ctx context.Context, req *sessionv1.CheckArchiveRequest) (*sessionv1.CheckArchiveResponse, error) {
	return s.engine.CheckArchive(ctx, s.principal(ctx), req)
}

func (s *Service) ResolvePullRequests(ctx context.Context, req *sessionv1.ResolvePullRequestsRequest) (*sessionv1.ResolvePullRequestsResponse, error) {
	return s.engine.ResolvePullRequests(ctx, s.principal(ctx), req)
}

func (s *Service) OpenSideChat(ctx context.Context, req *sessionv1.OpenSideChatRequest) (*sessionv1.OpenSideChatResponse, error) {
	return s.engine.OpenSideChat(ctx, s.principal(ctx), req)
}

func (s *Service) ForkSession(ctx context.Context, req *sessionv1.ForkSessionRequest) (*sessionv1.ForkSessionResponse, error) {
	return s.engine.ForkSession(ctx, s.principal(ctx), req)
}

func (s *Service) ListImportableSessions(ctx context.Context, req *sessionv1.ListImportableSessionsRequest) (*sessionv1.ListImportableSessionsResponse, error) {
	return s.engine.ListImportableSessions(ctx, s.principal(ctx), req)
}

func (s *Service) ImportSession(ctx context.Context, req *sessionv1.ImportSessionRequest) (*sessionv1.ImportSessionResponse, error) {
	return s.engine.ImportSession(ctx, s.principal(ctx), req)
}

func (s *Service) ImportSessions(ctx context.Context, req *sessionv1.ImportSessionsRequest) (*sessionv1.ImportSessionsResponse, error) {
	return s.engine.ImportSessions(ctx, s.principal(ctx), req)
}

func (s *Service) GetImportJob(ctx context.Context, req *sessionv1.GetImportJobRequest) (*sessionv1.ImportJob, error) {
	return s.engine.GetImportJob(ctx, s.principal(ctx), req)
}

func (s *Service) StopImportJob(ctx context.Context, req *sessionv1.StopImportJobRequest) (*sessionv1.ImportJob, error) {
	return s.engine.StopImportJob(ctx, s.principal(ctx), req)
}

func (s *Service) SetAutoImport(ctx context.Context, req *sessionv1.SetAutoImportRequest) (*sessionv1.SetAutoImportResponse, error) {
	return s.engine.SetAutoImport(ctx, s.principal(ctx), req)
}

func (s *Service) DeleteSession(ctx context.Context, req *sessionv1.DeleteSessionRequest) (*sessionv1.DeleteSessionResponse, error) {
	return &sessionv1.DeleteSessionResponse{}, s.engine.DeleteSession(ctx, s.principal(ctx), req.SessionId)
}

func (s *Service) UploadBlob(ctx context.Context, req *sessionv1.UploadBlobRequest) (*sessionv1.UploadBlobResponse, error) {
	if s.principal != nil && s.principal(ctx) == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if len(req.Data) > 64<<20 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("attachment exceeds 64 MiB limit"))
	}
	var p *Principal
	if s.principal != nil {
		p = s.principal(ctx)
	}
	done, err := s.engine.personUpload(p, len(req.Data))
	if err != nil {
		return nil, err
	}
	ref, err := s.engine.Store().PutBlob(req.Name, req.MimeType, req.Data)
	done(ref.GetBlobSha256(), err)
	if err != nil {
		return nil, err
	}
	return &sessionv1.UploadBlobResponse{Attachment: ref}, nil
}

func (s *Service) DownloadBlob(ctx context.Context, req *sessionv1.DownloadBlobRequest) (*sessionv1.DownloadBlobResponse, error) {
	var p *Principal
	if s.principal != nil {
		p = s.principal(ctx)
		if p == nil {
			return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
		}
	}
	if _, _, _, ok := ParseTurnItemBlobKey(req.BlobSha256); ok {
		data, name, mime, err := s.engine.ReadTurnItemBlob(ctx, p, req.BlobSha256)
		if err != nil {
			return nil, err
		}
		return &sessionv1.DownloadBlobResponse{Data: data, Name: name, MimeType: mime, SizeBytes: uint64(len(data))}, nil
	}
	if p != nil && !s.engine.canReadBlob(p, req.BlobSha256) {
		// As for content that is not there: no telling what the machine holds.
		return nil, connect.NewError(connect.CodeNotFound, errors.New("blob not found"))
	}
	data, name, mime, err := s.engine.Store().GetBlob(req.BlobSha256)
	if errors.Is(err, store.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("blob not found"))
	}
	if err != nil {
		return nil, err
	}
	return &sessionv1.DownloadBlobResponse{Data: data, Name: name, MimeType: mime, SizeBytes: uint64(len(data))}, nil
}

func (s *Service) ListOutbox(ctx context.Context, _ *sessionv1.ListOutboxRequest) (*sessionv1.ListOutboxResponse, error) {
	if s.principal != nil {
		if err := denyPersonPrincipal(s.principal(ctx)); err != nil {
			return nil, err
		}
	}
	return &sessionv1.ListOutboxResponse{}, nil
}

func (s *Service) PrepareMigrationSnapshot(ctx context.Context, req *sessionv1.PrepareMigrationSnapshotRequest) (*sessionv1.PrepareMigrationSnapshotResponse, error) {
	return s.engine.PrepareMigrationSnapshot(ctx, s.principal(ctx), req)
}

func (s *Service) PrepareMigrationTarget(ctx context.Context, req *sessionv1.PrepareMigrationTargetRequest) (*sessionv1.PrepareMigrationTargetResponse, error) {
	return s.engine.PrepareMigrationTarget(ctx, s.principal(ctx), req)
}

func (s *Service) GitSendPack(ctx context.Context, req *sessionv1.GitSendPackRequest, stream *connect.ServerStream[sessionv1.GitWireChunk]) error {
	return s.engine.GitSendPack(ctx, s.principal(ctx), req, stream.Send)
}

func (s *Service) GitReceivePack(ctx context.Context, stream *connect.ClientStream[sessionv1.GitWireChunk]) (*sessionv1.GitReceivePackResponse, error) {
	return s.engine.GitReceivePack(ctx, s.principal(ctx), func() (*sessionv1.GitWireChunk, error) {
		if !stream.Receive() {
			if err := stream.Err(); err != nil {
				return nil, err
			}
			return nil, io.EOF
		}
		return stream.Msg(), nil
	})
}

func (s *Service) ExportSessionRecords(ctx context.Context, req *sessionv1.ExportSessionRecordsRequest, stream *connect.ServerStream[sessionv1.SessionRecordChunk]) error {
	return s.engine.ExportSessionRecords(ctx, s.principal(ctx), req, stream.Send)
}

func (s *Service) ExportPublishedSession(ctx context.Context, req *sessionv1.ExportPublishedSessionRequest, stream *connect.ServerStream[sessionv1.ExportPublishedSessionResponse]) error {
	return s.engine.ExportPublishedSession(ctx, s.principal(ctx), req, stream.Send)
}

func (s *Service) CommitSessionMigration(ctx context.Context, stream *connect.ClientStream[sessionv1.SessionRecordChunk]) (*sessionv1.CommitSessionMigrationResponse, error) {
	return s.engine.CommitSessionMigration(ctx, s.principal(ctx), func() (*sessionv1.SessionRecordChunk, error) {
		if !stream.Receive() {
			if err := stream.Err(); err != nil {
				return nil, err
			}
			return nil, io.EOF
		}
		return stream.Msg(), nil
	})
}

func (s *Service) FinalizeSessionMigration(ctx context.Context, req *sessionv1.FinalizeSessionMigrationRequest) (*sessionv1.FinalizeSessionMigrationResponse, error) {
	return s.engine.FinalizeSessionMigration(ctx, s.principal(ctx), req)
}

func (s *Service) AbortSessionMigration(ctx context.Context, req *sessionv1.AbortSessionMigrationRequest) (*sessionv1.AbortSessionMigrationResponse, error) {
	return s.engine.AbortSessionMigration(ctx, s.principal(ctx), req)
}

func (s *Service) SyncMigrationIgnoredFiles(ctx context.Context, req *sessionv1.SyncMigrationIgnoredFilesRequest) (*sessionv1.SyncMigrationIgnoredFilesResponse, error) {
	return s.engine.SyncMigrationIgnoredFiles(ctx, s.principal(ctx), req)
}

func (s *Service) SyncOfficeFile(ctx context.Context, req *sessionv1.SyncOfficeFileRequest) (*sessionv1.SyncOfficeFileResponse, error) {
	return s.engine.SyncOfficeFile(ctx, s.principal(ctx), req)
}
