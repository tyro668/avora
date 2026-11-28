package cliruntime

import (
	"fmt"

	"github.com/tyro668/avora/internal/backend"
)

func Validate(a *backend.Config, required bool, executable, label string, allowedCaps ...string) error {
	for _, cap := range a.Capabilities {
		if !backend.Has(allowedCaps, cap) {
			return fmt.Errorf("the %s adapter does not support capability %q", label, cap)
		}
	}
	if a.Executable == "" {
		a.Executable = executable
	}
	path, err := Resolve(a.Executable, label)
	if err != nil {
		if required {
			return err
		}
		return nil
	}
	a.Executable = path
	return nil
}
