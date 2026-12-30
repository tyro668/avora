package client

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/lmbp"
)

type drainExec struct {
	gate   *DrainGate
	called chan bool
}

func (*drainExec) Models() []string { return []string{"m"} }
func (d *drainExec) Execute(ctx context.Context, _ lmbp.TaskRun, _ func(lmbp.TaskDelta) error) (*lmbp.TaskDone, *lmbp.ErrorBody) {
	session, valid := d.gate.Permit(ctx)
	d.called <- session && valid
	return &lmbp.TaskDone{FinishReason: "stop"}, nil
}

func drainClient(t *testing.T, g *DrainGate) (*Client, ed25519.PrivateKey, <-chan lmbp.Envelope) {
	t.Helper()
	pub, key, _ := ed25519.GenerateKey(nil)
	_, dev, _ := ed25519.GenerateKey(nil)
	const u = "http://127.0.0.1:1"
	c, err := New(Config{Drain: g, Executor: &drainExec{g, make(chan bool, 2)}}, Identity{GatewayURL: u, Tenant: "acme", DeviceID: "dev_1", PrivateKey: lmbp.B64(dev), GatewayKey: lmbp.B64(pub), Issuer: u, Audience: lmbp.TokenAudience(u, "acme")})
	if err != nil {
		t.Fatal(err)
	}
	frames := make(chan lmbp.Envelope, 8)
	c.out.SetFlow(nil)
	c.out.Attach(func(b []byte) error {
		var e lmbp.Envelope
		if err := json.Unmarshal(b, &e); err != nil {
			return err
		}
		frames <- e
		return nil
	})
	return c, key, frames
}

func drainFrame(t *testing.T, frames <-chan lmbp.Envelope) lmbp.Envelope {
	t.Helper()
	select {
	case f := <-frames:
		return f
	case <-time.After(3 * time.Second):
		t.Fatal("no frame")
	}
	return lmbp.Envelope{}
}

