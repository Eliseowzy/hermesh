package machine

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	"github.com/hermeshai/hermesh/internal/sqlitedb"
	"github.com/hermeshai/hermesh/pkg/metrics"
)

var migrations = []sqlitedb.Migration{
	{Version: 1, Description: "initial_machine_schema", SQL: `
CREATE TABLE kv (key TEXT PRIMARY KEY, value BLOB NOT NULL);
CREATE TABLE projects (
  project_id TEXT PRIMARY KEY,
  path TEXT NOT NULL,
  default_base_ref TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE sessions (
  session_id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL,
  agent TEXT NOT NULL,
  preset INTEGER NOT NULL,
  status INTEGER NOT NULL,
  created_by TEXT NOT NULL,
  grant_id TEXT NOT NULL,
  model TEXT NOT NULL,
  provider_ref TEXT NOT NULL,
  base_commit TEXT NOT NULL,
  branch TEXT NOT NULL,
  worktree TEXT NOT NULL,
  pgid INTEGER NOT NULL,
  progress BLOB,
  error TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE TABLE session_events (
  session_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  payload BLOB NOT NULL,
  PRIMARY KEY (session_id, seq)
);
CREATE TABLE turns (
  session_id TEXT NOT NULL,
  turn INTEGER NOT NULL,
  commit_sha TEXT NOT NULL,
  PRIMARY KEY (session_id, turn)
);
CREATE TABLE idempotency (
  client_id TEXT NOT NULL,
  key TEXT NOT NULL,
  session_id TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (client_id, key)
);
CREATE TABLE grants_seen (grant_id TEXT PRIMARY KEY, version INTEGER NOT NULL);
`},
	{Version: 2, Description: "add_workspace_column", SQL: `
ALTER TABLE projects ADD COLUMN workspace INTEGER NOT NULL DEFAULT 1;
ALTER TABLE sessions ADD COLUMN workspace INTEGER NOT NULL DEFAULT 1;
`},
	{Version: 3, Description: "add_session_question_timeout", SQL: `
ALTER TABLE sessions ADD COLUMN question_timeout INTEGER NOT NULL DEFAULT -1;
`},
	{Version: 4, Description: "add_project_description", SQL: `
ALTER TABLE projects ADD COLUMN description TEXT NOT NULL DEFAULT '';
`},
	{Version: 5, Description: "add_session_result", SQL: `
ALTER TABLE sessions ADD COLUMN result TEXT NOT NULL DEFAULT '';
`},
	{Version: 6, Description: "drop_session_preset", SQL: `
ALTER TABLE sessions DROP COLUMN preset;
`},
	{Version: 7, Description: "add_session_title", SQL: `
ALTER TABLE sessions ADD COLUMN title TEXT NOT NULL DEFAULT '';
`},
	{Version: 8, Description: "index_sessions_by_update", SQL: `
CREATE INDEX sessions_by_update ON sessions(updated_at, session_id);
`},
	{Version: 9, Description: "add_project_agents", SQL: `
ALTER TABLE projects ADD COLUMN agents TEXT NOT NULL DEFAULT '';
`},
	{Version: 10, Description: "create_turn_usage", SQL: `
CREATE TABLE turn_usage (
  session_id TEXT NOT NULL,
  turn INTEGER NOT NULL,
  ended_at INTEGER NOT NULL,
  input_tokens INTEGER NOT NULL,
  output_tokens INTEGER NOT NULL,
  PRIMARY KEY (session_id, turn)
);
CREATE INDEX turn_usage_by_end ON turn_usage(ended_at);
`},
	{Version: 11, Description: "create_deleted_sessions", SQL: `
CREATE TABLE deleted_sessions (
  session_id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL,
  agent TEXT NOT NULL,
  created_by TEXT NOT NULL,
  grant_id TEXT NOT NULL,
  deleted_at INTEGER NOT NULL
);
`},
	{Version: 12, Description: "create_tool_outputs", SQL: `
CREATE TABLE tool_outputs (
  session_id TEXT NOT NULL,
  call_id TEXT NOT NULL,
  size INTEGER NOT NULL,
  data BLOB NOT NULL,
  PRIMARY KEY (session_id, call_id)
);
`},
	{Version: 13, Description: "add_session_effort_and_speed", SQL: `
ALTER TABLE sessions ADD COLUMN effort TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN speed INTEGER NOT NULL DEFAULT 0;
`},
	{Version: 14, Description: "add_turn_usage_started_at", SQL: `
ALTER TABLE turn_usage ADD COLUMN started_at INTEGER NOT NULL DEFAULT 0;
`},
	{Version: 15, Description: "add_session_conversation", SQL: `
ALTER TABLE sessions ADD COLUMN conversation TEXT NOT NULL DEFAULT '';
`},
	{Version: 16, Description: "add_session_agent_model_and_effort", SQL: `
ALTER TABLE sessions ADD COLUMN agent_model TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN agent_effort TEXT NOT NULL DEFAULT '';
`},
	{Version: 17, Description: "create_work_metrics_tables", SQL: `
DROP INDEX turn_usage_by_end;
DROP TABLE turn_usage;
DELETE FROM kv WHERE key = 'turn_usage_backfilled';
CREATE TABLE work_keys (
  k INTEGER PRIMARY KEY,
  client TEXT NOT NULL,
  agent TEXT NOT NULL,
  project_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  UNIQUE (client, agent, project_id)
);
CREATE TABLE work_sessions (
  n INTEGER PRIMARY KEY,
  session_id TEXT NOT NULL UNIQUE,
  k INTEGER NOT NULL,
  status INTEGER NOT NULL,
  failed INTEGER NOT NULL DEFAULT 0,
  turns INTEGER NOT NULL DEFAULT 0,
  turn_start INTEGER NOT NULL DEFAULT 0,
  turn_k INTEGER NOT NULL DEFAULT 0,
  seq INTEGER NOT NULL
);
CREATE INDEX work_sessions_by_seq ON work_sessions(seq);
CREATE TABLE work_quarters (
  q INTEGER NOT NULL,
  k INTEGER NOT NULL,
  n INTEGER NOT NULL,
  PRIMARY KEY (q, k, n)
) WITHOUT ROWID;
CREATE TABLE work_measures (
  q INTEGER NOT NULL,
  k INTEGER NOT NULL,
  turns INTEGER NOT NULL DEFAULT 0,
  failed_turns INTEGER NOT NULL DEFAULT 0,
  input_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  busy_seconds INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (q, k)
) WITHOUT ROWID;
CREATE TABLE work_hours (
  h INTEGER PRIMARY KEY,
  seq INTEGER NOT NULL
);
CREATE INDEX work_hours_by_seq ON work_hours(seq);
`},
	{Version: 18, Description: "clear_project_agents", SQL: `
UPDATE projects SET agents = '';
`},
	{Version: 19, Description: "add_project_group_members", SQL: `
ALTER TABLE projects ADD COLUMN members TEXT NOT NULL DEFAULT '';
`},
	{Version: 20, Description: "add_project_group_members_off", SQL: `
ALTER TABLE projects ADD COLUMN members_off TEXT NOT NULL DEFAULT '';
`},
}

