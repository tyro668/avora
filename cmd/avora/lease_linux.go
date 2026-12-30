package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/tyro668/avora/internal/native"
	"golang.org/x/sys/unix"
)

// This socket is separate from the public local control API. Only the exact
// sibling updater process may request a lease; disconnect cancels the lease.
func serveUpdates(ctx context.Context, exit context.CancelFunc, data string) {
	home, _ := os.UserHomeDir()
	root := filepath.Join(home, ".local/share/avora")
	exe, e := os.Executable()
	if standalone != "yes" || cliVersion == "" || e != nil || exe != filepath.Join(root, "versions", cliVersion, "avora") || data != defaultDataDir() {
		return
	}
	sock := filepath.Join(root, "update.sock")
	_ = os.Remove(sock)
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if e != nil {
		return
	}
	defer l.Close()
	done := context.AfterFunc(ctx, func() { l.Close() })
	defer done()
	for {
		c, e := l.AcceptUnix()
		if e != nil {
			return
		}
		stop := lease(c, filepath.Join(filepath.Dir(exe), "avora-updater"), data)
		c.Close()
		if stop {
			exit()
			return
		}
	}
}

var txnFormat = regexp.MustCompile(`^[0-9a-f]{32}$`)

func lease(c *net.UnixConn, expected, data string) bool {
	raw, e := c.SyscallConn()
	if e != nil {
		return false
	}
	ok := false
	if raw.Control(func(fd uintptr) {
		cred, e := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if e != nil || int(cred.Uid) != os.Getuid() {
			return
		}
		path, e := os.Readlink(fmt.Sprintf("/proc/%d/exe", cred.Pid))
		ok = e == nil && path == expected
	}) != nil || !ok {
		return false
	}
	decoder, encoder := json.NewDecoder(c), json.NewEncoder(c)
	id := ""
	committed := false
	defer func() {
		if id != "" && !committed {
			native.Call(mustJSON(map[string]string{"action": "cancel_update", "transaction": id}))
		}
	}()
	for {
		var req struct{ Action, Transaction string }
		_ = c.SetDeadline(time.Now().Add(100 * time.Second))
		if decoder.Decode(&req) != nil || !txnFormat.MatchString(req.Transaction) {
			return false
		}
		switch req.Action {
		case "idle":
			if id != "" {
				return false
			}
			req.Action = "status"
		case "prepare_update":
			if id != "" {
				return false
			}
			id = req.Transaction
		case "update_readiness", "commit_update_stop":
			if id != req.Transaction {
				return false
			}
		default:
			return false
		}
		raw, e := envelope(native.Call(mustJSON(map[string]string{"action": req.Action, "transaction": req.Transaction})))
		if e != nil {
			return false
		}
		var state struct {
			Ready   bool
			Running *int `json:"running_tasks"`
		}
		if json.Unmarshal(raw, &state) != nil {
			return false
		}
		if req.Action == "status" {
			state.Ready = state.Running != nil && *state.Running == 0
		}
		committed = req.Action == "commit_update_stop" && state.Ready
		e = encoder.Encode(map[string]any{"ok": true, "ready": state.Ready, "version": cliVersion, "data": data})
		if committed || e != nil {
			return committed
		}
	}
}
