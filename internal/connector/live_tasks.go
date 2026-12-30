package connector

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/lmbp"
)

const (
	// Max bytes retained in memory per live task preview (never persisted to disk).
	liveTaskMaxBytes        = 512 << 10
	liveTaskPreviewMaxBytes = 256 << 10
	// Keep recently finished tasks briefly in memory so an open preview dialog
	// does not go blank the instant a task completes.
	liveTaskRecentTTL = 60 * time.Second
	liveTaskMaxRecent = 8
)

// LiveTaskOffsets carries per-task UTF-8 byte offsets already received by a
// caller for text, thought, and raw preview channels.
type LiveTaskOffsets struct {
	Locale  string // for local display hints only
	Text    map[string]int
	Thought map[string]int
	Raw     map[string]int
}

// LiveToolCall is the accumulated tool-call preview for a live task.
type LiveToolCall struct {
	Index     int    `json:"index"`
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

// LiveTaskSnapshot is a point-in-time view of one running or recently finished
// task, carrying only the text delta appended after the caller's offset.
type LiveTaskSnapshot struct {
	Key               string                  `json:"key"`
	TaskID            string                  `json:"task_id"`
	ConnectionID      string                  `json:"connection_id,omitempty"`
	SaaSName          string                  `json:"saas_name,omitempty"`
	AdapterID         string                  `json:"adapter_id"`
	SchemeName        string                  `json:"scheme_name"`
	AdapterType       string                  `json:"adapter_type"`
	Model             string                  `json:"model"`
	Status            string                  `json:"status"` // running | done | error | cancelled
	StartedAt         int64                   `json:"started_at"`
	FinishedAt        int64                   `json:"finished_at,omitempty"`
	Offset            int                     `json:"offset"`
	NextOffset        int                     `json:"next_offset"`
	TotalBytes        int                     `json:"total_bytes"`
	Truncated         bool                    `json:"truncated,omitempty"`
	Delta             string                  `json:"delta"`
	ConnectionPhase   backend.ConnectionPhase `json:"connection_phase,omitempty"`
	ThoughtStarted    bool                    `json:"thought_started,omitempty"`
	ThoughtOffset     int                     `json:"thought_offset,omitempty"`
	ThoughtNextOffset int                     `json:"thought_next_offset,omitempty"`
	ThoughtDelta      string                  `json:"thought_delta,omitempty"`
	RawOffset         int                     `json:"raw_offset,omitempty"`
	RawNextOffset     int                     `json:"raw_next_offset,omitempty"`
	RawDelta          string                  `json:"raw_delta,omitempty"`
	ToolCalls         []LiveToolCall          `json:"tool_calls,omitempty"`
	FinishReason      string                  `json:"finish_reason,omitempty"`
	Error             string                  `json:"error,omitempty"`
	PromptTokens      int                     `json:"prompt_tokens,omitempty"`
	CompletionTokens  int                     `json:"completion_tokens,omitempty"`
}

// LiveTasksResponse is the payload returned by Connector.LiveTasks and the
// native `live_tasks` action.
type LiveTasksResponse struct {
	Seq     uint64             `json:"seq"`
	Changed bool               `json:"changed"`
	Tasks   []LiveTaskSnapshot `json:"tasks,omitempty"`
}

type liveTask struct {
	key              string
	taskID           string
	connectionID     string
	saasName         string
	adapterID        string
	schemeName       string
	adapterType      string
	model            string
	status           string
	startedAt        time.Time
	finishedAt       time.Time
	buf              strings.Builder
	connectionPhase  backend.ConnectionPhase
	thoughtStarted   bool
	thoughtBuf       strings.Builder
	rawBuf           strings.Builder
	totalBytes       int
	truncated        bool
	toolCalls        map[int]*LiveToolCall
	finishReason     string
	errMsg           string
	httpStatus       backend.HTTPFailure
	promptTokens     int
	completionTokens int
}

// liveTaskHub keeps in-memory streaming previews of running (and recently
// finished) tasks and wakes long-polling UI readers whenever output arrives.
type liveTaskHub struct {
	mu       sync.Mutex
	seq      uint64
	notify   chan struct{}
	closed   bool
	tasks    map[string]*liveTask
	order    []string
	nowFunc  func() time.Time
	maxBytes int
	ttl      time.Duration
	expiry   *time.Timer
}

func newLiveTaskHub() *liveTaskHub {
	return &liveTaskHub{
		notify:   make(chan struct{}),
		tasks:    map[string]*liveTask{},
		nowFunc:  time.Now,
		maxBytes: liveTaskMaxBytes,
		ttl:      liveTaskRecentTTL,
	}
}

func (h *liveTaskHub) now() time.Time {
	if h.nowFunc != nil {
		return h.nowFunc()
	}
	return time.Now()
}

func (h *liveTaskHub) broadcastLocked() {
	h.seq++
	close(h.notify)
	h.notify = make(chan struct{})
}

func (h *liveTaskHub) start(key, taskID, connID, saasName, adapterID, schemeName, adapterType, model string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.pruneLocked()
	if _, exists := h.tasks[key]; !exists {
		h.order = append(h.order, key)
	}
	if schemeName == "" {
		schemeName = adapterID
	}
	h.tasks[key] = &liveTask{
		key:          key,
		taskID:       taskID,
		connectionID: connID,
		saasName:     saasName,
		adapterID:    adapterID,
		schemeName:   schemeName,
		adapterType:  adapterType,
		model:        model,
		status:       "running",
		startedAt:    h.now(),
	}
	h.broadcastLocked()
}

func (h *liveTaskHub) delta(key string, d lmbp.TaskDelta) {
	if h == nil || (d.Text == "" && len(d.ToolCalls) == 0) {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.tasks[key]
	if !ok || t.status != "running" {
		return
	}
	changed := false
	if (d.Text != "" || len(d.ToolCalls) > 0) && t.connectionPhase != "" {
		t.connectionPhase = ""
		changed = true
	}
	if d.Text != "" {
		t.totalBytes += len(d.Text)
		if !t.truncated {
			rem := h.maxBytes - t.buf.Len()
			if rem <= 0 {
				t.truncated = true
			} else if len(d.Text) <= rem {
				t.buf.WriteString(d.Text)
				changed = true
			} else {
				// Trim at a valid UTF-8 rune boundary.
				n := rem
				for n > 0 && (d.Text[n]&0xC0) == 0x80 {
					n--
				}
				if n > 0 {
					t.buf.WriteString(d.Text[:n])
				}
				t.truncated = true
				changed = true
			}
		}
	}
	if len(d.ToolCalls) > 0 {
		if t.toolCalls == nil {
			t.toolCalls = map[int]*LiveToolCall{}
		}
		totalArgs := 0
		for _, existing := range t.toolCalls {
			totalArgs += len(existing.Arguments)
		}
		for i, tc := range d.ToolCalls {
			idx := i
			if tc.Index != nil {
				idx = *tc.Index
			}
			if idx < 0 || idx > lmbp.MaxToolCallIndex {
				t.truncated = true
				continue
			}
			entry, exists := t.toolCalls[idx]
			if !exists {
				if len(t.toolCalls) > lmbp.MaxToolCallIndex {
					t.truncated = true
					continue
				}
				entry = &LiveToolCall{Index: idx}
				t.toolCalls[idx] = entry
			}
			if tc.ID != "" && len(tc.ID) <= 128 {
				entry.ID = tc.ID
			}
			if tc.Function.Name != "" {
				if len(entry.Name)+len(tc.Function.Name) <= 256 {
					entry.Name += tc.Function.Name
				} else {
					t.truncated = true
				}
			}
			if tc.Function.Arguments != "" {
				if totalArgs+len(tc.Function.Arguments) <= h.maxBytes {
					entry.Arguments += tc.Function.Arguments
					totalArgs += len(tc.Function.Arguments)
				} else {
					t.truncated = true
				}
			}
		}
		changed = true
	}
	if changed {
		h.broadcastLocked()
	}
}

func appendCappedUTF8(buf *strings.Builder, s string, limit int) (appended, hitCap bool) {
	rem := limit - buf.Len()
	if rem <= 0 {
		return false, true
	}
	if len(s) <= rem {
		buf.WriteString(s)
		return true, false
	}
	n := rem
	for n > 0 && (s[n]&0xC0) == 0x80 {
		n--
	}
	if n > 0 {
		buf.WriteString(s[:n])
		return true, true
	}
	return false, true
}

func (h *liveTaskHub) connection(key string, phase backend.ConnectionPhase) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.tasks[key]
	if t == nil || t.status != "running" || t.connectionPhase == phase {
		return
	}
	t.connectionPhase = phase
	h.broadcastLocked()
}

func (h *liveTaskHub) preview(key, kind, text string) {
	if h == nil || (text == "" && kind != "thought") {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.tasks[key]
	if !ok || t.status != "running" {
		return
	}
	limit := liveTaskPreviewMaxBytes
	if h.maxBytes > 0 && h.maxBytes < limit {
		limit = h.maxBytes
	}
	changed := t.connectionPhase != ""
	t.connectionPhase = ""
	switch kind {
	case "thought":
		// An explicit event can wake the UI without adding any preview bytes.
		changed = changed || !t.thoughtStarted
		t.thoughtStarted = true
		if text != "" {
			appended, _ := appendCappedUTF8(&t.thoughtBuf, text, limit)
			changed = changed || appended
		}
	case "raw":
		appended, _ := appendCappedUTF8(&t.rawBuf, text, limit)
		changed = changed || appended
	}
	if changed {
		h.broadcastLocked()
	}
}

func (h *liveTaskHub) finish(key string, done *lmbp.TaskDone, fail *lmbp.ErrorBody, httpStatus backend.HTTPFailure) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.tasks[key]
	if !ok {
		return
	}
	t.connectionPhase = ""
	t.finishedAt = h.now()
	switch {
	case fail != nil && fail.Code == lmbp.ErrCancelled:
		t.status = "cancelled"
		t.errMsg = fail.Message
	case fail != nil:
		t.status = "error"
		t.httpStatus = httpStatus
		if fail.Message != "" {
			t.errMsg = fail.Message
		} else {
			t.errMsg = fail.Code
		}
	default:
		t.status = "done"
		if done != nil {
			t.finishReason = done.FinishReason
			if done.Usage != nil {
				t.promptTokens = done.Usage.PromptTokens
				t.completionTokens = done.Usage.CompletionTokens
			}
		}
	}
	h.pruneLocked()
	h.armExpiryLocked()
	h.broadcastLocked()
}

// One wake-up for the oldest completed task. A quiet UI must not keep
// model output in memory indefinitely. All callbacks share the hub lock.
func (h *liveTaskHub) armExpiryLocked() {
	if h.closed || h.expiry != nil {
		return
	}
	var earliest time.Time
	for _, task := range h.tasks {
		if task.status != "running" && (earliest.IsZero() || task.finishedAt.Before(earliest)) {
			earliest = task.finishedAt
		}
	}
	if earliest.IsZero() {
		return
	}
	delay := earliest.Add(h.ttl).Sub(h.now())
	h.expiry = time.AfterFunc(max(delay, time.Millisecond), func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.closed {
			return
		}
		h.expiry = nil
		before := len(h.tasks)
		h.pruneLocked()
		if before > len(h.tasks) {
			h.broadcastLocked()
		}
		h.armExpiryLocked()
	})
}

