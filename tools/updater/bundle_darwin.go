package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func desktopDistribution() string {
	if macMode == "sparkle" && macPublicKey == "" {
		return "sparkle"
	}
	if macMode == "adhoc" && official == "yes" && macKey(macPublicKey) != nil && installedMac() != "" {
		return "adhoc"
	}
	return ""
}

// No user-supplied destination. Refuse mounted installers, translocation,
// renamed copies, writable aliases and installations requiring elevation.
func installedMac() string {
	exe, e := os.Executable()
	home, err := os.UserHomeDir()
	if e != nil || err != nil || os.Getuid() == 0 || os.Getuid() != os.Geteuid() {
		return ""
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	if exe != filepath.Join(root, "Contents/MacOS/avora-updater") ||
		(root != "/Applications/Avora.app" && root != filepath.Join(home, "Applications/Avora.app")) || entryResolved(exe) != exe {
		return ""
	}
	st, err := os.Lstat(root)
	if err != nil || !st.IsDir() || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) || st.Mode().Perm()&0002 != 0 {
		return ""
	}
	var fs unix.Statfs_t
	if unix.Statfs(root, &fs) != nil || fs.Flags&unix.MNT_LOCAL == 0 || fs.Flags&unix.MNT_RDONLY != 0 || unix.Access(filepath.Dir(root), unix.W_OK) != nil {
		return ""
	}
	return root
}

func systemTool(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	data, err := cmd.CombinedOutput()
	return string(data), err
}

// Ad-hoc codesign validates the internal seal, not the publisher. Publisher
// authorization always comes from the two independent signatures on the ZIP.
func checkBundle(root string, want macVersion) bool {
	if entryResolved(root) != root {
		return false
	}
	for _, rel := range []string{"MacOS/Avora", "MacOS/avora-cli", "MacOS/avora-updater", "Frameworks/libavora.dylib"} {
		path := filepath.Join(root, "Contents", rel)
		fi, err := os.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() || entryResolved(path) != path || (strings.HasPrefix(rel, "MacOS/") && fi.Mode().Perm()&0100 == 0) {
			return false
		}
		if !universalBinary(path) {
			return false
		}
	}
	raw, err := systemTool("/usr/bin/plutil", "-convert", "json", "-o", "-", filepath.Join(root, "Contents/Info.plist"))
	var info map[string]any
	if err != nil || json.Unmarshal([]byte(raw), &info) != nil || info["CFBundleIdentifier"] != "dev.avora.desktop" || info["CFBundleExecutable"] != "Avora" ||
		info["CFBundleShortVersionString"] != want.Version || info["CFBundleVersion"] != want.Build || info["AvoraAdHocUpdates"] != true ||
		info["AvoraAdHocPublicKey"] != macPublicKey || info["SUPublicEDKey"] != nil {
		return false
	}
	if _, err = systemTool("/usr/bin/codesign", "--verify", "--deep", "--strict", "--all-architectures", root); err != nil {
		return false
	}
	for _, arch := range []string{"arm64", "x86_64"} {
		seal, err := systemTool("/usr/bin/codesign", "--display", "--verbose=4", "--arch", arch, root)
		if err != nil || !strings.Contains("\n"+seal, "\nSignature=adhoc\n") {
			return false
		}
	}
	return true
}

// Mark an Internet download for macOS policy assessment. Never clear, relax,
// or copy an old user's approval. Only Launch Services may start the bundle.
func markDownload(root string) error {
	value := fmt.Sprintf("0083;%x;Avora;", time.Now().Unix())
	return unix.Setxattr(root, "com.apple.quarantine", []byte(value), unix.XATTR_CREATE)
}

func desktopStart(pid int) int64 {
	if pid <= 1 {
		return 0
	}
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(p.Proc.P_pid) != pid || p.Eproc.Ucred.Uid != uint32(os.Getuid()) || unix.ByteSliceToString(p.Proc.P_comm[:]) != "Avora" {
		return 0
	}
	return p.Proc.P_starttime.Nano()
}

func noDesktop() bool {
	processes, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil || len(processes) == 0 {
		return false
	}
	for _, p := range processes {
		if unix.ByteSliceToString(p.Proc.P_comm[:]) == "Avora" {
			return false
		}
	}
	return true
}
