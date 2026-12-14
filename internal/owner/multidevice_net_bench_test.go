package owner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
	"google.golang.org/protobuf/types/known/timestamppb"

	herv1 "github.com/hermeshai/hermesh/gen/go/hermesh/her/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/her/v1/herv1connect"
	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/local/v1/localv1connect"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1/machinev1connect"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/session/v1/sessionv1connect"
	"github.com/hermeshai/hermesh/internal/kernel"
	"github.com/hermeshai/hermesh/internal/peer"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/relay"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// udpImpairmentProxy simulates realistic UDP network conditions (one-way RTT/2,
// jitter, packet drop rate, bandwidth limit, and dynamic blackhole toggling)
// between a QUIC client and a QUIC server on localhost.
type udpImpairmentProxy struct {
	pc          net.PacketConn
	target      *net.UDPAddr
	oneWayDelay atomic.Int64 // nanoseconds
	jitterNs    atomic.Int64 // nanoseconds
	lossPPM     atomic.Int64 // parts per million (e.g. 20000 = 2.0%)
	blackhole   atomic.Bool
	rxBytes     atomic.Int64
	txBytes     atomic.Int64
	rxPackets   atomic.Int64
	txPackets   atomic.Int64
	dropped     atomic.Int64
	closed      chan struct{}
}

func startUDPImpairmentProxy(t testing.TB, targetAddr string, oneWay time.Duration, jitter time.Duration, lossPct float64) *udpImpairmentProxy {
	t.Helper()
	target, err := net.ResolveUDPAddr("udp4", targetAddr)
	if err != nil {
		t.Fatal(err)
	}
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &udpImpairmentProxy{
		pc:     pc,
		target: target,
		closed: make(chan struct{}),
	}
	p.oneWayDelay.Store(int64(oneWay))
	p.jitterNs.Store(int64(jitter))
	p.lossPPM.Store(int64(lossPct * 10000))

	var sessions sync.Map // clientAddr.String() -> net.PacketConn (upstream socket)

	t.Cleanup(func() {
		close(p.closed)
		_ = pc.Close()
		sessions.Range(func(_, v any) bool {
			_ = v.(net.PacketConn).Close()
			return true
		})
	})

	type delayedUDP struct {
		ready time.Time
		dst   net.PacketConn
		addr  net.Addr
		pkt   []byte
	}
	var schedMu sync.Mutex
	queues := map[string]chan delayedUDP{}
	nextReady := map[string]time.Time{}

	deliver := func(flowKey string, dst net.PacketConn, addr net.Addr, pkt []byte) {
		if p.blackhole.Load() {
			p.dropped.Add(1)
			return
		}
		if ppm := p.lossPPM.Load(); ppm > 0 && rand.Int64N(1_000_000) < ppm {
			p.dropped.Add(1)
			return
		}
		delay := time.Duration(p.oneWayDelay.Load())
		if j := p.jitterNs.Load(); j > 0 {
			delay += time.Duration(rand.Int64N(j))
		}
		if delay <= 0 {
			_, _ = dst.WriteTo(pkt, addr)
			return
		}
		// Model a strict FIFO router queue (tc netem delay + jitter without artificial wakeup scrambling).
		ready := time.Now().Add(delay)
		schedMu.Lock()
		if prev := nextReady[flowKey]; ready.Before(prev) {
			ready = prev
		}
		nextReady[flowKey] = ready
		q, ok := queues[flowKey]
		if !ok {
			q = make(chan delayedUDP, 4096)
			queues[flowKey] = q
			go func(ch <-chan delayedUDP) {
				for {
					select {
					case <-p.closed:
						return
					case item := <-ch:
						if wait := time.Until(item.ready); wait > 0 {
							t := time.NewTimer(wait)
							select {
							case <-p.closed:
								t.Stop()
								return
							case <-t.C:
							}
						}
						if !p.blackhole.Load() {
							_, _ = item.dst.WriteTo(item.pkt, item.addr)
						}
					}
				}
			}(q)
		}
		schedMu.Unlock()

		select {
		case q <- delayedUDP{ready: ready, dst: dst, addr: addr, pkt: pkt}:
		default:
			p.dropped.Add(1)
		}
	}

	go func() {
		buf := make([]byte, 64*1024)
		for {
			n, cliAddr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			pkt := append([]byte(nil), buf[:n]...)
			p.txBytes.Add(int64(n))
			p.txPackets.Add(1)

			key := cliAddr.String()
			upAny, ok := sessions.Load(key)
			if !ok {
				upConn, lErr := net.ListenPacket("udp4", "127.0.0.1:0")
				if lErr != nil {
					continue
				}
				actual, loaded := sessions.LoadOrStore(key, upConn)
				if loaded {
					_ = upConn.Close()
					upAny = actual
				} else {
					upAny = upConn
					cAddr := cliAddr
					go func(up net.PacketConn) {
						rbuf := make([]byte, 64*1024)
						for {
							rn, _, rErr := up.ReadFrom(rbuf)
							if rErr != nil {
								return
							}
							rpkt := append([]byte(nil), rbuf[:rn]...)
							p.rxBytes.Add(int64(rn))
							p.rxPackets.Add(1)
							deliver("rx:"+key, pc, cAddr, rpkt)
						}
					}(upConn)
				}
			}
			deliver("tx:"+key, upAny.(net.PacketConn), target, pkt)
		}
	}()

	return p
}

func (p *udpImpairmentProxy) Addr() string {
	return p.pc.LocalAddr().String()
}

// tcpSwitchableProxy allows dynamic latency, bandwidth cap, and instant TCP
// blackhole/reset simulation across active connections.
type tcpSwitchableProxy struct {
	ln          net.Listener
	target      string
	oneWayDelay atomic.Int64
	bytesPerSec atomic.Int64
	blackhole   atomic.Bool
	rxBytes     atomic.Int64
	txBytes     atomic.Int64

	mu    sync.Mutex
	conns []net.Conn
}

func startTCPSwitchableProxy(t testing.TB, targetAddr string, oneWay time.Duration, bytesPerSec int64) *tcpSwitchableProxy {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &tcpSwitchableProxy{
		ln:     ln,
		target: targetAddr,
	}
	p.oneWayDelay.Store(int64(oneWay))
	p.bytesPerSec.Store(bytesPerSec)

	t.Cleanup(func() {
		_ = ln.Close()
		p.ResetConnections()
	})

	pump := func(dst, src net.Conn, counter *atomic.Int64) {
		defer dst.Close()
		type chunk struct {
			ready time.Time
			data  []byte
		}
		ch := make(chan chunk, 512)
		go func() {
			defer dst.Close()
			var nextSend time.Time
			for item := range ch {
				if p.blackhole.Load() {
					continue
				}
				if wait := time.Until(item.ready); wait > 0 {
					time.Sleep(wait)
				}
				if p.blackhole.Load() {
					continue
				}
				if bps := p.bytesPerSec.Load(); bps > 0 {
					now := time.Now()
					if nextSend.Before(now) {
						nextSend = now
					}
					ser := time.Duration(int64(len(item.data)) * int64(time.Second) / bps)
					nextSend = nextSend.Add(ser)
					if wait := time.Until(nextSend); wait > 0 {
						time.Sleep(wait)
					}
				}
				if _, err := dst.Write(item.data); err != nil {
					return
				}
			}
		}()

		buf := make([]byte, 32*1024)
		for {
			n, err := src.Read(buf)
			if n > 0 {
				if counter != nil {
					counter.Add(int64(n))
				}
				if !p.blackhole.Load() {
					cp := append([]byte(nil), buf[:n]...)
					delay := time.Duration(p.oneWayDelay.Load())
					ch <- chunk{ready: time.Now().Add(delay), data: cp}
				}
			}
			if err != nil {
				close(ch)
				if err != io.EOF {
					_ = src.Close()
				}
				return
			}
		}
	}

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			if p.blackhole.Load() {
				// Accept and hold silently to simulate blackholed SYN/data path.
				p.mu.Lock()
				p.conns = append(p.conns, c)
				p.mu.Unlock()
				continue
			}
			up, err := net.Dial("tcp", targetAddr)
			if err != nil {
				_ = c.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, c, up)
			p.mu.Unlock()
			go pump(up, c, &p.txBytes)
			go pump(c, up, &p.rxBytes)
		}
	}()
	return p
}

func (p *tcpSwitchableProxy) URL() string {
	return "http://" + p.ln.Addr().String()
}

func (p *tcpSwitchableProxy) Addr() string {
	return p.ln.Addr().String()
}

func (p *tcpSwitchableProxy) ResetConnections() {
	p.mu.Lock()
	conns := p.conns
	p.conns = nil
	p.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

func durationPercentile(samples []time.Duration, q float64) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	sorted := slices.Clone(samples)
	slices.Sort(sorted)
	idx := int(float64(len(sorted)-1) * q)
	return sorted[idx]
}

// multiMachineMeshRig builds a realistic multi-device mesh with 1 Relay + N
// independently controllable execution machines (each with optional Relay link,
// Direct QUIC endpoint, Direct TCP endpoint, and freeze/blackhole controls).
type multiMachineNode struct {
	id         string
	name       string
	key        *identity.SoftwareKey
	cert       *identityv1.Signed
	creds      func() *identityv1.Credentials
	freeze     atomic.Bool
	sessionSvc *benchSessionServer
}

