package e2e

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// TestSessionMigrationBetweenMachines moves a session from the owner's Mac to
// work-mac and back, through the real relay, as the desktop's drag does
// (LocalService.MigrateSession, the target project left for the owner to
// match). What the session left uncommitted arrives, a 3 MiB file that does
// not compress included; the source stays as an archived session pointing at
// its continuation; and after the round trip the session has every turn.
func TestSessionMigrationBetweenMachines(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	env := []string{"HERMESH_GEMINI_BIN=" + filepath.Join(binaries(t), "fakeacp"), "FAKE_ACP_STATE=" + filepath.Join(t.TempDir(), "fakeacp")}
	w := newOwnerMac(t, env, &localv1.GrantSpec{Agents: []string{"gemini"}})
	ctx := context.Background()
	home, err := w.app.client.GetStatus(ctx, &localv1.GetStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	workEnv := []string{"HERMESH_GEMINI_BIN=" + filepath.Join(binaries(t), "fakeacp"), "FAKE_ACP_STATE=" + filepath.Join(t.TempDir(), "fakeacp-work")}
	work, _ := w.otherMac("work-mac", workEnv)
	workID := w.joinTyped(work, home, "work-mac").LocalMachineId
	// work-mac has its own clone of the project, under another name.
	workRepo := filepath.Join(t.TempDir(), "demo-clone")
	gitOut(t, filepath.Dir(workRepo), "clone", "-q", w.repo, workRepo)
	if _, err := work.AddProject(ctx, &localv1.AddProjectRequest{MachineId: workID, ProjectId: "demo-on-work", Path: workRepo}); err != nil {
		t.Fatal(err)
	}

	s, r := w.startSession(2*time.Minute, "--agent", "gemini", "--wait", "--prompt", "say first turn on the Mac")
	if r.code != 0 || s.SessionID == "" {
		t.Fatalf("start: %d %s %s", r.code, r.stdout, r.stderr)
	}
	wt := w.worktree(s.SessionID)
	gitOut(t, wt, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "local commit on the Mac")
	write := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(wt, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("staged.txt", []byte("staged\n"))
	gitOut(t, wt, "add", "staged.txt")
	write("README.md", []byte("# demo\nedited on the Mac\n"))
	write("notes.txt", []byte("untracked\n"))
	photo := make([]byte, 3<<20)
	if _, err := rand.Read(photo); err != nil {
		t.Fatal(err)
	}
	write("photo.bin", photo)

	migrate := func(sessionID, target string) *localv1.MigrateSessionProgress {
		var last *localv1.MigrateSessionProgress
		eventually(t, 90*time.Second, "the move to "+target, func() bool {
			stream, err := w.app.client.MigrateSession(ctx, &localv1.MigrateSessionRequest{SourceSessionId: sessionID, TargetMachineId: target})
			if err != nil {
				return false
			}
			for stream.Receive() {
				last = stream.Msg()
			}
			if last.GetPhase() == localv1.MigrationPhase_MIGRATION_PHASE_FAILED && !strings.Contains(last.GetError(), "does not have this project") {
				t.Fatalf("move to %s failed: %s", target, last.GetError())
			}
			return last.GetPhase() == localv1.MigrationPhase_MIGRATION_PHASE_COMPLETED
		})
		return last
	}
	get := func(id string) *sessionv1.SessionProjection {
		res, err := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: id})
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		return res.Projection
	}

	moved := migrate(s.SessionID, workID)
	onWork := get(moved.NewSessionId)
	wtWork := onWork.Session.GetWorkspaceStrategy().GetWorktreePath()
	status := gitOut(t, wtWork, "status", "--porcelain=v1")
	for _, want := range []string{"A  staged.txt", "M README.md", "?? notes.txt", "?? photo.bin"} { // gitOut trims the first line's leading space
		if !strings.Contains(status, want) {
			t.Fatalf("work-mac's worktree is missing %q:\n%s", want, status)
		}
	}
	if got := gitOut(t, wtWork, "log", "-1", "--format=%s"); got != "local commit on the Mac" {
		t.Fatalf("work-mac's HEAD is %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(wtWork, "photo.bin")); len(got) != len(photo) {
		t.Fatalf("photo.bin on work-mac has %d bytes, want %d", len(got), len(photo))
	}
	src := get(s.SessionID).Session
	if src.Status != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED || src.GetLineage().GetMigratedToSessionId() != moved.NewSessionId {
		t.Fatalf("the Mac's copy after the move: status=%s migrated_to=%q", src.Status, src.GetLineage().GetMigratedToSessionId())
	}

	if _, r := w.send(2*time.Minute, moved.NewSessionId, "say second turn on work-mac"); r.code != 0 {
		t.Fatalf("turn on work-mac: %d %s %s", r.code, r.stdout, r.stderr)
	}
	back := migrate(moved.NewSessionId, home.LocalMachineId)
	onMac := get(back.NewSessionId)
	var prompts []string
	for _, run := range onMac.Runs {
		prompts = append(prompts, run.Prompt)
	}
	if !slices.Contains(prompts, "say first turn on the Mac") || !slices.Contains(prompts, "say second turn on work-mac") {
		t.Fatalf("back on the Mac the session has the turns %q", prompts)
	}
	if got, _ := os.ReadFile(filepath.Join(onMac.Session.GetWorkspaceStrategy().GetWorktreePath(), "notes.txt")); string(got) != "untracked\n" {
		t.Fatalf("notes.txt back on the Mac: %q", got)
	}
	if head := gitOut(t, w.repo, "rev-parse", "HEAD"); head != w.repoHead {
		t.Fatalf("the project's own checkout moved: %s -> %s", w.repoHead, head)
	}
}
