use chrono::{Local, TimeZone};
use serde_json::Value;

use crate::i18n::I18n;

/// One tool call emitted during a live task.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct LiveToolCallView {
    pub index: usize,
    pub id: String,
    pub name: String,
    pub arguments: String,
}

impl LiveToolCallView {
    pub fn from_json(v: &Value) -> Self {
        Self {
            index: v.get("index").and_then(Value::as_u64).unwrap_or(0) as usize,
            id: v
                .get("id")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            name: v
                .get("name")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            arguments: v
                .get("arguments")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
        }
    }
}

/// Unified live-task running phases matching `docs/desktop-status-contract.md`.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum LiveTaskPhase {
    Connecting,
    Retrying,
    Waiting,
    Processing,
    Thinking,
    Generating,
}

impl LiveTaskPhase {
    pub fn label(self, i18n: I18n) -> String {
        match self {
            LiveTaskPhase::Connecting => i18n.t("connecting"),
            LiveTaskPhase::Retrying => i18n.t("retryingConnection"),
            LiveTaskPhase::Waiting => i18n.t("waitingForResponse"),
            LiveTaskPhase::Processing => i18n.t("modelProcessing"),
            LiveTaskPhase::Thinking => i18n.t("thinking"),
            LiveTaskPhase::Generating => i18n.t("generating"),
        }
    }
}

/// In-memory streaming preview state for one task (never persisted to disk).
#[derive(Debug, Clone)]
pub struct LiveTaskState {
    pub key: String,
    pub task_id: String,
    pub connection_id: String,
    pub saas_name: String,
    pub adapter_id: String,
    pub scheme_name: String,
    pub adapter_type: String,
    pub model: String,
    pub status: String,
    pub started_at: i64,
    pub finished_at: i64,
    pub offset: usize,
    pub thought_offset: usize,
    pub raw_offset: usize,
    pub total_bytes: usize,
    pub truncated: bool,
    pub text: String,
    pub connection_phase: Option<LiveTaskPhase>,
    pub thought_started: bool,
    pub thought: String,
    pub raw: String,
    pub tool_calls: Vec<LiveToolCallView>,
    pub finish_reason: String,
    pub error: String,
    pub prompt_tokens: i64,
    pub completion_tokens: i64,
}

impl LiveTaskState {
    const RESPONSE_WAIT_MS: i64 = 3_000;

    pub fn from_snapshot(m: &Value) -> Self {
        let s = |k: &str| m.get(k).and_then(Value::as_str).unwrap_or("").to_string();
        let key = {
            let k = s("key");
            if !k.is_empty() { k } else { s("task_id") }
        };
        let mut state = Self {
            key,
            task_id: s("task_id"),
            connection_id: s("connection_id"),
            saas_name: s("saas_name"),
            adapter_id: s("adapter_id"),
            scheme_name: s("scheme_name"),
            adapter_type: s("adapter_type"),
            model: s("model"),
            status: {
                let st = s("status");
                if st.is_empty() {
                    "running".to_string()
                } else {
                    st
                }
            },
            started_at: m.get("started_at").and_then(Value::as_i64).unwrap_or(0),
            finished_at: 0,
            offset: 0,
            thought_offset: 0,
            raw_offset: 0,
            total_bytes: 0,
            truncated: false,
            text: String::new(),
            connection_phase: None,
            thought_started: false,
            thought: String::new(),
            raw: String::new(),
            tool_calls: Vec::new(),
            finish_reason: String::new(),
            error: String::new(),
            prompt_tokens: 0,
            completion_tokens: 0,
        };
        state.apply_snapshot(m);
        state
    }

    pub fn is_running(&self) -> bool {
        self.status == "running"
    }

    pub fn display_title(&self) -> &str {
        if !self.scheme_name.is_empty() {
            &self.scheme_name
        } else if !self.model.is_empty() {
            &self.model
        } else {
            &self.adapter_id
        }
    }

