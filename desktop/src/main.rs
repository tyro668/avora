#![cfg_attr(target_os = "windows", windows_subsystem = "windows")]

use avora_desktop::i18n::{I18n, detect_locale};
use avora_desktop::platform::{WindowsStartup, apply_macos_dock_icon, init_windows_process_guards};
use avora_desktop::theme::cpui_themes;
use avora_desktop::ui::AvoraApp;
use cpui::{Appearance, Bitmap, Options};

const APP_ICON_PNG: &[u8] = include_bytes!("../assets/brand/app_icon_512.png");

fn main() -> Result<(), cpui::Error> {
    let _instance_guard = match init_windows_process_guards() {
        WindowsStartup::Continue(guard) => guard,
        WindowsStartup::AlreadyRunning => return Ok(()),
        WindowsStartup::UpdateInProgress => std::process::exit(1),
    };

    let locale = detect_locale();
    let i18n = I18n::new(locale);
    let (light, dark) = cpui_themes();

    apply_macos_dock_icon(APP_ICON_PNG);

    // Keep the macOS title bar uncluttered; Windows shows "Avora".
    #[cfg(target_os = "macos")]
    let window_title = "";
    #[cfg(not(target_os = "macos"))]
    let window_title = "Avora";

    let mut options = Options::new(window_title)
        .size(1160, 740)
        .min_size(1050, 660)
        .centered()
        .appearance(Appearance::System)
        .themes(light, dark);

    if let Ok(icon) = Bitmap::from_png(APP_ICON_PNG) {
        options = options.icon(icon);
    }

    let app = AvoraApp::new(i18n);
    cpui::run(options, app)
}
