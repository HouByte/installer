package updater

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/HouByte/installer/internal/protocol"
)

// WriteResult validates and atomically writes an update result.
func WriteResult(path string, result protocol.UpdateResult) error {
	if err := result.Validate(); err != nil {
		return fmt.Errorf("validate update result: %w", err)
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return fmt.Errorf("encode update result: %w", err)
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create update result directory: %w", err)
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".update-result-*")
	if err != nil {
		return fmt.Errorf("create update result temp file: %w", err)
	}
	temp := file.Name()
	defer os.Remove(temp)
	if err := file.Chmod(0o600); err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("write update result: %w", err)
	}
	if err := os.Rename(temp, path); err != nil {
		return fmt.Errorf("commit update result: %w", err)
	}
	return nil
}

// ResultTime returns the timestamp format used in update results.
func ResultTime() string {
	return time.Now().UTC().Format(time.RFC3339)
}
