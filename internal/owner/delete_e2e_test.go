package owner

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel"
	kstore "github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/relay"
)

// End-to-end verification matching mobile's in-process binary Protobuf FFI path
// (Connect application/proto -> ownerSessionService.DeleteSession -> relay -> remote machine):
// deleting a worktree session with checkpoints, blobs, and a session directory succeeds
// promptly without context deadline exceeded and cleans up local cache + remote resources.
func TestRemoteMobileDeleteSessionWithWorktreeCheckpointsAndBlobs(t *testing.T) {
	dir := t.TempDir()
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
		Label:           "iPhone",
		IssuedAt:        timestamppb.Now(),
	}, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveClaim(ownerID, chain, devCert); err != nil {
		t.Fatal(err)
	}

	machDir := filepath.Join(dir, "machine")
	mach, err := machine.Open(machine.Config{DataDir: machDir})
	if err != nil {
		t.Fatal(err)
	}
	machID := mach.MachineID()
	machCert, err := identity.Sign(&identityv1.MachineCert{
		OwnerId:          ownerID,
		MachineId:        machID,
		MachinePublicKey: mach.PublicKeySPKI(),
		IssuedAt:         timestamppb.Now(),
	}, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutMachineCert(ownerID, machID, machCert); err != nil {
		t.Fatal(err)
	}

	rs, err := relay.New(relay.Config{Backend: st})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rs.Close() })
	srv := httptest.NewServer(rs.Handler())
	t.Cleanup(srv.Close)

	if err := mach.Install(ownerID, srv.URL, chain, machCert); err != nil {
		t.Fatal(err)
	}
	machCtx, machCancel := context.WithCancel(context.Background())
	machDone := make(chan struct{})
	go func() {
		defer close(machDone)
		_ = mach.Run(machCtx)
	}()
	t.Cleanup(func() {
		machCancel()
		<-machDone
		mach.Close()
	})

	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
		{"add", "."},
		{"commit", "-m", "init"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	eng := mach.Sessions()
	if err := eng.SyncWorkspace("demo", repo, "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	sid := "s_" + kernel.SessionPrefix(machID) + "_01jtestmobiledelete000001"
	wtPath, branch, _, err := eng.VCS().PrepareWorktree(ctx, repo, sid, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	var cps []*sessionv1.Checkpoint
	for i := uint32(1); i <= 4; i++ {
		cp, err := eng.VCS().CaptureCheckpoint(ctx, wtPath, "cp_"+string(rune('0'+i)), sid, "run_1", i, "")
		if err != nil || cp == nil {
			t.Fatalf("CaptureCheckpoint #%d: %v %+v", i, err, cp)
		}
		cps = append(cps, cp)
	}
	blobRef, err := eng.Store().PutBlob("demo.html", "text/html", []byte("<html>demo</html>"))
	if err != nil {
		t.Fatal(err)
	}
	sessDir := filepath.Join(machDir, "sessions", sid)
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessDir, "scratch.tmp"), []byte("tmp"), 0o600); err != nil {
		t.Fatal(err)
	}

	sess := &sessionv1.Session{
		SessionId: sid,
		MachineId: machID,
		ProjectId: "demo",
		Title:     "通知内容优化",
		Status:    sessionv1.SessionStatus_SESSION_STATUS_IDLE,
		CreatedBy: ownerID,
		WorkspaceStrategy: &sessionv1.WorkspaceStrategy{
			Mode:         identityv1.Workspace_WORKSPACE_WORKTREE,
			WorktreePath: wtPath,
			Branch:       branch,
		},
	}
	if _, err := eng.Store().Mutate(func(tx *kstore.Tx) error {
		if err := tx.PutSession(sess); err != nil {
			return err
		}
		for _, cp := range cps {
			if err := tx.PutCheckpoint(cp); err != nil {
				return err
			}
		}
		return tx.PutTurnItem(&sessionv1.TurnItem{
			SessionId:        sid,
			ItemId:           "it_1",
			RunId:            "run_1",
			Seq:              1,
			OutputBlobSha256: blobRef.BlobSha256,
		})
	}); err != nil {
		t.Fatal(err)
	}

	d, err := Open(Config{DataDir: filepath.Join(dir, "iphone"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	o := d.owner()
	if err := o.saveIdentity(ownerID, srv.URL, rootPub, chain, devKey, devCert, ""); err != nil {
		t.Fatal(err)
	}
	// Wait until remote machine is reachable over the relay before seeding local cache.
	svc := &ownerSessionService{d: d}
	var readyErr error
	for range 50 {
		if _, readyErr = svc.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sid}); readyErr == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if readyErr != nil {
		t.Fatalf("remote machine not reachable: %v", readyErr)
	}
	o.cacheSession(sess, &sessionv1.SessionProjection{
		Session:     sess,
		Checkpoints: cps,
	})

	// Invoke DeleteSession via the exact Connect binary Protobuf handler used by mobile FFI.
	reqBytes, err := proto.Marshal(&sessionv1.DeleteSessionRequest{
		CommandId: "cmd_del_1",
		SessionId: sid,
	})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://inproc/hermesh.session.v1.SessionService/DeleteSession", bytes.NewReader(reqBytes))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/proto")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("Accept-Encoding", "identity")

	rec := httptest.NewRecorder()
	d.LocalHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DeleteSession HTTP %d: %s", rec.Code, rec.Body.String())
	}

	// Remote DB record, local owner cache, checkpoints, and blobs are gone immediately.
	if o.cachedProjection(sid) != nil {
		t.Fatalf("expected deleted session removed from owner cache")
	}
	if _, err := eng.Store().Session(sid); err == nil {
		t.Fatalf("expected session removed from machine store")
	}
	if _, _, _, err := eng.Store().GetBlob(blobRef.BlobSha256); err == nil {
		t.Fatalf("expected session blob pruned on machine")
	}
	refsOut, err := exec.Command("git", "-C", repo, "for-each-ref", "refs/hermesh/checkpoints/"+sid+"/").CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(refsOut)) != "" {
		t.Fatalf("expected checkpoint refs removed, got %q", string(refsOut))
	}

	// Worktree and session data dir finish async removal on the machine.
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, wtErr := os.Stat(wtPath)
		_, dirErr := os.Stat(sessDir)
		if os.IsNotExist(wtErr) && os.IsNotExist(dirErr) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected remote worktree and session dir removed: wtErr=%v dirErr=%v", wtErr, dirErr)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
