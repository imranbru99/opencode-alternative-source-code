package chat

import (
	"os/exec"
	"strconv"
	"syscall"
)

func shell(line string) *exec.Cmd {
	c := exec.Command("cmd.exe")
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /s /c "` + line + `"`, HideWindow: true, CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
	return c
}

func kill(c *exec.Cmd) {
	_ = exec.Command("taskkill", "/t", "/f", "/pid", strconv.Itoa(c.Process.Pid)).Run()
	_ = c.Process.Kill()
}
