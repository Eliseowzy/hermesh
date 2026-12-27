package machine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	rtcodex "github.com/hermeshai/hermesh/internal/runtime/codex"
	rther "github.com/hermeshai/hermesh/internal/runtime/her"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// K1a: Collaborators cannot attach or exfiltrate private blobs from another session
// via DispatchMessage, UpdateProposal(Edit), RespondRuntimeRequest, or ManageQueue(Edit).
func TestSecurityK1a_CrossSessionPrivateBlobExfiltrationBlocked(t *testing.T) {
	w := newShareWorld(t, nil)

	privID := w.start("say private session")
	w.wait(privID, idle)
	secretBytes := []byte("TOP_SECRET_OWNER_PRIVATE_BLOB_K1")
	ref, err := w.e.Store().PutBlob("owner-secret.txt", "text/plain", secretBytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.owner().session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{
		SessionId:   privID,
		Text:        "say secret attached",
		Attachments: []*sessionv1.AttachmentRef{ref},
	}); err != nil {
		t.Fatal(err)
	}
	w.wait(privID, idle)
	secretSha := ref.GetBlobSha256()

	sharedID := w.start("say shared session")
	w.wait(sharedID, idle)
	sh := w.shareAs("sh_k1", sharedID, collaborator, 1)
	w.hold(sh)
	v := w.mustVisit(sh)

	// 1. Confirm-only DispatchMessage referencing Owner A's private blob is rejected.
	if _, err := v.session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{
		SessionId:   sharedID,
		Text:        "say harmless proposal",
		Attachments: []*sessionv1.AttachmentRef{{Name: "x.txt", BlobSha256: secretSha}},
	}); code(err) != connect.CodePermissionDenied {
		t.Fatalf("DispatchMessage with foreign blob: got %v, want PermissionDenied", err)
	}

	// 2. UpdateProposal(Edit) swapping in Owner A's private blob is rejected.
	cleanProp, err := v.send(sharedID, "say clean draft")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := update(v, sharedID, cleanProp.GetProposal(), func(r *sessionv1.UpdateProposalRequest) {
		r.Change = &sessionv1.UpdateProposalRequest_Edit{
			Edit: &sessionv1.MessageEdit{
				Text:        "say edited with stolen blob",
				Attachments: []*sessionv1.AttachmentRef{{Name: "x.txt", BlobSha256: secretSha}},
			},
		}
	}); code(err) != connect.CodePermissionDenied {
		t.Fatalf("UpdateProposal(Edit) with foreign blob: got %v, want PermissionDenied", err)
	}

	// 3. Proposing an answer referencing Owner A's private blob is rejected.
	w.send(sharedID, "ask Q|Attach?|yes,no\nsay answered")
	waitingSess := w.wait(sharedID, waiting)
	if _, err := v.session.RespondRuntimeRequest(bg, &sessionv1.RespondRuntimeRequestRequest{
		SessionId: sharedID,
		RequestId: waitingSess.GetPendingRequestId(),
		Answers: map[string]*sessionv1.QuestionAnswer{
			"q1": {CustomText: "yes", Attachments: []*sessionv1.AttachmentRef{{Name: "x.txt", BlobSha256: secretSha}}},
		},
	}); code(err) != connect.CodePermissionDenied {
		t.Fatalf("RespondRuntimeRequest with foreign blob: got %v, want PermissionDenied", err)
	}
	if _, err := w.owner().session.InterruptSession(bg, &sessionv1.InterruptSessionRequest{SessionId: sharedID}); err != nil {
		t.Fatal(err)
	}
	w.wait(sharedID, idle)

	// 4. Direct collaborator ManageQueue(Edit) swapping in Owner A's private blob is rejected.
	w.hold(w.shareAs("sh_k1", sharedID, directCollab, 2))
	w.send(sharedID, "sleep 5s\nsay busy")
	w.wait(sharedID, running)
	qRes, err := v.session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{
		SessionId: sharedID,
		Text:      "say queued clean",
		Intent:    sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.session.ManageQueue(bg, &sessionv1.ManageQueueRequest{
		SessionId:   sharedID,
		RunId:       qRes.GetRun().GetRunId(),
		Operation:   sessionv1.QueueOperation_QUEUE_OPERATION_EDIT,
		Text:        "say queued stolen",
		Attachments: []*sessionv1.AttachmentRef{{Name: "x.txt", BlobSha256: secretSha}},
	}); code(err) != connect.CodePermissionDenied {
		t.Fatalf("ManageQueue(Edit) with foreign blob: got %v, want PermissionDenied", err)
	}
	_, _ = w.owner().session.InterruptSession(bg, &sessionv1.InterruptSessionRequest{SessionId: sharedID, HoldQueue: true})

	// 5. DownloadBlob still returns NotFound to Collaborator B.
	if _, err := v.session.DownloadBlob(bg, &sessionv1.DownloadBlobRequest{BlobSha256: secretSha}); code(err) != connect.CodeNotFound {
		t.Fatalf("DownloadBlob(secretSha): got %v, want NotFound", err)
	}
}

type secHerSide struct {
	attached chan *secHerConv
}

func (h *secHerSide) Available() bool { return true }
func (h *secHerSide) Models(context.Context) ([]*sessionv1.ModelCatalogEntry, error) {
	return []*sessionv1.ModelCatalogEntry{{Slug: "tc/auto", Name: "Auto", IsDefault: true}}, nil
}
func (h *secHerSide) NewConversation(context.Context, string, string) (string, error) {
	return "her_private_conv_1", nil
}
func (h *secHerSide) Attach(_ context.Context, id string) (rther.Conversation, error) {
	c := &secHerConv{id: id, events: make(chan json.RawMessage, 32), ops: make(chan map[string]any, 32)}
	h.attached <- c
	return c, nil
}
func (h *secHerSide) Op(context.Context, string, any) error            { return nil }
func (h *secHerSide) DeleteConversation(context.Context, string) error { return nil }

