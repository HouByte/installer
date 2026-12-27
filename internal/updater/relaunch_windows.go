//go:build windows

package updater

import (
	"fmt"
	"os/exec"
	"syscall"
)

const detachedProcess = 0x00000008

func startDetached(path string) error {
	command := exec.Command(path)
	command.Stdin = nil
	command.Stdout = nil
	command.Stderr = nil
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | detachedProcess}
	if err := command.Start(); err != nil {
		return fmt.Errorf("start relaunch target %s: %w", path, err)
	}
	if err := command.Process.Release(); err != nil {
		return fmt.Errorf("detach relaunched process: %w", err)
	}
	return nil
}
