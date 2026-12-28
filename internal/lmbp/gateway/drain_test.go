package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/lmbp"
	"github.com/tyro668/avora/internal/lmbp/store"
)

// A legacy device relies on D1/D2 even after a rejected delta. Exercise the
// actual wire (not the new client's fallback timer) and the resume cursor.
func TestRejectedDeltaDrainsOnlyLaterFrames(t *testing.T) {
	r, fs := persistRig(t)
	r.stop()
	<-r.done
	dev := r.rawHello(t, "")
	waitOnline(t, r)
	next := func() lmbp.Envelope {
		t.Helper()
		for {
			select {
			case e, ok := <-dev.frames:
				if !ok {
					t.Fatal("connection closed")
				}
				if e.TaskID != "" {
					return e
				}
			case <-time.After(3 * time.Second):
				t.Fatal("no task frame")
			}
		}
	}
	for _, kind := range []string{"invalid", "write"} {
		t.Run(kind, func(t *testing.T) {
			data := `{"text":"rejected"}`
			if kind == "write" {
				fs.failEventSeq.Store(1)
			} else {
				data = `{"tool_calls":[{"index":128,"function":{"arguments":"x"}}]}`
			}
			done := make(chan result, 1)
			go func() { done <- idemChat(t, r, "echo", "hello", kind) }()
			run := next()
			if run.Type != lmbp.TypeTaskRun {
				t.Fatalf("want run, got %s", run.Type)
			}
			id := run.TaskID
			send := func(typ string, seq int64, b string) {
				t.Helper()
				if err := dev.c.WriteJSON(lmbp.Envelope{V: lmbp.Version, TaskID: id, Type: typ, Seq: seq, Data: json.RawMessage(b)}); err != nil {
					t.Fatal(err)
				}
			}
			send(lmbp.TypeTaskDelta, 1, data)
			if e := next(); e.Type != lmbp.TypeTaskCancel {
				t.Fatalf("rejected seq ACKed: %s", e.Type)
			}
			if v := <-done; v.code != 502 || v.task != id || errCodeOf([]byte(v.body)) != lmbp.ErrInternal {
				t.Fatalf("unexpected outcome: %+v", v)
			}
			send(lmbp.TypeTaskDelta, 1, data) // duplicate, also not eligible for drain ACK
			send(lmbp.TypeTaskDelta, 2, `{"text":"late"}`)
			send(lmbp.TypeTaskError, 3, `{"code":"CANCELLED","message":"cancelled"}`)
			send(lmbp.TypeTaskDelta, 4, `{"text":"after terminal"}`)
			for _, seq := range []int64{2, 3} {
				e := next()
				var ack lmbp.TaskAck
				if e.TaskID != id || e.Type != lmbp.TypeTaskAck || json.Unmarshal(e.Data, &ack) != nil || ack.Seq != seq {
					t.Fatalf("want cleanup ACK %d, got %s %s", seq, e.Type, e.Data)
				}
			}
			if e := next(); e.Type != lmbp.TypeTaskCancel || !strings.Contains(string(e.Data), "unknown_task") {
				t.Fatalf("not forgotten: %s", e.Type)
			}
			if r.taskAcked(t, id) != 0 {
				t.Fatal("cleanup advanced delivery cursor")
			}
			evs, err := r.g.cfg.Store.ListEvents(context.Background(), id)
			if err != nil || len(evs) != 1 || evs[0].Kind != lmbp.TypeTaskError {
				t.Fatalf("unexpected stored events: %d %v", len(evs), err)
			}
		})
	}
}

func TestRunningWriteFailureStableOnRetryAndRestart(t *testing.T) {
	r := newRigWith(t, lmbp.Flow{}, 0, 0, func(s store.Store) store.Store { return failRunningStore{s} })
	var first, firstBody string
	check := func(url string) {
		t.Helper()
		code, id, body := termChat(t, url, "start-failed", "hello")
		if first == "" {
			first, firstBody = id, body
		}
		if body != firstBody || id == "" || id != first || code != 500 || errCodeOf([]byte(body)) != lmbp.ErrInternal || strings.Contains(body, "_gateway_") || r.exec.count(id) != 0 {
			t.Fatalf("status=%d task=%q body=%s", code, id, body)
		}
	}
	check(r.srv.URL)
	check(r.srv.URL)
	db, err := store.OpenSQLite(r.dbPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g, err := New(Config{Store: db})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(g.Handler())
	defer srv.Close()
	check(srv.URL)
	if checkSingleTerminal(t, db, first) != lmbp.TypeTaskError {
		t.Fatal("expected terminal error")
	}
}

func TestAnthropicRunningWriteFailure(t *testing.T) {
	r := newRigWith(t, lmbp.Flow{}, 0, 0, func(s store.Store) store.Store { return failRunningStore{s} })
	var first string
	check := func(host string) {
		t.Helper()
		req := r.req("POST", "/v1/messages", map[string]any{"model": "echo", "messages": user("hi"), "max_tokens": 16}, nil)
		req.URL.Host = host
		req.Header.Set("Idempotency-Key", "start-failed-messages")
		resp := doReq(t, req)
		id := resp.Header.Get("X-Task-Id")
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if first == "" {
			first = id
		}
		var failure struct {
			Error struct {
				Code string `json:"lmbp_code"`
			}
		}
		if err != nil || json.Unmarshal(body, &failure) != nil || id == "" || id != first || resp.StatusCode != 500 || failure.Error.Code != lmbp.ErrInternal || strings.Contains(string(body), "_gateway_") || r.exec.count(id) != 0 {
			t.Fatalf("status=%d task=%q body=%s err=%v", resp.StatusCode, id, body, err)
		}
	}

	check(r.srv.Listener.Addr().String())
	check(r.srv.Listener.Addr().String())
	db, err := store.OpenSQLite(r.dbPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g, err := New(Config{Store: db})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(g.Handler())
	defer srv.Close()
	check(srv.Listener.Addr().String())
	if checkSingleTerminal(t, db, first) != lmbp.TypeTaskError {
		t.Fatal("expected terminal error")
	}
}
