use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};

use crate::i18n::I18n;

/// Sets the macOS Dock application icon from PNG bytes so running the bare
/// binary (outside a `.app` bundle) displays the Avora icon instead of a
/// generic terminal icon. No-op on other platforms.
#[cfg(target_os = "macos")]
pub fn apply_macos_dock_icon(png_bytes: &[u8]) {
    use objc2::AnyThread;
    use objc2_app_kit::{NSApplication, NSImage};
    use objc2_foundation::{MainThreadMarker, NSData};

    let Some(mtm) = MainThreadMarker::new() else {
        return;
    };
    let data = NSData::with_bytes(png_bytes);
    if let Some(image) = NSImage::initWithData(NSImage::alloc(), &data) {
        let app = NSApplication::sharedApplication(mtm);
        unsafe {
            app.setApplicationIconImage(Some(&image));
        }
    }
}

#[cfg(not(target_os = "macos"))]
pub fn apply_macos_dock_icon(_png_bytes: &[u8]) {}

/// Toggles macOS Dock presence when hiding to or restoring from the menu bar
/// tray, matching `AppDelegate.swift` (`hideDock` / `showDock`).
#[cfg(target_os = "macos")]
pub fn set_macos_dock_visible(visible: bool, dock_icon_png: &[u8]) {
    use objc2_app_kit::{NSApplication, NSApplicationActivationPolicy};
    use objc2_foundation::MainThreadMarker;

    let Some(mtm) = MainThreadMarker::new() else {
        return;
    };
    let app = NSApplication::sharedApplication(mtm);
    let policy = if visible {
        NSApplicationActivationPolicy::Regular
    } else {
        NSApplicationActivationPolicy::Accessory
    };
    app.setActivationPolicy(policy);
    if visible {
        apply_macos_dock_icon(dock_icon_png);
    }
}

#[cfg(not(target_os = "macos"))]
pub fn set_macos_dock_visible(_visible: bool, _dock_icon_png: &[u8]) {}

/// Hides the macOS window title text (`titleVisibility = .hidden`) so the
/// top bar remains clean without redundant title text. No-op on other platforms.
#[cfg(target_os = "macos")]
pub fn hide_macos_window_titles() {
    use objc2_app_kit::{NSApplication, NSWindowTitleVisibility};
    use objc2_foundation::MainThreadMarker;

    let Some(mtm) = MainThreadMarker::new() else {
        return;
    };
    let app = NSApplication::sharedApplication(mtm);
    let windows = app.windows();
    for window in windows.iter() {
        window.setTitleVisibility(NSWindowTitleVisibility::Hidden);
    }
}

#[cfg(not(target_os = "macos"))]
pub fn hide_macos_window_titles() {}

/// Process startup outcome after applying Windows single-instance, DLL search,
/// and updater-gate guards.
pub enum WindowsStartup {
    Continue(WindowsInstanceGuard),
    AlreadyRunning,
    UpdateInProgress,
}

/// Keeps `Local\Avora.Desktop.SingleInstance` held until process exit on Windows.
pub struct WindowsInstanceGuard {
    #[cfg(target_os = "windows")]
    mutex: *mut std::ffi::c_void,
}

#[cfg(target_os = "windows")]
impl Drop for WindowsInstanceGuard {
    fn drop(&mut self) {
        if !self.mutex.is_null() {
            unsafe {
                win_guard::ReleaseMutex(self.mutex);
                win_guard::CloseHandle(self.mutex);
            }
            self.mutex = std::ptr::null_mut();
        }
    }
}

