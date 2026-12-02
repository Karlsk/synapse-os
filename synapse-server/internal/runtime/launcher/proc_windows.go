//go:build windows

package launcher

import (
	"errors"
	"os"
	"os/exec"
)

func setProcGroup(_ *exec.Cmd) {}

func terminateProcGroup(pid int) error {
	return killProcGroup(pid)
}

func killProcGroup(pid int) error {
	if pid <= 0 {
		return nil
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return nil
	}
	if err := p.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}
