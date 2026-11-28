package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// TestCodexThreads: the Codex apps list a session's thread by the
// session's title, not by its worktree's directory (s_…), and only while
// the session is in use. The title follows a rename, also while the agent
// runs; archiving the session archives the thread, and unarchiving brings
// it back. A thread the user archived in the Codex app still resumes, with
// its conversation, when the session gets a message. A thread the user has
// open in the Codex app cannot be resumed (Codex 0.169 lets one process
// write a thread): the session goes on in a copy of it, and says so.
func TestCodexThreads(t *testing.T) {
	unixOnly(t, "its fake codex is a shell script")
	if testing.Short() {
		t.Skip("e2e")
	}
	dir := t.TempDir()
	threads := filepath.Join(dir, "threads")
	probes := filepath.Join(dir, "probes")
	os.Mkdir(threads, 0o755)
	codex := filepath.Join(dir, "codex")
	os.WriteFile(codex, []byte(`#!/bin/sh
case "$1" in
--version) echo "$1" >> `+probes+`; echo "codex-cli 0.167.0";;
login) echo "$1" >> `+probes+`; echo "Logged in using ChatGPT";;
*) FAKE_CODEX_THREADS=`+threads+` exec `+filepath.Join(binaries(t), "fakecodex")+` "$@";;
esac
`), 0o755)
	w := newOwnerMac(t, []string{"HERMESH_CODEX_BIN=" + codex}, &localv1.GrantSpec{Agents: []string{"codex"}})
	calls := func() string { b, _ := os.ReadFile(filepath.Join(threads, "calls")); return string(b) }
	name := func(ref string) string { b, _ := os.ReadFile(filepath.Join(threads, ref+".name")); return string(b) }
	archived := func(ref string) bool { _, err := os.Stat(filepath.Join(threads, ref+".archived")); return err == nil }
	probeCalls := func() string { b, _ := os.ReadFile(probes); return string(b) }

	probesBeforeStart := probeCalls()
	s, r := w.startSession(60*time.Second, "--agent", "codex", "--wait", "--prompt", "PR 1251 review: Feishu QR sign-in\nRead the diff and list what breaks.")
	if r.code != 0 || s.Status != "idle" || s.Ref == "" {
		t.Fatalf("start: %d %s %s", r.code, r.stdout, r.stderr)
	}
	if after := probeCalls(); after != probesBeforeStart {
		t.Fatalf("StartSession spawned redundant codex probe subprocesses:\nbefore:\n%safter:\n%s", probesBeforeStart, after)
	}
	ref := s.Ref
	if got := name(ref); got != "PR 1251 review: Feishu QR sign-in" || s.Title != got {
		t.Fatalf("thread named %q, session titled %q", got, s.Title)
	}

	// Renamed while its agent runs: the thread takes the name at once.
	if _, err := w.app.sessions.UpdateSession(context.Background(), &sessionv1.UpdateSessionRequest{SessionId: s.SessionID, Title: "Feishu QR review"}); err != nil {
		t.Fatal(err)
	}
	if got := name(ref); got != "Feishu QR review" {
		t.Fatalf("after rename, thread named %q; calls:\n%s", got, calls())
	}

	if r := w.cli(30*time.Second, "session", "archive", s.SessionID); r.code != 0 || !archived(ref) {
		t.Fatalf("archive: %d %s %s; thread archived %v", r.code, r.stdout, r.stderr, archived(ref))
	}
	if r := w.cli(30*time.Second, "session", "unarchive", s.SessionID); r.code != 0 || archived(ref) {
		t.Fatalf("unarchive: %d %s %s; thread archived %v", r.code, r.stdout, r.stderr, archived(ref))
	}

	// The user archives the thread in the Codex app; the session's next
	// message resumes the same thread, still named after the session.
	os.WriteFile(filepath.Join(threads, ref+".archived"), nil, 0o644)
	s2, r := w.send(60*time.Second, s.SessionID, "And the tests?")
	if r.code != 0 || s2.Status != "idle" || s2.Ref != ref || s2.LastFailure != nil {
		t.Fatalf("send after archiving in Codex: %d %s %s", r.code, r.stdout, r.stderr)
	}
	if archived(ref) || name(ref) != "Feishu QR review" {
		t.Fatalf("thread archived %v, named %q", archived(ref), name(ref))
	}
	if c := calls(); !strings.Contains(c, "thread/unarchive "+ref+"\nthread/resume "+ref+"\n") {
		t.Fatalf("not unarchived before the resume:\n%s", c)
	}

	// The session's agent process is gone (as after ten idle minutes), and
	// the user has the thread open in the Codex app, which keeps it to
	// itself: the next message goes on in a copy of the conversation.
	for _, cmd := range []string{"archive", "unarchive"} {
		if r := w.cli(30*time.Second, "session", cmd, s.SessionID); r.code != 0 {
			t.Fatalf("%s: %d %s %s", cmd, r.code, r.stdout, r.stderr)
		}
	}
	os.WriteFile(filepath.Join(threads, ref+".busy"), nil, 0o644)
	s3, r := w.send(60*time.Second, s.SessionID, "Anything else?")
	if r.code != 0 || s3.Status != "idle" || s3.LastFailure != nil || s3.Result != "done: Anything else?" {
		t.Fatalf("send while the thread is open in Codex: %d %s %s", r.code, r.stdout, r.stderr)
	}
	copied := s3.Ref
	if copied == "" || copied == ref || name(copied) != "Feishu QR review" {
		t.Fatalf("went on in thread %q (was %q), named %q; calls:\n%s", copied, ref, name(copied), calls())
	}
	if c := calls(); !strings.Contains(c, "thread/fork "+ref+"\n") {
		t.Fatalf("the thread was not copied:\n%s", c)
	}
	if ev := w.cli(30*time.Second, "session", "events", s.SessionID, "--limit", "1000", "-o", "json").stdout; !strings.Contains(ev, "open in another Codex program") {
		t.Fatalf("the session does not say it went on in a copy:\n%s", ev)
	}
	// From then on the copy is the session's thread.
	for _, cmd := range []string{"archive", "unarchive"} {
		if r := w.cli(30*time.Second, "session", cmd, s.SessionID); r.code != 0 {
			t.Fatalf("%s: %d %s %s", cmd, r.code, r.stdout, r.stderr)
		}
	}
	if s4, r := w.send(60*time.Second, s.SessionID, "Thanks."); r.code != 0 || s4.Status != "idle" || s4.Ref != copied || s4.LastFailure != nil {
		t.Fatalf("send after the copy: %d %s %s", r.code, r.stdout, r.stderr)
	}
}
