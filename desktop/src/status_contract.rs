use std::collections::{BTreeSet, HashMap, HashSet};

use serde_json::{Map, Value};

use crate::backend_catalog::BackendCatalog;
use crate::i18n::I18n;

/// Colour level shared by the status bar pill, connection badges and dialog summary.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum StatusLevel {
    Ok,
    Warn,
    Error,
    Off,
}

/// One paired SaaS gateway binding reported by `status.connections[]`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ConnectionInfo {
    pub id: String,
    pub saas_name: String,
    pub issuer: String,
    pub tenant: String,
    /// `online` | `connecting` | `disconnected` | `revoked` | `error` | `unknown`
    pub state: String,
    pub connected: bool,
    pub running_tasks: i64,
    pub max_concurrency: i64,
    /// Models this SaaS may use (`adapter/model`, `adapter/*`, or `*`).
    pub allow: Vec<String>,
    pub paused: bool,
    pub last_error: String,
    pub device_id: String,
    pub display_url: String,
    pub transport: String,
    pub e2ee: bool,
}

impl ConnectionInfo {
    pub fn from_json(v: &Value) -> Self {
        let s = |key: &str| {
            v.get(key)
                .and_then(|val| match val {
                    Value::String(s) => Some(s.clone()),
                    Value::Null => None,
                    other => Some(other.to_string()),
                })
                .unwrap_or_default()
        };
        let i = |key: &str| v.get(key).and_then(Value::as_i64).unwrap_or(0);
        let connected = v.get("connected").and_then(Value::as_bool).unwrap_or(false);
        let raw_state = s("state");
        let state = if raw_state.is_empty() {
            if connected {
                "online".to_string()
            } else {
                "connecting".to_string()
            }
        } else {
            raw_state
        };
        let allow = v
            .get("allow")
            .and_then(Value::as_array)
            .map(|arr| {
                arr.iter()
                    .filter_map(|e| e.as_str().map(ToString::to_string))
                    .collect()
            })
            .unwrap_or_default();
        let display_url = {
            let d = s("display_url");
            if !d.is_empty() { d } else { s("remote_url") }
        };
        Self {
            id: s("id"),
            saas_name: s("saas_name"),
            issuer: s("issuer"),
            tenant: s("tenant"),
            state,
            connected,
            running_tasks: i("running_tasks"),
            max_concurrency: i("max_concurrency"),
            allow,
            paused: v.get("paused").and_then(Value::as_bool).unwrap_or(false),
            last_error: s("last_error"),
            device_id: s("device_id"),
            display_url,
            transport: s("transport"),
            e2ee: v.get("e2ee").and_then(Value::as_bool).unwrap_or(false),
        }
    }

    pub fn title(&self) -> &str {
        if !self.saas_name.is_empty() {
            &self.saas_name
        } else if !self.tenant.is_empty() {
            &self.tenant
        } else {
            &self.id
        }
    }

    pub fn state_label(&self, i18n: I18n) -> String {
        match self.state.as_str() {
            "online" => i18n.t("online"),
            "connecting" => i18n.t("connecting"),
            "disconnected" | "paused" => {
                if self.paused || self.state == "paused" {
                    i18n.t("paused")
                } else {
                    i18n.t("disconnected")
                }
            }
            "revoked" => i18n.t("revoked"),
            "error" => i18n.t("error"),
            "unknown" => i18n.t("unknownState"),
            _ => {
                if self.connected {
                    i18n.t("online")
                } else {
                    i18n.t("unknownState")
                }
            }
        }
    }

    pub fn level(&self) -> StatusLevel {
        if self.connected {
            return StatusLevel::Ok;
        }
        match self.state.as_str() {
            "connecting" => StatusLevel::Warn,
            "error" | "revoked" => StatusLevel::Error,
            _ => StatusLevel::Off,
        }
    }

    pub fn failed(&self) -> bool {
        !self.connected && (self.state == "error" || self.state == "revoked")
    }

    pub fn allows(&self, model: &str) -> bool {
        let adapter = model.split('/').next().unwrap_or("");
        let wildcard = format!("{adapter}/*");
        self.allow
            .iter()
            .any(|e| e == "*" || e == model || e == &wildcard)
    }
}

/// Parsed snapshot of the kernel `status` response.
/// Per `docs/desktop-status-contract.md`, only `connections[]` is trusted.
#[derive(Debug, Clone, Default)]
pub struct DesktopStatus {
    pub connections: Vec<ConnectionInfo>,
    pub running_tasks: i64,
    pub stale: bool,
    pub cleanup_warning: Option<String>,
    pub cleanup_pending: usize,
}

