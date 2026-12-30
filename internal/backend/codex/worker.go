package codex

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/tyro668/avora/internal/backend"
)

const idleTimeout = 2 * time.Minute

// Only the initialized stdio process is reusable. One request owns it
// exclusively from account/read through thread/unsubscribe.
type worker struct {
	*codexRPC
	reap   func()
	cancel context.CancelFunc
}

type idleWorker struct {
	worker *worker
	timer  *time.Timer
}

func (w *worker) close() {
	w.reap()
	w.cancel()
}

func (a *Adapter) take() *worker {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.idle == nil {
		return nil
	}
	idle := a.idle
	a.idle = nil
	idle.timer.Stop()
	return idle.worker
}

func (a *Adapter) park(w *worker) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.idle != nil {
		w.close()
		return
	}
	idle := &idleWorker{worker: w}
	a.idle = idle
	idle.timer = time.AfterFunc(idleTimeout, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		// A stopped timer may already be running. Never reap a new lease.
		if a.idle == idle {
			a.idle = nil
			w.close()
		}
	})
}

func (a *Adapter) Close() {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	if w := a.take(); w != nil {
		w.close()
	}
}

func (w *worker) unsubscribe() bool {
	w.stateMu.Lock()
	thread := w.threadID
	w.threadID, w.turnID = "", ""
	w.stateMu.Unlock()
	w.queued = nil
	// Cleanup failure must not replay an already delivered response.
	deadline := time.AfterFunc(time.Second, w.proc.Kill)
	raw, err := w.request("thread/unsubscribe", map[string]string{"threadId": thread})
	if !deadline.Stop() || err != nil {
		return false
	}
	var result struct{ Status string }
	return json.Unmarshal(raw, &result) == nil && result.Status == "unsubscribed"
}

// An idle process can exit independently. Only retry the read-only handshake,
// never thread/start or turn/start, even if no text has arrived yet.
func (a *Adapter) acquire(ctx context.Context, progress func(backend.ConnectionPhase)) (*worker, []backend.ModelInfo, func() bool, error) {
	if progress != nil {
		progress(backend.Connecting)
	}
	if w := a.take(); w != nil {
		stop := context.AfterFunc(ctx, w.cancel)
		models, err := w.accountAndCatalog()
		if err == nil {
			return w, models, stop, nil
		}
		stop()
		w.close()
		var failure backend.Failure
		if errors.As(err, &failure) {
			return nil, nil, nil, err
		}
		if ctx.Err() == nil && progress != nil {
			progress(backend.Retrying)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	path, err := resolveCodex(a.config.CodexBin)
	if err != nil {
		return nil, nil, nil, err
	}
	// Keep process lifetime independent of request deadlines. Detach the
	// cancellation hook before giving ownership back to the adapter.
	lifetime, cancel := context.WithCancel(context.Background())
	stop := context.AfterFunc(ctx, cancel)
	rpc, reap, err := startCodex(lifetime, path)
	if err != nil {
		stop()
		cancel()
		return nil, nil, nil, err
	}
	w := &worker{codexRPC: rpc, reap: reap, cancel: cancel}
	models, err := w.accountAndCatalog()
	if err != nil {
		stop()
		w.close()
		return nil, nil, nil, err
	}
	return w, models, stop, nil
}
