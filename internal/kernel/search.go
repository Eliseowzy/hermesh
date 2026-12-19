package kernel

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
)

const (
	defaultSearchLimit   = 20
	maxSearchLimit       = 50
	maxMatchesPerSession = 3
	snippetBeforeRunes   = 40
	snippetAfterRunes    = 120
)

type searchSegment struct {
	turn uint32
	kind string // "title", "branch", "user", "assistant", "question", "error", "file"
	text string
}

func basicSessionCopy(s *sessionv1.Session) *sessionv1.Session {
	if s == nil {
		return nil
	}
	keepRef := isHerConversation(s)
	if s.Result == "" && (keepRef || s.ProviderSessionRef == "") && s.GetProgress().GetLastMessageExcerpt() == "" {
		return s
	}
	b := proto.Clone(s).(*sessionv1.Session)
	b.Result = ""
	if !keepRef {
		b.ProviderSessionRef = ""
	}
	if b.Progress != nil {
		b.Progress.LastMessageExcerpt = ""
	}
	return b
}

func (e *Engine) SearchSessions(ctx context.Context, p *Principal, req *sessionv1.SearchSessionsRequest) (*sessionv1.SearchSessionsResponse, error) {
	if p == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing principal"))
	}
	if err := denyPersonPrincipal(p); err != nil {
		return nil, err
	}
	rawQuery := strings.TrimSpace(req.GetQuery())
	if rawQuery == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("query is required"))
	}
	terms := strings.Fields(strings.ToLower(rawQuery))
	if len(terms) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("query is required"))
	}

	limit := int(req.GetLimit())
	if limit <= 0 {
		limit = defaultSearchLimit
	} else if limit > maxSearchLimit {
		limit = maxSearchLimit
	}

	var since time.Time
	if req.GetSince() != nil {
		since = req.GetSince().AsTime()
	}

	candidates, err := e.st.QuerySessions(store.SessionFilter{
		ProjectID:       req.GetProjectId(),
		Since:           since,
		IncludeArchived: req.GetIncludeArchived(),
	})
	if err != nil {
		return nil, err
	}

	var visible []*sessionv1.Session
	for _, s := range candidates {
		if p.canViewSession(s) {
			visible = append(visible, s)
		}
	}
	slices.SortFunc(visible, func(a, b *sessionv1.Session) int {
		if c := b.GetUpdatedAt().AsTime().Compare(a.GetUpdatedAt().AsTime()); c != 0 {
			return c
		}
		return strings.Compare(b.GetSessionId(), a.GetSessionId())
	})

	var hits []*sessionv1.SessionSearchHit
	for _, sess := range visible {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		segs := e.collectSearchSegments(sess)
		matches := matchSessionSegments(segs, terms)
		if len(matches) == 0 {
			continue
		}
		hits = append(hits, &sessionv1.SessionSearchHit{
			Session: basicSessionCopy(sess),
			Matches: matches,
		})
		if len(hits) >= limit {
			break
		}
	}
	return &sessionv1.SearchSessionsResponse{Hits: hits}, nil
}

