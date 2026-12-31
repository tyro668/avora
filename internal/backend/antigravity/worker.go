package antigravity

import (
	"context"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/acp"
)

type lease struct {
	*acp.Lease
	session
	catalog []backend.ModelInfo
}

func (a *Adapter) open(ctx context.Context, pool *acp.Pool, progress func(backend.ConnectionPhase)) (*lease, error) {
	var l lease
	_, err := pool.Acquire(ctx, progress, "antigravity", a.start, l.create)
	if err != nil {
		return nil, err
	}
	return &l, nil
}

func (l *lease) create(ctx context.Context, conn *acp.Lease) error {
	l.Lease = conn
	l.session = session{}
	l.Notify = (*turn)(nil).notify
	if err := writeInferenceAgent(l.Dir); err != nil {
		return err
	}
	if err := l.Call(ctx, "session/new", map[string]any{"cwd": l.Dir, "mcpServers": []any{}}, &l.session); err != nil {
		return err
	}
	l.ID = l.SessionID
	var err error
	l.catalog, err = parseCatalog(l.Models.Available, l.Images)
	return err
}
