package update

import (
	"os/exec"
	"path/filepath"
	"strings"
)

func detectDesktopApp(exe string) (appPath string, managed bool) {
	if idx := strings.Index(exe, ".app/Contents/"); idx > 0 {
		appPath = exe[:idx+4]
		if !strings.HasPrefix(appPath, "/Volumes/") && dirProbeWritable(filepath.Dir(appPath)) {
			return appPath, true
		}
		return "", true
	}
	return "", false
}

func launchDesktopApp(appPath string) error {
	if appPath == "" {
		return nil
	}
	return exec.Command("open", "-gj", "-a", appPath, "--args", "--login").Run()
}
