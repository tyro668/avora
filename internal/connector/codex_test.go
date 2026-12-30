package connector

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/codex"
	"github.com/tyro668/avora/internal/lmbp"
)

// The test binary doubles as a small App Server. It never calls a model.
func TestMain(m *testing.M) {
	// Antigravity model listing can legitimately take longer than the former
	// five-second background deadline. This CLI double never calls a provider.
	if len(os.Args) > 1 && os.Args[1] == "--help" {
		fmt.Println("--agent --disable-slash-commands --sandbox --input-format --output-format --json-schema")
		os.Exit(0)
	}
	if len(os.Args) == 3 && strings.HasPrefix(os.Args[1], "--gemini_dir=") && os.Args[2] == "models" {
		time.Sleep(6 * time.Second)
		fmt.Println("gemini-3.8-flash-high\tGemini 3.8 Flash (High)")
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println("codex-cli fake")
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "app-server" {
		fakeCodex()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeCodex() {
	mode := os.Getenv("CODEX_HOME")
	scan := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	write := func(v any) { _ = out.Encode(v) }
	for scan.Scan() {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(scan.Bytes(), &msg) != nil {
			continue
		}
		if len(msg.ID) == 0 {
			continue
		}
		result := func(v any) { write(map[string]any{"id": msg.ID, "result": v}) }
		switch msg.Method {
		case "initialize":
			result(map[string]any{})
		case "account/read":
			accountType := "chatgpt"
			if mode == "apikey" {
				accountType = "apiKey"
			}
			result(map[string]any{"account": map[string]string{"type": accountType}, "requiresOpenaiAuth": true})
		case "model/list":
			if mode == "catalog-pages" {
				var p struct {
					Cursor string `json:"cursor"`
				}
				_ = json.Unmarshal(msg.Params, &p)
				if p.Cursor == "" {
					result(json.RawMessage(`{"data":[{"id":"page-one","supportedReasoningEfforts":[{"reasoningEffort":"low"}]}],"nextCursor":"two"}`))
				} else if p.Cursor == "two" {
					result(json.RawMessage(`{"data":[{"id":"page-two","supportedReasoningEfforts":[]},{"id":"hidden","hidden":true}],"nextCursor":null}`))
				} else {
					os.Exit(49)
				}
				continue
			}
			if mode == "vision" {
				result(json.RawMessage(`{"data":[{"id":"camera","inputModalities":["text","image"]},{"id":"writer","inputModalities":["text"]},{"id":"unknown"}]}`))
				continue
			}
			efforts := []map[string]string{}
			for _, v := range []string{"low", "medium", "high", "xhigh", "max", "ultra"} {
				efforts = append(efforts, map[string]string{"reasoningEffort": v})
			}
			if mode == "effort:none" {
				efforts = append(efforts, map[string]string{"reasoningEffort": "none"})
			}
			result(map[string]any{"data": []map[string]any{{"id": "fake-model", "hidden": false, "defaultReasoningEffort": "low", "supportedReasoningEfforts": efforts}}})
		case "thread/unsubscribe":
			if !strings.HasPrefix(mode, "runtime:") {
				return
			}
			result(map[string]string{"status": "unsubscribed"})
		case "thread/start":
			var p struct {
				ModelProvider  string
				Ephemeral      bool
				Sandbox        string `json:"sandbox"`
				ApprovalPolicy string `json:"approvalPolicy"`
				Cwd            string `json:"cwd"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			if p.Sandbox != "read-only" || p.ApprovalPolicy != "never" || p.Cwd == "" || !p.Ephemeral || p.ModelProvider != "avora_openai_http" {
				write(map[string]any{"id": msg.ID, "error": map[string]any{"code": -1, "message": "unsafe thread policy"}})
				continue
			}
			if strings.HasPrefix(mode, "runtime:") {
				wd, _ := os.Getwd()
				f, err := os.OpenFile(strings.TrimPrefix(mode, "runtime:"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
				if err != nil {
					os.Exit(50)
				}
				fmt.Fprintln(f, wd)
				f.Close()
			}
			if mode == "instructions" {
				result(map[string]any{"thread": map[string]string{"id": "thread_1"}, "modelProvider": "avora_openai_http", "instructionSources": []string{"/home/user/AGENTS.md"}})
			} else if mode == "wrong-provider" {
				result(map[string]any{"thread": map[string]string{"id": "thread_1"}, "modelProvider": "other"})
			} else {
				result(map[string]any{"thread": map[string]string{"id": "thread_1"}, "modelProvider": p.ModelProvider})
			}
		case "turn/start":
			if mode == "vision" {
				var turn struct {
					Input []struct{ Type, Text, Path, Detail string }
				}
				_ = json.Unmarshal(msg.Params, &turn)
				ok := false
				for _, item := range turn.Input {
					if item.Type == "localImage" {
						b, err := os.ReadFile(item.Path)
						ok = err == nil && string(b) == "test image bytes" && item.Detail == "high"
					}
				}
				if !ok {
					write(map[string]any{"id": msg.ID, "error": map[string]any{"code": -1, "message": "missing native image input"}})
					continue
				}
			}
			if strings.HasPrefix(mode, "effort:") {
				var p map[string]any
				_ = json.Unmarshal(msg.Params, &p)
				want := strings.TrimPrefix(mode, "effort:")
				got, present := p["effort"]
				if (want == "" && present) || (want != "" && got != want) {
					os.Exit(48)
				}
			}
			var p struct {
				SandboxPolicy struct {
					Type string `json:"type"`
				} `json:"sandboxPolicy"`
				ApprovalPolicy string `json:"approvalPolicy"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			if p.SandboxPolicy.Type != "readOnly" || p.ApprovalPolicy != "never" {
				write(map[string]any{"id": msg.ID, "error": map[string]any{"code": -1, "message": "unsafe turn policy"}})
				continue
			}
			result(map[string]any{"turn": map[string]string{"id": "turn_1"}})
			if strings.HasPrefix(mode, "cancel:") || strings.HasPrefix(mode, "cancel-unconfirmed:") {
				marker := strings.TrimPrefix(strings.TrimPrefix(mode, "cancel-unconfirmed:"), "cancel:")
				_ = os.WriteFile(marker+".ready", []byte("ready"), 0600)
				continue
			}
			if mode == "tool" {
				write(map[string]any{"method": "item/started", "params": map[string]any{"turnId": "turn_1", "item": map[string]string{"id": "tool_1", "type": "commandExecution"}}})
				continue
			}
			if mode == "toolcompleted" {
				write(map[string]any{"method": "item/completed", "params": map[string]any{"turnId": "turn_1", "item": map[string]string{"id": "tool_1", "type": "commandExecution"}}})
				continue
			}
			if mode == "empty" {
				write(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "thread_1", "turn": map[string]string{"id": "turn_1", "status": "completed"}}})
				continue
			}
			if mode == "turnitems" {
				write(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "thread_1", "turn": map[string]any{"id": "turn_1", "status": "completed", "items": []map[string]string{{"id": "item_1", "type": "agentMessage", "phase": "final_answer", "text": "hello world"}}}}})
				continue
			}
			if mode == "quota" {
				write(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "thread_1", "turn": map[string]any{"id": "turn_1", "status": "failed", "error": map[string]string{"message": "limit reached", "codexErrorInfo": "usageLimitExceeded"}}}})
				continue
			}
			write(map[string]any{"method": "item/started", "params": map[string]any{"turnId": "turn_1", "item": map[string]string{"id": "item_1", "type": "agentMessage", "phase": "final_answer"}}})
			write(map[string]any{"method": "item/agentMessage/delta", "params": map[string]string{"turnId": "turn_1", "itemId": "item_1", "delta": "hello "}})
			write(map[string]any{"method": "item/agentMessage/delta", "params": map[string]string{"turnId": "turn_1", "itemId": "item_1", "delta": "world"}})
			write(map[string]any{"method": "item/completed", "params": map[string]any{"turnId": "turn_1", "item": map[string]string{"id": "item_1", "type": "agentMessage", "phase": "final_answer", "text": "hello world"}}})
			write(map[string]any{"method": "thread/tokenUsage/updated", "params": map[string]any{"threadId": "thread_1", "turnId": "turn_1", "tokenUsage": map[string]any{"last": map[string]any{"inputTokens": 11, "outputTokens": 7, "totalTokens": 18}, "total": map[string]any{"inputTokens": 11, "outputTokens": 7, "totalTokens": 18}}}})
			write(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "thread_1", "turn": map[string]string{"id": "turn_1", "status": "completed"}}})
		case "turn/interrupt":
			if strings.HasPrefix(mode, "cancel:") {
				_ = os.WriteFile(strings.TrimPrefix(mode, "cancel:")+".interrupt", []byte("received"), 0600)
			}
			result(map[string]any{})
			if strings.HasPrefix(mode, "cancel-unconfirmed:") {
				continue
			}
			write(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "thread_1", "turn": map[string]string{"id": "turn_1", "status": "interrupted"}}})
		default:
			result(map[string]any{})
		}
	}
}

