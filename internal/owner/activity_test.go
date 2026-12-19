package owner

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// What counts as a person using the computer: awake, with an input of the
// last two minutes that did not come over Computer Control.
func TestActivityOfAPerson(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var injected time.Time
		a := newActivity(&Owner{})
		a.o.rep = newReplica(a.o)
		a.injected = func() time.Time { return injected }
		at := func(what string, idle uint32, awake, want bool) {
			t.Helper()
			if got := a.report(&localv1.ReportActivityRequest{Awake: awake, IdleSeconds: idle, Alerts: true}); got != want {
				t.Fatalf("%s: in use %v, want %v", what, got, want)
			}
		}
		at("just typed", 0, true, true)
		at("locked", 0, false, false)
		at("unlocked", 1, true, true)
		time.Sleep(118 * time.Second)
		at("119 s later", 119, true, true)
		time.Sleep(2 * time.Second)
		at("121 s later", 121, true, false)
		// From another device: the system's idle time starts anew, and a
		// second's rounding of it changes nothing.
		for i := range 30 {
			injected = time.Now().Add(-time.Duration(i%10) * 100 * time.Millisecond)
			at("controlled from afar", uint32(i%2), true, false)
			time.Sleep(activityTick)
		}
		time.Sleep(5 * time.Second)
		at("a person sits down", 0, true, true)
		injected = time.Now().Add(4 * time.Second)
		time.Sleep(5 * time.Second)
		at("controlled again, the person there a moment ago", 1, true, true)

		time.Sleep(activitySilent + time.Second)
		synctest.Wait()
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.inUse || a.app != nil {
			t.Fatal("in use, with its app gone")
		}
	})
}

// Nothing is reported before a phone's signed choice, and nothing for a
// choice the owner's own phone did not sign; with it the phone hears that
// the Mac is in use, and no more once the Mac says so, its notifications
// are off, or the phone's choice is.
func TestActivityIsReportedOnceAgreedTo(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an := l.newOwner("An")
	phone, mac := an.newDevice(), an.newDevice()
	l.ready(phone, mac)
	says := func(d *labDevice, inUse, alerts bool) {
		t.Helper()
		if _, err := d.local.ReportActivity(bg, &localv1.ReportActivityRequest{Awake: inUse, Alerts: alerts}); err != nil {
			t.Fatal(err)
		}
	}
	key, _ := ecdh.X25519().GenerateKey(rand.Reader)
	choose := func(only bool) {
		t.Helper()
		if _, err := phone.local.RegisterPush(bg, &localv1.RegisterPushRequest{Token: "an-phone", Environment: "production", NoticePublicKey: key.PublicKey().Bytes(), OnlyInUse: only}); err != nil {
			t.Fatal(err)
		}
	}
	sent := func(d *labDevice) bool {
		a := d.d.owner().act
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.sent
	}
	elsewhere := func(d *labDevice) bool { return d.d.owner().act.state().GetInUseElsewhere() }

	choose(false)
	says(mac, true, true)
	time.Sleep(300 * time.Millisecond)
	if sent(mac) || mac.d.owner().act.state().GetOn() {
		t.Fatal("reported though nobody agreed")
	}

	choose(true)
	l.eventually("the Mac reports, and the phone hears", func() bool { return sent(mac) && elsewhere(phone) })
	if elsewhere(mac) {
		t.Fatal("the Mac takes itself for another device")
	}
	says(phone, true, true)
	l.eventually("the Mac hears of the phone", func() bool { return elsewhere(mac) })
	says(phone, false, true)
	l.eventually("the phone left", func() bool { return !elsewhere(mac) })
	says(mac, true, false)
	l.eventually("it would not show a notification", func() bool { return !elsewhere(phone) })
	says(mac, true, true)
	l.eventually("it would again", func() bool { return elsewhere(phone) })
	choose(false)
	l.eventually("turned off", func() bool { return !mac.d.owner().act.state().GetOn() && !sent(mac) && !elsewhere(phone) })
	choose(true)
	l.eventually("on again", func() bool { return elsewhere(phone) })
	mac.d.owner().act.stop(bg)
	l.eventually("signed out", func() bool { return !elsewhere(phone) })

	// A relay that makes up a consent, or passes off someone else's.
	o := mac.d.owner()
	sign := func(p *labOwner, change func(*identityv1.PushRegistration)) *relayv1.PushTarget {
		dev, _ := identity.GenerateKey()
		pub := identity.MarshalPublicKey(dev.Public())
		reg := &identityv1.PushRegistration{OwnerId: an.ownerID, DevicePublicKey: pub, Token: "x", OnlyInUse: true, IssuedAt: timestamppb.Now()}
		if change != nil {
			change(reg)
		}
		signed, _ := identity.Sign(reg, dev)
		cert, _ := identity.Sign(&identityv1.OwnerDeviceCert{OwnerId: p.ownerID, DevicePublicKey: pub, IssuedAt: timestamppb.Now()}, p.root)
		return &relayv1.PushTarget{Registration: signed, DeviceCert: cert}
	}
	if !o.agreed(sign(an, nil)) {
		t.Fatal("the owner's own phone is not believed")
	}
	tampered := sign(an, func(r *identityv1.PushRegistration) { r.OnlyInUse = false })
	tampered.Registration.Body = sign(an, nil).Registration.Body
	for name, pt := range map[string]*relayv1.PushTarget{
		"without the choice": sign(an, func(r *identityv1.PushRegistration) { r.OnlyInUse = false }),
		"stopped":            sign(an, func(r *identityv1.PushRegistration) { r.Token = "" }),
		"another person's":   sign(l.newOwner("Bo"), nil),
		"tampered with":      tampered,
		"empty":              {},
	} {
		if o.agreed(pt) {
			t.Errorf("%s: taken for the owner's consent", name)
		}
	}
}

// A phone that joined, and chose it, while this Mac was away: the Mac hears
// of the choice together with the root chain that shows the phone to be the
// owner's.
func TestActivityOfANewPhone(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an := l.newOwner("An")
	before := an.chain
	phone := an.newDeviceWithRoot(an.addSecondRoot("iPhone"), "iPhone")
	l.ready(phone)
	key, _ := ecdh.X25519().GenerateKey(rand.Reader)
	if _, err := phone.local.RegisterPush(bg, &localv1.RegisterPushRequest{Token: "an-phone", Environment: "production", NoticePublicKey: key.PublicKey().Bytes(), OnlyInUse: true}); err != nil {
		t.Fatal(err)
	}
	an.chain = before // all the Mac knows as it comes back
	mac := an.newDevice()
	l.ready(mac)
	l.eventually("the Mac takes the new phone's word", func() bool { return mac.d.owner().act.state().GetOn() })
}