    fn has_generated_output(&self) -> bool {
        !self.text.is_empty() || !self.tool_calls.is_empty() || !self.raw.is_empty()
    }

    pub fn has_any_output(&self) -> bool {
        self.has_generated_output() || !self.thought.is_empty()
    }

    /// Priority order from `docs/desktop-status-contract.md`:
    /// connecting / retrying / processing > generating > thinking > processing (>= 3s) > waiting.
    pub fn phase_at(&self, now_ms: i64) -> Option<LiveTaskPhase> {
        if !self.is_running() {
            return None;
        }
        if let Some(phase) = self.connection_phase {
            return Some(phase);
        }
        if self.has_generated_output() {
            return Some(LiveTaskPhase::Generating);
        }
        if self.thought_started || !self.thought.is_empty() {
            return Some(LiveTaskPhase::Thinking);
        }
        if self.started_at > 0 && now_ms - self.started_at >= Self::RESPONSE_WAIT_MS {
            return Some(LiveTaskPhase::Processing);
        }
        Some(LiveTaskPhase::Waiting)
    }

    /// Single-line summary shown under each sidebar entry.
    pub fn preview_snippet(&self, now_ms: i64, i18n: I18n) -> String {
        let phase = self.phase_at(now_ms);
        if phase == Some(LiveTaskPhase::Retrying) {
            return i18n.fmt1("liveProgress", "phase", LiveTaskPhase::Retrying.label(i18n));
        }
        let trimmed = self.text.trim();
        if !trimmed.is_empty() {
            return collapse_whitespace(trimmed);
        }
        if !self.tool_calls.is_empty() {
            let first = &self.tool_calls[0].name;
            if self.tool_calls.len() == 1 {
                return if !first.is_empty() {
                    i18n.fmt1("callingTool", "tool", first)
                } else {
                    i18n.t("oneToolCall")
                };
            }
            return if !first.is_empty() {
                i18n.fmt2(
                    "callingTools",
                    "tool",
                    first,
                    "count",
                    self.tool_calls.len(),
                )
            } else {
                i18n.fmt1("toolCallCount", "count", self.tool_calls.len())
            };
        }
        let raw_trimmed = self.raw.trim();
        if !raw_trimmed.is_empty() {
            return i18n.fmt1("previewLine", "text", collapse_whitespace(raw_trimmed));
        }
        let thought_trimmed = self.thought.trim();
        if !thought_trimmed.is_empty() {
            return i18n.fmt1("thinkingLine", "text", collapse_whitespace(thought_trimmed));
        }
        if !self.error.is_empty() {
            return self.error.clone();
        }
        if let Some(p) = phase {
            return i18n.fmt1("liveProgress", "phase", p.label(i18n));
        }
        i18n.t("noText")
    }

    /// Builds plain text copied when the user clicks "Copy output".
    pub fn copyable_output(&self, i18n: I18n) -> String {
        let mut out = self.text.clone();
        for tc in &self.tool_calls {
            if !out.is_empty() {
                out.push_str("\n\n");
            }
            out.push_str(&i18n.fmt2("toolOutput", "tool", &tc.name, "arguments", &tc.arguments));
        }
        if out.is_empty() && !self.raw.is_empty() {
            out.push_str(&self.raw);
        } else if out.is_empty() && !self.thought.is_empty() {
            out.push_str(&self.thought);
        }
        out
    }

