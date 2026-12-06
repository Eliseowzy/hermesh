//go:build linux

package runtime

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	agentSliceName  = "hermesh-agents.slice"
	agentMemHigh    = "75%"
	agentMemMax     = "85%"
	agentMemSwapMax = "50%"
	cgroupMountRoot = "/sys/fs/cgroup"
)

var (
	cgroupOnce       sync.Once
	cgroupBin        string // resolved path to systemd-run when cgroup v2 scoping works
	cgroupHasSwapMax bool
	scopeSeq         atomic.Uint64
)

type cgroupScope struct {
	unit    string
	root    string // defaults to cgroupMountRoot; overridable in tests
	mu      sync.Mutex
	dir     string
	stopped atomic.Bool
	sawOOM  atomic.Bool
}

// wrapCgroup runs a child process inside its own named transient systemd user
// scope under hermesh-agents.slice with memory and swap guardrails, so a
// memory-hungry agent or build tool cannot starve sshd or hermeshd into a
// page-cache/swap thrashing livelock. Falls back to running bin directly when
// systemd user scoping with cgroup v2 memory delegation is unavailable.
func wrapCgroup(bin string, args []string, dir string, env []string) (string, []string, *cgroupScope) {
	sr := detectCgroupScope()
	if sr == "" {
		return bin, args, nil
	}
	if !hasUserBusEnv(env) {
		return bin, args, nil
	}
	resolved := resolveExecutable(bin, dir, env)
	if resolved == "" {
		return bin, args, nil
	}
	unit := fmt.Sprintf("hermesh-proc-%d-%d.scope", os.Getpid(), scopeSeq.Add(1))
	wrapped := make([]string, 0, 14+len(args))
	wrapped = append(wrapped,
		"--user", "--scope", "--quiet",
		"--unit="+unit,
		"--slice="+agentSliceName,
		"-p", "MemoryHigh="+agentMemHigh,
		"-p", "MemoryMax="+agentMemMax,
	)
	if cgroupHasSwapMax {
		wrapped = append(wrapped, "-p", "MemorySwapMax="+agentMemSwapMax)
	}
	wrapped = append(wrapped, "--", resolved)
	wrapped = append(wrapped, args...)
	return sr, wrapped, &cgroupScope{unit: unit, root: cgroupMountRoot}
}

func detectCgroupScope() string {
	cgroupOnce.Do(func() {
		cgroupBin, cgroupHasSwapMax = probeCgroupScope()
	})
	return cgroupBin
}

func probeCgroupScope() (string, bool) {
	if !cgroupV2MemoryAvailable() {
		return "", false
	}
	sr, err := exec.LookPath("systemd-run")
	if err != nil {
		return "", false
	}
	runProbe := func(withSwap bool) bool {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		unit := fmt.Sprintf("hermesh-probe-%d-%d.scope", os.Getpid(), scopeSeq.Add(1))
		args := []string{
			"--user", "--scope", "--quiet",
			"--unit=" + unit,
			"--slice=" + agentSliceName,
			"-p", "MemoryHigh=" + agentMemHigh,
			"-p", "MemoryMax=" + agentMemMax,
		}
		if withSwap {
			args = append(args, "-p", "MemorySwapMax="+agentMemSwapMax)
		}
		args = append(args, "--", "true")
		return exec.CommandContext(ctx, sr, args...).Run() == nil
	}
	hasSwap := true
	if !runProbe(true) {
		hasSwap = false
		if !runProbe(false) {
			return "", false
		}
	}
	// Best-effort aggregate ceiling on the slice itself so multiple concurrent
	// agents cannot collectively starve the host.
	if sc, err := exec.LookPath("systemctl"); err == nil {
		sctx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer scancel()
		props := []string{"--user", "set-property", "--runtime",
			agentSliceName, "MemoryHigh=" + agentMemHigh, "MemoryMax=" + agentMemMax,
		}
		if hasSwap {
			props = append(props, "MemorySwapMax="+agentMemSwapMax)
		}
		_ = exec.CommandContext(sctx, sc, props...).Run()
	}
	return sr, hasSwap
}

func (s *cgroupScope) resolveDir(pid int) string {
	if s == nil || s.unit == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dir != "" {
		return s.dir
	}
	root := s.root
	if root == "" {
		root = cgroupMountRoot
	}
	if pid > 0 {
		if rel := readProcCgroupRel(pid); rel != "" && filepath.Base(rel) == s.unit && strings.Contains(rel, "/"+agentSliceName+"/") {
			cand := filepath.Join(root, rel)
			if st, err := os.Stat(cand); err == nil && st.IsDir() {
				s.dir = cand
				return cand
			}
		}
	}
	// Fallback via this process's user@<uid>.service cgroup ancestor when pid
	// has already exited or has not yet moved into the scope.
	if selfRel := readProcCgroupRel(os.Getpid()); selfRel != "" {
		if idx := strings.Index(selfRel, ".service/"); idx > 0 {
			mgrRel := selfRel[:idx+len(".service")]
			cand := filepath.Join(root, mgrRel, agentSliceName, s.unit)
			if filepath.Base(cand) == s.unit {
				if st, err := os.Stat(cand); err == nil && st.IsDir() {
					s.dir = cand
					return cand
				}
			}
		}
	}
	return ""
}