func waitGate(t *testing.T, g *DrainGate, active, pending int) {
	t.Helper()
	end := time.Now().Add(3 * time.Second)
	for {
		a, p, ok := g.Check(false)
		if !ok || time.Now().After(end) {
			t.Fatalf("active=%d pending=%d safe=%t", a, p, ok)
		}
		if a == active && p == pending {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// Two sessions may use the same task ID. A permit from before Begin survives
// blob collection; even a busy rejection on the other session owes an ACK.
func TestDrainInputAndBusyAcrossSessions(t *testing.T) {
	g := new(DrainGate)
	a, key, fa := drainClient(t, g)
	b, _, fb := drainClient(t, g)
	data := []byte("x")
	digest := sha256.Sum256(data)
	run := lmbp.TaskRun{TaskID: "task_1", DeviceID: a.DeviceID(), Model: "m", Nonce: "n", Iat: time.Now().Unix(), Exp: time.Now().Add(time.Minute).Unix(), Blobs: []lmbp.BlobRef{{ID: "b", Size: 1, MediaType: "image/png", SHA256: lmbp.B64(digest[:])}}}
	env := lmbp.Envelope{Type: lmbp.TypeTaskRun, TaskID: run.TaskID, JWS: lmbp.SignTaskRun(key, "", run)}
	if _, err := lmbp.VerifyTaskRun(a.gw, env.TaskID, env.JWS); err != nil {
		t.Fatal(err)
	}
	a.onRun(env)
	g.Begin()
	waitGate(t, g, 1, 0)
	b.onRun(env)
	busy := drainFrame(t, fb)
	var fail lmbp.ErrorBody
	if busy.Type != lmbp.TypeTaskError || json.Unmarshal(busy.Data, &fail) != nil || fail.Code != lmbp.ErrDeviceBusy || !fail.Retryable {
		t.Fatalf("unexpected rejection: %s", busy.Data)
	}
	waitGate(t, g, 1, 1)
	chunk, _ := json.Marshal(lmbp.BlobChunk{BlobID: "b", Data: lmbp.B64(data)})
	a.onChunk(lmbp.Envelope{TaskID: run.TaskID, Data: chunk})
	done := drainFrame(t, fa)
	if done.Type != lmbp.TypeTaskDone || !<-a.cfg.Executor.(*drainExec).called {
		t.Fatalf("missing original permit: %s", done.Data)
	}
	waitGate(t, g, 0, 2)
	a.onAck(run.TaskID, done.Seq)
	waitGate(t, g, 0, 1)
	b.onAck(run.TaskID, busy.Seq)
	waitGate(t, g, 0, 0)
	if a, p, ok := g.Check(true); !ok || a+p != 0 {
		t.Fatal("seal")
	}
	if b.onRun(lmbp.Envelope{TaskID: "after"}) {
		t.Fatal("new task accepted after seal")
	}
}

func TestDrainGapBeforeTerminalAndFinalAck(t *testing.T) {
	g := new(DrainGate)
	c, _, frames := drainClient(t, g)
	tk := &ctask{id: "task_gap", out: c.out, started: true}
	c.tasks[tk.id] = tk
	g.register(tk)
	if _, err := c.out.SendFunc(context.Background(), tk.id, func(int64) lmbp.Envelope { return lmbp.Envelope{Type: lmbp.TypeTaskDelta} }); err != nil {
		t.Fatal(err)
	}
	delta := drainFrame(t, frames)
	entered, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	defer resume()
	hook := func(string) { close(entered); <-release }
	finishHook.Store(&hook)
	defer finishHook.Store(nil)
	c.finish(tk, &lmbp.TaskDone{FinishReason: "stop"}, nil)
	<-entered
	c.onAck(tk.id, delta.Seq)
	g.Begin()
	if a, p, safe := g.Check(true); !safe || a != 0 || p != 1 {
		t.Fatalf("gap %d %d %t", a, p, safe)
	}
	resume()
	terminal := drainFrame(t, frames)
	waitGate(t, g, 0, 1)
	c.onAck(tk.id, terminal.Seq)
	waitGate(t, g, 0, 0)
}

func TestDrainCannotForgetUnknownOutcome(t *testing.T) {
	for _, which := range []string{"reset", "cancel", "disconnect", "future_ack", "unknown", "abort"} {
		t.Run(which, func(t *testing.T) {
			g := new(DrainGate)
			c, _, frames := drainClient(t, g)
			tk := &ctask{id: "task_x", out: c.out}
			c.tasks[tk.id] = tk
			g.register(tk)
			failed := g.Begin()
			switch which {
			case "reset":
				c.mu.Lock()
				c.resetLocked()
				c.mu.Unlock()
			case "cancel":
				c.cancelTask(tk.id, "unknown_task")
			case "disconnect":
				g.failure(true)
			case "future_ack":
				c.onAck(tk.id, 10)
			case "unknown":
				c.finish(tk, nil, &lmbp.ErrorBody{Code: lmbp.ErrOutcomeUnknown})
				f := drainFrame(t, frames)
				c.onAck(tk.id, f.Seq)
			case "abort":
				c.abortTasks()
			}
			select {
			case <-failed:
			default:
				t.Fatal("no failure signal")
			}
			if _, _, ok := g.Check(true); ok {
				t.Fatal("lost outcome counted as safe")
			}
			g.Cancel()
			if busy, sealed := g.register(&ctask{}); busy || sealed {
				t.Fatal("admission stayed closed")
			}
		})
	}
}

func TestDrainSealRacesAdmission(t *testing.T) {
	for i := 0; i < 200; i++ {
		g := new(DrainGate)
		g.Begin()
		result := make(chan bool, 1)
		go func() { _, sealed := g.register(&ctask{}); result <- sealed }()
		a, p, ok := g.Check(true)
		if !ok || (<-result) != (a+p == 0) {
			t.Fatal("non-atomic seal")
		}
	}
}
