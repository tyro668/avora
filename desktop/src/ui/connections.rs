use std::collections::{HashMap, HashSet};

use chrono::{DateTime, Utc};
use cpui::{Edges, IconName, Sizing, Style, Ui};
use serde_json::Value;

use crate::backend_catalog::BackendCatalog;
use crate::i18n::I18n;
use crate::status_contract::{
    ConnSummaryKind, ConnectionInfo, DesktopStatus, ModelAccess, UiTone, adapter_types_map,
    allow_summary, conn_error_title, connection_hint, connection_summary, covered_by_wildcard,
    level_tone, model_detail, pairing_hint, policy_entries, scheme_labels, scope_label,
    summary_tone, transport_label,
};
use crate::theme::AppTokens;
use crate::ui::kit::{
    app_alert, clickable_surface, hairline_h, hairline_v, icon_tile, modal_frame, section_card,
    stat_row, status_badge, type_mark,
};

/// State for the remote connections dialog and 4-step pairing wizard.
#[derive(Debug, Default)]
pub struct ConnectionsUiState {
    pub open: bool,
    pub remote_url: String,
    pub adding: bool,
    pub awaiting_code: bool,
    pub pair_id: Option<String>,
    pub pair_user_code: Option<String>,
    pub pair_link_url: Option<String>,
    pub pair_expires_at: Option<DateTime<Utc>>,
    pub consent: Option<Value>,
    pub consent_models: Vec<String>,
    pub consent_access: ModelAccess,
    pub expanded_ids: HashSet<String>,
    pub policy_editor: Option<PolicyEditorModal>,
}

/// Sub-modal for editing one paired connection's model allow list.
#[derive(Debug, Clone)]
pub struct PolicyEditorModal {
    pub connection_id: String,
    pub connection_title: String,
    pub access: ModelAccess,
    pub entry_ids: Vec<String>,
    pub notes: HashMap<String, String>,
    pub labels: HashMap<String, String>,
    pub details: HashMap<String, String>,
    pub types: HashMap<String, String>,
}

impl PolicyEditorModal {
    pub fn for_connection(
        conn: &ConnectionInfo,
        adapters: &[Value],
        catalog: &BackendCatalog,
        i18n: I18n,
    ) -> Self {
        let entries: Vec<_> = policy_entries(adapters, &conn.allow, i18n)
            .into_iter()
            .filter(|e| e.id != "*")
            .collect();
        let entry_ids: Vec<String> = entries.iter().map(|e| e.id.clone()).collect();
        let access = ModelAccess::new(&conn.allow, &entry_ids);
        let types_by_adapter = adapter_types_map(adapters);

        let mut notes = HashMap::new();
        let mut labels = HashMap::new();
        let mut details = HashMap::new();
        let mut types = HashMap::new();
        for e in &entries {
            notes.insert(e.id.clone(), e.note.clone());
            labels.insert(e.id.clone(), e.label.clone());
            if !e.id.ends_with("/*") {
                let aid = e.id.split('/').next().unwrap_or("");
                types.insert(
                    e.id.clone(),
                    types_by_adapter.get(aid).cloned().unwrap_or_default(),
                );
            }
            details.insert(
                e.id.clone(),
                model_detail(&e.id, adapters, &types_by_adapter, catalog, &e.detail, i18n),
            );
        }

        Self {
            connection_id: conn.id.clone(),
            connection_title: conn.title().to_string(),
            access,
            entry_ids,
            notes,
            labels,
            details,
            types,
        }
    }
}

impl ConnectionsUiState {
    /// Current step of the connection modal: 0 address, 1 consent, 2 code, 3 list.
    pub fn step(&self, ds: &DesktopStatus) -> usize {
        if ds.paired() && !self.adding && self.consent.is_none() && !self.awaiting_code {
            3
        } else if self.awaiting_code {
            2
        } else if self.consent.is_some() {
            1
        } else {
            0
        }
    }

    pub fn clear_pairing(&mut self) {
        self.awaiting_code = false;
        self.consent = None;
        self.pair_id = None;
        self.pair_user_code = None;
        self.pair_link_url = None;
        self.pair_expires_at = None;
    }
}

/// User actions emitted by the connections modal.
#[derive(Debug, Clone)]
pub enum ConnectionsAction {
    Close,
    DismissRecovery,
    PrepareConnection,
    ApproveConsent,
    DenyConsent,
    CancelPairing,
    OpenApprovalUrl(String),
    CopyPairingCode(String),
    Refresh,
    StartAdd,
    BackToList,
    ToggleConnection(ConnectionInfo),
    RevokeConnection(ConnectionInfo),
    EditModels(ConnectionInfo),
    SavePolicy {
        connection_id: String,
        connection_title: String,
        allow: Vec<String>,
    },
    ClosePolicy,
}

