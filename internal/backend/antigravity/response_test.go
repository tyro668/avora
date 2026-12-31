package antigravity

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/acp"
	"github.com/tyro668/avora/internal/lmbp"
)

func TestStructuredAnswerBoundaries(t *testing.T) {
	const svg = `<svg width="10">
  <rect width="10"/>
</svg>`
	const answer = `{"text":"<svg width=\"10\">\n  <rect width=\"10\"/>\n</svg>","tool_calls":[]}`
	const proposal = `{"text":"","tool_calls":[{"name":"read_sheet","arguments":{"sheet":"A"}}]}`
	type chunk struct{ id, text string }
	for _, tc := range []struct {
		name     string
		chunks   []chunk
		choice   string
		wantText string
		wantCall bool
	}{
		{"verbatim-split-header", []chunk{{"m", "AVO"}, {"m", "RA_TEXT\r"}, {"m", "\n" + svg}}, "", svg, false},
		{"verbatim-json-is-data", []chunk{{"m", textHeader + "\n" + proposal}}, "", proposal, false},
		{"reject-empty-text", []chunk{{"m", textHeader + "\n "}}, "", "", false},
		{"required-rejects-verbatim", []chunk{{"m", textHeader + "\n" + svg}}, `"required"`, "", false},
		{"named-rejects-verbatim", []chunk{{"m", textHeader + "\n" + svg}}, `{"type":"function","function":{"name":"read_sheet"}}`, "", false},
		{"single", []chunk{{"m", answer}}, "", svg, false},
		{"different-messages", []chunk{{"first", "Preparing the file."}, {"last", answer[:20]}, {"last", answer[20:]}}, "", svg, false},
		{"json-fence", []chunk{{"m", "```json\r\n" + answer + "\r\n```\n"}}, "", svg, false},
		{"last-tool-only", []chunk{{"a", "Checking."}, {"b", proposal}}, `"required"`, "", true},
		{"separate-malformed-suffix", []chunk{{"a", proposal}, {"b", "{"}}, "", "", false},
		{"never-join-two-messages", []chunk{{"a", proposal[:10]}, {"b", proposal[10:]}}, "", "", false},
		{"prose-before-call", []chunk{{"m", "An example:\n" + proposal}}, "", "", false},
		{"trailing-prose", []chunk{{"m", proposal + "\nDone"}}, "", "", false},
		{"truncated-fence", []chunk{{"m", "```json\n" + proposal}}, "", "", false},
		{"trailing-prose-fence", []chunk{{"m", "```json\n" + proposal + "\n```\nNext"}}, "", "", false},
		{"wrong-tool", []chunk{{"m", "```json\n" + strings.Replace(proposal, "read_sheet", "write_sheet", 1) + "\n```"}}, "", "", false},
		{"two-objects", []chunk{{"m", answer + proposal}}, "", "", false},
		{"required-rejects-answer", []chunk{{"m", answer}}, `"required"`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := request("sample")
			r.Tools = []lmbp.Tool{{Type: "function", Function: lmbp.FunctionDef{Name: "read_sheet", Parameters: json.RawMessage(sheetParameters)}}}
			r.ToolChoice = json.RawMessage(tc.choice)
			tools, err := backend.SelectClientTools(r, backend.ObjectToolArguments)
			if err != nil {
				t.Fatal(err)
			}
			var text, preview strings.Builder
			var calls []lmbp.ToolCall
			tr := turn{id: "here", tools: tools, out: &backend.Emitter{Preview: func(kind, s string) {
				if kind == "raw" {
					preview.WriteString(s)
				}
			}, Emit: func(d lmbp.TaskDelta) error {
				text.WriteString(d.Text)
				calls = append(calls, d.ToolCalls...)
				return nil
			}}}
			for _, c := range tc.chunks {
				line, _ := json.Marshal(map[string]any{"sessionId": "here", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": c.id, "content": acp.Block{Type: "text", Text: c.text}}})
				if err := tr.update(line); err != nil {
					t.Fatal(err)
				}
			}
			if strings.Contains(preview.String(), textHeader) {
				t.Fatalf("leaked internal marker: %q", preview.String())
			}
			if text.Len() != 0 || len(calls) != 0 {
				t.Fatal("draft escaped before terminal response")
			}
			done, err := tr.finish(promptResult{StopReason: "end_turn"})
			if tc.wantText == "" && !tc.wantCall {
				if err == nil || done != nil || text.Len() != 0 || len(calls) != 0 {
					t.Fatalf("accepted invalid reply: %v %q %+v", err, text.String(), calls)
				}
				return
			}
			if err != nil || done == nil || text.String() != tc.wantText {
				t.Fatalf("result %+v error %v text %q", done, err, text.String())
			}
			if tc.wantCall {
				if len(calls) != 1 || calls[0].Function.Name != "read_sheet" || done.FinishReason != "tool_calls" {
					t.Fatal(done, calls)
				}
			} else if len(calls) != 0 || done.FinishReason != "stop" {
				t.Fatal(done, calls)
			}
		})
	}
}

func TestDraftBoundIncludesEarlierMessages(t *testing.T) {
	d := responseDraft{total: backend.MaxOutputBytes - 4}
	if err := d.append("first", "abcd", nil); err != nil {
		t.Fatal(err)
	}
	if err := d.append("next", "e", nil); err != backend.Failure("OUTPUT_LIMIT_EXCEEDED") {
		t.Fatalf("wrong limit: %v", err)
	}
}

func TestToolPromptRespectsChoice(t *testing.T) {
	for _, locale := range []string{"zh", "en"} {
		t.Run(locale, func(t *testing.T) {
			t.Setenv("AVORA_LANG", locale)
			for _, choice := range []string{`"auto"`, `"none"`, `"required"`, `{"type":"function","function":{"name":"read_sheet"}}`} {
				r := request("hello")
				r.ToolChoice = json.RawMessage(choice)
				r.Tools = []lmbp.Tool{{Type: "function", Function: lmbp.FunctionDef{Name: "read_sheet", Parameters: json.RawMessage(sheetParameters)}}}
				tools, err := backend.SelectClientTools(r, backend.ObjectToolArguments)
				if err != nil {
					t.Fatal(err)
				}
				prompt, err := responsePrompt(r.Messages, tools)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(prompt, textHeader) != (choice == `"auto"`) || strings.Contains(prompt, "output_schema") != (choice != `"none"`) {
					t.Errorf("wrong instructions for %s: %q", choice, prompt)
				}
			}
		})
	}
}
