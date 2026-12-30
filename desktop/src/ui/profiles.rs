use std::collections::{BTreeSet, HashMap};

use chrono::{DateTime, Local};
use cpui::{Align, Bitmap, CursorIcon, Edges, IconName, Sizing, Style, Ui};
use serde_json::{Map, Value, json};

use crate::backend_catalog::{BackendCatalog, BackendProfile, limit_state_label};
use crate::i18n::I18n;
use crate::model_capabilities::{
    EffortOption, ModelCapabilities, normalize_effort, reasoning_label,
};
use crate::status_contract::{
    UiTone, default_scheme_name, fmt_tokens, scheme_health, scheme_name_error,
};
use crate::theme::AppTokens;
use crate::ui::kit::{
    app_alert, clickable_surface, detail_row, empty_state, hairline_h, hairline_v, labeled_field,
    section_card, status_badge, status_dot, type_mark,
};

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum TestPhase {
    Testing,
    Completed,
    Failed,
}

/// Session-local result of the most recent connection test for a profile.
#[derive(Debug, Clone)]
pub struct SchemeTest {
    pub ok: bool,
    pub ms: u64,
    pub at: DateTime<Local>,
    pub message: String,
    pub models: Vec<String>,
    pub limits: Map<String, Value>,
}

/// Editor form state for adding or modifying a model profile.
#[derive(Debug, Clone)]
pub struct ProfileEditorState {
    pub selected_id: Option<String>,
    pub creating: bool,
    pub editor_open: bool,
    pub provider: String,
    pub name: String,
    pub model: String,
    pub base_url: String,
    pub api_key: String,
    pub cli_path: String,
    pub context_window: String,
    pub max_tokens: String,
    pub reasoning: String,
    pub reasoning_model: String,
    pub is_default: bool,
    pub skip_model_probe: bool,
    pub name_assigned: bool,
    pub dirty: bool,
    pub working: bool,
    pub codex_connected: bool,
    pub checking_codex: bool,
    pub login_pending: bool,
    pub login_url: Option<String>,
    pub test_phase: Option<TestPhase>,
    pub error: Option<String>,
    pub codex_models: Vec<String>,
    pub provider_models: Vec<String>,
    pub model_catalog: Vec<ModelCapabilities>,
    pub catalog_source: Option<(Option<String>, String, String)>,
    pub catalog_request: u64,
    pub fetching_models: bool,
    pub original_models: Vec<String>,
    pub original_model: String,
    pub editor_test: Option<SchemeTest>,
    pub advanced_open: bool,
}

impl Default for ProfileEditorState {
    fn default() -> Self {
        Self {
            selected_id: None,
            creating: false,
            editor_open: false,
            provider: "codex".to_string(),
            name: String::new(),
            model: String::new(),
            base_url: String::new(),
            api_key: String::new(),
            cli_path: "codex".to_string(),
            context_window: String::new(),
            max_tokens: String::new(),
            reasoning: String::new(),
            reasoning_model: String::new(),
            is_default: false,
            skip_model_probe: false,
            name_assigned: true,
            dirty: false,
            working: false,
            codex_connected: false,
            checking_codex: false,
            login_pending: false,
            login_url: None,
            test_phase: None,
            error: None,
            codex_models: Vec::new(),
            provider_models: Vec::new(),
            model_catalog: Vec::new(),
            catalog_source: None,
            catalog_request: 0,
            fetching_models: false,
            original_models: Vec::new(),
            original_model: String::new(),
            editor_test: None,
            advanced_open: false,
        }
    }
}

impl ProfileEditorState {
    pub fn backend(&self, catalog: &BackendCatalog, i18n: I18n) -> BackendProfile {
        catalog.for_provider(&self.provider, i18n)
    }

    pub fn executable(&self, backend: &BackendProfile) -> String {
        let trimmed = self.cli_path.trim();
        if trimmed.is_empty() {
            backend.executable.clone().unwrap_or_default()
        } else {
            trimmed.to_string()
        }
    }

    pub fn discovery_source(&self, backend: &BackendProfile) -> (Option<String>, String, String) {
        (
            self.selected_id.clone(),
            self.provider.clone(),
            self.executable(backend),
        )
    }

    pub fn has_reusable_key(&self, selected: Option<&Value>, backend: &BackendProfile) -> bool {
        let Some(sel) = selected else {
            return false;
        };
        sel.get("has_api_key").and_then(Value::as_bool) == Some(true)
            && sel.get("type").and_then(Value::as_str) == Some(backend.backend_type.as_str())
            && sel.get("base_url").and_then(Value::as_str).unwrap_or("") == self.base_url.trim()
    }

    pub fn current_model_capabilities(
        &self,
        backend: &BackendProfile,
    ) -> Option<&ModelCapabilities> {
        if self.catalog_source.as_ref() != Some(&self.discovery_source(backend)) {
            return None;
        }
        let target = self.model.trim();
        self.model_catalog.iter().find(|m| m.id == target)
    }

    pub fn effort_options(&self, backend: &BackendProfile) -> Vec<EffortOption> {
        let mut opts = vec![EffortOption::new("", "")];
        if !backend.is_cli() {
            for e in &backend.efforts {
                opts.push(EffortOption::new(e, ""));
            }
        } else if let Some(caps) = self.current_model_capabilities(backend)
            && caps.known
        {
            opts.extend(caps.efforts.iter().cloned());
        }
        opts
    }

    pub fn effort_issue(&self, backend: &BackendProfile, i18n: I18n) -> Option<String> {
        if !backend.is_cli() || self.reasoning.is_empty() {
            return None;
        }
        if let Some(info) = self.current_model_capabilities(backend)
            && info.known
            && info.option(&self.reasoning).is_none()
        {
            return Some(i18n.t("unsupportedEffort"));
        }
        None
    }

    pub fn sync_model_effort(&mut self, backend: &BackendProfile) {
        let trimmed = self.model.trim().to_string();
        if self.reasoning_model == trimmed {
            return;
        }
        self.reasoning_model = trimmed;
        if backend.is_cli() && !self.reasoning.is_empty() {
            let next = if let Some(info) = self.current_model_capabilities(backend) {
                if info.has_variants() {
                    info.default_effort.clone()
                } else if info.option(&self.reasoning).is_some() {
                    self.reasoning.clone()
                } else {
                    String::new()
                }
            } else {
                String::new()
            };
            self.reasoning = next;
        }
    }

    pub fn fill_name_from_model(&mut self, adapters: &[Value], backend: &BackendProfile) {
        self.sync_model_effort(backend);
        if !self.creating || self.name_assigned || !self.editor_open {
            return;
        }
        let chosen = self.model.trim();
        if chosen.is_empty() || !self.name.trim().is_empty() {
            return;
        }
        let taken: Vec<String> = adapters
            .iter()
            .filter(|a| a.get("id").and_then(Value::as_str) != self.selected_id.as_deref())
            .map(|a| {
                a.get("name")
                    .and_then(Value::as_str)
                    .unwrap_or("")
                    .to_string()
            })
            .collect();
        self.name_assigned = true;
        self.name = default_scheme_name(chosen, &taken);
    }

    pub fn select_effort(&mut self, value: &str, adapters: &[Value], backend: &BackendProfile) {
        self.reasoning = value.to_string();
        let variant = self
            .current_model_capabilities(backend)
            .and_then(|c| c.option(value))
            .map(|o| o.model.clone())
            .unwrap_or_default();
        if !variant.is_empty() {
            self.model = variant.clone();
            self.reasoning_model = variant;
            self.fill_name_from_model(adapters, backend);
        }
        self.mark_dirty();
    }

