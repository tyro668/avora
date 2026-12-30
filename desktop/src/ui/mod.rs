pub mod connections;
pub mod kit;
pub mod live_tasks_view;
pub mod profiles;
pub mod status_bar;
pub mod update_view;
pub mod usage;

use std::collections::HashMap;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::mpsc::{self, Receiver, Sender};
use std::thread;
use std::time::{Duration, Instant};

use chrono::{DateTime, Local, Utc};
use cpui::{App, AppControl, Bitmap, IconName, Sizing, Style, Ui, Waker, Window};
use serde_json::{Map, Value, json};

use crate::backend_catalog::BackendCatalog;
use crate::i18n::I18n;
use crate::model_capabilities::ModelCapabilities;
use crate::native_api::{NativeApi, NativeTransport};
use crate::platform::{
    apply_macos_dock_icon, data_dir_path, hide_macos_window_titles, is_safe_external_url,
    open_directory, open_url, set_macos_dock_visible,
};
use crate::status_contract::{
    ConnectionInfo, DesktopStatus, ModelAccess, UiTone, adapter_edit_body, approve_retryable,
    clean_error, kernel_error_hint, pairing_hint, revoke_outcome, scheme_hint, scheme_name_error,
};
use crate::theme::AppTokens;
use crate::tray::{SystemTray, TrayCommand};
use crate::ui::connections::{
    ConnectionsAction, ConnectionsUiState, PolicyEditorModal, render_connections_modal,
};
use crate::ui::kit::{icon_tile, modal_frame};
use crate::ui::live_tasks_view::{LiveTasksUiState, render_live_tasks_modal};
use crate::ui::profiles::{
    ProfileEditorState, SchemeTest, TestPhase, WorkspaceAction, render_workspace,
};
use crate::ui::status_bar::{
    KernelErrorAction, StatusBarAction, WarningBannerAction, bottom_status_bar,
    cleanup_warning_banner, kernel_error_page,
};
use crate::ui::update_view::{UpdateAction, render_update_modal};
use crate::ui::usage::{UsageAction, render_usage_modal};
use crate::update::{UpdateCandidate, UpdateState, run_updater_helper};

const BRAND_PNG: &[u8] = include_bytes!("../../assets/brand/avora_mark.png");
const DOCK_ICON_PNG: &[u8] = include_bytes!("../../assets/brand/app_icon_512.png");

/// Confirmation dialog pending user response.
#[derive(Debug, Clone)]
struct ConfirmModal {
    title: String,
    message: String,
    action_label: String,
    destructive: bool,
    on_confirm: ConfirmIntent,
}

#[derive(Debug, Clone)]
enum ConfirmIntent {
    DiscardAndAdd,
    DiscardAndSelect(String),
    DiscardAndEdit(String),
    DiscardAndSetDefault(String),
    DiscardAndCloseEditor,
    DeleteProfile(String),
    LogoutCodex,
    RevokeConnection(Box<ConnectionInfo>),
}

#[derive(Debug, Clone)]
struct RenameModal {
    scheme_id: String,
    is_draft: bool,
    original_name: String,
    input: String,
}

#[derive(Debug, Clone)]
struct CustomModelModal {
    input: String,
}

#[derive(Debug, Clone)]
struct ToastNotice {
    message: String,
    error: bool,
}

/// Asynchronous results delivered from background worker threads back to the UI.
enum AppEvent {
    Booted {
        backends: Vec<Value>,
        result: Result<Value, String>,
    },
    StatusSnapshot(Result<(Value, Vec<Value>), String>),
    UsageLoaded {
        generation: u64,
        result: Result<Vec<Value>, String>,
    },
    CatalogFetched {
        request_id: u64,
        source: (Option<String>, String, String),
        provider: String,
        result: Result<Vec<Value>, String>,
    },
    ProviderModelsFetched {
        source: (Option<String>, String, String),
        result: Result<Vec<String>, String>,
    },
    CodexLoginStarted(Result<String, String>),
    CodexLoginChecked(Result<Value, String>),
    CodexLoggedOut(Result<(), String>),
    EditorTested {
        scheme_id: Option<String>,
        creating: bool,
        ms: u64,
        result: Result<Value, String>,
    },
    SavedSchemeTested {
        scheme_id: String,
        ms: u64,
        result: Result<Value, String>,
    },
    EditorSaved {
        draft_id: Option<String>,
        saved_id: String,
        was_creating: bool,
        result: Result<Value, String>,
    },
    SimpleMutationDone {
        result: Result<(), String>,
        reload_usage: bool,
        error_is_scheme: bool,
    },
    PairPrepared(Result<Value, String>),
    PairApproved {
        pair_id: Option<String>,
        result: Result<Value, String>,
        retryable_status: Option<Value>,
    },
    PairStatusPolled {
        pair_id: Option<String>,
        result: Result<Value, String>,
    },
    ConnectionActionDone {
        action: String,
        title: String,
        result: Result<Value, String>,
    },
    PolicySaved {
        title: String,
        result: Result<Value, String>,
    },
    LiveTasksPolled {
        initial: bool,
        result: Result<Value, String>,
    },
    UpdateChecked {
        background: bool,
        data: Value,
    },
    UpdateInstallResult {
        next_state: String,
        message_toast: Option<(String, bool)>,
    },
    QuitFinished,
}

/// Top-level CPUI desktop application state.
pub struct AvoraApp {
    i18n: I18n,
    api: Option<NativeApi>,
    api_load_error: Option<String>,
    brand_bitmap: Option<Bitmap>,
    catalog: BackendCatalog,

    // Runtime & polling state
    kernel_ready: bool,
    kernel_error: Option<String>,
    kernel_details_open: bool,
    status: Option<Value>,
    adapters: Vec<Value>,
    pending_drafts: Vec<Value>,
    highlighted_id: Option<String>,
    refreshing: bool,
    busy: bool,
    recovery_dismissed: bool,
    dismissed_cleanup_warning: Option<String>,
    cleanup_details_modal: Option<String>,

    // Profile workspace state
    editor: ProfileEditorState,
    last_tests: HashMap<String, SchemeTest>,

    // Usage state
    usage_open: bool,
    usage_buckets: Vec<Value>,
    usage_updated: Option<DateTime<Local>>,
    usage_error: bool,
    usage_generation: u64,

    // Modals
    connections: ConnectionsUiState,
    live_tasks: LiveTasksUiState,
    live_tasks_polling: Arc<AtomicBool>,
    update_open: bool,
    update: UpdateState,
    confirm_modal: Option<ConfirmModal>,
    rename_modal: Option<RenameModal>,
    custom_model_modal: Option<CustomModelModal>,

    // Notifications & async plumbing
    toasts: Vec<ToastNotice>,
    event_tx: Sender<AppEvent>,
    event_rx: Receiver<AppEvent>,
    waker: Option<Waker>,
    last_status_poll: Instant,
    last_codex_poll: Instant,
    polling_pair: bool,
    boot_started: bool,

    // Tray & window lifecycle
    enable_tray: bool,
    tray: Option<SystemTray>,
    tray_attempted: bool,
    dock_icon_applied: bool,
    window_chrome_applied: bool,
    hide_requested: bool,
    quitting: bool,
    ready_to_quit: bool,
}

impl AvoraApp {
    /// Creates the production application backed by the dynamically loaded Go kernel.
    pub fn new(i18n: I18n) -> Self {
        match NativeApi::load_native(i18n) {
            Ok(api) => Self::with_api(i18n, Some(api), None, true),
            Err(err) => Self::with_api(i18n, None, Some(err), true),
        }
    }

    /// Creates an application backed by a custom transport (used in headless tests).
    pub fn with_transport(i18n: I18n, transport: Arc<dyn NativeTransport>) -> Self {
        Self::with_api(i18n, Some(NativeApi::new(transport, i18n)), None, false)
    }

    pub fn open_connections(&mut self) {
        self.connections.open = true;
    }

    pub fn open_usage(&mut self) {
        self.usage_open = true;
        self.load_usage();
    }

    pub fn open_live_tasks(&mut self) {
        self.start_live_tasks_poll();
    }

    pub fn open_highlighted_editor(&mut self) {
        if let Some(id) = self.highlighted_id.clone() {
            self.perform_edit_scheme(&id);
        }
    }

