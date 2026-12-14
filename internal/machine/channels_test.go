package machine

import (
	"bytes"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

func TestChannelCredentialsAreSealed(t *testing.T) {
	dir := t.TempDir()
	st, err := OpenStore(filepath.Join(dir, "hermeshd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	n := &Machine{st: st, cfg: Config{DataDir: dir}, log: slog.Default()}
	c := &channelRuntime{n: n}
	s := channelSecret{Kind: "telegram", Token: "7000:SECRET-TOKEN"}
	if err := c.setSecret("tg-1", s); err != nil {
		t.Fatal(err)
	}
	raw, _ := st.Get(kChannelSecret + "tg-1")
	if bytes.Contains(raw, []byte("SECRET-TOKEN")) {
		t.Fatal("the token is in the store as it is")
	}
	got, err := c.secret("tg-1")
	if err != nil || got != s {
		t.Fatalf("read back: %+v %v", got, err)
	}
	// Sealed for its account: another's key does not open it.
	st.Set(kChannelSecret+"tg-2", raw)
	if _, err := c.secret("tg-2"); err == nil {
		t.Fatal("one account's credentials opened as another's")
	}
}

func TestKeptFileNames(t *testing.T) {
	for in, want := range map[string]string{
		"报告.pdf":           "报告.pdf",
		"../../etc/passwd": "passwd",
		`a\b:c*?.txt`:      "b_c__.txt",
		"..":               "file",
		"":                 "file",
	} {
		if got := safeFileName(in); got != want {
			t.Errorf("safeFileName(%q) = %q, want %q", in, got, want)
		}
		if strings.ContainsAny(safeFileName(in), "/\\") {
			t.Errorf("%q kept a folder", in)
		}
	}
}
