package relay_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/relay"
)

func TestEmailInviteQuotaCountsPendingAndDeclinedRequests(t *testing.T) {
	t.Run("PendingRequestsStillCountTowardWaitingQuota", func(t *testing.T) {
		w := newWorld(t)
		a, c := w.newPerson("Attacker"), w.newPerson("Colluder")
		a.setEmail("attacker@example.com")

		for i := range 10 {
			offer := fmt.Sprintf("of_pending_%d", i)
			key := []byte(fmt.Sprintf("attacker-known-key-%02d-0123456789", i))
			res, err := a.owner.InviteShareByEmail(bg, &relayv1.InviteShareByEmailRequest{
				OfferId: offer,
				Key:     key,
				Email:   fmt.Sprintf("victim_%d@example.com", i),
				Locale:  "en",
			})
			if err != nil || res.Already {
				t.Fatalf("iteration %d InviteShareByEmail failed: %v %v", i, res, err)
			}
			if err := c.take(a, offer, key); err != nil {
				t.Fatalf("iteration %d RequestShare failed: %v", i, err)
			}
		}

		// Even though all 10 offers have pending requests (RequesterID != ""), none were approved,
		// so the 11th email invite must be rejected with CodeResourceExhausted.
		_, err := a.owner.InviteShareByEmail(bg, &relayv1.InviteShareByEmailRequest{
			OfferId: "of_pending_10",
			Key:     []byte("attacker-known-key-10-0123456789"),
			Email:   "victim_10@example.com",
			Locale:  "en",
		})
		if code(err) != connect.CodeResourceExhausted {
			t.Fatalf("expected 11th email invite to hit waiting quota, got: %v", err)
		}
		if w.sent() != 10 {
			t.Fatalf("expected at most 10 emails sent, got %d", w.sent())
		}
	})

	t.Run("ClaimAndDeclineClosesAsWithdrawnAndPreservesQuota", func(t *testing.T) {
		w := newWorld(t)
		a := w.newPerson("Attacker")
		colluders := []*person{w.newPerson("Colluder1"), w.newPerson("Colluder2")}
		a.setEmail("attacker@example.com")

		for i := range 10 {
			offer := fmt.Sprintf("of_declined_%d", i)
			key := []byte(fmt.Sprintf("attacker-known-key-%02d-0123456789", i))
			if _, err := a.owner.InviteShareByEmail(bg, &relayv1.InviteShareByEmailRequest{
				OfferId: offer,
				Key:     key,
				Email:   fmt.Sprintf("victim_full_%d@example.com", i),
				Locale:  "en",
			}); err != nil {
				t.Fatalf("iteration %d InviteShareByEmail failed: %v", i, err)
			}
			col := colluders[i/5]
			if err := col.take(a, offer, key); err != nil {
				t.Fatalf("iteration %d RequestShare failed: %v", i, err)
			}
			if _, err := a.owner.DeclineShareRequest(bg, &relayv1.DeclineShareRequestRequest{OfferId: offer}); err != nil {
				t.Fatalf("iteration %d DeclineShareRequest failed: %v", i, err)
			}
		}

		// 11th invite must fail because all 10 declined email offers remain closed as withdrawn until expiry.
		_, err := a.owner.InviteShareByEmail(bg, &relayv1.InviteShareByEmailRequest{
			OfferId: "of_declined_10",
			Key:     []byte("attacker-known-key-10-0123456789"),
			Email:   "victim_full_10@example.com",
			Locale:  "en",
		})
		if code(err) != connect.CodeResourceExhausted {
			t.Fatalf("expected 11th email invite after claim+decline to hit quota, got: %v", err)
		}
		if w.sent() != 10 {
			t.Fatalf("expected 10 emails sent, got %d", w.sent())
		}

		offers, err := w.st.ShareOffers(a.ownerID, time.Now())
		if err != nil || len(offers) != 10 {
			t.Fatalf("expected 10 withdrawn offers retained until expiry, got %d (%v)", len(offers), err)
		}
		for _, off := range offers {
			if off.Closed != relay.ShareOfferWithdrawn || off.Request != nil || off.RequesterID != "" || off.Key != nil {
				t.Fatalf("expected withdrawn offer with cleared request/key, got %+v", off)
			}
		}
		ls, err := a.owner.ListShares(bg, &relayv1.ListSharesRequest{})
		if err != nil || len(ls.Requests) != 0 || len(ls.EmailInvites) != 0 {
			t.Fatalf("expected 0 active requests and 0 open email invites in ListShares, got requests=%d invites=%d err=%v",
				len(ls.GetRequests()), len(ls.GetEmailInvites()), err)
		}
	})
}

