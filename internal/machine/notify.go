package machine

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// Notices for the owner's iPhones. When a session asks something, fails or
// finishes a turn, the machine seals a notice to the notice key of each
// trusted device that asked for that kind (its push registration, signed by
// its device key, which a root key certifies) and hands the ciphertext to
// the relay for the push service. The relay never sees what it says. A
// new session is announced too, and so is what Her has for the owner while
// she runs here.

// pushTarget is a verified push registration.
type pushTarget struct {
	keyID string
	key   []byte
	kinds map[string]bool
	// onlyInUse: its notices may wait at the relay while the owner uses
	// another device (docs/notifications-presence.md).
	onlyInUse bool
}

// notices keeps the push targets and the notices the relay has not taken.
type notices struct {
	mu      sync.Mutex
	targets []pushTarget
	// waiting is, per thread, the newest notice the relay has not taken:
	// the machine was not connected, or the call failed. It goes out once
	// the machine is connected again (sendWaitingNotices).
	waiting map[string]waitingNotice
	// sent is, per thread, the newest notice, while the owner has not dealt
	// with it (settleNotice). In memory only: what this machine sent before
	// it started again, the owner's device clears once its app is opened.
	sent map[string]sentNotice
	seq  uint64
}

// waitingNotice is a notice sealed for each device, or word that a thread's
// are dealt with, kept for the relay.
type waitingNotice struct {
	at      time.Time
	kind    string
	sealed  []*relayv1.SealedNotice
	settled *relayv1.SettledThread
}

// sentNotice is what decides whether the owner has dealt with a notice.
type sentNotice struct {
	seq               uint64
	kind, requestKind string
	turn              uint32
	// handed: the relay may have it, or an older one of its thread.
	handed bool
}

const (
	// noticeKept: a notice older than this is not sent any more (the push
	// service keeps one an hour too).
	noticeKept = time.Hour
	// noticesKept: at most this many threads wait; the oldest goes first.
	noticesKept = 64
	// sentKept: at most this many threads are remembered as sent.
	sentKept = 512
)

// noticeThread names a thread to the relay: a hash, which tells it which
// notices belong together and nothing of the session.
func noticeThread(thread string) string {
	h := sha256.Sum256([]byte("hermesh-notice-thread\x00" + thread))
	return hex.EncodeToString(h[:16])
}

// nextSeqLocked grows for as long as this machine lives, restarts included,
// so the relay can tell a notice from before a SettledThread from a later one.
func (c *notices) nextSeqLocked() uint64 {
	c.seq = max(c.seq+1, uint64(time.Now().UnixMicro()))
	return c.seq
}

func (n *Machine) acceptPushTargets(pts *relayv1.PushTargets) {
	n.mu.Lock()
	trust, owner := n.trust, n.ownerID
	n.mu.Unlock()
	if trust == nil {
		return
	}
	var ts []pushTarget
	for _, pt := range pts.GetTargets() {
		dc, _, err := trust.VerifyDeviceCert(pt.DeviceCert)
		if err != nil {
			continue
		}
		reg := &identityv1.PushRegistration{}
		pub, err := identity.SelfSigned(pt.Registration, reg, func(r *identityv1.PushRegistration) []byte { return r.DevicePublicKey })
		if err != nil || reg.OwnerId != owner || !bytes.Equal(reg.DevicePublicKey, dc.DevicePublicKey) || len(reg.NoticePublicKey) != 32 {
			continue
		}
		kinds := map[string]bool{}
		for _, k := range reg.Kinds {
			kinds[k] = true
		}
		ts = append(ts, pushTarget{keyID: identity.KeyID(pub), key: reg.NoticePublicKey, kinds: kinds, onlyInUse: reg.OnlyInUse})
	}
	n.notices.mu.Lock()
	n.notices.targets = ts
	n.notices.mu.Unlock()
	if len(ts) > 0 {
		n.flushPendingUpdateNotice()
	}
}

