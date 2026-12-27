package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/HouByte/installer/internal/install"
	"github.com/HouByte/installer/internal/protocol"
	"github.com/HouByte/installer/internal/semver"
	"github.com/HouByte/installer/internal/updater"
)

var (
	relaunchApplication = updater.Relaunch
	newUpdateEngine     = install.NewEngine
)

type updateArguments struct {
	manifestPath string
	stateDir     string
	target       string
	version      string
	archivePath  string
	sha256       string
	releasePath  string
	latest       bool
	channel      string
	prepare      bool
	events       string
	waitPID      int
	waitTimeout  time.Duration
	relaunch     string
	resultFile   string
}

type eventStream struct {
	enabled    bool
	bestEffort bool
	writer     io.Writer
	err        error
	cancel     context.CancelFunc
}

func (s *eventStream) emit(event protocol.UpdateEvent) {
	if !s.enabled || s.err != nil {
		return
	}
	data, err := json.Marshal(event)
	if err == nil {
		data = append(data, '\n')
		for len(data) > 0 {
			var written int
			written, err = s.writer.Write(data)
			if err == nil && written == 0 {
				err = io.ErrShortWrite
			}
			if err != nil {
				break
			}
			data = data[written:]
		}
	}
	if err != nil {
		s.err = fmt.Errorf("write update event: %w", err)
		if s.cancel != nil && !s.bestEffort {
			s.cancel()
		}
	}
}

func (s *eventStream) progress(progress install.Progress) {
	s.emit(protocol.UpdateEvent{
		Event:      "update.progress",
		Phase:      progress.Phase,
		Downloaded: progress.Downloaded,
		Total:      progress.Total,
	})
}

func (s *eventStream) updateError(code string, err error) {
	s.emit(protocol.UpdateEvent{Event: "update.error", Code: code, Message: err.Error()})
}

func (s *eventStream) callback() install.ProgressFunc {
	if !s.enabled {
		return nil
	}
	return s.progress
}

func parseUpdateArguments(args []string) (updateArguments, error) {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	var cfg updateArguments
	fs.StringVar(&cfg.manifestPath, "manifest", "", "path to product.yaml")
	fs.StringVar(&cfg.stateDir, "state-dir", "", "override installer state directory")
	fs.StringVar(&cfg.target, "target", "", "target id")
	fs.StringVar(&cfg.version, "version", "", "version being installed")
	fs.StringVar(&cfg.archivePath, "archive", "", "local archive path or https URL")
	fs.StringVar(&cfg.sha256, "sha256", "", "expected archive sha256")
	fs.StringVar(&cfg.releasePath, "release", "", "RELEASE.json or prepared update metadata")
	fs.BoolVar(&cfg.latest, "latest", false, "resolve the latest release from manifest release_source")
	fs.StringVar(&cfg.channel, "channel", "", "update channel for --latest")
	fs.BoolVar(&cfg.prepare, "prepare", false, "predownload and verify without replacing the installation")
	fs.StringVar(&cfg.events, "events", "", "event output format (ndjson)")
	fs.IntVar(&cfg.waitPID, "wait-pid", 0, "wait for this application pid before replacing files")
	fs.DurationVar(&cfg.waitTimeout, "wait-timeout", 30*time.Second, "maximum time to wait for --wait-pid")
	fs.StringVar(&cfg.relaunch, "relaunch", "", "absolute application path to start after helper success or post-exit failure")
	fs.StringVar(&cfg.resultFile, "result-file", "", "update result path (defaults to STATE_ROOT/update-result.json with --wait-pid)")
	if err := parse(fs, args); err != nil {
		return updateArguments{}, err
	}
	if cfg.events != "" && cfg.events != "ndjson" {
		return updateArguments{}, usageError{message: "--events must be ndjson"}
	}
	if cfg.waitPID < 0 {
		return updateArguments{}, usageError{message: "--wait-pid must be positive"}
	}
	if cfg.waitPID > 0 && cfg.waitTimeout <= 0 {
		return updateArguments{}, usageError{message: "--wait-timeout must be positive"}
	}
	if cfg.relaunch != "" && cfg.waitPID == 0 {
		return updateArguments{}, usageError{message: "--relaunch requires --wait-pid"}
	}
	if cfg.resultFile != "" && cfg.waitPID == 0 {
		return updateArguments{}, usageError{message: "--result-file requires --wait-pid"}
	}
	return cfg, nil
}

