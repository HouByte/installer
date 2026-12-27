package ci

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMatch(t *testing.T) {
	cases := []struct {
		pattern string
		name    string
		want    bool
	}{
		{"*.go", "main.go", true},
		{"*.go", "cmd/main.go", false},
		{"**/*.go", "cmd/main.go", true},
		{"**/*.go", "main.go", true},
		{"cmd/**", "cmd/main.go", true},
		{"cmd/**", "cmd/internal/main.go", true},
		{"cmd/**", "cmd", true},
		{"cmd/**", "internal/main.go", false},
		{"docs/**", "docs/a/b.md", true},
		{"docs/*.md", "docs/a/b.md", false},
		{"docs/*.md", "docs/a.md", true},
		{"go.mod", "go.mod", true},
		{"go.mod", "go.sum", false},
		{"**", "any/path/file.txt", true},
		{"?.go", "a.go", true},
		{"?.go", "ab.go", false},
	}
	for _, tc := range cases {
		if got := Match(tc.pattern, tc.name); got != tc.want {
			t.Errorf("Match(%q, %q) = %t, want %t", tc.pattern, tc.name, got, tc.want)
		}
	}
}

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "areas.yaml")
	content := "areas:\n  go:\n    - \"cmd/**\"\n    - \"*.go\"\n  docs:\n    - \"docs/**\"\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Areas) != 2 {
		t.Fatalf("areas = %d, want 2", len(cfg.Areas))
	}
}

func TestLoadConfigRejectsInvalidInput(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"empty.yaml":     "areas: {}\n",
		"invalid.yaml":   "areas:\n  Bad Name:\n    - \"cmd/**\"\n",
		"nopaths.yaml":   "areas:\n  go: []\n",
		"blankpath.yaml": "areas:\n  go:\n    - \"  \"\n",
		"broken.yaml":    "areas: [\n",
	}
	for name, content := range cases {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(path); err == nil {
			t.Errorf("LoadConfig(%s) accepted an invalid config", name)
		}
	}
}

func TestDetect(t *testing.T) {
	cfg := &Config{Areas: map[string][]string{
		"go":   {"cmd/**", "internal/**", "*.go"},
		"docs": {"docs/**", "*.md"},
	}}
	areas := Detect(cfg, []string{"docs/design.md"})
	if areas["go"] {
		t.Error("go area should not match a docs change")
	}
	if !areas["docs"] {
		t.Error("docs area should match a docs change")
	}
	if len(areas) != 2 {
		t.Fatalf("areas = %v, want 2 entries", areas)
	}
}

func TestChangedFiles(t *testing.T) {
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		commandArgs := append([]string{"-C", root}, args...)
		if output, err := exec.Command("git", commandArgs...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	run("init", "-q")
	run("config", "user.email", "ci@example.invalid")
	run("config", "user.name", "CI")
	writeFile(t, root, "base.go", "package base\n")
	run("add", ".")
	run("commit", "-q", "-m", "base")
	base := revision(t, root)
	writeFile(t, root, "docs.md", "docs\n")
	writeFile(t, root, "base.go", "package base // changed\n")
	run("add", ".")
	run("commit", "-q", "-m", "change")

	files, err := ChangedFiles(root, base, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("files = %v, want 2 entries", files)
	}
	if _, err := ChangedFiles(root, "", "HEAD"); err == nil {
		t.Error("ChangedFiles accepted an empty base revision")
	}
	if _, err := ChangedFiles(root, "missing-revision", "HEAD"); err == nil {
		t.Error("ChangedFiles accepted an unknown base revision")
	}
}

func writeFile(t *testing.T, root, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func revision(t *testing.T, root string) string {
	t.Helper()
	output, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(output[:40])
}
