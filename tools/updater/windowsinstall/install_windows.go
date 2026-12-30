package windowsinstall

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// Detect never infers portable from the absence of a registry key. This
// discovery step is not a grant to install; Install requires trusted hashes.
func Detect(root, version string) (string, error) {
	if _, ok := versionNumber(version); !ok {
		return "", errLayout
	}
	for _, scope := range []string{"inno-user", "inno-machine", "portable"} {
		if registration(root, version, scope) != nil {
			continue
		}
		machine := scope == "inno-machine"
		h, err := protectDir(root, machine)
		if err != nil {
			return "", errLayout
		}
		defer h.Close()
		f, err := managedOpen(machine, false)(filepath.Join(root, marker), false)
		if err != nil {
			return "", errLayout
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, maxManifest+1))
		if err != nil {
			return "", errLayout
		}
		if _, err = parseManifest(data, version, Request{Scope: scope}.distribution(), hashBytes(data)); err != nil {
			return "", errLayout
		}
		return scope, nil
	}
	return "", errLayout
}

func (r Request) checkAsset(f *os.File) error {
	info, err := f.Stat()
	if err != nil || info.Size() != r.Length {
		return errPackage
	}
	sum, err := digest(io.NewSectionReader(f, 0, r.Length), io.Discard, r.Length)
	if err != nil || sum != r.SHA256 {
		return errPackage
	}
	if r.Scope != "portable" {
		return verifyPublisher(f, r.PublisherSHA256)
	}
	return nil
}

func (r Request) prepare(asset *os.File, old inventory) error {
	if r.Scope == "portable" {
		index, n, err := checkArchive(asset, r.Length)
		if err != nil {
			return err
		}
		if !freeSpace(r.WorkDir, n) || os.Mkdir(r.stage(), 0700) != nil {
			return errLayout
		}
		dir, err := protectDir(r.stage(), false)
		if err != nil {
			return errLayout
		}
		err = extract(r.stage(), index, r.Version, r.ManifestSHA256)
		dir.Close()
		if err != nil {
			return err
		}
		staged, err := r.readTree(r.stage(), true, false, nil)
		if err != nil || !r.canSwitch(false) {
			return errLayout
		}
		for name := range staged.files {
			if len(filepath.Join(r.Root, name)) >= 260 {
				return errLayout
			}
		}
		for name := range old.files {
			if len(filepath.Join(r.backup(), name)) >= 260 {
				return errLayout
			}
		}
		return nil
	}
	// Setup's compressed length isn't an upper bound on the installed size.
	if !freeSpace(r.WorkDir, old.bytes) || !freeSpace(r.Root, maxTree+old.bytes) || os.Mkdir(r.backup(), 0700) != nil {
		return errLayout
	}
	dir, err := protectDir(r.backup(), false)
	if err != nil {
		return errLayout
	}
	defer dir.Close()
	dst, err := os.OpenRoot(r.backup())
	if err != nil {
		return errLayout
	}
	defer dst.Close()
	got, err := r.readTree(r.Root, false, false, dst)
	if err != nil || !maps.Equal(old.files, got.files) {
		return errLayout
	}
	copied, err := inspect(r.backup(), r.Current, "inno", r.CurrentManifestSHA256, managedOpen(false, false), nil)
	if err != nil || !maps.Equal(old.files, copied.files) {
		return errLayout
	}
	return nil
}

// Install is run from the detached, unelevated helper, never inside the old
// desktop. A nil result only means files and registration match; the caller
// owns the one allowed restart and must still verify local startup health.
func Install(ctx context.Context, r Request) error {
	return install(ctx, r, false)
}

// Apply owns the single, unelevated launch. Do not combine it with Install
// or a second restart in the caller. A relaunched process is NOT a health
// acknowledgement; the coordinator must still validate a startup receipt.
func Apply(ctx context.Context, r Request) (state string, err error) {
	if !validTransaction(r.Transaction) {
		return "manual_required", errLayout
	}
	return applyOutcome(install(ctx, r, true))
}

