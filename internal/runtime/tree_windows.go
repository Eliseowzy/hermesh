//go:build windows

package runtime

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	procCPUNanosecondExact         = true
	winProcessStillActive          = 259 // STATUS_PENDING / STILL_ACTIVE
	winProcessCommandLineInfoClass = 60  // ProcessCommandLineInformation
)

// procCPU returns pid's cumulative kernel + user CPU time in nanoseconds via
// Windows GetProcessTimes (converting 100ns FILETIME ticks to nanoseconds).
func procCPU(pid int) (uint64, bool) {
	if pid <= 0 {
		return 0, false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if windows.GetExitCodeProcess(h, &code) != nil || code != winProcessStillActive {
		return 0, false
	}
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return 0, false
	}
	k := uint64(kernel.HighDateTime)<<32 | uint64(kernel.LowDateTime)
	u := uint64(user.HighDateTime)<<32 | uint64(user.LowDateTime)
	return (k + u) * 100, true
}

func procStartOf(pid int) (int64, bool) {
	if pid <= 0 {
		return 0, false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if windows.GetExitCodeProcess(h, &code) != nil || code != winProcessStillActive {
		return 0, false
	}
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return 0, false
	}
	raw := int64(uint64(creation.HighDateTime)<<32 | uint64(creation.LowDateTime))
	return raw, raw > 0
}

func killPid(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	return windows.TerminateProcess(h, 1) == nil
}

// procArgs reads pid's command line via NtQueryInformationProcess
// (ProcessCommandLineInformation) and splits it into argv, falling back to
// QueryFullProcessImageName when command-line memory is inaccessible.
func procArgs(pid int) []string {
	if pid <= 0 {
		return nil
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(h)

	var exePath string
	var nameBuf [windows.MAX_PATH * 4]uint16
	size := uint32(len(nameBuf))
	if windows.QueryFullProcessImageName(h, 0, &nameBuf[0], &size) == nil && size > 0 {
		exePath = windows.UTF16ToString(nameBuf[:size])
	}

	buf := make([]byte, 8192)
	var retLen uint32
	err = windows.NtQueryInformationProcess(h, winProcessCommandLineInfoClass, unsafe.Pointer(&buf[0]), uint32(len(buf)), &retLen)
	if err != nil && retLen > uint32(len(buf)) && retLen <= 256<<10 {
		buf = make([]byte, retLen)
		err = windows.NtQueryInformationProcess(h, winProcessCommandLineInfoClass, unsafe.Pointer(&buf[0]), uint32(len(buf)), &retLen)
	}
	if err == nil && retLen >= uint32(unsafe.Sizeof(windows.NTUnicodeString{})) {
		us := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0]))
		if cmdLine := strings.TrimSpace(us.String()); cmdLine != "" {
			args := splitWindowsCmdLine(cmdLine)
			if len(args) > 0 {
				if exePath != "" {
					args[0] = exePath
				}
				return args
			}
		}
	}
	if exePath != "" {
		return []string{exePath}
	}
	return nil
}

func jobProcessIDs(job windows.Handle) []int {
	type header struct {
		Assigned uint32
		InList   uint32
	}
	ptrSize := int(unsafe.Sizeof(uintptr(0)))
	capN := 256
	for range 3 {
		buf := make([]byte, 8+capN*ptrSize)
		var retLen uint32
		err := windows.QueryInformationJobObject(job, windows.JobObjectBasicProcessIdList, uintptr(unsafe.Pointer(&buf[0])), uint32(len(buf)), &retLen)
		hdr := (*header)(unsafe.Pointer(&buf[0]))
		if err != nil {
			if errors.Is(err, windows.ERROR_MORE_DATA) && int(hdr.Assigned) > capN && hdr.Assigned < 65536 {
				capN = int(hdr.Assigned) + 64
				continue
			}
			return nil
		}
		n := int(hdr.InList)
		if n <= 0 {
			return nil
		}
		rawList := unsafe.Slice((*uintptr)(unsafe.Pointer(&buf[8])), n)
		pids := make([]int, 0, n)
		for _, id := range rawList {
			if id > 0 {
				pids = append(pids, int(id))
			}
		}
		return pids
	}
	return nil
}

// extraRootProcs returns live members of rootPid's Windows Job Object so even
// grandchildren whose intermediate parent already exited remain tracked.
func extraRootProcs(rootPid int) []procInfo {
	j, ok := jobs.Load(rootPid)
	if !ok {
		return nil
	}
	pids := jobProcessIDs(j.(windows.Handle))
	if len(pids) == 0 {
		return nil
	}
	out := make([]procInfo, 0, len(pids))
	for _, pid := range pids {
		if pid == rootPid {
			continue
		}
		if st, alive := procStartOf(pid); alive {
			out = append(out, procInfo{pid: pid, ppid: rootPid, start: st})
		}
	}
	return out
}

func procInfoOf(pid, fallbackPPID int) (procInfo, bool) {
	if pid <= 0 {
		return procInfo{}, false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return procInfo{}, false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if windows.GetExitCodeProcess(h, &code) != nil || code != winProcessStillActive {
		return procInfo{}, false
	}
	var creation, exit, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &creation, &exit, &kernel, &user) != nil {
		return procInfo{}, false
	}
	st := int64(uint64(creation.HighDateTime)<<32 | uint64(creation.LowDateTime))
	if st <= 0 {
		return procInfo{}, false
	}
	ppid := fallbackPPID
	var pbi windows.PROCESS_BASIC_INFORMATION
	var retLen uint32
	if windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&pbi), uint32(unsafe.Sizeof(pbi)), &retLen) == nil && pbi.InheritedFromUniqueProcessId > 0 {
		ppid = int(pbi.InheritedFromUniqueProcessId)
	}
	return procInfo{pid: pid, ppid: ppid, start: st}, true
}

