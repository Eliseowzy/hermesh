package kernel

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/runtime"
)

const (
	importWorkers      = 3   // conversations imported at once
	importJobDetailMax = 100 // a job's every conversation reported up to so many
	autoImportEvery    = 2 * time.Minute
)

// importJob imports many conversations in the background (docs/session-import.md §2.3).
type importJob struct {
	mu     sync.Mutex
	pb     *sessionv1.ImportJob
	cancel context.CancelFunc
}

type importTask struct {
	projectID string
	status    *sessionv1.ImportStatus
}

func (j *importJob) snapshot() *sessionv1.ImportJob {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := proto.Clone(j.pb).(*sessionv1.ImportJob)
	if out.Total > importJobDetailMax {
		out.Items = nil
		for _, it := range j.pb.Items {
			if it.State == sessionv1.ImportState_IMPORT_STATE_FAILED {
				out.Items = append(out.Items, proto.Clone(it).(*sessionv1.ImportStatus))
			}
		}
	}
	return out
}

// ImportSessions starts a job importing the conversations the request names, or every one not
// imported yet of the folders it names whole. Each folder must already be a project: the owner
// adds those that are not before asking. A machine runs one job at a time.
func (e *Engine) ImportSessions(ctx context.Context, p *Principal, req *sessionv1.ImportSessionsRequest) (*sessionv1.ImportSessionsResponse, error) {
	instCfg, imp, err := e.importer(p, req.InstanceId)
	if err != nil {
		return nil, err
	}
	defer e.lockCommand(req.CommandId)()
	e.imports.mu.Lock()
	running := e.imports.job != nil && e.imports.job.snapshot().Running
	e.imports.mu.Unlock()
	if running {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("an import is running on this machine"))
	}

	imported, err := e.importedSessions(instCfg)
	if err != nil {
		return nil, err
	}
	var l *nativeList
	titles := map[string]string{}
	seen := map[string]bool{}
	var tasks []importTask
	add := func(projectID, nativeID, title string) {
		if seen[nativeID] || imported.imported[nativeID] != "" || !imported.offered(nativeID) {
			return
		}
		seen[nativeID] = true
		tasks = append(tasks, importTask{projectID, &sessionv1.ImportStatus{NativeId: nativeID, Title: title, ProjectId: projectID, State: sessionv1.ImportState_IMPORT_STATE_WAITING}})
	}
	for _, it := range req.Items {
		if _, err := e.st.Workspace(it.ProjectId); err != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the folder %s is not a project: add it first", it.Folder))
		}
		if l == nil {
			if l, err = e.natives(ctx, instCfg, imp, req.Window); err != nil {
				return nil, err
			}
			for _, n := range l.all {
				titles[n.ID] = n.Title
			}
		}
		if it.WholeFolder {
			dir := realDir(it.Folder)
			for _, n := range l.all {
				if realDir(n.Cwd) == dir && !slices.Contains(it.ExceptNativeIds, n.ID) {
					add(it.ProjectId, n.ID, n.Title)
				}
			}
		}
		for _, id := range it.NativeIds {
			add(it.ProjectId, id, titles[id])
		}
	}
	if len(tasks) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("nothing to import"))
	}

	jobCtx, cancel := context.WithCancel(e.bgCtx)
	job := &importJob{cancel: cancel, pb: &sessionv1.ImportJob{
		JobId:      newID("imp"),
		InstanceId: instCfg.InstanceId,
		Total:      uint32(len(tasks)),
		Running:    true,
		StartedAt:  timestamppb.Now(),
	}}
	for _, t := range tasks {
		job.pb.Items = append(job.pb.Items, t.status)
	}
	e.imports.mu.Lock()
	e.imports.job = job
	e.imports.mu.Unlock()

	queue := make(chan importTask, len(tasks))
	for _, t := range tasks {
		queue <- t
	}
	close(queue)
	var workers sync.WaitGroup
	for range min(importWorkers, len(tasks)) {
		workers.Add(1)
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			defer workers.Done()
			for t := range queue {
				if jobCtx.Err() != nil {
					job.set(t.status, func(s *sessionv1.ImportStatus) { s.State = sessionv1.ImportState_IMPORT_STATE_STOPPED })
					continue
				}
				job.set(t.status, func(s *sessionv1.ImportStatus) { s.State = sessionv1.ImportState_IMPORT_STATE_RUNNING })
				// Begun, it is done: stopping leaves only those not started yet (docs/session-import.md §2.3).
				one, cancelOne := context.WithTimeout(e.bgCtx, importOneTimeout)
				sess, _, err := e.importNative(one, p, instCfg, imp, t.projectID, t.status.NativeId)
				cancelOne()
				job.finish(t.status, sess, err)
			}
		}()
	}
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		workers.Wait()
		cancel()
		job.mu.Lock()
		job.pb.Running = false
		job.mu.Unlock()
	}()
	return &sessionv1.ImportSessionsResponse{Job: job.snapshot()}, nil
}

