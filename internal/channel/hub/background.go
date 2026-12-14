package hub

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hermeshai/hermesh/internal/channel"
)

const (
	// bgRingCap is the maximum number of background messages persisted per group.
	bgRingCap = 30
	// bgMaxCount is the maximum number of background messages injected into <background>.
	bgMaxCount = 20
	// bgMaxAge bounds how old messages in <background> may be.
	bgMaxAge = 2 * time.Hour
	// bgMaxRunes caps each background message's text so one long paste cannot dominate the prompt.
	bgMaxRunes = 500
	// backfillTimeout bounds cold-start history backfill so platform issues never block replies.
	backfillTimeout = 2500 * time.Millisecond
)

// ensureRecent loads the persisted ring buffer for key on first access; a.mu is held.
func (a *acct) ensureRecent(key string) {
	if a.recentLoaded[key] {
		return
	}
	a.recentLoaded[key] = true
	if entries := loadRecent(a.h.cfg.Store, a.account.ID, key); len(entries) > 0 {
		a.recent[key] = entries
	}
}

func hasBgID(entries []bgEntry, id string) bool {
	for _, e := range entries {
		if e.ID == id {
			return true
		}
	}
	return false
}

func toBgEntry(m channel.Message) bgEntry {
	return bgEntry{
		ID:           m.ID,
		FromID:       m.From.ID,
		FromName:     m.From.Name,
		Time:         m.Time,
		Text:         truncateRunes(strings.TrimSpace(m.Text), bgMaxRunes),
		MediaSummary: mediaSummary(m.Files),
		ReplyTo:      m.ReplyTo,
	}
}

func mediaSummary(files []channel.File) string {
	if len(files) == 0 {
		return ""
	}
	parts := make([]string, 0, len(files))
	for _, f := range files {
		switch {
		case f.Image:
			parts = append(parts, "[图片]")
		case f.Name != "":
			parts = append(parts, "[文件: "+f.Name+"]")
		default:
			parts = append(parts, "[文件]")
		}
	}
	return strings.Join(parts, " ")
}

func formatBgBody(e bgEntry) string {
	text := strings.TrimSpace(e.Text)
	media := strings.TrimSpace(e.MediaSummary)
	switch {
	case text != "" && media != "":
		return text + " " + media
	case text != "":
		return text
	default:
		return media
	}
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i] + "…"
		}
		count++
	}
	return s
}

func filterRecent(entries []bgEntry, cutoff time.Time) []bgEntry {
	if len(entries) == 0 {
		return nil
	}
	out := make([]bgEntry, 0, len(entries))
	for _, e := range entries {
		if e.Time.IsZero() || e.Time.After(cutoff) {
			out = append(out, e)
		}
	}
	return out
}

func takeRecent(entries []bgEntry, limit int) []bgEntry {
	if len(entries) <= limit {
		return append([]bgEntry(nil), entries...)
	}
	return append([]bgEntry(nil), entries[len(entries)-limit:]...)
}

func markBgSeen(seen map[string]int64, entries []bgEntry, now time.Time) {
	ts := now.Unix()
	for _, e := range entries {
		if e.ID != "" {
			seen[e.ID] = ts
		}
	}
}

// mergeBackfill combines local recent entries with history backfill messages, deduplicating against
// the triggering message, bot's own messages, already-seen IDs, and local entries.
func mergeBackfill(local []bgEntry, fetched []channel.Message, triggerID string, cutoff time.Time, seen map[string]int64, limit int) []bgEntry {
	used := make(map[string]bool, len(local)+len(fetched))
	if triggerID != "" {
		used[triggerID] = true
	}
	merged := make([]bgEntry, 0, len(local)+len(fetched))
	for _, e := range local {
		if e.ID != "" {
			if used[e.ID] {
				continue
			}
			used[e.ID] = true
		}
		merged = append(merged, e)
	}
	for _, m := range fetched {
		if m.FromSelf {
			continue
		}
		if !m.Time.IsZero() && !m.Time.After(cutoff) {
			continue
		}
		if m.ID != "" {
			if used[m.ID] || seen[m.ID] != 0 {
				continue
			}
			used[m.ID] = true
		}
		entry := toBgEntry(m)
		if formatBgBody(entry) == "" {
			continue
		}
		merged = append(merged, entry)
	}
	sort.SliceStable(merged, func(i, j int) bool {
		ti, tj := merged[i].Time, merged[j].Time
		if ti.IsZero() || tj.IsZero() {
			return false
		}
		return ti.Before(tj)
	})
	return takeRecent(merged, limit)
}

