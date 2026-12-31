package antigravity

import (
	"context"
	"encoding/json"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/acp"
)

func (a *Adapter) start(ctx context.Context) (*acp.Server, error) {
	w, cleanup, err := a.prepareWorkspace()
	if err != nil {
		return nil, err
	}
	if err := writeInferenceAgent(w.Dir); err != nil {
		cleanup()
		return nil, err
	}
	cmd := w.command("acp", "--stdio", "--agent", agentName, "--sandbox", "--disable-telemetry")
	return acp.Start(ctx, cmd, cleanup, func(h acp.Hello) bool {
		return h.AgentInfo.Name == "Antigravity ACP Server"
	})
}

func (t *turn) notify(method string, params json.RawMessage) error {
	if method != "session/update" {
		return backend.Failure("PROTOCOL_MISMATCH")
	}
	return t.update(params)
}