/// Restricts implicit DLL search paths to the application directory and
/// System32, enforces single-instance launch via `Local\Avora.Desktop.SingleInstance`,
/// and refuses startup while `Global\Avora.Desktop.Update` is held by the
/// external updater. No-op on non-Windows platforms.
#[cfg(target_os = "windows")]
pub fn init_windows_process_guards() -> WindowsStartup {
    const LOAD_LIBRARY_SEARCH_APPLICATION_DIR: u32 = 0x0000_0200;
    const LOAD_LIBRARY_SEARCH_SYSTEM32: u32 = 0x0000_0800;
    const ERROR_FILE_NOT_FOUND: u32 = 2;
    const ERROR_ALREADY_EXISTS: u32 = 183;
    const SYNCHRONIZE: u32 = 0x0010_0000;
    const ASFW_ANY: u32 = u32::MAX;
    const HWND_BROADCAST: isize = 0xFFFF;

    fn wide(s: &str) -> Vec<u16> {
        s.encode_utf16().chain(std::iter::once(0)).collect()
    }

    unsafe {
        win_guard::SetDefaultDllDirectories(
            LOAD_LIBRARY_SEARCH_APPLICATION_DIR | LOAD_LIBRARY_SEARCH_SYSTEM32,
        );

        let single_name = wide("Local\\Avora.Desktop.SingleInstance");
        let mutex = win_guard::CreateMutexW(std::ptr::null(), 1, single_name.as_ptr());
        if !mutex.is_null() && win_guard::GetLastError() == ERROR_ALREADY_EXISTS {
            let msg_name = wide("Avora.Desktop.Activate");
            let msg = win_guard::RegisterWindowMessageW(msg_name.as_ptr());
            if msg != 0 {
                win_guard::AllowSetForegroundWindow(ASFW_ANY);
                win_guard::PostMessageW(HWND_BROADCAST, msg, 0, 0);
            }
            win_guard::CloseHandle(mutex);
            return WindowsStartup::AlreadyRunning;
        }

        let update_name = wide("Global\\Avora.Desktop.Update");
        let update = win_guard::OpenMutexW(SYNCHRONIZE, 0, update_name.as_ptr());
        if !update.is_null() || win_guard::GetLastError() != ERROR_FILE_NOT_FOUND || mutex.is_null()
        {
            if !update.is_null() {
                win_guard::CloseHandle(update);
            }
            if !mutex.is_null() {
                win_guard::ReleaseMutex(mutex);
                win_guard::CloseHandle(mutex);
            }
            return WindowsStartup::UpdateInProgress;
        }

        WindowsStartup::Continue(WindowsInstanceGuard { mutex })
    }
}

#[cfg(target_os = "windows")]
mod win_guard {
    use std::ffi::c_void;

    #[link(name = "kernel32")]
    unsafe extern "system" {
        pub fn SetDefaultDllDirectories(directory_flags: u32) -> i32;
        pub fn CreateMutexW(
            attributes: *const c_void,
            initial_owner: i32,
            name: *const u16,
        ) -> *mut c_void;
        pub fn OpenMutexW(
            desired_access: u32,
            inherit_handle: i32,
            name: *const u16,
        ) -> *mut c_void;
        pub fn ReleaseMutex(handle: *mut c_void) -> i32;
        pub fn CloseHandle(handle: *mut c_void) -> i32;
        pub fn GetLastError() -> u32;
    }

    #[link(name = "user32")]
    unsafe extern "system" {
        pub fn RegisterWindowMessageW(name: *const u16) -> u32;
        pub fn AllowSetForegroundWindow(process_id: u32) -> i32;
        pub fn PostMessageW(hwnd: isize, msg: u32, wparam: usize, lparam: isize) -> i32;
    }
}

#[cfg(not(target_os = "windows"))]
pub fn init_windows_process_guards() -> WindowsStartup {
    WindowsStartup::Continue(WindowsInstanceGuard {})
}

/// Only allows `https` URLs or loopback `http` URLs without control/whitespace chars.
pub fn is_safe_external_url(raw: &str) -> bool {
    if raw.is_empty()
        || raw
            .bytes()
            .any(|b| b <= 0x1F || b == 0x7F || b.is_ascii_whitespace())
    {
        return false;
    }
    let Ok(parsed) = url::Url::parse(raw) else {
        return false;
    };
    let Some(host) = parsed.host_str() else {
        return false;
    };
    if host.is_empty() {
        return false;
    }
    match parsed.scheme().to_ascii_lowercase().as_str() {
        "https" => true,
        "http" => {
            let h = host.to_ascii_lowercase();
            let unbracketed = h.trim_start_matches('[').trim_end_matches(']');
            unbracketed == "localhost" || unbracketed == "::1" || is_ipv4_loopback(unbracketed)
        }
        _ => false,
    }
}

fn is_ipv4_loopback(host: &str) -> bool {
    let parts: Vec<&str> = host.split('.').collect();
    if parts.len() != 4 || parts[0] != "127" {
        return false;
    }
    parts[1..].iter().all(|p| p.parse::<u8>().is_ok())
}

