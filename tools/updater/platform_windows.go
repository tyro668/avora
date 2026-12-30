package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/tyro668/avora/tools/updater/windowsinstall"
	"golang.org/x/sys/windows"
)

func syncDir(string) error { return nil }
func private(path string) bool {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return false
	}
	attr, e := windows.GetFileAttributes(p)
	return e == nil && attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0 && attr&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}
func spaceAvailable(path string, length uint64) bool {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return false
	}
	var available uint64
	return windows.GetDiskFreeSpaceEx(p, &available, nil, nil) == nil && available > length+(8<<20)
}
func lock(path string) (func(), error) {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	e = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_FAIL_IMMEDIATELY|windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{})
	if e != nil {
		f.Close()
		return nil, e
	}
	return func() { f.Close() }, nil
}
func status(dir string) result {
	r := result{State: "status"}
	if product == "cli" {
		if raw, e := os.ReadFile(filepath.Join(userRoot(), "current")); e == nil && semver(string(raw)) >= 0 {
			r.Disk = string(raw)
		}
	}
	if product == "desktop" {
		// The external helper may still be persisting the result of Start.
		// Do not mistake an earlier transaction or a partial write for it.
		release, err := lock(filepath.Join(dir, "install.lock"))
		if err != nil {
			return result{State: string(busy)}
		}
		defer release()
	}
	data, e := os.ReadFile(filepath.Join(dir, "receipt.json"))
	if e == nil {
		var previous result
		if json.Unmarshal(data, &previous) == nil {
			if product == "desktop" {
				c := previous.Next
				exe, err := os.Executable()
				if c == nil || err != nil || !transactionFormat.MatchString(previous.Transaction) {
					return result{State: string(manual)}
				}
				pin := c.Manifest
				switch previous.State {
				case "relaunched":
					if version != c.Version {
						return result{State: string(manual)}
					}
				case "recovered", "cancelled":
					pin = c.FromManifests[version]
				default:
					return result{State: string(manual)}
				}
				if !windowsinstall.VerifyStartup(filepath.Dir(exe), c.Distribution, version, pin) {
					return result{State: string(manual)}
				}
				r.Transaction = previous.Transaction
				r.CandidateID = c.ID
			}
			r.Last = previous.State
		}
	}
	return r
}
func desktopDistribution() string {
	exe, e := os.Executable()
	if e != nil {
		return ""
	}
	dist, e := windowsinstall.Detect(filepath.Dir(exe), version)
	if e != nil {
		return ""
	}
	return dist
}
func processPath(pid int) string {
	h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if e != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	b := make([]uint16, 32768)
	n := uint32(len(b))
	if windows.QueryFullProcessImageName(h, 0, &b[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(b[:n])
}

var transactionFormat = regexp.MustCompile(`^[a-f0-9]{32}$`)

type ticket struct {
	ID, Root, Transaction string
	PID                   int
	Created               int64
	Until                 time.Time
}

// Copy the running helper, never a downloaded installer, outside the install
// root. Keep the owner alive until the worker has accepted the exact ticket.
func handoff(dir string, c *candidate, path string, o options) string {
	exe, e := os.Executable()
	if e != nil || o.pid != os.Getppid() || !transactionFormat.MatchString(o.transaction) {
		return string(external)
	}
	root := filepath.Dir(exe)
	if !strings.EqualFold(processPath(o.pid), filepath.Join(root, "Avora.exe")) || !verified(path, c) {
		return string(external)
	}
	work := filepath.Join(dir, o.transaction)
	if os.Mkdir(work, 0700) != nil {
		return string(ioFailure)
	}
	file := filepath.Join(work, "avora-updater.exe")
	b, e := os.ReadFile(exe)
	if e != nil || atomicWrite(file, b) != nil {
		return string(ioFailure)
	}
	cmd := exec.Command(file, "resume-install")
	cmd.Dir = work
	cmd.SysProcAttr = hiddenWindow()
	reply, e := cmd.StdoutPipe()
	if e != nil {
		return string(ioFailure)
	}
	defer reply.Close()
	w, e := cmd.StdinPipe()
	if e != nil {
		return string(ioFailure)
	}
	if cmd.Start() != nil {
		return string(ioFailure)
	}
	created, err := windowsinstall.DesktopCreated(uint32(o.pid))
	if err != nil {
		w.Close()
		_ = cmd.Wait()
		return string(external)
	}
	t := ticket{c.ID, root, o.transaction, o.pid, created, time.Now().Add(3 * time.Minute)}
	e = json.NewEncoder(w).Encode(t)
	w.Close()
	if e != nil {
		return string(ioFailure)
	}
	answer, e := bufio.NewReader(reply).ReadString('\n')
	if e != nil || answer != "armed\n" {
		_ = cmd.Wait()
		return string(manual)
	}
	_ = cmd.Process.Release()
	return "armed"
}
func resumeInstall(ctx context.Context, dir string, args []string) string {
	if len(args) != 0 {
		return "usage"
	}
	var t ticket
	if json.NewDecoder(io.LimitReader(os.Stdin, 4096)).Decode(&t) != nil || !transactionFormat.MatchString(t.Transaction) || !filepath.IsAbs(t.Root) || time.Now().After(t.Until) {
		return string(external)
	}
	self, e := os.Executable()
	orig := filepath.Join(t.Root, "avora-updater.exe")
	if e != nil || !strings.EqualFold(self, filepath.Join(dir, t.Transaction, "avora-updater.exe")) || !strings.EqualFold(processPath(os.Getppid()), orig) || !strings.EqualFold(processPath(t.PID), filepath.Join(t.Root, "Avora.exe")) {
		return string(external)
	}
	a, e := os.ReadFile(orig)
	b, err := os.ReadFile(self)
	if e != nil || err != nil || sha256.Sum256(a) != sha256.Sum256(b) {
		return string(untrusted)
	}
	dist, e := windowsinstall.Detect(t.Root, version)
	if e != nil {
		return string(external)
	}
	release, e := lock(filepath.Join(dir, "install.lock"))
	if e != nil {
		return string(busy)
	}
	defer release()
	c, e := lookup(ctx, dir, local(dist))
	if e != nil {
		return reason(e)
	}
	if c == nil || c.ID != t.ID || time.Now().After(t.Until) {
		return string(revoked)
	}
	pkg := filepath.Join(dir, c.SHA256+filepath.Ext(c.Target))
	if !verified(pkg, c) {
		return string(untrusted)
	}
	save := func(s string) error {
		data, _ := json.Marshal(result{State: s, Next: c, Transaction: t.Transaction})
		return atomicWrite(filepath.Join(dir, "receipt.json"), data)
	}
	// The installer intentionally requires the payload in its pinned private
	// work directory. Move it there, then validate through the locked handle.
	work := filepath.Dir(self)
	asset := filepath.Join(work, filepath.Base(pkg))
	if os.Rename(pkg, asset) != nil {
		return string(ioFailure)
	}
	accepted := false
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	req := windowsinstall.Request{
		Transaction: t.Transaction,
		Root:        t.Root, WorkDir: work, Scope: dist, Current: version, Version: c.Version,
		Asset: asset, SHA256: c.SHA256, Length: c.Length,
		CurrentManifestSHA256: c.FromManifests[version], ManifestSHA256: c.Manifest, PublisherSHA256: c.Publisher,
		PID: uint32(t.PID), Created: t.Created,
		Ready: func() error {
			if time.Now().After(t.Until) || accepted {
				return busy
			}
			if e := save(string(manual)); e != nil {
				return e
			}
			if _, e := fmt.Fprintln(os.Stdout, "armed"); e != nil {
				return e
			}
			accepted = true
			return nil
		},
		Committed: func() error {
			if !accepted || time.Now().After(t.Until) {
				return busy
			}
			// Confirm the exact recommendation again after exit. Never consume
			// a cached 'ready' answer or replay the ticket on a later launch.
			unlock, e := lock(filepath.Join(dir, "update.lock"))
			if e != nil {
				return busy
			}
			defer unlock()
			latest, e := lookup(ctx, dir, local(dist))
			if e != nil {
				return e
			}
			if latest == nil || latest.ID != c.ID || time.Now().After(t.Until) {
				return revoked
			}
			return nil
		},
	}
	// Only Apply owns the launch. Process creation is not a health receipt.
	state, applyErr := windowsinstall.Apply(ctx, req)
	if !accepted {
		return string(external)
	}
	if applyErr != nil {
		state = string(manual)
	}
	if save(state) != nil {
		return string(manual)
	}
	return state
}
func canOfferService() bool { return false }
