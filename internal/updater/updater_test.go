package updater

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/HouByte/installer/internal/protocol"
)

func exitedPID(t *testing.T) int {
	t.Helper()
	var command *exec.Cmd
	if runtime.GOOS == "windows" {
		command = exec.Command("cmd.exe", "/c", "exit", "0")
	} else {
		command = exec.Command("sh", "-c", "exit 0")
	}
	if err := command.Run(); err != nil {
		t.Fatalf("run short-lived process: %v", err)
	}
	return command.Process.Pid
}

func runningProcess(t *testing.T) *exec.Cmd {
	t.Helper()
	var command *exec.Cmd
	if runtime.GOOS == "windows" {
		command = exec.Command("cmd.exe", "/c", "ping", "-n", "30", "127.0.0.1")
	} else {
		command = exec.Command("sh", "-c", "sleep 30")
	}
	if err := command.Start(); err != nil {
		t.Fatalf("start long-lived process: %v", err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		if runtime.GOOS != "windows" {
			_, _ = command.Process.Wait()
		}
	})
	return command
}

func TestWaitForExit(t *testing.T) {
	if err := WaitForExit(context.Background(), exitedPID(t), time.Second); err != nil {
		t.Fatalf("already exited process: %v", err)
	}
	command := runningProcess(t)
	if err := WaitForExit(context.Background(), command.Process.Pid, 25*time.Millisecond); !errors.Is(err, ErrProcessTimeout) {
		t.Fatalf("running process wait error = %v, want ErrProcessTimeout", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := WaitForExit(ctx, command.Process.Pid, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled wait error = %v, want context.Canceled", err)
	}
	if err := WaitForExit(context.Background(), 0, time.Second); err == nil {
		t.Fatal("expected non-positive pid to fail")
	}
}

func TestWriteResultAtomically(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "update-result.json")
	result := protocol.UpdateResult{
		SchemaVersion:   protocol.SchemaVersion,
		ProductID:       "demo",
		TargetID:        "linux-amd64",
		Version:         "2.0.0",
		Status:          "updated",
		PreviousVersion: "1.0.0",
		At:              "2026-12-27T01:02:03Z",
	}
	if err := WriteResult(path, result); err != nil {
		t.Fatalf("write result: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var decoded protocol.UpdateResult
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if err := decoded.Validate(); err != nil {
		t.Fatalf("decode written result: %v", err)
	}
	result.PreviousVersion = "1.0.1"
	if err := WriteResult(path, result); err != nil {
		t.Fatalf("replace result: %v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("result directory contains %d entries, want only the result file", len(entries))
	}
}

func TestRelaunch(t *testing.T) {
	name := "true"
	if runtime.GOOS == "windows" {
		name = "where.exe"
	}
	truePath, err := exec.LookPath(name)
	if err != nil {
		t.Fatal(err)
	}
	truePath, err = filepath.Abs(truePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := Relaunch(truePath); err != nil {
		t.Fatalf("relaunch true: %v", err)
	}
	if err := Relaunch("relative/app"); err == nil {
		t.Fatal("expected relative relaunch path to fail")
	}
}
