package claude

import (
	"context"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"testing"
	"time"

	"github.com/hermeshai/hermesh/internal/runtime"
)

func TestBuildArgsTruncatingResumeAndFork(t *testing.T) {
	args := BuildArgs(runtime.StartSpec{
		ResumeCursor:   "sess_123",
		ResumeAtItemID: "uuid_turn1_end",
		ForkOnResume:   true,
	})
	if !slices.Contains(args, "--resume") || !slices.Contains(args, "sess_123") {
		t.Fatalf("missing --resume sess_123 in %v", args)
	}
	idx := slices.Index(args, "--resume-session-at")
	if idx < 0 || idx+1 >= len(args) || args[idx+1] != "uuid_turn1_end" {
		t.Fatalf("missing --resume-session-at uuid_turn1_end in %v", args)
	}
	if !slices.Contains(args, "--fork-session") {
		t.Fatalf("missing --fork-session in %v", args)
	}
}

func TestClaudeTurnAnchorsAndHotRewindConversation(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("the fake claude is a POSIX shell script")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-claude.sh")
	script := `#!/bin/sh
echo '{"type":"system","subtype":"init","session_id":"claude_sess_1","model":"claude-sonnet-4-6"}'
while IFS= read -r line; do
  case "$line" in
    *'"subtype":"initialize"'*)
      echo '{"type":"control_response","response":{"subtype":"success","request_id":"hermesh-init","response":{}}}'
      ;;
    *'"type":"user"'*)
      echo '{"type":"user","isReplay":true,"uuid":"uuid-user-1","message":{"role":"user","content":"hello"}}'
      echo '{"type":"assistant","uuid":"uuid-asst-1","message":{"content":[{"type":"text","text":"hi there"}]}}'
      echo '{"type":"result","subtype":"success","usage":{"input_tokens":10,"output_tokens":5}}'
      ;;
    *'"subtype":"rewind_conversation"'*)
      req_id=$(printf '%s' "$line" | sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p')
      echo "{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"$req_id\",\"response\":{\"rewound\":true,\"truncated_messages\":2}}}"
      ;;
  esac
done
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	drv := &Driver{Binary: bin}
	sess, err := drv.StartSession(ctx, runtime.StartSpec{
		SessionID: "s_test",
		Workdir:   dir,
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	defer sess.Close()

	if err := sess.StartTurn(ctx, runtime.TurnInput{RunID: "r1", Prompt: "hello"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}

	var gotUserUUID, gotLastUUID string
	for ev := range sess.Events() {
		if ev.Kind == runtime.EventTurnAnchor {
			if ev.NativeUserItemID != "" {
				gotUserUUID = ev.NativeUserItemID
			}
			if ev.NativeLastItemID != "" {
				gotLastUUID = ev.NativeLastItemID
			}
		}
		if ev.Kind == runtime.EventTurnCompleted {
			break
		}
	}
	if gotUserUUID != "uuid-user-1" || gotLastUUID != "uuid-asst-1" {
		t.Fatalf("anchors = (%q, %q), want (uuid-user-1, uuid-asst-1)", gotUserUUID, gotLastUUID)
	}

	rewinder, ok := sess.(runtime.ConversationRewinder)
	if !ok {
		t.Fatalf("claude session must implement runtime.ConversationRewinder")
	}
	rewound, err := rewinder.RewindConversation(ctx, "uuid-user-1", "uuid-user-1")
	if err != nil || !rewound {
		t.Fatalf("RewindConversation = (%v, %v), want (true, nil)", rewound, err)
	}
}
