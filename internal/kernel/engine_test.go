package kernel

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
)

func initGitProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@hermesh.local")
	_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, ".claude", "commands"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, ".claude", "commands", "review.md"), []byte("Review diff"), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, "skills", "deploy"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "skills", "deploy", "SKILL.md"), []byte("# Deploy"), 0o644)
	run("add", ".")
	run("commit", "-m", "init")
	return dir
}

func openTestEngine(t *testing.T, dataDir string, idleTTL time.Duration) (*Engine, *scripted.Driver, *scripted.Driver) {
	t.Helper()
	drv1 := scripted.NewDriver()
	drv2 := &scripted.Driver{DisableHotSwitch: true, DisableResume: true}
	eng, err := Open(Config{
		DataDir:         dataDir,
		MachineID:       "m_test",
		Drivers:         map[string]runtime.Driver{"scripted": drv1, "alt": drv2},
		IncludeScripted: true,
		IdleTTL:         idleTTL,
	})
	if err != nil {
		t.Fatalf("Open engine: %v", err)
	}
	owner := OwnerPrincipal("dev_owner", "Owner Laptop")
	_, err = eng.UpsertProviderInstance(context.Background(), owner, &sessionv1.ProviderInstanceConfig{
		InstanceId:  "alt-agent",
		Driver:      "alt",
		DisplayName: "Alt Unresumable Agent",
		Enabled:     true,
		Env:         map[string]string{"ALT_API_KEY": "sk-super-secret-value", "PUBLIC_ENV": "1"},
	})
	if err != nil {
		t.Fatalf("UpsertProviderInstance: %v", err)
	}
	return eng, drv1, drv2
}

