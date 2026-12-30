package main

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestServiceHealthRequiresMatchingPeer(t *testing.T) {
	base, e := os.UserConfigDir()
	must(t, e)
	for _, tt := range []struct {
		version, dir string
		valid        bool
	}{
		{"2.10.0", filepath.Join(base, "avora"), true},
		{"2.9.0", filepath.Join(base, "avora"), false},
		{"2.10.0", filepath.Join(base, "other"), false},
	} {
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			var req map[string]string
			if json.NewDecoder(b).Decode(&req) != nil || req["action"] != "idle" || len(req["transaction"]) != 32 {
				return
			}
			_ = json.NewEncoder(b).Encode(map[string]any{"ok": true, "ready": false, "version": tt.version, "data": tt.dir})
		}()
		ready, e := serviceRequest(a, "idle", newTransaction(), "2.10.0")
		a.Close()
		// Active tasks need not make a healthy replacement fail its startup probe.
		if (e == nil) != tt.valid || ready {
			t.Fatal(tt, e)
		}
	}
}

func TestProbeRequiresRunningTarget(t *testing.T) {
	for _, tt := range []struct {
		current, disk, running string
		ok                     bool
	}{
		{"2.9.0", "2.10.0", "2.10.0", false},
		{"2.10.0", "2.9.0", "2.10.0", false},
		{"2.10.0", "2.10.0", "2.9.0", false},
		{"2.10.0", "2.10.0", "", false},
		{"2.10.0", "2.10.0", "2.10.0", true},
	} {
		data, e := json.Marshal(result{Current: tt.current, Disk: tt.disk, Running: tt.running, State: "status"})
		must(t, e)
		if validProbe(data, "2.10.0") != tt.ok {
			t.Fatal(tt)
		}
	}
}