    fn with_api(
        i18n: I18n,
        api: Option<NativeApi>,
        api_load_error: Option<String>,
        enable_tray: bool,
    ) -> Self {
        let (event_tx, event_rx) = mpsc::channel();
        let brand_bitmap = Bitmap::from_png(BRAND_PNG).ok();
        let initial_error = api_load_error.clone();
        Self {
            i18n,
            api,
            api_load_error,
            brand_bitmap,
            catalog: BackendCatalog::default(),
            kernel_ready: false,
            kernel_error: initial_error,
            kernel_details_open: true,
            status: None,
            adapters: Vec::new(),
            pending_drafts: Vec::new(),
            highlighted_id: None,
            refreshing: false,
            busy: false,
            recovery_dismissed: false,
            dismissed_cleanup_warning: None,
            cleanup_details_modal: None,
            editor: ProfileEditorState::default(),
            last_tests: HashMap::new(),
            usage_open: false,
            usage_buckets: Vec::new(),
            usage_updated: None,
            usage_error: false,
            usage_generation: 0,
            connections: ConnectionsUiState::default(),
            live_tasks: LiveTasksUiState::default(),
            live_tasks_polling: Arc::new(AtomicBool::new(false)),
            update_open: false,
            update: UpdateState::default(),
            confirm_modal: None,
            rename_modal: None,
            custom_model_modal: None,
            toasts: Vec::new(),
            event_tx,
            event_rx,
            waker: None,
            last_status_poll: Instant::now() - Duration::from_secs(5),
            last_codex_poll: Instant::now(),
            polling_pair: false,
            boot_started: false,
            enable_tray,
            tray: None,
            tray_attempted: false,
            dock_icon_applied: false,
            window_chrome_applied: false,
            hide_requested: false,
            quitting: false,
            ready_to_quit: false,
        }
    }

    fn all_schemes(&self) -> Vec<Value> {
        let mut out = self.pending_drafts.clone();
        out.extend(self.adapters.iter().cloned());
        out
    }

    fn find_scheme(&self, id: &str) -> Option<Value> {
        self.pending_drafts
            .iter()
            .chain(self.adapters.iter())
            .find(|a| a.get("id").and_then(Value::as_str) == Some(id))
            .cloned()
    }

    fn pick_highlight(&mut self) {
        if let Some(hid) = &self.highlighted_id
            && self.find_scheme(hid).is_some()
        {
            return;
        }
        let schemes = self.all_schemes();
        if schemes.is_empty() {
            self.highlighted_id = None;
            return;
        }
        let picked = schemes
            .iter()
            .find(|s| s.get("is_default").and_then(Value::as_bool) == Some(true))
            .or_else(|| schemes.first());
        self.highlighted_id = picked
            .and_then(|s| s.get("id"))
            .and_then(Value::as_str)
            .map(ToString::to_string);
    }

    fn usage_by_scheme(&self) -> HashMap<String, i64> {
        let mut map = HashMap::new();
        for b in &self.usage_buckets {
            let id = b.get("adapter").and_then(Value::as_str).unwrap_or("");
            if self
                .adapters
                .iter()
                .any(|a| a.get("id").and_then(Value::as_str) == Some(id))
            {
                let total = b.get("total_tokens").and_then(Value::as_i64).unwrap_or(0);
                map.insert(id.to_string(), total);
            }
        }
        map
    }

    fn push_toast(&mut self, message: impl Into<String>, error: bool) {
        self.toasts.push(ToastNotice {
            message: message.into(),
            error,
        });
    }

    fn spawn_job(&self, job: impl FnOnce(NativeApi) -> AppEvent + Send + 'static) {
        let Some(api) = self.api.clone() else {
            return;
        };
        let tx = self.event_tx.clone();
        let waker = self.waker.clone();
        thread::spawn(move || {
            let ev = job(api);
            let _ = tx.send(ev);
            if let Some(w) = waker {
                w.wake();
            }
        });
    }

    fn spawn_plain(&self, job: impl FnOnce() -> AppEvent + Send + 'static) {
        let tx = self.event_tx.clone();
        let waker = self.waker.clone();
        thread::spawn(move || {
            let ev = job();
            let _ = tx.send(ev);
            if let Some(w) = waker {
                w.wake();
            }
        });
    }

    fn boot(&mut self) {
        self.boot_started = true;
        if self.api.is_none() {
            match NativeApi::load_native(self.i18n) {
                Ok(api) => {
                    self.api = Some(api);
                    self.api_load_error = None;
                }
                Err(err) => {
                    self.kernel_ready = false;
                    self.kernel_error = Some(err.clone());
                    self.api_load_error = Some(err);
                    return;
                }
            }
        }
        self.kernel_error = None;
        self.spawn_job(|api| {
            let backends = api.backends().unwrap_or_default();
            let result = api.start(None);
            AppEvent::Booted { backends, result }
        });
    }

    fn refresh(&mut self, force: bool) {
        if !self.kernel_ready || self.refreshing || (self.busy && !force) {
            return;
        }
        self.refreshing = true;
        self.last_status_poll = Instant::now();
        self.spawn_job(|api| {
            let res = (|| -> Result<(Value, Vec<Value>), String> {
                let s = api.status()?;
                let a = api.list_adapters()?;
                Ok((s, a))
            })();
            AppEvent::StatusSnapshot(res)
        });
    }

    fn load_usage(&mut self) {
        if !self.kernel_ready {
            return;
        }
        self.usage_generation += 1;
        let generation = self.usage_generation;
        self.spawn_job(move |api| AppEvent::UsageLoaded {
            generation,
            result: api.usage_stats(&["adapter"], 7),
        });
    }

    fn poll_pairing(&mut self) {
        if !self.kernel_ready
            || self.polling_pair
            || !self.connections.awaiting_code
            || self.connections.pair_user_code.is_none()
        {
            return;
        }
        self.polling_pair = true;
        let pair_id = self.connections.pair_id.clone();
        self.spawn_job(move |api| {
            let result = api.pair_status(pair_id.as_deref());
            AppEvent::PairStatusPolled { pair_id, result }
        });
    }

    fn stop_codex_login(&mut self) {
        if self.editor.login_pending {
            self.editor.login_pending = false;
            self.editor.login_url = None;
            if let Some(api) = self.api.clone() {
                thread::spawn(move || {
                    let _ = api.cancel_codex_login();
                });
            }
        }
    }

    fn start_live_tasks_poll(&mut self) {
        self.live_tasks.reset_for_open();
        self.live_tasks_polling.store(true, Ordering::SeqCst);
        self.schedule_live_tasks_poll(true);
    }

    fn stop_live_tasks_poll(&mut self) {
        self.live_tasks.open = false;
        self.live_tasks_polling.store(false, Ordering::SeqCst);
    }

    fn schedule_live_tasks_poll(&mut self, initial: bool) {
        if !self.live_tasks.open || !self.live_tasks_polling.load(Ordering::SeqCst) {
            return;
        }
        let after_seq = if initial { 0 } else { self.live_tasks.seq };
        let (offsets, thought_offsets, raw_offsets) = self.live_tasks.offsets();
        let active_flag = self.live_tasks_polling.clone();
        let backoff_ms = if self.live_tasks.poll_error.is_some() {
            let shift = self.live_tasks.poll_error_count.saturating_sub(1).min(4);
            (500u64 << shift).clamp(500, 5000)
        } else if initial {
            0
        } else {
            50
        };

        self.spawn_job(move |api| {
            if backoff_ms > 0 {
                thread::sleep(Duration::from_millis(backoff_ms));
            }
            if !active_flag.load(Ordering::SeqCst) {
                return AppEvent::LiveTasksPolled {
                    initial,
                    result: Ok(json!({ "changed": false })),
                };
            }
            let wait_ms = if !initial && api.is_real_native() {
                250
            } else {
                0
            };
            let result =
                api.live_tasks(after_seq, wait_ms, &offsets, &thought_offsets, &raw_offsets);
            AppEvent::LiveTasksPolled { initial, result }
        });
    }

    fn begin_graceful_quit(&mut self) {
        if self.quitting {
            return;
        }
        self.quitting = true;
        self.stop_live_tasks_poll();
        let Some(api) = self.api.clone() else {
            self.ready_to_quit = true;
            return;
        };
        let tx = self.event_tx.clone();
        let waker = self.waker.clone();
        // Bound kernel stop to 5s (matching AppTray.quitTimeout) so a hung
        // kernel cannot block process termination forever.
        thread::spawn(move || {
            let (done_tx, done_rx) = mpsc::channel();
            thread::spawn(move || {
                let _ = api.stop();
                let _ = done_tx.send(());
            });
            let _ = done_rx.recv_timeout(Duration::from_secs(5));
            let _ = tx.send(AppEvent::QuitFinished);
            if let Some(w) = waker {
                w.wake();
            }
        });
    }

    fn drain_events(&mut self) {
        while let Ok(ev) = self.event_rx.try_recv() {
            self.handle_event(ev);
        }
    }

