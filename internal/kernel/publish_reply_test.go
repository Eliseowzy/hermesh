package kernel

import "testing"

func TestPublishReply(t *testing.T) {
	picture := func(target string) string {
		if target == "a.png" || target == "/tmp/a b.png" {
			return "SHA"
		}
		return ""
	}
	for in, want := range map[string]string{
		"plain":                                   "plain",
		"[the file](src/a.go#L12)":                "the file",
		"[a.go:12](/work/x/a.go:12), and":         "a.go:12, and",
		"[site](https://x.dev/a_(b) \"t\") end":   "[site](https://x.dev/a_(b) \"t\") end",
		"[mail](mailto:a@example.com)":            "[mail](mailto:a@example.com)",
		"[f](file:///work/x/a.go)":                "f",
		"[run](javascript:alert(1))":              "run",
		"[app](vscode://file/work/x/a.go)":        "app",
		"[here](#part)":                           "here",
		"[w](C:\\Users\\x\\a.go)":                 "w",
		"[spaced](/work/x/a b.go)":                "spaced",
		"[angle](<src/a b.go>)":                   "angle",
		"![p](a.png)":                             "![p](published-image:SHA)",
		"![p](a.png \"t\")":                       "![p](published-image:SHA)",
		"![p](/tmp/a b.png)":                      "![p](published-image:SHA)",
		"![p](</tmp/a b.png>)":                    "![p](published-image:SHA)",
		"![p](b.png)":                             "![p](published-image:)",
		"![p](published-image:abc)":               "![p](published-image:)",
		"![p](https://x.dev/p.png)":               "![p](https://x.dev/p.png)",
		"[![p](a.png)](src/a.go)":                 "![p](published-image:SHA)",
		"[![p](a.png)](https://x.dev)":            "[![p](published-image:SHA)](https://x.dev)",
		"**[a [b] c](x.go)**":                     "**a [b] c**",
		"[`x.go`](x.go)":                          "`x.go`",
		"`[a](b.go)` [a](b.go)":                   "`[a](b.go)` a",
		"``a`[a](b.go)`` [a](b.go)":               "``a`[a](b.go)`` a",
		"a ` [a](b.go)":                           "a ` a",
		"\\[a](b.go)":                             "\\[a](b.go)",
		"- [ ] todo (soon)\n- [x] done":           "- [ ] todo (soon)\n- [x] done",
		"list[0](a, b)":                           "list[0](a, b)",
		"```\n[a](b.go)\n```\n[a](b.go)":          "```\n[a](b.go)\n```\na",
		"~~~md\n```\n[a](b.go)\n~~~\n[a](b.go)":   "~~~md\n```\n[a](b.go)\n~~~\na",
		"```\n[a](b.go)":                          "```\n[a](b.go)",
		"[a][ref] [ref] [c][]\n\n[ref]: src/a.go": "a ref [c][]\n\n",
		"![p][shot]\n\n[shot]: <a.png> 'T'\nend":  "![p](published-image:SHA)\n\nend",
		"[a][web]\n\n[web]: https://x.dev":        "[a][web]\n\n[web]: https://x.dev",
		"x[^1]\n\n[^1]: note":                     "x[^1]\n\n[^1]: note",
		`<img src="/work/x/a.png" alt="p">`:       `<img alt="p">`,
		`<a href='https://x.dev'>x</a>`:           `<a href='https://x.dev'>x</a>`,
		"a < b [c](d.go) > e":                     "a < b c > e",
		"[open\n\nnext](a.go)":                    "[open\n\nnext](a.go)",
		"[两个](docs/说明.md)和 ![图](a.png)":           "两个和 ![图](published-image:SHA)",
		"\\":  "\\",
		"[](": "[](",
		"![":  "![",
	} {
		if got := publishReply(in, picture); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
}
