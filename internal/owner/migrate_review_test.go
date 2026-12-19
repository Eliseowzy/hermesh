package owner

// Regression tests for the defects found in the review of PR #128; the original
// probe's name is kept.

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	kstore "github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/relay"
)

func rvStart(t *testing.T, ctx context.Context, o *Owner, m *machine.Machine, prompt string) (string, string) {
	t.Helper()
	pm, err := o.dialRemoteSessionMachine(ctx, m.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	st, err := pm.Session.StartSession(ctx, &sessionv1.StartSessionRequest{
		CommandId: "rv_start_" + prompt, ProjectId: "hermesh", Title: "rv", InitialPrompt: prompt,
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: "scripted-1"},
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	p := waitOwnerSessionIdle(t, m, st.Session.SessionId)
	return st.Session.SessionId, p.Session.GetWorkspaceStrategy().GetWorktreePath()
}

func rvMigrate(t *testing.T, ctx context.Context, o *Owner, req *localv1.MigrateSessionRequest) *localv1.MigrateSessionProgress {
	t.Helper()
	var last *localv1.MigrateSessionProgress
	if err := o.MigrateSession(ctx, req, func(p *localv1.MigrateSessionProgress) error { last = p; return nil }); err != nil {
		t.Fatalf("MigrateSession: %v", err)
	}
	return last
}

// O1: the whole path, relay included, with one 3 MiB file that does not compress (a photo, an archive, a build).
func TestReviewOwner_ThreeMiBBinaryFailsEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	o, machA, machB, _, _ := setupTwoMachineE2E(t)
	sessA, wtA := rvStart(t, ctx, o, machA, "say hi")

	for _, tc := range []struct {
		name string
		size int
	}{{"200 KiB", 200 << 10}, {"3 MiB", 3 << 20}} {
		b := make([]byte, tc.size)
		_, _ = rand.Read(b)
		if err := os.WriteFile(filepath.Join(wtA, "screenshot.png"), b, 0o644); err != nil {
			t.Fatal(err)
		}
		// Only look at the outcome of the transfer: ask for a dry decision first is not possible, so migrate for real.
		if tc.size < 1<<20 {
			continue // the small case is what the PR's own tests cover; keep the session for the large one
		}
		last := rvMigrate(t, ctx, o, &localv1.MigrateSessionRequest{SourceSessionId: sessA, TargetMachineId: machB.MachineID(), TargetProjectId: "hermesh"})
		t.Logf("%s untracked binary: phase=%s error=%q", tc.name, last.GetPhase(), last.GetError())
		if last.GetPhase() != localv1.MigrationPhase_MIGRATION_PHASE_COMPLETED {
			t.Errorf("a session with one %s incompressible file cannot be migrated: %s", tc.name, last.GetError())
		}
	}
}

// O2: both machines have a project called "hermesh"; on the target it is a different repository.
func TestReviewOwner_SameProjectNameDifferentRepository(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	o, machA, machB, _, _ := setupTwoMachineE2E(t)

	other := filepath.Join(t.TempDir(), "unrelated")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.name", "x"}, {"config", "user.email", "x@example.com"},
		{"remote", "add", "origin", "https://github.com/someone-else/another-product.git"}} {
		runGitCmd(t, other, args...)
	}
	_ = os.WriteFile(filepath.Join(other, "billing.py"), []byte("# another product\n"), 0o644)
	runGitCmd(t, other, "add", "-A")
	runGitCmd(t, other, "commit", "-q", "-m", "another product")
	if err := machB.Sessions().SyncWorkspace("hermesh", other, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "another product", nil); err != nil {
		t.Fatal(err)
	}
	before := strings.TrimSpace(runGitCmd(t, other, "count-objects", "-v"))

	sessA, wtA := rvStart(t, ctx, o, machA, "say hi")
	_ = os.WriteFile(filepath.Join(wtA, "notes.txt"), []byte("note\n"), 0o644)

	// No target project given: the owner resolves it (owner/migrate.go:325), as the desktop's drag does.
	var last *localv1.MigrateSessionProgress
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		last = rvMigrate(t, ctx, o, &localv1.MigrateSessionRequest{SourceSessionId: sessA, TargetMachineId: machB.MachineID()})
		if last.GetPhase() != localv1.MigrationPhase_MIGRATION_PHASE_FAILED || !strings.Contains(last.GetError(), "does not have this project") {
			break
		}
		time.Sleep(300 * time.Millisecond) // the owner's project list may not have both machines yet
	}
	lp, lpErr := o.ListProjects(ctx, "")
	for _, p := range lp.GetProjects() {
		t.Logf("owner sees project machine=%s id=%s remote=%q root=%.8s", p.MachineId, p.ProjectId, p.GetRepoIdentity().GetCanonicalRemote(), p.GetRepoIdentity().GetRootCommit())
	}
	t.Logf("ListProjects err=%v; resolve(A->B)=%q", lpErr, o.resolveTargetProjectID(ctx, machA.MachineID(), "hermesh", machB.MachineID()))
	t.Logf("phase=%s error=%q new=%s", last.GetPhase(), last.GetError(), last.GetNewSessionId())
	if last.GetPhase() == localv1.MigrationPhase_MIGRATION_PHASE_COMPLETED {
		wts, _ := exec.Command("git", "-C", other, "worktree", "list").Output()
		files, _ := exec.Command("git", "-C", other, "log", "--all", "--format=%s").Output()
		t.Logf("unrelated repository on the target now: objects before=%q\nworktrees:\n%scommit subjects reachable: %q", before, wts, strings.ReplaceAll(strings.TrimSpace(string(files)), "\n", " | "))
		t.Errorf("the session of github.com/.../hermesh was migrated into a different repository because the project ids match")
	}
}

