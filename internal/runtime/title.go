package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

const TitleGenSchema = `{"type":"object","properties":{"intent":{"type":"string"},"title":{"type":"string"},"provisional":{"type":"boolean"}},"required":["intent","title","provisional"],"additionalProperties":false}`

var (
	rawURLRE           = regexp.MustCompile(`https?://[^\s<>()"'\[\]` + "`" + `]+`)
	absPathRE          = regexp.MustCompile(`(?:^|[\s("'` + "`" + `])(/(?:Users|home|var|tmp|opt|etc|private|Volumes)/[^\s)"'` + "`" + `]+|[A-Za-z]:\\[^\s)"'` + "`" + `]+)`)
	stackTraceRE       = regexp.MustCompile(`(?i)(^panic:|^traceback\b|exception:|^\s*at\s+\S+\s*\(|goroutine\s+\d+\s*\[|error\[\w+\]:|exit status \d+)`)
	vagueZHRE          = regexp.MustCompile(`^(修一下|改一下|看一下|看看|帮我看看|处理一下|解决一下)?(这个|那个|这里|那里|它|这|那)(问题|报错|错误|bug|测试|单测|情况|页面|样式)?[？?！!。.]*$`)
	vagueENRE          = regexp.MustCompile(`(?i)^(please\s+)?(fix|check|look at|debug|investigate|resolve|update|help with)\s+(this|that|it|these|those|here)(\s+(bug|error|issue|problem|test|failing test|crash|page|thing))?[?!.]*$`)
	vagueJARE          = regexp.MustCompile(`^(ちょっと)?(これ|それ|ここ|そこ)(の)?(エラー|バグ|問題|テスト|画面|ページ|箇所)?(を)?(直して|修正して|見て|確認して|調べて|解決して)(ください|くれ|ほしい)?[？?！!。.]*$`)
	vagueKORE          = regexp.MustCompile(`^(좀\s*)?(이거|그거|이것|그것|여기|거기)(\s*(오류|에러|버그|문제|테스트|화면|페이지))?(를|을)?\s*(좀\s*)?(고쳐|수정해|봐|확인해|해결해)\s*(줘|주세요|봐|줄래)?[？?！!。.]*$`)
	vagueDERE          = regexp.MustCompile(`(?i)^(bitte\s+)?(behebe|repariere|prüfe|pruefe|schau(\s+dir)?|untersuche|löse|loese)\s+(das|dies|diesen|diese|dieses|hier)(\s+(fehler|bug|problem|test|absturz|seite))?(\s+an|\s+mal)?[?!.]*$`)
	conversationalZHRE = regexp.MustCompile(`(帮我|请你|麻烦你?|需要你|你看看|研究看看|看看吧|怎么回事|不对劲|你觉得)`)
	conversationalENRE = regexp.MustCompile(`(?i)\b(please|can you|could you|help me|take a look|look into|what do you think)\b`)
	channelHeaderRE    = regexp.MustCompile(`^\[[^\]\n]+? ?· 来自 [^\]\n]+ · 消息号 m\d+\]\r?\n?`)
	channelBgRE        = regexp.MustCompile(`(?s)\r?\n\r?\n<background>\r?\n.*?</background>\s*$`)
)