impl DesktopStatus {
    pub fn parse(status: Option<&Value>, i18n: I18n) -> Self {
        let Some(s) = status else {
            return Self::default();
        };
        let running_tasks = s.get("running_tasks").and_then(Value::as_i64).unwrap_or(0);
        let stale = s.get("stale").and_then(Value::as_bool).unwrap_or(false);
        let cleanup_pending = s
            .get("cleanup_pending")
            .and_then(Value::as_array)
            .map(Vec::len)
            .unwrap_or(0);
        let connections = s
            .get("connections")
            .and_then(Value::as_array)
            .map(|arr| {
                arr.iter()
                    .filter(|entry| entry.is_object())
                    .map(|entry| {
                        let mut info = ConnectionInfo::from_json(entry);
                        if stale {
                            info.state = "unknown".to_string();
                            info.connected = false;
                        }
                        info
                    })
                    .collect()
            })
            .unwrap_or_default();

        Self {
            connections,
            running_tasks,
            stale,
            cleanup_warning: cleanup_details(Some(s), i18n),
            cleanup_pending,
        }
    }

    pub fn total(&self) -> usize {
        self.connections.len()
    }

    pub fn online(&self) -> usize {
        self.connections.iter().filter(|c| c.connected).count()
    }

    pub fn paired(&self) -> bool {
        !self.connections.is_empty()
    }

    pub fn any_connected(&self) -> bool {
        self.online() > 0
    }

    pub fn label(&self, i18n: I18n) -> String {
        if self.stale {
            return i18n.t("unknownState");
        }
        let total = self.total();
        if total == 0 {
            return i18n.t("notConnected");
        }
        let head = if self.any_connected() {
            i18n.t("connected")
        } else {
            i18n.t("notConnected")
        };
        format!("{head} {}/{total}", self.online())
    }
}

/// Formats pending key-cleanup details with localized remediation guidance.
pub fn cleanup_details(status: Option<&Value>, i18n: I18n) -> Option<String> {
    let s = status?;
    let files: Vec<String> = s
        .get("cleanup_pending")
        .and_then(Value::as_array)
        .map(|arr| {
            arr.iter()
                .filter_map(Value::as_str)
                .map(ToString::to_string)
                .collect()
        })
        .unwrap_or_default();
    let issues: Vec<String> = s
        .get("cleanup_errors")
        .and_then(Value::as_array)
        .map(|arr| {
            arr.iter()
                .filter_map(Value::as_str)
                .map(ToString::to_string)
                .collect()
        })
        .unwrap_or_default();
    let warning = s.get("warning").and_then(Value::as_str).unwrap_or("");
    if files.is_empty() && issues.is_empty() && warning.is_empty() {
        return None;
    }
    let mut diag_parts = issues;
    if !warning.is_empty() {
        diag_parts.push(warning.to_string());
    }
    let diagnostic = diag_parts.join(" ").to_ascii_lowercase();
    let access = diagnostic.contains("permission denied")
        || diagnostic.contains("access is denied")
        || diagnostic.contains("operation not permitted");
    let reason = if access {
        i18n.t("cleanupPermission")
    } else {
        i18n.t("cleanupCheck")
    };
    let mut lines = vec![reason];
    lines.extend(files);
    Some(lines.join("\n"))
}

/// Status bar pill model derived strictly from per-connection states.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct BarStatus {
    pub level: StatusLevel,
    pub label: String,
    pub errors: usize,
}

pub fn bar_status(ds: &DesktopStatus, i18n: I18n) -> BarStatus {
    if ds.stale {
        return BarStatus {
            level: StatusLevel::Off,
            label: i18n.t("unknownState"),
            errors: 0,
        };
    }
    let total = ds.total();
    if total == 0 {
        return BarStatus {
            level: StatusLevel::Off,
            label: i18n.t("notConnected"),
            errors: 0,
        };
    }
    let online = ds.online();
    let errors = ds.connections.iter().filter(|c| c.failed()).count();
    let err = if errors > 0 {
        i18n.fmt1("errorsSuffix", "count", errors)
    } else {
        String::new()
    };
    if online == total {
        return BarStatus {
            level: StatusLevel::Ok,
            label: i18n.fmt2("allOnline", "online", online, "total", total),
            errors: 0,
        };
    }
    if online > 0 {
        return BarStatus {
            level: StatusLevel::Warn,
            label: i18n.fmt3(
                "someOnlineCount",
                "online",
                online,
                "total",
                total,
                "errors",
                err,
            ),
            errors,
        };
    }
    if errors > 0 {
        return BarStatus {
            level: StatusLevel::Error,
            label: i18n.fmt2("connectionErrorsCount", "total", total, "errors", err),
            errors,
        };
    }
    if ds.connections.iter().any(|c| c.state == "connecting") {
        return BarStatus {
            level: StatusLevel::Warn,
            label: i18n.fmt1("connectingCount", "total", total),
            errors: 0,
        };
    }
    BarStatus {
        level: StatusLevel::Off,
        label: i18n.fmt1("offlineCount", "total", total),
        errors: 0,
    }
}

