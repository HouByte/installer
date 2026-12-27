package install

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/HouByte/installer/internal/archive"
	"github.com/HouByte/installer/internal/manifest"
)

func (e *Engine) ensureCachedMSI(ctx context.Context, target *manifest.Target, version, source, expectedSHA string) (string, error) {
	return e.ensureCachedMSIWithProgress(ctx, target, version, source, expectedSHA, 0, nil)
}

func (e *Engine) ensureCachedMSIWithProgress(ctx context.Context, target *manifest.Target, version, source, expectedSHA string, expectedSize int64, progress ProgressFunc) (string, error) {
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
	if cached, err := e.verifyMSICache(cacheDir, &record); err == nil {
		reportPhase(progress, "verifying", expectedSize)
		return cached, nil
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
		return "", errorf(ErrorDownloadFailed, "inspect downloaded package: %v", err)
	}
	if expectedSize > 0 && info.Size() != expectedSize {
		return "", errorf(ErrorPackageSize, "package size mismatch: expected %d, got %d", expectedSize, info.Size())
	}
	reportPhase(progress, "verifying", info.Size())
	actualSHA, err := archive.HashFile(archivePath)
	if err != nil {
		return "", err
	}
	if actualSHA != expectedSHA {
		return "", errorf(ErrorChecksumMismatch, "archive sha256 mismatch: expected %s, got %s", expectedSHA, actualSHA)
	}
	tmpCache, err := os.MkdirTemp(filepath.Join(e.StateRoot, "cache"), ".incoming-")
	if err != nil {
		return "", fmt.Errorf("create cache staging directory: %w", err)
	}
	defer os.RemoveAll(tmpCache)
	if err := os.Chmod(tmpCache, 0o700); err != nil {
		return "", fmt.Errorf("secure cache staging directory: %w", err)
	}
	if err := archive.CopyTree(archivePath, filepath.Join(tmpCache, artifactName)); err != nil {
		return "", fmt.Errorf("cache msi package: %w", err)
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
	verified, err := e.verifyMSICache(cacheDir, &record)
	if err != nil {
		return "", fmt.Errorf("verify committed cache: %w", err)
	}
	return verified, nil
}

func (e *Engine) verifyMSICache(cacheDir string, expected *cacheRecord) (string, error) {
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
	if record.TargetID == "" || record.Version == "" {
		return "", fmt.Errorf("cache record target or version mismatch")
	}
	if record.Format != "msi" {
		return "", fmt.Errorf("cache record format %q is not msi", record.Format)
	}
	if expected != nil {
		if record.Version != expected.Version || record.TargetID != expected.TargetID || record.ArchiveSHA256 != expected.ArchiveSHA256 || record.Format != expected.Format || record.PackageName != expected.PackageName {
			return "", fmt.Errorf("cache record does not match expected release")
		}
	}
	path := filepath.Join(cacheDir, record.PackageName)
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("cached msi package: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", fmt.Errorf("cached msi package %s must be a regular file", record.PackageName)
	}
	hash, err := archive.HashFile(path)
	if err != nil {
		return "", err
	}
	if hash != record.ArchiveSHA256 {
		return "", fmt.Errorf("cached msi package hash mismatch")
	}
	return path, nil
}

func (e *Engine) msiCacheRecord(target *manifest.Target, record VersionRecord) cacheRecord {
	return cacheRecord{
		Version:       record.Version,
		TargetID:      target.ID,
		ArchiveSHA256: record.ArchiveSHA256,
		PackageName:   record.PackageName,
		Format:        record.Format,
	}
}

func (e *Engine) runMSI(ctx context.Context, args ...string) error {
	if e.Exec == nil && runtime.GOOS != "windows" {
		return fmt.Errorf("msi packages can only be installed on Windows")
	}
	code, err := e.runTool(ctx, "", nil, "msiexec", args...)
	if err != nil {
		return fmt.Errorf("run msiexec: %w", err)
	}
	switch code {
	case 0:
		return nil
	case 1641, 3010:
		if e.Stderr != nil {
			fmt.Fprintf(e.Stderr, "msiexec requested a reboot (exit code %d)\n", code)
		}
		return nil
	default:
		return fmt.Errorf("msiexec exited with code %d", code)
	}
}

func (e *Engine) msiInstallArgs(target *manifest.Target, msiPath, installRoot string, repair bool) []string {
	args := []string{"/i", msiPath, "/qn", "/norestart"}
	if repair {
		args = append(args, "REINSTALL=ALL", "REINSTALLMODE=vomus")
	}
	if target.Install.MSIDirProperty != "" {
		args = append(args, target.Install.MSIDirProperty+"="+installRoot)
	}
	return args
}

func (e *Engine) checkMSIInstalledEntry(target *manifest.Target, installRoot string) error {
	if target.Install.MSIDirProperty == "" {
		return nil
	}
	entry, err := joinUnder(installRoot, target.Install.Entry)
	if err != nil {
		return fmt.Errorf("msi entry %q: %w", target.Install.Entry, err)
	}
	if _, err := os.Lstat(entry); err != nil {
		return fmt.Errorf("msi did not install entry %q under %s: %w", target.Install.Entry, installRoot, err)
	}
	return nil
}

func (e *Engine) newVersionRecord(target *manifest.Target, version, sha string) (VersionRecord, error) {
	artifactName, err := manifest.RenderTemplate(target.Package.Artifact, manifest.TemplateVars(e.Manifest, target, version))
	if err != nil {
		return VersionRecord{}, fmt.Errorf("render package name: %w", err)
	}
	return VersionRecord{
		Version:       version,
		ArchiveSHA256: sha,
		PackageName:   artifactName,
		Format:        target.Package.Format,
		InstalledAt:   nowString(),
	}, nil
}

func (e *Engine) commitState(nextState State) (*State, error) {
	nextState.SchemaVersion = stateSchemaVersion
	nextState.LastTransaction = newTransactionID()
	nextState.UpdatedAt = nowString()
	if err := e.secureStateRoots(); err != nil {
		return nil, err
	}
	if err := writeState(e.StateRoot, nextState); err != nil {
		return nil, err
	}
	return &nextState, nil
}

func (e *Engine) installMSI(ctx context.Context, target *manifest.Target, version, source, sha, installRoot string) (*State, error) {
	msiPath, err := e.ensureCachedMSI(ctx, target, version, source, sha)
	if err != nil {
		return nil, err
	}
	if err := e.verifySignature(ctx, target, msiPath); err != nil {
		return nil, err
	}
	if err := e.runMSI(ctx, e.msiInstallArgs(target, msiPath, installRoot, false)...); err != nil {
		return nil, fmt.Errorf("install msi: %w", err)
	}
	if err := e.checkMSIInstalledEntry(target, installRoot); err != nil {
		return nil, err
	}
	record, err := e.newVersionRecord(target, version, sha)
	if err != nil {
		return nil, err
	}
	nextState := State{
		ProductID: e.Manifest.Product.ID,
		TargetID:  target.ID,
		OS:        target.OS,
		Arch:      target.Arch,
		Current:   record,
	}
	return e.commitState(nextState)
}

func (e *Engine) updateMSI(ctx context.Context, current *State, target *manifest.Target, version, source, sha, installRoot string) (*State, error) {
	return e.updateMSIWithProgress(ctx, current, target, version, source, sha, installRoot, 0, nil)
}

func (e *Engine) updateMSIWithProgress(ctx context.Context, current *State, target *manifest.Target, version, source, sha, installRoot string, expectedSize int64, progress ProgressFunc) (*State, error) {
	msiPath, err := e.ensureCachedMSIWithProgress(ctx, target, version, source, sha, expectedSize, progress)
	if err != nil {
		return nil, err
	}
	if err := e.verifySignature(ctx, target, msiPath); err != nil {
		return nil, err
	}
	reportPhase(progress, "installing", expectedSize)
	return e.applyMSIUpdate(ctx, current, target, version, sha, installRoot, msiPath)
}

func (e *Engine) applyMSIUpdate(ctx context.Context, current *State, target *manifest.Target, version, sha, installRoot, msiPath string) (*State, error) {
	if err := e.runMSI(ctx, e.msiInstallArgs(target, msiPath, installRoot, false)...); err != nil {
		return nil, fmt.Errorf("update msi: %w", err)
	}
	if err := e.checkMSIInstalledEntry(target, installRoot); err != nil {
		return nil, err
	}
	record, err := e.newVersionRecord(target, version, sha)
	if err != nil {
		return nil, err
	}
	previous := current.Current
	nextState := *current
	nextState.Current = record
	nextState.Previous = &previous
	return e.commitState(nextState)
}

func (e *Engine) repairMSI(current *State, target *manifest.Target, installRoot string) (*State, error) {
	cacheDir := e.cacheDir(current.Current.Version, target.ID)
	record := e.msiCacheRecord(target, current.Current)
	msiPath, err := e.verifyMSICache(cacheDir, &record)
	if err != nil {
		return nil, fmt.Errorf("verify cached version %s for repair: %w", current.Current.Version, err)
	}
	ctx := context.Background()
	if err := e.verifySignature(ctx, target, msiPath); err != nil {
		return nil, err
	}
	if err := e.runMSI(ctx, e.msiInstallArgs(target, msiPath, installRoot, true)...); err != nil {
		return nil, fmt.Errorf("repair msi: %w", err)
	}
	if err := e.checkMSIInstalledEntry(target, installRoot); err != nil {
		return nil, err
	}
	nextState := *current
	return e.commitState(nextState)
}

func (e *Engine) rollbackMSI(current *State, target *manifest.Target, installRoot string) (*State, error) {
	if current.Previous == nil {
		return nil, fmt.Errorf("product %s has no previous version to roll back to", e.Manifest.Product.ID)
	}
	ctx := context.Background()
	currentMSI, err := e.verifyMSICache(e.cacheDir(current.Current.Version, target.ID), &cacheRecord{
		Version: current.Current.Version, TargetID: target.ID, ArchiveSHA256: current.Current.ArchiveSHA256,
		PackageName: current.Current.PackageName, Format: current.Current.Format,
	})
	if err != nil {
		return nil, fmt.Errorf("verify cached version %s for rollback: %w", current.Current.Version, err)
	}
	previousMSI, err := e.verifyMSICache(e.cacheDir(current.Previous.Version, target.ID), &cacheRecord{
		Version: current.Previous.Version, TargetID: target.ID, ArchiveSHA256: current.Previous.ArchiveSHA256,
		PackageName: current.Previous.PackageName, Format: current.Previous.Format,
	})
	if err != nil {
		return nil, fmt.Errorf("verify cached version %s for rollback: %w", current.Previous.Version, err)
	}
	if err := e.verifySignature(ctx, target, previousMSI); err != nil {
		return nil, err
	}
	if err := e.runMSI(ctx, "/x", currentMSI, "/qn", "/norestart"); err != nil {
		return nil, fmt.Errorf("rollback msi: uninstall current version: %w", err)
	}
	installPrevious := func() error {
		if err := e.runMSI(ctx, e.msiInstallArgs(target, previousMSI, installRoot, false)...); err != nil {
			return err
		}
		return e.checkMSIInstalledEntry(target, installRoot)
	}
	if err := installPrevious(); err != nil {
		restoreErr := e.runMSI(ctx, e.msiInstallArgs(target, currentMSI, installRoot, false)...)
		if restoreErr != nil {
			return nil, fmt.Errorf("rollback msi failed (%v); restoring previous installation also failed: %w", err, restoreErr)
		}
		return nil, fmt.Errorf("rollback msi failed: %w; previous installation restored", err)
	}
	oldCurrent := current.Current
	nextState := *current
	nextState.Current = *current.Previous
	nextState.Previous = &oldCurrent
	return e.commitState(nextState)
}

func (e *Engine) uninstallMSI(ctx context.Context, state *State, target *manifest.Target, dataDir string, purgeData bool) error {
	cacheDir := e.cacheDir(state.Current.Version, target.ID)
	msiPath, err := e.verifyMSICache(cacheDir, &cacheRecord{
		Version: state.Current.Version, TargetID: target.ID, ArchiveSHA256: state.Current.ArchiveSHA256,
		PackageName: state.Current.PackageName, Format: state.Current.Format,
	})
	if err != nil {
		return fmt.Errorf("verify cached msi for uninstall: %w", err)
	}
	if err := e.runMSI(ctx, "/x", msiPath, "/qn", "/norestart"); err != nil {
		return fmt.Errorf("uninstall msi: %w", err)
	}
	if err := os.RemoveAll(e.StateRoot); err != nil {
		return fmt.Errorf("remove installer state %s: %w", e.StateRoot, err)
	}
	if purgeData {
		if err := ensureNotSymlink(dataDir); err != nil {
			return err
		}
		if err := os.RemoveAll(dataDir); err != nil {
			return fmt.Errorf("purge product data %s: %w", dataDir, err)
		}
	}
	return nil
}
