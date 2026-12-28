//go:build !windows

package control

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// SocketName is the control socket inside the data directory.
const SocketName = "control.sock"

// Address is the socket path for dataDir.
func Address(dataDir string) string { return filepath.Join(dataDir, SocketName) }

// Listen creates the control socket, readable and writable by the owner
// only. A leftover socket file from a crashed serve is replaced; a live one
// is an error (the data directory lock normally catches that first).
func Listen(dataDir string) (net.Listener, error) {
	path := Address(dataDir)
	if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
		_ = c.Close()
		return nil, fmt.Errorf("control socket %s is already served by another process", path)
	}
	// A private, user-owned directory protects the socket even between
	// bind and chmod. Never mutate the process-wide umask.
	info, err := os.Lstat(dataDir)
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("control channel requires an owner-only data directory (0700): %s", dataDir)
	}
	if old, e := os.Lstat(path); e == nil && old.Mode()&os.ModeSocket == 0 {
		return nil, fmt.Errorf("not a socket: %s", path)
	}
	_ = os.Remove(path)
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
	return net.DialTimeout("unix", Address(dataDir), timeout)
}
