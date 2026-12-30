//go:build linux || darwin

package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// The descriptor lives through the command, so even an uncoordinated
// foreground connector prevents an in-place change of the active entry.
func holdRuntime() (func(), error) {
	h, _ := os.UserHomeDir()
	root := filepath.Join(h, ".local/share/avora")
	exe, e := os.Executable()
	if e != nil || !strings.HasPrefix(exe, filepath.Join(root, "versions")+"/") {
		return func() {}, nil
	}
	f, e := os.OpenFile(filepath.Join(root, "runtime.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		return nil, e
	}
	active, e := filepath.EvalSymlinks(filepath.Join(root, "current/avora"))
	if e != nil || exe != active {
		f.Close()
		return nil, os.ErrInvalid
	}
	return func() { f.Close() }, nil
}
