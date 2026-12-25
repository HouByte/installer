package release

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HouByte/installer/internal/archive"
	"github.com/HouByte/installer/internal/manifest"
	"github.com/HouByte/installer/internal/protocol"
)

func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	separator := -1
	for i, arg := range os.Args {
		if arg == "--" {
			separator = i
			break
		}
	}
	if separator < 0 || separator+1 >= len(os.Args) {
		os.Exit(2)
	}
	switch os.Args[separator+1] {
	case "write":
		path := os.Getenv("FIXTURE_OUTPUT")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			os.Exit(3)
		}
		if err := os.WriteFile(path, []byte("payload-"+os.Getenv("INSTALLER_VERSION")), 0o755); err != nil {
			os.Exit(4)
		}
		os.Exit(0)
	default:
		os.Exit(2)
	}
}

func testManifest(t *testing.T) *manifest.Manifest {
	t.Helper()
	root := t.TempDir()
	m := &manifest.Manifest{
		SchemaVersion: 1,
		Product: manifest.Product{
			ID:        "demo",
			Name:      "Demo",
			Publisher: "HouByte",
		},
		Version:  manifest.VersionSource{Env: "DEMO_VERSION"},
		Channels: []manifest.Channel{{ID: "stable", Default: true}, {ID: "beta", Prerelease: true}},
		ReleaseSource: &manifest.ReleaseSource{
			Type:       "github",
			Repository: "HouByte/demo",
			TagPrefix:  "v",
		},
		Targets: []manifest.Target{{
			ID:        "linux-amd64",
			OS:        "linux",
			Arch:      "amd64",
			Component: "app",
			Channels:  []string{"stable", "beta"},
			Build: manifest.BuildSpec{
				Runner:     "ubuntu-24.04",
				Toolchains: []string{"go"},
				Steps: []manifest.Command{{
					Name:    "emit fixture payload",
					Command: []string{os.Args[0], "-test.run=TestHelperProcess", "--", "write"},
					Env: map[string]string{
						"GO_WANT_HELPER_PROCESS": "1",
						"FIXTURE_OUTPUT":         "build/out/app",
					},
				}},
				Outputs: []manifest.Output{{From: "build/out/app", To: "payload/app"}},
			},
			Package: manifest.PackageSpec{
				Format:   "zip",
				Entry:    "app",
				Artifact: "demo-${version}-linux-amd64.zip",
			},
			Install: manifest.InstallSpec{
				Root:    filepath.Join(root, "install"),
				Entry:   "app",
				DataDir: filepath.Join(root, "data"),
			},
		}},
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("test manifest invalid: %v", err)
	}
	return m
}