func TestPublishShareWithOfferRejectsOverwritingOtherShareAndInvalidInitialVersion(t *testing.T) {
	w := newWorld(t)
	a, b, c := w.newPerson("An"), w.newPerson("Bob"), w.newPerson("Charlie")
	m := a.newMachine()

	// 1. Brand-new ShareId with Version > 1 must be rejected.
	a.offer("offer_bad_ver")
	if _, err := b.owner.RequestShare(bg, &relayv1.RequestShareRequest{Request: b.request(b.device, a, "offer_bad_ver")}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{
		Share:   a.share("sh_new_v2", b, m.MachineID(), "session_1", 2),
		OfferId: "offer_bad_ver",
	}); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected CodeInvalidArgument for brand-new share at v2, got: %v", err)
	}

	// 2. Publish legitimate sh_1 (v1) for Bob on session_1.
	if _, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{
		Share:   a.share("sh_1", b, m.MachineID(), "session_1", 1),
		OfferId: "offer_bad_ver",
	}); err != nil {
		t.Fatal(err)
	}

	// 3. Charlie sends a ShareRequest on offer_2; attempting to reuse sh_1 for Charlie on session_2 must fail.
	a.offer("offer_2")
	if _, err := c.owner.RequestShare(bg, &relayv1.RequestShareRequest{Request: c.request(c.device, a, "offer_2")}); err != nil {
		t.Fatal(err)
	}
	overwriting := a.share("sh_1", c, m.MachineID(), "session_2", 2)
	if _, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{Share: overwriting, OfferId: "offer_2"}); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected CodeInvalidArgument when overwriting sh_1 for different grantee/session, got: %v", err)
	}

	// Verify Bob still holds sh_1 and Charlie holds nothing.
	bAfter, err := b.owner.ListSharedWithMe(bg, &relayv1.ListSharedWithMeRequest{})
	if err != nil || len(bAfter.Shares) != 1 {
		t.Fatalf("Bob should still hold sh_1, got %v %v", bAfter, err)
	}
	cAfter, err := c.owner.ListSharedWithMe(bg, &relayv1.ListSharedWithMeRequest{})
	if err != nil || len(cAfter.Shares) != 0 {
		t.Fatalf("Charlie should hold 0 shares, got %v %v", cAfter, err)
	}

	// 4. Reusing sh_1 for the SAME (Bob, m, session_1) requires Version > 1 (v1 rejected, v2 allowed).
	a.offer("offer_bob_reapprove")
	if _, err := b.owner.RequestShare(bg, &relayv1.RequestShareRequest{Request: b.request(b.device, a, "offer_bob_reapprove")}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{
		Share:   a.share("sh_1", b, m.MachineID(), "session_1", 1),
		OfferId: "offer_bob_reapprove",
	}); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected CodeInvalidArgument when not newer than held version, got: %v", err)
	}
	v2Same := w.sign(&identityv1.Share{
		OwnerId:      a.ownerID,
		ShareId:      "sh_1",
		Version:      2,
		Grantee:      &identityv1.Share_PersonOwnerId{PersonOwnerId: b.ownerID},
		GranteeLabel: "Bob",
		MachineId:    m.MachineID(),
		Resource:     &identityv1.Share_SessionId{SessionId: "session_1"},
		Role:         identityv1.ShareRole_SHARE_ROLE_COLLABORATOR,
		NotBefore:    timestamppb.Now(),
	}, a.root)
	if _, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{
		Share:   v2Same,
		OfferId: "offer_bob_reapprove",
	}); err != nil {
		t.Fatalf("expected reusing sh_1 at v2 for same (Bob, machine, session) to succeed, got: %v", err)
	}
}

