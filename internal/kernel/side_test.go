package kernel

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
)

const (
	sideIdle    = sessionv1.SessionStatus_SESSION_STATUS_IDLE
	sideRunning = sessionv1.SessionStatus_SESSION_STATUS_RUNNING
)

var sideOwner = OwnerPrincipal("dev_owner", "Owner")

// sideMain is an engine with a session in a worktree whose first turn ran prompt.
func sideMain(t *testing.T, prompt string) (eng *Engine, drv *scripted.Driver, id string) {
	t.Helper()
	eng, drv, _ = openTestEngine(t, t.TempDir(), time.Minute)
	t.Cleanup(func() { eng.Close() })
	if err := eng.SyncWorkspace("demo", initGitProject(t), "main", identityv1.Workspace_WORKSPACE_WORKTREE, "", nil); err != nil {
		t.Fatal(err)
	}
	res, err := eng.StartSession(context.Background(), sideOwner, &sessionv1.StartSessionRequest{
		ProjectId:     "demo",
		RuntimeMode:   identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
		Workspace:     &sessionv1.WorkspaceStrategy{Mode: identityv1.Workspace_WORKSPACE_WORKTREE},
		InitialPrompt: prompt,
	})
	if err != nil {
		t.Fatal(err)
	}
	return eng, drv, res.Session.SessionId
}

func openSide(t *testing.T, eng *Engine, id string) string {
	t.Helper()
	res, err := eng.OpenSideChat(context.Background(), sideOwner, &sessionv1.OpenSideChatRequest{ParentSessionId: id})
	if err != nil {
		t.Fatal(err)
	}
	return res.Session.SessionId
}

// askSide asks text in a side chat and returns its answer.
func askSide(t *testing.T, eng *Engine, req *sessionv1.DispatchMessageRequest) string {
	t.Helper()
	res, err := eng.DispatchMessage(context.Background(), sideOwner, req)
	if err != nil {
		t.Fatal(err)
	}
	return runAnswer(t, eng, req.SessionId, res.Run.RunId)
}

func runAnswer(t *testing.T, eng *Engine, id, runID string) string {
	t.Helper()
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		r, err := eng.st.Run(runID)
		if err != nil {
			t.Fatal(err)
		}
		switch r.Status {
		case sessionv1.RunStatus_RUN_STATUS_COMPLETED:
			proj := waitForSessionStatus(t, eng, sideOwner, id, sideIdle)
			var out []string
			for _, it := range proj.Items {
				if it.RunId == runID && it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE {
					out = append(out, it.Text)
				}
			}
			return strings.Join(out, "\n")
		case sessionv1.RunStatus_RUN_STATUS_FAILED, sessionv1.RunStatus_RUN_STATUS_INTERRUPTED:
			t.Fatalf("the run ended %v: %s", r.Status, r.ErrorMessage)
		}
	}
	t.Fatal("no answer")
	return ""
}

func mustHave(t *testing.T, what, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s lacks %q:\n%s", what, w, got)
		}
	}
}

func mustLack(t *testing.T, what, got string, not ...string) {
	t.Helper()
	for _, w := range not {
		if strings.Contains(got, w) {
			t.Errorf("%s has %q:\n%s", what, w, got)
		}
	}
}