#[allow(clippy::too_many_arguments)]
pub fn render_connections_modal(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    status: Option<&Value>,
    adapters: &[Value],
    catalog: &BackendCatalog,
    busy: bool,
    recovery_dismissed: bool,
    state: &mut ConnectionsUiState,
) -> Option<ConnectionsAction> {
    if !state.open {
        return None;
    }

    let mut body_action = None;
    let mut footer_action = None;
    let ds = DesktopStatus::parse(status, i18n);
    let step = state.step(&ds);
    let adding = state.adding;
    let max_width = if step == 3 { 720.0 } else { 760.0 };

    let recovery_backup = if !recovery_dismissed {
        status
            .and_then(|s| s.get("adapter_recovery"))
            .and_then(|r| r.get("backup"))
            .and_then(Value::as_str)
            .map(ToString::to_string)
    } else {
        None
    };

    let closed = modal_frame(
        ui,
        t,
        i18n,
        &i18n.t("remoteConnections"),
        None,
        max_width,
        false,
        true,
        |ui| {
            ui.column().w_fill().gap(14).children(|ui| {
                if let Some(backup) = &recovery_backup {
                    let msg = i18n.fmt1("backupMessage", "path", backup);
                    ui.row().w_fill().gap(8).items_center().children(|ui| {
                        ui.column().w(Sizing::FILL).children(|ui| {
                            app_alert(
                                ui,
                                t,
                                UiTone::Brand,
                                Some(&i18n.t("profilesBackedUp")),
                                Some(&msg),
                                Some(IconName::Info),
                                false,
                            );
                        });
                        if ui.button(i18n.t("gotIt")).ghost().small().clicked() {
                            body_action = Some(ConnectionsAction::DismissRecovery);
                        }
                    });
                }

                if step == 3 {
                    if let Some(a) =
                        render_connections_list(ui, t, i18n, &ds, adapters, busy, state)
                    {
                        body_action = Some(a);
                    }
                } else {
                    let (_, win_h) = ui.window_size();
                    let body_max_h = (win_h - 220.0).max(220.0);
                    ui.scroll().w_fill().max_h(body_max_h).children(|ui| {
                        ui.row().w_fill().gap(24).items_start().children(|ui| {
                            render_step_rail(ui, t, i18n, step);
                            ui.column().w(Sizing::FILL).gap(16).children(|ui| {
                                if let Some(a) = render_pairing_step(
                                    ui, t, i18n, step, status, adapters, catalog, busy, state,
                                ) {
                                    body_action = Some(a);
                                }
                            });
                        });
                    });
                }
            });
        },
        Some(|ui: &mut Ui<'_>| {
            if let Some(a) = render_footer(ui, t, i18n, step, status, &ds, busy, adding) {
                footer_action = Some(a);
            }
        }),
    );

    let mut action = body_action.or(footer_action);
    if closed && action.is_none() {
        action = Some(ConnectionsAction::Close);
    }

    // Sub-modal on top: Available Models policy editor
    if let Some(editor) = state.policy_editor.as_mut() {
        let mut save_policy = false;
        let sub_closed = modal_frame(
            ui,
            t,
            i18n,
            &i18n.t("availableModels"),
            Some(&i18n.fmt1("selectForService", "service", &editor.connection_title)),
            480.0,
            true,
            true,
            |ui| {
                render_model_access_editor(
                    ui,
                    t,
                    i18n,
                    &mut editor.access,
                    &editor.entry_ids,
                    &editor.labels,
                    &editor.details,
                    &editor.notes,
                    &editor.types,
                );
            },
            Some(|ui: &mut Ui<'_>| {
                ui.spacer();
                if ui.button(i18n.t("cancel")).outline().clicked() {
                    action = Some(ConnectionsAction::ClosePolicy);
                }
                if ui.button(i18n.t("save")).primary().clicked() {
                    save_policy = true;
                }
            }),
        );
        if save_policy {
            action = Some(ConnectionsAction::SavePolicy {
                connection_id: editor.connection_id.clone(),
                connection_title: editor.connection_title.clone(),
                allow: editor.access.allow(),
            });
        } else if sub_closed {
            action = Some(ConnectionsAction::ClosePolicy);
        }
    }

    action
}

fn render_step_rail(ui: &mut Ui<'_>, t: AppTokens, i18n: I18n, current: usize) {
    let labels = [
        i18n.t("addressStep"),
        i18n.t("identityStep"),
        i18n.t("approvalStep"),
        i18n.t("finishStep"),
    ];
    ui.container(
        Style::column()
            .w(160)
            .p(10)
            .gap(4)
            .bg(t.subtle)
            .border(1, t.border)
            .rounded(12),
    )
    .children(|ui| {
        for (idx, label) in labels.iter().enumerate() {
            let done = idx < current;
            let active = idx == current;
            let row_style = Style::row()
                .w_fill()
                .h(34)
                .px(6)
                .gap(10)
                .items_center()
                .rounded(8);
            let row_style = if active {
                row_style.bg(t.brand50)
            } else {
                row_style
            };
            ui.container(row_style).children(|ui| {
                let circle_bg = if done { t.brand } else { t.surface };
                let circle_border = if done || active { t.brand } else { t.border };
                ui.container(
                    Style::row()
                        .size(22, 22)
                        .center()
                        .bg(circle_bg)
                        .border(1.5, circle_border)
                        .rounded(11),
                )
                .children(|ui| {
                    if done {
                        ui.icon(IconName::Check).size(12).text_color(t.brand_fg);
                    } else {
                        ui.text((idx + 1).to_string())
                            .text_size(12)
                            .font_semibold()
                            .text_color(if active { t.brand } else { t.fg3 });
                    }
                });
                let txt = ui
                    .text(label)
                    .text_size(13)
                    .text_color(if active {
                        t.brand
                    } else if done {
                        t.fg2
                    } else {
                        t.fg3
                    })
                    .truncate();
                if active {
                    let _ = txt.font_semibold();
                }
            });

            if idx + 1 < labels.len() {
                ui.container(Style::row().pl(16).h(14).items_center())
                    .children(|ui| {
                        ui.container(Style::column().w(2).h_fill().bg(if done {
                            t.brand
                        } else {
                            t.border
                        }))
                        .children(|_| {});
                    });
            }
        }
    });
}

