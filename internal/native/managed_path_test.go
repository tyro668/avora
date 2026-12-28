package native

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManagedCleanup(t *testing.T) {
	dir := t.TempDir()
	bindingDir := filepath.Join("bindings", "b_good")
	if err := os.MkdirAll(filepath.Join(dir, bindingDir), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "identity.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	id := localIdentity{Bindings: []binding{{ID: "b_good"}}}
	paths := []string{"identity.json", "bindings", bindingDir, "bindings/../identity.json", "bindings/b_bad/tmp", "../sibling", filepath.Join(dir, "bindings")}
	if left, errs := cleanupExcept(dir, paths, id); len(errs) != len(paths) || len(left) != len(paths) {
		t.Fatal(left, errs)
	}
	for _, name := range []string{"identity.json", bindingDir} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if _, errs := runCleanup(dir, []string{bindingDir}); len(errs) > 0 {
		t.Fatal(errs)
	}
	if _, err := os.Stat(filepath.Join(dir, bindingDir)); !os.IsNotExist(err) {
		t.Fatal("retired key folder was not removed")
	}
}
func TestManagedParentLink(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(other, "b_old"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(dir, "bindings")); err != nil {
		t.Skip(err)
	}
	if _, errs := runCleanup(dir, []string{filepath.Join("bindings", "b_old")}); len(errs) != 1 {
		t.Fatal(errs)
	}
	if len(cleanupOrphans(dir, localIdentity{})) == 0 {
		t.Fatal("orphan scan followed link")
	}
	if _, err := os.Stat(filepath.Join(other, "b_old")); err != nil {
		t.Fatal(err)
	}
}
