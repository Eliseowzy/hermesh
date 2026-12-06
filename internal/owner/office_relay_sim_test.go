package owner

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	herv1 "github.com/hermeshai/hermesh/gen/go/hermesh/her/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/her/v1/herv1connect"
	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/local/v1/localv1connect"
	"github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1/machinev1connect"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/session/v1/sessionv1connect"
	"github.com/hermeshai/hermesh/internal/kernel"
	kstore "github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// startBandwidthLatencyProxy simulates a constrained WAN/NAT66 Relay link with
// a fixed one-way propagation delay (RTT = 2 * oneWayDelay) and a token-bucket
// bandwidth ceiling (bytesPerSec per direction), while metering total wire bytes.
func startBandwidthLatencyProxy(
	t *testing.T,
	targetAddr string,
	oneWayDelay time.Duration,
	bytesPerSec int64,
	rxBytes, txBytes *atomic.Int64,
) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		for _, c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
	})

	pump := func(dst, src net.Conn, counter *atomic.Int64) {
		defer dst.Close()
		type delayedChunk struct {
			ready time.Time
			data  []byte
		}
		ch := make(chan delayedChunk, 512)
		go func() {
			defer dst.Close()
			var nextSend time.Time
			for item := range ch {
				if wait := time.Until(item.ready); wait > 0 {
					time.Sleep(wait)
				}
				if bytesPerSec > 0 {
					now := time.Now()
					if nextSend.Before(now) {
						nextSend = now
					}
					ser := time.Duration(int64(len(item.data)) * int64(time.Second) / bytesPerSec)
					nextSend = nextSend.Add(ser)
					if wait := time.Until(nextSend); wait > 0 {
						time.Sleep(wait)
					}
				}
				if _, wErr := dst.Write(item.data); wErr != nil {
					return
				}
			}
		}()

		buf := make([]byte, 16*1024)
		for {
			n, rErr := src.Read(buf)
			if n > 0 {
				if counter != nil {
					counter.Add(int64(n))
				}
				cp := append([]byte(nil), buf[:n]...)
				ch <- delayedChunk{ready: time.Now().Add(oneWayDelay), data: cp}
			}
			if rErr != nil {
				close(ch)
				if rErr != io.EOF {
					_ = src.Close()
				}
				return
			}
		}
	}

	go func() {
		for {
			c, aErr := ln.Accept()
			if aErr != nil {
				return
			}
			up, dErr := net.Dial("tcp", targetAddr)
			if dErr != nil {
				_ = c.Close()
				continue
			}
			mu.Lock()
			conns = append(conns, c, up)
			mu.Unlock()
			go pump(up, c, txBytes)
			go pump(c, up, rxBytes)
		}
	}()
	return "http://" + ln.Addr().String()
}

