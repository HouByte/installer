//go:build windows

package cli

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/HouByte/installer/internal/archive"
	"github.com/HouByte/installer/internal/install"
	"github.com/HouByte/installer/internal/manifest"
	"gopkg.in/yaml.v3"
)

func TestWindowsRunningExecutableDefersCleanupAndRelaunches(t *testing.T) {
	root := t.TempDir()
	targetID := runtime.GOOS + "-" + runtime.GOARCH
	stateDir := filepath.Join(root, "state")
	sourcePath := filepath.Join(root, "demo.go")
	source := `package main

import (
	"os"
	"time"
)

func main() {
	if path := os.Getenv("DEMO_READY"); path != "" {
		_ = os.WriteFile(path, []byte("ready"), 0600)
		for {
			time.Sleep(time.Hour)
		}
	}
	if path := os.Getenv("DEMO_LAUNCH_MARKER"); path != "" {
		_ = os.WriteFile(path, []byte("launched"), 0600)
	}
}
`
	if err := os.WriteFile(sourcePath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	exePath := filepath.Join(root, "Demo.exe")
	build := exec.Command("go", "build", "-trimpath", "-o", exePath, sourcePath)
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build demo.exe: %v\n%s", err, output)
	}
	exeData, err := os.ReadFile(exePath)
	if err != nil {
		t.Fatal(err)
	}
	makePackage := func(version string) (string, string) {
		work := filepath.Join(root, "work-"+version)
		payload := filepath.Join(work, "payload")
		if err := os.MkdirAll(payload, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(payload, "Demo.exe"), exeData, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(payload, "version.txt"), []byte(version), 0o600); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, "demo-"+version+".zip")
		if err := archive.PackDirectory(work, path, "zip"); err != nil {
			t.Fatal(err)
		}
		sha, err := archive.HashFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return path, sha
	}
	zip1, sha1 := makePackage("1.0.0")
	zip2, sha2 := makePackage("2.0.0")
	zip3, sha3 := makePackage("3.0.0")
	m := &manifest.Manifest{
		SchemaVersion: 1,
		Product:       manifest.Product{ID: "demo", Name: "Demo", Publisher: "HouByte"},
		Version:       manifest.VersionSource{Env: "DEMO_VERSION"},
		Channels:      []manifest.Channel{{ID: "stable", Default: true}},
		Targets: []manifest.Target{{
			ID: targetID, OS: runtime.GOOS, Arch: runtime.GOARCH, Component: "app", Channels: []string{"stable"},
			Build: manifest.BuildSpec{
				Runner:  "windows-2022",
				Steps:   []manifest.Command{{Name: "noop", Command: []string{"go", "version"}}},
				Outputs: []manifest.Output{{From: "build/Demo.exe", To: "payload/Demo.exe"}},
			},
			Package: manifest.PackageSpec{Format: "zip", Entry: "Demo.exe", Artifact: "demo-${version}-${target_id}.zip"},
			Install: manifest.InstallSpec{Root: filepath.Join(root, "install"), Entry: "Demo.exe", DataDir: filepath.Join(root, "data")},
		}},
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("manifest: %v", err)
	}
	manifestData, err := yaml.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(root, "product.yaml")
	if err := os.WriteFile(manifestPath, manifestData, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := runUpdateTestCLI(t, "install", "--manifest", manifestPath, "--state-dir", stateDir, "--version", "1.0.0", "--archive", zip1, "--sha256", sha1); code != 0 {
		t.Fatalf("install failed (%d): stdout=%s stderr=%s", code, stdout, stderr)
	}
	code, stdout, stderr := runUpdateTestCLI(t, "update", "--manifest", manifestPath, "--state-dir", stateDir, "--version", "2.0.0", "--archive", zip2, "--sha256", sha2, "--prepare")
	if code != 0 {
		t.Fatalf("prepare failed (%d): stdout=%s stderr=%s", code, stdout, stderr)
	}
	var preparedOutput struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(stdout), &preparedOutput); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = runUpdateTestCLI(t, "update", "--manifest", manifestPath, "--state-dir", stateDir, "--version", "3.0.0", "--archive", zip3, "--sha256", sha3, "--prepare")
	if code != 0 {
		t.Fatalf("prepare 3.0.0 failed (%d): stdout=%s stderr=%s", code, stdout, stderr)
	}
	var preparedOutput3 struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(stdout), &preparedOutput3); err != nil {
		t.Fatal(err)
	}
	engine, err := install.NewEngine(m, install.EngineOptions{StateRoot: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := engine.LoadPreparedRelease(preparedOutput.Path)
	if err != nil {
		t.Fatal(err)
	}
	installedExe := filepath.Join(root, "install", "Demo.exe")
	readyPath := filepath.Join(root, "ready.txt")
	running := exec.Command(installedExe)
	running.Env = append(os.Environ(), "DEMO_READY="+readyPath)
	if err := running.Start(); err != nil {
		t.Fatalf("start installed exe: %v", err)
	}
	t.Cleanup(func() {
		if running.Process != nil {
			_ = running.Process.Kill()
		}
	})
	if err := waitForFile(readyPath, 10*time.Second); err != nil {
		t.Fatalf("installed exe did not start: %v", err)
	}
	state, err := engine.Update(context.Background(), install.UpdateOptions{Prepared: prepared})
	if err != nil {
		t.Fatalf("replace while old executable remained in backup: %v", err)
	}
	if state.Current.Version != "2.0.0" {
		t.Fatalf("committed update state = %+v", state)
	}
	if got, err := os.ReadFile(filepath.Join(root, "install", "version.txt")); err != nil || string(got) != "2.0.0" {
		t.Fatalf("committed executable payload: %q, %v", got, err)
	}
	if err := running.Process.Kill(); err != nil {
		t.Fatalf("stop installed exe: %v", err)
	}
	_, _ = running.Process.Wait()
	state, err = engine.Status()
	if err != nil || state.Current.Version != "2.0.0" {
		t.Fatalf("recover deferred cleanup state = %+v, err = %v", state, err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "journal.json")); !os.IsNotExist(err) {
		t.Fatalf("deferred cleanup left journal behind: %v", err)
	}

	launchMarker := filepath.Join(root, "launched.txt")
	t.Setenv("DEMO_LAUNCH_MARKER", launchMarker)
	resultPath := filepath.Join(root, "update-result.json")
	code, stdout, stderr = runUpdateTestCLI(t, "update", "--manifest", manifestPath, "--state-dir", stateDir, "--release", preparedOutput3.Path, "--wait-pid", intString(exitedUpdatePID(t)), "--relaunch", installedExe, "--result-file", resultPath)
	if code != 0 {
		t.Fatalf("helper update failed (%d): stdout=%s stderr=%s", code, stdout, stderr)
	}
	if err := waitForFile(launchMarker, 10*time.Second); err != nil {
		t.Fatalf("relaunched exe did not run: %v", err)
	}
	assertUpdateResult(t, resultPath, "updated", "2.0.0", "3.0.0", "")
	state, err = engine.Status()
	if err != nil || state.Current.Version != "3.0.0" {
		t.Fatalf("relaunched update state = %+v, err = %v", state, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "install", "version.txt")); err != nil || string(got) != "3.0.0" {
		t.Fatalf("relaunched executable payload: %q, %v", got, err)
	}
}

func waitForFile(path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return &os.PathError{Op: "wait", Path: path, Err: os.ErrDeadlineExceeded}
		}
		time.Sleep(50 * time.Millisecond)
	}
}
