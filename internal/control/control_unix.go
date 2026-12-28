//go:build !windows

package control

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// SocketName is the control socket inside the data directory.
const SocketName = "control.sock"

// An existing 0755 profile can be safe for private data files but is not a
// safe place to bind: another user could connect before chmod. Keep the old
// address for 0700 profiles and use a private socket directory otherwise.
const socketSubdir = ".ctl"

// Address is the display address. Dial and Listen check ownership separately.
func Address(dataDir string) string {
	if st, err := os.Stat(dataDir); err == nil && st.Mode().Perm()&0077 != 0 {
		dataDir = filepath.Join(dataDir, socketSubdir)
	}
	return filepath.Join(dataDir, SocketName)
}

func owned(st os.FileInfo) bool {
	stat, ok := st.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid())
}

func unsafeDir(path string) error {
	return fmt.Errorf("unsafe control path %s: use an owner-only data directory (0700) and private files; see docs/headless.md", path)
}

// Resolve an existing user-owned alias once. The kernel, lock and listener
// must all use the same target even if the alias is subsequently changed.
func resolveDir(dir string) (string, error) {
	st, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if st.Mode()&os.ModeSymlink == 0 {
		return dir, nil
	}
	if !owned(st) {
		return "", unsafeDir(dir)
	}
	return filepath.EvalSymlinks(dir)
}

// PrepareDir checks the profile before the kernel creates any files. Never
// change the permissions of an existing (possibly shared) directory.
func PrepareDir(dataDir string) (string, error) {
	dataDir = filepath.Clean(dataDir)
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return "", err
	}
	dir, err := resolveDir(dataDir)
	if err != nil {
		return "", err
	}
	path, err := socketPath(dir, false)
	if err != nil {
		return "", err
	}
	if filepath.Dir(path) != dir {
		// In a traversable profile even existing data must be private. Do
		// not follow or chmod links, or silently expose legacy databases.
		entries, err := os.ReadDir(dir)
		if err != nil {
			return "", err
		}
		for _, entry := range entries {
			st, err := entry.Info()
			if err != nil {
				return "", err
			}
			legacySocket := st.Name() == SocketName && st.Mode()&os.ModeSocket != 0
			if !owned(st) || st.Mode().Perm()&0077 != 0 || !(st.IsDir() || st.Mode().IsRegular() || legacySocket) {
				return "", unsafeDir(filepath.Join(dir, entry.Name()))
			}
		}
	}
	return dir, nil
}

// Only Listen may create .ctl. Creating it during preflight would mask an
// empty default profile and skip migration from an older installation.
func socketPath(dir string, create bool) (string, error) {
	st, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	perm := st.Mode().Perm()
	if !st.IsDir() || !owned(st) || perm&0700 != 0700 || perm&0022 != 0 {
		return "", unsafeDir(dir)
	}
	if perm&0077 != 0 {
		dir = filepath.Join(dir, socketSubdir)
		if create {
			if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
				return "", err
			}
		}
		sub, err := os.Lstat(dir)
		if err != nil && (create || !os.IsNotExist(err)) {
			return "", err
		}
		if err == nil && (!sub.IsDir() || !owned(sub) || sub.Mode().Perm() != 0700) {
			return "", unsafeDir(dir)
		}
	}
	path := filepath.Join(dir, SocketName)
	sock, err := os.Lstat(path)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if err == nil && (sock.Mode()&os.ModeSocket == 0 || !owned(sock)) {
		return "", unsafeDir(path)
	}
	return path, nil
}

// Listen creates the control socket, readable and writable by the owner
// only. A leftover socket file from a crashed serve is replaced; a live one
// is an error (the data directory lock normally catches that first).
func Listen(dataDir string) (net.Listener, error) {
	path, err := socketPath(dataDir, true)
	if err != nil {
		return nil, err
	}
	// An error dialing a busy listener is not evidence of a stale socket.
	// Only replace an owned, unchanged socket that refused the connection.
	old, err := os.Lstat(path)
	if err == nil {
		if old.Mode()&os.ModeSocket == 0 || !owned(old) {
			return nil, unsafeDir(path)
		}
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
			_ = c.Close()
			return nil, fmt.Errorf("control socket %s is already served by another process", path)
		} else if !errors.Is(err, syscall.ECONNREFUSED) {
			return nil, err
		}
		if current, err := os.Lstat(path); err != nil || !os.SameFile(old, current) {
			return nil, unsafeDir(path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = l.Close()
		return nil, err
	}
	return l, nil
}

func dial(dataDir string, timeout time.Duration) (net.Conn, error) {
	dir, err := resolveDir(filepath.Clean(dataDir))
	if err != nil {
		return nil, err
	}
	path, err := socketPath(dir, false)
	if err != nil {
		return nil, err
	}
	return net.DialTimeout("unix", path, timeout)
}
