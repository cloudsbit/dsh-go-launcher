//go:build windows

package wsl

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// hideConsole prevents Windows from allocating a visible console window for a
// child process launched from this GUI (windowsgui) executable. Each wsl.exe
// call would otherwise pop up a cmd window for the lifetime of the process.
func hideConsole(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}
