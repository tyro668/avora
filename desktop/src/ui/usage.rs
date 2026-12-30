use chrono::{DateTime, Local};
use cpui::{Align, Edges, IconName, Sizing, Style, Ui};
use serde_json::Value;

use crate::i18n::I18n;
use crate::status_contract::fmt_tokens;
use crate::theme::AppTokens;
use crate::ui::kit::{empty_state, hairline_h, modal_frame, type_mark};

/// One profile row in the 7-day token usage modal.
#[derive(Debug, Clone)]
pub struct UsageRow {
    pub name: String,
    pub input: i64,
    pub output: i64,
    pub total: i64,
    pub adapter_type: Option<String>,
}

/// Actions emitted by the Usage modal.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum UsageAction {
    Close,
    Retry,
}

fn fmt_percent(part: i64, whole: i64) -> String {
    if whole <= 0 || part <= 0 {
        return "0%".to_string();
    }
    let pct = (part as f64) * 100.0 / (whole as f64);
    if pct < 0.1 {
        "<0.1%".to_string()
    } else if pct >= 99.95 {
        "100%".to_string()
    } else if pct >= 10.0 {
        format!("{pct:.0}%")
    } else {
        format!("{pct:.1}%")
    }
}

pub fn build_usage_rows(buckets: &[Value], adapters: &[Value], i18n: I18n) -> Vec<UsageRow> {
    let mut rows: Vec<UsageRow> = buckets
        .iter()
        .map(|b| {
            let id = b.get("adapter").and_then(Value::as_str).unwrap_or("");
            let found = adapters
                .iter()
                .find(|a| a.get("id").and_then(Value::as_str) == Some(id));
            let label = if let Some(a) = found {
                a.get("name")
                    .and_then(Value::as_str)
                    .filter(|s| !s.is_empty())
                    .unwrap_or(id)
                    .to_string()
            } else if id.is_empty() {
                i18n.t("unassignedUsage")
            } else {
                i18n.fmt1("deletedUsage", "id", id)
            };
            let adapter_type = found
                .and_then(|a| a.get("type"))
                .and_then(Value::as_str)
                .map(ToString::to_string);
            UsageRow {
                name: label,
                input: b.get("prompt_tokens").and_then(Value::as_i64).unwrap_or(0),
                output: b
                    .get("completion_tokens")
                    .and_then(Value::as_i64)
                    .unwrap_or(0),
                total: b.get("total_tokens").and_then(Value::as_i64).unwrap_or(0),
                adapter_type,
            }
        })
        .collect();
    rows.sort_by_key(|r| std::cmp::Reverse(r.total));
    rows
}