// Asked while the main conversation works, a side chat answers from a copy of that
// conversation, in the same folder, and the main one goes on as if nothing was asked.
func TestSideChatBesideARunningTurn(t *testing.T) {
	ctx := context.Background()
	eng, drv, id := sideMain(t, "say the first answer")
	waitForSessionStatus(t, eng, sideOwner, id, sideIdle)
	if _, err := eng.DispatchMessage(ctx, sideOwner, &sessionv1.DispatchMessageRequest{SessionId: id, Text: "tool-sleep 60s"}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, sideOwner, id, sideRunning)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if s, _ := eng.st.Session(id); s.GetProgress().GetCurrentTool() != "" {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("no tool under way: %v", s.GetProgress())
		}
	}
	before, _ := eng.GetSession(ctx, sideOwner, id)

	side := openSide(t, eng, id)
	got := askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "echo-prompt"})
	mustHave(t, "the first question", got, "You are now in a side chat", "[Status]: working on turn 2", "[User]: tool-sleep 60s", "[Doing now]: sleep 60s")
	mustLack(t, "the first question", got, "the first answer") // it is in the copy already
	spec := drv.StartSpecs()[len(drv.StartSpecs())-1]
	pss, _ := eng.st.ProviderSessions(id)
	main, _ := eng.st.Session(id)
	if !spec.ReadOnly || !spec.ForkOnResume || spec.ResumeCursor != pss[0].ResumeCursor || spec.Workdir != main.GetWorkspaceStrategy().GetWorktreePath() {
		t.Errorf("started with read-only %v, fork %v of %q in %q", spec.ReadOnly, spec.ForkOnResume, spec.ResumeCursor, spec.Workdir)
	}

	got = askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "echo-prompt"})
	mustHave(t, "the second question", got, "[Status]: working on turn 2", "[Doing now]: sleep 60s")
	mustLack(t, "the second question", got, "You are now in a side chat", "[New since")
	if n := len(drv.StartSpecs()); n != 2 {
		t.Errorf("%d agents started, want the main one and the side chat's", n)
	}

	after, _ := eng.GetSession(ctx, sideOwner, id)
	if len(after.Items) != len(before.Items) || len(after.Runs) != len(before.Runs) || after.Session.Status != before.Session.Status ||
		after.Session.ActiveRunId != before.Session.ActiveRunId || !after.Session.UpdatedAt.AsTime().Equal(before.Session.UpdatedAt.AsTime()) {
		t.Errorf("the main conversation changed:\n%v\n%v", before.Session, after.Session)
	}
	if sc := after.Session.SideChat; sc.GetSessionId() != side || sc.GetTurnCount() != 2 || sc.GetStatus() != sideIdle || sc.GetSeenTurns() != 0 {
		t.Errorf("the session says of its side chat: %v", sc)
	}
	if _, err := eng.MarkSessionsSeen(ctx, sideOwner, &sessionv1.MarkSessionsSeenRequest{Sessions: []*sessionv1.SeenSession{{SessionId: side, Turns: 2}}}); err != nil {
		t.Fatal(err)
	}
	if s, _ := eng.st.Session(id); s.SideChat.GetSeenTurns() != 2 {
		t.Errorf("after the owner saw it: %v", s.SideChat)
	}
	if cps, _ := eng.st.Checkpoints(side); len(cps) != 0 {
		t.Errorf("%d checkpoints of a side chat", len(cps))
	}
}

// Each question carries what the main conversation did since the one before, and no more.
func TestSideChatIsToldWhatChanged(t *testing.T) {
	ctx := context.Background()
	eng, _, id := sideMain(t, "say one")
	waitForSessionStatus(t, eng, sideOwner, id, sideIdle)
	side := openSide(t, eng, id)
	mustHave(t, "asked of an idle session", askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "echo-prompt"}), "[Status]: idle, 1 turns done")

	askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: id, Text: "write a.txt|hello\nsay two is done"})
	got := askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "echo-prompt"})
	mustHave(t, "asked after another turn", got, "[Status]: idle, 2 turns done", "two is done", "[Edited File]: a.txt")
	mustLack(t, "asked after another turn", got, "say one")
	mustLack(t, "asked with nothing new", askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "echo-prompt"}), "two is done")

	if _, err := eng.RollbackCheckpoint(ctx, sideOwner, &sessionv1.RollbackCheckpointRequest{SessionId: id, BeforeRunOrdinal: 2}); err != nil {
		t.Fatal(err)
	}
	mustHave(t, "asked after a rewind", askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "echo-prompt"}), "[Rewound]: it was taken back to turn 1")
}

