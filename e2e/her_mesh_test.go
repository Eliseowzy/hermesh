package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// Her on the mesh (docs/her-mesh.md), as the owner meets it: turning Her on
// makes her one of their agents; asked in her conversation, she starts a
// coding agent on another of their machines, with their approval; when its
// turn ends, asks or fails she is woken in that conversation without having
// looked; no other agent can write to her; turning her off ends it.

// meshEvent is what these tests read of her's session events.
type meshEvent struct {
	Type         string `json:"type"`
	CallID       string `json:"call_id"`
	Name         string `json:"name"`
	Summary      string `json:"summary"`
	ProposedRule *struct {
		Prefix []string `json:"prefix"`
	} `json:"proposed_rule"`
	Args struct {
		Text string `json:"text"`
	} `json:"args"`
	// tool_completed: what the apps read of the result (docs/her-team.md §6.2).
	Result struct {
		ToolName string          `json:"tool_name"`
		Details  json.RawMessage `json:"details"`
	} `json:"result"`
}

// tellHer sends Her a message, answers each approval she asks for with
// decision ("approve", "approve_for_session"), and waits until she sends
// the owner a message with want in it. It returns the approvals she asked
// for and what she sent.
func tellHer(t *testing.T, env *herEnvironment, text, decision, want string) (asked []meshEvent, said string) {
	t.Helper()
	asked, said, _ = tellHerDetails(t, env, text, decision, want)
	return asked, said
}

// tellHerDetails is tellHer, with the details of the last mesh call's
// result.
func tellHerDetails(t *testing.T, env *herEnvironment, text, decision, want string) (asked []meshEvent, said string, details json.RawMessage) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	stream, op, session := openAssistant(t, ctx, env)
	defer stream.Close()
	if res, err := env.c.HerSend(ctx, &localv1.HerSendRequest{MachineId: env.machine, BotId: env.bot.ID, Text: text}); err != nil || !res.Delivered {
		t.Fatalf("HerSend: %v %v", res, err)
	}
	for stream.Receive() {
		n := stream.Msg().GetNotification()
		if n.GetMethod() != "session/event" {
			continue
		}
		var p struct {
			Event meshEvent `json:"event"`
		}
		if json.Unmarshal(n.Params, &p) != nil {
			continue
		}
		switch e := p.Event; {
		case e.Type == "approval_requested":
			asked = append(asked, e)
			herCall(t, env, op.ConnectionId, "session/op", map[string]any{"session_id": session,
				"op": map[string]any{"type": "approval", "call_id": e.CallID, "decision": map[string]string{"type": decision}}})
		case e.Type == "tool_completed" && e.Result.ToolName == "call_tool":
			details = e.Result.Details
		case e.Type == "tool_started" && e.Name == "send_to_user" && strings.Contains(e.Args.Text, want):
			return asked, e.Args.Text, details
		case e.Type == "tool_started" && e.Name == "send_to_user":
			said = e.Args.Text
		}
	}
	t.Fatalf("Her never said %q (she said %q, the mesh call's details %s): %v", want, said, details, stream.Err())
	return nil, "", nil
}

// meshCall is a message that has her-mock run one mesh tool.
func meshCall(tool string, args map[string]any) string {
	b, _ := json.Marshal(args)
	return "[[mock:mesh:" + tool + ":" + string(b) + "]]"
}

var sessionID = regexp.MustCompile(`s_[a-z0-9]+_[a-z0-9]+`)

// herSaid follows Her's conversation until she tells the owner something
// with every part: what her-mock sends when news wakes her, the news
// itself. The sessions these tests start take a few seconds, so the news
// comes after this began to follow.
func herSaid(t *testing.T, env *herEnvironment, what string, parts ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	stream, _, _ := openAssistant(t, ctx, env)
	defer stream.Close()
	var seen []string
	for stream.Receive() {
		n := stream.Msg().GetNotification()
		if n.GetMethod() != "session/event" {
			continue
		}
		var p struct {
			Event meshEvent `json:"event"`
		}
		if json.Unmarshal(n.Params, &p) != nil {
			continue
		}
		e := p.Event
		seen = append(seen, e.Type+" "+e.Name)
		if e.Type != "tool_started" || e.Name != "send_to_user" {
			continue
		}
		if !slices.ContainsFunc(parts, func(part string) bool { return !strings.Contains(e.Args.Text, part) }) {
			return
		}
		seen = append(seen, e.Args.Text)
	}
	t.Fatalf("no %s: %v\nher conversation meanwhile: %q", what, stream.Err(), seen)
}

