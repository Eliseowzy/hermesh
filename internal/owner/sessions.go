package owner

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	"github.com/oklog/ulid/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/session/v1/sessionv1connect"
	"github.com/hermeshai/hermesh/internal/kernel"
	"github.com/hermeshai/hermesh/internal/kernel/policy"
	kstore "github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/internal/peer"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/metrics"
)

var (
	mOutboxPolls = metrics.Default.Counter("hermesh_owner_outbox_polls_total")
	mOutboxItems = metrics.Default.Counter("hermesh_owner_outbox_items_total")
)

const sessionStoreMigrations = `
CREATE TABLE IF NOT EXISTS sessions_cache (
  session_id TEXT PRIMARY KEY,
  machine_id TEXT NOT NULL,
  archived INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL,
  session_payload BLOB NOT NULL,
  projection_payload BLOB
);
CREATE INDEX IF NOT EXISTS idx_sessions_cache_updated ON sessions_cache(archived, updated_at DESC);

CREATE TABLE IF NOT EXISTS sessions_outbox (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  command_id TEXT NOT NULL UNIQUE,
  machine_id TEXT NOT NULL,
  session_id TEXT NOT NULL DEFAULT '',
  method TEXT NOT NULL,
  summary TEXT NOT NULL DEFAULT '',
  req_payload BLOB NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_outbox_machine ON sessions_outbox(machine_id, seq ASC);

CREATE TABLE IF NOT EXISTS sessions_blobs (
  sha256 TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  mime_type TEXT NOT NULL,
  data BLOB NOT NULL,
  created_at INTEGER NOT NULL
);
`

type ownerSessionService struct {
	d *Device
}

var _ sessionv1connect.SessionServiceHandler = (*ownerSessionService)(nil)

func (s *ownerSessionService) o() *Owner { return s.d.owner() }

func (o *Owner) ownerPrincipal() *kernel.Principal {
	o.mu.Lock()
	id := o.ownerID
	o.mu.Unlock()
	if id == "" {
		id = "owner"
	}
	return kernel.OwnerPrincipal(id, "Owner")
}

// localEngineFor returns the in-process kernel.Engine if machineID resolves to
// this computer's own execution machine (or when machineID == "" and localMachine is active).
func (o *Owner) localEngineFor(machineID string) (*kernel.Engine, string) {
	o.mu.Lock()
	lm := o.localMachine
	o.mu.Unlock()
	if lm == nil || lm.Sessions() == nil {
		return nil, ""
	}
	if machineID == "" || machineID == lm.MachineID() || machineID == lm.Name() {
		return lm.Sessions(), lm.MachineID()
	}
	return nil, ""
}

// resolveMachineForSession finds which machine owns sessionID: checks localMachine,
// cached rows, and deterministic session_id prefix matching.
func (o *Owner) resolveMachineForSession(ctx context.Context, sessionID string) (localEng *kernel.Engine, machineID string, err error) {
	o.mu.Lock()
	lm := o.localMachine
	var lastKnown []*localv1.Machine
	if len(o.lastMachines) > 0 {
		lastKnown = slices.Clone(o.lastMachines)
	}
	o.mu.Unlock()
	if lm != nil && lm.Sessions() != nil {
		if kernel.OwnsSession(lm.MachineID(), sessionID) {
			return lm.Sessions(), lm.MachineID(), nil
		}
		if _, err := lm.Sessions().Store().Session(sessionID); err == nil {
			return lm.Sessions(), lm.MachineID(), nil
		}
	}
	if id := o.shr.machineOf(sessionID); id != "" {
		return nil, id, nil // another owner's, shared with this one
	}
	var cachedMachine string
	if qErr := o.st.db.QueryRow(`SELECT machine_id FROM sessions_cache WHERE session_id = ?`, sessionID).Scan(&cachedMachine); qErr == nil && cachedMachine != "" {
		if eng, mid := o.localEngineFor(cachedMachine); eng != nil {
			return eng, mid, nil
		}
		return nil, cachedMachine, nil
	}
	for _, m := range lastKnown {
		if kernel.OwnsSession(m.GetMachineId(), sessionID) {
			if eng, mid := o.localEngineFor(m.GetMachineId()); eng != nil {
				return eng, mid, nil
			}
			return nil, m.GetMachineId(), nil
		}
	}
	if o.rep != nil {
		var feedMatch string
		o.rep.feeds(func(feeds map[string]*feed) {
			for mid := range feeds {
				if kernel.OwnsSession(mid, sessionID) {
					feedMatch = mid
					return
				}
			}
		})
		if feedMatch != "" {
			if eng, mid := o.localEngineFor(feedMatch); eng != nil {
				return eng, mid, nil
			}
			return nil, feedMatch, nil
		}
	}
	machines, mErr := o.ListMachines(ctx)
	if mErr == nil {
		for _, m := range machines {
			if kernel.OwnsSession(m.MachineId, sessionID) {
				if eng, mid := o.localEngineFor(m.MachineId); eng != nil {
					return eng, mid, nil
				}
				return nil, m.MachineId, nil
			}
		}
	}
	return nil, "", connect.NewError(connect.CodeNotFound, fmt.Errorf("session %s not found on any known machine", sessionID))
}

func (o *Owner) dialRemoteSessionMachineWithClient(ctx context.Context, machineID string) (*peer.Client, *peer.Machine, error) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, pm, err := o.machine(cctx, machineID)
	if err != nil {
		return nil, nil, connect.NewError(connect.CodeUnavailable, err)
	}
	return c, pm, nil
}

func (o *Owner) dialRemoteSessionMachine(ctx context.Context, machineID string) (*peer.Machine, error) {
	_, pm, err := o.dialRemoteSessionMachineWithClient(ctx, machineID)
	return pm, err
}

func (o *Owner) validateRemoteSession(machineID, expectedSessionID string, sess *sessionv1.Session) bool {
	if sess == nil || sess.SessionId == "" || machineID == "" {
		return false
	}
	if expectedSessionID != "" && sess.SessionId != expectedSessionID {
		return false
	}
	if !kernel.OwnsSession(machineID, sess.SessionId) {
		return false
	}
	if sess.MachineId != "" && sess.MachineId != machineID {
		return false
	}
	if o.shr.wasShared(machineID) && !o.isOwnMachine(machineID) {
		if !o.shr.holdsGrant(machineID, sess.SessionId) {
			return false
		}
	}
	sess.MachineId = machineID
	return true
}

func (o *Owner) isAccessibleCachedSession(sessionID, machineID string) bool {
	if sessionID == "" {
		return false
	}
	if machineID != "" && o.shr.wasShared(machineID) && !o.isOwnMachine(machineID) {
		return o.shr.holdsGrant(machineID, sessionID)
	}
	return true
}

func collectProjectionBlobDigests(proj *sessionv1.SessionProjection, out map[string]bool) {
	if proj == nil || out == nil {
		return
	}
	add := func(sha string) {
		if sha != "" {
			out[sha] = true
		}
	}
	for _, r := range proj.GetRuns() {
		for _, a := range r.GetAttachments() {
			add(a.GetBlobSha256())
		}
	}
	for _, it := range proj.GetItems() {
		add(it.GetInputBlobSha256())
		add(it.GetOutputBlobSha256())
		for _, a := range it.GetAttachments() {
			add(a.GetBlobSha256())
		}
	}
	for _, p := range proj.GetProposals() {
		for _, a := range p.GetAttachments() {
			add(a.GetBlobSha256())
		}
	}
}

func projectionReferencesBlob(proj *sessionv1.SessionProjection, digest string) bool {
	if proj == nil || digest == "" {
		return false
	}
	for _, r := range proj.GetRuns() {
		for _, a := range r.GetAttachments() {
			if a.GetBlobSha256() == digest {
				return true
			}
		}
	}
	for _, it := range proj.GetItems() {
		if it.GetInputBlobSha256() == digest || it.GetOutputBlobSha256() == digest {
			return true
		}
		for _, a := range it.GetAttachments() {
			if a.GetBlobSha256() == digest {
				return true
			}
		}
	}
	for _, p := range proj.GetProposals() {
		for _, a := range p.GetAttachments() {
			if a.GetBlobSha256() == digest {
				return true
			}
		}
	}
	return false
}

func (o *Owner) noteUploadedBlob(digest string) {
	if digest == "" {
		return
	}
	o.blobMu.Lock()
	if o.uploadedBlobs == nil {
		o.uploadedBlobs = map[string]bool{}
	}
	o.uploadedBlobs[digest] = true
	o.blobMu.Unlock()
}

func (o *Owner) noteSessionBlob(sessionID, digest string) {
	if sessionID == "" || digest == "" {
		return
	}
	o.blobMu.Lock()
	if o.sessionBlobs == nil {
		o.sessionBlobs = map[string]map[string]bool{}
	}
	if o.sessionBlobs[sessionID] == nil {
		o.sessionBlobs[sessionID] = map[string]bool{}
	}
	o.sessionBlobs[sessionID][digest] = true
	o.blobMu.Unlock()
}

func (o *Owner) isBlobReferenced(digest string) bool {
	if digest == "" {
		return false
	}
	o.blobMu.Lock()
	if o.uploadedBlobs[digest] {
		o.blobMu.Unlock()
		return true
	}
	var linkedSessions []string
	for sid, set := range o.sessionBlobs {
		if set[digest] {
			linkedSessions = append(linkedSessions, sid)
		}
	}
	o.blobMu.Unlock()

	if eng, _ := o.localEngineFor(""); eng != nil {
		if _, _, _, err := eng.Store().GetBlob(digest); err == nil {
			return true
		}
		if _, _, _, ok := kernel.ParseTurnItemBlobKey(digest); ok {
			if _, _, _, err := eng.ReadTurnItemBlob(context.Background(), o.ownerPrincipal(), digest); err == nil {
				return true
			}
		}
	}

	type hotEntry struct {
		sid  string
		mid  string
		proj *sessionv1.SessionProjection
	}
	var hot []hotEntry
	o.projCacheMu.Lock()
	for sid, p := range o.projCache {
		if p != nil {
			hot = append(hot, hotEntry{sid: sid, mid: p.GetSession().GetMachineId(), proj: proto.CloneOf(p)})
		}
	}
	for sid, d := range o.projDirty {
		if d.proj != nil {
			hot = append(hot, hotEntry{sid: sid, mid: d.proj.GetSession().GetMachineId(), proj: proto.CloneOf(d.proj)})
		}
	}
	o.projCacheMu.Unlock()
	for _, h := range hot {
		if o.isAccessibleCachedSession(h.sid, h.mid) && projectionReferencesBlob(h.proj, digest) {
			return true
		}
	}

	for _, sid := range linkedSessions {
		var mid string
		if o.st.db.QueryRow(`SELECT machine_id FROM sessions_cache WHERE session_id = ?`, sid).Scan(&mid) == nil && o.isAccessibleCachedSession(sid, mid) {
			return true
		}
	}

	type cachedProjRow struct {
		sid, mid string
		pb       []byte
	}
	var cachedRows []cachedProjRow
	needle := []byte(digest)
	if rows, err := o.st.db.Query(`SELECT session_id, machine_id, projection_payload FROM sessions_cache WHERE projection_payload IS NOT NULL`); err == nil {
		for rows.Next() {
			var sid, mid string
			var pb []byte
			if rows.Scan(&sid, &mid, &pb) == nil && bytes.Contains(pb, needle) {
				cachedRows = append(cachedRows, cachedProjRow{sid: sid, mid: mid, pb: append([]byte(nil), pb...)})
			}
		}
		rows.Close()
	}
	for _, r := range cachedRows {
		if !o.isAccessibleCachedSession(r.sid, r.mid) {
			continue
		}
		proj := &sessionv1.SessionProjection{}
		if proto.Unmarshal(r.pb, proj) == nil && projectionReferencesBlob(proj, digest) {
			return true
		}
	}

	if rows, err := o.st.db.Query(`SELECT req_payload FROM sessions_outbox`); err == nil {
		foundOutbox := false
		for rows.Next() {
			var b []byte
			if rows.Scan(&b) == nil && bytes.Contains(b, needle) {
				foundOutbox = true
				break
			}
		}
		rows.Close()
		if foundOutbox {
			return true
		}
	}
	return false
}

func (o *Owner) canServeCachedBlob(sessionID, machineID, digest string) bool {
	if machineID != "" && o.shr.wasShared(machineID) && !o.isOwnMachine(machineID) {
		if sessionID != "" && !o.shr.holdsGrant(machineID, sessionID) {
			return false
		}
	}
	if sessionID != "" {
		if mid := o.shr.machineOf(sessionID); mid != "" && !o.shr.holdsGrant(mid, sessionID) {
			return false
		}
		var cachedMID string
		if o.st.db.QueryRow(`SELECT machine_id FROM sessions_cache WHERE session_id = ?`, sessionID).Scan(&cachedMID) == nil &&
			cachedMID != "" && o.shr.wasShared(cachedMID) && !o.isOwnMachine(cachedMID) && !o.shr.holdsGrant(cachedMID, sessionID) {
			return false
		}
	}
	return o.isBlobReferenced(digest)
}

func isOfflineErr(err error) bool {
	if err == nil {
		return false
	}
	code := connect.CodeOf(err)
	return code == connect.CodeUnavailable || code == connect.CodeDeadlineExceeded || errors.Is(err, context.DeadlineExceeded)
}

const maxHotProjections = 16

type dirtyProjection struct {
	proj        *sessionv1.SessionProjection
	flushHeader bool
}

func (o *Owner) putHotProjectionLocked(sessionID string, proj *sessionv1.SessionProjection) {
	if sessionID == "" || proj == nil {
		return
	}
	if o.projCache == nil {
		o.projCache = make(map[string]*sessionv1.SessionProjection, maxHotProjections)
	}
	if o.projCache[sessionID] == proj && len(o.projOrder) > 0 && o.projOrder[len(o.projOrder)-1] == sessionID {
		return
	}
	if idx := slices.Index(o.projOrder, sessionID); idx >= 0 {
		o.projOrder = slices.Delete(o.projOrder, idx, idx+1)
	}
	o.projOrder = append(o.projOrder, sessionID)
	o.projCache[sessionID] = proj
	for len(o.projOrder) > maxHotProjections {
		evict := o.projOrder[0]
		o.projOrder = o.projOrder[1:]
		if d, ok := o.projDirty[evict]; ok && d.proj == nil {
			d.proj = o.projCache[evict]
			o.projDirty[evict] = d
		}
		delete(o.projCache, evict)
	}
}

// mergeSessionHeaderIntoProjection refreshes proj.Session with header metadata
// (title, status, git_status, archive/pin flags) from sess without advancing
// Progress.LastEventSeq beyond the events actually stored in proj. Otherwise a
// header-only cacheSession(sess, nil) (e.g. RefreshGitStatus or ListSessions)
// would trick GetSession(cachedOnly) / SubscribeSession(afterSeq) into skipping
// unsynced turns between proj's watermark and sess's watermark.
func mergeSessionHeaderIntoProjection(proj *sessionv1.SessionProjection, sess *sessionv1.Session) {
	if proj == nil || sess == nil {
		return
	}
	projSeq := proj.GetSession().GetProgress().GetLastEventSeq()
	if proj.Session == nil {
		for _, it := range proj.Items {
			if it.GetSeq() > projSeq {
				projSeq = it.GetSeq()
			}
		}
	}
	merged := proto.CloneOf(sess)
	if merged.Progress != nil && merged.Progress.LastEventSeq > projSeq {
		merged.Progress.LastEventSeq = projSeq
	}
	proj.Session = merged
}

func (o *Owner) updateHotSessionLocked(sess *sessionv1.Session) {
	if sess == nil || sess.SessionId == "" {
		return
	}
	if p := o.projCache[sess.SessionId]; p != nil {
		mergeSessionHeaderIntoProjection(p, sess)
	}
	if d, ok := o.projDirty[sess.SessionId]; ok && d.proj != nil {
		mergeSessionHeaderIntoProjection(d.proj, sess)
		o.projDirty[sess.SessionId] = d
	}
}

func (o *Owner) getHotProjection(sessionID string) *sessionv1.SessionProjection {
	o.projCacheMu.Lock()
	defer o.projCacheMu.Unlock()
	p := o.projCache[sessionID]
	if p != nil {
		if idx := slices.Index(o.projOrder, sessionID); idx >= 0 && idx+1 < len(o.projOrder) {
			o.projOrder = slices.Delete(o.projOrder, idx, idx+1)
			o.projOrder = append(o.projOrder, sessionID)
		}
		return proto.CloneOf(p)
	}
	if d, ok := o.projDirty[sessionID]; ok && d.proj != nil {
		return proto.CloneOf(d.proj)
	}
	return nil
}

