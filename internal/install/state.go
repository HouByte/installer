package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/HouByte/installer/internal/semver"
)

const stateSchemaVersion = 1

// ErrNotInstalled indicates that no committed installation state exists.
var ErrNotInstalled = errors.New("product is not installed")

// VersionRecord points at an immutable verified payload in the local cache.
type VersionRecord struct {
	Version       string `json:"version"`
	ArchiveSHA256 string `json:"archive_sha256"`
	PackageName   string `json:"package_name"`
	Format        string `json:"format"`
	InstalledAt   string `json:"installed_at"`
}

// State is the committed installation state for one product.
type State struct {
	SchemaVersion   int            `json:"schema_version"`
	ProductID       string         `json:"product_id"`
	TargetID        string         `json:"target_id"`
	OS              string         `json:"os"`
	Arch            string         `json:"arch"`
	Current         VersionRecord  `json:"current"`
	Previous        *VersionRecord `json:"previous,omitempty"`
	LastTransaction string         `json:"last_transaction_id"`
	UpdatedAt       string         `json:"updated_at"`
}

// Journal describes an in-flight staged replacement.
type Journal struct {
	SchemaVersion  int    `json:"schema_version"`
	Kind           string `json:"kind"`
	ID             string `json:"id"`
	ProductID      string `json:"product_id"`
	TargetID       string `json:"target_id"`
	InstallRoot    string `json:"install_root"`
	StagingPath    string `json:"staging_path"`
	BackupPath     string `json:"backup_path,omitempty"`
	TrashPath      string `json:"trash_path,omitempty"`
	Phase          string `json:"phase"`
	HadPrevious    bool   `json:"had_previous"`
	CommittedState State  `json:"committed_state"`
}

type cacheRecord struct {
	Version       string `json:"version"`
	TargetID      string `json:"target_id"`
	ArchiveSHA256 string `json:"archive_sha256"`
	PackageName   string `json:"package_name"`
	Format        string `json:"format"`
}

func statePath(stateRoot string) string {
	return filepath.Join(stateRoot, "state.json")
}

func journalPath(stateRoot string) string {
	return filepath.Join(stateRoot, "journal.json")
}

func readState(stateRoot string) (*State, error) {
	data, err := os.ReadFile(statePath(stateRoot))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotInstalled
		}
		return nil, fmt.Errorf("read state: %w", err)
	}
	var state State
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("decode state: %w", err)
	}
	if err := validateState(&state); err != nil {
		return nil, err
	}
	return &state, nil
}

func validateState(state *State) error {
	if state.SchemaVersion != stateSchemaVersion {
		return fmt.Errorf("unsupported state schema_version %d", state.SchemaVersion)
	}
	if state.ProductID == "" || state.TargetID == "" || state.LastTransaction == "" {
		return fmt.Errorf("state is missing required identity fields")
	}
	if err := validateVersionRecord(state.Current); err != nil {
		return fmt.Errorf("state current: %w", err)
	}
	if state.Previous != nil {
		if err := validateVersionRecord(*state.Previous); err != nil {
			return fmt.Errorf("state previous: %w", err)
		}
	}
	return nil
}

func validateVersionRecord(record VersionRecord) error {
	if _, err := semver.Parse(record.Version); err != nil {
		return fmt.Errorf("invalid version: %w", err)
	}
	if len(record.ArchiveSHA256) != 64 {
		return fmt.Errorf("invalid archive sha256")
	}
	if record.PackageName == "" || record.Format == "" {
		return fmt.Errorf("package name and format are required")
	}
	switch record.Format {
	case "zip", "tar.gz", "dmg", "msi":
	default:
		return fmt.Errorf("unsupported package format %q", record.Format)
	}
	return nil
}

func writeState(stateRoot string, state State) error {
	if err := validateState(&state); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	data = append(data, '\n')
	if err := writeFileAtomic(statePath(stateRoot), data, 0o600); err != nil {
		return fmt.Errorf("write state: %w", err)
	}
	return nil
}

func writeJournal(stateRoot string, journal Journal) error {
	journal.SchemaVersion = stateSchemaVersion
	data, err := json.MarshalIndent(journal, "", "  ")
	if err != nil {
		return fmt.Errorf("encode journal: %w", err)
	}
	data = append(data, '\n')
	if err := writeFileAtomic(journalPath(stateRoot), data, 0o600); err != nil {
		return fmt.Errorf("write journal: %w", err)
	}
	return nil
}

func readJournal(stateRoot string) (*Journal, error) {
	data, err := os.ReadFile(journalPath(stateRoot))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read journal: %w", err)
	}
	var journal Journal
	if err := json.Unmarshal(data, &journal); err != nil {
		return nil, fmt.Errorf("decode journal: %w", err)
	}
	if journal.SchemaVersion != stateSchemaVersion {
		return nil, fmt.Errorf("unsupported journal schema_version %d", journal.SchemaVersion)
	}
	return &journal, nil
}

func removeJournal(stateRoot string) error {
	if err := os.Remove(journalPath(stateRoot)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove journal: %w", err)
	}
	return nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".atomic-*")
	if err != nil {
		return err
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	if err := file.Chmod(mode); err != nil {
		file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return nil
}

func nowString() string {
	return time.Now().UTC().Format(time.RFC3339)
}