fn step_header(ui: &mut Ui<'_>, t: AppTokens, icon: IconName, title: &str, desc: &str) {
    ui.row().w_fill().gap(12).items_center().children(|ui| {
        icon_tile(ui, t, icon, 40.0, None);
        ui.column().w(Sizing::FILL).gap(2).children(|ui| {
            ui.text(title)
                .text_size(16)
                .font_semibold()
                .text_color(t.fg);
            ui.text(desc).text_size(12).text_color(t.fg2);
        });
    });
}

#[allow(clippy::too_many_arguments)]
fn render_pairing_step(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    step: usize,
    status: Option<&Value>,
    adapters: &[Value],
    catalog: &BackendCatalog,
    busy: bool,
    state: &mut ConnectionsUiState,
) -> Option<ConnectionsAction> {
    let mut action = None;
    match step {
        1 => {
            // Identity verification + allowed model selection
            let consent = state.consent.clone().unwrap_or(Value::Null);
            let saas = consent.get("saas").and_then(Value::as_object);
            let saas_name = saas
                .and_then(|s| s.get("name"))
                .and_then(Value::as_str)
                .unwrap_or("")
                .trim()
                .to_string();
            let verified = consent.get("verified").and_then(Value::as_bool) == Some(true);
            let title = if saas_name.is_empty() {
                i18n.t("authorizeService")
            } else {
                i18n.fmt1("allowService", "app", &saas_name)
            };
            step_header(
                ui,
                t,
                IconName::ShieldCheck,
                &title,
                &i18n.t("verifyService"),
            );
            render_consent_card(ui, t, i18n, &consent, verified);

            ui.row().gap(6).items_center().children(|ui| {
                ui.icon(IconName::Cpu).size(14).text_color(t.fg3);
                ui.text(i18n.t("allowedModels"))
                    .text_size(12)
                    .font_semibold()
                    .text_color(t.fg2);
            });

            let labels = scheme_labels(adapters);
            let types_by_adapter = adapter_types_map(adapters);
            let mut types = HashMap::new();
            let mut details = HashMap::new();
            for m in &state.consent_models {
                let aid = m.split('/').next().unwrap_or("");
                let atype = types_by_adapter.get(aid).cloned().unwrap_or_default();
                details.insert(m.clone(), catalog.for_type(Some(&atype), i18n).label);
                types.insert(m.clone(), atype);
            }
            let notes = HashMap::new();
            render_model_access_editor(
                ui,
                t,
                i18n,
                &mut state.consent_access,
                &state.consent_models,
                &labels,
                &details,
                &notes,
                &types,
            );
        }
        2 => {
            // One-time pairing code + countdown + open browser button
            step_header(
                ui,
                t,
                IconName::Key,
                &i18n.t("enterPairingCode"),
                &i18n.t("pairCodeHelp"),
            );
            let code = state.pair_user_code.clone().unwrap_or_default();
            let left_secs = state
                .pair_expires_at
                .map(|exp| (exp - Utc::now()).num_seconds())
                .unwrap_or(600);
            let expired = left_secs <= 0;
            let mm = (left_secs.max(0) / 60).min(99);
            let ss = left_secs.max(0) % 60;
            let time_str = format!("{mm:02}:{ss:02}");

            ui.container(
                Style::column()
                    .w_fill()
                    .padding(Edges::xy(24, 20))
                    .gap(14)
                    .items_center()
                    .bg(t.brand50)
                    .border(1, t.brand100)
                    .rounded(12),
            )
            .children(|ui| {
                ui.text(i18n.t("oneTimeCode"))
                    .text_size(12)
                    .font_semibold()
                    .text_color(t.brand);
                ui.row().gap(10).items_center().children(|ui| {
                    ui.container(
                        Style::row()
                            .px(20)
                            .py(10)
                            .bg(t.surface)
                            .border(1, t.brand100)
                            .rounded(8),
                    )
                    .children(|ui| {
                        ui.text(&code)
                            .text_size(28)
                            .mono()
                            .font_bold()
                            .letter_spacing(5)
                            .text_color(t.fg)
                            .selectable();
                    });
                    let copy_tip = i18n.t("copyPairingCode");
                    if ui
                        .button(&copy_tip)
                        .icon(IconName::Copy)
                        .icon_only()
                        .tooltip(&copy_tip)
                        .outline()
                        .clicked()
                    {
                        ui.copy_text(&code);
                        action = Some(ConnectionsAction::CopyPairingCode(code.clone()));
                    }
                });

                if expired {
                    status_badge(ui, t, &i18n.t("codeExpired"), UiTone::Danger, false, None);
                } else {
                    ui.container(
                        Style::row()
                            .px(12)
                            .py(6)
                            .gap(8)
                            .items_center()
                            .bg(t.surface)
                            .border(1, t.border)
                            .rounded(6),
                    )
                    .children(|ui| {
                        ui.spinner().size(13);
                        ui.text(i18n.fmt1("expiresIn", "time", time_str))
                            .text_size(12)
                            .tabular_nums(true)
                            .text_color(t.fg2);
                    });
                }
            });

            if let Some(link) = state.pair_link_url.as_deref().filter(|s| !s.is_empty()) {
                ui.row().w_fill().justify_center().children(|ui| {
                    if ui
                        .button(i18n.t("openApprovalPage"))
                        .icon(IconName::ExternalLink)
                        .primary()
                        .clicked()
                    {
                        action = Some(ConnectionsAction::OpenApprovalUrl(link.to_string()));
                    }
                });
            }
        }
        _ => {
            // Step 0: enter pairing link or remote service address
            step_header(
                ui,
                t,
                IconName::Link,
                &i18n.t("connectService"),
                &i18n.t("firstPair"),
            );
            let pair_err = status
                .and_then(|s| s.get("pairing_error"))
                .and_then(Value::as_str)
                .unwrap_or("");
            section_card(
                ui,
                t,
                IconName::Globe,
                &i18n.t("serviceAddress"),
                Edges::all(16),
                |ui| {
                    ui.column().w_fill().gap(10).children(|ui| {
                        let resp = ui
                            .text_input(&mut state.remote_url)
                            .placeholder(i18n.t("pasteServiceLink"))
                            .clearable()
                            .w_fill()
                            .response();
                        if resp.submitted() && !busy {
                            action = Some(ConnectionsAction::PrepareConnection);
                        }
                        if !pair_err.is_empty() {
                            let hint = pairing_hint(pair_err, i18n);
                            app_alert(ui, t, UiTone::Danger, None, Some(&hint), None, true);
                        } else {
                            ui.row().gap(6).items_start().children(|ui| {
                                ui.icon(IconName::ShieldCheck).size(14).text_color(t.fg3);
                                ui.text(i18n.t("trustedLink"))
                                    .text_size(12)
                                    .text_color(t.fg3);
                            });
                        }
                    });
                },
            );
        }
    }
    action
}