// sessionNotice tells the owner's devices of event ev, if it is one they asked for.
func (n *Machine) sessionNotice(sess *sessionv1.Session, ev *sessionv1.SessionEvent) {
	if sess == nil || ev == nil {
		return
	}
	// In a place on a chat channel others ask and Her answers all day: the owner hears only of
	// what waits for their approval there (docs/her-channels.md §4.6, D21).
	if sess.GetHerSource() != nil &&
		(ev.Type != "request.created" || ev.GetRequest().GetKind() == sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT) {
		return
	}
	agent := cmp.Or(sess.Agent, sess.GetModelSelection().GetInstanceId())
	createdBy := cmp.Or(sess.CreatedBy, sess.GetActor().GetId())
	nt := &sessionv1.Notice{
		At:        timestamppb.Now(),
		SessionId: sess.SessionId,
		Title:     sess.Title,
		Project:   sess.ProjectId,
		Agent:     agent,
	}
	switch ev.Type {
	case "session.created":
		if createdBy == "owner" || (sess.Status != sessionv1.SessionStatus_SESSION_STATUS_QUEUED &&
			sess.Status != sessionv1.SessionStatus_SESSION_STATUS_PREPARING &&
			sess.Status != sessionv1.SessionStatus_SESSION_STATUS_RUNNING) {
			return
		}
		nt.Kind = "session_started"
	case "request.created":
		switch ev.GetRequest().GetKind() {
		case sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT:
			q := sess.GetProgress().GetPendingQuestion()
			if q == nil {
				return
			}
			nt.Kind = "question"
			nt.Turn = q.GetTurn()
			nt.Question = trimQuestion(q)
		case sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_TOOL_APPROVAL:
			nt.Kind = "session_request"
			ap := ev.GetRequest().GetApproval()
			if cmd := cleanNoticeText(ap.GetCommand(), 240); cmd != "" {
				nt.RequestKind = "tool_cmd"
				nt.Text = cmd
			} else {
				nt.RequestKind = "tool"
				nt.Text = cleanNoticeText(cmp.Or(ap.GetTargetPath(), ap.GetToolName(), ap.GetReason()), 240)
			}
		case sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_PLAN_REVIEW:
			nt.Kind = "session_request"
			nt.RequestKind = "plan"
			pr := ev.GetRequest().GetPlanReview()
			nt.Text = cleanNoticeText(cmp.Or(strings.TrimSpace(pr.GetTitle()), pr.GetMarkdown()), 240)
		case sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_SECRET_INPUT:
			nt.Kind = "session_request"
			nt.RequestKind = "secret"
			si := ev.GetRequest().GetSecretInput()
			nt.Text = cleanNoticeText(cmp.Or(strings.TrimSpace(si.GetLabel()), si.GetReason()), 240)
		default:
			return
		}
	case "proposal.updated":
		// A person's first message waiting for the owner; the kernel tells of
		// no other (docs/collaboration-collaborator.md §5.7).
		prop := ev.GetProposal()
		if prop.GetStatus() != sessionv1.ProposalStatus_PROPOSAL_STATUS_PENDING {
			return
		}
		nt.Kind = "session_request"
		nt.RequestKind = "proposal"
		nt.Person = prop.GetAuthor().GetLabel()
		nt.Text = cleanNoticeText(prop.GetText(), 240)
	case "run.completed":
		// Done is when the session has come to rest for the owner, as the
		// desktop app has it (notices.ts turnDone): not when it asks, goes on
		// with the next message queued, or waits for work Her sent out.
		if sess.Status == sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT ||
			sess.Status == sessionv1.SessionStatus_SESSION_STATUS_QUEUED && !sess.QueueHeld ||
			n.herWorkOut(sess) {
			return
		}
		nt.Text = cleanNoticeText(sess.Result, 720)
		nt.Kind = "turn_done"
		nt.Turn = cmp.Or(ev.GetRun().GetOrdinal(), sess.GetProgress().GetTurnCount())
		nt.DiffStat = sess.GetProgress().GetDiffStat()
		if ev.GetRun().GetAuthor().GetKind() == sessionv1.ActorKind_ACTOR_KIND_OWNER {
			nt.Prompt = cleanNoticeText(ev.GetRun().GetPrompt(), 240)
		}
	case "run.failed":
		f := sess.GetProgress().GetLastFailure()
		if f != nil && f.Kind == sessionv1.FailureKind_FAILURE_KIND_INTERRUPTED {
			return
		}
		nt.Kind = "failure"
		nt.Turn = cmp.Or(ev.GetRun().GetOrdinal(), sess.GetProgress().GetTurnCount())
		nt.Failure = f.GetKind()
		nt.FailureMessage = cleanNoticeText(cmp.Or(f.GetMessage(), sess.GetError()), 300)
	case "session.recovered":
		if sess.Status != sessionv1.SessionStatus_SESSION_STATUS_CRASHED {
			return
		}
		f := sess.GetProgress().GetLastFailure()
		nt.Kind = "failure"
		nt.Turn = sess.GetProgress().GetTurnCount()
		nt.Failure = f.GetKind()
		nt.FailureMessage = cleanNoticeText(cmp.Or(f.GetMessage(), sess.GetError()), 300)
	default:
		return
	}
	n.notify(nt, sess.SessionId, func() {
		nt.Grant = n.knownClients()[createdBy].Label
		nt.Machine = n.Name()
	})
}

