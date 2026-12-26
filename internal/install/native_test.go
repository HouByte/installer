package install

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/HouByte/installer/internal/archive"
	"github.com/HouByte/installer/internal/manifest"
)

func nativeInstallManifest(t *testing.T, root, targetID, goos, arch, format, entry, verify string) *manifest.Manifest {
	t.Helper()
	ext := format
	outputs := []manifest.Output(nil)
	if format == "zip" || format == "tar.gz" {
		outputs = []manifest.Output{{From: "build/app", To: "payload/app"}}
	}
	target := manifest.Target{
		ID:        targetID,
		OS:        goos,
		Arch:      arch,
		Component: "app",
		Channels:  []string{"stable"},
		Build: manifest.BuildSpec{
			Runner:  "runner",
			Steps:   []manifest.Command{{Name: "noop", Command: []string{"go", "version"}}},
			Outputs: outputs,
		},
		Package: manifest.PackageSpec{
			Format:   format,
			Entry:    entry,
			Artifact: "demo-${version}-" + targetID + "." + ext,
		},
		Install: manifest.InstallSpec{
			Root:    filepath.Join(root, "install"),
			Entry:   entry,
			DataDir: filepath.Join(root, "data"),
		},
	}
	if format == "dmg" || format == "msi" {
		target.Package.Source = "dist/demo." + ext
	}
	if format == "msi" {
		target.Install.MSIDirProperty = "INSTALLDIR"
	}
	if verify != "" {
		target.Signing = &manifest.SigningSpec{Required: false, Verify: verify}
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
		Targets:  []manifest.Target{target},
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("native install test manifest invalid: %v", err)
	}
	return m
}

