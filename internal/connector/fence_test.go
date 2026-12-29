package connector

import (
	"context"
	"testing"
	"time"
)

func TestRemoveCannotLiftFence(t *testing.T) {
	l := &link{}
	x := &Connector{links: map[string]*link{"test": l}}
	x.Fence("test")
	if err := x.BeginRemove("test"); err != nil {
		t.Fatal(err)
	}
	x.AbortRemove("test")
	if l.active() || !x.Closing("test") {
		t.Fatal("fenced link serving again")
	}
}
func TestShutdownStopsHealth(t *testing.T) {
	x := &Connector{live: newLiveTaskHub()}
	x.Start(context.Background())
	done := make(chan struct{})
	go func() { x.Shutdown(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("probe did not exit")
	}
	if x.base.Err() == nil {
		t.Fatal("base not cancelled")
	}
}
func TestIdleHubErasesFinishedPreviews(t *testing.T) {
	h := newLiveTaskHub()
	defer h.shutdown()
	h.ttl = 10 * time.Millisecond
	for _, key := range []string{"live", "done"} {
		h.start(key, key, "", "", "", "", "", "")
	}
	h.finish("done", nil, nil, 0)
	until := time.Now().Add(time.Second)
	for {
		time.Sleep(5 * time.Millisecond)
		h.mu.Lock()
		n := len(h.tasks)
		ok := h.tasks["live"] != nil
		h.mu.Unlock()
		if n == 1 && ok {
			return
		}
		if time.Now().After(until) {
			t.Fatal("idle preview not erased")
		}
	}
}
