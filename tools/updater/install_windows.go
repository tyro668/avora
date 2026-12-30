package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func hiddenWindow() *syscall.SysProcAttr { return &syscall.SysProcAttr{HideWindow: true} }
func userRoot() string                   { d, _ := os.UserCacheDir(); return filepath.Join(d, "AvoraCLI") }
func winHealth(dir, v string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second*15)
	defer cancel()
	var first *result
	for f, arg := range map[string]string{"avora.exe": "--update-self-test", "avora-updater.exe": "identity"} {
		cmd := exec.CommandContext(ctx, filepath.Join(dir, f), arg)
		cmd.SysProcAttr = hiddenWindow()
		raw, e := cmd.Output()
		var info result
		if e != nil || json.Unmarshal(raw, &info) != nil || info.State != "identity" || info.Current != v || info.Product != "cli" {
			return false
		}
		if first != nil && (first.Commit != info.Commit || first.Build != info.Build) {
			return false
		}
		first = &info
	}
	return true
}
func bootstrap() string {
	root := userRoot()
	if !filepath.IsAbs(root) || semver(version) < 0 || os.Mkdir(root, 0700) != nil {
		return string(external)
	}
	dest := filepath.Join(root, "versions", version)
	if os.MkdirAll(dest, 0700) != nil || os.Mkdir(filepath.Join(root, "bin"), 0700) != nil {
		return string(ioFailure)
	}
	exe, e := os.Executable()
	if e != nil {
		return string(external)
	}
	for _, f := range []string{"avora.exe", "avora-updater.exe"} {
		b, e := os.ReadFile(filepath.Join(filepath.Dir(exe), f))
		if e != nil || atomicWrite(filepath.Join(dest, f), b) != nil {
			return string(ioFailure)
		}
		if f == "avora.exe" && atomicWrite(filepath.Join(root, "bin", f), b) != nil {
			return string(ioFailure)
		}
	}
	if !winHealth(dest, version) || atomicWrite(filepath.Join(root, "current"), []byte(version)) != nil {
		return string(manual)
	}
	return "installed"
}
func unpackZip(path, stage, prefix string) error {
	r, e := zip.OpenReader(path)
	if e != nil {
		return untrusted
	}
	defer r.Close()
	if len(r.File) > 4 {
		return untrusted
	}
	names := map[string]bool{"avora.exe": true, "avora-updater.exe": true, "headless.md": true}
	for _, f := range r.File {
		if f.Name == prefix+"/" && f.FileInfo().IsDir() {
			continue
		}
		name, ok := strings.CutPrefix(f.Name, prefix+"/")
		if !ok || !names[name] || !f.Mode().IsRegular() || f.UncompressedSize64 == 0 || f.UncompressedSize64 > 160<<20 {
			return untrusted
		}
		src, e := f.Open()
		if e != nil {
			return untrusted
		}
		dst, e := os.OpenFile(filepath.Join(stage, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
		if e != nil {
			src.Close()
			return e
		}
		n, err := io.Copy(dst, io.LimitReader(src, int64(f.UncompressedSize64)+1))
		src.Close()
		e = dst.Sync()
		ce := dst.Close()
		if err != nil || e != nil || ce != nil || uint64(n) != f.UncompressedSize64 {
			return untrusted
		}
		delete(names, name)
	}
	if len(names) != 0 {
		return untrusted
	}
	return nil
}
func applyCLI(_ context.Context, c *candidate, path, dir string, o options, recheck func() error) string {
	root := userRoot()
	versions := filepath.Join(root, "versions")
	exe, e := os.Executable()
	pointer := filepath.Join(root, "current")
	cur, err := os.ReadFile(pointer)
	if e != nil || err != nil || string(cur) != version || !private(root) || !private(versions) || !strings.EqualFold(exe, filepath.Join(versions, version, "avora-updater.exe")) || o.service {
		return string(external)
	}
	var prior result
	raw, err := os.ReadFile(filepath.Join(dir, "receipt.json"))
	if !os.IsNotExist(err) && (err != nil || json.Unmarshal(raw, &prior) != nil || prior.State != "updated" && prior.State != "recovered") {
		return string(manual)
	}
	if !spaceAvailable(versions, 330<<20) {
		return string(ioFailure)
	}
	stage, e := os.MkdirTemp(versions, ".stage-")
	if e != nil {
		return string(ioFailure)
	}
	defer os.RemoveAll(stage)
	if e = unpackZip(path, stage, strings.TrimSuffix(filepath.Base(c.Target), ".zip")); e != nil {
		return reason(e)
	}
	if !verified(path, c) || !winHealth(stage, c.Version) {
		return string(untrusted)
	}
	if e = recheck(); e != nil {
		return reason(e)
	}
	unlock, e := lock(filepath.Join(root, "runtime.lock"))
	if e != nil {
		return string(busy)
	}
	defer unlock()
	save := func(s string) error {
		b, _ := json.Marshal(result{State: s, Next: c})
		return atomicWrite(filepath.Join(dir, "receipt.json"), b)
	}
	dest := filepath.Join(versions, c.Version)
	if _, e = os.Lstat(dest); !os.IsNotExist(e) || save(string(manual)) != nil {
		return string(manual)
	}
	if os.Rename(stage, dest) != nil || atomicWrite(pointer, []byte(c.Version)) != nil {
		return string(manual)
	}
	if !winHealth(dest, c.Version) {
		if atomicWrite(pointer, cur) == nil && winHealth(filepath.Dir(exe), version) {
			_ = save("recovered")
			return "recovered"
		}
		return string(manual)
	}
	if save("updated") != nil {
		return string(manual)
	}
	return "updated"
}
