package telegram

import (
	"html"
	"regexp"
	"strings"
	"unicode/utf16"
)

// Telegram shows a subset of HTML (b, i, s, u, code, pre, a, blockquote); Her writes Markdown.
// The text is cut into blocks first (paragraphs, fenced code), so that a long one is split where
// no tag is open.

// withTitle is the text with its heading, bold, on the first line.
func withTitle(title, text string) string {
	switch {
	case title == "":
		return text
	case strings.TrimSpace(text) == "":
		return "**" + title + "**"
	}
	return "**" + title + "**\n" + text
}

// length is how long Telegram counts a message: UTF-16 units of the text it shows. The markup is
// counted too, which leaves room.
func length(s string) int { return len(utf16.Encode([]rune(s))) }

// split is Markdown as HTML messages of at most limit each, cut between paragraphs, then lines,
// then anywhere; a code block cut in two is closed and opened again.
func split(md string, limit int) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			out = append(out, s)
		}
		cur.Reset()
	}
	add := func(h string) {
		if cur.Len() > 0 && length(cur.String())+2+length(h) > limit {
			flush()
		}
		if cur.Len() > 0 {
			cur.WriteString("\n\n")
		}
		cur.WriteString(h)
	}
	for _, b := range blocks(md) {
		h := b.html()
		if length(h) <= limit {
			add(h)
			continue
		}
		for _, piece := range b.cut(limit) {
			add(piece.html())
		}
	}
	flush()
	if len(out) == 0 {
		out = []string{"…"}
	}
	return out
}

// block is a paragraph of Markdown, or a fenced code block.
type block struct {
	text string
	code bool
	lang string
}

func blocks(md string) []block {
	var out []block
	var para []string
	endPara := func() {
		if s := strings.TrimSpace(strings.Join(para, "\n")); s != "" {
			out = append(out, block{text: s})
		}
		para = nil
	}
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if fence, ok := strings.CutPrefix(strings.TrimSpace(line), "```"); ok {
			endPara()
			var code []string
			for i++; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "```"); i++ {
				code = append(code, lines[i])
			}
			out = append(out, block{text: strings.Join(code, "\n"), code: true, lang: strings.TrimSpace(fence)})
			continue
		}
		if strings.TrimSpace(line) == "" {
			endPara()
			continue
		}
		para = append(para, line)
	}
	endPara()
	return out
}

func (b block) html() string {
	if b.code {
		if b.lang != "" {
			return `<pre><code class="language-` + html.EscapeString(b.lang) + `">` + html.EscapeString(b.text) + "</code></pre>"
		}
		return "<pre>" + html.EscapeString(b.text) + "</pre>"
	}
	lines := strings.Split(b.text, "\n")
	var out []string
	var quote []string
	endQuote := func() {
		if quote != nil {
			out = append(out, "<blockquote>"+strings.Join(quote, "\n")+"</blockquote>")
			quote = nil
		}
	}
	for _, l := range lines {
		if q, ok := strings.CutPrefix(l, ">"); ok {
			quote = append(quote, inline(strings.TrimPrefix(q, " ")))
			continue
		}
		endQuote()
		out = append(out, line(l))
	}
	endQuote()
	return strings.Join(out, "\n")
}

var (
	heading = regexp.MustCompile(`^\s{0,3}#{1,6}\s+(.*?)\s*#*\s*$`)
	bullet  = regexp.MustCompile(`^(\s*)[-*+]\s+(.*)$`)
	rule    = regexp.MustCompile(`^\s{0,3}([-*_])(\s*[-*_]){2,}\s*$`)
)

// line is one line of a paragraph: a heading is bold, a bullet a •.
func line(l string) string {
	if m := heading.FindStringSubmatch(l); m != nil {
		return "<b>" + inline(m[1]) + "</b>"
	}
	if rule.MatchString(l) {
		return "──────"
	}
	if m := bullet.FindStringSubmatch(l); m != nil {
		return m[1] + "• " + inline(m[2])
	}
	return inline(l)
}

var (
	codeSpan = regexp.MustCompile("`([^`\n]+)`")
	link     = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^)\s]+)\)`)
	bold     = regexp.MustCompile(`\*\*([^*\n]+?)\*\*|__([^_\n]+?)__`)
	strike   = regexp.MustCompile(`~~([^~\n]+?)~~`)
	italic   = regexp.MustCompile(`(^|[^\p{L}\p{N}*])\*([^*\s][^*\n]*?)\*($|[^\p{L}\p{N}*])|(^|[^\p{L}\p{N}_])_([^_\s][^_\n]*?)_($|[^\p{L}\p{N}_])`)
)

// inline is a line's spans as HTML: code first, which nothing inside changes, then links and
// emphasis on the escaped rest.
func inline(s string) string {
	var out strings.Builder
	for {
		loc := codeSpan.FindStringSubmatchIndex(s)
		if loc == nil {
			out.WriteString(emphasis(s))
			return out.String()
		}
		out.WriteString(emphasis(s[:loc[0]]))
		out.WriteString("<code>" + html.EscapeString(s[loc[2]:loc[3]]) + "</code>")
		s = s[loc[1]:]
	}
}

func emphasis(s string) string {
	// Links are taken out before escaping, so that their address keeps its characters.
	var out strings.Builder
	for {
		loc := link.FindStringSubmatchIndex(s)
		if loc == nil {
			out.WriteString(marks(html.EscapeString(s)))
			return out.String()
		}
		out.WriteString(marks(html.EscapeString(s[:loc[0]])))
		out.WriteString(`<a href="` + html.EscapeString(s[loc[4]:loc[5]]) + `">` + marks(html.EscapeString(s[loc[2]:loc[3]])) + "</a>")
		s = s[loc[1]:]
	}
}

func marks(s string) string {
	s = bold.ReplaceAllStringFunc(s, func(m string) string {
		g := bold.FindStringSubmatch(m)
		return "<b>" + g[1] + g[2] + "</b>"
	})
	s = strike.ReplaceAllString(s, "<s>$1</s>")
	return italic.ReplaceAllString(s, "$1$4<i>$2$5</i>$3$6")
}

// cut is a block too long for one message, as smaller ones: by lines, then by characters.
func (b block) cut(limit int) []block {
	room := limit - 64 // for the tags around each piece
	var out []block
	var cur []string
	size := 0
	for _, l := range strings.Split(b.text, "\n") {
		for length(l) > room {
			r := []rune(l)
			n := min(len(r), room/2) // a character is at most two units
			if size > 0 {
				out = append(out, block{text: strings.Join(cur, "\n"), code: b.code, lang: b.lang})
				cur, size = nil, 0
			}
			out = append(out, block{text: string(r[:n]), code: b.code, lang: b.lang})
			l = string(r[n:])
		}
		// Escaping can make a line longer; twice its length is the most.
		if size+2*length(l)+1 > room && size > 0 {
			out = append(out, block{text: strings.Join(cur, "\n"), code: b.code, lang: b.lang})
			cur, size = nil, 0
		}
		cur = append(cur, l)
		size += 2*length(l) + 1
	}
	if len(cur) > 0 {
		out = append(out, block{text: strings.Join(cur, "\n"), code: b.code, lang: b.lang})
	}
	return out
}