    pub fn mark_dirty(&mut self) {
        self.dirty = true;
        self.test_phase = None;
        self.editor_test = None;
    }

    pub fn load_from_scheme(&mut self, a: &Value, catalog: &BackendCatalog, i18n: I18n) {
        let id = a
            .get("id")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string();
        let is_draft = a.get("draft").and_then(Value::as_bool) == Some(true);
        let name_custom = a.get("name_custom").and_then(Value::as_bool) == Some(true);
        let backend = catalog.for_type(a.get("type").and_then(Value::as_str), i18n);

        self.selected_id = Some(id.clone());
        self.creating = is_draft;
        self.editor_open = true;
        self.provider = backend.provider.clone();
        self.name_assigned = !is_draft || name_custom;
        let stored_name = a.get("name").and_then(Value::as_str).unwrap_or("");
        self.name = if self.name_assigned {
            if stored_name.is_empty() {
                id
            } else {
                stored_name.to_string()
            }
        } else {
            String::new()
        };
        self.original_models = a
            .get("models")
            .and_then(Value::as_array)
            .map(|arr| {
                arr.iter()
                    .filter_map(Value::as_str)
                    .map(ToString::to_string)
                    .collect()
            })
            .unwrap_or_default();
        self.model = self.original_models.first().cloned().unwrap_or_default();
        self.original_model = self.model.clone();
        self.base_url = a
            .get("base_url")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string();
        self.api_key.clear();
        let bin_key = if self.provider == "codex" {
            "codex_bin"
        } else {
            "executable"
        };
        self.cli_path = a
            .get(bin_key)
            .and_then(Value::as_str)
            .map(ToString::to_string)
            .or_else(|| backend.executable.clone())
            .unwrap_or_default();
        let cw = a.get("context_window").and_then(Value::as_i64).unwrap_or(0);
        self.context_window = if cw > 0 {
            cw.to_string()
        } else {
            String::new()
        };
        let mt = a
            .get("max_output_tokens")
            .and_then(Value::as_i64)
            .unwrap_or(0);
        self.max_tokens = if mt > 0 {
            mt.to_string()
        } else {
            String::new()
        };
        self.reasoning = normalize_effort(a.get("reasoning_effort").and_then(Value::as_str));
        self.reasoning_model = self.model.clone();
        self.model_catalog.clear();
        self.catalog_source = None;
        self.catalog_request = self.catalog_request.wrapping_add(1);
        self.fetching_models = false;
        self.checking_codex = false;
        self.codex_models.clear();
        self.provider_models.clear();
        self.is_default = a.get("is_default").and_then(Value::as_bool) == Some(true);
        self.skip_model_probe = a.get("skip_model_probe").and_then(Value::as_bool) == Some(true);
        self.dirty = false;
        self.test_phase = None;
        self.editor_test = None;
        self.advanced_open = false;
        self.error = None;
        self.login_pending = false;
        self.login_url = None;
        self.codex_connected = a.get("auth_state").and_then(Value::as_str) != Some("required")
            && a.get("health").and_then(Value::as_str) == Some("ready");
    }

    pub fn change_provider(&mut self, next: &str, catalog: &BackendCatalog, i18n: I18n) {
        if next == self.provider {
            return;
        }
        self.provider = next.to_string();
        let backend = self.backend(catalog, i18n);
        self.cli_path = backend.executable.clone().unwrap_or_default();
        self.base_url = if next == "ollama" {
            "http://127.0.0.1:11434".to_string()
        } else {
            String::new()
        };
        self.model.clear();
        self.reasoning.clear();
        self.reasoning_model.clear();
        self.model_catalog.clear();
        self.codex_models.clear();
        self.provider_models.clear();
        self.catalog_source = None;
        self.catalog_request = self.catalog_request.wrapping_add(1);
        self.fetching_models = false;
        self.checking_codex = false;
        self.skip_model_probe = false;
        self.api_key.clear();
        self.login_pending = false;
        self.login_url = None;
        self.error = None;
        self.mark_dirty();
    }

    pub fn model_choices(&self, backend: &BackendProfile) -> Vec<String> {
        if backend.is_cli() && self.catalog_source.as_ref() != Some(&self.discovery_source(backend))
        {
            return Vec::new();
        }
        if self.provider == "codex" {
            return self.codex_models.clone();
        }
        let mut set = BTreeSet::new();
        let mut out = Vec::new();
        for m in self
            .provider_models
            .iter()
            .chain(self.editor_test.iter().flat_map(|t| t.models.iter()))
        {
            if set.insert(m.clone()) {
                out.push(m.clone());
            }
        }
        out
    }

    pub fn build_body(&self, selected: Option<&Value>, backend: &BackendProfile) -> Value {
        let chosen_model = self.model.trim().to_string();
        let models = if self.selected_id.is_some()
            && chosen_model == self.original_model
            && !self.original_models.is_empty()
        {
            self.original_models.clone()
        } else {
            vec![chosen_model]
        };

        let id = self
            .selected_id
            .clone()
            .unwrap_or_else(|| format!("profile_{}", chrono::Utc::now().timestamp_micros()));
        let provider_out = if let Some(sel) = selected {
            if sel.get("type").and_then(Value::as_str) == Some(backend.backend_type.as_str())
                && sel.get("base_url").and_then(Value::as_str).unwrap_or("") == self.base_url.trim()
            {
                sel.get("provider")
                    .and_then(Value::as_str)
                    .unwrap_or(&self.provider)
                    .to_string()
            } else {
                self.provider.clone()
            }
        } else {
            self.provider.clone()
        };

        let enabled = if self.creating {
            true
        } else {
            selected
                .and_then(|s| s.get("enabled"))
                .and_then(Value::as_bool)
                .unwrap_or(true)
        };

        let mut map = Map::new();
        map.insert("id".into(), json!(id));
        map.insert("name".into(), json!(self.name.trim()));
        map.insert("type".into(), json!(backend.backend_type));
        map.insert("provider".into(), json!(provider_out));
        map.insert("models".into(), json!(models));
        map.insert(
            "base_url".into(),
            json!(if backend.is_cli() {
                ""
            } else {
                self.base_url.trim()
            }),
        );
        map.insert("api_key".into(), json!(self.api_key.trim()));
        if self.provider == "codex" {
            map.insert("codex_bin".into(), json!(self.executable(backend)));
        } else if backend.is_cli() {
            map.insert("executable".into(), json!(self.executable(backend)));
        }
        map.insert(
            "context_window".into(),
            json!(if backend.limits.context_window {
                self.context_window.trim().parse::<i64>().unwrap_or(0)
            } else {
                0
            }),
        );
        map.insert(
            "max_output_tokens".into(),
            json!(if backend.limits.max_output {
                self.max_tokens.trim().parse::<i64>().unwrap_or(0)
            } else {
                0
            }),
        );
        map.insert("reasoning_effort".into(), json!(self.reasoning));
        map.insert("is_default".into(), json!(self.is_default));
        map.insert("enabled".into(), json!(enabled));
        map.insert("skip_model_probe".into(), json!(self.skip_model_probe));
        Value::Object(map)
    }

