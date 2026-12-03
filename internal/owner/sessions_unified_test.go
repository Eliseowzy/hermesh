package owner

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

func TestOfflineOutboxStartDispatchAndCancel(t *testing.T) {
	ctx := context.Background()
	d, err := Open(Config{DataDir: filepath.Join(t.TempDir(), "owner"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	svc := &ownerSessionService{d: d}

	// 1. Offline StartSession creates an optimistic queued session and outbox entry.
	up, err := svc.UploadBlob(ctx, &sessionv1.UploadBlobRequest{
		MachineId: "m_remote_offline",
		Name:      "photo.jpg",
		MimeType:  "image/jpeg",
		Data:      []byte("jpeg-bytes"),
	})
	if err != nil || up.GetAttachment().GetBlobSha256() == "" {
		t.Fatalf("UploadBlob: %v %+v", err, up)
	}
	started, err := svc.StartSession(ctx, &sessionv1.StartSessionRequest{
		MachineId:     "m_remote_offline",
		ProjectId:     "demo",
		Title:         "Offline task",
		InitialPrompt: "implement auth",
		Attachments:   []*sessionv1.AttachmentRef{up.Attachment},
	})
	if err != nil {
		t.Fatalf("offline StartSession: %v", err)
	}
	if !started.QueuedOffline || !started.Session.OfflineQueued {
		t.Fatalf("expected queued_offline=true, got %+v", started)
	}
	tempID := started.Session.SessionId

	// Local DownloadBlob serves the uploaded attachment immediately even while the target machine is offline.
	dl, err := svc.DownloadBlob(ctx, &sessionv1.DownloadBlobRequest{
		MachineId:  "m_remote_offline",
		SessionId:  tempID,
		BlobSha256: up.Attachment.BlobSha256,
	})
	if err != nil || string(dl.GetData()) != "jpeg-bytes" {
		t.Fatalf("offline DownloadBlob: %v %+v", err, dl)
	}

	// 2. Follow-up DispatchMessage on offline-queued session appends to outbox and cached projection.
	disp, err := svc.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{
		SessionId: tempID,
		Text:      "also add tests",
	})
	if err != nil {
		t.Fatalf("offline DispatchMessage: %v", err)
	}
	if !disp.QueuedOffline || disp.Session.QueuedRunCount != 2 {
		t.Fatalf("expected QueuedRunCount=2, got %+v", disp)
	}

	got, err := svc.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: tempID})
	if err != nil || len(got.Projection.GetRuns()) != 2 {
		t.Fatalf("GetSession cached projection: %v %+v", err, got)
	}
	// The first message is in it, so its page shows it while it waits.
	if items := got.Projection.GetItems(); len(items) == 0 || items[0].Kind != sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE || items[0].Text != "implement auth" || items[0].RunId != started.InitialRun.RunId {
		t.Fatalf("the waiting message: %+v", items)
	}

	// 3. DeleteSession cancels the offline-queued session and clears outbox + cache.
	if _, err := svc.DeleteSession(ctx, &sessionv1.DeleteSessionRequest{SessionId: tempID}); err != nil {
		t.Fatalf("DeleteSession offline-queued: %v", err)
	}
	if d.owner().cachedProjection(tempID) != nil {
		t.Fatalf("expected cached projection removed after DeleteSession")
	}
	var outboxCount int
	_ = d.owner().st.db.QueryRow(`SELECT COUNT(*) FROM sessions_outbox WHERE session_id = ?`, tempID).Scan(&outboxCount)
	if outboxCount != 0 {
		t.Fatalf("expected outbox cleared after DeleteSession, got %d rows", outboxCount)
	}
}

