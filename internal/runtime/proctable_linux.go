package runtime

import (
	"context"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const procCPUNanosecondExact = false

// procCPU returns pid's cumulative utime + stime clock ticks from /proc/<pid>/stat.
func procCPU(pid int) (uint64, bool) {
	if pid <= 0 {
		return 0, false
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, false
	}
	state, _, _, cpu, ok := parseLinuxProcStat(b)
	if !ok || state == 'Z' || state == 'X' || state == 'x' {
		return 0, false
	}
	return cpu, true
}

// procArgs returns pid's arguments (nil when they cannot be read).
func procArgs(pid int) []string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil || len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
}

// listProcs returns this user's processes (/proc/<pid>/stat: ppid is
// field 4, the start time field 22, counted after the command).
func listProcs() []procInfo {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	uid := uint32(os.Getuid())
	var ps []procInfo
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if fi, err := os.Stat("/proc/" + e.Name()); err != nil || fi.Sys().(*syscall.Stat_t).Uid != uid {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		state, ppid, start, _, ok := parseLinuxProcStat(b)
		if !ok || state == 'Z' || state == 'X' || state == 'x' {
			continue
		}
		ps = append(ps, procInfo{pid: pid, ppid: ppid, start: start})
	}
	return ps
}

func extraRootProcs(int) []procInfo { return nil }

func killPid(pid int) bool {
	return pid > 0 && syscall.Kill(pid, syscall.SIGKILL) == nil
}

// procStartOf reads /proc/<pid>/stat for a single PID without scanning /proc,
// returning false if the process is gone or already a zombie ('Z' / 'X').
func procStartOf(pid int) (int64, bool) {
	if pid <= 0 {
		return 0, false
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, false
	}
	state, _, start, _, ok := parseLinuxProcStat(b)
	if !ok || state == 'Z' || state == 'X' || state == 'x' {
		return 0, false
	}
	return start, true
}

// waitPidExit blocks until (pid, start) exits via Linux pidfd_open + poll
// (falling back to /proc/<pid>/stat polling on older kernels or restricted sandboxes).
func waitPidExit(ctx context.Context, pid int, start int64) (ProcExitOutcome, bool) {
	if cur, ok := procStartOf(pid); !ok || (start > 0 && cur != start) {
		return ProcExitOutcome{ExitedAt: time.Now()}, true
	}
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return pollPidExitFallback(ctx, pid, start)
	}
	defer unix.Close(fd)

	// Guard against PID exit + reuse right before pidfd_open attached.
	if cur, ok := procStartOf(pid); !ok || (start > 0 && cur != start) {
		return ProcExitOutcome{ExitedAt: time.Now()}, true
	}

	pfds := [1]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for {
		select {
		case <-ctx.Done():
			return ProcExitOutcome{}, false
		default:
		}
		n, pErr := unix.Poll(pfds[:], 200)
		if pErr != nil {
			if pErr == syscall.EINTR {
				continue
			}
			return pollPidExitFallback(ctx, pid, start)
		}
		if n > 0 {
			return ProcExitOutcome{ExitedAt: time.Now()}, true
		}
		if cur, ok := procStartOf(pid); !ok || (start > 0 && cur != start) {
			return ProcExitOutcome{ExitedAt: time.Now()}, true
		}
	}
}
