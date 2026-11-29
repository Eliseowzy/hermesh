package runtime

import (
	"testing"
	"time"
)

func TestTimeline(t *testing.T) {
	start := time.Now().Add(-time.Second)
	tl := NewTimeline(start)
	tl.Mark("workspace") // from the start: at least the second that passed
	tl.Mark("spawn")
	tl.Mark("workspace") // tried again: added to what it took before
	tl.Span("checkpoint", 30*time.Millisecond)
	tl.Event("ready")
	tl.Event("ready") // only the first time counts
	phases, spans, events, total, ok := tl.Finish()
	if !ok || len(phases) != 2 || phases[0].Name != "workspace" || phases[1].Name != "spawn" {
		t.Fatalf("phases = %v, ok = %v", phases, ok)
	}
	if phases[0].Took < time.Second || phases[0].Took+phases[1].Took != total {
		t.Fatalf("phases %v do not add up to the total %v", phases, total)
	}
	if len(spans) != 1 || spans[0].Took != 30*time.Millisecond {
		t.Fatalf("spans = %v", spans)
	}
	if len(events) != 1 || events[0].Took < total { // after the last mark, which the total is to
		t.Fatalf("events = %v, total = %v", events, total)
	}

	// Finished: nothing more is recorded, and it is finished once.
	tl.Mark("late")
	tl.Span("late", time.Second)
	tl.Event("late")
	if _, _, _, _, ok := tl.Finish(); ok {
		t.Fatal("a timeline finishes once")
	}

	// A nil timeline records nothing.
	var none *Timeline
	none.Mark("x")
	none.Span("x", time.Second)
	none.Event("x")
	if _, _, _, _, ok := none.Finish(); ok {
		t.Fatal("a nil timeline has nothing to finish")
	}
}