func waitForSessionStatus(t *testing.T, eng *Engine, p *Principal, sessionID string, want ...sessionv1.SessionStatus) *sessionv1.SessionProjection {
	t.Helper()
	wait := 8 * time.Second
	if goruntime.GOOS == "windows" {
		// Git is slower there: a project group session makes a worktree in each of several repositories first.
		wait = 30 * time.Second
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		proj, err := eng.GetSession(context.Background(), p, sessionID)
		if err == nil {
			for _, w := range want {
				if proj.Session.Status == w {
					return proj
				}
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	proj, _ := eng.GetSession(context.Background(), p, sessionID)
	t.Fatalf("timed out waiting for session %s status %v (current=%v)", sessionID, want, proj.GetSession().GetStatus())
	return nil
}

func TestProviderCatalogEnvRedactionAndIdempotency(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	eng, _, _ := openTestEngine(t, dataDir, time.Minute)
	defer eng.Close()

	repo := initGitProject(t)
	if err := eng.SyncWorkspace("demo", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "Demo repo", nil); err != nil {
		t.Fatal(err)
	}

	owner := OwnerPrincipal("dev_owner", "Owner")
	providers, err := eng.ListProviders(ctx, owner, "demo", true)
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	var alt *sessionv1.ProviderInstance
	for _, p := range providers.Providers {
		if p.InstanceId == "alt-agent" {
			alt = p
		}
	}
	if alt == nil {
		t.Fatalf("alt-agent missing from ListProviders")
	}
	if alt.RedactedEnv["ALT_API_KEY"] != "••••••••" || alt.RedactedEnv["PUBLIC_ENV"] != "1" {
		t.Fatalf("unexpected redacted env: %+v", alt.RedactedEnv)
	}
	if len(alt.SlashCommands) == 0 || len(alt.Skills) == 0 {
		t.Fatalf("expected workspace commands & skills scanned, got cmds=%v skills=%v", alt.SlashCommands, alt.Skills)
	}

	// Updating instance with redacted placeholder preserves original secret in store!
	_, err = eng.UpsertProviderInstance(ctx, owner, &sessionv1.ProviderInstanceConfig{
		InstanceId:  "alt-agent",
		Driver:      "alt",
		DisplayName: "Alt Renamed",
		Enabled:     true,
		Env:         map[string]string{"ALT_API_KEY": "••••••••"},
	})
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := eng.Store().ProviderInstances()
	for _, c := range stored {
		if c.InstanceId == "alt-agent" && c.Env["ALT_API_KEY"] != "sk-super-secret-value" {
			t.Fatalf("secret env value was clobbered by placeholder: %q", c.Env["ALT_API_KEY"])
		}
	}

	// Idempotent StartSession with same command_id returns identical session_id & run_id.
	req := &sessionv1.StartSessionRequest{
		CommandId:     "cmd_launch_1",
		ProjectId:     "demo",
		InitialPrompt: "say Hello world",
	}
	r1, err := eng.StartSession(ctx, owner, req)
	if err != nil {
		t.Fatalf("StartSession #1: %v", err)
	}
	r2, err := eng.StartSession(ctx, owner, req)
	if err != nil {
		t.Fatalf("StartSession #2 (replay): %v", err)
	}
	if r1.Session.SessionId != r2.Session.SessionId || r1.InitialRun.RunId != r2.InitialRun.RunId {
		t.Fatalf("idempotent replay created duplicate session/run: %v vs %v", r1.Session.SessionId, r2.Session.SessionId)
	}
	// Reusing command_id for a different RPC method must reject with InvalidArgument.
	_, err = eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd_launch_1",
		SessionId: r1.Session.SessionId,
		Text:      "hi",
	})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected InvalidArgument on cross-method command_id reuse, got %v", err)
	}
	waitForSessionStatus(t, eng, owner, r1.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
}

func TestMultiPrincipalGrantCeilingAndApprovalBoundary(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()

	repo := initGitProject(t)
	_ = eng.SyncWorkspace("allowed-proj", repo, "main", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil)
	_ = eng.SyncWorkspace("secret-proj", repo, "main", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil)

	owner := OwnerPrincipal("dev_owner", "Owner")
	extGrant := GrantPrincipal(&identityv1.Grant{
		GrantId:        "gr_ext_1",
		ClientId:       "cli_bot",
		ClientLabel:    "External Orchestrator",
		ProjectIds:     []string{"allowed-proj"},
		Agents:         []string{"scripted"},
		MaxRuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_AUTO_EDITS,
		TaskVisibility: identityv1.TaskVisibility_TASK_VISIBILITY_OWN,
	})

	// 1. Grant cannot launch in unauthorized project or unauthorized provider.
	if _, err := eng.StartSession(ctx, extGrant, &sessionv1.StartSessionRequest{ProjectId: "secret-proj"}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("expected PermissionDenied on secret-proj, got %v", err)
	}
	if _, err := eng.StartSession(ctx, extGrant, &sessionv1.StartSessionRequest{
		ProjectId:      "allowed-proj",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "alt-agent"},
	}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("expected PermissionDenied on alt-agent, got %v", err)
	}

	// 2. Grant requesting FULL_ACCESS is clamped to AUTO_EDITS!
	//    Workspace file edit auto-succeeds, while `npm install` command pauses for TOOL_APPROVAL.
	launched, err := eng.StartSession(ctx, extGrant, &sessionv1.StartSessionRequest{
		ProjectId:   "allowed-proj",
		RuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		InitialPrompt: strings.Join([]string{
			"write auto_allowed.txt|hello from auto_edits",
			"shell npm install leftpad|installed 1 pkg",
			"shell npm install rightpad|installed 2nd pkg",
		}, "\n"),
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if launched.Session.EffectiveRuntimeMode != identityv1.RuntimeMode_RUNTIME_MODE_AUTO_EDITS {
		t.Fatalf("EffectiveRuntimeMode = %v, want AUTO_EDITS", launched.Session.EffectiveRuntimeMode)
	}

	proj := waitForSessionStatus(t, eng, extGrant, launched.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)
	reqID := proj.Session.PendingRequestId
	if reqID == "" {
		t.Fatalf("expected pending request ID")
	}

	// 3. External Grant MUST NOT be able to self-approve TOOL_APPROVAL!
	_, err = eng.RespondRuntimeRequest(ctx, extGrant, &sessionv1.RespondRuntimeRequestRequest{
		SessionId: launched.Session.SessionId,
		RequestId: reqID,
		Decision:  sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_ONCE,
	})
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("expected PermissionDenied when external grant attempts self-approval, got %v", err)
	}

	// 4. Owner approves with ACCEPT_FOR_SESSION ("cmd:npm install"):
	//    The second `npm install rightpad` command in the same turn must auto-allow WITHOUT pausing again!
	_, err = eng.RespondRuntimeRequest(ctx, owner, &sessionv1.RespondRuntimeRequestRequest{
		CommandId: "approve_npm",
		SessionId: launched.Session.SessionId,
		RequestId: reqID,
		Decision:  sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_FOR_SESSION,
	})
	if err != nil {
		t.Fatalf("Owner approve: %v", err)
	}

	finalProj := waitForSessionStatus(t, eng, owner, launched.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if len(finalProj.Requests) != 1 {
		t.Fatalf("expected second npm install to auto-allow via session rule, got %d requests", len(finalProj.Requests))
	}
}

func TestDeclineFeedbackUserInputPlanModeAndZeroPersistenceSecrets(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	eng, _, _ := openTestEngine(t, dataDir, time.Minute)
	defer eng.Close()

	repo := initGitProject(t)
	_ = eng.SyncWorkspace("proj", repo, "main", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil)
	owner := OwnerPrincipal("dev_owner", "Owner")

	// Upload an attachment blob for structured question answer.
	blobRef, err := eng.Store().PutBlob("spec.txt", "text/plain", []byte("spec-contents"))
	if err != nil {
		t.Fatal(err)
	}

	// Start in PLAN mode: propose a plan, ask a question, request a secret, then edit a file!
	launched, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:       "proj",
		RuntimeMode:     identityv1.RuntimeMode_RUNTIME_MODE_SUPERVISED,
		InteractionMode: sessionv1.InteractionMode_INTERACTION_MODE_PLAN,
		InitialPrompt: strings.Join([]string{
			"propose-plan Unified Refactor|1. Build kernel\\n2. Test everything",
			"ask db_choice|Database|Which DB?|SQLite,Postgres",
			"ask-secret PROD_TOKEN|Deploy verification",
			"write plan_implemented.txt|built after plan approval",
		}, "\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := launched.Session.SessionId

	// 1. Wait for PLAN_REVIEW and approve it -> session atomically switches PLAN -> CODE!
	p1 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)
	_, err = eng.RespondRuntimeRequest(ctx, owner, &sessionv1.RespondRuntimeRequestRequest{
		SessionId:   sid,
		RequestId:   p1.Session.PendingRequestId,
		ApprovePlan: true,
	})
	if err != nil {
		t.Fatalf("ApprovePlan: %v", err)
	}

	// 2. Wait for USER_INPUT and answer with option + custom text + attachment.
	p2 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)
	_, err = eng.RespondRuntimeRequest(ctx, owner, &sessionv1.RespondRuntimeRequestRequest{
		SessionId: sid,
		RequestId: p2.Session.PendingRequestId,
		Answers: map[string]*sessionv1.QuestionAnswer{
			"db_choice": {
				SelectedOptions: []string{"SQLite"},
				CustomText:      "WAL mode",
				Attachments:     []*sessionv1.AttachmentRef{blobRef},
			},
		},
	})
	if err != nil {
		t.Fatalf("Answer USER_INPUT: %v", err)
	}

	// 3. Wait for SECRET_INPUT and provide a sensitive token.
	const topSecret = "sec_99887766_NEVER_PERSIST_ME"
	p3 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)
	_, err = eng.RespondRuntimeRequest(ctx, owner, &sessionv1.RespondRuntimeRequestRequest{
		SessionId:   sid,
		RequestId:   p3.Session.PendingRequestId,
		SecretValue: topSecret,
	})
	if err != nil {
		t.Fatalf("Provide SECRET_INPUT: %v", err)
	}

	// 4. Wait for TOOL_APPROVAL on write (since RuntimeMode is SUPERVISED, and InteractionMode is now CODE!),
	//    and DECLINE it with steering feedback!
	p4 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)
	if p4.Session.InteractionMode != sessionv1.InteractionMode_INTERACTION_MODE_CODE {
		t.Fatalf("expected InteractionMode to switch to CODE after plan approval, got %v", p4.Session.InteractionMode)
	}
	_, err = eng.RespondRuntimeRequest(ctx, owner, &sessionv1.RespondRuntimeRequestRequest{
		SessionId: sid,
		RequestId: p4.Session.PendingRequestId,
		Decision:  sessionv1.ApprovalDecision_APPROVAL_DECISION_DECLINE,
		Feedback:  "use another filename instead",
	})
	if err != nil {
		t.Fatalf("Decline write: %v", err)
	}

	finalProj := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	var assistantText string
	for _, it := range finalProj.Items {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE {
			assistantText += it.Text + "\n"
		}
	}
	for _, wantSub := range []string{
		"plan_approved=true",
		"answer=SQLite,WAL mode,files=1",
		"secret_received_len=29",
		"[write declined: use another filename instead]",
	} {
		if !strings.Contains(assistantText, wantSub) {
			t.Fatalf("assistant output missing %q; got:\n%s", wantSub, assistantText)
		}
	}

	// Verify topSecret NEVER appears anywhere in SQLite DB or WAL files!
	for _, suffix := range []string{"", "-wal"} {
		raw, err := os.ReadFile(filepath.Join(dataDir, "sessions.db"+suffix))
		if err == nil && strings.Contains(string(raw), topSecret) {
			t.Fatalf("SECURITY VIOLATION: secret value persisted in sessions.db%s!", suffix)
		}
	}
}

