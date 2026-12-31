// Package grokbuild bridges the official Grok Build ACP server.
package grokbuild

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/acp"
	"github.com/tyro668/avora/internal/backend/cliruntime"
	"github.com/tyro668/avora/internal/i18n"
	"github.com/tyro668/avora/internal/lmbp"
)

const displayName = "Grok Build ACP"

type Adapter struct {
	acp.Pool
	config      backend.Config
	userHomeDir func() (string, error)
}

func Definition() backend.Definition {
	return backend.Definition{
		Type: "grok_build", Name: displayName, Label: displayName,
		Short: "grok", Executable: "grok", LoginCommand: "grok login", Cloud: true,
		DefaultCapabilities: []string{lmbp.ModelCapTools}, TextToolHistory: true, VisionFromCatalog: true, InlineImagesOnly: true,
		Efforts:            []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"},
		DefaultConcurrency: 1, MaxConcurrency: 1,
		// Grok Build reads max_completion_tokens per model from config.toml
		// (user guide, configuration: [model.<id>]); Avora writes it into the
		// isolated GROK_HOME. It has no context-window cap: context_window
		// there only drives auto-compaction.
		Limits: backend.Limits{MaxOutput: true, MaxOutputVia: "config.toml [model.<id>] max_completion_tokens"},
		Validate: func(a *backend.Config, required bool) error {
			return cliruntime.Validate(a, required, "grok", displayName, lmbp.ModelCapTools)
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

// The CLI owns its auth store. An isolated GROK_HOME avoids loading user hooks,
// MCP, skills, instructions, or remembered sessions; GROK_AUTH_PATH points the
// official CLI at its existing credential store without reading/copying tokens.
func (a *Adapter) prepare() (cliruntime.Options, func(), error) {
	bin, err := cliruntime.Resolve(a.config.Executable, displayName)
	if err != nil {
		return cliruntime.Options{}, nil, err
	}
	dir, err := cliruntime.Workspace("grok")
	if err != nil {
		return cliruntime.Options{}, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	user, err := a.userHomeDir()
	if err != nil {
		cleanup()
		return cliruntime.Options{}, nil, err
	}
	source := os.Getenv("GROK_HOME")
	if source == "" {
		source = filepath.Join(user, ".grok")
	}
	auth := os.Getenv("GROK_AUTH_PATH")
	if auth == "" {
		auth = filepath.Join(source, "auth.json")
	}
	auth, err = filepath.Abs(auth)
	if err != nil {
		cleanup()
		return cliruntime.Options{}, nil, err
	}
	home := filepath.Join(dir, "runtime")
	if err = os.MkdirAll(home, 0700); err != nil {
		cleanup()
		return cliruntime.Options{}, nil, err
	}
	if err = a.writeProfile(home); err != nil {
		cleanup()
		return cliruntime.Options{}, nil, err
	}
	env := cliruntime.Environment()
	for k, v := range map[string]string{
		"GROK_HOME":                              home,
		"GROK_AUTH_PATH":                         auth,
		"GROK_DISABLE_AUTOUPDATER":               "1",
		"GROK_MEMORY":                            "0",
		"GROK_SUBAGENTS":                         "0",
		"GROK_GOAL":                              "0",
		"GROK_MANAGED_MCPS_ENABLED":              "0",
		"GROK_MANAGED_MCP_GATEWAY_TOOLS_ENABLED": "0",
	} {
		env = cliruntime.SetEnv(env, k, v)
	}
	for _, vendor := range []string{"CURSOR", "CLAUDE", "CODEX"} {
		for _, kind := range []string{"SKILLS", "RULES", "AGENTS", "MCPS", "HOOKS"} {
			env = cliruntime.SetEnv(env, "GROK_"+vendor+"_"+kind+"_ENABLED", "0")
		}
	}
	return cliruntime.Options{Executable: bin, Dir: dir, Env: env, Args: []string{"--no-auto-update"}}, cleanup, nil
}

// The agent subcommand does not inherit headless --tools flags. Pin the
// definition in the private profile. Empty allowlists mean "inherit", so
// select one known tool and then exclude it and the two MCP entry points.
const inferenceAgent = `---
name: avora-inference
description: Avora ACP
agentsMd: false
discoverSkills: false
inheritSkills: false
injectDefaultTools: false
tools: [read_file]
disallowedTools: [read_file, search_tool, use_tool]
permissionMode: dontAsk
maxTurns: 1
---
`

var instructions = i18n.Message{
	ZH: "根据提供的对话，用用户的语言回答。遵守调用方指定的回复格式。仅由调用方执行工具。",
	EN: "Answer the supplied conversation in the user's language. Follow the caller's response format. Only the calling application executes tools.",
}

func (a *Adapter) writeProfile(home string) error {
	path := filepath.Join(home, "agent.md")
	if err := os.WriteFile(path, []byte(inferenceAgent+instructions.Text()+"\n"), 0600); err != nil {
		return err
	}
	var config strings.Builder
	config.WriteString(`[cli]
auto_update = false
[memory]
enabled = false
[subagents]
enabled = false
[goal]
enabled = false
[session]
load_envrc = false
[agent]
`)
	quoted, _ := json.Marshal(path)
	fmt.Fprintf(&config, "definition = %s\n", quoted)
	// One immutable process profile covers every model in this scheme.
	if a.config.MaxOutputTokens > 0 {
		for i, model := range a.config.Models {
			if slices.Contains(a.config.Models[:i], model) {
				continue
			}
			key, _ := json.Marshal(model)
			fmt.Fprintf(&config, "[model.%s]\nmax_completion_tokens = %d\n", key, a.config.MaxOutputTokens)
		}
	}
	return os.WriteFile(filepath.Join(home, "config.toml"), []byte(config.String()), 0600)
}

// Grok refreshes the login under a lock next to auth.json. A read-only
// process with an isolated GROK_HOME cannot acquire that lock. Give the
// official client a separate, content-free handshake before a cold start.
// It never receives session/new, a task directory, or a prompt.
func (a *Adapter) refreshLogin(ctx context.Context) error {
	cmd, cleanup, err := a.prepare()
	if err != nil {
		return err
	}
	cmd.Args = append(cmd.Args, "agent", "stdio")
	s, err := authenticate(ctx, cmd, cleanup)
	if err != nil {
		return err
	}
	s.Close()
	return nil
}

func (a *Adapter) start(ctx context.Context) (*acp.Server, error) {
	if err := a.refreshLogin(ctx); err != nil {
		return nil, err
	}
	cmd, cleanup, err := a.prepare()
	if err != nil {
		return nil, err
	}
	cmd.Args = append(cmd.Args, "--sandbox", "read-only", "agent", "stdio")
	return authenticate(ctx, cmd, cleanup)
}

func authenticate(ctx context.Context, cmd cliruntime.Options, cleanup func()) (*acp.Server, error) {
	var meta struct {
		GrokShell           *bool
		DefaultAuthMethodID string
	}
	s, err := acp.Start(ctx, cmd, cleanup, func(h acp.Hello) bool {
		return json.Unmarshal(h.Meta, &meta) == nil && meta.GrokShell != nil
	})
	if err != nil {
		return nil, err
	}
	// session/new alone can return a catalog without attaching credentials
	// to the subsequent prompt. Never launch an interactive login from Avora.
	if meta.DefaultAuthMethodID != "cached_token" {
		s.Close()
		return nil, backend.Failure("AUTH_REQUIRED")
	}
	s.Notify = (*turn)(nil).notify
	params := map[string]any{"methodId": meta.DefaultAuthMethodID, "_meta": map[string]bool{"headless": true}}
	if err = s.Call(ctx, "authenticate", params, &struct{}{}); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (a *Adapter) LoginStatus(ctx context.Context) backend.LoginStatus {
	return backend.LoginResult(Definition(), a.refreshLogin(ctx))
}

var toolInstructions = i18n.Message{
	EN: backend.ClientToolInstructions,
	ZH: "调用方负责执行 client_tools 中的工具。根据对话内容，需要执行操作或获取最新数据时，在 tool_calls 中列出下一步调用，参数必须符合工具定义。调用方会按调用 ID 返回结果。请根据结果继续作答。完成后用用户的语言将答案写入 text，并将 tool_calls 设为空数组。",
}

func (a *Adapter) Execute(ctx context.Context, r lmbp.TaskRun, out *backend.Emitter) (*lmbp.TaskDone, error) {
	tools, err := backend.SelectClientTools(r, backend.ObjectToolArguments)
	if err != nil {
		return nil, err
	}
	prompt, imageBytes, err := acp.MakePrompt(r.Messages, func(messages []lmbp.Message) (string, error) {
		return tools.PromptWithInstructions(messages, toolInstructions.Text())
	})
	if err != nil {
		return nil, err
	}
	t := turn{out: out, tools: tools}
	l, err := a.Pool.Acquire(ctx, out.Connection, "grok", a.start, t.create)
	if err != nil {
		return nil, err
	}
	done, err := t.run(ctx, r.Model, Definition().Effort(a.config.ReasoningEffort), prompt, imageBytes)
	if err != nil || ctx.Err() != nil {
		l.Discard()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	l.Release()
	return done, nil
}