func TestInstallMSIDelegatedLifecycle(t *testing.T) {
	root := t.TempDir()
	m := nativeInstallManifest(t, root, "windows-amd64", "windows", "amd64", "msi", "Demo.exe", "")
	installRoot := filepath.Join(root, "install")
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "user.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	execFn := func(ctx context.Context, dir string, env []string, name string, args ...string) (int, error) {
		calls = append(calls, append([]string{name}, args...))
		if name != "msiexec" {
			return 1, fmt.Errorf("unexpected external command %q", name)
		}
		switch args[0] {
		case "/i":
			msiPath := args[1]
			content, err := os.ReadFile(msiPath)
			if err != nil {
				return 1, err
			}
			version := strings.TrimPrefix(string(content), "msi-")
			installDir := ""
			for _, arg := range args {
				if strings.HasPrefix(arg, "INSTALLDIR=") {
					installDir = strings.TrimPrefix(arg, "INSTALLDIR=")
				}
			}
			if installDir == "" {
				return 1, fmt.Errorf("missing INSTALLDIR in %v", args)
			}
			if err := os.MkdirAll(installDir, 0o700); err != nil {
				return 1, err
			}
			if err := os.WriteFile(filepath.Join(installDir, "Demo.exe"), []byte("app-"+version), 0o700); err != nil {
				return 1, err
			}
		case "/x":
			if err := os.RemoveAll(installRoot); err != nil {
				return 1, err
			}
		default:
			return 1, fmt.Errorf("unexpected msiexec action %v", args)
		}
		return 0, nil
	}
	engine, err := NewEngine(m, EngineOptions{
		StateRoot:  filepath.Join(root, "state"),
		TargetOS:   "windows",
		TargetArch: "amd64",
		HomeDir:    filepath.Join(root, "home"),
		Getenv:     func(string) string { return "" },
		Exec:       execFn,
	})
	if err != nil {
		t.Fatal(err)
	}
	makeMSI := func(version string) (string, string) {
		path := filepath.Join(root, "demo-"+version+".msi")
		if err := os.WriteFile(path, []byte("msi-"+version), 0o600); err != nil {
			t.Fatal(err)
		}
		hash, err := archive.HashFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return path, hash
	}
	msi1, sha1 := makeMSI("1.0.0")
	msi2, sha2 := makeMSI("2.0.0")

	state, err := engine.Install(context.Background(), InstallOptions{Version: "1.0.0", Archive: msi1, SHA256: sha1})
	if err != nil {
		t.Fatalf("install msi: %v", err)
	}
	if state.Current.Version != "1.0.0" || state.Current.Format != "msi" {
		t.Fatalf("unexpected state after msi install: %+v", state)
	}
	if got := readFile(t, filepath.Join(installRoot, "Demo.exe")); got != "app-1.0.0" {
		t.Fatalf("installed entry = %q", got)
	}
	if !containsArg(calls[len(calls)-1], "INSTALLDIR="+installRoot) {
		t.Fatalf("msiexec install args = %v", calls[len(calls)-1])
	}

	state, err = engine.Update(context.Background(), UpdateOptions{Version: "2.0.0", Archive: msi2, SHA256: sha2})
	if err != nil {
		t.Fatalf("update msi: %v", err)
	}
	if state.Current.Version != "2.0.0" || state.Previous == nil || state.Previous.Version != "1.0.0" {
		t.Fatalf("unexpected state after msi update: %+v", state)
	}
	if got := readFile(t, filepath.Join(installRoot, "Demo.exe")); got != "app-2.0.0" {
		t.Fatalf("updated entry = %q", got)
	}

	if _, err := engine.Repair(RepairOptions{}); err != nil {
		t.Fatalf("repair msi: %v", err)
	}
	if !containsArg(calls[len(calls)-1], "REINSTALL=ALL") {
		t.Fatalf("msiexec repair args = %v", calls[len(calls)-1])
	}

	state, err = engine.Rollback(RollbackOptions{})
	if err != nil {
		t.Fatalf("rollback msi: %v", err)
	}
	if state.Current.Version != "1.0.0" || state.Previous == nil || state.Previous.Version != "2.0.0" {
		t.Fatalf("unexpected state after msi rollback: %+v", state)
	}
	if got := readFile(t, filepath.Join(installRoot, "Demo.exe")); got != "app-1.0.0" {
		t.Fatalf("rolled back entry = %q", got)
	}

	if err := engine.Uninstall(UninstallOptions{}); err != nil {
		t.Fatalf("uninstall msi: %v", err)
	}
	if _, err := os.Stat(installRoot); !os.IsNotExist(err) {
		t.Fatal("install root still exists after msi uninstall")
	}
	if got := readFile(t, filepath.Join(dataDir, "user.txt")); got != "keep" {
		t.Fatalf("uninstall msi without purge removed user data: %q", got)
	}
	if _, err := engine.Status(); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("status after msi uninstall = %v", err)
	}

	if _, err := engine.Install(context.Background(), InstallOptions{Version: "1.0.0", Archive: msi1, SHA256: sha1}); err != nil {
		t.Fatalf("reinstall msi: %v", err)
	}
	if err := engine.Uninstall(UninstallOptions{PurgeData: true}); err != nil {
		t.Fatalf("uninstall msi with purge: %v", err)
	}
	if _, err := os.Stat(dataDir); !os.IsNotExist(err) {
		t.Fatal("uninstall msi --purge-data left data directory")
	}
}

