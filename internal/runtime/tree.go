package runtime

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"github.com/hermeshai/hermesh/pkg/metrics"
)

var mProcTableScans = metrics.Default.Counter("hermesh_runtime_proctable_scans_total")

// Agents run their tools in process groups (or sessions) of their own, so
// killing the agent's group leaves them running, and when the agent dies
// they are reparented to init. A tracker samples the process table and
// remembers every descendant of each running agent (pid and start time,
// so a reused pid is never killed), to stop them when the agent ends.

type procInfo struct {
	pid, ppid int
	start     int64
}

type procSnap struct {
	procs []procInfo // sorted by pid
}

func (s *procSnap) startOf(pid int) (int64, bool) {
	i, ok := slices.BinarySearchFunc(s.procs, pid, func(p procInfo, target int) int {
		return cmp.Compare(p.pid, target)
	})
	if !ok {
		return 0, false
	}
	return s.procs[i].start, true
}

var recentProcSnap struct {
	mu   sync.Mutex
	snap *procSnap
	at   time.Time
}

func scanProcs() *procSnap {
	procs := listProcs()
	slices.SortFunc(procs, func(a, b procInfo) int { return cmp.Compare(a.pid, b.pid) })
	snap := &procSnap{procs: procs}
	recentProcSnap.mu.Lock()
	recentProcSnap.snap = snap
	recentProcSnap.at = time.Now()
	recentProcSnap.mu.Unlock()
	return snap
}

// scanProcsSince returns a scan taken at minAt or later, and when it was taken.
func scanProcsSince(minAt time.Time, maxAge time.Duration) (*procSnap, time.Time) {
	now := time.Now()
	recentProcSnap.mu.Lock()
	if recentProcSnap.snap != nil && !recentProcSnap.at.Before(minAt) && now.Sub(recentProcSnap.at) < maxAge {
		snap, at := recentProcSnap.snap, recentProcSnap.at
		recentProcSnap.mu.Unlock()
		return snap, at
	}
	recentProcSnap.mu.Unlock()
	mProcTableScans.Inc()
	return scanProcs(), now
}

type tracked struct {
	root       procInfo
	createdAt  time.Time
	known      map[int]int64 // pid → start time
	ppids      map[int]int   // pid → parent pid
	baseline   map[int]int64 // pid → start time of standing sidecars (MCP/LSP)
	daemons    map[int]int64 // pid → start time of promoted daemons (excluded from foreground turn checks, still tracked as tasks)
	argsCache  map[procInfo][]string
	seeded     bool
	lastAllCPU uint64
}

var tracker struct {
	mu      sync.Mutex
	roots   map[*tracked]struct{}
	running bool
}

const trackEvery = 3 * time.Second

// track starts remembering pid's descendants.
func track(pid int) *tracked {
	t := &tracked{root: procInfo{pid: pid}, createdAt: time.Now(), known: map[int]int64{}, ppids: map[int]int{}}
	if st, ok := procStartOf(pid); ok {
		t.root.start = st
	} else {
		for _, p := range listProcs() {
			if p.pid == pid {
				t.root = p
			}
		}
	}
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	if tracker.roots == nil {
		tracker.roots = map[*tracked]struct{}{}
	}
	tracker.roots[t] = struct{}{}
	if !tracker.running {
		tracker.running = true
		go trackLoop()
	}
	return t
}

func trackLoop() {
	type sample struct {
		t   *tracked
		cpu uint64
		ok  bool
	}
	for {
		time.Sleep(trackEvery)
		tracker.mu.Lock()
		if len(tracker.roots) == 0 {
			tracker.running = false
			tracker.mu.Unlock()
			return
		}
		ts := make([]*tracked, 0, len(tracker.roots))
		for t := range tracker.roots {
			ts = append(ts, t)
		}
		tracker.mu.Unlock()

		samples := make([]sample, len(ts))
		needScan := !procCPUNanosecondExact
		for i, t := range ts {
			cpu, ok := t.allCPUTicks()
			samples[i] = sample{t: t, cpu: cpu, ok: ok}
			tracker.mu.Lock()
			quiescent := procCPUNanosecondExact && ok && t.seeded && cpu == t.lastAllCPU
			tracker.mu.Unlock()
			if !quiescent {
				needScan = true
			}
		}
		if !needScan {
			continue
		}

		mProcTableScans.Inc()
		snap := scanProcs()
		for _, s := range samples {
			changed := s.t.update(snap)
			tracker.mu.Lock()
			if procCPUNanosecondExact && s.ok && !changed {
				s.t.lastAllCPU = s.cpu
				s.t.seeded = true
			} else {
				s.t.seeded = false
			}
			tracker.mu.Unlock()
		}
	}
}

// allCPUTicks sums cumulative CPU counters across the root process and every
// currently remembered descendant (including baseline sidecars). It returns
// ok=false if any remembered PID's CPU counter cannot be read (e.g. exited).
func (t *tracked) allCPUTicks() (uint64, bool) {
	if !procCPUNanosecondExact || t == nil || t.root.pid <= 0 {
		return 0, false
	}
	total, ok := procCPU(t.root.pid)
	if !ok {
		return 0, false
	}
	tracker.mu.Lock()
	pids := make([]int, 0, len(t.known))
	for pid := range t.known {
		if pid != t.root.pid {
			pids = append(pids, pid)
		}
	}
	tracker.mu.Unlock()
	for _, pid := range pids {
		v, pOK := procCPU(pid)
		if !pOK {
			return 0, false
		}
		total += v
	}
	return total, true
}

