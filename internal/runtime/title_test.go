package runtime

import (
	"strings"
	"testing"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

func TestCleanTitle(t *testing.T) {
	for in, want := range map[string]string{
		"修复Safari登录按钮无响应并补充vitest测试\n":           "修复Safari登录按钮无响应并补充vitest测试",
		"\n\n  \"Fix login on Safari.\"  \nmore": "Fix login on Safari",
		"“修复 Safari 登录”。":                        "修复 Safari 登录",
		"`Add retries`":                          "Add retries",
		"  \n \t":                                "",
		"Fix the title: it's cut off":            "Fix the title: it's cut off",
		strings.Repeat("修", 50):                  strings.Repeat("修", 40) + "…",
		"# 任务：修复登录页\n细节……":                       "任务：修复登录页",
		"## **修复** `calc.js` 里的 *add*":           "修复 calc.js 里的 add",
		"> - [x] 看一下 [文档](https://example.com/doc) 的 ~~旧~~ 写法": "看一下 文档 的 旧 写法",
		"1. Refactor `user_service.go` and __init__.py":        "Refactor user_service.go and __init__.py",
		"```go\nfmt.Println(1)\n```":                           "fmt.Println(1)",
		"---\n\n* * *\nFix 2*3 and a*b*c":                      "Fix 2*3 and a*b*c",
		"![截图](a.png) 按图改":                                     "截图 按图改",
		"#123 issue: crash on start":                           "#123 issue: crash on start",
	} {
		if got := CleanTitle(in); got != want {
			t.Errorf("CleanTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeLocale(t *testing.T) {
	cases := map[string]string{
		"zh-CN":       "zh-CN",
		"zh_CN.UTF-8": "zh-CN",
		"zh-Hans-CN":  "zh-CN",
		"zh":          "zh-CN",
		"zh-Hant-HK":  "zh-TW",
		"zh_TW":       "zh-TW",
		"en_US.UTF-8": "en",
		"en-GB":       "en",
		"ja_JP":       "ja",
		"ko-KR":       "ko",
		"de_DE.UTF-8": "de",
		"de-AT":       "de",
		"fr_FR":       "fr-FR",
		"C":           "",
		"POSIX":       "",
		"system":      "",
		"":            "",
	}
	for in, want := range cases {
		if got := NormalizeLocale(in); got != want {
			t.Errorf("NormalizeLocale(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDeriveSeedTitleLocaleShortCircuit(t *testing.T) {
	// 1. Chinese client + clean Chinese + code identifier -> short-circuits as final!
	title, final := DeriveSeedTitle("修复 WebSocket 重连竞态", nil, "zh-CN")
	if title != "修复 WebSocket 重连竞态" || !final {
		t.Fatalf("zh-CN clean prompt: got (%q, %v), want (\"修复 WebSocket 重连竞态\", true)", title, final)
	}

	// 2. Chinese client + English prompt -> seed kept for 0ms display, MUST NOT short-circuit!
	title, final = DeriveSeedTitle("Fix WebSocket reconnect race", nil, "zh-CN")
	if title != "Fix WebSocket reconnect race" || final {
		t.Fatalf("zh-CN client with English prompt must not short-circuit: got (%q, %v)", title, final)
	}

	// 3. English client + Chinese prompt -> seed kept for 0ms display, MUST NOT short-circuit!
	title, final = DeriveSeedTitle("修复托盘图标闪烁", nil, "en")
	if title != "修复托盘图标闪烁" || final {
		t.Fatalf("en client with Chinese prompt must not short-circuit: got (%q, %v)", title, final)
	}

	// 4. English client + clean English short command -> short-circuits as final!
	title, final = DeriveSeedTitle("Fix tray icon flicker", nil, "en")
	if title != "Fix tray icon flicker" || !final {
		t.Fatalf("en clean prompt: got (%q, %v), want (\"Fix tray icon flicker\", true)", title, final)
	}

	// 5. Vague deictic or conversational/multi-clause prompts never short-circuit.
	for _, nonFinalZH := range []string{
		"修一下这个报错",
		"帮我对外发布一个新版了。",
		"当前版本稳定了，对外发布新版",
		"标题不对劲，你研究看看",
		"批量替换文档与云平台中的Gemini CLI命名",
		"新会话项目选择浮层滑动自动消失分析",
	} {
		if _, final := DeriveSeedTitle(nonFinalZH, nil, "zh-CN"); final {
			t.Fatalf("conversational/vague/long zh-CN prompt %q should not short-circuit", nonFinalZH)
		}
	}
	for _, nonFinalEN := range []string{
		"Fix this failing test",
		"Please cut a new stable release",
		"Build is stable, cut a new release",
		"Replace legacy Gemini CLI naming across docs",
	} {
		if _, final := DeriveSeedTitle(nonFinalEN, nil, "en"); final {
			t.Fatalf("conversational/vague/long en prompt %q should not short-circuit", nonFinalEN)
		}
	}
	// Crisp direct phrases without conversational filler still short-circuit at T0.
	if title, final := DeriveSeedTitle("对外发布稳定新版本", nil, "zh-CN"); title != "对外发布稳定新版本" || !final {
		t.Fatalf("expected clean short zh-CN title to short-circuit, got (%q, %v)", title, final)
	}

	// 6. URL & path compaction + attachment localized fallbacks.
	urlSeed, final := DeriveSeedTitle("Review https://github.com/acme/widget/pull/10462", nil, "zh-CN")
	if urlSeed != "Review widget#10462" || final {
		t.Fatalf("URL seed compaction: got (%q, %v)", urlSeed, final)
	}
	imgSeed, final := DeriveSeedTitle("", []*sessionv1.AttachmentRef{{Name: "bug.png", MimeType: "image/png"}}, "zh-CN")
	if imgSeed != "图片任务" || final {
		t.Fatalf("zh-CN image fallback: got (%q, %v)", imgSeed, final)
	}
	imgSeedEN, _ := DeriveSeedTitle("", []*sessionv1.AttachmentRef{{Name: "bug.png", MimeType: "image/png"}}, "en")
	if imgSeedEN != "Attached Image" {
		t.Fatalf("en image fallback: got %q", imgSeedEN)
	}
	imgSeedJA, _ := DeriveSeedTitle("", []*sessionv1.AttachmentRef{{Name: "bug.png", MimeType: "image/png"}}, "ja")
	if imgSeedJA != "画像タスク" {
		t.Fatalf("ja image fallback: got %q", imgSeedJA)
	}
	imgSeedKO, _ := DeriveSeedTitle("", []*sessionv1.AttachmentRef{{Name: "bug.png", MimeType: "image/png"}}, "ko")
	if imgSeedKO != "이미지 작업" {
		t.Fatalf("ko image fallback: got %q", imgSeedKO)
	}
	imgSeedDE, _ := DeriveSeedTitle("", []*sessionv1.AttachmentRef{{Name: "bug.png", MimeType: "image/png"}}, "de")
	if imgSeedDE != "Angehängtes Bild" {
		t.Fatalf("de image fallback: got %q", imgSeedDE)
	}
}

func TestParseTitleGenOutput(t *testing.T) {
	res, err := ParseTitleGenOutput("```json\n{\"title\": \"\\\"修复 Safari 登录重定向。\\\"\", \"provisional\": true}\n```")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Title != "修复 Safari 登录重定向" || !res.Provisional {
		t.Fatalf("got %+v", res)
	}
	if _, err := ParseTitleGenOutput(`{"title": "title", "provisional": false}`); err == nil {
		t.Fatalf("expected placeholder 'title' to be rejected")
	}
	for _, meta := range []string{"会话标题", "任务标题", "单行标题", "Session title", "Task Title", "セッションタイトル", "タスクのタイトル", "세션 제목", "작업 제목", "Sitzungstitel", "Aufgabentitel"} {
		if _, err := ParseTitleGenOutput(`{"intent":"x","title":"` + meta + `","provisional":false}`); err == nil {
			t.Fatalf("expected meta placeholder %q to be rejected", meta)
		}
	}
	fakeJA := FakeGenerateTitle(TitleGenRequest{
		Prompt: "Target locale: ja\nMode: initial\n\n<input>\nUser message:\nFix login button\n</input>\n",
	})
	if fakeJA.Title != "login の修正" {
		t.Fatalf("FakeGenerateTitle(ja) = %q", fakeJA.Title)
	}
	fakeKO := FakeGenerateTitle(TitleGenRequest{
		Prompt: "Target locale: ko\nMode: initial\n\n<input>\nUser message:\nFix login button\n</input>\n",
	})
	if fakeKO.Title != "login 문제 수정" {
		t.Fatalf("FakeGenerateTitle(ko) = %q", fakeKO.Title)
	}
	fakeDE := FakeGenerateTitle(TitleGenRequest{
		Prompt: "Target locale: de\nMode: initial\n\n<input>\nUser message:\nFix login button\n</input>\n",
	})
	if fakeDE.Title != "Fehler in login beheben" {
		t.Fatalf("FakeGenerateTitle(de) = %q", fakeDE.Title)
	}
	withIntent, err := ParseTitleGenOutput(`{"intent":"排查会话标题与原文不符的原因","title":"标题生成异常分析","provisional":false}`)
	if err != nil || withIntent.Title != "标题生成异常分析" || withIntent.Intent == "" || withIntent.Provisional {
		t.Fatalf("expected intent-first JSON output to parse cleanly, got (%+v, %v)", withIntent, err)
	}
	fakeWrapped := FakeGenerateTitle(TitleGenRequest{
		Prompt: "Target locale: zh-CN\nMode: initial\n\n<input>\nUser message:\n当前版本已经接近稳定，现在需要帮我对外发布一个新版了。\n</input>\n",
	})
	if strings.Contains(fakeWrapped.Title, "input") {
		t.Fatalf("FakeGenerateTitle leaked </input> tag into title: %q", fakeWrapped.Title)
	}
	plain, err := ParseTitleGenOutput("  \"移植液态玻璃标题栏。\" ")
	if err != nil || plain.Title != "移植液态玻璃标题栏" || plain.Provisional {
		t.Fatalf("expected single-line plain title fallback, got (%+v, %v)", plain, err)
	}
}

func TestPickSmallModelIDAndNeedsAttachment(t *testing.T) {
	agyModels := []Model{
		{ID: "gemini-4-neon-high", Name: "Gemini 4 Neon (High)"},
		{ID: "gemini-4-carbon-high", Name: "Gemini 4 Carbon (High)"},
		{ID: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)"},
		{ID: "gemini-3.8-flash-high", Name: "Gemini 3.8 Flash (High)"},
		{ID: "gemini-3.8-flash-low", Name: "Gemini 3.8 Flash (Low)", Efforts: []string{"medium", "low", "high"}},
		{ID: "claude-opus-5-5-high", Name: "Claude Opus 5.5 (High)"},
	}
	id, eff := PickSmallModelID(agyModels)
	if id != "gemini-3.8-flash-low" || eff != "low" {
		t.Fatalf("agy PickSmallModelID = (%q, %q), want (\"gemini-3.8-flash-low\", \"low\")", id, eff)
	}

	codexModels := []Model{
		{ID: "gpt-5.4", Name: "GPT-5.4"},
		{ID: "o3-pro", Name: "o3 Pro"},
		{ID: "gpt-5.1-codex-mini", Name: "GPT-5.1 Codex Mini", Efforts: []string{"low", "medium", "high"}},
	}
	if id, eff = PickSmallModelID(codexModels); id != "gpt-5.1-codex-mini" || eff != "low" {
		t.Fatalf("codex PickSmallModelID = (%q, %q), want (\"gpt-5.1-codex-mini\", \"low\")", id, eff)
	}

	if !NeedsAttachmentForTitle("") || !NeedsAttachmentForTitle("修一下这个报错") || !NeedsAttachmentForTitle("看看这个截图") || !NeedsAttachmentForTitle("Fix this error") {
		t.Fatalf("expected vague/empty prompts to require image attachment")
	}
	for _, deictic := range []string{
		"优化一下这个区域样式，完全没必要两行，就一行，简约就行，你觉得呢？",
		"我刚才在另一台机器更新cli程序，报这个错误，什么原因",
		"你仔细看现在手机上的这个截图，有些文字显示不完整，还是被折叠起来了",
		"这个地方既然只有一个选项，我觉得可以不做下拉选项，点一下切换比较好",
		"Please inspect this area in the attached screenshot and make it a single line",
		"添付したスクリーンショットのこのエラーを確認してください",
		"첨부한 스크린샷에서 이 오류 원인을 확인해 주세요",
	} {
		if !NeedsAttachmentForTitle(deictic) {
			t.Fatalf("expected deictic screenshot prompt to include attachment: %q", deictic)
		}
	}
	if NeedsAttachmentForTitle("如果现在进行中有很多个会话，你是怎么控制排序的，我现在看到的现象是他们之间经常快速跳动，是因为都在活跃并更新吗？") {
		t.Fatalf("expected clear descriptive prompt to skip image attachment")
	}
}

func TestExploratoryAndWorkflowChatterHelpers(t *testing.T) {
	if !IsExploratoryTitlePrompt("现在会话在思考中状态时，可以收到思考输出的思维链内容吗。") {
		t.Fatalf("expected exploratory Chinese question to return true")
	}
	if !IsExploratoryTitlePrompt("Does the sidebar cache session titles across reconnects?") {
		t.Fatalf("expected English question to return true")
	}
	if !IsExploratoryTitlePrompt("サイドバーは再接続時にタイトルをキャッシュしていますか？") {
		t.Fatalf("expected Japanese exploratory question to return true")
	}
	if !IsExploratoryTitlePrompt("사이드바가 재연결 시 제목을 캐시하나요?") {
		t.Fatalf("expected Korean exploratory question to return true")
	}
	if IsExploratoryTitlePrompt("Mac 侧边栏展开时把收起按钮移到最右侧") {
		t.Fatalf("expected direct directive not to be flagged exploratory")
	}

	later := []string{
		"进展如何",
		"把思维链展示统一到桌面和 iOS 端，结束就消失",
		"好的，继续",
		"桌面和 iOS 保持一致，折叠最多显示三行",
		"Approved. Proceed.",
		"把代码提交推送，合并到远程主干。",
	}
	got := SelectSubstantiveLaterPrompts(later)
	if len(got) != 2 || !strings.Contains(got[0], "思维链展示") || !strings.Contains(got[1], "折叠最多显示三行") {
		t.Fatalf("SelectSubstantiveLaterPrompts filtered unexpectedly: %#v", got)
	}
}

func TestStripChannelPromptHeaderAndInferLocale(t *testing.T) {
	wrapped := "[Telegram单聊（新聊天） · 来自 林（主人） · 消息号 m1]\n帮我查下昨天报错的日志\n\n<background>\n小周：刚才发布了一次\n</background>"
	if got := StripChannelPromptHeader(wrapped); got != "帮我查下昨天报错的日志" {
		t.Fatalf("StripChannelPromptHeader = %q", got)
	}
	if loc := InferLocaleFromPrompt(wrapped); loc != "zh-CN" {
		t.Fatalf("InferLocaleFromPrompt(zh) = %q, want zh-CN", loc)
	}
	if loc := InferLocaleFromPrompt("[Telegram单聊（New Chat） · 来自 Alice（主人） · 消息号 m1]\nInvestigate payment timeout"); loc != "en" {
		t.Fatalf("InferLocaleFromPrompt(en) = %q, want en", loc)
	}
	seed, _ := DeriveSeedTitle(wrapped, nil, "zh-CN")
	if strings.Contains(seed, "Telegram") || strings.Contains(seed, "消息号") || !strings.Contains(seed, "报错") {
		t.Fatalf("DeriveSeedTitle leaked channel header: %q", seed)
	}
}