    pub fn validate(
        &mut self,
        adapters: &[Value],
        selected: Option<&Value>,
        backend: &BackendProfile,
        i18n: I18n,
    ) -> Option<String> {
        if self.model.trim().is_empty() {
            return Some(i18n.t("enterModel"));
        }
        self.fill_name_from_model(adapters, backend);
        if self.name.trim().is_empty() {
            return Some(i18n.t("enterProfileName"));
        }
        if let Some(dup) =
            scheme_name_error(&self.name, adapters, self.selected_id.as_deref(), i18n)
        {
            return Some(dup);
        }
        if backend.limits.context_window && !self.context_window.trim().is_empty() {
            let parsed = self.context_window.trim().parse::<i64>().unwrap_or(-1);
            if parsed < 1 {
                return Some(i18n.t("contextPositive"));
            }
        }
        if backend.limits.max_output && !self.max_tokens.trim().is_empty() {
            let parsed = self.max_tokens.trim().parse::<i64>().unwrap_or(-1);
            if parsed < 1 {
                return Some(i18n.t("maxOutputPositive"));
            }
        }
        if let Some(err) = self.effort_issue(backend, i18n) {
            return Some(err);
        }
        if !backend.is_cli() && self.base_url.trim().is_empty() {
            return Some(i18n.t("enterApiUrl"));
        }
        if backend.needs_api_key
            && self.api_key.trim().is_empty()
            && !self.has_reusable_key(selected, backend)
        {
            return Some(i18n.t("enterApiKey"));
        }
        None
    }
}

/// Actions raised by the profiles split-view workspace.
#[derive(Debug, Clone)]
pub enum WorkspaceAction {
    AddScheme,
    SelectScheme(String),
    EditScheme(String),
    RenameScheme(String),
    SetDefaultScheme(String),
    TestSavedScheme(String),
    DeleteScheme(String),
    ChangeProvider(String),
    FetchModels,
    OpenCustomModel,
    ConnectCodex,
    CheckCodexLogin,
    CancelCodexLogin,
    LogoutCodex,
    TestEditor,
    SaveEditor,
    CloseEditor,
}

#[allow(clippy::too_many_arguments)]
pub fn render_workspace(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    brand_bitmap: Option<&Bitmap>,
    catalog: &BackendCatalog,
    schemes: &[Value],
    adapters: &[Value],
    highlighted_id: Option<&str>,
    usage_by_scheme: &HashMap<String, i64>,
    usage_error: bool,
    last_tests: &HashMap<String, SchemeTest>,
    editor: &mut ProfileEditorState,
) -> Option<WorkspaceAction> {
    let mut action = None;
    let (win_w, _) = ui.window_size();
    let left_ratio = if win_w < 1100.0 { 0.45 } else { 0.50 };
    let left_w = (win_w * left_ratio).max(340.0);

    ui.container(Style::row().fill().bg(t.bg)).children(|ui| {
        // Left pane: profile list
        ui.container(Style::column().w(left_w).h_fill())
            .children(|ui| {
                if let Some(a) = render_left_pane(
                    ui,
                    t,
                    i18n,
                    brand_bitmap,
                    catalog,
                    schemes,
                    highlighted_id,
                    editor,
                ) {
                    action = Some(a);
                }
            });

        hairline_v(ui, t, None);

        // Right pane: details or editor
        ui.container(Style::column().w(Sizing::FILL).h_fill())
            .children(|ui| {
                if let Some(a) = render_right_pane(
                    ui,
                    t,
                    i18n,
                    catalog,
                    schemes,
                    adapters,
                    highlighted_id,
                    usage_by_scheme,
                    usage_error,
                    last_tests,
                    editor,
                ) {
                    action = Some(a);
                }
            });
    });

    action
}

#[allow(clippy::too_many_arguments)]
fn render_left_pane(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    brand_bitmap: Option<&Bitmap>,
    catalog: &BackendCatalog,
    schemes: &[Value],
    highlighted_id: Option<&str>,
    editor: &ProfileEditorState,
) -> Option<WorkspaceAction> {
    let mut action = None;

    // 56px header
    ui.container(
        Style::row()
            .w_fill()
            .h(56)
            .px(24)
            .gap(12)
            .items_center()
            .bg(t.bg),
    )
    .children(|ui| {
        if let Some(bmp) = brand_bitmap {
            ui.container(Style::row().size(28, 28).rounded(8).overflow_hidden())
                .children(|ui| {
                    ui.image(bmp).size(28, 28).alt(i18n.t("brand"));
                });
        }
        ui.text(i18n.t("profiles"))
            .text_size(16)
            .font_semibold()
            .text_color(t.fg);
        ui.spacer();
        if ui
            .button(i18n.t("addProfile"))
            .icon(IconName::Plus)
            .primary()
            .clicked()
        {
            action = Some(WorkspaceAction::AddScheme);
        }
    });
    hairline_h(ui, t);

    if schemes.is_empty() {
        let add_lbl = i18n.t("addProfile");
        if empty_state(
            ui,
            t,
            IconName::Layers,
            &i18n.t("firstProfile"),
            &i18n.t("profilesIntro"),
            Some((&add_lbl, IconName::Plus)),
        ) {
            action = Some(WorkspaceAction::AddScheme);
        }
        return action;
    }

    // 40px table header
    ui.container(
        Style::row()
            .w_fill()
            .h(40)
            .px(24)
            .gap(12)
            .items_center()
            .bg(t.subtle),
    )
    .children(|ui| {
        ui.container(Style::row().w(Sizing::Grow(4.0)))
            .children(|ui| {
                ui.text(i18n.t("profileName"))
                    .text_size(12)
                    .font_medium()
                    .text_color(t.fg2);
            });
        ui.container(Style::row().w(Sizing::Grow(5.0)))
            .children(|ui| {
                ui.text(i18n.t("provider"))
                    .text_size(12)
                    .font_medium()
                    .text_color(t.fg2);
            });
        ui.container(Style::row().w(32)).children(|_| {});
    });
    hairline_h(ui, t);

    // Scrollable profile rows
    ui.scroll().w_fill().h(Sizing::FILL).children(|ui| {
        for scheme in schemes {
            let id = scheme
                .get("id")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string();
            let active = highlighted_id == Some(id.as_str());
            let is_draft = scheme.get("draft").and_then(Value::as_bool) == Some(true);
            let is_default = scheme.get("is_default").and_then(Value::as_bool) == Some(true);
            let enabled = scheme.get("enabled").and_then(Value::as_bool) == Some(true);
            let health = scheme_health(scheme, catalog, i18n);
            let editing_this_draft = is_draft
                && editor.editor_open
                && editor.selected_id.as_deref() == Some(id.as_str());
            let display_name = if editing_this_draft && !editor.name.trim().is_empty() {
                editor.name.trim().to_string()
            } else {
                scheme
                    .get("name")
                    .and_then(Value::as_str)
                    .filter(|s| !s.is_empty())
                    .unwrap_or(&id)
                    .to_string()
            };
            let backend_type = scheme.get("type").and_then(Value::as_str);
            let provider_label = catalog.for_type(backend_type, i18n).label;

            ui.key(&id, |ui| {
                let row_bg = if active { t.brand50 } else { t.surface };
                let hover_bg = if active { t.brand50 } else { t.subtle };
                let (_, row_resp) = ui
                    .container(Style::row().w_fill().h(56).bg(row_bg))
                    .hover(move |s| s.bg(hover_bg))
                    .children_with_response(|ui| {
                        // 3px left selection indicator
                        ui.container(Style::column().w(3).h_fill().bg(if active {
                            t.brand
                        } else {
                            row_bg
                        }))
                        .children(|_| {});

                        let mut row_style = Style::row()
                            .w(Sizing::FILL)
                            .h_fill()
                            .padding(Edges {
                                left: 21.0,
                                right: 20.0,
                                top: 0.0,
                                bottom: 0.0,
                            })
                            .gap(12)
                            .items_center();
                        if !enabled {
                            row_style = row_style.opacity(0.55);
                        }

                        ui.container(row_style).children(|ui| {
                            // Column 1: dot + name + badges
                            ui.row()
                                .w(Sizing::Grow(4.0))
                                .gap(8)
                                .items_center()
                                .children(|ui| {
                                    status_dot(ui, t, health.dot, 8.0);
                                    ui.text(&display_name)
                                        .text_size(13)
                                        .font_medium()
                                        .text_color(t.fg)
                                        .truncate();
                                    if is_default {
                                        status_badge(
                                            ui,
                                            t,
                                            &i18n.t("defaultLabel"),
                                            UiTone::Brand,
                                            false,
                                            None,
                                        );
                                    }
                                    if let Some(badge) = &health.badge {
                                        status_badge(ui, t, badge, health.badge_tone, false, None);
                                    }
                                    if is_draft {
                                        status_badge(
                                            ui,
                                            t,
                                            &i18n.t("draft"),
                                            UiTone::Neutral,
                                            false,
                                            None,
                                        );
                                    }
                                });

                            // Column 2: TypeMark + provider label
                            ui.row()
                                .w(Sizing::Grow(5.0))
                                .gap(8)
                                .items_center()
                                .children(|ui| {
                                    type_mark(ui, t, backend_type, 20.0);
                                    ui.text(&provider_label)
                                        .text_size(13)
                                        .text_color(t.fg2)
                                        .truncate();
                                });

                            // Column 3: ⋮ actions menu
                            let more_tip = i18n.t("moreActions");
                            let trigger = ui
                                .button(&more_tip)
                                .icon(IconName::More)
                                .icon_only()
                                .tooltip(&more_tip)
                                .small()
                                .ghost()
                                .response();
                            ui.dropdown_menu(&trigger).align(Align::End).children(|ui| {
                                if ui
                                    .menu_item(i18n.t("rename"))
                                    .icon(IconName::Edit)
                                    .clicked()
                                {
                                    action = Some(WorkspaceAction::RenameScheme(id.clone()));
                                }
                                if ui
                                    .menu_item(i18n.t("setDefault"))
                                    .icon(IconName::Star)
                                    .clicked()
                                {
                                    action = Some(WorkspaceAction::SetDefaultScheme(id.clone()));
                                }
                                if ui
                                    .menu_item(i18n.t("testConnection"))
                                    .icon(IconName::Play)
                                    .clicked()
                                {
                                    action = Some(WorkspaceAction::TestSavedScheme(id.clone()));
                                }
                                ui.menu_separator();
                                if ui
                                    .menu_item(i18n.t("deleteProfile"))
                                    .icon(IconName::Trash)
                                    .danger()
                                    .clicked()
                                {
                                    action = Some(WorkspaceAction::DeleteScheme(id.clone()));
                                }
                            });
                        });
                    });

                if row_resp.hovered() {
                    ui.set_cursor(CursorIcon::Pointer);
                }
                if row_resp.clicked() && action.is_none() {
                    action = Some(WorkspaceAction::SelectScheme(id.clone()));
                }
                hairline_h(ui, t);
            });
        }
    });

    action
}