func (o *Owner) clearHotProjections(closing bool) {
	o.projWriteMu.Lock()
	if closing {
		o.projDBClosed = true
	}
	o.projWriteMu.Unlock()

	o.projCacheMu.Lock()
	if closing {
		o.projCacheClosed = true
	}
	if o.projFlushTimer != nil {
		o.projFlushTimer.Stop()
		o.projFlushTimer = nil
	}
	clear(o.projCache)
	o.projOrder = nil
	o.projDirty = nil
	o.projCacheMu.Unlock()

	o.blobMu.Lock()
	clear(o.uploadedBlobs)
	clear(o.sessionBlobs)
	o.blobMu.Unlock()
}

func (o *Owner) flushDirtyProjections(closing bool) {
	o.projWriteMu.Lock()
	defer o.projWriteMu.Unlock()
	if o.projDBClosed {
		return
	}
	if closing {
		o.projDBClosed = true
	}

	o.projCacheMu.Lock()
	if closing {
		o.projCacheClosed = true
	}
	if o.projFlushTimer != nil {
		o.projFlushTimer.Stop()
		o.projFlushTimer = nil
	}
	batch := o.projDirty
	o.projDirty = nil
	for id, d := range batch {
		cur := o.projCache[id]
		if d.proj == nil && cur != nil {
			d.proj = proto.CloneOf(cur)
			batch[id] = d
		} else if d.proj != nil && d.proj == cur {
			// Break aliasing with projCache[id] before unlocking projCacheMu so
			// concurrent updateHotSessionLocked mutations never race proto.Marshal.
			d.proj = proto.CloneOf(d.proj)
			batch[id] = d
		}
	}
	o.projCacheMu.Unlock()

	if len(batch) == 0 {
		return
	}
	tx, txErr := o.st.db.Begin()
	for id, d := range batch {
		if d.proj == nil {
			continue
		}
		pb, err := proto.Marshal(d.proj)
		if err != nil {
			continue
		}
		if d.flushHeader && d.proj.GetSession() != nil {
			sess := d.proj.GetSession()
			if sb, sErr := proto.Marshal(sess); sErr == nil {
				archived := 0
				if sess.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED || sess.ArchivedAt != nil {
					archived = 1
				}
				updatedMs := time.Now().UnixMilli()
				if sess.UpdatedAt != nil {
					updatedMs = sess.UpdatedAt.AsTime().UnixMilli()
				}
				const q = `INSERT INTO sessions_cache(session_id, machine_id, archived, updated_at, session_payload, projection_payload)
				 VALUES(?, ?, ?, ?, ?, ?)
				 ON CONFLICT(session_id) DO UPDATE SET
				   machine_id=excluded.machine_id, archived=excluded.archived, updated_at=excluded.updated_at,
				   session_payload=excluded.session_payload, projection_payload=excluded.projection_payload`
				if txErr == nil {
					_, _ = tx.Exec(q, id, sess.MachineId, archived, updatedMs, sb, pb)
				} else {
					_, _ = o.st.db.Exec(q, id, sess.MachineId, archived, updatedMs, sb, pb)
				}
				continue
			}
		}
		const uq = `UPDATE sessions_cache SET projection_payload = ? WHERE session_id = ?`
		if txErr == nil {
			_, _ = tx.Exec(uq, pb, id)
		} else {
			_, _ = o.st.db.Exec(uq, pb, id)
		}
	}
	if txErr == nil {
		_ = tx.Commit()
	}
}

func (o *Owner) cacheSessionAsync(sess *sessionv1.Session, proj *sessionv1.SessionProjection) {
	if sess == nil || sess.SessionId == "" || kstore.SideOf(sess) != "" {
		return
	}
	// Persist the small session header synchronously so sessions_cache metadata and
	// WatchSessions subscribers update immediately without waiting on multi-MB projection serialization.
	o.cacheSession(sess, nil)
	if proj == nil {
		return
	}
	clonedProj := proto.CloneOf(proj)
	clonedProj.Session = proto.CloneOf(sess)

	o.projCacheMu.Lock()
	if o.projCacheClosed {
		o.projCacheMu.Unlock()
		return
	}
	o.putHotProjectionLocked(sess.SessionId, clonedProj)
	if o.projDirty == nil {
		o.projDirty = make(map[string]dirtyProjection)
	}
	o.projDirty[sess.SessionId] = dirtyProjection{proj: clonedProj}
	if o.projFlushTimer == nil {
		o.projFlushTimer = time.AfterFunc(100*time.Millisecond, func() {
			o.flushDirtyProjections(false)
		})
	}
	o.projCacheMu.Unlock()
}

// cacheListedSessions persists a batch of listed remote sessions in a single
// SQLite transaction and emits at most one coalesced watcher update for rows
// whose serialized header actually changed.
func (o *Owner) cacheListedSessions(sessions []*sessionv1.Session) {
	if len(sessions) == 0 {
		return
	}
	if o.rep != nil {
		for _, s := range sessions {
			if s != nil && s.SessionId != "" {
				o.rep.sessionWritten(s.SessionId, s, false)
			}
		}
	}

	o.projWriteMu.Lock()
	if o.projDBClosed {
		o.projWriteMu.Unlock()
		return
	}
	existing := make(map[string][]byte, len(sessions))
	if rows, err := o.st.db.Query(`SELECT session_id, session_payload FROM sessions_cache`); err == nil {
		for rows.Next() {
			var id string
			var b []byte
			if rows.Scan(&id, &b) == nil {
				existing[id] = append([]byte(nil), b...)
			}
		}
		rows.Close()
	}

	type encodedRow struct {
		sess      *sessionv1.Session
		payload   []byte
		archived  int
		updatedMs int64
	}
	var changed []encodedRow
	var changedSessions []*sessionv1.Session
	nowMs := time.Now().UnixMilli()
	for _, sess := range sessions {
		if sess == nil || sess.SessionId == "" {
			continue
		}
		sb, err := proto.Marshal(sess)
		if err != nil || bytes.Equal(existing[sess.SessionId], sb) {
			continue
		}
		archived := 0
		if sess.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED || sess.ArchivedAt != nil {
			archived = 1
		}
		updatedMs := nowMs
		if sess.UpdatedAt != nil {
			updatedMs = sess.UpdatedAt.AsTime().UnixMilli()
		}
		changed = append(changed, encodedRow{sess: sess, payload: sb, archived: archived, updatedMs: updatedMs})
		changedSessions = append(changedSessions, sess)
	}
	if len(changed) == 0 {
		o.projWriteMu.Unlock()
		return
	}

	o.projCacheMu.Lock()
	for _, s := range changedSessions {
		o.updateHotSessionLocked(s)
	}
	o.projCacheMu.Unlock()

	const upsertHeaderSQL = `INSERT INTO sessions_cache(session_id, machine_id, archived, updated_at, session_payload)
		 VALUES(?, ?, ?, ?, ?)
		 ON CONFLICT(session_id) DO UPDATE SET
		   machine_id=excluded.machine_id, archived=excluded.archived, updated_at=excluded.updated_at,
		   session_payload=excluded.session_payload`
	if tx, err := o.st.db.Begin(); err == nil {
		for _, r := range changed {
			_, _ = tx.Exec(upsertHeaderSQL, r.sess.SessionId, r.sess.MachineId, r.archived, r.updatedMs, r.payload)
		}
		_ = tx.Commit()
	} else {
		for _, r := range changed {
			_, _ = o.st.db.Exec(upsertHeaderSQL, r.sess.SessionId, r.sess.MachineId, r.archived, r.updatedMs, r.payload)
		}
	}
	o.projWriteMu.Unlock()

	if o.rep != nil {
		o.rep.broadcastLocalSessionChange(machine.BasicSessions(changedSessions), nil)
	}
	o.notifySessionSubs(&sessionv1.WatchSessionsResponse{Sessions: changedSessions})
}

func (o *Owner) cacheSession(sess *sessionv1.Session, proj *sessionv1.SessionProjection) {
	if sess == nil || sess.SessionId == "" || kstore.SideOf(sess) != "" {
		return
	}
	sb, err := proto.Marshal(sess)
	if err != nil {
		return
	}
	o.projWriteMu.Lock()
	if o.projDBClosed {
		o.projWriteMu.Unlock()
		return
	}
	var pb []byte
	if proj != nil {
		cloned := proto.CloneOf(proj)
		cloned.Session = proto.CloneOf(sess)
		o.projCacheMu.Lock()
		if !o.projCacheClosed {
			o.putHotProjectionLocked(sess.SessionId, cloned)
			delete(o.projDirty, sess.SessionId)
		}
		o.projCacheMu.Unlock()
		pb, _ = proto.Marshal(cloned)
	} else {
		o.projCacheMu.Lock()
		o.updateHotSessionLocked(sess)
		o.projCacheMu.Unlock()
	}
	archived := 0
	if sess.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED || sess.ArchivedAt != nil {
		archived = 1
	}
	updatedMs := time.Now().UnixMilli()
	if sess.UpdatedAt != nil {
		updatedMs = sess.UpdatedAt.AsTime().UnixMilli()
	}
	if pb != nil {
		_, _ = o.st.db.Exec(
			`INSERT INTO sessions_cache(session_id, machine_id, archived, updated_at, session_payload, projection_payload)
			 VALUES(?, ?, ?, ?, ?, ?)
			 ON CONFLICT(session_id) DO UPDATE SET
			   machine_id=excluded.machine_id, archived=excluded.archived, updated_at=excluded.updated_at,
			   session_payload=excluded.session_payload, projection_payload=excluded.projection_payload`,
			sess.SessionId, sess.MachineId, archived, updatedMs, sb, pb,
		)
	} else {
		_, _ = o.st.db.Exec(
			`INSERT INTO sessions_cache(session_id, machine_id, archived, updated_at, session_payload)
			 VALUES(?, ?, ?, ?, ?)
			 ON CONFLICT(session_id) DO UPDATE SET
			   machine_id=excluded.machine_id, archived=excluded.archived, updated_at=excluded.updated_at,
			   session_payload=excluded.session_payload`,
			sess.SessionId, sess.MachineId, archived, updatedMs, sb,
		)
	}
	o.projWriteMu.Unlock()
	if o.shr.isShared(sess.MachineId) {
		return // another owner's: kept to read, never among this owner's sessions
	}
	if o.rep != nil {
		o.rep.sessionWritten(sess.SessionId, sess, false)
		o.rep.broadcastLocalSessionChange([]*sessionv1.Session{machine.BasicSession(sess)}, nil)
	}
	o.notifySessionSubs(&sessionv1.WatchSessionsResponse{Sessions: []*sessionv1.Session{sess}})
}

func (o *Owner) removeCachedSharedSession(sessionID, machineID string) {
	if sessionID == "" {
		return
	}
	var on string
	if err := o.st.db.QueryRow(`SELECT machine_id FROM sessions_cache WHERE session_id = ?`, sessionID).Scan(&on); err == nil && on != "" && on != machineID {
		return
	}
	o.projCacheMu.Lock()
	if cur := o.projCache[sessionID]; cur != nil && cur.GetSession().GetMachineId() != "" && cur.GetSession().GetMachineId() != machineID {
		o.projCacheMu.Unlock()
		return
	}
	if d, ok := o.projDirty[sessionID]; ok && d.proj != nil && d.proj.GetSession().GetMachineId() != "" && d.proj.GetSession().GetMachineId() != machineID {
		o.projCacheMu.Unlock()
		return
	}
	o.projCacheMu.Unlock()
	o.removeCachedSession(sessionID)
}

func (o *Owner) removeCachedSession(sessionID string) {
	candidates := map[string]bool{}
	o.projWriteMu.Lock()
	o.projCacheMu.Lock()
	collectProjectionBlobDigests(o.projCache[sessionID], candidates)
	if d, ok := o.projDirty[sessionID]; ok {
		collectProjectionBlobDigests(d.proj, candidates)
	}
	delete(o.projCache, sessionID)
	delete(o.projDirty, sessionID)
	if idx := slices.Index(o.projOrder, sessionID); idx >= 0 {
		o.projOrder = slices.Delete(o.projOrder, idx, idx+1)
	}
	o.projCacheMu.Unlock()

	o.blobMu.Lock()
	for sha := range o.sessionBlobs[sessionID] {
		candidates[sha] = true
	}
	delete(o.sessionBlobs, sessionID)
	o.blobMu.Unlock()

	if !o.projDBClosed {
		var pb []byte
		if o.st.db.QueryRow(`SELECT projection_payload FROM sessions_cache WHERE session_id = ?`, sessionID).Scan(&pb) == nil && len(pb) > 0 {
			proj := &sessionv1.SessionProjection{}
			if proto.Unmarshal(pb, proj) == nil {
				collectProjectionBlobDigests(proj, candidates)
			}
		}
		if rows, err := o.st.db.Query(`SELECT sha256 FROM sessions_blobs WHERE sha256 LIKE ?`, "turnitem:"+sessionID+":%"); err == nil {
			for rows.Next() {
				var sha string
				if rows.Scan(&sha) == nil && sha != "" {
					candidates[sha] = true
				}
			}
			rows.Close()
		}
		_, _ = o.st.db.Exec(`DELETE FROM sessions_cache WHERE session_id = ?`, sessionID)
	}
	o.projWriteMu.Unlock()

	for sha := range candidates {
		if !o.isBlobReferenced(sha) {
			_, _ = o.st.db.Exec(`DELETE FROM sessions_blobs WHERE sha256 = ?`, sha)
		}
	}
	o.forgetFiles(sessionID)
	if o.rep != nil {
		o.rep.sessionWritten(sessionID, nil, true)
		o.rep.broadcastLocalSessionChange(nil, []string{sessionID})
	}
	o.notifySessionSubs(&sessionv1.WatchSessionsResponse{DeletedSessionIds: []string{sessionID}})
}

func (o *Owner) CancelQueuedSession(sessionID string) error {
	if sessionID == "" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("session_id is required"))
	}
	_, err := o.st.db.Exec(`DELETE FROM sessions_outbox WHERE session_id = ?`, sessionID)
	o.removeCachedSession(sessionID)
	return err
}

func (o *Owner) cachedSessions(includeArchived bool) []*sessionv1.Session {
	q := `SELECT session_payload FROM sessions_cache`
	if !includeArchived {
		q += ` WHERE archived = 0`
	}
	q += ` ORDER BY updated_at DESC`
	rows, err := o.st.db.Query(q)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*sessionv1.Session
	for rows.Next() {
		var b []byte
		if rows.Scan(&b) == nil {
			s := &sessionv1.Session{}
			if proto.Unmarshal(b, s) == nil && !o.shr.isShared(s.MachineId) {
				out = append(out, s)
			}
		}
	}
	return out
}

func (o *Owner) cachedSession(sessionID string) *sessionv1.Session {
	var sb []byte
	if err := o.st.db.QueryRow(`SELECT session_payload FROM sessions_cache WHERE session_id = ?`, sessionID).Scan(&sb); err == nil && len(sb) > 0 {
		sess := &sessionv1.Session{}
		if proto.Unmarshal(sb, sess) == nil {
			return sess
		}
	}
	if o.rep != nil {
		var held *sessionv1.Session
		o.rep.feeds(func(feeds map[string]*feed) {
			for _, f := range feeds {
				if s := f.sessions[sessionID]; s != nil {
					held = proto.CloneOf(s)
					return
				}
			}
		})
		if held != nil {
			return held
		}
	}
	return nil
}

func (o *Owner) cachedProjectionOnly(sessionID string) *sessionv1.SessionProjection {
	if hot := o.getHotProjection(sessionID); hot != nil {
		return hot
	}
	var sb, pb []byte
	err := o.st.db.QueryRow(`SELECT session_payload, projection_payload FROM sessions_cache WHERE session_id = ?`, sessionID).Scan(&sb, &pb)
	if err != nil || len(pb) == 0 {
		return nil
	}
	proj := &sessionv1.SessionProjection{}
	if proto.Unmarshal(pb, proj) != nil {
		return nil
	}
	if len(sb) > 0 {
		sess := &sessionv1.Session{}
		if proto.Unmarshal(sb, sess) == nil {
			mergeSessionHeaderIntoProjection(proj, sess)
		}
	}
	o.projCacheMu.Lock()
	if !o.projCacheClosed && o.projCache[sessionID] == nil {
		o.putHotProjectionLocked(sessionID, proto.CloneOf(proj))
	}
	o.projCacheMu.Unlock()
	return proj
}

func (o *Owner) cachedProjection(sessionID string) *sessionv1.SessionProjection {
	if hot := o.getHotProjection(sessionID); hot != nil {
		return hot
	}
	var sb, pb []byte
	err := o.st.db.QueryRow(`SELECT session_payload, projection_payload FROM sessions_cache WHERE session_id = ?`, sessionID).Scan(&sb, &pb)
	if err != nil {
		return nil
	}
	if len(pb) > 0 {
		proj := &sessionv1.SessionProjection{}
		if proto.Unmarshal(pb, proj) == nil {
			if len(sb) > 0 {
				sess := &sessionv1.Session{}
				if proto.Unmarshal(sb, sess) == nil {
					mergeSessionHeaderIntoProjection(proj, sess)
				}
			}
			o.projCacheMu.Lock()
			if !o.projCacheClosed && o.projCache[sessionID] == nil {
				o.putHotProjectionLocked(sessionID, proto.CloneOf(proj))
			}
			o.projCacheMu.Unlock()
			return proj
		}
	}
	if len(sb) > 0 {
		sess := &sessionv1.Session{}
		if proto.Unmarshal(sb, sess) == nil {
			// A session-only cache row has no items yet: do not report a non-zero
			// LastEventSeq, or a subsequent SubscribeSession would skip seq 1..N.
			if sess.Progress != nil {
				sess.Progress.LastEventSeq = 0
			}
			return &sessionv1.SessionProjection{Session: sess}
		}
	}
	return nil
}

