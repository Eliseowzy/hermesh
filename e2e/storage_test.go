package e2e

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// TestStorage: the owner's device sees another machine's sessions'
// checkouts over its connection, as on its own machine, releases the idle
// ones that hold nothing their branch lacks, keeps the others saying why,
// and turns auto-release on there (docs/settings-environments.md §5.7).
func TestStorage(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	env := []string{"HERMESH_FAKE_PROVIDERS=1"}
	w := newOwnerMac(t, env, &localv1.GrantSpec{})
	ctx := context.Background()

	home := t.TempDir()
	app := filepath.Join(home, "app")
	gitRepoAt(t, app, map[string]string{"README.md": "# app\n"})
	if err := os.WriteFile(filepath.Join(app, ".git", "info", "exclude"), []byte("node_modules/\n.env\n/apps/ios/build/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	vpsEnv := append(homeEnv(home), env...)
	daemon := filepath.Join(w.bin, "hermeshd")
	data := filepath.Join(w.tmp, "vps-1")
	pair := start(t, "pair", vpsEnv, daemon, "pair", w.addr, "--name", "vps-1", "--no-service", "--data-dir", data)
	if _, err := w.app.client.ApproveMachinePairing(ctx, &localv1.ApproveMachinePairingRequest{Code: pair.pairingCode(t), MachineName: "vps-1"}); err != nil {
		t.Fatal(err)
	}
	if c := pair.wait(t, 30*time.Second); c != 0 {
		t.Fatalf("pair: %s", pair.output())
	}
	vpsProc := start(t, "vps-1", vpsEnv, daemon, "run", "--data-dir", data)
	w.logs = append(w.logs, vpsProc)
	var vps *localv1.Machine
	eventually(t, 30*time.Second, "vps-1 online", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		for _, m := range res.GetMachines() {
			if m.MachineName == "vps-1" && m.Online && m.Status != nil {
				vps = m
			}
		}
		return err == nil && vps != nil
	})
	// It says it answers storage: the apps show the page rather than "needs update".
	if !slices.Contains(vps.Status.Methods, "ListWorkspaces") || !slices.Contains(vps.Status.Methods, "ReleaseWorkspaces") {
		t.Fatalf("methods: %v", vps.Status.Methods)
	}
	if add := run(t, vpsEnv, 30*time.Second, daemon, "project", "add", "~/app", "--data-dir", data); add.code != 0 {
		t.Fatalf("project add: %+v", add)
	}
	eventually(t, 30*time.Second, "the project on the device", func() bool {
		ps, err := w.app.client.ListProjects(ctx, &localv1.ListProjectsRequest{MachineId: vps.MachineId})
		return err == nil && len(ps.Projects) == 1
	})

	// Two sessions there: one leaves only node_modules, the other an .env.
	var ids []string
	for range 2 {
		s, r := w.startSession(time.Minute, "--project", "vps-1/app", "--agent", "claude", "--wait", "--prompt", "say ready")
		if r.code != 0 || s.Status != "idle" {
			t.Fatalf("session: %+v", r)
		}
		ids = append(ids, s.SessionID)
	}
	list := func(cached bool) *machinev1.ListWorkspacesResponse {
		t.Helper()
		res, err := w.app.client.ListWorkspaces(ctx, &localv1.ListWorkspacesRequest{MachineId: vps.MachineId, Cached: cached})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	rows := map[string]*machinev1.Workspace{}
	for _, r := range list(false).Workspaces {
		rows[r.SessionId] = r
	}
	if len(rows) != 2 || rows[ids[0]] == nil || rows[ids[1]] == nil {
		t.Fatalf("listed: %v", rows)
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(rows[ids[0]].Path, "node_modules", "dep", "index.js"), strings.Repeat("x", 1<<20))
	write(filepath.Join(rows[ids[1]].Path, ".env"), "TOKEN=keep")

	after := list(false)
	if after.DiskTotalBytes == 0 || after.DiskFreeBytes == 0 || after.DiskTotalBytes < after.DiskFreeBytes {
		t.Fatalf("disk space missing or invalid: total=%d free=%d", after.DiskTotalBytes, after.DiskFreeBytes)
	}
	for _, r := range after.Workspaces {
		switch r.SessionId {
		case ids[0]:
			if r.Block != machinev1.WorkspaceBlock_WORKSPACE_BLOCK_UNSPECIFIED || r.SizeBytes < 1<<20 || r.LastActive == nil || r.Title == "" || r.ProjectId != "app" {
				t.Fatalf("releasable: %v", r)
			}
		case ids[1]:
			if r.Block != machinev1.WorkspaceBlock_WORKSPACE_BLOCK_LOCAL_FILES || r.BlockPath != ".env" {
				t.Fatalf("kept: %v", r)
			}
		}
	}
	if after.Workspaces[0].SessionId != ids[0] {
		t.Fatal("not largest first")
	}

	res, err := w.app.client.ReleaseWorkspaces(ctx, &localv1.ReleaseWorkspacesRequest{MachineId: vps.MachineId, SessionIds: ids})
	if err != nil || len(res.Results) != 2 {
		t.Fatalf("release: %v %v", res, err)
	}
	if !res.Results[0].Released || res.Results[1].Released || res.Results[1].Block != machinev1.WorkspaceBlock_WORKSPACE_BLOCK_LOCAL_FILES {
		t.Fatalf("results: %v", res.Results)
	}
	if _, err := os.Stat(rows[ids[0]].Path); !os.IsNotExist(err) {
		t.Fatalf("released checkout still there: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(rows[ids[1]].Path, ".env")); err != nil || string(b) != "TOKEN=keep" {
		t.Fatalf(".env: %q %v", b, err)
	}
	if got := list(true).Workspaces; len(got) != 1 || got[0].SessionId != ids[1] {
		t.Fatalf("cached after release: %v", got)
	}

	// Auto-release, a setting of that machine.
	if _, err := w.app.client.SetWorkspacePolicy(ctx, &localv1.SetWorkspacePolicyRequest{MachineId: vps.MachineId, AutoRelease: true}); err != nil {
		t.Fatal(err)
	}
	if !list(true).AutoRelease {
		t.Fatal("auto-release not on")
	}

	// The released session goes on: its next message checks it out again.
	if r := w.cli(time.Minute, "message", "send", "--to", ids[0], "--wait", "--message", "say again"); r.code != 0 {
		t.Fatalf("send: %+v", r)
	}
	if _, err := os.Stat(rows[ids[0]].Path); err != nil {
		t.Fatalf("not checked out again: %v", err)
	}

	// Archiving remotely: a clean session releases its worktree; one with ignored local build/secrets
	// (e.g. apps/ios/build/ or .env) still archives without failing, keeps the files, stays listed in
	// Storage, and releases once those local files are removed.
	write(filepath.Join(rows[ids[1]].Path, "apps", "ios", "build", "HermeshCore.xcframework", "Info.plist"), "<plist/>")
	check := func(ids ...string) map[string]*sessionv1.ArchiveCheck {
		t.Helper()
		res, err := w.app.sessions.CheckArchive(ctx, &sessionv1.CheckArchiveRequest{SessionIds: ids})
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]*sessionv1.ArchiveCheck{}
		for _, c := range res.Checks {
			m[c.SessionId] = c
		}
		return m
	}
	if c := check(ids...); len(c) != 2 || len(c[ids[0]].LocalFiles) != 0 || !slices.Equal(c[ids[1]].LocalFiles, []string{".env", "apps/ios/build/"}) {
		t.Fatalf("archive check: %v", c)
	}
	archClean, err := w.app.sessions.UpdateSession(ctx, &sessionv1.UpdateSessionRequest{
		SessionId: ids[0], HasArchived: true, Archived: true,
	})
	if err != nil || archClean.GetSession().GetStatus() != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED || archClean.TransitionApplied == "workspace_kept" {
		t.Fatalf("archive clean remote session: %v %+v", err, archClean)
	}
	if _, err := os.Stat(rows[ids[0]].Path); !os.IsNotExist(err) {
		t.Fatalf("archived clean checkout still on disk: %v", err)
	}
	archKept, err := w.app.sessions.UpdateSession(ctx, &sessionv1.UpdateSessionRequest{
		SessionId: ids[1], HasArchived: true, Archived: true,
	})
	if err != nil || archKept.GetSession().GetStatus() != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED || archKept.TransitionApplied != "workspace_kept" {
		t.Fatalf("archive remote session with local build/files: %v %+v", err, archKept)
	}
	if b, err := os.ReadFile(filepath.Join(rows[ids[1]].Path, "apps", "ios", "build", "HermeshCore.xcframework", "Info.plist")); err != nil || string(b) != "<plist/>" {
		t.Fatalf("archived kept build artifact lost: %q %v", b, err)
	}
	if keptRows := list(false).Workspaces; len(keptRows) != 1 || keptRows[0].SessionId != ids[1] || keptRows[0].Block != machinev1.WorkspaceBlock_WORKSPACE_BLOCK_LOCAL_FILES {
		t.Fatalf("kept archived session not shown in Storage: %v", keptRows)
	}
	if err := os.Remove(filepath.Join(rows[ids[1]].Path, ".env")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(rows[ids[1]].Path, "apps")); err != nil {
		t.Fatal(err)
	}
	relArchived, err := w.app.client.ReleaseWorkspaces(ctx, &localv1.ReleaseWorkspacesRequest{MachineId: vps.MachineId, SessionIds: []string{ids[1]}})
	if err != nil || len(relArchived.Results) != 1 || !relArchived.Results[0].Released {
		t.Fatalf("release cleaned archived remote worktree: %v %+v", err, relArchived)
	}
	if _, err := os.Stat(rows[ids[1]].Path); !os.IsNotExist(err) {
		t.Fatalf("released archived checkout still on disk: %v", err)
	}

	// The owner agreed to delete the .env, seen in the check: once the undo window is over the
	// worktree goes with it, and unarchiving brings back the edit that was not committed.
	archive := func(archived bool, grace uint32, files ...string) {
		t.Helper()
		if _, err := w.app.sessions.UpdateSession(ctx, &sessionv1.UpdateSessionRequest{
			SessionId: ids[1], HasArchived: true, Archived: archived, ArchiveGraceSeconds: grace, ArchiveDeleteFiles: files,
		}); err != nil {
			t.Fatal(err)
		}
	}
	archive(false, 0)
	write(filepath.Join(rows[ids[1]].Path, ".env"), "TOKEN=throw away")
	write(filepath.Join(rows[ids[1]].Path, "draft.md"), "not committed")
	c := check(ids[1])[ids[1]]
	if c.GetUncommittedFiles() != 1 || !slices.Equal(c.GetLocalFiles(), []string{".env"}) {
		t.Fatalf("archive check: %v", c)
	}
	archive(true, 1, c.LocalFiles...)
	eventually(t, 15*time.Second, "the worktree deleted with what was agreed to", func() bool {
		got, err := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: ids[1]})
		ws := got.GetProjection().GetSession().GetWorkspaceStrategy()
		_, statErr := os.Stat(rows[ids[1]].Path)
		return err == nil && !ws.GetArchiveCleanupPending() && !ws.GetWorktreeKept() && ws.GetArchivedUncommittedFiles() == 1 && os.IsNotExist(statErr)
	})
	archive(false, 0)
	if b, err := os.ReadFile(filepath.Join(rows[ids[1]].Path, "draft.md")); err != nil || string(b) != "not committed" {
		t.Fatalf("draft.md after unarchiving: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(rows[ids[1]].Path, ".env")); !os.IsNotExist(err) {
		t.Fatalf(".env after unarchiving: %v", err)
	}
	archive(true, 0)

	// Offline archive & reconnect replay: start a 3rd remote session with ignored build files, kill vps-1,
	// archive while vps-1 is offline (optimistically archived at once), then restart vps-1 and verify
	// outbox replay archives it on vps-1 while preserving its local build files.
	offlineSess, r := w.startSession(time.Minute, "--project", "vps-1/app", "--agent", "claude", "--wait", "--prompt", "say offline test")
	if r.code != 0 || offlineSess.Status != "idle" {
		t.Fatalf("offline test session: %+v", r)
	}
	var offlineWT string
	for _, wsRow := range list(false).Workspaces {
		if wsRow.SessionId == offlineSess.SessionID {
			offlineWT = wsRow.Path
		}
	}
	if offlineWT == "" {
		t.Fatal("missing worktree for offline test session")
	}
	write(filepath.Join(offlineWT, "apps", "ios", "build", "offline.bin"), "keep-across-offline")
	// w.startSession talks to vps-1 via the standalone CLI client; fetch once through the owner
	// so sessions_cache holds offlineSess before vps-1 stops.
	if _, err := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: offlineSess.SessionID}); err != nil {
		t.Fatalf("cache offline session on owner: %v", err)
	}

	vpsProc.stop()
	eventually(t, 15*time.Second, "vps-1 offline", func() bool {
		ms, mErr := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		for _, m := range ms.GetMachines() {
			if m.MachineName == "vps-1" && !m.Online {
				return mErr == nil
			}
		}
		return false
	})

	if c := check(offlineSess.SessionID); len(c) != 0 {
		t.Fatalf("a check of a device that is offline: %v", c)
	}
	archOff, err := w.app.sessions.UpdateSession(ctx, &sessionv1.UpdateSessionRequest{
		SessionId: offlineSess.SessionID, HasArchived: true, Archived: true,
	})
	if err != nil || archOff.TransitionApplied != "queued_offline" || archOff.GetSession().GetStatus() != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
		t.Fatalf("archive while remote offline: %v %+v", err, archOff)
	}

	vpsProc = start(t, "vps-1-restarted", vpsEnv, daemon, "run", "--data-dir", data)
	w.logs = append(w.logs, vpsProc)
	eventually(t, 30*time.Second, "outbox archive replayed onto restarted vps-1", func() bool {
		got, gErr := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: offlineSess.SessionID})
		return gErr == nil && !got.GetFromCache() && got.GetProjection().GetSession().GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED
	})
	if b, err := os.ReadFile(filepath.Join(offlineWT, "apps", "ios", "build", "offline.bin")); err != nil || string(b) != "keep-across-offline" {
		t.Fatalf("offline replayed archive lost build artifact: %q %v", b, err)
	}
	// Normal release keeps local build files; force-release deletes the worktree anyway.
	keepOffline, err := w.app.client.ReleaseWorkspaces(ctx, &localv1.ReleaseWorkspacesRequest{MachineId: vps.MachineId, SessionIds: []string{offlineSess.SessionID}})
	if err != nil || len(keepOffline.Results) != 1 || keepOffline.Results[0].Released || keepOffline.Results[0].Block != machinev1.WorkspaceBlock_WORKSPACE_BLOCK_LOCAL_FILES {
		t.Fatalf("normal release should keep offline build files: %v %+v", err, keepOffline)
	}
	forceOffline, err := w.app.client.ReleaseWorkspaces(ctx, &localv1.ReleaseWorkspacesRequest{MachineId: vps.MachineId, SessionIds: []string{offlineSess.SessionID}, Force: true})
	if err != nil || len(forceOffline.Results) != 1 || !forceOffline.Results[0].Released {
		t.Fatalf("force release failed: %v %+v", err, forceOffline)
	}
	if _, err := os.Stat(offlineWT); !os.IsNotExist(err) {
		t.Fatalf("force-released checkout still on disk: %v", err)
	}
	if got := list(true); len(got.Workspaces) != 0 || got.DiskFreeBytes == 0 {
		t.Fatalf("cached after force release: %+v", got)
	}

	// This Mac's own machine answers the same way, in process.
	if s, r := w.startSession(time.Minute, "--agent", "claude", "--wait", "--prompt", "say here"); r.code != 0 || s.Status != "idle" {
		t.Fatalf("local session: %+v", r)
	}
	ms, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms.Machines {
		if m.MachineName != "owner-mac" {
			continue
		}
		local, err := w.app.client.ListWorkspaces(ctx, &localv1.ListWorkspacesRequest{MachineId: m.MachineId})
		if err != nil || len(local.Workspaces) != 1 || local.Workspaces[0].ProjectId != "demo" || local.DiskTotalBytes == 0 || local.DiskFreeBytes == 0 {
			t.Fatalf("this Mac: %v %v", local, err)
		}
	}
}

