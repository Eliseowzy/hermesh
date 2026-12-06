//go:build !darwin && !linux && !windows

package runtime

import "context"

const procCPUNanosecondExact = false

func procCPU(pid int) (uint64, bool) { return 0, false }
func procArgs(pid int) []string      { return nil }
func listProcs() []procInfo          { return nil }
func extraRootProcs(int) []procInfo  { return nil }
func killPid(int) bool               { return false }
func procStartOf(int) (int64, bool)  { return 0, false }
func waitPidExit(ctx context.Context, pid int, start int64) (ProcExitOutcome, bool) {
	return pollPidExitFallback(ctx, pid, start)
}