func (o *Owner) notifySessionSubs(msg *sessionv1.WatchSessionsResponse) {
	o.sessionMu.Lock()
	defer o.sessionMu.Unlock()
	for ch := range o.sessionSubs {
		select {
		case ch <- msg:
		default:
		}
	}
}

func (o *Owner) wakeSessionOutbox() {
	select {
	case o.sessionWake <- struct{}{}:
	default:
	}
}

func (o *Owner) enqueueOutbox(commandID, machineID, sessionID, method, summary string, req proto.Message) error {
	// Another owner's machine: what a collaborator sends is sent now or
	// not at all (docs/collaboration-collaborator.md §5.4).
	if o.shr.isShared(machineID) {
		return connect.NewError(connect.CodeUnavailable, errors.New("the machine of this shared session is offline; send it again when it is back"))
	}
	if commandID == "" {
		commandID = "cmd_" + strings.ToLower(ulid.Make().String())
	}
	b, err := proto.Marshal(req)
	if err != nil {
		return err
	}
	_, err = o.st.db.Exec(
		`INSERT OR IGNORE INTO sessions_outbox(command_id, machine_id, session_id, method, summary, req_payload, created_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?)`,
		commandID, machineID, sessionID, method, summary, b, time.Now().UnixMilli(),
	)
	if err == nil {
		o.wakeSessionOutbox()
	}
	return err
}

func (o *Owner) syncBlobsToRemote(ctx context.Context, pm *peer.Machine, refs []*sessionv1.AttachmentRef) error {
	for _, r := range refs {
		var name, mime string
		var data []byte
		err := o.st.db.QueryRow(`SELECT name, mime_type, data FROM sessions_blobs WHERE sha256 = ?`, r.BlobSha256).Scan(&name, &mime, &data)
		if err != nil {
			if eng, _ := o.localEngineFor(""); eng != nil {
				data, name, mime, err = eng.Store().GetBlob(r.BlobSha256)
			}
		}
		if err == nil && len(data) > 0 {
			if _, uErr := pm.Session.UploadBlob(ctx, &sessionv1.UploadBlobRequest{
				Name:     name,
				MimeType: mime,
				Data:     data,
			}); uErr != nil {
				return uErr
			}
		}
	}
	return nil
}

// flushSessionOutboxLoop drains durable offline commands in FIFO order per machine
// whenever connectivity returns. While the outbox is empty it sleeps without a
// periodic timer; the retry ticker runs only while undelivered rows remain.
func (o *Owner) flushSessionOutboxLoop(ctx context.Context) {
	type doneMsg struct {
		machineID        string
		remaining, retry bool
	}
	inFlight := map[string]bool{}
	doneCh := make(chan doneMsg, 16)
	var wg sync.WaitGroup
	defer wg.Wait()

	// Whether to try again soon: what the owner saw (keepSeen) waits for the
	// machine's feed instead, which wakes this when it is back. They look at
	// old sessions of a machine that is off, and calling it again and again
	// would keep a phone's radio on.
	dispatch := func() bool {
		mOutboxPolls.Inc()
		rows, err := o.st.db.Query(`SELECT seq, command_id, machine_id, session_id, method, req_payload FROM sessions_outbox ORDER BY seq ASC`)
		if err != nil {
			return true
		}
		byMachine := map[string][]outboxRow{}
		var total int64
		retry := false
		for rows.Next() {
			var r outboxRow
			if rows.Scan(&r.seq, &r.commandID, &r.machineID, &r.sessionID, &r.method, &r.payload) == nil {
				byMachine[r.machineID] = append(byMachine[r.machineID], r)
				total++
				retry = retry || r.method != methodMarkSessionsSeen
			}
		}
		rows.Close()
		if total == 0 {
			return len(inFlight) > 0
		}
		mOutboxItems.Add(total)
		for mid, items := range byMachine {
			if inFlight[mid] {
				continue
			}
			inFlight[mid] = true
			retry := slices.ContainsFunc(items, func(r outboxRow) bool { return r.method != methodMarkSessionsSeen })
			wg.Go(func() {
				rem := o.flushMachineOutbox(ctx, mid, items)
				select {
				case doneCh <- doneMsg{machineID: mid, remaining: rem, retry: retry}:
				case <-ctx.Done():
				}
			})
		}
		return retry
	}

	pending := dispatch()
	var ticker *time.Ticker
	var tickC <-chan time.Time
	defer func() {
		if ticker != nil {
			ticker.Stop()
		}
	}()
	for {
		if pending && ticker == nil {
			ticker = time.NewTicker(1500 * time.Millisecond)
			tickC = ticker.C
		} else if !pending && ticker != nil {
			ticker.Stop()
			ticker, tickC = nil, nil
		}
		select {
		case <-ctx.Done():
			return
		case <-o.sessionWake:
			pending = dispatch()
		case <-tickC:
			pending = dispatch()
		case msg := <-doneCh:
			delete(inFlight, msg.machineID)
			if msg.remaining {
				pending = pending || msg.retry
			} else {
				pending = dispatch()
			}
		}
	}
}

type outboxRow struct {
	seq       int64
	commandID string
	machineID string
	sessionID string
	method    string
	payload   []byte
}

func (o *Owner) flushMachineOutbox(ctx context.Context, machineID string, items []outboxRow) bool {
	pm, err := o.dialRemoteSessionMachine(ctx, machineID)
	if err != nil {
		return true
	}
	rem := false
	for _, item := range items {
		if o.st.db.QueryRow(`SELECT session_id, req_payload FROM sessions_outbox WHERE seq = ?`, item.seq).Scan(&item.sessionID, &item.payload) != nil {
			continue
		}
		err = o.replayOutboxItem(ctx, pm, item)
		if err == nil {
			_, _ = o.st.db.Exec(`DELETE FROM sessions_outbox WHERE seq = ?`, item.seq)
			continue
		}
		_, _ = o.st.db.Exec(`UPDATE sessions_outbox SET attempts = attempts + 1, last_error = ? WHERE seq = ?`, err.Error(), item.seq)
		if isOfflineErr(err) {
			return true
		}
		o.recordOutboxFailure(ctx, pm, item, err)
		_, _ = o.st.db.Exec(`DELETE FROM sessions_outbox WHERE seq = ?`, item.seq)
	}
	return rem
}

func (o *Owner) recordOutboxFailure(ctx context.Context, pm *peer.Machine, item outboxRow, err error) {
	// If an optimistic offline UpdateSession (e.g. Archive) was rejected because the
	// remote session changed state (e.g. started running), reconcile from the machine
	// immediately instead of leaving stale optimistic status or zeroing LastEventSeq.
	if item.method == "UpdateSession" && pm != nil && item.sessionID != "" {
		if remote, gErr := pm.Session.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: item.sessionID}); gErr == nil && remote.GetProjection().GetSession() != nil {
			o.cacheSession(remote.Projection.Session, remote.Projection)
			return
		}
	}
	proj := o.cachedProjectionOnly(item.sessionID)
	var sess *sessionv1.Session
	if proj != nil && proj.Session != nil {
		sess = proj.Session
	} else {
		sess = o.cachedSession(item.sessionID)
	}
	if sess == nil {
		return
	}
	if sess.OfflineQueued && sess.Status == sessionv1.SessionStatus_SESSION_STATUS_CRASHED {
		return
	}
	msg := fmt.Sprintf("%s was rejected by the machine: %s", item.method, connectMessage(err))
	sess.Error = msg
	if sess.Progress == nil {
		sess.Progress = &sessionv1.SessionProgress{}
	}
	sess.Progress.LastFailure = &sessionv1.Failure{
		Kind:    sessionv1.FailureKind_FAILURE_KIND_INVALID_REQUEST,
		Message: msg,
	}
	if sess.OfflineQueued {
		sess.Status = sessionv1.SessionStatus_SESSION_STATUS_CRASHED
		sess.QueuedRunCount = 0
	}
	sess.UpdatedAt = timestamppb.Now()
	if proj != nil {
		proj.Session = sess
	}
	o.cacheSession(sess, proj)
}

func connectMessage(err error) string {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce.Message()
	}
	return err.Error()
}

func (o *Owner) replayOutboxItem(ctx context.Context, pm *peer.Machine, item outboxRow) error {
	switch item.method {
	case "StartSession":
		req := &sessionv1.StartSessionRequest{}
		if err := proto.Unmarshal(item.payload, req); err != nil {
			return err
		}
		if err := o.syncBlobsToRemote(ctx, pm, req.Attachments); err != nil {
			return err
		}
		res, err := pm.Session.StartSession(ctx, req)
		if err != nil {
			return err
		}
		realID := res.GetSession().GetSessionId()
		if item.sessionID != "" && realID != "" && item.sessionID != realID {
			o.rewriteOutboxSessionID(item.sessionID, realID)
			o.removeCachedSession(item.sessionID)
		}
		if proj, gErr := pm.Session.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: realID}); gErr == nil {
			o.cacheSession(proj.Projection.GetSession(), proj.Projection)
		} else {
			o.cacheSession(res.GetSession(), nil)
		}
		return nil

	case "DispatchMessage":
		req := &sessionv1.DispatchMessageRequest{}
		if err := proto.Unmarshal(item.payload, req); err != nil {
			return err
		}
		if err := o.syncBlobsToRemote(ctx, pm, req.Attachments); err != nil {
			return err
		}
		res, err := pm.Session.DispatchMessage(ctx, req)
		if err != nil {
			return err
		}
		o.cacheSession(res.GetSession(), nil)
		return nil

	case "ManageQueue":
		req := &sessionv1.ManageQueueRequest{}
		if err := proto.Unmarshal(item.payload, req); err != nil {
			return err
		}
		res, err := pm.Session.ManageQueue(ctx, req)
		if err != nil {
			return err
		}
		o.cacheSession(res.GetSession(), nil)
		return nil

	case "UpdateSession":
		req := &sessionv1.UpdateSessionRequest{}
		if err := proto.Unmarshal(item.payload, req); err != nil {
			return err
		}
		res, err := pm.Session.UpdateSession(ctx, req)
		if err != nil {
			return err
		}
		o.cacheSession(res.GetSession(), nil)
		return nil

	case "RespondRuntimeRequest":
		req := &sessionv1.RespondRuntimeRequestRequest{}
		if err := proto.Unmarshal(item.payload, req); err != nil {
			return err
		}
		for _, ans := range req.Answers {
			if err := o.syncBlobsToRemote(ctx, pm, ans.Attachments); err != nil {
				return err
			}
		}
		res, err := pm.Session.RespondRuntimeRequest(ctx, req)
		if err != nil {
			return err
		}
		o.cacheSession(res.GetSession(), nil)
		return nil

	case methodMarkSessionsSeen:
		req := &sessionv1.MarkSessionsSeenRequest{}
		if err := proto.Unmarshal(item.payload, req); err != nil {
			return err
		}
		_, err := pm.Session.MarkSessionsSeen(ctx, req)
		return err

	case "FinalizeSessionMigration":
		req := &sessionv1.FinalizeSessionMigrationRequest{}
		if err := proto.Unmarshal(item.payload, req); err != nil {
			return err
		}
		_, err := pm.Session.FinalizeSessionMigration(ctx, req)
		return err
	}
	return nil
}

func (o *Owner) rewriteOutboxSessionID(oldID, newID string) {
	rows, err := o.st.db.Query(`SELECT seq, method, req_payload FROM sessions_outbox WHERE session_id = ?`, oldID)
	if err != nil {
		return
	}
	type patch struct {
		seq     int64
		payload []byte
	}
	var patches []patch
	for rows.Next() {
		var seq int64
		var method string
		var raw []byte
		if rows.Scan(&seq, &method, &raw) != nil {
			continue
		}
		switch method {
		case "DispatchMessage":
			m := &sessionv1.DispatchMessageRequest{}
			if proto.Unmarshal(raw, m) == nil {
				m.SessionId = newID
				b, _ := proto.Marshal(m)
				patches = append(patches, patch{seq, b})
			}
		case "ManageQueue":
			m := &sessionv1.ManageQueueRequest{}
			if proto.Unmarshal(raw, m) == nil {
				m.SessionId = newID
				b, _ := proto.Marshal(m)
				patches = append(patches, patch{seq, b})
			}
		case "UpdateSession":
			m := &sessionv1.UpdateSessionRequest{}
			if proto.Unmarshal(raw, m) == nil {
				m.SessionId = newID
				b, _ := proto.Marshal(m)
				patches = append(patches, patch{seq, b})
			}
		}
	}
	rows.Close()
	for _, p := range patches {
		_, _ = o.st.db.Exec(`UPDATE sessions_outbox SET session_id = ?, req_payload = ? WHERE seq = ?`, newID, p.payload, p.seq)
	}
}

// ---------------------------------------------------------------------------
// Owner SessionServiceHandler Implementation

func (s *ownerSessionService) ListProviders(ctx context.Context, req *sessionv1.ListProvidersRequest) (*sessionv1.ListProvidersResponse, error) {
	o := s.o()
	if eng, _ := o.localEngineFor(req.MachineId); eng != nil {
		return eng.ListProviders(ctx, o.ownerPrincipal(), req.ProjectId, req.Refresh)
	}
	if req.MachineId == "" {
		machines, _ := o.ListMachines(ctx)
		for _, m := range machines {
			if m.Online {
				req.MachineId = m.MachineId
				break
			}
		}
	}
	if req.MachineId == "" {
		return &sessionv1.ListProvidersResponse{MaxRuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS}, nil
	}
	pm, err := o.dialRemoteSessionMachine(ctx, req.MachineId)
	if err != nil {
		return nil, err
	}
	return pm.Session.ListProviders(ctx, req)
}

func (s *ownerSessionService) UpsertProviderInstance(ctx context.Context, req *sessionv1.UpsertProviderInstanceRequest) (*sessionv1.UpsertProviderInstanceResponse, error) {
	o := s.o()
	if eng, _ := o.localEngineFor(req.MachineId); eng != nil {
		inst, err := eng.UpsertProviderInstance(ctx, o.ownerPrincipal(), req.Config)
		if err != nil {
			return nil, err
		}
		return &sessionv1.UpsertProviderInstanceResponse{Provider: inst}, nil
	}
	pm, err := o.dialRemoteSessionMachine(ctx, req.MachineId)
	if err != nil {
		return nil, err
	}
	return pm.Session.UpsertProviderInstance(ctx, req)
}

func (s *ownerSessionService) RemoveProviderInstance(ctx context.Context, req *sessionv1.RemoveProviderInstanceRequest) (*sessionv1.RemoveProviderInstanceResponse, error) {
	o := s.o()
	if eng, _ := o.localEngineFor(req.MachineId); eng != nil {
		return &sessionv1.RemoveProviderInstanceResponse{}, eng.RemoveProviderInstance(ctx, o.ownerPrincipal(), req.InstanceId)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, req.MachineId)
	if err != nil {
		return nil, err
	}
	return pm.Session.RemoveProviderInstance(ctx, req)
}

