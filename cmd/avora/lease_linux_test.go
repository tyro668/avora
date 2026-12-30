package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/native"
)

// A real kernel and SO_PEERCRED on both ends, without relying on systemd.
func TestLocalUpdateLease(t *testing.T) {
	dir := t.TempDir()
	if _, e := envelope(native.Start(mustJSON(map[string]string{"data_dir": dir}))); e != nil {
		t.Fatal(e)
	}
	defer native.Call(`{"action":"stop"}`)
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(t.TempDir(), "u"), Net: "unix"})
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	transact := func(expected string, index int, commit bool) bool {
		t.Helper()
		client, e := net.DialUnix("unix", nil, l.Addr().(*net.UnixAddr))
		if e != nil {
			t.Fatal(e)
		}
		defer client.Close()
		conn, e := l.AcceptUnix()
		if e != nil {
			t.Fatal(e)
		}
		finished := make(chan bool, 1)
		go func() { defer conn.Close(); finished <- lease(conn, expected, dir) }()
		if expected == exe {
			_ = client.SetDeadline(time.Now().Add(5 * time.Second))
			sequence := []string{"idle", "prepare_update", "update_readiness"}
			if commit {
				sequence = append(sequence, "commit_update_stop")
			}
			for _, op := range sequence {
				msg := map[string]string{"action": op, "transaction": fmt.Sprintf("%032x", index)}
				if err := json.NewEncoder(client).Encode(msg); err != nil {
					t.Fatal(err)
				}
				var got struct {
					OK, Ready bool
					Data      string
				}
				if e := json.NewDecoder(client).Decode(&got); e != nil || !got.OK || !got.Ready || got.Data != dir {
					t.Fatalf("%s: %v %#v", op, e, got)
				}
			}
		}
		_ = client.CloseWrite()
		select {
		case ok := <-finished:
			return ok
		case <-time.After(5 * time.Second):
			t.Fatal("lease not released")
			return false
		}
	}
	if transact(exe+".other", 1, false) {
		t.Fatal("wrong helper")
	}
	if transact(exe, 2, false) {
		t.Fatal("disconnect committed")
	}
	if !transact(exe, 3, true) {
		t.Fatal("could not obtain new lease after disconnect")
	}
}