#[allow(clippy::too_many_arguments)]
pub fn render_usage_modal(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    open: bool,
    buckets: &[Value],
    adapters: &[Value],
    updated: Option<DateTime<Local>>,
    usage_error: bool,
) -> Option<UsageAction> {
    if !open {
        return None;
    }

    let mut action = None;
    let rows = build_usage_rows(buckets, adapters, i18n);

    let closed = modal_frame(
        ui,
        t,
        i18n,
        &i18n.t("usage"),
        Some(&i18n.t("localWeek")),
        600.0,
        true,
        true,
        |ui| {
            ui.column().w_fill().gap(16).children(|ui| {
                if usage_error {
                    let msg = match updated {
                        None => i18n.t("usageFailed"),
                        Some(ts) => {
                            i18n.fmt1("showingStaleUsage", "date", ts.format("%Y-%m-%d %H:%M:%S"))
                        }
                    };
                    ui.row().w_fill().gap(12).items_center().children(|ui| {
                        ui.text(msg).text_size(13).text_color(t.fg);
                        ui.spacer();
                        if ui.button(i18n.t("retry")).outline().clicked() {
                            action = Some(UsageAction::Retry);
                        }
                    });
                    if updated.is_none() || rows.is_empty() {
                        return;
                    }
                }

                if rows.is_empty() {
                    ui.container(Style::column().w_fill().h(220))
                        .children(|ui| {
                            empty_state(
                                ui,
                                t,
                                IconName::Table,
                                &i18n.t("noUsage"),
                                &i18n.t("usageHelp"),
                                None,
                            );
                        });
                    return;
                }

                let in_sum: i64 = rows.iter().map(|r| r.input).sum();
                let out_sum: i64 = rows.iter().map(|r| r.output).sum();
                let total: i64 = rows.iter().map(|r| r.total).sum();

                // 3 summary cards
                ui.row().w_fill().gap(12).children(|ui| {
                    summary_card(
                        ui,
                        t,
                        &i18n.t("totalTokens"),
                        &fmt_tokens(total),
                        IconName::Table,
                        &i18n.fmt1("profileCount", "count", rows.len()),
                        true,
                    );
                    summary_card(
                        ui,
                        t,
                        &i18n.t("input"),
                        &fmt_tokens(in_sum),
                        IconName::ArrowUpRight,
                        &fmt_percent(in_sum, total),
                        false,
                    );
                    summary_card(
                        ui,
                        t,
                        &i18n.t("output"),
                        &fmt_tokens(out_sum),
                        IconName::ArrowDownLeft,
                        &fmt_percent(out_sum, total),
                        false,
                    );
                });

                // Framed per-profile table with share bars
                ui.container(
                    Style::column()
                        .w_fill()
                        .p(1)
                        .bg(t.surface)
                        .border(1, t.border)
                        .rounded(12),
                )
                .children(|ui| {
                    // Header row
                    ui.container(
                        Style::row()
                            .w_fill()
                            .h(36)
                            .px(16)
                            .items_center()
                            .bg(t.subtle)
                            .rounded_t(11),
                    )
                    .children(|ui| {
                        ui.container(Style::row().w(Sizing::FILL)).children(|ui| {
                            ui.text(i18n.t("profile"))
                                .text_size(12)
                                .font_medium()
                                .text_color(t.fg2);
                        });
                        num_col_header(ui, t, &i18n.t("input"));
                        num_col_header(ui, t, &i18n.t("output"));
                        num_col_header(ui, t, &i18n.t("total"));
                    });
                    hairline_h(ui, t);

                    for (idx, row) in rows.iter().enumerate() {
                        let share = if total <= 0 {
                            0.0
                        } else {
                            (row.total as f32 / total as f32).clamp(0.0, 1.0)
                        };
                        ui.container(
                            Style::row()
                                .w_fill()
                                .padding(Edges::xy(16, 12))
                                .items_center(),
                        )
                        .children(|ui| {
                            ui.column().w(Sizing::FILL).pr(16).gap(6).children(|ui| {
                                ui.row().w_fill().gap(8).items_center().children(|ui| {
                                    if let Some(atype) = &row.adapter_type {
                                        type_mark(ui, t, Some(atype), 20.0);
                                    }
                                    ui.text(&row.name)
                                        .text_size(13)
                                        .font_medium()
                                        .text_color(t.fg)
                                        .truncate();
                                    ui.spacer();
                                    ui.text(fmt_percent(row.total, total))
                                        .text_size(12)
                                        .tabular_nums(true)
                                        .text_color(t.fg3);
                                });
                                // Proportional share bar
                                ui.container(
                                    Style::row()
                                        .w_fill()
                                        .h(4)
                                        .bg(t.brand100)
                                        .rounded(2)
                                        .overflow_hidden(),
                                )
                                .children(|ui| {
                                    if row.total > 0 {
                                        ui.container(
                                            Style::row()
                                                .w(Sizing::Percent(share.clamp(0.02, 1.0)))
                                                .h_fill()
                                                .bg(t.brand)
                                                .rounded(2),
                                        )
                                        .children(|_| {});
                                    }
                                });
                            });
                            num_col_val(ui, &fmt_tokens(row.input), t.fg2, false);
                            num_col_val(ui, &fmt_tokens(row.output), t.fg2, false);
                            num_col_val(ui, &fmt_tokens(row.total), t.fg, true);
                        });
                        if idx + 1 < rows.len() {
                            hairline_h(ui, t);
                        }
                    }

                    // Grand total row
                    hairline_h(ui, t);
                    ui.container(
                        Style::row()
                            .w_fill()
                            .h(42)
                            .px(16)
                            .items_center()
                            .bg(t.subtle)
                            .rounded_b(11),
                    )
                    .children(|ui| {
                        ui.container(Style::row().w(Sizing::FILL)).children(|ui| {
                            ui.text(i18n.t("grandTotal"))
                                .text_size(13)
                                .font_semibold()
                                .text_color(t.fg);
                        });
                        num_col_val(ui, &fmt_tokens(in_sum), t.fg, true);
                        num_col_val(ui, &fmt_tokens(out_sum), t.fg, true);
                        num_col_val(ui, &fmt_tokens(total), t.fg, true);
                    });
                });

                // Privacy footer note
                ui.row().gap(6).items_center().children(|ui| {
                    ui.icon(IconName::ShieldCheck).size(14).text_color(t.fg3);
                    ui.text(i18n.t("usagePrivacy"))
                        .text_size(12)
                        .text_color(t.fg3);
                });
            });
        },
        None::<fn(&mut Ui<'_>)>,
    );

    if closed && action.is_none() {
        action = Some(UsageAction::Close);
    }

    action
}

fn summary_card(
    ui: &mut Ui<'_>,
    t: AppTokens,
    label: &str,
    value: &str,
    icon: IconName,
    note: &str,
    primary: bool,
) {
    ui.container(
        Style::column()
            .w(Sizing::FILL)
            .padding(Edges::xy(16, 14))
            .gap(8)
            .bg(if primary { t.brand50 } else { t.subtle })
            .border(1, if primary { t.brand100 } else { t.border })
            .rounded(12),
    )
    .children(|ui| {
        ui.row().w_fill().gap(6).items_center().children(|ui| {
            ui.icon(icon)
                .size(14)
                .text_color(if primary { t.brand } else { t.fg3 });
            ui.text(label)
                .text_size(12)
                .font_medium()
                .text_color(if primary { t.brand } else { t.fg2 })
                .truncate();
            ui.spacer();
            ui.text(note)
                .text_size(12)
                .tabular_nums(true)
                .text_color(if primary { t.brand } else { t.fg3 });
        });
        ui.text(value)
            .text_size(20)
            .font_semibold()
            .tabular_nums(true)
            .text_color(if primary { t.brand } else { t.fg })
            .truncate();
    });
}

fn num_col_header(ui: &mut Ui<'_>, t: AppTokens, text: &str) {
    ui.container(Style::row().w(78).pl(10).justify_end())
        .children(|ui| {
            ui.text(text)
                .text_size(12)
                .font_medium()
                .text_color(t.fg2)
                .text_align(Align::End);
        });
}

fn num_col_val(ui: &mut Ui<'_>, text: &str, color: cpui::Color, bold: bool) {
    ui.container(Style::row().w(78).pl(10).justify_end())
        .children(|ui| {
            let txt = ui
                .text(text)
                .text_size(13)
                .tabular_nums(true)
                .text_color(color)
                .text_align(Align::End);
            if bold {
                let _ = txt.font_semibold();
            }
        });
}
