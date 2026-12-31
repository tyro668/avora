package grokbuild

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/acp"
	"github.com/tyro668/avora/internal/i18n"
	"github.com/tyro668/avora/internal/lmbp"
)

var toolsBlocked = i18n.Message{
	ZH: "Grok ACP 未确认本机工具已全部禁用，Avora 已停止此次请求。",
	EN: "Grok ACP did not confirm that all local tools were disabled. Avora stopped the request.",
}

type turn struct {
	*acp.Lease
	catalog     []backend.ModelInfo
	session     session
	manifestID  string
	tools       *backend.ClientTools
	out         *backend.Emitter
	streaming   bool
	outputBytes int
}

func (t *turn) create(ctx context.Context, l *acp.Lease) error {
	// Setup may be retried on a dead idle pipe. Drop the previous inventory.
	t.Lease = l
	t.session = session{}
	t.manifestID = ""
	l.Notify = t.notify
	if err := l.Call(ctx, "session/new", map[string]any{"cwd": l.Dir, "mcpServers": []any{}}, &t.session); err != nil {
		return err
	}
	l.ID = t.session.SessionID
	if l.ID == "" {
		return backend.Failure("PROTOCOL_MISMATCH")
	}
	var err error
	t.catalog, err = t.session.catalog(l.Images)
	if err != nil {
		return err
	}
	// Never send a prompt just to discover whether local tools are enabled.
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err = l.Await(wait, func() bool { return t.manifestID == l.ID })
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return denied()
	}
	return err
}

func denied() error { return backend.Failure("POLICY_DENIED: " + toolsBlocked.Text()) }

func (t *turn) setOption(ctx context.Context, key, value string) error {
	var result struct{ ConfigOptions []configOption }
	params := map[string]string{"sessionId": t.ID, "configId": key, "value": value}
	if err := t.Call(ctx, "session/set_config_option", params, &result); err != nil {
		return err
	}
	for _, option := range result.ConfigOptions {
		if option.ID == key && option.CurrentValue == value {
			return nil
		}
	}
	return backend.Failure("CAPABILITY_UNSUPPORTED")
}

func (t *turn) run(ctx context.Context, model, effort string, blocks []acp.Block, imageBytes int) (*lmbp.TaskDone, error) {
	if !slices.Contains(backend.ModelIDs(t.catalog), model) || imageBytes > 0 && !t.Images {
		return nil, backend.Failure("CAPABILITY_UNSUPPORTED")
	}
	if _, err := backend.ResolveEffort(t.catalog, model, effort); err != nil {
		return nil, err
	}
	if model != t.session.Models.Current {
		if err := t.setOption(ctx, "model", model); err != nil {
			return nil, err
		}
	}
	if effort != "" {
		if err := t.setOption(ctx, "reasoning_effort", effort); err != nil {
			return nil, err
		}
	}
	meta := map[string]any{"verbatim": true}
	if t.tools != nil {
		meta["outputSchema"] = json.RawMessage(t.tools.ResponseSchema())
	}
	if t.out.Connection != nil {
		t.out.Connection(backend.Processing)
	}
	var result promptResult
	t.streaming = true
	err := t.Prompt(ctx, t.ID, blocks, imageBytes, meta, &result)
	t.streaming = false
	if err != nil {
		return nil, err
	}
	return t.finish(result)
}

type promptResult struct {
	StopReason string
	Meta       struct {
		SessionID             string
		Usage                 *struct{ InputTokens, OutputTokens int }
		StructuredOutput      json.RawMessage
		StructuredOutputError string
	} `json:"_meta"`
}