// herWorkOut says whether work a conversation with Her sent out here is
// still under way, or waits for the owner.
func (n *Machine) herWorkOut(sess *sessionv1.Session) bool {
	if cmp.Or(sess.Agent, sess.GetModelSelection().GetInstanceId()) != "her" || n.sessions == nil {
		return false
	}
	all, err := n.sessions.Store().ListSessions("", false, 0)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(all, func(s *sessionv1.Session) bool {
		if s.GetLineage().GetRelationship() != "her" || s.GetLineage().GetParentSessionId() != sess.SessionId {
			return false
		}
		switch s.Status {
		case sessionv1.SessionStatus_SESSION_STATUS_PREPARING, sessionv1.SessionStatus_SESSION_STATUS_RUNNING, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT:
			return true
		case sessionv1.SessionStatus_SESSION_STATUS_QUEUED:
			return !s.QueueHeld
		case sessionv1.SessionStatus_SESSION_STATUS_IDLE:
			return s.ActiveBackgroundCount > 0
		}
		return false
	})
}

// sessionChanged takes back the session's notice once the owner has dealt
// with it: answered what it asked, or seen how its turn ended, on any
// device; or archived the session.
func (n *Machine) sessionChanged(sessionID string) {
	n.settleNotice(sessionID, func(nt sentNotice) bool {
		// As it is now: the change that brought us here may be an older one.
		s, err := n.sessions.Store().Session(sessionID)
		if err != nil {
			return errors.Is(err, store.ErrNotFound)
		}
		if s.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
			return true
		}
		switch nt.kind {
		case "question", "session_request":
			if nt.requestKind == "proposal" {
				return s.PendingProposals == 0
			}
			return s.PendingRequestId == ""
		case "turn_done", "failure":
			return nt.turn > 0 && s.SeenTurns >= nt.turn
		}
		return false
	})
}

// herChanged takes back the notice of a conversation of Her's the owner has
// read, or answered what waited for them in (herhost.Config.Changed).
func (n *Machine) herChanged(botID string, unread uint32, waiting bool) {
	n.settleNotice("her:"+botID, func(nt sentNotice) bool {
		if nt.requestKind == "approval" {
			return !waiting
		}
		return unread == 0
	})
}

// settleNotice tells the relay that thread's notices are dealt with, if the
// newest is by done.
func (n *Machine) settleNotice(thread string, done func(sentNotice) bool) {
	n.notices.mu.Lock()
	nt, ok := n.notices.sent[thread]
	n.notices.mu.Unlock()
	if !ok || !done(nt) {
		return
	}
	n.notices.mu.Lock()
	if n.notices.sent[thread].seq != nt.seq { // a newer one came
		n.notices.mu.Unlock()
		return
	}
	delete(n.notices.sent, thread)
	delete(n.notices.waiting, thread)
	n.notices.mu.Unlock()
	if nt.handed {
		n.toRelay(thread, waitingNotice{at: time.Now(), settled: &relayv1.SettledThread{Thread: noticeThread(thread), Seq: nt.seq}})
	}
}

