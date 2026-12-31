//go:build !windows

package tui

import "syscall"

// suspend puts the program to sleep until fg.
func suspend() { _ = syscall.Kill(0, syscall.SIGTSTP) }
