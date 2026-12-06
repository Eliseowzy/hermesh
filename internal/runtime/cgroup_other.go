//go:build !linux

package runtime

type cgroupScope struct{}

func wrapCgroup(bin string, args []string, dir string, env []string) (string, []string, *cgroupScope) {
	return bin, args, nil
}

func (*cgroupScope) oomKilled(pid int, env []string, checkSystemd bool) bool { return false }
func (*cgroupScope) markStopping()                                           {}
func (*cgroupScope) cleanup(pid int, env []string)                           {}