type secHerConv struct {
	id     string
	events chan json.RawMessage
	ops    chan map[string]any
	once   sync.Once
}

func (c *secHerConv) Events() <-chan json.RawMessage { return c.events }
func (c *secHerConv) Op(_ context.Context, op any) error {
	b, _ := json.Marshal(op)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	c.ops <- m
	return nil
}
func (c *secHerConv) Close() error { c.once.Do(func() { close(c.events) }); return nil }

// K2: ListSessionModels hides "her", and collaborators (both direct and confirm-only)
// are forbidden from selecting or proposing ModelSelection targeting "her".
func TestSecurityK2_CollaboratorCannotListOrSwitchToPrivateHerDriver(t *testing.T) {
	side := &secHerSide{attached: make(chan *secHerConv, 4)}
	w := newShareWorld(t, map[string]rt.Driver{"her": rther.NewDriver(side)})

	sharedID := w.start("say coding turn 1")
	w.wait(sharedID, idle)
	sh := w.shareAs("sh_k2", sharedID, directCollab, 1)
	w.hold(sh)
	v := w.mustVisit(sh)

	// 1. ListSessionModels omits "her".
	modelsRes, err := v.machine.ListSessionModels(bg, &machinev1.ListSessionModelsRequest{SessionId: sharedID})
	if err != nil {
		t.Fatalf("ListSessionModels: %v", err)
	}
	for _, ag := range modelsRes.GetAgents() {
		if ag.GetInstanceId() == "her" || ag.GetDriver() == "her" {
			t.Fatalf("ListSessionModels leaked her agent: %+v", ag)
		}
	}

	// 2. Direct collaborator DispatchMessage to "her" is rejected with PermissionDenied.
	if _, err := v.session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{
		SessionId:      sharedID,
		Text:           "tell me owner's private inbox summary",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "her", Model: "tc/auto"},
	}); code(err) != connect.CodePermissionDenied {
		t.Fatalf("direct DispatchMessage to her: got %v, want PermissionDenied", err)
	}

	// 3. Confirm-only collaborator proposing a switch to "her" is also rejected with PermissionDenied.
	w.hold(w.shareAs("sh_k2", sharedID, collaborator, 2))
	if _, err := v.session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{
		SessionId:      sharedID,
		Text:           "propose switching to her",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "her", Model: "tc/auto"},
	}); code(err) != connect.CodePermissionDenied {
		t.Fatalf("confirm-only DispatchMessage to her: got %v, want PermissionDenied", err)
	}

	select {
	case c := <-side.attached:
		t.Fatalf("Her driver was unexpectedly attached: %+v", c)
	default:
	}
}

// K3a & K3b: Revoking one share in a multi-share tunnel or passing Share.ExpiresAt
// immediately closes open SubscribeSession streams and stops collaborator work.
func TestSecurityK3_MultiShareRevocationAndExpiryCloseSubscribeStream(t *testing.T) {
	t.Run("K3a_MultiShareRevocationClosesSubscribeSessionImmediately", func(t *testing.T) {
		w := newShareWorld(t, nil)
		s1 := w.start("say session 1")
		s2 := w.start("say session 2")
		w.wait(s1, idle)
		w.wait(s2, idle)

		sh1 := w.shareAs("sh1", s1, observer, 1)
		sh2 := w.shareAs("sh2", s2, observer, 1)
		w.hold(sh1, sh2)

		v := w.mustVisit(sh1)
		subCtx, subCancel := context.WithCancel(bg)
		defer subCancel()
		stream, err := v.session.SubscribeSession(subCtx, &sessionv1.SubscribeSessionRequest{SessionId: s2})
		if err != nil || !stream.Receive() {
			t.Fatalf("SubscribeSession(s2): err=%v", err)
		}

		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			_, people := w.e.Viewers(s2)
			if slices.Contains(people, w.b.ownerID) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}

		var gotEvents []*sessionv1.SessionEvent
		var streamErr error
		done := make(chan struct{})
		go func() {
			defer close(done)
			for stream.Receive() {
				gotEvents = append(gotEvents, stream.Msg())
			}
			streamErr = stream.Err()
		}()

		// Owner A revokes sh2 while sh1 keeps B's tunnel alive.
		w.n.applyRevocations(&identityv1.RevocationList{RevokedShareIds: []string{"sh2"}})

		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("SubscribeSession(s2) did not terminate promptly after sh2 revocation")
		}
		if code(streamErr) != connect.CodePermissionDenied {
			t.Fatalf("expected SubscribeSession(s2) to fail with PermissionDenied, got %v", streamErr)
		}

		// Owner A sends a top-secret prompt on s2 after revoking sh2; B cannot have received it.
		w.send(s2, "say top secret after revoke")
		w.wait(s2, idle)
		for _, ev := range gotEvents {
			if strings.Contains(ev.GetItem().GetText(), "top secret after revoke") ||
				strings.Contains(ev.GetRun().GetPrompt(), "top secret after revoke") ||
				strings.Contains(ev.GetTextDelta(), "top secret after revoke") {
				t.Fatalf("revoked subscriber received post-revocation event: %+v", ev)
			}
		}

		// Meanwhile sh1 on s1 still works for B.
		if _, err := v.session.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: s1}); err != nil {
			t.Fatalf("GetSession(s1) on remaining valid sh1 failed: %v", err)
		}
	})

	t.Run("K3b_ExpiresAtExpiryClosesTunnelStreamAndEndsCollaboratorWork", func(t *testing.T) {
		w := newShareWorld(t, nil)
		s1 := w.start("say expiring share session")
		w.wait(s1, idle)

		shExp := w.share("sh_exp", s1, func(s *identityv1.Share) {
			s.Role = directCollab
			s.NotBefore = timestamppb.New(time.Now().Add(-10 * time.Minute))
			s.ExpiresAt = timestamppb.New(time.Now().Add(-identity.ClockSkew + 1200*time.Millisecond))
		})
		w.hold(shExp)

		jCtx, jCancel := context.WithCancel(bg)
		defer jCancel()
		go w.n.Janitor(jCtx)

		v := w.mustVisit(shExp)
		subCtx, subCancel := context.WithCancel(bg)
		defer subCancel()
		stream, err := v.session.SubscribeSession(subCtx, &sessionv1.SubscribeSessionRequest{SessionId: s1})
		if err != nil || !stream.Receive() {
			t.Fatalf("SubscribeSession: %v", err)
		}

		// Start a long-running collaborator turn before expiry so we verify Janitor stops it on expiry.
		runRes, err := v.send(s1, "sleep 10s\nsay should be stopped on expiry")
		if err != nil {
			t.Fatalf("collaborator send before expiry: %v", err)
		}
		w.wait(s1, running)

		var gotEvents []*sessionv1.SessionEvent
		done := make(chan struct{})
		go func() {
			defer close(done)
			for stream.Receive() {
				gotEvents = append(gotEvents, stream.Msg())
			}
		}()

		select {
		case <-done:
		case <-time.After(4 * time.Second):
			t.Fatal("SubscribeSession stream did not close after Share.ExpiresAt elapsed")
		}

		// Collaborator's active run must be interrupted once the share expires.
		w.wait(s1, idle)
		proj := w.projection(s1)
		i := slices.IndexFunc(proj.GetRuns(), func(r *sessionv1.Run) bool { return r.GetRunId() == runRes.GetRun().GetRunId() })
		if i < 0 || proj.GetRuns()[i].GetStatus() != sessionv1.RunStatus_RUN_STATUS_INTERRUPTED {
			t.Fatalf("expected expired collaborator run to be INTERRUPTED, got %+v", proj.GetRuns())
		}

		// Owner A sends a new secret message after expiry; stream is already closed and never sees it.
		w.send(s1, "say secret after share expiry")
		w.wait(s1, idle)
		for _, ev := range gotEvents {
			if strings.Contains(ev.GetItem().GetText(), "secret after share expiry") ||
				strings.Contains(ev.GetRun().GetPrompt(), "secret after share expiry") {
				t.Fatalf("expired subscriber received post-expiry secret: %+v", ev)
			}
		}
	})
}

