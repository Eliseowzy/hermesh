package relay_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1/relayv1connect"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// setEmail gives p's account an address.
func (p *person) setEmail(e string) {
	p.w.mu.Lock()
	defer p.w.mu.Unlock()
	p.w.email[p.ownerID] = e
}

// invite has the relay email a link of a's to an address.
func (a *person) invite(offer, to string) (*relayv1.InviteShareByEmailResponse, error) {
	return a.owner.InviteShareByEmail(bg, &relayv1.InviteShareByEmailRequest{OfferId: offer, Key: []byte("key-of-" + offer + "-0123456789"), Email: to, Locale: "zh"})
}

// take is b asking for an email invite of a's with the key the email carried.
func (b *person) take(a *person, offer string, key []byte) error {
	req := b.w.sign(&identityv1.ShareRequest{OfferId: offer, SharerOwnerId: a.ownerID, RequesterOwnerId: b.ownerID,
		RequesterChain: b.chain, RequesterDeviceCert: b.cert, Proof: identity.ShareProof(key, offer, a.ownerID, b.ownerID), CreatedAt: timestamppb.Now()}, b.key)
	_, err := b.owner.RequestShare(bg, &relayv1.RequestShareRequest{Request: req})
	return err
}

func (w *world) sent() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.mails)
}

