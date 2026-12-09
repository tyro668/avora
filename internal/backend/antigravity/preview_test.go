package antigravity

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/lmbp"
)

func TestStructuredStreamLocalPreviewDoesNotLeakToEmit(t *testing.T) {
	dir := t.TempDir()
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	var emitted []lmbp.TaskDelta
	var raws string
	out := &backend.Emitter{
		Emit: func(d lmbp.TaskDelta) error {
			emitted = append(emitted, d)
			return nil
		},
		Preview: func(kind, text string) {
			if kind == "raw" {
				raws += text
			}
		},
	}
	s := &stream{out: out, dir: realDir, structured: true}

	// JSON-encode the cwd: on Windows the temp path contains backslashes.
	cwdJSON, err := json.Marshal(realDir)
	if err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"event":"init","conversation_id":"sess_1","init":{"cwd":` + string(cwdJSON) + `,"agent":"avora-inference"}}`,
		`{"event":"step_update","step_update":{"conversation_id":"sess_1","state":"ACTIVE","step_type":"agent_response","text_delta":"{\"text\":\"草稿\""}}`,
		`{"event":"step_update","step_update":{"conversation_id":"sess_1","state":"DONE","step_type":"finish"}}`,
		`{"event":"result","result":{"conversation_id":"sess_1","status":"SUCCESS","structured_output":{"text":"完成","tool_calls":[]}}}`,
	}
	for _, line := range lines {
		if err := s.consume([]byte(line)); err != nil {
			t.Fatalf("consume(%s): %v", line, err)
		}
	}
	if len(emitted) != 0 {
		t.Fatalf("structured mode must not emit unvalidated deltas to LMBP, got %+v", emitted)
	}
	if raws != `{"text":"草稿"` {
		t.Fatalf("unexpected raw preview: %q", raws)
	}
	if s.done == nil || len(s.structuredOutput) == 0 {
		t.Fatalf("expected structured output on result, got done=%+v out=%s", s.done, s.structuredOutput)
	}
}
