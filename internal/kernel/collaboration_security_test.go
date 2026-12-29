package kernel

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
)

// K1b & K1a: Store.BlobPath rejects non-hex64 / traversal digests, BuildContextHandoffWithDetails
// never embeds host paths for invalid digests, all incoming AttachmentRef entrypoints reject
// invalid digests and excessive attachment counts, and approved answer attachments stay downloadable.
func TestSecurityK1_BlobPathValidationAndApprovedAnswerAttachments(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	eng, _, _ := openTestEngine(t, dataDir, time.Minute)
	defer eng.Close()

	blobsDir := filepath.Clean(filepath.Join(dataDir, "blobs"))
	for _, bad := range []string{
		"../../../../etc/passwd",
		"../sessions.db",
		"short",
		strings.Repeat("A", 64),
		strings.Repeat("g", 64),
	} {
		if got := eng.Store().BlobPath(bad); got != "" {
			t.Fatalf("Store.BlobPath(%q) = %q, want empty string", bad, got)
		}
	}
	validDigest := strings.Repeat("a", 64)
	if got := eng.Store().BlobPath(validDigest); !strings.HasPrefix(got, blobsDir+string(filepath.Separator)) {
		t.Fatalf("Store.BlobPath(valid) = %q, want under %q", got, blobsDir)
	}

	handoff := BuildContextHandoffWithDetails(
		[]*sessionv1.TurnItem{{
			ItemId: "itm_1",
			Kind:   sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE,
			Text:   "summarize attachment",
			Attachments: []*sessionv1.AttachmentRef{{
				Name:       "x.txt",
				BlobSha256: "../../../../etc/passwd",
			}},
		}},
		nil,
		nil,
		eng.attachmentPath("session"),
		16000,
	)
	if strings.Contains(handoff, "etc/passwd") {
		t.Fatalf("handoff leaked traversal path: %q", handoff)
	}
	if !strings.Contains(handoff, "[Attached file: x.txt]") {
		t.Fatalf("expected sanitized attachment label in handoff, got %q", handoff)
	}

	repo := initGitProject(t)
	if err := eng.SyncWorkspace("p_k1", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}
	owner := OwnerPrincipal("owner", "Owner")

	// StartSession rejects invalid attachment digest.
	if _, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "p_k1",
		InitialPrompt: "say turn1",
		Attachments:   []*sessionv1.AttachmentRef{{Name: "bad.txt", BlobSha256: "../../../../etc/passwd"}},
	}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("StartSession with invalid BlobSha256: got %v, want InvalidArgument", err)
	}

	started, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "p_k1",
		InitialPrompt: "say turn1",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := started.GetSession().GetSessionId()
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	// DispatchMessage rejects invalid digest and > maxMessageAttachments.
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId:   sid,
		Text:        "say turn2",
		Attachments: []*sessionv1.AttachmentRef{{Name: "passwd.txt", BlobSha256: "../../../../etc/passwd"}},
	}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("DispatchMessage with traversal BlobSha256: got %v, want InvalidArgument", err)
	}

	validAtt, err := eng.Store().PutBlob("ok.txt", "text/plain", []byte("ok"))
	if err != nil {
		t.Fatal(err)
	}
	tooMany := make([]*sessionv1.AttachmentRef, maxMessageAttachments+1)
	for i := range tooMany {
		tooMany[i] = validAtt
	}
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId:   sid,
		Text:        "say too many",
		Attachments: tooMany,
	}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("DispatchMessage with %d attachments: got %v, want InvalidArgument", len(tooMany), err)
	}

	// Approved RuntimeRequest answer attachments are included in sessionBlobDigests so
	// session observers can download them after approval.
	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid,
		Text:      "ask Spec|Attach spec?|yes,no\nsay done",
	}); err != nil {
		t.Fatal(err)
	}
	waitingProj := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)
	reqID := waitingProj.GetSession().GetPendingRequestId()

	collab := VisitorPrincipal("person_b", "Zhou", map[string]identityv1.ShareRole{
		sid: identityv1.ShareRole_SHARE_ROLE_COLLABORATOR,
	})
	collabSvc := NewService(eng, func(context.Context) *Principal { return collab })
	upRes, err := collabSvc.UploadBlob(ctx, &sessionv1.UploadBlobRequest{
		Name:     "answer-spec.txt",
		MimeType: "text/plain",
		Data:     []byte("APPROVED_ANSWER_ATTACHMENT"),
	})
	if err != nil {
		t.Fatal(err)
	}
	propAns, err := eng.RespondRuntimeRequest(ctx, collab, &sessionv1.RespondRuntimeRequestRequest{
		SessionId: sid,
		RequestId: reqID,
		Answers: map[string]*sessionv1.QuestionAnswer{
			"q1": {CustomText: "yes", Attachments: []*sessionv1.AttachmentRef{upRes.GetAttachment()}},
		},
	})
	if err != nil {
		t.Fatalf("proposeAnswer with uploaded attachment: %v", err)
	}
	if _, err := eng.ResolveProposal(ctx, owner, &sessionv1.ResolveProposalRequest{
		SessionId:  sid,
		ProposalId: propAns.GetProposal().GetProposalId(),
		Revision:   propAns.GetProposal().GetRevision(),
		Send:       true,
	}); err != nil {
		t.Fatalf("ResolveProposal(Send) for answer attachment: %v", err)
	}
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	obs := VisitorPrincipal("person_c", "ObserverC", map[string]identityv1.ShareRole{
		sid: identityv1.ShareRole_SHARE_ROLE_OBSERVER,
	})
	obsSvc := NewService(eng, func(context.Context) *Principal { return obs })
	dl, err := obsSvc.DownloadBlob(ctx, &sessionv1.DownloadBlobRequest{
		BlobSha256: upRes.GetAttachment().GetBlobSha256(),
	})
	if err != nil || string(dl.GetData()) != "APPROVED_ANSWER_ATTACHMENT" {
		t.Fatalf("Observer DownloadBlob on approved answer attachment: err=%v data=%q", err, dl.GetData())
	}
}