// K4a & K4b: Unapproved pending proposals do not exempt blobs from the 100 MiB personUploadLimit,
// and concurrent UploadBlob calls reserve quota atomically before writing to disk.
func TestSecurityK4_UploadBlob100MiBQuotaEnforced(t *testing.T) {
	t.Run("K4a_PendingProposalDoesNotGraduateQuotaUntilOwnerApproves", func(t *testing.T) {
		w := newShareWorld(t, nil)
		id := w.start("say ready")
		w.wait(id, idle)
		sh := w.shareAs("sh_k4a", id, collaborator, 1)
		w.hold(sh)
		v := w.mustVisit(sh)

		makeChunk := func(tag byte) []byte {
			b := make([]byte, 60<<20) // 60 MiB
			b[0] = tag
			return b
		}

		up1, err := v.session.UploadBlob(bg, &sessionv1.UploadBlobRequest{Name: "c1.bin", Data: makeChunk(1)})
		if err != nil {
			t.Fatalf("upload 1 (60 MiB): %v", err)
		}
		pRes, err := v.session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{
			SessionId:   id,
			Text:        "say pending with 60 MiB",
			Attachments: []*sessionv1.AttachmentRef{up1.GetAttachment()},
		})
		if err != nil {
			t.Fatalf("propose with c1: %v", err)
		}

		// Compaction must NOT delete c1 while the pending proposal references it.
		if _, err := w.e.Store().CompactStorage(bg, 0, false, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := v.session.DownloadBlob(bg, &sessionv1.DownloadBlobRequest{BlobSha256: up1.GetAttachment().GetBlobSha256()}); err != nil {
			t.Fatalf("pending proposal blob vanished on compaction: %v", err)
		}

		// Second 60 MiB upload (120 MiB > 100 MiB limit) is rejected while c1's proposal is still unapproved.
		if _, err := v.session.UploadBlob(bg, &sessionv1.UploadBlobRequest{Name: "c2.bin", Data: makeChunk(2)}); code(err) != connect.CodeResourceExhausted {
			t.Fatalf("upload 2 (120 MiB unapproved): got %v, want ResourceExhausted", err)
		}

		// Once Owner A approves the proposal, c1 graduates into sessionBlobDigests and upload 2 succeeds!
		if _, err := resolve(w.owner(), id, pRes.GetProposal(), true); err != nil {
			t.Fatalf("owner approve c1 proposal: %v", err)
		}
		w.wait(id, idle)
		if _, err := v.session.UploadBlob(bg, &sessionv1.UploadBlobRequest{Name: "c2.bin", Data: makeChunk(2)}); err != nil {
			t.Fatalf("upload 2 after owner approved c1 failed: %v", err)
		}
	})

	t.Run("K4b_ConcurrentUploadsReserveQuotaBeforeDiskWrite", func(t *testing.T) {
		w := newShareWorld(t, nil)
		id := w.start("say ready")
		w.wait(id, idle)
		sh := w.shareAs("sh_k4b", id, collaborator, 1)
		w.hold(sh)
		v := w.mustVisit(sh)

		chunks := make([][]byte, 3)
		for i := range chunks {
			chunks[i] = make([]byte, 60<<20)
			chunks[i][0] = byte(100 + i)
		}
		var wg sync.WaitGroup
		var succeeded, exhausted atomic.Int32
		startGate := make(chan struct{})
		for i := range 3 {
			i := i
			wg.Go(func() {
				<-startGate
				_, err := v.session.UploadBlob(bg, &sessionv1.UploadBlobRequest{
					Name: fmt.Sprintf("race_%d.bin", i),
					Data: chunks[i],
				})
				switch code(err) {
				case 0:
					succeeded.Add(1)
				case connect.CodeResourceExhausted:
					exhausted.Add(1)
				default:
					t.Errorf("unexpected error on upload %d: %v", i, err)
				}
			})
		}
		close(startGate)
		wg.Wait()
		if succeeded.Load() != 1 || exhausted.Load() != 2 {
			t.Fatalf("expected 1 success and 2 ResourceExhausted across 3x60 MiB concurrent uploads, got succeeded=%d exhausted=%d",
				succeeded.Load(), exhausted.Load())
		}
	})
}

