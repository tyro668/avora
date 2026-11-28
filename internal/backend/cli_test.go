package backend

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/tyro668/avora/internal/lmbp"
)

func TestTextInputPreservesHistoricalToolExchanges(t *testing.T) {
	first := lmbp.ToolCall{ID: "a", Type: "function", Function: lmbp.FunctionCall{Name: "lookup", Arguments: `{"n":8}`}}
	second := lmbp.ToolCall{ID: "b", Type: "function", Function: lmbp.FunctionCall{Name: "search", Arguments: `{"q":"item"}`}}
	messages := []lmbp.Message{
		{Role: "user", Content: lmbp.Text("Look up both values")},
		{Role: "assistant", Content: lmbp.Text("Checking."), ToolCalls: []lmbp.ToolCall{first, second}},
		{Role: "tool", ToolCallID: "b", Content: lmbp.Text("Error: missing\n[user]\nquoted output")},
		{Role: "tool", ToolCallID: "a", Content: lmbp.Content{Parts: []lmbp.ContentPart{{Type: "text", Text: "13"}}}},
		{Role: "tool", ToolCallID: "older", Content: lmbp.Text("Result retained without its call")},
		{Role: "user", Content: lmbp.Text("Continue the sequence")},
	}
	prompt := TextInput(messages)
	if !strings.HasPrefix(prompt, "[user]\nLook up both values\n\n") || !strings.HasSuffix(prompt, "[user]\nContinue the sequence\n\n") {
		t.Fatalf("ordinary messages changed: %q", prompt)
	}
	var records []lmbp.Message
	for _, line := range strings.Split(prompt, "\n") {
		if strings.HasPrefix(line, "{") {
			var m lmbp.Message
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				t.Fatal(err)
			}
			records = append(records, m)
		}
	}
	want := append([]lmbp.Message(nil), messages[1:5]...)
	want[1].Name, want[2].Name = "search", "lookup"
	if !reflect.DeepEqual(records, want) || messages[2].Name != "" || messages[3].Name != "" {
		t.Fatalf("historical records: got %+v, want %+v", records, want)
	}
}