// makeRotatedTestIdentities builds an account whose RootChain has undergone
// rotations (e.g. 23 versions -> ~15 KB credentials, >30 KB bidirectional mTLS
// handshake), matching the production office-network capture.
func makeRotatedTestIdentities(t *testing.T, rotations int) testIdentities {
	t.Helper()
	curRoot, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	firstPub := identity.MarshalPublicKey(curRoot.Public())
	ownerID := identity.OwnerID(firstPub)
	var certs []*identityv1.Signed
	rc1, err := identity.Sign(&identityv1.RootCert{
		OwnerId:  ownerID,
		Version:  1,
		IssuedAt: timestamppb.Now(),
		RootKeys: []*identityv1.RootKey{{PublicKey: firstPub}},
	}, curRoot)
	if err != nil {
		t.Fatal(err)
	}
	certs = append(certs, rc1)
	for v := 2; v <= rotations; v++ {
		nextRoot, err := identity.GenerateKey()
		if err != nil {
			t.Fatal(err)
		}
		rc, err := identity.Sign(&identityv1.RootCert{
			OwnerId:  ownerID,
			Version:  uint64(v),
			IssuedAt: timestamppb.Now(),
			RootKeys: []*identityv1.RootKey{
				{PublicKey: identity.MarshalPublicKey(curRoot.Public()), Label: "prev-mac", Platform: "macos"},
				{PublicKey: identity.MarshalPublicKey(nextRoot.Public()), Label: fmt.Sprintf("device-%d", v), Platform: "macos"},
			},
		}, curRoot)
		if err != nil {
			t.Fatal(err)
		}
		certs = append(certs, rc)
		curRoot = nextRoot
	}
	chain := &identityv1.RootChain{Certs: certs}
	rootPub := identity.MarshalPublicKey(curRoot.Public())

	device, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	dc, err := identity.Sign(&identityv1.OwnerDeviceCert{
		OwnerId:         ownerID,
		DevicePublicKey: identity.MarshalPublicKey(device.Public()),
		IssuedAt:        timestamppb.Now(),
	}, curRoot)
	if err != nil {
		t.Fatal(err)
	}

	machineKey, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	machineID := identity.MachineID(identity.MarshalPublicKey(machineKey.Public()))
	mc, err := identity.Sign(&identityv1.MachineCert{
		OwnerId:          ownerID,
		MachineId:        machineID,
		MachinePublicKey: identity.MarshalPublicKey(machineKey.Public()),
		IssuedAt:         timestamppb.Now(),
	}, curRoot)
	if err != nil {
		t.Fatal(err)
	}

	return testIdentities{
		ownerID:    ownerID,
		machineID:  machineID,
		rootPub:    rootPub,
		chain:      chain,
		device:     device,
		deviceCert: dc,
		machineKey: machineKey,
		machineCreds: func() *identityv1.Credentials {
			return &identityv1.Credentials{
				RootChain: chain,
				Subject:   &identityv1.Credentials_MachineCert{MachineCert: mc},
			}
		},
	}
}