func (e *Engine) collectSearchSegments(sess *sessionv1.Session) []searchSegment {
	var segs []searchSegment
	add := func(turn uint32, kind, text string) {
		norm := strings.Join(strings.Fields(text), " ")
		if norm == "" {
			return
		}
		if slices.ContainsFunc(segs, func(s searchSegment) bool {
			return s.turn == turn && s.kind == kind && s.text == norm
		}) {
			return
		}
		segs = append(segs, searchSegment{turn: turn, kind: kind, text: norm})
	}

	add(0, "title", sess.GetTitle())
	if br := strings.TrimSpace(cmp.Or(sess.GetBranch(), sess.GetWorkspaceStrategy().GetBranch())); br != "" && br != "hermesh/"+sess.GetSessionId() {
		add(0, "branch", br)
	}

	runs, _ := e.st.Runs(sess.SessionId)
	runOrd := make(map[string]uint32, len(runs))
	runByOrd := make(map[uint32]*sessionv1.Run, len(runs))
	for _, r := range runs {
		runOrd[r.RunId] = r.Ordinal
		runByOrd[r.Ordinal] = r
	}

	reqs, _ := e.st.RuntimeRequests(sess.SessionId)
	reqByID := make(map[string]*sessionv1.RuntimeRequest, len(reqs))
	for _, rq := range reqs {
		reqByID[rq.RequestId] = rq
	}

	items, _ := e.st.SearchableTurnItems(sess.SessionId)
	hasUserItem := make(map[string]bool, len(runs))
	var lastAssistantText string
	for _, it := range items {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE {
			hasUserItem[it.RunId] = true
		}
	}
	for _, r := range runs {
		if !hasUserItem[r.RunId] && strings.TrimSpace(r.Prompt) != "" {
			add(r.Ordinal, "user", r.Prompt)
		}
	}

	filesByTurn := map[uint32][]string{}
	var fileTurns []uint32
	for _, it := range items {
		turn := runOrd[it.RunId]
		switch it.Kind {
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE,
			sessionv1.TurnItemKind_TURN_ITEM_KIND_MESSAGE_RECEIVED:
			var b strings.Builder
			b.WriteString(it.Text)
			for _, att := range it.Attachments {
				if att.Name != "" {
					b.WriteByte(' ')
					b.WriteString(att.Name)
				}
			}
			add(turn, "user", b.String())
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE,
			sessionv1.TurnItemKind_TURN_ITEM_KIND_PROPOSED_PLAN,
			sessionv1.TurnItemKind_TURN_ITEM_KIND_MESSAGE_SENT:
			add(turn, "assistant", it.Text)
			if strings.TrimSpace(it.Text) != "" {
				lastAssistantText = strings.Join(strings.Fields(it.Text), " ")
			}
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_FILE_CHANGE:
			if fp := strings.TrimSpace(it.FilePath); fp != "" {
				if _, ok := filesByTurn[turn]; !ok {
					fileTurns = append(fileTurns, turn)
				}
				if !slices.Contains(filesByTurn[turn], fp) {
					filesByTurn[turn] = append(filesByTurn[turn], fp)
				}
			}
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_RUNTIME_REQUEST:
			rq := reqByID[it.RequestId]
			if rq != nil && rq.Kind == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT {
				var parts []string
				for _, q := range rq.GetUserInput().GetQuestions() {
					if q.Header != "" {
						parts = append(parts, q.Header)
					}
					if q.Text != "" {
						parts = append(parts, q.Text)
					}
				}
				for _, ans := range rq.ResolvedAnswers {
					parts = append(parts, ans.SelectedOptions...)
					if ans.CustomText != "" {
						parts = append(parts, ans.CustomText)
					}
				}
				add(turn, "question", strings.Join(parts, " "))
			}
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_ERROR:
			msg := strings.TrimSpace(it.Text)
			if fm := strings.TrimSpace(it.GetFailure().GetMessage()); fm != "" && !strings.Contains(msg, fm) {
				msg = strings.TrimSpace(msg + " " + fm)
			}
			add(turn, "error", msg)
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_TOOL_CALL,
			sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION:
			if it.Status == "failed" || it.ExitCode != 0 {
				hdr := cmp.Or(it.Command, it.ToolName, it.FilePath)
				add(turn, "error", hdr+": "+it.Output)
			}
		}
	}
	for _, turn := range fileTurns {
		add(turn, "file", strings.Join(filesByTurn[turn], " "))
	}

	for _, r := range runs {
		errMsg := strings.TrimSpace(cmp.Or(r.GetFailure().GetMessage(), r.ErrorMessage))
		if errMsg != "" {
			add(r.Ordinal, "error", errMsg)
		}
	}
	if res := strings.Join(strings.Fields(sess.GetResult()), " "); res != "" && res != lastAssistantText {
		add(sess.GetProgress().GetTurnCount(), "assistant", res)
	}
	if sessErr := strings.TrimSpace(cmp.Or(sess.GetProgress().GetLastFailure().GetMessage(), sess.GetError())); sessErr != "" {
		add(sess.GetProgress().GetTurnCount(), "error", sessErr)
	}
	return segs
}

