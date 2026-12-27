// Package updater coordinates detached update helpers with application processes.
package updater

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrProcessTimeout means the application did not exit before the helper deadline.
var ErrProcessTimeout = errors.New("timed out waiting for application process to exit")

// WaitForExit waits until pid no longer exists or timeout expires.
func WaitForExit(ctx context.Context, pid int, timeout time.Duration) error {
	if pid <= 0 {
		return fmt.Errorf("wait pid must be positive")
	}
	if timeout <= 0 {
		return fmt.Errorf("wait timeout must be positive")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return waitForProcess(ctx, pid, timeout)
}
