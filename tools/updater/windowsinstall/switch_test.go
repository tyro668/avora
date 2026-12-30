package windowsinstall

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func testSwitch(t *testing.T) portableSwitch {
	t.Helper()
	d := t.TempDir()
	makeTree := func(dir, version string) string {
		p := filepath.Join(d, dir)
		if version != "" {
			if err := os.Mkdir(p, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(p, "Avora.exe"), []byte(version), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return p
	}
	check := func(version string) func(string) error {
		return func(dir string) error {
			b, err := os.ReadFile(filepath.Join(dir, "Avora.exe"))
			if err != nil || string(b) != version {
				return errLayout
			}
			return nil
		}
	}
	return portableSwitch{makeTree("installed", "A"), makeTree("staged", "B"), makeTree("backup", ""), os.Rename, check("A"), check("B"), func(string) error { return nil }}
}

func TestSwitch(t *testing.T) {
	for _, when := range []string{"success", "first", "second", "log0", "log1", "log2", "interference"} {
		t.Run(when, func(t *testing.T) {
			s := testSwitch(t)
			fail := errors.New("injected IO error")
			s.move = func(from, to string) error {
				if when == "first" && from == s.root || when == "second" && from == s.staged {
					return fail
				}
				if when == "interference" && from == s.staged {
					if err := os.WriteFile(to, []byte("user data"), 0600); err != nil {
						t.Fatal(err)
					}
					return fail
				}
				return os.Rename(from, to)
			}
			s.record = func(phase string) error {
				if when == "log0" && phase == "switching" || when == "log1" && phase == "old_saved" || when == "log2" && phase == "switched" {
					return fail
				}
				return nil
			}
			err := s.install()
			switch when {
			case "first", "log0":
				if err != fail || s.checkOld(s.root) != nil || !absent(s.backup) {
					t.Fatal(err)
				}
			case "second", "log1":
				if err != ErrRecovered || s.checkOld(s.root) != nil || !absent(s.backup) {
					t.Fatal(err)
				}
			case "success", "log2":
				if (when == "success" && err != nil || when == "log2" && err != ErrRepair) || s.checkOld(s.backup) != nil || s.checkNew(s.root) != nil {
					t.Fatal(err)
				}
			case "interference":
				b, _ := os.ReadFile(s.root)
				if err != ErrRepair || string(b) != "user data" || s.checkOld(s.backup) != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestPowerLossBeforeSecondRename(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		s := testSwitch(t)
		if err := s.move(s.root, s.backup); err != nil {
			t.Fatal(err)
		}
		if corrupt {
			if err := os.WriteFile(filepath.Join(s.backup, "Avora.exe"), []byte("tampered"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		err := s.restoreGap()
		if corrupt && (err != ErrRepair || !absent(s.root)) || !corrupt && (err != ErrRecovered || s.checkOld(s.root) != nil) {
			t.Fatal(err)
		}
		if s.restoreGap() != ErrRepair {
			t.Fatal("second restore")
		}
	}
}

func TestRollbackOnce(t *testing.T) {
	s := testSwitch(t)
	if err := s.install(); err != nil {
		t.Fatal(err)
	}
	if err := s.rollback(); err != ErrRecovered || s.checkOld(s.root) != nil || s.checkNew(s.staged) != nil {
		t.Fatal(err)
	}
	if err := s.rollback(); err != ErrRepair {
		t.Fatal("second attempt", err)
	}
}

func TestReconcileAfterPowerLoss(t *testing.T) {
	for _, phase := range []string{"switching", "old_saved", "restoring", "unrecognized"} {
		t.Run(phase, func(t *testing.T) {
			s := testSwitch(t)
			if phase != "switching" {
				if err := s.install(); err != nil {
					t.Fatal(err)
				}
			}
			if phase == "restoring" {
				if err := s.move(s.root, s.staged); err != nil {
					t.Fatal(err)
				}
			}
			err := s.reconcile(phase)
			switch phase {
			case "switching", "restoring":
				if err != ErrRecovered || s.checkOld(s.root) != nil {
					t.Fatal(err)
				}
			case "old_saved":
				if err != nil || s.checkNew(s.root) != nil || s.checkOld(s.backup) != nil {
					t.Fatal(err)
				}
			default:
				if err != ErrRepair {
					t.Fatal(err)
				}
			}
		})
	}
}