    fn handle_event(&mut self, ev: AppEvent) {
        match ev {
            AppEvent::Booted { backends, result } => {
                if !backends.is_empty() {
                    self.catalog = BackendCatalog::from_json_list(&backends);
                }
                match result {
                    Ok(st) => {
                        self.kernel_ready = true;
                        self.kernel_error = None;
                        self.status = Some(st);
                        self.refresh(true);
                        self.load_usage();
                    }
                    Err(e) => {
                        self.kernel_ready = false;
                        self.kernel_error = Some(e);
                    }
                }
            }
            AppEvent::StatusSnapshot(res) => {
                self.refreshing = false;
                match res {
                    Ok((st, adapters)) => {
                        self.status = Some(st);
                        self.adapters = adapters;
                        if let Some(sid) = self.editor.selected_id.clone()
                            && self.find_scheme(&sid).is_none()
                        {
                            self.editor.selected_id = None;
                            self.editor.editor_open = false;
                        }
                        self.pick_highlight();
                    }
                    Err(_) => {
                        let mut next = self
                            .status
                            .as_ref()
                            .and_then(Value::as_object)
                            .cloned()
                            .unwrap_or_default();
                        next.insert("connected".into(), json!(false));
                        next.insert("stale".into(), json!(true));
                        self.status = Some(Value::Object(next));
                    }
                }
            }
            AppEvent::UsageLoaded { generation, result } => {
                if generation != self.usage_generation {
                    return;
                }
                match result {
                    Ok(buckets) => {
                        self.usage_buckets = buckets;
                        self.usage_error = false;
                        self.usage_updated = Some(Local::now());
                    }
                    Err(_) => {
                        self.usage_error = true;
                    }
                }
            }
            AppEvent::CatalogFetched {
                request_id,
                source,
                provider,
                result,
            } => {
                if request_id == self.editor.catalog_request {
                    if provider == "codex" {
                        self.editor.checking_codex = false;
                    } else {
                        self.editor.fetching_models = false;
                    }
                }
                let backend = self.editor.backend(&self.catalog, self.i18n);
                if request_id != self.editor.catalog_request
                    || source != self.editor.discovery_source(&backend)
                {
                    return;
                }
                match result {
                    Ok(data) => {
                        let catalog: Vec<ModelCapabilities> =
                            data.iter().map(ModelCapabilities::from_json).collect();
                        let ids: Vec<String> = catalog.iter().map(|m| m.id.clone()).collect();
                        self.editor.model_catalog = catalog;
                        self.editor.catalog_source = Some(source);
                        if self.editor.provider == "codex" {
                            self.editor.codex_models = ids;
                            self.editor.codex_connected = true;
                        } else {
                            self.editor.provider_models = ids;
                        }
                        let variant = self
                            .editor
                            .current_model_capabilities(&backend)
                            .and_then(|c| c.option(&self.editor.reasoning))
                            .map(|o| o.model.clone())
                            .unwrap_or_default();
                        if !variant.is_empty() && variant != self.editor.model {
                            self.editor.model = variant.clone();
                            self.editor.reasoning_model = variant;
                        }
                    }
                    Err(e) => {
                        self.editor.model_catalog.clear();
                        self.editor.catalog_source = None;
                        if self.editor.provider == "codex" {
                            self.editor.codex_connected = false;
                            self.editor.codex_models.clear();
                        } else {
                            self.editor.provider_models.clear();
                            self.editor.error = Some(self.i18n.fmt1(
                                "fetchModelsFailed",
                                "error",
                                scheme_hint(&e, self.i18n),
                            ));
                        }
                    }
                }
            }
            AppEvent::ProviderModelsFetched { source, result } => {
                self.editor.fetching_models = false;
                let backend = self.editor.backend(&self.catalog, self.i18n);
                if source != self.editor.discovery_source(&backend) {
                    return;
                }
                match result {
                    Ok(list) => {
                        let empty = list.is_empty();
                        self.editor.provider_models = list;
                        if empty {
                            self.editor.error = Some(self.i18n.t("noModelsReturned"));
                        }
                    }
                    Err(e) => {
                        self.editor.error = Some(self.i18n.fmt1(
                            "fetchModelsFailed",
                            "error",
                            scheme_hint(&e, self.i18n),
                        ));
                    }
                }
            }
            AppEvent::CodexLoginStarted(res) => {
                self.editor.working = false;
                match res {
                    Ok(url) => {
                        if !is_safe_external_url(&url) {
                            self.stop_codex_login();
                            self.editor.error = Some(self.i18n.t("loginBlocked"));
                            return;
                        }
                        self.editor.login_url = Some(url.clone());
                        self.editor.login_pending = true;
                        self.last_codex_poll = Instant::now();
                        if let Err(err) = open_url(&url, self.i18n) {
                            self.push_toast(err, true);
                        }
                    }
                    Err(e) => {
                        self.editor.error = Some(self.i18n.fmt1(
                            "loginStartError",
                            "error",
                            scheme_hint(&e, self.i18n),
                        ));
                    }
                }
            }
            AppEvent::CodexLoginChecked(res) => {
                self.editor.checking_codex = false;
                match res {
                    Ok(data) => {
                        if data.get("complete").and_then(Value::as_bool) == Some(true) {
                            self.editor.login_pending = false;
                            self.editor.login_url = None;
                            self.editor.codex_connected = true;
                            self.editor.codex_models = data
                                .get("models")
                                .and_then(Value::as_array)
                                .map(|arr| {
                                    arr.iter()
                                        .filter_map(Value::as_str)
                                        .map(ToString::to_string)
                                        .collect()
                                })
                                .unwrap_or_default();
                            self.fetch_models();
                        }
                    }
                    Err(e) => {
                        self.editor.error = Some(self.i18n.fmt1(
                            "loginCheckError",
                            "error",
                            scheme_hint(&e, self.i18n),
                        ));
                    }
                }
            }
            AppEvent::CodexLoggedOut(res) => {
                self.editor.working = false;
                match res {
                    Ok(()) => {
                        self.editor.codex_connected = false;
                        self.editor.codex_models.clear();
                        self.editor.model_catalog.clear();
                        self.editor.catalog_source = None;
                        self.editor.catalog_request = self.editor.catalog_request.wrapping_add(1);
                        self.editor.checking_codex = false;
                        self.editor.test_phase = None;
                    }
                    Err(e) => {
                        self.editor.error = Some(scheme_hint(&e, self.i18n));
                    }
                }
            }
            AppEvent::EditorTested {
                scheme_id,
                creating,
                ms,
                result,
            } => {
                if self.editor.selected_id != scheme_id {
                    return;
                }
                self.editor.working = false;
                match result {
                    Ok(r) => {
                        let rec = self.record_test(&r, ms);
                        if let (Some(id), false) = (scheme_id, creating) {
                            self.last_tests.insert(id, rec.clone());
                        }
                        self.editor.editor_test = Some(rec);
                        self.editor.test_phase = Some(TestPhase::Completed);
                    }
                    Err(e) => {
                        self.editor.test_phase = Some(TestPhase::Failed);
                        self.editor.editor_test = Some(SchemeTest {
                            ok: false,
                            ms,
                            at: Local::now(),
                            message: scheme_hint(&e, self.i18n),
                            models: Vec::new(),
                            limits: Map::new(),
                        });
                    }
                }
            }
            AppEvent::SavedSchemeTested {
                scheme_id,
                ms,
                result,
            } => {
                let rec = match result {
                    Ok(r) => self.record_test(&r, ms),
                    Err(e) => SchemeTest {
                        ok: false,
                        ms,
                        at: Local::now(),
                        message: scheme_hint(&e, self.i18n),
                        models: Vec::new(),
                        limits: Map::new(),
                    },
                };
                self.last_tests.insert(scheme_id, rec);
            }
            AppEvent::EditorSaved {
                draft_id,
                saved_id,
                was_creating,
                result,
            } => {
                self.editor.working = false;
                match result {
                    Ok(_) => {
                        if was_creating && let Some(did) = &draft_id {
                            self.pending_drafts
                                .retain(|item| item.get("id").and_then(Value::as_str) != Some(did));
                        }
                        self.editor.api_key.clear();
                        self.editor.selected_id = Some(saved_id.clone());
                        self.highlighted_id = Some(saved_id);
                        self.editor.dirty = false;
                        self.editor.editor_open = false;
                        self.refresh(true);
                        self.load_usage();
                    }
                    Err(e) => {
                        if self.editor.selected_id == draft_id {
                            self.editor.error =
                                Some(if clean_error(&e).contains("scheme name already exists") {
                                    self.i18n.t("nameTaken")
                                } else {
                                    self.i18n.fmt1(
                                        "saveFailed",
                                        "error",
                                        scheme_hint(&e, self.i18n),
                                    )
                                });
                        }
                    }
                }
            }
            AppEvent::SimpleMutationDone {
                result,
                reload_usage,
                error_is_scheme,
            } => match result {
                Ok(()) => {
                    self.refresh(true);
                    if reload_usage {
                        self.load_usage();
                    }
                }
                Err(e) => {
                    let msg = if error_is_scheme {
                        scheme_hint(&e, self.i18n)
                    } else {
                        kernel_error_hint(&clean_error(&e), self.i18n)
                            .map(|(_, m)| m)
                            .unwrap_or_else(|| self.i18n.t("localApiFailed"))
                    };
                    if self.editor.editor_open {
                        self.editor.error = Some(msg.clone());
                    }
                    self.push_toast(msg, true);
                }
            },
            AppEvent::PairPrepared(res) => {
                self.busy = false;
                match res {
                    Ok(p) => {
                        self.connections.pair_id = p
                            .get("pair_id")
                            .and_then(Value::as_str)
                            .map(ToString::to_string);
                        self.connections.consent = p.get("consent").cloned();
                        self.connections.consent_models = p
                            .get("available_models")
                            .and_then(Value::as_array)
                            .map(|arr| {
                                arr.iter()
                                    .filter_map(Value::as_str)
                                    .map(ToString::to_string)
                                    .collect()
                            })
                            .unwrap_or_default();
                        self.connections.consent_access = ModelAccess::new(&[], &[]);
                    }
                    Err(e) => {
                        self.push_toast(pairing_hint(&e, self.i18n), true);
                    }
                }
            }
            AppEvent::PairApproved {
                pair_id,
                result,
                retryable_status,
            } => {
                self.busy = false;
                if self.connections.pair_id != pair_id {
                    return;
                }
                match result {
                    Ok(p) => {
                        let exp = p
                            .get("expires_at")
                            .and_then(Value::as_str)
                            .and_then(|s| DateTime::parse_from_rfc3339(s).ok())
                            .map(|dt| dt.with_timezone(&Utc))
                            .or_else(|| {
                                p.get("expires_in")
                                    .and_then(Value::as_i64)
                                    .filter(|&n| n > 0)
                                    .map(|s| Utc::now() + chrono::Duration::seconds(s))
                            })
                            .unwrap_or_else(|| Utc::now() + chrono::Duration::minutes(10));
                        self.connections.consent = None;
                        self.connections.awaiting_code = true;
                        self.connections.pair_expires_at = Some(exp);
                        self.connections.pair_user_code = p
                            .get("user_code")
                            .and_then(Value::as_str)
                            .map(ToString::to_string);
                        self.connections.pair_link_url = p
                            .get("link_url")
                            .and_then(Value::as_str)
                            .map(ToString::to_string);
                    }
                    Err(_) => {
                        if approve_retryable(retryable_status.as_ref()) {
                            self.push_toast(self.i18n.t("approvalFailed"), true);
                        } else {
                            self.connections.consent = None;
                            self.connections.pair_id = None;
                            self.push_toast(self.i18n.t("pairRequestExpired"), true);
                        }
                    }
                }
            }
            AppEvent::PairStatusPolled { pair_id, result } => {
                self.polling_pair = false;
                if self.connections.pair_id != pair_id || !self.connections.awaiting_code {
                    return;
                }
                if let Ok(st) = result {
                    match st.get("state").and_then(Value::as_str).unwrap_or("") {
                        "paired" => {
                            self.connections.clear_pairing();
                            self.connections.adding = false;
                            self.refresh(true);
                            self.push_toast(self.i18n.t("pairingSucceeded"), false);
                        }
                        "failed" | "denied" => {
                            let state = st.get("state").and_then(Value::as_str).unwrap_or("");
                            let err = st.get("error").and_then(Value::as_str).unwrap_or("");
                            self.connections.clear_pairing();
                            let msg = if state == "denied" {
                                self.i18n.t("notAuthorized")
                            } else {
                                pairing_hint(err, self.i18n)
                            };
                            self.push_toast(msg, true);
                        }
                        "cancelled" | "idle" => {
                            self.connections.clear_pairing();
                        }
                        _ => {}
                    }
                }
            }
            AppEvent::ConnectionActionDone {
                action,
                title,
                result,
            } => {
                self.busy = false;
                match result {
                    Ok(r) => {
                        self.refresh(true);
                        if action == "connection_revoke" {
                            for (text, is_err) in revoke_outcome(&r, &title, self.i18n) {
                                self.push_toast(text, is_err);
                            }
                        } else if action == "connection_disconnect" {
                            self.push_toast(
                                self.i18n.fmt1("disconnectedFrom", "service", &title),
                                false,
                            );
                        } else {
                            self.push_toast(
                                self.i18n.fmt1("reconnectingTo", "service", &title),
                                false,
                            );
                        }
                    }
                    Err(e) => {
                        self.push_toast(self.i18n.fmt1("actionFailed", "error", e), true);
                    }
                }
            }
            AppEvent::PolicySaved { title, result } => {
                self.busy = false;
                match result {
                    Ok(_) => {
                        self.connections.policy_editor = None;
                        self.refresh(true);
                        self.push_toast(self.i18n.fmt1("modelsUpdated", "service", &title), false);
                    }
                    Err(e) => {
                        self.push_toast(self.i18n.fmt1("saveFailed", "error", e), true);
                    }
                }
            }
            AppEvent::LiveTasksPolled { initial, result } => {
                if !self.live_tasks.open {
                    return;
                }
                match result {
                    Ok(resp) => {
                        self.live_tasks.apply_poll_response(&resp, initial);
                    }
                    Err(e) => {
                        self.live_tasks.loading = false;
                        self.live_tasks.poll_error = Some(e);
                        self.live_tasks.poll_error_count =
                            self.live_tasks.poll_error_count.saturating_add(1);
                    }
                }
                self.schedule_live_tasks_poll(false);
            }
            AppEvent::UpdateChecked { background, data } => {
                self.update.working = false;
                let state = data
                    .get("state")
                    .and_then(Value::as_str)
                    .unwrap_or("untrusted")
                    .to_string();
                if state == "available" {
                    if let Some(candidate) =
                        data.get("candidate").and_then(UpdateCandidate::from_json)
                    {
                        if background && self.update.is_deferred_in_background(&candidate) {
                            self.update.state = "deferred".to_string();
                            self.update.candidate = None;
                        } else {
                            self.update.state = "available".to_string();
                            self.update.candidate = Some(candidate);
                        }
                    } else {
                        self.update.state = "untrusted".to_string();
                        self.update.candidate = None;
                    }
                } else {
                    self.update.state = state;
                    self.update.candidate = None;
                }
            }
            AppEvent::UpdateInstallResult {
                next_state,
                message_toast,
            } => {
                if next_state == "armed" {
                    self.ready_to_quit = true;
                    return;
                }
                self.update.working = false;
                self.update.handing_off = false;
                self.update.state = next_state;
                self.update.candidate = None;
                if let Some((msg, err)) = message_toast {
                    self.push_toast(msg, err);
                }
            }
            AppEvent::QuitFinished => {
                self.ready_to_quit = true;
            }
        }
    }

