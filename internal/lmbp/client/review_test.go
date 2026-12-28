package client

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/lmbp"
)

func TestDropOrphanedStream(t *testing.T) {
	for _, finished := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		task := &ctask{id: "orphan", started: true, finished: finished, cancel: cancel}
		c := &Client{tasks: map[string]*ctask{task.id: task}, out: lmbp.NewOutbox(), in: lmbp.NewInbound(nil)}
		c.cancelTask(task.id, "unknown_task")
		if len(c.tasks) != 0 || ctx.Err() == nil {
			t.Fatal("orphan retained")
		}
		cancel()
	}
}

func TestAbortStillSendsTerminalAndReclaims(t *testing.T) {
	for _, reason := range []string{"protocol_error", "internal_error", "client_disconnected"} {
		t.Run(reason, func(t *testing.T) {
			out := lmbp.NewOutbox()
			sent := make(chan []byte, 2)
			out.Attach(func(raw []byte) error { sent <- raw; return nil })
			task := &ctask{id: "collecting", out: out}
			c := &Client{tasks: map[string]*ctask{task.id: task}, out: out, in: lmbp.NewInbound(nil)}
			c.cancelTask(task.id, reason)
			select {
			case data := <-sent:
				var env lmbp.Envelope
				var body lmbp.ErrorBody
				if json.Unmarshal(data, &env) != nil || env.Type != lmbp.TypeTaskError || json.Unmarshal(env.Data, &body) != nil || body.Code != lmbp.ErrCancelled {
					t.Fatal("missing cancellation terminal")
				}
			case <-time.After(time.Second):
				t.Fatal("no terminal")
			}
			deadline := time.Now().Add(time.Second)
			for {
				c.mu.Lock()
				terminal := task.terminal
				retained := c.tasks[task.id] != nil
				c.mu.Unlock()
				if terminal {
					if retained != (reason == "client_disconnected") {
						t.Fatal("unexpected ACK wait", retained)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("terminal never flushed")
				}
				time.Sleep(time.Millisecond)
			}
			c.onAck(task.id, 1)
			if n, _ := out.Usage(); n != 0 {
				t.Fatal("credit retained")
			}
		})
	}
}

func TestBoundedDocument(t *testing.T) {
	for _, s := range []string{`{} {}`, `{"k":1,"k":1}`, `{}` + strings.Repeat(" ", 256<<10)} {
		var d Discovery
		if err := readDocument(strings.NewReader(s), &d); err == nil {
			t.Fatal("invalid discovery")
		}
	}
}
