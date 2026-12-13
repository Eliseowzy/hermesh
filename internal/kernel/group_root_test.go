package kernel

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// shopRoot is a root folder ~/code/shop with api, services/web and infra in it, and loose
// files: two at the top, one beside web, a folder .worktreeinclude names and one it does not.
func shopRoot(t *testing.T, eng *Engine) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "shop")
	groupRepo(t, root, "api")
	groupRepo(t, filepath.Join(root, "services"), "web")
	groupRepo(t, root, "infra")
	for rel, body := range map[string]string{
		"AGENTS.md":                  "shop rules\n",
		"docker-compose.yml":         "services: {}\n",
		".worktreeinclude":           "# shared scripts\nscripts/\n",
		"services/README.md":         "services\n",
		"scripts/dev.sh":             "cat ../api/README.md\n",
		"scripts/lib/util.sh":        "true\n",
		"node_modules/left/index.js": "left out\n",
		"services/cache/blob.bin":    "left out\n",
		"services/web/../notes.txt":  "beside web\n",
	} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for id, rel := range map[string]string{"shop-api": "api", "shop-web": "services/web", "shop-infra": "infra"} {
		if err := eng.SyncWorkspace(id, filepath.Join(root, rel), "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := eng.SyncGroup("shop", root, "", []string{"shop-api", "shop-web", "shop-infra"}, []string{"shop-infra"}); err != nil {
		t.Fatal(err)
	}
	return root
}

