package release

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/HouByte/installer/internal/archive"
	"github.com/HouByte/installer/internal/manifest"
	"github.com/HouByte/installer/internal/protocol"
)

// VerifyReport summarizes a release tree verification.
type VerifyReport struct {
	Targets int `json:"targets"`
	Files   int `json:"files"`
}

type verifiedTarget struct {
	dir     string
	release protocol.Release
	target  *manifest.Target
}

// ReadRelease decodes a strict RELEASE.json document.
func ReadRelease(path string) (protocol.Release, error) {
	file, err := os.Open(path)
	if err != nil {
		return protocol.Release{}, fmt.Errorf("open %s: %w", path, err)
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var release protocol.Release
	if err := decoder.Decode(&release); err != nil {
		return protocol.Release{}, fmt.Errorf("decode %s: %w", path, err)
	}
	if err := ensureEOF(decoder); err != nil {
		return protocol.Release{}, fmt.Errorf("decode %s: %w", path, err)
	}
	return release, nil
}

func ensureEOF(decoder *json.Decoder) error {
	var extra any
	err := decoder.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return fmt.Errorf("multiple JSON documents")
	}
	return err
}

// Verify checks all targets under distDir and, when present or required, the root checksum file and feeds.
func Verify(m *manifest.Manifest, distDir string, requireRoot bool) (VerifyReport, error) {
	targets, err := verifyTargets(m, distDir)
	if err != nil {
		return VerifyReport{}, err
	}
	rootSums := filepath.Join(distDir, "SHA256SUMS")
	_, statErr := os.Stat(rootSums)
	hasRoot := statErr == nil
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return VerifyReport{}, fmt.Errorf("inspect root SHA256SUMS: %w", statErr)
	}
	if requireRoot && !hasRoot {
		return VerifyReport{}, fmt.Errorf("root SHA256SUMS is missing from %s", distDir)
	}
	files, err := collectFiles(distDir, true)
	if err != nil {
		return VerifyReport{}, err
	}
	if hasRoot {
		data, err := os.ReadFile(rootSums)
		if err != nil {
			return VerifyReport{}, fmt.Errorf("read root SHA256SUMS: %w", err)
		}
		checksums, err := protocol.ParseChecksums(data)
		if err != nil {
			return VerifyReport{}, fmt.Errorf("parse root SHA256SUMS: %w", err)
		}
		if err := protocol.VerifyChecksums(distDir, checksums); err != nil {
			return VerifyReport{}, fmt.Errorf("verify root SHA256SUMS: %w", err)
		}
		want := make(map[string]struct{}, len(files))
		for _, relative := range files {
			want[relative] = struct{}{}
		}
		if len(checksums) != len(want) {
			return VerifyReport{}, fmt.Errorf("root SHA256SUMS covers %d files, expected %d", len(checksums), len(want))
		}
		for relative := range want {
			if _, ok := checksums[relative]; !ok {
				return VerifyReport{}, fmt.Errorf("root SHA256SUMS does not cover %s", relative)
			}
		}
	}
	if err := verifyFeeds(m, distDir); err != nil {
		return VerifyReport{}, err
	}
	fileCount := len(files)
	if hasRoot {
		fileCount++
	}
	return VerifyReport{Targets: len(targets), Files: fileCount}, nil
}

