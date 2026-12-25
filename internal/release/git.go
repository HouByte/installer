package release

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/HouByte/installer/internal/protocol"
)

func gitInfo(root string) (protocol.CommitInfo, error) {
	sha, err := gitOutput(root, "rev-parse", "HEAD")
	if err != nil {
		return protocol.CommitInfo{}, fmt.Errorf("resolve product git commit: %w", err)
	}
	date, err := gitOutput(root, "show", "-s", "--format=%cI", "HEAD")
	if err != nil {
		return protocol.CommitInfo{}, fmt.Errorf("resolve product git commit date: %w", err)
	}
	return protocol.CommitInfo{SHA: sha, Short: sha[:12], Date: date}, nil
}

func gitOutput(root string, args ...string) (string, error) {
	commandArgs := append([]string{"-C", root}, args...)
	output, err := exec.Command("git", commandArgs...).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}
