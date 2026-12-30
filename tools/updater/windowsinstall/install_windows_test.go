package windowsinstall

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// No network, registry writes, elevated operations, or real installation.
func TestWindowsFailClosed(t *testing.T) {
	dir := t.TempDir()
	app := filepath.Join(dir, "Avora.exe")
	if err := os.WriteFile(app, []byte("not a PE"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(app)
	if err != nil {
		t.Fatal(err)
	}
	if verifyPublisher(f, hashBytes(nil)) == nil {
		t.Fatal("accepted unsigned setup")
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Detect(dir, "2.1.2"); err == nil {
		t.Fatal("unmarked directory")
	}
	if Install(context.Background(), Request{}) == nil || Recover(Request{}) == nil {
		t.Fatal("missing trust metadata")
	}
	if err = waitDesktop(context.Background(), dir, uint32(os.Getpid()), 1, func() error { t.Fatal("unexpected ready"); return nil }); err == nil {
		t.Fatal("self accepted")
	}
}

func TestWindowsFiles(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old")
	newName := filepath.Join(dir, "new")
	for _, name := range []string{old, newName} {
		if err := os.WriteFile(name, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := moveNew(old, newName); err == nil {
		t.Fatal("overwrote existing file")
	}
	if err := os.Remove(newName); err != nil {
		t.Fatal(err)
	}
	if err := moveNew(old, newName); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(newName, old); err != nil {
		t.Fatal(err)
	}
	if h, err := managedOpen(false, false)(old, false); err == nil {
		h.Close()
		t.Fatal("accepted hard link")
	}
}

func TestApplyRequiresTransactionAndPolicy(t *testing.T) {
	r := Request{}
	if state, err := Apply(context.Background(), r); state != "manual_required" || err == nil {
		t.Fatal(state, err)
	}
	r.Transaction = "0123456789abcdef0123456789abcdef"
	r.Scope = "inno-machine"
	pin := hashBytes(nil)
	r.Current, r.Version = "2.0.0", "2.1.0"
	r.Length, r.SHA256, r.CurrentManifestSHA256, r.ManifestSHA256 = 1, pin, pin, pin
	if state, err := Apply(context.Background(), r); state != "asset_mismatch" || err == nil {
		t.Fatal("missing publisher pin", state, err)
	}
	initial := r.receipt("launching")
	r.Transaction = "1123456789abcdef0123456789abcdef"
	if r.receipt("launching") == initial {
		t.Fatal("unbound journal")
	}
}
