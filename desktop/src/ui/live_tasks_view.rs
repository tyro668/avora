use std::collections::{HashMap, HashSet};
use std::time::Instant;

use chrono::Utc;
use cpui::{Edges, IconName, Sizing, Style, Ui};
use serde_json::Value;

use crate::i18n::I18n;
use crate::live_tasks::{
    LiveTaskPhase, LiveTaskState, LiveToolCallView, format_clock, format_elapsed,
    format_live_tokens,
};
use crate::status_contract::UiTone;
use crate::theme::AppTokens;
use crate::ui::kit::{
    app_alert, clickable_surface, empty_state, hairline_h, hairline_v, modal_frame, status_badge,
    status_dot, type_mark,
};

/// In-memory state for the Live Task Output modal.
#[derive(Debug, Default)]
pub struct LiveTasksUiState {
    pub open: bool,
    pub tasks_by_key: HashMap<String, LiveTaskState>,
    pub order: Vec<String>,
    pub collapsed_thoughts: HashSet<String>,
    pub selected_key: Option<String>,
    pub seq: u64,
    pub loading: bool,
    pub auto_scroll: bool,
    pub copied_until: Option<Instant>,
    pub poll_error: Option<String>,
    pub poll_error_count: u32,
}

impl LiveTasksUiState {
    pub fn reset_for_open(&mut self) {
        self.open = true;
        self.loading = true;
        self.auto_scroll = true;
        self.poll_error = None;
        self.poll_error_count = 0;
        self.seq = 0;
        self.tasks_by_key.clear();
        self.order.clear();
        self.collapsed_thoughts.clear();
        self.selected_key = None;
        self.copied_until = None;
    }

    pub fn offsets(
        &self,
    ) -> (
        HashMap<String, usize>,
        HashMap<String, usize>,
        HashMap<String, usize>,
    ) {
        let text = self
            .tasks_by_key
            .iter()
            .map(|(k, v)| (k.clone(), v.offset))
            .collect();
        let thought = self
            .tasks_by_key
            .iter()
            .map(|(k, v)| (k.clone(), v.thought_offset))
            .collect();
        let raw = self
            .tasks_by_key
            .iter()
            .map(|(k, v)| (k.clone(), v.raw_offset))
            .collect();
        (text, thought, raw)
    }

    pub fn apply_poll_response(&mut self, resp: &Value, initial: bool) {
        let next_seq = resp.get("seq").and_then(Value::as_u64).unwrap_or(self.seq);
        let changed = resp.get("changed").and_then(Value::as_bool) != Some(false) || initial;
        if changed {
            let list = resp
                .get("tasks")
                .and_then(Value::as_array)
                .map(Vec::as_slice)
                .unwrap_or(&[]);
            let mut seen = HashSet::new();
            let mut next_order = Vec::new();
            for item in list {
                if !item.is_object() {
                    continue;
                }
                let key = item
                    .get("key")
                    .or_else(|| item.get("task_id"))
                    .and_then(Value::as_str)
                    .unwrap_or("")
                    .to_string();
                if key.is_empty() {
                    continue;
                }
                seen.insert(key.clone());
                next_order.push(key.clone());
                if let Some(existing) = self.tasks_by_key.get_mut(&key) {
                    existing.apply_snapshot(item);
                } else {
                    self.tasks_by_key
                        .insert(key, LiveTaskState::from_snapshot(item));
                }
            }
            self.tasks_by_key.retain(|k, _| seen.contains(k));
            self.collapsed_thoughts.retain(|k| seen.contains(k));
            self.order = next_order;

            let valid_selection = self
                .selected_key
                .as_ref()
                .is_some_and(|k| self.tasks_by_key.contains_key(k));
            if !valid_selection {
                let (running, recent) = self.grouped_keys();
                self.selected_key = running.first().or_else(|| recent.first()).cloned();
            }
        }
        self.seq = next_seq;
        self.loading = false;
        self.poll_error = None;
        self.poll_error_count = 0;
    }

    pub fn has_running(&self) -> bool {
        self.tasks_by_key.values().any(LiveTaskState::is_running)
    }