// StripChannelPromptHeader removes the routing header and trailing <background> block that
// internal/channel/hub prepends/appends to inbound chat-channel messages so title derivation
// sees only what the user actually wrote.
func StripChannelPromptHeader(prompt string) string {
	s := strings.TrimSpace(prompt)
	s = channelHeaderRE.ReplaceAllString(s, "")
	s = channelBgRE.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

// InferLocaleFromPrompt guesses a normalized locale from the script of a user message when no
// UI locale was supplied (e.g. inbound chat-channel messages). Returns "" when inconclusive.
func InferLocaleFromPrompt(prompt string) string {
	s := StripChannelPromptHeader(prompt)
	var hasHan, hasKana, hasHangul, hasLatin bool
	for _, r := range s {
		switch {
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			hasKana = true
		case unicode.In(r, unicode.Hangul):
			hasHangul = true
		case unicode.In(r, unicode.Han):
			hasHan = true
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			hasLatin = true
		}
	}
	switch {
	case hasKana:
		return "ja"
	case hasHangul:
		return "ko"
	case hasHan:
		return "zh-CN"
	case hasLatin:
		return "en"
	default:
		return ""
	}
}

// NormalizeLocale canonicalizes a BCP 47 or POSIX locale string (such as
// "zh_CN.UTF-8", "zh-Hans-CN", "en-US", "ja_JP") into a clean BCP 47 tag.
// Returns "" when unset or C/POSIX.
func NormalizeLocale(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if i := strings.IndexAny(s, ".@"); i >= 0 {
		s = s[:i]
	}
	s = strings.ReplaceAll(strings.TrimSpace(s), "_", "-")
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	if lower == "c" || lower == "posix" || lower == "system" || lower == "default" {
		return ""
	}
	parts := strings.Split(lower, "-")
	lang := parts[0]
	for _, r := range lang {
		if r < 'a' || r > 'z' {
			return ""
		}
	}
	if len(lang) < 2 || len(lang) > 3 {
		return ""
	}
	rest := parts[1:]
	switch lang {
	case "zh":
		for _, p := range rest {
			if p == "hant" || p == "tw" || p == "hk" || p == "mo" {
				return "zh-TW"
			}
		}
		return "zh-CN"
	case "en":
		return "en"
	case "ja":
		return "ja"
	case "ko":
		return "ko"
	case "de":
		return "de"
	default:
		if len(rest) > 0 && len(rest[0]) == 2 {
			return lang + "-" + strings.ToUpper(rest[0])
		}
		return lang
	}
}

// DefaultLocaleFromEnv resolves the process locale from environment variables,
// defaulting to "en".
func DefaultLocaleFromEnv() string {
	for _, k := range []string{"HERMESH_LANG", "HER_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if loc := NormalizeLocale(os.Getenv(k)); loc != "" {
			return loc
		}
	}
	return "en"
}

// ResolveLocale returns the first valid normalized locale from candidates,
// falling back to DefaultLocaleFromEnv().
func ResolveLocale(candidates ...string) string {
	for _, c := range candidates {
		if loc := NormalizeLocale(c); loc != "" {
			return loc
		}
	}
	return DefaultLocaleFromEnv()
}

// LocalePromptSpec returns the English language name and length guidance used
// in title generation prompts for a normalized BCP 47 locale.
func LocalePromptSpec(locale string) (langName string, lengthRule string) {
	loc := NormalizeLocale(locale)
	switch loc {
	case "zh-CN":
		return "Simplified Chinese (简体中文)", "纯中文 4-10 个汉字的短名词短语（含英文/代码标识符时汉字控制在 2-7 字，整体视觉宽度不超过 12 个汉字宽；宁短勿长）"
	case "zh-TW":
		return "Traditional Chinese (繁體中文)", "純中文 4-10 個漢字的短名詞片語（含英文/程式碼識別符時漢字控制在 2-7 字，整體視覺寬度不超過 12 個漢字寬；寧短勿長）"
	case "ja":
		return "Japanese (日本語)", "6-14 characters, short noun phrase (動詞で終わらせず体言止めにする)"
	case "ko":
		return "Korean (한국어)", "2-4 words, 6-14 characters, short noun phrase (동사로 끝내지 말고 명사구로 작성)"
	case "fr":
		return "French (français)", "2-5 words, max 32 characters"
	case "de":
		return "German (Deutsch)", "2-5 words, max 32 characters"
	case "es":
		return "Spanish (español)", "2-5 words, max 32 characters"
	case "en", "":
		return "English", "2-5 words, max 30 characters (sentence case: capitalize only the first word, proper nouns, acronyms, and code identifiers)"
	default:
		return fmt.Sprintf("the language of locale %q", loc), "2-5 words, max 30 characters"
	}
}

