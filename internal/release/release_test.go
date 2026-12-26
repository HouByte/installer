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
	case "echo_arg":
		if separator+2 >= len(os.Args) {
			os.Exit(2)
		}
		path := os.Getenv("FIXTURE_OUTPUT")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			os.Exit(3)
		}
		if err := os.WriteFile(path, []byte(os.Args[separator+2]), 0o755); err != nil {
			os.Exit(4)
		}
		os.Exit(0)
	case "read_file":
		data, err := os.ReadFile(os.Getenv("FIXTURE_INPUT"))
		if err != nil {
			os.Exit(5)
		}
		path := os.Getenv("FIXTURE_OUTPUT")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			os.Exit(3)
		}
		if err := os.WriteFile(path, data, 0o755); err != nil {
			os.Exit(4)
		}
		os.Exit(0)
	case "record_env":
		path := os.Getenv("FIXTURE_OUTPUT")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			os.Exit(3)
		}
		if err := os.WriteFile(path, []byte(os.Getenv("FIXTURE_VALUE")), 0o600); err != nil {
			os.Exit(4)
		}
		os.Exit(0)
	case "append_artifact":
		file, err := os.OpenFile(os.Getenv("INSTALLER_ARTIFACT"), os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			os.Exit(5)
		}
		if _, err := file.WriteString(os.Getenv("FIXTURE_SUFFIX")); err != nil {
			file.Close()
			os.Exit(6)
		}
		if err := file.Close(); err != nil {
			os.Exit(7)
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

func TestBuildSubstitutesCommandTemplates(t *testing.T) {
	m := testManifest(t)
	m.Targets[0].Build.Steps[0].Command = []string{
		os.Args[0], "-test.run=TestHelperProcess", "--", "echo_arg",
		"${version}:${product_id}:${target_id}",
	}
	dist := filepath.Join(t.TempDir(), "dist")
	_, err := Build(m, BuildOptions{
		ProductRoot: t.TempDir(),
		DistDir:     dist,
		TargetID:    "linux-amd64",
		Version:     "1.2.3",
		Commit:      &protocol.CommitInfo{SHA: strings.Repeat("e", 40), Short: strings.Repeat("e", 12), Date: "2026-01-01T00:00:00Z"},
		Stdout:      io.Discard,
		Stderr:      io.Discard,
	})
	if err != nil {
		t.Fatalf("build with command templates: %v", err)
	}
	extracted := filepath.Join(t.TempDir(), "extracted")
	if _, err := archive.Extract(filepath.Join(dist, "linux-amd64", "demo-1.2.3-linux-amd64.zip"), "zip", extracted); err != nil {
		t.Fatalf("extract templated artifact: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(extracted, "payload", "app"))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(content); got != "1.2.3:demo:linux-amd64" {
		t.Fatalf("templated command arg = %q", got)
	}
}

func TestBuildMaterializesVersionFileAndRestoresIt(t *testing.T) {
	root := t.TempDir()
	versionPath := filepath.Join(root, "wails.json")
	original := []byte("{\"info\":{\"productVersion\":\"0.0.1\",\"productName\":\"Demo\"}}\n")
	if err := os.WriteFile(versionPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	m := testManifest(t)
	m.Version = manifest.VersionSource{Env: "INSTALLER_VERSION", File: "wails.json", Path: "info.productVersion"}
	m.Targets[0].Build.Steps[0].Command = []string{
		os.Args[0], "-test.run=TestHelperProcess", "--", "read_file",
	}
	m.Targets[0].Build.Steps[0].Env = map[string]string{
		"GO_WANT_HELPER_PROCESS": "1",
		"FIXTURE_INPUT":          "wails.json",
		"FIXTURE_OUTPUT":         "build/out/app",
	}
	dist := filepath.Join(t.TempDir(), "dist")
	_, err := Build(m, BuildOptions{
		ProductRoot: root,
		DistDir:     dist,
		TargetID:    "linux-amd64",
		Version:     "2.3.4",
		Commit:      &protocol.CommitInfo{SHA: strings.Repeat("f", 40), Short: strings.Repeat("f", 12), Date: "2026-01-01T00:00:00Z"},
		Stdout:      io.Discard,
		Stderr:      io.Discard,
	})
	if err != nil {
		t.Fatalf("build with materialized version file: %v", err)
	}
	restored, err := os.ReadFile(versionPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != string(original) {
		t.Fatalf("version file after build = %q, want original %q", restored, original)
	}
	extracted := filepath.Join(t.TempDir(), "extracted")
	if _, err := archive.Extract(filepath.Join(dist, "linux-amd64", "demo-2.3.4-linux-amd64.zip"), "zip", extracted); err != nil {
		t.Fatalf("extract artifact: %v", err)
	}
	payload, err := os.ReadFile(filepath.Join(extracted, "payload", "app"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(payload), `"productVersion": "2.3.4"`) || !strings.Contains(string(payload), `"productName": "Demo"`) {
		t.Fatalf("build saw version file %q", payload)
	}
}

func TestFinalizeRejectsUnexpectedVersion(t *testing.T) {
	m := testManifest(t)
	dist := filepath.Join(t.TempDir(), "dist")
	if _, err := Build(m, BuildOptions{
		ProductRoot: t.TempDir(),
		DistDir:     dist,
		TargetID:    "linux-amd64",
		Version:     "1.2.3",
		Commit:      &protocol.CommitInfo{SHA: strings.Repeat("1", 40), Short: strings.Repeat("1", 12), Date: "2026-01-01T00:00:00Z"},
		Stdout:      io.Discard,
		Stderr:      io.Discard,
	}); err != nil {
		t.Fatalf("build release: %v", err)
	}
	if _, err := Finalize(m, FinalizeOptions{
		DistDir:         dist,
		Channel:         "stable",
		BaseURL:         "https://example.invalid/releases/v${version}",
		ExpectedVersion: "1.2.4",
	}); err == nil {
		t.Fatal("expected unexpected release version to fail finalization")
	}
	if _, err := Finalize(m, FinalizeOptions{
		DistDir:         dist,
		Channel:         "stable",
		BaseURL:         "https://example.invalid/releases/v${version}",
		ExpectedVersion: "1.2.3",
	}); err != nil {
		t.Fatalf("finalize with matching expected version: %v", err)
	}
}

func TestFinalizeOrSealRejectsUnexpectedVersion(t *testing.T) {
	m := testManifest(t)
	m.ReleaseSource = nil
	dist := filepath.Join(t.TempDir(), "dist")
	if _, err := Build(m, BuildOptions{
		ProductRoot: t.TempDir(),
		DistDir:     dist,
		TargetID:    "linux-amd64",
		Version:     "1.2.3",
		Commit:      &protocol.CommitInfo{SHA: strings.Repeat("2", 40), Short: strings.Repeat("2", 12), Date: "2026-01-01T00:00:00Z"},
		Stdout:      io.Discard,
		Stderr:      io.Discard,
	}); err != nil {
		t.Fatalf("build release: %v", err)
	}
	if _, _, _, err := FinalizeOrSeal(m, FinalizeOptions{
		DistDir:         dist,
		ExpectedVersion: "9.9.9",
	}); err == nil {
		t.Fatal("expected unexpected release version to fail sealing")
	}
}

func nativeTestManifest(t *testing.T, productRoot, id, goos, arch, format, entry, source string) *manifest.Manifest {
	t.Helper()
	ext := format
	if format == "tar.gz" {
		ext = "tar.gz"
	}
	m := &manifest.Manifest{
		SchemaVersion: 1,
		Product: manifest.Product{
			ID:        "demo",
			Name:      "Demo",
			Publisher: "HouByte",
		},
		Version:  manifest.VersionSource{Env: "DEMO_VERSION"},
		Channels: []manifest.Channel{{ID: "stable", Default: true}},
		Targets: []manifest.Target{{
			ID:        id,
			OS:        goos,
			Arch:      arch,
			Component: "app",
			Channels:  []string{"stable"},
			Build: manifest.BuildSpec{
				Runner: "runner",
				Steps: []manifest.Command{{
					Name:    "emit native package",
					Command: []string{os.Args[0], "-test.run=TestHelperProcess", "--", "write"},
					Env: map[string]string{
						"GO_WANT_HELPER_PROCESS": "1",
						"FIXTURE_OUTPUT":         source,
					},
				}},
			},
			Package: manifest.PackageSpec{
				Format:   format,
				Entry:    entry,
				Artifact: "demo-${version}-" + id + "." + ext,
				Source:   source,
			},
			Install: manifest.InstallSpec{
				Root:    filepath.Join(productRoot, "install"),
				Entry:   entry,
				DataDir: filepath.Join(productRoot, "data"),
			},
		}},
	}
	if format == "msi" {
		m.Targets[0].Install.MSIDirProperty = "INSTALLDIR"
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("native test manifest invalid: %v", err)
	}
	return m
}

func TestBuildNativePackageMetadata(t *testing.T) {
	commit := &protocol.CommitInfo{SHA: strings.Repeat("a", 40), Short: strings.Repeat("a", 12), Date: "2026-01-01T00:00:00Z"}
	m := nativeTestManifest(t, t.TempDir(), "windows-amd64", "windows", "amd64", "msi", "Demo.exe", "dist/demo.msi")
	dist := filepath.Join(t.TempDir(), "dist")
	release, err := Build(m, BuildOptions{
		ProductRoot: t.TempDir(),
		DistDir:     dist,
		TargetID:    "windows-amd64",
		Version:     "1.2.3",
		Commit:      commit,
		Stdout:      io.Discard,
		Stderr:      io.Discard,
	})
	if err != nil {
		t.Fatalf("build native package: %v", err)
	}
	if release.Package.Format != "msi" || release.Entrypoint != "Demo.exe" {
		t.Fatalf("unexpected release metadata: %+v", release)
	}
	if release.Package.Name != "demo-1.2.3-windows-amd64.msi" {
		t.Fatalf("artifact name = %q", release.Package.Name)
	}
	if _, err := Verify(m, dist, false); err != nil {
		t.Fatalf("verify native release: %v", err)
	}
}

func TestBuildSigningSkipsWithoutCredentialsAndRunsWithThem(t *testing.T) {
	commit := &protocol.CommitInfo{SHA: strings.Repeat("b", 40), Short: strings.Repeat("b", 12), Date: "2026-01-01T00:00:00Z"}
	m := nativeTestManifest(t, t.TempDir(), "macos-universal", "darwin", "universal", "dmg", "Demo.app", "dist/demo.dmg")
	marker := filepath.Join(t.TempDir(), "signing.marker")
	m.Targets[0].Signing = &manifest.SigningSpec{
		Required:    false,
		RequiresEnv: []string{"APPLE_CERTIFICATE"},
		Commands: []manifest.Command{{
			Name:    "record signing",
			Command: []string{os.Args[0], "-test.run=TestHelperProcess", "--", "record_env"},
			Env: map[string]string{
				"GO_WANT_HELPER_PROCESS": "1",
				"FIXTURE_OUTPUT":         marker,
				"FIXTURE_VALUE":          "signed",
			},
		}},
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("manifest with signing invalid: %v", err)
	}
	dist := filepath.Join(t.TempDir(), "dist")
	release, err := Build(m, BuildOptions{
		ProductRoot: t.TempDir(),
		DistDir:     dist,
		TargetID:    "macos-universal",
		Version:     "1.2.3",
		Commit:      commit,
		Stdout:      io.Discard,
		Stderr:      io.Discard,
	})
	if err != nil {
		t.Fatalf("build without credentials: %v", err)
	}
	if release.Signing.Verified {
		t.Fatal("signing must be skipped when required env is absent")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("signing command ran without credentials")
	}
	release, err = Build(m, BuildOptions{
		ProductRoot: t.TempDir(),
		DistDir:     dist,
		TargetID:    "macos-universal",
		Version:     "1.2.3",
		Commit:      commit,
		Env:         []string{"APPLE_CERTIFICATE=fake"},
		Stdout:      io.Discard,
		Stderr:      io.Discard,
	})
	if err != nil {
		t.Fatalf("build with credentials: %v", err)
	}
	if !release.Signing.Verified {
		t.Fatal("signing should be verified when credentials are provided")
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "signed" {
		t.Fatalf("signing marker = %q, %v", data, err)
	}
	m.Targets[0].Signing.Required = true
	if _, err := Build(m, BuildOptions{
		ProductRoot: t.TempDir(),
		DistDir:     dist,
		TargetID:    "macos-universal",
		Version:     "1.2.3",
		Commit:      commit,
		Stdout:      io.Discard,
		Stderr:      io.Discard,
	}); err == nil {
		t.Fatal("expected required signing without credentials to fail")
	}
}

func TestBuildPostCommandsReceiveArtifactPath(t *testing.T) {
	commit := &protocol.CommitInfo{SHA: strings.Repeat("c", 40), Short: strings.Repeat("c", 12), Date: "2026-01-01T00:00:00Z"}
	m := nativeTestManifest(t, t.TempDir(), "windows-amd64", "windows", "amd64", "msi", "Demo.exe", "dist/demo.msi")
	m.Targets[0].Signing = &manifest.SigningSpec{
		Required:    true,
		RequiresEnv: []string{"WINDOWS_CERTIFICATE"},
		PostCommands: []manifest.Command{{
			Name:    "append signature marker",
			Command: []string{os.Args[0], "-test.run=TestHelperProcess", "--", "append_artifact"},
			Env: map[string]string{
				"GO_WANT_HELPER_PROCESS": "1",
				"FIXTURE_SUFFIX":         "-signed",
			},
		}},
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("manifest with post commands invalid: %v", err)
	}
	dist := filepath.Join(t.TempDir(), "dist")
	release, err := Build(m, BuildOptions{
		ProductRoot: t.TempDir(),
		DistDir:     dist,
		TargetID:    "windows-amd64",
		Version:     "1.2.3",
		Commit:      commit,
		Env:         []string{"WINDOWS_CERTIFICATE=fake"},
		Stdout:      io.Discard,
		Stderr:      io.Discard,
	})
	if err != nil {
		t.Fatalf("build with post commands: %v", err)
	}
	if !release.Signing.Verified {
		t.Fatal("post command signing should mark signing verified")
	}
	artifactPath := filepath.Join(dist, "windows-amd64", release.Package.Name)
	data, err := os.ReadFile(artifactPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(data), "-signed") {
		t.Fatalf("post command did not receive INSTALLER_ARTIFACT: %q", data)
	}
	hash, err := archive.HashFile(artifactPath)
	if err != nil {
		t.Fatal(err)
	}
	if release.Package.SHA256 != hash {
		t.Fatal("artifact hash must be computed after post commands")
	}
}
