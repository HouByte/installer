//go:build !windows

package updater

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"syscall"
	"time"
)

func waitForProcess(ctx context.Context, pid int, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	poll := time.NewTicker(50 * time.Millisecond)
	defer poll.Stop()
	for {
		gone, err := processGone(pid)
		if err != nil {
			return err
		}
		if gone {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return ErrProcessTimeout
		case <-poll.C:
		}
	}
}

func processGone(pid int) (bool, error) {
	err := syscall.Kill(pid, 0)
	if errors.Is(err, syscall.ESRCH) {
		return true, nil
	}
	if err != nil && !errors.Is(err, syscall.EPERM) {
		return false, err
	}
	// A zombie still accepts signal 0 on Linux, but it can no longer touch files.
	if runtime.GOOS == "linux" {
		data, readErr := os.ReadFile("/proc/" + itoa(pid) + "/stat")
		if errors.Is(readErr, os.ErrNotExist) {
			return true, nil
		}
		if readErr == nil {
			if closeParen := strings.LastIndexByte(string(data), ')'); closeParen >= 0 && closeParen+2 < len(data) {
				switch data[closeParen+2] {
				case 'Z', 'X':
					return true, nil
				}
			}
		}
	}
	return false, nil
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	var buffer [20]byte
	index := len(buffer)
	for value > 0 {
		index--
		buffer[index] = byte('0' + value%10)
		value /= 10
	}
	return string(buffer[index:])
}
