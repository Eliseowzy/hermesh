package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/session/v1/sessionv1connect"
	"github.com/hermeshai/hermesh/internal/localipc"
)

// A failure kind or status newer than this build (a newer machine's) reads
// "unknown", one of the documented names, never its number.
func TestNamesFromANewerMachine(t *testing.T) {
	if got := failureName(sessionv1.FailureKind_FAILURE_KIND_BASE_REF_UNAVAILABLE); got != "base_ref_unavailable" {
		t.Fatalf("known kind: %q", got)
	}
	if got := failureName(sessionv1.FailureKind(999)); got != "unknown" {
		t.Fatalf("newer kind: %q", got)
	}
	if got := statusName(sessionv1.SessionStatus(999)); got != "unknown" {
		t.Fatalf("newer status: %q", got)
	}
}

func TestSplitMachineProject(t *testing.T) {
	if m, p, err := splitMachineProject("", "studio/nebula-pay"); err != nil || m != "studio" || p != "nebula-pay" {
		t.Fatalf("got (%q, %q, %v)", m, p, err)
	}
	if m, p, err := splitMachineProject("studio", "studio/nebula-pay"); err != nil || m != "studio" || p != "nebula-pay" {
		t.Fatalf("matching machine+project: (%q, %q, %v)", m, p, err)
	}
	if m, p, err := splitMachineProject("studio", "nebula-pay"); err != nil || m != "studio" || p != "nebula-pay" {
		t.Fatalf("separate machine+project: (%q, %q, %v)", m, p, err)
	}
	if _, _, err := splitMachineProject("nas", "studio/nebula-pay"); err == nil {
		t.Fatal("expected conflicting --machine and --project to fail")
	}
	if _, _, err := splitMachineProject("", "/nebula-pay"); err == nil {
		t.Fatal("expected malformed --project to fail")
	}
}

func TestHerToolsExposeSearchAndObservationFlags(t *testing.T) {
	herTools := map[string]Tool{}
	for _, tl := range HerTools() {
		herTools[tl.Name] = tl
	}
	if _, ok := herTools["session_search"]; !ok {
		t.Fatal("HerTools missing session_search")
	}
	for _, tl := range Tools() {
		if tl.Name == "session_search" {
			t.Fatal("MCP gateway Tools() must not expose session_search")
		}
	}
	hasParam := func(tl Tool, name string) bool {
		return slices.ContainsFunc(tl.Params, func(p ToolParam) bool { return p.Name == name })
	}
	if !hasParam(herTools["session_list"], "project") || !hasParam(herTools["session_list"], "include_archived") || !hasParam(herTools["session_list"], "limit") {
		t.Fatalf("session_list params incomplete: %+v", herTools["session_list"].Params)
	}
	if !hasParam(herTools["session_events"], "compact") {
		t.Fatalf("session_events missing compact param: %+v", herTools["session_events"].Params)
	}
}

