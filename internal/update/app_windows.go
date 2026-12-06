package update

import (
	"os"
	"os/exec"
	"path/filepath"
)

func detectDesktopApp(string) (appPath string, managed bool) {
	appRoot := filepath.Join(os.Getenv("LOCALAPPDATA"), "HermeshApp")
	if _, err := os.Stat(filepath.Join(appRoot, "Update.exe")); err == nil {
		stub := filepath.Join(appRoot, "Hermesh.exe")
		if _, err := os.Stat(stub); err == nil {
			return stub, true
		}
		return "", true
	}
	return "", false
}

func launchDesktopApp(appPath string) error {
	if appPath == "" {
		return nil
	}
	cmd := exec.Command(appPath, "--hermesh-at-login")
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