func (s *ownerSessionService) StartSession(ctx context.Context, req *sessionv1.StartSessionRequest) (*sessionv1.StartSessionResponse, error) {
	o := s.o()
	if req.CommandId == "" {
		req.CommandId = "cmd_" + strings.ToLower(ulid.Make().String())
	}
	if eng, _ := o.localEngineFor(req.MachineId); eng != nil {
		for _, r := range req.Attachments {
			var name, mime string
			var data []byte
			if o.st.db.QueryRow(`SELECT name, mime_type, data FROM sessions_blobs WHERE sha256 = ?`, r.BlobSha256).Scan(&name, &mime, &data) == nil && len(data) > 0 {
				_, _ = eng.Store().PutBlob(name, mime, data)
			}
		}
		return eng.StartSession(ctx, o.ownerPrincipal(), req)
	}
	targetMachine := req.MachineId
	if targetMachine == "" {
		machines, _ := o.ListMachines(ctx)
		if len(machines) > 0 {
			targetMachine = machines[0].MachineId
		}
	}
	if targetMachine == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("no execution machine available"))
	}
	pm, err := o.dialRemoteSessionMachine(ctx, targetMachine)
	if err == nil {
		if bErr := o.syncBlobsToRemote(ctx, pm, req.Attachments); bErr == nil {
			res, lErr := pm.Session.StartSession(ctx, req)
			if lErr == nil {
				o.cacheSession(res.GetSession(), nil)
				return res, nil
			}
			if !isOfflineErr(lErr) {
				return nil, lErr
			}
		}
	} else if !isOfflineErr(err) {
		return nil, err
	}

	tempID := "s_" + kernel.SessionPrefix(targetMachine) + "_" + strings.ToLower(ulid.Make().String())
	titleLocale := runtime.ResolveLocale(req.Locale)
	title := runtime.CleanTitle(req.Title)
	if title == "" {
		title, _ = runtime.DeriveSeedTitle(req.InitialPrompt, req.Attachments, titleLocale)
	}
	now := timestamppb.Now()
	agent := req.GetModelSelection().GetInstanceId()
	if agent == "" {
		agent = "claude"
	}
	wsMode := req.GetWorkspace().GetMode()
	if wsMode == identityv1.Workspace_WORKSPACE_UNSPECIFIED {
		wsMode = identityv1.Workspace_WORKSPACE_WORKTREE
	}
	optSession := &sessionv1.Session{
		SessionId:            tempID,
		MachineId:            targetMachine,
		ProjectId:            cmp.Or(req.ProjectId, kernel.ScratchProjectID),
		Title:                title,
		TitleLocale:          titleLocale,
		Status:               sessionv1.SessionStatus_SESSION_STATUS_QUEUED,
		Agent:                agent,
		ModelSelection:       req.ModelSelection,
		RuntimeMode:          policy.NormalizeRequested(req.RuntimeMode),
		EffectiveRuntimeMode: policy.NormalizeRequested(req.RuntimeMode),
		MaxRuntimeMode:       identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		InteractionMode:      req.InteractionMode,
		Workspace:            wsMode,
		WorkspaceStrategy:    req.Workspace,
		Actor:                o.ownerPrincipal().Actor,
		CreatedBy:            o.ownerPrincipal().Actor.GetId(),
		OfflineQueued:        true,
		QueuedRunCount:       1,
		Progress:             &sessionv1.SessionProgress{},
		CreatedAt:            now,
		UpdatedAt:            now,
	}
	optRun := &sessionv1.Run{
		RunId:     "run_" + strings.ToLower(ulid.Make().String()),
		SessionId: tempID,
		Ordinal:   1,
		Status:    sessionv1.RunStatus_RUN_STATUS_QUEUED,
		Author:    o.ownerPrincipal().Actor,
		Prompt:    req.InitialPrompt,
		CreatedAt: now,
	}
	// The message too, so the session's page shows it while it waits, as it will once sent.
	proj := &sessionv1.SessionProjection{
		Session: optSession,
		Runs:    []*sessionv1.Run{optRun},
		Items: []*sessionv1.TurnItem{{
			ItemId:      "itm_" + strings.ToLower(ulid.Make().String()),
			SessionId:   tempID,
			RunId:       optRun.RunId,
			Seq:         1,
			Kind:        sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE,
			Status:      "completed",
			Actor:       o.ownerPrincipal().Actor,
			Text:        req.InitialPrompt,
			Attachments: req.Attachments,
			CreatedAt:   now,
		}},
	}
	if err := o.enqueueOutbox(req.CommandId, targetMachine, tempID, "StartSession", title, req); err != nil {
		return nil, err
	}
	o.cacheSession(optSession, proj)
	return &sessionv1.StartSessionResponse{
		Session:       optSession,
		InitialRun:    optRun,
		QueuedOffline: true,
	}, nil
}

func mergeCachedProjectionPage(existing, incoming *sessionv1.SessionProjection, beforeItemSeq uint64) *sessionv1.SessionProjection {
	if incoming == nil {
		return existing
	}
	if existing == nil || len(existing.Items) == 0 {
		return incoming
	}
	mergeItems := func(older, newer []*sessionv1.TurnItem, runs []*sessionv1.Run) []*sessionv1.TurnItem {
		rolledBack := map[string]bool{}
		for _, r := range runs {
			if r.GetStatus() == sessionv1.RunStatus_RUN_STATUS_ROLLED_BACK {
				rolledBack[r.GetRunId()] = true
			}
		}
		byID := make(map[string]*sessionv1.TurnItem, len(older)+len(newer))
		for _, it := range older {
			if it != nil && !rolledBack[it.GetRunId()] {
				byID[it.GetItemId()] = it
			}
		}
		for _, it := range newer {
			if it != nil && !rolledBack[it.GetRunId()] {
				byID[it.GetItemId()] = it
			}
		}
		out := make([]*sessionv1.TurnItem, 0, len(byID))
		for _, it := range byID {
			out = append(out, it)
		}
		slices.SortFunc(out, func(a, b *sessionv1.TurnItem) int {
			return cmp.Compare(a.GetSeq(), b.GetSeq())
		})
		return out
	}

	if beforeItemSeq > 0 {
		if len(incoming.Items) == 0 {
			cp := proto.CloneOf(existing)
			cp.HasEarlierItems = incoming.GetHasEarlierItems()
			return cp
		}
		minExSeq := existing.Items[0].GetSeq()
		if beforeItemSeq < minExSeq {
			return existing
		}
		meta := existing
		if incoming.GetSession().GetProgress().GetLastEventSeq() > existing.GetSession().GetProgress().GetLastEventSeq() {
			meta = incoming
		}
		return &sessionv1.SessionProjection{
			Session:          meta.Session,
			Runs:             meta.Runs,
			Items:            mergeItems(incoming.Items, existing.Items, meta.Runs),
			Requests:         meta.Requests,
			Checkpoints:      meta.Checkpoints,
			ProviderSessions: meta.ProviderSessions,
			BackgroundTasks:  meta.BackgroundTasks,
			HasEarlierItems:  incoming.GetHasEarlierItems(),
		}
	}

	if !incoming.GetHasEarlierItems() || len(incoming.Items) == 0 {
		return incoming
	}
	maxExSeq := existing.Items[len(existing.Items)-1].GetSeq()
	minInSeq := incoming.Items[0].GetSeq()
	if maxExSeq < minInSeq {
		return incoming
	}
	return &sessionv1.SessionProjection{
		Session:          incoming.Session,
		Runs:             incoming.Runs,
		Items:            mergeItems(existing.Items, incoming.Items, incoming.Runs),
		Requests:         incoming.Requests,
		Checkpoints:      incoming.Checkpoints,
		ProviderSessions: incoming.ProviderSessions,
		BackgroundTasks:  incoming.BackgroundTasks,
		HasEarlierItems:  existing.GetHasEarlierItems(),
	}
}

func (s *ownerSessionService) GetSession(ctx context.Context, req *sessionv1.GetSessionRequest) (*sessionv1.GetSessionResponse, error) {
	o := s.o()
	shape := func(proj *sessionv1.SessionProjection) (*sessionv1.SessionProjection, bool) {
		if proj == nil {
			return nil, false
		}
		var hasEarlier bool
		if req.GetItemLimit() > 0 {
			proj, hasEarlier = kernel.PaginateProjection(proj, req.GetItemLimit(), req.GetBeforeItemSeq())
		} else {
			hasEarlier = proj.GetHasEarlierItems()
		}
		if req.GetCompact() {
			proj = kernel.CompactProjection(proj)
		}
		return proj, hasEarlier
	}
	if req.CachedOnly {
		if eng, _ := o.localEngineFor(""); eng != nil {
			if proj, err := eng.GetSession(ctx, o.ownerPrincipal(), req.SessionId); err == nil {
				shaped, hasEarlier := shape(proj)
				return &sessionv1.GetSessionResponse{Projection: shaped, HasEarlierItems: hasEarlier}, nil
			}
		}
		if cached := o.cachedProjectionOnly(req.SessionId); cached != nil {
			shaped, hasEarlier := shape(cached)
			return &sessionv1.GetSessionResponse{Projection: shaped, FromCache: true, HasEarlierItems: hasEarlier}, nil
		}
		return &sessionv1.GetSessionResponse{}, nil
	}
	if req.GetBeforeItemSeq() > 0 && req.GetItemLimit() > 0 {
		if existing := o.cachedProjectionOnly(req.SessionId); existing != nil && len(existing.Items) > 0 {
			minExSeq := existing.Items[0].GetSeq()
			if !existing.GetHasEarlierItems() {
				shaped, hasEarlier := shape(existing)
				return &sessionv1.GetSessionResponse{Projection: shaped, HasEarlierItems: hasEarlier}, nil
			}
			end := slices.IndexFunc(existing.Items, func(it *sessionv1.TurnItem) bool {
				return it.GetSeq() >= req.GetBeforeItemSeq()
			})
			if end < 0 {
				end = len(existing.Items)
			}
			if minExSeq < req.GetBeforeItemSeq() && end >= int(req.GetItemLimit()) {
				shaped, hasEarlier := shape(existing)
				return &sessionv1.GetSessionResponse{Projection: shaped, HasEarlierItems: hasEarlier}, nil
			}
		}
	}
	eng, machineID, err := o.resolveMachineForSession(ctx, req.SessionId)
	if err != nil {
		if cached := o.cachedProjection(req.SessionId); cached != nil {
			shaped, hasEarlier := shape(cached)
			return &sessionv1.GetSessionResponse{Projection: shaped, FromCache: true, HasEarlierItems: hasEarlier}, nil
		}
		return nil, err
	}
	if eng != nil {
		proj, err := eng.GetSession(ctx, o.ownerPrincipal(), req.SessionId)
		if err != nil {
			return nil, err
		}
		shaped, hasEarlier := shape(proj)
		return &sessionv1.GetSessionResponse{Projection: shaped, HasEarlierItems: hasEarlier}, nil
	}
	if pm, dErr := o.dialRemoteSessionMachine(ctx, machineID); dErr == nil {
		res, gErr := pm.Session.GetSession(ctx, req)
		if gErr != nil && isOfflineErr(gErr) && ctx.Err() == nil {
			if pm2, dErr2 := o.dialRemoteSessionMachine(ctx, machineID); dErr2 == nil && pm2 != pm {
				res, gErr = pm2.Session.GetSession(ctx, req)
			}
		}
		if gErr == nil {
			if !o.validateRemoteSession(machineID, req.SessionId, res.GetProjection().GetSession()) {
				return nil, connect.NewError(connect.CodePermissionDenied, errors.New("remote machine returned invalid session projection"))
			}
			var hasEarlier bool
			if req.GetItemLimit() > 0 {
				// Also paginate locally in case the remote hermeshd is an older version that returned all items.
				res.Projection, hasEarlier = kernel.PaginateProjection(res.Projection, req.GetItemLimit(), req.GetBeforeItemSeq())
				if res.GetHasEarlierItems() {
					hasEarlier = true
					if res.Projection != nil {
						res.Projection.HasEarlierItems = true
					}
				}
				res.HasEarlierItems = hasEarlier
			} else if res.GetHasEarlierItems() && res.Projection != nil {
				res.Projection.HasEarlierItems = true
			}
			if req.GetCompact() {
				res.Projection = kernel.CompactProjection(res.Projection)
			}
			toCache := mergeCachedProjectionPage(o.cachedProjectionOnly(req.SessionId), res.Projection, req.GetBeforeItemSeq())
			o.cacheSessionAsync(toCache.GetSession(), toCache)
			return res, nil
		} else if !isOfflineErr(gErr) {
			if cached := o.cachedProjection(req.SessionId); connect.CodeOf(gErr) == connect.CodeNotFound && cached.GetSession().GetOfflineQueued() {
				shaped, hasEarlier := shape(cached)
				return &sessionv1.GetSessionResponse{Projection: shaped, FromCache: true, HasEarlierItems: hasEarlier}, nil
			}
			return nil, gErr
		}
	}
	if cached := o.cachedProjection(req.SessionId); cached != nil {
		shaped, hasEarlier := shape(cached)
		return &sessionv1.GetSessionResponse{Projection: shaped, FromCache: true, HasEarlierItems: hasEarlier}, nil
	}
	return nil, connect.NewError(connect.CodeUnavailable, errors.New("machine is offline and session is not cached locally"))
}

func sortSessionSlice(out []*sessionv1.Session) {
	slices.SortFunc(out, func(a, b *sessionv1.Session) int {
		if a.Pinned != b.Pinned {
			if a.Pinned {
				return -1
			}
			return 1
		}
		return machine.NewestFirst(a, b)
	})
}

func (s *ownerSessionService) localAndCachedSessions(ctx context.Context, req *sessionv1.ListSessionsRequest) []*sessionv1.Session {
	o := s.o()
	incArch := req.IncludeArchived || req.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED
	byID := map[string]*sessionv1.Session{}
	for _, cs := range o.cachedSessions(incArch) {
		if (req.MachineId == "" || cs.MachineId == req.MachineId) && (req.ProjectId == "" || cs.ProjectId == req.ProjectId) {
			if req.Status != 0 && cs.Status != req.Status {
				continue
			}
			byID[cs.SessionId] = cs
		}
	}
	if eng, localID := o.localEngineFor(""); eng != nil && (req.MachineId == "" || req.MachineId == localID) {
		if res, err := eng.ListSessions(ctx, o.ownerPrincipal(), &sessionv1.ListSessionsRequest{
			ProjectId:       req.ProjectId,
			Status:          req.Status,
			Since:           req.Since,
			IncludeArchived: incArch,
		}); err == nil {
			for _, sess := range res.Sessions {
				byID[sess.SessionId] = sess
			}
		}
	}
	out := make([]*sessionv1.Session, 0, len(byID))
	for _, sess := range byID {
		if !incArch && sess.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
			continue
		}
		out = append(out, sess)
	}
	sortSessionSlice(out)
	if req.View == sessionv1.SessionView_SESSION_VIEW_BASIC {
		out = machine.BasicSessions(out)
	}
	return out
}

