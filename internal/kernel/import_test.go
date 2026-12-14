package kernel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
)

// importableDriver is a scripted agent that also keeps conversations of its own, as Codex does.
type importableDriver struct {
	*scripted.Driver
	mu    sync.Mutex
	convs []*runtime.NativeConversation // the most recently updated first
	gate  chan struct{}                 // when set, each read waits for a value
	// listErr, when set, is what listing gives; lists counts the lists asked for.
	listErr error
	lists   int
}

func (d *importableDriver) add(c *runtime.NativeConversation) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.convs = append([]*runtime.NativeConversation{c}, d.convs...)
}

func (d *importableDriver) ListNativeSessions(_ context.Context, _ *sessionv1.ProviderInstanceConfig, opts runtime.NativeListOptions) ([]runtime.NativeSession, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lists++
	if d.listErr != nil {
		return nil, false, d.listErr
	}
	var out []runtime.NativeSession
	for _, c := range d.convs {
		if !opts.Since.IsZero() && c.UpdatedAt.Before(opts.Since) {
			break
		}
		if opts.Max > 0 && len(out) == opts.Max {
			return out, true, nil
		}
		out = append(out, c.NativeSession)
	}
	return out, false, nil
}

func (d *importableDriver) ReadNativeSession(ctx context.Context, _ *sessionv1.ProviderInstanceConfig, id string, maxTurns int) (*runtime.NativeConversation, error) {
	if d.gate != nil {
		select {
		case <-d.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, c := range d.convs {
		if c.ID == id {
			cp := *c
			if len(cp.Turns) > maxTurns {
				cp.Turns, cp.Earlier = cp.Turns[len(cp.Turns)-maxTurns:], true
			}
			return &cp, nil
		}
	}
	return nil, fmt.Errorf("no thread %s", id)
}

func conv(id, cwd, title string, updated time.Time, turns ...runtime.NativeTurn) *runtime.NativeConversation {
	if len(turns) == 0 {
		turns = []runtime.NativeTurn{{ID: id + "_t1", Prompt: "Question about " + title, Replies: []string{"Answer about " + title}, Status: sessionv1.RunStatus_RUN_STATUS_COMPLETED, StartedAt: updated, CompletedAt: updated}}
	}
	return &runtime.NativeConversation{NativeSession: runtime.NativeSession{ID: id, Title: title, Preview: "Question about " + title, Cwd: cwd, CreatedAt: updated.Add(-time.Hour), UpdatedAt: updated}, Turns: turns}
}

type importWorld struct {
	t     *testing.T
	eng   *Engine
	drv   *importableDriver
	owner *Principal
	repo  string // the project "repo"
	other string // a folder that is no project
	temp  string // in the system's temporary folder
}

func newImportWorld(t *testing.T, autoEvery time.Duration) *importWorld {
	t.Helper()
	w := &importWorld{t: t, owner: OwnerPrincipal("dev_owner", "Owner"), repo: initGitProject(t), drv: &importableDriver{Driver: scripted.NewNamed("importable")}}
	home := t.TempDir()
	t.Setenv("HOME", home) // ~/.codex/worktrees is the agent's own
	w.other = filepath.Join(home, "code", "web")
	if err := os.MkdirAll(w.other, 0o755); err != nil {
		t.Fatal(err)
	}
	w.temp = t.TempDir()
	eng, err := Open(Config{
		DataDir:         t.TempDir(),
		MachineID:       "m_test",
		Drivers:         map[string]runtime.Driver{"scripted": scripted.NewDriver(), "importable": w.drv},
		IncludeScripted: true,
		AutoImportEvery: autoEvery,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { eng.Close() })
	w.eng = eng
	// The test's folders are all in the system's temporary folder: only these count as such.
	roots := temporaryRoots
	temporaryRoots = func(*Engine) []string { return []string{w.temp, filepath.Join(home, ".codex", "worktrees")} }
	t.Cleanup(func() { temporaryRoots = roots })
	if _, err := eng.UpsertProviderInstance(context.Background(), w.owner, &sessionv1.ProviderInstanceConfig{InstanceId: "importable", Driver: "importable", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := eng.SyncWorkspace("repo", w.repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *importWorld) list(req *sessionv1.ListImportableSessionsRequest) *sessionv1.ListImportableSessionsResponse {
	w.t.Helper()
	req.InstanceId = "importable"
	res, err := w.eng.ListImportableSessions(context.Background(), w.owner, req)
	if err != nil {
		w.t.Fatal(err)
	}
	return res
}

func (w *importWorld) waitJob(id string) *sessionv1.ImportJob {
	w.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		job, err := w.eng.GetImportJob(context.Background(), w.owner, &sessionv1.GetImportJobRequest{JobId: id})
		if err != nil {
			w.t.Fatal(err)
		}
		if !job.Running {
			return job
		}
		if time.Now().After(deadline) {
			w.t.Fatalf("job still running: %v", job)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestImportSession: one conversation imported shows its turns, keeps its times, works in its
// folder in place, says where it came from, and its next message resumes it; importing it
// again gives the same session.
func TestImportSession(t *testing.T) {
	ctx := context.Background()
	w := newImportWorld(t, 0)
	at := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	turns := make([]runtime.NativeTurn, 0, importMaxTurns+2)
	for i := range importMaxTurns + 2 {
		turns = append(turns, runtime.NativeTurn{ID: fmt.Sprintf("turn_%d", i), Prompt: fmt.Sprintf("question %d", i), Replies: []string{fmt.Sprintf("answer %d", i)},
			Status: sessionv1.RunStatus_RUN_STATUS_COMPLETED, StartedAt: at.Add(time.Duration(i) * time.Minute), CompletedAt: at.Add(time.Duration(i)*time.Minute + 30*time.Second)})
	}
	w.drv.add(conv("thr_long", w.repo, "", at, turns...))
	w.drv.add(conv("thr_login", w.repo, "Fix the login page", at.Add(time.Hour),
		runtime.NativeTurn{ID: "t1", Prompt: "The login page is blank.", Replies: []string{"Looking.", "Fixed the import."}, Status: sessionv1.RunStatus_RUN_STATUS_COMPLETED, StartedAt: at, CompletedAt: at.Add(time.Minute)},
		runtime.NativeTurn{ID: "t2", Prompt: "Now the tests.", Status: sessionv1.RunStatus_RUN_STATUS_INTERRUPTED, StartedAt: at.Add(2 * time.Minute)}))
	w.drv.add(conv("thr_web", w.other, "Elsewhere", at))
	// It goes on with the model and effort it was using.
	for _, c := range w.drv.convs {
		if c.ID == "thr_login" {
			c.Model, c.Effort = "native-model", "xhigh"
		}
	}

	imp, err := w.eng.ImportSession(ctx, w.owner, &sessionv1.ImportSessionRequest{CommandId: "cmd_1", ProjectId: "repo", InstanceId: "importable", NativeId: "thr_login"})
	if err != nil {
		t.Fatal(err)
	}
	sid := imp.Session.SessionId
	proj, err := w.eng.GetSession(ctx, w.owner, sid)
	if err != nil {
		t.Fatal(err)
	}
	s := proj.Session
	if s.Title != "Fix the login page" || s.Status != sessionv1.SessionStatus_SESSION_STATUS_IDLE ||
		s.WorkspaceStrategy.GetMode() != identityv1.Workspace_WORKSPACE_IN_PLACE || s.Branch != "main" ||
		s.Progress.GetTurnCount() != 2 || s.Result != "Fixed the import." ||
		s.GetImportedFrom().GetDriver() != "importable" || s.GetImportedFrom().GetEarlierOmitted() ||
		!s.UpdatedAt.AsTime().Equal(at.Add(time.Hour)) ||
		s.ModelSelection.GetModel() != "native-model" || runtime.SelectionEffort(s.ModelSelection) != "xhigh" {
		t.Fatalf("session %+v", s)
	}
	if len(proj.Runs) != 2 || proj.Runs[0].Prompt != "The login page is blank." || proj.Runs[0].NativeLastItemId != "t1" ||
		proj.Runs[1].Status != sessionv1.RunStatus_RUN_STATUS_INTERRUPTED || !proj.Runs[1].StartedAt.AsTime().Equal(at.Add(2*time.Minute)) {
		t.Fatalf("runs %v", proj.Runs)
	}
	var texts []string
	for _, it := range proj.Items {
		texts = append(texts, it.Kind.String()+": "+it.Text)
	}
	if strings.Join(texts, "|") != "TURN_ITEM_KIND_USER_MESSAGE: The login page is blank.|TURN_ITEM_KIND_ASSISTANT_MESSAGE: Looking.|TURN_ITEM_KIND_ASSISTANT_MESSAGE: Fixed the import.|TURN_ITEM_KIND_USER_MESSAGE: Now the tests." {
		t.Fatalf("items %q", texts)
	}
	again, err := w.eng.ImportSession(ctx, w.owner, &sessionv1.ImportSessionRequest{CommandId: "cmd_2", ProjectId: "repo", InstanceId: "importable", NativeId: "thr_login"})
	if err != nil || !again.AlreadyImported || again.Session.SessionId != sid {
		t.Fatalf("import again: %v %v", again, err)
	}

	// The next message resumes the conversation itself.
	if _, err := w.eng.DispatchMessage(ctx, w.owner, &sessionv1.DispatchMessageRequest{SessionId: sid, Text: "Go on."}); err != nil {
		t.Fatal(err)
	}
	proj = waitForSessionStatus(t, w.eng, w.owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if w.drv.StartCount() != 1 || len(proj.Runs) != 3 || proj.Runs[2].Status != sessionv1.RunStatus_RUN_STATUS_COMPLETED {
		t.Fatalf("after a message: %d starts, runs %v", w.drv.StartCount(), proj.Runs)
	}
	pss, _ := w.eng.st.ProviderSessions(sid)
	if len(pss) != 1 || pss[0].ResumeCursor != "thr_login" {
		t.Fatalf("provider sessions %v", pss)
	}

	// A long conversation: its latest turns, and that the agent has the earlier ones.
	long, err := w.eng.ImportSession(ctx, w.owner, &sessionv1.ImportSessionRequest{ProjectId: "repo", InstanceId: "importable", NativeId: "thr_long"})
	if err != nil {
		t.Fatal(err)
	}
	proj, _ = w.eng.GetSession(ctx, w.owner, long.Session.SessionId)
	if len(proj.Runs) != importMaxTurns || proj.Runs[0].Prompt != "question 2" || proj.Session.Title == "" || !proj.Session.GetImportedFrom().GetEarlierOmitted() {
		t.Fatalf("long: %d runs, first %q, title %q", len(proj.Runs), proj.Runs[0].Prompt, proj.Session.Title)
	}

	// Not into a project whose folder it is not in, not by an agent, not from an agent that keeps none.
	if _, err := w.eng.ImportSession(ctx, w.owner, &sessionv1.ImportSessionRequest{ProjectId: "repo", InstanceId: "importable", NativeId: "thr_web"}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("from another folder: %v", err)
	}
	agent := GrantPrincipal(&identityv1.Grant{ClientId: "bot", ProjectIds: []string{"repo"}})
	if _, err := w.eng.ListImportableSessions(ctx, agent, &sessionv1.ListImportableSessionsRequest{InstanceId: "importable"}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("an agent listed: %v", err)
	}
	if _, err := w.eng.ListImportableSessions(ctx, w.owner, &sessionv1.ListImportableSessionsRequest{InstanceId: "scripted"}); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("from an agent that keeps none: %v", err)
	}
}

// TestListImportableSessions: by folder, the most recently updated first, with counts, the
// project each is, and the temporary ones marked; a folder's page; what a search finds; one
// project's; and the window.
func TestListImportableSessions(t *testing.T) {
	w := newImportWorld(t, 0)
	now := time.Now()
	for i := range 7 {
		w.drv.add(conv(fmt.Sprintf("r%d", i), w.repo, fmt.Sprintf("Repo task %d", i), now.Add(-time.Duration(40-i)*time.Hour)))
	}
	w.drv.add(conv("web1", w.other, "Fix the table", now.Add(-time.Hour)))
	w.drv.add(conv("tmp1", w.temp, "A quick try", now.Add(-30*time.Minute)))
	w.drv.add(conv("gone", "/no/such/folder", "Deleted folder", now.Add(-20*time.Minute)))
	w.drv.add(conv("wt1", filepath.Join(os.Getenv("HOME"), ".codex", "worktrees", "a1"), "In a Codex worktree", now.Add(-10*time.Minute)))
	os.MkdirAll(filepath.Join(os.Getenv("HOME"), ".codex", "worktrees", "a1"), 0o755)
	w.drv.add(conv("old", w.repo, "Last year", now.AddDate(-1, 0, 0)))
	// The list is read in reverse order of add: make it newest first, as agents give it.
	w.drv.convs = sortNewest(w.drv.convs)
	if _, err := w.eng.ImportSession(context.Background(), w.owner, &sessionv1.ImportSessionRequest{ProjectId: "repo", InstanceId: "importable", NativeId: "r6"}); err != nil {
		t.Fatal(err)
	}

	res := w.list(&sessionv1.ListImportableSessionsRequest{})
	if res.Total != 11 || res.Capped || res.AutoImport {
		t.Fatalf("total %d capped %v auto %v", res.Total, res.Capped, res.AutoImport)
	}
	got := map[string]*sessionv1.ImportableFolder{}
	var order []string
	for _, f := range res.Folders {
		got[f.Name] = f
		order = append(order, f.Name)
	}
	if strings.Join(order, " ") != "a1 folder "+filepath.Base(w.temp)+" web "+filepath.Base(w.repo) {
		t.Fatalf("folders in order %v", order)
	}
	repo := got[filepath.Base(w.repo)]
	if repo.ProjectId != "repo" || repo.Temporary || repo.Count != 7 || repo.Imported != 1 || len(repo.Sessions) != importFolderFirst ||
		repo.Sessions[0].NativeId != "r6" || repo.Sessions[0].SessionId == "" || repo.Sessions[1].SessionId != "" {
		t.Fatalf("repo %v", repo)
	}
	if web := got["web"]; web.ProjectId != "" || web.Temporary || web.Count != 1 {
		t.Fatalf("web %v", web)
	}
	for _, name := range []string{filepath.Base(w.temp), "folder", "a1"} {
		if !got[name].Temporary || got[name].Missing != (name == "folder") {
			t.Fatalf("%s temporary/missing: %v", name, got[name])
		}
	}

	page := w.list(&sessionv1.ListImportableSessionsRequest{Folder: w.repo, Offset: 5, Limit: 20})
	if len(page.Sessions) != 2 || page.Sessions[0].NativeId != "r1" || page.Sessions[1].NativeId != "r0" {
		t.Fatalf("page %v", page.Sessions)
	}
	found := w.list(&sessionv1.ListImportableSessionsRequest{Query: "TABLE"})
	if len(found.Sessions) != 1 || found.Sessions[0].NativeId != "web1" || found.Sessions[0].Folder != w.other {
		t.Fatalf("found %v", found.Sessions)
	}
	if one := w.list(&sessionv1.ListImportableSessionsRequest{ProjectId: "repo"}); len(one.Folders) != 1 || one.Total != 7 {
		t.Fatalf("project %v", one.Folders)
	}
	// Lists are read once in 30 seconds: drop them to read the window anew.
	w.eng.imports.lists = nil
	if all := w.list(&sessionv1.ListImportableSessionsRequest{Window: sessionv1.ImportWindow_IMPORT_WINDOW_ALL}); all.Total != 12 {
		t.Fatalf("all: %d", all.Total)
	}
}

func sortNewest(convs []*runtime.NativeConversation) []*runtime.NativeConversation {
	out := append([]*runtime.NativeConversation(nil), convs...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j].UpdatedAt.After(out[i].UpdatedAt) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// TestImportSessions: a job imports a whole folder and conversations named one by one, three
// at a time, reporting each; one that fails says why and the rest go on; a stopped job leaves
// those not started.
func TestImportSessions(t *testing.T) {
	ctx := context.Background()
	w := newImportWorld(t, 0)
	now := time.Now()
	for i := range 4 {
		w.drv.add(conv(fmt.Sprintf("r%d", i), w.repo, fmt.Sprintf("Repo task %d", i), now.Add(-time.Duration(10-i)*time.Hour)))
	}
	w.drv.add(conv("moved", w.other, "Now elsewhere", now.Add(-time.Hour)))
	w.drv.convs = sortNewest(w.drv.convs)

	res, err := w.eng.ImportSessions(ctx, w.owner, &sessionv1.ImportSessionsRequest{InstanceId: "importable", Items: []*sessionv1.ImportItem{
		{Folder: w.repo, ProjectId: "repo", WholeFolder: true, ExceptNativeIds: []string{"r1"}},
		{Folder: w.repo, ProjectId: "repo", NativeIds: []string{"r1", "r2", "moved"}}, // r1 named, r2 twice: once
	}})
	if err != nil {
		t.Fatal(err)
	}
	job := w.waitJob(res.Job.JobId)
	if job.Total != 5 || job.Done != 4 || job.Failed != 1 || job.Stopped || len(job.Items) != 5 {
		t.Fatalf("job %v", job)
	}
	for _, it := range job.Items {
		if it.NativeId == "moved" && (it.State != sessionv1.ImportState_IMPORT_STATE_FAILED || it.Code != "failed_precondition" || !strings.Contains(it.Message, "not in the project's folder")) {
			t.Fatalf("moved: %v", it)
		}
		if it.NativeId != "moved" && (it.State != sessionv1.ImportState_IMPORT_STATE_DONE || it.SessionId == "") {
			t.Fatalf("%s: %v", it.NativeId, it)
		}
	}
	// Everything imported: nothing left to do.
	if _, err := w.eng.ImportSessions(ctx, w.owner, &sessionv1.ImportSessionsRequest{InstanceId: "importable", Items: []*sessionv1.ImportItem{{Folder: w.repo, ProjectId: "repo", WholeFolder: true}}}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("again: %v", err)
	}
	// A folder that is no project yet must be added first (the owner does).
	if _, err := w.eng.ImportSessions(ctx, w.owner, &sessionv1.ImportSessionsRequest{InstanceId: "importable", Items: []*sessionv1.ImportItem{{Folder: w.other, WholeFolder: true}}}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("no project: %v", err)
	}

	// Stopped while its first three are being read: those three finish, the others are left.
	for i := range 6 {
		w.drv.add(conv(fmt.Sprintf("s%d", i), w.repo, fmt.Sprintf("Later %d", i), now.Add(-time.Duration(i)*time.Minute)))
	}
	w.eng.imports.lists = nil
	w.drv.gate = make(chan struct{})
	res, err = w.eng.ImportSessions(ctx, w.owner, &sessionv1.ImportSessionsRequest{InstanceId: "importable", Items: []*sessionv1.ImportItem{{Folder: w.repo, ProjectId: "repo", WholeFolder: true}}})
	if err != nil || res.Job.Total != 6 {
		t.Fatalf("second job %v %v", res, err)
	}
	if _, err := w.eng.ImportSessions(ctx, w.owner, &sessionv1.ImportSessionsRequest{InstanceId: "importable", Items: []*sessionv1.ImportItem{{Folder: w.repo, ProjectId: "repo", NativeIds: []string{"s0"}}}}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("while one runs: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := w.eng.StopImportJob(ctx, w.owner, &sessionv1.StopImportJobRequest{}); err != nil {
		t.Fatal(err)
	}
	close(w.drv.gate)
	job = w.waitJob("")
	stopped := 0
	for _, it := range job.Items {
		if it.State == sessionv1.ImportState_IMPORT_STATE_STOPPED {
			stopped++
		}
	}
	if !job.Stopped || stopped != 3 || job.Done != 3 || job.Failed != 0 {
		t.Fatalf("stopped job %v", job)
	}
}

// TestAutoImport: turned on, the conversations that start afterwards in a project's folder are
// imported by themselves; earlier ones and those in other folders are not.
func TestAutoImport(t *testing.T) {
	ctx := context.Background()
	w := newImportWorld(t, 50*time.Millisecond)
	now := time.Now()
	w.drv.add(conv("before", w.repo, "Before", now.Add(-time.Minute)))
	w.drv.convs[0].CreatedAt = now.Add(-time.Hour)
	if _, err := w.eng.SetAutoImport(ctx, w.owner, &sessionv1.SetAutoImportRequest{InstanceId: "importable", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if !w.list(&sessionv1.ListImportableSessionsRequest{}).AutoImport {
		t.Fatal("auto-import not reported on")
	}
	later := time.Now().Add(time.Second)
	after := conv("after", w.repo, "After", later)
	after.CreatedAt = later
	w.drv.add(after)
	elsewhere := conv("elsewhere", w.other, "Elsewhere", later)
	elsewhere.CreatedAt = later
	w.drv.add(elsewhere)

	deadline := time.Now().Add(5 * time.Second)
	for {
		b, _ := w.eng.importedSessions(&sessionv1.ProviderInstanceConfig{InstanceId: "importable", Driver: "importable"})
		imported := b.imported
		if imported["after"] != "" {
			if imported["before"] != "" || imported["elsewhere"] != "" {
				t.Fatalf("imported %v", imported)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not imported by itself")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := w.eng.SetAutoImport(ctx, w.owner, &sessionv1.SetAutoImportRequest{InstanceId: "importable"}); err != nil {
		t.Fatal(err)
	}
	if w.list(&sessionv1.ListImportableSessionsRequest{}).AutoImport {
		t.Fatal("auto-import still on")
	}
}

// The Codex app gives each chat outside a project a folder of its own under ~/Documents/Codex,
// and other programs keep theirs under hidden folders of the home: neither is a place of work
// to offer as a project.
func TestImportableCodexChatsAndHiddenFoldersAreTemporary(t *testing.T) {
	w := newImportWorld(t, 0)
	home, _ := os.UserHomeDir()
	chat := filepath.Join(home, "Documents", "Codex", "2026-11-21", "new-chat")
	tool := filepath.Join(home, ".slock", "agents", "a1b2")
	worktree := filepath.Join(w.other, ".claude", "worktrees", "fix-login")
	qoderChat := filepath.Join(home, "Documents", "Qoder", "2026-12-02", "5a77d59f")
	for _, d := range []string{chat, tool, worktree, qoderChat} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	w.drv.add(conv("chat", chat, "A chat", now.Add(-time.Hour)))
	w.drv.add(conv("tool", tool, "A tool's", now.Add(-2*time.Hour)))
	w.drv.add(conv("web", w.other, "In a folder of work", now.Add(-3*time.Hour)))
	w.drv.add(conv("wt", worktree, "In a Claude Code worktree", now.Add(-4*time.Hour)))
	w.drv.add(conv("qc", qoderChat, "A Qoder chat", now.Add(-5*time.Hour)))
	res, err := w.eng.ListImportableSessions(context.Background(), w.owner, &sessionv1.ListImportableSessionsRequest{InstanceId: "importable"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range res.Folders {
		got[f.Name] = f.Temporary
	}
	if !got["new-chat"] || !got["a1b2"] || !got["fix-login"] || !got["5a77d59f"] || got["web"] {
		t.Fatalf("temporary by folder: %v", got)
	}
}

// A conversation goes on with the model it used; one the agent no longer offers gives way to the default.
func TestImportKeepsTheModelOrTheDefault(t *testing.T) {
	ctx := context.Background()
	w := newImportWorld(t, 0)
	w.eng.cfg.ResolveSelection = func(_ string, sel *sessionv1.ModelSelection) (*sessionv1.ModelSelection, error) {
		switch sel.Model {
		case "":
			sel.Model = "default-model"
		case "retired-model":
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New(`no model "retired-model"`))
		}
		return sel, nil
	}
	now := time.Now()
	for _, c := range []struct{ id, model string }{{"kept", "current-model"}, {"retired", "retired-model"}} {
		cv := conv(c.id, w.repo, c.id, now)
		cv.Model, cv.Effort = c.model, "high"
		w.drv.add(cv)
	}
	for id, want := range map[string]string{"kept": "current-model", "retired": "default-model"} {
		res, err := w.eng.ImportSession(ctx, w.owner, &sessionv1.ImportSessionRequest{ProjectId: "repo", InstanceId: "importable", NativeId: id})
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if got := res.Session.ModelSelection.GetModel(); got != want {
			t.Fatalf("%s goes on with %q, want %q", id, got, want)
		}
	}
}

// Hermesh's own conversations with the agent are never offered: one begun in Hermesh, and the
// copy an imported session went on in (it opened elsewhere); the original stays imported.
func TestImportOffersNotHermeshsOwn(t *testing.T) {
	ctx := context.Background()
	w := newImportWorld(t, 0)
	now := time.Now()
	for _, id := range []string{"orig", "copy", "own", "theirs"} {
		w.drv.add(conv(id, w.repo, id, now))
	}
	imp, err := w.eng.ImportSession(ctx, w.owner, &sessionv1.ImportSessionRequest{ProjectId: "repo", InstanceId: "importable", NativeId: "orig"})
	if err != nil {
		t.Fatal(err)
	}
	// It went on in a copy; and Hermesh began a conversation of its own.
	if _, err := w.eng.st.Mutate(func(tx *store.Tx) error {
		pss, _ := w.eng.st.ProviderSessions(imp.Session.SessionId)
		pss[0].ResumeCursor, pss[0].NativeSessionId = "copy", "copy"
		if err := tx.PutProviderSession(pss[0]); err != nil {
			return err
		}
		mine := proto.Clone(imp.Session).(*sessionv1.Session)
		mine.SessionId, mine.ImportedFrom, mine.ActiveProviderSessionId = "s_own", nil, "ps_own"
		if err := tx.PutSessionPreserveUpdatedAt(mine); err != nil {
			return err
		}
		own := proto.Clone(pss[0]).(*sessionv1.ProviderSession)
		own.ProviderSessionId, own.SessionId, own.ResumeCursor, own.NativeSessionId = "ps_own", "s_own", "own", "own"
		return tx.PutProviderSession(own)
	}); err != nil {
		t.Fatal(err)
	}
	w.eng.imports.lists = nil
	res := w.list(&sessionv1.ListImportableSessionsRequest{Folder: w.repo})
	got := map[string]string{}
	for _, s := range res.Sessions {
		got[s.NativeId] = s.SessionId
	}
	if len(got) != 2 || got["orig"] != imp.Session.SessionId || got["theirs"] != "" {
		t.Fatalf("offered %v", got)
	}
	if _, err := w.eng.ImportSession(ctx, w.owner, &sessionv1.ImportSessionRequest{ProjectId: "repo", InstanceId: "importable", NativeId: "copy"}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("importing Hermesh's own: %v", err)
	}
}

// An agent that cannot be imported from (an ACP agent without session/list): the owner is told so,
// and the agent is not started again to ask for a while.
func TestImportFromAnAgentThatCannot(t *testing.T) {
	w := newImportWorld(t, 0)
	w.drv.listErr = runtime.ErrNotImportable
	for range 3 {
		_, err := w.eng.ListImportableSessions(context.Background(), w.owner, &sessionv1.ListImportableSessionsRequest{InstanceId: "importable"})
		if connect.CodeOf(err) != connect.CodeUnimplemented {
			t.Fatalf("listed: %v", err)
		}
	}
	if w.drv.lists != 1 {
		t.Fatalf("asked the agent %d times", w.drv.lists)
	}
}

// A conversation begun in a project group's root folder is imported as an in-place session
// of the group, with all its projects (docs/project-groups.md §4.10 item 6).
func TestImportIntoGroupRoot(t *testing.T) {
	ctx := context.Background()
	w := newImportWorld(t, 0)
	root := filepath.Join(t.TempDir(), "shop")
	groupRepo(t, root, "api")
	groupRepo(t, root, "web")
	for _, id := range []string{"api", "web"} {
		if err := w.eng.SyncWorkspace("shop-"+id, filepath.Join(root, id), "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.eng.SyncGroup("shop", root, "", []string{"shop-api", "shop-web"}, []string{"shop-web"}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	w.drv.add(conv("thr_shop", root, "Across the shop", at,
		runtime.NativeTurn{ID: "t1", Prompt: "Change both.", Replies: []string{"Done."}, Status: sessionv1.RunStatus_RUN_STATUS_COMPLETED, StartedAt: at, CompletedAt: at.Add(time.Minute)}))
	folders := w.list(&sessionv1.ListImportableSessionsRequest{InstanceId: "importable"})
	found := false
	for _, f := range folders.GetFolders() {
		if realDir(f.Path) == realDir(root) {
			found = f.ProjectId == "shop"
		}
	}
	if !found {
		t.Fatalf("the root folder is not the group's: %v", folders.GetFolders())
	}
	imp, err := w.eng.ImportSession(ctx, w.owner, &sessionv1.ImportSessionRequest{ProjectId: "shop", InstanceId: "importable", NativeId: "thr_shop"})
	if err != nil {
		t.Fatal(err)
	}
	strat := imp.Session.GetWorkspaceStrategy()
	if strat.GetMode() != identityv1.Workspace_WORKSPACE_IN_PLACE || len(strat.GetMembers()) != 2 || strat.GetMembers()[1].Mount != "web" {
		t.Fatalf("strategy: %v", strat)
	}
	if _, err := w.eng.DispatchMessage(ctx, w.owner, &sessionv1.DispatchMessageRequest{SessionId: imp.Session.SessionId, Text: "Go on."}); err != nil {
		t.Fatal(err)
	}
	p := waitForSessionStatus(t, w.eng, w.owner, imp.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if len(p.Session.GetGitStatus().GetMembers()) != 2 {
		t.Errorf("git status: %v", p.Session.GetGitStatus())
	}
}