// INTERRUPT_NOW holds the source queue before migrating; if migration fails before commit,
// the source queue must be resumed instead of staying stuck held.
func TestReview2_InterruptNowResumesQueueOnFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	o, machA, machB, _, _ := setupTwoMachineE2E(t)

	sessA, _ := rvStart(t, ctx, o, machA, "say initial")
	pmA, err := o.dialRemoteSessionMachine(ctx, machA.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pmA.Session.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{
		CommandId: "long_turn", SessionId: sessA, Text: "sleep 30000",
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p, _ := pmA.Session.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sessA})
		if p.GetProjection().GetSession().GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_RUNNING {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := pmA.Session.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{
		CommandId: "queued_turn", SessionId: sessA, Text: "say queued-after-fail",
		Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE,
	}); err != nil {
		t.Fatal(err)
	}

	// Ask to migrate to a non-existent target project so PrepareMigrationTarget fails
	// right after INTERRUPT_NOW interrupted and held the source queue.
	last := rvMigrate(t, ctx, o, &localv1.MigrateSessionRequest{
		SourceSessionId: sessA,
		TargetMachineId: machB.MachineID(),
		TargetProjectId: "nonexistent_project",
		RunningPolicy:   localv1.MigrationRunningPolicy_MIGRATION_RUNNING_POLICY_INTERRUPT_NOW,
	})
	if last.GetPhase() != localv1.MigrationPhase_MIGRATION_PHASE_FAILED {
		t.Fatalf("expected failed migration, got %s (%s)", last.GetPhase(), last.GetError())
	}

	// Source queue should resume and complete the queued turn.
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		p, err := pmA.Session.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sessA})
		s := p.GetProjection().GetSession()
		if err == nil && s != nil && !s.QueueHeld && s.QueuedRunCount == 0 && s.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	p, _ := pmA.Session.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sessA})
	s := p.GetProjection().GetSession()
	t.Fatalf("source queue stayed stuck after failed INTERRUPT_NOW migration: status=%s held=%v queued=%d",
		s.GetStatus(), s.GetQueueHeld(), s.GetQueuedRunCount())
}

type rv4Proxy struct {
	ln     net.Listener
	target string
	mu     sync.Mutex
	conns  []net.Conn
	holdUp atomic.Bool
	down   atomic.Bool
}

func newRv4Proxy(t *testing.T, target string) *rv4Proxy {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &rv4Proxy{ln: ln, target: strings.TrimPrefix(target, "http://")}
	t.Cleanup(func() { _ = ln.Close(); p.cut() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			if p.down.Load() {
				_ = c.Close()
				continue
			}
			up, err := net.Dial("tcp", p.target)
			if err != nil {
				_ = c.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, c, up)
			p.mu.Unlock()
			go func() { _, _ = io.Copy(c, up); _ = c.Close() }()
			go func() {
				buf := make([]byte, 32<<10)
				for {
					n, err := c.Read(buf)
					if n > 0 {
						for p.holdUp.Load() && !p.down.Load() {
							time.Sleep(2 * time.Millisecond)
						}
						if p.down.Load() {
							break
						}
						if _, wErr := up.Write(buf[:n]); wErr != nil {
							break
						}
					}
					if err != nil {
						break
					}
				}
				_ = up.Close()
			}()
		}
	}()
	return p
}

func (p *rv4Proxy) url() string { return "http://" + p.ln.Addr().String() }
func (p *rv4Proxy) cut() {
	p.down.Store(true)
	p.mu.Lock()
	for _, c := range p.conns {
		_ = c.Close()
	}
	p.conns = nil
	p.mu.Unlock()
}
func (p *rv4Proxy) restore() { p.holdUp.Store(false); p.down.Store(false) }

