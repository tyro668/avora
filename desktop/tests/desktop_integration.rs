use std::path::PathBuf;
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::Duration;

use avora_desktop::backend_catalog::BackendCatalog;
use avora_desktop::i18n::{I18n, Locale};
use avora_desktop::native_api::{FfiTransport, NativeApi, NativeTransport};
use avora_desktop::theme::cpui_themes;
use avora_desktop::ui::AvoraApp;
use cpui::{Context, Offscreen};
use serde_json::{Value, json};

/// Mock kernel transport returning realistic multi-SaaS status, adapters, usage, and live tasks.
struct MockKernel {
    locale: Locale,
    calls: Mutex<Vec<String>>,
}

impl MockKernel {
    fn new(locale: Locale) -> Self {
        Self {
            locale,
            calls: Mutex::new(Vec::new()),
        }
    }
}

impl NativeTransport for MockKernel {
    fn identity(&self) -> Result<Value, String> {
        Ok(json!({
            "product": "kernel",
            "current": "2.1.23",
            "build": "233",
            "commit": "mock"
        }))
    }

    fn start(&self, _payload: &Value) -> Result<Value, String> {
        self.calls.lock().unwrap().push("start".to_string());
        Ok(self.mock_status())
    }

    fn call(&self, payload: &Value) -> Result<Value, String> {
        let action = payload
            .get("action")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string();
        self.calls.lock().unwrap().push(action.clone());
        match action.as_str() {
            "backends" => Ok(json!([
                {
                    "short": "codex",
                    "type": "codex_app_server",
                    "name": "Codex",
                    "label": if self.locale == Locale::Zh { "ChatGPT 订阅" } else { "ChatGPT Subscription" },
                    "executable": "codex",
                    "efforts": ["low", "medium", "high"],
                    "limits": { "context_window": false, "max_output": false }
                },
                {
                    "short": "openai",
                    "type": "openai_compatible",
                    "name": "OpenAI",
                    "label": if self.locale == Locale::Zh { "OpenAI 兼容协议" } else { "OpenAI-Compatible" },
                    "needs_api_key": true,
                    "cloud": true,
                    "efforts": ["low", "medium", "high"],
                    "limits": {
                        "context_window": true,
                        "max_output": true,
                        "max_output_via": "max_completion_tokens",
                        "default_max_output": 8192
                    }
                },
                {
                    "short": "anthropic",
                    "type": "anthropic_compatible",
                    "name": "Anthropic",
                    "label": if self.locale == Locale::Zh { "Anthropic 兼容协议" } else { "Anthropic-Compatible" },
                    "needs_api_key": true,
                    "cloud": true,
                    "limits": { "context_window": true, "max_output": true, "default_max_output": 4096 }
                },
                {
                    "short": "ollama",
                    "type": "ollama_http",
                    "name": "Ollama",
                    "label": "Ollama",
                    "default_base_url": "http://127.0.0.1:11434",
                    "limits": { "context_window": true, "context_detect": "Ollama /api/show", "max_output": true }
                }
            ])),
            "status" => Ok(self.mock_status()),
            "list_adapters" => Ok(json!({
                "adapters": [
                    {
                        "id": "a_codex",
                        "name": "gpt-5-codex",
                        "type": "codex_app_server",
                        "provider": "codex",
                        "codex_bin": "codex",
                        "models": ["gpt-5-codex"],
                        "reasoning_effort": "medium",
                        "is_default": true,
                        "enabled": true,
                        "health": "ready",
                        "limits": {
                            "context_window": { "state": "unknown" },
                            "max_output_tokens": { "state": "unknown" }
                        }
                    },
                    {
                        "id": "a_openai",
                        "name": "deepseek-chat",
                        "type": "openai_compatible",
                        "provider": "openai",
                        "base_url": "https://api.deepseek.com/v1",
                        "has_api_key": true,
                        "models": ["deepseek-chat"],
                        "enabled": true,
                        "health": "ready",
                        "limits": {
                            "context_window": { "state": "user", "value": 65536 },
                            "max_output_tokens": { "state": "avora_default", "value": 8192 }
                        }
                    },
                    {
                        "id": "a_claude",
                        "name": "claude-sonnet-4-5",
                        "type": "anthropic_compatible",
                        "provider": "anthropic",
                        "base_url": "https://api.anthropic.com",
                        "has_api_key": true,
                        "models": ["claude-sonnet-4-5"],
                        "enabled": true,
                        "health": "unavailable",
                        "health_error": "connection refused"
                    }
                ]
            })),
            "usage_stats" => Ok(json!({
                "buckets": [
                    {
                        "adapter": "a_codex",
                        "prompt_tokens": 1_280_000,
                        "completion_tokens": 210_400,
                        "total_tokens": 1_490_400
                    },
                    {
                        "adapter": "a_openai",
                        "prompt_tokens": 402_100,
                        "completion_tokens": 88_200,
                        "total_tokens": 490_300
                    }
                ]
            })),
            "live_tasks" => Ok(json!({
                "seq": 1,
                "changed": true,
                "tasks": [
                    {
                        "key": "b_1:t_1",
                        "task_id": "t_1",
                        "connection_id": "b_1",
                        "saas_name": "九数云测试平台",
                        "adapter_id": "a_codex",
                        "scheme_name": "gemini-4-hydrogen-preview",
                        "adapter_type": "antigravity_acp",
                        "model": "gemini-4-hydrogen-thinking-max",
                        "status": "running",
                        "started_at": chrono::Utc::now().timestamp_millis() - 14900,
                        "offset": 0,
                        "delta": "",
                        "next_offset": 0,
                        "thought_started": true,
                        "thought_offset": 0,
                        "thought_delta": "Target vector graphics require a structured composition. Checking status contract and layout priorities.",
                        "thought_next_offset": 103
                    }
                ]
            })),
            "stop" => Ok(Value::Null),
            _ => Ok(json!({})),
        }
    }