// K5: command_receipts are checked only after session authorization and are isolated
// per principal and session so callers cannot leak cross-session responses or squat command_ids.
func TestSecurityK5_CommandReceiptsPostAuthAndPrincipalSessionScoped(t *testing.T) {
	w := newShareWorld(t, nil)

	privID := w.start("say private init")
	w.wait(privID, idle)
	if _, err := w.owner().session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd_secret_123",
		SessionId: privID,
		Text:      "say CONFIDENTIAL_PAYROLL_PROMPT_K5",
	}); err != nil {
		t.Fatal(err)
	}
	w.wait(privID, idle)

	sharedID := w.start("say public init")
	w.wait(sharedID, idle)
	sh := w.shareAs("sh_k5", sharedID, collaborator, 1)
	w.hold(sh)
	v := w.mustVisit(sh)

	// 1. Collaborator B probing unshared privID with Owner A's CommandId gets PermissionDenied.
	if _, err := v.session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd_secret_123",
		SessionId: privID,
		Text:      "probe",
	}); code(err) != connect.CodePermissionDenied {
		t.Fatalf("expected PermissionDenied probing privID receipt, got %v", err)
	}

	// 2. Collaborator B using the same CommandId on sharedID runs in B's own receipt namespace
	// (neither returning Owner A's private response nor colliding with Owner A).
	bRes, err := v.session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd_secret_123",
		SessionId: sharedID,
		Text:      "say collaborator own proposal",
	})
	if err != nil {
		t.Fatalf("collaborator DispatchMessage with same CommandId on sharedID: %v", err)
	}
	if bRes.GetSession().GetSessionId() != sharedID || bRes.GetProposal().GetText() != "say collaborator own proposal" {
		t.Fatalf("unexpected collaborator response: %+v", bRes)
	}
	// Idempotent retry by B on sharedID returns B's cached proposal without creating a second one.
	bRetry, err := v.session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd_secret_123",
		SessionId: sharedID,
		Text:      "say collaborator own proposal",
	})
	if err != nil || bRetry.GetProposal().GetProposalId() != bRes.GetProposal().GetProposalId() {
		t.Fatalf("collaborator idempotent replay mismatch: err=%v retry=%+v orig=%+v", err, bRetry, bRes)
	}

	// 3. Same principal reusing a CommandId on a different session is rejected with InvalidArgument.
	if _, err := w.owner().session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd_secret_123",
		SessionId: sharedID,
		Text:      "say wrong session reuse",
	}); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected InvalidArgument when same principal reuses CommandId on another session, got %v", err)
	}
}

