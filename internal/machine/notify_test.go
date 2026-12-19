package machine

import (
	"crypto/ecdh"
	"crypto/rand"
	"fmt"
	"strings"
	"testing"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// Notices the relay did not take wait per thread: the newest of a thread
// replaces the one waiting, a late older one does not; and no more than
// noticesKept threads wait, the oldest giving way.
func TestWaitingNotices(t *testing.T) {
	n := &Machine{}
	waiting := func(thread string) string {
		n.notices.mu.Lock()
		defer n.notices.mu.Unlock()
		return n.notices.waiting[thread].kind
	}
	base := time.Now()
	n.keepNotice("s_1", waitingNotice{at: base, kind: "question"})
	n.keepNotice("s_1", waitingNotice{at: base.Add(time.Second), kind: "turn_done"})
	n.keepNotice("s_1", waitingNotice{at: base.Add(-time.Second), kind: "session_started"}) // sent late
	if got := waiting("s_1"); got != "turn_done" {
		t.Fatalf("waiting for s_1: %q, want the newest (turn_done)", got)
	}

	for i := range noticesKept + 5 {
		n.keepNotice(fmt.Sprintf("t_%d", i), waitingNotice{at: base.Add(time.Duration(i+2) * time.Second), kind: "failure"})
	}
	n.notices.mu.Lock()
	count := len(n.notices.waiting)
	n.notices.mu.Unlock()
	if count != noticesKept {
		t.Fatalf("%d threads wait, want %d", count, noticesKept)
	}
	if waiting("s_1") != "" || waiting("t_0") != "" || waiting(fmt.Sprintf("t_%d", noticesKept+4)) != "failure" {
		t.Fatal("the oldest threads did not give way to the newest")
	}
}

// A notice dealt with before the relay took it is dropped, and the relay
// told nothing; one the relay may have, it is told of, under a name that is
// not the session's id; and what came before a newer notice settles nothing.
func TestSettleNotice(t *testing.T) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	n := &Machine{}
	n.notices.targets = []pushTarget{{keyID: "d1", key: key.PublicKey().Bytes(), kinds: map[string]bool{"question": true, "turn_done": true}}}
	notice := func(kind string, turn uint32) sentNotice {
		t.Helper()
		n.notify(&sessionv1.Notice{Kind: kind, Turn: turn}, "s_1", func() {})
		return n.notices.sent["s_1"]
	}
	always := func(sentNotice) bool { return true }

	q := notice("question", 1)
	if w := n.notices.waiting["s_1"]; len(w.sealed) != 1 || w.sealed[0].Seq != q.seq || w.sealed[0].Thread != noticeThread("s_1") || strings.Contains(w.sealed[0].Thread, "s_1") {
		t.Fatalf("waiting: %+v", w)
	}
	n.settleNotice("s_1", func(sentNotice) bool { return false })
	if len(n.notices.sent) != 1 || len(n.notices.waiting) != 1 {
		t.Fatal("a notice still open was settled")
	}
	n.settleNotice("s_1", always)
	if len(n.notices.sent) != 0 || len(n.notices.waiting) != 0 {
		t.Fatalf("a notice nobody took is still there: %+v %+v", n.notices.sent, n.notices.waiting)
	}

	done := notice("turn_done", 1)
	if done.seq <= q.seq {
		t.Fatalf("seq %d after %d", done.seq, q.seq)
	}
	done.handed = true // the relay took it
	n.notices.sent["s_1"] = done
	n.settleNotice("s_1", func(sentNotice) bool {
		notice("question", 2) // meanwhile
		return true
	})
	if n.notices.sent["s_1"].kind != "question" || n.notices.waiting["s_1"].kind != "question" {
		t.Fatal("the older notice's end took the newer one with it")
	}
	newest := n.notices.sent["s_1"]
	n.settleNotice("s_1", always)
	if w := n.notices.waiting["s_1"]; len(w.sealed) != 0 || w.settled.GetSeq() != newest.seq || w.settled.GetThread() != noticeThread("s_1") {
		t.Fatalf("the relay is to hear of %d: %+v", newest.seq, w)
	}
}

func TestCleanNoticeTextAndSessionNotices(t *testing.T) {
	if got := cleanNoticeText("\n\n  \t \n", 720); got != "" {
		t.Fatalf("whitespace-only result must collapse to empty, got %q", got)
	}
	raw := "\n\n## 改动说明\n\n**已完成** [Canvas.tsx](file:///tmp/Canvas.tsx) 与 `gesture` 重构。\n\n```ts\nconst ok = true;\n```\n"
	want := "改动说明\n已完成 Canvas.tsx 与 gesture 重构。\nconst ok = true;"
	if got := cleanNoticeText(raw, 720); got != want {
		t.Fatalf("cleanNoticeText:\ngot:  %q\nwant: %q", got, want)
	}
	if got := cleanNoticeText("synthetic final reply", 720); got != "synthetic final reply" {
		t.Fatalf("plain text altered: %q", got)
	}
}

// Only a device whose owner chose that it stays quiet while another one is
// in use has the relay told whether a notice asks for something or tells of
// a result; and what must come at once says nothing of it.
func TestNoticeAlert(t *testing.T) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{"question": true, "turn_done": true, "her": true}
	n := &Machine{}
	n.notices.targets = []pushTarget{{keyID: "quiet", key: key.PublicKey().Bytes(), kinds: kinds, onlyInUse: true}, {keyID: "plain", key: key.PublicKey().Bytes(), kinds: kinds}}
	for _, c := range []struct {
		nt   *sessionv1.Notice
		want string
	}{
		{&sessionv1.Notice{Kind: "question"}, "question"},
		{&sessionv1.Notice{Kind: "turn_done"}, "turn_done"},
		{&sessionv1.Notice{Kind: "her", HerKind: "message"}, "her_reply"},
		{&sessionv1.Notice{Kind: "her", HerKind: "approval"}, "her_request"},
		{&sessionv1.Notice{Kind: "machine_updated"}, ""},
	} {
		n.notify(c.nt, "t", func() {})
		w := n.notices.waiting["t"].sealed
		if len(w) != 2 || w[0].Alert != c.want || w[1].Alert != "" {
			t.Errorf("%s %s: %v; want %q for the first alone", c.nt.Kind, c.nt.HerKind, w, c.want)
		}
	}
}