// A group with a root folder: its members laid out as in the root, the root's loose files
// copied in as the session's own, the members off by default left out, one added mid-session
// (docs/project-groups.md §4.3.2, §4.3.5, §4.3.6, §4.3.7; A2, A18).
func TestGroupSessionRoot(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	shop := shopRoot(t, eng)
	owner := OwnerPrincipal("dev_owner", "Owner")

	if _, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{ProjectId: "shop", MemberProjectIds: []string{"nope"}}); err == nil || !strings.Contains(err.Error(), "not in the project group") {
		t.Fatalf("a project not in the group: %v", err)
	}
	if _, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{ProjectId: "shop-api", MemberProjectIds: []string{"shop-web"}}); err == nil {
		t.Fatal("member_project_ids on a project")
	}

	res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "shop",
		RuntimeMode:   identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		InitialPrompt: "write services/web/page.txt|hello\nwrite docker-compose.yml|changed\ninspect system",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := res.Session.SessionId
	p := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	ws := p.Session.GetWorkspaceStrategy().GetWorktreePath()
	mounts := map[string]string{}
	for _, m := range p.Session.GetWorkspaceStrategy().GetMembers() {
		mounts[m.ProjectId] = m.Mount
	}
	if len(mounts) != 2 || mounts["shop-api"] != "api" || mounts["shop-web"] != "services/web" {
		t.Fatalf("members: %v", mounts)
	}
	for _, rel := range []string{"AGENTS.md", ".worktreeinclude", "services/README.md", "services/notes.txt", "scripts/dev.sh", "scripts/lib/util.sh"} {
		if _, err := os.Stat(filepath.Join(ws, rel)); err != nil {
			t.Errorf("copy %s: %v", rel, err)
		}
	}
	for _, rel := range []string{"infra", "node_modules", "services/cache"} {
		if _, err := os.Stat(filepath.Join(ws, rel)); !os.IsNotExist(err) {
			t.Errorf("%s copied: %v", rel, err)
		}
	}
	// The agent's change to a copy stays in the session; the root's file is as it was.
	if b, _ := os.ReadFile(filepath.Join(shop, "docker-compose.yml")); string(b) != "services: {}\n" {
		t.Errorf("the root's file: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(ws, "docker-compose.yml")); string(b) != "changed" {
		t.Errorf("the copy: %q", b)
	}
	if fi, err := os.Lstat(filepath.Join(ws, "AGENTS.md")); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		t.Errorf("a copy is a link: %v", err)
	}
	// The scripts' paths to the members reach the session's own worktrees.
	if b, err := os.ReadFile(filepath.Join(ws, "scripts", "..", "api", "README.md")); err != nil || strings.TrimSpace(string(b)) != "api" { // Git on Windows checks it out with CRLF
		t.Errorf("../api from scripts: %q %v", b, err)
	}
	if b, _ := os.ReadFile(filepath.Join(ws, "services", "web", "page.txt")); string(b) != "hello" {
		t.Errorf("the agent's file: %q", b)
	}
	for _, s := range []string{"laid out as in the group's root folder", "services/web/ is the project shop-web", "copies of the root folder's files"} {
		if !strings.Contains(p.Session.Result, s) {
			t.Errorf("layout note lacks %q:\n%s", s, p.Session.Result)
		}
	}
	// Changes are the members' only: no copy in them.
	ckpts, _ := eng.st.Checkpoints(sid)
	for _, f := range ckpts[len(ckpts)-1].Files {
		if f.ProjectId == "" {
			t.Errorf("a change in no member: %v", f)
		}
	}

	// The file view: copies marked; a turn's files read from each member's own checkpoint.
	ls, err := eng.ListFiles(ctx, owner, &sessionv1.ListFilesRequest{SessionId: sid})
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]*sessionv1.FileEntry{}
	for _, x := range ls.Entries {
		entries[x.Name] = x
	}
	if entries["api"] == nil || entries["api"].Copy || entries["services"] == nil || !entries["AGENTS.md"].GetCopy() || !entries["scripts"].GetCopy() {
		t.Errorf("the workspace's files: %v", ls.Entries)
	}
	run1 := p.Runs[0].RunId
	ls, err = eng.ListFiles(ctx, owner, &sessionv1.ListFilesRequest{SessionId: sid, RunId: run1})
	if err != nil || len(ls.Entries) != 2 || ls.Entries[0].Name != "api" || ls.Entries[1].Name != "services" {
		t.Errorf("turn 1's top: %v %v", ls, err)
	}
	ls, err = eng.ListFiles(ctx, owner, &sessionv1.ListFilesRequest{SessionId: sid, RunId: run1, Dir: "services/web"})
	if err != nil || ls.Dir != "services/web" || !slices.ContainsFunc(ls.Entries, func(x *sessionv1.FileEntry) bool { return x.Name == "page.txt" }) {
		t.Errorf("turn 1's services/web: %v %v", ls, err)
	}
	rf, err := eng.ReadFile(ctx, owner, &sessionv1.ReadFileRequest{SessionId: sid, RunId: run1, Path: "services/web/page.txt"})
	if err != nil || rf.Text != "hello" || rf.Turn != 1 {
		t.Errorf("turn 1's page.txt: %v %v", rf, err)
	}
	rs, err := eng.ResolveFiles(ctx, owner, &sessionv1.ResolveFilesRequest{SessionId: sid, Paths: []string{"services/web/page.txt", filepath.Join(ws, "api"), "AGENTS.md", "nope.txt"}})
	if err != nil || len(rs.Files) != 4 || rs.Files[0].Kind != sessionv1.FileRefKind_FILE_REF_KIND_FILE || rs.Files[0].Path != "services/web/page.txt" ||
		rs.Files[1].Kind != sessionv1.FileRefKind_FILE_REF_KIND_FOLDER || rs.Files[1].Path != "api" ||
		rs.Files[2].Kind != sessionv1.FileRefKind_FILE_REF_KIND_FILE || rs.Files[3].Kind != sessionv1.FileRefKind_FILE_REF_KIND_MISSING {
		t.Errorf("resolve: %v %v", rs, err)
	}

	// The changed copy keeps the workspace; so does a file the agent made beside the members.
	ms := []string{"api", "services/web"}
	if rel, changed, err := eng.GroupStray(sid, ws, ms); err != nil || rel != "docker-compose.yml" || !changed {
		t.Errorf("stray: %q %v %v", rel, changed, err)
	}
	_ = os.WriteFile(filepath.Join(ws, "docker-compose.yml"), []byte("services: {}\n"), 0o644)
	if b, _ := os.ReadFile(filepath.Join(ws, "docker-compose.yml")); string(b) != "services: {}\n" {
		t.Fatal(string(b))
	}
	_ = os.Remove(filepath.Join(ws, "docker-compose.yml"))
	if err := os.WriteFile(filepath.Join(ws, "services", "todo.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rel, changed, _ := eng.GroupStray(sid, ws, ms); rel != "services/todo.md" || changed {
		t.Errorf("stray: %q %v", rel, changed)
	}
	_ = os.Remove(filepath.Join(ws, "services", "todo.md"))
	if rel, _, _ := eng.GroupStray(sid, ws, ms); rel != "" {
		t.Errorf("stray with only copies: %q", rel)
	}

	// Released, then made again at the next turn, copies with it.
	sess, _ := eng.st.Session(sid)
	eng.sup.Detach(sess.ActiveProviderSessionId, false)
	if err := eng.RemoveGroupWorkspace(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ws); !os.IsNotExist(err) {
		t.Fatalf("workspace left after release: %v", err)
	}
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{SessionId: sid, Text: "say again"}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	for _, rel := range []string{"docker-compose.yml", "scripts/dev.sh", "services/web/page.txt"} {
		if _, err := os.Stat(filepath.Join(ws, rel)); err != nil {
			t.Errorf("after restore, %s: %v", rel, err)
		}
	}

	// infra, off by default, added now: its worktree on the session's branch, its baseline in
	// the first checkpoint, its changes its own from the next turn.
	if _, err := eng.UpdateSession(ctx, owner, &sessionv1.UpdateSessionRequest{SessionId: sid, AddMemberProjectIds: []string{"shop-infra", "shop-api"}}); err != nil {
		t.Fatal(err)
	}
	if got := gitOut(t, filepath.Join(ws, "infra"), "branch", "--show-current"); got != "hermesh/"+sid {
		t.Errorf("infra is on %q", got)
	}
	sess, _ = eng.st.Session(sid)
	if n := len(sess.GetWorkspaceStrategy().GetMembers()); n != 3 {
		t.Fatalf("members after the add: %v", sess.GetWorkspaceStrategy().GetMembers())
	}
	ckpts, _ = eng.st.Checkpoints(sid)
	if MemberCheckpointOf(ckpts[0], "shop-infra") == nil {
		t.Errorf("no baseline of infra: %v", ckpts[0].Members)
	}
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid, RuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS, Text: "write infra/main.tf|x\necho-prompt",
	}); err != nil {
		t.Fatal(err)
	}
	p = waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if !strings.Contains(p.Session.Result, "projects were added") || !strings.Contains(p.Session.Result, "infra/ is the project shop-infra") {
		t.Errorf("the next turn's prompt lacks the new layout:\n%s", p.Session.Result)
	}
	d, err := eng.GetDiff(ctx, owner, &sessionv1.GetDiffRequest{SessionId: sid, ProjectId: "shop-infra"})
	if err != nil || len(d.Files) != 1 || d.Files[0].Path != "infra/main.tf" {
		t.Fatalf("infra's diff: %v %v", d, err)
	}
	if _, err := eng.UpdateSession(ctx, owner, &sessionv1.UpdateSessionRequest{SessionId: sid, AddMemberProjectIds: []string{"shop-other"}}); err == nil {
		t.Error("added a project not in the group")
	}

	// A new session takes only the members asked for.
	res, err = eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{ProjectId: "shop", MemberProjectIds: []string{"shop-infra"}, InitialPrompt: "say hi"})
	if err != nil {
		t.Fatal(err)
	}
	p = waitForSessionStatus(t, eng, owner, res.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if ms := p.Session.GetWorkspaceStrategy().GetMembers(); len(ms) != 1 || ms[0].Mount != "infra" {
		t.Errorf("members asked for: %v", ms)
	}
	if _, err := os.Stat(filepath.Join(p.Session.GetWorkspaceStrategy().GetWorktreePath(), "services")); !os.IsNotExist(err) {
		t.Errorf("the folder on the way to a member not taken: %v", err)
	}
}