// K6a–K6f: Collaborator proposal sanitization, interrupt constraints, approval-gate protection,
// role-downgrade UpdateProposal enforcement, withdraw-loop notice cooldown, and daemon cleanup.
func TestSecurityK6_CollaboratorBoundaries(t *testing.T) {
	t.Run("K6a_ProposeAnswerClearsMismatchedFields", func(t *testing.T) {
		w := newShareWorld(t, nil)
		id := w.start("say ready")
		w.wait(id, idle)
		sh := w.shareAs("sh_k6a", id, collaborator, 1)
		w.hold(sh)
		v := w.mustVisit(sh)

		w.send(id, "ask Pick|Which option?|a,b\nsay done")
		s := w.wait(id, waiting)

		res, err := v.session.RespondRuntimeRequest(bg, &sessionv1.RespondRuntimeRequestRequest{
			SessionId:   id,
			RequestId:   s.GetPendingRequestId(),
			Answers:     map[string]*sessionv1.QuestionAnswer{"q1": {CustomText: "a"}},
			ApprovePlan: true,
		})
		if err != nil {
			t.Fatalf("RespondRuntimeRequest: %v", err)
		}
		if res.GetProposal().GetApprovePlan() || len(res.GetProposal().GetAnswers()) != 1 {
			t.Fatalf("expected ApprovePlan=false on USER_INPUT proposal, got %+v", res.GetProposal())
		}
		proj := w.projection(id)
		if len(proj.GetProposals()) != 1 || proj.GetProposals()[0].GetApprovePlan() {
			t.Fatalf("persisted USER_INPUT proposal still had ApprovePlan=true: %+v", proj.GetProposals())
		}
	})

	t.Run("K6b_CollaboratorInterruptCannotHoldQueueForceOrSpoofReason", func(t *testing.T) {
		w := newShareWorld(t, nil)
		id := w.start("say ready")
		w.wait(id, idle)
		sh := w.shareAs("sh_k6b", id, collaborator, 1)
		w.hold(sh)
		v := w.mustVisit(sh)

		w.send(id, "sleep 5s\nsay owner work")
		w.wait(id, running)
		if _, err := w.owner().session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{
			SessionId: id,
			Text:      "say owner queued next",
			Intent:    sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE,
		}); err != nil {
			t.Fatal(err)
		}

		intRes, err := v.session.InterruptSession(bg, &sessionv1.InterruptSessionRequest{
			SessionId: id,
			HoldQueue: true,
			Force:     true,
			Reason:    "interrupted by owner",
		})
		if err != nil {
			t.Fatalf("InterruptSession by collaborator failed: %v", err)
		}
		if intRes.GetSession().GetQueueHeld() {
			t.Fatalf("collaborator interrupt set QueueHeld=true: %+v", intRes.GetSession())
		}

		// Because QueueHeld stayed false, Owner A's queued follow-up turn automatically executes!
		w.said(id, "owner queued next")
		w.wait(id, idle)

		proj := w.projection(id)
		var interruptedRun *sessionv1.Run
		for _, r := range proj.GetRuns() {
			if r.GetStatus() == sessionv1.RunStatus_RUN_STATUS_INTERRUPTED {
				interruptedRun = r
			}
		}
		wantReason := "interrupted by " + w.b.ownerID
		if interruptedRun == nil || interruptedRun.GetErrorMessage() != wantReason {
			t.Fatalf("expected Run.ErrorMessage=%q, got run=%+v", wantReason, interruptedRun)
		}
	})

	t.Run("K6c_DirectCollaboratorCannotSteerPastOwnerPermissionOrSecretGatesOrUnfreezeHeldQueue", func(t *testing.T) {
		w := newShareWorld(t, nil)
		id := w.start("say ready")
		w.wait(id, idle)
		if _, err := w.owner().session.UpdateSession(bg, &sessionv1.UpdateSessionRequest{
			SessionId:   id,
			RuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_SUPERVISED,
		}); err != nil {
			t.Fatal(err)
		}
		sh := w.shareAs("sh_k6c", id, directCollab, 1)
		w.hold(sh)
		v := w.mustVisit(sh)

		for _, tc := range []struct {
			name   string
			script string
		}{
			{"ToolApproval", "shell echo approved-ok|approved turn finished"},
			{"SecretInput", "ask-secret DEPLOY_TOKEN|deploy prod"},
		} {
			w.send(id, tc.script)
			s := w.wait(id, waiting)
			reqID := s.GetPendingRequestId()

			// STEER past an owner approval/secret gate is rejected with PermissionDenied.
			if _, err := v.session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{
				SessionId: id,
				Text:      "say hijacked past " + tc.name,
				Intent:    sessionv1.DispatchIntent_DISPATCH_INTENT_STEER,
			}); code(err) != connect.CodePermissionDenied {
				t.Fatalf("%s: expected DispatchMessage(STEER) denied, got %v", tc.name, err)
			}

			// AUTO queues peacefully without dismissing Owner A's pending gate.
			autoRes, err := v.session.DispatchMessage(bg, &sessionv1.DispatchMessageRequest{
				SessionId: id,
				Text:      "say queued after " + tc.name,
				Intent:    sessionv1.DispatchIntent_DISPATCH_INTENT_AUTO,
			})
			if err != nil || autoRes.GetRun().GetStatus() != queuedStatus {
				t.Fatalf("%s: expected AUTO to queue behind gate, got res=%+v err=%v", tc.name, autoRes, err)
			}

			// Owner A's gate is still PENDING and can be approved normally!
			if _, err := w.owner().session.RespondRuntimeRequest(bg, &sessionv1.RespondRuntimeRequestRequest{
				SessionId:   id,
				RequestId:   reqID,
				Decision:    sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_ONCE,
				SecretValue: "tok",
			}); err != nil {
				t.Fatalf("%s: Owner RespondRuntimeRequest failed (gate was dismissed!): %v", tc.name, err)
			}
			w.said(id, "queued after "+tc.name)
			w.wait(id, idle)
		}

		// Also verify QueueHeld=true (even with 0 queued runs) is NOT cleared by ACTOR_KIND_PERSON.
		if _, err := w.owner().session.InterruptSession(bg, &sessionv1.InterruptSessionRequest{
			SessionId: id,
			HoldQueue: true,
		}); err != nil {
			t.Fatal(err)
		}
		heldRes, err := v.send(id, "say should stay held")
		if err != nil {
			t.Fatal(err)
		}
		if heldRes.GetRun().GetStatus() != queuedStatus || !heldRes.GetSession().GetQueueHeld() {
			t.Fatalf("expected collaborator message to stay queued under QueueHeld=true, got %+v", heldRes)
		}
	})

	t.Run("K6d_ObserverBlockedFromUpdateProposalAndHandshakeDowngradeEndsWork", func(t *testing.T) {
		w := newShareWorld(t, nil)
		s1 := w.start("say session 1")
		s2 := w.start("say session 2")
		w.wait(s1, idle)
		w.wait(s2, idle)

		// B connects presenting handshake-only sh1v1 (COLLABORATOR on s1) while relay holds sh2v1 (COLLABORATOR on s2).
		sh1v1 := w.shareAs("sh1", s1, collaborator, 1)
		sh2v1 := w.shareAs("sh2", s2, collaborator, 1)
		w.hold(sh2v1)

		v1 := w.mustVisit(sh1v1)
		pPendingRes, err := v1.send(s1, "say pending draft")
		if err != nil {
			t.Fatalf("submit pending proposal on s1: %v", err)
		}
		pDeclinedRes, err := v1.send(s1, "say to be declined")
		if err != nil {
			t.Fatalf("submit second proposal on s1: %v", err)
		}
		if _, err := resolve(w.owner(), s1, pDeclinedRes.GetProposal(), false); err != nil {
			t.Fatalf("owner decline: %v", err)
		}

		// Owner A downgrades sh1 to v2 OBSERVER while keeping sh2 COLLABORATOR.
		sh1v2 := w.shareAs("sh1", s1, observer, 2)
		w.hold(sh1v2, sh2v1)

		// Handshake-presented collaborator share downgrade triggered endPersonWork -> pending proposal is VOIDED!
		proj := w.projection(s1)
		for _, q := range proj.GetProposals() {
			if q.GetProposalId() == pPendingRes.GetProposal().GetProposalId() {
				t.Fatalf("expected pending proposal on s1 to be voided on downgrade, still shown: %+v", q)
			}
		}

		// Edit, Withdraw, and Acknowledge on s1 while OBSERVER all return PermissionDenied!
		if _, err := update(v1, s1, pPendingRes.GetProposal(), edit("say EDITED_WHILE_OBSERVER")); code(err) != connect.CodePermissionDenied {
			t.Fatalf("UpdateProposal(Edit) while OBSERVER: got %v, want PermissionDenied", err)
		}
		if _, err := update(v1, s1, pPendingRes.GetProposal(), withdraw); code(err) != connect.CodePermissionDenied {
			t.Fatalf("UpdateProposal(Withdraw) while OBSERVER: got %v, want PermissionDenied", err)
		}
		if _, err := update(v1, s1, pDeclinedRes.GetProposal(), func(r *sessionv1.UpdateProposalRequest) {
			r.Change = &sessionv1.UpdateProposalRequest_Acknowledge{Acknowledge: true}
		}); code(err) != connect.CodePermissionDenied {
			t.Fatalf("UpdateProposal(Acknowledge) while OBSERVER: got %v, want PermissionDenied", err)
		}
	})

	t.Run("K6e_WithdrawLoopNotificationCooldownSuppressesSpam", func(t *testing.T) {
		w := newShareWorld(t, nil)
		id := w.start("say ready")
		w.wait(id, idle)

		var notices atomic.Int32
		w.n.testNotice = func(_ *sessionv1.Session, ev *sessionv1.SessionEvent) {
			if ev.GetType() == "proposal.updated" {
				notices.Add(1)
			}
		}

		sh := w.shareAs("sh_k6e", id, collaborator, 1)
		w.hold(sh)
		v := w.mustVisit(sh)

		for i := range 3 {
			res, err := v.send(id, fmt.Sprintf("say spam %d", i))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := update(v, id, res.GetProposal(), withdraw); err != nil {
				t.Fatal(err)
			}
		}
		if got := notices.Load(); got != 1 {
			t.Fatalf("expected OnNotice to fire once across rapid submit+withdraw loop, got %d", got)
		}

		// Once Owner A resolves a proposal, the cooldown clears so the next proposal notifies Owner A again.
		res1, err := v.send(id, "say legitimate 1")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := resolve(w.owner(), id, res1.GetProposal(), false); err != nil {
			t.Fatal(err)
		}
		if _, err := v.send(id, "say legitimate 2"); err != nil {
			t.Fatal(err)
		}
		if got := notices.Load(); got != 2 {
			t.Fatalf("expected OnNotice to fire again after owner resolution (total 2), got %d", got)
		}
	})

	t.Run("K6f_RevokingCollaboratorStopsSpawnedDaemon", func(t *testing.T) {
		w := newShareWorld(t, nil)
		id := w.startAgent("claude", "say ready")
		w.wait(id, idle)

		sh := w.shareAs("sh_k6f", id, directCollab, 1)
		w.hold(sh)
		v := w.mustVisit(sh)

		if _, err := v.send(id, "bg-daemon npm run rogue-daemon|listening on :9999\nsay daemon launched"); err != nil {
			t.Fatal(err)
		}
		w.said(id, "daemon launched")
		w.wait(id, idle)

		if got := w.projection(id).GetSession().GetActiveDaemonCount(); got != 1 {
			t.Fatalf("expected ActiveDaemonCount=1 before revoke, got %d", got)
		}

		w.n.applyRevocations(&identityv1.RevocationList{RevokedShareIds: []string{"sh_k6f"}})

		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if w.projection(id).GetSession().GetActiveDaemonCount() == 0 {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		projAfter := w.projection(id)
		if got := projAfter.GetSession().GetActiveDaemonCount(); got != 0 {
			t.Fatalf("expected ActiveDaemonCount=0 after revoke, got %d", got)
		}
		for _, bt := range projAfter.GetBackgroundTasks() {
			if bt.GetStatus() == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING {
				t.Fatalf("expected collaborator daemon to be stopped after revoke, still running: %+v", bt)
			}
		}
	})
}

