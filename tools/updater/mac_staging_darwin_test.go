package main

import (
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/sys/unix"
)

func testExchange(a, b string) error { return unix.RenamexNp(a, b, unix.RENAME_SWAP) }

func TestMacUpdateQuarantine(t *testing.T) {
	const attr = "com.apple.quarantine"
	const marker = "0083;67500000;AvoraTest;"
	_, rule, pkg, key := macRelease(t)
	digest := sha256.Sum256(pkg)
	c, err := bind(rule, int64(len(pkg)), digest[:])
	must(t, err)

	for _, tc := range []struct {
		name   string
		marked bool
	}{
		{"in-app", false},
		{"system-marked", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "update.zip")
			must(t, os.WriteFile(path, pkg, 0600))
			if tc.marked {
				must(t, unix.Setxattr(path, attr, []byte(marker), unix.XATTR_CREATE))
			}
			archive, err := openMacZip(path)
			must(t, err)
			defer archive.Close()
			data := authenticatedZip(archive, c, key)
			if data == nil {
				t.Fatal("signed archive denied")
			}
			// A replacement at the cache path must not change the source metadata.
			must(t, os.Rename(path, path+".original"))
			must(t, os.WriteFile(path, pkg, 0600))
			dest := t.TempDir()
			must(t, os.Chmod(dest, 0700))
			must(t, stageMacZip(archive, data, dest))
			var value [256]byte
			n, err := unix.Getxattr(filepath.Join(dest, "Avora.app"), attr, value[:])
			if !tc.marked {
				if err != unix.ENOATTR {
					t.Fatalf("unexpected quarantine on in-app update: size=%d err=%v", n, err)
				}
				return
			}
			must(t, err)
			if string(value[:n]) != marker {
				t.Fatal("download metadata changed")
			}
		})
	}
}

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
	archive, err := openMacZip(path)
	must(t, err)
	defer archive.Close()
	data, err := io.ReadAll(io.LimitReader(archive, maxPackage+1))
	must(t, err)
	if len(data) > maxPackage {
		t.Fatal("invalid package")
	}
	dest, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.Chmod(dest, 0700))
	must(t, stageMacZip(archive, data, dest))
	arch := os.Getenv("AVORA_CHECK_ADHOC_ARCH")
	if arch == "" {
		arch = runtime.GOARCH
	}
	app := filepath.Join(dest, "Avora.app")
	if !checkBundleArch(app, macVersion{os.Getenv("BUILD_NAME"), os.Getenv("BUILD_NUMBER")}, arch) {
		t.Fatal("bundle validation failed")
	}
}
