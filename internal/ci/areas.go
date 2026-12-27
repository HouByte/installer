// Package ci classifies changed files into build areas so CI jobs can be skipped safely.
package ci

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

var areaNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Config maps CI area names to the repository paths that affect them.
//
// Each pattern is a repository-relative glob:
//   - "*" matches any run of characters inside one path segment
//   - "?" matches one character inside one path segment
//   - "**" matches zero or more path segments
//   - "!pattern" excludes paths matched by earlier patterns; the last match wins
//   - "@area" inlines the patterns of another area
type Config struct {
	Areas map[string][]string `yaml:"areas"`
}

// Report describes which areas a comparison touches.
type Report struct {
	Base         string          `json:"base"`
	Head         string          `json:"head"`
	Changed      bool            `json:"changed"`
	Files        []string        `json:"files"`
	Areas        map[string]bool `json:"areas"`
	Unclassified []string        `json:"unclassified,omitempty"`
}

// Result is the outcome of classifying changed files into areas.
type Result struct {
	Areas        map[string]bool
	Unclassified []string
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
			trimmed := strings.TrimSpace(pattern)
			if trimmed == "" {
				return nil, fmt.Errorf("area config %s: area %q declares an empty path pattern", configPath, name)
			}
			if strings.HasPrefix(trimmed, "!") && strings.TrimSpace(strings.TrimPrefix(trimmed, "!")) == "" {
				return nil, fmt.Errorf("area config %s: area %q declares an empty exclusion pattern", configPath, name)
			}
			if ref, ok := strings.CutPrefix(trimmed, "@"); ok && !areaNamePattern.MatchString(ref) {
				return nil, fmt.Errorf("area config %s: area %q declares an invalid area reference %q", configPath, name, pattern)
			}
		}
	}
	if _, err := resolveAll(&cfg); err != nil {
		return nil, fmt.Errorf("area config %s: %w", configPath, err)
	}
	return &cfg, nil
}

// Classify reports which areas the changed files belong to.
//
// Files that match no pattern in any area are reported as unclassified and
// enable every area, so a new directory or file type can never silently skip
// validation.
func Classify(cfg *Config, files []string) (Result, error) {
	resolved, err := resolveAll(cfg)
	if err != nil {
		return Result{}, err
	}
	names := make([]string, 0, len(resolved))
	for name := range resolved {
		names = append(names, name)
	}
	sort.Strings(names)

	result := Result{Areas: make(map[string]bool, len(resolved))}
	for _, name := range names {
		result.Areas[name] = false
	}
	for _, file := range files {
		classified := false
		for _, name := range names {
			matched, any := matchPatterns(resolved[name], file)
			if any {
				classified = true
			}
			if matched {
				result.Areas[name] = true
			}
		}
		if !classified {
			result.Unclassified = append(result.Unclassified, file)
		}
	}
	if len(result.Unclassified) > 0 {
		for _, name := range names {
			result.Areas[name] = true
		}
	}
	return result, nil
}

func resolveAll(cfg *Config) (map[string][]string, error) {
	resolved := make(map[string][]string, len(cfg.Areas))
	for name := range cfg.Areas {
		patterns, err := resolveArea(cfg.Areas, name, map[string]bool{})
		if err != nil {
			return nil, err
		}
		resolved[name] = patterns
	}
	return resolved, nil
}

func resolveArea(areas map[string][]string, name string, stack map[string]bool) ([]string, error) {
	if stack[name] {
		return nil, fmt.Errorf("area %q has a cyclic reference", name)
	}
	stack[name] = true
	defer delete(stack, name)
	var out []string
	for _, pattern := range areas[name] {
		ref, ok := strings.CutPrefix(strings.TrimSpace(pattern), "@")
		if !ok {
			out = append(out, pattern)
			continue
		}
		if _, exists := areas[ref]; !exists {
			return nil, fmt.Errorf("area %q references unknown area %q", name, ref)
		}
		sub, err := resolveArea(areas, ref, stack)
		if err != nil {
			return nil, err
		}
		out = append(out, sub...)
	}
	return out, nil
}

func matchPatterns(patterns []string, file string) (matched, any bool) {
	for _, pattern := range patterns {
		if glob, negated := strings.CutPrefix(pattern, "!"); negated {
			if Match(glob, file) {
				matched, any = false, true
			}
			continue
		}
		if Match(pattern, file) {
			matched, any = true, true
		}
	}
	return matched, any
}

// Match reports whether a repository path matches a glob pattern.
//
// Supported syntax:
//   - "*" matches any run of characters inside one path segment
//   - "?" matches one character inside one path segment
//   - "**" matches zero or more path segments
//
// A leading "!" is handled by Classify as an exclusion and by resolveArea as
// an "@area" reference, so neither is part of Match.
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
