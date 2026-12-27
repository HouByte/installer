package install

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/HouByte/installer/internal/archive"
	"github.com/HouByte/installer/internal/manifest"
	"github.com/HouByte/installer/internal/protocol"
)

const maxDownloadBytes = int64(8 << 30)

var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func validateSHA256(value string) error {
	if !sha256Pattern.MatchString(value) {
		return fmt.Errorf("sha256 must be 64 lowercase hexadecimal characters")
	}
	return nil
}

func (e *Engine) cacheDir(version, targetID string) string {
	return filepath.Join(e.StateRoot, "cache", version, targetID)
}

func (e *Engine) ensureCachedPayload(ctx context.Context, target *manifest.Target, version, source, expectedSHA string) (string, error) {
	return e.ensureCachedPayloadWithProgress(ctx, target, version, source, expectedSHA, 0, nil)
}

func (e *Engine) ensureCachedPayloadWithProgress(ctx context.Context, target *manifest.Target, version, source, expectedSHA string, expectedSize int64, progress ProgressFunc) (string, error) {
	if err := validateSHA256(expectedSHA); err != nil {
		return "", withCode(ErrorInstallFailed, err)
	}
	if expectedSize < 0 {
		return "", errorf(ErrorPackageSize, "package size must not be negative")
	}
	cacheDir := e.cacheDir(version, target.ID)
	artifactName, err := manifest.RenderTemplate(target.Package.Artifact, manifest.TemplateVars(e.Manifest, target, version))
	if err != nil {
		return "", fmt.Errorf("render package name: %w", err)
	}
	record := cacheRecord{
		Version:       version,
		TargetID:      target.ID,
		ArchiveSHA256: expectedSHA,
		PackageName:   artifactName,
		Format:        target.Package.Format,
	}
	if payloadDir, err := e.verifyCache(cacheDir, target, &record); err == nil {
		reportPhase(progress, "verifying", expectedSize)
		return payloadDir, nil
	}

	if err := e.secureStateRoots(); err != nil {
		return "", err
	}
	work, err := os.MkdirTemp(filepath.Join(e.StateRoot, "tmp"), "package-")
	if err != nil {
		return "", fmt.Errorf("create package work directory: %w", err)
	}
	defer os.RemoveAll(work)
	archivePath, cleanup, err := e.fetchArchiveWithProgress(ctx, source, work, expectedSize, progress)
	if err != nil {
		return "", withCode(ErrorDownloadFailed, err)
	}
	defer cleanup()
	info, err := os.Stat(archivePath)
	if err != nil {
		return "", errorf(ErrorDownloadFailed, "inspect downloaded archive: %v", err)
	}
	if expectedSize > 0 && info.Size() != expectedSize {
		return "", errorf(ErrorPackageSize, "archive size mismatch: expected %d, got %d", expectedSize, info.Size())
	}
	reportPhase(progress, "verifying", info.Size())
	actualSHA, err := archive.HashFile(archivePath)
	if err != nil {
		return "", err
	}
	if actualSHA != expectedSHA {
		return "", errorf(ErrorChecksumMismatch, "archive sha256 mismatch: expected %s, got %s", expectedSHA, actualSHA)
	}
	payloadStage, err := e.stagePayload(ctx, archivePath, target, work)
	if err != nil {
		return "", err
	}
	payloadEntry := filepath.Join(payloadStage, filepath.FromSlash(target.Package.Entry))
	if info, err := os.Lstat(payloadEntry); err != nil {
		return "", fmt.Errorf("package entry %q is missing: %w", target.Package.Entry, err)
	} else if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("package entry %q is a symlink", target.Package.Entry)
	} else if !info.Mode().IsRegular() && !info.IsDir() {
		return "", fmt.Errorf("package entry %q has unsupported file type", target.Package.Entry)
	}

	tmpCache, err := os.MkdirTemp(filepath.Join(e.StateRoot, "cache"), ".incoming-")
	if err != nil {
		return "", fmt.Errorf("create cache staging directory: %w", err)
	}
	defer os.RemoveAll(tmpCache)
	if err := os.Chmod(tmpCache, 0o700); err != nil {
		return "", fmt.Errorf("secure cache staging directory: %w", err)
	}
	payloadDir := filepath.Join(tmpCache, "payload")
	if err := archive.CopyTree(payloadStage, payloadDir); err != nil {
		return "", fmt.Errorf("cache payload: %w", err)
	}
	checksums, err := hashTree(payloadDir)
	if err != nil {
		return "", err
	}
	if err := protocol.WriteChecksums(filepath.Join(tmpCache, "payload.sha256"), checksums); err != nil {
		return "", err
	}
	if err := writeJSONFile(filepath.Join(tmpCache, "record.json"), record); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(cacheDir), 0o700); err != nil {
		return "", fmt.Errorf("create cache parent: %w", err)
	}
	if err := os.RemoveAll(cacheDir); err != nil {
		return "", fmt.Errorf("replace existing cache: %w", err)
	}
	if err := os.Rename(tmpCache, cacheDir); err != nil {
		return "", fmt.Errorf("commit cache directory: %w", err)
	}
	verified, err := e.verifyCache(cacheDir, target, &record)
	if err != nil {
		return "", fmt.Errorf("verify committed cache: %w", err)
	}
	return verified, nil
}