func TestSessionOnlyCacheFallbackZeroesLastEventSeq(t *testing.T) {
	ctx := context.Background()
	d, err := Open(Config{DataDir: filepath.Join(t.TempDir(), "owner"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// Simulates StartSession succeeding on a remote machine (last_event_seq=3) and
	// caching only the Session row before GetSession fetches the full projection.
	sid := "s_remote_01testseq"
	d.owner().cacheSession(&sessionv1.Session{
		SessionId: sid,
		MachineId: "m_remote_unreachable",
		ProjectId: "hermesh",
		Status:    sessionv1.SessionStatus_SESSION_STATUS_RUNNING,
		Progress:  &sessionv1.SessionProgress{LastEventSeq: 3},
	}, nil)

	svc := &ownerSessionService{d: d}
	res, err := svc.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sid})
	if err != nil {
		t.Fatalf("GetSession fallback: %v", err)
	}
	if !res.FromCache {
		t.Fatalf("expected FromCache=true")
	}
	if len(res.Projection.GetItems()) != 0 {
		t.Fatalf("expected empty items in session-only fallback, got %d", len(res.Projection.GetItems()))
	}
	if got := res.Projection.GetSession().GetProgress().GetLastEventSeq(); got != 0 {
		t.Fatalf("session-only fallback must report LastEventSeq=0 (not %d) so SubscribeSession does not skip seq 1..3", got)
	}
}

func TestOfflineUpdateSessionArchivesAndPreservesSeq(t *testing.T) {
	ctx := context.Background()
	d, err := Open(Config{DataDir: filepath.Join(t.TempDir(), "owner"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	sid := "s_remote_archive_offline"
	d.owner().cacheSession(&sessionv1.Session{
		SessionId: sid,
		MachineId: "m_remote_unreachable",
		ProjectId: "hermesh",
		Title:     "iOS archive fix",
		Status:    sessionv1.SessionStatus_SESSION_STATUS_IDLE,
		Progress:  &sessionv1.SessionProgress{LastEventSeq: 12},
	}, nil)

	svc := &ownerSessionService{d: d}
	archRes, err := svc.UpdateSession(ctx, &sessionv1.UpdateSessionRequest{
		SessionId:   sid,
		HasArchived: true,
		Archived:    true,
	})
	if err != nil {
		t.Fatalf("offline archive UpdateSession: %v", err)
	}
	if archRes.TransitionApplied != "queued_offline" || archRes.GetSession().GetStatus() != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
		t.Fatalf("expected optimistic archived session, got %+v", archRes)
	}
	if got := archRes.GetSession().GetProgress().GetLastEventSeq(); got != 12 {
		t.Fatalf("expected LastEventSeq=12 preserved for mergeSessions, got %d", got)
	}
	if activeOnly := d.owner().cachedSessions(false); len(activeOnly) != 0 {
		t.Fatalf("expected archived session hidden from unarchived cache query, got %+v", activeOnly)
	}
	if all := d.owner().cachedSessions(true); len(all) != 1 || all[0].Status != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
		t.Fatalf("expected archived session in includeArchived cache query, got %+v", all)
	}

	// Rapid offline Undo (Unarchive) -> Rename -> Archive flapping preserves LastEventSeq and exact status.
	unarchRes, err := svc.UpdateSession(ctx, &sessionv1.UpdateSessionRequest{
		SessionId: sid, HasArchived: true, Archived: false,
	})
	if err != nil || unarchRes.GetSession().GetStatus() != sessionv1.SessionStatus_SESSION_STATUS_IDLE || unarchRes.GetSession().GetProgress().GetLastEventSeq() != 12 {
		t.Fatalf("offline unarchive: %v %+v", err, unarchRes)
	}
	renRes, err := svc.UpdateSession(ctx, &sessionv1.UpdateSessionRequest{
		SessionId: sid, Title: "  Renamed Offline  ", HasPinned: true, Pinned: true,
	})
	if err != nil || renRes.GetSession().GetTitle() != "Renamed Offline" || !renRes.GetSession().GetPinned() {
		t.Fatalf("offline rename+pin: %v %+v", err, renRes)
	}

	// Simulate outbox replay failure when GetSession is unavailable: LastEventSeq must NOT be zeroed!
	d.owner().recordOutboxFailure(ctx, nil, outboxRow{sessionID: sid, method: "UpdateSession"}, connect.NewError(connect.CodeFailedPrecondition, errors.New("cannot archive while running")))
	afterFail := d.owner().cachedSession(sid)
	if afterFail == nil || afterFail.GetProgress().GetLastEventSeq() != 12 {
		t.Fatalf("recordOutboxFailure clobbered LastEventSeq: %+v", afterFail)
	}
}

func TestOfflineQueueManageEditReorderCancelAndSteerError(t *testing.T) {
	ctx := context.Background()
	d, err := Open(Config{DataDir: filepath.Join(t.TempDir(), "owner"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	svc := &ownerSessionService{d: d}
	started, err := svc.StartSession(ctx, &sessionv1.StartSessionRequest{
		MachineId:     "m_remote_offline",
		ProjectId:     "demo",
		Title:         "Offline queue ops",
		InitialPrompt: "initial offline prompt",
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	sid := started.Session.SessionId

	q1, _ := svc.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{SessionId: sid, Text: "follow 1"})
	q2, _ := svc.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{SessionId: sid, Text: "follow 2 cancel"})
	q3, _ := svc.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{SessionId: sid, Text: "follow 3 move first"})

	// Steer Now while machine is offline must fail loudly with CodeUnavailable instead of silently succeeding.
	_, steerErr := svc.ManageQueue(ctx, &sessionv1.ManageQueueRequest{
		SessionId: sid,
		Operation: sessionv1.QueueOperation_QUEUE_OPERATION_PROMOTE_TO_STEER,
		RunId:     q1.Run.RunId,
	})
	if connect.CodeOf(steerErr) != connect.CodeUnavailable {
		t.Fatalf("expected CodeUnavailable when steering offline, got %v", steerErr)
	}

	// Edit q1, Cancel q2, Reorder q3 before q1 locally while offline.
	if _, err := svc.ManageQueue(ctx, &sessionv1.ManageQueueRequest{
		SessionId: sid, Operation: sessionv1.QueueOperation_QUEUE_OPERATION_EDIT, RunId: q1.Run.RunId, Text: "follow 1 edited",
	}); err != nil {
		t.Fatalf("offline EDIT: %v", err)
	}
	if _, err := svc.ManageQueue(ctx, &sessionv1.ManageQueueRequest{
		SessionId: sid, Operation: sessionv1.QueueOperation_QUEUE_OPERATION_CANCEL, RunId: q2.Run.RunId,
	}); err != nil {
		t.Fatalf("offline CANCEL: %v", err)
	}
	reordered, err := svc.ManageQueue(ctx, &sessionv1.ManageQueueRequest{
		SessionId: sid, Operation: sessionv1.QueueOperation_QUEUE_OPERATION_REORDER, RunId: q3.Run.RunId, BeforeRunId: q1.Run.RunId,
	})
	if err != nil {
		t.Fatalf("offline REORDER: %v", err)
	}
	if len(reordered.QueuedRuns) != 2 || reordered.QueuedRuns[0].Prompt != "follow 3 move first" || reordered.QueuedRuns[1].Prompt != "follow 1 edited" {
		t.Fatalf("unexpected cached queued runs after offline ops: %+v", reordered.QueuedRuns)
	}

	outbox, err := svc.ListOutbox(ctx, &sessionv1.ListOutboxRequest{MachineId: "m_remote_offline"})
	if err != nil {
		t.Fatalf("ListOutbox: %v", err)
	}
	if len(outbox.Entries) != 3 || outbox.Entries[1].Summary != "follow 3 move first" || outbox.Entries[2].Summary != "follow 1 edited" {
		t.Fatalf("unexpected outbox entries after offline edit/cancel/reorder: %+v", outbox.Entries)
	}
}

func TestGetSessionPaginationAndContiguousCacheMerge(t *testing.T) {
	ctx := context.Background()
	d, err := Open(Config{DataDir: filepath.Join(t.TempDir(), "owner"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	sid := "s_remote_paginated"
	var fullItems []*sessionv1.TurnItem
	var runs []*sessionv1.Run
	var seq uint64
	for turn := 1; turn <= 10; turn++ {
		rid := "run_" + string(rune('a'+turn-1))
		runs = append(runs, &sessionv1.Run{
			RunId:     rid,
			SessionId: sid,
			Ordinal:   uint32(turn),
			Status:    sessionv1.RunStatus_RUN_STATUS_COMPLETED,
		})
		for k := 0; k < 4; k++ {
			seq++
			kind := sessionv1.TurnItemKind_TURN_ITEM_KIND_TOOL_CALL
			if k == 0 {
				kind = sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE
			} else if k == 3 {
				kind = sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE
			}
			fullItems = append(fullItems, &sessionv1.TurnItem{
				ItemId:    rid + "_it_" + string(rune('0'+k)),
				SessionId: sid,
				RunId:     rid,
				Seq:       seq,
				Kind:      kind,
				Status:    "completed",
				Text:      "item",
			})
		}
	}
	sess := &sessionv1.Session{
		SessionId: sid,
		MachineId: "m_remote_offline",
		ProjectId: "hermesh",
		Status:    sessionv1.SessionStatus_SESSION_STATUS_IDLE,
		Progress:  &sessionv1.SessionProgress{LastEventSeq: seq, TurnCount: 10},
	}
	fullProj := &sessionv1.SessionProjection{Session: sess, Runs: runs, Items: fullItems}
	d.owner().cacheSession(sess, fullProj)

	svc := &ownerSessionService{d: d}

	// 1. Tail page with ItemLimit=10 snaps backward to complete run boundaries (3 full turns = 12 items: seq 29..40).
	tailRes, err := svc.GetSession(ctx, &sessionv1.GetSessionRequest{
		SessionId:  sid,
		CachedOnly: true,
		Compact:    true,
		ItemLimit:  10,
	})
	if err != nil {
		t.Fatalf("tail GetSession: %v", err)
	}
	if !tailRes.HasEarlierItems || !tailRes.Projection.GetHasEarlierItems() {
		t.Fatalf("expected HasEarlierItems=true on tail page")
	}
	if got := len(tailRes.Projection.GetItems()); got != 12 || tailRes.Projection.Items[0].Seq != 29 || tailRes.Projection.Items[got-1].Seq != 40 {
		t.Fatalf("unexpected tail slice: len=%d first=%d last=%d", got, tailRes.Projection.Items[0].Seq, tailRes.Projection.Items[got-1].Seq)
	}

	// 2. Walk backward with BeforeItemSeq until reaching seq=1 with zero gaps or duplicates.
	var collected []uint64
	for _, it := range tailRes.Projection.GetItems() {
		collected = append(collected, it.Seq)
	}
	cursor := tailRes.Projection.Items[0].Seq
	hasEarlier := tailRes.HasEarlierItems
	pages := 1
	for hasEarlier {
		pages++
		pageRes, pErr := svc.GetSession(ctx, &sessionv1.GetSessionRequest{
			SessionId:     sid,
			Compact:       true,
			ItemLimit:     10,
			BeforeItemSeq: cursor,
		})
		if pErr != nil {
			t.Fatalf("earlier GetSession(before=%d): %v", cursor, pErr)
		}
		var pageSeqs []uint64
		for _, it := range pageRes.Projection.GetItems() {
			pageSeqs = append(pageSeqs, it.Seq)
		}
		collected = append(pageSeqs, collected...)
		hasEarlier = pageRes.HasEarlierItems
		if len(pageRes.Projection.GetItems()) == 0 {
			break
		}
		cursor = pageRes.Projection.Items[0].Seq
	}
	if len(collected) != 40 || collected[0] != 1 || collected[39] != 40 || pages < 3 {
		t.Fatalf("expected 40 contiguous items across >=3 pages, got len=%d pages=%d seqs=%v", len(collected), pages, collected)
	}
	for i, s := range collected {
		if s != uint64(i+1) {
			t.Fatalf("non-contiguous seq at index %d: got %d", i, s)
		}
	}

	// 3. Disjoint tail merge replaces stale cache cleanly without creating a middle sequence hole,
	//    while overlapping tail merge preserves earlier cached items.
	stale := &sessionv1.SessionProjection{
		Session: sess,
		Runs:    runs[:2],
		Items:   fullItems[:8], // seq 1..8
	}
	disjointTail := &sessionv1.SessionProjection{
		Session:         sess,
		Runs:            runs,
		Items:           fullItems[28:], // seq 29..40
		HasEarlierItems: true,
	}
	mergedDisjoint := mergeCachedProjectionPage(stale, disjointTail, 0)
	if len(mergedDisjoint.Items) != 12 || mergedDisjoint.Items[0].Seq != 29 || !mergedDisjoint.HasEarlierItems {
		t.Fatalf("disjoint tail merge must not create hole: len=%d first=%d hasEarlier=%v", len(mergedDisjoint.Items), mergedDisjoint.Items[0].Seq, mergedDisjoint.HasEarlierItems)
	}

	overlappingBase := &sessionv1.SessionProjection{
		Session:         sess,
		Runs:            runs[:8],
		Items:           fullItems[:32], // seq 1..32, complete from start
		HasEarlierItems: false,
	}
	mergedOverlap := mergeCachedProjectionPage(overlappingBase, disjointTail, 0)
	if len(mergedOverlap.Items) != 40 || mergedOverlap.Items[0].Seq != 1 || mergedOverlap.Items[39].Seq != 40 || mergedOverlap.HasEarlierItems {
		t.Fatalf("overlapping tail merge should keep full 1..40 suffix: len=%d hasEarlier=%v", len(mergedOverlap.Items), mergedOverlap.HasEarlierItems)
	}
}

// A remote session watched before its conversation was cached (a first look,
// GetSession answering meanwhile) keeps the whole conversation in the cache:
// the watch's events go on from it, not from nothing, so with the machine away
// every message still shows, not only the newest.
func TestWatchedEventsFoldIntoTheCachedConversation(t *testing.T) {
	d, err := Open(Config{DataDir: filepath.Join(t.TempDir(), "owner"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	o := d.owner()

	sid := "s_remote_01watchfold"
	sess := &sessionv1.Session{SessionId: sid, MachineId: "m_remote", Progress: &sessionv1.SessionProgress{LastEventSeq: 2}}
	o.cacheSession(sess, &sessionv1.SessionProjection{Session: sess, Items: []*sessionv1.TurnItem{
		{ItemId: "i1", SessionId: sid}, {ItemId: "i2", SessionId: sid},
	}})

	// The watch began before that was cached: it holds no projection.
	proj := o.cacheWatchedEvent(sid, nil, &sessionv1.SessionEvent{
		Seq: 3, SessionId: sid, Type: "item.created", Item: &sessionv1.TurnItem{ItemId: "i3", SessionId: sid},
	})
	var ids []string
	for _, it := range o.cachedProjectionOnly(sid).GetItems() {
		ids = append(ids, it.ItemId)
	}
	if len(proj.GetItems()) != 3 || strings.Join(ids, ",") != "i1,i2,i3" {
		t.Fatalf("cached items %v, watch's %d: want the whole conversation, i1,i2,i3", ids, len(proj.GetItems()))
	}

	// The other order: the watch's first events came before GetSession cached the conversation.
	watch := &sessionv1.SessionProjection{Session: sess, Items: []*sessionv1.TurnItem{{ItemId: "i3", SessionId: sid}}}
	o.cacheSession(sess, &sessionv1.SessionProjection{Session: sess, Items: []*sessionv1.TurnItem{
		{ItemId: "i1", SessionId: sid}, {ItemId: "i2", SessionId: sid}, {ItemId: "i3", SessionId: sid},
	}})
	o.cacheWatchedEvent(sid, watch, &sessionv1.SessionEvent{
		Seq: 4, SessionId: sid, Type: "item.created", Item: &sessionv1.TurnItem{ItemId: "i4", SessionId: sid},
	})
	ids = nil
	for _, it := range o.cachedProjectionOnly(sid).GetItems() {
		ids = append(ids, it.ItemId)
	}
	if strings.Join(ids, ",") != "i1,i2,i3,i4" {
		t.Fatalf("cached items %v after the watch went on: want i1,i2,i3,i4", ids)
	}
}

func TestHeaderOnlyCacheUpdatePreservesProjectionEventWatermark(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "owner")
	d, err := Open(Config{DataDir: dir, NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	o := d.owner()

	sid := "s_remote_01watermark"
	sess22 := &sessionv1.Session{
		SessionId: sid,
		MachineId: "m_remote",
		Title:     "排查办公网远程连接卡死",
		Progress:  &sessionv1.SessionProgress{TurnCount: 22, LastEventSeq: 154},
	}
	o.cacheSession(sess22, &sessionv1.SessionProjection{
		Session: sess22,
		Items: []*sessionv1.TurnItem{
			{ItemId: "a_22", SessionId: sid, Seq: 154, Text: "第 22 轮结论"},
		},
	})

	// Simulate RefreshGitStatus / ListSessions writing a newer session header (seq=168)
	// without fetching the missing Turn 23..24 projection items yet.
	sess24 := &sessionv1.Session{
		SessionId: sid,
		MachineId: "m_remote",
		Title:     "排查办公网远程连接卡死（已更新）",
		GitStatus: &sessionv1.GitStatus{PrNumber: 102, PrTitle: "Fix watermark"},
		Progress:  &sessionv1.SessionProgress{TurnCount: 24, LastEventSeq: 168},
	}
	o.cacheSession(sess24, nil)

	// 1. Hot in-memory projection gets fresh header metadata while keeping LastEventSeq=154.
	hot := o.cachedProjectionOnly(sid)
	if hot == nil || hot.GetSession().GetProgress().GetLastEventSeq() != 154 {
		t.Fatalf("hot projection watermark = %d, want 154", hot.GetSession().GetProgress().GetLastEventSeq())
	}
	if hot.GetSession().GetGitStatus().GetPrNumber() != 102 || hot.GetSession().GetTitle() != sess24.Title {
		t.Fatalf("hot projection metadata not updated: %+v", hot.GetSession())
	}
	// Sidebar session list cache still exposes the true latest remote LastEventSeq=168.
	listed := o.cachedSessions(false)
	if len(listed) != 1 || listed[0].GetProgress().GetLastEventSeq() != 168 {
		t.Fatalf("listed cachedSessions = %+v, want seq=168", listed)
	}

	// 2. Restarting Owner reloads from SQLite sessions_cache and preserves the same invariant.
	d.Close()
	d2, err := Open(Config{DataDir: dir, NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	cold := d2.owner().cachedProjectionOnly(sid)
	if cold == nil || cold.GetSession().GetProgress().GetLastEventSeq() != 154 {
		t.Fatalf("cold SQLite projection watermark = %d, want 154", cold.GetSession().GetProgress().GetLastEventSeq())
	}
	if cold.GetSession().GetGitStatus().GetPrNumber() != 102 || cold.GetSession().GetTitle() != sess24.Title {
		t.Fatalf("cold SQLite projection metadata not updated: %+v", cold.GetSession())
	}
}