func TestMSISignatureVerificationFailureBlocksInstall(t *testing.T) {
	root := t.TempDir()
	m := nativeInstallManifest(t, root, "windows-amd64", "windows", "amd64", "msi", "Demo.exe", "authenticode")
	msiPath := filepath.Join(root, "demo.msi")
	if err := os.WriteFile(msiPath, []byte("msi-1.0.0"), 0o600); err != nil {
		t.Fatal(err)
	}
	hash, err := archive.HashFile(msiPath)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	execFn := func(ctx context.Context, dir string, env []string, name string, args ...string) (int, error) {
		names = append(names, name)
		if name == "powershell" {
			return 1, nil
		}
		return 0, nil
	}
	engine, err := NewEngine(m, EngineOptions{
		StateRoot:  filepath.Join(root, "state"),
		TargetOS:   "windows",
		TargetArch: "amd64",
		HomeDir:    filepath.Join(root, "home"),
		Getenv:     func(string) string { return "" },
		Exec:       execFn,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = engine.Install(context.Background(), InstallOptions{Version: "1.0.0", Archive: msiPath, SHA256: hash})
	if err == nil {
		t.Fatal("expected msi authenticode failure to block install")
	}
	for _, name := range names {
		if name == "msiexec" {
			t.Fatalf("msiexec ran despite signature verification failure: %v", names)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "install")); !os.IsNotExist(err) {
		t.Fatal("failed msi signature verification created install root")
	}
}

func TestPayloadNotarizationVerification(t *testing.T) {
	makeEngine := func(root string, code int) (*Engine, *manifest.Manifest) {
		m := nativeInstallManifest(t, root, "darwin-amd64", "darwin", "amd64", "zip", "app", "notarized")
		var calls [][]string
		execFn := func(ctx context.Context, dir string, env []string, name string, args ...string) (int, error) {
			calls = append(calls, append([]string{name}, args...))
			if (name == "codesign" || name == "xcrun") && code != 0 {
				return code, nil
			}
			return 0, nil
		}
		engine, err := NewEngine(m, EngineOptions{
			StateRoot:  filepath.Join(root, "state"),
			TargetOS:   "darwin",
			TargetArch: "amd64",
			HomeDir:    filepath.Join(root, "home"),
			Getenv:     func(string) string { return "" },
			Exec:       execFn,
		})
		if err != nil {
			t.Fatal(err)
		}
		engine.Exec = func(ctx context.Context, dir string, env []string, name string, args ...string) (int, error) {
			code, err := execFn(ctx, dir, env, name, args...)
			if code != 0 || name == "codesign" || name == "xcrun" {
				t.Logf("exec %s %v -> %d", name, args, code)
			}
			return code, err
		}
		return engine, m
	}

	root := t.TempDir()
	engine, _ := makeEngine(root, 0)
	zipPath, sha := makeTestPackage(t, root, "1.0.0")
	if _, err := engine.Install(context.Background(), InstallOptions{Version: "1.0.0", Archive: zipPath, SHA256: sha}); err != nil {
		t.Fatalf("install with notarization verification: %v", err)
	}
	if got := readFile(t, filepath.Join(root, "install", "app")); got != "app-1.0.0" {
		t.Fatalf("installed app = %q", got)
	}

	failRoot := t.TempDir()
	failEngine, _ := makeEngine(failRoot, 1)
	failZip, failSha := makeTestPackage(t, failRoot, "1.0.0")
	if _, err := failEngine.Install(context.Background(), InstallOptions{Version: "1.0.0", Archive: failZip, SHA256: failSha}); err == nil {
		t.Fatal("expected failed signature verification to block install")
	}
	if _, err := os.Stat(filepath.Join(failRoot, "install")); !os.IsNotExist(err) {
		t.Fatal("failed signature verification created install root")
	}
}

func TestInstallDMGLifecycle(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("dmg installation requires macOS hdiutil")
	}
	if _, err := exec.LookPath("hdiutil"); err != nil {
		t.Skip("hdiutil is not available")
	}
	root := t.TempDir()
	m := nativeInstallManifest(t, root, "darwin-universal", "darwin", "universal", "dmg", "Demo.app", "")
	makeDMG := func(version string) (string, string) {
		src := filepath.Join(root, "src-"+version)
		appDir := filepath.Join(src, "Demo.app", "Contents", "MacOS")
		if err := os.MkdirAll(appDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(appDir, "Demo"), []byte("app-"+version), 0o755); err != nil {
			t.Fatal(err)
		}
		dmgPath := filepath.Join(root, "demo-"+version+".dmg")
		command := exec.Command("hdiutil", "create", "-volname", "Demo", "-srcfolder", src, "-ov", "-format", "UDZO", dmgPath)
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("hdiutil create: %v\n%s", err, output)
		}
		hash, err := archive.HashFile(dmgPath)
		if err != nil {
			t.Fatal(err)
		}
		return dmgPath, hash
	}
	dmg1, sha1 := makeDMG("1.0.0")
	dmg2, sha2 := makeDMG("2.0.0")
	engine, err := NewEngine(m, EngineOptions{
		StateRoot:  filepath.Join(root, "state"),
		TargetOS:   "darwin",
		TargetArch: "universal",
		HomeDir:    filepath.Join(root, "home"),
		Getenv:     func(string) string { return "" },
	})
	if err != nil {
		t.Fatal(err)
	}
	entryPath := filepath.Join(root, "install", "Demo.app", "Contents", "MacOS", "Demo")
	if _, err := engine.Install(context.Background(), InstallOptions{Version: "1.0.0", Archive: dmg1, SHA256: sha1}); err != nil {
		t.Fatalf("install dmg: %v", err)
	}
	if got := readFile(t, entryPath); got != "app-1.0.0" {
		t.Fatalf("installed dmg entry = %q", got)
	}
	if _, err := engine.Update(context.Background(), UpdateOptions{Version: "2.0.0", Archive: dmg2, SHA256: sha2}); err != nil {
		t.Fatalf("update dmg: %v", err)
	}
	if got := readFile(t, entryPath); got != "app-2.0.0" {
		t.Fatalf("updated dmg entry = %q", got)
	}
	if _, err := engine.Repair(RepairOptions{}); err != nil {
		t.Fatalf("repair dmg: %v", err)
	}
	if got := readFile(t, entryPath); got != "app-2.0.0" {
		t.Fatalf("repaired dmg entry = %q", got)
	}
	if _, err := engine.Rollback(RollbackOptions{}); err != nil {
		t.Fatalf("rollback dmg: %v", err)
	}
	if got := readFile(t, entryPath); got != "app-1.0.0" {
		t.Fatalf("rolled back dmg entry = %q", got)
	}
	if err := engine.Uninstall(UninstallOptions{}); err != nil {
		t.Fatalf("uninstall dmg: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "install")); !os.IsNotExist(err) {
		t.Fatal("install root still exists after dmg uninstall")
	}
}

func containsArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}

