//go:build unix

package e2e

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/local/v1/localv1connect"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/session/v1/sessionv1connect"
	"github.com/hermeshai/hermesh/internal/mobile"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// TestMobileCoreProcess is the iPhone app's process in the tests that start
// one (startMobileCore): the owner role as the app runs it (internal/mobile),
// paused and resumed by lines on stdin as the app does when it leaves the
// front and comes back, and told the same way that its network changed.
func TestMobileCoreProcess(t *testing.T) {
	dir := os.Getenv("HERMESH_TEST_MOBILE_CORE")
	if dir == "" {
		t.Skip("only as a mobile core's process")
	}
	c, err := mobile.Start(dir, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if err != nil {
		fmt.Println("error", err)
		os.Exit(1)
	}
	fmt.Println("core", c.Port(), c.Token())
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		switch sc.Text() {
		case "pause":
			c.Pause()
		case "resume":
			c.Resume()
		case "network":
			c.Reconnect()
		}
		fmt.Println("did", sc.Text())
	}
	os.Exit(0)
}

// mobileCore is an iPhone app's owner role in a process of its own, and a
// client of its LocalService on the loopback port, as the app's.
type mobileCore struct {
	t        *testing.T
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	lines    chan string
	client   localv1connect.LocalServiceClient
	sessions sessionv1connect.SessionServiceClient
	app      *testApp
	// started: when the core answered with its port (the app's Core.start returned).
	started time.Time
	// port and token: where the core serves the app, and what the app sends.
	port, token string
}

// startMobileCore starts the app's core with its data in dir, and plays its
// signer with root.
func startMobileCore(t *testing.T, dir string, root *identity.SoftwareKey) *mobileCore {
	t.Helper()
	return startMobileCoreFrom(t, os.Args[0], dir, root)
}

func startMobileCoreFrom(t *testing.T, bin, dir string, root *identity.SoftwareKey) *mobileCore {
	t.Helper()
	cmd := exec.Command(bin, "-test.run", "^TestMobileCoreProcess$")
	cmd.Env = append(os.Environ(), "HERMESH_TEST_MOBILE_CORE="+dir)
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	logf, err := os.CreateTemp(t.TempDir(), "core-*.log")
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = logf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	m := &mobileCore{t: t, cmd: cmd, stdin: stdin, lines: make(chan string, 16)}
	t.Cleanup(func() {
		m.kill()
		if t.Failed() {
			b, _ := os.ReadFile(logf.Name())
			t.Logf("==== mobile core ====\n%s", b)
		}
	})
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			m.lines <- sc.Text()
		}
		close(m.lines)
	}()
	var port, token string
	select {
	case l := <-m.lines:
		f := strings.Fields(l)
		if len(f) != 3 || f[0] != "core" {
			t.Fatalf("mobile core: %q", l)
		}
		port, token = f[1], f[2]
	case <-time.After(30 * time.Second):
		t.Fatal("mobile core did not start")
	}
	m.started = time.Now()
	m.port, m.token = port, token
	hc := &http.Client{Transport: &bearer{token: token, next: http.DefaultTransport}}
	m.client = localv1connect.NewLocalServiceClient(hc, "http://127.0.0.1:"+port)
	m.sessions = sessionv1connect.NewSessionServiceClient(hc, "http://127.0.0.1:"+port)
	m.app = &testApp{t: t, client: m.client, sessions: m.sessions, root: root, keys: map[string]*identity.SoftwareKey{identity.KeyID(root.Public()): root}}
	ctx, cancel := context.WithCancel(context.Background())
	m.app.cancel = cancel
	t.Cleanup(cancel)
	go m.app.signLoop(ctx)
	return m
}

// do sends the core "pause", "resume" or "network" and waits until it did it.
func (m *mobileCore) do(cmd string) {
	fmt.Fprintln(m.stdin, cmd)
	select {
	case l := <-m.lines:
		if l != "did "+cmd {
			m.t.Fatalf("mobile core: %q", l)
		}
	case <-time.After(60 * time.Second):
		m.t.Fatalf("mobile core: no answer to %s", cmd)
	}
}

func (m *mobileCore) kill() {
	if m.cmd.Process != nil {
		m.cmd.Process.Kill()
		m.cmd.Wait()
	}
}

// cutProxy forwards TCP connections to target until it is cut, as a phone's
// network that goes away: then new connections fail at once, and those made
// before are silent for good (their NAT mappings are gone), even after the
// network is back. A new connection forwards nothing for setup, as TCP's
// handshake and TLS's take before its first byte.
type cutProxy struct {
	mu    sync.Mutex
	cut   bool
	epoch int
}

