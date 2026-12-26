package archive

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPackAndExtractRoundTrip(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "work")
	payload := filepath.Join(source, "payload")
	if err := os.MkdirAll(payload, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(payload, "app"), []byte("hello"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(payload, "data.txt"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"zip", "tar.gz"} {
		archivePath := filepath.Join(root, "bundle."+format)
		if err := PackDirectory(source, archivePath, format); err != nil {
			t.Fatalf("pack %s: %v", format, err)
		}
		dest := filepath.Join(root, "extract-"+strings.ReplaceAll(format, ".", "-"))
		if _, err := Extract(archivePath, format, dest); err != nil {
			t.Fatalf("extract %s: %v", format, err)
		}
		data, err := os.ReadFile(filepath.Join(dest, "payload", "data.txt"))
		if err != nil || string(data) != "data" {
			t.Fatalf("%s extracted data = %q, %v", format, data, err)
		}
		info, err := os.Stat(filepath.Join(dest, "payload", "app"))
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
			t.Fatalf("%s lost executable bit: %o", format, info.Mode().Perm())
		}
	}
}

func TestExtractRejectsTraversalAndSymlinks(t *testing.T) {
	root := t.TempDir()
	archivePath := filepath.Join(root, "evil.zip")
	file, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	part, err := writer.Create("../escape.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("evil")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "dest")
	if _, err := Extract(archivePath, "zip", dest); err == nil {
		t.Fatal("expected traversal archive to fail")
	}
	if _, err := os.Stat(filepath.Join(root, "escape.txt")); !os.IsNotExist(err) {
		t.Fatal("traversal file escaped extraction directory")
	}

	symlinkArchive := filepath.Join(root, "symlink.zip")
	file, err = os.Create(symlinkArchive)
	if err != nil {
		t.Fatal(err)
	}
	writer = zip.NewWriter(file)
	header := &zip.FileHeader{Name: "payload/link", Method: zip.Store}
	header.SetMode(os.ModeSymlink | 0o777)
	part, err = writer.CreateHeader(header)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("/etc/passwd"))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Extract(symlinkArchive, "zip", filepath.Join(root, "dest2")); err == nil {
		t.Fatal("expected symlink archive to fail")
	}
}

func TestHashFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := HashFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("hello"))
	want := hex.EncodeToString(sum[:])
	if got != want {
		t.Fatalf("hash = %s, want %s", got, want)
	}
}

func TestCopyTreeRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := CopyTree(link, filepath.Join(root, "copy")); err == nil {
		t.Fatal("expected symlink copy to fail")
	}
}
