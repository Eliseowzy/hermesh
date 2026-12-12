package identity

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// With a file key set, key files are sealed on disk, open again with that
// key only, and plain files written before stay readable.
func TestFileKeySealsKeyFiles(t *testing.T) {
	t.Cleanup(func() {
		fileKey.Lock()
		fileKey.aead = nil
		fileKey.Unlock()
	})
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain.key")
	before, _ := GenerateKey()
	if err := SaveKey(plain, before); err != nil {
		t.Fatal(err)
	}

	if err := SetFileKey(make([]byte, 16)); err == nil {
		t.Fatal("a 16-byte file key was taken")
	}
	if err := SetFileKey(bytes.Repeat([]byte{1}, 32)); err != nil {
		t.Fatal(err)
	}
	sealed := filepath.Join(dir, "sealed.key")
	k, _ := GenerateKey()
	if err := SaveKey(sealed, k); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(sealed)
	if !strings.Contains(string(data), sealedKeyType) || strings.Contains(string(data), "BEGIN PRIVATE KEY") {
		t.Fatalf("the key file is not sealed:\n%s", data)
	}
	got, err := LoadKey(sealed)
	if err != nil || !got.Key.Equal(k.Key) {
		t.Fatalf("sealed key did not load back: %v", err)
	}
	if got, err := LoadKey(plain); err != nil || !got.Key.Equal(before.Key) {
		t.Fatalf("plain key written before did not load: %v", err)
	}

	if err := SetFileKey(bytes.Repeat([]byte{2}, 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKey(sealed); err == nil {
		t.Fatal("another file key opened the sealed key")
	}
	fileKey.Lock()
	fileKey.aead = nil
	fileKey.Unlock()
	if _, err := LoadKey(sealed); err == nil {
		t.Fatal("a sealed key loaded with no file key")
	}
}