func rv4Setup(t *testing.T) (o *Owner, machA, machB *machine.Machine, proxyB *rv4Proxy) {
	t.Helper()
	dir := t.TempDir()
	origin, repoA, repoB := filepath.Join(dir, "origin.git"), filepath.Join(dir, "repoA"), filepath.Join(dir, "repoB")
	_ = os.MkdirAll(origin, 0o755)
	runGitCmd(t, origin, "init", "--bare", "-b", "main", "-q")
	runGitCmd(t, dir, "clone", "-q", origin, repoA)
	runGitCmd(t, repoA, "checkout", "-B", "main")
	runGitCmd(t, repoA, "config", "user.name", "Tester")
	runGitCmd(t, repoA, "config", "user.email", "tester@hermesh.local")
	_ = os.WriteFile(filepath.Join(repoA, "app.go"), []byte("package app\n"), 0o644)
	runGitCmd(t, repoA, "add", ".")
	runGitCmd(t, repoA, "commit", "-q", "-m", "initial")
	runGitCmd(t, repoA, "push", "-q", "-u", "origin", "HEAD:main")
	runGitCmd(t, dir, "clone", "-q", origin, repoB)
	runGitCmd(t, repoB, "config", "user.name", "Tester")
	runGitCmd(t, repoB, "config", "user.email", "tester@hermesh.local")

	st, err := relay.OpenStore(filepath.Join(dir, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	root, _ := identity.GenerateKey()
	rootPub := identity.MarshalPublicKey(root.Public())
	ownerID := identity.OwnerID(rootPub)
	rc, err := identity.Sign(&identityv1.RootCert{OwnerId: ownerID, Version: 1, IssuedAt: timestamppb.Now(), RootKeys: []*identityv1.RootKey{{PublicKey: rootPub, Label: "root"}}}, root)
	if err != nil {
		t.Fatal(err)
	}
	chain := &identityv1.RootChain{Certs: []*identityv1.Signed{rc}}
	devKey, _ := identity.GenerateKey()
	devCert, err := identity.Sign(&identityv1.OwnerDeviceCert{OwnerId: ownerID, DevicePublicKey: identity.MarshalPublicKey(devKey.Public()), Label: "OwnerDesktop", IssuedAt: timestamppb.Now()}, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveClaim(ownerID, chain, devCert); err != nil {
		t.Fatal(err)
	}
	rs, err := relay.New(relay.Config{Backend: st})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rs.Close() })
	srv := httptest.NewServer(rs.Handler())
	t.Cleanup(srv.Close)
	proxyB = newRv4Proxy(t, srv.URL)

	startMachine := func(name, repo, relayURL string) *machine.Machine {
		m, err := machine.Open(machine.Config{DataDir: filepath.Join(dir, "m_"+name), TestRelayOnly: true, Drivers: map[string]runtime.Driver{"scripted": scripted.NewDriver()}})
		if err != nil {
			t.Fatal(err)
		}
		mCert, err := identity.Sign(&identityv1.MachineCert{OwnerId: ownerID, MachineId: m.MachineID(), MachinePublicKey: m.PublicKeySPKI(), IssuedAt: timestamppb.Now()}, root)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.PutMachineCert(ownerID, m.MachineID(), mCert); err != nil {
			t.Fatal(err)
		}
		if err := m.Install(ownerID, relayURL, chain, mCert); err != nil {
			t.Fatal(err)
		}
		if err := m.Sessions().SyncWorkspace("hermesh", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "Hermesh", nil); err != nil {
			t.Fatal(err)
		}
		mCtx, mCancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); _ = m.Run(mCtx) }()
		t.Cleanup(func() { mCancel(); <-done; m.Close() })
		return m
	}
	machA = startMachine("mac-local", repoA, srv.URL)
	machB = startMachine("cloud-vps", repoB, proxyB.url())

	d, err := Open(Config{DataDir: filepath.Join(dir, "owner"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	o = d.owner()
	if err := o.saveIdentity(ownerID, srv.URL, rootPub, chain, devKey, devCert, ""); err != nil {
		t.Fatal(err)
	}
	rv4WaitReachable(t, o, machA.MachineID(), machB.MachineID())
	return o, machA, machB, proxyB
}

func rv4WaitReachable(t *testing.T, o *Owner, ids ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, id := range ids {
		for {
			if ctx.Err() != nil {
				t.Fatalf("machine %s not reachable", id)
			}
			if _, err := o.dialRemoteSessionMachine(ctx, id); err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
}

func rv4MovedCopy(m *machine.Machine, from string) *sessionv1.Session {
	list, _ := m.Sessions().Store().ListSessions("", true, 100)
	for _, s := range list {
		if s.GetLineage().GetMigratedFromSessionId() == from {
			return s
		}
	}
	return nil
}

// R4-1: target commits and its network drops before the reply gets out.
// Owner must NOT unfreeze the source while outcome is unknown, and once the target
// reconnects Owner must reconcile and finalize the source with zero lost turns.
func TestReview4Owner_TargetDropsRightAfterItCommitted(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	o, machA, machB, proxyB := rv4Setup(t)
	sessA, _ := rvStart(t, ctx, o, machA, "write notes.txt first-turn-on-A")

	go func() {
		for ctx.Err() == nil {
			if rv4MovedCopy(machB, sessA) != nil {
				proxyB.cut()
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	_ = o.MigrateSession(ctx, &localv1.MigrateSessionRequest{SourceSessionId: sessA, TargetMachineId: machB.MachineID(), TargetProjectId: "hermesh"},
		func(p *localv1.MigrateSessionProgress) error {
			if p.Phase == localv1.MigrationPhase_MIGRATION_PHASE_RESTORING {
				proxyB.holdUp.Store(true)
			}
			return nil
		})

	copyB := rv4MovedCopy(machB, sessA)
	if copyB == nil {
		t.Skip("target did not commit before its link was cut")
	}
	if _, recErr := machA.Sessions().Store().SessionMigration(sessA, kstore.MigrationSource); recErr != nil {
		t.Fatalf("source was unfrozen while target outcome was unknown: %v", recErr)
	}
	pmA, err := o.dialRemoteSessionMachine(ctx, machA.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	if _, sendErr := pmA.Session.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{
		CommandId: "after_unknown", SessionId: sessA, Text: "write only-on-A.txt nope",
	}); sendErr == nil {
		t.Fatalf("source accepted a new turn while commit outcome was unknown (split brain)")
	}

	// Target comes back: Owner reconciles and finalizes source automatically.
	proxyB.restore()
	rv4WaitReachable(t, o, machB.MachineID())
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		_, _ = o.ListSessions(ctx, &localv1.ListSessionsRequest{})
		if p, _ := machA.Sessions().Store().Projection(sessA); p.Session.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	pa, _ := machA.Sessions().Store().Projection(sessA)
	pb, _ := machB.Sessions().Store().Projection(copyB.SessionId)
	if pa.Session.Status != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED || pa.Session.GetLineage().GetMigratedToSessionId() != copyB.SessionId {
		t.Fatalf("source did not reconcile to ARCHIVED -> %s: status=%s migrated_to=%q",
			copyB.SessionId, pa.Session.Status, pa.Session.GetLineage().GetMigratedToSessionId())
	}
	if len(pa.Runs) != len(pb.Runs) {
		t.Fatalf("turn count diverged after reconciliation: A=%d B=%d", len(pa.Runs), len(pb.Runs))
	}
}

func rv5Phase(p *localv1.MigrateSessionProgress) string {
	return strings.TrimPrefix(p.GetPhase().String(), "MIGRATION_PHASE_")
}

func rv5Frozen(m *machine.Machine, sid string) bool {
	_, err := m.Sessions().Store().SessionMigration(sid, kstore.MigrationSource)
	return err == nil
}

// R5-2 & R5-6: target commits and drops (user sees full pause explanation, not just
// "unexpected EOF"); user abandons while target is away and keeps working on source;
// when target returns, Owner refuses to archive diverged source AND keeps source visible
// in ListSessions.
func TestReview5Owner_AbandonWhileTheTargetIsAway(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	o, machA, machB, proxyB := rv4Setup(t)
	sessA, _ := rvStart(t, ctx, o, machA, "write notes.txt first-turn-on-A")
	go func() {
		for ctx.Err() == nil {
			if rv4MovedCopy(machB, sessA) != nil {
				proxyB.cut()
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	var last *localv1.MigrateSessionProgress
	_ = o.MigrateSession(ctx, &localv1.MigrateSessionRequest{SourceSessionId: sessA, TargetMachineId: machB.MachineID(), TargetProjectId: "hermesh"},
		func(p *localv1.MigrateSessionProgress) error {
			if p.Phase == localv1.MigrationPhase_MIGRATION_PHASE_RESTORING {
				proxyB.holdUp.Store(true)
			}
			last = p
			return nil
		})
	copyB := rv4MovedCopy(machB, sessA)
	if copyB == nil {
		t.Skip("target did not commit before its link was cut")
	}
	if !strings.Contains(last.GetError(), "paused") || !strings.Contains(last.GetError(), "reconnect") {
		t.Errorf("user-facing error message lost pause/reconnect explanation: %q", last.GetError())
	}

	pmA, err := o.dialRemoteSessionMachine(ctx, machA.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	pa, _ := pmA.Session.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sessA})
	lin := pa.GetProjection().GetSession().GetLineage()
	if _, err := o.AbortSessionMigration(ctx, &sessionv1.AbortSessionMigrationRequest{SessionId: sessA, MigrationId: lin.GetPendingMigrationId()}); err != nil {
		t.Fatalf("AbortSessionMigration while target away: %v", err)
	}
	if _, err := pmA.Session.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{
		CommandId: "after_abandon", SessionId: sessA, Text: "write only-on-A.txt work-after-abandoning",
	}); err != nil {
		t.Fatalf("dispatch after abandon: %v", err)
	}
	waitOwnerSessionIdle(t, machA, sessA)

	proxyB.restore()
	rv4WaitReachable(t, o, machB.MachineID())
	deadline := time.Now().Add(10 * time.Second)
	srcListed := false
	for time.Now().Before(deadline) {
		ls, _ := o.ListSessions(ctx, &localv1.ListSessionsRequest{})
		srcListed = false
		for _, s := range ls.GetSessions() {
			if s.SessionId == sessA {
				srcListed = true
			}
		}
		if srcListed {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	paS, _ := machA.Sessions().Store().Projection(sessA)
	if paS.Session.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
		t.Fatalf("diverged source session was archived after target returned")
	}
	if !srcListed {
		t.Fatalf("diverged live source session was hidden from Owner.ListSessions")
	}
}

// R5-5 E2E: two concurrent moves of the same session — one wins and the loser's cleanup
// does not abort the winner.
func TestReview5Owner_TwoMovesOfOneSessionAtOnce(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	o, machA, machB, _ := rv4Setup(t)
	for i := 0; i < 4; i++ {
		sessA, _ := rvStart(t, ctx, o, machA, fmt.Sprintf("write notes-%d.txt first-turn-on-A", i))
		var wg sync.WaitGroup
		lasts := make([]*localv1.MigrateSessionProgress, 2)
		for k := 0; k < 2; k++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = o.MigrateSession(ctx, &localv1.MigrateSessionRequest{
					MigrationId:     fmt.Sprintf("mig_twice_%d_%d", i, k),
					SourceSessionId: sessA,
					TargetMachineId: machB.MachineID(),
					TargetProjectId: "hermesh",
				}, func(p *localv1.MigrateSessionProgress) error {
					lasts[k] = p
					return nil
				})
			}()
		}
		wg.Wait()
		if rv5Phase(lasts[0]) != "COMPLETED" && rv5Phase(lasts[1]) != "COMPLETED" {
			t.Fatalf("attempt %d: both concurrent moves failed: %s (%s) | %s (%s)",
				i, rv5Phase(lasts[0]), lasts[0].GetError(), rv5Phase(lasts[1]), lasts[1].GetError())
		}
	}
}

// R5-1: cancelling during RESTORING while the target's remote stalls on upstream fetch
// must never leave two live copies (target Commit and Abort are serialized and upstream
// fetch happens only after the DB commit).
func TestReview5Owner_CancelWhileTheTargetFetchesTheUpstream(t *testing.T) {
	ctx, cancelAll := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancelAll()
	o, machA, machB, _ := rv4Setup(t)
	sessA, wtA := rvStart(t, ctx, o, machA, "write notes.txt first-turn-on-A")
	runGitCmd(t, wtA, "push", "-q", "-u", "origin", "HEAD")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				<-ctx.Done()
				_ = conn.Close()
			}(c)
		}
	}()
	wsB, err := machB.Sessions().Store().Workspace("hermesh")
	if err != nil {
		t.Fatal(err)
	}
	originB := strings.TrimSpace(func() string {
		out, _ := exec.Command("git", "-C", wsB.Path, "remote", "get-url", "origin").Output()
		return string(out)
	}())
	defer func() { _ = exec.Command("git", "-C", wsB.Path, "remote", "set-url", "origin", originB).Run() }()

	mctx, cancel := context.WithCancel(ctx)
	var once sync.Once
	_ = o.MigrateSession(mctx, &localv1.MigrateSessionRequest{
		SourceSessionId: sessA, TargetMachineId: machB.MachineID(), TargetProjectId: "hermesh",
	}, func(p *localv1.MigrateSessionProgress) error {
		if p.Phase == localv1.MigrationPhase_MIGRATION_PHASE_RESTORING {
			once.Do(func() {
				_ = exec.Command("git", "-C", wsB.Path, "remote", "set-url", "origin", "http://"+ln.Addr().String()+"/x.git").Run()
				time.AfterFunc(1500*time.Millisecond, cancel)
			})
		}
		return nil
	})
	cancel()
	time.Sleep(1500 * time.Millisecond)

	copyB := rv4MovedCopy(machB, sessA)
	pa, _ := machA.Sessions().Store().Projection(sessA)
	if copyB != nil {
		if _, wtErr := os.Stat(copyB.GetWorkspaceStrategy().GetWorktreePath()); wtErr != nil {
			t.Fatalf("committed target copy lost its worktree: %v", wtErr)
		}
		if pa.Session.Status != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED && !rv5Frozen(machA, sessA) {
			t.Fatalf("two live copies after cancel during upstream fetch: source status=%s frozen=%v", pa.Session.Status, rv5Frozen(machA, sessA))
		}
	}
}

func rv6Rand(t *testing.T, path string, n int) {
	t.Helper()
	b := make([]byte, n)
	_, _ = rand.Read(b)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// R6-4: round 5's "abandon while the target is away", for a session that had no turn yet
// when it was moved: its migrated_from_run_count of 0 is a count like any other, and the
// turn the source did after the abandon keeps it listed and unarchived.
func TestReview6Owner_AbandonAnEmptySessionWhileTheTargetIsAway(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	o, machA, machB, proxyB := rv4Setup(t)
	pmA, err := o.dialRemoteSessionMachine(ctx, machA.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	st, err := pmA.Session.StartSession(ctx, &sessionv1.StartSessionRequest{CommandId: "rv6_empty", ProjectId: "hermesh", Title: "rv",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: "scripted-1"}})
	if err != nil {
		t.Fatalf("StartSession without a first message: %v", err)
	}
	sessA := st.Session.SessionId
	waitOwnerSessionIdle(t, machA, sessA)
	go func() {
		for ctx.Err() == nil {
			if rv4MovedCopy(machB, sessA) != nil {
				proxyB.cut()
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	var last *localv1.MigrateSessionProgress
	_ = o.MigrateSession(ctx, &localv1.MigrateSessionRequest{SourceSessionId: sessA, TargetMachineId: machB.MachineID(), TargetProjectId: "hermesh"},
		func(p *localv1.MigrateSessionProgress) error {
			if p.Phase == localv1.MigrationPhase_MIGRATION_PHASE_RESTORING {
				proxyB.holdUp.Store(true)
			}
			last = p
			return nil
		})
	copyB := rv4MovedCopy(machB, sessA)
	if copyB == nil {
		t.Skipf("the target did not commit before its link was cut (move ended %s %q)", last.GetPhase(), last.GetError())
	}
	t.Logf("move of a session with no turn yet: phase=%s %q; the target copy records migrated_from_run_count=%d", strings.TrimPrefix(last.GetPhase().String(), "MIGRATION_PHASE_"), last.GetError(), copyB.GetLineage().GetMigratedFromRunCount())
	ab, abErr := o.AbortSessionMigration(ctx, &sessionv1.AbortSessionMigrationRequest{SessionId: sessA})
	t.Logf("\"Abandon move\" with the target unreachable: err=%v committed_session=%q", abErr, ab.GetCommittedSessionId())
	if _, err := pmA.Session.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{CommandId: "after_abandon", SessionId: sessA, Text: "write only-on-A.txt work-after-abandoning"}); err != nil {
		t.Logf("the source refuses new work: %v (no split)", err)
		return
	}
	waitOwnerSessionIdle(t, machA, sessA)
	proxyB.restore()
	rv4WaitReachable(t, o, machB.MachineID())
	var listed []string
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		ls, _ := o.ListSessions(ctx, &localv1.ListSessionsRequest{})
		listed = listed[:0]
		for _, s := range ls.GetSessions() {
			if s.SessionId == sessA || s.SessionId == copyB.SessionId {
				which := "source"
				if s.SessionId == copyB.SessionId {
					which = "target copy"
				}
				listed = append(listed, which+"("+strings.TrimPrefix(s.Status.String(), "SESSION_STATUS_")+")")
			}
		}
		time.Sleep(400 * time.Millisecond)
	}
	paS, _ := machA.Sessions().Store().Projection(sessA)
	pbS, _ := machB.Sessions().Store().Projection(copyB.SessionId)
	t.Logf("12 s after the target is back: source status=%s turns=%d migrated_to=%q | target copy status=%s turns=%d", strings.TrimPrefix(paS.Session.Status.String(), "SESSION_STATUS_"), len(paS.Runs), paS.Session.GetLineage().GetMigratedToSessionId(), strings.TrimPrefix(pbS.Session.Status.String(), "SESSION_STATUS_"), len(pbS.Runs))
	t.Logf("the owner's session list shows: %v", listed)
	srcListed := false
	for _, l := range listed {
		srcListed = srcListed || strings.HasPrefix(l, "source")
	}
	if paS.Session.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED || !srcListed {
		t.Errorf("the source did a turn after the user abandoned the move (%d turns against the target copy's %d), and is archived or hidden: status=%s, listed=%v", len(paS.Runs), len(pbS.Runs), paS.Session.Status, listed)
	}
}

// R6-3a: the device that started a move is gone after the source took its snapshot.
// From another device the user presses "Abandon move" at once.
func TestReview6Owner_AbandonAMoveItsDeviceLeftBehind(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	o, machA, machB, _ := rv4Setup(t)
	sid, _ := rvStart(t, ctx, o, machA, "write note.txt hello")
	pmA, _ := o.dialRemoteSessionMachine(ctx, machA.MachineID())
	pmB, _ := o.dialRemoteSessionMachine(ctx, machB.MachineID())
	dry, err := pmA.Session.PrepareMigrationSnapshot(ctx, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "mig_left", SessionId: sid, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	tgt, err := pmB.Session.PrepareMigrationTarget(ctx, &sessionv1.PrepareMigrationTargetRequest{MigrationId: "mig_left", TargetProjectId: "hermesh", IsGitRepo: true, SourceSessionId: sid, BaseCandidates: dry.BaseCandidates})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pmA.Session.PrepareMigrationSnapshot(ctx, &sessionv1.PrepareMigrationSnapshotRequest{MigrationId: "mig_left", SessionId: sid, HaveOids: tgt.HaveOids, TargetMachineId: machB.MachineID()}); err != nil {
		t.Fatal(err)
	}
	if _, err := pmA.Session.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{CommandId: "paused", SessionId: sid, Text: "say hello"}); err == nil {
		t.Fatal("the source is not paused after its snapshot")
	}
	ab, abErr := o.AbortSessionMigration(ctx, &sessionv1.AbortSessionMigrationRequest{SessionId: sid, MigrationId: "mig_left"})
	_, sendErr := pmA.Session.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{CommandId: "after", SessionId: sid, Text: "say back to work"})
	_, tgtErr := machB.Sessions().Store().Migration("mig_left", kstore.MigrationTarget)
	t.Logf("abandon: err=%v committed=%q; a message to the source right after: %v; the target still holds the move: %v", abErr, ab.GetCommittedSessionId(), sendErr, tgtErr == nil)
	if abErr != nil || sendErr != nil || tgtErr == nil {
		t.Errorf("abandoning a move its device left behind did not free the session and clear the target")
	}
}

// R6-3b: "Abandon move" is offered for any move this device is not driving, so it can be
// pressed on a second device while the first one's move is healthy and in flight. What
// the second device's owner does is replayed here at many moments of real moves.
func TestReview6Owner_AnotherDeviceAbandonsAMoveInFlight(t *testing.T) {
	ctx, cancelAll := context.WithTimeout(context.Background(), 170*time.Second)
	defer cancelAll()
	o, machA, machB, _ := rv4Setup(t)
	pmA, _ := o.dialRemoteSessionMachine(ctx, machA.MachineID())
	pmB, _ := o.dialRemoteSessionMachine(ctx, machB.MachineID())
	var moved, stayed, split, other int
	var notes []string
	phases := []localv1.MigrationPhase{localv1.MigrationPhase_MIGRATION_PHASE_PREPARING, localv1.MigrationPhase_MIGRATION_PHASE_TRANSFERRING, localv1.MigrationPhase_MIGRATION_PHASE_RESTORING, localv1.MigrationPhase_MIGRATION_PHASE_FINALIZING}
	i := 0
	for _, at := range phases {
		for _, delay := range []time.Duration{0, 15} {
			i++
			sid, _ := rvStart(t, ctx, o, machA, fmt.Sprintf("write notes-%d.txt first-turn-on-A", i))
			migID := fmt.Sprintf("mig_two_%d", i)
			var once sync.Once
			var wg sync.WaitGroup
			var last *localv1.MigrateSessionProgress
			var abandon string
			_ = o.MigrateSession(ctx, &localv1.MigrateSessionRequest{MigrationId: migID, SourceSessionId: sid, TargetMachineId: machB.MachineID(), TargetProjectId: "hermesh"},
				func(p *localv1.MigrateSessionProgress) error {
					if p.Phase == at {
						once.Do(func() {
							wg.Add(1)
							go func() {
								defer wg.Done()
								time.Sleep(delay * time.Millisecond)
								// Owner.AbortSessionMigration on a device that is not driving the move.
								abCtx, abCancel := context.WithTimeout(ctx, 5*time.Second)
								ab, abErr := pmB.Session.AbortSessionMigration(abCtx, &sessionv1.AbortSessionMigrationRequest{MigrationId: migID})
								abCancel()
								if abErr == nil && ab.GetCommittedSessionId() != "" {
									_, fErr := pmA.Session.FinalizeSessionMigration(ctx, &sessionv1.FinalizeSessionMigrationRequest{MigrationId: migID, SessionId: sid, MigratedToSessionId: ab.GetCommittedSessionId(), MigratedToMachineId: machB.MachineID()})
									abandon = fmt.Sprintf("target had committed, finalized (err=%v)", fErr)
									return
								}
								_, sErr := pmA.Session.AbortSessionMigration(ctx, &sessionv1.AbortSessionMigrationRequest{MigrationId: migID, SessionId: sid})
								abandon = fmt.Sprintf("target: err=%v; source aborted (err=%v)", abErr, sErr)
							}()
						})
					}
					last = p
					return nil
				})
			wg.Wait()
			time.Sleep(700 * time.Millisecond)
			copyB := rv4MovedCopy(machB, sid)
			pa, _ := machA.Sessions().Store().Projection(sid)
			archived := pa.Session.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED
			_, frozenErr := machA.Sessions().Store().SessionMigration(sid, kstore.MigrationSource)
			srcLive := !archived && frozenErr != nil
			switch {
			case copyB != nil && archived:
				moved++
			case copyB == nil && srcLive:
				stayed++
			case copyB != nil && srcLive:
				split++
				notes = append(notes, fmt.Sprintf("SPLIT at %s+%dms: %s; move ended %s %q", at, delay, abandon, last.GetPhase(), last.GetError()))
			default:
				other++
				notes = append(notes, fmt.Sprintf("at %s+%dms: copy on target=%v, source archived=%v paused=%v; %s; move ended %s %q", at, delay, copyB != nil, archived, frozenErr == nil, abandon, last.GetPhase(), last.GetError()))
			}
		}
	}
	t.Logf("%d moves abandoned from a second device mid-flight: moved=%d, stayed on the source=%d, TWO LIVE COPIES=%d, other=%d", i, moved, stayed, split, other)
	for _, n := range notes {
		t.Log(n)
	}
	if split > 0 || other > 0 {
		t.Errorf("abandoning from a second device left a session in two places, or in neither")
	}
}

// R6-2b: when rollback points do stay behind (here a 1 MiB image was replaced: the turn
// that still had the old one is over the per-checkpoint budget), the move says so.
func TestReview6Owner_DroppedRollbackPointsAreReported(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	o, machA, machB, _ := rv4Setup(t)
	sid, wt := rvStart(t, ctx, o, machA, "write one.txt first")
	pmA, _ := o.dialRemoteSessionMachine(ctx, machA.MachineID())
	for i, text := range []string{"write two.txt x", "write three.txt x"} {
		rv6Rand(t, filepath.Join(wt, "photo.png"), 1<<20)
		if _, err := pmA.Session.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{CommandId: fmt.Sprintf("rv6_warn_%d", i), SessionId: sid, Text: text}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
		waitOwnerSessionIdle(t, machA, sid)
	}
	withFiles := func(m *machine.Machine, id string) (n int) {
		p, _ := m.Sessions().Store().Projection(id)
		for _, c := range p.Checkpoints {
			if c.GitTreeOid != "" {
				n++
			}
		}
		return
	}
	before := withFiles(machA, sid)
	last := rvMigrate(t, ctx, o, &localv1.MigrateSessionRequest{SourceSessionId: sid, TargetMachineId: machB.MachineID(), TargetProjectId: "hermesh"})
	if last.GetPhase() != localv1.MigrationPhase_MIGRATION_PHASE_COMPLETED {
		t.Fatalf("move ended %s %q", last.GetPhase(), last.GetError())
	}
	after := withFiles(machB, last.GetNewSessionId())
	if after >= before {
		t.Fatalf("%d of %d rollback points arrived: nothing was dropped, the test no longer covers the notice", after, before)
	}
	if want := fmt.Sprintf("(%d of them:", before-after); !strings.Contains(last.GetWarning(), "rollback points") || !strings.Contains(last.GetWarning(), want) {
		t.Errorf("%d of %d rollback points stayed behind and the move's warning is %q, want it to say so with %q", before-after, before, last.GetWarning(), want)
	}
}
