package e2e

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// TestCodexMCPToolApproval (issue #90): Codex 0.173 asks before it runs a
// tool of Hermesh's MCP server, as an MCP elicitation. The owner sees it as
// the tool's approval; approved, the tool runs, and declined, Codex hears
// the owner's refusal, not a failure.
func TestCodexMCPToolApproval(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	w := newOwnerMac(t, []string{"HERMESH_CODEX_BIN=" + filepath.Join(binaries(t), "fakecodex"+exe), "FAKE_CODEX_MCP_APPROVAL=1"},
		&localv1.GrantSpec{Agents: []string{"codex"}})
	ctx := context.Background()
	for _, c := range []struct {
		decision sessionv1.ApprovalDecision
		result   string
		failed   bool
	}{
		{sessionv1.ApprovalDecision_APPROVAL_DECISION_ACCEPT_ONCE, "message_send: sent", false},
		{sessionv1.ApprovalDecision_APPROVAL_DECISION_DECLINE, "message_send: the user rejected it", true},
	} {
		s, r := w.startSession(2*time.Minute, "--agent", "codex", "--runtime-mode", "supervised", "--prompt", "tell codex hello")
		if s.SessionID == "" {
			t.Fatalf("start: %+v", r)
		}
		var req *sessionv1.RuntimeRequest
		eventually(t, time.Minute, "the tool's approval", func() bool {
			g, err := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: s.SessionID})
			if err != nil {
				return false
			}
			for _, rq := range g.Projection.Requests {
				if rq.RequestId == g.Projection.Session.PendingRequestId {
					req = rq
				}
			}
			return req != nil
		})
		if a := req.GetApproval(); req.Kind != sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_TOOL_APPROVAL ||
			a.ToolName != "mcp__hermesh__message_send" || a.DiffPreview == "" {
			t.Fatalf("request: %+v", req)
		}
		if _, err := w.app.sessions.RespondRuntimeRequest(ctx, &sessionv1.RespondRuntimeRequestRequest{
			SessionId: s.SessionID, RequestId: req.RequestId, Decision: c.decision,
		}); err != nil {
			t.Fatal(err)
		}
		eventually(t, time.Minute, "the turn ends with "+c.result, func() bool {
			g := w.get(s.SessionID)
			return g.Status == "idle" && g.Result == c.result
		})
		g, err := w.app.sessions.GetSession(ctx, &sessionv1.GetSessionRequest{SessionId: s.SessionID})
		if err != nil {
			t.Fatal(err)
		}
		var tool *sessionv1.TurnItem
		for _, it := range g.Projection.Items {
			if it.ToolName == "mcp__hermesh__message_send" {
				tool = it
			}
		}
		if tool == nil || (tool.ExitCode != 0) != c.failed {
			t.Fatalf("the tool call: %+v", tool)
		}
	}
}
