use cpui::{CursorIcon, Edges, IconName, Sizing, Style, Ui};
use serde_json::Value;

use crate::i18n::I18n;
use crate::status_contract::{
    DesktopStatus, StatusLevel, UiTone, bar_status, clean_error, kernel_error_hint, level_tone,
};
use crate::theme::AppTokens;
use crate::ui::kit::{app_alert, clickable_surface, hairline_h, hairline_v, icon_tile, status_dot};
use crate::version::app_version_label;

/// User intents emitted by the persistent top warning banner.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum WarningBannerAction {
    ViewDetails(String),
    Dismiss(String),
}

/// Top warning bar displayed whenever revoked connections have undeleted key files.
pub fn cleanup_warning_banner(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    ds: &DesktopStatus,
    dismissed: Option<&str>,
) -> Option<WarningBannerAction> {
    let warning = ds.cleanup_warning.as_deref()?;
    if dismissed == Some(warning) {
        return None;
    }

    let mut action = None;
    let label = if ds.cleanup_pending > 0 {
        i18n.fmt1("keyCleanupCount", "count", ds.cleanup_pending)
    } else {
        i18n.t("keyCleanupNextLaunch")
    };

    ui.container(
        Style::row()
            .w_fill()
            .h(40)
            .padding(Edges {
                left: 24.0,
                right: 16.0,
                top: 0.0,
                bottom: 0.0,
            })
            .gap(8)
            .items_center()
            .bg(t.danger50),
    )
    .children(|ui| {
        ui.icon(IconName::Warning).size(16).text_color(t.danger_fg);
        ui.text(&label)
            .text_size(13)
            .text_color(t.danger_fg)
            .truncate();
        if ui.button(i18n.t("viewDetails")).link().small().clicked() {
            action = Some(WarningBannerAction::ViewDetails(warning.to_string()));
        }
        ui.spacer();
        let close_tip = i18n.t("close");
        if ui
            .button(&close_tip)
            .icon(IconName::Close)
            .icon_only()
            .tooltip(&close_tip)
            .small()
            .ghost()
            .clicked()
        {
            action = Some(WarningBannerAction::Dismiss(warning.to_string()));
        }
    });
    ui.container(Style::row().w_fill().h(1).bg(t.danger200))
        .children(|_| {});

    action
}

/// User intents emitted by the full-window kernel startup failure page.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum KernelErrorAction {
    Copy(bool),
    OpenDataDir,
    Retry,
}

/// Full-window error screen shown when the native kernel failed to load or start.
pub fn kernel_error_page(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    raw_error: &str,
    details_open: &mut bool,
) -> Option<KernelErrorAction> {
    let mut action = None;
    let cleaned = clean_error(raw_error);
    let hint = kernel_error_hint(&cleaned, i18n);

    ui.container(Style::column().fill().center().bg(t.subtle).p(24))
        .children(|ui| {
            ui.container(
                Style::column()
                    .w(520)
                    .p(32)
                    .gap(16)
                    .bg(t.surface)
                    .border(1, t.border)
                    .rounded(12),
            )
            .children(|ui| {
                ui.row().w_fill().gap(16).items_center().children(|ui| {
                    icon_tile(ui, t, IconName::Warning, 40.0, Some(UiTone::Danger));
                    ui.column().w(Sizing::FILL).gap(2).children(|ui| {
                        ui.text(i18n.t("cannotStart"))
                            .text_size(20)
                            .font_semibold()
                            .text_color(t.fg);
                        ui.text(i18n.t("kernelNotRunning"))
                            .text_size(13)
                            .text_color(t.fg2);
                    });
                });

                if let Some((title, msg)) = &hint {
                    app_alert(ui, t, UiTone::Warning, Some(title), Some(msg), None, false);
                }

                ui.row().w_fill().items_center().children(|ui| {
                    let (_, toggled) = clickable_surface(
                        ui,
                        Style::row().gap(6).items_center().py(4),
                        None,
                        |ui| {
                            ui.icon(if *details_open {
                                IconName::ChevronDown
                            } else {
                                IconName::ChevronRight
                            })
                            .size(16)
                            .text_color(t.fg);
                            ui.text(i18n.t("errorDetails"))
                                .text_size(13)
                                .font_medium()
                                .text_color(t.fg);
                        },
                    );
                    if toggled {
                        *details_open = !*details_open;
                    }
                    ui.spacer();
                    if ui
                        .button(i18n.t("copy"))
                        .icon(IconName::Copy)
                        .ghost()
                        .small()
                        .clicked()
                    {
                        ui.copy_text(&cleaned);
                        action = Some(KernelErrorAction::Copy(true));
                    }
                });

                if *details_open {
                    ui.container(
                        Style::column()
                            .w_fill()
                            .max_h(180)
                            .p(12)
                            .bg(t.muted_bg)
                            .rounded(8),
                    )
                    .children(|ui| {
                        ui.scroll().w_fill().max_h(156).children(|ui| {
                            ui.text(&cleaned)
                                .text_size(12)
                                .mono()
                                .text_color(t.fg2)
                                .selectable();
                        });
                    });
                }

                ui.row().w_fill().pt(8).gap(8).justify_end().children(|ui| {
                    if ui
                        .button(i18n.t("openDataFolder"))
                        .icon(IconName::Folder)
                        .outline()
                        .clicked()
                    {
                        action = Some(KernelErrorAction::OpenDataDir);
                    }
                    if ui
                        .button(i18n.t("retry"))
                        .icon(IconName::Refresh)
                        .primary()
                        .clicked()
                    {
                        action = Some(KernelErrorAction::Retry);
                    }
                });
            });
        });

    action
}

