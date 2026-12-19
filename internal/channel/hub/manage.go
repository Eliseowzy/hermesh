package hub

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"time"

	"github.com/hermeshai/hermesh/internal/channel"
)

// What the owner manages in the app (docs/her-channels.md §4.6): accounts and their state, the
// places, whether Her answers in one, who is blocked, clearing a place's conversation, claiming a
// bot.

// claimState is an account's claim code: kept in memory only, valid an hour; five wrong codes in
// an hour lock it for the rest of that hour.
type claimState struct {
	code   string
	until  time.Time
	misses []time.Time
}

const (
	claimFor    = time.Hour
	claimMisses = 5
)

// AccountView is an account as the app shows it.
type AccountView struct {
	Account
	Status channel.Status `json:"status"`
	// Places is how many places it has; Gone how many of them it is no longer in.
	Places int `json:"places"`
	// Claimed: someone owns the bot.
	Claimed bool `json:"claimed"`
}

// PlaceView is a place as the app shows it.
type PlaceView struct {
	Key   string        `json:"key"`
	Place channel.Place `json:"place"`
	// Main: the owner's direct chat, which is Her's main conversation.
	Main    bool         `json:"main"`
	Conv    string       `json:"conv,omitempty"`
	Paused  bool         `json:"paused"`
	Gone    bool         `json:"gone"`
	Askers  []PersonView `json:"askers"`
	Updated time.Time    `json:"updated"`
}

// PersonView is someone who asked in a place.
type PersonView struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Blocked bool      `json:"blocked"`
	Last    time.Time `json:"last"`
	Owner   bool      `json:"owner"`
}

// List are the accounts running, oldest first.
func (h *Hub) List() []AccountView {
	h.mu.Lock()
	as := make([]*acct, 0, len(h.accounts))
	for _, a := range h.accounts {
		as = append(as, a)
	}
	h.mu.Unlock()
	out := make([]AccountView, 0, len(as))
	for _, a := range as {
		a.mu.Lock()
		v := AccountView{Account: a.account, Status: a.status, Claimed: a.account.Owner.ID != ""}
		for _, rec := range a.st.Places {
			v.Places++
			_ = rec
		}
		a.mu.Unlock()
		out = append(out, v)
	}
	slices.SortFunc(out, func(x, y AccountView) int { return x.Created.Compare(y.Created) })
	return out
}

// Places are an account's places, the owner's direct chat first, then the latest.
func (h *Hub) Places(account string) ([]PlaceView, error) {
	a, err := h.account(account)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	owner := a.account.Owner
	var out []PlaceView
	mainKey := "dm:" + owner.ID
	if owner.ID != "" {
		v := PlaceView{Key: mainKey, Place: channel.Place{ID: owner.ID, Kind: channel.DM, Name: owner.Name}, Main: true}
		if rec := a.st.Places[mainKey]; rec != nil {
			v.Paused, v.Updated = rec.Paused, rec.Updated
		}
		out = append(out, v)
	}
	for _, k := range a.sortedPlaces() {
		if k == mainKey {
			continue
		}
		rec := a.st.Places[k]
		v := PlaceView{Key: k, Place: rec.Place, Conv: rec.Conv, Paused: rec.Paused, Gone: rec.Gone, Updated: rec.Updated}
		for id, at := range rec.Askers {
			p := a.st.People[id]
			pv := PersonView{ID: id, Last: at, Owner: id == owner.ID}
			if p != nil {
				pv.Name, pv.Blocked = p.Name, p.Blocked
			}
			v.Askers = append(v.Askers, pv)
		}
		slices.SortFunc(v.Askers, func(x, y PersonView) int { return y.Last.Compare(x.Last) })
		out = append(out, v)
	}
	return out, nil
}

// SetPaused sets whether Her answers in a place.
func (h *Hub) SetPaused(account, key string, paused bool) error {
	a, err := h.account(account)
	if err != nil {
		return err
	}
	a.mu.Lock()
	rec := a.st.Places[key]
	if rec == nil {
		if key != "dm:"+a.account.Owner.ID {
			a.mu.Unlock()
			return fmt.Errorf("no place %q", key)
		}
		rec = a.placeRec(channel.Place{ID: a.account.Owner.ID, Kind: channel.DM, Name: a.account.Owner.Name})
	}
	rec.Paused = paused
	a.save()
	a.mu.Unlock()
	h.changed()
	return nil
}

// SetBlocked sets whether someone is blocked on an account: Her answers them nowhere there.
func (h *Hub) SetBlocked(account, person string, blocked bool) error {
	a, err := h.account(account)
	if err != nil {
		return err
	}
	a.mu.Lock()
	if person == a.account.Owner.ID {
		a.mu.Unlock()
		return errors.New("the owner cannot be blocked")
	}
	p := a.st.People[person]
	if p == nil {
		p = &personRec{}
		a.st.People[person] = p
	}
	p.Blocked = blocked
	a.save()
	a.mu.Unlock()
	h.changed()
	return nil
}

