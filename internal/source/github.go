package source

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/HouByte/installer/internal/manifest"
	"github.com/HouByte/installer/internal/protocol"
	"github.com/HouByte/installer/internal/semver"
)

const (
	githubAPIBaseURL = "https://api.github.com"
	githubWebBaseURL = "https://github.com"
	maxGitHubAPIJSON = int64(8 << 20)
	maxFeedJSON      = int64(4 << 20)
)

var githubSegment = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

type githubResolver struct{}

type githubRelease struct {
	TagName    string        `json:"tag_name"`
	Draft      bool          `json:"draft"`
	Prerelease bool          `json:"prerelease"`
	Assets     []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type githubCandidate struct {
	version  semver.Version
	feedURL  string
	asset    string
	versionS string
}

func (githubResolver) Type() string { return "github" }

func (githubResolver) Validate(spec manifest.ReleaseSource) error {
	_, _, err := githubRepository(spec.Repository)
	return err
}

func (githubResolver) AssetURL(spec manifest.ReleaseSource, version, asset string) (string, error) {
	if _, err := semver.Parse(version); err != nil {
		return "", err
	}
	if asset == "" || strings.ContainsAny(asset, `/\`) || asset == "." || asset == ".." {
		return "", fmt.Errorf("asset name %q is invalid", asset)
	}
	prefix := spec.TagPrefix
	if prefix == "" {
		prefix = "v"
	}
	tag := prefix + version
	owner, repo, err := githubRepository(spec.Repository)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/%s/%s/releases/download/%s/%s", githubWebBaseURL, owner, repo, url.PathEscape(tag), url.PathEscape(asset)), nil
}

func (githubResolver) LatestFeed(ctx context.Context, client *http.Client, token, productID string, spec manifest.ReleaseSource, channel string, allowPrerelease bool) (*protocol.UpdateFeed, error) {
	owner, repo, err := githubRepository(spec.Repository)
	if err != nil {
		return nil, err
	}
	apiURL := fmt.Sprintf("%s/repos/%s/%s/releases?per_page=30", githubAPIBaseURL, url.PathEscape(owner), url.PathEscape(repo))
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create GitHub releases request: %w", err)
	}
	setGitHubHeaders(request, token, "application/vnd.github+json")
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("query GitHub releases: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("query GitHub releases: HTTP %s", response.Status)
	}
	data, err := readLimited(response.Body, maxGitHubAPIJSON)
	if err != nil {
		return nil, fmt.Errorf("read GitHub releases response: %w", err)
	}
	var releases []githubRelease
	if err := json.Unmarshal(data, &releases); err != nil {
		return nil, fmt.Errorf("decode GitHub releases response: %w", err)
	}

	prefix := spec.TagPrefix
	if prefix == "" {
		prefix = "v"
	}
	feedAsset := "update-" + channel + ".json"
	fallbackAsset := ""
	if channel != "stable" {
		fallbackAsset = "update-stable.json"
	}
	var candidates []githubCandidate
	for _, release := range releases {
		if release.Draft || (!allowPrerelease && release.Prerelease) {
			continue
		}
		if !strings.HasPrefix(release.TagName, prefix) {
			continue
		}
		versionText := strings.TrimPrefix(release.TagName, prefix)
		version, err := semver.Parse(versionText)
		if err != nil {
			continue
		}
		if !allowPrerelease && len(version.Prerelease) > 0 {
			continue
		}
		assetName := feedAsset
		assetURL := findGitHubAsset(release.Assets, assetName)
		if assetURL == "" && fallbackAsset != "" {
			assetName = fallbackAsset
			assetURL = findGitHubAsset(release.Assets, assetName)
		}
		if assetURL == "" {
			continue
		}
		parsed, err := url.Parse(assetURL)
		if err != nil || parsed.Scheme != "https" || !strings.EqualFold(parsed.Host, "github.com") {
			return nil, fmt.Errorf("GitHub release asset %s has an unsafe download URL", assetName)
		}
		candidates = append(candidates, githubCandidate{
			version:  version,
			feedURL:  assetURL,
			asset:    assetName,
			versionS: versionText,
		})
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("no GitHub release contains %s for channel %s", feedAsset, channel)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if compare := semver.Compare(candidates[i].version, candidates[j].version); compare != 0 {
			return compare > 0
		}
		return candidates[i].versionS > candidates[j].versionS
	})
	return fetchGitHubFeed(ctx, client, token, productID, channel, candidates[0].feedURL)
}

func fetchGitHubFeed(ctx context.Context, client *http.Client, token, productID, channel, feedURL string) (*protocol.UpdateFeed, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create feed request: %w", err)
	}
	setGitHubHeaders(request, token, "application/octet-stream")
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("download update feed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download update feed: HTTP %s", response.Status)
	}
	data, err := readLimited(response.Body, maxFeedJSON)
	if err != nil {
		return nil, fmt.Errorf("read update feed: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var feed protocol.UpdateFeed
	if err := decoder.Decode(&feed); err != nil {
		return nil, fmt.Errorf("decode update feed: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("decode update feed: multiple JSON documents")
	}
	if err := feed.Validate(); err != nil {
		return nil, fmt.Errorf("validate update feed: %w", err)
	}
	if feed.ProductID != productID {
		return nil, fmt.Errorf("update feed product %q does not match %q", feed.ProductID, productID)
	}
	if feed.Channel != channel && !(channel != "stable" && feed.Channel == "stable") {
		return nil, fmt.Errorf("update feed channel %q does not match requested channel %q", feed.Channel, channel)
	}
	return &feed, nil
}

func findGitHubAsset(assets []githubAsset, name string) string {
	for _, asset := range assets {
		if asset.Name == name {
			return asset.BrowserDownloadURL
		}
	}
	return ""
}

func githubRepository(value string) (string, string, error) {
	parts := strings.Split(value, "/")
	if len(parts) != 2 || !githubSegment.MatchString(parts[0]) || !githubSegment.MatchString(parts[1]) {
		return "", "", fmt.Errorf("repository must be owner/repository, got %q", value)
	}
	if parts[0] == "." || parts[0] == ".." || parts[1] == "." || parts[1] == ".." {
		return "", "", fmt.Errorf("repository contains an invalid path segment")
	}
	return parts[0], parts[1], nil
}

func setGitHubHeaders(request *http.Request, token, accept string) {
	request.Header.Set("Accept", accept)
	request.Header.Set("User-Agent", "HouByte-installer")
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
}

func readLimited(reader io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response exceeds %d bytes", limit)
	}
	return data, nil
}