// runCodex executes one fake-model task through the Codex backend.
func runCodex(ctx context.Context, emit func(string) error) (*lmbp.Usage, error) {
	b := codex.Definition().New(backend.Config{Type: "codex_app_server", CodexBin: os.Args[0], Enabled: true}, backend.Dependencies{})
	defer b.(backend.Managed).Close()
	done, err := b.Execute(ctx, lmbp.TaskRun{Model: "fake-model", Messages: fakeMessages()}, &backend.Emitter{Emit: func(d lmbp.TaskDelta) error { return emit(d.Text) }})
	if err != nil {
		return nil, err
	}
	return done.Usage, nil
}

func fakeMessages() []lmbp.Message {
	return []lmbp.Message{{Role: "user", Content: lmbp.Text("say hello")}}
}

func TestCodexProbeAndStreaming(t *testing.T) {
	t.Setenv("CODEX_HOME", "normal")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	models, err := codex.CodexModels(ctx, os.Args[0])
	if err != nil || len(models) != 1 || models[0] != "fake-model" {
		t.Fatalf("model discovery: %v %v", models, err)
	}
	h := codex.Probe(ctx, AdapterConfig{ID: "codex-local", Type: "codex_app_server", CodexBin: os.Args[0], Models: []string{"fake-model"}, Enabled: true})
	if h.Health != "ready" || h.AuthState != "ready" || len(h.Models) != 1 || h.InferenceLocation != "provider_cloud" {
		t.Fatalf("probe: %#v", h)
	}
	var answer string
	if _, err := runCodex(ctx, func(delta string) error { answer += delta; return nil }); err != nil {
		t.Fatal(err)
	}
	if answer != "hello world" {
		t.Fatalf("answer %q", answer)
	}
}

