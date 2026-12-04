//go:build !linux

package runtime

func wrapCgroup(bin string, args []string, dir string, env []string) (string, []string) {
	return bin, args
}
