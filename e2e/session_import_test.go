package e2e

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime/acp"
)

// codexHistory makes a fake codex (bench/fakecodex) that keeps the threads in a file the test
// writes later (FAKE_CODEX_HISTORY), and logs resumes to dir/threads/calls.
func codexHistory(t *testing.T, dir string) (codex, history, threads string) {
	t.Helper()
	threads = filepath.Join(dir, "threads")
	os.Mkdir(threads, 0o755)
	history = filepath.Join(dir, "history.json")
	codex = filepath.Join(dir, "codex")
	os.WriteFile(codex, []byte(`#!/bin/sh
case "$1" in
--version) echo "codex-cli 0.173.0";;
login) echo "Logged in using ChatGPT";;
*) FAKE_CODEX_THREADS=`+threads+` FAKE_CODEX_HISTORY=`+history+` exec `+filepath.Join(binaries(t), "fakecodex")+` "$@";;
esac
`), 0o755)
	return codex, history, threads
}

// writeCodexHistory: the owner's Codex threads, the newest first: in the project's folder
// (Codex Desktop's and one Hermesh started), in web (a folder that is no project), and newer
// ones before them.
func writeCodexHistory(t *testing.T, history, repo, web string, newer ...map[string]any) {
	t.Helper()
	hermesh := "hermesh"
	desktop := "Codex Desktop"
	threads := append(newer, []map[string]any{
		{"id": "thr_login", "cwd": repo, "name": "Fix the login page", "preview": "The login page is blank.", "originator": desktop, "turns": []map[string]string{
			{"id": "turn_1", "prompt": "The login page is blank.", "reply": "The bundle failed to import auth.js; fixed the path."},
			{"id": "turn_2", "prompt": "Add a test for it.", "reply": "Added login_test.go; it passes."},
		}},
		{"id": "thr_from_hermesh", "cwd": repo, "name": "A Hermesh session", "originator": hermesh},
		{"id": "thr_table", "cwd": web, "name": "Fix the table", "preview": "The table scrolls slowly.", "originator": desktop, "turns": []map[string]string{
			{"id": "turn_t", "prompt": "The table scrolls slowly.", "reply": "Virtualized its rows."},
		}},
		{"id": "thr_upload", "cwd": web, "name": "Upload images", "preview": "Add image upload.", "originator": desktop, "turns": []map[string]string{
			{"id": "turn_u", "prompt": "Add image upload.", "reply": "Added an upload button."},
		}},
	}...)
	b, _ := json.Marshal(threads)
	if err := os.WriteFile(history, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestCodexSessionImport: the owner lists the Codex sessions in a project's folder, imports
// one, sees its conversation, and goes on with it: Codex resumes the same thread.
func TestCodexSessionImport(t *testing.T) {
	unixOnly(t, "its fake codex is a shell script")
	if testing.Short() {
		t.Skip("e2e")
	}
	codex, history, threads := codexHistory(t, t.TempDir())
	w := newOwnerMac(t, []string{"HERMESH_CODEX_BIN=" + codex, "HERMESH_AUTO_IMPORT_EVERY=300ms"}, &localv1.GrantSpec{Agents: []string{"codex"}})
	web := gitRepo(t, map[string]string{"index.html": "<table></table>\n"})
	writeCodexHistory(t, history, w.repo, web)
	ctx := context.Background()
	machines, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
	if err != nil || len(machines.Machines) != 1 {
		t.Fatalf("machines: %v %v", machines, err)
	}
	machineID := machines.Machines[0].MachineId
	sc := w.app.sessions

	list := func() []*sessionv1.ImportableSession {
		t.Helper()
		var res *sessionv1.ListImportableSessionsResponse
		eventually(t, 30*time.Second, "codex sessions listed", func() bool {
			res, err = sc.ListImportableSessions(ctx, &sessionv1.ListImportableSessionsRequest{MachineId: machineID, ProjectId: "demo", InstanceId: "codex"})
			return err == nil && len(res.Folders) == 1
		})
		return res.Folders[0].Sessions
	}
	got := list()
	if len(got) != 1 || got[0].NativeId != "thr_login" || got[0].Title != "Fix the login page" || got[0].SessionId != "" {
		t.Fatalf("listed %v", got)
	}

	imp, err := sc.ImportSession(ctx, &sessionv1.ImportSessionRequest{MachineId: machineID, ProjectId: "demo", InstanceId: "codex", NativeId: "thr_login"})
	if err != nil {
		t.Fatal(err)
	}
	sid := imp.Session.SessionId
	// The owner's session: the agent's CLI does not see it.
	get := func() *sessionv1.SessionProjection {
		t.Helper()
		res, err := sc.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sid})
		if err != nil {
			t.Fatal(err)
		}
		return res.Projection
	}
	proj := get()
	if s := proj.Session; s.Status != sessionv1.SessionStatus_SESSION_STATUS_IDLE || s.Title != "Fix the login page" || s.Result != "Added login_test.go; it passes." {
		t.Fatalf("imported session %+v", s)
	}
	var texts []string
	for _, it := range proj.Items {
		texts = append(texts, it.Text)
	}
	if strings.Join(texts, "|") != "The login page is blank.|The bundle failed to import auth.js; fixed the path.|Add a test for it.|Added login_test.go; it passes." {
		t.Fatalf("items %q", texts)
	}
	if got := list(); got[0].SessionId != sid {
		t.Fatalf("not listed as imported into %s: %v", sid, got)
	}

	// The next message goes on with the same Codex thread, in the project's folder.
	if _, err := sc.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{SessionId: sid, Text: "Now the signup page."}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 60*time.Second, "the reply", func() bool { return get().Session.Result == "done: Now the signup page." })
	if s := get().Session; s.ProviderSessionRef != "thr_login" || s.GetProgress().GetLastFailure() != nil {
		t.Fatalf("after a message: %+v", s)
	}
	if calls, _ := os.ReadFile(filepath.Join(threads, "calls")); !strings.Contains(string(calls), "thread/resume thr_login\n") {
		t.Fatalf("the thread was not resumed:\n%s", calls)
	}
	if _, err := os.Stat(filepath.Join(w.repo, "fake-turn_1-0.txt")); err != nil {
		t.Fatalf("the turn did not work in the project's folder: %v", err)
	}

	// Importing it again opens the same session.
	again, err := sc.ImportSession(ctx, &sessionv1.ImportSessionRequest{MachineId: machineID, ProjectId: "demo", InstanceId: "codex", NativeId: "thr_login"})
	if err != nil || !again.AlreadyImported || again.Session.SessionId != sid {
		t.Fatalf("import again: %v %v", again, err)
	}

	// Every folder: the project's, and web, which is none yet.
	all, err := sc.ListImportableSessions(ctx, &sessionv1.ListImportableSessionsRequest{MachineId: machineID, InstanceId: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Folders) != 2 || all.Total != 3 || all.Folders[0].ProjectId != "demo" || all.Folders[0].Imported != 1 ||
		all.Folders[1].ProjectId != "" || all.Folders[1].Count != 2 || all.Folders[1].Name != filepath.Base(web) {
		t.Fatalf("folders %v", all.Folders)
	}
	// Imported whole, in the background: the owner adds web as a project first.
	job, err := sc.ImportSessions(ctx, &sessionv1.ImportSessionsRequest{MachineId: machineID, InstanceId: "codex", Items: []*sessionv1.ImportItem{{Folder: all.Folders[1].Path, WholeFolder: true}}})
	if err != nil {
		t.Fatal(err)
	}
	var done *sessionv1.ImportJob
	eventually(t, 60*time.Second, "the import job", func() bool {
		done, err = sc.GetImportJob(ctx, &sessionv1.GetImportJobRequest{MachineId: machineID, JobId: job.Job.JobId})
		return err == nil && !done.Running
	})
	if done.Total != 2 || done.Done != 2 || done.Failed != 0 {
		t.Fatalf("job %v", done)
	}
	projects, err := w.app.client.ListProjects(ctx, &localv1.ListProjectsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	webProject := ""
	for _, p := range projects.Projects {
		if filepath.Base(p.Path) == filepath.Base(web) {
			webProject = p.ProjectId
		}
	}
	if webProject != strings.ToLower(filepath.Base(web)) {
		t.Fatalf("web not added as a project: %v", projects.Projects)
	}
	for _, it := range done.Items {
		res, err := sc.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: it.SessionId})
		if err != nil || res.Projection.Session.ProjectId != webProject || res.Projection.Session.GetImportedFrom().GetDriver() != "codex" {
			t.Fatalf("%s: %v %v", it.NativeId, res, err)
		}
	}

	// Imported by themselves from now on: a conversation started afterwards in a project's
	// folder, but not one started before.
	if _, err := sc.SetAutoImport(ctx, &sessionv1.SetAutoImportRequest{MachineId: machineID, InstanceId: "codex", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	writeCodexHistory(t, history, w.repo, web,
		map[string]any{"id": "thr_new", "cwd": web, "name": "A new one", "created": time.Now().Unix() + 2, "turns": []map[string]string{{"id": "turn_n", "prompt": "Something new.", "reply": "Done."}}},
		map[string]any{"id": "thr_before", "cwd": web, "name": "From before", "created": time.Now().Unix() - 600})
	eventually(t, 30*time.Second, "the new conversation imported by itself", func() bool {
		res, err := sc.ListImportableSessions(ctx, &sessionv1.ListImportableSessionsRequest{MachineId: machineID, InstanceId: "codex", Folder: web, Limit: 10})
		if err != nil {
			return false
		}
		for _, s := range res.Sessions {
			if s.NativeId == "thr_new" && s.SessionId != "" {
				return true
			}
		}
		return false
	})
	res, _ := sc.ListImportableSessions(ctx, &sessionv1.ListImportableSessionsRequest{MachineId: machineID, InstanceId: "codex", Folder: web, Limit: 10})
	for _, s := range res.Sessions {
		if s.NativeId == "thr_before" && s.SessionId != "" {
			t.Fatal("a conversation from before auto-import was turned on was imported")
		}
	}
}

// TestDesktopSessionImport runs apps/desktop/e2e/session-import.spec.ts: the owner imports Codex
// sessions from the sidebar's reminder, Settings and the project menu, then the Gemini CLI's (the
// fake ACP agent, listing its sessions). This Mac's agents are the fake Codex and the fake ACP agent.
//
//	go test ./e2e -run 'TestDesktopSessionImport$' -count=1 -v
func TestDesktopSessionImport(t *testing.T) {
	unixOnly(t, "its fake codex is a shell script")
	if testing.Short() {
		t.Skip("e2e")
	}
	if _, err := exec.LookPath("pnpm"); err != nil {
		t.Skip("pnpm not installed")
	}
	codex, history, _ := codexHistory(t, t.TempDir())
	// Codex, and the fake ACP agent as Gemini CLI listing its sessions as Antigravity does.
	state := t.TempDir()
	env := append(acpAgentWith(t, state), "HERMESH_CODEX_BIN="+codex)
	w := newOwnerMac(t, env, &localv1.GrantSpec{})
	keepACPSession(t, state, "g_header", w.repo, "Sticky header", "Make the header sticky.")
	// A folder named "web" (the sheet shows folders by name), in the system's temporary folder.
	web := filepath.Join(t.TempDir(), "web")
	if err := os.Rename(gitRepo(t, map[string]string{"index.html": "<table></table>\n"}), web); err != nil {
		t.Fatal(err)
	}
	writeCodexHistory(t, history, w.repo, web)
	herSpec(t, desktopFixture{Socket: w.sock, Sessions: map[string]string{}, CLI: filepath.Join(w.bin, "hermesh"), CLIEnv: w.cliEnv}, "session-import.spec.ts")
}

// TestDesktopFirstRunImport: the first run, on a computer nobody has set up, offers every signed-in
// agent's conversations on one card (session-import-first.spec.ts): Codex keeps one in a folder of
// work and two in a temporary one; the fake ACP agent, as Gemini CLI, one (as Antigravity too, but
// not signed in).
func TestDesktopFirstRunImport(t *testing.T) {
	unixOnly(t, "its fake codex is a shell script")
	if testing.Short() {
		t.Skip("e2e")
	}
	if _, err := exec.LookPath("pnpm"); err != nil {
		t.Skip("pnpm not installed")
	}
	// A folder of work: not under the system's temporary folders, so in the user's home, for the test.
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	work, err := os.MkdirTemp(home, "hermesh-e2e-")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { os.RemoveAll(work) })
	web := filepath.Join(t.TempDir(), "web")
	os.Mkdir(web, 0o755)
	codex, history, _ := codexHistory(t, t.TempDir())
	writeCodexHistory(t, history, work, web)
	state := t.TempDir()
	keepACPSession(t, state, "g_header", work, "Sticky header", "Make the header sticky.")
	// Claude Code keeps nothing here (not the user's own); no other agent is installed.
	env := []string{"HERMESH_CODEX_BIN=" + codex, "FAKE_ACP_STATE=" + state, "FAKE_ACP_LIST=1", "FAKE_ACP_RESUME=load", "FAKE_ACP_MODELS=fake-pro,fake-flash", "CLAUDE_CONFIG_DIR=" + t.TempDir()}
	missing := filepath.Join(t.TempDir(), "not-installed")
	for _, a := range acp.Agents {
		if a.Name != "gemini" && a.Name != "antigravity" {
			env = append(env, "HERMESH_"+strings.ToUpper(a.Name)+"_BIN="+missing)
		}
	}
	w := &ownerMac{t: t, bin: binaries(t)}
	t.Cleanup(func() {
		if t.Failed() {
			for _, p := range w.logs {
				t.Logf("==== %s ====\n%s", p.name, p.output())
			}
		}
	})
	fresh := newFreshOwner(t, w, "first", false, false, env...)
	t.Cleanup(func() {
		for _, p := range w.logs {
			p.stop()
		}
	})
	herSpec(t, desktopFixture{Socket: fresh.Socket, Sessions: map[string]string{}, Fresh: []freshOwner{fresh}}, "session-import-first.spec.ts")
}

