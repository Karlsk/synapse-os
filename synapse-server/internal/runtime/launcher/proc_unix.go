//go:build !windows

package launcher

import (
	"errors"
	"os/exec"
	"syscall"
)

func setProcGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func signalProcGroup(pid int, sig syscall.Signal) error {
	if pid <= 0 {
		return nil
	}
	err := syscall.Kill(-pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

func terminateProcGroup(pid int) error {
	return signalProcGroup(pid, syscall.SIGTERM)
}

func killProcGroup(pid int) error {
	return signalProcGroup(pid, syscall.SIGKILL)
}
