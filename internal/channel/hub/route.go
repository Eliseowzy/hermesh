package hub

import (
	"regexp"
	"strings"
	"time"

	"github.com/hermeshai/hermesh/internal/channel"
)

// verdict is what becomes of a message that arrived.
type verdict int

const (
	// drop: nothing; why says why.
	drop verdict = iota
	// background: not for Her, but kept as what was said before in the group.
	background
	// claim: someone writing the claim code to a bot no one owns yet.
	claim
	// accept: Her takes it, in the place's conversation.
	accept
	// member: a direct chat from someone not the owner, taken only if they are in one of the
	// bot's groups (docs/her-channels.md §4.2).
	member
)

// routeIn is what routing a message looks at.
type routeIn struct {
	Msg channel.Message
	// Owner is the owner's id on the channel; "" while no one owns the bot.
	Owner string
	// Since is when the account was added: older messages are from before.
	Since time.Time
	Now   time.Time
	// Seen: the message was taken before. Blocked: its sender is. Paused: Her does not answer in
	// its place.
	Seen, Blocked, Paused bool
}

// decision is a message's verdict, and why for a drop.
type decision struct {
	Verdict verdict
	Why     string
}

// maxAge is how old a message may be when it arrives: a channel delivering what it kept while the
// machine was off.
const maxAge = 24 * time.Hour

var claimText = regexp.MustCompile(`^\s*/?pair\s+(\d{6})\s*$`)

// claimCode is the code in a claim message, or "".
func claimCode(text string) string {
	if m := claimText.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

// route decides what becomes of a message (docs/her-channels.md §6.4): what the bot itself sent
// and what is too old go; then what was taken before; then where it is, whether it is for the
// bot, and whether its sender may ask.
func route(in routeIn) decision {
	m := in.Msg
	switch {
	case m.FromSelf:
		return decision{drop, "sent by the bot"}
	case !m.Time.IsZero() && (m.Time.Before(in.Since.Add(-time.Minute)) || in.Now.Sub(m.Time) > maxAge):
		return decision{drop, "too old"}
	case in.Seen:
		return decision{drop, "taken before"}
	}
	if in.Owner == "" {
		if m.Place.Kind == channel.DM && claimCode(m.Text) != "" {
			return decision{claim, ""}
		}
		return decision{drop, "no one owns the bot yet"}
	}
	if m.Place.Kind == channel.Group && !m.MentionsBot && !m.ReplyToBot {
		if in.Paused || in.Blocked || (strings.TrimSpace(m.Text) == "" && len(m.Files) == 0) {
			return decision{drop, "not for the bot"}
		}
		return decision{background, ""}
	}
	switch {
	case in.Blocked:
		return decision{drop, "the sender is blocked"}
	case in.Paused:
		return decision{drop, "Her does not answer here"}
	case m.Place.Kind == channel.DM && m.From.ID != in.Owner:
		return decision{member, ""}
	}
	return decision{accept, ""}
}

// placeKey names a place among an account's: a direct chat by the person, a group by its id.
func placeKey(p channel.Place) string {
	if p.Kind == channel.DM {
		return "dm:" + p.ID
	}
	return "g:" + p.ID
}