    /// Applies an incremental snapshot from `live_tasks`. Returns true if any
    /// output stream (text, thought, raw draft, or tool calls) changed.
    pub fn apply_snapshot(&mut self, m: &Value) -> bool {
        let prev_len = self.text.len() + self.thought.len() + self.raw.len();
        let prev_tools: String = self
            .tool_calls
            .iter()
            .map(|e| format!("{}:{}", e.name, e.arguments))
            .collect();

        if let Some(st) = m.get("status").and_then(Value::as_str) {
            self.status = st.to_string();
        }
        if let Some(v) = m.get("started_at").and_then(Value::as_i64) {
            self.started_at = v;
        }
        if let Some(v) = m.get("finished_at").and_then(Value::as_i64) {
            self.finished_at = v;
        }
        if let Some(v) = m.get("total_bytes").and_then(Value::as_u64) {
            self.total_bytes = v as usize;
        }
        self.connection_phase = match m.get("connection_phase").and_then(Value::as_str) {
            Some("connecting") => Some(LiveTaskPhase::Connecting),
            Some("retrying") => Some(LiveTaskPhase::Retrying),
            Some("processing") => Some(LiveTaskPhase::Processing),
            _ => None,
        };
        self.thought_started = m
            .get("thought_started")
            .and_then(Value::as_bool)
            .unwrap_or(false);
        self.truncated = m.get("truncated").and_then(Value::as_bool).unwrap_or(false);
        if let Some(v) = m.get("finish_reason").and_then(Value::as_str) {
            self.finish_reason = v.to_string();
        }
        self.error = m
            .get("error")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string();
        if let Some(v) = m.get("prompt_tokens").and_then(Value::as_i64) {
            self.prompt_tokens = v;
        }
        if let Some(v) = m.get("completion_tokens").and_then(Value::as_i64) {
            self.completion_tokens = v;
        }

        let (next_text, next_off) = merge_delta(
            &self.text,
            self.offset,
            m.get("offset").and_then(Value::as_u64).unwrap_or(0) as usize,
            m.get("delta").and_then(Value::as_str).unwrap_or(""),
            m.get("next_offset")
                .and_then(Value::as_u64)
                .map(|v| v as usize),
        );
        self.text = next_text;
        self.offset = next_off;

        if m.get("thought_delta").is_some() || m.get("thought_next_offset").is_some() {
            let (next_thought, next_thought_off) = merge_delta(
                &self.thought,
                self.thought_offset,
                m.get("thought_offset").and_then(Value::as_u64).unwrap_or(0) as usize,
                m.get("thought_delta").and_then(Value::as_str).unwrap_or(""),
                m.get("thought_next_offset")
                    .and_then(Value::as_u64)
                    .map(|v| v as usize),
            );
            self.thought = next_thought;
            self.thought_offset = next_thought_off;
        }

        if m.get("raw_delta").is_some() || m.get("raw_next_offset").is_some() {
            let (next_raw, next_raw_off) = merge_delta(
                &self.raw,
                self.raw_offset,
                m.get("raw_offset").and_then(Value::as_u64).unwrap_or(0) as usize,
                m.get("raw_delta").and_then(Value::as_str).unwrap_or(""),
                m.get("raw_next_offset")
                    .and_then(Value::as_u64)
                    .map(|v| v as usize),
            );
            self.raw = next_raw;
            self.raw_offset = next_raw_off;
        }

        self.tool_calls = m
            .get("tool_calls")
            .and_then(Value::as_array)
            .map(|arr| {
                arr.iter()
                    .filter(|e| e.is_object())
                    .map(LiveToolCallView::from_json)
                    .collect()
            })
            .unwrap_or_default();

        let next_tools: String = self
            .tool_calls
            .iter()
            .map(|e| format!("{}:{}", e.name, e.arguments))
            .collect();
        let next_len = self.text.len() + self.thought.len() + self.raw.len();
        next_len != prev_len || next_tools != prev_tools
    }
}

fn merge_delta(
    current: &str,
    current_offset: usize,
    snap_offset: usize,
    delta: &str,
    next_offset: Option<usize>,
) -> (String, usize) {
    let next_text = if snap_offset == 0 {
        delta.to_string()
    } else if snap_offset == current_offset {
        if delta.is_empty() {
            current.to_string()
        } else {
            format!("{current}{delta}")
        }
    } else {
        delta.to_string()
    };
    // UTF-8 byte offsets match the Go kernel contract.
    let fallback_offset = if snap_offset == 0 {
        delta.len()
    } else {
        current_offset
    };
    let out_offset = next_offset.unwrap_or(fallback_offset);
    (next_text, out_offset)
}

