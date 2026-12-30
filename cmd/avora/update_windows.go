package main

import (
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

func installRoot() string { d, _ := os.UserCacheDir(); return filepath.Join(d, "AvoraCLI") }

// Only the stable user-owned entry forwards; installed versions never
// redirect themselves, including when used by the updater's health probe.
func init() {
	if standalone != "yes" {
		return
	}
	root := installRoot()
	exe, e := os.Executable()
	if e != nil || !strings.EqualFold(exe, filepath.Join(root, "bin", "avora.exe")) {
		return
	}
	selected, e := os.ReadFile(filepath.Join(root, "current"))
	if e != nil || !regexp.MustCompile(`^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}$`).Match(selected) {
		fmt.Fprintln(os.Stderr, updateUnavailable.Text())
		os.Exit(15)
	}
	cmd := exec.Command(filepath.Join(root, "versions", string(selected), "avora.exe"), os.Args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if e := cmd.Run(); e == nil {
		os.Exit(0)
	} else if x, ok := e.(*exec.ExitError); ok {
		os.Exit(x.ExitCode())
	}
	fmt.Fprintln(os.Stderr, updateUnavailable.Text())
	os.Exit(15)
}
func holdRuntime() (func(), error) {
	root := installRoot()
	exe, e := os.Executable()
	if e != nil || !strings.EqualFold(exe, filepath.Join(root, "versions", cliVersion, "avora.exe")) {
		return func() {}, nil
	}
	f, e := os.OpenFile(filepath.Join(root, "runtime.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_FAIL_IMMEDIATELY|windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{}); e != nil {
		f.Close()
		return nil, e
	}
	current, e := os.ReadFile(filepath.Join(root, "current"))
	if e != nil || string(current) != cliVersion {
		f.Close()
		return nil, os.ErrInvalid
	}
	return func() { f.Close() }, nil
}