func TestPublishShareAndSharesByEnforceShareSupported(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPerson("An"), w.newPerson("Bob")
	a.setEmail("an@example.com")
	b.setEmail("bob@example.com")
	m := a.newMachine()

	wholeMachineShare := &identityv1.Share{
		OwnerId:      a.ownerID,
		ShareId:      "sh_whole_machine",
		Version:      1,
		Grantee:      &identityv1.Share_PersonOwnerId{PersonOwnerId: b.ownerID},
		GranteeLabel: "Bob",
		MachineId:    m.MachineID(),
		Resource:     &identityv1.Share_WholeMachine{WholeMachine: true},
		Role:         identityv1.ShareRole_SHARE_ROLE_OBSERVER,
		NotBefore:    timestamppb.Now(),
	}
	projectShare := &identityv1.Share{
		OwnerId:      a.ownerID,
		ShareId:      "sh_project",
		Version:      1,
		Grantee:      &identityv1.Share_PersonOwnerId{PersonOwnerId: b.ownerID},
		GranteeLabel: "Bob",
		MachineId:    m.MachineID(),
		Resource:     &identityv1.Share_ProjectId{ProjectId: "p1"},
		Role:         identityv1.ShareRole_SHARE_ROLE_OBSERVER,
		NotBefore:    timestamppb.Now(),
	}

	if _, err := a.invite("of_email_wm", "bob@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := b.take(a, "of_email_wm", w.mails[0].Key); err != nil {
		t.Fatal(err)
	}
	if _, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{
		Share:   w.sign(wholeMachineShare, a.root),
		OfferId: "of_email_wm",
	}); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected WholeMachine share to fail with CodeInvalidArgument, got: %v", err)
	}
	if err := a.publishAsked(b, w.sign(projectShare, a.root)); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected ProjectId share to fail with CodeInvalidArgument, got: %v", err)
	}

	if credit, _ := w.st.ShareInviteCredit(a.ownerID); credit != 0 {
		t.Fatalf("expected 0 email invite credit, got %d", credit)
	}

	// Even if an unsupported share is present directly in ShareStore, sharesBy must skip it
	// for ListShares, ListSharedWithMe, and visitorTunnel.
	signedWM := w.sign(wholeMachineShare, a.root)
	if err := w.st.PutShare(wholeMachineShare, signedWM, b.request(b.device, a, "of_email_wm")); err != nil {
		t.Fatal(err)
	}
	list, err := a.owner.ListShares(bg, &relayv1.ListSharesRequest{})
	if err != nil || len(list.Shares) != 0 {
		t.Fatalf("expected unsupported stored share skipped in ListShares, got %v %v", list, err)
	}
	withMe, err := b.owner.ListSharedWithMe(bg, &relayv1.ListSharedWithMeRequest{})
	if err != nil || len(withMe.Shares) != 0 {
		t.Fatalf("expected unsupported stored share skipped in ListSharedWithMe, got %v %v", withMe, err)
	}
	if _, err := b.visit(b.device, a, m.MachineID(), signedWM); err == nil {
		t.Fatal("expected visitor tunnel blocked for unsupported stored share")
	}
}

func TestPublishShareRateLimitedAndNoOwnerIDEnumerationOracle(t *testing.T) {
	w := newWorld(t)
	a, realVictim := w.newPerson("Attacker"), w.newPerson("RealVictim")
	m := a.newMachine()

	fakeKey, _ := identity.GenerateKey()
	fakeOwnerID := identity.OwnerID(identity.MarshalPublicKey(fakeKey.Public()))

	dummyShare := func(targetOwnerID string) *identityv1.Signed {
		return w.sign(&identityv1.Share{
			OwnerId:   a.ownerID,
			ShareId:   "sh_probe",
			Version:   1,
			Grantee:   &identityv1.Share_PersonOwnerId{PersonOwnerId: targetOwnerID},
			MachineId: m.MachineID(),
			Resource:  &identityv1.Share_SessionId{SessionId: "s_probe"},
			Role:      identityv1.ShareRole_SHARE_ROLE_OBSERVER,
			NotBefore: timestamppb.Now(),
		}, a.root)
	}

	// 1. Both OfferId == "" and unasked OfferId != "" must return identical errors for real vs fake OwnerIDs.
	for _, offerID := range []string{"", "of_nonexistent"} {
		_, errReal := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{Share: dummyShare(realVictim.ownerID), OfferId: offerID})
		_, errFake := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{Share: dummyShare(fakeOwnerID), OfferId: offerID})
		if code(errReal) != connect.CodeFailedPrecondition || code(errFake) != connect.CodeFailedPrecondition {
			t.Fatalf("offer=%q unexpected codes: real=%v fake=%v", offerID, errReal, errFake)
		}
		if errReal.Error() != errFake.Error() || !strings.Contains(errReal.Error(), "answers no request waiting") {
			t.Fatalf("offer=%q distinct errors leaked account existence: real=%q vs fake=%q", offerID, errReal.Error(), errFake.Error())
		}
	}

	// 2. Continuing to probe PublishShare must hit shareCallsPerMinute (10/min -> CodeResourceExhausted).
	var rateLimited error
	for range 15 {
		if _, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{Share: dummyShare(fakeOwnerID)}); code(err) == connect.CodeResourceExhausted {
			rateLimited = err
			break
		}
	}
	if code(rateLimited) != connect.CodeResourceExhausted {
		t.Fatalf("expected CodeResourceExhausted from PublishShare rate limiter, got: %v", rateLimited)
	}
}
