package acp

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/cliruntime"
)

const idleTimeout = 2 * time.Minute

// Pool keeps at most one idle process per configured backend. An active
// process belongs exclusively to one lease and is never multiplexed.
type Pool struct {
	mu     sync.Mutex
	idle   *idleServer
	closed bool
}

type idleServer struct {
	server *Server
	timer  *time.Timer
}

func (a *Pool) Idle() *Server {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.idle == nil {
		return nil
	}
	return a.idle.server
}

func (a *Pool) take() *Server {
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

func (a *Pool) park(s *Server) {
	a.mu.Lock()
	if a.closed || a.idle != nil {
		a.mu.Unlock()
		s.Close()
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
		s.Close()
	})
	a.mu.Unlock()
}

func (a *Pool) Close() {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	if s := a.take(); s != nil {
		s.Close()
	}
}

type Lease struct {
	*Server
	ID, Dir string
	pool    *Pool
}

type Startup func(context.Context) (*Server, error)
type Setup func(context.Context, *Lease) error

// Discover uses a short-lived process independent of active requests.
func Discover(ctx context.Context, name string, start Startup, setup Setup) (*Lease, error) {
	return (*Pool)(nil).Acquire(ctx, nil, name, start, setup)
}

// Only a broken pipe during setup is retryable. A prompt is never submitted twice.
func (p *Pool) Acquire(ctx context.Context, progress func(backend.ConnectionPhase), name string, start Startup, setup Setup) (*Lease, error) {
	if progress != nil {
		progress(backend.Connecting)
	}
	var s *Server
	if p != nil {
		s = p.take()
	}
	for {
		warm := s != nil
		if !warm {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			var err error
			s, err = start(ctx)
			if err != nil {
				return nil, err
			}
		}
		dir, err := cliruntime.Workspace(name + "-turn")
		if err != nil {
			s.Close()
			return nil, err
		}
		l := &Lease{Server: s, Dir: dir, pool: p}
		err = setup(ctx, l)
		if err == nil && l.ID == "" {
			err = backend.Failure("PROTOCOL_MISMATCH")
		}
		if err == nil {
			return l, nil
		}
		l.Discard()
		disconnected := errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.ErrClosedPipe)
		if !warm || !disconnected || ctx.Err() != nil {
			return nil, err
		}
		if progress != nil {
			progress(backend.Retrying)
		}
		s = nil
	}
}

func (l *Lease) Discard() {
	l.Close()
	_ = os.RemoveAll(l.Dir)
}

// Only a successful session/close makes a process eligible for reuse.
func (l *Lease) Release() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := l.Call(ctx, "session/close", map[string]string{"sessionId": l.ID}, &struct{}{})
	if err != nil || l.pool == nil || os.RemoveAll(l.Dir) != nil {
		l.Discard()
		return
	}
	l.Notify = nil
	l.pool.park(l.Server)
}