    pub fn grouped_keys(&self) -> (Vec<String>, Vec<String>) {
        let mut running: Vec<&LiveTaskState> = Vec::new();
        let mut recent: Vec<&LiveTaskState> = Vec::new();
        for k in &self.order {
            if let Some(task) = self.tasks_by_key.get(k) {
                if task.is_running() {
                    running.push(task);
                } else {
                    recent.push(task);
                }
            }
        }
        running.sort_by_key(|t| std::cmp::Reverse(t.started_at));
        recent.sort_by_key(|t| {
            let ts = if t.finished_at > 0 {
                t.finished_at
            } else {
                t.started_at
            };
            std::cmp::Reverse(ts)
        });
        (
            running.into_iter().map(|t| t.key.clone()).collect(),
            recent.into_iter().map(|t| t.key.clone()).collect(),
        )
    }
}

/// Renders the Live Task Output master-detail modal. Returns `true` when closed.
pub fn render_live_tasks_modal(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    state: &mut LiveTasksUiState,
) -> bool {
    if !state.open {
        return false;
    }

    let now_ms = Utc::now().timestamp_millis();
    let (running_keys, recent_keys) = state.grouped_keys();
    let subtitle = if state.loading {
        i18n.t("connectingToOutput")
    } else if !running_keys.is_empty() && !recent_keys.is_empty() {
        i18n.fmt2(
            "runningAndRecent",
            "running",
            running_keys.len(),
            "recent",
            recent_keys.len(),
        )
    } else if !running_keys.is_empty() {
        i18n.fmt1("streamingCount", "count", running_keys.len())
    } else if !recent_keys.is_empty() {
        i18n.fmt1("recentCount", "count", recent_keys.len())
    } else {
        i18n.t("noRunningTasks")
    };

    let selected_usage = state
        .selected_key
        .as_ref()
        .and_then(|k| state.tasks_by_key.get(k))
        .filter(|task| task.prompt_tokens > 0 || task.completion_tokens > 0)
        .map(|task| (task.prompt_tokens, task.completion_tokens));

    let mut close_clicked = false;
    let closed = modal_frame(
        ui,
        t,
        i18n,
        &i18n.t("liveOutput"),
        Some(&subtitle),
        860.0,
        false,
        true,
        |ui| {
            if state.loading {
                ui.container(Style::column().w_fill().h(260).center())
                    .children(|ui| {
                        ui.spinner().size(20);
                    });
            } else if let (Some(err), None) = (&state.poll_error, &state.selected_key) {
                let msg = i18n.fmt1("liveTasksError", "error", err);
                app_alert(ui, t, UiTone::Danger, None, Some(&msg), None, false);
            } else if state.selected_key.is_none() {
                ui.container(Style::column().w_fill().h(260))
                    .children(|ui| {
                        empty_state(
                            ui,
                            t,
                            IconName::List,
                            &i18n.t("noRunningTasks"),
                            &i18n.t("liveTasksIntro"),
                            None,
                        );
                    });
            } else {
                ui.container(
                    Style::row()
                        .w_fill()
                        .h(430)
                        .bg(t.surface)
                        .border(1, t.border)
                        .rounded(8)
                        .overflow_hidden(),
                )
                .children(|ui| {
                    // Left sidebar
                    render_sidebar(ui, t, i18n, now_ms, &running_keys, &recent_keys, state);
                    hairline_v(ui, t, None);
                    // Right streaming detail pane
                    if let Some(sel_key) = state.selected_key.clone()
                        && let Some(task) = state.tasks_by_key.get(&sel_key).cloned()
                    {
                        render_detail_pane(ui, t, i18n, now_ms, &task, state);
                    }
                });
            }
        },
        Some(|ui: &mut Ui<'_>| {
            ui.row().gap(6).items_center().children(|ui| {
                ui.icon(IconName::ShieldCheck).size(14).text_color(t.fg3);
                ui.text(i18n.t("memoryOnly"))
                    .text_size(12)
                    .text_color(t.fg3)
                    .truncate();
                if let Some((in_tok, out_tok)) = selected_usage {
                    ui.text("  ·  ").text_size(12).text_color(t.fg3);
                    ui.text(i18n.fmt2(
                        "tokenCounts",
                        "input",
                        format_live_tokens(in_tok),
                        "output",
                        format_live_tokens(out_tok),
                    ))
                    .text_size(12)
                    .mono()
                    .text_color(t.fg2);
                }
            });
            ui.spacer();
            if ui.button(i18n.t("close")).outline().clicked() {
                close_clicked = true;
            }
        }),
    );

    closed || close_clicked
}

