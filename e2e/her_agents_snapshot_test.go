package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	herv1 "github.com/hermeshai/hermesh/gen/go/hermesh/her/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
)

// TestHerOpensWithoutOldAgentsHistory: a long conversation's snapshot, as the
// apps open it (bots/open with history_limit 40, through hermeshd), carries
// the history of only the sub-agents launched in its last items; one launched
// long before comes with none of its own, and its cursor reads it
// (session/history), as the apps do when an earlier page brings its launch.
// A conversation with dozens of old sub-agents made a snapshot of megabytes,
// which took half a minute and more to reach the iPhone over the relay.
func TestHerOpensWithoutOldAgentsHistory(t *testing.T) {
	her, mockBin := herBinaries(t)
	mock := startHerMock(t, mockBin)
	w := newOwnerMac(t, herEnv(her, herConsole(t), herHome(t, mock.models), mock.base), &localv1.GrantSpec{})
	t.Cleanup(w.owner.stop)
	c := w.app.client
	mac := localMachine(t, c)
	turnHerOn(t, c, mac)
	bot := defaultBot(t, c, mac)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	stream, _ := herOpen(t, ctx, c, mac, herSetup("bots/open", map[string]string{"bot_id": bot.ID}))
	// Sends text, and waits until Her said `until` and her task then ended.
	say := func(text, until string) {
		t.Helper()
		if res, err := c.HerSend(ctx, &localv1.HerSendRequest{MachineId: mac, BotId: bot.ID, Text: text}); err != nil || !res.Delivered {
			t.Fatalf("HerSend %q: %v %v", text, res, err)
		}
		said := false
		for {
			if !stream.Receive() {
				t.Fatalf("Her on %q: %v", text, stream.Err())
			}
			m := stream.Msg().GetNotification()
			if m == nil || m.Method != "session/event" {
				continue
			}
			said = said || strings.Contains(string(m.Params), until)
			if said && strings.Contains(string(m.Params), `"task_completed"`) {
				return
			}
		}
	}
	// A sub-agent looks it up; its report wakes Her, who passes it on.
	say("[[mock:relay:old]] look into it", "查到了")
	for n := 1; n <= 15; n++ {
		say(mockSend(fmt.Sprintf("ok %d", n)), fmt.Sprintf("ok %d", n))
	}
	stream.Close()

	// Opened again as the apps open it.
	stream, op := herOpen(t, ctx, c, mac, herSetup("bots/open", map[string]any{"bot_id": bot.ID, "history_limit": 40}))
	defer stream.Close()
	var opened struct {
		SessionID string `json:"session_id"`
		Snapshot  struct {
			Transcript struct {
				Items  []json.RawMessage `json:"items"`
				Before string            `json:"before"`
			} `json:"transcript"`
			Agents []struct {
				AgentID    string `json:"agent_id"`
				Status     string `json:"status"`
				Transcript struct {
					Items  []json.RawMessage `json:"items"`
					Before string            `json:"before"`
				} `json:"transcript"`
			} `json:"agents"`
		} `json:"snapshot"`
	}
	if err := json.Unmarshal(op.Responses[0].Result, &opened); err != nil {
		t.Fatal(err)
	}
	snap := opened.Snapshot
	if len(snap.Transcript.Items) != 40 || snap.Transcript.Before == "" {
		t.Fatalf("the conversation's last 40 items, more before them: %d, before %q", len(snap.Transcript.Items), snap.Transcript.Before)
	}
	if len(snap.Agents) != 1 || snap.Agents[0].Status == "running" {
		t.Fatalf("the one sub-agent, done: %+v", snap.Agents)
	}
	agent := snap.Agents[0]
	if len(agent.Transcript.Items) != 0 || !strings.HasPrefix(agent.Transcript.Before, agent.AgentID+"/i") {
		t.Fatalf("launched long before the last items: none of its history, its cursor: %d items, before %q", len(agent.Transcript.Items), agent.Transcript.Before)
	}

	// Read on from its cursor, on the connection the snapshot came on.
	res, err := c.HerCall(ctx, &localv1.HerCallRequest{MachineId: mac, Call: &herv1.CallRequest{ConnectionId: op.ConnectionId,
		Request: herSetup("session/history", map[string]string{"session_id": opened.SessionID, "before": agent.Transcript.Before})}})
	if err != nil || res.Response.Error != nil {
		t.Fatalf("session/history for the sub-agent: %v %v", res, err)
	}
	var page struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(res.Response.Result, &page); err != nil || len(page.Items) == 0 {
		t.Fatalf("its own history: %s %v", res.Response.Result, err)
	}
}