    fn record_test(&self, r: &Value, ms: u64) -> SchemeTest {
        let ok = r.get("health").and_then(Value::as_str) == Some("ready");
        let models: Vec<String> = r
            .get("models")
            .and_then(Value::as_array)
            .map(|arr| {
                arr.iter()
                    .filter_map(Value::as_str)
                    .map(ToString::to_string)
                    .collect()
            })
            .unwrap_or_default();
        let message = if ok {
            if models.is_empty() {
                self.i18n.t("modelReady")
            } else {
                self.i18n.fmt2(
                    "modelsFound",
                    "count",
                    models.len(),
                    "models",
                    models.join(&self.i18n.t("listSeparator")),
                )
            }
        } else if r.get("auth_state").and_then(Value::as_str) == Some("required") {
            self.i18n.t("signInRequired")
        } else {
            let err = r.get("error").and_then(Value::as_str).unwrap_or("");
            scheme_hint(err, self.i18n)
        };
        let limits = r
            .get("limits")
            .and_then(Value::as_object)
            .cloned()
            .unwrap_or_default();
        SchemeTest {
            ok,
            ms,
            at: Local::now(),
            message,
            models,
            limits,
        }
    }

    fn affected_connections(&self, scheme: &Value) -> Vec<String> {
        let ds = DesktopStatus::parse(self.status.as_ref(), self.i18n);
        let aid = scheme.get("id").and_then(Value::as_str).unwrap_or("");
        let models: Vec<&str> = scheme
            .get("models")
            .and_then(Value::as_array)
            .map(|arr| arr.iter().filter_map(Value::as_str).collect())
            .unwrap_or_default();
        ds.connections
            .iter()
            .filter(|c| models.iter().any(|m| c.allows(&format!("{aid}/{m}"))))
            .map(|c| c.title().to_string())
            .collect()
    }

    fn perform_add_scheme(&mut self) {
        self.stop_codex_login();
        let id = format!("draft_{}", Utc::now().timestamp_micros());
        let draft = json!({
            "id": id,
            "name": self.i18n.t("unnamedProfile"),
            "type": "codex_app_server",
            "provider": "codex",
            "models": [],
            "codex_bin": "codex",
            "enabled": true,
            "is_default": false,
            "draft": true,
        });
        self.pending_drafts.insert(0, draft.clone());
        self.highlighted_id = Some(id);
        self.editor
            .load_from_scheme(&draft, &self.catalog, self.i18n);
        let backend = self.editor.backend(&self.catalog, self.i18n);
        if backend.is_cli() {
            self.fetch_models();
        }
    }

    fn perform_select_scheme(&mut self, id: String) {
        self.stop_codex_login();
        self.highlighted_id = Some(id);
        self.editor.editor_open = false;
        self.editor.dirty = false;
        self.editor.selected_id = None;
    }

