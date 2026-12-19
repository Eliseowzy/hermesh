package e2e

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	herv1 "github.com/hermeshai/hermesh/gen/go/hermesh/her/v1"
	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1/relayv1connect"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/transport"
)

// spooled is one notification the relay handed to the push service (its
// --push-spool file).
type spooled struct {
	Token       string `json:"token"`
	Environment string `json:"environment"`
	Urgent      bool   `json:"urgent"`
	Background  bool   `json:"background"`
	Payload     struct {
		Aps struct {
			Alert             map[string]string `json:"alert"`
			MutableContent    int               `json:"mutable-content"`
			InterruptionLevel string            `json:"interruption-level"`
			ThreadID          string            `json:"thread-id"`
		} `json:"aps"`
		Hermesh struct {
			N string `json:"n"`
			K string `json:"k"`
			T string `json:"t"`
			S uint64 `json:"s"`
			// In a background push: the threads to clear, up to which seq.
			R map[string]uint64 `json:"r"`
		} `json:"hermesh"`
	} `json:"payload"`
}

// readSpool returns the notifications in dir not seen yet, oldest first,
// without the background pushes that only clear some.
func readSpool(t *testing.T, dir string, seen map[string]bool) []spooled {
	t.Helper()
	return slices.DeleteFunc(readPushes(t, dir, seen), func(s spooled) bool { return s.Background })
}

// readPushes returns all that went to the push service since, oldest first.
func readPushes(t *testing.T, dir string, seen map[string]bool) []spooled {
	t.Helper()
	names, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	sort.Strings(names)
	var out []spooled
	for _, n := range names {
		if seen[n] {
			continue
		}
		seen[n] = true
		var s spooled
		b, _ := os.ReadFile(n)
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		out = append(out, s)
	}
	return out
}