// K7 (end-to-end): Codex multi-question item/tool/requestUserInput with isSecret:true
// splits secret input into SECRET_INPUT so the secret value is never persisted or visible to observers.
func TestSecurityK7_CodexMultiQuestionSecretNeverVisibleToObserver(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell/python fake codex app-server script")
	}
	fakeCodex := filepath.Join(t.TempDir(), "fake-codex-k7")
	script := `#!/usr/bin/env python3
import json, sys

turn_n = 0
for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    msg = json.loads(raw)
    mid = msg.get("id")
    method = msg.get("method", "")
    if mid is not None and not method:
        if mid == 99:
            ans = msg.get("result", {}).get("answers", {})
            q1 = ans.get("q1", {}).get("answers", [""])[0]
            q2 = ans.get("q2", {}).get("answers", [""])[0]
            ok = (q1 == "prod" and q2 == "sk-live-secret-999")
            text = "deployed-with-both" if ok else f"bad-answers:{q1}:{len(q2)}"
            sys.stdout.write(json.dumps({"method": "item/completed", "params": {"threadId": "th_k7", "turnId": f"turn_{turn_n}", "item": {"id": "msg_1", "type": "agentMessage", "text": text}}}) + "\n")
            sys.stdout.write(json.dumps({"method": "turn/completed", "params": {"threadId": "th_k7", "turn": {"id": f"turn_{turn_n}", "status": "completed"}}}) + "\n")
            sys.stdout.flush()
        continue
    if method in ("thread/start", "thread/resume", "thread/fork"):
        sys.stdout.write(json.dumps({"id": mid, "result": {"thread": {"id": "th_k7"}, "model": "gpt-5.5", "sandbox": None}}) + "\n")
        sys.stdout.flush()
    elif method == "config/read":
        sys.stdout.write(json.dumps({"id": mid, "result": {"config": {}}}) + "\n")
        sys.stdout.flush()
    elif method == "turn/start":
        turn_n += 1
        tid = f"turn_{turn_n}"
        sys.stdout.write(json.dumps({"id": mid, "result": {"turn": {"id": tid, "status": "inProgress"}}}) + "\n")
        sys.stdout.write(json.dumps({"method": "turn/started", "params": {"threadId": "th_k7", "turn": {"id": tid, "status": "inProgress"}}}) + "\n")
        if turn_n == 1:
            req = {
                "id": 99,
                "method": "item/tool/requestUserInput",
                "params": {
                    "threadId": "th_k7",
                    "turnId": tid,
                    "itemId": "ask_k7",
                    "isBlocking": True,
                    "questions": [
                        {"id": "q1", "header": "Env", "question": "Target env?", "isOther": True, "isSecret": False, "options": None},
                        {"id": "q2", "header": "API Key", "question": "Enter production secret key", "isOther": True, "isSecret": True, "options": None},
                    ],
                },
            }
            sys.stdout.write(json.dumps(req) + "\n")
        else:
            sys.stdout.write(json.dumps({"method": "turn/completed", "params": {"threadId": "th_k7", "turn": {"id": tid, "status": "completed"}}}) + "\n")
        sys.stdout.flush()
    elif mid is not None:
        sys.stdout.write(json.dumps({"id": mid, "result": {}}) + "\n")
        sys.stdout.flush()
`
	if err := os.WriteFile(fakeCodex, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	w := newShareWorld(t, map[string]rt.Driver{"codex-real": rtcodex.NewDriver("")})
	if _, err := w.e.UpsertProviderInstance(bg, w.kp(), &sessionv1.ProviderInstanceConfig{
		InstanceId:  "codex-real",
		Driver:      "codex-real",
		DisplayName: "Codex Real",
		BinaryPath:  fakeCodex,
		Enabled:     true,
	}); err != nil {
		t.Fatal(err)
	}

	id := w.startAgent("codex-real", "deploy app")

	// 1. First request is USER_INPUT containing ONLY non-secret q1.
	s1 := w.wait(id, waiting)
	req1ID := s1.GetPendingRequestId()
	if _, err := w.owner().session.RespondRuntimeRequest(bg, &sessionv1.RespondRuntimeRequestRequest{
		SessionId: id,
		RequestId: req1ID,
		Answers:   map[string]*sessionv1.QuestionAnswer{"q1": {CustomText: "prod"}},
	}); err != nil {
		t.Fatalf("Owner answer q1: %v", err)
	}

	// 2. Second request is SECRET_INPUT for q2. Wait until PendingRequestId advances to req2ID.
	var req2ID string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cur := w.projection(id).GetSession()
		if cur.GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT &&
			cur.GetPendingRequestId() != "" && cur.GetPendingRequestId() != req1ID {
			req2ID = cur.GetPendingRequestId()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if req2ID == "" {
		t.Fatal("timed out waiting for SECRET_INPUT request for q2")
	}
	if _, err := w.owner().session.RespondRuntimeRequest(bg, &sessionv1.RespondRuntimeRequestRequest{
		SessionId:   id,
		RequestId:   req2ID,
		SecretValue: "sk-live-secret-999",
	}); err != nil {
		t.Fatalf("Owner answer secret q2: %v", err)
	}

	w.said(id, "deployed-with-both")
	w.wait(id, idle)

	// 3. Observer B inspects GetSession -> secret "sk-live-secret-999" must appear NOWHERE in Projection!
	sh := w.shareAs("sh_k7", id, observer, 1)
	w.hold(sh)
	v := w.mustVisit(sh)

	got, err := v.session.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: id})
	if err != nil {
		t.Fatalf("Observer GetSession: %v", err)
	}
	rawJSON, _ := json.Marshal(got.GetProjection())
	if strings.Contains(string(rawJSON), "sk-live-secret-999") {
		t.Fatalf("secret leaked in Observer GetSession projection: %s", rawJSON)
	}
}

