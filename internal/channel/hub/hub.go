// Package hub is the runtime of Her's chat channels (docs/her-channels.md §6.2): it decides what
// becomes of each message that arrives (taken before, where it is, whether it is for the bot,
// whether its sender may ask), keeps a conversation of Her's for each place, turns what Her does
// into messages on the channel, and sends them through an outbox that survives restarts. It names
// no channel: adapters (internal/channel/feishu, telegram) translate, and the hub decides.
package hub

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hermeshai/hermesh/internal/channel"
)

// Config is what a hub runs with.
type Config struct {
	Store Store
	Her   Her
	Log   *slog.Logger
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// Files is a folder for the files the hub makes (a long reply, as a file).
	Files string
	// Changed is told when what the app shows of the channels changed.
	Changed func()
}

// Hub runs the accounts added to it.
type Hub struct {
	cfg Config
	log *slog.Logger

	mu       sync.Mutex
	accounts map[string]*acct
	ctx      context.Context
	cancel   context.CancelFunc
}

// New makes a hub; Add starts accounts on it.
func New(cfg Config) *Hub {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Hub{cfg: cfg, log: cfg.Log, accounts: map[string]*acct{}, ctx: ctx, cancel: cancel}
}

// Close stops every account; what waits in an outbox is sent when they start again.
func (h *Hub) Close() {
	h.cancel()
	h.mu.Lock()
	as := make([]*acct, 0, len(h.accounts))
	for _, a := range h.accounts {
		as = append(as, a)
	}
	h.mu.Unlock()
	for _, a := range as {
		a.stop()
	}
}

func (h *Hub) changed() {
	if h.cfg.Changed != nil {
		h.cfg.Changed()
	}
}

// Saved are the accounts the store keeps, to Add again when hermeshd starts.
func (h *Hub) Saved() ([]Account, error) {
	b, err := h.cfg.Store.Get(accountsKey)
	if err != nil || len(b) == 0 {
		return nil, err
	}
	var out []Account
	return out, json.Unmarshal(b, &out)
}

func (h *Hub) saveAccount(a Account) error {
	all, err := h.Saved()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(x Account) bool { return x.ID == a.ID })
	if i < 0 {
		all = append(all, a)
	} else {
		all[i] = a
	}
	b, err := json.Marshal(all)
	if err != nil {
		return err
	}
	return h.cfg.Store.Set(accountsKey, b)
}

