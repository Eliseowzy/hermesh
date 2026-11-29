package kernel

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/vcs"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
	"github.com/hermeshai/hermesh/pkg/metrics"
)

// A run's start is timed phase by phase, from the call that started it to the agent's first
// output: a new session's with a new agent process, and a later turn's on the agent kept warm.
func TestRunStartTimeline(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	if err := eng.SyncWorkspace("demo", initGitProject(t), "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}
	owner := OwnerPrincipal("dev_owner", "Owner")
	count := func(start, phase string) int64 {
		return metrics.Default.Histogram(`hermesh_run_start_seconds{agent="scripted",start="` + start + `",phase="` + phase + `"}`).Count()
	}
	newPhases := []string{"validate", "commit", "dispatch", "workspace", "plan", "bind", "baseline_wait", "attach", "turn_send", "first_output", "baseline_checkpoint", "total"}
	before := map[string]int64{}
	for _, p := range newPhases {
		before[p] = count("new", p)
	}
	warmBefore := count("warm", "first_output")

	res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{CommandId: "cmd_timeline_1", ProjectId: "demo", InitialPrompt: "say Hello world"})
	if err != nil {
		t.Fatal(err)
	}
	sid := res.Session.SessionId
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	for _, p := range newPhases {
		if got := count("new", p) - before[p]; got != 1 {
			t.Errorf("phase %q of a new session's start was timed %d times, want once", p, got)
		}
	}

	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{SessionId: sid, Text: "say again"}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if got := count("warm", "first_output") - warmBefore; got != 1 {
		t.Errorf("a turn on the warm agent was timed %d times, want once", got)
	}
	if got := count("new", "total") - before["total"]; got != 1 {
		t.Errorf("the warm turn was counted as a new start (%d)", got)
	}
}

// earlyDriver is the scripted agent as one that can be started while its folder is being set
// up (runtime.EarlyStarter): it notes what it was given, and waits for the folder as told.
type earlyDriver struct {
	*scripted.Driver
	mu     sync.Mutex
	starts []earlyStart
}

type earlyStart struct {
	early      bool  // it was given a folder still being set up
	folderMade bool  // which was there already, to start a process in
	readyErr   error // what waiting for it gave
	hasFiles   bool  // the folder's files, once it had waited
}

func (d *earlyDriver) StartsEarly(*sessionv1.ProviderInstanceConfig) bool { return true }

func (d *earlyDriver) StartSession(ctx context.Context, spec runtime.StartSpec) (runtime.Session, error) {
	var st earlyStart
	if spec.WorkdirReady != nil {
		st.early = true
		_, err := os.Stat(spec.Workdir)
		st.folderMade = err == nil
		st.readyErr = spec.WorkdirReady(ctx)
	}
	_, err := os.Stat(filepath.Join(spec.Workdir, "main.go"))
	st.hasFiles = err == nil
	d.mu.Lock()
	d.starts = append(d.starts, st)
	d.mu.Unlock()
	if st.readyErr != nil {
		return nil, st.readyErr
	}
	return d.Driver.StartSession(ctx, spec)
}

func (d *earlyDriver) took() []earlyStart {
	d.mu.Lock()
	defer d.mu.Unlock()
	starts := d.starts
	d.starts = nil
	return starts
}

// A new session's agent is started while its worktree is made, when the agent can wait for
// its folder: in the folder itself, before it has files; the turn begins once it has them. A
// worktree that cannot be made ends the turn as before, and leaves no agent running.
func TestAgentStartsBesideItsWorktree(t *testing.T) {
	ctx := context.Background()
	drv := &earlyDriver{Driver: scripted.NewDriver()}
	eng, err := Open(Config{DataDir: t.TempDir(), MachineID: "m_test", Drivers: map[string]runtime.Driver{"scripted": drv}, IncludeScripted: true, IdleTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	repo := initGitProject(t)
	if err := eng.SyncWorkspace("demo", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}
	owner := OwnerPrincipal("dev_owner", "Owner")
	workspaceSpans := metrics.Default.Histogram(`hermesh_run_start_seconds{agent="scripted",start="new",phase="workspace"}`).Count()

	res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{CommandId: "cmd_early_1", ProjectId: "demo", InitialPrompt: "say Hello world"})
	if err != nil {
		t.Fatal(err)
	}
	sid := res.Session.SessionId
	proj := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if starts := drv.took(); len(starts) != 1 || !starts[0].early || !starts[0].folderMade || starts[0].readyErr != nil || !starts[0].hasFiles {
		t.Fatalf("the agent's start: %+v", starts)
	}
	if wt := proj.Session.GetWorkspaceStrategy().GetWorktreePath(); wt != eng.VCS().WorktreePath(sid) || !vcs.IsGitRepo(ctx, wt) {
		t.Fatalf("the session's worktree: %q", wt)
	}
	var step *sessionv1.TurnItem
	for _, it := range proj.Items {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_WORKSPACE {
			step = it
		}
	}
	if step == nil || step.Status != "completed" || step.GetWorkspace().GetAction() != sessionv1.WorkspaceAction_WORKSPACE_ACTION_CREATE {
		t.Fatalf("the worktree's line: %v", step)
	}
	// The baseline checkpoint is the commit's tree: nothing had written to the worktree.
	headTree, err := exec.Command("git", "-C", repo, "rev-parse", "main^{tree}").Output()
	if err != nil {
		t.Fatal(err)
	}
	if len(proj.Checkpoints) == 0 || proj.Checkpoints[0].RunOrdinal != 0 || proj.Checkpoints[0].GitTreeOid != strings.TrimSpace(string(headTree)) {
		t.Fatalf("baseline checkpoint %v, want tree %s", proj.Checkpoints, headTree)
	}
	if got := metrics.Default.Histogram(`hermesh_run_start_seconds{agent="scripted",start="new",phase="workspace"}`).Count() - workspaceSpans; got != 1 {
		t.Errorf("the worktree's making was timed %d times, want once", got)
	}

	// A later turn finds the folder set up, and the agent warm: nothing starts.
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{SessionId: sid, Text: "say again"}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if starts := drv.took(); len(starts) != 0 {
		t.Fatalf("a later turn started an agent: %+v", starts)
	}

	// A base that is no commit: the agent, started meanwhile, is told so and stopped; the run
	// fails on its folder.
	res, err = eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{CommandId: "cmd_early_2", ProjectId: "demo", InitialPrompt: "say hi",
		Workspace: &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE, BaseRef: "no-such-branch"}})
	if err != nil {
		t.Fatal(err)
	}
	proj = waitForSessionStatus(t, eng, owner, res.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_CRASHED)
	if proj.Runs[0].ErrorCode != workspaceErrorCode || !strings.Contains(proj.Runs[0].ErrorMessage, "no-such-branch") {
		t.Fatalf("run ended %q: %q", proj.Runs[0].ErrorCode, proj.Runs[0].ErrorMessage)
	}
	if starts := drv.took(); len(starts) != 1 || !starts[0].early || starts[0].readyErr == nil {
		t.Fatalf("the agent's start beside a worktree that failed: %+v", starts)
	}
	if n := eng.Supervisor().ActiveCount(); n != 1 { // the first session's
		t.Fatalf("%d agents are kept, want the first session's only", n)
	}

	// In the folder itself there is nothing to wait for.
	res, err = eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{CommandId: "cmd_early_3", ProjectId: "demo", InitialPrompt: "say hi",
		Workspace: &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE}})
	if err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, res.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if starts := drv.took(); len(starts) != 1 || starts[0].early || !starts[0].hasFiles {
		t.Fatalf("the agent's start in the folder itself: %+v", starts)
	}
}
