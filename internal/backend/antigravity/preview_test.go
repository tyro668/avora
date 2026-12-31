package antigravity

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/acp"
	"github.com/tyro668/avora/internal/lmbp"
)

func request(prompt string) lmbp.TaskRun {
	return lmbp.TaskRun{Model: "m", Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text(prompt)}}}
}

func TestStructuredStreamLocalPreviewDoesNotLeakToEmit(t *testing.T) {
	a := fixture(t)
	run := request("extra-field")
	run.Tools = []lmbp.Tool{{Type: "function", Function: lmbp.FunctionDef{Name: "read_sheet", Parameters: json.RawMessage(sheetParameters)}}}
	var draft strings.Builder
	_, err := a.Execute(context.Background(), run, &backend.Emitter{
		Emit: func(d lmbp.TaskDelta) error { t.Fatalf("invalid draft emitted: %+v", d); return nil },
		Preview: func(kind, text string) {
			if kind == "raw" {
				draft.WriteString(text)
			}
		},
	})
	if err == nil || !strings.Contains(draft.String(), `"extra":true`) {
		t.Fatalf("err=%v draft=%q", err, draft.String())
	}
}

func TestWarmServerFreshSession(t *testing.T) {
	a := fixture(t).(*Adapter)
	var phases []backend.ConnectionPhase
	run := func(prompt string) []string {
		t.Helper()
		var answer, thought strings.Builder
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := a.Execute(ctx, request("inspect-session "+prompt), &backend.Emitter{
			Emit:       func(d lmbp.TaskDelta) error { answer.WriteString(d.Text); return nil },
			Connection: func(phase backend.ConnectionPhase) { phases = append(phases, phase) },
			Preview: func(kind, text string) {
				if kind == "thought" {
					thought.WriteString(text)
				}
			},
		})
		parts := strings.Split(answer.String(), "|")
		if err != nil || len(parts) != 3 || thought.String() != "preview" || strings.Contains(answer.String(), "late") {
			t.Fatalf("err=%v body=%q thought=%q", err, parts, thought.String())
		}
		if _, err := os.Stat(parts[2]); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("session workspace still present")
		}
		return parts
	}
	first := run("")
	next := run("")
	if first[0] != next[0] || first[1] == next[1] || first[2] == next[2] {
		t.Fatalf("unexpected server reuse: %v %v", first, next)
	}
	if !slices.Equal(phases, []backend.ConnectionPhase{backend.Connecting, backend.Processing, backend.Connecting, backend.Processing}) {
		t.Fatal(phases)
	}
	processDir := a.Idle().Process().Cmd.Dir
	a.Close()
	if _, err := os.Stat(processDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("worker survived Close")
	}
}

func TestStaleProcessOnlyRetriesBeforePrompt(t *testing.T) {
	a := fixture(t).(*Adapter)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	var phases []backend.ConnectionPhase
	out := &backend.Emitter{Emit: func(lmbp.TaskDelta) error { return nil }, Connection: func(phase backend.ConnectionPhase) { phases = append(phases, phase) }}
	if _, err := a.Execute(ctx, request("inspect-session exit-after-close"), out); err != nil {
		t.Fatal(err)
	}
	a.Idle().Process().Kill()
	phases = nil
	if _, err := a.Execute(ctx, request("hello"), out); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(phases, []backend.ConnectionPhase{backend.Connecting, backend.Retrying, backend.Processing}) {
		t.Fatal(phases)
	}
	phases = nil
	if _, err := a.Execute(ctx, request("wrong-id"), out); err == nil || a.Idle() != nil || slices.Contains(phases, backend.Retrying) {
		t.Fatalf("invalid response: %v %v", err, phases)
	}
}

func TestPromptCancellation(t *testing.T) {
	a := fixture(t).(*Adapter)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := a.Execute(ctx, request("cancel-me"), &backend.Emitter{Emit: func(lmbp.TaskDelta) error { cancel(); return nil }})
	if !errors.Is(err, context.Canceled) || a.Idle() != nil {
		t.Fatalf("cancel: %v", err)
	}
	home, _ := a.userHomeDir()
	if b, err := os.ReadFile(filepath.Join(home, "cancelled")); err != nil || string(b) != "1" {
		t.Fatalf("session/cancel was not received: %s %v", b, err)
	}
}

func TestRPCFailures(t *testing.T) {
	a := fixture(t).(*Adapter)
	for prompt, want := range map[string]string{"quota": "QUOTA_EXHAUSTED", "rate-limited": "PROVIDER_RATE_LIMITED", "wrong-id": "PROTOCOL_MISMATCH"} {
		_, err := a.Execute(context.Background(), request(prompt), &backend.Emitter{Emit: func(lmbp.TaskDelta) error { t.Fatal("unexpected output"); return nil }})
		if err == nil || err.Error() != want || a.Idle() != nil {
			t.Fatalf("%v: %v", prompt, err)
		}
	}
}

