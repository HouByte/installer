//go:build !windows

package updater

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
)

func startDetached(path string) error {
	command := exec.Command(path)
	if runtime.GOOS == "darwin" {
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("inspect relaunch target: %w", err)
		}
		if info.IsDir() && strings.HasSuffix(path, ".app") {
			command = exec.Command("open", "-na", path)
		}
	}
	command.Stdin = nil
	command.Stdout = nil
	command.Stderr = nil
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		return fmt.Errorf("start relaunch target %s: %w", path, err)
	}
	if err := command.Process.Release(); err != nil {
		return fmt.Errorf("detach relaunched process: %w", err)
	}
	return nil
}
