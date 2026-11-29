package runtime

import (
	"sync"
	"time"
)

// Timeline records how long each phase of starting a run took, from the
// call that started it to the agent's first output. Phases follow one
// another, so their sum is the total; a span is a duration measured beside
// them (work done in parallel), and an event is a moment, counted from the
// start (what an agent says on its way to its first output). A nil Timeline
// records nothing, and nothing is recorded once it is finished.
type Timeline struct {
	mu     sync.Mutex
	start  time.Time
	last   time.Time
	phases []TimelinePhase
	spans  []TimelinePhase
	events []TimelinePhase
	done   bool
}

type TimelinePhase struct {
	Name string
	Took time.Duration
}

func NewTimeline(start time.Time) *Timeline {
	return &Timeline{start: start, last: start}
}

// Mark ends the phase name, which began at the last mark. A phase marked
// again (a start tried again) adds to what it took before.
func (t *Timeline) Mark(name string) {
	if t == nil {
		return
	}
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return
	}
	t.phases = add(t.phases, name, now.Sub(t.last))
	t.last = now
}

// Span records took beside the phases.
func (t *Timeline) Span(name string, took time.Duration) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.done {
		t.spans = add(t.spans, name, took)
	}
}

// Event records the moment name first happened.
func (t *Timeline) Event(name string) {
	if t == nil {
		return
	}
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return
	}
	for _, e := range t.events {
		if e.Name == name {
			return
		}
	}
	t.events = append(t.events, TimelinePhase{name, now.Sub(t.start)})
}

// Finish ends the timeline; ok is false when it was finished before.
func (t *Timeline) Finish() (phases, spans, events []TimelinePhase, total time.Duration, ok bool) {
	if t == nil {
		return nil, nil, nil, 0, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return nil, nil, nil, 0, false
	}
	t.done = true
	return t.phases, t.spans, t.events, t.last.Sub(t.start), true
}

func add(ps []TimelinePhase, name string, took time.Duration) []TimelinePhase {
	for i := range ps {
		if ps[i].Name == name {
			ps[i].Took += took
			return ps
		}
	}
	return append(ps, TimelinePhase{name, took})
}
