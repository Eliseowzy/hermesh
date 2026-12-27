package kernel

// A project group's sessions (docs/project-groups.md §4.3): one folder, the session's
// workspace, holding a worktree of each member side by side, all on the session's branch.
// The agent works in the folder; checkpoints, changes and Git status are each member's.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/kernel/vcs"
	"github.com/hermeshai/hermesh/internal/runtime"
)

// GroupMember is one member of a project group's session.
type GroupMember struct {
	ProjectID string
	// The member project's folder: its repository's main checkout.
	Repo string
	// Its worktree in the session's workspace, and that folder relative to the workspace.
	Dir, Mount string
	// What its worktree started from, and whether that is its own default because the
	// session's base ref is not in it.
	BaseRef      string
	BaseFellBack bool
}

// IsGroupSession: the session is a project group's.
func IsGroupSession(sess *sessionv1.Session) bool {
	return len(sess.GetWorkspaceStrategy().GetMembers()) > 0
}

// inPlaceGroup: a group session that works in the group's root folder, in its projects' own
// checkouts (docs/project-groups.md §4.7).
func inPlaceGroup(sess *sessionv1.Session) bool {
	return IsGroupSession(sess) && sess.GetWorkspaceStrategy().GetMode() == identityv1.Workspace_WORKSPACE_IN_PLACE
}

// memberMount is where a member goes in a group session's workspace: its path in the group's
// root folder; without one, or for a member moved out of it, its folder's name, or its
// project's when that is taken.
func memberMount(root, repo, id string, taken map[string]bool) string {
	mount := ""
	if root != "" {
		if rel, err := filepath.Rel(realDir(root), realDir(repo)); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			mount = filepath.ToSlash(rel)
		}
	}
	if mount == "" || taken[mount] {
		mount = filepath.Base(repo)
	}
	if taken[mount] {
		mount = id
	}
	taken[mount] = true
	return mount
}

// planGroup names a new session's members in a project group and where each goes in its
// workspace (memberMount).
func (e *Engine) planGroup(ctx context.Context, groupID, root string, members []string) ([]*sessionv1.MemberWorktree, string, error) {
	var out []*sessionv1.MemberWorktree
	first := ""
	taken := map[string]bool{}
	for _, id := range members {
		ws, err := e.st.Workspace(id)
		if err != nil || !vcs.IsGitRepo(ctx, ws.Path) {
			return nil, "", connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("project %q of the project group %q is not a Git repository on this machine now", id, groupID))
		}
		if first == "" {
			first = ws.Path
		}
		out = append(out, &sessionv1.MemberWorktree{ProjectId: id, Mount: memberMount(root, ws.Path, id, taken)})
	}
	return out, first, nil
}

// groupRoot is the root folder of a group session's project group, "" without one.
func (e *Engine) groupRoot(sess *sessionv1.Session) string {
	if ws, err := e.st.Workspace(sess.ProjectId); err == nil {
		return ws.Path
	}
	return ""
}

// groupWorkspaceDir is where a group session's workspace is: the group's root folder when it
// works in place; else as recorded, else where it is made, on the disk of the group's root
// folder or, without one, of its first member (vcs.WorktreePathForRepo).
func (e *Engine) groupWorkspaceDir(sess *sessionv1.Session) string {
	if inPlaceGroup(sess) {
		return e.groupRoot(sess)
	}
	if wt := sess.GetWorkspaceStrategy().GetWorktreePath(); wt != "" {
		return wt
	}
	anchor := e.groupRoot(sess)
	if ms := sess.GetWorkspaceStrategy().GetMembers(); anchor == "" && len(ms) > 0 {
		if ws, err := e.st.Workspace(ms[0].ProjectId); err == nil {
			anchor = ws.Path
		}
	}
	return e.vcs.WorktreePathForRepo(anchor, sess.SessionId)
}

// GroupMembers is a group session's members, each with its repository and its worktree; in
// place, its worktree is its repository's own checkout.
func (e *Engine) GroupMembers(sess *sessionv1.Session) ([]GroupMember, error) {
	root := e.groupWorkspaceDir(sess)
	inPlace := inPlaceGroup(sess)
	var out []GroupMember
	for _, m := range sess.GetWorkspaceStrategy().GetMembers() {
		ws, err := e.st.Workspace(m.ProjectId)
		if err != nil {
			return nil, fmt.Errorf("project %q of this session's project group is no longer on this machine", m.ProjectId)
		}
		dir := filepath.Join(root, filepath.FromSlash(m.Mount))
		if inPlace {
			dir = ws.Path
		}
		out = append(out, GroupMember{
			ProjectID: m.ProjectId, Repo: ws.Path, Mount: m.Mount, Dir: dir,
			BaseRef: m.BaseRef, BaseFellBack: m.BaseFellBack,
		})
	}
	return out, nil
}

// groupStrategy sets a new group session's strategy: its members (those asked for, else the
// group's not off by default), in worktrees on one branch, named here, from the base ref
// asked for, each member's own default when empty; or in place in the group's root folder.
func (e *Engine) groupStrategy(ctx context.Context, projectID string, ws store.WorkspaceRow, req *sessionv1.WorkspaceStrategy, want []string) (*sessionv1.WorkspaceStrategy, string, error) {
	ids, err := groupMembersAsked(projectID, ws, want)
	if err != nil {
		return nil, "", err
	}
	inPlace := req.GetMode() == identityv1.Workspace_WORKSPACE_IN_PLACE
	if inPlace {
		switch {
		case ws.Path == "":
			return nil, "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("project group %q has no root folder, so its sessions work in worktrees of its projects; start it with workspace worktree, or in one of its projects in place", projectID))
		case req.GetBaseRef() != "" || req.GetBranch() != "":
			return nil, "", connect.NewError(connect.CodeInvalidArgument, errors.New("an in-place session of a project group works on each project's own branch: it takes no base_ref or branch"))
		}
	}
	members, first, err := e.planGroup(ctx, projectID, ws.Path, ids)
	if err != nil {
		return nil, "", err
	}
	if inPlace {
		return &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE, Members: members}, ws.Path, nil
	}
	if ws.Path != "" {
		first = ws.Path
	}
	s := &sessionv1.WorkspaceStrategy{
		Mode:       identityv1.Workspace_WORKSPACE_WORKTREE,
		BaseRef:    req.GetBaseRef(),
		Branch:     req.GetBranch(),
		FromRemote: req.GetFromRemote(),
		Members:    members,
	}
	return s, first, nil
}