// Store manages machine-level KV, projects, grant replay protection, and work
// counts. Session runtime state and events live in internal/kernel/store.
type Store struct {
	path    string
	db, rdb *sql.DB
	ckpt    *sqlitedb.Checkpointer

	workMu     sync.Mutex
	workStore  []byte
	workSeq    int64
	workSeqNow atomic.Int64
	workKeys   map[workWho]int64

	projectsMu     sync.Mutex
	projectsGen    atomic.Uint64
	projectsAtGen  uint64
	projectsLoaded bool
	projectsCache  []Project
}

func OpenStore(path string) (*Store, error) {
	db, err := sqlitedb.Open(path, migrations)
	if err != nil {
		return nil, err
	}
	rdb, err := sqlitedb.OpenReader(path)
	if err != nil {
		db.Close()
		return nil, err
	}
	ckpt, err := sqlitedb.StartCheckpointer(path, db, 200*time.Millisecond, mCheckpoint.Observe)
	if err != nil {
		rdb.Close()
		db.Close()
		return nil, err
	}
	walOnce.Do(func() {
		metrics.Default.GaugeFunc("hermesh_machine_db_bytes", func() int64 {
			st, err := os.Stat(path)
			if err != nil {
				return 0
			}
			return st.Size()
		})
		metrics.Default.GaugeFunc("hermesh_machine_wal_bytes", func() int64 {
			st, err := os.Stat(path + "-wal")
			if err != nil {
				return 0
			}
			return st.Size()
		})
	})
	st := &Store{path: path, db: db, rdb: rdb, ckpt: ckpt}
	if err := st.openWork(); err != nil {
		st.Close()
		return nil, err
	}
	return st, nil
}

