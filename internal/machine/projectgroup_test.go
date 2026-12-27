package machine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
)

func setGroup(n *Machine, id string, members ...string) error {
	g := &identityv1.SetProjectGroup{ProjectId: id}
	for _, m := range members {
		g.Members = append(g.Members, &identityv1.ProjectGroupMember{ProjectId: m})
	}
	_, err := n.execAdmin(context.Background(), &identityv1.AdminCommand{Command: &identityv1.AdminCommand_SetProjectGroup{SetProjectGroup: g}})
	return err
}

func removeProject(n *Machine, id string) error {
	_, err := n.execAdmin(context.Background(), &identityv1.AdminCommand{Command: &identityv1.AdminCommand_RemoveProject{RemoveProject: &identityv1.RemoveProject{ProjectId: id}}})
	return err
}

// A project group is made of two or more of the machine's Git projects; it shares their
// namespace, is listed with them as a worktree project with no folder, and keeps its
// members from being removed (docs/project-groups.md §4.1.1, §4.10).
func TestProjectGroupRules(t *testing.T) {
	n, err := Open(Config{DataDir: t.TempDir(), Discoverers: map[string]AgentDiscoverer{}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	api, web := testRepo(t), testRepo(t)
	for id, dir := range map[string]string{"api": api, "web": web} {
		if err := addProject(n, &identityv1.AddProject{ProjectId: id, Path: dir}); err != nil {
			t.Fatal(err)
		}
	}
	if err := addProject(n, &identityv1.AddProject{ProjectId: "notes", Path: t.TempDir(), Workspace: identityv1.Workspace_WORKSPACE_IN_PLACE}); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name    string
		id      string
		members []string
		code    connect.Code
		says    string
	}{
		{"one member", "shop", []string{"api"}, connect.CodeInvalidArgument, "at least two"},
		{"twice", "shop", []string{"api", "api"}, connect.CodeInvalidArgument, "twice"},
		{"unknown", "shop", []string{"api", "nope"}, connect.CodeInvalidArgument, `no project "nope"`},
		{"not a repository", "shop", []string{"api", "notes"}, connect.CodeInvalidArgument, "not a Git repository"},
		{"itself", "shop", []string{"api", "shop"}, connect.CodeInvalidArgument, "its own member"},
		{"a project's name", "api", []string{"web", "notes"}, connect.CodeAlreadyExists, "is a project"},
		{"bad name", "Shop!", []string{"api", "web"}, connect.CodeInvalidArgument, "lowercase"},
	} {
		if err := setGroup(n, c.id, c.members...); connect.CodeOf(err) != c.code || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", c.name, err)
		}
	}

	if err := setGroup(n, "shop", "api", "web"); err != nil {
		t.Fatal(err)
	}
	if err := setGroup(n, "outer", "shop", "api"); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "is a project group") {
		t.Fatalf("a group in a group: %v", err)
	}

	// Listed with the projects: a worktree project with no folder, its members named.
	res, err := (&machineService{n: n}).projects(context.Background(), &Principal{Kind: PrincipalOwner}, true)
	if err != nil {
		t.Fatal(err)
	}
	var shop *machinev1.Project
	for _, p := range res.Projects {
		if p.ProjectId == "shop" {
			shop = p
		}
	}
	if shop == nil || shop.Path != "" || !shop.Repo || shop.Workspace != identityv1.Workspace_WORKSPACE_WORKTREE ||
		len(shop.Members) != 2 || shop.Members[0].ProjectId != "api" || shop.Members[1].ProjectId != "web" {
		t.Fatalf("the group as listed: %v", shop)
	}
	if ws, err := n.sessions.Store().Workspace("shop"); err != nil || strings.Join(ws.Members, ",") != "api,web" {
		t.Fatalf("the sessions' workspace: %+v %v", ws, err)
	}

	// A member's folder moved: the group is listed still, no repository now (§4.11).
	if err := os.Rename(web, web+"-moved"); err != nil {
		t.Fatal(err)
	}
	res, err = (&machineService{n: n}).projects(context.Background(), &Principal{Kind: PrincipalOwner}, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range res.Projects {
		if p.ProjectId == "shop" && p.Repo {
			t.Fatal("a group with a member moved is listed as a repository")
		}
	}
	if err := os.Rename(web+"-moved", web); err != nil {
		t.Fatal(err)
	}

	// An app from before groups edits a project by adding it again: refused on a group.
	if err := addProject(n, &identityv1.AddProject{ProjectId: "shop", Path: api}); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "project group") {
		t.Fatalf("AddProject on a group: %v", err)
	}
	if p, _ := n.st.Project("shop"); p == nil || !p.Group() {
		t.Fatalf("the group became %+v", p)
	}

	// A member stays while it is in a group; the group goes without its members.
	if err := removeProject(n, "web"); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), `"shop"`) {
		t.Fatalf("removing a member: %v", err)
	}
	if err := removeProject(n, "shop"); err != nil {
		t.Fatal(err)
	}
	if p, _ := n.st.Project("web"); p == nil {
		t.Fatal("removing the group removed its member")
	}
	if err := removeProject(n, "web"); err != nil {
		t.Fatalf("removing a former member: %v", err)
	}
}

