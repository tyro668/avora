package antigravity

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/cliruntime"
)

const idleTimeout = 2 * time.Minute

type idleServer struct {
	server *server
	timer  *time.Timer
}

func (a *Adapter) take() *server {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.idle == nil {
		return nil
	}
	idle := a.idle
	a.idle = nil
	idle.timer.Stop()
	return idle.server
}

func (a *Adapter) park(s *server) {
	a.mu.Lock()
	if a.closed || a.idle != nil {
		a.mu.Unlock()
		s.close()
		return
	}
	idle := &idleServer{server: s}
	a.idle = idle
	idle.timer = time.AfterFunc(idleTimeout, func() {
		a.mu.Lock()
		// An expired timer may have been queued before a new lease.
		if a.idle != idle {
			a.mu.Unlock()
			return
		}
		a.idle = nil
		a.mu.Unlock()
		s.close()
	})
	a.mu.Unlock()
}

func (a *Adapter) Close() {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	if s := a.take(); s != nil {
		s.close()
	}
}

type lease struct {
	*server
	session
	dir     string
	catalog []backend.ModelInfo
}

// The process may be warm, but session IDs, task directories and model
// catalogs are always new. No task can resume another tenant's conversation.
func (a *Adapter) open(ctx context.Context, s *server) (*lease, error) {
	if s == nil {
		var err error
		s, err = a.start(ctx)
		if err != nil {
			return nil, err
		}
	}
	dir, err := cliruntime.Workspace("antigravity-turn")
	if err != nil {
		s.close()
		return nil, err
	}
	l := &lease{server: s, dir: dir}
	if err = l.create(ctx); err != nil {
		l.discard()
		return nil, err
	}
	return l, nil
}

func (l *lease) create(ctx context.Context) error {
	if err := writeInferenceAgent(l.dir); err != nil {
		return err
	}
	if err := l.call(ctx, "session/new", map[string]any{"cwd": l.dir, "mcpServers": []any{}}, &l.session, nil); err != nil {
		return err
	}
	if l.ID == "" {
		return backend.Failure("PROTOCOL_MISMATCH")
	}
	var err error
	l.catalog, err = parseCatalog(l.Models.Available, l.images)
	return err
}

func (a *Adapter) acquire(ctx context.Context, progress func(backend.ConnectionPhase)) (*lease, error) {
	if progress != nil {
		progress(backend.Connecting)
	}
	if s := a.take(); s != nil {
		l, err := a.open(ctx, s)
		// Retry only a broken pipe during session/new. Never replay a prompt.
		disconnected := errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.ErrClosedPipe)
		if !disconnected || ctx.Err() != nil {
			return l, err
		}
		if progress != nil {
			progress(backend.Retrying)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return a.open(ctx, nil)
}

func (l *lease) discard() {
	l.close()
	_ = os.RemoveAll(l.dir)
}

// Close failure invalidates this process, but cannot undo a delivered answer.
func (l *lease) release(reuse bool) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := l.call(ctx, "session/close", map[string]string{"sessionId": l.ID}, &struct{}{}, nil)
	if !reuse || err != nil {
		l.discard()
		return false
	}
	if os.RemoveAll(l.dir) != nil {
		l.close()
		return false
	}
	return true
}
