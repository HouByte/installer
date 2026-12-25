// Package archive provides safe extraction, deterministic packing, hashing, and tree copying.
package archive

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	maxFiles      = 100000
	maxTotalBytes = int64(4 << 30)
	maxFileBytes  = int64(2 << 30)
)

// Stats describes an extracted archive.
type Stats struct {
	Files int
	Bytes int64
}

// HashFile returns the lowercase SHA-256 hex digest of a file.
func HashFile(name string) (string, error) {
	file, err := os.Open(name)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", name, err)
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", fmt.Errorf("hash %s: %w", name, err)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// CopyTree copies a regular file or directory tree. It rejects symlinks and special files.
func CopyTree(src, dst string) error {
	src = filepath.Clean(src)
	dst = filepath.Clean(dst)
	info, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("stat %s: %w", src, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to copy symlink %s", src)
	}
	if info.IsDir() {
		if err := os.MkdirAll(dst, 0o700); err != nil {
			return fmt.Errorf("create directory %s: %w", dst, err)
		}
		if err := os.Chmod(dst, 0o700); err != nil {
			return fmt.Errorf("secure directory %s: %w", dst, err)
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return fmt.Errorf("read directory %s: %w", src, err)
		}
		for _, entry := range entries {
			if err := CopyTree(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("refusing to copy special file %s", src)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return fmt.Errorf("create parent directory for %s: %w", dst, err)
	}
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open source file %s: %w", src, err)
	}
	defer in.Close()
	mode := os.FileMode(0o600)
	if info.Mode().Perm()&0o111 != 0 {
		mode = 0o700
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return fmt.Errorf("create destination file %s: %w", dst, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return fmt.Errorf("copy %s to %s: %w", src, dst, err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("close destination file %s: %w", dst, err)
	}
	if err := os.Chmod(dst, mode); err != nil {
		return fmt.Errorf("set permissions on %s: %w", dst, err)
	}
	return nil
}

// Extract safely unpacks a zip or tar.gz archive into an empty destination directory.
func Extract(archivePath, format, dest string) (Stats, error) {
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return Stats{}, fmt.Errorf("create extraction directory: %w", err)
	}
	if err := os.Chmod(dest, 0o700); err != nil {
		return Stats{}, fmt.Errorf("secure extraction directory: %w", err)
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		return Stats{}, fmt.Errorf("read extraction directory: %w", err)
	}
	if len(entries) != 0 {
		return Stats{}, fmt.Errorf("extraction directory %s is not empty", dest)
	}
	switch format {
	case "zip":
		return extractZip(archivePath, dest)
	case "tar.gz":
		return extractTarGz(archivePath, dest)
	default:
		return Stats{}, fmt.Errorf("unsupported archive format %q", format)
	}
}

func extractZip(archivePath, dest string) (Stats, error) {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return Stats{}, fmt.Errorf("open zip %s: %w", archivePath, err)
	}
	defer reader.Close()
	var stats Stats
	for _, file := range reader.File {
		clean, err := cleanArchivePath(file.Name)
		if err != nil {
			return Stats{}, fmt.Errorf("zip entry %q: %w", file.Name, err)
		}
		if clean == "" {
			continue
		}
		mode := file.Mode()
		if mode&os.ModeSymlink != 0 {
			return Stats{}, fmt.Errorf("zip entry %q is a symlink", file.Name)
		}
		if mode&os.ModeType != 0 && !mode.IsDir() && !mode.IsRegular() {
			return Stats{}, fmt.Errorf("zip entry %q has unsupported file type", file.Name)
		}
		target, err := secureTarget(dest, clean)
		if err != nil {
			return Stats{}, fmt.Errorf("zip entry %q: %w", file.Name, err)
		}
		if file.FileInfo().IsDir() || mode.IsDir() {
			if err := os.MkdirAll(target, 0o700); err != nil {
				return Stats{}, fmt.Errorf("create directory %s: %w", target, err)
			}
			if err := os.Chmod(target, 0o700); err != nil {
				return Stats{}, fmt.Errorf("secure directory %s: %w", target, err)
			}
			continue
		}
		if file.UncompressedSize64 > uint64(maxFileBytes) {
			return Stats{}, fmt.Errorf("zip entry %q exceeds the maximum file size", file.Name)
		}
		stats.Files++
		if stats.Files > maxFiles {
			return Stats{}, fmt.Errorf("archive contains more than %d files", maxFiles)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return Stats{}, fmt.Errorf("create parent directory for %s: %w", target, err)
		}
		rc, err := file.Open()
		if err != nil {
			return Stats{}, fmt.Errorf("open zip entry %q: %w", file.Name, err)
		}
		written, copyErr := copyWithLimit(rc, target, fileMode(mode), minInt64(int64(file.UncompressedSize64), maxFileBytes))
		closeErr := rc.Close()
		if copyErr != nil {
			return Stats{}, fmt.Errorf("extract zip entry %q: %w", file.Name, copyErr)
		}
		if closeErr != nil {
			return Stats{}, fmt.Errorf("close zip entry %q: %w", file.Name, closeErr)
		}
		stats.Bytes += written
		if stats.Bytes > maxTotalBytes {
			return Stats{}, fmt.Errorf("archive expands beyond %d bytes", maxTotalBytes)
		}
	}
	return stats, nil
}

func extractTarGz(archivePath, dest string) (Stats, error) {
	file, err := os.Open(archivePath)
	if err != nil {
		return Stats{}, fmt.Errorf("open archive %s: %w", archivePath, err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return Stats{}, fmt.Errorf("open gzip stream %s: %w", archivePath, err)
	}
	defer gz.Close()
	reader := tar.NewReader(gz)
	var stats Stats
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Stats{}, fmt.Errorf("read tar entry: %w", err)
		}
		clean, err := cleanArchivePath(header.Name)
		if err != nil {
			return Stats{}, fmt.Errorf("tar entry %q: %w", header.Name, err)
		}
		if clean == "" {
			continue
		}
		target, err := secureTarget(dest, clean)
		if err != nil {
			return Stats{}, fmt.Errorf("tar entry %q: %w", header.Name, err)
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o700); err != nil {
				return Stats{}, fmt.Errorf("create directory %s: %w", target, err)
			}
			if err := os.Chmod(target, 0o700); err != nil {
				return Stats{}, fmt.Errorf("secure directory %s: %w", target, err)
			}
		case tar.TypeReg, tar.TypeRegA:
			if header.Size < 0 || header.Size > maxFileBytes {
				return Stats{}, fmt.Errorf("tar entry %q exceeds the maximum file size", header.Name)
			}
			stats.Files++
			if stats.Files > maxFiles {
				return Stats{}, fmt.Errorf("archive contains more than %d files", maxFiles)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return Stats{}, fmt.Errorf("create parent directory for %s: %w", target, err)
			}
			written, err := copyWithLimit(reader, target, fileMode(os.FileMode(header.Mode)), header.Size)
			if err != nil {
				return Stats{}, fmt.Errorf("extract tar entry %q: %w", header.Name, err)
			}
			stats.Bytes += written
			if stats.Bytes > maxTotalBytes {
				return Stats{}, fmt.Errorf("archive expands beyond %d bytes", maxTotalBytes)
			}
		default:
			return Stats{}, fmt.Errorf("tar entry %q has unsupported type %d", header.Name, header.Typeflag)
		}
	}
	return stats, nil
}

