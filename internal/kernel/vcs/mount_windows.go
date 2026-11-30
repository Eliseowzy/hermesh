//go:build windows

package vcs

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func sameFilesystemOS(_, _ os.FileInfo) bool { return true }

func volumeRoot(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return strings.ToUpper(filepath.VolumeName(path))
	}
	p, err := windows.UTF16PtrFromString(abs)
	if err != nil {
		return strings.ToUpper(filepath.VolumeName(abs))
	}
	buf := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(p, &buf[0], uint32(len(buf))); err != nil {
		return strings.ToUpper(filepath.VolumeName(abs))
	}
	return strings.ToUpper(windows.UTF16ToString(buf))
}