fn render_consent_card(ui: &mut Ui<'_>, t: AppTokens, i18n: I18n, consent: &Value, verified: bool) {
    let saas = consent.get("saas").and_then(Value::as_object);
    let name = saas
        .and_then(|s| s.get("name"))
        .and_then(Value::as_str)
        .unwrap_or("")
        .trim();
    let gateway = consent.get("gateway").and_then(Value::as_str).unwrap_or("");
    let tenant = consent.get("tenant").and_then(Value::as_str).unwrap_or("");
    let homepage = saas
        .and_then(|s| s.get("homepage_uri"))
        .and_then(Value::as_str)
        .unwrap_or("");
    let policy = saas
        .and_then(|s| s.get("policy_uri"))
        .and_then(Value::as_str)
        .unwrap_or("");
    let key_id = consent
        .get("gateway_key_id")
        .and_then(Value::as_str)
        .unwrap_or("");
    let scopes: String = consent
        .get("requested_scopes")
        .and_then(Value::as_array)
        .map(|arr| {
            arr.iter()
                .filter_map(Value::as_str)
                .map(|s| scope_label(s, i18n))
                .collect::<Vec<_>>()
                .join(&i18n.t("listSeparator"))
        })
        .unwrap_or_default();

    let host_of = |raw: &str| {
        url::Url::parse(raw)
            .ok()
            .and_then(|u| u.host_str().map(ToString::to_string))
            .unwrap_or_default()
    };
    let site = {
        let h = host_of(homepage);
        if !h.is_empty() { h } else { host_of(gateway) }
    };
    let initial = name
        .chars()
        .next()
        .map(|c| c.to_uppercase().to_string())
        .unwrap_or_else(|| "?".to_string());

    let mut rows: Vec<(String, String, bool)> = vec![
        (i18n.t("serviceAddress"), gateway.to_string(), true),
        (i18n.t("appIdentity"), tenant.to_string(), true),
    ];
    if !homepage.is_empty() && homepage != gateway {
        rows.push((i18n.t("website"), homepage.to_string(), true));
    }
    if !policy.is_empty() {
        rows.push((i18n.t("privacyPolicy"), policy.to_string(), true));
    }
    if !scopes.is_empty() {
        rows.push((i18n.t("requestedScopes"), scopes, false));
    }
    rows.push((i18n.t("keyId"), key_id.to_string(), true));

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
                .padding(Edges::xy(16, 14))
                .gap(12)
                .items_center()
                .bg(t.subtle)
                .rounded_t(11),
        )
        .children(|ui| {
            ui.container(Style::row().size(38, 38).center().bg(t.brand).rounded(8))
                .children(|ui| {
                    ui.text(&initial)
                        .text_size(14)
                        .font_semibold()
                        .text_color(t.brand_fg);
                });
            ui.column().w(Sizing::FILL).gap(2).children(|ui| {
                ui.text(if name.is_empty() {
                    i18n.t("unnamedService")
                } else {
                    name.to_string()
                })
                .text_size(14)
                .font_semibold()
                .text_color(t.fg)
                .truncate();
                if !site.is_empty() {
                    ui.text(&site)
                        .text_size(12)
                        .mono()
                        .text_color(t.fg2)
                        .truncate();
                }
            });
            if verified {
                status_badge(
                    ui,
                    t,
                    &i18n.t("signatureVerified"),
                    UiTone::Success,
                    false,
                    Some(IconName::Check),
                );
            } else {
                status_badge(
                    ui,
                    t,
                    &i18n.t("unverifiedIdentity"),
                    UiTone::Warning,
                    false,
                    None,
                );
            }
        });
        hairline_h(ui, t);
        ui.container(Style::column().w_fill().px(16).py(4))
            .children(|ui| {
                for (idx, (k, v, mono)) in rows.iter().enumerate() {
                    stat_row(ui, t, k, v, *mono, idx + 1 < rows.len(), None);
                }
            });
    });
}