func (t *turn) finish(r promptResult) (*lmbp.TaskDone, error) {
	if r.Meta.SessionID != "" && r.Meta.SessionID != t.ID {
		return nil, backend.Failure("PROTOCOL_MISMATCH")
	}
	var usage *lmbp.Usage
	// ACP's inputTokens already includes cache reads and cache creation.
	if u := r.Meta.Usage; u != nil {
		if u.InputTokens < 0 || u.OutputTokens < 0 {
			return nil, backend.Failure("PROTOCOL_MISMATCH")
		}
		usage = &lmbp.Usage{PromptTokens: u.InputTokens, CompletionTokens: u.OutputTokens}
	}
	done, err := backend.Finish("Grok", r.StopReason, usage)
	if err != nil || done.FinishReason == "length" {
		return done, err
	}
	if t.tools != nil {
		if r.Meta.StructuredOutputError != "" {
			return nil, backend.InvalidToolResponse
		}
		return t.tools.Finish("Grok", r.Meta.StructuredOutput, done, t.out)
	}
	if t.outputBytes == 0 {
		return nil, backend.Failure("PROTOCOL_MISMATCH")
	}
	return done, nil
}

type update struct {
	SessionUpdate string
	Type          string
	ErrorType     string `json:"error_type"`
	RateLimited   bool   `json:"is_rate_limited"`
	Reason        string
	Message       string
	Content       json.RawMessage
	Meta          struct{ Tools *[]string } `json:"_meta"`
}

func (t *turn) notify(method string, raw json.RawMessage) error {
	// Vendor notifications cover setup, queue status and provider retries.
	// Requests (including permissions) are rejected by the transport.
	if strings.HasPrefix(method, "_x.ai/") && method != "_x.ai/session_notification" {
		return nil
	}
	var event struct {
		SessionID string
		Update    update
	}
	if json.Unmarshal(raw, &event) != nil || event.Update.SessionUpdate == "" {
		return backend.Failure("PROTOCOL_MISMATCH")
	}
	if method == "_x.ai/session_notification" {
		if t != nil && t.streaming && event.SessionID == t.ID && event.Update.SessionUpdate == "retry_state" {
			return t.retry(event.Update)
		}
		return nil
	}
	if method != "session/update" || event.SessionID == "" {
		return backend.Failure("PROTOCOL_MISMATCH")
	}
	if t != nil && t.ID != "" && t.ID != event.SessionID {
		return nil
	}
	u := event.Update
	switch u.SessionUpdate {
	case "available_commands_update":
		if u.Meta.Tools == nil || len(*u.Meta.Tools) != 0 {
			return denied()
		}
		if t != nil {
			t.manifestID = event.SessionID
		}
	case "tool_call", "tool_call_update", "plan":
		return denied()
	case "agent_message_chunk", "agent_thought_chunk":
		if t == nil || !t.streaming || t.manifestID != event.SessionID {
			return backend.Failure("PROTOCOL_MISMATCH")
		}
		var content acp.Block
		if json.Unmarshal(u.Content, &content) != nil || content.Type != "text" {
			return backend.Failure("PROTOCOL_MISMATCH")
		}
		if u.SessionUpdate == "agent_thought_chunk" {
			t.out.PreviewThought(content.Text)
			return nil
		}
		if len(content.Text) > backend.MaxOutputBytes-t.outputBytes {
			return backend.Failure("OUTPUT_LIMIT_EXCEEDED")
		}
		t.outputBytes += len(content.Text)
		if t.tools != nil {
			t.out.PreviewRaw(content.Text)
			return nil
		}
		return t.out.Text(content.Text)
	case "config_option_update", "current_mode_update", "session_info_update", "usage_update", "user_message_chunk":
	default:
		return backend.Failure("PROTOCOL_MISMATCH")
	}
	return nil
}

// A terminal vendor failure can precede the JSON-RPC response. Preserve
// the class, never provider details (which may include private data).
func (t *turn) retry(u update) error {
	switch u.Type {
	case "retrying":
		if t.out.Connection != nil {
			t.out.Connection(backend.Retrying)
		}
	case "failed", "exhausted":
		if u.ErrorType == "auth" {
			return backend.Failure("AUTH_REQUIRED")
		}
		if u.RateLimited {
			return backend.Failure("PROVIDER_RATE_LIMITED")
		}
		return acp.ProviderFailure(u.Reason + " " + u.Message)
	}
	return nil
}