func TestSteerQueueReorderEditCancelPromoteAndForceStop(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()

	owner := OwnerPrincipal("dev_owner", "Owner")
	launched, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		InitialPrompt: "think starting_turn\nsleep 350ms\nsay turn1_done",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := launched.Session.SessionId

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		p, _ := eng.GetSession(ctx, owner, sid)
		if p.GetSession().GetActiveProviderSessionId() != "" && len(p.GetItems()) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 1. Live mid-turn STEER injects into Run 1!
	steerRes, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid,
		Text:      "focus on edge cases",
		Intent:    sessionv1.DispatchIntent_DISPATCH_INTENT_STEER,
	})
	if err != nil || !steerRes.SteeredActiveRun {
		t.Fatalf("expected live steer on active run, err=%v res=%+v", err, steerRes)
	}

	// 2. Enqueue 3 follow-up messages while Run 1 is running.
	q1, _ := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid, Text: "say q1_original", Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE,
	})
	q2, _ := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid, Text: "say q2_cancel_me", Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE,
	})
	q3, _ := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid, Text: "say q3_move_first", Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE,
	})

	// Edit q1, Cancel q2, Reorder q3 before q1!
	if _, err := eng.ManageQueue(ctx, owner, &sessionv1.ManageQueueRequest{
		SessionId: sid, Operation: sessionv1.QueueOperation_QUEUE_OPERATION_EDIT, RunId: q1.Run.RunId, Text: "say q1_edited",
	}); err != nil {
		t.Fatalf("Edit queue: %v", err)
	}
	if _, err := eng.ManageQueue(ctx, owner, &sessionv1.ManageQueueRequest{
		SessionId: sid, Operation: sessionv1.QueueOperation_QUEUE_OPERATION_CANCEL, RunId: q2.Run.RunId,
	}); err != nil {
		t.Fatalf("Cancel queue: %v", err)
	}
	mq, err := eng.ManageQueue(ctx, owner, &sessionv1.ManageQueueRequest{
		SessionId: sid, Operation: sessionv1.QueueOperation_QUEUE_OPERATION_REORDER, RunId: q3.Run.RunId, BeforeRunId: q1.Run.RunId,
	})
	if err != nil {
		t.Fatalf("Reorder queue: %v", err)
	}
	if len(mq.QueuedRuns) != 2 || mq.QueuedRuns[0].RunId != q3.Run.RunId || mq.QueuedRuns[1].RunId != q1.Run.RunId {
		t.Fatalf("unexpected queue order: %+v", mq.QueuedRuns)
	}

	// Wait for Run 1 + q3 + q1 to drain automatically!
	proj := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if proj.Session.GetProgress().GetTurnCount() != 3 {
		t.Fatalf("expected 3 completed runs, got %d", proj.Session.GetProgress().GetTurnCount())
	}
	var ordinals []string
	for _, r := range proj.Runs {
		if r.Status == sessionv1.RunStatus_RUN_STATUS_COMPLETED {
			ordinals = append(ordinals, r.Prompt)
		}
	}
	if len(ordinals) != 3 || ordinals[1] != "say q3_move_first" || ordinals[2] != "say q1_edited" {
		t.Fatalf("unexpected run execution order: %v", ordinals)
	}

	// 3. Test unresponsive `hang` turn + queued follow-up + `InterruptSession(Force=true, HoldQueue=true)` + `RESUME_QUEUE`!
	_, err = eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid, Text: "hang", Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_START,
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_RUNNING)
	_, err = eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid, Text: "say after_force_stop", Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.InterruptSession(ctx, owner, &sessionv1.InterruptSessionRequest{
		SessionId: sid, Force: true, HoldQueue: true,
	}); err != nil {
		t.Fatalf("InterruptSession(Force): %v", err)
	}
	heldProj := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_QUEUED)
	if !heldProj.Session.QueueHeld || heldProj.Session.QueuedRunCount != 1 {
		t.Fatalf("expected held queue with 1 run, got held=%v count=%d", heldProj.Session.QueueHeld, heldProj.Session.QueuedRunCount)
	}

	if _, err := eng.ManageQueue(ctx, owner, &sessionv1.ManageQueueRequest{
		SessionId: sid, Operation: sessionv1.QueueOperation_QUEUE_OPERATION_RESUME_QUEUE,
	}); err != nil {
		t.Fatalf("RESUME_QUEUE: %v", err)
	}
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
}