func (h *liveTaskHub) shutdown() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	if h.expiry != nil {
		h.expiry.Stop()
		h.expiry = nil
	}
	h.tasks = map[string]*liveTask{}
	h.order = nil
	h.broadcastLocked()
}

func (h *liveTaskHub) pruneLocked() {
	now := h.now()
	var finished []string
	kept := h.order[:0]
	for _, k := range h.order {
		t, ok := h.tasks[k]
		if !ok {
			continue
		}
		if t.status != "running" {
			if now.Sub(t.finishedAt) >= h.ttl {
				delete(h.tasks, k)
				continue
			}
			finished = append(finished, k)
		}
		kept = append(kept, k)
	}
	h.order = kept
	// Cap total recent finished tasks (oldest finished first).
	if len(finished) > liveTaskMaxRecent {
		sort.Slice(finished, func(i, j int) bool {
			return h.tasks[finished[i]].finishedAt.Before(h.tasks[finished[j]].finishedAt)
		})
		drop := map[string]bool{}
		for _, k := range finished[:len(finished)-liveTaskMaxRecent] {
			delete(h.tasks, k)
			drop[k] = true
		}
		filtered := h.order[:0]
		for _, k := range h.order {
			if !drop[k] {
				filtered = append(filtered, k)
			}
		}
		h.order = filtered
	}
}

