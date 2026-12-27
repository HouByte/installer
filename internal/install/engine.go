// Package install implements staged, recoverable product installation lifecycles.
package install

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/HouByte/installer/internal/manifest"
	"github.com/HouByte/installer/internal/platform"
	"github.com/HouByte/installer/internal/protocol"
	"github.com/HouByte/installer/internal/semver"
)

// Engine executes manifest-driven lifecycle operations for one product.
type Engine struct {
	Manifest   *manifest.Manifest
	StateRoot  string
	TargetOS   string
	TargetArch string
	HomeDir    string
	Getenv     func(string) string
	HTTPClient *http.Client
	Stdout     io.Writer
	Stderr     io.Writer
	Exec       ExecFunc
}

// EngineOptions overrides host-dependent behavior for tests and controlled environments.
type EngineOptions struct {
	StateRoot  string
	TargetOS   string
	TargetArch string
	HomeDir    string
	Getenv     func(string) string
	HTTPClient *http.Client
	Stdout     io.Writer
	Stderr     io.Writer
	Exec       ExecFunc
}

// NewEngine creates a lifecycle engine with host defaults.
func NewEngine(m *manifest.Manifest, opts EngineOptions) (*Engine, error) {
	if m == nil {
		return nil, fmt.Errorf("manifest is required")
	}
	goos := opts.TargetOS
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := opts.TargetArch
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	home := opts.HomeDir
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("resolve home directory: %w", err)
		}
	}
	home, err := filepath.Abs(home)
	if err != nil {
		return nil, fmt.Errorf("resolve home path: %w", err)
	}
	getenv := opts.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	stateRoot := opts.StateRoot
	if stateRoot == "" {
		stateRoot, err = platform.StateRoot(m.Product.ID, goos, home, getenv)
		if err != nil {
			return nil, err
		}
	}
	stateRoot, err = filepath.Abs(stateRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve state root: %w", err)
	}
	engine := &Engine{
		Manifest:   m,
		StateRoot:  filepath.Clean(stateRoot),
		TargetOS:   goos,
		TargetArch: goarch,
		HomeDir:    filepath.Clean(home),
		Getenv:     getenv,
		HTTPClient: opts.HTTPClient,
		Stdout:     opts.Stdout,
		Stderr:     opts.Stderr,
		Exec:       opts.Exec,
	}
	if engine.Stdout == nil {
		engine.Stdout = io.Discard
	}
	if engine.Stderr == nil {
		engine.Stderr = io.Discard
	}
	return engine, nil
}

// InstallOptions configures a fresh install.
type InstallOptions struct {
	TargetID string
	Version  string
	Archive  string
	SHA256   string
}

// UpdateOptions configures an upgrade over an existing install.
type UpdateOptions struct {
	TargetID    string
	Version     string
	Archive     string
	SHA256      string
	ArchiveSize int64
	Prepared    *protocol.PreparedRelease
	Progress    ProgressFunc
}

// RepairOptions configures a local reinstall from the cached payload.
type RepairOptions struct {
	TargetID string
}

// RollbackOptions configures a rollback to the previous cached version.
type RollbackOptions struct {
	TargetID string
}

// UninstallOptions configures uninstall behavior.
type UninstallOptions struct {
	TargetID  string
	PurgeData bool
}

