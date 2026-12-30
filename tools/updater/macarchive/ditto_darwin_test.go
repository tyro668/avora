package macarchive

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Exercise the production packager on macOS. Only the system ZIP writer is
// invoked; the fixture's executable files contain inert text.
func TestDittoNoResourceForks(t *testing.T) {
	base := t.TempDir()
	for _, m := range sampleBundle() {
		p := filepath.Join(base, m.name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		var err error
		switch m.mode.Type() {
		case fs.ModeDir:
			err = os.MkdirAll(p, m.mode.Perm())
		case fs.ModeSymlink:
			err = os.Symlink(m.data, p)
		default:
			err = os.WriteFile(p, []byte(m.data), m.mode.Perm())
		}
		if err != nil {
			t.Fatal(err)
		}
		if m.mode.Type() != fs.ModeSymlink {
			if err := os.Chmod(p, m.mode.Perm()); err != nil {
				t.Fatal(err)
			}
		}
	}
	archive := filepath.Join(base, "update.zip")
	cmd := exec.Command("/usr/bin/ditto", "-c", "-k", "--norsrc", "--keepParent", filepath.Join(base, bundle), archive)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ditto: %v: %s", err, output)
	}
	dest := filepath.Join(base, "stage")
	if err := os.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	if err := extractFile(archive, dest); err != nil {
		t.Fatal(err)
	}
	checkSampleBundle(t, dest)
}