fn render_sidebar(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    now_ms: i64,
    running_keys: &[String],
    recent_keys: &[String],
    state: &mut LiveTasksUiState,
) {
    ui.container(Style::column().w(244).h_fill().bg(t.subtle))
        .children(|ui| {
            ui.scroll().fill().pb(8).children(|ui| {
                if !running_keys.is_empty() {
                    group_header(ui, t, &i18n.t("running"), running_keys.len(), true, false);
                    for key in running_keys {
                        if let Some(task) = state.tasks_by_key.get(key).cloned() {
                            sidebar_item(ui, t, i18n, now_ms, &task, state);
                        }
                    }
                }
                if !recent_keys.is_empty() {
                    group_header(
                        ui,
                        t,
                        &i18n.t("recent"),
                        recent_keys.len(),
                        false,
                        !running_keys.is_empty(),
                    );
                    for key in recent_keys {
                        if let Some(task) = state.tasks_by_key.get(key).cloned() {
                            sidebar_item(ui, t, i18n, now_ms, &task, state);
                        }
                    }
                }
            });
        });
}

fn group_header(
    ui: &mut Ui<'_>,
    t: AppTokens,
    label: &str,
    count: usize,
    highlight: bool,
    top_pad: bool,
) {
    ui.container(
        Style::row()
            .w_fill()
            .padding(Edges {
                left: 12.0,
                right: 12.0,
                top: if top_pad { 12.0 } else { 8.0 },
                bottom: 6.0,
            })
            .gap(6)
            .items_center(),
    )
    .children(|ui| {
        ui.text(label)
            .text_size(12)
            .font_semibold()
            .text_color(if highlight { t.brand } else { t.fg3 });
        ui.container(
            Style::row()
                .px(6)
                .py(1)
                .bg(if highlight { t.brand50 } else { t.muted_bg })
                .border(1, if highlight { t.brand100 } else { t.border })
                .rounded(6),
        )
        .children(|ui| {
            ui.text(count.to_string())
                .text_size(11)
                .mono()
                .font_semibold()
                .text_color(if highlight { t.brand } else { t.fg3 });
        });
    });
}

fn sidebar_item(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    now_ms: i64,
    task: &LiveTaskState,
    state: &mut LiveTasksUiState,
) {
    let selected = state.selected_key.as_deref() == Some(task.key.as_str());
    let clock = format_clock(task.started_at);
    let elapsed = format_elapsed(task, now_ms);
    let dot_tone = match task.status.as_str() {
        "running" => UiTone::Brand,
        "done" => UiTone::Success,
        "error" => UiTone::Danger,
        _ => UiTone::Neutral,
    };

    ui.key(&task.key, |ui| {
        let bg = if selected { t.brand50 } else { t.subtle };
        let (_, clicked) = clickable_surface(
            ui,
            Style::row().w_fill().bg(bg),
            if selected { None } else { Some(t.muted_bg) },
            |ui| {
                ui.container(
                    Style::column()
                        .w(3)
                        .h_fill()
                        .bg(if selected { t.brand } else { bg }),
                )
                .children(|_| {});
                ui.container(
                    Style::column()
                        .w(Sizing::FILL)
                        .padding(Edges {
                            left: 9.0,
                            right: 12.0,
                            top: 9.0,
                            bottom: 9.0,
                        })
                        .gap(5),
                )
                .children(|ui| {
                    ui.row().w_fill().gap(6).items_center().children(|ui| {
                        ui.container(Style::row().w(Sizing::FILL).gap(6).items_center())
                            .children(|ui| {
                                if task.is_running() {
                                    ui.spinner().size(11);
                                } else {
                                    status_dot(ui, t, dot_tone, 7.0);
                                }
                                type_mark(ui, t, Some(&task.adapter_type), 18.0);
                                let txt = ui
                                    .text(task.display_title())
                                    .text_size(12)
                                    .text_color(if selected { t.brand } else { t.fg })
                                    .truncate();
                                if selected {
                                    let _ = txt.font_semibold();
                                } else {
                                    let _ = txt.font_medium();
                                }
                            });
                        if !clock.is_empty() {
                            ui.container(Style::row().layout_priority(2.0))
                                .children(|ui| {
                                    ui.text(&clock)
                                        .text_size(11)
                                        .mono()
                                        .text_color(t.fg3)
                                        .truncate();
                                });
                        }
                    });

                    ui.row().w_fill().gap(4).items_center().children(|ui| {
                        if !elapsed.is_empty() {
                            ui.container(Style::row().gap(4).items_center().layout_priority(2.0))
                                .children(|ui| {
                                    ui.text(&elapsed)
                                        .text_size(11)
                                        .mono()
                                        .text_color(t.fg2)
                                        .truncate();
                                    ui.text("·").text_size(11).text_color(t.fg3).truncate();
                                });
                        }
                        ui.text(task.preview_snippet(now_ms, i18n))
                            .text_size(11)
                            .text_color(if task.status == "error" {
                                t.danger
                            } else {
                                t.fg2
                            })
                            .w(Sizing::FILL)
                            .truncate();
                    });
                });
            },
        );
        if clicked && !selected {
            state.selected_key = Some(task.key.clone());
            state.auto_scroll = true;
            state.copied_until = None;
        }
        hairline_h(ui, t);
    });
}

