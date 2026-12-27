package owner

import (
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	kstore "github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/relay"
)

func runGitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimRight(string(out), "\r\n")
}

func setupTwoMachineE2E(t *testing.T) (o *Owner, machA, machB *machine.Machine, repoA, repoB string) {
	t.Helper()
	d, machA, machB, repoA, repoB := setupTwoMachines(t, relay.Config{})
	return d.owner(), machA, machB, repoA, repoB
}

func setupTwoMachines(t *testing.T, cfg relay.Config) (d *Device, machA, machB *machine.Machine, repoA, repoB string) {
	t.Helper()
	dir := t.TempDir()

	// Shared bare origin + two local clones (simulating Mac + Cloud VPS).
	origin := filepath.Join(dir, "origin.git")
	repoA = filepath.Join(dir, "repoA")
	repoB = filepath.Join(dir, "repoB")
	if err := os.MkdirAll(origin, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, origin, "init", "--bare", "-b", "main", "-q")
	runGitCmd(t, dir, "clone", "-q", origin, repoA)
	runGitCmd(t, repoA, "checkout", "-B", "main")
	runGitCmd(t, repoA, "config", "user.name", "Tester")
	runGitCmd(t, repoA, "config", "user.email", "tester@hermesh.local")
	_ = os.WriteFile(filepath.Join(repoA, ".gitignore"), []byte(".env\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repoA, "app.go"), []byte("package app\n"), 0o644)
	runGitCmd(t, repoA, "add", ".")
	runGitCmd(t, repoA, "commit", "-q", "-m", "initial")
	runGitCmd(t, repoA, "push", "-q", "-u", "origin", "HEAD:main")
	runGitCmd(t, dir, "clone", "-q", origin, repoB)
	runGitCmd(t, repoB, "config", "user.name", "Tester")
	runGitCmd(t, repoB, "config", "user.email", "tester@hermesh.local")

	// Relay + identity chain.
	st, err := relay.OpenStore(filepath.Join(dir, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	root, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	rootPub := identity.MarshalPublicKey(root.Public())
	ownerID := identity.OwnerID(rootPub)
	rc, err := identity.Sign(&identityv1.RootCert{
		OwnerId:  ownerID,
		Version:  1,
		IssuedAt: timestamppb.Now(),
		RootKeys: []*identityv1.RootKey{{PublicKey: rootPub, Label: "root"}},
	}, root)
	if err != nil {
		t.Fatal(err)
	}
	chain := &identityv1.RootChain{Certs: []*identityv1.Signed{rc}}

	devKey, _ := identity.GenerateKey()
	devCert, err := identity.Sign(&identityv1.OwnerDeviceCert{
		OwnerId:         ownerID,
		DevicePublicKey: identity.MarshalPublicKey(devKey.Public()),
		Label:           "OwnerDesktop",
		IssuedAt:        timestamppb.Now(),
	}, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveClaim(ownerID, chain, devCert); err != nil {
		t.Fatal(err)
	}

	cfg.Backend = st
	rs, err := relay.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rs.Close() })
	srv := httptest.NewServer(rs.Handler())
	t.Cleanup(srv.Close)

	startMachine := func(name, repo string) *machine.Machine {
		t.Helper()
		m, err := machine.Open(machine.Config{
			DataDir: filepath.Join(dir, "m_"+name),
			Drivers: map[string]runtime.Driver{"scripted": scripted.NewDriver()},
		})
		if err != nil {
			t.Fatal(err)
		}
		mCert, err := identity.Sign(&identityv1.MachineCert{
			OwnerId:          ownerID,
			MachineId:        m.MachineID(),
			MachinePublicKey: m.PublicKeySPKI(),
			IssuedAt:         timestamppb.Now(),
		}, root)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.PutMachineCert(ownerID, m.MachineID(), mCert); err != nil {
			t.Fatal(err)
		}
		if err := m.Install(ownerID, srv.URL, chain, mCert); err != nil {
			t.Fatal(err)
		}
		if err := m.Sessions().SyncWorkspace("hermesh", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "Hermesh", nil); err != nil {
			t.Fatal(err)
		}
		mCtx, mCancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = m.Run(mCtx)
		}()
		t.Cleanup(func() {
			mCancel()
			<-done
			m.Close()
		})
		return m
	}

	machA = startMachine("mac-local", repoA)
	machB = startMachine("cloud-vps", repoB)

	d, err = Open(Config{DataDir: filepath.Join(dir, "owner"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	o := d.owner()
	if err := o.saveIdentity(ownerID, srv.URL, rootPub, chain, devKey, devCert, ""); err != nil {
		t.Fatal(err)
	}

	// Wait until both machines are online and reachable over E2E tunnel.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for {
		if ctx.Err() != nil {
			t.Fatalf("timed out waiting for both machines to be reachable over E2E tunnel")
		}
		_, errA := o.dialRemoteSessionMachine(ctx, machA.MachineID())
		_, errB := o.dialRemoteSessionMachine(ctx, machB.MachineID())
		if errA == nil && errB == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return d, machA, machB, repoA, repoB
}

func waitOwnerSessionIdle(t *testing.T, m *machine.Machine, sid string) *sessionv1.SessionProjection {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		proj, err := m.Sessions().Store().Projection(sid)
		if err == nil && proj != nil && proj.Session != nil && proj.Session.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE {
			return proj
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for session %s to become IDLE", sid)
	return nil
}

func TestMigrateSessionBidirectionalE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	o, machA, machB, _, _ := setupTwoMachineE2E(t)

	// 1. Start a session on machA via real E2E RPC.
	pmA, err := o.dialRemoteSessionMachine(ctx, machA.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	started, err := pmA.Session.StartSession(ctx, &sessionv1.StartSessionRequest{
		CommandId:     "cmd_e2e_start_1",
		ProjectId:     "hermesh",
		Title:         "Cross-Env Migration E2E",
		InitialPrompt: "say hello from machA",
		ModelSelection: &sessionv1.ModelSelection{
			InstanceId: "scripted",
			Model:      "scripted-1",
		},
	})
	if err != nil {
		t.Fatalf("StartSession on machA: %v", err)
	}
	sessA := started.Session.SessionId
	projA := waitOwnerSessionIdle(t, machA, sessA)
	wtA := projA.Session.GetWorkspaceStrategy().GetWorktreePath()

	// Create unpushed commit, staged file, unstaged edit, untracked file, and ignored .env on machA.
	runGitCmd(t, wtA, "config", "user.name", "Tester")
	runGitCmd(t, wtA, "config", "user.email", "tester@hermesh.local")
	_ = os.WriteFile(filepath.Join(wtA, "app.go"), []byte("package app\n// commit on A\n"), 0o644)
	runGitCmd(t, wtA, "commit", "-q", "-am", "commit on A")
	_ = os.WriteFile(filepath.Join(wtA, "staged.go"), []byte("package app\nvar S = 1\n"), 0o644)
	runGitCmd(t, wtA, "add", "staged.go")
	_ = os.WriteFile(filepath.Join(wtA, "app.go"), []byte("package app\n// commit on A\n// dirty on A\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wtA, "notes.txt"), []byte("untracked note\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wtA, ".env"), []byte("API_KEY=secret123\n"), 0o600)

	// 2. Migrate machA -> machB with a QueuedPrompt ("echo-prompt")!
	var phases []localv1.MigrationPhase
	var finalProg *localv1.MigrateSessionProgress
	err = o.MigrateSession(ctx, &localv1.MigrateSessionRequest{
		SourceSessionId: sessA,
		TargetMachineId: machB.MachineID(),
		TargetProjectId: "hermesh",
		QueuedPrompt:    "echo-prompt",
	}, func(p *localv1.MigrateSessionProgress) error {
		phases = append(phases, p.Phase)
		finalProg = p
		return nil
	})
	if err != nil {
		t.Fatalf("MigrateSession A->B: %v", err)
	}
	if finalProg == nil || finalProg.Phase != localv1.MigrationPhase_MIGRATION_PHASE_COMPLETED {
		t.Fatalf("expected COMPLETED, got %+v (phases=%v)", finalProg, phases)
	}
	sessB := finalProg.NewSessionId
	if sessB == "" || sessB == sessA {
		t.Fatalf("expected new session id on B, got %q", sessB)
	}
	if len(finalProg.SkippedIgnoredFiles) != 1 || finalProg.SkippedIgnoredFiles[0] != ".env" {
		t.Fatalf("expected .env in skipped_ignored_files, got %v", finalProg.SkippedIgnoredFiles)
	}

	// Wait for the QueuedPrompt ("echo-prompt") to finish on machB!
	// Because DispatchMessage runs async, wait until turn_count >= 2 and status == IDLE.
	var projB *sessionv1.SessionProjection
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		p, gErr := machB.Sessions().Store().Projection(sessB)
		if gErr == nil && p != nil && p.Session != nil &&
			p.Session.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE &&
			len(p.Runs) >= 2 {
			projB = p
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if projB == nil {
		t.Fatalf("timed out waiting for queued prompt run to complete on machB")
	}

	// Verify <environment_handoff> was injected into the queued prompt continuation!
	var lastReply string
	for _, it := range projB.Items {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE {
			lastReply = it.Text
		}
	}
	if !strings.Contains(lastReply, "<environment_handoff>") {
		t.Fatalf("expected <environment_handoff> in queued prompt continuation, got:\n%s", lastReply)
	}

	// Verify exact git status restored on machB!
	wtB := projB.Session.GetWorkspaceStrategy().GetWorktreePath()
	statusB := runGitCmd(t, wtB, "status", "--porcelain=v1")
	for _, want := range []string{"A  staged.go", " M app.go", "?? notes.txt"} {
		if !strings.Contains(statusB, want) {
			t.Fatalf("machB git status missing %q:\n%s", want, statusB)
		}
	}

	// machA's session is now an archived session pointing at B: out of the active list.
	if srcAfter, err := machA.Sessions().Store().Session(sessA); err != nil ||
		srcAfter.Status != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED || srcAfter.GetLineage().GetMigratedToSessionId() != sessB {
		t.Fatalf("source after A->B: %v (%v)", srcAfter, err)
	}
	listed, err := o.ListSessions(ctx, &localv1.ListSessionsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var listedA *sessionv1.Session
	foundB := false
	for _, s := range listed.Sessions {
		if s.SessionId == sessA {
			listedA = s
		}
		if s.SessionId == sessB {
			foundB = true
		}
	}
	if !foundB || listedA == nil || listedA.Status != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
		t.Fatalf("ListSessions after A->B: B listed=%v, A listed as %v (want archived)", foundB, listedA.GetStatus())
	}

	// 3. On-demand .env sync across E2E tunnel (machA -> machB).
	syncRes, err := o.SyncMigrationIgnoredFiles(ctx, &sessionv1.SyncMigrationIgnoredFilesRequest{
		SessionId: sessB,
	})
	if err != nil || syncRes.SyncedCount != 1 {
		t.Fatalf("SyncMigrationIgnoredFiles: %+v (%v)", syncRes, err)
	}
	gotEnv, err := os.ReadFile(filepath.Join(wtB, ".env"))
	if err != nil || string(gotEnv) != "API_KEY=secret123\n" {
		t.Fatalf("synced .env mismatch on B: %q (%v)", string(gotEnv), err)
	}

	// 4. Bidirectional return trip: edit on machB and migrate BACK (machB -> machA)!
	_ = os.WriteFile(filepath.Join(wtB, "from_b.txt"), []byte("created on cloud vps\n"), 0o644)
	var backProg *localv1.MigrateSessionProgress
	err = o.MigrateSession(ctx, &localv1.MigrateSessionRequest{
		SourceSessionId: sessB,
		TargetMachineId: machA.MachineID(),
		TargetProjectId: "hermesh",
	}, func(p *localv1.MigrateSessionProgress) error {
		backProg = p
		return nil
	})
	if err != nil || backProg == nil || backProg.Phase != localv1.MigrationPhase_MIGRATION_PHASE_COMPLETED {
		t.Fatalf("MigrateSession B->A failed: %+v (%v)", backProg, err)
	}
	sessA2 := backProg.NewSessionId
	projA2 := waitOwnerSessionIdle(t, machA, sessA2)
	wtA2 := projA2.Session.GetWorkspaceStrategy().GetWorktreePath()
	gotBack, err := os.ReadFile(filepath.Join(wtA2, "from_b.txt"))
	if err != nil || string(gotBack) != "created on cloud vps\n" {
		t.Fatalf("expected from_b.txt restored back on machA: %q (%v)", string(gotBack), err)
	}
}

func TestMigrateSessionOversizeSkipE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	o, machA, machB, _, _ := setupTwoMachineE2E(t)

	pmA, err := o.dialRemoteSessionMachine(ctx, machA.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	started, err := pmA.Session.StartSession(ctx, &sessionv1.StartSessionRequest{
		CommandId:     "cmd_oversize_start",
		ProjectId:     "hermesh",
		Title:         "Oversize Skip Test",
		InitialPrompt: "say ready",
		ModelSelection: &sessionv1.ModelSelection{
			InstanceId: "scripted",
			Model:      "scripted-1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sessA := started.Session.SessionId
	projA := waitOwnerSessionIdle(t, machA, sessA)
	wtA := projA.Session.GetWorkspaceStrategy().GetWorktreePath()

	// Create a 110 MiB sparse file (exceeds 100 MiB single-file limit) + small normal change.
	bigFile := filepath.Join(wtA, "output.bin")
	f, err := os.Create(bigFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(110 << 20); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	_ = os.WriteFile(filepath.Join(wtA, "keep.txt"), []byte("keep me\n"), 0o644)

	// 1. First attempt must stop at NEEDS_DECISION (OVERSIZE_FILES) listing output.bin.
	var decProg *localv1.MigrateSessionProgress
	err = o.MigrateSession(ctx, &localv1.MigrateSessionRequest{
		SourceSessionId: sessA,
		TargetMachineId: machB.MachineID(),
		TargetProjectId: "hermesh",
	}, func(p *localv1.MigrateSessionProgress) error {
		decProg = p
		return nil
	})
	if err != nil {
		t.Fatalf("MigrateSession oversize probe: %v", err)
	}
	if decProg == nil || decProg.Phase != localv1.MigrationPhase_MIGRATION_PHASE_NEEDS_DECISION ||
		decProg.GetDecision().GetKind() != localv1.MigrationDecisionKind_MIGRATION_DECISION_KIND_OVERSIZE_FILES {
		t.Fatalf("expected NEEDS_DECISION(OVERSIZE_FILES), got %+v", decProg)
	}
	if len(decProg.Decision.OversizeFiles) == 0 || decProg.Decision.OversizeFiles[0].Path != "output.bin" {
		t.Fatalf("expected output.bin in oversize_files, got %+v", decProg.Decision.OversizeFiles)
	}

	// 2. Retry with ExcludePaths: ["output.bin"] -> completes immediately without deleting source file!
	var doneProg *localv1.MigrateSessionProgress
	err = o.MigrateSession(ctx, &localv1.MigrateSessionRequest{
		SourceSessionId: sessA,
		TargetMachineId: machB.MachineID(),
		TargetProjectId: "hermesh",
		ExcludePaths:    []string{"output.bin"},
	}, func(p *localv1.MigrateSessionProgress) error {
		doneProg = p
		return nil
	})
	if err != nil || doneProg == nil || doneProg.Phase != localv1.MigrationPhase_MIGRATION_PHASE_COMPLETED {
		t.Fatalf("MigrateSession after excluding output.bin failed: %+v (%v)", doneProg, err)
	}
	// Source file must still exist untouched on machA!
	if _, err := os.Stat(bigFile); err != nil {
		t.Fatalf("excluded source file must not be deleted: %v", err)
	}
	projB := waitOwnerSessionIdle(t, machB, doneProg.NewSessionId)
	wtB := projB.Session.GetWorkspaceStrategy().GetWorktreePath()
	if got, err := os.ReadFile(filepath.Join(wtB, "keep.txt")); err != nil || string(got) != "keep me\n" {
		t.Fatalf("expected keep.txt restored on B: %q (%v)", string(got), err)
	}
	if _, err := os.Stat(filepath.Join(wtB, "output.bin")); !os.IsNotExist(err) {
		t.Fatalf("excluded output.bin must not exist on B")
	}
}

func TestMigrateSessionRunningInterruptAndAgentSwitchE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()

	o, machA, machB, _, _ := setupTwoMachineE2E(t)

	// Register a secondary provider instance "alt-agent" on machB to simulate cross-agent handoff.
	if _, err := machB.Sessions().UpsertProviderInstance(ctx, o.ownerPrincipal(), &sessionv1.ProviderInstanceConfig{
		InstanceId:  "alt-agent",
		Driver:      "scripted",
		DisplayName: "Alt Agent",
		Enabled:     true,
	}); err != nil {
		t.Fatalf("UpsertProviderInstance on B: %v", err)
	}

	// Start an actively RUNNING session on machA using scripted `sleep 30000`.
	pmA, err := o.dialRemoteSessionMachine(ctx, machA.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	started, err := pmA.Session.StartSession(ctx, &sessionv1.StartSessionRequest{
		CommandId:     "cmd_running_start",
		ProjectId:     "hermesh",
		Title:         "Running Session Migrate",
		InitialPrompt: "sleep 30000",
		ModelSelection: &sessionv1.ModelSelection{
			InstanceId: "scripted",
			Model:      "scripted-1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sessA := started.Session.SessionId

	// Wait until session on machA is genuinely RUNNING.
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		p, gErr := machA.Sessions().Store().Projection(sessA)
		if gErr == nil && p.GetSession().GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_RUNNING {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}

	// A message queued behind the running turn: the migration holds the queue, and the
	// target resumes it.
	if _, err := pmA.Session.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{
		CommandId: "cmd_running_queued", SessionId: sessA, Text: "say queued before the move",
		Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE,
	}); err != nil {
		t.Fatalf("queue a message: %v", err)
	}

	// Migrate with INTERRUPT_NOW + switch target model to "alt-agent".
	var sawWaiting bool
	var finalProg *localv1.MigrateSessionProgress
	err = o.MigrateSession(ctx, &localv1.MigrateSessionRequest{
		SourceSessionId: sessA,
		TargetMachineId: machB.MachineID(),
		TargetProjectId: "hermesh",
		RunningPolicy:   localv1.MigrationRunningPolicy_MIGRATION_RUNNING_POLICY_INTERRUPT_NOW,
		TargetModel: &sessionv1.ModelSelection{
			InstanceId: "alt-agent",
			Model:      "scripted-1",
		},
	}, func(p *localv1.MigrateSessionProgress) error {
		if p.Phase == localv1.MigrationPhase_MIGRATION_PHASE_WAITING_TURN {
			sawWaiting = true
		}
		finalProg = p
		return nil
	})
	if err != nil || finalProg == nil || finalProg.Phase != localv1.MigrationPhase_MIGRATION_PHASE_COMPLETED {
		t.Fatalf("MigrateSession INTERRUPT_NOW + agent switch failed: %+v (%v)", finalProg, err)
	}
	if !sawWaiting {
		t.Fatalf("expected WAITING_TURN phase while interrupting running source session")
	}

	projB := waitOwnerSessionIdle(t, machB, finalProg.NewSessionId)
	if projB.Session.Agent != "alt-agent" {
		t.Fatalf("expected switched agent alt-agent on B, got %q", projB.Session.Agent)
	}
	var migItem *sessionv1.EnvironmentMigrationInfo
	for _, it := range projB.Items {
		if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_ENVIRONMENT_MIGRATION {
			migItem = it.Migration
		}
	}
	if migItem == nil || migItem.FromAgent != "scripted" || migItem.ToAgent != "alt-agent" {
		t.Fatalf("unexpected migration divider item: %+v", migItem)
	}
	deadline = time.Now().Add(10 * time.Second)
	for {
		p, _ := machB.Sessions().Store().Projection(finalProg.NewSessionId)
		ran := slices.ContainsFunc(p.GetRuns(), func(r *sessionv1.Run) bool {
			return r.Prompt == "say queued before the move" && r.Status == sessionv1.RunStatus_RUN_STATUS_COMPLETED
		})
		if ran {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the message queued on A did not run on B: %v", p.GetRuns())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// WAIT_TURN_END follows the source's events until its turn ends, then moves it.
func TestMigrateSessionWaitTurnEndE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	o, machA, machB, _, _ := setupTwoMachineE2E(t)
	pmA, err := o.dialRemoteSessionMachine(ctx, machA.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	started, err := pmA.Session.StartSession(ctx, &sessionv1.StartSessionRequest{
		CommandId: "cmd_wait_start", ProjectId: "hermesh", Title: "Wait", InitialPrompt: "sleep 1500\nsay finished on A",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: "scripted-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	sessA := started.Session.SessionId
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if p, _ := machA.Sessions().Store().Projection(sessA); p.GetSession().GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_RUNNING {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	var last *localv1.MigrateSessionProgress
	var sawWaiting bool
	if err := o.MigrateSession(ctx, &localv1.MigrateSessionRequest{
		SourceSessionId: sessA, TargetMachineId: machB.MachineID(), TargetProjectId: "hermesh",
		RunningPolicy: localv1.MigrationRunningPolicy_MIGRATION_RUNNING_POLICY_WAIT_TURN_END,
	}, func(p *localv1.MigrateSessionProgress) error {
		sawWaiting = sawWaiting || p.Phase == localv1.MigrationPhase_MIGRATION_PHASE_WAITING_TURN
		last = p
		return nil
	}); err != nil || last.GetPhase() != localv1.MigrationPhase_MIGRATION_PHASE_COMPLETED {
		t.Fatalf("WAIT_TURN_END: %+v (%v)", last, err)
	}
	if !sawWaiting {
		t.Fatalf("expected WAITING_TURN while the source ran")
	}
	projB := waitOwnerSessionIdle(t, machB, last.NewSessionId)
	if !slices.ContainsFunc(projB.Runs, func(r *sessionv1.Run) bool { return r.Status == sessionv1.RunStatus_RUN_STATUS_COMPLETED }) {
		t.Fatalf("the turn that was running on A did not finish before the move: %v", projB.Runs)
	}
}

func TestMigrateSessionMidTransferCancelZeroResidueE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	o, machA, machB, repoA, repoB := setupTwoMachineE2E(t)

	pmA, err := o.dialRemoteSessionMachine(ctx, machA.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	started, err := pmA.Session.StartSession(ctx, &sessionv1.StartSessionRequest{
		CommandId:     "cmd_cancel_start",
		ProjectId:     "hermesh",
		Title:         "Cancel Mid-Flight",
		InitialPrompt: "say ok",
		ModelSelection: &sessionv1.ModelSelection{
			InstanceId: "scripted",
			Model:      "scripted-1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sessA := started.Session.SessionId
	projA := waitOwnerSessionIdle(t, machA, sessA)
	wtA := projA.Session.GetWorkspaceStrategy().GetWorktreePath()
	_ = os.WriteFile(filepath.Join(wtA, "untracked_keep.txt"), []byte("must stay intact\n"), 0o644)

	migID := "mig_cancel_e2e_1"
	var lastPhase localv1.MigrationPhase
	err = o.MigrateSession(ctx, &localv1.MigrateSessionRequest{
		MigrationId:     migID,
		SourceSessionId: sessA,
		TargetMachineId: machB.MachineID(),
		TargetProjectId: "hermesh",
	}, func(p *localv1.MigrateSessionProgress) error {
		lastPhase = p.Phase
		if p.Phase == localv1.MigrationPhase_MIGRATION_PHASE_PREPARING {
			_, _ = o.CancelSessionMigration(context.Background(), &localv1.CancelSessionMigrationRequest{MigrationId: migID})
		}
		return nil
	})
	if err != nil {
		t.Fatalf("MigrateSession cancel: %v", err)
	}
	if lastPhase != localv1.MigrationPhase_MIGRATION_PHASE_CANCELLED {
		t.Fatalf("expected CANCELLED phase, got %v", lastPhase)
	}

	// Zero residue on target B: no migrated sessions and no temporary migrate ref.
	bList, err := machB.Sessions().Store().ListSessions("", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(bList) != 0 {
		t.Fatalf("expected 0 sessions on machB after cancel, got %d", len(bList))
	}
	if refs := runGitCmd(t, repoB, "for-each-ref", "refs/hermesh/migrate/"); refs != "" {
		t.Fatalf("expected no temp migrate refs on repoB, got %q", refs)
	}
	if refs := runGitCmd(t, repoA, "for-each-ref", "refs/hermesh/migrate/"); refs != "" {
		t.Fatalf("expected no temp migrate refs on repoA, got %q", refs)
	}

	// Source session and uncommitted files remain 100% intact.
	srcAfter, err := machA.Sessions().Store().Session(sessA)
	if err != nil || srcAfter.Status != sessionv1.SessionStatus_SESSION_STATUS_IDLE {
		t.Fatalf("expected source session still IDLE after cancel, got %v (%v)", srcAfter.GetStatus(), err)
	}
	if got, err := os.ReadFile(filepath.Join(wtA, "untracked_keep.txt")); err != nil || string(got) != "must stay intact\n" {
		t.Fatalf("source untracked file altered after cancel: %q (%v)", string(got), err)
	}
}

func TestMigrateSessionCrossDeviceSelfHealFinalizeE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	o, machA, machB, _, _ := setupTwoMachineE2E(t)

	// Start a session on machA.
	pmA, err := o.dialRemoteSessionMachine(ctx, machA.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	started, err := pmA.Session.StartSession(ctx, &sessionv1.StartSessionRequest{
		CommandId:     "cmd_heal_src",
		ProjectId:     "hermesh",
		Title:         "Self-Heal Source",
		InitialPrompt: "say ready",
		ModelSelection: &sessionv1.ModelSelection{
			InstanceId: "scripted",
			Model:      "scripted-1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sessA := started.Session.SessionId
	waitOwnerSessionIdle(t, machA, sessA)

	// Simulate an initiating device dropping offline right after Stage 2 Commit on machB
	// by seeding a committed target session on machB whose lineage points to sessA
	// while sessA on machA is still IDLE (unfinalized).
	pmB, err := o.dialRemoteSessionMachine(ctx, machB.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	startedB, err := pmB.Session.StartSession(ctx, &sessionv1.StartSessionRequest{
		CommandId:     "cmd_heal_dst",
		ProjectId:     "hermesh",
		Title:         "Self-Heal Target",
		InitialPrompt: "say ready",
		ModelSelection: &sessionv1.ModelSelection{
			InstanceId: "scripted",
			Model:      "scripted-1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sessB := startedB.Session.SessionId
	waitOwnerSessionIdle(t, machB, sessB)

	// Stamp lineage.migrated_from_session_id = sessA directly in machB's store.
	if _, err := machB.Sessions().Store().Mutate(func(tx *kstore.Tx) error {
		s, gErr := tx.GetSession(sessB)
		if gErr != nil {
			return gErr
		}
		if s.Lineage == nil {
			s.Lineage = &sessionv1.SessionLineage{}
		}
		s.Lineage.MigratedFromSessionId = sessA
		s.Lineage.MigratedFromMachineId = machA.MachineID()
		s.Lineage.MigratedFromRunCount = 1 // as CommitSessionMigration records it: sessA had one turn
		return tx.PutSession(s)
	}); err != nil {
		t.Fatal(err)
	}

	// Owner.ListSessions must immediately suppress sessA (no twin sessions) AND
	// trigger background proxy FinalizeSessionMigration so machA archives sessA, pointing at sessB.
	listed, err := o.ListSessions(ctx, &localv1.ListSessionsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range listed.Sessions {
		if s.SessionId == sessA {
			t.Fatalf("expected superseded sessA suppressed from ListSessions")
		}
	}

	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		s, gErr := machA.Sessions().Store().Session(sessA)
		if gErr == nil && s.Status == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED && s.GetLineage().GetMigratedToSessionId() == sessB {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	s, _ := machA.Sessions().Store().Session(sessA)
	t.Fatalf("expected background proxy finalize to archive sessA on machA, still %v", s)
}

func TestConvergeMigratedSessions(t *testing.T) {
	in := []*sessionv1.Session{
		// Moved, never finalized: hidden and healed.
		{SessionId: "s_old", MachineId: "m_a", Status: sessionv1.SessionStatus_SESSION_STATUS_IDLE},
		{SessionId: "s_new", MachineId: "m_b", Status: sessionv1.SessionStatus_SESSION_STATUS_IDLE, Lineage: &sessionv1.SessionLineage{MigratedFromSessionId: "s_old"}},
		// Moved and finalized: an ordinary archived session, still listed.
		{SessionId: "s_done", Status: sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED, Lineage: &sessionv1.SessionLineage{MigratedToSessionId: "s_cont"}},
		{SessionId: "s_cont", Status: sessionv1.SessionStatus_SESSION_STATUS_IDLE, Lineage: &sessionv1.SessionLineage{MigratedFromSessionId: "s_done"}},
		// Finalized, then unarchived by the owner as a fallback: left alone.
		{SessionId: "s_back", Status: sessionv1.SessionStatus_SESSION_STATUS_IDLE, Lineage: &sessionv1.SessionLineage{MigratedToSessionId: "s_fwd"}},
		{SessionId: "s_fwd", Status: sessionv1.SessionStatus_SESSION_STATUS_IDLE, Lineage: &sessionv1.SessionLineage{MigratedFromSessionId: "s_back"}},
		{SessionId: "s_keep", Status: sessionv1.SessionStatus_SESSION_STATUS_IDLE},
	}
	got, heals := convergeMigratedSessionsWithHeals(in)
	var ids []string
	for _, s := range got {
		ids = append(ids, s.SessionId)
	}
	if want := []string{"s_new", "s_done", "s_cont", "s_back", "s_fwd", "s_keep"}; !slices.Equal(ids, want) {
		t.Fatalf("converged = %v, want %v", ids, want)
	}
	if len(heals) != 1 || heals[0].OldSessionID != "s_old" || heals[0].NewSessionID != "s_new" {
		t.Fatalf("heals = %+v, want only s_old -> s_new", heals)
	}
}

func TestMatchTargetProjectRefusesAnotherRepository(t *testing.T) {
	proj := func(id, remote, root string) *localv1.Project {
		return &localv1.Project{ProjectId: id, RepoIdentity: &machinev1.RepoIdentity{CanonicalRemote: remote, RootCommit: root}}
	}
	cases := []struct {
		name         string
		remote, root string
		dst          []*localv1.Project
		want         string
	}{
		{"same remote, other id", "github.com/a/hermesh", "r1", []*localv1.Project{proj("work", "github.com/a/hermesh", "r1")}, "work"},
		{"same root only", "", "r1", []*localv1.Project{proj("x", "", "r1")}, "x"},
		{"same id, unknown identity", "", "", []*localv1.Project{proj("hermesh", "", "")}, "hermesh"},
		{"same id, another remote", "github.com/a/hermesh", "", []*localv1.Project{proj("hermesh", "github.com/b/billing", "")}, ""},
		{"same id, another root", "", "r1", []*localv1.Project{proj("hermesh", "", "r9")}, ""},
	}
	for _, c := range cases {
		if got := matchTargetProject("hermesh", c.remote, c.root, c.dst); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