// herNotice tells the owner's devices of what Her's newest became
// (herhost.Config.Notice): her reply, a question, or what waits for the
// owner.
func (n *Machine) herNotice(l *machinev1.HerLatest) {
	nt := &sessionv1.Notice{Kind: "her", At: l.At, HerKind: "message", MachineId: n.MachineID(), BotId: l.BotId, BotName: l.BotName, Text: cleanNoticeText(l.Text, 720)}
	switch l.Kind {
	case machinev1.HerLatestKind_HER_LATEST_KIND_QUESTION:
		nt.HerKind = "question"
	case machinev1.HerLatestKind_HER_LATEST_KIND_APPROVAL:
		nt.HerKind = "approval"
	}
	n.notify(nt, "her:"+l.BotId, func() { nt.Machine = n.Name() })
}

// notify seals nt to the notice key of each device that asked for its
// kind, completed by fill once one did, and hands the ciphertexts to the
// relay.
func (n *Machine) notify(nt *sessionv1.Notice, thread string, fill func()) {
	n.notices.mu.Lock()
	targets := n.notices.targets
	n.notices.mu.Unlock()
	var out []*relayv1.SealedNotice
	subscription := nt.Kind
	if nt.Kind == "her" {
		subscription = "her_reply"
		if nt.HerKind == "question" || nt.HerKind == "approval" {
			subscription = "her_request"
		}
	}
	n.notices.mu.Lock()
	seq := n.notices.nextSeqLocked()
	n.notices.mu.Unlock()
	always := nt.Kind == "machine_updated" || nt.Kind == "machine_update_failed"
	for _, t := range targets {
		// "her" is the original subscription for all Her notifications.
		if !always && !t.kinds[nt.Kind] && !t.kinds[subscription] {
			continue
		}
		if len(out) == 0 {
			fill()
		}
		sealed, err := identity.SealNotice(t.key, nt)
		if err != nil {
			continue
		}
		sn := &relayv1.SealedNotice{DeviceKeyId: t.keyID, Sealed: sealed, Kind: nt.Kind, Thread: noticeThread(thread), Seq: seq}
		if t.onlyInUse && !always {
			sn.Alert = subscription
		}
		out = append(out, sn)
	}
	if len(out) == 0 {
		return
	}
	n.notices.mu.Lock()
	if n.notices.sent == nil {
		n.notices.sent = map[string]sentNotice{}
	}
	n.notices.sent[thread] = sentNotice{seq: seq, kind: nt.Kind, requestKind: cmp.Or(nt.RequestKind, nt.HerKind), turn: nt.Turn, handed: n.notices.sent[thread].handed}
	if len(n.notices.sent) > sentKept {
		delete(n.notices.sent, slices.MinFunc(slices.Collect(maps.Keys(n.notices.sent)), func(a, b string) int {
			return cmp.Compare(n.notices.sent[a].seq, n.notices.sent[b].seq)
		}))
	}
	n.notices.mu.Unlock()
	n.toRelay(thread, waitingNotice{at: time.Now(), kind: nt.Kind, sealed: out})
}

// toRelay hands w to the relay, or keeps it for when it can.
func (n *Machine) toRelay(thread string, w waitingNotice) {
	n.mu.Lock()
	conn := n.conn
	n.mu.Unlock()
	n.notices.mu.Lock()
	delete(n.notices.waiting, thread) // this one is newer
	if nt, ok := n.notices.sent[thread]; ok && conn != nil {
		nt.handed = true
		n.notices.sent[thread] = nt
	}
	n.notices.mu.Unlock()
	if conn == nil {
		n.keepNotice(thread, w)
		return
	}
	go func() {
		if err := n.handNotice(conn, w); err != nil {
			n.log.Debug("notice kept for later", "kind", w.kind, "thread", thread, "err", err)
			n.keepNotice(thread, w)
		}
	}()
}

// handNotice hands a sealed notice to the relay.
func (n *Machine) handNotice(conn *transport.RelayConn, w waitingNotice) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := n.control(conn)
	if err != nil {
		return err
	}
	var settled []*relayv1.SettledThread
	if w.settled != nil {
		settled = append(settled, w.settled)
	}
	_, err = c.Notify(ctx, &relayv1.NotifyRequest{Notices: w.sealed, Settled: settled})
	return err
}

