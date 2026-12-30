//go:build !windows

// Package proc starts helper programs.
package proc

import "os/exec"

// HideWindow keeps a console window from flashing up for each command.
func HideWindow(*exec.Cmd) {}
