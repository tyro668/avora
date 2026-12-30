package native

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// lockFile guards a data directory: only one kernel (the desktop app or
// `avora serve`) may run against it, because both rewrite
// identity.json, the key files and adapters.enc. The OS releases the lock
// when the process exits, so a crash never leaves a stale lock behind.
const lockFile = "kernel.lock"

// ErrDataDirInUse is returned by start when another process holds the lock.
var ErrDataDirInUse = errors.New("data directory in use")

type dirLock struct{ f *os.File }

func lockDir(dir string) (*dirLock, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return lockExistingDir(dir)
}

func lockExistingDir(dir string) (*dirLock, error) {
	f, err := os.OpenFile(filepath.Join(dir, lockFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := tryLock(f); err != nil {
		_ = f.Close()
		if errors.Is(err, errWouldBlock) {
			return nil, fmt.Errorf("%w: %s is used by another Avora process (the desktop app or \"avora serve\"); stop it first", ErrDataDirInUse, dir)
		}
		return nil, err
	}
	// pid for humans; the lock itself is what counts
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(fmt.Sprintf("%d\n", os.Getpid())), 0)
	return &dirLock{f: f}, nil
}

func (l *dirLock) release() { _ = l.releaseChecked() }

func (l *dirLock) releaseChecked() error {
	if l == nil || l.f == nil {
		return os.ErrInvalid
	}
	err := errors.Join(unlock(l.f), l.f.Close())
	l.f = nil
	return err
}

// LockConnectorFiles prevents a legacy connector and a local kernel from
// rewriting the same identity, adapters or audit files. Acquire once per
// physical directory, non-blocking, and roll back on any conflict.
func LockConnectorFiles(paths ...string) (func(), error) {
	var locks []*dirLock
	release := func() {
		for _, l := range locks {
			l.release()
		}
	}
	seen := []os.FileInfo{}
	for _, p := range paths {
		if p == "" {
			continue
		}
		d := filepath.Dir(p)
		if err := os.MkdirAll(d, 0700); err != nil {
			release()
			return nil, err
		}
		info, err := os.Stat(d)
		if err != nil {
			release()
			return nil, err
		}
		dup := false
		for _, prev := range seen {
			if os.SameFile(info, prev) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		lock, err := lockExistingDir(d)
		if err != nil {
			release()
			return nil, err
		}
		locks = append(locks, lock)
		seen = append(seen, info)
	}
	return release, nil
}