func (e *Engine) stagePayload(ctx context.Context, archivePath string, target *manifest.Target, work string) (string, error) {
	switch target.Package.Format {
	case "zip", "tar.gz":
		extractDir := filepath.Join(work, "extracted")
		if _, err := archive.Extract(archivePath, target.Package.Format, extractDir); err != nil {
			return "", fmt.Errorf("extract package: %w", err)
		}
		entries, err := os.ReadDir(extractDir)
		if err != nil {
			return "", fmt.Errorf("inspect extracted package: %w", err)
		}
		if len(entries) != 1 || !entries[0].IsDir() || entries[0].Name() != "payload" {
			return "", fmt.Errorf("archive must contain exactly one top-level payload/ directory")
		}
		return filepath.Join(extractDir, "payload"), nil
	case "dmg":
		payloadStage := filepath.Join(work, "payload-stage")
		if err := e.extractDMG(ctx, archivePath, target, payloadStage); err != nil {
			return "", err
		}
		return payloadStage, nil
	default:
		return "", fmt.Errorf("unsupported payload package format %q", target.Package.Format)
	}
}

func (e *Engine) verifyCache(cacheDir string, target *manifest.Target, expected *cacheRecord) (string, error) {
	data, err := os.ReadFile(filepath.Join(cacheDir, "record.json"))
	if err != nil {
		return "", fmt.Errorf("read cache record: %w", err)
	}
	var record cacheRecord
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&record); err != nil {
		return "", fmt.Errorf("decode cache record: %w", err)
	}
	if record.TargetID != target.ID || record.Version == "" {
		return "", fmt.Errorf("cache record target or version mismatch")
	}
	if record.Format != target.Package.Format {
		return "", fmt.Errorf("cache record format %q does not match target format %q", record.Format, target.Package.Format)
	}
	if expected != nil {
		if record.Version != expected.Version || record.TargetID != expected.TargetID || record.ArchiveSHA256 != expected.ArchiveSHA256 || record.Format != expected.Format || record.PackageName != expected.PackageName {
			return "", fmt.Errorf("cache record does not match expected release")
		}
	}
	payloadDir := filepath.Join(cacheDir, "payload")
	sumsData, err := os.ReadFile(filepath.Join(cacheDir, "payload.sha256"))
	if err != nil {
		return "", fmt.Errorf("read payload checksums: %w", err)
	}
	checksums, err := protocol.ParseChecksums(sumsData)
	if err != nil {
		return "", fmt.Errorf("parse payload checksums: %w", err)
	}
	files, err := collectRegularFiles(payloadDir)
	if err != nil {
		return "", err
	}
	if len(files) != len(checksums) {
		return "", fmt.Errorf("payload has %d files but checksums cover %d", len(files), len(checksums))
	}
	for _, relative := range files {
		if _, ok := checksums[relative]; !ok {
			return "", fmt.Errorf("payload file %s is not covered by payload.sha256", relative)
		}
	}
	if err := protocol.VerifyChecksums(payloadDir, checksums); err != nil {
		return "", withCode(ErrorChecksumMismatch, err)
	}
	entry := filepath.Join(payloadDir, filepath.FromSlash(target.Package.Entry))
	if _, err := os.Lstat(entry); err != nil {
		return "", fmt.Errorf("cached package entry %s: %w", target.Package.Entry, err)
	}
	return payloadDir, nil
}

func (e *Engine) fetchArchive(ctx context.Context, source, work string) (string, func(), error) {
	return e.fetchArchiveWithProgress(ctx, source, work, 0, nil)
}