func TestProjectionEventsCompactVsFull(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 6, 0, 0, 0, time.UTC)
	ts := func(sec int) *timestamppb.Timestamp {
		return timestamppb.New(t0.Add(time.Duration(sec) * time.Second))
	}
	longErr := "FAIL TestLockRenewal: " + strings.Repeat("stacktrace line ", 50)
	finalReply := "Fixed lock renewal race in internal/lock/redis.go and added regression test."

	proj := &sessionv1.SessionProjection{
		Session: &sessionv1.Session{
			SessionId: "s_proj_1",
			Result:    finalReply,
			Progress:  &sessionv1.SessionProgress{TurnCount: 1},
		},
		Runs: []*sessionv1.Run{
			{
				RunId:       "run_1",
				Ordinal:     1,
				Status:      sessionv1.RunStatus_RUN_STATUS_COMPLETED,
				Author:      &sessionv1.Actor{Kind: sessionv1.ActorKind_ACTOR_KIND_OWNER, Id: "owner"},
				StartedAt:   ts(1),
				CompletedAt: ts(20),
				Usage:       &sessionv1.ContextWindowUsage{InputTokens: 1200, OutputTokens: 340},
			},
		},
		Requests: []*sessionv1.RuntimeRequest{
			{
				RequestId:          "req_q1",
				RunId:              "run_1",
				Kind:               sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_USER_INPUT,
				Status:             sessionv1.RuntimeRequestStatus_RUNTIME_REQUEST_STATUS_RESOLVED,
				QuestionResolution: sessionv1.QuestionResolution_QUESTION_RESOLUTION_ANSWERED,
				CreatedAt:          ts(8),
				ResolvedAt:         ts(10),
				ResolvedBy:         &sessionv1.Actor{Kind: sessionv1.ActorKind_ACTOR_KIND_OWNER, Id: "owner"},
				UserInput: &sessionv1.UserInputPayload{
					Questions: []*sessionv1.QuestionItem{
						{
							Id:   "q_ttl",
							Text: "Use watchdog or fixed TTL?",
							Options: []*sessionv1.QuestionOption{
								{Label: "Watchdog"},
								{Label: "Fixed TTL"},
							},
						},
					},
				},
				ResolvedAnswers: map[string]*sessionv1.QuestionAnswer{
					"q_ttl": {SelectedOptions: []string{"Watchdog"}},
				},
			},
		},
		Items: []*sessionv1.TurnItem{
			{
				ItemId:    "it_user",
				RunId:     "run_1",
				Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE,
				Text:      "Fix the Redis lock renewal timeout bug",
				CreatedAt: ts(2),
			},
			{
				ItemId:    "it_cmd_ok",
				RunId:     "run_1",
				Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION,
				ToolName:  "Bash",
				Command:   "rg Renew internal/lock",
				Status:    "completed",
				ExitCode:  0,
				Output:    "ROUTINE_GREP_STDOUT_SHOULD_FOLD",
				CreatedAt: ts(4),
			},
			{
				ItemId:    "it_cmd_fail",
				RunId:     "run_1",
				Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION,
				ToolName:  "Bash",
				Command:   "go test ./internal/lock/...",
				Status:    "failed",
				ExitCode:  1,
				Output:    longErr,
				CreatedAt: ts(6),
			},
			{
				ItemId:    "it_q",
				RunId:     "run_1",
				Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_RUNTIME_REQUEST,
				RequestId: "req_q1",
				CreatedAt: ts(8),
			},
			{
				ItemId:    "it_edit",
				RunId:     "run_1",
				Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_FILE_CHANGE,
				FilePath:  "internal/lock/redis.go",
				CreatedAt: ts(12),
			},
			{
				ItemId:    "it_reply",
				RunId:     "run_1",
				Kind:      sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE,
				Text:      finalReply,
				CreatedAt: ts(16),
			},
		},
	}

	encodeEvents := func(evs []synthEvent) string {
		objs := make([]object, len(evs))
		for i, e := range evs {
			objs[i] = e.obj
		}
		b, err := json.Marshal(objs)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	fullJSON := encodeEvents(projectionEvents(proj, false))
	if !strings.Contains(fullJSON, "ROUTINE_GREP_STDOUT_SHOULD_FOLD") || !strings.Contains(fullJSON, "Write internal/lock/redis.go") {
		t.Fatalf("full events lost routine tool call/output:\n%s", fullJSON)
	}

	compactJSON := encodeEvents(projectionEvents(proj, true))
	if strings.Contains(compactJSON, "ROUTINE_GREP_STDOUT_SHOULD_FOLD") || strings.Contains(compactJSON, "Write internal/lock/redis.go") {
		t.Fatalf("compact events failed to fold routine tool call/edit:\n%s", compactJSON)
	}
	for _, want := range []string{
		"Fix the Redis lock renewal timeout bug",
		"go test ./internal/lock/...",
		"FAIL TestLockRenewal:",
		"Use watchdog or fixed TTL? [Watchdog / Fixed TTL]",
		`"answer":"Watchdog"`,
		finalReply,
		`"tool_calls":3`,
		`"files_edited":["internal/lock/redis.go"]`,
	} {
		if !strings.Contains(compactJSON, want) {
			t.Errorf("compact events missing %q:\n%s", want, compactJSON)
		}
	}
	// Reply text should appear once (in agent_message), not duplicated in turn_completed.result.
	if c := strings.Count(compactJSON, finalReply); c != 1 {
		t.Errorf("expected finalReply once in compact JSON, appeared %d times:\n%s", c, compactJSON)
	}
}