// Add starts an account on its adapter, keeping it for later starts. An account added again
// replaces the one running.
func (h *Hub) Add(info Account, ad channel.Adapter) error {
	if info.ID == "" || ad == nil {
		return errors.New("an account needs an id and an adapter")
	}
	if info.Created.IsZero() {
		info.Created = h.cfg.Now()
	}
	h.mu.Lock()
	old := h.accounts[info.ID]
	h.mu.Unlock()
	if old != nil {
		if info.Owner.ID == "" {
			info.Owner = old.info().Owner
		}
		old.stop()
	}
	if err := h.saveAccount(info); err != nil {
		return err
	}
	st, err := loadState(h.cfg.Store, info.ID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(h.ctx)
	a := &acct{
		h: h, ad: ad, st: st, ctx: ctx, cancel: cancel,
		account:      info,
		status:       channel.Status{State: channel.Connecting},
		places:       map[string]*place{},
		recent:       map[string][]bgEntry{},
		recentLoaded: map[string]bool{},
		members:      map[string]memberCheck{},
	}
	h.mu.Lock()
	h.accounts[info.ID] = a
	h.mu.Unlock()
	a.start()
	h.changed()
	return nil
}

// Remove stops an account and forgets it: its places, and what waited to be sent. The
// conversations of its places stay among the owner's sessions.
func (h *Hub) Remove(id string) error {
	h.mu.Lock()
	a := h.accounts[id]
	delete(h.accounts, id)
	h.mu.Unlock()
	var recentKeys []string
	if a != nil {
		a.stop()
		a.mu.Lock()
		seen := map[string]bool{}
		for k := range a.st.Places {
			seen[k] = true
			recentKeys = append(recentKeys, k)
		}
		for k := range a.recent {
			if !seen[k] {
				recentKeys = append(recentKeys, k)
			}
		}
		a.mu.Unlock()
	} else if st, err := loadState(h.cfg.Store, id); err == nil {
		for k := range st.Places {
			recentKeys = append(recentKeys, k)
		}
	}
	for _, k := range recentKeys {
		deleteRecent(h.cfg.Store, id, k)
	}
	all, err := h.Saved()
	if err != nil {
		return err
	}
	all = slices.DeleteFunc(all, func(x Account) bool { return x.ID == id })
	b, _ := json.Marshal(all)
	if err := h.cfg.Store.Set(accountsKey, b); err != nil {
		return err
	}
	h.changed()
	return h.cfg.Store.Delete(stateKey(id))
}

func (h *Hub) account(id string) (*acct, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	a := h.accounts[id]
	if a == nil {
		return nil, fmt.Errorf("no account %q", id)
	}
	return a, nil
}

// acct is an account running.
type acct struct {
	h      *Hub
	ad     channel.Adapter
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu      sync.Mutex
	account Account
	st      *acctState
	status  channel.Status
	places  map[string]*place
	// recent are a group's latest messages not for the bot: the background of the next one that is.
	recent       map[string][]bgEntry
	recentLoaded map[string]bool
	members      map[string]memberCheck
	groups       []channel.Place
	groupAt      time.Time
	claim        *claimState
}

type memberCheck struct {
	in bool
	at time.Time
}

// place is a place running: its work, one thing at a time; its outbox; the conversation followed.
type place struct {
	key    string
	ctx    context.Context
	cancel context.CancelFunc
	work   chan func()
	kick   chan struct{}
	r      *renderer

	following  string // the conversation followed, "" for none (or main, with main set)
	followed   bool
	stopFollow context.CancelFunc
	// busy: a turn runs; asker is who asked in it.
	busy  bool
	asker string
	// typing: the channel shows the bot typing here (channel.Typer).
	typing bool
	// warm: this place has handled at least one turn since process startup (for cold-start backfill).
	warm bool
}

func (a *acct) info() Account {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.account
}

func (a *acct) now() time.Time { return a.h.cfg.Now() }

func (a *acct) log() *slog.Logger { return a.h.log.With("account", a.account.ID) }

func (a *acct) start() {
	a.mu.Lock()
	keys := make([]string, 0, len(a.st.Places))
	for k := range a.st.Places {
		keys = append(keys, k)
	}
	for k := range a.st.Outbox {
		if a.st.Places[k] == nil {
			keys = append(keys, k)
		}
	}
	owner := a.account.Owner.ID
	a.mu.Unlock()
	for _, k := range keys {
		a.placeRun(k)
	}
	if owner != "" {
		a.placeRun("dm:" + owner)
	}
	a.wg.Add(1)
	go a.run()
}

func (a *acct) stop() {
	a.cancel()
	a.wg.Wait()
}

// run runs the adapter until the account stops, starting it again when it fails.
func (a *acct) run() {
	defer a.wg.Done()
	wait := time.Second
	for a.ctx.Err() == nil {
		err := a.ad.Run(a.ctx, a)
		if a.ctx.Err() != nil {
			return
		}
		if errors.Is(err, channel.ErrUnauthorized) {
			a.Status(channel.Status{State: channel.Unauthorized})
			return
		}
		a.log().Warn("channel stopped; starting it again", "err", err)
		select {
		case <-a.ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, time.Minute)
	}
}

// save keeps the account's state; a.mu is held.
func (a *acct) save() {
	a.st.prune(a.now())
	b, err := json.Marshal(a.st)
	if err == nil {
		err = a.h.cfg.Store.Set(stateKey(a.account.ID), b)
	}
	if err != nil {
		a.log().Warn("keeping the channel's state", "err", err)
	}
}

// placeRec is the place's record, made when there is none; a.mu is held.
func (a *acct) placeRec(p channel.Place) *placeRec {
	key := placeKey(p)
	rec := a.st.Places[key]
	if rec == nil {
		rec = &placeRec{Place: p, Askers: map[string]time.Time{}, Refs: map[string]ref{}, Updated: a.now()}
		a.st.Places[key] = rec
	}
	if p.Name != "" {
		rec.Place.Name = p.Name
	}
	if p.Thread != "" {
		rec.Place.Thread = p.Thread
	}
	// Only seed ThreadName when not yet known: Telegram attaches the original
	// forum_topic_created name to every later message's reply_to_message, which would
	// overwrite a later rename from forum_topic_edited or Hermesh.
	if p.ThreadName != "" && rec.Place.ThreadName == "" {
		rec.Place.ThreadName = p.ThreadName
	}
	if rec.Askers == nil {
		rec.Askers = map[string]time.Time{}
	}
	if rec.Refs == nil {
		rec.Refs = map[string]ref{}
	}
	return rec
}

// placeRun is a place's runtime, started when there is none.
func (a *acct) placeRun(key string) *place {
	a.mu.Lock()
	p := a.places[key]
	if p != nil {
		a.mu.Unlock()
		return p
	}
	p = &place{key: key, work: make(chan func(), 64), kick: make(chan struct{}, 1)}
	p.ctx, p.cancel = context.WithCancel(a.ctx)
	a.places[key] = p
	rec := a.st.Places[key]
	var pl channel.Place
	if rec != nil {
		pl = rec.Place
	} else if parsed, ok := parsePlaceKey(key); ok {
		pl = parsed
	}
	p.r = &renderer{
		kind:      a.ad.Kind(),
		place:     pl,
		key:       key,
		main:      key == "dm:"+a.account.Owner.ID,
		owner:     a.account.Owner,
		caps:      a.ad.Capabilities(),
		approvals: map[string]string{},
		token:     newToken,
		// The renderer runs with a.mu held.
		refs: func(num string) (ref, bool) {
			if r := a.st.Places[key]; r != nil {
				rf, ok := r.Refs[num]
				return rf, ok
			}
			return ref{}, false
		},
	}
	conv := ""
	if rec != nil {
		conv = rec.Conv
	}
	a.mu.Unlock()
	a.wg.Add(2)
	go a.worker(p)
	go a.sender(p)
	if p.r.main || conv != "" {
		p.work <- func() { a.follow(p, conv) }
	}
	return p
}

func (a *acct) worker(p *place) {
	defer a.wg.Done()
	for {
		select {
		case <-p.ctx.Done():
			a.mu.Lock()
			if p.stopFollow != nil {
				p.stopFollow()
			}
			a.mu.Unlock()
			return
		case f := <-p.work:
			f()
		}
	}
}

// do runs f in the place's turn, after what was asked of it before.
func (a *acct) do(p *place, f func()) {
	select {
	case p.work <- f:
	case <-p.ctx.Done():
	}
}

// follow follows a conversation for the place (conv "" in the owner's direct chat: her main one),
// so that what Her does there is shown. In the place's turn.
func (a *acct) follow(p *place, conv string) {
	a.mu.Lock()
	if p.followed && p.following == conv {
		a.mu.Unlock()
		return
	}
	if p.stopFollow != nil {
		p.stopFollow()
	}
	ctx, cancel := context.WithCancel(p.ctx)
	p.stopFollow, p.following, p.followed = cancel, conv, true
	a.mu.Unlock()
	events, err := a.h.cfg.Her.Follow(ctx, conv)
	if err != nil {
		a.log().Info("following Her's conversation", "place", p.key, "err", err)
		a.mu.Lock()
		p.followed = false
		a.mu.Unlock()
		cancel()
		a.refollow(p, conv)
		return
	}
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		for {
			select {
			case ev, ok := <-events:
				if !ok {
					a.mu.Lock()
					if p.following == conv {
						p.followed = false
					}
					a.mu.Unlock()
					cancel()
					a.refollow(p, conv)
					return
				}
				a.mu.Lock()
				effects := p.r.take(ev)
				a.mu.Unlock()
				a.apply(p, effects)
			case <-ctx.Done():
				return
			}
		}
	}()
}