#[allow(clippy::too_many_arguments)]
fn render_model_access_editor(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    access: &mut ModelAccess,
    models: &[String],
    labels: &HashMap<String, String>,
    details: &HashMap<String, String>,
    notes: &HashMap<String, String>,
    types: &HashMap<String, String>,
) {
    ui.column().w_fill().gap(12).children(|ui| {
        // "Allow all models" switch card
        ui.container(
            Style::row()
                .w_fill()
                .padding(Edges::xy(14, 12))
                .gap(12)
                .items_center()
                .bg(if access.all { t.brand50 } else { t.subtle })
                .border(1, if access.all { t.brand100 } else { t.border })
                .rounded(12),
        )
        .children(|ui| {
            ui.container(
                Style::row()
                    .size(32, 32)
                    .center()
                    .bg(if access.all { t.brand } else { t.brand50 })
                    .rounded(8),
            )
            .children(|ui| {
                ui.icon(IconName::Layers)
                    .size(16)
                    .text_color(if access.all { t.brand_fg } else { t.brand });
            });
            ui.text(i18n.t("allowAllModels"))
                .text_size(14)
                .font_semibold()
                .text_color(t.fg);
            if access.all {
                ui.container(Style::row().px(6).py(2).bg(t.brand100).rounded(6))
                    .children(|ui| {
                        ui.text("*")
                            .text_size(12)
                            .mono()
                            .font_semibold()
                            .text_color(t.brand);
                    });
            }
            ui.spacer();
            ui.switch(&mut access.all, "");
        });

        // Flat model checklist
        if models.is_empty() {
            ui.container(
                Style::column()
                    .w_fill()
                    .p(16)
                    .bg(t.subtle)
                    .border(1, t.border)
                    .rounded(12),
            )
            .children(|ui| {
                ui.text(i18n.t("noEnabledProfiles"))
                    .text_size(13)
                    .text_color(t.fg2);
            });
            return;
        }

        let is_on = |m: &str, access: &ModelAccess| {
            access.all || covered_by_wildcard(m, &access.selected) || access.selected.contains(m)
        };
        let selected_count = models.iter().filter(|m| is_on(m, access)).count();
        let all_selected = selected_count == models.len();

        ui.container(
            Style::column()
                .w_fill()
                .p(1)
                .bg(t.surface)
                .border(1, t.border)
                .rounded(12),
        )
        .children(|ui| {
            // Checklist header
            ui.container(
                Style::row()
                    .w_fill()
                    .h(38)
                    .padding(Edges {
                        left: 14.0,
                        right: 8.0,
                        top: 0.0,
                        bottom: 0.0,
                    })
                    .gap(8)
                    .items_center()
                    .bg(t.subtle)
                    .rounded_t(11),
            )
            .children(|ui| {
                ui.text(i18n.fmt2(
                    "selectedCount",
                    "count",
                    selected_count,
                    "total",
                    models.len(),
                ))
                .text_size(12)
                .font_medium()
                .tabular_nums(true)
                .text_color(t.fg2);
                if access.all {
                    status_badge(
                        ui,
                        t,
                        &i18n.t("locked"),
                        UiTone::Brand,
                        false,
                        Some(IconName::Lock),
                    );
                }
                ui.spacer();
                if ui
                    .button(i18n.t("selectAll"))
                    .ghost()
                    .small()
                    .disabled(all_selected || access.all)
                    .clicked()
                {
                    for m in models {
                        if !m.ends_with("/*") {
                            access.selected.insert(m.clone());
                        }
                    }
                }
                if ui
                    .button(i18n.t("clear"))
                    .ghost()
                    .small()
                    .disabled(selected_count == 0 || access.all)
                    .clicked()
                {
                    access.selected.clear();
                }
            });
            hairline_h(ui, t);

            let mut list_style = Style::column().w_fill();
            if access.all {
                list_style = list_style.opacity(0.5);
            }
            ui.container(list_style).children(|ui| {
                for (idx, m) in models.iter().enumerate() {
                    let locked = access.all || covered_by_wildcard(m, &access.selected);
                    let mut checked = locked || access.selected.contains(m);
                    let wildcard = m == "*" || m.ends_with("/*");
                    let note = if access.all {
                        String::new()
                    } else if locked {
                        i18n.t("wildcardGranted")
                    } else {
                        notes.get(m).cloned().unwrap_or_default()
                    };
                    let label = labels
                        .get(m)
                        .filter(|s| !s.is_empty())
                        .cloned()
                        .unwrap_or_else(|| m.clone());
                    let mut detail = details.get(m).cloned().unwrap_or_default();
                    if detail == label {
                        detail.clear();
                    }
                    let badge = if wildcard {
                        String::new()
                    } else {
                        note.clone()
                    };
                    if wildcard && !note.is_empty() {
                        detail = note;
                    }
                    let atype = types.get(m).map(String::as_str).unwrap_or("");

                    ui.key(m, |ui| {
                        let (_, clicked) = clickable_surface(
                            ui,
                            Style::row()
                                .w_fill()
                                .min_h(46)
                                .padding(Edges::xy(14, 9))
                                .gap(10)
                                .items_center()
                                .bg(t.surface),
                            if locked { None } else { Some(t.subtle) },
                            |ui| {
                                let cb = ui.checkbox(&mut checked, "").disabled(locked).changed();
                                if cb && !locked {
                                    if checked {
                                        access.selected.insert(m.clone());
                                    } else {
                                        access.selected.remove(m);
                                    }
                                }
                                if !atype.is_empty() {
                                    type_mark(ui, t, Some(atype), 20.0);
                                }
                                ui.column().w(Sizing::FILL).gap(1).children(|ui| {
                                    ui.text(&label)
                                        .text_size(13)
                                        .font_semibold()
                                        .text_color(t.fg)
                                        .truncate();
                                    if !detail.is_empty() {
                                        ui.text(&detail).text_size(12).text_color(t.fg2).truncate();
                                    }
                                });
                                if !badge.is_empty() {
                                    status_badge(ui, t, &badge, UiTone::Neutral, false, None);
                                }
                            },
                        );
                        if clicked && !locked {
                            if access.selected.contains(m) {
                                access.selected.remove(m);
                            } else {
                                access.selected.insert(m.clone());
                            }
                        }
                        if idx + 1 < models.len() {
                            hairline_h(ui, t);
                        }
                    });
                }
            });
        });
    });
}