func matchSessionSegments(segs []searchSegment, terms []string) []*sessionv1.SessionSearchMatch {
	if len(segs) == 0 || len(terms) == 0 {
		return nil
	}
	type cand struct {
		seg       searchSegment
		matched   []bool
		hitCount  int
		firstTerm string
	}
	seenAny := make([]bool, len(terms))
	var cands []cand
	for _, s := range segs {
		lower := strings.ToLower(s.text)
		var m []bool
		hits := 0
		firstTerm := ""
		for ti, term := range terms {
			if strings.Contains(lower, term) {
				if m == nil {
					m = make([]bool, len(terms))
				}
				m[ti] = true
				seenAny[ti] = true
				hits++
				if firstTerm == "" {
					firstTerm = term
				}
			}
		}
		if hits > 0 {
			cands = append(cands, cand{seg: s, matched: m, hitCount: hits, firstTerm: firstTerm})
		}
	}
	for _, ok := range seenAny {
		if !ok {
			return nil
		}
	}

	covered := make([]bool, len(terms))
	used := make([]bool, len(cands))
	var picked []cand

	kindRank := func(kind string) int {
		switch kind {
		case "user":
			return 4
		case "error":
			return 3
		case "question", "file":
			return 2
		case "assistant", "branch":
			return 1
		default: // "title" is already present on Session.Title
			return 0
		}
	}

	for len(picked) < maxMatchesPerSession {
		bestIdx := -1
		bestNew := -1
		bestHits := -1
		bestRank := -1
		for i, c := range cands {
			if used[i] {
				continue
			}
			newCov := 0
			for ti, ok := range c.matched {
				if ok && !covered[ti] {
					newCov++
				}
			}
			r := kindRank(c.seg.kind)
			// Once all terms are covered, skip redundant "title" snippets since Session.Title is already returned.
			if newCov == 0 && c.seg.kind == "title" && len(picked) > 0 {
				continue
			}
			if newCov > bestNew ||
				(newCov == bestNew && r > bestRank) ||
				(newCov == bestNew && r == bestRank && c.hitCount > bestHits) {
				bestIdx = i
				bestNew = newCov
				bestHits = c.hitCount
				bestRank = r
			}
		}
		if bestIdx < 0 {
			break
		}
		// Stop adding extra snippets once every term is already covered and we have at least 1 body match,
		// unless another distinct turn also matched multiple terms.
		allCovered := true
		for _, ok := range covered {
			if !ok {
				allCovered = false
				break
			}
		}
		if allCovered && bestNew == 0 && len(picked) >= 2 && cands[bestIdx].hitCount < len(terms) {
			break
		}
		used[bestIdx] = true
		for ti, ok := range cands[bestIdx].matched {
			if ok {
				covered[ti] = true
			}
		}
		picked = append(picked, cands[bestIdx])
	}

	slices.SortStableFunc(picked, func(a, b cand) int {
		return cmp.Compare(a.seg.turn, b.seg.turn)
	})

	out := make([]*sessionv1.SessionSearchMatch, 0, len(picked))
	for _, c := range picked {
		out = append(out, &sessionv1.SessionSearchMatch{
			Turn:    c.seg.turn,
			Kind:    c.seg.kind,
			Snippet: extractSnippet(c.seg.text, c.firstTerm),
		})
	}
	return out
}

func extractSnippet(text, term string) string {
	runes := []rune(text)
	lowerRunes := []rune(strings.ToLower(text))
	termRunes := []rune(strings.ToLower(term))
	idx := indexRunes(lowerRunes, termRunes)
	if idx < 0 {
		if len(runes) <= snippetBeforeRunes+snippetAfterRunes {
			return text
		}
		return string(runes[:snippetBeforeRunes+snippetAfterRunes]) + "…"
	}
	start := max(0, idx-snippetBeforeRunes)
	end := min(len(runes), idx+len(termRunes)+snippetAfterRunes)
	s := strings.TrimSpace(string(runes[start:end]))
	if start > 0 {
		s = "…" + s
	}
	if end < len(runes) {
		s = s + "…"
	}
	return s
}

func indexRunes(haystack, needle []rune) int {
	if len(needle) == 0 {
		return 0
	}
	if len(needle) > len(haystack) {
		return -1
	}
	limit := len(haystack) - len(needle)
	for i := 0; i <= limit; i++ {
		match := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}
