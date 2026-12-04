package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1/machinev1connect"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/session/v1/sessionv1connect"
	"github.com/hermeshai/hermesh/internal/herhost/hertest"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// TestInternationalizedSessionTitles verifies end-to-end across real hermeshd,
// Owner LocalAPI, and CLI that:
//  1. Client UI locale governs generated titles even when prompts are in another language.
//  2. Clean short prompts already in the client's UI locale short-circuit at T0.
//  3. Vague prompts refine automatically on Turn 1 completion using touched files.
//  4. Regenerate Title (both RPC and CLI) re-generates in the active client locale
//     and persists across daemon restarts.
func TestInternationalizedSessionTitles(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	w := newOwnerMac(t, []string{"HERMESH_FAKE_PROVIDERS=1", "HERMESH_FAKE_TITLE_GEN=1"}, &localv1.GrantSpec{
		TaskVisibility: identityv1.TaskVisibility_TASK_VISIBILITY_ALL,
	})
	ctx := context.Background()

	waitSettled := func(sessionID string, wantTitle string) *sessionv1.Session {
		t.Helper()
		var got *sessionv1.Session
		eventually(t, 20*time.Second, "session "+sessionID+" titled "+wantTitle, func() bool {
			res, err := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sessionID})
			if err != nil || res.GetProjection().GetSession() == nil {
				return false
			}
			s := res.GetProjection().GetSession()
			got = s
			return s.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE && !s.TitleGenerating && s.Title == wantTitle
		})
		return got
	}

	// 1. English prompt on a zh-CN client -> Chinese title.
	enPromptToZH, err := w.app.sessions.StartSession(ctx, &sessionv1.StartSessionRequest{
		ProjectId:     "demo",
		InitialPrompt: "say Fix WebSocket reconnect bug in ws_client.go",
		Locale:        "zh-CN",
	})
	if err != nil {
		t.Fatalf("start en->zh-CN: %v", err)
	}
	s1 := waitSettled(enPromptToZH.Session.SessionId, "修复 ws_client.go 问题")
	if s1.TitleLocale != "zh-CN" || s1.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL {
		t.Fatalf("unexpected en->zh-CN state: %+v", s1)
	}

	// 2. Chinese prompt on an en client -> English title.
	zhPromptToEN, err := w.app.sessions.StartSession(ctx, &sessionv1.StartSessionRequest{
		ProjectId:     "demo",
		InitialPrompt: "say 排查 payment_gateway.go 里的超时异常",
		Locale:        "en",
	})
	if err != nil {
		t.Fatalf("start zh->en: %v", err)
	}
	s2 := waitSettled(zhPromptToEN.Session.SessionId, "Fix payment_gateway.go issue")
	if s2.TitleLocale != "en" || s2.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL {
		t.Fatalf("unexpected zh->en state: %+v", s2)
	}

	// 2b. English prompt on ja and ko clients -> Japanese and Korean titles.
	enPromptToJA, err := w.app.sessions.StartSession(ctx, &sessionv1.StartSessionRequest{
		ProjectId:     "demo",
		InitialPrompt: "say Fix retry bug in ja_client.go",
		Locale:        "ja",
	})
	if err != nil {
		t.Fatalf("start en->ja: %v", err)
	}
	sJA := waitSettled(enPromptToJA.Session.SessionId, "ja_client.go の修正")
	if sJA.TitleLocale != "ja" || sJA.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL {
		t.Fatalf("unexpected en->ja state: %+v", sJA)
	}

	enPromptToKO, err := w.app.sessions.StartSession(ctx, &sessionv1.StartSessionRequest{
		ProjectId:     "demo",
		InitialPrompt: "say Fix retry bug in ko_client.go",
		Locale:        "ko",
	})
	if err != nil {
		t.Fatalf("start en->ko: %v", err)
	}
	sKO := waitSettled(enPromptToKO.Session.SessionId, "ko_client.go 문제 수정")
	if sKO.TitleLocale != "ko" || sKO.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL {
		t.Fatalf("unexpected en->ko state: %+v", sKO)
	}

	enPromptToDE, err := w.app.sessions.StartSession(ctx, &sessionv1.StartSessionRequest{
		ProjectId:     "demo",
		InitialPrompt: "say Fix retry bug in de_client.go",
		Locale:        "de",
	})
	if err != nil {
		t.Fatalf("start en->de: %v", err)
	}
	sDE := waitSettled(enPromptToDE.Session.SessionId, "Fehler in de_client.go beheben")
	if sDE.TitleLocale != "de" || sDE.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL {
		t.Fatalf("unexpected en->de state: %+v", sDE)
	}

	// 3. Clean short prompt already in zh-CN -> 0ms short-circuit at T0.
	shortRes, err := w.app.sessions.StartSession(ctx, &sessionv1.StartSessionRequest{
		ProjectId:     "demo",
		InitialPrompt: "修复登录按钮样式",
		Locale:        "zh-CN",
	})
	if err != nil {
		t.Fatalf("start short-circuit: %v", err)
	}
	if shortRes.Session.Title != "修复登录按钮样式" || shortRes.Session.TitleGenerating || shortRes.Session.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL {
		t.Fatalf("expected T0 short-circuit, got %+v", shortRes.Session)
	}

	// 4. Two-pass refinement: vague prompt edits token_refresh.go during Turn 1 ->
	// Pass 2 refines the provisional title using Checkpoint.files!
	twoPassRes, err := w.app.sessions.StartSession(ctx, &sessionv1.StartSessionRequest{
		ProjectId:     "demo",
		RuntimeMode:   identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		InitialPrompt: "say 修一下这个报错\nwrite token_refresh.go package auth\nsay done",
		Locale:        "zh-CN",
	})
	if err != nil {
		t.Fatalf("start two-pass: %v", err)
	}
	s4 := waitSettled(twoPassRes.Session.SessionId, "修复 token_refresh.go 问题")
	if s4.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL {
		t.Fatalf("expected Pass 2 FINAL state, got %+v", s4)
	}

	// 5. Exploratory Turn 1 followed by substantive Turn 2 automatically refines
	// the title once using the Turn 2 concrete target (e.g. Q&A -> feature build).
	expRes, err := w.app.sessions.StartSession(ctx, &sessionv1.StartSessionRequest{
		ProjectId:     "demo",
		InitialPrompt: "say 现在思考状态可以收到思维链输出吗？",
		Locale:        "zh-CN",
	})
	if err != nil {
		t.Fatalf("start exploratory turn 1: %v", err)
	}
	waitSettled(expRes.Session.SessionId, "更新项目逻辑")
	if _, err := w.app.sessions.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{
		SessionId: expRes.Session.SessionId,
		Text:      "say 把 thinking_chain.swift 的三行折叠思维链移植到桌面和 iOS",
		Locale:    "zh-CN",
	}); err != nil {
		t.Fatalf("dispatch exploratory turn 2: %v", err)
	}
	sExp := waitSettled(expRes.Session.SessionId, "修复 thinking_chain.swift 问题")
	if sExp.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL {
		t.Fatalf("expected Turn 2 refined FINAL state, got %+v", sExp)
	}

	// 6. CLI `--regenerate-title --locale en` switches the title into English and persists across restart!
	cfgOut := run(t, nil, 30*time.Second, w.bin+"/hermesh", "session", "config", twoPassRes.Session.SessionId, "--socket", w.sock, "--regenerate-title", "--locale", "en", "-o", "json")
	if cfgOut.code != 0 {
		t.Fatalf("cli regenerate-title failed: %+v", cfgOut)
	}
	s5 := waitSettled(twoPassRes.Session.SessionId, "Fix token_refresh.go issue")
	if s5.TitleLocale != "en" || s5.TitleState != sessionv1.TitleState_TITLE_STATE_FINAL {
		t.Fatalf("unexpected regenerated state: %+v", s5)
	}

	w.restartOwner(false)

	var listDoc struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
			Title     string `json:"title"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(w.cli(30*time.Second, "session", "list", "-o", "json").stdout), &listDoc); err != nil {
		t.Fatalf("session list json: %v", err)
	}
	byID := map[string]string{}
	for _, s := range listDoc.Sessions {
		byID[s.SessionID] = s.Title
	}
	for id, want := range map[string]string{
		enPromptToZH.Session.SessionId: "修复 ws_client.go 问题",
		zhPromptToEN.Session.SessionId: "Fix payment_gateway.go issue",
		shortRes.Session.SessionId:     "修复登录按钮样式",
		twoPassRes.Session.SessionId:   "Fix token_refresh.go issue",
		expRes.Session.SessionId:       "修复 thinking_chain.swift 问题",
	} {
		if byID[id] != want {
			t.Fatalf("after restart, session %s title = %q, want %q", id, byID[id], want)
		}
	}
}

// TestHerSmallestModelSessionTitleGeneration verifies end-to-end with the real
// Rust `her` server and `her-mock` that when Her is turned on and has an
// available model, coding sessions on hermeshd generate their titles via Her's
// stateless `models/title` RPC even when the coding CLI itself has no title
// generator enabled.
func TestHerSmallestModelSessionTitleGeneration(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	bin := hertest.Bin(t)
	hertest.Home(t, bin)
	console := t.TempDir()
	_ = os.WriteFile(filepath.Join(console, "index.html"), []byte("<title>Her</title>"), 0o644)

	w := newWorld(t, func(c *machine.Config) {
		c.HerBin, c.HerConsole = bin, console
	})
	alpha := w.machines[0]
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	dev, _ := identity.GenerateKey()
	cert, err := identity.Sign(&identityv1.OwnerDeviceCert{
		OwnerId:         w.ownerID,
		DevicePublicKey: identity.MarshalPublicKey(dev.Public()),
		Label:           "title-e2e-device",
		IssuedAt:        timestamppb.Now(),
	}, w.app.root)
	if err != nil {
		t.Fatal(err)
	}
	creds := func() *identityv1.Credentials {
		return &identityv1.Credentials{RootChain: w.rootChain, Subject: &identityv1.Credentials_DeviceCert{DeviceCert: cert}}
	}
	relayConn, err := (&transport.Dialer{RelayURL: w.relayURL, Role: relayv1.Role_ROLE_OWNER, Key: dev, Credentials: creds, HTTPClient: http.DefaultClient}).Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer relayConn.Close()
	raw, err := relayConn.OpenTunnel(alpha.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	tc, _, err := transport.ClientHandshake(ctx, raw, dev.CryptoSigner(), creds, w.trust, alpha.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	h2, err := transport.NewH2Client(tc)
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()

	const base = "https://machine"
	info := machinev1connect.NewMachineServiceClient(h2, base, transport.ClientNoCompression)
	admin := machinev1connect.NewMachineAdminServiceClient(h2, base, transport.ClientNoCompression)
	sessions := sessionv1connect.NewSessionServiceClient(h2, base, transport.ClientNoCompression)

	signedSetHer, err := identity.Sign(&identityv1.AdminCommand{
		OwnerId:         w.ownerID,
		TargetMachineId: alpha.MachineID(),
		CommandId:       identity.RandomCode(16),
		ExpiresAt:       timestamppb.New(time.Now().Add(5 * time.Minute)),
		Command:         &identityv1.AdminCommand_SetHer{SetHer: &identityv1.SetHer{Enabled: true}},
	}, w.app.root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.ApplyAdminCommand(ctx, &machinev1.ApplyAdminCommandRequest{Command: signedSetHer}); err != nil {
		t.Fatalf("SetHer(true): %v", err)
	}
	eventually(t, 30*time.Second, "her model ready", func() bool {
		res, iErr := info.GetInfo(ctx, &machinev1.GetInfoRequest{})
		return iErr == nil && res.GetStatus().GetHer().GetRunning() && res.GetStatus().GetHer().GetModelReady()
	})

	// Start a coding session on alpha (whose scripted claude/codex drivers have
	// TitleGenerator disabled): title generation MUST route through Her's models/title!
	started, err := sessions.StartSession(ctx, &sessionv1.StartSessionRequest{
		CommandId:      "cmd_e2e_her_title",
		ProjectId:      "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "claude"},
		InitialPrompt:  "say [[mock:say:{\"intent\":\"排查长会话无标题问题\",\"title\":\"Her 极速小模型标题\",\"provisional\":false}]] Investigate why long ongoing sessions stayed untitled",
		Locale:         "zh-CN",
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	eventually(t, 15*time.Second, "session titled by Her smallest model", func() bool {
		res, gErr := sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: started.GetSession().GetSessionId()})
		if gErr != nil || res.GetProjection().GetSession() == nil {
			return false
		}
		s := res.GetProjection().GetSession()
		return !s.TitleGenerating && s.Title == "Her 极速小模型标题" && s.TitleState == sessionv1.TitleState_TITLE_STATE_FINAL
	})
}

// TestRealSmallModelTitleGeneralization exercises end-to-end session title
// generation through real hermeshd + real Claude Haiku (HERMESH_REAL_CLI=1),
// verifying zero prompt-container leakage on concise global tasks and accurate
// outer-intent extraction on nested meta-prompts with quoted examples.
func TestRealSmallModelTitleGeneralization(t *testing.T) {
	realAgents(t)
	w := newOwnerMac(t, []string{"PATH=" + os.Getenv("PATH")}, &localv1.GrantSpec{})
	ctx := context.Background()

	// Seed an unrelated session with UI-heavy wording to ensure <unrelated_titles>
	// never leaks into subsequent sessions' generated titles.
	if _, err := w.app.sessions.StartSession(ctx, &sessionv1.StartSessionRequest{
		ProjectId:      "demo",
		Title:          "桌面侧边栏运行中标题截断修复",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "claude", Model: "haiku"},
		Locale:         "zh-CN",
	}); err != nil {
		t.Fatalf("seed nearby session: %v", err)
	}

	awaitTitle := func(prompt string) string {
		t.Helper()
		started, err := w.app.sessions.StartSession(ctx, &sessionv1.StartSessionRequest{
			ProjectId:      "demo",
			ModelSelection: &sessionv1.ModelSelection{InstanceId: "claude", Model: "haiku"},
			InitialPrompt:  prompt,
			Locale:         "zh-CN",
		})
		if err != nil {
			t.Fatalf("StartSession(%q): %v", prompt, err)
		}
		id := started.GetSession().GetSessionId()
		var got string
		eventually(t, 30*time.Second, "real title settled for "+id, func() bool {
			res, gErr := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: id})
			if gErr != nil || res.GetProjection().GetSession() == nil {
				return false
			}
			s := res.GetProjection().GetSession()
			if s.TitleGenerating || s.TitleState == sessionv1.TitleState_TITLE_STATE_SEED {
				return false
			}
			got = s.Title
			return true
		})
		_, _ = w.app.sessions.InterruptSession(ctx, &sessionv1.InterruptSessionRequest{SessionId: id})
		return got
	}

	// 1. Concise project-level release prompt: must summarize cleanly without
	// borrowing "桌面侧边栏" / "手机端会话列表" or padding to 17 chars.
	releaseTitle := awaitTitle("当前版本已经接近稳定，现在需要帮我对外发布一个新版了。")
	for _, bad := range []string{"侧边栏", "手机", "会话列表"} {
		if strings.Contains(releaseTitle, bad) {
			t.Fatalf("release title leaked unrelated UI noun %q: got %q", bad, releaseTitle)
		}
	}
	if !strings.Contains(releaseTitle, "发布") || !strings.Contains(releaseTitle, "版") || utf8.RuneCountInString(releaseTitle) > 14 {
		t.Fatalf("expected concise release title (<=14 runes), got %q", releaseTitle)
	}

	// 2. Meta-investigation prompt quoting both the release prompt and the bad
	// title: must capture the outer title-generation investigation intent rather
	// than re-summarizing the quoted release request or echoing the broken sample.
	metaTitle := awaitTitle("发送 “当前版本已经接近稳定，现在需要帮我对外发布一个新版了。” ，结果解析出标题 桌面侧边栏与手机端会话列表发布新版，这个感觉多少有点不对劲，你研究看看。")
	for _, bad := range []string{"侧边栏", "手机端", "会话列表", "对外发布"} {
		if strings.Contains(metaTitle, bad) {
			t.Fatalf("meta-investigation title latched onto quoted payload %q: got %q", bad, metaTitle)
		}
	}
	if !strings.Contains(metaTitle, "标题") || utf8.RuneCountInString(metaTitle) > 16 {
		t.Fatalf("expected concise meta-investigation title (<=16 runes) mentioning 标题, got %q", metaTitle)
	}

	// 3. Verbose symptom/question prompts (mixed CJK+identifier and pure CJK):
	// must produce compact subject-first noun phrases (<=11 Hanzi, display width
	// <=26 columns so they fit narrow desktop/mobile lists without folding) and
	// drop verb/meta-noun suffixes ("...分析" / "...修复方案" / "...排查").
	visualCols := func(s string) (han int, cols int) {
		for _, r := range s {
			if unicode.Is(unicode.Han, r) {
				han++
				cols += 2
			} else if r > unicode.MaxASCII {
				cols += 2
			} else {
				cols++
			}
		}
		return han, cols
	}
	turnstileTitle := awaitTitle("有遇到过这个问题吗 公司电脑就无法邮箱登录\n\nChrome 里的 Hermesh 登录页反复报 [Cloudflare Turnstile] Error: 300010，卡在邮箱登录的人机校验这一步。这是一个用户的反馈，你来分析一下，可能是什么原因导致的。")
	popoverTitle := awaitTitle("新会话选择项目这个浮层，很容易滑动被隐藏掉，我也不确定怎么复现，但人工感受上会有这种现象，能从技术上分析一下。")
	for _, tc := range []struct {
		name  string
		title string
	}{
		{"turnstile", turnstileTitle},
		{"popover", popoverTitle},
	} {
		han, cols := visualCols(tc.title)
		if han > 11 || cols > 26 {
			t.Fatalf("%s: expected compact noun-phrase title (han<=11, cols<=26), got %q (han=%d, cols=%d)", tc.name, tc.title, han, cols)
		}
		for _, fillerSuffix := range []string{"排查", "分析", "修复方案", "设计方案", "研究", "评估"} {
			if strings.HasSuffix(tc.title, fillerSuffix) {
				t.Fatalf("%s: title kept verb/meta-noun filler suffix %q: got %q", tc.name, fillerSuffix, tc.title)
			}
		}
	}
	t.Logf("real model titles: release=%q meta=%q turnstile=%q popover=%q", releaseTitle, metaTitle, turnstileTitle, popoverTitle)
}
