package protocol

import (
	"strings"
	"testing"
)

func validPrepared() PreparedRelease {
	return PreparedRelease{
		SchemaVersion: SchemaVersion,
		Kind:          PreparedReleaseKind,
		ProductID:     "demo",
		TargetID:      "linux-amd64",
		Version:       "2.0.0",
		Channel:       "stable",
		ArchiveSHA256: strings.Repeat("a", 64),
		ArchiveSize:   42,
		PreparedAt:    "2026-12-27T01:02:03Z",
	}
}

func TestPreparedReleaseValidation(t *testing.T) {
	prepared := validPrepared()
	if err := prepared.Validate(); err != nil {
		t.Fatalf("valid prepared release: %v", err)
	}
	prepared.ArchiveSize = 0
	if err := prepared.Validate(); err != nil {
		t.Fatalf("optional archive size: %v", err)
	}
	prepared.ArchiveSHA256 = strings.Repeat("A", 64)
	if err := prepared.Validate(); err == nil {
		t.Fatal("expected uppercase archive hash to fail")
	}
}

func TestUpdateEventValidation(t *testing.T) {
	valid := UpdateEvent{Event: "update.progress", Phase: "downloading", Downloaded: 10, Total: 20}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid event: %v", err)
	}
	invalid := UpdateEvent{Event: "update.progress", Phase: "invented"}
	if err := invalid.Validate(); err == nil {
		t.Fatal("expected unknown phase to fail")
	}
}

func TestUpdateNotAvailableEventValidation(t *testing.T) {
	event := UpdateEvent{Event: "update.not_available", Version: "2.0.0", CurrentVersion: "2.0.0", Channel: "stable"}
	if err := event.Validate(); err != nil {
		t.Fatalf("update.not_available event: %v", err)
	}
}

func TestUpdateResultValidation(t *testing.T) {
	result := UpdateResult{
		SchemaVersion:   SchemaVersion,
		ProductID:       "demo",
		TargetID:        "linux-amd64",
		Version:         "2.0.0",
		Status:          "updated",
		PreviousVersion: "1.0.0",
		At:              "2026-12-27T01:02:03Z",
	}
	if err := result.Validate(); err != nil {
		t.Fatalf("valid result: %v", err)
	}
	result.Status = "failed"
	if err := result.Validate(); err == nil {
		t.Fatal("expected failed result without error details to fail")
	}
	result.Error = &UpdateResultError{Code: "process_timeout", Message: "timed out"}
	if err := result.Validate(); err != nil {
		t.Fatalf("failed result with details: %v", err)
	}
	result.RelaunchError = &UpdateResultError{Code: "previous_relaunch_failed", Message: "launcher failed"}
	if err := result.Validate(); err != nil {
		t.Fatalf("failed result with secondary relaunch error: %v", err)
	}
}