// Install performs a fresh installation.
func (e *Engine) Install(ctx context.Context, opts InstallOptions) (*State, error) {
	lock, err := e.acquireStateLock()
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.release() }()
	if err := e.recoverJournal(); err != nil {
		return nil, err
	}
	if _, err := readState(e.StateRoot); err == nil {
		return nil, fmt.Errorf("product %s is already installed; use update or repair", e.Manifest.Product.ID)
	} else if err != ErrNotInstalled {
		return nil, err
	}
	target, err := e.selectTarget(opts.TargetID)
	if err != nil {
		return nil, err
	}
	if _, err := semver.Parse(opts.Version); err != nil {
		return nil, fmt.Errorf("invalid version: %w", err)
	}
	installRoot, _, err := e.resolveTargetPaths(target)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(installRoot); err == nil {
		return nil, fmt.Errorf("install root %s already exists without installer state; refusing to overwrite", installRoot)
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("inspect install root %s: %w", installRoot, err)
	}
	if target.Package.Format == "msi" {
		return e.installMSI(ctx, target, opts.Version, opts.Archive, opts.SHA256, installRoot)
	}
	payloadDir, err := e.ensureCachedPayload(ctx, target, opts.Version, opts.Archive, opts.SHA256)
	if err != nil {
		return nil, err
	}
	if err := e.verifyCachedPayloadSignature(ctx, target, payloadDir); err != nil {
		return nil, err
	}
	record := VersionRecord{
		Version:       opts.Version,
		ArchiveSHA256: opts.SHA256,
		PackageName:   filepath.Base(opts.Archive),
		Format:        target.Package.Format,
		InstalledAt:   nowString(),
	}
	if rendered, err := manifest.RenderTemplate(target.Package.Artifact, manifest.TemplateVars(e.Manifest, target, opts.Version)); err == nil {
		record.PackageName = rendered
	}
	nextState := State{
		SchemaVersion: stateSchemaVersion,
		ProductID:     e.Manifest.Product.ID,
		TargetID:      target.ID,
		OS:            target.OS,
		Arch:          target.Arch,
		Current:       record,
	}
	return e.replacePayload(target, installRoot, payloadDir, nextState)
}

// Update installs a strictly newer version while preserving user data.
func (e *Engine) Update(ctx context.Context, opts UpdateOptions) (*State, error) {
	lock, err := e.acquireStateLock()
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.release() }()
	if opts.Prepared != nil {
		prepared := opts.Prepared
		if err := prepared.Validate(); err != nil {
			return nil, fmt.Errorf("prepared release: %w", err)
		}
		if prepared.ProductID != e.Manifest.Product.ID {
			return nil, errorf(ErrorTargetMismatch, "prepared product %q does not match manifest %q", prepared.ProductID, e.Manifest.Product.ID)
		}
		if opts.TargetID != "" && opts.TargetID != prepared.TargetID {
			return nil, errorf(ErrorTargetMismatch, "target %q does not match prepared target %q", opts.TargetID, prepared.TargetID)
		}
		if opts.Version != "" && opts.Version != prepared.Version {
			return nil, errorf(ErrorTargetMismatch, "version %q does not match prepared version %q", opts.Version, prepared.Version)
		}
		if opts.SHA256 != "" && opts.SHA256 != prepared.ArchiveSHA256 {
			return nil, errorf(ErrorTargetMismatch, "sha256 does not match prepared release")
		}
		opts.TargetID = prepared.TargetID
		opts.Version = prepared.Version
		opts.Archive = ""
		opts.SHA256 = prepared.ArchiveSHA256
		opts.ArchiveSize = prepared.ArchiveSize
	}
	if err := e.recoverJournal(); err != nil {
		return nil, err
	}
	current, err := readState(e.StateRoot)
	if err != nil {
		return nil, err
	}
	target, err := e.targetForState(current, opts.TargetID)
	if err != nil {
		return nil, err
	}
	if _, err := semver.Parse(opts.Version); err != nil {
		return nil, fmt.Errorf("invalid version: %w", err)
	}
	oldVersion, _ := semver.Parse(current.Current.Version)
	newVersion, _ := semver.Parse(opts.Version)
	switch compare := semver.Compare(newVersion, oldVersion); {
	case compare == 0:
		return nil, fmt.Errorf("version %s is already installed; use repair", opts.Version)
	case compare < 0:
		return nil, fmt.Errorf("update version %s is older than installed version %s; use rollback", opts.Version, current.Current.Version)
	}
	installRoot, _, err := e.resolveTargetPaths(target)
	if err != nil {
		return nil, err
	}
	if target.Package.Format == "msi" {
		if opts.Prepared != nil {
			cacheDir := e.cacheDir(opts.Version, target.ID)
			record, err := e.cacheRecordFor(target, opts.Version, opts.SHA256)
			if err != nil {
				return nil, err
			}
			reportPhase(opts.Progress, "verifying", opts.ArchiveSize)
			msiPath, err := e.verifyMSICache(cacheDir, &record)
			if err != nil {
				return nil, withCode(ErrorCacheInvalid, fmt.Errorf("verify prepared cache: %w", err))
			}
			if err := e.verifySignature(ctx, target, msiPath); err != nil {
				return nil, err
			}
			reportPhase(opts.Progress, "installing", opts.ArchiveSize)
			return e.applyMSIUpdate(ctx, current, target, opts.Version, opts.SHA256, installRoot, msiPath)
		}
		return e.updateMSIWithProgress(ctx, current, target, opts.Version, opts.Archive, opts.SHA256, installRoot, opts.ArchiveSize, opts.Progress)
	}
	var payloadDir string
	if opts.Prepared != nil {
		cacheDir := e.cacheDir(opts.Version, target.ID)
		record, err := e.cacheRecordFor(target, opts.Version, opts.SHA256)
		if err != nil {
			return nil, err
		}
		reportPhase(opts.Progress, "verifying", opts.ArchiveSize)
		payloadDir, err = e.verifyCache(cacheDir, target, &record)
		if err != nil {
			return nil, withCode(ErrorCacheInvalid, fmt.Errorf("verify prepared cache: %w", err))
		}
	} else {
		payloadDir, err = e.ensureCachedPayloadWithProgress(ctx, target, opts.Version, opts.Archive, opts.SHA256, opts.ArchiveSize, opts.Progress)
		if err != nil {
			return nil, err
		}
	}
	if err := e.verifyCachedPayloadSignature(ctx, target, payloadDir); err != nil {
		return nil, err
	}
	reportPhase(opts.Progress, "installing", opts.ArchiveSize)
	record := VersionRecord{
		Version:       opts.Version,
		ArchiveSHA256: opts.SHA256,
		PackageName:   filepath.Base(opts.Archive),
		Format:        target.Package.Format,
		InstalledAt:   nowString(),
	}
	if rendered, err := manifest.RenderTemplate(target.Package.Artifact, manifest.TemplateVars(e.Manifest, target, opts.Version)); err == nil {
		record.PackageName = rendered
	}
	previous := current.Current
	nextState := *current
	nextState.Current = record
	nextState.Previous = &previous
	return e.replacePayload(target, installRoot, payloadDir, nextState)
}