// A side chat changes nothing, whatever its session may do, and never waits for the owner.
func TestSideChatOnlyReads(t *testing.T) {
	eng, _, id := sideMain(t, "write kept.txt|x")
	main := waitForSessionStatus(t, eng, sideOwner, id, sideIdle).Session
	dir := main.GetWorkspaceStrategy().GetWorktreePath()
	side := openSide(t, eng, id)
	for _, c := range []struct{ ask, answer string }{
		{"write new.txt|x", "write declined"},
		{"shell touch new.txt", "command declined"},
		{"shell ls . && touch new.txt", "command declined"},
		{"shell git branch new", "command declined"},
		{"shell hermesh session list", "command declined"},
		{"shell git status|clean", ""},
		{"!touch new.txt", ""}, // no shell shortcut: words to the agent
		{"ask Which?|a|b", ""},
		{"env HERMESH_TOOLS_TOKEN", "HERMESH_TOOLS_TOKEN="},
	} {
		got := askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: side, Text: c.ask, RuntimeMode: identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS})
		mustHave(t, c.ask, got, c.answer)
		if c.answer == "" {
			mustLack(t, c.ask, got, "command declined")
		}
	}
	if reqs, _ := eng.st.RuntimeRequests(side); len(reqs) != 0 {
		t.Errorf("a side chat asked the owner: %v", reqs)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); !os.IsNotExist(err) {
		t.Errorf("a side chat made a file: %v", err)
	}
	if got := gitOut(t, dir, "branch", "--list", "new"); got != "" {
		t.Errorf("a side chat made a branch: %s", got)
	}
}

// Another agent has neither conversation: it is told both.
func TestSideChatWithAnotherAgent(t *testing.T) {
	ctx := context.Background()
	eng, _, id := sideMain(t, "say the main answer")
	waitForSessionStatus(t, eng, sideOwner, id, sideIdle)
	side := openSide(t, eng, id)
	askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "say the side answer"})
	got := askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "echo-prompt", ModelSelection: &sessionv1.ModelSelection{InstanceId: "alt-agent"}})
	mustHave(t, "asked of another agent", got, "<main_conversation>", "the main answer", "<side_chat_so_far>", "the side answer", "You are now in a side chat")
	if main, _ := eng.st.Session(id); main.GetModelSelection().GetInstanceId() != "scripted" {
		t.Errorf("the main conversation went to %v", main.ModelSelection)
	}
	eng.cat.Driver("alt").(*scripted.Driver).NoSideChat = true
	_, err := eng.DispatchMessage(ctx, sideOwner, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "x", ModelSelection: &sessionv1.ModelSelection{InstanceId: "alt-agent"}})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("an agent that cannot be held to reading: %v", err)
	}
}

// No list, search, watch or other caller has a side chat; what keeps the machine up for work does.
func TestSideChatIsInNoList(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng, _, id := sideMain(t, "say findme")
	waitForSessionStatus(t, eng, sideOwner, id, sideIdle)

	var mu sync.Mutex
	watched := map[string]bool{}
	go func() {
		_ = eng.WatchSessions(ctx, sideOwner, true, func(r *sessionv1.WatchSessionsResponse) error {
			mu.Lock()
			defer mu.Unlock()
			for _, s := range r.Sessions {
				watched[s.SessionId] = true
			}
			for _, d := range r.DeletedSessionIds {
				watched[d] = true
			}
			return nil
		})
	}()
	side := openSide(t, eng, id)
	askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "say findme too"})

	res, err := eng.ListSessions(ctx, sideOwner, &sessionv1.ListSessionsRequest{IncludeArchived: true})
	if err != nil || len(res.Sessions) != 1 || res.Sessions[0].SessionId != id {
		t.Errorf("the list: %v %v", res.GetSessions(), err)
	}
	found, err := eng.SearchSessions(ctx, sideOwner, &sessionv1.SearchSessionsRequest{Query: "findme"})
	if err != nil || len(found.Hits) != 1 {
		t.Errorf("the search: %v %v", found.GetHits(), err)
	}
	for name, p := range map[string]*Principal{
		"Her":      {Actor: &sessionv1.Actor{Kind: sessionv1.ActorKind_ACTOR_KIND_HER, Id: "her"}},
		"a person": {Actor: &sessionv1.Actor{Kind: sessionv1.ActorKind_ACTOR_KIND_PERSON, Id: "o_2"}, AllowedSessions: []string{id, side}},
		"a client": {Actor: &sessionv1.Actor{Kind: sessionv1.ActorKind_ACTOR_KIND_EXTERNAL_AGENT, Id: "c_1"}, TaskVisibility: identityv1.TaskVisibility_TASK_VISIBILITY_ALL},
	} {
		if _, err := eng.GetSession(ctx, p, side); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("%s reads the side chat: %v", name, err)
		}
		if _, err := eng.OpenSideChat(ctx, p, &sessionv1.OpenSideChatRequest{ParentSessionId: id}); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("%s opens the side chat: %v", name, err)
		}
	}

	if _, err := eng.DispatchMessage(ctx, sideOwner, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "hang"}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, sideOwner, side, sideRunning)
	sum := eng.SessionSummary()
	if eng.BusyCount() != 1 || sum.Running != 1 || sum.Counts["running"] != 0 || sum.ActiveByProject["demo"] != 0 {
		t.Errorf("with the side chat answering: busy %d, %+v", eng.BusyCount(), sum)
	}
	if err := eng.DeleteSession(ctx, sideOwner, side); err != nil {
		t.Fatal(err)
	}
	if s, _ := eng.st.Session(id); s.SideChat != nil {
		t.Errorf("a side chat gone is still told of: %v", s.SideChat)
	}
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if watched[side] || !watched[id] {
		t.Errorf("the watch had %v", watched)
	}
}

