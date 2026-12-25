package release

import (
	"fmt"
	"os"
	"strings"

	"github.com/HouByte/installer/internal/manifest"
	"github.com/HouByte/installer/internal/semver"
)

// VersionOptions controls release version resolution.
type VersionOptions struct {
	Version   string
	Tag       string
	TagPrefix string
	Lookup    func(string) string
}

// ResolveVersion resolves a release version from an explicit value, the
// INSTALLER_VERSION environment variable, a release tag, or the manifest source.
func ResolveVersion(m *manifest.Manifest, productRoot string, opts VersionOptions) (string, error) {
	if opts.Lookup == nil {
		opts.Lookup = os.Getenv
	}
	explicit := opts.Version
	if explicit == "" {
		explicit = opts.Lookup("INSTALLER_VERSION")
	}
	if explicit != "" {
		if _, err := semver.Parse(explicit); err != nil {
			return "", fmt.Errorf("version %q: %w", explicit, err)
		}
	}

	var tagVersion string
	if opts.Tag != "" {
		prefix := opts.TagPrefix
		if prefix == "" && m.ReleaseSource != nil {
			prefix = m.ReleaseSource.TagPrefix
		}
		if prefix == "" {
			prefix = "v"
		}
		if !strings.HasPrefix(opts.Tag, prefix) {
			return "", fmt.Errorf("release tag %q does not use prefix %q", opts.Tag, prefix)
		}
		candidate := strings.TrimPrefix(opts.Tag, prefix)
		if _, err := semver.Parse(candidate); err != nil {
			return "", fmt.Errorf("release tag %q: %w", opts.Tag, err)
		}
		tagVersion = candidate
	}

	if explicit != "" && tagVersion != "" && explicit != tagVersion {
		return "", fmt.Errorf("version %q does not match release tag %q", explicit, opts.Tag)
	}
	if explicit != "" {
		return explicit, nil
	}
	if tagVersion != "" {
		return tagVersion, nil
	}
	return manifest.ResolveVersion(m, productRoot, opts.Lookup)
}