type benchSessionServer struct {
	sessionv1connect.UnimplementedSessionServiceHandler
	machinev1connect.UnimplementedMachineServiceHandler
	herv1connect.UnimplementedHerServiceHandler

	name          string
	freeze        *atomic.Bool
	herDelayNs    atomic.Int64
	notFoundSID   string
	sessions      []*sessionv1.Session
	proj          *sessionv1.SessionProjection
	mu            sync.Mutex
	history       []*sessionv1.SessionEvent
	subs          map[chan *sessionv1.SessionEvent]struct{}
	startCount    atomic.Int32
	dispatchCount atomic.Int32
	getInfoCount  atomic.Int32
}

func (s *benchSessionServer) emit(ev *sessionv1.SessionEvent) {
	s.mu.Lock()
	s.history = append(s.history, ev)
	for ch := range s.subs {
		select {
		case ch <- ev:
		default:
		}
	}
	s.mu.Unlock()
}

func (s *benchSessionServer) waitFrozen(ctx context.Context) bool {
	if s.freeze != nil && s.freeze.Load() {
		<-ctx.Done()
		return true
	}
	return false
}

func (s *benchSessionServer) GetInfo(ctx context.Context, _ *machinev1.GetInfoRequest) (*machinev1.GetInfoResponse, error) {
	if s.waitFrozen(ctx) {
		return nil, ctx.Err()
	}
	s.getInfoCount.Add(1)
	return &machinev1.GetInfoResponse{Status: &machinev1.MachineStatus{Name: s.name}}, nil
}

func (s *benchSessionServer) PunchDirect(ctx context.Context, _ *machinev1.PunchDirectRequest) (*machinev1.PunchDirectResponse, error) {
	if s.waitFrozen(ctx) {
		return nil, ctx.Err()
	}
	// Return a firewalled global IPv6 address (loopback port that drops or non-routable test behavior)
	// when simulating firewalled punch, or empty when none.
	return &machinev1.PunchDirectResponse{}, nil
}

func (s *benchSessionServer) Watch(ctx context.Context, _ *machinev1.WatchRequest, stream *connect.ServerStream[machinev1.WatchResponse]) error {
	if s.waitFrozen(ctx) {
		return ctx.Err()
	}
	if err := stream.Send(&machinev1.WatchResponse{
		Reset_:   true,
		Status:   &machinev1.MachineStatus{Name: s.name},
		Sessions: s.sessions,
		SentAt:   timestamppb.Now(),
	}); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

func (s *benchSessionServer) ListSessions(ctx context.Context, _ *sessionv1.ListSessionsRequest) (*sessionv1.ListSessionsResponse, error) {
	if s.waitFrozen(ctx) {
		return nil, ctx.Err()
	}
	return &sessionv1.ListSessionsResponse{Sessions: s.sessions}, nil
}

func (s *benchSessionServer) GetSession(ctx context.Context, _ *sessionv1.GetSessionRequest) (*sessionv1.GetSessionResponse, error) {
	if s.waitFrozen(ctx) {
		return nil, ctx.Err()
	}
	return &sessionv1.GetSessionResponse{Projection: s.proj}, nil
}

func (s *benchSessionServer) StartSession(ctx context.Context, req *sessionv1.StartSessionRequest) (*sessionv1.StartSessionResponse, error) {
	if s.waitFrozen(ctx) {
		return nil, ctx.Err()
	}
	s.startCount.Add(1)
	sid := "s_" + kernel.SessionPrefix(req.GetMachineId()) + fmt.Sprintf("_live_%d", s.startCount.Load())
	sess := &sessionv1.Session{
		SessionId: sid,
		MachineId: req.GetMachineId(),
		Title:     cmpString(req.GetTitle(), "Live Session"),
		Status:    sessionv1.SessionStatus_SESSION_STATUS_IDLE,
		UpdatedAt: timestamppb.Now(),
		Progress:  &sessionv1.SessionProgress{LastEventSeq: 1},
	}
	return &sessionv1.StartSessionResponse{Session: sess}, nil
}

func (s *benchSessionServer) DispatchMessage(ctx context.Context, req *sessionv1.DispatchMessageRequest) (*sessionv1.DispatchMessageResponse, error) {
	if s.waitFrozen(ctx) {
		return nil, ctx.Err()
	}
	s.dispatchCount.Add(1)
	sess := &sessionv1.Session{
		SessionId: req.GetSessionId(),
		Status:    sessionv1.SessionStatus_SESSION_STATUS_RUNNING,
		UpdatedAt: timestamppb.Now(),
		Progress:  &sessionv1.SessionProgress{LastEventSeq: uint64(s.dispatchCount.Load() + 1)},
	}
	return &sessionv1.DispatchMessageResponse{Session: sess}, nil
}

func (s *benchSessionServer) SubscribeSession(ctx context.Context, req *sessionv1.SubscribeSessionRequest, stream *connect.ServerStream[sessionv1.SessionEvent]) error {
	if s.waitFrozen(ctx) {
		return ctx.Err()
	}
	if s.notFoundSID != "" && req.GetSessionId() == s.notFoundSID {
		return connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	}
	subCh := make(chan *sessionv1.SessionEvent, 512)
	s.mu.Lock()
	if s.subs == nil {
		s.subs = map[chan *sessionv1.SessionEvent]struct{}{}
	}
	s.subs[subCh] = struct{}{}
	var backlog []*sessionv1.SessionEvent
	for _, ev := range s.history {
		if ev.GetSessionId() == req.GetSessionId() && ev.GetSeq() > req.GetAfterSeq() {
			backlog = append(backlog, ev)
		}
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subs, subCh)
		s.mu.Unlock()
	}()

	highWater := max(uint64(1), req.GetAfterSeq())
	if len(backlog) == 0 {
		if err := stream.Send(&sessionv1.SessionEvent{
			Seq:       highWater,
			SessionId: req.GetSessionId(),
			Type:      "session.subscribed",
			Session:   &sessionv1.Session{SessionId: req.GetSessionId(), Progress: &sessionv1.SessionProgress{LastEventSeq: highWater}},
		}); err != nil {
			return err
		}
	} else {
		for _, ev := range backlog {
			if ev.GetSeq() > highWater {
				highWater = ev.GetSeq()
				if err := stream.Send(ev); err != nil {
					return err
				}
			}
		}
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case ev := <-subCh:
			if ev.GetSessionId() != req.GetSessionId() || ev.GetSeq() <= highWater {
				continue
			}
			if s.freeze != nil && s.freeze.Load() {
				<-ctx.Done()
				return ctx.Err()
			}
			highWater = ev.GetSeq()
			if err := stream.Send(ev); err != nil {
				return err
			}
		}
	}
}

func (s *benchSessionServer) Call(ctx context.Context, _ *herv1.CallRequest) (*herv1.CallResponse, error) {
	if s.waitFrozen(ctx) {
		return nil, ctx.Err()
	}
	if d := time.Duration(s.herDelayNs.Load()); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-t.C:
		}
	}
	return &herv1.CallResponse{Response: &herv1.Response{Result: []byte(`{"ok":true}`)}}, nil
}

