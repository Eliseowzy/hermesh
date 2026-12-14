package owner

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"testing"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// registerPush registers d for notices under token, as the iPhone app does,
// asking for no kinds: share notices come anyway.
func (d *labDevice) registerPush(token string) *ecdh.PrivateKey {
	t := d.l.t
	t.Helper()
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.d.owner().RegisterPush(context.Background(), &localv1.RegisterPushRequest{
		Token: token, Environment: "production", NoticePublicKey: key.PublicKey().Bytes(),
	}); err != nil {
		t.Fatal(err)
	}
	return key
}

// notice waits for a push of kind to token and opens it with key.
func (l *shareLab) notice(token, kind string, key *ecdh.PrivateKey) (*sessionv1.Notice, string) {
	l.t.Helper()
	var n *sessionv1.Notice
	level := ""
	l.eventually(kind+" pushed to "+token, func() bool {
		for _, p := range l.pushes.list() {
			var apns struct {
				Aps struct {
					Level string `json:"interruption-level"`
				} `json:"aps"`
				Hermesh struct{ N, K string } `json:"hermesh"`
			}
			if p.Token != token || json.Unmarshal(p.Payload, &apns) != nil || apns.Hermesh.K != kind {
				continue
			}
			sealed, _ := base64.StdEncoding.DecodeString(apns.Hermesh.N)
			got := &sessionv1.Notice{}
			if err := identity.OpenNotice(key.Bytes(), sealed, got); err != nil {
				l.t.Fatalf("%s: %v", kind, err)
			}
			n, level = got, apns.Aps.Level
			return true
		}
		return false
	})
	return n, level
}

// TestSharePushes: each step of an email invite reaches the phone of whom
// it waits for, by name, sealed to that phone.
func TestSharePushes(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")
	l.mu.Lock()
	l.emails[an.ownerID], l.emails[bo.ownerID] = "an@example.com", "bo@example.com"
	l.mu.Unlock()
	m, shared, _ := an.newMachine()
	a, b := an.newDevice(), bo.newDevice()
	l.ready(a, b)
	aKey, bKey := a.registerPush("an-phone"), b.registerPush("bo-phone")
	l.eventually("email invites offered", func() bool { return a.state().ByEmail })

	// An invites Bo, whose account has the address.
	if _, err := a.local.InviteShareByEmail(bg, &localv1.InviteShareByEmailRequest{MachineId: m.MachineID(), SessionId: shared, Email: "bo@example.com"}); err != nil {
		t.Fatal(err)
	}
	var offer string
	l.eventually("an's invite listed", func() bool {
		if e := a.state().EmailInvites; len(e) == 1 {
			offer = e[0].OfferId
		}
		return offer != ""
	})
	n, level := l.notice("bo-phone", "share_invite", bKey)
	if n.Person != "An" || n.OfferId != offer || level == "time-sensitive" {
		t.Fatalf("invite notice: %v %q", n, level)
	}

	// Bo accepts: An's phone asks An to confirm, breaking through Focus.
	var link string
	l.eventually("bo's invite", func() bool {
		if f := b.state().InvitesForMe; len(f) == 1 {
			link = f[0].Link
		}
		return link != ""
	})
	if _, err := b.local.AcceptShareInvite(bg, &localv1.AcceptShareInviteRequest{Link: link}); err != nil {
		t.Fatal(err)
	}
	n, level = l.notice("an-phone", "share_request", aKey)
	if n.Person != "Bo" || n.OfferId != offer || level != "time-sensitive" {
		t.Fatalf("request notice: %v %q", n, level)
	}

	// An confirms: Bo's phone says the session is there to watch.
	l.eventually("an's request", func() bool { return len(a.state().Requests) == 1 })
	if _, err := a.local.ApproveShareRequest(bg, &localv1.ApproveShareRequestRequest{OfferId: offer}); err != nil {
		t.Fatal(err)
	}
	n, _ = l.notice("bo-phone", "share_ready", bKey)
	if n.Person != "An" || n.SessionId != shared {
		t.Fatalf("ready notice: %v", n)
	}
}