fn render_detail_pane(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    now_ms: i64,
    task: &LiveTaskState,
    state: &mut LiveTasksUiState,
) {
    let elapsed = format_elapsed(task, now_ms);
    let clock = format_clock(task.started_at);
    let copied = state
        .copied_until
        .is_some_and(|until| Instant::now() < until);
    let show_raw_draft = !task.raw.is_empty() && task.text.is_empty() && task.tool_calls.is_empty();

    ui.container(Style::column().w(Sizing::FILL).h_fill().bg(t.surface))
        .children(|ui| {
            // Detail header: keep left metadata in a flexible container so the
            // right status badge, clock, elapsed time, and copy action never
            // get compressed or wrap onto multiple lines.
            ui.container(
                Style::row()
                    .w_fill()
                    .padding(Edges::xy(16, 10))
                    .gap(10)
                    .items_center()
                    .bg(t.surface),
            )
            .children(|ui| {
                ui.container(Style::row().w(Sizing::FILL).gap(8).items_center())
                    .children(|ui| {
                        type_mark(ui, t, Some(&task.adapter_type), 20.0);
                        ui.text(task.display_title())
                            .text_size(13)
                            .font_semibold()
                            .text_color(t.fg)
                            .truncate();
                        if !task.model.is_empty() && task.model != task.display_title() {
                            ui.container(
                                Style::row()
                                    .px(6)
                                    .py(2)
                                    .bg(t.subtle)
                                    .border(1, t.border)
                                    .rounded(6),
                            )
                            .children(|ui| {
                                ui.text(&task.model)
                                    .text_size(12)
                                    .mono()
                                    .text_color(t.fg2)
                                    .truncate();
                            });
                        }
                        if !task.saas_name.is_empty() {
                            ui.text(i18n.fmt1("fromApp", "app", &task.saas_name))
                                .text_size(12)
                                .text_color(t.fg2)
                                .truncate();
                        }
                    });

                ui.container(Style::row().gap(8).items_center().layout_priority(2.0))
                    .children(|ui| {
                        if !clock.is_empty() {
                            ui.text(&clock)
                                .text_size(12)
                                .mono()
                                .text_color(t.fg3)
                                .truncate();
                        }
                        render_task_status_badge(ui, t, i18n, now_ms, task);
                        if !elapsed.is_empty() {
                            ui.text(&elapsed)
                                .text_size(12)
                                .mono()
                                .text_color(t.fg3)
                                .truncate();
                        }
                        let copy_tip = if copied {
                            i18n.t("copied")
                        } else {
                            i18n.t("copyOutput")
                        };
                        if ui
                            .button(&copy_tip)
                            .icon(if copied {
                                IconName::Check
                            } else {
                                IconName::Copy
                            })
                            .icon_only()
                            .tooltip(&copy_tip)
                            .outline()
                            .small()
                            .disabled(!task.has_any_output())
                            .clicked()
                        {
                            ui.copy_text(task.copyable_output(i18n));
                            state.copied_until =
                                Some(Instant::now() + std::time::Duration::from_secs(2));
                        }
                    });
            });
            hairline_h(ui, t);

            // Output stream body
            ui.container(Style::stack().w_fill().h(Sizing::FILL))
                .children(|ui| {
                    let mut scroll = ui.scroll().fill().p(16).gap(12);
                    if state.auto_scroll {
                        scroll = scroll.stick_to_end();
                    }
                    let (_, scroll_resp) = scroll.children_with_response(|ui| {
                        if !task.thought.is_empty() {
                            render_thought_card(ui, t, i18n, now_ms, task, state);
                        }
                        if show_raw_draft {
                            render_raw_draft_card(ui, t, i18n, task);
                        }
                        if task.is_running()
                            && (!task.has_any_output()
                                || task.phase_at(now_ms) == Some(LiveTaskPhase::Retrying))
                        {
                            if let Some(phase) = task.phase_at(now_ms) {
                                ui.row().gap(8).items_center().children(|ui| {
                                    ui.spinner().size(14);
                                    ui.text(i18n.fmt1("liveProgress", "phase", phase.label(i18n)))
                                        .text_size(13)
                                        .text_color(t.fg2);
                                });
                            }
                        } else if !task.has_any_output() && task.error.is_empty() {
                            ui.text(i18n.t("modelNoText"))
                                .text_size(13)
                                .text_color(t.fg3);
                        }

                        if !task.text.is_empty() {
                            let display = if task.is_running() {
                                format!("{} ▌", task.text)
                            } else {
                                task.text.clone()
                            };
                            ui.text(display)
                                .text_size(13)
                                .line_height(22)
                                .text_color(t.fg)
                                .selectable();
                        }

                        for tc in &task.tool_calls {
                            render_tool_call_card(ui, t, i18n, tc);
                        }

                        if task.truncated {
                            ui.text(i18n.t("previewTruncated"))
                                .text_size(12)
                                .text_color(t.fg3);
                        }

                        if !task.error.is_empty() {
                            app_alert(
                                ui,
                                t,
                                if task.status == "cancelled" {
                                    UiTone::Neutral
                                } else {
                                    UiTone::Danger
                                },
                                None,
                                Some(&task.error),
                                None,
                                true,
                            );
                        }
                    });

                    // Sync auto_scroll with actual scroll position
                    let at_end = ui.is_scrolled_to_end(&scroll_resp);
                    if !at_end && state.auto_scroll {
                        if let Some(m) = ui.scroll_metrics(&scroll_resp)
                            && m.max_offset() - ui.scroll_offset(&scroll_resp) > 40.0
                        {
                            state.auto_scroll = false;
                        }
                    } else if at_end && !state.auto_scroll {
                        state.auto_scroll = true;
                    }

                    if !state.auto_scroll {
                        ui.container(Style::row().absolute().right(14).bottom(12))
                            .children(|ui| {
                                if ui
                                    .button(i18n.t("scrollToBottom"))
                                    .icon(IconName::ArrowDown)
                                    .outline()
                                    .small()
                                    .clicked()
                                {
                                    state.auto_scroll = true;
                                    ui.scroll_to_end(&scroll_resp);
                                }
                            });
                    }
                });
        });
}