// A group session's workspace is listed and released as one: a member's own changes or a
// file at the top keep it, naming where; released, its branches stay and the next turn
// brings it back as it was (docs/project-groups.md §4.3.6, A7, A8).
func TestProjectGroupRelease(t *testing.T) {
	h := newHarness(t, DefaultLimits())
	ctx := context.Background()
	api, web := testRepo(t), testRepo(t)
	for id, dir := range map[string]string{"api": api, "web": web} {
		if err := addProject(h.n, &identityv1.AddProject{ProjectId: id, Path: dir}); err != nil {
			t.Fatal(err)
		}
	}
	if err := setGroup(h.n, "shop", "api", "web"); err != nil {
		t.Fatal(err)
	}
	res, err := h.e.StartSession(ctx, h.kp(), &sessionv1.StartSessionRequest{
		ProjectId:      "shop",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted"},
		RuntimeMode:    identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		InitialPrompt:  "write web/b.txt|two",
	})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Session.SessionId
	sess := h.wait(id, idle)
	root := sess.GetWorkspaceStrategy().GetWorktreePath()
	mount := map[string]string{}
	for _, m := range sess.GetWorkspaceStrategy().GetMembers() {
		mount[m.ProjectId] = m.Mount
	}
	webDir := filepath.Join(root, mount["web"])
	if _, err := os.Stat(filepath.Join(webDir, "b.txt")); err != nil {
		t.Fatal(err)
	}
	// The agent's own file is in the checkpoint: nothing keeps the workspace.
	if w := h.listed(id); w == nil || w.Path != root || w.Block != machinev1.WorkspaceBlock_WORKSPACE_BLOCK_UNSPECIFIED {
		t.Fatalf("listed: %v", w)
	}

	for _, c := range []struct {
		file  string
		block machinev1.WorkspaceBlock
		path  string
	}{
		{filepath.Join(webDir, "hand.txt"), machinev1.WorkspaceBlock_WORKSPACE_BLOCK_CHANGES, mount["web"] + "/hand.txt"},
		{filepath.Join(root, "notes.txt"), machinev1.WorkspaceBlock_WORKSPACE_BLOCK_LOCAL_FILES, "notes.txt"},
	} {
		if err := os.WriteFile(c.file, []byte("keep this"), 0o644); err != nil {
			t.Fatal(err)
		}
		if w := h.listed(id); w == nil || w.Block != c.block || w.BlockPath != c.path {
			t.Fatalf("listed with %s: %v", c.path, w)
		}
		if err := h.release(id); connect.CodeOf(err) != connect.CodeAborted {
			t.Fatalf("release with %s: %v", c.path, err)
		}
		if err := os.Remove(c.file); err != nil {
			t.Fatal(err)
		}
	}

	if err := h.release(id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("workspace after release: %v", err)
	}
	for _, repo := range []string{api, web} {
		if out := gitOut(t, repo, "branch", "--list", "hermesh/"+id); out == "" {
			t.Errorf("%s lost the session's branch", repo)
		}
		if out := gitOut(t, repo, "worktree", "list"); strings.Contains(out, id) {
			t.Errorf("%s still lists the worktree:\n%s", repo, out)
		}
	}

	h.send(id, "say back")
	h.wait(id, idle)
	if b, err := os.ReadFile(filepath.Join(webDir, "b.txt")); err != nil || string(b) != "two" {
		t.Fatalf("web/b.txt brought back: %q %v", b, err)
	}

	// Archived with a member's file edited by hand, another ignored, and a folder beside the
	// members: the first is saved, the others are asked about by where they are.
	put(t, webDir, "", map[string]string{"hand.txt": "keep this", "demo.mov": "x"})
	put(t, root, "", map[string]string{"notes/a.txt": "x", "plan.txt": "x"})
	if err := os.WriteFile(filepath.Join(web, ".git", "info", "exclude"), []byte("*.mov\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	check := h.checkArchive(id)
	if check.UncommittedFiles != 2 || !slices.Equal(check.LocalFiles, []string{mount["web"] + "/demo.mov", "notes/", "plan.txt"}) {
		t.Fatalf("asks about %v", check)
	}
	if ws := h.setArchived(id, true, 0, check.LocalFiles[:2]...); !ws.WorktreeKept {
		t.Fatalf("plan.txt was not agreed to: %v", ws)
	}
	h.setArchived(id, false, 0)
	if ws := h.setArchived(id, true, 0, check.LocalFiles...); ws.WorktreeKept || ws.ArchivedUncommittedFiles != 2 {
		t.Fatalf("archived: %v", ws)
	}
	h.setArchived(id, false, 0)
	for f, want := range map[string]string{"hand.txt": "keep this", "b.txt": "two"} {
		if b, err := os.ReadFile(filepath.Join(webDir, f)); err != nil || string(b) != want {
			t.Fatalf("web/%s after unarchiving: %q %v", f, b, err)
		}
	}

	if _, err := h.e.UpdateSession(ctx, h.kp(), &sessionv1.UpdateSessionRequest{SessionId: id, HasArchived: true, Archived: true}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(root); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("archiving left the workspace")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Erasing the machine removes a group session's workspace with nothing of the person's in it,
// and moves one with changes whole into the kept folder, its members' Git finding it there.
func TestProjectGroupErase(t *testing.T) {
	ctx := context.Background()
	cfg := Config{DataDir: t.TempDir(), Drivers: map[string]rt.Driver{"scripted": scripted.NewDriver()}, Discoverers: map[string]AgentDiscoverer{}}
	n, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	api, web := testRepo(t), testRepo(t)
	for id, dir := range map[string]string{"api": api, "web": web} {
		if err := addProject(n, &identityv1.AddProject{ProjectId: id, Path: dir}); err != nil {
			t.Fatal(err)
		}
	}
	if err := setGroup(n, "shop", "api", "web"); err != nil {
		t.Fatal(err)
	}
	owner := kernel.OwnerPrincipal("dev_owner", "Owner")
	roots := map[string]string{}
	for _, name := range []string{"clean", "changed"} {
		res, err := n.sessions.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
			ProjectId:      "shop",
			ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted"},
			RuntimeMode:    identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
			InitialPrompt:  "write web/b.txt|two",
		})
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			p, err := n.sessions.GetSession(ctx, owner, res.Session.SessionId)
			if err == nil && p.Session.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE {
				roots[name] = p.Session.GetWorkspaceStrategy().GetWorktreePath()
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s session: %v %v", name, p, err)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	if err := os.WriteFile(filepath.Join(roots["changed"], "web", "hand.txt"), []byte("keep this"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = n.Close()

	keep := filepath.Join(t.TempDir(), "kept")
	kept, err := Erase(cfg, keep)
	if err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(keep, filepath.Base(roots["changed"]))
	if len(kept) != 1 || kept[0] != moved {
		t.Fatalf("kept %v, want %s", kept, moved)
	}
	if b, err := os.ReadFile(filepath.Join(moved, "web", "hand.txt")); err != nil || string(b) != "keep this" {
		t.Fatalf("the person's file: %q %v", b, err)
	}
	for _, root := range roots {
		if _, err := os.Stat(root); !os.IsNotExist(err) {
			t.Errorf("%s left: %v", root, err)
		}
	}
	if out := gitOut(t, filepath.Join(moved, "web"), "status", "--porcelain"); !strings.Contains(out, "hand.txt") {
		t.Errorf("web's Git in the kept workspace: %q", out)
	}
	for _, repo := range []string{api, web} {
		if out := gitOut(t, repo, "worktree", "list"); strings.Count(strings.TrimSpace(out), "\n") != 1 || !strings.Contains(filepath.FromSlash(out), filepath.Join("kept", filepath.Base(moved))) { // Git prints / on Windows
			t.Errorf("%s worktrees:\n%s", repo, out)
		}
	}
}
