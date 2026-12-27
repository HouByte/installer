package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/HouByte/installer/internal/archive"
	"github.com/HouByte/installer/internal/install"
	"github.com/HouByte/installer/internal/manifest"
	"github.com/HouByte/installer/internal/protocol"
	"gopkg.in/yaml.v3"
)

func writeUpdateTestManifest(t *testing.T, root, targetID string) string {
	t.Helper()
	m := &manifest.Manifest{
		SchemaVersion: 1,
		Product:       manifest.Product{ID: "demo", Name: "Demo", Publisher: "HouByte"},
		Version:       manifest.VersionSource{Env: "DEMO_VERSION"},
		Channels:      []manifest.Channel{{ID: "stable", Default: true}},
		ReleaseSource: &manifest.ReleaseSource{Type: "github", Repository: "HouByte/demo", TagPrefix: "v"},
		Targets: []manifest.Target{{
			ID:        targetID,
			OS:        runtime.GOOS,
			Arch:      runtime.GOARCH,
			Component: "app",
			Channels:  []string{"stable"},
			Build: manifest.BuildSpec{
				Runner:  "test",
				Steps:   []manifest.Command{{Name: "noop", Command: []string{"true"}}},
				Outputs: []manifest.Output{{From: "build/app", To: "payload/app"}},
			},
			Package: manifest.PackageSpec{Format: "zip", Entry: "app", Artifact: "demo-${version}-${target_id}.zip"},
			Install: manifest.InstallSpec{Root: filepath.Join(root, "install"), Entry: "app", DataDir: filepath.Join(root, "data")},
		}},
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("test manifest: %v", err)
	}
	data, err := yaml.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "product.yaml")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeUpdateTestPackage(t *testing.T, root, version string) (string, string) {
	t.Helper()
	work := filepath.Join(root, "work-"+version)
	payload := filepath.Join(work, "payload")
	if err := os.MkdirAll(payload, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(payload, "app"), []byte("app-"+version), 0o700); err != nil {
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

func runUpdateTestCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func parseUpdateEvents(t *testing.T, output string) []protocol.UpdateEvent {
	t.Helper()
	var events []protocol.UpdateEvent
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		if line == "" {
			continue
		}
		var event protocol.UpdateEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("decode event %q: %v", line, err)
		}
		if err := event.Validate(); err != nil {
			t.Fatalf("invalid event %q: %v", line, err)
		}
		events = append(events, event)
	}
	return events
}

func exitedUpdatePID(t *testing.T) int {
	t.Helper()
	var command *exec.Cmd
	if runtime.GOOS == "windows" {
		command = exec.Command("cmd.exe", "/c", "exit", "0")
	} else {
		command = exec.Command("sh", "-c", "exit 0")
	}
	if err := command.Run(); err != nil {
		t.Fatal(err)
	}
	return command.Process.Pid
}