func TestTransitionsIdleReapCrossProviderHandoffRollbackAndFork(t *testing.T) {
	ctx := context.Background()
	eng, drv1, _ := openTestEngine(t, t.TempDir(), 2*time.Second)
	defer eng.Close()

	repo := initGitProject(t)
	_ = eng.SyncWorkspace("repo", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil)
	owner := OwnerPrincipal("dev_owner", "Owner")

	// Launch in isolated git worktree!
	launched, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId: "repo",
		ModelSelection: &sessionv1.ModelSelection{
			InstanceId: "scripted",
			Model:      "scripted-fast",
			Options: map[string]*sessionv1.OptionValue{
				"reasoningEffort": {Kind: &sessionv1.OptionValue_StringValue{StringValue: "medium"}},
			},
		},
		InitialPrompt: "write step1.txt|step1_v1\ninspect",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := launched.Session.SessionId
	// The worktree is made by the first turn.
	wtPath := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE).Session.WorkspaceStrategy.WorktreePath
	if wtPath == "" || wtPath == repo {
		t.Fatalf("expected isolated worktree path, got %q", wtPath)
	}
	if drv1.StartCount() != 1 {
		t.Fatalf("expected 1 session spawn, got %d", drv1.StartCount())
	}

	// 1. Hot in-session model + option switch WITHOUT spawning a 2nd process!
	cfgRes, err := eng.UpdateSession(ctx, owner, &sessionv1.UpdateSessionRequest{
		SessionId: sid,
		ModelSelection: &sessionv1.ModelSelection{
			InstanceId: "scripted",
			Model:      "scripted-pro",
			Options: map[string]*sessionv1.OptionValue{
				"reasoningEffort": {Kind: &sessionv1.OptionValue_StringValue{StringValue: "high"}},
				"fastMode":        {Kind: &sessionv1.OptionValue_BoolValue{BoolValue: true}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfgRes.TransitionApplied != string(TransitionSwitchInSession) {
		t.Fatalf("TransitionApplied = %q, want switch_in_session", cfgRes.TransitionApplied)
	}
	_, _ = eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid, Text: "write step2.txt|step2_v1\ninspect",
	})
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if drv1.StartCount() != 1 {
		t.Fatalf("hot switch must reuse live session, StartCount=%d", drv1.StartCount())
	}

	// 2. Wait for IdleTTL reaper to close idle session -> next run seamlessly does SpawnAndResume!
	eng.Supervisor().ReapIdle(time.Now().Add(5 * time.Second))
	if eng.Supervisor().ActiveCount() != 0 {
		t.Fatalf("expected idle session to be reaped")
	}
	_, _ = eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid, Text: "inspect",
	})
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if drv1.StartCount() != 2 {
		t.Fatalf("expected SpawnAndResume after idle reap, StartCount=%d", drv1.StartCount())
	}

	// 3. Switch to `alt-agent` (cross-provider) -> must build ContextHandoff including modified files!
	_, err = eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId:      sid,
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "alt-agent", Model: "alt-1"},
		Text:           "inspect",
	})
	if err != nil {
		t.Fatal(err)
	}
	proj := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	var sawHandoff bool
	for _, it := range proj.Items {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_HANDOFF && strings.Contains(it.Text, "step1.txt") && strings.Contains(it.Text, "step2.txt") {
			sawHandoff = true
		}
	}
	if !sawHandoff {
		t.Fatalf("expected HANDOFF item summarizing prior turns and modified files")
	}

	// 4. Fork session at Run #1!
	forkRes, err := eng.ForkSession(ctx, owner, &sessionv1.ForkSessionRequest{
		SourceSessionId: sid,
		UpToRunOrdinal:  1,
		Title:           "Forked After Step 1",
	})
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	forkProj, err := eng.GetSession(ctx, owner, forkRes.Session.SessionId)
	if err != nil || forkProj.Session.GetProgress().GetTurnCount() != 1 {
		t.Fatalf("expected forked session to have 1 run, got %v (err=%v)", forkProj.GetSession().GetProgress().GetTurnCount(), err)
	}

	// 5. Rollback original session to Checkpoint #1 with RestoreFiles=true -> step2.txt disappears, step1.txt remains!
	ckpts, err := eng.ListCheckpoints(ctx, owner, sid)
	if err != nil {
		t.Fatal(err)
	}
	var cp1 *sessionv1.Checkpoint
	for _, c := range ckpts {
		if c.RunOrdinal == 1 {
			cp1 = c
		}
	}
	if cp1 == nil {
		t.Fatalf("checkpoint #1 not found in %+v", ckpts)
	}
	if _, err := eng.RollbackCheckpoint(ctx, owner, &sessionv1.RollbackCheckpointRequest{
		SessionId:    sid,
		CheckpointId: cp1.CheckpointId,
		RestoreFiles: true,
	}); err != nil {
		t.Fatalf("RollbackCheckpoint: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wtPath, "step1.txt")); err != nil {
		t.Fatalf("step1.txt must remain after rollback to run #1: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wtPath, "step2.txt")); !os.IsNotExist(err) {
		t.Fatalf("step2.txt must be removed after rollback to run #1")
	}
}

func TestDaemonCrashOrphanRecoveryAndStreamingReplay(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	eng1, _, _ := openTestEngine(t, dataDir, time.Minute)
	owner := OwnerPrincipal("dev_owner", "Owner")

	// Start a session that pauses on USER_INPUT, and enqueue a follow-up message behind it!
	launched, err := eng1.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		InitialPrompt: "ask q1|Env|Target?|staging,prod",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := launched.Session.SessionId
	p1 := waitForSessionStatus(t, eng1, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)
	reqID := p1.Session.PendingRequestId

	_, err = eng1.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid, Text: "say queued_survived_crash", Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Abruptly close eng1 while Run 1 is WAITING_REQUEST and Run 2 is QUEUED!
	_ = eng1.Close()

	// Reopen Engine on the same DataDir -> recoverOrphans runs!
	eng2, _, _ := openTestEngine(t, dataDir, time.Minute)
	defer eng2.Close()

	recProj, err := eng2.GetSession(ctx, owner, sid)
	if err != nil {
		t.Fatal(err)
	}
	if recProj.Session.Status != sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT {
		t.Fatalf("expected WAITING_INPUT preserved for resumable USER_INPUT, got %v", recProj.Session.Status)
	}
	if recProj.Session.QueuedRunCount != 1 {
		t.Fatalf("expected queued run to survive daemon restart, got %d", recProj.Session.QueuedRunCount)
	}
	var pendingReq *sessionv1.RuntimeRequest
	for _, r := range recProj.Requests {
		if r.RequestId == reqID {
			pendingReq = r
		}
	}
	if pendingReq == nil || pendingReq.ResponseMode != sessionv1.ResponseMode_RESPONSE_MODE_RESUME_TURN {
		t.Fatalf("expected pending request downgraded to RESUME_TURN, got %+v", pendingReq)
	}

	// SubscribeSession from afterSeq=0 replays full event log seamlessly!
	subCtx, cancelSub := context.WithCancel(ctx)
	var replayed int
	go func() {
		_ = eng2.SubscribeSession(subCtx, owner, sid, 0, func(ev *sessionv1.SessionEvent) error {
			replayed++
			if ev.Type == "session.recovered" {
				cancelSub()
			}
			return nil
		})
	}()
	<-subCtx.Done()
	if replayed < 3 {
		t.Fatalf("expected replayed events >= 3, got %d", replayed)
	}

	// Answering the recovered USER_INPUT automatically dispatches a continuation turn AND drains the queued run!
	_, err = eng2.RespondRuntimeRequest(ctx, owner, &sessionv1.RespondRuntimeRequestRequest{
		SessionId: sid,
		RequestId: reqID,
		Answers: map[string]*sessionv1.QuestionAnswer{
			"q1": {SelectedOptions: []string{"staging"}},
		},
	})
	if err != nil {
		t.Fatalf("RespondRuntimeRequest after crash recovery: %v", err)
	}
	afterProj := waitForSessionStatus(t, eng2, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if afterProj.Session.QueuedRunCount != 0 {
		t.Fatalf("expected queued run to drain after answering recovered request, remaining=%d", afterProj.Session.QueuedRunCount)
	}
}

func TestPostTurnArtifactPlanReviewReviseApproveAndSupersede(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()

	repo := initGitProject(t)
	_ = eng.SyncWorkspace("proj", repo, "main", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil)
	owner := OwnerPrincipal("dev_owner", "Owner")

	// 1. Run 1 in PLAN mode proposes a RequestFeedback=true artifact and ends its turn.
	launched, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:       "proj",
		InteractionMode: sessionv1.InteractionMode_INTERACTION_MODE_PLAN,
		InitialPrompt: strings.Join([]string{
			"propose-artifact Implementation Plan|true|# Plan v1\\n\\n1. Draft architecture",
			"say Click Proceed when ready.",
		}, "\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := launched.Session.SessionId

	p1 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)
	if p1.Session.ActiveRunId != "" {
		t.Fatalf("expected ActiveRunId to be empty for post-turn RESUME_TURN plan review, got %q", p1.Session.ActiveRunId)
	}
	if len(p1.Runs) != 1 || p1.Runs[0].Status != sessionv1.RunStatus_RUN_STATUS_COMPLETED {
		t.Fatalf("expected Run 1 COMPLETED, got %+v", p1.Runs)
	}
	req1ID := p1.Session.PendingRequestId
	var req1 *sessionv1.RuntimeRequest
	for _, r := range p1.Requests {
		if r.RequestId == req1ID {
			req1 = r
		}
	}
	if req1 == nil ||
		req1.Kind != sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_PLAN_REVIEW ||
		req1.ResponseMode != sessionv1.ResponseMode_RESPONSE_MODE_RESUME_TURN ||
		!strings.Contains(req1.GetPlanReview().GetMarkdown(), "# Plan v1") {
		t.Fatalf("unexpected post-turn PLAN_REVIEW request: %+v", req1)
	}

	// 2. Ask for revision (ApprovePlan=false) -> stays in PLAN mode and dispatches continuation Run 2!
	revRes, err := eng.RespondRuntimeRequest(ctx, owner, &sessionv1.RespondRuntimeRequestRequest{
		SessionId:   sid,
		RequestId:   req1ID,
		ApprovePlan: false,
		Feedback:    "include rollback verification",
	})
	if err != nil {
		t.Fatalf("RespondRuntimeRequest(revise): %v", err)
	}
	if revRes.Session.InteractionMode != sessionv1.InteractionMode_INTERACTION_MODE_PLAN {
		t.Fatalf("expected PLAN mode retained on revision, got %v", revRes.Session.InteractionMode)
	}
	p2 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if len(p2.Runs) != 2 || p2.Runs[1].Prompt != "Please revise the plan: include rollback verification" {
		t.Fatalf("expected Run 2 revision prompt, got runs=%+v", p2.Runs)
	}

	// 3. Run 3 emits both a RequestFeedback=true revised plan AND a RequestFeedback=false deliverable;
	//    only the RequestFeedback=true artifact parks the session, and ApprovePlan=true switches PLAN -> CODE!
	_, err = eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid,
		Text: strings.Join([]string{
			"propose-artifact Implementation Plan|true|# Plan v2\\n\\n1. With rollback verification",
			"propose-artifact Notes|false|# Notes\\n\\nSupplementary walkthrough",
		}, "\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	p3 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)
	req3ID := p3.Session.PendingRequestId
	appRes, err := eng.RespondRuntimeRequest(ctx, owner, &sessionv1.RespondRuntimeRequestRequest{
		SessionId:   sid,
		RequestId:   req3ID,
		ApprovePlan: true,
	})
	if err != nil {
		t.Fatalf("RespondRuntimeRequest(approve): %v", err)
	}
	if appRes.Session.InteractionMode != sessionv1.InteractionMode_INTERACTION_MODE_CODE {
		t.Fatalf("expected RespondRuntimeRequest response Session to reflect CODE mode, got %v", appRes.Session.InteractionMode)
	}
	p4 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if p4.Session.InteractionMode != sessionv1.InteractionMode_INTERACTION_MODE_CODE {
		t.Fatalf("expected session in CODE mode, got %v", p4.Session.InteractionMode)
	}
	if len(p4.Runs) != 4 || p4.Runs[3].Prompt != "Plan approved. Proceed with implementation in Code mode." || p4.Runs[3].InteractionMode != sessionv1.InteractionMode_INTERACTION_MODE_CODE {
		t.Fatalf("unexpected Run 4 continuation after plan approval: %+v", p4.Runs)
	}

	// 4. Superseding: when parked on a post-turn RESUME_TURN proposal,
	//    sending a normal message in the composer dismisses the pending request and runs immediately!
	_, err = eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid,
		Text:      "propose-artifact Learning Proposal|true|# Learnings\\n\\nPersist rule X",
	})
	if err != nil {
		t.Fatal(err)
	}
	p5 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)
	req5ID := p5.Session.PendingRequestId
	_, err = eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid,
		Text:      "say superseded_cleanly",
	})
	if err != nil {
		t.Fatalf("DispatchMessage while parked on RESUME_TURN request: %v", err)
	}
	p6 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if p6.Session.PendingRequestId != "" || len(p6.Runs) != 6 {
		t.Fatalf("expected PendingRequestId cleared and Run 6 completed, pending=%q runs=%d", p6.Session.PendingRequestId, len(p6.Runs))
	}
	var req5After *sessionv1.RuntimeRequest
	for _, r := range p6.Requests {
		if r.RequestId == req5ID {
			req5After = r
		}
	}
	if req5After == nil || req5After.Status != sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_DISMISSED {
		t.Fatalf("expected superseded request %s to be DISMISSED, got %+v", req5ID, req5After)
	}

	// 5. Switching model while parked on a post-turn RESUME_TURN plan review keeps the
	//    plan review pending, and approving runs the continuation on the newly selected model.
	_, err = eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId:       sid,
		InteractionMode: sessionv1.InteractionMode_INTERACTION_MODE_PLAN,
		Text:            "propose-artifact Implementation Plan v3|true|# Plan v3\\n\\nSwitch model before approve",
	})
	if err != nil {
		t.Fatal(err)
	}
	p7 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)
	req7ID := p7.Session.PendingRequestId
	upd, err := eng.UpdateSession(ctx, owner, &sessionv1.UpdateSessionRequest{
		SessionId:      sid,
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: "scripted-fast"},
	})
	if err != nil {
		t.Fatalf("UpdateSession(model switch during PLAN_REVIEW): %v", err)
	}
	if upd.Session.PendingRequestId != req7ID || upd.Session.ModelSelection.GetModel() != "scripted-fast" {
		t.Fatalf("expected pending plan review preserved and model updated, got pending=%q model=%q", upd.Session.PendingRequestId, upd.Session.ModelSelection.GetModel())
	}
	_, err = eng.RespondRuntimeRequest(ctx, owner, &sessionv1.RespondRuntimeRequestRequest{
		SessionId:   sid,
		RequestId:   req7ID,
		ApprovePlan: true,
	})
	if err != nil {
		t.Fatalf("RespondRuntimeRequest(approve after model switch): %v", err)
	}
	p8 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if len(p8.Runs) != 8 || p8.Runs[7].ModelSelection.GetModel() != "scripted-fast" {
		t.Fatalf("expected Run 8 continuation to use switched model scripted-fast, got runs=%+v", p8.Runs)
	}
}