// GroupScope returns the host tool scope tag for group chats on a channel kind.
func GroupScope(kind string) string {
	return "channel:" + kind + ":group"
}

// placeScopes returns the host tool scopes activated for a place on ad.
// Only group chats on adapters supporting HistoryReader or MemberLister expose scopes.
func placeScopes(ad channel.Adapter, p channel.Place) []string {
	if p.Kind != channel.Group {
		return nil
	}
	_, canHistory := ad.(channel.HistoryReader)
	_, canMembers := ad.(channel.MemberLister)
	if !canHistory && !canMembers {
		return nil
	}
	return []string{GroupScope(ad.Kind())}
}

// Binding is the authoritative channel place bound to a Her conversation id.
type Binding struct {
	AccountID string
	Kind      string
	Place     channel.Place
	Gone      bool
	Adapter   channel.Adapter
}

// ToolCapabilities summarizes the group tool capabilities of a registered channel kind.
type ToolCapabilities struct {
	Kind       string
	HasHistory bool
	HasMembers bool
}

// ResolveConversation returns the authoritative channel binding for a Her conversation session id.
// The empty conversation id (Her's main conversation / owner DM) is never bound to a place.
func (h *Hub) ResolveConversation(conv string) (Binding, bool) {
	if conv == "" {
		return Binding{}, false
	}
	h.mu.Lock()
	as := make([]*acct, 0, len(h.accounts))
	for _, a := range h.accounts {
		as = append(as, a)
	}
	h.mu.Unlock()
	for _, a := range as {
		a.mu.Lock()
		mainKey := "dm:" + a.account.Owner.ID
		for k, rec := range a.st.Places {
			if k == mainKey || rec.Conv != conv {
				continue
			}
			b := Binding{
				AccountID: a.account.ID,
				Kind:      a.ad.Kind(),
				Place:     rec.Place,
				Gone:      rec.Gone,
				Adapter:   a.ad,
			}
			a.mu.Unlock()
			return b, true
		}
		a.mu.Unlock()
	}
	return Binding{}, false
}

// ConversationScopes returns the active host tool scopes for every bound place conversation
// (excluding groups the bot has left), supporting legacy conversations created before place.scopes.
func (h *Hub) ConversationScopes() map[string][]string {
	h.mu.Lock()
	as := make([]*acct, 0, len(h.accounts))
	for _, a := range h.accounts {
		as = append(as, a)
	}
	h.mu.Unlock()
	var out map[string][]string
	for _, a := range as {
		a.mu.Lock()
		mainKey := "dm:" + a.account.Owner.ID
		for k, rec := range a.st.Places {
			if k == mainKey || rec.Conv == "" || rec.Gone {
				continue
			}
			scopes := placeScopes(a.ad, rec.Place)
			if len(scopes) == 0 {
				continue
			}
			if out == nil {
				out = map[string][]string{}
			}
			out[rec.Conv] = scopes
		}
		a.mu.Unlock()
	}
	return out
}

// ToolCapabilities returns the sorted list of registered channel kinds that support at least one
// optional group tool capability (HistoryReader or MemberLister).
func (h *Hub) ToolCapabilities() []ToolCapabilities {
	h.mu.Lock()
	as := make([]*acct, 0, len(h.accounts))
	for _, a := range h.accounts {
		as = append(as, a)
	}
	h.mu.Unlock()
	byKind := map[string]ToolCapabilities{}
	for _, a := range as {
		_, hasHistory := a.ad.(channel.HistoryReader)
		_, hasMembers := a.ad.(channel.MemberLister)
		if !hasHistory && !hasMembers {
			continue
		}
		kind := a.ad.Kind()
		cur := byKind[kind]
		cur.Kind = kind
		cur.HasHistory = cur.HasHistory || hasHistory
		cur.HasMembers = cur.HasMembers || hasMembers
		byKind[kind] = cur
	}
	if len(byKind) == 0 {
		return nil
	}
	out := make([]ToolCapabilities, 0, len(byKind))
	for _, cap := range byKind {
		out = append(out, cap)
	}
	slices.SortFunc(out, func(x, y ToolCapabilities) int {
		return strings.Compare(x.Kind, y.Kind)
	})
	return out
}
