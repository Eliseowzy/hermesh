package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/machine"
)

func TestStorageCLICommandInspectsAndCleansMachineData(t *testing.T) {
	dataDir := t.TempDir()
	machineDir := filepath.Join(dataDir, "machine")
	cfg := machine.Config{
		DataDir:     machineDir,
		Discoverers: map[string]machine.AgentDiscoverer{},
	}
	n, err := machine.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	n.Close()

	// Seed a settled session with bloated legacy events plus a migration backup snapshot.
	st, err := store.Open(filepath.Join(machineDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("Z", 32768)
	if _, err := st.Mutate(func(tx *store.Tx) error {
		if err := tx.PutSession(&sessionv1.Session{
			SessionId: "s_cli_clean",
			ProjectId: "p1",
			Status:    sessionv1.SessionStatus_SESSION_STATUS_IDLE,
		}); err != nil {
			return err
		}
		if err := tx.PutTurnItem(&sessionv1.TurnItem{
			SessionId: "s_cli_clean",
			ItemId:    "it_1",
			RunId:     "r_1",
			Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE,
			Status:    "completed",
			Text:      "kept conversation reply",
		}); err != nil {
			return err
		}
		for i := 0; i < 80; i++ {
			if err := tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: "s_cli_clean",
				Type:      "item.updated",
				TextDelta: big,
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		st.Close()
		t.Fatal(err)
	}
	st.Close()

	bakPath := filepath.Join(machineDir, "sessions.db.bak-v1")
	if err := os.WriteFile(bakPath, []byte(strings.Repeat("B", 1<<20)), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Run `hermeshd --data-dir <dir> storage --json`
	var inspectOut bytes.Buffer
	cmd1 := rootCommand()
	cmd1.SetOut(&inspectOut)
	cmd1.SetArgs([]string{"--data-dir", dataDir, "storage", "--json"})
	if err := cmd1.Execute(); err != nil {
		t.Fatalf("hermeshd storage --json: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(inspectOut.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid json %q: %v", inspectOut.String(), err)
	}
	if reclaim, _ := parsed["data_reclaimable_bytes"].(float64); reclaim < float64(3<<20) {
		t.Fatalf("expected >=3 MiB data_reclaimable_bytes, got %v (%s)", reclaim, inspectOut.String())
	}

	// 2. Run `hermeshd --data-dir <dir> storage clean`
	var cleanOut bytes.Buffer
	cmd2 := rootCommand()
	cmd2.SetOut(&cleanOut)
	cmd2.SetArgs([]string{"--data-dir", dataDir, "storage", "clean"})
	if err := cmd2.Execute(); err != nil {
		t.Fatalf("hermeshd storage clean: %v", err)
	}
	if !strings.Contains(cleanOut.String(), "✓ Freed") {
		t.Fatalf("unexpected clean output: %s", cleanOut.String())
	}
	if _, err := os.Stat(bakPath); !os.IsNotExist(err) {
		t.Fatalf("expected backup snapshot deleted, err=%v", err)
	}

	// Verify conversation transcript survived untouched.
	st2, err := store.Open(filepath.Join(machineDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	proj, err := st2.Projection("s_cli_clean")
	if err != nil || len(proj.Items) != 1 || proj.Items[0].Text != "kept conversation reply" {
		t.Fatalf("transcript lost after hermeshd storage clean: err=%v proj=%+v", err, proj)
	}
}
