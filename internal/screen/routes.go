package screen

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/transport/v5"
	"github.com/pion/webrtc/v4"
	"github.com/wlynxg/anet"
	"google.golang.org/protobuf/proto"

	screenv1 "github.com/hermeshai/hermesh/gen/go/hermesh/screen/v1"
)

// A session's second route, for a phone, which has its Wi-Fi and its mobile
// network at once: a connection of its own, over the network the session's
// own connection does not use, asked for with ConnectRequest.route. The flow
// has both as its paths (internal/screen/flow): the second one carries when
// nothing is heard on the first any more, and helps while that is slow;
// otherwise it carries a packet a second, to be known when it is needed.
//
// What the owner does, and what the machine says, goes by both, in the same
// order, and counts where it arrives first (inOrder).

const (
	routeEvery = 2 * time.Second  // how often it is looked whether there is another network
	routeAgain = 15 * time.Second // after one could not be had
	keepInputs = 64               // what a new route is told again: the first may not have delivered it
)

// inOrder takes numbered messages that come by two routes, each in order.
type inOrder struct {
	mu   sync.Mutex
	last uint32
}

// take calls f unless the message numbered n came already. 0 is no number:
// from an end that has one route.
func (o *inOrder) take(n uint32, f func()) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if n != 0 && n <= o.last {
		return
	}
	o.last = max(o.last, n)
	f()
}

// live says whether a connection has a path now.
func live(pc *webrtc.PeerConnection) bool {
	return pc != nil && pc.ConnectionState() == webrtc.PeerConnectionStateConnected
}

// interfaceNet is one of this device's networks: every socket is bound to it, whatever the
// system would choose. STUN and TURN servers are reached over UDP alone.
type interfaceNet struct {
	*systemNet
	name string
}

func (n *interfaceNet) Interfaces() ([]*transport.Interface, error) {
	all, err := n.systemNet.Interfaces()
	return slices.DeleteFunc(all, func(i *transport.Interface) bool { return i.Name != n.name }), err
}