// update adds the current descendants of the root and of every known
// descendant that is still the same process, reporting whether t.known changed.
func (t *tracked) update(snap *procSnap) bool {
	extra := extraRootProcs(t.root.pid)
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	if t.ppids == nil {
		t.ppids = map[int]int{}
	}
	changed := false
	queue := []int{t.root.pid}
	for pid, st := range t.known {
		if cur, ok := snap.startOf(pid); ok && cur == st {
			queue = append(queue, pid)
		} else {
			delete(t.known, pid)
			delete(t.ppids, pid)
			delete(t.argsCache, procInfo{pid: pid, start: st})
			changed = true
		}
	}
	for _, ep := range extra {
		if ep.pid != t.root.pid && ep.start >= t.root.start {
			if prev, ok := t.known[ep.pid]; !ok || prev != ep.start {
				t.known[ep.pid] = ep.start
				if t.ppids[ep.pid] == 0 {
					t.ppids[ep.pid] = ep.ppid
				}
				changed = true
			}
			queue = append(queue, ep.pid)
		}
	}
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		for _, c := range snap.procs {
			if c.ppid != pid || c.pid == t.root.pid {
				continue
			}
			if _, ok := t.known[c.pid]; !ok && c.start >= t.root.start {
				t.known[c.pid] = c.start
				t.ppids[c.pid] = c.ppid
				queue = append(queue, c.pid)
				changed = true
			}
		}
	}
	return changed
}

// running returns the arguments of the non-baseline descendants alive now,
// the newest first.
func (t *tracked) running(lastOut time.Time) [][]string {
	cpuAt := time.Now()
	cpu, cpuOK := t.allCPUTicks()
	tracker.mu.Lock()
	quiescent := procCPUNanosecondExact && cpuOK && t.seeded && cpu == t.lastAllCPU
	minAt := t.createdAt
	tracker.mu.Unlock()
	if lastOut.After(minAt) {
		minAt = lastOut
	}

	var snap *procSnap
	if !quiescent {
		var snapAt time.Time
		snap, snapAt = scanProcsSince(minAt, 1200*time.Millisecond)
		changed := t.update(snap)
		if procCPUNanosecondExact {
			// The counters read before a scan taken after them, as trackLoop does: a
			// process forked since moves them, so the next look scans again (read
			// after, they would hide it until the agent's processes use CPU again).
			tracker.mu.Lock()
			t.lastAllCPU = cpu
			t.seeded = cpuOK && !changed && !snapAt.Before(cpuAt)
			tracker.mu.Unlock()
		}
	}

	var live []procInfo
	tracker.mu.Lock()
	for pid, st := range t.known {
		if t.baseline[pid] == st || t.daemons[pid] == st {
			continue
		}
		if snap != nil {
			if cur, ok := snap.startOf(pid); !ok || cur != st {
				continue
			}
		}
		live = append(live, procInfo{pid: pid, start: st})
	}
	tracker.mu.Unlock()
	slices.SortFunc(live, func(a, b procInfo) int { return cmp.Or(cmp.Compare(b.start, a.start), cmp.Compare(b.pid, a.pid)) })
	var cmds [][]string
	for _, p := range live {
		var args []string
		if quiescent {
			tracker.mu.Lock()
			args = t.argsCache[p]
			tracker.mu.Unlock()
		}
		if len(args) == 0 {
			args = procArgs(p.pid)
			if len(args) > 0 && procCPUNanosecondExact {
				tracker.mu.Lock()
				if t.argsCache == nil {
					t.argsCache = map[procInfo][]string{}
				}
				t.argsCache[p] = args
				tracker.mu.Unlock()
			}
		}
		if len(args) > 0 {
			cmds = append(cmds, args)
		}
	}
	return cmds
}

// snapshotBaseline marks every descendant alive right now as part of the
// session's standing sidecar baseline (MCP servers, language servers) so
// both foreground checks and task process reconcilers ignore them.
func (t *tracked) snapshotBaseline() {
	snap := scanProcs()
	t.update(snap)
	tracker.mu.Lock()
	if t.baseline == nil {
		t.baseline = map[int]int64{}
	}
	for pid, st := range t.known {
		if cur, ok := snap.startOf(pid); ok && cur == st {
			t.baseline[pid] = st
		}
	}
	for pid, st := range t.baseline {
		if cur, ok := snap.startOf(pid); !ok || cur != st {
			delete(t.baseline, pid)
		}
	}
	tracker.mu.Unlock()
}