func verifyTargets(m *manifest.Manifest, distDir string) ([]verifiedTarget, error) {
	dirs, err := discoverTargetDirs(distDir)
	if err != nil {
		return nil, err
	}
	if len(dirs) == 0 {
		return nil, fmt.Errorf("no RELEASE.json found under %s", distDir)
	}
	targets := make([]verifiedTarget, 0, len(dirs))
	for _, dir := range dirs {
		releasePath := filepath.Join(dir, "RELEASE.json")
		release, err := ReadRelease(releasePath)
		if err != nil {
			return nil, err
		}
		if err := release.Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", releasePath, err)
		}
		if release.ProductID != m.Product.ID {
			return nil, fmt.Errorf("%s: product_id %q does not match manifest %q", releasePath, release.ProductID, m.Product.ID)
		}
		if filepath.Base(dir) != release.TargetID {
			return nil, fmt.Errorf("%s: directory name %q does not match target_id %q", releasePath, filepath.Base(dir), release.TargetID)
		}
		target, ok := m.Target(release.TargetID)
		if !ok {
			return nil, fmt.Errorf("%s: target_id %q is not present in the manifest", releasePath, release.TargetID)
		}
		if err := ValidateForTarget(m, target, release); err != nil {
			return nil, fmt.Errorf("%s: %w", releasePath, err)
		}
		packagePath, err := secureJoin(dir, filepath.FromSlash(release.Package.Name))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", releasePath, err)
		}
		info, err := os.Lstat(packagePath)
		if err != nil {
			return nil, fmt.Errorf("release package %s: %w", packagePath, err)
		}
		if !info.Mode().IsRegular() || info.Size() != release.Package.Size {
			return nil, fmt.Errorf("release package %s has size %d, expected %d", packagePath, info.Size(), release.Package.Size)
		}
		actualHash, err := archive.HashFile(packagePath)
		if err != nil {
			return nil, err
		}
		if actualHash != release.Package.SHA256 {
			return nil, fmt.Errorf("release package %s hash mismatch", packagePath)
		}
		if err := verifyTargetChecksums(dir, release); err != nil {
			return nil, err
		}
		targets = append(targets, verifiedTarget{dir: dir, release: release, target: target})
	}
	return targets, nil
}

func verifyTargetChecksums(dir string, release protocol.Release) error {
	sumsPath := filepath.Join(dir, "SHA256SUMS")
	data, err := os.ReadFile(sumsPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", sumsPath, err)
	}
	checksums, err := protocol.ParseChecksums(data)
	if err != nil {
		return fmt.Errorf("parse %s: %w", sumsPath, err)
	}
	if checksums[release.Package.Name] != release.Package.SHA256 {
		return fmt.Errorf("%s does not pin package %s at %s", sumsPath, release.Package.Name, release.Package.SHA256)
	}
	releaseHash, err := archive.HashFile(filepath.Join(dir, "RELEASE.json"))
	if err != nil {
		return err
	}
	if checksums["RELEASE.json"] != releaseHash {
		return fmt.Errorf("%s does not pin RELEASE.json", sumsPath)
	}
	files, err := collectFiles(dir, false)
	if err != nil {
		return err
	}
	want := make(map[string]struct{}, len(files))
	for _, relative := range files {
		if relative == "SHA256SUMS" {
			continue
		}
		want[relative] = struct{}{}
	}
	if len(checksums) != len(want) {
		return fmt.Errorf("%s covers %d files, expected %d", sumsPath, len(checksums), len(want))
	}
	for relative := range want {
		if _, ok := checksums[relative]; !ok {
			return fmt.Errorf("%s does not cover %s", sumsPath, relative)
		}
	}
	return protocol.VerifyChecksums(dir, checksums)
}

func discoverTargetDirs(distDir string) ([]string, error) {
	var dirs []string
	err := filepath.WalkDir(distDir, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if entry.Name() != "RELEASE.json" {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("RELEASE.json at %s is not a regular file", current)
		}
		dirs = append(dirs, filepath.Dir(current))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan release tree %s: %w", distDir, err)
	}
	sort.Strings(dirs)
	return dirs, nil
}

// collectFiles returns sorted relative slash paths of regular files under root.
// When skipRootSums is true, the root-level SHA256SUMS file is omitted.
func collectFiles(root string, skipRootSums bool) ([]string, error) {
	var files []string
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	err = filepath.WalkDir(root, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink is not allowed in release output: %s", current)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("special file is not allowed in release output: %s", current)
		}
		rel, err := filepath.Rel(root, current)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if skipRootSums && rel == "SHA256SUMS" {
			return nil
		}
		files = append(files, rel)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk release output %s: %w", root, err)
	}
	sort.Strings(files)
	return files, nil
}