func noopRelaunchPath(t *testing.T) string {
	t.Helper()
	name := "true"
	if runtime.GOOS == "windows" {
		name = "where.exe"
	}
	path, err := exec.LookPath(name)
	if err != nil {
		t.Fatal(err)
	}
	path, err = filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPrepareAndDetachedHelperUpdate(t *testing.T) {
	root := t.TempDir()
	targetID := runtime.GOOS + "-" + runtime.GOARCH
	manifestPath := writeUpdateTestManifest(t, root, targetID)
	stateDir := filepath.Join(root, "state")
	zip1, sha1 := writeUpdateTestPackage(t, root, "1.0.0")
	zip2, sha2 := writeUpdateTestPackage(t, root, "2.0.0")
	code, stdout, stderr := runUpdateTestCLI(t, "install", "--manifest", manifestPath, "--state-dir", stateDir, "--version", "1.0.0", "--archive", zip1, "--sha256", sha1)
	if code != 0 {
		t.Fatalf("install failed (%d): stdout=%s stderr=%s", code, stdout, stderr)
	}
	code, stdout, stderr = runUpdateTestCLI(t, "update", "--manifest", manifestPath, "--state-dir", stateDir, "--version", "2.0.0", "--archive", zip2, "--sha256", sha2, "--prepare", "--events", "ndjson")
	if code != 0 {
		t.Fatalf("prepare failed (%d): stdout=%s stderr=%s", code, stdout, stderr)
	}
	events := parseUpdateEvents(t, stdout)
	var preparedPath string
	for _, event := range events {
		if event.Event == "update.ready" {
			preparedPath = event.Release
		}
	}
	if preparedPath == "" {
		t.Fatalf("prepare emitted no update.ready: %s", stdout)
	}
	// A running application PID forces timeout and must leave the old version intact.
	timeoutResult := filepath.Join(root, "timeout-result.json")
	code, stdout, stderr = runUpdateTestCLI(t, "update", "--manifest", manifestPath, "--state-dir", stateDir, "--release", preparedPath, "--wait-pid", intString(os.Getpid()), "--wait-timeout", "25ms", "--events", "ndjson", "--result-file", timeoutResult)
	if code == 0 {
		t.Fatalf("timeout helper unexpectedly succeeded: %s", stdout)
	}
	if !strings.Contains(stderr, "timed out") {
		t.Fatalf("timeout stderr = %q", stderr)
	}
	events = parseUpdateEvents(t, stdout)
	if len(events) == 0 || events[len(events)-1].Event != "update.error" || events[len(events)-1].Code != "process_timeout" {
		t.Fatalf("timeout events = %+v", events)
	}
	assertUpdateResult(t, timeoutResult, "failed", "1.0.0", "2.0.0", "process_timeout")
	assertInstalledVersion(t, manifestPath, stateDir, "1.0.0")

	invalidRelaunchResult := filepath.Join(root, "invalid-relaunch-result.json")
	code, _, _ = runUpdateTestCLI(t, "update", "--manifest", manifestPath, "--state-dir", stateDir, "--release", preparedPath, "--wait-pid", intString(exitedUpdatePID(t)), "--relaunch", "relative-app", "--result-file", invalidRelaunchResult)
	if code == 0 {
		t.Fatal("helper accepted a relative relaunch path")
	}
	assertUpdateResult(t, invalidRelaunchResult, "failed", "1.0.0", "2.0.0", "invalid_relaunch")
	assertInstalledVersion(t, manifestPath, stateDir, "1.0.0")

	// An already exited PID permits replacement, result persistence, and terminal events.
	code, stdout, stderr = runUpdateTestCLI(t, "update", "--manifest", manifestPath, "--state-dir", stateDir, "--release", preparedPath, "--wait-pid", intString(exitedUpdatePID(t)), "--wait-timeout", "2s", "--relaunch", noopRelaunchPath(t), "--events", "ndjson")
	if code != 0 {
		t.Fatalf("helper update failed (%d): stdout=%s stderr=%s", code, stdout, stderr)
	}
	events = parseUpdateEvents(t, stdout)
	last := events[len(events)-1]
	if last.Event != "update.complete" || last.Version != "2.0.0" {
		t.Fatalf("helper events = %+v", events)
	}
	assertUpdateResult(t, filepath.Join(stateDir, "update-result.json"), "updated", "1.0.0", "2.0.0", "")
	assertInstalledVersion(t, manifestPath, stateDir, "2.0.0")
}

func TestNewerReleaseComparison(t *testing.T) {
	if newer, err := newerRelease("2.0.0", "1.9.9"); err != nil || !newer {
		t.Fatalf("newer release = %t, err = %v", newer, err)
	}
	if newer, err := newerRelease("2.0.0", "2.0.0"); err != nil || newer {
		t.Fatalf("same release = %t, err = %v", newer, err)
	}
	if newer, err := newerRelease("1.9.0", "2.0.0"); err != nil || newer {
		t.Fatalf("older release = %t, err = %v", newer, err)
	}
}

func TestLatestPrepareReportsAlreadyCurrent(t *testing.T) {
	root := t.TempDir()
	targetID := runtime.GOOS + "-" + runtime.GOARCH
	manifestPath := writeUpdateTestManifest(t, root, targetID)
	stateDir := filepath.Join(root, "state")
	zip1, sha1 := writeUpdateTestPackage(t, root, "1.0.0")
	if code, stdout, stderr := runUpdateTestCLI(t, "install", "--manifest", manifestPath, "--state-dir", stateDir, "--version", "1.0.0", "--archive", zip1, "--sha256", sha1); code != 0 {
		t.Fatalf("install failed (%d): stdout=%s stderr=%s", code, stdout, stderr)
	}
	info, err := os.Stat(zip1)
	if err != nil {
		t.Fatal(err)
	}
	feed := protocol.UpdateFeed{
		SchemaVersion: protocol.SchemaVersion,
		ProductID:     "demo",
		Channel:       "stable",
		GeneratedAt:   "2026-12-27T00:00:00Z",
		Releases: []protocol.FeedRelease{{
			Version:    "1.0.0",
			ReleasedAt: "2026-12-27T00:00:00Z",
			Targets: []protocol.FeedTarget{{
				TargetID: targetID,
				OS:       runtime.GOOS,
				Arch:     runtime.GOARCH,
				URL:      "https://github.com/HouByte/demo/releases/download/v1.0.0/demo-1.0.0.zip",
				SHA256:   sha1,
				Size:     info.Size(),
			}},
		}},
	}
	feedData, err := json.Marshal(feed)
	if err != nil {
		t.Fatal(err)
	}
	apiData, err := json.Marshal([]map[string]any{{
		"tag_name":   "v1.0.0",
		"draft":      false,
		"prerelease": false,
		"assets": []map[string]any{{
			"name":                 "update-stable.json",
			"browser_download_url": "https://github.com/HouByte/demo/releases/download/v1.0.0/update-stable.json",
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: cliRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		body := feedData
		if request.URL.Host == "api.github.com" {
			body = apiData
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body))}, nil
	})}
	originalFactory := newUpdateEngine
	defer func() { newUpdateEngine = originalFactory }()
	newUpdateEngine = func(m *manifest.Manifest, opts install.EngineOptions) (*install.Engine, error) {
		opts.HTTPClient = client
		return originalFactory(m, opts)
	}
	code, stdout, stderr := runUpdateTestCLI(t, "update", "--manifest", manifestPath, "--state-dir", stateDir, "--latest", "--channel", "stable", "--prepare", "--events", "ndjson")
	if code != 0 {
		t.Fatalf("up-to-date prepare failed (%d): stdout=%s stderr=%s", code, stdout, stderr)
	}
	events := parseUpdateEvents(t, stdout)
	if len(events) != 1 || events[0].Event != "update.not_available" || events[0].CurrentVersion != "1.0.0" {
		t.Fatalf("up-to-date events = %+v", events)
	}
}

func TestHelperFailureStillWritesResult(t *testing.T) {
	root := t.TempDir()
	targetID := runtime.GOOS + "-" + runtime.GOARCH
	manifestPath := writeUpdateTestManifest(t, root, targetID)
	stateDir := filepath.Join(root, "state")
	zip1, sha1 := writeUpdateTestPackage(t, root, "1.0.0")
	code, stdout, stderr := runUpdateTestCLI(t, "install", "--manifest", manifestPath, "--state-dir", stateDir, "--version", "1.0.0", "--archive", zip1, "--sha256", sha1)
	if code != 0 {
		t.Fatalf("install failed (%d): stdout=%s stderr=%s", code, stdout, stderr)
	}
	invalidRelease := filepath.Join(root, "release.json")
	if err := os.WriteFile(invalidRelease, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	resultPath := filepath.Join(root, "failure-result.json")
	code, _, _ = runUpdateTestCLI(t, "update", "--manifest", manifestPath, "--state-dir", stateDir, "--release", invalidRelease, "--wait-pid", intString(exitedUpdatePID(t)), "--result-file", resultPath)
	if code == 0 {
		t.Fatal("helper accepted non-prepared release metadata")
	}
	assertUpdateResult(t, resultPath, "failed", "1.0.0", "unknown", "prepared_invalid")
	assertInstalledVersion(t, manifestPath, stateDir, "1.0.0")
}

func TestHelperWritesResultOnInvalidArgumentsAndCorruptState(t *testing.T) {
	root := t.TempDir()
	targetID := runtime.GOOS + "-" + runtime.GOARCH
	manifestPath := writeUpdateTestManifest(t, root, targetID)
	stateDir := filepath.Join(root, "state")
	zip1, sha1 := writeUpdateTestPackage(t, root, "1.0.0")
	zip2, sha2 := writeUpdateTestPackage(t, root, "2.0.0")
	if code, stdout, stderr := runUpdateTestCLI(t, "install", "--manifest", manifestPath, "--state-dir", stateDir, "--version", "1.0.0", "--archive", zip1, "--sha256", sha1); code != 0 {
		t.Fatalf("install failed (%d): stdout=%s stderr=%s", code, stdout, stderr)
	}
	code, stdout, stderr := runUpdateTestCLI(t, "update", "--manifest", manifestPath, "--state-dir", stateDir, "--version", "2.0.0", "--archive", zip2, "--sha256", sha2, "--prepare")
	if code != 0 {
		t.Fatalf("prepare failed (%d): stdout=%s stderr=%s", code, stdout, stderr)
	}
	var prepared struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(stdout), &prepared); err != nil {
		t.Fatal(err)
	}
	invalidArgsResult := filepath.Join(root, "invalid-args-result.json")
	code, _, _ = runUpdateTestCLI(t, "update", "--manifest", manifestPath, "--state-dir", stateDir, "--release", prepared.Path, "--wait-pid", intString(exitedUpdatePID(t)), "--version", "2.0.0", "--result-file", invalidArgsResult)
	if code == 0 {
		t.Fatal("helper accepted invalid argument combination")
	}
	assertUpdateResult(t, invalidArgsResult, "failed", "1.0.0", "2.0.0", "invalid_arguments")

	stateFile := filepath.Join(stateDir, "state.json")
	if err := os.WriteFile(stateFile, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	corruptResult := filepath.Join(root, "corrupt-state-result.json")
	code, _, _ = runUpdateTestCLI(t, "update", "--manifest", manifestPath, "--state-dir", stateDir, "--release", prepared.Path, "--wait-pid", intString(exitedUpdatePID(t)), "--result-file", corruptResult)
	if code == 0 {
		t.Fatal("helper accepted corrupt installer state")
	}
	assertUpdateResult(t, corruptResult, "failed", "", "2.0.0", "state_invalid")
}

func TestHelperRelaunchesPreviousVersionAfterUpdateFailure(t *testing.T) {
	root := t.TempDir()
	targetID := runtime.GOOS + "-" + runtime.GOARCH
	manifestPath := writeUpdateTestManifest(t, root, targetID)
	stateDir := filepath.Join(root, "state")
	zip1, sha1 := writeUpdateTestPackage(t, root, "1.0.0")
	zip2, sha2 := writeUpdateTestPackage(t, root, "2.0.0")
	if code, stdout, stderr := runUpdateTestCLI(t, "install", "--manifest", manifestPath, "--state-dir", stateDir, "--version", "1.0.0", "--archive", zip1, "--sha256", sha1); code != 0 {
		t.Fatalf("install failed (%d): stdout=%s stderr=%s", code, stdout, stderr)
	}
	code, stdout, stderr := runUpdateTestCLI(t, "update", "--manifest", manifestPath, "--state-dir", stateDir, "--version", "2.0.0", "--archive", zip2, "--sha256", sha2, "--prepare")
	if code != 0 {
		t.Fatalf("prepare failed (%d): stdout=%s stderr=%s", code, stdout, stderr)
	}
	var prepared struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(stdout), &prepared); err != nil {
		t.Fatal(err)
	}
	corrupt := filepath.Join(stateDir, "cache", "2.0.0", targetID, "payload", "app")
	if err := os.WriteFile(corrupt, []byte("corrupt"), 0o700); err != nil {
		t.Fatal(err)
	}
	originalRelaunch := relaunchApplication
	defer func() { relaunchApplication = originalRelaunch }()
	var calls []string
	relaunchApplication = func(path string) error {
		calls = append(calls, path)
		return nil
	}
	relaunchPath := noopRelaunchPath(t)
	resultPath := filepath.Join(root, "relaunch-previous-result.json")
	code, _, _ = runUpdateTestCLI(t, "update", "--manifest", manifestPath, "--state-dir", stateDir, "--release", prepared.Path, "--wait-pid", intString(exitedUpdatePID(t)), "--relaunch", relaunchPath, "--result-file", resultPath)
	if code == 0 {
		t.Fatal("helper accepted corrupt prepared cache")
	}
	assertUpdateResult(t, resultPath, "failed", "1.0.0", "2.0.0", "checksum_mismatch")
	if len(calls) != 1 || calls[0] != relaunchPath {
		t.Fatalf("previous version relaunch calls = %v, want [%s]", calls, relaunchPath)
	}
	assertInstalledVersion(t, manifestPath, stateDir, "1.0.0")

	relaunchApplication = func(path string) error { return errors.New("launcher unavailable") }
	secondResult := filepath.Join(root, "relaunch-previous-failed-result.json")
	code, _, _ = runUpdateTestCLI(t, "update", "--manifest", manifestPath, "--state-dir", stateDir, "--release", prepared.Path, "--wait-pid", intString(exitedUpdatePID(t)), "--relaunch", relaunchPath, "--result-file", secondResult)
	if code == 0 {
		t.Fatal("helper accepted failed previous-version relaunch")
	}
	assertUpdateResult(t, secondResult, "failed", "1.0.0", "2.0.0", "checksum_mismatch")
	data, err := os.ReadFile(secondResult)
	if err != nil {
		t.Fatal(err)
	}
	var result protocol.UpdateResult
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if result.RelaunchError == nil || result.RelaunchError.Code != "previous_relaunch_failed" {
		t.Fatalf("secondary relaunch error = %+v", result.RelaunchError)
	}
}

type failingEventWriter struct{}

func (failingEventWriter) Write([]byte) (int, error) {
	return 0, errors.New("event pipe closed")
}

func TestHelperCompletesAfterEventPipeCloses(t *testing.T) {
	root := t.TempDir()
	targetID := runtime.GOOS + "-" + runtime.GOARCH
	manifestPath := writeUpdateTestManifest(t, root, targetID)
	stateDir := filepath.Join(root, "state")
	zip1, sha1 := writeUpdateTestPackage(t, root, "1.0.0")
	zip2, sha2 := writeUpdateTestPackage(t, root, "2.0.0")
	if code, stdout, stderr := runUpdateTestCLI(t, "install", "--manifest", manifestPath, "--state-dir", stateDir, "--version", "1.0.0", "--archive", zip1, "--sha256", sha1); code != 0 {
		t.Fatalf("install failed (%d): stdout=%s stderr=%s", code, stdout, stderr)
	}
	code, stdout, stderr := runUpdateTestCLI(t, "update", "--manifest", manifestPath, "--state-dir", stateDir, "--version", "2.0.0", "--archive", zip2, "--sha256", sha2, "--prepare")
	if code != 0 {
		t.Fatalf("prepare failed (%d): stdout=%s stderr=%s", code, stdout, stderr)
	}
	var prepared struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(stdout), &prepared); err != nil {
		t.Fatal(err)
	}
	var helperStderr bytes.Buffer
	code = Run([]string{"update", "--manifest", manifestPath, "--state-dir", stateDir, "--release", prepared.Path, "--wait-pid", intString(exitedUpdatePID(t)), "--wait-timeout", "2s", "--events", "ndjson"}, failingEventWriter{}, &helperStderr)
	if code != 0 {
		t.Fatalf("helper failed after its event pipe closed: exit=%d stderr=%s", code, helperStderr.String())
	}
	assertUpdateResult(t, filepath.Join(stateDir, "update-result.json"), "updated", "1.0.0", "2.0.0", "")
	assertInstalledVersion(t, manifestPath, stateDir, "2.0.0")
}

