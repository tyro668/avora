use std::env;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;

fn main() {
    println!("cargo:rerun-if-env-changed=AVORA_VERSION");
    println!("cargo:rerun-if-env-changed=AVORA_BUILD");
    println!("cargo:rerun-if-env-changed=AVORA_COMMIT");
    println!("cargo:rerun-if-env-changed=AVORA_MAC_UPDATE_MODE");

    if env::var("CARGO_CFG_TARGET_OS").as_deref() == Ok("windows") {
        embed_windows_resources();
    }
}

fn embed_windows_resources() {
    let manifest_dir = PathBuf::from(env::var("CARGO_MANIFEST_DIR").expect("CARGO_MANIFEST_DIR"));
    let win_dir = manifest_dir
        .parent()
        .expect("repo root")
        .join("packaging")
        .join("windows");
    let icon_path = win_dir.join("app_icon.ico");
    let app_manifest = win_dir.join("Avora.exe.manifest");

    println!("cargo:rerun-if-changed={}", icon_path.display());
    println!("cargo:rerun-if-changed={}", app_manifest.display());

    let version_str = env::var("AVORA_VERSION")
        .ok()
        .filter(|v| !v.trim().is_empty())
        .unwrap_or_else(|| env::var("CARGO_PKG_VERSION").unwrap_or_else(|_| "0.0.0".to_string()));
    let build_num: u16 = env::var("AVORA_BUILD")
        .ok()
        .and_then(|v| v.trim().parse::<u64>().ok())
        .map(|n| n.min(u16::MAX as u64) as u16)
        .unwrap_or(0);
    let (major, minor, patch) = parse_version_triplet(&version_str);

    let out_dir = PathBuf::from(env::var("OUT_DIR").expect("OUT_DIR"));
    let rc_path = out_dir.join("avora.rc");
    let rc_content = format!(
        r#"#pragma code_page(65001)

1 ICON "{icon}"
1 24 "{manifest}"

1 VERSIONINFO
 FILEVERSION {major},{minor},{patch},{build_num}
 PRODUCTVERSION {major},{minor},{patch},{build_num}
 FILEFLAGSMASK 0x3fL
 FILEFLAGS 0x0L
 FILEOS 0x40004L
 FILETYPE 0x1L
 FILESUBTYPE 0x0L
BEGIN
    BLOCK "StringFileInfo"
    BEGIN
        BLOCK "040904b0"
        BEGIN
            VALUE "CompanyName", "dev.avora\0"
            VALUE "FileDescription", "Avora\0"
            VALUE "FileVersion", "{ver}\0"
            VALUE "InternalName", "Avora\0"
            VALUE "LegalCopyright", "Copyright (C) 2026 dev.avora. All rights reserved.\0"
            VALUE "OriginalFilename", "Avora.exe\0"
            VALUE "ProductName", "Avora\0"
            VALUE "ProductVersion", "{ver}\0"
        END
    END
    BLOCK "VarFileInfo"
    BEGIN
        VALUE "Translation", 0x409, 1200
    END
END
"#,
        icon = escape_rc_string(&icon_path),
        manifest = escape_rc_string(&app_manifest),
        ver = version_str.replace('\\', "\\\\").replace('"', "\\\""),
    );
    fs::write(&rc_path, rc_content).expect("write avora.rc");

    let target_env = env::var("CARGO_CFG_TARGET_ENV").unwrap_or_default();
    if target_env == "msvc" {
        let rc_exe = find_msvc_rc().expect("Windows SDK rc.exe not found");
        let res_path = out_dir.join("avora.res");
        let status = Command::new(&rc_exe)
            .arg("/nologo")
            .arg("/fo")
            .arg(&res_path)
            .arg(&rc_path)
            .status()
            .expect("invoke rc.exe");
        assert!(status.success(), "rc.exe failed with status {status}");
        println!(
            "cargo:rustc-link-arg-bin=avora-desktop={}",
            res_path.display()
        );
    } else {
        let windres = find_windres().expect("windres not found for GNU Windows target");
        let obj_path = out_dir.join("avora_res.o");
        let status = Command::new(&windres)
            .arg("-i")
            .arg(&rc_path)
            .arg("-o")
            .arg(&obj_path)
            .arg("-O")
            .arg("coff")
            .status()
            .expect("invoke windres");
        assert!(status.success(), "windres failed with status {status}");
        println!(
            "cargo:rustc-link-arg-bin=avora-desktop={}",
            obj_path.display()
        );
    }
}

fn parse_version_triplet(raw: &str) -> (u16, u16, u16) {
    let core = raw.split(['-', '+']).next().unwrap_or("0.0.0");
    let mut parts = core.split('.').map(|p| p.parse::<u16>().unwrap_or(0));
    (
        parts.next().unwrap_or(0),
        parts.next().unwrap_or(0),
        parts.next().unwrap_or(0),
    )
}

fn escape_rc_string(path: &Path) -> String {
    path.to_string_lossy()
        .replace('\\', "\\\\")
        .replace('"', "\\\"")
}

fn find_msvc_rc() -> Option<PathBuf> {
    if command_exists("rc.exe") {
        return Some(PathBuf::from("rc.exe"));
    }
    let arch_dir = match env::var("CARGO_CFG_TARGET_ARCH").as_deref() {
        Ok("aarch64") => "arm64",
        Ok("x86") => "x86",
        _ => "x64",
    };
    let mut candidates = Vec::new();
    for env_key in ["ProgramFiles(x86)", "ProgramFiles"] {
        let Ok(root) = env::var(env_key) else {
            continue;
        };
        let kits_bin = PathBuf::from(root)
            .join("Windows Kits")
            .join("10")
            .join("bin");
        let Ok(entries) = fs::read_dir(&kits_bin) else {
            continue;
        };
        for entry in entries.flatten() {
            let rc = entry.path().join(arch_dir).join("rc.exe");
            if rc.is_file() {
                candidates.push(rc);
            }
        }
        let direct = kits_bin.join(arch_dir).join("rc.exe");
        if direct.is_file() {
            candidates.push(direct);
        }
    }
    candidates.sort();
    candidates.pop()
}

fn find_windres() -> Option<PathBuf> {
    for candidate in ["windres", "x86_64-w64-mingw32-windres"] {
        if command_exists(candidate) {
            return Some(PathBuf::from(candidate));
        }
    }
    None
}

fn command_exists(cmd: &str) -> bool {
    Command::new(cmd)
        .arg("/?")
        .stdout(std::process::Stdio::null())
        .stderr(std::process::Stdio::null())
        .status()
        .is_ok()
}
