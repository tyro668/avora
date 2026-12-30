use cpui::{Color, CursorIcon, Edges, IconName, Sizing, Style, Ui};

use crate::i18n::I18n;
use crate::status_contract::UiTone;
use crate::theme::AppTokens;

/// 1px horizontal divider in the theme border color.
pub fn hairline_h(ui: &mut Ui<'_>, t: AppTokens) {
    ui.container(Style::row().w_fill().h(1).bg(t.border))
        .children(|_| {});
}

/// 1px vertical divider in the theme border color.
pub fn hairline_v(ui: &mut Ui<'_>, t: AppTokens, height: Option<f32>) {
    let mut style = Style::column().w(1).bg(t.border);
    style = match height {
        Some(h) => style.h(h),
        None => style.h_fill(),
    };
    ui.container(style).children(|_| {});
}

/// Solid circular status indicator dot.
pub fn status_dot(ui: &mut Ui<'_>, t: AppTokens, tone: UiTone, size: f32) {
    let color = match tone {
        UiTone::Neutral => t.fg3,
        _ => t.tone_colors(tone).fg,
    };
    ui.container(Style::row().size(size, size).rounded(size / 2.0).bg(color))
        .children(|_| {});
}

/// Rounded pill badge with semantic tint background, border, optional dot/icon.
pub fn status_badge(
    ui: &mut Ui<'_>,
    t: AppTokens,
    text: &str,
    tone: UiTone,
    dot: bool,
    icon: Option<IconName>,
) {
    let c = t.tone_colors(tone);
    ui.container(
        Style::row()
            .h(22)
            .px(8)
            .gap(4)
            .items_center()
            .layout_priority(2.0)
            .bg(c.bg)
            .border(1, c.border)
            .rounded(6),
    )
    .children(|ui| {
        if dot {
            status_dot(ui, t, tone, 6.0);
        }
        if let Some(ic) = icon {
            ui.icon(ic).size(12).text_color(c.fg);
        }
        ui.text(text)
            .text_size(12)
            .font_medium()
            .text_color(c.fg)
            .truncate();
    });
}

/// Colored square provider monogram (`C` / `G` / `A` / `L` / `O`).
pub fn type_mark(ui: &mut Ui<'_>, t: AppTokens, backend_type: Option<&str>, size: f32) {
    let (bg, letter) = match backend_type {
        Some("codex_app_server") => (t.type_codex, "C"),
        Some("grok_build") => (t.type_codex, "G"),
        Some("antigravity_acp") => (t.type_codex, "A"),
        Some("anthropic_compatible") => (t.type_anthropic, "A"),
        Some("ollama_http") => (t.neutral, "L"),
        _ => (t.type_openai, "O"),
    };
    let radius = (size * 0.30).clamp(5.0, 10.0);
    let font_size = (size * 0.55).clamp(11.0, 16.0);
    ui.container(
        Style::row()
            .size(size, size)
            .center()
            .bg(bg)
            .rounded(radius),
    )
    .children(|ui| {
        ui.text(letter)
            .text_size(font_size)
            .font_semibold()
            .text_color(t.type_mark_fg);
    });
}

/// Rounded tinted square icon container (brand tint by default).
pub fn icon_tile(ui: &mut Ui<'_>, t: AppTokens, icon: IconName, size: f32, tone: Option<UiTone>) {
    let (bg, fg) = match tone {
        Some(tn) => {
            let c = t.tone_colors(tn);
            (c.bg, c.fg)
        }
        None => (t.brand50, t.brand),
    };
    ui.container(Style::row().size(size, size).center().bg(bg).rounded(12))
        .children(|ui| {
            ui.icon(icon).size(size / 2.0).text_color(fg);
        });
}

/// Inline alert box matching `AppAlert` in `desktop/lib/ui_kit.dart`.
pub fn app_alert(
    ui: &mut Ui<'_>,
    t: AppTokens,
    tone: UiTone,
    title: Option<&str>,
    message: Option<&str>,
    icon: Option<IconName>,
    compact: bool,
) {
    let c = t.tone_colors(tone);
    let text_color = match tone {
        UiTone::Success | UiTone::Warning | UiTone::Danger => c.text,
        _ => t.fg,
    };
    let ic = icon.unwrap_or(match tone {
        UiTone::Success => IconName::Check,
        UiTone::Brand => IconName::Info,
        _ => IconName::Warning,
    });
    let pad = if compact {
        Edges::xy(12, 8)
    } else {
        Edges::xy(16, 12)
    };
    ui.container(
        Style::row()
            .w_fill()
            .padding(pad)
            .gap(10)
            .items_start()
            .bg(c.bg)
            .border(1, c.border)
            .rounded(8),
    )
    .children(|ui| {
        ui.icon(ic).size(16).text_color(if tone == UiTone::Success {
            c.fg
        } else {
            text_color
        });
        ui.column().w(Sizing::FILL).gap(2).children(|ui| {
            if let Some(ttl) = title {
                ui.text(ttl)
                    .text_size(13)
                    .font_semibold()
                    .text_color(text_color);
            }
            if let Some(msg) = message {
                ui.text(msg).text_size(13).text_color(text_color);
            }
        });
    });
}