// groupMembersAsked is which of a group's projects a new session takes: those asked for, in
// the group's order, else those not off by default (docs/project-groups.md §4.3.5).
func groupMembersAsked(projectID string, ws store.WorkspaceRow, want []string) ([]string, error) {
	if len(want) == 0 {
		var ids []string
		for _, m := range ws.Members {
			if !slices.Contains(ws.MembersOff, m) {
				ids = append(ids, m)
			}
		}
		if len(ids) == 0 {
			ids = ws.Members
		}
		return ids, nil
	}
	for _, id := range want {
		if !slices.Contains(ws.Members, id) {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("project %q is not in the project group %q (its projects: %s)", id, projectID, strings.Join(ws.Members, ", ")))
		}
	}
	var ids []string
	for _, m := range ws.Members {
		if slices.Contains(want, m) {
			ids = append(ids, m)
		}
	}
	return ids, nil
}

// groupBase is where a member's worktree starts: the session's base ref when the member has
// it (fetched first when asked, or when it is only on a remote), else the member's own.
func (e *Engine) groupBase(ctx context.Context, strat *sessionv1.WorkspaceStrategy, m GroupMember, memberDefault string) (string, bool, error) {
	resolve := func(ref string) (string, bool) {
		if strat.GetFromRemote() && ref != "HEAD" && !strings.HasPrefix(ref, "origin/") {
			if fetched, err := e.vcs.FetchBase(ctx, m.Repo, ref); err == nil {
				return fetched, true
			}
			return "", false
		}
		if vcs.IsCommit(ctx, m.Repo, ref) {
			return ref, true
		}
		if local, _, err := e.vcs.FetchRef(ctx, m.Repo, ref); err == nil {
			return local, true
		}
		return "", false
	}
	if want := strat.GetBaseRef(); want != "" {
		if base, ok := resolve(want); ok {
			return base, false, nil
		}
	}
	// Its own default: the project's base ref, HEAD being the branch checked out now (as for a
	// project's own session), named so that the session says where it started.
	def := cmp.Or(memberDefault, "HEAD")
	if def == "HEAD" {
		def = cmp.Or(vcs.CurrentBranch(ctx, m.Repo), "HEAD")
	}
	if base, ok := resolve(def); ok {
		return base, strat.GetBaseRef() != "", nil
	}
	// A branch of its own only, not on the remote: from where it is here.
	if strat.GetFromRemote() && vcs.IsCommit(ctx, m.Repo, def) {
		return def, strat.GetBaseRef() != "", nil
	}
	return "", false, runtime.Fail(sessionv1.FailureKind_FAILURE_KIND_BASE_REF_UNAVAILABLE,
		fmt.Sprintf("Cannot create the worktree of %q: neither %q nor its own base ref %q resolves to a commit in %q.", m.ProjectID, strat.GetBaseRef(), def, m.Repo))
}