fn render_connections_list(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    ds: &DesktopStatus,
    adapters: &[Value],
    busy: bool,
    state: &mut ConnectionsUiState,
) -> Option<ConnectionsAction> {
    let mut action = None;
    let sum = connection_summary(ds, i18n);
    let errors = if ds.stale {
        0
    } else {
        ds.connections.iter().filter(|c| c.failed()).count()
    };
    let tone = summary_tone(sum.kind);
    let badge_text = if errors > 0 {
        i18n.fmt2("connectionErrors", "title", &sum.title, "count", errors)
    } else {
        sum.title.clone()
    };
    let badge_icon = match sum.kind {
        ConnSummaryKind::Online => IconName::Success,
        ConnSummaryKind::Partial | ConnSummaryKind::Error => IconName::Warning,
        ConnSummaryKind::Connecting => IconName::Loader,
        ConnSummaryKind::Revoked => IconName::Ban,
        _ => IconName::Unlink,
    };

    ui.row().w_fill().gap(8).items_center().children(|ui| {
        status_badge(ui, t, &badge_text, tone, false, Some(badge_icon));
        if ds.total() > 0 {
            ui.text(i18n.fmt1("serviceCount", "count", ds.total()))
                .text_size(12)
                .tabular_nums(true)
                .text_color(t.fg3);
        }
        ui.spacer();
        let refresh_tip = i18n.t("refresh");
        if ui
            .button(&refresh_tip)
            .icon(IconName::Refresh)
            .icon_only()
            .tooltip(&refresh_tip)
            .outline()
            .disabled(busy)
            .clicked()
        {
            action = Some(ConnectionsAction::Refresh);
        }
        if ui
            .button(i18n.t("addConnection"))
            .icon(IconName::Plus)
            .primary()
            .disabled(busy)
            .clicked()
        {
            action = Some(ConnectionsAction::StartAdd);
        }
    });

    let (_, win_h) = ui.window_size();
    let list_max_h = (win_h - 270.0).max(180.0);
    ui.scroll()
        .w_fill()
        .max_h(list_max_h)
        .gap(10)
        .children(|ui| {
            for conn in &ds.connections {
                ui.key(&conn.id, |ui| {
                    if let Some(a) =
                        render_connection_tile(ui, t, i18n, conn, adapters, busy, state)
                    {
                        action = Some(a);
                    }
                });
            }
        });

    action
}