func TestCodexFinalAnswerFromTurnSnapshot(t *testing.T) {
	t.Setenv("CODEX_HOME", "turnitems")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var answer string
	if _, err := runCodex(ctx, func(delta string) error { answer += delta; return nil }); err != nil {
		t.Fatal(err)
	}
	if answer != "hello world" {
		t.Fatalf("answer %q", answer)
	}
}

func TestCodexRejectsUnsupportedExecution(t *testing.T) {
	for _, mode := range []string{"apikey", "tool", "toolcompleted", "instructions", "wrong-provider", "empty", "quota"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("CODEX_HOME", mode)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, err := runCodex(ctx, func(string) error { return nil })
			var known backend.Failure
			if !errors.As(err, &known) {
				t.Fatalf("expected known failure, got %v", err)
			}
			if mode == "apikey" && !strings.Contains(err.Error(), "AUTH_REQUIRED") {
				t.Fatal(err)
			}
			if (mode == "tool" || mode == "toolcompleted" || mode == "instructions" || mode == "wrong-provider") && !strings.Contains(err.Error(), "POLICY_DENIED") {
				t.Fatal(err)
			}
			if mode == "empty" && !strings.Contains(err.Error(), "PROTOCOL_MISMATCH") {
				t.Fatal(err)
			}
			if mode == "quota" && !strings.Contains(err.Error(), "QUOTA_EXHAUSTED") {
				t.Fatal(err)
			}
		})
	}
}