func TestSideChatFollowsItsSession(t *testing.T) {
	ctx := context.Background()
	eng, _, id := sideMain(t, "say one")
	waitForSessionStatus(t, eng, sideOwner, id, sideIdle)

	// Opened at once from two places, there is one.
	var wg sync.WaitGroup
	ids := make([]string, 8)
	for i := range ids {
		wg.Go(func() { ids[i] = openSide(t, eng, id) })
	}
	wg.Wait()
	side := ids[0]
	for _, other := range ids {
		if other != side {
			t.Fatalf("side chats: %v", ids)
		}
	}
	if _, err := eng.OpenSideChat(ctx, sideOwner, &sessionv1.OpenSideChatRequest{ParentSessionId: side}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a side chat of a side chat: %v", err)
	}

	for _, text := range []string{"hang", "say queued behind"} {
		if _, err := eng.DispatchMessage(ctx, sideOwner, &sessionv1.DispatchMessageRequest{SessionId: side, Text: text, Intent: sessionv1.DispatchIntent_DISPATCH_INTENT_QUEUE}); err != nil {
			t.Fatal(err)
		}
	}
	waitForSessionStatus(t, eng, sideOwner, side, sideRunning)
	archive := func(yes bool) {
		t.Helper()
		if _, err := eng.UpdateSession(ctx, sideOwner, &sessionv1.UpdateSessionRequest{SessionId: id, HasArchived: true, Archived: yes}); err != nil {
			t.Fatal(err)
		}
	}
	archive(true)
	waitForSessionStatus(t, eng, sideOwner, side, sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED)
	if _, err := eng.DispatchMessage(ctx, sideOwner, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "say x"}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("asked beside an archived session: %v", err)
	}
	archive(false)
	waitForSessionStatus(t, eng, sideOwner, side, sideIdle)
	mustHave(t, "asked once restored", askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "say back"}), "back")

	if err := eng.DeleteSession(ctx, sideOwner, id); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.st.Session(side); err == nil {
		t.Error("the side chat outlived its session")
	}
}

// Turned into a session of its own, it goes on from the side chat with its session's folder
// and permissions.
func TestSideChatBecomesASession(t *testing.T) {
	ctx := context.Background()
	eng, _, id := sideMain(t, "say one")
	main := waitForSessionStatus(t, eng, sideOwner, id, sideIdle).Session
	side := openSide(t, eng, id)
	if _, err := eng.ForkSession(ctx, sideOwner, &sessionv1.ForkSessionRequest{SourceSessionId: side}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("one with nothing asked: %v", err)
	}
	askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "say why this way"})
	res, err := eng.ForkSession(ctx, sideOwner, &sessionv1.ForkSessionRequest{SourceSessionId: side})
	if err != nil {
		t.Fatal(err)
	}
	s := res.Session
	if store.SideOf(s) != "" || s.RuntimeMode != main.RuntimeMode || s.GetWorkspaceStrategy().GetWorktreePath() != main.GetWorkspaceStrategy().GetWorktreePath() || s.GetLineage().GetParentSessionId() != id {
		t.Errorf("the new session: %v", s)
	}
	mustHave(t, "its first message", askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: s.SessionId, Text: "echo-prompt\nwrite made.txt|x"}), "no longer applies")
	if _, err := os.Stat(filepath.Join(main.GetWorkspaceStrategy().GetWorktreePath(), "made.txt")); err != nil {
		t.Errorf("the new session cannot write: %v", err)
	}
	if list, _ := eng.ListSessions(ctx, sideOwner, &sessionv1.ListSessionsRequest{}); len(list.Sessions) != 2 {
		t.Errorf("%d sessions listed", len(list.Sessions))
	}
}