#[allow(clippy::too_many_arguments)]
fn render_right_pane(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    catalog: &BackendCatalog,
    schemes: &[Value],
    adapters: &[Value],
    highlighted_id: Option<&str>,
    usage_by_scheme: &HashMap<String, i64>,
    usage_error: bool,
    last_tests: &HashMap<String, SchemeTest>,
    editor: &mut ProfileEditorState,
) -> Option<WorkspaceAction> {
    let mut action = None;
    let highlighted = highlighted_id.and_then(|hid| {
        schemes
            .iter()
            .find(|s| s.get("id").and_then(Value::as_str) == Some(hid))
    });

    // 56px header
    ui.container(
        Style::row()
            .w_fill()
            .h(56)
            .px(24)
            .gap(12)
            .items_center()
            .bg(t.bg),
    )
    .children(|ui| {
        ui.text(if editor.editor_open {
            i18n.t("editProfile")
        } else {
            i18n.t("profileDetails")
        })
        .text_size(16)
        .font_semibold()
        .text_color(t.fg);
        ui.spacer();
        if editor.editor_open && (editor.dirty || editor.creating) {
            status_badge(ui, t, &i18n.t("unsaved"), UiTone::Warning, false, None);
        } else if !editor.editor_open
            && let Some(scheme) = highlighted
        {
            let known = catalog
                .for_type(scheme.get("type").and_then(Value::as_str), i18n)
                .known;
            if known
                && ui
                    .button(i18n.t("edit"))
                    .icon(IconName::Edit)
                    .outline()
                    .clicked()
                && let Some(id) = scheme.get("id").and_then(Value::as_str)
            {
                action = Some(WorkspaceAction::EditScheme(id.to_string()));
            }
        }
    });
    hairline_h(ui, t);

    if editor.editor_open {
        let selected = editor.selected_id.as_deref().and_then(|sid| {
            schemes
                .iter()
                .find(|s| s.get("id").and_then(Value::as_str) == Some(sid))
        });
        if let Some(a) = render_editor(ui, t, i18n, catalog, adapters, selected, editor) {
            action = Some(a);
        }
    } else if let Some(scheme) = highlighted {
        render_detail_view(
            ui,
            t,
            i18n,
            catalog,
            scheme,
            usage_by_scheme,
            usage_error,
            last_tests,
        );
    } else {
        ui.container(Style::column().fill().center().bg(t.subtle))
            .children(|ui| {
                ui.text(if schemes.is_empty() {
                    i18n.t("addToSeeDetails")
                } else {
                    i18n.t("selectOrAdd")
                })
                .text_size(13)
                .text_color(t.fg2);
            });
    }

    action
}