var walOnce sync.Once

var mCheckpoint = metrics.Default.Histogram("hermesh_machine_wal_checkpoint_seconds")

func (s *Store) Close() error {
	s.ckpt.Close()
	s.rdb.Close()
	return s.db.Close()
}

func (s *Store) FileBytes() uint64 {
	if s == nil || s.path == "" {
		return 0
	}
	return sqlitedb.FileBytes(s.path)
}

func (s *Store) ReclaimableBytes(v1Migrated bool) uint64 {
	if s == nil || s.path == "" {
		return 0
	}
	total := sqlitedb.FileBytes(s.path)
	pageSize, pageCount, freelistCount, _, err := sqlitedb.PageStats(s.rdb)
	if err != nil || pageSize <= 0 {
		return 0
	}
	freelistBytes := uint64(max(0, freelistCount*pageSize))
	usedBytes := uint64(max(0, (pageCount-freelistCount)*pageSize))
	if !v1Migrated {
		return min(total, freelistBytes)
	}
	var hasLegacy int
	_ = s.rdb.QueryRow(`SELECT EXISTS(SELECT 1 FROM session_events LIMIT 1) OR EXISTS(SELECT 1 FROM tool_outputs LIMIT 1)`).Scan(&hasLegacy)
	if hasLegacy == 0 {
		return min(total, freelistBytes)
	}
	var kept int64
	for _, q := range []string{
		`SELECT COALESCE(SUM(LENGTH(key)+LENGTH(value)+32), 0) FROM kv`,
		`SELECT COALESCE(COUNT(*)*256, 0) FROM projects`,
		`SELECT COALESCE(COUNT(*)*128, 0) FROM work_sessions`,
		`SELECT COALESCE(COUNT(*)*64, 0) FROM work_measures`,
	} {
		var part int64
		_ = s.rdb.QueryRow(q).Scan(&part)
		kept += part
	}
	keptEst := uint64(max(0, kept))*5/4 + (256 << 10)
	var legacyBytes uint64
	if usedBytes > keptEst {
		legacyBytes = usedBytes - keptEst
	}
	return min(total, freelistBytes+legacyBytes)
}

func (s *Store) CompactStorage(ctx context.Context, v1Migrated, allowFullVacuum bool, diskFreeFn func(string) (uint64, bool)) (uint64, error) {
	if s == nil || s.path == "" {
		return 0, nil
	}
	before := sqlitedb.FileBytes(s.path)
	cutoff := time.Now().Add(-30 * 24 * time.Hour).Unix()
	_, _ = s.db.ExecContext(ctx, `DELETE FROM idempotency WHERE created_at < ?`, cutoff)
	if v1Migrated {
		for _, tbl := range []string{"session_events", "tool_outputs", "turns", "deleted_sessions", "sessions"} {
			if _, err := s.db.ExecContext(ctx, `DELETE FROM `+tbl); err != nil {
				return 0, err
			}
		}
	}
	err := sqlitedb.ReclaimSpace(ctx, s.path, s.db, allowFullVacuum, diskFreeFn)
	after := sqlitedb.FileBytes(s.path)
	var freed uint64
	if before > after {
		freed = before - after
	}
	return freed, err
}

