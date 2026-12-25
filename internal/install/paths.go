package install

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func validateOwnedPaths(installRoot, dataDir, stateRoot, home string) error {
	for label, value := range map[string]string{
		"install root":   installRoot,
		"data directory": dataDir,
		"state root":     stateRoot,
	} {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("%s is empty", label)
		}
		if !filepath.IsAbs(value) {
			return fmt.Errorf("%s %q is not absolute", label, value)
		}
	}
	if isVolumeRoot(installRoot) || isVolumeRoot(dataDir) || isVolumeRoot(stateRoot) {
		return fmt.Errorf("installer refuses to manage a filesystem root")
	}
	if home != "" {
		cleanHome := filepath.Clean(home)
		if samePath(installRoot, cleanHome) || containsPath(installRoot, cleanHome) {
			return fmt.Errorf("install root %s would contain the user home directory", installRoot)
		}
		if samePath(dataDir, cleanHome) || containsPath(dataDir, cleanHome) {
			return fmt.Errorf("data directory %s would contain the user home directory", dataDir)
		}
	}
	if pathsOverlap(installRoot, stateRoot) {
		return fmt.Errorf("install root %s overlaps state root %s", installRoot, stateRoot)
	}
	if pathsOverlap(dataDir, stateRoot) {
		return fmt.Errorf("data directory %s overlaps state root %s", dataDir, stateRoot)
	}
	if pathsOverlap(installRoot, dataDir) {
		return fmt.Errorf("install root %s overlaps data directory %s", installRoot, dataDir)
	}
	return nil
}

func pathsOverlap(a, b string) bool {
	return samePath(a, b) || containsPath(a, b) || containsPath(b, a)
}

func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

func containsPath(root, child string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(child))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

func isVolumeRoot(path string) bool {
	clean := filepath.Clean(path)
	volume := filepath.VolumeName(clean)
	remainder := strings.TrimPrefix(clean, volume)
	return remainder == "" || remainder == string(filepath.Separator)
}

func validateTransactionPaths(installRoot, staging, backup, stateRoot string) error {
	if samePath(installRoot, staging) || samePath(installRoot, backup) || samePath(staging, backup) {
		return fmt.Errorf("transaction paths must be distinct")
	}
	if filepath.Dir(staging) != filepath.Dir(installRoot) {
		return fmt.Errorf("staging path %s must be beside install root %s", staging, installRoot)
	}
	base := "." + filepath.Base(installRoot) + ".installer-"
	if !strings.HasPrefix(filepath.Base(staging), base+"new-") {
		return fmt.Errorf("unexpected staging path %s", staging)
	}
	if backup != "" && !strings.HasPrefix(filepath.Base(backup), base+"old-") {
		return fmt.Errorf("unexpected backup path %s", backup)
	}
	if pathsOverlap(installRoot, stateRoot) || pathsOverlap(staging, stateRoot) || (backup != "" && pathsOverlap(backup, stateRoot)) {
		return fmt.Errorf("transaction paths must not overlap state root")
	}
	return nil
}

func ensureNotSymlink(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink at %s", path)
	}
	return nil
}
