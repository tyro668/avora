package gateway

import (
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/tyro668/avora/internal/lmbp"
)

func TestDisconnectRequiresOwnerAndGeneration(t *testing.T) {
	g := &Gateway{devs: map[string]*dstate{}}
	current := &dstate{deviceID: "same", out: lmbp.NewOutbox(), gen: 2, ready: true}
	g.devs["same"] = current
	old := &dstate{deviceID: "same", out: lmbp.NewOutbox(), gen: 2, dropped: true}
	g.disconnected(old, 2)
	g.disconnected(current, 1)
	if g.devs["same"] != current || !current.ready || current.dropped {
		t.Fatal("replacement removed")
	}
	g.disconnected(current, 2)
	if g.devs["same"] != nil || !current.dropped || current.ready {
		t.Fatal("owner failed to clean up")
	}
}

func TestPostWelcomeRoutingWaitsForSender(t *testing.T) {
	// A requester scheduled after the peer received welcome but before
	// AttachOwned must see the new owner, not a transient offline error.
	ch := make(chan struct{})
	ds := &dstate{conn: &websocket.Conn{}, activating: ch}
	result := make(chan bool, 1)
	go func() { result <- ds.connected() }()
	select {
	case <-result:
		t.Fatal("returned before activation")
	case <-time.After(15 * time.Millisecond):
	}
	ds.mu.Lock()
	ds.ready = true
	ds.activating = nil
	ds.mu.Unlock()
	close(ch)
	select {
	case online := <-result:
		if !online {
			t.Fatal("new session offline")
		}
	case <-time.After(time.Second):
		t.Fatal("activation blocked")
	}
}
