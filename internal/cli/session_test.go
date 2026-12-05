package cli

import (
	"bytes"
	"context"
	"encoding/json"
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
