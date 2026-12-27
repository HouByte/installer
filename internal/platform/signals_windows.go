//go:build windows

package platform

// IgnoreBrokenPipe is a no-op because Windows does not use SIGPIPE.
func IgnoreBrokenPipe() {}
