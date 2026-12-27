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
		"empty.yaml":      "areas: {}\n",
		"invalid.yaml":    "areas:\n  Bad Name:\n    - \"cmd/**\"\n",
		"nopaths.yaml":    "areas:\n  go: []\n",
		"blankpath.yaml":  "areas:\n  go:\n    - \"  \"\n",
		"emptybang.yaml":  "areas:\n  go:\n    - \"!\"\n",
		"emptyref.yaml":   "areas:\n  go:\n    - \"@\"\n",
		"unknownref.yaml": "areas:\n  go:\n    - \"@missing\"\n",
		"cycle.yaml":      "areas:\n  a:\n    - \"@b\"\n  b:\n    - \"@a\"\n",
		"broken.yaml":     "areas: [\n",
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

func TestClassify(t *testing.T) {
	cfg := &Config{Areas: map[string][]string{
		"go":   {"cmd/**", "internal/**", "*.go"},
		"docs": {"docs/**", "*.md"},
	}}
	result, err := Classify(cfg, []string{"docs/design.md"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Areas["go"] {
		t.Error("go area should not match a docs change")
	}
	if !result.Areas["docs"] {
		t.Error("docs area should match a docs change")
	}
	if len(result.Unclassified) != 0 {
		t.Errorf("unclassified = %v, want none", result.Unclassified)
	}
}

func TestClassifyReferences(t *testing.T) {
	cfg := &Config{Areas: map[string][]string{
		"backend":  {"internal/**", "*.go"},
		"frontend": {"frontend/**"},
		"desktop":  {"@backend", "@frontend", "wails.json"},
		"docs":     {"docs/**", "*.md"},
	}}
	result, err := Classify(cfg, []string{"internal/agent/run.go"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Areas["backend"] || !result.Areas["desktop"] {
		t.Errorf("areas = %v, want backend and desktop", result.Areas)
	}
	if result.Areas["frontend"] || result.Areas["docs"] {
		t.Errorf("areas = %v, want frontend and docs untouched", result.Areas)
	}
	result, err = Classify(cfg, []string{"wails.json"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Areas["desktop"] || result.Areas["backend"] {
		t.Errorf("areas = %v, want only desktop", result.Areas)
	}
}

func TestClassifyNegation(t *testing.T) {
	cfg := &Config{Areas: map[string][]string{
		"build": {"**", "!docs/**", "!*.md"},
	}}
	cases := []struct {
		name  string
		files []string
		want  bool
	}{
		{"code", []string{"internal/agent/run.go"}, true},
		{"nested docs", []string{"docs/design/api.md"}, false},
		{"root markdown", []string{"README.md"}, false},
		{"docs plus code", []string{"README.md", "frontend/src/App.tsx"}, true},
	}
	for _, tc := range cases {
		result, err := Classify(cfg, tc.files)
		if err != nil {
			t.Fatal(err)
		}
		if got := result.Areas["build"]; got != tc.want {
			t.Errorf("%s: Classify(%v) = %t, want %t", tc.name, tc.files, got, tc.want)
		}
		if len(result.Unclassified) != 0 {
			t.Errorf("%s: unclassified = %v, want none", tc.name, result.Unclassified)
		}
	}

	ordered := &Config{Areas: map[string][]string{
		"build": {"**", "!docs/**", "docs/keep/**"},
	}}
	result, err := Classify(ordered, []string{"docs/keep/a.md"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Areas["build"] {
		t.Error("a later positive pattern should re-include an excluded path")
	}
	result, err = Classify(ordered, []string{"docs/drop/a.md"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Areas["build"] {
		t.Error("a later exclusion should win over an earlier positive pattern")
	}
}

func TestClassifyUnclassifiedEnablesEveryArea(t *testing.T) {
	cfg := &Config{Areas: map[string][]string{
		"backend":  {"internal/**"},
		"frontend": {"frontend/**"},
		"docs":     {"docs/**", "*.md"},
	}}
	result, err := Classify(cfg, []string{"plugins/new/plugin.go"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Unclassified) != 1 || result.Unclassified[0] != "plugins/new/plugin.go" {
		t.Fatalf("unclassified = %v, want the new path", result.Unclassified)
	}
	for name, changed := range result.Areas {
		if !changed {
			t.Errorf("area %q should be enabled for unclassified changes", name)
		}
	}

	// A classified docs change must not enable build areas.
	docsOnly, err := Classify(cfg, []string{"docs/guide.md"})
	if err != nil {
		t.Fatal(err)
	}
	if docsOnly.Areas["backend"] || docsOnly.Areas["frontend"] {
		t.Errorf("docs change enabled build areas: %v", docsOnly.Areas)
	}
	if len(docsOnly.Unclassified) != 0 {
		t.Errorf("docs change reported unclassified: %v", docsOnly.Unclassified)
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
