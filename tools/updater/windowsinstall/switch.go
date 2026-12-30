package windowsinstall

import (
	"errors"
	"os"
)

// A directory rename is atomic; the pair is not. Record intent *before*
// moving the old tree, and use the actual on-disk layout as the authority
// if power is lost anywhere between the two renames or the final receipt.
type portableSwitch struct {
	root, staged, backup string
	move                 func(from, to string) error
	checkOld             func(dir string) error
	checkNew             func(dir string) error
	record               func(phase string) error
}

func absent(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, os.ErrNotExist)
}

func (s portableSwitch) install() error {
	if !absent(s.backup) || s.checkNew(s.staged) != nil || s.checkOld(s.root) != nil {
		return errLayout
	}
	if err := s.record("switching"); err != nil {
		return err
	}
	if err := s.move(s.root, s.backup); err != nil {
		return err
	}
	if s.record("old_saved") != nil || s.move(s.staged, s.root) != nil {
		return s.restoreGap()
	}
	if s.checkNew(s.root) != nil || s.record("switched") != nil {
		return ErrRepair
	}
	return nil
}

// This recovery is safe before *any* launch. Never remove a newly created
// root, follow a backup link or blindly re-apply a downloaded package.
func (s portableSwitch) restoreGap() error {
	if absent(s.root) && s.checkOld(s.backup) == nil && s.move(s.backup, s.root) == nil &&
		s.checkOld(s.root) == nil && s.record("restored") == nil {
		return ErrRecovered
	}
	return ErrRepair
}

// rollback is only called after the coordinator authorizes this specific
// pre-service, backwards-compatible rollback. Moving the failed build back to
// staging preserves both versions and ensures a second attempt cannot start.
func (s portableSwitch) rollback() error {
	if !absent(s.staged) || s.checkOld(s.backup) != nil || s.checkNew(s.root) != nil || s.record("restoring") != nil {
		return ErrRepair
	}
	if s.move(s.root, s.staged) != nil {
		return ErrRepair
	}
	return s.restoreGap()
}

func (s portableSwitch) reconcile(phase string) error {
	switch phase {
	case "switching", "old_saved", "restoring":
		if absent(s.root) {
			return s.restoreGap()
		}
		if phase != "restoring" && absent(s.staged) && s.checkOld(s.backup) == nil && s.checkNew(s.root) == nil && s.record("switched") == nil {
			return nil
		}
		if absent(s.backup) && s.checkOld(s.root) == nil && s.record("restored") == nil {
			return ErrRecovered
		}
	}
	return ErrRepair
}
