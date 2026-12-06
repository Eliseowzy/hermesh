//go:build !darwin && !windows

package update

func detectDesktopApp(string) (string, bool) { return "", false }

func launchDesktopApp(string) error { return nil }