// listProcs queries active tracked Job Objects directly in O(k) without taking
// a system-wide Toolhelp32 snapshot when every tracked root runs in a Job
// Object (all StartProc agents on Windows), falling back to Toolhelp32 only for
// external non-job roots.
func listProcs() []procInfo {
	var rootPIDs []int
	knownPIDs := map[int]int{} // pid -> rootPid
	tracker.mu.Lock()
	for t := range tracker.roots {
		if t.root.pid > 0 {
			rootPIDs = append(rootPIDs, t.root.pid)
			for pid := range t.known {
				knownPIDs[pid] = t.root.pid
			}
		}
	}
	tracker.mu.Unlock()

	if len(rootPIDs) == 0 {
		if self, ok := procInfoOf(os.Getpid(), 0); ok {
			return []procInfo{self}
		}
		return nil
	}

	allHaveJobs := true
	rootJobs := make([]windows.Handle, len(rootPIDs))
	for i, rpid := range rootPIDs {
		j, ok := jobs.Load(rpid)
		if !ok {
			allHaveJobs = false
			break
		}
		rootJobs[i] = j.(windows.Handle)
	}

	if allHaveJobs {
		seen := map[int]procInfo{}
		for i, rpid := range rootPIDs {
			pids := jobProcessIDs(rootJobs[i])
			inJob := make(map[int]bool, len(pids)+1)
			inJob[rpid] = true
			for _, pid := range pids {
				inJob[pid] = true
			}
			if rootInfo, ok := procInfoOf(rpid, 0); ok {
				seen[rpid] = rootInfo
			}
			for _, pid := range pids {
				if pid == rpid {
					continue
				}
				info, ok := procInfoOf(pid, rpid)
				if !ok {
					continue
				}
				if info.ppid != rpid && !inJob[info.ppid] {
					info.ppid = rpid
				}
				seen[pid] = info
			}
		}
		for pid, rpid := range knownPIDs {
			if _, ok := seen[pid]; !ok {
				if info, ok := procInfoOf(pid, rpid); ok {
					seen[pid] = info
				}
			}
		}
		ps := make([]procInfo, 0, len(seen))
		for _, info := range seen {
			ps = append(ps, info)
		}
		return ps
	}

	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)

	ppidOf := map[int]int{}
	childrenOf := map[int][]int{}
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return nil
	}
	for {
		pid := int(pe.ProcessID)
		ppid := int(pe.ParentProcessID)
		if pid > 0 {
			ppidOf[pid] = ppid
			childrenOf[ppid] = append(childrenOf[ppid], pid)
		}
		pe.Size = uint32(unsafe.Sizeof(pe))
		if windows.Process32Next(snap, &pe) != nil {
			break
		}
	}

	interest := map[int]struct{}{os.Getpid(): {}}
	var queue []int
	for _, rpid := range rootPIDs {
		interest[rpid] = struct{}{}
		queue = append(queue, rpid)
	}
	for pid := range knownPIDs {
		if _, seen := interest[pid]; !seen {
			interest[pid] = struct{}{}
			queue = append(queue, pid)
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, child := range childrenOf[cur] {
			if _, seen := interest[child]; !seen {
				interest[child] = struct{}{}
				queue = append(queue, child)
			}
		}
	}

	ps := make([]procInfo, 0, len(interest))
	for pid := range interest {
		st, ok := procStartOf(pid)
		if !ok {
			continue
		}
		ps = append(ps, procInfo{pid: pid, ppid: ppidOf[pid], start: st})
	}
	return ps
}

// waitPidExit waits on a Windows SYNCHRONIZE process handle so exit detection
// is immediate and returns both the exact kernel exit timestamp and exit code.
func waitPidExit(ctx context.Context, pid int, start int64) (ProcExitOutcome, bool) {
	if pid <= 0 {
		return ProcExitOutcome{ExitedAt: time.Now()}, true
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		if cur, ok := procStartOf(pid); !ok || (start > 0 && cur != start) {
			return ProcExitOutcome{ExitedAt: time.Now()}, true
		}
		return pollPidExitFallback(ctx, pid, start)
	}
	defer windows.CloseHandle(h)

	var creation, exitFT, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exitFT, &kernel, &user); err == nil {
		cur := int64(uint64(creation.HighDateTime)<<32 | uint64(creation.LowDateTime))
		if start > 0 && cur != start {
			return ProcExitOutcome{ExitedAt: time.Now()}, true
		}
	}

	readOutcome := func() ProcExitOutcome {
		out := ProcExitOutcome{ExitedAt: time.Now()}
		var cFT, eFT, kFT, uFT windows.Filetime
		if windows.GetProcessTimes(h, &cFT, &eFT, &kFT, &uFT) == nil {
			if ns := eFT.Nanoseconds(); ns > 0 {
				t := time.Unix(0, ns)
				if t.Year() >= 2020 {
					out.ExitedAt = t
				}
			}
		}
		var code uint32
		if windows.GetExitCodeProcess(h, &code) == nil && code != winProcessStillActive {
			out.ExitCode = int32(code)
			out.HasExitCode = true
		}
		return out
	}

	var initCode uint32
	if windows.GetExitCodeProcess(h, &initCode) == nil && initCode != winProcessStillActive {
		return readOutcome(), true
	}

	for {
		select {
		case <-ctx.Done():
			return ProcExitOutcome{}, false
		default:
		}
		res, wErr := windows.WaitForSingleObject(h, 200)
		if res == windows.WAIT_OBJECT_0 {
			return readOutcome(), true
		}
		if res != uint32(windows.WAIT_TIMEOUT) && wErr != nil {
			return pollPidExitFallback(ctx, pid, start)
		}
	}
}