func install(ctx context.Context, r Request, restart bool) error {
	if err := r.validate(); err != nil {
		return err
	}
	if r.Ready == nil || r.Committed == nil || !oneSession() || ctx.Err() != nil {
		return errBusy
	}
	gate, err := takeGate()
	if err != nil {
		return err
	}
	release := func() error {
		if gate == 0 {
			return nil
		}
		err := windows.CloseHandle(gate)
		gate = 0
		return err
	}
	defer release()
	unlock, err := r.lockDirs()
	if err != nil {
		return err
	}
	defer unlock()
	if !absent(r.journal()) || !absent(r.stage()) || !absent(r.backup()) || registration(r.Root, r.Current, r.Scope) != nil ||
		!strings.EqualFold(filepath.Dir(r.Asset), r.WorkDir) || !localPath(r.Asset) || r.Scope != "portable" && !strings.EqualFold(filepath.Ext(r.Asset), ".exe") {
		return errLayout
	}
	old, err := r.readTree(r.Root, false, false, nil)
	if err != nil || !r.verifyHelper(old) {
		return errLayout
	}
	// Keep a non-writable, non-deletable package handle open through Setup.
	asset, err := managedOpen(false, false)(r.Asset, false)
	if err != nil {
		return errLayout
	}
	defer asset.Close()
	if err = r.checkAsset(asset); err != nil {
		return err
	}
	if err = r.prepare(asset, old); err != nil {
		if errors.Is(err, errPackage) {
			return errPackage
		}
		return errLayout
	}
	if ctx.Err() != nil || r.record("prepared") != nil {
		return errBusy
	}
	if err = waitDesktop(ctx, r.Root, r.PID, r.Created, r.Ready); err != nil {
		return err
	}
	if r.checkAsset(asset) != nil {
		return errPackage
	}
	if r.Scope == "portable" {
		if !r.canSwitch(true) {
			return errLayout
		}
		sw := r.portableSwitch()
		sw.record = func(phase string) error {
			if phase == "switching" && !r.approved(ctx) {
				return errBusy
			}
			return r.record(phase)
		}
		err = sw.install()
	} else {
		err = r.runSetup(ctx, old)
	}
	if !restart {
		return err
	}
	// Only a completely verified tree may restart. Cancellation and an
	// atomic restore use the old tree; an uncertain installation stays down.
	next, ok := launchTarget(err)
	if !ok {
		return err
	}
	if r.relaunch(release, next) != nil {
		return ErrRepair
	}
	return err
}

func (r Request) approved(ctx context.Context) bool {
	return ctx.Err() == nil && r.Committed() == nil && ctx.Err() == nil && oneSession() && instanceGone()
}

func (r Request) runSetup(ctx context.Context, old inventory) error {
	args, err := r.installerArgs()
	if err != nil {
		return err
	}
	before, err := r.readTree(r.Root, false, true, nil)
	if err != nil || !maps.Equal(old.files, before.files) || !idleFiles(r.Root, before) || registration(r.Root, r.Current, r.Scope) != nil {
		return errBusy
	}
	snapshot, err := inspect(r.backup(), r.Current, "inno", r.CurrentManifestSHA256, managedOpen(false, false), nil)
	if err != nil || !maps.Equal(old.files, snapshot.files) || !freeSpace(r.Root, maxTree) {
		return errLayout
	}
	if !r.approved(ctx) {
		return errBusy
	}
	if r.record("installing") != nil {
		return errLayout
	}
	// Cancellation must not interrupt a partially committed installer.
	cmd := exec.Command(r.Asset, args...)
	cmd.Dir = r.WorkDir
	exit := -1
	err = cmd.Run()
	if cmd.ProcessState != nil {
		exit = cmd.ProcessState.ExitCode()
	} else if errors.Is(err, windows.ERROR_CANCELLED) {
		exit = 1223
	}
	same, next := false, false
	if exit != 3010 {
		if got, readErr := r.readTree(r.Root, true, true, nil); readErr == nil && registration(r.Root, r.Version, r.Scope) == nil && idleFiles(r.Root, got) {
			next = true
		}
		if got, readErr := r.readTree(r.Root, false, true, nil); readErr == nil && registration(r.Root, r.Current, r.Scope) == nil && maps.Equal(old.files, got.files) && idleFiles(r.Root, got) {
			same = true
		}
	}
	status := setupOutcome(exit, same, next)
	phase := "switched"
	if status != nil {
		phase = status.Error()
	}
	if r.record(phase) != nil && status != ErrRestart {
		return ErrRepair
	}
	return status
}
