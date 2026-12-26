// Package protocol defines release metadata, update feeds, and checksum files shared by all products.
package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v5"

	"github.com/HouByte/installer/internal/semver"
	"github.com/HouByte/installer/schemas"
)

const SchemaVersion = 1

// Release is the canonical RELEASE.json document for one target.
type Release struct {
	SchemaVersion int            `json:"schema_version"`
	ProductID     string         `json:"product_id"`
	TargetID      string         `json:"target_id"`
	Component     string         `json:"component"`
	Version       string         `json:"version"`
	OS            string         `json:"os"`
	Arch          string         `json:"arch"`
	Package       ReleasePackage `json:"package"`
	Entrypoint    string         `json:"entrypoint"`
	Commit        CommitInfo     `json:"commit"`
	BuiltAt       string         `json:"built_at"`
	Build         *BuildInfo     `json:"build,omitempty"`
	Signing       SigningInfo    `json:"signing"`
}

type ReleasePackage struct {
	Name   string `json:"name"`
	Format string `json:"format"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type CommitInfo struct {
	SHA   string `json:"sha"`
	Short string `json:"short"`
	Date  string `json:"date"`
}

type BuildInfo struct {
	GoVersion   string `json:"go_version,omitempty"`
	NodeVersion string `json:"node_version,omitempty"`
}

type SigningInfo struct {
	Required bool `json:"required"`
	Verified bool `json:"verified"`
}

// UpdateFeed is the channel document consumed by installers.
type UpdateFeed struct {
	SchemaVersion int           `json:"schema_version"`
	ProductID     string        `json:"product_id"`
	Channel       string        `json:"channel"`
	GeneratedAt   string        `json:"generated_at"`
	Releases      []FeedRelease `json:"releases"`
}

type FeedRelease struct {
	Version    string       `json:"version"`
	ReleasedAt string       `json:"released_at"`
	Notes      string       `json:"notes,omitempty"`
	Targets    []FeedTarget `json:"targets"`
}

type FeedTarget struct {
	TargetID            string `json:"target_id"`
	OS                  string `json:"os"`
	Arch                string `json:"arch"`
	URL                 string `json:"url"`
	SHA256              string `json:"sha256"`
	Size                int64  `json:"size"`
	MinInstallerVersion string `json:"min_installer_version,omitempty"`
}

var (
	sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	shaPattern    = regexp.MustCompile(`^[0-9a-f]{40}$`)
	shortPattern  = regexp.MustCompile(`^[0-9a-f]{12}$`)
)

// Validate verifies the RELEASE.json contract, including schema constraints.
func (r Release) Validate() error {
	if r.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported release schema_version %d", r.SchemaVersion)
	}
	if r.ProductID == "" || r.TargetID == "" || r.Component == "" {
		return fmt.Errorf("product_id, target_id, and component are required")
	}
	if _, err := semver.Parse(r.Version); err != nil {
		return fmt.Errorf("release version: %w", err)
	}
	if err := validateOSArch(r.OS, r.Arch); err != nil {
		return err
	}
	if r.Package.Name == "" || strings.ContainsAny(r.Package.Name, `/\`) {
		return fmt.Errorf("package name must be a file name without path separators")
	}
	switch r.Package.Format {
	case "zip", "tar.gz":
		if !strings.HasPrefix(r.Entrypoint, "payload/") || !safeRelative(strings.TrimPrefix(r.Entrypoint, "payload/")) {
			return fmt.Errorf("entrypoint %q must be a safe path under payload/", r.Entrypoint)
		}
	case "dmg":
		if r.OS != "darwin" {
			return fmt.Errorf("dmg package requires darwin, got %q", r.OS)
		}
		if !safeRelative(r.Entrypoint) {
			return fmt.Errorf("entrypoint %q must be a safe relative path", r.Entrypoint)
		}
	case "msi":
		if r.OS != "windows" {
			return fmt.Errorf("msi package requires windows, got %q", r.OS)
		}
		if !safeRelative(r.Entrypoint) {
			return fmt.Errorf("entrypoint %q must be a safe relative path", r.Entrypoint)
		}
	default:
		return fmt.Errorf("unsupported package format %q", r.Package.Format)
	}
	if !sha256Pattern.MatchString(r.Package.SHA256) {
		return fmt.Errorf("package sha256 must be 64 lowercase hexadecimal characters")
	}
	if r.Package.Size <= 0 {
		return fmt.Errorf("package size must be positive")
	}
	if !shaPattern.MatchString(r.Commit.SHA) {
		return fmt.Errorf("commit.sha must be 40 lowercase hexadecimal characters")
	}
	if !shortPattern.MatchString(r.Commit.Short) || !strings.HasPrefix(r.Commit.SHA, r.Commit.Short) {
		return fmt.Errorf("commit.short must be the first 12 characters of commit.sha")
	}
	if strings.TrimSpace(r.Commit.Date) == "" {
		return fmt.Errorf("commit.date is required")
	}
	if _, err := time.Parse(time.RFC3339, r.BuiltAt); err != nil {
		return fmt.Errorf("built_at must be RFC3339: %w", err)
	}
	if r.Signing.Required && !r.Signing.Verified {
		return fmt.Errorf("signing is required but not verified")
	}
	return validateWithSchema("release.schema.json", r)
}

// Validate verifies the update feed contract, including schema constraints.
func (f UpdateFeed) Validate() error {
	if f.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported update feed schema_version %d", f.SchemaVersion)
	}
	if strings.TrimSpace(f.ProductID) == "" || strings.TrimSpace(f.Channel) == "" {
		return fmt.Errorf("product_id and channel are required")
	}
	if _, err := time.Parse(time.RFC3339, f.GeneratedAt); err != nil {
		return fmt.Errorf("generated_at must be RFC3339: %w", err)
	}
	if len(f.Releases) == 0 {
		return fmt.Errorf("update feed must contain at least one release")
	}
	for _, release := range f.Releases {
		if _, err := semver.Parse(release.Version); err != nil {
			return fmt.Errorf("feed release version: %w", err)
		}
		if _, err := time.Parse(time.RFC3339, release.ReleasedAt); err != nil {
			return fmt.Errorf("release %s released_at must be RFC3339: %w", release.Version, err)
		}
		if len(release.Targets) == 0 {
			return fmt.Errorf("release %s has no targets", release.Version)
		}
		for _, target := range release.Targets {
			if strings.TrimSpace(target.TargetID) == "" {
				return fmt.Errorf("feed target target_id is required")
			}
			if err := validateOSArch(target.OS, target.Arch); err != nil {
				return err
			}
			if !strings.HasPrefix(target.URL, "https://") {
				return fmt.Errorf("feed target URL must use https: %q", target.URL)
			}
			if !sha256Pattern.MatchString(target.SHA256) || target.Size <= 0 {
				return fmt.Errorf("feed target %s/%s has invalid hash or size", target.OS, target.Arch)
			}
		}
	}
	return validateWithSchema("update-feed.schema.json", f)
}

func validateOSArch(goos, arch string) error {
	switch goos {
	case "darwin", "windows", "linux":
	default:
		return fmt.Errorf("unsupported os %q", goos)
	}
	switch arch {
	case "amd64", "arm64", "universal":
	default:
		return fmt.Errorf("unsupported arch %q", arch)
	}
	if arch == "universal" && goos != "darwin" {
		return fmt.Errorf("universal architecture is only valid for darwin")
	}
	return nil
}

func safeRelative(value string) bool {
	if value == "" || strings.Contains(value, `\`) || strings.HasPrefix(value, "/") {
		return false
	}
	for _, part := range strings.Split(value, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func validateWithSchema(schemaName string, value any) error {
	schemaBytes, err := schemas.FS.ReadFile(schemaName)
	if err != nil {
		return fmt.Errorf("read embedded schema %s: %w", schemaName, err)
	}
	compiler := jsonschema.NewCompiler()
	url := "mem://" + schemaName
	if err := compiler.AddResource(url, bytes.NewReader(schemaBytes)); err != nil {
		return fmt.Errorf("load schema %s: %w", schemaName, err)
	}
	schema, err := compiler.Compile(url)
	if err != nil {
		return fmt.Errorf("compile schema %s: %w", schemaName, err)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode value for schema validation: %w", err)
	}
	var generic any
	if err := json.Unmarshal(encoded, &generic); err != nil {
		return fmt.Errorf("decode value for schema validation: %w", err)
	}
	if err := schema.Validate(generic); err != nil {
		return fmt.Errorf("%s validation failed: %w", schemaName, err)
	}
	return nil
}