#[allow(clippy::too_many_arguments)]
fn render_detail_view(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    catalog: &BackendCatalog,
    scheme: &Value,
    usage_by_scheme: &HashMap<String, i64>,
    usage_error: bool,
    last_tests: &HashMap<String, SchemeTest>,
) {
    let id = scheme.get("id").and_then(Value::as_str).unwrap_or("");
    let scheme_name = scheme
        .get("name")
        .and_then(Value::as_str)
        .filter(|s| !s.is_empty())
        .unwrap_or(id);
    let backend_type = scheme.get("type").and_then(Value::as_str);
    let profile = catalog.for_type(backend_type, i18n);
    let health = scheme_health(scheme, catalog, i18n);
    let models: Vec<&str> = scheme
        .get("models")
        .and_then(Value::as_array)
        .map(|arr| arr.iter().filter_map(Value::as_str).collect())
        .unwrap_or_default();
    let is_default = scheme.get("is_default").and_then(Value::as_bool) == Some(true);
    let is_draft = scheme.get("draft").and_then(Value::as_bool) == Some(true);
    let usage = usage_by_scheme.get(id).copied();
    let last_test = last_tests.get(id);
    let health_error = scheme
        .get("health_error")
        .and_then(Value::as_str)
        .filter(|s| {
            !s.is_empty() && scheme.get("health").and_then(Value::as_str) == Some("unavailable")
        });
    let limits = scheme.get("limits").and_then(Value::as_object);

    ui.container(Style::column().fill().bg(t.subtle))
        .children(|ui| {
            ui.scroll()
                .fill()
                .padding(Edges {
                    left: 24.0,
                    right: 24.0,
                    top: 18.0,
                    bottom: 24.0,
                })
                .gap(14)
                .children(|ui| {
                    // Hero summary card
                    ui.container(
                        Style::row()
                            .w_fill()
                            .p(16)
                            .gap(14)
                            .items_center()
                            .bg(t.surface)
                            .border(1, t.border)
                            .rounded(12),
                    )
                    .children(|ui| {
                        type_mark(ui, t, backend_type, 32.0);
                        ui.column().w(Sizing::FILL).gap(4).children(|ui| {
                            ui.row().gap(8).items_center().children(|ui| {
                                ui.text(scheme_name)
                                    .text_size(16)
                                    .font_semibold()
                                    .text_color(t.fg)
                                    .truncate();
                                if is_default {
                                    status_badge(
                                        ui,
                                        t,
                                        &i18n.t("defaultProfile"),
                                        UiTone::Brand,
                                        false,
                                        None,
                                    );
                                }
                                if is_draft {
                                    status_badge(
                                        ui,
                                        t,
                                        &i18n.t("draft"),
                                        UiTone::Neutral,
                                        false,
                                        None,
                                    );
                                }
                            });
                            ui.row().gap(6).items_center().children(|ui| {
                                ui.text(&profile.label)
                                    .text_size(12)
                                    .text_color(t.fg2)
                                    .truncate();
                                if let Some(first_model) = models.first() {
                                    ui.text("·").text_size(12).text_color(t.fg3);
                                    ui.text(first_model)
                                        .text_size(12)
                                        .mono()
                                        .text_color(t.fg2)
                                        .truncate();
                                }
                            });
                        });
                        status_badge(ui, t, &health.detail, health.dot, true, None);
                    });

                    if let Some(err) = health_error {
                        let msg = crate::status_contract::scheme_hint(err, i18n);
                        app_alert(
                            ui,
                            t,
                            UiTone::Danger,
                            Some(&i18n.t("unavailableReason")),
                            Some(&msg),
                            None,
                            false,
                        );
                    }

                    // Two metric cards: 7-day usage + last test
                    ui.row().w_fill().gap(12).children(|ui| {
                        // Weekly usage
                        ui.container(
                            Style::column()
                                .w(Sizing::FILL)
                                .padding(Edges::xy(14, 12))
                                .gap(6)
                                .bg(t.surface)
                                .border(1, t.border)
                                .rounded(12),
                        )
                        .children(|ui| {
                            ui.row().gap(6).items_center().children(|ui| {
                                ui.icon(IconName::Table).size(13).text_color(t.fg3);
                                ui.text(i18n.t("weeklyUsage"))
                                    .text_size(12)
                                    .text_color(t.fg2);
                            });
                            if usage_error {
                                ui.text(i18n.t("queryFailed"))
                                    .text_size(13)
                                    .font_semibold()
                                    .text_color(t.fg);
                            } else if let Some(u) = usage.filter(|&v| v > 0) {
                                ui.text(format!("{} tokens", fmt_tokens(u)))
                                    .text_size(13)
                                    .font_semibold()
                                    .tabular_nums(true)
                                    .text_color(t.fg);
                            } else {
                                ui.text(i18n.t("noRecords")).text_size(13).text_color(t.fg3);
                            }
                        });

                        // Last test
                        let test_tone = last_test.map(|lt| {
                            if lt.ok {
                                UiTone::Success
                            } else {
                                UiTone::Danger
                            }
                        });
                        let (card_bg, card_border, ic_color) = match test_tone {
                            Some(tn) => {
                                let tc = t.tone_colors(tn);
                                (tc.bg, tc.border, tc.fg)
                            }
                            None => (t.surface, t.border, t.fg3),
                        };
                        ui.container(
                            Style::column()
                                .w(Sizing::FILL)
                                .padding(Edges::xy(14, 12))
                                .gap(6)
                                .bg(card_bg)
                                .border(1, card_border)
                                .rounded(12),
                        )
                        .children(|ui| {
                            ui.row().gap(6).items_center().children(|ui| {
                                ui.icon(IconName::Zap).size(13).text_color(ic_color);
                                ui.text(i18n.t("lastTest")).text_size(12).text_color(t.fg2);
                            });
                            match last_test {
                                None => {
                                    ui.text(i18n.t("noTestYet")).text_size(13).text_color(t.fg3);
                                }
                                Some(lt) => {
                                    let hm = lt.at.format("%H:%M").to_string();
                                    let text = if lt.ok {
                                        i18n.fmt2("lastTestPassed", "duration", lt.ms, "time", hm)
                                    } else {
                                        i18n.fmt2(
                                            "lastTestFailed",
                                            "message",
                                            &lt.message,
                                            "time",
                                            hm,
                                        )
                                    };
                                    ui.text(text)
                                        .text_size(13)
                                        .font_medium()
                                        .text_color(if lt.ok { t.success_fg } else { t.danger_fg })
                                        .truncate();
                                }
                            }
                        });
                    });

                    // General info section card
                    let show_effort = profile.is_cli() || !profile.efforts.is_empty();
                    section_card(
                        ui,
                        t,
                        IconName::Filter,
                        &i18n.t("basicInfo"),
                        Edges::all(0),
                        |ui| {
                            detail_row(ui, t, &i18n.t("profileName"), true, |ui| {
                                ui.text(scheme_name)
                                    .text_size(13)
                                    .text_color(t.fg)
                                    .truncate();
                            });
                            detail_row(ui, t, &i18n.t("provider"), true, |ui| {
                                ui.row().gap(8).items_center().children(|ui| {
                                    type_mark(ui, t, backend_type, 20.0);
                                    ui.text(&profile.label)
                                        .text_size(13)
                                        .text_color(t.fg)
                                        .truncate();
                                });
                            });
                            detail_row(ui, t, &i18n.t("status"), true, |ui| {
                                status_badge(ui, t, &health.detail, health.dot, true, None);
                            });
                            if profile.is_cli() {
                                let cli_val = if backend_type == Some("codex_app_server") {
                                    scheme
                                        .get("codex_bin")
                                        .and_then(Value::as_str)
                                        .unwrap_or("codex")
                                } else {
                                    scheme
                                        .get("executable")
                                        .and_then(Value::as_str)
                                        .or(profile.executable.as_deref())
                                        .unwrap_or("")
                                };
                                detail_row(
                                    ui,
                                    t,
                                    &i18n.fmt1("cliPath", "provider", &profile.short),
                                    true,
                                    |ui| {
                                        ui.text(cli_val)
                                            .text_size(13)
                                            .mono()
                                            .text_color(t.fg)
                                            .truncate();
                                    },
                                );
                            } else {
                                let base_url =
                                    scheme.get("base_url").and_then(Value::as_str).unwrap_or("");
                                detail_row(ui, t, &i18n.t("apiUrl"), true, |ui| {
                                    ui.text(if base_url.is_empty() { "—" } else { base_url })
                                        .text_size(13)
                                        .mono()
                                        .text_color(t.fg)
                                        .truncate();
                                });
                                if profile.needs_api_key {
                                    let has_key =
                                        scheme.get("has_api_key").and_then(Value::as_bool)
                                            == Some(true);
                                    detail_row(ui, t, &i18n.t("apiKey"), true, |ui| {
                                        if has_key {
                                            status_badge(
                                                ui,
                                                t,
                                                &i18n.t("saved"),
                                                UiTone::Success,
                                                false,
                                                Some(IconName::Key),
                                            );
                                        } else {
                                            ui.text(i18n.t("notSet"))
                                                .text_size(13)
                                                .text_color(t.fg3);
                                        }
                                    });
                                }
                            }
                            detail_row(ui, t, &i18n.t("model"), show_effort, |ui| {
                                if models.is_empty() {
                                    ui.text(i18n.t("notSet")).text_size(13).text_color(t.fg3);
                                } else {
                                    ui.text(models.join(&i18n.t("listSeparator")))
                                        .text_size(13)
                                        .mono()
                                        .text_color(t.fg)
                                        .truncate();
                                }
                            });
                            if show_effort {
                                let effort = normalize_effort(
                                    scheme.get("reasoning_effort").and_then(Value::as_str),
                                );
                                detail_row(ui, t, &i18n.t("reasoningEffort"), false, |ui| {
                                    ui.text(reasoning_label(Some(&effort), i18n))
                                        .text_size(13)
                                        .text_color(t.fg);
                                });
                            }
                        },
                    );

                    // Advanced limits section card
                    section_card(
                        ui,
                        t,
                        IconName::Clock,
                        &i18n.t("advanced"),
                        Edges::all(0),
                        |ui| {
                            let cw_state = limits.and_then(|l| l.get("context_window"));
                            let cw_text = limit_state_label(cw_state, i18n);
                            let cw_user = cw_state
                                .and_then(|s| s.get("state"))
                                .and_then(Value::as_str)
                                == Some("user");
                            detail_row(ui, t, &i18n.t("contextWindow"), true, |ui| {
                                ui.text(cw_text)
                                    .text_size(13)
                                    .text_color(if cw_user { t.fg } else { t.fg3 })
                                    .truncate();
                            });

                            let mt_state = limits.and_then(|l| l.get("max_output_tokens"));
                            let mt_text = limit_state_label(mt_state, i18n);
                            let mt_user = mt_state
                                .and_then(|s| s.get("state"))
                                .and_then(Value::as_str)
                                == Some("user");
                            detail_row(ui, t, &i18n.t("maxOutputTokens"), false, |ui| {
                                ui.text(mt_text)
                                    .text_size(13)
                                    .text_color(if mt_user { t.fg } else { t.fg3 })
                                    .truncate();
                            });
                        },
                    );
                });
        });
}

