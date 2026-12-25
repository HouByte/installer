package release

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/HouByte/installer/internal/manifest"
)

func TestResolveVersionFromManifestTagAndInput(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "version.json"), []byte(`{"version":"0.1.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &manifest.Manifest{
		Version: manifest.VersionSource{File: "version.json", Path: "version"},
		ReleaseSource: &manifest.ReleaseSource{
			Type:       "github",
			Repository: "HouByte/demo",
			TagPrefix:  "v",
		},
	}
	emptyLookup := func(string) string { return "" }

	version, err := ResolveVersion(m, root, VersionOptions{Lookup: emptyLookup})
	if err != nil || version != "0.1.0" {
		t.Fatalf("manifest version = %q, %v", version, err)
	}
	version, err = ResolveVersion(m, root, VersionOptions{Version: "1.2.3", Lookup: emptyLookup})
	if err != nil || version != "1.2.3" {
		t.Fatalf("input version = %q, %v", version, err)
	}
	version, err = ResolveVersion(m, root, VersionOptions{Tag: "v1.2.3", Lookup: emptyLookup})
	if err != nil || version != "1.2.3" {
		t.Fatalf("tag version = %q, %v", version, err)
	}
	version, err = ResolveVersion(m, root, VersionOptions{Version: "1.2.3", Tag: "v1.2.3", Lookup: emptyLookup})
	if err != nil || version != "1.2.3" {
		t.Fatalf("matching input and tag version = %q, %v", version, err)
	}
	version, err = ResolveVersion(m, root, VersionOptions{Lookup: func(key string) string {
		if key == "INSTALLER_VERSION" {
			return "2.0.0"
		}
		return ""
	}})
	if err != nil || version != "2.0.0" {
		t.Fatalf("environment version = %q, %v", version, err)
	}
}

func TestResolveVersionRejectsMismatchAndInvalidTag(t *testing.T) {
	root := t.TempDir()
	m := &manifest.Manifest{
		Version: manifest.VersionSource{Env: "INSTALLER_VERSION"},
		ReleaseSource: &manifest.ReleaseSource{
			Type:       "github",
			Repository: "HouByte/demo",
			TagPrefix:  "release-",
		},
	}
	emptyLookup := func(string) string { return "" }
	if _, err := ResolveVersion(m, root, VersionOptions{Version: "1.2.3", Tag: "release-2.0.0", Lookup: emptyLookup}); err == nil {
		t.Fatal("expected mismatched version and tag to fail")
	}
	if _, err := ResolveVersion(m, root, VersionOptions{Tag: "v1.2.3", Lookup: emptyLookup}); err == nil {
		t.Fatal("expected wrong tag prefix to fail")
	}
	version, err := ResolveVersion(m, root, VersionOptions{Tag: "release-1.2.3", Lookup: emptyLookup})
	if err != nil || version != "1.2.3" {
		t.Fatalf("custom tag prefix version = %q, %v", version, err)
	}
	if _, err := ResolveVersion(m, root, VersionOptions{Version: "v1.2.3", Lookup: emptyLookup}); err == nil {
		t.Fatal("expected v-prefixed input version to fail")
	}
}

func TestMatrixRejectsInvalidVersion(t *testing.T) {
	m := testManifest(t)
	if _, err := Matrix(m, "v1.2.3"); err == nil {
		t.Fatal("expected tag-prefixed version to fail matrix generation")
	}
}