// Repair reinstalls the current version from its verified local cache.
func (e *Engine) Repair(opts RepairOptions) (*State, error) {
	lock, err := e.acquireStateLock()
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.release() }()
	if err := e.recoverJournal(); err != nil {
		return nil, err
	}
	current, err := readState(e.StateRoot)
	if err != nil {
		return nil, err
	}
	target, err := e.targetForState(current, opts.TargetID)
	if err != nil {
		return nil, err
	}
	installRoot, _, err := e.resolveTargetPaths(target)
	if err != nil {
		return nil, err
	}
	if target.Package.Format == "msi" {
		return e.repairMSI(current, target, installRoot)
	}
	cacheDir := e.cacheDir(current.Current.Version, target.ID)
	payloadDir, err := e.verifyCache(cacheDir, target, &cacheRecord{
		Version:       current.Current.Version,
		TargetID:      target.ID,
		ArchiveSHA256: current.Current.ArchiveSHA256,
		PackageName:   current.Current.PackageName,
		Format:        current.Current.Format,
	})
	if err != nil {
		return nil, fmt.Errorf("verify cached version %s for repair: %w", current.Current.Version, err)
	}
	if err := e.verifyCachedPayloadSignature(context.Background(), target, payloadDir); err != nil {
		return nil, err
	}
	nextState := *current
	return e.replacePayload(target, installRoot, payloadDir, nextState)
}