func (e *Engine) fetchArchiveWithProgress(ctx context.Context, source, work string, expectedSize int64, progress ProgressFunc) (string, func(), error) {
	cleanup := func() {}
	if source == "" {
		return "", cleanup, fmt.Errorf("archive source is required")
	}
	if strings.Contains(source, "://") {
		parsed, err := url.Parse(source)
		if err != nil {
			return "", cleanup, fmt.Errorf("parse archive URL: %w", err)
		}
		if parsed.Scheme != "https" {
			return "", cleanup, fmt.Errorf("remote archive URL must use https, got %q", parsed.Scheme)
		}
		target := filepath.Join(work, "download.archive")
		client := e.HTTPClient
		if client == nil {
			client = &http.Client{
				Timeout: 15 * time.Minute,
				CheckRedirect: func(req *http.Request, via []*http.Request) error {
					if req.URL.Scheme != "https" {
						return fmt.Errorf("redirect to non-https URL is refused")
					}
					if len(via) >= 5 {
						return fmt.Errorf("too many redirects")
					}
					return nil
				},
			}
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
		if err != nil {
			return "", cleanup, fmt.Errorf("create archive request: %w", err)
		}
		response, err := client.Do(request)
		if err != nil {
			return "", cleanup, fmt.Errorf("download archive: %w", err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return "", cleanup, fmt.Errorf("download archive: HTTP %s", response.Status)
		}
		file, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return "", cleanup, fmt.Errorf("create downloaded archive: %w", err)
		}
		total := expectedSize
		if total <= 0 && response.ContentLength > 0 {
			total = response.ContentLength
		}
		reporter := &progressReporter{fn: progress, total: total}
		reporter.downloading(0, total, true)
		reader := &progressReader{reader: response.Body, report: reporter}
		written, copyErr := copyLimited(file, reader, maxDownloadBytes)
		reporter.downloading(written, total, true)
		syncErr := file.Sync()
		closeErr := file.Close()
		if copyErr != nil {
			os.Remove(target)
			return "", cleanup, fmt.Errorf("download archive: %w", copyErr)
		}
		if syncErr != nil {
			os.Remove(target)
			return "", cleanup, fmt.Errorf("sync downloaded archive: %w", syncErr)
		}
		if closeErr != nil {
			os.Remove(target)
			return "", cleanup, fmt.Errorf("close downloaded archive: %w", closeErr)
		}
		if written > maxDownloadBytes {
			os.Remove(target)
			return "", cleanup, fmt.Errorf("archive exceeds %d bytes", maxDownloadBytes)
		}
		return target, cleanup, nil
	}
	local, err := filepath.Abs(source)
	if err != nil {
		return "", cleanup, fmt.Errorf("resolve archive path: %w", err)
	}
	info, err := os.Lstat(local)
	if err != nil {
		return "", cleanup, fmt.Errorf("stat archive %s: %w", local, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", cleanup, fmt.Errorf("archive path %s is a symlink", local)
	}
	if !info.Mode().IsRegular() {
		return "", cleanup, fmt.Errorf("archive path %s is not a regular file", local)
	}
	reporter := &progressReporter{fn: progress, total: expectedSize}
	total := expectedSize
	if total <= 0 {
		total = info.Size()
	}
	reporter.downloading(0, total, true)
	snapshot := filepath.Join(work, "local.archive")
	src, err := os.Open(local)
	if err != nil {
		return "", cleanup, fmt.Errorf("open archive %s: %w", local, err)
	}
	defer src.Close()
	dst, err := os.OpenFile(snapshot, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", cleanup, fmt.Errorf("snapshot archive: %w", err)
	}
	reader := &progressReader{reader: src, report: reporter}
	written, copyErr := copyLimited(dst, reader, maxDownloadBytes)
	reporter.downloading(written, total, true)
	syncErr := dst.Sync()
	closeErr := dst.Close()
	if copyErr != nil {
		return "", cleanup, fmt.Errorf("snapshot archive: %w", copyErr)
	}
	if syncErr != nil {
		return "", cleanup, fmt.Errorf("sync archive snapshot: %w", syncErr)
	}
	if closeErr != nil {
		return "", cleanup, fmt.Errorf("close archive snapshot: %w", closeErr)
	}
	if written > maxDownloadBytes {
		return "", cleanup, fmt.Errorf("archive exceeds %d bytes", maxDownloadBytes)
	}
	return snapshot, cleanup, nil
}

func copyLimited(dst io.Writer, src io.Reader, limit int64) (int64, error) {
	return io.Copy(dst, io.LimitReader(src, limit+1))
}

func (e *Engine) secureStateRoots() error {
	for _, dir := range []string{e.StateRoot, filepath.Join(e.StateRoot, "cache"), filepath.Join(e.StateRoot, "tmp")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create state directory %s: %w", dir, err)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("secure state directory %s: %w", dir, err)
		}
	}
	return nil
}

func hashTree(root string) (protocol.Checksums, error) {
	files, err := collectRegularFiles(root)
	if err != nil {
		return nil, err
	}
	checksums := make(protocol.Checksums, len(files))
	for _, relative := range files {
		hash, err := archive.HashFile(filepath.Join(root, filepath.FromSlash(relative)))
		if err != nil {
			return nil, err
		}
		checksums[relative] = hash
	}
	return checksums, nil
}

func collectRegularFiles(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(current string, entry fs.DirEntry, walkErr error) error {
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
			return fmt.Errorf("symlink is not allowed under %s", root)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("special file is not allowed under %s", root)
		}
		rel, err := filepath.Rel(root, current)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", root, err)
	}
	sort.Strings(files)
	return files, nil
}

func writeJSONFile(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