    fn perform_edit_scheme(&mut self, id: &str) {
        let Some(scheme) = self.find_scheme(id) else {
            return;
        };
        self.stop_codex_login();
        self.highlighted_id = Some(id.to_string());
        self.editor
            .load_from_scheme(&scheme, &self.catalog, self.i18n);
        let backend = self.editor.backend(&self.catalog, self.i18n);
        if backend.is_cli() {
            self.fetch_models();
        }
    }

    fn perform_set_default(&mut self, id: &str) {
        let Some(scheme) = self.find_scheme(id) else {
            return;
        };
        if scheme.get("is_default").and_then(Value::as_bool) == Some(true) {
            return;
        }
        if scheme.get("draft").and_then(Value::as_bool) == Some(true) {
            self.editor.error = Some(self.i18n.t("saveBeforeDefault"));
            return;
        }
        let mut changes = Map::new();
        changes.insert("is_default".into(), json!(true));
        let body = adapter_edit_body(&scheme, changes);
        self.spawn_job(move |api| AppEvent::SimpleMutationDone {
            result: api.update_adapter(body).map(|_| ()),
            reload_usage: false,
            error_is_scheme: true,
        });
    }

    fn perform_delete_profile(&mut self, id: &str) {
        let Some(scheme) = self.find_scheme(id) else {
            return;
        };
        if scheme.get("draft").and_then(Value::as_bool) == Some(true) {
            self.pending_drafts
                .retain(|item| item.get("id").and_then(Value::as_str) != Some(id));
            if self.editor.selected_id.as_deref() == Some(id) {
                self.stop_codex_login();
                self.editor.api_key.clear();
                self.editor.selected_id = None;
                self.editor.editor_open = false;
                self.editor.dirty = false;
            }
            if self.highlighted_id.as_deref() == Some(id) {
                self.highlighted_id = None;
            }
            self.pick_highlight();
            return;
        }
        if self.editor.selected_id.as_deref() == Some(id) {
            self.stop_codex_login();
            self.editor.api_key.clear();
            self.editor.selected_id = None;
            self.editor.editor_open = false;
            self.editor.dirty = false;
        }
        let id_owned = id.to_string();
        self.spawn_job(move |api| AppEvent::SimpleMutationDone {
            result: api.delete_adapter(&id_owned),
            reload_usage: true,
            error_is_scheme: true,
        });
    }

    fn fetch_models(&mut self) {
        let backend = self.editor.backend(&self.catalog, self.i18n);
        if backend.is_cli() {
            let source = self.editor.discovery_source(&backend);
            self.editor.catalog_request = self.editor.catalog_request.wrapping_add(1);
            let request_id = self.editor.catalog_request;
            let provider = self.editor.provider.clone();
            if provider == "codex" {
                self.editor.checking_codex = true;
            } else {
                self.editor.fetching_models = true;
            }
            self.editor.error = None;
            let mut payload = Map::new();
            payload.insert(
                "id".into(),
                json!(self.editor.selected_id.clone().unwrap_or_default()),
            );
            payload.insert("type".into(), json!(backend.backend_type));
            if provider == "codex" {
                payload.insert("codex_bin".into(), json!(self.editor.executable(&backend)));
            } else {
                payload.insert("executable".into(), json!(self.editor.executable(&backend)));
            }
            self.spawn_job(move |api| AppEvent::CatalogFetched {
                request_id,
                source,
                provider,
                result: api.provider_catalog(Value::Object(payload)),
            });
            return;
        }

        let selected = self
            .editor
            .selected_id
            .as_deref()
            .and_then(|id| self.find_scheme(id));
        if self.editor.base_url.trim().is_empty() {
            self.editor.error = Some(self.i18n.t("addressFirst"));
            return;
        }
        if self.editor.provider != "ollama"
            && self.editor.api_key.trim().is_empty()
            && !self.editor.has_reusable_key(selected.as_ref(), &backend)
        {
            self.editor.error = Some(self.i18n.t("keyFirst"));
            return;
        }
        self.editor.fetching_models = true;
        self.editor.error = None;
        let source = self.editor.discovery_source(&backend);
        let payload = json!({
            "id": self.editor.selected_id.clone().unwrap_or_default(),
            "type": backend.backend_type,
            "base_url": self.editor.base_url.trim(),
            "api_key": self.editor.api_key.trim(),
        });
        self.spawn_job(move |api| AppEvent::ProviderModelsFetched {
            source,
            result: api.provider_models(payload),
        });
    }

    fn handle_workspace_action(&mut self, action: WorkspaceAction) {
        match action {
            WorkspaceAction::AddScheme => {
                if self.editor.editor_open && self.editor.dirty {
                    self.open_discard_confirm(ConfirmIntent::DiscardAndAdd);
                } else {
                    self.perform_add_scheme();
                }
            }
            WorkspaceAction::SelectScheme(id) => {
                if self.highlighted_id.as_deref() == Some(id.as_str()) && !self.editor.editor_open {
                    return;
                }
                if self.editor.editor_open && self.editor.dirty {
                    self.open_discard_confirm(ConfirmIntent::DiscardAndSelect(id));
                } else {
                    self.perform_select_scheme(id);
                }
            }
            WorkspaceAction::EditScheme(id) => {
                if self.editor.editor_open
                    && self.editor.selected_id.as_deref() != Some(id.as_str())
                    && self.editor.dirty
                {
                    self.open_discard_confirm(ConfirmIntent::DiscardAndEdit(id));
                } else {
                    self.perform_edit_scheme(&id);
                }
            }
            WorkspaceAction::RenameScheme(id) => {
                if let Some(scheme) = self.find_scheme(&id) {
                    let current_name = scheme
                        .get("name")
                        .and_then(Value::as_str)
                        .filter(|s| !s.is_empty())
                        .unwrap_or(&id)
                        .to_string();
                    let is_draft = scheme.get("draft").and_then(Value::as_bool) == Some(true);
                    self.rename_modal = Some(RenameModal {
                        scheme_id: id,
                        is_draft,
                        original_name: current_name.clone(),
                        input: current_name,
                    });
                }
            }
            WorkspaceAction::SetDefaultScheme(id) => {
                if self.editor.editor_open && self.editor.dirty {
                    self.open_discard_confirm(ConfirmIntent::DiscardAndSetDefault(id));
                } else {
                    self.perform_set_default(&id);
                }
            }
            WorkspaceAction::TestSavedScheme(id) => {
                if let Some(scheme) = self.find_scheme(&id) {
                    if scheme.get("draft").and_then(Value::as_bool) == Some(true) {
                        self.perform_edit_scheme(&id);
                        return;
                    }
                    let body = adapter_edit_body(&scheme, Map::new());
                    let sid = id.clone();
                    self.spawn_job(move |api| {
                        let start = Instant::now();
                        let result = api.test_adapter(body);
                        AppEvent::SavedSchemeTested {
                            scheme_id: sid,
                            ms: start.elapsed().as_millis() as u64,
                            result,
                        }
                    });
                }
            }
            WorkspaceAction::DeleteScheme(id) => {
                if let Some(scheme) = self.find_scheme(&id) {
                    let name = scheme
                        .get("name")
                        .and_then(Value::as_str)
                        .filter(|s| !s.is_empty())
                        .unwrap_or(&id)
                        .to_string();
                    let affected = self.affected_connections(&scheme);
                    let impact = if affected.is_empty() {
                        self.i18n.t("noGrants")
                    } else {
                        self.i18n.fmt2(
                            "loseAccess",
                            "count",
                            affected.len(),
                            "services",
                            affected.join(&self.i18n.t("listSeparator")),
                        )
                    };
                    let msg = format!(
                        "{}\n\n{impact}",
                        self.i18n.fmt1("deleteProfileQuestion", "name", &name)
                    );
                    self.confirm_modal = Some(ConfirmModal {
                        title: self.i18n.t("deleteProfile"),
                        message: msg,
                        action_label: self.i18n.t("deleteProfile"),
                        destructive: true,
                        on_confirm: ConfirmIntent::DeleteProfile(id),
                    });
                }
            }
            WorkspaceAction::ChangeProvider(next) => {
                self.stop_codex_login();
                self.editor.change_provider(&next, &self.catalog, self.i18n);
                if next == "codex" {
                    self.fetch_models();
                }
            }
            WorkspaceAction::FetchModels => self.fetch_models(),
            WorkspaceAction::OpenCustomModel => {
                self.custom_model_modal = Some(CustomModelModal {
                    input: self.editor.model.clone(),
                });
            }
            WorkspaceAction::ConnectCodex => {
                self.editor.working = true;
                self.editor.error = None;
                let path = {
                    let p = self.editor.cli_path.trim();
                    if p.is_empty() {
                        "codex".to_string()
                    } else {
                        p.to_string()
                    }
                };
                self.spawn_job(move |api| {
                    AppEvent::CodexLoginStarted(api.start_codex_login(&path))
                });
            }
            WorkspaceAction::CheckCodexLogin => {
                if !self.editor.login_pending || self.editor.checking_codex {
                    return;
                }
                self.editor.checking_codex = true;
                self.last_codex_poll = Instant::now();
                self.spawn_job(|api| AppEvent::CodexLoginChecked(api.check_codex_login()));
            }
            WorkspaceAction::CancelCodexLogin => {
                self.stop_codex_login();
            }
            WorkspaceAction::LogoutCodex => {
                let backend = self.editor.backend(&self.catalog, self.i18n);
                self.confirm_modal = Some(ConfirmModal {
                    title: self
                        .i18n
                        .fmt1("disconnectProvider", "provider", &backend.label),
                    message: self.i18n.t("signOutWarning"),
                    action_label: self.i18n.t("disconnectAction"),
                    destructive: true,
                    on_confirm: ConfirmIntent::LogoutCodex,
                });
            }
            WorkspaceAction::TestEditor => {
                let backend = self.editor.backend(&self.catalog, self.i18n);
                let selected = self
                    .editor
                    .selected_id
                    .as_deref()
                    .and_then(|id| self.find_scheme(id));
                if let Some(issue) =
                    self.editor
                        .validate(&self.adapters, selected.as_ref(), &backend, self.i18n)
                {
                    self.editor.error = Some(issue);
                    return;
                }
                self.editor.working = true;
                self.editor.error = None;
                self.editor.test_phase = Some(TestPhase::Testing);
                let draft = self.editor.build_body(selected.as_ref(), &backend);
                let scheme_id = self.editor.selected_id.clone();
                let creating = self.editor.creating;
                self.spawn_job(move |api| {
                    let start = Instant::now();
                    let result = api.test_adapter(draft);
                    AppEvent::EditorTested {
                        scheme_id,
                        creating,
                        ms: start.elapsed().as_millis() as u64,
                        result,
                    }
                });
            }
            WorkspaceAction::SaveEditor => {
                let backend = self.editor.backend(&self.catalog, self.i18n);
                let selected = self
                    .editor
                    .selected_id
                    .as_deref()
                    .and_then(|id| self.find_scheme(id));
                if let Some(issue) =
                    self.editor
                        .validate(&self.adapters, selected.as_ref(), &backend, self.i18n)
                {
                    self.editor.error = Some(issue);
                    return;
                }
                self.editor.working = true;
                self.editor.error = None;
                let draft = self.editor.build_body(selected.as_ref(), &backend);
                let saved_id = draft
                    .get("id")
                    .and_then(Value::as_str)
                    .unwrap_or("")
                    .to_string();
                let draft_id = self.editor.selected_id.clone();
                let was_creating = self.editor.creating;
                self.spawn_job(move |api| {
                    let result = if was_creating {
                        api.create_adapter(draft)
                    } else {
                        api.update_adapter(draft)
                    };
                    AppEvent::EditorSaved {
                        draft_id,
                        saved_id,
                        was_creating,
                        result,
                    }
                });
            }
            WorkspaceAction::CloseEditor => {
                if self.editor.dirty {
                    self.open_discard_confirm(ConfirmIntent::DiscardAndCloseEditor);
                } else {
                    self.stop_codex_login();
                    self.editor.api_key.clear();
                    self.editor.editor_open = false;
                    self.editor.dirty = false;
                }
            }
        }
    }

