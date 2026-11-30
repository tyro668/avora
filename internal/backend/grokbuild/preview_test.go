package grokbuild

import (
	"testing"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/lmbp"
)

func TestStructuredStreamLocalPreviewDoesNotLeakToEmit(t *testing.T) {
	var emitted []lmbp.TaskDelta
	var thoughts, raws string
	out := &backend.Emitter{
		Emit: func(d lmbp.TaskDelta) error {
			emitted = append(emitted, d)
			return nil
		},
		Preview: func(kind, text string) {
			switch kind {
			case "thought":
				thoughts += text
			case "raw":
				raws += text
			}
		},
	}
	s := newStream(out)
	s.structured = true

	lines := []string{
		`{"type":"available_commands","tools":[],"commands":[]}`,
		`{"type":"thought","data":"先分析表结构"}`,
		`{"type":"thought","data":"，再构造查询"}`,
		`{"type":"text","data":"{\"text\":\"\",\"tool_calls\":"}`,
		`{"type":"text","data":"[{\"name\":\"query\",\"arguments\":{}}]}"}`,
		`{"type":"end","stopReason":"end_turn","structuredOutput":{"text":"","tool_calls":[{"name":"query","arguments":{}}]}}`,
	}
	for _, line := range lines {
		if err := s.consume([]byte(line)); err != nil {
			t.Fatalf("consume(%s): %v", line, err)
		}
	}
	if len(emitted) != 0 {
		t.Fatalf("structured mode must not emit unvalidated deltas to LMBP, got %+v", emitted)
	}
	if thoughts != "先分析表结构，再构造查询" {
		t.Fatalf("unexpected thoughts preview: %q", thoughts)
	}
	if raws != `{"text":"","tool_calls":[{"name":"query","arguments":{}}]}` {
		t.Fatalf("unexpected raw preview: %q", raws)
	}
	if s.done == nil || len(s.result) == 0 {
		t.Fatalf("expected terminal structured result, got done=%+v result=%s", s.done, s.result)
	}
}
