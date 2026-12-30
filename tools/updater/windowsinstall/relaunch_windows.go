package windowsinstall

import (
	"os"
	"os/exec"
	"path/filepath"
)

// Parent and work directory handles remain pinned until Start returns. Open
// the new desktop first with deny-write and deny-delete sharing so inspect
// must hash that exact binary. Setup, the caller and recovery never also run it.
func (r Request) relaunch(release func() error) error {
	machine := r.Scope == "inno-machine"
	root, err := protectDir(r.Root, machine)
	if err != nil {
		return ErrRepair
	}
	defer root.Close()
	app := filepath.Join(r.Root, "Avora.exe")
	exe, err := managedOpen(machine, false)(app, false)
	if err != nil {
		return ErrRepair
	}
	defer exe.Close()
	if _, err = r.readTree(r.Root, true, false, nil); err != nil || registration(r.Root, r.Version, r.Scope) != nil || !oneSession() || !instanceGone() {
		return ErrRepair
	}
	// No shell, elevation, package-provided arguments or context cancellation
	// after commit. This public ID correlates startup, never authorizes it.
	cmd := exec.Command(app)
	cmd.Dir = r.Root
	cmd.Env = append(os.Environ(), "AVORA_UPDATE_TRANSACTION="+r.Transaction)
	return launchOnce(r.record, release, func() error {
		// The runner checks the update gate after acquiring its local mutex.
		// Another login/start racing the release must not cause a retry.
		if !instanceGone() {
			return ErrRepair
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		_ = cmd.Process.Release()
		return nil
	})
}