/// Drops noisy exception prefixes from error strings.
pub fn clean_error(raw: &str) -> String {
    let mut s = raw.trim();
    for prefix in ["Exception: ", "StateError: ", "Bad state: "] {
        if let Some(rest) = s.strip_prefix(prefix) {
            s = rest;
        }
    }
    s.to_string()
}

pub fn pairing_hint(error: &str, i18n: I18n) -> String {
    let e = clean_error(error).to_ascii_lowercase();
    if e.starts_with("already connected to this saas") {
        return i18n.t("alreadyPaired");
    }
    if e.starts_with("consent_denied") {
        return i18n.t("notAuthorized");
    }
    if e.starts_with("pairing code expired") {
        return i18n.t("pairAgain");
    }
    if e.starts_with("signed gateway metadata")
        || e.starts_with("gateway identity")
        || e.starts_with("gateway metadata")
        || e.starts_with("gateway jwks")
        || e.starts_with("gateway token key")
        || e.contains("certificate")
    {
        return i18n.t("unsafeApp");
    }
    if e.starts_with("save identity.json")
        || e.contains("no space left")
        || e.contains("permission denied")
    {
        return i18n.t("saveConnectionError");
    }
    if e.starts_with("unsupported pair link")
        || e.starts_with("not an lmbp://pair")
        || e.starts_with("duplicate parameter")
        || e.starts_with("not an origin")
        || e.starts_with("invalid tenant")
    {
        return i18n.t("invalidPairingLink");
    }
    i18n.t("pairingFailed")
}

pub fn scheme_hint(error: &str, i18n: I18n) -> String {
    let e = clean_error(error).to_ascii_lowercase();
    if e.contains("scheme name already exists") {
        return i18n.t("nameTaken");
    }
    if e.contains("deadline exceeded") || e.contains("timed out") || e.contains("timeout") {
        return i18n.t("schemeTimeout");
    }
    if e.contains("reasoning effort") {
        return i18n.t("schemeEffortUnavailable");
    }
    if e.contains("login required") || e.contains("not logged in") {
        return i18n.t("signInRequired");
    }
    if e.contains("executable file not found") {
        return i18n.t("schemeCliMissing");
    }
    if e.contains("connection refused") || e.contains("no such host") {
        return i18n.t("schemeUnreachable");
    }
    kernel_error_hint(&e, i18n)
        .map(|(_, msg)| msg)
        .unwrap_or_else(|| i18n.t("checkSetup"))
}

pub fn connection_hint(c: &ConnectionInfo, i18n: I18n) -> String {
    if c.state == "revoked" {
        return i18n.t("expiredGrant");
    }
    if c.state == "error" {
        return i18n.t("savedConnectionFailed");
    }
    if c.paused {
        return i18n.t("connectionPaused");
    }
    let e = c.last_error.to_ascii_lowercase();
    if e.contains("gateway refused lmbp") {
        return i18n.t("versionMismatch");
    }
    if e.contains("certificate") || e.contains("gateway identity mismatch") {
        return i18n.t("verifyFailed");
    }
    i18n.t("networkFailed")
}

pub fn kernel_error_hint(error: &str, i18n: I18n) -> Option<(String, String)> {
    let e = error.to_ascii_lowercase();
    if e.contains("historical profile in use") {
        return Some((i18n.t("legacyBusy"), i18n.t("legacyBusyHelp")));
    }
    if e.contains("data directory in use") {
        return Some((i18n.t("dataBusy"), i18n.t("dataBusyHelp")));
    }
    if e.contains("database is locked") || e.contains("resource temporarily unavailable") {
        return Some((i18n.t("databaseBusy"), i18n.t("databaseBusyHelp")));
    }
    if e.contains("permission denied") || e.contains("access is denied") {
        return Some((i18n.t("noFolderAccess"), i18n.t("folderHelp")));
    }
    if e.contains("no space left") {
        return Some((i18n.t("diskFull"), i18n.t("diskHelp")));
    }
    None
}

/// One row of the per-connection model permission editor.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct PolicyEntry {
    pub id: String,
    pub note: String,
    pub label: String,
    pub detail: String,
}

impl PolicyEntry {
    pub fn is_wildcard(&self) -> bool {
        self.id == "*" || self.id.ends_with("/*")
    }
}

