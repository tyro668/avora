package codex

import (
	"bytes"
	"context"
	"errors"
	"sync"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/lmbp"
)

type Adapter struct {
	config backend.Config
	mu     sync.Mutex
	idle   *idleWorker
	closed bool
}

func Definition() backend.Definition {
	return backend.Definition{
		Type: "codex_app_server", Name: "Codex", Label: "ChatGPT subscription", Short: "codex", Executable: "codex", LoginCommand: "codex login", Cloud: true,
		DefaultCapabilities: []string{lmbp.ModelCapTools}, TextToolHistory: true, VisionFromCatalog: true, InlineImagesOnly: true,
		Efforts: []string{"off", "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"}, EffortAliases: map[string]string{"off": "none"}, EffortPassthrough: true, DefaultConcurrency: 1, MaxConcurrency: 1,
		Validate: func(a *backend.Config, required bool) error {
			if len(a.Capabilities) > 0 {
				return errors.New("Codex model capabilities are detected from the CLI catalog")
			}
			if a.CodexBin == "" {
				a.CodexBin = "codex"
			}
			path, err := resolveCodex(a.CodexBin)
			if err != nil {
				if required {
					return err
				}
				return nil
			}
			a.CodexBin = path
			return nil
		},
		New: func(a backend.Config, _ backend.Dependencies) backend.Backend { return &Adapter{config: a} },
	}
}
func (a *Adapter) Models(ctx context.Context) ([]string, error) {
	return CodexModels(ctx, a.config.CodexBin)
}
func (a *Adapter) Catalog(ctx context.Context) ([]backend.ModelInfo, error) {
	return CodexCatalog(ctx, a.config.CodexBin)
}
func (a *Adapter) Probe(ctx context.Context) backend.Health { return Probe(ctx, a.config) }
func (a *Adapter) Execute(ctx context.Context, r lmbp.TaskRun, out *backend.Emitter) (resultDone *lmbp.TaskDone, resultErr error) {
	tools, err := backend.SelectClientTools(r, backend.FieldListToolArguments)
	if err != nil {
		return nil, err
	}
	w, models, detach, err := a.acquire(ctx, out.Connection)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	defer func() {
		reusable := resultDone != nil && resultErr == nil && ctx.Err() == nil && w.unsubscribe()
		if detach() && reusable && ctx.Err() == nil {
			a.park(w)
		} else {
			w.close()
		}
		if resultErr != nil && ctx.Err() != nil {
			resultErr = ctx.Err()
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var result bytes.Buffer
	emitText := out.Text
	if tools != nil {
		// A delta may contain only part of a call. Commit the batch after turn/completed.
		emitText = func(chunk string) error {
			out.PreviewRaw(chunk)
			_, err := result.WriteString(chunk)
			return err
		}
	}
	usage, err := w.runTurn(models, r.Model, r.Messages, a.config.ReasoningEffort, tools, emitText, out)
	if err != nil {
		return nil, err
	}
	done := &lmbp.TaskDone{FinishReason: "stop", Usage: usage}
	if tools != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return tools.Finish("Codex", result.Bytes(), done, out)
	}
	return done, nil
}

func (a *Adapter) LoginStatus(ctx context.Context) backend.LoginStatus {
	return backend.LoginFromModels(ctx, Definition(), a.Models)
}