func TestDMGSignatureFailureBlocksInstall(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("dmg installation requires macOS hdiutil")
	}
	if _, err := exec.LookPath("hdiutil"); err != nil {
		t.Skip("hdiutil is not available")
	}
	root := t.TempDir()
	m := nativeInstallManifest(t, root, "darwin-universal", "darwin", "universal", "dmg", "Demo.app", "codesign")
	src := filepath.Join(root, "src")
	appDir := filepath.Join(src, "Demo.app", "Contents", "MacOS")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "Demo"), []byte("unsigned"), 0o755); err != nil {
		t.Fatal(err)
	}
	dmgPath := filepath.Join(root, "unsigned.dmg")
	command := exec.Command("hdiutil", "create", "-volname", "Demo", "-srcfolder", src, "-ov", "-format", "UDZO", dmgPath)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("hdiutil create: %v\n%s", err, output)
	}
	hash, err := archive.HashFile(dmgPath)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := NewEngine(m, EngineOptions{
		StateRoot:  filepath.Join(root, "state"),
		TargetOS:   "darwin",
		TargetArch: "universal",
		HomeDir:    filepath.Join(root, "home"),
		Getenv:     func(string) string { return "" },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Install(context.Background(), InstallOptions{Version: "1.0.0", Archive: dmgPath, SHA256: hash}); err == nil {
		t.Fatal("expected unsigned dmg app to fail codesign verification")
	}
	if _, err := os.Stat(filepath.Join(root, "install")); !os.IsNotExist(err) {
		t.Fatal("failed dmg signature verification created install root")
	}
}
