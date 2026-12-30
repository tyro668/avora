package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tyro668/avora/tools/updater/macarchive"
	"golang.org/x/sys/unix"
)

func testExchange(a, b string) error { return unix.RenamexNp(a, b, unix.RENAME_SWAP) }

// The producer must be able to consume its actual final ZIP using the client
// parser. This gate runs before promotion/signing and never launches the app.
func TestAdHocPackaging(t *testing.T) {
	path := os.Getenv("AVORA_CHECK_ADHOC_ZIP")
	if path == "" {
		t.Skip("only during ad-hoc packaging")
	}
	old := macPublicKey
	defer func() { macPublicKey = old }()
	macPublicKey = os.Getenv("AVORA_ADHOC_PUBLIC_ED_KEY")
	if macKey(macPublicKey) == nil {
		t.Fatal("missing public key")
	}
	info, err := os.Lstat(path)
	must(t, err)
	if !info.Mode().IsRegular() || info.Size() > maxPackage {
		t.Fatal("invalid package")
	}
	data, err := os.ReadFile(path)
	must(t, err)
	dest, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.Chmod(dest, 0700))
	must(t, macarchive.Extract(data, dest))
	app := filepath.Join(dest, "Avora.app")
	must(t, markDownload(app))
	if !checkBundle(app, macVersion{os.Getenv("BUILD_NAME"), os.Getenv("BUILD_NUMBER")}) {
		t.Fatal("bundle validation failed")
	}
}
