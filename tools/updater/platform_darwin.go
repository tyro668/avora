package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/tyro668/avora/tools/updater/macarchive"
	"golang.org/x/sys/unix"
)

type macTicket struct {
	Transaction, ID string
	PID             int
	Created         int64
	Until           time.Time
}

// Spawn a separate session from the currently running, verified installation.
// The old executable stays mapped across the atomic directory exchange.
func handoff(dir string, c *candidate, path string, o options) string {
	if c.Distribution == "sparkle" {
		return "ready"
	}
	root := installedMac()
	created := desktopStart(o.pid)
	if root == "" || !owned(dir) || created == 0 || o.pid != os.Getppid() || !macToken.MatchString(o.transaction) || !checkBundle(root, macVersion{version, build}) {
		return string(external)
	}
	exe, err := os.Executable()
	if err != nil {
		return string(external)
	}
	cmd := exec.Command(exe, "resume-install")
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	input, err := cmd.StdinPipe()
	if err != nil {
		return string(ioFailure)
	}
	reply, err := cmd.StdoutPipe()
	if err != nil {
		input.Close()
		return string(ioFailure)
	}
	defer reply.Close()
	if cmd.Start() != nil {
		input.Close()
		return string(ioFailure)
	}
	t := macTicket{o.transaction, c.ID, o.pid, created, time.Now().Add(3 * time.Minute)}
	err = json.NewEncoder(input).Encode(t)
	input.Close()
	line, readErr := bufio.NewReader(reply).ReadString('\n')
	if err != nil || readErr != nil || line != "armed\n" {
		_ = cmd.Wait()
		// No worker remains; the live desktop has not exited, so no swap
		// can have occurred. Dart must still re-verify the old installation.
		return string(untrusted)
	}
	_ = cmd.Process.Release()
	return "armed"
}

func (t macTicket) ownerAlive() bool {
	return t.Created > 0 && desktopStart(t.PID) == t.Created && time.Now().Before(t.Until)
}