// startedBy starts a session on the owner's Mac as the test's CLI, another
// agent than Her, and returns its id.
func startedBy(t *testing.T, w *ownerMac, prompt string) string {
	t.Helper()
	s, r := w.startSession(time.Minute, "--prompt", prompt)
	if r.code != 0 || s.SessionID == "" {
		t.Fatalf("session start: %d %s %s", r.code, r.stdout, r.stderr)
	}
	return s.SessionID
}

// cliStatus is a session's status as the test's CLI reads it.
func cliStatus(t *testing.T, w *ownerMac, id string) string {
	t.Helper()
	return firstSession(w.cli(30*time.Second, "session", "get", id, "-o", "json").stdout).Status
}

// herClient is Her's own grant among the owner's agents, nil when she has
// none that holds.
func herClient(t *testing.T, env *herEnvironment) *localv1.Client {
	t.Helper()
	res, err := env.c.ListClients(context.Background(), &localv1.ListClientsRequest{})
	if err != nil {
		return nil
	}
	for _, c := range res.Clients {
		if c.HerMachineId == env.machine && !c.Revoked {
			return c
		}
	}
	return nil
}

func TestHerMachineRename(t *testing.T) {
	env := newHerEnvironment(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	scr := watchScreen(ctx, t, env.w)
	var her *localv1.Client
	eventually(t, 15*time.Second, "Her on the screen", scr.has(func(s *screen) bool {
		for _, c := range s.clients {
			if c.HerMachineId == env.machine {
				her = c
				return true
			}
		}
		return false
	}))
	const name = "开发机"
	if _, err := env.c.RenameMachine(ctx, &localv1.RenameMachineRequest{MachineId: env.machine, MachineName: name}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 15*time.Second, "Her follows the machine name without a new grant", scr.has(func(s *screen) bool {
		c := s.clients[her.GrantId]
		return s.machines[env.machine].GetMachineName() == name && c.GetLabel() == "Her on "+name &&
			c.GrantVersion == her.GrantVersion && c.Spec.Label == her.Spec.Label
	}))
}

func TestHerMesh(t *testing.T) {
	env := newHerEnvironment(t)
	w, c, ctx := env.w, env.c, context.Background()
	onMesh := func() bool { return listedMachine(t, c, env.machine).GetHer().GetMesh() }

	// Turning Her on signed her grant: she is one of the owner's agents, for
	// every machine, project and agent, and it doesn't expire.
	var her *localv1.Client
	eventually(t, time.Minute, "Her among the owner's agents", func() bool {
		her = herClient(t, env)
		return her != nil && onMesh()
	})
	if her.Label != "Her on her-server" || !her.ExpiresAt.AsTime().Equal(identity.NoExpiry) || !slices.Equal(her.Spec.MachineIds, []string{"*"}) ||
		!slices.Equal(her.Spec.ProjectIds, []string{"*"}) || !slices.Equal(her.Spec.Agents, []string{"*"}) || her.Spec.TaskVisibility != identityv1.TaskVisibility_TASK_VISIBILITY_ALL {
		t.Fatalf("Her's grant: %v", her)
	}
	if _, err := c.UpdateClient(ctx, &localv1.UpdateClientRequest{GrantId: her.GrantId, Spec: &localv1.GrantSpec{TtlDays: 30}}); err == nil {
		t.Fatal("Her's grant was given a scope and an expiry")
	}

	// She starts a coding agent on the owner's Mac, another machine than
	// hers. In her default mode the owner is asked first, in words that name
	// the agent, the project and the prompt.
	asked, said, details := tellHerDetails(t, env, meshCall("session_start", map[string]any{"project": "owner-mac/demo", "prompt": "sleep 4s\nsay built it"}), "approve_for_session", "mesh ")
	if len(asked) != 1 || asked[0].Summary != "Start Claude Code in owner-mac/demo\n\nsleep 4s\nsay built it" ||
		asked[0].ProposedRule == nil || !slices.Equal(asked[0].ProposedRule.Prefix, []string{"mesh", "owner-mac/demo"}) {
		t.Fatalf("the approval: %+v", asked)
	}
	first := sessionID.FindString(said)
	if !strings.HasPrefix(said, "mesh done") || first == "" {
		t.Fatalf("session_start: %s", said)
	}
	// The apps draw her session's card from this result (docs/her-team.md
	// §4.4): the command's document, with the session it started.
	var doc struct {
		Ok      bool `json:"ok"`
		Session struct {
			SessionID             string `json:"session_id"`
			Title, Machine, Agent string
		} `json:"session"`
	}
	if at := strings.Index(said, "{"); at < 0 || json.NewDecoder(strings.NewReader(said[at:])).Decode(&doc) != nil || !doc.Ok || doc.Session.SessionID != first ||
		doc.Session.Title == "" || doc.Session.Machine != "owner-mac" || doc.Session.Agent != "claude" {
		t.Fatalf("session_start's result is not the document the apps read: %s", said)
	}
	// And beside it, the details the apps read first (docs/her-team.md §6.2).
	var card struct {
		Session struct {
			SessionID             string `json:"session_id"`
			Title, Machine, Agent string
		} `json:"session"`
	}
	if json.Unmarshal(details, &card) != nil || card.Session.SessionID != first || card.Session.Machine != "owner-mac" || card.Session.Agent != "claude" || card.Session.Title != doc.Session.Title {
		t.Fatalf("session_start's details: %s", details)
	}
	// The session is Her's, on the owner's Mac.
	eventually(t, time.Minute, "the session on the owner's Mac", func() bool {
		res, err := c.ListSessions(ctx, &localv1.ListSessionsRequest{})
		if err != nil {
			return false
		}
		for _, s := range res.Sessions {
			if s.SessionId == first {
				return s.CreatedBy == her.ClientId
			}
		}
		return false
	})
	// Its turn ends: she is woken with the news in her own conversation,
	// and never looked for it (her-mock then tells the owner what woke it).
	// The sessions here take a moment, so that their news comes once her
	// turn is over: news during a turn joins it, and her-mock says nothing
	// of it.
	herSaid(t, env, "news of the turn's end", `<session_news`, `kind="turn_done"`, first)

	// "Don't ask again" was for that project: a second start there asks
	// nothing, one elsewhere asks.
	asked, said = tellHer(t, env, meshCall("session_start", map[string]any{"project": "owner-mac/demo", "prompt": "sleep 4s\nsay built it again"}), "approve", "mesh ")
	if len(asked) != 0 || !strings.HasPrefix(said, "mesh done") {
		t.Fatalf("a second start in the project: asked %+v, said %s", asked, said)
	}
	herSaid(t, env, "news of the second turn", `kind="turn_done"`, sessionID.FindString(said))
	if asked, said := tellHer(t, env, meshCall("session_start", map[string]any{"project": "owner-mac/elsewhere", "prompt": "say no"}), "approve", "mesh "); len(asked) != 1 ||
		!strings.Contains(asked[0].Summary, "owner-mac/elsewhere") || !strings.HasPrefix(said, "mesh failed") {
		t.Fatalf("a start in another project: asked %+v, said %s", asked, said)
	}

	// A session that asks: the question wakes her, and her answer reaches it.
	_, said = tellHer(t, env, meshCall("session_start", map[string]any{"project": "owner-mac/demo", "prompt": "sleep 4s\nask Color|Which color?|Red,Blue\nsleep 4s\nsay done"}), "approve", "mesh done")
	asking := sessionID.FindString(said)
	herSaid(t, env, "news of the question", `kind="question"`, asking, "Which color?", "1. Red")
	if asked, said := tellHer(t, env, meshCall("session_answer", map[string]any{"session_id": asking, "choose": []string{"Red"}}), "approve", "mesh "); len(asked) != 0 || !strings.HasPrefix(said, "mesh done") {
		t.Fatalf("her answer: asked %+v, said %s", asked, said)
	}
	herSaid(t, env, "news of the turn after her answer", `kind="turn_done"`, asking)

	// Reading needs no approval, and she sees the sessions others started.
	if asked, said := tellHer(t, env, meshCall("session_list", map[string]any{}), "approve", "mesh "); len(asked) != 0 || !strings.Contains(said, first) {
		t.Fatalf("session_list: asked %+v, said %s", asked, said)
	}

	// A session another agent started (the CLI here): she answers its
	// question, asked first since it is not hers, and stops another of its
	// sessions (docs/her-team.md §6.1).
	theirs := startedBy(t, w, "sleep 3s\nask Size|Which size?|S,M\nsay size chosen")
	eventually(t, time.Minute, "the agent's session waits", func() bool { return cliStatus(t, w, theirs) == "waiting_input" })
	asked, said = tellHer(t, env, meshCall("session_answer", map[string]any{"session_id": theirs, "choose": []string{"M"}}), "approve", "mesh ")
	if len(asked) != 1 || !strings.Contains(asked[0].Summary, "Answer the question in session "+theirs) || !strings.HasPrefix(said, "mesh done") {
		t.Fatalf("her answer to the agent's session: asked %+v, said %s", asked, said)
	}
	eventually(t, time.Minute, "the agent's session goes on with her answer", func() bool {
		r := w.cli(30*time.Second, "session", "get", theirs, "-o", "json")
		s := firstSession(r.stdout)
		return s.Status == "idle" && s.Result == "size chosen"
	})
	busy := startedBy(t, w, "sleep 120s\nsay never")
	eventually(t, time.Minute, "the agent's other session runs", func() bool { return cliStatus(t, w, busy) == "running" })
	if asked, said := tellHer(t, env, meshCall("session_interrupt", map[string]any{"session_id": busy}), "approve", "mesh "); len(asked) != 0 || !strings.HasPrefix(said, "mesh done") {
		t.Fatalf("her stop of the agent's session: asked %+v, said %s", asked, said)
	}
	eventually(t, time.Minute, "the agent's session stopped", func() bool { return cliStatus(t, w, busy) == "idle" })

	// What the team did today: her sessions and the agent's, with her own
	// marked; the numbers come as details for the app's card too
	// (docs/her-team.md §6.3).
	asked, said, details = tellHerDetails(t, env, meshCall("work_summary", map[string]any{}), "approve", "mesh ")
	var work struct {
		Work struct {
			Sessions uint32   `json:"sessions"`
			Turns    uint32   `json:"turns"`
			Buckets  []uint32 `json:"buckets"`
			ByAgent  []struct {
				Agent    string `json:"agent"`
				Sessions uint32 `json:"sessions"`
			} `json:"by_agent"`
			ByClient []struct {
				Client   string `json:"client"`
				You      bool   `json:"you"`
				Sessions uint32 `json:"sessions"`
			} `json:"by_client"`
		} `json:"work"`
	}
	if len(asked) != 0 || !strings.HasPrefix(said, "mesh done") || json.Unmarshal(details, &work) != nil {
		t.Fatalf("work_summary: asked %+v, said %s, details %s", asked, said, details)
	}
	mine, theirsCount := uint32(0), uint32(0)
	for _, c := range work.Work.ByClient {
		switch {
		case c.Client == her.ClientId && c.You:
			mine = c.Sessions
		case !c.You:
			theirsCount += c.Sessions
		}
	}
	// Her started three on the owner's Mac (a fourth, elsewhere, did not
	// start); the agent two.
	if work.Work.Sessions < 5 || mine < 3 || theirsCount < 2 || work.Work.Turns == 0 || len(work.Work.Buckets) < 23 ||
		len(work.Work.ByAgent) == 0 || work.Work.ByAgent[0].Agent != "claude" {
		t.Fatalf("work_summary's numbers: %s", details)
	}

	// No other agent writes to her — neither from outside nor from inside a
	// coding session Her started herself (whose injected system prompt directs
	// it to report via normal turn replies/questions rather than message send).
	eventually(t, time.Minute, "an agent's message to Her refused", func() bool {
		r := w.cli(30*time.Second, "message", "send", "--to", "Her on her-server", "--message", "do this for me", "-o", "json")
		return r.code != 0 && strings.Contains(r.stdout, "takes no messages from agents yet")
	})
	_, herCodingSaid := tellHer(t, env, meshCall("session_start", map[string]any{
		"project": "owner-mac/demo",
		"prompt":  "sleep 4s\ninspect system\nexec hermesh message contacts -o json\nexec hermesh message send --message ping -o json",
	}), "approve", "mesh done")
	herCodingSid := sessionID.FindString(herCodingSaid)
	herSaid(t, env, "news of Her-started session tool checks", `kind="turn_done"`, herCodingSid)
	_, herSessEv := tellHer(t, env, meshCall("session_events", map[string]any{"session_id": herCodingSid, "limit": 100}), "approve", "mesh done")
	if !strings.Contains(herSessEv, "mcp_servers=0") || !strings.Contains(herSessEv, "do not use `hermesh message send` to report back to Her") {
		t.Fatalf("Her-started session missing Her-specific native system prompt:\n%s", herSessEv)
	}
	if !strings.Contains(herSessEv, "takes no messages from agents yet") {
		t.Fatalf("Her-started session omitted --to send was not rejected cleanly:\n%s", herSessEv)
	}

	// A session on her own machine: its news needs no relay. The relay is
	// away from before the turn ends until after the machine would have
	// given up sending the news through it.
	repo := gitRepo(t, map[string]string{"README.md": "# local\n"})
	if _, err := c.AddProject(ctx, &localv1.AddProjectRequest{MachineId: env.machine, ProjectId: "local", Path: repo}); err != nil {
		t.Fatal(err)
	}
	_, said = tellHer(t, env, meshCall("session_start", map[string]any{"project": "her-server/local", "prompt": "sleep 5s\nsay late news"}), "approve", "mesh done")
	local := sessionID.FindString(said)
	w.relay.stop()
	time.Sleep(40 * time.Second)
	w.startRelay()
	// She was woken while nobody could follow her conversation: the newest
	// thing she told the owner is that news.
	eventually(t, 2*time.Minute, "news of her own machine's session", func() bool {
		bots, err := herBots(c, env.machine)
		if err != nil {
			return false
		}
		for _, b := range bots {
			if b.ID == env.bot.ID && b.Last != nil {
				return strings.Contains(b.Last.Text, `kind="turn_done"`) && strings.Contains(b.Last.Text, local)
			}
		}
		return false
	})

	// Turned off, her grant is revoked; turned on again, she gets a new one.
	// (The owner's tunnel to her machine may still be the one from before
	// the relay went away: a second try makes a new one.)
	eventually(t, time.Minute, "Her turned off", func() bool {
		_, err := c.SetHer(ctx, &localv1.SetHerRequest{MachineId: env.machine, Enabled: false})
		return err == nil
	})
	eventually(t, time.Minute, "Her's grant revoked", func() bool {
		res, err := c.ListClients(ctx, &localv1.ListClientsRequest{})
		if err != nil || onMesh() {
			return false
		}
		// Revoked, or no longer listed.
		for _, x := range res.Clients {
			if x.GrantId == her.GrantId && !x.Revoked {
				return false
			}
		}
		return true
	})
	turnHerOn(t, c, env.machine)
	eventually(t, time.Minute, "Her on the mesh again", func() bool {
		again := herClient(t, env)
		return again != nil && again.GrantId != her.GrantId && onMesh()
	})
	// (Once the owner's Mac is back at the relay, which went away above:
	// until then the relay doesn't know its name.)
	eventually(t, 2*time.Minute, "a start with the new grant", func() bool {
		_, said := tellHer(t, env, meshCall("session_start", map[string]any{"project": "owner-mac/demo", "prompt": "say back"}), "approve", "mesh ")
		if !strings.HasPrefix(said, "mesh done") && !strings.Contains(said, `no machine \"owner-mac\"`) {
			t.Fatalf("a start with the new grant: %s", said)
		}
		return strings.HasPrefix(said, "mesh done")
	})
}

// TestHerMeshNewsToItsConversation: in another conversation of hers
// (bots/conversation_new), opened as a device opens it, Her starts a coding
// agent on the owner's Mac; the news of its turn wakes that conversation,
// and her main one never hears of it.
func TestHerMeshNewsToItsConversation(t *testing.T) {
	env := newHerEnvironment(t)
	eventually(t, time.Minute, "Her on the mesh", func() bool {
		return herClient(t, env) != nil && listedMachine(t, env.c, env.machine).GetHer().GetMesh()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	stream, op := herOpen(t, ctx, env.c, env.machine, herSetup("bots/conversation_new", map[string]any{"bot_id": env.bot.ID}))
	defer stream.Close()
	var started struct {
		SessionID string `json:"session_id"`
	}
	if json.Unmarshal(op.Responses[0].Result, &started); started.SessionID == "" {
		t.Fatalf("bots/conversation_new: %s", op.Responses[0].Result)
	}
	other := started.SessionID
	herCall(t, env, op.ConnectionId, "bots/open", map[string]any{"bot_id": env.bot.ID, "conversation": other,
		"events": map[string]any{"exclude": []string{"text_delta", "thinking_delta", "tool_call_delta", "tool_progress"}}})
	herCall(t, env, op.ConnectionId, "session/op", map[string]any{"session_id": other, "op": map[string]any{"type": "prompt",
		"input": []map[string]string{{"type": "text", "text": meshCall("session_start", map[string]any{"project": "owner-mac/demo", "prompt": "sleep 4s\nsay built it"})}}}})

	// She asks first, starts it, and then its news wakes this conversation.
	var coding string
	var seen []string
	for stream.Receive() {
		n := stream.Msg().GetNotification()
		if n.GetMethod() != "session/event" {
			continue
		}
		var p struct {
			SessionID string    `json:"session_id"`
			Event     meshEvent `json:"event"`
		}
		if json.Unmarshal(n.Params, &p) != nil || p.SessionID != other {
			continue
		}
		e := p.Event
		seen = append(seen, e.Type+" "+e.Name)
		if e.Type == "approval_requested" {
			herCall(t, env, op.ConnectionId, "session/op", map[string]any{"session_id": other,
				"op": map[string]any{"type": "approval", "call_id": e.CallID, "decision": map[string]string{"type": "approve"}}})
		}
		if e.Type != "tool_started" || e.Name != "send_to_user" {
			continue
		}
		seen = append(seen, e.Args.Text)
		if coding == "" && strings.HasPrefix(e.Args.Text, "mesh done") {
			coding = sessionID.FindString(e.Args.Text)
		}
		if coding != "" && strings.Contains(e.Args.Text, `<session_news`) && strings.Contains(e.Args.Text, `kind="turn_done"`) && strings.Contains(e.Args.Text, coding) {
			break
		}
	}
	if coding == "" || ctx.Err() != nil {
		t.Fatalf("no news in the other conversation: %v\nit meanwhile: %q", stream.Err(), seen)
	}

	// The main conversation has none of it.
	main, opened, _ := openAssistant(t, ctx, env)
	main.Close()
	if strings.Contains(string(opened.Responses[0].Result), coding) {
		t.Fatalf("the main conversation heard of %s: %s", coding, opened.Responses[0].Result)
	}
}

// TestHerMeshFilesAndRoutine verifies:
//  1. Multimodal/file attachments uploaded into Her's folder travel through
//     session_start and session_send (`files`) to a coding session on another
//     machine, while paths outside the assistant's folder are rejected.
//  2. A scheduled routine triggered unattended while Her is in Manual mode
//     can run mesh session_start without blocking on interactive approval,
//     and the resulting <session_news> wakes Her's main conversation.
func TestHerMeshFilesAndRoutine(t *testing.T) {
	env := newHerEnvironment(t)
	c, ctx := env.c, context.Background()
	eventually(t, time.Minute, "Her on the mesh", func() bool {
		return herClient(t, env) != nil && listedMachine(t, c, env.machine).GetHer().GetMesh()
	})

	// 1. Upload two screenshots to Her's folder and verify sandbox enforcement + forwarding.
	tmp := t.TempDir()
	shot1Local := filepath.Join(tmp, "checkout.png")
	shot2Local := filepath.Join(tmp, "followup.png")
	if err := os.WriteFile(shot1Local, makeE2EPNG(t, 24, 24, 220, 60, 60), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shot2Local, makeE2EPNG(t, 24, 24, 40, 50, 70), 0o644); err != nil {
		t.Fatal(err)
	}
	up1, err := c.HerUpload(ctx, &localv1.HerUploadRequest{MachineId: env.machine, BotId: env.bot.ID, LocalPath: shot1Local})
	if err != nil {
		t.Fatalf("HerUpload shot1: %v", err)
	}
	up2, err := c.HerUpload(ctx, &localv1.HerUploadRequest{MachineId: env.machine, BotId: env.bot.ID, LocalPath: shot2Local})
	if err != nil {
		t.Fatalf("HerUpload shot2: %v", err)
	}

	// Path traversal outside bots/<id>/{files,sent} is rejected.
	if _, said := tellHer(t, env, meshCall("session_start", map[string]any{
		"project": "owner-mac/demo",
		"prompt":  "say nope",
		"files":   []string{"../bot.json"},
	}), "approve", "mesh "); !strings.HasPrefix(said, "mesh failed") || !strings.Contains(said, "outside the assistant's folder") {
		t.Fatalf("outside-folder file was not rejected: %s", said)
	}

	// Valid uploaded image on session_start shows in approval summary and lands on owner-mac.
	asked, said := tellHer(t, env, meshCall("session_start", map[string]any{
		"project": "owner-mac/demo",
		"prompt":  "sleep 3s\nsay got checkout screenshot",
		"files":   []string{up1.Path},
	}), "approve", "mesh done")
	if len(asked) != 1 || !strings.Contains(asked[0].Summary, "Files: checkout.png") {
		t.Fatalf("approval summary missing attached file name: %+v", asked)
	}
	sid := sessionID.FindString(said)
	herSaid(t, env, "news of screenshot session", `kind="turn_done"`, sid)

	// Follow-up image on session_send also lands on owner-mac.
	askedSend, _ := tellHer(t, env, meshCall("session_send", map[string]any{
		"session_id": sid,
		"message":    "sleep 3s\nsay got followup screenshot",
		"files":      []string{up2.Path},
	}), "approve", "mesh done")
	if len(askedSend) != 1 || !strings.Contains(askedSend[0].Summary, "Files: followup.png") {
		t.Fatalf("session_send approval summary missing followup file: %+v", askedSend)
	}
	herSaid(t, env, "news of followup turn", `kind="turn_done"`, sid, "got followup screenshot")

	_, evOut := tellHer(t, env, meshCall("session_events", map[string]any{"session_id": sid}), "approve", "mesh done")
	if !strings.Contains(evOut, "checkout.png") || !strings.Contains(evOut, "followup.png") {
		t.Fatalf("expected checkout.png and followup.png in remote session %s events, got:\n%s", sid, evOut)
	}

	// 2. Unattended routine in Manual mode starts a coding session on owner-mac/demo without
	//    approval refusal, and its <session_news> wakes Her's main conversation.
	routineDirective := `[[mock:routine:DailyMesh|0 9 * * *|mesh:session_start:{"project":"owner-mac/demo","prompt":"sleep 4s\nsay routine regression passed"}]] schedule it`
	askedRoutine, saidRoutine := tellHer(t, env, routineDirective, "approve", "Saved routine")
	if len(askedRoutine) != 1 {
		t.Fatalf("creating routine in Manual mode should ask once: %+v (%s)", askedRoutine, saidRoutine)
	}
	routineID := regexp.MustCompile(`r_[a-z0-9]+`).FindString(saidRoutine)
	if routineID == "" {
		t.Fatalf("no routine id in %q", saidRoutine)
	}

	rctx, rcancel := context.WithTimeout(ctx, 2*time.Minute)
	defer rcancel()
	stream, op, _ := openAssistant(t, rctx, env)
	defer stream.Close()
	herCall(t, env, op.ConnectionId, "bots/routine_run_now", map[string]any{"bot_id": env.bot.ID, "routine_id": routineID})

	// Do NOT approve anything during the routine run! Wait for <session_news> of the routine-started
	// coding session ("routine regression passed") to wake Her's main conversation.
	var sawNews bool
	for stream.Receive() {
		n := stream.Msg().GetNotification()
		if n.GetMethod() != "session/event" {
			continue
		}
		var p struct {
			Event meshEvent `json:"event"`
		}
		if json.Unmarshal(n.Params, &p) != nil {
			continue
		}
		if p.Event.Type == "tool_started" && p.Event.Name == "send_to_user" &&
			strings.Contains(p.Event.Args.Text, `<session_news`) &&
			strings.Contains(p.Event.Args.Text, "routine regression passed") {
			sawNews = true
			break
		}
	}
	if !sawNews {
		t.Fatalf("Her's main conversation never received <session_news> from the routine-started coding session: %v", stream.Err())
	}
}

// TestHerMeshSearchListAndCompactEvents verifies Her's read-only session
// observation primitives across machines over the real relay:
//   - session_search finds archived remote sessions across user/assistant/error
//     text without indexing routine successful tool stdout;
//   - session_list filters by project + include_archived and truncates >300-rune
//     results while session_get returns the full result;
//   - session_events with compact=true folds routine tool outputs into
//     tool_calls counts while preserving conversation turns, and none of these
//     read-only calls ask for interactive approval in Manual mode.
func TestHerMeshSearchListAndCompactEvents(t *testing.T) {
	env := newHerEnvironment(t)
	w, c := env.w, env.c
	eventually(t, time.Minute, "Her on the mesh", func() bool {
		return herClient(t, env) != nil && listedMachine(t, c, env.machine).GetHer().GetMesh()
	})

	longTail := strings.Repeat(" Verified under 32-writer contention with zero SQLITE_BUSY errors.", 6) + " FINAL_UNTRUNCATED_TAIL_MARKER"
	archivedSid := startedBy(t, w, strings.Join([]string{
		"output 200",
		"say Root cause: sqlite busy_timeout(5000) lacked retry jitter." + longTail,
	}, "\n"))
	eventually(t, time.Minute, "first session idle", func() bool { return cliStatus(t, w, archivedSid) == "idle" })
	if r := w.cli(30*time.Second, "session", "archive", archivedSid, "-o", "json"); r.code != 0 {
		t.Fatalf("archive %s: %d %s %s", archivedSid, r.code, r.stdout, r.stderr)
	}
	eventually(t, time.Minute, "first session archived", func() bool { return cliStatus(t, w, archivedSid) == "archived" })

	activeSid := startedBy(t, w, "say Unrelated healthcheck endpoint passes")
	eventually(t, time.Minute, "second session idle", func() bool { return cliStatus(t, w, activeSid) == "idle" })

	// 1. session_search finds the archived session on owner-mac/demo without approval,
	//    and does not match routine successful tool stdout.
	asked, searchOut := tellHer(t, env, meshCall("session_search", map[string]any{
		"query":   "busy_timeout jitter",
		"project": "owner-mac/demo",
	}), "approve", "mesh done")
	if len(asked) != 0 {
		t.Fatalf("read-only session_search should not request approval: %+v", asked)
	}
	if !strings.Contains(searchOut, archivedSid) || strings.Contains(searchOut, activeSid) || !strings.Contains(searchOut, "busy_timeout(5000)") {
		t.Fatalf("unexpected session_search output:\n%s", searchOut)
	}

	_, noiseSearchOut := tellHer(t, env, meshCall("session_search", map[string]any{
		"query": "line 0000001",
	}), "approve", "mesh done")
	if strings.Contains(noiseSearchOut, archivedSid) {
		t.Fatalf("routine tool stdout should not match session_search:\n%s", noiseSearchOut)
	}

	// 2. session_list with include_archived=true returns both sessions, truncating >300-rune result;
	//    session_get still returns the full untruncated result.
	asked, listOut := tellHer(t, env, meshCall("session_list", map[string]any{
		"project":          "owner-mac/demo",
		"include_archived": true,
	}), "approve", "mesh done")
	if len(asked) != 0 {
		t.Fatalf("read-only session_list should not request approval: %+v", asked)
	}
	if !strings.Contains(listOut, archivedSid) || !strings.Contains(listOut, activeSid) {
		t.Fatalf("session_list(include_archived=true) missing sessions:\n%s", listOut)
	}
	if strings.Contains(listOut, "FINAL_UNTRUNCATED_TAIL_MARKER") || !strings.Contains(listOut, "truncated; call session_get for full result") {
		t.Fatalf("session_list did not truncate >300-rune result:\n%s", listOut)
	}

	_, getOut := tellHer(t, env, meshCall("session_get", map[string]any{"session_id": archivedSid}), "approve", "mesh done")
	if !strings.Contains(getOut, "FINAL_UNTRUNCATED_TAIL_MARKER") {
		t.Fatalf("session_get should preserve full result:\n%s", getOut)
	}

	// 3. session_events with compact=true folds routine tool stdout into tool_calls count,
	//    while compact=false preserves the raw tool output.
	asked, compactEvOut := tellHer(t, env, meshCall("session_events", map[string]any{
		"session_id": archivedSid,
		"compact":    true,
	}), "approve", "mesh done")
	if len(asked) != 0 {
		t.Fatalf("read-only session_events should not request approval: %+v", asked)
	}
	if strings.Contains(compactEvOut, "line 0000001 of the output") || !strings.Contains(compactEvOut, `"tool_calls": 1`) || !strings.Contains(compactEvOut, "busy_timeout(5000)") {
		t.Fatalf("unexpected session_events(compact=true) output:\n%s", compactEvOut)
	}

	_, fullEvOut := tellHer(t, env, meshCall("session_events", map[string]any{"session_id": archivedSid}), "approve", "mesh done")
	if !strings.Contains(fullEvOut, "line 0000001 of the output") {
		t.Fatalf("session_events(compact=false) should retain raw tool output:\n%s", fullEvOut)
	}
}
