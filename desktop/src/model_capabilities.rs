use serde_json::Value;

use crate::i18n::I18n;

/// One selectable reasoning effort level, optionally pinned to a variant model ID.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct EffortOption {
    pub value: String,
    pub model: String,
}

impl EffortOption {
    pub fn new(value: impl Into<String>, model: impl Into<String>) -> Self {
        Self {
            value: value.into(),
            model: model.into(),
        }
    }
}

/// Model-specific capability metadata returned by `provider_catalog`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ModelCapabilities {
    pub id: String,
    pub known: bool,
    pub default_effort: String,
    pub efforts: Vec<EffortOption>,
}

impl ModelCapabilities {
    pub fn from_json(v: &Value) -> Self {
        let efforts = v
            .get("reasoning_efforts")
            .and_then(Value::as_array)
            .map(|arr| {
                arr.iter()
                    .filter_map(|e| {
                        let val = e.get("value").and_then(Value::as_str)?;
                        let model = e.get("model").and_then(Value::as_str).unwrap_or("");
                        Some(EffortOption::new(val, model))
                    })
                    .collect()
            })
            .unwrap_or_default();
        Self {
            id: v
                .get("id")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            known: v
                .get("reasoning_known")
                .and_then(Value::as_bool)
                .unwrap_or(false),
            default_effort: v
                .get("default_reasoning_effort")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            efforts,
        }
    }

    pub fn has_variants(&self) -> bool {
        self.efforts.iter().any(|e| !e.model.is_empty())
    }

    pub fn option(&self, value: &str) -> Option<&EffortOption> {
        self.efforts.iter().find(|e| e.value == value)
    }
}

/// Kernel stores reasoning efforts normalized; only `"default"` means unset.
pub fn normalize_effort(effort: Option<&str>) -> String {
    match effort {
        None | Some("") | Some("default") => String::new(),
        Some(v) => v.to_string(),
    }
}

pub fn reasoning_label(value: Option<&str>, i18n: I18n) -> String {
    match value {
        None | Some("") | Some("default") => i18n.t("defaultLabel"),
        Some("off") | Some("none") => i18n.t("effortOff"),
        Some("minimal") => i18n.t("effortMinimal"),
        Some("low") => i18n.t("effortLow"),
        Some("medium") => i18n.t("effortMedium"),
        Some("high") => i18n.t("effortHigh"),
        Some("xhigh") => i18n.t("effortExtraHigh"),
        Some("max") => i18n.t("effortMax"),
        Some("ultra") => i18n.t("effortUltra"),
        Some(other) => other.to_string(),
    }
}
