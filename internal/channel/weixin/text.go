package weixin

import (
	"regexp"
	"strings"
)

// WeChat shows a bot's text as it is: Her's Markdown is written out as plain text that reads
// well, with its marks taken off.

var (
	fence    = regexp.MustCompile("^\\s*```")
	heading  = regexp.MustCompile(`^\s{0,3}#{1,6}\s+`)
	bullet   = regexp.MustCompile(`^(\s*)[-*+]\s+`)
	quoteMk  = regexp.MustCompile(`^\s*>\s?`)
	rule     = regexp.MustCompile(`^\s*(?:(?:-\s*){3,}|(?:\*\s*){3,}|(?:_\s*){3,})$`)
	image    = regexp.MustCompile(`!\[([^\]]*)\]\(([^)\s]+)[^)]*\)`)
	link     = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)[^)]*\)`)
	strong   = regexp.MustCompile(`(\*\*|__)(\S(?:.*?\S)?)(\*\*|__)`)
	emph     = regexp.MustCompile(`(^|[^\w*])\*(\S(?:[^*]*?\S)?)\*`)
	strike   = regexp.MustCompile(`~~(.+?)~~`)
	codeSpan = regexp.MustCompile("`([^`]+)`")
)

// plain is Markdown as plain text.
func plain(md string) string {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	inCode := false
	for _, l := range lines {
		if fence.MatchString(l) {
			inCode = !inCode
			continue
		}
		if inCode {
			out = append(out, l)
			continue
		}
		if rule.MatchString(l) {
			out = append(out, "──────")
			continue
		}
		l = heading.ReplaceAllString(l, "")
		l = quoteMk.ReplaceAllString(l, "｜")
		l = bullet.ReplaceAllString(l, "${1}• ")
		l = image.ReplaceAllString(l, "$1")
		l = link.ReplaceAllStringFunc(l, func(s string) string {
			m := link.FindStringSubmatch(s)
			if m[1] == m[2] {
				return m[2]
			}
			return m[1] + "（" + m[2] + "）"
		})
		l = codeSpan.ReplaceAllString(l, "$1")
		l = strong.ReplaceAllString(l, "$2")
		l = emph.ReplaceAllString(l, "$1$2")
		l = strike.ReplaceAllString(l, "$1")
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