/// User intents emitted by the 56px bottom status bar.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum StatusBarAction {
    OpenConnections,
    OpenLiveTasks,
    OpenUsage,
    OpenUpdate,
}

/// Bottom 56px status bar mirroring `ProfileWorkspace._statusBar`.
pub fn bottom_status_bar(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    status: Option<&Value>,
    has_update_dot: bool,
) -> Option<StatusBarAction> {
    let mut action = None;
    let ds = DesktopStatus::parse(status, i18n);
    let paired = ds.paired();
    let bar = bar_status(&ds, i18n);
    let tone = level_tone(bar.level);
    let c = t.tone_colors(tone);
    let pill_fg = if tone == UiTone::Neutral {
        t.neutral
    } else {
        c.fg
    };

    let device = status
        .and_then(|s| s.get("device_name").or_else(|| s.get("device_id")))
        .and_then(Value::as_str)
        .filter(|s| !s.is_empty())
        .map(ToString::to_string)
        .unwrap_or_else(|| i18n.t("thisDevice"));

    let running_count = if ds.stale { 0 } else { ds.running_tasks };
    let count_str = if ds.stale {
        "—".to_string()
    } else {
        running_count.to_string()
    };

    hairline_h(ui, t);
    ui.container(
        Style::row()
            .w_fill()
            .h(56)
            .px(24)
            .gap(12)
            .items_center()
            .bg(t.surface),
    )
    .children(|ui| {
        // Left cluster: connection status pill + device name + running tasks
        ui.row()
            .w(Sizing::FILL)
            .gap(14)
            .items_center()
            .children(|ui| {
                let (_, pill_clicked) = clickable_surface(
                    ui,
                    Style::row()
                        .h(32)
                        .px(12)
                        .gap(8)
                        .items_center()
                        .bg(c.bg)
                        .border(1, c.border)
                        .rounded(8),
                    None,
                    |ui| {
                        if matches!(bar.level, StatusLevel::Warn | StatusLevel::Error) {
                            ui.icon(IconName::Warning).size(15).text_color(pill_fg);
                        } else {
                            status_dot(ui, t, tone, 8.0);
                        }
                        ui.text(&bar.label)
                            .text_size(13)
                            .font_semibold()
                            .text_color(pill_fg);
                        ui.container(Style::column().w(1).h(16).bg(pill_fg.alpha(0.25)))
                            .children(|_| {});
                        ui.text(if paired {
                            i18n.t("connectionDetails")
                        } else {
                            i18n.t("connectNow")
                        })
                        .text_size(13)
                        .font_medium()
                        .text_color(pill_fg);
                    },
                );
                if pill_clicked {
                    action = Some(StatusBarAction::OpenConnections);
                }

                hairline_v(ui, t, Some(20.0));

                ui.row().gap(6).items_center().max_w(200).children(|ui| {
                    ui.icon(IconName::Monitor).size(16).text_color(t.fg2);
                    ui.text(&device).text_size(13).text_color(t.fg2).truncate();
                });

                hairline_v(ui, t, Some(20.0));

                let tasks_label = i18n.fmt1("taskCount", "count", &count_str);
                if running_count > 0 {
                    let (_, clicked) = clickable_surface(
                        ui,
                        Style::row()
                            .h(28)
                            .px(10)
                            .gap(6)
                            .items_center()
                            .bg(t.brand50)
                            .border(1, t.brand100)
                            .rounded(8),
                        Some(t.brand100),
                        |ui| {
                            ui.icon(IconName::Zap).size(14).text_color(t.brand);
                            ui.text(&tasks_label)
                                .text_size(13)
                                .font_semibold()
                                .text_color(t.brand);
                            ui.icon(IconName::ChevronRight).size(14).text_color(t.brand);
                        },
                    );
                    if clicked {
                        action = Some(StatusBarAction::OpenLiveTasks);
                    }
                } else {
                    let (_, clicked) = clickable_surface(
                        ui,
                        Style::row().h(28).px(6).gap(6).items_center().rounded(6),
                        Some(t.muted_bg),
                        |ui| {
                            ui.icon(IconName::List).size(15).text_color(t.fg2);
                            ui.text(&tasks_label).text_size(13).text_color(t.fg2);
                        },
                    );
                    if clicked {
                        action = Some(StatusBarAction::OpenLiveTasks);
                    }
                }
            });

        // Right cluster: Usage button + Version / Update badge
        if ui
            .button(i18n.t("usage"))
            .icon(IconName::Table)
            .ghost()
            .clicked()
        {
            action = Some(StatusBarAction::OpenUsage);
        }

        hairline_v(ui, t, Some(18.0));

        let ver = app_version_label(&i18n);
        let ver_display = if has_update_dot {
            format!("{ver} •")
        } else {
            ver
        };
        let (_, ver_resp) = ui
            .container(
                Style::row()
                    .px(8)
                    .py(4)
                    .items_center()
                    .bg(t.subtle)
                    .border(1, t.border)
                    .rounded(6),
            )
            .hover(move |s| s.bg(t.muted_bg))
            .children_with_response(|ui| {
                ui.text(&ver_display)
                    .text_size(12)
                    .text_color(if has_update_dot { t.brand } else { t.fg3 });
            });
        if ver_resp.hovered() {
            ui.set_cursor(CursorIcon::Pointer);
        }
        if ver_resp.clicked() {
            action = Some(StatusBarAction::OpenUpdate);
        }
    });

    action
}