func (s *ownerSessionService) ListSessions(ctx context.Context, req *sessionv1.ListSessionsRequest) (*sessionv1.ListSessionsResponse, error) {
	o := s.o()
	incArch := req.IncludeArchived || req.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED
	byID := map[string]*sessionv1.Session{}
	for _, cs := range o.cachedSessions(incArch) {
		if (req.MachineId == "" || cs.MachineId == req.MachineId) && (req.ProjectId == "" || cs.ProjectId == req.ProjectId) {
			if req.Status != 0 && cs.Status != req.Status {
				continue
			}
			byID[cs.SessionId] = cs
		}
	}
	if eng, localID := o.localEngineFor(""); eng != nil && (req.MachineId == "" || req.MachineId == localID) {
		if res, err := eng.ListSessions(ctx, o.ownerPrincipal(), &sessionv1.ListSessionsRequest{
			ProjectId:       req.ProjectId,
			Status:          req.Status,
			Since:           req.Since,
			IncludeArchived: incArch,
		}); err == nil {
			for _, sess := range res.Sessions {
				byID[sess.SessionId] = sess
			}
		}
	}
	var targetIDs []string
	if req.MachineId != "" {
		if _, isLocal := o.localEngineFor(req.MachineId); isLocal == "" {
			if o.hasWarmTunnel(req.MachineId) {
				targetIDs = []string{req.MachineId}
			} else {
				machines, _ := o.ListMachines(ctx)
				for _, m := range machines {
					if m.MachineId == req.MachineId && m.Online {
						targetIDs = []string{req.MachineId}
						break
					}
				}
			}
		}
	} else {
		machines, _ := o.ListMachines(ctx)
		for _, m := range machines {
			if _, isLocal := o.localEngineFor(m.MachineId); isLocal != "" || !m.Online {
				continue
			}
			targetIDs = append(targetIDs, m.MachineId)
		}
	}
	var mu sync.Mutex
	var remoteListed []*sessionv1.Session
	var wg sync.WaitGroup
	for _, mid := range targetIDs {
		wg.Go(func() {
			if pm, err := o.dialRemoteSessionMachine(ctx, mid); err == nil {
				if rList, lErr := pm.Session.ListSessions(ctx, req); lErr == nil {
					mu.Lock()
					for _, sess := range rList.Sessions {
						if !o.validateRemoteSession(mid, "", sess) {
							continue
						}
						byID[sess.SessionId] = sess
						remoteListed = append(remoteListed, sess)
					}
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	o.cacheListedSessions(remoteListed)
	out := make([]*sessionv1.Session, 0, len(byID))
	for _, sess := range byID {
		if !incArch && sess.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
			continue
		}
		out = append(out, sess)
	}
	sortSessionSlice(out)
	var next *sessionv1.SessionCursor
	if req.Limit > 0 {
		out, next = onePage(out, int(req.Limit), req.Before, false)
	}
	if req.View == sessionv1.SessionView_SESSION_VIEW_BASIC {
		out = machine.BasicSessions(out)
	}
	return &sessionv1.ListSessionsResponse{Sessions: out, Next: next}, nil
}

func (s *ownerSessionService) SearchSessions(ctx context.Context, req *sessionv1.SearchSessionsRequest) (*sessionv1.SearchSessionsResponse, error) {
	o := s.o()
	byID := map[string]*sessionv1.SessionSearchHit{}
	if eng, localID := o.localEngineFor(""); eng != nil && (req.MachineId == "" || req.MachineId == localID) {
		res, err := eng.SearchSessions(ctx, o.ownerPrincipal(), req)
		if err != nil && req.MachineId == localID {
			return nil, err
		}
		if err == nil {
			for _, h := range res.GetHits() {
				if sid := h.GetSession().GetSessionId(); sid != "" {
					byID[sid] = h
				}
			}
		}
	}
	machines, _ := o.ListMachines(ctx)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, m := range machines {
		if _, isLocal := o.localEngineFor(m.MachineId); isLocal != "" || !m.Online {
			continue
		}
		if req.MachineId != "" && req.MachineId != m.MachineId {
			continue
		}
		mid := m.MachineId
		wg.Go(func() {
			if pm, err := o.dialRemoteSessionMachine(ctx, mid); err == nil {
				if rRes, sErr := pm.Session.SearchSessions(ctx, req); sErr == nil {
					mu.Lock()
					for _, h := range rRes.GetHits() {
						if !o.validateRemoteSession(mid, "", h.GetSession()) {
							continue
						}
						byID[h.GetSession().GetSessionId()] = h
					}
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	hits := make([]*sessionv1.SessionSearchHit, 0, len(byID))
	for _, h := range byID {
		hits = append(hits, h)
	}
	slices.SortFunc(hits, func(a, b *sessionv1.SessionSearchHit) int {
		return machine.NewestFirst(a.GetSession(), b.GetSession())
	})
	limit := int(req.GetLimit())
	if limit <= 0 {
		limit = 20
	} else if limit > 50 {
		limit = 50
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return &sessionv1.SearchSessionsResponse{Hits: hits}, nil
}

func (s *ownerSessionService) WatchSessions(ctx context.Context, req *sessionv1.WatchSessionsRequest, stream *connect.ServerStream[sessionv1.WatchSessionsResponse]) error {
	o := s.o()
	ch := make(chan *sessionv1.WatchSessionsResponse, 64)
	o.sessionMu.Lock()
	o.sessionSubs[ch] = struct{}{}
	o.sessionMu.Unlock()
	defer func() {
		o.sessionMu.Lock()
		delete(o.sessionSubs, ch)
		o.sessionMu.Unlock()
	}()

	if eng, _ := o.localEngineFor(""); eng != nil {
		go func() {
			_ = eng.WatchSessions(ctx, o.ownerPrincipal(), req.IncludeArchived, func(m *sessionv1.WatchSessionsResponse) error {
				if !m.Snapshot {
					select {
					case ch <- m:
					case <-ctx.Done():
					}
				}
				return nil
			})
		}()
	}

	if o.rep != nil {
		repCh := o.rep.add()
		defer o.rep.remove(repCh)
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case m, ok := <-repCh:
					if !ok {
						return
					}
					if len(m.Sessions) > 0 || len(m.DeletedSessionIds) > 0 {
						select {
						case ch <- &sessionv1.WatchSessionsResponse{Sessions: m.Sessions, DeletedSessionIds: m.DeletedSessionIds}:
						case <-ctx.Done():
							return
						}
					}
				}
			}
		}()
	}

	initial := s.localAndCachedSessions(ctx, &sessionv1.ListSessionsRequest{IncludeArchived: req.IncludeArchived, View: req.View})
	if err := stream.Send(&sessionv1.WatchSessionsResponse{Snapshot: true, Sessions: initial}); err != nil {
		return err
	}
	go func() {
		liveRes, err := s.ListSessions(ctx, &sessionv1.ListSessionsRequest{IncludeArchived: req.IncludeArchived, View: req.View})
		if err != nil || ctx.Err() != nil {
			return
		}
		select {
		case ch <- &sessionv1.WatchSessionsResponse{Snapshot: true, Sessions: liveRes.Sessions}:
		case <-ctx.Done():
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		case msg := <-ch:
			if req.View == sessionv1.SessionView_SESSION_VIEW_BASIC {
				msg = &sessionv1.WatchSessionsResponse{
					Snapshot:          msg.Snapshot,
					Sessions:          machine.BasicSessions(msg.Sessions),
					DeletedSessionIds: msg.DeletedSessionIds,
				}
			}
			if err := stream.Send(msg); err != nil {
				return err
			}
		}
	}
}

func foldSessionEventIntoProjection(proj *sessionv1.SessionProjection, ev *sessionv1.SessionEvent) *sessionv1.SessionProjection {
	if ev == nil {
		return proj
	}
	if proj == nil {
		proj = &sessionv1.SessionProjection{}
	}
	if ev.Session != nil {
		proj.Session = ev.Session
	}
	if proj.Session != nil {
		if proj.Session.Progress == nil {
			proj.Session.Progress = &sessionv1.SessionProgress{}
		}
		if ev.Seq > proj.Session.Progress.LastEventSeq {
			proj.Session.Progress.LastEventSeq = ev.Seq
		}
	}
	if ev.Run != nil {
		replaced := false
		for i, r := range proj.Runs {
			if r.RunId == ev.Run.RunId {
				proj.Runs[i] = ev.Run
				replaced = true
				break
			}
		}
		if !replaced {
			proj.Runs = append(proj.Runs, ev.Run)
		}
	}
	if ev.Item != nil {
		replaced := false
		for i, it := range proj.Items {
			if it.ItemId == ev.Item.ItemId {
				proj.Items[i] = ev.Item
				replaced = true
				break
			}
		}
		if !replaced {
			proj.Items = append(proj.Items, ev.Item)
		}
	} else if ev.TextDelta != "" && ev.TargetItemId != "" {
		for _, it := range proj.Items {
			if it.ItemId == ev.TargetItemId {
				it.Text += ev.TextDelta
				break
			}
		}
	}
	if ev.Request != nil {
		replaced := false
		for i, r := range proj.Requests {
			if r.RequestId == ev.Request.RequestId {
				proj.Requests[i] = ev.Request
				replaced = true
				break
			}
		}
		if !replaced {
			proj.Requests = append(proj.Requests, ev.Request)
		}
	}
	if ev.Checkpoint != nil {
		replaced := false
		for i, cp := range proj.Checkpoints {
			if cp.CheckpointId == ev.Checkpoint.CheckpointId {
				proj.Checkpoints[i] = ev.Checkpoint
				replaced = true
				break
			}
		}
		if !replaced {
			proj.Checkpoints = append(proj.Checkpoints, ev.Checkpoint)
		}
	}
	if ev.BackgroundTask != nil {
		replaced := false
		for i, bg := range proj.BackgroundTasks {
			if bg.TaskId == ev.BackgroundTask.TaskId {
				proj.BackgroundTasks[i] = ev.BackgroundTask
				replaced = true
				break
			}
		}
		if !replaced {
			proj.BackgroundTasks = append(proj.BackgroundTasks, ev.BackgroundTask)
		}
	}
	return proj
}

func isDeltaOnlySessionEvent(ev *sessionv1.SessionEvent) bool {
	return ev != nil &&
		ev.TextDelta != "" &&
		ev.TargetItemId != "" &&
		ev.Session == nil &&
		ev.Run == nil &&
		ev.Item == nil &&
		ev.Request == nil &&
		ev.Checkpoint == nil &&
		ev.BackgroundTask == nil
}

// cacheWatchedEvent folds an event of a remote session's watch into proj, the projection this
// device keeps of it, and caches the result; it returns the new projection.
func (o *Owner) cacheWatchedEvent(sessionID string, proj *sessionv1.SessionProjection, ev *sessionv1.SessionEvent) *sessionv1.SessionProjection {
	// Watched before the conversation was cached (a first look), the watch's own projection holds only
	// the events since; GetSession caches the whole of it meanwhile. Folded on from the watch's, the
	// newest events would be cached as the whole conversation, and with the machine away only they
	// would show: what holds more is gone on from.
	if proj == nil || o.cachedItemCount(sessionID) > len(proj.GetItems()) {
		if cached := o.cachedProjectionOnly(sessionID); cached != nil {
			proj = cached
		}
	}
	if proj == nil && ev.GetSession() == nil {
		return nil
	}
	proj = foldSessionEventIntoProjection(proj, ev)
	if proj.GetSession() != nil && kstore.SideOf(proj.Session) == "" {
		if isDeltaOnlySessionEvent(ev) {
			o.cacheDeltaOnlyEvent(sessionID, proj, ev)
			return proj
		}
		o.cacheSessionAsync(proj.GetSession(), proj)
	}
	return proj
}

// cacheDeltaOnlyEvent folds a pure TextDelta into the hot in-memory projection
// cache in-place and schedules a 100 ms coalesced SQLite flush, avoiding
// per-token SQLite transactions, multi-MB projection deep clones, and spurious
// sidebar WatchSessions broadcasts.
func (o *Owner) cacheDeltaOnlyEvent(sessionID string, watchProj *sessionv1.SessionProjection, ev *sessionv1.SessionEvent) {
	o.projCacheMu.Lock()
	defer o.projCacheMu.Unlock()
	if o.projCacheClosed {
		return
	}
	cur := o.projCache[sessionID]
	if cur == nil || cur == watchProj {
		cur = proto.CloneOf(watchProj)
	} else {
		cur = foldSessionEventIntoProjection(cur, ev)
	}
	o.putHotProjectionLocked(sessionID, cur)
	if o.projDirty == nil {
		o.projDirty = make(map[string]dirtyProjection)
	}
	o.projDirty[sessionID] = dirtyProjection{flushHeader: true}
	if o.projFlushTimer == nil {
		o.projFlushTimer = time.AfterFunc(100*time.Millisecond, func() {
			o.flushDirtyProjections(false)
		})
	}
}

// cachedItemCount is how many items the projection this device keeps in memory of a session holds.
func (o *Owner) cachedItemCount(sessionID string) int {
	o.projCacheMu.Lock()
	defer o.projCacheMu.Unlock()
	if d, ok := o.projDirty[sessionID]; ok && d.proj != nil {
		return len(d.proj.GetItems())
	}
	return len(o.projCache[sessionID].GetItems())
}

func (s *ownerSessionService) SubscribeSession(ctx context.Context, req *sessionv1.SubscribeSessionRequest, stream *connect.ServerStream[sessionv1.SessionEvent]) error {
	o := s.o()
	eng, machineID, err := o.resolveMachineForSession(ctx, req.SessionId)
	if err != nil {
		return err
	}
	if eng != nil {
		return eng.SubscribeSession(ctx, o.ownerPrincipal(), req.SessionId, req.AfterSeq, stream.Send)
	}
	var sendMu sync.Mutex
	sentSubscribed := false
	proj := o.cachedProjectionOnly(req.SessionId)
	sendEvent := func(ev *sessionv1.SessionEvent) error {
		sendMu.Lock()
		defer sendMu.Unlock()
		if ev.GetSessionId() != "" && ev.GetSessionId() != req.SessionId {
			return connect.NewError(connect.CodePermissionDenied, errors.New("remote machine sent event for wrong session"))
		}
		if o.shr.wasShared(machineID) && !o.isOwnMachine(machineID) && !o.shr.holdsGrant(machineID, req.SessionId) {
			return connect.NewError(connect.CodePermissionDenied, errors.New("session share ended"))
		}
		if ev.GetSession() != nil && !o.validateRemoteSession(machineID, req.SessionId, ev.GetSession()) {
			return connect.NewError(connect.CodePermissionDenied, errors.New("remote machine sent invalid session"))
		}
		if ev.GetType() == "session.subscribed" {
			if sentSubscribed {
				return nil
			}
			sentSubscribed = true
			if proj != nil && ev.GetSeq() <= proj.GetSession().GetProgress().GetLastEventSeq() {
				if ev.GetSession() != nil {
					proj.Session = proto.CloneOf(ev.GetSession())
					o.cacheSession(ev.GetSession(), nil)
				}
				return stream.Send(ev)
			}
		}
		proj = o.cacheWatchedEvent(req.SessionId, proj, ev)
		return stream.Send(ev)
	}
	curAfter := req.AfterSeq
	retriedFailover := false
	for {
		c, pm, err := o.dialRemoteSessionMachineWithClient(ctx, machineID)
		if err != nil {
			return err
		}
		subReq := proto.CloneOf(req)
		subReq.AfterSeq = curAfter
		hasReplacement := func() bool {
			if c != nil && c.HasReplacement(machineID, pm) {
				return true
			}
			return o.hasReplacementFor(machineID, pm)
		}

		// Legacy remote daemons block silently when already caught up at AfterSeq
		// without flushing HTTP/2 response headers until the next live event.
		// Start an RTT-aware fallback GetSession check concurrently so caught-up
		// legacy callers confirm readiness promptly without racing modern daemons
		// over higher-latency WAN/Relay links.
		fallbackDelay := 120 * time.Millisecond
		rtt := pm.RTT()
		if c != nil && c.RTT() > rtt {
			rtt = c.RTT()
		}
		if rtt > 0 {
			fallbackDelay = min(1500*time.Millisecond, max(120*time.Millisecond, 3*rtt))
		}
		var sawFirst atomic.Bool
		subCtx, cancelSub := context.WithCancel(ctx)
		var bgWG sync.WaitGroup
		bgWG.Go(func() {
			t := time.NewTimer(fallbackDelay)
			defer t.Stop()
			select {
			case <-subCtx.Done():
				return
			case <-t.C:
			}
			if sawFirst.Load() || subCtx.Err() != nil {
				return
			}
			gCtx, cancelG := context.WithTimeout(subCtx, 3*time.Second)
			res, gErr := pm.Session.GetSession(gCtx, &sessionv1.GetSessionRequest{MachineId: machineID, SessionId: req.SessionId, Compact: true})
			cancelG()
			if gErr != nil || subCtx.Err() != nil || !sawFirst.CompareAndSwap(false, true) {
				return
			}
			if p := res.GetProjection(); p != nil && o.validateRemoteSession(machineID, req.SessionId, p.GetSession()) {
				o.cacheSessionAsync(p.GetSession(), p)
				_ = sendEvent(&sessionv1.SessionEvent{
					Seq:       p.GetSession().GetProgress().GetLastEventSeq(),
					SessionId: req.SessionId,
					Type:      "session.subscribed",
					Session:   p.GetSession(),
				})
			}
		})

		var localSendErr error
		err = func() error {
			defer func() {
				cancelSub()
				bgWG.Wait()
			}()
			rStream, sErr := pm.Session.SubscribeSession(subCtx, subReq)
			if sErr != nil {
				return sErr
			}
			defer rStream.Close()
			for rStream.Receive() {
				sawFirst.Store(true)
				retriedFailover = false
				ev := rStream.Msg()
				if ev.GetSeq() > curAfter {
					curAfter = ev.GetSeq()
				}
				if err := sendEvent(ev); err != nil {
					localSendErr = err
					return err
				}
			}
			return rStream.Err()
		}()
		if localSendErr != nil {
			return localSendErr
		}
		if ctx.Err() == nil {
			if hasReplacement() {
				retriedFailover = false
				continue
			}
			if !retriedFailover && (!pm.Alive() || (err != nil && !isTerminalSubscribeError(err))) {
				retriedFailover = true
				o.forgetMachineConn(c, machineID, pm)
				continue
			}
		}
		return err
	}
}

func isTerminalSubscribeError(err error) bool {
	switch connect.CodeOf(err) {
	case connect.CodeNotFound,
		connect.CodePermissionDenied,
		connect.CodeUnauthenticated,
		connect.CodeInvalidArgument,
		connect.CodeFailedPrecondition,
		connect.CodeUnimplemented:
		return true
	}
	return false
}

func (s *ownerSessionService) DispatchMessage(ctx context.Context, req *sessionv1.DispatchMessageRequest) (*sessionv1.DispatchMessageResponse, error) {
	o := s.o()
	if req.CommandId == "" {
		req.CommandId = "cmd_" + strings.ToLower(ulid.Make().String())
	}
	eng, machineID, err := o.resolveMachineForSession(ctx, req.SessionId)
	if err != nil {
		return nil, err
	}
	if eng != nil {
		for _, r := range req.Attachments {
			var name, mime string
			var data []byte
			if o.st.db.QueryRow(`SELECT name, mime_type, data FROM sessions_blobs WHERE sha256 = ?`, r.BlobSha256).Scan(&name, &mime, &data) == nil && len(data) > 0 {
				_, _ = eng.Store().PutBlob(name, mime, data)
			}
		}
		return eng.DispatchMessage(ctx, o.ownerPrincipal(), req)
	}
	if pm, dErr := o.dialRemoteSessionMachine(ctx, machineID); dErr == nil {
		if bErr := o.syncBlobsToRemote(ctx, pm, req.Attachments); bErr == nil {
			res, mErr := pm.Session.DispatchMessage(ctx, req)
			if mErr == nil {
				o.cacheSession(res.GetSession(), nil)
				return res, nil
			}
			if !isOfflineErr(mErr) {
				return nil, mErr
			}
		}
	}
	if o.isSideChat(req.SessionId) {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("machine is offline; a side chat cannot be asked right now"))
	}
	if err := o.enqueueOutbox(req.CommandId, machineID, req.SessionId, "DispatchMessage", req.Text, req); err != nil {
		return nil, err
	}
	proj := o.cachedProjection(req.SessionId)
	var sess *sessionv1.Session
	if proj != nil && proj.Session != nil {
		sess = proj.Session
		sess.OfflineQueued = true
		sess.QueuedRunCount++
		sess.UpdatedAt = timestamppb.Now()
	} else {
		sess = &sessionv1.Session{SessionId: req.SessionId, MachineId: machineID, OfflineQueued: true, QueuedRunCount: 1, UpdatedAt: timestamppb.Now()}
	}
	nextOrder := 1000.0
	if proj != nil {
		for _, r := range proj.Runs {
			if r.QueueOrder >= nextOrder {
				nextOrder = r.QueueOrder + 1000.0
			}
		}
	}
	qRun := &sessionv1.Run{
		RunId:       "offline_" + req.CommandId,
		SessionId:   req.SessionId,
		Status:      sessionv1.RunStatus_RUN_STATUS_QUEUED,
		QueueOrder:  nextOrder,
		Author:      o.ownerPrincipal().Actor,
		Prompt:      req.Text,
		Attachments: req.Attachments,
		Quotes:      req.Quotes,
		CreatedAt:   timestamppb.Now(),
	}
	if proj != nil {
		proj.Runs = append(proj.Runs, qRun)
	}
	o.cacheSession(sess, proj)
	return &sessionv1.DispatchMessageResponse{
		Session:       sess,
		Run:           qRun,
		QueuedOffline: true,
	}, nil
}

func (s *ownerSessionService) DeliverMessage(_ context.Context, _ *sessionv1.DeliverMessageRequest) (*sessionv1.DeliverMessageResponse, error) {
	return nil, connect.NewError(connect.CodePermissionDenied, errors.New("DeliverMessage is for signed agent inboxes"))
}

func (s *ownerSessionService) InterruptSession(ctx context.Context, req *sessionv1.InterruptSessionRequest) (*sessionv1.InterruptSessionResponse, error) {
	o := s.o()
	eng, machineID, err := o.resolveMachineForSession(ctx, req.SessionId)
	if err != nil {
		return nil, err
	}
	if eng != nil {
		return eng.InterruptSession(ctx, o.ownerPrincipal(), req)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, machineID)
	if err != nil {
		return nil, err
	}
	res, err := pm.Session.InterruptSession(ctx, req)
	if err == nil {
		o.cacheSession(res.GetSession(), nil)
	}
	return res, err
}

// UpdateProposal and ResolveProposal reach the session's machine now or
// not at all: what waits for the owner lives only there, so neither is
// queued while it is offline.
func (s *ownerSessionService) UpdateProposal(ctx context.Context, req *sessionv1.UpdateProposalRequest) (*sessionv1.UpdateProposalResponse, error) {
	o := s.o()
	if req.CommandId == "" {
		req.CommandId = "cmd_" + strings.ToLower(ulid.Make().String())
	}
	eng, machineID, err := o.resolveMachineForSession(ctx, req.SessionId)
	if err != nil {
		return nil, err
	}
	if eng != nil {
		return eng.UpdateProposal(ctx, o.ownerPrincipal(), req)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, machineID)
	if err != nil {
		return nil, err
	}
	return pm.Session.UpdateProposal(ctx, req)
}

func (s *ownerSessionService) ResolveProposal(ctx context.Context, req *sessionv1.ResolveProposalRequest) (*sessionv1.ResolveProposalResponse, error) {
	o := s.o()
	if req.CommandId == "" {
		req.CommandId = "cmd_" + strings.ToLower(ulid.Make().String())
	}
	eng, machineID, err := o.resolveMachineForSession(ctx, req.SessionId)
	if err != nil {
		return nil, err
	}
	if eng != nil {
		return eng.ResolveProposal(ctx, o.ownerPrincipal(), req)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, machineID)
	if err != nil {
		return nil, err
	}
	res, err := pm.Session.ResolveProposal(ctx, req)
	if err == nil {
		o.cacheSession(res.GetSession(), nil)
	}
	return res, err
}

func (s *ownerSessionService) StopBackgroundTask(ctx context.Context, req *sessionv1.StopBackgroundTaskRequest) (*sessionv1.StopBackgroundTaskResponse, error) {
	o := s.o()
	if req.CommandId == "" {
		req.CommandId = "cmd_" + strings.ToLower(ulid.Make().String())
	}
	eng, machineID, err := o.resolveMachineForSession(ctx, req.SessionId)
	if err != nil {
		return nil, err
	}
	if eng != nil {
		return eng.StopBackgroundTask(ctx, o.ownerPrincipal(), req)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, machineID)
	if err != nil {
		return nil, err
	}
	res, err := pm.Session.StopBackgroundTask(ctx, req)
	if err == nil {
		proj := o.cachedProjectionOnly(req.SessionId)
		if proj != nil {
			stoppedByID := make(map[string]*sessionv1.BackgroundTask, len(res.GetStoppedTasks()))
			stoppedItems := map[string]bool{}
			for _, bt := range res.GetStoppedTasks() {
				if bt != nil && bt.TaskId != "" {
					stoppedByID[bt.TaskId] = bt
					if bt.ItemId != "" {
						stoppedItems[bt.ItemId] = true
					}
				}
			}
			for i, bg := range proj.BackgroundTasks {
				if updated, ok := stoppedByID[bg.GetTaskId()]; ok {
					proj.BackgroundTasks[i] = updated
					delete(stoppedByID, bg.GetTaskId())
				}
			}
			for _, bt := range res.GetStoppedTasks() {
				if bt != nil && stoppedByID[bt.TaskId] != nil {
					proj.BackgroundTasks = append(proj.BackgroundTasks, bt)
				}
			}
			for _, it := range proj.Items {
				if stoppedItems[it.GetItemId()] && it.GetStatus() == "running" {
					it.Streaming = false
					it.Status = "interrupted"
				}
			}
			if res.GetSession() != nil {
				proj.Session = res.GetSession()
			}
		}
		o.cacheSession(res.GetSession(), proj)
	}
	return res, err
}

func (s *ownerSessionService) ManageQueue(ctx context.Context, req *sessionv1.ManageQueueRequest) (*sessionv1.ManageQueueResponse, error) {
	o := s.o()
	if req.CommandId == "" {
		req.CommandId = "cmd_" + strings.ToLower(ulid.Make().String())
	}
	eng, machineID, err := o.resolveMachineForSession(ctx, req.SessionId)
	if err != nil {
		return nil, err
	}
	if eng != nil {
		return eng.ManageQueue(ctx, o.ownerPrincipal(), req)
	}
	if strings.HasPrefix(req.RunId, "offline_") {
		return o.manageOfflineOutboxRun(req)
	}
	if pm, dErr := o.dialRemoteSessionMachine(ctx, machineID); dErr == nil {
		res, mErr := pm.Session.ManageQueue(ctx, req)
		if mErr == nil {
			o.cacheSession(res.GetSession(), nil)
			return res, nil
		}
		if !isOfflineErr(mErr) {
			return nil, mErr
		}
	}
	if req.Operation == sessionv1.QueueOperation_QUEUE_OPERATION_PROMOTE_TO_STEER {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("machine is offline; cannot steer right now"))
	}
	if o.isSideChat(req.SessionId) {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("machine is offline; a side chat cannot be asked right now"))
	}
	if err := o.enqueueOutbox(req.CommandId, machineID, req.SessionId, "ManageQueue", req.Operation.String(), req); err != nil {
		return nil, err
	}
	return o.applyOfflineQueueCache(req)
}

func cachedQueuedRuns(proj *sessionv1.SessionProjection) []*sessionv1.Run {
	if proj == nil {
		return nil
	}
	shown := map[string]bool{}
	for _, it := range proj.Items {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE && it.RunId != "" {
			shown[it.RunId] = true
		}
	}
	var out []*sessionv1.Run
	for _, r := range proj.Runs {
		if r.Status == sessionv1.RunStatus_RUN_STATUS_QUEUED && !shown[r.RunId] {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b *sessionv1.Run) int { return cmp.Compare(a.QueueOrder, b.QueueOrder) })
	return out
}

func (o *Owner) manageOfflineOutboxRun(req *sessionv1.ManageQueueRequest) (*sessionv1.ManageQueueResponse, error) {
	if req.Operation == sessionv1.QueueOperation_QUEUE_OPERATION_PROMOTE_TO_STEER {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("machine is offline; cannot steer right now"))
	}
	proj := o.cachedProjection(req.SessionId)
	if proj == nil || proj.Session == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	dispatchCmdID := strings.TrimPrefix(req.RunId, "offline_")
	switch req.Operation {
	case sessionv1.QueueOperation_QUEUE_OPERATION_CANCEL:
		res, err := o.st.db.Exec(`DELETE FROM sessions_outbox WHERE session_id = ? AND command_id = ? AND method = 'DispatchMessage'`, req.SessionId, dispatchCmdID)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("run is no longer queued"))
		}
	case sessionv1.QueueOperation_QUEUE_OPERATION_EDIT:
		if strings.TrimSpace(req.Text) == "" && len(req.Attachments) == 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("edited message cannot be empty"))
		}
		var raw []byte
		if err := o.st.db.QueryRow(`SELECT req_payload FROM sessions_outbox WHERE session_id = ? AND command_id = ? AND method = 'DispatchMessage'`, req.SessionId, dispatchCmdID).Scan(&raw); err != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("run is no longer queued"))
		}
		m := &sessionv1.DispatchMessageRequest{}
		if err := proto.Unmarshal(raw, m); err != nil {
			return nil, err
		}
		m.Text = req.Text
		if req.Attachments != nil {
			m.Attachments = req.Attachments
		}
		b, err := proto.Marshal(m)
		if err != nil {
			return nil, err
		}
		if _, err := o.st.db.Exec(`UPDATE sessions_outbox SET summary = ?, req_payload = ? WHERE session_id = ? AND command_id = ? AND method = 'DispatchMessage'`, req.Text, b, req.SessionId, dispatchCmdID); err != nil {
			return nil, err
		}
	case sessionv1.QueueOperation_QUEUE_OPERATION_REORDER:
		res, err := o.applyOfflineQueueCache(req)
		if err != nil {
			return nil, err
		}
		type outboxEntry struct {
			seq     int64
			cmdID   string
			summary string
			payload []byte
		}
		rows, qErr := o.st.db.Query(`SELECT seq, command_id, summary, req_payload FROM sessions_outbox WHERE session_id = ? AND method = 'DispatchMessage' ORDER BY seq ASC`, req.SessionId)
		if qErr == nil {
			var entries []outboxEntry
			for rows.Next() {
				var e outboxEntry
				if rows.Scan(&e.seq, &e.cmdID, &e.summary, &e.payload) == nil {
					entries = append(entries, e)
				}
			}
			rows.Close()
			if len(entries) > 1 {
				orderPos := map[string]int{}
				for idx, r := range res.QueuedRuns {
					if after, ok := strings.CutPrefix(r.RunId, "offline_"); ok {
						orderPos[after] = idx
					}
				}
				sorted := slices.Clone(entries)
				slices.SortStableFunc(sorted, func(a, b outboxEntry) int {
					pa, oka := orderPos[a.cmdID]
					pb, okb := orderPos[b.cmdID]
					if oka && okb {
						return cmp.Compare(pa, pb)
					}
					return 0
				})
				for i, slot := range entries {
					_, _ = o.st.db.Exec(`UPDATE sessions_outbox SET command_id = ? WHERE seq = ?`, fmt.Sprintf("__reorder_%d_%s", i, slot.cmdID), slot.seq)
				}
				for i, slot := range entries {
					src := sorted[i]
					_, _ = o.st.db.Exec(`UPDATE sessions_outbox SET command_id = ?, summary = ?, req_payload = ? WHERE seq = ?`, src.cmdID, src.summary, src.payload, slot.seq)
				}
			}
		}
		return res, nil
	}
	return o.applyOfflineQueueCache(req)
}

