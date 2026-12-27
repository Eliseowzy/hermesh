package e2e

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
)

// Icons as projects have them: a dark mark on nothing, and an app's tile in
// two colours.
const (
	markSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48"><path fill="#18191d" d="M24 3 45 42H33.5L24 23.5 14.500 42H3z"/></svg>`
	tileSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#345cd6"/><circle cx="32" cy="32" r="15" fill="none" stroke="#fff" stroke-width="7"/></svg>`
	nextSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#c4522d"/><path d="M32 12v40M12 32h40" stroke="#fff" stroke-width="8"/></svg>`
)

// iconProjects adds what project-icons.spec.ts shows: on this Mac, aurora
// with two icons, and beside its repository a third to put in their place;
// on a second Mac, work-mac, billing with one; and a session in each; and
// retired, a project removed since its session. It
// returns work-mac's daemon's process group, for the spec to take it offline.
func iconProjects(t *testing.T, f *desktopFixture) int {
	w := f.owner
	ctx := context.Background()
	home, err := w.app.client.GetStatus(ctx, &localv1.GetStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	f.Metrics = "http://" + w.ownerDebug + "/metrics"
	f.IconRepo = gitRepo(t, map[string]string{"README.md": "# aurora\n", "favicon.svg": markSVG, "logo.svg": tileSVG})
	if err := os.WriteFile(f.IconRepo+".next.svg", []byte(nextSVG), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := w.app.client.AddProject(ctx, &localv1.AddProjectRequest{MachineId: home.LocalMachineId, ProjectId: "aurora", Path: f.IconRepo}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.app.client.AddProject(ctx, &localv1.AddProjectRequest{MachineId: home.LocalMachineId, ProjectId: "retired", Path: gitRepo(t, map[string]string{"README.md": "# retired\n"})}); err != nil {
		t.Fatal(err)
	}
	work, _ := w.otherMac("work-mac", []string{"HERMESH_GEMINI_BIN=" + filepath.Join(binaries(t), "fakeacp"), "FAKE_ACP_STATE=" + filepath.Join(t.TempDir(), "fakeacp")})
	daemon := w.logs[len(w.logs)-1] // the one otherMac started
	st := w.joinTyped(work, home, "work-mac")
	if _, err := work.AddProject(ctx, &localv1.AddProjectRequest{MachineId: st.LocalMachineId, ProjectId: "billing", Path: gitRepo(t, map[string]string{"README.md": "# billing\n", "logo.svg": tileSVG})}); err != nil {
		t.Fatal(err)
	}
	for project, title := range map[string]string{"aurora": "极光的会话", "work-mac/billing": "账单的会话", "retired": "下线的会话"} {
		eventually(t, time.Minute, "a session in "+project, func() bool {
			s := firstSession(w.cli(2*time.Minute, "session", "start", "--project", project, "-o", "json", "--agent", "gemini", "--title", title, "--prompt", "say 好了", "--wait").stdout)
			f.Sessions[title] = s.SessionID
			return s.SessionID != ""
		})
	}
	if _, err := w.app.client.RemoveProject(ctx, &localv1.RemoveProjectRequest{MachineId: home.LocalMachineId, ProjectId: "retired"}); err != nil {
		t.Fatal(err)
	}
	return daemon.cmd.Process.Pid
}
