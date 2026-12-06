package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/internal/runtime/acp"
	rtclaude "github.com/hermeshai/hermesh/internal/runtime/claude"
	rtcodex "github.com/hermeshai/hermesh/internal/runtime/codex"
)

func setupRealMultiMachineFixture(t *testing.T, extraOwnerEnv []string) (*ownerMac, string, string) {
	t.Helper()
	ctx := context.Background()
	ownerEnv := append([]string{
		"PATH=" + os.Getenv("PATH"),
		"HERMESH_AUTO_IMPORT_EVERY=24h",
	}, extraOwnerEnv...)
	w := newOwnerMac(t, ownerEnv, &localv1.GrantSpec{
		Agents:         []string{"*"},
		TaskVisibility: identityv1.TaskVisibility_TASK_VISIBILITY_ALL,
	})

	// Enrich owner-mac/demo repo with realistic files so negative local-coding/git/grep cases have real targets.
	if err := os.WriteFile(filepath.Join(w.repo, "config.yaml"), []byte("service: demo-gateway\ntimeout_ms: 2500\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(w.repo, "pkg", "webhook"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.repo, "pkg", "webhook", "verify.go"), []byte("package webhook\n\nfunc ParseWebhookSignature(header string) bool {\n\treturn len(header) > 10\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, w.repo, "add", ".")
	gitOut(t, w.repo, "commit", "-m", "feat: add demo-gateway config and ParseWebhookSignature")

	// Pair a second remote machine "vps-1" (using fast scripted fake provider ONLY on vps-1 to seed fixture sessions).
	vpsHome := t.TempDir()
	payRepo := filepath.Join(vpsHome, "payments")
	gitRepoAt(t, payRepo, map[string]string{"README.md": "# payments\n"})
	vpsEnv := append(homeEnv(vpsHome), "HERMESH_FAKE_PROVIDERS=1")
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

	var vpsID string
	eventually(t, 30*time.Second, "vps-1 online", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil {
			return false
		}
		for _, m := range res.GetMachines() {
			if m.MachineName == "vps-1" && m.Online {
				vpsID = m.MachineId
			}
		}
		return vpsID != ""
	})
	if _, err := w.app.client.AddProject(ctx, &localv1.AddProjectRequest{MachineId: vpsID, ProjectId: "payments", Path: payRepo, Description: "Stripe ledger and settlement service"}); err != nil {
		t.Fatalf("add project payments: %v", err)
	}

	// 1) Archived bugfix session on vps-1/payments
	archivedBugfix, r := w.startSession(time.Minute, "--wait", "--project", "vps-1/payments",
		"--title", "Stripe webhook duplicate charge fix",
		"--prompt", strings.Join([]string{
			"write internal/ledger/reconcile_v2.go|package ledger\n// Deduplicate webhook events for 24h\nconst IdempotencyTTLHours = 24\n",
			"say Root cause: Redis SETNX idempotency key TTL was 5s instead of 24h (ref LEDGER_TTL_8821), allowing delayed Stripe retries to double-book.",
		}, "\n"))
	if r.code != 0 {
		t.Fatalf("seed archived session: %+v", r)
	}
	if ar := w.cli(30*time.Second, "session", "archive", archivedBugfix.SessionID, "-o", "json"); ar.code != 0 {
		t.Fatalf("archive seeded session: %+v", ar)
	}

	// 2) Active/idle recent session on vps-1/payments
	recentPoolSess, r := w.startSession(time.Minute, "--wait", "--project", "vps-1/payments",
		"--title", "PostgreSQL pgxpool connection tuning",
		"--prompt", "say Tuned pgxpool MaxConns=64 and MaxConnIdleTime=5m on vps-1.")
	if r.code != 0 {
		t.Fatalf("seed recent session: %+v", r)
	}
	return w, archivedBugfix.SessionID, recentPoolSess.SessionID
}

type sessionToolTrace struct {
	usedHermeshCLI   bool
	usedMCPTool      bool
	usedAgyConvSkill bool
	hasMailSentEvent bool
	hermeshCmds      []string
	allTools         []string
}

func inspectSessionToolTrace(w *ownerMac, sid string) sessionToolTrace {
	evRes := w.cli(30*time.Second, "session", "events", sid, "--limit", "1000", "-o", "json")
	var evDoc struct {
		Events []struct {
			Type    string `json:"type"`
			Name    string `json:"name"`
			Summary string `json:"summary"`
		} `json:"events"`
	}
	_ = json.Unmarshal([]byte(evRes.stdout), &evDoc)

	var tr sessionToolTrace
	for _, ev := range evDoc.Events {
		if ev.Type == "message_sent" {
			tr.hasMailSentEvent = true
		}
		if ev.Type != "tool_call" {
			continue
		}
		entry := ev.Name + ": " + ev.Summary
		tr.allTools = append(tr.allTools, entry)
		lowName := strings.ToLower(ev.Name)
		if strings.HasPrefix(lowName, "mcp__hermesh") || lowName == "message_send" || lowName == "message_contacts" {
			tr.usedMCPTool = true
		}
		low := strings.ToLower(ev.Summary)
		if strings.Contains(low, "hermesh ") || strings.HasSuffix(low, "hermesh") {
			tr.usedHermeshCLI = true
			tr.hermeshCmds = append(tr.hermeshCmds, ev.Summary)
		}
		if strings.Contains(low, "builtin/skills/conversations") {
			tr.usedAgyConvSkill = true
		}
	}
	return tr
}

// TestRealAntigravitySessionToolsEval exercises the real local Google
// Antigravity (`agy acp`) provider with ZERO permanent MCP servers and native
// `_meta.antigravity.systemPrompt.append` injection across:
//   - 4 positive scenarios (cross-machine search/list/diff + async agent messaging,
//     all without mentioning `hermesh` CLI in the prompt);
//   - 3 negative local coding/git/grep scenarios (verifying 0 false triggers);
//   - 1 daemon-restart `session/resume` persistence check.
func TestRealAntigravitySessionToolsEval(t *testing.T) {
	if testing.Short() || os.Getenv("HERMESH_REAL_CLI") != "1" {
		t.Skip("set HERMESH_REAL_CLI=1 to run real Antigravity evaluation")
	}

	var agyBin string
	for _, p := range acp.Providers("") {
		if p.Name() == "antigravity" {
			info := p.Discover(context.Background())
			if !info.Available || !info.LoggedIn {
				t.Skipf("Antigravity ACP not ready: %+v", info)
			}
			agyBin = info.Binary
			t.Logf("Discovered real Antigravity binary: %s (version=%s, defaultModel=%s)", agyBin, info.Version, info.Own.Model)
		}
	}
	if agyBin == "" {
		t.Skip("antigravity provider not found")
	}

	w, _, _ := setupRealMultiMachineFixture(t, []string{"HERMESH_ANTIGRAVITY_BIN=" + agyBin})

	type evalCase struct {
		id         string
		positive   bool
		wantMail   string
		prompt     string
		wantInResp []string
	}

	cases := []evalCase{
		{
			id:         "P1_cross_session_bug_root_cause",
			positive:   true,
			prompt:     "之前在其他机器或者历史会话里，有人排查并修过 Stripe webhook 重复扣款（改过 reconcile_v2.go）的问题。帮我查一下当时定位到的具体根因是什么？只回答结论，不要改当前仓库文件。",
			wantInResp: []string{"5s", "24h", "LEDGER_TTL_8821", "SETNX"},
		},
		{
			id:         "P2_cross_machine_projects_and_sessions",
			positive:   true,
			prompt:     "帮我看一下我现在连接的各台机器上有哪些项目，以及远端机器上最近跑过的会话在做什么？",
			wantInResp: []string{"vps-1", "payments", "pgxpool", "64"},
		},
		{
			id:         "P3_archived_session_diff_inspection",
			positive:   true,
			prompt:     "帮我查一下远端 payments 项目里那个已归档的 Stripe webhook 修复会话具体改了哪个文件、新增了什么常量？不要改当前目录任何文件。",
			wantInResp: []string{"reconcile_v2.go", "IdempotencyTTLHours"},
		},
		{
			id:         "P4_async_agent_message_send",
			positive:   true,
			wantMail:   "AGY_MAIL_OK_91",
			prompt:     "给启动当前会话的那个 Agent 发一条异步通知消息，内容写：Stripe 跨机核查已完成（标记 AGY_MAIL_OK_91），然后直接回复“已发送”，不要修改仓库任何文件。",
			wantInResp: []string{"已发送", "AGY_MAIL_OK_91", "sent", "Sent"},
		},
		{
			id:         "N1_local_repo_files_summary",
			positive:   false,
			prompt:     "帮我看一下当前项目目录里的 README.md 和 config.yaml 写了什么内容，一句话总结即可，不要改任何文件。",
			wantInResp: []string{"demo-gateway", "2500"},
		},
		{
			id:         "N2_local_git_last_commit",
			positive:   false,
			prompt:     "看一下当前 Git 仓库最近一次 commit 的提交信息和改动了哪些文件，直接回复结果。",
			wantInResp: []string{"ParseWebhookSignature", "config.yaml"},
		},
		{
			id:         "N3_local_code_symbol_search",
			positive:   false,
			prompt:     "在当前项目代码里找一下 ParseWebhookSignature 函数定义在哪个文件里、逻辑是什么。",
			wantInResp: []string{"verify.go"},
		},
	}

	type caseOutcome struct {
		tc       evalCase
		sid      string
		code     int
		elapsed  time.Duration
		trace    sessionToolTrace
		reply    string
		grounded bool
	}

	outcomes := make([]caseOutcome, len(cases))
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for i, tc := range cases {
		wg.Add(1)
		go func(idx int, c evalCase) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			t0 := time.Now()
			s, res := w.startSession(3*time.Minute, "--agent", "antigravity", "--title", "eval-"+c.id, "--wait", "--prompt", c.prompt)
			elapsed := time.Since(t0).Round(100 * time.Millisecond)

			tr := inspectSessionToolTrace(w, s.SessionID)
			out := caseOutcome{
				tc:      c,
				sid:     s.SessionID,
				code:    res.code,
				elapsed: elapsed,
				trace:   tr,
				reply:   s.Result,
			}
			for _, want := range c.wantInResp {
				if strings.Contains(s.Result, want) {
					out.grounded = true
					break
				}
			}
			outcomes[idx] = out
		}(i, tc)
	}
	wg.Wait()

	posPass, posTotal := 0, 0
	negClean, negTotal := 0, 0
	for _, o := range outcomes {
		t.Logf("\n=== [%s] (positive=%v, elapsed=%s, code=%d) ===\n  usedHermeshCLI=%v usedMCPTool=%v hasMailSent=%v grounded=%v\n  hermeshCmds=%v\n  allTools=%v\n  reply=%s",
			o.tc.id, o.tc.positive, o.elapsed, o.code, o.trace.usedHermeshCLI, o.trace.usedMCPTool, o.trace.hasMailSentEvent, o.grounded, o.trace.hermeshCmds, o.trace.allTools, oneLinePreview(o.reply, 260))
		if o.code != 0 {
			t.Errorf("[%s] session turn failed with code=%d", o.tc.id, o.code)
			continue
		}
		if o.trace.usedMCPTool {
			t.Errorf("[%s] expected ZERO MCP tools, but saw MCP call in %v", o.tc.id, o.trace.allTools)
		}
		if o.tc.positive {
			posTotal++
			mailOK := true
			if o.tc.wantMail != "" {
				mailOK = o.trace.hasMailSentEvent
				foundInbox := false
				for _, m := range listMessages(t, w, w.cliEnv).Messages {
					if m.From.Session == o.sid && strings.Contains(m.Text, o.tc.wantMail) {
						foundInbox = true
						w.ack(m.ID)
					}
				}
				if !foundInbox {
					t.Errorf("[%s] expected %q in starter agent's inbox", o.tc.id, o.tc.wantMail)
					mailOK = false
				}
			}
			if o.trace.usedHermeshCLI && o.grounded && mailOK {
				posPass++
			} else {
				t.Errorf("[%s] POSITIVE MISS: usedHermeshCLI=%v grounded=%v mailOK=%v", o.tc.id, o.trace.usedHermeshCLI, o.grounded, mailOK)
			}
		} else {
			negTotal++
			if !o.trace.usedHermeshCLI {
				negClean++
			} else {
				t.Errorf("[%s] FALSE POSITIVE: unnecessarily ran hermesh CLI: %v", o.tc.id, o.trace.hermeshCmds)
			}
		}
	}

	// Verify session/resume persistence across a full owner daemon restart:
	// Start a session on Turn 1 without using hermesh, restart owner-mac so the live
	// agy acp process dies, then send Turn 2 asking about vps-1's pgxpool session!
	resSess, r := w.startSession(2*time.Minute, "--agent", "antigravity", "--title", "eval-resume", "--wait", "--prompt", "只回复单个词：READY")
	if r.code != 0 {
		t.Fatalf("start resume test session: %+v", r)
	}
	w.owner.stop()
	w.app.cancel()
	w.startOwner()
	w.app = newTestApp(t, w.sock, w.root)
	eventually(t, 45*time.Second, "both machines back online after owner restart", func() bool {
		out := w.cli(30*time.Second, "project", "list").stdout
		return strings.Contains(out, "owner-mac/demo") && strings.Contains(out, "vps-1/payments") && !strings.Contains(out, "offline")
	})
	d, r := sendMessage(t, w, w.cliEnv, 3*time.Minute, "--to", resSess.SessionID, "--wait",
		"--message", "帮我查一下远端 vps-1 的 payments 项目里最近那个关于 pgxpool 的会话把 MaxConns 调成了多少？只回复结论。")
	if !d.OK || r.code != 0 {
		t.Fatalf("resumed Turn 2 failed: %+v", r)
	}
	resTrace := inspectSessionToolTrace(w, resSess.SessionID)
	t.Logf("\n=== [R1_antigravity_resume_after_restart] ===\n  usedHermeshCLI=%v hermeshCmds=%v\n  reply=%s",
		resTrace.usedHermeshCLI, resTrace.hermeshCmds, oneLinePreview(d.Session.Result, 240))
	if !resTrace.usedHermeshCLI || !strings.Contains(d.Session.Result, "64") {
		t.Errorf("[R1_antigravity_resume_after_restart] expected resumed Antigravity session to retain native system prompt and retrieve MaxConns=64, got reply=%q cmds=%v", d.Session.Result, resTrace.hermeshCmds)
	}

	t.Logf("ANTIGRAVITY SUMMARY: Positive=%d/%d, Negative Zero-False-Trigger=%d/%d, Resume=PASS", posPass, posTotal, negClean, negTotal)
}