func copyWithLimit(reader io.Reader, target string, mode os.FileMode, expected int64) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return 0, fmt.Errorf("create parent directory: %w", err)
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return 0, fmt.Errorf("create file %s: %w", target, err)
	}
	limit := maxFileBytes
	if expected >= 0 && expected < limit {
		limit = expected
	}
	written, copyErr := io.Copy(out, io.LimitReader(reader, limit+1))
	closeErr := out.Close()
	if copyErr != nil {
		return 0, copyErr
	}
	if closeErr != nil {
		return 0, closeErr
	}
	if written > limit {
		return 0, fmt.Errorf("entry expanded past its declared size")
	}
	if err := os.Chmod(target, mode); err != nil {
		return 0, fmt.Errorf("set file permissions: %w", err)
	}
	return written, nil
}

func fileMode(mode os.FileMode) os.FileMode {
	if mode.Perm()&0o111 != 0 {
		return 0o700
	}
	return 0o600
}

func cleanArchivePath(name string) (string, error) {
	if name == "" || strings.ContainsRune(name, '\x00') {
		return "", fmt.Errorf("path is empty or contains NUL")
	}
	if strings.Contains(name, `\`) {
		return "", fmt.Errorf("path contains a backslash")
	}
	if strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("path is absolute")
	}
	if len(name) >= 2 && name[1] == ':' {
		return "", fmt.Errorf("path contains a drive prefix")
	}
	clean := path.Clean(name)
	if clean == "." {
		return "", nil
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("path escapes archive root")
	}
	return clean, nil
}

func secureTarget(root, clean string) (string, error) {
	target := filepath.Join(root, filepath.FromSlash(clean))
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("path escapes destination")
	}
	return target, nil
}

type walkEntry struct {
	absolute string
	relative string
	info     os.FileInfo
}

// PackDirectory packs a directory tree into a deterministic zip or tar.gz archive.
func PackDirectory(sourceDir, archivePath, format string) error {
	sourceDir = filepath.Clean(sourceDir)
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o700); err != nil {
		return fmt.Errorf("create archive parent directory: %w", err)
	}
	entries, err := collectWalkEntries(sourceDir)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(archivePath), ".pack-*")
	if err != nil {
		return fmt.Errorf("create temporary archive: %w", err)
	}
	tmpName := tmp.Name()
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("close temporary archive: %w", err)
	}
	defer os.Remove(tmpName)
	switch format {
	case "zip":
		err = writeZip(tmpName, entries)
	case "tar.gz":
		err = writeTarGz(tmpName, entries)
	default:
		return fmt.Errorf("unsupported archive format %q", format)
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return fmt.Errorf("secure temporary archive: %w", err)
	}
	if err := os.Rename(tmpName, archivePath); err != nil {
		return fmt.Errorf("commit archive %s: %w", archivePath, err)
	}
	return nil
}

func collectWalkEntries(root string) ([]walkEntry, error) {
	var entries []walkEntry
	err := filepath.WalkDir(root, func(current string, dirEntry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if current == root {
			return nil
		}
		info, err := dirEntry.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to package symlink %s", current)
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("refusing to package special file %s", current)
		}
		rel, err := filepath.Rel(root, current)
		if err != nil {
			return err
		}
		entries = append(entries, walkEntry{
			absolute: current,
			relative: filepath.ToSlash(rel),
			info:     info,
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", root, err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].relative < entries[j].relative })
	return entries, nil
}

func fixedTime() time.Time {
	return time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
}

func writeZip(target string, entries []walkEntry) error {
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("create zip: %w", err)
	}
	writer := zip.NewWriter(out)
	for _, entry := range entries {
		name := entry.relative
		if entry.info.IsDir() {
			name += "/"
		}
		header, err := zip.FileInfoHeader(entry.info)
		if err != nil {
			writer.Close()
			out.Close()
			return fmt.Errorf("create zip header for %s: %w", entry.relative, err)
		}
		header.Name = name
		header.Modified = fixedTime()
		if entry.info.IsDir() {
			header.Method = zip.Store
			if _, err := writer.CreateHeader(header); err != nil {
				writer.Close()
				out.Close()
				return fmt.Errorf("write zip directory %s: %w", entry.relative, err)
			}
			continue
		}
		header.Method = zip.Deflate
		part, err := writer.CreateHeader(header)
		if err != nil {
			writer.Close()
			out.Close()
			return fmt.Errorf("write zip header for %s: %w", entry.relative, err)
		}
		file, err := os.Open(entry.absolute)
		if err != nil {
			writer.Close()
			out.Close()
			return fmt.Errorf("open %s: %w", entry.absolute, err)
		}
		_, copyErr := io.Copy(part, file)
		closeErr := file.Close()
		if copyErr != nil {
			writer.Close()
			out.Close()
			return fmt.Errorf("pack file %s: %w", entry.absolute, copyErr)
		}
		if closeErr != nil {
			writer.Close()
			out.Close()
			return fmt.Errorf("close %s: %w", entry.absolute, closeErr)
		}
	}
	if err := writer.Close(); err != nil {
		out.Close()
		return fmt.Errorf("close zip writer: %w", err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("close zip file: %w", err)
	}
	return nil
}

func writeTarGz(target string, entries []walkEntry) error {
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("create tar.gz: %w", err)
	}
	gz, err := gzip.NewWriterLevel(out, gzip.BestCompression)
	if err != nil {
		out.Close()
		return fmt.Errorf("create gzip writer: %w", err)
	}
	gz.Header.ModTime = time.Unix(0, 0).UTC()
	gz.Header.OS = 255
	writer := tar.NewWriter(gz)
	for _, entry := range entries {
		header := &tar.Header{
			Name:    entry.relative,
			Mode:    int64(entry.info.Mode().Perm()),
			ModTime: fixedTime(),
			Format:  tar.FormatPAX,
		}
		if entry.info.IsDir() {
			header.Typeflag = tar.TypeDir
			header.Name += "/"
			header.Mode = 0o755
			if err := writer.WriteHeader(header); err != nil {
				writer.Close()
				gz.Close()
				out.Close()
				return fmt.Errorf("write tar directory %s: %w", entry.relative, err)
			}
			continue
		}
		header.Typeflag = tar.TypeReg
		header.Size = entry.info.Size()
		if header.Mode&0o111 != 0 {
			header.Mode = 0o755
		} else {
			header.Mode = 0o644
		}
		if err := writer.WriteHeader(header); err != nil {
			writer.Close()
			gz.Close()
			out.Close()
			return fmt.Errorf("write tar header for %s: %w", entry.relative, err)
		}
		file, err := os.Open(entry.absolute)
		if err != nil {
			writer.Close()
			gz.Close()
			out.Close()
			return fmt.Errorf("open %s: %w", entry.absolute, err)
		}
		_, copyErr := io.Copy(writer, file)
		closeErr := file.Close()
		if copyErr != nil {
			writer.Close()
			gz.Close()
			out.Close()
			return fmt.Errorf("pack file %s: %w", entry.absolute, copyErr)
		}
		if closeErr != nil {
			writer.Close()
			gz.Close()
			out.Close()
			return fmt.Errorf("close %s: %w", entry.absolute, closeErr)
		}
	}
	if err := writer.Close(); err != nil {
		gz.Close()
		out.Close()
		return fmt.Errorf("close tar writer: %w", err)
	}
	if err := gz.Close(); err != nil {
		out.Close()
		return fmt.Errorf("close gzip writer: %w", err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("close tar.gz file: %w", err)
	}
	return nil
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