// prepareGroup makes a group session's workspace at its first turn: each member's start
// worked out and written down first, then its worktrees made one by one. If one fails, the
// ones made here and the branches made here are removed, and the failure names the member.
func (e *Engine) prepareGroup(ctx context.Context, sess *sessionv1.Session, step *sessionv1.WorkspaceStep, put func(string), fail func(error) (string, bool, error)) (string, bool, error) {
	strat := sess.GetWorkspaceStrategy()
	members, err := e.GroupMembers(sess)
	if err != nil {
		return fail(err)
	}
	root := e.groupWorkspaceDir(sess)
	if inPlaceGroup(sess) {
		// In the root folder, each project on its own branch as it is (§4.7).
		step.Action, step.Path = sessionv1.WorkspaceAction_WORKSPACE_ACTION_KEEP, root
		for _, m := range members {
			step.Members = append(step.Members, &sessionv1.MemberWorktree{ProjectId: m.ProjectID, Mount: m.Mount, BaseRef: vcs.CurrentBranch(ctx, m.Repo)})
		}
		if st, err := os.Stat(root); err != nil || !st.IsDir() {
			return fail(fmt.Errorf("the project group's root folder %s is not there", root))
		}
		put("completed")
		return root, false, nil
	}
	branch := cmp.Or(strat.GetBranch(), "hermesh/"+sess.SessionId)
	// The base asked for, which members without it don't start from (their own BaseRef says where they do).
	step.Action, step.Branch, step.Path, step.BaseRef = sessionv1.WorkspaceAction_WORKSPACE_ACTION_CREATE, branch, root, strat.GetBaseRef()
	put("running")

	plan := make([]*sessionv1.MemberWorktree, len(members))
	for i := range members {
		def := ""
		if ws, err := e.st.Workspace(members[i].ProjectID); err == nil {
			def = ws.DefaultBaseRef
		}
		base, fell, err := e.groupBase(ctx, strat, members[i], def)
		if err != nil {
			return fail(err)
		}
		members[i].BaseRef, members[i].BaseFellBack = base, fell
		plan[i] = &sessionv1.MemberWorktree{ProjectId: members[i].ProjectID, Mount: members[i].Mount, BaseRef: base, BaseFellBack: fell}
	}
	step.Members = plan
	if err := e.recordGroupWorkspace(sess.SessionId, root, branch, plan); err != nil {
		return fail(err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return fail(err)
	}
	type made struct {
		m         GroupMember
		newBranch bool
	}
	var done []made
	for _, m := range members {
		hadBranch := vcs.HasLocalBranch(ctx, m.Repo, branch)
		if _, _, _, err := e.vcs.PrepareWorktreeAt(ctx, m.Repo, m.Dir, sess.SessionId, m.BaseRef, branch); err != nil {
			bg := context.WithoutCancel(ctx)
			for _, d := range done {
				_ = e.vcs.RemoveWorktree(bg, d.m.Repo, d.m.Dir)
				if d.newBranch {
					_ = e.vcs.DeleteBranch(bg, d.m.Repo, branch)
				}
			}
			_ = os.RemoveAll(root) // made here: what is left are copies and folders
			return fail(fmt.Errorf("%s: %w", m.ProjectID, err))
		}
		done = append(done, made{m, !hadBranch})
	}
	if err := e.copyGroupLooseFiles(sess, root); err != nil {
		e.log.Warn("copy the root folder's files", "session", sess.SessionId, "err", err)
	}
	put("completed")
	return root, true, nil
}

// copyGroupLooseFiles copies the group's root folder's loose files into the session's
// workspace at ws, when the group has a root folder.
func (e *Engine) copyGroupLooseFiles(sess *sessionv1.Session, ws string) error {
	gw, err := e.st.Workspace(sess.ProjectId)
	if err != nil || gw.Path == "" {
		return nil
	}
	var mounts []string
	for _, m := range sess.GetWorkspaceStrategy().GetMembers() {
		mounts = append(mounts, m.Mount)
	}
	all := slices.Clone(mounts)
	taken := map[string]bool{}
	for _, id := range gw.Members {
		if mw, err := e.st.Workspace(id); err == nil {
			all = append(all, memberMount(gw.Path, mw.Path, id, taken))
		}
	}
	return e.copyLooseFiles(sess.SessionId, gw.Path, ws, mounts, all)
}

// recordGroupWorkspace writes down a group session's workspace, branch and members.
func (e *Engine) recordGroupWorkspace(sessionID, root, branch string, members []*sessionv1.MemberWorktree) error {
	_, err := e.st.Mutate(func(tx *store.Tx) error {
		sNow, err := tx.GetSession(sessionID)
		if err != nil {
			return err
		}
		if sNow.WorkspaceStrategy == nil {
			sNow.WorkspaceStrategy = &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE}
		}
		sNow.WorkspaceStrategy.WorktreePath = root
		sNow.WorkspaceStrategy.Branch = branch
		sNow.WorkspaceStrategy.Members = cloneMembers(members)
		return putSessionSynced(tx, sNow)
	})
	return err
}

func cloneMembers(ms []*sessionv1.MemberWorktree) []*sessionv1.MemberWorktree {
	out := make([]*sessionv1.MemberWorktree, len(ms))
	for i, m := range ms {
		out[i] = proto.Clone(m).(*sessionv1.MemberWorktree)
	}
	return out
}

// restoreGroup finds a group session's workspace at a later turn: each member's worktree
// checked out again on the session's branch where it was released, with the files of its
// latest checkpoint. A member whose project is gone fails the turn.
func (e *Engine) restoreGroup(ctx context.Context, sess *sessionv1.Session) (string, error) {
	members, err := e.GroupMembers(sess)
	if err != nil {
		return "", runtime.Fail(sessionv1.FailureKind_FAILURE_KIND_WORKSPACE, err.Error())
	}
	root := e.groupWorkspaceDir(sess)
	if inPlaceGroup(sess) {
		return root, nil
	}
	_, statErr := os.Stat(root)
	gone := os.IsNotExist(statErr)
	branch := cmp.Or(sess.GetWorkspaceStrategy().GetBranch(), "hermesh/"+sess.SessionId)
	var latest *sessionv1.Checkpoint
	if ckpts, cErr := e.st.Checkpoints(sess.SessionId); cErr == nil && len(ckpts) > 0 {
		latest = ckpts[len(ckpts)-1]
	}
	for _, m := range members {
		if st, err := os.Stat(m.Dir); err == nil && st.IsDir() && vcs.IsGitRepo(ctx, m.Dir) {
			continue
		}
		if _, _, _, err := e.vcs.PrepareWorktreeAt(ctx, m.Repo, m.Dir, sess.SessionId, m.BaseRef, branch); err != nil {
			return "", fmt.Errorf("%s: %w", m.ProjectID, err)
		}
		if tree := MemberCheckpointOf(latest, m.ProjectID).GetGitTreeOid(); tree != "" {
			if rErr := e.vcs.RestoreTree(ctx, m.Dir, tree); rErr != nil {
				e.log.Warn("restore member checkpoint failed", "session", sess.SessionId, "member", m.ProjectID, "err", rErr)
			}
		}
	}
	if gone {
		if err := e.copyGroupLooseFiles(sess, root); err != nil {
			e.log.Warn("copy the root folder's files", "session", sess.SessionId, "err", err)
		}
	}
	if sess.GetWorkspaceStrategy().GetWorktreePath() == "" {
		_ = e.recordGroupWorkspace(sess.SessionId, root, branch, sess.GetWorkspaceStrategy().GetMembers())
	}
	return root, nil
}

// MemberCheckpointOf is a member's part of a group session's checkpoint, nil when it has none.
func MemberCheckpointOf(cp *sessionv1.Checkpoint, projectID string) *sessionv1.MemberCheckpoint {
	for _, m := range cp.GetMembers() {
		if m.ProjectId == projectID {
			return m
		}
	}
	return nil
}

