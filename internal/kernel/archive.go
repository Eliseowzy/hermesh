package kernel

import (
	"context"
	"errors"
	"os"
	"sync"

	"connectrpc.com/connect"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
)

// ArchiveRelease is what became of an archived session's worktree.
type ArchiveRelease struct {
	Kept        bool
	Uncommitted uint32 // files not committed in it, in a checkpoint if it is gone
}

// record puts the outcome on sess, the cleanup done.
func (r ArchiveRelease) record(sess *sessionv1.Session) {
	if sess.WorkspaceStrategy == nil {
		sess.WorkspaceStrategy = &sessionv1.WorkspaceStrategy{}
	}
	s := sess.WorkspaceStrategy
	s.ArchiveCleanupPending = false
	s.ArchiveDeleteFiles = nil
	s.WorktreeKept = r.Kept
	s.ArchivedUncommittedFiles = r.Uncommitted
}

// CheckArchive is what archiving each session would take with its worktree. A session
// without one of its own has nothing to ask about; one that cannot be checked is left out.
func (e *Engine) CheckArchive(ctx context.Context, p *Principal, req *sessionv1.CheckArchiveRequest) (*sessionv1.CheckArchiveResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if err := denyPersonPrincipal(p); err != nil {
		return nil, err
	}
	checks := make([]*sessionv1.ArchiveCheck, len(req.SessionIds))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i, id := range req.SessionIds {
		sess, err := e.st.Session(id)
		if err != nil || !p.canStopSession(sess) {
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			c, err := e.checkArchive(ctx, sess)
			if err != nil {
				e.log.Info("archive check failed", "session", id, "err", err)
				return
			}
			checks[i] = c
		})
	}
	wg.Wait()
	res := &sessionv1.CheckArchiveResponse{}
	for _, c := range checks {
		if c != nil {
			res.Checks = append(res.Checks, c)
		}
	}
	return res, nil
}

func (e *Engine) checkArchive(ctx context.Context, sess *sessionv1.Session) (*sessionv1.ArchiveCheck, error) {
	var repoPath string
	if ws, err := e.st.Workspace(sess.ProjectId); err == nil {
		repoPath = ws.Path
	}
	path, ok := e.sessionWorktreeDir(sess, repoPath)
	if !ok || !ownsWorktree(sess, path) || len(e.WorktreeUsers(path, sess.SessionId)) > 0 || e.cfg.CheckArchive == nil {
		return &sessionv1.ArchiveCheck{SessionId: sess.SessionId}, nil
	}
	return e.cfg.CheckArchive(ctx, sess)
}

// SaveWorktreeLocked puts the files in a session's worktree at root in a checkpoint, unless
// its last one has them already: the worktree is about to be removed, and the last checkpoint
// is what restores it. It is of the last turn, with no run of its own: what that turn changed
// stays as it was. The caller holds the session's lock.
func (e *Engine) SaveWorktreeLocked(ctx context.Context, sess *sessionv1.Session, root string) error {
	ckpts, err := e.st.Checkpoints(sess.SessionId)
	if err != nil {
		return err
	}
	var last *sessionv1.Checkpoint
	if len(ckpts) > 0 {
		last = ckpts[len(ckpts)-1]
	}
	cp := &sessionv1.Checkpoint{CheckpointId: newID("ckpt"), SessionId: sess.SessionId, RunOrdinal: last.GetRunOrdinal()}
	changed := false
	save := func(dir, prev string) (tree, head string, err error) {
		tree, head, err = e.vcs.SaveWorkingTree(ctx, dir, sess.SessionId, cp.RunOrdinal, prev)
		changed = changed || tree != prev
		return tree, head, err
	}
	if !IsGroupSession(sess) {
		if cp.GitTreeOid, cp.HeadOid, err = save(root, last.GetGitTreeOid()); err != nil {
			return err
		}
	} else {
		members, err := e.GroupMembers(sess)
		if err != nil {
			return err
		}
		for _, m := range members {
			prev := MemberCheckpointOf(last, m.ProjectID)
			if _, err := os.Lstat(m.Dir); os.IsNotExist(err) {
				if prev != nil {
					cp.Members = append(cp.Members, prev)
				}
				continue
			}
			tree, head, err := save(m.Dir, prev.GetGitTreeOid())
			if err != nil {
				return err
			}
			cp.Members = append(cp.Members, &sessionv1.MemberCheckpoint{ProjectId: m.ProjectID, GitTreeOid: tree, HeadOid: head})
		}
	}
	if !changed {
		return nil
	}
	_, err = e.st.Mutate(func(tx *store.Tx) error { return tx.PutCheckpoint(cp) })
	return err
}