func TestCrossProviderHandoffUTF8MultibyteQACommandAndStateReset(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), 5*time.Minute)
	defer eng.Close()

	repo := initGitProject(t)
	_ = eng.SyncWorkspace("repo", repo, "main", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil)
	owner := OwnerPrincipal("dev_owner", "Owner")

	// Upload a blob attachment on Turn 1 so we verify attachment path preservation in handoff.
	blobRes, err := eng.Store().PutBlob("mockup.png", "image/png", []byte("PNGDATA"))
	if err != nil {
		t.Fatal(err)
	}
	// Long multibyte Chinese prompt (> 2500 UTF-8 bytes) + question + failing command + long Chinese reply (> 3000 bytes).
	longZhPrompt := strings.Repeat("请检查跨模型切换时的多字节中文字符截断边界是否安全。", 40) // > 3000 bytes
	longZhReply := strings.Repeat("已完成第一阶段架构梳理，所有编码边界均需保持合法。", 45)   // > 3200 bytes

	launched, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:      "repo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: "scripted-fast"},
		Attachments:    []*sessionv1.AttachmentRef{blobRes},
		InitialPrompt: strings.Join([]string{
			"ask Runtime|Which target runtime?|Go,Rust",
			"say " + longZhReply + " " + longZhPrompt,
		}, "\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := launched.Session.SessionId

	// Answer the LIVE_RPC question during Turn 1:
	waiting := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)
	_, err = eng.RespondRuntimeRequest(ctx, owner, &sessionv1.RespondRuntimeRequestRequest{
		SessionId: sid,
		RequestId: waiting.Session.PendingRequestId,
		Answers: map[string]*sessionv1.QuestionAnswer{
			"q1": {SelectedOptions: []string{"Go"}},
		},
	})
	if err != nil {
		t.Fatalf("RespondRuntimeRequest: %v", err)
	}

	p1 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if p1.Session.GetContextUsage().GetContextUsedTokens() == 0 {
		t.Fatalf("expected non-zero ContextUsage after Turn 1")
	}

	// Run a failing owner shell shortcut (!...) so a failed COMMAND_EXECUTION with error output is in history:
	_, err = eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid,
		Text:      "!echo 'undefined symbol foo_bar in module_x.go:42'; exit 1", // the same in sh and PowerShell
	})
	if err != nil {
		t.Fatalf("DispatchMessage failing shell: %v", err)
	}
	// Longer than waitForSessionStatus's 8s: a cold powershell.exe and the turn's checkpoints take
	// seconds on a Windows runner.
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(15 * time.Millisecond) {
		if p, _ := eng.GetSession(ctx, owner, sid); p.GetSession().GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_IDLE {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the shell shortcut's turn did not end")
		}
	}

	// UpdateSession to alt-agent WITHOUT specifying Model: clears stale Model & ContextUsage!
	upd, err := eng.UpdateSession(ctx, owner, &sessionv1.UpdateSessionRequest{
		SessionId:      sid,
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "alt-agent"},
	})
	if err != nil {
		t.Fatalf("UpdateSession cross-provider: %v", err)
	}
	if upd.Session.Agent != "alt-agent" || upd.Session.Model != "" {
		t.Fatalf("expected Agent=alt-agent and cleared Model, got agent=%q model=%q", upd.Session.Agent, upd.Session.Model)
	}
	if upd.Session.ContextUsage != nil {
		t.Fatalf("expected ContextUsage cleared on cross-provider switch, got %+v", upd.Session.ContextUsage)
	}

	// Turn 3 on alt-agent: must build valid UTF-8 handoff, persist ProviderSessionId on Run 3, and persist HANDOFF item!
	_, err = eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId:      sid,
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "alt-agent", Model: "alt-1"},
		Text:           "inspect",
	})
	if err != nil {
		t.Fatalf("DispatchMessage cross-provider: %v", err)
	}
	p2 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	lastRun := p2.Runs[len(p2.Runs)-1]
	if lastRun.ProviderSessionId == "" || lastRun.HandoffSummary == "" {
		t.Fatalf("expected final Run to persist ProviderSessionId and HandoffSummary, got %+v", lastRun)
	}
	var handoffItem *sessionv1.TurnItem
	for _, it := range p2.Items {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_HANDOFF {
			handoffItem = it
		}
	}
	if handoffItem == nil {
		t.Fatalf("expected persisted TURN_ITEM_KIND_HANDOFF item on UTF-8 multibyte history")
	}
	for _, want := range []string{
		"mockup.png",
		"[Q&A]: Which target runtime? -> Go",
		"undefined symbol foo_bar",
		"...[truncated]...",
	} {
		if !strings.Contains(handoffItem.Text, want) {
			t.Fatalf("handoff summary missing %q:\n%s", want, handoffItem.Text)
		}
	}
}