// RemoveGroupWorkspace removes a group session's worktrees, then its folder with the copies in
// it once they are all gone; the branches stay. In place there is nothing of its own.
func (e *Engine) RemoveGroupWorkspace(ctx context.Context, sess *sessionv1.Session) error {
	if inPlaceGroup(sess) {
		return nil
	}
	members, err := e.GroupMembers(sess)
	var errs []error
	if err != nil {
		errs = append(errs, err)
	}
	for _, m := range members {
		if err := e.vcs.RemoveWorktree(ctx, m.Repo, m.Dir); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", m.ProjectID, err))
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return os.RemoveAll(e.groupWorkspaceDir(sess))
}

// instructionFiles are the files at a repository's top level that tell agents how to work
// in it; an agent started above the repositories does not read them by itself.
var instructionFiles = []string{"AGENTS.md", "CLAUDE.md", "GEMINI.md"}

// groupLayoutNote tells the agent of a group session how its folder is laid out: without it,
// a third of the runs in the experiments ignored the members' own instructions
// (docs/project-groups.md §4.4, §6.1). Empty for any other session.
func (e *Engine) groupLayoutNote(sessionID string) string {
	sess, err := e.st.Session(sessionID)
	if err != nil || !IsGroupSession(sess) {
		return ""
	}
	members, err := e.GroupMembers(sess)
	if err != nil {
		return ""
	}
	branch := cmp.Or(sess.GetWorkspaceStrategy().GetBranch(), "hermesh/"+sessionID)
	root := e.groupRoot(sess)
	inPlace := inPlaceGroup(sess)
	var b strings.Builder
	switch {
	case inPlace:
		fmt.Fprintf(&b, "This session works in place in the root folder of the project group %q: each of these folders is one of its repositories, in its own checkout, on its own branch.\n", sess.ProjectId)
	case root != "":
		fmt.Fprintf(&b, "This session works in the project group %q: the working folder holds a Git worktree of each of its repositories, laid out as in the group's root folder, all on the branch %s.\n", sess.ProjectId, branch)
	default:
		fmt.Fprintf(&b, "This session works in the project group %q: the working folder holds a Git worktree of each of its repositories, side by side, all on the branch %s.\n", sess.ProjectId, branch)
	}
	for _, m := range members {
		fmt.Fprintf(&b, "- %s/ is the project %s", m.Mount, m.ProjectID)
		if !inPlace && m.BaseRef != "" {
			fmt.Fprintf(&b, ", started from %s", m.BaseRef)
		}
		var files []string
		for _, f := range instructionFiles {
			if _, err := os.Stat(filepath.Join(m.Repo, f)); err == nil {
				files = append(files, m.Mount+"/"+f)
			}
		}
		if len(files) > 0 {
			fmt.Fprintf(&b, ". Before changing anything in it, read %s and follow it", strings.Join(files, " and "))
		}
		b.WriteString(".\n")
	}
	b.WriteString("Each of these folders is its own Git repository: commit, push and open pull requests in each one separately, from inside it. ")
	switch {
	case inPlace:
		b.WriteString("The working folder itself is not a repository: do not run git init there; put what you deliver in one of the repositories.")
	case root != "":
		b.WriteString("The working folder itself is not a repository: do not run git init there. The other files in it are this session's own copies of the root folder's files: change them if a build needs it, but the changes stay in this session; files made outside the repositories belong to none and are not kept, so put what you deliver in one of the repositories.")
	default:
		b.WriteString("The working folder itself is not a repository: do not run git init there. Files at its top level belong to no repository and are not kept; put what you deliver in one of the repositories.")
	}
	return b.String()
}

// captureGroupCheckpoint is a group session's checkpoint: each member's worktree snapshot
// pinned in its own repository, the files changed listed together under their members'
// mounts (docs/project-groups.md §4.5). fresh: the worktrees were just made, so their trees
// are their commits'. Nil when no member could be read.
func (e *Engine) captureGroupCheckpoint(ctx context.Context, sess *sessionv1.Session, checkpointID, runID string, ordinal uint32, fresh bool) *sessionv1.Checkpoint {
	members, err := e.GroupMembers(sess)
	if err != nil {
		return nil
	}
	var prev *sessionv1.Checkpoint
	if ckpts, _ := e.st.Checkpoints(sess.SessionId); len(ckpts) > 0 {
		prev = ckpts[len(ckpts)-1]
	}
	cp := &sessionv1.Checkpoint{CheckpointId: checkpointID, SessionId: sess.SessionId, RunId: runID, RunOrdinal: ordinal}
	for _, m := range members {
		var mc *sessionv1.Checkpoint
		if fresh {
			mc, err = e.vcs.CaptureNewWorktreeCheckpoint(ctx, m.Dir, checkpointID, sess.SessionId)
		} else {
			pm := MemberCheckpointOf(prev, m.ProjectID)
			mc, err = e.vcs.CaptureCheckpointFromPrev(ctx, m.Dir, checkpointID, sess.SessionId, runID, ordinal, pm.GetGitTreeOid(), pm.GetHeadOid())
		}
		if err != nil || mc == nil {
			e.log.Warn("member checkpoint failed", "session", sess.SessionId, "member", m.ProjectID, "err", err)
			continue
		}
		cp.Members = append(cp.Members, &sessionv1.MemberCheckpoint{ProjectId: m.ProjectID, GitTreeOid: mc.GitTreeOid, HeadOid: mc.HeadOid})
		cp.Files = append(cp.Files, inMount(mc.Files, m)...)
	}
	if len(cp.Members) == 0 {
		return nil
	}
	return cp
}

// inMount has a member's files say which member they are in, their paths under its mount.
func inMount(files []*sessionv1.CheckpointFile, m GroupMember) []*sessionv1.CheckpointFile {
	for _, f := range files {
		f.Path = m.Mount + "/" + f.Path
		f.ProjectId = m.ProjectID
	}
	return files
}

// groupChangedSince is what changed in each member from the session's first checkpoint to cp.
func (e *Engine) groupChangedSince(ctx context.Context, sess *sessionv1.Session, first, cp *sessionv1.Checkpoint) *sessionv1.DiffStat {
	members, err := e.GroupMembers(sess)
	if err != nil {
		return nil
	}
	var files []*sessionv1.CheckpointFile
	for _, m := range members {
		base, cur := MemberCheckpointOf(first, m.ProjectID).GetGitTreeOid(), MemberCheckpointOf(cp, m.ProjectID).GetGitTreeOid()
		if base == "" || cur == "" || base == cur {
			continue
		}
		if _, fs, err := e.vcs.DiffTreesAt(ctx, m.Dir, base, cur, "", true); err == nil {
			files = append(files, fs...)
		}
	}
	return summarizeDiffFiles(files)
}

// groupDiff is GetDiff of a group session: each member's patch with its paths under its
// mount, one after another; projectID, or a path under a member's mount, takes one member's.
func (e *Engine) groupDiff(ctx context.Context, sess *sessionv1.Session, req *sessionv1.GetDiffRequest, ckpts []*sessionv1.Checkpoint) (string, []*sessionv1.CheckpointFile, error) {
	members, err := e.GroupMembers(sess)
	if err != nil {
		return "", nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	var prevCp, turnCp, baseCp *sessionv1.Checkpoint
	if req.Turn > 0 {
		for _, c := range ckpts {
			if c.RunOrdinal < req.Turn {
				prevCp = c
			}
			if c.RunOrdinal == req.Turn {
				turnCp = c
				break
			}
		}
		if turnCp == nil {
			return "", nil, nil
		}
	} else if req.CheckpointId != "" {
		for _, c := range ckpts {
			if c.CheckpointId == req.CheckpointId {
				baseCp = c
			}
		}
	} else if len(ckpts) > 0 && ckpts[0].RunOrdinal == 0 {
		baseCp = ckpts[0]
	}
	var full strings.Builder
	var files []*sessionv1.CheckpointFile
	found := req.ProjectId == ""
	for _, m := range members {
		if req.ProjectId != "" && req.ProjectId != m.ProjectID {
			continue
		}
		found = true
		filter := req.Path
		if filter != "" {
			rest, ok := strings.CutPrefix(filter, m.Mount+"/")
			if !ok && filter != m.Mount {
				continue
			}
			filter = rest
		}
		// A worktree that is gone is not made again (GetDiff): the member's repository has its checkpoints.
		dir, gone := m.Dir, false
		if !inPlaceGroup(sess) && !vcs.IsGitRepo(ctx, dir) {
			dir, gone = m.Repo, true
		}
		var patch string
		var fs []*sessionv1.CheckpointFile
		var dErr error
		if turnCp != nil {
			tm := MemberCheckpointOf(turnCp, m.ProjectID)
			if tm == nil {
				continue
			}
			pm := MemberCheckpointOf(prevCp, m.ProjectID)
			base := e.vcs.TurnCompareBaseTree(ctx, dir, pm.GetGitTreeOid(), pm.GetHeadOid(), tm.HeadOid)
			if base == "" {
				continue
			}
			patch, fs, dErr = e.vcs.DiffTreesAt(ctx, dir, base, tm.GitTreeOid, filter, req.StatOnly)
		} else if gone {
			if len(ckpts) == 0 {
				continue
			}
			latest := MemberCheckpointOf(ckpts[len(ckpts)-1], m.ProjectID)
			base := MemberCheckpointOf(baseCp, m.ProjectID).GetGitTreeOid()
			if base == "" {
				base = e.vcs.TurnCompareBaseTree(ctx, dir, "", "", latest.GetHeadOid())
			}
			patch, fs, dErr = e.vcs.DiffTreesAt(ctx, dir, base, latest.GetGitTreeOid(), filter, req.StatOnly)
		} else {
			if !vcs.IsGitRepo(ctx, dir) {
				continue
			}
			patch, fs, dErr = e.vcs.DiffWorkingTreeAt(ctx, dir, MemberCheckpointOf(baseCp, m.ProjectID).GetGitTreeOid(), filter, req.StatOnly)
		}
		if dErr != nil {
			return "", nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s: %w", m.ProjectID, dErr))
		}
		files = append(files, inMount(fs, m)...)
		full.WriteString(underMount(patch, m.Mount))
	}
	if !found {
		return "", nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("project %q is not in this session's project group", req.ProjectId))
	}
	return full.String(), files, nil
}

// underMount puts a patch's paths under mount: a/x and b/x become a/<mount>/x, b/<mount>/x.
func underMount(patch, mount string) string {
	if patch == "" {
		return ""
	}
	lines := strings.SplitAfter(patch, "\n")
	for i, l := range lines {
		if rest, ok := strings.CutPrefix(l, "diff --git a/"); ok {
			lines[i] = "diff --git a/" + mount + "/" + strings.Replace(rest, " b/", " b/"+mount+"/", 1)
			continue
		}
		for _, pre := range []string{"--- a/", "+++ b/", "rename from ", "rename to ", "copy from ", "copy to "} {
			if rest, ok := strings.CutPrefix(l, pre); ok {
				lines[i] = pre + mount + "/" + rest
				break
			}
		}
	}
	return strings.Join(lines, "")
}

// restoreGroupCheckpoint puts each member back to its tree in target. Members it has no tree
// of stay as they are; one that fails is named in the error, the others are restored still.
func (e *Engine) restoreGroupCheckpoint(ctx context.Context, sess *sessionv1.Session, target *sessionv1.Checkpoint) error {
	members, err := e.GroupMembers(sess)
	if err != nil {
		return err
	}
	branch := sess.GetWorkspaceStrategy().GetBranch()
	var errs []error
	for _, m := range members {
		mc := MemberCheckpointOf(target, m.ProjectID)
		if mc.GetGitTreeOid() == "" {
			continue
		}
		if mc.HeadOid != "" && !inPlaceGroup(sess) {
			_ = e.vcs.ResetWorktreeHeadIfUnpushed(ctx, m.Dir, branch, mc.HeadOid)
		}
		if err := e.vcs.RestoreTree(ctx, m.Dir, mc.GitTreeOid); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", m.ProjectID, err))
		}
	}
	return errors.Join(errs...)
}