fn render_editor(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    catalog: &BackendCatalog,
    adapters: &[Value],
    selected: Option<&Value>,
    editor: &mut ProfileEditorState,
) -> Option<WorkspaceAction> {
    let mut action = None;
    let backend = editor.backend(catalog, i18n);
    let is_codex = editor.provider == "codex";
    let is_cli = backend.is_cli();
    let reusable_key = editor.has_reusable_key(selected, &backend);
    let name_err = scheme_name_error(&editor.name, adapters, editor.selected_id.as_deref(), i18n);

    ui.container(Style::column().fill().bg(t.subtle))
        .children(|ui| {
            // Scrollable form body
            ui.scroll()
                .w_fill()
                .h(Sizing::FILL)
                .padding(Edges::xy(24, 18))
                .gap(14)
                .children(|ui| {
                    // Inline test result banner
                    if let Some(res) = &editor.editor_test {
                        let failed_call = !res.ok
                            && res.models.is_empty()
                            && editor.test_phase == Some(TestPhase::Failed);
                        let title = if res.ok {
                            i18n.t("testPassed")
                        } else if failed_call {
                            i18n.t("connectionTestFailed")
                        } else {
                            i18n.t("connectionUnavailable")
                        };
                        let msg = format!("{} ms · {}", res.ms, res.message);
                        app_alert(
                            ui,
                            t,
                            if res.ok {
                                UiTone::Success
                            } else {
                                UiTone::Danger
                            },
                            Some(&title),
                            Some(&msg),
                            None,
                            false,
                        );
                    }

                    // Inline validation / save error banner
                    if let Some(err) = &editor.error {
                        app_alert(ui, t, UiTone::Danger, None, Some(err), None, false);
                    }

                    // General card: profile name + provider dropdown
                    section_card(
                        ui,
                        t,
                        IconName::Filter,
                        &i18n.t("basicInfo"),
                        Edges::all(16),
                        |ui| {
                            ui.row().w_fill().gap(14).items_start().children(|ui| {
                                ui.column().w(Sizing::FILL).children(|ui| {
                                    labeled_field(
                                        ui,
                                        t,
                                        &i18n.t("profileName"),
                                        None,
                                        name_err.as_deref(),
                                        |ui| {
                                            let changed = ui
                                                .text_input(&mut editor.name)
                                                .placeholder(i18n.t("nameOrModel"))
                                                .w_fill()
                                                .changed();
                                            if changed {
                                                if !editor.name.trim().is_empty() {
                                                    editor.name_assigned = true;
                                                }
                                                editor.mark_dirty();
                                            }
                                        },
                                    );
                                });

                                ui.column().w(Sizing::FILL).children(|ui| {
                                    labeled_field(ui, t, &i18n.t("provider"), None, None, |ui| {
                                        let options: Vec<(String, String)> = catalog
                                            .profiles()
                                            .iter()
                                            .map(|p| (p.provider.clone(), p.label.clone()))
                                            .collect();
                                        let mut chosen = editor.provider.clone();
                                        if !options.is_empty()
                                            && ui.select(&mut chosen, &options).w_fill().changed()
                                        {
                                            action = Some(WorkspaceAction::ChangeProvider(chosen));
                                        }
                                    });
                                });
                            });
                        },
                    );

                    // Connection settings card
                    section_card(
                        ui,
                        t,
                        if is_cli {
                            IconName::Terminal
                        } else {
                            IconName::Globe
                        },
                        &i18n.t("connect"),
                        Edges::all(16),
                        |ui| {
                            ui.column().w_fill().gap(14).children(|ui| {
                                if is_codex {
                                    let tone = if editor.codex_connected {
                                        UiTone::Success
                                    } else {
                                        UiTone::Neutral
                                    };
                                    let tc = t.tone_colors(tone);
                                    ui.container(
                                        Style::column()
                                            .w_fill()
                                            .padding(Edges::xy(12, 10))
                                            .gap(10)
                                            .bg(tc.bg)
                                            .border(1, tc.border)
                                            .rounded(8),
                                    )
                                    .children(|ui| {
                                        ui.row().w_fill().gap(8).items_center().children(|ui| {
                                            status_dot(ui, t, tone, 8.0);
                                            let status_text = if editor.codex_connected {
                                                i18n.fmt1(
                                                    "providerConnected",
                                                    "provider",
                                                    &backend.label,
                                                )
                                            } else if editor.checking_codex {
                                                i18n.fmt1(
                                                    "checkingLogin",
                                                    "provider",
                                                    &backend.label,
                                                )
                                            } else {
                                                i18n.fmt1(
                                                    "providerDisconnected",
                                                    "provider",
                                                    &backend.label,
                                                )
                                            };
                                            ui.text(status_text)
                                                .text_size(13)
                                                .font_medium()
                                                .text_color(if editor.codex_connected {
                                                    t.success_fg
                                                } else {
                                                    t.fg2
                                                });
                                            ui.spacer();
                                            if editor.codex_connected {
                                                if ui
                                                    .button(i18n.t("disconnectAction"))
                                                    .ghost()
                                                    .small()
                                                    .disabled(editor.working)
                                                    .clicked()
                                                {
                                                    action = Some(WorkspaceAction::LogoutCodex);
                                                }
                                            } else if ui
                                                .button(i18n.t("connectSubscription"))
                                                .outline()
                                                .small()
                                                .disabled(editor.working)
                                                .clicked()
                                            {
                                                action = Some(WorkspaceAction::ConnectCodex);
                                            }
                                        });

                                        if editor.login_pending {
                                            hairline_h(ui, t);
                                            ui.text(i18n.t("browserLogin"))
                                                .text_size(12)
                                                .text_color(t.fg2);
                                            if let Some(url) = &editor.login_url {
                                                ui.text(url)
                                                    .text_size(12)
                                                    .text_color(t.brand)
                                                    .selectable();
                                            }
                                            ui.row().gap(8).children(|ui| {
                                                if ui
                                                    .button(i18n.t("checkLogin"))
                                                    .outline()
                                                    .small()
                                                    .clicked()
                                                {
                                                    action = Some(WorkspaceAction::CheckCodexLogin);
                                                }
                                                if ui
                                                    .button(i18n.t("cancel"))
                                                    .ghost()
                                                    .small()
                                                    .clicked()
                                                {
                                                    action =
                                                        Some(WorkspaceAction::CancelCodexLogin);
                                                }
                                            });
                                        }
                                    });

                                    labeled_field(ui, t, &i18n.t("codexPath"), None, None, |ui| {
                                        if ui
                                            .text_input(&mut editor.cli_path)
                                            .placeholder("codex")
                                            .w_fill()
                                            .changed()
                                        {
                                            editor.mark_dirty();
                                        }
                                    });
                                } else if is_cli {
                                    let help = i18n.fmt1(
                                        "cliLoginHelp",
                                        "command",
                                        backend.login_command.as_deref().unwrap_or(""),
                                    );
                                    labeled_field(
                                        ui,
                                        t,
                                        &i18n.fmt1("cliPath", "provider", &backend.short),
                                        Some(&help),
                                        None,
                                        |ui| {
                                            if ui
                                                .text_input(&mut editor.cli_path)
                                                .placeholder(
                                                    backend.executable.as_deref().unwrap_or(""),
                                                )
                                                .w_fill()
                                                .changed()
                                            {
                                                editor.mark_dirty();
                                            }
                                        },
                                    );
                                } else {
                                    let is_ollama = editor.provider == "ollama";
                                    let hint = if is_ollama {
                                        Some(i18n.t("ollamaHelp"))
                                    } else {
                                        None
                                    };
                                    labeled_field(
                                        ui,
                                        t,
                                        &i18n.t("apiUrl"),
                                        hint.as_deref(),
                                        None,
                                        |ui| {
                                            if ui
                                                .text_input(&mut editor.base_url)
                                                .placeholder(if is_ollama {
                                                    "http://127.0.0.1:11434"
                                                } else {
                                                    "https://example.com/v1"
                                                })
                                                .w_fill()
                                                .changed()
                                            {
                                                editor.mark_dirty();
                                            }
                                        },
                                    );
                                    if !is_ollama {
                                        labeled_field(ui, t, &i18n.t("apiKey"), None, None, |ui| {
                                            if ui
                                                .text_input(&mut editor.api_key)
                                                .placeholder(if reusable_key {
                                                    i18n.t("savedKeyHint")
                                                } else {
                                                    i18n.t("apiKeyHint")
                                                })
                                                .password()
                                                .revealable()
                                                .w_fill()
                                                .changed()
                                            {
                                                editor.mark_dirty();
                                            }
                                        });
                                    }
                                }
                            });
                        },
                    );

                    // Model selection card
                    section_card(
                        ui,
                        t,
                        IconName::Cpu,
                        &i18n.t("model"),
                        Edges::all(16),
                        |ui| {
                            let choices = editor.model_choices(&backend);
                            ui.row().w_fill().gap(8).items_center().children(|ui| {
                                ui.column().w(Sizing::FILL).children(|ui| {
                                    if choices.is_empty() {
                                        let placeholder = match editor.provider.as_str() {
                                            "codex" => i18n.t("enterModelId"),
                                            "ollama" => i18n.t("localModelExample"),
                                            _ => i18n.t("providerModelId"),
                                        };
                                        let resp = ui
                                            .text_input(&mut editor.model)
                                            .placeholder(placeholder)
                                            .w_fill()
                                            .response();
                                        if resp.changed() {
                                            editor.mark_dirty();
                                        }
                                        if resp.submitted() || resp.lost_focus() {
                                            editor.fill_name_from_model(adapters, &backend);
                                        }
                                    } else {
                                        let mut options: Vec<(String, String)> = Vec::new();
                                        if !editor.model.is_empty()
                                            && !choices.iter().any(|c| c == &editor.model)
                                        {
                                            options
                                                .push((editor.model.clone(), editor.model.clone()));
                                        }
                                        for c in &choices {
                                            options.push((c.clone(), c.clone()));
                                        }
                                        const CUSTOM_ITEM: &str = "__custom_model__";
                                        options.push((
                                            CUSTOM_ITEM.to_string(),
                                            i18n.t("addCustomModel"),
                                        ));
                                        let mut val = if editor.model.is_empty() {
                                            options
                                                .first()
                                                .map(|(k, _)| k.clone())
                                                .unwrap_or_default()
                                        } else {
                                            editor.model.clone()
                                        };
                                        if ui.select(&mut val, &options).w_fill().changed() {
                                            if val == CUSTOM_ITEM {
                                                action = Some(WorkspaceAction::OpenCustomModel);
                                            } else {
                                                editor.model = val;
                                                editor.fill_name_from_model(adapters, &backend);
                                                editor.mark_dirty();
                                            }
                                        }
                                    }
                                });

                                let busy_fetch = editor.working
                                    || editor.fetching_models
                                    || editor.checking_codex;
                                if ui
                                    .button(if editor.fetching_models || editor.checking_codex {
                                        i18n.t("fetching")
                                    } else {
                                        i18n.t("fetchModels")
                                    })
                                    .icon(IconName::Refresh)
                                    .outline()
                                    .disabled(busy_fetch)
                                    .clicked()
                                {
                                    action = Some(WorkspaceAction::FetchModels);
                                }
                                if ui
                                    .button(i18n.t("customModel"))
                                    .icon(IconName::Edit)
                                    .ghost()
                                    .disabled(editor.working)
                                    .clicked()
                                {
                                    action = Some(WorkspaceAction::OpenCustomModel);
                                }
                            });
                        },
                    );

                    // Collapsible Advanced section
                    let adv_summary = build_advanced_summary(editor, &backend, i18n);
                    ui.container(
                        Style::column()
                            .w_fill()
                            .p(1)
                            .bg(t.surface)
                            .border(1, t.border)
                            .rounded(12),
                    )
                    .children(|ui| {
                        let (_, toggled) = clickable_surface(
                            ui,
                            Style::row()
                                .w_fill()
                                .h(40)
                                .px(16)
                                .gap(8)
                                .items_center()
                                .rounded_t(11)
                                .bg(if editor.advanced_open {
                                    t.subtle
                                } else {
                                    t.surface
                                }),
                            Some(t.subtle),
                            |ui| {
                                ui.icon(if editor.advanced_open {
                                    IconName::ChevronDown
                                } else {
                                    IconName::ChevronRight
                                })
                                .size(15)
                                .text_color(t.fg2);
                                ui.text(i18n.t("advanced"))
                                    .text_size(12)
                                    .font_semibold()
                                    .text_color(t.fg);
                                ui.spacer();
                                ui.text(&adv_summary)
                                    .text_size(12)
                                    .text_color(t.fg3)
                                    .truncate();
                            },
                        );
                        if toggled {
                            editor.advanced_open = !editor.advanced_open;
                        }

                        if editor.advanced_open {
                            hairline_h(ui, t);
                            ui.container(Style::column().w_fill().p(16).gap(14))
                                .children(|ui| {
                                    render_limit_fields(ui, t, i18n, &backend, editor);

                                    if is_cli || !backend.efforts.is_empty() {
                                        let opts = editor.effort_options(&backend);
                                        labeled_field(
                                            ui,
                                            t,
                                            &i18n.t("reasoningEffort"),
                                            None,
                                            editor.effort_issue(&backend, i18n).as_deref(),
                                            |ui| {
                                                let single = opts.len() <= 2;
                                                let bar_style = if single {
                                                    Style::row()
                                                } else {
                                                    Style::row().w_fill()
                                                }
                                                .h(34)
                                                .p(3)
                                                .gap(2)
                                                .bg(t.subtle)
                                                .border(1, t.border)
                                                .rounded(8);
                                                ui.container(bar_style).children(|ui| {
                                                    for opt in &opts {
                                                        let active = editor.reasoning == opt.value;
                                                        let mut pill_style = Style::row()
                                                            .h_fill()
                                                            .px(10)
                                                            .center()
                                                            .rounded(6);
                                                        if single {
                                                            pill_style = pill_style.min_w(72);
                                                        } else {
                                                            pill_style = pill_style.w(Sizing::FILL);
                                                        }
                                                        if active {
                                                            pill_style = pill_style.bg(t.brand);
                                                        }
                                                        let (_, clicked) = clickable_surface(
                                                            ui,
                                                            pill_style,
                                                            if active {
                                                                None
                                                            } else {
                                                                Some(t.muted_bg)
                                                            },
                                                            |ui| {
                                                                let lbl = reasoning_label(
                                                                    Some(&opt.value),
                                                                    i18n,
                                                                );
                                                                let txt = ui
                                                                    .text(lbl)
                                                                    .text_size(12)
                                                                    .text_color(if active {
                                                                        t.brand_fg
                                                                    } else {
                                                                        t.fg2
                                                                    });
                                                                if active {
                                                                    let _ = txt.font_semibold();
                                                                } else {
                                                                    let _ = txt.font_medium();
                                                                }
                                                            },
                                                        );
                                                        if clicked {
                                                            editor.select_effort(
                                                                &opt.value, adapters, &backend,
                                                            );
                                                        }
                                                    }
                                                });
                                            },
                                        );
                                    }

                                    if backend.needs_api_key {
                                        ui.container(
                                            Style::row()
                                                .w_fill()
                                                .padding(Edges::xy(12, 10))
                                                .items_center()
                                                .bg(t.subtle)
                                                .border(1, t.border)
                                                .rounded(8),
                                        )
                                        .children(|ui| {
                                            if ui
                                                .checkbox(
                                                    &mut editor.skip_model_probe,
                                                    i18n.t("skipModelProbe"),
                                                )
                                                .changed()
                                            {
                                                editor.mark_dirty();
                                            }
                                        });
                                    }
                                });
                        }
                    });
                });

            // Fixed 64px editor action bar
            hairline_h(ui, t);
            let testing = editor.working && editor.test_phase == Some(TestPhase::Testing);
            let (badge_label, badge_tone) = if testing {
                (i18n.t("testing"), UiTone::Neutral)
            } else if let Some(res) = &editor.editor_test {
                if res.ok {
                    (i18n.t("passed"), UiTone::Success)
                } else {
                    (i18n.t("failed"), UiTone::Danger)
                }
            } else {
                (i18n.t("notTested"), UiTone::Neutral)
            };

            ui.container(
                Style::row()
                    .w_fill()
                    .h(64)
                    .px(24)
                    .gap(10)
                    .items_center()
                    .bg(t.surface),
            )
            .children(|ui| {
                if ui
                    .button(i18n.t("testConnection"))
                    .icon(IconName::Play)
                    .outline()
                    .disabled(editor.working)
                    .clicked()
                {
                    action = Some(WorkspaceAction::TestEditor);
                }
                status_badge(ui, t, &badge_label, badge_tone, false, None);
                ui.spacer();
                if ui
                    .button(i18n.t("cancel"))
                    .outline()
                    .disabled(editor.working)
                    .clicked()
                {
                    action = Some(WorkspaceAction::CloseEditor);
                }
                if ui
                    .button(if editor.working && !testing {
                        i18n.t("processing")
                    } else {
                        i18n.t("save")
                    })
                    .primary()
                    .disabled(editor.working)
                    .clicked()
                {
                    action = Some(WorkspaceAction::SaveEditor);
                }
            });
        });

    action
}