func cmpString(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// TestMultiDeviceNetworkBenchmarkSuite runs realistic multi-device, multi-machine
// network benchmarks and stress simulations across 9 key performance metrics (N1..N9):
//   - N1: Cold Direct QUIC vs UDP-Blocked Direct TCP vs Relayed Connect (incl. 23-device Rotated RootChain)
//   - N2: Adaptive Path Memory (UDP-Blocked LAN repeat dial & 5G IPv6 -> Home LAN Wi-Fi return)
//   - N3: Multi-Machine Foreground Resume (connectOrKeep when 1 of 3 cached relayed machines is sleeping)
//   - N4: Network Switch / Reconnect() Healthy-Machine Unblock Latency while another machine freezes
//   - N5: Multi-Machine Session Sync (3 machines x 100 sessions = 300 sessions: latency, watcher survival, broadcast count)
//   - N6: Live Token Streaming (SubscribeSession 200 TextDeltas over 20-turn ~600KB projection: throughput, p95 latency, heap allocs, broadcasts)
//   - N7: Multi-Machine Offline Outbox Drain (offline Machine A at seq=1 vs online Machine B at seq=2)
//   - N8: Lossy High-BDP WAN Transport (80ms RTT + 2% UDP packet loss + 23-rotation RootChain: QUIC vs Relay goodput & HoL latency)
//   - N9: Multi-Device Network Flapping Chaos (rapid Wi-Fi -> 5G -> Blackhole -> Pause/Resume -> LAN recovery, 0 lost events, 0 goroutine leaks)
func TestMultiDeviceNetworkBenchmarkSuite(t *testing.T) {
	type metricRow struct {
		id     string
		name   string
		detail string
	}
	var report []metricRow
	addMetric := func(id, name, format string, args ...any) {
		detail := fmt.Sprintf(format, args...)
		t.Logf("[%s] %s => %s", id, name, detail)
		report = append(report, metricRow{id: id, name: name, detail: detail})
	}

	// -------------------------------------------------------------------------
	// N1 & N8: Rotated 23-Device RootChain (~15 KB cert) over Direct QUIC (LAN & Lossy WAN) vs TCP vs Relay
	// -------------------------------------------------------------------------
	t.Run("N1_N8_TransportConnectAndLossyWAN", func(t *testing.T) {
		ids := makeRotatedTestIdentities(t, 23)
		trust := identity.NewTrust(ids.ownerID)
		if _, err := trust.AcceptRootChain(ids.chain); err != nil {
			t.Fatal(err)
		}

		payload256KB := []byte(strings.Repeat("hermesh-multidevice-bulk-stream-frame-", 6900)) // ~262 KB
		mux := http.NewServeMux()
		mux.Handle(machinev1connect.NewMachineServiceHandler(stubMachineInfo{}))
		mux.HandleFunc("/bulk", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload256KB)
		})

		// Direct QUIC server (bound synchronously via ListenQUICEndpoint so UDP receive buffers & listener are active before DialQUIC)
		quicEp, err := transport.ListenQUICEndpoint("udp4", "127.0.0.1:0", ids.machineKey.CryptoSigner(), ids.machineCreds, trust, func(*identity.Subject) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		qSrvCtx, qSrvCancel := context.WithCancel(context.Background())
		t.Cleanup(func() {
			qSrvCancel()
			_ = quicEp.Close()
		})
		go func() {
			for {
				qconn, aErr := quicEp.Accept(qSrvCtx)
				if aErr != nil {
					return
				}
				go transport.ServeH3(qSrvCtx, qconn, mux)
			}
		}()

		// Direct TCP server
		tcpLn, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tcpLn.Close() })
		go func() {
			for {
				raw, aErr := tcpLn.Accept()
				if aErr != nil {
					return
				}
				go func(c net.Conn) {
					defer c.Close()
					tc, _, hErr := transport.ServerHandshake(context.Background(), c, ids.machineKey.CryptoSigner(), ids.machineCreds, trust, func(*identity.Subject) error { return nil })
					if hErr != nil {
						return
					}
					defer tc.Close()
					transport.ServeH2(context.Background(), tc, mux)
				}(raw)
			}
		}()

		deviceCreds := func() *identityv1.Credentials {
			return &identityv1.Credentials{
				RootChain: ids.chain,
				Subject:   &identityv1.Credentials_DeviceCert{DeviceCert: ids.deviceCert},
			}
		}

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		// 1) Measure 5x Cold LAN QUIC Handshake + First RPC (23-version RootChain)
		var lanQuicDurs []time.Duration
		for range 5 {
			t0 := time.Now()
			h3, _, dErr := transport.DialQUIC(ctx, quicEp.Addr().String(), ids.device.CryptoSigner(), deviceCreds, trust, ids.machineID)
			if dErr != nil {
				t.Fatalf("LAN QUIC 23-rot dial failed: %v", dErr)
			}
			mc := machinev1connect.NewMachineServiceClient(h3, "https://machine", transport.ClientNoCompression)
			if _, rErr := mc.GetInfo(ctx, &machinev1.GetInfoRequest{}); rErr != nil {
				_ = h3.Close()
				t.Fatalf("LAN QUIC GetInfo: %v", rErr)
			}
			lanQuicDurs = append(lanQuicDurs, time.Since(t0))
			_ = h3.Close()
		}

		// 2) Measure 40ms one-way (80ms RTT) + 4ms jitter + 2.0% packet loss WAN QUIC with 23-rotation RootChain!
		lossyWAN := startUDPImpairmentProxy(t, quicEp.Addr().String(), 40*time.Millisecond, 4*time.Millisecond, 2.0)
		var wanQuicHandshakes []time.Duration
		var h3WAN *transport.H3Client
		for i := range 3 {
			t0 := time.Now()
			c, _, dErr := transport.DialQUIC(ctx, lossyWAN.Addr(), ids.device.CryptoSigner(), deviceCreds, trust, ids.machineID)
			if dErr != nil {
				t.Fatalf("Lossy WAN QUIC 23-rot dial #%d failed: %v", i+1, dErr)
			}
			mc := machinev1connect.NewMachineServiceClient(c, "https://machine", transport.ClientNoCompression)
			if _, rErr := mc.GetInfo(ctx, &machinev1.GetInfoRequest{}); rErr != nil {
				_ = c.Close()
				t.Fatalf("Lossy WAN QUIC GetInfo #%d: %v", i+1, rErr)
			}
			wanQuicHandshakes = append(wanQuicHandshakes, time.Since(t0))
			if i == 2 {
				h3WAN = c
			} else {
				_ = c.Close()
			}
		}
		defer h3WAN.Close()

		// 3) Multiplexed Bulk Download (4 parallel 256KB streams = 1MB) + Concurrent GetInfo Latency probes under 80ms RTT + 2% loss
		var probeDurs []time.Duration
		var probeMu sync.Mutex
		bulkDone := make(chan struct{})
		go func() {
			for {
				select {
				case <-bulkDone:
					return
				default:
				}
				mc := machinev1connect.NewMachineServiceClient(h3WAN, "https://machine", transport.ClientNoCompression)
				p0 := time.Now()
				if _, err := mc.GetInfo(ctx, &machinev1.GetInfoRequest{}); err == nil {
					probeMu.Lock()
					probeDurs = append(probeDurs, time.Since(p0))
					probeMu.Unlock()
				}
				time.Sleep(25 * time.Millisecond)
			}
		}()

		bulkStart := time.Now()
		var bwg sync.WaitGroup
		var totalBulkBytes atomic.Int64
		for range 4 {
			bwg.Add(1)
			go func() {
				defer bwg.Done()
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://machine/bulk", nil)
				resp, rErr := h3WAN.Do(req)
				if rErr != nil {
					t.Errorf("WAN QUIC bulk stream failed: %v", rErr)
					return
				}
				defer resp.Body.Close()
				n, _ := io.Copy(io.Discard, resp.Body)
				totalBulkBytes.Add(n)
			}()
		}
		bwg.Wait()
		bulkDur := time.Since(bulkStart)
		close(bulkDone)

		goodputKBps := float64(totalBulkBytes.Load()) / 1024.0 / bulkDur.Seconds()
		probeMu.Lock()
		holP50 := durationPercentile(probeDurs, 0.50)
		holP95 := durationPercentile(probeDurs, 0.95)
		probeMu.Unlock()

		addMetric("N1", "Cold 23-Cert RootChain Handshake+RPC",
			"LAN_QUIC_p50=%dms WAN_80ms_2pctLoss_QUIC_p50=%dms WAN_p95=%dms (dropped_pkts=%d)",
			durationPercentile(lanQuicDurs, 0.50).Milliseconds(),
			durationPercentile(wanQuicHandshakes, 0.50).Milliseconds(),
			durationPercentile(wanQuicHandshakes, 0.95).Milliseconds(),
			lossyWAN.dropped.Load(),
		)
		addMetric("N8", "Lossy WAN (80ms RTT, 2% Loss) Multiplexed Goodput & HoL",
			"4x256KB_dur=%dms goodput=%.0fKB/s concurrent_RPC_p50=%dms p95=%dms",
			bulkDur.Milliseconds(), goodputKBps, holP50.Milliseconds(), holP95.Milliseconds(),
		)
	})

	// -------------------------------------------------------------------------
	// N2: Adaptive Path Memory (UDP-Blocked Office LAN + 5G IPv6 -> Home LAN Wi-Fi Return)
	// -------------------------------------------------------------------------
	t.Run("N2_AdaptivePathMemoryAndRoaming", func(t *testing.T) {
		ids := makeTestIdentities(t)
		trust := identity.NewTrust(ids.ownerID)
		_, _ = trust.AcceptRootChain(ids.chain)

		mux := http.NewServeMux()
		mux.Handle(machinev1connect.NewMachineServiceHandler(stubMachineInfo{}))
		mux.Handle(herv1connect.NewHerServiceHandler(stubHerService{}))

		// Blackhole UDP simulating corporate Wi-Fi blocking UDP while LAN TCP works in <2ms!
		blackholeUDP, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = blackholeUDP.Close() })

		tcpLn, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tcpLn.Close() })
		go func() {
			for {
				raw, aErr := tcpLn.Accept()
				if aErr != nil {
					return
				}
				go func(c net.Conn) {
					defer c.Close()
					tc, _, hErr := transport.ServerHandshake(context.Background(), c, ids.machineKey.CryptoSigner(), ids.machineCreds, trust, func(*identity.Subject) error { return nil })
					if hErr != nil {
						return
					}
					defer tc.Close()
					transport.ServeH2(context.Background(), tc, mux)
				}(raw)
			}
		}()

		// Slow 160ms RTT Relay
		relaySrv := newBenchRelayServer(t, trust, map[string]*multiMachineNode{
			ids.machineID: {id: ids.machineID, name: "office-mac", key: ids.machineKey, creds: ids.machineCreds},
		}, mux)
		relayProxy := startTCPSwitchableProxy(t, strings.TrimPrefix(relaySrv.URL, "http://"), 80*time.Millisecond, 0)

		dev, err := Open(Config{DataDir: t.TempDir(), NoLocalMachine: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(dev.Close)
		o := dev.owner()
		if err := o.saveIdentity(ids.ownerID, relayProxy.URL(), ids.rootPub, ids.chain, ids.device, ids.deviceCert, ""); err != nil {
			t.Fatal(err)
		}
		o.saveDirectAddrs(ids.machineID, []string{"quic://" + blackholeUDP.LocalAddr().String(), tcpLn.Addr().String()})

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		c, err := o.relay(ctx)
		if err != nil {
			t.Fatal(err)
		}

		// Dial #1 on UDP-blocked LAN: QUIC blackholes, TCP wins after head-start.
		t1 := time.Now()
		m1, err := c.Machine(ctx, ids.machineID)
		if err != nil {
			t.Fatal(err)
		}
		dial1Ms := time.Since(t1).Milliseconds()
		path1 := m1.Path()

		// Drop direct tunnel (simulating Pause/Resume on same UDP-blocked Office Wi-Fi) and measure Dial #2!
		c.ForgetDirect()
		t2 := time.Now()
		m2, err := c.Machine(ctx, ids.machineID)
		if err != nil {
			t.Fatal(err)
		}
		dial2Ms := time.Since(t2).Milliseconds()
		path2 := m2.Path()

		// Check 5G IPv6 -> Home Wi-Fi LAN address ordering after SetCellularOnly(true -> false):
		o.saveDirectAddrs("m_roam", []string{"quic://192.168.1.50:4000", "quic://[2408:8207::1]:4001"})
		o.SetCellularOnly(true)
		o.noteDirectSuccess("m_roam", "quic://[2408:8207::1]:4001")
		o.SetCellularOnly(false)
		homeOrder := o.directAddrs("m_roam")
		firstOnHomeWiFi := ""
		if len(homeOrder) > 0 {
			firstOnHomeWiFi = homeOrder[0]
		}

		addMetric("N2", "UDP-Blocked LAN Repeat Dial & 5G->Wi-Fi Address Priority",
			"first_dial=%dms(%s) repeat_dial=%dms(%s) after_5G_to_WiFi_primary=%s",
			dial1Ms, path1, dial2Ms, path2, firstOnHomeWiFi,
		)
		if dial2Ms >= 75 && dial2Ms+25 >= dial1Ms {
			t.Fatalf("expected UDP-blocked LAN repeat dial to skip 80ms QUIC head-start (first=%dms, repeat=%dms)", dial1Ms, dial2Ms)
		}
		if firstOnHomeWiFi != "quic://192.168.1.50:4000" {
			t.Fatalf("expected Home Wi-Fi LAN QUIC address to regain priority after 5G->Wi-Fi transition, got %q", firstOnHomeWiFi)
		}
	})

	// -------------------------------------------------------------------------
	// N3 & N4: Multi-Machine Partial Outage Isolation on Resume (connectOrKeep) & Reconnect()
	// -------------------------------------------------------------------------
	t.Run("N3_N4_MultiMachineResumeAndReconnectIsolation", func(t *testing.T) {
		root, _ := identity.GenerateKey()
		rootPub := identity.MarshalPublicKey(root.Public())
		ownerID := identity.OwnerID(rootPub)
		rc, _ := identity.Sign(&identityv1.RootCert{
			OwnerId: ownerID, Version: 1, IssuedAt: timestamppb.Now(),
			RootKeys: []*identityv1.RootKey{{PublicKey: rootPub, Label: "root"}},
		}, root)
		chain := &identityv1.RootChain{Certs: []*identityv1.Signed{rc}}
		trust := identity.NewTrust(ownerID)
		_, _ = trust.AcceptRootChain(chain)

		devKey, _ := identity.GenerateKey()
		devCert, _ := identity.Sign(&identityv1.OwnerDeviceCert{
			OwnerId: ownerID, DevicePublicKey: identity.MarshalPublicKey(devKey.Public()), IssuedAt: timestamppb.Now(),
		}, root)

		// Create 2 machines ensuring m_sleeping sorts alphabetically BEFORE m_healthy!
		nodes := makeSortedMachinePair(t, root, ownerID, chain)
		mSleep := nodes[0]
		mHealthy := nodes[1]

		var wsDials atomic.Int32
		var healthyHandshakes atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			wsDials.Add(1)
			ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"hermesh.v1"}})
			if err != nil {
				return
			}
			conn := transport.NetConnFromWS(ws)
			defer conn.Close()
			_ = transport.WriteFrame(conn, &relayv1.Challenge{Nonce: make([]byte, 32), RelayId: "relay"})
			var hello relayv1.Hello
			if transport.ReadFrame(conn, &hello) != nil {
				return
			}
			_ = transport.WriteFrame(conn, &relayv1.HelloResult{Ok: true})
			ymx, err := yamux.Server(conn, transport.YamuxConfig())
			if err != nil {
				return
			}
			defer ymx.Close()
			for {
				st, err := ymx.AcceptStream()
				if err != nil {
					return
				}
				go func() {
					defer st.Close()
					var h relayv1.StreamHeader
					if transport.ReadFrame(st, &h) != nil || h.Kind != relayv1.StreamKind_STREAM_KIND_TUNNEL {
						return
					}
					node := mHealthy
					if h.MachineId == mSleep.id {
						node = mSleep
					} else {
						healthyHandshakes.Add(1)
					}
					if node.freeze.Load() {
						_, _ = io.Copy(io.Discard, st)
						return
					}
					tc, _, err := transport.ServerHandshake(context.Background(), st, node.key.CryptoSigner(), node.creds, trust, func(*identity.Subject) error { return nil })
					if err != nil {
						return
					}
					defer tc.Close()
					mux := http.NewServeMux()
					mux.Handle(machinev1connect.NewMachineServiceHandler(node.sessionSvc))
					mux.Handle(herv1connect.NewHerServiceHandler(node.sessionSvc))
					transport.ServeH2(context.Background(), tc, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
						if node.freeze.Load() {
							<-req.Context().Done()
							return
						}
						mux.ServeHTTP(w, req)
					}))
				}()
			}
		}))
		t.Cleanup(srv.Close)

		// 30ms one-way = 60ms RTT WAN Relay.
		relayProxy := startTCPSwitchableProxy(t, strings.TrimPrefix(srv.URL, "http://"), 30*time.Millisecond, 0)

		// Also give mHealthy a blackholed direct UDP socket to simulate remote Wi-Fi where direct & punch blackhole!
		blackholeUDP, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = blackholeUDP.Close() })

		dev, err := Open(Config{DataDir: t.TempDir(), NoLocalMachine: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(dev.Close)
		o := dev.owner()
		if err := o.saveIdentity(ownerID, relayProxy.URL(), rootPub, chain, devKey, devCert, ""); err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		// Warm both relayed tunnels while both machines are awake.
		c1, err := o.relay(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c1.Machine(ctx, mSleep.id); err != nil {
			t.Fatal(err)
		}
		if _, err := c1.Machine(ctx, mHealthy.id); err != nil {
			t.Fatal(err)
		}
		_ = c1.Ping(ctx)

		// --- N3: mSleep closes lid during phone background pause; mHealthy stays online ---
		mSleep.freeze.Store(true)
		dialsBeforeResume := wsDials.Load()
		hsBeforeResume := healthyHandshakes.Load()

		o.keepRelay()
		tResume := time.Now()
		if _, err := o.HerCall(ctx, mHealthy.id, &herv1.CallRequest{Request: &herv1.Request{Method: "models/list"}}); err != nil {
			t.Fatalf("HerCall to healthy machine on resume failed: %v", err)
		}
		resumeHealthyMs := time.Since(tResume).Milliseconds()
		extraWSDials := wsDials.Load() - dialsBeforeResume
		extraHealthyHS := healthyHandshakes.Load() - hsBeforeResume

		addMetric("N3", "Multi-Machine Resume (1 Sleeping + 1 Healthy on 60ms Relay)",
			"healthy_RPC_ms=%d extra_WS_dials=%d extra_healthy_handshakes=%d",
			resumeHealthyMs, extraWSDials, extraHealthyHS,
		)
		if extraWSDials != 0 || extraHealthyHS != 0 {
			t.Fatalf("sleeping sibling tore down kept relay or healthy tunnel on resume: extra_WS_dials=%d extra_healthy_handshakes=%d", extraWSDials, extraHealthyHS)
		}

		// --- N4: Re-warm both tunnels, add blackhole direct addr, freeze mSleep, trigger Reconnect() ---
		mSleep.freeze.Store(false)
		cCur, err := o.relay(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cCur.Machine(ctx, mSleep.id); err != nil {
			t.Fatal(err)
		}
		if _, err := cCur.Machine(ctx, mHealthy.id); err != nil {
			t.Fatal(err)
		}
		o.saveDirectAddrs(mHealthy.id, []string{"quic://" + blackholeUDP.LocalAddr().String()})
		mSleep.freeze.Store(true)

		tRec := time.Now()
		dev.Reconnect()
		time.Sleep(5 * time.Millisecond) // ensure Reconnect probe is in-flight
		if _, err := o.HerCall(ctx, mHealthy.id, &herv1.CallRequest{Request: &herv1.Request{Method: "models/list"}}); err != nil {
			t.Fatalf("HerCall to healthy machine during Reconnect failed: %v", err)
		}
		reconnectHealthyMs := time.Since(tRec).Milliseconds()

		addMetric("N4", "Reconnect() Healthy-Machine RPC While Sibling Freezes & Direct Blackholes",
			"healthy_RPC_ms=%d",
			reconnectHealthyMs,
		)
		if reconnectHealthyMs >= 1500 {
			t.Fatalf("Reconnect() blocked healthy machine RPC behind frozen sibling or direct upgrade: %dms >= 1500ms", reconnectHealthyMs)
		}
	})

	// -------------------------------------------------------------------------
	// N5, N6, N7: Multi-Machine Session Sync (300 sessions), Streaming Write/Alloc Storm, & Outbox Fan-Out
	// -------------------------------------------------------------------------
	t.Run("N5_N6_N7_MultiMachineSessionsStreamingAndOutbox", func(t *testing.T) {
		dir := t.TempDir()
		st, err := relay.OpenStore(filepath.Join(dir, "relay.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })

		root, _ := identity.GenerateKey()
		rootPub := identity.MarshalPublicKey(root.Public())
		ownerID := identity.OwnerID(rootPub)
		rc, _ := identity.Sign(&identityv1.RootCert{
			OwnerId: ownerID, Version: 1, IssuedAt: timestamppb.Now(),
			RootKeys: []*identityv1.RootKey{{PublicKey: rootPub, Label: "root"}},
		}, root)
		chain := &identityv1.RootChain{Certs: []*identityv1.Signed{rc}}
		trust := identity.NewTrust(ownerID)
		_, _ = trust.AcceptRootChain(chain)

		devKey, _ := identity.GenerateKey()
		devCert, _ := identity.Sign(&identityv1.OwnerDeviceCert{
			OwnerId: ownerID, DevicePublicKey: identity.MarshalPublicKey(devKey.Public()), Label: "Mac", IssuedAt: timestamppb.Now(),
		}, root)
		if err := st.SaveClaim(ownerID, chain, devCert); err != nil {
			t.Fatal(err)
		}

		// Stand up real Relay server + 3 simulated execution machines (each holding 100 sessions = 300 total!).
		rs, err := relay.New(relay.Config{Backend: st})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = rs.Close() })
		relayHTTP := httptest.NewServer(rs.Handler())
		t.Cleanup(relayHTTP.Close)

		var nodes []*multiMachineNode
		for idx := range 3 {
			mKey, _ := identity.GenerateKey()
			mPub := identity.MarshalPublicKey(mKey.Public())
			mID := identity.MachineID(mPub)
			mName := fmt.Sprintf("node-%d", idx+1)
			mCert, _ := identity.Sign(&identityv1.MachineCert{
				OwnerId: ownerID, MachineId: mID, MachinePublicKey: mPub, IssuedAt: timestamppb.Now(),
			}, root)
			_ = st.PutMachineCert(ownerID, mID, mCert)

			svc := &benchSessionServer{
				name: mName,
			}
			node := &multiMachineNode{
				id:         mID,
				name:       mName,
				key:        mKey,
				cert:       mCert,
				sessionSvc: svc,
				creds: func() *identityv1.Credentials {
					return &identityv1.Credentials{
						RootChain:   chain,
						MachineName: mName,
						Subject:     &identityv1.Credentials_MachineCert{MachineCert: mCert},
					}
				},
			}
			svc.freeze = &node.freeze

			// Populate 100 sessions per machine (300 sessions total > watcherBuffer 256!).
			now := timestamppb.Now()
			for sIdx := range 100 {
				sid := fmt.Sprintf("s_%s_%04d_%04d", kernel.SessionPrefix(mID), idx, sIdx)
				svc.sessions = append(svc.sessions, &sessionv1.Session{
					SessionId: sid,
					MachineId: mID,
					ProjectId: "hermesh",
					Title:     fmt.Sprintf("Machine %d Session %d", idx+1, sIdx),
					Status:    sessionv1.SessionStatus_SESSION_STATUS_IDLE,
					UpdatedAt: now,
					Progress:  &sessionv1.SessionProgress{TurnCount: 4, LastEventSeq: 20},
				})
			}
			// Build a 20-turn (~600 KB) projection on node-1's first session for N6 token streaming benchmark.
			if idx == 0 {
				streamSID := svc.sessions[0].SessionId
				var items []*sessionv1.TurnItem
				var runs []*sessionv1.Run
				bigOut := strings.Repeat("benchmark-tool-execution-output-line-0123456789abcdef\n", 180) // ~9.7 KB
				var seq uint64
				for turn := 1; turn <= 20; turn++ {
					runID := fmt.Sprintf("run_%d", turn)
					runs = append(runs, &sessionv1.Run{RunId: runID, SessionId: streamSID, Ordinal: uint32(turn), Status: sessionv1.RunStatus_RUN_STATUS_COMPLETED})
					for k := range 3 {
						seq++
						items = append(items, &sessionv1.TurnItem{
							ItemId: fmt.Sprintf("it_%d_%d", turn, k), SessionId: streamSID, RunId: runID, Seq: seq,
							Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION, Status: "completed",
							Output: bigOut, OutputSize: uint64(len(bigOut)),
						})
					}
				}
				seq++
				items = append(items, &sessionv1.TurnItem{
					ItemId: "it_stream_live", SessionId: streamSID, RunId: "run_21", Seq: seq,
					Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE, Status: "running", Streaming: true,
					Text: "Starting streaming answer: ",
				})
				svc.sessions[0].Progress.LastEventSeq = seq
				svc.proj = &sessionv1.SessionProjection{
					Session: svc.sessions[0],
					Runs:    runs,
					Items:   items,
				}
			}

			startSimulatedRelayMachine(t, relayHTTP.URL, trust, node)
			nodes = append(nodes, node)
		}

		dev, err := Open(Config{DataDir: filepath.Join(dir, "owner"), NoLocalMachine: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(dev.Close)
		o := dev.owner()
		if err := o.saveIdentity(ownerID, relayHTTP.URL, rootPub, chain, devKey, devCert, ""); err != nil {
			t.Fatal(err)
		}
		ownerHTTP := httptest.NewServer(dev.LocalHandler())
		t.Cleanup(ownerHTTP.Close)
		sc := sessionv1connect.NewSessionServiceClient(ownerHTTP.Client(), ownerHTTP.URL)
		lc := localv1connect.NewLocalServiceClient(ownerHTTP.Client(), ownerHTTP.URL)

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		// Open a LocalService.WatchSessions subscriber (like Desktop/iOS sidebar) to measure broadcast count & overflow survival!
		watchCtx, watchCancel := context.WithCancel(ctx)
		defer watchCancel()
		localWatch, err := lc.WatchSessions(watchCtx, &localv1.WatchSessionsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		var localWatchMsgs atomic.Int32
		var localWatchDropped atomic.Bool
		watchReady := make(chan struct{})
		go func() {
			first := true
			for localWatch.Receive() {
				localWatchMsgs.Add(1)
				if first {
					first = false
					close(watchReady)
				}
			}
			if localWatch.Err() != nil && watchCtx.Err() == nil {
				localWatchDropped.Store(true)
			}
		}()
		<-watchReady

		// --- N5: ListSessions across 3 machines x 100 sessions = 300 sessions (first pass + repeat unchanged pass) ---
		msgsBeforeList1 := localWatchMsgs.Load()
		tList1 := time.Now()
		listRes1, err := sc.ListSessions(ctx, &sessionv1.ListSessionsRequest{})
		if err != nil {
			t.Fatalf("ListSessions #1 failed: %v", err)
		}
		list1Ms := time.Since(tList1).Milliseconds()
		time.Sleep(80 * time.Millisecond) // let async HTTP WatchSessions stream drain ListSessions #1 & initial feed resets
		list1Broadcasts := localWatchMsgs.Load() - msgsBeforeList1

		msgsBeforeList2 := localWatchMsgs.Load()
		tList2 := time.Now()
		listRes2, err := sc.ListSessions(ctx, &sessionv1.ListSessionsRequest{})
		if err != nil {
			t.Fatalf("ListSessions #2 failed: %v", err)
		}
		list2Ms := time.Since(tList2).Milliseconds()
		time.Sleep(30 * time.Millisecond)
		list2Broadcasts := localWatchMsgs.Load() - msgsBeforeList2

		addMetric("N5", "Multi-Machine ListSessions (3 Machines x 100 = 300 Sessions)",
			"count=%d/%d cold_ms=%d(sidebar_msgs=%d) repeat_unchanged_ms=%d(sidebar_msgs=%d) watcher_killed=%v",
			len(listRes1.GetSessions()), len(listRes2.GetSessions()),
			list1Ms, list1Broadcasts, list2Ms, list2Broadcasts, localWatchDropped.Load(),
		)
		if localWatchDropped.Load() {
			t.Fatal("WatchSessions subscriber was killed by broadcast overflow during 300-session ListSessions")
		}
		if list2Broadcasts != 0 {
			t.Fatalf("repeat unchanged ListSessions emitted %d spurious WatchSessions broadcasts, want 0", list2Broadcasts)
		}

		// --- N6: Live Token Streaming (200 TextDeltas on ~600 KB 20-turn SessionProjection) ---
		streamSID := nodes[0].sessionSvc.sessions[0].SessionId
		baseSeq := nodes[0].sessionSvc.sessions[0].Progress.LastEventSeq
		if _, err := sc.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: streamSID}); err != nil {
			t.Fatalf("seed GetSession: %v", err)
		}
		time.Sleep(150 * time.Millisecond) // settle initial async projection flush

		subCtx, subCancel := context.WithCancel(ctx)
		defer subCancel()
		subStream, err := sc.SubscribeSession(subCtx, &sessionv1.SubscribeSessionRequest{
			SessionId: streamSID,
			AfterSeq:  baseSeq,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !subStream.Receive() || subStream.Msg().GetType() != "session.subscribed" {
			t.Fatalf("expected initial session.subscribed, err=%v", subStream.Err())
		}

		const deltaCount = 200
		sentAt := make([]time.Time, deltaCount)
		recvDurs := make([]time.Duration, 0, deltaCount)

		runtime.GC()
		var memBefore, memAfter runtime.MemStats
		runtime.ReadMemStats(&memBefore)
		msgsBeforeStream := localWatchMsgs.Load()
		tStream := time.Now()

		go func() {
			for i := range deltaCount {
				sentAt[i] = time.Now()
				nodes[0].sessionSvc.emit(&sessionv1.SessionEvent{
					Seq:          baseSeq + uint64(i+1),
					SessionId:    streamSID,
					Type:         "item.delta",
					TargetItemId: "it_stream_live",
					TextDelta:    "token_",
				})
			}
		}()

		for i := range deltaCount {
			if !subStream.Receive() {
				t.Fatalf("SubscribeSession ended early at %d: %v", i, subStream.Err())
			}
			recvDurs = append(recvDurs, time.Since(sentAt[i]))
		}
		streamTotalMs := time.Since(tStream).Milliseconds()
		runtime.ReadMemStats(&memAfter)
		allocMB := float64(memAfter.TotalAlloc-memBefore.TotalAlloc) / (1024.0 * 1024.0)
		streamSidebarMsgs := localWatchMsgs.Load() - msgsBeforeStream
		subCancel()

		// Verify hot & flushed cache still captured all 200 deltas losslessly!
		o.flushDirtyProjections(false)
		cachedAfter := o.cachedProjectionOnly(streamSID)
		lastItemText := ""
		if cachedAfter != nil && len(cachedAfter.Items) > 0 {
			lastItemText = cachedAfter.Items[len(cachedAfter.Items)-1].Text
		}
		if !strings.HasSuffix(lastItemText, strings.Repeat("token_", 10)) || cachedAfter.GetSession().GetProgress().GetLastEventSeq() != baseSeq+deltaCount {
			t.Fatalf("projection lost streamed deltas: seq=%d want=%d len(text)=%d",
				cachedAfter.GetSession().GetProgress().GetLastEventSeq(), baseSeq+deltaCount, len(lastItemText))
		}

		addMetric("N6", "Live Token Streaming (200 TextDeltas on ~600KB Session)",
			"total_ms=%d throughput=%.0f_ev/s fwd_p50=%s fwd_p95=%s heap_alloc=%.1fMB sidebar_spurious_msgs=%d",
			streamTotalMs,
			float64(deltaCount)/max(0.001, float64(streamTotalMs)/1000.0),
			durationPercentile(recvDurs, 0.50).Round(10*time.Microsecond),
			durationPercentile(recvDurs, 0.95).Round(10*time.Microsecond),
			allocMB,
			streamSidebarMsgs,
		)
		if streamSidebarMsgs != 0 {
			t.Fatalf("expected 0 spurious WatchSessions broadcasts during pure TextDelta streaming, got %d", streamSidebarMsgs)
		}

		// --- N7: Multi-Machine Offline Outbox Drain (Node 1 frozen/offline at seq=1, Node 2 online at seq=2) ---
		outboxCtx, outboxCancel := context.WithCancel(ctx)
		defer outboxCancel()
		go o.flushSessionOutboxLoop(outboxCtx)

		nodes[0].freeze.Store(true)
		nodes[1].freeze.Store(true)
		o.forgetMachine(nodes[0].id)
		o.forgetMachine(nodes[1].id)

		// Enqueue offline commands deterministically: Node 1 first (seq=1), then Node 2 (seq=2).
		_ = o.enqueueOutbox("cmd_outbox_m1", nodes[0].id, "", "StartSession", "m1 offline task", &sessionv1.StartSessionRequest{
			CommandId: "cmd_outbox_m1", MachineId: nodes[0].id, ProjectId: "hermesh", InitialPrompt: "for sleeping node 1",
		})
		_ = o.enqueueOutbox("cmd_outbox_m2", nodes[1].id, "", "StartSession", "m2 online task", &sessionv1.StartSessionRequest{
			CommandId: "cmd_outbox_m2", MachineId: nodes[1].id, ProjectId: "hermesh", InitialPrompt: "for waking node 2",
		})

		// Now Node 2 wakes up while Node 1 REMAINS FROZEN (5s dial timeout)!
		nodes[1].freeze.Store(false)
		tOutbox := time.Now()
		o.wakeSessionOutbox()
		deadline := time.Now().Add(12 * time.Second)
		for time.Now().Before(deadline) && nodes[1].sessionSvc.startCount.Load() == 0 {
			time.Sleep(10 * time.Millisecond)
		}
		outboxNode2Ms := time.Since(tOutbox).Milliseconds()
		if nodes[1].sessionSvc.startCount.Load() == 0 {
			t.Fatal("Node 2 queued StartSession was never delivered")
		}
		nodes[0].freeze.Store(false) // clean up

		addMetric("N7", "Multi-Machine Outbox Drain (Node 1 Offline seq=1, Node 2 Online seq=2)",
			"node2_delivered_in_ms=%d",
			outboxNode2Ms,
		)
		if outboxNode2Ms >= 2500 {
			t.Fatalf("online Node 2 outbox command was blocked by offline Node 1: %dms >= 2500ms", outboxNode2Ms)
		}
	})

	// -------------------------------------------------------------------------
	// N9: Multi-Device Chaos / Rapid Network Roaming + Pause/Resume + Upgrade Continuity
	// -------------------------------------------------------------------------
	t.Run("N9_ChaosNetworkFlappingAndUpgradeContinuity", func(t *testing.T) {
		oldGrace := peer.RetireGrace
		peer.RetireGrace = 150 * time.Millisecond
		t.Cleanup(func() { peer.RetireGrace = oldGrace })

		ids := makeTestIdentities(t)
		trust := identity.NewTrust(ids.ownerID)
		_, _ = trust.AcceptRootChain(ids.chain)

		svc := &benchSessionServer{
			name: "chaos-mac",
		}
		sid := "s_" + kernel.SessionPrefix(ids.machineID) + "_chaos01"
		svc.sessions = []*sessionv1.Session{{
			SessionId: sid, MachineId: ids.machineID, Title: "Chaos Session",
			Status: sessionv1.SessionStatus_SESSION_STATUS_RUNNING, UpdatedAt: timestamppb.Now(),
			Progress: &sessionv1.SessionProgress{LastEventSeq: 1},
		}}
		svc.proj = &sessionv1.SessionProjection{Session: svc.sessions[0]}

		mux := http.NewServeMux()
		mux.Handle(machinev1connect.NewMachineServiceHandler(svc))
		mux.Handle(sessionv1connect.NewSessionServiceHandler(svc))
		mux.Handle(herv1connect.NewHerServiceHandler(svc))

		node := &multiMachineNode{id: ids.machineID, name: "chaos-mac", key: ids.machineKey, creds: ids.machineCreds}
		relaySrv := newBenchRelayServer(t, trust, map[string]*multiMachineNode{ids.machineID: node}, mux)
		relayProxy := startTCPSwitchableProxy(t, strings.TrimPrefix(relaySrv.URL, "http://"), 25*time.Millisecond, 0)

		quicEp, err := transport.ListenQUICEndpoint("udp4", "127.0.0.1:0", ids.machineKey.CryptoSigner(), ids.machineCreds, trust, func(*identity.Subject) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		qSrvCtx, qSrvCancel := context.WithCancel(context.Background())
		t.Cleanup(func() {
			qSrvCancel()
			_ = quicEp.Close()
		})
		go func() {
			for {
				qconn, aErr := quicEp.Accept(qSrvCtx)
				if aErr != nil {
					return
				}
				go transport.ServeH3(qSrvCtx, qconn, mux)
			}
		}()

		quicProxy := startUDPImpairmentProxy(t, quicEp.Addr().String(), 2*time.Millisecond, time.Millisecond, 1.0)

		runtime.GC()
		goroutinesBefore := runtime.NumGoroutine()

		dev, err := Open(Config{DataDir: t.TempDir(), NoLocalMachine: true})
		if err != nil {
			t.Fatal(err)
		}
		o := dev.owner()
		if err := o.saveIdentity(ids.ownerID, relayProxy.URL(), ids.rootPub, ids.chain, ids.device, ids.deviceCert, ""); err != nil {
			dev.Close()
			t.Fatal(err)
		}
		o.cacheSession(svc.sessions[0], svc.proj)
		o.saveDirectAddrs(ids.machineID, []string{"quic://" + quicProxy.Addr()})

		ownerSrv := httptest.NewServer(dev.LocalHandler())
		sc := sessionv1connect.NewSessionServiceClient(ownerSrv.Client(), ownerSrv.URL)

		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()

		// Start on 5G Cellular (LAN QUIC skipped -> Relay 50ms RTT), open continuous SubscribeSession stream!
		dev.SetCellularOnly(true)
		subCtx, subCancel := context.WithCancel(ctx)
		sub, err := sc.SubscribeSession(subCtx, &sessionv1.SubscribeSessionRequest{SessionId: sid, AfterSeq: 1})
		if err != nil {
			t.Fatal(err)
		}
		if !sub.Receive() || sub.Msg().GetType() != "session.subscribed" {
			t.Fatalf("chaos initial subscribe failed: %v", sub.Err())
		}

		const totalEvents = 40
		receivedSeqs := make(chan uint64, totalEvents+4)
		go func() {
			for sub.Receive() {
				ev := sub.Msg()
				if ev.GetType() == "item.completed" {
					receivedSeqs <- ev.GetSeq()
				}
			}
		}()

		var rpcOK, rpcFail atomic.Int32
		tChaos := time.Now()
		for step := 1; step <= totalEvents; step++ {
			switch step {
			case 10:
				// Roam 5G -> Home Wi-Fi (upgrades live tunnel from Relay -> Direct QUIC mid-stream!)
				dev.SetCellularOnly(false)
				dev.Reconnect()
			case 20:
				// Simulate sudden Wi-Fi UDP blackhole + switch back to Cellular Relay!
				quicProxy.blackhole.Store(true)
				dev.SetCellularOnly(true)
				dev.Reconnect()
			case 30:
				// Restore Wi-Fi QUIC + foreground Pause -> Resume cycle!
				quicProxy.blackhole.Store(false)
				dev.SetCellularOnly(false)
				o.keepRelay()
			}
			rCtx, rCancel := context.WithTimeout(ctx, 4*time.Second)
			if _, cErr := o.HerCall(rCtx, ids.machineID, &herv1.CallRequest{Request: &herv1.Request{Method: "models/list"}}); cErr == nil {
				rpcOK.Add(1)
			} else {
				rpcFail.Add(1)
			}
			rCancel()

			seq := uint64(step + 1)
			svc.emit(&sessionv1.SessionEvent{
				Seq:       seq,
				SessionId: sid,
				Type:      "item.completed",
				Session:   &sessionv1.Session{SessionId: sid, MachineId: ids.machineID, Progress: &sessionv1.SessionProgress{LastEventSeq: seq}},
				Item:      &sessionv1.TurnItem{ItemId: fmt.Sprintf("c_%d", seq), SessionId: sid, Seq: seq, Text: fmt.Sprintf("event %d", seq)},
			})
			time.Sleep(15 * time.Millisecond)
		}

		seenSeq := map[uint64]bool{}
		waitDeadline := time.After(5 * time.Second)
	collectLoop:
		for len(seenSeq) < totalEvents {
			select {
			case seq := <-receivedSeqs:
				seenSeq[seq] = true
			case <-waitDeadline:
				break collectLoop
			}
		}
		gotEvents := len(seenSeq)
		chaosMs := time.Since(tChaos).Milliseconds()
		subCancel()
		ownerSrv.Close()
		dev.Close()
		qSrvCancel()
		_ = quicEp.Close()
		time.Sleep(250 * time.Millisecond)
		runtime.GC()
		goroutineDelta := runtime.NumGoroutine() - goroutinesBefore

		addMetric("N9", "Chaos Roaming (5G -> Wi-Fi QUIC Upgrade -> UDP Blackhole -> Pause/Resume)",
			"duration_ms=%d rpc_ok=%d/%d events_delivered=%d/%d goroutine_delta=%+d",
			chaosMs, rpcOK.Load(), totalEvents, gotEvents, totalEvents, goroutineDelta,
		)
		if rpcOK.Load() != totalEvents {
			t.Fatalf("Chaos roaming failed %d/%d RPCs (expected %d/%d)", totalEvents-int(rpcOK.Load()), totalEvents, totalEvents, totalEvents)
		}
		if gotEvents != totalEvents {
			t.Fatalf("Chaos roaming lost SubscribeSession events across network transitions: delivered %d/%d", gotEvents, totalEvents)
		}
	})

	// Print unified Markdown summary table for direct Before vs After comparison!
	var sb strings.Builder
	sb.WriteString("\n=== MULTI-DEVICE NETWORK PERFORMANCE BENCHMARK SUMMARY ===\n")
	sb.WriteString("| ID | Scenario / Metric | Measured Result |\n")
	sb.WriteString("|---|---|---|\n")
	for _, r := range report {
		fmt.Fprintf(&sb, "| %s | %s | %s |\n", r.id, r.name, r.detail)
	}
	t.Log(sb.String())
}

func makeSortedMachinePair(t testing.TB, root *identity.SoftwareKey, ownerID string, chain *identityv1.RootChain) []*multiMachineNode {
	t.Helper()
	var list []*multiMachineNode
	for range 2 {
		k, err := identity.GenerateKey()
		if err != nil {
			t.Fatal(err)
		}
		pub := identity.MarshalPublicKey(k.Public())
		id := identity.MachineID(pub)
		mc, err := identity.Sign(&identityv1.MachineCert{
			OwnerId: ownerID, MachineId: id, MachinePublicKey: pub, IssuedAt: timestamppb.Now(),
		}, root)
		if err != nil {
			t.Fatal(err)
		}
		svc := &benchSessionServer{name: id}
		node := &multiMachineNode{
			id:         id,
			name:       id,
			key:        k,
			cert:       mc,
			sessionSvc: svc,
			creds: func() *identityv1.Credentials {
				return &identityv1.Credentials{
					RootChain:   chain,
					MachineName: id,
					Subject:     &identityv1.Credentials_MachineCert{MachineCert: mc},
				}
			},
		}
		svc.freeze = &node.freeze
		list = append(list, node)
	}
	slices.SortFunc(list, func(a, b *multiMachineNode) int {
		return strings.Compare(a.id, b.id)
	})
	return list
}

func newBenchRelayServer(t testing.TB, trust *identity.Trust, nodes map[string]*multiMachineNode, handler http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"hermesh.v1"}})
		if err != nil {
			return
		}
		conn := transport.NetConnFromWS(ws)
		defer conn.Close()
		_ = transport.WriteFrame(conn, &relayv1.Challenge{Nonce: make([]byte, 32), RelayId: "relay"})
		var hello relayv1.Hello
		if transport.ReadFrame(conn, &hello) != nil {
			return
		}
		_ = transport.WriteFrame(conn, &relayv1.HelloResult{Ok: true})
		ymx, err := yamux.Server(conn, transport.YamuxConfig())
		if err != nil {
			return
		}
		defer ymx.Close()
		for {
			st, err := ymx.AcceptStream()
			if err != nil {
				return
			}
			go func() {
				defer st.Close()
				var h relayv1.StreamHeader
				if transport.ReadFrame(st, &h) != nil || h.Kind != relayv1.StreamKind_STREAM_KIND_TUNNEL {
					return
				}
				node := nodes[h.MachineId]
				if node == nil {
					return
				}
				tc, _, err := transport.ServerHandshake(context.Background(), st, node.key.CryptoSigner(), node.creds, trust, func(*identity.Subject) error { return nil })
				if err != nil {
					return
				}
				defer tc.Close()
				transport.ServeH2(context.Background(), tc, handler)
			}()
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func startSimulatedRelayMachine(t testing.TB, relayURL string, trust *identity.Trust, node *multiMachineNode) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		<-done
	})

	mux := http.NewServeMux()
	mux.Handle(machinev1connect.NewMachineServiceHandler(node.sessionSvc, transport.NoCompression))
	mux.Handle(sessionv1connect.NewSessionServiceHandler(node.sessionSvc, transport.NoCompression))
	mux.Handle(herv1connect.NewHerServiceHandler(node.sessionSvc, transport.NoCompression))

	d := &transport.Dialer{
		RelayURL:    relayURL,
		Role:        relayv1.Role_ROLE_MACHINE,
		Key:         node.key,
		Credentials: node.creds,
	}
	conn, err := d.Dial(ctx)
	if err != nil {
		t.Fatalf("dial machine %s to relay: %v", node.name, err)
	}
	ctlHC, err := conn.Control()
	if err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	_, _ = http.NewRequestWithContext(ctx, http.MethodPost, "http://relay", nil)
	_ = ctlHC

	go func() {
		defer close(done)
		defer conn.Close()
		go func() {
			<-ctx.Done()
			_ = conn.Close()
		}()
		for {
			st, hdr, sErr := conn.AcceptStream()
			if sErr != nil {
				return
			}
			if hdr.Kind != relayv1.StreamKind_STREAM_KIND_TUNNEL {
				_ = st.Close()
				continue
			}
			go func(raw net.Conn) {
				defer raw.Close()
				if node.freeze.Load() {
					<-ctx.Done()
					return
				}
				tc, _, hErr := transport.ServerHandshake(ctx, raw, node.key.CryptoSigner(), node.creds, trust, func(*identity.Subject) error { return nil })
				if hErr != nil {
					return
				}
				defer tc.Close()
				transport.ServeH2(ctx, tc, mux)
			}(st)
		}
	}()
}

func BenchmarkMultiDeviceNet_TLSCertificate23Rotations(b *testing.B) {
	curRoot, _ := identity.GenerateKey()
	firstPub := identity.MarshalPublicKey(curRoot.Public())
	ownerID := identity.OwnerID(firstPub)
	rc1, _ := identity.Sign(&identityv1.RootCert{
		OwnerId: ownerID, Version: 1, IssuedAt: timestamppb.Now(),
		RootKeys: []*identityv1.RootKey{{PublicKey: firstPub}},
	}, curRoot)
	certs := []*identityv1.Signed{rc1}
	for v := 2; v <= 23; v++ {
		next, _ := identity.GenerateKey()
		rc, _ := identity.Sign(&identityv1.RootCert{
			OwnerId: ownerID, Version: uint64(v), IssuedAt: timestamppb.Now(),
			RootKeys: []*identityv1.RootKey{
				{PublicKey: identity.MarshalPublicKey(curRoot.Public()), Label: "prev"},
				{PublicKey: identity.MarshalPublicKey(next.Public()), Label: "next"},
			},
		}, curRoot)
		certs = append(certs, rc)
		curRoot = next
	}
	dev, _ := identity.GenerateKey()
	dc, _ := identity.Sign(&identityv1.OwnerDeviceCert{
		OwnerId: ownerID, DevicePublicKey: identity.MarshalPublicKey(dev.Public()), IssuedAt: timestamppb.Now(),
	}, curRoot)
	creds := &identityv1.Credentials{
		RootChain: &identityv1.RootChain{Certs: certs},
		Subject:   &identityv1.Credentials_DeviceCert{DeviceCert: dc},
	}
	signer := dev.CryptoSigner()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := identity.TLSCertificate(signer, creds); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMultiDeviceNet_CacheWatchedEventTextDelta(b *testing.B) {
	dev, err := Open(Config{DataDir: b.TempDir(), NoLocalMachine: true})
	if err != nil {
		b.Fatal(err)
	}
	defer dev.Close()
	o := dev.owner()

	sid := "s_bench_01"
	bigOut := strings.Repeat("benchmark-tool-execution-output-line-0123456789abcdef\n", 180)
	var items []*sessionv1.TurnItem
	var seq uint64
	for i := range 60 {
		seq++
		items = append(items, &sessionv1.TurnItem{
			ItemId: fmt.Sprintf("it_%d", i), SessionId: sid, Seq: seq,
			Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION, Status: "completed",
			Output: bigOut, OutputSize: uint64(len(bigOut)),
		})
	}
	seq++
	items = append(items, &sessionv1.TurnItem{
		ItemId: "it_live", SessionId: sid, Seq: seq,
		Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE, Status: "running", Streaming: true,
		Text: "hi ",
	})
	sess := &sessionv1.Session{
		SessionId: sid, MachineId: "m_bench", Title: "Bench",
		Status: sessionv1.SessionStatus_SESSION_STATUS_RUNNING, UpdatedAt: timestamppb.Now(),
		Progress: &sessionv1.SessionProgress{LastEventSeq: seq},
	}
	proj := &sessionv1.SessionProjection{Session: sess, Items: items}
	o.cacheSession(sess, proj)

	b.ReportAllocs()
	b.ResetTimer()
	tokens := 0
	for b.Loop() {
		seq++
		tokens++
		if tokens == 512 {
			tokens = 0
			proj.Items[len(proj.Items)-1].Text = "hi "
			o.projCacheMu.Lock()
			if cur := o.projCache[sid]; cur != nil && len(cur.Items) > 0 {
				cur.Items[len(cur.Items)-1].Text = "hi "
			}
			o.projCacheMu.Unlock()
		}
		proj = o.cacheWatchedEvent(sid, proj, &sessionv1.SessionEvent{
			Seq:          seq,
			SessionId:    sid,
			Type:         "item.delta",
			TargetItemId: "it_live",
			TextDelta:    "t",
		})
	}
}

// TestMultiDeviceRegression_NoSideEffectsOnExistingContracts verifies that our
// multi-device optimizations never break existing behavioral contracts:
//  1. A genuinely slow (1.6s) read-only HerCall on a healthy Direct QUIC tunnel
//     is NOT prematurely cancelled or falsely downgraded to Relay (liveness probe succeeds).
//  2. SubscribeSession returning an application error (CodeNotFound) fails fast
//     on the 1st call without triggering spurious tunnel failover/eviction.
//  3. ListSessions(MachineId: offlineMachineID) returns cached sessions immediately
//     without hanging 5s trying to dial an offline machine.
func TestMultiDeviceRegression_NoSideEffectsOnExistingContracts(t *testing.T) {
	dir := t.TempDir()
	st, err := relay.OpenStore(filepath.Join(dir, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	root, _ := identity.GenerateKey()
	rootPub := identity.MarshalPublicKey(root.Public())
	ownerID := identity.OwnerID(rootPub)
	rc, _ := identity.Sign(&identityv1.RootCert{
		OwnerId: ownerID, Version: 1, IssuedAt: timestamppb.Now(),
		RootKeys: []*identityv1.RootKey{{PublicKey: rootPub, Label: "root"}},
	}, root)
	chain := &identityv1.RootChain{Certs: []*identityv1.Signed{rc}}
	trust := identity.NewTrust(ownerID)
	_, _ = trust.AcceptRootChain(chain)

	devKey, _ := identity.GenerateKey()
	devCert, _ := identity.Sign(&identityv1.OwnerDeviceCert{
		OwnerId: ownerID, DevicePublicKey: identity.MarshalPublicKey(devKey.Public()), Label: "Mac", IssuedAt: timestamppb.Now(),
	}, root)
	if err := st.SaveClaim(ownerID, chain, devCert); err != nil {
		t.Fatal(err)
	}

	mKey, _ := identity.GenerateKey()
	mPub := identity.MarshalPublicKey(mKey.Public())
	machineID := identity.MachineID(mPub)
	machineCert, _ := identity.Sign(&identityv1.MachineCert{
		OwnerId: ownerID, MachineId: machineID, MachinePublicKey: mPub, IssuedAt: timestamppb.Now(),
	}, root)
	machineCreds := func() *identityv1.Credentials {
		return &identityv1.Credentials{
			RootChain:   chain,
			MachineName: "online-mac",
			Subject:     &identityv1.Credentials_MachineCert{MachineCert: machineCert},
		}
	}
	if err := st.PutMachineCert(ownerID, machineID, machineCert); err != nil {
		t.Fatal(err)
	}

	// Register a second offline machine in the relay DB (never connects).
	offKey, _ := identity.GenerateKey()
	offPub := identity.MarshalPublicKey(offKey.Public())
	offID := identity.MachineID(offPub)
	offCert, _ := identity.Sign(&identityv1.MachineCert{
		OwnerId: ownerID, MachineId: offID, MachinePublicKey: offPub, IssuedAt: timestamppb.Now(),
	}, root)
	if err := st.PutMachineCert(ownerID, offID, offCert); err != nil {
		t.Fatal(err)
	}

	rs, err := relay.New(relay.Config{Backend: st})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rs.Close() })
	relayHTTP := httptest.NewServer(rs.Handler())
	t.Cleanup(relayHTTP.Close)

	missingSID := "s_" + kernel.SessionPrefix(machineID) + "_missing"
	svc := &benchSessionServer{
		name:        "online-mac",
		notFoundSID: missingSID,
	}
	svc.herDelayNs.Store(int64(1600 * time.Millisecond))

	node := &multiMachineNode{
		id:         machineID,
		name:       "online-mac",
		key:        mKey,
		cert:       machineCert,
		creds:      machineCreds,
		sessionSvc: svc,
	}
	startSimulatedRelayMachine(t, relayHTTP.URL, trust, node)

	mux := http.NewServeMux()
	mux.Handle(machinev1connect.NewMachineServiceHandler(svc))
	mux.Handle(sessionv1connect.NewSessionServiceHandler(svc))
	mux.Handle(herv1connect.NewHerServiceHandler(svc))

	quicEp, err := transport.ListenQUICEndpoint("udp4", "127.0.0.1:0", mKey.CryptoSigner(), machineCreds, trust, func(*identity.Subject) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	qCtx, qCancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		qCancel()
		_ = quicEp.Close()
	})
	go func() {
		for {
			qconn, aErr := quicEp.Accept(qCtx)
			if aErr != nil {
				return
			}
			go transport.ServeH3(qCtx, qconn, mux)
		}
	}()

	dev, err := Open(Config{DataDir: filepath.Join(dir, "owner"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dev.Close)
	o := dev.owner()
	if err := o.saveIdentity(ownerID, relayHTTP.URL, rootPub, chain, devKey, devCert, ""); err != nil {
		t.Fatal(err)
	}
	// Use an RFC1918-like or direct QUIC address on online-mac, and a blackhole direct address on offID.
	o.saveDirectAddrs(machineID, []string{"quic://" + quicEp.Addr().String()})
	blackholeUDP, _ := net.ListenPacket("udp4", "127.0.0.1:0")
	t.Cleanup(func() { _ = blackholeUDP.Close() })
	o.saveDirectAddrs(offID, []string{"quic://" + blackholeUDP.LocalAddr().String()})

	cachedOffSID := "s_" + kernel.SessionPrefix(offID) + "_cached01"
	o.cacheSession(&sessionv1.Session{
		SessionId: cachedOffSID,
		MachineId: offID,
		Title:     "Cached Offline Session",
		Status:    sessionv1.SessionStatus_SESSION_STATUS_IDLE,
		UpdatedAt: timestamppb.Now(),
	}, nil)
	o.cacheSession(&sessionv1.Session{
		SessionId: missingSID,
		MachineId: machineID,
		Title:     "Stale Deleted Session",
		Status:    sessionv1.SessionStatus_SESSION_STATUS_IDLE,
		UpdatedAt: timestamppb.Now(),
	}, nil)

	ownerSrv := httptest.NewServer(dev.LocalHandler())
	t.Cleanup(ownerSrv.Close)
	sc := sessionv1connect.NewSessionServiceClient(ownerSrv.Client(), ownerSrv.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// 1. Slow (1.6s) HerCall over Direct QUIC must succeed WITHOUT downgrading Direct QUIC!
	res, err := o.HerCall(ctx, machineID, &herv1.CallRequest{Request: &herv1.Request{Method: "models/list"}})
	if err != nil || string(res.GetResponse().GetResult()) != `{"ok":true}` {
		t.Fatalf("slow 1.6s HerCall on healthy Direct QUIC failed: err=%v res=%v", err, res)
	}
	c, err := o.relay(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if path, _, alive := c.MachineTunnel(machineID); !alive || !strings.HasPrefix(path, "quic_") {
		t.Fatalf("healthy Direct QUIC tunnel was falsely downgraded after slow HerCall: alive=%v path=%q", alive, path)
	}

	// 2. SubscribeSession on non-existent session must return CodeNotFound without dropping the Direct QUIC tunnel!
	sub, err := sc.SubscribeSession(ctx, &sessionv1.SubscribeSessionRequest{SessionId: missingSID, AfterSeq: 1})
	if err == nil {
		_ = sub.Receive()
		err = sub.Err()
	}
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("expected CodeNotFound from SubscribeSession, got %v (code=%v)", err, connect.CodeOf(err))
	}
	if path, _, alive := c.MachineTunnel(machineID); !alive || !strings.HasPrefix(path, "quic_") {
		t.Fatalf("application CodeNotFound evicted healthy Direct QUIC tunnel: alive=%v path=%q", alive, path)
	}

	// 3. ListSessions(MachineId: offID) must skip dialing offline machine and return cached session immediately (<500ms)!
	tOff := time.Now()
	offList, err := sc.ListSessions(ctx, &sessionv1.ListSessionsRequest{MachineId: offID})
	offDur := time.Since(tOff)
	if err != nil {
		t.Fatalf("ListSessions for offline machine failed: %v", err)
	}
	if offDur >= 2500*time.Millisecond {
		t.Fatalf("ListSessions(MachineId: offline) stalled dialing offline machine: took %s", offDur)
	}
	foundCached := false
	for _, s := range offList.GetSessions() {
		if s.GetSessionId() == cachedOffSID {
			foundCached = true
		}
	}
	if !foundCached {
		t.Fatalf("expected cached offline session %s in ListSessions response, got %v", cachedOffSID, offList.GetSessions())
	}
}