// gitStateRank orders states by how much they want looking at: the rolled-up state of a group
// session's is its members' highest.
var gitStateRank = map[sessionv1.GitState]int{
	sessionv1.GitState_GIT_STATE_DIRTY:    5,
	sessionv1.GitState_GIT_STATE_UNPUSHED: 4,
	sessionv1.GitState_GIT_STATE_PUSHED:   3,
	sessionv1.GitState_GIT_STATE_MERGED:   2,
	sessionv1.GitState_GIT_STATE_CLEAN:    1,
}

// groupGitStatus is a group session's Git status: each member's, as a session's in its own
// worktree, and their roll-up (docs/project-groups.md §4.6).
func (e *Engine) groupGitStatus(ctx context.Context, sess *sessionv1.Session, batch *vcs.BatchCache, hosts map[string]bool) *sessionv1.GitStatus {
	members, err := e.GroupMembers(sess)
	if err != nil {
		return nil
	}
	var first *sessionv1.Checkpoint
	if ckpts, _ := e.st.Checkpoints(sess.SessionId); len(ckpts) > 0 && ckpts[0].RunOrdinal == 0 {
		first = ckpts[0]
	}
	branch := cmp.Or(sess.GetWorkspaceStrategy().GetBranch(), sess.Branch)
	inPlace := inPlaceGroup(sess)
	out := &sessionv1.GitStatus{State: sessionv1.GitState_GIT_STATE_CLEAN, Branch: branch}
	for i, m := range members {
		if inPlace {
			// Each project on its own branch; the roll-up names one only when they share it.
			branch = vcs.CurrentBranch(ctx, m.Repo)
			if i == 0 {
				out.Branch = branch
			} else if out.Branch != branch {
				out.Branch = ""
			}
		}
		bc := MemberCheckpointOf(first, m.ProjectID)
		dirty := map[string]bool{}
		for _, f := range first.GetFiles() {
			if f.ProjectId == m.ProjectID {
				dirty[strings.TrimPrefix(f.Path, m.Mount+"/")] = true
			}
		}
		base := m.BaseRef
		if base == "" {
			if ws, err := e.st.Workspace(m.ProjectID); err == nil {
				base = ws.DefaultBaseRef
			}
		}
		gCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		gs := e.vcs.InspectGitStatus(gCtx, vcs.GitStatusInput{
			Workdir: m.Dir, RepoPath: m.Repo, SessionBranch: branch, BaseRef: base,
			InitialHeadOID: bc.GetHeadOid(), InitialTreeOID: bc.GetGitTreeOid(), PreExistingDirty: dirty,
			HasChangesHint: true, KnownGitHubHosts: hosts, Batch: batch,
		})
		cancel()
		if gs == nil {
			gs = &sessionv1.GitStatus{State: sessionv1.GitState_GIT_STATE_CLEAN}
		}
		out.Members = append(out.Members, &sessionv1.MemberGitStatus{ProjectId: m.ProjectID, Status: gs})
		out.DirtyFiles += gs.DirtyFiles
		out.CommitsAhead += gs.CommitsAhead
	}
	return out
}

