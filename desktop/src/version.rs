use crate::i18n::I18n;

/// App version injected via `AVORA_VERSION` at compile time, falling back to
/// the crate version from `Cargo.toml`.
pub const APP_VERSION: &str = match option_env!("AVORA_VERSION") {
    Some(v) if !v.is_empty() => v,
    _ => env!("CARGO_PKG_VERSION"),
};

/// Build number injected via `AVORA_BUILD` during release packaging.
pub const APP_BUILD: &str = match option_env!("AVORA_BUILD") {
    Some(v) => v,
    None => "",
};

/// Git commit hash injected via `AVORA_COMMIT` during release packaging.
pub const APP_COMMIT: &str = match option_env!("AVORA_COMMIT") {
    Some(v) => v,
    None => "",
};

/// macOS update distribution mode injected at build time (`disabled` / `adhoc`).
pub const APP_MAC_UPDATE_MODE: &str = match option_env!("AVORA_MAC_UPDATE_MODE") {
    Some(v) if !v.is_empty() => v,
    _ => "disabled",
};

/// Human-readable version label shown on the status bar.
pub fn app_version_label(i18n: &I18n) -> String {
    let trimmed = APP_VERSION.trim();
    let brand = i18n.t("brand");
    if trimmed.is_empty() {
        return brand;
    }
    if trimmed.starts_with('v') {
        format!("{brand} {trimmed}")
    } else {
        format!("{brand} v{trimmed}")
    }
}
