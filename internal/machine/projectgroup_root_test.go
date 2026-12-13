package machine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// repoAtPath makes a Git repository with one commit at dir.
func repoAtPath(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"commit", "-q", "--allow-empty", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if args[0] == "add" {
			_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte(filepath.Base(dir)+"\n"), 0o644)
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

func setGroupRoot(n *Machine, id, root string, off []string, members ...string) error {
	g := &identityv1.SetProjectGroup{ProjectId: id, RootPath: root}
	for _, m := range members {
		g.Members = append(g.Members, &identityv1.ProjectGroupMember{ProjectId: m, OffByDefault: strings.Contains(","+strings.Join(off, ",")+",", ","+m+",")})
	}
	_, err := n.execAdmin(context.Background(), &identityv1.AdminCommand{Command: &identityv1.AdminCommand_SetProjectGroup{SetProjectGroup: g}})
	return err
}

// A project group with a root folder: its rules, how it is listed, the repositories found in
// it, an in-place project of the folder made the group, a changed copy keeping a session's
// workspace, and which sessions count as a member's (docs/project-groups.md §3.2, §4.1.1,
// §4.3.6, §4.7, §4.8.3; A14).
func TestProjectGroupRoot(t *testing.T) {
	h := newHarness(t, DefaultLimits())
	ctx := context.Background()
	n := h.n
	shop := filepath.Join(t.TempDir(), "shop")
	api := repoAtPath(t, filepath.Join(shop, "api"))
	web := repoAtPath(t, filepath.Join(shop, "services", "web"))
	_ = os.WriteFile(filepath.Join(shop, "AGENTS.md"), []byte("shop\n"), 0o644)
	outside := testRepo(t)
	for id, dir := range map[string]string{"shop-api": api, "shop-web": web, "lone": outside} {
		if err := addProject(n, &identityv1.AddProject{ProjectId: id, Path: dir}); err != nil {
			t.Fatal(err)
		}
	}

	repos, err := ReposUnder(ctx, shop)
	if err != nil || len(repos) != 2 || !strings.HasSuffix(repos[0].Path, "api") || !strings.HasSuffix(repos[1].Path, filepath.Join("services", "web")) {
		t.Fatalf("repositories in the root: %v %v", repos, err)
	}
	if _, err := ReposUnder(ctx, filepath.Join(shop, "nope")); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("a folder not there: %v", err)
	}

	for _, c := range []struct {
		name, root string
		off        []string
		members    []string
		code       connect.Code
		says       string
	}{
		{"no folder", filepath.Join(shop, "nope"), nil, []string{"shop-api", "shop-web"}, connect.CodeInvalidArgument, "no folder"},
		{"a repository", api, nil, []string{"shop-api", "shop-web"}, connect.CodeInvalidArgument, "is in a Git repository"},
		{"a member outside", shop, nil, []string{"shop-api", "lone"}, connect.CodeInvalidArgument, "not in the root folder"},
		{"all off", shop, []string{"shop-api", "shop-web"}, []string{"shop-api", "shop-web"}, connect.CodeInvalidArgument, "leave one on"},
		{"relative", "code/shop", nil, []string{"shop-api", "shop-web"}, connect.CodeInvalidArgument, "not a full path"},
	} {
		if err := setGroupRoot(n, "shop", c.root, c.off, c.members...); connect.CodeOf(err) != c.code || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", c.name, err)
		}
	}

	// An in-place project of the root folder becomes the group, its name kept (§4.7).
	if err := addProject(n, &identityv1.AddProject{ProjectId: "shop", Path: shop, Workspace: identityv1.Workspace_WORKSPACE_IN_PLACE}); err != nil {
		t.Fatal(err)
	}
	if err := setGroupRoot(n, "other", shop, nil, "shop-api", "shop-web"); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("a second project of the folder: %v", err)
	}
	if err := setGroupRoot(n, "shop", shop, []string{"shop-web"}, "shop-api", "shop-web"); err != nil {
		t.Fatal(err)
	}
	res, err := (&machineService{n: n}).projects(ctx, &Principal{Kind: PrincipalOwner}, true)
	if err != nil {
		t.Fatal(err)
	}
	var g *machinev1.Project
	for _, p := range res.Projects {
		if p.ProjectId == "shop" {
			g = p
		}
	}
	if g == nil || !samePath(g.Path, shop) || len(g.Members) != 2 || g.Members[0].OffByDefault || !g.Members[1].OffByDefault || g.Workspace != identityv1.Workspace_WORKSPACE_WORKTREE {
		t.Fatalf("the group as listed: %v", g)
	}
	if err := setGroupRoot(n, "shop", "", nil, "shop-api", "shop-web"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("the root folder taken away: %v", err)
	}

	// A copy changed keeps the workspace, named.
	start := func(prompt string, mode identityv1.Workspace) string {
		r, err := h.e.StartSession(ctx, h.kp(), &sessionv1.StartSessionRequest{
			ProjectId:      "shop",
			ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted"},
			RuntimeMode:    identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
			Workspace:      &sessionv1.WorkspaceStrategy{Mode: mode},
			InitialPrompt:  prompt,
		})
		if err != nil {
			t.Fatal(err)
		}
		return r.Session.SessionId
	}
	id := start("write AGENTS.md|changed", identityv1.Workspace_WORKSPACE_WORKTREE)
	sess := h.wait(id, idle)
	if ms := sess.GetWorkspaceStrategy().GetMembers(); len(ms) != 1 || ms[0].ProjectId != "shop-api" {
		t.Fatalf("members by default: %v", ms)
	}
	if w := h.listed(id); w == nil || w.Block != machinev1.WorkspaceBlock_WORKSPACE_BLOCK_LOCAL_FILES || w.BlockPath != "AGENTS.md" {
		t.Fatalf("listed with a changed copy: %v", w)
	}
	if b, _ := os.ReadFile(filepath.Join(shop, "AGENTS.md")); string(b) != "shop\n" {
		t.Errorf("the root's file changed: %q", b)
	}
	if err := os.WriteFile(filepath.Join(sess.GetWorkspaceStrategy().GetWorktreePath(), "AGENTS.md"), []byte("shop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(sess.GetWorkspaceStrategy().GetWorktreePath(), "AGENTS.md"))
	if err := h.release(id); err != nil {
		t.Fatalf("release with the copy gone: %v", err)
	}

	// A worktree session of the group is not its members'; an in-place one is (A14, §4.8.3).
	activeWhile := func(mode identityv1.Workspace) map[string]uint32 {
		id := start("sleep 1500ms", mode)
		deadline := time.Now().Add(10 * time.Second)
		for n.ActiveByProject()["shop"] == 0 && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		got := n.ActiveByProject()
		h.wait(id, idle)
		return got
	}
	if a := activeWhile(identityv1.Workspace_WORKSPACE_WORKTREE); a["shop"] != 1 || a["shop-api"] != 0 {
		t.Errorf("a worktree session: %v", a)
	}
	if a := activeWhile(identityv1.Workspace_WORKSPACE_IN_PLACE); a["shop"] != 1 || a["shop-api"] != 1 || a["shop-web"] != 0 {
		t.Errorf("an in-place session: %v", a)
	}
}
