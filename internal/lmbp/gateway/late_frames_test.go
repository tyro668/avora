package gateway

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/lmbp"
)

// Review7 #1: the gateway ends tasks locally (here: the HTTP client goes
// away) while the device is still streaming. The device's late frames,
// including its terminal frame, must be ACKed so its flow credit comes
// back; after N cancels the device's window is empty again.
func TestLocalCancelsReleaseDeviceCredit(t *testing.T) {
	r := newRig(t, lmbp.Flow{TaskWindow: lmbp.DefaultTaskWindow, ConnWindow: lmbp.DefaultConnWindow}, 40, 20*time.Millisecond)
	// An empty outbox can precede the executor returning and enqueuing its
	// terminal frame. Wait for each task's terminal to be handled, not just sent.
	var handled sync.Map
	observe := func(in lmbp.Envelope) func() {
		if !isTerminal(in.Type) {
			return nil
		}
		return func() { handled.Store(in.TaskID, true) }
	}
	deviceDataHook.Store(&observe)
	defer deviceDataHook.Store(nil)
	const count = 6
	for i := 0; i < count; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		req := r.req("POST", "/v1/chat/completions", map[string]any{"model": r.model("slow"), "stream": true,
			"messages": []map[string]string{{"role": "user", "content": "go"}}}, nil).WithContext(ctx)
		resp, err := httpc.Do(req)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		streaming := readFirstSlowDelta(resp.Body)
		cancel()
		resp.Body.Close()
		if !streaming {
			t.Fatalf("task %d: missing first device delta (%s)", i, resp.Status)
		}
	}
	r.g.mu.Lock()
	ds := r.g.devs[r.devID]
	r.g.mu.Unlock()
	if ds == nil {
		t.Fatal("device disappeared")
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		finished := 0
		r.exec.runs.Range(func(id, _ any) bool {
			if _, ok := handled.Load(id); ok {
				finished++
			}
			return true
		})
		ds.mu.Lock()
		pending := len(ds.reclaimed)
		ds.mu.Unlock()
		f, b := r.dev.OutboxUsage()
		if finished == count && pending == 0 && f == 0 && b == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("terminals handled %d/%d, %d late-frame records, %d frames / %d bytes unacked", finished, count, pending, f, b)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
