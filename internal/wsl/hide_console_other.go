//go:build !windows

package wsl

import "os/exec"

// hideConsole is a no-op off Windows; wsl.exe console behaviour only applies
// to the Windows GUI executable.
func hideConsole(cmd *exec.Cmd) {}