func sliceFromOffset(full string, offsets map[string]int, key string) (off int, delta string) {
	if offsets != nil {
		if reqOff, ok := offsets[key]; ok && reqOff >= 0 && reqOff <= len(full) && (reqOff == len(full) || (full[reqOff]&0xC0) != 0x80) {
			off = reqOff
		}
	}
	return off, full[off:]
}

func (h *liveTaskHub) snapshot(ctx context.Context, afterSeq uint64, wait time.Duration, offsets LiveTaskOffsets) LiveTasksResponse {
	if h == nil {
		return LiveTasksResponse{Changed: true, Tasks: []LiveTaskSnapshot{}}
	}
	if afterSeq > 0 && wait > 0 {
		h.mu.Lock()
		if !h.closed && h.seq == afterSeq {
			ch := h.notify
			h.mu.Unlock()
			timer := time.NewTimer(wait)
			select {
			case <-ch:
				timer.Stop()
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
			}
		} else {
			h.mu.Unlock()
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pruneLocked()
	if afterSeq > 0 && h.seq == afterSeq {
		return LiveTasksResponse{Seq: h.seq, Changed: false}
	}
	out := make([]LiveTaskSnapshot, 0, len(h.order))
	for _, k := range h.order {
		t, ok := h.tasks[k]
		if !ok {
			continue
		}
		full := t.buf.String()
		off, delta := sliceFromOffset(full, offsets.Text, k)
		thoughtFull := t.thoughtBuf.String()
		thoughtOff, thoughtDelta := sliceFromOffset(thoughtFull, offsets.Thought, k)
		rawFull := t.rawBuf.String()
		rawOff, rawDelta := sliceFromOffset(rawFull, offsets.Raw, k)
		message := t.errMsg
		if hint := t.httpStatus.LocalHint(offsets.Locale); hint != "" {
			message = hint
		}
		snap := LiveTaskSnapshot{
			Key:               t.key,
			TaskID:            t.taskID,
			ConnectionID:      t.connectionID,
			SaaSName:          t.saasName,
			AdapterID:         t.adapterID,
			SchemeName:        t.schemeName,
			AdapterType:       t.adapterType,
			Model:             t.model,
			Status:            t.status,
			StartedAt:         t.startedAt.UnixMilli(),
			Offset:            off,
			NextOffset:        len(full),
			TotalBytes:        t.totalBytes,
			Truncated:         t.truncated,
			Delta:             delta,
			ConnectionPhase:   t.connectionPhase,
			ThoughtStarted:    t.thoughtStarted,
			ThoughtOffset:     thoughtOff,
			ThoughtNextOffset: len(thoughtFull),
			ThoughtDelta:      thoughtDelta,
			RawOffset:         rawOff,
			RawNextOffset:     len(rawFull),
			RawDelta:          rawDelta,
			FinishReason:      t.finishReason,
			Error:             message,
			PromptTokens:      t.promptTokens,
			CompletionTokens:  t.completionTokens,
		}
		if !t.finishedAt.IsZero() {
			snap.FinishedAt = t.finishedAt.UnixMilli()
		}
		if len(t.toolCalls) > 0 {
			indices := make([]int, 0, len(t.toolCalls))
			for idx := range t.toolCalls {
				indices = append(indices, idx)
			}
			sort.Ints(indices)
			snap.ToolCalls = make([]LiveToolCall, 0, len(indices))
			for _, idx := range indices {
				snap.ToolCalls = append(snap.ToolCalls, *t.toolCalls[idx])
			}
		}
		out = append(out, snap)
	}
	return LiveTasksResponse{
		Seq:     h.seq,
		Changed: true,
		Tasks:   out,
	}
}

// LiveTasks returns running and recently finished tasks with incremental text,
// thought, and raw preview deltas after offsets. When afterSeq > 0 and
// wait > 0, it blocks until new output arrives, wait elapses, or ctx ends.
func (x *Connector) LiveTasks(ctx context.Context, afterSeq uint64, wait time.Duration, offsets LiveTaskOffsets) LiveTasksResponse {
	return x.live.snapshot(ctx, afterSeq, wait, offsets)
}
