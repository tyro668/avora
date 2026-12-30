package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/tyro668/avora/internal/lmbp"
)

// OpenAIExecutor runs tasks against a local OpenAI-compatible endpoint
// (LM Studio, Ollama /v1, llama.cpp server). Tools, tool messages and
// image/audio content parts are forwarded unchanged; streamed tool_call
// deltas are relayed as task.delta tool_calls.
type OpenAIExecutor struct {
	BaseURL   string
	ModelList []string
	// Caps holds per-model capability flags (tools, vision, audio).
	Caps map[string][]string
}

func (o *OpenAIExecutor) Models() []string { return o.ModelList }

func (o *OpenAIExecutor) ModelCapabilities() map[string][]string { return o.Caps }

func (o *OpenAIExecutor) Execute(ctx context.Context, run lmbp.TaskRun, emit func(lmbp.TaskDelta) error) (*lmbp.TaskDone, *lmbp.ErrorBody) {
	body := map[string]any{"model": run.Model, "messages": run.Messages, "stream": true, "stream_options": map[string]bool{"include_usage": true}}
	if len(run.Tools) > 0 {
		body["tools"] = run.Tools
	}
	if len(run.ToolChoice) > 0 {
		body["tool_choice"] = run.ToolChoice
	}
	if run.MaxTokens > 0 {
		body["max_tokens"] = run.MaxTokens
	}
	if run.Temperature != nil {
		body["temperature"] = *run.Temperature
	}
	if run.TopP != nil {
		body["top_p"] = *run.TopP
	}
	if len(run.Stop) > 0 {
		body["stop"] = run.Stop
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(o.BaseURL, "/")+"/v1/chat/completions", bytes.NewReader(b))
	if err != nil {
		return nil, &lmbp.ErrorBody{Code: lmbp.ErrUpstream, Message: "invalid local model address"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, &lmbp.ErrorBody{Code: lmbp.ErrCancelled, Message: "cancelled"}
		}
		return nil, &lmbp.ErrorBody{Code: lmbp.ErrUpstream, Message: "local model unreachable"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, &lmbp.ErrorBody{Code: lmbp.ErrUpstream, Message: fmt.Sprintf("local model returned HTTP %d", resp.StatusCode)}
	}
	return RelayOpenAIStream(ctx, resp.Body, emit, nil)
}

// OpenAIOutput is the provider's streamed delta or complete assistant message.
// Reasoning belongs to the local preview only, never to an LMBP task delta.
type OpenAIOutput struct {
	Content          string          `json:"content"`
	ToolCalls        []lmbp.ToolCall `json:"tool_calls"`
	ReasoningContent json.RawMessage `json:"reasoning_content"`
}

func (o OpenAIOutput) PreviewReasoning(preview func(string)) {
	if preview == nil || len(o.ReasoningContent) == 0 {
		return
	}
	// An unsupported preview format must not discard a valid answer.
	var text string
	if json.Unmarshal(o.ReasoningContent, &text) == nil && text != "" {
		preview(text)
	}
}

// RelayOpenAIStream converts an OpenAI chat.completion.chunk SSE stream into
// task.delta emissions and the final task.done.
//
// Completion policy (Review7 #12): the stream is complete only after
// "data: [DONE]" or a chunk carrying a finish_reason. EOF (or a read error)
// before that is an incomplete upstream (UPSTREAM_ERROR), never a success.
// Parse policy: a data line that is not valid JSON, or an in-stream
// {"error":...} object, fails the task with UPSTREAM_ERROR; non-data SSE
// lines (comments, event:, id:) are ignored.
func RelayOpenAIStream(
	ctx context.Context,
	r io.Reader,
	emit func(lmbp.TaskDelta) error,
	previewThought func(string),
) (*lmbp.TaskDone, *lmbp.ErrorBody) {
	done := &lmbp.TaskDone{FinishReason: "stop"}
	complete := false
	sc := bufio.NewScanner(lmbp.BoundedStream(r))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		if ctx.Err() != nil {
			break
		}
		p, ok := strings.CutPrefix(sc.Text(), "data:")
		if !ok {
			continue
		}
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if p == "[DONE]" {
			complete = true
			break
		}
		var upErr struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(p), &upErr) == nil && upErr.Error != nil {
			msg := "local model reported a stream error"
			if strings.Contains(strings.ToLower(upErr.Error.Message), "overloaded") {
				msg = "local model overloaded"
			}
			return nil, &lmbp.ErrorBody{Code: lmbp.ErrUpstream, Message: msg}
		}
		var ch struct {
			Choices []struct {
				Delta        OpenAIOutput `json:"delta"`
				FinishReason *string      `json:"finish_reason"`
			} `json:"choices"`
			Usage *lmbp.Usage `json:"usage"`
		}
		if json.Unmarshal([]byte(p), &ch) != nil {
			if ctx.Err() != nil {
				break
			}
			return nil, &lmbp.ErrorBody{Code: lmbp.ErrUpstream, Message: "malformed upstream stream chunk"}
		}
		if ch.Usage != nil {
			done.Usage = ch.Usage
		}
		for _, x := range ch.Choices {
			x.Delta.PreviewReasoning(previewThought)
			if x.Delta.Content != "" || len(x.Delta.ToolCalls) > 0 {
				if emit(lmbp.TaskDelta{Text: x.Delta.Content, ToolCalls: x.Delta.ToolCalls}) != nil {
					return nil, &lmbp.ErrorBody{Code: lmbp.ErrDeviceOffline, Message: "session lost"}
				}
			}
			if x.FinishReason != nil && *x.FinishReason != "" {
				done.FinishReason = *x.FinishReason
				complete = true
			}
		}
	}
	if ctx.Err() != nil {
		return nil, &lmbp.ErrorBody{Code: lmbp.ErrCancelled, Message: "cancelled"}
	}
	if sc.Err() != nil {
		return nil, &lmbp.ErrorBody{Code: lmbp.ErrUpstream, Message: "stream interrupted", Retryable: true}
	}
	if !complete {
		return nil, &lmbp.ErrorBody{Code: lmbp.ErrUpstream, Message: "upstream stream ended before completion", Retryable: true}
	}
	return done, nil
}
