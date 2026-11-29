package kernel_test

import (
	"context"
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
	"github.com/hermeshai/hermesh/internal/kernel"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
)

func initTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "init")
	return dir
}

func waitForSessionPred(t *testing.T, eng *kernel.Engine, p *kernel.Principal, sessionID string, pred func(*sessionv1.Session) bool) *sessionv1.Session {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		proj, err := eng.GetSession(context.Background(), p, sessionID)
		if err == nil && pred(proj.GetSession()) {
			return proj.GetSession()
		}
		time.Sleep(15 * time.Millisecond)
	}
	proj, _ := eng.GetSession(context.Background(), p, sessionID)
	t.Fatalf("timed out waiting for session %s; current=%+v", sessionID, proj.GetSession())
	return nil
}

func TestTitleGenerationCrossLocaleAndShortCircuit(t *testing.T) {
	var calls atomic.Int32
	var lastPrompt atomic.Value
	drv := scripted.NewDriver()
	drv.TitleFunc = func(_ context.Context, req runtime.TitleGenRequest) (runtime.TitleGenResult, error) {
		calls.Add(1)
		lastPrompt.Store(req.Prompt)
		if strings.Contains(req.Prompt, "Target locale: zh-CN") {
			return runtime.TitleGenResult{Title: "修复 WebSocket 重连竞态", Provisional: false}, nil
		}
		if strings.Contains(req.Prompt, "Target locale: en") {
			return runtime.TitleGenResult{Title: "Fix Tray Icon Flicker", Provisional: false}, nil
		}
		return runtime.TitleGenResult{Title: "Generic Title", Provisional: false}, nil
	}

	repo := initTestRepo(t)
	eng, err := kernel.Open(kernel.Config{
		DataDir:         t.TempDir(),
		Drivers:         map[string]runtime.Driver{"scripted": drv},
		IncludeScripted: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	if err := eng.SyncWorkspace("demo", repo, "main", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil); err != nil {
		t.Fatal(err)
	}
	owner := kernel.OwnerPrincipal("owner", "Owner")

	// Case 1: Clean Chinese prompt on zh-CN client -> 0ms short-circuit, zero model calls!
	s1, err := eng.StartSession(context.Background(), owner, &sessionv1.StartSessionRequest{
		CommandId:      "cmd_sc_zh",
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted"},
		InitialPrompt:  "修复登录页按钮错位",
		Locale:         "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}
	if s1.Session.Title != "修复登录页按钮错位" || s1.Session.TitleGenerating || s1.Session.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL {
		t.Fatalf("expected immediate final short-circuit title, got %+v", s1.Session)
	}
	if calls.Load() != 0 {
		t.Fatalf("expected 0 title generator calls on short-circuit, got %d", calls.Load())
	}

	// Case 2: English prompt on zh-CN client -> MUST run Pass 1 and produce Chinese title!
	s2, err := eng.StartSession(context.Background(), owner, &sessionv1.StartSessionRequest{
		CommandId:      "cmd_en_to_zh",
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted"},
		InitialPrompt:  "Fix WebSocket reconnect race",
		Locale:         "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}
	got2 := waitForSessionPred(t, eng, owner, s2.Session.SessionId, func(s *sessionv1.Session) bool {
		return !s.TitleGenerating && s.Title == "修复 WebSocket 重连竞态"
	})
	if got2.TitleLocale != "zh-CN" || got2.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL {
		t.Fatalf("unexpected session state: %+v", got2)
	}
	// Nearby active titles must include s1's title for disambiguation!
	if p, _ := lastPrompt.Load().(string); !strings.Contains(p, "修复登录页按钮错位") {
		t.Fatalf("expected nearby active title in prompt, got:\n%s", p)
	}

	// Case 3: Chinese prompt on English (en) client -> MUST run Pass 1 and produce English title!
	s3, err := eng.StartSession(context.Background(), owner, &sessionv1.StartSessionRequest{
		CommandId:      "cmd_zh_to_en",
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted"},
		InitialPrompt:  "修复托盘图标闪烁",
		Locale:         "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForSessionPred(t, eng, owner, s3.Session.SessionId, func(s *sessionv1.Session) bool {
		return !s.TitleGenerating && s.Title == "Fix Tray Icon Flicker"
	})

	// Case 4: Switching client language to zh-CN and clicking Regenerate Title switches title language!
	_, err = eng.UpdateSession(context.Background(), owner, &sessionv1.UpdateSessionRequest{
		CommandId:       "cmd_regen_zh",
		SessionId:       s3.Session.SessionId,
		RegenerateTitle: true,
		Locale:          "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}
	gotRegen := waitForSessionPred(t, eng, owner, s3.Session.SessionId, func(s *sessionv1.Session) bool {
		return !s.TitleGenerating && s.Title == "修复 WebSocket 重连竞态"
	})
	if gotRegen.TitleLocale != "zh-CN" {
		t.Fatalf("expected TitleLocale=zh-CN after regenerate, got %q", gotRegen.TitleLocale)
	}
}

func TestTwoPassProvisionalRefinementBeforeNoticeAndManualRenameGuard(t *testing.T) {
	var mu sync.Mutex
	var refinePrompts []string
	var completedNoticeTitle string
	slowCh := make(chan struct{})

	drv := scripted.NewDriver()
	drv.TitleFunc = func(ctx context.Context, req runtime.TitleGenRequest) (runtime.TitleGenResult, error) {
		if strings.Contains(req.Prompt, "WAIT_FOR_RENAME_RACE") {
			select {
			case <-slowCh:
				return runtime.TitleGenResult{Title: "Should Be Discarded", Provisional: false}, nil
			case <-ctx.Done():
				return runtime.TitleGenResult{}, ctx.Err()
			}
		}
		if strings.Contains(req.Prompt, "Mode: initial") {
			return runtime.TitleGenResult{Title: "排查挂掉的单测", Provisional: true}, nil
		}
		mu.Lock()
		refinePrompts = append(refinePrompts, req.Prompt)
		mu.Unlock()
		return runtime.TitleGenResult{Title: "修复 reconnect_test.go 重连单测", Provisional: false}, nil
	}

	repo := initTestRepo(t)
	eng, err := kernel.Open(kernel.Config{
		DataDir:         t.TempDir(),
		Drivers:         map[string]runtime.Driver{"scripted": drv},
		IncludeScripted: true,
		OnNotice: func(sess *sessionv1.Session, ev *sessionv1.SessionEvent) {
			if ev.Type == "run.completed" {
				mu.Lock()
				completedNoticeTitle = sess.Title
				mu.Unlock()
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	if err := eng.SyncWorkspace("demo", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}
	owner := kernel.OwnerPrincipal("owner", "Owner")

	// Start a session with a vague prompt ("修一下这个单测") that edits a file during Turn 1!
	started, err := eng.StartSession(context.Background(), owner, &sessionv1.StartSessionRequest{
		CommandId:      "cmd_twopass",
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted"},
		RuntimeMode:    identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		Workspace:      &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE},
		InitialPrompt:  "say Investigating修一下这个单测\nwrite reconnect_test.go|package main\n\nsay Root cause was WebSocket backoff",
		Locale:         "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Wait for Turn 1 to finish and verify Pass 2 refined the provisional title using touched files
	// BEFORE OnNotice("run.completed") fired!
	finalSess := waitForSessionPred(t, eng, owner, started.Session.SessionId, func(s *sessionv1.Session) bool {
		return s.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE && !s.TitleGenerating
	})
	if finalSess.Title != "修复 reconnect_test.go 重连单测" || finalSess.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL {
		t.Fatalf("expected Pass 2 refined title, got %+v", finalSess)
	}
	mu.Lock()
	noticeTitle := completedNoticeTitle
	prompts := append([]string(nil), refinePrompts...)
	mu.Unlock()
	if noticeTitle != "修复 reconnect_test.go 重连单测" {
		t.Fatalf("expected run.completed notice to carry Pass 2 refined title, got %q", noticeTitle)
	}
	if len(prompts) != 1 || !strings.Contains(prompts[0], "reconnect_test.go") {
		t.Fatalf("expected Pass 2 prompt to include touched file reconnect_test.go, got: %v", prompts)
	}

	// Verify manual rename while Pass 1 is in flight is NEVER overwritten!
	raceSess, err := eng.StartSession(context.Background(), owner, &sessionv1.StartSessionRequest{
		CommandId:      "cmd_race",
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted"},
		InitialPrompt:  "WAIT_FOR_RENAME_RACE some long ambiguous description that triggers async gen",
		Locale:         "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = eng.UpdateSession(context.Background(), owner, &sessionv1.UpdateSessionRequest{
		CommandId: "cmd_manual_rename",
		SessionId: raceSess.Session.SessionId,
		Title:     "My Custom Locked Title",
	})
	if err != nil {
		t.Fatal(err)
	}
	close(slowCh)
	time.Sleep(50 * time.Millisecond)
	locked := waitForSessionPred(t, eng, owner, raceSess.Session.SessionId, func(s *sessionv1.Session) bool {
		return !s.TitleGenerating
	})
	if locked.Title != "My Custom Locked Title" || !locked.TitleRenamed || locked.TitleState != sessionv1.TitleState_TITLE_STATE_LOCKED {
		t.Fatalf("manual rename was clobbered: %+v", locked)
	}

	// Verify ForkSession gets localized seed and auto-generates a distinct title on first post-fork message!
	forkRes, err := eng.ForkSession(context.Background(), owner, &sessionv1.ForkSessionRequest{
		CommandId:       "cmd_fork_zh",
		SourceSessionId: started.Session.SessionId,
		Locale:          "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(forkRes.Session.Title, "（分支）") || forkRes.Session.TitleRenamed {
		t.Fatalf("expected localized unlocked fork seed, got %+v", forkRes.Session)
	}
	_, err = eng.DispatchMessage(context.Background(), owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd_fork_msg1",
		SessionId: forkRes.Session.SessionId,
		Text:      "改用指数退避策略",
		Locale:    "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}
	forkAfter := waitForSessionPred(t, eng, owner, forkRes.Session.SessionId, func(s *sessionv1.Session) bool {
		return !s.TitleGenerating && s.TitleState != sessionv1.TitleState_TITLE_STATE_SEED
	})
	if strings.HasSuffix(forkAfter.Title, "（分支）") {
		t.Fatalf("expected fork seed to be replaced after first post-fork message, got %q", forkAfter.Title)
	}
}

func TestHerForeignAgentTitleTranslatedToClientLocale(t *testing.T) {
	var calls atomic.Int32
	drv := scripted.NewDriver()
	drv.EnableTitleGen = true
	drv.TitleFunc = func(ctx context.Context, req runtime.TitleGenRequest) (runtime.TitleGenResult, error) {
		calls.Add(1)
		return runtime.FakeGenerateTitle(req), nil
	}

	repo := initTestRepo(t)
	eng, err := kernel.Open(kernel.Config{
		DataDir:         t.TempDir(),
		Drivers:         map[string]runtime.Driver{"scripted": drv},
		IncludeScripted: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	if err := eng.SyncWorkspace("demo", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}

	her := kernel.GrantPrincipal(&identityv1.Grant{
		GrantId:        "g_her",
		ClientId:       "c_her",
		HerMachineId:   "m_local",
		ProjectIds:     []string{"*"},
		Agents:         []string{"*"},
		TaskVisibility: identityv1.TaskVisibility_TASK_VISIBILITY_ALL,
	})

	// 1. Her passes an English title while client UI locale is zh-CN -> translated in Pass 1!
	foreign, err := eng.StartSession(context.Background(), her, &sessionv1.StartSessionRequest{
		CommandId:      "cmd_her_foreign",
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted"},
		Title:          "Fix nil pointer panic",
		InitialPrompt:  "say Fix nil pointer panic in auth_handler.go",
		Locale:         "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}
	settled := waitForSessionPred(t, eng, her, foreign.Session.SessionId, func(s *sessionv1.Session) bool {
		return !s.TitleGenerating
	})
	if settled.Title != "修复 auth_handler.go 问题" || settled.TitleLocale != "zh-CN" {
		t.Fatalf("expected Her foreign title translated to zh-CN, got %+v", settled)
	}

	// 2. Her passes a title already matching zh-CN -> locked immediately with 0 extra LLM calls!
	beforeCalls := calls.Load()
	matching, err := eng.StartSession(context.Background(), her, &sessionv1.StartSessionRequest{
		CommandId:      "cmd_her_matching",
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted"},
		Title:          "修复登录鉴权崩溃",
		InitialPrompt:  "say Fix auth crash",
		Locale:         "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}
	if matching.Session.Title != "修复登录鉴权崩溃" || matching.Session.TitleState != sessionv1.TitleState_TITLE_STATE_LOCKED || matching.Session.TitleGenerating {
		t.Fatalf("expected matching Her title to stay locked, got %+v", matching.Session)
	}
	if calls.Load() != beforeCalls {
		t.Fatalf("expected 0 extra LLM calls for matching Her title, got %d", calls.Load()-beforeCalls)
	}
}

type mockTitleGen struct {
	enabled bool
	fn      func(ctx context.Context, req runtime.TitleGenRequest) (runtime.TitleGenResult, error)
}

func (m *mockTitleGen) TitleGeneratorEnabled() bool { return m.enabled }
func (m *mockTitleGen) GenerateTitle(ctx context.Context, _ *sessionv1.ProviderInstanceConfig, req runtime.TitleGenRequest) (runtime.TitleGenResult, error) {
	return m.fn(ctx, req)
}

func TestPrimaryHerGeneratorPriorityCurrentCLIFallbackAndTimeoutRecovery(t *testing.T) {
	var (
		herCalls     atomic.Int32
		primaryCalls atomic.Int32
		otherCalls   atomic.Int32
		gotHint      atomic.Value
		gotImgCount  atomic.Int32
	)
	herGen := &mockTitleGen{
		enabled: true,
		fn: func(_ context.Context, _ runtime.TitleGenRequest) (runtime.TitleGenResult, error) {
			herCalls.Add(1)
			return runtime.TitleGenResult{Title: "Her 极速轻量标题", Provisional: false}, nil
		},
	}

	primaryDrv := scripted.NewDriver()
	primaryDrv.EnableTitleGen = true
	primaryDrv.TitleFunc = func(_ context.Context, req runtime.TitleGenRequest) (runtime.TitleGenResult, error) {
		primaryCalls.Add(1)
		gotHint.Store(req.ModelHint)
		gotImgCount.Store(int32(len(req.Images)))
		if strings.Contains(req.Prompt, "Mode: initial") && strings.Contains(req.Prompt, "SIMULATE_INITIAL_TIMEOUT") {
			return runtime.TitleGenResult{}, context.DeadlineExceeded
		}
		return runtime.TitleGenResult{Title: "当前 CLI 小模型标题", Provisional: false}, nil
	}

	otherDrv := scripted.NewDriver()
	otherDrv.EnableTitleGen = true
	otherDrv.TitleFunc = func(_ context.Context, _ runtime.TitleGenRequest) (runtime.TitleGenResult, error) {
		otherCalls.Add(1)
		return runtime.TitleGenResult{Title: "不该被调用的其他 CLI", Provisional: false}, nil
	}

	repo := initTestRepo(t)
	eng, err := kernel.Open(kernel.Config{
		DataDir:               t.TempDir(),
		Drivers:               map[string]runtime.Driver{"scripted": primaryDrv, "othercli": otherDrv},
		IncludeScripted:       true,
		PrimaryTitleGenerator: herGen,
		CachedAgentModels: func(agent string) []runtime.Model {
			if agent == "scripted" {
				return []runtime.Model{
					{ID: "gemini-4-neon-high", Name: "Gemini 4 Neon (High)"},
					{ID: "gemini-3.8-flash-low", Name: "Gemini 3.8 Flash (Low)"},
				}
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	if err := eng.SyncWorkspace("demo", repo, "main", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil); err != nil {
		t.Fatal(err)
	}
	owner := kernel.OwnerPrincipal("owner", "Owner")

	// 1. When Her is enabled, Her handles title generation with 0 CLI calls.
	s1, err := eng.StartSession(context.Background(), owner, &sessionv1.StartSessionRequest{
		CommandId:      "cmd_her_prio",
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted"},
		InitialPrompt:  "say Check why sidebar active sessions reorder rapidly when streaming",
		Locale:         "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}
	got1 := waitForSessionPred(t, eng, owner, s1.Session.SessionId, func(s *sessionv1.Session) bool {
		return !s.TitleGenerating && s.Title == "Her 极速轻量标题"
	})
	if got1.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL || herCalls.Load() != 1 || primaryCalls.Load() != 0 || otherCalls.Load() != 0 {
		t.Fatalf("expected Her only (1,0,0), got (%d,%d,%d) state=%+v", herCalls.Load(), primaryCalls.Load(), otherCalls.Load(), got1)
	}

	// 2. When Her is off/unavailable, fallback uses ONLY the session's own CLI
	// with its cached smallest ModelHint, skips unnecessary image uploads when
	// text is already descriptive, and recovers on Turn 1 completion if Pass 1 times out!
	herGen.enabled = false
	pngData := []byte("\x89PNG\r\n\x1a\nfake")
	att, err := eng.Store().PutBlob("shot.png", "image/png", pngData)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := eng.StartSession(context.Background(), owner, &sessionv1.StartSessionRequest{
		CommandId:      "cmd_cli_timeout_recover",
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted"},
		InitialPrompt:  "sleep 150ms\nsay SIMULATE_INITIAL_TIMEOUT 如果现在进行中有很多个会话你是怎么控制排序的为什么会跳动",
		Attachments:    []*sessionv1.AttachmentRef{att},
		Locale:         "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}
	got2 := waitForSessionPred(t, eng, owner, s2.Session.SessionId, func(s *sessionv1.Session) bool {
		return s.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE && !s.TitleGenerating
	})
	if got2.Title != "当前 CLI 小模型标题" || got2.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL {
		t.Fatalf("expected Turn 1 refine recovery after Pass 1 timeout, got %+v", got2)
	}
	if hint, _ := gotHint.Load().(string); hint != "gemini-3.8-flash-low" {
		t.Fatalf("expected cached smallest ModelHint=gemini-3.8-flash-low, got %q", hint)
	}
	if gotImgCount.Load() != 0 {
		t.Fatalf("expected descriptive text prompt to skip image attachment, got %d images", gotImgCount.Load())
	}
	if otherCalls.Load() != 0 {
		t.Fatalf("expected 0 calls to unrelated CLI driver, got %d", otherCalls.Load())
	}
}

func TestTitleGenDeicticImageAttachmentAndExploratoryTurn2Refine(t *testing.T) {
	var (
		mu             sync.Mutex
		capturedReqs   []runtime.TitleGenRequest
		refineCallCnt  atomic.Int32
		initialCallCnt atomic.Int32
	)
	drv := scripted.NewDriver()
	drv.EnableTitleGen = true
	drv.TitleFunc = func(_ context.Context, req runtime.TitleGenRequest) (runtime.TitleGenResult, error) {
		mu.Lock()
		capturedReqs = append(capturedReqs, req)
		mu.Unlock()
		if strings.Contains(req.Prompt, "Mode: initial") {
			initialCallCnt.Add(1)
			if len(req.Images) > 0 {
				return runtime.TitleGenResult{Title: "桌面端账户卡两行改单行", Provisional: false}, nil
			}
			return runtime.TitleGenResult{Title: "思考中会话能否接收思维链输出", Provisional: false}, nil
		}
		refineCallCnt.Add(1)
		return runtime.TitleGenResult{Title: "桌面iOS思考中可折叠思维链", Provisional: false}, nil
	}

	repo := initTestRepo(t)
	eng, err := kernel.Open(kernel.Config{
		DataDir:         t.TempDir(),
		Drivers:         map[string]runtime.Driver{"scripted": drv},
		IncludeScripted: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	if err := eng.SyncWorkspace("demo", repo, "main", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil); err != nil {
		t.Fatal(err)
	}
	owner := kernel.OwnerPrincipal("owner", "Owner")

	// 1. Deictic screenshot prompt >28 runes MUST include the attached image in Pass 1!
	pngData := []byte("\x89PNG\r\n\x1a\nfake-account-card")
	att, err := eng.Store().PutBlob("account.png", "image/png", pngData)
	if err != nil {
		t.Fatal(err)
	}
	sImg, err := eng.StartSession(context.Background(), owner, &sessionv1.StartSessionRequest{
		CommandId:      "cmd_deictic_img",
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted"},
		InitialPrompt:  "say 优化一下这个区域样式，完全没必要两行，就一行，简约就行，你觉得呢？",
		Attachments:    []*sessionv1.AttachmentRef{att},
		Locale:         "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}
	gotImg := waitForSessionPred(t, eng, owner, sImg.Session.SessionId, func(s *sessionv1.Session) bool {
		return s.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE && !s.TitleGenerating && s.Title == "桌面端账户卡两行改单行"
	})
	if gotImg.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL {
		t.Fatalf("expected FINAL state for image-assisted title, got %+v", gotImg)
	}

	// 2. Exploratory Turn 1 followed by substantive Turn 2 refines once on Turn 2,
	// ignores Turn 3 commit chatter, and filters chatter out of RegenerateTitle!
	sExp, err := eng.StartSession(context.Background(), owner, &sessionv1.StartSessionRequest{
		CommandId:      "cmd_exp_t1",
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted"},
		InitialPrompt:  "say 现在会话在思考中状态时，可以收到思考输出的思维链内容吗？",
		Locale:         "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForSessionPred(t, eng, owner, sExp.Session.SessionId, func(s *sessionv1.Session) bool {
		return s.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE && !s.TitleGenerating && s.Title == "思考中会话能否接收思维链输出"
	})
	if refineCallCnt.Load() != 0 {
		t.Fatalf("expected 0 refine calls after non-provisional Turn 1, got %d", refineCallCnt.Load())
	}

	_, err = eng.DispatchMessage(context.Background(), owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd_exp_t2",
		SessionId: sExp.Session.SessionId,
		Text:      "say 把 FinxWork 的思维链展示抄到桌面和 iOS 端，结束就消失",
		Locale:    "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}
	gotRefined := waitForSessionPred(t, eng, owner, sExp.Session.SessionId, func(s *sessionv1.Session) bool {
		return s.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE && !s.TitleGenerating && s.Title == "桌面iOS思考中可折叠思维链"
	})
	if gotRefined.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL || refineCallCnt.Load() != 1 {
		t.Fatalf("expected one-shot Turn 2 refine, state=%+v refineCalls=%d", gotRefined, refineCallCnt.Load())
	}

	// Turn 3 workflow chatter MUST NOT trigger another refine.
	_, err = eng.DispatchMessage(context.Background(), owner, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd_exp_t3_chatter",
		SessionId: sExp.Session.SessionId,
		Text:      "say 把代码提交推送，合并到远程主干。",
		Locale:    "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForSessionPred(t, eng, owner, sExp.Session.SessionId, func(s *sessionv1.Session) bool {
		return s.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE && !s.TitleGenerating
	})
	if refineCallCnt.Load() != 1 {
		t.Fatalf("expected Turn 3 chatter not to trigger refine, got %d", refineCallCnt.Load())
	}

	// RegenerateTitle must drop the Turn 3 commit chatter and retain substantive Turn 2,
	// omit any stale Previous title, isolate <unrelated_titles> from <input>, and never
	// include UI-container prompt words ("桌面侧边栏" / "手机端会话列表" / "desktop sidebar").
	_, err = eng.UpdateSession(context.Background(), owner, &sessionv1.UpdateSessionRequest{
		CommandId:       "cmd_exp_regen",
		SessionId:       sExp.Session.SessionId,
		RegenerateTitle: true,
		Locale:          "zh-CN",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForSessionPred(t, eng, owner, sExp.Session.SessionId, func(s *sessionv1.Session) bool {
		return !s.TitleGenerating && refineCallCnt.Load() == 2
	})
	mu.Lock()
	lastReq := capturedReqs[len(capturedReqs)-1]
	mu.Unlock()
	if !strings.Contains(lastReq.Prompt, "USER (later): say 把 FinxWork") || strings.Contains(lastReq.Prompt, "USER (later): say 把代码提交推送") {
		t.Fatalf("expected regenerate prompt to keep substantive Turn 2 and skip commit chatter:\n%s", lastReq.Prompt)
	}
	for _, forbidden := range []string{"桌面侧边栏", "手机端会话列表", "desktop sidebar", "mobile list", "Previous title:"} {
		if strings.Contains(lastReq.Prompt, forbidden) {
			t.Fatalf("prompt must not contain contaminating phrase %q:\n%s", forbidden, lastReq.Prompt)
		}
	}
	for _, required := range []string{`"intent":string`, "<unrelated_titles", "<input>\nConversation:", "</input>"} {
		if !strings.Contains(lastReq.Prompt, required) {
			t.Fatalf("prompt missing structural guard %q:\n%s", required, lastReq.Prompt)
		}
	}
}
