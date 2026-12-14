package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/sqlitedb"
)

const (
	receiptAndTombstoneTTL = 30 * 24 * time.Hour
	staleBlobTmpAge        = 5 * time.Minute
)

// StorageStats summarizes the on-disk footprint and lossless reclaimable space
// of sessions.db and its content-addressed blobs directory.
type StorageStats struct {
	DBBytes            uint64
	ReclaimableDBBytes uint64
	BlobsBytes         uint64
	OrphanBlobsBytes   uint64
}

// V1SessionsMigrated reports whether the one-time v1-sessions import from
// legacy hermeshd.db finished without error.
func (s *Store) V1SessionsMigrated() bool {
	for _, st := range s.steps {
		if st.Name == "v1-sessions" {
			return st.Err == nil
		}
	}
	return false
}

func dirRegularBytes(dir string) uint64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var total uint64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if fi, iErr := e.Info(); iErr == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
			total += uint64(fi.Size())
		}
	}
	return total
}

// InspectStorage computes the byte footprint and lossless reclaimable space of
// sessions.db and blobs/ without scanning multi-gigabyte event logs.
func (s *Store) InspectStorage() (StorageStats, error) {
	var out StorageStats
	out.DBBytes = sqlitedb.FileBytes(s.path)

	pageSize, pageCount, freelistCount, _, err := sqlitedb.PageStats(s.reader)
	if err == nil && pageSize > 0 {
		freelistBytes := uint64(max(0, freelistCount*pageSize))
		usedBytes := uint64(max(0, (pageCount-freelistCount)*pageSize))

		var hasSettledEvents int
		_ = s.reader.QueryRow(
			`SELECT EXISTS(
				SELECT 1 FROM session_events se
				LEFT JOIN sessions s ON s.session_id = se.session_id
				WHERE s.session_id IS NULL OR s.archived = 1 OR s.status IN (?, ?)
				LIMIT 1
			)`,
			int32(sessionv1.SessionStatus_SESSION_STATUS_IDLE),
			int32(sessionv1.SessionStatus_SESSION_STATUS_CRASHED),
		).Scan(&hasSettledEvents)

		var reclaimableEvents uint64
		if hasSettledEvents != 0 {
			if usedBytes <= 64<<20 {
				var sum int64
				_ = s.reader.QueryRow(
					`SELECT COALESCE(SUM(LENGTH(se.payload) + 32), 0)
					 FROM session_events se
					 LEFT JOIN sessions s ON s.session_id = se.session_id
					 WHERE s.session_id IS NULL OR s.archived = 1 OR s.status IN (?, ?)`,
					int32(sessionv1.SessionStatus_SESSION_STATUS_IDLE),
					int32(sessionv1.SessionStatus_SESSION_STATUS_CRASHED),
				).Scan(&sum)
				if sum > 0 {
					reclaimableEvents = uint64(sum)
				}
			} else {
				// Avoid scanning multi-GB session_events B-trees: sum the small kept
				// projection tables plus any actively running sessions' events instead.
				var keptPayload int64
				for _, tbl := range []string{"sessions", "runs", "turn_items", "checkpoints", "runtime_requests", "provider_sessions", "background_tasks"} {
					var part int64
					_ = s.reader.QueryRow(`SELECT COALESCE(SUM(LENGTH(payload) + 64), 0) FROM ` + tbl).Scan(&part)
					keptPayload += part
				}
				var activeEv int64
				_ = s.reader.QueryRow(
					`SELECT COALESCE(SUM(LENGTH(se.payload) + 48), 0)
					 FROM session_events se
					 JOIN sessions s ON s.session_id = se.session_id
					 WHERE s.archived = 0 AND s.status NOT IN (?, ?)`,
					int32(sessionv1.SessionStatus_SESSION_STATUS_IDLE),
					int32(sessionv1.SessionStatus_SESSION_STATUS_CRASHED),
				).Scan(&activeEv)
				keptPayload += activeEv
				keptEst := uint64(max(0, keptPayload))*5/4 + (1 << 20)
				if usedBytes > keptEst {
					reclaimableEvents = usedBytes - keptEst
				}
			}
		}
		out.ReclaimableDBBytes = min(out.DBBytes, freelistBytes+reclaimableEvents)
	}

	known := map[string]struct{}{}
	if rows, qErr := s.reader.Query(`SELECT sha256 FROM blobs`); qErr == nil {
		for rows.Next() {
			var d string
			if rows.Scan(&d) == nil && d != "" {
				known[d] = struct{}{}
			}
		}
		_ = rows.Close()
	}
	if entries, dErr := os.ReadDir(s.blobsDir); dErr == nil {
		now := time.Now()
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			fi, iErr := e.Info()
			if iErr != nil || !fi.Mode().IsRegular() || fi.Size() <= 0 {
				continue
			}
			sz := uint64(fi.Size())
			out.BlobsBytes += sz
			name := e.Name()
			if _, ok := known[name]; !ok {
				if strings.HasSuffix(name, ".tmp") && now.Sub(fi.ModTime()) < staleBlobTmpAge {
					continue
				}
				out.OrphanBlobsBytes += sz
			}
		}
	}
	return out, nil
}

