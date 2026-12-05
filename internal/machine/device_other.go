//go:build !darwin

package machine

import (
	"os"
	"runtime"
)

func detectHostDevice() (string, string) {
	if runtime.GOOS == "linux" {
		for _, p := range []string{"/etc/os-release", "/usr/lib/os-release"} {
			if b, err := os.ReadFile(p); err == nil {
				return classifyDevice(runtime.GOOS, parseOSRelease(string(b)), "")
			}
		}
	}
	return classifyDevice(runtime.GOOS, "", "")
}
