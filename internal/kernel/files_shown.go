package kernel

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/net/html"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/vcs"
)

// What a person a session is shared with reads of its files (docs/collaboration.md
// §4.4.6): those the conversation shows, and no others. The agent's replies and plans
// point at them, the session changed them, or a page or document among these embeds
// them. The person names a path; whether it is shown is worked out here, from the
// session as this machine keeps it. A message a person sends points at nothing: they
// wrote it.

const (
	// The pages and documents looked into for what they embed, at most.
	maxEmbeddingDocs = 60
	// How long what they embed is remembered: a page asks for its pictures at once.
	embedsFor = 10 * time.Second
	// A reply streams a little ahead of what is stored of it (twice a second).
	replyStoredIn = 600 * time.Millisecond
)

// errFileNotShown says the same of every path, there or not: no telling what the folder holds.
var errFileNotShown = connect.NewError(connect.CodePermissionDenied, errors.New("not a file this conversation shows"))

type shownFiles struct {
	e *Engine
	p *Principal
	s *filesScope
	// The files pointed at or changed, by key.
	keys map[string]bool
	// The pages and documents among them, within the folder, those of the turn read first.
	docs []string
	// Whether the turn runs: what is stored of its reply lags what the person sees of it.
	running bool
	// Whether the folder's changes since the last turn were added to keys.
	diffed bool
}

// showTo keeps a scope to what the session shows p.
func (e *Engine) showTo(p *Principal, s *filesScope) error {
	v := &shownFiles{e: e, p: p, s: s}
	if r, err := e.st.Run(s.runID); err == nil && r.GetSessionId() == s.sessionID {
		switch r.GetStatus() {
		case sessionv1.RunStatus_RUN_STATUS_PREPARING, sessionv1.RunStatus_RUN_STATUS_RUNNING, sessionv1.RunStatus_RUN_STATUS_WAITING_REQUEST:
			v.running = true
		}
	}
	s.person = true
	for _, m := range s.members {
		m.s.person = true
	}
	s.shown = v
	return v.load()
}

// load reads what the conversation points at and the session's turns changed.
func (v *shownFiles) load() error {
	items, err := v.e.st.TurnItems(v.s.sessionID)
	if err != nil {
		return err
	}
	cps, err := v.e.st.Checkpoints(v.s.sessionID)
	if err != nil {
		return err
	}
	v.keys, v.docs = map[string]bool{}, nil
	var ofTurn, rest []string
	add := func(p, runID string) {
		key, rel := v.key(p)
		if key == "" || v.keys[key] {
			return
		}
		v.keys[key] = true
		if rel == "" || !isOutsideArtifactDocExt(rel) {
			return
		}
		if runID == v.s.runID {
			ofTurn = append(ofTurn, rel)
		} else {
			rest = append(rest, rel)
		}
	}
	for _, it := range slices.Backward(items) {
		switch it.GetKind() {
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE, sessionv1.TurnItemKind_TURN_ITEM_KIND_PROPOSED_PLAN:
			for _, p := range replyPaths(it.GetText()) {
				add(p, it.GetRunId())
			}
		}
	}
	for _, c := range slices.Backward(cps) {
		if c.GetRunOrdinal() > 0 { // the first is the folder as the session found it
			v.addChanged(c.GetFiles(), func(p string) { add(p, c.GetRunId()) })
		}
	}
	v.docs = append(ofTurn, rest...)
	return nil
}

// addChanged adds files as a diff names them: from the repository's root.
func (v *shownFiles) addChanged(files []*sessionv1.CheckpointFile, add func(string)) {
	for _, f := range files {
		if p, ok := strings.CutPrefix(f.GetPath(), v.s.prefix); ok {
			add(p)
		}
	}
}

