//go:build unix

package vcs

import (
	"os"
	"syscall"
)

func sameFilesystemOS(a, b os.FileInfo) bool {
	sa, okA := a.Sys().(*syscall.Stat_t)
	sb, okB := b.Sys().(*syscall.Stat_t)
	if !okA || !okB {
		return true
	}
	return sa.Dev == sb.Dev
}

func volumeRoot(string) string { return "" }
