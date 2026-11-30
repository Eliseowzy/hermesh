package e2e

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1/machinev1connect"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1/relayv1connect"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/session/v1/sessionv1connect"
	"github.com/hermeshai/hermesh/internal/kernel"
	kstore "github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/internal/owner"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/relay"
	"github.com/hermeshai/hermesh/pkg/transport"
)

type officeMachineSvc struct {
	machinev1connect.UnimplementedMachineServiceHandler
	mu       sync.Mutex
	sessions []*sessionv1.Session
	updates  chan *sessionv1.Session
}

func (m *officeMachineSvc) setSessions(list []*sessionv1.Session) {
	m.mu.Lock()
	m.sessions = list
	m.mu.Unlock()
	for _, s := range list {
		select {
		case m.updates <- s:
		default:
		}
	}
}

func (m *officeMachineSvc) GetInfo(context.Context, *machinev1.GetInfoRequest) (*machinev1.GetInfoResponse, error) {
	return &machinev1.GetInfoResponse{
		Status: &machinev1.MachineStatus{Name: "yee-homebook"},
	}, nil
}

func (m *officeMachineSvc) Watch(ctx context.Context, _ *machinev1.WatchRequest, stream *connect.ServerStream[machinev1.WatchResponse]) error {
	m.mu.Lock()
	snap := append([]*sessionv1.Session(nil), m.sessions...)
	m.mu.Unlock()
	if err := stream.Send(&machinev1.WatchResponse{
		Reset_:      true,
		ResumeToken: []byte("office-tok"),
		SentAt:      timestamppb.Now(),
		Status:      &machinev1.MachineStatus{Name: "yee-homebook"},
		Sessions:    snap,
	}); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case s := <-m.updates:
			if err := stream.Send(&machinev1.WatchResponse{
				ResumeToken: []byte("office-tok-next"),
				SentAt:      timestamppb.Now(),
				Sessions:    []*sessionv1.Session{s},
			}); err != nil {
				return err
			}
		}
	}
}

func startThrottledProxy(t *testing.T, targetAddr string, oneWay time.Duration, bytesPerSec int64, rxBytes, txBytes *atomic.Int64) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	pump := func(dst, src net.Conn, counter *atomic.Int64) {
		defer dst.Close()
		type pkt struct {
			at   time.Time
			data []byte
		}
		ch := make(chan pkt, 1024)
		go func() {
			defer dst.Close()
			var nextSend time.Time
			for p := range ch {
				if w := time.Until(p.at); w > 0 {
					time.Sleep(w)
				}
				if bytesPerSec > 0 {
					now := time.Now()
					if nextSend.Before(now) {
						nextSend = now
					}
					nextSend = nextSend.Add(time.Duration(int64(len(p.data)) * int64(time.Second) / bytesPerSec))
					if w := time.Until(nextSend); w > 0 {
						time.Sleep(w)
					}
				}
				if _, err := dst.Write(p.data); err != nil {
					return
				}
			}
		}()
		buf := make([]byte, 16*1024)
		for {
			n, err := src.Read(buf)
			if n > 0 {
				if counter != nil {
					counter.Add(int64(n))
				}
				cp := append([]byte(nil), buf[:n]...)
				ch <- pkt{at: time.Now().Add(oneWay), data: cp}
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
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", targetAddr)
			if err != nil {
				_ = in.Close()
				continue
			}
			go pump(out, in, txBytes)
			go pump(in, out, rxBytes)
		}
	}()
	return "http://" + ln.Addr().String()
}