func TestBuildFinalizeAndVerify(t *testing.T) {
	m := testManifest(t)
	productRoot := t.TempDir()
	dist := filepath.Join(t.TempDir(), "dist")
	commit := protocol.CommitInfo{
		SHA:   strings.Repeat("a", 40),
		Short: strings.Repeat("a", 12),
		Date:  "2026-01-01T00:00:00Z",
	}
	built, err := Build(m, BuildOptions{
		ProductRoot: productRoot,
		DistDir:     dist,
		TargetID:    "linux-amd64",
		Version:     "1.2.3",
		Commit:      &commit,
		Stdout:      io.Discard,
		Stderr:      io.Discard,
	})
	if err != nil {
		t.Fatalf("build release: %v", err)
	}
	if built.Package.Name != "demo-1.2.3-linux-amd64.zip" {
		t.Fatalf("package name = %q", built.Package.Name)
	}
	if built.Entrypoint != "payload/app" {
		t.Fatalf("entrypoint = %q", built.Entrypoint)
	}
	report, err := Verify(m, dist, false)
	if err != nil {
		t.Fatalf("verify built release: %v", err)
	}
	if report.Targets != 1 {
		t.Fatalf("verified targets = %d", report.Targets)
	}

	extracted := filepath.Join(t.TempDir(), "extracted")
	if _, err := archive.Extract(filepath.Join(dist, "linux-amd64", built.Package.Name), "zip", extracted); err != nil {
		t.Fatalf("extract produced archive: %v", err)
	}
	app, err := os.ReadFile(filepath.Join(extracted, "payload", "app"))
	if err != nil || string(app) != "payload-1.2.3" {
		t.Fatalf("payload content = %q, %v", app, err)
	}

	now := func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	feed, err := Finalize(m, FinalizeOptions{
		DistDir: dist,
		Channel: "stable",
		BaseURL: "https://example.invalid/releases/v${version}",
		Now:     now,
	})
	if err != nil {
		t.Fatalf("finalize release: %v", err)
	}
	if len(feed.Releases) != 1 || len(feed.Releases[0].Targets) != 1 {
		t.Fatalf("unexpected feed: %+v", feed)
	}
	wantURL := "https://example.invalid/releases/v1.2.3/demo-1.2.3-linux-amd64.zip"
	if feed.Releases[0].Targets[0].URL != wantURL {
		t.Fatalf("feed URL = %q, want %q", feed.Releases[0].Targets[0].URL, wantURL)
	}
	if _, err := Verify(m, dist, true); err != nil {
		t.Fatalf("verify finalized release: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dist, "linux-amd64", built.Package.Name), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(m, dist, true); err == nil {
		t.Fatal("expected tampered archive to fail verification")
	}
}

func TestFinalizeRejectsPrereleaseOnStable(t *testing.T) {
	m := testManifest(t)
	dist := filepath.Join(t.TempDir(), "dist")
	commit := protocol.CommitInfo{SHA: strings.Repeat("b", 40), Short: strings.Repeat("b", 12), Date: "2026-01-01T00:00:00Z"}
	if _, err := Build(m, BuildOptions{
		ProductRoot: t.TempDir(),
		DistDir:     dist,
		TargetID:    "linux-amd64",
		Version:     "1.2.3-beta.1",
		Commit:      &commit,
		Stdout:      io.Discard,
		Stderr:      io.Discard,
	}); err != nil {
		t.Fatalf("build prerelease: %v", err)
	}
	if _, err := Finalize(m, FinalizeOptions{
		DistDir: dist,
		Channel: "stable",
		BaseURL: "https://example.invalid/releases",
	}); err == nil {
		t.Fatal("expected prerelease on stable channel to fail")
	}
}

func TestFinalizeUsesGitHubReleaseSource(t *testing.T) {
	m := testManifest(t)
	dist := filepath.Join(t.TempDir(), "dist")
	commit := protocol.CommitInfo{SHA: strings.Repeat("c", 40), Short: strings.Repeat("c", 12), Date: "2026-01-01T00:00:00Z"}
	if _, err := Build(m, BuildOptions{
		ProductRoot: t.TempDir(),
		DistDir:     dist,
		TargetID:    "linux-amd64",
		Version:     "1.2.3",
		Commit:      &commit,
		Stdout:      io.Discard,
		Stderr:      io.Discard,
	}); err != nil {
		t.Fatalf("build release: %v", err)
	}
	feed, err := Finalize(m, FinalizeOptions{DistDir: dist, Channel: "stable"})
	if err != nil {
		t.Fatalf("finalize with GitHub source: %v", err)
	}
	want := "https://github.com/HouByte/demo/releases/download/v1.2.3/demo-1.2.3-linux-amd64.zip"
	if got := feed.Releases[0].Targets[0].URL; got != want {
		t.Fatalf("feed URL = %q, want %q", got, want)
	}
}

func TestFinalizeOrSealSealsWithoutReleaseSource(t *testing.T) {
	m := testManifest(t)
	m.ReleaseSource = nil
	dist := filepath.Join(t.TempDir(), "dist")
	commit := protocol.CommitInfo{SHA: strings.Repeat("d", 40), Short: strings.Repeat("d", 12), Date: "2026-01-01T00:00:00Z"}
	if _, err := Build(m, BuildOptions{
		ProductRoot: t.TempDir(),
		DistDir:     dist,
		TargetID:    "linux-amd64",
		Version:     "1.2.3",
		Commit:      &commit,
		Stdout:      io.Discard,
		Stderr:      io.Discard,
	}); err != nil {
		t.Fatalf("build release: %v", err)
	}
	feed, report, sealed, err := FinalizeOrSeal(m, FinalizeOptions{DistDir: dist})
	if err != nil {
		t.Fatalf("finalize or seal: %v", err)
	}
	if !sealed || feed != nil || report == nil || report.Targets != 1 {
		t.Fatalf("unexpected result: sealed=%v feed=%+v report=%+v", sealed, feed, report)
	}
}