// refollow follows the place's conversation again in a moment, unless it is gone.
func (a *acct) refollow(p *place, conv string) {
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		select {
		case <-p.ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
		a.do(p, func() {
			a.mu.Lock()
			rec := a.st.Places[p.key]
			current := conv == "" && p.r.main || rec != nil && rec.Conv == conv
			a.mu.Unlock()
			if !current {
				return
			}
			if conv != "" && !a.h.cfg.Her.Exists(a.ctx, conv) {
				a.mu.Lock()
				cleared := false
				if rec.Conv == conv {
					rec.Conv = ""
					a.save()
					cleared = true
				}
				a.mu.Unlock()
				if cleared {
					a.h.changed()
				}
				return
			}
			a.follow(p, conv)
		})
	}()
}

// apply does what the renderer asks: files resolved, a long text turned into a file, buttons
// kept, ops queued.
func (a *acct) apply(p *place, effects []effect) {
	for i := range effects {
		if o := effects[i].op; o != nil && o.Kind == "send" {
			a.materializeImages(o, effects[i].images)
			a.prepare(o)
			if strings.TrimSpace(o.Out.Text) == "" && len(o.Out.Files) == 0 && len(o.Out.Buttons) == 0 {
				effects[i].op = nil
			}
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.noteTurn(p)
	if len(effects) == 0 {
		return
	}
	for _, e := range effects {
		for tok, b := range e.buttons {
			switch {
			case b != nil:
				b.Made = a.now().Unix()
				a.st.Buttons[tok] = b
			case strings.HasPrefix(tok, "msg:"):
				for _, x := range a.st.Buttons {
					if x.Msg == tok[4:] {
						x.Closed = true
					}
				}
			case tok != "":
				if x := a.st.Buttons[tok]; x != nil {
					x.Closed = true
				}
			}
		}
		if e.op != nil {
			a.enqueue(p.key, e.op)
		}
	}
	a.save()
	poke(p.kick)
}

// noteTurn keeps whether a turn runs in the place, and who asked; where the channel can, it
// shows the bot typing while a turn the place is told runs. a.mu is held.
func (a *acct) noteTurn(p *place) {
	t := p.r.turn
	if t != nil {
		p.busy, p.asker = true, t.asker
	} else {
		p.busy, p.asker = false, ""
	}
	if ty, ok := a.ad.(channel.Typer); ok {
		if on := t != nil && t.decided && t.show; on != p.typing {
			p.typing = on
			ty.Typing(p.ctx, p.r.place, on)
		}
	}
}

// materializeImages decodes inline base64 images from a mirrored user message into files so
// channel adapters can upload them alongside (or instead of) text.
func (a *acct) materializeImages(o *op, images []userImage) {
	if len(images) == 0 {
		return
	}
	dir := a.h.cfg.Files
	if dir == "" {
		dir = os.TempDir()
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		a.log().Warn("preparing folder for channel images", "err", err)
		return
	}
	for i, img := range images {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(img.data))
		if err != nil || len(raw) == 0 {
			continue
		}
		ext := imageExt(img.mimeType)
		name := fmt.Sprintf("image-%d%s", i+1, ext)
		path := filepath.Join(dir, fmt.Sprintf("%s-%d%s", shortHash(o.Key), i+1, ext))
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			a.log().Warn("keeping image for channel", "err", err)
			continue
		}
		o.Out.Files = append(o.Out.Files, channel.OutFile{Path: path, Name: name, Image: true})
	}
}

func imageExt(mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0])) {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	default:
		return ".png"
	}
}