type stubListSessionSvc struct {
	sessionv1connect.UnimplementedSessionServiceHandler
	onList func(*sessionv1.ListSessionsRequest)
}

func (s *stubListSessionSvc) ListSessions(_ context.Context, req *sessionv1.ListSessionsRequest) (*sessionv1.ListSessionsResponse, error) {
	if s.onList != nil {
		s.onList(req)
	}
	return &sessionv1.ListSessionsResponse{}, nil
}

func newLocalSessionSocket(t *testing.T, onList func(*sessionv1.ListSessionsRequest)) string {
	t.Helper()
	base := ""
	if runtime.GOOS != "windows" && len(os.TempDir()) > 60 {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "hmcli-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
	mux := http.NewServeMux()
	p, h := sessionv1connect.NewSessionServiceHandler(&stubListSessionSvc{onList: onList})
	mux.Handle(p, h)
	ln, err := localipc.Listen(sock)
	if err != nil {
		t.Fatalf("localipc listen: %v", err)
	}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = ln.Close()
	})
	return sock
}

func TestSessionListValidationAndProtoEnumSync(t *testing.T) {
	var gotStatus sessionv1.SessionStatus
	var gotIncArch bool
	sock := newLocalSessionSocket(t, func(r *sessionv1.ListSessionsRequest) {
		gotStatus = r.GetStatus()
		gotIncArch = r.GetIncludeArchived()
	})

	// Every non-unspecified SessionStatus in session.proto must round-trip through --status and statusName.
	for val, protoName := range sessionv1.SessionStatus_name {
		st := sessionv1.SessionStatus(val)
		if st == sessionv1.SessionStatus_SESSION_STATUS_UNSPECIFIED {
			continue
		}
		short := strings.ToLower(strings.TrimPrefix(protoName, "SESSION_STATUS_"))
		if got := statusName(st); got != short {
			t.Fatalf("statusName(%v) = %q, want %q", st, got, short)
		}
		var out, errBuf bytes.Buffer
		if code := Main([]string{"-o", "json", "session", "list", "--socket", sock, "--status", " " + strings.ToUpper(short) + " "}, &out, &errBuf); code != exitOK {
			t.Fatalf("--status %q failed: code=%d err=%s", short, code, errBuf.String())
		}
		if gotStatus != st {
			t.Fatalf("--status %q forwarded %v, want %v", short, gotStatus, st)
		}
	}

	var out, errBuf bytes.Buffer
	if code := Main([]string{"-o", "json", "session", "list", "--socket", sock, "--archived", "--status", " ARCHIVED "}, &out, &errBuf); code != exitOK || !gotIncArch || gotStatus != sessionv1.SessionStatus_SESSION_STATUS_ARCHIVED {
		t.Fatalf("--archived --status archived failed: code=%d status=%v incArch=%v", code, gotStatus, gotIncArch)
	}

	for _, bad := range [][]string{
		{"session", "list", "--socket", sock, "--archived", "--status", "running"},
		{"session", "list", "--socket", sock, "--status", "unspecified"},
		{"session", "list", "--socket", sock, "--status", "unknown_state"},
		{"session", "list", "--socket", sock, "--since", "-5m"},
	} {
		out.Reset()
		errBuf.Reset()
		if code := Main(bad, &out, &errBuf); code != exitUsage || out.Len() != 0 {
			t.Fatalf("Main(%v) text = (code=%d, stdout=%q), want (2, empty)", bad, code, out.String())
		}
		out.Reset()
		errBuf.Reset()
		if code := Main(append([]string{"-o", "json"}, bad...), &out, &errBuf); code != exitUsage {
			t.Fatalf("Main(-o json %v) = %d, want 2", bad, code)
		}
		var env struct {
			OK       bool `json:"ok"`
			ExitCode int  `json:"exit_code"`
			Error    *struct {
				Kind string `json:"kind"`
			} `json:"error"`
		}
		if err := json.Unmarshal(out.Bytes(), &env); err != nil || env.OK || env.ExitCode != exitUsage || env.Error == nil || env.Error.Kind != "usage" {
			t.Fatalf("Main(-o json %v) envelope = %s", bad, out.String())
		}
	}
}

