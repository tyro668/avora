use std::sync::mpsc::{self, Receiver};

use cpui::{Bitmap, Waker};
use tray_icon::menu::{Menu, MenuEvent, MenuId, MenuItem, PredefinedMenuItem};
use tray_icon::{Icon, TrayIcon, TrayIconBuilder};

use crate::i18n::I18n;

#[cfg(target_os = "macos")]
const TRAY_PNG: &[u8] = include_bytes!("../assets/brand/tray_mark@2x.png");
#[cfg(not(target_os = "macos"))]
const TRAY_PNG: &[u8] = include_bytes!("../assets/brand/avora_mark.png");

/// Commands dispatched from the native system tray / menu bar to `App::update`.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum TrayCommand {
    ShowSettings,
    CheckUpdate,
    Quit,
}

/// Holds the OS tray icon handle alive for the lifetime of the application.
pub struct SystemTray {
    _tray: TrayIcon,
    rx: Receiver<TrayCommand>,
}

impl SystemTray {
    /// Initializes the OS tray icon on the main thread (must be called after
    /// the platform event loop has started).
    pub fn init(i18n: I18n, waker: Waker) -> Result<Self, String> {
        let settings_id = MenuId::new("avora.settings");
        let update_id = MenuId::new("avora.update");
        let quit_id = MenuId::new("avora.quit");

        let menu = Menu::new();
        let settings_item =
            MenuItem::with_id(settings_id.clone(), i18n.t("traySettings"), true, None);
        let update_item = MenuItem::with_id(update_id.clone(), i18n.t("updateCheck"), true, None);
        let quit_item = MenuItem::with_id(quit_id.clone(), i18n.t("trayQuit"), true, None);
        menu.append(&settings_item).map_err(|e| e.to_string())?;
        menu.append(&update_item).map_err(|e| e.to_string())?;
        menu.append(&PredefinedMenuItem::separator())
            .map_err(|e| e.to_string())?;
        menu.append(&quit_item).map_err(|e| e.to_string())?;

        let (tx, rx) = mpsc::channel();
        MenuEvent::set_event_handler(Some(move |event: MenuEvent| {
            let cmd = if event.id == settings_id {
                Some(TrayCommand::ShowSettings)
            } else if event.id == update_id {
                Some(TrayCommand::CheckUpdate)
            } else if event.id == quit_id {
                Some(TrayCommand::Quit)
            } else {
                None
            };
            if let Some(cmd) = cmd {
                let _ = tx.send(cmd);
                waker.wake();
            }
        }));

        let mut builder = TrayIconBuilder::new()
            .with_menu(Box::new(menu))
            .with_tooltip(i18n.t("brand"));

        if let Some(icon) = build_tray_icon() {
            builder = builder.with_icon(icon);
            #[cfg(target_os = "macos")]
            {
                builder = builder.with_icon_as_template(true);
            }
        }

        let tray = builder.build().map_err(|e| e.to_string())?;
        Ok(Self { _tray: tray, rx })
    }

    pub fn poll_commands(&self) -> Vec<TrayCommand> {
        self.rx.try_iter().collect()
    }
}

fn build_tray_icon() -> Option<Icon> {
    let bitmap = Bitmap::from_png(TRAY_PNG).ok()?;
    let (w, h) = bitmap.size();
    Icon::from_rgba(bitmap.rgba().to_vec(), w, h).ok()
}