func (j *importJob) set(s *sessionv1.ImportStatus, change func(*sessionv1.ImportStatus)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	change(s)
	if s.State == sessionv1.ImportState_IMPORT_STATE_STOPPED {
		j.pb.Stopped = true
	}
}

func (j *importJob) finish(s *sessionv1.ImportStatus, sess *sessionv1.Session, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err != nil {
		s.State = sessionv1.ImportState_IMPORT_STATE_FAILED
		s.Message = err.Error()
		var ce *connect.Error
		if errors.As(err, &ce) {
			s.Message = ce.Message()
		}
		s.Code = connect.CodeOf(err).String()
		j.pb.Failed++
		return
	}
	s.State = sessionv1.ImportState_IMPORT_STATE_DONE
	s.SessionId = sess.GetSessionId()
	j.pb.Done++
}

// latestJob is the job asked for, or the latest when jobID is empty.
func (e *Engine) latestJob(p *Principal, jobID string) (*importJob, error) {
	if p == nil || p.Actor.GetKind() != sessionv1.ActorKind_ACTOR_KIND_OWNER {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only the owner imports sessions"))
	}
	e.imports.mu.Lock()
	job := e.imports.job
	e.imports.mu.Unlock()
	if job == nil || (jobID != "" && job.snapshot().JobId != jobID) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such import"))
	}
	return job, nil
}

func (e *Engine) GetImportJob(_ context.Context, p *Principal, req *sessionv1.GetImportJobRequest) (*sessionv1.ImportJob, error) {
	job, err := e.latestJob(p, req.JobId)
	if err != nil {
		return nil, err
	}
	return job.snapshot(), nil
}

// StopImportJob stops a job: the conversations not started yet are left; those imported stay.
func (e *Engine) StopImportJob(_ context.Context, p *Principal, req *sessionv1.StopImportJobRequest) (*sessionv1.ImportJob, error) {
	job, err := e.latestJob(p, req.JobId)
	if err != nil {
		return nil, err
	}
	job.cancel()
	return job.snapshot(), nil
}

// SetAutoImport turns importing the agent's new conversations by itself on or off: those that
// start after it is turned on, in folders that are projects (docs/session-import.md §2.5).
func (e *Engine) SetAutoImport(_ context.Context, p *Principal, req *sessionv1.SetAutoImportRequest) (*sessionv1.SetAutoImportResponse, error) {
	instCfg, _, err := e.importer(p, req.InstanceId)
	if err != nil {
		return nil, err
	}
	since := time.Time{}
	if req.Enabled {
		since = time.Now()
	}
	_, err = e.st.Mutate(func(tx *store.Tx) error { return tx.SetAutoImport(instCfg.InstanceId, since) })
	return &sessionv1.SetAutoImportResponse{}, err
}

// autoImportLoop imports, every so often, the new conversations of the instances that import
// by themselves.
func (e *Engine) autoImportLoop() {
	defer e.wg.Done()
	every := e.cfg.AutoImportEvery
	if every <= 0 {
		every = autoImportEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-e.bgCtx.Done():
			return
		case <-t.C:
			e.autoImport(e.bgCtx)
		}
	}
}

func (e *Engine) autoImport(ctx context.Context) {
	autos, err := e.st.AutoImports()
	if err != nil || len(autos) == 0 {
		return
	}
	owner := OwnerPrincipal("auto-import", "Owner")
	for instanceID, since := range autos {
		instCfg, imp, err := e.importer(owner, instanceID)
		if err != nil {
			continue
		}
		listCtx, cancel := context.WithTimeout(ctx, importListTimeout)
		natives, _, err := imp.ListNativeSessions(listCtx, instCfg, runtime.NativeListOptions{Since: since, Max: importMaxListed})
		cancel()
		if err != nil {
			e.log.Warn("auto-import: listing failed", "instance", instanceID, "err", err)
			continue
		}
		projects, err := e.projectsByDir()
		if err != nil {
			return
		}
		imported, err := e.importedSessions(instCfg)
		if err != nil {
			return
		}
		for _, n := range natives {
			projectID := projects[realDir(n.Cwd)]
			if projectID == "" || imported.imported[n.ID] != "" || !imported.offered(n.ID) || n.CreatedAt.Before(since) {
				continue
			}
			one, cancelOne := context.WithTimeout(ctx, importOneTimeout)
			if _, _, err := e.importNative(one, owner, instCfg, imp, projectID, n.ID); err != nil && ctx.Err() == nil {
				e.log.Warn("auto-import failed", "instance", instanceID, "native", n.ID, "err", err)
			}
			cancelOne()
		}
	}
}