type stubFullSessionSvc struct {
	sessionv1connect.UnimplementedSessionServiceHandler
	proj     *sessionv1.SessionProjection
	sessions []*sessionv1.Session
	hits     []*sessionv1.SessionSearchHit
}

func (s *stubFullSessionSvc) GetSession(_ context.Context, _ *sessionv1.GetSessionRequest) (*sessionv1.GetSessionResponse, error) {
	return &sessionv1.GetSessionResponse{Projection: s.proj}, nil
}

func (s *stubFullSessionSvc) ListSessions(_ context.Context, _ *sessionv1.ListSessionsRequest) (*sessionv1.ListSessionsResponse, error) {
	return &sessionv1.ListSessionsResponse{Sessions: s.sessions}, nil
}

func (s *stubFullSessionSvc) SearchSessions(_ context.Context, _ *sessionv1.SearchSessionsRequest) (*sessionv1.SearchSessionsResponse, error) {
	return &sessionv1.SearchSessionsResponse{Hits: s.hits}, nil
}

func newStubFullSocket(t *testing.T, svc *stubFullSessionSvc) string {
	t.Helper()
	base := ""
	if runtime.GOOS != "windows" && len(os.TempDir()) > 60 {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "hmf-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
	mux := http.NewServeMux()
	p, h := sessionv1connect.NewSessionServiceHandler(svc)
	mux.Handle(p, h)
	mux.HandleFunc("POST /contacts", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"name":"bot","address":"c_bot","kind":"cli","takes_messages":"poll"},{"name":"Her","address":"c_her","kind":"her","takes_messages":"her"}]`))
	})
	mux.HandleFunc("POST /send", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			To   string `json:"to"`
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		to := req.To
		if to == "" {
			to = "c_starter"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"message_id": "msg_test_cli_1",
			"to":         to,
			"name":       "bot",
		})
	})
	ln, err := localipc.Listen(sock)
	if err != nil {
		t.Fatalf("localipc listen: %v", err)
	}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = ln.Close()
	})
	return sock
}

func TestEventsStableSeqSingleDrillDownAndFilters(t *testing.T) {
	base := time.Date(2026, 4, 15, 11, 0, 0, 0, time.UTC)
	ts := func(sec int) *timestamppb.Timestamp {
		return timestamppb.New(base.Add(time.Duration(sec) * time.Second))
	}
	hugeReply := strings.Repeat("A", 3500) + "UNTRUNCATED_SINGLE_SEQ_TAIL"
	hugeToolOut := strings.Repeat("B", 8500) + "HUGE_TOOL_STDOUT_TAIL"

	proj := &sessionv1.SessionProjection{
		Session: &sessionv1.Session{
			SessionId: "s_seq_test",
			Status:    sessionv1.SessionStatus_SESSION_STATUS_IDLE,
			Progress:  &sessionv1.SessionProgress{TurnCount: 2},
		},
		Runs: []*sessionv1.Run{
			{RunId: "r1", Ordinal: 1, Status: sessionv1.RunStatus_RUN_STATUS_COMPLETED, StartedAt: ts(1), CompletedAt: ts(10)},
			{RunId: "r2", Ordinal: 2, Status: sessionv1.RunStatus_RUN_STATUS_FAILED, StartedAt: ts(20), CompletedAt: ts(30),
				Failure: &sessionv1.Failure{Kind: sessionv1.FailureKind_FAILURE_KIND_PROVIDER_ERROR, Message: "upstream 502"}},
		},
		Items: []*sessionv1.TurnItem{
			{ItemId: "u1", RunId: "r1", Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE, Text: "inspect logs", CreatedAt: ts(2)},
			{ItemId: "c1", RunId: "r1", Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_COMMAND_EXECUTION, ToolName: "Bash", Command: "cat app.log", Output: hugeToolOut, ExitCode: 0, CreatedAt: ts(4)},
			{ItemId: "m1", RunId: "r1", Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_MESSAGE_RECEIVED, MailName: "helper", Text: "check shard 3", CreatedAt: ts(6)},
			{ItemId: "a1", RunId: "r1", Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE, Text: hugeReply, CreatedAt: ts(8)},
			{ItemId: "u2", RunId: "r2", Kind: sessionv1.TurnItemKind_TURN_ITEM_KIND_USER_MESSAGE, Text: "retry deploy", CreatedAt: ts(21)},
		},
	}
	sock := newStubFullSocket(t, &stubFullSessionSvc{
		proj: proj,
		sessions: []*sessionv1.Session{
			{SessionId: "s_preview", MachineId: "m_1", ProjectId: "demo", Status: sessionv1.SessionStatus_SESSION_STATUS_IDLE, Result: strings.Repeat("결론", 180) + "HIDDEN_IN_LIST"},
		},
		hits: []*sessionv1.SessionSearchHit{
			{Session: &sessionv1.Session{SessionId: "s_self", MachineId: "m_1", ProjectId: "demo"}, Matches: []*sessionv1.SessionSearchMatch{{Turn: 1, Kind: "prompt", Snippet: "self echo"}}},
			{Session: &sessionv1.Session{SessionId: "s_other", MachineId: "m_1", ProjectId: "demo"}, Matches: []*sessionv1.SessionSearchMatch{{Turn: 1, Kind: "file", Snippet: "internal/auth/jwt.go"}}},
		},
	})

	type evDoc struct {
		Events []struct {
			Seq     uint64 `json:"seq"`
			Turn    int    `json:"turn"`
			Type    string `json:"type"`
			Text    string `json:"text"`
			Summary string `json:"summary"`
		} `json:"events"`
		Page struct {
			FirstSeq    uint64 `json:"first_seq"`
			LastSeq     uint64 `json:"last_seq"`
			TotalEvents uint64 `json:"total_events"`
		} `json:"page"`
	}
	runEvents := func(extra ...string) evDoc {
		t.Helper()
		var out, errBuf bytes.Buffer
		args := append([]string{"-o", "json", "session", "events", "s_seq_test", "--socket", sock}, extra...)
		if code := Main(args, &out, &errBuf); code != exitOK {
			t.Fatalf("events %v failed (%d): %s %s", extra, code, out.String(), errBuf.String())
		}
		var d evDoc
		if err := json.Unmarshal(out.Bytes(), &d); err != nil {
			t.Fatalf("unmarshal events: %v\n%s", err, out.String())
		}
		return d
	}

	full := runEvents()
	compact := runEvents("--compact")
	if full.Page.TotalEvents == 0 || compact.Page.TotalEvents != full.Page.TotalEvents {
		t.Fatalf("total_events mismatch: full=%d compact=%d", full.Page.TotalEvents, compact.Page.TotalEvents)
	}
	fullBySeq := map[uint64]string{}
	var toolResSeq, agentMsgSeq uint64
	for _, e := range full.Events {
		fullBySeq[e.Seq] = e.Type
		if e.Type == "tool_result" {
			toolResSeq = e.Seq
			if strings.Contains(e.Summary, "HUGE_TOOL_STDOUT_TAIL") {
				t.Fatalf("page mode should cap >8000-rune tool_result, got len=%d", len(e.Summary))
			}
		}
		if e.Type == "agent_message" {
			agentMsgSeq = e.Seq
		}
	}
	for _, ce := range compact.Events {
		if fullBySeq[ce.Seq] != ce.Type {
			t.Fatalf("compact event seq=%d has type %q, but full seq=%d has type %q", ce.Seq, ce.Type, ce.Seq, fullBySeq[ce.Seq])
		}
		if ce.Seq == agentMsgSeq && strings.Contains(ce.Text, "UNTRUNCATED_SINGLE_SEQ_TAIL") {
			t.Fatalf("compact agent_message should clip at 3000 runes")
		}
	}

	// Single-event --seq unfolds both compact-clipped replies AND folded routine tool outputs!
	singleReply := runEvents("--compact", "--seq", fmt.Sprintf("%d", agentMsgSeq))
	if len(singleReply.Events) != 1 || !strings.Contains(singleReply.Events[0].Text, "UNTRUNCATED_SINGLE_SEQ_TAIL") {
		t.Fatalf("--seq %d failed to unfold full agent_message: %+v", agentMsgSeq, singleReply)
	}
	singleTool := runEvents("--compact", "--seq", fmt.Sprintf("%d", toolResSeq))
	if len(singleTool.Events) != 1 || !strings.Contains(singleTool.Events[0].Summary, "HUGE_TOOL_STDOUT_TAIL") {
		t.Fatalf("--seq %d failed to unfold full tool_result: %+v", toolResSeq, singleTool)
	}

	// --turn and --kind filters
	turn2 := runEvents("--turn", "2")
	for _, e := range turn2.Events {
		if e.Turn != 2 {
			t.Fatalf("--turn 2 leaked turn %d event: %+v", e.Turn, e)
		}
	}
	mailOnly := runEvents("--kind", "mail")
	if len(mailOnly.Events) != 1 || mailOnly.Events[0].Type != "message_received" {
		t.Fatalf("--kind mail = %+v, want 1 message_received", mailOnly.Events)
	}
	errOnly := runEvents("--kind", "errors")
	if len(errOnly.Events) != 1 || errOnly.Events[0].Type != "turn_completed" {
		t.Fatalf("--kind errors = %+v, want failed turn_completed", errOnly.Events)
	}

	// session list previews >300-rune result
	var listOut, errBuf bytes.Buffer
	if code := Main([]string{"-o", "json", "session", "list", "--socket", sock}, &listOut, &errBuf); code != exitOK {
		t.Fatalf("session list: %d %s", code, errBuf.String())
	}
	if strings.Contains(listOut.String(), "HIDDEN_IN_LIST") || !strings.Contains(listOut.String(), "truncated; call session_get for full result") {
		t.Fatalf("session list did not preview result:\n%s", listOut.String())
	}

	// session search excludes HERMESH_SESSION by default, and --include-self keeps it
	t.Setenv("HERMESH_SESSION", "s_self")
	var searchOut bytes.Buffer
	if code := Main([]string{"-o", "json", "session", "search", "--socket", sock, "--query", "jwt"}, &searchOut, &errBuf); code != exitOK {
		t.Fatalf("session search: %d %s", code, errBuf.String())
	}
	if strings.Contains(searchOut.String(), "s_self") || !strings.Contains(searchOut.String(), "s_other") {
		t.Fatalf("session search should exclude HERMESH_SESSION by default:\n%s", searchOut.String())
	}
	searchOut.Reset()
	if code := Main([]string{"-o", "json", "session", "search", "--socket", sock, "--query", "jwt", "--include-self"}, &searchOut, &errBuf); code != exitOK {
		t.Fatalf("session search --include-self: %d %s", code, errBuf.String())
	}
	if !strings.Contains(searchOut.String(), "s_self") {
		t.Fatalf("session search --include-self should include HERMESH_SESSION:\n%s", searchOut.String())
	}

	// session search also accepts positional query terms without --query
	searchOut.Reset()
	if code := Main([]string{"-o", "json", "session", "search", "--socket", sock, "jwt"}, &searchOut, &errBuf); code != exitOK || !strings.Contains(searchOut.String(), "s_other") {
		t.Fatalf("positional session search failed: code=%d out=%s err=%s", code, searchOut.String(), errBuf.String())
	}

	// sessionTools mode exposes progressive cheat sheets, allows session read + message contacts/send,
	// hides non-permitted commands, and rejects mutating/inbox-reading commands with exitDenied (3) permission_denied.
	t.Setenv("HERMESH_TOOLS_SOCKET", sock)
	t.Setenv("HERMESH_TOOLS_TOKEN", "tok_test")
	var helpOut, helpErr bytes.Buffer
	if code := Main([]string{"--help"}, &helpOut, &helpErr); code != exitOK {
		t.Fatalf("root --help in tools mode: %d %s", code, helpErr.String())
	}
	if !strings.Contains(helpOut.String(), "hermesh session events <session_id> --compact") || !strings.Contains(helpOut.String(), "hermesh message contacts") || strings.Contains(helpOut.String(), "  auth ") {
		t.Fatalf("root --help in tools mode missing cheat sheet or leaked auth:\n%s", helpOut.String())
	}
	helpOut.Reset()
	if code := Main([]string{"session", "--help"}, &helpOut, &helpErr); code != exitOK {
		t.Fatalf("session --help in tools mode: %d %s", code, helpErr.String())
	}
	if strings.Contains(helpOut.String(), "delete") || strings.Contains(helpOut.String(), "checkpoints") || !strings.Contains(helpOut.String(), "search") || !strings.Contains(helpOut.String(), "--compact") {
		t.Fatalf("session --help in tools mode should hide blocked commands and show workflow:\n%s", helpOut.String())
	}
	helpOut.Reset()
	if code := Main([]string{"message", "--help"}, &helpOut, &helpErr); code != exitOK {
		t.Fatalf("message --help in tools mode: %d %s", code, helpErr.String())
	}
	if strings.Contains(helpOut.String(), "  list ") || strings.Contains(helpOut.String(), "  ack ") || !strings.Contains(helpOut.String(), "contacts") || !strings.Contains(helpOut.String(), "send") {
		t.Fatalf("message --help in tools mode should only expose contacts and send:\n%s", helpOut.String())
	}

	// Allowed messaging commands in session-tools mode (filtering out Takes=="her" in contacts, allowing omitted --to for external starter agent, and silently passing non-install message hook)
	var contactsOut, sendOut, hookOut bytes.Buffer
	if code := Main([]string{"-o", "json", "message", "contacts"}, &contactsOut, &helpErr); code != exitOK {
		t.Fatalf("message contacts in tools mode: %d %s", code, helpErr.String())
	}
	if !strings.Contains(contactsOut.String(), `"c_bot"`) || strings.Contains(contactsOut.String(), `"Her"`) {
		t.Fatalf("message contacts in tools mode should include external agents and exclude Takes==her:\n%s", contactsOut.String())
	}
	if code := Main([]string{"-o", "json", "message", "send", "--message", "ping starter"}, &sendOut, &helpErr); code != exitOK {
		t.Fatalf("message send (omitted --to) in tools mode: %d %s %s", code, sendOut.String(), helpErr.String())
	}
	if !strings.Contains(sendOut.String(), `"msg_test_cli_1"`) || !strings.Contains(sendOut.String(), `"c_starter"`) {
		t.Fatalf("unexpected message send output:\n%s", sendOut.String())
	}
	if code := Main([]string{"message", "hook", "claude"}, &hookOut, &helpErr); code != exitOK || strings.TrimSpace(hookOut.String()) != "" {
		t.Fatalf("non-install message hook inside HERMESH_SESSION should exit 0 silently, got code=%d out=%q err=%q", code, hookOut.String(), helpErr.String())
	}

	for _, blocked := range [][]string{
		{"-o", "json", "session", "start", "--project", "demo", "--prompt", "hi"},
		{"-o", "json", "session", "delete", "s_other"},
		{"-o", "json", "message", "list"},
		{"-o", "json", "message", "ack", "msg_1"},
		{"-o", "json", "message", "hook", "claude", "--install"},
		{"-o", "json", "auth", "status"},
	} {
		var bOut, bErr bytes.Buffer
		code := Main(blocked, &bOut, &bErr)
		if code != exitDenied || !strings.Contains(bOut.String(), `"permission_denied"`) {
			t.Fatalf("expected exitDenied permission_denied for %v, got code=%d out=%s err=%s", blocked, code, bOut.String(), bErr.String())
		}
	}
}