// prepare makes a message ready to send: Her's files where they are on disk; a text too long for
// the channel shortened, with all of it as a file.
func (a *acct) prepare(o *op) {
	for i, f := range o.Out.Files {
		if path, err := a.h.cfg.Her.File(a.ctx, f.Path); err == nil {
			o.Out.Files[i].Path = path
		} else {
			a.log().Info("a file Her sent", "err", err)
		}
	}
	limit := a.ad.Capabilities().MaxText
	if limit <= 0 || len(o.Out.Text) <= limit {
		return
	}
	dir := a.h.cfg.Files
	if dir == "" {
		dir = os.TempDir()
	}
	name := "回复-" + time.Now().Format("20060102-150405") + ".md"
	path := filepath.Join(dir, shortHash(o.Key)+"-"+name)
	if err := os.MkdirAll(dir, 0o700); err == nil {
		if err := os.WriteFile(path, []byte(o.Out.Text), 0o600); err == nil {
			o.Out.Files = append(o.Out.Files, channel.OutFile{Path: path, Name: name})
			o.Out.Text = cut(o.Out.Text, min(limit/2, 1500)) + "\n\n……完整内容在附件里。"
			return
		}
	}
	o.Out.Text = cut(o.Out.Text, limit-100) + "\n\n……"
}

