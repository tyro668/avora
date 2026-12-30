use cpui::Ui;

use crate::i18n::I18n;
use crate::theme::AppTokens;
use crate::ui::kit::modal_frame;
use crate::update::UpdateState;
use crate::version::APP_VERSION;

/// Actions emitted by the online update modal.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum UpdateAction {
    Close,
    Check,
    ToggleAuto,
    DismissLater,
    DismissSkip,
    InstallNow,
    InstallWhenIdle,
}

pub fn render_update_modal(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    open: bool,
    state: &UpdateState,
) -> Option<UpdateAction> {
    if !open {
        return None;
    }

    let mut body_action = None;
    let mut footer_action = None;
    let subtitle = state.message(i18n);

    let closed = modal_frame(
        ui,
        t,
        i18n,
        &i18n.t("updateCheck"),
        Some(&subtitle),
        510.0,
        true,
        !state.handing_off,
        |ui| {
            ui.column().w_fill().gap(12).children(|ui| {
                if let Some(c) = &state.candidate {
                    let size_mib = (c.length as f64) / 1_048_576.0;
                    ui.text(format!(
                        "{APP_VERSION} → {}  ·  {}  ·  {size_mib:.1} MiB",
                        c.version, c.platform
                    ))
                    .text_size(13)
                    .font_medium()
                    .text_color(t.fg);

                    let notes = c.notes(i18n);
                    if !notes.is_empty() {
                        ui.text(notes).text_size(13).text_color(t.fg2);
                    }

                    ui.text(i18n.t("updateConfirm"))
                        .text_size(13)
                        .text_color(t.fg);
                    if c.distribution == "sparkle" {
                        ui.text(i18n.t("updateMac")).text_size(12).text_color(t.fg2);
                    } else if c.distribution == "adhoc" {
                        ui.text(i18n.t("updateAdHoc"))
                            .text_size(12)
                            .text_color(t.fg2);
                    }
                }

                if !state.working {
                    ui.row().gap(8).items_center().children(|ui| {
                        let auto_lbl = if state.automatic {
                            i18n.t("updateAutoOn")
                        } else {
                            i18n.t("updateAutoOff")
                        };
                        if ui.button(auto_lbl).outline().small().clicked() {
                            body_action = Some(UpdateAction::ToggleAuto);
                        }
                        if state.available()
                            && ui.button(i18n.t("updateSkip")).ghost().small().clicked()
                        {
                            body_action = Some(UpdateAction::DismissSkip);
                        }
                    });
                }
            });
        },
        Some(|ui: &mut Ui<'_>| {
            ui.spacer();
            if state.available() {
                if ui.button(i18n.t("updateLater")).outline().clicked() {
                    footer_action = Some(UpdateAction::DismissLater);
                }
                if ui.button(i18n.t("updateWait")).outline().clicked() {
                    footer_action = Some(UpdateAction::InstallWhenIdle);
                }
                if ui.button(i18n.t("updateNow")).primary().clicked() {
                    footer_action = Some(UpdateAction::InstallNow);
                }
            } else if !state.working && ui.button(i18n.t("updateCheck")).outline().clicked() {
                footer_action = Some(UpdateAction::Check);
            }
        }),
    );

    let mut action = body_action.or(footer_action);
    if closed && action.is_none() {
        action = Some(UpdateAction::Close);
    }

    action
}
