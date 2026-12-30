//go:build darwin || linux

package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Only three known regular files may enter a new, private directory. Do not
// apply archive permissions, owners, symlinks, extended attributes or paths.
func extract(path, dest, prefix string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	gz, e := gzip.NewReader(f)
	if e != nil {
		return untrusted
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	want := map[string]os.FileMode{"avora": 0700, "avora-updater": 0700, "headless.md": 0600}
	for count := 0; ; count++ {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil || count > 3 {
			return untrusted
		}
		if h.Typeflag == tar.TypeDir && h.Name == prefix+"/" {
			continue
		}
		name := strings.TrimPrefix(h.Name, prefix+"/")
		mode, ok := want[name]
		if !ok || name == h.Name || h.Typeflag != tar.TypeReg || h.Size <= 0 || h.Size > 160<<20 || h.Linkname != "" {
			return untrusted
		}
		if e = writeFile(filepath.Join(dest, name), mode, tr); e != nil {
			return e
		}
		delete(want, name)
	}
	// Read the gzip trailer too; a tar EOF does not validate its checksum.
	if n, e := io.Copy(io.Discard, io.LimitReader(gz, 64<<10)); e != nil || n == 64<<10 {
		return untrusted
	}
	if len(want) != 0 {
		return untrusted
	}
	return syncDir(dest)
}
func writeFile(path string, perm os.FileMode, r io.Reader) error {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if e != nil {
		return e
	}
	if _, e = io.Copy(f, r); e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); e == nil {
		e = ce
	}
	return e
}
func health(dir, expected string) bool {
	var first result
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, file := range []string{"avora", "avora-updater"} {
		arg := "identity"
		if file == "avora" {
			arg = "--update-self-test"
		}
		data, e := exec.CommandContext(ctx, filepath.Join(dir, file), arg).Output()
		var v result
		if e != nil || json.Unmarshal(data, &v) != nil || v.Current != expected || v.State != "identity" || v.Product != "cli" {
			return false
		}
		if file == "avora" {
			first = v
		} else if first.Commit != v.Commit || first.Build != v.Build {
			return false
		}
	}
	return true
}
func point(root, target string) error {
	if !strings.HasPrefix(target, "versions/") || semver(strings.TrimPrefix(target, "versions/")) < 0 {
		return untrusted
	}
	tmp, e := os.MkdirTemp(root, ".next-")
	if e != nil {
		return e
	}
	defer os.Remove(tmp)
	link := filepath.Join(tmp, "current")
	if e = os.Symlink(target, link); e != nil {
		return e
	}
	defer os.Remove(link)
	if e = os.Rename(link, filepath.Join(root, "current")); e != nil {
		return e
	}
	return syncDir(root)
}
func owned(path string) bool {
	actual, e := filepath.EvalSymlinks(path)
	return e == nil && actual == path && private(path)
}
func bootstrap() string {
	root, entry := paths()
	if os.Geteuid() == 0 || semver(version) < 0 || !filepath.IsAbs(root) {
		return string(external)
	}
	if _, e := os.Lstat(entry); !os.IsNotExist(e) {
		return string(external)
	}
	if e := os.MkdirAll(filepath.Dir(entry), 0700); e != nil {
		return string(ioFailure)
	}
	if e := os.MkdirAll(filepath.Dir(root), 0700); e != nil {
		return string(ioFailure)
	}
	if os.Mkdir(root, 0700) != nil || !owned(root) {
		return string(external)
	}
	dir := filepath.Join(root, "versions", version)
	if os.MkdirAll(dir, 0700) != nil {
		return string(ioFailure)
	}
	exe, e := os.Executable()
	if e != nil {
		return string(external)
	}
	for _, name := range []string{"avora", "avora-updater"} {
		f, e := os.Open(filepath.Join(filepath.Dir(exe), name))
		if e != nil {
			return string(external)
		}
		e = writeFile(filepath.Join(dir, name), 0700, f)
		f.Close()
		if e != nil {
			return string(ioFailure)
		}
	}
	if !health(dir, version) || point(root, "versions/"+version) != nil {
		return string(untrusted)
	}
	if os.Symlink(filepath.Join(root, "current/avora"), entry) != nil {
		return string(ioFailure)
	}
	return "installed"
}
func managed(root, entry string) bool {
	exe, e := os.Executable()
	link, er := os.Readlink(entry)
	cur, ec := os.Readlink(filepath.Join(root, "current"))
	return e == nil && er == nil && ec == nil && os.Geteuid() != 0 && link == filepath.Join(root, "current/avora") && cur == "versions/"+version && owned(root) && owned(filepath.Join(root, "versions")) && owned(filepath.Join(root, cur)) && exe == filepath.Join(root, cur, "avora-updater")
}

