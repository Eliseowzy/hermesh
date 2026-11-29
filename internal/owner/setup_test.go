package owner

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/local/v1/localv1connect"
	"github.com/hermeshai/hermesh/internal/localipc"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/relay"
)

// A network that blocks the relay (here: a proxy answering 403, to every
// request or only to the WebSocket) fails setting up and joining before the
// signer is asked for anything, so no Touch ID is spent on it, and says so
// in the form the apps recognise.
func TestBlockedRelayFailsBeforeTouchID(t *testing.T) {
	for _, tc := range []struct {
		name   string
		passes string // the one path the proxy lets through
		detail string
	}{
		{"everything blocked", "", "403 Forbidden"},
		{"WebSocket blocked", "/hermesh.relay.v1.RelayPublicService/GetInfo", "403"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tc.passes {
					w.Header().Set("Content-Type", "application/proto") // an empty GetInfoResponse
					return
				}
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(http.StatusForbidden)
				w.Write([]byte("<html>Blocked by policy</html>"))
			}))
			defer proxy.Close()
			d, err := Open(Config{DataDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Close)
			o := d.owner()
			asked, stop := o.hub.watch(false)
			defer stop()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			host := strings.TrimPrefix(proxy.URL, "http://")
			for _, call := range []func() error{
				func() error {
					_, err := o.Setup(ctx, &localv1.SetupRequest{RelayUrl: proxy.URL, ClaimCode: "ABCD", RootLabel: "Mac"})
					return err
				},
				func() error {
					_, err := o.RequestJoin(ctx, &localv1.RequestJoinRequest{RelayUrl: proxy.URL, OwnerId: "o_x", RootLabel: "Mac"})
					return err
				},
			} {
				err := call()
				if connect.CodeOf(err) != connect.CodeUnavailable || !strings.HasPrefix(err.(*connect.Error).Message(), "relay unreachable ("+host+"): ") ||
					!strings.Contains(err.Error(), tc.detail) {
					t.Fatalf("got %v, want relay unreachable (%s): …%s", err, host, tc.detail)
				}
			}
			select {
			case r := <-asked:
				t.Fatalf("the signer was asked: %v", r)
			default:
			}
		})
	}
}

// A relay's address without a scheme is HTTPS, unless it is an IP address:
// the relay gets certificates for domain names only.
func TestNormalizeRelayURL(t *testing.T) {
	for in, want := range map[string]string{
		"relay.example.com":          "https://relay.example.com",
		"relay.example.com:8443/":    "https://relay.example.com:8443",
		"203.0.113.7:8080":           "http://203.0.113.7:8080",
		"203.0.113.7":                "http://203.0.113.7",
		"[2001:db8::1]:8080":         "http://[2001:db8::1]:8080",
		"https://203.0.113.7":        "https://203.0.113.7",
		" http://relay.example.com ": "http://relay.example.com",
	} {
		if got := normalizeRelayURL(in); got != want {
			t.Errorf("normalizeRelayURL(%q) = %q, want %q", in, got, want)
		}
	}
}

// The status tells whether a signer watches and whether one waits on the
// owner; ShowSigner reaches only the signers that asked for it.
func TestSignerState(t *testing.T) {
	h := newSignHub()
	if st := h.state(); st.Connected || st.Busy {
		t.Fatalf("no signer: %v", st)
	}
	plain, stopPlain := h.watch(false)
	defer stopPlain()
	shows, stopShows := h.watch(true)
	defer stopShows()
	if st := h.state(); !st.Connected || st.Busy {
		t.Fatalf("watching: %v", st)
	}
	h.mu.Lock()
	h.post(&localv1.SigningRequest{RequestId: "r1", Type: "hermesh.identity.v1.Grant"})
	h.mu.Unlock()
	if st := h.state(); !st.Busy {
		t.Fatalf("a request waits: %v", st)
	}
	<-plain
	<-shows
	h.show()
	if r := <-shows; !r.Show {
		t.Fatalf("show: %v", r)
	}
	select {
	case r := <-plain:
		t.Fatalf("a signer that didn't ask was shown: %v", r)
	default:
	}
	h.complete(&localv1.CompleteSigningRequestRequest{RequestId: "r1", Rejected: true})
	if st := h.state(); st.Busy {
		t.Fatalf("answered: %v", st)
	}
}