// An email invite: the email carries the link; the person whose account has
// the address sees it in the app too; whoever takes it is asked about like
// anyone with a link; approving it raises how many may wait.
func TestEmailInvite(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPerson("An"), w.newPerson("Bo")
	a.setEmail("an@example.com")
	b.setEmail("Bo@Example.com")
	m := a.newMachine()

	info, err := relayv1connect.NewRelayPublicServiceClient(http.DefaultClient, w.url).GetInfo(bg, &relayv1.GetInfoRequest{})
	if err != nil || !info.ShareByEmail {
		t.Fatalf("share_by_email not told: %v %v", info, err)
	}
	res, err := a.invite("of_1", " bo@EXAMPLE.com ")
	if err != nil || res.Already || res.OfferId != "of_1" {
		t.Fatalf("invite: %v %v", res, err)
	}
	if w.sent() != 1 || w.mails[0].To != "bo@example.com" || w.mails[0].SharerID != a.ownerID || w.mails[0].Locale != "zh" {
		t.Fatalf("mail: %+v", w.mails)
	}
	key := w.mails[0].Key

	// Again to the same address: nothing more is sent.
	if res, err := a.invite("of_2", "bo@example.com"); err != nil || !res.Already || res.OfferId != "of_1" || w.sent() != 1 {
		t.Fatalf("again: %v %v (%d sent)", res, err, w.sent())
	}
	l, _ := a.owner.ListShares(bg, &relayv1.ListSharesRequest{})
	if len(l.EmailInvites) != 1 || l.EmailInvites[0].Email != "bo@example.com" {
		t.Fatalf("a's invites: %v", l.EmailInvites)
	}

	// Bo's account has the address: the invite is in Bo's list, with its key.
	mine, err := b.owner.ListSharedWithMe(bg, &relayv1.ListSharedWithMeRequest{})
	if err != nil || len(mine.EmailInvites) != 1 || mine.EmailInvites[0].Sharer.GetName() != "An" || string(mine.EmailInvites[0].Key) != string(key) {
		t.Fatalf("bo's invites: %v %v", mine, err)
	}
	// Nobody else's.
	c := w.newPerson("Cy")
	c.setEmail("cy@example.com")
	if l, _ := c.owner.ListSharedWithMe(bg, &relayv1.ListSharedWithMeRequest{}); len(l.EmailInvites) != 0 {
		t.Fatalf("cy sees %v", l.EmailInvites)
	}

	if err := b.take(a, "of_1", key); err != nil {
		t.Fatal(err)
	}
	l, _ = a.owner.ListShares(bg, &relayv1.ListSharesRequest{})
	if len(l.EmailInvites) != 0 || len(l.Requests) != 1 || l.Requests[0].Email != "bo@example.com" {
		t.Fatalf("after taking: %v %v", l.EmailInvites, l.Requests)
	}
	if mine, _ := b.owner.ListSharedWithMe(bg, &relayv1.ListSharedWithMeRequest{}); len(mine.EmailInvites) != 0 {
		t.Fatalf("a taken invite still listed: %v", mine.EmailInvites)
	}
	// Taken: nobody else may.
	if err := c.take(a, "of_1", key); code(err) != connect.CodeNotFound {
		t.Fatalf("cy took a taken invite: %v", err)
	}
	if _, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{Share: a.share("sh_1", b, m.MachineID(), "s1", 1), OfferId: "of_1"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := w.st.ShareInviteCredit(a.ownerID); n != 1 {
		t.Fatalf("credit %d", n)
	}
}

// What waits is bounded, not what is sent: ten at first; one pending or
// withdrawn counts until approved or expired; each approved frees its slot and
// raises the bound by two.
func TestEmailInviteQuota(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPerson("An"), w.newPerson("Bo")
	a.setEmail("an@example.com")
	m := a.newMachine()
	for i := range 10 {
		if _, err := a.invite(fmt.Sprintf("of_%d", i), fmt.Sprintf("p%d@example.com", i)); err != nil {
			t.Fatalf("invite %d: %v", i, err)
		}
	}
	if _, err := a.invite("of_x", "px@example.com"); code(err) != connect.CodeResourceExhausted {
		t.Fatalf("eleventh waiting: %v", err)
	}
	// Withdrawn: gone from the list and nobody may take it, but it counts.
	if _, err := a.owner.DeclineShareRequest(bg, &relayv1.DeclineShareRequestRequest{OfferId: "of_0"}); err != nil {
		t.Fatal(err)
	}
	if l, _ := a.owner.ListShares(bg, &relayv1.ListSharesRequest{}); len(l.EmailInvites) != 9 {
		t.Fatalf("after withdrawing: %d listed", len(l.EmailInvites))
	}
	if err := b.take(a, "of_0", w.mails[0].Key); code(err) != connect.CodeNotFound {
		t.Fatalf("took a withdrawn invite: %v", err)
	}
	if _, err := a.invite("of_x", "px@example.com"); code(err) != connect.CodeResourceExhausted {
		t.Fatalf("withdrawing freed a place: %v", err)
	}
	// Taken (pending approval): still counts until approved. Approved: frees its place and adds two more.
	if err := b.take(a, "of_1", w.mails[1].Key); err != nil {
		t.Fatal(err)
	}
	if _, err := a.invite("of_x", "px@example.com"); code(err) != connect.CodeResourceExhausted {
		t.Fatalf("merely taking freed a place before approval: %v", err)
	}
	if _, err := a.owner.PublishShare(bg, &relayv1.PublishShareRequest{Share: a.share("sh_1", b, m.MachineID(), "s1", 1), OfferId: "of_1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.invite("of_x", "px@example.com"); err != nil {
		t.Fatalf("after approving: %v", err)
	}
	for _, i := range []int{20, 21} {
		if _, err := a.invite(fmt.Sprintf("of_%d", i), fmt.Sprintf("p%d@example.com", i)); err != nil {
			t.Fatalf("after approving, invite %d: %v", i, err)
		}
	}
	if _, err := a.invite("of_y", "py@example.com"); code(err) != connect.CodeResourceExhausted {
		t.Fatalf("over the raised bound: %v", err)
	}
}

// An address that refuses invites: the sharer is told nothing different,
// and nobody can take it or sees it.
func TestEmailInviteRefusedAddress(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPerson("An"), w.newPerson("Bo")
	a.setEmail("an@example.com")
	b.setEmail("bo@example.com")
	w.refuse["bo@example.com"] = true
	res, err := a.invite("of_1", "bo@example.com")
	if err != nil || res.Already {
		t.Fatalf("invite: %v %v", res, err)
	}
	if w.sent() != 0 {
		t.Fatal("sent to an address that refuses")
	}
	if l, _ := a.owner.ListShares(bg, &relayv1.ListSharesRequest{}); len(l.EmailInvites) != 1 {
		t.Fatalf("a was told: %v", l.EmailInvites)
	}
	if res, err := a.invite("of_2", "bo@example.com"); err != nil || !res.Already {
		t.Fatalf("again: %v %v", res, err)
	}
	if l, _ := b.owner.ListSharedWithMe(bg, &relayv1.ListSharedWithMeRequest{}); len(l.EmailInvites) != 0 {
		t.Fatalf("bo sees a refused invite: %v", l.EmailInvites)
	}
	if err := b.take(a, "of_1", []byte("key-of-of_1-0123456789")); code(err) != connect.CodeNotFound {
		t.Fatalf("took a refused invite: %v", err)
	}
}

func TestEmailInviteRefuses(t *testing.T) {
	w := newWorld(t)
	a := w.newPerson("An")
	if _, err := a.invite("of_1", "bo@example.com"); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("with no address of one's own: %v", err)
	}
	a.setEmail("An@example.com")
	for _, bad := range []string{"", "bo", "Bo <bo@example.com>", "bo@example.com, cy@example.com"} {
		if _, err := a.invite("of_1", bad); code(err) != connect.CodeInvalidArgument {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if _, err := a.invite("of_1", "an@EXAMPLE.com"); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("own address: %v", err)
	}
	// The center could not send it: no offer stays behind.
	if _, err := a.invite("of_1", "broken@example.com"); code(err) != connect.CodeUnavailable {
		t.Fatalf("paused: %v", err)
	}
	if offers, _ := w.st.ShareOffers(a.ownerID, time.Now()); len(offers) != 0 {
		t.Fatalf("left behind: %v", offers)
	}
	w.name[a.ownerID] = ""
	if _, err := a.invite("of_1", "bo@example.com"); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("with no name: %v", err)
	}
}
