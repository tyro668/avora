use cpui::{Color, Theme};

use crate::status_contract::UiTone;

/// Avora design tokens matching `desktop/lib/tokens.dart` for both light and dark
/// appearances so all screens follow the active OS appearance automatically.
#[derive(Debug, Clone, Copy)]
pub struct AppTokens {
    pub bg: Color,
    pub surface: Color,
    pub subtle: Color,
    pub muted_bg: Color,
    pub border: Color,
    pub fg: Color,
    pub fg2: Color,
    pub fg3: Color,
    pub brand: Color,
    pub brand_fg: Color,
    pub brand50: Color,
    pub brand100: Color,
    pub success: Color,
    pub success50: Color,
    pub success200: Color,
    pub success_fg: Color,
    pub warning: Color,
    pub warning50: Color,
    pub warning200: Color,
    pub warning_fg: Color,
    pub danger: Color,
    pub danger50: Color,
    pub danger200: Color,
    pub danger_fg: Color,
    pub neutral: Color,
    pub neutral50: Color,
    pub checkbox_border: Color,
    pub scrim: Color,
    pub shadow: Color,
    pub type_codex: Color,
    pub type_openai: Color,
    pub type_anthropic: Color,
    pub type_mark_fg: Color,
}

impl AppTokens {
    pub const LIGHT: Self = Self {
        bg: Color::hex(0xFFFFFF),
        surface: Color::hex(0xFFFFFF),
        subtle: Color::hex(0xF8F9FB),
        muted_bg: Color::hex(0xF3F4F6),
        border: Color::hex(0xE5E7EB),
        fg: Color::hex(0x111827),
        fg2: Color::hex(0x4B5563),
        fg3: Color::hex(0x9CA3AF),
        brand: Color::hex(0x4D25D8),
        brand_fg: Color::hex(0xFFFFFF),
        brand50: Color::hex(0xF1EDFF),
        brand100: Color::hex(0xE4DCFF),
        success: Color::hex(0x16A34A),
        success50: Color::hex(0xECFDF5),
        success200: Color::hex(0xBBF7D0),
        success_fg: Color::hex(0x14532D),
        warning: Color::hex(0xD97706),
        warning50: Color::hex(0xFFFBEB),
        warning200: Color::hex(0xFDE68A),
        warning_fg: Color::hex(0x92400E),
        danger: Color::hex(0xDC2626),
        danger50: Color::hex(0xFEF2F2),
        danger200: Color::hex(0xFECACA),
        danger_fg: Color::hex(0x991B1B),
        neutral: Color::hex(0x6B7280),
        neutral50: Color::hex(0xF3F4F6),
        checkbox_border: Color::hex(0xC4C9D2),
        scrim: Color::hex(0x111827).alpha(0.40),
        shadow: Color::hex(0x111827).alpha(0.16),
        type_codex: Color::hex(0x111827),
        type_openai: Color::hex(0x10A37F),
        type_anthropic: Color::hex(0xC96442),
        type_mark_fg: Color::hex(0xFFFFFF),
    };

    pub const DARK: Self = Self {
        bg: Color::hex(0x0B0D12),
        surface: Color::hex(0x12151C),
        subtle: Color::hex(0x161A22),
        muted_bg: Color::hex(0x1C212B),
        border: Color::hex(0x262C38),
        fg: Color::hex(0xE5E7EB),
        fg2: Color::hex(0xA1A8B5),
        fg3: Color::hex(0x6B7280),
        brand: Color::hex(0xAB94FF),
        brand_fg: Color::hex(0x0C1224),
        brand50: Color::hex(0x211A3D),
        brand100: Color::hex(0x2E2457),
        success: Color::hex(0x4ADE80),
        success50: Color::hex(0x0F2A1B),
        success200: Color::hex(0x1F5134),
        success_fg: Color::hex(0x4ADE80),
        warning: Color::hex(0xFBBF24),
        warning50: Color::hex(0x2B2210),
        warning200: Color::hex(0x5A4515),
        warning_fg: Color::hex(0xFCD34D),
        danger: Color::hex(0xF87171),
        danger50: Color::hex(0x2D1414),
        danger200: Color::hex(0x5B2323),
        danger_fg: Color::hex(0xFCA5A5),
        neutral: Color::hex(0x9CA3AF),
        neutral50: Color::hex(0x1C212B),
        checkbox_border: Color::hex(0x4B5563),
        scrim: Color::hex(0x000000).alpha(0.60),
        shadow: Color::hex(0x000000).alpha(0.50),
        type_codex: Color::hex(0x374151),
        type_openai: Color::hex(0x10A37F),
        type_anthropic: Color::hex(0xC96442),
        type_mark_fg: Color::hex(0xFFFFFF),
    };