fn render_limit_fields(
    ui: &mut Ui<'_>,
    t: AppTokens,
    i18n: I18n,
    backend: &BackendProfile,
    editor: &mut ProfileEditorState,
) {
    let l = &backend.limits;
    let detected = editor
        .editor_test
        .as_ref()
        .and_then(|res| res.limits.get("context_window"));
    let cw_hint = if l.context_window {
        if detected
            .and_then(|d| d.get("state"))
            .and_then(Value::as_str)
            == Some("detected")
        {
            Some(i18n.fmt1("modelDetected", "value", limit_state_label(detected, i18n)))
        } else {
            Some(i18n.t("precheckHelp"))
        }
    } else {
        None
    };

    if l.any() {
        ui.row().w_fill().gap(16).items_start().children(|ui| {
            if l.context_window {
                ui.column().w(Sizing::FILL).children(|ui| {
                    labeled_field(
                        ui,
                        t,
                        &i18n.t("contextWindow"),
                        cw_hint.as_deref(),
                        None,
                        |ui| {
                            if ui
                                .text_input(&mut editor.context_window)
                                .placeholder(l.context_placeholder(i18n))
                                .w_fill()
                                .changed()
                            {
                                editor.mark_dirty();
                            }
                        },
                    );
                });
            }
            if l.max_output {
                let hint = if l.max_output_via.is_empty() {
                    None
                } else {
                    Some(i18n.fmt1("sentVia", "parameter", &l.max_output_via))
                };
                ui.column().w(Sizing::FILL).children(|ui| {
                    labeled_field(
                        ui,
                        t,
                        &i18n.t("maxOutputTokens"),
                        hint.as_deref(),
                        None,
                        |ui| {
                            if ui
                                .text_input(&mut editor.max_tokens)
                                .placeholder(l.max_output_placeholder(i18n))
                                .w_fill()
                                .changed()
                            {
                                editor.mark_dirty();
                            }
                        },
                    );
                });
            }
        });
    }

    let mut missing = Vec::new();
    if !l.context_window {
        missing.push(i18n.t("contextWindow"));
    }
    if !l.max_output {
        missing.push(i18n.t("maxOutputTokens"));
    }
    if !missing.is_empty() {
        let msg = i18n.fmt2(
            "missingLimits",
            "provider",
            &backend.short,
            "limits",
            missing.join(&i18n.t("listAnd")),
        );
        ui.container(
            Style::row()
                .w_fill()
                .padding(Edges::xy(12, 8))
                .gap(8)
                .items_start()
                .bg(t.subtle)
                .border(1, t.border)
                .rounded(8),
        )
        .children(|ui| {
            ui.icon(IconName::Info).size(13).text_color(t.fg3);
            ui.text(msg).text_size(12).text_color(t.fg3);
        });
    }
}

fn build_advanced_summary(
    editor: &ProfileEditorState,
    backend: &BackendProfile,
    i18n: I18n,
) -> String {
    let l = &backend.limits;
    let mut parts = Vec::new();
    if l.context_window {
        let val = if editor.context_window.trim().is_empty() {
            if !l.context_detect.is_empty() {
                i18n.t("autoDetect")
            } else {
                i18n.t("unknown")
            }
        } else {
            editor.context_window.trim().to_string()
        };
        parts.push(i18n.fmt1("contextSummary", "value", val));
    }
    if l.max_output {
        let val = if editor.max_tokens.trim().is_empty() {
            l.max_output_placeholder(i18n)
        } else {
            editor.max_tokens.trim().to_string()
        };
        parts.push(i18n.fmt1("outputSummary", "value", val));
    }
    if editor.provider != "anthropic" && editor.provider != "ollama" {
        parts.push(i18n.fmt1(
            "effortSummary",
            "effort",
            reasoning_label(Some(&editor.reasoning), i18n),
        ));
    }
    parts.join(" · ")
}