pub fn policy_entries(adapters: &[Value], allow: &[String], i18n: I18n) -> Vec<PolicyEntry> {
    let mut out = Vec::new();
    let mut seen = HashSet::new();
    let labels = scheme_labels(adapters);
    let names = scheme_names(adapters);

    for e in allow {
        if (e == "*" || e.ends_with("/*")) && seen.insert(e.clone()) {
            let scheme = if e == "*" {
                ""
            } else {
                names
                    .get(&e[..e.len() - 2])
                    .map(String::as_str)
                    .unwrap_or("")
            };
            let label = if e == "*" {
                i18n.t("allLocalModels")
            } else if scheme.is_empty() {
                e.clone()
            } else {
                i18n.fmt1("allProfileModels", "profile", scheme)
            };
            let note = if e == "*" {
                i18n.t("allWildcard")
            } else {
                i18n.t("profileWildcard")
            };
            out.push(PolicyEntry {
                id: e.clone(),
                note,
                label,
                detail: String::new(),
            });
        }
    }

    for a in adapters {
        let aid = a.get("id").and_then(Value::as_str).unwrap_or("");
        let enabled = a.get("enabled").and_then(Value::as_bool).unwrap_or(false);
        if let Some(models) = a.get("models").and_then(Value::as_array) {
            for m_val in models {
                if let Some(m) = m_val.as_str() {
                    let id = format!("{aid}/{m}");
                    if seen.insert(id.clone()) {
                        out.push(PolicyEntry {
                            label: labels.get(&id).cloned().unwrap_or_else(|| id.clone()),
                            note: if enabled {
                                String::new()
                            } else {
                                i18n.t("disabledGrant")
                            },
                            id,
                            detail: m.to_string(),
                        });
                    }
                }
            }
        }
    }

    for e in allow {
        if seen.insert(e.clone()) {
            out.push(PolicyEntry {
                id: e.clone(),
                note: i18n.t("missingGrant"),
                label: String::new(),
                detail: String::new(),
            });
        }
    }

    out
}

pub fn covered_by_wildcard(id: &str, selected: &BTreeSet<String>) -> bool {
    if id == "*" || id.ends_with("/*") {
        return false;
    }
    let adapter = id.split('/').next().unwrap_or("");
    selected.contains("*") || selected.contains(&format!("{adapter}/*"))
}

/// Editing state of one connection's `allow` list with the "Allow all models" switch.
#[derive(Debug, Clone, Default)]
pub struct ModelAccess {
    pub all: bool,
    pub selected: BTreeSet<String>,
}

impl ModelAccess {
    pub fn new(allow: &[String], models: &[String]) -> Self {
        let all = allow.iter().any(|e| e == "*");
        let mut selected: BTreeSet<String> = allow
            .iter()
            .filter(|e| e.as_str() != "*")
            .cloned()
            .collect();
        if all {
            for m in models {
                if m != "*" && !m.ends_with("/*") {
                    selected.insert(m.clone());
                }
            }
        }
        Self { all, selected }
    }

    pub fn covers(&self, id: &str) -> bool {
        self.all || self.selected.contains(id) || covered_by_wildcard(id, &self.selected)
    }

    pub fn allow(&self) -> Vec<String> {
        if self.all {
            vec!["*".to_string()]
        } else {
            self.selected.iter().cloned().collect()
        }
    }
}

pub fn revoke_outcome(resp: &Value, title: &str, i18n: I18n) -> Vec<(String, bool)> {
    let mut out = vec![(i18n.fmt1("connectionRemoved", "name", title), false)];
    if let Some(details) = cleanup_details(Some(resp), i18n) {
        out.push((i18n.fmt1("keyRemovalFailed", "errors", details), true));
    }
    out
}

pub fn approve_retryable(pair_status: Option<&Value>) -> bool {
    pair_status
        .and_then(|v| v.get("state"))
        .and_then(Value::as_str)
        == Some("consent")
}

pub fn scheme_names(adapters: &[Value]) -> HashMap<String, String> {
    adapters
        .iter()
        .map(|a| {
            let id = a
                .get("id")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string();
            let name = a
                .get("name")
                .and_then(Value::as_str)
                .unwrap_or("")
                .trim()
                .to_string();
            (id, name)
        })
        .collect()
}

pub fn scheme_labels(adapters: &[Value]) -> HashMap<String, String> {
    let mut raw = HashMap::new();
    for a in adapters {
        let aid = a.get("id").and_then(Value::as_str).unwrap_or("");
        let name = a.get("name").and_then(Value::as_str).unwrap_or("").trim();
        let models: Vec<&str> = a
            .get("models")
            .and_then(Value::as_array)
            .map(|arr| arr.iter().filter_map(Value::as_str).collect())
            .unwrap_or_default();
        for m in &models {
            let id = format!("{aid}/{m}");
            let label = if name.is_empty() {
                id.clone()
            } else if models.len() > 1 {
                format!("{name} · {m}")
            } else {
                name.to_string()
            };
            raw.insert(id, label);
        }
    }
    let mut counts: HashMap<String, usize> = HashMap::new();
    for v in raw.values() {
        *counts.entry(v.to_lowercase()).or_insert(0) += 1;
    }
    raw.into_iter()
        .map(|(k, v)| {
            let dup = counts.get(&v.to_lowercase()).copied().unwrap_or(0) > 1;
            let final_label = if dup && v != k {
                let aid = k.split('/').next().unwrap_or("");
                format!("{v} ({aid})")
            } else {
                v
            };
            (k, final_label)
        })
        .collect()
}