// Clear clears a place's conversation: what Her is doing there stops, its record goes, and the
// next message starts a new one. Her stays in the place and keeps her memory (D15).
func (h *Hub) Clear(ctx context.Context, account, key string) error {
	a, err := h.account(account)
	if err != nil {
		return err
	}
	a.mu.Lock()
	main := key == "dm:"+a.account.Owner.ID
	rec := a.st.Places[key]
	conv := ""
	if rec != nil {
		conv = rec.Conv
	}
	a.mu.Unlock()
	if !main && conv == "" {
		return nil
	}
	if err := h.cfg.Her.Clear(ctx, conv); err != nil {
		return err
	}
	a.mu.Lock()
	if rec != nil && !main {
		rec.Conv, rec.NextRef, rec.Last = "", 0, ""
		rec.Refs = map[string]ref{}
	}
	delete(a.recent, key)
	delete(a.recentLoaded, key)
	deleteRecent(h.cfg.Store, account, key)
	if p := a.places[key]; p != nil && p.stopFollow != nil && !main {
		p.stopFollow()
		p.followed = false
		p.following = ""
	}
	a.save()
	a.mu.Unlock()
	h.changed()
	return nil
}

// ClaimCode makes a new claim code for a bot no one owns yet: whoever sends "pair <code>" to it
// in a direct chat within the hour is its owner.
func (h *Hub) ClaimCode(account string) (string, time.Time, error) {
	a, err := h.account(account)
	if err != nil {
		return "", time.Time{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.account.Owner.ID != "" {
		return "", time.Time{}, errors.New("the bot has an owner")
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", time.Time{}, err
	}
	misses := []time.Time(nil)
	if a.claim != nil {
		misses = a.claim.misses
	}
	a.claim = &claimState{code: fmt.Sprintf("%06d", n.Int64()), until: a.now().Add(claimFor), misses: misses}
	return a.claim.code, a.claim.until, nil
}

// claimMessage takes a claim code sent in a direct chat; a.mu is held.
func (a *acct) claimMessage(m channel.Message) {
	now := a.now()
	c := a.claim
	if c == nil {
		return
	}
	c.misses = slices.DeleteFunc(c.misses, func(t time.Time) bool { return now.Sub(t) > claimFor })
	if len(c.misses) >= claimMisses {
		return
	}
	if now.After(c.until) || claimCode(m.Text) != c.code {
		c.misses = append(c.misses, now)
		return
	}
	a.claim = nil
	a.st.Seen[m.ID] = now.Unix()
	a.account.Owner = m.From
	if err := a.h.saveAccount(a.account); err != nil {
		a.log().Warn("keeping the bot's owner", "err", err)
	}
	pl := m.Place
	if pl.ID == "" {
		pl.ID = m.From.ID
	}
	pl.Kind = channel.DM
	if pl.Name == "" {
		pl.Name = m.From.Name
	}
	key := placeKey(pl)
	a.placeRec(pl)
	mainKey := "dm:" + m.From.ID
	a.enqueue(key, &op{Kind: "send", Key: "welcome", Out: channel.Out{Kind: channel.Notice, Title: "已连接", Text: a.welcome()}})
	a.save()
	go func() {
		if key != mainKey {
			a.placeRun(mainKey)
		}
		p := a.placeRun(key)
		poke(p.kick)
		a.h.changed()
	}()
}

// welcome is what the bot says to its owner once it is theirs; where it can be in groups, how
// to bring it into one too.
func (a *acct) welcome() string {
	const text = "你现在是我的主人。在这里和我说话，跟在 Hermesh 里一样。"
	if !a.ad.Capabilities().Groups {
		return text
	}
	return text + "\n\n把我拉进群，在群里 @ 我，群里的人也能问我。我在群里能做的事和在你的电脑上一样，请只把我拉进信得过的群。"
}

// Welcome greets the owner in their direct chat, once: the bot speaks first after it is set up
// by scanning a code (docs/her-channels.md §4.1).
func (h *Hub) Welcome(account string) error {
	a, err := h.account(account)
	if err != nil {
		return err
	}
	a.mu.Lock()
	owner := a.account.Owner
	if owner.ID == "" {
		a.mu.Unlock()
		return errors.New("the bot has no owner")
	}
	key := "dm:" + owner.ID
	a.placeRec(channel.Place{ID: owner.ID, Kind: channel.DM, Name: owner.Name})
	a.enqueue(key, &op{Kind: "send", Key: "welcome", Out: channel.Out{Kind: channel.Notice, Title: "已连接", Text: a.welcome()}})
	a.save()
	a.mu.Unlock()
	p := a.placeRun(key)
	poke(p.kick)
	return nil
}
