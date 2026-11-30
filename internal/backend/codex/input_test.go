package codex

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/lmbp"
)

func TestCodexInputKeepsImageOrderAndToolHistory(t *testing.T) {
	first := []byte("first image")
	second := bytes.Repeat([]byte{0xde, 0xad}, 1<<19)
	imagePart := func(b []byte) lmbp.ContentPart {
		return lmbp.ContentPart{Type: "image_url", ImageURL: &lmbp.ImageURL{URL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(b)}}
	}
	messages := []lmbp.Message{
		{Role: "assistant", ToolCalls: []lmbp.ToolCall{{ID: "chart", Type: "function", Function: lmbp.FunctionCall{Name: "plot"}}}},
		{Role: "tool", ToolCallID: "chart", Content: lmbp.Content{Parts: []lmbp.ContentPart{imagePart(first)}}},
		{Role: "user", Content: lmbp.Content{Parts: []lmbp.ContentPart{{Type: "text", Text: "Compare "}, imagePart(second), {Type: "text", Text: " with the previous plot."}}}},
	}
	items, err := codexInput(t.TempDir(), messages, true, nil)
	if err != nil || len(items) != 3 {
		t.Fatalf("native input items: count=%d err=%v", len(items), err)
	}
	prompt := items[0].Text
	if !strings.Contains(prompt, `"name":"plot","tool_call_id":"chart"`) || !strings.Contains(prompt, "[Image 1]") || !strings.Contains(prompt, "[user]\nCompare [Image 2] with the previous plot.") {
		t.Fatalf("missing image references or tool history: %.500s", prompt)
	}
	wire, err := json.Marshal(items)
	if err != nil || len(wire) > 2048 || strings.Contains(prompt, "base64,") {
		t.Fatalf("image bytes leaked into RPC input: size=%d err=%v", len(wire), err)
	}
	for i, want := range [][]byte{first, second} {
		item := items[i+1]
		got, err := os.ReadFile(item.Path)
		if item.Type != "localImage" || err != nil || !bytes.Equal(got, want) {
			t.Fatalf("attachment %d: type=%s bytes=%d err=%v", i+1, item.Type, len(got), err)
		}
	}
	if messages[1].Content.Parts[0].ImageURL == nil || messages[2].Content.Parts[1].ImageURL == nil {
		t.Fatal("source history was modified")
	}
}

func TestCodexImageInputErrors(t *testing.T) {
	for _, tc := range []struct{ uri, code string }{
		{"https://example.com/image.png", lmbp.ErrUnsupported},
		{"data:text/plain;base64,WA==", lmbp.ErrBadRequest},
		{"data:image/png;base64,", lmbp.ErrBadRequest},
		{"data:image/png;base64,X", lmbp.ErrBadRequest},
		{"data:image/png;base64,?!", lmbp.ErrBadRequest},
	} {
		_, err := writeInputImage(t.TempDir(), tc.uri)
		if fail := backend.ErrorBody(err); fail == nil || fail.Code != tc.code {
			t.Errorf("%s: %v", tc.uri, fail)
		}
	}
}
