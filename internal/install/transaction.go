package install

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/HouByte/installer/internal/archive"
	"github.com/HouByte/installer/internal/manifest"
)

func (e *Engine) replacePayload(target *manifest.Target, installRoot, payloadDir string, nextState State) (*State, error) {
	parent := filepath.Dir(installRoot)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return nil, fmt.Errorf("create install parent %s: %w", parent, err)
	}
	if err := ensureNotSymlink(installRoot); err != nil {
		return nil, err
	}
	txID := newTransactionID()
	base := filepath.Base(installRoot)
	staging := filepath.Join(parent, "."+base+".installer-new-"+txID)
	backup := filepath.Join(parent, "."+base+".installer-old-"+txID)
	if err := validateTransactionPaths(installRoot, staging, backup, e.StateRoot); err != nil {
		return nil, err
	}
	if err := archive.CopyTree(payloadDir, staging); err != nil {
		return nil, fmt.Errorf("stage payload: %w", err)
	}
	defer os.RemoveAll(staging)
	entry := filepath.Join(staging, filepath.FromSlash(target.Install.Entry))
	if info, err := os.Lstat(entry); err != nil {
		return nil, fmt.Errorf("staged payload is missing install entry %q: %w", target.Install.Entry, err)
	} else if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("staged install entry %q is a symlink", target.Install.Entry)
	}
	_, statErr := os.Lstat(installRoot)
	hadPrevious := statErr == nil
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return nil, fmt.Errorf("inspect install root: %w", statErr)
	}
	nextState.SchemaVersion = stateSchemaVersion
	nextState.ProductID = e.Manifest.Product.ID
	nextState.TargetID = target.ID
	nextState.OS = target.OS
	nextState.Arch = target.Arch
	nextState.LastTransaction = txID
	nextState.UpdatedAt = nowString()
	journal := Journal{
		SchemaVersion:  stateSchemaVersion,
		Kind:           "replace",
		ID:             txID,
		ProductID:      e.Manifest.Product.ID,
		TargetID:       target.ID,
		InstallRoot:    installRoot,
		StagingPath:    staging,
		BackupPath:     backup,
		Phase:          "prepared",
		HadPrevious:    hadPrevious,
		CommittedState: nextState,
	}
	if err := e.secureStateRoots(); err != nil {
		return nil, err
	}
	if err := writeJournal(e.StateRoot, journal); err != nil {
		return nil, err
	}
	fail := func(cause error) (*State, error) {
		recoverErr := e.recoverJournal()
		if recoverErr != nil {
			return nil, fmt.Errorf("%w; recovery also failed: %v", cause, recoverErr)
		}
		return nil, cause
	}
	if hadPrevious {
		if err := os.Rename(installRoot, backup); err != nil {
			return fail(fmt.Errorf("move previous installation aside: %w", err))
		}
		journal.Phase = "old-moved"
		if err := writeJournal(e.StateRoot, journal); err != nil {
			return fail(err)
		}
	}
	if err := os.Rename(staging, installRoot); err != nil {
		return fail(fmt.Errorf("activate staged installation: %w", err))
	}
	journal.Phase = "new-moved"
	if err := writeJournal(e.StateRoot, journal); err != nil {
		return fail(err)
	}
	if err := writeState(e.StateRoot, nextState); err != nil {
		return fail(fmt.Errorf("commit installation state: %w", err))
	}
	if err := os.RemoveAll(backup); err != nil {
		// Windows can keep an executable in the renamed backup alive after the new
		// tree is committed. The journal lets a later operation retry cleanup.
		fmt.Fprintf(e.Stderr, "warning: installation committed; previous directory cleanup is pending: %v\n", err)
		return &nextState, nil
	}
	if err := removeJournal(e.StateRoot); err != nil {
		fmt.Fprintf(e.Stderr, "warning: installation committed; journal cleanup is pending: %v\n", err)
		return &nextState, nil
	}
	return &nextState, nil
}

func (e *Engine) recoverJournal() error {
	journal, err := readJournal(e.StateRoot)
	if err != nil {
		return err
	}
	if journal == nil {
		return nil
	}
	switch journal.Kind {
	case "replace":
		return e.recoverReplace(journal)
	case "uninstall":
		return e.recoverUninstall(journal)
	default:
		return fmt.Errorf("unknown journal kind %q", journal.Kind)
	}
}

func (e *Engine) recoverReplace(journal *Journal) error {
	if journal.ProductID != e.Manifest.Product.ID {
		return fmt.Errorf("journal product %q does not match manifest %q", journal.ProductID, e.Manifest.Product.ID)
	}
	target, ok := e.Manifest.Target(journal.TargetID)
	if !ok {
		return fmt.Errorf("journal references unknown target %q", journal.TargetID)
	}
	installRoot, _, err := e.resolveTargetPaths(target)
	if err != nil {
		return err
	}
	if !samePath(installRoot, journal.InstallRoot) {
		return fmt.Errorf("journal install root %s does not match manifest path %s", journal.InstallRoot, installRoot)
	}
	if err := validateTransactionPaths(journal.InstallRoot, journal.StagingPath, journal.BackupPath, e.StateRoot); err != nil {
		return fmt.Errorf("validate journal paths: %w", err)
	}
	state, stateErr := readState(e.StateRoot)
	if stateErr != nil && !errors.Is(stateErr, ErrNotInstalled) {
		return stateErr
	}
	committed := stateErr == nil &&
		state.LastTransaction == journal.ID &&
		state.Current.Version == journal.CommittedState.Current.Version &&
		state.Current.ArchiveSHA256 == journal.CommittedState.Current.ArchiveSHA256
	if committed {
		if _, err := os.Lstat(installRoot); err != nil {
			return fmt.Errorf("state is committed but install root %s is missing: %w", installRoot, err)
		}
		if err := os.RemoveAll(journal.StagingPath); err != nil {
			return fmt.Errorf("clean committed staging path: %w", err)
		}
		if err := os.RemoveAll(journal.BackupPath); err != nil {
			return fmt.Errorf("clean committed backup path: %w", err)
		}
		return removeJournal(e.StateRoot)
	}
	backupExists := pathExists(journal.BackupPath)
	if backupExists {
		if err := os.RemoveAll(installRoot); err != nil {
			return fmt.Errorf("remove uncommitted new install: %w", err)
		}
		if err := os.Rename(journal.BackupPath, installRoot); err != nil {
			return fmt.Errorf("restore previous installation: %w", err)
		}
	} else if journal.HadPrevious && !pathExists(installRoot) {
		return fmt.Errorf("previous installation backup %s is missing", journal.BackupPath)
	} else if !journal.HadPrevious && journal.Phase == "new-moved" {
		if err := os.RemoveAll(installRoot); err != nil {
			return fmt.Errorf("remove uncommitted fresh install: %w", err)
		}
	}
	if err := os.RemoveAll(journal.StagingPath); err != nil {
		return fmt.Errorf("clean uncommitted staging path: %w", err)
	}
	if err := os.RemoveAll(journal.BackupPath); err != nil {
		return fmt.Errorf("clean uncommitted backup path: %w", err)
	}
	return removeJournal(e.StateRoot)
}

func pathExists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Lstat(path)
	return err == nil
}