func (t macTicket) waitForExit() bool {
	for time.Now().Before(t.Until) {
		if unix.Kill(t.PID, 0) == unix.ESRCH {
			return noDesktop()
		}
		if started := desktopStart(t.PID); started != 0 && started != t.Created {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

func (t macTicket) launch(root string, v macVersion) launchResult {
	if !noDesktop() {
		return uncertain
	}
	socket, err := net.ListenUnix("unix", &net.UnixAddr{Name: macSocket(t.Transaction), Net: "unix"})
	if err != nil {
		return exited
	}
	defer socket.Close()
	cmd := exec.Command("/usr/bin/open", "-n", "-W", root, "--args", "--avora-update-transaction="+t.Transaction)
	if cmd.Start() != nil {
		return exited
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	result := awaitMacHealth(ctx, socket, done, macLaunch{v, t.Transaction, t.ID, root})
	if result == exited && !noDesktop() {
		return uncertain
	}
	return result
}

// Called from the new (or restored) executable immediately before kernel start
// and again only after successful local component and kernel checks.
func macReceipt(dir string, args []string) result {
	if len(args) != 3 || macMode != "adhoc" || official != "yes" || macKey(macPublicKey) == nil || !macToken.MatchString(args[1]) || !digestPattern.MatchString(args[2]) || !owned(dir) {
		return result{State: string(manual)}
	}
	root := installedMac()
	v := macVersion{version, build}
	pid := os.Getppid()
	if root == "" || desktopStart(pid) == 0 || !checkBundle(root, v) || os.Chdir(dir) != nil {
		return result{State: string(manual)}
	}
	hello := macHello{macLaunch{v, args[1], args[2], root}, args[0], pid}
	if !macSignal(hello) {
		return result{State: string(manual)}
	}
	return result{State: "status", Transaction: args[1], CandidateID: args[2], Build: build, Last: args[0]}
}

// Keep any download metadata macOS supplied with this ZIP. An in-app
// update does not create a new quarantine event or inherit the old app's
// approval. Launch Services still decides whether the new app may run.
func stageMacZip(f *os.File, data []byte, work string) error {
	const attr = "com.apple.quarantine"
	var value [4096]byte
	n, err := unix.Fgetxattr(int(f.Fd()), attr, value[:])
	if err != nil && err != unix.ENOATTR {
		return err
	}
	if err := macarchive.Extract(data, work); err != nil {
		return err
	}
	if n <= 0 {
		return nil
	}
	app := filepath.Join(work, "Avora.app")
	err = unix.Setxattr(app, attr, value[:n], unix.XATTR_CREATE)
	if err == unix.EEXIST {
		return nil // Preserve a system-assigned attribute on the staged app.
	}
	return err
}

func resumeInstall(ctx context.Context, dir string, args []string) string {
	var t macTicket
	if len(args) != 0 || desktopDistribution() != "adhoc" || !owned(dir) || json.NewDecoder(io.LimitReader(os.Stdin, 4096)).Decode(&t) != nil || !macToken.MatchString(t.Transaction) || !digestPattern.MatchString(t.ID) || !t.ownerAlive() || t.Until.After(time.Now().Add(3*time.Minute)) {
		return string(external)
	}
	p, err := unix.SysctlKinfoProc("kern.proc.pid", os.Getppid())
	if err != nil || int(p.Eproc.Ppid) != t.PID || unix.ByteSliceToString(p.Proc.P_comm[:]) != "avora-updater" || os.Chdir(dir) != nil {
		return string(external)
	}
	release, err := lock(filepath.Join(dir, "install.lock"))
	if err != nil {
		return string(busy)
	}
	defer release()
	root := installedMac()
	// The handoff parent is waiting, not refreshing. Re-derive every field
	// independently instead of accepting a path or an action over stdin.
	candidate, err := lookup(ctx, dir, local("adhoc"))
	if err != nil || candidate == nil || candidate.ID != t.ID || root == "" {
		return string(revoked)
	}
	zip := filepath.Join(dir, candidate.SHA256+".zip")
	archive, err := openMacZip(zip)
	if err != nil {
		return string(untrusted)
	}
	defer archive.Close()
	data := authenticatedZip(archive, candidate, macPublicKey)
	if data == nil || !spaceAvailable(filepath.Dir(root), 1<<30) {
		return string(untrusted)
	}
	work := filepath.Join(filepath.Dir(root), ".avora-update-"+t.Transaction)
	if os.Mkdir(work, 0700) != nil || !owned(work) {
		return string(external)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(work)
		}
	}()
	staged := filepath.Join(work, "Avora.app")
	before, after := macVersion{version, build}, macVersion{candidate.Version, candidate.Build}
	if stageMacZip(archive, data, work) != nil || !checkBundle(staged, after) || !checkBundle(root, before) {
		return string(untrusted)
	}
	old, e1 := os.Lstat(root)
	next, e2 := os.Lstat(staged)
	if e1 != nil || e2 != nil || !t.ownerAlive() || syncDir(work) != nil {
		return string(external)
	}
	if _, err = fmt.Fprintln(os.Stdout, "armed"); err != nil {
		return string(ioFailure)
	}
	os.Stdout.Close()
	if !t.waitForExit() {
		return string(manual)
	}
	// The parent released update.lock before the desktop received "armed".
	unlock, err := lock(filepath.Join(dir, "update.lock"))
	if err != nil {
		return string(manual)
	}
	defer unlock()
	s := macSwitch{
		current: root, staged: staged, before: before, after: after, sync: syncDir,
		isBundle: func(path string, v macVersion) bool {
			ref := old
			if v == after {
				ref = next
			}
			return sameDirectory(path, ref) && checkBundle(path, v)
		},
		authorize: func() bool {
			latest, e := lookup(ctx, dir, local("adhoc"))
			return e == nil && latest != nil && latest.ID == t.ID && signedArchive(zip, latest, macPublicKey) && time.Now().Before(t.Until)
		},
		exchange: func(a, b string) error {
			if !noDesktop() {
				return busy
			}
			return unix.RenamexNp(a, b, unix.RENAME_SWAP)
		},
		launch: func(v macVersion) launchResult { return t.launch(root, v) },
	}
	cleanup = false
	outcome := s.run()
	cleanup = outcome == "installed" || outcome == "recovered"
	return outcome
}
