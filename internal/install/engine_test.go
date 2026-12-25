package install

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HouByte/installer/internal/archive"
	"github.com/HouByte/installer/internal/manifest"
)

func installTestManifest(t *testing.T, root string) *manifest.Manifest {
	t.Helper()
	m := &manifest.Manifest{
		SchemaVersion: 1,
		Product: manifest.Product{
			ID:        "demo",
			Name:      "Demo",
			Publisher: "HouByte",
		},
		Version:  manifest.VersionSource{Env: "DEMO_VERSION"},
		Channels: []manifest.Channel{{ID: "stable", Default: true}, {ID: "beta", Prerelease: true}},
		Targets: []manifest.Target{{
			ID:        "linux-amd64",
			OS:        "linux",
			Arch:      "amd64",
			Component: "app",
			Channels:  []string{"stable", "beta"},
			Build: manifest.BuildSpec{
				Runner: "ubuntu-24.04",
				Steps: []manifest.Command{{
					Name:    "noop",
					Command: []string{"true"},
				}},
				Outputs: []manifest.Output{{From: "build/app", To: "payload/app"}},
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

func newTestEngine(t *testing.T, m *manifest.Manifest, root string) *Engine {
	t.Helper()
	engine, err := NewEngine(m, EngineOptions{
		StateRoot:  filepath.Join(root, "state"),
		TargetOS:   "linux",
		TargetArch: "amd64",
		HomeDir:    filepath.Join(root, "home"),
		Getenv:     func(string) string { return "" },
	})
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	return engine
}

func makeTestPackage(t *testing.T, dir, version string) (string, string) {
	t.Helper()
	work := filepath.Join(dir, "work-"+version)
	payload := filepath.Join(work, "payload")
	if err := os.MkdirAll(payload, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(payload, "app"), []byte("app-"+version), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(payload, "version.txt"), []byte(version), 0o600); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(dir, fmt.Sprintf("demo-%s-linux-amd64.zip", version))
	if err := archive.PackDirectory(work, archivePath, "zip"); err != nil {
		t.Fatal(err)
	}
	hash, err := archive.HashFile(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	return archivePath, hash
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func TestInstallLifecycle(t *testing.T) {
	root := t.TempDir()
	m := installTestManifest(t, root)
	engine := newTestEngine(t, m, root)
	packagesDir := filepath.Join(root, "packages")
	if err := os.MkdirAll(packagesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	zip1, sha1 := makeTestPackage(t, packagesDir, "1.0.0")
	zip2, sha2 := makeTestPackage(t, packagesDir, "2.0.0")

	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "user.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	installRoot := filepath.Join(root, "install")

	if _, err := engine.Install(context.Background(), InstallOptions{
		Version: "1.0.0", Archive: zip1, SHA256: strings.Repeat("0", 64),
	}); err == nil {
		t.Fatal("expected sha mismatch to fail install")
	}
	if _, err := os.Stat(installRoot); !os.IsNotExist(err) {
		t.Fatal("failed install must not create install root")
	}

	state, err := engine.Install(context.Background(), InstallOptions{Version: "1.0.0", Archive: zip1, SHA256: sha1})
	if err != nil {
		t.Fatalf("install 1.0.0: %v", err)
	}
	if state.Current.Version != "1.0.0" {
		t.Fatalf("installed version = %q", state.Current.Version)
	}
	if got := readFile(t, filepath.Join(installRoot, "app")); got != "app-1.0.0" {
		t.Fatalf("installed app = %q", got)
	}

	if _, err := engine.Update(context.Background(), UpdateOptions{Version: "2.0.0", Archive: zip2, SHA256: strings.Repeat("f", 64)}); err == nil {
		t.Fatal("expected bad update hash to fail")
	}
	state, err = engine.Status()
	if err != nil {
		t.Fatalf("status after failed update: %v", err)
	}
	if state.Current.Version != "1.0.0" || readFile(t, filepath.Join(installRoot, "app")) != "app-1.0.0" {
		t.Fatal("failed update changed the current installation")
	}

	state, err = engine.Update(context.Background(), UpdateOptions{Version: "2.0.0", Archive: zip2, SHA256: sha2})
	if err != nil {
		t.Fatalf("update 2.0.0: %v", err)
	}
	if state.Current.Version != "2.0.0" || state.Previous == nil || state.Previous.Version != "1.0.0" {
		t.Fatalf("unexpected state after update: %+v", state)
	}
	if got := readFile(t, filepath.Join(installRoot, "app")); got != "app-2.0.0" {
		t.Fatalf("updated app = %q", got)
	}
	if got := readFile(t, filepath.Join(dataDir, "user.txt")); got != "keep" {
		t.Fatalf("user data changed during update: %q", got)
	}

	if err := os.WriteFile(filepath.Join(installRoot, "app"), []byte("corrupt"), 0o700); err != nil {
		t.Fatal(err)
	}
	state, err = engine.Repair(RepairOptions{})
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if state.Current.Version != "2.0.0" || readFile(t, filepath.Join(installRoot, "app")) != "app-2.0.0" {
		t.Fatal("repair did not restore the current version")
	}

	cacheApp := filepath.Join(engine.cacheDir("2.0.0", "linux-amd64"), "payload", "app")
	if err := os.WriteFile(cacheApp, []byte("corrupt-cache"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Repair(RepairOptions{}); err == nil {
		t.Fatal("expected corrupted cache to be rejected by repair")
	}
	if got := readFile(t, filepath.Join(installRoot, "app")); got != "app-2.0.0" {
		t.Fatalf("failed repair changed installed app: %q", got)
	}

	state, err = engine.Rollback(RollbackOptions{})
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if state.Current.Version != "1.0.0" || state.Previous == nil || state.Previous.Version != "2.0.0" {
		t.Fatalf("unexpected state after rollback: %+v", state)
	}
	if got := readFile(t, filepath.Join(installRoot, "app")); got != "app-1.0.0" {
		t.Fatalf("rolled back app = %q", got)
	}

	if err := engine.Uninstall(UninstallOptions{}); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if _, err := os.Stat(installRoot); !os.IsNotExist(err) {
		t.Fatal("install root still exists after uninstall")
	}
	if got := readFile(t, filepath.Join(dataDir, "user.txt")); got != "keep" {
		t.Fatalf("uninstall without purge removed user data: %q", got)
	}
	if _, err := engine.Status(); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("status after uninstall = %v, want ErrNotInstalled", err)
	}

	if _, err := engine.Install(context.Background(), InstallOptions{Version: "2.0.0", Archive: zip2, SHA256: sha2}); err != nil {
		t.Fatalf("reinstall after uninstall: %v", err)
	}
	if err := engine.Uninstall(UninstallOptions{PurgeData: true}); err != nil {
		t.Fatalf("uninstall with purge: %v", err)
	}
	if _, err := os.Stat(dataDir); !os.IsNotExist(err) {
		t.Fatal("uninstall --purge-data left the data directory")
	}
}

func TestRecoverInterruptedReplace(t *testing.T) {
	root := t.TempDir()
	m := installTestManifest(t, root)
	engine := newTestEngine(t, m, root)
	packagesDir := filepath.Join(root, "packages")
	if err := os.MkdirAll(packagesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	zip1, sha1 := makeTestPackage(t, packagesDir, "1.0.0")
	zip2, sha2 := makeTestPackage(t, packagesDir, "2.0.0")
	state, err := engine.Install(context.Background(), InstallOptions{Version: "1.0.0", Archive: zip1, SHA256: sha1})
	if err != nil {
		t.Fatal(err)
	}
	target, _ := m.Target("linux-amd64")
	payloadDir, err := engine.ensureCachedPayload(context.Background(), target, "2.0.0", zip2, sha2)
	if err != nil {
		t.Fatal(err)
	}
	installRoot := filepath.Join(root, "install")
	parent := filepath.Dir(installRoot)
	base := filepath.Base(installRoot)
	txID := "interrupted-replace"
	staging := filepath.Join(parent, "."+base+".installer-new-"+txID)
	backup := filepath.Join(parent, "."+base+".installer-old-"+txID)
	if err := archive.CopyTree(payloadDir, staging); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(installRoot, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(staging, installRoot); err != nil {
		t.Fatal(err)
	}
	nextState := *state
	nextState.Current = VersionRecord{
		Version:       "2.0.0",
		ArchiveSHA256: sha2,
		PackageName:   "demo-2.0.0-linux-amd64.zip",
		Format:        "zip",
		InstalledAt:   nowString(),
	}
	nextState.LastTransaction = txID
	if err := writeJournal(engine.StateRoot, Journal{
		SchemaVersion:  stateSchemaVersion,
		Kind:           "replace",
		ID:             txID,
		ProductID:      m.Product.ID,
		TargetID:       "linux-amd64",
		InstallRoot:    installRoot,
		StagingPath:    staging,
		BackupPath:     backup,
		Phase:          "new-moved",
		HadPrevious:    true,
		CommittedState: nextState,
	}); err != nil {
		t.Fatal(err)
	}
	recovered, err := engine.Status()
	if err != nil {
		t.Fatalf("recover status: %v", err)
	}
	if recovered.Current.Version != "1.0.0" {
		t.Fatalf("recovered version = %q", recovered.Current.Version)
	}
	if got := readFile(t, filepath.Join(installRoot, "app")); got != "app-1.0.0" {
		t.Fatalf("recovered app = %q", got)
	}
	if pathExists(backup) || pathExists(filepath.Join(engine.StateRoot, "journal.json")) {
		t.Fatal("recovery left transaction artifacts behind")
	}
}
