package store

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

func TestPruneBlobsSinglePassPreservesReferencedAndPrunesOrphans(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	put := func(label string) string {
		t.Helper()
		ref, err := st.PutBlob(label+".txt", "text/plain", []byte("content-"+label))
		if err != nil {
			t.Fatalf("PutBlob(%s): %v", label, err)
		}
		return ref.BlobSha256
	}

	inTurnItem := put("turn_item")
	inRun := put("run")
	inReq := put("runtime_request")
	inTurnImg := put("turn_image")
	inEmbeddedHex := put("embedded_hex")

	// Also create >500 orphan blobs to exercise chunked turn_image_blobs IN (...) queries
	// and verify multi-blob single-pass pruning removes every unreferenced digest.
	orphans := make([]string, 520)
	for i := range orphans {
		orphans[i] = put(fmt.Sprintf("orphan-%d", i))
	}

	if _, err := st.Mutate(func(tx *Tx) error {
		if err := tx.PutSession(&sessionv1.Session{SessionId: "s_keep", ProjectId: "p1"}); err != nil {
			return err
		}
		if err := tx.PutTurnItem(&sessionv1.TurnItem{
			SessionId:        "s_keep",
			ItemId:           "it_1",
			RunId:            "r_1",
			Seq:              1,
			OutputBlobSha256: inTurnItem,
			Text:             "prefixa" + inEmbeddedHex + "beef99",
		}); err != nil {
			return err
		}
		if err := tx.PutRun(&sessionv1.Run{
			SessionId: "s_keep",
			RunId:     "r_1",
			Ordinal:   1,
			Attachments: []*sessionv1.AttachmentRef{
				{BlobSha256: inRun, Name: "run.txt"},
			},
		}); err != nil {
			return err
		}
		if err := tx.PutRuntimeRequest(&sessionv1.RuntimeRequest{
			RequestId:        "req_1",
			SessionId:        "s_keep",
			RunId:            "r_1",
			ResolvedFeedback: "see " + inReq,
		}); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutTurnImageBlob("s_keep", "r_1", "shot.png", inTurnImg, 12, 1); err != nil {
		t.Fatal(err)
	}

	candidates := append([]string{inTurnItem, inRun, inReq, inTurnImg, inEmbeddedHex, "short-invalid"}, orphans...)
	st.PruneBlobs(candidates)

	for name, digest := range map[string]string{
		"turn_item":       inTurnItem,
		"run":             inRun,
		"runtime_request": inReq,
		"turn_image":      inTurnImg,
		"embedded_hex":    inEmbeddedHex,
	} {
		if _, _, _, err := st.GetBlob(digest); err != nil {
			t.Fatalf("referenced blob %s (%s) was wrongly pruned: %v", name, digest, err)
		}
	}
	for _, digest := range orphans {
		if _, _, _, err := st.GetBlob(digest); err == nil {
			t.Fatalf("orphan blob %s still present in DB after PruneBlobs", digest)
		}
		if _, err := os.Stat(st.BlobPath(digest)); !os.IsNotExist(err) {
			t.Fatalf("orphan blob file %s still on disk: %v", digest, err)
		}
	}
}
