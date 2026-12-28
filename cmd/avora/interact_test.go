//go:build !windows

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/control"
)

// One request per connection simulates the idle connection having expired
// while the user was reading the consent prompt or selecting models.
func TestPairAcrossIdleClose(t *testing.T) {
	for _, tc := range []struct {
		name, input, actions string
		success              bool
	}{
		{"approve", "y\ns/m\n", "pair_prepare pair_approve pair_status", true},
		{"deny", "n\n", "pair_prepare pair_deny", false},
		{"timeout", "y\ns/m\n", "pair_prepare pair_approve pair_status pair_cancel", false},
		{"failed-approval", "y\ns/m\n", "pair_prepare pair_approve pair_cancel", false},
		{"missing-id", "y\ns/m\n", "pair_prepare", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := os.MkdirTemp("", "pair-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(d)
			l, err := control.Listen(d)
			if err != nil {
				t.Fatal(err)
			}
			var actions []string
			done := make(chan struct{})
			go func() {
				defer close(done)
				for {
					conn, err := l.Accept()
					if err != nil {
						return
					}
					_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
					var r struct {
						Action string
						PairID string `json:"pair_id"`
						Allow  []string
					}
					if err = json.NewDecoder(bufio.NewReader(conn)).Decode(&r); err != nil {
						conn.Close()
						return
					}
					actions = append(actions, r.Action)
					if r.Action != "pair_prepare" && r.PairID != "original" {
						t.Error("lost pairing ID")
					}
					reply := `{"ok":true,"data":{}}`
					switch r.Action {
					case "pair_prepare":
						if tc.name != "missing-id" {
							reply = `{"ok":true,"data":{"pair_id":"original"}}`
						}
					case "pair_approve":
						if strings.Join(r.Allow, ",") != "s/m" {
							t.Error("wrong model")
						}
						if tc.name == "failed-approval" {
							reply = `{"ok":false,"error":"failed"}`
						}
					case "pair_status":
						if tc.success {
							reply = `{"ok":true,"data":{"state":"paired"}}`
						}
					}
					fmt.Fprintln(conn, reply)
					conn.Close()
				}
			}()
			oldin, oldout := stdin, stdout
			defer func() { stdin, stdout = oldin, oldout }()
			stdin, stdout = strings.NewReader(tc.input), io.Discard
			err = pairCmd([]string{"https://example.invalid", "--data-dir", d, "--timeout", "50ms"})
			l.Close()
			<-done
			if (err == nil) != tc.success || strings.Join(actions, " ") != tc.actions {
				t.Fatalf("%v, err=%v", actions, err)
			}
		})
	}
}

func TestServePreflightBeforeKernel(t *testing.T) {
	d := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(d, alias); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{alias, d} {
		if p == d {
			if err := os.Chmod(d, 0755); err != nil {
				t.Fatal(err)
			}
		}
		if err := serveCmd([]string{"--data-dir", p}); err == nil || !strings.Contains(err.Error(), "0700") {
			t.Fatalf("%s: %v", p, err)
		}
		entries, err := os.ReadDir(d)
		if err != nil || len(entries) != 0 {
			t.Fatalf("wrote kernel files %v %v", entries, err)
		}
		if info, err := os.Stat(d); err != nil || p == d && info.Mode().Perm() != 0755 {
			t.Fatal("unexpected permissions change")
		}
	}
}
