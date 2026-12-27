package policy

import (
	"slices"
	"strings"
)

// ReadOnlyCommand reports whether a shell command line does nothing but read: every command
// of every pipe and list in it is one known to only read, with no argument that writes or runs
// something. It is for a side chat (docs/side-chat.md §7), where no one is asked about the
// rest, so what it cannot tell for certain (a variable, a substitution, a redirection to a
// file) is not read-only.
func ReadOnlyCommand(cmd string) bool {
	cmds, ok := shellWords(cmd)
	return ok && len(cmds) > 0 && !slices.ContainsFunc(cmds, func(words []shellWord) bool { return !readOnlyWords(words) })
}

// shellWord is one word of a command, its quotes taken off.
type shellWord struct {
	text string
	glob bool // an unquoted *, ? or [: it may stand for several words, unknown here
}

// shellWords splits a command line into its commands' words. ok is false when the line has
// anything in it whose meaning is not plain from its text.
func shellWords(line string) (cmds [][]shellWord, ok bool) {
	var words []shellWord
	var cur strings.Builder
	inWord, glob := false, false
	endWord := func() {
		if inWord {
			words = append(words, shellWord{cur.String(), glob})
		}
		cur.Reset()
		inWord, glob = false, false
	}
	endCmd := func() {
		endWord()
		if len(words) > 0 {
			cmds = append(cmds, words)
		}
		words = nil
	}
	for i := 0; i < len(line); {
		c := line[i]
		if !inWord {
			if n := harmlessRedirect(line[i:]); n > 0 {
				i += n
				continue
			}
		}
		switch c {
		case ' ', '\t', '\r':
			endWord()
		case '\n', ';', '|', '&':
			endCmd()
		case '\'':
			end := strings.IndexByte(line[i+1:], '\'')
			if end < 0 {
				return nil, false
			}
			cur.WriteString(line[i+1 : i+1+end])
			inWord = true
			i += end + 1
		case '"':
			inWord = true
			for i++; ; i++ {
				if i >= len(line) || line[i] == '`' || expands(line, i) {
					return nil, false
				}
				if line[i] == '"' {
					break
				}
				if line[i] == '\\' && i+1 < len(line) && strings.IndexByte("\\\"$`\n", line[i+1]) >= 0 {
					i++
				}
				cur.WriteByte(line[i])
			}
		case '\\':
			if i+1 >= len(line) {
				return nil, false
			}
			i++
			if line[i] != '\n' {
				cur.WriteByte(line[i])
				inWord = true
			}
		case '`', '(', ')', '{', '}', '<', '>':
			return nil, false
		case '#':
			if !inWord {
				return nil, false
			}
			cur.WriteByte(c)
		default:
			if expands(line, i) || (c == '$' && i+1 < len(line) && (line[i+1] == '\'' || line[i+1] == '"')) {
				return nil, false
			}
			glob = glob || c == '*' || c == '?' || c == '['
			cur.WriteByte(c)
			inWord = true
		}
		i++
	}
	endCmd()
	return cmds, true
}

// expands: the $ at line[i] stands for something else.
func expands(line string, i int) bool {
	if line[i] != '$' || i+1 >= len(line) {
		return false
	}
	c := line[i+1]
	return c == '_' || c == '{' || c == '(' || c == '[' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') || strings.IndexByte("@*#?!$-", c) >= 0
}

// harmlessRedirect is the length of a redirection that begins s and writes no file.
func harmlessRedirect(s string) int {
	for _, r := range []string{"2>&1", "2>/dev/null", "2> /dev/null", ">/dev/null", "> /dev/null", "1>/dev/null", "&>/dev/null"} {
		if strings.HasPrefix(s, r) && (len(s) == len(r) || strings.IndexByte(" \t\r\n;|&", s[len(r)]) >= 0) {
			return len(r)
		}
	}
	return 0
}

func readOnlyWords(words []shellWord) bool {
	if words[0].glob {
		return false
	}
	args := words[1:]
	has := func(bad func(string) bool) bool {
		return slices.ContainsFunc(args, func(w shellWord) bool { return bad(w.text) })
	}
	prefixed := func(prefixes ...string) bool {
		return has(func(a string) bool {
			return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(a, p) })
		})
	}
	globbed := slices.ContainsFunc(args, func(w shellWord) bool { return w.glob })
	switch words[0].text {
	case "ls", "cat", "head", "tail", "wc", "grep", "cd", "pwd", "echo", "true":
		return true
	case "rg":
		return !prefixed("--pre", "--hostname-bin")
	case "find":
		return !prefixed("-delete", "-exec", "-ok", "-fprint", "-fls")
	case "sort": // -o in any cluster of flags; a file name a glob finds might be one
		return !globbed && !prefixed("--o", "--compress") && !has(func(a string) bool {
			return strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "o")
		})
	case "uniq": // its second file is written
		files := 0
		for _, a := range args {
			if !strings.HasPrefix(a.text, "-") {
				files++
			}
		}
		return !globbed && files <= 1
	case "git":
		return readOnlyGit(args)
	}
	return false
}

func readOnlyGit(args []shellWord) bool {
	for len(args) > 0 {
		switch args[0].text {
		case "--no-pager":
			args = args[1:]
			continue
		case "-C":
			if len(args) < 2 || args[1].glob {
				return false
			}
			args = args[2:]
			continue
		}
		break
	}
	if len(args) == 0 {
		return false
	}
	rest := args[1:]
	switch args[0].text {
	case "status", "diff", "log", "show", "rev-parse", "blame", "ls-files":
		return !slices.ContainsFunc(rest, func(a shellWord) bool { // git takes a long option cut short
			return strings.HasPrefix(a.text, "--ou") || strings.HasPrefix(a.text, "--ext") || (a.glob && strings.HasPrefix(a.text, "-"))
		})
	case "branch":
		list := slices.ContainsFunc(rest, func(a shellWord) bool { return a.text == "--list" })
		return !slices.ContainsFunc(rest, func(a shellWord) bool {
			switch a.text {
			case "--list", "--show-current", "-a", "--all", "-r", "--remotes", "-v", "-vv":
				return false
			}
			return !list || strings.HasPrefix(a.text, "-")
		})
	}
	return false
}
