package install

import (
	"errors"
	"fmt"

	"github.com/HouByte/installer/internal/semver"
)

// RunningVersion is the version supplied by the product or read from installer state.
type RunningVersion struct {
	Version string
	Managed bool
}

// UpdateDecision is the result of comparing a published version with the running version.
type UpdateDecision struct {
	Available      bool
	CurrentVersion string
}

// ResolveRunningVersion reconciles the running version supplied by a product with installer state.
// A nil provided version means the caller did not pass --current-version.
func (e *Engine) ResolveRunningVersion(provided *string) (RunningVersion, error) {
	if provided != nil {
		if _, err := semver.Parse(*provided); err != nil {
			return RunningVersion{}, errorf(ErrorInvalidCurrentVersion, "invalid current version: %v", err)
		}
	}
	state, err := e.Status()
	if err == nil {
		if provided != nil && *provided != state.Current.Version {
			return RunningVersion{}, errorf(
				ErrorInstalledVersionMismatch,
				"installed version %s does not match current version %s",
				state.Current.Version,
				*provided,
			)
		}
		return RunningVersion{Version: state.Current.Version, Managed: true}, nil
	}
	if !errors.Is(err, ErrNotInstalled) {
		return RunningVersion{}, err
	}
	if provided == nil {
		return RunningVersion{}, errorf(
			ErrorCurrentVersionRequired,
			"current version is required without installer state; provide --current-version with --latest",
		)
	}
	return RunningVersion{Version: *provided}, nil
}

// DecideUpdate compares the published version with the resolved running version.
func (e *Engine) DecideUpdate(current RunningVersion, availableVersion string) (UpdateDecision, error) {
	relation, err := compareReleaseVersions(availableVersion, current.Version)
	if err != nil {
		return UpdateDecision{}, err
	}
	decision := UpdateDecision{CurrentVersion: current.Version}
	if relation <= 0 {
		return decision, nil
	}
	if !current.Managed {
		return UpdateDecision{}, errorf(
			ErrorUnmanagedInstallation,
			"current version %s is not managed by the installer; cannot update to %s without installer state",
			current.Version,
			availableVersion,
		)
	}
	decision.Available = true
	return decision, nil
}

// NewerRelease reports whether available has higher SemVer precedence than current.
func NewerRelease(available, current string) (bool, error) {
	relation, err := compareReleaseVersions(available, current)
	return relation > 0, err
}

func compareReleaseVersions(available, current string) (int, error) {
	availableVersion, err := semver.Parse(available)
	if err != nil {
		return 0, fmt.Errorf("available version: %w", err)
	}
	currentVersion, err := semver.Parse(current)
	if err != nil {
		return 0, fmt.Errorf("current version: %w", err)
	}
	return semver.Compare(availableVersion, currentVersion), nil
}