fn render_connection_tile(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    c: &ConnectionInfo,
    adapters: &[Value],
    busy: bool,
    state: &mut ConnectionsUiState,
) -> Option<ConnectionsAction> {
    let mut action = None;
    let expanded = state.expanded_ids.contains(&c.id);
    let tone = level_tone(c.level());
    let tc = t.tone_colors(tone);
    let allow_text = allow_summary(&c.allow, adapters, i18n);
    let has_error = c.failed() || (!c.last_error.is_empty() && !c.connected);
    let state_icon = if c.failed() {
        IconName::Warning
    } else if c.connected {
        IconName::Globe
    } else if c.paused {
        IconName::Pause
    } else {
        IconName::Loader
    };

    ui.container(
        Style::column()
            .w_fill()
            .p(1)
            .bg(t.surface)
            .border(
                1,
                if expanded {
                    t.checkbox_border
                } else {
                    t.border
                },
            )
            .rounded(12),
    )
    .children(|ui| {
        ui.container(
            Style::row()
                .w_fill()
                .padding(Edges {
                    left: 16.0,
                    right: 12.0,
                    top: 14.0,
                    bottom: 14.0,
                })
                .gap(10)
                .items_center(),
        )
        .children(|ui| {
            ui.container(
                Style::row()
                    .size(36, 36)
                    .center()
                    .bg(tc.bg)
                    .border(1, tc.border)
                    .rounded(8),
            )
            .children(|ui| {
                ui.icon(state_icon).size(16).text_color(tc.fg);
            });

            let (_, title_clicked) =
                clickable_surface(ui, Style::column().w(Sizing::FILL).gap(4), None, |ui| {
                    ui.row().gap(8).items_center().children(|ui| {
                        ui.text(c.title())
                            .text_size(14)
                            .font_semibold()
                            .text_color(t.fg)
                            .truncate();
                        status_badge(ui, t, &c.state_label(i18n), tone, true, None);
                    });
                    ui.row().gap(6).items_center().children(|ui| {
                        ui.icon(IconName::Layers).size(12).text_color(t.fg3);
                        ui.text(i18n.fmt1("modelsSummary", "models", &allow_text))
                            .text_size(12)
                            .text_color(t.fg2)
                            .truncate();
                        ui.text("·").text_size(12).text_color(t.fg3);
                        ui.text(i18n.fmt2(
                            "tasksSummary",
                            "running",
                            c.running_tasks,
                            "limit",
                            c.max_concurrency,
                        ))
                        .text_size(12)
                        .tabular_nums(true)
                        .text_color(t.fg2);
                    });
                });
            if title_clicked {
                if expanded {
                    state.expanded_ids.remove(&c.id);
                } else {
                    state.expanded_ids.insert(c.id.clone());
                }
            }

            if ui
                .button(i18n.t("model"))
                .icon(IconName::Filter)
                .outline()
                .small()
                .disabled(busy)
                .clicked()
            {
                action = Some(ConnectionsAction::EditModels(c.clone()));
            }
            if !c.failed() {
                if ui
                    .button(if c.paused {
                        i18n.t("connect")
                    } else {
                        i18n.t("disconnect")
                    })
                    .outline()
                    .small()
                    .disabled(busy)
                    .clicked()
                {
                    action = Some(ConnectionsAction::ToggleConnection(c.clone()));
                }
            } else if ui
                .button(i18n.t("revoke"))
                .icon(IconName::Trash)
                .danger()
                .small()
                .disabled(busy)
                .clicked()
            {
                action = Some(ConnectionsAction::RevokeConnection(c.clone()));
            }

            let expand_tip = if expanded {
                i18n.t("collapse")
            } else {
                i18n.t("details")
            };
            if ui
                .button(&expand_tip)
                .icon(if expanded {
                    IconName::ChevronUp
                } else {
                    IconName::ChevronDown
                })
                .icon_only()
                .tooltip(&expand_tip)
                .ghost()
                .small()
                .clicked()
            {
                if expanded {
                    state.expanded_ids.remove(&c.id);
                } else {
                    state.expanded_ids.insert(c.id.clone());
                }
            }
        });

        if has_error {
            ui.container(Style::column().w_fill().padding(Edges {
                left: 16.0,
                right: 16.0,
                top: 0.0,
                bottom: 14.0,
            }))
            .children(|ui| {
                let title = conn_error_title(c, i18n);
                let hint = connection_hint(c, i18n);
                app_alert(ui, t, UiTone::Danger, Some(&title), Some(&hint), None, true);
            });
        }

        if expanded {
            hairline_h(ui, t);
            ui.container(Style::column().w_fill().bg(t.subtle).rounded_b(11))
                .children(|ui| {
                    ui.container(Style::column().w_fill().px(16).py(4))
                        .children(|ui| {
                            stat_row(
                                ui,
                                t,
                                &i18n.t("serviceAddress"),
                                &c.issuer,
                                true,
                                true,
                                None,
                            );
                            stat_row(ui, t, &i18n.t("appIdentity"), &c.tenant, true, true, None);
                            if !c.display_url.is_empty() {
                                stat_row(
                                    ui,
                                    t,
                                    &i18n.t("appAddress"),
                                    &c.display_url,
                                    true,
                                    true,
                                    None,
                                );
                            }
                            let e2ee_text = i18n.t("endToEnd");
                            let e2ee_badge = if c.e2ee {
                                Some((
                                    e2ee_text.as_str(),
                                    UiTone::Success,
                                    Some(IconName::ShieldCheck),
                                ))
                            } else {
                                None
                            };
                            stat_row(
                                ui,
                                t,
                                &i18n.t("transport"),
                                &transport_label(&c.transport, i18n),
                                false,
                                true,
                                e2ee_badge,
                            );
                            stat_row(ui, t, &i18n.t("model"), &allow_text, false, true, None);
                            stat_row(
                                ui,
                                t,
                                &i18n.t("tasks"),
                                &i18n.fmt2(
                                    "runningLimit",
                                    "running",
                                    c.running_tasks,
                                    "limit",
                                    c.max_concurrency,
                                ),
                                false,
                                false,
                                None,
                            );
                        });

                    if !c.failed() {
                        hairline_h(ui, t);
                        ui.container(
                            Style::row()
                                .w_fill()
                                .padding(Edges::xy(16, 10))
                                .gap(8)
                                .items_center(),
                        )
                        .children(|ui| {
                            ui.icon(IconName::Info).size(14).text_color(t.fg3);
                            ui.text(i18n.t("revokeHelp"))
                                .text_size(12)
                                .text_color(t.fg3)
                                .truncate();
                            ui.spacer();
                            if ui
                                .button(i18n.t("revoke"))
                                .icon(IconName::Trash)
                                .danger()
                                .small()
                                .disabled(busy)
                                .clicked()
                            {
                                action = Some(ConnectionsAction::RevokeConnection(c.clone()));
                            }
                        });
                    }
                });
        }
    });

    action
}

