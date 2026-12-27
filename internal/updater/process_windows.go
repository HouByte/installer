//go:build windows

package updater

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
)

func waitForProcess(ctx context.Context, pid int, timeout time.Duration) error {
	process, err := os.FindProcess(pid)
	if err != nil {
		if errors.Is(err, syscall.Errno(87)) {
			return nil
		}
		return err
	}
	done := make(chan error, 1)
	go func() {
		_, err := process.Wait()
		done <- err
	}()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	select {
	case err := <-done:
		if errors.Is(err, os.ErrProcessDone) {
			return nil
		}
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-deadline.C:
		return ErrProcessTimeout
	}
}