func newCutProxy(t *testing.T, target string, setup time.Duration) (*cutProxy, string) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	p := &cutProxy{}
	pump := func(dst, src net.Conn, epoch int) {
		b := make([]byte, 32<<10)
		for {
			n, err := src.Read(b)
			if n > 0 && !p.dead(epoch) {
				if _, err := dst.Write(b[:n]); err != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		if !p.dead(epoch) {
			dst.Close()
			src.Close()
		}
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			p.mu.Lock()
			cut, epoch := p.cut, p.epoch
			p.mu.Unlock()
			if cut {
				c.Close()
				continue
			}
			go func() {
				time.Sleep(setup)
				r, err := net.Dial("tcp", target)
				if err != nil {
					c.Close()
					return
				}
				go pump(r, c, epoch)
				go pump(c, r, epoch)
			}()
		}
	}()
	return p, l.Addr().String()
}

func (p *cutProxy) dead(epoch int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return epoch != p.epoch
}

func (p *cutProxy) setCut(cut bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if cut && !p.cut {
		p.epoch++
	}
	p.cut = cut
}

// joinMobile makes the core at dir one of w's trusted devices, approved on
// w's Mac, as the iPhone joins; it reaches the relay at relayURL.
func joinMobile(t *testing.T, w *ownerMac, relayURL, dir string, root *identity.SoftwareKey) *mobileCore {
	t.Helper()
	return joinMobileWithCore(t, w, relayURL, startMobileCore(t, dir, root))
}

