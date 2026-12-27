package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HouByte/installer/internal/install"
	"github.com/HouByte/installer/internal/manifest"
	"github.com/HouByte/installer/internal/protocol"
)

func TestResolveInstallInputsFromReleaseMetadata(t *testing.T) {
	root := t.TempDir()
	m := &manifest.Manifest{
		SchemaVersion: 1,
		Product:       manifest.Product{ID: "demo", Name: "Demo", Publisher: "HouByte"},
		Version:       manifest.VersionSource{Env: "DEMO_VERSION"},
		Channels:      []manifest.Channel{{ID: "stable", Default: true}},
		Targets: []manifest.Target{{
			ID:        "linux-amd64",
			OS:        "linux",
			Arch:      "amd64",
			Component: "app",
			Channels:  []string{"stable"},
			Package: manifest.PackageSpec{
				Format:   "zip",
				Entry:    "app",
				Artifact: "demo-${version}-linux-amd64.zip",
			},
			Install: manifest.InstallSpec{Root: filepath.Join(root, "install"), Entry: "app", DataDir: filepath.Join(root, "data")},
		}},
	}
	releaseDir := filepath.Join(root, "release")
	if err := os.MkdirAll(releaseDir, 0o700); err != nil {
		t.Fatal(err)
	}
	metadata := protocol.Release{
		SchemaVersion: protocol.SchemaVersion,
		ProductID:     "demo",
		TargetID:      "linux-amd64",
		Component:     "app",
		Version:       "1.2.3",
		OS:            "linux",
		Arch:          "amd64",
		Package: protocol.ReleasePackage{
			Name:   "demo-1.2.3-linux-amd64.zip",
			Format: "zip",
			SHA256: strings.Repeat("a", 64),
			Size:   1,
		},
		Entrypoint: "payload/app",
		Commit: protocol.CommitInfo{
			SHA:   strings.Repeat("b", 40),
			Short: strings.Repeat("b", 12),
			Date:  "2026-01-01T00:00:00Z",
		},
		BuiltAt: "2026-01-01T00:00:00Z",
		Signing: protocol.SigningInfo{Required: false, Verified: false},
	}
	data, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	releasePath := filepath.Join(releaseDir, "RELEASE.json")
	if err := os.WriteFile(releasePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	targetID, version, archivePath, sha, err := resolveInstallInputs(m, releasePath, "", "", "", "")
	if err != nil {
		t.Fatalf("resolve release inputs: %v", err)
	}
	if targetID != "linux-amd64" || version != "1.2.3" || sha != metadata.Package.SHA256 {
		t.Fatalf("unexpected resolved inputs: %s %s %s", targetID, version, sha)
	}
	wantArchive := filepath.Join(releaseDir, "demo-1.2.3-linux-amd64.zip")
	if archivePath != wantArchive {
		t.Fatalf("archive path = %q, want %q", archivePath, wantArchive)
	}
	if _, _, _, _, err := resolveInstallInputs(m, releasePath, "windows-amd64", "", "", ""); err == nil {
		t.Fatal("expected target mismatch to fail")
	}
}

type cliRoundTripFunc func(*http.Request) (*http.Response, error)

func (f cliRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestResolveLatestInputsFromGitHubSource(t *testing.T) {
	root := t.TempDir()
	manifestPath := &manifest.Manifest{
		SchemaVersion: 1,
		Product:       manifest.Product{ID: "demo", Name: "Demo", Publisher: "HouByte"},
		Version:       manifest.VersionSource{Env: "DEMO_VERSION"},
		Channels:      []manifest.Channel{{ID: "stable", Default: true}, {ID: "beta", Prerelease: true}},
		ReleaseSource: &manifest.ReleaseSource{Type: "github", Repository: "HouByte/demo", TagPrefix: "v"},
		Targets: []manifest.Target{{
			ID:        "linux-amd64",
			OS:        "linux",
			Arch:      "amd64",
			Component: "app",
			Channels:  []string{"stable", "beta"},
			Build: manifest.BuildSpec{
				Runner:  "ubuntu-24.04",
				Steps:   []manifest.Command{{Name: "noop", Command: []string{"true"}}},
				Outputs: []manifest.Output{{From: "build/app", To: "payload/app"}},
			},
			Package: manifest.PackageSpec{Format: "zip", Entry: "app", Artifact: "demo-${version}-linux-amd64.zip"},
			Install: manifest.InstallSpec{Root: filepath.Join(root, "install"), Entry: "app", DataDir: filepath.Join(root, "data")},
		}},
	}
	if err := manifestPath.Validate(); err != nil {
		t.Fatalf("test manifest: %v", err)
	}
	feed := protocol.UpdateFeed{
		SchemaVersion: protocol.SchemaVersion,
		ProductID:     "demo",
		Channel:       "stable",
		GeneratedAt:   "2026-01-01T00:00:00Z",
		Releases: []protocol.FeedRelease{{
			Version:    "1.2.3",
			ReleasedAt: "2026-01-01T00:00:00Z",
			Targets: []protocol.FeedTarget{{
				TargetID: "linux-amd64",
				OS:       "linux",
				Arch:     "amd64",
				URL:      "https://github.com/HouByte/demo/releases/download/v1.2.3/demo-1.2.3-linux-amd64.zip",
				SHA256:   strings.Repeat("a", 64),
				Size:     10,
			}},
		}},
	}
	feedData, err := json.Marshal(feed)
	if err != nil {
		t.Fatal(err)
	}
	apiData, err := json.Marshal([]map[string]any{{
		"tag_name":   "v1.2.3",
		"draft":      false,
		"prerelease": false,
		"assets": []map[string]any{{
			"name":                 "update-stable.json",
			"browser_download_url": "https://github.com/HouByte/demo/releases/download/v1.2.3/update-stable.json",
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: cliRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "api.github.com" {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(apiData))}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(feedData))}, nil
	})}
	engine, err := install.NewEngine(manifestPath, install.EngineOptions{
		StateRoot:  filepath.Join(root, "state"),
		TargetOS:   "linux",
		TargetArch: "amd64",
		HomeDir:    filepath.Join(root, "home"),
		HTTPClient: client,
	})
	if err != nil {
		t.Fatal(err)
	}
	targetID, version, archiveURL, sha, err := resolveLatestInputs(context.Background(), engine, manifestPath, "", "stable", false)
	if err != nil {
		t.Fatalf("resolve latest inputs: %v", err)
	}
	if targetID != "linux-amd64" || version != "1.2.3" || sha != strings.Repeat("a", 64) {
		t.Fatalf("unexpected latest inputs: %s %s %s", targetID, version, sha)
	}
	wantURL := "https://github.com/HouByte/demo/releases/download/v1.2.3/demo-1.2.3-linux-amd64.zip"
	if archiveURL != wantURL {
		t.Fatalf("archive URL = %q, want %q", archiveURL, wantURL)
	}
}

func TestVersionCommandResolvesTagAndPrintsGithubOutput(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{
		"version",
		"--manifest", "../../templates/product/release/product.yaml",
		"--tag", "v2.3.4",
		"--github-output",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("version command exit = %d, stderr = %q", code, stderr.String())
	}
	if stdout.String() != "version=2.3.4\n" {
		t.Fatalf("version output = %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{
		"version",
		"--manifest", "../../templates/product/release/product.yaml",
		"--version", "1.0.0",
		"--tag", "v2.3.4",
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("expected mismatched version and tag to fail")
	}
}

func TestCIAreas(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		commandArgs := append([]string{"-C", root}, args...)
		if output, err := exec.Command("git", commandArgs...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	git("init", "-q")
	git("config", "user.email", "ci@example.invalid")
	git("config", "user.name", "CI")
	if err := os.WriteFile(filepath.Join(root, "base.go"), []byte("package base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "-m", "base")
	base := strings.TrimSpace(gitOutput(t, root, "rev-parse", "HEAD"))
	if err := os.WriteFile(filepath.Join(root, "docs.md"), []byte("docs\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "-m", "docs")

	configPath := filepath.Join(root, "areas.yaml")
	if err := os.WriteFile(configPath, []byte("areas:\n  go:\n    - \"*.go\"\n  docs:\n    - \"*.md\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{"ci", "areas", "--config", configPath, "--root", root, "--base", base, "--github-output"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "\"go\":false") {
		t.Errorf("go area should be false, output = %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "\"docs\":true") {
		t.Errorf("docs area should be true, output = %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "changed=true") {
		t.Errorf("changed should be true, output = %s", stdout.String())
	}
}

func TestCIAreasUnclassifiedEnablesAllAreas(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		commandArgs := append([]string{"-C", root}, args...)
		if output, err := exec.Command("git", commandArgs...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	git("init", "-q")
	git("config", "user.email", "ci@example.invalid")
	git("config", "user.name", "CI")
	if err := os.WriteFile(filepath.Join(root, "base.go"), []byte("package base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "-m", "base")
	base := strings.TrimSpace(gitOutput(t, root, "rev-parse", "HEAD"))
	if err := os.MkdirAll(filepath.Join(root, "plugins"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "plugins", "new.go"), []byte("package plugins\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "-m", "new directory")

	configPath := filepath.Join(root, "areas.yaml")
	content := "areas:\n  backend:\n    - \"internal/**\"\n  docs:\n    - \"*.md\"\n  desktop:\n    - \"@backend\"\n"
	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{"ci", "areas", "--config", configPath, "--root", root, "--base", base, "--github-output"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{"\"backend\":true", "\"desktop\":true", "\"docs\":true", "unclassified=[\"plugins/new.go\"]"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %s: %s", want, out)
		}
	}
	if !strings.Contains(stderr.String(), "warning") {
		t.Errorf("unclassified change must warn on stderr, stderr = %s", stderr.String())
	}
}

func TestCIAreasFailsOpenOnUnknownBase(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "areas.yaml")
	if err := os.WriteFile(configPath, []byte("areas:\n  go:\n    - \"*.go\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run([]string{"ci", "areas", "--config", configPath, "--root", root, "--base", "missing-revision", "--github-output"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "\"go\":true") {
		t.Errorf("areas should fail open, output = %s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "warning") {
		t.Errorf("fail open must warn on stderr, stderr = %s", stderr.String())
	}
}

func TestCIAreasRequiresConfig(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"ci", "areas"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
}

func gitOutput(t *testing.T, root string, args ...string) string {
	t.Helper()
	commandArgs := append([]string{"-C", root}, args...)
	output, err := exec.Command("git", commandArgs...).Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(output)
}