// An agent whose sessions are not forked natively still has its side chats start from a copy of
// the conversation, and a session made of one start from a copy of that.
func TestSideChatWithoutNativeFork(t *testing.T) {
	eng, drv, id := sideMain(t, "say one")
	waitForSessionStatus(t, eng, sideOwner, id, sideIdle)
	drv.NoNativeFork = true
	side := openSide(t, eng, id)
	if got := askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "echo-prompt"}); strings.Contains(got, "<main_conversation>") {
		t.Errorf("the side chat was told a summary: %s", got)
	}
	res, err := eng.ForkSession(context.Background(), sideOwner, &sessionv1.ForkSessionRequest{SourceSessionId: side})
	if err != nil {
		t.Fatal(err)
	}
	mustHave(t, "a session made of it", askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: res.Session.SessionId, Text: "echo-prompt"}), "no longer applies")
	res, err = eng.ForkSession(context.Background(), sideOwner, &sessionv1.ForkSessionRequest{SourceSessionId: id})
	if err != nil || res.Session.ActiveProviderSessionId != "" {
		t.Errorf("another session was forked natively: %v %v", err, res)
	}
}

// Words are quoted from the main conversation into the side chat, and back.
func TestSideChatQuotes(t *testing.T) {
	eng, _, id := sideMain(t, "say main words")
	proj := waitForSessionStatus(t, eng, sideOwner, id, sideIdle)
	side := openSide(t, eng, id)
	answer := func(p *sessionv1.SessionProjection) string {
		for _, it := range p.Items {
			if it.Kind == sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE {
				return it.ItemId
			}
		}
		t.Fatal("no answer")
		return ""
	}
	mustHave(t, "asked about the main words", askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "echo-prompt",
		Quotes: []*sessionv1.MessageQuote{{ItemId: answer(proj), Text: "main words"}}}), "[Replying to your earlier message:]\n> main words")
	sideProj, _ := eng.GetSession(context.Background(), sideOwner, side)
	mustHave(t, "taken back", askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: id, Text: "echo-prompt",
		Quotes: []*sessionv1.MessageQuote{{ItemId: answer(sideProj), Text: "side words"}}}), "an answer I got in a side chat", "> side words")
}

// A machine that stops while a side chat answers ends that turn, and the side chat goes on.
func TestSideChatAfterARestart(t *testing.T) {
	ctx := context.Background()
	dir, repo := t.TempDir(), initGitProject(t)
	eng, _, _ := openTestEngine(t, dir, time.Minute)
	if err := eng.SyncWorkspace("demo", repo, "main", identityv1.Workspace_WORKSPACE_IN_PLACE, "", nil); err != nil {
		t.Fatal(err)
	}
	res, err := eng.StartSession(ctx, sideOwner, &sessionv1.StartSessionRequest{ProjectId: "demo", InitialPrompt: "say one"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Session.SessionId
	waitForSessionStatus(t, eng, sideOwner, id, sideIdle)
	side := openSide(t, eng, id)
	if _, err := eng.DispatchMessage(ctx, sideOwner, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "say thinking\nhang"}); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, eng, sideOwner, side, sideRunning)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if s, _ := eng.st.Session(side); s.GetProgress().GetLastMessageExcerpt() != "" {
			break
		}
	}
	eng.Close()

	eng, _, _ = openTestEngine(t, dir, time.Minute)
	defer eng.Close()
	if s, err := eng.st.Session(side); err != nil || s.Status == sideRunning || s.ActiveRunId != "" {
		t.Fatalf("after the restart: %v %v", s, err)
	}
	if s, _ := eng.st.Session(id); s.SideChat.GetStatus() == sideRunning {
		t.Errorf("the session still says its side chat answers: %v", s.SideChat)
	}
	mustHave(t, "asked after the restart", askSide(t, eng, &sessionv1.DispatchMessageRequest{SessionId: side, Text: "say again"}), "again")
}
