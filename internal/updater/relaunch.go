package updater

import (
	"fmt"
	"os"
	"path/filepath"
)

// ValidateRelaunchPath verifies that a detached relaunch target can exist at the supplied absolute path.
func ValidateRelaunchPath(path string) error {
	if path == "" {
		return fmt.Errorf("relaunch path is empty")
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("relaunch path %q is not absolute", path)
	}
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("inspect relaunch path %s: %w", path, err)
	}
	return nil
}

// Relaunch starts the replacement application and detaches it from the helper.
func Relaunch(path string) error {
	if err := ValidateRelaunchPath(path); err != nil {
		return err
	}
	return startDetached(path)
}
