//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

var macToken = regexp.MustCompile(`^[0-9a-f]{32}$`)

type macVersion struct{ Version, Build string }
type macLaunch struct {
	macVersion
	Transaction, ID, Root string
}
type macHello struct {
	macLaunch
	Phase string
	PID   int
}

type launchResult int

const (
	uncertain launchResult = iota // no exchange or second launch while one may still be running
	exited
	healthy
)

// The old bundle never leaves the volume. An exchange is a single filesystem
// operation; do not try a destructive remove/copy sequence on unsupported disks.
type macSwitch struct {
	current, staged string
	before, after   macVersion
	isBundle        func(string, macVersion) bool
	authorize       func() bool
	exchange        func(string, string) error
	launch          func(macVersion) launchResult
	sync            func(string) error
}

func (s macSwitch) run() string {
	if !s.isBundle(s.current, s.before) {
		return string(manual)
	}
	resume := func() string {
		if s.isBundle(s.current, s.before) && s.launch(s.before) == healthy {
			return "recovered"
		}
		return string(manual)
	}
	if !s.isBundle(s.staged, s.after) || !s.authorize() {
		return resume()
	}
	if s.exchange(s.current, s.staged) != nil {
		return resume()
	}
	synced := func() bool {
		return s.sync(filepath.Dir(s.current)) == nil && s.sync(filepath.Dir(s.staged)) == nil
	}
	if !s.isBundle(s.staged, s.before) {
		return string(manual)
	}
	if synced() && s.isBundle(s.current, s.after) {
		switch s.launch(s.after) {
		case healthy:
			return "installed"
		case exited: // Launch Services reported failure, or the new process is gone.
		default:
			return string(manual)
		}
	}
	if !s.isBundle(s.staged, s.before) || s.exchange(s.current, s.staged) != nil || !synced() {
		return string(manual)
	}
	return resume()
}

// A private live connection is required twice: before opening the kernel and
// after it starts. A stale disk receipt cannot impersonate the worker. The
// worker, not a timeout, decides whether the backup is safe to delete.
func awaitMacHealth(ctx context.Context, listener *net.UnixListener, done <-chan error, expected macLaunch) launchResult {
	pid := 0
	for ctx.Err() == nil {
		select {
		case <-done:
			return exited
		default:
		}
		_ = listener.SetDeadline(time.Now().Add(200 * time.Millisecond))
		conn, err := listener.AcceptUnix()
		if err != nil {
			if e, ok := err.(net.Error); ok && e.Timeout() {
				continue
			}
			return uncertain
		}
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		var h macHello
		valid := json.NewDecoder(io.LimitReader(conn, 4096)).Decode(&h) == nil && h.macLaunch == expected && h.PID > 1 && ctx.Err() == nil
		if valid && h.Phase == "mac-start" && pid == 0 {
			pid = h.PID
			_, _ = io.WriteString(conn, "ready\n")
		} else if valid && h.Phase == "mac-confirm" && h.PID == pid {
			_, err = io.WriteString(conn, "healthy\n")
			conn.Close()
			if err != nil {
				return uncertain
			}
			return healthy
		}
		conn.Close()
	}
	return uncertain
}

// A Unix socket path on macOS is limited to 103 bytes. Both endpoints are
// dedicated short-lived processes in the same verified private directory.
func macSocket(tx string) string { return "." + tx + ".sock" }

func macSignal(h macHello) bool {
	c, err := net.DialTimeout("unix", macSocket(h.Transaction), 3*time.Second)
	if err != nil {
		return false
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if json.NewEncoder(c).Encode(h) != nil {
		return false
	}
	answer, err := io.ReadAll(io.LimitReader(c, 16))
	return err == nil && ((h.Phase == "mac-start" && string(answer) == "ready\n") || (h.Phase == "mac-confirm" && string(answer) == "healthy\n"))
}

// Anchor both directories by inode as well as by version. Never rotate in
// a directory replaced while the old desktop was shutting down.
func sameDirectory(path string, saved os.FileInfo) bool {
	now, err := os.Lstat(path)
	return err == nil && now.IsDir() && os.SameFile(saved, now)
}
