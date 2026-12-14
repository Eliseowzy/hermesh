package telegram

import (
	"strings"
	"testing"

	"github.com/hermeshai/hermesh/internal/channel/channeltest"
)

func TestConformance(t *testing.T) {
	channeltest.Run(t, func(t *testing.T) channeltest.Harness { return newFake(t) })
}

func TestMarkdownToHTML(t *testing.T) {
	for _, tc := range []struct{ md, want string }{
		{"**好的**，马上", "<b>好的</b>，马上"},
		{"用 `a<b` 比较", "用 <code>a&lt;b</code> 比较"},
		{"# 标题\n正文", "<b>标题</b>\n正文"},
		{"- 一\n- 二", "• 一\n• 二"},
		{"看 [文档](https://example.com/a?b=1&c=2)", `看 <a href="https://example.com/a?b=1&amp;c=2">文档</a>`},
		{"*斜体* 和 snake_case_name", "<i>斜体</i> 和 snake_case_name"},
		{"~~删掉~~", "<s>删掉</s>"},
		{"> 引用\n下文", "<blockquote>引用</blockquote>\n下文"},
		{"```go\nif a < b {}\n```", `<pre><code class="language-go">if a &lt; b {}</code></pre>`},
		{"a & b <c>", "a &amp; b &lt;c&gt;"},
	} {
		got := split(tc.md, maxText)
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("%q → %q, want %q", tc.md, got, tc.want)
		}
	}
}

func TestLongTextSplitsBetweenBlocks(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 400; i++ {
		b.WriteString("这是第一段里比较长的一句话，用来把消息撑长。\n\n")
	}
	b.WriteString("```\n" + strings.Repeat("code line\n", 900) + "```\n")
	parts := split(b.String(), maxText)
	if len(parts) < 3 {
		t.Fatalf("%d parts", len(parts))
	}
	for i, p := range parts {
		if length(p) > maxText {
			t.Errorf("part %d is %d long", i, length(p))
		}
		if strings.Count(p, "<pre>") != strings.Count(p, "</pre>") {
			t.Errorf("part %d leaves a code block open", i)
		}
	}
}

func TestMentionsWrittenOut(t *testing.T) {
	text := "@her_test_bot 看看 Bob 的\n第二行"
	got, mentions := writeOut(text, []entity{
		{Type: "mention", Offset: 0, Length: 13},
		{Type: "text_mention", Offset: 17, Length: 3, User: &tgUser{ID: 5, FirstName: "Bob"}},
	}, "7000", "her_test_bot")
	if !mentions || got != "看看 @Bob 的\n第二行" {
		t.Fatalf("%q %v", got, mentions)
	}
	if got, m := writeOut("没有提到\n两行", nil, "7000", "her_test_bot"); m || got != "没有提到\n两行" {
		t.Fatalf("%q %v", got, m)
	}
	if got, m := writeOut("/status@her_test_bot", []entity{{Type: "bot_command", Offset: 0, Length: 20}}, "7000", "her_test_bot"); !m || got != "/status" {
		t.Fatalf("%q %v", got, m)
	}
}
