//go:build darwin || linux

package main

import (
	"context"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

func syncDir(path string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func private(path string) bool {
	s, e := os.Lstat(path)
	return e == nil && s.IsDir() && s.Mode().Perm()&0077 == 0 && s.Sys().(*syscall.Stat_t).Uid == uint32(os.Getuid())
}
func spaceAvailable(path string, length uint64) bool {
	var fs unix.Statfs_t
	return unix.Statfs(path, &fs) == nil && uint64(fs.Bavail)*uint64(fs.Bsize) > length+(8<<20)
}
func lock(path string) (func(), error) {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if e != nil {
		return nil, e
	}
	if e = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
		f.Close()
		return nil, e
	}
	return func() { f.Close() }, nil
}
func desktopDistribution() string                                { return "sparkle" }
func handoff(_ string, _ *candidate, _ string, _ options) string { return "ready" }
func resumeInstall(context.Context, string, []string) string     { return "usage" }
func paths() (string, string) {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".local/share/avora"), filepath.Join(h, ".local/bin/avora")
}

func canOfferService() bool {
	root, entry := paths()
	return managed(root, entry) && runningVersion(entry) == version
}
