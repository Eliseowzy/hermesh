package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// TestProjectGroupHerReal (A12, A13) asks a real Her, in plain words, for a task across a
// project group's repositories, then for one in only one of them: she starts the first in the
// group and the second in that member project (docs/project-groups.md §4.8).
//
//	HERMESH_REAL_HER_HOME=$HOME/.her-test HERMESH_REAL_HER_MODEL=<provider/model> go test ./e2e -run TestProjectGroupHerReal -v -timeout 30m
func TestProjectGroupHerReal(t *testing.T) {
	home, model := os.Getenv("HERMESH_REAL_HER_HOME"), os.Getenv("HERMESH_REAL_HER_MODEL")
	if home == "" || model == "" {
		t.Skip("HERMESH_REAL_HER_HOME and HERMESH_REAL_HER_MODEL are not set")
	}
	env := newHerEnvironment(t, "HER_HOME="+home, "HER_CREDENTIAL_STORE=keychain")
	eventually(t, time.Minute, "Her on the mesh", func() bool {
		return herClient(t, env) != nil && listedMachine(t, env.c, env.machine).GetHer().GetMesh()
	})
	code := t.TempDir()
	daemon := filepath.Join(env.w.bin, "hermeshd"+exe)
	data := filepath.Join(env.w.tmp, "her-server")
	for _, name := range []string{"api", "web"} {
		dir := filepath.Join(code, name)
		gitRepoAt(t, dir, map[string]string{"README.md": "# shop " + name + "\n"})
		if r := run(t, nil, 30*time.Second, daemon, "project", "add", dir, "--name", "shop-"+name, "--data-dir", data); r.code != 0 {
			t.Fatalf("project add %s: %+v", name, r)
		}
	}
	if r := run(t, nil, 30*time.Second, daemon, "project", "group", "shop", "shop-api", "shop-web", "--description", "the shop: its API and its web front end", "--data-dir", data); r.code != 0 {
		t.Fatalf("project group: %+v", r)
	}

	ctx := context.Background()
	sc := env.w.app.sessions
	get := func(id string) *sessionv1.Session {
		res, err := sc.GetSession(ctx, &sessionv1.GetSessionRequest{MachineId: env.machine, SessionId: id})
		if err != nil {
			return nil
		}
		return res.GetProjection().GetSession()
	}
	// ask opens a conversation with Her and returns the coding session she starts for it.
	ask := func(n int, text string) *sessionv1.Session {
		t.Helper()
		started, err := sc.StartSession(ctx, &sessionv1.StartSessionRequest{
			CommandId: fmt.Sprintf("group-her-%d", n), MachineId: env.machine,
			ModelSelection: &sessionv1.ModelSelection{InstanceId: "her", Model: model}, InitialPrompt: text,
		})
		if err != nil {
			t.Fatalf("StartSession with Her: %v", err)
		}
		conv := started.GetSession().GetSessionId()
		t.Cleanup(func() {
			sc.DeleteSession(context.Background(), &sessionv1.DeleteSessionRequest{MachineId: env.machine, SessionId: conv})
		})
		var s, child *sessionv1.Session
		for deadline := time.Now().Add(5 * time.Minute); child == nil && time.Now().Before(deadline); time.Sleep(time.Second) {
			s = get(conv)
			if s.GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT {
				if q := s.GetProgress().GetPendingQuestion(); q != nil {
					answers := map[string]*sessionv1.QuestionAnswer{}
					for _, it := range q.Items {
						answers[it.Id] = &sessionv1.QuestionAnswer{CustomText: "可以，直接开。"}
					}
					sc.RespondRuntimeRequest(ctx, &sessionv1.RespondRuntimeRequestRequest{CommandId: "q-" + q.QuestionId, MachineId: env.machine, SessionId: conv, RequestId: q.QuestionId, Answers: answers})
				} else if s.PendingRequestId != "" {
					sc.RespondRuntimeRequest(ctx, &sessionv1.RespondRuntimeRequestRequest{CommandId: "a-" + s.PendingRequestId, MachineId: env.machine, SessionId: conv, RequestId: s.PendingRequestId, Decision: sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_ONCE})
				}
			}
			res, err := env.c.ListSessions(ctx, &localv1.ListSessionsRequest{})
			if err != nil {
				continue
			}
			for _, x := range res.Sessions {
				if x.GetLineage().GetParentSessionId() == conv {
					child = x
				}
			}
		}
		if child == nil {
			t.Fatalf("Her started nothing: %v %q", s.GetStatus(), s.GetResult())
		}
		t.Cleanup(func() {
			sc.DeleteSession(context.Background(), &sessionv1.DeleteSessionRequest{MachineId: child.MachineId, SessionId: child.SessionId})
		})
		t.Logf("Her started %s in %s/%s (%s, workspace %v)", child.SessionId, child.MachineId, child.ProjectId, child.Agent, child.GetWorkspaceStrategy().GetMode())
		return child
	}

	if c := ask(1, "商城的优惠券要加过期时间：接口那边返回 expires_at 字段，网页那边的优惠券卡片上显示到期日。开一个 Claude Code 会话去做，直接开，不用再问我。"); c.ProjectId != "shop" {
		t.Errorf("A12: a task in both repositories went to %q, not the group shop", c.ProjectId)
	}
	if c := ask(2, "商城网页首页的标题改成「欢迎光临」，只动前端。开一个 Claude Code 会话去做，直接开，不用再问我。"); c.ProjectId != "shop-web" {
		t.Errorf("A13: a task in the web front end only went to %q, not shop-web", c.ProjectId)
	}
}
