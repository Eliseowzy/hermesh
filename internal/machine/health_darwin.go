//go:build darwin && !ios

package machine

import (
	"os"

	"golang.org/x/sys/unix"
)

// szomb is a process that ended and was not reaped (sys/proc.h).
const szomb = 5

func userProcesses() (procCount, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Getuid())
	if err != nil {
		return procCount{}, err
	}
	pc := procCount{used: uint64(len(procs))}
	if v, err := unix.SysctlUint32("kern.maxprocperuid"); err == nil {
		pc.limit = uint64(v)
	}
	var rl unix.Rlimit
	if unix.Getrlimit(unix.RLIMIT_NPROC, &rl) == nil && rl.Cur > 0 && (pc.limit == 0 || rl.Cur < pc.limit) {
		pc.limit = rl.Cur
	}
	names := map[int32]string{}
	zombies := map[int32]uint32{}
	for _, p := range procs {
		names[p.Proc.P_pid] = unix.ByteSliceToString(p.Proc.P_comm[:])
		if p.Proc.P_stat == szomb {
			zombies[p.Eproc.Ppid]++
		}
	}
	var culprit int32
	for ppid, c := range zombies {
		if c > pc.culpritCount {
			culprit, pc.culprit, pc.culpritCount = ppid, names[ppid], c
		}
	}
	if pc.culpritCount > 0 {
		if name := appName(culprit); name != "" {
			pc.culprit = name
		}
	}
	return pc, nil
}

func providerLocalDisk(dir string) bool {
	var fs unix.Statfs_t
	return unix.Statfs(dir, &fs) == nil && uint64(fs.Flags)&unix.MNT_LOCAL != 0
}
