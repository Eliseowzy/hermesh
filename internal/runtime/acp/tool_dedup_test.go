package acp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/hermeshai/hermesh/internal/runtime"
)

func TestToolCallUpdateStreamingOutputDoesNotReEmitToolStarted(t *testing.T) {
	s := &session{
		events:  make(chan runtime.Event, 128),
		tools:   map[string]*acpToolState{},
		bgTasks: map[string]*acpBgTask{},
	}
	s.alive.Store(true)
	bigArg := strings.Repeat("x", 10000)

	initJSON := fmt.Sprintf(`{"update":{"sessionUpdate":"tool_call","toolCallId":"tc_1","title":"Bash","kind":"execute","status":"in_progress","rawInput":{"command":"pytest","notes":%q}}}`, bigArg)
	s.handleSessionUpdate(json.RawMessage(initJSON))

	for i := 0; i < 15; i++ {
		updJSON := fmt.Sprintf(`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"tc_1","status":"in_progress","rawOutput":"line %d\n"}}`, i)
		s.handleSessionUpdate(json.RawMessage(updJSON))
	}

	doneJSON := `{"update":{"sessionUpdate":"tool_call_update","toolCallId":"tc_1","status":"completed","rawOutput":"all passed\n"}}`
	s.handleSessionUpdate(json.RawMessage(doneJSON))

	close(s.events)
	var startedCnt, completedCnt int
	for ev := range s.events {
		switch ev.Kind {
		case runtime.EventToolStarted:
			startedCnt++
		case runtime.EventToolCompleted:
			completedCnt++
		}
	}
	if startedCnt != 1 || completedCnt != 1 {
		t.Fatalf("expected 1 EventToolStarted and 1 EventToolCompleted, got started=%d completed=%d", startedCnt, completedCnt)
	}
}
