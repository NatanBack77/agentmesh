//go:build !windows

package pipedrv

import (
	"os/exec"
	"syscall"
)

// prepare puts the agent in its own process group so killTree can end the
// whole tree (the CLI plus anything it spawned).
func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		_ = cmd.Process.Kill()
	}
}