type receipt struct {
	State, Old, New     string
	Service             bool
	CandidateID, SHA256 string
}

func record(dir string, r receipt) error {
	b, _ := json.Marshal(r)
	return atomicWrite(filepath.Join(dir, "receipt.json"), b)
}

// Never overwrite evidence of an interrupted activation. A failed start or
// missing completion receipt must be reconciled before another switch.
func pendingReceipt(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "receipt.json"))
	if os.IsNotExist(err) {
		return false
	}
	var rec receipt
	return err != nil || json.Unmarshal(b, &rec) != nil || rec.State != "updated" && rec.State != "recovered"
}
func status(dir string) result {
	r := result{State: "status"}
	root, entry := paths()
	if managed(root, entry) {
		r.Disk = version
		r.Running = runningVersion(entry)
	}
	var rec receipt
	if data, e := os.ReadFile(filepath.Join(dir, "receipt.json")); e == nil && json.Unmarshal(data, &rec) == nil {
		r.Last = rec.State
	}
	return r
}
func applyCLI(ctx context.Context, c *candidate, path, dir string, o options, recheck func() error) string {
	root, entry := paths()
	if !managed(root, entry) {
		return string(external)
	}
	if pendingReceipt(dir) {
		return string(manual)
	}
	versions := filepath.Join(root, "versions")
	if !spaceAvailable(versions, 330<<20) {
		return string(ioFailure)
	}
	stage, e := os.MkdirTemp(versions, ".stage-")
	if e != nil {
		return string(ioFailure)
	}
	defer os.RemoveAll(stage)
	if e = extract(path, stage, strings.TrimSuffix(filepath.Base(c.Target), ".tar.gz")); e != nil {
		return reason(e)
	}
	if !verified(path, c) || !health(stage, c.Version) {
		return string(untrusted)
	}
	dest := filepath.Join(versions, c.Version)
	if _, e = os.Lstat(dest); !os.IsNotExist(e) {
		return string(manual)
	}
	if e = recheck(); e != nil {
		return reason(e)
	}
	r := receipt{State: string(manual), Old: version, New: c.Version, CandidateID: c.ID, SHA256: c.SHA256}
	active, e := quiesce(ctx, root, entry, o, recheck, func() error { r.Service = true; return record(dir, r) })
	if e != nil {
		return reason(e)
	}
	var unlock func()
	defer func() {
		if unlock != nil {
			unlock()
		}
	}()
	restore := func() string {
		if unlock != nil {
			unlock()
			unlock = nil
		}
		if !managed(root, entry) || !health(filepath.Join(root, "current"), version) || active && !startService(entry, version) {
			return string(manual)
		}
		r.State = "recovered"
		if record(dir, r) != nil {
			return string(manual)
		}
		return r.State
	}
	unlock, e = lock(filepath.Join(root, "runtime.lock"))
	if e != nil {
		if active {
			return string(manual)
		}
		return string(busy)
	}
	if !managed(root, entry) || record(dir, r) != nil {
		return restore()
	}
	if os.Rename(stage, dest) != nil || syncDir(versions) != nil {
		return restore()
	}
	if point(root, "versions/"+c.Version) != nil || !health(filepath.Join(root, "current"), c.Version) {
		if point(root, "versions/"+version) != nil || os.Rename(dest, stage) != nil || syncDir(versions) != nil {
			return string(manual)
		}
		return restore()
	}
	unlock()
	unlock = nil
	if active && !startService(entry, c.Version) {
		return string(manual)
	}
	r.State = "updated"
	if record(dir, r) != nil {
		return string(manual)
	}
	return r.State
}
func entryResolved(path string) string { p, _ := filepath.EvalSymlinks(path); return p }
