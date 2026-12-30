package connector

import (
	"context"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/lmbp"
)

func TestLiveThoughtSignalWithoutText(t *testing.T) {
	h := newLiveTaskHub()
	defer h.shutdown()
	h.start("key", "task", "", "", "a", "name", "anthropic_compatible", "m")
	ctx := context.Background()
	initial := h.snapshot(ctx, 0, 0, LiveTaskOffsets{})
	if initial.Tasks[0].ThoughtStarted {
		t.Fatal("task started with no reasoning signal")
	}
	h.preview("key", "thought", "")
	first := h.snapshot(ctx, initial.Seq, 0, LiveTaskOffsets{})
	if !first.Changed || len(first.Tasks) != 1 {
		t.Fatal("missing thinking notification")
	}
	task := first.Tasks[0]
	if !task.ThoughtStarted || task.ThoughtDelta != "" || task.ThoughtNextOffset != 0 || task.TotalBytes != 0 {
		t.Fatalf("signal must not create text: %+v", task)
	}
	h.preview("key", "thought", "")
	if h.snapshot(ctx, first.Seq, 0, LiveTaskOffsets{}).Changed {
		t.Fatal("duplicate signal woke the live view")
	}
	h.preview("key", "thought", "摘要")
	next := h.snapshot(ctx, first.Seq, 0, LiveTaskOffsets{}).Tasks[0]
	if !next.ThoughtStarted || next.ThoughtDelta != "摘要" || next.ThoughtNextOffset != len("摘要") {
		t.Fatalf("preview after signal: %+v", next)
	}
}

func TestLiveTaskHubStreamingAndOffsets(t *testing.T) {
	now := time.Unix(1700000000, 0)
	h := newLiveTaskHub()
	h.nowFunc = func() time.Time { return now }

	key := "b_1\x00task_1"
	h.start(key, "task_1", "b_1", "九思助理", "openai_1", "deepseek-chat", "openai_compat", "deepseek-chat")
	h.preview(key, "thought", "先思考")
	h.preview(key, "raw", `{"text":"`)
	h.delta(key, lmbp.TaskDelta{Text: "你好，"})

	resp1 := h.snapshot(context.Background(), 0, 0, LiveTaskOffsets{})
	if !resp1.Changed || len(resp1.Tasks) != 1 {
		t.Fatalf("unexpected resp1: %+v", resp1)
	}
	tk := resp1.Tasks[0]
	if tk.Status != "running" || tk.Delta != "你好，" || tk.Offset != 0 || tk.NextOffset != len("你好，") {
		t.Fatalf("unexpected task1: %+v", tk)
	}
	if tk.ThoughtDelta != "先思考" || tk.ThoughtNextOffset != len("先思考") || tk.RawDelta != `{"text":"` || tk.RawNextOffset != len(`{"text":"`) {
		t.Fatalf("unexpected preview channels: %+v", tk)
	}
	if tk.SaaSName != "九思助理" || tk.SchemeName != "deepseek-chat" || tk.AdapterType != "openai_compat" {
		t.Fatalf("unexpected metadata: %+v", tk)
	}

	// Long-poll waits and wakes immediately when new preview/output arrives.
	doneCh := make(chan LiveTasksResponse, 1)
	go func() {
		doneCh <- h.snapshot(context.Background(), resp1.Seq, 2*time.Second, LiveTaskOffsets{
			Text:    map[string]int{key: tk.NextOffset},
			Thought: map[string]int{key: tk.ThoughtNextOffset},
			Raw:     map[string]int{key: tk.RawNextOffset},
		})
	}()
	time.Sleep(20 * time.Millisecond)
	idx0 := 0
	h.preview(key, "thought", "再查询")
	h.preview(key, "raw", `世界"}`)
	h.delta(key, lmbp.TaskDelta{
		Text: "世界！",
		ToolCalls: []lmbp.ToolCall{
			{Index: &idx0, ID: "call_1", Function: lmbp.FunctionCall{Name: "search", Arguments: `{"q":`}},
			{Index: &idx0, Function: lmbp.FunctionCall{Arguments: `"avora"}`}},
		},
	})

	select {
	case resp2 := <-doneCh:
		if !resp2.Changed || len(resp2.Tasks) != 1 {
			t.Fatalf("unexpected resp2: %+v", resp2)
		}
		tk2 := resp2.Tasks[0]
		if tk2.Offset != tk.NextOffset || tk2.Delta != "世界！" || tk2.NextOffset != len("你好，世界！") {
			t.Fatalf("expected incremental UTF-8 delta, got %+v", tk2)
		}
		if tk2.ThoughtOffset != tk.ThoughtNextOffset || tk2.ThoughtDelta != "再查询" || tk2.ThoughtNextOffset != len("先思考再查询") {
			t.Fatalf("expected incremental thought delta, got %+v", tk2)
		}
		if tk2.RawOffset != tk.RawNextOffset || tk2.RawDelta != `世界"}` || tk2.RawNextOffset != len(`{"text":"世界"}`) {
			t.Fatalf("expected incremental raw delta, got %+v", tk2)
		}
		if len(tk2.ToolCalls) != 1 || tk2.ToolCalls[0].Name != "search" || tk2.ToolCalls[0].Arguments != `{"q":"avora"}` {
			t.Fatalf("expected merged tool call, got %+v", tk2.ToolCalls)
		}
		// Mid-rune offset falls back cleanly to offset 0.
		badOff := h.snapshot(context.Background(), 0, 0, LiveTaskOffsets{Text: map[string]int{key: 1}})
		if badOff.Tasks[0].Offset != 0 || badOff.Tasks[0].Delta != "你好，世界！" {
			t.Fatalf("mid-rune offset should reset to 0, got %+v", badOff.Tasks[0])
		}
		// Idle long-poll times out cleanly with Changed=false.
		idle := h.snapshot(context.Background(), resp2.Seq, 30*time.Millisecond, LiveTaskOffsets{
			Text:    map[string]int{key: tk2.NextOffset},
			Thought: map[string]int{key: tk2.ThoughtNextOffset},
			Raw:     map[string]int{key: tk2.RawNextOffset},
		})
		if idle.Changed || idle.Seq != resp2.Seq {
			t.Fatalf("expected idle response, got %+v", idle)
		}
	case <-time.After(time.Second):
		t.Fatal("long-poll did not wake up when delta arrived")
	}

	// Finish keeps the task briefly in memory with usage & finish reason.
	h.finish(key, &lmbp.TaskDone{FinishReason: "stop", Usage: &lmbp.Usage{PromptTokens: 120, CompletionTokens: 45}}, nil, 0)
	resp3 := h.snapshot(context.Background(), 0, 0, LiveTaskOffsets{})
	if len(resp3.Tasks) != 1 || resp3.Tasks[0].Status != "done" || resp3.Tasks[0].PromptTokens != 120 || resp3.Tasks[0].CompletionTokens != 45 {
		t.Fatalf("unexpected finished task: %+v", resp3.Tasks)
	}

	// Expires after TTL.
	now = now.Add(liveTaskRecentTTL + time.Second)
	resp4 := h.snapshot(context.Background(), 0, 0, LiveTaskOffsets{})
	if len(resp4.Tasks) != 0 {
		t.Fatalf("expected expired finished task to be pruned, got %+v", resp4.Tasks)
	}
}

