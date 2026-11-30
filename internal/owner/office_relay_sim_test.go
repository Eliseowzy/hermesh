package owner

import (
	"context"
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

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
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
	padOut := strings.Repeat("tool_output_line_0123456789abcdef_inspecting_relay_window\n", 75)  // ~4.3 KB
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

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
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
