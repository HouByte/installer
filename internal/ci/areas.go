// Package ci classifies changed files into build areas so CI jobs can be skipped safely.
package ci

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

var areaNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Config maps CI area names to the repository paths that affect them.
type Config struct {
	Areas map[string][]string `yaml:"areas"`
}

// Report describes which areas a comparison touches.
type Report struct {
	Base    string          `json:"base"`
	Head    string          `json:"head"`
	Changed bool            `json:"changed"`
	Files   []string        `json:"files"`
	Areas   map[string]bool `json:"areas"`
}

// LoadConfig reads and validates an area configuration file.
func LoadConfig(configPath string) (*Config, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("read area config: %w", err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse area config %s: %w", configPath, err)
	}
	if len(cfg.Areas) == 0 {
		return nil, fmt.Errorf("area config %s declares no areas", configPath)
	}
	for name, patterns := range cfg.Areas {
		if !areaNamePattern.MatchString(name) {
			return nil, fmt.Errorf("area config %s: invalid area name %q", configPath, name)
		}
		if len(patterns) == 0 {
			return nil, fmt.Errorf("area config %s: area %q declares no paths", configPath, name)
		}
		for _, pattern := range patterns {
			if strings.TrimSpace(pattern) == "" {
				return nil, fmt.Errorf("area config %s: area %q declares an empty path pattern", configPath, name)
			}
		}
	}
	return &cfg, nil
}

// Detect reports which areas the given changed files belong to.
func Detect(cfg *Config, files []string) map[string]bool {
	areas := make(map[string]bool, len(cfg.Areas))
	for name, patterns := range cfg.Areas {
		areas[name] = false
		for _, file := range files {
			for _, pattern := range patterns {
				if Match(pattern, file) {
					areas[name] = true
					break
				}
			}
			if areas[name] {
				break
			}
		}
	}
	return areas
}

// Match reports whether a repository path matches a glob pattern.
//
// Supported syntax:
//   - "*" matches any run of characters inside one path segment
//   - "?" matches one character inside one path segment
//   - "**" matches zero or more path segments
func Match(pattern, name string) bool {
	return matchSegments(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

func matchSegments(pattern, name []string) bool {
	for len(pattern) > 0 {
		if pattern[0] == "**" {
			for i := 0; i <= len(name); i++ {
				if matchSegments(pattern[1:], name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		matched, err := path.Match(pattern[0], name[0])
		if err != nil || !matched {
			return false
		}
		pattern = pattern[1:]
		name = name[1:]
	}
	return len(name) == 0
}

// ChangedFiles returns the repository paths that differ between base and head.
// The comparison uses the merge base, so unrelated base branch commits are ignored.
func ChangedFiles(root, base, head string) ([]string, error) {
	if strings.TrimSpace(base) == "" {
		return nil, fmt.Errorf("base revision is required")
	}
	if strings.TrimSpace(head) == "" {
		head = "HEAD"
	}
	output, err := exec.Command("git", "-C", root, "diff", "--name-only", base+"..."+head).Output()
	if err != nil {
		return nil, fmt.Errorf("compare %s with %s: %w", base, head, err)
	}
	var files []string
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			files = append(files, line)
		}
	}
	return files, nil
}