// TestDesktopOfficeRelay drives the real Electron Desktop app against a remote
// machine ("yee-homebook") reachable ONLY over a simulated 300ms-RTT / 1-Mbps
// Relay with zero P2P direct addresses and an ~860 KB 24-turn conversation.
func TestDesktopOfficeRelay(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	if _, err := exec.LookPath("pnpm"); err != nil {
		t.Skip("pnpm not installed")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	tmp := t.TempDir()

	relaySrv, err := relay.New(relay.Config{DataDir: filepath.Join(tmp, "relay"), PairingsPerMinute: 100})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relaySrv.Close() })
	relayHTTP := httptest.NewServer(relaySrv.Handler())
	t.Cleanup(relayHTTP.Close)

	claim, err := relaySrv.ClaimCode()
	if err != nil {
		t.Fatal(err)
	}

	var rxBytes, txBytes atomic.Int64
	proxyURL := startThrottledProxy(t, strings.TrimPrefix(relayHTTP.URL, "http://"), 150*time.Millisecond, 125*1024, &rxBytes, &txBytes)

	sockDir, err := os.MkdirTemp(shortTemp, "hm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "o.sock")
	ownerDir := filepath.Join(tmp, "owner")

	openOwner := func() (*owner.Device, *http.Server) {
		dev, oErr := owner.Open(owner.Config{DataDir: ownerDir, NoLocalMachine: true})
		if oErr != nil {
			t.Fatal(oErr)
		}
		_ = os.Remove(sock)
		ln, lErr := net.Listen("unix", sock)
		if lErr != nil {
			t.Fatal(lErr)
		}
		srv := &http.Server{Handler: dev.LocalHandler()}
		go func() { _ = srv.Serve(ln) }()
		return dev, srv
	}

	ownerDev, ownerHTTP := openOwner()
	root, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	app := newTestApp(t, sock, root)
	setup, err := localClient(t, sock).Setup(ctx, &localv1.SetupRequest{
		RelayUrl:  proxyURL,
		ClaimCode: claim,
		RootLabel: "office-mac",
	})
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	ownerID := setup.OwnerId

	// Pair remote "yee-homebook" through the real SubmitPairing -> ApproveMachinePairing -> WaitPairing flow.
	machKey, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	machID := identity.MachineID(identity.MarshalPublicKey(machKey.Public()))
	pubRelay := relayv1connect.NewRelayPublicServiceClient(http.DefaultClient, relayHTTP.URL)
	signedPR, err := identity.Sign(&identityv1.PairingRequest{
		OwnerId:          ownerID,
		Kind:             identityv1.PairingKind_PAIRING_KIND_MACHINE,
		SubjectPublicKey: identity.MarshalPublicKey(machKey.Public()),
		Label:            "yee-homebook",
		Platform:         "darwin",
	}, machKey)
	if err != nil {
		t.Fatal(err)
	}
	subPair, err := pubRelay.SubmitPairing(ctx, &relayv1.SubmitPairingRequest{Request: signedPR})
	if err != nil {
		t.Fatalf("SubmitPairing: %v", err)
	}
	if _, err := localClient(t, sock).ApproveMachinePairing(ctx, &localv1.ApproveMachinePairingRequest{
		Code:        subPair.Code,
		MachineName: "yee-homebook",
	}); err != nil {
		t.Fatalf("ApproveMachinePairing: %v", err)
	}
	waited, err := pubRelay.WaitPairing(ctx, &relayv1.WaitPairingRequest{Code: subPair.Code, KnownOwnerId: ownerID})
	if err != nil || waited.Credentials == nil {
		t.Fatalf("WaitPairing: err=%v creds=%v", err, waited.GetCredentials())
	}
	trust := identity.NewTrust(ownerID)
	if _, err := trust.AcceptRootChain(waited.Credentials.RootChain); err != nil {
		t.Fatal(err)
	}
	machCreds := func() *identityv1.Credentials {
		return waited.Credentials
	}

	mach, err := machine.Open(machine.Config{DataDir: filepath.Join(tmp, "homebook"), WorkspaceMode: "none"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mach.Close() })
	eng := mach.Sessions()

	sid := "s_" + kernel.SessionPrefix(machID) + "_01jofficedesktop000000001"
	padIn := strings.Repeat("{\"command\":\"netstat -anv | head -n 20\"}\n", 60)                                     // ~2.4 KB
	padOut := "rxbytes=13273198\n" + strings.Repeat("tcp4 0 0 30.18.2.9.50008 172.67.159.228.443 ESTABLISHED\n", 75) // ~4.2 KB
	padDiff := "@@ -1,3 +1,4 @@\n+cachedOnly_fast_path_verified\n" + strings.Repeat(" context_line_in_sessions_go\n", 80)
	padReason := strings.Repeat("Analyzing office NAT66 and yamux stream window pressure. ", 225)

	seedUpTo := func(maxTurn int) (*sessionv1.Session, *sessionv1.SessionProjection) {
		var seq uint64
		sess := &sessionv1.Session{
			SessionId: sid,
			MachineId: machID,
			ProjectId: "__scratch__",
			Title:     "排查办公网远程连接卡死",
			Status:    sessionv1.SessionStatus_SESSION_STATUS_IDLE,
			CreatedBy: ownerID,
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
					Prompt:    fmt.Sprintf("第 %d 轮：请继续检查办公网连接表现", r),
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
				for k := 0; k < 3; k++ {
					seq++
					if err := tx.PutTurnItem(&sessionv1.TurnItem{
						ItemId: fmt.Sprintf("cmd_%d_%d", r, k), SessionId: sid, RunId: runID, Seq: seq,
						Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION, Status: "completed",
						ToolName: "Bash", Command: fmt.Sprintf("netstat -anv | head -n %d", 20+k),
						Input: padIn, InputSize: uint64(len(padIn)),
						Output: padOut, OutputSize: uint64(len(padOut)),
					}); err != nil {
						return err
					}
				}
				seq++
				if err := tx.PutTurnItem(&sessionv1.TurnItem{
					ItemId: fmt.Sprintf("edit_%d", r), SessionId: sid, RunId: runID, Seq: seq,
					Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_FILE_CHANGE, Status: "completed",
					ToolName: "Edit", FilePath: "internal/owner/sessions.go",
					Diff: padDiff, Additions: 1,
				}); err != nil {
					return err
				}
				seq++
				reply := fmt.Sprintf("第 %d 轮结论：已完成采样分析。", r)
				if r == 24 {
					reply = "第 24 轮结论：最新同步成功"
				}
				if err := tx.PutTurnItem(&sessionv1.TurnItem{
					ItemId: fmt.Sprintf("a_%d", r), SessionId: sid, RunId: runID, Seq: seq,
					Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE, Status: "completed",
					Text: reply,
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
		proj, err := eng.GetSession(ctx, kernel.OwnerPrincipal(ownerID, "Owner"), sid)
		if err != nil {
			t.Fatal(err)
		}
		return proj.Session, proj
	}

	sess22, _ := seedUpTo(22)
	infoSvc := &officeMachineSvc{
		sessions: []*sessionv1.Session{sess22},
		updates:  make(chan *sessionv1.Session, 8),
	}

	var listFilesCalls atomic.Int32
	sessionSvc := kernel.NewService(eng, func(context.Context) *kernel.Principal {
		return kernel.OwnerPrincipal(ownerID, "Owner")
	})
	_, rawSessionHandler := sessionv1connect.NewSessionServiceHandler(sessionSvc)
	countedSessionHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/ListFiles") {
			listFilesCalls.Add(1)
		}
		rawSessionHandler.ServeHTTP(w, r)
	})

	machConn, err := (&transport.Dialer{
		RelayURL:    relayHTTP.URL,
		Role:        relayv1.Role_ROLE_MACHINE,
		Key:         machKey,
		Credentials: machCreds,
	}).Dial(ctx)
	if err != nil {
		t.Fatalf("dial machine relay: %v", err)
	}
	t.Cleanup(func() { _ = machConn.Close() })

	go func() {
		for {
			st, hdr, aErr := machConn.AcceptStream()
			if aErr != nil {
				return
			}
			if hdr.Kind != relayv1.StreamKind_STREAM_KIND_TUNNEL {
				_ = st.Close()
				continue
			}
			go func() {
				defer st.Close()
				tc, _, hErr := transport.ServerHandshake(ctx, st, machKey.CryptoSigner(), machCreds, trust, func(*identity.Subject) error { return nil })
				if hErr != nil {
					return
				}
				defer tc.Close()
				mux := http.NewServeMux()
				mux.Handle(machinev1connect.NewMachineServiceHandler(infoSvc))
				mux.Handle("/hermesh.session.v1.SessionService/", countedSessionHandler)
				transport.ServeH2(ctx, tc, mux)
			}()
		}
	}()

	// Populate local SQLite sessions_cache on office-mac with Turn 1..22 (~780 KB).
	eventually(t, 30*time.Second, "yee-homebook online and Turn 22 cached", func() bool {
		res, gErr := sessionClient(sock).GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sid})
		return gErr == nil && !res.GetFromCache() && len(res.GetProjection().GetItems()) >= 22*7
	})

	// Advance yee-homebook to Turn 24 (~860 KB) and restart office-mac's owner daemon so Electron
	// opens against a populated local SQLite cache + a completely cold 300ms/1Mbps Relay connection!
	app.cancel()
	_ = ownerHTTP.Close()
	ownerDev.Close()

	sess24, fullProj := seedUpTo(24)
	fullBytes, _ := proto.Marshal(fullProj)
	if len(fullBytes) < 800*1024 {
		t.Fatalf("expected >=800KB full projection, got %d bytes", len(fullBytes))
	}
	infoSvc.setSessions([]*sessionv1.Session{sess24})

	ownerDev2, ownerHTTP2 := openOwner()
	t.Cleanup(func() {
		_ = ownerHTTP2.Close()
		ownerDev2.Close()
	})
	newTestApp(t, sock, root)
	eventually(t, 20*time.Second, "restarted owner sees Turn 24 in session list", func() bool {
		list, lErr := localClient(t, sock).ListSessions(ctx, &localv1.ListSessionsRequest{Limit: 20})
		if lErr != nil {
			return false
		}
		for _, s := range list.Sessions {
			if s.SessionId == sid && s.GetProgress().GetLastEventSeq() == sess24.GetProgress().GetLastEventSeq() {
				return true
			}
		}
		return false
	})

	rxBytes.Store(0)
	listFilesCalls.Store(0)

	herSpec(t, desktopFixture{
		Socket:   sock,
		Sessions: map[string]string{"排查办公网远程连接卡死": sid},
	}, "office-relay.spec.ts")

	totalRX := rxBytes.Load()
	// Opening an 860 KB session, syncing Turn 24, expanding 2 tool blobs, and paginating upward
	// must transfer a small fraction of the legacy 13.27 MB retry storm!
	if totalRX > 350*1024 {
		t.Fatalf("total Relay RX = %d bytes (%.1f KB), expected <= 350 KB (full raw projection = %.1f KB)", totalRX, float64(totalRX)/1024.0, float64(len(fullBytes))/1024.0)
	}
	if lf := listFilesCalls.Load(); lf != 0 {
		t.Fatalf("expected 0 unsolicited ListFiles RPCs while file panel is closed, got %d", lf)
	}
	t.Logf("DESKTOP_OFFICE_E2E | fullProjKB=%.1f totalRelayRX_KB=%.1f unsolicitedListFiles=%d",
		float64(len(fullBytes))/1024.0, float64(totalRX)/1024.0, listFilesCalls.Load())
}
