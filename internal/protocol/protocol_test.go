package protocol

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func validRelease() Release {
	return Release{
		SchemaVersion: SchemaVersion,
		ProductID:     "demo",
		TargetID:      "linux-amd64",
		Component:     "app",
		Version:       "1.2.3",
		OS:            "linux",
		Arch:          "amd64",
		Package: ReleasePackage{
			Name:   "demo-1.2.3-linux-amd64.zip",
			Format: "zip",
			SHA256: strings.Repeat("a", 64),
			Size:   123,
		},
		Entrypoint: "payload/app",
		Commit: CommitInfo{
			SHA:   strings.Repeat("b", 40),
			Short: strings.Repeat("b", 12),
			Date:  "2026-01-01T00:00:00Z",
		},
		BuiltAt: "2026-01-01T00:00:00Z",
		Signing: SigningInfo{Required: false, Verified: false},
	}
}

func TestReleaseValidate(t *testing.T) {
	release := validRelease()
	if err := release.Validate(); err != nil {
		t.Fatalf("valid release rejected: %v", err)
	}
	release.Signing = SigningInfo{Required: true, Verified: false}
	if err := release.Validate(); err == nil {
		t.Fatal("expected unverified required signing to fail")
	}
	release = validRelease()
	release.Package.SHA256 = "XYZ"
	if err := release.Validate(); err == nil {
		t.Fatal("expected invalid sha256 to fail")
	}
	release = validRelease()
	release.Entrypoint = "payload/../escape"
	if err := release.Validate(); err == nil {
		t.Fatal("expected unsafe entrypoint to fail")
	}
}

func TestUpdateFeedValidate(t *testing.T) {
	feed := UpdateFeed{
		SchemaVersion: SchemaVersion,
		ProductID:     "demo",
		Channel:       "stable",
		GeneratedAt:   "2026-01-01T00:00:00Z",
		Releases: []FeedRelease{{
			Version:    "1.2.3",
			ReleasedAt: "2026-01-01T00:00:00Z",
			Targets: []FeedTarget{{
				TargetID: "linux-amd64",
				OS:       "linux",
				Arch:     "amd64",
				URL:      "https://example.invalid/demo.zip",
				SHA256:   strings.Repeat("a", 64),
				Size:     123,
			}},
		}},
	}
	if err := feed.Validate(); err != nil {
		t.Fatalf("valid feed rejected: %v", err)
	}
	feed.Releases[0].Targets[0].TargetID = ""
	if err := feed.Validate(); err == nil {
		t.Fatal("expected missing target_id to fail")
	}
	feed.Releases[0].Targets[0].TargetID = "linux-amd64"
	feed.Releases[0].Targets[0].URL = "http://example.invalid/demo.zip"
	if err := feed.Validate(); err == nil {
		t.Fatal("expected http URL to fail")
	}
}

func TestChecksumsRoundTrip(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "b.txt"), []byte("b"), 0o600); err != nil {
		t.Fatal(err)
	}
	checksums := Checksums{
		"a.txt":     "ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb",
		"sub/b.txt": "3e23e8160039594a33894f6564e1b1348bbd7a0088d42c4acb73eeaed59c009d",
	}
	data := FormatChecksums(checksums)
	parsed, err := ParseChecksums(data)
	if err != nil {
		t.Fatalf("parse formatted checksums: %v", err)
	}
	if len(parsed) != 2 {
		t.Fatalf("parsed checksums = %d", len(parsed))
	}
	if err := VerifyChecksums(root, parsed); err != nil {
		t.Fatalf("verify checksums: %v", err)
	}
	sumsPath := filepath.Join(root, "SHA256SUMS")
	if err := WriteChecksums(sumsPath, checksums); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyChecksums(root, parsed); err == nil {
		t.Fatal("expected tampered file to fail checksum verification")
	}
	if _, err := ParseChecksums([]byte(strings.Repeat("a", 64) + "  ../escape\n")); err == nil {
		t.Fatal("expected unsafe checksum path to fail")
	}
}

func TestReleaseValidateNativeFormats(t *testing.T) {
	dmg := validRelease()
	dmg.OS = "darwin"
	dmg.Arch = "universal"
	dmg.Package.Format = "dmg"
	dmg.Package.Name = "demo.dmg"
	dmg.Entrypoint = "Demo.app"
	if err := dmg.Validate(); err != nil {
		t.Fatalf("valid dmg release rejected: %v", err)
	}
	msi := validRelease()
	msi.OS = "windows"
	msi.Package.Format = "msi"
	msi.Package.Name = "demo.msi"
	msi.Entrypoint = "Demo.exe"
	if err := msi.Validate(); err != nil {
		t.Fatalf("valid msi release rejected: %v", err)
	}
	mismatch := validRelease()
	mismatch.Package.Format = "dmg"
	mismatch.Entrypoint = "Demo.app"
	if err := mismatch.Validate(); err == nil {
		t.Fatal("expected dmg release for linux to fail")
	}
	zip := validRelease()
	zip.Entrypoint = "app"
	if err := zip.Validate(); err == nil {
		t.Fatal("expected zip entrypoint outside payload/ to fail")
	}
}
