// Package windowsinstall implements the Windows desktop handoff. Callers map
// its error codes to localized UI messages, never display OS errors verbatim.
package windowsinstall

import "errors"

var (
	errPackage = errors.New("asset_mismatch")
	errLayout  = errors.New("manual_required")
	errBusy    = errors.New("handoff_busy")
)
