package manifest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestLoadReusableFixture(t *testing.T) {
	m, err := Load("../../tests/fixtures/reusable-product/release/product.yaml")
	if err != nil {
		t.Fatalf("load reusable fixture: %v", err)
	}
	if m.Product.ID != "reusable-smoke" {
		t.Fatalf("product id = %q", m.Product.ID)
	}
	if len(m.Targets) != 1 {
		t.Fatalf("targets = %d, want 1", len(m.Targets))
	}
	if m.DefaultChannel() != "stable" {
		t.Fatalf("default channel = %q", m.DefaultChannel())
	}
	if m.ReleaseSource == nil || m.ReleaseSource.Type != "github" || m.ReleaseSource.Repository != "HouByte/installer" {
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
	version, err := ResolveVersion(m, "../../templates/product", func(key string) string {
		if key == "INSTALLER_VERSION" {
			return "0.1.0"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("resolve template version: %v", err)
	}
	if version != "0.1.0" {
		t.Fatalf("template version = %q", version)
	}
}

func TestLoadRejectsUnknownField(t *testing.T) {
	data, err := os.ReadFile("../../templates/product/release/product.yaml")
	if err != nil {
		t.Fatal(err)
	}
	modified := strings.Replace(string(data), "schema_version: 1", "schema_version: 1\nunexpected: true", 1)
	if _, err := LoadBytes([]byte(modified)); err == nil {
		t.Fatal("expected unknown field to be rejected")
	}
}

func TestSemanticValidationRejectsDuplicateDefaultChannel(t *testing.T) {
	data, err := os.ReadFile("../../templates/product/release/product.yaml")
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
	data, err := os.ReadFile("../../templates/product/release/product.yaml")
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

func TestResolveVersionPrefersEnvWhenFileIsAlsoDeclared(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "wails.json"), []byte(`{"info":{"productVersion":"1.2.3"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Manifest{Version: VersionSource{Env: "INSTALLER_VERSION", File: "wails.json", Path: "info.productVersion"}}
	version, err := ResolveVersion(m, root, func(key string) string {
		if key == "INSTALLER_VERSION" {
			return "9.8.7"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("resolve version: %v", err)
	}
	if version != "9.8.7" {
		t.Fatalf("version = %q, want 9.8.7", version)
	}
}

func TestMaterializeVersionJSONIsTemporary(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "wails.json")
	original := []byte("{\n  \"info\": {\n    \"productVersion\": \"1.2.3\",\n    \"productName\": \"Demo\"\n  },\n  \"frontend:install\": \"npm ci\"\n}\n")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Manifest{Version: VersionSource{Env: "INSTALLER_VERSION", File: "wails.json", Path: "info.productVersion"}}
	restore, err := MaterializeVersion(m, root, "2.4.6")
	if err != nil {
		t.Fatalf("materialize version: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Info struct {
			ProductVersion string `json:"productVersion"`
			ProductName    string `json:"productName"`
		} `json:"info"`
		FrontendInstall string `json:"frontend:install"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("parse materialized JSON: %v", err)
	}
	if doc.Info.ProductVersion != "2.4.6" || doc.Info.ProductName != "Demo" || doc.FrontendInstall != "npm ci" {
		t.Fatalf("materialized document = %+v", doc)
	}
	if err := restore(); err != nil {
		t.Fatalf("restore version file: %v", err)
	}
	restored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != string(original) {
		t.Fatalf("restored file = %q, want %q", restored, original)
	}
}

func TestMaterializeVersionYAMLIsTemporary(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "project.yaml")
	original := []byte("# release metadata\ninfo:\n  productVersion: 1.2.3\n  productName: Demo\nother: true\n")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Manifest{Version: VersionSource{File: "project.yaml", Path: "info.productVersion"}}
	restore, err := MaterializeVersion(m, root, "2.4.6")
	if err != nil {
		t.Fatalf("materialize version: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "productVersion: 2.4.6") || !strings.Contains(string(data), "productName: Demo") {
		t.Fatalf("materialized YAML = %q", data)
	}
	if err := restore(); err != nil {
		t.Fatalf("restore version file: %v", err)
	}
	restored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != string(original) {
		t.Fatalf("restored file = %q, want %q", restored, original)
	}
}

func TestValidateAllowsEnvWithVersionFile(t *testing.T) {
	data, err := os.ReadFile("../../templates/product/release/product.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m, err := LoadBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	m.Version = VersionSource{Env: "INSTALLER_VERSION", File: "wails.json", Path: "info.productVersion"}
	if err := m.Validate(); err != nil {
		t.Fatalf("validate combined version source: %v", err)
	}
}

func TestValidateRejectsUnknownBuildCommandTemplate(t *testing.T) {
	data, err := os.ReadFile("../../templates/product/release/product.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m, err := LoadBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	m.Targets[0].Build.Steps[0].Command = []string{"sh", "-c", "echo ${missing}"}
	if err := m.Validate(); err == nil {
		t.Fatal("expected unknown build command template variable to fail validation")
	}
}

func TestLoadNativeFixture(t *testing.T) {
	m, err := Load("../../tests/fixtures/native-product/release/product.yaml")
	if err != nil {
		t.Fatalf("load native fixture: %v", err)
	}
	if len(m.Targets) != 2 {
		t.Fatalf("targets = %d, want 2", len(m.Targets))
	}
	mac, ok := m.Target("macos-universal")
	if !ok || mac.Package.Format != "dmg" || mac.Package.Source == "" || mac.Signing == nil || mac.Signing.Verify != "notarized" {
		t.Fatalf("unexpected macOS target: %+v", mac)
	}
	win, ok := m.Target("windows-amd64")
	if !ok || win.Package.Format != "msi" || win.Install.MSIDirProperty != "INSTALLDIR" || win.Signing == nil || win.Signing.Verify != "authenticode" {
		t.Fatalf("unexpected Windows target: %+v", win)
	}
}

func TestValidateRejectsNativePackageWithoutSource(t *testing.T) {
	m, err := Load("../../tests/fixtures/native-product/release/product.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m.Targets[0].Package.Source = ""
	if err := m.Validate(); err == nil {
		t.Fatal("expected dmg package without source to fail")
	}
}

func TestValidateRejectsNativePackageOutputs(t *testing.T) {
	m, err := Load("../../tests/fixtures/native-product/release/product.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m.Targets[0].Build.Outputs = []Output{{From: "build/app", To: "payload/app"}}
	if err := m.Validate(); err == nil {
		t.Fatal("expected native package with build outputs to fail")
	}
}

func TestValidateRejectsPayloadPackageWithoutOutputs(t *testing.T) {
	m, err := Load("../../templates/product/release/product.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m.Targets[0].Build.Outputs = nil
	if err := m.Validate(); err == nil {
		t.Fatal("expected payload package without build outputs to fail")
	}
}

func TestValidateRejectsVerifyModeOnWrongPlatform(t *testing.T) {
	m, err := Load("../../tests/fixtures/native-product/release/product.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m.Targets[0].Signing.Verify = "authenticode"
	if err := m.Validate(); err == nil {
		t.Fatal("expected authenticode verification on darwin to fail")
	}
}

func TestValidateRejectsInvalidRequiresEnv(t *testing.T) {
	m, err := Load("../../tests/fixtures/native-product/release/product.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m.Targets[0].Signing.RequiresEnv = []string{"lowercase"}
	if err := m.Validate(); err == nil {
		t.Fatal("expected invalid requires_env name to fail")
	}
}

func TestValidateRejectsMSIPropertyOnOtherFormats(t *testing.T) {
	data, err := os.ReadFile("../../templates/product/release/product.yaml")
	if err != nil {
		t.Fatal(err)
	}
	modified := strings.Replace(string(data), "    install:\n", "    install:\n      msi_dir_property: INSTALLDIR\n", 1)
	if _, err := LoadBytes([]byte(modified)); err == nil {
		t.Fatal("expected msi_dir_property on non-msi target to fail")
	}
}
