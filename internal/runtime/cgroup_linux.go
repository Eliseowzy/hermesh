//go:build linux

package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	agentSliceName = "hermesh-agents.slice"
	agentMemHigh   = "75%"
	agentMemMax    = "85%"
)

var (
	cgroupOnce sync.Once
	cgroupBin  string // resolved path to systemd-run when cgroup v2 scoping works
)

// wrapCgroup runs a child process inside its own transient systemd user scope
// under hermesh-agents.slice with memory guardrails, so a memory-hungry agent
// or build tool cannot starve sshd or hermeshd into a page-cache thrashing
// livelock. Falls back to running bin directly when systemd user scoping with
// cgroup v2 memory delegation is unavailable.
func wrapCgroup(bin string, args []string, dir string, env []string) (string, []string) {
	sr := detectCgroupScope()
	if sr == "" {
		return bin, args
	}
	if !hasUserBusEnv(env) {
		return bin, args
	}
	resolved := resolveExecutable(bin, dir, env)
	if resolved == "" {
		return bin, args
	}
	wrapped := make([]string, 0, 10+len(args))
	wrapped = append(wrapped,
		"--user", "--scope", "--quiet",
		"--slice="+agentSliceName,
		"-p", "MemoryHigh="+agentMemHigh,
		"-p", "MemoryMax="+agentMemMax,
		"--", resolved,
	)
	wrapped = append(wrapped, args...)
	return sr, wrapped
}

func detectCgroupScope() string {
	cgroupOnce.Do(func() {
		cgroupBin = probeCgroupScope()
	})
	return cgroupBin
}

func probeCgroupScope() string {
	if !cgroupV2MemoryAvailable() {
		return ""
	}
	sr, err := exec.LookPath("systemd-run")
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	probe := exec.CommandContext(ctx, sr,
		"--user", "--scope", "--quiet",
		"--slice="+agentSliceName,
		"-p", "MemoryHigh="+agentMemHigh,
		"-p", "MemoryMax="+agentMemMax,
		"--", "true",
	)
	if err := probe.Run(); err != nil {
		return ""
	}
	// Best-effort aggregate ceiling on the slice itself so multiple concurrent
	// agents cannot collectively starve the host.
	if sc, err := exec.LookPath("systemctl"); err == nil {
		sctx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer scancel()
		_ = exec.CommandContext(sctx, sc, "--user", "set-property", "--runtime",
			agentSliceName, "MemoryHigh="+agentMemHigh, "MemoryMax="+agentMemMax,
		).Run()
	}
	return sr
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
