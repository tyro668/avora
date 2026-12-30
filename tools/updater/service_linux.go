package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const service = "avora.service"

func unit(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	data, e := exec.CommandContext(ctx, "/usr/bin/systemctl", append(append([]string{"--user"}, args...), service)...).Output()
	return string(data), e
}

// Require our exact unit, not just a process with a familiar name. The unit
// must not restart a clean exit or run post-stop hooks during handoff.
func unitPID(entry string) int {
	value, e := unit("show", "--property=MainPID,Restart,ActiveState,ExecStart,ExecStopPost,RemainAfterExit,TimeoutStopUSec,SendSIGKILL,ControlGroup")
	if e != nil {
		return 0
	}
	fields := map[string]string{}
	for _, line := range strings.Split(value, "\n") {
		k, v, _ := strings.Cut(line, "=")
		fields[k] = v
	}
	id, _ := strconv.Atoi(fields["MainPID"])
	if id < 2 || fields["ActiveState"] != "active" || fields["Restart"] != "on-failure" || fields["RemainAfterExit"] != "no" || fields["ExecStopPost"] != "" || fields["TimeoutStopUSec"] != "infinity" || fields["SendSIGKILL"] != "no" || !strings.Contains(fields["ExecStart"], "path="+entry+" ;") {
		return 0
	}
	// A restart coordinator must outlive the unit being replaced.
	group := fields["ControlGroup"]
	self, readErr := os.ReadFile("/proc/self/cgroup")
	if readErr != nil || group == "" || strings.Contains(string(self), group) {
		return 0
	}
	proc := "/proc/" + strconv.Itoa(id)
	actual, e := os.Readlink(proc + "/exe")
	cmd, err := os.ReadFile(proc + "/cmdline")
	if e != nil || err != nil || actual != entryResolved(entry) || string(cmd) != entry+"\x00serve\x00--quiet\x00" {
		return 0
	}
	return id
}
func runningVersion(entry string) string {
	peer, err := serviceConn(entry)
	if err != nil {
		return ""
	}
	defer peer.Close()
	if _, err := serviceRequest(peer, "idle", newTransaction(), version); err != nil {
		return ""
	}
	return version
}

// Only the current service's matching sibling may query its local socket.
// An old coordinator can instead verify the new helper's read-only report.
func validProbe(raw []byte, v string) bool {
	var res result
	return json.Unmarshal(raw, &res) == nil && res.State == "status" && res.Disk == v && res.Current == v && res.Running == v
}
func startService(entry, v string) bool {
	exe := entryResolved(entry)
	if exe == "" || filepath.Base(filepath.Dir(exe)) != v {
		return false
	}
	helper := filepath.Join(filepath.Dir(exe), "avora-updater")
	if _, e := unit("start"); e != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		raw, err := exec.CommandContext(ctx, helper, "status", "--json").Output()
		if err == nil && validProbe(raw, v) {
			return true
		}
		time.Sleep(250 * time.Millisecond)
	}
	return false
}
func serviceConn(entry string) (*net.UnixConn, error) {
	root, _ := paths()
	id := unitPID(entry)
	if id == 0 {
		return nil, external
	}
	con, e := net.DialTimeout("unix", filepath.Join(root, "update.sock"), 2*time.Second)
	if e != nil {
		return nil, external
	}
	c := con.(*net.UnixConn)
	raw, e := c.SyscallConn()
	ok := false
	if e == nil {
		e = raw.Control(func(fd uintptr) {
			cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
			ok = err == nil && int(cred.Pid) == id && int(cred.Uid) == os.Getuid()
		})
	}
	if e != nil || !ok {
		c.Close()
		return nil, external
	}
	return c, nil
}
func newTransaction() string {
	var nonce [16]byte
	rand.Read(nonce[:])
	return fmt.Sprintf("%x", nonce)
}
func serviceRequest(c net.Conn, op, transaction, v string) (bool, error) {
	config, e := os.UserConfigDir()
	if e != nil {
		return false, external
	}
	wait := 90 * time.Second
	if op == "idle" {
		wait = 3 * time.Second
	}
	if c.SetDeadline(time.Now().Add(wait)) != nil {
		return false, busy
	}
	if json.NewEncoder(c).Encode(map[string]string{"action": op, "transaction": transaction}) != nil {
		return false, busy
	}
	var msg struct {
		Ready, OK     bool
		Version, Data string
	}
	if json.NewDecoder(c).Decode(&msg) != nil || !msg.OK || msg.Version != v || msg.Data != filepath.Join(config, "avora") {
		return false, busy
	}
	return msg.Ready, nil
}
func quiesce(ctx context.Context, root, entry string, o options, check, record func() error) (bool, error) {
	release, e := lock(filepath.Join(root, "runtime.lock"))
	if e == nil {
		release()
		return false, nil
	}
	if unitPID(entry) == 0 {
		return false, external
	}
	if !o.service {
		return false, problem("confirmation_required")
	}
	c, e := serviceConn(entry)
	if e != nil {
		return false, e
	}
	defer c.Close()
	transaction := newTransaction()
	ask := func(op string) (bool, error) { return serviceRequest(c, op, transaction, version) }
	if o.idle {
		for idle := 0; idle < 15; {
			ready, e := ask("idle")
			if e != nil || ctx.Err() != nil {
				return false, busy
			}
			if ready {
				idle++
			} else {
				idle = 0
			}
			time.Sleep(time.Second)
		}
	}
	ready, e := ask("prepare_update")
	if !o.idle && !ready {
		return false, busy
	}
	until := time.Now().Add(10 * time.Minute)
	for !ready && e == nil && ctx.Err() == nil && time.Now().Before(until) {
		time.Sleep(time.Second)
		ready, e = ask("update_readiness")
	}
	if !ready || e != nil {
		return false, busy
	}
	if e = check(); e != nil {
		return false, e
	}
	if ctx.Err() != nil || time.Now().After(until) || unitPID(entry) == 0 || record() != nil {
		return false, busy
	}
	if ok, e := ask("commit_update_stop"); !ok || e != nil {
		return false, manual
	}
	// A clean, voluntary exit only. No signals or systemctl stop timeouts.
	for range 60 {
		state, e := unit("show", "--property=ActiveState", "--value")
		if e == nil && strings.TrimSpace(state) == "inactive" {
			return true, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false, manual
}