// TestStorageCrossVolumeWorktreesDirAndOrphans verifies Issue #60 end-to-end:
//  1. A project on another mounted disk (e.g. NAS /vol3) automatically places
//     session worktrees in <project-parent>/.hermesh/worktrees/<id> rather than
//     cloning into <data-dir>/machine/worktrees on the small home partition.
//  2. Orphaned worktrees left in <data-dir>/machine/worktrees (whose session
//     was deleted) are still discovered, measured, and freed via Storage.
//  3. Starting hermeshd with --worktrees-dir overrides placement to that folder.
func TestStorageCrossVolumeWorktreesDirAndOrphans(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	env := []string{"HERMESH_FAKE_PROVIDERS=1"}
	w := newOwnerMac(t, env, &localv1.GrantSpec{})
	ctx := context.Background()

	home := t.TempDir()
	vol3 := t.TempDir()
	bigRepo := filepath.Join(vol3, "1000", "Projects", "bigrepo")
	gitRepoAt(t, bigRepo, map[string]string{"README.md": "# bigrepo\n"})

	nasEnv := append(homeEnv(home), env...)
	nasEnv = append(nasEnv, "HERMESH_TEST_SEPARATE_MOUNTS="+vol3)
	daemon := filepath.Join(w.bin, "hermeshd")
	data := filepath.Join(home, ".local", "share", "hermesh")

	pair := start(t, "pair-nas", nasEnv, daemon, "pair", w.addr, "--name", "nas-1", "--no-service", "--data-dir", data)
	if _, err := w.app.client.ApproveMachinePairing(ctx, &localv1.ApproveMachinePairingRequest{Code: pair.pairingCode(t), MachineName: "nas-1"}); err != nil {
		t.Fatal(err)
	}
	if c := pair.wait(t, 30*time.Second); c != 0 {
		t.Fatalf("pair nas-1: %s", pair.output())
	}

	nasProc := start(t, "nas-1", nasEnv, daemon, "run", "--data-dir", data)
	w.logs = append(w.logs, nasProc)
	var nas *localv1.Machine
	eventually(t, 30*time.Second, "nas-1 online", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		for _, m := range res.GetMachines() {
			if m.MachineName == "nas-1" && m.Online && m.Status != nil {
				nas = m
			}
		}
		return err == nil && nas != nil
	})

	if add := run(t, nasEnv, 30*time.Second, daemon, "project", "add", bigRepo, "--data-dir", data); add.code != 0 {
		t.Fatalf("project add bigrepo: %+v", add)
	}
	eventually(t, 30*time.Second, "bigrepo visible", func() bool {
		ps, err := w.app.client.ListProjects(ctx, &localv1.ListProjectsRequest{MachineId: nas.MachineId})
		return err == nil && len(ps.Projects) == 1
	})

	// 1. Start a worktree session on bigrepo -> checkout lands on vol3, NOT in home data-dir.
	sess, r := w.startSession(time.Minute, "--project", "nas-1/bigrepo", "--agent", "claude", "--wait", "--prompt", "write saved-on-vol3.txt hello")
	if r.code != 0 || sess.Status != "idle" {
		t.Fatalf("session on nas-1: %+v", r)
	}
	homeWT := filepath.Join(data, "machine", "worktrees", sess.SessionID)
	if _, err := os.Stat(homeWT); !os.IsNotExist(err) {
		t.Fatalf("cross-volume session polluted home data-dir worktrees: %v", err)
	}

	// 2. Simulate a pre-existing orphaned worktree left in <data-dir>/machine/worktrees.
	orphanID := "s_orphan_legacy_wt"
	orphanDir := filepath.Join(data, "machine", "worktrees", orphanID)
	if err := os.MkdirAll(filepath.Dir(orphanDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if out := run(t, nasEnv, 15*time.Second, "git", "-C", bigRepo, "worktree", "add", "-b", "hermesh/"+orphanID, orphanDir, "HEAD"); out.code != 0 {
		t.Fatalf("git worktree add orphan: %+v", out)
	}
	bakFile := filepath.Join(data, "machine", "sessions.db.bak-v1")
	if err := os.WriteFile(bakFile, []byte(strings.Repeat("b", 2<<20)), 0o600); err != nil {
		t.Fatal(err)
	}

	cliStatus := run(t, nasEnv, 15*time.Second, daemon, "storage", "--data-dir", data)
	if cliStatus.code != 0 || !strings.Contains(cliStatus.stdout, "databases ") || !strings.Contains(cliStatus.stdout, "reclaimable") {
		t.Fatalf("hermeshd storage live status: %+v", cliStatus)
	}

	listed, err := w.app.client.ListWorkspaces(ctx, &localv1.ListWorkspacesRequest{MachineId: nas.MachineId, Cached: false})
	if err != nil {
		t.Fatal(err)
	}
	if d := listed.GetData(); d == nil || d.DatabaseBytes == 0 || d.BackupsAndLogsBytes < 2<<20 || d.ReclaimableBytes < 2<<20 || !d.SeparateDisk {
		t.Fatalf("expected unified machine data storage with separate_disk=true and >=2MiB reclaimable, got: %+v", listed.GetData())
	}
	byID := map[string]*machinev1.Workspace{}
	for _, ws := range listed.Workspaces {
		byID[ws.SessionId] = ws
	}
	if byID[sess.SessionID] == nil || !strings.Contains(byID[sess.SessionID].Path, filepath.Join(".hermesh", "worktrees", sess.SessionID)) {
		t.Fatalf("expected cross-volume worktree in .hermesh/worktrees, got: %+v", byID[sess.SessionID])
	}
	if byID[orphanID] == nil || byID[orphanID].SizeBytes == 0 || byID[orphanID].ProjectId != "bigrepo" {
		t.Fatalf("expected orphan worktree listed with size and project bigrepo, got: %+v", byID[orphanID])
	}

	relBoth, err := w.app.client.ReleaseWorkspaces(ctx, &localv1.ReleaseWorkspacesRequest{
		MachineId:   nas.MachineId,
		SessionIds:  []string{sess.SessionID, orphanID},
		CompactData: true,
	})
	if err != nil || len(relBoth.Results) != 2 || !relBoth.Results[0].Released || !relBoth.Results[1].Released {
		t.Fatalf("release cross-volume + orphan worktrees: %v %+v", err, relBoth)
	}
	if relBoth.DataError != "" || relBoth.FreedDataBytes < 2<<20 {
		t.Fatalf("expected compact_data to free >=2MiB cleanly, got freed=%d err=%q", relBoth.FreedDataBytes, relBoth.DataError)
	}
	if _, err := os.Stat(bakFile); !os.IsNotExist(err) {
		t.Fatalf("expected migration backup removed by compact_data: %v", err)
	}
	if _, err := os.Stat(byID[sess.SessionID].Path); !os.IsNotExist(err) {
		t.Fatalf("cross-volume worktree still on disk: %v", err)
	}
	if _, err := os.Stat(orphanDir); !os.IsNotExist(err) {
		t.Fatalf("orphan worktree still on disk: %v", err)
	}

	// 3. Restart nas-1 with explicit --worktrees-dir and resume the session -> restores into custom dir.
	nasProc.stop()
	eventually(t, 15*time.Second, "nas-1 offline", func() bool {
		ms, mErr := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		for _, m := range ms.GetMachines() {
			if m.MachineName == "nas-1" && !m.Online {
				return mErr == nil
			}
		}
		return false
	})

	customWT := filepath.Join(vol3, "custom-worktrees")
	nasProc2 := start(t, "nas-1-custom-wt", nasEnv, daemon, "run", "--data-dir", data, "--worktrees-dir", customWT)
	w.logs = append(w.logs, nasProc2)
	eventually(t, 30*time.Second, "nas-1 back online", func() bool {
		ms, mErr := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		for _, m := range ms.GetMachines() {
			if m.MachineName == "nas-1" && m.Online {
				return mErr == nil
			}
		}
		return false
	})

	if sendRes := w.cli(time.Minute, "message", "send", "--to", sess.SessionID, "--wait", "--message", "say resumed in custom dir"); sendRes.code != 0 {
		t.Fatalf("resume in custom --worktrees-dir: %+v", sendRes)
	}
	wantCustomPath := filepath.Join(customWT, sess.SessionID)
	if b, err := os.ReadFile(filepath.Join(wantCustomPath, "saved-on-vol3.txt")); err != nil || !strings.Contains(string(b), "hello") {
		t.Fatalf("expected checkpointed file restored in custom --worktrees-dir (%s): %q %v", wantCustomPath, b, err)
	}
	afterCustom, err := w.app.client.ListWorkspaces(ctx, &localv1.ListWorkspacesRequest{MachineId: nas.MachineId, Cached: false})
	if err != nil || len(afterCustom.Workspaces) != 1 || !strings.HasSuffix(afterCustom.Workspaces[0].Path, filepath.Join("custom-worktrees", sess.SessionID)) {
		t.Fatalf("expected custom --worktrees-dir checkout in ListWorkspaces, got: %v %v", afterCustom, err)
	}
}
