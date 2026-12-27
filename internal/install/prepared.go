package install

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/HouByte/installer/internal/manifest"
	"github.com/HouByte/installer/internal/protocol"
	"github.com/HouByte/installer/internal/semver"
)

// PrepareOptions configures a verified predownload without replacing the installation.
type PrepareOptions struct {
	TargetID string
	Version  string
	Archive  string
	SHA256   string
	Size     int64
	Channel  string
	Progress ProgressFunc
}

// PreparedResult includes the durable metadata path returned to the helper caller.
type PreparedResult struct {
	protocol.PreparedRelease
	Path string `json:"path"`
}

// Prepare downloads, verifies, and caches one update without touching the installation.
func (e *Engine) Prepare(ctx context.Context, opts PrepareOptions) (*PreparedResult, error) {
	lock, err := e.acquireStateLock()
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.release() }()
	target, err := e.selectTarget(opts.TargetID)
	if err != nil {
		return nil, withCode(ErrorTargetMismatch, err)
	}
	if _, err := semver.Parse(opts.Version); err != nil {
		return nil, errorf(ErrorInstallFailed, "invalid version: %v", err)
	}
	if opts.Size < 0 {
		return nil, errorf(ErrorPackageSize, "package size must not be negative")
	}
	channel := opts.Channel
	if channel == "" {
		channel = e.Manifest.DefaultChannel()
	}
	if _, ok := e.Manifest.Channel(channel); !ok {
		return nil, errorf(ErrorTargetMismatch, "unknown channel %q", channel)
	}
	if !targetSupportsChannel(target, channel) {
		return nil, errorf(ErrorTargetMismatch, "target %s does not participate in channel %s", target.ID, channel)
	}
	if target.Package.Format == "msi" {
		msiPath, err := e.ensureCachedMSIWithProgress(ctx, target, opts.Version, opts.Archive, opts.SHA256, opts.Size, opts.Progress)
		if err != nil {
			return nil, err
		}
		if err := e.verifySignature(ctx, target, msiPath); err != nil {
			return nil, err
		}
	} else {
		payloadDir, err := e.ensureCachedPayloadWithProgress(ctx, target, opts.Version, opts.Archive, opts.SHA256, opts.Size, opts.Progress)
		if err != nil {
			return nil, err
		}
		if err := e.verifyCachedPayloadSignature(ctx, target, payloadDir); err != nil {
			return nil, err
		}
	}
	prepared := protocol.PreparedRelease{
		SchemaVersion: protocol.SchemaVersion,
		Kind:          protocol.PreparedReleaseKind,
		ProductID:     e.Manifest.Product.ID,
		TargetID:      target.ID,
		Version:       opts.Version,
		Channel:       channel,
		ArchiveSHA256: opts.SHA256,
		ArchiveSize:   opts.Size,
		PreparedAt:    nowString(),
	}
	if err := prepared.Validate(); err != nil {
		return nil, err
	}
	path := e.preparedPath(target.ID, opts.Version)
	data, err := json.MarshalIndent(prepared, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode prepared release: %w", err)
	}
	data = append(data, '\n')
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return nil, fmt.Errorf("write prepared release: %w", err)
	}
	return &PreparedResult{PreparedRelease: prepared, Path: path}, nil
}

func (e *Engine) preparedPath(targetID, version string) string {
	return filepath.Join(e.StateRoot, "prepared", version, targetID+".json")
}

// ReadPreparedRelease strictly decodes a prepared release document.
func ReadPreparedRelease(path string) (*protocol.PreparedRelease, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read prepared release %s: %w", path, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var prepared protocol.PreparedRelease
	if err := decoder.Decode(&prepared); err != nil {
		return nil, fmt.Errorf("decode prepared release %s: %w", path, err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			err = fmt.Errorf("multiple JSON documents")
		}
		return nil, fmt.Errorf("decode prepared release %s: %w", path, err)
	}
	if prepared.Kind != protocol.PreparedReleaseKind {
		return nil, fmt.Errorf("%s is not a prepared release", path)
	}
	if err := prepared.Validate(); err != nil {
		return nil, fmt.Errorf("prepared release %s: %w", path, err)
	}
	return &prepared, nil
}

// LoadPreparedRelease reads metadata and checks it against this manifest.
func (e *Engine) LoadPreparedRelease(path string) (*protocol.PreparedRelease, error) {
	prepared, err := ReadPreparedRelease(path)
	if err != nil {
		return nil, err
	}
	if prepared.ProductID != e.Manifest.Product.ID {
		return nil, errorf(ErrorTargetMismatch, "prepared product %q does not match manifest %q", prepared.ProductID, e.Manifest.Product.ID)
	}
	target, ok := e.Manifest.Target(prepared.TargetID)
	if !ok {
		return nil, errorf(ErrorTargetMismatch, "prepared target %q is not in manifest %s", prepared.TargetID, e.Manifest.Product.ID)
	}
	if _, ok := e.Manifest.Channel(prepared.Channel); !ok {
		return nil, errorf(ErrorTargetMismatch, "prepared channel %q is not in manifest %s", prepared.Channel, e.Manifest.Product.ID)
	}
	if !targetSupportsChannel(target, prepared.Channel) {
		return nil, errorf(ErrorTargetMismatch, "prepared target %s does not participate in channel %s", target.ID, prepared.Channel)
	}
	return prepared, nil
}

// ApplyPrepared upgrades from the verified cache named by a prepared release document.
func (e *Engine) ApplyPrepared(ctx context.Context, path string, progress ProgressFunc) (*State, error) {
	prepared, err := e.LoadPreparedRelease(path)
	if err != nil {
		return nil, err
	}
	return e.Update(ctx, UpdateOptions{Prepared: prepared, Progress: progress})
}

func targetSupportsChannel(target *manifest.Target, channel string) bool {
	for _, candidate := range target.Channels {
		if candidate == channel {
			return true
		}
	}
	return false
}

func (e *Engine) cacheRecordFor(target *manifest.Target, version, sha string) (cacheRecord, error) {
	artifactName, err := manifest.RenderTemplate(target.Package.Artifact, manifest.TemplateVars(e.Manifest, target, version))
	if err != nil {
		return cacheRecord{}, fmt.Errorf("render package name: %w", err)
	}
	return cacheRecord{
		Version:       version,
		TargetID:      target.ID,
		ArchiveSHA256: sha,
		PackageName:   artifactName,
		Format:        target.Package.Format,
	}, nil
}

// ValidateExternalPath rejects result files that would be replaced with the installation.
func (e *Engine) ValidateExternalPath(path, targetID string) error {
	if path == "" || strings.TrimSpace(path) == "" {
		return fmt.Errorf("result file path is empty")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve result file path: %w", err)
	}
	target, err := e.selectTarget(targetID)
	if err != nil {
		return err
	}
	installRoot, _, err := e.resolveTargetPaths(target)
	if err != nil {
		return err
	}
	if pathsOverlap(absolute, installRoot) {
		return fmt.Errorf("result file %s must be outside install root %s", absolute, installRoot)
	}
	return nil
}