func runUpdate(args []string, stdout, stderr io.Writer) error {
	cfg, err := parseUpdateArguments(args)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := &eventStream{enabled: cfg.events == "ndjson", writer: stdout, cancel: cancel}
	fail := func(err error) error {
		if err != nil {
			events.updateError(install.ErrorCode(err), err)
		}
		if events.err != nil && !events.bestEffort {
			return events.err
		}
		return err
	}
	m, err := loadManifest(cfg.manifestPath)
	if err != nil {
		return fail(err)
	}
	engine, err := newUpdateEngine(m, install.EngineOptions{StateRoot: cfg.stateDir, Stderr: stderr})
	if err != nil {
		return fail(err)
	}
	if cfg.waitPID > 0 {
		return runHelperUpdate(ctx, engine, cfg, events, fail)
	}
	resolved, prepared, err := resolveUpdateInputs(engine, cfg)
	if err != nil {
		return fail(err)
	}
	if cfg.prepare {
		if prepared != nil {
			return fail(usageError{message: "--prepare requires --latest, RELEASE.json, or explicit version/archive/sha256"})
		}
		channel := resolved.channel
		if channel == "" {
			channel = m.DefaultChannel()
		}
		if cfg.latest {
			if state, statusErr := engine.Status(); statusErr == nil {
				newer, compareErr := newerRelease(resolved.version, state.Current.Version)
				if compareErr == nil && !newer {
					result := struct {
						Available      bool   `json:"available"`
						Version        string `json:"version"`
						CurrentVersion string `json:"current_version"`
						Channel        string `json:"channel"`
					}{
						Available:      false,
						Version:        resolved.version,
						CurrentVersion: state.Current.Version,
						Channel:        channel,
					}
					if events.enabled {
						events.emit(protocol.UpdateEvent{Event: "update.not_available", Version: resolved.version, CurrentVersion: state.Current.Version, Channel: channel})
						if events.err != nil {
							return events.err
						}
						return nil
					}
					return printJSON(stdout, result)
				}
			} else if !errors.Is(statusErr, install.ErrNotInstalled) {
				return fail(statusErr)
			}
		}
		events.emit(protocol.UpdateEvent{Event: "update.available", Version: resolved.version, Channel: channel})
		result, err := engine.Prepare(ctx, install.PrepareOptions{
			TargetID: resolved.targetID,
			Version:  resolved.version,
			Archive:  resolved.archive,
			SHA256:   resolved.sha256,
			Size:     resolved.size,
			Channel:  channel,
			Progress: events.callback(),
		})
		if err != nil {
			return fail(err)
		}
		if events.enabled {
			events.emit(protocol.UpdateEvent{Event: "update.ready", Version: result.Version, Release: result.Path, SHA256: result.ArchiveSHA256})
			if events.err != nil {
				return events.err
			}
			return nil
		}
		return printJSON(stdout, result)
	}
	if events.enabled {
		channel := resolved.channel
		if channel == "" && prepared != nil {
			channel = prepared.Channel
		}
		events.emit(protocol.UpdateEvent{Event: "update.available", Version: resolved.version, Channel: channel})
	}
	var state *install.State
	if prepared != nil {
		state, err = engine.Update(ctx, install.UpdateOptions{Prepared: prepared, Progress: events.callback()})
	} else {
		state, err = engine.Update(ctx, install.UpdateOptions{
			TargetID:    resolved.targetID,
			Version:     resolved.version,
			Archive:     resolved.archive,
			SHA256:      resolved.sha256,
			ArchiveSize: resolved.size,
			Progress:    events.callback(),
		})
	}
	if err != nil {
		return fail(err)
	}
	if events.enabled {
		events.emit(protocol.UpdateEvent{Event: "update.complete", Version: state.Current.Version})
		if events.err != nil {
			return events.err
		}
		return nil
	}
	return printJSON(stdout, state)
}

