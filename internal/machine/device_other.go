//go:build !darwin

package machine

import "runtime"

func detectHostDevice() (string, string) {
	return classifyDevice(runtime.GOOS, "", "")
}
