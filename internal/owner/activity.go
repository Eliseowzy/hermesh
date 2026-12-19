package owner

import (
	"bytes"
	"context"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// activity tells the relay whether this device is in use, so that the
// owner's phones stay quiet meanwhile (docs/notifications-presence.md §2).
// The app says what it sees (ReportActivity), which stays here: the relay
// hears a yes or a no, and nothing at all until a phone's registration,
// whose signature is checked here, says the owner agreed to it.
type activity struct {
	o *Owner
	// injected is when Computer Control last moved or typed here.
	injected func() time.Time

	mu sync.Mutex
	// consents is what the relay last sent, and on whether one verified.
	consents    []*relayv1.PushTarget
	on          bool
	heard       bool // the relay knows of this at all
	elsewhere   bool
	every, idle time.Duration

	app    *localv1.ReportActivityRequest // what the app last said, nil once it fell silent
	silent *time.Timer
	person time.Time // a person's last input
	inUse  bool

	sent    bool // what the relay was last told, and when
	sentAt  time.Time
	sending bool
}

const (
	// activitySilent: an app that says nothing for this long is gone.
	activitySilent = 25 * time.Second
	// activityTick is how often the app says it.
	activityTick = 10 * time.Second
	// injectedNear: the system's idle time is in whole seconds, so an input
	// this near to one that came over Computer Control may be that one.
	injectedNear = 2 * time.Second
)

func newActivity(o *Owner) *activity {
	return &activity{o: o, every: 30 * time.Second, idle: 2 * time.Minute, injected: func() time.Time {
		if m := o.local(); m != nil {
			return m.LastScreenInput()
		}
		return time.Time{}
	}}
}

// report keeps what the app sees, and says whether a person uses this device.
func (a *activity) report(req *localv1.ReportActivityRequest) bool {
	injected := a.injected()
	a.mu.Lock()
	now := time.Now()
	if last := now.Add(-time.Duration(req.IdleSeconds) * time.Second); last.After(a.person) && last.Sub(injected).Abs() >= injectedNear {
		a.person = last
	}
	a.inUse = req.Awake && now.Sub(a.person) < a.idle
	changed := a.app.GetAlerts() != req.Alerts
	a.app = req
	if a.silent != nil {
		a.silent.Stop()
	}
	a.silent = time.AfterFunc(activitySilent, func() {
		a.mu.Lock()
		if a.app == req {
			a.app, a.inUse = nil, false
		}
		a.mu.Unlock()
		a.tell()
	})
	inUse := a.inUse
	a.mu.Unlock()
	a.tell()
	if changed {
		a.o.rep.kick()
	}
	return inUse
}

// told keeps what the relay says of the owner's choice and other devices.
func (a *activity) told(x *relayv1.Activity) {
	a.mu.Lock()
	same := a.on && len(a.consents) == len(x.Consents) // one that did not verify may by now
	for i := 0; same && i < len(x.Consents); i++ {
		same = proto.Equal(a.consents[i], x.Consents[i])
	}
	a.mu.Unlock()
	on := false
	if !same {
		for _, c := range x.Consents {
			on = on || a.o.agreed(c)
		}
	}
	a.mu.Lock()
	if same {
		on = a.on
	}
	changed := !a.heard || a.on != on || a.elsewhere != x.InUseElsewhere
	a.heard, a.consents, a.on, a.elsewhere = true, x.Consents, on, x.InUseElsewhere
	if x.EverySeconds > 0 {
		a.every = time.Duration(x.EverySeconds) * time.Second
	}
	if x.IdleSeconds > 0 {
		a.idle = time.Duration(x.IdleSeconds) * time.Second
	}
	if !on {
		a.sent = false // the relay has forgotten it
	}
	a.mu.Unlock()
	a.tell()
	if changed {
		a.o.rep.kick()
	}
}

// unheard: the relay tells no more. Nobody is known to use another device.
func (a *activity) unheard() {
	a.mu.Lock()
	changed := a.elsewhere
	a.elsewhere = false
	a.mu.Unlock()
	if changed {
		a.o.rep.kick()
	}
}

// agreed says whether a registration is one of the owner's devices' own, and
// says that the owner agreed to these reports.
func (o *Owner) agreed(pt *relayv1.PushTarget) bool {
	o.mu.Lock()
	trust, ownerID := o.trust, o.ownerID
	o.mu.Unlock()
	if trust == nil {
		return false
	}
	dc, _, err := trust.VerifyDeviceCert(pt.DeviceCert)
	if err != nil {
		return false
	}
	reg := &identityv1.PushRegistration{}
	_, err = identity.SelfSigned(pt.Registration, reg, func(r *identityv1.PushRegistration) []byte { return r.DevicePublicKey })
	return err == nil && reg.OnlyInUse && reg.Token != "" && reg.OwnerId == ownerID && bytes.Equal(reg.DevicePublicKey, dc.DevicePublicKey)
}

// state is what the screens show; nil from a relay that knows nothing of it.
func (a *activity) state() *localv1.Activity {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.heard {
		return nil
	}
	return &localv1.Activity{On: a.on, InUseElsewhere: a.on && a.elsewhere, Alerts: a.app.GetAlerts()}
}

// tell has the relay know, if it is to: a change at once, one report at a
// time and always of how it is by then; "in use" again every so often.
func (a *activity) tell() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.dueLocked() || a.sending {
		return
	}
	a.sending = true
	go func() {
		for {
			a.mu.Lock()
			if !a.dueLocked() {
				a.sending = false
				a.mu.Unlock()
				return
			}
			in := a.wantLocked()
			a.mu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), activityTick)
			err := a.send(ctx, in)
			cancel()
			if err != nil {
				a.mu.Lock()
				a.sending = false // again when the app next says something
				a.mu.Unlock()
				return
			}
		}
	}()
}

func (a *activity) wantLocked() bool { return a.on && a.inUse && a.app.GetAlerts() }

func (a *activity) dueLocked() bool {
	want := a.wantLocked()
	// Half a tick early rather than a whole one late.
	return want != a.sent || want && time.Since(a.sentAt) >= a.every-activityTick/2
}

func (a *activity) send(ctx context.Context, inUse bool) error {
	ctl, _, err := a.o.control(ctx)
	if err != nil {
		return err
	}
	at := time.Now()
	res, err := ctl.ReportActivity(ctx, &relayv1.ReportActivityRequest{InUse: inUse})
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.sent, a.sentAt = inUse, at
	a.mu.Unlock()
	if res.Activity != nil {
		a.told(res.Activity)
	}
	return nil
}

// stop: the owner signs out here, and this device is theirs no more to speak of.
func (a *activity) stop(ctx context.Context) {
	a.mu.Lock()
	was := a.sent
	if a.silent != nil {
		a.silent.Stop()
	}
	a.app, a.inUse, a.on, a.elsewhere, a.heard, a.consents = nil, false, false, false, false, nil
	a.mu.Unlock()
	if was {
		if err := a.send(ctx, false); err != nil {
			a.o.log.Debug("signing out: the relay still takes this device for in use, for two minutes", "err", err)
		}
	}
}
