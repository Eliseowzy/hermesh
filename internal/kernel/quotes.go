package kernel

import (
	"errors"
	"fmt"
	"github.com/hermeshai/hermesh/internal/kernel/store"
	"strings"

	"connectrpc.com/connect"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// What an owner's message quotes or marks in earlier messages of its session, and how the agent
// is told (docs/message-select-reply.md §5). The apps send the quotes as structure; this is the one
// place that writes them into the text the agent reads.

const (
	// quoteMax is the most of a quote's words, or of a note, the agent gets.
	quoteMax = 2000
	// quotesMax is the most quotes one message carries.
	quotesMax = 20
)

// checkQuotes makes a message's quotes what the machine will keep: each names a message of the
// session that is the owner's or the agent's, has words, and no more than quoteMax of them; whose
// message it is comes from the item, not from the request.
func (e *Engine) checkQuotes(sess *sessionv1.Session, qs []*sessionv1.MessageQuote) ([]*sessionv1.MessageQuote, error) {
	if len(qs) == 0 {
		return nil, nil
	}
	if len(qs) > quotesMax {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("a message quotes at most %d places", quotesMax))
	}
	out := make([]*sessionv1.MessageQuote, 0, len(qs))
	for _, q := range qs {
		text := strings.TrimSpace(strings.ReplaceAll(q.GetText(), "\r\n", "\n"))
		if text == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("a quote has no words"))
		}
		side := false
		it, err := e.st.TurnItem(sess.SessionId, q.GetItemId())
		if err != nil {
			// A side chat asks about its session's messages, and what it says is taken back there.
			if parent := store.SideOf(sess); parent != "" {
				it, err = e.st.TurnItem(parent, q.GetItemId())
			} else if id := sess.GetSideChat().GetSessionId(); id != "" {
				it, err = e.st.TurnItem(id, q.GetItemId())
				side = err == nil
			}
		}
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("a quote names no message of this session"))
		}
		var own bool
		switch it.GetKind() {
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE:
			own = true
		case sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE:
		default:
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("a quote names something that is not a message"))
		}
		partial := q.GetPartial()
		text, cut := cutRunes(text, quoteMax)
		note, _ := cutRunes(strings.TrimSpace(strings.ReplaceAll(q.GetNote(), "\r\n", "\n")), quoteMax)
		out = append(out, &sessionv1.MessageQuote{
			ItemId:  q.GetItemId(),
			Own:     own,
			Text:    text,
			Partial: partial || cut,
			Note:    note,
			Mark:    q.GetMark(),
			Side:    side,
		})
	}
	return out, nil
}

// hasMark: a message with a mark among its quotes may be sent with no words of its own.
func hasMark(qs []*sessionv1.MessageQuote) bool {
	for _, q := range qs {
		if q.GetMark() {
			return true
		}
	}
	return false
}

// agentPrompt is what the agent reads for an owner's message: the owner's words first (a /command
// still begins it, and the question is read first), then what they quote or mark.
func agentPrompt(text string, qs []*sessionv1.MessageQuote) string {
	block := quotesBlock(qs)
	switch {
	case block == "":
		return text
	case strings.TrimSpace(text) == "":
		return block
	}
	return text + "\n\n" + block
}

// quotesBlock writes a message's quotes. One reply with nothing written keeps the short form:
//
//	[Replying to this part of your earlier message:]
//	> the words
//
// anything more is a numbered list, in the order the owner added them, each with what the owner
// wrote about it, if anything:
//
//	[My notes on earlier messages:]
//
//	1. On this part of your earlier message:
//	> the words
//	My note: what the owner wrote
//
// Every quoted line begins with "> " (an empty one is ">"), so nothing in the words can end the
// block or pass for the owner's own.
func quotesBlock(qs []*sessionv1.MessageQuote) string {
	if len(qs) == 0 {
		return ""
	}
	if len(qs) == 1 && !qs[0].GetMark() && qs[0].GetNote() == "" {
		return "[Replying to " + quoteWhere(qs[0]) + ":]\n" + quoteLines(qs[0].GetText())
	}
	var b strings.Builder
	b.WriteString("[My notes on earlier messages:]")
	for i, q := range qs {
		fmt.Fprintf(&b, "\n\n%d. On %s:\n%s", i+1, quoteWhere(q), quoteLines(q.GetText()))
		if q.GetNote() != "" {
			b.WriteString("\nMy note: " + q.GetNote())
		}
	}
	return b.String()
}

// quoteWhere names the quoted message from the agent's side: its own ("your") or the owner's ("my").
func quoteWhere(q *sessionv1.MessageQuote) string {
	whose := "your"
	if q.GetOwn() {
		whose = "my"
	}
	if q.GetSide() {
		if q.GetOwn() {
			return "what I asked in a side chat about this conversation, which you have not seen"
		}
		return "an answer I got in a side chat about this conversation, which you have not seen"
	}
	if q.GetPartial() {
		return "this part of " + whose + " earlier message"
	}
	return whose + " earlier message"
}

func quoteLines(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if l = strings.TrimRight(l, " \t\r"); l == "" {
			lines[i] = ">"
		} else {
			lines[i] = "> " + l
		}
	}
	return strings.Join(lines, "\n")
}

// cutRunes keeps at most n characters of s, ending a cut one in "…".
func cutRunes(s string, n int) (string, bool) {
	r := []rune(s)
	if len(r) <= n {
		return s, false
	}
	return strings.TrimSpace(string(r[:n])) + "…", true
}