func (o *Owner) applyOfflineQueueCache(req *sessionv1.ManageQueueRequest) (*sessionv1.ManageQueueResponse, error) {
	proj := o.cachedProjection(req.SessionId)
	if proj == nil || proj.Session == nil {
		return &sessionv1.ManageQueueResponse{}, nil
	}
	sess := proj.Session
	switch req.Operation {
	case sessionv1.QueueOperation_QUEUE_OPERATION_CANCEL:
		for _, r := range proj.Runs {
			if r.RunId == req.RunId && r.Status == sessionv1.RunStatus_RUN_STATUS_QUEUED {
				r.Status = sessionv1.RunStatus_RUN_STATUS_CANCELLED
				r.CompletedAt = timestamppb.Now()
			}
		}
	case sessionv1.QueueOperation_QUEUE_OPERATION_EDIT:
		for _, r := range proj.Runs {
			if r.RunId == req.RunId && r.Status == sessionv1.RunStatus_RUN_STATUS_QUEUED {
				r.Prompt = req.Text
				if req.Attachments != nil {
					r.Attachments = req.Attachments
				}
			}
		}
	case sessionv1.QueueOperation_QUEUE_OPERATION_REORDER:
		queued := cachedQueuedRuns(proj)
		idx := slices.IndexFunc(queued, func(r *sessionv1.Run) bool { return r.RunId == req.RunId })
		if idx >= 0 {
			moving := queued[idx]
			rest := slices.Delete(slices.Clone(queued), idx, idx+1)
			insertAt := len(rest)
			if req.BeforeRunId != "" {
				if bIdx := slices.IndexFunc(rest, func(r *sessionv1.Run) bool { return r.RunId == req.BeforeRunId }); bIdx >= 0 {
					insertAt = bIdx
				}
			}
			reordered := slices.Insert(rest, insertAt, moving)
			for i, r := range reordered {
				r.QueueOrder = float64((i + 1) * 1000)
			}
		}
	case sessionv1.QueueOperation_QUEUE_OPERATION_RESUME_QUEUE:
		sess.QueueHeld = false
	}
	rem := cachedQueuedRuns(proj)
	var outboxCount int
	_ = o.st.db.QueryRow(`SELECT COUNT(*) FROM sessions_outbox WHERE session_id = ?`, req.SessionId).Scan(&outboxCount)
	if outboxCount == 0 {
		sess.OfflineQueued = false
	}
	shownPending := 0
	for _, r := range proj.Runs {
		if r.Status == sessionv1.RunStatus_RUN_STATUS_QUEUED {
			shownPending++
		}
	}
	sess.QueuedRunCount = uint32(shownPending)
	sess.UpdatedAt = timestamppb.Now()
	o.cacheSession(sess, proj)
	return &sessionv1.ManageQueueResponse{Session: sess, QueuedRuns: rem}, nil
}

func (s *ownerSessionService) UpdateSession(ctx context.Context, req *sessionv1.UpdateSessionRequest) (*sessionv1.UpdateSessionResponse, error) {
	o := s.o()
	if req.CommandId == "" {
		req.CommandId = "cmd_" + strings.ToLower(ulid.Make().String())
	}
	eng, machineID, err := o.resolveMachineForSession(ctx, req.SessionId)
	if err != nil {
		return nil, err
	}
	if eng != nil {
		return eng.UpdateSession(ctx, o.ownerPrincipal(), req)
	}
	if pm, dErr := o.dialRemoteSessionMachine(ctx, machineID); dErr == nil {
		res, uErr := pm.Session.UpdateSession(ctx, req)
		if uErr == nil {
			o.cacheSession(res.GetSession(), nil)
			return res, nil
		}
		if !isOfflineErr(uErr) {
			return nil, uErr
		}
	}
	if err := o.enqueueOutbox(req.CommandId, machineID, req.SessionId, "UpdateSession", "session update", req); err != nil {
		return nil, err
	}
	sess := o.cachedSession(req.SessionId)
	if sess != nil {
		now := timestamppb.Now()
		if clean := runtime.CleanTitle(req.Title); clean != "" {
			sess.Title = clean
			sess.TitleRenamed = true
		}
		if req.HasPinned {
			sess.Pinned = req.Pinned
		}
		if req.HasArchived {
			if req.Archived {
				sess.Status = sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED
				sess.ArchivedAt = now
			} else if sess.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
				sess.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
				sess.ArchivedAt = nil
			}
		}
		sess.UpdatedAt = now
		o.cacheSession(sess, nil)
	}
	return &sessionv1.UpdateSessionResponse{Session: sess, TransitionApplied: "queued_offline"}, nil
}

const methodMarkSessionsSeen = "MarkSessionsSeen"

