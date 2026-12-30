package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/jsonrpc"
	"github.com/tyro668/avora/internal/lmbp"
)

// A long-lived server double checks the actual argv and request order. It
// deliberately reuses turn IDs and emits late events from a different thread.
func serveWorkerTest() int {
	if !slices.Contains(os.Args, httpProviderConfig) ||
		!strings.Contains(httpProviderConfig, "supports_websockets=false") ||
		!strings.Contains(httpProviderConfig, "requires_openai_auth=true") ||
		!strings.Contains(httpProviderConfig, "https://chatgpt.com/backend-api/codex") {
		return 31
	}
	in := json.NewDecoder(os.Stdin)
	out := rpcOut{os.Stdout}
	var thread, cwd, prompt string
	var n, checks int
	for {
		var msg jsonrpc.Message
		if in.Decode(&msg) != nil {
			return 0
		}
		result := func(v any) { out.send(map[string]any{"id": msg.ID, "result": v}) }
		switch msg.Method {
		case "initialize":
			result(struct{}{})
		case "account/read":
			checks++
			result(map[string]any{"account": map[string]string{"type": "chatgpt"}})
		case "model/list":
			result(map[string]any{"data": []map[string]string{{"id": "m"}}})
		case "thread/start":
			var start struct {
				Cwd, ModelProvider, Sandbox, ApprovalPolicy string
				Ephemeral                                   bool
			}
			if json.Unmarshal(msg.Params, &start) != nil || !start.Ephemeral || start.ModelProvider != httpProvider ||
				start.Sandbox != "read-only" || start.ApprovalPolicy != "never" || thread != "" || checks != n+1 {
				return 32
			}
			if cwd != "" {
				if _, err := os.Stat(cwd); !os.IsNotExist(err) || cwd == start.Cwd {
					return 33
				}
			}
			n++
			cwd, thread = start.Cwd, fmt.Sprintf("thread-%d", n)
			result(map[string]any{"thread": map[string]string{"id": thread}, "modelProvider": start.ModelProvider})
		case "turn/start":
			var turn struct {
				ThreadID string
				Input    []inputItem
			}
			if json.Unmarshal(msg.Params, &turn) != nil || turn.ThreadID != thread || len(turn.Input) != 1 {
				return 34
			}
			prompt = turn.Input[0].Text
			if strings.Contains(prompt, "disconnect") {
				return 0
			}
			out.notify("error", map[string]any{"threadId": "old", "turnId": "t", "willRetry": true})
			out.notify("item/agentMessage/delta", map[string]any{"threadId": "old", "turnId": "t", "itemId": "item", "delta": "stale"})
			result(map[string]any{"turn": map[string]string{"id": "t"}})
			out.notify("error", map[string]any{"threadId": thread, "turnId": "t", "willRetry": false})
			if strings.Contains(prompt, "retry") {
				out.notify("error", map[string]any{"threadId": thread, "turnId": "t", "willRetry": true})
			}
			if strings.Contains(prompt, "cancel") {
				continue
			}
			out.notify("turn/completed", map[string]any{"threadId": thread, "turn": map[string]any{
				"id": "t", "status": "completed", "items": []map[string]string{
					{"type": "agentMessage", "id": "item", "text": thread},
				},
			}})
		case "thread/unsubscribe":
			var req struct{ ThreadID string }
			if json.Unmarshal(msg.Params, &req) != nil || req.ThreadID != thread {
				return 35
			}
			thread = ""
			if strings.Contains(prompt, "stuck") {
				continue
			}
			result(map[string]string{"status": "unsubscribed"})
		case "turn/interrupt":
			out.notify("turn/completed", map[string]any{"threadId": thread, "turn": map[string]any{"id": "t", "status": "interrupted"}})
		}
	}
}

func TestCodexWorkerLifetime(t *testing.T) {
	t.Setenv("CODEX_HOME", "worker-test")
	a := fixture("").(*Adapter)
	t.Cleanup(a.Close)
	run := func(prompt, expected string, wantError bool, phases ...backend.ConnectionPhase) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		var text string
		var got []backend.ConnectionPhase
		_, err := a.Execute(ctx, lmbp.TaskRun{Model: "m", Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text(prompt)}}}, &backend.Emitter{
			Connection: func(phase backend.ConnectionPhase) {
				got = append(got, phase)
				if prompt == "cancel" && phase == backend.Processing {
					cancel()
				}
			},
			Preview: func(kind, text string) { t.Errorf("unexpected preview %s %q", kind, text) },
			Emit:    func(d lmbp.TaskDelta) error { text += d.Text; return nil },
		})
		if text != expected || (err != nil) != wantError || !slices.Equal(got, phases) {
			t.Fatalf("%s: text=%q err=%v phases=%v", prompt, text, err, got)
		}
		if prompt == "cancel" && !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation: %v", err)
		}
	}
	const connecting, processing, retry = backend.Connecting, backend.Processing, backend.Retrying
	run("first", "thread-1", false, connecting, processing)
	run("retry", "thread-2", false, connecting, processing, retry)
	idle := func() *idleWorker {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.idle
	}
	saved := idle()
	if saved == nil {
		t.Fatal("expected a reusable worker")
	}
	saved.worker.proc.Kill()
	run("recover", "thread-1", false, connecting, retry, processing)
	run("disconnect", "", true, connecting)
	run("again", "thread-1", false, connecting, processing)
	run("cancel", "", true, connecting, processing)
	run("stuck", "thread-1", false, connecting, processing)
	run("clean", "thread-1", false, connecting, processing)
	saved = idle()
	if saved == nil || !saved.timer.Reset(time.Millisecond) {
		t.Fatal("expected a live idle timer")
	}
	select {
	case <-saved.worker.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("idle worker did not exit")
	}
	if idle() != nil {
		t.Fatal("expired worker still cached")
	}
	run("after-expiry", "thread-1", false, connecting, processing)
	a.Close()
	if a.take() != nil {
		t.Fatal("worker outlived adapter")
	}
}