    fn open_discard_confirm(&mut self, intent: ConfirmIntent) {
        self.confirm_modal = Some(ConfirmModal {
            title: self.i18n.t("discardQuestion"),
            message: self.i18n.t("unsavedChanges"),
            action_label: self.i18n.t("discard"),
            destructive: false,
            on_confirm: intent,
        });
    }

    fn execute_confirm(&mut self, intent: ConfirmIntent) {
        match intent {
            ConfirmIntent::DiscardAndAdd => self.perform_add_scheme(),
            ConfirmIntent::DiscardAndSelect(id) => self.perform_select_scheme(id),
            ConfirmIntent::DiscardAndEdit(id) => self.perform_edit_scheme(&id),
            ConfirmIntent::DiscardAndSetDefault(id) => {
                self.editor.dirty = false;
                self.perform_set_default(&id);
            }
            ConfirmIntent::DiscardAndCloseEditor => {
                self.stop_codex_login();
                self.editor.api_key.clear();
                self.editor.dirty = false;
                self.editor.editor_open = false;
            }
            ConfirmIntent::DeleteProfile(id) => self.perform_delete_profile(&id),
            ConfirmIntent::LogoutCodex => {
                self.editor.working = true;
                let path = {
                    let p = self.editor.cli_path.trim();
                    if p.is_empty() {
                        "codex".to_string()
                    } else {
                        p.to_string()
                    }
                };
                self.spawn_job(move |api| AppEvent::CodexLoggedOut(api.logout_codex(&path)));
            }
            ConfirmIntent::RevokeConnection(c) => {
                self.run_connection_action(*c, "connection_revoke");
            }
        }
    }

    fn run_connection_action(&mut self, c: ConnectionInfo, action: &str) {
        self.busy = true;
        let action_owned = action.to_string();
        let title = c.title().to_string();
        let cid = c.id.clone();
        self.spawn_job(move |api| AppEvent::ConnectionActionDone {
            result: api.connection_action(&action_owned, &cid),
            action: action_owned,
            title,
        });
    }

    fn handle_connections_action(&mut self, action: ConnectionsAction) {
        match action {
            ConnectionsAction::Close => {
                self.connections.open = false;
                self.connections.policy_editor = None;
            }
            ConnectionsAction::DismissRecovery => {
                self.recovery_dismissed = true;
                self.spawn_job(|api| AppEvent::SimpleMutationDone {
                    result: api.ack_adapter_recovery(),
                    reload_usage: false,
                    error_is_scheme: false,
                });
            }
            ConnectionsAction::PrepareConnection => {
                let url = self.connections.remote_url.trim().to_string();
                if url.is_empty() {
                    self.push_toast(self.i18n.t("enterServiceAddress"), true);
                    return;
                }
                self.busy = true;
                self.spawn_job(move |api| AppEvent::PairPrepared(api.pair_prepare(&url)));
            }
            ConnectionsAction::ApproveConsent => {
                self.busy = true;
                let pair_id = self.connections.pair_id.clone();
                let allow = self.connections.consent_access.allow();
                self.spawn_job(move |api| {
                    let result = api.pair_approve(pair_id.as_deref(), &allow, 0);
                    let retryable_status = if result.is_err() {
                        api.pair_status(pair_id.as_deref()).ok()
                    } else {
                        None
                    };
                    AppEvent::PairApproved {
                        pair_id,
                        result,
                        retryable_status,
                    }
                });
            }
            ConnectionsAction::DenyConsent => {
                let pair_id = self.connections.pair_id.clone();
                self.connections.clear_pairing();
                self.push_toast(self.i18n.t("connectionDenied"), false);
                if let Some(api) = self.api.clone() {
                    thread::spawn(move || {
                        let _ = api.pair_deny(pair_id.as_deref());
                    });
                }
            }
            ConnectionsAction::CancelPairing => {
                let pair_id = self.connections.pair_id.clone();
                self.connections.clear_pairing();
                if let Some(api) = self.api.clone() {
                    thread::spawn(move || {
                        let _ = api.pair_cancel(pair_id.as_deref());
                    });
                }
            }
            ConnectionsAction::OpenApprovalUrl(url) => {
                if let Err(e) = open_url(&url, self.i18n) {
                    self.push_toast(e, true);
                }
            }
            ConnectionsAction::CopyPairingCode(_) => {
                self.push_toast(self.i18n.t("codeCopied"), false);
            }
            ConnectionsAction::Refresh => {
                self.refresh(true);
            }
            ConnectionsAction::StartAdd => {
                self.connections.adding = true;
                self.connections.remote_url.clear();
            }
            ConnectionsAction::BackToList => {
                self.connections.adding = false;
            }
            ConnectionsAction::ToggleConnection(c) => {
                let act = if c.paused {
                    "connection_connect"
                } else {
                    "connection_disconnect"
                };
                self.run_connection_action(c, act);
            }
            ConnectionsAction::RevokeConnection(c) => {
                let title = c.title().to_string();
                self.confirm_modal = Some(ConfirmModal {
                    title: self.i18n.t("revokeConnection"),
                    message: self.i18n.fmt1("revokeWarning", "service", &title),
                    action_label: self.i18n.t("revoke"),
                    destructive: true,
                    on_confirm: ConfirmIntent::RevokeConnection(Box::new(c)),
                });
            }
            ConnectionsAction::EditModels(c) => {
                self.connections.policy_editor = Some(PolicyEditorModal::for_connection(
                    &c,
                    &self.adapters,
                    &self.catalog,
                    self.i18n,
                ));
            }
            ConnectionsAction::SavePolicy {
                connection_id,
                connection_title,
                allow,
            } => {
                self.busy = true;
                self.spawn_job(move |api| AppEvent::PolicySaved {
                    title: connection_title,
                    result: api.set_connection_policy(&connection_id, Some(&allow), None),
                });
            }
            ConnectionsAction::ClosePolicy => {
                self.connections.policy_editor = None;
            }
        }
    }