func TestCodexCancellationSendsInterrupt(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "cancel")
	t.Setenv("CODEX_HOME", "cancel:"+marker)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := runCodex(ctx, func(string) error { return nil })
		done <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(marker + ".ready"); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(marker + ".ready"); err != nil {
		cancel()
		t.Fatal("turn did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel result %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancellation hung")
	}
	if _, err := os.Stat(marker + ".interrupt"); err != nil {
		t.Fatal("turn/interrupt was not sent")
	}
}

func TestCodexCancellationWithoutCompletionIsUncertain(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "cancel")
	t.Setenv("CODEX_HOME", "cancel-unconfirmed:"+marker)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := runCodex(ctx, func(string) error { return nil })
		done <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(marker + ".ready"); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(marker + ".ready"); err != nil {
		cancel()
		t.Fatal("turn did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected uncertain cancellation, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancellation hung")
	}
}

func TestCodexTaskThroughExecutor(t *testing.T) {
	t.Setenv("CODEX_HOME", "normal")
	x, err := New(Config{Adapters: []AdapterConfig{{ID: "codex-local", Type: "codex_app_server", CodexBin: os.Args[0], Models: []string{"fake-model"}, Enabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	defer x.Shutdown()
	if caps := x.ModelCapabilities()["codex-local/fake-model"]; len(caps) != 2 || !has(caps, lmbp.ModelCapTools) || !has(caps, lmbp.ModelCapParams) {
		t.Fatalf("unexpected capabilities before catalog probe: %v", caps)
	}
	var out strings.Builder
	run := lmbp.TaskRun{TaskID: "task_1", Model: "codex-local/fake-model", Messages: fakeMessages()}
	done, fail := x.Execute(ctx, run, func(d lmbp.TaskDelta) error { out.WriteString(d.Text); return nil })
	if fail != nil || done.FinishReason != "stop" || out.String() != "hello world" {
		t.Fatalf("execute: %v %v %q", done, fail, out.String())
	}
	if done.Usage == nil || done.Usage.PromptTokens != 11 || done.Usage.CompletionTokens != 7 {
		t.Fatalf("usage not reported: %+v", done.Usage)
	}
	run.Messages = append(toolRound(), lmbp.Message{Role: "user", Content: lmbp.Text("Use the earlier result")})
	if done, fail := x.Execute(ctx, run, func(lmbp.TaskDelta) error { return nil }); fail != nil || done == nil || done.FinishReason != "stop" {
		t.Fatalf("Codex with historical tool results: done=%v fail=%v", done, fail)
	}
	run.Tools = []lmbp.Tool{{Type: "function", Function: lmbp.FunctionDef{Name: "f"}}}
	if _, fail := x.Execute(ctx, run, func(lmbp.TaskDelta) error {
		t.Fatal("unstructured output was exposed as a valid tool response")
		return nil
	}); fail == nil || fail.Code != lmbp.ErrUpstream || !strings.Contains(fail.Message, "structured tool response") {
		t.Fatalf("Codex accepted plain text despite requesting a tool schema: %v", fail)
	}
}

func TestCodexPublishesAndExecutesVisionPerModel(t *testing.T) {
	t.Setenv("CODEX_HOME", "vision")
	x := newX(t, AdapterConfig{ID: "cx", Type: "codex_app_server", CodexBin: os.Args[0], Models: []string{"camera", "writer", "unknown"}})
	ctx := context.Background()
	x.probeAll(ctx)
	caps := x.ModelCapabilities()
	for _, model := range []string{"camera", "writer", "unknown"} {
		if has(caps["cx/"+model], lmbp.ModelCapVision) != (model == "camera") {
			t.Fatalf("incorrect image capability for %s: %v", model, caps)
		}
		msgs := imageMsgs("data:image/png;base64,dGVzdCBpbWFnZSBieXRlcw==")
		msgs[1].Content.Parts[1].ImageURL.Detail = "high"
		_, fail := x.Execute(ctx, run("cx/"+model, msgs, nil), func(lmbp.TaskDelta) error { return nil })
		if model == "camera" && fail != nil || model != "camera" && (fail == nil || fail.Code != lmbp.ErrUnsupported) {
			t.Fatalf("image request on %s: %v", model, fail)
		}
	}
}

func TestCodexReasoningCapabilitiesAndWireValue(t *testing.T) {
	for _, effort := range []string{"", "default", "low", "medium", "high", "xhigh", "max", "ultra", "none", "off", "minimal"} {
		t.Run(effort, func(t *testing.T) {
			want := codex.Definition().Effort(effort)
			mode := "effort:" + want
			if effort == "off" {
				mode = "unsupported-none"
			}
			t.Setenv("CODEX_HOME", mode)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			a := codex.Definition().New(backend.Config{CodexBin: os.Args[0], ReasoningEffort: effort}, backend.Dependencies{})
			_, err := a.Execute(ctx, lmbp.TaskRun{Model: "fake-model", Messages: fakeMessages()}, &backend.Emitter{Emit: func(lmbp.TaskDelta) error { return nil }})
			if effort == "off" || effort == "minimal" {
				if err == nil || !strings.Contains(err.Error(), "CAPABILITY_UNSUPPORTED") {
					t.Fatalf("unsupported accepted: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestProviderCatalogAndEffortValidation(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	x, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	a := AdapterConfig{ID: "test", Type: "codex_app_server", CodexBin: os.Args[0], Models: []string{"fake-model"}, ReasoningEffort: "none"}
	models, err := x.ProviderCatalog(context.Background(), a)
	if err != nil || len(models) != 1 || models[0].DefaultReasoningEffort != "low" || len(models[0].ReasoningEfforts) != 6 {
		t.Fatalf("%+v %v", models, err)
	}
	if _, err = x.TestAdapter(context.Background(), a); err == nil || !strings.Contains(err.Error(), "CAPABILITY_UNSUPPORTED") {
		t.Fatalf("test accepted unsupported effort: %v", err)
	}
}

func TestCodexCatalogPagination(t *testing.T) {
	t.Setenv("CODEX_HOME", "catalog-pages")
	catalog, err := codex.CodexCatalog(context.Background(), os.Args[0])
	if err != nil || len(catalog) != 2 || catalog[0].ID != "page-one" || catalog[1].ID != "page-two" || !catalog[1].ReasoningKnown || len(catalog[1].ReasoningEfforts) != 0 {
		t.Fatalf("catalog: %+v %v", catalog, err)
	}
}

func TestConnectorCodexRuntimeScope(t *testing.T) {
	trace := filepath.Join(t.TempDir(), "workspaces")
	t.Setenv("CODEX_HOME", "runtime:"+trace)
	cfg := AdapterConfig{ID: "test", Type: "codex_app_server", CodexBin: os.Args[0], Models: []string{"fake-model"}, Enabled: true}
	other := cfg
	other.ID = "other"
	x, err := New(Config{DataKey: codexTestDataKey, AdapterFile: filepath.Join(t.TempDir(), "adapters.enc"), Adapters: []AdapterConfig{cfg, other}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Shutdown)
	run := func(id string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, fail := x.Execute(ctx, lmbp.TaskRun{TaskID: "task", Model: id + "/fake-model", Messages: fakeMessages()}, func(lmbp.TaskDelta) error { return nil })
		if fail != nil {
			t.Fatal(fail)
		}
		traceBytes, err := os.ReadFile(trace)
		if err != nil {
			t.Fatal(err)
		}
		rows := strings.Split(strings.TrimSpace(string(traceBytes)), "\n")
		return strings.TrimSpace(rows[len(rows)-1])
	}
	reaped := func(path string) {
		t.Helper()
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("old runtime still present: %q (%v)", path, err)
		}
	}
	first := run(cfg.ID)
	if first != run(cfg.ID) {
		t.Fatal("a completed task did not release its process for reuse")
	}
	second := run(other.ID)
	if first == second {
		t.Fatal("different schemes shared a process")
	}
	cfg.ReasoningEffort = "high"
	if _, err := x.UpdateAdapter(cfg); err != nil {
		t.Fatal(err)
	}
	reaped(first)
	if second != run(other.ID) {
		t.Fatal("updating a different scheme evicted this worker")
	}
	if err := x.DeleteAdapter(other.ID); err != nil {
		t.Fatal(err)
	}
	reaped(second)
	third := run(cfg.ID)
	x.ResetRuntimes()
	reaped(third)
	last := run(cfg.ID)
	x.Shutdown()
	reaped(last)
}