fn render_task_status_badge(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    now_ms: i64,
    task: &LiveTaskState,
) {
    match task.status.as_str() {
        "running" => {
            let phase_label = task
                .phase_at(now_ms)
                .map(|p| p.label(i18n))
                .unwrap_or_else(|| i18n.t("running"));
            ui.container(
                Style::row()
                    .h(22)
                    .px(8)
                    .gap(5)
                    .items_center()
                    .layout_priority(2.0)
                    .bg(t.brand50)
                    .border(1, t.brand100)
                    .rounded(6),
            )
            .children(|ui| {
                ui.spinner().size(11);
                ui.text(phase_label)
                    .text_size(12)
                    .font_medium()
                    .text_color(t.brand)
                    .truncate();
            });
        }
        "done" => status_badge(ui, t, &i18n.t("completed"), UiTone::Success, true, None),
        "cancelled" => status_badge(ui, t, &i18n.t("cancelled"), UiTone::Neutral, true, None),
        _ => status_badge(ui, t, &i18n.t("taskError"), UiTone::Danger, true, None),
    }
}

fn render_thought_card(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    now_ms: i64,
    task: &LiveTaskState,
    state: &mut LiveTasksUiState,
) {
    let collapsed = state.collapsed_thoughts.contains(&task.key);
    let actively_thinking = task.phase_at(now_ms) == Some(LiveTaskPhase::Thinking);

    ui.container(
        Style::column()
            .w_fill()
            .p(1)
            .bg(t.subtle)
            .border(1, t.border)
            .rounded(8),
    )
    .children(|ui| {
        let (_, clicked) = clickable_surface(
            ui,
            Style::row()
                .w_fill()
                .padding(Edges::xy(12, 8))
                .gap(6)
                .items_center(),
            Some(t.muted_bg),
            |ui| {
                ui.icon(IconName::Sparkle).size(13).text_color(t.brand);
                ui.text(if actively_thinking {
                    i18n.t("thinkingNow")
                } else {
                    i18n.t("reasoningPreview")
                })
                .text_size(12)
                .font_semibold()
                .text_color(t.fg2);
                ui.spacer();
                ui.icon(if collapsed {
                    IconName::ChevronRight
                } else {
                    IconName::ChevronDown
                })
                .size(14)
                .text_color(t.fg3);
            },
        );
        if clicked {
            if collapsed {
                state.collapsed_thoughts.remove(&task.key);
            } else {
                state.collapsed_thoughts.insert(task.key.clone());
            }
        }
        if !collapsed {
            hairline_h(ui, t);
            let display = if actively_thinking {
                format!("{} ▌", task.thought)
            } else {
                task.thought.clone()
            };
            ui.container(Style::column().w_fill().p(12)).children(|ui| {
                ui.text(display)
                    .text_size(12)
                    .line_height(19)
                    .text_color(t.fg2)
                    .selectable();
            });
        }
    });
}

