package owner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	kstore "github.com/hermeshai/hermesh/internal/kernel/store"
)

// What a shared session's conversation shows opens on the other person's
// device, through both devices, the center and the machine; nothing else of
// the folder does, and nothing after the share ended (docs/collaboration.md
// §4.4.6).
func TestSharedSessionFiles(t *testing.T) {
	l := newShareLab(t)
	bg := context.Background()
	an, bo := l.newOwner("An"), l.newOwner("Bo")
	m, shared, private := an.newMachine()
	dir := t.TempDir()
	for name, text := range map[string]string{"report.md": "# Done", "notes.txt": "not mentioned", ".env": "TOKEN=1"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Sessions().SyncWorkspace("repo", dir, "", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{shared, private} {
		if _, err := m.Sessions().Store().Mutate(func(tx *kstore.Tx) error {
			s, err := m.Sessions().Store().Session(id)
			if err != nil {
				return err
			}
			s = proto.Clone(s).(*sessionv1.Session)
			s.ProjectId = "repo"
			if err := tx.PutSession(s); err != nil {
				return err
			}
			return tx.PutTurnItem(&sessionv1.TurnItem{SessionId: id, ItemId: "it_2", RunId: "run_1", Seq: 2,
				Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE, Text: "See [the report](report.md) and `.env`."})
		}); err != nil {
			t.Fatal(err)
		}
	}
	a, b := an.newDevice(), bo.newDevice()
	share := l.share(a, b, m.MachineID(), shared)
	l.eventually("Bo sees the shared session", func() bool {
		s := b.state().SharedWithMe
		return len(s) == 1 && s[0].Online && s[0].Session != nil
	})

	read := func(session, path string) (*sessionv1.ReadFileResponse, error) {
		return b.sessions.ReadFile(bg, &sessionv1.ReadFileRequest{SessionId: session, RunId: "run_1", Path: path})
	}
	if got, err := read(shared, "report.md"); err != nil || got.Text != "# Done" || got.Folder != "" {
		t.Fatalf("Bo opens the report: %v, %v", got, err)
	}
	if got, err := b.sessions.ReadFileBytes(bg, &sessionv1.ReadFileBytesRequest{SessionId: shared, RunId: "run_1", Path: "report.md"}); err != nil || string(got.Data) != "# Done" {
		t.Fatalf("Bo saves the report: %v, %v", got, err)
	}
	res, err := b.sessions.ResolveFiles(bg, &sessionv1.ResolveFilesRequest{SessionId: shared, RunId: "run_1", Paths: []string{"report.md", "notes.txt", ".env"}})
	if err != nil || res.Files[0].Kind != sessionv1.FileRefKind_FILE_REF_KIND_FILE ||
		res.Files[1].Kind != sessionv1.FileRefKind_FILE_REF_KIND_OUTSIDE || res.Files[2].Kind != sessionv1.FileRefKind_FILE_REF_KIND_OUTSIDE {
		t.Fatalf("Bo's links: %v, %v", res, err)
	}
	for _, p := range []string{"notes.txt", ".env", "../report.md", filepath.Join(dir, "notes.txt")} {
		if got, err := read(shared, p); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("Bo reads %s: %v, %v", p, got, err)
		}
	}
	if got, err := read(private, "report.md"); err == nil {
		t.Errorf("Bo reads a file of a session not shared: %v", got)
	}
	if got, err := b.sessions.ListFiles(bg, &sessionv1.ListFilesRequest{SessionId: shared}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("Bo lists the folder: %v, %v", got, err)
	}

	if _, err := a.local.RevokeShare(bg, &localv1.RevokeShareRequest{ShareId: share}); err != nil {
		t.Fatal(err)
	}
	l.eventually("Bo no longer has the session", func() bool { return len(b.state().SharedWithMe) == 0 })
	if got, err := read(shared, "report.md"); err == nil {
		t.Fatalf("Bo opens the report after the share ended: %v", got)
	}
	var kept int
	if err := b.d.owner().st.db.QueryRow(`SELECT count(*) FROM session_files_kept WHERE session_id = ?`, shared).Scan(&kept); err != nil || kept != 0 {
		t.Fatalf("kept on Bo's device after the share ended: %d, %v", kept, err)
	}
}