// cut is text shortened to at most n bytes, at a paragraph or line break when there is one.
func cut(text string, n int) string {
	if len(text) <= n {
		return text
	}
	s := text[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	if i := strings.LastIndex(s, "\n\n"); i > n/2 {
		return s[:i]
	}
	if i := strings.LastIndexByte(s, '\n'); i > n/2 {
		return s[:i]
	}
	return s
}

// enqueue puts an op in the place's outbox; a.mu is held. An edit replaces the edits of the same
// message still waiting; a message sent already, or waiting, is not sent again.
func (a *acct) enqueue(key string, o *op) {
	q := a.st.Outbox[key]
	switch o.Kind {
	case "send":
		if _, ok := a.st.Receipts[o.Key]; ok {
			return
		}
		for _, x := range q {
			if x.Kind == "send" && x.Key == o.Key {
				return
			}
		}
	case "edit":
		q = slices.DeleteFunc(q, func(x *op) bool { return x.Kind == "edit" && x.Key == o.Key && x.Tries == 0 })
	}
	a.st.Seq++
	o.Seq = a.st.Seq
	a.st.Outbox[key] = append(q, o)
}

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// sender sends the place's outbox, in order, until the account stops.
func (a *acct) sender(p *place) {
	defer a.wg.Done()
	wait := time.Second
	for {
		a.mu.Lock()
		q := a.st.Outbox[p.key]
		var o *op
		if len(q) > 0 {
			o = q[0]
		}
		var place channel.Place
		if rec := a.st.Places[p.key]; rec != nil {
			place = rec.Place
		} else if parsed, ok := parsePlaceKey(p.key); ok {
			place = parsed
		}
		var target string
		out := channel.Out{}
		skip := false
		if o != nil {
			out = o.Out
			switch o.Kind {
			case "send":
				_, skip = a.st.Receipts[o.Key]
			case "edit":
				target = a.st.Receipts[o.Key]
				skip = target == ""
			case "react":
				target = o.Target
			}
			if o.ReplyKey != "" {
				out.ReplyTo = a.st.Receipts[o.ReplyKey]
			}
		}
		if skip {
			a.st.Outbox[p.key] = q[1:]
			a.save()
		}
		a.mu.Unlock()
		if o == nil {
			select {
			case <-p.ctx.Done():
				return
			case <-p.kick:
			}
			continue
		}
		if skip {
			continue
		}
		ctx, cancel := context.WithTimeout(p.ctx, time.Minute)
		var id string
		var err error
		switch o.Kind {
		case "send":
			id, err = a.ad.Send(ctx, place, out)
		case "edit":
			err = a.ad.Edit(ctx, place, target, out)
		case "react":
			err = a.ad.React(ctx, place, target, "eyes")
		}
		cancel()
		if p.ctx.Err() != nil {
			return
		}
		a.mu.Lock()
		done := err == nil || channel.IsPermanent(err) || o.Kind == "react" || o.Tries >= 8
		if err != nil {
			o.Tries++
			a.log().Info("sending on the channel", "place", p.key, "op", o.Kind, "tries", o.Tries, "err", err)
		}
		if done {
			if cur := a.st.Outbox[p.key]; len(cur) > 0 && cur[0] == o {
				a.st.Outbox[p.key] = cur[1:]
			}
			if err == nil && o.Kind == "send" && o.Key != "" {
				a.st.Receipts[o.Key] = id
				a.st.ReceiptAt[o.Key] = a.now().Unix()
			}
		}
		a.save()
		a.mu.Unlock()
		if done {
			wait = time.Second
			continue
		}
		d := wait
		if after, ok := channel.RetryAfter(err); ok {
			d = after
		} else {
			wait = min(wait*2, time.Minute)
		}
		select {
		case <-p.ctx.Done():
			return
		case <-time.After(d):
		}
	}
}

// Sink: what the adapter receives.

// Message takes a message that arrived.
func (a *acct) Message(m channel.Message) {
	a.mu.Lock()
	key := placeKey(m.Place)
	rec := a.st.Places[key]
	person := a.st.People[m.From.ID]
	d := route(routeIn{
		Msg:     m,
		Owner:   a.account.Owner.ID,
		Since:   a.account.Created,
		Now:     a.now(),
		Seen:    a.st.Seen[m.ID] != 0,
		Blocked: person != nil && person.Blocked,
		Paused:  rec != nil && rec.Paused,
	})
	switch d.Verdict {
	case drop:
		a.mu.Unlock()
		return
	case background:
		a.ensureRecent(key)
		r := a.recent[key]
		if m.ID != "" && hasBgID(r, m.ID) {
			a.mu.Unlock()
			return
		}
		r = append(r, toBgEntry(m))
		if len(r) > bgRingCap {
			r = r[len(r)-bgRingCap:]
		}
		a.recent[key] = r
		if err := saveRecent(a.h.cfg.Store, a.account.ID, key, r); err != nil {
			a.log().Warn("keeping group background", "place", key, "err", err)
		}
		a.mu.Unlock()
		return
	case claim:
		a.claimMessage(m)
		a.mu.Unlock()
		return
	}
	a.st.Seen[m.ID] = a.now().Unix()
	a.save()
	a.mu.Unlock()
	p := a.placeRun(key)
	if d.Verdict == member {
		a.do(p, func() {
			if a.isMember(m.From.ID) {
				a.take(p, m)
			} else {
				a.refuse(p, m)
			}
		})
		return
	}
	a.do(p, func() { a.take(p, m) })
}

// take hands a message to Her, in the place's conversation. In the place's turn.
func (a *acct) take(p *place, m channel.Message) {
	kind := a.ad.Kind()
	a.mu.Lock()
	rec := a.placeRec(m.Place)
	p.r.place = rec.Place
	owner := a.account.Owner
	ownerDM := m.Place.Kind == channel.DM && m.From.ID == owner.ID
	main := p.key == "dm:"+owner.ID
	person := a.st.People[m.From.ID]
	if person == nil {
		person = &personRec{}
		a.st.People[m.From.ID] = person
	}
	if m.From.Name != "" {
		person.Name = m.From.Name
		// A channel may not say the owner's name when the account is made (a Feishu scan does
		// not): it is learned from their messages.
		if m.From.ID == owner.ID && owner.Name != m.From.Name {
			a.account.Owner.Name = m.From.Name
			owner = a.account.Owner
			p.r.owner = owner
			if err := a.h.saveAccount(a.account); err != nil {
				a.log().Warn("keeping the owner's name", "err", err)
			}
		}
	}
	from := person.Name
	if from == "" {
		from = m.From.ID
	}
	if m.From.ID == owner.ID {
		if from == m.From.ID {
			from = "主人"
		} else {
			from += "（主人）"
		}
	}
	rec.NextRef++
	num := fmt.Sprintf("m%d", rec.NextRef)
	rec.Refs[num] = ref{Message: m.ID, From: m.From.ID}
	rec.Last = num
	rec.Askers[m.From.ID] = a.now()
	rec.Updated = a.now()
	if m.Place.Kind == channel.DM && !ownerDM && !person.Told {
		person.Told = true
		name := owner.Name
		if name == "" {
			name = "我的主人"
		}
		a.enqueue(p.key, &op{Kind: "send", Key: "told:" + m.From.ID, Out: channel.Out{Kind: channel.Notice,
			Text: fmt.Sprintf("你好，我是 %s 的助手。%s 能在 Hermesh 里看到我们的对话。", name, name)}})
	}
	if !strings.HasPrefix(m.ID, "click:") {
		a.enqueue(p.key, &op{Kind: "react", Target: m.ID})
	}
	var bg []bgEntry
	var backfillHR channel.HistoryReader
	var backfillCutoff time.Time
	now := a.now()
	conv := rec.Conv
	place := rec.Place
	if m.Place.Kind == channel.Group {
		a.ensureRecent(p.key)
		cutoff := now.Add(-bgMaxAge)
		local := filterRecent(a.recent[p.key], cutoff)
		hr, canHistory := a.ad.(channel.HistoryReader)
		needBackfill := canHistory && ((conv == "" && len(local) < bgMaxCount) || (!p.warm && len(local) < bgMaxCount))
		if needBackfill {
			backfillHR = hr
			backfillCutoff = cutoff
		} else {
			bg = takeRecent(local, bgMaxCount)
			markBgSeen(a.st.Seen, bg, now)
			delete(a.recent, p.key)
			a.recentLoaded[p.key] = true
			deleteRecent(a.h.cfg.Store, a.account.ID, p.key)
			p.warm = true
		}
	} else {
		p.warm = true
	}
	steer := p.busy && p.asker == m.From.ID
	a.save()
	a.mu.Unlock()
	poke(p.kick)

	if backfillHR != nil {
		bctx, bcancel := context.WithTimeout(a.ctx, backfillTimeout)
		page, err := backfillHR.History(bctx, place, channel.HistoryQuery{
			Limit: bgMaxCount,
			After: backfillCutoff,
		})
		bcancel()
		if err != nil {
			a.log().Info("backfilling group background", "place", p.key, "err", err)
		}
		a.mu.Lock()
		now = a.now()
		local := filterRecent(a.recent[p.key], backfillCutoff)
		bg = mergeBackfill(local, page.Messages, m.ID, backfillCutoff, a.st.Seen, bgMaxCount)
		markBgSeen(a.st.Seen, bg, now)
		delete(a.recent, p.key)
		a.recentLoaded[p.key] = true
		deleteRecent(a.h.cfg.Store, a.account.ID, p.key)
		p.warm = true
		a.save()
		a.mu.Unlock()
	}

	var text strings.Builder
	text.WriteString(header(kind, place, from, num))
	text.WriteString("\n")
	text.WriteString(m.Text)
	for _, f := range m.Files {
		path, err := a.keep(m, f)
		if err != nil {
			fmt.Fprintf(&text, "\n[附件：%s，没能取到：%v]", f.Name, err)
			continue
		}
		fmt.Fprintf(&text, "\n[附件：%s，已存到 %s]", f.Name, path)
	}
	if len(bg) > 0 {
		text.WriteString("\n\n<background>\n")
		for _, x := range bg {
			name := x.FromName
			if name == "" {
				name = x.FromID
			}
			body := formatBgBody(x)
			if body == "" {
				continue
			}
			fmt.Fprintf(&text, "%s：%s\n", name, body)
		}
		text.WriteString("</background>")
	}

	if !main {
		if conv == "" || !a.h.cfg.Her.Exists(a.ctx, conv) {
			a.mu.Lock()
			place = rec.Place
			autoTitle := place.Kind == channel.DM && place.Thread != "" && !rec.TopicRenamed && isDefaultTopicName(place.ThreadName)
			a.mu.Unlock()
			var err error
			conv, err = a.h.cfg.Her.Start(a.ctx, NewPlace{
				Account:   a.account.ID,
				Channel:   kind,
				Place:     place,
				Title:     placeTitle(place, ownerDM),
				Label:     label(kind, place),
				Note:      placeNote(kind, place, ownerName(owner), ownerDM),
				Scopes:    placeScopes(a.ad, place),
				Key:       a.account.ID + "/" + p.key + "/" + m.ID,
				AutoTitle: autoTitle,
			})
			if err != nil {
				a.log().Warn("starting Her's conversation for a place", "place", p.key, "err", err)
				a.offline(p, m)
				return
			}
			a.mu.Lock()
			rec.Conv = conv
			a.save()
			a.mu.Unlock()
			a.h.changed()
		}
	}
	a.follow(p, conv)
	err := a.h.cfg.Her.Send(a.ctx, conv, Prompt{ID: promptID(a.account.ID, m.ID), Text: text.String(), Steer: steer})
	if err != nil {
		a.log().Warn("handing a message to Her", "place", p.key, "err", err)
		a.offline(p, m)
	}
}

func ownerName(o channel.Person) string {
	if o.Name != "" {
		return o.Name
	}
	return "主人"
}

func placeTitle(p channel.Place, ownerDM bool) string {
	if p.Kind == channel.DM && p.Thread != "" && ownerDM {
		if p.ThreadName != "" {
			return p.ThreadName
		}
		return "#" + p.Thread
	}
	base := p.Name
	if base == "" {
		if p.Kind == channel.Group {
			base = "未命名的群"
		} else {
			base = p.ID
		}
	}
	if p.Thread == "" {
		return base
	}
	if p.ThreadName != "" {
		return base + " · " + p.ThreadName
	}
	return base + " #" + p.Thread
}

// isDefaultTopicName reports whether name is empty or a known Telegram client default
// placeholder title for a newly created private-chat topic.
func isDefaultTopicName(name string) bool {
	s := strings.ToLower(strings.TrimSpace(name))
	if s == "" {
		return true
	}
	switch s {
	case "new chat", "new thread", "new topic",
		"新聊天", "新对话", "新對話", "新话题", "新話題",
		"新しいチャット", "新規チャット",
		"새 채팅",
		"новый чат",
		"neuer chat",
		"nouvelle discussion", "nouveau chat",
		"nuevo chat", "novo chat", "nuova chat":
		return true
	}
	return false
}

// offline tells the place Her could not take the message.
func (a *acct) offline(p *place, m channel.Message) {
	a.mu.Lock()
	a.enqueue(p.key, &op{Kind: "send", Key: "offline:" + m.ID, Out: channel.Out{Kind: channel.Notice, ReplyTo: replyIn(m),
		Text: "我现在没法回答：这台电脑上的 Her 没有在运行。稍后再试。"}})
	a.save()
	a.mu.Unlock()
	poke(p.kick)
}

// replyIn is the id to quote a message by in a group; "" in a direct chat.
func replyIn(m channel.Message) string {
	if m.Place.Kind == channel.Group && !strings.HasPrefix(m.ID, "click:") {
		return m.ID
	}
	return ""
}

// keep fetches a file that came with a message and keeps it where Her can read it.
func (a *acct) keep(m channel.Message, f channel.File) (string, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 2*time.Minute)
	defer cancel()
	rc, err := a.ad.Download(ctx, m, f)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	name := f.Name
	if name == "" {
		name = "file"
		if f.Image {
			name = "image.png"
		}
	}
	return a.h.cfg.Her.Keep(ctx, name, rc)
}

