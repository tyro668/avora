package windowsinstall

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func (r Request) backup() string  { return filepath.Join(r.WorkDir, "previous") }
func (r Request) stage() string   { return filepath.Join(r.WorkDir, "stage") }
func (r Request) journal() string { return filepath.Join(r.WorkDir, "switch.json") }

type receipt struct{ Root, Scope, Current, Version, Before, After, Asset, Phase, Transaction string }

func (r Request) receipt(phase string) receipt {
	return receipt{r.Root, r.Scope, r.Current, r.Version, r.CurrentManifestSHA256, r.ManifestSHA256, r.SHA256, phase, r.Transaction}
}

func (r Request) record(phase string) error {
	b, err := json.Marshal(r.receipt(phase))
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(r.WorkDir, ".switch-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	src, err := windows.UTF16PtrFromString(f.Name())
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(r.journal())
	if err != nil {
		return err
	}
	return windows.MoveFileEx(src, dst, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

func (r Request) verifyHelper(old inventory) bool {
	name, err := os.Executable()
	if err != nil || !strings.EqualFold(filepath.Dir(name), r.WorkDir) {
		return false
	}
	f, err := managedOpen(false, false)(name, false)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false
	}
	sum, err := digest(f, io.Discard, info.Size())
	return err == nil && sum == old.files[updater]
}

func (r Request) lockDirs() (func(), error) {
	if !filepath.IsAbs(r.Root) || filepath.Clean(r.Root) != r.Root || len(r.Root) >= 260 ||
		!filepath.IsLocal(filepath.Base(r.Root)) || strings.TrimRight(r.Root, " .") != r.Root || strings.ContainsAny(r.Root[2:], ":\x00") ||
		strings.HasPrefix(strings.ToLower(r.WorkDir)+`\`, strings.ToLower(r.Root)+`\`) ||
		strings.HasPrefix(strings.ToLower(r.Root)+`\`, strings.ToLower(r.WorkDir)+`\`) ||
		r.Scope == "portable" && !strings.EqualFold(filepath.VolumeName(r.WorkDir), filepath.VolumeName(r.Root)) {
		return nil, errLayout
	}
	// Elevated Setup will independently enforce this same protected base.
	if r.Scope == "inno-machine" {
		pf, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
		if err != nil || !strings.EqualFold(filepath.Join(pf, "Avora"), r.Root) {
			return nil, errLayout
		}
	}
	parent, err := protectDir(filepath.Dir(r.Root), r.Scope == "inno-machine")
	if err != nil {
		return nil, errLayout
	}
	work, err := protectDir(r.WorkDir, false)
	if err != nil {
		parent.Close()
		return nil, errLayout
	}
	return func() { parent.Close(); work.Close() }, nil
}

func (r Request) readTree(root string, next, exclusive bool, backup *os.Root) (inventory, error) {
	v, pin := r.Current, r.CurrentManifestSHA256
	if next {
		v, pin = r.Version, r.ManifestSHA256
	}
	return inspect(root, v, r.distribution(), pin, managedOpen(r.Scope == "inno-machine", exclusive), backup)
}

func (r Request) portableSwitch() portableSwitch {
	return portableSwitch{root: r.Root, staged: r.stage(), backup: r.backup(), move: moveNew, record: r.record,
		checkOld: func(root string) error {
			inv, err := r.readTree(root, false, true, nil)
			if err != nil || !r.verifyHelper(inv) || !idleFiles(root, inv) || registration(r.Root, r.Current, r.Scope) != nil {
				return errLayout
			}
			return nil
		},
		checkNew: func(root string) error {
			inv, err := r.readTree(root, true, true, nil)
			if err != nil || !idleFiles(root, inv) {
				return errLayout
			}
			return nil
		},
	}
}

// Recover reconciles interrupted portable renames without replaying an
// installer. Nil means the new tree is present, NOT that startup was healthy.
// An interrupted in-place Setup needs repair rather than an automatic retry.
func Recover(r Request) error {
	return resume(r, nil)
}

// Rollback needs independent proof that the failed desktop stopped before
// serving, the data remains compatible, and this is the only authorized try.
// Neither a missing startup receipt nor the local journal can prove this.
func Rollback(r Request, authorize func() error) error {
	if authorize == nil {
		return ErrRepair
	}
	return resume(r, authorize)
}

func resume(r Request, authorize func() error) error {
	if r.validate() != nil || r.Scope != "portable" {
		return ErrRepair
	}
	gate, err := takeGate()
	if err != nil {
		return err
	}
	defer windows.CloseHandle(gate)
	unlock, err := r.lockDirs()
	if err != nil {
		return ErrRepair
	}
	defer unlock()
	f, err := managedOpen(false, false)(r.journal(), false)
	if err != nil {
		return ErrRepair
	}
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	f.Close()
	var log receipt
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &log) != nil || log != r.receipt(log.Phase) {
		return ErrRepair
	}
	if authorize != nil {
		if (log.Phase != "switched" && log.Phase != "launching") || authorize() != nil {
			return ErrRepair
		}
		return r.portableSwitch().rollback()
	}
	return r.portableSwitch().reconcile(log.Phase)
}