func resolveUpdateInputs(engine *install.Engine, cfg updateArguments) (resolvedUpdate, *protocol.PreparedRelease, error) {
	if cfg.releasePath != "" && releaseKind(cfg.releasePath) == protocol.PreparedReleaseKind {
		prepared, err := engine.LoadPreparedRelease(cfg.releasePath)
		if err != nil {
			return resolvedUpdate{}, nil, err
		}
		if cfg.target != "" && cfg.target != prepared.TargetID {
			return resolvedUpdate{}, nil, fmt.Errorf("--target %q does not match prepared target %q", cfg.target, prepared.TargetID)
		}
		if cfg.version != "" && cfg.version != prepared.Version {
			return resolvedUpdate{}, nil, fmt.Errorf("--version %q does not match prepared version %q", cfg.version, prepared.Version)
		}
		if cfg.archivePath != "" {
			return resolvedUpdate{}, nil, fmt.Errorf("--archive cannot be combined with prepared release metadata")
		}
		if cfg.sha256 != "" && cfg.sha256 != prepared.ArchiveSHA256 {
			return resolvedUpdate{}, nil, fmt.Errorf("--sha256 does not match prepared release")
		}
		if cfg.latest || cfg.channel != "" {
			return resolvedUpdate{}, nil, fmt.Errorf("--latest and --channel cannot be combined with prepared release metadata")
		}
		return resolvedUpdate{targetID: prepared.TargetID, version: prepared.Version, sha256: prepared.ArchiveSHA256, size: prepared.ArchiveSize, channel: prepared.Channel}, prepared, nil
	}
	var resolved resolvedUpdate
	var err error
	if cfg.latest {
		if cfg.releasePath != "" || cfg.version != "" || cfg.archivePath != "" || cfg.sha256 != "" {
			return resolvedUpdate{}, nil, usageError{message: "--latest cannot be combined with --release, --version, --archive, or --sha256"}
		}
		resolved, err = resolveLatestRelease(context.Background(), engine, engine.Manifest, cfg.target, cfg.channel, true)
	} else {
		if cfg.channel != "" {
			return resolvedUpdate{}, nil, usageError{message: "--channel requires --latest"}
		}
		if cfg.releasePath == "" && (cfg.version == "" || cfg.archivePath == "" || cfg.sha256 == "") {
			return resolvedUpdate{}, nil, usageError{message: "provide --release, --latest, or all of --version, --archive, and --sha256"}
		}
		var targetID, version, archivePath, sha string
		targetID, version, archivePath, sha, err = resolveInstallInputs(engine.Manifest, cfg.releasePath, cfg.target, cfg.version, cfg.archivePath, cfg.sha256)
		resolved = resolvedUpdate{targetID: targetID, version: version, archive: archivePath, sha256: sha}
		if archivePath != "" && !strings.Contains(archivePath, "://") {
			if info, statErr := os.Stat(archivePath); statErr == nil {
				resolved.size = info.Size()
			}
		}
	}
	return resolved, nil, err
}

func releaseKind(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var marker struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(data, &marker) != nil {
		return ""
	}
	return marker.Kind
}

func newerRelease(available, current string) (bool, error) {
	availableVersion, err := semver.Parse(available)
	if err != nil {
		return false, err
	}
	currentVersion, err := semver.Parse(current)
	if err != nil {
		return false, err
	}
	return semver.Compare(availableVersion, currentVersion) > 0, nil
}