// MarkSessionsSeen tells each session's machine what the owner saw on this
// device. A machine that cannot be reached hears of it once it can, of each
// session the latest only. A session of another owner's is passed over:
// what they have seen of it is theirs (docs/notifications.md §4.2).
func (s *ownerSessionService) MarkSessionsSeen(ctx context.Context, req *sessionv1.MarkSessionsSeenRequest) (*sessionv1.MarkSessionsSeenResponse, error) {
	o := s.o()
	byMachine := map[string]*sessionv1.MarkSessionsSeenRequest{}
	local := &sessionv1.MarkSessionsSeenRequest{}
	var localEng *kernel.Engine
	for _, seen := range req.Sessions {
		eng, machineID, err := o.resolveMachineForSession(ctx, seen.SessionId)
		switch {
		case err != nil || o.shr.isShared(machineID):
		case eng != nil:
			localEng = eng
			local.Sessions = append(local.Sessions, seen)
		default:
			if byMachine[machineID] == nil {
				byMachine[machineID] = &sessionv1.MarkSessionsSeenRequest{}
			}
			byMachine[machineID].Sessions = append(byMachine[machineID].Sessions, seen)
		}
	}
	if localEng != nil {
		if _, err := localEng.MarkSessionsSeen(ctx, o.ownerPrincipal(), local); err != nil {
			return nil, err
		}
	}
	for machineID, r := range byMachine {
		pm, err := o.dialRemoteSessionMachine(ctx, machineID)
		if err == nil {
			_, err = pm.Session.MarkSessionsSeen(ctx, r)
		}
		// A machine of an older version keeps none: nothing to send later.
		if err != nil && isOfflineErr(err) {
			if err := o.keepSeen(machineID, r); err != nil {
				return nil, err
			}
		}
	}
	return &sessionv1.MarkSessionsSeenResponse{}, nil
}

// keepSeen keeps r for when the machine can be reached, one row a session
// (a later one takes its place). The row names no session: it is no change
// of the owner's waiting to be sent, as ListOutbox and the session show.
func (o *Owner) keepSeen(machineID string, r *sessionv1.MarkSessionsSeenRequest) error {
	for _, seen := range r.Sessions {
		b, err := proto.Marshal(&sessionv1.MarkSessionsSeenRequest{Sessions: []*sessionv1.SeenSession{seen}})
		if err != nil {
			return err
		}
		if _, err := o.st.db.Exec(`INSERT OR REPLACE INTO sessions_outbox(command_id, machine_id, session_id, method, req_payload, created_at) VALUES(?, ?, '', ?, ?, ?)`,
			"seen@"+seen.SessionId, machineID, methodMarkSessionsSeen, b, time.Now().UnixMilli()); err != nil {
			return err
		}
	}
	o.wakeSessionOutbox()
	return nil
}

func (s *ownerSessionService) RespondRuntimeRequest(ctx context.Context, req *sessionv1.RespondRuntimeRequestRequest) (*sessionv1.RespondRuntimeRequestResponse, error) {
	if req.Decline && len(req.Answers) > 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("declining a question takes no answer content"))
	}
	o := s.o()
	if req.CommandId == "" {
		req.CommandId = "cmd_" + strings.ToLower(ulid.Make().String())
	}
	eng, machineID, err := o.resolveMachineForSession(ctx, req.SessionId)
	if err != nil {
		return nil, err
	}
	if eng != nil {
		return eng.RespondRuntimeRequest(ctx, o.ownerPrincipal(), req)
	}
	if pm, dErr := o.dialRemoteSessionMachine(ctx, machineID); dErr == nil {
		for _, ans := range req.Answers {
			_ = o.syncBlobsToRemote(ctx, pm, ans.Attachments)
		}
		res, rErr := pm.Session.RespondRuntimeRequest(ctx, req)
		if rErr == nil {
			o.cacheSession(res.GetSession(), nil)
			return res, nil
		}
		if !isOfflineErr(rErr) {
			return nil, rErr
		}
	}
	if req.SecretValue != "" {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("machine is offline; secret values are never stored in offline outbox"))
	}
	if err := o.enqueueOutbox(req.CommandId, machineID, req.SessionId, "RespondRuntimeRequest", req.RequestId, req); err != nil {
		return nil, err
	}
	proj := o.cachedProjection(req.SessionId)
	return &sessionv1.RespondRuntimeRequestResponse{
		Session:       proj.GetSession(),
		QueuedOffline: true,
	}, nil
}

func (s *ownerSessionService) ListCheckpoints(ctx context.Context, req *sessionv1.ListCheckpointsRequest) (*sessionv1.ListCheckpointsResponse, error) {
	o := s.o()
	eng, machineID, err := o.resolveMachineForSession(ctx, req.SessionId)
	if err != nil {
		return nil, err
	}
	if eng != nil {
		list, err := eng.ListCheckpoints(ctx, o.ownerPrincipal(), req.SessionId)
		if err != nil {
			return nil, err
		}
		return &sessionv1.ListCheckpointsResponse{Checkpoints: list}, nil
	}
	pm, err := o.dialRemoteSessionMachine(ctx, machineID)
	if err != nil {
		if proj := o.cachedProjection(req.SessionId); proj != nil {
			return &sessionv1.ListCheckpointsResponse{Checkpoints: proj.Checkpoints}, nil
		}
		return nil, err
	}
	return pm.Session.ListCheckpoints(ctx, req)
}

func (s *ownerSessionService) RollbackCheckpoint(ctx context.Context, req *sessionv1.RollbackCheckpointRequest) (*sessionv1.RollbackCheckpointResponse, error) {
	o := s.o()
	eng, machineID, err := o.resolveMachineForSession(ctx, req.SessionId)
	if err != nil {
		return nil, err
	}
	if eng != nil {
		return eng.RollbackCheckpoint(ctx, o.ownerPrincipal(), req)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, machineID)
	if err != nil {
		return nil, err
	}
	res, err := pm.Session.RollbackCheckpoint(ctx, req)
	if err == nil {
		o.cacheSession(res.GetSession(), nil)
	}
	return res, err
}

func (s *ownerSessionService) GetDiff(ctx context.Context, req *sessionv1.GetDiffRequest) (*sessionv1.GetDiffResponse, error) {
	o := s.o()
	eng, machineID, err := o.resolveMachineForSession(ctx, req.SessionId)
	if err != nil {
		return nil, err
	}
	if eng != nil {
		return eng.GetDiff(ctx, o.ownerPrincipal(), req)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, machineID)
	if err != nil {
		return nil, err
	}
	return pm.Session.GetDiff(ctx, req)
}

func (s *ownerSessionService) ForkSession(ctx context.Context, req *sessionv1.ForkSessionRequest) (*sessionv1.ForkSessionResponse, error) {
	o := s.o()
	eng, machineID, err := o.resolveMachineForSession(ctx, req.SourceSessionId)
	if err != nil {
		return nil, err
	}
	if eng != nil {
		return eng.ForkSession(ctx, o.ownerPrincipal(), req)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, machineID)
	if err != nil {
		return nil, err
	}
	res, err := pm.Session.ForkSession(ctx, req)
	if err == nil {
		o.cacheSession(res.GetSession(), nil)
	}
	return res, err
}

func (s *ownerSessionService) OpenSideChat(ctx context.Context, req *sessionv1.OpenSideChatRequest) (*sessionv1.OpenSideChatResponse, error) {
	o := s.o()
	eng, machineID, err := o.resolveMachineForSession(ctx, req.ParentSessionId)
	if err != nil {
		return nil, err
	}
	if eng != nil {
		return eng.OpenSideChat(ctx, o.ownerPrincipal(), req)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, machineID)
	if err != nil {
		return nil, err
	}
	return pm.Session.OpenSideChat(ctx, req)
}

// isSideChat: a session kept here says sessionID is its side chat. Side chats themselves are
// not kept (cacheSession): no list of the owner's sessions has them, and nothing is asked in
// one with its machine away.
func (o *Owner) isSideChat(sessionID string) bool {
	return slices.ContainsFunc(o.cachedSessions(true), func(s *sessionv1.Session) bool {
		return s.GetSideChat().GetSessionId() == sessionID
	})
}

func (s *ownerSessionService) ListImportableSessions(ctx context.Context, req *sessionv1.ListImportableSessionsRequest) (*sessionv1.ListImportableSessionsResponse, error) {
	o := s.o()
	if eng, _ := o.localEngineFor(req.MachineId); eng != nil {
		return eng.ListImportableSessions(ctx, o.ownerPrincipal(), req)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, req.MachineId)
	if err != nil {
		return nil, err
	}
	return pm.Session.ListImportableSessions(ctx, req)
}

func (s *ownerSessionService) ImportSession(ctx context.Context, req *sessionv1.ImportSessionRequest) (*sessionv1.ImportSessionResponse, error) {
	o := s.o()
	if req.CommandId == "" {
		req.CommandId = "cmd_" + strings.ToLower(ulid.Make().String())
	}
	if req.ProjectId == "" {
		item := &sessionv1.ImportItem{Folder: req.Folder}
		if err := o.addImportProjects(ctx, req.MachineId, []*sessionv1.ImportItem{item}); err != nil {
			return nil, err
		}
		req.ProjectId = item.ProjectId
	}
	if eng, _ := o.localEngineFor(req.MachineId); eng != nil {
		return eng.ImportSession(ctx, o.ownerPrincipal(), req)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, req.MachineId)
	if err != nil {
		return nil, err
	}
	res, err := pm.Session.ImportSession(ctx, req)
	if err == nil {
		o.cacheSession(res.GetSession(), nil)
	}
	return res, err
}

func (s *ownerSessionService) ImportSessions(ctx context.Context, req *sessionv1.ImportSessionsRequest) (*sessionv1.ImportSessionsResponse, error) {
	o := s.o()
	if req.CommandId == "" {
		req.CommandId = "cmd_" + strings.ToLower(ulid.Make().String())
	}
	if err := o.addImportProjects(ctx, req.MachineId, req.Items); err != nil {
		return nil, err
	}
	if eng, _ := o.localEngineFor(req.MachineId); eng != nil {
		return eng.ImportSessions(ctx, o.ownerPrincipal(), req)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, req.MachineId)
	if err != nil {
		return nil, err
	}
	return pm.Session.ImportSessions(ctx, req)
}

func (s *ownerSessionService) GetImportJob(ctx context.Context, req *sessionv1.GetImportJobRequest) (*sessionv1.ImportJob, error) {
	o := s.o()
	if eng, _ := o.localEngineFor(req.MachineId); eng != nil {
		return eng.GetImportJob(ctx, o.ownerPrincipal(), req)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, req.MachineId)
	if err != nil {
		return nil, err
	}
	return pm.Session.GetImportJob(ctx, req)
}

func (s *ownerSessionService) StopImportJob(ctx context.Context, req *sessionv1.StopImportJobRequest) (*sessionv1.ImportJob, error) {
	o := s.o()
	if eng, _ := o.localEngineFor(req.MachineId); eng != nil {
		return eng.StopImportJob(ctx, o.ownerPrincipal(), req)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, req.MachineId)
	if err != nil {
		return nil, err
	}
	return pm.Session.StopImportJob(ctx, req)
}

func (s *ownerSessionService) SetAutoImport(ctx context.Context, req *sessionv1.SetAutoImportRequest) (*sessionv1.SetAutoImportResponse, error) {
	o := s.o()
	if eng, _ := o.localEngineFor(req.MachineId); eng != nil {
		return eng.SetAutoImport(ctx, o.ownerPrincipal(), req)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, req.MachineId)
	if err != nil {
		return nil, err
	}
	return pm.Session.SetAutoImport(ctx, req)
}

// addImportProjects adds a project, named after its folder, for each item whose folder is
// none yet: an imported session is in a project (docs/session-import.md §3).
func (o *Owner) addImportProjects(ctx context.Context, machineID string, items []*sessionv1.ImportItem) error {
	var missing []*sessionv1.ImportItem
	for _, it := range items {
		if it.ProjectId == "" {
			if strings.TrimSpace(it.Folder) == "" {
				return connect.NewError(connect.CodeInvalidArgument, errors.New("a project or a folder is required"))
			}
			missing = append(missing, it)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	res, err := o.ListProjects(ctx, machineID)
	if err != nil {
		return err
	}
	m, err := o.findMachine(ctx, machineID)
	if err != nil {
		return err
	}
	o.machineStatus([]*localv1.Machine{m})
	// One whose status is not here now is taken to be no older.
	anyScript := m.Status == nil || slices.Contains(m.Status.Abilities, identity.UnicodeProjectNames)
	taken, byPath := map[string]bool{}, map[string]string{}
	for _, p := range res.GetProjects() {
		taken[p.ProjectId] = true
		byPath[filepath.Clean(p.Path)] = p.ProjectId
	}
	for _, it := range missing {
		dir := filepath.Clean(it.Folder)
		if id := byPath[dir]; id != "" {
			it.ProjectId = id
			continue
		}
		id := importProjectID(dir, anyScript, taken)
		if err := o.AddProject(ctx, &localv1.AddProjectRequest{MachineId: machineID, ProjectId: id, Path: dir}); err != nil {
			return err
		}
		taken[id], byPath[dir], it.ProjectId = true, id, id
	}
	return nil
}

// importProjectID names a project after its folder, as a project id may be on its machine
// (identity.ProjectIDFromFolder), and unlike the names taken.
func importProjectID(dir string, anyScript bool, taken map[string]bool) string {
	base := identity.ProjectIDFromFolder(filepath.Base(dir), anyScript, 56)
	if base == kernel.ScratchProjectID {
		base = "project"
	}
	id := base
	for i := 2; taken[id]; i++ {
		id = fmt.Sprintf("%s-%d", base, i)
	}
	return id
}

func (s *ownerSessionService) DeleteSession(ctx context.Context, req *sessionv1.DeleteSessionRequest) (*sessionv1.DeleteSessionResponse, error) {
	o := s.o()
	eng, machineID, err := o.resolveMachineForSession(ctx, req.SessionId)
	if err != nil {
		return nil, err
	}
	if !o.shr.wasShared(machineID) || o.isOwnMachine(machineID) {
		// First: a page left behind would have nowhere to be ended from.
		if err := o.unpublishSession(ctx, req.SessionId); err != nil {
			return nil, connect.NewError(connect.CodeOf(err), fmt.Errorf("the session was not deleted, as sharing it could not be stopped: %s", connectMessage(err)))
		}
	}
	if eng != nil {
		if err := eng.DeleteSession(ctx, o.ownerPrincipal(), req.SessionId); err != nil {
			if connect.CodeOf(err) == connect.CodeNotFound {
				o.removeCachedSession(req.SessionId)
				o.revokeSharesOf(req.SessionId)
			}
			return nil, err
		}
		o.removeCachedSession(req.SessionId)
		o.revokeSharesOf(req.SessionId)
		return &sessionv1.DeleteSessionResponse{}, nil
	}
	if o.shr.wasShared(machineID) && !o.isOwnMachine(machineID) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("this session is shared with you; only its owner deletes it"))
	}
	cached := o.cachedSession(req.SessionId)
	pm, dErr := o.dialRemoteSessionMachine(ctx, machineID)
	if dErr != nil {
		if !cached.GetOfflineQueued() {
			return nil, dErr
		}
	} else {
		if _, err := pm.Session.DeleteSession(ctx, req); err != nil {
			if connect.CodeOf(err) == connect.CodeUnavailable && ctx.Err() == nil {
				if pm2, dErr2 := o.dialRemoteSessionMachine(ctx, machineID); dErr2 == nil && pm2 != pm {
					_, err = pm2.Session.DeleteSession(ctx, req)
				}
			}
			if err != nil && connect.CodeOf(err) != connect.CodeNotFound {
				return nil, err
			}
		}
	}
	_, _ = o.st.db.Exec(`DELETE FROM sessions_outbox WHERE session_id = ?`, req.SessionId)
	o.removeCachedSession(req.SessionId)
	// A deleted session is shared with nobody.
	o.revokeSharesOf(req.SessionId)
	return &sessionv1.DeleteSessionResponse{}, nil
}

func (s *ownerSessionService) UploadBlob(_ context.Context, req *sessionv1.UploadBlobRequest) (*sessionv1.UploadBlobResponse, error) {
	if len(req.Data) > 64<<20 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("attachment exceeds 64 MiB limit"))
	}
	o := s.o()
	if eng, _ := o.localEngineFor(""); eng != nil {
		ref, err := eng.Store().PutBlob(req.Name, req.MimeType, req.Data)
		if err == nil {
			return &sessionv1.UploadBlobResponse{Attachment: ref}, nil
		}
	}
	sum := sha256.Sum256(req.Data)
	digest := hex.EncodeToString(sum[:])
	name := req.Name
	if name == "" {
		name = "attachment"
	}
	mime := req.MimeType
	if mime == "" {
		mime = "application/octet-stream"
	}
	_, err := o.st.db.Exec(
		`INSERT OR IGNORE INTO sessions_blobs(sha256, name, mime_type, data, created_at) VALUES(?, ?, ?, ?, ?)`,
		digest, name, mime, req.Data, time.Now().UnixMilli(),
	)
	if err != nil {
		return nil, err
	}
	o.noteUploadedBlob(digest)
	return &sessionv1.UploadBlobResponse{
		Attachment: &sessionv1.AttachmentRef{
			BlobSha256: digest,
			Name:       name,
			MimeType:   mime,
			SizeBytes:  uint64(len(req.Data)),
		},
	}, nil
}

