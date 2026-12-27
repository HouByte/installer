package protocol

import (
	"fmt"
	"strings"
	"time"

	"github.com/HouByte/installer/internal/semver"
)

const PreparedReleaseKind = "prepared-release"

// PreparedRelease binds an already cached and verified package to one manifest target.
type PreparedRelease struct {
	SchemaVersion int    `json:"schema_version"`
	Kind          string `json:"kind"`
	ProductID     string `json:"product_id"`
	TargetID      string `json:"target_id"`
	Version       string `json:"version"`
	Channel       string `json:"channel"`
	ArchiveSHA256 string `json:"archive_sha256"`
	ArchiveSize   int64  `json:"archive_size,omitempty"`
	PreparedAt    string `json:"prepared_at"`
}

// Validate verifies the prepared-release contract, including schema constraints.
func (p PreparedRelease) Validate() error {
	if p.SchemaVersion != SchemaVersion || p.Kind != PreparedReleaseKind {
		return fmt.Errorf("unsupported prepared release schema or kind")
	}
	if p.ProductID == "" || p.TargetID == "" || p.Channel == "" {
		return fmt.Errorf("product_id, target_id, and channel are required")
	}
	if _, err := semver.Parse(p.Version); err != nil {
		return fmt.Errorf("prepared version: %w", err)
	}
	if !sha256Pattern.MatchString(p.ArchiveSHA256) {
		return fmt.Errorf("archive_sha256 must be 64 lowercase hexadecimal characters")
	}
	if p.ArchiveSize < 0 {
		return fmt.Errorf("archive_size must not be negative")
	}
	if _, err := time.Parse(time.RFC3339, p.PreparedAt); err != nil {
		return fmt.Errorf("prepared_at must be RFC3339: %w", err)
	}
	return validateWithSchema("prepared-release.schema.json", p)
}

// UpdateEvent is one compact NDJSON helper event.
type UpdateEvent struct {
	Event          string `json:"event"`
	Version        string `json:"version,omitempty"`
	CurrentVersion string `json:"current_version,omitempty"`
	Channel        string `json:"channel,omitempty"`
	Phase          string `json:"phase,omitempty"`
	Downloaded     int64  `json:"downloaded,omitempty"`
	Total          int64  `json:"total,omitempty"`
	Release        string `json:"release,omitempty"`
	SHA256         string `json:"sha256,omitempty"`
	Code           string `json:"code,omitempty"`
	Message        string `json:"message,omitempty"`
}

// Validate verifies one helper event contract.
func (e UpdateEvent) Validate() error {
	return validateWithSchema("update-event.schema.json", e)
}

// UpdateResultError describes why an update or relaunch failed.
type UpdateResultError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// UpdateResult is written for the next application launch to consume.
type UpdateResult struct {
	SchemaVersion   int                `json:"schema_version"`
	ProductID       string             `json:"product_id,omitempty"`
	TargetID        string             `json:"target_id,omitempty"`
	Version         string             `json:"version"`
	Status          string             `json:"status"`
	PreviousVersion string             `json:"previous_version"`
	At              string             `json:"at"`
	Error           *UpdateResultError `json:"error,omitempty"`
	RelaunchError   *UpdateResultError `json:"relaunch_error,omitempty"`
}

// Validate verifies an update-result contract.
func (r UpdateResult) Validate() error {
	if r.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported update result schema_version %d", r.SchemaVersion)
	}
	if strings.TrimSpace(r.Version) == "" {
		return fmt.Errorf("version is required")
	}
	switch r.Status {
	case "updated":
		if r.Error != nil || r.RelaunchError != nil {
			return fmt.Errorf("updated result must not include an error")
		}
	case "failed", "relaunch_failed":
		if r.Error == nil || r.Error.Code == "" || r.Error.Message == "" {
			return fmt.Errorf("failed result requires an error code and message")
		}
		if r.Status == "relaunch_failed" && r.RelaunchError != nil {
			return fmt.Errorf("relaunch_failed result must use error for the launch failure")
		}
	default:
		return fmt.Errorf("unsupported update result status %q", r.Status)
	}
	if r.RelaunchError != nil && (r.Status != "failed" || r.RelaunchError.Code == "" || r.RelaunchError.Message == "") {
		return fmt.Errorf("relaunch_error requires a failed result, code, and message")
	}
	if _, err := time.Parse(time.RFC3339, r.At); err != nil {
		return fmt.Errorf("result at must be RFC3339: %w", err)
	}
	return validateWithSchema("update-result.schema.json", r)
}
