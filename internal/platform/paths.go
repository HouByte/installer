// Package platform resolves product-owned filesystem locations without product-specific logic.
package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ExpandPath expands ~ and ${NAME} / ${NAME:-default} markers, then requires an absolute path.
func ExpandPath(value, home string, getenv func(string) string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("path is empty")
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	expanded, err := expandVars(value, getenv)
	if err != nil {
		return "", err
	}
	if expanded == "~" {
		if home == "" {
			return "", fmt.Errorf("cannot expand ~ because the home directory is unknown")
		}
		expanded = home
	} else if strings.HasPrefix(expanded, "~/") || strings.HasPrefix(expanded, `~\`) {
		if home == "" {
			return "", fmt.Errorf("cannot expand ~ because the home directory is unknown")
		}
		expanded = filepath.Join(home, expanded[2:])
	}
	expanded = filepath.FromSlash(expanded)
	if !filepath.IsAbs(expanded) {
		return "", fmt.Errorf("path %q is not absolute after expansion", expanded)
	}
	return filepath.Clean(expanded), nil
}

func expandVars(input string, getenv func(string) string) (string, error) {
	var out strings.Builder
	for i := 0; i < len(input); {
		if input[i] != '$' || i+1 >= len(input) || input[i+1] != '{' {
			out.WriteByte(input[i])
			i++
			continue
		}
		end := strings.IndexByte(input[i+2:], '}')
		if end < 0 {
			return "", fmt.Errorf("unterminated variable expression in %q", input)
		}
		expr := input[i+2 : i+2+end]
		if expr == "" {
			return "", fmt.Errorf("empty variable expression in %q", input)
		}
		name, fallback, hasFallback := strings.Cut(expr, ":-")
		if !validEnvName(name) {
			return "", fmt.Errorf("invalid variable name %q in %q", name, input)
		}
		value := getenv(name)
		if value == "" {
			if !hasFallback {
				return "", fmt.Errorf("environment variable %s is required by path %q", name, input)
			}
			value = fallback
		}
		out.WriteString(value)
		i += 2 + end + 1
	}
	return out.String(), nil
}

func validEnvName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '_' || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

// StateRoot returns the per-product installer state directory for the requested OS.
func StateRoot(productID, goos, home string, getenv func(string) string) (string, error) {
	if productID == "" {
		return "", fmt.Errorf("product id is empty")
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
	}
	var root string
	switch goos {
	case "darwin":
		root = filepath.Join(home, "Library", "Application Support", "installer", "state", productID)
	case "windows":
		base := getenv("LOCALAPPDATA")
		if base == "" {
			base = filepath.Join(home, "AppData", "Local")
		}
		root = filepath.Join(base, "installer", "state", productID)
	case "linux":
		base := getenv("XDG_STATE_HOME")
		if base == "" {
			base = filepath.Join(home, ".local", "state")
		}
		root = filepath.Join(base, "installer", productID)
	default:
		return "", fmt.Errorf("unsupported operating system %q", goos)
	}
	return filepath.Clean(root), nil
}

// DefaultStateRoot returns the state root for the running platform.
func DefaultStateRoot(productID string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return StateRoot(productID, runtime.GOOS, home, os.Getenv)
}