// A group with a root folder works in place there: each member in its own checkout, on its
// own branch, its changes and status its own; while it runs it counts as each member's and
// holds back a member's in-place session that would switch branches (§4.7, §4.8.3).
func TestGroupSessionInPlace(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	shop := shopRoot(t, eng)
	owner := OwnerPrincipal("dev_owner", "Owner")
	inPlace := &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE}

	if _, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{ProjectId: "shop", Workspace: &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE, BaseRef: "main"}}); err == nil {
		t.Error("an in-place group session took a base ref")
	}
	res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "shop",
		RuntimeMode:   identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		Workspace:     inPlace,
		InitialPrompt: "write api/x.txt|in place\nsleep 1500ms\ninspect system",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := res.Session.SessionId
	deadline := time.Now().Add(10 * time.Second)
	for eng.busyInPlaceSession("shop-api", "") == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if b := eng.busyInPlaceSession("shop-api", ""); b == nil || b.SessionId != sid {
		t.Errorf("the member's in-place lock: %v", b)
	}
	if n := eng.ActiveInPlaceMembers(map[string]uint32{"shop": 1})["shop-web"]; n != 1 {
		t.Errorf("active in shop-web: %d", n)
	}
	p := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if eng.busyInPlaceSession("shop-api", "") != nil {
		t.Error("the lock is held after the turn")
	}
	if b, err := os.ReadFile(filepath.Join(shop, "api", "x.txt")); err != nil || string(b) != "in place" {
		t.Fatalf("the member's own checkout: %q %v", b, err)
	}
	if !strings.Contains(p.Session.Result, "works in place in the root folder") {
		t.Errorf("layout note:\n%s", p.Session.Result)
	}
	gs := p.Session.GetGitStatus()
	if gs.GetState() != sessionv1.GitState_GIT_STATE_DIRTY || len(gs.GetMembers()) != 2 || gs.GetBranch() != "main" {
		t.Errorf("git status: %v", gs)
	}
	d, err := eng.GetDiff(ctx, owner, &sessionv1.GetDiffRequest{SessionId: sid})
	if err != nil || len(d.Files) != 1 || d.Files[0].Path != "api/x.txt" || d.Files[0].ProjectId != "shop-api" {
		t.Fatalf("diff: %v %v", d, err)
	}
	if _, err := eng.RollbackCheckpoint(ctx, owner, &sessionv1.RollbackCheckpointRequest{
		SessionId: sid, BeforeRunOrdinal: 1, Mode: sessionv1.RewindMode_REWIND_MODE_CODE_ONLY,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(shop, "api", "x.txt")); !os.IsNotExist(err) {
		t.Errorf("api/x.txt after the rollback: %v", err)
	}
	if got := gitOut(t, filepath.Join(shop, "api"), "branch", "--show-current"); got != "main" {
		t.Errorf("api's branch: %q", got)
	}
}

// Two sessions of a group at once, writing the same file of the same member: each in its own
// worktrees, on its own branch, neither seeing the other's (A1).
func TestGroupSessionsSideBySide(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	shopRoot(t, eng)
	owner := OwnerPrincipal("dev_owner", "Owner")
	var ids []string
	for _, v := range []string{"one", "two"} {
		res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
			ProjectId:     "shop",
			RuntimeMode:   identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
			InitialPrompt: "sleep 300ms\nwrite api/same.txt|" + v,
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, res.Session.SessionId)
	}
	roots := map[string]bool{}
	for i, id := range ids {
		p := waitForSessionStatus(t, eng, owner, id, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
		ws := p.Session.GetWorkspaceStrategy().GetWorktreePath()
		roots[ws] = true
		if b, _ := os.ReadFile(filepath.Join(ws, "api", "same.txt")); string(b) != []string{"one", "two"}[i] {
			t.Errorf("session %d reads %q", i, b)
		}
		if got := gitOut(t, filepath.Join(ws, "api"), "branch", "--show-current"); got != "hermesh/"+id {
			t.Errorf("session %d is on %q", i, got)
		}
	}
	if len(roots) != 2 {
		t.Errorf("one workspace for both: %v", roots)
	}
}