    fn start_update_check(&mut self, background: bool) {
        if self.update.working {
            return;
        }
        self.update.receipt = false;
        self.update.working = true;
        self.update.candidate = None;
        self.update.state = "checking".to_string();
        self.spawn_plain(move || AppEvent::UpdateChecked {
            background,
            data: run_updater_helper(&["check"]),
        });
    }

    fn start_update_install(&mut self, wait_idle: bool) {
        if !self.update.available() {
            return;
        }
        if !self.kernel_ready
            || self.busy
            || self.connections.awaiting_code
            || self.connections.consent.is_some()
            || self.quitting
        {
            self.update.candidate = None;
            self.update.state = "busy".to_string();
            return;
        }
        let Some(candidate) = self.update.candidate.clone() else {
            return;
        };
        let Some(api) = self.api.clone() else {
            return;
        };
        self.update.working = true;
        self.update.state = if wait_idle {
            "waiting".to_string()
        } else {
            "download".to_string()
        };
        let i18n = self.i18n;
        self.spawn_plain(move || {
            let dl = run_updater_helper(&["download", "--id", &candidate.id]);
            if dl.get("state").and_then(Value::as_str) != Some("downloaded") {
                let st = dl
                    .get("state")
                    .and_then(Value::as_str)
                    .unwrap_or("failed")
                    .to_string();
                return AppEvent::UpdateInstallResult {
                    next_state: st,
                    message_toast: None,
                };
            }
            if wait_idle {
                let mut idle_secs = 0u32;
                while idle_secs < 15 {
                    let running = api
                        .status()
                        .ok()
                        .and_then(|s| s.get("running_tasks").and_then(Value::as_i64))
                        .unwrap_or(1);
                    if running == 0 {
                        idle_secs += 1;
                    } else {
                        idle_secs = 0;
                    }
                    thread::sleep(Duration::from_secs(1));
                }
            }
            let tx_id = format!("{:032x}", Utc::now().timestamp_nanos_opt().unwrap_or(1));
            let _ = api.update_kernel("prepare_update", &tx_id);
            let stopped = api.update_kernel("commit_update_stop", &tx_id);
            if stopped
                .ok()
                .and_then(|v| v.get("ready").and_then(Value::as_bool))
                != Some(true)
            {
                let _ = api.update_kernel("cancel_update", &tx_id);
                return AppEvent::UpdateInstallResult {
                    next_state: "failed".to_string(),
                    message_toast: Some((i18n.t("updateFailed"), true)),
                };
            }
            let pid = std::process::id().to_string();
            let handoff = run_updater_helper(&[
                "handoff",
                "--id",
                &candidate.id,
                "--transaction",
                &tx_id,
                "--pid",
                &pid,
            ]);
            let next_state = handoff
                .get("state")
                .and_then(Value::as_str)
                .unwrap_or("installing")
                .to_string();
            AppEvent::UpdateInstallResult {
                next_state,
                message_toast: None,
            }
        });
    }

    fn render_helper_modals(&mut self, ui: &mut Ui<'_>, t: AppTokens) {
        // Key cleanup details modal
        if let Some(warning) = self.cleanup_details_modal.clone() {
            let mut close = false;
            let dismissed = modal_frame(
                ui,
                t,
                self.i18n,
                &self.i18n.t("keyCleanupIncomplete"),
                None,
                520.0,
                true,
                true,
                |ui| {
                    ui.column().w_fill().gap(12).children(|ui| {
                        ui.text(self.i18n.t("keyCleanupRetry"))
                            .text_size(13)
                            .text_color(t.fg);
                        ui.container(Style::column().w_fill().p(12).bg(t.muted_bg).rounded(8))
                            .children(|ui| {
                                ui.text(&warning)
                                    .text_size(12)
                                    .mono()
                                    .text_color(t.fg2)
                                    .selectable();
                            });
                    });
                },
                Some(|ui: &mut Ui<'_>| {
                    ui.spacer();
                    if ui.button(self.i18n.t("gotIt")).primary().clicked() {
                        close = true;
                    }
                }),
            );
            if dismissed || close {
                self.cleanup_details_modal = None;
            }
        }

        // Rename profile modal
        if let Some(mut modal) = self.rename_modal.take() {
            let mut body_confirm = false;
            let mut footer_confirm = false;
            let mut cancel = false;
            let closed = modal_frame(
                ui,
                t,
                self.i18n,
                &self.i18n.t("renameProfile"),
                None,
                420.0,
                true,
                true,
                |ui| {
                    ui.column().w_fill().gap(6).children(|ui| {
                        let resp = ui
                            .text_input(&mut modal.input)
                            .w_fill()
                            .autofocus()
                            .response();
                        if resp.submitted() {
                            body_confirm = true;
                        }
                        ui.text(self.i18n.t("uniqueName"))
                            .text_size(12)
                            .text_color(t.fg3);
                    });
                },
                Some(|ui: &mut Ui<'_>| {
                    ui.spacer();
                    if ui.button(self.i18n.t("cancel")).outline().clicked() {
                        cancel = true;
                    }
                    if ui.button(self.i18n.t("ok")).primary().clicked() {
                        footer_confirm = true;
                    }
                }),
            );
            let confirm = body_confirm || footer_confirm;
            if confirm {
                let next = modal.input.trim().to_string();
                if !next.is_empty() && next != modal.original_name {
                    let except = if modal.is_draft {
                        None
                    } else {
                        Some(modal.scheme_id.as_str())
                    };
                    if let Some(dup) = scheme_name_error(&next, &self.adapters, except, self.i18n) {
                        self.editor.error = Some(dup.clone());
                        self.push_toast(dup, true);
                    } else if modal.is_draft {
                        if let Some(item) = self
                            .pending_drafts
                            .iter_mut()
                            .find(|d| d.get("id").and_then(Value::as_str) == Some(&modal.scheme_id))
                            && let Some(obj) = item.as_object_mut()
                        {
                            obj.insert("name".into(), json!(next));
                            obj.insert("name_custom".into(), json!(true));
                        }
                        if self.editor.selected_id.as_deref() == Some(&modal.scheme_id) {
                            self.editor.name = next;
                            self.editor.name_assigned = true;
                        }
                    } else if let Some(scheme) = self.find_scheme(&modal.scheme_id) {
                        let mut patch = Map::new();
                        patch.insert("name".into(), json!(next));
                        let body = adapter_edit_body(&scheme, patch);
                        self.spawn_job(move |api| AppEvent::SimpleMutationDone {
                            result: api.update_adapter(body).map(|_| ()),
                            reload_usage: false,
                            error_is_scheme: true,
                        });
                    }
                }
            } else if !cancel && !closed {
                self.rename_modal = Some(modal);
            }
        }

        // Custom model ID modal
        if let Some(mut modal) = self.custom_model_modal.take() {
            let mut body_confirm = false;
            let mut footer_confirm = false;
            let mut cancel = false;
            let closed = modal_frame(
                ui,
                t,
                self.i18n,
                &self.i18n.t("customModel"),
                None,
                420.0,
                true,
                true,
                |ui| {
                    let resp = ui
                        .text_input(&mut modal.input)
                        .placeholder(self.i18n.t("providerModelId"))
                        .w_fill()
                        .autofocus()
                        .response();
                    if resp.submitted() {
                        body_confirm = true;
                    }
                },
                Some(|ui: &mut Ui<'_>| {
                    ui.spacer();
                    if ui.button(self.i18n.t("cancel")).outline().clicked() {
                        cancel = true;
                    }
                    if ui.button(self.i18n.t("ok")).primary().clicked() {
                        footer_confirm = true;
                    }
                }),
            );
            let confirm = body_confirm || footer_confirm;
            if confirm {
                let trimmed = modal.input.trim().to_string();
                let backend = self.editor.backend(&self.catalog, self.i18n);
                self.editor.model = trimmed;
                self.editor.fill_name_from_model(&self.adapters, &backend);
                self.editor.mark_dirty();
            } else if !cancel && !closed {
                self.custom_model_modal = Some(modal);
            }
        }

        // Generic confirmation modal (discard / delete / sign out / revoke)
        if let Some(modal) = self.confirm_modal.take() {
            let mut confirmed = false;
            let mut cancelled = false;
            let closed = modal_frame(
                ui,
                t,
                self.i18n,
                &modal.title,
                None,
                440.0,
                true,
                true,
                |ui| {
                    if modal.destructive {
                        ui.row().w_fill().gap(14).items_start().children(|ui| {
                            icon_tile(ui, t, IconName::Trash, 40.0, Some(UiTone::Danger));
                            ui.column().w(Sizing::FILL).children(|ui| {
                                ui.text(&modal.message)
                                    .text_size(13)
                                    .line_height(20)
                                    .text_color(t.fg);
                            });
                        });
                    } else {
                        ui.text(&modal.message)
                            .text_size(13)
                            .line_height(20)
                            .text_color(t.fg);
                    }
                },
                Some(|ui: &mut Ui<'_>| {
                    ui.spacer();
                    if ui.button(self.i18n.t("cancel")).outline().clicked() {
                        cancelled = true;
                    }
                    let btn = ui.button(&modal.action_label);
                    let clicked = if modal.destructive {
                        btn.danger().clicked()
                    } else {
                        btn.primary().clicked()
                    };
                    if clicked {
                        confirmed = true;
                    }
                }),
            );
            if confirmed {
                self.execute_confirm(modal.on_confirm);
            } else if !cancelled && !closed {
                self.confirm_modal = Some(modal);
            }
        }
    }

    fn flush_toasts(&mut self, ui: &mut Ui<'_>) {
        for notice in self.toasts.drain(..) {
            if notice.error {
                ui.toast(&notice.message).danger();
            } else {
                ui.toast(&notice.message).success();
            }
        }
    }
}

