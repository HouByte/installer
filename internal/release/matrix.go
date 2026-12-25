// Package release builds, finalizes, and verifies manifest-driven release artifacts.
package release

import (
	"fmt"
	"strings"

	"github.com/HouByte/installer/internal/manifest"
	"github.com/HouByte/installer/internal/semver"
)

// MatrixEntry is one row of the manifest-derived CI build matrix.
type MatrixEntry struct {
	ID          string   `json:"id"`
	OS          string   `json:"os"`
	Arch        string   `json:"arch"`
	Runner      string   `json:"runner"`
	Component   string   `json:"component"`
	Toolchains  []string `json:"toolchains,omitempty"`
	GoVersion   string   `json:"go_version,omitempty"`
	NodeVersion string   `json:"node_version,omitempty"`
	Format      string   `json:"format"`
	Artifact    string   `json:"artifact"`
}

// Matrix derives build jobs from the product manifest.
func Matrix(m *manifest.Manifest, version string) ([]MatrixEntry, error) {
	if version == "" {
		return nil, fmt.Errorf("version is required")
	}
	if _, err := semver.Parse(version); err != nil {
		return nil, fmt.Errorf("version %q: %w", version, err)
	}
	entries := make([]MatrixEntry, 0, len(m.Targets))
	for i := range m.Targets {
		target := &m.Targets[i]
		rendered, err := manifest.RenderTemplate(target.Package.Artifact, manifest.TemplateVars(m, target, version))
		if err != nil {
			return nil, fmt.Errorf("target %s artifact: %w", target.ID, err)
		}
		entry := MatrixEntry{
			ID:         target.ID,
			OS:         target.OS,
			Arch:       target.Arch,
			Runner:     target.Build.Runner,
			Component:  target.Component,
			Toolchains: append([]string(nil), target.Build.Toolchains...),
			Format:     target.Package.Format,
			Artifact:   rendered,
		}
		for _, toolchain := range target.Build.Toolchains {
			name, version, _ := strings.Cut(toolchain, "@")
			switch name {
			case "go":
				entry.GoVersion = version
			case "node":
				entry.NodeVersion = version
			}
		}
		entries = append(entries, entry)
	}
	return entries, nil
}