func TestDaemonRestartActiveTurnAndHeldQueueRecovery(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	eng1, _, _ := openTestEngine(t, dataDir, time.Minute)
	owner := OwnerPrincipal("dev_owner", "Owner")

	waitForTurnAssistant := func(sid, want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			gp, _ := eng1.GetSession(ctx, owner, sid)
			for _, it := range gp.GetItems() {
				if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE && strings.Contains(it.Text, want) {
					return
				}
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q in %s", want, sid)
	}

	// 1. Session A: active RUNNING turn with NO queued follow-ups.
	sA, err := eng1.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		InitialPrompt: "say before_crash_a\nhang",
	})
	if err != nil {
		t.Fatal(err)
	}
	sidA := sA.Session.SessionId
	waitForTurnAssistant(sidA, "before_crash_a")

	// 2. Session B (exact screenshot scenario): active RUNNING turn + steered message + 1 QUEUED follow-up.
	sB, err := eng1.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		InitialPrompt: "say before_crash_b\nhang",
	})
	if err != nil {
		t.Fatal(err)
	}
	sidB := sB.Session.SessionId
	waitForTurnAssistant(sidB, "before_crash_b")

	if _, err := eng1.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sidB,
		Text:      "say steered_into_active",
		Intent:    sessionv1.DispatchIntent_DISPATCH_INTENT_STEER,
	}); err != nil {
		t.Fatalf("steer into B: %v", err)
	}
	qB, err := eng1.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sidB,
		Text:      "say queued_after_crash",
		Intent:    sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE,
	})
	if err != nil {
		t.Fatalf("queue behind B: %v", err)
	}

	// 3. Session C: already IDLE with TitleGenerating=true and no crashed turn (must NOT mark CRASHED or hold queue).
	sC, err := eng1.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		InitialPrompt: "say done_c",
	})
	if err != nil {
		t.Fatal(err)
	}
	sidC := sC.Session.SessionId
	waitForSessionStatus(t, eng1, owner, sidC, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	_, _ = eng1.st.Mutate(func(tx *store.Tx) error {
		sc, err := tx.GetSession(sidC)
		if err != nil {
			return err
		}
		sc.TitleGenerating = true
		return tx.PutSession(sc)
	})

	// Simulate abrupt daemon restart while A and B are active!
	_ = eng1.Close()

	var noticedRecovered []string
	drv := scripted.NewDriver()
	eng2, err := Open(Config{
		DataDir:         dataDir,
		MachineID:       "m_test",
		Drivers:         map[string]runtime.Driver{"scripted": drv},
		IncludeScripted: true,
		IdleTTL:         time.Minute,
		OnNotice: func(sess *sessionv1.Session, ev *sessionv1.SessionEvent) {
			if ev.Type == "session.recovered" && sess.Status == sessionv1.SessionStatus_SESSION_STATUS_CRASHED {
				noticedRecovered = append(noticedRecovered, sess.SessionId)
			}
		},
	})
	if err != nil {
		t.Fatalf("Reopen engine: %v", err)
	}
	defer eng2.Close()

	if len(noticedRecovered) != 2 {
		t.Fatalf("expected OnNotice(session.recovered) for both crashed active sessions, got %v", noticedRecovered)
	}

	// Verify Session A: CRASHED with AGENT_CRASHED failure ("hermeshd restarted while turn was active"), NOT silent IDLE!
	projA, err := eng2.GetSession(ctx, owner, sidA)
	if err != nil {
		t.Fatal(err)
	}
	if projA.Session.Status != sessionv1.SessionStatus_SESSION_STATUS_CRASHED {
		t.Fatalf("Session A: expected CRASHED, got %v", projA.Session.Status)
	}
	lfA := projA.Session.GetProgress().GetLastFailure()
	if lfA == nil || lfA.Kind != sessionv1.FailureKind_FAILURE_KIND_AGENT_CRASHED || !lfA.Retryable || !strings.Contains(lfA.Message, "hermeshd restarted") {
		t.Fatalf("Session A: expected retryable AGENT_CRASHED failure with restart message, got %+v", lfA)
	}
	if len(projA.Runs) != 1 || projA.Runs[0].Status != sessionv1.RunStatus_RUN_STATUS_FAILED || projA.Runs[0].ErrorCode != "daemon_restarted" {
		t.Fatalf("Session A: expected Run 1 FAILED with daemon_restarted, got %+v", projA.Runs)
	}

	// Verify Session B: CRASHED + QueueHeld=true + QueuedRunCount=1 + LastFailure set, and ERROR item recorded on Run 1!
	projB, err := eng2.GetSession(ctx, owner, sidB)
	if err != nil {
		t.Fatal(err)
	}
	if projB.Session.Status != sessionv1.SessionStatus_SESSION_STATUS_CRASHED || !projB.Session.QueueHeld || projB.Session.QueuedRunCount != 1 {
		t.Fatalf("Session B: expected CRASHED with held queue (count=1), got status=%v held=%v count=%d",
			projB.Session.Status, projB.Session.QueueHeld, projB.Session.QueuedRunCount)
	}
	lfB := projB.Session.GetProgress().GetLastFailure()
	if lfB == nil || lfB.Kind != sessionv1.FailureKind_FAILURE_KIND_AGENT_CRASHED || !strings.Contains(lfB.Message, "hermeshd restarted") {
		t.Fatalf("Session B: expected AGENT_CRASHED LastFailure, got %+v", lfB)
	}
	var hasErrItem bool
	for _, it := range projB.Items {
		if it.RunId == sB.Session.ActiveRunId && it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_ERROR && strings.Contains(it.Text, "hermeshd restarted") {
			hasErrItem = true
		}
	}
	if !hasErrItem {
		t.Fatalf("Session B: expected persisted ERROR TurnItem on crashed run, items=%+v", projB.Items)
	}

	// Verify Session C: TitleGenerating cleared without marking CRASHED or holding queue!
	projC, err := eng2.GetSession(ctx, owner, sidC)
	if err != nil {
		t.Fatal(err)
	}
	if projC.Session.Status != sessionv1.SessionStatus_SESSION_STATUS_IDLE || projC.Session.TitleGenerating || projC.Session.QueueHeld {
		t.Fatalf("Session C: expected clean IDLE, got status=%v titleGen=%v held=%v",
			projC.Session.Status, projC.Session.TitleGenerating, projC.Session.QueueHeld)
	}

	// Resuming Session B's held queue clears CRASHED/LastFailure/QueueHeld and runs the queued turn to IDLE!
	if _, err := eng2.ManageQueue(ctx, owner, &sessionv1.ManageQueueRequest{
		SessionId: sidB,
		Operation: sessionv1.QueueOperation_QUEUE_OPERATION_PROMOTE_TO_STEER,
		RunId:     qB.Run.RunId,
	}); err != nil {
		t.Fatalf("Resume Session B held queue: %v", err)
	}
	resumedB := waitForSessionStatus(t, eng2, owner, sidB, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	if resumedB.Session.QueueHeld || resumedB.Session.QueuedRunCount != 0 || resumedB.Session.GetProgress().GetLastFailure() != nil {
		t.Fatalf("Session B after resume: held=%v count=%d failure=%+v",
			resumedB.Session.QueueHeld, resumedB.Session.QueuedRunCount, resumedB.Session.GetProgress().GetLastFailure())
	}

	// Also verify withdrawing the last queued run on a held queue clears QueueHeld=false!
	if _, err := eng2.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sidA,
		Text:      "hang",
	}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng2, owner, sidA, sessionv1.SessionStatus_SESSION_STATUS_RUNNING)
	qA, err := eng2.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sidA,
		Text:      "say withdraw_me",
		Intent:    sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng2.InterruptSession(ctx, owner, &sessionv1.InterruptSessionRequest{
		SessionId: sidA,
		Force:     true,
		HoldQueue: true,
	}); err != nil {
		t.Fatal(err)
	}
	heldA := waitForSessionStatus(t, eng2, owner, sidA, sessionv1.SessionStatus_SESSION_STATUS_QUEUED)
	if !heldA.Session.QueueHeld {
		t.Fatal("expected QueueHeld=true after InterruptSession(HoldQueue=true)")
	}
	afterCancel, err := eng2.ManageQueue(ctx, owner, &sessionv1.ManageQueueRequest{
		SessionId: sidA,
		Operation: sessionv1.QueueOperation_QUEUE_OPERATION_CANCEL,
		RunId:     qA.Run.RunId,
	})
	if err != nil {
		t.Fatalf("Cancel last queued run: %v", err)
	}
	if afterCancel.Session.QueueHeld || afterCancel.Session.Status != sessionv1.SessionStatus_SESSION_STATUS_IDLE {
		t.Fatalf("expected QueueHeld=false and Status=IDLE after cancelling last queued run, got held=%v status=%v",
			afterCancel.Session.QueueHeld, afterCancel.Session.Status)
	}
}

