use serde_json::Value;

use crate::i18n::I18n;

/// Token limits a backend type can enforce, mirroring Go `backend.Limits`.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct BackendLimits {
    pub max_output: bool,
    pub max_output_via: String,
    pub default_max_output: i64,
    pub context_window: bool,
    pub context_via: String,
    pub context_detect: String,
}

impl BackendLimits {
    pub fn from_json(v: &Value) -> Self {
        Self {
            max_output: v
                .get("max_output")
                .and_then(Value::as_bool)
                .unwrap_or(false),
            max_output_via: v
                .get("max_output_via")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            default_max_output: v
                .get("default_max_output")
                .and_then(Value::as_i64)
                .unwrap_or(0),
            context_window: v
                .get("context_window")
                .and_then(Value::as_bool)
                .unwrap_or(false),
            context_via: v
                .get("context_via")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            context_detect: v
                .get("context_detect")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
        }
    }

    pub fn any(&self) -> bool {
        self.max_output || self.context_window
    }

    pub fn max_output_placeholder(&self, i18n: I18n) -> String {
        if self.default_max_output > 0 {
            i18n.fmt1("avoraDefaultValue", "value", self.default_max_output)
        } else {
            i18n.t("providerDefault")
        }
    }

    pub fn context_placeholder(&self, i18n: I18n) -> String {
        if !self.context_detect.is_empty() {
            i18n.fmt1("detectFrom", "source", &self.context_detect)
        } else {
            i18n.t("unknownNoCheck")
        }
    }
}

/// Scheme type descriptor returned by the kernel `backends` action.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct BackendProfile {
    pub provider: String,
    pub backend_type: String,
    pub label: String,
    pub short: String,
    pub executable: Option<String>,
    pub login_command: Option<String>,
    pub needs_api_key: bool,
    pub cloud: bool,
    pub default_base_url: String,
    pub efforts: Vec<String>,
    pub limits: BackendLimits,
    pub known: bool,
}

impl BackendProfile {
    pub fn from_json(v: &Value) -> Self {
        let non_empty = |key: &str| {
            v.get(key)
                .and_then(Value::as_str)
                .filter(|s| !s.is_empty())
                .map(ToString::to_string)
        };
        let efforts = v
            .get("efforts")
            .and_then(Value::as_array)
            .map(|arr| {
                arr.iter()
                    .filter_map(Value::as_str)
                    .filter(|s| *s != "default")
                    .map(ToString::to_string)
                    .collect()
            })
            .unwrap_or_default();
        let limits = v
            .get("limits")
            .map(BackendLimits::from_json)
            .unwrap_or_default();
        Self {
            provider: v
                .get("short")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            backend_type: v
                .get("type")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            label: v
                .get("label")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            short: v
                .get("name")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            executable: non_empty("executable"),
            login_command: non_empty("login_command"),
            needs_api_key: v
                .get("needs_api_key")
                .and_then(Value::as_bool)
                .unwrap_or(false),
            cloud: v.get("cloud").and_then(Value::as_bool).unwrap_or(false),
            default_base_url: v
                .get("default_base_url")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            efforts,
            limits,
            known: true,
        }
    }

    pub fn unknown(backend_type: Option<&str>, i18n: I18n) -> Self {
        let raw = backend_type.unwrap_or("");
        let display_type = if raw.is_empty() {
            i18n.t("emptyType")
        } else {
            raw.to_string()
        };
        Self {
            provider: raw.to_string(),
            backend_type: raw.to_string(),
            label: i18n.fmt1("unknownType", "type", display_type),
            short: if raw.is_empty() {
                i18n.t("unknown")
            } else {
                raw.to_string()
            },
            executable: None,
            login_command: None,
            needs_api_key: false,
            cloud: false,
            default_base_url: String::new(),
            efforts: Vec::new(),
            limits: BackendLimits::default(),
            known: false,
        }
    }

    pub fn is_cli(&self) -> bool {
        self.executable.is_some()
    }
}

/// Catalog of supported backends returned by the kernel.
#[derive(Debug, Clone, Default)]
pub struct BackendCatalog {
    profiles: Vec<BackendProfile>,
}

impl BackendCatalog {
    pub fn from_json_list(items: &[Value]) -> Self {
        Self {
            profiles: items.iter().map(BackendProfile::from_json).collect(),
        }
    }

    pub fn profiles(&self) -> &[BackendProfile] {
        &self.profiles
    }

    pub fn for_provider(&self, provider: &str, i18n: I18n) -> BackendProfile {
        self.profiles
            .iter()
            .find(|p| p.provider == provider)
            .cloned()
            .unwrap_or_else(|| BackendProfile::unknown(Some(provider), i18n))
    }

    pub fn for_type(&self, backend_type: Option<&str>, i18n: I18n) -> BackendProfile {
        if let Some(t) = backend_type
            && let Some(p) = self.profiles.iter().find(|p| p.backend_type == t)
        {
            return p.clone();
        }
        BackendProfile::unknown(backend_type, i18n)
    }
}

/// Formats one kernel limit state (`{state, value, source, estimate}`).
pub fn limit_state_label(state_obj: Option<&Value>, i18n: I18n) -> String {
    let Some(s) = state_obj.and_then(Value::as_object) else {
        return i18n.t("unknown");
    };
    let val = s.get("value").and_then(Value::as_i64).unwrap_or(0);
    let src = s.get("source").and_then(Value::as_str).unwrap_or("");
    let est = if s.get("estimate").and_then(Value::as_bool).unwrap_or(false) {
        i18n.t("estimateSuffix")
    } else {
        String::new()
    };
    match s.get("state").and_then(Value::as_str).unwrap_or("") {
        "user" => i18n.fmt2("userLimit", "value", val, "estimate", est),
        "detected" => i18n.fmt3(
            "detectedLimit",
            "value",
            val,
            "source",
            src,
            "estimate",
            est,
        ),
        "vendor_default" => i18n.t("vendorLimit"),
        "avora_default" => i18n.fmt1("avoraLimit", "value", val),
        "unsupported" => i18n.t("limitUnsupported"),
        "unknown" => {
            if src.is_empty() {
                i18n.t("limitUnknown")
            } else {
                i18n.fmt1("limitDeferred", "source", src)
            }
        }
        _ => i18n.t("unknown"),
    }
}