// CompactStorage reclaims lossless space in sessions.db and blobs/:
//   - Prunes unreferenced blob rows and stray/stale blob files on disk;
//   - Deletes settled session_events (archived, orphaned, and IDLE/CRASHED older than minIdleAge),
//     keeping all session transcripts (turn_items, runs, checkpoints) 100% intact;
//   - Deletes expired (>30d) command_receipts and deleted_sessions sync tombstones;
//   - Shrinks free SQLite pages online (incremental_vacuum, or one-time VACUUM upgrade when allowFullVacuum is true).
func (s *Store) CompactStorage(ctx context.Context, minIdleAge time.Duration, allowFullVacuum bool, diskFreeFn func(string) (uint64, bool)) (uint64, error) {
	before := sqlitedb.FileBytes(s.path) + dirRegularBytes(s.blobsDir)

	var allDigests []string
	if rows, err := s.reader.Query(`SELECT sha256 FROM blobs`); err == nil {
		for rows.Next() {
			var d string
			if rows.Scan(&d) == nil && d != "" {
				allDigests = append(allDigests, d)
			}
		}
		_ = rows.Close()
	}
	if len(allDigests) > 0 {
		s.PruneBlobs(allDigests)
	}

	known := map[string]struct{}{}
	if rows, err := s.reader.Query(`SELECT sha256 FROM blobs`); err == nil {
		for rows.Next() {
			var d string
			if rows.Scan(&d) == nil && d != "" {
				known[d] = struct{}{}
			}
		}
		_ = rows.Close()
	}
	if entries, err := os.ReadDir(s.blobsDir); err == nil {
		now := time.Now()
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if _, ok := known[name]; ok {
				continue
			}
			if strings.HasSuffix(name, ".tmp") {
				if fi, iErr := e.Info(); iErr == nil && now.Sub(fi.ModTime()) < staleBlobTmpAge {
					continue
				}
			}
			_ = os.Remove(filepath.Join(s.blobsDir, name))
		}
	}

	now := time.Now()
	ttlCutoffMs := now.Add(-receiptAndTombstoneTTL).UnixMilli()

	s.writeMu.Lock()
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		_, err = tx.ExecContext(ctx, `DELETE FROM session_events WHERE NOT EXISTS (SELECT 1 FROM sessions s WHERE s.session_id = session_events.session_id)`)
		if err == nil {
			_, err = tx.ExecContext(ctx, `DELETE FROM session_events WHERE session_id IN (SELECT session_id FROM sessions WHERE archived = 1)`)
		}
		if err == nil {
			if minIdleAge <= 0 {
				_, err = tx.ExecContext(ctx,
					`DELETE FROM session_events WHERE session_id IN (SELECT session_id FROM sessions WHERE status IN (?, ?))`,
					int32(sessionv1.SessionStatus_SESSION_STATUS_IDLE),
					int32(sessionv1.SessionStatus_SESSION_STATUS_CRASHED),
				)
			} else {
				idleCutoffMs := now.Add(-minIdleAge).UnixMilli()
				_, err = tx.ExecContext(ctx,
					`DELETE FROM session_events WHERE session_id IN (SELECT session_id FROM sessions WHERE status IN (?, ?) AND updated_at < ?)`,
					int32(sessionv1.SessionStatus_SESSION_STATUS_IDLE),
					int32(sessionv1.SessionStatus_SESSION_STATUS_CRASHED),
					idleCutoffMs,
				)
			}
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `DELETE FROM command_receipts WHERE created_at < ?`, ttlCutoffMs)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `DELETE FROM message_proposals WHERE status != ? AND updated_at < ?`,
				int32(sessionv1.ProposalStatus_PROPOSAL_STATUS_PENDING), now.Add(-ProposalRetention).UnixMilli())
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `DELETE FROM deleted_sessions WHERE deleted_at < ?`, ttlCutoffMs)
		}
		if err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
	}
	if err == nil {
		err = sqlitedb.ReclaimSpace(ctx, s.path, s.writer, allowFullVacuum, diskFreeFn)
	}
	s.writeMu.Unlock()

	after := sqlitedb.FileBytes(s.path) + dirRegularBytes(s.blobsDir)
	var freed uint64
	if before > after {
		freed = before - after
	}
	return freed, err
}
