use std::fs;
use std::path::PathBuf;
use std::process::Command;

use chrono::{Duration, Utc};
use serde_json::{Map, Value, json};

use crate::i18n::I18n;
use crate::platform::data_dir_path;
use crate::version::{APP_BUILD, APP_COMMIT, APP_VERSION};

/// Candidate metadata returned by the standalone `avora-updater` helper.
#[derive(Debug, Clone)]
pub struct UpdateCandidate {
    pub id: String,
    pub version: String,
    pub build: String,
    pub platform: String,
    pub distribution: String,
    pub length: u64,
    pub notes_en: String,
    pub notes_zh: String,
    pub raw: Value,
}

impl UpdateCandidate {
    pub fn from_json(v: &Value) -> Option<Self> {
        if v.get("product").and_then(Value::as_str) != Some("desktop") {
            return None;
        }
        let id = v.get("id").and_then(Value::as_str)?.to_string();
        let length = v.get("length").and_then(Value::as_u64)?;
        let notes = v.get("notes")?.as_object()?;
        Some(Self {
            id,
            version: v
                .get("version")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            build: v
                .get("build")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            platform: v
                .get("platform")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            distribution: v
                .get("distribution")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            length,
            notes_en: notes
                .get("en")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            notes_zh: notes
                .get("zh")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            raw: v.clone(),
        })
    }

    pub fn notes(&self, i18n: I18n) -> &str {
        match i18n.language_code() {
            "zh" if !self.notes_zh.is_empty() => &self.notes_zh,
            _ => &self.notes_en,
        }
    }
}

/// UI state for the online update dialog and status pill indicator.
#[derive(Debug, Clone)]
pub struct UpdateState {
    pub state: String,
    pub candidate: Option<UpdateCandidate>,
    pub automatic: bool,
    pub working: bool,
    pub handing_off: bool,
    pub receipt: bool,
    pub active_tasks: i64,
    pub pending_results: i64,
    pub prefs: Map<String, Value>,
    pub prefs_path: Option<PathBuf>,
}

impl Default for UpdateState {
    fn default() -> Self {
        let mut s = Self {
            state: "up_to_date".to_string(),
            candidate: None,
            automatic: true,
            working: false,
            handing_off: false,
            receipt: false,
            active_tasks: 0,
            pending_results: 0,
            prefs: Map::new(),
            prefs_path: None,
        };
        s.load_prefs();
        s
    }
}

impl UpdateState {
    fn resolve_prefs_path() -> Option<PathBuf> {
        let data_dir = data_dir_path();
        let parent = data_dir.parent()?;
        Some(parent.join("avora-updates").join("ui.json"))
    }

    pub fn load_prefs(&mut self) {
        let Some(path) = Self::resolve_prefs_path() else {
            return;
        };
        self.prefs_path = Some(path.clone());
        if let Ok(raw) = fs::read_to_string(&path)
            && let Ok(Value::Object(map)) = serde_json::from_str::<Value>(&raw)
        {
            self.automatic = map
                .get("automatic")
                .and_then(Value::as_bool)
                .unwrap_or(true);
            self.prefs = map;
        }
    }

    pub fn save_prefs(&self) -> bool {
        let Some(path) = &self.prefs_path else {
            return false;
        };
        if let Some(parent) = path.parent()
            && fs::create_dir_all(parent).is_err()
        {
            return false;
        }
        let tmp = path.with_extension(format!("json.{}.tmp", std::process::id()));
        let Ok(encoded) = serde_json::to_string(&Value::Object(self.prefs.clone())) else {
            return false;
        };
        if fs::write(&tmp, encoded).is_err() {
            return false;
        }
        fs::rename(&tmp, path).is_ok()
    }

    pub fn toggle_automatic(&mut self) {
        self.automatic = !self.automatic;
        self.prefs
            .insert("automatic".to_string(), json!(self.automatic));
        self.save_prefs();
    }

    pub fn dismiss(&mut self, skip: bool) {
        if self.working {
            return;
        }
        if skip {
            if let Some(c) = &self.candidate {
                self.prefs.insert("skip".to_string(), json!(c.version));
            }
        } else {
            let later_ms = (Utc::now() + Duration::hours(24)).timestamp_millis();
            self.prefs.insert("later".to_string(), json!(later_ms));
        }
        self.save_prefs();
        self.candidate = None;
        self.state = "deferred".to_string();
    }