// Rollback swaps current and previous versions using verified local caches.
func (e *Engine) Rollback(opts RollbackOptions) (*State, error) {
	lock, err := e.acquireStateLock()
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.release() }()
	if err := e.recoverJournal(); err != nil {
		return nil, err
	}
	current, err := readState(e.StateRoot)
	if err != nil {
		return nil, err
	}
	if current.Previous == nil {
		return nil, fmt.Errorf("product %s has no previous version to roll back to", e.Manifest.Product.ID)
	}
	target, err := e.targetForState(current, opts.TargetID)
	if err != nil {
		return nil, err
	}
	installRoot, _, err := e.resolveTargetPaths(target)
	if err != nil {
		return nil, err
	}
	if target.Package.Format == "msi" {
		return e.rollbackMSI(current, target, installRoot)
	}
	cacheDir := e.cacheDir(current.Previous.Version, target.ID)
	payloadDir, err := e.verifyCache(cacheDir, target, &cacheRecord{
		Version:       current.Previous.Version,
		TargetID:      target.ID,
		ArchiveSHA256: current.Previous.ArchiveSHA256,
		PackageName:   current.Previous.PackageName,
		Format:        current.Previous.Format,
	})
	if err != nil {
		return nil, fmt.Errorf("verify cached previous version %s for rollback: %w", current.Previous.Version, err)
	}
	if err := e.verifyCachedPayloadSignature(context.Background(), target, payloadDir); err != nil {
		return nil, err
	}
	oldCurrent := current.Current
	nextState := *current
	nextState.Current = *current.Previous
	nextState.Previous = &oldCurrent
	return e.replacePayload(target, installRoot, payloadDir, nextState)
}

// Status returns committed installation state after recovering any interrupted transaction.
func (e *Engine) Status() (*State, error) {
	lock, err := e.acquireStateLock()
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.release() }()
	if err := e.recoverJournal(); err != nil {
		return nil, err
	}
	return readState(e.StateRoot)
}

// ResolveTargetID picks the target id for an explicit target or the current host platform.
func (e *Engine) ResolveTargetID(explicit string) (string, error) {
	target, err := e.selectTarget(explicit)
	if err != nil {
		return "", err
	}
	return target.ID, nil
}

func (e *Engine) selectTarget(explicit string) (*manifest.Target, error) {
	if explicit != "" {
		target, ok := e.Manifest.Target(explicit)
		if !ok {
			return nil, fmt.Errorf("unknown target %q", explicit)
		}
		return target, nil
	}
	var exact []*manifest.Target
	var universal []*manifest.Target
	for i := range e.Manifest.Targets {
		target := &e.Manifest.Targets[i]
		switch {
		case target.OS == e.TargetOS && target.Arch == e.TargetArch:
			exact = append(exact, target)
		case target.OS == e.TargetOS && e.TargetOS == "darwin" && target.Arch == "universal":
			universal = append(universal, target)
		}
	}
	candidates := exact
	if len(candidates) == 0 {
		candidates = universal
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("no manifest target matches %s/%s", e.TargetOS, e.TargetArch)
	}
	if len(candidates) > 1 {
		return nil, fmt.Errorf("multiple manifest targets match %s/%s; specify --target", e.TargetOS, e.TargetArch)
	}
	return candidates[0], nil
}

func (e *Engine) targetForState(state *State, explicit string) (*manifest.Target, error) {
	if explicit != "" && explicit != state.TargetID {
		return nil, fmt.Errorf("target %q does not match installed target %q", explicit, state.TargetID)
	}
	target, ok := e.Manifest.Target(state.TargetID)
	if !ok {
		return nil, fmt.Errorf("installed target %q is not present in the manifest", state.TargetID)
	}
	if target.OS != state.OS || target.Arch != state.Arch {
		return nil, fmt.Errorf("installed target %q no longer matches the manifest", state.TargetID)
	}
	return target, nil
}

func (e *Engine) resolveTargetPaths(target *manifest.Target) (string, string, error) {
	installRoot, err := platform.ExpandPath(target.Install.Root, e.HomeDir, e.Getenv)
	if err != nil {
		return "", "", fmt.Errorf("install root: %w", err)
	}
	dataDir, err := platform.ExpandPath(target.Install.DataDir, e.HomeDir, e.Getenv)
	if err != nil {
		return "", "", fmt.Errorf("data directory: %w", err)
	}
	if err := validateOwnedPaths(installRoot, dataDir, e.StateRoot, e.HomeDir); err != nil {
		return "", "", err
	}
	return installRoot, dataDir, nil
}

func newTransactionID() string {
	return fmt.Sprintf("%d", time.Now().UTC().UnixNano())
}