func readProcCgroupRel(pid int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cgroup")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if rel, ok := strings.CutPrefix(strings.TrimSpace(line), "0::"); ok && rel != "" {
			return rel
		}
	}
	return ""
}

func parseMemoryEventsOOMKill(data []byte) uint64 {
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && (fields[0] == "oom_kill" || fields[0] == "oom_group_kill") {
			if n, err := strconv.ParseUint(fields[1], 10, 64); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

// oomKilled reports whether the kernel cgroup OOM killer terminated a process
// inside this scope. checkSystemd queries systemd's unit Result when the scope
// directory has already been removed after process exit.
func (s *cgroupScope) oomKilled(pid int, env []string, checkSystemd bool) bool {
	if s == nil {
		return false
	}
	if s.sawOOM.Load() {
		return true
	}
	if dir := s.resolveDir(pid); dir != "" {
		if b, err := os.ReadFile(filepath.Join(dir, "memory.events")); err == nil && parseMemoryEventsOOMKill(b) > 0 {
			s.sawOOM.Store(true)
			return true
		}
	}
	if !checkSystemd || s.stopped.Load() || s.unit == "" {
		return false
	}
	sc, err := exec.LookPath("systemctl")
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 750*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, sc, "--user", "show", "--property=Result", "--value", s.unit)
	if len(env) > 0 {
		cmd.Env = env
	}
	if out, err := cmd.Output(); err == nil && strings.TrimSpace(string(out)) == "oom-kill" {
		s.sawOOM.Store(true)
		return true
	}
	return false
}

func (s *cgroupScope) markStopping() {
	if s != nil {
		s.stopped.Store(true)
	}
}

// cleanup terminates any remaining processes inside the transient scope (such
// as double-forked tools or reparented MCP helpers) via kernel cgroup.kill and
// clears any failed unit state in systemd.
func (s *cgroupScope) cleanup(pid int, env []string) {
	if s == nil || s.unit == "" {
		return
	}
	if dir := s.resolveDir(pid); dir != "" && filepath.Base(dir) == s.unit {
		if b, err := os.ReadFile(filepath.Join(dir, "memory.events")); err == nil && parseMemoryEventsOOMKill(b) > 0 {
			s.sawOOM.Store(true)
		}
		_ = os.WriteFile(filepath.Join(dir, "cgroup.kill"), []byte("1"), 0o644)
	}
	sc, err := exec.LookPath("systemctl")
	if err != nil {
		return
	}
	// If cgroup.kill was unavailable or left processes, or the scope entered a
	// failed state (e.g. oom-kill), stop and reset-failed asynchronously/bounded.
	stillExists := false
	if dir := s.resolveDir(0); dir != "" {
		if _, err := os.Stat(dir); err == nil {
			stillExists = true
		}
	}
	if !stillExists && !s.sawOOM.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if stillExists {
		killCmd := exec.CommandContext(ctx, sc, "--user", "kill", "--kill-who=all", "--signal=SIGKILL", s.unit)
		if len(env) > 0 {
			killCmd.Env = env
		}
		_ = killCmd.Run()
	}
	resetCmd := exec.CommandContext(ctx, sc, "--user", "reset-failed", s.unit)
	if len(env) > 0 {
		resetCmd.Env = env
	}
	_ = resetCmd.Run()
}

func cgroupV2MemoryAvailable() bool {
	b, err := os.ReadFile("/sys/fs/cgroup/cgroup.controllers")
	if err != nil {
		return false
	}
	for _, field := range strings.Fields(string(b)) {
		if field == "memory" {
			return true
		}
	}
	return false
}

func hasUserBusEnv(env []string) bool {
	if env == nil {
		return os.Getenv("XDG_RUNTIME_DIR") != ""
	}
	return EnvValue(env, "XDG_RUNTIME_DIR") != ""
}

// resolveExecutable checks that bin resolves to an executable file before
// handing it to systemd-run, so missing binaries still fail synchronously in
// cmd.Start() via the unwrapped fallback.
func resolveExecutable(bin, dir string, env []string) string {
	if strings.Contains(bin, "/") {
		p := bin
		if !filepath.IsAbs(p) && dir != "" {
			p = filepath.Join(dir, p)
		}
		if executable(p) != "" {
			return bin
		}
		return ""
	}
	pathVal := os.Getenv("PATH")
	if env != nil {
		pathVal = EnvValue(env, "PATH")
	}
	for _, d := range filepath.SplitList(pathVal) {
		if d == "" {
			d = "."
		}
		cand := filepath.Join(d, bin)
		if executable(cand) != "" {
			return cand
		}
	}
	return ""
}