// keepNotice keeps w for when the machine is connected again, unless a
// newer one of its thread waits already.
func (n *Machine) keepNotice(thread string, w waitingNotice) {
	n.notices.mu.Lock()
	defer n.notices.mu.Unlock()
	if cur, ok := n.notices.waiting[thread]; ok && cur.at.After(w.at) {
		return
	}
	if n.notices.waiting == nil {
		n.notices.waiting = map[string]waitingNotice{}
	}
	n.notices.waiting[thread] = w
	for len(n.notices.waiting) > noticesKept {
		oldest := ""
		for t, x := range n.notices.waiting {
			if oldest == "" || x.at.Before(n.notices.waiting[oldest].at) {
				oldest = t
			}
		}
		delete(n.notices.waiting, oldest)
	}
}

// sendWaitingNotices hands the relay the notices that waited for a
// connection, oldest first; those it does not take wait on.
func (n *Machine) sendWaitingNotices(conn *transport.RelayConn) {
	n.notices.mu.Lock()
	waiting := n.notices.waiting
	n.notices.waiting = nil
	n.notices.mu.Unlock()
	threads := slices.SortedFunc(maps.Keys(waiting), func(a, b string) int { return waiting[a].at.Compare(waiting[b].at) })
	for i, t := range threads {
		w := waiting[t]
		if time.Since(w.at) > noticeKept {
			continue
		}
		if err := n.handNotice(conn, w); err != nil {
			n.log.Debug("notices kept for later", "count", len(threads)-i, "err", err)
			for _, t := range threads[i:] {
				n.keepNotice(t, waiting[t])
			}
			return
		}
	}
}

// trimQuestion keeps a question small enough for a notification (the push
// service takes 4 KB): the text and options a lock screen can show.
func trimQuestion(q *sessionv1.Question) *sessionv1.Question {
	if q == nil {
		return nil
	}
	q = proto.Clone(q).(*sessionv1.Question)
	if len(q.Items) > 3 {
		q.Items = q.Items[:3]
	}
	for _, it := range q.Items {
		it.Text, _ = rt.Truncate(it.Text, 500)
		it.Header, _ = rt.Truncate(it.Header, 60)
		if len(it.Options) > 6 {
			it.Options = it.Options[:6]
		}
		for _, o := range it.Options {
			o.Label, _ = rt.Truncate(o.Label, 60)
		}
	}
	return q
}

var (
	reNoticeFence    = regexp.MustCompile("(?m)^\\s*```[^\\n]*\\n?")
	reNoticeHeading  = regexp.MustCompile(`(?m)^\s*#{1,6}\s+`)
	reNoticeQuote    = regexp.MustCompile(`(?m)^\s*>\s?`)
	reNoticeImgLink  = regexp.MustCompile(`!\[([^\]]*)\]\([^)]+\)`)
	reNoticeLink     = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	reNoticeBold     = regexp.MustCompile(`(\*\*|__)([^*_\n]+)(\*\*|__)`)
	reNoticeCode     = regexp.MustCompile("`([^`\\n]+)`")
	reNoticeBlankRun = regexp.MustCompile(`\n[ \t]*\n+`)
)

// cleanNoticeText strips leading/trailing blank lines and common Markdown
// chrome so lock-screen banners never render empty leading lines or raw markup.
func cleanNoticeText(s string, maxBytes int) string {
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = reNoticeFence.ReplaceAllString(s, "")
	s = reNoticeHeading.ReplaceAllString(s, "")
	s = reNoticeQuote.ReplaceAllString(s, "")
	s = reNoticeImgLink.ReplaceAllString(s, "$1")
	s = reNoticeLink.ReplaceAllString(s, "$1")
	s = reNoticeBold.ReplaceAllString(s, "$2")
	s = reNoticeCode.ReplaceAllString(s, "$1")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	s = reNoticeBlankRun.ReplaceAllString(strings.Join(lines, "\n"), "\n")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	cut, truncated := rt.Truncate(s, maxBytes)
	cut = strings.TrimSpace(cut)
	if truncated && cut != "" {
		return cut + "…"
	}
	return cut
}
