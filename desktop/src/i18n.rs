use std::collections::HashMap;
use std::sync::OnceLock;

const EN_ARB: &str = include_str!("../assets/l10n/app_en.arb");
const ZH_ARB: &str = include_str!("../assets/l10n/app_zh.arb");

/// Supported UI languages. Translations come from `assets/l10n/app_*.arb`.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash)]
pub enum Locale {
    En,
    Zh,
}

impl Locale {
    pub const fn code(self) -> &'static str {
        match self {
            Locale::En => "en",
            Locale::Zh => "zh",
        }
    }
}

/// Resolves the UI locale once at launch: `AVORA_LANG` override takes priority
/// when valid (`zh` / `en`), otherwise falls back to the system locale (`zh*`
/// -> Simplified Chinese, everything else -> English).
pub fn resolve_locale(system: &str, override_env: Option<&str>) -> Locale {
    let candidates = [override_env.unwrap_or(""), system];
    for raw in candidates {
        let primary = raw
            .trim()
            .to_ascii_lowercase()
            .split(['-', '_', '.'])
            .next()
            .unwrap_or("")
            .to_string();
        match primary.as_str() {
            "zh" => return Locale::Zh,
            "en" => return Locale::En,
            _ => {}
        }
    }
    Locale::En
}

/// Detects the effective locale from `AVORA_LANG` and the OS locale.
pub fn detect_locale() -> Locale {
    let override_env = std::env::var("AVORA_LANG").ok();
    let system = sys_locale::get_locale().unwrap_or_else(|| "en".to_string());
    resolve_locale(&system, override_env.as_deref())
}

fn parse_arb(raw: &str) -> HashMap<String, String> {
    let parsed: serde_json::Value =
        serde_json::from_str(raw).expect("embedded ARB translation file must be valid JSON");
    let mut map = HashMap::new();
    if let Some(obj) = parsed.as_object() {
        for (k, v) in obj {
            if k.starts_with('@') {
                continue;
            }
            if let Some(text) = v.as_str() {
                map.insert(k.clone(), text.to_string());
            }
        }
    }
    map
}

fn catalog(locale: Locale) -> &'static HashMap<String, String> {
    static EN_MAP: OnceLock<HashMap<String, String>> = OnceLock::new();
    static ZH_MAP: OnceLock<HashMap<String, String>> = OnceLock::new();
    match locale {
        Locale::En => EN_MAP.get_or_init(|| parse_arb(EN_ARB)),
        Locale::Zh => ZH_MAP.get_or_init(|| parse_arb(ZH_ARB)),
    }
}

/// Lightweight handle for looking up localized strings and formatting named
/// `{placeholder}` parameters.
#[derive(Debug, Clone, Copy)]
pub struct I18n {
    locale: Locale,
}

impl I18n {
    pub const fn new(locale: Locale) -> Self {
        Self { locale }
    }

    pub const fn locale(self) -> Locale {
        self.locale
    }

    pub const fn language_code(self) -> &'static str {
        self.locale.code()
    }

    /// Returns the localized message for `key` (or falls back to English / key).
    pub fn t(self, key: &str) -> String {
        catalog(self.locale)
            .get(key)
            .or_else(|| catalog(Locale::En).get(key))
            .cloned()
            .unwrap_or_else(|| key.to_string())
    }

    /// Formats a localized message replacing `{name}` placeholders.
    pub fn fmt(self, key: &str, args: &[(&str, String)]) -> String {
        let mut out = self.t(key);
        for (name, value) in args {
            let token = format!("{{{name}}}");
            out = out.replace(&token, value);
        }
        out
    }

    /// Convenience helper for single-placeholder messages.
    pub fn fmt1(self, key: &str, name: &str, value: impl ToString) -> String {
        self.fmt(key, &[(name, value.to_string())])
    }

    /// Convenience helper for two-placeholder messages.
    pub fn fmt2(
        self,
        key: &str,
        n1: &str,
        v1: impl ToString,
        n2: &str,
        v2: impl ToString,
    ) -> String {
        self.fmt(key, &[(n1, v1.to_string()), (n2, v2.to_string())])
    }

    /// Convenience helper for three-placeholder messages.
    #[allow(clippy::too_many_arguments)]
    pub fn fmt3(
        self,
        key: &str,
        n1: &str,
        v1: impl ToString,
        n2: &str,
        v2: impl ToString,
        n3: &str,
        v3: impl ToString,
    ) -> String {
        self.fmt(
            key,
            &[
                (n1, v1.to_string()),
                (n2, v2.to_string()),
                (n3, v3.to_string()),
            ],
        )
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::collections::HashSet;

    fn extract_placeholders(text: &str) -> HashSet<String> {
        let mut out = HashSet::new();
        let bytes = text.as_bytes();
        let mut i = 0;
        while i < bytes.len() {
            if bytes[i] == b'{'
                && let Some(end) = text[i + 1..].find('}')
            {
                let name = &text[i + 1..i + 1 + end];
                if !name.is_empty() && name.chars().all(|c| c.is_alphanumeric() || c == '_') {
                    out.insert(name.to_string());
                }
                i += end + 2;
                continue;
            }
            i += 1;
        }
        out
    }

    #[test]
    fn resolves_system_variants_override_and_fallback() {
        assert_eq!(resolve_locale("zh-CN", None), Locale::Zh);
        assert_eq!(resolve_locale("fr", None), Locale::En);
        assert_eq!(resolve_locale("fr", Some(" ZH-Hans ")), Locale::Zh);
        assert_eq!(resolve_locale("zh_CN", Some("en_US.UTF-8")), Locale::En);
        assert_eq!(resolve_locale("zh", Some("unsupported")), Locale::Zh);
    }

    #[test]
    fn translations_and_placeholders_stay_in_sync() {
        let en = catalog(Locale::En);
        let zh = catalog(Locale::Zh);
        let en_keys: HashSet<&String> = en.keys().collect();
        let zh_keys: HashSet<&String> = zh.keys().collect();
        assert_eq!(en_keys, zh_keys, "en and zh ARB keys must match");

        for (key, en_val) in en {
            let has_cjk = en_val
                .chars()
                .any(|c| ('\u{3400}'..='\u{9fff}').contains(&c));
            assert!(
                !has_cjk,
                "English key `{key}` contains CJK characters: {en_val}"
            );
            let zh_val = &zh[key];
            assert_eq!(
                extract_placeholders(en_val),
                extract_placeholders(zh_val),
                "placeholder mismatch for key `{key}`"
            );
        }
    }

    #[test]
    fn brand_and_tray_labels_follow_locale() {
        let zh = I18n::new(Locale::Zh);
        assert_eq!(zh.t("brand"), "Avora · 安若拉");
        assert_eq!(zh.t("traySettings"), "配置");
        assert_eq!(zh.t("trayQuit"), "退出");

        let en = I18n::new(Locale::En);
        assert_eq!(en.t("brand"), "Avora");
        assert_eq!(en.t("traySettings"), "Settings");
        assert_eq!(en.t("trayQuit"), "Quit");
    }
}
