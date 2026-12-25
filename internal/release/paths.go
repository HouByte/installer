package release

import (
	"fmt"
	"path/filepath"
	"strings"
)

func secureJoin(root, relative string) (string, error) {
	if relative == "" {
		return "", fmt.Errorf("relative path is empty")
	}
	if filepath.IsAbs(relative) {
		return "", fmt.Errorf("path %q is absolute", relative)
	}
	clean := filepath.Clean(relative)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes its root", relative)
	}
	target := filepath.Join(root, clean)
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("path %q escapes its root", relative)
	}
	return target, nil
}

func secureExistingJoin(root, relative string) (string, error) {
	target, err := secureJoin(root, relative)
	if err != nil {
		return "", err
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolve root %s: %w", root, err)
	}
	resolvedTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(resolvedRoot, resolvedTarget)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("path %q resolves outside its root", relative)
	}
	return resolvedTarget, nil
}