/// Card with tinted 38px header strip (icon + title + optional trailing widget) and padded body.
pub fn section_card(
    ui: &mut Ui<'_>,
    t: AppTokens,
    icon: IconName,
    title: &str,
    body_pad: Edges,
    content: impl FnOnce(&mut Ui<'_>),
) {
    ui.container(
        Style::column()
            .w_fill()
            .p(1)
            .bg(t.surface)
            .border(1, t.border)
            .rounded(12),
    )
    .children(|ui| {
        ui.container(
            Style::row()
                .w_fill()
                .h(38)
                .px(16)
                .gap(8)
                .items_center()
                .bg(t.subtle)
                .rounded_t(11),
        )
        .children(|ui| {
            ui.icon(icon).size(14).text_color(t.fg3);
            ui.text(title)
                .text_size(12)
                .font_semibold()
                .text_color(t.fg2);
        });
        hairline_h(ui, t);
        ui.container(Style::column().w_fill().padding(body_pad))
            .children(content);
    });
}

/// Key/value detail row with 148px muted label column and bottom hairline divider.
pub fn detail_row(
    ui: &mut Ui<'_>,
    t: AppTokens,
    label: &str,
    divider: bool,
    value: impl FnOnce(&mut Ui<'_>),
) {
    ui.container(
        Style::row()
            .w_fill()
            .min_h(40)
            .px(16)
            .py(8)
            .gap(12)
            .items_center(),
    )
    .children(|ui| {
        ui.container(Style::row().w(148)).children(|ui| {
            ui.text(label).text_size(12).text_color(t.fg3).truncate();
        });
        ui.container(Style::row().w(Sizing::FILL).items_center())
            .children(value);
    });
    if divider {
        hairline_h(ui, t);
    }
}

/// Compact stat row used inside consent & connection detail cards.
pub fn stat_row(
    ui: &mut Ui<'_>,
    t: AppTokens,
    label: &str,
    value: &str,
    mono: bool,
    divider: bool,
    trailing: Option<(&str, UiTone, Option<IconName>)>,
) {
    ui.container(Style::row().w_fill().min_h(36).py(6).gap(8).items_center())
        .children(|ui| {
            ui.container(Style::row().w(84)).children(|ui| {
                ui.text(label).text_size(12).text_color(t.fg3).truncate();
            });
            ui.container(Style::row().w(Sizing::FILL)).children(|ui| {
                let txt = ui
                    .text(value)
                    .text_size(13)
                    .text_color(t.fg)
                    .tabular_nums(true)
                    .truncate();
                if mono {
                    let _ = txt.mono();
                }
            });
            if let Some((badge_text, tone, icon)) = trailing {
                status_badge(ui, t, badge_text, tone, false, icon);
            }
        });
    if divider {
        hairline_h(ui, t);
    }
}

/// Centered empty-state panel matching `EmptyState` in `desktop/lib/ui_kit.dart`.
pub fn empty_state(
    ui: &mut Ui<'_>,
    t: AppTokens,
    icon: IconName,
    title: &str,
    message: &str,
    action: Option<(&str, IconName)>,
) -> bool {
    let mut clicked = false;
    ui.container(Style::column().fill().center().p(24).gap(12))
        .children(|ui| {
            icon_tile(ui, t, icon, 48.0, None);
            ui.text(title)
                .text_size(16)
                .font_semibold()
                .text_color(t.fg);
            ui.container(Style::row().max_w(380).center())
                .children(|ui| {
                    ui.text(message)
                        .text_size(13)
                        .text_color(t.fg2)
                        .text_align(cpui::Align::Center);
                });
            if let Some((label, ic)) = action
                && ui.button(label).icon(ic).primary().clicked()
            {
                clicked = true;
            }
        });
    clicked
}

/// Labeled form field wrapper with optional hint or danger error caption.
pub fn labeled_field(
    ui: &mut Ui<'_>,
    t: AppTokens,
    label: &str,
    hint: Option<&str>,
    error: Option<&str>,
    control: impl FnOnce(&mut Ui<'_>),
) {
    ui.column().w_fill().gap(6).children(|ui| {
        if !label.is_empty() {
            ui.text(label).text_size(12).font_medium().text_color(t.fg2);
        }
        control(ui);
        if let Some(err) = error {
            ui.text(err).text_size(12).text_color(t.danger);
        } else if let Some(h) = hint {
            ui.text(h).text_size(12).text_color(t.fg3);
        }
    });
}

/// Clickable surface wrapper that switches to pointer cursor on hover.
pub fn clickable_surface<R>(
    ui: &mut Ui<'_>,
    style: Style,
    hover_bg: Option<Color>,
    content: impl FnOnce(&mut Ui<'_>) -> R,
) -> (R, bool) {
    let mut container = ui.container(style);
    if let Some(bg) = hover_bg {
        container = container.hover(move |s| s.bg(bg));
    }
    let (res, resp) = container.children_with_response(content);
    if resp.hovered() {
        ui.set_cursor(CursorIcon::Pointer);
    }
    (res, resp.clicked())
}

/// Full-window centered modal surface matching `desktop/lib/app_dialog.dart`.
/// Returns `true` when the user requested dismissal (close button, scrim click,
/// or Escape key) while `close_enabled` is true.
#[allow(clippy::too_many_arguments)]
pub fn modal_frame(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    title: &str,
    subtitle: Option<&str>,
    max_width: f32,
    scroll_content: bool,
    close_enabled: bool,
    content: impl FnOnce(&mut Ui<'_>),
    footer: Option<impl FnOnce(&mut Ui<'_>)>,
) -> bool {
    let mut closed = false;
    if close_enabled && ui.take_key(cpui::Key::Escape) {
        closed = true;
    }

    let (win_w, win_h) = ui.window_size();
    let width = (win_w - 40.0).clamp(280.0, max_width);
    let max_h = (win_h - 40.0).max(200.0);

    let (_, scrim_resp) = ui
        .container(Style::column().fill().center().bg(t.scrim))
        .children_with_response(|ui| {
            // Catch clicks inside the modal card so they do not bubble to the scrim.
            let _ = ui
                .container(
                    Style::column()
                        .w(width)
                        .max_h(max_h)
                        .p(1)
                        .bg(t.surface)
                        .border(1, t.border)
                        .rounded(12)
                        .overflow_hidden(),
                )
                .shadow_lg()
                .children_with_response(|ui| {
                    // Fixed modal header
                    let py = if subtitle.is_some() { 10 } else { 14 };
                    ui.container(
                        Style::row()
                            .w_fill()
                            .padding(Edges {
                                left: 24.0,
                                right: 12.0,
                                top: py as f32,
                                bottom: py as f32,
                            })
                            .gap(8)
                            .items_center(),
                    )
                    .children(|ui| {
                        ui.column().w(Sizing::FILL).gap(2).children(|ui| {
                            ui.text(title)
                                .text_size(16)
                                .font_semibold()
                                .text_color(t.fg)
                                .truncate();
                            if let Some(sub) = subtitle {
                                ui.text(sub).text_size(12).text_color(t.fg2).truncate();
                            }
                        });
                        let close_tip = i18n.t("close");
                        if ui
                            .button(&close_tip)
                            .icon(IconName::Close)
                            .icon_only()
                            .tooltip(&close_tip)
                            .small()
                            .ghost()
                            .disabled(!close_enabled)
                            .clicked()
                        {
                            closed = true;
                        }
                    });

                    hairline_h(ui, t);

                    // Scrollable or custom-managed body
                    if scroll_content {
                        let body_max_h = (max_h - 140.0).max(140.0);
                        ui.scroll()
                            .w_fill()
                            .max_h(body_max_h)
                            .p(20)
                            .children(content);
                    } else {
                        ui.container(Style::column().w_fill().p(20))
                            .children(content);
                    }

                    // Optional fixed footer bar
                    if let Some(render_footer) = footer {
                        hairline_h(ui, t);
                        ui.container(
                            Style::row()
                                .w_fill()
                                .h(60)
                                .px(24)
                                .gap(8)
                                .items_center()
                                .bg(t.surface),
                        )
                        .children(render_footer);
                    }
                });
        });

    if close_enabled && scrim_resp.clicked() {
        closed = true;
    }

    closed
}
