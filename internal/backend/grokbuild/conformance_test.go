package grokbuild

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/acp"
	"github.com/tyro668/avora/internal/backend/cliruntime"
	"github.com/tyro668/avora/internal/backend/clitest"
)

type wire struct {
	session string
	id      json.RawMessage
}

func (wire) Manifest(io.Writer)    {}
func (x wire) Exposed(w io.Writer) { x.inventory(w, []string{"read_file"}) }
func (x wire) inventory(w io.Writer, tools []string) {
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": x.session, "update": map[string]any{"sessionUpdate": "available_commands_update", "_meta": map[string]any{"tools": tools}}}})
}

func (x wire) update(w io.Writer, kind, text string) {
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": x.session, "update": map[string]any{"sessionUpdate": kind, "content": acp.Block{Type: "text", Text: text}}}})
}

func (x wire) Text(w io.Writer, s string) { x.update(w, "agent_message_chunk", s) }
func (x wire) End(w io.Writer, stop string, in, out int) {
	x.result(w, stop, map[string]any{"usage": map[string]int{"inputTokens": in, "outputTokens": out, "cachedReadTokens": 1}})
}

func (x wire) result(w io.Writer, stop string, meta any) {
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": x.id, "result": map[string]any{"stopReason": stop, "_meta": meta}})
}

func (x wire) ToolCall(w io.Writer) { x.update(w, "tool_call", "") }
func (x wire) Unknown(w io.Writer)  { x.update(w, "future_event", "") }

func TestConformance(t *testing.T) {
	clitest.Run(t, clitest.Harness{
		Open:  func(t *testing.T) backend.Backend { return fixture(t) },
		Model: "m",
		EnvAllowed: func(key string) bool {
			return cliruntime.EnvAllowed(key) || strings.HasPrefix(key, "GROK_")
		},
		NotApplicable: map[string]string{
			"after_end":    "session/prompt response commits the turn",
			"exit_failure": "the ACP server may exit after a successful prompt",
			"no_manifest":  "inventory is required before session/prompt, covered by TestUnsafeSession",
		},
	})
}