// acpAgentWith is the environment of a machine whose only agent is the fake ACP agent as Gemini
// CLI, listing and replaying the sessions kept in state, as Antigravity does.
func acpAgentWith(t *testing.T, state string) []string {
	t.Helper()
	missing := filepath.Join(t.TempDir(), "not-installed")
	env := []string{"HERMESH_GEMINI_BIN=" + filepath.Join(binaries(t), "fakeacp"), "FAKE_ACP_STATE=" + state, "FAKE_ACP_LIST=1", "FAKE_ACP_RESUME=load", "FAKE_ACP_MODELS=fake-pro,fake-flash",
		"HERMESH_CODEX_BIN=" + missing, "HERMESH_CLAUDE_BIN=" + missing}
	for _, a := range acp.Agents {
		if a.Name != "gemini" {
			env = append(env, "HERMESH_"+strings.ToUpper(a.Name)+"_BIN="+missing)
		}
	}
	return env
}

// keepACPSession writes a session the fake ACP agent keeps and lists.
func keepACPSession(t *testing.T, state, id, cwd, title string, turns ...string) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"turns": turns, "cwd": cwd, "title": title, "updatedAt": time.Now().UTC().Format(time.RFC3339Nano)})
	if err := os.WriteFile(filepath.Join(state, id+".json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestACPSessionImport: an ACP agent that lists and replays its sessions (session/list, session/load):
// the owner lists them, imports one, and goes on with it in the agent's same session.
func TestACPSessionImport(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	state := t.TempDir()
	w := newOwnerMac(t, acpAgentWith(t, state), &localv1.GrantSpec{Agents: []string{"gemini"}})
	keepACPSession(t, state, "g_header", w.repo, "Sticky header", "Make the header sticky.")
	ctx := context.Background()
	machines, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
	if err != nil || len(machines.Machines) != 1 {
		t.Fatalf("machines: %v %v", machines, err)
	}
	machineID := machines.Machines[0].MachineId
	sc := w.app.sessions

	var res *sessionv1.ListImportableSessionsResponse
	eventually(t, 30*time.Second, "gemini's sessions listed", func() bool {
		res, err = sc.ListImportableSessions(ctx, &sessionv1.ListImportableSessionsRequest{MachineId: machineID, InstanceId: "gemini", ProjectId: "demo"})
		return err == nil && len(res.Folders) == 1
	})
	if got := res.Folders[0].Sessions; len(got) != 1 || got[0].NativeId != "g_header" || got[0].Title != "Sticky header" {
		t.Fatalf("listed %v", got)
	}
	imp, err := sc.ImportSession(ctx, &sessionv1.ImportSessionRequest{MachineId: machineID, ProjectId: "demo", InstanceId: "gemini", NativeId: "g_header"})
	if err != nil {
		t.Fatal(err)
	}
	sid := imp.Session.SessionId
	get := func() *sessionv1.SessionProjection {
		t.Helper()
		res, err := sc.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sid})
		if err != nil {
			t.Fatal(err)
		}
		return res.Projection
	}
	proj := get()
	var texts []string
	for _, it := range proj.Items {
		texts = append(texts, it.Text)
	}
	if strings.Join(texts, "|") != "Make the header sticky.|replayed Make the header sticky." || proj.Session.GetImportedFrom().GetDriver() != "gemini" ||
		proj.Session.ModelSelection.GetModel() != "fake-flash" {
		t.Fatalf("imported %v %v", texts, proj.Session)
	}
	// It goes on in the same session of the agent's: replayed, it has both turns.
	if _, err := sc.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{SessionId: sid, Text: "And the footer."}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 60*time.Second, "the reply", func() bool {
		s := get().Session
		return s.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE && s.Progress.GetTurnCount() == 2
	})
	if s := get().Session; s.ProviderSessionRef != "g_header" || s.GetProgress().GetLastFailure() != nil {
		t.Fatalf("after a message: %+v", s)
	}
	b, _ := os.ReadFile(filepath.Join(state, "g_header.json"))
	if !strings.Contains(string(b), "And the footer.") {
		t.Fatalf("the agent's session did not get the message: %s", b)
	}
}