    fn is_real_native(&self) -> bool {
        false
    }
}

impl MockKernel {
    fn mock_status(&self) -> Value {
        json!({
            "protocol": "lmbp",
            "device_name": "MacBook-Pro",
            "paired": true,
            "running_tasks": 3,
            "max_concurrency": 4,
            "connections": [
                {
                    "id": "b_7f3a91",
                    "saas_name": "Acme Chat",
                    "issuer": "https://gw.acme.example",
                    "tenant": "acme",
                    "device_id": "dev_1",
                    "state": "online",
                    "connected": true,
                    "running_tasks": 2,
                    "max_concurrency": 4,
                    "allow": ["a_codex/gpt-5-codex", "a_openai/deepseek-chat"],
                    "paused": false,
                    "transport": "wss",
                    "e2ee": true
                },
                {
                    "id": "b_c20e44",
                    "saas_name": "Beta Notes",
                    "issuer": "https://gw.beta.example",
                    "tenant": "beta",
                    "device_id": "dev_1",
                    "state": "revoked",
                    "connected": false,
                    "running_tasks": 0,
                    "max_concurrency": 2,
                    "allow": [],
                    "paused": false,
                    "last_error": "401 unauthorized"
                }
            ]
        })
    }
}

fn dump_snapshot_if_requested(name: &str, snapshot: &cpui::Snapshot) {
    let Ok(dir) = std::env::var("AVORA_DUMP_PREVIEW_DIR") else {
        return;
    };
    if dir.is_empty() {
        return;
    }
    let dir_path = PathBuf::from(dir);
    let _ = std::fs::create_dir_all(&dir_path);
    let path = dir_path.join(format!("{name}.ppm"));
    // Write a simple binary PPM (P6) so we can convert or inspect with zero extra crates.
    let mut bytes = format!("P6\n{} {}\n255\n", snapshot.width, snapshot.height).into_bytes();
    bytes.reserve(snapshot.pixels.len() * 3);
    for &px in &snapshot.pixels {
        let r = ((px >> 16) & 0xff) as u8;
        let g = ((px >> 8) & 0xff) as u8;
        let b = (px & 0xff) as u8;
        bytes.push(r);
        bytes.push(g);
        bytes.push(b);
    }
    let _ = std::fs::write(path, bytes);
}

#[test]
fn offscreen_renders_workspace_in_light_and_dark_both_locales() {
    let (light, dark) = cpui_themes();
    for (locale, lang_tag) in [(Locale::Zh, "zh"), (Locale::En, "en")] {
        for (theme, mode_tag) in [(light, "light"), (dark, "dark")] {
            let mock = Arc::new(MockKernel::new(locale));
            let mut app = AvoraApp::with_transport(I18n::new(locale), mock.clone());
            let mut target = Offscreen::new(1160.0, 740.0, 1.0).expect("offscreen target");
            let mut ctx = Context::new(theme);

            // First frame kicks off async boot; wait briefly for worker thread to deliver events.
            ctx.frame(&mut target, &mut app);
            for _ in 0..20 {
                thread::sleep(Duration::from_millis(15));
                ctx.frame(&mut target, &mut app);
            }

            let snap = target.snapshot();
            assert_eq!((snap.width, snap.height), (1160, 740));
            // Verify non-blank UI was actually rendered (multiple distinct pixel colors).
            let first = snap.pixels[0];
            assert!(
                snap.pixels.iter().any(|&p| p != first),
                "rendered frame should contain UI content"
            );
            dump_snapshot_if_requested(&format!("workspace_{lang_tag}_{mode_tag}"), snap);

            let calls = mock.calls.lock().unwrap();
            assert!(calls.iter().any(|c| c == "backends"));
            assert!(calls.iter().any(|c| c == "start"));
            assert!(calls.iter().any(|c| c == "status"));
            assert!(calls.iter().any(|c| c == "list_adapters"));
        }
    }
}

