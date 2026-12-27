package screen

import (
	"math"
	"sync"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"

	"github.com/hermeshai/hermesh/internal/screen/flow"
)

// The picture's other way, for slow and distant networks: messages of the
// helper's (apps/screen/macos, Parts.swift) carried by internal/screen/flow,
// each made when the network has room for it. A viewer that takes it says so
// in ConnectRequest.flow, and a machine that sends it in
// ConnectResponse.flow; between any others the picture is video, as before.
//
// Its packets go as the packets of a track, on the connection the session
// has: the same paths, the same keys. SCTP, under the data channels, has a
// congestion control of its own, which is what this replaces. The track is
// declared as audio, so that it never pairs with the video's; a machine that
// does not know it rejects it and sends video.

// FlowVersion is the newest flow this end knows.
const FlowVersion = 1

var flowCodec = webrtc.RTPCodecCapability{MimeType: "audio/hermesh-flow", ClockRate: 90000}

// ways: what a connection is set up for (newAPI).
type ways int

const (
	videoOnly   ways = iota
	videoOrFlow      // a viewer that takes both, until the machine answers
	flowOnly         // a machine, for a viewer that takes it
)

// newFlowTrack is one end's track, and a function that sends a packet on it.
func newFlowTrack() (*webrtc.TrackLocalStaticRTP, func([]byte), error) {
	t, err := webrtc.NewTrackLocalStaticRTP(flowCodec, "flow", "flow")
	if err != nil {
		return nil, nil, err
	}
	var mu sync.Mutex
	var n uint16
	return t, func(b []byte) {
		mu.Lock()
		defer mu.Unlock()
		n++
		t.WriteRTP(&rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: n}, Payload: b})
	}, nil
}

// readFlow hands on what comes on the other end's track, until it ends.
func readFlow(t *webrtc.TrackRemote, take func([]byte)) (packets int) {
	for {
		p, _, err := t.ReadRTP()
		if err != nil {
			return packets
		}
		packets++
		take(p.Payload)
	}
}

// pump asks the helper for a message each time the network has room for one,
// until the session ends. The helper answers when it has something to say.
func (s *hostSession) pump() {
	go s.flow.Run(s.done)
	for {
		room, bps := s.flow.Room()
		if !room {
			select {
			case <-s.done:
				return
			case <-time.After(2 * time.Millisecond):
			}
			continue
		}
		s.toHelper(KindNext, map[string]any{"bps": int(bps)})
		for waits := true; waits; {
			select {
			case <-s.done:
				return
			case <-s.came:
				waits = false
			case <-time.After(500 * time.Millisecond): // the network may be another by now
				if _, now := s.flow.Room(); math.Abs(now-bps) > bps/4 {
					bps = now
					s.toHelper(KindNext, map[string]any{"bps": int(bps)})
				}
			}
		}
	}
}

// logFlow says what the network was measured to carry.
func (s *hostSession) logFlow() {
	for i, p := range s.flow.Stats() {
		s.h.cfg.Log.Info("screen: flow", "session", s.id, "path", i, "kbps", int(p.Bps/1000), "rtt", p.RTT.Round(time.Millisecond), "least_rtt", p.MinRTT.Round(time.Millisecond), "main", p.Main)
	}
}

// greet tells the machine that this end can take packets: what it sends
// before that is lost, and the first of all takes the longest to be missed.
func (v *Viewer) greet() {
	for {
		v.mu.Lock()
		began := v.ssrc != 0
		v.mu.Unlock()
		if began {
			return
		}
		v.ack([]byte{0}) // no acknowledgement: the machine only sees that it came
		select {
		case <-v.done:
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// newReceiver puts the machine's messages together and tells it what came.
func (v *Viewer) newReceiver() *flow.Receiver {
	first := true
	r := flow.NewReceiver(func(b []byte) {
		if first {
			first = false
			v.log("screen: viewer first message", "after", time.Since(v.started).Round(time.Millisecond), "bytes", len(b))
		}
		v.cfg.Message(b)
	})
	r.AddPath(v.ack)
	return r
}

func (v *Viewer) receiveFlow(t *webrtc.TrackRemote) {
	v.mu.Lock()
	v.ssrc = uint32(t.SSRC())
	v.mu.Unlock()
	packets := readFlow(t, func(b []byte) { v.recv.Arrive(0, b) })
	v.log("screen: viewer receive ended", "packets", packets)
}