func assertUpdateResult(t *testing.T, path, status, previous, version, errorCode string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read update result: %v", err)
	}
	var result protocol.UpdateResult
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if err := result.Validate(); err != nil {
		t.Fatalf("invalid update result: %v", err)
	}
	if result.Status != status || result.PreviousVersion != previous || result.Version != version {
		t.Fatalf("result = %+v", result)
	}
	if errorCode == "" && result.Error != nil || errorCode != "" && (result.Error == nil || result.Error.Code != errorCode) {
		t.Fatalf("result error = %+v, want code %q", result.Error, errorCode)
	}
}

func assertInstalledVersion(t *testing.T, manifestPath, stateDir, want string) {
	t.Helper()
	m, err := manifest.Load(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := install.NewEngine(m, install.EngineOptions{StateRoot: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	state, err := engine.Status()
	if err != nil {
		t.Fatal(err)
	}
	if state.Current.Version != want {
		t.Fatalf("installed version = %q, want %q", state.Current.Version, want)
	}
}

func intString(value int) string {
	// PIDs and elapsed values here are small positive decimal integers.
	if value == 0 {
		return "0"
	}
	var buffer [20]byte
	index := len(buffer)
	for value > 0 {
		index--
		buffer[index] = byte('0' + value%10)
		value /= 10
	}
	return string(buffer[index:])
}
