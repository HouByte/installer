package protocol

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/HouByte/installer/internal/archive"
)

// Checksums maps a relative slash-separated path to its SHA-256 digest.
type Checksums map[string]string

// ParseChecksums parses a strict SHA256SUMS document.
func ParseChecksums(data []byte) (Checksums, error) {
	checksums := make(Checksums)
	scanner := bufio.NewScanner(bytes.NewReader(data))
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := scanner.Text()
		if line == "" {
			return nil, fmt.Errorf("SHA256SUMS line %d is empty", lineNumber)
		}
		if len(line) < 67 || line[64:66] != "  " {
			return nil, fmt.Errorf("SHA256SUMS line %d has invalid format", lineNumber)
		}
		hash := line[:64]
		name := line[66:]
		if !sha256Pattern.MatchString(hash) {
			return nil, fmt.Errorf("SHA256SUMS line %d has invalid sha256", lineNumber)
		}
		if !safeRelative(name) {
			return nil, fmt.Errorf("SHA256SUMS line %d has unsafe path %q", lineNumber, name)
		}
		if _, exists := checksums[name]; exists {
			return nil, fmt.Errorf("SHA256SUMS line %d duplicates %q", lineNumber, name)
		}
		checksums[name] = hash
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan SHA256SUMS: %w", err)
	}
	if len(checksums) == 0 {
		return nil, fmt.Errorf("SHA256SUMS is empty")
	}
	return checksums, nil
}

// FormatChecksums renders sorted SHA256SUMS content.
func FormatChecksums(checksums Checksums) []byte {
	keys := make([]string, 0, len(checksums))
	for key := range checksums {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var out strings.Builder
	for _, key := range keys {
		fmt.Fprintf(&out, "%s  %s\n", checksums[key], key)
	}
	return []byte(out.String())
}

// VerifyChecksums verifies every entry in a parsed SHA256SUMS document under root.
func VerifyChecksums(root string, checksums Checksums) error {
	for relative, expected := range checksums {
		target := filepath.Join(root, filepath.FromSlash(relative))
		info, err := os.Lstat(target)
		if err != nil {
			return fmt.Errorf("checksum entry %s: %w", relative, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("checksum entry %s is not a regular file", relative)
		}
		actual, err := archive.HashFile(target)
		if err != nil {
			return fmt.Errorf("checksum entry %s: %w", relative, err)
		}
		if actual != expected {
			return fmt.Errorf("checksum mismatch for %s: expected %s, got %s", relative, expected, actual)
		}
	}
	return nil
}

// WriteChecksums writes a sorted SHA256SUMS file with private permissions.
func WriteChecksums(path string, checksums Checksums) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create checksum parent directory: %w", err)
	}
	if err := os.WriteFile(path, FormatChecksums(checksums), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