#[test]
fn offscreen_renders_editor_connections_usage_and_live_tasks() {
    let (light, _) = cpui_themes();
    let mock = Arc::new(MockKernel::new(Locale::Zh));
    let mut app = AvoraApp::with_transport(I18n::new(Locale::Zh), mock);
    let mut target = Offscreen::new(1160.0, 740.0, 1.0).expect("offscreen target");
    let mut ctx = Context::new(light);

    let pump = |ctx: &mut Context, target: &mut Offscreen, app: &mut AvoraApp| {
        ctx.frame(target, app);
        for _ in 0..15 {
            thread::sleep(Duration::from_millis(12));
            ctx.frame(target, app);
        }
    };

    pump(&mut ctx, &mut target, &mut app);

    // 1. Profile Editor
    app.open_highlighted_editor();
    pump(&mut ctx, &mut target, &mut app);
    dump_snapshot_if_requested("editor_zh_light", target.snapshot());

    // 2. Remote Connections dialog
    app.open_connections();
    pump(&mut ctx, &mut target, &mut app);
    dump_snapshot_if_requested("connections_zh_light", target.snapshot());

    // 3. Usage dialog (fresh instance so modal isn't stacked over connections)
    let mock_usage = Arc::new(MockKernel::new(Locale::Zh));
    let mut app_usage = AvoraApp::with_transport(I18n::new(Locale::Zh), mock_usage);
    let mut ctx_usage = Context::new(light);
    pump(&mut ctx_usage, &mut target, &mut app_usage);
    app_usage.open_usage();
    pump(&mut ctx_usage, &mut target, &mut app_usage);
    dump_snapshot_if_requested("usage_zh_light", target.snapshot());

    // 4. Live Tasks streaming dialog
    let mock_live = Arc::new(MockKernel::new(Locale::Zh));
    let mut app_live = AvoraApp::with_transport(I18n::new(Locale::Zh), mock_live);
    let mut ctx_live = Context::new(light);
    pump(&mut ctx_live, &mut target, &mut app_live);
    app_live.open_live_tasks();
    pump(&mut ctx_live, &mut target, &mut app_live);
    dump_snapshot_if_requested("live_tasks_zh_light", target.snapshot());
}

#[test]
fn backends_fixture_parses_all_builtin_backends() {
    let raw = std::fs::read_to_string(PathBuf::from("tests/fixtures/backends.json"))
        .expect("read tests/fixtures/backends.json");
    let entries: Vec<Value> = serde_json::from_str(&raw).expect("parse backends fixture");
    let catalog = BackendCatalog::from_json_list(&entries);
    let i18n = I18n::new(Locale::Zh);
    for expected in [
        "codex_app_server",
        "grok_build",
        "antigravity_acp",
        "openai_compatible",
        "anthropic_compatible",
        "ollama_http",
    ] {
        assert!(
            catalog.for_type(Some(expected), i18n).known,
            "missing builtin backend in fixture: {expected}"
        );
    }
}

#[test]
fn real_go_kernel_ffi_round_trip() {
    let default_lib = if cfg!(target_os = "windows") {
        "../build/kernel/debug/avora.dll"
    } else if cfg!(target_os = "macos") {
        "../build/kernel/debug/libavora.dylib"
    } else {
        "../build/kernel/debug/libavora.so"
    };
    let lib_path = std::env::var("AVORA_NATIVE_LIB")
        .map(PathBuf::from)
        .unwrap_or_else(|_| PathBuf::from(default_lib));
    if !lib_path.exists() {
        eprintln!(
            "skipping live Go FFI check because {} is not built",
            lib_path.display()
        );
        return;
    }

    let i18n = I18n::new(Locale::Zh);
    let transport = Arc::new(FfiTransport::load_from(&lib_path, i18n).expect("load libavora"));
    let api = NativeApi::new(transport, i18n);

    // Build identity & localized backends work before starting the kernel.
    let ident = api.build_identity().expect("AVORA_Identity");
    assert_eq!(ident.get("product").and_then(Value::as_str), Some("kernel"));

    let backends_zh = api.backends().expect("backends zh");
    assert!(!backends_zh.is_empty(), "kernel should advertise backends");

    // Start in an isolated temporary data directory so user data is never touched.
    let tmp = tempfile::tempdir().expect("temp data dir");
    let data_dir = tmp.path().to_str().unwrap();
    let started = api.start(Some(data_dir)).expect("AVORA_Start");
    assert_eq!(started.get("paired").and_then(Value::as_bool), Some(false));

    let status = api.status().expect("status");
    assert!(
        status
            .get("connections")
            .and_then(Value::as_array)
            .is_some()
    );

    let adapters = api.list_adapters().expect("list_adapters");
    assert!(adapters.is_empty());

    // Stop cleanly so the temp dir lock and audit.db are released.
    api.stop().expect("stop");
}