// TestPushNotices: a trusted device registers for notifications; the
// machine seals a notice to its key when a session asks something or
// fails, or when an agent starts one (with its title, which a long
// prompt cuts short), the relay announces requests to connect, and the push service
// gets only ciphertext and a generic alert. Kinds the device did not ask
// for are not sent.
func TestPushNotices(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	fake := filepath.Join(binaries(t), "fakeacp")
	w := newOwnerMac(t, []string{"HERMESH_GEMINI_BIN=" + fake, "FAKE_ACP_STATE=" + filepath.Join(t.TempDir(), "fakeacp")},
		&localv1.GrantSpec{Agents: []string{"gemini"}}, "--retry-delay", "0") // its rate limit fails at once
	spool := filepath.Join(t.TempDir(), "push")
	w.relayArgs = append(w.relayArgs, "--push-spool", spool)
	w.restartRelay()
	eventually(t, 30*time.Second, "the machine is back on the relay", func() bool {
		r := w.cli(30*time.Second, "project", "list")
		return r.code == 0 && strings.Contains(r.stdout, "owner-mac/demo")
	})
	ctx := context.Background()

	key, _ := ecdh.X25519().GenerateKey(rand.Reader)
	register := func(kinds ...string) {
		t.Helper()
		var err error
		for i := 0; i < 50; i++ { // until the owner is back on the restarted relay
			if _, err = w.app.client.RegisterPush(ctx, &localv1.RegisterPushRequest{Token: "abc123", Environment: "development",
				NoticePublicKey: key.PublicKey().Bytes(), Kinds: kinds}); err == nil {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatalf("register: %v", err)
	}
	register("question", "failure")
	// The machine hears of the registration over its update stream.
	time.Sleep(time.Second)

	seen := map[string]bool{}
	open := func(s spooled) *sessionv1.Notice {
		t.Helper()
		if s.Token != "abc123" || s.Environment != "development" || s.Payload.Aps.MutableContent != 1 || s.Payload.Aps.Alert["loc-key"] != "notice.body" {
			t.Fatalf("payload: %+v", s)
		}
		sealed, _ := base64.StdEncoding.DecodeString(s.Payload.Hermesh.N)
		n := &sessionv1.Notice{}
		if err := identity.OpenNotice(key.Bytes(), sealed, n); err != nil {
			t.Fatalf("open notice: %v", err)
		}
		return n
	}
	waitFor := func(kind string) *sessionv1.Notice {
		t.Helper()
		var got *sessionv1.Notice
		eventually(t, 30*time.Second, "a "+kind+" notice", func() bool {
			for _, s := range readSpool(t, spool, seen) {
				if n := open(s); n.Kind == kind {
					got = n
					return true
				}
			}
			return false
		})
		return got
	}

	// A question.
	q, r := w.startSession(time.Minute, "--agent", "gemini", "--title", "选颜色", "--prompt", "ask 选哪个颜色|红,蓝", "--wait")
	if q.SessionID == "" {
		t.Fatalf("start: %+v", r)
	}
	n := waitFor("question")
	if n.SessionId != q.SessionID || n.Title != "选颜色" || n.Grant != "bot" || n.Machine != "owner-mac" ||
		n.Question.GetItems()[0].GetText() != "选哪个颜色" || len(n.Question.Items[0].Options) != 2 {
		t.Fatalf("question notice: %+v", n)
	}
	// The spool and the payload carry no session content in the clear.
	for _, f := range mustGlob(spool) {
		raw, _ := os.ReadFile(f)
		if strings.Contains(string(raw), "选哪个颜色") || strings.Contains(string(raw), q.SessionID) {
			t.Fatalf("plaintext in the push payload: %s", raw)
		}
	}

	// A failure.
	w.startSession(time.Minute, "--agent", "gemini", "--title", "限流", "--prompt", "fail rate limited", "--wait")
	if n := waitFor("failure"); n.Title != "限流" || n.Failure == sessionv1.FailureKind_FAILURE_KIND_UNSPECIFIED {
		t.Fatalf("failure notice: %+v", n)
	}

	// A finished turn and a new session were not asked for: nothing is
	// sent for them.
	w.startSession(time.Minute, "--agent", "gemini", "--title", "写 hello", "--prompt", "say 好了", "--wait")
	time.Sleep(2 * time.Second)
	for _, s := range readSpool(t, spool, seen) {
		if n := open(s); n.Kind == "turn_done" || n.Kind == "session_started" {
			t.Fatalf("a %s notice nobody asked for: %+v", n.Kind, n)
		}
	}

	register("turn_done", "session_request")
	time.Sleep(time.Second)
	w.startSession(time.Minute, "--agent", "gemini", "--prompt", "say synthetic final reply", "--wait")
	// An agent's turn carries no prompt of the owner's.
	if n := waitFor("turn_done"); n.Text != "synthetic final reply" || n.Prompt != "" {
		t.Fatalf("completed reply: %+v", n)
	}
	// The owner's own turn carries what they sent, cleaned like the reply.
	if _, err := w.app.sessions.StartSession(ctx, &sessionv1.StartSessionRequest{ProjectId: "demo",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "gemini"}, InitialPrompt: "say **owner** asked"}); err != nil {
		t.Fatal(err)
	}
	if n := waitFor("turn_done"); n.Prompt != "say owner asked" {
		t.Fatalf("the owner's prompt: %+v", n)
	}
	w.startSession(time.Minute, "--agent", "gemini", "--prompt", "say \n\n## 改动说明\n\n**已完成**重构", "--wait")
	if n := waitFor("turn_done"); strings.HasPrefix(n.Text, "\n") || strings.Contains(n.Text, "##") || strings.Contains(n.Text, "**") {
		t.Fatalf("turn_done notice kept raw leading newlines or markdown: %q", n.Text)
	}
	pending, _ := w.startSession(time.Minute, "--agent", "gemini", "--runtime-mode", "auto_edits", "--prompt", "shell echo approved", "--wait")
	if n := waitFor("session_request"); n.SessionId != pending.SessionID || n.Question != nil || n.RequestKind != "tool_cmd" || !strings.Contains(n.Text, "echo approved") {
		t.Fatalf("permission request: %+v", n)
	}

	// A new session, once asked for: its title is the long prompt's start.
	register("question", "failure", "session_started")
	time.Sleep(time.Second)
	ns, r := w.startSession(time.Minute, "--agent", "gemini", "--prompt", "say "+strings.Repeat("长", 300))
	if ns.SessionID == "" {
		t.Fatalf("start: %+v", r)
	}
	if n := waitFor("session_started"); n.SessionId != ns.SessionID || n.Title != "say "+strings.Repeat("长", 36)+"…" ||
		n.Grant != "bot" || n.Machine != "owner-mac" || n.Project != "demo" || n.Agent != "gemini" {
		t.Fatalf("session_started notice: %+v", n)
	}
	for _, f := range mustGlob(spool) {
		if raw, _ := os.ReadFile(f); strings.Contains(string(raw), "长长") {
			t.Fatalf("plaintext in the push payload: %s", raw)
		}
	}

	// A request to connect, from the relay itself, with the code to compare.
	login := start(t, "login", []string{"HERMESH_HOME=" + filepath.Join(t.TempDir(), "agent2")}, filepath.Join(w.bin, "hermesh"), "auth", "login", w.addr, "--name", "Cursor")
	code := login.pairingCode(t)
	p := waitFor("pairing")
	if p.PairingKind != identityv1.PairingKind_PAIRING_KIND_CLIENT || p.PairingLabel != "Cursor" || p.PairingCode != code || p.VerificationCode == "" {
		t.Fatalf("pairing notice: %+v", p)
	}

	// Stopping: an empty token. Nothing more is sent (once what was under
	// way is delivered).
	time.Sleep(time.Second)
	readSpool(t, spool, seen)
	if _, err := w.app.client.RegisterPush(ctx, &localv1.RegisterPushRequest{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	w.startSession(time.Minute, "--agent", "gemini", "--title", "又问", "--prompt", "ask 还要吗|要,不要", "--wait")
	time.Sleep(2 * time.Second)
	if got := readSpool(t, spool, seen); len(got) != 0 {
		t.Fatalf("notices after unregistering: %d", len(got))
	}
}

func mustGlob(dir string) []string {
	m, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	return m
}

// TestPushHerNotices: Her on the owner Mac's own machine tells a device
// registered for "her" what the Mac app's notifications tell
// (notices.ts herNotices): her reply, a question she asks and an approval
// she waits for, one sealed notice each, which only the device opens. A
// muted assistant tells nothing, nor does unmuting it, nor her starting
// again with what she had.
func TestPushHerNotices(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	her, mockBin := herBinaries(t)
	mock := startHerMock(t, mockBin)
	w := newOwnerMac(t, herEnv(her, herConsole(t), herHome(t, mock.models), mock.base), &localv1.GrantSpec{})
	// Stopped as a service is, so that it stops her.
	t.Cleanup(func() { w.owner.stop() })
	spool := filepath.Join(t.TempDir(), "push")
	w.relayArgs = append(w.relayArgs, "--push-spool", spool)
	w.restartRelay()
	eventually(t, 30*time.Second, "the machine is back on the relay", func() bool {
		r := w.cli(30*time.Second, "project", "list")
		return r.code == 0 && strings.Contains(r.stdout, "owner-mac/demo")
	})
	c := w.app.client
	ctx := context.Background()
	mac := localMachine(t, c)
	turnHerOn(t, c, mac)
	bot := defaultBot(t, c, mac)

	key, _ := ecdh.X25519().GenerateKey(rand.Reader)
	var err error
	for i := 0; i < 50; i++ { // until the owner is back on the restarted relay
		if _, err = c.RegisterPush(ctx, &localv1.RegisterPushRequest{Token: "abc123", Environment: "development",
			NoticePublicKey: key.PublicKey().Bytes(), Kinds: []string{"her"}}); err == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	// The machine hears of the registration over its update stream.
	time.Sleep(time.Second)

	seen := map[string]bool{}
	notices := func() (out []*sessionv1.Notice) {
		t.Helper()
		for _, s := range readSpool(t, spool, seen) {
			// Sent at once, as the owner waits for her; but not time-sensitive, which would break through Focus.
			if s.Token != "abc123" || s.Payload.Hermesh.K != "her" || s.Payload.Aps.MutableContent != 1 || s.Payload.Aps.ThreadID == "" ||
				!s.Urgent || s.Payload.Aps.InterruptionLevel != "active" {
				t.Fatalf("payload: %+v", s)
			}
			sealed, _ := base64.StdEncoding.DecodeString(s.Payload.Hermesh.N)
			n := &sessionv1.Notice{}
			if err := identity.OpenNotice(key.Bytes(), sealed, n); err != nil {
				t.Fatalf("open notice: %v", err)
			}
			out = append(out, n)
		}
		return out
	}
	// one waits for the one notice a step makes: nothing more follows it.
	one := func(herKind, text string) {
		t.Helper()
		var got []*sessionv1.Notice
		eventually(t, 30*time.Second, "a "+herKind+" notice", func() bool {
			got = append(got, notices()...)
			return len(got) > 0
		})
		time.Sleep(2 * time.Second)
		got = append(got, notices()...)
		if n := got[0]; len(got) != 1 || n.Kind != "her" || n.HerKind != herKind || n.Text != text || n.MachineId != mac || n.Machine != "owner-mac" ||
			n.BotId != bot.ID || n.BotName != bot.Name || n.At == nil {
			t.Fatalf("want one %s notice %q, got %v", herKind, text, got)
		}
	}
	none := func(what string) {
		t.Helper()
		time.Sleep(2 * time.Second)
		if got := notices(); len(got) != 0 {
			t.Fatalf("%s: %v", what, got)
		}
	}
	send := func(text string) {
		t.Helper()
		if res, err := c.HerSend(ctx, &localv1.HerSendRequest{MachineId: mac, BotId: bot.ID, Text: text}); err != nil || !res.Delivered {
			t.Fatalf("HerSend: %v %v", res, err)
		}
	}
	mute := func(on bool) {
		t.Helper()
		res, err := c.HerCall(ctx, &localv1.HerCallRequest{MachineId: mac, Call: &herv1.CallRequest{Request: herSetup("bots/update", map[string]any{"bot_id": bot.ID, "muted": on})}})
		if err != nil || res.Response.GetError() != nil {
			t.Fatalf("bots/update: %v %v", res, err)
		}
	}

	// Her's reply.
	send(mockSend("早上好，今天有三件事。"))
	one("message", "早上好，今天有三件事。")

	// Muted, she tells nothing; unmuted, nothing either until she has more.
	mute(true)
	talk(t, c, mac, bot.ID, "静音时说的话")
	none("a muted assistant's notice")
	mute(false)
	none("a notice for unmuting")

	// A question.
	send("[[mock:ask:先发给谁？|财务|所有人]] 然后呢")
	one("question", "先发给谁？")

	// This Mac's hermeshd starting again, and her with it: what she had
	// before is no news.
	w.restartOwner(false)
	c = w.app.client
	eventually(t, 2*time.Minute, "Her running again with a model", func() bool {
		h := listedMachine(t, c, mac).GetHer()
		return h.GetRunning() && h.GetModelReady()
	})
	none("a notice for what her had before she started")

	// Approval persists across Her restarts for the same recipient, so sending
	// immediately after restart succeeds without re-prompting.
	send(mockSend("重启后仍有效"))
	one("message", "重启后仍有效")

	// A phone can opt into Her requests alone while earlier clients still subscribe to "her".
	if _, err := c.RegisterPush(ctx, &localv1.RegisterPushRequest{Token: "abc123", Environment: "development",
		NoticePublicKey: key.PublicKey().Bytes(), Kinds: []string{"her_request"}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	send(mockSend("disabled reply"))
	none("reply after opting out")

	// An approval: asking before each command, she waits for the owner.
	if _, err := c.SetHerAssistantMode(ctx, &localv1.SetHerAssistantModeRequest{MachineId: mac, BotId: bot.ID, PermissionMode: "manual"}); err != nil {
		t.Fatal(err)
	}
	send("[[mock:bash:touch 批准.txt]] 建个文件")
	one("approval", "touch 批准.txt")

	// The push service got none of it in the clear.
	for _, f := range mustGlob(spool) {
		raw, _ := os.ReadFile(f)
		for _, s := range []string{"早上好", "静音", "先发给谁", "批准", bot.ID, mac} {
			if strings.Contains(string(raw), s) {
				t.Fatalf("%q in the push payload: %s", s, raw)
			}
		}
	}
}

// TestPushNoticeWaitsForRelay: a session asks its question while the
// machine has no connection to the relay. The notice is not lost: it goes
// out once the machine is connected again. A question answered meanwhile
// (on the Mac itself, which needs no relay) is not announced any more.
func TestPushNoticeWaitsForRelay(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	// Mostly waiting (for pings to go unanswered): it runs beside the other
	// tests that are, after the rest of the suite.
	t.Parallel()
	fake := filepath.Join(binaries(t), "fakeacp")
	w := newOwnerMac(t, []string{"HERMESH_GEMINI_BIN=" + fake, "FAKE_ACP_STATE=" + filepath.Join(t.TempDir(), "fakeacp")},
		&localv1.GrantSpec{Agents: []string{"gemini"}})
	spool := filepath.Join(t.TempDir(), "push")
	w.relayArgs = append(w.relayArgs, "--push-spool", spool)
	w.restartRelay()
	eventually(t, 30*time.Second, "the machine is back on the relay", func() bool {
		r := w.cli(30*time.Second, "project", "list")
		return r.code == 0 && strings.Contains(r.stdout, "owner-mac/demo")
	})
	ctx := context.Background()
	key, _ := ecdh.X25519().GenerateKey(rand.Reader)
	eventually(t, 15*time.Second, "the device registered", func() bool {
		_, err := w.app.client.RegisterPush(ctx, &localv1.RegisterPushRequest{Token: "abc123", Environment: "development",
			NoticePublicKey: key.PublicKey().Bytes(), Kinds: []string{"question"}})
		return err == nil
	})
	time.Sleep(time.Second) // the machine hears of the registration over its update stream

	// Two sessions that ask after a while; the relay goes away before they
	// do (it has stopped before either asks: checked below).
	kept, r := w.startSession(time.Minute, "--agent", "gemini", "--title", "留着问", "--prompt", "sleep 10s\nask 选哪个|红,蓝")
	answered, r2 := w.startSession(time.Minute, "--agent", "gemini", "--title", "已回答", "--prompt", "sleep 10s\nask 要吗|要,不要")
	if kept.SessionID == "" || answered.SessionID == "" {
		t.Fatalf("start: %+v %+v", r, r2)
	}
	w.relay.stop()
	asked := func(id string) *sessionv1.Question {
		res, _ := w.app.client.ListSessions(ctx, &localv1.ListSessionsRequest{})
		for _, s := range res.GetSessions() {
			if s.SessionId == id {
				return s.Progress.GetPendingQuestion()
			}
		}
		return nil
	}
	if asked(kept.SessionID) != nil || asked(answered.SessionID) != nil {
		t.Fatal("a session asked before the relay stopped: give them longer")
	}
	eventually(t, 30*time.Second, "both sessions ask", func() bool { return asked(kept.SessionID) != nil && asked(answered.SessionID) != nil })
	q := asked(answered.SessionID)
	if _, err := w.app.sessions.RespondRuntimeRequest(ctx, &sessionv1.RespondRuntimeRequestRequest{
		SessionId: answered.SessionID, RequestId: q.QuestionId,
		Decision: sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_ONCE,
		Answers:  map[string]*sessionv1.QuestionAnswer{q.Items[0].Id: {SelectedOptions: []string{"要"}}},
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	if got := mustGlob(spool); len(got) != 0 {
		t.Fatalf("%d notices reached the push service with the relay stopped", len(got))
	}

	w.startRelay()
	seen := map[string]bool{}
	var got []*sessionv1.Notice
	read := func() {
		for _, s := range readSpool(t, spool, seen) {
			sealed, _ := base64.StdEncoding.DecodeString(s.Payload.Hermesh.N)
			n := &sessionv1.Notice{}
			if err := identity.OpenNotice(key.Bytes(), sealed, n); err != nil {
				t.Fatalf("open notice: %v", err)
			}
			got = append(got, n)
		}
	}
	eventually(t, 60*time.Second, "the question's notice, once the machine is connected again", func() bool {
		read()
		return len(got) > 0
	})
	time.Sleep(3 * time.Second) // what else would come has come
	read()
	if len(got) != 1 || got[0].Kind != "question" || got[0].SessionId != kept.SessionID || got[0].Title != "留着问" {
		t.Fatalf("notices after the relay came back: %+v", got)
	}
}

// TestPushTakenBack: a queue of messages is one finished turn for the phone
// too; and once the owner has seen it, or answered a question, on another
// device, the phone is told to clear that very notice and no later one.
func TestPushTakenBack(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	fake := filepath.Join(binaries(t), "fakeacp")
	w := newOwnerMac(t, []string{"HERMESH_GEMINI_BIN=" + fake, "FAKE_ACP_STATE=" + filepath.Join(t.TempDir(), "fakeacp")},
		&localv1.GrantSpec{Agents: []string{"gemini"}})
	spool := filepath.Join(t.TempDir(), "push")
	w.relayArgs = append(w.relayArgs, "--push-spool", spool)
	ctx := context.Background()
	key, _ := ecdh.X25519().GenerateKey(rand.Reader)
	// A relay that starts anew has sent no background push yet: the first goes at once.
	restart := func() {
		t.Helper()
		w.restartRelay()
		eventually(t, 30*time.Second, "the machine is back on the relay", func() bool {
			r := w.cli(30*time.Second, "project", "list")
			return r.code == 0 && strings.Contains(r.stdout, "owner-mac/demo")
		})
		eventually(t, 15*time.Second, "the device registered", func() bool {
			_, err := w.app.client.RegisterPush(ctx, &localv1.RegisterPushRequest{Token: "abc123", Environment: "development",
				NoticePublicKey: key.PublicKey().Bytes(), Kinds: []string{"question", "turn_done"}})
			return err == nil
		})
		time.Sleep(time.Second) // the machine hears of the registration over its update stream
	}
	session := func(id string) *sessionv1.Session {
		res, _ := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: id})
		return res.GetProjection().GetSession()
	}
	start := func(prompt string) string {
		t.Helper()
		res, err := w.app.sessions.StartSession(ctx, &sessionv1.StartSessionRequest{ProjectId: "demo",
			ModelSelection: &sessionv1.ModelSelection{InstanceId: "gemini"}, InitialPrompt: prompt})
		if err != nil {
			t.Fatal(err)
		}
		return res.Session.SessionId
	}
	idle := func(id string, turns uint32) {
		t.Helper()
		eventually(t, 40*time.Second, "the session is done", func() bool {
			s := session(id)
			return s.GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_IDLE && s.GetProgress().GetTurnCount() == turns
		})
	}
	seen := map[string]bool{}
	pushes := func() (shown, cleared []spooled) {
		t.Helper()
		time.Sleep(3 * time.Second) // what comes has come
		for _, p := range readPushes(t, spool, seen) {
			if p.Background {
				cleared = append(cleared, p)
			} else {
				shown = append(shown, p)
			}
		}
		return shown, cleared
	}

	restart()
	id := start("sleep 3s\nsay one")
	for _, p := range []string{"say two", "say three"} {
		if _, err := w.app.sessions.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{SessionId: id, Text: p, Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE}); err != nil {
			t.Fatal(err)
		}
	}
	idle(id, 3)
	shown, cleared := pushes()
	if len(shown) != 1 || shown[0].Payload.Hermesh.K != "turn_done" || !shown[0].Urgent || len(cleared) != 0 {
		t.Fatalf("three messages in a row: shown %+v, cleared %+v; want one finished turn", shown, cleared)
	}
	done := shown[0].Payload.Hermesh
	updated := session(id).UpdatedAt.AsTime()
	see := func(turns uint32) {
		t.Helper()
		if _, err := w.app.sessions.MarkSessionsSeen(ctx, &sessionv1.MarkSessionsSeenRequest{Sessions: []*sessionv1.SeenSession{{SessionId: id, Turns: turns}}}); err != nil {
			t.Fatal(err)
		}
	}
	see(2)
	if _, cleared := pushes(); len(cleared) != 0 {
		t.Fatalf("cleared before its last turn was seen: %+v", cleared)
	}
	see(3)
	_, cleared = pushes()
	if len(cleared) != 1 || len(cleared[0].Payload.Hermesh.R) != 1 || cleared[0].Payload.Hermesh.R[done.T] != done.S {
		t.Fatalf("seen on the Mac: cleared %+v; want %s up to %d", cleared, done.T, done.S)
	}
	if s := session(id); s.SeenTurns != 3 || !s.UpdatedAt.AsTime().Equal(updated) {
		t.Fatalf("seen %d, updated %v then %v", s.SeenTurns, updated, s.UpdatedAt.AsTime())
	}

	restart()
	id = start("ask 选哪个|红,蓝")
	eventually(t, 20*time.Second, "it asks", func() bool { return session(id).GetProgress().GetPendingQuestion() != nil })
	shown, cleared = pushes()
	if len(shown) != 1 || shown[0].Payload.Hermesh.K != "question" || len(cleared) != 0 {
		t.Fatalf("a question: shown %+v, cleared %+v", shown, cleared)
	}
	asked := shown[0].Payload.Hermesh
	q := session(id).GetProgress().GetPendingQuestion()
	if _, err := w.app.sessions.RespondRuntimeRequest(ctx, &sessionv1.RespondRuntimeRequestRequest{SessionId: id, RequestId: q.QuestionId,
		Decision: sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_ONCE,
		Answers:  map[string]*sessionv1.QuestionAnswer{q.Items[0].Id: {SelectedOptions: []string{"红"}}}}); err != nil {
		t.Fatal(err)
	}
	idle(id, 1)
	shown, cleared = pushes()
	if len(shown) != 1 || shown[0].Payload.Hermesh.K != "turn_done" || shown[0].Payload.Hermesh.T != asked.T {
		t.Fatalf("after the answer: shown %+v; want the finished turn in the question's place", shown)
	}
	if len(cleared) != 1 || cleared[0].Payload.Hermesh.R[asked.T] != asked.S || shown[0].Payload.Hermesh.S <= asked.S {
		t.Fatalf("answered on the Mac: cleared %+v; want %s up to %d, before the finished turn's %d", cleared, asked.T, asked.S, shown[0].Payload.Hermesh.S)
	}
}

// TestPushWaitsForTheDeviceInUse: on a phone whose owner chose that it stays
// quiet while another device is in use, a finished turn does not ring while
// the Mac says it is in use; seen there, it never does; and once the Mac is
// left, what is still unseen does, at once. A phone without that choice
// rings as ever, and no device is asked to report before one made it.
func TestPushWaitsForTheDeviceInUse(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	fake := filepath.Join(binaries(t), "fakeacp")
	w := newOwnerMac(t, []string{"HERMESH_GEMINI_BIN=" + fake, "FAKE_ACP_STATE=" + filepath.Join(t.TempDir(), "fakeacp")},
		&localv1.GrantSpec{Agents: []string{"gemini"}})
	spool := filepath.Join(t.TempDir(), "push")
	w.relayArgs = append(w.relayArgs, "--push-spool", spool)
	w.restartRelay()
	eventually(t, 30*time.Second, "the machine is back on the relay", func() bool {
		r := w.cli(30*time.Second, "project", "list")
		return r.code == 0 && strings.Contains(r.stdout, "owner-mac/demo")
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ph := w.newPhone(ctx)
	phone, notices := ph.relay, ph.notices
	_, mac := w.relayDevice(ctx, "mac")
	register := func(onlyInUse bool) {
		t.Helper()
		if err := ph.register(ctx, onlyInUse); err != nil {
			t.Fatal(err)
		}
	}
	report := func(c relayv1connect.OwnerControlServiceClient, inUse bool) *relayv1.Activity {
		t.Helper()
		res, err := c.ReportActivity(ctx, &relayv1.ReportActivityRequest{InUse: inUse})
		if err != nil {
			t.Fatal(err)
		}
		return res.Activity
	}
	// What the phone is told over its update stream.
	var elsewhere, consents atomic.Int32
	updates, err := phone.WatchOwner(ctx, &relayv1.WatchOwnerRequest{})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for updates.Receive() {
			if a := updates.Msg().GetActivity(); a != nil {
				consents.Store(int32(len(a.Consents)))
				elsewhere.Store(0)
				if a.InUseElsewhere {
					elsewhere.Store(1)
				}
			}
		}
	}()
	seen := map[string]bool{}
	shown := func() []spooled {
		t.Helper()
		time.Sleep(3 * time.Second) // what comes has come
		return readSpool(t, spool, seen)
	}
	turn := func() string {
		t.Helper()
		res, err := w.app.sessions.StartSession(ctx, &sessionv1.StartSessionRequest{ProjectId: "demo",
			ModelSelection: &sessionv1.ModelSelection{InstanceId: "gemini"}, InitialPrompt: "say hi"})
		if err != nil {
			t.Fatal(err)
		}
		id := res.Session.SessionId
		eventually(t, 40*time.Second, "the session is done", func() bool {
			res, _ := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: id})
			return res.GetProjection().GetSession().GetStatus() == sessionv1.SessionStatus_SESSION_STATUS_IDLE
		})
		return id
	}

	register(false)
	if a := report(mac, true); len(a.Consents) != 0 || a.EverySeconds == 0 {
		t.Fatalf("nobody chose it, and the Mac is told %v", a)
	}
	turn()
	if got := shown(); len(got) != 1 {
		t.Fatalf("without the choice: %+v; want it at once", got)
	}

	register(true)
	eventually(t, 10*time.Second, "the phone hears of the choice", func() bool { return consents.Load() == 1 })
	if a := report(mac, true); len(a.Consents) != 1 || a.InUseElsewhere {
		t.Fatalf("the Mac is told %v", a)
	}
	eventually(t, 10*time.Second, "the phone hears that another device is in use", func() bool { return elsewhere.Load() == 1 })
	id := turn()
	left := turn()
	if got := shown(); len(got) != 0 {
		t.Fatalf("while the Mac is in use: %+v", got)
	}
	if _, err := w.app.sessions.MarkSessionsSeen(ctx, &sessionv1.MarkSessionsSeenRequest{Sessions: []*sessionv1.SeenSession{{SessionId: id, Turns: 1}}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	report(mac, false)
	got := shown()
	if len(got) != 1 || got[0].Payload.Hermesh.K != "turn_done" {
		t.Fatalf("the Mac left, one of two seen: %+v", got)
	}
	sealed, _ := base64.StdEncoding.DecodeString(got[0].Payload.Hermesh.N)
	nt := &sessionv1.Notice{}
	if err := identity.OpenNotice(notices.Bytes(), sealed, nt); err != nil || nt.SessionId != left {
		t.Fatalf("rang for %s (%v); want %s, the one not seen", nt.SessionId, err, left)
	}
	eventually(t, 10*time.Second, "the phone hears that none is", func() bool { return elsewhere.Load() == 0 })
}

// testPhone is a phone of the owner's as the relay and the machines know
// it: registered for finished turns and questions.
type testPhone struct {
	ownerID string
	key     *identity.SoftwareKey
	relay   relayv1connect.OwnerControlServiceClient
	notices *ecdh.PrivateKey
}

func (w *ownerMac) newPhone(ctx context.Context) *testPhone {
	w.t.Helper()
	p := &testPhone{ownerID: identity.OwnerID(rootPub(w.root))}
	p.key, p.relay = w.relayDevice(ctx, "phone")
	p.notices, _ = ecdh.X25519().GenerateKey(rand.Reader)
	return p
}

// register registers the phone anew. onlyInUse is the owner's choice on it
// that it stays quiet while another device is in use.
func (p *testPhone) register(ctx context.Context, onlyInUse bool) error {
	reg, err := identity.Sign(&identityv1.PushRegistration{OwnerId: p.ownerID, DevicePublicKey: identity.MarshalPublicKey(p.key.Public()),
		Token: "abc123", Environment: "development", NoticePublicKey: p.notices.PublicKey().Bytes(), Kinds: []string{"question", "turn_done"},
		IssuedAt: timestamppb.Now(), OnlyInUse: onlyInUse}, p.key)
	if err != nil {
		return err
	}
	_, err = p.relay.RegisterPush(ctx, &relayv1.RegisterPushRequest{Registration: reg})
	time.Sleep(time.Second) // the machine hears of it over its update stream
	return err
}

// relayDevice connects one more of the owner's devices to the relay: its
// key, and the relay as it reaches it.
func (w *ownerMac) relayDevice(ctx context.Context, label string) (*identity.SoftwareKey, relayv1connect.OwnerControlServiceClient) {
	w.t.Helper()
	var st struct {
		RelayURL  string `json:"relay_url"`
		RootChain []byte `json:"root_chain"`
	}
	b, err := os.ReadFile(filepath.Join(w.tmp, "agent", "state.json")) // the paired CLI has the owner's chain
	if err == nil {
		err = json.Unmarshal(b, &st)
	}
	chain := &identityv1.RootChain{}
	if err == nil {
		err = proto.Unmarshal(st.RootChain, chain)
	}
	if err != nil {
		w.t.Fatal(err)
	}
	key, _ := identity.GenerateKey()
	cert, err := identity.Sign(&identityv1.OwnerDeviceCert{OwnerId: identity.OwnerID(rootPub(w.root)), DevicePublicKey: identity.MarshalPublicKey(key.Public()),
		Label: label, IssuedAt: timestamppb.Now()}, w.root)
	if err != nil {
		w.t.Fatal(err)
	}
	conn, err := (&transport.Dialer{RelayURL: st.RelayURL, Role: relayv1.Role_ROLE_OWNER, Key: key, HTTPClient: http.DefaultClient,
		Credentials: func() *identityv1.Credentials {
			return &identityv1.Credentials{RootChain: chain, Subject: &identityv1.Credentials_DeviceCert{DeviceCert: cert}}
		}}).Dial(ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { conn.Close() })
	hc, err := conn.Control()
	if err != nil {
		w.t.Fatal(err)
	}
	return key, relayv1connect.NewOwnerControlServiceClient(hc, "http://relay", transport.ClientNoCompression)
}