// carryMemberPRs keeps each member's pull requests from its previous status, as a session's
// are kept from one refresh to the next.
func carryMemberPRs(gs, prev *sessionv1.GitStatus) {
	for _, m := range gs.Members {
		for _, p := range prev.GetMembers() {
			if p.ProjectId != m.ProjectId {
				continue
			}
			if prevPRs := trackedPullRequestsFromStatus(p.GetStatus()); len(prevPRs) > 0 {
				m.Status = mergePRsIntoGitStatus(m.Status, prevPRs, "")
			}
		}
	}
}

// attachMemberPR gives a pull request the agent opened to the member whose remote it is in.
func attachMemberPR(gs *sessionv1.GitStatus, prURL string, prNum uint32) {
	attachMemberPRs(gs, []*sessionv1.SessionPullRequest{{
		Url:     prURL,
		Number:  prNum,
		State:   sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN,
		RepoUrl: prRepoWebURL(prURL, ""),
	}})
}

func attachMemberPRs(gs *sessionv1.GitStatus, prs []*sessionv1.SessionPullRequest) {
	for _, pr := range prs {
		if pr == nil || pr.Url == "" {
			continue
		}
		ref, ok := vcs.ParseGitHubPRURL(pr.Url)
		if !ok {
			continue
		}
		repoWeb := ref.Repo.WebURL()
		key := prCanonicalKey(pr.Url, pr.Number)
		for _, m := range gs.Members {
			if !strings.EqualFold(m.Status.GetRepoUrl(), repoWeb) {
				continue
			}
			existing := trackedPullRequestsFromStatus(m.Status)
			already := slices.ContainsFunc(existing, func(e *sessionv1.SessionPullRequest) bool {
				return prCanonicalKey(e.GetUrl(), e.GetNumber()) == key
			})
			if !already {
				cp := proto.Clone(pr).(*sessionv1.SessionPullRequest)
				if cp.State == sessionv1.PullRequestState_PULL_REQUEST_STATE_UNSPECIFIED {
					cp.State = sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN
				}
				cp.RepoUrl = repoWeb
				existing = append(existing, cp)
				m.Status = mergePRsIntoGitStatus(m.Status, existing, "")
			}
		}
	}
}