// WriteRootChecksums hashes every file under distDir except the root SHA256SUMS file.
func WriteRootChecksums(distDir string) (int, error) {
	files, err := collectFiles(distDir, true)
	if err != nil {
		return 0, err
	}
	if len(files) == 0 {
		return 0, fmt.Errorf("release directory %s contains no files", distDir)
	}
	checksums := make(protocol.Checksums, len(files))
	for _, relative := range files {
		hash, err := archive.HashFile(filepath.Join(distDir, filepath.FromSlash(relative)))
		if err != nil {
			return 0, err
		}
		checksums[relative] = hash
	}
	if err := protocol.WriteChecksums(filepath.Join(distDir, "SHA256SUMS"), checksums); err != nil {
		return 0, err
	}
	return len(files), nil
}

func verifyFeeds(m *manifest.Manifest, distDir string) error {
	entries, err := os.ReadDir(distDir)
	if err != nil {
		return fmt.Errorf("read dist directory: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "update-") || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(distDir, entry.Name())
		file, err := os.Open(path)
		if err != nil {
			return fmt.Errorf("open update feed %s: %w", path, err)
		}
		decoder := json.NewDecoder(file)
		decoder.DisallowUnknownFields()
		var feed protocol.UpdateFeed
		decodeErr := decoder.Decode(&feed)
		extraErr := ensureEOF(decoder)
		closeErr := file.Close()
		if decodeErr != nil {
			return fmt.Errorf("decode update feed %s: %w", path, decodeErr)
		}
		if extraErr != nil {
			return fmt.Errorf("decode update feed %s: %w", path, extraErr)
		}
		if closeErr != nil {
			return fmt.Errorf("close update feed %s: %w", path, closeErr)
		}
		if err := feed.Validate(); err != nil {
			return fmt.Errorf("update feed %s: %w", path, err)
		}
		if feed.ProductID != m.Product.ID {
			return fmt.Errorf("update feed %s product_id %q does not match manifest %q", path, feed.ProductID, m.Product.ID)
		}
		expectedName := "update-" + feed.Channel + ".json"
		if entry.Name() != expectedName {
			return fmt.Errorf("update feed %s should be named %s", path, expectedName)
		}
	}
	return nil
}

// ValidateForTarget checks that release metadata matches the manifest target.
func ValidateForTarget(m *manifest.Manifest, target *manifest.Target, release protocol.Release) error {
	if release.ProductID != m.Product.ID {
		return fmt.Errorf("product_id %q does not match manifest %q", release.ProductID, m.Product.ID)
	}
	if release.TargetID != target.ID {
		return fmt.Errorf("target_id %q does not match manifest target %q", release.TargetID, target.ID)
	}
	if release.Component != target.Component || release.OS != target.OS || release.Arch != target.Arch {
		return fmt.Errorf("metadata does not match manifest target %s", target.ID)
	}
	vars := manifest.TemplateVars(m, target, release.Version)
	expectedArtifact, err := manifest.RenderTemplate(target.Package.Artifact, vars)
	if err != nil {
		return err
	}
	if release.Package.Name != expectedArtifact || release.Package.Format != target.Package.Format {
		return fmt.Errorf("package does not match manifest artifact %q / %s", expectedArtifact, target.Package.Format)
	}
	expectedEntrypoint := "payload/" + target.Package.Entry
	if target.Package.Format == "dmg" || target.Package.Format == "msi" {
		expectedEntrypoint = target.Package.Entry
	}
	if release.Entrypoint != expectedEntrypoint {
		return fmt.Errorf("entrypoint %q does not match manifest entry %q", release.Entrypoint, expectedEntrypoint)
	}
	requiredSigning := target.Signing != nil && target.Signing.Required
	if release.Signing.Required != requiredSigning {
		return fmt.Errorf("signing.required does not match manifest target")
	}
	return nil
}