func (n *interfaceNet) ListenUDP(network string, addr *net.UDPAddr) (transport.UDPConn, error) {
	if addr != nil && len(addr.IP) > 0 && !addr.IP.IsUnspecified() {
		return n.systemNet.ListenUDP(network, addr)
	}
	i, err := net.InterfaceByName(n.name)
	if err != nil {
		return nil, err
	}
	c, err := net.ListenUDP(network, addr)
	if err != nil {
		return nil, err
	}
	if err := bindToInterface(c, i.Index, network != "udp6"); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (n *interfaceNet) ListenPacket(network, _ string) (net.PacketConn, error) {
	return n.ListenUDP(network, &net.UDPAddr{})
}

func (*interfaceNet) DialTCP(string, *net.TCPAddr, *net.TCPAddr) (transport.TCPConn, error) {
	return nil, syscall.ENOTSUP
}

func (*interfaceNet) DialUDP(string, *net.UDPAddr, *net.UDPAddr) (transport.UDPConn, error) {
	return nil, syscall.ENOTSUP
}

// otherNetwork is a network of this device's own (Wi-Fi, the mobile one)
// that the address used is not on; "" when it has no other.
func otherNetwork(used string) string {
	var names []string
	now := ""
	ifaces, _ := anet.Interfaces()
	for _, i := range ifaces {
		if i.Flags&net.FlagUp == 0 || !strings.HasPrefix(i.Name, "en") && i.Name != "pdp_ip0" {
			continue
		}
		addrs, _ := anet.InterfaceAddrsByInterface(&i)
		usable := false
		for _, a := range addrs {
			ip := addrIP(a)
			usable = usable || UsableInterfaceIP(ip)
			if ip != nil && ip.String() == used {
				now = i.Name
			}
		}
		if usable {
			names = append(names, i.Name)
		}
	}
	slices.Sort(names) // Wi-Fi first, which the system prefers too
	if now == "" && len(names) > 0 {
		now = names[0]
	}
	for _, n := range names {
		if n != now {
			return n
		}
	}
	return ""
}

func onInterface(name string) (transport.Net, error) {
	n, err := newSystemNet()
	if err != nil {
		return nil, err
	}
	return &interfaceNet{systemNet: n, name: name}, nil
}

// viewerRoute is the second route, from the viewer's side.
type viewerRoute struct {
	network string
	pc      *webrtc.PeerConnection
	input   *webrtc.DataChannel
	newest  *webrtc.DataChannel
}

// routes keeps a second route while there is a network for one, until the
// session ends, and looks for the first again while that is lost.
func (v *Viewer) routes() {
	tick := time.NewTicker(routeEvery)
	defer tick.Stop()
	var not, again time.Time
	for {
		select {
		case <-v.done:
			v.dropRoute()
			return
		case <-tick.C:
		}
		v.mu.Lock()
		second, by := v.second, v.flow
		v.mu.Unlock()
		if !by {
			return
		}
		if second != nil && !live(second.pc) {
			v.dropRoute()
			second = nil
		}
		if !v.Connected() {
			if second != nil && time.Now().After(again) {
				again = time.Now().Add(5 * time.Second)
				ctx, cancel := v.within(5 * time.Second)
				v.Restart(ctx)
				cancel()
			}
			continue
		}
		want := v.cfg.other(v.localAddress())
		if second != nil && second.network != want {
			v.dropRoute()
			second = nil
		}
		if second != nil || want == "" || time.Now().Before(not) {
			continue
		}
		if err := v.openRoute(want); err != nil {
			not = time.Now().Add(routeAgain)
			v.log("screen: no second route", "network", want, "err", err)
		}
	}
}

func (v *Viewer) log(msg string, args ...any) {
	if v.cfg.Log != nil {
		v.cfg.Log.Info(msg, args...)
	}
}

// localAddress is this device's address on the network the first route uses; "" when not known.
func (v *Viewer) localAddress() string {
	pair, err := v.pc.SCTP().Transport().ICETransport().GetSelectedCandidatePair()
	if err != nil || pair == nil || pair.Local == nil {
		return ""
	}
	if pair.Local.Typ != webrtc.ICECandidateTypeHost {
		return pair.Local.RelatedAddress
	}
	return pair.Local.Address
}

func (v *Viewer) dropRoute() {
	v.mu.Lock()
	second := v.second
	v.second = nil
	v.mu.Unlock()
	if second != nil {
		second.pc.Close()
	}
}

// openRoute connects by the network named, and returns once that is done.
func (v *Viewer) openRoute(name string) error {
	network, err := v.cfg.on(name)
	if err != nil {
		return err
	}
	api, err := newAPI(nil, &ice.BoundedNATPunchNet{Net: network}, nil, flowOnly)
	if err != nil {
		return err
	}
	pc, err := api.NewPeerConnection(v.pc.GetConfiguration())
	if err != nil {
		return err
	}
	fail := func(err error) error {
		pc.Close()
		return err
	}
	r := &viewerRoute{network: name, pc: pc}
	track, ack, err := newFlowTrack()
	if err != nil {
		return fail(err)
	}
	if _, err := pc.AddTrack(track); err != nil {
		return fail(err)
	}
	if r.input, err = pc.CreateDataChannel(inputChannel, nil); err != nil {
		return fail(err)
	}
	unordered := false
	if r.newest, err = pc.CreateDataChannel(latestChannel, &webrtc.DataChannelInit{Ordered: &unordered}); err != nil {
		return fail(err)
	}
	r.input.OnMessage(func(m webrtc.DataChannelMessage) { v.onEvent(m.Data) })
	ready, came := make(chan struct{}), make(chan struct{})
	r.input.OnOpen(func() {
		v.imu.Lock()
		defer v.imu.Unlock()
		for _, b := range v.inputs {
			r.input.Send(b)
		}
		close(ready)
	})
	pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		close(came)
		go readFlow(t, func(b []byte) { v.recv.Arrive(1, b) })
	})
	ctx, cancel := v.within(15 * time.Second)
	defer cancel()
	o, err := pc.CreateOffer(nil)
	if err != nil {
		return fail(err)
	}
	g, err := gather(pc, o, nil)
	if err != nil {
		return fail(err)
	}
	g.wait(false)
	v.omu.Lock()
	session := v.session
	v.omu.Unlock()
	res, err := v.cfg.Connect(ctx, &screenv1.ConnectRequest{Offer: pc.LocalDescription().SDP, SessionId: session, Flow: FlowVersion, Route: true})
	if err != nil {
		return fail(err)
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: res.Answer}); err != nil {
		return fail(err)
	}
	select {
	case <-ready:
	case <-ctx.Done():
		return fail(errors.New("no path"))
	}
	v.recv.SetPath(1, ack)
	v.mu.Lock()
	v.second = r
	v.mu.Unlock()
	go func() {
		for { // as greet
			ack([]byte{0})
			select {
			case <-came:
				return
			case <-v.done:
				return
			case <-time.After(50 * time.Millisecond):
			}
			if !live(pc) {
				return
			}
		}
	}()
	v.log("screen: second route", "network", name, "after", time.Since(v.started).Round(time.Millisecond))
	return nil
}