// key is what a path names, however it is written, and the path within the folder when
// it is inside; "" for the folder itself and for Git's own files.
func (v *shownFiles) key(asked string) (key, rel string) {
	rel, abs, ok := v.s.rel(asked)
	if !ok {
		return "outside\x00" + abs, ""
	}
	if rel == "" || slices.ContainsFunc(strings.Split(rel, "/"), func(x string) bool { return strings.EqualFold(x, ".git") }) {
		return "", ""
	}
	return "inside\x00" + rel, rel
}

// has reports whether the session shows the file a path names. With no limit (v nil: not
// a person's scope), it shows them all.
func (v *shownFiles) has(ctx context.Context, asked string) bool {
	if v == nil {
		return true
	}
	key, rel := v.key(asked)
	if key == "" {
		return false
	}
	if v.keys[key] {
		return true
	}
	if rel == "" {
		return false
	}
	if embeddable(rel) && v.embeds(ctx)[rel] {
		return true
	}
	// Changed since the last turn ended: in the diff the person sees (GetDiff).
	if v.s.runID == "" && !v.s.gone && !v.diffed {
		v.diffed = true
		if d, err := v.e.GetDiff(ctx, v.p, &sessionv1.GetDiffRequest{SessionId: v.s.sessionID, StatOnly: true}); err == nil {
			v.addChanged(d.GetFiles(), func(p string) {
				if k, _ := v.key(p); k != "" {
					v.keys[k] = true
				}
			})
		}
	}
	return v.keys[key]
}

// shows is has, for one path a person asks to read: again once what they may have seen of
// the running turn's reply is stored.
func (v *shownFiles) shows(ctx context.Context, asked string) bool {
	return v.has(ctx, asked) || v.running && v.catchUp(ctx) == nil && v.has(ctx, asked)
}

// catchUp waits for the running turn's reply to be stored as the person sees it.
func (v *shownFiles) catchUp(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(replyStoredIn):
	}
	return v.load()
}

// resolveShown is ResolveFiles for a person. A path that is not shown, or a folder, which
// a person does not browse, answers as one outside, whatever is there.
func (e *Engine) resolveShown(ctx context.Context, s *filesScope, paths []string) (*sessionv1.ResolveFilesResponse, error) {
	split := func() (shown []string, at []int) {
		for i, p := range paths {
			if s.shown.has(ctx, p) {
				shown, at = append(shown, p), append(at, i)
			}
		}
		return shown, at
	}
	shown, at := split()
	if len(shown) < len(paths) && s.shown.running {
		if err := s.shown.catchUp(ctx); err != nil {
			return nil, err
		}
		shown, at = split()
	}
	got, err := e.resolveFiles(ctx, s, shown)
	if err != nil {
		return nil, s.told(err)
	}
	// Not the folder's place on this machine.
	out := &sessionv1.ResolveFilesResponse{FolderGone: got.GetFolderGone()}
	for _, p := range paths {
		out.Files = append(out.Files, &sessionv1.ResolvedFile{Asked: p, Path: p, Kind: sessionv1.FileRefKind_FILE_REF_KIND_OUTSIDE})
	}
	for i, f := range got.GetFiles() {
		switch f.GetKind() {
		case sessionv1.FileRefKind_FILE_REF_KIND_FILE, sessionv1.FileRefKind_FILE_REF_KIND_MISSING:
			if _, rel := s.shown.key(f.GetAsked()); rel == "" {
				f.Path = f.GetAsked()
			}
			out.Files[at[i]] = f
		}
	}
	return out, nil
}

// told is an error as the caller may know it: a person, not this machine's paths.
func (s *filesScope) told(err error) error {
	var c *connect.Error
	if err == nil || s.shown == nil || errors.As(err, &c) {
		return err
	}
	return errFileMissing
}

// hides reports whether a file of the folder is the owner's alone to read: one Git ignores
// (a .env), by its name or by what a link there points to; with no Git to say, to a person,
// a hidden one.
func (s *filesScope) hides(ctx context.Context, names ...string) bool {
	for _, rel := range slices.Compact(names) {
		if s.gitDir == s.folder {
			if vcs.Ignored(ctx, s.folder, rel) {
				return true
			}
		} else if s.person && hiddenPath(rel) {
			return true
		}
	}
	return false
}