pub fn allow_summary(allow: &[String], adapters: &[Value], i18n: I18n) -> String {
    if allow.is_empty() {
        return i18n.t("noGrantedModels");
    }
    if allow.iter().any(|e| e == "*") {
        return i18n.t("allLocalModels");
    }
    let by_id: HashMap<String, String> = policy_entries(adapters, allow, i18n)
        .into_iter()
        .map(|e| (e.id, e.label))
        .collect();
    allow
        .iter()
        .map(|e| {
            by_id
                .get(e)
                .filter(|lbl| !lbl.is_empty())
                .cloned()
                .unwrap_or_else(|| e.clone())
        })
        .collect::<Vec<_>>()
        .join(&i18n.t("listSeparator"))
}

/// Scheme name byte limit (mirrors Go `connector.MaxSchemeNameBytes`).
pub const MAX_SCHEME_NAME_BYTES: usize = 100;

/// Truncates `s` to at most `max_bytes` UTF-8 bytes on a character boundary.
pub fn clip_scheme_name_bytes(s: &str, max_bytes: usize) -> String {
    let mut used = 0usize;
    let mut out = String::new();
    for ch in s.chars() {
        let len = ch.len_utf8();
        if used + len > max_bytes {
            break;
        }
        used += len;
        out.push(ch);
    }
    out.trim().to_string()
}

fn with_suffix(base: &str, suffix: &str) -> String {
    let budget = MAX_SCHEME_NAME_BYTES.saturating_sub(suffix.len());
    format!("{}{}", clip_scheme_name_bytes(base, budget), suffix)
}

/// Default name for a new scheme: `<model>` if unused, else `<model>_2`, `<model>_3`, ...
pub fn default_scheme_name(model: &str, taken: &[String]) -> String {
    let base = {
        let trimmed = model.trim();
        if trimmed.is_empty() {
            "scheme"
        } else {
            trimmed
        }
    };
    let used: HashSet<String> = taken.iter().map(|t| t.trim().to_lowercase()).collect();
    let first = with_suffix(base, "");
    if !used.contains(&first.to_lowercase()) {
        return first;
    }
    let mut n = 2usize;
    loop {
        let candidate = with_suffix(base, &format!("_{n}"));
        if !used.contains(&candidate.to_lowercase()) {
            return candidate;
        }
        n += 1;
    }
}