func runHelperUpdate(ctx context.Context, engine *install.Engine, cfg updateArguments, events *eventStream, fail func(error) error) error {
	// The application may close the event pipe when it exits; replacement must continue.
	events.bestEffort = true
	var validationErr error
	if cfg.prepare {
		validationErr = usageError{message: "--prepare cannot be combined with helper mode"}
	} else if cfg.latest || cfg.version != "" || cfg.archivePath != "" || cfg.sha256 != "" {
		validationErr = usageError{message: "helper mode requires --release pointing to prepared update metadata"}
	}
	resultPath := cfg.resultFile
	if resultPath == "" {
		resultPath = filepath.Join(engine.StateRoot, "update-result.json")
	} else {
		absolute, absErr := filepath.Abs(resultPath)
		if absErr != nil {
			return fail(fmt.Errorf("resolve result file: %w", absErr))
		}
		resultPath = absolute
	}
	var prepared *protocol.PreparedRelease
	var preparedErr error
	if cfg.releasePath == "" {
		preparedErr = usageError{message: "helper mode requires prepared update metadata from --prepare"}
	} else {
		prepared, preparedErr = engine.LoadPreparedRelease(cfg.releasePath)
	}
	var state *install.State
	state, statusErr := engine.Status()
	previousVersion := ""
	targetID := ""
	if statusErr == nil {
		previousVersion = state.Current.Version
		targetID = state.TargetID
	}
	version := "unknown"
	if prepared != nil {
		targetID = prepared.TargetID
		version = prepared.Version
	}
	result := protocol.UpdateResult{
		SchemaVersion:   protocol.SchemaVersion,
		ProductID:       engine.Manifest.Product.ID,
		TargetID:        targetID,
		Version:         version,
		PreviousVersion: previousVersion,
	}
	relaunchAfterExit := false
	finishFailure := func(code string, cause error) error {
		result.Status = "failed"
		result.At = updater.ResultTime()
		result.Error = &protocol.UpdateResultError{Code: code, Message: cause.Error()}
		result.RelaunchError = nil
		var joined []error
		joined = append(joined, cause)
		if writeErr := updater.WriteResult(resultPath, result); writeErr != nil {
			joined = append(joined, fmt.Errorf("record update result: %w", writeErr))
		}
		events.updateError(code, cause)
		if relaunchAfterExit && cfg.relaunch != "" {
			if relaunchErr := relaunchApplication(cfg.relaunch); relaunchErr != nil {
				result.RelaunchError = &protocol.UpdateResultError{Code: "previous_relaunch_failed", Message: relaunchErr.Error()}
				if writeErr := updater.WriteResult(resultPath, result); writeErr != nil {
					joined = append(joined, fmt.Errorf("record relaunch failure: %w", writeErr))
				}
				events.updateError("previous_relaunch_failed", relaunchErr)
				joined = append(joined, fmt.Errorf("relaunch previous version: %w", relaunchErr))
			}
		}
		return errors.Join(joined...)
	}
	validateResultPath := func() error {
		validationTarget := result.TargetID
		if validationTarget == "" {
			validationTarget = cfg.target
		}
		if err := engine.ValidateExternalPath(resultPath, validationTarget); err != nil {
			events.updateError("invalid_result_path", err)
			return err
		}
		return nil
	}
	if err := validateResultPath(); err != nil {
		return err
	}
	if validationErr != nil {
		return finishFailure("invalid_arguments", validationErr)
	}
	if preparedErr != nil {
		code := install.ErrorCode(preparedErr)
		if code == install.ErrorInstallFailed {
			code = "prepared_invalid"
		}
		return finishFailure(code, preparedErr)
	}
	if statusErr != nil && !errors.Is(statusErr, install.ErrNotInstalled) {
		return finishFailure("state_invalid", statusErr)
	}
	if cfg.relaunch != "" {
		if err := updater.ValidateRelaunchPath(cfg.relaunch); err != nil {
			return finishFailure("invalid_relaunch", err)
		}
	}
	events.emit(protocol.UpdateEvent{Event: "update.progress", Phase: "waiting"})
	if err := updater.WaitForExit(ctx, cfg.waitPID, cfg.waitTimeout); err != nil {
		code := "process_wait_failed"
		if errors.Is(err, updater.ErrProcessTimeout) {
			code = "process_timeout"
		} else if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			code = "update_cancelled"
		}
		return finishFailure(code, err)
	}
	relaunchAfterExit = true
	state, err := engine.ApplyPrepared(ctx, cfg.releasePath, events.callback())
	if err != nil {
		return finishFailure(install.ErrorCode(err), err)
	}
	result.Status = "updated"
	result.At = updater.ResultTime()
	result.Error = nil
	result.RelaunchError = nil
	writeErr := updater.WriteResult(resultPath, result)
	if cfg.relaunch != "" {
		if err := relaunchApplication(cfg.relaunch); err != nil {
			result.Status = "relaunch_failed"
			result.At = updater.ResultTime()
			result.Error = &protocol.UpdateResultError{Code: "relaunch_failed", Message: err.Error()}
			if rewriteErr := updater.WriteResult(resultPath, result); rewriteErr != nil {
				events.updateError("relaunch_failed", err)
				return errors.Join(err, writeErr, fmt.Errorf("record relaunch result: %w", rewriteErr))
			}
			events.updateError("relaunch_failed", err)
			return errors.Join(err, writeErr)
		}
	}
	if writeErr != nil {
		events.updateError("result_write_failed", writeErr)
		return writeErr
	}
	events.emit(protocol.UpdateEvent{Event: "update.complete", Version: state.Current.Version})
	return nil
}
