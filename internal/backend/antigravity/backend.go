// Package antigravity bridges the official agy stream-json interface.
package antigravity

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/cliruntime"
	"github.com/tyro668/avora/internal/lmbp"
)

const agentName = "avora-inference"
const agentDefinition = `---
name: avora-inference
description: Inference for the calling application
tools:
  - finish
mainAgent: true
subagent: false
commandExecutionPolicy: off
mcpServers: []
skills: []
plugins: []
---
Answer the supplied conversation. When an output schema is provided, use finish to return a value matching it. The calling application executes its own tools.
`

// flags are the agy options Execute relies on; an older CLI is refused.
var flags = []string{"--agent", "--disable-slash-commands", "--sandbox", "--input-format", "--output-format"}
var toolFlags = append(slices.Clone(flags), "--json-schema")

type Adapter struct {
	config      backend.Config
	userHomeDir func() (string, error)
}

func Definition() backend.Definition {
	return backend.Definition{
		Type: "antigravity_cli", Name: "Antigravity", Label: "Antigravity CLI", Short: "antigravity", Aliases: []string{"agy"}, Executable: "agy", LoginCommand: "agy", Cloud: true,
		DefaultCapabilities: []string{lmbp.ModelCapTools}, TextToolHistory: true,
		Efforts: []string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"}, EffortAliases: map[string]string{"off": ""}, DefaultConcurrency: 1, MaxConcurrency: 1,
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

// AGY parses global options before the subcommand. Its top-level --help is
// independent of the profile and can be cached per executable.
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
	return os.WriteFile(filepath.Join(agents, agentName+".md"), []byte(agentDefinition), 0600)
}

func (a *Adapter) Models(ctx context.Context) ([]string, error) {
	models, err := a.Catalog(ctx)
	return backend.ModelIDs(models), err
}
func parseModels(text string) ([]string, error) {
	var ids []string
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		id, label, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if ok && id != "" && label != "" && !strings.ContainsAny(id, " \r\n") && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, backend.Failure("AUTH_REQUIRED: run agy in a terminal and sign in; no model catalog was returned")
	}
	return ids, nil
}
func (a *Adapter) Probe(ctx context.Context) backend.Health {
	return backend.ProbeCLI(ctx, a.config, func(ctx context.Context) ([]string, error) {
		w, cleanup, err := a.prepareWorkspace()
		if err != nil {
			return nil, err
		}
		defer cleanup()
		if err := cliruntime.CheckFlags(ctx, w.Options, toolFlags...); err != nil {
			return nil, err
		}
		models, err := readCatalog(ctx, w)
		return backend.ModelIDs(models), err
	})
}
func (a *Adapter) Execute(ctx context.Context, r lmbp.TaskRun, out *backend.Emitter) (*lmbp.TaskDone, error) {
	tools, err := backend.SelectClientTools(r, backend.ObjectToolArguments)
	if err != nil {
		return nil, err
	}
	w, cleanup, err := a.prepareWorkspace()
	if err != nil {
		return nil, err
	}
	defer cleanup()
	requiredFlags := flags
	if tools != nil {
		requiredFlags = toolFlags
	}
	if err := cliruntime.CheckFlags(ctx, w.Options, requiredFlags...); err != nil {
		return nil, err
	}
	model := r.Model
	if effort := Definition().Effort(a.config.ReasoningEffort); effort != "" {
		catalog, err := readCatalog(ctx, w)
		if err != nil {
			return nil, err
		}
		model, err = backend.ResolveEffort(catalog, model, effort)
		if err != nil {
			return nil, err
		}
	}
	if strings.HasPrefix(model, "-") {
		return nil, backend.Failure("BAD_REQUEST: invalid model id")
	}
	if err := writeInferenceAgent(w.Dir); err != nil {
		return nil, err
	}
	o := w.command("--agent", agentName, "--disable-slash-commands", "--sandbox", "--input-format", "stream-json", "--output-format", "stream-json", "--model", model, "--print-timeout", "10m")
	if tools != nil {
		schemaPath := filepath.Join(o.Dir, "response.schema.json")
		if err := os.WriteFile(schemaPath, []byte(tools.ResponseSchema()), 0600); err != nil {
			return nil, err
		}
		o.Args = append(o.Args, "--json-schema", schemaPath)
	}
	content, err := tools.Prompt(r.Messages)
	if err != nil {
		return nil, err
	}
	prompt, err := json.Marshal(map[string]any{"event": "user", "message": map[string]string{"content": content}})
	if err != nil {
		return nil, err
	}
	s := &stream{out: out, dir: o.Dir, structured: tools != nil}
	err = cliruntime.Lines(ctx, o, func(line []byte, in io.WriteCloser) error {
		initialized := s.initialized
		if err := s.consume(line); err != nil {
			return err
		}
		if !initialized && s.initialized {
			if _, err := in.Write(append(prompt, '\n')); err != nil {
				return err
			}
			return in.Close() // one request per process; never resume another tenant's session
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if s.done == nil {
		return nil, backend.Failure("PROTOCOL_MISMATCH: Antigravity stream ended without a result")
	}
	if tools != nil {
		return tools.Finish("Antigravity", s.structuredOutput, s.done, out)
	}
	return s.done, nil
}

type stream struct {
	out              *backend.Emitter
	dir              string
	initialized      bool
	session          string
	text             strings.Builder
	done             *lmbp.TaskDone
	structured       bool
	structuredOutput json.RawMessage
}

type streamStep struct {
	Session  string `json:"conversation_id"`
	Type     string `json:"step_type"`
	Tool     string `json:"tool_name"`
	Text     string `json:"text_delta"`
	ToolInfo *struct {
		Name string `json:"name"`
	} `json:"tool_info"`
	SubagentInfo *struct{} `json:"subagent_info"`
}

func (step streamStep) hasLocalAction() bool {
	if step.SubagentInfo != nil || (step.ToolInfo != nil && step.ToolInfo.Name != "finish") {
		return true
	}
	if step.Type == "tool" {
		return step.Tool != "finish"
	}
	return step.Tool != "" && step.Tool != "finish"
}

func (s *stream) consume(line []byte) error {
	var e struct {
		Event   string `json:"event"`
		Session string `json:"conversation_id"`
		Init    struct {
			Agent string `json:"agent"`
			Cwd   string `json:"cwd"`
		} `json:"init"`
		Step   streamStep `json:"step_update"`
		Result struct {
			Session          string          `json:"conversation_id"`
			Status           string          `json:"status"`
			Response         string          `json:"response"`
			Error            string          `json:"error"`
			FinishedReason   string          `json:"finished_reason"`
			StructuredOutput json.RawMessage `json:"structured_output"`
			Usage            *struct {
				Input  int `json:"input_tokens"`
				Output int `json:"output_tokens"`
			} `json:"usage"`
		} `json:"result"`
	}
	if err := json.Unmarshal(line, &e); err != nil {
		return fmt.Errorf("invalid Antigravity stream: %w", err)
	}
	if s.done != nil {
		return backend.Failure("PROTOCOL_MISMATCH: Antigravity emitted data after completion")
	}
	switch e.Event {
	case "init":
		if s.initialized || e.Session == "" {
			return backend.Failure("PROTOCOL_MISMATCH: unexpected Antigravity init")
		}
		if e.Init.Agent != agentName {
			return backend.Failure("POLICY_DENIED: Antigravity did not select the inference agent")
		}
		cwd, err := filepath.EvalSymlinks(e.Init.Cwd)
		if err != nil {
			return err
		}
		want, err := filepath.EvalSymlinks(s.dir)
		if err != nil {
			return err
		}
		if cwd != want {
			return backend.Failure("POLICY_DENIED: Antigravity selected an unexpected workspace")
		}
		// init.tools is the GLOBAL registry, not the selected agent's allowlist.
		// The private agent definition restricts it to the inert finish operation.
		s.initialized = true
		s.session = e.Session
	case "step_update":
		if !s.initialized {
			return backend.Failure("POLICY_DENIED: Antigravity answered before confirming the inference agent")
		}
		if e.Step.Session != s.session {
			return backend.Failure("PROTOCOL_MISMATCH: unexpected Antigravity session")
		}
		if e.Step.hasLocalAction() {
			return backend.Failure("POLICY_DENIED: Antigravity attempted a local action")
		}
		switch e.Step.Type {
		case "agent_response":
			if s.structured {
				s.out.PreviewRaw(e.Step.Text)
				return nil // Only result.structured_output carries client-tool decisions.
			}
			if err := s.out.Text(e.Step.Text); err != nil {
				return err
			}
			s.text.WriteString(e.Step.Text)
		case "user_input", "checkpoint", "tool", "finish":
			// A native finish step precedes the result carrying structured_output.
			// Wait for that result even when the step itself is marked DONE.
		default:
			return backend.Failure(fmt.Sprintf("PROTOCOL_MISMATCH: unknown Antigravity step type %.64q", e.Step.Type))
		}
	case "result":
		if !s.initialized {
			return backend.Failure("POLICY_DENIED: Antigravity answered before confirming the inference agent")
		}
		if e.Result.Session != s.session && (e.Result.Status == "SUCCESS" || e.Result.Session != "") {
			return backend.Failure("PROTOCOL_MISMATCH: unexpected Antigravity result session")
		}
		switch e.Result.FinishedReason {
		case "print_timeout":
			return context.DeadlineExceeded
		case "interrupted":
			return context.Canceled
		}
		switch e.Result.Status {
		case "SUCCESS":
			if e.Result.FinishedReason != "" {
				return backend.CLIFailure("Antigravity", "incomplete result: "+e.Result.FinishedReason)
			}
			if s.structured {
				s.structuredOutput = e.Result.StructuredOutput
			} else if s.text.Len() == 0 {
				if err := s.out.Text(e.Result.Response); err != nil {
					return err
				}
			} else if s.text.String() != e.Result.Response {
				return backend.Failure("PROTOCOL_MISMATCH: Antigravity result conflicts with streamed text")
			}
			var usage *lmbp.Usage
			if e.Result.Usage != nil {
				usage = &lmbp.Usage{PromptTokens: e.Result.Usage.Input, CompletionTokens: e.Result.Usage.Output}
			}
			s.done = &lmbp.TaskDone{FinishReason: "stop", Usage: usage}
		case "CANCELED", "INTERRUPTED":
			return context.Canceled
		default:
			return backend.CLIFailure("Antigravity", e.Result.Status+": "+e.Result.Error)
		}
	default:
		return backend.Failure("PROTOCOL_MISMATCH: unknown Antigravity event")
	}
	return nil
}

func (a *Adapter) LoginStatus(ctx context.Context) backend.LoginStatus {
	return backend.LoginFromModels(ctx, Definition(), a.Models)
}
