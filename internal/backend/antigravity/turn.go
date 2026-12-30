package antigravity

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/httpapi"
	"github.com/tyro668/avora/internal/i18n"
	"github.com/tyro668/avora/internal/lmbp"
)

type block struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	Data string `json:"data,omitempty"`
	MIME string `json:"mimeType,omitempty"`
}

func makePrompt(messages []lmbp.Message, tools *backend.ClientTools) ([]block, int, error) {
	transcript := slices.Clone(messages)
	blocks := []block{{Type: "text"}}
	total, encoded := int64(0), 0
	for i := range transcript {
		content := &transcript[i].Content
		content.Parts = slices.Clone(content.Parts)
		for j, p := range content.Parts {
			if p.ImageURL == nil {
				continue
			}
			if !strings.HasPrefix(p.ImageURL.URL, "data:") {
				return nil, 0, backend.Failure("CAPABILITY_UNSUPPORTED")
			}
			mime, data, ok := httpapi.ParseDataURI(p.ImageURL.URL)
			if !ok || !strings.HasPrefix(mime, "image/") || data == "" || strings.ContainsAny(data, "\r\n") {
				return nil, 0, backend.Failure("BAD_REQUEST")
			}
			if len(data) > base64.StdEncoding.EncodedLen(lmbp.MaxBlobBytes) {
				return nil, 0, backend.Failure("PAYLOAD_TOO_LARGE")
			}
			n, err := io.Copy(io.Discard, base64.NewDecoder(base64.StdEncoding, strings.NewReader(data)))
			if err != nil || n == 0 {
				return nil, 0, backend.Failure("BAD_REQUEST")
			}
			total += n
			encoded += len(data)
			if n > lmbp.MaxBlobBytes || total > lmbp.MaxTaskBlobBytes {
				return nil, 0, backend.Failure("PAYLOAD_TOO_LARGE")
			}
			content.Parts[j] = lmbp.ContentPart{Type: "text", Text: fmt.Sprintf("[Image %d]", len(blocks))}
			blocks = append(blocks, block{Type: "image", MIME: mime, Data: data})
		}
	}
	text, err := tools.Prompt(transcript)
	if err != nil {
		return nil, 0, err
	}
	if tools != nil {
		text += "\n\n" + `{"output_schema":` + tools.ResponseSchema() + "}"
	}
	blocks[0].Text = text
	return blocks, encoded, nil
}

type turn struct {
	id           string
	tools        *backend.ClientTools
	out          *backend.Emitter
	imageBytes   int
	draft        bytes.Buffer
	hasText      bool
	finishCallID string
}

type promptResult struct {
	StopReason string
	Usage      *struct{ InputTokens, OutputTokens int }
}

type sessionUpdate struct {
	SessionUpdate string
	Content       json.RawMessage
	ToolCallID    string
	Name          string
	Kind          string
	Status        string
	Args          json.RawMessage
	RawInput      json.RawMessage
}

var localToolBlocked = i18n.Message{
	ZH: "Avora 已阻止 Antigravity ACP 调用本机工具。请直接返回内容或使用客户端提供的工具。",
	EN: "Avora blocked a local Antigravity ACP tool call. Return the content directly or use a tool provided by the client.",
}

// finish is the only inert operation in the private agent. It can precede
// the first answer chunk. Never use a display title to identify a tool or
// treat a tool's completion as the response to session/prompt.
func (t *turn) observeFinish(u sessionUpdate) bool {
	if t == nil || u.ToolCallID == "" || (u.Kind != "" && u.Kind != "other") {
		return false
	}
	if !emptyArguments(u.Args) || !emptyArguments(u.RawInput) {
		return false
	}
	if u.SessionUpdate == "tool_call" {
		if u.Name != "finish" || t.finishCallID != "" {
			return false
		}
		t.finishCallID = u.ToolCallID
	} else if u.ToolCallID != t.finishCallID || (u.Name != "" && u.Name != "finish") {
		return false
	}
	if u.Status == "completed" || u.Status == "failed" {
		t.finishCallID = ""
	}
	return true
}

func emptyArguments(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	var args map[string]json.RawMessage
	return json.Unmarshal(raw, &args) == nil && len(args) == 0
}

func (t *turn) update(raw json.RawMessage) error {
	var event struct {
		SessionID string
		Update    sessionUpdate
	}
	if err := json.Unmarshal(raw, &event); err != nil || event.SessionID == "" || event.Update.SessionUpdate == "" {
		return backend.Failure("PROTOCOL_MISMATCH")
	}
	// Session metadata also arrives during setup and after session/close.
	if t != nil && event.SessionID != t.id {
		return nil
	}
	u := event.Update
	switch u.SessionUpdate {
	case "agent_thought_chunk", "agent_message_chunk":
		if t == nil {
			return nil
		}
		var content block
		if json.Unmarshal(u.Content, &content) != nil || content.Type != "text" {
			return backend.Failure("PROTOCOL_MISMATCH")
		}
		if u.SessionUpdate == "agent_thought_chunk" {
			t.out.PreviewThought(content.Text)
			return nil
		}
		if t.tools == nil {
			t.hasText = t.hasText || content.Text != ""
			return t.out.Text(content.Text)
		}
		if t.draft.Len()+len(content.Text) > backend.MaxOutputBytes {
			return backend.Failure("OUTPUT_LIMIT_EXCEEDED")
		}
		t.draft.WriteString(content.Text)
		t.out.PreviewRaw(content.Text)
	case "tool_call", "tool_call_update":
		if !t.observeFinish(u) {
			return backend.Failure("POLICY_DENIED: " + localToolBlocked.Text())
		}
	case "available_commands_update", "config_option_update", "current_mode_update", "session_info_update", "usage_update", "user_message_chunk", "plan":
	default:
		return backend.Failure("PROTOCOL_MISMATCH")
	}
	return nil
}

func (t *turn) finish(r promptResult) (*lmbp.TaskDone, error) {
	var usage *lmbp.Usage
	if r.Usage != nil {
		if r.Usage.InputTokens < 0 || r.Usage.OutputTokens < 0 {
			return nil, backend.Failure("PROTOCOL_MISMATCH")
		}
		usage = &lmbp.Usage{PromptTokens: r.Usage.InputTokens, CompletionTokens: r.Usage.OutputTokens}
	}
	done, err := backend.Finish("Antigravity", r.StopReason, usage)
	if err == nil && done.FinishReason == "stop" && t.tools == nil && !t.hasText {
		return nil, backend.Failure("PROTOCOL_MISMATCH")
	}
	if err != nil || t.tools == nil {
		return done, err
	}
	return t.tools.FinishJSON("Antigravity", t.draft.Bytes(), done, t.out)
}
