// Package antigravity bridges the official Antigravity ACP server.
package antigravity

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/cliruntime"
	"github.com/tyro668/avora/internal/i18n"
	"github.com/tyro668/avora/internal/lmbp"
)

const agentName = "avora-inference"
const agentHeader = `---
name: avora-inference
description: Avora ACP
tools:
  - finish
mainAgent: true
subagent: false
commandExecutionPolicy: off
mcpServers: []
skills: []
plugins: []
---
`

var agentInstructions = i18n.Message{
	ZH: "根据给出的对话，用用户的语言回答。如果提供了 output_schema，只返回符合该结构的 JSON 对象，不要用 Markdown 代码块。工具由调用方执行。",
	EN: "Answer the supplied conversation in the user's language. When output_schema is provided, return only the matching JSON object without Markdown fences. The calling application executes its own tools.",
}

type Adapter struct {
	config      backend.Config
	userHomeDir func() (string, error)
	mu          sync.Mutex
	idle        *idleServer
	closed      bool
}

func Definition() backend.Definition {
	return backend.Definition{
		Type: "antigravity_acp", Name: "Antigravity", Label: "Antigravity ACP",
		Short: "antigravity", Aliases: []string{"agy"}, Executable: "agy", LoginCommand: "agy", Cloud: true,
		DefaultCapabilities: []string{lmbp.ModelCapTools}, TextToolHistory: true, VisionFromCatalog: true, InlineImagesOnly: true,
		Efforts:            []string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"},
		DefaultConcurrency: 1, MaxConcurrency: 1,
		Validate: func(a *backend.Config, required bool) error {
			return cliruntime.Validate(a, required, "agy", "Antigravity", lmbp.ModelCapTools)
		},
		New: func(a backend.Config, d backend.Dependencies) backend.Backend {
			homeDir := d.UserHomeDir
			if homeDir == nil {
				homeDir = os.UserHomeDir
			}
			return &Adapter{config: a, userHomeDir: homeDir}
		},
	}
}

type cliWorkspace struct {
	cliruntime.Options
	geminiDir string
}

// AGY parses global options before the subcommand.
func (w cliWorkspace) command(args ...string) cliruntime.Options {
	o := w.Options
	o.Args = append([]string{"--gemini_dir=" + w.geminiDir}, args...)
	return o
}

func (a *Adapter) prepareWorkspace() (cliWorkspace, func(), error) {
	bin, err := cliruntime.Resolve(a.config.Executable, "Antigravity")
	if err != nil {
		return cliWorkspace{}, nil, err
	}
	dir, err := cliruntime.Workspace("antigravity")
	if err != nil {
		return cliWorkspace{}, nil, err
	}
	// Keep the CLI profile outside the agent's working tree.
	profile, err := os.MkdirTemp("", "avora-antigravity-profile-*")
	if err != nil {
		_ = os.RemoveAll(dir)
		return cliWorkspace{}, nil, err
	}
	cleanup := func() {
		_ = os.RemoveAll(profile)
		_ = os.RemoveAll(dir)
	}
	env, err := a.profileEnvironment(profile, filepath.Join(dir, ".tmp"))
	if err != nil {
		cleanup()
		return cliWorkspace{}, nil, err
	}
	return cliWorkspace{Options: cliruntime.Options{Executable: bin, Dir: dir, Env: env}, geminiDir: profile}, cleanup, nil
}

func writeInferenceAgent(dir string) error {
	agents := filepath.Join(dir, ".agents", "agents")
	if err := os.MkdirAll(agents, 0700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(agents, agentName+".md"), []byte(agentHeader+agentInstructions.Text()+"\n"), 0600)
}

func (a *Adapter) Models(ctx context.Context) ([]string, error) {
	models, err := a.Catalog(ctx)
	return backend.ModelIDs(models), err
}

func (a *Adapter) Execute(ctx context.Context, r lmbp.TaskRun, out *backend.Emitter) (*lmbp.TaskDone, error) {
	tools, err := backend.SelectClientTools(r, backend.ObjectToolArguments)
	if err != nil {
		return nil, err
	}
	prompt, imageBytes, err := makePrompt(r.Messages, tools)
	if err != nil {
		return nil, err
	}
	l, err := a.acquire(ctx, out.Connection)
	if err != nil {
		return nil, err
	}
	t := turn{id: l.ID, tools: tools, out: out, imageBytes: imageBytes}
	done, err := l.run(ctx, r.Model, Definition().Effort(a.config.ReasoningEffort), prompt, &t)
	if err != nil || ctx.Err() != nil {
		l.discard()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if l.release(true) {
		a.park(l.server)
	}
	return done, nil
}

func (l *lease) run(ctx context.Context, model, effort string, prompt []block, t *turn) (*lmbp.TaskDone, error) {
	if !slices.Contains(backend.ModelIDs(l.catalog), model) || (t.imageBytes > 0 && !l.images) {
		return nil, backend.Failure("CAPABILITY_UNSUPPORTED")
	}
	selected, err := backend.ResolveEffort(l.catalog, model, effort)
	if err != nil {
		return nil, err
	}
	if selected != l.Models.Current {
		params := map[string]string{"sessionId": l.ID, "modelId": selected}
		if err := l.call(ctx, "session/set_model", params, &struct{}{}, nil); err != nil {
			return nil, err
		}
	}
	if t.out.Connection != nil {
		t.out.Connection(backend.Processing)
	}
	var result promptResult
	err = l.call(ctx, "session/prompt", map[string]any{"sessionId": l.ID, "prompt": prompt}, &result, t)
	if err != nil {
		return nil, err
	}
	return t.finish(result)
}
