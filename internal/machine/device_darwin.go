//go:build darwin

package machine

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

func detectHostDevice() (string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var productName string
	if out, err := exec.CommandContext(ctx, "ioreg", "-r", "-d1", "-n", "product").Output(); err == nil {
		productName = parseIORegProductName(string(out))
	}

	var hwModel string
	if out, err := exec.CommandContext(ctx, "sysctl", "-n", "hw.model").Output(); err == nil {
		hwModel = strings.TrimSpace(string(out))
	}

	return classifyDevice(runtime.GOOS, productName, hwModel)
}
