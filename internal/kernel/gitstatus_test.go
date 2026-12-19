package kernel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
)

func TestEngineGitStatusTurnSettleAndRefreshPreservesOrder(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	owner := OwnerPrincipal("dev_owner", "Owner")

	repo := initGitProject(t)
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	origin := filepath.Join(t.TempDir(), "origin.git")
	git(repo, "init", "--bare", "-b", "main", origin)
	git(repo, "remote", "add", "origin", origin)
	git(repo, "push", "-u", "origin", "main")

	if err := eng.SyncWorkspace("proj", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}

	waitIdle := func(id string) *sessionv1.Session {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for {
			proj, err := eng.GetSession(ctx, owner, id)
			if err != nil {
				t.Fatal(err)
			}
			if proj.Session.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE {
				return proj.Session
			}
			if time.Now().After(deadline) {
				t.Fatalf("session %s did not settle: status=%v", id, proj.Session.Status)
			}
			time.Sleep(15 * time.Millisecond)
		}
	}

	// 1. Pure Q&A session on worktree -> CLEAN.
	qaStart, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "proj",
		InitialPrompt: "say pure answer",
	})
	if err != nil {
		t.Fatal(err)
	}
	qaSess := waitIdle(qaStart.Session.SessionId)
	if qaSess.GetGitStatus().GetState() != sessionv1.GitState_GIT_STATE_CLEAN {
		t.Fatalf("Q&A session git_status = %+v, want CLEAN", qaSess.GetGitStatus())
	}

	// 2. Session that writes a file -> DIRTY on turn settle; external commit & push -> UNPUSHED then PUSHED via RefreshGitStatus without mutating UpdatedAt.
	codeStart, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "proj",
		InitialPrompt: "write feature.txt hello-git-status\nsay wrote it",
	})
	if err != nil {
		t.Fatal(err)
	}
	codeSess := waitIdle(codeStart.Session.SessionId)
	if codeSess.GetGitStatus().GetState() != sessionv1.GitState_GIT_STATE_DIRTY || codeSess.GetGitStatus().GetDirtyFiles() != 1 {
		t.Fatalf("dirty session git_status = %+v, want DIRTY (1 file)", codeSess.GetGitStatus())
	}
	beforeUpdated := codeSess.UpdatedAt.AsTime()
	wt := codeSess.GetWorkspaceStrategy().GetWorktreePath()
	branch := codeSess.GetWorkspaceStrategy().GetBranch()

	git(wt, "-c", "user.name=T", "-c", "user.email=t@h.local", "add", "feature.txt")
	git(wt, "-c", "user.name=T", "-c", "user.email=t@h.local", "commit", "-m", "feat: ship feature")

	time.Sleep(20 * time.Millisecond)
	ref1, err := eng.RefreshGitStatus(ctx, owner, []string{codeSess.SessionId})
	if err != nil || len(ref1.Sessions) != 1 {
		t.Fatalf("RefreshGitStatus unpushed: %v, %+v", err, ref1)
	}
	if ref1.Sessions[0].GetGitStatus().GetState() != sessionv1.GitState_GIT_STATE_UNPUSHED || ref1.Sessions[0].GetGitStatus().GetCommitsAhead() != 1 {
		t.Fatalf("after commit git_status = %+v, want UNPUSHED (1 ahead)", ref1.Sessions[0].GetGitStatus())
	}
	if !ref1.Sessions[0].UpdatedAt.AsTime().Equal(beforeUpdated) {
		t.Fatalf("RefreshGitStatus mutated UpdatedAt: got %v, want %v", ref1.Sessions[0].UpdatedAt.AsTime(), beforeUpdated)
	}

	git(wt, "push", "origin", branch)
	ref2, err := eng.RefreshGitStatus(ctx, owner, []string{codeSess.SessionId})
	if err != nil || len(ref2.Sessions) != 1 {
		t.Fatalf("RefreshGitStatus pushed: %v, %+v", err, ref2)
	}
	if ref2.Sessions[0].GetGitStatus().GetState() != sessionv1.GitState_GIT_STATE_PUSHED || ref2.Sessions[0].GetGitStatus().GetHeadSubject() != "feat: ship feature" {
		t.Fatalf("after push git_status = %+v, want PUSHED", ref2.Sessions[0].GetGitStatus())
	}
	if !ref2.Sessions[0].UpdatedAt.AsTime().Equal(beforeUpdated) {
		t.Fatalf("RefreshGitStatus mutated UpdatedAt on push: got %v, want %v", ref2.Sessions[0].UpdatedAt.AsTime(), beforeUpdated)
	}

	// 3. In-place Q&A session stays CLEAN even if a later commit is pushed in the shared repo folder.
	inPlaceQAStart, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "proj",
		Workspace:     &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE},
		InitialPrompt: "say just looking",
	})
	if err != nil {
		t.Fatal(err)
	}
	inPlaceQASess := waitIdle(inPlaceQAStart.Session.SessionId)
	if inPlaceQASess.GetGitStatus().GetState() != sessionv1.GitState_GIT_STATE_CLEAN {
		t.Fatalf("in-place Q&A initial git_status = %+v, want CLEAN", inPlaceQASess.GetGitStatus())
	}
	git(repo, "-c", "user.name=T", "-c", "user.email=t@h.local", "commit", "--allow-empty", "-m", "unrelated main commit")
	git(repo, "push", "origin", "main")
	ref3, err := eng.RefreshGitStatus(ctx, owner, []string{inPlaceQASess.SessionId})
	if err != nil || len(ref3.Sessions) != 1 {
		t.Fatalf("RefreshGitStatus in-place Q&A: %v, %+v", err, ref3)
	}
	if ref3.Sessions[0].GetGitStatus().GetState() != sessionv1.GitState_GIT_STATE_CLEAN {
		t.Fatalf("in-place Q&A after external push got %+v, want CLEAN", ref3.Sessions[0].GetGitStatus())
	}

	// 4. Shared IN_PLACE isolation + pre-existing dirty file + on-demand remote squash-merge sync:
	if err := os.MkdirAll(filepath.Join(repo, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "skills", "SKILL.md"), []byte("pre"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng.cfg.GitRemoteSyncCooldown = 10 * time.Millisecond

	// Start a concurrent read-only IN_PLACE review session while the shared repo gets switched to a new branch & pushed:
	reviewStart, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "proj",
		Workspace:     &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE},
		InitialPrompt: "sleep 300ms\nsay review deferred",
	})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	git(repo, "checkout", "-b", "fix/shared-1331")
	git(repo, "-c", "user.name=T", "-c", "user.email=t@h.local", "commit", "--allow-empty", "-m", "fix: shared 1331")
	git(repo, "push", "-u", "origin", "fix/shared-1331")

	reviewSess := waitIdle(reviewStart.Session.SessionId)
	if reviewSess.GetGitStatus().GetState() != sessionv1.GitState_GIT_STATE_CLEAN || reviewSess.GetGitStatus().GetBranch() != "" {
		t.Fatalf("concurrent read-only IN_PLACE review session bled shared branch state: got %+v, want CLEAN with empty branch", reviewSess.GetGitStatus())
	}
	git(repo, "checkout", "main")

	// Worktree session pushes 2 commits, then remote origin/main squash-merges it externally;
	// targeted single-session RefreshGitStatus asynchronously syncs origin/main and transitions PUSHED -> MERGED.
	sqStart, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "proj",
		InitialPrompt: "write sq1.txt one\nsay step 1",
	})
	if err != nil {
		t.Fatal(err)
	}
	sqSess := waitIdle(sqStart.Session.SessionId)
	sqWT := sqSess.GetWorkspaceStrategy().GetWorktreePath()
	sqBranch := sqSess.GetWorkspaceStrategy().GetBranch()
	git(sqWT, "-c", "user.name=T", "-c", "user.email=t@h.local", "add", "sq1.txt")
	git(sqWT, "-c", "user.name=T", "-c", "user.email=t@h.local", "commit", "-m", "feat: sq commit 1")
	if err := os.WriteFile(filepath.Join(sqWT, "sq2.txt"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(sqWT, "-c", "user.name=T", "-c", "user.email=t@h.local", "add", "sq2.txt")
	git(sqWT, "-c", "user.name=T", "-c", "user.email=t@h.local", "commit", "-m", "feat: sq commit 2")
	git(sqWT, "push", "origin", sqBranch)

	refSqPushed, err := eng.RefreshGitStatus(ctx, owner, []string{sqSess.SessionId})
	if err != nil || refSqPushed.Sessions[0].GetGitStatus().GetState() != sessionv1.GitState_GIT_STATE_PUSHED {
		t.Fatalf("expected PUSHED before remote squash merge, got err=%v res=%+v", err, refSqPushed)
	}
	sqUpdatedBefore := refSqPushed.Sessions[0].UpdatedAt.AsTime()

	// Squash-merge sqBranch into origin/main via a separate clone (local repo does NOT fetch):
	remoteClone := filepath.Join(t.TempDir(), "remote-merger")
	git(t.TempDir(), "clone", origin, remoteClone)
	git(remoteClone, "fetch", "origin", sqBranch)
	git(remoteClone, "merge", "--squash", "FETCH_HEAD")
	git(remoteClone, "-c", "user.name=GH", "-c", "user.email=gh@h.local", "commit", "-m", "feat: squash merge (#200)")
	git(remoteClone, "push", "origin", "main")

	time.Sleep(20 * time.Millisecond)
	if _, err := eng.RefreshGitStatus(ctx, owner, []string{sqSess.SessionId}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(20 * time.Second) // the remote sync's fetches take seconds on a Windows runner
	for {
		p, err := eng.GetSession(ctx, owner, sqSess.SessionId)
		if err != nil {
			t.Fatal(err)
		}
		if p.Session.GetGitStatus().GetState() == sessionv1.GitState_GIT_STATE_MERGED {
			if !p.Session.UpdatedAt.AsTime().Equal(sqUpdatedBefore) {
				t.Fatalf("async remote git sync mutated UpdatedAt: got %v, want %v", p.Session.UpdatedAt.AsTime(), sqUpdatedBefore)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected async remote sync to transition PUSHED -> MERGED, stuck at %+v", p.Session.GetGitStatus())
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Verify concurrent full-machine RefreshGitStatus(nil) bursts coalesce cleanly and preserve per-principal filtering.
	var wg sync.WaitGroup
	errs := make([]error, 6)
	counts := make([]int, 6)
	for i := range 6 {
		wg.Go(func() {
			res, rErr := eng.RefreshGitStatus(ctx, owner, nil)
			errs[i] = rErr
			if res != nil {
				counts[i] = len(res.Sessions)
			}
		})
	}
	wg.Wait()
	for i, rErr := range errs {
		if rErr != nil {
			t.Fatalf("concurrent RefreshGitStatus[%d]: %v", i, rErr)
		}
		if counts[i] < 4 {
			t.Fatalf("concurrent RefreshGitStatus[%d] returned %d sessions, want >= 4", i, counts[i])
		}
	}
}

func TestEngineGitHubPRBindingAndRemoteMergeSync(t *testing.T) {
	ctx := context.Background()

	var mu sync.Mutex
	pr71State := "OPEN"
	pr71Draft := true
	pr72State := "OPEN"
	var gqlCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gqlCalls.Add(1)
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		mu.Lock()
		s71, d71, s72 := pr71State, pr71Draft, pr72State
		mu.Unlock()

		// Build response dynamically matching aliases r0..rN / q0..qN.
		data := map[string]map[string]any{}
		for _, rawLine := range strings.Split(req.Query, "\n") {
			line := strings.TrimSpace(rawLine)
			if strings.HasPrefix(line, "r") && strings.Contains(line, ": repository(") {
				alias, _, _ := strings.Cut(line, ":")
				data[strings.TrimSpace(alias)] = map[string]any{}
			}
		}
		curRepo := "r0"
		for _, rawLine := range strings.Split(req.Query, "\n") {
			line := strings.TrimSpace(rawLine)
			if strings.HasPrefix(line, "r") && strings.Contains(line, ": repository(") {
				curRepo, _, _ = strings.Cut(line, ":")
				curRepo = strings.TrimSpace(curRepo)
				continue
			}
			if strings.HasPrefix(line, "q") && strings.Contains(line, ": pullRequest(number: 71)") {
				qAlias, _, _ := strings.Cut(line, ":")
				data[curRepo][strings.TrimSpace(qAlias)] = map[string]any{
					"number":      71,
					"url":         "https://github.com/hermeshai/hermesh/pull/71",
					"state":       s71,
					"isDraft":     d71,
					"baseRefName": "main",
					"headRefName": "her/routine-failure-ux",
				}
			} else if strings.HasPrefix(line, "q") && strings.Contains(line, ": pullRequest(number: 72)") {
				qAlias, _, _ := strings.Cut(line, ":")
				data[curRepo][strings.TrimSpace(qAlias)] = map[string]any{
					"number":      72,
					"url":         "https://github.com/hermeshai/hermesh-cloud/pull/72",
					"state":       s72,
					"isDraft":     false,
					"baseRefName": "main",
					"headRefName": "feat/branch-only",
				}
			} else if strings.HasPrefix(line, "q") && strings.Contains(line, ": pullRequests(") {
				qAlias, _, _ := strings.Cut(line, ":")
				data[curRepo][strings.TrimSpace(qAlias)] = map[string]any{
					"nodes": []map[string]any{{
						"number":      72,
						"url":         "https://github.com/hermeshai/hermesh-cloud/pull/72",
						"state":       s72,
						"isDraft":     false,
						"baseRefName": "main",
						"headRefName": "feat/branch-only",
					}},
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()

	t.Setenv("HERMESH_GITHUB_GRAPHQL_URL", srv.URL)
	t.Setenv("HERMESH_GITHUB_TEST_TOKEN", "gho_test")
	t.Setenv("HERMESH_GITHUB_CACHE_TTL_MS", "0")

	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	owner := OwnerPrincipal("dev_owner", "Owner")

	repo := initGitProject(t)
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	origin := filepath.Join(t.TempDir(), "origin.git")
	git(repo, "init", "--bare", "-b", "main", origin)
	git(repo, "remote", "add", "origin", origin)
	git(repo, "push", "-u", "origin", "main")
	// Configure pushInsteadOf or remote URL? For GitHub branch lookup, set remote URL to github.com while keeping local push target via pushurl!
	git(repo, "remote", "set-url", "origin", "https://github.com/hermeshai/hermesh-cloud.git")
	git(repo, "remote", "set-url", "--push", "origin", origin)

	if err := eng.SyncWorkspace("cloud", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}

	waitCond := func(id string, desc string, pred func(*sessionv1.Session) bool) *sessionv1.Session {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for {
			proj, err := eng.GetSession(ctx, owner, id)
			if err != nil {
				t.Fatal(err)
			}
			if pred(proj.Session) {
				return proj.Session
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s on %s: status=%v git=%+v", desc, id, proj.Session.Status, proj.Session.GetGitStatus())
			}
			time.Sleep(15 * time.Millisecond)
		}
	}

	// Case A: Cross-repo PR created via `gh pr create` while the session's own worktree has 0 commits!
	crossStart, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "cloud",
		InitialPrompt: "run gh pr create --fill|https://github.com/hermeshai/hermesh/pull/71\nsay opened PR",
	})
	if err != nil {
		t.Fatal(err)
	}
	crossSess := waitCond(crossStart.Session.SessionId, "draft PR #71 bound", func(s *sessionv1.Session) bool {
		return s.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE &&
			s.GetGitStatus().GetPrNumber() == 71 &&
			s.GetGitStatus().GetPrState() == sessionv1.PullRequestState_PULL_REQUEST_STATE_DRAFT
	})
	if crossSess.GetGitStatus().GetState() != sessionv1.GitState_GIT_STATE_PUSHED {
		t.Fatalf("expected cross-repo draft PR to show PUSHED state, got %+v", crossSess.GetGitStatus())
	}
	crossUpdatedBefore := crossSess.UpdatedAt.AsTime()

	// Case B: Session only pushes a branch (`git push`), user opens PR #72 in browser.
	pushStart, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "cloud",
		InitialPrompt: "write f.txt hello\nsay wrote file",
	})
	if err != nil {
		t.Fatal(err)
	}
	pushSess := waitCond(pushStart.Session.SessionId, "idle after write", func(s *sessionv1.Session) bool {
		return s.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE
	})
	wt := pushSess.GetWorkspaceStrategy().GetWorktreePath()
	br := pushSess.GetWorkspaceStrategy().GetBranch()
	git(wt, "-c", "user.name=T", "-c", "user.email=t@h.local", "add", "f.txt")
	git(wt, "-c", "user.name=T", "-c", "user.email=t@h.local", "commit", "-m", "feat: branch only")
	// Push into bare origin and create remote-tracking ref so local Git sees PUSHED.
	git(wt, "push", origin, fmt.Sprintf("HEAD:refs/heads/%s", br))
	git(wt, "update-ref", "refs/remotes/origin/"+br, "HEAD")

	if _, err := eng.RefreshGitStatus(ctx, owner, []string{pushSess.SessionId}); err != nil {
		t.Fatal(err)
	}
	waitCond(pushSess.SessionId, "branch lookup binds PR #72", func(s *sessionv1.Session) bool {
		return s.GetGitStatus().GetPrNumber() == 72 &&
			s.GetGitStatus().GetPrState() == sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN
	})

	// Now merge BOTH #71 and #72 remotely on GitHub (without touching local git refs at all!),
	// and verify a batch focus refresh (> 4 IDs) updates both to MERGED without mutating UpdatedAt.
	mu.Lock()
	pr71State = "MERGED"
	pr71Draft = false
	pr72State = "MERGED"
	mu.Unlock()

	if _, err := eng.RefreshGitStatus(ctx, owner, []string{crossSess.SessionId, pushSess.SessionId, "s_dummy1", "s_dummy2", "s_dummy3", "s_dummy4"}); err != nil {
		t.Fatal(err)
	}
	mergedCross := waitCond(crossSess.SessionId, "cross-repo PR #71 merged", func(s *sessionv1.Session) bool {
		return s.GetGitStatus().GetState() == sessionv1.GitState_GIT_STATE_MERGED &&
			s.GetGitStatus().GetPrState() == sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED
	})
	if !mergedCross.UpdatedAt.AsTime().Equal(crossUpdatedBefore) {
		t.Fatalf("PR merge sync mutated UpdatedAt: got %v, want %v", mergedCross.UpdatedAt.AsTime(), crossUpdatedBefore)
	}
	waitCond(pushSess.SessionId, "branch PR #72 merged", func(s *sessionv1.Session) bool {
		return s.GetGitStatus().GetState() == sessionv1.GitState_GIT_STATE_MERGED &&
			s.GetGitStatus().GetPrState() == sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED
	})

	// Terminal state check: subsequent RefreshGitStatus calls must make 0 GitHub GraphQL requests.
	callsBefore := gqlCalls.Load()
	if _, err := eng.RefreshGitStatus(ctx, owner, []string{crossSess.SessionId, pushSess.SessionId}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	if gqlCalls.Load() != callsBefore {
		t.Fatalf("expected 0 GraphQL requests for terminal MERGED PRs, got %d -> %d", callsBefore, gqlCalls.Load())
	}
}

func TestDetectSessionPRFromItemsIgnoresReadOnlyAndFailedCommands(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()

	putItems := func(sid string, items []*sessionv1.TurnItem) {
		t.Helper()
		_, err := eng.st.Mutate(func(tx *store.Tx) error {
			for i, it := range items {
				it.SessionId = sid
				it.ItemId = fmt.Sprintf("%s_item_%d", sid, i+1)
				it.Seq = uint64(i + 1)
				if err := tx.PutTurnItem(it); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// 1. Read-only commands/tools mentioning PR URLs and failed gh pr create must not bind a PR.
	putItems("s_ro", []*sessionv1.TurnItem{
		{
			Kind:    sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION,
			Command: "gh pr view 94",
			Output:  "https://github.com/hermeshai/hermesh/pull/94",
		},
		{
			Kind:     sessionv1.TurnItemKind_TURN_ITEM_KIND_TOOL_CALL,
			ToolName: "mcp__github__get_pull_request",
			Output:   "https://github.com/hermeshai/hermesh/pull/94",
		},
		{
			Kind:     sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION,
			Command:  "gh pr create --fill",
			ExitCode: 1,
			Output:   "a pull request for branch already exists: https://github.com/hermeshai/hermesh/pull/94",
		},
	})
	if ref, ok := eng.detectSessionPRFromItems(ctx, "s_ro"); ok {
		t.Fatalf("read-only/failed items unexpectedly bound PR: %+v", ref)
	}

	// 2. Successful `gh -R ... pr create` binds the PR.
	putItems("s_create", []*sessionv1.TurnItem{
		{
			Kind:    sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION,
			Command: "gh -R hermeshai/hermesh pr create --base main --head feat/ux",
			Output:  "https://github.com/hermeshai/hermesh/pull/94\n",
		},
	})
	ref, ok := eng.detectSessionPRFromItems(ctx, "s_create")
	if !ok || ref.Number != 94 || ref.URL != "https://github.com/hermeshai/hermesh/pull/94" {
		t.Fatalf("gh -R ... pr create got (%+v, %v), want PR #94", ref, ok)
	}

	// 3. Successful MCP PR creation tool binds the PR.
	putItems("s_mcp", []*sessionv1.TurnItem{
		{
			Kind:     sessionv1.TurnItemKind_TURN_ITEM_KIND_TOOL_CALL,
			ToolName: "mcp__github__create_pull_request",
			Output:   `{"html_url":"https://github.com/hermeshai/hermesh/pull/95"}`,
		},
	})
	ref2, ok := eng.detectSessionPRFromItems(ctx, "s_mcp")
	if !ok || ref2.Number != 95 {
		t.Fatalf("create_pull_request tool got (%+v, %v), want PR #95", ref2, ok)
	}

	// 4. Merging a cross-repo PR into a DIRTY workspace preserves the local RepoUrl so
	//    branch/commit links and cross-repo badges stay aligned with the local repo.
	dirtyLocal := &sessionv1.GitStatus{
		State:      sessionv1.GitState_GIT_STATE_DIRTY,
		Branch:     "main",
		DirtyFiles: 1,
		RepoUrl:    "https://github.com/hermeshai/hermesh-cloud",
	}
	mergedDirty := mergePRIntoGitStatus(
		dirtyLocal,
		"https://github.com/hermeshai/hermesh/pull/94",
		94,
		sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN,
		"main",
		"feat/session-hover-card-ux",
	)
	if mergedDirty.GetRepoUrl() != "https://github.com/hermeshai/hermesh-cloud" || mergedDirty.GetPrNumber() != 94 {
		t.Fatalf("dirty cross-repo merge got repo=%q pr=%d, want hermesh-cloud + #94", mergedDirty.GetRepoUrl(), mergedDirty.GetPrNumber())
	}
}

func TestEngineResolvePullRequestsBatchHostAllowlistAndTitleSync(t *testing.T) {
	ctx := context.Background()
	var gqlCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gqlCalls.Add(1)
		var req struct {
			Query string `json:"query"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		data := map[string]map[string]any{}
		curRepo := "r0"
		for _, rawLine := range strings.Split(req.Query, "\n") {
			line := strings.TrimSpace(rawLine)
			if strings.HasPrefix(line, "r") && strings.Contains(line, ": repository(") {
				alias, _, _ := strings.Cut(line, ":")
				curRepo = strings.TrimSpace(alias)
				data[curRepo] = map[string]any{}
				continue
			}
			if strings.HasPrefix(line, "q") && strings.Contains(line, ": pullRequest(number: 95)") {
				qAlias, _, _ := strings.Cut(line, ":")
				data[curRepo][strings.TrimSpace(qAlias)] = map[string]any{
					"number":      95,
					"url":         "https://github.com/acme-corp/orbit-engine/pull/95",
					"title":       "Fix sidebar PR binding & status sync",
					"state":       "OPEN",
					"isDraft":     false,
					"baseRefName": "main",
					"headRefName": "fix/pr-status",
				}
			} else if strings.HasPrefix(line, "q") && strings.Contains(line, ": pullRequest(number: 97)") {
				qAlias, _, _ := strings.Cut(line, ":")
				data[curRepo][strings.TrimSpace(qAlias)] = map[string]any{
					"number":      97,
					"url":         "https://github.com/acme-corp/orbit-engine/pull/97",
					"title":       "Desktop e2e: hover a shut project",
					"state":       "MERGED",
					"isDraft":     false,
					"baseRefName": "main",
					"headRefName": "fix/hover-e2e",
				}
			} else if strings.HasPrefix(line, "q") && strings.Contains(line, ": pullRequest(number: 404)") {
				qAlias, _, _ := strings.Cut(line, ":")
				data[curRepo][strings.TrimSpace(qAlias)] = nil
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()

	t.Setenv("HERMESH_GITHUB_GRAPHQL_URL", srv.URL)
	t.Setenv("HERMESH_GITHUB_TEST_TOKEN", "gho_test")

	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	owner := OwnerPrincipal("dev_owner", "Owner")

	// 1. Unauthenticated callers are rejected.
	if _, err := eng.ResolvePullRequests(ctx, nil, &sessionv1.ResolvePullRequestsRequest{}); err == nil {
		t.Fatalf("expected unauthenticated error when principal is nil")
	}

	// 2. Batch resolution deduplicates identical refs, rejects untrusted hosts (SSRF guard),
	//    and returns rich titles, states, and Found=false for non-existent PRs in 1 GraphQL call.
	res, err := eng.ResolvePullRequests(ctx, owner, &sessionv1.ResolvePullRequestsRequest{
		Refs: []*sessionv1.PullRequestRef{
			{Host: "github.com", Owner: "acme-corp", Repo: "orbit-engine", Number: 95},
			{Host: "", Owner: "ACME-CORP", Repo: "orbit-engine.git", Number: 95}, // duplicate after normalization
			{Host: "github.com", Owner: "acme-corp", Repo: "orbit-engine", Number: 97},
			{Host: "github.com", Owner: "acme-corp", Repo: "orbit-engine", Number: 404},
			{Host: "evil.example.test", Owner: "acme-corp", Repo: "orbit-engine", Number: 1}, // untrusted host skipped
			{Host: "127.0.0.1", Owner: "acme-corp", Repo: "orbit-engine", Number: 2},         // loopback skipped
		},
	})
	if err != nil {
		t.Fatalf("ResolvePullRequests failed: %v", err)
	}
	if gqlCalls.Load() != 1 {
		t.Fatalf("expected 1 coalesced GraphQL call, got %d", gqlCalls.Load())
	}
	if len(res.GetPullRequests()) != 3 {
		t.Fatalf("expected 3 deduplicated valid PR results, got %d: %+v", len(res.GetPullRequests()), res.GetPullRequests())
	}
	byNum := map[uint32]*sessionv1.ResolvedPullRequest{}
	for _, pr := range res.GetPullRequests() {
		byNum[pr.Number] = pr
	}
	if pr95 := byNum[95]; pr95 == nil || !pr95.Found || pr95.State != sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN || pr95.Title != "Fix sidebar PR binding & status sync" {
		t.Fatalf("unexpected PR #95: %+v", pr95)
	}
	if pr97 := byNum[97]; pr97 == nil || !pr97.Found || pr97.State != sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED || pr97.Title != "Desktop e2e: hover a shut project" {
		t.Fatalf("unexpected PR #97: %+v", pr97)
	}
	if pr404 := byNum[404]; pr404 == nil || pr404.Found {
		t.Fatalf("expected PR #404 Found=false, got %+v", pr404)
	}

	// 3. Subsequent call hits tiered cache with 0 additional GraphQL calls.
	res2, err := eng.ResolvePullRequests(ctx, owner, &sessionv1.ResolvePullRequestsRequest{
		Refs: []*sessionv1.PullRequestRef{
			{Host: "github.com", Owner: "acme-corp", Repo: "orbit-engine", Number: 97},
		},
	})
	if err != nil || len(res2.GetPullRequests()) != 1 || !res2.PullRequests[0].Found {
		t.Fatalf("cached ResolvePullRequests failed: err=%v res=%+v", err, res2)
	}
	if gqlCalls.Load() != 1 {
		t.Fatalf("expected 0 GraphQL calls on cache hit, got %d", gqlCalls.Load())
	}
}

func TestEngineGitStatusSyncRemoteWaitForceAndNonRepoConvergence(t *testing.T) {
	ctx := context.Background()

	var mu sync.Mutex
	prState := "OPEN"
	var gqlCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gqlCalls.Add(1)
		time.Sleep(40 * time.Millisecond)
		mu.Lock()
		st := prState
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"data":{"r0":{"q0":{"number":113,"url":"https://github.com/hermeshai/hermesh/pull/113","state":%q,"isDraft":false,"baseRefName":"main","headRefName":"feat/sync-remote"}}}}`, st)
	}))
	defer srv.Close()

	t.Setenv("HERMESH_GITHUB_GRAPHQL_URL", srv.URL)
	t.Setenv("HERMESH_GITHUB_TEST_TOKEN", "gho_test")
	t.Setenv("HERMESH_GITHUB_CACHE_TTL_MS", "60000") // 60s cache to verify Force=true bypasses it

	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	owner := OwnerPrincipal("dev_owner", "Owner")

	// 1. Plain non-Git folder project must converge to CLEAN (not UNSPECIFIED nil) so clients never re-poll it.
	plainDir := filepath.Join(t.TempDir(), "plain-notes")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := eng.SyncWorkspace("notes", plainDir, "", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil); err != nil {
		t.Fatal(err)
	}
	plainStart, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "notes",
		InitialPrompt: "write memo.txt hi\nsay saved memo",
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		p, gErr := eng.GetSession(ctx, owner, plainStart.Session.SessionId)
		if gErr != nil {
			t.Fatal(gErr)
		}
		if p.Session.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE {
			if p.Session.GetGitStatus().GetState() != sessionv1.GitState_GIT_STATE_CLEAN {
				t.Fatalf("non-git workspace session git_status = %+v, want CLEAN", p.Session.GetGitStatus())
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("plain session did not settle")
		}
		time.Sleep(15 * time.Millisecond)
	}

	// 2. SyncRemote=true + Force=true synchronously returns MERGED in RefreshGitStatusResponse even within cache TTL.
	repo := initGitProject(t)
	if err := eng.SyncWorkspace("code", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}
	prStart, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "code",
		InitialPrompt: "run gh pr create --fill|https://github.com/hermeshai/hermesh/pull/113\nsay opened 113",
	})
	if err != nil {
		t.Fatal(err)
	}
	var prSessID = prStart.Session.SessionId
	for {
		p, gErr := eng.GetSession(ctx, owner, prSessID)
		if gErr != nil {
			t.Fatal(gErr)
		}
		if p.Session.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE &&
			p.Session.GetGitStatus().GetPrState() == sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("PR #113 session did not bind OPEN: %+v", p.Session.GetGitStatus())
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Merge PR #113 on GitHub immediately (well within the 60s cache TTL!), then call SyncRemote+Force.
	mu.Lock()
	prState = "MERGED"
	mu.Unlock()

	res, err := eng.RefreshGitStatusWithOptions(ctx, owner, &sessionv1.RefreshGitStatusRequest{
		SessionIds: []string{prSessID},
		SyncRemote: true,
		Force:      true,
	})
	if err != nil || len(res.Sessions) != 1 {
		t.Fatalf("RefreshGitStatusWithOptions failed: %v, %+v", err, res)
	}
	if res.Sessions[0].GetGitStatus().GetPrState() != sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED ||
		res.Sessions[0].GetGitStatus().GetState() != sessionv1.GitState_GIT_STATE_MERGED {
		t.Fatalf("expected immediate synchronous MERGED state in RPC response, got %+v", res.Sessions[0].GetGitStatus())
	}
}

func TestInPlacePRBranchSyncAfterCheckoutBackToMain(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"data":{"r0":{"q0":{"number":133,"url":"https://github.com/hermeshai/hermesh/pull/133","title":"Polish badge status dots","state":"OPEN","isDraft":false,"baseRefName":"main","headRefName":"polish/environment-badge-status-dots"}}}}`)
	}))
	defer srv.Close()

	t.Setenv("HERMESH_GITHUB_GRAPHQL_URL", srv.URL)
	t.Setenv("HERMESH_GITHUB_TEST_TOKEN", "gho_test")

	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	owner := OwnerPrincipal("dev_owner", "Owner")

	repo := initGitProject(t)
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("remote", "add", "origin", "https://github.com/hermeshai/hermesh.git")
	runGit("checkout", "-b", "polish/environment-badge-status-dots")
	if err := os.WriteFile(filepath.Join(repo, "badge.txt"), []byte("dot\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "badge.txt")
	runGit("-c", "user.name=T", "-c", "user.email=t@h.local", "commit", "-q", "-m", "polish dots")
	// Agent switches back to main before finishing the turn.
	runGit("checkout", "main")

	if err := eng.SyncWorkspace("hermesh", repo, "main", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil); err != nil {
		t.Fatal(err)
	}
	started, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "hermesh",
		Workspace:     &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE, Branch: "main"},
		InitialPrompt: "run gh pr create --fill|https://github.com/hermeshai/hermesh/pull/133\nsay opened 133",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := started.Session.SessionId
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	res, err := eng.RefreshGitStatusWithOptions(ctx, owner, &sessionv1.RefreshGitStatusRequest{
		SessionIds: []string{sid},
		SyncRemote: true,
		Force:      true,
	})
	if err != nil || len(res.Sessions) != 1 {
		t.Fatalf("RefreshGitStatusWithOptions: err=%v res=%+v", err, res)
	}
	got := res.Sessions[0]
	if got.GetGitStatus().GetBranch() != "polish/environment-badge-status-dots" || got.GetGitStatus().GetTargetRef() != "main" {
		t.Fatalf("expected PR head->base polish/environment-badge-status-dots -> main, got %+v", got.GetGitStatus())
	}
	if got.GetWorkspaceStrategy().GetBranch() != "polish/environment-badge-status-dots" || got.GetBranch() != "polish/environment-badge-status-dots" {
		t.Fatalf("expected in_place session to adopt PR head branch, got strategy=%q branch=%q", got.GetWorkspaceStrategy().GetBranch(), got.GetBranch())
	}
}

func TestEngineMultiPullRequestTrackingAndLegacyBackfill(t *testing.T) {
	ctx := context.Background()

	var mu sync.Mutex
	pr284State := "MERGED"
	pr285State := "OPEN"
	var gqlCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gqlCalls.Add(1)
		var req struct {
			Query string `json:"query"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		mu.Lock()
		s284, s285 := pr284State, pr285State
		mu.Unlock()

		data := map[string]map[string]any{}
		curRepo := "r0"
		for _, rawLine := range strings.Split(req.Query, "\n") {
			line := strings.TrimSpace(rawLine)
			if strings.HasPrefix(line, "r") && strings.Contains(line, ": repository(") {
				alias, _, _ := strings.Cut(line, ":")
				curRepo = strings.TrimSpace(alias)
				data[curRepo] = map[string]any{}
				continue
			}
			if strings.HasPrefix(line, "q") && strings.Contains(line, ": pullRequest(number: 284)") {
				qAlias, _, _ := strings.Cut(line, ":")
				data[curRepo][strings.TrimSpace(qAlias)] = map[string]any{
					"number":      284,
					"url":         "https://github.com/hermeshai/hermesh/pull/284",
					"title":       "Telegram: auto-title unnamed DM topics",
					"state":       s284,
					"isDraft":     false,
					"baseRefName": "main",
					"headRefName": "fix/telegram-topic-titles",
				}
			} else if strings.HasPrefix(line, "q") && strings.Contains(line, ": pullRequest(number: 285)") {
				qAlias, _, _ := strings.Cut(line, ":")
				data[curRepo][strings.TrimSpace(qAlias)] = map[string]any{
					"number":      285,
					"url":         "https://github.com/hermeshai/hermesh/pull/285",
					"title":       "Channels/Her: stop mirroring owner app prompts",
					"state":       s285,
					"isDraft":     false,
					"baseRefName": "main",
					"headRefName": "fix/telegram-dm-thread-mirror-and-routing",
				}
			} else if strings.HasPrefix(line, "q") && strings.Contains(line, ": pullRequests(") {
				qAlias, _, _ := strings.Cut(line, ":")
				data[curRepo][strings.TrimSpace(qAlias)] = map[string]any{"nodes": []any{}}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()

	t.Setenv("HERMESH_GITHUB_GRAPHQL_URL", srv.URL)
	t.Setenv("HERMESH_GITHUB_TEST_TOKEN", "gho_test")
	t.Setenv("HERMESH_GITHUB_CACHE_TTL_MS", "0")

	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	owner := OwnerPrincipal("dev_owner", "Owner")

	repo := initGitProject(t)
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	origin := filepath.Join(t.TempDir(), "origin.git")
	git(repo, "init", "--bare", "-b", "main", origin)
	git(repo, "remote", "add", "origin", origin)
	git(repo, "push", "-u", "origin", "main")
	git(repo, "remote", "set-url", "origin", "https://github.com/hermeshai/hermesh.git")
	git(repo, "remote", "set-url", "--push", "origin", origin)

	if err := eng.SyncWorkspace("hermesh", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}

	waitCond := func(id string, desc string, pred func(*sessionv1.Session) bool) *sessionv1.Session {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for {
			proj, err := eng.GetSession(ctx, owner, id)
			if err != nil {
				t.Fatal(err)
			}
			if pred(proj.Session) {
				return proj.Session
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s: status=%v git=%+v", desc, proj.Session.Status, proj.Session.GetGitStatus())
			}
			time.Sleep(15 * time.Millisecond)
		}
	}

	// Turn 1: Agent creates PR #284 (already merged on GitHub).
	started, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "hermesh",
		InitialPrompt: "run gh pr list --state all|https://github.com/hermeshai/hermesh/pull/283\nrun gh pr create --fill|https://github.com/hermeshai/hermesh/pull/284\nsay opened 284",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := started.Session.SessionId
	s1 := waitCond(sid, "PR #284 merged", func(s *sessionv1.Session) bool {
		gs := s.GetGitStatus()
		return s.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE &&
			len(gs.GetPullRequests()) == 1 &&
			gs.GetPullRequests()[0].GetNumber() == 284 &&
			gs.GetPullRequests()[0].GetState() == sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED &&
			gs.GetState() == sessionv1.GitState_GIT_STATE_MERGED
	})

	// Intermediate state (like Turn 9): agent checks out a second branch and pushes before opening PR #285.
	wt := s1.GetWorkspaceStrategy().GetWorktreePath()
	git(wt, "checkout", "-b", "fix/telegram-dm-thread-mirror-and-routing")
	if err := os.WriteFile(filepath.Join(wt, "part2.txt"), []byte("routing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(wt, "-c", "user.name=T", "-c", "user.email=t@h.local", "add", "part2.txt")
	git(wt, "-c", "user.name=T", "-c", "user.email=t@h.local", "commit", "-m", "fix: dm routing")
	git(wt, "push", origin, "HEAD:refs/heads/fix/telegram-dm-thread-mirror-and-routing")
	git(wt, "update-ref", "refs/remotes/origin/fix/telegram-dm-thread-mirror-and-routing", "HEAD")

	refPushed, err := eng.RefreshGitStatusWithOptions(ctx, owner, &sessionv1.RefreshGitStatusRequest{
		SessionIds: []string{sid},
		SyncRemote: true,
	})
	if err != nil || len(refPushed.Sessions) != 1 {
		t.Fatalf("RefreshGitStatus intermediate pushed branch: %v, %+v", err, refPushed)
	}
	gsMid := refPushed.Sessions[0].GetGitStatus()
	if gsMid.GetState() != sessionv1.GitState_GIT_STATE_PUSHED ||
		gsMid.GetBranch() != "fix/telegram-dm-thread-mirror-and-routing" ||
		gsMid.GetPrNumber() != 0 ||
		len(gsMid.GetPullRequests()) != 1 ||
		gsMid.GetPullRequests()[0].GetNumber() != 284 {
		t.Fatalf("expected new pushed branch to stay PUSHED while retaining PR #284 in pull_requests, got %+v", gsMid)
	}

	// Turn 2: Agent creates PR #285 on the second branch (OPEN while #284 is MERGED).
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid,
		Text:      "run gh pr create --fill|https://github.com/hermeshai/hermesh/pull/285\nsay opened 285",
	}); err != nil {
		t.Fatal(err)
	}
	s2 := waitCond(sid, "both PR #284 (MERGED) and PR #285 (OPEN) tracked", func(s *sessionv1.Session) bool {
		gs := s.GetGitStatus()
		prs := gs.GetPullRequests()
		return s.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE &&
			len(prs) == 2 &&
			prs[0].GetNumber() == 284 &&
			prs[0].GetState() == sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED &&
			prs[1].GetNumber() == 285 &&
			prs[1].GetState() == sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN &&
			prs[1].GetTitle() == "Channels/Her: stop mirroring owner app prompts"
	})
	// Rolled-up session state must reflect the still-OPEN PR #285 (PUSHED), not prematurely MERGED.
	if s2.GetGitStatus().GetState() != sessionv1.GitState_GIT_STATE_PUSHED ||
		s2.GetGitStatus().GetPrNumber() != 285 ||
		s2.GetGitStatus().GetPrState() != sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN {
		t.Fatalf("expected rolled-up status to prioritize open PR #285, got %+v", s2.GetGitStatus())
	}

	// Legacy backfill check: simulate a pre-upgrade session record on disk that only persisted scalar PR #285
	// with empty PullRequests, and verify RefreshGitStatus backfills [#284, #285] in chronological order
	// and resolves #284's MERGED state without mutating UpdatedAt.
	updatedBefore := s2.UpdatedAt.AsTime()
	_, err = eng.st.Mutate(func(tx *store.Tx) error {
		cur, gErr := tx.GetSession(sid)
		if gErr != nil {
			return gErr
		}
		cur.GitStatus.PullRequests = nil
		return tx.PutSessionPreserveUpdatedAt(cur)
	})
	if err != nil {
		t.Fatal(err)
	}
	backfilledRes, err := eng.RefreshGitStatusWithOptions(ctx, owner, &sessionv1.RefreshGitStatusRequest{
		SessionIds: []string{sid},
		SyncRemote: true,
	})
	if err != nil || len(backfilledRes.Sessions) != 1 {
		t.Fatalf("RefreshGitStatus legacy backfill failed: %v, %+v", err, backfilledRes)
	}
	bfSess := backfilledRes.Sessions[0]
	if !bfSess.UpdatedAt.AsTime().Equal(updatedBefore) {
		t.Fatalf("legacy backfill mutated UpdatedAt: got %v, want %v", bfSess.UpdatedAt.AsTime(), updatedBefore)
	}
	bfPRs := bfSess.GetGitStatus().GetPullRequests()
	if len(bfPRs) != 2 ||
		bfPRs[0].GetNumber() != 284 || bfPRs[0].GetState() != sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED ||
		bfPRs[1].GetNumber() != 285 || bfPRs[1].GetState() != sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN {
		t.Fatalf("unexpected backfilled PRs: %+v", bfPRs)
	}

	// Finally merge PR #285 on GitHub -> rolled-up status transitions to MERGED and further refreshes make 0 GraphQL calls.
	mu.Lock()
	pr285State = "MERGED"
	mu.Unlock()

	finalRes, err := eng.RefreshGitStatusWithOptions(ctx, owner, &sessionv1.RefreshGitStatusRequest{
		SessionIds: []string{sid},
		SyncRemote: true,
	})
	if err != nil || len(finalRes.Sessions) != 1 {
		t.Fatalf("RefreshGitStatus final merge failed: %v, %+v", err, finalRes)
	}
	finalGS := finalRes.Sessions[0].GetGitStatus()
	if finalGS.GetState() != sessionv1.GitState_GIT_STATE_MERGED ||
		finalGS.GetPrState() != sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED ||
		len(finalGS.GetPullRequests()) != 2 ||
		finalGS.GetPullRequests()[1].GetState() != sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED {
		t.Fatalf("expected all PRs and rolled-up status MERGED, got %+v", finalGS)
	}
	callsBefore := gqlCalls.Load()
	if _, err := eng.RefreshGitStatus(ctx, owner, []string{sid}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	if gqlCalls.Load() != callsBefore {
		t.Fatalf("expected 0 GraphQL requests once all tracked PRs are MERGED, got %d -> %d", callsBefore, gqlCalls.Load())
	}
}
