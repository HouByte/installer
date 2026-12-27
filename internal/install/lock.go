package install

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrStateLocked indicates that another installer lifecycle operation owns the state root.
var ErrStateLocked = errors.New("another installer operation is in progress")

type stateLock struct {
	file *os.File
}

func (e *Engine) acquireStateLock() (*stateLock, error) {
	parent := filepath.Dir(e.StateRoot)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return nil, fmt.Errorf("create state lock parent: %w", err)
	}
	path := filepath.Join(parent, "."+filepath.Base(e.StateRoot)+".lifecycle.lock")
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing symlink state lock %s", path)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("inspect state lock: %w", err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open state lock: %w", err)
	}
	if err := lockFile(file); err != nil {
		_ = file.Close()
		if errors.Is(err, errLockHeld) {
			return nil, fmt.Errorf("%w: %s", ErrStateLocked, path)
		}
		return nil, fmt.Errorf("lock state: %w", err)
	}
	return &stateLock{file: file}, nil
}

func (l *stateLock) release() error {
	if l == nil || l.file == nil {
		return nil
	}
	unlockErr := unlockFile(l.file)
	closeErr := l.file.Close()
	l.file = nil
	if unlockErr != nil {
		return unlockErr
	}
	return closeErr
}
