package antigravity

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

const sheetParameters = `{"type":"object","properties":{"sheet":{"type":"string"}},"required":["sheet"]}`

// playStructuredTurn implements the stream-json contract in the test binary.
func playStructuredTurn(prompt, schemaPath, model string) {
	_, records, ok := strings.Cut(prompt, "\n\n")
	var input struct {
		Tools    []lmbp.FunctionDef `json:"client_tools"`
		Messages []lmbp.Message     `json:"messages"`
	}
	schema, err := os.ReadFile(schemaPath)
	if err != nil || !json.Valid(schema) || !strings.Contains(string(schema), `"enum":["read_sheet"]`) ||
		!ok || json.Unmarshal([]byte(records), &input) != nil || len(input.Messages) == 0 ||
		len(input.Tools) != 1 || input.Tools[0].Name != "read_sheet" || string(input.Tools[0].Parameters) != sheetParameters {
		os.Exit(51)
	}
	reply := json.RawMessage(`{"text":"Reading the sheet.","tool_calls":[{"name":"read_sheet","arguments":{"sheet":"Payroll"}}]}`)
	last := input.Messages[len(input.Messages)-1]
	if last.Role == "tool" {
		if len(input.Messages) != 3 || input.Messages[1].Role != "assistant" || len(input.Messages[1].ToolCalls) != 1 {
			os.Exit(52)
		}
		call := input.Messages[1].ToolCalls[0]
		if last.ToolCallID == "" || call.ID != last.ToolCallID || call.Function.Name != "read_sheet" {
			os.Exit(53)
		}
		reply = json.RawMessage(fmt.Sprintf(`{"text":%q,"tool_calls":[]}`, last.Content.Text))
	}

	// These channels can both contain JSON-looking text unrelated to the typed result.
	fmt.Println(`{"event":"step_update","step_update":{"conversation_id":"session","step_type":"agent_response","text_delta":"intermediate commentary"}}`)
	if model == "finish-without-result" {
		fmt.Println(`{"event":"step_update","step_update":{"conversation_id":"session","step_type":"finish","state":"DONE"}}`)
		return
	}
	fmt.Println(`{"event":"step_update","step_update":{"conversation_id":"session","step_type":"tool","tool_name":"finish"}}`)
	result := map[string]any{
		"conversation_id": "session", "status": "SUCCESS", "response": string(reply),
		"structured_output": reply, "usage": map[string]int{"input_tokens": 11, "output_tokens": 7},
	}
	switch model {
	case "missing-structured":
		delete(result, "structured_output")
	case "partial":
		result["finished_reason"] = "print_timeout"
	case "wrong-session":
		result["conversation_id"] = "other"
	case "cancelled":
		result["status"] = "CANCELED"
	}
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"event": "result", "result": result})
	if model == "exit-after-result" {
		os.Exit(54)
	}
}

func TestClientToolsContinueFromResult(t *testing.T) {
	a := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	tool := lmbp.Tool{Type: "function", Function: lmbp.FunctionDef{Name: "read_sheet", Parameters: json.RawMessage(sheetParameters)}}
	run := lmbp.TaskRun{Model: "m", Tools: []lmbp.Tool{tool}, Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text("read Payroll")}}}
	var text strings.Builder
	var calls []lmbp.ToolCall
	out := &backend.Emitter{Emit: func(d lmbp.TaskDelta) error {
		text.WriteString(d.Text)
		calls = append(calls, d.ToolCalls...)
		return nil
	}}
	done, err := a.Execute(ctx, run, out)
	if err != nil || done.FinishReason != "tool_calls" || len(calls) != 1 || text.String() != "Reading the sheet." || done.Usage == nil || done.Usage.PromptTokens != 11 {
		t.Fatalf("first turn: %+v %q %+v %v", done, text.String(), calls, err)
	}
	call := calls[0]
	if call.ID == "" || call.Index == nil || *call.Index != 0 || call.Function.Name != "read_sheet" || call.Function.Arguments != `{"sheet":"Payroll"}` {
		t.Fatalf("unexpected client call: %+v", call)
	}
	run.Messages = append(run.Messages,
		lmbp.Message{Role: "assistant", Content: lmbp.Text(text.String()), ToolCalls: calls},
		lmbp.Message{Role: "tool", ToolCallID: call.ID, Content: lmbp.Text("Payroll total 821")})
	text.Reset()
	calls = nil
	done, err = a.Execute(ctx, run, out)
	if err != nil || done.FinishReason != "stop" || len(calls) != 0 || text.String() != "Payroll total 821" {
		t.Fatalf("tool result: %+v %q %+v %v", done, text.String(), calls, err)
	}

	// The existing text stream stays usable when the client explicitly disables tools.
	run.Messages = []lmbp.Message{{Role: "user", Content: lmbp.Text("hello")}}
	run.ToolChoice = json.RawMessage(`"none"`)
	text.Reset()
	done, err = a.Execute(ctx, run, out)
	if err != nil || done.FinishReason != "stop" || len(calls) != 0 || text.String() != "hello world" {
		t.Fatalf("tool_choice none: %+v %q %v", done, text.String(), err)
	}
}

func TestClientToolsRequireSuccessfulStructuredResult(t *testing.T) {
	for model, code := range map[string]string{
		"missing-structured": lmbp.ErrUpstream, "exit-after-result": lmbp.ErrUpstream,
		"wrong-session": lmbp.ErrUpstream, "cancelled": lmbp.ErrCancelled, "partial": lmbp.ErrTimeout, "finish-without-result": lmbp.ErrUpstream,
	} {
		t.Run(model, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			run := lmbp.TaskRun{Model: model, Tools: []lmbp.Tool{{Type: "function", Function: lmbp.FunctionDef{Name: "read_sheet", Parameters: json.RawMessage(sheetParameters)}}},
				Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text("read Payroll")}}}
			_, err := fixture(t).Execute(ctx, run, &backend.Emitter{Emit: func(lmbp.TaskDelta) error {
				t.Fatal("emitted output from an invalid or incomplete result")
				return nil
			}})
			if fail := backend.ErrorBody(err); fail == nil || fail.Code != code {
				t.Fatalf("failure: %+v, want %s", fail, code)
			}
		})
	}
}

func TestRecordedStructuredFinish(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	run := lmbp.TaskRun{
		Model:    "sample-recorded-structured-finish",
		Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text("Look up demo")}},
		Tools:    []lmbp.Tool{{Type: "function", Function: lmbp.FunctionDef{Name: "lookup_test_value"}}},
	}
	var calls []lmbp.ToolCall
	done, err := fixture(t).Execute(ctx, run, &backend.Emitter{Emit: func(d lmbp.TaskDelta) error {
		if d.Text != "" {
			t.Fatalf("unexpected intermediate text: %q", d.Text)
		}
		calls = append(calls, d.ToolCalls...)
		return nil
	}})
	if err != nil || done == nil || done.FinishReason != "tool_calls" || len(calls) != 1 {
		t.Fatalf("recorded turn: %+v, %v calls, %v", done, len(calls), err)
	}
	if calls[0].ID == "" || calls[0].Function.Name != "lookup_test_value" || calls[0].Function.Arguments != `{"label":"demo"}` {
		t.Fatalf("unexpected client call: %+v", calls[0])
	}
}