// refuse tells someone who may not ask in a direct chat that the bot does not answer them, at
// most once an hour. In the place's turn.
func (a *acct) refuse(p *place, m channel.Message) {
	a.mu.Lock()
	defer a.mu.Unlock()
	person := a.st.People[m.From.ID]
	if person == nil {
		person = &personRec{Name: m.From.Name}
		a.st.People[m.From.ID] = person
	}
	if a.now().Sub(person.Refused) < time.Hour {
		return
	}
	person.Refused = a.now()
	a.enqueue(p.key, &op{Kind: "send", Key: "refuse:" + m.ID, Out: channel.Out{Kind: channel.Notice,
		Text: fmt.Sprintf("抱歉，我只回答%s，和与我同在一个群里的人。", ownerName(a.account.Owner))}})
	a.save()
	poke(p.kick)
}

// isMember says whether a person is in one of the bot's groups: asked of the channel, and kept
// for ten minutes.
func (a *acct) isMember(person string) bool {
	a.mu.Lock()
	if c, ok := a.members[person]; ok && a.now().Sub(c.at) < 10*time.Minute {
		a.mu.Unlock()
		return c.in
	}
	var groups []channel.Place
	seen := map[string]bool{}
	for _, rec := range a.st.Places {
		if rec.Place.Kind == channel.Group && !rec.Gone && !seen[rec.Place.ID] {
			groups = append(groups, channel.Place{ID: rec.Place.ID, Kind: rec.Place.Kind, Name: rec.Place.Name})
			seen[rec.Place.ID] = true
		}
	}
	fresh := a.now().Sub(a.groupAt) < 10*time.Minute
	cached := a.groups
	a.mu.Unlock()
	if !fresh {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		gs, err := a.ad.Groups(ctx)
		cancel()
		if err == nil {
			cached = gs
			a.mu.Lock()
			a.groups, a.groupAt = gs, a.now()
			a.mu.Unlock()
		}
	}
	for _, g := range cached {
		if !seen[g.ID] {
			groups = append(groups, g)
		}
	}
	in := false
	for _, g := range groups {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		ok, err := a.ad.IsMember(ctx, g, person)
		cancel()
		if err == nil && ok {
			in = true
			break
		}
	}
	a.mu.Lock()
	a.members[person] = memberCheck{in: in, at: a.now()}
	a.mu.Unlock()
	return in
}

