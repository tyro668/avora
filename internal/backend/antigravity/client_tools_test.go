package antigravity

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/lmbp"
)

const sheetParameters = `{"type":"object","properties":{"sheet":{"type":"string"}},"required":["sheet"]}`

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
	for test, code := range map[string]string{
		"missing-structured": lmbp.ErrUpstream, "extra-field": lmbp.ErrUpstream,
		"wrong-session": lmbp.ErrUpstream, "cancelled": lmbp.ErrCancelled, "partial": lmbp.ErrUpstream, "missing-terminal": lmbp.ErrUpstream,
	} {
		t.Run(test, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			run := lmbp.TaskRun{Model: "m", Tools: []lmbp.Tool{{Type: "function", Function: lmbp.FunctionDef{Name: "read_sheet", Parameters: json.RawMessage(sheetParameters)}}},
				Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text(test)}}}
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

func TestFinishNotificationBeforeStructuredSVG(t *testing.T) {
	a := fixture(t)
	run := request("finish-svg")
	run.Tools = []lmbp.Tool{{Type: "function", Function: lmbp.FunctionDef{Name: "read_sheet", Parameters: json.RawMessage(sheetParameters)}}}
	var text strings.Builder
	done, err := a.Execute(context.Background(), run, &backend.Emitter{Emit: func(d lmbp.TaskDelta) error {
		if len(d.ToolCalls) != 0 {
			t.Fatal("internal finish escaped to client")
		}
		text.WriteString(d.Text)
		return nil
	}})
	if err != nil || done == nil || done.FinishReason != "stop" || text.String() != "<svg><circle r='8'/></svg>" || done.Usage == nil || done.Usage.PromptTokens != 11 {
		t.Fatalf("SVG after finish: %q %+v %v", text.String(), done, err)
	}
}