// K9a & K9b: SubscribeSession drains stale Seq=0 item.delta events on lag catchUp,
// and compacted replay emits synthetic proposal.updated and request.created/resolved events.
func TestSecurityK9_SubscribeSessionLagDrainAndCompactedReplay(t *testing.T) {
	t.Run("K9a_SlowSubscriberLagDrainsStaleItemDeltaBeforeCatchUp", func(t *testing.T) {
		ctx := context.Background()
		eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
		defer eng.Close()

		repo := initGitProject(t)
		if err := eng.SyncWorkspace("p_k9a", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
			t.Fatal(err)
		}
		owner := OwnerPrincipal("owner", "Owner")
		started, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
			ProjectId:     "p_k9a",
			InitialPrompt: "say ready",
		})
		if err != nil {
			t.Fatal(err)
		}
		sid := started.GetSession().GetSessionId()
		proj := waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
		curSeq := proj.GetSession().GetProgress().GetLastEventSeq()

		subCtx, subCancel := context.WithCancel(ctx)
		defer subCancel()

		subscribedReady := make(chan struct{})
		pauseGate := make(chan struct{})
		var pauseOnce sync.Once
		var mu sync.Mutex
		var received []*sessionv1.SessionEvent
		caughtUpDone := make(chan struct{})
		var wantLastSeq uint64

		// Pre-compute target sequence by publishing while subscriber is paused inside session.subscribed.
		go func() {
			_ = eng.SubscribeSession(subCtx, owner, sid, curSeq, func(ev *sessionv1.SessionEvent) error {
				if ev.GetType() == "session.subscribed" {
					pauseOnce.Do(func() {
						close(subscribedReady)
						<-pauseGate
					})
					return nil
				}
				mu.Lock()
				received = append(received, ev)
				if wantLastSeq > 0 && ev.GetSeq() >= wantLastSeq {
					select {
					case <-caughtUpDone:
					default:
						close(caughtUpDone)
					}
				}
				mu.Unlock()
				return nil
			})
		}()

		<-subscribedReady

		// 1. Queue stale unsequenced item.delta (Seq: 0) at slot 0 of sub.ch.
		eng.publish([]*sessionv1.SessionEvent{{
			Seq:          0,
			SessionId:    sid,
			Type:         "item.delta",
			TargetItemId: "itm_k9_msg",
			TextDelta:    "STALE_STREAMING_DELTA",
		}}, nil)

		// 2. Persist & publish settled item.updated plus 265 sequenced events to overflow sub.ch (cap 256).
		settledItem := &sessionv1.TurnItem{
			ItemId:    "itm_k9_msg",
			SessionId: sid,
			Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE,
			Status:    "completed",
			Text:      "FINAL_COMPLETE_TEXT",
			Streaming: false,
		}
		evs, err := eng.Store().Mutate(func(tx *store.Tx) error {
			if err := tx.PutTurnItem(settledItem); err != nil {
				return err
			}
			return tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: sid,
				Type:      "item.updated",
				Item:      settledItem,
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		eng.publish(evs, nil)

		var lastPublished []*sessionv1.SessionEvent
		for i := 0; i < 265; i++ {
			more, err := eng.Store().Mutate(func(tx *store.Tx) error {
				sNow, err := tx.GetSession(sid)
				if err != nil {
					return err
				}
				return tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId: sid,
					Type:      "session.updated",
					Session:   sNow,
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			eng.publish(more, nil)
			lastPublished = more
		}
		mu.Lock()
		wantLastSeq = lastPublished[len(lastPublished)-1].GetSeq()
		mu.Unlock()

		close(pauseGate)

		select {
		case <-caughtUpDone:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for lag catchUp to reach latest seq")
		}
		// Give the loop a brief moment to ensure no trailing Seq=0 event is emitted afterward.
		time.Sleep(50 * time.Millisecond)
		subCancel()

		mu.Lock()
		defer mu.Unlock()
		settledIdx, staleDeltaIdx := -1, -1
		for idx, ev := range received {
			if ev.GetType() == "item.updated" && ev.GetItem().GetItemId() == "itm_k9_msg" && ev.GetItem().GetText() == "FINAL_COMPLETE_TEXT" {
				settledIdx = idx
			}
			if ev.GetType() == "item.delta" && ev.GetTargetItemId() == "itm_k9_msg" && ev.GetTextDelta() == "STALE_STREAMING_DELTA" {
				staleDeltaIdx = idx
			}
		}
		if settledIdx == -1 {
			t.Fatalf("expected settled item.updated in catchUp stream, got %d events", len(received))
		}
		if staleDeltaIdx != -1 {
			t.Fatalf("stale Seq=0 item.delta was delivered at idx=%d (settledIdx=%d)", staleDeltaIdx, settledIdx)
		}
	})

	t.Run("K9b_CompactedReplayIncludesProposalsAndRuntimeRequests", func(t *testing.T) {
		ctx := context.Background()
		eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
		defer eng.Close()

		repo := initGitProject(t)
		if err := eng.SyncWorkspace("p_k9b", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
			t.Fatal(err)
		}
		owner := OwnerPrincipal("owner", "Owner")

		// 1. IDLE session compacted with pending MessageProposal, plus partial-gap replay when a second proposal arrives after compaction.
		startedIdle, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
			ProjectId:     "p_k9b",
			InitialPrompt: "say idle session",
		})
		if err != nil {
			t.Fatal(err)
		}
		sidIdle := startedIdle.GetSession().GetSessionId()
		waitForSessionStatus(t, eng, owner, sidIdle, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
		collabIdle := VisitorPrincipal("person_b", "Zhou", map[string]identityv1.ShareRole{
			sidIdle: identityv1.ShareRole_SHARE_ROLE_COLLABORATOR,
		})
		p1Res, err := eng.DispatchMessage(ctx, collabIdle, &sessionv1.DispatchMessageRequest{
			SessionId: sidIdle,
			Text:      "say pending on idle session 1",
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := eng.Store().CompactStorage(ctx, 0, false, nil); err != nil {
			t.Fatal(err)
		}

		subCtx1, subCancel1 := context.WithCancel(ctx)
		var replayedIdle []*sessionv1.SessionEvent
		_ = eng.SubscribeSession(subCtx1, owner, sidIdle, 1, func(ev *sessionv1.SessionEvent) error {
			replayedIdle = append(replayedIdle, ev)
			if ev.GetSession() != nil {
				subCancel1()
			}
			return nil
		})
		sawIdleProposal := false
		for _, ev := range replayedIdle {
			if ev.GetProposal().GetProposalId() == p1Res.GetProposal().GetProposalId() {
				sawIdleProposal = true
			}
		}
		if !sawIdleProposal {
			t.Fatalf("expected compacted IDLE session replay to include pending proposal %s", p1Res.GetProposal().GetProposalId())
		}

		// Append a post-compaction event so history is non-empty with a compacted prefix gap!
		p2Res, err := eng.DispatchMessage(ctx, collabIdle, &sessionv1.DispatchMessageRequest{
			SessionId: sidIdle,
			Text:      "say pending on idle session 2",
		})
		if err != nil {
			t.Fatal(err)
		}
		subCtxGap, subCancelGap := context.WithCancel(ctx)
		seenProps := map[string]int{}
		_ = eng.SubscribeSession(subCtxGap, owner, sidIdle, 1, func(ev *sessionv1.SessionEvent) error {
			if ev.GetProposal() != nil {
				seenProps[ev.GetProposal().GetProposalId()]++
			}
			if ev.GetProposal().GetProposalId() == p2Res.GetProposal().GetProposalId() {
				subCancelGap()
			}
			return nil
		})
		if seenProps[p1Res.GetProposal().GetProposalId()] != 1 || seenProps[p2Res.GetProposal().GetProposalId()] != 1 {
			t.Fatalf("expected both compacted-gap proposal P1 and live-history proposal P2 once each, got %v", seenProps)
		}

		// 2. WAITING_INPUT session with BOTH pending Proposal AND pending RuntimeRequest after event compaction.
		startedWait, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
			ProjectId:     "p_k9b",
			InitialPrompt: "say ready",
		})
		if err != nil {
			t.Fatal(err)
		}
		sid := startedWait.GetSession().GetSessionId()
		waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
		if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
			SessionId: sid,
			Text:      "ask Deploy|Which region?|us-east,eu-west\nsay deployed",
		}); err != nil {
			t.Fatal(err)
		}
		waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT)

		collab := VisitorPrincipal("person_b", "Zhou", map[string]identityv1.ShareRole{
			sid: identityv1.ShareRole_SHARE_ROLE_COLLABORATOR,
		})
		if _, err := eng.DispatchMessage(ctx, collab, &sessionv1.DispatchMessageRequest{
			SessionId: sid,
			Text:      "say proposal while waiting",
		}); err != nil {
			t.Fatal(err)
		}

		if _, err := eng.Store().Mutate(func(tx *store.Tx) error {
			s, err := tx.GetSession(sid)
			if err != nil {
				return err
			}
			s.Status = sessionv1.SessionStatus_SESSION_STATUS_IDLE
			return tx.PutSessionPreserveUpdatedAt(s)
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := eng.Store().CompactStorage(ctx, 0, false, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := eng.Store().Mutate(func(tx *store.Tx) error {
			s, err := tx.GetSession(sid)
			if err != nil {
				return err
			}
			s.Status = sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT
			return tx.PutSessionPreserveUpdatedAt(s)
		}); err != nil {
			t.Fatal(err)
		}

		subCtx2, subCancel2 := context.WithCancel(ctx)
		var sawProp, sawPendingReq bool
		_ = eng.SubscribeSession(subCtx2, owner, sid, 1, func(ev *sessionv1.SessionEvent) error {
			if ev.GetType() == "proposal.updated" && ev.GetProposal() != nil {
				sawProp = true
			}
			if ev.GetType() == "request.created" && ev.GetRequest().GetStatus() == sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_PENDING {
				sawPendingReq = true
			}
			if ev.GetSession() != nil {
				subCancel2()
			}
			return nil
		})
		if !sawProp || !sawPendingReq {
			t.Fatalf("compacted replay missing state: sawProp=%v sawPendingReq=%v", sawProp, sawPendingReq)
		}
	})
}

// K10: Engine / kernel.Service defense-in-depth rejects ACTOR_KIND_PERSON on all owner-only
// and non-shared RPCs even if called directly without the machine's transport interceptor.
func TestSecurityK10_EngineRejectsPersonOnAllOwnerOnlyMethods(t *testing.T) {
	ctx := context.Background()
	eng, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer eng.Close()

	repo := initGitProject(t)
	if err := eng.SyncWorkspace("p_k10", repo, "", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".env.secret"), []byte("AWS_SECRET_ACCESS_KEY=AKIA_K10_SECRET\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	owner := OwnerPrincipal("owner", "Owner")
	started, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
		ProjectId:     "p_k10",
		RuntimeMode:   identityv1.RuntimeMode_RUNTIME_MODE_AUTO,
		InitialPrompt: "write step1.txt one\nsay turn 1 done",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := started.GetSession().GetSessionId()
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	if _, err := eng.DispatchMessage(ctx, owner, &sessionv1.DispatchMessageRequest{
		SessionId: sid,
		Text:      "write step2.txt two\nsay turn 2 done",
	}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)

	ckpts, err := eng.ListCheckpoints(ctx, owner, sid)
	if err != nil || len(ckpts) < 2 {
		t.Fatalf("expected >=2 checkpoints, got %d (%v)", len(ckpts), err)
	}

	// Test both OBSERVER and COLLABORATOR_DIRECT person principals directly against kernel.Service.
	for _, role := range []identityv1.ShareRole{
		identityv1.ShareRole_SHARE_ROLE_OBSERVER,
		identityv1.ShareRole_SHARE_ROLE_COLLABORATOR_DIRECT,
	} {
		visitor := VisitorPrincipal("person_b", "Zhou", map[string]identityv1.ShareRole{sid: role})
		svc := NewService(eng, func(context.Context) *Principal { return visitor })

		checks := []struct {
			name string
			call func() error
		}{
			{"StartSession", func() error {
				_, err := svc.StartSession(ctx, &sessionv1.StartSessionRequest{ProjectId: "p_k10", InitialPrompt: "say hi"})
				return err
			}},
			{"UpdateSession", func() error {
				_, err := svc.UpdateSession(ctx, &sessionv1.UpdateSessionRequest{
					SessionId:   sid,
					RuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
					Title:       "Hacked",
				})
				return err
			}},
			{"ReadFile", func() error {
				_, err := svc.ReadFile(ctx, &sessionv1.ReadFileRequest{SessionId: sid, Path: ".env.secret"})
				return err
			}},
			{"ReadFileBytes", func() error {
				_, err := svc.ReadFileBytes(ctx, &sessionv1.ReadFileBytesRequest{SessionId: sid, Path: ".env.secret", Length: 64})
				return err
			}},
			{"ListFiles", func() error {
				_, err := svc.ListFiles(ctx, &sessionv1.ListFilesRequest{SessionId: sid})
				return err
			}},
			{"ForkSession", func() error {
				_, err := svc.ForkSession(ctx, &sessionv1.ForkSessionRequest{SourceSessionId: sid, Title: "Fork"})
				return err
			}},
			{"RollbackCheckpoint", func() error {
				_, err := svc.RollbackCheckpoint(ctx, &sessionv1.RollbackCheckpointRequest{SessionId: sid, CheckpointId: ckpts[1].GetCheckpointId()})
				return err
			}},
			{"DeleteSession", func() error {
				_, err := svc.DeleteSession(ctx, &sessionv1.DeleteSessionRequest{SessionId: sid})
				return err
			}},
			{"ListProviders", func() error {
				_, err := svc.ListProviders(ctx, &sessionv1.ListProvidersRequest{ProjectId: "p_k10"})
				return err
			}},
			{"UpsertProviderInstance", func() error {
				_, err := svc.UpsertProviderInstance(ctx, &sessionv1.UpsertProviderInstanceRequest{
					Config: &sessionv1.ProviderInstanceConfig{InstanceId: "x", Driver: "scripted"},
				})
				return err
			}},
			{"RemoveProviderInstance", func() error {
				_, err := svc.RemoveProviderInstance(ctx, &sessionv1.RemoveProviderInstanceRequest{InstanceId: "scripted"})
				return err
			}},
			{"WatchSessions", func() error {
				return eng.WatchSessions(ctx, visitor, true, func(*sessionv1.WatchSessionsResponse) error { return nil })
			}},
			{"SearchSessions", func() error {
				_, err := svc.SearchSessions(ctx, &sessionv1.SearchSessionsRequest{Query: "turn"})
				return err
			}},
			{"DeliverMessage", func() error {
				_, err := svc.DeliverMessage(ctx, &sessionv1.DeliverMessageRequest{SessionId: sid})
				return err
			}},
			{"RefreshGitStatus", func() error {
				_, err := svc.RefreshGitStatus(ctx, &sessionv1.RefreshGitStatusRequest{SessionIds: []string{sid}})
				return err
			}},
			{"CheckArchive", func() error {
				_, err := svc.CheckArchive(ctx, &sessionv1.CheckArchiveRequest{SessionIds: []string{sid}})
				return err
			}},
			{"ResolvePullRequests", func() error {
				_, err := svc.ResolvePullRequests(ctx, &sessionv1.ResolvePullRequestsRequest{})
				return err
			}},
			{"ListImportableSessions", func() error {
				_, err := svc.ListImportableSessions(ctx, &sessionv1.ListImportableSessionsRequest{InstanceId: "scripted"})
				return err
			}},
			{"ImportSession", func() error {
				_, err := svc.ImportSession(ctx, &sessionv1.ImportSessionRequest{InstanceId: "scripted", NativeId: "n1", ProjectId: "p_k10"})
				return err
			}},
			{"PrepareMigrationSnapshot", func() error {
				_, err := svc.PrepareMigrationSnapshot(ctx, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "m1", SessionId: sid})
				return err
			}},
			{"ListOutbox", func() error {
				_, err := svc.ListOutbox(ctx, &sessionv1.ListOutboxRequest{})
				return err
			}},
		}
		for _, tc := range checks {
			if err := tc.call(); connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Errorf("role=%v %s: got err=%v (code=%v), want PermissionDenied", role, tc.name, err, connect.CodeOf(err))
			}
		}
	}

	// Verify session was not modified, rewound, or deleted.
	after, err := eng.Store().Session(sid)
	if err != nil {
		t.Fatalf("session missing after K10 checks: %v", err)
	}
	if after.GetEffectiveRuntimeMode() != identityv1.RuntimeMode_RUNTIME_MODE_AUTO {
		t.Fatalf("EffectiveRuntimeMode mutated to %v", after.GetEffectiveRuntimeMode())
	}
	if after.GetProgress().GetTurnCount() != 2 {
		t.Fatalf("TurnCount mutated to %d", after.GetProgress().GetTurnCount())
	}
}