pub fn scheme_name_error(
    name: &str,
    adapters: &[Value],
    except_id: Option<&str>,
    i18n: I18n,
) -> Option<String> {
    let trimmed = name.trim();
    if trimmed.is_empty() {
        return None;
    }
    if trimmed.len() > MAX_SCHEME_NAME_BYTES {
        return Some(i18n.fmt1("profileTooLong", "bytes", MAX_SCHEME_NAME_BYTES));
    }
    let lowered = trimmed.to_lowercase();
    for a in adapters {
        let aid = a.get("id").and_then(Value::as_str).unwrap_or("");
        if except_id.is_some_and(|ex| ex == aid) {
            continue;
        }
        let existing = a
            .get("name")
            .and_then(Value::as_str)
            .unwrap_or("")
            .trim()
            .to_lowercase();
        if existing == lowered {
            return Some(i18n.fmt1("duplicateProfile", "name", trimmed));
        }
    }
    None
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ConnSummaryKind {
    Online,
    Partial,
    Connecting,
    Disconnected,
    Revoked,
    Error,
    Unknown,
    None,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ConnSummary {
    pub kind: ConnSummaryKind,
    pub title: String,
}

pub fn connection_summary(ds: &DesktopStatus, i18n: I18n) -> ConnSummary {
    let total = ds.total();
    if total == 0 {
        return ConnSummary {
            kind: ConnSummaryKind::None,
            title: i18n.t("notConnected"),
        };
    }
    if ds.stale {
        return ConnSummary {
            kind: ConnSummaryKind::Unknown,
            title: i18n.t("unknownState"),
        };
    }
    let online = ds.online();
    let agg = |s: String| {
        if total > 1 {
            i18n.fmt3("onlineCount", "status", s, "online", online, "total", total)
        } else {
            s
        }
    };
    if online == total {
        return ConnSummary {
            kind: ConnSummaryKind::Online,
            title: agg(i18n.t("connected")),
        };
    }
    if online > 0 {
        return ConnSummary {
            kind: ConnSummaryKind::Partial,
            title: agg(i18n.t("someOnline")),
        };
    }
    let states: HashSet<&str> = ds.connections.iter().map(|c| c.state.as_str()).collect();
    if states.contains("connecting") {
        return ConnSummary {
            kind: ConnSummaryKind::Connecting,
            title: agg(i18n.t("connecting")),
        };
    }
    if states.contains("error") {
        return ConnSummary {
            kind: ConnSummaryKind::Error,
            title: agg(i18n.t("connectionProblem")),
        };
    }
    if states.len() == 1 && states.contains("revoked") {
        return ConnSummary {
            kind: ConnSummaryKind::Revoked,
            title: agg(i18n.t("accessRevoked")),
        };
    }
    if states.len() == 1 && states.contains("disconnected") {
        return ConnSummary {
            kind: ConnSummaryKind::Disconnected,
            title: agg(i18n.t("disconnected")),
        };
    }
    if states.contains("unknown") {
        return ConnSummary {
            kind: ConnSummaryKind::Unknown,
            title: agg(i18n.t("unknownState")),
        };
    }
    ConnSummary {
        kind: ConnSummaryKind::Disconnected,
        title: agg(i18n.t("notConnected")),
    }
}

/// Converts a kernel `AdapterView` into an edit payload containing only stored
/// configuration fields so derived runtime fields are never persisted back.
pub fn adapter_edit_body(view: &Value, changes: Map<String, Value>) -> Value {
    const EDITABLE: &[&str] = &[
        "id",
        "type",
        "name",
        "provider",
        "base_url",
        "codex_bin",
        "executable",
        "models",
        "context_window",
        "max_output_tokens",
        "reasoning_effort",
        "is_default",
        "enabled",
        "skip_model_probe",
    ];
    let mut body = Map::new();
    if let Some(obj) = view.as_object() {
        for &key in EDITABLE {
            if let Some(val) = obj.get(key) {
                body.insert(key.to_string(), val.clone());
            }
        }
        if let Some(caps) = obj.get("configured_capabilities") {
            let val = if caps.is_null() {
                Value::Array(Vec::new())
            } else {
                caps.clone()
            };
            body.insert("capabilities".to_string(), val);
        }
        if let Some(conc) = obj.get("configured_concurrency") {
            let val = if conc.is_null() {
                Value::Number(0.into())
            } else {
                conc.clone()
            };
            body.insert("concurrency".to_string(), val);
        }
    }
    for (k, v) in changes {
        body.insert(k, v);
    }
    Value::Object(body)
}

/// Semantic tone for UI badges/dots/alerts.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum UiTone {
    Success,
    Warning,
    Danger,
    Neutral,
    Brand,
}

pub fn level_tone(level: StatusLevel) -> UiTone {
    match level {
        StatusLevel::Ok => UiTone::Success,
        StatusLevel::Warn => UiTone::Warning,
        StatusLevel::Error => UiTone::Danger,
        StatusLevel::Off => UiTone::Neutral,
    }
}

pub fn summary_tone(kind: ConnSummaryKind) -> UiTone {
    match kind {
        ConnSummaryKind::Online => UiTone::Success,
        ConnSummaryKind::Partial | ConnSummaryKind::Connecting => UiTone::Warning,
        ConnSummaryKind::Error | ConnSummaryKind::Revoked => UiTone::Danger,
        _ => UiTone::Neutral,
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct SchemeHealth {
    pub dot: UiTone,
    pub detail: String,
    pub badge: Option<String>,
    pub badge_tone: UiTone,
}

pub fn scheme_health(adapter: &Value, catalog: &BackendCatalog, i18n: I18n) -> SchemeHealth {
    if adapter.get("draft").and_then(Value::as_bool) == Some(true) {
        return SchemeHealth {
            dot: UiTone::Neutral,
            detail: i18n.t("unsaved"),
            badge: None,
            badge_tone: UiTone::Neutral,
        };
    }
    if adapter.get("enabled").and_then(Value::as_bool) != Some(true) {
        return SchemeHealth {
            dot: UiTone::Neutral,
            detail: i18n.t("inactive"),
            badge: Some(i18n.t("inactive")),
            badge_tone: UiTone::Neutral,
        };
    }
    if adapter.get("auth_state").and_then(Value::as_str) == Some("required") {
        return SchemeHealth {
            dot: UiTone::Warning,
            detail: i18n.t("signInRequired"),
            badge: Some(i18n.t("signInRequired")),
            badge_tone: UiTone::Warning,
        };
    }
    match adapter.get("health").and_then(Value::as_str).unwrap_or("") {
        "ready" => {
            let is_cli = catalog
                .for_type(adapter.get("type").and_then(Value::as_str), i18n)
                .is_cli();
            SchemeHealth {
                dot: UiTone::Success,
                detail: if is_cli {
                    i18n.t("readySignedIn")
                } else {
                    i18n.t("available")
                },
                badge: None,
                badge_tone: UiTone::Neutral,
            }
        }
        "unavailable" => SchemeHealth {
            dot: UiTone::Danger,
            detail: i18n.t("unavailable"),
            badge: Some(i18n.t("unavailable")),
            badge_tone: UiTone::Danger,
        },
        "storage_full" => SchemeHealth {
            dot: UiTone::Danger,
            detail: i18n.t("storageFull"),
            badge: Some(i18n.t("storageFull")),
            badge_tone: UiTone::Danger,
        },
        _ => SchemeHealth {
            dot: UiTone::Neutral,
            detail: i18n.t("checking"),
            badge: None,
            badge_tone: UiTone::Neutral,
        },
    }
}

pub fn transport_label(transport: &str, i18n: I18n) -> String {
    match transport {
        "wss" => i18n.t("encrypted"),
        "ws" => i18n.t("unencryptedLocalOnly"),
        _ => i18n.t("notConnected"),
    }
}

pub fn scope_label(scope: &str, i18n: I18n) -> String {
    match scope {
        "lmbp.chat" => i18n.t("scopeChat"),
        "lmbp.tools" => i18n.t("scopeTools"),
        "lmbp.vision" => i18n.t("scopeVision"),
        "lmbp.audio" => i18n.t("scopeAudio"),
        other => i18n.fmt1("unknownScope", "scope", other),
    }
}

pub fn conn_error_title(c: &ConnectionInfo, i18n: I18n) -> String {
    if c.state == "revoked" {
        return i18n.t("accessRevoked");
    }
    let e = c.last_error.to_ascii_lowercase();
    if e.contains("401") || e.contains("403") || e.contains("revoked") || e.contains("unauthorized")
    {
        return i18n.t("authFailed");
    }
    i18n.t("connectionError")
}

pub fn fmt_tokens(n: i64) -> String {
    let trim = |v: f64, decimals: usize| -> String {
        let mut s = format!("{v:.decimals$}");
        if s.contains('.') {
            while s.ends_with('0') {
                s.pop();
            }
            if s.ends_with('.') {
                s.pop();
            }
        }
        s
    };
    if n >= 1_000_000 {
        format!("{}M", trim(n as f64 / 1_000_000.0, 2))
    } else if n >= 1_000 {
        format!("{}k", trim(n as f64 / 1_000.0, 1))
    } else {
        n.to_string()
    }
}

pub fn adapter_types_map(adapters: &[Value]) -> HashMap<String, String> {
    adapters
        .iter()
        .map(|a| {
            (
                a.get("id")
                    .and_then(Value::as_str)
                    .unwrap_or("")
                    .to_string(),
                a.get("type")
                    .and_then(Value::as_str)
                    .unwrap_or("")
                    .to_string(),
            )
        })
        .collect()
}

pub fn model_detail(
    id: &str,
    adapters: &[Value],
    types: &HashMap<String, String>,
    catalog: &BackendCatalog,
    model: &str,
    i18n: I18n,
) -> String {
    if id == "*" || id.ends_with("/*") {
        return String::new();
    }
    let aid = id.split('/').next().unwrap_or("");
    let Some(adapter) = adapters
        .iter()
        .find(|e| e.get("id").and_then(Value::as_str) == Some(aid))
    else {
        return model.to_string();
    };
    let mut parts = vec![
        catalog
            .for_type(types.get(aid).map(String::as_str), i18n)
            .label,
    ];
    let enabled = adapter
        .get("enabled")
        .and_then(Value::as_bool)
        .unwrap_or(false);
    let health = adapter.get("health").and_then(Value::as_str).unwrap_or("");
    if enabled && (health == "unavailable" || health == "storage_full") {
        parts.push(i18n.t("currentlyUnavailable"));
    }
    parts.join(" · ")
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::i18n::Locale;
    use serde_json::json;

    #[test]
    fn parses_multi_saas_connections_and_status_bar() {
        let i18n = I18n::new(Locale::Zh);
        let multi = json!({
            "protocol": "lmbp",
            "paired": true,
            "connected": true,
            "device_name": "测试电脑",
            "running_tasks": 3,
            "connections": [
                {
                    "id": "b_7f3a91",
                    "saas_name": "Acme Chat",
                    "issuer": "https://gw.acme.example",
                    "tenant": "acme",
                    "device_id": "dev_1",
                    "state": "online",
                    "connected": true,
                    "running_tasks": 2,
                    "max_concurrency": 2,
                    "allow": ["ollama/*", "openai/gpt-4o-mini"],
                    "paused": false,
                    "last_error": "",
                    "transport": "wss",
                    "e2ee": true
                },
                {
                    "id": "b_c20e44",
                    "saas_name": "Beta Notes",
                    "issuer": "https://lmbp.beta.example",
                    "tenant": "t_9921",
                    "device_id": "dev_1",
                    "state": "revoked",
                    "connected": false,
                    "running_tasks": 1,
                    "max_concurrency": 1,
                    "allow": [],
                    "last_error": "device credential rejected"
                }
            ]
        });

        let ds = DesktopStatus::parse(Some(&multi), i18n);
        assert_eq!(ds.total(), 2);
        assert_eq!(ds.online(), 1);
        assert_eq!(ds.label(i18n), "已连接 1/2");
        assert!(ds.connections[0].allows("ollama/qwen3"));
        assert!(ds.connections[0].allows("openai/gpt-4o-mini"));
        assert!(!ds.connections[0].allows("openai/gpt-5"));
        assert_eq!(ds.connections[1].state_label(i18n), "已吊销");
        assert!(!ds.connections[1].allows("ollama/qwen3"));

        let bar = bar_status(&ds, i18n);
        assert_eq!(bar.level, StatusLevel::Warn);
        assert_eq!(bar.label, "部分在线 1/2 · 1 个错误");
    }

    #[test]
    fn flat_status_never_manufactures_connections_or_wildcards() {
        let i18n = I18n::new(Locale::Zh);
        let flat = json!({
            "paired": true,
            "connected": true,
            "saas_name": "Old",
            "tenant": "acme"
        });
        let ds = DesktopStatus::parse(Some(&flat), i18n);
        assert!(ds.connections.is_empty());
        assert!(!ds.paired());
        assert_eq!(ds.label(i18n), "未连接");

        let partial = json!({
            "connected": true,
            "allow": ["*"],
            "connections": [{ "id": "x" }]
        });
        let ds2 = DesktopStatus::parse(Some(&partial), i18n);
        assert!(!ds2.connections[0].allows("x/y"));
        assert_eq!(ds2.online(), 0);
    }

    #[test]
    fn pairing_hints_classify_errors_safely() {
        let i18n = I18n::new(Locale::Zh);
        assert!(pairing_hint("already connected to this SaaS", i18n).contains("已配对"));
        assert!(pairing_hint("pairing code expired", i18n).contains("已过期"));
        assert!(pairing_hint("CONSENT_DENIED: denied", i18n).contains("未获授权"));
        assert!(pairing_hint("save identity.json: err", i18n).contains("磁盘空间"));
        assert!(
            pairing_hint("Exception: unsupported pair link version", i18n).contains("重新复制")
        );
        assert!(pairing_hint("signed gateway metadata: bad sig", i18n).contains("请勿继续授权"));
        assert!(!pairing_hint("pairing failed: secret-token", i18n).contains("secret-token"));
    }

    #[test]
    fn model_access_preserves_selection_across_allow_all_toggle() {
        let models = vec!["a/m1".to_string(), "a/m2".to_string()];
        let mut access = ModelAccess::new(&["a/m1".to_string()], &models);
        assert!(!access.all);
        assert_eq!(access.allow(), vec!["a/m1"]);
        access.all = true;
        assert_eq!(access.allow(), vec!["*"]);
        assert!(access.covers("a/m2"));
        access.all = false;
        assert_eq!(access.allow(), vec!["a/m1"]);
    }

    #[test]
    fn default_scheme_name_deduplicates_and_respects_utf8_byte_budget() {
        let taken = vec!["GPT-5".to_string(), "gpt-5_2".to_string()];
        assert_eq!(default_scheme_name("gpt-5", &taken), "gpt-5_3");

        let long_cjk = "模型".repeat(30); // 180 bytes
        let clipped = clip_scheme_name_bytes(&long_cjk, MAX_SCHEME_NAME_BYTES);
        assert!(clipped.len() <= MAX_SCHEME_NAME_BYTES);
        assert!(clipped.is_char_boundary(clipped.len()));
    }

    #[test]
    fn adapter_edit_body_strips_computed_fields() {
        let view = json!({
            "id": "a1",
            "name": "One",
            "type": "openai_compatible",
            "health": "ready",
            "effective_concurrency": 4,
            "configured_concurrency": 2,
            "configured_capabilities": ["chat", "tools"]
        });
        let mut patch = Map::new();
        patch.insert("is_default".to_string(), json!(true));
        let body = adapter_edit_body(&view, patch);
        let obj = body.as_object().unwrap();
        assert!(!obj.contains_key("health"));
        assert!(!obj.contains_key("effective_concurrency"));
        assert_eq!(obj.get("concurrency"), Some(&json!(2)));
        assert_eq!(obj.get("capabilities"), Some(&json!(["chat", "tools"])));
        assert_eq!(obj.get("is_default"), Some(&json!(true)));
    }
}