// Click takes a button pressed; what it returns is shown to who pressed it.
func (a *acct) Click(c channel.Click) string {
	a.mu.Lock()
	b := a.st.Buttons[c.Token]
	if b == nil || b.Closed {
		a.mu.Unlock()
		return "这个按钮已经失效了"
	}
	owner := a.account.Owner.ID
	rec := a.st.Places[b.Place]
	conv := ""
	if rec != nil {
		conv = rec.Conv
	}
	if b.Place == "dm:"+owner {
		conv = ""
	}
	p := a.places[b.Place]
	isOwner := c.By.ID == owner
	switch b.Action {
	case "allow", "deny":
		if !isOwner {
			a.mu.Unlock()
			return "等待主人批准"
		}
		for _, x := range a.st.Buttons {
			if x.Msg == b.Msg {
				x.Closed = true
			}
		}
		a.save()
		a.mu.Unlock()
		allow := b.Action == "allow"
		go func() {
			if err := a.h.cfg.Her.Answer(a.ctx, conv, b.Agent, b.Call, allow); err != nil {
				a.log().Info("answering Her's approval", "err", err)
			}
		}()
		if allow {
			return "已允许"
		}
		return "已拒绝"
	case "answer":
		if !isOwner && b.Asker != "" && c.By.ID != b.Asker {
			a.mu.Unlock()
			return "只有提问的人能回答"
		}
		for _, x := range a.st.Buttons {
			if x.Msg == b.Msg {
				x.Closed = true
			}
		}
		if p != nil {
			a.enqueue(p.key, &op{Kind: "edit", Key: b.Msg, Out: channel.Out{Kind: channel.Question, Text: b.Text + "\n\n已选：" + b.Label, Muted: true}})
		}
		a.save()
		place := channel.Place{}
		if rec != nil {
			place = rec.Place
		} else if parsed, ok := parsePlaceKey(b.Place); ok {
			place = parsed
		}
		a.mu.Unlock()
		if p == nil {
			p = a.placeRun(b.Place)
		}
		poke(p.kick)
		m := channel.Message{Place: place, From: c.By, ID: "click:" + c.Token, Time: a.now(), Text: b.Label}
		a.do(p, func() { a.take(p, m) })
		return "已选择：" + b.Label
	}
	a.mu.Unlock()
	return ""
}

// Joined takes the bot being added to a group.
func (a *acct) Joined(j channel.Joined) {
	a.mu.Lock()
	if j.Was != "" {
		var oldKeys []string
		for k, rec := range a.st.Places {
			if rec.Place.Kind == channel.Group && rec.Place.ID == j.Was {
				oldKeys = append(oldKeys, k)
			}
		}
		for _, old := range oldKeys {
			rec := a.st.Places[old]
			migrated := rec.Place
			migrated.ID = j.Place.ID
			newKey := placeKey(migrated)
			if a.st.Places[newKey] != nil {
				continue
			}
			delete(a.st.Places, old)
			rec.Place.ID = j.Place.ID
			a.st.Places[newKey] = rec
			if q := a.st.Outbox[old]; len(q) > 0 {
				a.st.Outbox[newKey] = q
				delete(a.st.Outbox, old)
			}
			if p := a.places[old]; p != nil {
				p.cancel()
				delete(a.places, old)
			}
		}
	}
	rec := a.placeRec(j.Place)
	rec.Gone = false
	rec.Updated = a.now()
	if j.Place.Kind == channel.Group && j.Place.Thread == "" {
		for _, r := range a.st.Places {
			if r.Place.Kind == channel.Group && r.Place.ID == j.Place.ID {
				r.Gone = false
			}
		}
	}
	a.groupAt = time.Time{}
	a.members = map[string]memberCheck{}
	a.save()
	a.mu.Unlock()
	a.h.changed()
}

