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
		return SelectClientTools(lmbp.TaskRun{Tools: offered, ToolChoice: json.RawMessage(choice)})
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