    pub fn from_theme(theme: &Theme) -> Self {
        if theme.is_dark() {
            Self::DARK
        } else {
            Self::LIGHT
        }
    }

    pub fn tone_colors(self, tone: UiTone) -> ToneColors {
        match tone {
            UiTone::Success => ToneColors {
                fg: self.success,
                text: self.success_fg,
                bg: self.success50,
                border: self.success200,
            },
            UiTone::Warning => ToneColors {
                fg: self.warning,
                text: self.warning_fg,
                bg: self.warning50,
                border: self.warning200,
            },
            UiTone::Danger => ToneColors {
                fg: self.danger,
                text: self.danger_fg,
                bg: self.danger50,
                border: self.danger200,
            },
            UiTone::Brand => ToneColors {
                fg: self.brand,
                text: self.brand,
                bg: self.brand50,
                border: self.brand100,
            },
            UiTone::Neutral => ToneColors {
                fg: self.neutral,
                text: self.fg2,
                bg: self.neutral50,
                border: self.border,
            },
        }
    }
}

#[derive(Debug, Clone, Copy)]
pub struct ToneColors {
    pub fg: Color,
    pub text: Color,
    pub bg: Color,
    pub border: Color,
}

/// Builds matched Light & Dark `cpui::Theme` values using Avora's design tokens.
pub fn cpui_themes() -> (Theme, Theme) {
    let l = AppTokens::LIGHT;
    let light = Theme {
        background: l.bg,
        foreground: l.fg,
        surface: l.surface,
        muted: l.subtle,
        muted_foreground: l.fg2,
        border: l.border,
        border_strong: l.checkbox_border,
        accent: l.brand,
        accent_hover: Color::hex(0x411EC0),
        accent_active: Color::hex(0x3617A8),
        accent_foreground: l.brand_fg,
        secondary: l.muted_bg,
        secondary_foreground: l.fg,
        danger: l.danger,
        danger_hover: Color::hex(0xB91C1C),
        danger_active: Color::hex(0x991B1B),
        danger_foreground: Color::hex(0xFFFFFF),
        success: l.success,
        success_foreground: l.success_fg,
        warning: l.warning,
        warning_foreground: l.warning_fg,
        ring: l.brand.alpha(0.28),
        shadow: l.shadow,
        scrim: l.scrim,
        selection: l.brand.alpha(0.20),
        radius_sm: 6.0,
        radius: 8.0,
        radius_lg: 12.0,
        control_height_sm: 28.0,
        control_height: 32.0,
        control_height_lg: 36.0,
        ..Theme::light()
    };

    let d = AppTokens::DARK;
    let dark = Theme {
        background: d.bg,
        foreground: d.fg,
        surface: d.surface,
        muted: d.subtle,
        muted_foreground: d.fg2,
        border: d.border,
        border_strong: d.checkbox_border,
        accent: d.brand,
        accent_hover: Color::hex(0xBBA8FF),
        accent_active: Color::hex(0x9578FF),
        accent_foreground: d.brand_fg,
        secondary: d.muted_bg,
        secondary_foreground: d.fg,
        danger: d.danger,
        danger_hover: Color::hex(0xFCA5A5),
        danger_active: Color::hex(0xEF4444),
        danger_foreground: Color::hex(0x0C1224),
        success: d.success,
        success_foreground: d.success_fg,
        warning: d.warning,
        warning_foreground: d.warning_fg,
        ring: d.brand.alpha(0.36),
        shadow: d.shadow,
        scrim: d.scrim,
        selection: d.brand.alpha(0.28),
        radius_sm: 6.0,
        radius: 8.0,
        radius_lg: 12.0,
        control_height_sm: 28.0,
        control_height: 32.0,
        control_height_lg: 36.0,
        ..Theme::dark()
    };

    (light, dark)
}