// memberPRKeySep joins a group session's id and a member's in a pull request lookup's key.
const memberPRKeySep = "\x00"

// memberPRLookups are a group session's pull request lookups: each member's to follow, in its
// own remote, by number or by the session's branch (§4.6).
func (e *Engine) memberPRLookups(ctx context.Context, sess *sessionv1.Session, hosts map[string]bool) []vcs.PRLookup {
	return e.memberPRLookupsWithForce(ctx, sess, hosts, false)
}

func (e *Engine) memberPRLookupsWithForce(ctx context.Context, sess *sessionv1.Session, hosts map[string]bool, force bool) []vcs.PRLookup {
	members, err := e.GroupMembers(sess)
	if err != nil {
		return nil
	}
	var out []vcs.PRLookup
	for _, ms := range sess.GetGitStatus().GetMembers() {
		gs := ms.GetStatus()
		if !prSyncWantedFor(gs, force) {
			continue
		}
		baseKey := sess.SessionId + memberPRKeySep + ms.ProjectId
		prs := trackedPullRequestsFromStatus(gs)
		var memberLookups []vcs.PRLookup
		for i, pr := range prs {
			if !force && (pr.State == sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED ||
				pr.State == sessionv1.PullRequestState_PULL_REQUEST_STATE_CLOSED) {
				continue
			}
			if ref, ok := vcs.ParseGitHubPRURL(pr.Url); ok && isAllowedPRHost(ref.Repo.Host, hosts) {
				key := baseKey
				if len(memberLookups) > 0 || i > 0 {
					key = fmt.Sprintf("%s\x01pr:%d", baseKey, i)
				}
				memberLookups = append(memberLookups, vcs.PRLookup{Key: key, Repo: ref.Repo, Number: ref.Number})
			}
		}
		if gs.GetBranch() != "" && gs.GetBranch() != gs.GetTargetRef() &&
			(len(prs) == 0 || (gs.GetState() == sessionv1.GitState_GIT_STATE_PUSHED && !hasPRForBranch(prs, gs.GetBranch()))) {
			for _, m := range members {
				if m.ProjectID != ms.ProjectId {
					continue
				}
				if repo, ok := vcs.OriginGitHubRepo(ctx, m.Repo, hosts); ok {
					key := baseKey
					if len(memberLookups) > 0 {
						key = baseKey + "\x01br"
					}
					memberLookups = append(memberLookups, vcs.PRLookup{Key: key, Repo: repo, Branch: gs.GetBranch()})
				}
			}
		}
		out = append(out, memberLookups...)
	}
	return out
}

// applyMemberPRs puts pull requests found for a group session's members on their statuses and
// rolls them up again.
func applyMemberPRs(gs *sessionv1.GitStatus, infos map[string]vcs.PRInfo) *sessionv1.GitStatus {
	batches := make(map[string][]vcs.PRInfo, len(infos))
	for pid, info := range infos {
		batches[pid] = []vcs.PRInfo{info}
	}
	return applyMemberPRBatches(gs, batches)
}

func applyMemberPRBatches(gs *sessionv1.GitStatus, batches map[string][]vcs.PRInfo) *sessionv1.GitStatus {
	next := proto.Clone(gs).(*sessionv1.GitStatus)
	for _, m := range next.Members {
		infos := batches[m.ProjectId]
		if len(infos) == 0 {
			continue
		}
		prs := trackedPullRequestsFromStatus(m.Status)
		for _, info := range infos {
			prs = upsertPRInfo(prs, info)
		}
		m.Status = mergePRsIntoGitStatus(m.Status, prs, "")
	}
	rollUpGroup(next)
	return next
}

// rollUpGroup sets a group session's state from its members' and, when exactly one member has
// a pull request, that one on the roll-up; with more, the members show them (§4.6).
func rollUpGroup(gs *sessionv1.GitStatus) {
	gs.State = sessionv1.GitState_GIT_STATE_CLEAN
	var withPR []*sessionv1.GitStatus
	for _, m := range gs.Members {
		if gitStateRank[m.Status.GetState()] > gitStateRank[gs.State] {
			gs.State = m.Status.GetState()
		}
		if len(trackedPullRequestsFromStatus(m.Status)) > 0 {
			withPR = append(withPR, m.Status)
		}
	}
	gs.PrUrl, gs.PrNumber, gs.PrState, gs.PrTitle, gs.RepoUrl, gs.PullRequests = "", 0, sessionv1.PullRequestState_PULL_REQUEST_STATE_UNSPECIFIED, "", "", nil
	if len(withPR) == 1 {
		p := withPR[0]
		prs := trackedPullRequestsFromStatus(p)
		gs.PullRequests = prs
		if len(prs) == 1 {
			gs.PrUrl, gs.PrNumber, gs.PrState, gs.PrTitle, gs.RepoUrl = p.PrUrl, p.PrNumber, p.PrState, p.PrTitle, p.RepoUrl
		}
	}
}

