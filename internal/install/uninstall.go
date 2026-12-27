package install

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Uninstall removes the installation and installer state while preserving data by default.
func (e *Engine) Uninstall(opts UninstallOptions) error {
	lock, err := e.acquireStateLock()
	if err != nil {
		return err
	}
	defer func() { _ = lock.release() }()
	if err := e.recoverJournal(); err != nil {
		return err
	}
	state, err := readState(e.StateRoot)
	if err != nil {
		return err
	}
	target, err := e.targetForState(state, opts.TargetID)
	if err != nil {
		return err
	}
	installRoot, dataDir, err := e.resolveTargetPaths(target)
	if err != nil {
		return err
	}
	if state.Current.Format == "msi" {
		return e.uninstallMSI(context.Background(), state, target, dataDir, opts.PurgeData)
	}
	if err := ensureNotSymlink(installRoot); err != nil {
		return err
	}
	if err := e.secureStateRoots(); err != nil {
		return err
	}
	txID := newTransactionID()
	base := filepath.Base(installRoot)
	trash := filepath.Join(filepath.Dir(installRoot), "."+base+".installer-trash-"+txID)
	journal := Journal{
		SchemaVersion: stateSchemaVersion,
		Kind:          "uninstall",
		ID:            txID,
		ProductID:     e.Manifest.Product.ID,
		TargetID:      target.ID,
		InstallRoot:   installRoot,
		TrashPath:     trash,
		Phase:         "prepared",
	}
	if err := writeJournal(e.StateRoot, journal); err != nil {
		return err
	}
	moved := false
	if pathExists(installRoot) {
		if err := os.Rename(installRoot, trash); err != nil {
			_ = e.recoverJournal()
			return fmt.Errorf("stage installation for uninstall: %w", err)
		}
		moved = true
		journal.Phase = "moved"
		if err := writeJournal(e.StateRoot, journal); err != nil {
			_ = e.recoverJournal()
			return err
		}
	}
	if err := os.Remove(statePath(e.StateRoot)); err != nil && !errors.Is(err, os.ErrNotExist) {
		_ = e.recoverJournal()
		return fmt.Errorf("commit uninstall: %w", err)
	}
	if moved {
		if err := os.RemoveAll(trash); err != nil {
			return fmt.Errorf("remove staged installation %s: %w", trash, err)
		}
	}
	if err := os.RemoveAll(e.StateRoot); err != nil {
		return fmt.Errorf("remove installer state %s: %w", e.StateRoot, err)
	}
	if opts.PurgeData {
		if err := ensureNotSymlink(dataDir); err != nil {
			return err
		}
		if err := os.RemoveAll(dataDir); err != nil {
			return fmt.Errorf("purge product data %s: %w", dataDir, err)
		}
	}
	return nil
}

func (e *Engine) recoverUninstall(journal *Journal) error {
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
	if err := validateTrashPath(installRoot, journal.TrashPath, e.StateRoot); err != nil {
		return err
	}
	_, stateErr := readState(e.StateRoot)
	if stateErr == nil {
		if pathExists(journal.TrashPath) {
			if !pathExists(installRoot) {
				if err := os.Rename(journal.TrashPath, installRoot); err != nil {
					return fmt.Errorf("restore installation after interrupted uninstall: %w", err)
				}
			} else if err := os.RemoveAll(journal.TrashPath); err != nil {
				return fmt.Errorf("clean interrupted uninstall staging: %w", err)
			}
		}
		return removeJournal(e.StateRoot)
	}
	if !errors.Is(stateErr, ErrNotInstalled) {
		return stateErr
	}
	if err := os.RemoveAll(journal.TrashPath); err != nil {
		return fmt.Errorf("clean committed uninstall staging: %w", err)
	}
	return os.RemoveAll(e.StateRoot)
}

func validateTrashPath(installRoot, trashPath, stateRoot string) error {
	if trashPath == "" {
		return fmt.Errorf("uninstall journal has no trash path")
	}
	if filepath.Dir(trashPath) != filepath.Dir(installRoot) {
		return fmt.Errorf("uninstall trash path must be beside install root")
	}
	prefix := "." + filepath.Base(installRoot) + ".installer-trash-"
	if len(filepath.Base(trashPath)) <= len(prefix) || filepath.Base(trashPath)[:len(prefix)] != prefix {
		return fmt.Errorf("unexpected uninstall trash path %s", trashPath)
	}
	if pathsOverlap(trashPath, stateRoot) || samePath(trashPath, installRoot) {
		return fmt.Errorf("uninstall trash path overlaps protected paths")
	}
	return nil
}
