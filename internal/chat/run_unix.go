//go:build !windows

package chat

import (
	"os/exec"
	"syscall"
)

func shell(line string) *exec.Cmd {
	c := exec.Command("/bin/sh", "-c", line)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // no way to the terminal, and one group to stop
	return c
}

func kill(c *exec.Cmd) { _ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
