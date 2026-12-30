package client

import (
	"context"
	"sync"
)

// DrainGate is shared by all sessions and reconnects of one connector.
// Lock order: connector or client -> gate, never the reverse. Registration
// and the final seal linearize under this lock, not via per-link snapshots.
// Its zero value is open. Standalone clients may omit the gate.
type DrainGate struct {
	mu     sync.Mutex
	tasks  map[*ctask]bool // pointer (not remote ID) is the permit; true until terminal ACK after finish
	resume chan struct{}
	failed chan struct{}
	unsafe bool
	sealed bool
}

// Begin closes admission. Loss of delivery evidence invalidates this entire
// generation; a retry requires cancellation and a fresh transaction.
func (g *DrainGate) Begin() <-chan struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.resume == nil {
		g.resume = make(chan struct{})
		g.failed = make(chan struct{})
		if g.unsafe {
			close(g.failed)
		}
	}
	return g.failed
}

func (g *DrainGate) Cancel() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.resume != nil && !g.sealed {
		close(g.resume)
		g.resume, g.failed, g.unsafe = nil, nil, false
	}
}

// Check optionally seals the empty ledger. Once sealed, even new rejection
// frames are forbidden; the transport may close without another ACK.
func (g *DrainGate) Check(seal bool) (active, pending int, safe bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, finished := range g.tasks {
		if finished {
			pending++
		} else {
			active++
		}
	}
	safe = g.resume != nil && !g.unsafe
	if seal && safe && len(g.tasks) == 0 {
		g.sealed = true
	}
	return
}

func (g *DrainGate) register(t *ctask) (busy, sealed bool) {
	if g == nil {
		return false, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.sealed {
		return true, true
	}
	if g.tasks == nil {
		g.tasks = make(map[*ctask]bool)
	}
	g.tasks[t] = false
	return g.resume != nil, false
}

type permitKey struct{}

// Permit distinguishes direct local execution from registered tasks that may
// only complete input collection after Begin. Forgotten permits are invalid.
func (g *DrainGate) Permit(ctx context.Context) (session, valid bool) {
	t, ok := ctx.Value(permitKey{}).(*ctask)
	if !ok {
		return false, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	pending, exists := g.tasks[t]
	return true, exists && !pending
}

func (g *DrainGate) pending(t *ctask) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.tasks[t]; ok {
		g.tasks[t] = true
	}
}

func (g *DrainGate) forget(t *ctask, acknowledged bool) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.tasks[t]; !ok {
		return
	}
	if !acknowledged {
		g.failLocked()
	}
	delete(g.tasks, t)
}

func (g *DrainGate) failLocked() {
	if !g.unsafe && !g.sealed {
		g.unsafe = true
		if g.failed != nil {
			close(g.failed)
		}
	}
}

func (g *DrainGate) failure(disconnected bool) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	// A past idle disconnect is harmless. Losing a live transport during a
	// drain aborts the transaction; normal resume still delivers work.
	if !disconnected || g.resume != nil {
		g.failLocked()
	}
}

// Hold fresh connections during drain, but let a session with existing
// work attempt protocol resume. New task.run frames still hit register.
func (c *Client) awaitAdmission(ctx context.Context) bool {
	g := c.cfg.Drain
	if g == nil {
		return true
	}
	c.mu.Lock()
	idle := len(c.tasks) == 0
	c.mu.Unlock()
	if !idle {
		return true
	}
	g.mu.Lock()
	resume := g.resume
	g.mu.Unlock()
	if resume == nil {
		return true
	}
	select {
	case <-resume:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}
