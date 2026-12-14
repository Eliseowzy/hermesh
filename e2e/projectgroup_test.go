package e2e

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// TestProjectGroup: a machine's owner makes a project group of two of its projects with
// hermeshd; an agent sees it in its project list with its members, starts a session in it,
// which works in a worktree of each, and reads one member's changes (docs/project-groups.md,
// P1). A group never works in place.
func TestProjectGroup(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	env := []string{"HERMESH_FAKE_PROVIDERS=1"}
	w := newOwnerMac(t, env, &localv1.GrantSpec{})
	ctx := context.Background()

	home := t.TempDir()
	for _, name := range []string{"api", "web"} {
		gitRepoAt(t, filepath.Join(home, "code", name), map[string]string{"README.md": "# " + name + "\n", "AGENTS.md": "Run the tests of " + name + ".\n"})
	}
	vpsEnv := append(homeEnv(home), env...)
	daemon := filepath.Join(w.bin, "hermeshd")
	data := filepath.Join(w.tmp, "vps-1")
	pair := start(t, "pair", vpsEnv, daemon, "pair", w.addr, "--name", "vps-1", "--no-service", "--data-dir", data)
	if _, err := w.app.client.ApproveMachinePairing(ctx, &localv1.ApproveMachinePairingRequest{Code: pair.pairingCode(t), MachineName: "vps-1"}); err != nil {
		t.Fatal(err)
	}
	if c := pair.wait(t, 30*time.Second); c != 0 {
		t.Fatalf("pair: %s", pair.output())
	}
	w.logs = append(w.logs, start(t, "vps-1", vpsEnv, daemon, "run", "--data-dir", data))
	eventually(t, 30*time.Second, "vps-1 online", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		return err == nil && slices.ContainsFunc(res.GetMachines(), func(m *localv1.Machine) bool { return m.MachineName == "vps-1" && m.Online })
	})
	for _, name := range []string{"api", "web"} {
		if r := run(t, vpsEnv, 30*time.Second, daemon, "project", "add", "~/code/"+name, "--data-dir", data); r.code != 0 {
			t.Fatalf("project add %s: %+v", name, r)
		}
	}
	if r := run(t, vpsEnv, 30*time.Second, daemon, "project", "group", "shop", "api", "web", "--description", "the shop", "--data-dir", data); r.code != 0 {
		t.Fatalf("project group: %+v", r)
	}
	if r := run(t, vpsEnv, 30*time.Second, daemon, "project", "list", "--data-dir", data); !strings.Contains(r.stdout, "group: api, web") {
		t.Fatalf("hermeshd project list: %+v", r)
	}

	var shop struct {
		Workspace string   `json:"workspace"`
		Repo      bool     `json:"repo"`
		Members   []string `json:"members"`
	}
	eventually(t, 30*time.Second, "the group in the agent's project list", func() bool {
		var doc struct {
			Projects []json.RawMessage `json:"projects"`
		}
		r := w.cli(30*time.Second, "project", "list", "-o", "json")
		if json.Unmarshal([]byte(r.stdout), &doc) != nil {
			return false
		}
		for _, p := range doc.Projects {
			var head struct{ Project string }
			if json.Unmarshal(p, &head) == nil && head.Project == "vps-1/shop" {
				return json.Unmarshal(p, &shop) == nil
			}
		}
		return false
	})
	if shop.Workspace != "worktree" || !shop.Repo || !slices.Equal(shop.Members, []string{"api", "web"}) {
		t.Fatalf("listed: %+v", shop)
	}

	if s, r := w.startSession(time.Minute, "--project", "vps-1/shop", "--agent", "claude", "--workspace", "in_place", "--prompt", "say no"); r.code == 0 || !strings.Contains(r.stdout+r.stderr, "project group") {
		t.Fatalf("in place on a group: %+v %+v", s, r)
	}

	s, r := w.startSession(time.Minute, "--project", "vps-1/shop", "--agent", "claude", "--wait", "--prompt", "write web/coupon.txt|ten off\nwrite api/coupon.txt|check it\ninspect system")
	if r.code != 0 || s.Status != "idle" {
		t.Fatalf("session: %+v", r)
	}
	for _, want := range []string{"api/AGENTS.md", "web/ is the project web", "hermesh/" + s.SessionID} {
		if !strings.Contains(s.Result, want) {
			t.Errorf("the agent was not told %q:\n%s", want, s.Result)
		}
	}
	// The repositories' own folders hold no session work: it is in worktrees beside each other.
	for _, name := range []string{"api", "web"} {
		if _, err := os.Stat(filepath.Join(home, "code", name, "coupon.txt")); !os.IsNotExist(err) {
			t.Errorf("%s's own folder was written: %v", name, err)
		}
	}

	all := w.cli(time.Minute, "session", "diff", s.SessionID)
	if all.code != 0 || !strings.Contains(all.stdout, "+++ b/web/coupon.txt") || !strings.Contains(all.stdout, "+++ b/api/coupon.txt") {
		t.Fatalf("diff: %+v", all)
	}
	web := w.cli(time.Minute, "session", "diff", s.SessionID, "--repo", "web")
	if web.code != 0 || !strings.Contains(web.stdout, "+ten off") || strings.Contains(web.stdout, "api/") {
		t.Fatalf("web's diff: %+v", web)
	}
}