// LocalizedSeedFallback returns a localized placeholder title for empty,
// attachment-only, or forked sessions.
func LocalizedSeedFallback(locale, kind, name string) string {
	loc := NormalizeLocale(locale)
	switch kind {
	case "image":
		switch loc {
		case "zh-CN":
			return "图片任务"
		case "zh-TW":
			return "圖片任務"
		case "ja":
			return "画像タスク"
		case "ko":
			return "이미지 작업"
		case "de":
			return "Angehängtes Bild"
		default:
			return "Attached Image"
		}
	case "file":
		clean := CleanTitle(name)
		if clean == "" {
			clean = "attachment"
		}
		switch loc {
		case "zh-CN":
			return CleanTitle("文件：" + clean)
		case "zh-TW":
			return CleanTitle("檔案：" + clean)
		case "ja":
			return CleanTitle("ファイル: " + clean)
		case "ko":
			return CleanTitle("파일: " + clean)
		case "de":
			return CleanTitle("Datei: " + clean)
		default:
			return CleanTitle("File: " + clean)
		}
	case "fork":
		base := strings.TrimSpace(name)
		if base == "" {
			base = LocalizedSeedFallback(loc, "empty", "")
		}
		switch loc {
		case "zh-CN", "zh-TW":
			return CleanTitle(base + "（分支）")
		case "ja":
			return CleanTitle(base + " (フォーク)")
		case "ko":
			return CleanTitle(base + " (포크)")
		case "de":
			return CleanTitle(base + " (Fork)")
		default:
			return CleanTitle(base + " (fork)")
		}
	default: // "empty"
		switch loc {
		case "zh-CN":
			return "新任务"
		case "zh-TW":
			return "新任務"
		case "ja":
			return "新しいタスク"
		case "ko":
			return "새 작업"
		case "de":
			return "Neue Aufgabe"
		default:
			return "New Task"
		}
	}
}

// IsPlaceholderSeedTitle reports whether title is a default empty placeholder.
func IsPlaceholderSeedTitle(title string) bool {
	switch strings.TrimSpace(title) {
	case "", "New Session", "New Task", "New thread", "新任务", "新任務", "新しいタスク", "새 작업", "Neue Aufgabe", "Neue Sitzung":
		return true
	}
	return false
}

// TitleMatchesLocaleScript reports whether an explicit agent-supplied title
// already matches the writing system of locale, so foreign-script agent titles
// can be refined into the client's UI language.
func TitleMatchesLocaleScript(title, locale string) bool {
	loc := NormalizeLocale(locale)
	var hasHan, hasKana, hasHangul, hasASCIILetter bool
	for _, r := range title {
		switch {
		case unicode.Is(unicode.Han, r):
			hasHan = true
		case unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r):
			hasKana = true
		case unicode.Is(unicode.Hangul, r):
			hasHangul = true
		case r <= unicode.MaxASCII && unicode.IsLetter(r):
			hasASCIILetter = true
		}
	}
	switch loc {
	case "zh-CN", "zh-TW":
		return hasHan && !hasKana && !hasHangul
	case "en":
		return hasASCIILetter && !hasHan && !hasKana && !hasHangul
	case "ja":
		return (hasKana || hasHan) && !hasHangul
	case "ko":
		return hasHangul
	default:
		return false
	}
}

func compactURLForSeed(raw string) string {
	trimmed := strings.TrimRight(raw, ".,:;!?*)")
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return ""
	}
	segs := strings.FieldsFunc(u.Path, func(r rune) bool { return r == '/' })
	// https://github.com/org/repo/pull/123 or /issues/123 -> repo#123
	if len(segs) >= 4 && (segs[2] == "pull" || segs[2] == "issues" || segs[2] == "merge_requests") {
		return segs[1] + "#" + segs[3]
	}
	if len(segs) >= 2 {
		return segs[len(segs)-2] + "/" + segs[len(segs)-1]
	}
	if len(segs) == 1 {
		return u.Host + "/" + segs[0]
	}
	return u.Host
}

