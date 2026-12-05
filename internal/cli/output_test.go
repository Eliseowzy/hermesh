package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/pkg/transport"
)

func TestJSONOutputContract(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Main([]string{"-o", "yaml", "version"}, &stdout, &stderr)
	if code != exitUsage {
		t.Fatalf("-o yaml exit = %d, want %d", code, exitUsage)
	}

	stdout.Reset()
	stderr.Reset()
	code = Main([]string{"-o", "json", "version"}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("-o json version exit = %d, stderr=%s", code, stderr.String())
	}
	raw := stdout.String()
	if !strings.HasPrefix(raw, "{\n  \"ok\": true,\n  \"exit_code\": 0,\n  \"error\": null,\n") {
		t.Fatalf("JSON envelope must use 2-space indent with ordered leading keys ok, exit_code, error:\n%s", raw)
	}

	var buf bytes.Buffer
	a := &app{output: "json", inboxWaiting: 3}
	if err := a.report(&buf, nil, field{"note", "<a & b > c>"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), `\u003c`) || !strings.Contains(buf.String(), "<a & b > c>") {
		t.Fatalf("HTML chars must not be escaped in JSON contract:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), `"inbox": {`) {
		t.Fatalf("expected inbox count when --as is unset:\n%s", buf.String())
	}

	buf.Reset()
	aNamed := &app{output: "json", as: "reviewer", inboxWaiting: 3}
	if err := aNamed.report(&buf, nil, field{"version", "1"}); err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(buf.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["as"] != "reviewer" {
		t.Fatalf("expected normalized as field, got %v", parsed["as"])
	}
	if _, hasInbox := parsed["inbox"]; hasInbox {
		t.Fatalf("inbox must be omitted when running under --as:\n%s", buf.String())
	}
}

func TestExitCodeAndErrorKindContract(t *testing.T) {
	cases := []struct {
		err       error
		wantCode  int
		wantKind  string
		retryable bool
	}{
		{errors.New("boom"), exitGeneric, "internal", false},
		{connect.NewError(connect.CodeInvalidArgument, errors.New("bad arg")), exitUsage, "usage", false},
		{connect.NewError(connect.CodeNotFound, errors.New("missing")), exitUsage, "not_found", false},
		{connect.NewError(connect.CodeFailedPrecondition, errors.New("wrong state")), exitUsage, "invalid_state", false},
		{errNotLoggedIn, exitDenied, "not_paired", false},
		{errRevoked, exitDenied, "revoked", false},
		{transport.ErrAdmission, exitDenied, "revoked", false},
		{connect.NewError(connect.CodePermissionDenied, errors.New("outside grant")), exitDenied, "denied", false},
		{connect.NewError(connect.CodeUnavailable, errors.New("offline")), exitUnavailable, "unreachable", true},
		{&exitError{code: exitFailed, kind: "archived", err: errors.New("archived")}, exitFailed, "archived", false},
		{context.DeadlineExceeded, exitTimeout, "wait_timeout", false},
		{connect.NewError(connect.CodeResourceExhausted, errors.New("at capacity")), exitRetryable, "busy", true},
		{&exitError{code: exitNeedsInput, kind: "needs_input", err: errors.New("waiting")}, exitNeedsInput, "needs_input", false},
	}
	for _, tc := range cases {
		if got := exitCode(tc.err); got != tc.wantCode {
			t.Errorf("exitCode(%v) = %d, want %d", tc.err, got, tc.wantCode)
		}
		ev := errorView(tc.err)
		if ev.Kind != tc.wantKind || ev.Retryable != tc.retryable {
			t.Errorf("errorView(%v) = (%q, retryable=%v), want (%q, retryable=%v)", tc.err, ev.Kind, ev.Retryable, tc.wantKind, tc.retryable)
		}
	}

	if got := enumName(sessionv1.SessionStatus_SESSION_STATUS_IDLE, "SESSION_STATUS_"); got != "idle" {
		t.Fatalf("enumName = %q, want idle", got)
	}
}
