package kernel

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"
	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

func TestOfficeWorkingFile(t *testing.T) {
	ctx := context.Background()
	e, _, _ := openTestEngine(t, t.TempDir(), time.Minute)
	defer e.Close()
	owner := OwnerPrincipal("device", "Owner")
	repo := initGitProject(t)
	if err := e.SyncWorkspace("repo", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}
	original := []byte("uploaded")
	ref, err := e.st.PutBlob("report.docx", "application/octet-stream", original)
	if err != nil {
		t.Fatal(err)
	}
	start := func() *sessionv1.Session {
		res, err := e.StartSession(ctx, owner, &sessionv1.StartSessionRequest{ProjectId: "repo", ModelSelection: &sessionv1.ModelSelection{InstanceId: "scripted", Model: "scripted-fast"}, InitialPrompt: "say attached", Attachments: []*sessionv1.AttachmentRef{ref}})
		if err != nil {
			t.Fatal(err)
		}
		return waitForSessionStatus(t, e, owner, res.Session.SessionId, sessionv1.SessionStatus_SESSION_STATUS_IDLE).Session
	}
	a, b := start(), start()
	req := &sessionv1.SyncOfficeFileRequest{SessionId: a.SessionId, Path: ref.Name, BlobSha256: ref.BlobSha256}
	exchange := func() *sessionv1.SyncOfficeFileResponse {
		res, err := e.SyncOfficeFile(ctx, owner, req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	opened := exchange()
	if !bytes.Equal(opened.Data, original) {
		t.Fatal("wrong initial attachment")
	}
	req.Revision = opened.Revision
	if len(exchange().Data) > 0 {
		t.Fatal("unchanged file sent again")
	}
	req.Data = []byte("editor")
	ack := exchange()
	if exchange().Revision != ack.Revision {
		t.Fatal("lost response caused duplicate write")
	}
	runtimeFile := e.loadTurnAttachments(a.SessionId, []*sessionv1.AttachmentRef{ref})[0]
	if string(runtimeFile.Data) != "editor" || filepath.Base(runtimeFile.Path) != ref.Name {
		t.Fatal("runtime did not get working file")
	}
	if err := os.WriteFile(runtimeFile.Path, []byte("agent"), 0600); err != nil {
		t.Fatal(err)
	}
	req.Revision = ack.Revision
	if _, err := e.SyncOfficeFile(ctx, owner, req); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("stale write: %v", err)
	}
	req.Data = nil
	if string(exchange().Data) != "agent" {
		t.Fatal("agent change lost")
	}
	req.SessionId = b.SessionId
	if !bytes.Equal(exchange().Data, original) {
		t.Fatal("work leaked between sessions")
	}
	if data, _, _, err := e.st.GetBlob(ref.BlobSha256); err != nil || !bytes.Equal(data, original) {
		t.Fatal("immutable blob changed")
	}
	if _, err := e.SyncOfficeFile(ctx, nil, req); err == nil {
		t.Fatal("anonymous edit")
	}
	req.Path = "../escape.docx"
	if _, err := e.SyncOfficeFile(ctx, owner, req); err == nil {
		t.Fatal("escaping attachment")
	}
	req.BlobSha256 = ""
	wt := b.WorkspaceStrategy.WorktreePath
	outside := filepath.Join(t.TempDir(), "other.docx")
	if err := os.WriteFile(outside, original, 0600); err != nil {
		t.Fatal(err)
	}
	req.Path = outside
	if _, err := e.SyncOfficeFile(ctx, owner, req); err == nil {
		t.Fatal("outside workspace")
	}
	req.Path = "paper.xlsx"
	if err := os.WriteFile(filepath.Join(wt, req.Path), original, 0600); err != nil {
		t.Fatal(err)
	}
	req.Revision = exchange().Revision
	req.Data = []byte("sheet")
	exchange()
	if data, err := os.ReadFile(filepath.Join(wt, req.Path)); err != nil || !bytes.Equal(data, req.Data) {
		t.Fatal("workspace change missing")
	}
}