/// Default kernel data directory (`os.UserConfigDir()/avora`).
pub fn data_dir_path() -> PathBuf {
    #[cfg(target_os = "windows")]
    {
        let app_data = std::env::var("APPDATA").unwrap_or_default();
        if app_data.is_empty() {
            PathBuf::new()
        } else {
            PathBuf::from(app_data).join("avora")
        }
    }
    #[cfg(target_os = "macos")]
    {
        let home = std::env::var("HOME").unwrap_or_default();
        if home.is_empty() {
            PathBuf::new()
        } else {
            PathBuf::from(home)
                .join("Library")
                .join("Application Support")
                .join("avora")
        }
    }
    #[cfg(all(not(target_os = "windows"), not(target_os = "macos")))]
    {
        if let Ok(xdg) = std::env::var("XDG_CONFIG_HOME") {
            if !xdg.is_empty() {
                return PathBuf::from(xdg).join("avora");
            }
        }
        let home = std::env::var("HOME").unwrap_or_default();
        if home.is_empty() {
            PathBuf::new()
        } else {
            PathBuf::from(home).join(".config").join("avora")
        }
    }
}

/// Opens a verified external URL in the platform default browser.
pub fn open_url(target: &str, i18n: I18n) -> Result<(), String> {
    if !is_safe_external_url(target) {
        return Err(i18n.t("blockedLink"));
    }
    let output = spawn_open(target).map_err(|e| i18n.fmt1("openFailed", "error", e))?;
    #[cfg(not(target_os = "windows"))]
    if !output.status.success() {
        let code = output.status.code().unwrap_or(-1);
        return Err(i18n.fmt1("openLinkExit", "code", code));
    }
    #[cfg(target_os = "windows")]
    let _ = output;
    Ok(())
}

/// Opens an existing local directory in the platform file manager.
pub fn open_directory(dir: &Path, i18n: I18n) -> Result<(), String> {
    if dir.as_os_str().is_empty() || !dir.is_dir() {
        return Err(i18n.fmt1("missingDirectory", "path", dir.display()));
    }
    let path_str = dir.to_string_lossy();
    let output = spawn_open(&path_str).map_err(|e| i18n.fmt1("openFailed", "error", e))?;
    #[cfg(not(target_os = "windows"))]
    if !output.status.success() {
        let code = output.status.code().unwrap_or(-1);
        return Err(i18n.fmt1("openDirectoryExit", "code", code));
    }
    #[cfg(target_os = "windows")]
    let _ = output;
    Ok(())
}

fn spawn_open(arg: &str) -> std::io::Result<std::process::Output> {
    #[cfg(target_os = "macos")]
    {
        Command::new("open").args(["--", arg]).output()
    }
    #[cfg(target_os = "windows")]
    {
        Command::new("explorer.exe").arg(arg).output()
    }
    #[cfg(all(not(target_os = "windows"), not(target_os = "macos")))]
    {
        Command::new("xdg-open").arg(arg).output()
    }
}

/// Copies UTF-8 text to the OS clipboard using native platform utilities.
pub fn copy_to_clipboard(text: &str) -> Result<(), String> {
    #[cfg(target_os = "macos")]
    let cmd = ("pbcopy", Vec::<&str>::new());
    #[cfg(target_os = "windows")]
    let cmd = ("cmd", vec!["/C", "clip"]);
    #[cfg(all(not(target_os = "windows"), not(target_os = "macos")))]
    let cmd = ("xclip", vec!["-selection", "clipboard"]);

    let mut command = Command::new(cmd.0);
    command
        .args(&cmd.1)
        .stdin(Stdio::piped())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    #[cfg(target_os = "windows")]
    {
        use std::os::windows::process::CommandExt;
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        command.creation_flags(CREATE_NO_WINDOW);
    }
    let mut child = command.spawn().map_err(|e| e.to_string())?;
    if let Some(mut stdin) = child.stdin.take() {
        stdin
            .write_all(text.as_bytes())
            .map_err(|e| e.to_string())?;
    }
    let status = child.wait().map_err(|e| e.to_string())?;
    if status.success() {
        Ok(())
    } else {
        Err(format!("clipboard command exited with {:?}", status.code()))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn validates_safe_external_urls() {
        assert!(is_safe_external_url("https://example.com/pair?code=123"));
        assert!(is_safe_external_url("http://localhost:8080/callback"));
        assert!(is_safe_external_url("http://127.0.0.1:9000/auth"));
        assert!(is_safe_external_url("http://[::1]:9000/auth"));

        assert!(!is_safe_external_url(""));
        assert!(!is_safe_external_url("http://example.com/insecure"));
        assert!(!is_safe_external_url("javascript:alert(1)"));
        assert!(!is_safe_external_url("file:///etc/passwd"));
        assert!(!is_safe_external_url("https://example.com/a b"));
        assert!(!is_safe_external_url("https://example.com/\nfoo"));
    }
}