// What the owner does goes by two data channels. Taps, keys and text go by
// the one that keeps their order, and with one route once more by the other,
// a moment later: where a packet was lost, its copy comes a round trip or
// more before the channel would have sent it again, and what follows does
// not wait.
//
// Of where the pointer is and how far was scrolled, only the latest matters.
// That goes by the other channel alone. A finger makes sixty steps a second
// or more, which a slow network can't take: they would wait in its queue,
// for seconds. So no more than latestMost are on their way at a time, and
// what is done meanwhile goes in one, once there is room.
const (
	copyAfter  = 15 * time.Millisecond // a network that lost a packet often loses those right behind it
	copyMost   = 1000                  // bytes: a packet's
	latestMost = 16
)

// sendBoth sends an input by the routes there are, numbered.
func (v *Viewer) sendBoth(move bool, input []byte) error {
	var in screenv1.Input
	if err := proto.Unmarshal(input, &in); err != nil {
		return err
	}
	v.mu.Lock()
	second := v.second
	v.mu.Unlock()
	v.imu.Lock()
	defer v.imu.Unlock()
	if move {
		v.moves++
		in.Order = v.moves
		v.latest[0], _ = proto.Marshal(&in)
		return v.tell()
	}
	if w := in.GetWheel(); w != nil {
		v.scrolled = &screenv1.Scrolled{X: w.X, Y: w.Y, Dx: v.scrolled.GetDx() + w.Dx, Dy: v.scrolled.GetDy() + w.Dy, Step: v.scrolled.GetStep() + 1}
		v.latest[1], _ = proto.Marshal(&screenv1.Input{Scrolled: v.scrolled, Order: v.order})
		return v.tell()
	}
	v.order++
	in.Order, in.Scrolled = v.order, v.scrolled
	input, err := proto.Marshal(&in)
	if err != nil {
		return err
	}
	err = errors.New("not connected")
	send := func(dc *webrtc.DataChannel) {
		if dc.ReadyState() == webrtc.DataChannelStateOpen && dc.Send(input) == nil {
			err = nil
		}
	}
	send(v.input)
	if second != nil {
		send(second.input)
	} else if len(input) <= copyMost {
		time.AfterFunc(copyAfter, func() { v.newest.Send(input) })
	}
	if err == nil {
		v.inputs = append(v.inputs, input)
		v.inputs = v.inputs[max(0, len(v.inputs)-keepInputs):]
	}
	return err
}

// tell sends the latest move and scrolling by the routes in use that have
// room, or else a little later. It is called with imu held.
func (v *Viewer) tell() error {
	v.mu.Lock()
	second := v.second
	v.mu.Unlock()
	use := []*webrtc.DataChannel{v.newest}
	// By the second only while it carries the picture, or the first is lost.
	if second != nil && (!v.Connected() || v.recv.Carried(1, 2*time.Second)) {
		use = append(use, second.newest)
	}
	use = slices.DeleteFunc(use, func(dc *webrtc.DataChannel) bool { return dc.ReadyState() != webrtc.DataChannelStateOpen })
	if len(use) == 0 {
		v.latest = [2][]byte{}
		return errors.New("not connected")
	}
	waits := false
	for i, b := range v.latest {
		sent := b == nil
		for _, dc := range use {
			// What is buffered is what the other end has not acknowledged.
			sent = b == nil || dc.BufferedAmount() < uint64(latestMost*len(b)) && dc.Send(b) == nil || sent
		}
		if sent {
			v.latest[i] = nil
		} else {
			waits = true
		}
	}
	if waits && !v.tells {
		v.tells = true
		time.AfterFunc(5*time.Millisecond, func() {
			v.imu.Lock()
			defer v.imu.Unlock()
			v.tells = false
			v.tell()
		})
	}
	return nil
}

