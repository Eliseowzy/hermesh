package main

import (
	"os/exec"
	"syscall"
)

// shellCommand runs a scripted tool's command line.
// Pass the command line verbatim via SysProcAttr.CmdLine with /s so Go does not
// escape inner double quotes (which cmd.exe does not unescape).
func shellCommand(line string) *exec.Cmd {
	c := exec.Command("cmd.exe")
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /s /c "` + line + `"`}
	return c
}