// A signer that restarts once or twice replays pending requests, while one
// that keeps crashing after receiving a request fails the call promptly
// instead of waiting out the confirmation timeout.
func TestSignerCrashLoopFailsPromptly(t *testing.T) {
	root, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("recovers after transient restart", func(t *testing.T) {
		h := newSignHub()
		done := make(chan error, 1)
		go func() {
			_, err := h.signBatch(context.Background(), root.Public(), []proto.Message{&identityv1.Grant{GrantId: "g1"}})
			done <- err
		}()
		// Wait until signBatch has posted the request, then simulate two crashes
		// and one unread disconnect before a healthy signer completes it.
		for !h.hasPending() {
			time.Sleep(time.Millisecond)
		}
		_, stopUnread := h.watch(false)
		stopUnread() // never drained ch: does not count as a crash
		for range 2 {
			ch, stop := h.watch(false)
			<-ch
			stop()
		}
		ch, stop := h.watch(false)
		defer stop()
		req := <-ch
		sig, err := root.SignMessage(req.Message)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.complete(&localv1.CompleteSigningRequestRequest{RequestId: req.RequestId, Signature: sig}); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatalf("expected recovery after transient restarts, got %v", err)
		}
	})

	t.Run("fails after repeated crashes", func(t *testing.T) {
		h := newSignHub()
		done := make(chan error, 1)
		go func() {
			_, err := h.signBatch(context.Background(), root.Public(), []proto.Message{
				&identityv1.RootCert{OwnerId: "o1"},
				&identityv1.OwnerDeviceCert{OwnerId: "o1"},
			})
			done <- err
		}()
		for !h.hasPending() {
			time.Sleep(time.Millisecond)
		}
		for range maxSignerDrops {
			ch, stop := h.watch(false)
			<-ch
			<-ch
			stop()
		}
		select {
		case err := <-done:
			if !errors.Is(err, ErrSignerUnavailable) {
				t.Fatalf("got %v, want %v", err, ErrSignerUnavailable)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("signBatch did not fail promptly after repeated signer exits")
		}
		if h.hasPending() {
			t.Fatal("pending batch was not cleaned up")
		}
	})
}

func (h *signHub) hasPending() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.pending) > 0
}

// Dropping a signing batch (caller cancellation or confirmation timeout)
// clears Busy and sends a cancel notice only to watchers that asked for it.
func TestSignBatchCancelAndTimeout(t *testing.T) {
	root, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("caller cancel notifies cancel-aware signers only", func(t *testing.T) {
		h := newSignHub()
		legacy, stopLegacy := h.watch(true)
		defer stopLegacy()
		modern, stopModern := h.watch(false, true)
		defer stopModern()

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := h.signBatch(ctx, root.Public(), []proto.Message{&identityv1.Grant{GrantId: "g1"}})
			done <- err
		}()
		req := <-modern
		<-legacy
		if st := h.state(); !st.Busy {
			t.Fatalf("expected busy while waiting, got %v", st)
		}

		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
		if st := h.state(); st.Busy {
			t.Fatalf("expected not busy after cancel, got %v", st)
		}
		select {
		case c := <-modern:
			if !c.Cancel || c.BatchId != req.BatchId {
				t.Fatalf("got %+v, want cancel for batch %s", c, req.BatchId)
			}
		case <-time.After(time.Second):
			t.Fatal("cancel-aware watcher did not receive cancel")
		}
		select {
		case c := <-legacy:
			t.Fatalf("legacy watcher received unexpected %+v", c)
		default:
		}
	})

	t.Run("timeout returns ErrSigningTimedOut and cancels batch", func(t *testing.T) {
		prev := signConfirmTimeout
		signConfirmTimeout = 30 * time.Millisecond
		defer func() { signConfirmTimeout = prev }()

		h := newSignHub()
		modern, stopModern := h.watch(false, true)
		defer stopModern()

		done := make(chan error, 1)
		go func() {
			_, err := h.signBatch(context.Background(), root.Public(), []proto.Message{&identityv1.Grant{GrantId: "g2"}})
			done <- err
		}()
		req := <-modern
		select {
		case err := <-done:
			if !errors.Is(err, ErrSigningTimedOut) {
				t.Fatalf("got %v, want %v", err, ErrSigningTimedOut)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("signBatch did not time out")
		}
		if st := h.state(); st.Busy {
			t.Fatalf("expected not busy after timeout, got %v", st)
		}
		select {
		case c := <-modern:
			if !c.Cancel || c.BatchId != req.BatchId {
				t.Fatalf("got %+v, want cancel for batch %s", c, req.BatchId)
			}
		case <-time.After(time.Second):
			t.Fatal("watcher did not receive cancel after timeout")
		}
	})
}