// TestOfficeNetworkRelaySimulation reproduces the exact office-network scenario:
//   - Outbound UDP blocked (blackhole QUIC direct address -> 100% Relay fallback)
//   - 23-version RootChain (~15 KB credentials -> >30 KB E2E TLS handshake)
//   - RTT = 300ms (150ms each way), bandwidth cap = 1 Mbps (125 KB/s)
//   - Remote session holds ~860 KB history (24 turns); local SQLite cache holds turns 1..22
//   - Cold E2E handshake exceeds 5s dialRemoteSessionMachine budget (~5.4s)
func TestOfficeNetworkRelaySimulation(t *testing.T) {
	dir := t.TempDir()
	ids := makeRotatedTestIdentities(t, 23)
	trust := identity.NewTrust(ids.ownerID)
	if _, err := trust.AcceptRootChain(ids.chain); err != nil {
		t.Fatal(err)
	}

	// Blackhole UDP socket simulating corporate firewall dropping all outbound UDP.
	blackholeUDP, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = blackholeUDP.Close() })

	mach, err := machine.Open(machine.Config{DataDir: filepath.Join(dir, "homebook"), WorkspaceMode: "none"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mach.Close() })
	eng := mach.Sessions()

	sid := "s_" + kernel.SessionPrefix(ids.machineID) + "_01jofficehomebook00000001"
	padIn := strings.Repeat("{\"path\":\"apps/desktop/src/renderer/src/SessionPage.tsx\"}\n", 45) // ~2.6 KB
	padOut := strings.Repeat("tool_output_line_0123456789abcdef_inspecting_relay_window\n", 75)   // ~4.3 KB
	padReason := strings.Repeat("Analyzing office NAT66 and yamux stream window pressure. ", 120) // ~6.8 KB

	seedTurns := func(maxTurn int) (*sessionv1.Session, *sessionv1.SessionProjection) {
		var seq uint64
		sess := &sessionv1.Session{
			SessionId: sid,
			MachineId: ids.machineID,
			ProjectId: "hermesh",
			Title:     "排查办公网远程连接卡死",
			Status:    sessionv1.SessionStatus_SESSION_STATUS_IDLE,
			CreatedBy: ids.ownerID,
			UpdatedAt: timestamppb.Now(),
		}
		if _, err := eng.Store().Mutate(func(tx *kstore.Tx) error {
			for r := 1; r <= maxTurn; r++ {
				runID := fmt.Sprintf("run_%d", r)
				if err := tx.PutRun(&sessionv1.Run{
					RunId:     runID,
					SessionId: sid,
					Ordinal:   uint32(r),
					Status:    sessionv1.RunStatus_RUN_STATUS_COMPLETED,
					Prompt:    fmt.Sprintf("第 %d 轮问题排查", r),
				}); err != nil {
					return err
				}
				seq++
				if err := tx.PutTurnItem(&sessionv1.TurnItem{
					ItemId: fmt.Sprintf("u_%d", r), SessionId: sid, RunId: runID, Seq: seq,
					Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE, Status: "completed",
					Text: fmt.Sprintf("第 %d 轮：请继续检查办公网连接表现", r),
				}); err != nil {
					return err
				}
				seq++
				if err := tx.PutTurnItem(&sessionv1.TurnItem{
					ItemId: fmt.Sprintf("th_%d", r), SessionId: sid, RunId: runID, Seq: seq,
					Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_REASONING, Status: "completed",
					Text: padReason,
				}); err != nil {
					return err
				}
				for k := 0; k < 4; k++ {
					seq++
					if err := tx.PutTurnItem(&sessionv1.TurnItem{
						ItemId: fmt.Sprintf("tool_%d_%d", r, k), SessionId: sid, RunId: runID, Seq: seq,
						Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION, Status: "completed",
						ToolName: "Bash", Command: fmt.Sprintf("netstat -anv | head -n %d", k+10),
						Input: padIn, InputSize: uint64(len(padIn)),
						Output: padOut, OutputSize: uint64(len(padOut)),
					}); err != nil {
						return err
					}
				}
				seq++
				if err := tx.PutTurnItem(&sessionv1.TurnItem{
					ItemId: fmt.Sprintf("a_%d", r), SessionId: sid, RunId: runID, Seq: seq,
					Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE, Status: "completed",
					Text: fmt.Sprintf("第 %d 轮结论：已采集完成，延迟正常。", r),
				}); err != nil {
					return err
				}
			}
			sess.Progress = &sessionv1.SessionProgress{TurnCount: uint32(maxTurn), LastEventSeq: seq}
			if err := tx.PutSession(sess); err != nil {
				return err
			}
			return tx.AppendEvent(&sessionv1.SessionEvent{SessionId: sid, Seq: seq, Type: "session.updated", Session: sess})
		}); err != nil {
			t.Fatal(err)
		}
		proj, err := eng.GetSession(context.Background(), kernel.OwnerPrincipal(ids.ownerID, "Owner"), sid)
		if err != nil {
			t.Fatal(err)
		}
		return proj.Session, proj
	}

	// Seed turns 1..22 for the stale local SQLite cache, then advance homebook to turn 24 (~860 KB).
	_, staleProj := seedTurns(22)
	_, fullProj := seedTurns(24)
	fullBytes, _ := proto.Marshal(fullProj)
	if len(fullBytes) < 800*1024 {
		t.Fatalf("expected >=800KB full projection, got %d bytes", len(fullBytes))
	}

	var wsDials, e2eHandshakes, remoteGets atomic.Int32
	var firstColdDelay atomic.Bool
	firstColdDelay.Store(true)

	sessionSvc := kernel.NewService(eng, func(context.Context) *kernel.Principal {
		return kernel.OwnerPrincipal(ids.ownerID, "Owner")
	})
	_, rawSessionHandler := sessionv1connect.NewSessionServiceHandler(sessionSvc)
	countedHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/GetSession") {
			remoteGets.Add(1)
		}
		rawSessionHandler.ServeHTTP(w, r)
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"hermesh.v1"}})
		if err != nil {
			return
		}
		wsDials.Add(1)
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
				e2eHandshakes.Add(1)
				// Simulate double-hop cross-border + NAT66 jitter pushing first cold E2E handshake to ~5.6s (>5s RPC timeout).
				if firstColdDelay.CompareAndSwap(true, false) {
					time.Sleep(4900 * time.Millisecond)
				}
				tc, _, err := transport.ServerHandshake(context.Background(), st, ids.machineKey.CryptoSigner(), ids.machineCreds, trust, func(*identity.Subject) error { return nil })
				if err != nil {
					return
				}
				defer tc.Close()
				mux := http.NewServeMux()
				mux.Handle(machinev1connect.NewMachineServiceHandler(stubMachineInfo{}))
				mux.Handle("/hermesh.session.v1.SessionService/", countedHandler)
				transport.ServeH2(context.Background(), tc, mux)
			}()
		}
	}))
	t.Cleanup(srv.Close)

	var rxBytes, txBytes atomic.Int64
	// 150ms each way = 300ms RTT; 1 Mbps = 125 KB/s ceiling.
	proxyURL := startBandwidthLatencyProxy(t, strings.TrimPrefix(srv.URL, "http://"), 150*time.Millisecond, 125*1024, &rxBytes, &txBytes)

	dev, err := Open(Config{DataDir: filepath.Join(dir, "office-mac"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dev.Close() })
	o := dev.owner()
	if err := o.saveIdentity(ids.ownerID, proxyURL, ids.rootPub, ids.chain, ids.device, ids.deviceCert, ""); err != nil {
		t.Fatal(err)
	}
	o.saveDirectAddrs(ids.machineID, []string{"quic://" + blackholeUDP.LocalAddr().String()})
	o.cacheSession(staleProj.Session, staleProj)

	ownerSrv := httptest.NewServer(dev.LocalHandler())
	t.Cleanup(ownerSrv.Close)
	sc := sessionv1connect.NewSessionServiceClient(ownerSrv.Client(), ownerSrv.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Warm outer relay WebSocket first (as background status watch does when app is open).
	cBefore, err := o.relay(ctx)
	if err != nil {
		t.Fatalf("outer relay connect: %v", err)
	}
	wsBefore := wsDials.Load()

	// 1. Phase 1: cachedOnly + compact + itemLimit=80 renders cached history in <50ms with zero network!
	t0 := time.Now()
	cachedRes, err := sc.GetSession(ctx, &sessionv1.GetSessionRequest{
		SessionId:  sid,
		CachedOnly: true,
		Compact:    true,
		ItemLimit:  80,
	})
	cachedMs := time.Since(t0).Milliseconds()
	if err != nil || !cachedRes.GetFromCache() || len(cachedRes.GetProjection().GetItems()) == 0 {
		t.Fatalf("Phase 1 cachedOnly GetSession failed: err=%v fromCache=%v items=%d", err, cachedRes.GetFromCache(), len(cachedRes.GetProjection().GetItems()))
	}
	if cachedMs > 50 {
		t.Fatalf("Phase 1 cachedOnly GetSession took %d ms, want <= 50 ms", cachedMs)
	}

	// 2. Cold remote GetSession hits the 5s dialRemoteSessionMachine budget and falls back to cache,
	//    WITHOUT killing the in-flight ~5.4s E2E handshake or tearing down the outer Relay WebSocket!
	firstAttempt, err := sc.GetSession(ctx, &sessionv1.GetSessionRequest{
		SessionId: sid,
		Compact:   true,
		ItemLimit: 80,
	})
	if err != nil {
		t.Fatalf("cold GetSession returned error instead of cache fallback: %v", err)
	}
	if !firstAttempt.GetFromCache() {
		t.Fatal("expected cold ~5.6s handshake to exceed 5s dialRemoteSessionMachine budget and fall back to cache first")
	}
	// Wait 1.5s (like Desktop's 1s backoff) for the surviving background E2E handshake to finish.
	time.Sleep(1500 * time.Millisecond)
	if got := wsDials.Load(); got != wsBefore || o.liveClient() != cBefore {
		t.Fatalf("5s GetSession timeout tore down outer Relay WebSocket (wsDials %d -> %d, sameClient=%v)", wsBefore, got, o.liveClient() == cBefore)
	}
	if got := e2eHandshakes.Load(); got != 1 {
		t.Fatalf("expected 1 surviving E2E handshake, got %d", got)
	}

	// 3. Now tunnel is warm: tail-page GetSession(compact=true, itemLimit=80) + SubscribeSession completes in <2.5s
	//    and transfers <25 KB instead of 860 KB!
	rxBytes.Store(0)
	tSync := time.Now()
	liveRes, err := sc.GetSession(ctx, &sessionv1.GetSessionRequest{
		SessionId: sid,
		Compact:   true,
		ItemLimit: 80,
	})
	if err != nil || liveRes.GetFromCache() {
		t.Fatalf("warm GetSession failed or still fromCache: err=%v fromCache=%v", err, liveRes.GetFromCache())
	}
	if !liveRes.GetProjection().GetHasEarlierItems() {
		t.Fatal("expected HasEarlierItems=true on paginated tail projection")
	}
	if gotSeq := liveRes.GetProjection().GetSession().GetProgress().GetLastEventSeq(); gotSeq != fullProj.GetSession().GetProgress().GetLastEventSeq() {
		t.Fatalf("tail lastEventSeq = %d, want %d", gotSeq, fullProj.GetSession().GetProgress().GetLastEventSeq())
	}

	subCtx, subCancel := context.WithCancel(ctx)
	defer subCancel()
	sub, err := sc.SubscribeSession(subCtx, &sessionv1.SubscribeSessionRequest{
		SessionId: sid,
		AfterSeq:  liveRes.GetProjection().GetSession().GetProgress().GetLastEventSeq(),
	})
	if err != nil || !sub.Receive() {
		t.Fatalf("SubscribeSession failed: err=%v streamErr=%v", err, sub.Err())
	}
	syncMs := time.Since(tSync).Milliseconds()
	syncRX := rxBytes.Load()
	if syncMs > 2500 {
		t.Fatalf("tail sync + SubscribeSession over 300ms/1Mbps relay took %d ms, want <= 2500 ms", syncMs)
	}
	if syncRX > 40*1024 {
		t.Fatalf("tail sync + SubscribeSession downloaded %d bytes, want <= 40 KB (full raw projection is %d bytes)", syncRX, len(fullBytes))
	}
	t.Logf("OFFICE_SIM | fullProjKB=%.1f cachedOnlyMs=%d tailSyncMs=%d tailRX_KB=%.1f wsDials=%d handshakes=%d",
		float64(len(fullBytes))/1024.0, cachedMs, syncMs, float64(syncRX)/1024.0, wsDials.Load(), e2eHandshakes.Load())
}

type extremeHerService struct {
	herv1connect.UnimplementedHerServiceHandler
	silent        atomic.Bool
	promptOnce    sync.Once
	promptArrived chan struct{}

	mu       sync.Mutex
	accepted []string
}

func (s *extremeHerService) Open(ctx context.Context, req *herv1.OpenRequest, stream *connect.ServerStream[herv1.OpenEvent]) error {
	if s.silent.Load() {
		<-ctx.Done()
		return ctx.Err()
	}
	op := &herv1.Opened{ConnectionId: "c_live"}
	for _, r := range req.GetSetup() {
		switch r.GetMethod() {
		case "bots/subscribe":
			op.Responses = append(op.Responses, &herv1.Response{
				Result: []byte(`{"bots":[` + herBotJSON + `]}`),
			})
		case "bots/open":
			if strings.Contains(string(r.GetParams()), `"history_limit":0`) {
				op.ConnectionId = "c_send"
				op.Responses = append(op.Responses, &herv1.Response{
					Result: []byte(`{"session_id":"conv-her","snapshot":{"session":{"session_id":"conv-her","title":"Her"},"last_seq":1,"transcript":{"items":[]}}}`),
				})
				continue
			}
			select {
			case <-s.promptArrived:
			case <-ctx.Done():
				return ctx.Err()
			}
			pad := strings.Repeat("extreme-relay-transcript-chunk-", 55) // ~1.7 KB per item
			var items []string
			for i := range 32 {
				items = append(items, herUserMsg(fmt.Sprintf("u_hist_%d", i), pad))
			}
			s.mu.Lock()
			for _, id := range s.accepted {
				items = append(items, herUserMsg(id, "accepted under extreme latency"))
			}
			s.mu.Unlock()
			snap := fmt.Sprintf(
				`{"session_id":"conv-her","resume_epoch":"ep_ext_1","snapshot":{"session":{"session_id":"conv-her","title":"Her"},"last_seq":35,"transcript":{"items":[%s],"before":"cur_1"}}}`,
				strings.Join(items, ","),
			)
			op.Responses = append(op.Responses, &herv1.Response{Result: []byte(snap)})
		}
	}
	if err := stream.Send(&herv1.OpenEvent{Kind: &herv1.OpenEvent_Opened{Opened: op}}); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

func (s *extremeHerService) Call(ctx context.Context, req *herv1.CallRequest) (*herv1.CallResponse, error) {
	if s.silent.Load() {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if req.GetRequest().GetMethod() == "session/op" {
		var p struct {
			Op struct {
				ID string `json:"id"`
			} `json:"op"`
		}
		if json.Unmarshal(req.GetRequest().GetParams(), &p) == nil && p.Op.ID != "" {
			s.mu.Lock()
			s.accepted = append(s.accepted, p.Op.ID)
			s.mu.Unlock()
			s.promptOnce.Do(func() { close(s.promptArrived) })
		}
		// Simulate congested relay ACK arriving after herAnswerWithin even though
		// Her already accepted the prompt into the conversation.
		select {
		case <-time.After(900 * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &herv1.CallResponse{Response: &herv1.Response{Result: []byte(`{"accepted":true}`)}}, nil
}

// TestExtremeNetworkHerOpenAndOutboxSurvival verifies end-to-end reliability
// under extreme relay conditions (UDP blackholed, 23-version RootChain mTLS,
// throttled bandwidth, congested GetInfo, and delayed HerSend ACK):
//  1. Neither a HerSend deadline nor an explicit Reconnect ("立即重连") with a
//     blocked GetInfo probe tears down an active tunnel carrying HerOpen bytes.
//  2. Once HerOpen's snapshot confirms the prompt ID that timed out during
//     HerSend, owner.db settles her_waiting immediately without a duplicate retry.
//  3. When the machine genuinely freezes (zero bytes on tunnel and GetInfo),
//     HerSend's timeout probe evicts the dead tunnel so recovery dials afresh.
func TestExtremeNetworkHerOpenAndOutboxSurvival(t *testing.T) {
	prevAnswer, prevFresh, prevProbe := herAnswerWithin, tunnelHeardFresh, tunnelProbeMin
	herAnswerWithin = 450 * time.Millisecond
	tunnelHeardFresh = 300 * time.Millisecond
	tunnelProbeMin = 300 * time.Millisecond
	t.Cleanup(func() {
		herAnswerWithin = prevAnswer
		tunnelHeardFresh = prevFresh
		tunnelProbeMin = prevProbe
	})

	dir := t.TempDir()
	ids := makeRotatedTestIdentities(t, 23)
	trust := identity.NewTrust(ids.ownerID)
	if _, err := trust.AcceptRootChain(ids.chain); err != nil {
		t.Fatal(err)
	}

	blackholeUDP, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = blackholeUDP.Close() })

	var e2eHandshakes atomic.Int32
	var blockGetInfo atomic.Bool
	herSvc := &extremeHerService{promptArrived: make(chan struct{})}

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
				e2eHandshakes.Add(1)
				tc, _, err := transport.ServerHandshake(context.Background(), st, ids.machineKey.CryptoSigner(), ids.machineCreds, trust, func(*identity.Subject) error { return nil })
				if err != nil {
					return
				}
				defer tc.Close()
				mux := http.NewServeMux()
				// Frozen, the machine answers no MachineService call at all, not GetInfo alone.
				path, machineSvc := machinev1connect.NewMachineServiceHandler(stubMachineInfo{block: &blockGetInfo})
				mux.Handle(path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if blockGetInfo.Load() {
						<-r.Context().Done()
						return
					}
					machineSvc.ServeHTTP(w, r)
				}))
				mux.Handle(herv1connect.NewHerServiceHandler(herSvc))
				// When silent (Phase 2 freeze), hold every HTTP/2 stream until reset so neither
				// Connect-Timeout-Ms deadlines on HerService nor 404s on unmounted services send
				// response headers/data that advance n.Heard().
				transport.ServeH2(context.Background(), tc, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if herSvc.silent.Load() {
						<-r.Context().Done()
						return
					}
					mux.ServeHTTP(w, r)
				}))
			}()
		}
	}))
	t.Cleanup(srv.Close)

	var rxBytes, txBytes atomic.Int64
	proxyURL := startBandwidthLatencyProxy(t, strings.TrimPrefix(srv.URL, "http://"), 40*time.Millisecond, 48*1024, &rxBytes, &txBytes)

	dev, err := Open(Config{DataDir: filepath.Join(dir, "mobile"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dev.Close() })
	o := dev.owner()
	if err := o.saveIdentity(ids.ownerID, proxyURL, ids.rootPub, ids.chain, ids.device, ids.deviceCert, ""); err != nil {
		t.Fatal(err)
	}
	o.saveDirectAddrs(ids.machineID, []string{"quic://" + blackholeUDP.LocalAddr().String()})

	ownerSrv := httptest.NewServer(dev.LocalHandler())
	t.Cleanup(ownerSrv.Close)
	lc := localv1connect.NewLocalServiceClient(ownerSrv.Client(), ownerSrv.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Warm the initial relayed E2E tunnel.
	if _, err := o.herOn(ctx, ids.machineID); err != nil {
		t.Fatalf("initial herOn warm failed: %v", err)
	}
	if got := e2eHandshakes.Load(); got != 1 {
		t.Fatalf("expected 1 initial E2E handshake, got %d", got)
	}

	// Phase 1: Start HerOpen streaming a ~56 KB snapshot while HerSend accepts
	// hw_extreme_1 on the machine and times out locally, and Reconnect probes
	// with GetInfo blocked.
	openCtx, openCancel := context.WithCancel(ctx)
	defer openCancel()
	openedErr := make(chan error, 1)
	go func() {
		st, err := lc.HerOpen(openCtx, &localv1.HerOpenRequest{
			MachineId: ids.machineID,
			Open: &herv1.OpenRequest{
				Setup: []*herv1.Request{{
					Method: "bots/open",
					Params: []byte(`{"bot_id":"her","history_limit":40}`),
				}},
			},
		})
		if err != nil {
			openedErr <- err
			return
		}
		defer st.Close()
		if !st.Receive() {
			openedErr <- fmt.Errorf("HerOpen ended without Opened: %w", st.Err())
			return
		}
		if st.Msg().GetOpened() == nil {
			openedErr <- fmt.Errorf("expected Opened event, got %v", st.Msg())
			return
		}
		openedErr <- nil
	}()

	blockGetInfo.Store(true)
	sendRes, err := lc.HerSend(ctx, &localv1.HerSendRequest{
		MachineId: ids.machineID,
		BotId:     "her",
		Id:        "hw_extreme_1",
		Text:      "check status under extreme relay",
	})
	if err != nil {
		t.Fatalf("HerSend returned error instead of queuing waiting message: %v", err)
	}
	if sendRes.GetDelivered() || sendRes.GetWaiting().GetId() != "hw_extreme_1" {
		t.Fatalf("expected HerSend to time out into waiting hw_extreme_1, got %+v", sendRes)
	}

	// User taps "立即重连" while the 56 KB HerOpen snapshot is streaming and GetInfo is congested.
	dev.Reconnect()

	if err := <-openedErr; err != nil {
		t.Fatalf("HerOpen killed mid-stream by HerSend timeout or Reconnect: %v", err)
	}

	// Wait for Reconnect's background ProbeOrForgetTunnels to finish so we know
	// probeOrForget also spared the tunnel despite GetInfo timing out.
	o.mu.Lock()
	recheck := o.recheck
	o.mu.Unlock()
	if recheck != nil {
		<-recheck
	}

	if got := e2eHandshakes.Load(); got != 1 {
		t.Fatalf("active tunnel was torn down during HerOpen stream: handshakes=%d, want 1", got)
	}
	waitList, err := lc.ListHerWaiting(ctx, &localv1.ListHerWaitingRequest{MachineId: ids.machineID})
	if err != nil {
		t.Fatalf("ListHerWaiting: %v", err)
	}
	if len(waitList.GetWaiting()) != 0 {
		t.Fatalf("expected hw_extreme_1 settled once HerOpen snapshot arrived, still waiting: %+v", waitList.GetWaiting())
	}

	// Phase 2: Machine genuinely freezes (zero bytes on HerService and MachineService).
	// HerSend times out, probeOrForgetMachineConn evicts the frozen tunnel, and
	// subsequent unfreeze dials a fresh 2nd E2E tunnel.
	herSvc.silent.Store(true)
	blockGetInfo.Store(true)
	openCancel()
	time.Sleep(tunnelHeardFresh + 80*time.Millisecond)

	frozenRes, err := lc.HerSend(ctx, &localv1.HerSendRequest{
		MachineId: ids.machineID,
		BotId:     "her",
		Id:        "hw_frozen_1",
		Text:      "still there?",
	})
	if err != nil || frozenRes.GetDelivered() {
		t.Fatalf("expected HerSend to frozen machine to wait: res=%+v err=%v", frozenRes, err)
	}

	// Wait for async probeOrForgetMachineConn to evict the dead tunnel: its GetInfo probe waits
	// max(tunnelProbeMin, min(3*n.RTT(), 15s)) before it gives up (where n.RTT() includes the
	// initial 23-version RootChain mTLS warm under runner load), so allow that plus headroom.
	probeWait := tunnelProbeMin
	if c := o.liveClient(); c != nil {
		if _, rtt, _ := c.MachineTunnel(ids.machineID); rtt > 0 {
			probeWait = max(probeWait, min(3*rtt, 15*time.Second))
		}
	}
	evictDeadline := time.Now().Add(probeWait + 3*time.Second)
	for {
		c := o.liveClient()
		if c != nil {
			if _, _, alive := c.MachineTunnel(ids.machineID); !alive {
				break
			}
		}
		if time.Now().After(evictDeadline) {
			t.Fatal("frozen machine tunnel was not evicted after HerSend timeout + failed GetInfo probe")
		}
		time.Sleep(40 * time.Millisecond)
	}

	herSvc.silent.Store(false)
	blockGetInfo.Store(false)
	st2, err := lc.HerOpen(ctx, &localv1.HerOpenRequest{
		MachineId: ids.machineID,
		Open:      &herv1.OpenRequest{Setup: []*herv1.Request{{Method: "bots/subscribe"}}},
	})
	if err != nil {
		t.Fatalf("HerOpen after unfreezing failed: %v", err)
	}
	defer st2.Close()
	if !st2.Receive() || st2.Msg().GetOpened() == nil {
		t.Fatalf("HerOpen after unfreezing did not receive Opened: %v", st2.Err())
	}
	if got := e2eHandshakes.Load(); got != 2 {
		t.Fatalf("expected frozen tunnel eviction to dial 2nd E2E handshake, got %d", got)
	}
}