impl Drop for AvoraApp {
    fn drop(&mut self) {
        self.live_tasks_polling.store(false, Ordering::SeqCst);
    }
}

impl App for AvoraApp {
    fn close_requested(&mut self, window: Window) -> bool {
        if window == Window::MAIN && self.enable_tray && !self.ready_to_quit {
            self.hide_requested = true;
            return false;
        }
        true
    }

    fn update(&mut self, app: &mut AppControl<'_>) {
        if self.waker.is_none() {
            self.waker = Some(app.waker());
        }
        if self.enable_tray && !self.tray_attempted {
            self.tray_attempted = true;
            if let Ok(tray) = SystemTray::init(self.i18n, app.waker()) {
                self.tray = Some(tray);
            }
        }
        if self.enable_tray && !self.dock_icon_applied {
            self.dock_icon_applied = true;
            apply_macos_dock_icon(DOCK_ICON_PNG);
        }
        if !self.boot_started {
            self.boot();
        }

        self.drain_events();

        if self.ready_to_quit {
            app.quit();
            return;
        }

        if std::mem::take(&mut self.hide_requested) {
            app.hide_window(Window::MAIN);
            set_macos_dock_visible(false, DOCK_ICON_PNG);
        }

        if app.reopened() {
            set_macos_dock_visible(true, DOCK_ICON_PNG);
            app.focus_window(Window::MAIN);
        }

        let tray_cmds: Vec<TrayCommand> = self
            .tray
            .as_ref()
            .map(SystemTray::poll_commands)
            .unwrap_or_default();
        for cmd in tray_cmds {
            match cmd {
                TrayCommand::ShowSettings => {
                    set_macos_dock_visible(true, DOCK_ICON_PNG);
                    app.focus_window(Window::MAIN);
                }
                TrayCommand::CheckUpdate => {
                    set_macos_dock_visible(true, DOCK_ICON_PNG);
                    app.focus_window(Window::MAIN);
                    self.update_open = true;
                    if !self.update.working && !self.update.has_update() && !self.update.receipt {
                        self.start_update_check(false);
                    }
                }
                TrayCommand::Quit => {
                    self.begin_graceful_quit();
                }
            }
        }

        if !self.enable_tray && app.windows().is_empty() {
            app.quit();
        }
    }

    fn ui(&mut self, ui: &mut Ui<'_>) {
        if self.waker.is_none() {
            self.waker = Some(ui.waker());
        }
        if self.enable_tray && !self.window_chrome_applied {
            self.window_chrome_applied = true;
            hide_macos_window_titles();
        }
        if !self.boot_started {
            self.boot();
        }
        self.drain_events();
        self.flush_toasts(ui);

        // Periodic background polling (non-blocking)
        if self.kernel_ready && !self.update.handing_off {
            if self.last_status_poll.elapsed() >= Duration::from_secs(2) {
                self.refresh(false);
                self.poll_pairing();
            }
            if self.editor.login_pending && self.last_codex_poll.elapsed() >= Duration::from_secs(3)
            {
                self.last_codex_poll = Instant::now();
                if !self.editor.checking_codex {
                    self.editor.checking_codex = true;
                    self.spawn_job(|api| AppEvent::CodexLoginChecked(api.check_codex_login()));
                }
            }
            let repaint_interval = if self.connections.awaiting_code
                || (self.live_tasks.open && self.live_tasks.has_running())
            {
                Duration::from_secs(1)
            } else {
                Duration::from_secs(2)
            };
            ui.request_repaint_after(repaint_interval);
        }

        let theme = ui.theme();
        let t = AppTokens::from_theme(&theme);
        let ds = DesktopStatus::parse(self.status.as_ref(), self.i18n);

        ui.container(Style::stack().fill().bg(t.bg)).children(|ui| {
            // Base shell: optional cleanup banner + main body (workspace or kernel error)
            ui.container(Style::column().fill()).children(|ui| {
                if let Some(banner_act) = cleanup_warning_banner(
                    ui,
                    t,
                    self.i18n,
                    &ds,
                    self.dismissed_cleanup_warning.as_deref(),
                ) {
                    match banner_act {
                        WarningBannerAction::ViewDetails(w) => {
                            self.cleanup_details_modal = Some(w);
                        }
                        WarningBannerAction::Dismiss(w) => {
                            self.dismissed_cleanup_warning = Some(w);
                        }
                    }
                }

                if self.kernel_ready {
                    let schemes = self.all_schemes();
                    let usage_map = self.usage_by_scheme();
                    let mut ws_action = None;
                    let mut bar_action = None;

                    ui.container(Style::column().w_fill().h(cpui::Sizing::FILL))
                        .children(|ui| {
                            ui.container(Style::row().w_fill().h(cpui::Sizing::FILL))
                                .children(|ui| {
                                    ws_action = render_workspace(
                                        ui,
                                        t,
                                        self.i18n,
                                        self.brand_bitmap.as_ref(),
                                        &self.catalog,
                                        &schemes,
                                        &self.adapters,
                                        self.highlighted_id.as_deref(),
                                        &usage_map,
                                        self.usage_error,
                                        &self.last_tests,
                                        &mut self.editor,
                                    );
                                });

                            bar_action = bottom_status_bar(
                                ui,
                                t,
                                self.i18n,
                                self.status.as_ref(),
                                self.update.has_update() || self.update.receipt,
                            );
                        });

                    if let Some(a) = ws_action {
                        self.handle_workspace_action(a);
                    }
                    if let Some(a) = bar_action {
                        match a {
                            StatusBarAction::OpenConnections => {
                                self.connections.open = true;
                            }
                            StatusBarAction::OpenLiveTasks => {
                                self.start_live_tasks_poll();
                            }
                            StatusBarAction::OpenUsage => {
                                self.usage_open = true;
                                self.load_usage();
                            }
                            StatusBarAction::OpenUpdate => {
                                self.update_open = true;
                                if !self.update.working
                                    && !self.update.has_update()
                                    && !self.update.receipt
                                {
                                    self.start_update_check(false);
                                }
                            }
                        }
                    }
                } else {
                    let err_text = self
                        .kernel_error
                        .clone()
                        .unwrap_or_else(|| self.i18n.t("kernelStartFailed"));
                    if let Some(err_act) = kernel_error_page(
                        ui,
                        t,
                        self.i18n,
                        &err_text,
                        &mut self.kernel_details_open,
                    ) {
                        match err_act {
                            KernelErrorAction::Copy(_) => {
                                self.push_toast(self.i18n.t("copied"), false);
                            }
                            KernelErrorAction::OpenDataDir => {
                                if let Err(e) = open_directory(&data_dir_path(), self.i18n) {
                                    self.push_toast(e, true);
                                }
                            }
                            KernelErrorAction::Retry => self.boot(),
                        }
                    }
                }
            });

            // Top-level modals layered inside the root Stack
            if let Some(conn_act) = render_connections_modal(
                ui,
                t,
                self.i18n,
                self.status.as_ref(),
                &self.adapters,
                &self.catalog,
                self.busy,
                self.recovery_dismissed,
                &mut self.connections,
            ) {
                self.handle_connections_action(conn_act);
            }

            if let Some(usage_act) = render_usage_modal(
                ui,
                t,
                self.i18n,
                self.usage_open,
                &self.usage_buckets,
                &self.adapters,
                self.usage_updated,
                self.usage_error,
            ) {
                match usage_act {
                    UsageAction::Close => self.usage_open = false,
                    UsageAction::Retry => self.load_usage(),
                }
            }

            if render_live_tasks_modal(ui, t, self.i18n, &mut self.live_tasks) {
                self.stop_live_tasks_poll();
            }

            if let Some(upd_act) =
                render_update_modal(ui, t, self.i18n, self.update_open, &self.update)
            {
                match upd_act {
                    UpdateAction::Close => self.update_open = false,
                    UpdateAction::Check => self.start_update_check(false),
                    UpdateAction::ToggleAuto => self.update.toggle_automatic(),
                    UpdateAction::DismissLater => {
                        self.update.dismiss(false);
                        self.update_open = false;
                    }
                    UpdateAction::DismissSkip => {
                        self.update.dismiss(true);
                        self.update_open = false;
                    }
                    UpdateAction::InstallNow => self.start_update_install(false),
                    UpdateAction::InstallWhenIdle => self.start_update_install(true),
                }
            }

            self.render_helper_modals(ui, t);
        });
    }
}