// TestJoinSurvivesDaemonRestartAndTransientRelayFailure verifies that a pending
// device join (its signed certificates, device key, approval chain, and wrong
// match-code counter) survives hermeshd restarts across RequestJoin, WaitJoin,
// and ConfirmJoin without asking for another Touch ID, and that transient relay
// failures during WaitJoin surface as CodeUnavailable.
func TestJoinSurvivesDaemonRestartAndTransientRelayFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	dir := t.TempDir()
	rs, err := relay.New(relay.Config{DataDir: filepath.Join(dir, "relay")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rs.Close() })

	var dropWaitPairing atomic.Bool
	relaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/WaitPairing") && dropWaitPairing.Load() {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, hErr := hj.Hijack(); hErr == nil {
					_ = conn.Close()
					return
				}
			}
		}
		rs.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(relaySrv.Close)

	claim, err := rs.ClaimCode()
	if err != nil {
		t.Fatal(err)
	}

	autoSign := func(d *Device, key *identity.SoftwareKey, batches *int) func() {
		ch, stop := d.hub.watch(false)
		go func() {
			lastBatch := ""
			for req := range ch {
				if req.CreateRootKey {
					_ = d.hub.complete(&localv1.CompleteSigningRequestRequest{
						RequestId: req.RequestId,
						PublicKey: identity.MarshalPublicKey(key.Public()),
					})
					continue
				}
				if req.DeleteRootKey || req.Cancel || req.Show {
					continue
				}
				if !bytes.Equal(req.Message, identity.SigningInput(req.Type, req.Body)) {
					_ = d.hub.complete(&localv1.CompleteSigningRequestRequest{RequestId: req.RequestId, Rejected: true})
					continue
				}
				if req.BatchId != lastBatch {
					lastBatch = req.BatchId
					if batches != nil {
						*batches++
					}
				}
				sig, _ := key.SignMessage(req.Message)
				_ = d.hub.complete(&localv1.CompleteSigningRequestRequest{RequestId: req.RequestId, Signature: sig})
			}
		}()
		return stop
	}

	// 1. Set up the existing trusted device ("home-mac").
	homeDev, err := Open(Config{DataDir: filepath.Join(dir, "home"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(homeDev.Close)
	homeRoot, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	stopHomeSign := autoSign(homeDev, homeRoot, nil)
	defer stopHomeSign()
	setupRes, err := homeDev.owner().Setup(ctx, &localv1.SetupRequest{
		RelayUrl:     relaySrv.URL,
		ClaimCode:    claim,
		RootLabel:    "home-mac",
		RootPlatform: "macos",
	})
	if err != nil {
		t.Fatalf("home Setup: %v", err)
	}

	// Helper that opens and serves the joining Mac's hermeshd over a real local IPC endpoint.
	tempRoot := ""
	if runtime.GOOS != "windows" && len(os.TempDir()) > 60 {
		tempRoot = "/tmp"
	}
	sockDir, err := os.MkdirTemp(tempRoot, "hmjoin-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "hermeshd.sock")
	joinDataDir := filepath.Join(dir, "joiner")
	joinRoot, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	signBatches := 0

	startJoinDaemon := func() (*Device, localv1connect.LocalServiceClient, func()) {
		d, err := Open(Config{
			DataDir:       joinDataDir,
			MachineConfig: Config{}.MachineConfig,
		})
		if err != nil {
			t.Fatalf("Open join daemon: %v", err)
		}
		stopSign := autoSign(d, joinRoot, &signBatches)
		dCtx, dCancel := context.WithCancel(ctx)
		runDone := make(chan struct{})
		serveDone := make(chan struct{})
		go func() {
			defer close(runDone)
			d.Run(dCtx)
		}()
		go func() {
			defer close(serveDone)
			_ = d.ServeLocal(dCtx, sock)
		}()
		hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return localipc.Dial(ctx, sock)
		}}}
		lc := localv1connect.NewLocalServiceClient(hc, "http://hermeshd")
		for {
			if _, err := lc.GetStatus(ctx, &localv1.GetStatusRequest{}); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		stopAll := func() {
			stopSign()
			hc.CloseIdleConnections()
			dCancel()
			<-serveDone
			<-runDone
			d.Close()
		}
		return d, lc, stopAll
	}

	// 2. New Mac calls RequestJoin and starts WaitJoin; then hermeshd restarts mid-WaitJoin.
	_, lc1, stop1 := startJoinDaemon()
	joinRes, err := lc1.RequestJoin(ctx, &localv1.RequestJoinRequest{
		RelayUrl:         relaySrv.URL,
		OwnerId:          setupRes.OwnerId,
		RootLabel:        "new-mac",
		RootPlatform:     "macos",
		LocalMachineName: "new-mac",
	})
	if err != nil {
		t.Fatalf("RequestJoin: %v", err)
	}
	if signBatches != 1 {
		t.Fatalf("RequestJoin used %d signing batches, want 1", signBatches)
	}

	waitErrCh := make(chan error, 1)
	go func() {
		_, wErr := lc1.WaitJoin(ctx, &localv1.WaitJoinRequest{Code: joinRes.Code})
		waitErrCh <- wErr
	}()
	time.Sleep(100 * time.Millisecond)
	stop1() // Closes ServeLocal mid-WaitJoin -> socket hang up on lc1.
	if wErr := <-waitErrCh; wErr == nil {
		t.Fatal("expected in-flight WaitJoin to fail when daemon stopped")
	}

	// 3. Restart hermeshd: pending join is restored from disk without re-signing.
	_, lc2, stop2 := startJoinDaemon()
	defer func() {
		if stop2 != nil {
			stop2()
		}
	}()

	// Transient relay drop during WaitPairing surfaces as CodeUnavailable.
	dropWaitPairing.Store(true)
	_, err = lc2.WaitJoin(ctx, &localv1.WaitJoinRequest{Code: joinRes.Code})
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("transient relay drop code = %v (%v), want CodeUnavailable", connect.CodeOf(err), err)
	}
	dropWaitPairing.Store(false)

	// Home Mac approves the original pairing notification.
	matchCode := ""
	_, matchCode, err = homeDev.owner().ApproveDevicePairing(ctx, joinRes.Code)
	if err != nil {
		t.Fatalf("ApproveDevicePairing: %v", err)
	}

	wRes, err := lc2.WaitJoin(ctx, &localv1.WaitJoinRequest{Code: joinRes.Code})
	if err != nil {
		t.Fatalf("WaitJoin after restart: %v", err)
	}
	if !wRes.Done || !wRes.MatchRequired || wRes.ApprovedBy != "home-mac" {
		t.Fatalf("unexpected WaitJoin response: %+v", wRes)
	}

	// 4. Restart hermeshd again while the user is typing the 2-digit match code.
	stop2()
	stop2 = nil
	d3, lc3, stop3 := startJoinDaemon()
	defer stop3()

	wrong := "00"
	if wrong == matchCode {
		wrong = "99"
	}
	_, err = lc3.ConfirmJoin(ctx, &localv1.ConfirmJoinRequest{Code: joinRes.Code, Accept: true, MatchCode: wrong})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("wrong match code = %v, want CodeInvalidArgument", err)
	}

	if _, err := lc3.ConfirmJoin(ctx, &localv1.ConfirmJoinRequest{Code: joinRes.Code, Accept: true, MatchCode: matchCode}); err != nil {
		t.Fatalf("ConfirmJoin after restart: %v", err)
	}
	if signBatches != 1 {
		t.Fatalf("total signing batches = %d, want 1", signBatches)
	}
	st, err := lc3.GetStatus(ctx, &localv1.GetStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if !st.Initialized || st.OwnerId != setupRes.OwnerId || !st.LocalMachineEnabled {
		t.Fatalf("status after ConfirmJoin = %+v", st)
	}
	if _, err := os.Stat(d3.owner().pendingJoinKeyPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pending_join.key still present after ConfirmJoin: %v", err)
	}
}