// take passes an input on to the helper, and how far was scrolled before it:
// each once, and in the order they were done. By a channel that does not
// keep it (ordered), an input is taken only if it is the next.
func (s *hostSession) take(in *screenv1.Input, ordered bool) {
	s.tmu.Lock()
	defer s.tmu.Unlock()
	n, t := in.Order, in.Scrolled
	in.Order, in.Scrolled = 0, nil // not the helper's
	switch {
	case in.Event == nil:
		if t.GetStep() > s.ahead.GetStep() {
			s.ahead, s.follows = t, n
		}
	case n == 0, n == s.taken+1, n > s.taken && ordered:
		s.taken = max(s.taken, n)
		s.scroll(t)
		s.pass(in)
	}
	if s.follows <= s.taken {
		s.scroll(s.ahead)
	}
}

// scroll scrolls the machine by what is new.
func (s *hostSession) scroll(t *screenv1.Scrolled) {
	if t.GetStep() <= s.scrolled.GetStep() {
		return
	}
	w := &screenv1.Wheel{X: t.X, Y: t.Y, Dx: t.Dx - s.scrolled.GetDx(), Dy: t.Dy - s.scrolled.GetDy()}
	s.scrolled = t
	s.pass(&screenv1.Input{Event: &screenv1.Input_Wheel{Wheel: w}})
}

// hostRoute is the second route, from the machine's side.
type hostRoute struct {
	pc    *webrtc.PeerConnection
	input *webrtc.DataChannel
}

// route answers a viewer's offer of a second route, which replaces the one before.
func (s *hostSession) route(ctx context.Context, offer webrtc.SessionDescription) (string, error) {
	if s.flow == nil {
		return "", errors.New("the session has no flow")
	}
	network, err := newSystemNet()
	if err != nil {
		return "", err
	}
	api, err := newAPI(nil, &ice.BoundedNATPunchNet{Net: network}, nil, flowOnly)
	if err != nil {
		return "", err
	}
	var conf webrtc.Configuration
	if s.h.cfg.Servers != nil {
		conf.ICEServers = iceServers(s.h.cfg.Servers(ctx))
	}
	pc, err := api.NewPeerConnection(conf)
	if err != nil {
		return "", err
	}
	fail := func(err error) (string, error) {
		pc.Close()
		return "", err
	}
	track, write, err := newFlowTrack()
	if err != nil {
		return fail(err)
	}
	if _, err := pc.AddTrack(track); err != nil {
		return fail(err)
	}
	r := &hostRoute{pc: pc}
	pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) { // the viewer is ready (greet)
		s.flow.SetPath(1, write)
		readFlow(t, func(b []byte) { s.flow.Ack(1, b) })
	})
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		dc.OnMessage(func(m webrtc.DataChannelMessage) { s.onInput(m.Data, dc.Label() == inputChannel) })
		if dc.Label() == inputChannel {
			dc.OnOpen(func() {
				s.mu.Lock()
				r.input = dc
				s.mu.Unlock()
				s.sayAgain()
			})
		}
	})
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		s.h.cfg.Log.Info("screen: second route", "session", s.id, "state", st.String(), "after", time.Since(s.opened).Round(time.Millisecond))
		if st == webrtc.PeerConnectionStateFailed {
			pc.Close()
			s.lostRoute()
		}
	})
	s.mu.Lock()
	before, ended := s.second, s.ended
	if !ended {
		s.second = r
	}
	s.mu.Unlock()
	if ended {
		return fail(errors.New("the session has ended"))
	}
	if before != nil {
		before.pc.Close()
	}
	if err := pc.SetRemoteDescription(offer); err != nil {
		return fail(err)
	}
	a, err := pc.CreateAnswer(nil)
	if err != nil {
		return fail(err)
	}
	g, err := gather(pc, a, nil)
	if err != nil {
		return fail(err)
	}
	g.wait(false)
	return pc.LocalDescription().SDP, nil
}

// lostRoute ends the session once neither route is left.
func (s *hostSession) lostRoute() {
	s.mu.Lock()
	second := s.second
	s.mu.Unlock()
	first := s.pc.ConnectionState()
	if (first == webrtc.PeerConnectionStateFailed || first == webrtc.PeerConnectionStateClosed) && (second == nil || !live(second.pc)) {
		go s.end("")
	}
}
