package install

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/HouByte/installer/internal/archive"
	"github.com/HouByte/installer/internal/manifest"
)

// extractDMG mounts a dmg read-only and copies the declared entry into payloadStage.
func (e *Engine) extractDMG(ctx context.Context, dmgPath string, target *manifest.Target, payloadStage string) error {
	if e.Exec == nil && runtime.GOOS != "darwin" {
		return fmt.Errorf("dmg packages can only be installed on macOS")
	}
	if err := os.MkdirAll(payloadStage, 0o700); err != nil {
		return fmt.Errorf("create dmg payload stage: %w", err)
	}
	mount, err := os.MkdirTemp("", "installer-dmg-mount-")
	if err != nil {
		return fmt.Errorf("create dmg mount point: %w", err)
	}
	defer os.RemoveAll(mount)
	code, err := e.runTool(ctx, "", nil, "hdiutil", "attach", "-nobrowse", "-readonly", "-mountpoint", mount, dmgPath)
	if err != nil {
		return fmt.Errorf("mount dmg: %w", err)
	}
	if code != 0 {
		_, _ = e.runTool(ctx, "", nil, "hdiutil", "detach", "-force", mount)
		return fmt.Errorf("mount dmg: hdiutil attach exited with code %d", code)
	}
	detach := func() error {
		code, err := e.runTool(ctx, "", nil, "hdiutil", "detach", mount)
		if err != nil {
			return fmt.Errorf("unmount dmg: %w", err)
		}
		if code == 0 {
			return nil
		}
		forceCode, forceErr := e.runTool(ctx, "", nil, "hdiutil", "detach", "-force", mount)
		if forceErr != nil {
			return fmt.Errorf("unmount dmg: %w", forceErr)
		}
		if forceCode != 0 {
			return fmt.Errorf("unmount dmg: hdiutil detach exited with code %d", code)
		}
		return nil
	}
	attached := true
	defer func() {
		if attached {
			_ = detach()
		}
	}()
	if target.Signing != nil && target.Signing.Verify == "notarized" {
		code, err := e.runTool(ctx, "", nil, "xcrun", "stapler", "validate", dmgPath)
		if err != nil {
			return fmt.Errorf("notarization verification: %w", err)
		}
		if code != 0 {
			return fmt.Errorf("notarization verification failed for dmg package: stapler exited with code %d", code)
		}
	}

	source, err := joinUnder(mount, target.Package.Entry)
	if err != nil {
		return fmt.Errorf("dmg entry %q: %w", target.Package.Entry, err)
	}
	info, err := os.Lstat(source)
	if err != nil {
		return fmt.Errorf("dmg entry %q is missing: %w", target.Package.Entry, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("dmg entry %q is a symlink", target.Package.Entry)
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return fmt.Errorf("dmg entry %q has unsupported file type", target.Package.Entry)
	}
	destination, err := joinUnder(payloadStage, target.Package.Entry)
	if err != nil {
		return fmt.Errorf("dmg entry %q: %w", target.Package.Entry, err)
	}
	if err := archive.CopyTree(source, destination); err != nil {
		return fmt.Errorf("copy dmg entry %q: %w", target.Package.Entry, err)
	}
	if err := detach(); err != nil {
		return err
	}
	attached = false
	return nil
}

func joinUnder(root, relative string) (string, error) {
	if relative == "" || filepath.IsAbs(relative) || strings.ContainsRune(relative, '\x00') {
		return "", fmt.Errorf("invalid relative path %q", relative)
	}
	clean := filepath.Clean(filepath.FromSlash(relative))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("relative path %q escapes its root", relative)
	}
	joined := filepath.Join(root, clean)
	rel, err := filepath.Rel(root, joined)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("relative path %q escapes its root", relative)
	}
	return joined, nil
}
