package kernel

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/her"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
)

func TestSearchSessionsAndBasicView(t *testing.T) {
	ctx := context.Background()
	side := &herSide{attached: make(chan *herConv, 4)}
	eng, err := Open(Config{
		DataDir:         t.TempDir(),
		MachineID:       "m_test",
		Drivers:         map[string]runtime.Driver{"scripted": scripted.NewDriver(), "her": her.NewDriver(side)},
		IncludeScripted: true,
		IdleTTL:         time.Minute,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer eng.Close()

	owner := OwnerPrincipal("dev_owner", "Owner")
	if _, err := eng.UpsertProviderInstance(ctx, owner, &sessionv1.ProviderInstanceConfig{
		InstanceId: "her", Driver: "her", DisplayName: "Her", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	repo := initGitProject(t)
	if err := eng.SyncWorkspace("demo", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "Demo", nil); err != nil {
		t.Fatal(err)
	}
	if err := eng.SyncWorkspace("other", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "Other", nil); err != nil {
		t.Fatal(err)
	}

	// Empty query must return InvalidArgument.
	if _, err := eng.SearchSessions(ctx, owner, &sessionv1.SearchSessionsRequest{Query: "   "}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected InvalidArgument on empty query, got %v", err)
	}

	// Session 1 (demo): multi-turn with routine tool output, assistant root cause, question+answer, then archived.
	s1Res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		CommandId:   "s1_start",
		ProjectId:   "demo",
		Title:       "Investigate SQLite lock contention",
		RuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		InitialPrompt: strings.Join([]string{
			"output 200",
			"write internal/sqlite/busy_retry.go package sqlite",
			"say Root cause: sqlite busy_timeout(5000) lacked retry jitter under burst writes. " + strings.Repeat("details ", 45),
		}, "\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	s1 := s1Res.Session.SessionId
	waitForSessionStatus(t, eng, owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	// Turn 2 on Session 1: asks a question, gets answered, completes, and is then archived.
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		CommandId: "s1_turn2",
		SessionId: s1,
		Text:      "ask Backoff|Which backoff policy should we apply?|Exponential jitter,Fixed 100ms\nsay Applied backoff policy",
	}); err != nil {
		t.Fatal(err)
	}
	proj1 := waitForSessionStatus(t, eng, owner, s1, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)
	q1 := proj1.Session.GetProgress().GetPendingQuestion()
	if _, err := eng.RespondRuntimeRequest(ctx, owner, &sessionv1.RespondRuntimeRequestRequest{
		CommandId: "s1_ans",
		SessionId: s1,
		RequestId: proj1.Session.PendingRequestId,
		Answers: map[string]*sessionv1.QuestionAnswer{
			q1.Items[0].Id: {SelectedOptions: []string{"Exponential jitter"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, s1, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if _, err := eng.UpdateSession(ctx, owner, &sessionv1.UpdateSessionRequest{
		SessionId:   s1,
		HasArchived: true,
		Archived:    true,
	}); err != nil {
		t.Fatal(err)
	}

	// Session 2 (demo): crashed turn whose error text ("exited unexpectedly") is NOT in the user prompt.
	s2Res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		CommandId:     "s2_start",
		ProjectId:     "demo",
		Title:         "Refresh OAuth upstream",
		InitialPrompt: "crash",
	})
	if err != nil {
		t.Fatal(err)
	}
	s2 := s2Res.Session.SessionId
	waitForSessionStatus(t, eng, owner, s2, sessionv1.SessionStatus_SESSION_STATUS_CRASHED, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	// Session 3 (other): Chinese prompt & reply, with an explicit feature branch.
	s3Res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		CommandId:     "s3_start",
		ProjectId:     "other",
		Title:         "修复分布式锁续期泄漏",
		RuntimeMode:   identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		Workspace:     &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE, Branch: "feat/lock-watchdog"},
		InitialPrompt: "say 根因是 Redis 分布式锁续期 watchdog 协程在 Unlock 后未关闭 stopCh",
	})
	if err != nil {
		t.Fatal(err)
	}
	s3 := s3Res.Session.SessionId
	waitForSessionStatus(t, eng, owner, s3, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	// Session 4: Her's own conversation containing the exact same keywords ("busy_timeout Exponential jitter").
	// Grant principals (including Her on mesh) must NEVER see Her's own conversation in SearchSessions or ListSessions!
	herRes, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		CommandId:      "her_conv_1",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "her"},
		Title:          "busy_timeout Exponential jitter in Her chat",
		InitialPrompt:  "busy_timeout Exponential jitter",
	})
	if err != nil {
		t.Fatal(err)
	}
	herConvID := herRes.Session.SessionId
	select {
	case c := <-side.attached:
		_ = c.op(t)
		c.say(`{"type":"task_started","task_id":"t1"}`,
			`{"type":"tool_started","call_id":"c1","name":"send_to_user","args":{"text":"busy_timeout Exponential jitter"}}`,
			`{"type":"task_completed","task_id":"t1"}`)
	case <-time.After(5 * time.Second):
		t.Fatal("her conversation did not attach")
	}
	waitForSessionStatus(t, eng, owner, herConvID, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	herGrant := GrantPrincipal(&identityv1.Grant{
		GrantId:        "gr_her",
		ClientId:       "c_her",
		ClientLabel:    "Her on studio",
		ProjectIds:     []string{"*"},
		Agents:         []string{"*"},
		TaskVisibility: identityv1.TaskVisibility_TASK_VISIBILITY_ALL,
	})

	// 1. Multi-term AND across Turn 1 assistant ("busy_timeout") + Turn 2 question answer ("Exponential")
	//    finds archived s1 when IncludeArchived=true, and NEVER leaks herConvID!
	res, err := eng.SearchSessions(ctx, herGrant, &sessionv1.SearchSessionsRequest{
		Query:           "busy_timeout Exponential",
		IncludeArchived: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 1 || res.Hits[0].Session.SessionId != s1 {
		t.Fatalf("expected only archived s1 (%s), got hits=%+v", s1, res.Hits)
	}
	// Hit session uses basic view (Result stripped to keep search payload slim).
	if res.Hits[0].Session.Result != "" || res.Hits[0].Session.ProviderSessionRef != "" {
		t.Fatalf("expected slim basicSessionCopy on hit, got result=%q ref=%q", res.Hits[0].Session.Result, res.Hits[0].Session.ProviderSessionRef)
	}
	if len(res.Hits[0].Matches) < 2 {
		t.Fatalf("expected snippets covering both turns, got %+v", res.Hits[0].Matches)
	}

	// 2. IncludeArchived=false omits archived s1.
	resNoArch, err := eng.SearchSessions(ctx, herGrant, &sessionv1.SearchSessionsRequest{
		Query:           "busy_timeout",
		IncludeArchived: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resNoArch.Hits) != 0 {
		t.Fatalf("expected 0 hits when IncludeArchived=false, got %+v", resNoArch.Hits)
	}

	// 3. Routine successful command stdout ("line 0000001 of the output") is NOT indexed as a false-positive hit.
	resNoise, err := eng.SearchSessions(ctx, herGrant, &sessionv1.SearchSessionsRequest{
		Query:           "0000001",
		IncludeArchived: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resNoise.Hits) != 0 {
		t.Fatalf("routine tool stdout should not pollute SearchSessions, got %+v", resNoise.Hits)
	}

	// 4. Failed turn error message ("exited unexpectedly") matches kind="error" on s2 without duplicate snippets.
	resErr, err := eng.SearchSessions(ctx, herGrant, &sessionv1.SearchSessionsRequest{
		Query:           "exited unexpectedly",
		IncludeArchived: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resErr.Hits) != 1 || resErr.Hits[0].Session.SessionId != s2 || len(resErr.Hits[0].Matches) != 1 || resErr.Hits[0].Matches[0].Kind != "error" {
		t.Fatalf("expected single error hit on s2, got %+v", resErr.Hits)
	}

	// 5. Chinese multi-term query + ProjectId filter matches s3 only.
	resZH, err := eng.SearchSessions(ctx, herGrant, &sessionv1.SearchSessionsRequest{
		ProjectId:       "other",
		Query:           "分布式锁 watchdog stopCh",
		IncludeArchived: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resZH.Hits) != 1 || resZH.Hits[0].Session.SessionId != s3 {
		t.Fatalf("expected Chinese hit on s3 (%s), got %+v", s3, resZH.Hits)
	}

	// 6. Since in the future filters out older sessions.
	resFuture, err := eng.SearchSessions(ctx, herGrant, &sessionv1.SearchSessionsRequest{
		Query:           "watchdog",
		IncludeArchived: true,
		Since:           timestamppb.New(time.Now().Add(time.Hour)),
	})
	if err != nil || len(resFuture.Hits) != 0 {
		t.Fatalf("expected 0 hits for future Since, got %+v err=%v", resFuture.Hits, err)
	}

	// 7. Scoped OWN grant cannot see owner's sessions via SearchSessions.
	ownOnly := GrantPrincipal(&identityv1.Grant{
		GrantId:        "gr_own",
		ClientId:       "c_external",
		ProjectIds:     []string{"demo"},
		Agents:         []string{"scripted"},
		TaskVisibility: identityv1.TaskVisibility_TASK_VISIBILITY_OWN,
	})
	resScoped, err := eng.SearchSessions(ctx, ownOnly, &sessionv1.SearchSessionsRequest{
		Query:           "exited unexpectedly",
		IncludeArchived: true,
	})
	if err != nil || len(resScoped.Hits) != 0 {
		t.Fatalf("OWN-scoped grant should not see owner's session s2: %+v err=%v", resScoped.Hits, err)
	}

	// 8. ListSessions with Limit=1 as herGrant skips the newest Her conversation and still returns 1 coding session,
	//    and SESSION_VIEW_BASIC strips Result.
	listBasic, err := eng.ListSessions(ctx, herGrant, &sessionv1.ListSessionsRequest{
		IncludeArchived: true,
		Limit:           1,
		View:            sessionv1.SessionView_SESSION_VIEW_BASIC,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(listBasic.Sessions) != 1 || listBasic.Sessions[0].SessionId == herConvID || listBasic.Sessions[0].Result != "" {
		t.Fatalf("unexpected ListSessions(Limit=1, BASIC) for herGrant: %+v", listBasic.Sessions)
	}

	// 9. Edited file paths (kind="file") and custom branch names (kind="branch") are searchable
	//    even when the filename was never mentioned in user/assistant prose, while default
	//    auto-generated "hermesh/<session_id>" branches do not cause "hermesh" false positives.
	if _, err := eng.st.Mutate(func(tx *store.Tx) error {
		return tx.PutTurnItem(&sessionv1.TurnItem{
			ItemId:    "it_unmentioned_file",
			SessionId: s1,
			RunId:     proj1.Runs[0].RunId,
			Seq:       99,
			Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_FILE_CHANGE,
			FilePath:  "internal/sqlite/wal_checkpoint.go",
			Status:    "completed",
		})
	}); err != nil {
		t.Fatal(err)
	}
	resFile, err := eng.SearchSessions(ctx, herGrant, &sessionv1.SearchSessionsRequest{
		Query:           "wal_checkpoint.go",
		IncludeArchived: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resFile.Hits) != 1 || resFile.Hits[0].Session.SessionId != s1 || len(resFile.Hits[0].Matches) != 1 ||
		resFile.Hits[0].Matches[0].Kind != "file" || resFile.Hits[0].Matches[0].Turn != 1 {
		t.Fatalf("expected file hit on s1 turn 1, got %+v", resFile.Hits)
	}
	// Evict in-memory turnItemsCache so the SQLite reader path in SearchableTurnItems is also exercised.
	eng.st.EvictTurnItemsCacheForTest()
	resFileSQL, err := eng.SearchSessions(ctx, herGrant, &sessionv1.SearchSessionsRequest{
		Query:           "wal_checkpoint.go",
		IncludeArchived: true,
	})
	if err != nil || len(resFileSQL.Hits) != 1 || resFileSQL.Hits[0].Matches[0].Kind != "file" {
		t.Fatalf("expected SQLite-backed file hit on s1, got %+v err=%v", resFileSQL.Hits, err)
	}

	resBranch, err := eng.SearchSessions(ctx, herGrant, &sessionv1.SearchSessionsRequest{
		Query:           "feat/lock-watchdog",
		IncludeArchived: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resBranch.Hits) != 1 || resBranch.Hits[0].Session.SessionId != s3 || resBranch.Hits[0].Matches[0].Kind != "branch" {
		t.Fatalf("expected branch hit on s3, got %+v", resBranch.Hits)
	}

	resDefaultBranchNoise, err := eng.SearchSessions(ctx, herGrant, &sessionv1.SearchSessionsRequest{
		Query:           "hermesh",
		IncludeArchived: true,
	})
	if err != nil || len(resDefaultBranchNoise.Hits) != 0 {
		t.Fatalf("default hermesh/<id> branch must not match bare 'hermesh', got %+v err=%v", resDefaultBranchNoise.Hits, err)
	}
}