fn render_raw_draft_card(ui: &mut Ui<'_>, t: AppTokens, i18n: I18n, task: &LiveTaskState) {
    ui.container(
        Style::column()
            .w_fill()
            .p(1)
            .bg(t.subtle)
            .border(1, t.border)
            .rounded(8),
    )
    .children(|ui| {
        ui.container(
            Style::row()
                .w_fill()
                .padding(Edges::xy(12, 8))
                .gap(6)
                .items_center(),
        )
        .children(|ui| {
            if task.is_running() {
                ui.spinner().size(11);
            } else {
                ui.icon(IconName::FileCode).size(13).text_color(t.fg2);
            }
            ui.text(if task.is_running() {
                i18n.t("structuredStream")
            } else {
                i18n.t("structuredDraft")
            })
            .text_size(12)
            .font_semibold()
            .text_color(t.fg2);
        });
        hairline_h(ui, t);
        let display = if task.is_running() {
            format!("{} ▌", task.raw)
        } else {
            task.raw.clone()
        };
        ui.container(Style::column().w_fill().p(12)).children(|ui| {
            ui.text(display)
                .text_size(12)
                .mono()
                .line_height(19)
                .text_color(t.fg)
                .selectable();
        });
    });
}

fn render_tool_call_card(ui: &mut Ui<'_>, t: AppTokens, i18n: I18n, tc: &LiveToolCallView) {
    ui.container(
        Style::column()
            .w_fill()
            .p(10)
            .gap(6)
            .bg(t.subtle)
            .border(1, t.border)
            .rounded(8),
    )
    .children(|ui| {
        ui.row().w_fill().gap(6).items_center().children(|ui| {
            ui.icon(IconName::Wrench).size(13).text_color(t.brand);
            let name = if !tc.name.is_empty() {
                tc.name.clone()
            } else {
                i18n.fmt1("toolNumber", "index", tc.index + 1)
            };
            ui.text(name)
                .text_size(12)
                .mono()
                .font_semibold()
                .text_color(t.fg)
                .truncate();
            ui.spacer();
            if !tc.id.is_empty() {
                ui.text(&tc.id).text_size(12).mono().text_color(t.fg3);
            }
        });
        if !tc.arguments.is_empty() {
            ui.text(&tc.arguments)
                .text_size(12)
                .mono()
                .line_height(18)
                .text_color(t.fg2)
                .selectable();
        }
    });
}