func TestModelSwitchRecordedBetweenTurnsWithDebounceAndOrdering(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()
	repo := initGitProject(t)
	_ = eng.SyncWorkspace("repo", repo, "main", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil)
	owner := OwnerPrincipal("dev_owner", "Owner")

	// Turn 1 starts on scripted-fast.
	started, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:      "repo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: "scripted-fast"},
		InitialPrompt:  "say turn1",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := started.Session.SessionId
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	// 1. Multi-click idle UpdateSession (fast -> mini -> pro): must coalesce into ONE MODEL_SWITCH (fast -> pro)
	// placed strictly BEFORE Turn 2's USER_MESSAGE!
	for _, m := range []string{"scripted-mini", "scripted-pro"} {
		if _, err := eng.UpdateSession(ctx, owner, &sessionv1.UpdateSessionRequest{
			SessionId:      sid,
			ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: m},
		}); err != nil {
			t.Fatal(err)
		}
	}
	r2, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid,
		Text:      "say turn2",
	})
	if err != nil {
		t.Fatal(err)
	}
	p2 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	var switches []*sessionv1.TurnItem
	var turn1ReplySeq, turn2UserSeq uint64
	for _, it := range p2.Items {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE && it.RunId == started.InitialRun.RunId {
			turn1ReplySeq = it.Seq
		}
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE && it.RunId == r2.Run.RunId {
			turn2UserSeq = it.Seq
		}
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_MODEL_SWITCH || it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_HANDOFF {
			switches = append(switches, it)
		}
	}
	if len(switches) != 1 {
		t.Fatalf("expected 1 coalesced MODEL_SWITCH item after idle multi-click, got %d: %+v", len(switches), switches)
	}
	sw1 := switches[0]
	if sw1.GetFromSelection().GetModel() != "scripted-fast" || sw1.GetToSelection().GetModel() != "scripted-pro" {
		t.Fatalf("unexpected switch models: from=%+v to=%+v", sw1.GetFromSelection(), sw1.GetToSelection())
	}
	if !(sw1.Seq > turn1ReplySeq && sw1.Seq < turn2UserSeq) {
		t.Fatalf("expected switch item strictly between turn1 reply (%d) and turn2 user (%d), got seq=%d", turn1ReplySeq, turn2UserSeq, sw1.Seq)
	}

	// 2. Switching away and BACK to scripted-pro + changing reasoning effort only: must record ZERO new switches!
	_, _ = eng.UpdateSession(ctx, owner, &sessionv1.UpdateSessionRequest{
		SessionId:      sid,
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: "scripted-fast"},
	})
	_, _ = eng.UpdateSession(ctx, owner, &sessionv1.UpdateSessionRequest{
		SessionId: sid,
		ModelSelection: &sessionv1.ModelSelection{
			InstanceId: "scripted",
			Model:      "scripted-pro",
			Options: map[string]*sessionv1.OptionValue{
				"reasoningEffort": {Kind: &sessionv1.OptionValue_StringValue{StringValue: "high"}},
			},
		},
	})
	_, err = eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid,
		Text:      "say turn3",
	})
	if err != nil {
		t.Fatal(err)
	}
	p3 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	swCount := 0
	for _, it := range p3.Items {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_MODEL_SWITCH || it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_HANDOFF {
			swCount++
		}
	}
	if swCount != 1 {
		t.Fatalf("switching back to same model or changing effort only must not add switch items, got %d", swCount)
	}

	// 3. Cold SpawnAndResume after idle reap with a new model: must still record MODEL_SWITCH before Turn 4 user message!
	eng.Supervisor().ReapIdle(time.Now().Add(5 * time.Minute))
	r4, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId:      sid,
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: "scripted-fast"},
		Text:           "say turn4",
	})
	if err != nil {
		t.Fatal(err)
	}
	p4 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	// 4. Cross-provider handoff (scripted-fast -> alt-agent/alt-1): upgrades sw_<runID> in place to HANDOFF before Turn 5 user message!
	r5, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId:      sid,
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "alt-agent", Model: "alt-1"},
		Text:           "say turn5",
	})
	if err != nil {
		t.Fatal(err)
	}
	p5 := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	var sw4, u4, sw5, u5 *sessionv1.TurnItem
	totalSwitches := 0
	for _, it := range p4.Items {
		if it.RunId == r4.Run.RunId && it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_MODEL_SWITCH {
			sw4 = it
		}
		if it.RunId == r4.Run.RunId && it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE {
			u4 = it
		}
	}
	for _, it := range p5.Items {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_MODEL_SWITCH || it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_HANDOFF {
			totalSwitches++
		}
		if it.RunId == r5.Run.RunId && it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_HANDOFF {
			sw5 = it
		}
		if it.RunId == r5.Run.RunId && it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE {
			u5 = it
		}
	}
	if sw4 == nil || u4 == nil || sw4.Seq >= u4.Seq || sw4.GetFromSelection().GetModel() != "scripted-pro" || sw4.GetToSelection().GetModel() != "scripted-fast" {
		t.Fatalf("cold SpawnAndResume switch malformed: sw4=%+v u4=%+v", sw4, u4)
	}
	if sw5 == nil || u5 == nil || sw5.Seq >= u5.Seq || sw5.GetFromSelection().GetInstanceId() != "scripted" || sw5.GetToSelection().GetInstanceId() != "alt-agent" || sw5.Text == "" {
		t.Fatalf("cross-provider handoff switch malformed: sw5=%+v u5=%+v", sw5, u5)
	}
	if totalSwitches != 3 {
		t.Fatalf("expected exactly 3 total switch/handoff items across 5 turns, got %d", totalSwitches)
	}
}