func hiddenPath(rel string) bool {
	return slices.ContainsFunc(strings.Split(rel, "/"), func(x string) bool { return strings.HasPrefix(x, ".") })
}

// embeddable: what a page or document takes in by itself, not a file it links to.
func embeddable(rel string) bool {
	switch strings.ToLower(path.Ext(rel)) {
	case ".css", ".js", ".mjs", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".svg", ".ico",
		".woff", ".woff2", ".ttf", ".otf", ".mp4", ".webm", ".mp3", ".wav", ".m4a", ".ogg":
		return !hiddenPath(rel)
	}
	return false
}

type embedsEntry struct {
	once sync.Once
	at   time.Time
	rels map[string]bool
}

// fileEmbeds remembers what a session's pages embed, by session and turn.
type fileEmbeds struct {
	mu sync.Mutex
	by map[string]*embedsEntry
}

// embeds is every file the shown pages and documents embed, and their style sheets.
func (v *shownFiles) embeds(ctx context.Context) map[string]bool {
	if len(v.docs) == 0 {
		return nil
	}
	c := &v.e.embeds
	docs := v.docs[:min(len(v.docs), maxEmbeddingDocs)]
	key := v.s.sessionID + "\x00" + v.s.runID + "\x00" + strings.Join(docs, "\x00")
	c.mu.Lock()
	for k, x := range c.by {
		if time.Since(x.at) > embedsFor {
			delete(c.by, k)
		}
	}
	x := c.by[key]
	if x == nil {
		x = &embedsEntry{at: time.Now()}
		if c.by == nil {
			c.by = map[string]*embedsEntry{}
		}
		c.by[key] = x
	}
	c.mu.Unlock()
	x.once.Do(func() {
		// Its other readers wait for this one: not ended by its caller leaving.
		ctx, rels := context.WithoutCancel(ctx), map[string]bool{}
		for _, doc := range docs {
			for _, rel := range v.embeddedIn(ctx, doc) {
				if rels[rel] {
					continue
				}
				rels[rel] = true
				if strings.EqualFold(path.Ext(rel), ".css") {
					for _, r := range v.embeddedIn(ctx, rel) {
						rels[r] = true
					}
				}
			}
		}
		x.rels = rels
	})
	return x.rels
}

func (v *shownFiles) embeddedIn(ctx context.Context, doc string) []string {
	s, asked, _ := v.s.route(doc)
	f, err := v.e.fileSource(ctx, s, asked)
	if err != nil || f.size > maxFileText {
		return nil
	}
	data, err := f.bytes(ctx, v.e, s)
	if err != nil {
		return nil
	}
	var out []string
	for _, ref := range embeddedRefs(doc, data) {
		if rel := besideDoc(doc, ref); rel != "" && embeddable(rel) {
			out = append(out, rel)
		}
	}
	return out
}

// besideDoc is a reference within the folder, from the document it is in; "" for one that
// is not a file there (an address, an absolute path, one that climbs out).
func besideDoc(doc, ref string) string {
	u, err := url.Parse(strings.TrimSpace(ref))
	if err != nil || u.Scheme != "" || u.Host != "" || u.Path == "" || strings.HasPrefix(u.Path, "/") {
		return ""
	}
	rel := path.Join(path.Dir(doc), filepath.ToSlash(u.Path))
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return ""
	}
	return rel
}

var (
	cssRefs       = regexp.MustCompile(`(?i)url\(\s*['"]?([^'")]+?)['"]?\s*\)|@import\s+['"]([^'"]+)['"]`)
	markdownImage = regexp.MustCompile(`!\[[^\]\n]*\]\(\s*(?:<([^>\n]+)>|([^)\s]+))`)
)