    pub fn has_update(&self) -> bool {
        self.candidate.is_some()
    }

    pub fn available(&self) -> bool {
        !self.working && self.has_update() && self.state == "available"
    }

    pub fn is_deferred_in_background(&self, candidate: &UpdateCandidate) -> bool {
        if self.prefs.get("skip").and_then(Value::as_str) == Some(candidate.version.as_str()) {
            return true;
        }
        let later = self.prefs.get("later").and_then(Value::as_i64).unwrap_or(0);
        later > Utc::now().timestamp_millis()
    }

    pub fn message(&self, i18n: I18n) -> String {
        match self.state.as_str() {
            "checking" => i18n.t("updateChecking"),
            "up_to_date" => i18n.t("updateCurrent"),
            "not_configured" | "managed_elsewhere" => i18n.t("updateDisabled"),
            "offline" => i18n.t("updateOffline"),
            "io_error" => i18n.t("updateIO"),
            "busy" => i18n.t("updateBusy"),
            "cancelled" => i18n.t("updateStopped"),
            "available" => i18n.t("updateNew"),
            "waiting" => i18n.t("updateWaiting"),
            "download" => i18n.t("updateDownload"),
            "draining" => i18n.fmt2(
                "updateDraining",
                "active",
                self.active_tasks,
                "pending",
                self.pending_results,
            ),
            "verify" => i18n.t("updateVerify"),
            "deferred" => i18n.t("updateDeferred"),
            "expired" => i18n.t("updateExpired"),
            "installing" => i18n.t("updateInstalling"),
            "extracting" => i18n.t("updateExtracting"),
            "resumed" => i18n.t("updateResumed"),
            "installed" => i18n.fmt1("updateReceipt", "version", APP_VERSION),
            "failed" => i18n.t("updateFailed"),
            "repair_required" => i18n.t("updateRepair"),
            _ => i18n.t("updateBlocked"),
        }
    }
}

/// Runs the sibling `avora-updater` helper binary (when packaged alongside the app).
pub fn run_updater_helper(args: &[&str]) -> Value {
    let exe_dir = match std::env::current_exe()
        .ok()
        .and_then(|p| p.parent().map(PathBuf::from))
    {
        Some(dir) => dir,
        None => return json!({ "state": "not_configured" }),
    };
    let bin_name = if cfg!(target_os = "windows") {
        "avora-updater.exe"
    } else {
        "avora-updater"
    };
    let helper = exe_dir.join(bin_name);
    if !helper.exists() {
        return json!({ "state": "not_configured" });
    }
    let mut command = Command::new(helper);
    command.args(args);
    #[cfg(target_os = "windows")]
    {
        use std::os::windows::process::CommandExt;
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        command.creation_flags(CREATE_NO_WINDOW);
    }
    let output = match command.output() {
        Ok(out) => out,
        Err(_) => return json!({ "state": "offline" }),
    };
    let Ok(text) = String::from_utf8(output.stdout) else {
        return json!({ "state": "untrusted" });
    };
    let Ok(data) = serde_json::from_str::<Value>(&text) else {
        return json!({ "state": "untrusted" });
    };
    if data.get("current").and_then(Value::as_str) != Some(APP_VERSION) {
        return json!({ "state": "untrusted" });
    }
    if !output.status.success() && data.get("candidate").is_some() {
        return json!({ "state": "untrusted" });
    }
    data
}

/// Checks whether a build-identity payload returned by the kernel, updater, or
/// bundled CLI matches this desktop build.
pub fn matches_build_identity(part: &Value, expected_product: &str) -> bool {
    if APP_COMMIT.is_empty() {
        return false;
    }
    part.get("product").and_then(Value::as_str) == Some(expected_product)
        && part.get("current").and_then(Value::as_str) == Some(APP_VERSION)
        && part.get("build").and_then(Value::as_str) == Some(APP_BUILD)
        && part.get("commit").and_then(Value::as_str) == Some(APP_COMMIT)
}