func joinMobileWithCore(t *testing.T, w *ownerMac, relayURL string, m *mobileCore) *mobileCore {
	t.Helper()
	ctx := context.Background()
	st, err := w.app.client.GetStatus(ctx, &localv1.GetStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	join, err := m.client.RequestJoin(ctx, &localv1.RequestJoinRequest{RelayUrl: relayURL, OwnerId: st.OwnerId,
		RootPublicKey: rootPub(m.app.root), RootLabel: "test-iphone", RootPlatform: "ios"})
	if err != nil {
		t.Fatalf("request join: %v", err)
	}
	var approval *localv1.ApproveDevicePairingResponse
	eventually(t, 30*time.Second, "the iPhone's request approved on the Mac", func() bool {
		approval, err = w.app.client.ApproveDevicePairing(ctx, &localv1.ApproveDevicePairingRequest{Code: join.Code})
		return err == nil
	})
	eventually(t, 60*time.Second, "the approval reaches the iPhone", func() bool {
		r, err := m.client.WaitJoin(ctx, &localv1.WaitJoinRequest{Code: join.Code})
		return err == nil && r.Done
	})
	if _, err := m.client.ConfirmJoin(ctx, &localv1.ConfirmJoinRequest{Code: join.Code, Accept: true, MatchCode: approval.MatchCode}); err != nil {
		t.Fatal(err)
	}
	return m
}

// A paired phone can still answer an existing question if the actual
// receiver is in-process. The route is the same one the iPhone app calls.
func TestMobileAnswersVerifiedLocalCodingAgent(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	w := newOwnerMac(t, []string{"HERMESH_FAKE_PROVIDERS=1"}, &localv1.GrantSpec{})
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	st, err := w.app.client.GetStatus(ctx, &localv1.GetStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	root, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	m := joinMobile(t, w, st.RelayUrl, t.TempDir(), root)
	session, started := w.startSession(30*time.Second, "--prompt", "ask Branch|Which fictional branch?|Main,Dev")
	if started.code != 0 || session.SessionID == "" {
		t.Fatalf("start: %+v", started)
	}
	front, leave := context.WithCancel(ctx)
	defer leave()
	scr := watchScreenOf(front, t, m.client)
	var questionID, itemID string
	eventually(t, 30*time.Second, "phone sees the verified pending question", scr.has(func(s *screen) bool {
		q := s.sessions[session.SessionID].GetProgress().GetPendingQuestion()
		questionID = q.GetQuestionId()
		if len(q.GetItems()) > 0 {
			itemID = q.GetItems()[0].GetId()
		}
		return q.GetLocalAnswerAvailable()
	}))
	badDecline := &sessionv1.RespondRuntimeRequestRequest{
		SessionId: session.SessionID, RequestId: questionID, Decline: true,
		Answers: map[string]*sessionv1.QuestionAnswer{itemID: {CustomText: "fictional answer masquerading as a decline"}},
	}
	if _, err := m.sessions.RespondRuntimeRequest(ctx, badDecline); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("decline with content: %v", err)
	}
	if _, err := m.sessions.RespondRuntimeRequest(ctx, &sessionv1.RespondRuntimeRequestRequest{
		SessionId: session.SessionID, RequestId: questionID,
		Decision: sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_ONCE,
		Answers:  map[string]*sessionv1.QuestionAnswer{itemID: {SelectedOptions: []string{"Dev"}}},
	}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 20*time.Second, "agent receives the selected answer", func() bool {
		got := w.get(session.SessionID)
		return got.Status == "idle" && strings.Contains(got.Result, "Dev")
	})
}

// within is how long cond took to hold, or -1 when it did not in timeout.
func within(timeout time.Duration, cond func() bool) time.Duration {
	began := time.Now()
	for time.Since(began) < timeout {
		if cond() {
			return time.Since(began)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return -1
}

// TestMobileNetwork measures, in round trips to a relay 150 ms away (the
// Mac as far on the other side, as from a phone on a mobile network to an
// owner's Mac at home through a hosted center), how long the iPhone's core
// takes to answer the app: its status at launch, the first world it shows,
// the world complete (the Mac followed), a long conversation opened, the
// world again after a minute in the background while the phone's network
// went away (the connections it had are dead after that) and a session was
// deleted on the Mac, and after a minute and a half in the background
// with the network kept (they still work: the relay waits five minutes for
// an owner device's answer). A new connection from the phone costs TCP's and TLS's
// round trips before its first byte.
func TestMobileNetwork(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	const oneWay = 150 * time.Millisecond
	rtt := 2 * oneWay
	w := newFarOwnerMac(t, oneWay, []string{"HERMESH_FAKE_PROVIDERS=1"}, &localv1.GrantSpec{})
	var script strings.Builder
	for i := range 120 {
		fmt.Fprintf(&script, "say step %d: looking at the next part of the change, which is long enough to read like a real reply\n", i)
		fmt.Fprintf(&script, "shell go test ./internal/part%d\n", i)
		if i%10 == 0 {
			script.WriteString("output 20000\n")
		}
	}
	long, r := w.startSession(2*time.Minute, "--project", "demo", "--prompt", script.String(), "--wait")
	if long.Status != "idle" {
		t.Fatalf("long session: %+v", r)
	}
	var short []string
	for i := range 11 {
		s, r := w.startSession(time.Minute, "--project", "demo", "--prompt", fmt.Sprintf("say short %d", i), "--wait")
		if s.Status != "idle" {
			t.Fatalf("session: %+v", r)
		}
		short = append(short, s.SessionID)
	}
	sessions := 12

	ctx := context.Background()
	st, err := w.app.client.GetStatus(ctx, &localv1.GetStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	network, phoneRelay := newCutProxy(t, strings.TrimPrefix(st.RelayUrl, "http://"), 2*rtt)
	dir := t.TempDir()
	root, _ := identity.GenerateKey()
	joinMobile(t, w, "http://"+phoneRelay, dir, root).kill()

	// Launch: the app starts its core and asks for the status, then watches.
	m := startMobileCore(t, dir, root)
	st, err = m.client.GetStatus(ctx, &localv1.GetStatusRequest{})
	if err != nil || !st.Initialized {
		t.Fatalf("status: %v %v", st, err)
	}
	status := time.Since(m.started)
	front, leave := context.WithCancel(ctx)
	scr := watchScreenOf(front, t, m.client)
	// Timed with within, which looks every 10 ms: eventually looks every
	// 200 ms, two thirds of a round trip.
	if within(60*time.Second, scr.has(func(*screen) bool { return true })) < 0 {
		t.Fatal("the first world did not come")
	}
	first := time.Since(m.started)
	complete := func(s *screen) bool {
		if len(s.sessions) < sessions {
			return false
		}
		for _, x := range s.machines {
			if !x.Online || x.Unreachable != "" || x.Syncing || x.Status == nil {
				return false
			}
		}
		return len(s.machines) == 1
	}
	if within(60*time.Second, scr.has(complete)) < 0 {
		t.Fatal("the world did not complete")
	}
	whole := time.Since(m.started)

	// A long conversation opened: projection loaded up to its last event.
	began := time.Now()
	sctx, stop := context.WithCancel(ctx)
	res, err := m.sessions.GetSession(sctx, &sessionv1.GetSessionRequest{SessionId: long.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	events := len(res.GetProjection().GetItems())
	bytes := proto.Size(res)
	opened := time.Since(began)
	stop()

	// The app leaves the front; the phone's network goes away for a minute,
	// while a session is deleted on the Mac; then the app comes back.
	leave()
	m.do("pause")
	// Paused, it listens no more (as Apple asks of a suspended app, whose
	// listening socket iOS may take back without a word): calls are refused.
	pctx, pcancel := context.WithTimeout(ctx, 2*time.Second)
	if _, err := m.client.GetStatus(pctx, &localv1.GetStatusRequest{}); err == nil {
		t.Error("LocalService answered while paused")
	}
	pcancel()
	time.Sleep(3 * time.Second) // iOS suspends the app a few seconds after it left the front
	m.cmd.Process.Signal(syscall.SIGSTOP)
	network.setCut(true)
	gone := short[0]
	if _, err := w.app.sessions.DeleteSession(ctx, &sessionv1.DeleteSessionRequest{SessionId: gone}); err != nil {
		t.Fatal(err)
	}
	sessions--
	away, r := w.startSession(time.Minute, "--project", "demo", "--prompt", "say while the phone was away", "--wait")
	if away.Status != "idle" {
		t.Fatalf("session: %+v", r)
	}
	sessions++
	time.Sleep(65 * time.Second)
	network.setCut(false)
	m.cmd.Process.Signal(syscall.SIGCONT)
	m.do("resume")
	back := time.Now()
	fresh := func(after int, show string) func(s *screen) bool {
		return func(s *screen) bool { return s.resets > after && s.sessions[show] != nil && complete(s) }
	}
	scr.mu.Lock()
	resets := scr.resets
	scr.shownUnreachable = nil
	scr.mu.Unlock()
	front, leave = context.WithCancel(ctx)
	scr.follow(front, t, m.client)
	if within(90*time.Second, scr.has(fresh(resets, away.SessionID))) < 0 {
		m.cmd.Process.Signal(syscall.SIGQUIT) // its goroutines, into its log
		time.Sleep(time.Second)
		t.Fatal("the world after the background did not come")
	}
	resumed := time.Since(back)
	forgotten := within(max(0, 10*time.Second-time.Since(back)), scr.has(func(s *screen) bool { return s.sessions[gone] == nil }))
	if forgotten >= 0 {
		forgotten = time.Since(back)
	}
	// The Mac stayed online: it was never shown as unreachable on the way.
	scr.mu.Lock()
	if len(scr.shownUnreachable) > 0 {
		t.Errorf("after the background, shown unreachable: %v", scr.shownUnreachable)
	}
	scr.mu.Unlock()

	// Back and forth quickly: the app leaves the front while it is still
	// reading the world again, a few times, and stays in front at last. It
	// shows the world, never the Mac unreachable.
	leave()
	m.do("pause")
	scr.mu.Lock()
	scr.shownUnreachable = nil
	scr.mu.Unlock()
	for range 3 {
		m.do("resume")
		quick, gone := context.WithCancel(ctx)
		scr.follow(quick, t, m.client)
		time.Sleep(rtt / 2)
		gone()
		m.do("pause")
	}
	m.do("resume")
	scr.mu.Lock()
	resets = scr.resets
	scr.mu.Unlock()
	front, leave = context.WithCancel(ctx)
	scr.follow(front, t, m.client)
	eventually(t, 30*time.Second, "the world after quick switches", scr.has(fresh(resets, away.SessionID)))
	time.Sleep(time.Second)
	scr.mu.Lock()
	if len(scr.shownUnreachable) > 0 {
		t.Errorf("switching back and forth, shown unreachable: %v", scr.shownUnreachable)
	}
	scr.mu.Unlock()
	leave()

	// A trip to the background of a minute and a half (another app used, and
	// back), while a session starts on the Mac: past the 30–45 s a machine's
	// connection would last unanswered, the connections it had still work.
	m.do("pause")
	time.Sleep(3 * time.Second)
	m.cmd.Process.Signal(syscall.SIGSTOP)
	stopped := time.Now()
	brief, r := w.startSession(time.Minute, "--project", "demo", "--prompt", "say while the phone was away briefly", "--wait")
	if brief.Status != "idle" {
		t.Fatalf("session: %+v", r)
	}
	sessions++
	time.Sleep(time.Until(stopped.Add(90 * time.Second)))
	m.cmd.Process.Signal(syscall.SIGCONT)
	m.do("resume")
	scr.mu.Lock()
	resets = scr.resets
	scr.shownUnreachable = nil
	scr.mu.Unlock()
	front, leave = context.WithCancel(ctx)
	scr.follow(front, t, m.client)
	briefly := within(30*time.Second, scr.has(fresh(resets, brief.SessionID)))
	time.Sleep(time.Second)
	scr.mu.Lock()
	if len(scr.shownUnreachable) > 0 {
		t.Errorf("after 90 s in the background, shown unreachable: %v", scr.shownUnreachable)
	}
	scr.mu.Unlock()
	leave()

	// The app is closed from the switcher (it left the front first), a
	// session is deleted on the Mac, and the app launched again: the screen
	// still holds what it showed (the app keeps it), and loses the deleted one.
	leave2, stop2 := context.WithCancel(ctx)
	scr.follow(leave2, t, m.client)
	stop2()
	m.do("pause")
	m.kill()
	gone2 := short[1]
	if _, err := w.app.sessions.DeleteSession(ctx, &sessionv1.DeleteSessionRequest{SessionId: gone2}); err != nil {
		t.Fatal(err)
	}
	sessions--
	m = startMobileCore(t, dir, root)
	launched := time.Now()
	scr.mu.Lock()
	resets = scr.resets
	scr.mu.Unlock()
	scr.follow(ctx, t, m.client)
	relaunched := within(60*time.Second, scr.has(func(s *screen) bool { return fresh(resets, away.SessionID)(s) && s.sessions[gone2] == nil }))
	if relaunched >= 0 {
		relaunched = time.Since(launched)
	}

	round := func(d time.Duration) string {
		if d < 0 {
			return "never"
		}
		return fmt.Sprintf("%5.1f round trips (%v)", float64(d)/float64(rtt), d.Round(10*time.Millisecond))
	}
	t.Logf("status at launch             %s", round(status))
	t.Logf("first world                  %s", round(first))
	t.Logf("world complete               %s", round(whole))
	t.Logf("long conversation opened     %s, %d events, %d KB", round(opened), events, bytes>>10)
	t.Logf("world after background       %s", round(resumed))
	t.Logf("deleted meanwhile, forgotten %s", round(forgotten))
	t.Logf("world after 90 s away        %s", round(briefly))
	t.Logf("relaunched, deleted gone     %s", round(relaunched))
	// The floor: TCP, TLS and the WebSocket upgrade to the relay (3), the
	// end-to-end handshake and one call through it to the Mac, as far
	// again behind it (2 each), at the first launch after the relay's list
	// (1), as this core never saw the Mac online; after 90 s away, a ping
	// on the relay connection kept (1) and the call.
	for _, c := range []struct {
		what string
		took time.Duration
		max  float64
	}{
		{"status at launch", status, 0.2},
		{"world complete", whole, 9},
		{"long conversation opened", opened, 3},
		{"world after background", resumed, 8.5},
		{"deleted session forgotten after the background", forgotten, 8.5},
		{"world after 90 s away", briefly, 3.5},
		{"deleted session forgotten after a relaunch", relaunched, 10},
	} {
		if c.took < 0 || float64(c.took) > c.max*float64(rtt) {
			t.Errorf("%s: %s, want at most %.1f round trips", c.what, round(c.took), c.max)
		}
	}
}

// TestMobileArchiveGraceUndoAndDeferredCleanup exercises interactive archiving
// from a paired phone over the relay: archiving commits state immediately while
// deferring destructive cleanup until after the Undo grace window, so Undo is
// lossless and post-grace worktree retention streams back over Watch.
func TestMobileArchiveGraceUndoAndDeferredCleanup(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	w := newOwnerMac(t, []string{"HERMESH_FAKE_PROVIDERS=1"}, &localv1.GrantSpec{})
	if err := os.WriteFile(filepath.Join(w.repo, ".gitignore"), []byte("node_modules/\n.env*\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", ".gitignore"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-m", "ignore"}} {
		if out, err := exec.Command("git", append([]string{"-C", w.repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	st, err := w.app.client.GetStatus(ctx, &localv1.GetStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	root, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	phone := joinMobile(t, w, st.RelayUrl, t.TempDir(), root)
	phoneScreen := watchScreenOf(ctx, t, phone.client)

	undoSess, r := w.startSession(time.Minute, "--wait", "--prompt", "write undo.txt v1\nsay ready")
	if r.code != 0 {
		t.Fatalf("start undo session: %+v", r)
	}
	keptSess, r := w.startSession(time.Minute, "--wait", "--prompt", "write kept.txt v1\nsay ready")
	if r.code != 0 {
		t.Fatalf("start kept session: %+v", r)
	}
	undoID, keptID := undoSess.SessionID, keptSess.SessionID

	eventually(t, 15*time.Second, "phone sees both idle sessions", phoneScreen.has(func(s *screen) bool {
		return s.sessions[undoID].GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_IDLE &&
			s.sessions[keptID].GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_IDLE
	}))

	// Populate regenerable cache + TMPDIR on undoID, and a non-regenerable local file on keptID.
	cacheFile := filepath.Join(w.worktree(undoID), "node_modules", "pkg", "index.js")
	if err := os.MkdirAll(filepath.Dir(cacheFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cacheFile, []byte("cached-bundle"), 0o644); err != nil {
		t.Fatal(err)
	}
	undoTmp := filepath.Join(filepath.Dir(filepath.Dir(w.worktree(undoID))), "sessions", undoID, "tmp", "keep.tmp")
	if err := os.MkdirAll(filepath.Dir(undoTmp), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(undoTmp, []byte("tmp-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	localEnv := filepath.Join(w.worktree(keptID), ".env.local")
	if err := os.WriteFile(localEnv, []byte("API_SECRET=1"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Archive from phone with a 2s Undo grace window, then Undo before expiry:
	// state flips immediately, and neither node_modules nor TMPDIR is destroyed.
	archRes, err := phone.sessions.UpdateSession(ctx, &sessionv1.UpdateSessionRequest{
		SessionId: undoID, HasArchived: true, Archived: true, ArchiveGraceSeconds: 2,
	})
	if err != nil {
		t.Fatalf("phone archive with grace: %v", err)
	}
	if archRes.GetSession().GetStatus() != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED ||
		!archRes.GetSession().GetWorkspaceStrategy().GetArchiveCleanupPending() {
		t.Fatalf("expected archived with pending cleanup, got %+v", archRes.GetSession())
	}
	if _, err := os.Stat(cacheFile); err != nil {
		t.Fatalf("worktree cache removed before Undo grace elapsed: %v", err)
	}

	if _, err := phone.sessions.UpdateSession(ctx, &sessionv1.UpdateSessionRequest{
		SessionId: undoID, HasArchived: true, Archived: false,
	}); err != nil {
		t.Fatalf("phone undo archive: %v", err)
	}
	time.Sleep(2400 * time.Millisecond)
	if b, err := os.ReadFile(cacheFile); err != nil || string(b) != "cached-bundle" {
		t.Fatalf("worktree cache lost after Undo: %q %v", b, err)
	}
	if b, err := os.ReadFile(undoTmp); err != nil || string(b) != "tmp-data" {
		t.Fatalf("TMPDIR file lost after Undo: %q %v", b, err)
	}
	eventually(t, 10*time.Second, "phone sees undone session back to idle", phoneScreen.has(func(s *screen) bool {
		return s.sessions[undoID].GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_IDLE
	}))

	// 2. Archive both sessions with a 1s grace window and let cleanup run:
	// undoID's clean worktree is released; keptID preserves .env.local and pushes WorktreeKept=true to phone Watch.
	for _, id := range []string{undoID, keptID} {
		if _, err := phone.sessions.UpdateSession(ctx, &sessionv1.UpdateSessionRequest{
			SessionId: id, HasArchived: true, Archived: true, ArchiveGraceSeconds: 1,
		}); err != nil {
			t.Fatalf("phone archive %s: %v", id, err)
		}
	}
	eventually(t, 15*time.Second, "phone Watch receives deferred cleanup outcomes", phoneScreen.has(func(s *screen) bool {
		u, k := s.sessions[undoID], s.sessions[keptID]
		return u.GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED &&
			!u.GetWorkspaceStrategy().GetArchiveCleanupPending() &&
			!u.GetWorkspaceStrategy().GetWorktreeKept() &&
			k.GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED &&
			!k.GetWorkspaceStrategy().GetArchiveCleanupPending() &&
			k.GetWorkspaceStrategy().GetWorktreeKept()
	}))
	if _, err := os.Stat(w.worktree(undoID)); !os.IsNotExist(err) {
		t.Fatalf("expected clean worktree released after grace, got err=%v", err)
	}
	if b, err := os.ReadFile(localEnv); err != nil || string(b) != "API_SECRET=1" {
		t.Fatalf("expected kept worktree .env.local intact, got %q %v", b, err)
	}
}
