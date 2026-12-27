package kernel

import (
	"regexp"
	"strings"
)

var (
	// [label]: target, and a title.
	replyDefinition = regexp.MustCompile(`^ {0,3}\[([^\]\n]+)\]:[ \t]*(?:<([^>\n]*)>|(\S+))(?:[ \t]+(?:"[^"\n]*"|'[^'\n]*'|\([^)\n]*\)))?[ \t]*\r?\n?$`)
	webAddress      = regexp.MustCompile(`(?i)^(?:https?://|mailto:)`)
	// A target that may have spaces though Markdown says it may not, as the apps read it (parse.ts).
	localTarget = regexp.MustCompile(`(?i)^(?:/|~/|\.\.?/|file://|[a-z]:[\\/])`)
	htmlTag     = regexp.MustCompile(`^<[A-Za-z][^>]*>`)
	htmlTarget  = regexp.MustCompile(`(?i)\s(?:src|srcset|href|poster|data)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
)

// publishReply is a reply as it is published: a picture of this machine's named by its sha256,
// which picture gives ("" for one that is left out), and of a link only its words, unless it goes
// to the web. Code stays as written, and so does a path in the words themselves.
func publishReply(text string, picture func(target string) string) string {
	type block struct {
		text strings.Builder
		code bool
	}
	var blocks []*block
	add := func(line string, code bool) {
		if n := len(blocks); n == 0 || blocks[n-1].code != code {
			blocks = append(blocks, &block{code: code})
		}
		blocks[len(blocks)-1].text.WriteString(line)
	}
	defined := map[string]string{}
	fence := ""
	for line := range strings.SplitAfterSeq(text, "\n") {
		m := fenceLine.FindStringSubmatch(strings.TrimRight(line, "\r\n"))
		switch {
		case fence == "" && m != nil && (m[1][0] != '`' || !strings.Contains(m[2], "`")):
			fence = m[1]
			add(line, true)
		case fence != "":
			if m != nil && m[1][0] == fence[0] && len(m[1]) >= len(fence) && strings.TrimSpace(m[2]) == "" {
				fence = ""
			}
			add(line, true)
		default:
			if d := replyDefinition.FindStringSubmatch(line); d != nil && d[1][0] != '^' { // no footnote
				if target := d[2] + d[3]; !webAddress.MatchString(target) {
					defined[referenceKey(d[1])] = target
					continue
				}
			}
			add(line, false)
		}
	}
	var out strings.Builder
	for _, b := range blocks {
		if b.code {
			out.WriteString(b.text.String())
		} else {
			out.WriteString(publishProse(b.text.String(), defined, picture))
		}
	}
	return out.String()
}

func referenceKey(label string) string {
	return strings.ToLower(strings.Join(strings.Fields(label), " "))
}

// publishProse is publishReply for text with no block of code; defined is the targets on this
// machine that the reply's references name.
func publishProse(s string, defined map[string]string, picture func(string) string) string {
	type bracket struct {
		at    int // in out
		image bool
	}
	var open []bracket
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case c == '\\' && i+1 < len(s):
			out = append(out, s[i:i+2]...)
			i += 2
		case c == '`':
			end := codeSpanEnd(s, i)
			out = append(out, s[i:end]...)
			i = end
		case c == '<':
			tag := htmlTag.FindString(s[i:])
			if tag == "" {
				out = append(out, c)
				i++
				continue
			}
			out = append(out, htmlTarget.ReplaceAllStringFunc(tag, func(attr string) string {
				if m := htmlTarget.FindStringSubmatch(attr); webAddress.MatchString(m[1] + m[2] + m[3]) {
					return attr
				}
				return ""
			})...)
			i += len(tag)
		case c == '!' && i+1 < len(s) && s[i+1] == '[':
			open = append(open, bracket{len(out), true})
			out = append(out, "!["...)
			i += 2
		case c == '[':
			open = append(open, bracket{len(out), false})
			out = append(out, c)
			i++
		case c == '\n' && strings.HasPrefix(strings.TrimLeft(s[i+1:], " \t\r"), "\n"):
			open = open[:0] // a paragraph's end
			out = append(out, c)
			i++
		case c == ']' && len(open) > 0:
			b := open[len(open)-1]
			open = open[:len(open)-1]
			label := string(out[b.at+1:])
			if b.image {
				label = label[1:]
			}
			target, end, ok := inlineTarget(s, i+1)
			if !ok {
				var ref string
				if ref, end = referenceAt(s, i+1); ref == "" {
					ref = label
				}
				target, ok = defined[referenceKey(ref)]
			}
			switch {
			case !ok:
				out = append(out, c)
				i++
				continue
			case webAddress.MatchString(target):
				out = append(out, s[i:end]...)
			case b.image:
				out = append(out[:b.at], "!["+label+"]("+publishedImageScheme+picture(target)+")"...)
			default:
				out = append(out[:b.at], label...)
			}
			i = end
		default:
			out = append(out, c)
			i++
		}
	}
	return string(out)
}

// codeSpanEnd is where the span of code that starts at i ends, or its marks alone when nothing
// closes them.
func codeSpanEnd(s string, i int) int {
	marks := func(i int) int {
		n := i
		for n < len(s) && s[n] == '`' {
			n++
		}
		return n
	}
	start := marks(i)
	for j := start; j < len(s); {
		if s[j] != '`' {
			if s[j] == '\n' && strings.HasPrefix(s[j+1:], "\n") {
				break
			}
			j++
			continue
		}
		end := marks(j)
		if end-j == start-i {
			return end
		}
		j = end
	}
	return start
}

// inlineTarget is the target in the parentheses at i, less its title, and where they end.
func inlineTarget(s string, i int) (target string, end int, ok bool) {
	if i >= len(s) || s[i] != '(' {
		return "", 0, false
	}
	j := i + 1
	for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
		j++
	}
	marked := j < len(s) && s[j] == '<'
	from := j
	if marked {
		n := strings.IndexAny(s[j:], ">\n")
		if n < 0 || s[j+n] != '>' {
			return "", 0, false
		}
		target, j = s[j+1:j+n], j+n+1
	}
	for depth := 1; j < len(s) && s[j] != '\n'; j++ {
		switch s[j] {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth > 0 {
			continue
		}
		if marked {
			return target, j + 1, true
		}
		target = strings.TrimSpace(s[from:j])
		if sp := strings.IndexAny(target, " \t"); sp > 0 {
			if rest := strings.TrimSpace(target[sp:]); rest[0] == '"' || rest[0] == '\'' {
				target = target[:sp]
			} else if !localTarget.MatchString(target) {
				return "", 0, false // words, not a link
			}
		}
		return target, j + 1, true
	}
	return "", 0, false
}

// referenceAt is the label in the brackets at i, "" for none or empty ones, and where they end.
func referenceAt(s string, i int) (ref string, end int) {
	if i >= len(s) || s[i] != '[' {
		return "", i
	}
	n := strings.IndexAny(s[i+1:], "]\n")
	if n < 0 || s[i+1+n] != ']' {
		return "", i
	}
	return s[i+1 : i+1+n], i + n + 2
}