// snapshotDaemonBaseline marks currently alive non-sidecar descendants as
// background daemons so foreground turn checks (HasActiveDescendants, Diagnose)
// ignore them while LiveTaskDescendants continues to monitor their lifetime.
func (t *tracked) snapshotDaemonBaseline() {
	snap := scanProcs()
	t.update(snap)
	tracker.mu.Lock()
	if t.daemons == nil {
		t.daemons = map[int]int64{}
	}
	for pid, st := range t.known {
		if t.baseline[pid] == st {
			continue
		}
		if cur, ok := snap.startOf(pid); ok && cur == st {
			t.daemons[pid] = st
		}
	}
	for pid, st := range t.daemons {
		if cur, ok := snap.startOf(pid); !ok || cur != st {
			delete(t.daemons, pid)
		}
	}
	tracker.mu.Unlock()
}

// hasActiveDescendants reports whether any non-baseline, non-daemon descendant
// process of the agent is currently alive.
func (t *tracked) hasActiveDescendants() bool {
	snap := scanProcs()
	t.update(snap)
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	for pid, st := range t.known {
		if cur, ok := snap.startOf(pid); ok && cur == st && t.baseline[pid] != st && t.daemons[pid] != st {
			return true
		}
	}
	return false
}

// liveTaskDescendants returns all currently alive non-sidecar descendants of the
// agent (including both COMMAND and DAEMON task processes), newest first.
func (t *tracked) liveTaskDescendants() []TaskDescendant {
	if t == nil {
		return nil
	}
	snap := scanProcs()
	t.update(snap)
	type cand struct {
		info procInfo
		ppid int
	}
	var live []cand
	tracker.mu.Lock()
	for pid, st := range t.known {
		if t.baseline[pid] == st {
			continue
		}
		if cur, ok := snap.startOf(pid); ok && cur == st {
			live = append(live, cand{info: procInfo{pid: pid, start: st}, ppid: t.ppids[pid]})
		}
	}
	tracker.mu.Unlock()
	slices.SortFunc(live, func(a, b cand) int {
		return cmp.Or(cmp.Compare(b.info.start, a.info.start), cmp.Compare(b.info.pid, a.info.pid))
	})
	out := make([]TaskDescendant, 0, len(live))
	for _, c := range live {
		// Always read live argv rather than argsCache: on Unix fork()+execve() keeps
		// (pid, start) unchanged, so caching between fork and exec would freeze "/bin/sh".
		args := procArgs(c.info.pid)
		out = append(out, TaskDescendant{
			PID:     c.info.pid,
			PPID:    c.ppid,
			Start:   c.info.start,
			Args:    args,
			Command: formatDescendantArgs(args),
		})
	}
	return out
}

// cpuTicks sums cumulative CPU counters across the root process and any
// currently alive non-baseline tracked descendants.
func (t *tracked) cpuTicks(rootPid int) (uint64, bool) {
	var total uint64
	var anyOK bool
	if rootPid > 0 {
		if v, ok := procCPU(rootPid); ok {
			total += v
			anyOK = true
		}
	}
	if t == nil {
		return total, anyOK
	}
	var pids []int
	tracker.mu.Lock()
	for pid, st := range t.known {
		if pid != rootPid && t.baseline[pid] != st && t.daemons[pid] != st {
			pids = append(pids, pid)
		}
	}
	tracker.mu.Unlock()
	for _, pid := range pids {
		if v, ok := procCPU(pid); ok {
			total += v
			anyOK = true
		}
	}
	if procCPUNanosecondExact {
		if total > 0 && total < 10_000_000 {
			total = 1
		} else {
			total /= 10_000_000 // normalize nanoseconds to 10ms ticks (matching Linux USER_HZ)
		}
	}
	return total, anyOK
}

// snapshotNow records any descendants alive right now before the root or its
// process group is signalled, so children that called setsid/setpgid since the
// last periodic scan are not missed after reparenting to init.
func (t *tracked) snapshotNow() {
	if t == nil {
		return
	}
	t.update(scanProcs())
}

// stop kills every remembered descendant still alive and stops tracking.
func (t *tracked) stop() int {
	defer func() {
		tracker.mu.Lock()
		delete(tracker.roots, t)
		tracker.mu.Unlock()
	}()
	killed := 0
	for i := 0; i < 3; i++ { // catch processes forked meanwhile
		snap := scanProcs()
		t.update(snap)
		n := 0
		tracker.mu.Lock()
		for pid, st := range t.known {
			if cur, ok := snap.startOf(pid); ok && cur == st && killPid(pid) {
				n++
			}
		}
		tracker.mu.Unlock()
		killed += n
		if n == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	return killed
}

// KillTree kills a process group left by a previous daemon and every
// descendant of its leader, wherever they moved (used at recovery, when
// the old agent may still be running).
func KillTree(pgid int) {
	if pgid <= 1 {
		return
	}
	t := &tracked{root: procInfo{pid: pgid}, known: map[int]int64{}, ppids: map[int]int{}}
	tracker.mu.Lock()
	if tracker.roots == nil {
		tracker.roots = map[*tracked]struct{}{}
	}
	tracker.roots[t] = struct{}{}
	tracker.mu.Unlock()
	snap := scanProcs()
	for _, p := range snap.procs {
		if p.pid == pgid {
			t.root = p
		}
	}
	t.update(snap)
	KillGroup(pgid)
	t.stop()
}