func TestInlineImages(t *testing.T) {
	a := fixture(t)
	h := a.Probe(context.Background())
	if !slices.Contains(h.VisionModels, "m") {
		t.Fatalf("image capability not advertised: %+v", h)
	}
	msg := request("")
	parts := []lmbp.ContentPart{{Type: "text", Text: "check-image"}, {Type: "image_url", ImageURL: &lmbp.ImageURL{URL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(make([]byte, 1<<20))}}}
	msg.Messages[0].Content = lmbp.Content{Parts: parts}
	var text strings.Builder
	_, err := a.Execute(context.Background(), msg, &backend.Emitter{Emit: func(d lmbp.TaskDelta) error { text.WriteString(d.Text); return nil }})
	if err != nil || text.String() != "image" || parts[1].ImageURL == nil {
		t.Fatalf("image: %v %q", err, text.String())
	}
	for _, url := range []string{"data:image/png;base64,%%%", "data:text/html;base64,YQ==", "https://example.com/test.png"} {
		parts[1].ImageURL.URL = url
		if _, _, err := acp.MakePrompt(msg.Messages, (*backend.ClientTools)(nil).Prompt); err == nil {
			t.Fatalf("accepted %q", url)
		}
	}
}

func TestACPRefusesLocalRequests(t *testing.T) {
	for _, locale := range []string{"zh", "en"} {
		t.Run(locale, func(t *testing.T) {
			t.Setenv("AVORA_LANG", locale)
			a := fixture(t).(*Adapter)
			_, err := a.Execute(context.Background(), request("refuse-permission"), &backend.Emitter{Emit: func(lmbp.TaskDelta) error {
				t.Fatal("permission request produced output")
				return nil
			}})
			body := backend.ErrorBody(err)
			if body == nil || body.Code != lmbp.ErrForbidden || body.Message != "POLICY_DENIED: "+acp.PeerRequestBlocked.Text() || a.Idle() != nil {
				t.Fatalf("permission request: %+v", body)
			}
		})
	}
}

func TestFinishOnlyTracksKnownCallsInThisTurn(t *testing.T) {
	const start = `{"sessionUpdate":"tool_call","toolCallId":"f","name":"finish","status":"in_progress","kind":"other","rawInput":{},"args":{}}`
	const complete = `{"sessionUpdate":"tool_call_update","toolCallId":"f","status":"completed"}`
	event := func(session, update string) json.RawMessage {
		return json.RawMessage(`{"sessionId":"` + session + `","update":` + update + `}`)
	}
	tr := &turn{id: "active", out: &backend.Emitter{Emit: func(lmbp.TaskDelta) error {
		t.Fatal("unexpected output from tool notifications")
		return nil
	}}}
	deny := func(update string) {
		t.Helper()
		err := tr.update(event("active", update))
		if body := backend.ErrorBody(err); body == nil || body.Code != lmbp.ErrForbidden || body.Message != "POLICY_DENIED: "+localToolBlocked.Text() {
			t.Fatalf("expected refusal for %s, got %v", update, body)
		}
	}
	if err := tr.update(event("old", start)); err != nil {
		t.Fatal(err)
	}
	deny(complete)
	for _, bad := range []string{
		`{"sessionUpdate":"tool_call","toolCallId":"f","name":"write_file","title":"Run finish"}`,
		`{"sessionUpdate":"tool_call","toolCallId":"f","title":"Run finish","kind":"other"}`,
		`{"sessionUpdate":"tool_call","toolCallId":"f","name":"finish","kind":"execute"}`,
		`{"sessionUpdate":"tool_call","name":"finish"}`,
		`{"sessionUpdate":"tool_call","toolCallId":"f","name":"finish","args":{"command":"echo"}}`,
		`{"sessionUpdate":"tool_call","toolCallId":"f","name":"finish","rawInput":{"path":"file"}}`,
	} {
		deny(bad)
	}
	if err := tr.update(event("active", start)); err != nil {
		t.Fatal(err)
	}
	deny(`{"sessionUpdate":"tool_call_update","toolCallId":"other","name":"finish"}`)
	deny(`{"sessionUpdate":"tool_call_update","toolCallId":"f","name":"run_command"}`)
	deny(`{"sessionUpdate":"tool_call_update","toolCallId":"f","kind":"edit"}`)
	if err := tr.update(event("active", complete)); err != nil {
		t.Fatal(err)
	}
	deny(complete)
	deny(`{"sessionUpdate":"tool_call","toolCallId":"f","name":"run_command"}`)
}
