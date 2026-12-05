package owner

// Regression tests for the defects found in the review of PR #128; the original
// probe's name is kept.

import (
	"context"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/machine"
)

func rvStart(t *testing.T, ctx context.Context, o *Owner, m *machine.Machine, prompt string) (string, string) {
	t.Helper()
	pm, err := o.dialRemoteSessionMachine(ctx, m.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	st, err := pm.Session.StartSession(ctx, &sessionv1.StartSessionRequest{
		CommandId: "rv_start_" + prompt, ProjectId: "hermesh", Title: "rv", InitialPrompt: prompt,
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: "scripted-1"},
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	p := waitOwnerSessionIdle(t, m, st.Session.SessionId)
	return st.Session.SessionId, p.Session.GetWorkspaceStrategy().GetWorktreePath()
}

func rvMigrate(t *testing.T, ctx context.Context, o *Owner, req *localv1.MigrateSessionRequest) *localv1.MigrateSessionProgress {
	t.Helper()
	var last *localv1.MigrateSessionProgress
	if err := o.MigrateSession(ctx, req, func(p *localv1.MigrateSessionProgress) error { last = p; return nil }); err != nil {
		t.Fatalf("MigrateSession: %v", err)
	}
	return last
}

// O1: the whole path, relay included, with one 3 MiB file that does not compress (a photo, an archive, a build).
func TestReviewOwner_ThreeMiBBinaryFailsEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	o, machA, machB, _, _ := setupTwoMachineE2E(t)
	sessA, wtA := rvStart(t, ctx, o, machA, "say hi")

	for _, tc := range []struct {
		name string
		size int
	}{{"200 KiB", 200 << 10}, {"3 MiB", 3 << 20}} {
		b := make([]byte, tc.size)
		_, _ = rand.Read(b)
		if err := os.WriteFile(filepath.Join(wtA, "screenshot.png"), b, 0o644); err != nil {
			t.Fatal(err)
		}
		// Only look at the outcome of the transfer: ask for a dry decision first is not possible, so migrate for real.
		if tc.size < 1<<20 {
			continue // the small case is what the PR's own tests cover; keep the session for the large one
		}
		last := rvMigrate(t, ctx, o, &localv1.MigrateSessionRequest{SourceSessionId: sessA, TargetMachineId: machB.MachineID(), TargetProjectId: "hermesh"})
		t.Logf("%s untracked binary: phase=%s error=%q", tc.name, last.GetPhase(), last.GetError())
		if last.GetPhase() != localv1.MigrationPhase_MIGRATION_PHASE_COMPLETED {
			t.Errorf("a session with one %s incompressible file cannot be migrated: %s", tc.name, last.GetError())
		}
	}
}

// O2: both machines have a project called "hermesh"; on the target it is a different repository.
func TestReviewOwner_SameProjectNameDifferentRepository(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	o, machA, machB, _, _ := setupTwoMachineE2E(t)

	other := filepath.Join(t.TempDir(), "unrelated")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.name", "x"}, {"config", "user.email", "x@example.com"},
		{"remote", "add", "origin", "https://github.com/someone-else/another-product.git"}} {
		runGitCmd(t, other, args...)
	}
	_ = os.WriteFile(filepath.Join(other, "billing.py"), []byte("# another product\n"), 0o644)
	runGitCmd(t, other, "add", "-A")
	runGitCmd(t, other, "commit", "-q", "-m", "another product")
	if err := machB.Sessions().SyncWorkspace("hermesh", other, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "another product", nil); err != nil {
		t.Fatal(err)
	}
	before := strings.TrimSpace(runGitCmd(t, other, "count-objects", "-v"))

	sessA, wtA := rvStart(t, ctx, o, machA, "say hi")
	_ = os.WriteFile(filepath.Join(wtA, "notes.txt"), []byte("note\n"), 0o644)

	// No target project given: the owner resolves it (owner/migrate.go:325), as the desktop's drag does.
	var last *localv1.MigrateSessionProgress
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		last = rvMigrate(t, ctx, o, &localv1.MigrateSessionRequest{SourceSessionId: sessA, TargetMachineId: machB.MachineID()})
		if last.GetPhase() != localv1.MigrationPhase_MIGRATION_PHASE_FAILED || !strings.Contains(last.GetError(), "does not have this project") {
			break
		}
		time.Sleep(300 * time.Millisecond) // the owner's project list may not have both machines yet
	}
	lp, lpErr := o.ListProjects(ctx, "")
	for _, p := range lp.GetProjects() {
		t.Logf("owner sees project machine=%s id=%s remote=%q root=%.8s", p.MachineId, p.ProjectId, p.GetRepoIdentity().GetCanonicalRemote(), p.GetRepoIdentity().GetRootCommit())
	}
	t.Logf("ListProjects err=%v; resolve(A->B)=%q", lpErr, o.resolveTargetProjectID(ctx, machA.MachineID(), "hermesh", machB.MachineID()))
	t.Logf("phase=%s error=%q new=%s", last.GetPhase(), last.GetError(), last.GetNewSessionId())
	if last.GetPhase() == localv1.MigrationPhase_MIGRATION_PHASE_COMPLETED {
		wts, _ := exec.Command("git", "-C", other, "worktree", "list").Output()
		files, _ := exec.Command("git", "-C", other, "log", "--all", "--format=%s").Output()
		t.Logf("unrelated repository on the target now: objects before=%q\nworktrees:\n%scommit subjects reachable: %q", before, wts, strings.ReplaceAll(strings.TrimSpace(string(files)), "\n", " | "))
		t.Errorf("the session of github.com/.../hermesh was migrated into a different repository because the project ids match")
	}
}