// addGroupMembers adds projects of its group to an idle group session (docs/project-groups.md
// §4.3.7): each one's worktree on the session's branch, from where the others started, its
// baseline in the session's first checkpoint, and the agent told of the new layout at the next
// turn. One at a time: a failure undoes only that one. Before the first turn they are only
// written down; in place they work in their own checkouts.
func (e *Engine) addGroupMembers(ctx context.Context, sess *sessionv1.Session, ids []string) error {
	if !IsGroupSession(sess) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("add_member_project_ids is for a project group's session"))
	}
	switch sess.GetStatus() {
	case sessionv1.SessionStatus_SESSION_STATUS_QUEUED, sessionv1.SessionStatus_SESSION_STATUS_PREPARING,
		sessionv1.SessionStatus_SESSION_STATUS_RUNNING, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT:
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("projects are added to a session while it is idle: wait for its turn to end, or stop it"))
	}
	if sess.ActiveRunId != "" {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("projects are added to a session while it is idle: wait for its turn to end, or stop it"))
	}
	gw, err := e.st.Workspace(sess.ProjectId)
	if err != nil {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the project group %q is no longer on this machine", sess.ProjectId))
	}
	strat := sess.GetWorkspaceStrategy()
	taken := map[string]bool{}
	have := map[string]bool{}
	for _, m := range strat.GetMembers() {
		taken[m.Mount], have[m.ProjectId] = true, true
	}
	var add []string
	for _, id := range ids {
		if !slices.Contains(gw.Members, id) {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("project %q is not in the project group %q (its projects: %s)", id, sess.ProjectId, strings.Join(gw.Members, ", ")))
		}
		if !have[id] && !slices.Contains(add, id) {
			add = append(add, id)
		}
	}
	if len(add) == 0 {
		return nil
	}
	inPlace := inPlaceGroup(sess)
	started := inPlace || strat.GetWorktreePath() != ""
	root := e.groupWorkspaceDir(sess)
	if started && !inPlace {
		if _, err := os.Stat(root); os.IsNotExist(err) {
			if _, err := e.restoreGroup(ctx, sess); err != nil {
				return connect.NewError(connect.CodeFailedPrecondition, err)
			}
		}
	}
	branch := cmp.Or(strat.GetBranch(), "hermesh/"+sess.SessionId)
	for _, id := range add {
		mw, err := e.st.Workspace(id)
		if err != nil || !vcs.IsGitRepo(ctx, mw.Path) {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("project %q of the project group %q is not a Git repository on this machine now", id, sess.ProjectId))
		}
		m := GroupMember{ProjectID: id, Repo: mw.Path, Mount: memberMount(gw.Path, mw.Path, id, taken)}
		m.Dir = filepath.Join(root, filepath.FromSlash(m.Mount))
		if inPlace {
			m.Dir = mw.Path
		}
		mt := &sessionv1.MemberWorktree{ProjectId: id, Mount: m.Mount}
		var cp *sessionv1.Checkpoint
		undo := func() {}
		switch {
		case inPlace:
			cp, err = e.vcs.CaptureCheckpoint(ctx, m.Dir, newID("ckpt"), sess.SessionId, "", 0, "")
		case started:
			base, fell, bErr := e.groupBase(ctx, strat, m, mw.DefaultBaseRef)
			if bErr != nil {
				return bErr
			}
			mt.BaseRef, mt.BaseFellBack = base, fell
			hadBranch := vcs.HasLocalBranch(ctx, m.Repo, branch)
			if _, _, _, err := e.vcs.PrepareWorktreeAt(ctx, m.Repo, m.Dir, sess.SessionId, base, branch); err != nil {
				return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("%s: %w", id, err))
			}
			undo = func() {
				bg := context.WithoutCancel(ctx)
				_ = e.vcs.RemoveWorktree(bg, m.Repo, m.Dir)
				if !hadBranch {
					_ = e.vcs.DeleteBranch(bg, m.Repo, branch)
				}
			}
			cp, err = e.vcs.CaptureNewWorktreeCheckpoint(ctx, m.Dir, newID("ckpt"), sess.SessionId)
		}
		if err != nil {
			undo()
			return connect.NewError(connect.CodeInternal, fmt.Errorf("%s: %w", id, err))
		}
		var first *sessionv1.Checkpoint
		if ckpts, _ := e.st.Checkpoints(sess.SessionId); len(ckpts) > 0 && ckpts[0].RunOrdinal == 0 {
			first = ckpts[0]
		}
		_, err = e.st.Mutate(func(tx *store.Tx) error {
			sNow, err := tx.GetSession(sess.SessionId)
			if err != nil {
				return err
			}
			sNow.WorkspaceStrategy.Members = append(sNow.WorkspaceStrategy.Members, mt)
			if err := putSessionSynced(tx, sNow); err != nil {
				return err
			}
			if cp != nil && first != nil {
				first.Members = append(first.Members, &sessionv1.MemberCheckpoint{ProjectId: id, GitTreeOid: cp.GitTreeOid, HeadOid: cp.HeadOid})
				first.Files = append(first.Files, inMount(cp.Files, m)...)
				return tx.PutCheckpoint(first)
			}
			return nil
		})
		if err != nil {
			undo()
			return err
		}
		if sNow, err := e.st.Session(sess.SessionId); err == nil {
			sess = sNow
		}
	}
	if started && !inPlace {
		if err := e.copyGroupLooseFiles(sess, root); err != nil {
			e.log.Warn("copy the root folder's files", "session", sess.SessionId, "err", err)
		}
	}
	// A running agent read the layout when it started: it hears of the new one with its next turn.
	if psID := sess.ActiveProviderSessionId; psID != "" {
		note := e.groupLayoutNote(sess.SessionId)
		_, _ = e.st.Mutate(func(tx *store.Tx) error {
			ps, err := tx.GetProviderSession(psID)
			if err != nil {
				return err
			}
			ps.PostRewindNotice = strings.TrimSpace(ps.PostRewindNotice + "\n\n[Hermesh] Note: projects were added to this session. " + note)
			return tx.PutProviderSession(ps)
		})
	}
	return nil
}
