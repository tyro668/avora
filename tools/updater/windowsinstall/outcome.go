package windowsinstall

import (
	"encoding/hex"
	"errors"
	"strings"
)

func validTransaction(id string) bool {
	if len(id) != 32 || strings.ToLower(id) != id {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

// Preserve the distinction between an expected platform outcome, a
// successful process start, and an indeterminate failure. Never emit updated.
func applyOutcome(err error) (string, error) {
	switch {
	case err == nil:
		return "relaunched", nil
	case errors.Is(err, ErrRestart):
		return "pending_restart", nil
	case errors.Is(err, ErrCanceled):
		return "cancelled", nil
	case errors.Is(err, ErrRecovered):
		return "recovered", nil
	case errors.Is(err, errBusy):
		return "handoff_busy", errBusy
	case errors.Is(err, errLayout):
		return "manual_required", errLayout
	case errors.Is(err, errPackage):
		return "asset_mismatch", errPackage
	default:
		return "repair_required", ErrRepair
	}
}

// From this point no error path may retry creation. The durable intent is
// recorded while the gate is held and the verified executable is pinned.
func launchOnce(record func(string) error, release, start func() error) error {
	if record("launching") != nil || release() != nil || start() != nil {
		return ErrRepair
	}
	return nil
}

// A successful process launch must not erase the original platform outcome.
func launchTarget(outcome error) (next, ok bool) {
	switch outcome {
	case nil:
		return true, true
	case ErrCanceled, ErrRecovered:
		return false, true
	default:
		return false, false
	}
}
