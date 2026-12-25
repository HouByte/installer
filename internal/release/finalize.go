package release

import (
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/HouByte/installer/internal/manifest"
	"github.com/HouByte/installer/internal/protocol"
	"github.com/HouByte/installer/internal/semver"
	"github.com/HouByte/installer/internal/source"
)

// FinalizeOptions controls update feed generation.
type FinalizeOptions struct {
	DistDir             string
	Channel             string
	BaseURL             string
	MinInstallerVersion string
	ExpectedVersion     string
	Now                 func() time.Time
}

// Finalize verifies targets, writes update-<channel>.json and root checksums, then re-verifies everything.
func Finalize(m *manifest.Manifest, opts FinalizeOptions) (*protocol.UpdateFeed, error) {
	channelID := opts.Channel
	if channelID == "" {
		channelID = m.DefaultChannel()
	}
	channel, ok := m.Channel(channelID)
	if !ok {
		return nil, fmt.Errorf("unknown channel %q", channelID)
	}
	customBaseURL := strings.TrimSpace(opts.BaseURL) != ""
	if !customBaseURL && m.ReleaseSource == nil {
		return nil, fmt.Errorf("base URL or manifest release_source is required to generate an update feed")
	}
	registry := source.DefaultRegistry()
	targets, err := verifyTargets(m, opts.DistDir)
	if err != nil {
		return nil, err
	}
	if err := checkExpectedVersion(targets, opts.ExpectedVersion); err != nil {
		return nil, err
	}
	byVersion := make(map[string]*protocol.FeedRelease)
	for _, item := range targets {
		if !containsString(item.target.Channels, channelID) {
			continue
		}
		version, err := semver.Parse(item.release.Version)
		if err != nil {
			return nil, err
		}
		if len(version.Prerelease) > 0 && !channel.Prerelease {
			return nil, fmt.Errorf("prerelease %s cannot be published to non-prerelease channel %s", item.release.Version, channelID)
		}
		var targetURL string
		if customBaseURL {
			renderedBase := strings.ReplaceAll(opts.BaseURL, "${version}", item.release.Version)
			parsedURL, err := url.Parse(renderedBase)
			if err != nil || parsedURL.Scheme != "https" || parsedURL.Host == "" {
				return nil, fmt.Errorf("base URL %q must render to an https URL", opts.BaseURL)
			}
			targetURL = strings.TrimRight(renderedBase, "/") + "/" + url.PathEscape(item.release.Package.Name)
		} else {
			targetURL, err = registry.Resolve(*m.ReleaseSource, item.release.Version, item.release.Package.Name)
			if err != nil {
				return nil, err
			}
		}
		feedRelease := byVersion[item.release.Version]
		if feedRelease == nil {
			feedRelease = &protocol.FeedRelease{
				Version:    item.release.Version,
				ReleasedAt: item.release.BuiltAt,
			}
			byVersion[item.release.Version] = feedRelease
		}
		feedRelease.Targets = append(feedRelease.Targets, protocol.FeedTarget{
			TargetID:            item.target.ID,
			OS:                  item.release.OS,
			Arch:                item.release.Arch,
			URL:                 targetURL,
			SHA256:              item.release.Package.SHA256,
			Size:                item.release.Package.Size,
			MinInstallerVersion: opts.MinInstallerVersion,
		})
	}
	if len(byVersion) == 0 {
		return nil, fmt.Errorf("no release targets participate in channel %s", channelID)
	}
	releases := make([]protocol.FeedRelease, 0, len(byVersion))
	for _, release := range byVersion {
		sort.Slice(release.Targets, func(i, j int) bool {
			if release.Targets[i].OS != release.Targets[j].OS {
				return release.Targets[i].OS < release.Targets[j].OS
			}
			return release.Targets[i].Arch < release.Targets[j].Arch
		})
		releases = append(releases, *release)
	}
	sort.Slice(releases, func(i, j int) bool {
		left, _ := semver.Parse(releases[i].Version)
		right, _ := semver.Parse(releases[j].Version)
		return semver.Compare(left, right) > 0
	})
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	feed := &protocol.UpdateFeed{
		SchemaVersion: protocol.SchemaVersion,
		ProductID:     m.Product.ID,
		Channel:       channelID,
		GeneratedAt:   now().UTC().Format(time.RFC3339),
		Releases:      releases,
	}
	if err := feed.Validate(); err != nil {
		return nil, fmt.Errorf("generated update feed is invalid: %w", err)
	}
	feedPath := filepath.Join(opts.DistDir, "update-"+channelID+".json")
	if err := writeJSON(feedPath, feed); err != nil {
		return nil, err
	}
	if _, err := WriteRootChecksums(opts.DistDir); err != nil {
		return nil, err
	}
	if _, err := Verify(m, opts.DistDir, true); err != nil {
		return nil, fmt.Errorf("finalized release verification failed: %w", err)
	}
	return feed, nil
}

func checkExpectedVersion(targets []verifiedTarget, expected string) error {
	if expected == "" {
		return nil
	}
	if _, err := semver.Parse(expected); err != nil {
		return fmt.Errorf("expected version %q: %w", expected, err)
	}
	for _, item := range targets {
		if item.release.Version != expected {
			return fmt.Errorf("target %s version %s does not match expected %s", item.target.ID, item.release.Version, expected)
		}
	}
	return nil
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// FinalizeOrSeal finalizes the update feed when a release source is available; otherwise it seals the tree.
func FinalizeOrSeal(m *manifest.Manifest, opts FinalizeOptions) (*protocol.UpdateFeed, *VerifyReport, bool, error) {
	if strings.TrimSpace(opts.BaseURL) == "" && m.ReleaseSource == nil {
		report, err := seal(m, opts.DistDir, opts.ExpectedVersion)
		if err != nil {
			return nil, nil, true, err
		}
		return nil, &report, true, nil
	}
	feed, err := Finalize(m, opts)
	if err != nil {
		return nil, nil, false, err
	}
	return feed, nil, false, nil
}