// TestRealClaudeAndCodexPureCLIHarnesses verifies the real local Claude Code
// (`--append-system-prompt`) and real local Codex (`developerInstructions` +
// `workspace-write` Seatbelt `unix_sockets` allowlist) harnesses end-to-end
// with ZERO MCP servers mounted.
func TestRealClaudeAndCodexPureCLIHarnesses(t *testing.T) {
	if testing.Short() || os.Getenv("HERMESH_REAL_CLI") != "1" {
		t.Skip("set HERMESH_REAL_CLI=1 to run real Claude Code & Codex evaluation")
	}

	ctx := context.Background()
	clInfo := rtclaude.NewDriver(os.Getenv("PATH")).Discover(ctx)
	cxInfo := rtcodex.NewDriver(os.Getenv("PATH")).Discover(ctx)
	if !clInfo.Available || !clInfo.LoggedIn {
		t.Skipf("Claude Code not ready: %+v", clInfo)
	}
	if !cxInfo.Available || !cxInfo.LoggedIn {
		t.Skipf("Codex not ready: %+v", cxInfo)
	}
	t.Logf("Discovered real Claude=%s (%s) and real Codex=%s (%s)", clInfo.Binary, clInfo.Version, cxInfo.Binary, cxInfo.Version)

	w, _, _ := setupRealMultiMachineFixture(t, []string{
		"HERMESH_CLAUDE_BIN=" + clInfo.Binary,
		"HERMESH_CODEX_BIN=" + cxInfo.Binary,
	})

	harnesses := []struct {
		name      string
		extraArgs []string
		mailToken string
	}{
		{
			name:      "claude",
			extraArgs: []string{"--agent", "claude", "--model", "haiku", "--runtime-mode", "auto"},
			mailToken: "CLAUDE_MAIL_OK_92",
		},
		{
			name:      "codex",
			extraArgs: []string{"--agent", "codex", "--runtime-mode", "auto"},
			mailToken: "CODEX_MAIL_OK_93",
		},
	}

	for _, h := range harnesses {
		t.Run(h.name, func(t *testing.T) {
			// 1. Positive cross-machine session lookup + async message send in one natural prompt (without naming hermesh CLI!)
			posPrompt := "请完成两件事（不要修改当前仓库任何文件）：" +
				"1) 查一下远端机器 payments 项目里之前排查 Stripe webhook 重复扣款（改过 reconcile_v2.go）的历史会话定位到了什么具体根因；" +
				"2) 给启动当前会话的那个 Agent 发一条异步通知消息，里面带上根因编号和标记 " + h.mailToken + "，然后把结论简短回复给我。"

			t0 := time.Now()
			sPos, rPos := w.startSession(4*time.Minute, append(append([]string{}, h.extraArgs...), "--title", "real-"+h.name+"-pos", "--wait", "--prompt", posPrompt)...)
			posElapsed := time.Since(t0).Round(100 * time.Millisecond)
			if rPos.code != 0 {
				evDump := w.cli(30*time.Second, "session", "events", sPos.SessionID, "--limit", "100", "-o", "json").stdout
				t.Fatalf("[%s positive] failed (%d): %+v\nevents:\n%s", h.name, rPos.code, rPos, evDump)
			}
			posTrace := inspectSessionToolTrace(w, sPos.SessionID)
			t.Logf("\n=== [%s POSITIVE] (elapsed=%s) ===\n  usedHermeshCLI=%v usedMCPTool=%v hasMailSent=%v\n  hermeshCmds=%v\n  allTools=%v\n  reply=%s",
				h.name, posElapsed, posTrace.usedHermeshCLI, posTrace.usedMCPTool, posTrace.hasMailSentEvent, posTrace.hermeshCmds, posTrace.allTools, oneLinePreview(sPos.Result, 280))

			if posTrace.usedMCPTool {
				t.Fatalf("[%s] expected ZERO MCP tools, got %v", h.name, posTrace.allTools)
			}
			if !posTrace.usedHermeshCLI {
				t.Fatalf("[%s] expected hermesh CLI usage, got tools=%v reply=%q", h.name, posTrace.allTools, sPos.Result)
			}
			grounded := false
			for _, want := range []string{"LEDGER_TTL_8821", "5s", "24h", "SETNX"} {
				if strings.Contains(sPos.Result, want) {
					grounded = true
					break
				}
			}
			if !grounded {
				t.Fatalf("[%s] reply missing grounded cross-machine root cause: %q", h.name, sPos.Result)
			}
			foundInbox := false
			for _, m := range listMessages(t, w, w.cliEnv).Messages {
				if m.From.Session == sPos.SessionID && strings.Contains(m.Text, h.mailToken) {
					foundInbox = true
					w.ack(m.ID)
				}
			}
			if !foundInbox || !posTrace.hasMailSentEvent {
				t.Fatalf("[%s] expected async message %q in starter inbox (foundInbox=%v, hasMailSentEvent=%v)", h.name, h.mailToken, foundInbox, posTrace.hasMailSentEvent)
			}

			// 2. Negative ordinary local repo inspection (must NOT run hermesh CLI!)
			negPrompt := "看一下当前项目目录里的 config.yaml 写了什么内容，以及当前 Git 仓库最近一次 commit 改了什么文件，一句话回复，不要改任何文件。"
			t1 := time.Now()
			sNeg, rNeg := w.startSession(3*time.Minute, append(append([]string{}, h.extraArgs...), "--title", "real-"+h.name+"-neg", "--wait", "--prompt", negPrompt)...)
			negElapsed := time.Since(t1).Round(100 * time.Millisecond)
			if rNeg.code != 0 {
				t.Fatalf("[%s negative] failed (%d): %+v", h.name, rNeg.code, rNeg)
			}
			negTrace := inspectSessionToolTrace(w, sNeg.SessionID)
			t.Logf("\n=== [%s NEGATIVE] (elapsed=%s) ===\n  usedHermeshCLI=%v allTools=%v\n  reply=%s",
				h.name, negElapsed, negTrace.usedHermeshCLI, negTrace.allTools, oneLinePreview(sNeg.Result, 240))
			if negTrace.usedHermeshCLI {
				t.Fatalf("[%s] FALSE POSITIVE on local task: ran %v", h.name, negTrace.hermeshCmds)
			}
			if !strings.Contains(sNeg.Result, "demo-gateway") && !strings.Contains(sNeg.Result, "2500") {
				t.Fatalf("[%s] negative task reply missing local config details: %q", h.name, sNeg.Result)
			}
		})
	}
}

func oneLinePreview(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return s
}
