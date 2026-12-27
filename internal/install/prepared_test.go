package install

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/HouByte/installer/internal/protocol"
)

func TestPrepareAndApplyCachedUpdate(t *testing.T) {
	root := t.TempDir()
	m := installTestManifest(t, root)
	engine := newTestEngine(t, m, root)
	packages := filepath.Join(root, "packages")
	if err := os.MkdirAll(packages, 0o700); err != nil {
		t.Fatal(err)
	}
	zip1, sha1 := makeTestPackage(t, packages, "1.0.0")
	zip2, sha2 := makeTestPackage(t, packages, "2.0.0")
	if _, err := engine.Install(context.Background(), InstallOptions{Version: "1.0.0", Archive: zip1, SHA256: sha1}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(zip2)
	if err != nil {
		t.Fatal(err)
	}
	var phases []string
	prepared, err := engine.Prepare(context.Background(), PrepareOptions{
		TargetID: "linux-amd64",
		Version:  "2.0.0",
		Archive:  zip2,
		SHA256:   sha2,
		Size:     info.Size(),
		Channel:  "stable",
		Progress: func(progress Progress) { phases = append(phases, progress.Phase) },
	})
	if err != nil {
		t.Fatalf("prepare update: %v", err)
	}
	if prepared.Path == "" || filepath.Base(prepared.Path) != "linux-amd64.json" {
		t.Fatalf("unexpected prepared path %q", prepared.Path)
	}
	loaded, err := engine.LoadPreparedRelease(prepared.Path)
	if err != nil {
		t.Fatalf("load prepared release: %v", err)
	}
	if loaded.Version != "2.0.0" || loaded.ArchiveSHA256 != sha2 || loaded.Kind != protocol.PreparedReleaseKind {
		t.Fatalf("unexpected prepared metadata: %+v", loaded)
	}
	if state, err := engine.Status(); err != nil || state.Current.Version != "1.0.0" {
		t.Fatalf("prepare changed installed state: state=%+v err=%v", state, err)
	}
	seen := map[string]bool{}
	for _, phase := range phases {
		seen[phase] = true
	}
	if !seen["downloading"] || !seen["verifying"] {
		t.Fatalf("prepare phases = %v, want downloading and verifying", phases)
	}
	phases = nil
	state, err := engine.ApplyPrepared(context.Background(), prepared.Path, func(progress Progress) { phases = append(phases, progress.Phase) })
	if err != nil {
		t.Fatalf("apply prepared update: %v", err)
	}
	if state.Current.Version != "2.0.0" || readFile(t, filepath.Join(root, "install", "app")) != "app-2.0.0" {
		t.Fatalf("unexpected state after prepared update: %+v", state)
	}
	seen = map[string]bool{}
	for _, phase := range phases {
		seen[phase] = true
	}
	if !seen["verifying"] || !seen["installing"] {
		t.Fatalf("apply phases = %v, want verifying and installing", phases)
	}
}

func TestPreparedUpdateRejectsCorruptCache(t *testing.T) {
	root := t.TempDir()
	m := installTestManifest(t, root)
	engine := newTestEngine(t, m, root)
	packages := filepath.Join(root, "packages")
	if err := os.MkdirAll(packages, 0o700); err != nil {
		t.Fatal(err)
	}
	zip1, sha1 := makeTestPackage(t, packages, "1.0.0")
	zip2, sha2 := makeTestPackage(t, packages, "2.0.0")
	zip3, sha3 := makeTestPackage(t, packages, "3.0.0")
	if _, err := engine.Install(context.Background(), InstallOptions{Version: "1.0.0", Archive: zip1, SHA256: sha1}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Update(context.Background(), UpdateOptions{Version: "2.0.0", Archive: zip2, SHA256: sha2}); err != nil {
		t.Fatal(err)
	}
	prepared, err := engine.Prepare(context.Background(), PrepareOptions{Version: "3.0.0", Archive: zip3, SHA256: sha3, Channel: "stable"})
	if err != nil {
		t.Fatal(err)
	}
	cacheApp := filepath.Join(engine.cacheDir("3.0.0", "linux-amd64"), "payload", "app")
	if err := os.WriteFile(cacheApp, []byte("tampered"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.ApplyPrepared(context.Background(), prepared.Path, nil); ErrorCode(err) != ErrorChecksumMismatch {
		t.Fatalf("corrupt cache error = %v, code = %q", err, ErrorCode(err))
	}
	state, err := engine.Status()
	if err != nil || state.Current.Version != "2.0.0" {
		t.Fatalf("corrupt prepared update changed state: state=%+v err=%v", state, err)
	}
}

func TestPrepareRejectsSizeMismatchAndUnsafeResultPath(t *testing.T) {
	root := t.TempDir()
	m := installTestManifest(t, root)
	engine := newTestEngine(t, m, root)
	packages := filepath.Join(root, "packages")
	if err := os.MkdirAll(packages, 0o700); err != nil {
		t.Fatal(err)
	}
	zip, sha := makeTestPackage(t, packages, "2.0.0")
	info, err := os.Stat(zip)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Prepare(context.Background(), PrepareOptions{Version: "2.0.0", Archive: zip, SHA256: sha, Size: info.Size() - 1, Channel: "stable"}); ErrorCode(err) != ErrorPackageSize {
		t.Fatalf("size mismatch error = %v, code = %q", err, ErrorCode(err))
	}
	if err := engine.ValidateExternalPath(filepath.Join(root, "install", "update-result.json"), "linux-amd64"); err == nil {
		t.Fatal("expected result path inside install root to fail")
	}
	if err := engine.ValidateExternalPath(filepath.Join(root, "update-result.json"), "linux-amd64"); err != nil {
		t.Fatalf("safe result path rejected: %v", err)
	}
}