// Left takes the bot leaving a group: the place stays, and says so, until the owner clears it.
func (a *acct) Left(l channel.Left) {
	a.mu.Lock()
	now := a.now()
	if l.Place.Kind == channel.Group && l.Place.Thread == "" {
		for _, rec := range a.st.Places {
			if rec.Place.Kind == channel.Group && rec.Place.ID == l.Place.ID {
				rec.Gone = true
				rec.Updated = now
			}
		}
	} else if rec := a.st.Places[placeKey(l.Place)]; rec != nil {
		rec.Gone = true
		rec.Updated = now
	}
	a.groupAt = time.Time{}
	a.members = map[string]memberCheck{}
	a.save()
	a.mu.Unlock()
	a.h.changed()
}

// PlaceUpdated records place/topic metadata learned outside a normal chat message (e.g.
// Telegram forum_topic_created / forum_topic_edited) and propagates explicit renames to Her.
func (a *acct) PlaceUpdated(u channel.PlaceUpdate) {
	if u.Place.ID == "" {
		return
	}
	key := placeKey(u.Place)
	a.mu.Lock()
	rec := a.placeRec(u.Place)
	if !u.Renamed {
		a.save()
		a.mu.Unlock()
		return
	}
	name := strings.TrimSpace(u.Place.ThreadName)
	if name == "" || (rec.Place.ThreadName == name && rec.TopicRenamed) {
		a.mu.Unlock()
		return
	}
	rec.Place.ThreadName = name
	rec.TopicRenamed = true
	rec.Updated = a.now()
	a.save()
	a.mu.Unlock()
	a.h.changed()

	p := a.placeRun(key)
	a.do(p, func() {
		a.mu.Lock()
		r := a.st.Places[key]
		if r == nil {
			a.mu.Unlock()
			return
		}
		place := r.Place
		conv := r.Conv
		ownerDM := place.Kind == channel.DM && place.ID == a.account.Owner.ID
		a.mu.Unlock()
		p.r.place = place
		if conv == "" {
			return
		}
		if pr, ok := a.h.cfg.Her.(PlaceRenamer); ok {
			if err := pr.RenamePlace(a.ctx, conv, placeTitle(place, ownerDM), true); err != nil {
				a.log().Warn("syncing renamed topic to Her session", "place", key, "err", err)
			}
		}
	})
}

// SyncTopicTitle pushes a DM topic's title (auto-generated or manually renamed in Hermesh) back
// to the hub's place record and, when supported, to the channel via TopicRenamer (Telegram's
// editForumTopic). Group chats and non-threaded DMs are left untouched on the channel.
func (h *Hub) SyncTopicTitle(ctx context.Context, accountID, conv, title string, locked bool) (placeName string, updated bool, err error) {
	title = strings.TrimSpace(title)
	if accountID == "" || conv == "" || title == "" {
		return "", false, nil
	}
	a, err := h.account(accountID)
	if err != nil {
		return "", false, nil
	}
	a.mu.Lock()
	var key string
	var rec *placeRec
	for k, r := range a.st.Places {
		if r.Conv == conv {
			key, rec = k, r
			break
		}
	}
	if rec == nil || rec.Place.Kind != channel.DM || rec.Place.Thread == "" {
		a.mu.Unlock()
		return "", false, nil
	}
	ownerDM := rec.Place.ID == a.account.Owner.ID
	topicName := title
	if !ownerDM && rec.Place.Name != "" {
		topicName = strings.TrimPrefix(topicName, rec.Place.Name+" · ")
	}
	topicName = strings.TrimSpace(topicName)
	if topicName == "" {
		out := placeTitle(rec.Place, ownerDM)
		a.mu.Unlock()
		return out, false, nil
	}
	if rec.Place.ThreadName == topicName && (!locked || rec.TopicRenamed) {
		out := placeTitle(rec.Place, ownerDM)
		a.mu.Unlock()
		return out, false, nil
	}
	rec.Place.ThreadName = topicName
	if locked {
		rec.TopicRenamed = true
	}
	rec.Updated = a.now()
	place := rec.Place
	ad := a.ad
	out := placeTitle(place, ownerDM)
	a.save()
	pl := a.places[key]
	a.mu.Unlock()
	if pl != nil {
		a.do(pl, func() { pl.r.place = place })
	}
	h.changed()
	if tr, ok := ad.(channel.TopicRenamer); ok {
		err = tr.RenameTopic(ctx, place, topicName)
	}
	return out, true, err
}

// Status takes the connection's state.
func (a *acct) Status(s channel.Status) {
	a.mu.Lock()
	a.status = s
	a.mu.Unlock()
	a.h.changed()
}

// newToken is a button's token or a message's key: random, short.
func newToken() string {
	var b [9]byte
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return base64.RawURLEncoding.EncodeToString(sum[:12])
}

// sortedPlaces are an account's places, latest first; a.mu is held.
func (a *acct) sortedPlaces() []string {
	keys := make([]string, 0, len(a.st.Places))
	for k := range a.st.Places {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return a.st.Places[keys[i]].Updated.After(a.st.Places[keys[j]].Updated) })
	return keys
}
