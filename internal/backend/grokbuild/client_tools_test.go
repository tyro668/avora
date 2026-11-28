package grokbuild

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/lmbp"
)

func sheetTool() lmbp.Tool {
	strict := true
	return lmbp.Tool{Type: "function", Function: lmbp.FunctionDef{
		Name: "read_sheet", Description: "Read a worksheet by name", Strict: &strict,
		Parameters: json.RawMessage(`{"type":"object","properties":{"sheet":{"$ref":"#/$defs/name"}},"required":["sheet"],"$defs":{"name":{"type":"string"}}}`),
	}}
}

// TestMain invokes this in the child process, across the same CLI boundary as Grok.
func playClientTools(data []byte, schema, model string) {
	var input struct {
		Tools    []lmbp.FunctionDef `json:"client_tools"`
		Messages []lmbp.Message     `json:"messages"`
	}
	_, body, ok := strings.Cut(string(data), "\n\n")
	if !ok || json.Unmarshal([]byte(body), &input) != nil || len(input.Messages) == 0 || len(input.Tools) != 1 ||
		input.Tools[0].Name != "read_sheet" || !strings.Contains(string(input.Tools[0].Parameters), "$defs") ||
		!json.Valid([]byte(schema)) || !strings.Contains(schema, `"enum":["read_sheet"]`) {
		os.Exit(50)
	}
	fmt.Println(`{"type":"available_commands","tools":[]}`)
	fmt.Println(`{"type":"text","data":"unvalidated raw provider output"}`)
	var result string
	last := input.Messages[len(input.Messages)-1]
	switch last.Role {
	case "user":
		result = `{"text":"Reading both sheets.","tool_calls":[{"name":"read_sheet","arguments":{"sheet":"Revenue"}},{"name":"read_sheet","arguments":{"sheet":"Expenses"}}]}`
	case "tool":
		if len(input.Messages) != 4 {
			os.Exit(51)
		}
		calls := input.Messages[1].ToolCalls
		if len(calls) != 2 || calls[0].ID == "" || calls[1].ID == "" ||
			calls[0].ID != input.Messages[2].ToolCallID || calls[1].ID != last.ToolCallID {
			os.Exit(52)
		}
		result = fmt.Sprintf(`{"text":%q,"tool_calls":[]}`, input.Messages[2].Content.Text+" / "+last.Content.Text)
	default:
		os.Exit(53)
	}
	fmt.Printf("{\"type\":\"end\",\"stopReason\":\"end_turn\",\"usage\":{\"input_tokens\":13,\"output_tokens\":5},\"structuredOutput\":%s}\n", result)
	if model == "exit-after-output" {
		os.Exit(55)
	}
}

func TestClientToolsAcrossTurns(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	a := fixture(t)
	run := lmbp.TaskRun{Model: "m", Tools: []lmbp.Tool{sheetTool()}, Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text("read both sheets")}}}
	var text strings.Builder
	var calls []lmbp.ToolCall
	out := &backend.Emitter{Emit: func(d lmbp.TaskDelta) error {
		text.WriteString(d.Text)
		calls = append(calls, d.ToolCalls...)
		return nil
	}}
	done, err := a.Execute(ctx, run, out)
	if err != nil || done.FinishReason != "tool_calls" || len(calls) != 2 || text.String() != "Reading both sheets." || done.Usage.PromptTokens != 13 {
		t.Fatalf("first turn: %+v %q %+v %v", done, text.String(), calls, err)
	}
	for i, name := range []string{"Revenue", "Expenses"} {
		c := calls[i]
		if c.Index == nil || *c.Index != i || c.ID == "" || c.Type != "function" || c.Function.Name != "read_sheet" || c.Function.Arguments != fmt.Sprintf(`{"sheet":%q}`, name) {
			t.Fatalf("call %d: %+v", i, c)
		}
	}
	if calls[0].ID == calls[1].ID {
		t.Fatal("duplicate call ID")
	}
	run.Messages = append(run.Messages,
		lmbp.Message{Role: "assistant", Content: lmbp.Text(text.String()), ToolCalls: calls},
		lmbp.Message{Role: "tool", ToolCallID: calls[0].ID, Content: lmbp.Text("1290")},
		lmbp.Message{Role: "tool", ToolCallID: calls[1].ID, Content: lmbp.Text("402")})
	text.Reset()
	calls = nil
	done, err = a.Execute(ctx, run, out)
	if err != nil || done.FinishReason != "stop" || text.String() != "1290 / 402" || len(calls) != 0 {
		t.Fatalf("continuation: %+v %q %+v %v", done, text.String(), calls, err)
	}

	run.Model = "exit-after-output"
	run.Messages = run.Messages[:1]
	text.Reset()
	if _, err = a.Execute(ctx, run, out); err == nil || len(calls) != 0 || text.Len() != 0 {
		t.Fatalf("emitted a failed process response: %v", err)
	}
}
