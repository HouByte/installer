package install

import (
	"errors"
	"fmt"
)

const (
	ErrorCacheInvalid             = "cache_invalid"
	ErrorChecksumMismatch         = "checksum_mismatch"
	ErrorCurrentVersionRequired   = "current_version_required"
	ErrorDownloadFailed           = "download_failed"
	ErrorInstallFailed            = "install_failed"
	ErrorInstalledVersionMismatch = "installed_version_mismatch"
	ErrorInvalidCurrentVersion    = "invalid_current_version"
	ErrorPackageSize              = "package_size_mismatch"
	ErrorSignatureFailed          = "signature_failed"
	ErrorTargetMismatch           = "target_mismatch"
	ErrorUnmanagedInstallation    = "unmanaged_installation"
)

type codedError struct {
	code string
	err  error
}

func (e *codedError) Error() string { return e.err.Error() }

func (e *codedError) Unwrap() error { return e.err }

func withCode(code string, err error) error {
	if err == nil {
		return nil
	}
	var existing *codedError
	if errors.As(err, &existing) {
		return err
	}
	return &codedError{code: code, err: err}
}

func errorf(code, format string, args ...any) error {
	return withCode(code, fmt.Errorf(format, args...))
}

// ErrorCode returns the stable machine-readable code attached to an installer error.
func ErrorCode(err error) string {
	var coded *codedError
	if errors.As(err, &coded) {
		return coded.code
	}
	return ErrorInstallFailed
}