func (s *ownerSessionService) DownloadBlob(ctx context.Context, req *sessionv1.DownloadBlobRequest) (*sessionv1.DownloadBlobResponse, error) {
	o := s.o()
	readLocalBlob := func(eng *kernel.Engine) (*sessionv1.DownloadBlobResponse, bool, error) {
		if _, _, _, ok := kernel.ParseTurnItemBlobKey(req.BlobSha256); ok {
			data, name, mime, err := eng.ReadTurnItemBlob(ctx, o.ownerPrincipal(), req.BlobSha256)
			if err == nil {
				return &sessionv1.DownloadBlobResponse{Data: data, Name: name, MimeType: mime, SizeBytes: uint64(len(data))}, true, nil
			}
			if connect.CodeOf(err) == connect.CodeNotFound {
				return nil, false, nil
			}
			return nil, true, err
		}
		if data, name, mime, err := eng.Store().GetBlob(req.BlobSha256); err == nil {
			return &sessionv1.DownloadBlobResponse{Data: data, Name: name, MimeType: mime, SizeBytes: uint64(len(data))}, true, nil
		}
		return nil, false, nil
	}

	// A blob is the named machine's: another holding the same bytes does not
	// answer for it (it outlasts the session there that deleted it).
	if req.MachineId == "" {
		if eng, _ := o.localEngineFor(""); eng != nil {
			if res, handled, err := readLocalBlob(eng); handled {
				return res, err
			}
		}
	}
	sessionID := req.SessionId
	if sessionID == "" {
		if parsedSID, _, _, ok := kernel.ParseTurnItemBlobKey(req.BlobSha256); ok {
			sessionID = parsedSID
		}
	}
	var name, mime string
	var data []byte
	if err := o.st.db.QueryRow(`SELECT name, mime_type, data FROM sessions_blobs WHERE sha256 = ?`, req.BlobSha256).Scan(&name, &mime, &data); err == nil {
		if o.canServeCachedBlob(sessionID, req.MachineId, req.BlobSha256) {
			return &sessionv1.DownloadBlobResponse{Data: data, Name: name, MimeType: mime, SizeBytes: uint64(len(data))}, nil
		}
		if !o.isBlobReferenced(req.BlobSha256) {
			_, _ = o.st.db.Exec(`DELETE FROM sessions_blobs WHERE sha256 = ?`, req.BlobSha256)
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	machineID := req.MachineId
	if machineID == "" && sessionID != "" {
		if eng, mid, err := o.resolveMachineForSession(ctx, sessionID); err == nil {
			if eng != nil {
				if res, handled, lErr := readLocalBlob(eng); handled {
					return res, lErr
				}
				return nil, connect.NewError(connect.CodeNotFound, errors.New("blob not found"))
			}
			machineID = mid
		}
	}
	if machineID != "" {
		if eng, _ := o.localEngineFor(machineID); eng != nil {
			if res, handled, lErr := readLocalBlob(eng); handled {
				return res, lErr
			}
			return nil, connect.NewError(connect.CodeNotFound, errors.New("blob not found"))
		}
		pm, dErr := o.dialRemoteSessionMachine(ctx, machineID)
		if dErr != nil {
			return nil, dErr
		}
		res, rErr := pm.Session.DownloadBlob(ctx, req)
		if rErr != nil && isOfflineErr(rErr) && ctx.Err() == nil {
			if pm2, dErr2 := o.dialRemoteSessionMachine(ctx, machineID); dErr2 == nil && pm2 != pm {
				res, rErr = pm2.Session.DownloadBlob(ctx, req)
			}
		}
		if rErr == nil && len(res.GetData()) > 0 && len(res.GetData()) <= 8<<20 {
			_, _ = o.st.db.Exec(
				`INSERT OR IGNORE INTO sessions_blobs(sha256, name, mime_type, data, created_at) VALUES(?, ?, ?, ?, ?)`,
				req.BlobSha256, res.GetName(), res.GetMimeType(), res.GetData(), time.Now().UnixMilli(),
			)
			o.noteSessionBlob(sessionID, req.BlobSha256)
		}
		return res, rErr
	}
	return nil, connect.NewError(connect.CodeNotFound, errors.New("blob not found"))
}

func (s *ownerSessionService) ListOutbox(_ context.Context, req *sessionv1.ListOutboxRequest) (*sessionv1.ListOutboxResponse, error) {
	o := s.o()
	q := `SELECT command_id, machine_id, session_id, method, summary, last_error, created_at FROM sessions_outbox WHERE method != ?`
	args := []any{methodMarkSessionsSeen}
	if req.MachineId != "" {
		q += ` AND machine_id = ?`
		args = append(args, req.MachineId)
	}
	q += ` ORDER BY seq ASC`
	rows, err := o.st.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*sessionv1.OutboxEntry
	for rows.Next() {
		var e sessionv1.OutboxEntry
		var createdMs int64
		if rows.Scan(&e.CommandId, &e.MachineId, &e.SessionId, &e.Method, &e.Summary, &e.LastError, &createdMs) == nil {
			e.CreatedAt = timestamppb.New(time.UnixMilli(createdMs))
			out = append(out, &e)
		}
	}
	return &sessionv1.ListOutboxResponse{Entries: out}, nil
}

func (s *ownerSessionService) RunCommand(ctx context.Context, req *sessionv1.RunCommandRequest, stream *connect.ServerStream[sessionv1.RunCommandEvent]) error {
	o := s.o()
	eng, machineID, err := o.resolveMachineForSession(ctx, req.SessionId)
	if err != nil {
		return err
	}
	if eng != nil {
		return eng.RunCommand(ctx, o.ownerPrincipal(), req, stream.Send)
	}
	pm, err := o.dialRemoteSessionMachine(ctx, machineID)
	if err != nil {
		return err
	}
	rStream, err := pm.Session.RunCommand(ctx, req)
	if err != nil {
		return err
	}
	defer rStream.Close()
	for rStream.Receive() {
		if err := stream.Send(rStream.Msg()); err != nil {
			return err
		}
	}
	return rStream.Err()
}

// CheckArchive asks each session's machine. A session whose machine does not answer, or is of
// an older version, is left out: its worktree is kept unless it proves safe to remove.
func (s *ownerSessionService) CheckArchive(ctx context.Context, req *sessionv1.CheckArchiveRequest) (*sessionv1.CheckArchiveResponse, error) {
	o := s.o()
	var local *kernel.Engine
	byMachine := map[string]*sessionv1.CheckArchiveRequest{}
	for _, id := range req.SessionIds {
		eng, machineID, err := o.resolveMachineForSession(ctx, id)
		if err != nil {
			continue
		}
		if eng != nil {
			local, machineID = eng, ""
		}
		if byMachine[machineID] == nil {
			byMachine[machineID] = &sessionv1.CheckArchiveRequest{MachineId: machineID}
		}
		byMachine[machineID].SessionIds = append(byMachine[machineID].SessionIds, id)
	}
	res := &sessionv1.CheckArchiveResponse{}
	for machineID, r := range byMachine {
		var part *sessionv1.CheckArchiveResponse
		var err error
		if machineID == "" {
			part, err = local.CheckArchive(ctx, o.ownerPrincipal(), r)
		} else {
			rCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			var pm *peer.Machine
			if pm, err = o.dialRemoteSessionMachine(rCtx, machineID); err == nil {
				part, err = pm.Session.CheckArchive(rCtx, r)
			}
			cancel()
		}
		if err == nil {
			res.Checks = append(res.Checks, part.Checks...)
		}
	}
	return res, nil
}

func (s *ownerSessionService) RefreshGitStatus(ctx context.Context, req *sessionv1.RefreshGitStatusRequest) (*sessionv1.RefreshGitStatusResponse, error) {
	o := s.o()
	remoteTimeout := 5 * time.Second
	if req.GetSyncRemote() {
		remoteTimeout = 8 * time.Second
	}
	if len(req.SessionIds) == 0 {
		if req.MachineId != "" {
			if eng, _ := o.localEngineFor(req.MachineId); eng != nil {
				return eng.RefreshGitStatusWithOptions(ctx, o.ownerPrincipal(), &sessionv1.RefreshGitStatusRequest{
					SyncRemote: req.SyncRemote,
					Force:      req.Force,
				})
			}
			rCtx, cancel := context.WithTimeout(ctx, remoteTimeout)
			defer cancel()
			pm, err := o.dialRemoteSessionMachine(rCtx, req.MachineId)
			if err != nil {
				if isOfflineErr(err) {
					return &sessionv1.RefreshGitStatusResponse{}, nil
				}
				return nil, err
			}
			res, err := pm.Session.RefreshGitStatus(rCtx, req)
			if err != nil {
				if isOfflineErr(err) {
					return &sessionv1.RefreshGitStatusResponse{}, nil
				}
				return nil, err
			}
			for _, sess := range res.Sessions {
				o.cacheSession(sess, nil)
			}
			return res, nil
		}

		var out []*sessionv1.Session
		var mu sync.Mutex
		var wg sync.WaitGroup
		if eng, _ := o.localEngineFor(""); eng != nil {
			wg.Go(func() {
				if res, err := eng.RefreshGitStatusWithOptions(ctx, o.ownerPrincipal(), &sessionv1.RefreshGitStatusRequest{
					SyncRemote: req.SyncRemote,
					Force:      req.Force,
				}); err == nil {
					mu.Lock()
					out = append(out, res.Sessions...)
					mu.Unlock()
				}
			})
		}
		machines, _ := o.ListMachines(ctx)
		for _, m := range machines {
			if _, isLocal := o.localEngineFor(m.MachineId); isLocal != "" || !m.Online {
				continue
			}
			mid := m.MachineId
			wg.Go(func() {
				rCtx, cancel := context.WithTimeout(ctx, remoteTimeout)
				defer cancel()
				pm, err := o.dialRemoteSessionMachine(rCtx, mid)
				if err != nil {
					return
				}
				res, err := pm.Session.RefreshGitStatus(rCtx, &sessionv1.RefreshGitStatusRequest{
					MachineId:  mid,
					SyncRemote: req.SyncRemote,
					Force:      req.Force,
				})
				if err != nil {
					return
				}
				for _, sess := range res.Sessions {
					o.cacheSession(sess, nil)
				}
				mu.Lock()
				out = append(out, res.Sessions...)
				mu.Unlock()
			})
		}
		wg.Wait()
		return &sessionv1.RefreshGitStatusResponse{Sessions: out}, nil
	}

	var localEng *kernel.Engine
	var localIDs []string
	remoteByMachine := map[string][]string{}
	if req.MachineId != "" {
		if eng, _ := o.localEngineFor(req.MachineId); eng != nil {
			localEng = eng
			localIDs = req.SessionIds
		} else {
			remoteByMachine[req.MachineId] = req.SessionIds
		}
	} else {
		for _, sid := range req.SessionIds {
			eng, mid, err := o.resolveMachineForSession(ctx, sid)
			if err != nil {
				continue
			}
			if eng != nil {
				localEng = eng
				localIDs = append(localIDs, sid)
			} else if mid != "" {
				remoteByMachine[mid] = append(remoteByMachine[mid], sid)
			}
		}
	}

	var out []*sessionv1.Session
	var mu sync.Mutex
	var wg sync.WaitGroup
	if localEng != nil && len(localIDs) > 0 {
		wg.Go(func() {
			if res, err := localEng.RefreshGitStatusWithOptions(ctx, o.ownerPrincipal(), &sessionv1.RefreshGitStatusRequest{
				SessionIds: localIDs,
				SyncRemote: req.SyncRemote,
				Force:      req.Force,
			}); err == nil {
				mu.Lock()
				out = append(out, res.Sessions...)
				mu.Unlock()
			}
		})
	}
	for mid, ids := range remoteByMachine {
		mid, ids := mid, ids
		wg.Go(func() {
			rCtx, cancel := context.WithTimeout(ctx, remoteTimeout)
			defer cancel()
			pm, err := o.dialRemoteSessionMachine(rCtx, mid)
			if err != nil {
				return
			}
			res, err := pm.Session.RefreshGitStatus(rCtx, &sessionv1.RefreshGitStatusRequest{
				MachineId:  mid,
				SessionIds: ids,
				SyncRemote: req.SyncRemote,
				Force:      req.Force,
			})
			if err != nil {
				return
			}
			for _, sess := range res.Sessions {
				o.cacheSession(sess, nil)
			}
			mu.Lock()
			out = append(out, res.Sessions...)
			mu.Unlock()
		})
	}
	wg.Wait()
	return &sessionv1.RefreshGitStatusResponse{Sessions: out}, nil
}

func (s *ownerSessionService) ResolvePullRequests(ctx context.Context, req *sessionv1.ResolvePullRequestsRequest) (*sessionv1.ResolvePullRequestsResponse, error) {
	o := s.o()
	if eng, _ := o.localEngineFor(""); eng != nil {
		res, err := eng.ResolvePullRequests(ctx, o.ownerPrincipal(), req)
		if err == nil {
			allFound := true
			for _, pr := range res.GetPullRequests() {
				if !pr.Found {
					allFound = false
					break
				}
			}
			if allFound || (req.GetMachineId() == "" && req.GetSessionId() == "") {
				return res, nil
			}
			// Fall back to the target remote machine only when a ref missed locally (e.g. remote-only GHE host).
			var remoteMid string
			if req.GetMachineId() != "" {
				if _, isLocal := o.localEngineFor(req.MachineId); isLocal == "" {
					remoteMid = req.MachineId
				}
			} else if req.GetSessionId() != "" {
				if remEng, mid, mErr := o.resolveMachineForSession(ctx, req.SessionId); mErr == nil && remEng == nil {
					remoteMid = mid
				}
			}
			if remoteMid == "" {
				return res, nil
			}
			rCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			pm, dErr := o.dialRemoteSessionMachine(rCtx, remoteMid)
			if dErr != nil {
				return res, nil
			}
			remRes, rErr := pm.Session.ResolvePullRequests(rCtx, req)
			if rErr != nil {
				return res, nil
			}
			byKey := make(map[string]*sessionv1.ResolvedPullRequest, len(remRes.PullRequests))
			for _, pr := range remRes.PullRequests {
				if pr.Found {
					k := fmt.Sprintf("%s/%s/%s#%d", strings.ToLower(pr.Host), strings.ToLower(pr.Owner), strings.ToLower(pr.Repo), pr.Number)
					byKey[k] = pr
				}
			}
			for i, pr := range res.PullRequests {
				if !pr.Found {
					k := fmt.Sprintf("%s/%s/%s#%d", strings.ToLower(pr.Host), strings.ToLower(pr.Owner), strings.ToLower(pr.Repo), pr.Number)
					if hit, ok := byKey[k]; ok {
						res.PullRequests[i] = hit
					}
				}
			}
			hosts := make(map[string]bool, len(res.KnownHosts)+len(remRes.KnownHosts))
			for _, h := range res.KnownHosts {
				hosts[h] = true
			}
			for _, h := range remRes.KnownHosts {
				hosts[h] = true
			}
			mergedHosts := make([]string, 0, len(hosts))
			for h := range hosts {
				mergedHosts = append(mergedHosts, h)
			}
			slices.Sort(mergedHosts)
			res.KnownHosts = mergedHosts
			return res, nil
		}
	}

	// No local engine (e.g. mobile / pure client device): ask the target remote machine or first online machine.
	var targetMid string
	if req.GetMachineId() != "" {
		targetMid = req.MachineId
	} else if req.GetSessionId() != "" {
		if _, mid, err := o.resolveMachineForSession(ctx, req.SessionId); err == nil {
			targetMid = mid
		}
	}
	if targetMid == "" {
		machines, _ := o.ListMachines(ctx)
		for _, m := range machines {
			if m.Online {
				targetMid = m.MachineId
				break
			}
		}
	}
	if targetMid == "" {
		return &sessionv1.ResolvePullRequestsResponse{}, nil
	}
	rCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	pm, err := o.dialRemoteSessionMachine(rCtx, targetMid)
	if err != nil {
		return &sessionv1.ResolvePullRequestsResponse{}, nil
	}
	res, err := pm.Session.ResolvePullRequests(rCtx, req)
	if err != nil {
		return &sessionv1.ResolvePullRequestsResponse{}, nil
	}
	return res, nil
}

// broadcastLocalSessionChange notifies WatchSessions and Watch screens when an
// offline-queued session changes locally.
func (r *replica) broadcastLocalSessionChange(sessions []*sessionv1.Session, deleted []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.src != nil && (len(sessions) > 0 || len(deleted) > 0) {
		r.broadcastLocked(r.src, &localv1.WatchSessionsResponse{Sessions: sessions, DeletedSessionIds: deleted})
	}
	r.kickLocked()
}