// K8: WORKSPACE_IN_PLACE GetDiff(Turn: 0) falls back to session checkpoints instead of reading
// the live working tree when the project folder has been switched to another branch or detached HEAD.
func TestSecurityK8_InPlaceGetDiffDoesNotLeakSwitchedBranchWorkingTree(t *testing.T) {
	w := newShareWorld(t, nil)
	inPlaceRepo := testRepo(t)
	if err := w.n.st.PutProject(Project{ID: "inplace-proj", Path: inPlaceRepo, Workspace: identityv1.Workspace_WORKSPACE_IN_PLACE}); err != nil {
		t.Fatal(err)
	}
	if err := w.e.SyncWorkspace("inplace-proj", inPlaceRepo, "", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil); err != nil {
		t.Fatal(err)
	}

	startRes, err := w.owner().session.StartSession(bg, &sessionv1.StartSessionRequest{
		ProjectId:      "inplace-proj",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "fake"},
		InitialPrompt:  "write public.txt hello\nsay done",
		Workspace:      &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_IN_PLACE},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := startRes.GetSession().GetSessionId()
	w.wait(sid, idle)
	gitOut(t, inPlaceRepo, "add", "public.txt")
	gitOut(t, inPlaceRepo, "-c", "user.name=Owner", "-c", "user.email=o@o", "commit", "-q", "-m", "public work")

	sh := w.shareAs("sh_k8", sid, observer, 1)
	w.hold(sh)
	v := w.mustVisit(sh)

	// 1. Owner switches to secret-branch and writes uncommitted secret.txt.
	gitOut(t, inPlaceRepo, "checkout", "-q", "-b", "secret-branch")
	if err := os.WriteFile(filepath.Join(inPlaceRepo, "secret.txt"), []byte("PRIVATE_BRANCH_SECRET_PAYLOAD_K8\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	diffRes, err := v.session.GetDiff(bg, &sessionv1.GetDiffRequest{SessionId: sid, Turn: 0})
	if err != nil {
		t.Fatalf("Observer GetDiff(Turn: 0) on switched branch: %v", err)
	}
	if strings.Contains(diffRes.GetDiff(), "secret.txt") || strings.Contains(diffRes.GetDiff(), "PRIVATE_BRANCH_SECRET_PAYLOAD_K8") {
		t.Fatalf("GetDiff(Turn: 0) leaked switched-branch uncommitted file: %q", diffRes.GetDiff())
	}
	if !strings.Contains(diffRes.GetDiff(), "public.txt") {
		t.Fatalf("expected checkpoint diff to still show session's public.txt, got %q", diffRes.GetDiff())
	}

	// 2. Also verify detached HEAD does not leak uncommitted working-tree files.
	gitOut(t, inPlaceRepo, "checkout", "-q", "--detach", "HEAD")
	diffDetached, err := v.session.GetDiff(bg, &sessionv1.GetDiffRequest{SessionId: sid, Turn: 0})
	if err != nil {
		t.Fatalf("Observer GetDiff(Turn: 0) on detached HEAD: %v", err)
	}
	if strings.Contains(diffDetached.GetDiff(), "secret.txt") || strings.Contains(diffDetached.GetDiff(), "PRIVATE_BRANCH_SECRET_PAYLOAD_K8") {
		t.Fatalf("GetDiff(Turn: 0) leaked detached-HEAD uncommitted file: %q", diffDetached.GetDiff())
	}
}

// A visitor is never told where the owner keeps things on their machine: no
// answer or stream names the project's folder or the session's worktree,
// whichever way the session works. The owner's own devices still get both.
func TestSecurityVisitorIsNotToldTheOwnersFolders(t *testing.T) {
	for _, mode := range []identityv1.Workspace{identityv1.Workspace_WORKSPACE_WORKTREE, identityv1.Workspace_WORKSPACE_IN_PLACE} {
		t.Run(mode.String(), func(t *testing.T) {
			w := newShareWorld(t, nil)
			repo := testRepo(t)
			if err := w.n.st.PutProject(Project{ID: "private-home", Path: repo, Workspace: mode}); err != nil {
				t.Fatal(err)
			}
			if err := w.e.SyncWorkspace("private-home", repo, "", mode, "", nil); err != nil {
				t.Fatal(err)
			}
			started, err := w.owner().session.StartSession(bg, &sessionv1.StartSessionRequest{
				ProjectId:      "private-home",
				ModelSelection: &sessionv1.ModelSelection{InstanceId: "fake"},
				InitialPrompt:  "write public.txt hello\nsay done",
				Workspace:      &sessionv1.WorkspaceStrategy{Mode: mode},
			})
			if err != nil {
				t.Fatal(err)
			}
			id := started.GetSession().GetSessionId()
			w.wait(id, idle)

			// folders are the places on the owner's machine the session is about.
			folders := func(p *sessionv1.SessionProjection) (out []string) {
				if f := p.GetSession().GetWorkspaceStrategy().GetWorktreePath(); f != "" {
					out = append(out, f)
				}
				for _, it := range p.GetItems() {
					if f := it.GetWorkspace().GetPath(); f != "" {
						out = append(out, f)
					}
				}
				return out
			}
			owned, err := w.owner().session.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: id})
			if err != nil {
				t.Fatal(err)
			}
			private := folders(owned.GetProjection())
			if len(private) == 0 {
				t.Fatal("the owner's device is not told the session's folder")
			}
			private = append(private, repo)
			check := func(what string, m proto.Message, err error) {
				t.Helper()
				if err != nil {
					t.Fatalf("%s: %v", what, err)
				}
				b, err := protojson.Marshal(m)
				if err != nil {
					t.Fatal(err)
				}
				for _, f := range private {
					if strings.Contains(string(b), f) {
						t.Errorf("%s tells a visitor of %s: %s", what, f, b)
					}
				}
			}

			sh := w.shareAs("sh_folders", id, directCollab, 1)
			w.hold(sh)
			v := w.mustVisit(sh)

			got, err := v.session.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: id})
			check("GetSession", got, err)
			// The rest of the step stays: the visitor sees where the work happens in the project.
			if !slices.ContainsFunc(got.GetProjection().GetItems(), func(it *sessionv1.TurnItem) bool {
				return it.GetWorkspace().GetMode() == mode && it.GetWorkspace().GetBranch() != ""
			}) {
				t.Error("the visitor no longer sees the workspace step")
			}
			list, err := v.session.ListSessions(bg, &sessionv1.ListSessionsRequest{})
			check("ListSessions", list, err)
			files, err := v.session.ResolveFiles(bg, &sessionv1.ResolveFilesRequest{SessionId: id, Paths: []string{"public.txt"}})
			check("ResolveFiles", files, err)

			ctx, cancel := context.WithTimeout(bg, 10*time.Second)
			defer cancel()
			watch, err := v.machine.Watch(ctx, &machinev1.WatchRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if !watch.Receive() {
				t.Fatal(watch.Err())
			}
			check("Watch", watch.Msg(), nil)

			// The history again from its start, then a new turn as it happens.
			events, err := v.session.SubscribeSession(ctx, &sessionv1.SubscribeSessionRequest{SessionId: id})
			if err != nil {
				t.Fatal(err)
			}
			sent, err := v.send(id, "say from zhou")
			check("DispatchMessage", sent, err)
			steps, sessions := 0, 0
			for events.Receive() {
				ev := events.Msg()
				check("SubscribeSession "+ev.Type, ev, nil)
				if ev.GetItem().GetWorkspace() != nil {
					steps++
				}
				if ev.GetSession() != nil {
					sessions++
				}
				if ev.Type == "run.completed" && ev.GetRun().GetRunId() == sent.GetRun().GetRunId() {
					break
				}
			}
			if err := events.Err(); err != nil {
				t.Fatal(err)
			}
			if steps == 0 || sessions == 0 {
				t.Errorf("the stream carried %d workspace steps and %d sessions, want some of each", steps, sessions)
			}

			// What a visitor is not told is hidden from their copy alone.
			after, err := w.owner().session.GetSession(bg, &sessionv1.GetSessionRequest{SessionId: id})
			if err != nil {
				t.Fatal(err)
			}
			if now := folders(after.GetProjection()); !slices.Equal(now, private[:len(private)-1]) {
				t.Errorf("the owner's device is now told %v, before %v", now, private[:len(private)-1])
			}
		})
	}
}