func TestLiveTaskHubTruncationAndShutdown(t *testing.T) {
	h := newLiveTaskHub()
	h.maxBytes = 10
	key := "b_1\x00t_trunc"
	h.start(key, "t_trunc", "b_1", "SaaS", "a1", "scheme", "ollama_http", "qwen")
	// 4 Chinese chars = 12 UTF-8 bytes > 10 byte cap -> should truncate cleanly at 9 bytes ("你好世").
	h.delta(key, lmbp.TaskDelta{Text: "你好世界"})
	h.preview(key, "thought", "思考过程超长")
	resp := h.snapshot(context.Background(), 0, 0, LiveTaskOffsets{})
	tk := resp.Tasks[0]
	if !tk.Truncated || !utf8.ValidString(tk.Delta) || tk.Delta != "你好世" || tk.TotalBytes != 12 {
		t.Fatalf("unexpected truncation result: %+v", tk)
	}
	if !utf8.ValidString(tk.ThoughtDelta) || len(tk.ThoughtDelta) > 10 || tk.ThoughtDelta != "思考过" {
		t.Fatalf("unexpected thought truncation: %+v", tk)
	}

	h.shutdown()
	after := h.snapshot(context.Background(), 0, 0, LiveTaskOffsets{})
	if len(after.Tasks) != 0 {
		t.Fatalf("expected shutdown to clear live tasks, got %+v", after.Tasks)
	}
}

func TestLiveConnectionPhases(t *testing.T) {
	h := newLiveTaskHub()
	defer h.shutdown()
	h.start("k", "task", "", "", "a", "name", "codex_app_server", "m")
	var seq uint64
	check := func(phase backend.ConnectionPhase, text string) {
		t.Helper()
		r := h.snapshot(context.Background(), seq, 0, LiveTaskOffsets{})
		if !r.Changed || len(r.Tasks) != 1 {
			t.Fatalf("missing update for %q", phase)
		}
		row := r.Tasks[0]
		if row.ConnectionPhase != phase || row.Delta != text || row.TotalBytes != len(text) {
			t.Fatalf("bad phase or bytes: %+v", row)
		}
		seq = r.Seq
	}
	for _, phase := range []backend.ConnectionPhase{backend.Connecting, backend.Processing, backend.Retrying} {
		h.connection("k", phase)
		check(phase, "")
		h.connection("k", phase)
		if h.snapshot(context.Background(), seq, 0, LiveTaskOffsets{}).Changed {
			t.Fatal("duplicate phase caused update")
		}
	}
	h.preview("k", "thought", "")
	check("", "")
	h.connection("k", backend.Retrying)
	h.preview("k", "raw", "{")
	check("", "")
	h.connection("k", backend.Retrying)
	h.delta("k", lmbp.TaskDelta{Text: "A"})
	check("", "A")
	h.connection("k", backend.Retrying)
	check(backend.Retrying, "A")
	h.finish("k", nil, nil, 0)
	h.connection("k", backend.Connecting)
	check("", "A")
}
