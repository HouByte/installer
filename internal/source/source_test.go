package source

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/HouByte/installer/internal/manifest"
	"github.com/HouByte/installer/internal/protocol"
)

func TestGitHubAssetURL(t *testing.T) {
	registry := DefaultRegistry()
	spec := manifest.ReleaseSource{Type: "github", Repository: "HouByte/flanker", TagPrefix: "v"}
	got, err := registry.Resolve(spec, "1.2.3", "flanker-1.2.3-linux-amd64.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	want := "https://github.com/HouByte/flanker/releases/download/v1.2.3/flanker-1.2.3-linux-amd64.tar.gz"
	if got != want {
		t.Fatalf("URL = %q, want %q", got, want)
	}
}

func TestUnsupportedSourceFailsClearly(t *testing.T) {
	_, err := DefaultRegistry().Resolve(manifest.ReleaseSource{Type: "s3"}, "1.0.0", "asset.zip")
	if err == nil {
		t.Fatal("expected unsupported release source to fail")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func testResponse(status int, body []byte) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:     make(http.Header),
		Body:       io.NopCloser(bytes.NewReader(body)),
	}
}

func testFeedJSON(t *testing.T, channel, version, targetID, assetName string) []byte {
	t.Helper()
	feed := protocol.UpdateFeed{
		SchemaVersion: protocol.SchemaVersion,
		ProductID:     "demo",
		Channel:       channel,
		GeneratedAt:   "2026-01-01T00:00:00Z",
		Releases: []protocol.FeedRelease{{
			Version:    version,
			ReleasedAt: "2026-01-01T00:00:00Z",
			Targets: []protocol.FeedTarget{{
				TargetID: targetID,
				OS:       "linux",
				Arch:     "amd64",
				URL:      "https://github.com/HouByte/demo/releases/download/v" + version + "/" + assetName,
				SHA256:   strings.Repeat("a", 64),
				Size:     10,
			}},
		}},
	}
	data, err := json.Marshal(feed)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestGitHubLatestFeedStableAndBeta(t *testing.T) {
	stableFeed := testFeedJSON(t, "stable", "1.2.3", "linux-amd64", "demo-1.2.3-linux-amd64.zip")
	betaFeed := testFeedJSON(t, "beta", "1.3.0-beta.1", "linux-amd64", "demo-1.3.0-beta.1-linux-amd64.zip")
	releases := []githubRelease{
		{
			TagName:    "v1.3.0-beta.1",
			Prerelease: true,
			Assets: []githubAsset{{
				Name:               "update-beta.json",
				BrowserDownloadURL: "https://github.com/HouByte/demo/releases/download/v1.3.0-beta.1/update-beta.json",
			}},
		},
		{
			TagName: "v1.2.3",
			Assets: []githubAsset{{
				Name:               "update-stable.json",
				BrowserDownloadURL: "https://github.com/HouByte/demo/releases/download/v1.2.3/update-stable.json",
			}},
		},
	}
	apiData, err := json.Marshal(releases)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Host {
		case "api.github.com":
			return testResponse(http.StatusOK, apiData), nil
		case "github.com":
			if strings.Contains(request.URL.Path, "v1.3.0-beta.1") {
				return testResponse(http.StatusOK, betaFeed), nil
			}
			if strings.Contains(request.URL.Path, "v1.2.3") {
				return testResponse(http.StatusOK, stableFeed), nil
			}
		}
		return testResponse(http.StatusNotFound, nil), nil
	})}
	spec := manifest.ReleaseSource{Type: "github", Repository: "HouByte/demo", TagPrefix: "v"}
	stable, err := DefaultRegistry().LatestFeed(context.Background(), client, "", "demo", spec, "stable", false)
	if err != nil {
		t.Fatalf("latest stable feed: %v", err)
	}
	if stable.Channel != "stable" || stable.Releases[0].Version != "1.2.3" {
		t.Fatalf("unexpected stable feed: %+v", stable)
	}
	beta, err := DefaultRegistry().LatestFeed(context.Background(), client, "", "demo", spec, "beta", true)
	if err != nil {
		t.Fatalf("latest beta feed: %v", err)
	}
	if beta.Channel != "beta" || beta.Releases[0].Version != "1.3.0-beta.1" {
		t.Fatalf("unexpected beta feed: %+v", beta)
	}
}
