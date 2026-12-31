package grokbuild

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

func TestStructuredPreviewIsLocal(t *testing.T) {
	a := fixture(t)
	r := request("invalid-schema")
	r.Tools = []lmbp.Tool{sheetTool()}
	var thought, draft strings.Builder
	_, err := a.Execute(context.Background(), r, &backend.Emitter{
		Emit: func(d lmbp.TaskDelta) error { t.Fatalf("unvalidated delta: %+v", d); return nil },
		Preview: func(kind, text string) {
			switch kind {
			case "thought":
				thought.WriteString(text)
			case "raw":
				draft.WriteString(text)
			}
		},
	})
	if !errors.Is(err, backend.InvalidToolResponse) || thought.String() != "preview" || draft.String() != "unvalidated raw provider output" {
		t.Fatal(err, thought.String(), draft.String())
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
		if _, err := a.Execute(context.Background(), msg, &backend.Emitter{}); err == nil {
			t.Fatalf("accepted %q", url)
		}
	}
}

func TestProviderRetryState(t *testing.T) {
	var phases []backend.ConnectionPhase
	tr := turn{Lease: &acp.Lease{ID: "here"}, streaming: true, out: &backend.Emitter{Connection: func(p backend.ConnectionPhase) { phases = append(phases, p) }}}
	for _, tc := range []struct{ session, fields, want string }{
		{"other", `"type":"retrying"`, ""},
		{"here", `"type":"retrying"`, ""},
		{"here", `"type":"failed","error_type":"auth"`, "AUTH_REQUIRED"},
		{"here", `"type":"exhausted","is_rate_limited":true`, "PROVIDER_RATE_LIMITED"},
		{"here", `"type":"failed","message":"quota exceeded (private)"`, "QUOTA_EXHAUSTED"},
	} {
		event := json.RawMessage(`{"sessionId":"` + tc.session + `","update":{"sessionUpdate":"retry_state",` + tc.fields + `}}`)
		err := tr.notify("_x.ai/session_notification", event)
		if (err == nil) != (tc.want == "") || err != nil && err.Error() != tc.want {
			t.Fatalf("%v: %v", tc, err)
		}
	}
	if !slices.Equal(phases, []backend.ConnectionPhase{backend.Retrying}) {
		t.Fatal(phases)
	}
}