// TestMiniMaxSessionImport verifies that MiniMax Code (`mcode acp`) sessions listed via ACP
// `session/list` and replayed via `session/load` with modern `configOptions` (`model` +
// `thinkingEffort`) carry both model and reasoningEffort into Hermesh and continue in-place.
func TestMiniMaxSessionImport(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	state := t.TempDir()
	missing := filepath.Join(t.TempDir(), "not-installed")
	env := []string{
		"HERMESH_MINIMAX_BIN=" + filepath.Join(binaries(t), "fakeacp"),
		"FAKE_ACP_STATE=" + state,
		"FAKE_ACP_LIST=1",
		"FAKE_ACP_RESUME=load",
		"FAKE_ACP_CONFIG=1",
		"FAKE_ACP_MODEL_ID=model",
		"FAKE_ACP_EFFORT_ID=thinkingEffort",
		"FAKE_ACP_MODELS=m:minimax:MiniMax-M3.1-Flash:v:thinking,m:custom_provider%3Amy-prov:gpt-4o:u",
		"FAKE_ACP_EFFORTS=m:minimax:MiniMax-M3.1-Flash:v:thinking=low,high",
		"HERMESH_CODEX_BIN=" + missing,
		"HERMESH_CLAUDE_BIN=" + missing,
	}
	for _, a := range acp.Agents {
		if a.Name != "minimax" {
			env = append(env, "HERMESH_"+strings.ToUpper(a.Name)+"_BIN="+missing)
		}
	}
	w := newOwnerMac(t, env, &localv1.GrantSpec{Agents: []string{"minimax"}})
	keepACPSession(t, state, "mm_session_1", w.repo, "Fix auth flow", "Check token refresh.")
	ctx := context.Background()
	machines, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
	if err != nil || len(machines.Machines) != 1 {
		t.Fatalf("machines: %v %v", machines, err)
	}
	machineID := machines.Machines[0].MachineId
	sc := w.app.sessions

	var res *sessionv1.ListImportableSessionsResponse
	eventually(t, 30*time.Second, "minimax sessions listed", func() bool {
		res, err = sc.ListImportableSessions(ctx, &sessionv1.ListImportableSessionsRequest{MachineId: machineID, InstanceId: "minimax", ProjectId: "demo"})
		return err == nil && len(res.Folders) == 1
	})
	if got := res.Folders[0].Sessions; len(got) != 1 || got[0].NativeId != "mm_session_1" {
		t.Fatalf("listed %v", got)
	}
	imp, err := sc.ImportSession(ctx, &sessionv1.ImportSessionRequest{MachineId: machineID, ProjectId: "demo", InstanceId: "minimax", NativeId: "mm_session_1"})
	if err != nil {
		t.Fatal(err)
	}
	sid := imp.Session.SessionId
	projRes, err := sc.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sid})
	if err != nil {
		t.Fatal(err)
	}
	sel := projRes.Projection.Session.GetModelSelection()
	if projRes.Projection.Session.GetImportedFrom().GetDriver() != "minimax" ||
		sel.GetModel() != "m:minimax:MiniMax-M3.1-Flash:v:thinking" ||
		sel.GetOptions()["reasoningEffort"].GetStringValue() != "high" {
		t.Fatalf("imported selection = %+v, session = %+v", sel, projRes.Projection.Session)
	}
	if _, err := sc.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{SessionId: sid, Text: "Add unit test."}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 60*time.Second, "minimax continued reply", func() bool {
		r, err := sc.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sid})
		return err == nil && r.Projection.Session.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE && r.Projection.Session.Progress.GetTurnCount() == 2
	})
	b, _ := os.ReadFile(filepath.Join(state, "mm_session_1.json"))
	if !strings.Contains(string(b), "Add unit test.") {
		t.Fatalf("minimax session did not record continuation: %s", b)
	}
}