func matches(re *regexp.Regexp, text []byte) []string {
	var out []string
	for _, m := range re.FindAllSubmatch(text, -1) {
		out = append(out, string(m[1])+string(m[2])) // one of the two
	}
	return out
}

// embeddedRefs is what a page, document or style sheet embeds, as it writes it: pictures,
// styles, scripts, media. Not what it links to.
func embeddedRefs(name string, data []byte) []string {
	if strings.EqualFold(path.Ext(name), ".css") {
		return matches(cssRefs, data)
	}
	var out []string
	if isMarkdownExt(name) {
		out = matches(markdownImage, data)
	}
	inStyle := false
	for z := html.NewTokenizer(bytes.NewReader(data)); ; {
		switch z.Next() {
		case html.ErrorToken:
			return out
		case html.TextToken:
			if inStyle {
				out = append(out, matches(cssRefs, z.Raw())...)
			}
		case html.EndTagToken:
			inStyle = false
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			inStyle = t.Data == "style" && t.Type == html.StartTagToken
			for _, a := range t.Attr {
				switch {
				case a.Key == "src", a.Key == "poster", a.Key == "data" && t.Data == "object",
					a.Key == "href" && (t.Data == "link" || t.Data == "image"):
					out = append(out, a.Val)
				case a.Key == "srcset":
					for one := range strings.SplitSeq(a.Val, ",") {
						if f := strings.Fields(one); len(f) > 0 {
							out = append(out, f[0])
						}
					}
				case a.Key == "style":
					out = append(out, matches(cssRefs, []byte(a.Val))...)
				}
			}
		}
	}
}

var (
	fenceLine = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
	// Lines at a path's end, as the apps read them (her-client refs.ts): `:42`, `:42:7`, `:42-60`, `#L42-L60`.
	pathLines     = regexp.MustCompile(`(?::\d+(?::\d+|-\d+)?|#L\d+(?:C\d+)?(?:-L?\d+(?:C\d+)?)?)$`)
	linkReference = regexp.MustCompile(`(?m)^ {0,3}\[[^\]\n]+\]:[ \t]*(?:<([^>\n]+)>|(\S+))`)
)

// replyPaths is every path a reply points at: a link's or picture's target, or a span of
// inline code, read as the apps read them. Some name no file; that is for the reader to
// find out. A block of code points at nothing.
func replyPaths(text string) []string {
	var kept []string
	fence := ""
	for line := range strings.SplitSeq(text, "\n") {
		m := fenceLine.FindStringSubmatch(line)
		switch {
		case fence == "" && m != nil && (m[1][0] != '`' || !strings.Contains(m[2], "`")):
			fence = m[1]
		case fence == "":
			kept = append(kept, line)
		case m != nil && m[1][0] == fence[0] && len(m[1]) >= len(fence) && strings.TrimSpace(m[2]) == "":
			fence = ""
		}
	}
	text = strings.Join(kept, "\n")
	var out []string
	add := func(raw string, link bool) {
		if p := replyPath(raw, link); p != "" {
			out = append(out, p)
		}
	}
	scanReply(text, add)
	for _, ref := range matches(linkReference, []byte(text)) {
		add(ref, true)
	}
	return out
}

// replyPath is the path a link's or picture's target names (link), or a span of inline code;
// "" for an address or a place in the same text.
func replyPath(raw string, link bool) string {
	t := strings.TrimSpace(raw)
	if t == "" || strings.HasPrefix(t, "#") || strings.Contains(t, "://") && !strings.HasPrefix(strings.ToLower(t), "file:") {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(t), "file:") {
		p, ok := parseFileURI(t)
		if !ok {
			return ""
		}
		return pathLines.ReplaceAllString(p, "")
	}
	p := pathLines.ReplaceAllString(t, "")
	if link {
		if p == t { // a fragment that is not lines is a place in the file
			p, _, _ = strings.Cut(p, "#")
		}
		if d, err := url.PathUnescape(p); err == nil {
			p = d
		}
	}
	return p
}
