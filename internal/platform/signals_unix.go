//go:build !windows

package platform

import (
	"os/signal"
	"syscall"
)

// IgnoreBrokenPipe keeps a detached helper alive after its parent closes the event pipe.
func IgnoreBrokenPipe() {
	signal.Ignore(syscall.SIGPIPE)
}
