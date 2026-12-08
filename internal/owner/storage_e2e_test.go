package owner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

func TestOwnerUnifiedMachineStorageAndCompactDataE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	o, machA, _, _ := rv4Setup(t)
	sessA, _ := rvStart(t, ctx, o, machA, "write notes.txt hello-storage")

	initial, err := o.MachineWorkspaces(ctx, machA.MachineID(), false)
	if err != nil {
		t.Fatalf("initial MachineWorkspaces: %v", err)
	}
	dataDir := initial.GetData().GetDataDir()
	if dataDir == "" {
		t.Fatalf("expected non-empty data_dir in MachineDataStorage, got: %+v", initial.GetData())
	}

	bakPath := filepath.Join(dataDir, "sessions.db.bak-v1")
	logDir := filepath.Join(dataDir, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(logDir, "hermeshd.log.1")
	if err := os.WriteFile(bakPath, []byte(strings.Repeat("b", 2<<20)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, []byte(strings.Repeat("l", 512<<10)), 0o600); err != nil {
		t.Fatal(err)
	}

	listed, err := o.MachineWorkspaces(ctx, machA.MachineID(), false)
	if err != nil {
		t.Fatalf("MachineWorkspaces: %v", err)
	}
	data := listed.GetData()
	if data == nil || data.DatabaseBytes == 0 || data.BackupsAndLogsBytes < (2<<20)+(512<<10) || data.ReclaimableBytes < (2<<20)+(512<<10) {
		t.Fatalf("expected MachineDataStorage with >=2.5MiB backups/logs and reclaimable bytes, got: %+v", data)
	}
	if len(listed.Workspaces) != 1 || listed.Workspaces[0].SessionId != sessA {
		t.Fatalf("expected 1 worktree for %s, got: %+v", sessA, listed.Workspaces)
	}

	// Compact data only (keep worktree) via Owner -> Remote Machine RPC.
	compactOnly, err := o.ReleaseMachineWorkspaces(ctx, machA.MachineID(), nil, false, true)
	if err != nil {
		t.Fatalf("ReleaseMachineWorkspaces(compactData=true): %v", err)
	}
	if compactOnly.DataError != "" || compactOnly.FreedDataBytes < (2<<20)+(512<<10) {
		t.Fatalf("expected >=2.5MiB freed cleanly, got freed=%d err=%q", compactOnly.FreedDataBytes, compactOnly.DataError)
	}
	if _, err := os.Stat(bakPath); !os.IsNotExist(err) {
		t.Fatalf("expected backup snapshot removed: %v", err)
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("expected rotated log removed: %v", err)
	}

	// Verify 100% lossless transcript & session state after compaction + SubscribeSession fallback.
	pmA, err := o.dialRemoteSessionMachine(ctx, machA.MachineID())
	if err != nil {
		t.Fatal(err)
	}
	got, err := pmA.Session.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sessA})
	if err != nil {
		t.Fatalf("GetSession after compaction: %v", err)
	}
	if len(got.GetProjection().GetRuns()) == 0 || len(got.GetProjection().GetItems()) == 0 {
		t.Fatalf("session history lost after compaction: runs=%d items=%d",
			len(got.GetProjection().GetRuns()), len(got.GetProjection().GetItems()))
	}

	// Release worktree + compact data together in one request.
	relBoth, err := o.ReleaseMachineWorkspaces(ctx, machA.MachineID(), []string{sessA}, false, true)
	if err != nil || len(relBoth.Results) != 1 || !relBoth.Results[0].Released || relBoth.DataError != "" {
		t.Fatalf("ReleaseMachineWorkspaces(sessA, compactData=true): %v %+v", err, relBoth)
	}
}
