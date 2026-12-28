package gateway

import (
	"github.com/tyro668/avora/internal/lmbp"
	"testing"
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
