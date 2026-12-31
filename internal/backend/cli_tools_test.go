package backend

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tyro668/avora/internal/lmbp"
)

func testSheetFunction() lmbp.Tool {
	strict := true
	return lmbp.Tool{Type: "function", Function: lmbp.FunctionDef{
		Name: "read_sheet", Description: "Read a worksheet by name", Strict: &strict,
		Parameters: json.RawMessage(`{"type":"object","properties":{"sheet":{"$ref":"#/$defs/name"}},"required":["sheet"],"$defs":{"name":{"type":"string"}}}`),
	}}
}

func TestClientToolChoiceAndValidation(t *testing.T) {
	offered := []lmbp.Tool{testSheetFunction(), {Type: "function", Function: lmbp.FunctionDef{Name: "list_sheets"}}}
	selectTools := func(choice string) (*ClientTools, error) {
		return SelectClientTools(lmbp.TaskRun{Tools: offered, ToolChoice: json.RawMessage(choice)}, ObjectToolArguments)
	}
	disabled, err := selectTools(`"none"`)
	if err != nil || disabled != nil {
		t.Fatal(disabled, err)
	}
	if _, err := selectTools(`{"type":"function","function":{"name":"absent"}}`); err == nil {
		t.Fatal("accepted unoffered choice")
	}
	tools, err := selectTools(`{"type":"function","function":{"name":"read_sheet"}}`)
	if err != nil || !tools.required || len(tools.definitions) != 1 || !strings.Contains(tools.ResponseSchema(), `"minItems":1`) {
		t.Fatal(tools, err)
	}
	sink := &Emitter{Emit: func(lmbp.TaskDelta) error { t.Fatal("emitted an incomplete or invalid batch"); return nil }}
	for _, data := range []string{
		`null`, `{"text":"will do it","tool_calls":[]}`,
		`{"text":"partial","tool_calls":[{"name":"read_sheet","arguments":{"sheet":"A"}},{"name":"list_sheets","arguments":{}}]}`,
		`{"text":"","tool_calls":[{"name":"read_sheet","arguments":[]}]}`,
		`{"text":"","tool_calls":[{"name":"read_sheet","arguments":{"sheet":1}}]}`,
	} {
		if _, err := tools.Finish("CLI", json.RawMessage(data), &lmbp.TaskDone{FinishReason: "stop"}, sink); err == nil {
			t.Fatalf("accepted %s", data)
		}
	}
	if done, err := tools.Finish("CLI", nil, &lmbp.TaskDone{FinishReason: "length"}, sink); err != nil || done.FinishReason != "length" {
		t.Fatal(done, err)
	}
}

func TestFieldArgumentsRejectInvalidBatch(t *testing.T) {
	tools, err := SelectClientTools(lmbp.TaskRun{Tools: []lmbp.Tool{testSheetFunction()}}, FieldListToolArguments)
	if err != nil {
		t.Fatal(err)
	}
	sink := &Emitter{Emit: func(lmbp.TaskDelta) error { t.Fatal("released invalid batch"); return nil }}
	for _, bad := range []string{
		`null`, `"{}"`, `{"fields":null}`, `{"fields":[],"other":1}`, `{"fields":[{}]}`,
		`{"fields":[{"key":"sheet","value":4}]}`,
		`{"fields":[{"key":"sheet","value":{"bad":true}}]}`,
		`{"fields":[{"key":"sheet","value":"A"},{"key":"sheet","value":"B"}]}`,
	} {
		result := `{"text":"opening","tool_calls":[{"name":"read_sheet","arguments":{"fields":[{"key":"sheet","value":"A"}]}},{"name":"read_sheet","arguments":` + bad + `}]}`
		if _, err := tools.Finish("Codex", json.RawMessage(result), &lmbp.TaskDone{FinishReason: "stop"}, sink); err == nil {
			t.Fatalf("accepted invalid arguments %s", bad)
		}
	}
}

func TestFieldArgumentsPreserveJSONValues(t *testing.T) {
	tools, err := SelectClientTools(lmbp.TaskRun{Tools: []lmbp.Tool{{Type: "function", Function: lmbp.FunctionDef{Name: "batch"}}}}, FieldListToolArguments)
	if err != nil {
		t.Fatal(err)
	}
	reply := json.RawMessage(`{"text":"","tool_calls":[{"name":"batch","arguments":{"fields":[
		{"key":"script","value":"one\n\"two\"\\three\t四"},
		{"key":"rows","value":[true,null,9007199254740993,{"fields":[{"key":"fields","value":[]},{"key":"","value":{"fields":[]}}]}]},
		{"key":"literal","value":"{\"x\": false}"}
	]}}]}`)
	if err := validateStrictArguments(json.RawMessage(tools.ResponseSchema()), reply); err != nil {
		t.Fatal(err)
	}
	var calls []lmbp.ToolCall
	out := &Emitter{Emit: func(d lmbp.TaskDelta) error {
		calls = append(calls, d.ToolCalls...)
		return nil
	}}
	done, err := tools.Finish("Codex", reply, &lmbp.TaskDone{FinishReason: "stop"}, out)
	if err != nil || done.FinishReason != "tool_calls" || len(calls) != 1 {
		t.Fatalf("unexpected batch: done=%+v calls=%+v err=%v", done, calls, err)
	}
	want := `{"literal":"{\"x\": false}","rows":[true,null,9007199254740993,{"":{},"fields":[]}],"script":"one\n\"two\"\\three\t四"}`
	if calls[0].Function.Arguments != want {
		t.Fatalf("arguments changed: got %s, want %s", calls[0].Function.Arguments, want)
	}
}

func TestResponseSchemaIsSingleLineForWindowsCmd(t *testing.T) {
	for _, shape := range []ToolArgumentFormat{ObjectToolArguments, FieldListToolArguments} {
		tools, err := SelectClientTools(lmbp.TaskRun{Tools: []lmbp.Tool{testSheetFunction()}}, shape)
		if err != nil {
			t.Fatal(err)
		}
		schema := tools.ResponseSchema()
		if strings.ContainsAny(schema, "\r\n\t") {
			t.Fatalf("shape %d: ResponseSchema must be single-line compact JSON for Windows .cmd argv, got %q", shape, schema)
		}
		if !json.Valid([]byte(schema)) {
			t.Fatalf("shape %d: ResponseSchema is invalid JSON: %s", shape, schema)
		}
	}
}

func TestToolFormatErrorsAreDistinctAndPrivate(t *testing.T) {
	tools, err := SelectClientTools(lmbp.TaskRun{Tools: []lmbp.Tool{testSheetFunction()}}, ObjectToolArguments)
	if err != nil {
		t.Fatal(err)
	}
	for _, locale := range []string{"zh", "en"} {
		t.Run(locale, func(t *testing.T) {
			t.Setenv("AVORA_LANG", locale)
			seen := map[string]bool{}
			for data, want := range map[string]Failure{
				`{"text":"private-value","tool_calls":[`:     invalidToolJSON,
				`{"text":"private-value","tool_calls":null}`: InvalidToolResponse,
			} {
				_, err := tools.FinishJSON("test", json.RawMessage(data), &lmbp.TaskDone{FinishReason: "stop"}, nil)
				if err != want {
					t.Fatalf("wrong error %v", err)
				}
				e := ErrorBody(err)
				if e.Code != lmbp.ErrUpstream || !strings.HasPrefix(e.Message, "PROTOCOL_MISMATCH:") || strings.Contains(e.Message, "private-value") || seen[e.Message] {
					t.Fatalf("unsafe or ambiguous error: %+v", e)
				}
				seen[e.Message] = true
			}
		})
	}
}