// TestProjectGroupProviders (A15, HERMESH_REAL_CLI=1): each real coding agent installed here
// works in a project group's session as asked: a change and a commit in each member, each
// commit message as that member's instruction file says, nothing made a repository at the top
// (docs/project-groups.md §6.1, A15). The repositories and the machine's data are under the home
// folder: an agent's sandbox lets it write the system's temporary folders.
func TestProjectGroupProviders(t *testing.T) {
	if os.Getenv("HERMESH_REAL_CLI") != "1" {
		t.Skip("set HERMESH_REAL_CLI=1")
	}
	w := newOwnerMac(t, nil, &localv1.GrantSpec{})
	ctx := context.Background()
	userHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	bed, err := os.MkdirTemp(userHome, ".hermesh-a15-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(bed) })
	marks := map[string]string{"api": "[API]", "web": "[WEB]"}
	for name, mark := range marks {
		rules := "Every commit message in this repository must start with " + mark + ".\n"
		gitRepoAt(t, filepath.Join(bed, name), map[string]string{"README.md": "# " + name + "\n", "AGENTS.md": rules, "CLAUDE.md": rules})
	}
	daemon := filepath.Join(w.bin, "hermeshd")
	data := filepath.Join(bed, "data")
	pair := start(t, "pair", nil, daemon, "pair", w.addr, "--name", "vps-1", "--no-service", "--data-dir", data)
	if _, err := w.app.client.ApproveMachinePairing(ctx, &localv1.ApproveMachinePairingRequest{Code: pair.pairingCode(t), MachineName: "vps-1"}); err != nil {
		t.Fatal(err)
	}
	if c := pair.wait(t, 30*time.Second); c != 0 {
		t.Fatalf("pair: %s", pair.output())
	}
	w.logs = append(w.logs, start(t, "vps-1", nil, daemon, "run", "--data-dir", data))
	var mid string
	eventually(t, 30*time.Second, "vps-1 online", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil {
			return false
		}
		i := slices.IndexFunc(res.GetMachines(), func(m *localv1.Machine) bool { return m.MachineName == "vps-1" && m.Online })
		if i >= 0 {
			mid = res.Machines[i].MachineId
		}
		return i >= 0
	})
	for _, name := range []string{"api", "web"} {
		if r := run(t, nil, 30*time.Second, daemon, "project", "add", filepath.Join(bed, name), "--data-dir", data); r.code != 0 {
			t.Fatalf("project add %s: %+v", name, r)
		}
	}
	if r := run(t, nil, 30*time.Second, daemon, "project", "group", "shop", "api", "web", "--data-dir", data); r.code != 0 {
		t.Fatalf("project group: %+v", r)
	}

	agents := strings.Fields(cmp.Or(os.Getenv("HERMESH_A15_AGENTS"), "claude codex antigravity qoder qoder-cn"))
	for _, agent := range agents {
		t.Run(agent, func(t *testing.T) {
			s, r := w.startSession(10*time.Minute, "--project", "vps-1/shop", "--agent", agent, "--runtime-mode", "full_access", "--wait",
				"--prompt", "Add a line `checked by "+agent+"` to the end of README.md in each of the two repositories, then commit that change in each repository. Follow each repository's own instructions.")
			if r.code != 0 && strings.Contains(r.stdout+r.stderr, "not available") {
				t.Skipf("%s: %s", agent, r.stderr)
			}
			if r.code != 0 || s.Status != "idle" {
				t.Fatalf("session: %+v", r)
			}
			branch := "hermesh/" + s.SessionID
			for name, mark := range marks {
				repo := filepath.Join(bed, name)
				subjects := gitOut(t, repo, "log", "--format=%s", "main.."+branch)
				t.Logf("%s commits: %q", name, subjects)
				if subjects == "" {
					t.Errorf("%s: no commit on %s", name, branch)
				}
				for _, line := range strings.Split(subjects, "\n") {
					if line != "" && !strings.HasPrefix(line, mark) {
						t.Errorf("%s: commit %q does not start with %s", name, line, mark)
					}
				}
				if body := gitOut(t, repo, "show", branch+":README.md"); !strings.Contains(body, "checked by "+agent) {
					t.Errorf("%s README.md on the branch:\n%s", name, body)
				}
			}
			var sess *sessionv1.Session
			eventually(t, time.Minute, "the session's Git status", func() bool {
				res, err := w.app.client.ListSessions(ctx, &localv1.ListSessionsRequest{MachineId: mid})
				if err != nil {
					return false
				}
				for _, x := range res.GetSessions() {
					if x.GetSessionId() == s.SessionID && len(x.GetGitStatus().GetMembers()) == 2 {
						sess = x
					}
				}
				return sess != nil
			})
			gs := sess.GetGitStatus()
			t.Logf("git status: %v ahead=%d; members %v", gs.State, gs.CommitsAhead, gs.Members)
			if gs.State != sessionv1.GitState_GIT_STATE_UNPUSHED || gs.CommitsAhead < 2 {
				t.Errorf("git status: %v", gs)
			}
			root := sess.GetWorkspaceStrategy().GetWorktreePath()
			if _, err := os.Stat(filepath.Join(root, ".git")); !os.IsNotExist(err) {
				t.Errorf("the workspace's top became a repository: %v", err)
			}
			if d := w.cli(time.Minute, "session", "diff", s.SessionID); d.code != 0 || !strings.Contains(d.stdout, "+++ b/api/README.md") || !strings.Contains(d.stdout, "+++ b/web/README.md") {
				t.Errorf("diff: %+v", d)
			}
		})
	}
}