func compactPromptForSeed(prompt string) string {
	var kept []string
	inFence := false
	for _, line := range strings.Split(prompt, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || t == "" || stackTraceRE.MatchString(t) {
			continue
		}
		t = rawURLRE.ReplaceAllStringFunc(t, compactURLForSeed)
		t = absPathRE.ReplaceAllStringFunc(t, func(m string) string {
			lead := ""
			if len(m) > 0 && (m[0] == ' ' || m[0] == '\t' || m[0] == '(' || m[0] == '"' || m[0] == '\'' || m[0] == '`') {
				lead = m[:1]
				m = m[1:]
			}
			base := filepath.Base(strings.ReplaceAll(m, `\`, "/"))
			if base == "" || base == "." || base == "/" {
				return lead + m
			}
			return lead + base
		})
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		kept = append(kept, t)
		// Only pull in the next line when the first line is a short intro ending
		// in a colon (e.g. "Fix this:\nhttps://github.com/org/repo/pull/42").
		if len(kept) == 1 && utf8.RuneCountInString(t) <= 16 && (strings.HasSuffix(t, ":") || strings.HasSuffix(t, "：")) {
			continue
		}
		break
	}
	return CleanTitle(strings.Join(kept, " "))
}

// DeriveSeedTitle computes an immediate 0ms title from the user's prompt and
// attachments, and reports whether the seed is already a clean, target-locale
// title that needs no LLM pass (isFinal == true).
func DeriveSeedTitle(prompt string, attachments []*sessionv1.AttachmentRef, locale string) (title string, isFinal bool) {
	loc := ResolveLocale(locale)
	cleanPrompt := StripChannelPromptHeader(prompt)
	seed := compactPromptForSeed(cleanPrompt)
	if seed != "" {
		return seed, canShortCircuitTitle(seed, cleanPrompt, attachments, loc)
	}
	for _, a := range attachments {
		if strings.HasPrefix(strings.ToLower(a.GetMimeType()), "image/") {
			return LocalizedSeedFallback(loc, "image", ""), false
		}
	}
	if len(attachments) > 0 && strings.TrimSpace(attachments[0].GetName()) != "" {
		return LocalizedSeedFallback(loc, "file", attachments[0].GetName()), false
	}
	return LocalizedSeedFallback(loc, "empty", ""), false
}

func canShortCircuitTitle(seed, rawPrompt string, attachments []*sessionv1.AttachmentRef, locale string) bool {
	if len(attachments) > 0 {
		return false
	}
	trimmed := strings.TrimSpace(rawPrompt)
	if strings.Contains(trimmed, "\n") || rawURLRE.MatchString(trimmed) || stackTraceRE.MatchString(trimmed) {
		return false
	}
	if strings.ContainsAny(seed, "？?，,；;！!") {
		return false
	}
	var hanCount, kanaHangulCount, nonASCIILetterCount, asciiLetterCount int
	for _, r := range seed {
		switch {
		case unicode.Is(unicode.Han, r):
			hanCount++
		case unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r):
			kanaHangulCount++
		case r <= unicode.MaxASCII && unicode.IsLetter(r):
			asciiLetterCount++
		case r > unicode.MaxASCII && unicode.IsLetter(r):
			nonASCIILetterCount++
		}
	}
	runes := utf8.RuneCountInString(seed)
	switch locale {
	case "zh-CN", "zh-TW":
		if hanCount < 2 || hanCount > 10 || runes < 4 || runes > 18 || kanaHangulCount > 0 || nonASCIILetterCount > 0 {
			return false
		}
		if vagueZHRE.MatchString(seed) || conversationalZHRE.MatchString(seed) {
			return false
		}
		return true
	case "en":
		if asciiLetterCount < 3 || hanCount > 0 || kanaHangulCount > 0 || nonASCIILetterCount > 0 {
			return false
		}
		words := strings.Fields(seed)
		if len(words) < 2 || len(words) > 5 || runes < 6 || runes > 28 {
			return false
		}
		if vagueENRE.MatchString(seed) || conversationalENRE.MatchString(seed) {
			return false
		}
		return true
	default:
		// For ja, ko, fr, de, es, etc., always run Pass 1 so the model guarantees
		// exact target-language phrasing.
		return false
	}
}

var (
	attachmentDeicticZH = []string{
		"截图", "如图", "图里", "图中", "图片", "第一张", "第二张", "前两张", "前面两张", "右图", "左图",
		"这个区域", "这个地方", "这个位置", "这个报错", "报这个错", "这个错误", "这个页面", "这两个",
		"这个按钮", "这个选项", "这个卡片", "这个样式", "这个弹窗", "这个图标", "这个条", "这里显示", "这处",
	}
	attachmentDeicticEN = []string{
		"screenshot", "attached", "in the image", "this image", "see image",
		"this error", "this bug", "this area", "this section", "this button",
		"this page", "this card", "this dialog", "this popup", "as shown", "look at this",
	}
	attachmentDeicticJA = []string{
		"スクショ", "スクリーンショット", "添付", "この画像", "画像の",
		"このエラー", "このバグ", "この画面", "このページ", "このボタン", "このカード", "このダイアログ",
	}
	attachmentDeicticKO = []string{
		"스크린샷", "스샷", "첨부", "이 이미지", "사진 속",
		"이 오류", "이 에러", "이 버그", "이 화면", "이 페이지", "이 버튼", "이 카드", "이 팝업",
	}
	attachmentDeicticDE = []string{
		"screenshot", "bildschirmfoto", "angehängt", "im bild", "dieses bild",
		"dieser fehler", "diesen fehler", "dieser bug", "diesen bug", "dieser bereich", "diesen bereich",
		"diese seite", "dieser button", "diese schaltfläche", "diese karte", "dieser dialog",
	}
	exploratoryPromptRE = regexp.MustCompile(`(?i)(吗[？?。.]*$|什么原因|什么规则|怎么定义|来源|为什么|能否|是否支持|可以收到|会不会|ですか[？?。.]*$|ますか[？?。.]*$|なぜ|どうして|仕組み|인가요[？?。.]*$|나요[？?。.]*$|할까요[？?。.]*$|왜\s|어떻게\s|wie funktioniert|warum ist|warum wird|wieso\s|unterstützt es|was ist die regel|how does|why is|why does|does it support|what is the rule|can it\b)`)
	workflowChatterRE   = regexp.MustCompile(`(?i)^(继续|好的|可以|行|同意|确认|没什么问题|进展|提交|推送|合并|続けて|続行|了解|はい|問題ない|コミット|プッシュ|マージ|進捗|계속|네|좋아요|확인|커밋|푸시|머지|병합|진행 상황|weiter\b|ok\b|okay\b|passt\b|erledigt\b|committen\b|pushen\b|mergen\b|fortfahren\b|approved\b|done\b|continue\b|push\b|commit\b|merge\b|lgtm\b)`)
	workflowChatterSub  = []string{
		"提交推送", "合并到主干", "合并到远程", "推入远程", "推到远程", "推主干",
		"刚才重启", "刚才硬盘满", "进展怎么样", "进展如何", "合入 main", "合并 main",
	}
)

// NeedsAttachmentForTitle reports whether prompt text alone lacks a concrete
// subject (empty, very short, or deictic/visual screenshot references), so an
// image attachment should be included in Pass 1 title generation.
func NeedsAttachmentForTitle(prompt string) bool {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return true
	}
	seed := compactPromptForSeed(trimmed)
	if seed == "" {
		return true
	}
	runes := utf8.RuneCountInString(seed)
	if runes < 10 || vagueZHRE.MatchString(seed) || vagueENRE.MatchString(seed) || vagueJARE.MatchString(seed) || vagueKORE.MatchString(seed) || vagueDERE.MatchString(seed) {
		return true
	}
	// Inspect up to the first 240 runes of the raw prompt (not the 40-rune
	// truncated seed) so natural spoken prompts like "优化一下这个区域样式..."
	// or "你仔细看现在手机上的这个截图..." still attach the screenshot.
	head := SliceHeadTail(trimmed, 240)
	low := strings.ToLower(head)
	for _, kw := range attachmentDeicticZH {
		if strings.Contains(head, kw) {
			return true
		}
	}
	for _, kw := range attachmentDeicticEN {
		if strings.Contains(low, kw) {
			return true
		}
	}
	for _, kw := range attachmentDeicticJA {
		if strings.Contains(head, kw) {
			return true
		}
	}
	for _, kw := range attachmentDeicticKO {
		if strings.Contains(head, kw) {
			return true
		}
	}
	for _, kw := range attachmentDeicticDE {
		if strings.Contains(low, kw) {
			return true
		}
	}
	if runes < 28 && strings.Contains(head, "报错") {
		return true
	}
	return false
}

// IsExploratoryTitlePrompt reports whether a session's opening message looks
// like an exploratory question or symptom lookup (which often turns into a
// concrete implementation on Turn 2).
func IsExploratoryTitlePrompt(prompt string) bool {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return false
	}
	if strings.ContainsAny(trimmed, "？?") {
		return true
	}
	return exploratoryPromptRE.MatchString(trimmed)
}

// IsWorkflowChatterPrompt reports whether a follow-up message is pure workflow
// chatter (commit/push/merge/continue/progress check) rather than substantive
// task direction.
func IsWorkflowChatterPrompt(prompt string) bool {
	t := strings.TrimSpace(prompt)
	if t == "" {
		return true
	}
	runes := utf8.RuneCountInString(t)
	if runes < 10 {
		return true
	}
	if runes < 36 && workflowChatterRE.MatchString(t) {
		return true
	}
	if runes < 44 {
		for _, sub := range workflowChatterSub {
			if strings.Contains(t, sub) {
				return true
			}
		}
	}
	return false
}

// SelectSubstantiveLaterPrompts filters out workflow chatter turns and returns
// up to 3 representative follow-up user messages (covering mid-session pivots).
func SelectSubstantiveLaterPrompts(later []string) []string {
	var subs []string
	for _, p := range later {
		t := strings.TrimSpace(p)
		if t == "" || IsWorkflowChatterPrompt(t) {
			continue
		}
		subs = append(subs, t)
	}
	if len(subs) == 0 {
		if len(later) <= 2 {
			return later
		}
		return later[len(later)-2:]
	}
	if len(subs) <= 3 {
		return subs
	}
	return []string{subs[0], subs[len(subs)/2], subs[len(subs)-1]}
}

// PickLowestEffort chooses the lightest non-thinking / minimal-thinking level
// offered in efforts, or "" when none is offered.
func PickLowestEffort(efforts []string) string {
	for _, want := range []string{"off", "none", "minimal", "low"} {
		for _, got := range efforts {
			if strings.EqualFold(strings.TrimSpace(got), want) {
				return got
			}
		}
	}
	return ""
}

func smallModelRank(id, name string) (tier int, effortRank int) {
	text := strings.ToLower(id + " " + name)
	tokens := strings.FieldsFunc(text, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
	has := func(w string) bool {
		for _, tok := range tokens {
			if tok == w {
				return true
			}
		}
		return false
	}
	effortRank = 2
	switch {
	case has("off") || has("none") || has("minimal"):
		effortRank = 0
	case has("low"):
		effortRank = 1
	case has("medium"):
		effortRank = 2
	case has("high"):
		effortRank = 3
	case has("xhigh") || has("max"):
		effortRank = 4
	}
	if strings.Contains(text, "flash-lite") || strings.Contains(text, "flash_lite") || has("nano") || has("lite") || has("8b") || has("7b") || has("4b") {
		return 0, effortRank
	}
	if has("opus") || has("ultra") || has("reasoner") || has("o1") || has("o3") || has("orchestrator") || has("120b") || has("405b") || strings.Contains(text, "deep-research") {
		return 3, effortRank
	}
	if has("flash") || has("haiku") || has("mini") || has("small") || has("turbo") || has("instant") || has("fast") || has("air") {
		return 1, effortRank
	}
	if has("pro") || has("max") {
		return 3, effortRank
	}
	return 2, effortRank
}

// PickSmallModelID selects the smallest/fastest model from an in-memory list
// without performing any subprocess or network probe, along with its lowest
// reasoning effort when advertised.
func PickSmallModelID(models []Model) (modelID string, effort string) {
	bestIdx := -1
	bestTier := 99
	bestEffort := 99
	for i, m := range models {
		if strings.TrimSpace(m.ID) == "" {
			continue
		}
		tier, effRank := smallModelRank(m.ID, m.Name)
		if tier < bestTier || (tier == bestTier && effRank < bestEffort) {
			bestIdx = i
			bestTier = tier
			bestEffort = effRank
		}
	}
	if bestIdx < 0 {
		return "", ""
	}
	chosen := models[bestIdx]
	return chosen.ID, PickLowestEffort(chosen.Efforts)
}

// SanitizeGeneratedTitle cleans a model-produced title string and validates it.
func SanitizeGeneratedTitle(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	// Unwrap accidental nested JSON {"title": "..."} before cleaning.
	if strings.HasPrefix(s, "{") {
		var nested struct {
			Title string `json:"title"`
		}
		if json.Unmarshal([]byte(s), &nested) == nil && strings.TrimSpace(nested.Title) != "" {
			s = nested.Title
		}
	}
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || mdSkip.MatchString(t) {
			continue
		}
		t = mdBlock.ReplaceAllString(t, "")
		t = mdLink.ReplaceAllString(t, "$1")
		t = mdStrong.ReplaceAllString(t, "$2")
		t = mdEm.ReplaceAllString(t, "$1$2")
		t = strings.ReplaceAll(t, "`", "")
		t = mdSpace.ReplaceAllString(strings.TrimSpace(t), " ")
		t = strings.TrimSpace(strings.Trim(t, "\"'“”‘’„‚«»「」『』"))
		t = strings.TrimSpace(strings.TrimRight(t, "。.!！?？;；,，"))
		if t == "" {
			continue
		}
		if isMetaOrPlaceholderTitle(t) {
			return "", errors.New("model returned placeholder title")
		}
		if r := []rune(t); len(r) > 60 {
			return strings.TrimSpace(string(r[:60])) + "…", nil
		}
		return t, nil
	}
	return "", errors.New("empty generated title")
}

func isMetaOrPlaceholderTitle(t string) bool {
	if IsPlaceholderSeedTitle(t) {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "title", "session title", "task title", "会话标题", "任务标题", "单行标题", "單行標題", "タイトル", "セッションタイトル", "セッションのタイトル", "タスクタイトル", "タスクのタイトル", "제목", "세션 제목", "작업 제목", "titel", "sitzungstitel", "aufgabentitel":
		return true
	}
	return false
}

// ParseTitleGenOutput extracts and validates a TitleGenResult JSON object from
// raw model text (handling optional markdown code fences or single-line plain
// title responses from small models).
func ParseTitleGenOutput(raw string) (TitleGenResult, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return TitleGenResult{}, errors.New("empty title generation output")
	}
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start >= 0 && end > start {
		var parsed TitleGenResult
		if err := json.Unmarshal([]byte(s[start:end+1]), &parsed); err != nil {
			return TitleGenResult{}, fmt.Errorf("decode title JSON: %w", err)
		}
		clean, err := SanitizeGeneratedTitle(parsed.Title)
		if err != nil {
			return TitleGenResult{}, err
		}
		return TitleGenResult{
			Intent:      strings.TrimSpace(parsed.Intent),
			Title:       clean,
			Provisional: parsed.Provisional,
		}, nil
	}
	if !strings.Contains(s, "\n") && utf8.RuneCountInString(s) <= 48 {
		clean, err := SanitizeGeneratedTitle(s)
		if err == nil {
			return TitleGenResult{Title: clean}, nil
		}
	}
	return TitleGenResult{}, errors.New("no JSON object in title generation output")
}

// SliceHeadTail truncates s to maxRunes by preserving both the opening and
// closing halves when s exceeds maxRunes, avoiding lone UTF-8/surrogate cuts.
func SliceHeadTail(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= maxRunes || maxRunes <= 16 {
		if len(r) <= maxRunes {
			return s
		}
		return string(r[:maxRunes])
	}
	const marker = "\n[...]\n"
	avail := maxRunes - len([]rune(marker))
	head := (avail + 1) / 2
	tail := avail - head
	return strings.TrimSpace(string(r[:head])) + marker + strings.TrimSpace(string(r[len(r)-tail:]))
}

var (
	fakeLocaleLineRE = regexp.MustCompile(`(?m)^Target locale:\s*(\S+)`)
	fakeFilesLineRE  = regexp.MustCompile(`(?m)^-\s+([^\s(]+)`)
	fakeIdentTokenRE = regexp.MustCompile(`[A-Za-z][A-Za-z0-9_./-]{2,30}`)
)

// FakeGenerateTitle produces deterministic, locale-accurate titles for unit
// and E2E tests without calling an external LLM.
func FakeGenerateTitle(req TitleGenRequest) TitleGenResult {
	locale := "en"
	if m := fakeLocaleLineRE.FindStringSubmatch(req.Prompt); len(m) == 2 {
		locale = NormalizeLocale(m[1])
	}
	isPass2 := strings.Contains(req.Prompt, "Mode: refine") || strings.Contains(req.Prompt, "Mode: regenerate")

	var touchedFile string
	if idx := strings.Index(req.Prompt, "Touched files:"); idx >= 0 {
		section := req.Prompt[idx:]
		if m := fakeFilesLineRE.FindStringSubmatch(section); len(m) == 2 {
			touchedFile = filepath.Base(m[1])
		}
	}

	userMsg := extractPromptSection(req.Prompt, "User message:")
	if userMsg == "" {
		userMsg = extractPromptSection(req.Prompt, "Conversation:")
	}

	vague := strings.TrimSpace(userMsg) == "" ||
		strings.Contains(strings.ToLower(userMsg), "fix this") ||
		strings.Contains(strings.ToLower(userMsg), "failing test") ||
		strings.Contains(userMsg, "修一下这个") ||
		strings.Contains(userMsg, "看看这个报错")

	var subject string
	if touchedFile != "" {
		subject = touchedFile
	} else {
		tokens := fakeIdentTokenRE.FindAllString(userMsg, -1)
		for _, preferPath := range []bool{true, false} {
			for _, tok := range tokens {
				low := strings.ToLower(tok)
				switch low {
				case "fix", "this", "that", "the", "and", "for", "with", "error", "bug", "issue", "test", "failing", "please", "user", "say", "ask", "write", "shell", "sleep", "https", "http", "nil", "pointer", "panic":
					continue
				}
				if preferPath && !strings.ContainsAny(tok, "._/") {
					continue
				}
				subject = filepath.Base(tok)
				break
			}
			if subject != "" {
				break
			}
		}
	}

	provisional := !isPass2 && vague && touchedFile == ""
	return TitleGenResult{
		Title:       formatFakeTitle(locale, subject, vague, len(req.Images) > 0),
		Provisional: provisional,
	}
}

func extractPromptSection(prompt, header string) string {
	idx := strings.Index(prompt, header)
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(prompt[idx+len(header):])
	if cut := strings.Index(rest, "</input>"); cut >= 0 {
		rest = strings.TrimSpace(rest[:cut])
	}
	if cut := strings.Index(rest, "\n\n"); cut >= 0 {
		return strings.TrimSpace(rest[:cut])
	}
	return rest
}

func formatFakeTitle(locale, subject string, vague, hasImage bool) string {
	switch locale {
	case "zh-CN":
		if subject != "" {
			return "修复 " + subject + " 问题"
		}
		if hasImage {
			return "排查截图界面问题"
		}
		if vague {
			return "排查待定位异常"
		}
		return "更新项目逻辑"
	case "zh-TW":
		if subject != "" {
			return "修復 " + subject + " 問題"
		}
		if hasImage {
			return "排查截圖介面問題"
		}
		return "更新專案邏輯"
	case "ja":
		if subject != "" {
			return subject + " の修正"
		}
		if hasImage {
			return "画面スクリーンショットの調査"
		}
		if vague {
			return "報告された問題の調査"
		}
		return "タスクの調査と修正"
	case "ko":
		if subject != "" {
			return subject + " 문제 수정"
		}
		if hasImage {
			return "화면 스크린샷 문제 조사"
		}
		if vague {
			return "보고된 문제 원인 파악"
		}
		return "작업 조사 및 수정"
	case "de":
		if subject != "" {
			return "Fehler in " + subject + " beheben"
		}
		if hasImage {
			return "UI-Screenshot untersuchen"
		}
		if vague {
			return "Gemeldetes Problem untersuchen"
		}
		return "Projektlogik aktualisieren"
	default:
		if subject != "" {
			return "Fix " + subject + " issue"
		}
		if hasImage {
			return "Investigate UI screenshot"
		}
		if vague {
			return "Investigate reported issue"
		}
		return "Update project logic"
	}
}
