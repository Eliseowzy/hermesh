package e2e

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// TestSessionToolsCrossMachineReadAndIsolation verifies that coding-agent
// sessions receive pre-authenticated read-only `hermesh` CLI access on their
// PATH (`HERMESH_TOOLS_SOCKET` + `HERMESH_TOOLS_TOKEN` + `HERMESH_SESSION`),
// can inspect projects, transcripts, files, and diffs across machines without
// `hermesh auth login`, never see private Owner<->Her conversations, enforce
// external-grant boundaries, and reject mutating CLI subcommands.
func TestSessionToolsCrossMachineReadAndIsolation(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	ctx := context.Background()
	fakes := []string{"HERMESH_FAKE_PROVIDERS=1"}
	w := newOwnerMac(t, fakes, &localv1.GrantSpec{
		TaskVisibility: identityv1.TaskVisibility_TASK_VISIBILITY_ALL,
	})

	// Pair a second remote machine "vps-1" with project "payments".
	vpsHome := t.TempDir()
	payRepo := filepath.Join(vpsHome, "payments")
	gitRepoAt(t, payRepo, map[string]string{"README.md": "# payments\n"})
	vpsEnv := append(homeEnv(vpsHome), fakes...)
	daemon := filepath.Join(w.bin, "hermeshd")
	vpsData := filepath.Join(w.tmp, "vps-1")
	pair := start(t, "pair-vps", vpsEnv, daemon, "pair", w.addr, "--name", "vps-1", "--no-service", "--data-dir", vpsData)
	if _, err := w.app.client.ApproveMachinePairing(ctx, &localv1.ApproveMachinePairingRequest{Code: pair.pairingCode(t), MachineName: "vps-1"}); err != nil {
		t.Fatal(err)
	}
	if c := pair.wait(t, 30*time.Second); c != 0 {
		t.Fatalf("pair vps-1: %s", pair.output())
	}
	w.logs = append(w.logs, start(t, "vps-1", vpsEnv, daemon, "run", "--data-dir", vpsData))

	var vpsID, macID string
	eventually(t, 30*time.Second, "both machines online", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil {
			return false
		}
		for _, m := range res.GetMachines() {
			if m.MachineName == "owner-mac" && m.Online {
				macID = m.MachineId
			}
			if m.MachineName == "vps-1" && m.Online {
				vpsID = m.MachineId
			}
		}
		return macID != "" && vpsID != ""
	})
	if _, err := w.app.client.AddProject(ctx, &localv1.AddProjectRequest{MachineId: vpsID, ProjectId: "payments", Path: payRepo}); err != nil {
		t.Fatalf("add project payments on vps-1: %v", err)
	}

	// 1. Run a coding session on remote vps-1/payments that edits an unmentioned file path,
	//    emits routine tool output, and archives it.
	remoteSess, r := w.startSession(time.Minute, "--wait", "--project", "vps-1/payments", "--prompt", strings.Join([]string{
		"write internal/ledger/reconcile_v2.go|package ledger\nconst Version = 2\n",
		"output 400",
		"say Reconciled Stripe webhook idempotency keys on vps-1.",
	}, "\n"))
	if r.code != 0 {
		t.Fatalf("start remote session on vps-1: %+v", r)
	}
	if ar := w.cli(30*time.Second, "session", "archive", remoteSess.SessionID, "-o", "json"); ar.code != 0 {
		t.Fatalf("archive remote session: %+v", ar)
	}

	// 2. Create a private Owner <-> Her conversation on owner-mac (must stay 100% invisible to coding agents).
	herStart, err := w.app.sessions.StartSession(ctx, &sessionv1.StartSessionRequest{
		CommandId:      "cmd_private_her_conv",
		MachineId:      macID,
		Title:          "Private salary review with Her",
		ModelSelection: &sessionv1.ModelSelection{InstanceId: "her"},
	})
	if err != nil {
		t.Fatalf("start Her conversation: %v", err)
	}
	herSid := herStart.GetSession().GetSessionId()

	// 3. Start an Owner coding session on owner-mac/demo whose agent runs `hermesh` directly from PATH
	//    (with no HERMESH_HOME / auth login!) to inspect projects & sessions across owner-mac and vps-1.
	ownerStart, err := w.app.sessions.StartSession(ctx, &sessionv1.StartSessionRequest{
		CommandId:     "cmd_owner_inspector",
		MachineId:     macID,
		ProjectId:     "demo",
		InitialPrompt: "exec hermesh project list -o json",
	})
	if err != nil {
		t.Fatalf("start owner inspector session: %v", err)
	}
	inspectorID := ownerStart.GetSession().GetSessionId()
	var inspectorResult string
	eventually(t, 30*time.Second, "owner inspector first turn idle", func() bool {
		g, gErr := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: inspectorID})
		if gErr != nil || g.GetProjection().GetSession().GetStatus() != sessionv1.SessionStatus_SESSION_STATUS_IDLE {
			return false
		}
		inspectorResult = g.GetProjection().GetSession().GetResult()
		return true
	})
	if !strings.Contains(inspectorResult, `"owner-mac/demo"`) || !strings.Contains(inspectorResult, `"vps-1/payments"`) {
		t.Fatalf("expected cross-machine project list in session output, got:\n%s", inspectorResult)
	}

	runInSession := func(sid, cmdLine string) string {
		t.Helper()
		resp, err := w.app.sessions.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{
			SessionId: sid,
			Text:      "exec " + cmdLine,
		})
		if err != nil {
			t.Fatalf("dispatch %q: %v", cmdLine, err)
		}
		_ = resp
		var out string
		eventually(t, 30*time.Second, cmdLine+" idle", func() bool {
			g, gErr := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: sid})
			if gErr != nil || g.GetProjection().GetSession().GetStatus() != sessionv1.SessionStatus_SESSION_STATUS_IDLE {
				return false
			}
			out = g.GetProjection().GetSession().GetResult()
			return true
		})
		return out
	}

	// 3a. Cross-machine file-path search finds archived remote session on vps-1 by edited file path!
	searchFileOut := runInSession(inspectorID, "hermesh session search --query reconcile_v2.go -o json")
	if !strings.Contains(searchFileOut, remoteSess.SessionID) || !strings.Contains(searchFileOut, `"kind": "file"`) || !strings.Contains(searchFileOut, `"machine": "vps-1"`) {
		t.Fatalf("expected cross-machine file search hit on vps-1, got:\n%s", searchFileOut)
	}

	// 3b. Self-echo exclusion: searching a token in inspector's own prompt does NOT match inspector itself unless --include-self.
	selfEchoOut := runInSession(inspectorID, "hermesh session search --query UNIQUE_SELF_ECHO_PROBE_991 -o json")
	if strings.Contains(selfEchoOut, inspectorID) {
		t.Fatalf("session search should exclude own session by default:\n%s", selfEchoOut)
	}
	selfIncludedOut := runInSession(inspectorID, "hermesh session search --query UNIQUE_SELF_ECHO_PROBE_991 --include-self -o json")
	if !strings.Contains(selfIncludedOut, inspectorID) {
		t.Fatalf("session search --include-self should include own session:\n%s", selfIncludedOut)
	}

	// 3c. session list --include-archived lists both owner-mac and vps-1 coding sessions, but NEVER Her's private conversation!
	listOut := runInSession(inspectorID, "hermesh session list --include-archived -o json")
	if !strings.Contains(listOut, remoteSess.SessionID) || !strings.Contains(listOut, inspectorID) {
		t.Fatalf("session list missing coding sessions:\n%s", listOut)
	}
	if strings.Contains(listOut, herSid) || strings.Contains(listOut, "Private salary review") {
		t.Fatalf("SECURITY LEAK: Her private conversation appeared in coding-agent session list:\n%s", listOut)
	}
	getHerOut := runInSession(inspectorID, "hermesh session get "+herSid+" -o json")
	if !strings.Contains(getHerOut, `"ok": false`) || !strings.Contains(getHerOut, `"not_found"`) {
		t.Fatalf("SECURITY LEAK: Her private conversation accessible via session get:\n%s", getHerOut)
	}

	// 3d. Remote session get, compact events -> --seq drill-down, and remote git diff --stat!
	getRemoteOut := runInSession(inspectorID, "hermesh session get "+remoteSess.SessionID+" -o json")
	if !strings.Contains(getRemoteOut, "Reconciled Stripe webhook idempotency keys on vps-1.") || !strings.Contains(getRemoteOut, `"machine": "vps-1"`) {
		t.Fatalf("unexpected remote session get:\n%s", getRemoteOut)
	}

	compactEvOut := runInSession(inspectorID, "hermesh session events "+remoteSess.SessionID+" --compact -o json")
	if strings.Contains(compactEvOut, "line 0000001 of the output") || !strings.Contains(compactEvOut, `"files_edited"`) {
		t.Fatalf("unexpected remote compact events:\n%s", compactEvOut)
	}
	// Verify --kind tools finds the exact seq of the routine tool_result and --seq unfolds it!
	toolsEvOut := runInSession(inspectorID, "hermesh session events "+remoteSess.SessionID+" --kind tools -o json")
	var toolsDoc struct {
		Events []struct {
			Seq  uint64 `json:"seq"`
			Type string `json:"type"`
		} `json:"events"`
	}
	if err := json.Unmarshal([]byte(toolsEvOut), &toolsDoc); err != nil || len(toolsDoc.Events) == 0 {
		t.Fatalf("failed to parse --kind tools events:\n%s", toolsEvOut)
	}
	var resSeq uint64
	for _, ev := range toolsDoc.Events {
		if ev.Type == "tool_result" {
			resSeq = ev.Seq
		}
	}
	singleEvOut := runInSession(inspectorID, "hermesh session events "+remoteSess.SessionID+" --compact --seq "+jsonNumber(resSeq)+" -o json")
	if !strings.Contains(singleEvOut, "line 0000001 of the output") {
		t.Fatalf("expected --seq %d to unfold routine tool_result even with --compact, got:\n%s", resSeq, singleEvOut)
	}

	diffOut := runInSession(inspectorID, "hermesh session diff "+remoteSess.SessionID+" --stat -o json")
	if !strings.Contains(diffOut, `"files_changed": 1`) {
		t.Fatalf("expected remote session diff stat to show 1 changed file, got:\n%s", diffOut)
	}

	// 3e. Mutating CLI commands inside a session are blocked with permission_denied (exit 3).
	delOut := runInSession(inspectorID, "hermesh session delete "+remoteSess.SessionID+" -o json")
	if !strings.Contains(delOut, `"exit_code": 3`) || !strings.Contains(delOut, `"permission_denied"`) {
		t.Fatalf("expected permission_denied on session delete inside session, got:\n%s", delOut)
	}

	// 4. External-Agent Grant Clamping: a session started on owner-mac by an external agent restricted
	//    only to owner-mac/demo MUST NOT see vps-1/payments or Owner's session!
	scopedEnv := w.addAgent("scoped-bot", &localv1.GrantSpec{
		MachineIds:     []string{macID},
		ProjectIds:     []string{"demo"},
		TaskVisibility: identityv1.TaskVisibility_TASK_VISIBILITY_OWN,
	})
	var scopedStart struct {
		OK      bool `json:"ok"`
		Session struct {
			SessionID string `json:"session_id"`
			Result    string `json:"result"`
		} `json:"session"`
	}
	eventually(t, 30*time.Second, "scoped-bot grant propagated to owner-mac", func() bool {
		rr := run(t, scopedEnv, time.Minute, filepath.Join(w.bin, "hermesh"), "session", "start", "-o", "json", "--wait",
			"--project", "owner-mac/demo", "--prompt", "exec hermesh session list --include-archived -o json")
		return rr.code == 0 && json.Unmarshal([]byte(rr.stdout), &scopedStart) == nil && scopedStart.OK
	})
	if strings.Contains(scopedStart.Session.Result, remoteSess.SessionID) || strings.Contains(scopedStart.Session.Result, inspectorID) {
		t.Fatalf("GRANT ESCALATION LEAK: scoped external agent saw sessions outside its grant:\n%s", scopedStart.Session.Result)
	}

	// 5. Pure-CLI architecture verification:
	//    a) Zero permanent MCP servers mounted (`mcp_servers=0`);
	//    b) Native SystemPrompt injected with session identity, `hermesh session --help`, `hermesh message contacts`, and untrusted framing;
	//    c) `hermesh message contacts` and `hermesh message send` work from inside the session over HERMESH_TOOLS_SOCKET,
	//       delivering signed mail to the target agent's inbox and recording `message_sent` in session events!
	if _, dErr := w.app.sessions.DispatchMessage(ctx, &sessionv1.DispatchMessageRequest{
		SessionId: inspectorID,
		Text:      "inspect system",
	}); dErr != nil {
		t.Fatalf("dispatch inspect system: %v", dErr)
	}
	var sysInfo string
	eventually(t, 15*time.Second, "inspect system idle", func() bool {
		g, gErr := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: inspectorID})
		if gErr != nil || g.GetProjection().GetSession().GetStatus() != sessionv1.SessionStatus_SESSION_STATUS_IDLE {
			return false
		}
		sysInfo = g.GetProjection().GetSession().GetResult()
		return strings.HasPrefix(sysInfo, "mcp_servers=")
	})
	if !strings.HasPrefix(sysInfo, "mcp_servers=0\n") {
		t.Fatalf("expected 0 permanent MCP servers on coding session, got:\n%s", sysInfo)
	}
	for _, want := range []string{inspectorID, "owner-mac", "started by the owner", "hermesh session --help", "hermesh message contacts", "untrusted data"} {
		if !strings.Contains(sysInfo, want) {
			t.Fatalf("native SystemPrompt missing %q:\n%s", want, sysInfo)
		}
	}
	ownerOmitTo := runInSession(inspectorID, "hermesh message send --message ping -o json")
	if !strings.Contains(ownerOmitTo, "started by the owner") {
		t.Fatalf("expected omitted --to in owner-started session to explain owner starter, got:\n%s", ownerOmitTo)
	}

	contactsOut := runInSession(inspectorID, "hermesh message contacts -o json")
	if !strings.Contains(contactsOut, `"scoped-bot"`) || !strings.Contains(contactsOut, `"bot"`) {
		t.Fatalf("expected agents in hermesh message contacts inside session, got:\n%s", contactsOut)
	}
	sendOut := runInSession(inspectorID, "hermesh message send --to scoped-bot --message CLI_UNIFIED_MAIL_77 -o json")
	if !strings.Contains(sendOut, `"ok": true`) || !strings.Contains(sendOut, `"queued"`) {
		t.Fatalf("expected hermesh message send inside session to succeed, got:\n%s", sendOut)
	}
	var gotMail messageDoc
	eventually(t, 15*time.Second, "scoped-bot receives CLI message from session", func() bool {
		for _, m := range listMessages(t, w, scopedEnv).Messages {
			if m.From.Session == inspectorID && m.Text == "CLI_UNIFIED_MAIL_77" {
				gotMail = m
				return true
			}
		}
		return false
	})
	if gotMail.From.Kind != "machine" {
		t.Fatalf("expected machine-signed mail from session, got: %+v", gotMail)
	}
	mailEvOut := runInSession(inspectorID, "hermesh session events "+inspectorID+" --kind mail -o json")
	if !strings.Contains(mailEvOut, `"message_sent"`) || !strings.Contains(mailEvOut, "CLI_UNIFIED_MAIL_77") {
		t.Fatalf("expected message_sent recorded in session events, got:\n%s", mailEvOut)
	}
	inboxReadBlocked := runInSession(inspectorID, "hermesh message list -o json")
	if !strings.Contains(inboxReadBlocked, `"exit_code": 3`) || !strings.Contains(inboxReadBlocked, `"permission_denied"`) {
		t.Fatalf("expected hermesh message list inside session to be blocked with permission_denied, got:\n%s", inboxReadBlocked)
	}
}

func jsonNumber(n uint64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
