package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/sqlitedb"
)

func TestStoreCompactStorageReclaimsSettledEventsOrphanBlobsAndUpgradesLegacyAutoVacuum(t *testing.T) {
	t.Run("fresh store opens with auto_vacuum INCREMENTAL and shrinks online", func(t *testing.T) {
		dir := t.TempDir()
		dbPath := filepath.Join(dir, "sessions.db")
		st, err := Open(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()

		_, _, _, avMode, err := sqlitedb.PageStats(st.reader)
		if err != nil || avMode != 2 {
			t.Fatalf("expected auto_vacuum=2 (INCREMENTAL) on fresh store, got mode=%d err=%v", avMode, err)
		}

		keepRef, err := st.PutBlob("keep.txt", "text/plain", []byte("referenced-content"))
		if err != nil {
			t.Fatal(err)
		}
		orphanRef, err := st.PutBlob("orphan.txt", "text/plain", []byte(strings.Repeat("orphan-", 4096)))
		if err != nil {
			t.Fatal(err)
		}
		strayFile := filepath.Join(dir, "blobs", "stray-untracked.bin")
		if err := os.WriteFile(strayFile, []byte(strings.Repeat("s", 16384)), 0o600); err != nil {
			t.Fatal(err)
		}

		bigChunk := strings.Repeat("E", 32768)
		if _, err := st.Mutate(func(tx *Tx) error {
			if err := tx.PutSession(&sessionv1.Session{
				SessionId: "s_settled",
				ProjectId: "p1",
				Status:    sessionv1.SessionStatus_SESSION_STATUS_IDLE,
			}); err != nil {
				return err
			}
			if err := tx.PutTurnItem(&sessionv1.TurnItem{
				SessionId:        "s_settled",
				ItemId:           "it_1",
				RunId:            "r_1",
				Kind:             sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE,
				Status:           "completed",
				Text:             "preserved conversation transcript",
				OutputBlobSha256: keepRef.BlobSha256,
			}); err != nil {
				return err
			}
			for i := 0; i < 200; i++ {
				if err := tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId: "s_settled",
					Type:      "item.updated",
					TextDelta: bigChunk,
				}); err != nil {
					return err
				}
			}
			if err := tx.PutSession(&sessionv1.Session{
				SessionId:   "s_running",
				ProjectId:   "p1",
				Status:      sessionv1.SessionStatus_SESSION_STATUS_RUNNING,
				ActiveRunId: "r_live",
			}); err != nil {
				return err
			}
			return tx.AppendEvent(&sessionv1.SessionEvent{
				SessionId: "s_running",
				Type:      "session.created",
			})
		}); err != nil {
			t.Fatal(err)
		}

		beforeStats, err := st.InspectStorage()
		if err != nil {
			t.Fatal(err)
		}
		if beforeStats.DBBytes < 5<<20 || beforeStats.ReclaimableDBBytes < 5<<20 {
			t.Fatalf("expected >=5 MiB DB and reclaimable bytes before compaction, got %+v", beforeStats)
		}
		if beforeStats.OrphanBlobsBytes < 16384 {
			t.Fatalf("expected stray blob counted in OrphanBlobsBytes, got %+v", beforeStats)
		}

		freed, err := st.CompactStorage(context.Background(), 0, true, nil)
		if err != nil {
			t.Fatalf("CompactStorage: %v", err)
		}
		if freed < 5<<20 {
			t.Fatalf("expected >=5 MiB freed, got %d", freed)
		}

		afterStats, err := st.InspectStorage()
		if err != nil {
			t.Fatal(err)
		}
		if afterStats.DBBytes > 512<<10 {
			t.Fatalf("expected compacted DB <=512 KiB, got %d bytes", afterStats.DBBytes)
		}

		// Conversation transcript and referenced blob remain intact; running session events remain intact.
		proj, err := st.Projection("s_settled")
		if err != nil || len(proj.Items) != 1 || proj.Items[0].Text != "preserved conversation transcript" {
			t.Fatalf("settled projection corrupted after CompactStorage: err=%v proj=%+v", err, proj)
		}
		if _, _, _, err := st.GetBlob(keepRef.BlobSha256); err != nil {
			t.Fatalf("referenced blob lost: %v", err)
		}
		if _, _, _, err := st.GetBlob(orphanRef.BlobSha256); err == nil {
			t.Fatal("expected unreferenced orphan blob pruned")
		}
		if _, err := os.Stat(strayFile); !os.IsNotExist(err) {
			t.Fatalf("expected stray file removed, err=%v", err)
		}
		liveEvs, err := st.EventsAfter("s_running", 0)
		if err != nil || len(liveEvs) != 1 {
			t.Fatalf("expected running session events preserved, got len=%d err=%v", len(liveEvs), err)
		}
	})

	t.Run("legacy auto_vacuum NONE store converts to INCREMENTAL on CompactStorage", func(t *testing.T) {
		dir := t.TempDir()
		dbPath := filepath.Join(dir, "sessions.db")
		// Pre-create DB with auto_vacuum=NONE (0) before store.Open runs migrations.
		legacyDB, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=auto_vacuum(0)&_pragma=journal_mode(WAL)")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := legacyDB.Exec("CREATE TABLE _seed(x INT); DROP TABLE _seed;"); err != nil {
			t.Fatal(err)
		}
		_ = legacyDB.Close()

		st, err := Open(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()

		_, _, _, avBefore, _ := sqlitedb.PageStats(st.reader)
		if avBefore != 0 {
			t.Fatalf("expected legacy store to start at auto_vacuum=0, got %d", avBefore)
		}

		bigChunk := strings.Repeat("L", 32768)
		if _, err := st.Mutate(func(tx *Tx) error {
			if err := tx.PutSession(&sessionv1.Session{
				SessionId: "s_leg",
				ProjectId: "p1",
				Status:    sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED,
			}); err != nil {
				return err
			}
			for i := 0; i < 120; i++ {
				if err := tx.AppendEvent(&sessionv1.SessionEvent{
					SessionId: "s_leg",
					Type:      "item.updated",
					TextDelta: bigChunk,
				}); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}

		freed, err := st.CompactStorage(context.Background(), 0, true, nil)
		if err != nil {
			t.Fatalf("legacy CompactStorage: %v", err)
		}
		if freed < 3<<20 {
			t.Fatalf("expected >=3 MiB freed on legacy store, got %d", freed)
		}
		_, _, _, avAfter, _ := sqlitedb.PageStats(st.reader)
		if avAfter != 2 {
			t.Fatalf("expected legacy store upgraded to auto_vacuum=2 (INCREMENTAL), got %d", avAfter)
		}
	})
}