#[allow(clippy::too_many_arguments)]
fn render_footer(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    step: usize,
    status: Option<&Value>,
    ds: &DesktopStatus,
    busy: bool,
    adding: bool,
) -> Option<ConnectionsAction> {
    let mut action = None;
    match step {
        1 => {
            ui.spacer();
            if ui.button(i18n.t("deny")).outline().disabled(busy).clicked() {
                action = Some(ConnectionsAction::DenyConsent);
            }
            if ui
                .button(if busy {
                    i18n.t("processing")
                } else {
                    i18n.t("allow")
                })
                .primary()
                .disabled(busy)
                .clicked()
            {
                action = Some(ConnectionsAction::ApproveConsent);
            }
        }
        2 => {
            if ui
                .button(i18n.t("back"))
                .icon(IconName::ChevronLeft)
                .ghost()
                .disabled(busy)
                .clicked()
            {
                action = Some(ConnectionsAction::CancelPairing);
            }
            ui.spacer();
            if ui
                .button(i18n.t("cancelPairing"))
                .outline()
                .disabled(busy)
                .clicked()
            {
                action = Some(ConnectionsAction::CancelPairing);
            }
        }
        3 => {
            let device = status
                .and_then(|s| s.get("device_name").or_else(|| s.get("device_id")))
                .and_then(Value::as_str)
                .unwrap_or("");
            let tasks = if ds.stale {
                "—".to_string()
            } else {
                ds.running_tasks.to_string()
            };
            ui.row().gap(10).items_center().children(|ui| {
                ui.icon(IconName::Monitor).size(15).text_color(t.fg3);
                ui.text(device).text_size(13).text_color(t.fg2).truncate();
                hairline_v(ui, t, Some(16.0));
                ui.icon(IconName::List).size(15).text_color(t.fg3);
                ui.text(i18n.fmt1("taskCount", "count", tasks))
                    .text_size(13)
                    .tabular_nums(true)
                    .text_color(t.fg2);
            });
            ui.spacer();
        }
        _ => {
            if adding
                && ui
                    .button(i18n.t("backToConnections"))
                    .icon(IconName::ChevronLeft)
                    .ghost()
                    .disabled(busy)
                    .clicked()
            {
                action = Some(ConnectionsAction::BackToList);
            }
            ui.spacer();
            if ui
                .button(i18n.t("connect"))
                .icon(IconName::Link)
                .primary()
                .disabled(busy)
                .clicked()
            {
                action = Some(ConnectionsAction::PrepareConnection);
            }
        }
    }
    action
}