func (s *Store) Get(key string) ([]byte, error) {
	var v []byte
	err := s.rdb.QueryRow(`SELECT value FROM kv WHERE key=?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

func (s *Store) Set(key string, v []byte) error {
	_, err := s.db.Exec(`INSERT INTO kv(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, v)
	return err
}

func (s *Store) Delete(key string) error {
	_, err := s.db.Exec(`DELETE FROM kv WHERE key=?`, key)
	return err
}

func (s *Store) GetProto(key string, m proto.Message) (bool, error) {
	b, err := s.Get(key)
	if err != nil || b == nil {
		return false, err
	}
	return true, proto.Unmarshal(b, m)
}

func (s *Store) SetProto(key string, m proto.Message) error {
	b, err := proto.Marshal(m)
	if err != nil {
		return err
	}
	return s.Set(key, b)
}

type Project struct {
	ID             string
	Path           string
	DefaultBaseRef string
	Workspace      identityv1.Workspace
	Description    string
	// A project group's members (docs/project-groups.md); a group's Path is its root folder,
	// empty without one. Off: those new sessions leave out unless asked for (§3.3).
	Members, Off []string
}

func (p *Project) InPlace() bool { return p.Workspace == identityv1.Workspace_WORKSPACE_IN_PLACE }

// Group: it is a project group.
func (p *Project) Group() bool { return len(p.Members) > 0 }

func splitMembers(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

func (s *Store) Projects() ([]Project, error) {
	gen := s.projectsGen.Load()
	s.projectsMu.Lock()
	if s.projectsLoaded && s.projectsAtGen == gen {
		out := make([]Project, len(s.projectsCache))
		copy(out, s.projectsCache)
		s.projectsMu.Unlock()
		return out, nil
	}
	s.projectsMu.Unlock()

	rows, err := s.rdb.Query(`SELECT project_id, path, default_base_ref, workspace, description, members, members_off FROM projects ORDER BY project_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		var p Project
		var members, off string
		if err := rows.Scan(&p.ID, &p.Path, &p.DefaultBaseRef, &p.Workspace, &p.Description, &members, &off); err != nil {
			return nil, err
		}
		p.Members, p.Off = splitMembers(members), splitMembers(off)
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	s.projectsMu.Lock()
	if s.projectsGen.Load() == gen {
		cached := make([]Project, len(out))
		copy(cached, out)
		s.projectsCache = cached
		s.projectsAtGen = gen
		s.projectsLoaded = true
	}
	s.projectsMu.Unlock()
	return out, nil
}

func (s *Store) Project(id string) (*Project, error) {
	p := &Project{}
	var members, off string
	err := s.rdb.QueryRow(`SELECT project_id, path, default_base_ref, workspace, description, members, members_off FROM projects WHERE project_id=?`, id).Scan(&p.ID, &p.Path, &p.DefaultBaseRef, &p.Workspace, &p.Description, &members, &off)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	p.Members, p.Off = splitMembers(members), splitMembers(off)
	return p, err
}

func (s *Store) PutProject(p Project) error {
	s.projectsGen.Add(1)
	_, err := s.db.Exec(`INSERT INTO projects(project_id,path,default_base_ref,workspace,description,members,members_off,created_at) VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(project_id) DO UPDATE SET path=excluded.path, default_base_ref=excluded.default_base_ref, workspace=excluded.workspace, description=excluded.description, members=excluded.members, members_off=excluded.members_off`,
		p.ID, p.Path, p.DefaultBaseRef, int(p.Workspace), p.Description, strings.Join(p.Members, ","), strings.Join(p.Off, ","), time.Now().Unix())
	s.projectsMu.Lock()
	s.projectsGen.Add(1)
	s.projectsLoaded = false
	s.projectsMu.Unlock()
	return err
}

func (s *Store) DeleteProject(id string) error {
	s.projectsGen.Add(1)
	_, err := s.db.Exec(`DELETE FROM projects WHERE project_id=?`, id)
	s.projectsMu.Lock()
	s.projectsGen.Add(1)
	s.projectsLoaded = false
	s.projectsMu.Unlock()
	return err
}

// SeeGrantVersion records v and returns the highest version seen.
func (s *Store) SeeGrantVersion(grantID string, v uint64) (uint64, error) {
	if _, err := s.db.Exec(`INSERT INTO grants_seen(grant_id,version) VALUES(?,?)
		ON CONFLICT(grant_id) DO UPDATE SET version=max(version, excluded.version)`, grantID, v); err != nil {
		return 0, err
	}
	var max uint64
	err := s.db.QueryRow(`SELECT version FROM grants_seen WHERE grant_id=?`, grantID).Scan(&max)
	return max, err
}
