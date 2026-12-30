//go:build darwin || linux

// Package macarchive stages the macOS ad-hoc desktop ZIP. It does not
// authenticate, execute or install the application.
package macarchive

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

var errInvalid = errors.New("asset_mismatch")

// Extract writes only Avora.app into an existing, empty, owner-private dest.
// The caller must hold the private staging area exclusively, authenticate the
// ZIP before calling and verify the staged bundle before installing it.
func Extract(verified []byte, dest string) error {
	entries, err := readZip(bytes.NewReader(verified), int64(len(verified)))
	if err != nil {
		return err
	}
	t, err := plan(entries)
	if err != nil {
		return err
	}
	dest = strings.TrimRight(dest, "/")
	if dest == "" || filepath.Clean(dest) != dest {
		return errInvalid
	}
	before, err := os.Lstat(dest)
	if err != nil || !before.IsDir() {
		return errInvalid
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	dir, err := d.Stat()
	if err != nil || !os.SameFile(before, dir) || dir.Mode().Perm() != 0700 ||
		dir.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return errInvalid
	}
	if _, err := d.Readdirnames(1); err != io.EOF {
		return errInvalid
	}

	// Never clean up a pre-existing tree, even on an exclusive-create error.
	if err := root.Mkdir(bundle, 0700); err != nil {
		return err
	}
	if err := t.write(root); err != nil {
		return errors.Join(err, root.RemoveAll(bundle))
	}
	if err := d.Sync(); err != nil {
		return errors.Join(err, root.RemoveAll(bundle))
	}
	return nil
}

func (t *tree) write(root *os.Root) error {
	for _, dir := range t.dirs[1:] {
		if err := root.Mkdir(dir.name, 0700); err != nil {
			return err
		}
	}
	for _, file := range t.files {
		if err := writeFile(root, file); err != nil {
			return err
		}
	}
	// All output files are closed before the first symlink exists. Neither
	// files nor directories can have a link as a physical ancestor.
	for _, link := range t.links {
		if err := root.Symlink(link.target, link.name); err != nil {
			return err
		}
	}
	// Fail closed if the host sees a different graph than the preflight.
	for _, link := range t.links {
		want, err := root.Lstat(link.resolved.name)
		if err != nil {
			return err
		}
		got, err := root.Stat(link.name)
		if err != nil || !os.SameFile(want, got) {
			return errInvalid
		}
	}
	for i := len(t.dirs) - 1; i >= 0; i-- {
		if err := syncDir(root, t.dirs[i]); err != nil {
			return err
		}
	}
	return nil
}

func writeFile(root *os.Root, file *node) error {
	out, err := root.OpenFile(file.name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	// Preserve execute bits, never group/world write, set-ID, ACLs or xattrs.
	if err = copyEntry(out, file.file); err == nil {
		err = out.Chmod(0600 | file.file.Mode().Perm()&0155)
	}
	if err == nil {
		err = out.Sync()
	}
	return errors.Join(err, out.Close())
}

func syncDir(root *os.Root, dir *node) error {
	d, err := root.Open(dir.name)
	if err != nil {
		return err
	}
	mode := os.FileMode(0755)
	if dir.file != nil {
		mode = 0700 | dir.file.Mode().Perm()&0055
	}
	if err = d.Chmod(mode); err == nil {
		err = d.Sync()
	}
	return errors.Join(err, d.Close())
}