fn collapse_whitespace(text: &str) -> String {
    text.split_whitespace().collect::<Vec<_>>().join(" ")
}

pub fn format_clock(epoch_ms: i64) -> String {
    if epoch_ms <= 0 {
        return String::new();
    }
    match Local.timestamp_millis_opt(epoch_ms).single() {
        Some(dt) => dt.format("%H:%M:%S").to_string(),
        None => String::new(),
    }
}

pub fn format_elapsed(task: &LiveTaskState, now_ms: i64) -> String {
    if task.started_at <= 0 {
        return String::new();
    }
    let end_ms = if task.finished_at > 0 {
        task.finished_at
    } else {
        now_ms
    };
    let ms = (end_ms - task.started_at).clamp(0, 86_400_000);
    if ms < 1_000 {
        return format!("{ms}ms");
    }
    let sec = ms as f64 / 1000.0;
    if sec < 60.0 {
        return format!("{sec:.1}s");
    }
    let m = ms / 60_000;
    let s = (ms % 60_000) / 1_000;
    format!("{m}m{s:02}s")
}

pub fn format_live_tokens(n: i64) -> String {
    if n >= 1_000_000 {
        format!("{:.1}M", n as f64 / 1_000_000.0)
    } else if n >= 1_000 {
        format!("{:.1}k", n as f64 / 1_000.0)
    } else {
        n.to_string()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::i18n::Locale;
    use serde_json::json;

    #[test]
    fn incremental_utf8_deltas_append_cleanly() {
        let mut task = LiveTaskState::from_snapshot(&json!({
            "key": "c1:t1",
            "task_id": "t1",
            "scheme_name": "gpt-5",
            "status": "running",
            "started_at": 1000,
            "offset": 0,
            "delta": "你好",
            "next_offset": 6,
            "thought_offset": 0,
            "thought_delta": "先想一下",
            "thought_next_offset": 12
        }));
        assert_eq!(task.text, "你好");
        assert_eq!(task.offset, 6);
        assert_eq!(task.thought, "先想一下");
        assert_eq!(task.thought_offset, 12);

        let grew = task.apply_snapshot(&json!({
            "status": "running",
            "offset": 6,
            "delta": "，世界",
            "next_offset": 15,
            "thought_offset": 12,
            "thought_delta": "",
            "thought_next_offset": 12
        }));
        assert!(grew);
        assert_eq!(task.text, "你好，世界");
        assert_eq!(task.offset, 15);
    }

    #[test]
    fn phase_priority_follows_status_contract() {
        let mut task = LiveTaskState::from_snapshot(&json!({
            "key": "k1",
            "task_id": "t1",
            "status": "running",
            "started_at": 1000
        }));
        assert_eq!(task.phase_at(2000), Some(LiveTaskPhase::Waiting));
        assert_eq!(task.phase_at(4500), Some(LiveTaskPhase::Processing));

        task.apply_snapshot(&json!({ "status": "running", "thought_started": true }));
        assert_eq!(task.phase_at(2000), Some(LiveTaskPhase::Thinking));

        task.apply_snapshot(&json!({
            "status": "running",
            "offset": 0,
            "delta": "hi",
            "next_offset": 2
        }));
        assert_eq!(task.phase_at(2000), Some(LiveTaskPhase::Generating));

        task.apply_snapshot(&json!({
            "status": "running",
            "connection_phase": "retrying",
            "offset": 2,
            "delta": "",
            "next_offset": 2
        }));
        assert_eq!(task.phase_at(2000), Some(LiveTaskPhase::Retrying));
        assert_eq!(
            task.preview_snippet(2000, I18n::new(Locale::Zh)),
            "连接重试中…"
        );
    }
}
