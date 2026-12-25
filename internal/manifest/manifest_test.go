package manifest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestLoadFlankerManifest(t *testing.T) {
	m, err := Load("../../products/flanker/product.yaml")
	if err != nil {
		t.Fatalf("load Flanker manifest: %v", err)
	}
	if m.Product.ID != "flanker" {
		t.Fatalf("product id = %q", m.Product.ID)
	}
	if len(m.Targets) != 3 {
		t.Fatalf("targets = %d, want 3", len(m.Targets))
	}
	if m.DefaultChannel() != "stable" {
		t.Fatalf("default channel = %q", m.DefaultChannel())
	}
	if m.ReleaseSource == nil || m.ReleaseSource.Type != "github" || m.ReleaseSource.Repository != "HouByte/flanker" {
		t.Fatalf("unexpected release source: %+v", m.ReleaseSource)
	}
}

func TestLoadProductTemplate(t *testing.T) {
	m, err := Load("../../templates/product/release/product.yaml")
	if err != nil {
		t.Fatalf("load product template: %v", err)
	}
	if m.Product.ID != "sample-app" || len(m.Targets) != 1 {
		t.Fatalf("unexpected template manifest: %+v", m)
	}
	version, err := ResolveVersion(m, "../../templates/product", nil)
	if err != nil {
		t.Fatalf("resolve template version: %v", err)
	}
	if version != "0.1.0" {
		t.Fatalf("template version = %q", version)
	}
}

func TestLoadRejectsUnknownField(t *testing.T) {
	data, err := os.ReadFile("../../products/flanker/product.yaml")
	if err != nil {
		t.Fatal(err)
	}
	modified := strings.Replace(string(data), "schema_version: 1", "schema_version: 1\nunexpected: true", 1)
	if _, err := LoadBytes([]byte(modified)); err == nil {
		t.Fatal("expected unknown field to be rejected")
	}
}

func TestSemanticValidationRejectsDuplicateDefaultChannel(t *testing.T) {
	data, err := os.ReadFile("../../products/flanker/product.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m, err := LoadBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	m.Channels[1].Default = true
	encoded, err := yaml.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBytes(encoded); err == nil {
		t.Fatal("expected duplicate default channel to be rejected")
	}
}

func TestResolveVersionFromFileAndEnv(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "wails.json"), []byte(`{"info":{"productVersion":"1.2.3"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fileManifest := &Manifest{Version: VersionSource{File: "wails.json", Path: "info.productVersion"}}
	version, err := ResolveVersion(fileManifest, root, nil)
	if err != nil {
		t.Fatalf("resolve file version: %v", err)
	}
	if version != "1.2.3" {
		t.Fatalf("version = %q", version)
	}
	envManifest := &Manifest{Version: VersionSource{Env: "DEMO_VERSION"}}
	version, err = ResolveVersion(envManifest, root, func(key string) string {
		if key == "DEMO_VERSION" {
			return "2.0.0"
		}
		return ""
	})
	if err != nil || version != "2.0.0" {
		t.Fatalf("resolve env version = %q, %v", version, err)
	}
}

func TestValidateRejectsReservedEnvironmentOverride(t *testing.T) {
	data, err := os.ReadFile("../../products/flanker/product.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m, err := LoadBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	if m.Targets[0].Build.Steps[0].Env == nil {
		m.Targets[0].Build.Steps[0].Env = map[string]string{}
	}
	m.Targets[0].Build.Steps[0].Env["INSTALLER_VERSION"] = "9.9.9"
	if err := m.Validate(); err == nil {
		t.Fatal("expected reserved INSTALLER_ environment override to fail")
	}
}
