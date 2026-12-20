//go:build unix

package kernel

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	hruntime "github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/pkg/metrics"
)

// Measurements of a new session's start and of a streamed reply, with a scripted agent and made-up repositories.
// They print numbers and assert nothing but what must hold; run them with HERMESH_MEASURE=1:
//
//	HERMESH_MEASURE=1 go test ./internal/kernel -run TestMeasure -count=1 -v

func measuring(t *testing.T) {
	t.Helper()
	if os.Getenv("HERMESH_MEASURE") == "" {
		t.Skip("set HERMESH_MEASURE=1")
	}
}

// streamingDriver is an agent whose turn is the script given: it answers at once.
func streamingDriver(kind string, turn func(ctx context.Context, ch chan<- hruntime.Event)) *customTestDriver {
	return &customTestDriver{
		kind: kind,
		caps: &sessionv1.ProviderCapabilities{NativeResume: true},
		onStart: func(context.Context, hruntime.StartSpec) (hruntime.Session, error) {
			return &customTestSession{
				events: make(chan hruntime.Event, 4096),
				onTurn: func(ctx context.Context, _ hruntime.TurnInput, ch chan<- hruntime.Event) { turn(ctx, ch) },
			}, nil
		},
	}
}

// bigRepo makes a repository of files files of about 2 KB each, in folders of 100.
func bigRepo(t *testing.T, files int) string {
	t.Helper()
	dir := t.TempDir()
	body := []byte(strings.Repeat("// a line of source code, about sixty characters long, x\n", 36))
	for i := 0; i < files; i++ {
		d := filepath.Join(dir, fmt.Sprintf("pkg%03d", i/100))
		if i%100 == 0 {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(d, fmt.Sprintf("file%05d.go", i)), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.name", "T"}, {"config", "user.email", "t@t"}, {"add", "."}, {"commit", "-q", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func median(d []time.Duration) time.Duration {
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[len(s)/2]
}

// TestMeasureStartByRepoSize times a new session's start, from the StartSession call to its answer and to the reply's
// first text reaching a subscriber, for repositories of different sizes, in a new worktree and in place.
func TestMeasureStartByRepoSize(t *testing.T) {
	measuring(t)
	ctx := context.Background()
	owner := OwnerPrincipal("dev_owner", "Owner")
	const reps = 6
	fmt.Printf("\n%-8s %-9s %12s %14s %14s   phases (mean)\n", "files", "workspace", "start rpc", "first text", "idle")
	for _, files := range []int{10, 2000, 20000, 60000} {
		repo := bigRepo(t, files)
		for _, mode := range []identityv1.Workspace{identityv1.Workspace_WORKSPACE_WORKTREE, identityv1.Workspace_WORKSPACE_IN_PLACE} {
			kind := fmt.Sprintf("m%d%s", files, map[bool]string{true: "wt", false: "ip"}[mode == identityv1.Workspace_WORKSPACE_WORKTREE])
			drv := streamingDriver(kind, func(_ context.Context, ch chan<- hruntime.Event) {
				ch <- hruntime.Event{Kind: hruntime.EventAssistantDelta, ItemID: "msg_1", Text: "hello"}
				ch <- hruntime.Event{Kind: hruntime.EventAssistantMessage, ItemID: "msg_1", Text: "hello"}
				ch <- hruntime.Event{Kind: hruntime.EventTurnCompleted}
			})
			eng, err := Open(Config{DataDir: t.TempDir(), MachineID: "m_measure", Drivers: map[string]hruntime.Driver{kind: drv}, IdleTTL: time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := eng.UpsertProviderInstance(ctx, owner, &sessionv1.ProviderInstanceConfig{InstanceId: kind, Driver: kind, DisplayName: kind, Enabled: true}); err != nil {
				t.Fatal(err)
			}
			if err := eng.SyncWorkspace("demo", repo, "main", mode, "", nil); err != nil {
				t.Fatal(err)
			}
			var rpc, first, idle []time.Duration
			for i := 0; i < reps; i++ {
				t0 := time.Now()
				res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
					CommandId: fmt.Sprintf("cmd_%s_%d", kind, i), ProjectId: "demo", InitialPrompt: "measure",
					ModelSelection: &sessionv1.ModelSelection{InstanceId: kind, Model: "m1"},
				})
				if err != nil {
					t.Fatal(err)
				}
				tRPC := time.Since(t0)
				var tFirst, tIdle time.Duration
				sctx, cancel := context.WithTimeout(ctx, 120*time.Second)
				_ = eng.SubscribeSession(sctx, owner, res.Session.SessionId, 0, func(ev *sessionv1.SessionEvent) error {
					if tFirst == 0 && ev.GetItem().GetKind() == sessionv1.TurnItemKind_TURN_ITEM_KIND_ASSISTANT_MESSAGE && ev.GetItem().GetText() != "" {
						tFirst = time.Since(t0)
					}
					if s := ev.GetSession(); s != nil && tFirst != 0 && s.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE {
						tIdle = time.Since(t0)
						cancel()
					}
					if s := ev.GetSession(); s != nil && s.Status == sessionv1.SessionStatus_SESSION_STATUS_CRASHED {
						t.Errorf("session crashed: %s", s.Error)
						cancel()
					}
					return nil
				})
				cancel()
				if i == 0 {
					continue // the first makes caches (git's index, the engine's)
				}
				rpc, first, idle = append(rpc, tRPC), append(first, tFirst), append(idle, tIdle)
			}
			var phases []string
			for name, h := range metrics.Default.Histograms() {
				if strings.Contains(name, `agent="`+kind+`"`) && strings.Contains(name, `start="new"`) && h.Mean() >= 2*time.Millisecond {
					p := name[strings.Index(name, `phase="`)+7:]
					phases = append(phases, fmt.Sprintf("%s=%s", strings.TrimSuffix(p, `"}`), h.Mean().Round(time.Millisecond)))
				}
			}
			sort.Strings(phases)
			fmt.Printf("%-8d %-9s %12s %14s %14s   %s\n", files, map[bool]string{true: "worktree", false: "in place"}[mode == identityv1.Workspace_WORKSPACE_WORKTREE],
				median(rpc).Round(100*time.Microsecond), median(first).Round(100*time.Microsecond), median(idle).Round(100*time.Microsecond), strings.Join(phases, " "))
			eng.Close()
		}
	}
}

// clientText follows a session as the apps do (packages/core applySessionEvent): an item event replaces the item,
// a delta is appended to it.
type clientText struct {
	mu    sync.Mutex
	items map[string]string
}

func (c *clientText) apply(ev *sessionv1.SessionEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ev.Type == "item.delta" && ev.TargetItemId != "" && ev.TextDelta != "" && ev.Item == nil {
		if cur, ok := c.items[ev.TargetItemId]; ok {
			c.items[ev.TargetItemId] = cur + ev.TextDelta
		}
		return
	}
	if it := ev.GetItem(); it != nil {
		c.items[it.ItemId] = it.Text
	}
}

func (c *clientText) assistant() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, text := range c.items {
		if strings.Contains(id, "msg") {
			return text
		}
	}
	return ""
}

// holes reports the words of the sequence w0000 w0001 … missing between the first and the last word of text.
func holes(text string) (first, last, missing int) {
	words := strings.Fields(text)
	if len(words) == 0 {
		return -1, -1, 0
	}
	var seen []int
	for _, w := range words {
		var n int
		if _, err := fmt.Sscanf(w, "w%04d", &n); err == nil {
			seen = append(seen, n)
		}
	}
	if len(seen) == 0 {
		return -1, -1, 0
	}
	first, last = seen[0], seen[len(seen)-1]
	return first, last, (last - first + 1) - len(seen)
}

// TestMeasureMidStreamJoin opens a session's page while its reply is being written, as the desktop app does (read
// the session, then follow it from the sequence read) and as a follower with nothing does (follow from 0), and
// reports what text the page then holds against what the agent had written.
func TestMeasureMidStreamJoin(t *testing.T) {
	measuring(t)
	ctx := context.Background()
	owner := OwnerPrincipal("dev_owner", "Owner")
	const words, every = 400, 10 * time.Millisecond
	var written atomic.Int64
	release := make(chan struct{})
	drv := streamingDriver("joiner", func(_ context.Context, ch chan<- hruntime.Event) {
		for i := 0; i < words; i++ {
			ch <- hruntime.Event{Kind: hruntime.EventAssistantDelta, ItemID: "msg_1", Text: fmt.Sprintf("w%04d ", i)}
			written.Store(int64(i + 1))
			time.Sleep(every)
		}
		<-release
		ch <- hruntime.Event{Kind: hruntime.EventAssistantMessage, ItemID: "msg_1"}
		ch <- hruntime.Event{Kind: hruntime.EventTurnCompleted}
	})
	eng, err := Open(Config{DataDir: t.TempDir(), MachineID: "m_measure", Drivers: map[string]hruntime.Driver{"joiner": drv}, IdleTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	if _, err := eng.UpsertProviderInstance(ctx, owner, &sessionv1.ProviderInstanceConfig{InstanceId: "joiner", Driver: "joiner", DisplayName: "J", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{InitialPrompt: "stream", ModelSelection: &sessionv1.ModelSelection{InstanceId: "joiner", Model: "m1"}})
	if err != nil {
		t.Fatal(err)
	}
	sid := res.Session.SessionId
	for written.Load() < 120 {
		time.Sleep(5 * time.Millisecond)
	}

	fmt.Printf("\n%-34s %-9s %10s %10s %10s %10s\n", "how the page joined", "link", "has from", "has to", "missing", "written")
	subCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	type joined struct {
		name string
		c    *clientText
	}
	var all []joined
	for _, rtt := range []time.Duration{0, 60 * time.Millisecond, 300 * time.Millisecond} {
		// The desktop app: GetSession, then SubscribeSession after the sequence it read; one round trip between them.
		a := &clientText{items: map[string]string{}}
		proj, err := eng.GetSession(ctx, owner, sid)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range proj.Items {
			a.items[it.ItemId] = it.Text
		}
		time.Sleep(rtt)
		go eng.SubscribeSession(subCtx, owner, sid, proj.GetSession().GetProgress().GetLastEventSeq(), func(ev *sessionv1.SessionEvent) error { a.apply(ev); return nil })
		all = append(all, joined{fmt.Sprintf("read, then follow (rtt %s)", rtt), a})
	}
	// A follower with nothing: every event from the first.
	b := &clientText{items: map[string]string{}}
	go eng.SubscribeSession(subCtx, owner, sid, 0, func(ev *sessionv1.SessionEvent) error { b.apply(ev); return nil })
	all = append(all, joined{"follow from 0", b})

	time.Sleep(900 * time.Millisecond)
	for _, j := range all {
		first, last, missing := holes(j.c.assistant())
		fmt.Printf("%-34s %-9s %10d %10d %10d %10d\n", j.name, "", first, last, missing, written.Load())
	}
	for written.Load() < words {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	fmt.Println("-- once every word is written, before the message is settled:")
	for _, j := range all {
		first, last, missing := holes(j.c.assistant())
		fmt.Printf("%-34s %-9s %10d %10d %10d %10d\n", j.name, "", first, last, missing, written.Load())
	}
	close(release)
	waitForSessionStatus(t, eng, owner, sid, sessionv1.SessionStatus_SESSION_STATUS_IDLE)
	time.Sleep(100 * time.Millisecond)
	fmt.Println("-- once the message is settled:")
	for _, j := range all {
		first, last, missing := holes(j.c.assistant())
		fmt.Printf("%-34s %-9s %10d %10d %10d %10d\n", j.name, "", first, last, missing, written.Load())
	}
}

func cpuTime() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// TestMeasureDeltaCost streams replies of different lengths at a provider's pace and reports what each delta costs
// the engine: CPU time, allocations, writes to the store, and how long a delta takes to reach a subscriber.
func TestMeasureDeltaCost(t *testing.T) {
	measuring(t)
	ctx := context.Background()
	owner := OwnerPrincipal("dev_owner", "Owner")
	var wireOnce sync.Once
	fmt.Printf("\n%-8s %-6s %-5s %10s %12s %12s %12s %12s %10s\n", "deltas", "every", "subs", "cpu/delta", "allocs/delta", "bytes/delta", "lag p50", "lag p99", "cpu %core")
	for _, c := range []struct {
		deltas int
		every  time.Duration
		subs   int
	}{{1000, 0, 1}, {1000, 20 * time.Millisecond, 1}, {1000, 20 * time.Millisecond, 3}, {5000, 5 * time.Millisecond, 1}, {20000, 0, 1}} {
		// What the process costs with nothing streaming, to take off.
		idle0 := cpuTime()
		time.Sleep(2 * time.Second)
		idlePerSec := (cpuTime() - idle0) / 2
		kind := fmt.Sprintf("cost%d_%d_%d", c.deltas, c.every.Milliseconds(), c.subs)
		sent := make([]time.Time, c.deltas)
		ready := make(chan struct{})
		drv := streamingDriver(kind, func(_ context.Context, ch chan<- hruntime.Event) {
			<-ready
			for i := 0; i < c.deltas; i++ {
				sent[i] = time.Now()
				ch <- hruntime.Event{Kind: hruntime.EventAssistantDelta, ItemID: "msg_1", Text: "tok "}
				if c.every > 0 {
					time.Sleep(c.every)
				}
			}
			ch <- hruntime.Event{Kind: hruntime.EventAssistantMessage, ItemID: "msg_1"}
			ch <- hruntime.Event{Kind: hruntime.EventTurnCompleted}
		})
		eng, err := Open(Config{DataDir: t.TempDir(), MachineID: "m_measure", Drivers: map[string]hruntime.Driver{kind: drv}, IdleTTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := eng.UpsertProviderInstance(ctx, owner, &sessionv1.ProviderInstanceConfig{InstanceId: kind, Driver: kind, DisplayName: kind, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		res, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{InitialPrompt: "stream", ModelSelection: &sessionv1.ModelSelection{InstanceId: kind, Model: "m1"}})
		if err != nil {
			t.Fatal(err)
		}
		sid := res.Session.SessionId
		subCtx, cancel := context.WithCancel(ctx)
		var lagMu sync.Mutex
		var lags []time.Duration
		var up sync.WaitGroup
		done := make(chan struct{})
		for s := 0; s < c.subs; s++ {
			up.Add(1)
			go func(s int) {
				var once sync.Once
				n := 0
				_ = eng.SubscribeSession(subCtx, owner, sid, 0, func(ev *sessionv1.SessionEvent) error {
					once.Do(up.Done)
					if st := ev.GetSession(); st != nil && s == 0 && st.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE && ev.Type == "run.completed" {
						close(done)
					}
					if ev.Type == "item.delta" && s == 0 {
						wireOnce.Do(func() {
							fmt.Printf("one delta of %d bytes of text is a SessionEvent of %d bytes (session id %d, item id %d)\n", len(ev.TextDelta), proto.Size(ev), len(ev.SessionId), len(ev.TargetItemId))
						})
						n++ // the first delta makes the item (an item.updated); deltas follow from the second
						if n < c.deltas {
							lagMu.Lock()
							lags = append(lags, time.Since(sent[n]))
							lagMu.Unlock()
						}
					}
					return nil
				})
			}(s)
		}
		up.Wait()
		time.Sleep(200 * time.Millisecond)
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		cpu0, t0 := cpuTime(), time.Now()
		close(ready)
		select {
		case <-done:
		case <-time.After(5 * time.Minute):
			t.Fatal("the turn never completed")
		}
		cpu, wall := cpuTime()-cpu0, time.Since(t0)
		cpu = max(0, cpu-time.Duration(float64(idlePerSec)*wall.Seconds()))
		runtime.ReadMemStats(&m1)
		cancel()
		lagMu.Lock()
		sort.Slice(lags, func(i, j int) bool { return lags[i] < lags[j] })
		p := func(q float64) time.Duration {
			if len(lags) == 0 {
				return 0
			}
			return lags[min(len(lags)-1, int(float64(len(lags))*q))]
		}
		fmt.Printf("%-8d %-6s %-5d %10s %12.0f %12.0f %12s %12s %9.1f%%\n", c.deltas, c.every, c.subs,
			(cpu / time.Duration(c.deltas)).Round(100*time.Nanosecond), float64(m1.Mallocs-m0.Mallocs)/float64(c.deltas), float64(m1.TotalAlloc-m0.TotalAlloc)/float64(c.deltas),
			p(0.5).Round(time.Microsecond), p(0.99).Round(time.Microsecond), float64(cpu)/float64(wall)*100)
		lagMu.Unlock()
		eng.Close()
	}
}
