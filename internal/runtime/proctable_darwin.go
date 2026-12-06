package runtime

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	procInfoCallPidInfo    = 2
	procPidTaskInfo        = 4
	procTaskInfoSize       = 96
	procCPUNanosecondExact = true
)

// procCPU returns pid's cumulative user + system CPU time in nanoseconds via
// Darwin's proc_pidinfo(PROC_PIDTASKINFO).
func procCPU(pid int) (uint64, bool) {
	if pid <= 0 {
		return 0, false
	}
	var buf [procTaskInfoSize]byte
	n, _, errno := unix.Syscall6(
		unix.SYS_PROC_INFO,
		procInfoCallPidInfo,
		uintptr(pid),
		procPidTaskInfo,
		0,
		uintptr(unsafe.Pointer(&buf[0])),
		procTaskInfoSize,
	)
	if errno != 0 || int(n) < 32 {
		return 0, false
	}
	userNS := binary.NativeEndian.Uint64(buf[16:24])
	sysNS := binary.NativeEndian.Uint64(buf[24:32])
	return userNS + sysNS, true
}

// procArgs returns pid's arguments (nil when they cannot be read). The
// kernel gives argc, the executable's path, padding, then the arguments.
func procArgs(pid int) []string {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(b) < 4 {
		return nil
	}
	argc := int(binary.NativeEndian.Uint32(b))
	_, b, _ = bytes.Cut(b[4:], []byte{0})
	b = bytes.TrimLeft(b, "\x00")
	var args []string
	for len(args) < argc && len(b) > 0 {
		var arg []byte
		arg, b, _ = bytes.Cut(b, []byte{0})
		args = append(args, string(arg))
	}
	return args
}

// listProcs returns this user's processes.
func listProcs() []procInfo {
	uid := os.Getuid()
	kps, err := unix.SysctlKinfoProcSlice("kern.proc.uid", uid)
	if err != nil {
		return nil
	}
	return extractProcInfos(kps, uint32(uid))
}

func extractProcInfos(kps []unix.KinfoProc, uid uint32) []procInfo {
	ps := make([]procInfo, 0, len(kps))
	for i := range kps {
		kp := &kps[i]
		// Skip processes owned by other UIDs or already-exited zombies (SZOMB = 5).
		if kp.Eproc.Ucred.Uid != uid || kp.Proc.P_stat == 5 {
			continue
		}
		st := kp.Proc.P_starttime
		ps = append(ps, procInfo{
			pid:   int(kp.Proc.P_pid),
			ppid:  int(kp.Eproc.Ppid),
			start: int64(st.Sec)*1e6 + int64(st.Usec),
		})
	}
	return ps
}

func extraRootProcs(int) []procInfo { return nil }

func killPid(pid int) bool {
	return pid > 0 && syscall.Kill(pid, syscall.SIGKILL) == nil
}

// procStartOf returns pid's start timestamp in microseconds via a single-PID
// sysctl without scanning the user's process table.
func procStartOf(pid int) (int64, bool) {
	if pid <= 0 {
		return 0, false
	}
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || kp == nil || int(kp.Proc.P_pid) != pid {
		return 0, false
	}
	// Zombie processes (SZOMB = 5 on Darwin) have already exited.
	if kp.Proc.P_stat == 5 {
		return 0, false
	}
	st := kp.Proc.P_starttime
	return int64(st.Sec)*1e6 + int64(st.Usec), true
}

// waitPidExit blocks until (pid, start) exits (returning true and the wall-clock
// exit timestamp via Darwin's EVFILT_PROC NOTE_EXIT kqueue filter) or ctx ends.
func waitPidExit(ctx context.Context, pid int, start int64) (ProcExitOutcome, bool) {
	if cur, ok := procStartOf(pid); !ok || (start > 0 && cur != start) {
		return ProcExitOutcome{ExitedAt: time.Now()}, true
	}
	kq, err := unix.Kqueue()
	if err != nil {
		return pollPidExitFallback(ctx, pid, start)
	}
	defer unix.Close(kq)

	reg := [1]unix.Kevent_t{{
		Ident:  uint64(pid),
		Filter: unix.EVFILT_PROC,
		Flags:  unix.EV_ADD | unix.EV_ENABLE | unix.EV_ONESHOT,
		Fflags: unix.NOTE_EXIT,
	}}
	if _, err := unix.Kevent(kq, reg[:], nil, nil); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return ProcExitOutcome{ExitedAt: time.Now()}, true
		}
		return pollPidExitFallback(ctx, pid, start)
	}
	// Guard against PID exit + reuse right before EV_ADD attached.
	if cur, ok := procStartOf(pid); !ok || (start > 0 && cur != start) {
		return ProcExitOutcome{ExitedAt: time.Now()}, true
	}

	var evs [1]unix.Kevent_t
	timeout := unix.Timespec{Nsec: 200_000_000} // 200ms wakeups to check ctx.Done()
	for {
		select {
		case <-ctx.Done():
			return ProcExitOutcome{}, false
		default:
		}
		n, kErr := unix.Kevent(kq, nil, evs[:], &timeout)
		if kErr != nil {
			if errors.Is(kErr, syscall.EINTR) {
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
